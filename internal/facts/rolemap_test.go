package facts

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func openRoleMapDoc(t *testing.T, objects []string) *Document {
	t.Helper()
	doc, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return doc
}

func roleMapPDF(root string, extra ...string) []string {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		root,
	}
	return append(objs, extra...)
}

func TestRoleMapContainers(t *testing.T) {
	cases := []struct {
		name           string
		objects        []string
		damaged        bool
		wantState      State
		wantRoot       bool
		wantCatUnknown bool
		wantRootUnk    bool
		wantWhy        string
		wantEntries    int
	}{
		{
			name:      "no StructTreeRoot",
			objects:   []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"},
			wantState: Absent,
		},
		{
			name:      "null StructTreeRoot",
			objects:   []string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot null >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"},
			wantState: Absent,
		},
		{
			name:      "proven undefined indirect StructTreeRoot",
			objects:   []string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 99 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"},
			wantState: Absent,
		},
		{
			name:        "missing indirect StructTreeRoot in damaged file",
			objects:     []string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 99 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"},
			damaged:     true,
			wantState:   Unknown,
			wantRootUnk: true,
			wantWhy:     WhyMissing,
		},
		{
			name:        "wrong-type StructTreeRoot",
			objects:     []string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 42 >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"},
			wantState:   Unknown,
			wantRootUnk: true,
			wantWhy:     WhyWrongType,
		},
		{
			name:        "duplicate StructTreeRoot in catalog",
			objects:     []string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /StructTreeRoot 4 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>", "<< /Type /StructTreeRoot /K [] >>"},
			wantState:   Unknown,
			wantRootUnk: true,
			wantWhy:     WhyDuplicateKey,
		},
		{
			name:      "unrelated duplicate key in catalog does not block StructTreeRoot",
			objects:   []string{"<< /Type /Catalog /Pages 2 0 R /PageMode /UseNone /PageMode /UseOutlines /StructTreeRoot 4 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>", "<< /Type /StructTreeRoot /RoleMap << /Note /P >> /K [] >>"},
			wantState: Present, wantRoot: true, wantEntries: 1,
		},
		{
			name:      "absent RoleMap",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /K [] >>"),
			wantState: Absent, wantRoot: true,
		},
		{
			name:      "null RoleMap",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /RoleMap null /K [] >>"),
			wantState: Absent, wantRoot: true,
		},
		{
			name:      "proven undefined indirect RoleMap",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /RoleMap 99 0 R /K [] >>"),
			wantState: Absent, wantRoot: true,
		},
		{
			name:      "missing indirect RoleMap in damaged file",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /RoleMap 99 0 R /K [] >>"),
			damaged:   true,
			wantState: Unknown, wantRoot: true, wantWhy: WhyMissing,
		},
		{
			name:      "wrong-type RoleMap",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /RoleMap [] /K [] >>"),
			wantState: Unknown, wantRoot: true, wantWhy: WhyWrongType,
		},
		{
			name:      "duplicate RoleMap key in StructTreeRoot",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /RoleMap << >> /RoleMap << >> /K [] >>"),
			wantState: Unknown, wantRoot: true, wantWhy: WhyDuplicateKey,
		},
		{
			name:      "unrelated duplicate key in StructTreeRoot does not block RoleMap",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /K [] /K [] /RoleMap << /Custom /P >> >>"),
			wantState: Present, wantRoot: true, wantEntries: 1,
		},
		{
			name:      "empty RoleMap",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /RoleMap << >> /K [] >>"),
			wantState: Present, wantRoot: true, wantEntries: 0,
		},
		{
			name:      "null and proven-undefined entries are treated as absent",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /RoleMap << /P null /Q 99 0 R /Custom /P >> /K [] >>"),
			wantState: Present, wantRoot: true, wantEntries: 1,
		},
		{
			name:      "indirect RoleMap and shared indirect target",
			objects:   roleMapPDF("<< /Type /StructTreeRoot /RoleMap 5 0 R /K [] >>", "<< /A 6 0 R /B 6 0 R >>", "/P"),
			wantState: Present, wantRoot: true, wantEntries: 2,
		},
	}

	t.Run("nil document", func(t *testing.T) {
		var doc *Document
		rm, err := doc.RoleMap(t.Context())
		if err != nil || !rm.CatalogUnknown || rm.State != Unknown || rm.Why != WhyMissing {
			t.Fatalf("got (%+v, %v)", rm, err)
		}
	})
	t.Run("non-dictionary catalog ref", func(t *testing.T) {
		doc := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /K [] >>", "42"))
		doc.PDF.CatalogRef = &pdf.Ref{Object: 5, Generation: 0}
		rm, err := doc.RoleMap(t.Context())
		if err != nil || !rm.CatalogUnknown || rm.State != Unknown || rm.Why != WhyUnreadable {
			t.Fatalf("got (%+v, %v)", rm, err)
		}
	})
	t.Run("missing catalog ref", func(t *testing.T) {
		doc := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /K [] >>"))
		doc.PDF.CatalogRef = &pdf.Ref{Object: 99, Generation: 0}
		rm, err := doc.RoleMap(t.Context())
		if err != nil || !rm.CatalogUnknown || rm.State != Unknown || rm.Why != WhyMissing {
			t.Fatalf("got (%+v, %v)", rm, err)
		}
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := pdftest.Serialize(tc.objects)
			if tc.damaged {
				data = damaged(data)
			}
			doc, err := Open(t.Context(), data)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			rm, err := doc.RoleMap(t.Context())
			if err != nil {
				t.Fatalf("RoleMap: %v", err)
			}
			if rm.State != tc.wantState || rm.RootPresent != tc.wantRoot ||
				rm.CatalogUnknown != tc.wantCatUnknown || rm.RootUnknown != tc.wantRootUnk ||
				rm.Why != tc.wantWhy || len(rm.Entries) != tc.wantEntries {
				t.Fatalf("got state=%v root=%v catUnk=%v rootUnk=%v why=%q entries=%d; want %v %v %v %v %q %d",
					rm.State, rm.RootPresent, rm.CatalogUnknown, rm.RootUnknown, rm.Why, len(rm.Entries),
					tc.wantState, tc.wantRoot, tc.wantCatUnknown, tc.wantRootUnk, tc.wantWhy, tc.wantEntries)
			}
		})
	}
}

