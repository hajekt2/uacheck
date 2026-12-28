package pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

const maxCMapBytes = 1 << 20
const maxCMapMappings = 65536

// fontMapWorkFactor sets the work all embedded maps of one content read may spend,
// as a multiple of the work budget of that read. Each map also has its own limit
// of one unit for each byte and two for each mapping it may hold, so one large map
// takes nothing from the text or the other fonts. The total leaves room for fifteen
// maps of the largest size, or for thousands of ordinary ones.
const fontMapWorkFactor = 20

// cmapBudget bounds the parse of one map by nesting depth and by work. The first
// stop is final: a parser that skips a refused value must not go on from inside it.
type cmapBudget struct {
	ctx                context.Context
	depth, work, spent int
	stopped            string
}

func (b *cmapBudget) charge(depth int) bool {
	switch {
	case b.stopped != "":
	case depth > b.depth:
		b.stopped = "cmap_depth_limit"
	case b.spent >= b.work || b.ctx.Err() != nil:
		b.stopped = "cmap_work_limit"
	default:
		b.spent++
	}
	return b.stopped == ""
}

// parse names the bound that stopped a map, whatever the parser was reading then.
func (b *cmapBudget) parse(data []byte, unicode, tolerant bool) (*decodedCMap, error) {
	m, err := parseCMap(data, unicode, tolerant, b.charge)
	if b.stopped != "" {
		return nil, errors.New(b.stopped)
	}
	return m, err
}

// CodeSpace is a rectangular byte range, not a numeric interval. PDF codes
// contain one to four bytes. Overlapping or prefix-ambiguous ranges refuse.
type CodeSpace struct {
	Low  []byte `json:"low"`
	High []byte `json:"high"`
}

type cmapCode struct {
	value uint32
	width int
}

type decodedCMap struct {
	spaces []CodeSpace
	// unicode keeps the width-and-rectangle form the Type0 route reads: a code
	// resolves only when its bytes lie in a declared rectangle and a stored row
	// carries that width. numeric is the ToUnicode row match by numeric value
	// alone, which the simple-font conversion walk uses.
	unicode map[cmapCode]string
	numeric map[uint32]string
	cids    map[cmapCode]int64
	// outside has the codes that a validating read found a row for and no codespace
	// range, with their decoded Unicode text. They have no text in unicode, as codes
	// after a base have none.
	outside map[cmapCode]string
	// conflicts has numeric code values mapped to more than one distinct Unicode
	// string before a base in a validating read (across duplicate or differing-width
	// rows).
	conflicts map[uint32]bool
}

type cmapParser struct {
	l               contentLexer
	m               decodedCMap
	unicode         bool
	mappingsStarted bool
	ended           bool
	tolerant        bool
	// validate reads on past a named usecmap, to see whether the rest is sound. based says
	// that there was one, after which no more codes are proven. unmatched says that a
	// word of a block stands outside of one.
	validate, based, unmatched bool
	// invalid has the codes of the rows with a value that is of no use, for a validating read.
	invalid     map[cmapCode]InvalidUnicode
	seenNumeric map[uint32]string
}

// parseCMap reads a declarative CMap subset. It never executes PostScript,
// imports another CMap or retains mappings from a refused input. charge shares
// the caller's work/deadline budget, including expansion of ranges.
func parseCMap(data []byte, unicode, tolerant bool, charge func(int) bool) (*decodedCMap, error) {
	return newCMapParser(data, unicode, tolerant, charge).parse()
}

func newCMapParser(data []byte, unicode, tolerant bool, charge func(int) bool) *cmapParser {
	return &cmapParser{l: contentLexer{data: data, charge: charge}, unicode: unicode,
		m:        decodedCMap{unicode: map[cmapCode]string{}, numeric: map[uint32]string{}, cids: map[cmapCode]int64{}},
		tolerant: tolerant}
}

