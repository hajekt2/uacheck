package facts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestRectGeometry(t *testing.T) {
	page := Rect{X0: 0, Y0: 0, X1: 200, Y1: 200}
	body := page.BodyArea()
	if body != (Rect{X0: 0, Y0: 30, X1: 200, Y1: 170}) {
		t.Fatalf("BodyArea = %+v, want [0 30 200 170]", body)
	}
	if !page.Overlaps(Rect{X0: 10, Y0: 10, X1: 20, Y1: 20}) {
		t.Error("interior rect should overlap")
	}
	if !page.Overlaps(Rect{X0: 50, Y0: 50, X1: 50, Y1: 50}) {
		t.Error("zero-area point strictly inside should overlap")
	}
	if page.Overlaps(Rect{X0: 200, Y0: 10, X1: 250, Y1: 20}) {
		t.Error("touching right edge from outside must not overlap")
	}
	if !page.Overlaps(Rect{X0: 190, Y0: 10, X1: 200, Y1: 20}) {
		t.Error("sharing right edge while extending inward should overlap")
	}
	u := (Rect{X0: 10, Y0: 20, X1: 30, Y1: 40}).Union(Rect{X0: 5, Y0: 25, X1: 50, Y1: 35})
	if u != (Rect{X0: 5, Y0: 20, X1: 50, Y1: 40}) {
		t.Fatalf("Union = %+v", u)
	}
}

func openGeoDoc(t *testing.T, data []byte) *Document {
	t.Helper()
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return doc
}

func TestContentGeometryPageBoxesAndCropClipping(t *testing.T) {
	// Inherited MediaBox on /Pages, CropBox extending past MediaBox clipped to MediaBox,
	// and a second page with reversed coordinates and empty intersection.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /CropBox [50 40 300 180] >>",
		"<< /Type /Page /Parent 2 0 R /CropBox [150 150 20 10] >>",
		"<< /Type /Page /Parent 2 0 R /CropBox [300 300 400 400] >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if geo.PageTreeWhy != "" {
		t.Fatalf("unexpected PageTreeWhy: %q", geo.PageTreeWhy)
	}
	if len(geo.Pages) != 3 {
		t.Fatalf("got %d pages, want 3", len(geo.Pages))
	}
	if p1 := geo.Pages[0]; p1.VisibleBox == nil || *p1.VisibleBox != (Rect{X0: 50, Y0: 40, X1: 200, Y1: 180}) {
		t.Errorf("page 1 VisibleBox = %+v (why=%q)", p1.VisibleBox, p1.BoxWhy)
	}
	if p2 := geo.Pages[1]; p2.VisibleBox == nil || *p2.VisibleBox != (Rect{X0: 20, Y0: 10, X1: 150, Y1: 150}) {
		t.Errorf("page 2 VisibleBox = %+v (why=%q)", p2.VisibleBox, p2.BoxWhy)
	}
	if p3 := geo.Pages[2]; p3.VisibleBox != nil || p3.BoxWhy != WhyPageBoxInvalid {
		t.Errorf("page 3 VisibleBox = %+v why=%q, want %q", p3.VisibleBox, p3.BoxWhy, WhyPageBoxInvalid)
	}
}

func TestContentGeometryPageCountMismatch(t *testing.T) {
	// /Count claims 2 pages but /Kids only lists 1 page.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if geo.PageTreeWhy != WhyPageTreeIncomplete {
		t.Fatalf("PageTreeWhy = %q, want %q", geo.PageTreeWhy, WhyPageTreeIncomplete)
	}
}

