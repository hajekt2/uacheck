package pdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestLinearizedRevisionAccounting(t *testing.T) {
	for _, streams := range []bool{false, true} {
		t.Run(fmt.Sprint(streams), func(t *testing.T) {
			data := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, streams)
			for updates := 0; updates < 3; updates++ {
				doc, err := Read(t.Context(), data)
				if err != nil {
					t.Fatal(err)
				}
				f := doc.Facts
				if !f.Linearized || f.Linearization == nil || f.XRefSectionsSeen != updates+2 || !f.XRefChainComplete {
					t.Fatalf("updates %d: %+v", updates, f)
				}
				if updates > 0 && (f.RevisionsSeen != nil || f.Linearization.Consistent || f.Linearization.Reason != "linearization_length_mismatch") {
					t.Fatalf("appended file admitted: %+v", f)
				}
				if updates == 0 && (!f.Linearization.Consistent || f.RevisionsSeen == nil || *f.RevisionsSeen != 1 || !f.Linearization.Hints[0].Present) {
					t.Fatalf("updates %d: %+v, evidence %+v", updates, f, f.Linearization)
				}
				// Differential syntax check against the pinned parser. Its section
				// traversal is independent of the product's revision counter.
				cpu, err := api.ReadContext(t.Context(), bytes.NewReader(data), model.NewDefaultConfiguration())
				if err != nil || cpu.Root.ObjectNumber.Value() != 4 || !cpu.Read.Linearized {
					t.Fatalf("pdfcpu disagreement: %v", err)
				}
				data = pdftest.LinearizedTitleV2Update(data)
			}
		})
	}
}

func TestInconsistentLinearizationRefusesRevisionCount(t *testing.T) {
	base := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, false)
	doc, err := Read(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	e := doc.Facts.Linearization
	for _, tc := range []struct{ name, old, new string }{
		{"version", "/Linearized 1", "/Linearized 2"},
		{"length too short", fmt.Sprintf("/L %010d", len(base)), "/L 0000000010"},
		{"length too long", fmt.Sprintf("/L %010d", len(base)), "/L 9999999999"},
		{"T points to xref", fmt.Sprintf("/T %010d", e.MainEntryOffset), fmt.Sprintf("/T %010d", e.MainXRef)},
		{"main previous cycle", "/Size 3", "/Size 3 /Prev 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Replace(base, []byte(tc.old), []byte(tc.new), 1)
			// Test physical fact observation separately when the dependency
			// rejects the malformed file before it can return any document.
			w := *doc.reader
			w.ctx = t.Context()
			w.checkInput = data
			w.nodes = 0
			f, err := w.effectiveFacts()
			if err != nil || f.RevisionsSeen != nil || f.Linearization != nil && f.Linearization.Consistent {
				t.Fatalf("inconsistent structure admitted: %+v, %v", f, err)
			}
		})
	}
}

// TestLinearizedNullLinksAreAbsent keeps the revision count of a file whose last or
// supplemental section writes null for the sections that it does not have.
func TestLinearizedNullLinksAreAbsent(t *testing.T) {
	const links = " /Prev null /XRefStm null"
	data := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, false)
	length := len(data)
	data = bytes.Replace(data, []byte("/Size 3"), []byte("/Size 3"+links), 1)
	data = bytes.Replace(data, fmt.Appendf(nil, "/L %010d", length), fmt.Appendf(nil, "/L %010d", len(data)), 1)
	hybrid := pdftest.LinearizedHybridTitleV2("<< /Title (Annual report) >>")
	spare := []byte("/Index [6 1]           ")
	if bytes.Count(hybrid, spare) != 1 {
		t.Fatal("the supplemental section has no spare spaces")
	}
	hybrid = bytes.Replace(hybrid, spare, []byte("/Index [6 1] /Prev null"), 1)
	for _, test := range []struct {
		name     string
		data     []byte
		sections int
	}{{"last section", data, 2}, {"supplemental section", hybrid, 3}} {
		t.Run(test.name, func(t *testing.T) {
			doc, err := Read(t.Context(), test.data)
			if err != nil {
				t.Fatal(err)
			}
			f := doc.Facts
			if !f.XRefChainComplete || f.XRefSectionsSeen != test.sections || f.RevisionsSeen == nil || *f.RevisionsSeen != 1 || !f.Linearization.Consistent {
				t.Fatalf("facts %+v, evidence %+v", f, f.Linearization)
			}
		})
	}
}

