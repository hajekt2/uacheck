package contrast

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

const sampleText = "BT /F1 12 Tf 10 50 Td (HI) Tj ET"

func twoPagePDF(first, content, resources, entries string, more ...string) []byte {
	if !strings.Contains(entries, "/MediaBox") {
		entries += " /MediaBox [0 0 100 100]"
	}
	return pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >> /Contents 7 0 R >>",
		"<< /Type /Page /Parent 2 0 R " + entries + " /Resources << /Font << /F1 5 0 R /F2 9 0 R >> " + resources + " >> /Contents 8 0 R >>",
		"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding /ToUnicode 10 0 R >>",
		"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
		pdftest.Stream("", first+" "+sampleText),
		pdftest.Stream("", content),
	}, more...))
}

func requireUndecidedPage2(t *testing.T, res rule.Result, code string) {
	t.Helper()
	if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{Passed: 1}) {
		t.Errorf("got %s %+v, want undecided with 1 pass from page 1", res.Outcome, res.Counts)
	}
	if len(res.Findings) != 1 || res.Findings[0].Outcome != rule.OutcomeUndecided ||
		res.Findings[0].Location.On != rule.OnPage || res.Findings[0].Location.Page != 2 ||
		res.Findings[0].Code != code {
		t.Errorf("findings = %+v, want page 2 undecided with code %q", res.Findings, code)
	}
}

func TestPageThatCannotBeReadIsUndecided(t *testing.T) {
	mapping := pdftest.Stream("", asciiToUnicode())
	form := func(dict, content string) string {
		return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] "+dict, content)
	}
	const drawn, useX = "/X Do ", "/XObject << /X 9 0 R >>"
	composite := "<< /Type /Font /Subtype /Type0 /BaseFont /A /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /A /FontDescriptor 6 0 R >>] "

	for _, tc := range []struct {
		name, code, content, resources, entries, object string
	}{
		{name: "unknown operator", code: "page-content-invalid", content: sampleText + " foo"},
		{name: "wrong operand", code: "page-content-invalid", content: sampleText + " (a) w"},
		{name: "operator inside text object", code: "page-content-invalid", content: "BT 1 0 0 1 0 0 cm /F1 12 Tf 10 50 Td (HI) Tj ET"},
		{name: "Q without q", code: "page-content-invalid", content: "Q " + sampleText},
		{name: "EMC without BMC", code: "page-content-invalid", content: "EMC " + sampleText},
		{name: "EX without BX", code: "page-content-invalid", content: "EX " + sampleText},
		{name: "text mode out of range", code: "page-content-invalid", content: "9 Tr " + sampleText},
		{name: "operands left over", code: "page-content-invalid", content: sampleText + " 1 2"},
		{name: "unfinished string", code: "page-content-invalid", content: sampleText + " (abc"},
		{name: "damaged inline image", code: "page-content-invalid", content: sampleText + " BI /W 1 /H 1 /BPC 8 /CS /G ID aaaaaa EI"},
		{name: "operand nested too deep", code: "page-content-limit", content: sampleText + " " + strings.Repeat("[", 66) + strings.Repeat("]", 66) + " TJ"},
		{name: "too many operands", code: "page-content-limit", content: sampleText + " [" + strings.Repeat("0 ", 100_001) + "] TJ"},
		{name: "inline image over byte limit", code: "page-content-limit", content: sampleText + " BI /W 99999 /H 99999 /BPC 8 /CS /G ID a EI"},
		{name: "inline image with JPEG filter", code: "inline-image-not-supported", content: sampleText + " BI /W 1 /H 1 /BPC 8 /CS /G /F /DCT ID a EI"},
		{name: "inline image with named colour space", code: "inline-image-not-supported", content: sampleText + " BI /W 1 /H 1 /BPC 8 /CS /X ID a EI", resources: "/ColorSpace << /X /DeviceGray >>"},
		{name: "missing form", code: "page-parts-unreadable", content: sampleText + " /Y Do"},
		{name: "dangling xobject ref", code: "page-parts-unreadable", content: sampleText + " /Y Do", resources: "/XObject << /Y 99 0 R >>"},
		{name: "xobject without subtype", code: "page-parts-unreadable", content: drawn + sampleText, resources: useX, object: pdftest.Stream("/Type /XObject", "")},
		{name: "corrupt form stream", code: "page-parts-unreadable", content: drawn + sampleText, resources: useX, object: form("/Resources << >> /Filter /FlateDecode", "no")},
		{name: "form with null resources", code: "page-parts-unreadable", content: drawn + sampleText, resources: useX, object: form("/Resources null", "")},
		{name: "form with null matrix", code: "page-parts-unreadable", content: drawn + sampleText, resources: useX, object: form("/Resources << >> /Matrix null", "")},
		{name: "cyclic form", code: "page-parts-unreadable", content: drawn + sampleText, resources: useX, object: form("/Resources << /XObject << /X 9 0 R >> >>", "/X Do")},
		{name: "damaged content in form", code: "page-content-invalid", content: drawn + sampleText, resources: useX, object: form("/Resources << >>", "Q")},
		{name: "form showing text", code: "form-not-supported", content: drawn + sampleText, resources: useX, object: form("/Resources << /Font << /F1 5 0 R >> >>", sampleText)},
		{name: "form without resources", code: "form-not-supported", content: drawn + sampleText, resources: useX, object: form("", "")},
		{name: "text before any font", code: "font-unreadable", content: "BT (HI) Tj ET"},
		{name: "missing font", code: "font-unreadable", content: "BT /F9 12 Tf (HI) Tj ET"},
		{name: "composite font without encoding", code: "font-unreadable", content: "BT /F2 12 Tf (HI) Tj ET", object: composite + ">>"},
		{name: "composite font with null encoding", code: "font-unreadable", content: "BT /F2 12 Tf (HI) Tj ET", object: composite + "/Encoding null >>"},
		{name: "vertical writing", code: "font-not-supported", content: "BT /F2 12 Tf (HI) Tj ET", object: composite + "/Encoding /Identity-V >>"},
		{name: "undecodable text characters", code: "page-text-unreadable", content: "BT /F2 12 Tf (HI) Tj ET", object: "<< /Type /Font /Subtype /TrueType /BaseFont /A /FirstChar 72 /LastChar 73 /Widths [500 500] /FontDescriptor 6 0 R >>"},
		{name: "font size zero", code: "text-position-unresolved", content: "BT /F1 0 Tf 10 50 Td (HI) Tj ET"},
		{name: "unsupported colour space", code: "text-colour-unresolved", content: "/X cs 1 sc " + sampleText, resources: "/ColorSpace << /X [/Separation /A /DeviceGray 9 0 R] >>"},
		{name: "rotated page", code: "page-box-unresolved", content: sampleText, entries: "/Rotate 90"},
		{name: "page renderer refuses", code: "page-not-drawn", content: sampleText, entries: "/MediaBox [0 0 14400 14400]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			object := tc.object
			if object == "" {
				object = "null"
			}
			res := runContrast(t, twoPagePDF("0 g", tc.content, tc.resources, tc.entries, object, mapping))
			requireUndecidedPage2(t, res, tc.code)
		})
	}
}

