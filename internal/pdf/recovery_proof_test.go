package pdf

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

// These tests pin what the pdfcpu fork does not report (ADR 0008). Strict
// loading can repair a document without changing any exposed recovery signal.
// Neither a clean xref walk nor zero observed counters certifies no recovery.
func TestRecoveryProofUnavailableAfterUnreportedRepair(t *testing.T) {
	for _, tc := range []struct {
		name       string
		stream     string
		omitHead   bool
		wantLength int
	}{
		{"control", pdftest.Stream("", "q Q\n"), false, 4},
		{"stream_length_repaired", "<< /Length 0 >>\nstream\nq Q\nendstream", false, 3},
		{"free_head_synthesized", pdftest.Stream("", "q Q\n"), true, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := recoveryProofFixture(tc.stream, tc.omitHead)
			offset, _, err := classicStartXRef(data)
			if err != nil {
				t.Fatal(err)
			}
			entries, _, _, err := parseClassicXRef(t.Context(), data, offset)
			if err != nil {
				t.Fatal(err)
			}
			// Every in-use entry has the correct physical number and generation.
			// A stream-body repair still bypasses this proposed proof boundary.
			for number, entry := range entries {
				if entry.free {
					continue
				}
				header := fmt.Appendf(nil, "%d %d obj\n", number, entry.generation)
				if entry.offset < 0 || entry.offset >= int64(len(data)) || !bytes.HasPrefix(data[entry.offset:], header) {
					t.Fatalf("fixture has a mismatched physical header for object %d", number)
				}
			}
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			if !doc.Facts.XRefChainComplete || doc.Facts.RevisionsSeen == nil || *doc.Facts.RevisionsSeen != 1 {
				t.Fatalf("expected a complete single-section walk: %+v", doc.Facts)
			}
			r := doc.Facts.Recovery
			if r.RepairOffset != 0 || r.DiscardRecords != 0 || r.SaturatedSources != 0 || r.SaturatedTrailerKeys != 0 {
				t.Fatalf("pinned fork now exposes a recovery signal: %+v", r)
			}
			if !doc.reader.cpu.ValidationReport().Empty() {
				t.Fatal("pinned fork now exposes a repair notice; reassess the recovery proof")
			}
			if r.NoRepairReadVerified || doc.Provenance.RevisionLineageKnown {
				t.Fatal("unknown recovery or lineage was promoted to a certificate")
			}
			if tc.name != "stream_length_repaired" && !doc.Facts.RevisionChainPhysicallyVerified {
				t.Fatalf("declared xref/header proof failed: %s", doc.Facts.RevisionChainReason)
			}
			sd, ok := doc.reader.cpu.Table[4].Object.(types.StreamDict)
			if !ok || sd.StreamLength == nil || *sd.StreamLength != int64(tc.wantLength) || sd.Dict.IntEntry("Length") == nil || *sd.Dict.IntEntry("Length") != tc.wantLength {
				t.Fatalf("unexpected parsed stream length for %s", tc.name)
			}
			if tc.name == "stream_length_repaired" && !bytes.Contains(data, []byte("<< /Length 0 >>")) {
				t.Fatal("fixture no longer demonstrates a physical-to-parsed length repair")
			}
			_, hasPhysicalHead := entries[0]
			head := doc.reader.cpu.Table[0]
			if hasPhysicalHead == tc.omitHead || head == nil || !head.Free || head.Generation == nil || *head.Generation != 65535 {
				t.Fatal("fixture no longer demonstrates free-head synthesis and its control")
			}
		})
	}
}

// The fixture has one classic xref section, exact in-use offsets and no Prev or
// XRefStm links. Its optional xref defect is omission of the free-list head.
func recoveryProofFixture(stream string, omitHead bool) []byte {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R >>",
		stream,
	})
	if omitHead {
		// Object and xref offsets precede the edit and therefore stay exact.
		data = bytes.Replace(data, []byte("xref\n0 5\n0000000000 65535 f \n"), []byte("xref\n1 4\n"), 1)
	}
	return data
}
