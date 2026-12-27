package pdf

import "strconv"

// LinearizationFacts records evidence for revision accounting, not a complete
// linearization or hint-table validation. LayoutParameters are diagnostic only.
// ISO 32000-1, F.3.3, F.3.4, F.3.11, G.7.
type LinearizationFacts struct {
	Consistent       bool                                  `json:"consistent"`
	Reason           string                                `json:"reason,omitempty"`
	DictionaryRef    Ref                                   `json:"dictionary_ref"`
	DictionaryOffset int64                                 `json:"dictionary_offset"`
	Dictionary       string                                `json:"dictionary"`
	OriginalLength   int64                                 `json:"original_length"`
	FirstPageXRef    int64                                 `json:"first_page_xref_offset"`
	MainXRef         int64                                 `json:"main_xref_offset"`
	MainEntryOffset  int64                                 `json:"main_entry_offset"`
	FirstPageEnd     int64                                 `json:"first_page_end"`
	Hints            []HintFact                            `json:"hints"`
	LayoutParameters map[string]LinearizationParameterFact `json:"layout_parameters"`
}

// LinearizationParameterFact preserves a layout value without using it to admit
// a revision. Plausible is a shallow structural observation, not conformance.
type LinearizationParameterFact struct {
	Present   bool   `json:"present"`
	Value     string `json:"value,omitempty"`
	Plausible bool   `json:"plausible"`
}

type HintFact struct {
	Offset  int64 `json:"offset"`
	Length  int64 `json:"length"`
	Present bool  `json:"present"`
}

// firstDictionary reads only the first physical object. Marker-looking bytes
// in later streams or strings cannot make an ordinary file linearized.
func (w *walker) firstDictionary() (objectRawNode, Ref, int, int, bool) {
	l := objectRawLexer{w: w, data: w.checkInput, skipNestedCharges: true}
	if err := l.space(); err != nil {
		return objectRawNode{}, Ref{}, 0, 0, false
	}
	start := l.pos
	number, err := l.word()
	if err != nil {
		return objectRawNode{}, Ref{}, 0, 0, false
	}
	n, err := strconv.Atoi(number)
	if err != nil || n <= 0 {
		return objectRawNode{}, Ref{}, 0, 0, false
	}
	generation, err := l.word()
	g, genErr := strconv.Atoi(generation)
	if err != nil || genErr != nil || g != 0 {
		return objectRawNode{}, Ref{}, 0, 0, false
	}
	keyword, err := l.word()
	if err != nil || keyword != "obj" {
		return objectRawNode{}, Ref{}, 0, 0, false
	}
	dict, err := l.value(0)
	if err != nil || dict.kind != 'd' {
		return objectRawNode{}, Ref{}, 0, 0, false
	}
	keyword, err = l.word()
	if err != nil || keyword != "endobj" {
		return objectRawNode{}, Ref{}, 0, 0, false
	}
	return dict, Ref{Object: n}, start, l.pos, true
}

func (w *walker) dictionaryInteger(dict objectRawNode, key string) (int64, bool) {
	n, found, err := readerTopLevelEntry(w.ctx, w, dict.data, key)
	if err != nil || !found || n.ref != nil {
		return 0, false
	}
	i, err := strconv.ParseInt(string(n.data), 10, 64)
	return i, err == nil
}

