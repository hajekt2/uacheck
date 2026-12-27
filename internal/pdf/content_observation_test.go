package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func observationRead(t *testing.T, objects []string, trailer string) *Document {
	t.Helper()
	data := pdftest.Serialize(objects)
	if trailer != "" {
		data = bytes.Replace(data, []byte("/Root 1 0 R"), []byte("/Root 1 0 R "+trailer), 1)
	}
	d, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.ObserveContent(t.Context()); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestContentObservationOrderedTypedOperators(t *testing.T) {
	text := "q 1 0 0 1 2.5 -3 cm 0 0 m 10 20 l S BT /F1 12.5 Tf 2 3 Td [(A\\000B) -12 <43>] TJ (D) Tj (E) ' 1 2 (F) \" ET Q BX true null /X 2 Unknown EX"
	d := observationRead(t, contentObjects(text), "/ID [<0001ff> (\\000\\001\\377)]")
	f := d.ContentObservation
	if !f.Complete || !f.SourcesComplete || !f.OperatorsComplete || !f.Certificate {
		t.Fatalf("%+v, %v", f, d.Content.Diagnostics)
	}
	trace := d.Content.Contexts[0].Operators
	expected := []string{"q", "cm", "m", "l", "S", "BT", "Tf", "Td", "TJ", "Tj", "'", "\"", "ET", "Q", "BX", "Unknown", "EX"}
	got := []string{}
	for _, op := range trace.Operators {
		got = append(got, op.Operator)
		if op.Start.Stream.Object != 4 || op.End.Stream.Object != 4 || op.End.Offset <= op.Start.Offset {
			t.Fatal(op)
		}
	}
	if !trace.Complete || !reflect.DeepEqual(got, expected) {
		t.Fatal(got, trace.Complete)
	}
	cm := trace.Operators[1].Operands
	if len(cm) != 6 {
		t.Fatal("cm operands missing", cm)
	}
	if cm[0].Kind != "integer" || *cm[0].Integer != 1 || cm[4].Kind != "real" || *cm[4].Real != 2.5 {
		t.Fatal(cm)
	}
	tj := trace.Operators[8].Operands[0]
	if tj.Kind != "array" || len(tj.Array) != 3 || !bytes.Equal(tj.Array[0].Bytes, []byte{'A', 0, 'B'}) || *tj.Array[1].Integer != -12 || string(tj.Array[2].Bytes) != "C" {
		t.Fatal(tj)
	}
	unknown := trace.Operators[15]
	if unknown.Known || len(unknown.Operands) != 4 || unknown.Operands[0].Boolean == nil || !*unknown.Operands[0].Boolean || unknown.Operands[1].Kind != "null" {
		t.Fatal(unknown)
	}
	tr := f.Trailers[0]
	if !tr.Selected || !tr.PhysicallyVerified || tr.Equal == nil || !*tr.Equal || !bytes.Equal(tr.ID.Value.Array[0].Bytes, []byte{0, 1, 255}) {
		t.Fatal(tr)
	}
	// Compare selected dictionary syntax with the pinned parser's graph.
	cat, err := d.reader.cpu.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Objects[0].Slot.Value.Entries) != len(cat) {
		t.Fatal("catalog key inventory differs")
	}
}

func TestContentObservationIDStates(t *testing.T) {
	cases := []struct {
		raw, state string
		equal      *bool
	}{
		{"", "absent", nil}, {"/ID null", "null", nil}, {"/ID 4", "wrong_type", nil},
		{"/ID [(a) (b)]", "present", new(false)}, {"/ID [() <>]", "present", new(true)},
		{"/ID [(a) null]", "present", nil},
	}
	for _, tt := range cases {
		t.Run(tt.raw, func(t *testing.T) {
			d := observationRead(t, contentObjects(""), tt.raw)
			tr := d.ContentObservation.Trailers[0]
			if tr.ID.State != tt.state || !reflect.DeepEqual(tr.Equal, tt.equal) {
				t.Fatalf("%+v", tr)
			}
		})
	}
}