// parse returns nothing for a refused input, but the parser keeps the mappings
// before the refusal.
func (p *cmapParser) parse() (*decodedCMap, error) {
	data, tolerant, charge := p.l.data, p.tolerant, p.l.charge
	if len(data) > maxCMapBytes {
		return nil, fmt.Errorf("cmap_byte_limit")
	}
	wrapped := false
	if !p.l.space() {
		return nil, fmt.Errorf("cmap_work_limit")
	}
	if p.l.pos < len(data) && data[p.l.pos] == '/' {
		wrapped = true
		if !p.name("CIDInit") || !p.name("ProcSet") || !p.word("findresource") || !p.word("begin") {
			return nil, fmt.Errorf("cmap_wrapper_unsupported")
		}
		n, err := p.value()
		if err != nil || n.Integer == nil || *n.Integer <= 0 || !p.word("dict") || !p.word("begin") {
			return nil, fmt.Errorf("cmap_wrapper_unsupported")
		}
	}
	if !p.word("begincmap") {
		return nil, fmt.Errorf("cmap_begin_missing")
	}
	definitions := map[string]bool{}
	for {
		if !p.l.space() || p.l.pos == len(data) {
			return nil, fmt.Errorf("cmap_end_missing")
		}
		// A CMap file is a PostScript program and carries comment lines that
		// run to the end of the line (Adobe Technical Note 5014, the public
		// CMap file format).
		for tolerant && p.l.pos < len(data) && data[p.l.pos] == '%' {
			for p.l.pos < len(data) && data[p.l.pos] != '\n' {
				if !p.l.charge(0) {
					return nil, fmt.Errorf("cmap_work_limit")
				}
				p.l.pos++
			}
			if p.l.pos < len(data) {
				p.l.pos++
			}
			if !p.l.space() {
				return nil, fmt.Errorf("cmap_work_limit")
			}
		}
		if p.l.pos == len(data) {
			return nil, fmt.Errorf("cmap_end_missing")
		}
		if data[p.l.pos] == '/' {
			key, err := p.value()
			if err != nil || key.Kind != "name" || definitions[key.Name] {
				return nil, fmt.Errorf("cmap_definition_invalid")
			}
			if tolerant {
				if !p.l.space() {
					return nil, fmt.Errorf("cmap_work_limit")
				}
				if p.l.pos == len(data) {
					return nil, fmt.Errorf("cmap_end_missing")
				}
				// An in-stream parent CMap stays refused: what the parent defines is not
				// read, so a usecmap operator that follows the key is a refusal, not a
				// skipped operator.
				save := p.l.pos
				if p.word("usecmap") {
					if !p.validate {
						return nil, fmt.Errorf("cmap_operator_unsupported")
					}
					p.based = true
					continue
				}
				p.l.pos = save
			}
			v, err := p.value()
			if err != nil {
				if !tolerant {
					return nil, fmt.Errorf("cmap_definition_invalid")
				}
				// No operand follows the key, so this definition is incomplete and
				// defines nothing. The next iteration reads the word that follows.
				continue
			}
			if key.Name == "CIDSystemInfo" && v.Kind == "integer" {
				v, err = p.systemInfo(v)
			}
			if err != nil || v.Duplicate {
				return nil, fmt.Errorf("cmap_definition_invalid")
			}
			if !p.word("def") {
				if !tolerant {
					return nil, fmt.Errorf("cmap_definition_invalid")
				}
				// def takes a key and one value (ISO 32000-1, 9.7.5.4 shows the form).
				// Anything else before def makes the definition malformed: it defines
				// nothing, and the next iteration reads the words that are left.
				continue
			}
			definitions[key.Name] = true
			if err := validateCMapMetadata(key.Name, v, p.unicode, p.tolerant); err != nil {
				return nil, err
			}
			continue
		}
		if !contentOperand(data[p.l.pos]) {
			if !tolerant {
				if !p.word("endcmap") {
					return nil, fmt.Errorf("cmap_operator_unsupported")
				}
				p.ended = true
				break
			}
			if data[p.l.pos] == '{' || data[p.l.pos] == '}' {
				// This reader runs no PostScript procedures, so a CMap that has one is
				// refused.
				return nil, fmt.Errorf("cmap_operator_unsupported")
			}
			// A bare word is an operator. One that defines no mapping is skipped.
			switch word := p.nextWord(); word {
			case "":
				return nil, fmt.Errorf("cmap_end_missing")
			case "endcmap":
				p.ended = true
			case "usecmap":
				// What an in-stream parent CMap defines is not read, so it
				// stays refused.
				return nil, fmt.Errorf("cmap_operator_unsupported")
			case "begincmap":
				p.unmatched = p.unmatched || p.validate
			case "def":
				// def without operands defines nothing.
			default:
				p.unmatched = p.unmatched || p.validate && isCMapBlockWord(word)
			}
			if p.ended {
				break
			}
			continue
		}
		n, err := p.value()
		if err != nil {
			return nil, fmt.Errorf("cmap_count_invalid")
		}
		op := p.nextWord()
		switch op {
		case "":
			return nil, fmt.Errorf("cmap_end_missing")
		case "endcmap":
			p.ended = true
		case "def":
			if !tolerant {
				return nil, fmt.Errorf("cmap_operator_unsupported")
			}
			// def with one operand defines nothing.
		default:
			if n.Integer == nil || *n.Integer < 0 || *n.Integer > 100 {
				return nil, fmt.Errorf("cmap_count_invalid")
			}
			if err := p.block(op, int(*n.Integer)); err != nil {
				return nil, err
			}
		}
		if p.ended {
			break
		}
	}
	if wrapped && (!p.word("CMapName") || !p.word("currentdict") || !p.name("CMap") || !p.word("defineresource") || !p.word("pop") || !p.word("end") || (!tolerant && !p.word("end"))) {
		return nil, fmt.Errorf("cmap_wrapper_unsupported")
	}
	// White space, comments and bare words after the wrapper define no mapping and are
	// skipped. A trailing operand is a syntax defect.
	if !p.l.space() {
		return nil, fmt.Errorf("cmap_trailing_syntax")
	}
	for p.l.pos < len(data) {
		for tolerant && p.l.pos < len(data) && data[p.l.pos] == '%' {
			for p.l.pos < len(data) && data[p.l.pos] != '\n' {
				if !p.l.charge(0) {
					return nil, fmt.Errorf("cmap_work_limit")
				}
				p.l.pos++
			}
			if p.l.pos < len(data) {
				p.l.pos++
			}
		}
		if !p.l.space() {
			return nil, fmt.Errorf("cmap_trailing_syntax")
		}
		if p.l.pos == len(data) {
			break
		}
		if contentOperand(data[p.l.pos]) {
			return nil, fmt.Errorf("cmap_trailing_syntax")
		}
		if p.nextWord() == "" {
			return nil, fmt.Errorf("cmap_trailing_syntax")
		}
	}
	if len(p.m.spaces) == 0 {
		return nil, fmt.Errorf("cmap_codespace_missing")
	}
	// A ToUnicode mapping is found by the numeric value of the code, so one outside every
	// codespace range is kept. The mappings of an Encoding CMap must lie in its ranges,
	// because those ranges split a string into codes (ISO 32000-1, 9.7.6.2).
	for range p.m.unicode {
		if !charge(0) {
			return nil, fmt.Errorf("cmap_work_limit")
		}
	}
	// Counted before, because the order of a Go map is random and the first code
	// outside ends the loop. Each code is compared with each rectangle.
	for range len(p.m.cids) * (1 + len(p.m.spaces)/32) {
		if !charge(0) {
			return nil, fmt.Errorf("cmap_work_limit")
		}
	}
	for code := range p.m.cids {
		if !p.m.contains(codeBytes(code)) {
			return nil, fmt.Errorf("cmap_mapping_outside_codespace_or_limit")
		}
	}
	return &p.m, nil
}