func TestPageWithoutTextNeedsNoAnswer(t *testing.T) {
	drawing := twoPagePDF("0 g", "0 0 10 10 re f", "", "", "null", pdftest.Stream("", asciiToUnicode()))
	rotated := twoPagePDF("0 g", "", "", "/Rotate 90", "null", pdftest.Stream("", asciiToUnicode()))
	for name, data := range map[string][]byte{
		"only drawing":        drawing,
		"rotated, no content": bytes.Replace(rotated, []byte("/Contents 8 0 R"), []byte("/Nothing_ 8 0 R"), 1),
	} {
		res := runContrast(t, data)
		if res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 1}) || len(res.Findings) != 0 {
			t.Errorf("%s: got %s %+v %+v, want pass 1", name, res.Outcome, res.Counts, res.Findings)
		}
	}
}

// Low-contrast warning on page 1 stays OutcomeWarn while keeping page 2's
// undecided finding so partly_undecided is reported truthfully.
func TestWarningStaysBesideUndecidedPage(t *testing.T) {
	res := runContrast(t, twoPagePDF("0.9 g", "Q "+sampleText, "", "", "null", pdftest.Stream("", asciiToUnicode())))
	if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) {
		t.Fatalf("got %s %+v, want warn with 1 warned", res.Outcome, res.Counts)
	}
	if len(res.Findings) != 2 {
		t.Fatalf("got %d findings %+v, want 2 (warn + undecided)", len(res.Findings), res.Findings)
	}
	if res.Findings[0].Outcome != rule.OutcomeWarn || res.Findings[0].Code != "low-contrast" || res.Findings[0].Location.Page != 1 {
		t.Errorf("finding 0 = %+v", res.Findings[0])
	}
	if res.Findings[1].Outcome != rule.OutcomeUndecided || res.Findings[1].Code != "page-content-invalid" || res.Findings[1].Location.Page != 2 {
		t.Errorf("finding 1 = %+v", res.Findings[1])
	}
}

