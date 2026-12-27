package facts_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/fonts"
)

// otherFontRules are those that do not ask what an ActualText replaces.
var otherFontRules = []func(context.Context, *facts.Document) (rule.Result, error){
	fonts.Embedded, fonts.DeclaredEncoding, fonts.StandardGlyphNames, fonts.NoEncoding,
	fonts.SameRegistry, fonts.SameOrdering, fonts.SupplementNotLower, fonts.GlyphMap,
	fonts.EmbeddedCMap, fonts.PredefinedReferences, fonts.SameWritingMode,
}

// sharedStamps builds pages that share the appearance of a stamp and a soft mask. The last
// page has an appearance of its own too, with a font that is not embedded. The annotation of
// each page is in an element with the entries for that page.
func sharedStamps(entries ...string) []byte {
	// Objects 4 and on are the pages, then: a font with a program, one without, the shared
	// appearance, a form of the last page only, the mask, the program, and for each page an
	// annotation and its element, and the last annotation.
	n := len(entries)
	first := 4 + n
	form := func(font int, code string) string {
		return pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Group << /S /Transparency >> /Resources << /Font << /F %d 0 R >> >>", font),
			"BT /F 9 Tf "+code+" Tj ET")
	}
	objects := []string{
		fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /A /Encoding /WinAnsiEncoding /FirstChar 13 /LastChar 13 /Widths [500] /FontDescriptor << /Type /FontDescriptor /FontName /A /Flags 32 /FontFile2 %d 0 R >> >>", first+5),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		// Only the shared appearance has a code that the encoding gives no character.
		form(first, "<0d>"), form(first+1, "<41>"), form(first, "<41>"),
		pdftest.Stream("", "not a real program"),
	}
	var pages, kids, numbers []string
	last := first + 6 + 2*n
	for i, e := range entries {
		annot, element := first+6+2*i, first+7+2*i
		annots := fmt.Sprintf("%d 0 R", annot)
		if i == n-1 {
			annots += fmt.Sprintf(" %d 0 R", last)
		}
		pages = append(pages, fmt.Sprintf("/Annots [%s] /Resources << /ExtGState << /G << /SMask << /S /Alpha /G %d 0 R >> >> >> >>", annots, first+4))
		kids = append(kids, fmt.Sprintf("%d 0 R", element))
		numbers = append(numbers, fmt.Sprintf("%d %d 0 R", i, element))
		objects = append(objects, fmt.Sprintf("<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /StructParent %d /AP << /N %d 0 R >> >>", i, first+2),
			fmt.Sprintf("<< /Type /StructElem /S /Annot /P 3 0 R %s /K << /Type /OBJR /Pg %d 0 R /Obj %d 0 R >> >>", e, 4+i, annot))
	}
	objects = append(objects, fmt.Sprintf("<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N %d 0 R >> >>", first+3))
	return pdftest.Annotated("/K ["+strings.Join(kids, " ")+"] /ParentTree << /Nums ["+strings.Join(numbers, " ")+"] >>", pages, objects...)
}

func readWith(t *testing.T, data []byte, steps, elsewhere int) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.LimitReads(t.Context(), steps, elsewhere); err != nil {
		t.Fatal(err)
	}
	return doc
}

// completed is a result as a report has it, with the place of each finding.
func completed(t *testing.T, doc *facts.Document, run func(context.Context, *facts.Document) (rule.Result, error)) rule.Result {
	t.Helper()
	r, err := run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.Findings {
		r.Findings[i].RuleID = r.RuleID
	}
	if err := r.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	return r
}

// results are those of the other font rules as a report writes them.
func results(t *testing.T, doc *facts.Document) []string {
	t.Helper()
	var all []string
	for _, run := range otherFontRules {
		data, err := json.Marshal(completed(t, doc, run))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, string(data))
	}
	return all
}

