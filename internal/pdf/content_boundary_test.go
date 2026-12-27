package pdf

import (
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func contentSegments(chunks ...string) []string {
	o := contentObjects(chunks[0])
	refs := "4 0 R"
	for _, chunk := range chunks[1:] {
		refs += fmt.Sprintf(" %d 0 R", len(o)+1)
		o = append(o, pdftest.Stream("", chunk))
	}
	o[2] = strings.Replace(o[2], "/Contents 4 0 R", "/Contents ["+refs+"]", 1)
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	return o
}

func TestContentSegmentLexicalBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		chunks []string
		parsed bool
	}{
		{"operators", []string{"q", "Qq", "QQ", "q"}, false}, // A bad token inside a segment stays bad.
		{"separate operators", []string{"q", "Q", "q", "Q"}, true},
		{"empty segments", []string{"", "q", "", "Q", ""}, true},
		{"comment boundary", []string{"% BT (hidden) Tj", "BT (seen) Tj ET"}, true},
		{"compound operands", []string{"/Span << /MCID", "0 /ActualText (a) >> BDC BT [(b)", "1 (c)] TJ", "ET EMC"}, true},
		{"split name", []string{"/Span << /MC", "ID 0 >> BDC EMC"}, false},
		{"split operator", []string{"/Artifact BM", "C EMC"}, false},
		{"split literal", []string{"BT (a", "b) Tj ET"}, false},
		{"split escaped literal", []string{"BT (a\\", ")b) Tj ET"}, false},
		{"split hex", []string{"BT <41", "42> Tj ET"}, false},
		{"split dictionary open", []string{"/Span <", "< /MCID 0 >> BDC EMC"}, false},
		{"split dictionary close", []string{"/Span << /MCID 0 >", "> BDC EMC"}, false},
		{"split number", []string{"1", "0 w"}, false},
		{"separate numbers", []string{"1", "0 m"}, true},
		{"inline image at boundary", []string{"BI /W 1 /H 1 /BPC 8 /CS /G ID x", "EI BT (seen) Tj ET"}, true},
		{"inline ID boundary", []string{"BI /W 1 /H 1 /BPC 8 /CS /G ID", " x EI"}, true},
		{"inline data start boundary", []string{"BI /W 1 /H 1 /BPC 8 /CS /G ID ", "x EI"}, true},
		{"split inline data", []string{"BI /W 2 /H 1 /BPC 8 /CS /G ID x", "y EI"}, false},
		{"split inline end", []string{"BI /W 1 /H 1 /BPC 8 /CS /G ID x E", "I"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := readContent(t, contentSegments(tc.chunks...))
			if f.Parsed != tc.parsed {
				t.Fatalf("parsed=%v want %v: %+v", f.Parsed, tc.parsed, f.Diagnostics)
			}
		})
	}
}

func TestContentSegmentSpanPositions(t *testing.T) {
	f := readContent(t, contentSegments("/P /P0", "BDC BT", "(a) Tj", "ET EMC"))
	c := f.Contexts[0]
	if !f.Complete || len(c.Marked) != 1 || len(c.Text) != 1 {
		t.Fatal(f.Diagnostics, c)
	}
	if c.Marked[0].Start != (ContentPosition{Stream: Ref{Object: 4}, Offset: 0, Segment: 0}) ||
		*c.Marked[0].End != (ContentPosition{Stream: Ref{Object: 11}, Offset: 6, Segment: 3}) ||
		c.Text[0].Start != (ContentPosition{Stream: Ref{Object: 10}, Offset: 0, Segment: 2}) ||
		c.Text[0].End != (ContentPosition{Stream: Ref{Object: 10}, Offset: 6, Segment: 2}) {
		t.Fatal("lost segment or byte positions", c.Marked, c.Text)
	}
}

func TestContentMarkedTextRelativeNesting(t *testing.T) {
	for _, tc := range []struct {
		input string
		valid bool
	}{
		{"/Artifact BMC BT (a) Tj ET EMC", true},
		{"BT /Artifact BMC (a) Tj EMC ET", true},
		{"/Artifact BMC BT /Span BMC (a) Tj EMC ET EMC", true},
		{"BT /Artifact BMC /Span << /Lang (en) >> BDC EMC EMC ET", true},
		{"/Artifact BMC BT EMC ET", false},
		{"BT /Artifact BMC ET EMC", false},
		{"/Artifact BMC /Span << >> BDC BT EMC ET EMC", false},
		{"/Artifact BMC BT /Span << >> BDC ET EMC EMC", false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			// Every operator boundary can also be a Contents segment boundary.
			for _, chunks := range [][]string{{tc.input}, strings.Split(tc.input, " ")} {
				f := readContent(t, contentSegments(chunks...))
				if f.Parsed != tc.valid || contentDiagnostic(f, "marked_text_crossing") == tc.valid {
					t.Fatal(f.Diagnostics)
				}
				if !tc.valid {
					for _, link := range f.Links {
						if link.Conclusive {
							t.Fatal("crossed nesting produced conclusive linkage")
						}
					}
				}
			}
		})
	}
}
