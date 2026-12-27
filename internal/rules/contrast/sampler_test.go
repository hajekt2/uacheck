package contrast

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func asciiToUnicode() string {
	return "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n1 begincodespacerange\n<00> <FF>\nendcodespacerange\n1 beginbfrange\n<20> <7E> <0020>\nendbfrange\nendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n"
}

type testPDFOptions struct {
	Content     string
	Font        string
	Descriptor  string
	ColourSpace string
	MediaBox    string
}

func makeTestPDF(opts testPDFOptions) []byte {
	if opts.MediaBox == "" {
		opts.MediaBox = "[0 0 100 100]"
	}
	colour := ""
	if opts.ColourSpace != "" {
		colour = " /ColorSpace << /CS0 " + opts.ColourSpace + " >>"
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox %s /Resources << /Font << /F1 5 0 R >>%s >> /Contents 4 0 R >>", opts.MediaBox, colour),
		pdftest.Stream("", opts.Content),
		"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>",
		"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /MissingWidth 500 >>",
		pdftest.Stream("", asciiToUnicode()),
	}
	if opts.Font != "" {
		objects[4] = opts.Font
	}
	if opts.Descriptor != "" {
		objects[5] = opts.Descriptor
	}
	return pdftest.Serialize(objects)
}

func runContrast(t *testing.T, data []byte) rule.Result {
	t.Helper()
	return runContrastCtx(t, t.Context(), data)
}

func runContrastCtx(t *testing.T, ctx context.Context, data []byte) rule.Result {
	t.Helper()
	doc, err := facts.Open(ctx, data)
	if err != nil {
		t.Fatalf("open PDF: %v", err)
	}
	res, err := TextContrast(ctx, doc)
	if err != nil {
		t.Fatalf("TextContrast: %v", err)
	}
	if err := res.Complete(ctx); err != nil {
		t.Fatalf("Complete/Validate failed: %v\nresult: %+v", err, res)
	}
	return res
}

type solidBitmap struct {
	width, height int
	rgb           [3]uint8
}

func (b solidBitmap) Width() int                         { return b.width }
func (b solidBitmap) Height() int                        { return b.height }
func (b solidBitmap) RGB(int, int) (uint8, uint8, uint8) { return b.rgb[0], b.rgb[1], b.rgb[2] }

func TestRequiredRatio(t *testing.T) {
	for _, tc := range []struct {
		size float64
		bold bool
		want float64
	}{
		{12, false, 4.5},
		{17.99, false, 4.5},
		{18, false, 3.0},
		{24, false, 3.0},
		{13.99, true, 4.5},
		{14, true, 3.0},
		{18, true, 3.0},
	} {
		if got := requiredRatio(tc.size, tc.bold); got != tc.want {
			t.Errorf("requiredRatio(%v, %v) = %v, want %v", tc.size, tc.bold, got, tc.want)
		}
	}
}

func TestSamplerArithmeticAndGrid(t *testing.T) {
	if got := contrastRatio([3]uint8{255, 255, 255}, [3]float64{0, 0, 0}); math.Abs(got-21.0) > 1e-9 {
		t.Errorf("black on white = %v, want 21", got)
	}
	if got := contrastRatio([3]uint8{128, 128, 128}, [3]float64{128.0 / 255, 128.0 / 255, 128.0 / 255}); math.Abs(got-1.0) > 1e-9 {
		t.Errorf("equal colours = %v, want 1", got)
	}
	grid := buildSampleGrid(deviceBox{X: 10, Y: 20, Width: 20, Height: 40}, pageOrigin{Left: 0, Bottom: 0}, 100)
	// Centre is (20, 40); baseX = 20, baseY = 100-40 = 60; qx=5, qy=10.
	// Row 0 (top in grid): y = 60 - (-1)*10 = 70; Row 1: y = 60; Row 2: y = 50.
	if grid[4].X != 20 || grid[4].Y != 60 || grid[4].Weight != 4 {
		t.Errorf("centre site = %+v, want (20, 60, weight 4)", grid[4])
	}
	if grid[0].X != 15 || grid[0].Y != 70 || grid[8].X != 25 || grid[8].Y != 50 {
		t.Errorf("corner sites = %+v .. %+v", grid[0], grid[8])
	}
	// Non-finite input must fail cleanly.
	if _, ok := sampleSites(solidBitmap{100, 100, [3]uint8{255, 255, 255}}, deviceBox{X: math.NaN(), Y: 0, Width: 10, Height: 10}, pageOrigin{}, newTextContrast([3]float64{}, 4.5)); ok {
		t.Error("expected non-finite box to fail sampleSites")
	}
	// Out-of-bounds box has zero retained sites and continues.
	sample, ok := sampleSites(solidBitmap{100, 100, [3]uint8{0, 0, 0}}, deviceBox{X: 500, Y: 500, Width: 10, Height: 10}, pageOrigin{}, newTextContrast([3]float64{}, 4.5))
	if !ok || !proportionContinues(sample.sites[:]) {
		t.Errorf("out-of-bounds sample: ok=%v, sample=%+v", ok, sample)
	}
}

