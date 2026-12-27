package facts

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func openIntegrity(t *testing.T, objects []string) (*Document, *StructureIntegrity) {
	t.Helper()
	doc, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	si, err := doc.StructureIntegrity(t.Context())
	if err != nil {
		t.Fatalf("StructureIntegrity: %v", err)
	}
	return doc, si
}

func TestStructureIntegrityCachingAndCancellation(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K 0 >>",
	})
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.StructureIntegrity(canceled); err == nil {
		t.Fatal("expected cancellation error")
	}
	// Cancellation must not poison cache.
	si1, err := doc.StructureIntegrity(t.Context())
	if err != nil {
		t.Fatalf("subsequent live call failed: %v", err)
	}
	si2, err := doc.StructureIntegrity(t.Context())
	if err != nil {
		t.Fatalf("cached call failed: %v", err)
	}
	if si1 != si2 {
		t.Fatal("expected StructureIntegrity to be cached on Document")
	}
	if si1.RootState != Present || len(si1.Elements) != 1 || len(si1.ParentLinks) != 1 {
		t.Fatalf("unexpected facts: root=%v elems=%d links=%d", si1.RootState, len(si1.Elements), len(si1.ParentLinks))
	}
}

func TestStructureIntegrityAbsentAndBrokenRoots(t *testing.T) {
	for _, tc := range []struct {
		name      string
		objects   []string
		wantState State
		wantWhy   string
	}{
		{
			name: "absent root",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			},
			wantState: Absent,
		},
		{
			name: "null root",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot null >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			},
			wantState: Absent,
		},
		{
			name: "proven undefined indirect root",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 99 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			},
			wantState: Absent,
		},
		{
			name: "wrong type root",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 42 >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			},
			wantState: Unknown,
			wantWhy:   WhyWrongType,
		},
		{
			name: "duplicate StructTreeRoot key",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
				"<< /Type /StructTreeRoot /K [] >>",
			},
			wantState: Unknown,
			wantWhy:   WhyDuplicateKey,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, si := openIntegrity(t, tc.objects)
			if si.RootState != tc.wantState || si.RootWhy != tc.wantWhy {
				t.Fatalf("got state=%v why=%q, want state=%v why=%q", si.RootState, si.RootWhy, tc.wantState, tc.wantWhy)
			}
		})
	}
}

func TestStructureIntegrityCyclesAndSharedChildren(t *testing.T) {
	// 5 -> 6 -> 5 cycle, plus 7 shared under both 5 and 6.
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /Sect /P 4 0 R /K [6 0 R 7 0 R] >>",
		"<< /Type /StructElem /S /Div /P 5 0 R /K [5 0 R 7 0 R] >>",
		"<< /Type /StructElem /S /P /P 5 0 R >>",
	})
	if len(si.Elements) != 3 {
		t.Fatalf("expected 3 unique elements, got %d", len(si.Elements))
	}
	var cycles, shared int
	for _, link := range si.ParentLinks {
		if link.IsCycle {
			cycles++
		}
		if link.IsShared {
			shared++
		}
	}
	if cycles != 1 || shared != 1 {
		t.Fatalf("expected 1 cycle link and 1 shared link, got cycles=%d shared=%d", cycles, shared)
	}
	// Element 6 should have a BadKid marking the cycle back to 5.
	elem6 := si.Elements[1]
	if len(elem6.BadKids) != 1 || elem6.BadKids[0].Why != WhyKidLoop {
		t.Fatalf("expected cycle BadKid on element 6, got %+v", elem6.BadKids)
	}
}