// Older declarative CMaps construct CIDSystemInfo with "3 dict dup begin"
// instead of << >>. Recognize only these three literal metadata definitions.
func (p *cmapParser) systemInfo(count SyntaxValue) (SyntaxValue, error) {
	if count.Integer == nil || *count.Integer != 3 || !p.word("dict") || !p.word("dup") || !p.word("begin") {
		return SyntaxValue{}, fmt.Errorf("cmap_system_info_unsupported")
	}
	v := SyntaxValue{Kind: "dictionary", Dict: map[string]SyntaxValue{}}
	for range 3 {
		key, err := p.value()
		if err != nil || key.Kind != "name" || (key.Name != "Registry" && key.Name != "Ordering" && key.Name != "Supplement") {
			return v, fmt.Errorf("cmap_system_info_invalid")
		}
		if _, exists := v.Dict[key.Name]; exists {
			return v, fmt.Errorf("cmap_system_info_invalid")
		}
		item, err := p.value()
		if err != nil || key.Name == "Supplement" && (item.Integer == nil || *item.Integer < 0) || key.Name != "Supplement" && item.Kind != "string" || !p.word("def") {
			return v, fmt.Errorf("cmap_system_info_invalid")
		}
		v.Dict[key.Name] = item
	}
	if !p.word("end") {
		return v, fmt.Errorf("cmap_system_info_invalid")
	}
	return v, nil
}