func TestContentObservationCompleteSourcesAndLang(t *testing.T) {
	for _, tt := range []struct{ raw, state string }{{"", "absent"}, {"/Lang null", "null"}, {"/Lang false", "wrong_type"}, {"/Lang ()", "present"}, {"/Lang <FEFF0065006E>", "present"}} {
		t.Run(tt.state+tt.raw, func(t *testing.T) {
			o := contentObjects("")
			o[0] = strings.Replace(o[0], "/Type /Catalog", "/Type /Catalog "+tt.raw+" /Hidden << /Empty null /Bool false /Real 0.0 /Name /A#23B /Ref 9 0 R >>", 1)
			o = append(o, "<< /Unreachable << /Lang (nb) /More [null false 0 0.0 () /Name] >> >>")
			d := observationRead(t, o, "")
			f := d.ContentObservation
			if f.CatalogLang.State != tt.state || len(f.Objects) != 9 || !f.Objects[8].Complete {
				t.Fatal(f.CatalogLang, len(f.Objects))
			}
			cat := f.Objects[0].Slot.Value
			var hidden *GraphValue
			for _, entry := range cat.Entries {
				if string(entry.Name) == "Hidden" {
					v := entry.Value
					hidden = &v
				}
			}
			if hidden == nil || len(hidden.Entries) != 5 || hidden.Entries[0].Value.Boolean == nil {
				t.Fatal(hidden)
			}
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(raw, []byte(`"kind":"null"`)) || !bytes.Contains(raw, []byte(`"kind":"real","real":0`)) {
				t.Fatal("typed empty/zero values lost")
			}
		})
	}
}

