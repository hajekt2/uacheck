package pdf

import "strconv"

// linearizationLayout walks physical syntax, skipping stream bytes by Length.
// Xref-selected headers alone cannot exclude objects spoofed inside a payload.
// This is an Annex F accounting prerequisite, not a conformance validator.
type linearizationLayout struct {
	objects  map[int64]linearizationObject
	sections map[int64]bool // Physically reached xref structures.
}

type linearizationObject struct {
	ref         Ref
	offset, end int64
	stream      bool
	xref        bool
}

func (w *walker) linearizationLayout(sections map[int64]objectRawNode) (linearizationLayout, bool) {
	m := linearizationLayout{objects: map[int64]linearizationObject{}, sections: map[int64]bool{}}
	for pos := int64(0); pos < int64(len(w.checkInput)); {
		l := objectRawLexer{w: w, data: w.checkInput[pos:], skipNestedCharges: true}
		if err := l.space(); err != nil {
			return m, false
		}
		pos += int64(l.pos)
		if pos == int64(len(w.checkInput)) {
			break
		}
		l = objectRawLexer{w: w, data: w.checkInput[pos:], skipNestedCharges: true}
		word, err := l.word()
		if err != nil {
			return m, false
		}
		if word == "xref" {
			if _, known := sections[pos]; !known {
				return m, false
			}
			end, ok := w.linearizationClassicXRefEnd(pos)
			if !ok {
				return m, false
			}
			m.sections[pos] = true
			pos = int64(end)
			continue
		}
		if word == "startxref" {
			value, err := l.word()
			if _, parseErr := strconv.ParseInt(value, 10, 64); err != nil || parseErr != nil {
				return m, false
			}
			pos += int64(l.pos)
			continue
		}
		object, ok := w.linearizationObjectAt(pos)
		if !ok {
			return m, false
		}
		m.objects[pos] = object
		if _, known := sections[pos]; known != object.xref {
			return m, false // Reject unlinked physical xref streams as well.
		} else if known {
			m.sections[pos] = true
		}
		pos = object.end
	}
	// Every followed offset must be a structure reached by the physical walk.
	// This excludes whitespace shifts and xrefs embedded in strings or streams.
	for offset := range sections {
		if _, found := m.sections[offset]; !found {
			return m, false
		}
	}
	return m, true
}

func (w *walker) linearizationObjectAt(offset int64) (linearizationObject, bool) {
	o := linearizationObject{offset: offset}
	if offset < 0 || offset >= int64(len(w.checkInput)) || rawPDFDelimiter(w.checkInput[offset]) {
		return o, false
	}
	l := objectRawLexer{w: w, data: w.checkInput[offset:], skipNestedCharges: true}
	number, err := l.word()
	n, nErr := strconv.Atoi(number)
	if err != nil || nErr != nil || n <= 0 {
		return o, false
	}
	generation, err := l.word()
	g, gErr := strconv.Atoi(generation)
	if err != nil || gErr != nil || g < 0 || g > 65535 {
		return o, false
	}
	o.ref = Ref{Object: n, Generation: g}
	keyword, err := l.word()
	if err != nil || keyword != "obj" {
		return o, false
	}
	value, err := l.value(0)
	if err != nil {
		return o, false
	}
	keyword, err = l.word()
	if err != nil {
		return o, false
	}
	if keyword == "stream" && value.kind == 'd' {
		o.stream = true
		length, exists, err := readerTopLevelEntry(w.ctx, w, value.data, "Length")
		if err != nil || !exists {
			return o, false
		}
		kind, _, err := readerTopLevelEntry(w.ctx, w, value.data, "Type")
		if err != nil {
			return o, false
		}
		o.xref = rawPDFNameIs(kind, "XRef")
		size, ok := w.linearizationStreamLength(length)
		if !ok {
			return o, false
		}
		start := l.pos
		if start < len(l.data) && l.data[start] == '\r' {
			start++
		}
		if start < len(l.data) && l.data[start] == '\n' {
			start++
		} else if start == l.pos {
			return o, false
		}
		if size < 0 || size > int64(len(l.data)-start) {
			return o, false
		}
		// Use a new lexer after the opaque payload. Object syntax retains its
		// byte/work ceiling without charging payload bytes as lexical tokens.
		payloadEnd := int64(start) + size
		tail := objectRawLexer{w: w, data: l.data[payloadEnd:], skipNestedCharges: true}
		keyword, err = tail.word()
		if err != nil || keyword != "endstream" {
			return o, false
		}
		keyword, err = tail.word()
		if err != nil || keyword != "endobj" {
			return o, false
		}
		o.end = offset + payloadEnd + int64(tail.pos)
		return o, true
	}
	if keyword != "endobj" {
		return o, false
	}
	o.end = offset + int64(l.pos)
	return o, true
}

