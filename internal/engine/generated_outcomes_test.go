package engine

import (
	"fmt"
	"slices"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// The descendant font sits in an object stream, in an array that is either sound
// or has something in it that is not a PDF object.
func TestArrayInObjectStream(t *testing.T) {
	for _, tt := range []struct {
		name, member string
		undecided    bool
	}{
		{"sound", "[5 0 R]", false},
		{"unknown keyword", "[5 0 R foo]", true},
		{"unknown keyword in a dictionary", "[5 0 R <</A foo>>]", true},
		{"malformed number", "[5 0 R 1e5]", true},
	} {
		results := runOn(t, pdftest.CompressedDocument([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 6 0 R >>",
			"<< /Type /Font /Subtype /Type0 /BaseFont /Fixture /Encoding /Identity-H /DescendantFonts 7 0 R >>",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Fixture /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Length 25 >>\nstream\nBT /F1 12 Tf (text) Tj ET\nendstream",
			tt.member,
		}, 1, 2, 3, 4, 5, 7))
		if got := results["cidtogidmap-entry-present"].Outcome; (got == rule.OutcomeUndecided) != tt.undecided {
			t.Errorf("%s: %s", tt.name, got)
		}
	}
}

// Two rules see a figure in a table row. The conformance rule reports it, so that a
// document without any other mistake does not pass.
func TestFigureInARowFailsOnce(t *testing.T) {
	const table = "<< /S /Table /K << /S /TR /K [<< /S /TH /A << /O /Table /Scope /Row >> >> << /S /TD >> %s] >> >>"
	for kid, want := range map[string][]string{
		"":                             nil,
		"<< /S /Figure /Alt (Logo) >>": {"tr-element-placement"},
		"<< /S /NonStruct /K << /S /Figure /Alt (Logo) >> >>": {"tr-element-placement"},
		"<< /S /Formula /Alt (x) >>":                          {"tr-element-placement"},
	} {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K " + fmt.Sprintf(table, kid) + " >>"
		var got []string
		for id, r := range runOn(t, pdftest.SerializeWithInfo(objects, 14)) {
			if r.Outcome == rule.OutcomeFail {
				for range r.Findings {
					got = append(got, id)
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", kid, got, want)
		}
	}
}
