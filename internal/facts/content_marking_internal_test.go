package facts

import (
	"fmt"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestContentMarkingBudgetHitInAncestorWalkMarksAllRulesUndecided(t *testing.T) {
	// Single-page PDF:
	// 1) /Artifact BMC 0 0 1 1 re f EMC -> records 1 passing leaf and 1 passing artifact.
	// 2) /P << /MCID 0 >> BDC EMC -> triggers elementReachesRoot over a 20-hop /Div chain.
	// 3) 0 0 2 2 re f -> untagged path that scanStream skips once r.budgetHit becomes true.
	// Tuning r.steps so exhaustion happens inside elementReachesRoot must record
	// WhyContentLimit on all three gap lists rather than leaving 01-005 / 01-003 as pass.
	const chainDepth = 20
	deepest := 5 + chainDepth
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		fmt.Sprintf("<< /Type /StructTreeRoot /K 6 0 R /ParentTree << /Nums [0 [%d 0 R]] >> >>", deepest),
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 5 0 R >>",
		pdftest.Stream("", "/Artifact BMC 0 0 1 1 re f EMC /P << /MCID 0 >> BDC EMC 0 0 2 2 re f"),
	}
	for i := 0; i < chainDepth; i++ {
		parent := 3
		if i > 0 {
			parent = 6 + i - 1
		}
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /Div /P %d 0 R >>", parent))
	}

	doc, err := Open(t.Context(), pdftest.Serialize(objs))
	if err != nil {
		t.Fatal(err)
	}

	hasLimit := func(gaps []ContentMarkingGap) bool {
		for _, g := range gaps {
			if g.Page == 1 && g.Why == WhyContentLimit {
				return true
			}
		}
		return false
	}

	// Sweep small budgets so every exhaustion point (including inside the 20-hop
	// elementReachesRoot walk) is verified: whenever budgetHit fires while the
	// trailing untagged path was skipped, all three gap lists must carry
	// WhyContentLimit so 01-005 and 01-003 can never falsely pass.
	checkedAncestorHit := false
	for budget := 1; budget <= 120; budget++ {
		r := newContentMarkingReader(t.Context(), doc.PDF, budget)
		r.loadParentTree()
		r.walkPage(1, doc.PDF.Pages[0].ObjectRef)
		if !r.budgetHit {
			continue
		}
		if r.out.LeavesPassed == 1 && r.out.ArtifactsPassed == 1 && r.out.LeavesFailed == 0 && hasLimit(r.out.TaggedInArtifactGaps) {
			checkedAncestorHit = true
		}
		if !hasLimit(r.out.UntaggedGaps) {
			t.Fatalf("budget=%d: 01-005 falsely passed after budgetHit: passed=%d gaps=%+v",
				budget, r.out.LeavesPassed, r.out.UntaggedGaps)
		}
		if !hasLimit(r.out.ArtifactInTaggedGaps) {
			t.Fatalf("budget=%d: 01-003 falsely passed after budgetHit: passed=%d gaps=%+v",
				budget, r.out.ArtifactsPassed, r.out.ArtifactInTaggedGaps)
		}
		if !hasLimit(r.out.TaggedInArtifactGaps) {
			t.Fatalf("budget=%d: 01-004 missing WhyContentLimit after budgetHit: gaps=%+v",
				budget, r.out.TaggedInArtifactGaps)
		}
	}
	if !checkedAncestorHit {
		t.Fatal("failed to trigger budget exhaustion inside elementReachesRoot")
	}
}
