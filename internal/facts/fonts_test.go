package facts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// When the steps end, the fonts found so far count, and one gap stands for all pages that
// follow.
func TestFontSteps(t *testing.T) {
	const pages = 40
	doc, err := Open(t.Context(), samePages(pages, "/Font << /F << /Type /Font /Subtype /TrueType /BaseFont /A >> >>", pdftest.Stream("", show("abc"))))
	if err != nil {
		t.Fatal(err)
	}
	partly := false
	for steps := range 100 {
		steps *= 50
		fonts, err := doc.readFonts(t.Context(), nil, steps, maxNameSteps, maxCMapSteps, maxUnicodeSteps)
		if err != nil {
			t.Fatal(err)
		}
		read, left := 0, 0
		for _, f := range fonts.List {
			read += len(f.Pages)
		}
		for _, g := range fonts.Gaps {
			if g.Why != WhyContentLimit {
				t.Errorf("%d steps: %+v", steps, g)
			}
			left += 1 + g.Later
		}
		partly = partly || read > 0 && left > 0
		if read+left < pages || steps == 0 && read > 0 {
			t.Errorf("%d steps: fonts of %d pages and a gap for %d", steps, read, left)
		}
	}
	if !partly {
		t.Error("no number of steps is enough for some pages only")
	}
}

// What two pages show until the steps end counts, although they are not read again one by
// one. The gap stands for both.
func TestFontStepsEndInABatch(t *testing.T) {
	const page = "/Contents 6 0 R /Resources << /Font << /F << /Type /Font /Subtype /Type1 /BaseFont /A >> >> >>"
	doc, err := Open(t.Context(), pdftest.Annotated("", []string{page, page}, pdftest.Stream("", show("abc"))))
	if err != nil {
		t.Fatal(err)
	}
	partly := 0
	for steps := range 2000 {
		fonts, err := doc.readFonts(t.Context(), nil, steps, maxNameSteps, maxCMapSteps, maxUnicodeSteps)
		if err != nil {
			t.Fatal(err)
		}
		if len(fonts.Gaps) == 0 {
			break
		}
		if len(fonts.Gaps) != 1 || fonts.Gaps[0] != (FontGap{Page: 1, Why: WhyContentLimit, Later: 1}) {
			t.Fatalf("%d steps: %+v", steps, fonts.Gaps)
		}
		if len(fonts.List) > 0 && fonts.List[0].Rendered == Present {
			partly++
			if f := fonts.List[0]; len(fonts.List) != 1 || f.Why != WhyNoDescriptor || f.Pages[0] != 1 {
				t.Errorf("%d steps: %+v", steps, f)
			}
		}
	}
	if partly == 0 {
		t.Error("the font of the first page is lost with every number of steps")
	}
}

// The later pages belong to the gap for the limit, also when that was there before another.
func TestLaterPagesOfALimit(t *testing.T) {
	stamp := func(n int) string {
		return fmt.Sprintf("/Annots [<< /Type /Annot /Subtype /Stamp /AP << /N %d 0 R >> >>]", n)
	}
	doc, err := Open(t.Context(), pdftest.Annotated("", []string{stamp(7), stamp(8), "/Annots 9 0 R"}, pdftest.Stream("/Subtype /Form", ""), pdftest.Stream("/Subtype /Form", ""), "9 0 R"))
	if err != nil {
		t.Fatal(err)
	}
	annotations, err := doc.Annotations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fonts, err := doc.readFonts(t.Context(), annotations, 0, maxNameSteps, maxCMapSteps, maxUnicodeSteps)
	if err != nil {
		t.Fatal(err)
	}
	if len(fonts.Gaps) != 2 || fonts.Gaps[0] != (FontGap{Page: 1, Why: WhyContentLimit, Later: 2}) || fonts.Gaps[1].Why != WhyPartUnreadable || fonts.Gaps[1].Later != 0 {
		t.Errorf("%+v", fonts.Gaps)
	}
}

