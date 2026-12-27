package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// workDocument has pages that share object 4 as their content, font F and form X.
func workDocument(t *testing.T, pages int, content, font, cmap, form string) *Document {
	t.Helper()
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "", "<< /Font << /F 5 0 R >> /XObject << /X 7 0 R >> >>", content, "<< /Type /Font " + font + " >>", cmap, form}
	kids := ""
	for range pages {
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>")
		kids += fmt.Sprintf("%d 0 R ", len(objects))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 9 9] /Resources 3 0 R >>", kids, pages)
	doc, err := Read(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func deflate(t *testing.T, content string) string {
	t.Helper()
	var data bytes.Buffer
	w := zlib.NewWriter(&data)
	if _, err := w.Write([]byte(content)); err != nil || w.Close() != nil {
		t.Fatal(err)
	}
	return data.String()
}

const (
	workFont  = "/Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding /ToUnicode 6 0 R"
	workForm  = "/Type /XObject /Subtype /Form /BBox [0 0 9 9]"
	workCMap  = "begincmap 1 begincodespacerange <00> <ff> endcodespacerange "
	largeText = 1 << 20
)

// Each kind of work takes steps, also when nothing comes of it.
func TestContentWorkIsCounted(t *testing.T) {
	show := pdftest.Stream("", "BT /F 9 Tf (abc) Tj ET /X Do")
	spaces := strings.Repeat(" ", largeText)
	const type0 = "/Subtype /Type0 /BaseFont /A /Encoding /Identity-H /ToUnicode 6 0 R /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /A >>]"
	const cidFont = "/Subtype /Type0 /BaseFont /A /Encoding 6 0 R /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /A >>]"
	rows := strings.Repeat("1 beginbfchar <61> <0061> endbfchar ", 10_000)
	flate := workForm + " /Filter /FlateDecode"
	const decoded = largeText / bytesPerStep
	for _, test := range []struct {
		name, content, font, cmap, form string
		least                           int // more than the plain file
	}{
		{"decoded form", show, workFont, "null", pdftest.Stream(flate, deflate(t, spaces)), decoded},
		{"long string", show, workFont, "null", pdftest.Stream(workForm, "("+spaces+") n"), decoded + largeText/contentBytesPerStep},
		{"damaged form", show, workFont, "null", pdftest.Stream(flate, deflate(t, spaces)[:1000]+strings.Repeat("x", 1000)), decoded},
		{"form that decodes to nothing", show, workFont, "null", pdftest.Stream(workForm+" /Filter [/FlateDecode /ASCIIHexDecode]", deflate(t, spaces+">")), decoded},
		{"form that is too large", show, workFont, "null", pdftest.Stream(flate, deflate(t, strings.Repeat(" ", 64<<20+1))), 64 << 20 / bytesPerStep},
		{"operators", show, workFont, "null", pdftest.Stream(workForm, strings.Repeat("n ", 10_000)), 10_000},
		{"operands", show, workFont, "null", pdftest.Stream(workForm, "["+strings.Repeat("1 ", 10_000)+"] 0 d"), 20_000},
		{"operands without an operator", show, workFont, "null", pdftest.Stream(workForm, strings.Repeat("1 ", 10_000)), 20_000},
		{"array without an end", show, workFont, "null", pdftest.Stream(workForm, "["+strings.Repeat("1 ", 10_000)), 20_000},
		{"operands of an inline image", show, workFont, "null", pdftest.Stream(workForm, "BI /W 1 /H 1 /BPC 8 /CS /G /D ["+strings.Repeat("1 ", 10_000)+"] ID x EI"), 20_000},
		{"diagnostics", show, workFont, "null", pdftest.Stream(workForm, strings.Repeat("Q ", 10_000)), 30_000},
		{"inline image", show, workFont, "null", pdftest.Stream(workForm, "BI /F /Fl ID "+deflate(t, spaces)+" EI"), decoded},
		{"large object", show, workFont + " /Junk (" + spaces + ")", "null", "null", 2 * largeText / objectBytesPerStep},
		{"spaces before an object", show, workFont, "null", spaces + "<< >>", largeText / objectBytesPerStep},
		{"comment before an object", show, workFont, "null", "%" + spaces + "\n<< >>", largeText / objectBytesPerStep},
		{"dictionary of a form, painted twice", pdftest.Stream("", "/X Do /X Do"), workFont, "null", pdftest.Stream(workForm+" /Junk ("+spaces+")", "n"), 6 * largeText / objectBytesPerStep},
		{"nested object", show, workFont + " /Junk " + strings.Repeat("[", 20) + strings.Repeat("("+spaces[:500]+")", 200) + strings.Repeat("]", 20), "null", "null", 20 * 100_000 / objectBytesPerStep},
		{"spaces after a number", show, workFont + " /Junk [1 " + spaces + "2]", "null", "null", 4 * largeText / objectBytesPerStep},
		{"font map", show, type0, pdftest.Stream("", workCMap+rows+"endcmap"), "null", 10_000 * stepsPerMapUnit},
		{"font map without an end", show, type0, pdftest.Stream("", workCMap+rows), "null", 10_000 * stepsPerMapUnit},
		{"font map that does not decode", show, workFont, pdftest.Stream("/Filter /FlateDecode", deflate(t, spaces)[:1000]+"xxxxxxxx"), "null", decoded / 2},
		{"font map that does not fit the font", show, "/Subtype /Other /BaseFont /A /ToUnicode 6 0 R", pdftest.Stream("", workCMap+"1 beginbfrange <00> <ff> <0000> endbfrange endcmap"), "null", 512 * stepsPerMapUnit},
		{"encoding", show, cidFont, pdftest.Stream("", workCMap+"1 begincidrange <00> <ff> 7 endcidrange endcmap"), "null", 512 * stepsPerMapUnit},
		{"long text in a range", show, workFont, pdftest.Stream("", workCMap+"1 beginbfrange <00> <ff> <"+strings.Repeat("0061", 255)+"0000> endbfrange endcmap"), "null", 256 * 15 * stepsPerMapUnit},
	} {
		count := func(font, cmap, form string) int {
			steps := ContentSteps{Left: 1 << 40}
			if _, err := workDocument(t, 1, test.content, font, cmap, form).PageContent(t.Context(), []Page{{Index: 0, ObjectRef: Ref{Object: 8}}}, &steps); err != nil {
				t.Fatal(err)
			}
			return 1<<40 - steps.Left
		}
		plain := count(workFont, "null", "null")
		if got := count(test.font, test.cmap, test.form) - plain; got < test.least || plain > 1000 {
			t.Errorf("%s: got %d steps more than %d, want at least %d", test.name, got, plain, test.least)
		}
	}
}

// An object that is too large is scanned up to the limit in each read, although
// nothing of it is kept.
func TestRefusedObjectIsCounted(t *testing.T) {
	doc := workDocument(t, 1, pdftest.Stream("", "/X Do"), workFont, "null", "<< /Junk ("+strings.Repeat(" ", largeText)+") >>")
	doc.reader.limits.Bytes = largeText / 2
	for range 2 {
		steps := ContentSteps{Left: 1 << 40}
		facts, err := doc.PageContent(t.Context(), doc.Pages, &steps)
		if used := 1<<40 - steps.Left; err != nil || facts.Parsed || used < largeText/2/objectBytesPerStep {
			t.Errorf("got %d steps, %+v, %v", used, facts, err)
		}
	}
}

// Several calls share their steps. A read that has too few says so and does not
// look complete, wherever it stops.
func TestContentWorkIsShared(t *testing.T) {
	doc := workDocument(t, 2, pdftest.Stream("", "/P BMC BT /F 9 Tf (abc) Tj ET EMC /X Do"), workFont, pdftest.Stream("", workCMap+"1 beginbfchar <61> <0061> endbfchar endcmap"),
		pdftest.Stream(workForm+" /Resources 3 0 R", "BT /F 9 Tf (abc) Tj ET"))
	read := func(steps *ContentSteps) *ContentFacts {
		facts, err := doc.PageContent(t.Context(), doc.Pages, steps)
		if err != nil {
			t.Fatal(err)
		}
		return facts
	}
	left := ContentSteps{Left: 1 << 20}
	if facts := read(&left); facts.Stopped || !facts.Parsed || len(facts.Contexts) != 4 || string(facts.Contexts[0].Data[:6]) != "/P BMC" {
		t.Fatalf("got %+v", facts)
	}
	need := 1<<20 - left.Left
	if read(&left); left.Left != 1<<20-2*need {
		t.Errorf("the second call left %d steps, want %d", left.Left, 1<<20-2*need)
	}
	for steps := range need {
		left := ContentSteps{Left: steps}
		facts := read(&left)
		if left.Left != 0 || !facts.Stopped || facts.Parsed || facts.Complete {
			t.Fatalf("%d of %d steps: %d left, %+v", steps, need, left.Left, facts.Diagnostics)
		}
	}
	if read(&ContentSteps{Left: need}).Stopped {
		t.Errorf("stopped with all %d steps", need)
	}
}

// Every Q without a q has a diagnostic. They must not fill the memory.
func TestDiagnosticsHaveALimit(t *testing.T) {
	const operators = 4 << 20
	doc := workDocument(t, 1, pdftest.Stream("/Filter /FlateDecode", deflate(t, strings.Repeat("Q ", operators))), workFont, "null", "null")
	facts, err := doc.ContentSyntax(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(facts.Fonts.Diagnostics); n < 100_000 || n > 1_000_000 || !facts.Stopped || facts.Parsed || facts.Fonts.Complete {
		t.Errorf("got %d diagnostics, stopped %v, parsed %v", n, facts.Stopped, facts.Parsed)
	}
}

// A form that cannot be decoded costs its work once for each number of steps,
// however often it is painted, and also when the document already knows it from
// another reader. Otherwise the order of the readers would change their results.
func TestRefusedFormCountsOnce(t *testing.T) {
	doc := workDocument(t, 1, pdftest.Stream("", strings.Repeat("/X Do ", 100)), workFont, "null", pdftest.Stream(workForm+" /Filter /FlateDecode", deflate(t, strings.Repeat(" ", 64<<20+1))))
	const once = 64 << 20 / bytesPerStep
	read := func(steps *ContentSteps) int {
		before := steps.Left
		facts, err := doc.PageContent(t.Context(), doc.Pages, steps)
		if err != nil {
			t.Fatal(err)
		}
		refused := 0
		for _, d := range facts.Diagnostics {
			if d.Code == "content_decode_unavailable" {
				refused++
			}
		}
		if refused != 100 {
			t.Errorf("%d of 100 forms are refused", refused)
		}
		return before - steps.Left
	}
	first := ContentSteps{Left: 1 << 40}
	cold := read(&first)
	if again := read(&first); cold/once != 1 || again/once != 0 {
		t.Errorf("got %d steps, then %d", cold, again)
	}
	if warm := read(&ContentSteps{Left: 1 << 40}); warm != cold {
		t.Errorf("a stream that the document knows costs %d steps, want %d", warm, cold)
	}
}

// Streams that cannot be decoded do not make a good one after them unreadable,
// however much work they took.
func TestGoodStreamAfterRefusedOnes(t *testing.T) {
	damaged := pdftest.Stream("/Filter /FlateDecode", strings.Repeat("x", 65_000))
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 9 9] >>", "<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>", pdftest.Stream("", "n")}
	doc, err := Read(t.Context(), pdftest.Serialize(append(objects, slices.Repeat([]string{damaged}, 40)...)))
	if err != nil {
		t.Fatal(err)
	}
	for object := range 40 {
		if _, known, _ := doc.ContentStreamBytes(t.Context(), Ref{Object: 5 + object}); known {
			t.Fatal("a damaged stream is known")
		}
	}
	if data, known, err := doc.ContentStreamBytes(t.Context(), Ref{Object: 4}); string(data) != "n" || !known || err != nil {
		t.Errorf("got %q, %v, %v", data, known, err)
	}
	if facts, err := doc.ContentSyntaxWithoutTrace(t.Context(), nil); err != nil || facts.Stopped || !facts.Parsed {
		t.Errorf("got %+v, %v", facts, err)
	}
}

// The same read costs the same each time. Go visits the entries of a map in a random
// order, and here the first bad one ends a loop.
func TestStepsDoNotDependOnChance(t *testing.T) {
	const encoding = "/Subtype /Type0 /BaseFont /A /Encoding 6 0 R /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /A >>]"
	content := pdftest.Stream("", "BT /F 9 Tf (abc) Tj ET /X Do")
	for name, doc := range map[string]*Document{
		"code outside the rectangles":     workDocument(t, 1, content, encoding, pdftest.Stream("", "begincmap 1 begincodespacerange <00> <3f> endcodespacerange 1 begincidrange <00> <3f> 7 endcidrange 1 begincidchar <40> 9 endcidchar endcmap"), "null"),
		"reference to another generation": workDocument(t, 1, content, workFont, "<< /A 1 /B 2 /C [1 2 3] /D 3 7 R /E 4 >>", pdftest.Stream(workForm+" /Filter /FlateDecode /DecodeParms 6 0 R", deflate(t, "n"))),
	} {
		want := 0
		for i := range 50 {
			steps := ContentSteps{Left: 1 << 20}
			if _, err := doc.PageContent(t.Context(), doc.Pages, &steps); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				want = steps.Left
			} else if steps.Left != want {
				t.Errorf("%s: read %d left %d steps, the first one %d", name, i+1, steps.Left, want)
				break
			}
		}
	}
}