func (w *walker) linearizedRevisions(f *EffectiveFacts, primary []int64, sections map[int64]objectRawNode) bool {
	dict, ref, start, end, found := w.firstDictionary()
	version, present, err := readerTopLevelEntry(w.ctx, w, dict.data, "Linearized")
	if !found || err != nil || !present {
		return !f.Linearized
	}
	f.Linearized = true // Includes a retained linearization dictionary after updates.
	e := &LinearizationFacts{DictionaryRef: ref, DictionaryOffset: int64(start), Dictionary: string(dict.data), Hints: []HintFact{}}
	f.Linearization = e
	// Retain diagnostic values even when identity checks refuse the file.
	// Their work counter must not affect admission.
	diagnostics := *w
	diagnostics.nodes = 0
	diagnostics.linearizationDiagnostics(e, dict, linearizationLayout{})
	v, err := strconv.ParseFloat(string(version.data), 64)
	if err != nil || v != 1 || end > 1024 {
		return e.refuse("linearization_dictionary_invalid")
	}
	length, ok := w.dictionaryInteger(dict, "L")
	e.OriginalLength = length
	if !ok || length <= int64(end) || length != int64(len(w.checkInput)) {
		return e.refuse("linearization_length_mismatch")
	}
	first, _, err := classicStartXRef(w.checkInput[:length])
	if err != nil || first <= int64(end) || len(primary) != 2 || primary[0] != first {
		return e.refuse("linearization_first_xref_invalid")
	}
	e.FirstPageXRef = first
	// The first-page section immediately follows the parameter object.
	l := objectRawLexer{w: w, data: w.checkInput[end:], skipNestedCharges: true}
	if err := l.space(); err != nil || int64(end+l.pos) != first {
		return e.refuse("linearization_first_xref_invalid")
	}
	main, ok := w.dictionaryInteger(sections[first], "Prev")
	if !ok || main <= first || main >= length || primary[len(primary)-1] != main {
		return e.refuse("linearization_main_xref_invalid")
	}
	e.MainXRef = main
	if _, present, err := sectionLink(w, sections[main], "Prev"); err != nil || present {
		return e.refuse("linearization_main_xref_invalid")
	}
	// Hybrid supplements belong to their owning section, not another revision.
	// They may repeat the first-page Prev, but cannot extend the main chain.
	if !w.linearizationLinksMatch(first, main, sections) {
		return e.refuse("linearization_main_xref_invalid")
	}
	layout, ok := w.linearizationLayout(sections)
	if !ok || layout.objects[int64(start)].ref != ref {
		return e.refuse("linearization_physical_layout_invalid")
	}
	entry, ok := w.dictionaryInteger(dict, "T")
	e.MainEntryOffset = entry
	if !ok || entry <= first || entry >= length || !w.mainEntryMatches(main, entry) {
		return e.refuse("linearization_main_entry_invalid")
	}
	// /H, /E and page-layout parameters do not determine revision identity.
	// Diagnostic plausibility never contributes to Consistent.
	e.Consistent = true
	diagnostics.nodes = 0
	diagnostics.linearizationDiagnostics(e, dict, layout)
	return true
}

func (w *walker) linearizationLinksMatch(first, main int64, sections map[int64]objectRawNode) bool {
	expected := 2
	for _, offset := range []int64{first, main} {
		n, found, err := sectionLink(w, sections[offset], "XRefStm")
		if err != nil {
			return false
		}
		if !found {
			continue
		}
		supplement, err := strconv.ParseInt(string(n.data), 10, 64)
		dict, exists := sections[supplement]
		if err != nil || !exists || supplement == first || supplement == main {
			return false
		}
		_, present, err := sectionLink(w, dict, "Prev")
		prev, integer := w.dictionaryInteger(dict, "Prev")
		if err != nil || present && (offset != first || !integer || prev != main) {
			return false
		}
		expected++
	}
	return len(sections) == expected
}

func (e *LinearizationFacts) refuse(reason string) bool {
	e.Reason = reason
	return false
}

func (w *walker) mainEntryMatches(main, entry int64) bool {
	l := objectRawLexer{w: w, data: w.checkInput[main:], skipNestedCharges: true}
	word, err := l.word()
	if err != nil {
		return false
	}
	if word != "xref" {
		// Table F.1 names the exact stream object header, with no leading space.
		return entry == main
	}
	first, err := l.word()
	if err != nil || first != "0" {
		return false
	}
	count, err := l.word()
	n, parseErr := strconv.Atoi(count)
	if err != nil || parseErr != nil || n <= 0 || entry < main+int64(l.pos) {
		return false
	}
	headerEnd := l.pos
	if err := l.space(); err != nil || entry >= main+int64(l.pos) {
		return false
	}
	// T points to whitespace before entry zero, not its digit or the xref word.
	for _, b := range w.checkInput[main+int64(headerEnd) : entry+1] {
		if !rawPDFSpace(b) {
			return false
		}
	}
	return true
}