// A stop at any place is no property of the file, and the next question gets the full answer.
func TestStopWhileReadingFonts(t *testing.T) {
	doc, err := Open(t.Context(), samePages(2, "/Font << /F << /Type /Font /Subtype /Type3 /Encoding << /Differences [97 /a] >> /CharProcs << /a 5 0 R >> >> /G << /Type /Font /Subtype /TrueType /BaseFont /A /FontDescriptor 99 0 R >> >>",
		pdftest.Stream("", show("abc")), pdftest.Stream("", "BT /G 9 Tf (A) Tj ET")))
	if err != nil {
		t.Fatal(err)
	}
	for left := 0; ; left++ {
		fonts, err := doc.Fonts(&stopping{t.Context(), left})
		if err == nil {
			if left < 10 || len(fonts.Gaps) > 0 || len(fonts.List) != 2 || fonts.List[1].Why != WhyNoDescriptor || len(fonts.List[1].Pages) != 2 {
				t.Errorf("after %d questions: %+v", left, fonts)
			}
			return
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
}

// The widths of the fonts and the characters of the texts are many, but say nothing about
// the use of a font.
func TestManyWidthsAndCharacters(t *testing.T) {
	const fonts = 20
	var names, content strings.Builder
	shared := []string{""}
	widths := strings.Repeat("500 ", 1<<12)
	for i := range fonts {
		fmt.Fprintf(&names, "/F%d %d 0 R ", i, len(shared)+4)
		shared = append(shared, "<< /Type /Font /Subtype /Type0 /BaseFont /A /DescendantFonts [<< /Subtype /CIDFontType2 /W [0 ["+widths+"]] >>] >>")
		fmt.Fprintf(&content, "BT /F%d 9 Tf (%s) Tj ET ", i, strings.Repeat("A", 1<<19))
	}
	shared[0] = pdftest.Stream("", content.String())
	doc, err := Open(t.Context(), samePages(1, "/Font << "+names.String()+">>", shared...))
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.Fonts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.List) != fonts || len(got.Gaps) > 0 {
		t.Errorf("got %d fonts, gaps %+v", len(got.List), got.Gaps)
	}
}

// A long drawing on many pages is read once when its fonts are the same on all of them.
// Otherwise the steps end, and what was found before that stays.
func TestSharedDrawingSteps(t *testing.T) {
	const pages = 1000
	const fonts = "/Resources << /Font << /F << /Type /Font /Subtype /Type1 /BaseFont /A >> >> >>"
	long := show("abc") + strings.Repeat(" q Q", 1<<19)
	for _, tt := range []struct {
		name, entries string
		painted       State
		once          bool
	}{
		{"annotation", "/Type /XObject /Subtype /Form " + fonts, Present, true},
		{"annotation with the fonts of the page", "/Type /XObject /Subtype /Form", Present, false},
		{"pattern", "/PatternType 1 " + fonts, Unknown, true},
		{"pattern with the fonts of the page", "/PatternType 1", Unknown, false},
	} {
		page := fonts + fmt.Sprintf(" /Annots [<< /Type /Annot /Subtype /Stamp /AP << /N %d 0 R >> >>]", 4+pages)
		if tt.painted == Unknown {
			page = strings.TrimSuffix(fonts, ">>") + fmt.Sprintf("/Pattern << /P %d 0 R >> >>", 4+pages)
		}
		doc, err := Open(t.Context(), pdftest.Annotated("", slices.Repeat([]string{page}, pages), packed(t, tt.entries, long)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := doc.Fonts(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got.List) != 1 || got.List[0].Rendered != tt.painted {
			t.Fatalf("%s: %+v", tt.name, got)
		}
		left := 0
		for _, g := range got.Gaps {
			left += 1 + g.Later
		}
		if read := len(got.List[0].Pages); tt.once != (left == 0) || read == 0 || read+left < pages {
			t.Errorf("%s: %d pages with the font, %d not known", tt.name, read, left)
		}
	}
}

// Glyphs without text, such as those of a bitmap font, are read once for all pages.
func TestManyPagesWithGlyphs(t *testing.T) {
	const pages, glyphs = 2000, 200
	var names, streams strings.Builder
	text := ""
	for i := range glyphs {
		fmt.Fprintf(&names, "/g%d ", i)
		fmt.Fprintf(&streams, "/g%d %d 0 R ", i, 6+i)
		text += fmt.Sprintf("%02x", i)
	}
	glyph := pdftest.Stream("", "9 0 0 0 9 9 d1"+strings.Repeat(" 0 0 1 1 re f", 100))
	shared := append([]string{pdftest.Stream("", "BT /T 9 Tf <"+text+"> Tj ET"),
		"<< /Type /Font /Subtype /Type3 /Encoding << /Differences [0 " + names.String() + "] >> /CharProcs << " + streams.String() + ">> >>"}, slices.Repeat([]string{glyph}, glyphs)...)
	doc, err := Open(t.Context(), samePages(pages, "/Font << /T 5 0 R /F << /Type /Font /Subtype /Type1 /BaseFont /A >> >>", shared...))
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.readFonts(t.Context(), nil, 4<<20, maxNameSteps, maxCMapSteps, maxUnicodeSteps)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Gaps) != 0 || len(got.List) != 1 || got.List[0].Subtype != "Type3" || len(got.List[0].Pages) != pages {
		t.Errorf("%d fonts, gaps %+v", len(got.List), got.Gaps)
	}
}

// The same holds for glyphs that paint an image from the resources of their font.
func TestManyPagesWithImageGlyphs(t *testing.T) {
	const pages, glyphs = 2000, 100
	var names, streams strings.Builder
	text := ""
	for i := range glyphs {
		fmt.Fprintf(&names, "/g%d ", i)
		fmt.Fprintf(&streams, "/g%d %d 0 R ", i, 7+i)
		text += fmt.Sprintf("%02x", i)
	}
	encoding := "<< /Type /Font /Subtype /Type3 /Encoding << /Differences [0 " + names.String() + "] >> /CharProcs << " + streams.String() + ">> /Resources << /XObject << /X 6 0 R >> >> >>"
	shared := append([]string{pdftest.Stream("", "BT /T 9 Tf <"+text+"> Tj /U 9 Tf <"+text+"> Tj ET"), encoding, grayImage("abc")},
		slices.Repeat([]string{pdftest.Stream("", "9 0 d0 /X Do")}, glyphs)...)
	doc, err := Open(t.Context(), samePages(pages, "/Font << /T 5 0 R /U "+encoding+" >>", shared...))
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.readFonts(t.Context(), nil, 4<<20, maxNameSteps, maxCMapSteps, maxUnicodeSteps)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Gaps) != 0 || len(got.List) != 2 || len(got.List[0].Pages) != pages || len(got.List[1].Pages) != pages {
		t.Errorf("%d fonts, gaps %+v", len(got.List), got.Gaps)
	}
}

// More pages and drawings than uacheck notes are a gap, not a pass, and take no long time.
func TestManySharedDrawings(t *testing.T) {
	const pages, drawings = 1500, 1000
	var names strings.Builder
	for i := range drawings {
		fmt.Fprintf(&names, "/P%d %d 0 R ", i, 5+i)
	}
	shared := append([]string{pdftest.Stream("", "")}, slices.Repeat([]string{pdftest.Stream("/PatternType 1 /Resources << >>", "")}, drawings)...)
	doc, err := Open(t.Context(), samePages(pages, "/Pattern << "+names.String()+">>", shared...))
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.Fonts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.List) != 0 || len(got.Gaps) == 0 || got.Gaps[0].Why != WhyContentLimit {
		t.Errorf("%d fonts, %d gaps", len(got.List), len(got.Gaps))
	}
}