// Malformed page tree (/Count mismatch) must never produce a false pass or
// not_applicable, and must preserve proven warnings on readable pages.
func TestMalformedPageTreeIsNeverFalsePass(t *testing.T) {
	makeMismatch := func(pageContent string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			// Declares Count 2 while only 1 page kid exists.
			"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", pageContent),
			"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>",
			"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
			pdftest.Stream("", asciiToUnicode()),
		})
	}

	t.Run("passing page with wrong count is undecided", func(t *testing.T) {
		res := runContrast(t, makeMismatch("0 g "+sampleText))
		if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{Passed: 1}) {
			t.Fatalf("got %s %+v, want undecided with 1 pass", res.Outcome, res.Counts)
		}
		if len(res.Findings) != 1 || res.Findings[0].Code != "page-tree-incomplete" || res.Findings[0].Location.On != rule.OnDocument {
			t.Errorf("findings = %+v", res.Findings)
		}
	})

	t.Run("empty page with wrong count is undecided not not_applicable", func(t *testing.T) {
		res := runContrast(t, makeMismatch(""))
		if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{}) {
			t.Fatalf("got %s %+v, want undecided", res.Outcome, res.Counts)
		}
		if len(res.Findings) != 1 || res.Findings[0].Code != "page-tree-incomplete" {
			t.Errorf("findings = %+v", res.Findings)
		}
	})

	t.Run("low-contrast page with wrong count stays warn plus undecided", func(t *testing.T) {
		res := runContrast(t, makeMismatch("0.9 g "+sampleText))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) || len(res.Findings) != 2 {
			t.Fatalf("got %s %+v %+v, want warn + page-tree-incomplete", res.Outcome, res.Counts, res.Findings)
		}
		if res.Findings[0].Code != "low-contrast" || res.Findings[1].Code != "page-tree-incomplete" {
			t.Errorf("findings = %+v", res.Findings)
		}
	})
}

func TestPageDoesNotTakeTextOfEarlierPage(t *testing.T) {
	font := func(mapping string) string {
		return "<< /Type /Font /Subtype /TrueType /BaseFont /A /FirstChar 65 /LastChar 65 /Widths [500] /FontDescriptor 9 0 R /ToUnicode " + mapping + " >>"
	}
	maps := func(to string) string {
		return pdftest.Stream("", "begincmap 1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfchar <41> <"+to+"> endbfchar endcmap")
	}
	page := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 "
	res := runContrast(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		page + "5 0 R >> >> /Contents 7 0 R >>",
		page + "6 0 R >> >> /Contents 8 0 R >>",
		font("10 0 R"),
		font("11 0 R"),
		pdftest.Stream("", "BT /F1 12 Tf 1 0 0 1 0 0 cm 10 50 Td (A) Tj ET"),
		pdftest.Stream("", "0.9 g BT /F1 12 Tf 10 50 Td (A) Tj ET"),
		"<< /Type /FontDescriptor /FontName /A /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 >>",
		maps("0020"),
		maps("0041"),
	}))
	if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) || len(res.Findings) != 2 {
		t.Fatalf("got %s %+v %+v, want page 2 warn + page 1 undecided", res.Outcome, res.Counts, res.Findings)
	}
	if res.Findings[0].Location.Page != 2 || res.Findings[0].Outcome != rule.OutcomeWarn {
		t.Errorf("finding 0 = %+v", res.Findings[0])
	}
	if res.Findings[1].Location.Page != 1 || res.Findings[1].Outcome != rule.OutcomeUndecided {
		t.Errorf("finding 1 = %+v", res.Findings[1])
	}
}

