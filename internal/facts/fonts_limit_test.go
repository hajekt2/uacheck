package facts_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/fonts"
)

// The names in Differences have steps of their own for the whole document. When these end,
// the rule for the names is undecided for the fonts that follow, and nothing else is: a
// later page keeps its failures, and so does a name that was read before.
func TestGlyphNamesTakeNothingFromLaterPages(t *testing.T) {
	const pages = 30 // more than the reader reads at a time
	const last = "<< /Type /Font /Subtype /TrueType /BaseFont /Last /FontDescriptor << /Type /FontDescriptor /Flags 32 >> /Encoding /StandardEncoding >>"
	font := func(n int) string {
		return fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /F%d /FontDescriptor << /Type /FontDescriptor /Flags 32 /FontFile2 %d 0 R >> /Encoding << /BaseEncoding /WinAnsiEncoding /Differences %d 0 R >> >>", n, pages+5, pages+6)
	}
	// An array costs 2 for each of its 21 values. One name in it is not listed.
	const array, cost = 21, 42
	list := []string{}
	for i := range pages {
		list = append(list, fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /F %d 0 R >> >>", pages+4, pages+7+i))
	}
	objects := []string{pdftest.Stream("", "BT /F 9 Tf (A) Tj ET"), pdftest.FontProgram(), "[65 " + strings.Repeat("/A ", array-2) + "/g1]"}
	for i := range pages - 1 {
		objects = append(objects, font(i+1))
	}
	data := pdftest.Annotated("", list, append(objects, last)...)

	for _, tt := range []struct {
		name          string
		steps         int
		failed, limit int // the number of fonts, from the first page on
	}{
		{"enough", (pages - 1) * cost, pages - 1, 0},
		{"for some fonts", 5*cost + cost - 1, 5, pages - 6},
		{"for one font", cost, 1, pages - 2},
		{"none", 0, 0, pages - 1},
	} {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.LimitGlyphNames(t.Context(), tt.steps); err != nil {
			t.Fatal(err)
		}
		run := func(judge func(context.Context, *facts.Document) (rule.Result, error)) rule.Result {
			t.Helper()
			r, err := judge(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			for i := range r.Findings {
				r.Findings[i].RuleID = r.RuleID
			}
			if err := r.Complete(t.Context()); err != nil { // finds the places
				t.Error(err)
			}
			return r
		}
		for name, r := range map[string]rule.Result{facts.WhyNoProgram: run(fonts.Embedded), "encoding-not-allowed": run(fonts.DeclaredEncoding)} {
			if r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Passed: pages - 1, Failed: 1}) || len(r.Findings) != 1 || r.Findings[0].Code != name || r.Findings[0].Location.Page != pages || r.Findings[0].Location.Font != "Last" {
				t.Errorf("%s, %s: %+v", tt.name, name, r)
			}
		}
		if r := run(fonts.NoEncoding); r.Outcome != rule.OutcomeNotApplicable || len(r.Findings) != 0 {
			t.Errorf("%s: %+v", tt.name, r)
		}
		names := run(fonts.StandardGlyphNames)
		if want := map[bool]rule.Outcome{true: rule.OutcomeFail, false: rule.OutcomeUndecided}[tt.failed > 0]; names.Outcome != want || names.Counts.Failed != tt.failed || len(names.Findings) != tt.failed+tt.limit {
			t.Errorf("%s: %+v", tt.name, names)
		}
		for i, f := range names.Findings {
			want := "glyph-name-not-listed"
			if f.Location.Page > tt.failed {
				want = facts.WhyNamesLimit
			}
			if f.Code != want {
				t.Errorf("%s, finding %d: %s on page %d", tt.name, i, f.Code, f.Location.Page)
			}
		}
	}
}

