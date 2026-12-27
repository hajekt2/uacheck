package document

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

const (
	formReused   = "fail tagged-form-reused"
	inAppearance = "undecided tagged-form-in-appearances"
	formDict     = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] "
	formLine     = "0 0 m 9 9 l S "
	formMark     = "/P << /MCID 0 >> BDC " + formLine + "EMC "
	// The element 8 has the mark 0 of the form 9, by the parent tree and by itself.
	formRoot = "/K 8 0 R /ParentTree << /Nums [0 [8 0 R]] >>"
	formElem = "<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm 9 0 R /MCID 0 >> >>"
)

func usedOnce(t *testing.T, data []byte) (string, rule.Result) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	r, err := FormContentUsedOnce(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(r.Outcome)
	for i := range r.Findings {
		got += " " + r.Findings[i].Code
		r.Findings[i].RuleID = r.RuleID
	}
	if err := r.Complete(t.Context()); err != nil {
		t.Errorf("%s: %v", got, err)
	}
	return got, r
}

// twoPages has the content of the pages 4 and 5 as the objects 6 and 7. The element is 8, the
// form 9, and others follow. Both pages know the form as X and the object 10 as Y.
func twoPages(root, first, second, annots, element, form string, others ...string) []byte {
	page := func(content int, entries string) string {
		return fmt.Sprintf("/Contents %d 0 R /Resources << /XObject << /X 9 0 R /X2 9 0 R /Y 10 0 R >> >> %s", content, entries)
	}
	return pdftest.Annotated(root, []string{page(6, annots), page(7, "")}, append([]string{
		pdftest.Stream("", first), pdftest.Stream("", second), element, form}, others...)...)
}

