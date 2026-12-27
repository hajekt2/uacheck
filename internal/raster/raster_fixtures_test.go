package raster

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// The object lists of eight synthetic pages, each with an image behind text.
const rasterVectorsPath = "testdata/rendering-metrics-raster/vectors.json"

// rasterPage is what PDFium painted for one fixture without its text: the
// SHA-256 of the page as an RGB buffer (three bytes per pixel, without alpha), at
// scale 1 and 2. Each fixture paints one flat colour, so the digest pins the
// whole page. side is the square page size in points.
type rasterPage struct {
	side   int
	colour byte
	scale1 string
	scale2 string
}

// PDFium writes 127 where poppler and Ghostscript round to 128 for
// transparent-vector-over-image: its 50 % white fill over black gives 127.5,
// and PDFium truncates.
var rasterRecorded = map[string]rasterPage{
	"black-text-white-image":        {side: 200, colour: 255, scale1: "b717e2fa172082651a1e1145d9f269f9e34d9ca75346669de64b4bbbb369a834", scale2: "fd3df91fd84ccf152312658b574cb0215e3bca334105a24ecc48f7f4f0a92261"},
	"black-text-black-image":        {side: 200, colour: 0, scale1: "9a413b131ecf0ccfb02a837ddb33766d8604cc00da7937b79bd363b53c8d7d86", scale2: "baf1862a3e57a773bc10ba4920cffaa69d698720cf8c6ae105ae307533ba5a29"},
	"bold-fourteen-image":           {side: 200, colour: 255, scale1: "b717e2fa172082651a1e1145d9f269f9e34d9ca75346669de64b4bbbb369a834", scale2: "fd3df91fd84ccf152312658b574cb0215e3bca334105a24ecc48f7f4f0a92261"},
	"regular-eighteen-image":        {side: 200, colour: 255, scale1: "b717e2fa172082651a1e1145d9f269f9e34d9ca75346669de64b4bbbb369a834", scale2: "fd3df91fd84ccf152312658b574cb0215e3bca334105a24ecc48f7f4f0a92261"},
	"artifact-text-image":           {side: 200, colour: 0, scale1: "9a413b131ecf0ccfb02a837ddb33766d8604cc00da7937b79bd363b53c8d7d86", scale2: "baf1862a3e57a773bc10ba4920cffaa69d698720cf8c6ae105ae307533ba5a29"},
	"invisible-text-image":          {side: 200, colour: 255, scale1: "b717e2fa172082651a1e1145d9f269f9e34d9ca75346669de64b4bbbb369a834", scale2: "fd3df91fd84ccf152312658b574cb0215e3bca334105a24ecc48f7f4f0a92261"},
	"rotated-offset-page":           {side: 180, colour: 255, scale1: "75984e3e62f99aa006f0581bc5e7d3aa6ecfaf7b22de2f59f413ada22a7a9444", scale2: "d962e3b6699a6784f2452ec1f3b61cb2ccf0580ee80fc2453ac3470003c17b7a"},
	"transparent-vector-over-image": {side: 200, colour: 127, scale1: "88a7fc4b7dd4c17a15f11390ec93f5eceac3f45739126b7616f0f674d8a9683f", scale2: "1b5ce06d5fab78dbf5b0b26ae9f3cc82a192e9df4990b65f93fec300e312ba1f"},
}

// rasterFixture is one synthetic page with its built PDF bytes.
type rasterFixture struct {
	ID  string
	PDF []byte
}

// loadRasterFixtures reads the vectors, checks every built pdf_sha256, and
// returns the eight fixtures in file order.
func loadRasterFixtures(t *testing.T) []rasterFixture {
	t.Helper()
	data, err := os.ReadFile(rasterVectorsPath)
	if err != nil {
		t.Fatalf("read raster vectors: %v", err)
	}
	var pack struct {
		Cases []struct {
			ID        string   `json:"id"`
			Objects   []string `json:"objects"`
			PDFSHA256 string   `json:"pdf_sha256"`
		} `json:"pdf_cases"`
	}
	if err := json.Unmarshal(data, &pack); err != nil {
		t.Fatalf("decode raster vectors: %v", err)
	}
	if len(pack.Cases) != len(rasterRecorded) {
		t.Fatalf("the raster vectors have %d PDF cases, want the eight recorded fixtures", len(pack.Cases))
	}
	fixtures := make([]rasterFixture, 0, len(pack.Cases))
	for _, item := range pack.Cases {
		pdf := assemble(item.Objects)
		if got := digest(pdf); got != item.PDFSHA256 {
			t.Fatalf("%s: built %s, want pdf_sha256 %s", item.ID, got, item.PDFSHA256)
		}
		if _, ok := rasterRecorded[item.ID]; !ok {
			t.Fatalf("%s has no recorded measurement", item.ID)
		}
		fixtures = append(fixtures, rasterFixture{ID: item.ID, PDF: pdf})
	}
	return fixtures
}

