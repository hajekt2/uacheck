package annotations

import (
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestPrinterMarkAppearance(t *testing.T) {
	const (
		bare   = "undecided artifact-mark-missing"
		linked = "fail appearance-in-structure"
		line   = "0 0 m 9 9 l S "
		marked = "/Artifact BMC " + line + "EMC "
		form   = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] "
		mark   = "<< /Subtype /PrinterMark /AP << /N 6 0 R >> >>"
		// The element 7 has the mark 0 of the stream 6.
		root = "/K 7 0 R /ParentTree << /Nums [0 [7 0 R]] >>"
		elem = "<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm 6 0 R /MCID 0 >> >>"
	)
	for _, tt := range []struct {
		name, want, annot, dict, content string
		others                           []string // from 8
	}{
		{"marked", "pass", mark, "", marked, nil},
		{"marked with properties", "pass", mark, "", "/Artifact << /Type /Page >> BDC " + line + "EMC", nil},
		{"artifact in another mark", "pass", mark, "", "/Span BMC " + marked + "EMC", nil},
		{"unmarked", bare, mark, "", line, nil},
		{"partly marked", bare, mark, "", marked + line, nil},
		{"another mark", bare, mark, "", "/Span BMC " + line + "EMC", nil},
		{"nothing painted", "pass", mark, "", "q Q", nil},
		{"content of an element", linked, mark, "/StructParents 0", "/P << /MCID 0 >> BDC " + line + "EMC", nil},
		{"content of an element in an artifact", linked, mark, "/StructParents 0", "/Artifact BMC /P << /MCID 0 >> BDC " + line + "EMC EMC", nil},
		{"identifier without an element", bare, mark, "/StructParents 0", "/P << /MCID 5 >> BDC " + line + "EMC", nil},
		{"form that is marked outside", "pass", mark, "/Resources << /XObject << /X 8 0 R >> >>", "/Artifact BMC /X Do EMC", []string{pdftest.Stream(form, line)}},
		{"form that is marked inside", "pass", mark, "/Resources << /XObject << /X 8 0 R >> >>", "/X Do", []string{pdftest.Stream(form, marked)}},
		{"unmarked form", bare, mark, "/Resources << /XObject << /X 8 0 R >> >>", "/X Do", []string{pdftest.Stream(form, line)}},
		{"form that paints itself", "undecided " + facts.WhyFormCycle, mark, "/Resources << /XObject << /X 6 0 R >> >>", "/Artifact BMC /X Do EMC", nil},
		{"hidden", bare, "<< /Subtype /PrinterMark /F 2 /AP << /N 6 0 R >> >>", "", line, nil},
		{"off the page", bare, "<< /Subtype /PrinterMark /Rect [300 10 310 20] /AP << /N 6 0 R >> >>", "", line, nil},
		{"one of two states", bare, "<< /Subtype /PrinterMark /AP << /N << /A 6 0 R /B 8 0 R >> >> >>", "", marked, []string{pdftest.Stream(form, line)}},
		{"no appearance", "not_applicable", "<< /Subtype /PrinterMark >>", "", line, nil},
		{"another annotation", "not_applicable", "<< /Subtype /Square /AP << /N 6 0 R >> >>", "", line, nil},
		{"no type", "undecided type-missing", "<< /AP << /N 6 0 R >> >>", "", line, nil},
		{"damaged content", "undecided content-decode-unavailable", mark, "/Filter /FlateDecode", marked, nil},
		{"unfinished mark", "undecided " + facts.WhyMarkedUnclosed, mark, "", "/Artifact BMC " + line, nil},
	} {
		page := "/Annots [5 0 R]"
		runPages(t, tt.name, PrinterMarkAppearance, tt.want, root, []string{page}, append([]string{tt.annot, pdftest.Stream(form+tt.dict, tt.content), elem}, tt.others...)...)
	}
	runPages(t, "no annotations", PrinterMarkAppearance, "not_applicable", root, []string{""})
	r := runPages(t, "on the second page", PrinterMarkAppearance, bare, "", []string{"", "/Annots [6 0 R]"}, mark[:len(mark)-len("6 0 R >> >>")]+"7 0 R >> >>", pdftest.Stream(form, line+marked))
	if f := r.Findings[0]; f.Location.On != rule.OnAnnotation || f.Location.Page != 2 || f.Location.Object != "6 0 R" || fmt.Sprint(f.Facts["items"], f.Facts["unmarked_items"], f.Facts["structure_items"]) != "2 1 0" {
		t.Errorf("%+v", f)
	}
}