func (p *cmapParser) value() (SyntaxValue, error) { return p.l.value(0) }

func (p *cmapParser) nextWord() string {
	if !p.l.charge(0) || !p.l.space() || p.l.pos == len(p.l.data) {
		return ""
	}
	return p.l.word()
}

func (p *cmapParser) word(w string) bool { return p.nextWord() == w }

func (p *cmapParser) name(n string) bool {
	v, err := p.value()
	return err == nil && v.Kind == "name" && v.Name == n
}

func cmapSource(v SyntaxValue) (cmapCode, bool) {
	if v.Kind != "string" || len(v.Bytes) < 1 || len(v.Bytes) > 4 {
		return cmapCode{}, false
	}
	var n uint32
	for _, b := range v.Bytes {
		n = n<<8 | uint32(b)
	}
	return cmapCode{n, len(v.Bytes)}, true
}

func codeBytes(code cmapCode) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], code.value)
	return append([]byte{}, b[4-code.width:]...)
}

func (p *cmapParser) block(op string, count int) error {
	ends := map[string]string{"begincodespacerange": "endcodespacerange", "beginbfchar": "endbfchar", "beginbfrange": "endbfrange", "begincidchar": "endcidchar", "begincidrange": "endcidrange"}
	end, ok := ends[op]
	if !ok || p.unicode && (op == "begincidchar" || op == "begincidrange") || !p.unicode && (op == "beginbfchar" || op == "beginbfrange") {
		return fmt.Errorf("cmap_operator_unsupported")
	}
	if op == "begincodespacerange" {
		if p.mappingsStarted {
			return fmt.Errorf("cmap_codespace_order_invalid")
		}
	} else {
		if len(p.m.spaces) == 0 {
			return fmt.Errorf("cmap_codespace_missing")
		}
		p.mappingsStarted = true
	}
	for range count {
		low, err := p.value()
		a, valid := cmapSource(low)
		if err != nil || !valid {
			return fmt.Errorf("cmap_source_invalid")
		}
		if op == "begincodespacerange" {
			hi, err := p.value()
			b, valid := cmapSource(hi)
			if err != nil || !valid || a.width != b.width || len(p.m.spaces) >= 256 {
				return fmt.Errorf("cmap_codespace_invalid")
			}
			if p.unicode && p.tolerant {
				// A ToUnicode codespace bounds codes by numeric value, the same
				// value a mapping row is matched on, so the pair is ordered as
				// numbers and not byte by byte.
				if a.value > b.value {
					return fmt.Errorf("cmap_codespace_invalid")
				}
			} else {
				for i := range low.Bytes {
					if low.Bytes[i] > hi.Bytes[i] {
						return fmt.Errorf("cmap_codespace_invalid")
					}
				}
			}
			r := CodeSpace{low.Bytes, hi.Bytes}
			for _, existing := range p.m.spaces {
				if codeSpacesOverlap(existing, r) {
					return fmt.Errorf("cmap_codespace_ambiguous")
				}
			}
			p.m.spaces = append(p.m.spaces, r)
			continue
		}
		b := a
		if op == "beginbfrange" || op == "begincidrange" {
			hi, err := p.value()
			var valid bool
			b, valid = cmapSource(hi)
			if err != nil || !valid || a.width != b.width {
				return fmt.Errorf("cmap_range_invalid")
			}
		}
		dst, err := p.value()
		if err != nil {
			return fmt.Errorf("cmap_destination_invalid")
		}
		r := CodeSpace{Low: codeBytes(a), High: codeBytes(b)}
		// ToUnicode source codes form a numeric interval (ISO 32000-1
		// 9.10.3). Encoding CID ranges retain CMap byte rectangles.
		n, valid := uint64(0), a.value <= b.value
		if p.unicode {
			if valid {
				n = uint64(b.value) - uint64(a.value) + 1
			}
		} else {
			n, valid = rectangleSize(r)
		}
		if !valid {
			return fmt.Errorf("cmap_range_invalid")
		}
		if n > maxCMapMappings || n+uint64(len(p.m.unicode)+len(p.m.cids)) > maxCMapMappings {
			return fmt.Errorf("cmap_mapping_limit")
		}
		if dst.Kind == "array" && (op != "beginbfrange" || uint64(len(dst.Array)) != n) {
			return fmt.Errorf("cmap_range_array_invalid")
		}
		for j := uint64(0); j < n; j++ {
			if !p.l.charge(0) {
				return fmt.Errorf("cmap_work_limit")
			}
			code := cmapCode{value: a.value + uint32(j), width: a.width}
			if !p.unicode {
				code = rectangleCode(r, j)
			}
			if !p.unicode || !p.tolerant {
				if _, ok := p.m.unicode[code]; ok {
					return fmt.Errorf("cmap_mapping_overlap")
				}
				if _, ok := p.m.cids[code]; ok {
					return fmt.Errorf("cmap_mapping_overlap")
				}
			}
			if !p.unicode {
				// An Encoding CMap keeps its overlap refusal. A repeated
				// ToUnicode source code overwrites instead: stored rows are
				// prepended, so the later row answers the code and the earlier
				// one is never met.
				if _, ok := p.m.cids[code]; ok {
					return fmt.Errorf("cmap_mapping_overlap")
				}
			}
			if !p.unicode {
				if dst.Integer == nil || *dst.Integer < 0 || uint64(*dst.Integer)+n-1 > 65535 {
					return fmt.Errorf("cmap_cid_invalid")
				}
				p.m.cids[code] = *dst.Integer + int64(j)
				continue
			}
			value := dst
			if dst.Kind == "array" {
				value = dst.Array[j]
			} else if op == "beginbfrange" {
				if len(dst.Bytes) == 0 || uint64(dst.Bytes[len(dst.Bytes)-1])+n-1 > 255 {
					return fmt.Errorf("cmap_unicode_increment_invalid")
				}
				value.Bytes = bytes.Clone(dst.Bytes)
				value.Bytes[len(value.Bytes)-1] += byte(j)
			}
			// A range repeats a text that the map contains once. A long one takes
			// more than the unit of its row.
			for range len(value.Bytes) / 32 {
				if !p.l.charge(0) {
					return fmt.Errorf("cmap_work_limit")
				}
			}
			text, ok := cmapUnicode(value)
			if !ok {
				return fmt.Errorf("cmap_unicode_invalid")
			}
			p.noteInvalid(code, text)
			// A validating read is for UnicodeMap, which needs the lengths and no second
			// map. There a row proves nothing, and gets no text, when it follows a base or no
			// codespace range of this CMap has its code. The second is noted apart, as the row
			// is there. All ranges stand before the rows.
			switch {
			case !p.validate:
				p.m.unicode[code], p.m.numeric[code.value] = text, text
			case !p.based:
				for range len(p.m.spaces) / 32 { // each is compared
					if !p.l.charge(0) {
						return fmt.Errorf("cmap_work_limit")
					}
				}
				if p.seenNumeric == nil {
					p.seenNumeric = map[uint32]string{}
				}
				if prev, seen := p.seenNumeric[code.value]; seen && prev != text {
					if p.m.conflicts == nil {
						p.m.conflicts = map[uint32]bool{}
					}
					p.m.conflicts[code.value] = true
				} else if !seen {
					p.seenNumeric[code.value] = text
				}
				if !p.m.covers(code) {
					if p.m.outside == nil {
						p.m.outside = map[cmapCode]string{}
					}
					p.m.outside[code], text = text, ""
				}
				p.m.unicode[code] = text
			case p.m.unicode[code] == "":
				p.m.unicode[code] = ""
			}
		}
	}
	if !p.word(end) {
		return fmt.Errorf("cmap_block_end_invalid")
	}
	return nil
}

