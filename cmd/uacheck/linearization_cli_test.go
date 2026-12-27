package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
)

// Exercise revision identity through both actual CLI commands. A linearization
// layout diagnostic does not decide whether a file is read.
func TestLinearizationAdmissionCLI(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed")
	}
	binary := buildValidationCLI(t)
	for _, streams := range []bool{false, true} {
		payload := "9 0 obj\n<< /Length 3 /S 0 >>\nstream\nabc\nendstream\nendobj\n"
		base := pdftest.LinearizedHintTitleV2("<< /Title (Annual report) >>", streams, payload, false)
		doc, err := pdf.Read(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		e := doc.Facts.Linearization
		set := func(key string, old, value int64) []byte {
			return bytes.Replace(base, fmt.Appendf(nil, "/%s %010d", key, old), fmt.Appendf(nil, "/%s %010d", key, value), 1)
		}
		short := set("L", int64(len(base)), int64(len(base)-1))
		for _, tc := range []struct {
			name, reason string
			data         []byte
		}{
			{"valid opaque hint", "", base},
			{"H in payload", "", bytes.Replace(base, fmt.Appendf(nil, "/H [%010d %010d]", e.Hints[0].Offset, e.Hints[0].Length), fmt.Appendf(nil, "/H [%010d %010d]", bytes.Index(base, []byte(payload)), len(payload)), 1)},
			{"short L", "linearization_length_mismatch", short},
			{"short L wrong N", "linearization_length_mismatch", bytes.Replace(short, []byte("/N 1"), []byte("/N 9"), 1)},
			{"short L wrong O", "linearization_length_mismatch", bytes.Replace(short, []byte("/O 5"), []byte("/O 4"), 1)},
			{"E in xref", "", set("E", e.FirstPageEnd, e.FirstPageXRef+1)},
			{"E in hint", "", set("E", e.FirstPageEnd, e.Hints[0].Offset+45)},
			{"T preceding byte", "linearization_main_entry_invalid", set("T", e.MainEntryOffset, e.MainEntryOffset-1)},
		} {
			t.Run(fmt.Sprintf("stream=%t/%s", streams, tc.name), func(t *testing.T) {
				t.Parallel()
				assertLinearizationCLI(t, binary, tc.data, tc.reason)
			})
		}
	}
}

func assertLinearizationCLI(t *testing.T, binary string, data []byte, reason string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "case.pdf")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "check", "-format", "json", path).Output()
	if !completedCheck(err) {
		t.Fatal(err)
	}
	if f := decodeReport(t, string(out)); f.Verdict == report.VerdictError {
		t.Fatalf("the file was not checked: %s", out)
	}
	out, err = exec.CommandContext(ctx, binary, "structure", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var structure struct {
		Document struct {
			Facts pdf.EffectiveFacts `json:"facts"`
		} `json:"document"`
	}
	if err := json.Unmarshal(out, &structure); err != nil {
		t.Fatal(err)
	}
	f := structure.Document.Facts
	if f.Linearization == nil || f.Linearization.Reason != reason || f.Linearization.Consistent != (reason == "") || (f.RevisionsSeen != nil) != (reason == "") {
		t.Fatalf("unexpected structure evidence: %s", out)
	}
}

// Both recheck findings are diagnostics. Their updates must still refuse, even
// if a writer rewrites L to the new length instead of retaining the old value.
func TestLinearizationRecheckCLI(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed")
	}
	binary := buildValidationCLI(t)
	for _, layout := range []string{"classic", "stream", "hybrid"} {
		base := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, layout == "stream")
		if layout == "hybrid" {
			base = pdftest.LinearizedHybridTitleV2("<< /Title (Annual report) >>")
		}
		doc, err := pdf.Read(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		e := doc.Facts.Linearization
		cases := map[string][]byte{}
		for _, end := range []int64{e.MainXRef - 1, e.MainXRef} {
			cases[fmt.Sprintf("E spanning %d", end)] = bytes.Replace(base, fmt.Appendf(nil, "/E %010d", e.FirstPageEnd), fmt.Appendf(nil, "/E %010d", end), 1)
		}
		if layout == "hybrid" {
			start := bytes.Index(base, []byte("6 0 obj"))
			end := start + bytes.Index(base[start:], []byte("endobj")) + len("endobj\n")
			cases["H at XRefStm"] = bytes.Replace(base, fmt.Appendf(nil, "/H [%010d %010d]", e.Hints[0].Offset, e.Hints[0].Length), fmt.Appendf(nil, "/H [%010d %010d]", start, end-start), 1)
		}
		for name, data := range cases {
			t.Run(layout+"/"+name, func(t *testing.T) {
				t.Parallel()
				assertLinearizationCLI(t, binary, data, "")
				updated := pdftest.LinearizedTitleV2Update(data)
				assertLinearizationCLI(t, binary, updated, "linearization_length_mismatch")
				updated = bytes.Replace(updated, fmt.Appendf(nil, "/L %010d", len(data)), fmt.Appendf(nil, "/L %010d", len(updated)), 1)
				assertLinearizationCLI(t, binary, updated, "linearization_first_xref_invalid")
			})
		}
	}
}

func TestEscapedXRefNamesCLI(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed")
	}
	binary := buildValidationCLI(t)
	for _, streams := range []bool{false, true} {
		base := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, streams)
		doc, err := pdf.Read(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"/XRef", "/X#52ef", "/#58Ref", "/XRe#66", "/X#2352ef"} {
			t.Run(fmt.Sprintf("stream=%t/%s", streams, kind), func(t *testing.T) {
				t.Parallel()
				data := fmt.Appendf(bytes.Clone(base), "10 0 obj\n<< /Ty#70e %s /Siz#65 1 /#57 [1 4 2] /Inde#78 [0 1] /Lengt#68 7 >>\nstream\n", kind)
				data = append(data, 0, 0, 0, 0, 0, 255, 255)
				data = fmt.Appendf(data, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", doc.Facts.Linearization.FirstPageXRef)
				data = bytes.Replace(data, fmt.Appendf(nil, "/L %010d", len(base)), fmt.Appendf(nil, "/L %010d", len(data)), 1)
				reason := "linearization_physical_layout_invalid"
				if kind == "/X#2352ef" {
					reason = "" // A distinct name is not an extra xref stream.
				}
				assertLinearizationCLI(t, binary, data, reason)
			})
		}
		t.Run(fmt.Sprintf("escaped dictionary stream=%t", streams), func(t *testing.T) {
			t.Parallel()
			assertLinearizationCLI(t, binary, pdftest.LinearizedEscapedNames("<< /Title (Annual report) >>", streams), "")
		})
	}
}
