package fontprog

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strconv"
	"sync"
)

const (
	maxType1Glyphs = 1 << 16
	maxLenIV       = 1024
	// A charstring states its width first, well within this many bytes.
	type1Prefix = 64
)

// Type1 is a Type 1 program: a clear-text header and an eexec-encrypted part
// that holds the charstrings.
type Type1 struct {
	matrix      Matrix
	matrixErr   error
	encoding    Encoding
	encodingErr error
	cipher      []byte
	private     func() (type1Private, error)
}

type type1Private struct {
	lenIV  int
	names  []string // in order of definition
	glyphs map[string][]byte
}

// ParseType1 reads the clear-text part of a Type 1 program. The charstrings are
// decrypted when first asked for.
func ParseType1(data []byte) (*Type1, error) {
	if err := checkSize(data); err != nil {
		return nil, err
	}
	if data[0] == 0x80 {
		if isValidPFB(data) {
			return nil, unsupported("PFB segment headers")
		}
		return nil, malformed("invalid or truncated PFB segment")
	}
	start := 0
	for start < len(data) && psSpace(data[start]) {
		start++
	}
	if !bytes.HasPrefix(data[start:], []byte("%!")) {
		return nil, malformed("missing Type 1 header")
	}
	f := &Type1{
		matrixErr:   absent("no FontMatrix"),
		encodingErr: absent("no Encoding"),
	}
	l := &psLexer{data: data}
	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		switch {
		case t.kind == psEOF:
			return nil, malformed("no eexec section")
		case t.is("eexec"):
			for l.pos < len(data) && (data[l.pos] == ' ' || data[l.pos] == '\t' || data[l.pos] == '\r' || data[l.pos] == '\n') {
				l.pos++
			}
			f.cipher = data[l.pos:]
			if len(unhex(f.cipher)) < 4 {
				return nil, malformed("eexec section truncated")
			}
			f.private = sync.OnceValues(f.readPrivate)
			return f, nil
		case t.kind == psName && string(t.text) == "FontMatrix" && f.matrixErr != nil:
			f.matrix, f.matrixErr = readType1Matrix(l)
		case t.kind == psName && string(t.text) == "Encoding" && f.encodingErr != nil:
			f.encoding, f.encodingErr = readType1Encoding(l)
		}
	}
}

// isValidPFB reports whether data has valid PFB binary segment framing
// (Adobe Technical Note #5040): 0x80 marker, segment type 1 (ASCII) or 2
// (binary) with 4-byte little-endian length inside data, optionally ended by
// 0x80 0x03 EOF, with the first ASCII segment beginning with "%!".
func isValidPFB(data []byte) bool {
	pos := 0
	sawData := false
	checkedASCII := false
	for pos < len(data) {
		if pos+2 > len(data) || data[pos] != 0x80 {
			return false
		}
		switch data[pos+1] {
		case 3: // EOF segment
			return sawData
		case 1, 2:
			if pos+6 > len(data) {
				return false
			}
			segLen := uint64(binary.LittleEndian.Uint32(data[pos+2 : pos+6]))
			seg, ok := span(data, uint64(pos+6), segLen)
			if !ok || segLen == 0 {
				return false
			}
			if data[pos+1] == 1 && !checkedASCII {
				s := 0
				for s < len(seg) && psSpace(seg[s]) {
					s++
				}
				if !bytes.HasPrefix(seg[s:], []byte("%!")) {
					return false
				}
				checkedASCII = true
			}
			sawData = true
			pos += 6 + int(segLen)
		default:
			return false
		}
	}
	return sawData && checkedASCII
}

func readType1Matrix(l *psLexer) (Matrix, error) {
	var m Matrix
	t, err := l.next()
	if err != nil {
		return m, err
	}
	if !t.is("[") {
		return m, unsupported("FontMatrix is not a literal array")
	}
	for i := range m {
		if t, err = l.next(); err != nil {
			return Matrix{}, err
		}
		v, err := strconv.ParseFloat(string(t.text), 64)
		if t.kind != psWord || err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return Matrix{}, malformed("FontMatrix needs six numbers")
		}
		m[i] = v
	}
	if t, err = l.next(); err != nil || !t.is("]") {
		return Matrix{}, malformed("FontMatrix needs six numbers")
	}
	return m, nil
}