func TestImageTooLargeForRenderer(t *testing.T) {
	image := func(width, height int, more string) string {
		return pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 1 /ImageMask true %s", width, height, more), "")
	}
	group := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /XObject << /X 9 0 R >> >>", "/X Do")
	for _, tc := range []struct {
		name, resources, entries string
		more                     []string
	}{
		{"on page", "/XObject << /X 9 0 R >>", "", nil},
		{"soft mask of image", "/XObject << /X 11 0 R >>", "", []string{image(1, 1, "/SMask 9 0 R")}},
		{"in form", "/XObject << /X 11 0 R >>", "", []string{group}},
		{"in pattern", "/Pattern << /X 11 0 R >>", "", []string{pdftest.Stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 9 9] /XStep 9 /YStep 9 /Resources << /XObject << /X 9 0 R >> >>", "/X Do")}},
		{"in extgstate smask", "/ExtGState << /X << /SMask << /S /Luminosity /G 11 0 R >> >> >>", "", []string{group}},
		{"in annotation", "", "/Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N 11 0 R >> >>]", []string{group}},
		{"in annotation state", "", "/Annots [<< /Type /Annot /Subtype /Widget /Rect [0 0 9 9] /AS /On /AP << /N << /On 11 0 R >> >> >>]", []string{group}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eval := func(object string) rule.Result {
				objects := append([]string{object, pdftest.Stream("", asciiToUnicode())}, tc.more...)
				return runContrast(t, twoPagePDF("0 g", "0 0 1 1 re f "+sampleText, tc.resources, tc.entries, objects...))
			}
			requireUndecidedPage2(t, eval(image(131_072, 1, "")), "image-too-large")
			if got := eval(image(131_071, 1, "")); got.Outcome != rule.OutcomePass || got.Counts.Passed != 2 {
				t.Errorf("131071px: %s %+v, want pass 2", got.Outcome, got.Counts)
			}
		})
	}
	t.Run("scale buffer overflow", func(t *testing.T) {
		res := runContrast(t, twoPagePDF("0 g", "0 0 1 1 re f "+sampleText, "/XObject << /X 9 0 R >>", "/MediaBox [0 0 6000 100]",
			image(10, 131_071, ""), pdftest.Stream("", asciiToUnicode())))
		requireUndecidedPage2(t, res, "image-too-large")
	})
}

func TestIndexedColourSpaceOverflowIsUndecided(t *testing.T) {
	rgb, ok := deviceColourSpace("DeviceRGB")
	if !ok {
		t.Fatal("DeviceRGB space missing")
	}
	indexed := &colourSpace{
		kind:       spaceIndexed,
		components: 1,
		base:       rgb,
		lookup:     []byte{0x00, 0x00, 0x00, 0xFF, 0xFF, 0xFF},
	}
	for _, bad := range []float64{
		3074457345618258688, // overflows signed int64 when multiplied by 3
		math.MaxFloat64,
		math.Inf(1),
		math.Inf(-1),
		math.NaN(),
		-1,
		2,
	} {
		if _, ok := indexed.convert([]float64{bad}); ok {
			t.Errorf("indexed.convert(%v) = ok, want false", bad)
		}
	}
	if got, ok := indexed.convert([]float64{0}); !ok || got != ([3]float64{0, 0, 0}) {
		t.Errorf("indexed.convert(0) = %v %v, want black true", got, ok)
	}
	if got, ok := indexed.convert([]float64{1}); !ok || got != ([3]float64{1, 1, 1}) {
		t.Errorf("indexed.convert(1) = %v %v, want white true", got, ok)
	}

	// Page 1 has low-contrast text; page 2 uses an overflowing Indexed colour
	// operand. Page 1's warning must be preserved and page 2 must be undecided
	// (text-colour-unresolved), never panicking or aborting the rule.
	res := runContrast(t, twoPagePDF(
		"0.9 g",
		"/CS1 cs 3074457345618258688 sc "+sampleText,
		"/ColorSpace << /CS1 [/Indexed /DeviceRGB 1 <000000FFFFFF>] >>",
		"",
		"null",
		pdftest.Stream("", asciiToUnicode()),
	))
	if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) {
		t.Fatalf("got %s %+v, want warn with 1 warned", res.Outcome, res.Counts)
	}
	if len(res.Findings) != 2 {
		t.Fatalf("got %d findings %+v, want 2", len(res.Findings), res.Findings)
	}
	if res.Findings[0].Outcome != rule.OutcomeWarn || res.Findings[0].Code != "low-contrast" || res.Findings[0].Location.Page != 1 {
		t.Errorf("finding 0 = %+v, want page 1 low-contrast warn", res.Findings[0])
	}
	if res.Findings[1].Outcome != rule.OutcomeUndecided || res.Findings[1].Code != "text-colour-unresolved" || res.Findings[1].Location.Page != 2 {
		t.Errorf("finding 1 = %+v, want page 2 text-colour-unresolved undecided", res.Findings[1])
	}
}

