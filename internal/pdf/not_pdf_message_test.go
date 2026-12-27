package pdf

import (
	"errors"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
)

// Input without a PDF header is refused with a plain message that keeps the
// parser's typed error underneath.
func TestReadNamesInputWithoutPDFHeader(t *testing.T) {
	for _, data := range [][]byte{[]byte("hello, not a PDF\n"), []byte("%PDF-")} {
		doc, err := Read(t.Context(), data)
		if doc != nil || err == nil || err.Error() != "not a PDF file: no complete %PDF- header" || !errors.Is(err, pdfcpu.ErrCorruptHeader) || !errors.Is(err, ErrNotPDF) || errors.Is(err, ErrPassword) {
			t.Fatalf("input %q: doc=%v err=%v", data, doc, err)
		}
	}
}