func TestContentGeometryFormXObjectTransformAndEmptyPaths(t *testing.T) {
	// Page invokes /Fm1 translated by (100, 80) after empty-path sequences (f s, re f h, W n).
	// Inside /Fm1, /Artifact draws text at (0, 0) in form space -> (100, 80) in page space.
	// Also tests /Fm2 self-recursion cycle guard on page 2.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 9 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 8 0 R] /Count 2 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> /XObject << /Fm1 6 0 R >> >> >>",
		pdftest.Stream("", "f s 0 0 10 10 re f h 0 0 200 200 re W n q 1 0 0 1 100 80 cm /Fm1 Do Q /P << /MCID 0 >> BDC BT /F1 12 Tf 10 50 Td [(Hel) -20 (lo)] TJ ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 50] /Matrix [1 0 0 1 10 20] /StructParents 1",
			"/Artifact BMC BT /F1 12 Tf 0 0 Td (FormText) Tj ET EMC"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 50] /Resources << /XObject << /Loop 7 0 R >> >>",
			"/Loop Do"),
		"<< /Type /Page /Parent 2 0 R /Contents 12 0 R /Resources << /XObject << /Loop 7 0 R >> >> >>",
		"<< /Type /StructTreeRoot /K [10 0 R] /ParentTree << /Nums [0 [10 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 9 0 R /Pg 3 0 R /K 0 >>",
		"<< /Type /Annot /Subtype /Link /Rect [10 10 60 30] >>",
		pdftest.Stream("", "/Loop Do"),
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p1 := geo.Pages[0]
	if p1.ContentWhy != "" {
		t.Fatalf("page 1 ContentWhy = %q, want empty (f s / re f h / W n must not abort)", p1.ContentWhy)
	}
	if len(p1.Sequences) != 2 {
		t.Fatalf("page 1 sequences = %d, want 2", len(p1.Sequences))
	}
	formArt := p1.Sequences[0]
	if !formArt.Artifact || formArt.CollectionText != "FormText" || formArt.Stream == nil {
		t.Fatalf("form artifact seq = %+v", formArt)
	}
	// Form matrix (10,20) + outer CTM (100,80) = (110, 100) baseline in page space.
	if formArt.Box == nil || formArt.Box.X0 < 109 || formArt.Box.X0 > 111 || formArt.Box.Y0 < 95 || formArt.Box.Y1 < 108 {
		t.Fatalf("form artifact box = %+v, want near (110, 100)", formArt.Box)
	}
	pSeq := p1.Sequences[1]
	if pSeq.CollectionText != "Hello" || pSeq.Owner == nil || pSeq.Owner.Type != "P" {
		t.Fatalf("P seq text=%q owner=%+v", pSeq.CollectionText, pSeq.Owner)
	}

	// Verify ElementBox helper (reusable by note-referring-link).
	elemBox, why, err := geo.ElementBox(t.Context(), pSeq.Owner, 1)
	if err != nil || why != "" || elemBox == nil || !elemBox.Overlaps(*p1.VisibleBox) {
		t.Fatalf("ElementBox = %+v why=%q err=%v", elemBox, why, err)
	}

	// Page 2 has a self-recursive Form XObject; must record cycle/unread without hanging.
	p2 := geo.Pages[1]
	if p2.ContentWhy == "" {
		t.Fatalf("page 2 with recursive Form XObject should have ContentWhy")
	}
}

func TestContentGeometryParentTreeLinkAncestorAndCycle(t *testing.T) {
	// Custom role /MyLink mapped to /Link via RoleMap; second element has a cyclic /P chain.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "/Span << /MCID 0 >> BDC BT /F1 12 Tf 10 100 Td (https://example.org) Tj ET EMC "+
			"/Span << /MCID 1 >> BDC BT /F1 12 Tf 10 60 Td (https://cycle.example) Tj ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /StructTreeRoot /RoleMap << /MyLink /Link >> /K [7 0 R] /ParentTree << /Nums [0 [8 0 R 9 0 R]] >> >>",
		"<< /Type /StructElem /S /MyLink /P 6 0 R /K [8 0 R] >>",
		"<< /Type /StructElem /S /Span /P 7 0 R /Pg 3 0 R /K 0 >>",
		"<< /Type /StructElem /S /Span /P 10 0 R /Pg 3 0 R /K 1 >>",
		"<< /Type /StructElem /S /P /P 9 0 R >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seqs := geo.Pages[0].Sequences
	if len(seqs) != 2 {
		t.Fatalf("got %d sequences, want 2", len(seqs))
	}
	if seqs[0].OwnerInLink != Present {
		t.Errorf("seq 0 OwnerInLink = %v (why=%q), want Present", seqs[0].OwnerInLink, seqs[0].OwnerLinkWhy)
	}
	if seqs[1].OwnerInLink != Unknown || seqs[1].OwnerLinkWhy != WhyOwnerCycle {
		t.Errorf("seq 1 OwnerInLink = %v (why=%q), want Unknown/%q", seqs[1].OwnerInLink, seqs[1].OwnerLinkWhy, WhyOwnerCycle)
	}
}

func TestContentGeometryCancellationDoesNotPoisonCache(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdftest.Stream("", "/Artifact BMC BT /F1 12 Tf 10 100 Td (Hello) Tj ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	doc := openGeoDoc(t, data)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.ContentGeometry(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}
	if doc.contentGeometry != nil {
		t.Fatal("canceled call poisoned cache")
	}
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatalf("live call after cancel failed: %v", err)
	}
	if geo == nil || len(geo.Pages) != 1 || len(geo.Pages[0].Sequences) != 1 {
		t.Fatalf("unexpected geometry: %+v", geo)
	}
	// Second call returns cached pointer.
	geo2, err := doc.ContentGeometry(t.Context())
	if err != nil || geo2 != geo {
		t.Fatalf("cache was not reused: err=%v same=%v", err, geo2 == geo)
	}
}