func TestStructureIntegrityParentTreeDeepAndCyclic(t *testing.T) {
	// 301-level acyclic ParentTree /Kids chain succeeds cleanly.
	deep := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree 6 0 R >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"<< /Kids [7 0 R] >>",
	}
	for n := 7; n < 307; n++ {
		deep = append(deep, fmt.Sprintf("<< /Limits [0 0] /Kids [%d 0 R] >>", n+1))
	}
	deep = append(deep, "<< /Limits [0 0] /Nums [0 [5 0 R]] >>")

	_, si := openIntegrity(t, deep)
	if si.ParentTree.Truncated || len(si.ParentTree.Issues) != 0 {
		t.Fatalf("301-level acyclic tree should succeed cleanly, got truncated=%v issues=%+v", si.ParentTree.Truncated, si.ParentTree.Issues)
	}
	entry, found, err := si.ParentTree.LookupEntry(t.Context(), 0)
	if err != nil || !found || entry.Kind != "array" || entry.ArrayLen != 1 {
		t.Fatalf("expected array entry for key 0, got found=%v entry=%+v err=%v", found, entry, err)
	}
	slot, ok, err := si.ParentTree.LookupSlot(t.Context(), entry, 0)
	if err != nil || !ok || slot.State != Present || slot.Ref == nil || slot.Ref.Object != 5 {
		t.Fatalf("expected slot 0 -> 5 0 R, got ok=%v slot=%+v err=%v", ok, slot, err)
	}

	// Cyclic ParentTree /Kids terminates cleanly and records ParentTreeIssueCycle.
	_, cyclic := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree 6 0 R >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"<< /Kids [7 0 R] >>",
		"<< /Limits [0 0] /Kids [7 0 R] >>",
	})
	if len(cyclic.ParentTree.Issues) != 1 || cyclic.ParentTree.Issues[0].Kind != ParentTreeIssueCycle {
		t.Fatalf("expected ParentTreeIssueCycle, got %+v", cyclic.ParentTree.Issues)
	}
}

func TestStructureIntegrityFormXObjectStreamAndOBJR(t *testing.T) {
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [8 0 R] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R] 1 5 0 R 2 5 0 R] >> >>",
		"<< /Type /StructElem /S /Figure /P 4 0 R /Pg 3 0 R /K [<< /Type /MCR /Stm 6 0 R /Pg 3 0 R /MCID 0 >> << /Type /OBJR /Obj 7 0 R >> << /Type /OBJR /Obj 8 0 R >>] >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /StructParents 0", "/Figure << /MCID 0 >> BDC EMC"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /StructParent 1", ""),
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 2 >>",
	})
	if len(si.Elements) != 1 {
		t.Fatalf("got %d elements, want 1", len(si.Elements))
	}
	e := si.Elements[0]
	if len(e.MCRKids) != 1 || e.MCRKids[0].StmState != Present || e.MCRKids[0].StmRef == nil {
		t.Fatalf("expected MCR with /Stm, got %+v", e.MCRKids)
	}
	stmInfo := si.ParentTree.StreamStructParents[*e.MCRKids[0].StmRef]
	if stmInfo == nil || stmInfo.State != Present || stmInfo.Key != 0 {
		t.Fatalf("expected StreamStructParents=0, got %+v", stmInfo)
	}
	if len(e.OBJRKids) != 2 {
		t.Fatalf("expected 2 OBJR kids, got %d", len(e.OBJRKids))
	}
	if e.OBJRKids[0].TargetClass != OBJRTargetXObject || e.OBJRKids[0].TargetStructParent == nil || e.OBJRKids[0].TargetStructParent.Key != 1 {
		t.Fatalf("expected XObject OBJR with StructParent=1, got %+v", e.OBJRKids[0])
	}
	if e.OBJRKids[1].TargetClass != OBJRTargetAnnotation || len(e.OBJRKids[1].AnnotPages) != 1 || e.OBJRKids[1].AnnotPages[0] != 1 {
		t.Fatalf("expected Annotation OBJR on page 1, got %+v", e.OBJRKids[1])
	}
}

func TestStructureIntegrityPrivateTextOmittedInLocation(t *testing.T) {
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 7 0 R /Resources << /Font << /F 8 0 R >> >> /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [6 0 R]] >> >>",
		"<< /Type /StructElem /S /Private /P 4 0 R /K [6 0 R] >>",
		"<< /Type /StructElem /S /Secret /P 4 0 R /Pg 3 0 R /K [0] >>",
		pdftest.Stream("", "/Secret << /MCID 0 >> BDC BT /F 12 Tf (TOPSECRET) Tj ET EMC"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
	if len(si.Elements) != 2 {
		t.Fatalf("expected 2 elements (Private + child), got %+v", si.Elements)
	}
	loc, _, err := si.Elements[1].Target("").Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if loc.On != rule.OnElement || strings.Contains(loc.Text, "TOPSECRET") {
		t.Fatalf("Private text must never appear in Location: %+v", loc)
	}
}

