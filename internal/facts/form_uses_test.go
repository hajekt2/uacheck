package facts_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/annotations"
	"ua1.dev/uacheck/internal/rules/document"
)

// The steps for appearances, patterns, glyphs and soft masks are for the whole document. Wherever
// they end, a form that is not known to be used once does not pass.
func TestFormUsesSteps(t *testing.T) {
	const form, named = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] ", "/Resources << /XObject << /X 9 0 R >> >>"
	data := pdftest.Annotated("/K 8 0 R", []string{"/Contents 5 0 R /Resources << /Pattern << /P 10 0 R >> /Font << /F 11 0 R >> /ExtGState << /G << /SMask << /G 14 0 R >> >> >> >> /Annots [6 0 R]"},
		pdftest.Stream("", "/G gs BT /F 9 Tf (a) Tj ET /Pattern cs /P scn 0 0 9 9 re f"),
		"<< /Subtype /Square /AP << /N 7 0 R >> >>", pdftest.Stream(form, "0 0 9 9 re f"),
		"<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm 9 0 R /MCID 0 >> >>",
		pdftest.Stream(form, "/P << /MCID 0 >> BDC 0 0 9 9 re f EMC"),
		pdftest.Stream("/PatternType 1 "+named, "/X Do"),
		"<< /Type /Font /Subtype /Type3 /CharProcs << /a 12 0 R /b 13 0 R >> /Resources << >> >>", pdftest.Stream("", "9 0 d0"), pdftest.Stream("", "9 0 d0"),
		pdftest.Stream(form, "0 0 9 9 re f"))
	limited, enough := 0, 0
	for steps := 0; enough < 3; steps++ {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.LimitForms(t.Context(), steps); err != nil {
			t.Fatal(err)
		}
		r, err := document.FormContentUsedOnce(t.Context(), doc)
		if err != nil || r.Outcome != rule.OutcomeUndecided || steps > 10_000 {
			t.Fatalf("%d steps: %+v, %v", steps, r, err)
		}
		if last := r.Findings[len(r.Findings)-1].Code; last == facts.WhyContentLimit {
			limited++
		} else if enough++; last != "tagged-form-in-pattern" || len(r.Findings) != 1 {
			t.Fatalf("%d steps: %+v", steps, r.Findings)
		}
	}
	if limited < 10 {
		t.Errorf("only %d numbers of steps are too small", limited)
	}
}

// The same without a pattern, font or graphics state. The page paints the form too, so what an
// appearance paints last must not get lost. Another one stands before it.
func TestFormUsesStepsOfAppearances(t *testing.T) {
	const form = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] "
	names := "/Resources << /XObject << /X 9 0 R /Y 10 0 R >> >>"
	data := pdftest.Annotated("/K 8 0 R", []string{"/Contents 5 0 R " + names + " /Annots [6 0 R]"}, pdftest.Stream("", "/X Do"),
		"<< /Subtype /Square /AP << /N << /A 10 0 R /B 7 0 R >> >> >>", pdftest.Stream(form+names, "/Y Do /X Do"),
		"<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm 9 0 R /MCID 0 >> >>",
		pdftest.Stream(form, "/P << /MCID 0 >> BDC 0 0 9 9 re f EMC"), pdftest.Stream(form, "0 0 9 9 re f"))
	limited, enough := 0, 0
	for steps := 0; enough < 3; steps++ {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.LimitForms(t.Context(), steps); err != nil {
			t.Fatal(err)
		}
		r, err := document.FormContentUsedOnce(t.Context(), doc)
		if err != nil || r.Outcome != rule.OutcomeUndecided && r.Outcome != rule.OutcomeFail || steps > 10_000 {
			t.Fatalf("%d steps: %+v, %v", steps, r, err)
		}
		if last := r.Findings[len(r.Findings)-1].Code; last == facts.WhyContentLimit {
			limited++
		} else if enough++; last != "tagged-form-reused" || len(r.Findings) != 1 {
			t.Fatalf("%d steps: %+v", steps, r.Findings)
		}
	}
	if limited < 10 {
		t.Errorf("only %d numbers of steps are too small", limited)
	}
}