func TestFormContentUsedOnce(t *testing.T) {
	linked := pdftest.Stream(formDict+"/StructParents 0", formMark)
	outer := pdftest.Stream(formDict+"/Resources << /XObject << /X 9 0 R >> >>", "/X Do")
	square := func(ap string) string { return "<< /Subtype /Square /Rect [1 1 9 9] /AP << " + ap + " >> >>" }
	for _, tt := range []struct {
		name, want, root, first, second, annots, element, form string
		others                                                 []string // from 10
	}{
		{"used once, with two names", "pass", formRoot, "/X Do", "", "", formElem, linked, nil},
		{"used twice on a page", formReused, formRoot, "/X Do /X Do", "", "", formElem, linked, nil},
		{"by two names", formReused, formRoot, "/X Do /X2 Do", "", "", formElem, linked, nil},
		{"on two pages", formReused, formRoot, "/X Do", "/X Do", "", formElem, linked, nil},
		{"never painted", "not_applicable", formRoot, "", "", "", formElem, linked, nil},
		{"in an artifact the second time", formReused, formRoot, "/X Do /Artifact BMC /X Do EMC", "", "", formElem, linked, nil},

		{"form without marks", "pass", formRoot, "/X Do /X Do", "", "", formElem, pdftest.Stream(formDict, formLine), nil},
		{"mark without an identifier", "pass", formRoot, "/X Do /X Do", "", "", formElem, pdftest.Stream(formDict, "/P BMC "+formLine+"EMC"), nil},
		{"identifier without an element", "pass", formRoot, "/X Do /X Do", "", "", "<< /Type /StructElem /S /P /P 3 0 R >>", pdftest.Stream(formDict, formMark), nil},
		{"other identifier than that of the element", "pass", formRoot, "/X Do /X Do", "", "", formElem, pdftest.Stream(formDict, "/P << /MCID 4 >> BDC "+formLine+"EMC"), nil},
		{"only the element has it", formReused, "/K 8 0 R", "/X Do /X Do", "", "", formElem, pdftest.Stream(formDict, formMark), nil},
		{"only the parent tree has it", formReused, formRoot, "/X Do /X Do", "", "", "<< /Type /StructElem /S /P /P 3 0 R >>", linked, nil},
		{"identifier in the resources", formReused, formRoot, "/X Do /X Do", "", "", formElem,
			pdftest.Stream(formDict+"/StructParents 0 /Resources << /Properties << /M << /MCID 0 >> >> >>", "/P /M BDC "+formLine+"EMC"), nil},

		{"form in another one, used twice", formReused + " ", formRoot, "/Y Do /Y Do", "", "", formElem, linked, []string{outer}},
		{"form in another one, and by itself", formReused, formRoot, "/Y Do /X Do", "", "", formElem, linked, []string{outer}},
		{"form in another one, used once", "pass", formRoot, "/Y Do", "", "", formElem, linked, []string{outer}},

		{"appearances of two annotations", inAppearance, formRoot, "", "", "/Annots [10 0 R 11 0 R]", formElem, linked, []string{square("/N 9 0 R"), square("/N 9 0 R")}},
		{"appearance of one annotation", "pass", formRoot, "", "", "/Annots [10 0 R]", formElem, linked, []string{square("/N 9 0 R")}},
		{"two states with one appearance", "pass", formRoot, "", "", "/Annots [10 0 R]", formElem, linked, []string{square("/N << /A 9 0 R /B 9 0 R >>")}},
		{"page and appearance", inAppearance, formRoot, "/X Do", "", "/Annots [10 0 R]", formElem, linked, []string{square("/N 9 0 R")}},
		{"page and form in an appearance", formReused, formRoot, "/X Do", "", "/Annots [10 0 R]", formElem, linked, []string{square("/N 11 0 R"), outer}},
		{"twice in one appearance", formReused, formRoot, "", "", "/Annots [10 0 R]", formElem, linked,
			[]string{square("/N 11 0 R"), pdftest.Stream(formDict+"/Resources << /XObject << /X 9 0 R >> >>", "/X Do /X Do")}},

		// What was not read can show a form again, or have the mark of an element.
		{"damaged page", "undecided page-parts-unreadable", formRoot, "/X Do", "/X Do /Missing Do", "", formElem, pdftest.Stream(formDict, formLine), nil},
		{"identifier that is no number", "undecided " + facts.WhyBadMCID, formRoot, "/X Do /X Do", "", "", formElem, pdftest.Stream(formDict+"/StructParents 0", "/P << /MCID -1 >> BDC "+formLine+"EMC"), nil},
	} {
		got, r := usedOnce(t, twoPages(tt.root, tt.first, tt.second, tt.annots, tt.element, tt.form, tt.others...))
		if got != strings.TrimSpace(tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if strings.HasSuffix(tt.want, " ") && r.Counts != (rule.Counts{Passed: 1, Failed: 1}) { // the outer form has no marks
			t.Errorf("%s: %+v", tt.name, r.Counts)
		}
	}
	untagged := pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 9 9] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /XObject << /X 5 0 R >> >> >>", pdftest.Stream("", "/X Do /X Do"), pdftest.Stream(formDict+"/StructParents 0", formMark)})
	if got, _ := usedOnce(t, untagged); got != "pass" {
		t.Errorf("no structure tree: %q", got)
	}
}