func TestStructureIntegrityNilCatalogRef(t *testing.T) {
	doc := &Document{PDF: &pdf.Document{}}
	si, err := doc.StructureIntegrity(t.Context())
	if err != nil {
		t.Fatalf("StructureIntegrity: %v", err)
	}
	if !si.CatalogUnknown || si.CatalogWhy != WhyMissing || si.RootState != Unknown || si.RootWhy != WhyMissing {
		t.Fatalf("unexpected nil-CatalogRef result: %+v", si)
	}
}

func TestParentTreeLookupEntryCancellationAndSlotBound(t *testing.T) {
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R 5 0 R 5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0 1 2] >>",
	})

	// Canceled LookupEntry must return error and never poison entry resolution.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := si.ParentTree.LookupEntry(canceled, 0); err == nil {
		t.Fatal("expected cancellation error from LookupEntry")
	}
	if si.ParentTree.Entries[0].resolved {
		t.Fatal("canceled LookupEntry poisoned cached entry")
	}

	entry, found, err := si.ParentTree.LookupEntry(t.Context(), 0)
	if err != nil || !found || entry.State != Present || entry.ArrayLen != 3 {
		t.Fatalf("LookupEntry: found=%v state=%v len=%d err=%v", found, entry.State, entry.ArrayLen, err)
	}

	// Canceled LookupSlot must return error without mutating slot cache or budget.
	if _, _, err := si.ParentTree.LookupSlot(canceled, entry, 0); err == nil {
		t.Fatal("expected cancellation error from LookupSlot")
	}
	if si.ParentTree.slotsResolved != 0 {
		t.Fatalf("canceled LookupSlot mutated slotsResolved=%d", si.ParentTree.slotsResolved)
	}

	// Slot bound exceeded returns Unknown with WhyParentTreeLimit on the 3rd distinct slot.
	origLimit := parentTreeSlotLimit
	parentTreeSlotLimit = 2
	t.Cleanup(func() { parentTreeSlotLimit = origLimit })
	for i := range 2 {
		slot, ok, err := si.ParentTree.LookupSlot(t.Context(), entry, i)
		if err != nil || !ok || slot.State != Present {
			t.Fatalf("slot %d within limit: ok=%v slot=%+v err=%v", i, ok, slot, err)
		}
	}
	slotOver, ok, err := si.ParentTree.LookupSlot(t.Context(), entry, 2)
	if err != nil || !ok || slotOver.State != Unknown || slotOver.Why != WhyParentTreeLimit {
		t.Fatalf("slot 2 over limit: expected Unknown/%s, got ok=%v slot=%+v err=%v", WhyParentTreeLimit, ok, slotOver, err)
	}
	// Cached slot remains readable after hitting limit.
	slot0Again, ok, err := si.ParentTree.LookupSlot(t.Context(), entry, 0)
	if err != nil || !ok || slot0Again.State != Present {
		t.Fatalf("cached slot 0 should remain Present: ok=%v slot=%+v err=%v", ok, slot0Again, err)
	}
}

func TestStructureIntegrityAnnotIndexIncompleteOnBrokenPageTree(t *testing.T) {
	// Pages /Count 2 does not match the 1 kid in /Kids -> PageCountMismatch is true.
	_, siMismatch := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if !siMismatch.AnnotIndexIncomplete {
		t.Fatal("expected AnnotIndexIncomplete=true when PageCountMismatch is set")
	}

	// Duplicate Catalog /Pages key -> AnnotIndexIncomplete must also be true.
	_, siDupPages := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if !siDupPages.AnnotIndexIncomplete {
		t.Fatal("expected AnnotIndexIncomplete=true when Catalog /Pages is duplicated")
	}

	// Duplicate /Pages /Kids -> AnnotIndexIncomplete must be true.
	_, siDupKids := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if !siDupKids.AnnotIndexIncomplete {
		t.Fatal("expected AnnotIndexIncomplete=true when Pages /Kids is duplicated")
	}

	// Indirect ref chain in /Annots: page /Annots [7 0 R], 7 0 obj -> 6 0 R, 6 0 obj -> Annot dict.
	_, siChain := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [7 0 R] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /Pg 3 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
		"6 0 R",
	})
	if siChain.AnnotIndexIncomplete {
		t.Fatal("unexpected AnnotIndexIncomplete on valid indirect ref chain in /Annots")
	}
	if len(siChain.Elements) != 1 || len(siChain.Elements[0].OBJRKids) != 1 || len(siChain.Elements[0].OBJRKids[0].AnnotPages) != 1 || siChain.Elements[0].OBJRKids[0].AnnotPages[0] != 1 {
		t.Fatalf("expected annotation indexed on page 1 via indirect chain, got %+v", siChain.Elements[0].OBJRKids[0].AnnotPages)
	}
}

