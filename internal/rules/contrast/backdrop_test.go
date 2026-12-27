package contrast

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/raster"
)

const backdropBox = "/MediaBox [0 0 100 100]"

// backdropPDF is a page with an image, a form that paints a box and a line, and graphics
// states: G0 changes nothing that shows, G1 mixes colours, G2 and G3 set the line width. The
// form Fb has a large number in its matrix.
func backdropPDF(box, content string) []byte {
	return pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R " + box + " /Contents 4 0 R /Resources <<" +
			" /XObject << /Im 5 0 R /Fm 6 0 R /Fb 8 0 R >> /Pattern << /P1 7 0 R >>" +
			" /ExtGState << /G0 << /ca 1 /BM /Normal /SMask /None >> /G1 << /ca 0.5 /BM /Multiply >> /G2 << /LW 7 /ML 2 >> /G3 << /LW 4294967297 >> >>" +
			" /Shading << /Sh << /ShadingType 2 /ColorSpace /DeviceGray /Coords [0 0 100 0] /Extend [true true]" +
			" /Function << /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [0.5] /N 1 >> >> >> >> >>",
		pdftest.Stream("", content),
		pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x40"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [2 2 30 25] /Matrix [1 0.1 0 1 3 4] /Resources << >>",
			"1 0 0 rg 5 5 40 10.5 re f 0 0 m 28 30 l S"),
		pdftest.Stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 4 4] /XStep 5 /YStep 5 /Resources << >>",
			"0 0 1 rg 0 0 4 4 re f"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Matrix [1 0 0 1 4294967296 0] /Resources << >>",
			"0.3 g 20 20 30 30 re f"),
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
	return newBackdrop(t.Context(), notes.paints, box, size), drawn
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

// drawings makes random content for the backdrop tests.
type drawings struct{ *rand.Rand }

func (r drawings) number(low, high float64) string {
	return fmt.Sprintf(pick(r.Rand, "%.0f", "%.1f", "%.2f", "%.5f"), low+r.Float64()*(high-low))
}

func (r drawings) box() string {
	return fmt.Sprintf("%s %s %s %s re ", r.number(-10, 100), r.number(-10, 100), r.number(-60, 90), pick(r.Rand, r.number(-60, 90), r.number(0, 2)))
}

func (r drawings) line() string {
	return fmt.Sprintf("%s %s ", r.number(-10, 110), r.number(-10, 110))
}

func (r drawings) path() string {
	switch r.IntN(10) {
	case 0:
		return r.line() + "m " + r.line() + "l "
	case 1:
		y := r.number(0, 100)
		return r.number(0, 50) + " " + y + " m " + r.number(50, 100) + " " + y + " l "
	case 2:
		return r.line() + "m " + r.line() + "l " + r.line() + "l " + pick(r.Rand, "", "h ", "h "+r.line()+"l ")
	case 3:
		return r.line() + "m " + r.line() + r.line() + pick(r.Rand, "v ", "y ", r.line()+"c ")
	case 4:
		return r.box() + r.box()
	case 5:
		return r.line() + "m " + r.box()
	case 6:
		dot := r.line()
		return dot + "m " + dot + "l "
	case 7:
		return r.box() + r.line() + "l "
	}
	return r.box()
}

func (r drawings) paint() string {
	return r.path() + pick(r.Rand, "f ", "f ", "f* ", "S ", "s ", "B ", "b* ", "n ")
}