func (w *walker) linearizationStreamLength(value objectRawNode) (int64, bool) {
	if value.ref != nil {
		entry, ok := w.cpu.FindTableEntryLight(value.ref.Object)
		if !ok || entry.Free || entry.Offset == nil || entry.Generation == nil || *entry.Generation != value.ref.Generation || entry.ObjectStream != nil {
			return 0, false
		}
		if *entry.Offset < 0 || *entry.Offset >= int64(len(w.checkInput)) || rawPDFDelimiter(w.checkInput[*entry.Offset]) {
			return 0, false
		}
		l := objectRawLexer{w: w, data: w.checkInput[*entry.Offset:], skipNestedCharges: true}
		for _, want := range []string{strconv.Itoa(value.ref.Object), strconv.Itoa(value.ref.Generation), "obj"} {
			if word, err := l.word(); err != nil || word != want {
				return 0, false
			}
		}
		var err error
		value, err = l.value(0)
		if err != nil || value.ref != nil {
			return 0, false
		}
		if word, err := l.word(); err != nil || word != "endobj" {
			return 0, false
		}
	}
	size, err := strconv.ParseInt(string(value.data), 10, 64)
	return size, err == nil && size >= 0
}

func (m linearizationLayout) objectBoundary(offset int64, data []byte) bool {
	for _, o := range m.objects {
		if o.end <= offset && onlyPDFSpace(data[o.end:offset]) {
			return true
		}
	}
	return false
}

func onlyPDFSpace(data []byte) bool {
	for _, b := range data {
		if !rawPDFSpace(b) {
			return false
		}
	}
	return true
}

// The shared controlled-update parser uses line-oriented serializer checks.
// Annex F inputs can place the trailer dictionary on the trailer keyword line.
func (w *walker) linearizationClassicXRefEnd(offset int64) (int, bool) {
	l := objectRawLexer{w: w, data: w.checkInput[offset:], skipNestedCharges: true}
	entries := map[int]bool{}
	if word, err := l.word(); err != nil || word != "xref" {
		return 0, false
	}
	for {
		word, err := l.word()
		if err != nil {
			return 0, false
		}
		if word == "trailer" {
			value, err := l.value(0)
			return int(offset) + l.pos, err == nil && value.kind == 'd'
		}
		first, err := strconv.Atoi(word)
		if err != nil || first < 0 {
			return 0, false
		}
		word, err = l.word()
		count, parseErr := strconv.Atoi(word)
		if err != nil || parseErr != nil || count < 0 || first > w.limits.Nodes || count > w.limits.Nodes-first {
			return 0, false
		}
		for i := range count {
			if err := w.budget(0); err != nil {
				return 0, false
			}
			offsetWord, err := l.word()
			if err != nil || len(offsetWord) != 10 || !allDigits(offsetWord) {
				return 0, false
			}
			generationWord, err := l.word()
			if err != nil || len(generationWord) != 5 || !allDigits(generationWord) {
				return 0, false
			}
			flag, err := l.word()
			if err != nil || flag != "n" && flag != "f" {
				return 0, false
			}
			if _, duplicate := entries[first+i]; duplicate {
				return 0, false
			}
			entries[first+i] = true
		}
	}
}