// Many appearances share one number of names, and what is kept does not grow with the number of
// pages and annotations that show the same one.
func TestFormUsesOfManyAppearances(t *testing.T) {
	const form = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /ExtGState << /G << >> >> >>"
	names := func(from, to int) string {
		var b strings.Builder
		for i := from; i < to; i++ {
			fmt.Fprintf(&b, "/N%d gs ", i)
		}
		return b.String()
	}
	run := func(data []byte) rule.Result {
		t.Helper()
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		r, err := document.FormContentUsedOnce(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// No appearance alone has too many names.
	const each = 60_000
	for _, tt := range []struct {
		appearances int
		want        rule.Outcome
	}{{3, rule.OutcomePass}, {4, rule.OutcomeUndecided}} {
		var annots strings.Builder
		var objects []string
		for i := range tt.appearances {
			fmt.Fprintf(&annots, "<< /Subtype /Square /AP << /N %d 0 R >> >> ", 5+i)
			objects = append(objects, pdftest.Stream(form, names(i*each, (i+1)*each)))
		}
		r := run(pdftest.Annotated("", []string{"/Annots [" + annots.String() + "]"}, objects...))
		if r.Outcome != tt.want || r.Counts.Passed != tt.appearances {
			t.Errorf("%d appearances: %s %+v", tt.appearances, r.Outcome, r.Counts)
		}
		if tt.want == rule.OutcomeUndecided && (len(r.Findings) != 1 || r.Findings[0].Code != facts.WhyContentLimit) {
			t.Errorf("%d appearances: %+v", tt.appearances, r.Findings)
		}
	}

	// 30,000 annotations on 1,000 pages have one appearance.
	const pages, perPage, chosen = 1000, 30, 2000
	list := make([]string, pages)
	for i := range list {
		list[i] = "/Annots [" + strings.Repeat("<< /Subtype /Square /AP << /N 1004 0 R >> >> ", perPage) + "]"
	}
	var numbered strings.Builder
	for i := range chosen {
		fmt.Fprintf(&numbered, "/P << /MCID %d >> BDC EMC ", i)
	}
	for name, stream := range map[string]string{
		"names":       pdftest.Stream(form, names(0, chosen)),
		"identifiers": pdftest.Stream(form, numbered.String()),
	} {
		doc, err := facts.Open(t.Context(), pdftest.Annotated("", list, stream))
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.LimitForms(t.Context(), 1); err != nil { // the pages, annotations and elements are read now
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if err := doc.LimitForms(t.Context(), 16<<20); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		if got := after.TotalAlloc - before.TotalAlloc; got > 32<<20 { // one read for each page takes over 300 MiB
			t.Errorf("%s: %d MiB for one appearance", name, got>>20)
		}
		if r, err := document.FormContentUsedOnce(t.Context(), doc); err != nil || r.Outcome != rule.OutcomePass || r.Counts.Passed != 1 {
			t.Errorf("%s: %s %+v, %v", name, r.Outcome, r.Counts, err)
		}
	}
}

// statesOnPages has printer's marks with the same number of states on each of the pages. The last page
// has other properties by the name M. The element has the mark 0 of the first state.
func statesOnPages(marks, pages, states int, content, last string) []byte {
	var list, objects []string
	mark := 4 + pages
	var ap strings.Builder
	for i := range states {
		fmt.Fprintf(&ap, "/S%d %d 0 R ", i, mark+2+i)
		objects = append(objects, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", content))
	}
	for range marks - 1 {
		objects = append(objects, "<< /Subtype /PrinterMark /AP << /N << "+ap.String()+" >> >> >>")
	}
	var more strings.Builder // the first one is an object of its own
	for i := range marks - 1 {
		fmt.Fprintf(&more, "%d 0 R ", mark+2+states+i)
	}
	for i := range pages {
		properties := "<< >>"
		if i == pages-1 {
			properties = last
		}
		list = append(list, fmt.Sprintf("/Annots [%d 0 R %s] /Resources << /Properties << /M %s >> >>", mark, more.String(), properties))
	}
	return pdftest.Annotated(fmt.Sprintf("/K %d 0 R", mark+1), list, append([]string{
		"<< /Subtype /PrinterMark /AP << /N << " + ap.String() + " >> >> >>",
		fmt.Sprintf("<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm %d 0 R /MCID 0 >> >>", mark+2),
	}, objects...)...)
}

// The work and what is kept do not grow with the number of pages times that of the states of an
// appearance, unless these look something up in the resources of the page. Then the steps end.
func TestStatesOnManyPages(t *testing.T) {
	for _, tt := range []struct {
		name, content string
		marks         int
		pages, states int
		steps         int
		want          rule.Outcome
		mebibytes     uint64
	}{
		{"the same on each page", "/Artifact BMC 0 0 1 1 re f EMC", 1, 1500, 1500, 1 << 20, rule.OutcomePass, 40},
		{"names of the page", "/Artifact /M BDC EMC", 1, 100, 100, 600_000, rule.OutcomePass, 80},
		{"names of the page, read again for each mark", "/Artifact /M BDC EMC", 100, 100, 100, 1 << 20, rule.OutcomeUndecided, 80},
		{"many names of the page", "/Artifact /M BDC EMC", 1, 300, 300, 1 << 20, rule.OutcomeUndecided, 160},
	} {
		doc, err := facts.Open(t.Context(), statesOnPages(tt.marks, tt.pages, tt.states, tt.content, "<< >>"))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(doc.LimitForms(t.Context(), 1), doc.LimitPrinterMarks(t.Context(), 1)); err != nil { // everything else is read now
			t.Fatal(err)
		}
		for name, read := range map[string]func(context.Context, int) error{"forms": doc.LimitForms, "marks": doc.LimitPrinterMarks} {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			if err := read(t.Context(), tt.steps); err != nil {
				t.Fatal(err)
			}
			runtime.ReadMemStats(&after)
			got := (after.TotalAlloc - before.TotalAlloc) >> 20
			t.Logf("%s, %s: %d MiB", tt.name, name, got)
			if got > tt.mebibytes {
				t.Errorf("%s, %s: %d MiB, want at most %d", tt.name, name, got, tt.mebibytes)
			}
		}
		forms, err := document.FormContentUsedOnce(t.Context(), doc)
		if err != nil || forms.Outcome != tt.want {
			t.Errorf("%s, forms: %s, %v", tt.name, forms.Outcome, err)
		}
		marks, err := annotations.PrinterMarkAppearance(t.Context(), doc)
		if err != nil || marks.Outcome != tt.want {
			t.Errorf("%s, marks: %s, %v", tt.name, marks.Outcome, err)
		}
		if tt.want == rule.OutcomeUndecided && len(forms.Findings)*len(marks.Findings) > 0 && (forms.Findings[0].Code != facts.WhyContentLimit || marks.Findings[0].Code != facts.WhyContentLimit) {
			t.Errorf("%s: %+v %+v", tt.name, forms.Findings[0], marks.Findings[0])
		}
	}
}

// Wherever the steps end, a mark does not pass when its appearance belongs to an element on the
// last page only. Neither does it when another mark has read the same appearance before.
func TestPrinterMarkSteps(t *testing.T) {
	one := statesOnPages(1, 4, 2, "/Artifact /M BDC 0 0 1 1 re f EMC", "<< /MCID 0 >>")
	const again = "<< /Subtype /PrinterMark /Rect [1 1 2 2] /AP << /N 9 0 R >> >>"
	page := func(m string) string {
		return "/Annots [6 0 R 7 0 R] /Resources << /Properties << /M " + m + " >> >>"
	}
	two := pdftest.Annotated("/K 8 0 R", []string{page("<< >>"), page("<< /MCID 0 >>")}, again, again,
		"<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm 9 0 R /MCID 0 >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", "/Artifact /M BDC 0 0 1 1 re f EMC"))
	for name, tt := range map[string]struct {
		data  []byte
		marks int
	}{"one mark": {one, 1}, "two marks": {two, 2}} {
		limited, enough := 0, 0
		for steps := 0; enough < 3; steps++ {
			doc, err := facts.Open(t.Context(), tt.data)
			if err != nil {
				t.Fatal(err)
			}
			if err := doc.LimitPrinterMarks(t.Context(), steps); err != nil {
				t.Fatal(err)
			}
			r, err := annotations.PrinterMarkAppearance(t.Context(), doc)
			if err != nil || r.Counts.Passed > 0 || len(r.Findings) != tt.marks || steps > 10_000 {
				t.Fatalf("%s, %d steps: %+v, %v", name, steps, r, err)
			}
			if r.Counts.Failed == tt.marks {
				enough++
			} else if limited++; enough > 0 {
				t.Errorf("%s: %d steps are not enough, but fewer are", name, steps)
			}
		}
		if limited < 100 {
			t.Errorf("%s: only %d numbers of steps are too small", name, limited)
		}
	}
}