// Fonts are found by name in a sorted list. A limit that ends the list must not
// leave an entry without a name in it.
func TestEveryFontBindingHasItsName(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 9 9] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /A 5 0 R /B 6 0 R /C 7 0 R >> >> >>", pdftest.Stream("", "BT /A 9 Tf ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", "<< /Type /Font /Subtype /Type1 /BaseFont /" + strings.Repeat("B", 50) + " >>", "<< /Type /Font /Subtype /Type1 /BaseFont /" + strings.Repeat("C", 50) + " >>",
	}))
	if err != nil {
		t.Fatal(err)
	}
	cut := false
	for limit := int64(20); limit < 200; limit++ {
		facts, err := doc.ContentSyntaxWithLimits(t.Context(), &StructureFacts{}, ContentLimits{Depth: 64, Events: 1000, Work: 10_000, Bytes: limit})
		if err != nil {
			t.Fatal(err)
		}
		fonts := facts.Contexts[0].Fonts
		cut = cut || len(fonts) == 1 || len(fonts) == 2
		for _, font := range fonts {
			if len(font.Name) == 0 {
				t.Errorf("%d bytes: a font without a name", limit)
			}
		}
	}
	if !cut {
		t.Error("no limit ended the list")
	}
}

// A position is found among many streams, also when some are empty.
func TestPositionAmongStreams(t *testing.T) {
	ref := func(i int) GraphSlot {
		return GraphSlot{State: "present", References: []GraphReference{{Ref: Ref{Object: i}}}}
	}
	context := ContentContext{}
	start := 0
	for i, length := range []int{0, 3, 0, 0, 2, 1, 0} {
		context.Streams = append(context.Streams, ContentStream{Slot: ref(i), Start: start, Length: length})
		start += length
	}
	p := contentParser{c: &contentReader{f: &ContentFacts{Contexts: []ContentContext{context}}}}
	for offset, want := range [][2][2]int{{{1, 0}, {1, 0}}, {{1, 1}, {1, 1}}, {{1, 2}, {1, 2}}, {{4, 0}, {1, 3}}, {{4, 1}, {4, 1}}, {{5, 0}, {4, 2}}, {{6, 0}, {5, 1}}} {
		for i, got := range []ContentPosition{p.position(offset), p.endPosition(offset)} {
			if got.Segment != want[i][0] || got.Offset != want[i][1] || got.Stream.Object != got.Segment {
				t.Errorf("offset %d: got %+v, want %v", offset, got, want[i])
			}
		}
	}
}