// noteInvalid looks at a row by itself: it states its values also when no codespace range has
// the code, and when the CMap builds on another one.
func (p *cmapParser) noteInvalid(code cmapCode, text string) {
	if !p.validate {
		return
	}
	found := InvalidUnicode{
		Zero:          strings.ContainsRune(text, 0),
		ByteOrderMark: strings.ContainsRune(text, 0xFEFF),
		Reversed:      strings.ContainsRune(text, 0xFFFE),
	}
	before, again := p.invalid[code]
	switch {
	case found != (InvalidUnicode{}):
		if p.invalid == nil {
			p.invalid = map[cmapCode]InvalidUnicode{}
		}
		p.invalid[code] = found
	case again:
		before.Replaced = true
		p.invalid[code] = before
	}
}

func cmapUnicode(v SyntaxValue) (string, bool) {
	if v.Kind != "string" || len(v.Bytes) == 0 || len(v.Bytes)%2 != 0 || len(v.Bytes) > 512 {
		return "", false
	}
	runes := []rune{}
	for i := 0; i < len(v.Bytes); i += 2 {
		u := binary.BigEndian.Uint16(v.Bytes[i:])
		if u >= 0xd800 && u <= 0xdbff {
			if i+3 >= len(v.Bytes) {
				return "", false
			}
			v := binary.BigEndian.Uint16(v.Bytes[i+2:])
			if v < 0xdc00 || v > 0xdfff {
				return "", false
			}
			runes = append(runes, utf16.DecodeRune(rune(u), rune(v)))
			i += 2
		} else if u >= 0xdc00 && u <= 0xdfff {
			return "", false
		} else {
			runes = append(runes, rune(u))
		}
	}
	return string(runes), true
}

