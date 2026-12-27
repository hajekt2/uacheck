package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// taggedPages builds a document with a page for each of the contents. The object of
// page n is 5+3n. The parent tree names the elements of a page in their order, also
// those whose own entries name no page.
func taggedPages(contents []string, elements []pageElement) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"",
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [%s] >> >>",
		"",
	}
	var pages, kids, nums strings.Builder
	first := len(objects) + 3*len(contents) + 1
	for n, content := range contents {
		fmt.Fprintf(&pages, "%d 0 R ", 5+3*n)
		fmt.Fprintf(&nums, "%d %d 0 R ", n, 7+3*n)
		var owners strings.Builder
		for i, e := range elements {
			if e.page == n {
				fmt.Fprintf(&owners, "%d 0 R ", first+i)
			}
		}
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /StructParents %d /Contents %d 0 R /Resources << /Font << /F << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> >> >>", n, 6+3*n),
			pdftest.Stream("", content), "["+owners.String()+"]")
	}
	for i, e := range elements {
		fmt.Fprintf(&kids, "%d 0 R ", first+i)
		objects = append(objects, "<< /Type /StructElem /P 4 0 R "+e.entries+" >>")
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", pages.String(), len(contents))
	objects[2] = fmt.Sprintf(objects[2], nums.String())
	objects[3] = "<< /Type /StructElem /S /Document /P 3 0 R /K [" + kids.String() + "] >>"
	return pdftest.Serialize(objects)
}

// pageElement is the element for the next marked item (MCID) of a page.
type pageElement struct {
	page    int
	entries string
}

// The page of marked content comes from its reference or from the element that holds it
// (ISO 32000-1, 14.7.4.2). Without one, the rules about that link are undecided. What
// other rules found stays: a failure is not lost and a count does not shrink.
func TestMissingPageKeepsOtherAnswers(t *testing.T) {
	const content = "/P << /MCID 0 >> BDC BT /F 9 Tf (One) Tj (Two) Tj ET EMC " +
		"/Figure << /MCID 1 >> BDC 0 0 9 9 re f EMC " +
		"/Figure << /MCID 2 >> BDC 20 0 9 9 re f EMC " +
		"/Artifact BMC 0 50 m 90 50 l S EMC " +
		"BT /F 9 Tf (Loose) Tj ET 40 0 9 9 re f"
	// The first figure always has a page, and the second one as given.
	document := func(second string) []byte {
		return taggedPages([]string{content}, []pageElement{
			{0, "/S /P /Pg 5 0 R /K 0"}, {0, "/S /Figure /Pg 5 0 R /Alt () /K 1"}, {0, "/S /Figure " + second}})
	}
	const pass, fail, idle, undecided = rule.OutcomePass, rule.OutcomeFail, rule.OutcomeNotApplicable, rule.OutcomeUndecided
	type answer struct {
		outcome  rule.Outcome
		counts   rule.Counts
		findings string
	}
	always := map[string]answer{
		"figure-alternative-text":     {fail, rule.Counts{Failed: 2}, "fail alternative-text-empty, fail alternative-text-missing"},
		"artifact-content-not-tagged": {pass, rule.Counts{Passed: 3}, ""},
		// The file, its structure and the page: a missing page link is no matter of syntax.
		"pdf-syntax": {pass, rule.Counts{Passed: 3}, ""},
	}
	known := map[string]answer{
		"content-tagged-or-artifact":           {fail, rule.Counts{Passed: 5, Failed: 2}, "fail untagged-text, fail untagged-path"},
		"figure-bounding-box":                  {fail, rule.Counts{Failed: 2}, "fail bounding-box-missing, fail bounding-box-missing"},
		"structure-elements-well-formed":       {pass, rule.Counts{Passed: 7}, ""},
		"structure-elements-know-their-parent": {pass, rule.Counts{Passed: 4}, ""},
		"parent-tree-matches-pages":            {pass, rule.Counts{Passed: 3}, ""},
	}
	missing := func(wellFormedCode string) map[string]answer {
		return map[string]answer{
			"content-tagged-or-artifact":           {fail, rule.Counts{Passed: 4, Failed: 2}, "fail untagged-text, fail untagged-path, undecided page-unknown"},
			"figure-bounding-box":                  {fail, rule.Counts{Failed: 1}, "fail bounding-box-missing, undecided figure-pages-unknown"},
			"structure-elements-well-formed":       {rule.OutcomeWarn, rule.Counts{Passed: 6, Warned: 1}, "warn " + wellFormedCode},
			"structure-elements-know-their-parent": {pass, rule.Counts{Passed: 4}, ""},
			"parent-tree-matches-pages":            {undecided, rule.Counts{Passed: 2}, "undecided mcid-page-missing"},
		}
	}
	for _, tt := range []struct {
		name, second string
		want         map[string]answer
	}{
		{"on the element", "/Pg 5 0 R /K 2", known},
		{"on the reference", "/K << /Type /MCR /Pg 5 0 R /MCID 2 >>", known},
		{"nowhere", "/K 2", missing("mcid-missing-page")},
		{"null", "/Pg null /K 2", missing("mcid-missing-page")},
		{"not on the reference either", "/K << /Type /MCR /MCID 2 >>", missing("mcr-missing-page")},
	} {
		results := runOn(t, document(tt.second))
		for _, wants := range []map[string]answer{always, tt.want} {
			for id, want := range wants {
				r := results[id]
				var found []string
				for _, f := range r.Findings {
					found = append(found, string(f.Outcome)+" "+f.Code)
				}
				if got := (answer{r.Outcome, r.Counts, strings.Join(found, ", ")}); got != want {
					t.Errorf("page %s: %s is %+v, want %+v", tt.name, id, got, want)
				}
			}
		}
	}
}

