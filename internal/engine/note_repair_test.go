package engine

import (
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// The repair of the advice on notes must clear it and cause no other finding about
// the note, its place or its label.
func TestNoteRepairClearsAdvice(t *testing.T) {
	// element is object n; the elements of a file are numbered from 7.
	element := func(name string, parent int, more string, kids ...int) string {
		var list strings.Builder
		for _, kid := range kids {
			fmt.Fprintf(&list, "%d 0 R ", kid)
		}
		return fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R /K [%s] %s >>", name, parent, list.String(), more)
	}
	const block = "/A << /O /Layout /Placement /Block >>"
	document, sect := element("Document", 3, "", 8), func(kids ...int) string { return element("Sect", 7, "", kids...) }
	for _, tt := range []struct {
		name    string
		objects []string
		want    map[string]string // the outcome, the passed count and the places of findings
	}{
		{"before", []string{
			document, sect(9),
			element("P", 8, "", 10), element("Note", 9, "/ID (n1)"),
		}, map[string]string{
			"note-label":                 "warn 0 /Sect/P/Note",
			"note-sits-beside-paragraph": "warn 0 /Sect/P/Note",
			"note-element-placement":     "pass 1",
			"lbl-element-placement":      "not_applicable 0",
			"note-id":                    "pass 1",
			"note-ids-unique":            "pass 1",
		}},
		{"repaired", []string{
			document, sect(9, 10),
			element("P", 8, ""), element("Note", 8, "/ID (n1) "+block, 11), element("Lbl", 10, ""),
		}, map[string]string{
			"note-label":                 "pass 1",
			"note-sits-beside-paragraph": "pass 1",
			"note-element-placement":     "pass 1",
			"lbl-element-placement":      "pass 1",
			"note-id":                    "pass 1",
			"note-ids-unique":            "pass 1",
		}},
		{"one of two repaired", []string{
			document, sect(9, 10, 12),
			element("P", 8, ""), element("Note", 8, "/ID (n1) "+block, 11), element("Lbl", 10, ""),
			element("P", 8, "", 13), element("Note", 12, "/ID (n2)"),
		}, map[string]string{
			"note-label":                 "warn 1 /Sect/P[2]/Note",
			"note-sits-beside-paragraph": "warn 1 /Sect/P[2]/Note",
			"note-element-placement":     "pass 2",
			"lbl-element-placement":      "pass 1",
			"note-id":                    "pass 2",
			"note-ids-unique":            "pass 2",
		}},
	} {
		results := runOn(t, pdftest.Tagged("/K 7 0 R", []string{""}, tt.objects...))
		for id, want := range tt.want {
			r := results[id]
			got := fmt.Sprintf("%s %d", r.Outcome, r.Counts.Passed)
			for _, f := range r.Findings {
				got += " " + strings.TrimPrefix(strings.ReplaceAll(f.Location.StructPath, "[1]", ""), "/Document")
			}
			if got != want {
				t.Errorf("%s: %s: got %q, want %q", tt.name, id, got, want)
			}
		}
	}
}