func codeSpacesOverlap(a, b CodeSpace) bool {
	for i := 0; i < min(len(a.Low), len(b.Low)); i++ {
		if a.Low[i] > b.High[i] || b.Low[i] > a.High[i] {
			return false
		}
	}
	return true
}

// resolveValue returns the ToUnicode text of one code by its numeric value. A
// later row overwrites an earlier one, so the last row read answers the code,
// which is the stored order: each row is prepended and the first met wins.
func (m *decodedCMap) resolveValue(value uint32) (string, bool) {
	text, ok := m.numeric[value]
	return text, ok
}

func (m *decodedCMap) contains(code []byte) bool {
	for _, space := range m.spaces {
		if len(code) != len(space.Low) {
			continue
		}
		match := true
		for i, b := range code {
			match = match && b >= space.Low[i] && b <= space.High[i]
		}
		if match {
			return true
		}
	}
	return false
}

// covers says whether a codespace range has the code, byte by byte (ISO 32000-1, 9.7.6.2).
func (m *decodedCMap) covers(code cmapCode) bool {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], code.value)
	return m.contains(b[4-code.width:])
}

func (m *decodedCMap) next(data []byte) (cmapCode, bool) {
	if len(m.spaces) == 1 {
		s := m.spaces[0]
		if len(s.Low) == 2 && len(data) >= 2 &&
			data[0] >= s.Low[0] && data[0] <= s.High[0] &&
			data[1] >= s.Low[1] && data[1] <= s.High[1] {
			return cmapCode{value: uint32(data[0])<<8 | uint32(data[1]), width: 2}, true
		}
	}
	maxW := min(4, len(data))
	for width := 1; width <= maxW; width++ {
		if m.contains(data[:width]) {
			var n uint32
			for _, b := range data[:width] {
				n = n<<8 | uint32(b)
			}
			return cmapCode{value: n, width: width}, true
		}
	}
	return cmapCode{}, false
}