func TestParentTreeSharedArrayCacheAndCumulativeSlotBudget(t *testing.T) {
	// Stress test: 200 keys referencing ONE shared 20,000-slot indirect array.
	// Lazy per-slot caching by indirect ref resolves each accessed slot once
	// across all 200 keys (and unreferenced slots cost zero resolution work).
	const numKeys = 200
	const arraySlots = 20_000
	var nums strings.Builder
	for k := range numKeys {
		fmt.Fprintf(&nums, "%d 6 0 R ", k)
	}
	sharedArr := "[" + strings.Repeat("5 0 R ", arraySlots) + "]"
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		fmt.Sprintf("<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [%s] >> >>", nums.String()),
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		sharedArr,
	})
	entries := make([]*ParentTreeEntry, numKeys)
	for k := range numKeys {
		entry, found, err := si.ParentTree.LookupEntry(t.Context(), int64(k))
		if err != nil || !found || entry.State != Present || entry.ArrayLen != arraySlots {
			t.Fatalf("key %d: found=%v state=%v len=%d err=%v", k, found, entry.State, entry.ArrayLen, err)
		}
		entries[k] = entry
	}
	if si.ParentTree.slotsResolved != 0 {
		t.Fatalf("expected lazy LookupEntry to resolve 0 slots up front, got %d", si.ParentTree.slotsResolved)
	}
	// Querying slot 0 across all 200 keys resolves only 1 slot.
	for k, entry := range entries {
		slot, ok, err := si.ParentTree.LookupSlot(t.Context(), entry, 0)
		if err != nil || !ok || slot.State != Present || slot.Ref == nil || slot.Ref.Object != 5 {
			t.Fatalf("key %d slot 0: ok=%v slot=%+v err=%v", k, ok, slot, err)
		}
	}
	if si.ParentTree.slotsResolved != 1 {
		t.Fatalf("expected shared indirect array slot 0 to resolve once, got %d", si.ParentTree.slotsResolved)
	}
	// Querying every slot on key 0 and re-querying key 199 resolves arraySlots total, not numKeys*arraySlots.
	for i := range arraySlots {
		slot, ok, err := si.ParentTree.LookupSlot(t.Context(), entries[0], i)
		if err != nil || !ok || slot.State != Present {
			t.Fatalf("key 0 slot %d: ok=%v slot=%+v err=%v", i, ok, slot, err)
		}
	}
	for i := range 100 {
		slot, ok, err := si.ParentTree.LookupSlot(t.Context(), entries[numKeys-1], i)
		if err != nil || !ok || slot.State != Present {
			t.Fatalf("key %d slot %d: ok=%v slot=%+v err=%v", numKeys-1, i, ok, slot, err)
		}
	}
	if si.ParentTree.slotsResolved != arraySlots {
		t.Fatalf("expected shared indirect array to resolve once (%d slots), got %d", arraySlots, si.ParentTree.slotsResolved)
	}

	// Cumulative slot budget across distinct arrays.
	origLimit := parentTreeSlotLimit
	parentTreeSlotLimit = 5
	t.Cleanup(func() { parentTreeSlotLimit = origLimit })
	_, siCum := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 6 0 R 1 7 0 R] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"[5 0 R 5 0 R 5 0 R]",
		"[5 0 R 5 0 R 5 0 R]",
	})
	e0, found0, err := siCum.ParentTree.LookupEntry(t.Context(), 0)
	if err != nil || !found0 || e0.State != Present || e0.ArrayLen != 3 {
		t.Fatalf("key 0 entry: found=%v state=%v len=%d err=%v", found0, e0.State, e0.ArrayLen, err)
	}
	e1, found1, err := siCum.ParentTree.LookupEntry(t.Context(), 1)
	if err != nil || !found1 || e1.State != Present || e1.ArrayLen != 3 {
		t.Fatalf("key 1 entry: found=%v state=%v len=%d err=%v", found1, e1.State, e1.ArrayLen, err)
	}
	for i := range 3 {
		if slot, ok, err := siCum.ParentTree.LookupSlot(t.Context(), e0, i); err != nil || !ok || slot.State != Present {
			t.Fatalf("key 0 slot %d: ok=%v slot=%+v err=%v", i, ok, slot, err)
		}
	}
	for i := range 2 {
		if slot, ok, err := siCum.ParentTree.LookupSlot(t.Context(), e1, i); err != nil || !ok || slot.State != Present {
			t.Fatalf("key 1 slot %d: ok=%v slot=%+v err=%v", i, ok, slot, err)
		}
	}
	over, ok, err := siCum.ParentTree.LookupSlot(t.Context(), e1, 2)
	if err != nil || !ok || over.State != Unknown || over.Why != WhyParentTreeLimit {
		t.Fatalf("key 1 slot 2 should hit cumulative slot limit (3+3 > 5): ok=%v slot=%+v err=%v", ok, over, err)
	}
}

