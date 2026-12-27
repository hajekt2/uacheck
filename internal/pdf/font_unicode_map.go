package pdf

import (
	"context"
	"errors"
	"iter"
)

// UnicodeMap has the codes that a ToUnicode CMap maps (ISO 32000-1, 9.10.3).
type UnicodeMap struct {
	// Complete says that there are no others. Otherwise the CMap builds on another one, or
	// has something that uacheck does not read, and only what stands before that is here.
	Complete bool
	// Sound says that the CMap was read to its end and that its blocks match. Only then do
	// the codes here prove that it maps them.
	Sound bool

	// Codespace has the ranges that the CMap declares.
	Codespace []CodeSpace

	codes     map[cmapCode]string // a code without text is not proven
	outside   map[cmapCode]string // rows whose code no codespace range covers
	conflicts map[uint32]bool     // numeric values with conflicting mappings before a base
	invalid   map[cmapCode]InvalidUnicode
}

// InvalidUnicode says which of the values that ISO 14289-1, 7.21.7, rules out a ToUnicode CMap
// has for a code, alone or among others.
type InvalidUnicode struct {
	Zero          bool // U+0000
	ByteOrderMark bool // U+FEFF
	Reversed      bool // U+FFFE
	// Replaced says that a later row has the code again, without such a value.
	Replaced bool
}

// CodeMapping is what the rows of a ToUnicode CMap say about one code.
type CodeMapping uint8

const (
	// CodeAbsent: no row of the length of the code proves anything about it.
	CodeAbsent CodeMapping = iota
	// CodeMapped: a row of its length has it, and so does a codespace range of the CMap.
	CodeMapped
	// CodeOutside: a row of its length has it, but no codespace range of the CMap has. The
	// two contradict each other, against ISO 32000-1, 9.10.3.
	CodeOutside
)

// Lookup says what the CMap has for the code, at its length.
func (m *UnicodeMap) Lookup(code CharCode) CodeMapping {
	c := cmapCode{code.Value, int(code.Width)}
	switch {
	case m.codes[c] != "":
		return CodeMapped
	case m.outside[c] != "":
		return CodeOutside
	}
	return CodeAbsent
}

// Text returns the characters of a code that is CodeMapped, else "".
func (m *UnicodeMap) Text(code CharCode) string {
	return m.codes[cmapCode{code.Value, int(code.Width)}]
}

// OutsideText returns the characters of a code that is CodeOutside, else "".
func (m *UnicodeMap) OutsideText(code CharCode) string {
	return m.outside[cmapCode{code.Value, int(code.Width)}]
}

// HasConflict reports whether the CMap maps code's numeric value to more than
// one distinct Unicode string before any base CMap.
func (m *UnicodeMap) HasConflict(code CharCode) bool {
	return m.conflicts[code.Value]
}

// Invalid goes through the codes with a value that is of no use, in no order. It has every row of
// the CMap, also one for a code that no codespace range has.
func (m *UnicodeMap) Invalid() iter.Seq2[CharCode, InvalidUnicode] {
	return func(yield func(CharCode, InvalidUnicode) bool) {
		for c, found := range m.invalid {
			if !yield(CharCode{Value: c.value, Width: uint8(c.width)}, found) {
				return
			}
		}
	}
}

// UnicodeMap reads the ToUnicode CMap in a stream. It is unknown when the data cannot be
// decoded, has more than 1 MiB, or no steps are left for it.
func (d *Document) UnicodeMap(ctx context.Context, ref Ref, steps *ContentSteps) (*UnicodeMap, bool, error) {
	v, err := d.SyntaxObject(ctx, ref)
	if err != nil || v.Kind != "stream" {
		return nil, false, err
	}
	// The parser state decides what is proven, so a mistake after endcmap changes nothing.
	p, _ := d.readCMap(ctx, ref, v, true, steps)
	if stop := ctx.Err(); stop != nil {
		return nil, false, stop
	}
	if p == nil {
		return nil, false, nil
	}
	base := v.Dict["UseCMap"].Kind
	// What follows endcmap defines no code.
	sound := p.ended && !p.unmatched
	return &UnicodeMap{Complete: sound && !p.based && (base == "" || base == "null"), Sound: sound, Codespace: p.m.spaces, codes: p.m.unicode, outside: p.m.outside, conflicts: p.m.conflicts, invalid: p.invalid}, true, nil
}

// EncodingCMap maps character codes to CIDs for an embedded Encoding CMap stream
// (ISO 32000-1, 9.7.5).
type EncodingCMap struct {
	Codespace []CodeSpace
	cids      map[cmapCode]int64
}

// CID returns the CID that code maps to. When code lies in a codespace range and no
// cidchar or cidrange entry maps it, ISO 32000-1 9.7.6.3 maps it to CID 0 (.notdef),
// so found is true and cid is 0. When code lies outside every codespace range, found
// is false.
func (m *EncodingCMap) CID(code CharCode) (cid uint16, found bool) {
	c := cmapCode{code.Value, int(code.Width)}
	if v, ok := m.cids[c]; ok {
		return uint16(v), true
	}
	if !(&decodedCMap{spaces: m.Codespace}).covers(c) {
		return 0, false
	}
	return 0, true
}

// EncodingCMap reads the code-to-CID map of an embedded Encoding CMap stream. It is
// unknown when the stream cannot be decoded, uses UseCMap or usecmap, has notdef
// ranges or unsupported syntax, exceeds 1 MiB, or runs out of steps.
func (d *Document) EncodingCMap(ctx context.Context, ref Ref, steps *ContentSteps) (*EncodingCMap, bool, error) {
	v, err := d.SyntaxObject(ctx, ref)
	if err != nil || v.Kind != "stream" {
		return nil, false, err
	}
	if base := v.Dict["UseCMap"].Kind; base != "" && base != "null" {
		return nil, false, nil
	}
	p, parseErr := d.readCMap(ctx, ref, v, false, steps)
	if stop := ctx.Err(); stop != nil {
		return nil, false, stop
	}
	if parseErr != nil || p == nil || !p.ended {
		return nil, false, nil
	}
	return &EncodingCMap{Codespace: p.m.spaces, cids: p.m.cids}, true, nil
}

// readCMap parses the CMap in a stream. With an error, the parser has what it read before
// that, or is nil when the data could not be decoded.
func (d *Document) readCMap(ctx context.Context, ref Ref, v SyntaxValue, unicode bool, steps *ContentSteps) (*cmapParser, error) {
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	w := *d.reader
	w.ctx, w.nodes, w.work = ctx, 0, &contentWork{steps: steps}
	w.limits.Bytes = min(w.limits.Bytes, maxCMapBytes)
	data, known, err := w.contentStreamBytes(ref, v)
	if err != nil || !known || w.work.stopped != nil {
		return nil, errors.Join(errors.New("cmap_decode_unavailable"), err)
	}
	budget := cmapBudget{ctx: ctx, depth: w.limits.Depth, work: min(steps.Left/stepsPerMapUnit, len(data)+2*maxCMapMappings)}
	p := newCMapParser(data, unicode, true, budget.charge)
	p.validate = unicode
	_, err = p.parse()
	if steps.Left -= stepsPerMapUnit * budget.spent; steps.Left < stepsPerMapUnit {
		steps.Left = 0
	}
	if budget.stopped != "" {
		err = errors.New(budget.stopped)
	}
	return p, err
}
