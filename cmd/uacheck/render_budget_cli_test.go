package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// manyPageTextPDF builds a count-page PDF whose every page carries one text
// show, so every page needs its own contrast page bitmap. The page is a square
// of side points and paints shades shadings below the text.
func manyPageTextPDF(count, side, shades int) []byte {
	kids := make([]string, count)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", 7+i)
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), count),
		"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 4 0 R /Encoding /WinAnsiEncoding /ToUnicode 5 0 R >>",
		"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
		pdftest.Stream("", "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n1 begincodespacerange\n<00> <FF>\nendcodespacerange\n1 beginbfrange\n<20> <7E> <0020>\nendbfrange\nendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n"),
		pdftest.Stream("", strings.Repeat("/S sh ", shades)+"0 g BT /F1 12 Tf 10 50 Td (HI) Tj ET"),
	}
	for i := 0; i < count; i++ {
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox "+fmt.Sprintf("[0 0 %d %d]", side, side)+" /Resources << /Font << /F1 3 0 R >> /Shading << /S << /ShadingType 2 /ColorSpace /DeviceGray /Coords [0 0 100 0] /Function << /FunctionType 2 /Domain [0 1] /C0 [0.9] /C1 [1] /N 1 >> >> >> >> /Contents 6 0 R >>")
	}
	return pdftest.Serialize(objects)
}

func outcomeOf(t *testing.T, f report.File, id string) report.RuleResult {
	t.Helper()
	i := slices.IndexFunc(f.Rules, func(r report.RuleResult) bool { return r.RuleID == id })
	if i < 0 {
		t.Fatalf("no result for %s", id)
	}
	return f.Rules[i]
}

// The contrast check renders at most 100 pages of a document. A longer one still
// gets its whole report within the default time limit, and the contrast is
// undecided instead of a verdict over the pages that were rendered. These pages are
// quick to draw, so more time does not change the report.
func TestLongDocumentWithinTimeLimit(t *testing.T) {
	needsSafeInput(t)
	path := writePDF(t, t.TempDir(), "many-pages.pdf", manyPageTextPDF(400, 100, 0))
	code, out, log := check("-format", "json", "-rules", path)
	if code != ExitFindings || log != "" {
		t.Fatalf("exit %d, stderr %q", code, log)
	}
	if r := outcomeOf(t, decodeReport(t, out), "text-contrast"); r.Outcome != rule.OutcomeUndecided {
		t.Errorf("text-contrast is %s", r.Outcome)
	}
	for _, timeout := range []string{"60s", "600s"} {
		if again, same, log := check("-format", "json", "-rules", "-timeout", timeout, path); again != code || same != out || log != "" {
			t.Errorf("-timeout %s: exit %d, stderr %q, or another report than by default", timeout, again, log)
		}
	}
}

// Pages that are slow to draw must not cost a file its report: drawing stops in
// time, and the report says for how many pages.
func TestSlowPagesKeepTheReport(t *testing.T) {
	needsSafeInput(t)
	quick := writePDF(t, t.TempDir(), "quick-pages.pdf", manyPageTextPDF(100, 1000, 0))
	wantCode, want, _ := check("-format", "json", "-rules", quick)
	path := writePDF(t, t.TempDir(), "slow-pages.pdf", manyPageTextPDF(100, 1000, 20))
	code, out, log := check("-format", "json", "-rules", "-timeout", "8s", path)
	if code != wantCode || code != ExitFindings || log != "" {
		t.Fatalf("exit %d, stderr %q", code, log)
	}
	f := decodeReport(t, out)
	for _, r := range decodeReport(t, want).Rules {
		if got := outcomeOf(t, f, r.RuleID); r.RuleID != "text-contrast" && got.Outcome != r.Outcome {
			t.Errorf("%s: %s, want %s as with quick pages", r.RuleID, got.Outcome, r.Outcome)
		}
	}
	contrast := slices.DeleteFunc(f.Findings, func(f rule.Finding) bool { return f.RuleID != "text-contrast" })
	if len(contrast) != 1 || contrast[0].Outcome != rule.OutcomeUndecided || contrast[0].Code != "page-drawing-stopped" || !strings.Contains(contrast[0].Message, "-timeout") {
		t.Fatalf("contrast findings %+v", contrast)
	}
	// How many pages are drawn depends on the computer. Each has one item.
	page := contrast[0].Location.Page
	later := fmt.Sprintf("later pages: %d.", 100-page)
	if passed := outcomeOf(t, f, "text-contrast").Counts.Passed; passed != page-1 || !strings.HasSuffix(contrast[0].Message, later) {
		t.Errorf("%d items passed, %q, want %d and %q", passed, contrast[0].Message, page-1, later)
	}
}