func TestStructureIntegrityNullParentTreeKeyCrossLeafOrderAndDAG(t *testing.T) {
	// Null key in ParentTree /Nums normalizes ValueKind to "null".
	_, siNull := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [null [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
	})
	if len(siNull.ParentTree.Issues) != 1 || siNull.ParentTree.Issues[0].Kind != ParentTreeIssueKeyWrongType || siNull.ParentTree.Issues[0].ValueKind != "null" {
		t.Fatalf("expected ValueKind=null, got %+v", siNull.ParentTree.Issues)
	}

	// Cross-leaf non-ascending keys: leaf 7 has key 5, leaf 8 has key 2.
	_, siOrder := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 2 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree 6 0 R >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"<< /Kids [7 0 R 8 0 R] >>",
		"<< /Limits [5 5] /Nums [5 [5 0 R]] >>",
		"<< /Limits [2 2] /Nums [2 [5 0 R]] >>",
	})
	if len(siOrder.ParentTree.Issues) != 1 || siOrder.ParentTree.Issues[0].Kind != ParentTreeIssueKeysNotAscending || siOrder.ParentTree.Issues[0].Key != 2 || siOrder.ParentTree.Issues[0].PrevKey != 5 {
		t.Fatalf("expected cross-leaf ParentTreeIssueKeysNotAscending (2 < 5), got %+v", siOrder.ParentTree.Issues)
	}

	// Shared /Kids DAG node: root Kids lists leaf 7 twice.
	_, siDAG := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree 6 0 R >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"<< /Kids [7 0 R 7 0 R] >>",
		"<< /Limits [0 0] /Nums [0 [5 0 R]] >>",
	})
	if !siDAG.ParentTree.Incomplete || len(siDAG.ParentTree.Issues) != 1 || siDAG.ParentTree.Issues[0].Kind != ParentTreeIssueSharedKid {
		t.Fatalf("expected ParentTreeIssueSharedKid and Incomplete=true, got incomplete=%v issues=%+v", siDAG.ParentTree.Incomplete, siDAG.ParentTree.Issues)
	}
}

func TestStructureIntegrityUnindexedPgDuplicateTypeAndOBJRDuplicateType(t *testing.T) {
	// Unindexed /Pg dict with duplicate /Type -> PgState == Unknown (WhyDuplicateKey).
	_, siPg := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 6 0 R >>",
		"<< /Type /Page /Type /Page >>",
	})
	if len(siPg.Elements) != 1 || siPg.Elements[0].PgState != Unknown || siPg.Elements[0].PgWhy != WhyDuplicateKey {
		t.Fatalf("expected PgState=Unknown/duplicate-key, got state=%v why=%q", siPg.Elements[0].PgState, siPg.Elements[0].PgWhy)
	}

	// Unlisted OBJR dict with duplicate /Type -> TargetClassUnknown == true.
	_, siOBJR := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Type /Annot /StructParent 0 >>",
	})
	if len(siOBJR.Elements) != 1 || len(siOBJR.Elements[0].OBJRKids) != 1 || !siOBJR.Elements[0].OBJRKids[0].TargetClassUnknown || siOBJR.Elements[0].OBJRKids[0].TargetClassWhy != WhyDuplicateKey {
		t.Fatalf("expected TargetClassUnknown=true/duplicate-key, got %+v", siOBJR.Elements[0].OBJRKids[0])
	}
}

