package pdf

import (
	"testing"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestProofCapabilitiesAreNotDocumentProof(t *testing.T) {
	capabilities := ProofCapabilities()
	if !capabilities[ReaderRecoveryProof] || !capabilities[ReaderRevisionLineageProof] {
		t.Fatal(capabilities)
	}
	doc, err := Read(t.Context(), pdftest.Catalog(pdftest.CatalogXMP))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Facts.Recovery.NoRepairReadVerified || doc.Provenance.RevisionLineageKnown {
		t.Fatal("proof without a request", doc.Facts.Recovery)
	}
	if err := doc.VerifyNoRepair(t.Context()); err != nil || !doc.Facts.Recovery.NoRepairReadVerified || !doc.Provenance.RevisionLineageKnown {
		t.Fatal("requested proof missing", err, doc.Facts.Recovery)
	}
}