func TestContentGeometryElementBoxAnnotationsAndLayoutBBox(t *testing.T) {
	// Element 7 has an annotation OBJR on page 1; element 8 has only Layout /BBox attribute.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
		pdftest.Stream("", ""),
		"<< /Type /Annot /Subtype /Link /Rect [12 24 80 48] >>",
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] >>",
		"<< /Type /StructElem /S /Note /P 6 0 R /Pg 3 0 R /K << /Type /OBJR /Pg 3 0 R /Obj 5 0 R >> >>",
		"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /Alt (Chart) /A << /O /Layout /BBox [10 40 150 140] >> >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	noteBox, why, err := geo.ElementBox(t.Context(), tree.Elements[0], 1)
	if err != nil || why != "" || noteBox == nil || *noteBox != (Rect{X0: 12, Y0: 24, X1: 80, Y1: 48}) {
		t.Fatalf("note ElementBox = %+v why=%q err=%v", noteBox, why, err)
	}
	figBox, why, err := geo.ElementBox(t.Context(), tree.Elements[1], 1)
	if err != nil || why != "" || figBox == nil || *figBox != (Rect{X0: 10, Y0: 40, X1: 150, Y1: 140}) {
		t.Fatalf("figure ElementBox = %+v why=%q err=%v", figBox, why, err)
	}
}

func TestContentGeometryNilDocumentGuard(t *testing.T) {
	var nilDoc *Document
	geo, err := nilDoc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatalf("nil doc returned err: %v", err)
	}
	if geo == nil || geo.PageTreeWhy != WhyPageTreeIncomplete {
		t.Fatalf("nil doc geo = %+v, want PageTreeWhy=%q", geo, WhyPageTreeIncomplete)
	}

	emptyDoc := &Document{}
	geo2, err := emptyDoc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatalf("empty doc returned err: %v", err)
	}
	if geo2 == nil || geo2.PageTreeWhy != WhyPageTreeIncomplete {
		t.Fatalf("empty doc geo = %+v, want PageTreeWhy=%q", geo2, WhyPageTreeIncomplete)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := nilDoc.ContentGeometry(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("nil doc canceled err = %v, want context.Canceled", err)
	}
}

func TestContentGeometryParentChainCaching(t *testing.T) {
	// Child 1 (obj 8, missing /S -> unknown role) and Child 2 (obj 9, /P -> clean non-Link)
	// share ancestor obj 7 (/Div -> root obj 6). Resolving MCID 0 (obj 8) first must NOT
	// poison ancestor obj 7 in linkCache when MCID 1 (obj 9) is resolved next.
	// Also test cyclic /P chain (objs 10 <-> 11) shared by MCID 2 and MCID 3.
	stream := "" +
		"/P << /MCID 0 >> BDC BT /F1 12 Tf 1 0 0 1 20 100 Tm (https://a.example) Tj ET EMC\n" +
		"/P << /MCID 1 >> BDC BT /F1 12 Tf 1 0 0 1 20 80 Tm (https://b.example) Tj ET EMC\n" +
		"/P << /MCID 2 >> BDC BT /F1 12 Tf 1 0 0 1 20 60 Tm (https://c.example) Tj ET EMC\n" +
		"/P << /MCID 3 >> BDC BT /F1 12 Tf 1 0 0 1 20 40 Tm (https://d.example) Tj ET EMC\n"
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 200] /StructParents 0 /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /StructTreeRoot /K [7 0 R 10 0 R] /ParentTree 12 0 R >>",
		"<< /Type /StructElem /S /Div /P 6 0 R /K [8 0 R 9 0 R] >>",
		"<< /Type /StructElem /P 7 0 R /Pg 3 0 R /K 0 >>",
		"<< /Type /StructElem /S /P /P 7 0 R /Pg 3 0 R /K 1 >>",
		"<< /Type /StructElem /S /P /P 11 0 R /Pg 3 0 R /K 2 >>",
		"<< /Type /StructElem /S /Div /P 10 0 R /Pg 3 0 R /K 3 >>",
		"<< /Nums [0 [8 0 R 9 0 R 10 0 R 11 0 R]] >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seqs := geo.Pages[0].Sequences
	if len(seqs) != 4 {
		t.Fatalf("got %d sequences, want 4", len(seqs))
	}
	// MCID 0: missing /S on obj 8 -> Unknown (WhyNoType).
	if seqs[0].OwnerInLink != Unknown || seqs[0].OwnerLinkWhy != WhyNoType {
		t.Errorf("MCID 0 = (%v, %q), want (Unknown, %q)", seqs[0].OwnerInLink, seqs[0].OwnerLinkWhy, WhyNoType)
	}
	// MCID 1: valid /P under shared /Div -> MUST be Absent (not poisoned by obj 8).
	if seqs[1].OwnerInLink != Absent || seqs[1].OwnerLinkWhy != "" {
		t.Errorf("MCID 1 = (%v, %q), want (Absent, \"\")", seqs[1].OwnerInLink, seqs[1].OwnerLinkWhy)
	}
	// MCID 2 & 3: both on cyclic /P chain -> both Unknown with WhyOwnerCycle.
	for _, idx := range []int{2, 3} {
		if seqs[idx].OwnerInLink != Unknown || seqs[idx].OwnerLinkWhy != WhyOwnerCycle {
			t.Errorf("MCID %d = (%v, %q), want (Unknown, %q)", idx, seqs[idx].OwnerInLink, seqs[idx].OwnerLinkWhy, WhyOwnerCycle)
		}
	}
}