func TestParentTreeLookupGenerationsCachedAndCancellationSafe(t *testing.T) {
	// Reproduce quadratic slowdown when many ParentTree slots reference an
	// undefined/free object in a file with thousands of objects.
	const numNullObjects = 8_000
	const numSlots = 4_000
	objects := make([]string, 0, numNullObjects+10)
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 6 0 R] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"["+strings.Repeat("999999 0 R ", numSlots)+"]",
	)
	for range numNullObjects {
		objects = append(objects, "null")
	}

	_, si := openIntegrity(t, objects)

	// Cancelled LookupEntry/LookupSlot must never poison subsequent lookups.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := si.ParentTree.LookupEntry(canceled, 0); err == nil {
		t.Fatal("expected cancellation error from LookupEntry")
	}
	entry, found, err := si.ParentTree.LookupEntry(t.Context(), 0)
	if err != nil || !found || entry.State != Present || entry.ArrayLen != numSlots {
		t.Fatalf("LookupEntry: found=%v state=%v len=%d err=%v", found, entry.State, entry.ArrayLen, err)
	}
	if _, _, err := si.ParentTree.LookupSlot(canceled, entry, 0); err == nil {
		t.Fatal("expected cancellation error from LookupSlot")
	}
	if si.ParentTree.generations != nil {
		t.Fatal("canceled lookups must not populate cached generations map")
	}

	start := time.Now()
	for i := range numSlots {
		slot, ok, err := si.ParentTree.LookupSlot(t.Context(), entry, i)
		if err != nil || !ok || slot.State != Absent {
			t.Fatalf("slot %d: ok=%v slot=%+v err=%v", i, ok, slot, err)
		}
	}
	if si.ParentTree.generations == nil {
		t.Fatal("expected generations map to be cached on IntegrityParentTree after undefined-ref lookup")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("LookupSlot on %d undefined-ref slots with %d objects took %v (expected < 500ms, not O(slots*objects))", numSlots, numNullObjects, elapsed)
	}
}

func TestStructureIntegrityAnnotIndexBudgetAndSharedAnnots(t *testing.T) {
	// Shared /Annots array across 200 pages with 20 annotations (4,000 entries)
	// must deduplicate in O(1) per page and complete quickly.
	const numPages = 200
	const numAnnots = 20
	// Objects: 1=Catalog, 2=Pages, 3=StructTreeRoot, 4=StructElem, 5=shared /Annots,
	// 6..25 = 20 annotations, 26..225 = 200 pages.
	var annotsArr, kids strings.Builder
	for i := range numAnnots {
		fmt.Fprintf(&annotsArr, "%d 0 R ", 6+i)
	}
	for i := range numPages {
		fmt.Fprintf(&kids, "%d 0 R ", 6+numAnnots+i)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), numPages),
		"<< /Type /StructTreeRoot /K [4 0 R] /ParentTree << /Nums [0 4 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 3 0 R /Pg 26 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"[" + annotsArr.String() + "]",
	}
	for range numAnnots {
		objs = append(objs, "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>")
	}
	for range numPages {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots 5 0 R >>")
	}

	start := time.Now()
	_, si := openIntegrity(t, objs)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("shared /Annots indexing across %d pages x %d annots took %v", numPages, numAnnots, elapsed)
	}
	if si.AnnotIndexIncomplete {
		t.Fatal("expected AnnotIndexIncomplete=false under normal budget")
	}
	if got := len(si.Elements[0].OBJRKids[0].AnnotPages); got != numPages {
		t.Fatalf("expected %d unique page entries for shared annotation, got %d", numPages, got)
	}

	// Lowering annotIndexEntryLimit triggers AnnotIndexIncomplete cleanly and
	// marks pages at/after the cutoff as AnnotPageIncomplete while earlier
	// cleanly read pages remain complete.
	origLimit := annotIndexEntryLimit
	annotIndexEntryLimit = 50
	t.Cleanup(func() { annotIndexEntryLimit = origLimit })
	_, siCapped := openIntegrity(t, objs)
	if !siCapped.AnnotIndexIncomplete {
		t.Fatal("expected AnnotIndexIncomplete=true when annotIndexEntryLimit is exceeded")
	}
	if siCapped.AnnotPageIncomplete(1) || siCapped.AnnotPageIncomplete(2) {
		t.Fatal("pages 1 and 2 finished before limit (40 <= 50) and should not be marked incomplete")
	}
	if !siCapped.AnnotPageIncomplete(3) || !siCapped.AnnotPageIncomplete(numPages) {
		t.Fatal("page 3 (entry 51) and later pages must be marked AnnotPageIncomplete=true")
	}
}