func TestRoleMapGraphAnalyses(t *testing.T) {
	longName := strings.Repeat("a", maxName+1)
	doc := openRoleMapDoc(t, roleMapPDF(
		"<< /Type /StructTreeRoot /RoleMap << "+
			"/Good /P "+
			"/Chain /Good "+
			"/H7 /H6 "+
			"/Deep /H7 "+
			"/DeadH8 /H8 "+
			"/Dead1 /Dead2 /Dead2 /Missing "+
			"/Self /Self "+
			"/CycA /CycB /CycB /CycA "+
			"/Tail /CycA "+
			"/StdRemap /Span "+
			"/StdSelf /P "+ // non-standard key -> P
			"/P /Div /Div /P "+ // standard cycle
			"/ViaStdCycle /P "+
			"/Dup /P /Dup /Span "+
			"/BadVal 42 "+
			"/TailBad /BadVal "+
			"/LongVal /"+longName+" "+
			"/"+longName+" /P "+
			"/#45scaped /Span "+
			"/High#ff /P /High#fe /Span "+
			"/ /Span "+
			">> /K [] >>",
	))
	rm, err := doc.RoleMap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	bySource := map[string]*RoleMapEntry{}
	for _, e := range rm.Entries {
		bySource[e.Source] = e
	}

	assertEntry := func(src string, wantState State, wantLoop RoleMapLoopState, wantStd RoleMapStandardState, wantStdType, wantEndpoint, wantWhy string) {
		t.Helper()
		e := bySource[src]
		if e == nil {
			t.Fatalf("missing entry %q", src)
		}
		if e.State != wantState || e.LoopState != wantLoop || e.StandardState != wantStd ||
			e.StandardType != wantStdType || e.StandardEndpoint != wantEndpoint || e.Why != wantWhy {
			t.Errorf("entry %q: got state=%v loop=%v std=%v stdType=%q endpoint=%q why=%q; want %v %v %v %q %q %q",
				src, e.State, e.LoopState, e.StandardState, e.StandardType, e.StandardEndpoint, e.Why,
				wantState, wantLoop, wantStd, wantStdType, wantEndpoint, wantWhy)
		}
	}

	assertEntry("Good", Present, RoleMapTailToLoop, RoleMapReachesStandard, "P", "", "")
	assertEntry("Chain", Present, RoleMapTailToLoop, RoleMapReachesStandard, "P", "", "")
	assertEntry("H7", Present, RoleMapNoLoop, RoleMapReachesStandard, "H6", "", "")
	assertEntry("Deep", Present, RoleMapNoLoop, RoleMapReachesStandard, "H6", "", "")
	assertEntry("DeadH8", Present, RoleMapNoLoop, RoleMapUnmappedEndpoint, "", "H8", "")
	assertEntry("Dead1", Present, RoleMapNoLoop, RoleMapUnmappedEndpoint, "", "Missing", "")
	assertEntry("Dead2", Present, RoleMapNoLoop, RoleMapUnmappedEndpoint, "", "Missing", "")
	assertEntry("Self", Present, RoleMapInLoop, RoleMapCyclesCustom, "", "Self", "")
	assertEntry("CycA", Present, RoleMapInLoop, RoleMapCyclesCustom, "", "CycA", "")
	assertEntry("CycB", Present, RoleMapInLoop, RoleMapCyclesCustom, "", "CycA", "")
	assertEntry("Tail", Present, RoleMapTailToLoop, RoleMapCyclesCustom, "", "CycA", "")
	assertEntry("StdRemap", Present, RoleMapNoLoop, RoleMapReachesStandard, "Span", "", "")
	assertEntry("P", Present, RoleMapInLoop, RoleMapReachesStandard, "Div", "", "")
	assertEntry("Div", Present, RoleMapInLoop, RoleMapReachesStandard, "P", "", "")
	assertEntry("ViaStdCycle", Present, RoleMapTailToLoop, RoleMapReachesStandard, "P", "", "")
	assertEntry("Dup", Unknown, RoleMapLoopUnknown, RoleMapStandardUnknown, "", "", WhyDuplicateKey)
	assertEntry("BadVal", Unknown, RoleMapLoopUnknown, RoleMapStandardUnknown, "", "", WhyWrongType)
	assertEntry("TailBad", Present, RoleMapLoopUnknown, RoleMapStandardUnknown, "", "", "")
	if bySource["TailBad"].LoopWhy != WhyWrongType || bySource["TailBad"].StandardWhy != WhyWrongType {
		t.Errorf("TailBad propagated why = %q / %q, want %q", bySource["TailBad"].LoopWhy, bySource["TailBad"].StandardWhy, WhyWrongType)
	}
	assertEntry("LongVal", Unknown, RoleMapLoopUnknown, RoleMapStandardUnknown, "", "", WhyLongName)
	assertEntry(longName, Unknown, RoleMapLoopUnknown, RoleMapStandardUnknown, "", "", WhyLongName)
	assertEntry("Escaped", Present, RoleMapNoLoop, RoleMapReachesStandard, "Span", "", "")
	assertEntry("High\xff", Present, RoleMapTailToLoop, RoleMapReachesStandard, "P", "", "")
	assertEntry("High\xfe", Present, RoleMapNoLoop, RoleMapReachesStandard, "Span", "", "")
	assertEntry("", Present, RoleMapNoLoop, RoleMapReachesStandard, "Span", "", "")
}

