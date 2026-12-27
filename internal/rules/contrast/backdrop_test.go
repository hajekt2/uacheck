package contrast

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/raster"
)

const backdropBox = "/MediaBox [0 0 100 100]"

// backdropPDF is a page with an image, a form that paints a box and a line, and graphics
// states: G0 changes nothing that shows, G1 mixes colours and G2 sets the line width.
func backdropPDF(box, content string) []byte {
	return pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R " + box + " /Contents 4 0 R /Resources <<" +
			" /XObject << /Im 5 0 R /Fm 6 0 R >> /Pattern << /P1 7 0 R >>" +
			" /ExtGState << /G0 << /ca 1 /BM /Normal /SMask /None >> /G1 << /ca 0.5 /BM /Multiply >> /G2 << /LW 7 /ML 2 >> >>" +
			" /Shading << /Sh << /ShadingType 2 /ColorSpace /DeviceGray /Coords [0 0 100 0] /Extend [true true]" +
			" /Function << /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [0.5] /N 1 >> >> >> >> >>",
		pdftest.Stream("", content),
		pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x40"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [2 2 30 25] /Matrix [1 0.1 0 1 3 4] /Resources << >>",
			"1 0 0 rg 5 5 40 10.5 re f 0 0 m 28 30 l S"),
		pdftest.Stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 4 4] /XStep 5 /YStep 5 /Resources << >>",
			"0 0 1 rg 0 0 4 4 re f"),
	})
}

// backdropOf returns the backdrop of the first page and what the renderer makes of it. The
// backdrop is nil when the page has to be drawn in any case.
func backdropOf(t *testing.T, data []byte) (*backdrop, raster.Bitmap) {
	t.Helper()
	doc, err := pdf.Read(t.Context(), data)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	reader := newPageReader(t.Context(), doc)
	page, err := reader.value(pdf.SyntaxValue{Kind: "reference", Ref: &doc.Pages[0].ObjectRef})
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	boxes, err := reader.pageBoxes(page)
	if err != nil {
		t.Fatalf("boxes: %v", err)
	}
	box, _ := visiblePage(boxes)
	holder, err := reader.pageHolder("page", page)
	if err != nil {
		t.Fatalf("content: %v", err)
	}
	_, notes, gap := reader.contrastWalk(holder, box, pageMarginPoints, initialState(), nil)
	if gap != "" {
		t.Fatalf("walk: %s\n%s", gap, holder.data)
	}
	pages := raster.NewDocument(data)
	defer pages.Close()
	drawn, err := pages.RenderPageTextOff(t.Context(), 0, 1)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	size, ok := reader.blankPageBitmap(page, nil, boxes)
	if notes == nil || notes.lost || !ok {
		return nil, drawn
	}
	return newBackdrop(notes.paints, box, size), drawn
}

// checkBackdrop compares every pixel that is not in doubt, and returns how many are not.
func checkBackdrop(t *testing.T, b *backdrop, drawn raster.Bitmap, content string) (known int) {
	t.Helper()
	if b.width != drawn.Width || b.height != drawn.Height {
		t.Fatalf("size %dx%d, drawn %dx%d", b.width, b.height, drawn.Width, drawn.Height)
	}
	for i, cell := range b.cells {
		if cell == doubt {
			continue
		}
		known++
		if want := [3]uint8(drawn.RGB[i*3:]); b.colours[cell] != want {
			t.Fatalf("pixel %d,%d is %v, drawn %v\n%s", i%b.width, i/b.width, b.colours[cell], want, content)
		}
	}
	return known
}

