package raster

import (
	"bytes"
	"context"
	"testing"

	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/requests"
)

// opaqueWhiteRender draws page 0 of pdf the way PDFium draws onto an opaque
// white bitmap, with no transparent-black fill and no later composite. It is
// the independent reference for transparent pages: PDFium resolves the alpha
// itself, so nothing in toBitmap is involved. Text objects are not removed.
func opaqueWhiteRender(t *testing.T, pdf []byte, size int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), defaultRenderDeadline)
	defer cancel()
	instance, err := getInstance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Error(err)
		}
	}()
	source := bytes.Clone(pdf)
	document, err := instance.OpenDocument(&requests.OpenDocument{File: &source})
	if err != nil {
		t.Fatalf("open document: %v", err)
	}
	defer func() {
		if _, err := instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: document.Document}); err != nil {
			t.Error(err)
		}
	}()
	page := requests.Page{ByIndex: &requests.PageByIndex{Document: document.Document, Index: 0}}
	// Alpha 0 asks for a BGRx bitmap, which has no alpha channel to fill.
	bitmap, err := instance.FPDFBitmap_Create(&requests.FPDFBitmap_Create{Width: size, Height: size, Alpha: 0})
	if err != nil {
		t.Fatalf("create bitmap: %v", err)
	}
	defer func() {
		if _, err := instance.FPDFBitmap_Destroy(&requests.FPDFBitmap_Destroy{Bitmap: bitmap.Bitmap}); err != nil {
			t.Error(err)
		}
	}()
	if _, err := instance.FPDFBitmap_FillRect(&requests.FPDFBitmap_FillRect{Bitmap: bitmap.Bitmap, Width: size, Height: size, Color: 0xFFFFFFFF}); err != nil {
		t.Fatalf("fill bitmap: %v", err)
	}
	if _, err := instance.FPDF_RenderPageBitmap(&requests.FPDF_RenderPageBitmap{Bitmap: bitmap.Bitmap, Page: page, SizeX: size, SizeY: size, Flags: enums.FPDF_RENDER_FLAG_ANNOT}); err != nil {
		t.Fatalf("render bitmap: %v", err)
	}
	buffer, err := instance.FPDFBitmap_GetBuffer(&requests.FPDFBitmap_GetBuffer{Bitmap: bitmap.Bitmap})
	if err != nil {
		t.Fatalf("read bitmap: %v", err)
	}
	rgb := make([]byte, size*size*3)
	for pixel := 0; pixel < size*size; pixel++ {
		// BGRx to RGB; the stride of a 200-pixel row is exactly 800 bytes.
		rgb[pixel*3] = buffer.Buffer[pixel*4+2]
		rgb[pixel*3+1] = buffer.Buffer[pixel*4+1]
		rgb[pixel*3+2] = buffer.Buffer[pixel*4]
	}
	return rgb
}

// TestTransparentPagesMatchPDFiumOnOpaqueWhite compares the product render of
// every synthetic page that has no page text object with PDFium's own render onto an
// opaque white bitmap. PDFium leaves the colour of its transparent-black buffer
// straight, so a blend that treats it as premultiplied differs on a mid-tone
// Screen page. The comparison covers the whole page, not sampled
// pixels.
func TestTransparentPagesMatchPDFiumOnOpaqueWhite(t *testing.T) {
	for _, test := range divergenceCases() {
		if test.name == "page text object is removed" {
			continue // the reference does not remove text
		}
		t.Run(test.name, func(t *testing.T) {
			pdf := assemble(test.objects)
			bitmap, err := renderTextOff(pdf, 0, 1)
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			want := opaqueWhiteRender(t, pdf, 200)
			differing := 0
			for offset := range want {
				if bitmap.RGB[offset] != want[offset] {
					differing++
				}
			}
			if differing != 0 {
				t.Errorf("%d of %d channel values differ from PDFium's opaque-white render", differing, len(want))
			}
		})
	}
}