func TestRoleMapTailThroughStandardIntoCustomCycle(t *testing.T) {
	cases := []struct {
		name    string
		roleMap string
		want    map[string]bool
	}{
		{
			name:    "H7->H6->A<->B tail-first",
			roleMap: "<< /H7 /H6 /H6 /A /A /B /B /A >>",
			want:    map[string]bool{"H7": true, "H6": false, "A": false, "B": false},
		},
		{
			name:    "H7->H6->A<->B cycle-first",
			roleMap: "<< /A /B /B /A /H6 /A /H7 /H6 >>",
			want:    map[string]bool{"H7": true, "H6": false, "A": false, "B": false},
		},
		{
			name:    "X->P->A<->B tail-first",
			roleMap: "<< /X /P /P /A /A /B /B /A >>",
			want:    map[string]bool{"X": true, "P": false, "A": false, "B": false},
		},
		{
			name:    "X->P->A<->B cycle-first",
			roleMap: "<< /A /B /B /A /P /A /X /P >>",
			want:    map[string]bool{"X": true, "P": false, "A": false, "B": false},
		},
		{
			name:    "multi-hop Custom->H7->H6->A<->B tail-first",
			roleMap: "<< /Custom /H7 /H7 /H6 /H6 /A /A /B /B /A >>",
			want:    map[string]bool{"Custom": true, "H7": true, "H6": false, "A": false, "B": false},
		},
		{
			name:    "multi-hop Custom->H7->H6->A<->B cycle-first",
			roleMap: "<< /A /B /B /A /H6 /A /H7 /H6 /Custom /H7 >>",
			want:    map[string]bool{"Custom": true, "H7": true, "H6": false, "A": false, "B": false},
		},
		{
			name:    "multi-hop Custom->H7->H6->A<->B joining at H6",
			roleMap: "<< /A /B /B /A /H6 /A /Custom /H7 /H7 /H6 >>",
			want:    map[string]bool{"Custom": true, "H7": true, "H6": false, "A": false, "B": false},
		},
		{
			name:    "multi-hop Custom->H7->H6->A<->B joining at cycle node A",
			roleMap: "<< /A /B /B /A /Custom /H7 /H7 /H6 /H6 /A >>",
			want:    map[string]bool{"Custom": true, "H7": true, "H6": false, "A": false, "B": false},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /RoleMap "+tc.roleMap+" /K [] >>"))
			rm, err := doc.RoleMap(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for _, e := range rm.Entries {
				if e.LoopState != RoleMapInLoop && e.LoopState != RoleMapTailToLoop {
					t.Fatalf("entry %s LoopState = %v, want in-loop or tail-to-loop", e.Source, e.LoopState)
				}
				got[e.Source] = e.LoopHasStandard
			}
			if len(got) != len(tc.want) {
				t.Fatalf("entries = %v, want %v", got, tc.want)
			}
			for k, want := range tc.want {
				if got[k] != want {
					t.Errorf("entry %s LoopHasStandard = %v, want %v", k, got[k], want)
				}
			}
		})
	}
}