// readType1Encoding reads the three usual definitions: StandardEncoding, a
// literal array of names, and an array filled with "dup code /name put".
func readType1Encoding(l *psLexer) (Encoding, error) {
	var none, encoding Encoding
	for i := range encoding {
		encoding[i] = NotdefName
	}
	first, err := l.next()
	if err != nil {
		return none, err
	}
	switch {
	case first.is("StandardEncoding"):
		return standardEncoding, nil
	case first.is("["):
		for code := 0; ; code++ {
			t, err := l.next()
			switch {
			case err != nil:
				return none, err
			case t.is("]") && code == len(encoding):
				return encoding, nil
			case t.kind != psName || code >= len(encoding):
				return none, malformed("encoding array is not 256 names")
			}
			encoding[code] = string(t.text)
		}
	}
	if _, ok := first.integer(); !ok {
		return none, unsupported("encoding %q", first.text)
	}
	if t, err := l.next(); err != nil || !t.is("array") {
		return none, unsupported("encoding is not an array")
	}
	for {
		t, err := l.next()
		if err != nil {
			return none, err
		}
		if _, ok := t.integer(); ok || t.is("readonly") {
			continue
		}
		switch {
		case t.is("def"):
			return encoding, nil
		case t.is("{"):
			if err := skipNotdefFill(l); err != nil {
				return none, err
			}
		case t.is("dup"):
			entry, ok, err := l.match(isInteger, isName, isWord("put"))
			if err != nil {
				return none, err
			}
			if !ok {
				return none, unsupported("encoding entry")
			}
			code, _ := entry[0].integer()
			if code < 0 || code >= len(encoding) {
				return none, malformed("encoding code %d", code)
			}
			encoding[code] = string(entry[1].text)
		case t.kind == psEOF:
			return none, malformed("encoding not closed")
		default:
			return none, unsupported("encoding built by %q", t.text)
		}
	}
}

// skipNotdefFill consumes the rest of the loop that presets every code to
// .notdef: "{1 index exch /.notdef put} for".
func skipNotdefFill(l *psLexer) error {
	for {
		t, err := l.next()
		switch {
		case err != nil:
			return err
		case t.is("}"):
			if _, ok, err := l.match(isWord("for")); err != nil || !ok {
				return unsupported("encoding procedure")
			}
			return nil
		case t.kind == psEOF || t.is("{") || (t.kind == psName && string(t.text) != NotdefName):
			return unsupported("encoding procedure")
		}
	}
}

// decrypt undoes the Type 1 cipher with initial key r.
func decrypt(cipher []byte, r uint16) []byte {
	plain := make([]byte, len(cipher))
	for i, c := range cipher {
		plain[i] = c ^ byte(r>>8)
		r = (uint16(c)+r)*52845 + 22719
	}
	return plain
}