// An element can have the content of an appearance by its K alone (ISO 32000-1, 14.7.4.2), also when
// the parent tree is missing or says nothing about it. What the tree lost can be such an element.
func TestPrinterMarkAppearanceListedByElements(t *testing.T) {
	const (
		linked = "fail appearance-in-structure"
		form   = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] "
		line   = "0 0 m 9 9 l S "
		within = "/Artifact BMC /P << /MCID 0 >> BDC " + line + "EMC EMC"
		itself = "/Artifact << /MCID 0 >> BDC " + line + "EMC"
		paint  = "/Artifact BMC /X Do EMC"
		names  = "/Resources << /XObject << /X 8 0 R >> >>"
		root   = "/K 7 0 R"
		mark   = "<< /Subtype /PrinterMark /AP << /N 6 0 R >> >>"
	)
	elem := func(kid string) string { return "<< /Type /StructElem /S /P /P 3 0 R /K " + kid + " >>" }
	mcr := func(entries string) string { return elem("<< /Type /MCR /Pg 4 0 R " + entries + " >>") }
	nested := []string{pdftest.Stream(form, "/P << /MCID 0 >> BDC "+line+"EMC")}
	listed := mcr("/Stm 6 0 R /MCID 0")
	for _, tt := range []struct {
		name, want, root, dict, content, element string
		others                                   []string // from 8
	}{
		{"in an artifact", linked, root, "", within, listed, nil},
		{"artifact with the identifier", linked, root, "", itself, listed, nil},
		{"identifier in the resources", linked, root, "/Resources << /Properties << /M << /MCID 0 >> >> >>", "/Artifact /M BDC " + line + "EMC", listed, nil},
		{"not in an artifact", linked, root, "", "/P << /MCID 0 >> BDC " + line + "EMC", listed, nil},
		{"parent tree without the stream", linked, root + " /ParentTree << /Nums [] >>", "", within, listed, nil},
		{"parent tree that says otherwise", linked, root + " /ParentTree << /Nums [0 [null]] >>", "/StructParents 0", within, listed, nil},
		{"damaged parent tree", linked, root + " /ParentTree 3 0 R /ParentTree 3 0 R", "", within, listed, nil},
		{"in a nested form", linked, root, names, paint, mcr("/Stm 8 0 R /MCID 0"), nested},
		{"nested form as a whole", linked, root, names, paint, elem("<< /Type /OBJR /Pg 4 0 R /Obj 8 0 R >>"), nested},
		{"image as a whole", linked, root, names, paint, elem("<< /Type /OBJR /Pg 4 0 R /Obj 8 0 R >>"),
			[]string{pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "x")}},
		{"appearance as a whole", linked, root, "", "/Artifact BMC " + line + "EMC", elem("<< /Type /OBJR /Pg 4 0 R /Obj 6 0 R >>"), nil},
		{"appearance as a whole, by the parent tree", linked, root + " /ParentTree << /Nums [2 7 0 R] >>", "/StructParent 2", "/Artifact BMC " + line + "EMC", elem("[]"), nil},

		{"another identifier", "pass", root, "", within, mcr("/Stm 6 0 R /MCID 1"), nil},
		{"content of the page", "pass", root, "", within, mcr("/MCID 0"), nil},
		{"identifier of another stream", "pass", root, "", within, mcr("/Stm 8 0 R /MCID 0"), nested},

		{"damaged kid", "undecided " + facts.WhyUnreadable, root, "", within, elem("[8 0 R]"), []string{"8 0 R"}},
		{"damaged stream of the reference", "undecided " + facts.WhyUnreadable, root, "", within, mcr("/Stm 8 0 R /MCID 0"), []string{"8 0 R"}},
		{"reference without its type", "undecided " + facts.WhyNoType, root, "", within, elem("<< /Stm 6 0 R /MCID 0 >>"), nil},
		{"reference in the root", "undecided " + facts.WhyBadKid, "/K << /Type /MCR /Pg 4 0 R /Stm 6 0 R /MCID 0 >>", "", within, elem("[]"), nil},
		{"identifier that is no number of a mark", "undecided " + facts.WhyBadMCID, root, "", "/Artifact << /MCID -1 >> BDC " + line + "EMC", listed, nil},
		{"unknown name of the identifier", "undecided " + facts.WhyPartUnreadable, root, "/Resources << >>", "/Artifact /M BDC " + line + "EMC", listed, nil},
		{"damaged root", "undecided " + facts.WhyDuplicateKey, root + " " + root, "", within, listed, nil},
		{"damaged kid and no identifier", "undecided " + facts.WhyUnreadable, root, "", "/Artifact BMC " + line + "EMC", elem("[8 0 R]"), []string{"8 0 R"}},
		{"damaged object of a reference", "undecided " + facts.WhyUnreadable, root, "", "/Artifact BMC " + line + "EMC", elem("<< /Type /OBJR /Obj 8 0 R /Obj 8 0 R >>"), []string{"null"}},
		{"damaged kid beside the reference", linked, root, "", within, elem("[8 0 R << /Type /MCR /Pg 4 0 R /Stm 6 0 R /MCID 0 >>]"), []string{"8 0 R"}},
	} {
		r := runPages(t, tt.name, PrinterMarkAppearance, tt.want, tt.root, []string{"/Annots [5 0 R]"}, append([]string{mark, pdftest.Stream(form+tt.dict, tt.content), tt.element}, tt.others...)...)
		if tt.want == linked && len(r.Findings) > 0 && r.Findings[0].Facts["structure_items"] != 1 {
			t.Errorf("%s: %v", tt.name, r.Findings[0].Facts)
		}
	}
}

