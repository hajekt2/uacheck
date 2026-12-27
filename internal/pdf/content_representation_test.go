package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestContentXRefStreamsCompressedPropertiesAndHybrid(t *testing.T) {
	o := contentObjects("/P /P0 BDC BT (x) Tj ET EMC")
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	original := pdftest.Serialize(o)
	for _, compressed := range []bool{false, true} {
		conf := model.NewStatelessConfiguration()
		conf.ValidationMode = model.ValidationStrict
		conf.WriteXRefStream, conf.WriteObjectStream = true, compressed
		cpu, err := api.ReadContext(t.Context(), bytes.NewReader(original), conf)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := api.WriteContext(t.Context(), cpu, &out); err != nil {
			t.Fatal(err)
		}
		d, err := ReadStructure(t.Context(), out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if !d.Content.Complete || len(d.Content.Contexts[0].Marked) != 1 || d.Facts.XRefKind != "stream" || d.Facts.ObjectStreamsUsed != compressed {
			t.Fatal(d.Content.Diagnostics, d.Facts.XRefKind)
		}
		start, token, err := classicStartXRef(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		var hybrid bytes.Buffer
		hybrid.Write(out.Bytes()[:token])
		offset := hybrid.Len()
		hybrid.WriteString("xref\n0 1\n0000000000 65535 f \n")
		size := 0
		for _, s := range d.Objects {
			if s.Object >= size {
				size = s.Object + 1
			}
			if s.Free || s.Stream != nil || s.Offset == nil || s.Generation == nil {
				continue
			}
			fmt.Fprintf(&hybrid, "%d 1\n%010d %05d n \n", s.Object, *s.Offset, *s.Generation)
		}
		fmt.Fprintf(&hybrid, "trailer\n<< /Size %d /Root %d %d R /XRefStm %d >>\nstartxref\n%d\n%%%%EOF\n", size, d.CatalogRef.Object, d.CatalogRef.Generation, start, offset)
		d, err = ReadStructure(t.Context(), hybrid.Bytes())
		if err != nil || !d.Content.Complete || d.Facts.XRefKind != "hybrid" {
			t.Fatal(err, d.Content.Diagnostics)
		}
	}
}

func TestContentSelectedIncrementalStreamOffset(t *testing.T) {
	o := contentObjects("/P /P0 BDC EMC")
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	old := pdftest.Serialize(o)
	previous, _, err := classicStartXRef(old)
	if err != nil {
		t.Fatal(err)
	}
	var update bytes.Buffer
	update.Write(old)
	offset := update.Len()
	fmt.Fprintf(&update, "4 0 obj\n%s\nendobj\n", pdftest.Stream("", "BT (new) Tj ET /P /P0 BDC EMC"))
	xref := update.Len()
	fmt.Fprintf(&update, "xref\n4 1\n%010d 00000 n \ntrailer\n<< /Size 9 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", offset, previous, xref)
	d, err := ReadStructure(t.Context(), update.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	c := d.Content.Contexts[0]
	if !d.Content.Complete || c.TextOutside != 1 || *c.Streams[0].Slot.References[0].Source.Offset != int64(offset) {
		t.Fatal(d.Content)
	}
}

func TestContentPublicAPIGuardsAndCumulativeDecode(t *testing.T) {
	if _, err := (&Document{}).ContentSyntax(context.Background(), nil); err == nil {
		t.Fatal("missing reader accepted")
	}
	d, err := Read(t.Context(), pdftest.Serialize(contentObjects("/Fm Do /Fm Do")))
	if err != nil {
		t.Fatal(err)
	}
	for _, limits := range []ContentLimits{{}, {257, 10, 10, 10}, {1, 100001, 10, 10}, {1, 10, 100001, 10}, {1, 10, 10, 65 << 20}} {
		if _, err = d.ContentSyntaxWithLimits(t.Context(), nil, limits); err == nil {
			t.Fatal(limits)
		}
	}
	//lint:ignore SA1012 Verify the public accessor refuses a nil context.
	if _, err = d.ContentSyntax(nil, nil); err == nil {
		t.Fatal("nil context accepted")
	}
	f, err := d.ContentSyntaxWithLimits(t.Context(), nil, ContentLimits{Depth: 64, Events: 10000, Work: 100000, Bytes: 65})
	if err != nil || f.Parsed {
		t.Fatal("repeated forms bypassed cumulative bytes", f, err)
	}
}