func hexDigit(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// unhex decodes the eexec section when it is written in hexadecimal, which the
// format recognises by its first four bytes.
func unhex(data []byte) []byte {
	if len(data) < 4 {
		return data
	}
	for _, c := range data[:4] {
		if _, ok := hexDigit(c); !ok && !psSpace(c) {
			return data
		}
	}
	out := make([]byte, 0, len(data)/2)
	high, pending := byte(0), false
	for _, c := range data {
		if psSpace(c) {
			continue
		}
		v, ok := hexDigit(c)
		if !ok {
			break
		}
		if pending {
			out = append(out, high<<4|v)
		}
		high, pending = v, !pending
	}
	return out
}

func (f *Type1) readPrivate() (type1Private, error) {
	p := type1Private{lenIV: 4, glyphs: map[string][]byte{}}
	plain := decrypt(unhex(f.cipher), 55665)
	if len(plain) < 4 {
		return p, malformed("eexec section truncated")
	}
	l := &psLexer{data: plain[4:]}
	for {
		t, err := l.next()
		if err != nil {
			return p, err
		}
		if t.kind == psEOF {
			return p, malformed("no CharStrings")
		}
		if t.kind != psName {
			continue
		}
		switch string(t.text) {
		case "lenIV":
			value, ok, err := l.match(isInteger)
			if err != nil {
				return p, err
			}
			if ok {
				p.lenIV, _ = value[0].integer()
				if p.lenIV < -1 || p.lenIV > maxLenIV {
					return p, malformed("lenIV %d", p.lenIV)
				}
			}
		case "Subrs":
			_, ok, err := l.match(isInteger, isWord("array"))
			if err != nil {
				return p, err
			}
			if ok {
				if err := skipSubrs(l); err != nil {
					return p, err
				}
			}
		case "CharStrings":
			_, ok, err := l.match(isInteger, isWord("dict"))
			if err != nil {
				return p, err
			}
			if ok {
				return p, p.readCharStrings(l)
			}
		}
	}
}

// skipSubrs steps over "dup index length RD bytes NP" entries, whose bytes
// could otherwise read as syntax. The read and put operators have no fixed
// names, so only their position identifies them.
func skipSubrs(l *psLexer) error {
	for {
		entry, ok, err := l.match(isWord("dup"), isInteger, isInteger, isAnyWord)
		if err != nil {
			return err
		}
		if ok {
			length, _ := entry[2].integer()
			if _, err := l.binary(length); err != nil {
				return err
			}
			continue
		}
		// NP, |, or noaccess put close an entry; a name or number ends the array.
		_, ok, err = l.match(func(t psToken) bool { return t.kind == psWord && !isInteger(t) })
		if err != nil || !ok {
			return err
		}
	}
}

func (p *type1Private) readCharStrings(l *psLexer) error {
	for {
		t, err := l.next()
		if err != nil {
			return err
		}
		if t.is("begin") {
			break
		}
		if t.kind == psEOF {
			return malformed("CharStrings not opened")
		}
	}
	for {
		t, err := l.next()
		if err != nil {
			return err
		}
		switch {
		case t.is("end"):
			return nil
		case t.kind == psEOF:
			return malformed("CharStrings not closed")
		case t.kind == psWord && !isInteger(t):
			continue // ND, |- or noaccess def after an entry
		case t.kind != psName:
			return malformed("CharStrings entry")
		}
		entry, ok, err := l.match(isInteger, isAnyWord)
		if err != nil {
			return err
		}
		if !ok {
			return malformed("CharStrings entry %q", t.text)
		}
		length, _ := entry[0].integer()
		code, err := l.binary(length)
		if err != nil {
			return err
		}
		name := string(t.text)
		if _, seen := p.glyphs[name]; !seen {
			if len(p.names) == maxType1Glyphs {
				return exceeded("more than %d glyphs", maxType1Glyphs)
			}
			p.names = append(p.names, name)
		}
		p.glyphs[name] = code
	}
}

// FontMatrix returns the matrix of the clear-text part.
func (f *Type1) FontMatrix() (Matrix, error) { return f.matrix, f.matrixErr }

// BuiltinEncoding returns the encoding of the clear-text part.
func (f *Type1) BuiltinEncoding() (*Encoding, error) {
	if f.encodingErr != nil {
		return nil, f.encodingErr
	}
	encoding := f.encoding
	return &encoding, nil
}

// GlyphNames returns the names in CharStrings in order of definition.
func (f *Type1) GlyphNames() ([]string, error) {
	p, err := f.private()
	if err != nil {
		return nil, err
	}
	return slices.Clone(p.names), nil
}

// HasGlyph reports whether CharStrings defines the name.
func (f *Type1) HasGlyph(name string) (bool, error) {
	p, err := f.private()
	if err != nil {
		return false, err
	}
	_, ok := p.glyphs[name]
	return ok, nil
}

// Advance returns the width that hsbw or sbw gives the glyph.
func (f *Type1) Advance(name string) (float64, error) {
	p, err := f.private()
	if err != nil {
		return 0, err
	}
	code, ok := p.glyphs[name]
	if !ok {
		return 0, absent("glyph %q", name)
	}
	return type1Width(code, p.lenIV)
}

// Width1000 returns the width of the glyph in thousandths of text space.
func (f *Type1) Width1000(name string) (float64, error) {
	advance, err := f.Advance(name)
	if err != nil {
		return 0, err
	}
	matrix, err := f.FontMatrix()
	if err != nil {
		return 0, err
	}
	return matrix.width1000(advance)
}

// type1Width reads the leading hsbw or sbw of a charstring. A lenIV of -1 marks
// charstrings that are not encrypted.
func type1Width(code []byte, lenIV int) (float64, error) {
	skip := max(lenIV, 0)
	if len(code) < skip {
		return 0, malformed("charstring shorter than lenIV")
	}
	cut := len(code) > skip+type1Prefix
	if cut {
		code = code[:skip+type1Prefix]
	}
	if lenIV >= 0 {
		code = decrypt(code, 4330)[skip:]
	}
	var stack [maxOperands]float64
	n := 0
	for len(code) > 0 {
		op := code[0]
		if op >= 32 {
			if n == len(stack) {
				return 0, malformed("charstring stack overflow")
			}
			if op == 255 {
				if len(code) < 5 {
					break
				}
				stack[n], code = float64(int32(be32(code[1:]))), code[5:]
			} else {
				value, rest, err := readInteger(code)
				if err != nil {
					return 0, err
				}
				stack[n], code = value, rest
			}
			n++
			continue
		}
		switch {
		case op == 13 && n == 2: // hsbw: sbx wx
			return stack[1], nil
		case op == 12 && len(code) > 1 && code[1] == 7 && n == 4: // sbw: sbx sby wx wy
			return stack[2], nil
		case op == 12 && len(code) > 1 && code[1] == 12 && n >= 2 && stack[n-1] != 0: // div
			stack[n-2] /= stack[n-1]
			n--
			code = code[2:]
		case op == 10 || (op == 12 && len(code) > 1 && code[1] == 16):
			return 0, unsupported("subroutine call before the width")
		default:
			return 0, malformed("charstring does not start with its width")
		}
	}
	if cut {
		return 0, exceeded("charstring too long before its width")
	}
	return 0, malformed("charstring has no width")
}