// An appearance without resources looks up its marks by name in those of the page, so it can be an
// artifact on one page and content of an element on another one.
func TestPrinterMarkAppearanceByNameOfThePage(t *testing.T) {
	const (
		linked  = "fail appearance-in-structure"
		mark    = "<< /Subtype /PrinterMark /Rect [10 10 20 20] /AP << /N 7 0 R >> >>"
		tagged  = "/Properties << /M << /MCID 0 >> >>"
		plain   = "/Properties << /M << >> >>"
		damaged = "/Properties << /M 9 0 R >>"
	)
	for _, tt := range []struct{ name, want, first, second, annots string }{
		{"two marks, tagged second", linked, plain, tagged, "6 0 R|10 0 R"},
		{"two marks, tagged first", linked, tagged, plain, "6 0 R|10 0 R"},
		{"one mark on both pages, tagged second", linked, plain, tagged, "6 0 R|6 0 R"},
		{"one mark on both pages, tagged first", linked, tagged, plain, "6 0 R|6 0 R"},
		{"one mark on both pages, unreadable second", "undecided " + facts.WhyUnreadable, plain, damaged, "6 0 R|6 0 R"},
		{"one mark on both pages, shown on the second", linked, plain + " >> /CropBox [50 50 60 60] /Other <<", tagged, "6 0 R|6 0 R"},
		{"one mark on both pages, never tagged", "pass", plain, plain, "6 0 R|6 0 R"},
	} {
		first, second, _ := strings.Cut(tt.annots, "|")
		r := runPages(t, tt.name, PrinterMarkAppearance, tt.want, "/K 8 0 R", []string{"/Annots [" + first + "] /Resources << " + tt.first + " >>", "/Annots [" + second + "] /Resources << " + tt.second + " >>"},
			mark, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", "/Artifact /M BDC 0 0 m 9 9 l S EMC"),
			"<< /Type /StructElem /S /P /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm 7 0 R /MCID 0 >> >>", "9 0 R", mark)
		if tt.want == linked && len(r.Findings) > 0 && fmt.Sprint(r.Findings[0].Facts["items"], r.Findings[0].Facts["structure_items"]) != "1 1" {
			t.Errorf("%s: %v", tt.name, r.Findings[0].Facts)
		}
	}
}