// mixed is content with every operator that decides where something paints.
func (r drawings) mixed() string {
	var content strings.Builder
	open := 0
	for range 1 + r.IntN(8) {
		switch r.IntN(16) {
		case 0:
			content.WriteString("q ")
			open++
		case 1:
			if open > 0 {
				content.WriteString("Q ")
				open--
			}
		case 2:
			fmt.Fprintf(&content, "%s 0 0 %s %s %s cm ", r.number(0.2, 1.5), r.number(-1.5, 1.5), r.number(-10, 60), r.number(-10, 60))
		case 3:
			content.WriteString(pick(r.Rand, "0.9 0.1 -0.1 0.9 5 5 cm ", "0 1 -1 0 100 0 cm ", "0.24 0 0 -0.24 0 100 cm "))
		case 4:
			content.WriteString(r.path() + pick(r.Rand, "W n ", "W* n ", "W f "))
		case 5:
			content.WriteString(pick(r.Rand, "/G0 gs ", "/G1 gs ", "/G2 gs ", "/G2 gs "))
		case 6:
			content.WriteString(r.number(-1, 5) + " w " + r.number(0, 10) + " M " + pick(r.Rand, "", "1 J 1 j ", "2 J ", "[3 2] 0 d "))
		case 7:
			content.WriteString(pick(r.Rand, "q "+r.number(1, 60)+" 0 0 "+r.number(1, 60)+" "+r.line()+"cm /Im Do Q ", "/Fm Do ", "q "+r.box()+"W n /Sh sh Q "))
		case 8:
			content.WriteString(pick(r.Rand, "0 0.5 1 0 k ", "/Pattern cs /P1 scn ", "/DeviceRGB cs 1 0 0 sc "))
		case 9, 10:
			content.WriteString(r.number(-0.5, 1.5) + " g ")
		case 11, 12:
			content.WriteString(r.number(0, 1) + " " + r.number(0, 1) + " " + r.number(0, 1) + " rg ")
		}
		content.WriteString(r.paint())
	}
	return content.String()
}

// insideClip is an object that just fits into a rectangular clip.
func (r drawings) insideClip() string {
	grid := []float64{1, 2, 10, 100}[r.IntN(4)]
	at := func(low, high float64) float64 { return math.Round((low+r.Float64()*(high-low))*grid) / grid }
	x, y, w, h := at(10, 40), at(10, 40), at(4, 50), at(4, 50)
	in := []float64{0, 0.01, 0.06, 0.1, 0.3, 0.5}[r.IntN(6)]
	left, low, right, high := x+in, y+in, x+w-in, y+h-in
	object := pick(r.Rand,
		fmt.Sprintf("%.4f %.4f %.4f %.4f re ", left, low, right-left, high-low)+pick(r.Rand, "S ", "f ", "B "),
		fmt.Sprintf("%.4f %.4f m %.4f %.4f l S ", right, low, right, high),
		fmt.Sprintf("%.4f %.4f m %.4f %.4f l S ", left, high, right, high),
		fmt.Sprintf("%.4f %.4f m %.4f %.4f l %.4f %.4f l ", left, low, right, (low+high)/2, left, low+0.5)+pick(r.Rand, "S ", "s ", "f "),
		fmt.Sprintf("%.4f %.4f m %.4f %.4f l S ", right, low, right, low),
		fmt.Sprintf("%.4f %.4f 0.01 %.4f re f ", right-0.01, low, high-low),
		fmt.Sprintf("q %.4f 0 0 %.4f %.4f %.4f cm /Im Do Q ", right-left, high-low, left, low),
		fmt.Sprintf("q -0.2 0 0 %.4f %.4f %.4f cm /Im Do Q ", high-low, right, low),
	)
	// The page can have a second clip, which cuts the object but not its place in the first.
	outer := pick(r.Rand, "", "", fmt.Sprintf("0 0 200 %.2f re W n ", (low+high)/2))
	return outer + fmt.Sprintf("%g %g %g %g re W n %s w 0.2 g 0.3 G ", x, y, w, h, pick(r.Rand, "0", "0.02", "0.25", "0.5", "1", "3")) + object
}

// scaledBoxes are boxes on whole and half points, or on whole units of a scale.
func (r drawings) scaledBoxes() string {
	scale := []float64{0.06, 0.12, 0.24, 0.75, 1, 28.35, 72}[r.IntN(7)]
	unit := []float64{0.5, 1, scale, scale / 2}[r.IntN(4)]
	at := func(high float64) float64 { return float64(r.IntN(int(high/unit)+1)) * unit / scale }
	content := fmt.Sprintf("%g 0 0 %g 0 0 cm ", scale, scale)
	for range 4 {
		content += fmt.Sprintf("0.%d g %.8f %.8f %.8f %.8f re f ", r.IntN(10), at(90), at(90), at(60), at(60))
	}
	return content
}