func TestType3FontIsUndecided(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", sampleText),
		"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 100 100] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /H 7 0 R /I 7 0 R >> /Encoding /WinAnsiEncoding /FirstChar 72 /LastChar 73 /Widths [500 500] /FontDescriptor 6 0 R /ToUnicode 8 0 R >>",
		"<< /Type /FontDescriptor /FontName /TestFont /Flags 4 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
		pdftest.Stream("", "500 0 0 0 500 500 d1"),
		pdftest.Stream("", asciiToUnicode()),
	})
	res := runContrast(t, data)
	if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{}) {
		t.Fatalf("Type3 font got %s %+v, want undecided with zero counts", res.Outcome, res.Counts)
	}
	if len(res.Findings) != 1 || res.Findings[0].Code != "font-not-supported" || res.Findings[0].Location.Page != 1 {
		t.Errorf("Type3 font findings = %+v, want page 1 font-not-supported", res.Findings)
	}
}

func TestColourSpaceSelectionClearsStaleComponents(t *testing.T) {
	makeDoc := func(content string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> /ColorSpace << /CS0 /DeviceRGB >> >> /Contents 4 0 R >>",
			pdftest.Stream("", content),
			"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>",
			"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
			pdftest.Stream("", asciiToUnicode()),
		})
	}
	stale := runContrast(t, makeDoc("0 g 0 0 100 100 re f 1 1 1 rg /CS0 cs "+sampleText))
	if stale.Outcome != rule.OutcomeUndecided || len(stale.Findings) != 1 || stale.Findings[0].Code != "text-colour-unresolved" {
		t.Fatalf("text after cs without sc gave %s %+v, want undecided text-colour-unresolved", stale.Outcome, stale.Findings)
	}
	set := runContrast(t, makeDoc("0 g 0 0 100 100 re f /CS0 cs 1 1 1 sc "+sampleText))
	if set.Outcome != rule.OutcomePass || set.Counts != (rule.Counts{Passed: 1}) {
		t.Fatalf("text after cs and sc gave %s %+v, want pass 1", set.Outcome, set.Counts)
	}
}

func TestProjectedRunKeepsMarkedStackAcrossForm(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 9 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm1 7 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "/Artifact BMC q /Fm1 Do Q EMC"),
		"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding /ToUnicode 8 0 R >>",
		"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >>", sampleText),
		pdftest.Stream("", asciiToUnicode()),
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm1 7 0 R >> >> /Contents 10 0 R >>",
		pdftest.Stream("", "q /Fm1 Do Q"),
	})
	ctx := t.Context()
	doc, err := pdf.Read(ctx, data)
	if err != nil {
		t.Fatalf("read form PDF: %v", err)
	}
	content, err := doc.ContentSyntaxWithoutTrace(ctx, nil)
	if err != nil {
		t.Fatalf("content syntax: %v", err)
	}
	reader := newPageReader(ctx, doc)
	reader.fontSources = fontSourcesFrom(content.Fonts)
	decoded := indexDecodedShows(content)
	budget := &renderPageBudget{remaining: 100}
	for index, wantArtifact := range []bool{true, false} {
		proj, gap := reader.projectPage(ctx, nil, doc.Pages[index], decoded, budget)
		if gap != "" {
			t.Fatalf("page %d projectPage gap = %q", index, gap)
		}
		if len(proj.runs) != 1 {
			t.Fatalf("page %d runs = %d, want 1", index, len(proj.runs))
		}
		run := proj.runs[0]
		if run.formDepth != 1 {
			t.Errorf("page %d formDepth = %d, want 1", index, run.formDepth)
		}
		if run.artifact != wantArtifact {
			t.Errorf("page %d artifact = %v, want %v", index, run.artifact, wantArtifact)
		}
	}
}