// All of normal, rollover and down count, and what cannot be read of them.
func TestPrinterMarkAppearanceEntries(t *testing.T) {
	const (
		form = "/Type /XObject /Subtype /Form /BBox [0 0 9 9] "
		line = "0 0 m 9 9 l S "
	)
	for _, tt := range []struct{ name, want, appearance string }{
		{"all marked", "pass", "/AP << /N 6 0 R /R 6 0 R /D 6 0 R >>"},
		{"unmarked rollover", "undecided artifact-mark-missing", "/AP << /N 6 0 R /R 7 0 R >>"},
		{"unmarked down", "undecided artifact-mark-missing", "/AP << /N 6 0 R /D << /On 7 0 R >> >>"},
		{"unreadable", "undecided " + facts.WhyUnreadable, "/AP 8 0 R"},
		{"unreadable normal", "undecided " + facts.WhyUnreadable, "/AP << /N 8 0 R >>"},
		{"unreadable rollover", "undecided " + facts.WhyUnreadable, "/AP << /N 6 0 R /R 8 0 R >>"},
		{"unreadable down", "undecided " + facts.WhyUnreadable, "/AP << /N 6 0 R /D 8 0 R >>"},
		{"unreadable state", "undecided " + facts.WhyUnreadable, "/AP << /N << /On 6 0 R /Off 8 0 R >> >>"},
	} {
		runPages(t, tt.name, PrinterMarkAppearance, tt.want, "", []string{"/Annots [5 0 R]"}, "<< /Subtype /PrinterMark "+tt.appearance+" >>",
			pdftest.Stream(form, "/Artifact BMC "+line+"EMC"), pdftest.Stream(form, line), "8 0 R")
	}
}

func TestPrinterMarkAppearanceOfALostPage(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 2 /MediaBox [0 0 99 99] >>", "<< /Type /Page /Parent 2 0 R /Annots [4 0 R] >>",
		"<< /Subtype /PrinterMark /AP << /N 5 0 R >> >>", pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", "/Artifact BMC 0 0 m 9 9 l S EMC"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := PrinterMarkAppearance(t.Context(), doc)
	if err != nil || r.Outcome != rule.OutcomeUndecided || r.Counts.Passed != 1 || r.Findings[0].Code != "page-tree-incomplete" {
		t.Errorf("%+v, %v", r, err)
	}
}

// Many marks share one appearance, which is read once. When reading stops at a limit, no mark
// that was not read passes.
func TestPrinterMarkAppearanceLimits(t *testing.T) {
	const marks = 3000
	const form = "/Type /XObject /Subtype /Form /BBox [0 0 9 9]"
	file := func(shared bool) []byte {
		var annots strings.Builder
		var objects []string
		for i := range marks {
			fmt.Fprintf(&annots, "%d 0 R ", 6+i)
			ap := "5 0 R"
			if !shared {
				ap = fmt.Sprintf("%d 0 R", 6+marks+i)
			}
			objects = append(objects, "<< /Subtype /PrinterMark /AP << /N "+ap+" >> >>")
		}
		stream := pdftest.Stream(form+" /Resources << /XObject << /X "+fmt.Sprint(6+2*marks)+" 0 R >> >>", "/Artifact BMC "+strings.Repeat("/X Do ", 20)+"EMC")
		objects = append([]string{stream}, objects...)
		for range marks {
			objects = append(objects, stream)
		}
		objects = append(objects, pdftest.Stream(form, strings.Repeat("0 0 1 1 re f ", 2000)))
		return pdftest.Annotated("", []string{"/Annots [" + annots.String() + "]"}, objects...)
	}
	for _, tt := range []struct {
		name   string
		shared bool
		want   rule.Outcome
	}{{"shared", true, rule.OutcomePass}, {"own", false, rule.OutcomeUndecided}} {
		doc, err := facts.Open(t.Context(), file(tt.shared))
		if err != nil {
			t.Fatal(err)
		}
		r, err := PrinterMarkAppearance(t.Context(), doc)
		if err != nil || r.Outcome != tt.want || r.Counts.Passed == 0 {
			t.Errorf("%s: %s %+v, %v", tt.name, r.Outcome, r.Counts, err)
		}
		if tt.want == rule.OutcomeUndecided && (r.Counts.Passed == marks || r.Findings[0].Code != facts.WhyContentLimit) {
			t.Errorf("%s: %+v %s", tt.name, r.Counts, r.Findings[0].Code)
		}
	}
}

func TestPrinterMarkAppearanceStop(t *testing.T) {
	stopAnywhere(t, PrinterMarkAppearance, pdftest.Annotated("", []string{"/Annots [5 0 R 5 0 R]"}, "<< /Subtype /PrinterMark /AP << /N 6 0 R >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", "/Artifact BMC 0 0 m 9 9 l S EMC")), rule.Counts{Passed: 1})
}