// Whatever the content paints, a pixel that is not in doubt has the colour that the
// renderer gives it.
func TestBackdropEqualsRenderedPage(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	number := func(low, high float64) string {
		v := low + random.Float64()*(high-low)
		return fmt.Sprintf(pick(random, "%.0f", "%.1f", "%.2f", "%.5f"), v)
	}
	box := func() string {
		return fmt.Sprintf("%s %s %s %s re ", number(-10, 100), number(-10, 100), number(-60, 90), pick(random, number(-60, 90), number(0, 2)))
	}
	line := func() string { return fmt.Sprintf("%s %s ", number(-10, 110), number(-10, 110)) }
	path := func() string {
		switch random.IntN(9) {
		case 6:
			dot := line()
			return dot + "m " + dot + "l "
		case 0:
			return line() + "m " + line() + "l "
		case 1:
			y := number(0, 100)
			return number(0, 50) + " " + y + " m " + number(50, 100) + " " + y + " l "
		case 2:
			return line() + "m " + line() + "l " + line() + "l " + pick(random, "", "h ")
		case 3:
			return line() + "m " + line() + line() + line() + "c "
		case 4:
			return box() + box()
		case 5:
			return line() + "m " + box()
		}
		return box()
	}
	known, total := 0, 0
	for range 600 {
		var content strings.Builder
		open := 0
		for range 1 + random.IntN(8) {
			switch random.IntN(16) {
			case 0:
				content.WriteString("q ")
				open++
			case 1:
				if open > 0 {
					content.WriteString("Q ")
					open--
				}
			case 2:
				fmt.Fprintf(&content, "%s 0 0 %s %s %s cm ", number(0.2, 1.5), number(-1.5, 1.5), number(-10, 60), number(-10, 60))
			case 3:
				content.WriteString(pick(random, "0.9 0.1 -0.1 0.9 5 5 cm ", "0 1 -1 0 100 0 cm ", "0.24 0 0 -0.24 0 100 cm "))
			case 4:
				content.WriteString(path() + pick(random, "W n ", "W* n ", "W f "))
			case 5:
				content.WriteString(pick(random, "/G0 gs ", "/G1 gs ", "/G2 gs ", "/G2 gs "))
			case 6:
				content.WriteString(number(0, 5) + " w " + number(1, 10) + " M " + pick(random, "", "1 J 1 j ", "2 J ", "[3 2] 0 d "))
			case 7:
				content.WriteString(pick(random, "q "+number(1, 60)+" 0 0 "+number(1, 60)+" "+line()+"cm /Im Do Q ", "/Fm Do ", "q "+box()+"W n /Sh sh Q "))
			case 8:
				content.WriteString(pick(random, "0 0.5 1 0 k ", "/Pattern cs /P1 scn ", "/DeviceRGB cs 1 0 0 sc "))
			case 9, 10:
				content.WriteString(number(0, 1) + " g ")
			case 11, 12:
				content.WriteString(number(0, 1) + " " + number(0, 1) + " " + number(0, 1) + " rg ")
			}
			content.WriteString(path() + pick(random, "f ", "f ", "f* ", "S ", "s ", "B ", "b* ", "n "))
		}
		page := pick(random, backdropBox, "/MediaBox [0 0 95.32 101.92]", "/MediaBox [-20 -10 200 300] /CropBox [1.5 2.25 98.7 99.5]")
		b, drawn := backdropOf(t, backdropPDF(page, content.String()))
		total += drawn.Width * drawn.Height
		if b != nil {
			known += checkBackdrop(t, b, drawn, page+"\n"+content.String())
		}
	}
	if known < total/5 {
		t.Errorf("only %d of %d pixels are known", known, total)
	}
}

func pick(random *rand.Rand, choices ...string) string { return choices[random.IntN(len(choices))] }

// A page whose content notes too much, or something that is not known, is drawn. No text on
// it is needed to see that.
func TestBackdropIsGivenUp(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		want          bool
	}{
		{"plain box", "0.5 g 10 10 50 50 re f\n", true},
		{"many saved states", strings.Repeat("q ", maxSaved) + "0 0 1 1 re f\n", true},
		{"too many saved states", strings.Repeat("q ", maxSaved+1) + "0 0 1 1 re f\n", false},
		{"too many paints", strings.Repeat("0 0 1 1 re f\n", maxPaints+1), false},
		{"a path with too many edges", strings.Repeat("0 0 1 1 re\n", maxPaints/4+1) + "f\n", false},
		{"too many painted pixels", strings.Repeat("0 0 100 100 re f\n", maxPaintedCells/20000+1), false},
		{"far away", "0 0 100000 1 re f\n", false},
		{"a pen much wider than high", "0.01 0 0 1 0 0 cm 0 0 m 50 50 l S\n", false},
		{"unknown operator", "BX 1 2 abc EX 0 0 1 1 re f\n", false},
		{"unknown graphics state", "/None gs 0 0 1 1 re f\n", false},
		{"inline image", "BI /W 1 /H 1 /CS /G /BPC 8 ID \x40 EI\n", false},
	} {
		b, _ := backdropOf(t, backdropPDF(backdropBox, tc.content))
		if got := b != nil; got != tc.want {
			t.Errorf("%s: backdrop = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A page needs no drawing when its doubtful pixels cannot change the answer for a glyph.
func TestBackdropDecides(t *testing.T) {
	b := &backdrop{width: 90, height: 90, cells: make([]uint8, 90*90), colours: [][3]uint8{{0xff, 0xff, 0xff}, doubt: {}}}
	run := func(x float64) []pdfRun {
		return []pdfRun{{effective: 10, glyphs: []pdfGlyph{{text: new("A"), box: deviceBox{X: x, Y: 30, Width: 9, Height: 9}}}}}
	}
	for y := range b.height {
		b.cells[y*b.width+32] = doubt // below one column of sites of the first glyph
		for x := 60; x < b.width; x++ {
			b.cells[y*b.width+x] = doubt
		}
	}
	for _, tc := range []struct {
		name   string
		x      float64
		strict bool
		want   bool
	}{
		{"no doubt", 10, true, true},
		{"one column in doubt", 30, false, true},
		{"one column in doubt, all sites must agree", 30, true, false},
		{"all in doubt", 70, false, false},
	} {
		if got := b.decides(run(tc.x), pageOrigin{}, tc.strict); got != tc.want {
			t.Errorf("%s: decides = %v, want %v", tc.name, got, tc.want)
		}
	}
}