// The data of CMaps has steps of its own too. Fonts that share a CMap take them once, and
// those that read the same stream as ToUnicode need no step of the others.
func TestCMapsTakeNothingFromLaterPages(t *testing.T) {
	const pages = 30
	const cmap = "/CMapName /A def /WMode 0 def /H usecmap 1 begincidrange <00> <FF> 0 endcidrange"
	open := func(shared bool) *facts.Document {
		t.Helper()
		list, objects := []string{}, []string{pdftest.Stream("", "BT /F 9 Tf (A) Tj ET")}
		for i := range pages {
			list = append(list, fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /F %d 0 R >> >>", pages+4, pages+5+i))
			n := pages + 5 + pages
			if !shared {
				n += i
			}
			encoding := fmt.Sprintf("%d 0 R", n)
			if i == pages-1 {
				encoding, n = "/Unknown", pages+5+pages
			}
			objects = append(objects, fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /F%d /Encoding %s /ToUnicode %d 0 R /DescendantFonts [<< /Subtype /CIDFontType0 >>] >>", i+1, encoding, n))
		}
		for range pages - 1 {
			objects = append(objects, pdftest.Stream("/WMode 1 /UseCMap /Other", "begincmap "+cmap+" endcmap"))
		}
		doc, err := facts.Open(t.Context(), pdftest.Annotated("", list, objects...))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	own, shared := open(false), open(true)
	// decided returns how many fonts have a wrong writing mode with these steps.
	decided := func(doc *facts.Document, steps int) int {
		t.Helper()
		if err := doc.LimitCMaps(t.Context(), steps, 0); err != nil {
			t.Fatal(err)
		}
		run := func(judge func(context.Context, *facts.Document) (rule.Result, error)) rule.Result {
			t.Helper()
			r, err := judge(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		if r := run(fonts.Embedded); r.Counts != (rule.Counts{Failed: pages}) || len(r.Findings) != pages {
			t.Errorf("%d steps, embedding: %+v", steps, r)
		}
		// UseCMap is in the dictionary, so it does not depend on the data.
		if r := run(fonts.EmbeddedCMap); r.Counts != (rule.Counts{Failed: pages}) || len(r.Findings) != pages {
			t.Errorf("%d steps, embedded CMaps: %+v", steps, r)
		}
		r := run(fonts.SameWritingMode)
		for i, f := range r.Findings {
			want := "writing-modes-differ"
			if i >= r.Counts.Failed {
				want = facts.WhyCMapLimit
			}
			if f.Code != want {
				t.Errorf("%d steps, finding %d: %s, want %s", steps, i, f.Code, want)
			}
		}
		if len(r.Findings) != pages-1 {
			t.Errorf("%d steps: %+v", steps, r)
		}
		return r.Counts.Failed
	}
	one := 0
	for one < 1000 && decided(own, one) == 0 {
		one++
	}
	if one < 10 || one == 1000 {
		t.Fatalf("a CMap takes %d steps", one)
	}
	for _, tt := range []struct {
		name  string
		doc   *facts.Document
		steps int
		want  int
	}{
		{"none", shared, 0, 0},
		{"one CMap for all", shared, one, pages - 1},
		{"one of many", own, one, 1},
		{"some of them", own, 14 * one, 14},
		{"all", own, 2 * pages * one, pages - 1},
	} {
		if got := decided(tt.doc, tt.steps); got != tt.want {
			t.Errorf("%s: %d fonts are decided, want %d", tt.name, got, tt.want)
		}
	}
}

// ToUnicode CMaps end their own steps only. Without them the rule about references is
// undecided for the font, and a later font still fails.
func TestStepsForToUnicode(t *testing.T) {
	const pages = 10
	list, objects := []string{}, []string{pdftest.Stream("", "BT /F 9 Tf (A) Tj ET")}
	for i := range pages {
		list = append(list, fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /F %d 0 R >> >>", pages+4, pages+5+2*i))
		encoding := "/Identity-H"
		if i == pages-1 {
			encoding = fmt.Sprintf("%d 0 R", pages+6+2*i)
		}
		objects = append(objects, fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /F%d /Encoding %s /ToUnicode %d 0 R /DescendantFonts [<< /Subtype /CIDFontType0 >>] >>", i+1, encoding, pages+6+2*i))
		uses := ""
		if i == pages-1 {
			uses = "/Other usecmap"
		}
		objects = append(objects, pdftest.Stream("", "begincmap "+uses+" 1 beginbfchar <41> <0041> endbfchar endcmap"))
	}
	doc, err := facts.Open(t.Context(), pdftest.Annotated("", list, objects...))
	if err != nil {
		t.Fatal(err)
	}
	for steps, limit := range map[int]int{0: pages - 1, 1000: 0} {
		if err := doc.LimitCMaps(t.Context(), 1000, steps); err != nil {
			t.Fatal(err)
		}
		r, err := fonts.PredefinedReferences(t.Context(), doc)
		if err != nil || r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Failed: 1}) || len(r.Findings) != 1+limit {
			t.Fatalf("%d steps: %+v %v", steps, r, err)
		}
		for i, f := range r.Findings {
			want := facts.WhyCMapLimit
			if i == len(r.Findings)-1 {
				want = "cmap-reference-not-predefined"
			}
			if f.Code != want {
				t.Errorf("%d steps, finding %d: %s, want %s", steps, i, f.Code, want)
			}
		}
		if r, err := fonts.EmbeddedCMap(t.Context(), doc); err != nil || r.Counts != (rule.Counts{Passed: pages - 1, Failed: 1}) || len(r.Findings) != 1 {
			t.Errorf("%d steps, embedded CMaps: %+v %v", steps, r, err)
		}
	}
}