func TestStructureIntegrityPositionalIdentitiesMayMove(t *testing.T) {
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 6 0 R >> >> /Contents 7 0 R /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", "/P <</MCID 0>> BDC BT /F1 12 Tf (Stable paragraph) Tj ET EMC"),
	})
	if len(si.Elements) != 1 {
		t.Fatalf("expected 1 element, got %d", len(si.Elements))
	}

	positional := []struct {
		name   string
		target rule.Target
	}{
		{"parent-tree issue", si.ContainerTarget("parent-tree", "issue:1", si.RootRef, 1)},
		{"root gap", si.ContainerTarget("structure-root", "gap:1", si.RootRef, 1)},
		{"root kid", si.ContainerTarget("structure-root", "kid:0", si.RootRef, 1)},
		{"element gap", si.Elements[0].Target("gap:1")},
	}
	for _, tc := range positional {
		_, id, err := tc.target.Locate(t.Context())
		if err != nil {
			t.Fatalf("%s Locate: %v", tc.name, err)
		}
		if !id.MayMove {
			t.Errorf("%s (%q): expected MayMove=true, got false", tc.name, id.Content)
		}
	}

	stable := []struct {
		name   string
		target rule.Target
	}{
		{"stable element", si.Elements[0].Target("")},
		{"parent-tree root", si.ContainerTarget("parent-tree", "root", si.RootRef, 1)},
		{"parent-tree missing key", si.ContainerTarget("parent-tree", "missing-key:0", si.RootRef, 1)},
	}
	for _, tc := range stable {
		_, id, err := tc.target.Locate(t.Context())
		if err != nil {
			t.Fatalf("%s Locate: %v", tc.name, err)
		}
		if id.MayMove {
			t.Errorf("%s (%q): expected MayMove=false, got true", tc.name, id.Content)
		}
	}
}

func TestStructureIntegrityElemLocateIsO1AndDoesNotLeakUnrelatedMCIDs(t *testing.T) {
	// Element 5 owns MCID 0 on page 1 AND an OBJR on page 2. Locating the page-2
	// OBJR kid must NOT leak page-1 MCID 0 into Location.MCIDs.
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 8 0 R >> >> /Contents 9 0 R /StructParents 0 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [7 0 R] >>",
		"<< /Type /StructTreeRoot /K [6 0 R] /ParentTree << /Nums [0 [6 0 R] 1 6 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 5 0 R /Pg 3 0 R /K [0 << /Type /OBJR /Obj 7 0 R /Pg 4 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 1 >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", "/Link <</MCID 0>> BDC BT /F1 12 Tf (Click) Tj ET EMC"),
	})
	loc, _, err := si.Elements[0].KidTarget("kid:1", 2, 0, false).Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if loc.Page != 2 {
		t.Fatalf("expected page 2, got %d", loc.Page)
	}
	if len(loc.MCIDs) != 0 {
		t.Fatalf("OBJR on page 2 must not inherit MCIDs from page 1, got %v", loc.MCIDs)
	}

	// Verify ObjectLabel rejects object 0 and out-of-range generations.
	if got := ObjectLabel(&pdf.Ref{Object: 0, Generation: 0}); got != "" {
		t.Fatalf("ObjectLabel(0 0 R) = %q, want empty", got)
	}
	if got := ObjectLabel(&pdf.Ref{Object: -1, Generation: 0}); got != "" {
		t.Fatalf("ObjectLabel(-1 0 R) = %q, want empty", got)
	}
	if got := ObjectLabel(&pdf.Ref{Object: 5, Generation: 0}); got != "5 0 R" {
		t.Fatalf("ObjectLabel(5 0 R) = %q, want 5 0 R", got)
	}
}

