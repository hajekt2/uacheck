package raster

import (
	"fmt"
	"testing"
)

// These pins record what PDFium draws through renderTextOff for synthetic
// pages that the contrast fixtures do not cover: annotations, widgets,
// transparency, soft masks, shadings and colour-space images. Every value is an
// observation of this build and this plumbing, not an expectation of correct
// rendering. A changed pin means the plumbing changed.

// pixelPin names one sample of the whole-page bitmap, origin at the top left.
type pixelPin struct {
	name string
	x, y int
	rgb  [3]byte
}

// divergenceCase is one synthetic page and its pinned text-off render at
// scale 1. ink counts the pixels that are not pure white.
type divergenceCase struct {
	name    string
	objects []string
	digest  string
	ink     int
	pixels  []pixelPin
}

// onePage returns a one-page 200 by 200 point document. Object 3 is the page
// and object 4 its content stream. resources is the body of the page's resource
// dictionary, annots an optional /Annots entry, and extra holds objects 5 on.
func onePage(resources, annots, content string, extra ...string) []string {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << %s >>%s /Contents 4 0 R >>", resources, annots),
		streamObject("<< ", content),
	}
	return append(objects, extra...)
}

// imageObject writes a 2 by 2, 8-bit image with the given colour space and
// samples. Samples are top row first.
func imageObject(colourSpace, samples string) string {
	return streamObject("<< /Type /XObject /Subtype /Image /Width 2 /Height 2 /BitsPerComponent 8 /ColorSpace "+colourSpace+" ", samples)
}

// inkPixels counts the pixels that are not pure white.
func inkPixels(rgb []byte) int {
	ink := 0
	for offset := 0; offset < len(rgb); offset += 3 {
		if rgb[offset] != 0xff || rgb[offset+1] != 0xff || rgb[offset+2] != 0xff {
			ink++
		}
	}
	return ink
}

// pixelAt returns one RGB sample of the bitmap.
func pixelAt(bitmap Bitmap, x, y int) [3]byte {
	offset := (y*bitmap.Width + x) * 3
	return [3]byte{bitmap.RGB[offset], bitmap.RGB[offset+1], bitmap.RGB[offset+2]}
}

