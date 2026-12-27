package raster

import "context"

// renderTextOff renders one page text-off from a document opened for it alone.
func renderTextOff(pdf []byte, pageIndex int, scale float64) (Bitmap, error) {
	return renderOnce(context.Background(), pdf, pageIndex, scale, true)
}

// renderOnce renders one page from a document opened for it alone.
func renderOnce(ctx context.Context, pdf []byte, pageIndex int, scale float64, textOff bool) (Bitmap, error) {
	document := NewDocument(pdf)
	defer document.Close()
	return document.renderPage(ctx, pageIndex, scale, textOff)
}