func TestContentGeometryWrongTypeParentYieldsUnknown(t *testing.T) {
	stream := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td (https://example.com) Tj ET EMC"
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 200] /StructParents 0 /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree 8 0 R >>",
		"<< /Type /StructElem /S /P /P 42 /Pg 3 0 R /K 0 >>",
		"<< /Nums [0 [7 0 R]] >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seq := geo.Pages[0].Sequences[0]
	if seq.OwnerInLink != Unknown || seq.OwnerLinkWhy != WhyWrongType {
		t.Fatalf("wrong-type /P 42 gave (%v, %q), want (Unknown, %q)", seq.OwnerInLink, seq.OwnerLinkWhy, WhyWrongType)
	}
}

func TestContentGeometryWinAnsiControlByteUndecodable(t *testing.T) {
	stream := "/P << /MCID 0 >> BDC BT /F1 12 Tf 20 100 Td <00> Tj ET EMC"
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 200] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /StructTreeRoot /K [7 0 R] >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seq := geo.Pages[0].Sequences[0]
	if seq.MarkedTextWhy != WhyBadText {
		t.Fatalf("WinAnsi <00> gave MarkedText=%q MarkedTextWhy=%q, want %q", seq.MarkedText, seq.MarkedTextWhy, WhyBadText)
	}
}

func TestContentGeometrySkippedFormSubtree(t *testing.T) {
	// Form A (obj 6) invokes Form B (obj 7), which invokes Form A (cycle), and page also
	// invokes sibling Form C (obj 8) afterwards. Skipping the nested cyclic form must not
	// desynchronize r.next so sibling Form C is still scanned cleanly.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 5 0 R >> /XObject << /FA 6 0 R /FC 8 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "/FA Do /FC Do"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /FB 7 0 R >> >>", "/FB Do"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /FA 6 0 R >> >>", "/FA Do"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >>", "/Artifact BMC BT /F1 12 Tf 20 100 Td (Sibling) Tj ET EMC"),
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pg := geo.Pages[0]
	if pg.ContentWhy == "" {
		t.Fatalf("expected cycle diagnostic on page, got empty ContentWhy")
	}
	foundSibling := false
	for _, seq := range pg.Sequences {
		if seq.MarkedText == "Sibling" {
			foundSibling = true
		}
	}
	if !foundSibling {
		t.Fatalf("sibling Form C was not scanned after cyclic form skip; sequences=%+v", pg.Sequences)
	}
}