// A tiling pattern, a glyph and a soft mask can paint a form again, and any number of times. They
// count when content chooses them, also by way of each other.
func TestFormContentUsedOnceInPatterns(t *testing.T) {
	const (
		inPattern = "undecided tagged-form-in-pattern"
		names     = "/Resources << /XObject << /X 9 0 R >> >> "
		cell      = "/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 9 9] /XStep 9 /YStep 9 "
		use       = "/Pattern cs /P scn 0 0 9 9 re f "
		text      = "BT /F 9 Tf (a) Tj ET "
		state     = "/G gs 0 0 9 9 re f "
		none      = "/None gs "
	)
	linked := pdftest.Stream(formDict+"/StructParents 0", formMark)
	plain := pdftest.Stream(formDict, formLine)
	font := func(entries string) string {
		return "<< /Type /Font /Subtype /Type3 /FontBBox [0 0 9 9] /FontMatrix [1 0 0 1 0 0] /FirstChar 97 /LastChar 97 /Widths [9] /Encoding << /Differences [97 /a] >> /CharProcs << /a 11 0 R >> " + entries + " >>"
	}
	glyph := func(content string) string { return pdftest.Stream("", "9 0 d0 "+content) }
	mask := func(group string) string { return "<< /SMask << /S /Alpha /G " + group + " >> >>" }
	// The page has the object 10 as the pattern P, the font F and the state G.
	file := func(content, form string, others ...string) []byte {
		page := "/Contents 6 0 R /Resources << /XObject << /X 9 0 R >> /Pattern << /P 10 0 R >> /Font << /F 10 0 R >> /ExtGState << /G 10 0 R /None << /SMask /None >> >> >>"
		return pdftest.Annotated(formRoot, []string{page, ""}, append([]string{pdftest.Stream("", content), "null", formElem, form}, others...)...)
	}
	for _, tt := range []struct {
		name, want, content, form string
		others                    []string // from 10
	}{
		{"pattern and page", inPattern, "/X Do " + use, linked, []string{pdftest.Stream(cell+names, "/X Do")}},
		{"pattern for strokes", inPattern, "/X Do /Pattern CS /P SCN 0 0 m 9 9 l S", linked, []string{pdftest.Stream(cell+names, "/X Do")}},
		{"uncoloured pattern", inPattern, "/X Do /C cs 1 0 0 /P scn 0 0 9 9 re f", linked, []string{pdftest.Stream(cell+names, "/X Do")}},
		{"only a pattern", inPattern, use, linked, []string{pdftest.Stream(cell+names, "/X Do")}},
		{"twice on the page, and a pattern", formReused, "/X Do /X Do " + use, linked, []string{pdftest.Stream(cell+names, "/X Do")}},
		{"pattern that nothing chooses", "pass", "/X Do", linked, []string{pdftest.Stream(cell+names, "/X Do")}},
		{"pattern without the form", "pass", "/X Do " + use, linked, []string{pdftest.Stream(cell+names, formLine)}},
		{"pattern with a form that has no tags", "pass", "/X Do " + use, plain, []string{pdftest.Stream(cell+names, "/X Do")}},
		{"pattern in a pattern", inPattern, "/X Do " + use, linked,
			[]string{pdftest.Stream(cell+"/Resources << /Pattern << /P 11 0 R >> >>", use), pdftest.Stream(cell+names, "/X Do")}},
		{"pattern of the form itself", inPattern, "/X Do", pdftest.Stream(formDict+"/StructParents 0 /Resources << /Pattern << /P 10 0 R >> /XObject << /X 9 0 R >> >>", formMark+use),
			[]string{pdftest.Stream(cell+names, "/X Do")}},
		{"form in a form in a pattern", inPattern, "/X Do " + use, linked,
			[]string{pdftest.Stream(cell+"/Resources << /XObject << /Y 11 0 R >> >>", "/Y Do"), pdftest.Stream(formDict+names, "/X Do")}},
		{"pattern that chooses itself", "pass", "/X Do " + use, linked, []string{pdftest.Stream(cell+"/Resources << /Pattern << /P 10 0 R >> >>", use)}},
		{"shading pattern with a soft mask", inPattern, "/X Do " + use, linked, []string{"<< /PatternType 2 /Shading << >> /ExtGState " + mask("9 0 R") + " >>"}},

		{"glyph and page", inPattern, "/X Do " + text, linked, []string{font(names), glyph("/X Do")}},
		{"glyph with the names of the page", inPattern + " page-parts-unreadable", "/X Do " + text, linked, []string{font(""), glyph("/X Do")}},
		{"glyph without the form", "pass", "/X Do " + text, linked, []string{font(names), glyph(formLine)}},
		{"glyph without resources", "pass", "/X Do " + text, linked, []string{font(""), glyph(formLine)}},
		{"font of a graphics state", inPattern, "/X Do " + state, linked, []string{"<< /Font [12 0 R 9] >>", glyph("/X Do"), font(names)}},
		{"another type of font", "pass", "/X Do " + text, linked, []string{"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /CharProcs << /a 11 0 R >> " + names + " >>", glyph("/X Do")}},

		{"soft mask that is the form", inPattern, "/X Do " + state, linked, []string{mask("9 0 R")}},
		{"soft mask with the form", inPattern, "/X Do " + state, linked, []string{mask("11 0 R"), pdftest.Stream(formDict+names, "/X Do")}},
		{"soft mask that is not chosen", "pass", "/X Do " + none, linked, []string{mask("9 0 R")}},
		{"soft mask None", "pass", "/X Do " + state, linked, []string{"<< /SMask /None >>"}},

		// What cannot be read can have the form.
		{"damaged pattern", "undecided " + facts.WhyUnreadable, "/X Do " + use, linked, []string{"10 0 R"}},
		{"damaged content of a pattern", "undecided page-content-invalid", "/X Do " + use, linked, []string{pdftest.Stream(cell+names, ") /X Do")}},
		{"damaged glyph", "undecided " + facts.WhyUnreadable, "/X Do " + text, linked, []string{font(names), "11 0 R"}},
		{"damaged soft mask", "undecided " + facts.WhyUnreadable, "/X Do " + state, linked, []string{mask("11 0 R"), "11 0 R"}},
	} {
		got, r := usedOnce(t, file(tt.content, tt.form, tt.others...))
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if strings.HasPrefix(got, inPattern) && r.Findings[0].Facts["in_pattern_glyph_or_mask"] != true {
			t.Errorf("%s: %v", tt.name, r.Findings[0].Facts)
		}
	}
}