func TestTextMatrixAdvancesAcrossIgnoredRuns(t *testing.T) {
	makeDoc := func(content string) []byte {
		return makeTestPDF(testPDFOptions{
			Content:  content,
			MediaBox: "[0 0 400 800]",
		})
	}
	checkX := func(t *testing.T, got []rule.Finding, wantX ...float64) {
		t.Helper()
		if len(got) != len(wantX) {
			t.Fatalf("got %d findings %+v, want %d", len(got), got, len(wantX))
		}
		for i, want := range wantX {
			if got[i].Location.BBox == nil {
				t.Fatalf("finding %d has nil BBox", i)
			}
			if diff := math.Abs(got[i].Location.BBox[0] - want); diff > 0.05 {
				t.Errorf("finding %d BBox[0] = %.2f, want %.2f (bbox=%v)", i, got[i].Location.BBox[0], want, *got[i].Location.BBox)
			}
		}
	}

	t.Run("whitespace Tj runs advance BBox positions", func(t *testing.T) {
		res := runContrast(t, makeDoc("0.8 g BT /F1 12 Tf 20 700 Td (Word) Tj ( ) Tj (Word) Tj ( ) Tj (Word) Tj ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 3}) {
			t.Fatalf("got %s %+v, want warn 3", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 20, 50, 80)
	})

	t.Run("whitespace Tj prevents false warning after black box", func(t *testing.T) {
		content := "0 g 0 690 150 30 re f BT /F1 12 Tf 20 700 Td 1 g (Word) Tj " +
			strings.Repeat("( ) Tj ", 20) + "0 g (Dark) Tj ET"
		res := runContrast(t, makeDoc(content))
		if res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 2}) || len(res.Findings) != 0 {
			t.Fatalf("got %s %+v %+v, want pass 2 with no false warning", res.Outcome, res.Counts, res.Findings)
		}
	})

	t.Run("whitespace Tj catches low contrast inside shifted black box", func(t *testing.T) {
		content := "0 g 160 690 150 30 re f BT /F1 12 Tf 20 700 Td 0 g (Word) Tj " +
			strings.Repeat("( ) Tj ", 22) + "(Dark) Tj ET"
		res := runContrast(t, makeDoc(content))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Passed: 1, Warned: 1}) {
			t.Fatalf("got %s %+v %+v, want pass 1 warn 1", res.Outcome, res.Counts, res.Findings)
		}
		checkX(t, res.Findings, 176)
	})

	t.Run("TJ array whitespace and adjustment advance next run", func(t *testing.T) {
		res := runContrast(t, makeDoc("0.8 g BT /F1 12 Tf 20 700 Td [(Word) 0 ( ) -1000 (Word)] TJ ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 2}) {
			t.Fatalf("got %s %+v, want warn 2", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 20, 62)
	})

	t.Run("artifact run advances following visible text", func(t *testing.T) {
		res := runContrast(t, makeDoc("0.8 g BT /F1 12 Tf 20 700 Td /Artifact BMC (Skip) Tj EMC (Word) Tj ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) {
			t.Fatalf("got %s %+v, want warn 1", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 44)
	})

	t.Run("invisible Tr 3 run advances following visible text", func(t *testing.T) {
		res := runContrast(t, makeDoc("0.8 g BT /F1 12 Tf 20 700 Td 3 Tr (Hide) Tj 0 Tr (Word) Tj ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) {
			t.Fatalf("got %s %+v, want warn 1", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 44)
	})

	t.Run("TJ trailing pending adjustment advances next run", func(t *testing.T) {
		res := runContrast(t, makeDoc("0.8 g BT /F1 12 Tf 20 700 Td [(Word) -1000 -1000] TJ (Word) Tj ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 2}) {
			t.Fatalf("got %s %+v, want warn 2", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 20, 68)
	})

	t.Run("TJ empty strings preserve following adjustments", func(t *testing.T) {
		res := runContrast(t, makeDoc("0.8 g BT /F1 12 Tf 20 700 Td [() -1000 () -1000 (Word) () -1000] TJ (Word) Tj ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 2}) {
			t.Fatalf("got %s %+v, want warn 2", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 44, 80)
	})

	t.Run("TJ consecutive leading numbers accumulate", func(t *testing.T) {
		res := runContrast(t, makeDoc("0.8 g BT /F1 12 Tf 20 700 Td [-1000 -1000 (Word)] TJ ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) {
			t.Fatalf("got %s %+v, want warn 1", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 44)
	})

	t.Run("whitespace run applies Tz Tw and Tc", func(t *testing.T) {
		res := runContrast(t, makeDoc("0.8 g BT /F1 12 Tf 20 700 Td 50 Tz 10 Tw 2 Tc ( ) Tj (Word) Tj ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) {
			t.Fatalf("got %s %+v, want warn 1", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 29)
	})

	makeMissingWidthDoc := func(content string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 800] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", content),
			"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 33 /LastChar 126 /Widths [" + strings.Repeat("500 ", 94) + "] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>",
			"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 250 >>",
			pdftest.Stream("", asciiToUnicode()),
		})
	}

	t.Run("MissingWidth scales by 1000 for whitespace run", func(t *testing.T) {
		res := runContrast(t, makeMissingWidthDoc("0.8 g BT /F1 12 Tf 20 700 Td (Word) Tj ( ) Tj (Word) Tj ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 2}) {
			t.Fatalf("got %s %+v, want warn 2", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 20, 47)
	})

	t.Run("MissingWidth scales by 1000 for artifact run", func(t *testing.T) {
		res := runContrast(t, makeMissingWidthDoc("0.8 g BT /F1 12 Tf 20 700 Td /Artifact BMC (a b) Tj EMC (Word) Tj ET"))
		if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) {
			t.Fatalf("got %s %+v, want warn 1", res.Outcome, res.Counts)
		}
		checkX(t, res.Findings, 35)
	})
}

func TestVisiblePageBoxes(t *testing.T) {
	const content = "0 g 60 0 40 100 re f BT /F1 12 Tf 10 50 Td (HI) Tj ET"
	for _, tc := range []struct {
		name, page, parent, content string
		want                        rule.Counts
		outcome                     rule.Outcome
	}{
		{name: "usual", page: "/MediaBox [0 0 100 100]", want: rule.Counts{Passed: 1}, outcome: rule.OutcomePass},
		{name: "media box upper right", page: "/MediaBox [100 100 0 0]", want: rule.Counts{Passed: 1}, outcome: rule.OutcomePass},
		{name: "media box lower right", page: "/MediaBox [100 0 0 100]", want: rule.Counts{Passed: 1}, outcome: rule.OutcomePass},
		{name: "low contrast in reversed box", page: "/MediaBox [100 100 0 0]", content: "0.9 g " + sampleText, want: rule.Counts{Warned: 1}, outcome: rule.OutcomeWarn},
		{name: "reversed crop box", page: "/MediaBox [0 0 100 100] /CropBox [95 95 5 5]", want: rule.Counts{Passed: 1}, outcome: rule.OutcomePass},
		{name: "crop box larger than media", page: "/MediaBox [0 0 100 100] /CropBox [-50 -50 150 150]", want: rule.Counts{Passed: 1}, outcome: rule.OutcomePass},
		{name: "inherited crop box", page: "/MediaBox [0 0 100 100]", parent: "/CropBox [150 150 -50 -50]", want: rule.Counts{Passed: 1}, outcome: rule.OutcomePass},
		{name: "text outside crop box", page: "/MediaBox [0 0 100 100] /CropBox [50 0 200 100]", outcome: rule.OutcomeNotApplicable},
		{name: "empty media box", page: "/MediaBox [0 0 0 0]", outcome: rule.OutcomeUndecided},
		{name: "empty crop box", page: "/MediaBox [0 0 100 100] /CropBox [50 0 50 100]", outcome: rule.OutcomeUndecided},
		{name: "disjoint crop box", page: "/MediaBox [0 0 100 100] /CropBox [200 0 300 100]", outcome: rule.OutcomeUndecided},
		{name: "crop without media", page: "/CropBox [0 0 100 100]", outcome: rule.OutcomeUndecided},
		{name: "rotated 90", page: "/MediaBox [100 100 0 0] /Rotate 90", outcome: rule.OutcomeUndecided},
		{name: "rotated 360", page: "/MediaBox [100 100 0 0] /Rotate 360", want: rule.Counts{Passed: 1}, outcome: rule.OutcomePass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.content
			if c == "" {
				c = content
			}
			data := pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 " + tc.parent + " >>",
				"<< /Type /Page /Parent 2 0 R " + tc.page + " /Resources << /Font << /F1 4 0 R >> >> /Contents 6 0 R >>",
				"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 5 0 R /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>",
				"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
				pdftest.Stream("", c),
				pdftest.Stream("", asciiToUnicode()),
			})
			res := runContrast(t, data)
			if res.Outcome != tc.outcome || res.Counts != tc.want {
				t.Errorf("got %s %+v %+v, want %s %+v", res.Outcome, res.Counts, res.Findings, tc.outcome, tc.want)
			}
		})
	}
}

func TestSplitSiteContrastBorderline(t *testing.T) {
	build := func(content string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", content),
			"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding >>",
			"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
		})
	}
	res := runContrast(t, build("q 0.1 g 10 40 2.5 20 re f Q BT /F1 10 Tf 10 50 Td (AAAA) Tj ET"))
	if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != "contrast-borderline" {
		t.Fatalf("split-site got %s %+v, want undecided contrast-borderline", res.Outcome, res.Findings)
	}
	res = runContrast(t, build("BT /F1 10 Tf 10 50 Td (AAAA) Tj ET"))
	if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 {
		t.Fatalf("unanimous got %s %+v, want pass 1", res.Outcome, res.Counts)
	}
}

func TestFormsNestedToLimit(t *testing.T) {
	for _, depth := range []int{formDepthLimit, formDepthLimit + 1} {
		objects := []string{"null", pdftest.Stream("", asciiToUnicode())}
		for i := range depth {
			next := "/Resources << /XObject << /X " + fmt.Sprint(12+i) + " 0 R >> >>"
			content := "/X Do"
			if i == depth-1 {
				next, content = "/Resources << >>", "0 0 1 1 re f"
			}
			objects = append(objects, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+next, content))
		}
		res := runContrast(t, twoPagePDF("0 g", "/X Do "+sampleText, "/XObject << /X 11 0 R >>", "", objects...))
		if depth > formDepthLimit {
			requireUndecidedPage2(t, res, "page-content-limit")
		} else if res.Outcome != rule.OutcomePass || res.Counts.Passed != 2 {
			t.Errorf("%d forms: %s %+v, want pass 2", depth, res.Outcome, res.Findings)
		}
	}
}

func TestStoppedContentReadIsUndecided(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /MediaBox [0 0 200 200] /Resources << /Font << /F 7 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>",
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R >>",
		pdftest.Stream("", strings.Repeat("Q ", 1_000_000)),
		pdftest.Stream("", "BT /F 12 Tf 10 100 Td (Az) Tj ET"),
		"<< /Type /Font /Subtype /TrueType /BaseFont /A /FirstChar 65 /LastChar 65 /Widths [500] /Encoding /WinAnsiEncoding >>",
	})
	res := runContrast(t, data)
	if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != "content-work-limit" {
		t.Fatalf("got %s %+v, want undecided content-work-limit", res.Outcome, res.Findings)
	}
}

func TestLongDocumentKeepsPerPageLookups(t *testing.T) {
	const pages = 600
	fonts, content, kids := "", "BT 3 Tr", ""
	for i := range 20 {
		fonts += fmt.Sprintf("/F%d 3 0 R ", i)
		content += fmt.Sprintf(" /F%d 12 Tf (HI) Tj", i)
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>", "",
		"<< /Type /Font /Subtype /TrueType /BaseFont /A /FirstChar 72 /LastChar 73 /Widths [500 500] /FontDescriptor 4 0 R /Encoding /WinAnsiEncoding >>",
		"<< /Type /FontDescriptor /FontName /A /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 >>",
		pdftest.Stream("", content+" ET"),
	}
	for range pages {
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>")
		kids += fmt.Sprintf("%d 0 R ", len(objects))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 100 100] /Resources << /Font << %s >> >> >>", kids, pages, fonts)
	res := runContrast(t, pdftest.Serialize(objects))
	if res.Outcome != rule.OutcomeNotApplicable {
		t.Errorf("got %s %+v, want not_applicable", res.Outcome, res.Findings)
	}
}

func TestEveryGapHasACause(t *testing.T) {
	gap := regexp.MustCompile(`(?:return .*,\s*|return\s+|gap\s*[:=]\s*)"([a-z]+(?:[-_][a-z]+)*)"`)
	const others = ` document-unavailable content-syntax-unavailable content-work-limit page-tree-incomplete
		low-contrast resource-category resource-entry-null indexed-lookup unparsed-tounicode-entry
		simple-font-glyph-table simple-font-source real `
	found := 0
	for _, name := range []string{"contrast.go", "walk.go", "fonts.go", "images.go"} {
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range gap.FindAllStringSubmatch(string(source), -1) {
			found++
			if _, ok := causeOfGap[m[1]]; !ok && !slices.Contains(strings.Fields(others), m[1]) {
				t.Errorf("%s: no undecided cause for %q", name, m[1])
			}
		}
	}
	rows := 0
	for _, cause := range undecidedCauses {
		rows += len(strings.Fields(cause.gaps))
	}
	if found < 80 || rows != len(causeOfGap) {
		t.Errorf("%d gaps in source, %d in table, %d distinct", found, rows, len(causeOfGap))
	}
}