func TestLinearizedOffsetAndHintVariants(t *testing.T) {
	for _, streams := range []bool{false, true} {
		base := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, streams)
		doc, err := Read(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		e := doc.Facts.Linearization
		for _, delta := range []int64{-1, 0, 1} {
			t.Run(fmt.Sprintf("stream=%t Tdelta=%d", streams, delta), func(t *testing.T) {
				data := bytes.Replace(base, fmt.Appendf(nil, "/T %010d", e.MainEntryOffset), fmt.Appendf(nil, "/T %010d", e.MainEntryOffset+delta), 1)
				w := *doc.reader
				w.ctx, w.checkInput, w.nodes = t.Context(), data, 0
				facts, err := w.effectiveFacts()
				// Classic T names the whitespace byte before entry zero.
				// Stream T names the exact physical object header.
				want := delta == 0
				if err != nil || (facts.RevisionsSeen != nil) != want {
					t.Fatalf("facts %+v, evidence %+v, %v", facts, facts.Linearization, err)
				}
			})
		}
	}
}

func TestLinearizedHybridCountsSupplementOnce(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.LinearizedHybridTitleV2("<< /Title (Annual report) >>"))
	if err != nil {
		t.Fatal(err)
	}
	f := doc.Facts
	if f.XRefKind != "hybrid" || f.XRefSectionsSeen != 3 || f.RevisionsSeen == nil || *f.RevisionsSeen != 1 || f.Linearization == nil || !f.Linearization.Consistent {
		t.Fatalf("facts %+v, evidence %+v", f, f.Linearization)
	}
}

