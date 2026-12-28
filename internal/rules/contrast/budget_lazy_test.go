package contrast

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/raster"
	"ua1.dev/uacheck/internal/rule"
)

func manyTextPagesPDF(blankCount, textCount int, box string) []byte {
	total := blankCount + textCount
	kids := make([]string, 0, total)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 4 0 R /Encoding /WinAnsiEncoding /ToUnicode 5 0 R >>",
		"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
		pdftest.Stream("", asciiToUnicode()),
		pdftest.Stream("", "0 g 0 0 1 1 re f BT /F1 12 Tf 10 50 Td (HI) Tj ET"),
		pdftest.Stream("", ""),
	}
	for range blankCount {
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox "+box+" /Contents 7 0 R >>")
		kids = append(kids, fmt.Sprintf("%d 0 R", len(objects)))
	}
	for range textCount {
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox "+box+" /Resources << /Font << /F1 3 0 R >> >> /Contents 6 0 R >>")
		kids = append(kids, fmt.Sprintf("%d 0 R", len(objects)))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), total)
	return pdftest.Serialize(objects)
}

// textDocument is a whole document with a page for each content. F is a simple font with
// these entries, W a composite one that has a CMap for the same characters, J one with a
// character collection only, and X a coloured panel. All have an embedded program. Object 9
// is the CMap for F.
func textDocument(simple string, contents ...string) []byte {
	pages := make([]pdftest.Page, len(contents))
	for i, content := range contents {
		pages[i].Content = content
	}
	return textPages(simple, pages...)
}

// textPages is textDocument for pages that have more than one content stream.
func textPages(simple string, pages ...pdftest.Page) []byte {
	for i := range pages {
		pages[i].Resources = "/Font << /F 8 0 R /W 10 0 R /J 12 0 R >> /XObject << /X 13 0 R >>"
	}
	wide := strings.NewReplacer("<00> <FF>", "<0000> <FFFF>", "<20> <7E>", "<0020> <007E>").Replace(pdftest.ASCIIToUnicode)
	return pdftest.Document(pages, nil,
		pdftest.EmbeddedFont(32, 14, simple), pdftest.Stream("", pdftest.ASCIIToUnicode),
		pdftest.EmbeddedCIDFont("Identity", 0, 14, "/Encoding /Identity-H /ToUnicode 11 0 R"), pdftest.Stream("", wide),
		pdftest.EmbeddedCIDFont("Japan1", 4, 14, "/Encoding /Identity-H"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 60 40] /Resources << >>", "0 1 1 0 k 0 0 60 40 re f\n"),
		pdftest.FontProgram())
}

// textLines paints a number of lines with two strings and a space each.
func textLines(count int) string {
	var content strings.Builder
	for i := range count {
		fmt.Fprintf(&content, "BT /F 9 Tf 20 %d Td [(Departure) -5 ( ) 3 (noon)] TJ ET\n", 380-10*i)
	}
	return content.String()
}