// TestRenderRasterFixturesMatchRecordedMeasurement renders the eight
// fixtures text-off at scale 1 and 2 and compares each whole-page RGB buffer
// with the recorded PDFium measurement. The rotated page must be its 180-point
// crop box, not its 200-point media box.
func TestRenderRasterFixturesMatchRecordedMeasurement(t *testing.T) {
	for _, fixture := range loadRasterFixtures(t) {
		want := rasterRecorded[fixture.ID]
		for _, scale := range []float64{1, 2} {
			side := int(float64(want.side) * scale)
			bitmap, err := renderTextOff(fixture.PDF, 0, scale)
			if err != nil {
				t.Fatalf("%s at scale %v: %v", fixture.ID, scale, err)
			}
			if bitmap.Width != side || bitmap.Height != side {
				t.Fatalf("%s at scale %v: %dx%d, want %dx%d", fixture.ID, scale, bitmap.Width, bitmap.Height, side, side)
			}
			wantDigest := want.scale1
			if scale == 2 {
				wantDigest = want.scale2
			}
			if got := digest(bitmap.RGB); got != wantDigest {
				t.Fatalf("%s at scale %v: RGB digest %s, want the recorded %s", fixture.ID, scale, got, wantDigest)
			}
			requireFlatRGB(t, fmt.Sprintf("%s at scale %v", fixture.ID, scale), bitmap.RGB, want.colour)
		}
	}
}

// TestRenderRotatedPageSwapsCropBoxAxes pins the non-square case the square
// fixtures cannot show: a 180 x 100 crop box is 180 x 100 unrotated and
// 100 x 180 when /Rotate is 90, so the bitmap swaps its axes.
func TestRenderRotatedPageSwapsCropBoxAxes(t *testing.T) {
	cases := []struct {
		rotate        int
		width, height int
	}{
		{rotate: 0, width: 180, height: 100},
		{rotate: 90, width: 100, height: 180},
	}
	for _, test := range cases {
		label := fmt.Sprintf("crop box 180x100 with /Rotate %d", test.rotate)
		pdf := assemble(rotatedCropPage(test.rotate))
		bitmap, err := renderTextOff(pdf, 0, 1)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if bitmap.Width != test.width || bitmap.Height != test.height {
			t.Fatalf("%s: %dx%d, want %dx%d", label, bitmap.Width, bitmap.Height, test.width, test.height)
		}
		// The page fills its whole media box with blue, so every pixel of the
		// crop must be blue; a blank or misplaced render fails here.
		blue := make([]byte, 0, bitmap.Width*bitmap.Height*3)
		for pixel := 0; pixel < bitmap.Width*bitmap.Height; pixel++ {
			blue = append(blue, 0, 0, 255)
		}
		if !bytes.Equal(bitmap.RGB, blue) {
			t.Fatalf("%s: the crop is not uniformly the page's blue fill", label)
		}
	}
}

// rotatedCropPage is a one-page file with a 200 x 200 media box, a 180 x 100
// crop box at (10, 10), the given /Rotate, and a blue fill over the media box.
func rotatedCropPage(rotate int) []string {
	return []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /CropBox [10 10 190 110] /Rotate %d /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>", rotate),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		streamObject("<< ", "0 0 1 rg 0 0 200 200 re f"),
	}
}

// requireFlatRGB fails unless every channel of every pixel equals colour.
func requireFlatRGB(t *testing.T, label string, rgb []byte, colour byte) {
	t.Helper()
	for index, got := range rgb {
		if got != colour {
			t.Fatalf("%s: byte %d is %d, want the recorded flat %d", label, index, got, colour)
		}
	}
}