// thinClip has a clip without an area, or with a very small one.
func (r drawings) thinClip() string {
	side := func() string { return pick(r.Rand, "0", "0", "0.001", "0.02", "0.05", "0.7", "20") }
	x, y := 10+r.Float64()*60, 10+r.Float64()*60
	return fmt.Sprintf("0.2 g %.3f %.3f %s %s re W n ", x, y, side(), side()) + pick(r.Rand,
		"0 0 100 100 re f ", "/Sh sh ", "100 0 0 100 0 0 cm /Im Do ", "20 w 0 0 m 90 90 l S ",
		fmt.Sprintf("%.3f %.3f 0 9 re f ", x, y), fmt.Sprintf("%.2f %.2f 1 10 re f ", x-0.5, y-3))
}

// largeNumbers has numbers that do not fit into the integers or the precision of the renderer.
func (r drawings) largeNumbers() string {
	number := pick(r.Rand, "", "-") + pick(r.Rand, "2147483646", "2147483647", "2147483648", "2147483649",
		"4294967295", "4294967296", "4294967297", "4294967346", "8589934592", "99999999999", "4294967296.5", "3000000000.")
	return pick(r.Rand,
		number+" g ", number+" 0 1 rg ", number+" w ", number+" M ", "/G3 gs ", "/Fb Do ",
		"1 0 0 1 "+number+" 0 cm ", number+" 0 0 1 0 0 cm ",
		"1 0 0 1 12345678.3 0 cm 1 0 0 1 -12345678.3 0 cm ", "1 0 0 1 0 30000000 cm ",
		number+" 20 30 40 re f ", "20 20 "+number+" 40 re f ", "0 0 m "+number+" 50 l S ", "0 "+number+" 50 50 re W n ",
	) + "20 20 50 50 re f 10 10 m 80 10 l 80 40 l S "
}

// Whatever the content paints, a pixel that is not in doubt has the colour that the
// renderer gives it.
func TestBackdropEqualsRenderedPage(t *testing.T) {
	near := []string{backdropBox, backdropBox, "/MediaBox [0 0 95.32 101.92]", "/MediaBox [-20 -10 200 300] /CropBox [1.5 2.25 98.7 99.5]"}
	far := []string{"/MediaBox [14300 -14400 14400 -14300]"}
	for _, tc := range []struct {
		name    string
		content func(drawings) string
		boxes   []string
		pages   int
		known   float64 // the least share of the pixels that has to be known
	}{
		{"mixed", drawings.mixed, near, 600, 0.2},
		{"inside a clip", drawings.insideClip, near, 400, 0.5},
		{"boxes under a scale", drawings.scaledBoxes, near, 300, 0.5},
		{"clip without an area", drawings.thinClip, near, 200, 0.5},
		{"large numbers", drawings.largeNumbers, near, 200, 0},
		{"far from the origin", func(r drawings) string {
			return "1 0 0 1 14300 -14400 cm " + pick(r.Rand, r.insideClip(), r.scaledBoxes())
		}, far, 100, 0.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			random := drawings{rand.New(rand.NewPCG(1, 2))}
			known, total := 0, 0
			for range tc.pages {
				content, page := tc.content(random), pick(random.Rand, tc.boxes...)
				b, drawn := backdropOf(t, backdropPDF(page, content))
				total += drawn.Width * drawn.Height
				if b != nil {
					known += checkBackdrop(t, b, drawn, page+"\n"+content)
				}
			}
			if float64(known) < tc.known*float64(total) {
				t.Errorf("only %d of %d pixels are known", known, total)
			}
		})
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

func TestBackdropStopsAtTheDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if newBackdrop(ctx, []paint{{}}, rect{right: 1, bottom: 1}, blankBitmap{width: 1, height: 1}) != nil {
		t.Error("a backdrop after the deadline")
	}
}
