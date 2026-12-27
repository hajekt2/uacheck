package facts

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

// A string that is an object of its own is decoded once for all that have it, whatever leads
// to it. Every other one counts each time, and past the limit its answer is in doubt.
func TestActualTextWork(t *testing.T) {
	const size = 1000
	text := "(" + strings.Repeat("x", size) + ")"
	// Object 5 is the string, 6 the resources, and 7 to 9 are elements that only ParentTree
	// leads to. Two have the string of object 5 and one a string of its own.
	data := pdftest.Annotated("/ParentTree << /Nums [0 [7 0 R 8 0 R 9 0 R]] >>", []string{"/StructParents 0 /Resources 6 0 R"},
		text,
		"<< /Properties << /Shared << /ActualText 5 0 R >> /Again << /MCID 9 /ActualText 5 0 R >> /Direct << /ActualText "+text+" >> /Empty << /ActualText () >> >> >>",
		"<< /Type /StructElem /ActualText 5 0 R >>", "<< /Type /StructElem /ActualText 5 0 R >>", "<< /Type /StructElem /ActualText "+text+" >>")
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	resources, err := doc.PDF.SyntaxObject(t.Context(), pdf.Ref{Object: 6})
	if err != nil {
		t.Fatal(err)
	}
	r := newReplacedText(&source{ctx: t.Context(), doc: doc.PDF}, tree)
	texts := &r.parents.texts
	if used := maxActualTextBytes - texts.left; used != 2*size {
		t.Fatalf("the elements took %d bytes, want %d", used, 2*size)
	}
	mark := func(name string) pdf.TextReplacement {
		return r.replaces(pdf.ContentMark{Page: 1, Tag: "Span", Properties: pdf.SyntaxValue{Kind: "name", Name: name}, Resources: resources})
	}
	texts.left = 3 * size
	for range 100 {
		if a, b := mark("Shared"), mark("Again"); a != pdf.Replaced || b != pdf.Replaced {
			t.Fatal(a, b)
		}
	}
	if texts.left != 3*size {
		t.Errorf("a decoded object was decoded again: %d bytes left", texts.left)
	}
	for i := range 100 {
		want := pdf.Replaced
		if i >= 3 {
			want = pdf.ReplacementUnknown
		}
		if got := mark("Direct"); got != want {
			t.Fatalf("direct string, time %d: %v", i, got)
		}
	}
	if got := mark("Empty"); got != pdf.ReplacementUnknown || texts.left != 0 {
		t.Error(got, texts.left)
	}
	if got := mark("Shared"); got != pdf.Replaced {
		t.Errorf("a known answer past the limit: %v", got)
	}
	// Nothing is asked about a text that decides nothing.
	r = newReplacedText(&source{ctx: t.Context(), doc: doc.PDF}, tree)
	r.parents.texts.left = 0
	if got := mark("Direct"); got != pdf.ReplacementUnknown {
		t.Errorf("without bytes: %v", got)
	}
}