// Every piece of loose content counts, however many there are, on one page or several.
func TestLooseContentIsCountedCompletely(t *testing.T) {
	for _, tt := range []struct{ pages, texts, lines int }{
		{1, 4999, 1},
		{1, 5000, 1},
		{1, 1, 5000},
		{4, 1500, 30},
		{4, 1500, 31},
		{4, 1501, 30},
	} {
		for _, page := range []string{"/Pg 5 0 R", ""} {
			// Two marked texts and an artifact on every page are no loose content.
			content := "/P << /MCID 0 >> BDC BT /F 9 Tf (One) Tj (Two) Tj ET EMC /Artifact BMC 0 9 m 9 9 l S EMC " +
				"BT /F 9 Tf " + strings.Repeat("(A) Tj ", tt.texts) + "ET " + strings.Repeat("0 0 m 9 9 l S ", tt.lines)
			var elements []pageElement
			for n := range tt.pages {
				entries := fmt.Sprintf("/S /P /Pg %d 0 R /K 0", 5+3*n)
				if n == 0 {
					entries = "/S /P /K 0 " + page
				}
				elements = append(elements, pageElement{n, entries})
			}
			results := runOn(t, taggedPages(slices.Repeat([]string{content}, tt.pages), elements))
			if got, want := results["parent-tree-matches-pages"].Outcome == rule.OutcomeUndecided, page == ""; got != want {
				t.Errorf("%+v, page %q: parent-tree-matches-pages is undecided: %v", tt, page, got)
			}
			if got, want := results["structure-elements-well-formed"].Outcome == rule.OutcomeWarn, page == ""; got != want {
				t.Errorf("%+v, page %q: structure-elements-well-formed is warn: %v", tt, page, got)
			}
			failed := tt.pages * (tt.texts + tt.lines)
			r := results["content-tagged-or-artifact"]
			passed := 3 * tt.pages
			if page == "" {
				passed -= 2 // it is not known whether the element means the marked texts
			}
			if want := (rule.Counts{Passed: passed, Failed: failed}); r.Outcome != rule.OutcomeFail || r.Counts != want {
				t.Errorf("%+v, page %q: got %s %+v, want %+v", tt, page, r.Outcome, r.Counts, want)
			}
			totalItems := 0
			for _, f := range r.Findings {
				if n, ok := f.Facts["items"].(int); ok {
					totalItems += n
				}
			}
			findings := 2 * tt.pages
			if page == "" {
				findings++
			}
			if len(r.Findings) != findings || totalItems != failed || len(r.Dropped) != 0 {
				t.Errorf("%+v, page %q: findings %d (items=%d, want %d), dropped %v", tt, page, len(r.Findings), totalItems, failed, r.Dropped)
			}
		}
	}
}

// Below MaxFindings each element has its finding, in document order, also when what is
// unknown about every second one leaves half of them undecided.
func TestEveryFigureHasItsFinding(t *testing.T) {
	const pages, figures = 6, 900 // for each page
	var content strings.Builder
	for i := range figures {
		fmt.Fprintf(&content, "/Figure << /MCID %d >> BDC 0 0 9 9 re f EMC ", i)
	}
	var elements []pageElement
	for n := range pages {
		for i := range figures {
			entries := fmt.Sprintf("/S /Figure /K %d", i)
			if i%2 == 0 {
				entries += fmt.Sprintf(" /Pg %d 0 R", 5+3*n)
			}
			elements = append(elements, pageElement{n, entries})
		}
	}
	results := runOn(t, taggedPages(slices.Repeat([]string{content.String()}, pages), elements))
	for id, tt := range map[string]struct {
		failed int
		codes  [2]string // of the figures with and without a page
	}{
		"figure-alternative-text": {pages * figures, [2]string{"alternative-text-missing", "alternative-text-missing"}},
		"figure-bounding-box":     {pages * figures / 2, [2]string{"bounding-box-missing", "figure-pages-unknown"}},
	} {
		r := results[id]
		if r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Failed: tt.failed}) || len(r.Findings) != pages*figures || len(r.Dropped) != 0 {
			t.Errorf("%s: %s %+v, %d findings, dropped %v", id, r.Outcome, r.Counts, len(r.Findings), r.Dropped)
			continue
		}
		ids := map[string]bool{}
		for i, f := range r.Findings {
			ids[f.ID] = true
			if path := fmt.Sprintf("/Document[1]/Figure[%d]", i+1); f.Location.StructPath != path || f.Code != tt.codes[i%2] {
				t.Errorf("%s: finding %d is %s at %s, want %s at %s", id, i, f.Code, f.Location.StructPath, tt.codes[i%2], path)
				break
			}
		}
		if len(ids) != len(r.Findings) {
			t.Errorf("%s: %d findings have %d different IDs", id, len(r.Findings), len(ids))
		}
	}
}