func TestRoleMapStandardRemappedToUnmapped(t *testing.T) {
	doc := openRoleMapDoc(t, roleMapPDF(
		"<< /Type /StructTreeRoot /RoleMap << /X /P /P /Unmapped >> /K [] >>",
	))
	rm, err := doc.RoleMap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(rm.Entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(rm.Entries))
	}
	x, p := rm.Entries[0], rm.Entries[1]
	if x.StandardState != RoleMapReachesStandard || x.StandardType != "P" {
		t.Errorf("X: got %v %q, want reaches P", x.StandardState, x.StandardType)
	}
	if p.StandardState != RoleMapUnmappedEndpoint || p.StandardEndpoint != "Unmapped" {
		t.Errorf("P: got %v %q, want unmapped Unmapped", p.StandardState, p.StandardEndpoint)
	}
	st, stdType, _, _ := rm.ResolveStandard("X")
	if st != RoleMapReachesStandard || stdType != "P" {
		t.Errorf("ResolveStandard(X): got %v %q", st, stdType)
	}
	st, stdType, _, _ = rm.ResolveStandard("P")
	if st != RoleMapReachesStandard || stdType != "P" {
		t.Errorf("ResolveStandard(P): got %v %q", st, stdType)
	}
}

func TestRoleMapCancellationRetryAndReuse(t *testing.T) {
	doc := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /RoleMap 5 0 R /K [] >>", "<< /Custom /P >>"))
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if rm, err := doc.RoleMap(canceled); err != context.Canceled || rm != nil {
		t.Fatalf("canceled RoleMap = (%v, %v), want (nil, Canceled)", rm, err)
	}
	first, err := doc.RoleMap(t.Context())
	if err != nil || first.State != Present || len(first.Entries) != 1 {
		t.Fatalf("retry RoleMap = (%+v, %v)", first, err)
	}
	second, err := doc.RoleMap(t.Context())
	if err != nil || second != first {
		t.Fatalf("expected cached pointer reuse, got %p vs %p (%v)", first, second, err)
	}
}

