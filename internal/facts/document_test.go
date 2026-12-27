package facts

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestOpen(t *testing.T) {
	data := pdftest.Form(false)
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if string(doc.Data) != string(data) || doc.PDF == nil || len(doc.PDF.Pages) == 0 {
		t.Errorf("incomplete document: %+v", doc)
	}
	if len(doc.SHA256) != 64 {
		t.Errorf("digest %q", doc.SHA256)
	}
	if doc, err := Open(t.Context(), []byte("not a PDF")); err == nil || doc != nil {
		t.Errorf("opened a file that is not a PDF: %v", doc)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(ctx, data); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want a cancellation", err)
	}
}

// A reader may take either value of a repeated cross-reference key. With another Size
// or Prev it can find an object that this reader does not, so nothing proves that a
// reference means null.
func TestUndefinedObjectNeedsOneChain(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << >> >>",
	})
	for size, want := range map[string]string{
		"/Size 4":                     "",
		"/Size 4 /Size 100":           WhyMissing,
		"/Size 100 /Size 4":           WhyMissing,
		"/Size 4 /S#69ze 100":         WhyMissing,
		"/Size 4 /Size 4":             WhyMissing,
		"/Size 3":                     WhyMissing,
		"/Size 4 /Index 1 /Index 2":   WhyMissing,
		"/Size 4 /Custom 1 /Custom 2": "",
	} {
		doc, err := Open(t.Context(), bytes.Replace(data, []byte("/Size 4"), []byte(size), 1))
		if err != nil {
			t.Errorf("%s: %v", size, err)
			continue
		}
		src := &source{ctx: t.Context(), doc: doc.PDF}
		for range 2 { // the second answer is a kept one
			if _, why := src.resolve(reference(pdf.Ref{Object: 50})); why != want {
				t.Errorf("%s: got %q, want %q", size, why, want)
			}
		}
	}
}