// The renderer is started for the first page whose background has to be drawn, and once. A
// page without text, one whose text cannot be read and one with nothing but plain
// background below its text need none.
func TestLazyRendererLifecycle(t *testing.T) {
	if err := raster.Close(); err != nil {
		t.Fatalf("close raster pool: %v", err)
	}
	base := raster.PoolStarts()
	const (
		mapped = "/Encoding /WinAnsiEncoding /ToUnicode 9 0 R"
		clip   = "q 0 0 300 400 re W* n\n"
		panel  = "q 1 0 0 1 20 200 cm /X Do Q\n"
		drawn  = "0 0 0 rg BT /F 9 Tf 20 100 Td (Pier) Tj ET\n"
	)
	onPanel := textDocument(mapped, panel+drawn+"0 1 1 0 k BT /F 9 Tf 25 220 Td (West) Tj ET\n")
	clipped := textDocument(mapped, clip+textLines(30)+"Q\n", clip+"0 0 0.5 rg "+textLines(5)+"Q\n"+panel)
	// The text object starts in the first stream and ends in the second one. The streams divide
	// between an array of strings and its operator, so neither can be read alone.
	split := textPages(mapped, pdftest.Page{
		Content:     "BT /F 9 Tf 20 380 Td (Pier) Tj 0 -10 Td [(Departure) -5 (noon)]\n",
		MoreContent: []string{"TJ 0 -10 Td (Arrival) Tj 0 -10 Td [(three) -5 (thirty)] TJ ET\n"},
	})
	for _, tc := range []struct {
		name    string
		data    []byte
		outcome rule.Outcome
		counts  rule.Counts
		starts  int64
	}{
		{"no text", textDocument(mapped, panel+"/Artifact BMC 3 w 20 20 m 200 200 l S EMC\n", panel), rule.OutcomeNotApplicable, rule.Counts{}, 0},
		{"unknown characters", textDocument(mapped, "BT /J 12 Tf 20 300 Td [<0361> -20 <0362>] TJ ET\n"), rule.OutcomeUndecided, rule.Counts{}, 0},
		{"unknown characters and a panel", textDocument(mapped, panel+"BT /J 12 Tf 20 300 Td <0361> Tj ET\n"), rule.OutcomeUndecided, rule.Counts{}, 0},
		{"nothing but text", textDocument(mapped, textLines(35)), rule.OutcomePass, rule.Counts{Passed: 70}, 0},
		{"nothing but a text object in two streams", split, rule.OutcomePass, rule.Counts{Passed: 6}, 0},
		{"text beside a panel", textDocument(mapped, panel+drawn), rule.OutcomePass, rule.Counts{Passed: 1}, 0},
		{"clipped text on two pages", clipped, rule.OutcomePass, rule.Counts{Passed: 70}, 0},
		{"text on a panel", onPanel, rule.OutcomeWarn, rule.Counts{Passed: 1, Warned: 1}, 1},
		{"text on the panel again", onPanel, rule.OutcomeWarn, rule.Counts{Passed: 1, Warned: 1}, 1},
	} {
		res := runContrast(t, tc.data)
		if res.Outcome != tc.outcome || res.Counts != tc.counts {
			t.Errorf("%s: got %s %+v %+v, want %s %+v", tc.name, res.Outcome, res.Counts, res.Findings, tc.outcome, tc.counts)
		}
		if got := raster.PoolStarts() - base; got != tc.starts {
			t.Errorf("%s: renderer starts = %d, want %d", tc.name, got, tc.starts)
		}
	}
}

// A simple font without a ToUnicode CMap paints only the spaces between the texts of a
// composite font. Its encoding gives the characters, and the texts are judged as usual.
func TestSimpleFontAlternativeSource(t *testing.T) {
	var content strings.Builder
	for i := range 10 {
		y := 380 - 20*i
		fmt.Fprintf(&content, "q 20 %d 100 14 re W* n BT /W 12 Tf 22 %d Td [<00500069> -5 <00650072>] TJ ET Q\n", y-3, y)
		fmt.Fprintf(&content, "q 20 %d 100 14 re W* n BT /F 12 Tf 60 %d Td [( )] TJ ET Q\n", y-3, y)
	}
	for _, tt := range []struct {
		name, simple, content string
		outcome               rule.Outcome
		counts                rule.Counts
	}{
		{"spaces", "/Encoding /WinAnsiEncoding", content.String(), rule.OutcomePass, rule.Counts{Passed: 20}},
		{"a word too", "/Encoding /WinAnsiEncoding", content.String() + "BT /F 12 Tf 20 100 Td (Pier) Tj ET\n", rule.OutcomePass, rule.Counts{Passed: 21}},
		{"a word in light gray", "/Encoding /WinAnsiEncoding", content.String() + "0.9 g BT /F 12 Tf 20 100 Td (Pier) Tj ET\n", rule.OutcomeWarn, rule.Counts{Passed: 20, Warned: 1}},
		{"no encoding", "", content.String(), rule.OutcomeUndecided, rule.Counts{}},
	} {
		res := runContrast(t, textDocument(tt.simple, tt.content))
		if res.Outcome != tt.outcome || res.Counts != tt.counts || len(res.Findings) == 0 != (tt.outcome == rule.OutcomePass) {
			t.Errorf("%s: got %s %+v %+v, want %s %+v", tt.name, res.Outcome, res.Counts, res.Findings, tt.outcome, tt.counts)
		}
	}
}