func TestRoleMapEntryLimitAndStandardKeysAfterLimit(t *testing.T) {
	var custom100k strings.Builder
	custom100k.Grow(maxRoleMapEntries * 12)
	for i := range maxRoleMapEntries {
		fmt.Fprintf(&custom100k, "/C%d /P ", i)
	}
	base := custom100k.String()

	t.Run("custom entry after limit sets Truncated", func(t *testing.T) {
		doc := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /RoleMap 5 0 R /K [] >>", "<< "+base+"/CExtra /P >>"))
		rm, err := doc.RoleMap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if rm.State != Present || !rm.Truncated || len(rm.Entries) != maxRoleMapEntries || rm.TotalEntries != maxRoleMapEntries+1 {
			t.Fatalf("got state=%v truncated=%v entries=%d total=%d", rm.State, rm.Truncated, len(rm.Entries), rm.TotalEntries)
		}
	})

	t.Run("standard key after 100k custom entries is still inspected", func(t *testing.T) {
		doc := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /RoleMap 5 0 R /K [] >>", "<< "+base+"/P /Span >>"))
		rm, err := doc.RoleMap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if rm.State != Present || rm.Truncated || len(rm.Entries) != maxRoleMapEntries+1 || rm.TotalEntries != maxRoleMapEntries+1 {
			t.Fatalf("got state=%v truncated=%v entries=%d total=%d", rm.State, rm.Truncated, len(rm.Entries), rm.TotalEntries)
		}
		last := rm.Entries[len(rm.Entries)-1]
		if last.Source != "P" || last.Target != "Span" || last.State != Present {
			t.Fatalf("last entry = %+v, want P -> Span", last)
		}
	})

	t.Run("standard key after 100k+1 custom entries is inspected while Truncated stays true", func(t *testing.T) {
		doc := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /RoleMap 5 0 R /K [] >>", "<< "+base+"/CExtra /P /P /Span >>"))
		rm, err := doc.RoleMap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if rm.State != Present || !rm.Truncated || len(rm.Entries) != maxRoleMapEntries+1 || rm.TotalEntries != maxRoleMapEntries+2 {
			t.Fatalf("got state=%v truncated=%v entries=%d total=%d", rm.State, rm.Truncated, len(rm.Entries), rm.TotalEntries)
		}
		last := rm.Entries[len(rm.Entries)-1]
		if last.Source != "P" || last.Target != "Span" || last.State != Present {
			t.Fatalf("last entry = %+v, want P -> Span", last)
		}
	})
}