// A form without resources looks up its marks by name in those of the page, so each read can say
// something else about an element. One that has the content is enough, whatever the others say.
func TestFormContentUsedOnceByNameOfThePage(t *testing.T) {
	const (
		linked, other = "<< /MCID 0 >>", "<< /MCID 5 >>"
		none, damaged = "<< >>", "14 0 R"
		square        = "<< /Subtype /Square /Rect [1 1 9 9] /AP << /N 9 0 R >> >>"
		unread        = "undecided " + facts.WhyUnreadable
	)
	for _, parents := range []struct{ name, root, form string }{
		{"with a parent tree", formRoot, formDict + "/StructParents 0"},
		{"without a parent tree", "/K 8 0 R", formDict},
	} {
		for _, tt := range []struct {
			name, first, second string // the value of M on each page
			paints              [2]bool
			annots              [2]string
			want                string
		}{
			{"appearances, linked first", linked, none, [2]bool{}, [2]string{"10 0 R", "11 0 R"}, inAppearance},
			{"appearances, linked second", none, linked, [2]bool{}, [2]string{"10 0 R", "11 0 R"}, inAppearance},
			{"one annotation on both pages, linked second", none, linked, [2]bool{}, [2]string{"10 0 R", "10 0 R"}, inAppearance},
			{"content, then a linked appearance", none, linked, [2]bool{true, false}, [2]string{"", "10 0 R"}, inAppearance},
			{"linked content, then an appearance", linked, none, [2]bool{true, false}, [2]string{"", "10 0 R"}, inAppearance},
			{"content on both pages, linked second", none, linked, [2]bool{true, true}, [2]string{}, formReused},
			{"content on both pages, then a linked appearance", none, linked, [2]bool{true, true}, [2]string{"", "10 0 R"}, formReused},
			{"identifier of nothing, then linked", other, linked, [2]bool{}, [2]string{"10 0 R", "11 0 R"}, inAppearance},
			{"unreadable, then linked", damaged, linked, [2]bool{}, [2]string{"10 0 R", "11 0 R"}, inAppearance},
			{"linked, then unreadable", linked, damaged, [2]bool{}, [2]string{"10 0 R", "11 0 R"}, inAppearance},
			{"unreadable second", none, damaged, [2]bool{}, [2]string{"10 0 R", "11 0 R"}, unread},
			{"unreadable first", damaged, none, [2]bool{}, [2]string{"10 0 R", "11 0 R"}, unread},
			{"never linked", none, other, [2]bool{}, [2]string{"10 0 R", "11 0 R"}, "pass"},
		} {
			var pages, contents []string
			for i, m := range []string{tt.first, tt.second} {
				pages = append(pages, fmt.Sprintf("/Contents %d 0 R /Annots [%s] /Resources << /XObject << /X 9 0 R >> /Properties << /M %s >> >>", 6+i, tt.annots[i], m))
				contents = append(contents, pdftest.Stream("", map[bool]string{true: "/X Do"}[tt.paints[i]]))
			}
			got, _ := usedOnce(t, pdftest.Annotated(parents.root, pages, contents[0], contents[1], formElem,
				pdftest.Stream(parents.form, "/P /M BDC "+formLine+"EMC"), square, square, "null", "null", "14 0 R"))
			if got != tt.want {
				t.Errorf("%s, %s: got %q, want %q", parents.name, tt.name, got, tt.want)
			}
		}
	}
}