func TestLinearizationRejectsUnlinkedSections(t *testing.T) {
	base := pdftest.LinearizedHybridTitleV2("<< /Title (Annual report) >>")
	// Removing the link leaves a real, physically reached XRef stream that
	// must not disappear from the section-count proof.
	unlinkedStream := bytes.Replace(base, []byte("/XRefStm"), []byte("/Ignored"), 1)
	doc, err := Read(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	unlinkedTable := fmt.Appendf(bytes.Clone(base), "xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 1 >>\nstartxref\n%d\n%%%%EOF\n", doc.Facts.Linearization.FirstPageXRef)
	unlinkedTable = bytes.Replace(unlinkedTable, fmt.Appendf(nil, "/L %010d", len(base)), fmt.Appendf(nil, "/L %010d", len(unlinkedTable)), 1)
	for _, data := range [][]byte{unlinkedStream, unlinkedTable} {
		got, err := Read(t.Context(), data)
		if err != nil || got.Facts.RevisionsSeen != nil || got.Facts.Linearization == nil || got.Facts.Linearization.Reason != "linearization_physical_layout_invalid" {
			t.Fatalf("unlinked section escaped identity check: %+v %v", got, err)
		}
	}
}

func TestLinearizedOverflowHints(t *testing.T) {
	base := pdftest.LinearizedOverflowTitleV2("<< /Title (Annual report) >>")
	doc, err := Read(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	f := doc.Facts
	if f.RevisionsSeen == nil || *f.RevisionsSeen != 1 || f.Linearization == nil || !f.Linearization.Consistent || len(f.Linearization.Hints) != 2 || !f.Linearization.Hints[1].Present {
		t.Fatalf("facts %+v, evidence %+v", f, f.Linearization)
	}
	second := f.Linearization.Hints[1]
	data := bytes.Replace(base, fmt.Appendf(nil, "%010d %010d]", second.Offset, second.Length), fmt.Appendf(nil, "%010d %010d]", f.Linearization.Hints[0].Offset, second.Length), 1)
	w := *doc.reader
	w.ctx, w.checkInput, w.nodes = t.Context(), data, 0
	f, err = w.effectiveFacts()
	if err != nil || f.RevisionsSeen == nil || *f.RevisionsSeen != 1 {
		t.Fatalf("overlapping hints changed revision identity: %+v %v", f, err)
	}
}

func TestLinearizationLayoutDiagnostics(t *testing.T) {
	base := pdftest.LinearizedHybridTitleV2("<< /Title (Annual report) >>")
	doc, err := Read(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	e := doc.Facts.Linearization
	h := fmt.Sprintf("/H [%010d %010d]", e.Hints[0].Offset, e.Hints[0].Length)
	for _, tc := range []struct {
		name, key, old, replacement string
		present, plausible          bool
	}{
		{"H absent", "H", "/H", "/X", false, false},
		{"H wrong type", "H", h, "/H /Bogus", true, false},
		{"H malformed shape", "H", h, "/H [0]", true, false},
		{"H names xref", "H", fmt.Sprintf("/H [%010d %010d]", e.Hints[0].Offset, e.Hints[0].Length), fmt.Sprintf("/H [%010d %010d]", bytes.Index(base, []byte("6 0 obj")), 99), true, false},
		{"E absent", "E", "/E", "/X", false, false},
		{"E inside xref", "E", fmt.Sprintf("/E %010d", e.FirstPageEnd), fmt.Sprintf("/E %010d", e.FirstPageXRef+1), true, false},
		{"E spanning", "E", fmt.Sprintf("/E %010d", e.FirstPageEnd), fmt.Sprintf("/E %010d", e.MainXRef-1), true, true},
		{"N differs", "N", "/N 1", "/N 9", true, false},
		{"O differs", "O", "/O 5", "/O 4", true, false},
		{"P absent", "P", "/N 1", "/N 1", false, false},
		{"P outside pages", "P", "/N 1", "/P 2", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replacement := tc.replacement + strings.Repeat(" ", len(tc.old)-len(tc.replacement))
			data := bytes.Replace(base, []byte(tc.old), []byte(replacement), 1)
			// Observe facts independently: pdfcpu may reject missing/wrong-type H
			// before returning a document. That is separate from this counter.
			w := *doc.reader
			w.ctx, w.checkInput, w.nodes = t.Context(), data, 0
			facts, err := w.effectiveFacts()
			if err != nil || facts.RevisionsSeen == nil || *facts.RevisionsSeen != 1 || !facts.Linearization.Consistent {
				t.Fatalf("diagnostic affected admission: %+v %v", facts, err)
			}
			fact := facts.Linearization.LayoutParameters[tc.key]
			if fact.Present != tc.present || fact.Plausible != tc.plausible || fact.Present && fact.Value == "" {
				t.Fatalf("diagnostic: %+v", fact)
			}
		})
	}
}

func TestSingleObjectUpdateCallerPermitsIDOmission(t *testing.T) {
	info := "<< /Title (Annual report) >>"
	base := pdftest.TitleV2(&info, nil)
	base = bytes.Replace(base, []byte("/Info 4 0 R >>"), []byte("/Info 4 0 R /ID [<0011> <2233>] >>"), 1)
	doc, err := Read(t.Context(), pdftest.TitleV2Update(base, 4, "<< /Title (report.pdf) >>"))
	if err != nil {
		t.Fatal(err)
	}
	for _, omissions := range [][]string{nil, {"ID"}} {
		previous, err := doc.SingleObjectUpdate(t.Context(), []UpdateAllowance{{Ref: Ref{Object: 4}, Keys: []string{"Title"}}}, omissions)
		if err != nil || (previous != nil) != (len(omissions) == 1) {
			t.Fatalf("omissions %v, previous %v, %v", omissions, previous != nil, err)
		}
	}
}

// Revision identity requires exact L/T and xref section offsets. Other layout
// parameters are only diagnostic.
func TestLinearizationParameterPhysicalLayout(t *testing.T) {
	for _, streams := range []bool{false, true} {
		base := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, streams)
		doc, err := Read(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		e := doc.Facts.Linearization
		set := func(key string, old, value int64) []byte {
			return bytes.Replace(base, fmt.Appendf(nil, "/%s %010d", key, old), fmt.Appendf(nil, "/%s %010d", key, value), 1)
		}
		for _, tc := range []struct {
			name, reason string
			data         []byte
		}{
			{"short L", "linearization_length_mismatch", set("L", int64(len(base)), int64(len(base)-1))},
			{"long L", "linearization_length_mismatch", set("L", int64(len(base)), int64(len(base)+1))},
			{"short L wrong N", "linearization_length_mismatch", bytes.Replace(set("L", int64(len(base)), int64(len(base)-1)), []byte("/N 1"), []byte("/N 9"), 1)},
			{"short L wrong O", "linearization_length_mismatch", bytes.Replace(set("L", int64(len(base)), int64(len(base)-1)), []byte("/O 5"), []byte("/O 4"), 1)},
			{"wrong N", "", bytes.Replace(base, []byte("/N 1"), []byte("/N 9"), 1)},
			{"wrong O", "", bytes.Replace(base, []byte("/O 5"), []byte("/O 4"), 1)},
			{"E inside xref", "", set("E", e.FirstPageEnd, e.FirstPageXRef+1)},
			{"E inside hint", "", set("E", e.FirstPageEnd, e.Hints[0].Offset+45)},
			{"E inside page", "", set("E", e.FirstPageEnd, int64(bytes.Index(base, []byte("5 0 obj"))+5))},
			{"E before page", "", set("E", e.FirstPageEnd, int64(bytes.Index(base, []byte("5 0 obj"))))},
			{"T preceding byte", "linearization_main_entry_invalid", set("T", e.MainEntryOffset, e.MainEntryOffset-1)},
			{"T following byte", "linearization_main_entry_invalid", set("T", e.MainEntryOffset, e.MainEntryOffset+1)},
			{"H preceding newline", "", bytes.Replace(base, fmt.Appendf(nil, "/H [%010d", e.Hints[0].Offset), fmt.Appendf(nil, "/H [%010d", e.Hints[0].Offset-1), 1)},
			{"H missing endobj", "", bytes.Replace(base, fmt.Appendf(nil, "%010d]", e.Hints[0].Length), fmt.Appendf(nil, "%010d]", e.Hints[0].Length-5), 1)},
			{"H overlaps next object", "", bytes.Replace(base, fmt.Appendf(nil, "%010d]", e.Hints[0].Length), fmt.Appendf(nil, "%010d]", e.Hints[0].Length+1), 1)},
		} {
			t.Run(fmt.Sprintf("stream=%t/%s", streams, tc.name), func(t *testing.T) {
				if bytes.Equal(tc.data, base) {
					t.Fatal("fixture mutation did not apply")
				}
				got, err := Read(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				f := got.Facts
				if (f.RevisionsSeen != nil) != (tc.reason == "") || f.Linearization == nil || f.Linearization.Consistent != (tc.reason == "") || f.Linearization.Reason != tc.reason {
					t.Fatalf("facts %+v, evidence %+v; want %s", f, f.Linearization, tc.reason)
				}
			})
		}
	}
}

func TestLinearizationHintPayloadCannotSupplyObject(t *testing.T) {
	for _, streams := range []bool{false, true} {
		// Include endstream/endobj markers as well as an entire fake object.
		// A delimiter scan would mistake these opaque bytes for real syntax.
		payload := "9 0 obj\n<< /Length 3 /S 0 >>\nstream\nabc\nendstream\nendobj\n"
		base := pdftest.LinearizedHintTitleV2("<< /Title (Annual report) >>", streams, payload, false)
		doc, err := Read(t.Context(), base)
		if err != nil || doc.Facts.Linearization == nil || !doc.Facts.Linearization.Consistent {
			t.Fatalf("opaque payload refused: %v", err)
		}
		hint := doc.Facts.Linearization.Hints[0]
		spoof := bytes.Index(base, []byte(payload))
		data := bytes.Replace(base, fmt.Appendf(nil, "/H [%010d %010d]", hint.Offset, hint.Length), fmt.Appendf(nil, "/H [%010d %010d]", spoof, len(payload)), 1)
		got, err := Read(t.Context(), data)
		if err != nil || got.Facts.RevisionsSeen == nil || !got.Facts.Linearization.Consistent || got.Facts.Linearization.Hints[0].Present {
			t.Fatalf("payload incorrectly affected revision identity: %+v %v", got, err)
		}
	}
}

func TestLinearizationHintIndirectLength(t *testing.T) {
	for _, streams := range []bool{false, true} {
		base := pdftest.LinearizedHintTitleV2("<< /Title (Annual report) >>", streams, "abc", true)
		doc, err := Read(t.Context(), base)
		if err != nil || doc.Facts.Linearization == nil || !doc.Facts.Linearization.Consistent {
			t.Fatalf("adjacent indirect length refused: %v", err)
		}
		hint := doc.Facts.Linearization.Hints[0]
		// The diagnostic extent does not control revision identity.
		data := bytes.Replace(base, fmt.Appendf(nil, "%010d]", hint.Length), fmt.Appendf(nil, "%010d]", bytes.Index(base[hint.Offset:], []byte("6 0 obj"))), 1)
		got, err := Read(t.Context(), data)
		if err != nil || got.Facts.RevisionsSeen == nil || !got.Facts.Linearization.Consistent {
			t.Fatalf("hint extent affected revision identity: %+v %v", got, err)
		}
	}
}

func TestLinearizationStreamPhysicalExtent(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.TitleV2(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, data string
		valid      bool
	}{
		{"direct", "7 0 obj\n<< /Length 3 /S 0 >>\nstream\nabc\nendstream\nendobj\n", true},
		{"CRLF", "7 0 obj\n<< /Length 3 >>\nstream\r\nabc\nendstream\nendobj\n", true},
		{"wrong length", "7 0 obj\n<< /Length 2 >>\nstream\nabc\nendstream\nendobj\n", false},
		{"negative length", "7 0 obj\n<< /Length -1 >>\nstream\nabc\nendstream\nendobj\n", false},
		{"length overflow", "7 0 obj\n<< /Length 9223372036854775807 >>\nstream\nabc\nendstream\nendobj\n", false},
		{"missing EOL", "7 0 obj\n<< /Length 3 >>\nstream abc\nendstream\nendobj\n", false},
		{"no stream", "7 0 obj\n<< /Length 3 >>\nabc\nendstream\nendobj\n", false},
		{"truncated", "7 0 obj\n<< /Length 3 >>\nstream\nabc\nendstream\n", false},
		{"leading space", "\n7 0 obj\n<< /Length 3 >>\nstream\nabc\nendstream\nendobj\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := *doc.reader
			w.ctx, w.checkInput = t.Context(), []byte(tc.data)
			o, ok := w.linearizationObjectAt(0)
			if ok != tc.valid || ok && !o.stream {
				t.Fatalf("physical object %+v, valid %t, want %t", o, ok, tc.valid)
			}
		})
	}
}

func TestLinearizationIndexedPayloadSpoof(t *testing.T) {
	for _, streams := range []bool{false, true} {
		payload := "7 0 obj\n<< /Length 3 /S 0 >>\nstream\nabc\nendstream\nendobj\n"
		base := pdftest.LinearizedHintTitleV2("<< /Title (Annual report) >>", streams, payload, false)
		doc, err := Read(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		hint := doc.Facts.Linearization.Hints[0]
		fakeOffset := int64(bytes.Index(base, []byte(payload)))
		var old, forged []byte
		if streams {
			a, b := [7]byte{1}, [7]byte{1}
			binary.BigEndian.PutUint32(a[1:5], uint32(hint.Offset))
			binary.BigEndian.PutUint32(b[1:5], uint32(fakeOffset))
			old, forged = a[:], b[:]
		} else {
			old, forged = fmt.Appendf(nil, "%010d 00000 n", hint.Offset), fmt.Appendf(nil, "%010d 00000 n", fakeOffset)
		}
		if bytes.Count(base, old) != 1 {
			t.Fatal("xref target not unique")
		}
		for _, moveHint := range []bool{false, true} {
			data := bytes.Replace(base, old, forged, 1)
			if moveHint {
				data = bytes.Replace(data, fmt.Appendf(nil, "/H [%010d %010d]", hint.Offset, hint.Length), fmt.Appendf(nil, "/H [%010d %010d]", fakeOffset, len(payload)), 1)
			}
			got, err := Read(t.Context(), data)
			if err != nil || got.Facts.RevisionsSeen == nil || !got.Facts.Linearization.Consistent {
				t.Fatalf("unused hint xref affected revision identity: streams=%t moveHint=%t, %+v %v", streams, moveHint, got, err)
			}
		}
	}
}

func TestLinearizationInlineClassicTrailers(t *testing.T) {
	base := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, false)
	data := bytes.ReplaceAll(base, []byte("trailer\n"), []byte("trailer "))
	doc, err := Read(t.Context(), data)
	if err != nil || doc.Facts.RevisionsSeen == nil || *doc.Facts.RevisionsSeen != 1 || !doc.Facts.Linearization.Consistent {
		t.Fatalf("inline classic trailer refused: %+v %v", doc, err)
	}
}

func TestLinearizationAppendedUpdateCannotMasqueradeAsSingleRevision(t *testing.T) {
	for _, streams := range []bool{false, true} {
		base := pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, streams)
		updated := pdftest.LinearizedTitleV2Update(base)
		for _, rewriteLength := range []bool{false, true} {
			data := updated
			if rewriteLength {
				data = bytes.Replace(data, fmt.Appendf(nil, "/L %010d", len(base)), fmt.Appendf(nil, "/L %010d", len(updated)), 1)
			}
			doc, err := Read(t.Context(), data)
			if err != nil || doc.Facts.RevisionsSeen != nil || doc.Facts.Linearization == nil || doc.Facts.Linearization.Consistent {
				t.Fatalf("appended file admitted: streams=%t rewritten L=%t %+v %v", streams, rewriteLength, doc, err)
			}
		}
	}
}
