package pdf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func xrefFixtureObjects() []string {
	return []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Marker /First >>",
	}
}

func readFacts(t *testing.T, data []byte) EffectiveFacts {
	t.Helper()
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatalf("reader refused the fixture: %v", err)
	}
	return doc.Facts
}

func TestXRefEntriesVerified(t *testing.T) {
	base := pdftest.Serialize(xrefFixtureObjects())
	shifted := bytes.Replace(base, fmt.Appendf(nil, "%010d 00000 n", bytes.Index(base, []byte("4 0 obj"))),
		fmt.Appendf(nil, "%010d 00000 n", bytes.Index(base, []byte("4 0 obj"))-1), 1)
	if bytes.Equal(base, shifted) {
		t.Fatal("fixture mutation did not apply")
	}
	for name, tc := range map[string]struct {
		data []byte
		want bool
	}{
		"one section":                       {base, true},
		"wrong offset":                      {shifted, false},
		"replaced object":                   {pdftest.IncrementalUpdate(base, 5, pdftest.UpdateObject{Number: 4, Body: "<< /Marker /Second >>"}), true},
		"freed object":                      {pdftest.IncrementalUpdate(base, 5, pdftest.UpdateObject{Number: 4, Generation: 1, Free: true}), true},
		"new generation":                    {pdftest.IncrementalUpdate(base, 5, pdftest.UpdateObject{Number: 4, Generation: 1, Body: "<< /Marker /Second >>"}), true},
		"object stream":                     {pdftest.CompressedDocument(append(xrefFixtureObjects(), "[4 0 R]"), 1, 2, 3, 4, 5), true},
		"object stream of generation 1":     {pdftest.CompressedDocumentWithContainerGeneration(xrefFixtureObjects()[:3], 1, 1, 2, 3), true},
		"hybrid sections that agree":        {pdftest.HybridDocument(xrefFixtureObjects(), 4, 0, false), true},
		"hybrid sections that do not agree": {pdftest.HybridDocument(xrefFixtureObjects(), 4, 0, true), false},
	} {
		t.Run(name, func(t *testing.T) {
			f := readFacts(t, tc.data)
			if f.XRefEntriesVerified != tc.want || (f.RevisionChainReason == "") != tc.want {
				t.Fatalf("verified = %t with reason %q, want %t", f.XRefEntriesVerified, f.RevisionChainReason, tc.want)
			}
		})
	}
}

// The first-page and main sections of a linearized file are one revision. The
// parameters that identify it can be wrong while every section and entry is verified.
func TestXRefEntriesVerifiedOfALinearizedFile(t *testing.T) {
	for _, streams := range []bool{false, true} {
		base := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, streams)
		if f := readFacts(t, base); !f.XRefEntriesVerified || !f.RevisionChainPhysicallyVerified {
			t.Fatalf("streams=%t: a consistent file is not verified: %q", streams, f.RevisionChainReason)
		}
		short := bytes.Replace(base, fmt.Appendf(nil, "/L %010d", len(base)), fmt.Appendf(nil, "/L %010d", len(base)-1), 1)
		if bytes.Equal(short, base) {
			t.Fatal("fixture mutation did not apply")
		}
		if f := readFacts(t, short); !f.XRefEntriesVerified || f.RevisionChainPhysicallyVerified {
			t.Fatalf("streams=%t: entries verified = %t, revision verified = %t, want only the entries", streams, f.XRefEntriesVerified, f.RevisionChainPhysicallyVerified)
		}
	}
}

func TestXRefEntriesVerifiedIsNotPublished(t *testing.T) {
	published, err := json.Marshal(readFacts(t, pdftest.Serialize(xrefFixtureObjects())))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(published, []byte("XRefEntriesVerified")) {
		t.Fatal("the internal fact reached the published facts")
	}
}
