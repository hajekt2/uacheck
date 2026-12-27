package facts_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestEncryptionIsReadOnceAndAStopIsNotKept(t *testing.T) {
	data, err := pdftest.EncryptPermissions(t.Context(), pdftest.Catalog(pdftest.CatalogXMP), 4, false, 0xfffffffc)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := doc.Encryption(cancelled); !errors.Is(err, context.Canceled) || got != (facts.Encryption{}) {
		t.Fatalf("stopped read = %+v, %v", got, err)
	}
	first, err := doc.Encryption(t.Context())
	if err != nil || first.Ref == nil || *first.Ref != *doc.PDF.EncryptRef || first.Permissions != facts.Present || first.P != -4 {
		t.Fatalf("retry = %+v, %v", first, err)
	}
	// A stopped caller gets no answer, also when there is a kept one.
	if got, err := doc.Encryption(cancelled); !errors.Is(err, context.Canceled) || got != (facts.Encryption{}) {
		t.Fatalf("stopped read of a kept value = %+v, %v", got, err)
	}
	if again, err := doc.Encryption(t.Context()); err != nil || again != first {
		t.Fatalf("kept value = %+v, %v", again, err)
	}
}

func TestEncryptionOfAnUnencryptedFileStopsToo(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Catalog(pdftest.CatalogXMP))
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for range 2 {
		if _, err := doc.Encryption(cancelled); !errors.Is(err, context.Canceled) {
			t.Fatalf("stopped read = %v", err)
		}
		if got, err := doc.Encryption(t.Context()); err != nil || got != (facts.Encryption{}) {
			t.Fatalf("read = %+v, %v", got, err)
		}
	}
}

func TestEncryptionWithoutADocument(t *testing.T) {
	for _, doc := range []*facts.Document{nil, {}} {
		if got, err := doc.Encryption(t.Context()); err == nil || got != (facts.Encryption{}) {
			t.Errorf("no document = %+v, %v", got, err)
		}
	}
}

func TestEncryptionWithEncryptTwiceInTheTrailer(t *testing.T) {
	data, err := pdftest.EncryptPermissions(t.Context(), pdftest.Catalog(pdftest.CatalogXMP), 4, true, 0xfffffffc)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	named := fmt.Sprintf("/Encrypt %d 0 R", doc.PDF.EncryptRef.Object)
	with := func(entries string) []byte { return bytes.Replace(data, []byte(named), []byte(entries), 1) }

	doc, err = facts.Open(t.Context(), with("/Encrypt null"+named))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := doc.Encryption(t.Context()); err != nil || got.Why != facts.WhyDuplicateKey || got.Permissions != facts.Unknown {
		t.Errorf("null first = %+v, %v", got, err)
	}
	// With null last the reader has no dictionary and refuses the file.
	if _, err := facts.Open(t.Context(), with(named+"/Encrypt null")); err == nil {
		t.Error("null last was opened")
	}

	// The reader keeps null here, so only the key count shows that another value
	// could be in force. The dictionary is named by hand.
	plain := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /P -4 >>",
	})
	plain = bytes.Replace(plain, []byte("/Root 1 0 R >>\nstartxref"), []byte("/Root 1 0 R /Encrypt null /Encrypt null >>\nstartxref"), 1)
	doc, err = facts.Open(t.Context(), plain)
	if err != nil {
		t.Fatal(err)
	}
	doc.PDF.EncryptRef = &pdf.Ref{Object: 4}
	if got, err := doc.Encryption(t.Context()); err != nil || got.Why != facts.WhyDuplicateKey {
		t.Errorf("null kept = %+v, %v", got, err)
	}
}
