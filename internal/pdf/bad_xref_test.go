package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestUnusedBadXRefEntry(t *testing.T) {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Example 5 0 R >>",
		"<< >>",
		"<< /Example 6 0 R >>",
		"(unread)",
	}
	data := pdftest.Serialize(objects)
	offset := bytes.Index(data, []byte("6 0 obj"))
	if offset < 0 {
		t.Fatal("missing object header")
	}
	entry := []byte(fmt.Sprintf("%010d 00000 n", offset))
	if bytes.Count(data, entry) != 1 {
		t.Fatal("missing unique xref entry")
	}
	data = bytes.Replace(data, entry, []byte("0000000000 00000 n"), 1)
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	entry6 := doc.reader.cpu.Table[6]
	if entry6 == nil || entry6.Free || entry6.Offset == nil || *entry6.Offset != 0 {
		t.Fatal("invalid entry was not retained")
	}
	if _, err := doc.reader.cpu.Dereference(*types.NewIndirectRef(6, 0)); !errors.Is(err, model.ErrInvalidXRefOffset) {
		t.Fatalf("dereference error: %v", err)
	}
	if err := doc.VerifyNoRepair(t.Context()); err != nil {
		t.Fatal(err)
	}
	if doc.Facts.Recovery.NoRepairReadVerified {
		t.Fatal("invalid entry was certified")
	}
	bad, err := doc.SyntaxObject(t.Context(), Ref{Object: 6, Generation: 0})
	if err != nil || bad.Kind != "unverified" {
		t.Fatalf("bad object: %+v, %v", bad, err)
	}
	good, err := doc.SyntaxObject(t.Context(), Ref{Object: 1, Generation: 0})
	if err != nil || good.Kind != "dictionary" {
		t.Fatalf("unrelated object: %+v, %v", good, err)
	}
	w := *doc.reader
	w.ctx, w.nodes = t.Context(), 0
	if ok, err := w.effectiveReferencesMatch(types.Dict{"Example": *types.NewIndirectRef(6, 0)}, 0); err != nil || ok {
		t.Fatalf("referencing value: known=%v error=%v", ok, err)
	}
}

func TestBadXRefRequiredForOpen(t *testing.T) {
	for _, number := range []int{1, 3} {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			data := pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			})
			offset := bytes.Index(data, []byte(fmt.Sprintf("%d 0 obj", number)))
			entry := []byte(fmt.Sprintf("%010d 00000 n", offset))
			if offset < 0 || bytes.Count(data, entry) != 1 {
				t.Fatal("missing unique xref entry")
			}
			data = bytes.Replace(data, entry, []byte("0000000000 00000 n"), 1)
			if _, err := Read(t.Context(), data); !errors.Is(err, model.ErrInvalidXRefOffset) {
				t.Fatalf("required object %d: %v", number, err)
			}
		})
	}
}