func TestContentGeometryFormDepthLimitSkipsSubtree(t *testing.T) {
	// Chain of 35 nested Form XObjects exceeding maxGeoFormDepth (32), followed by a
	// sibling Form at depth 0. Skipping the over-deep form subtree must keep r.next
	// synchronized so the sibling Form is still scanned.
	const chainLen = maxGeoFormDepth + 3
	// Objects: 1=Catalog, 2=Pages, 3=Page, 4=Contents, 5=Font, 6..(6+chainLen-1)=chain forms, last=sibling form.
	siblingObj := 6 + chainLen
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 5 0 R >> /XObject << /F0 6 0 R /FS %d 0 R >> >> /Contents 4 0 R >>", siblingObj),
		pdftest.Stream("", "/F0 Do /FS Do"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}
	for i := range chainLen {
		if i+1 < chainLen {
			nextObj := 6 + i + 1
			objs = append(objs, pdftest.Stream(
				fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /FN %d 0 R >> >>", nextObj),
				"/FN Do",
			))
		} else {
			objs = append(objs, pdftest.Stream(
				"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >>",
				"/Artifact BMC BT /F1 12 Tf 20 100 Td (TooDeep) Tj ET EMC",
			))
		}
	}
	objs = append(objs, pdftest.Stream(
		"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >>",
		"/Artifact BMC BT /F1 12 Tf 20 100 Td (SiblingAfterDeep) Tj ET EMC",
	))
	doc := openGeoDoc(t, pdftest.Serialize(objs))
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pg := geo.Pages[0]
	if pg.ContentWhy == "" {
		t.Fatalf("expected depth-limit diagnostic, got empty ContentWhy")
	}
	foundSibling := false
	for _, seq := range pg.Sequences {
		if seq.MarkedText == "SiblingAfterDeep" {
			foundSibling = true
		}
	}
	if !foundSibling {
		t.Fatalf("sibling form was not scanned after depth-limit subtree skip; sequences=%+v", pg.Sequences)
	}
}

func TestContentGeometryActualTextBudgetAndCaching(t *testing.T) {
	// 4,000 repeats of /Span /P1 BDC EMC referencing a 256 KB
	// /ActualText inside /P << /MCID 0 >> would copy ~1 GB without caching and
	// budget accounting. Must complete quickly with BudgetHit=true and WhyPageContentLimit.
	const chunkSize = 256 * 1024
	const repeats = 4000
	bigText := strings.Repeat("a", chunkSize)
	var stream strings.Builder
	stream.WriteString("/P << /MCID 0 >> BDC\n")
	for range repeats {
		stream.WriteString("/Span /P1 BDC EMC\n")
	}
	stream.WriteString("EMC\n")
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /StructParents 0 /Resources << /Properties << /P1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", stream.String()),
		"<< /ActualText (" + bigText + ") >>",
		"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !geo.BudgetHit {
		t.Fatalf("expected BudgetHit=true for 4000x256KB repeated ActualText")
	}
	outer := geo.Pages[0].Sequences[0]
	if outer.MarkedTextWhy != WhyPageContentLimit {
		t.Fatalf("outer MarkedTextWhy = %q, want %q", outer.MarkedTextWhy, WhyPageContentLimit)
	}
	if len(outer.MarkedText) > maxGeoText {
		t.Fatalf("outer MarkedText len=%d exceeds maxGeoText=%d", len(outer.MarkedText), maxGeoText)
	}
}

func TestContentGeometryElementBoxLayoutFallbackChecksPage(t *testing.T) {
	// A Figure on page 1 with Layout /BBox must return that BBox on
	// page 1 only, NOT on unrelated page 2.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>",
		pdftest.Stream("", ""),
		"<< /Type /StructTreeRoot /K [7 0 R] >>",
		"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /Alt (Chart) /A << /O /Layout /BBox [10 40 150 140] >> >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fig := tree.Elements[0]
	box1, why1, err1 := geo.ElementBox(t.Context(), fig, 1)
	if err1 != nil || why1 != "" || box1 == nil || *box1 != (Rect{X0: 10, Y0: 40, X1: 150, Y1: 140}) {
		t.Fatalf("page 1 ElementBox = (%+v, %q, %v), want [10 40 150 140]", box1, why1, err1)
	}
	box2, why2, err2 := geo.ElementBox(t.Context(), fig, 2)
	if err2 != nil || why2 != "" || box2 != nil {
		t.Fatalf("page 2 ElementBox = (%+v, %q, %v), want (nil, \"\", nil)", box2, why2, err2)
	}
}

