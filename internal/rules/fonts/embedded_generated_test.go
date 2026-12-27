package fonts

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// check runs the rule and gives its outcome and the codes of its findings.
func check(t *testing.T, data []byte) (string, rule.Result) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Embedded(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(result.Outcome)
	for i := range result.Findings {
		got += " " + result.Findings[i].Code
		result.Findings[i].RuleID = result.RuleID
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Errorf("%s: %v", got, err)
	}
	return got, result
}

// onePage has object 4 as its only page. The content is object 5, the font F object 6.
// Object 7 is a font descriptor with entries, object 8 a valid TrueType font program, and other objects
// follow.
func onePage(content, font, descriptor, page string, others ...string) []byte {
	return pdftest.Annotated("", []string{"/Contents 5 0 R " + page}, append([]string{
		pdftest.Stream("", content), "<< /Type /Font " + font + " >>", "<< /Type /FontDescriptor " + descriptor + " >>", pdftest.FontProgram(),
	}, others...)...)
}

const (
	resources  = "/Resources << /Font << /F 6 0 R >> >>"
	show       = "BT /F 9 Tf (A) Tj ET"
	trueType   = "/Subtype /TrueType /BaseFont /Sample"
	noProgram  = "fail " + facts.WhyNoProgram
	noDescript = "fail " + facts.WhyNoDescriptor
	useUnknown = "undecided font-use-unknown"
)