func TestDocumentRenderPageBudget(t *testing.T) {
	const smallBox = "[0 0 100 100]"

	t.Run("exact budget passes", func(t *testing.T) {
		saved := documentRenderPageBudget
		t.Cleanup(func() { documentRenderPageBudget = saved })
		documentRenderPageBudget = 5
		res := runContrast(t, manyTextPagesPDF(0, 5, smallBox))
		if res.Outcome != rule.OutcomePass || res.Counts.Passed != 5 {
			t.Fatalf("got %s %+v, want pass 5", res.Outcome, res.Counts)
		}
	})

	t.Run("blank pages do not consume render budget", func(t *testing.T) {
		saved := documentRenderPageBudget
		t.Cleanup(func() { documentRenderPageBudget = saved })
		documentRenderPageBudget = 5
		res := runContrast(t, manyTextPagesPDF(20, 5, smallBox))
		if res.Outcome != rule.OutcomePass || res.Counts.Passed != 5 {
			t.Fatalf("got %s %+v, want pass 5", res.Outcome, res.Counts)
		}
	})

	t.Run("pages past budget collapse into one page-drawing-limit finding", func(t *testing.T) {
		saved := documentRenderPageBudget
		t.Cleanup(func() { documentRenderPageBudget = saved })
		documentRenderPageBudget = 2
		res := runContrast(t, manyTextPagesPDF(0, 5, smallBox))
		if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{Passed: 2}) {
			t.Fatalf("got %s %+v, want undecided with 2 passed", res.Outcome, res.Counts)
		}
		if len(res.Findings) != 1 {
			t.Fatalf("got %d findings %+v, want 1", len(res.Findings), res.Findings)
		}
		f := res.Findings[0]
		if f.Code != "page-drawing-limit" || f.Location.Page != 3 || f.Facts["later_pages"] != 2 {
			t.Errorf("finding = %+v, want page-drawing-limit on page 3 with later_pages=2", f)
		}
	})
}

func TestDrawingEndsAfterFailures(t *testing.T) {
	budget := &renderPageBudget{remaining: 100}
	if gap := budget.failed(fmt.Errorf("render page 0: %w", raster.ErrRenderDeadline)); gap != "render-deadline" {
		t.Errorf("deadline gap = %q", gap)
	}
	if gap := budget.takePage(); gap != gapRenderStopped {
		t.Errorf("after deadline = %q", gap)
	}

	budget = &renderPageBudget{remaining: 100}
	for range maxRenderFailures {
		if gap := budget.takePage(); gap != "" {
			t.Errorf("before limit = %q", gap)
		}
		if gap := budget.failed(context.Canceled); gap != "render-failed" {
			t.Errorf("failure = %q", gap)
		}
	}
	if gap := budget.takePage(); gap != gapRenderStopped {
		t.Errorf("after %d failures = %q", maxRenderFailures, gap)
	}
}

func TestDrawingEndsInTime(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()
	budget, limited, end := newPageBudget(ctx)
	defer end()
	if deadline, ok := limited.Deadline(); !ok || !deadline.Equal(budget.until) {
		t.Errorf("deadline = %v, want %v", deadline, budget.until)
	}
	if left := time.Until(budget.until); left < 29*time.Minute || left > 30*time.Minute {
		t.Errorf("remaining share = %s", left)
	}
	if gap := budget.takePage(); gap != "" {
		t.Errorf("first takePage = %q", gap)
	}
	budget.until = time.Now()
	if gap := budget.takePage(); gap != gapPageTime {
		t.Errorf("after time up = %q", gap)
	}
	if gap := budget.failed(raster.ErrRenderDeadline); gap != gapPageTime {
		t.Errorf("deadline after time up = %q", gap)
	}
	if budget, same, _ := newPageBudget(t.Context()); budget.timeUp() || same != t.Context() {
		t.Error("expected unlimited context without deadline")
	}
}

type overdueContext struct {
	context.Context
	deadlines, errs atomic.Int64
}

func (c *overdueContext) Deadline() (time.Time, bool) {
	if c.deadlines.Add(1) == 1 {
		return time.Now().Add(-time.Hour), true
	}
	return time.Time{}, false
}

func (c *overdueContext) Err() error {
	c.errs.Add(1)
	return c.Context.Err()
}