func TestContentGeometryTransformAndOperatorMutations(t *testing.T) {
	// Graphics and text state: cm order, q/Q restore, stroke width w,
	// text rise Ts, horizontal scale Tz, ' operator, and TJ leading+interior kerning.
	near := func(t *testing.T, label string, got, want float64) {
		t.Helper()
		if diff := got - want; diff < -0.05 || diff > 0.05 {
			t.Errorf("%s = %.4f, want %.4f", label, got, want)
		}
	}

	stream := "" +
		// Seq 1: cm order (scale 10x then translate +5 in scaled space -> x=50, NOT x=5) inside q..Q.
		"q 10 0 0 10 0 0 cm 1 0 0 1 5 0 cm /P << /MCID 0 >> BDC 0 0 1 1 re f EMC Q\n" +
		// Seq 2: after Q restore, CTM is identity again -> rect stays at [2 3 4 5].
		"/P << /MCID 1 >> BDC 2 3 2 2 re f EMC\n" +
		// Seq 3: stroke line width 20 expands horizontal line (10,100)-(30,100) by half=10 -> [0 90 40 110].
		"q 20 w /P << /MCID 2 >> BDC 10 100 m 30 100 l S EMC Q\n" +
		// Seq 4 & 5: text rise 50 Ts shifts Y up by 50 relative to 0 Ts.
		"/P << /MCID 3 >> BDC BT /F1 10 Tf 0 Ts 10 50 Td (A) Tj ET EMC\n" +
		"/P << /MCID 4 >> BDC BT /F1 10 Tf 50 Ts 10 50 Td (A) Tj ET EMC\n" +
		// Seq 6 & 7: horizontal scale 200 Tz doubles width vs 100 Tz.
		"/P << /MCID 5 >> BDC BT /F1 10 Tf 100 Tz 10 50 Td (AB) Tj ET EMC\n" +
		"/P << /MCID 6 >> BDC BT /F1 10 Tf 200 Tz 10 50 Td (AB) Tj ET EMC\n" +
		// Seq 8: ' operator moves down by -TL (-30) from y=100 to y=70 (resetting Ts=0, Tz=100).
		"BT /F1 10 Tf 0 Ts 100 Tz 30 TL 10 100 Td (L1) Tj /P << /MCID 7 >> BDC (L2) ' EMC ET\n" +
		// Seq 9: TJ leading (-2000 -> +20) and interior (-3000 -> +30) kerning at 10pt.
		"/P << /MCID 8 >> BDC BT /F1 10 Tf 0 Ts 100 Tz 10 50 Td [-2000 (A) -3000 (B)] TJ ET EMC\n"

	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 400] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seqs := geo.Pages[0].Sequences
	if len(seqs) != 9 {
		t.Fatalf("got %d sequences, want 9", len(seqs))
	}
	// Seq 1: cm order -> [50 0 60 10].
	near(t, "cm X0", seqs[0].Box.X0, 50)
	near(t, "cm X1", seqs[0].Box.X1, 60)
	// Seq 2: q/Q restored -> [2 3 4 5].
	near(t, "Q X0", seqs[1].Box.X0, 2)
	near(t, "Q Y0", seqs[1].Box.Y0, 3)
	// Seq 3: stroke width 20 -> [0 90 40 110].
	near(t, "stroke X0", seqs[2].Box.X0, 0)
	near(t, "stroke Y0", seqs[2].Box.Y0, 90)
	near(t, "stroke X1", seqs[2].Box.X1, 40)
	near(t, "stroke Y1", seqs[2].Box.Y1, 110)
	// Seq 4 vs 5: Ts +50.
	near(t, "rise delta Y0", seqs[4].Box.Y0-seqs[3].Box.Y0, 50)
	near(t, "rise delta Y1", seqs[4].Box.Y1-seqs[3].Box.Y1, 50)
	// Seq 6 vs 7: Tz 200 doubles width.
	near(t, "Tz 200 width ratio", seqs[6].Box.Width()/seqs[5].Box.Width(), 2.0)
	// Seq 8: ' moves down by -30 from y=100 -> y=70 (so Y0 = 70 + 10*descent).
	near(t, "quote Y0", seqs[7].Box.Y0, 70+10*(-0.225))
	// Seq 9: TJ leading -2000 (+20) shifts X0 from 10 to 30; interior -3000 (+30) shifts B right by +30.
	near(t, "TJ leading X0", seqs[8].Box.X0, 30)
	// Expected X1 = 30 + advance(A)*10 + 30 + advance(B)*10 = 60 + 2*5.56 = 71.12.
	near(t, "TJ interior X1", seqs[8].Box.X1, 71.12)
}