// What nobody could read never passes.
func TestFormContentUsedOnceUnread(t *testing.T) {
	form := pdftest.Stream(formDict, formMark)
	square := func(ap string) string { return "<< /Subtype /Square /Rect [1 1 9 9] /AP " + ap + " >>" }
	for _, tt := range []struct {
		name, want, root, first, annots, element, form string
		others                                         []string // from 10
	}{
		{"unreadable appearance entry", "undecided " + facts.WhyUnreadable, formRoot, "/X Do", "/Annots [11 0 R]", formElem, form, []string{"10 0 R", square("10 0 R")}},
		{"unreadable appearance stream", "undecided " + facts.WhyUnreadable, formRoot, "/X Do", "/Annots [11 0 R]", formElem, form, []string{"10 0 R", square("<< /N 10 0 R >>")}},
		{"damaged content of an appearance", "undecided page-content-invalid", formRoot, "/X Do", "/Annots [11 0 R]", formElem, form, []string{pdftest.Stream(formDict, "q )"), square("<< /N 10 0 R >>")}},
		{"identifier that is no number of a mark, no parent tree", "undecided " + facts.WhyBadMCID, "/K 8 0 R", "/X Do /X Do", "", formElem, pdftest.Stream(formDict, "/P << /MCID -1 >> BDC "+formLine+"EMC"), nil},
		{"structure tree that lost a kid", "undecided " + facts.WhyUnreadable, "/K 8 0 R", "/X Do /X Do", "", "<< /Type /StructElem /S /P /P 3 0 R /K [10 0 R] >>", form, []string{"10 0 R"}},
		{"structure tree with a damaged reference", "undecided " + facts.WhyUnreadable, "/K 8 0 R", "/X Do /X Do", "", "<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Stm 10 0 R /MCID 0 >> >>", form, []string{"10 0 R"}},
		{"structure tree with a reference without its type", "undecided " + facts.WhyNoType, "/K 8 0 R", "/X Do /X Do", "", "<< /Type /StructElem /S /P /P 3 0 R /K << /Stm 9 0 R /MCID 0 >> >>", form, nil},
		{"structure tree that lost a kid, form used once", "pass", "/K 8 0 R", "/X Do", "", "<< /Type /StructElem /S /P /P 3 0 R /K [10 0 R] >>", form, []string{"10 0 R"}},
	} {
		if got, _ := usedOnce(t, twoPages(tt.root, tt.first, "", tt.annots, tt.element, tt.form, tt.others...)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}

	// One annotation on two pages shows its appearance on both.
	page := func(content int) string {
		return fmt.Sprintf("/Contents %d 0 R /Resources << /XObject << /X 9 0 R >> >> /Annots [10 0 R]", content)
	}
	got, r := usedOnce(t, pdftest.Annotated(formRoot, []string{page(6), page(7)}, pdftest.Stream("", ""), pdftest.Stream("", ""), formElem,
		pdftest.Stream(formDict+"/StructParents 0", formMark), square("<< /N 9 0 R >>")))
	if got != inAppearance || r.Findings[0].Facts["times_shown"] != 2 {
		t.Errorf("annotation on two pages: %s %+v", got, r.Findings)
	}

	// Only the appearance of an annotation chooses the pattern that has the form.
	got, _ = usedOnce(t, twoPages(formRoot, "/X Do", "", "/Annots [10 0 R]", formElem, pdftest.Stream(formDict+"/StructParents 0", formMark), square("<< /N 11 0 R >>"),
		pdftest.Stream(formDict+"/Resources << /Pattern << /P 12 0 R >> >>", "/Pattern cs /P scn 0 0 9 9 re f"),
		pdftest.Stream("/PatternType 1 /Resources << /XObject << /X 9 0 R >> >>", "/X Do")))
	if got != "undecided tagged-form-in-pattern" {
		t.Errorf("pattern of an appearance: %s", got)
	}

	// Pages without resources in common can have another form by the name in a shared appearance.
	page = func(form int) string {
		return fmt.Sprintf("/Resources << /XObject << /X %d 0 R >> >> /Annots [10 0 R]", form)
	}
	got, r = usedOnce(t, pdftest.Annotated(formRoot, []string{page(7), page(9), page(9)}, pdftest.Stream(formDict, formLine), formElem,
		pdftest.Stream(formDict+"/StructParents 0", formMark), square("<< /N 11 0 R >>"), pdftest.Stream(formDict, "/X Do")))
	if got != inAppearance || r.Findings[0].Facts["times_shown"] != 2 || r.Findings[0].Location.Page != 2 {
		t.Errorf("names of the page in an appearance: %s %+v", got, r.Findings)
	}

	// The same is true for a pattern that it chooses.
	page = func(pattern int) string {
		return fmt.Sprintf("/Resources << /Pattern << /P %d 0 R >> >> /Annots [6 0 R]", pattern)
	}
	got, r = usedOnce(t, pdftest.Annotated(formRoot, []string{page(10), page(11)}, square("<< /N 7 0 R >>"),
		pdftest.Stream(formDict, "/Pattern cs /P scn 0 0 9 9 re f"), formElem, pdftest.Stream(formDict+"/StructParents 0", formMark),
		pdftest.Stream("/PatternType 1 /Resources << >>", formLine), pdftest.Stream("/PatternType 1 /Resources << /XObject << /X 9 0 R >> >>", "/X Do")))
	if got != "undecided tagged-form-in-pattern" || r.Findings[0].Location.Page != 2 {
		t.Errorf("pattern of the page in an appearance: %s %+v", got, r.Findings)
	}

	got, _ = usedOnce(t, pdftest.Annotated(formRoot, []string{"/Contents 5 0 R /Resources 6 0 R"}, pdftest.Stream("", "/Pattern cs /P scn 0 0 9 9 re f"), "6 0 R"))
	if got != "undecided "+facts.WhyUnreadable {
		t.Errorf("pattern of unreadable resources: %s", got)
	}

	// A damaged appearance is a gap on each page that shows it, also when it is read once.
	page = func(int) string { return "/Annots [6 0 R]" }
	_, r = usedOnce(t, pdftest.Annotated(formRoot, []string{page(0), page(0)}, square("<< /N 7 0 R >>"), pdftest.Stream(formDict, "q )"), formElem))
	if len(r.Findings) != 2 || r.Findings[0].Location.Page != 1 || r.Findings[1].Location.Page != 2 {
		t.Errorf("damaged appearance on two pages: %+v", r.Findings)
	}

	// Only so many places are named, and the number of the others is kept.
	const pages = 150
	for name, entry := range map[string]string{"content": "/Contents %d 0 R", "appearances": "/Annots [<< /Subtype /Square /AP << /N %d 0 R >> >>]"} {
		var list, objects []string
		for i := range pages {
			list = append(list, fmt.Sprintf(entry, 4+pages+i))
			objects = append(objects, pdftest.Stream(formDict, "q )"))
		}
		_, r = usedOnce(t, pdftest.Annotated("", list, objects...))
		if r.Outcome != rule.OutcomeUndecided || len(r.Findings) >= pages || len(r.Findings)+r.Dropped[rule.OutcomeUndecided] != pages {
			t.Errorf("many pages with damaged %s: %d findings, %+v", name, len(r.Findings), r.Dropped)
		}
	}
}

// Only so many identifiers are compared with those that elements list.
func TestFormContentUsedOnceMarksLimit(t *testing.T) {
	const marks = 200_001
	var content strings.Builder
	for i := range marks {
		fmt.Fprintf(&content, "/P<</MCID %d>>BDC EMC ", i)
	}
	elem := func(number int) string {
		return fmt.Sprintf("<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm 9 0 R /MCID %d >> >>", number)
	}
	form := pdftest.Stream(formDict, content.String())
	for _, tt := range []struct {
		name, want string
		number     int
	}{{"within the limit", formReused, 7}, {"after the limit", "undecided " + facts.WhyFormMarksLimit, marks - 1}} {
		if got, _ := usedOnce(t, twoPages("/K 8 0 R", "/X Do /X Do", "", "", elem(tt.number), form)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestFormContentUsedOnceFindings(t *testing.T) {
	data := func(second string) []byte {
		return twoPages(formRoot, "", "/X Do "+second, "", formElem, pdftest.Stream(formDict+"/StructParents 0", formMark))
	}
	got, r := usedOnce(t, data("/X Do /X Do"))
	if got != formReused {
		t.Fatal(got)
	}
	if f := r.Findings[0]; f.Location.On != rule.OnPage || f.Location.Page != 2 || f.Location.Object != "9 0 R" || f.Facts["times_painted"] != 3 || f.Facts["times_shown"] != 3 {
		t.Errorf("%+v", f)
	}
	id := r.Findings[0].ID
	if _, r = usedOnce(t, data("/X Do")); r.Findings[0].ID != id { // it is still the same form
		t.Errorf("another ID: %s", r.Findings[0].ID)
	}
	if got, _ = usedOnce(t, data("")); got != "pass" {
		t.Errorf("repaired: %s", got)
	}

	// Two forms with the same data are two findings with IDs of their own.
	form := pdftest.Stream(formDict+"/StructParents 0", formMark)
	_, r = usedOnce(t, twoPages(formRoot, "/X Do /X Do /Y Do /Y Do", "", "", formElem, form, form))
	if len(r.Findings) != 2 || r.Findings[0].ID == r.Findings[1].ID || r.Findings[1].Location.Object != "10 0 R" {
		t.Errorf("%+v", r.Findings)
	}
}

// Forms that each paint the next one twice are painted 2^60 times. Reading them stops at a limit,
// and what was found before that stays.
func TestFormContentUsedOnceLimits(t *testing.T) {
	const depth = 60
	forms := []string{pdftest.Stream(formDict+"/StructParents 0", formMark)}
	for i := range depth {
		next := 11 + i
		if i == depth-1 {
			next = 9
		}
		forms = append(forms, pdftest.Stream(formDict+fmt.Sprintf("/Resources << /XObject << /N %d 0 R >> >>", next), "/N Do /N Do"))
	}
	got, r := usedOnce(t, twoPages(formRoot, "/X Do /X Do /Y Do", "", "", formElem, forms[0], forms[1:]...))
	if !strings.HasPrefix(got, formReused+" ") || r.Counts.Failed != 1 {
		t.Errorf("%s %+v", got, r.Counts)
	}

	// Many annotations share an appearance with a form that many others paint.
	const annots = 5000
	var list strings.Builder
	objects := []string{pdftest.Stream(formDict+"/Resources << /XObject << /X 9 0 R >> >>", "/X Do")}
	for i := range annots {
		fmt.Fprintf(&list, "%d 0 R ", 11+i)
		objects = append(objects, "<< /Subtype /Square /Rect [1 1 9 9] /AP << /N 10 0 R >> >>")
	}
	got, r = usedOnce(t, twoPages(formRoot, "", "", "/Annots ["+list.String()+"]", formElem, forms[0], objects...))
	if got != inAppearance || r.Findings[0].Facts["times_shown"] != annots {
		t.Errorf("%s %+v", got, r.Findings)
	}
}

// Glyphs that each paint a long form many times stop at a limit. Patterns that all choose each
// other are read once each.
func TestFormContentUsedOncePatternLimits(t *testing.T) {
	const glyphs, patterns = 2000, 300
	page := func(resources string) []string {
		return []string{"/Contents 6 0 R /Resources << /XObject << /X 9 0 R >> " + resources + " >>", ""}
	}
	linked := pdftest.Stream(formDict+"/StructParents 0", formMark)
	var procs strings.Builder
	objects := []string{pdftest.Stream("", "/X Do BT /F 9 Tf (a) Tj ET"), "null", formElem, linked, pdftest.Stream(formDict, strings.Repeat("0 0 1 1 re f ", 5000))}
	for i := range glyphs {
		fmt.Fprintf(&procs, "/g%d %d 0 R ", i, 12+i)
	}
	objects = append(objects, "<< /Type /Font /Subtype /Type3 /Resources << /XObject << /X 10 0 R >> >> /CharProcs << "+procs.String()+" >> >>")
	for range glyphs {
		objects = append(objects, pdftest.Stream("", "9 0 d0 "+strings.Repeat("/X Do ", 50)))
	}
	if got, r := usedOnce(t, pdftest.Annotated(formRoot, page("/Font << /F 11 0 R >>"), objects...)); got != "undecided "+facts.WhyContentLimit {
		t.Errorf("glyphs: %s %+v", got, r.Counts)
	}

	var names, use strings.Builder
	for i := range patterns {
		fmt.Fprintf(&names, "/P%d %d 0 R ", i, 11+i)
		fmt.Fprintf(&use, "/P%d scn 0 0 9 9 re f ", i)
	}
	objects = []string{pdftest.Stream("", "/X Do /Pattern cs /P0 scn 0 0 9 9 re f"), "null", formElem, linked, "<< " + names.String() + " >>"}
	for i := range patterns {
		content := "/Pattern cs " + use.String()
		if i == patterns-1 {
			content = "/X Do"
		}
		objects = append(objects, pdftest.Stream("/PatternType 1 /Resources << /XObject << /X 9 0 R >> /Pattern 10 0 R >>", content))
	}
	got, r := usedOnce(t, pdftest.Annotated(formRoot, page("/Pattern 10 0 R"), objects...))
	if got != "undecided tagged-form-in-pattern" || r.Findings[0].Facts["times_shown"] != 2 {
		t.Errorf("patterns: %s %+v", got, r.Findings)
	}
}

type stoppingAfter struct {
	context.Context
	left int
}

func (c *stoppingAfter) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// A stop at any place leaves nothing behind that changes the next answer.
func TestFormContentUsedOnceStop(t *testing.T) {
	stopFormsAnywhere(t, formReused, twoPages(formRoot, "/X Do /X Do", "/X Do", "/Annots [10 0 R]", formElem, pdftest.Stream(formDict+"/StructParents 0", formMark), "<< /Subtype /Square /Rect [1 1 9 9] /AP << /N 9 0 R >> >>"))
	// A glyph paints the pattern that has the form.
	stopFormsAnywhere(t, "undecided tagged-form-in-pattern", pdftest.Annotated("/K 8 0 R", []string{"/Contents 6 0 R /Resources << /Font << /F 10 0 R >> >>", ""},
		pdftest.Stream("", "BT /F 9 Tf (a) Tj ET"), "null", formElem, pdftest.Stream(formDict, formMark),
		"<< /Type /Font /Subtype /Type3 /CharProcs << /a 11 0 R >> /Resources << /Pattern << /P 12 0 R >> >> >>", pdftest.Stream("", "9 0 d0 /Pattern cs /P scn 0 0 9 9 re f"),
		pdftest.Stream("/PatternType 1 /Resources << /XObject << /X 9 0 R >> >>", "/X Do")))
}

func stopFormsAnywhere(t *testing.T, want string, data []byte) {
	t.Helper()
	for left := 0; ; left++ {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		_, err = FormContentUsedOnce(&stoppingAfter{t.Context(), left}, doc)
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		r, again := FormContentUsedOnce(t.Context(), doc)
		if again != nil || len(r.Findings) != 1 || string(r.Outcome)+" "+r.Findings[0].Code != want {
			t.Fatalf("after %d questions: %+v, %v", left, r, again)
		}
		if err == nil {
			if left < 5 {
				t.Errorf("only %d questions", left)
			}
			return
		}
	}
}