func TestContentObservationLimitsAndCancellation(t *testing.T) {
	d := observationRead(t, contentObjects("q Q BT (a) Tj ET"), "")
	for _, limits := range []ContentLimits{
		{Depth: 64, Events: 1, Work: 100000, Bytes: 64 << 20},
		{Depth: 64, Events: 10000, Work: 12, Bytes: 64 << 20},
		{Depth: 64, Events: 10000, Work: 100000, Bytes: 1},
	} {
		c, err := d.contentSyntax(t.Context(), d.Structure, limits, contentTraceFull, nil)
		if err != nil {
			t.Fatal(err)
		}
		f, err := d.ContentSources(t.Context(), c, GraphLimits{Depth: 64, Nodes: 10000, Work: 100000})
		if err != nil {
			t.Fatal(err)
		}
		if f.OperatorsComplete || f.Complete {
			t.Fatal("partial operator inventory certified", limits, c.Diagnostics)
		}
	}
	f, err := d.ContentSources(t.Context(), d.Content, GraphLimits{Depth: 64, Nodes: 1, Work: 100000})
	if err != nil {
		t.Fatal(err)
	}
	if f.SourcesComplete || f.Complete || len(f.Objects) != 1 {
		t.Fatal(f)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = d.ObserveContent(ctx); err != context.Canceled {
		t.Fatal(err)
	}
	//lint:ignore SA1012 Verify the public accessor refuses a nil context.
	if _, err = d.ContentSources(nil, nil, GraphLimits{}); err == nil {
		t.Fatal("nil context accepted")
	}
	if _, err = d.ContentSources(t.Context(), nil, GraphLimits{}); err == nil {
		t.Fatal("invalid limits accepted")
	}
}

func TestContentObservationInlineAndPartial(t *testing.T) {
	d := observationRead(t, contentObjects("q BI /W 1 /H 1 /BPC 8 /CS /G ID x EI Q"), "")
	op := d.Content.Contexts[0].Operators.Operators[1]
	if !d.ContentObservation.OperatorsComplete || op.InlineDictionary == nil || len(op.InlineDictionary.Entries) != 4 || string(op.InlineData) != "x" {
		t.Fatal(op, d.Content.Diagnostics)
	}
	for _, text := range []string{"BT (x) Tj", "q 1 w Unknown", "/P << /MCID 0 /MCID 1 >> BDC", "BT [true] TJ ET", "1 2", "BI /W 1 ID x EI", "BX \xff EX"} {
		d := observationRead(t, contentObjects(text), "")
		if d.ContentObservation.OperatorsComplete {
			t.Fatal("malformed trace complete", text)
		}
	}
}

func TestContentObservationUnrequestedAndCertificateRefresh(t *testing.T) {
	d, err := ReadStructure(t.Context(), pdftest.Serialize(contentObjects("q Q")))
	if err != nil {
		t.Fatal(err)
	}
	if d.ContentObservation != nil || d.Content.Schema != "" || d.Content.Contexts[0].Operators != nil || d.Facts.Recovery.NoRepairReadAttempted {
		t.Fatal("ordinary read requested new facts")
	}
	if err = d.ObserveContent(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !d.Facts.Recovery.NoRepairReadVerified || d.Content.Schema != "content-2" || d.Content.Contexts[0].Operators == nil {
		t.Fatal(d.Facts.Recovery)
	}
}

func TestContentObservationStorageAndSelectedTrailer(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		data, err := pdftest.ObjectStream(compressed)
		if err != nil {
			t.Fatal(err)
		}
		d, err := Read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if err = d.ObserveContent(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !d.ContentObservation.SourcesComplete || !d.ContentObservation.Certificate {
			t.Fatal(d.ContentObservation.Diagnostics, d.Facts.Recovery)
		}
		found := false
		for _, source := range d.ContentObservation.Objects {
			if source.Source.Stream != nil {
				found = true
				if !source.Complete || source.Slot.References[0].Source.Stream == nil {
					t.Fatal(source)
				}
			}
		}
		if !found {
			t.Fatal("compressed identity missing")
		}
	}
	base := pdftest.Serialize(contentObjects("BT (x) Tj ET"))
	base = bytes.Replace(base, []byte("/Root 1 0 R"), []byte("/Root 1 0 R /ID [(old) (old)]"), 1)
	old, _, err := classicStartXRef(base)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	b.Write(base)
	offset := b.Len()
	fmt.Fprintln(&b, "1 0 obj\n"+contentObjects("")[0]+"\nendobj")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n1 1\n%010d 00000 n \ntrailer\n<< /Size 9 /Root 1 0 R /Prev %d /ID [(new) (other)] >>\nstartxref\n%d\n%%%%EOF\n", offset, old, xref)
	d, err := Read(t.Context(), b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err = d.ObserveContent(t.Context()); err != nil {
		t.Fatal(err)
	}
	ts := d.ContentObservation.Trailers
	if len(ts) != 2 || !ts[0].Selected || ts[1].Selected || ts[0].Offset != int64(xref) || ts[0].Equal == nil || *ts[0].Equal || string(ts[0].ID.Value.Array[0].Bytes) != "new" || ts[1].Equal == nil || !*ts[1].Equal {
		t.Fatal(ts)
	}
	// The same selected object identity must retain the replacement's offset.
	if *d.ContentObservation.Objects[0].Source.Offset != int64(offset) {
		t.Fatal("selected object source lost")
	}
}

func TestContentObservationNestedDuplicateAndUnverified(t *testing.T) {
	// The strict parser accepts a duplicate key (ADR 0008) and keeps the
	// duplicate fact, so the nested duplicate still leaves the source incomplete.
	o := contentObjects("")
	o = append(o, "<< /Hidden << /Same 1 /Same 2 >> >>")
	data := pdftest.Serialize(o)
	d, err := Read(t.Context(), data)
	if err != nil {
		t.Fatalf("strict parser refused a duplicate source: %v", err)
	}
	if err = d.ObserveContent(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d.ContentObservation.SourcesComplete || d.ContentObservation.Objects[8].Complete || !d.ContentObservation.Objects[8].Slot.Value.Entries[0].Value.Duplicate {
		t.Fatal("nested duplicate hidden")
	}
	d, err = Read(t.Context(), pdftest.Serialize(contentObjects("q Q")))
	if err != nil {
		t.Fatal(err)
	}
	d.Facts.RevisionChainPhysicallyVerified = false
	for i := range d.Facts.Revisions {
		d.Facts.Revisions[i].PhysicallyVerified = false
	}
	if err = d.ObserveContent(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := d.ContentObservation
	if f.Complete || f.Certificate || f.SourcesComplete || f.Trailers[0].ID.State != "unverified" || f.Trailers[0].Equal != nil || d.Facts.Recovery.NoRepairReadAttempted {
		t.Fatal(f)
	}
}

func TestContentObservationRepeatedFormsAndSegments(t *testing.T) {
	o := contentObjects("/Fm Do /Fm Do BT")
	o[2] = strings.Replace(o[2], "4 0 R", "[4 0 R 9 0 R]", 1)
	o = append(o, pdftest.Stream("", "/F1 10 Tf [(x) 1 (y)] TJ ET"))
	d := observationRead(t, o, "")
	if !d.ContentObservation.OperatorsComplete || len(d.Content.Contexts) != 3 {
		t.Fatal(d.Content.Diagnostics)
	}
	page := d.Content.Contexts[0].Operators.Operators
	if len(page) != 6 || page[2].Operator != "BT" || page[3].Start.Stream.Object != 9 || page[3].Start.Segment != 1 {
		t.Fatal(page)
	}
	a, b := d.Content.Contexts[1], d.Content.Contexts[2]
	if a.Path == b.Path || *a.Form != *b.Form || a.InvokedAt.Offset == b.InvokedAt.Offset || a.Operators == nil || b.Operators == nil {
		t.Fatal("Form invocation identity lost")
	}
}

func TestContentObservationInvalidOperatorSpelling(t *testing.T) {
	d := observationRead(t, contentObjects("BX \xff EX"), "")
	trace := d.Content.Contexts[0].Operators
	if d.ContentObservation.OperatorsComplete || trace.Complete || !contentDiagnostic(d.Content, "operator_name_invalid") || len(trace.Operators) != 1 || trace.Operators[0].Operator != "BX" {
		t.Fatal("invalid keyword was not an explicit partial prefix", d.Content.Diagnostics, trace)
	}
}