func TestContentGeometryType0SharedDescendantWidthCache(t *testing.T) {
	// Multiple Type0 fonts sharing one CIDFont descendant with a full
	// 0..65535 /W table must reuse the cached width map instead of rebuilding per font.
	const nFonts = 40
	var fontDictEntries strings.Builder
	var stream strings.Builder
	for i := range nFonts {
		objNum := 8 + i
		fmt.Fprintf(&fontDictEntries, "/F%d %d 0 R ", i, objNum)
		fmt.Fprintf(&stream, "/P << /MCID %d >> BDC BT /F%d 10 Tf 10 100 Td <0041> Tj ET EMC\n", i, i)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << %s >> >> /Contents 4 0 R >>", fontDictEntries.String()),
		pdftest.Stream("", stream.String()),
		"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /SharedCID /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 6 0 R /W 7 0 R >>",
		"<< /Type /FontDescriptor /FontName /SharedCID /Ascent 800 /Descent -200 /FontBBox [0 -200 1000 800] >>",
		"[0 65535 400]",
	}
	for range nFonts {
		objs = append(objs, "<< /Type /Font /Subtype /Type0 /BaseFont /SharedCID /Encoding /Identity-H /DescendantFonts [5 0 R] >>")
	}
	doc := openGeoDoc(t, pdftest.Serialize(objs))
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(geo.Pages[0].Sequences) != nFonts {
		t.Fatalf("got %d sequences, want %d", len(geo.Pages[0].Sequences), nFonts)
	}
	// Verify every font computed width = 400/1000 * 10 = 4.0 cleanly.
	for i, seq := range geo.Pages[0].Sequences {
		if seq.Box == nil || seq.Box.Width() < 3.9 || seq.Box.Width() > 4.1 {
			t.Fatalf("seq %d Box = %+v, want width ~4.0", i, seq.Box)
		}
	}
}

func TestContentGeometryLazyAnnotsNoEagerWalk(t *testing.T) {
	// Pages sharing a huge /Annots array do not eagerly walk /Annots
	// during ContentGeometry construction, while ElementBox still resolves an annot
	// /Rect lazily on demand.
	const nPages = 50
	var annotList strings.Builder
	for range 200 {
		annotList.WriteString("6 0 R ")
	}
	var kids []string
	for i := range nPages {
		kids = append(kids, fmt.Sprintf("%d 0 R", 8+i))
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), nPages),
		pdftest.Stream("", ""),
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /Note /P 4 0 R /Pg 8 0 R /K << /Type /OBJR /Pg 8 0 R /Obj 6 0 R >> >>",
		"<< /Type /Annot /Subtype /Link /Rect [15 25 85 55] >>",
		"[" + annotList.String() + "]",
	}
	for range nPages {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots 7 0 R /Contents 3 0 R >>")
	}
	doc := openGeoDoc(t, pdftest.Serialize(objs))
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(geo.annotRects) != 0 {
		t.Fatalf("expected 0 eager annotRects before ElementBox, got %d", len(geo.annotRects))
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	box, why, err := geo.ElementBox(t.Context(), tree.Elements[0], 1)
	if err != nil || why != "" || box == nil || *box != (Rect{X0: 15, Y0: 25, X1: 85, Y1: 55}) {
		t.Fatalf("lazy ElementBox = (%+v, %q, %v), want [15 25 85 55]", box, why, err)
	}
}

func TestContentGeometryElementBoxAnnotCancelAndUnreadableRect(t *testing.T) {
	// 1) Cancelled ctx on ElementBox returns context.Canceled and must NOT cache nil;
	//    a subsequent call with a live ctx returns the annotation's /Rect cleanly.
	// 2) An annotation with a wrong-type or missing /Rect returns a non-empty reason.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R 9 0 R] /Contents 4 0 R >>",
		pdftest.Stream("", ""),
		"<< /Type /Annot /Subtype /Link /Rect [12 24 80 48] >>",
		"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] >>",
		"<< /Type /StructElem /S /Note /P 6 0 R /Pg 3 0 R /K << /Type /OBJR /Pg 3 0 R /Obj 5 0 R >> >>",
		"<< /Type /StructElem /S /Note /P 6 0 R /Pg 3 0 R /K << /Type /OBJR /Pg 3 0 R /Obj 9 0 R >> >>",
		"<< /Type /Annot /Subtype /Link /Rect (not-an-array) >>",
	})
	doc := openGeoDoc(t, data)
	geo, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := geo.ElementBox(canceled, tree.Elements[0], 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ElementBox err = %v, want context.Canceled", err)
	}
	if len(geo.annotRects) != 0 {
		t.Fatalf("cancelled ElementBox polluted annotRects cache: %+v", geo.annotRects)
	}

	// Retry with live ctx succeeds and returns exact Rect.
	box, why, err := geo.ElementBox(t.Context(), tree.Elements[0], 1)
	if err != nil || why != "" || box == nil || *box != (Rect{X0: 12, Y0: 24, X1: 80, Y1: 48}) {
		t.Fatalf("retry ElementBox = (%+v, %q, %v), want [12 24 80 48]", box, why, err)
	}

	// Unreadable /Rect returns a clear reason instead of silent nil.
	badBox, badWhy, badErr := geo.ElementBox(t.Context(), tree.Elements[1], 1)
	if badErr != nil || badBox != nil || badWhy == "" {
		t.Fatalf("unreadable annot /Rect = (%+v, %q, %v), want (nil, non-empty reason, nil)", badBox, badWhy, badErr)
	}
}