func TestProportionContinuesAndMarginal(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name  string
		sites []*bool
		want  bool
	}{
		{"seven of sixteen", []*bool{&yes, &yes, &no, &no, &yes, &no, &no, &no, &no}, false},
		{"eight of sixteen", []*bool{&no, &yes, &no, &yes, &yes, &no, &no, &no, &no}, true},
		{"corners without centre", []*bool{&yes, &no, &yes, &no, nil, &no, &yes, &no, &yes}, false},
		{"four of eight retained", []*bool{&yes, &no, &yes, nil, nil, nil, &yes, &no, &yes}, true},
		{"centre outweighs three corners", []*bool{&no, nil, &no, nil, &yes, nil, &no, nil, nil}, true},
	} {
		if got := proportionContinues(tc.sites); got != tc.want {
			t.Errorf("%s: proportionContinues = %t, want %t", tc.name, got, tc.want)
		}
	}

	letter, space := "a", " "
	var mixedSample, passSample, failSample glyphSample
	for i := range siteWeights {
		v := i == 0
		mixedSample.sites[i] = &v
		passSample.sites[i] = &yes
		failSample.sites[i] = &no
	}
	for _, tc := range []struct {
		name    string
		glyphs  []pdfGlyph
		samples []glyphSample
		want    bool
	}{
		{"split sites", []pdfGlyph{{text: &letter}}, []glyphSample{mixedSample}, true},
		{"all pass", []pdfGlyph{{text: &letter}}, []glyphSample{passSample}, false},
		{"all fail", []pdfGlyph{{text: &letter}}, []glyphSample{failSample}, false},
		{"whitespace skipped", []pdfGlyph{{text: &space}}, []glyphSample{mixedSample}, false},
	} {
		if got := proportionMarginal(tc.glyphs, tc.samples); got != tc.want {
			t.Errorf("%s: proportionMarginal = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRatioRoundingAndFormatting(t *testing.T) {
	if got := roundRatioDown(4.499, 4.5); got >= 4.5 {
		t.Errorf("roundRatioDown(4.499, 4.5) = %v, want < 4.5", got)
	}
	if got := formatRatio(3.10); got != "3.1" {
		t.Errorf("formatRatio(3.10) = %q, want 3.1", got)
	}
	if got := formatRatio(4.49); got != "4.49" {
		t.Errorf("formatRatio(4.49) = %q, want 4.49", got)
	}
	if got := formatRatio(1.0); got != "1.0" {
		t.Errorf("formatRatio(1.0) = %q, want 1.0", got)
	}
	// Non-finite and overflow edge cases never produce NaN/Inf in JSON facts or bboxes.
	if got := round2(1e307); !isFinite(got) {
		t.Errorf("round2(1e307) = %v, want finite", got)
	}
	if got := roundRatioDown(math.NaN(), 4.5); !isFinite(got) {
		t.Errorf("roundRatioDown(NaN) = %v, want finite", got)
	}
	if got := formatRatio(math.Inf(1)); got != "1.0" {
		t.Errorf("formatRatio(+Inf) = %q, want 1.0", got)
	}
	f := lowContrastFinding(1, 1, pdfRun{effective: math.NaN(), textBox: &rect{left: 0, top: 0, right: 1e307, bottom: 10}}, runEvaluation{
		lowContrast: true,
		required:    4.5,
		worstRatio:  math.NaN(),
		hasWorst:    true,
	})
	res := rule.Result{RuleID: RuleID, Outcome: rule.OutcomeWarn, Counts: rule.Counts{Warned: 1}, Findings: []rule.Finding{f}}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("Complete failed on non-finite ratio/size finding: %v", err)
	}
	if _, hasRatio := res.Findings[0].Facts["contrast_ratio"]; hasRatio {
		t.Errorf("non-finite worstRatio should not populate contrast_ratio fact: %+v", res.Findings[0].Facts)
	}
}

func TestNilDocumentAndCancelledEntry(t *testing.T) {
	for name, doc := range map[string]*facts.Document{
		"nil document": nil,
		"nil PDF":      {Data: []byte("%PDF-1.7")},
		"empty data":   {PDF: &pdf.Document{}},
	} {
		res, err := TextContrast(t.Context(), doc)
		if err != nil {
			t.Fatalf("%s: err = %v", name, err)
		}
		if err := res.Complete(t.Context()); err != nil {
			t.Fatalf("%s: Complete = %v", name, err)
		}
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != "document-unavailable" {
			t.Errorf("%s: got %s %+v, want undecided document-unavailable", name, res.Outcome, res.Findings)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := TextContrast(ctx, nil); err != context.Canceled {
		t.Errorf("cancelled entry: err = %v, want context.Canceled", err)
	}
}

func TestColourConverters(t *testing.T) {
	narrow := func(values [3]float64) [3]float64 {
		return [3]float64{narrowSingle(values[0]), narrowSingle(values[1]), narrowSingle(values[2])}
	}
	gray, _ := deviceColourSpace("DeviceGray")
	rgb, _ := deviceColourSpace("DeviceRGB")
	cmyk, _ := deviceColourSpace("DeviceCMYK")
	pattern, _ := deviceColourSpace("Pattern")
	for _, tc := range []struct {
		name  string
		space *colourSpace
		input []float64
		want  [3]float64
		ok    bool
	}{
		{"gray clamps", gray, []float64{2.0}, [3]float64{1, 1, 1}, true},
		{"rgb copies", rgb, []float64{0.25, 0.5, 0.75}, [3]float64{0.25, 0.5, 0.75}, true},
		{"cmyk white", cmyk, []float64{0, 0, 0, 0}, narrow([3]float64{1, 1, 1}), true},
		{"cmyk black", cmyk, []float64{0, 0, 0, 1}, narrow([3]float64{0, 0, 0}), true},
		{"pattern black", pattern, nil, [3]float64{0, 0, 0}, true},
		{"missing components", rgb, []float64{0.1}, [3]float64{}, false},
	} {
		got, ok := tc.space.convert(tc.input)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
	if !refuseChannel([3]float64{-0.1, 0, 0}) || !refuseChannel([3]float64{0, math.NaN(), 0}) || refuseChannel([3]float64{0, 0.5, 1}) {
		t.Error("unexpected refuseChannel result")
	}
}

func TestBoldNameClassifier(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"Helvetica-Bold", true},
		{"ABCDEF+OpenSans-Heavy", true},
		{"BOLD+Regular", false},
		{"ABCDEF+Regular+Bold", false},
		{"ABCDEF+", false},
		{"Helvetica", false},
	} {
		if got := boldName(tc.name); got != tc.want {
			t.Errorf("boldName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestStandardFontsMetricsAndWidths(t *testing.T) {
	builtinBox := func(font, content string) rect {
		t.Helper()
		data := makeTestPDF(testPDFOptions{Content: content, Font: font})
		doc, err := pdf.Read(t.Context(), data)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		syntax, err := doc.ContentSyntax(t.Context(), nil)
		if err != nil {
			t.Fatalf("content: %v", err)
		}
		proj, gap := newPageReader(t.Context(), doc).projectPage(t.Context(), nil, doc.Pages[0], indexDecodedShows(syntax), &renderPageBudget{remaining: 100})
		if gap != "" || len(proj.runs) != 1 || proj.runs[0].textBox == nil {
			t.Fatalf("built-in font %q: gap %q runs %d", font, gap, len(proj.runs))
		}
		return *proj.runs[0].textBox
	}

	t.Run("built-in metrics without descriptor", func(t *testing.T) {
		font := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>"
		content := "BT /F1 12 Tf 10 50 Td (HI) Tj ET"
		res := runContrast(t, makeTestPDF(testPDFOptions{Content: content, Font: font}))
		if res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 1}) {
			t.Fatalf("got %s %+v, want pass 1", res.Outcome, res.Counts)
		}
		box := builtinBox(font, content)
		close := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
		if !close(box.top, 50-0.225*12) || !close(box.bottom, 50+0.931*12) {
			t.Fatalf("built-in box %v..%v, want %v..%v", box.top, box.bottom, 50-0.225*12, 50+0.931*12)
		}
	})

	t.Run("subset-prefixed standard name requires descriptor", func(t *testing.T) {
		prefixed := "<< /Type /Font /Subtype /Type1 /BaseFont /ABCDEF+Helvetica /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>"
		res := runContrast(t, makeTestPDF(testPDFOptions{Content: "BT /F1 12 Tf 10 50 Td (HI) Tj ET", Font: prefixed}))
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != "font-unreadable" {
			t.Fatalf("got %s %+v, want undecided font-unreadable", res.Outcome, res.Findings)
		}
	})

	t.Run("built-in Widths indexed by code", func(t *testing.T) {
		content := "BT /F1 12 Tf 10 50 Td (HH) Tj ET"
		widths := make([]string, 95)
		for i := range widths {
			widths[i] = "160"
		}
		widths[72] = "1000"
		font := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /FirstChar 32 /LastChar 126 /Widths [" +
			strings.Join(widths, " ") + "] /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>"
		res := runContrast(t, makeTestPDF(testPDFOptions{Content: content, Font: font}))
		if res.Outcome != rule.OutcomePass {
			t.Fatalf("got %s %+v, want pass", res.Outcome, res.Findings)
		}
		box := builtinBox(font, content)
		if got, want := box.right-box.left, 2*1.0*12; math.Abs(got-want) > 1e-6 {
			t.Fatalf("box width = %v, want %v", got, want)
		}
	})

	t.Run("code past Widths count is undecided", func(t *testing.T) {
		font := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Widths [600 600 600] /Encoding /WinAnsiEncoding /ToUnicode 7 0 R >>"
		res := runContrast(t, makeTestPDF(testPDFOptions{Content: "BT /F1 12 Tf 10 50 Td (H) Tj ET", Font: font}))
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != "font-unreadable" {
			t.Fatalf("got %s %+v, want undecided font-unreadable", res.Outcome, res.Findings)
		}
	})
}

func TestPositiveDescentNormalization(t *testing.T) {
	boxSpan := func(descent string, embedded bool) (low, high float64) {
		t.Helper()
		program := ""
		if embedded {
			program = " /FontFile2 7 0 R"
		}
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", "BT /F1 12 Tf 10 50 Td (HI) Tj ET"),
			"<< /Type /Font /Subtype /TrueType /BaseFont /TestFont /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 6 0 R /Encoding /WinAnsiEncoding /ToUnicode 8 0 R >>",
			"<< /Type /FontDescriptor /FontName /TestFont /Flags 32 /Ascent 800 /Descent " + descent + " /CapHeight 700 /StemV 80 /MissingWidth 500" + program + " >>",
			pdftest.Stream("", "font program stand-in"),
			pdftest.Stream("", asciiToUnicode()),
		})
		doc, err := pdf.Read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		syntax, err := doc.ContentSyntax(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		proj, gap := newPageReader(t.Context(), doc).projectPage(t.Context(), nil, doc.Pages[0], indexDecodedShows(syntax), &renderPageBudget{remaining: 100})
		if gap != "" || len(proj.runs) != 1 || proj.runs[0].textBox == nil {
			t.Fatalf("descent %s embedded %t: gap %q runs %d", descent, embedded, gap, len(proj.runs))
		}
		return min(proj.runs[0].textBox.top, proj.runs[0].textBox.bottom), max(proj.runs[0].textBox.top, proj.runs[0].textBox.bottom)
	}
	close := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	lowNeg, highNeg := boxSpan("-200", true)
	lowPos, highPos := boxSpan("200", true)
	if !close(lowPos, lowNeg) || !close(highPos, highNeg) {
		t.Fatalf("embedded positive Descent gave %v..%v, negative gave %v..%v", lowPos, highPos, lowNeg, highNeg)
	}
	if !close(lowNeg, 47.6) || !close(highNeg, 59.6) {
		t.Fatalf("embedded span = %v..%v, want 47.6..59.6", lowNeg, highNeg)
	}
	lowRaw, highRaw := boxSpan("200", false)
	if !close(lowRaw, 52.4) || !close(highRaw, 59.6) {
		t.Fatalf("unembedded positive Descent span = %v..%v, want 52.4..59.6", lowRaw, highRaw)
	}
}

func TestHugeNumbersInFontsAndColourSpaces(t *testing.T) {
	number := func(v float64) pdf.SyntaxValue { return pdf.SyntaxValue{Kind: "real", Number: v} }
	list := func(values ...pdf.SyntaxValue) pdf.SyntaxValue {
		return pdf.SyntaxValue{Kind: "array", Array: values}
	}
	doc, err := pdf.Read(t.Context(), makeTestPDF(testPDFOptions{Content: "BT /F1 12 Tf 10 50 Td (HI) Tj ET"}))
	if err != nil {
		t.Fatal(err)
	}
	w := &walker{r: newPageReader(t.Context(), doc)}
	widths := func(values ...pdf.SyntaxValue) (map[uint32]float64, string) {
		advances := map[uint32]float64{}
		gap := w.wideWidths(pdf.SyntaxValue{Kind: "dictionary", Dict: map[string]pdf.SyntaxValue{"W": list(values...)}}, advances)
		return advances, gap
	}
	for _, last := range []float64{65_535, 65_536, 2e9, 1e300} {
		if advances, gap := widths(number(-1e300), number(last), number(500)); gap != "" || len(advances) != 65_536 || advances[65_535] != 0.5 {
			t.Errorf("codes up to %g: %d widths, gap %q", last, len(advances), gap)
		}
	}
	if advances, gap := widths(number(65_535), list(number(1000), number(2000))); gap != "" || len(advances) != 1 || advances[65_535] != 1 {
		t.Errorf("list over last code: %v, gap %q", advances, gap)
	}
	if advances, gap := widths(number(3), number(2), number(500)); gap != "" || len(advances) != 0 {
		t.Errorf("reversed range: %v, gap %q", advances, gap)
	}
	var again []pdf.SyntaxValue
	for range 5 {
		again = append(again, number(0), number(65_535), number(500))
	}
	if _, gap := widths(again...); gap != "font-widths" {
		t.Errorf("repeated wide ranges: gap %q, want font-widths", gap)
	}
	for _, n := range []float64{0, 2, 2e9, 1e300} {
		if _, gap := w.iccSpace(nil, pdf.SyntaxValue{Kind: "stream", Dict: map[string]pdf.SyntaxValue{"N": number(n)}}); gap != "colour-space" {
			t.Errorf("ICC with %g components: gap %q, want colour-space", n, gap)
		}
	}
}

// The dictionaries describe sRGB: under its own white point D65, and adapted to D50 as in
// ICC profiles. CalRGB has no sRGB transfer function, so Gamma 2.2 is close to it only.
const (
	calD65  = "/WhitePoint [0.9505 1 1.089]"
	sRGBD65 = calD65 + " /Matrix [0.4124 0.2126 0.0193 0.3576 0.7152 0.1192 0.1805 0.0722 0.9505]"
	sRGBD50 = "/WhitePoint [0.9642 1 0.8249] /Matrix [0.4361 0.2225 0.0139 0.3851 0.7169 0.0971 0.1431 0.0606 0.7139]"
)

// calibratedSpace reads "Family entries of its dictionary" from a file. Object 5 is 2.2.
func calibratedSpace(t *testing.T, space string) (*colourSpace, string) {
	t.Helper()
	family, entries, _ := strings.Cut(space, " ")
	doc, err := facts.Open(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"[/" + family + " << " + entries + " >>]",
		"2.2",
	}))
	if err != nil {
		t.Fatal(err)
	}
	w := &walker{r: newPageReader(t.Context(), doc.PDF)}
	value, err := w.r.value(pdf.SyntaxValue{Kind: "reference", Ref: &pdf.Ref{Object: 4}})
	if err != nil {
		t.Fatal(err)
	}
	return w.resolveSpace(nil, value)
}

func TestCalibratedColours(t *testing.T) {
	for _, tc := range []struct {
		name, space string
		components  []float64
		want        [3]float64
	}{
		// 0.5^2.2 is 0.21764 of the light of white, which sRGB writes as 0.5040.
		{"gray gamma", "CalGray " + calD65 + " /Gamma 2.2", []float64{0.5}, [3]float64{0.5040, 0.5040, 0.5040}},
		{"gray gamma under D50", "CalGray /WhitePoint [0.9642 1 0.8249] /Gamma 2.2", []float64{0.5}, [3]float64{0.5040, 0.5040, 0.5040}},
		{"gray gamma as reference", "CalGray " + calD65 + " /Gamma 5 0 R", []float64{0.5}, [3]float64{0.5040, 0.5040, 0.5040}},
		{"gray without gamma", "CalGray " + calD65, []float64{0.5}, [3]float64{0.7354, 0.7354, 0.7354}},
		{"gray null gamma", "CalGray " + calD65 + " /Gamma null", []float64{0.5}, [3]float64{0.7354, 0.7354, 0.7354}},
		{"gray black point zero", "CalGray " + calD65 + " /BlackPoint [0 0 0]", []float64{0.5}, [3]float64{0.7354, 0.7354, 0.7354}},
		{"gray black", "CalGray " + calD65 + " /Gamma 2.2", []float64{0}, [3]float64{0, 0, 0}},
		{"gray white", "CalGray /WhitePoint [0.9642 1 0.8249] /Gamma 2.2", []float64{1}, [3]float64{1, 1, 1}},
		{"gray clamps", "CalGray " + calD65 + " /Gamma 2.2", []float64{7}, [3]float64{1, 1, 1}},

		{"rgb white", "CalRGB " + sRGBD65 + " /Gamma [2.2 2.2 2.2]", []float64{1, 1, 1}, [3]float64{1, 1, 1}},
		{"rgb black", "CalRGB " + sRGBD65 + " /Gamma [2.2 2.2 2.2]", []float64{0, 0, 0}, [3]float64{0, 0, 0}},
		{"rgb gray", "CalRGB " + sRGBD65 + " /Gamma [2.2 2.2 2.2]", []float64{0.5, 0.5, 0.5}, [3]float64{0.5040, 0.5040, 0.5040}},
		{"rgb red", "CalRGB " + sRGBD65 + " /Gamma [2.2 2.2 2.2]", []float64{1, 0, 0}, [3]float64{1, 0, 0}},
		{"rgb green", "CalRGB " + sRGBD65 + " /Gamma [2.2 2.2 2.2]", []float64{0, 1, 0}, [3]float64{0, 1, 0}},
		{"rgb blue", "CalRGB " + sRGBD65 + " /Gamma [2.2 2.2 2.2]", []float64{0, 0, 1}, [3]float64{0, 0, 1}},
		{"rgb gamma of each component", "CalRGB " + sRGBD65 + " /Gamma [1 2.2 3]", []float64{0.5, 0.5, 0.5}, [3]float64{0.7354, 0.5040, 0.3885}},
		{"rgb no gamma", "CalRGB " + sRGBD65, []float64{0.5, 0.5, 0.5}, [3]float64{0.7354, 0.7354, 0.7354}},
		{"rgb under D50, white", "CalRGB " + sRGBD50 + " /Gamma [2.2 2.2 2.2]", []float64{1, 1, 1}, [3]float64{1, 1, 1}},
		{"rgb under D50, red", "CalRGB " + sRGBD50 + " /Gamma [2.2 2.2 2.2]", []float64{1, 0, 0}, [3]float64{1, 0, 0}},
		{"rgb under D50, blue", "CalRGB " + sRGBD50 + " /Gamma [2.2 2.2 2.2]", []float64{0, 0, 1}, [3]float64{0, 0, 1}},
		// Without Matrix the components are X, Y and Z.
		{"rgb no matrix, white", "CalRGB " + calD65, []float64{0.9505, 1, 1}, [3]float64{1.0193, 0.9984, 0.9575}},
		{"rgb no matrix, dark", "CalRGB " + calD65, []float64{0.1, 0.1, 0.1}, [3]float64{0.3818, 0.3404, 0.3334}},
	} {
		space, gap := calibratedSpace(t, tc.space)
		if gap != "" {
			t.Errorf("%s: gap %q", tc.name, gap)
			continue
		}
		got, ok := space.convert(tc.components)
		if !ok {
			t.Errorf("%s: no colour", tc.name)
		}
		for i := range got {
			if math.Abs(got[i]-tc.want[i]) > 0.003 {
				t.Errorf("%s: got %.4f, want %.4f", tc.name, got, tc.want)
				break
			}
		}
		if _, ok := space.convert(nil); ok {
			t.Errorf("%s: a colour without components", tc.name)
		}
	}
}

// An entry that is missing, invalid or not supported leaves the colour open.
func TestCalibratedColourGaps(t *testing.T) {
	for _, space := range []string{
		"CalGray ",
		"CalGray /WhitePoint null",
		"CalGray /WhitePoint [0.9505 1]",
		"CalGray /WhitePoint [0.9505 1 (x)]",
		"CalGray /WhitePoint (x)",
		"CalGray /WhitePoint [0 1 1.089]",
		"CalGray /WhitePoint [0.9505 1 -1]",
		"CalGray /WhitePoint [0.9505 0.9 1.089]",
		"CalGray /WhitePoint 9 0 R",
		"CalGray " + calD65 + " /Gamma 0",
		"CalGray " + calD65 + " /Gamma -2.2",
		"CalGray " + calD65 + " /Gamma [2.2]",
		"CalGray " + calD65 + " /Gamma /x",
		"CalGray " + calD65 + " /BlackPoint [0.1 0.1 0.1]",
		"CalGray " + calD65 + " /BlackPoint [0 0]",
		"CalRGB /Gamma [2.2 2.2 2.2]",
		"CalRGB /WhitePoint [0.9505 1 9]",
		"CalRGB " + sRGBD65 + " /Gamma 2.2",
		"CalRGB " + sRGBD65 + " /Gamma [2.2 2.2]",
		"CalRGB " + sRGBD65 + " /Gamma [2.2 0 2.2]",
		"CalRGB " + calD65 + " /Matrix [1 0 0 0 1 0 0 0]",
		"CalRGB " + calD65 + " /Matrix [1 0 0 0 1 0 0 0 (x)]",
		"CalRGB " + sRGBD65 + " /BlackPoint [0 0 0.01]",
	} {
		if got, gap := calibratedSpace(t, space); gap != "colour-space" || got != nil {
			t.Errorf("%s: got %+v, gap %q", space, got, gap)
		}
	}
	// Outside sRGB, for example the green of a wide-gamut RGB space, the screen decides.
	wide, gap := calibratedSpace(t, "CalRGB "+calD65+" /Gamma [2.2 2.2 2.2] /Matrix [0.57667 0.29734 0.02703 0.18556 0.62736 0.07069 0.18823 0.07529 0.99134]")
	if gap != "" {
		t.Fatal(gap)
	}
	for _, tc := range []struct {
		components []float64
		outside    bool
	}{{[]float64{0, 1, 0}, true}, {[]float64{0.3, 0.5, 0.4}, false}, {[]float64{1, 1, 1}, false}} {
		if got, ok := wide.convert(tc.components); !ok || refuseChannel(got) != tc.outside {
			t.Errorf("%v: got %v %v", tc.components, got, ok)
		}
	}
}

// The answers for text in these colours on white.
func TestCalibratedText(t *testing.T) {
	for _, tc := range []struct {
		name, space, operands string
		want                  rule.Outcome
	}{
		{"light text without a matrix", "[/CalRGB << " + calD65 + " >>]", "0.8 0.8 0.8", rule.OutcomeWarn},
		{"light text", "[/CalRGB << " + sRGBD65 + " /Gamma [2.2 2.2 2.2] >>]", "0.8 0.8 0.8", rule.OutcomeWarn},
		{"yellow text", "[/CalRGB << " + sRGBD65 + " /Gamma [2.2 2.2 2.2] >>]", "1 1 0", rule.OutcomeWarn},
		{"blue text", "[/CalRGB << " + sRGBD65 + " /Gamma [2.2 2.2 2.2] >>]", "0 0 1", rule.OutcomePass},
		{"gray text", "[/CalGray << " + calD65 + " /Gamma 2.2 >>]", "0.6", rule.OutcomeWarn},
		{"dark gray text", "[/CalGray << " + calD65 + " /Gamma 2.2 >>]", "0.4", rule.OutcomePass},
		{"no white point", "[/CalGray << /Gamma 2.2 >>]", "0.4", rule.OutcomeUndecided},
		{"outside sRGB", "[/CalRGB << " + calD65 + " >>]", "0 1 0", rule.OutcomeUndecided},
	} {
		res := runContrast(t, makeTestPDF(testPDFOptions{Content: "/CS0 cs " + tc.operands + " sc " + sampleText, ColourSpace: tc.space}))
		if res.Outcome != tc.want {
			t.Errorf("%s: got %s %+v, want %s", tc.name, res.Outcome, res.Findings, tc.want)
		}
	}
}