func TestReadingAndDrawingRespectOverdueBudgetAndCancellation(t *testing.T) {
	const count = 20
	data := manyTextPagesPDF(0, count, "[0 0 100 100]")
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}

	// Overdue page budget collapses all pages into a single page-drawing-stopped finding.
	overdue := &overdueContext{Context: t.Context()}
	res, err := TextContrast(overdue, doc)
	if err != nil {
		t.Fatalf("overdue TextContrast error: %v", err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{}) || len(res.Findings) != 1 {
		t.Fatalf("overdue got %s %+v %+v", res.Outcome, res.Counts, res.Findings)
	}
	f := res.Findings[0]
	if f.Code != "page-drawing-stopped" || f.Location.Page != 1 || f.Facts["later_pages"] != count-1 {
		t.Errorf("overdue finding = %+v, want page-drawing-stopped page=1 later_pages=%d", f, count-1)
	}

	// Cancelled caller context propagates context.Canceled cleanly.
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := TextContrast(cancelled, doc); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v, want context.Canceled", err)
	}
}

func TestZeroPageDocumentWithOverdueBudgetIsUndecided(t *testing.T) {
	zeroPage := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	})
	doc, err := facts.Open(t.Context(), zeroPage)
	if err != nil {
		t.Fatal(err)
	}

	normal, err := TextContrast(t.Context(), doc)
	if err != nil {
		t.Fatalf("normal TextContrast error: %v", err)
	}
	if normal.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("normal 0-page outcome = %s %+v, want not_applicable", normal.Outcome, normal.Findings)
	}

	overdue := &overdueContext{Context: t.Context()}
	res, err := TextContrast(overdue, doc)
	if err != nil {
		t.Fatalf("overdue TextContrast error: %v", err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{}) || len(res.Findings) != 1 {
		t.Fatalf("overdue 0-page got %s %+v %+v, want undecided with 1 finding", res.Outcome, res.Counts, res.Findings)
	}
	f := res.Findings[0]
	if f.Code != "page-drawing-stopped" || f.Location.On != rule.OnDocument {
		t.Errorf("overdue 0-page finding = %+v, want document-level page-drawing-stopped", f)
	}
}

// Fixing an earlier low-contrast text run on a page (by darkening it so it
// passes) keeps the later run's finding ID unchanged because N counts all
// checked runs on the page, not only warned ones. And raw text never leaks into
// Location.Text, Message, or Facts.
func TestLocatedFindingsIDStabilityAndPrivacy(t *testing.T) {
	const secret = "CONFIDENTIAL-SSN-123-45-6789"
	build := func(firstColour string) []byte {
		content := firstColour + " BT /F1 12 Tf 10 80 Td (" + secret + ") Tj ET\n" +
			"0.85 g BT /F1 12 Tf 10 40 Td (" + secret + ") Tj ET\n"
		return makeTestPDF(testPDFOptions{Content: content, MediaBox: "[0 0 400 120]"})
	}

	before := runContrast(t, build("0.85 g"))
	if before.Outcome != rule.OutcomeWarn || before.Counts != (rule.Counts{Warned: 2}) || len(before.Findings) != 2 {
		t.Fatalf("before: %s %+v %+v", before.Outcome, before.Counts, before.Findings)
	}
	if before.Findings[0].ID == before.Findings[1].ID {
		t.Fatalf("duplicate finding ID %s", before.Findings[0].ID)
	}
	for i, f := range before.Findings {
		if f.Location.On != rule.OnPage || f.Location.Page != 1 || f.Location.BBox == nil {
			t.Errorf("finding %d location = %+v", i, f.Location)
		}
		if f.Location.Text != "" || strings.Contains(f.Message, secret) {
			t.Errorf("finding %d leaked text: %+v", i, f)
		}
		for k, v := range f.Facts {
			if strings.Contains(fmt.Sprint(v), secret) {
				t.Errorf("finding %d fact %q leaked text: %v", i, k, v)
			}
		}
		if !f.IDMayMove {
			t.Errorf("finding %d expected IDMayMove=true", i)
		}
		if f.Facts["foreground"] != "#d9d9d9" || f.Facts["background"] != "#ffffff" || f.Facts["required_ratio"] != 4.5 || f.Facts["large_text"] != false {
			t.Errorf("finding %d unexpected facts: %+v", i, f.Facts)
		}
	}

	after := runContrast(t, build("0 g"))
	if after.Outcome != rule.OutcomeWarn || after.Counts != (rule.Counts{Passed: 1, Warned: 1}) || len(after.Findings) != 1 {
		t.Fatalf("after: %s %+v %+v", after.Outcome, after.Counts, after.Findings)
	}
	if after.Findings[0].ID != before.Findings[1].ID {
		t.Errorf("fixing first run changed second run's ID: got %s, want %s", after.Findings[0].ID, before.Findings[1].ID)
	}
}
