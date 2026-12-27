package facts

import "ua1.dev/uacheck/internal/pdf"

// maxActualTextBytes bounds the bytes of ActualText strings that are decoded to see what they
// replace. Any number of marked-content sequences and elements can have the same long one.
const maxActualTextBytes = 64 << 20

// actualTexts says what ActualText entries replace. A string that is an object of its own is
// decoded once, and the answer is all that is kept of it. One that is written inside a
// dictionary counts each time that it is asked for, also when the dictionary is used again.
// When the bytes are spent, what is left is in doubt.
type actualTexts struct {
	left  int
	known map[pdf.Ref]pdf.TextReplacement
}

func (a *actualTexts) of(s *source, d dict) pdf.TextReplacement {
	v, why := s.get(d, "ActualText", "string")
	switch {
	case why != "":
		return pdf.ReplacementUnknown
	case v.Kind == "":
		return pdf.NotReplaced
	}
	if v.ref != nil {
		if answer, known := a.known[*v.ref]; known {
			return answer
		}
	}
	if len(v.Bytes) > a.left {
		return pdf.ReplacementUnknown
	}
	a.left -= len(v.Bytes)
	text, err := pdf.DecodeTextString(v.Bytes)
	if err != nil {
		text.Text = decodeDamaged(v.Bytes)
	}
	answer := replaces(Entry{State: Present, Value: text.Text})
	if v.ref != nil {
		a.known[*v.ref] = answer
	}
	return answer
}