// Reading a shared drawing again for what is replaced on another page takes no step from the
// fonts, whatever their number: each rule that does not ask about it answers as for the same
// file without any ActualText, also about what is read last.
func TestReplacedTextTakesNoFontSteps(t *testing.T) {
	const with, without = "/ActualText (x)", "/E (x)"
	for name, entries := range map[string][]string{
		"replaced first": {with, without, without, without},
		"replaced last":  {without, without, without, with},
		"all but one":    {with, with, without, with},
		"all":            {with, with, with, with},
	} {
		replaced := sharedStamps(entries...)
		var none []string
		for range entries {
			none = append(none, without)
		}
		// Each budget reads the fonts of the same two files anew.
		plain, other := readWith(t, sharedStamps(none...), 0, 0), readWith(t, replaced, 0, 0)
		decided := 0
		for steps := 0; decided < 3; steps++ {
			if steps > 2000 {
				t.Fatalf("%s: not all read with %d steps", name, steps)
			}
			for _, doc := range []*facts.Document{plain, other} {
				if err := doc.LimitReads(t.Context(), steps, 1<<20); err != nil {
					t.Fatal(err)
				}
			}
			want, got := results(t, plain), results(t, other)
			if !slices.Equal(got, want) {
				t.Fatalf("%s, %d steps:\n%+v\nwant\n%+v", name, steps, got, want)
			}
			if strings.Contains(want[0], `"outcome":"fail"`) && !strings.Contains(want[0], `"outcome":"undecided"`) {
				decided++ // the font that is read last is not embedded
			}
		}
	}
}

// Running out of the steps for reading a drawing again leaves only the Unicode rule without an
// answer, and only about codes that are not known to be plain.
func TestStepsForSharedDrawings(t *testing.T) {
	const with, without = "/ActualText (x)", "/E (x)"
	const (
		plain = "fail code-without-unicode on page "
		doubt = "undecided " + facts.WhyReplacement + " on page "
	)
	for _, tt := range []struct {
		name    string
		entries []string
		want    string
		none    string // the answer without any step for it
	}{
		{"plain on the first page", []string{without, with, with}, plain + "1", plain + "1"},
		{"plain on a later page", []string{with, with, without}, plain + "3", doubt + "2"},
		{"replaced on all", []string{with, with, with}, "pass", doubt + "2"},
	} {
		data := sharedStamps(tt.entries...)
		full := results(t, readWith(t, data, facts.MaxFontSteps, 1<<20))
		answer := func(elsewhere int) string {
			doc := readWith(t, data, facts.MaxFontSteps, elsewhere)
			r := completed(t, doc, fonts.Unicode)
			if got := results(t, doc); !slices.Equal(got, full) {
				t.Fatalf("%s, %d steps: %+v", tt.name, elsewhere, got)
			}
			got := string(r.Outcome)
			for _, f := range r.Findings {
				got += fmt.Sprintf(" %s on page %d", f.Code, f.Location.Page)
			}
			return got
		}
		if got := answer(0); got != tt.none {
			t.Errorf("%s without steps: %q, want %q", tt.name, got, tt.none)
		}
		if got := answer(1 << 20); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
		for steps := range 200 {
			if got := answer(steps); got != tt.want && got != tt.none && !strings.HasPrefix(got, doubt) {
				t.Errorf("%s, %d steps: %q", tt.name, steps, got)
			}
		}
	}
}