func TestRoleMapLongChainAndCycleBounded(t *testing.T) {
	const n = 20_000
	var chain, cycle strings.Builder
	for i := range n {
		fmt.Fprintf(&chain, "/C%d /C%d ", i, i+1)
		fmt.Fprintf(&cycle, "/L%d /L%d ", i, (i+1)%n)
	}
	fmt.Fprintf(&chain, "/C%d /P ", n)

	for _, tc := range []struct {
		name     string
		entries  string
		wantLoop RoleMapLoopState
		wantStd  RoleMapStandardState
	}{
		{"long-chain", chain.String(), RoleMapNoLoop, RoleMapReachesStandard},
		{"long-cycle", cycle.String(), RoleMapInLoop, RoleMapCyclesCustom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /RoleMap 5 0 R /K [] >>", "<< "+tc.entries+">>"))
			rm, err := doc.RoleMap(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if rm.State != Present || len(rm.Entries) < n {
				t.Fatalf("got state=%v entries=%d", rm.State, len(rm.Entries))
			}
			for _, e := range rm.Entries {
				if e.LoopState != tc.wantLoop || e.StandardState != tc.wantStd {
					t.Fatalf("%s: entry %s got loop=%v std=%v", tc.name, e.Source, e.LoopState, e.StandardState)
				}
			}
		})
	}
}

func TestRoleMapEntryIdentityStable(t *testing.T) {
	docA := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /RoleMap << /P /Span /Custom /Div >> /K [] >>"))
	docB := openRoleMapDoc(t, roleMapPDF("<< /Type /StructTreeRoot /RoleMap 5 0 R /K [] >>", "<< /Other /P /Custom /Div /P /Span >>"))
	rmA, err := docA.RoleMap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rmB, err := docB.RoleMap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	locA, idA, err := rmA.Entries[0].Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	locB, idB, err := rmB.Entries[2].Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if locA.On != rule.OnDocument || locA.Page != 0 || locA.Object != "4 0 R" {
		t.Fatalf("docA location = %+v", locA)
	}
	if locB.On != rule.OnDocument || locB.Page != 0 || locB.Object != "5 0 R" {
		t.Fatalf("docB location = %+v", locB)
	}
	if idA != idB {
		t.Fatalf("identity changed across renumbering/reordering: %+v vs %+v", idA, idB)
	}
}

func TestElementSourceTypeSeparatesOwnSFromRoleMap(t *testing.T) {
	// Valid empty S name with broken RoleMap entry vs missing S vs wrong-type S.
	doc := openRoleMapDoc(t, roleMapPDF(
		"<< /Type /StructTreeRoot /RoleMap << / 42 >> /K [5 0 R 6 0 R 7 0 R 8 0 R] >>",
		"<< /Type /StructElem /S / /P 4 0 R >>",
		"<< /Type /StructElem /P 4 0 R >>",
		"<< /Type /StructElem /S 42 /P 4 0 R >>",
		"<< /Type /StructElem /S /H7 /P 4 0 R >>",
	))
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Elements) != 4 {
		t.Fatalf("got %d elements, want 4", len(tree.Elements))
	}
	if name, why := tree.Elements[0].SourceType(); name != "" || why != "" {
		t.Errorf("empty S: got (%q, %q), want (\"\", \"\")", name, why)
	}
	if _, why := tree.Elements[1].SourceType(); why != WhyNoType {
		t.Errorf("missing S: got %q, want %q", why, WhyNoType)
	}
	if _, why := tree.Elements[2].SourceType(); why != WhyWrongType {
		t.Errorf("wrong-type S: got %q, want %q", why, WhyWrongType)
	}
	if name, why := tree.Elements[3].SourceType(); name != "H7" || why != "" {
		t.Errorf("H7: got (%q, %q), want (\"H7\", \"\")", name, why)
	}
	if tree.Elements[3].Type != "H7" || !tree.Elements[3].IsHeading() {
		t.Errorf("H7 heading interpretation changed: Type=%q IsHeading=%v", tree.Elements[3].Type, tree.Elements[3].IsHeading())
	}
}