func TestEmbeddedByFont(t *testing.T) {
	const other, none, unreadable = "fail " + facts.WhyOtherProgram, "fail " + facts.WhyNoDescendant, "undecided " + facts.WhyUnreadable
	const described = " /FontDescriptor 7 0 R"
	composite := func(descendant string) string {
		return "/Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /DescendantFonts [<< " + descendant + " >>]"
	}
	for _, tt := range []struct{ name, want, font, descriptor string }{
		{"TrueType", "pass", trueType + described, "/FontFile2 8 0 R"},
		{"TrueType without a descriptor", noDescript, trueType, ""},
		{"null descriptor", noDescript, trueType + " /FontDescriptor null", ""},
		{"descriptor that is no dictionary", noDescript, trueType + " /FontDescriptor 5", ""},
		{"no program", noProgram, trueType + described, "/Flags 32"},
		{"null program", noProgram, trueType + described, "/FontFile2 null"},
		{"program that is no stream", noProgram, trueType + described, "/FontFile2 7 0 R"},
		{"program of another type", other, trueType + described, "/FontFile 8 0 R"},
		{"TrueType with a CFF program", other, trueType + described, "/FontFile3 9 0 R"},
		{"TrueType with an OpenType program", "pass", trueType + described, "/FontFile3 10 0 R"},
		{"standard font", noDescript, "/Subtype /Type1 /BaseFont /Helvetica", ""},
		{"Type 1", "pass", "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile 15 0 R"},
		{"Type 1 with a CFF program", "pass", "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile3 9 0 R"},
		{"Type 1 with a TrueType program", other, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile2 8 0 R"},
		{"multiple master", "pass", "/Subtype /MMType1 /BaseFont /Sample" + described, "/FontFile 15 0 R"},
		{"multiple master without a program", noProgram, "/Subtype /MMType1 /BaseFont /Sample" + described, ""},
		{"Type 3", "pass", "/Subtype /Type3 /CharProcs << >> /Resources << >>", ""},
		{"Type 1 with a CFF program for a CIDFont", other, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile3 12 0 R"},
		{"Type 1 with an OpenType program", "pass", "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile3 10 0 R"},
		{"multiple master with a CFF program", "pass", "/Subtype /MMType1 /BaseFont /Sample" + described, "/FontFile3 9 0 R"},
		{"multiple master with a CFF program for a CIDFont", other, "/Subtype /MMType1 /BaseFont /Sample" + described, "/FontFile3 12 0 R"},
		{"multiple master with an OpenType program", other, "/Subtype /MMType1 /BaseFont /Sample" + described, "/FontFile3 10 0 R"},
		{"composite CFF", "pass", composite("/Subtype /CIDFontType0" + described), "/FontFile3 12 0 R"},
		{"composite CFF with an OpenType program", "pass", composite("/Subtype /CIDFontType0" + described), "/FontFile3 10 0 R"},
		{"composite CFF with a program for a Type 1 font", other, composite("/Subtype /CIDFontType0" + described), "/FontFile3 9 0 R"},
		{"composite CFF with a Type 1 program", other, composite("/Subtype /CIDFontType0" + described), "/FontFile 8 0 R"},
		{"composite TrueType with a CFF program", other, composite("/Subtype /CIDFontType2" + described), "/FontFile3 12 0 R"},
		{"FontFile3 with an unreadable Subtype", unreadable, trueType + described, "/FontFile3 14 0 R"},
		{"Type 1 with an unreadable Subtype", unreadable, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile3 14 0 R"},
		{"FontFile3 without a Subtype", "undecided " + facts.WhyNoProgramType, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile3 13 0 R"},
		{"unreadable Subtype beside a valid program", "pass", trueType + described, "/FontFile3 14 0 R /FontFile2 8 0 R"},
		{"unreadable Subtype beside a program of another type", unreadable, trueType + described, "/FontFile 8 0 R /FontFile3 14 0 R"},
		{"composite CFF without a program", noProgram, composite("/Subtype /CIDFontType0" + described), ""},
		{"composite TrueType", "pass", composite("/Subtype /CIDFontType2" + described), "/FontFile2 8 0 R"},
		{"composite TrueType with an OpenType program", "pass", composite("/Subtype /CIDFontType2" + described), "/FontFile3 10 0 R"},
		{"composite without a descriptor", noDescript, composite("/Subtype /CIDFontType2"), ""},
		{"descriptor in the wrong dictionary", noDescript, composite("/Subtype /CIDFontType2") + described, "/FontFile2 8 0 R"},
		{"unknown encoding", noDescript, "/Subtype /Type0 /Encoding /Other /DescendantFonts [<< /Subtype /CIDFontType2 >>]", ""},
		{"no descendant", none, "/Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H", ""},
		{"null descendant", none, "/Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /DescendantFonts [null]", ""},
		{"damaged descendant", unreadable, "/Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /DescendantFonts [11 0 R]", ""},
		{"damaged descriptor", unreadable, trueType + " /FontDescriptor 11 0 R", ""},
		{"damaged program", unreadable, trueType + described, "/FontFile2 11 0 R"},
		{"undefined descendant", none, "/Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /DescendantFonts [99 0 R]", ""},
		{"undefined descriptor", noDescript, trueType + " /FontDescriptor 99 0 R", ""},
		{"undefined program", noProgram, trueType + described, "/FontFile2 99 0 R"},
		{"two programs in one entry", unreadable, trueType + described, "/FontFile2 8 0 R /FontFile2 null"},
		{"two descriptors", "undecided " + facts.WhyUnreadable, trueType + described + " /FontDescriptor null", "/FontFile2 8 0 R"},
		{"unknown type", "undecided " + facts.WhyNoType, "/Subtype /Other /BaseFont /Sample", ""},
		{"no type", "undecided " + facts.WhyNoType, "/BaseFont /Sample", ""},
	} {
		data := onePage(show, tt.font, tt.descriptor, resources, pdftest.CFFProgram("Type1C"), pdftest.OpenTypeProgram(), "11 0 R",
			pdftest.CFFProgram("CIDFontType0C"), pdftest.Stream("", "font"), pdftest.Stream("/Subtype 11 0 R", "font"), pdftest.Type1Program())
		if got, _ := check(t, data); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// The font has no program, and other objects follow from 9.
func TestEmbeddedByUse(t *testing.T) {
	const idle = "not_applicable"
	form := func(entries, content string) string {
		return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+entries, content)
	}
	with := func(entries string) string { return "/Resources << /Font << /F 6 0 R >> " + entries + " >>" }
	annotation := func(entries string) string {
		return resources + " /Annots [<< /Type /Annot /Subtype /Widget /Rect [0 0 9 9] " + entries + " >>]"
	}
	const formShow = "BT (A) Tj ET"
	for _, tt := range []struct {
		name, want, content, page string
		others                    []string
	}{
		{"shown", noDescript, show, resources, nil},
		{"only in the resources", idle, "BT ET", resources, nil},
		{"selected", idle, "BT /F 9 Tf ET", resources, nil},
		{"no characters", idle, "BT /F 9 Tf () Tj [() 5] TJ ET", resources, nil},
		{"in an array", noDescript, "BT /F 9 Tf [5 (A)] TJ ET", resources, nil},
		{"invisible", idle, "BT /F 9 Tf 3 Tr (A) Tj ET", resources, nil},
		{"invisible and visible", noDescript, "BT /F 9 Tf 3 Tr (A) Tj 0 Tr (A) Tj ET", resources, nil},
		{"only clips", noDescript, "BT /F 9 Tf 7 Tr (A) Tj ET", resources, nil},
		{"visible after a restore", noDescript, "/F 9 Tf q 3 Tr Q " + formShow, resources, nil},
		{"unknown mode", useUnknown, "BT /F 9 Tf 9 Tr (A) Tj ET", resources, nil},
		{"mode lost by a restore", useUnknown, "Q BT /F 9 Tf (A) Tj ET", resources, nil},
		{"font lost by a restore", "undecided " + facts.WhyFontUnresolved, "BT /F 9 Tf Q (A) Tj ET", resources, nil},
		{"font that is not there", "undecided " + facts.WhyFontUnresolved, "BT /G 9 Tf (A) Tj ET", resources, nil},
		{"no font", "undecided " + facts.WhyFontUnresolved, formShow, resources, nil},
		{"no font, invisible", idle, "BT 3 Tr (A) Tj ET", resources, nil},
		{"from the graphics state", noDescript, "/G gs " + formShow, "/Resources << /ExtGState << /G << /Font [6 0 R 9] >> >> >>", nil},
		{"mistake in marked content", noDescript, "/P << /MCID 0 >> BDC BT EMC ET " + show, resources, nil},
		{"no end of marked content", noDescript, "/P BMC " + show, resources, nil},
		{"syntax error after it", noDescript + " " + facts.WhyContentInvalid, show + " foo", resources, nil},
		{"syntax error before it", "undecided " + facts.WhyContentInvalid, "foo " + show, resources, nil},
		{"form", noDescript, "/X Do", "/Resources << /XObject << /X 9 0 R >> >>", []string{form(resources, show)}},
		{"form with the font around it", noDescript, "/F 9 Tf /X Do", with("/XObject << /X 9 0 R >>"), []string{form("/Resources << >>", formShow)}},
		{"form in invisible text", idle, "/F 9 Tf 3 Tr /X Do", with("/XObject << /X 9 0 R >>"), []string{form("/Resources << >>", formShow)}},
		{"form that is not painted", idle, "", with("/XObject << /X 9 0 R >>"), []string{form(resources, show)}},
		{"form that paints itself", noDescript, "/X Do", with("/XObject << /X 9 0 R >>"), []string{form(with("/XObject << /X 9 0 R >>"), show+" /X Do")}},
		{"form that is not there", "undecided " + facts.WhyPartUnreadable, "/X Do", resources, nil},
		{"annotation", noDescript, "", annotation("/AP << /N 9 0 R >>"), []string{form(resources, show)}},
		{"annotation with the resources of the page", noDescript, "", annotation("/AP << /N 9 0 R >>"), []string{form("", show)}},
		{"annotation without its own drawing", idle, "", annotation("/DA (/F 9 Tf)"), nil},
		{"state of an annotation", noDescript, "", annotation("/AS /Off /AP << /N << /Off 10 0 R /On 9 0 R >> >>"), []string{form(resources, show), form("", "")}},
		{"pressed annotation", noDescript, "", annotation("/AP << /N 10 0 R /D 9 0 R >>"), []string{form(resources, show), form("", "")}},
		{"hidden annotation", noDescript, "", annotation("/F 2 /AP << /N 9 0 R >>"), []string{form(resources, show)}},
		{"form in an annotation", noDescript, "", annotation("/AP << /N 10 0 R >>"), []string{form(resources, show), form("/Resources << /XObject << /X 9 0 R >> >>", "/X Do")}},
		{"annotation that cannot be read", "undecided " + facts.WhyPartUnreadable, "", annotation("/AP << /N 9 0 R >>"), []string{"9 0 R"}},
		{"pattern", useUnknown, "", with("/Pattern << /P 9 0 R >>"), []string{pdftest.Stream("/PatternType 1 "+resources, show)}},
		{"shading pattern", idle, "", with("/Pattern << /P << /PatternType 2 >> >>"), nil},
		{"pattern of a form", useUnknown, "/X Do", with("/XObject << /X 9 0 R >>"), []string{form("/Resources << /Pattern << /P 10 0 R >> >>", ""), pdftest.Stream("/PatternType 1 "+resources, show)}},
		{"soft mask", useUnknown, "", with("/ExtGState << /G << /SMask << /G 9 0 R >> >> >>"), []string{form(resources, show)}},
		{"pattern and page", noDescript, show, with("/Pattern << /P 9 0 R >>"), []string{pdftest.Stream("/PatternType 1 "+resources, show)}},
	} {
		if got, _ := check(t, onePage(tt.content, trueType, "", tt.page, tt.others...)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// An embedded font meets the requirement whether or not something shows it.
func TestEmbeddedFontNeedsNoCertainUse(t *testing.T) {
	const embedded = trueType + " /FontDescriptor 7 0 R"
	if got, _ := check(t, onePage("Q "+show, embedded, "/FontFile2 8 0 R", resources)); got != "pass" {
		t.Errorf("unknown mode: %s", got)
	}
	page := "/Resources << /Pattern << /P 9 0 R >> >>"
	if got, _ := check(t, onePage("", embedded, "/FontFile2 8 0 R", page, pdftest.Stream("/PatternType 1 "+resources, show))); got != "pass" {
		t.Errorf("pattern: %s", got)
	}
}

// What is not known about one font or page hides no failure of another.
func TestEmbeddedFailureStands(t *testing.T) {
	const missing, damaged, ok = "<< /Type /Font /Subtype /TrueType /BaseFont /A >>", "<< /Type /Font /Subtype /TrueType /BaseFont /B /FontDescriptor 12 0 R >>",
		"<< /Type /Font /Subtype /TrueType /BaseFont /C /FontDescriptor << /FontFile2 10 0 R >> >>"
	page := func(n string) string {
		return "/Contents 6 0 R /Resources << /Font << /F " + n + " 0 R >> >>"
	}
	for _, pages := range [][]string{{page("7"), page("8")}, {page("8"), page("7")}, {"/Contents 11 0 R", page("7")}, {page("7"), "/Contents 12 0 R"}} {
		got, result := check(t, pdftest.Annotated("", pages, pdftest.Stream("", show), missing, damaged, ok, pdftest.FontProgram(), pdftest.Stream("", "foo"), "12 0 R"))
		if result.Outcome != rule.OutcomeFail || result.Counts != (rule.Counts{Failed: 1}) || len(result.Findings) != 2 || !strings.Contains(got, facts.WhyNoDescriptor) {
			t.Errorf("%s: %s", pages, got)
		}
	}
}

func TestEmbeddedFindings(t *testing.T) {
	page := func(fonts string) string {
		return "/Contents 7 0 R /Resources << /Font << " + fonts + " >> >>"
	}
	const direct = "/F << /Type /Font /Subtype /Type1 /BaseFont /Direct >>"
	_, result := check(t, pdftest.Annotated("", []string{page("/F 8 0 R"), page("/F 9 0 R /G 8 0 R"), page("/F 8 0 R")},
		pdftest.Stream("", show),
		"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+A#20#2FB >>",
		"<< /Type /Font /Subtype /TrueType /BaseFont /GHIJKL+A#20#2FB >>"))
	if len(result.Findings) != 2 || result.Counts.Failed != 2 {
		t.Fatalf("%+v", result)
	}
	first, second := result.Findings[0], result.Findings[1]
	if want := (rule.Location{On: rule.OnFont, Page: 1, Font: "ABCDEF+A #2FB", Object: "8 0 R"}); first.Location.Page != want.Page || first.Location.Font != want.Font || first.Location.Object != want.Object || first.Location.On != want.On {
		t.Errorf("got %+v, want %+v", first.Location, want)
	}
	if pages, _ := first.Facts["pages"].([]int); first.Facts["page_count"] != 2 || len(pages) != 2 || pages[1] != 3 || second.Location.Page != 2 {
		t.Errorf("%+v, page %d", first.Facts, second.Location.Page)
	}
	if first.ID == second.ID || !first.IDMayMove || !second.IDMayMove {
		t.Errorf("two fonts with one name: %+v", result.Findings)
	}

	// A new export gives the object another number and the subset another tag.
	_, again := check(t, pdftest.Annotated("", []string{page("/F 9 0 R")}, "null", "null", pdftest.Stream("", show), "null", "<< /Type /Font /Subtype /TrueType /BaseFont /MNOPQR+A#20#2FB >>"))
	_, alone := check(t, pdftest.Annotated("", []string{page("/F 8 0 R")}, "null", "null", pdftest.Stream("", show), "<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+A#20#2FB >>"))
	if f := again.Findings[0]; f.ID != alone.Findings[0].ID || f.IDMayMove {
		t.Errorf("%+v after a new export, %+v before it", f, alone.Findings[0])
	}

	// Without an object number, the font is the same on every page.
	_, result = check(t, pdftest.Annotated("", []string{page(direct), page(direct)}, "null", pdftest.Stream("", show)))
	if len(result.Findings) != 1 || result.Findings[0].Facts["page_count"] != 2 || result.Findings[0].Location.Object != "" {
		t.Errorf("%+v", result)
	}
}

// The same drawing on several pages counts for each of them, with the fonts that it has
// there. That it may be painted on one page hides nothing on another.
func TestEmbeddedSharedDrawings(t *testing.T) {
	const (
		missing  = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
		embedded = "<< /Type /Font /Subtype /TrueType /BaseFont /Sample /FontDescriptor << /FontFile2 8 0 R >> >>"
		group    = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Group << /S /Transparency >> "
		own      = "/Resources << /Font << /F 6 0 R >> >>"
	)
	stamp := func(n int) string {
		return fmt.Sprintf("/Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N %d 0 R >> >>]", n)
	}
	font := func(n int, more string) string {
		return fmt.Sprintf("/Resources << /Font << /F %d 0 R >> %s >>", n, more)
	}
	const mask, tiling = "/ExtGState << /G << /SMask << /G 9 0 R >> >> >>", "/Pattern << /P 13 0 R >>"
	pattern := "/Resources << " + tiling + " >>"
	for _, tt := range []struct {
		name, want, first, second string
		pages                     []int
	}{
		{"own resources", noDescript, stamp(9), stamp(9), []int{1, 2}},
		{"fonts of the page", noDescript, stamp(10) + font(7, ""), stamp(10) + font(6, ""), []int{2}},
		{"fonts of both pages", noDescript, stamp(10) + font(6, ""), stamp(10) + font(6, ""), []int{1, 2}},
		{"form inside with the fonts of the page", noDescript, stamp(11) + font(7, ""), stamp(11) + font(6, ""), []int{2}},
		{"soft mask and annotation", noDescript, "/Resources << " + mask + " >>", stamp(9), []int{2}},
		{"soft mask on both pages", useUnknown, "/Resources << " + mask + " >>", "/Resources << " + mask + " >>", []int{1, 2}},
		{"pattern on both pages", useUnknown, pattern, pattern, []int{1, 2}},
		{"pattern with the fonts of the page", useUnknown, font(7, "/Pattern << /P 12 0 R >>"), font(6, "/Pattern << /P 12 0 R >>"), []int{2}},
		{"pattern in the resources of both pages", useUnknown, "/Resources 14 0 R", "/Resources 14 0 R", []int{1, 2}},
		{"pattern in an annotation", useUnknown, stamp(15), stamp(15), []int{1, 2}},
		{"one annotation on both pages", noDescript, font(7, "") + " /Annots [16 0 R]", font(6, "") + " /Annots [16 0 R]", []int{2}},
	} {
		for _, swap := range []bool{false, true} {
			pages, want := []string{tt.first, tt.second}, tt.pages
			if swap {
				slices.Reverse(pages)
				if len(want) == 1 {
					want = []int{3 - want[0]}
				}
			}
			got, result := check(t, pdftest.Annotated("", pages, missing, embedded, pdftest.FontProgram(),
				pdftest.Stream(group+own, show), pdftest.Stream(group, show),
				pdftest.Stream(group+"/Resources << /XObject << /X 10 0 R >> >>", "/X Do"),
				pdftest.Stream("/PatternType 1", show), pdftest.Stream("/PatternType 1 "+own, show), "<< "+tiling+" >>",
				pdftest.Stream(group+pattern, ""),
				"<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N 10 0 R >> >>"))
			if got != tt.want || len(result.Findings) != 1 || !slices.Equal(result.Findings[0].Facts["pages"].([]int), want) || result.Findings[0].Facts["page_count"] != len(want) {
				t.Errorf("%s, swapped %v: got %s on %v, want %s on %v", tt.name, swap, got, result.Findings, tt.want, want)
			}
		}
	}
}

// Fonts written inside the resources count as the same ones only when they are equal. They
// have the IDs that they have as objects of their own.
func TestEmbeddedDirectFonts(t *testing.T) {
	const helvetica = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica "
	for _, tt := range []struct {
		name, first, second string
		fonts               int
	}{
		{"equal", helvetica + "/Encoding /WinAnsiEncoding /FirstChar 5 >>", helvetica + "/FirstChar 5 /Encoding /WinAnsiEncoding >>", 1},
		{"encoding", helvetica + "/Encoding /WinAnsiEncoding >>", helvetica + "/Encoding /MacRomanEncoding >>", 2},
		{"key", helvetica + "/Encoding /WinAnsiEncoding >>", helvetica + "/Other /WinAnsiEncoding >>", 2},
		{"widths", helvetica + "/Widths [500 600] >>", helvetica + "/Widths [500 [600]] >>", 2},
		{"number", helvetica + "/Widths [500.25] >>", helvetica + "/Widths [500.5] >>", 2},
		{"string", helvetica + "/Other (a) >>", helvetica + "/Other (b) >>", 2},
		{"descriptor", helvetica + "/FontDescriptor << /Flags 32 >> >>", helvetica + "/FontDescriptor << /Flags 4 >> >>", 2},
		{"reference", helvetica + "/ToUnicode 6 0 R >>", helvetica + "/ToUnicode 7 0 R >>", 2},
	} {
		content := pdftest.Stream("", "BT /F 9 Tf (A) Tj /G 9 Tf (A) Tj ET")
		page := func(f, g string) string {
			return "/Contents 5 0 R /Resources << /Font << /F " + f + " /G " + g + " >> >>"
		}
		_, direct := check(t, pdftest.Annotated("", []string{page(tt.first, tt.second)}, content, pdftest.Stream("", ""), pdftest.Stream("", "")))
		if len(direct.Findings) != tt.fonts || direct.Counts.Failed != tt.fonts {
			t.Errorf("%s: %+v", tt.name, direct)
		}
		for _, f := range direct.Findings {
			if f.IDMayMove != (tt.fonts > 1) {
				t.Errorf("%s: %+v", tt.name, f)
			}
		}
		if tt.fonts == 1 {
			continue
		}
		_, indirect := check(t, pdftest.Annotated("", []string{page("8 0 R", "9 0 R")}, content, pdftest.Stream("", ""), pdftest.Stream("", ""), tt.first, tt.second))
		if len(indirect.Findings) != 2 || len(direct.Findings) != 2 {
			t.Errorf("%s: %+v as objects", tt.name, indirect)
			continue
		}
		for i, f := range indirect.Findings {
			if g := direct.Findings[i]; f.ID != g.ID || !f.IDMayMove || f.Code != g.Code {
				t.Errorf("%s: %+v as an object, %+v", tt.name, f, g)
			}
		}
	}
}

// A selected glyph of a Type 3 font is content too. It uses the resources of the font or, when
// that has none, of the page. Object 9 is the Type 3 font T, 10 to 14 are glyphs, 6 is a
// font without a program and 7 one with it.
func TestEmbeddedInGlyphs(t *testing.T) {
	const (
		idle      = "pass"
		missing   = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
		embedded  = "<< /Type /Font /Subtype /TrueType /BaseFont /Sample /FontDescriptor << /FontFile2 8 0 R >> >>"
		names     = "/Encoding << /Differences [65 /text /box 68 /gone /broken /form] >> "
		procs     = "/CharProcs << /text 10 0 R /box 11 0 R /broken 14 0 R /form 13 0 R >> "
		own       = "/Resources << /Font << /F 6 0 R >> /XObject << /X 12 0 R >> >> "
		unknown   = "undecided " + facts.WhyPartUnreadable
		image     = "9 0 0 0 9 9 d1 BI /W 8 /H 1 /IM true /F /CCF ID \x00\x10\x01 EI"
		both      = "/Font << /T 9 0 R /F 6 0 R >>"
		bothGood  = "/Font << /T 9 0 R /F 7 0 R >>"
		stampForm = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /Font << /T 9 0 R >> >>"
	)
	in := func(resources string) string { return "/Resources << " + resources + " >>" }
	text := func(s string) string { return "BT /T 9 Tf " + s + " Tj ET" }
	stamp := in(both) + " /Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N 15 0 R >> >>]"
	stampGood := in(bothGood) + " /Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N 15 0 R >> >>]"
	for _, tt := range []struct {
		name, want, content, font string
		pages                     []string
		on                        []int
	}{
		{"text", noDescript, text("(A)"), names + procs + own, []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"other glyph", idle, text("(B)"), names + procs + own, []string{in("/Font << /T 9 0 R >>")}, nil},
		{"both glyphs", noDescript, "BT /T 9 Tf [(B) 5 (BA)] TJ ET", names + procs + own, []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"form in a glyph", noDescript, text("(F)"), names + procs + own, []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"glyph in invisible text", noDescript, "BT /T 9 Tf 3 Tr (A) Tj 0 Tr (A) Tj ET", names + procs + own, []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"glyph that shows itself", noDescript, text("(A)"), "/Encoding << /Differences [65 /a] >> /CharProcs << /a 17 0 R >> " + "/Resources << /Font << /T 9 0 R /F 6 0 R >> >>", []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"image that cannot be skipped", idle, text("(A)"), "/Encoding << /Differences [65 /a] >> /CharProcs << /a 18 0 R >> " + own, []string{in("/Font << /T 9 0 R >>")}, nil},
		{"text after such an image", "undecided " + facts.WhyContentInvalid, text("(A)"), "/Encoding << /Differences [65 /a] >> /CharProcs << /a 19 0 R >> " + own, []string{in("/Font << /T 9 0 R >>")}, nil},
		{"code without a name", useUnknown + " " + facts.WhyPartUnreadable, text("(C)"), names + procs + own, []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"code without a name, glyph with an empty one", useUnknown + " " + facts.WhyPartUnreadable, text("(C)"), names + "/CharProcs << / 11 0 R >> " + own, []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"name without a glyph", idle, text("(D)"), names + procs + own, []string{in("/Font << /T 9 0 R >>")}, nil},
		{"no glyphs", idle, text("(A)"), names + own, []string{in("/Font << /T 9 0 R >>")}, nil},
		{"unreadable glyph", useUnknown + " " + facts.WhyPartUnreadable, text("(E)"), names + procs + own, []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"unknown name", useUnknown, text("(A)"), "/Encoding /WinAnsiEncoding " + procs + "/Resources << /Font << /F 6 0 R >> >>", []string{in("/Font << /T 9 0 R >>")}, []int{1}},
		{"unknown name and resources", unknown, text("(A)"), "/Encoding /WinAnsiEncoding " + procs + "/Resources 14 0 R", []string{in("/Font << /T 9 0 R >>")}, nil},
		{"unknown name, no fonts", idle, text("(A)"), "/Encoding /WinAnsiEncoding " + procs + "/Resources << /ProcSet [/PDF] >>", []string{in(both)}, nil},
		{"resources without the font", "undecided " + facts.WhyFontUnresolved, text("(A)"), names + procs + "/Resources << /Font << /G 6 0 R >> >>", []string{in(both)}, nil},
		{"fonts of the page", noDescript, text("(A)"), names + procs, []string{in(both)}, []int{1}},
		{"other glyph, fonts of the page", idle, text("(B)"), names + procs, []string{in(both)}, nil},
		{"unknown name, fonts of the page", useUnknown, text("(A)"), "/Encoding /WinAnsiEncoding " + procs, []string{in(both)}, []int{1}},
		{"stamp with fonts of the page", noDescript, "", names + procs, []string{stamp}, []int{1}},
		{"stamp with embedded fonts of the page", idle, "", names + procs, []string{stampGood}, nil},
		{"stamp on two pages", noDescript, "", names + procs, []string{stampGood, stamp}, []int{2}},
		{"stamp on two pages, swapped", noDescript, "", names + procs, []string{stamp, stampGood}, []int{1}},
		{"stamp on two pages with own fonts", noDescript, "", names + procs + own, []string{stampGood, stampGood}, []int{1, 2}},
		{"stamp where the name is not known", useUnknown, "", "/Encoding /WinAnsiEncoding " + procs, []string{stampGood, stamp}, []int{2}},
		{"not shown", idle, "BT /T 9 Tf 0 Tr () Tj ET " + text("(B)"), names + procs + own, []string{in("/Font << /T 9 0 R >>")}, nil},
	} {
		pages := slices.Clone(tt.pages)
		n := len(pages) // the objects keep their numbers with one page or two
		if n == 1 {
			pages = append(pages, "")
		}
		content := "16 0 R"
		pages[0] += " /Contents " + content
		got, result := check(t, pdftest.Annotated("", pages, missing, embedded, pdftest.FontProgram(),
			"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 9 9] /FontMatrix [1 0 0 1 0 0] "+tt.font+">>",
			pdftest.Stream("", "9 0 d0 BT /F 9 Tf (A) Tj ET"), pdftest.Stream("", "9 0 0 0 9 9 d1 0 0 9 9 re f"),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+resources, show), pdftest.Stream("", "9 0 d0 /X Do"), "14 0 R",
			pdftest.Stream(stampForm, text("(A)")), pdftest.Stream("", tt.content), pdftest.Stream("", "9 0 d0 "+text("(A)")+" "+show),
			pdftest.Stream("", image), pdftest.Stream("", image+" "+show)))
		var on []int
		for _, f := range result.Findings {
			if pages, _ := f.Facts["pages"].([]int); pages != nil {
				on = pages
			}
		}
		if got != tt.want || !slices.Equal(on, tt.on) {
			t.Errorf("%s: got %q on %v, want %q on %v", tt.name, got, on, tt.want, tt.on)
		}
	}
}

// Every page shows a text with the Type 3 fonts T and U, which have the same glyphs but not
// the same resources. The first object after the pages is a font without a program.
func type3Pages(contents []string, encoding, resourcesT, resourcesU string, glyphs ...string) []byte {
	pages, procs := make([]string, len(contents)), ""
	first := 4 + len(contents) + 6
	objects := []string{"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"}
	number := func(i int) int { return 4 + len(contents) + i }
	for _, resources := range []string{resourcesT, resourcesU} {
		objects = append(objects, fmt.Sprintf("<< /Type /Font /Subtype /Type3 /FontBBox [0 0 9 9] /FontMatrix [1 0 0 1 0 0] %s /CharProcs %d 0 R %s >>", encoding, number(3), resources))
	}
	for i := range glyphs {
		procs += fmt.Sprintf("/%c %d 0 R ", 'A'+i, first+i)
	}
	objects = append(objects, "<< "+procs+" >>",
		pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", "x"),
		pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /Font << /F %d 0 R >> >>", number(0)), show))
	for _, g := range glyphs {
		objects = append(objects, pdftest.Stream("", g))
	}
	for i, c := range contents {
		pages[i] = fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /F %d 0 R /T %d 0 R /U %d 0 R >> >>", first+len(glyphs)+i, number(0), number(1), number(2))
		objects = append(objects, pdftest.Stream("", c))
	}
	return pdftest.Annotated("", pages, objects...)
}

func TestEmbeddedInDoubtfulGlyphs(t *testing.T) {
	const (
		listed  = "/Encoding << /Differences [65 /A] >>"
		text    = "BT /T 9 Tf (A) Tj ET"
		hidden  = "BT /T 9 Tf 3 Tr (A) Tj ET"
		visible = "9 0 d0 " + show
		box     = "9 0 0 0 9 9 d1 0 0 9 9 re f"
		image   = "9 0 0 0 9 9 d1 BI /W 8 /H 1 /IM true /F /CCF ID \x00 ' Tj (A) Tj Do \x10"
		idle    = "not_applicable"
		invalid = "undecided " + facts.WhyContentInvalid
		own     = "/Resources << /Font << /F 5 0 R >> >>"
	)
	for _, tt := range []struct{ name, want, content, encoding, resources, glyph string }{
		// Text outside of a text object is not allowed, but a viewer may show it.
		{"Tj without BT", invalid, text, listed, own, "9 0 d0 /F 9 Tf (A) Tj"},
		{"TJ without BT", invalid, text, listed, own, "9 0 d0 /F 9 Tf [(A)]TJ"},
		{"single quote without BT", invalid, text, listed, own, "9 0 d0 /F 9 Tf (A)'"},
		{"double quote without BT", invalid, text, listed, own, "9 0 d0 /F 9 Tf 0 0 (A)\""},
		{"Tj without BT, fonts of the page", invalid, text, listed, "", "9 0 d0 /F 9 Tf (A) Tj"},
		{"Tj without BT after a visible text", noDescript + " " + facts.WhyContentInvalid, text, listed, own, visible + " (A) Tj"},
		{"image", "pass", text, listed, own, image + " EI"},
		{"image and paths", "pass", text, listed, own, image + " EI Q 0 0 9 9 re f"},
		{"image and text", invalid, text, listed, own, image + " EI " + show},
		{"image and text without BT", invalid, text, listed, own, image + " EI /F 9 Tf (A)'"},
		{"image without an end", invalid, text, listed, own, image},

		{"invisible", idle, hidden, listed, own, visible},
		{"invisible, visible inside", idle, hidden, listed, own, "9 0 d0 BT 0 Tr /F 9 Tf (A) Tj ET"},
		{"invisible, unknown name", idle, hidden, "/Encoding /WinAnsiEncoding", own, box},
		{"invisible, syntax error", idle, hidden, listed, own, "9 0 d0 foo"},
		{"invisible, box", idle, hidden, listed, own, box},
		{"invisible and later visible", noDescript, "BT /T 9 Tf 3 Tr (A) Tj 0 Tr (A) Tj ET", listed, own, visible},
		{"visible and later invisible", noDescript, "BT /T 9 Tf (A) Tj 3 Tr (A) Tj ET", listed, own, visible},
		{"unknown mode", useUnknown, "BT /T 9 Tf 9 Tr (A) Tj ET", listed, own, "9 0 d0 BT 0 Tr /F 9 Tf (A) Tj ET"},

		{"no encoding", useUnknown, text, "", own, visible},
		{"null encoding", useUnknown, text, "/Encoding null", own, visible},
		{"no differences", useUnknown, text, "/Encoding << /Type /Encoding >>", own, visible},
		{"null differences", useUnknown, text, "/Encoding << /Differences null >>", own, visible},
		{"damaged differences", useUnknown, text, "/Encoding << /Differences [65 /A (B)] >>", own, visible},
		{"code that is not listed", useUnknown, text, "/Encoding << /Differences [66 /A] >>", own, visible},
		{"listed beside a base encoding", noDescript, text, "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /A] >>", own, visible},
		{"box beside a base encoding", "pass", text, "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /A] >>", own, box},
	} {
		if got, _ := check(t, type3Pages([]string{tt.content}, tt.encoding, tt.resources, "", tt.glyph)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// What a glyph paints depends on the resources of its font: here X is an image or a form
// with a text.
func TestEmbeddedInSharedGlyphs(t *testing.T) {
	const encoding, glyph = "/Encoding << /Differences [65 /A] >>", "9 0 d0 /X Do"
	const image, form = "/Resources << /XObject << /X 10 0 R >> >>", "/Resources << /XObject << /X 11 0 R >> >>"
	for _, contents := range [][]string{{"BT /T 9 Tf (A) Tj ET", "BT /U 9 Tf (A) Tj ET"}, {"BT /U 9 Tf (A) Tj ET", "BT /T 9 Tf (A) Tj ET"}} {
		for _, swap := range []bool{false, true} {
			resources := []string{image, form}
			if swap {
				slices.Reverse(resources)
			}
			page := 1
			if swap != strings.Contains(contents[1], "/U") {
				page = 2
			}
			got, result := check(t, type3Pages(contents, encoding, resources[0], resources[1], glyph))
			if got != noDescript || !slices.Equal(result.Findings[0].Facts["pages"].([]int), []int{page}) {
				t.Errorf("%s, %s: %s, %+v", contents, resources, got, result.Findings)
			}
		}
	}
}

// An operator ends with its content stream, so the search after an image must not join it
// with the next one. A page with another font tells a wrong pass from "not applicable".
func TestEmbeddedAfterImageInSplitContent(t *testing.T) {
	const (
		image   = "BI /W 8 /H 1 /IM true /F /CCF ID \x80\x08\x00\x80 "
		before  = "BT /E 9 Tf (A) Tj ET "
		idle    = "not_applicable"
		invalid = "undecided " + facts.WhyContentInvalid
	)
	for _, tt := range []struct {
		name, want string
		content    []string
	}{
		{"Tj, ET", invalid, []string{image + "EI Q BT /F 9 Tf (A) Tj", "ET"}},
		{"TJ, ET", invalid, []string{image + "EI Q BT /F 9 Tf [(A)] TJ", "ET"}},
		{"single quote, ET", invalid, []string{image + "EI Q BT /F 9 Tf (A) '", "ET"}},
		{"double quote, ET", invalid, []string{image + "EI Q BT /F 9 Tf 0 0 (A) \"", "ET"}},
		{"Do, Q", invalid, []string{image + "EI q /X Do", "Q"}},
		{"name, Do", invalid, []string{image + "EI q /X", "Do Q"}},
		{"BT, Tj", invalid, []string{image + "EI BT /F 9 Tf", "(A)", "Tj", "ET"}},
		{"EI, text and image", invalid, []string{image + "EI", "Q " + show + " " + image + "EI Q"}},
		{"no EI in the first stream", invalid, []string{image, "EI Q"}},
		{"half an EI", invalid, []string{image + "E", "I Q"}},
		{"whole", invalid, []string{image + "EI Q " + show}},
		{"nothing after it", idle, []string{image + "EI"}},
		{"EI after the data", idle, []string{strings.TrimSuffix(image, " ") + "EI"}},
		{"no text after it", idle, []string{image + "EI Q", "0 0 9 9 re", "f"}},
		{"operator inside the data", idle, []string{image + "Tj (A) ' Do EI Q", "Q"}},
		{"parts of operators", idle, []string{image + "EI T", "j D", "o /TjQ /DoX"}},
	} {
		for _, with := range []string{"", before} {
			want, failed := tt.want, 0
			for _, missing := range []bool{false, true} {
				content := slices.Clone(tt.content)
				content[0] = with + content[0]
				if with != "" && want == idle {
					want = "pass"
				}
				if missing { // before the image
					content[0], failed = show+" "+content[0], 1
					want = strings.TrimSpace(noDescript + " " + strings.TrimPrefix(tt.want, "undecided "))
					want = strings.TrimSuffix(want, " "+idle)
				}
				streams, objects := "", []string{"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
					"<< /Type /Font /Subtype /TrueType /BaseFont /Sample /FontDescriptor << /FontFile2 7 0 R >> >>", pdftest.FontProgram(),
					pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /Font << /F 5 0 R >> >>", show)}
				for i, c := range content {
					streams += fmt.Sprintf("%d 0 R ", 9+i)
					objects = append(objects, pdftest.Stream("", c))
				}
				got, result := check(t, pdftest.Annotated("", []string{"/Contents [" + streams + "] /Resources << /Font << /F 5 0 R /E 6 0 R >> /XObject << /X 8 0 R >> >>"}, objects...))
				if got != want || result.Counts.Failed != failed {
					t.Errorf("%s, %q before it, missing font %v: got %q, want %q", tt.name, with, missing, got, want)
				}
			}
		}
	}
}

// TestEmbeddedFontProgramValidation verifies ISO 14289-1 7.21.4.1 when an
// embedded font program stream is malformed, empty, undecodable, or uses an
// unsupported valid format feature.
func TestEmbeddedFontProgramValidation(t *testing.T) {
	const (
		described   = " /FontDescriptor 7 0 R"
		invalid     = "fail " + facts.WhyInvalidProgram
		unreadable  = "undecided " + facts.WhyProgramUnreadable
		unsupported = "undecided " + facts.WhyProgramUnsupported
	)
	composite := func(descendant string) string {
		return "/Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /DescendantFonts [<< " + descendant + " >>]"
	}
	ffSFNT := "\x00\x01\x00\x00\x00\x01" + strings.Repeat("\xFF", 22)
	// Truncated SFNT: valid header claiming 1 table ("head") whose data is cut short.
	truncSFNT := "\x00\x01\x00\x00\x00\x01\x00\x10\x00\x00\x00\x00head\x00\x00\x00\x00\x00\x00\x00\x1c\x00\x00\x00\x36short"
	// Minimal valid OTTO OpenType CFF program containing ONLY a CFF table (no
	// TrueType head/maxp/hhea/hmtx tables), valid per ISO 32000-1 Table 126.
	cffData := []byte{
		1, 0, 4, 2,
		0, 1, 1, 1, 5, 'T', 'e', 's', 't',
		0, 1, 1, 1, 3, 139 + 24, 17,
		0, 0,
		0, 0,
		0, 1, 1, 1, 2, 14,
	}
	ottoCFFOnly := make([]byte, 12+16+len(cffData))
	copy(ottoCFFOnly[0:4], "OTTO")
	ottoCFFOnly[5] = 1 // numTables = 1
	copy(ottoCFFOnly[12:16], "CFF ")
	ottoCFFOnly[23] = 28 // offset = 28
	ottoCFFOnly[27] = byte(len(cffData))
	copy(ottoCFFOnly[28:], cffData)

	for _, tt := range []struct {
		name       string
		content    string
		font       string
		descriptor string
		stream     string
		want       string
	}{
		{"TrueType garbage bytes fails", show, trueType + described, "/FontFile2 9 0 R", pdftest.Stream("", "not a real font!"), invalid},
		{"CIDFontType2 garbage bytes fails", show, composite("/Subtype /CIDFontType2" + described), "/FontFile2 9 0 R", pdftest.Stream("", "not a real font!"), invalid},
		{"TrueType empty stream fails", show, trueType + described, "/FontFile2 9 0 R", pdftest.Stream("", ""), invalid},
		{"TrueType 00010000+FF table directory fails", show, trueType + described, "/FontFile2 9 0 R", pdftest.Stream("", ffSFNT), invalid},
		{"TrueType truncated table data fails", show, trueType + described, "/FontFile2 9 0 R", pdftest.Stream("", truncSFNT), invalid},
		{"OpenType CFF-only without TrueType tables passes", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile3 9 0 R", pdftest.Stream("/Subtype /OpenType", string(ottoCFFOnly)), "pass"},
		{"OpenType garbage bytes fails", show, trueType + described, "/FontFile3 9 0 R", pdftest.Stream("/Subtype /OpenType", "not a real font!"), invalid},
		{"Type1C garbage bytes fails", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile3 9 0 R", pdftest.Stream("/Subtype /Type1C", "not a real font!"), invalid},
		{"CIDFontType0C garbage bytes fails", show, composite("/Subtype /CIDFontType0" + described), "/FontFile3 9 0 R", pdftest.Stream("/Subtype /CIDFontType0C", "not a real font!"), invalid},
		{"Type1 garbage bytes fails", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile 9 0 R", pdftest.Stream("", "not a real font!"), invalid},
		{"Type1 single 0x80 fails", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile 9 0 R", pdftest.Stream("", "\x80"), invalid},
		{"Type1 bare eexec fails", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile 9 0 R", pdftest.Stream("", "eexec\n"), invalid},
		{"Type1 hello world eexec fails", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile 9 0 R", pdftest.Stream("", "hello world eexec"), invalid},
		{"Type1 eexec without CharStrings fails", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile 9 0 R", pdftest.Stream("", "%!PS-AdobeFont-1.0\ncurrentfile eexec\n0000000000000000\n"), invalid},
		{"corrupt FlateDecode stream undecided", show, trueType + described, "/FontFile2 9 0 R", pdftest.Stream("/Filter /FlateDecode", "not valid zlib data"), unreadable},
		{"unsupported TTC collection undecided", show, trueType + described, "/FontFile2 9 0 R", pdftest.Stream("", "ttcf\x00\x01\x00\x00\x00\x00\x00\x01"), unsupported},
		{"unsupported CFF2 undecided", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile3 9 0 R", pdftest.Stream("/Subtype /Type1C", "\x02\x00\x05\x00\x00"), unsupported},
		{"unsupported valid PFB undecided", show, "/Subtype /Type1 /BaseFont /Sample" + described, "/FontFile 9 0 R", pdftest.Stream("", "\x80\x01\x04\x00\x00\x00%!\r\n\x80\x03"), unsupported},
		{"garbage bytes on invisible mode 3 font not_applicable", "BT /F 9 Tf 3 Tr (A) Tj ET", trueType + described, "/FontFile2 9 0 R", pdftest.Stream("", "not a real font!"), "not_applicable"},
		{"garbage bytes on unknown rendering mode undecided", "BT /F 9 Tf 9 Tr (A) Tj ET", trueType + described, "/FontFile2 9 0 R", pdftest.Stream("", "not a real font!"), useUnknown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := onePage(tt.content, tt.font, tt.descriptor, resources, tt.stream)
			if got, _ := check(t, data); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// Repeated over-limit Flate font bombs must be charged against the cumulative
// 256 MiB font-program decode budget so checking stops deterministically after
// four 64 MiB refusals rather than decoding subsequent font streams.
func TestEmbeddedFontBombDecodeBudget(t *testing.T) {
	// Build a compact Flate stream that expands past 64 MiB (exceeds default byte limit).
	var zbuf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&zbuf, zlib.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	zeros := make([]byte, 1<<20)
	for range 66 {
		if _, err := zw.Write(zeros); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	bombStream := pdftest.Stream("/Filter /FlateDecode", zbuf.String())

	// Four distinct bomb streams exhaust the 256 MiB budget (4 * 64 MiB), so a
	// fifth font with invalid bytes must be skipped (undecided) rather than decoded
	// and failed.
	const nBombs = 4
	var content strings.Builder
	var fontRes strings.Builder
	var others []string
	content.WriteString("BT ")
	// Objects: 1=Catalog, 2=Pages, 3=Page, 4=Contents, then 3 objects per font.
	addFont := func(i int, stream string) {
		fontObj := 5 + i*3
		descObj := fontObj + 1
		stmObj := fontObj + 2
		fmt.Fprintf(&fontRes, "/F%d %d 0 R ", i, fontObj)
		fmt.Fprintf(&content, "/F%d 9 Tf (A) Tj ", i)
		others = append(others,
			fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /Bomb%d /FontDescriptor %d 0 R >>", i, descObj),
			fmt.Sprintf("<< /Type /FontDescriptor /FontName /Bomb%d /FontFile2 %d 0 R >>", i, stmObj),
			stream,
		)
	}
	for i := range nBombs {
		addFont(i, bombStream)
	}
	addFont(nBombs, pdftest.Stream("", "not a real font!"))
	content.WriteString("ET")

	objs := append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /Font << %s >> >> >>", fontRes.String()),
		pdftest.Stream("", content.String()),
	}, others...)
	pdfData := pdftest.Serialize(objs)

	doc, err := facts.Open(t.Context(), pdfData)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Embedded(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != rule.OutcomeUndecided {
		t.Fatalf("outcome = %s (findings=%+v), want undecided after 4*64 MiB bomb budget exhaustion", res.Outcome, res.Findings)
	}
	if res.Counts.Failed != 0 || len(res.Findings) != nBombs+1 {
		t.Fatalf("counts=%+v findings=%d, want 0 failed and %d undecided findings", res.Counts, len(res.Findings), nBombs+1)
	}
	for _, f := range res.Findings {
		if f.Code != facts.WhyProgramUnreadable {
			t.Errorf("finding code = %q, want %q", f.Code, facts.WhyProgramUnreadable)
		}
	}
}

// Tiny non-limit decode errors must NOT exhaust the 256 MiB font-program budget
// and hide a real failure on a later font.
func TestEmbeddedFontTinyCorruptDoesNotStarveLaterFont(t *testing.T) {
	const nCorrupt = 5
	var content strings.Builder
	var fontRes strings.Builder
	var others []string
	content.WriteString("BT ")
	addFont := func(i int, stream string) {
		fontObj := 5 + i*3
		descObj := fontObj + 1
		stmObj := fontObj + 2
		fmt.Fprintf(&fontRes, "/F%d %d 0 R ", i, fontObj)
		fmt.Fprintf(&content, "/F%d 9 Tf (A) Tj ", i)
		others = append(others,
			fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /Font%d /FontDescriptor %d 0 R >>", i, descObj),
			fmt.Sprintf("<< /Type /FontDescriptor /FontName /Font%d /FontFile2 %d 0 R >>", i, stmObj),
			stream,
		)
	}
	for i := range nCorrupt {
		addFont(i, pdftest.Stream("/Filter /FlateDecode", "not valid zlib"))
	}
	addFont(nCorrupt, pdftest.Stream("", "not a real font!"))
	content.WriteString("ET")

	objs := append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /Font << %s >> >> >>", fontRes.String()),
		pdftest.Stream("", content.String()),
	}, others...)

	doc, err := facts.Open(t.Context(), pdftest.Serialize(objs))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Embedded(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != rule.OutcomeFail || res.Counts.Failed != 1 {
		t.Fatalf("outcome=%s counts=%+v, want fail with 1 failure on the 6th font", res.Outcome, res.Counts)
	}
	foundInvalid := false
	for _, f := range res.Findings {
		if f.Code == facts.WhyInvalidProgram {
			foundInvalid = true
		}
	}
	if !foundInvalid {
		t.Fatalf("expected %s finding for the 6th font, got %+v", facts.WhyInvalidProgram, res.Findings)
	}
}