// A stop at any place, also in the reads for replaced text, is no property of the file, and
// the next question gets the full answer.
func TestStopWhileReadingSharedDrawings(t *testing.T) {
	doc, err := facts.Open(t.Context(), sharedStamps("/ActualText (x)", "/ActualText (x)", "/E (x)"))
	if err != nil {
		t.Fatal(err)
	}
	for left := 0; ; left++ {
		list, err := doc.Fonts(&stopAfter{t.Context(), left})
		if err == nil {
			r := completed(t, doc, fonts.Unicode)
			if left < 10 || len(list.Gaps) > 0 || len(r.Findings) != 1 || r.Findings[0].Location.Page != 3 || r.Outcome != rule.OutcomeFail {
				t.Errorf("after %d questions: %+v", left, r)
			}
			return
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
}

type stopAfter struct {
	context.Context
	left int
}

func (s *stopAfter) Err() error {
	if s.left--; s.left < 0 {
		return context.Canceled
	}
	return nil
}

// A soft mask inside a soft mask is read apart too. What it shows may not be painted, so it
// proves no failure, and the other font rules answer the same whatever the tree says.
func TestReplacedTextInNestedMasks(t *testing.T) {
	// Objects 4 to 6 are the pages, then their content, the outer mask, the inner one, its
	// font, and the element that has the inner mask on page 1.
	build := func(entries string) []byte {
		page := "/Contents 7 0 R /Resources << /ExtGState << /G << /SMask << /S /Alpha /G 8 0 R >> >> >> >>"
		form := func(resources, content string) string {
			return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Group << /S /Transparency >> /Resources << "+resources+" >>", content)
		}
		return pdftest.Annotated("/K [11 0 R]", []string{page, page, page},
			pdftest.Stream("", "/G gs 0 0 9 9 re f"),
			form("/ExtGState << /H << /SMask << /S /Alpha /G 9 0 R >> >> >>", "/H gs 0 0 9 9 re f"),
			form("/Font << /F 10 0 R >>", "BT /F 9 Tf <0d> Tj ET"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /StructElem /S /Span /P 3 0 R "+entries+" /K << /Type /OBJR /Pg 4 0 R /Obj 9 0 R >> >>")
	}
	var want []string
	for _, tt := range []struct {
		entries         string
		elsewhere, page int
	}{
		{"/E (x)", 1 << 20, 1},
		{"/ActualText (x)", 1 << 20, 2},
		{"/ActualText (x)", 0, 2},
	} {
		doc := readWith(t, build(tt.entries), facts.MaxFontSteps, tt.elsewhere)
		if got := results(t, doc); want == nil {
			want = got
		} else if !slices.Equal(got, want) {
			t.Errorf("%+v: %+v", tt, got)
		}
		r := completed(t, doc, fonts.Unicode)
		if len(r.Findings) != 1 || r.Findings[0].Code != facts.WhyFontUse || r.Findings[0].Location.Page != tt.page {
			t.Errorf("%+v: %+v", tt, r)
		}
	}
}

// Two drawings of one font are replaced on all their pages. Without steps to see that, the
// font is in doubt on the first page that was not read, which is of the drawing that was
// noted second. So it is for appearances and for soft masks.
func TestMissedPagesOfSharedFonts(t *testing.T) {
	// Objects 4 to 7 are the pages, then the font, the two drawings, the content of the
	// masked pages, and for each page an element, and for the appearances an annotation.
	build := func(mask bool) []byte {
		form := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Group << /S /Transparency >> /Resources << /Font << /F 8 0 R >> >>", "BT /F 9 Tf <0d> Tj ET")
		objects := []string{"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>", form, form, pdftest.Stream("", "/G gs 0 0 9 9 re f")}
		var pages, kids []string
		for i := range 4 {
			drawing := 9 // on pages 1 and 4, and the other one on pages 2 and 3
			if i == 1 || i == 2 {
				drawing = 10
			}
			element := 12 + 2*i
			object := drawing
			if mask {
				pages = append(pages, fmt.Sprintf("/Contents 11 0 R /Resources << /ExtGState << /G << /SMask << /S /Alpha /G %d 0 R >> >> >> >>", drawing))
			} else {
				object = element + 1
				pages = append(pages, fmt.Sprintf("/Annots [%d 0 R]", object))
			}
			kids = append(kids, fmt.Sprintf("%d 0 R", element))
			objects = append(objects, fmt.Sprintf("<< /Type /StructElem /S /Span /P 3 0 R /ActualText (x) /K << /Type /OBJR /Pg %d 0 R /Obj %d 0 R >> >>", 4+i, object),
				fmt.Sprintf("<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N %d 0 R >> >>", drawing))
		}
		return pdftest.Annotated("/K ["+strings.Join(kids, " ")+"]", pages, objects...)
	}
	for _, tt := range []struct {
		mask bool
		code string
	}{{false, facts.WhyReplacement}, {true, facts.WhyFontUse}} {
		data := build(tt.mask)
		if r := completed(t, readWith(t, data, facts.MaxFontSteps, 1<<20), fonts.Unicode); r.Outcome != rule.OutcomePass {
			t.Errorf("mask %v: %+v", tt.mask, r)
		}
		r := completed(t, readWith(t, data, facts.MaxFontSteps, 0), fonts.Unicode)
		if len(r.Findings) != 1 || r.Findings[0].Code != tt.code || r.Findings[0].Location.Page != 3 {
			t.Errorf("mask %v without steps: %+v", tt.mask, r)
		}
	}
}