// A limit that ends the read of one page hides nothing that is known about a font from
// another page, also when its program is never known.
func TestFontStepsKeepTheEncoding(t *testing.T) {
	const page = "/Contents 6 0 R /Resources << /Font << /F 7 0 R >> >>"
	doc, err := Open(t.Context(), pdftest.Annotated("", []string{page, page}, pdftest.Stream("", show("abc")),
		"<< /Type /Font /Subtype /TrueType /BaseFont /A /Encoding /StandardEncoding /FontDescriptor << /Flags 32 /FontFile2 8 0 R >> >>", "8 0 R"))
	if err != nil {
		t.Fatal(err)
	}
	for steps := range 2000 {
		fonts, err := doc.readFonts(t.Context(), nil, steps, maxNameSteps, maxCMapSteps, maxUnicodeSteps)
		if err != nil {
			t.Fatal(err)
		}
		if len(fonts.List) == 0 {
			continue
		}
		f := fonts.List[0]
		if f.Subtype != "TrueType" && f.Subtype != "" || f.Subtype != "" && (f.Encoding.Name != "StandardEncoding" || f.Symbolic == Present || f.Symbolic == Unknown && f.SymbolicWhy != WhyUnreadable) {
			t.Fatalf("%d steps: %+v", steps, f)
		}
		if len(fonts.Gaps) == 0 {
			if f.Symbolic != Absent || f.Used != Present || !slices.Equal(f.UsedOn, []int{1, 2}) {
				t.Errorf("%d steps: %+v", steps, f)
			}
			return
		}
	}
	t.Error("2000 steps are not enough")
}
