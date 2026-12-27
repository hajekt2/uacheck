package pdf

import (
	"bytes"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

// A repeated dictionary key is accepted (ADR 0008): the later non-null value wins
// and a null value removes the key. Neither form is a repair, so the strict first
// read succeeds, records no recovery signal and no duplicate-key notice, and the
// no-repair certificate is still granted.

// duplicateKeyFixture builds a one-page document whose catalog carries dict.
func duplicateKeyFixture(catalog string) []byte {
	return pdftest.Serialize([]string{
		catalog,
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R >>",
		pdftest.Stream("", "q Q\n"),
	})
}

func TestDuplicateKeyLaterValueWins(t *testing.T) {
	const catalog = "<< /Type /Catalog /Pages 2 0 R /Lang (en) /Lang (fr) >>"
	doc, err := Read(t.Context(), duplicateKeyFixture(catalog))
	if err != nil {
		t.Fatalf("duplicate key refused: %v", err)
	}
	// The reader graph the checks walk carries the later value.
	dict, ok := doc.reader.cpu.Table[1].Object.(types.Dict)
	if !ok {
		t.Fatalf("catalog is %T, not a dict", doc.reader.cpu.Table[1].Object)
	}
	if got := dict["Lang"]; got != types.StringLiteral("fr") {
		t.Fatalf("catalog Lang = %v; want the later value fr", got)
	}
	// The product's own syntax read of the same bytes agrees.
	if doc.CatalogRef == nil {
		t.Fatal("no catalog reference")
	}
	v, err := doc.SyntaxObject(t.Context(), *doc.CatalogRef)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Dict["Lang"]; got.Kind != "string" || !bytes.Equal(got.Bytes, []byte("fr")) {
		t.Fatalf("syntax Lang = %+v; want fr", got)
	}
	if !v.Duplicate {
		t.Fatal("syntax read lost the duplicate fact")
	}
	if got := doc.Facts.Recovery; got.RepairOffset != 0 || got.DiscardRecords != 0 {
		t.Fatalf("duplicate key recorded as recovery: %+v", got)
	}
	if !doc.reader.cpu.ValidationReport().Empty() {
		t.Fatal("the reader reported a duplicate-key notice")
	}
	if err := doc.VerifyNoRepair(t.Context()); err != nil || !doc.Facts.Recovery.NoRepairReadVerified {
		t.Fatalf("certificate after a duplicate key: %v %+v", err, doc.Facts.Recovery)
	}
}

func TestDuplicateKeyNullRemovesKey(t *testing.T) {
	const catalog = "<< /Type /Catalog /Pages 2 0 R /Lang (en) /Lang null >>"
	doc, err := Read(t.Context(), duplicateKeyFixture(catalog))
	if err != nil {
		t.Fatalf("duplicate key refused: %v", err)
	}
	dict, ok := doc.reader.cpu.Table[1].Object.(types.Dict)
	if !ok {
		t.Fatalf("catalog is %T, not a dict", doc.reader.cpu.Table[1].Object)
	}
	if got, found := dict["Lang"]; found {
		t.Fatalf("catalog Lang = %v; want the key removed", got)
	}
	if got := doc.Facts.Recovery; got.RepairOffset != 0 || got.DiscardRecords != 0 {
		t.Fatalf("null key recorded as recovery: %+v", got)
	}
	if err := doc.VerifyNoRepair(t.Context()); err != nil || !doc.Facts.Recovery.NoRepairReadVerified {
		t.Fatalf("certificate after a null duplicate key: %v %+v", err, doc.Facts.Recovery)
	}
}