func TestStructureIntegrityElemLocateManyContentItemsStaysFast(t *testing.T) {
	// Element with 10,000 content items on page 2 while locating an element
	// finding whose Location.Page is page 1: calling treeElem.Locate would scan
	// all 10,000 items in mcidsOn on every call, whereas treeElem.locate is O(1).
	const numMCIDs = 20_000
	var kArr, ptArr, stream strings.Builder
	for i := range numMCIDs {
		fmt.Fprintf(&kArr, "%d ", i)
		fmt.Fprintf(&ptArr, "6 0 R ")
		fmt.Fprintf(&stream, "/P <</MCID %d>> BDC (a) Tj EMC\n", i)
	}
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 7 0 R >> >> /Contents 8 0 R /StructParents 0 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 7 0 R >> >> /Contents 9 0 R /StructParents 1 >>",
		fmt.Sprintf("<< /Type /StructTreeRoot /K [6 0 R] /ParentTree << /Nums [0 [6 0 R] 1 [%s]] >> >>", ptArr.String()),
		fmt.Sprintf("<< /Type /StructElem /S /P /P 5 0 R /Pg 4 0 R /K [<< /Type /MCR /Pg 3 0 R /MCID 0 >> %s] >>", kArr.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", "BT /F1 12 Tf /P <</MCID 0>> BDC (head) Tj ET EMC"),
		pdftest.Stream("", "BT /F1 12 Tf\n"+stream.String()+"ET"),
	})
	// Warm Tree cache once.
	if _, _, err := si.Elements[0].KidTarget("kid:0", 2, 0, true).Locate(t.Context()); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for i := range 5_000 {
		loc, _, err := si.Elements[0].KidTarget(fmt.Sprintf("kid:%d", i), 2, i, true).Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(loc.MCIDs) != 1 || loc.MCIDs[0] != i {
			t.Fatalf("kid %d: unexpected MCIDs %v", i, loc.MCIDs)
		}
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("5000 Locate calls on element with %d content items took %v (expected O(1) per call)", numMCIDs, elapsed)
	}
}

func TestStructureIntegrityLazyStructPath(t *testing.T) {
	// Verify lazy StructPath matches exact /S[n] formatting and omits paths
	// exceeding rule.MaxStructPath without eager per-element path allocation.
	_, si := openIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /K [6 0 R 7 0 R] >>",
		"<< /Type /StructElem /S /P /P 5 0 R >>",
		"<< /Type /StructElem /S /P /P 5 0 R >>",
	})
	want := []string{"/Document[1]", "/Document[1]/P[1]", "/Document[1]/P[2]"}
	if len(si.Elements) != len(want) {
		t.Fatalf("expected %d elements, got %d", len(want), len(si.Elements))
	}
	for i, w := range want {
		if got := si.Elements[i].StructPath(); got != w {
			t.Errorf("element %d StructPath = %q, want %q", i, got, w)
		}
	}

	// Deep chain with long 120-byte /S names exceeding rule.MaxStructPath
	// returns "" cleanly.
	longName := strings.Repeat("A", 120)
	const depth = 40
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
	}
	for d := range depth {
		parent := 4 + d
		kid := ""
		if d+1 < depth {
			kid = fmt.Sprintf(" /K [%d 0 R]", 6+d)
		}
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R%s >>", longName, parent, kid))
	}
	_, siDeep := openIntegrity(t, objs)
	if len(siDeep.Elements) != depth {
		t.Fatalf("expected %d elements, got %d", depth, len(siDeep.Elements))
	}
	if got := siDeep.Elements[0].StructPath(); got != "/"+longName+"[1]" {
		t.Fatalf("root long path = %q", got)
	}
	if got := siDeep.Elements[depth-1].StructPath(); got != "" {
		t.Fatalf("expected deep path exceeding rule.MaxStructPath to be omitted, got len=%d", len(got))
	}
}