func TestContentGeometryItemsLimitEnforcedPerPage(t *testing.T) {
	// appendItem enforces maxGeoItemsPerPage across the whole page,
	// not per sequence.
	r := &geoReader{pageItems: maxGeoItemsPerPage}
	pg := &PageGeometry{Page: 1}
	seq := &MarkedSequence{Page: 1}
	r.appendItem(pg, seq, PaintedItem{Kind: ItemPath, Page: 1})
	if !pg.Truncated || pg.ContentWhy != WhyPageContentLimit || len(seq.Items) != 0 {
		t.Fatalf("expected page-level item cap hit: truncated=%v why=%q items=%d", pg.Truncated, pg.ContentWhy, len(seq.Items))
	}
}

func TestElementBoxMalformedLayoutBBox(t *testing.T) {
	for _, tc := range []struct {
		attribute, why string
		box            *Rect
	}{
		{"/BBox [10 40 150 140]", "", &Rect{X0: 10, Y0: 40, X1: 150, Y1: 140}},
		{"/BBox [150 140 10 40]", "", &Rect{X0: 10, Y0: 40, X1: 150, Y1: 140}},
		{"/BBox [10 40 9 0 R 140.5]", "", &Rect{X0: 10, Y0: 40, X1: 150, Y1: 140.5}},
		{"/BBox [100 200 300]", WhyLayoutBBoxInvalid, nil},
		{"/BBox [1 2 3 4 5]", WhyLayoutBBoxInvalid, nil},
		{"/BBox []", WhyLayoutBBoxInvalid, nil},
		{"/BBox (x)", WhyLayoutBBoxInvalid, nil},
		{"/BBox [10 40 150 (x)]", WhyLayoutBBoxInvalid, nil},
		{"/BBox [10 40 150 null]", WhyLayoutBBoxInvalid, nil},
		{"/BBox null", "", nil},
		{"", "", nil},
	} {
		doc := openGeoDoc(t, pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>",
			"null",
			pdftest.Stream("", "/Figure << /MCID 0 >> BDC 20 30 40 50 re f EMC"),
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /A << /O /Layout " + tc.attribute + " >> >>",
			"<< /Type /StructElem /S /Figure /P 6 0 R /Pg 3 0 R /K 0 /A << /O /Layout " + tc.attribute + " >> >>",
			"150",
		}))
		geo, err := doc.ContentGeometry(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tree, err := doc.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		box, why, err := geo.ElementBox(t.Context(), tree.Elements[0], 1)
		if err != nil || why != tc.why || (box == nil) != (tc.box == nil) || box != nil && *box != *tc.box {
			t.Errorf("%q: got (%+v, %q, %v), want (%+v, %q)", tc.attribute, box, why, err, tc.box, tc.why)
		}
		if box, why, err := geo.ElementBox(t.Context(), tree.Elements[0], 2); err != nil || why != "" || box != nil {
			t.Errorf("%q on a page it is not on: got (%+v, %q, %v)", tc.attribute, box, why, err)
		}
		// What the element paints comes before the attribute.
		box, why, err = geo.ElementBox(t.Context(), tree.Elements[1], 1)
		if err != nil || why != "" || box == nil || *box != (Rect{X0: 20, Y0: 30, X1: 60, Y1: 80}) {
			t.Errorf("%q with content: got (%+v, %q, %v)", tc.attribute, box, why, err)
		}
	}
}

// A Q without its q leaves the graphics state unknown. The page counts as damaged, and
// what follows on it is still read.
func TestContentGeometryTextAfterUnmatchedRestore(t *testing.T) {
	page := pdftest.Page{Resources: "/Font << /F 8 0 R >>", Content: "Q BT /F 12 Tf 10 100 Td (Text) Tj ET /P << /MCID 0 >> BDC BT (more) Tj ET EMC"}
	doc := openGeoDoc(t, pdftest.Document([]pdftest.Page{page}, []pdftest.Element{{Role: "P", Content: []int{0}}}, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"))
	g, err := doc.ContentGeometry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Pages) != 1 || g.Pages[0].ContentWhy != WhyPageContentUnread || len(g.Pages[0].Sequences) != 1 {
		t.Errorf("got %+v", g.Pages)
	}
}