// divergenceCases builds the synthetic pages. The Helvetica font is the
// only font any case uses, and it is added as an object where a case needs it.
func divergenceCases() []divergenceCase {
	helvetica := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	// Four CMYK samples, one per pixel: cyan, magenta, yellow, black.
	cmykSamples := "\xff\x00\x00\x00" + "\x00\xff\x00\x00" + "\x00\x00\xff\x00" + "\x00\x00\x00\xff"
	// Four RGB samples: red, green, blue, white.
	rgbSamples := "\xff\x00\x00" + "\x00\xff\x00" + "\x00\x00\xff" + "\xff\xff\xff"
	return []divergenceCase{
		// Plumbing: a page with nothing painted shows the white fill that
		// go-pdfium writes before drawing.
		{
			name:    "blank page keeps the white fill",
			objects: onePage("", "", ""),
			digest:  "b717e2fa172082651a1e1145d9f269f9e34d9ca75346669de64b4bbbb369a834",
			ink:     0,
			pixels:  []pixelPin{{"centre", 100, 100, [3]byte{255, 255, 255}}},
		},
		// Plumbing: text removal reaches page content, so this page renders as
		// the blank page above.
		{
			name:    "page text object is removed",
			objects: onePage("/Font << /F1 5 0 R >>", "", "BT /F1 24 Tf 0 g 10 60 Td (Owned text) Tj ET", helvetica),
			digest:  "b717e2fa172082651a1e1145d9f269f9e34d9ca75346669de64b4bbbb369a834",
			ink:     0,
			pixels:  []pixelPin{{"centre", 100, 100, [3]byte{255, 255, 255}}},
		},
		// Plumbing: the text sits in the appearance stream of a FreeText
		// annotation. Object removal does not reach annotation streams, so the
		// text survives and FPDF_ANNOT draws it.
		{
			name: "FreeText appearance text survives object removal",
			objects: onePage("", " /Annots [5 0 R]", "",
				"<< /Type /Annot /Subtype /FreeText /Rect [20 20 180 180] /Contents (Owned) /AP << /N 6 0 R >> >>",
				streamObject("<< /Type /XObject /Subtype /Form /BBox [0 0 160 160] /Resources << /Font << /F1 7 0 R >> >> ", "0 g BT /F1 24 Tf 10 60 Td (Owned text) Tj ET"),
				helvetica),
			digest: "769a0912460bf84d77b35728954cb5a008036fa0a1558d171f071eb6b4654976",
			ink:    1153,
			pixels: []pixelPin{{"outside the annotation", 5, 5, [3]byte{255, 255, 255}}},
		},
		// Plumbing: a link annotation with a 4-point red border and no
		// appearance stream. This build draws no border, so the page stays
		// white.
		{
			name:    "link annotation border",
			objects: onePage("", " /Annots [5 0 R]", "", "<< /Type /Annot /Subtype /Link /Rect [20 20 180 180] /Border [0 0 4] /C [1 0 0] >>"),
			digest:  "b717e2fa172082651a1e1145d9f269f9e34d9ca75346669de64b4bbbb369a834",
			ink:     0,
			pixels: []pixelPin{
				{"bottom border edge", 100, 180, [3]byte{255, 255, 255}},
				{"centre", 100, 100, [3]byte{255, 255, 255}},
			},
		},
		// Plumbing: a text widget with an appearance stream. FPDF_ANNOT does not
		// draw it: widgets come from FPDF_FFLDraw, which RenderForm false skips,
		// so the page stays white.
		{
			name: "text widget appearance",
			objects: onePage("", " /Annots [5 0 R]", "",
				"<< /Type /Annot /Subtype /Widget /FT /Tx /T (owned) /V (Owned) /Rect [20 80 180 120] /F 4 /AP << /N 6 0 R >> >>",
				streamObject("<< /Type /XObject /Subtype /Form /BBox [0 0 160 40] /Resources << /Font << /F1 7 0 R >> >> ", "0.9 0.9 0.2 rg 0 0 160 40 re f 0 g BT /F1 14 Tf 4 14 Td (Owned) Tj ET"),
				helvetica),
			digest: "b717e2fa172082651a1e1145d9f269f9e34d9ca75346669de64b4bbbb369a834",
			ink:    0,
			pixels: []pixelPin{
				{"widget fill (not drawn)", 170, 100, [3]byte{255, 255, 255}},
				{"outside the widget", 5, 5, [3]byte{255, 255, 255}}},
		},
		// Plumbing: a red group at constant alpha 0.5, composited over white by
		// PDFium. FPDFPage_HasTransparency is false here, so toBitmap's blend does
		// not run.
		{
			name:    "transparency group at constant alpha",
			objects: onePage("/ExtGState << /GS1 5 0 R >> /XObject << /Fm1 6 0 R >>", "", "q /GS1 gs /Fm1 Do Q", "<< /Type /ExtGState /ca 0.5 /CA 0.5 >>", streamObject("<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Group << /S /Transparency /CS /DeviceRGB >> ", "1 0 0 rg 20 20 160 160 re f")),
			digest:  "c2ded2d13bda869d389e8208081f1574490b4f0178fc60e7f33002590ca33286",
			ink:     25600,
			pixels: []pixelPin{
				{"half-alpha red", 100, 100, [3]byte{255, 128, 128}},
				{"outside the group", 5, 5, [3]byte{255, 255, 255}},
			},
		},
		// Plumbing: a Screen blend at constant alpha 0.5 is the only tried
		// construction that makes FPDFPage_HasTransparency true, so toBitmap's
		// blend runs. The buffer holds straight colour (128,64,0 at alpha 127), and
		// toBitmap composites it as straight colour over white: (191,159,128),
		// which equals PDFium's own render onto an opaque white bitmap. Treating the
		// buffer as premultiplied gave (255,192,128). A BGRA bitmap filled white
		// gave white in the same run. The two bitmap formats give different Screen
		// results; the cause is not established.
		{
			name:    "Screen blend at constant alpha takes the toBitmap blend",
			objects: onePage("/ExtGState << /GS1 5 0 R >>", "", "q /GS1 gs 0.5 0.25 0 rg 20 20 160 160 re f Q", "<< /Type /ExtGState /ca 0.5 /CA 0.5 /BM /Screen >>"),
			digest:  "803885a118349d1809c3d39c64c02144601028176032ab7b8739ed2d39a32650",
			ink:     25600,
			pixels: []pixelPin{
				{"mid-tone inside", 100, 100, [3]byte{191, 159, 128}},
				{"outside the group", 5, 5, [3]byte{255, 255, 255}},
			},
		},
		// Plumbing: a second Screen object at alpha 0.25 lies over the first at alpha
		// 0.5, so the overlap blends a mid-tone backdrop.
		{
			name:    "overlapping Screen blends at different alpha",
			objects: onePage("/ExtGState << /GS1 5 0 R /GS2 6 0 R >>", "", "q /GS1 gs 0.5 0.25 0 rg 20 20 160 160 re f Q q /GS2 gs 0 0.5 1 rg 60 60 160 160 re f Q", "<< /Type /ExtGState /ca 0.5 /CA 0.5 /BM /Screen >>", "<< /Type /ExtGState /ca 0.25 /CA 0.25 /BM /Screen >>"),
			digest:  "a72d864b8df47b309eaa8dc5d834455b16a07723c8aeffbbedbbc1950642faa1",
			ink:     30800,
			pixels: []pixelPin{
				{"overlap", 100, 100, [3]byte{159, 155, 158}},
				{"first object only", 30, 170, [3]byte{191, 159, 128}},
				{"outside the group", 5, 5, [3]byte{255, 255, 255}},
			},
		},
		// Plumbing: a luminosity soft mask. The mask is 0.5 grey on the left
		// half and empty on the right, so red shows at half strength on the
		// left only. FPDFPage_HasTransparency is false, so toBitmap's blend does
		// not run.
		{
			name:    "luminosity soft mask",
			objects: onePage("/ExtGState << /GS1 5 0 R >>", "", "q /GS1 gs 1 0 0 rg 0 0 200 200 re f Q", "<< /Type /ExtGState /SMask << /S /Luminosity /G 6 0 R >> >>", streamObject("<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Group << /S /Transparency /CS /DeviceGray >> ", "0.5 g 0 0 100 200 re f")),
			digest:  "a1e3e0a167eccf81639a99d1eb1d2486b81c634ce546d1db7146c8070b39fa4c",
			ink:     20000,
			pixels: []pixelPin{
				{"masked half", 50, 100, [3]byte{255, 127, 127}},
				{"unmasked half", 150, 100, [3]byte{255, 255, 255}},
			},
		},
		// Plumbing: an axial shading from red to blue across the page, with no
		// clip.
		{
			name:    "axial shading",
			objects: onePage("/Shading << /Sh1 5 0 R >>", "", "q /Sh1 sh Q", "<< /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 200 0] /Function << /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >> /Extend [true true] >>"),
			digest:  "23ca6d1874bd7141f83fdc5dd7b6caaae962438e8020d4935ccd05154636cfd2",
			ink:     40000,
			pixels: []pixelPin{
				{"near red", 2, 100, [3]byte{253, 0, 2}},
				{"middle", 100, 100, [3]byte{128, 0, 127}},
				{"near blue", 197, 100, [3]byte{5, 0, 250}},
			},
		},
		// Plumbing: DeviceCMYK samples converted by PDFium's own CMYK-to-RGB
		// rule, with no colour profile.
		{
			name:    "DeviceCMYK image",
			objects: onePage("/XObject << /Im1 5 0 R >>", "", "q 200 0 0 200 0 0 cm /Im1 Do Q", imageObject("/DeviceCMYK", cmykSamples)),
			digest:  "5fab80f8c0f450b6f2a5a0923909125561a773f1ca4138bd384d837d3cb61bb2",
			ink:     40000,
			pixels: []pixelPin{
				{"top-left quadrant (cyan)", 50, 50, [3]byte{0, 174, 239}},
				{"top-right quadrant (magenta)", 150, 50, [3]byte{237, 2, 140}},
				{"bottom-left quadrant (yellow)", 50, 150, [3]byte{255, 241, 1}},
				{"bottom-right quadrant (black)", 150, 150, [3]byte{35, 31, 32}},
			},
		},
		// Plumbing: an ICCBased RGB image whose profile stream is empty, so
		// PDFium cannot parse it and must use /Alternate DeviceRGB. This pins
		// the fallback, not ICC colour management.
		{
			name:    "ICCBased image with empty profile",
			objects: onePage("/XObject << /Im1 5 0 R >>", "", "q 200 0 0 200 0 0 cm /Im1 Do Q", imageObject("[/ICCBased 6 0 R]", rgbSamples), streamObject("<< /N 3 /Alternate /DeviceRGB ", "")),
			digest:  "f059a8f24fe3389a0671c868e17237d54f4e0d0b0f1ea730d4a6d77c0f73f856",
			ink:     30000,
			pixels: []pixelPin{
				{"top-left quadrant (red)", 50, 50, [3]byte{255, 0, 0}},
				{"top-right quadrant (green)", 150, 50, [3]byte{0, 255, 0}},
				{"bottom-left quadrant (blue)", 50, 150, [3]byte{0, 0, 255}},
				{"bottom-right quadrant (white)", 150, 150, [3]byte{255, 255, 255}},
			},
		},
	}
}

// TestRasterDivergencePins renders each synthetic page text-off and compares
// the whole-page digest, the ink count and the named pixels with the pins.
func TestRasterDivergencePins(t *testing.T) {
	for _, test := range divergenceCases() {
		t.Run(test.name, func(t *testing.T) {
			bitmap, err := renderTextOff(assemble(test.objects), 0, 1)
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if bitmap.Width != 200 || bitmap.Height != 200 || len(bitmap.RGB) != 200*200*3 {
				t.Fatalf("bitmap %dx%d holds %d bytes, want 200x200", bitmap.Width, bitmap.Height, len(bitmap.RGB))
			}
			if got := digest(bitmap.RGB); got != test.digest {
				t.Errorf("RGB digest %s, want the pinned %s", got, test.digest)
			}
			if got := inkPixels(bitmap.RGB); got != test.ink {
				t.Errorf("ink pixels %d, want the pinned %d", got, test.ink)
			}
			for _, pin := range test.pixels {
				if got := pixelAt(bitmap, pin.x, pin.y); got != pin.rgb {
					t.Errorf("%s (%d,%d) is %v, want the pinned %v", pin.name, pin.x, pin.y, got, pin.rgb)
				}
			}
		})
	}
}
