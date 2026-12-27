package pdf

import "strconv"

// These observations never authorize or refuse revision accounting. Plausible
// means only that a value lands on a relevant structure or matches a reader fact.
func (w *walker) linearizationDiagnostics(e *LinearizationFacts, dict objectRawNode, layout linearizationLayout) {
	e.LayoutParameters = map[string]LinearizationParameterFact{}
	e.Hints = []HintFact{}
	for _, key := range []string{"H", "E", "O", "N", "P"} {
		n, found, err := readerTopLevelEntry(w.ctx, w, dict.data, key)
		fact := LinearizationParameterFact{Present: found}
		if err == nil && found {
			fact.Value = string(n.data)
			value, integer := w.dictionaryInteger(dict, key)
			switch key {
			case "H":
				fact.Plausible = w.linearizationHintFacts(e, n, layout)
			case "E":
				e.FirstPageEnd = value
				fact.Plausible = integer && value >= 0 && value <= int64(len(w.checkInput)) && layout.objectBoundary(value, w.checkInput)
			case "O":
				for _, page := range w.doc.Pages {
					if integer && page.ObjectRef == (Ref{Object: int(value)}) {
						fact.Plausible = true
					}
				}
			case "N":
				fact.Plausible = integer && value > 0 && value == int64(len(w.doc.Pages))
			case "P":
				fact.Plausible = integer && value >= 0 && value < int64(len(w.doc.Pages))
			}
		}
		e.LayoutParameters[key] = fact
	}
}

func (w *walker) linearizationHintFacts(e *LinearizationFacts, hints objectRawNode, layout linearizationLayout) bool {
	if hints.kind != '[' {
		return false
	}
	l := objectRawLexer{w: w, data: hints.data[1 : len(hints.data)-1], skipNestedCharges: true}
	var values []int64
	for {
		word, err := l.word()
		if err != nil {
			return false
		}
		if word == "" {
			break
		}
		n, err := strconv.ParseInt(word, 10, 64)
		if err != nil || len(values) == 4 {
			return false
		}
		values = append(values, n)
	}
	if len(values) != 2 && len(values) != 4 {
		return false
	}
	plausible := true
	for i := 0; i < len(values); i += 2 {
		offset, size := values[i], values[i+1]
		object, found := layout.objects[offset]
		hint := HintFact{Offset: offset, Length: size}
		hint.Present = found && object.stream && !object.xref && size >= object.end-offset && size <= int64(len(w.checkInput))-offset
		e.Hints = append(e.Hints, hint)
		plausible = plausible && hint.Present
	}
	return plausible
}
