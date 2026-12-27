package structure

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func runIntegrityRule(t *testing.T, fn func(*facts.Document) (rule.Result, error), data []byte) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	res, err := fn(doc)
	if err != nil {
		t.Fatalf("rule error: %v", err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("Complete(%s): %v\nresult=%+v", res.RuleID, err, res)
	}
	// Quality rules never emit fail findings or failed counts.
	if res.Outcome == rule.OutcomeFail || res.Counts.Failed != 0 {
		t.Fatalf("%s is a quality rule and must never fail: %+v", res.RuleID, res)
	}
	for _, f := range res.Findings {
		if f.Outcome == rule.OutcomeFail {
			t.Fatalf("%s emitted fail finding: %+v", res.RuleID, f)
		}
	}
	return res
}

func runAllIntegrity(t *testing.T, objects []string) (parentTree, knowParent, wellFormed rule.Result) {
	t.Helper()
	data := pdftest.Serialize(objects)
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	run := func(fn func() (rule.Result, error)) rule.Result {
		r, err := fn()
		if err != nil {
			t.Fatalf("rule error: %v", err)
		}
		if err := r.Complete(t.Context()); err != nil {
			t.Fatalf("Complete(%s): %v", r.RuleID, err)
		}
		if r.Outcome == rule.OutcomeFail || r.Counts.Failed != 0 {
			t.Fatalf("%s is a quality rule and must never fail: %+v", r.RuleID, r)
		}
		return r
	}
	parentTree = run(func() (rule.Result, error) { return ParentTreeMatchesPages(t.Context(), doc) })
	knowParent = run(func() (rule.Result, error) { return StructureElementsKnowTheirParent(t.Context(), doc) })
	wellFormed = run(func() (rule.Result, error) { return StructureElementsWellFormed(t.Context(), doc) })
	return
}

func findingCodes(r rule.Result) []string {
	codes := make([]string, 0, len(r.Findings))
	for _, f := range r.Findings {
		codes = append(codes, string(f.Outcome)+":"+f.Code)
	}
	return codes
}

func readIntegrityRepoFile(t *testing.T, rel string) []byte {
	t.Helper()
	_, src, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(src), "..", "..", ".."))
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return data
}

func TestIntegritySplitBetweenKnowParentAndWellFormed(t *testing.T) {
	// Wrong-target /P (valid indirect dict ref to wrong parent) warns ONLY in
	// structure-elements-know-their-parent and passes in structure-elements-well-formed.
	pt, kp, wf := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /K [6 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R >>",
	})
	if pt.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("parent-tree: got %s, want not_applicable", pt.Outcome)
	}
	if kp.Outcome != rule.OutcomeWarn || kp.Counts != (rule.Counts{Passed: 1, Warned: 1}) ||
		!slices.Equal(findingCodes(kp), []string{"warn:element-parent-mismatch"}) {
		t.Fatalf("know-parent: got %s %+v %v", kp.Outcome, kp.Counts, findingCodes(kp))
	}
	if wf.Outcome != rule.OutcomePass || wf.Counts != (rule.Counts{Passed: 2}) {
		t.Fatalf("well-formed should not double-report wrong-target /P: got %s %+v %v", wf.Outcome, wf.Counts, findingCodes(wf))
	}

	// Missing /P warns in BOTH rules because Table 323 requires /P and parent-link
	// check cannot match a missing /P.
	_, kp2, wf2 := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /Document /K [] >>",
	})
	if kp2.Outcome != rule.OutcomeWarn || !slices.Equal(findingCodes(kp2), []string{"warn:element-parent-missing"}) {
		t.Fatalf("know-parent missing /P: got %s %v", kp2.Outcome, findingCodes(kp2))
	}
	if wf2.Outcome != rule.OutcomeWarn || !slices.Equal(findingCodes(wf2), []string{"warn:element-parent-missing"}) {
		t.Fatalf("well-formed missing /P: got %s %v", wf2.Outcome, findingCodes(wf2))
	}
}

func TestIntegrityMultipleFaultsAndUniqueIDs(t *testing.T) {
	// One element with missing /P, wrong /Type, missing /S, plus two MCR kids
	// both missing /MCID and two OBJR kids both missing /Obj -> all IDs unique.
	_, kp, wf := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /Wrong /Pg 3 0 R /K [<< /Type /MCR /Pg 3 0 R >> << /Type /MCR /Pg 3 0 R >> << /Type /OBJR >> << /Type /OBJR >>] >>",
	})
	if kp.Outcome != rule.OutcomeWarn || kp.Counts.Warned != 1 {
		t.Fatalf("know-parent: got %s %+v", kp.Outcome, kp.Counts)
	}
	wantWF := []string{
		"warn:element-parent-missing",
		"warn:element-type-invalid",
		"warn:element-role-missing",
		"warn:mcr-mcid-missing",
		"warn:mcr-mcid-missing",
		"warn:objr-obj-missing",
		"warn:objr-obj-missing",
	}
	if wf.Outcome != rule.OutcomeWarn || wf.Counts.Warned != 5 || !slices.Equal(findingCodes(wf), wantWF) {
		t.Fatalf("well-formed: got %s %+v %v, want Warned=5 %v", wf.Outcome, wf.Counts, findingCodes(wf), wantWF)
	}
}

func TestIntegrityIDsSurviveObjectRenumbering(t *testing.T) {
	// Same defect with object numbers shifted by inserting an unused dummy object.
	base := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [6 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /K [6 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0 1] >>",
	}
	shifted := []string{
		"<< /Type /Catalog /Pages 3 0 R /StructTreeRoot 5 0 R >>",
		"<< /Dummy true >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 3 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [6 0 R] /ParentTree << /Nums [0 [7 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 5 0 R /K [7 0 R] >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 4 0 R /K [0 1] >>",
	}
	pt1, kp1, _ := runAllIntegrity(t, base)
	pt2, kp2, _ := runAllIntegrity(t, shifted)
	if len(pt1.Findings) != 1 || len(pt2.Findings) != 1 || pt1.Findings[0].ID != pt2.Findings[0].ID {
		t.Fatalf("parent-tree finding ID moved on renumbering: %+v vs %+v", pt1.Findings, pt2.Findings)
	}
	if len(kp1.Findings) != 1 || len(kp2.Findings) != 1 || kp1.Findings[0].ID != kp2.Findings[0].ID {
		t.Fatalf("know-parent finding ID moved on renumbering: %+v vs %+v", kp1.Findings, kp2.Findings)
	}
}

func TestIntegrityParentTreeFormXObjectAndNumberTreeDefects(t *testing.T) {
	// Form XObject /Stm consistent -> pass.
	pt, kp, wf := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /Figure /P 4 0 R /K [<< /Type /MCR /Stm 6 0 R /Pg 3 0 R /MCID 0 >>] >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /StructParents 0", "/Figure << /MCID 0 >> BDC EMC"),
	})
	if pt.Outcome != rule.OutcomePass || pt.Counts.Passed != 1 {
		t.Fatalf("Form XObject MCR should pass: got %s %+v %v", pt.Outcome, pt.Counts, findingCodes(pt))
	}
	if kp.Outcome != rule.OutcomePass || wf.Outcome != rule.OutcomePass {
		t.Fatalf("expected pass for know-parent and well-formed: kp=%s wf=%s", kp.Outcome, wf.Outcome)
	}

	// Form XObject /Stm missing /StructParents -> warn stream-missing-struct-parents (deduped).
	ptMissing, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R 5 0 R]] >> >>",
		"<< /Type /StructElem /S /Figure /P 4 0 R /K [<< /Type /MCR /Stm 6 0 R /Pg 3 0 R /MCID 0 >> << /Type /MCR /Stm 6 0 R /Pg 3 0 R /MCID 1 >>] >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
	})
	if ptMissing.Outcome != rule.OutcomeWarn || !slices.Equal(findingCodes(ptMissing), []string{"warn:stream-missing-struct-parents"}) {
		t.Fatalf("expected deduplicated stream-missing-struct-parents, got %s %v", ptMissing.Outcome, findingCodes(ptMissing))
	}

	// Number tree defects: odd Nums, duplicate key, non-ascending keys, non-integer key, cycle.
	ptOdd, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [1 [5 0 R] 0 [5 0 R] 0 [5 0 R] (bad) [5 0 R] 9] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
	})
	codes := findingCodes(ptOdd)
	for _, want := range []string{
		"warn:parent-tree-nums-odd-length",
		"warn:parent-tree-keys-not-ascending",
		"warn:parent-tree-duplicate-key",
		"warn:parent-tree-key-wrong-type",
	} {
		if !slices.Contains(codes, want) {
			t.Fatalf("expected %s in %v", want, codes)
		}
	}
}

func TestIntegrityEscapesHostilePDFNamesAndPreservesWarningsWithUndecided(t *testing.T) {
	// Element with control characters in wrong /Type name + duplicate /P key + valid child.
	_, kp, wf := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R 6 0 R] >>",
		"<< /Type /Bad#0AName /S /P /P 4 0 R /P 4 0 R >>",
		"<< /Type /StructElem /S /P >>",
	})
	// kp: element 5 has duplicate /P (undecided) and element 6 has missing /P (warn) -> OutcomeWarn keeping both!
	if kp.Outcome != rule.OutcomeWarn || !slices.Equal(findingCodes(kp), []string{"undecided:duplicate-key", "warn:element-parent-missing"}) {
		t.Fatalf("know-parent should preserve warn alongside undecided: got %s %v", kp.Outcome, findingCodes(kp))
	}
	// wf: element 5's /Type name is escaped in Facts.
	foundEscaped := false
	for _, f := range wf.Findings {
		if f.Code == "element-type-invalid" {
			gotType, _ := f.Facts["type"].(string)
			if strings.Contains(gotType, "\n") || gotType != "Bad#0AName" {
				t.Fatalf("unescaped name in facts: %q", gotType)
			}
			foundEscaped = true
		}
	}
	if !foundEscaped {
		t.Fatalf("expected escaped element-type-invalid finding in %+v", wf.Findings)
	}
}

// storedReference is a stored file with references from elements to objects.
type storedReference struct {
	name        string
	path        string
	wantOutcome rule.Outcome
	wantWarned  int
	wantCode    string
}

func replayStoredReferences(t *testing.T, files []storedReference) {
	t.Helper()
	for _, tc := range files {
		t.Run(tc.name, func(t *testing.T) {
			data := readIntegrityRepoFile(t, tc.path)
			res := runIntegrityRule(t, func(d *facts.Document) (rule.Result, error) {
				return ParentTreeMatchesPages(t.Context(), d)
			}, data)
			if res.Outcome != tc.wantOutcome {
				t.Fatalf("got %s %+v %v, want %s", res.Outcome, res.Counts, findingCodes(res), tc.wantOutcome)
			}
			if tc.wantWarned > 0 && res.Counts.Warned != tc.wantWarned {
				t.Fatalf("got Warned=%d, want %d (codes=%v)", res.Counts.Warned, tc.wantWarned, findingCodes(res))
			}
			if tc.wantCode != "" && (len(res.Findings) == 0 || res.Findings[0].Code != tc.wantCode) {
				t.Fatalf("got findings %v, want code %s", findingCodes(res), tc.wantCode)
			}
		})
	}
}

func TestReplayStoredOBJRFixturesNatively(t *testing.T) {
	replayStoredReferences(t, []storedReference{
		{
			name:        "pattern resource also listed in Annots",
			path:        "internal/rules/structure/testdata/objr/ObjrPatternTarget-ad4bcdac.pdf",
			wantOutcome: rule.OutcomePass,
		},
		{
			name:        "extgstate resource also listed in Annots",
			path:        "internal/rules/structure/testdata/objr/ObjrExtGStateTarget-fccadf63.pdf",
			wantOutcome: rule.OutcomePass,
		},
	})
}

func TestIntegrityBrokenPageTreeYieldsUndecidedForUnlistedAnnot(t *testing.T) {
	// PageCountMismatch (Count 2 with 1 kid) -> an annotation not on page 1 may
	// sit on the missing page, so parent-tree-matches-pages reports undecided
	// instead of falsely warning objr-annotation-not-on-page.
	pt, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if pt.Outcome != rule.OutcomeUndecided || !slices.Equal(findingCodes(pt), []string{"undecided:annotation-pages-unresolved"}) {
		t.Fatalf("expected undecided:annotation-pages-unresolved, got %s %v", pt.Outcome, findingCodes(pt))
	}

	// Duplicate Catalog /Pages key -> same undecided behavior.
	ptDupPages, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if ptDupPages.Outcome != rule.OutcomeUndecided || !slices.Equal(findingCodes(ptDupPages), []string{"undecided:annotation-pages-unresolved"}) {
		t.Fatalf("expected undecided:annotation-pages-unresolved with duplicate /Pages, got %s %v", ptDupPages.Outcome, findingCodes(ptDupPages))
	}

	// Duplicate /Pages /Kids -> same undecided behavior.
	ptDupKids, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if ptDupKids.Outcome != rule.OutcomeUndecided || !slices.Equal(findingCodes(ptDupKids), []string{"undecided:annotation-pages-unresolved"}) {
		t.Fatalf("expected undecided:annotation-pages-unresolved with duplicate /Pages /Kids, got %s %v", ptDupKids.Outcome, findingCodes(ptDupKids))
	}

	// Indirect ref chain in /Annots (7 0 R -> 6 0 R) -> passes cleanly.
	ptChain, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [7 0 R] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /Pg 3 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
		"6 0 R",
	})
	if ptChain.Outcome != rule.OutcomePass || ptChain.Counts.Passed != 1 {
		t.Fatalf("expected pass for indirect ref chain in /Annots, got %s %+v %v", ptChain.Outcome, ptChain.Counts, findingCodes(ptChain))
	}
}

func TestIntegrityRootKGapsMakeParentTreeUndecided(t *testing.T) {
	// Duplicate /K on StructTreeRoot -> parent-tree-matches-pages must be undecided (not not_applicable).
	ptDup, kpDup, wfDup := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
	})
	if ptDup.Outcome != rule.OutcomeUndecided || !slices.Equal(findingCodes(ptDup), []string{"undecided:duplicate-key"}) {
		t.Fatalf("duplicate root /K parent-tree: got %s %v, want undecided:duplicate-key", ptDup.Outcome, findingCodes(ptDup))
	}
	if kpDup.Outcome != rule.OutcomeUndecided || wfDup.Outcome != rule.OutcomeUndecided {
		t.Fatalf("duplicate root /K kp/wf: got kp=%s wf=%s", kpDup.Outcome, wfDup.Outcome)
	}

	// Unreadable root kid (self-referencing indirect ref loop 6 0 R -> 6 0 R) beside a passing element.
	ptUnread, kpUnread, wfUnread := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R 6 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"6 0 R",
	})
	if ptUnread.Outcome != rule.OutcomeUndecided || ptUnread.Counts.Passed != 1 || !slices.Equal(findingCodes(ptUnread), []string{"undecided:object-unreadable"}) {
		t.Fatalf("unreadable root kid parent-tree: got %s %+v %v", ptUnread.Outcome, ptUnread.Counts, findingCodes(ptUnread))
	}
	if kpUnread.Outcome != rule.OutcomeUndecided || wfUnread.Outcome != rule.OutcomeUndecided {
		t.Fatalf("unreadable root kid kp/wf: got kp=%s wf=%s", kpUnread.Outcome, wfUnread.Outcome)
	}
}

func TestIntegrityDuplicateMCIDAndIndirectScalarOBJRAndDuplicatePgType(t *testing.T) {
	// Element 5 passes + element 6 has MCR with duplicate /MCID -> parent-tree-matches-pages must be undecided.
	ptMCID, _, wfMCID := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R 6 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [<< /Type /MCR /MCID 0 /MCID 1 >>] >>",
	})
	if ptMCID.Outcome != rule.OutcomeUndecided || ptMCID.Counts.Passed != 1 || !slices.Equal(findingCodes(ptMCID), []string{"undecided:duplicate-key"}) {
		t.Fatalf("duplicate MCR /MCID parent-tree: got %s %+v %v", ptMCID.Outcome, ptMCID.Counts, findingCodes(ptMCID))
	}
	if wfMCID.Outcome != rule.OutcomeUndecided || !slices.Contains(findingCodes(wfMCID), "undecided:mcr-mcid-duplicate-key") {
		t.Fatalf("duplicate MCR /MCID well-formed: got %s %v", wfMCID.Outcome, findingCodes(wfMCID))
	}

	// Indirect scalar (42) and indirect array ([1 2]) OBJR /Obj -> warn objr-obj-wrong-type in well-formed.
	_, _, wfObj := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >> << /Type /OBJR /Obj 7 0 R >>] >>",
		"42",
		"[1 2]",
	})
	if wfObj.Outcome != rule.OutcomeWarn || !slices.Equal(findingCodes(wfObj), []string{"warn:objr-obj-wrong-type", "warn:objr-obj-wrong-type"}) {
		t.Fatalf("indirect scalar/array OBJR /Obj: got %s %v", wfObj.Outcome, findingCodes(wfObj))
	}
	if wfObj.Findings[0].Facts["value_kind"] != "integer" || wfObj.Findings[1].Facts["value_kind"] != "array" {
		t.Fatalf("unexpected value_kind facts: %+v %+v", wfObj.Findings[0].Facts, wfObj.Findings[1].Facts)
	}

	// Unindexed /Pg dict with duplicate /Type -> undecided (not false warn).
	ptPg, _, wfPg := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 6 0 R /K [0] >>",
		"<< /Type /Page /Type /Page >>",
	})
	if ptPg.Outcome != rule.OutcomeUndecided || !slices.Equal(findingCodes(ptPg), []string{"undecided:duplicate-key"}) {
		t.Fatalf("duplicate /Type on unindexed /Pg parent-tree: got %s %v", ptPg.Outcome, findingCodes(ptPg))
	}
	if wfPg.Outcome != rule.OutcomeUndecided || !slices.Equal(findingCodes(wfPg), []string{"undecided:element-pg-duplicate-key"}) {
		t.Fatalf("duplicate /Type on unindexed /Pg well-formed: got %s %v", wfPg.Outcome, findingCodes(wfPg))
	}

	// Null key in ParentTree /Nums -> value_kind is "null", not "".
	ptNullKey, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [null [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
	})
	if ptNullKey.Outcome != rule.OutcomeWarn || len(ptNullKey.Findings) == 0 || ptNullKey.Findings[0].Code != "parent-tree-key-wrong-type" || ptNullKey.Findings[0].Facts["value_kind"] != "null" {
		t.Fatalf("expected value_kind=null on null ParentTree key, got %+v", ptNullKey.Findings)
	}

	// Unlisted OBJR dict with duplicate /Type -> undecided objr-target-class-duplicate-key.
	ptOBJRDup, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Type /Annot /StructParent 0 >>",
	})
	if ptOBJRDup.Outcome != rule.OutcomeUndecided || !slices.Equal(findingCodes(ptOBJRDup), []string{"undecided:objr-target-class-duplicate-key"}) {
		t.Fatalf("expected undecided:objr-target-class-duplicate-key, got %s %v", ptOBJRDup.Outcome, findingCodes(ptOBJRDup))
	}
}

func TestIntegrityOBJRWrongPageUnreadDeclaredPageAndCappedAnnotPages(t *testing.T) {
	// Page 1 has duplicate /Annots, Page 2 lists annotation 7 0 R, and OBJR
	// declares /Pg = Page 1 -> must be undecided, never warn objr-annotation-wrong-page.
	ptUnread, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [7 0 R] /Annots [] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [7 0 R] >>",
		"<< /Type /StructTreeRoot /K [6 0 R] /ParentTree << /Nums [0 6 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 5 0 R /Pg 3 0 R /K [<< /Type /OBJR /Obj 7 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if ptUnread.Outcome != rule.OutcomeUndecided || !slices.Equal(findingCodes(ptUnread), []string{"undecided:annotation-pages-unresolved"}) {
		t.Fatalf("unread declared page with annot on page 2: expected undecided:annotation-pages-unresolved, got %s %v", ptUnread.Outcome, findingCodes(ptUnread))
	}

	// Control: Page 1 has duplicate /Annots, Page 2 lists 8 0 R, Page 3 cleanly has /Annots [],
	// and OBJR declares /Pg = Page 3 -> Page 3 WAS read cleanly, so warn objr-annotation-wrong-page.
	ptReadOther, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [8 0 R] /Annots [] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [8 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [] >>",
		"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 7 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 6 0 R /Pg 5 0 R /K [<< /Type /OBJR /Obj 8 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if ptReadOther.Outcome != rule.OutcomeWarn || !slices.Equal(findingCodes(ptReadOther), []string{"warn:objr-annotation-wrong-page"}) {
		t.Fatalf("cleanly read declared page 3 when page 1 has dup /Annots: expected warn:objr-annotation-wrong-page, got %s %v", ptReadOther.Outcome, findingCodes(ptReadOther))
	}

	// Shared /Annots across 30 pages while OBJR declares page 31 -> annotation_pages
	// in finding facts is capped to 20 with total=30 and truncated=true.
	const sharedPages = 30
	// Objects: 1=Catalog, 2=Pages, 3=StructTreeRoot, 4=StructElem, 5=Annot, 6=shared Annots,
	// 7..36 = pages 1..30 sharing /Annots 6 0 R, 37 = page 31 without /Annots.
	var kids strings.Builder
	for i := range sharedPages + 1 {
		fmt.Fprintf(&kids, "%d 0 R ", 7+i)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), sharedPages+1),
		"<< /Type /StructTreeRoot /K [4 0 R] /ParentTree << /Nums [0 4 0 R] >> >>",
		fmt.Sprintf("<< /Type /StructElem /S /Link /P 3 0 R /Pg %d 0 R /K [<< /Type /OBJR /Obj 5 0 R >>] >>", 7+sharedPages),
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
		"[5 0 R]",
	}
	for range sharedPages {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots 6 0 R >>")
	}
	objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>")

	ptCapped, _, _ := runAllIntegrity(t, objs)
	if ptCapped.Outcome != rule.OutcomeWarn || !slices.Equal(findingCodes(ptCapped), []string{"warn:objr-annotation-wrong-page"}) {
		t.Fatalf("capped annot pages: expected warn:objr-annotation-wrong-page, got %s %v", ptCapped.Outcome, findingCodes(ptCapped))
	}
	gotFacts := ptCapped.Findings[0].Facts
	pages, ok := gotFacts["annotation_pages"].([]int)
	if !ok || len(pages) != 20 {
		t.Fatalf("expected annotation_pages capped to 20 ints, got %T %v", gotFacts["annotation_pages"], gotFacts["annotation_pages"])
	}
	if gotFacts["annotation_pages_total"] != sharedPages || gotFacts["annotation_pages_truncated"] != true {
		t.Fatalf("expected annotation_pages_total=%d and truncated=true, got %+v", sharedPages, gotFacts)
	}
}

func TestIntegrityNestedKArraysAndWrongTypeKidRecordGaps(t *testing.T) {
	// Input A: Root /K [[5 0 R]] where 5 0 R has bad /P and unmapped MCID.
	// Neither know-their-parent nor parent-tree-matches-pages may return pass/not_applicable.
	ptA, kpA, wfA := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [[5 0 R]] /ParentTree << /Nums [] >> >>",
		"<< /Type /StructElem /S /P /P 3 0 R /Pg 3 0 R /K [0] >>",
	})
	if ptA.Outcome != rule.OutcomeUndecided {
		t.Fatalf("root nested /K array parent-tree: got %s %v, want undecided", ptA.Outcome, findingCodes(ptA))
	}
	if kpA.Outcome != rule.OutcomeUndecided {
		t.Fatalf("root nested /K array know-their-parent: got %s %v, want undecided", kpA.Outcome, findingCodes(kpA))
	}
	if wfA.Outcome != rule.OutcomeWarn || !slices.Contains(findingCodes(wfA), "warn:root-kid-not-element") {
		t.Fatalf("root nested /K array well-formed: got %s %v, want warn with root-kid-not-element", wfA.Outcome, findingCodes(wfA))
	}

	// Input B: Element /K [[6 0 R 0]] where 6 0 R has bad /P.
	ptB, kpB, wfB := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /Pg 3 0 R /K [[6 0 R 0]] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
	})
	if ptB.Outcome != rule.OutcomeUndecided {
		t.Fatalf("element nested /K array parent-tree: got %s %v, want undecided", ptB.Outcome, findingCodes(ptB))
	}
	if kpB.Outcome != rule.OutcomeUndecided {
		t.Fatalf("element nested /K array know-their-parent: got %s %v, want undecided", kpB.Outcome, findingCodes(kpB))
	}
	if wfB.Outcome != rule.OutcomeWarn || !slices.Contains(findingCodes(wfB), "warn:kid-invalid-type") {
		t.Fatalf("element nested /K array well-formed: got %s %v, want warn with kid-invalid-type", wfB.Outcome, findingCodes(wfB))
	}

	// Input C: Wrong /Type /Foo kid with its own /K hiding a child element.
	ptC, kpC, wfC := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /K [6 0 R] >>",
		"<< /Type /Foo /K [7 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
	})
	if ptC.Outcome != rule.OutcomeUndecided {
		t.Fatalf("/Type /Foo kid with /K parent-tree: got %s %v, want undecided", ptC.Outcome, findingCodes(ptC))
	}
	if kpC.Outcome != rule.OutcomeUndecided {
		t.Fatalf("/Type /Foo kid with /K know-their-parent: got %s %v, want undecided", kpC.Outcome, findingCodes(kpC))
	}
	if wfC.Outcome != rule.OutcomeWarn || !slices.Contains(findingCodes(wfC), "warn:kid-type-invalid") {
		t.Fatalf("/Type /Foo kid with /K well-formed: got %s %v, want warn with kid-type-invalid", wfC.Outcome, findingCodes(wfC))
	}
}

func TestIntegrityOBJRDeclaredPageZeroNeverPasses(t *testing.T) {
	// 1. OBJR duplicate /Pg -> undecided (never pass).
	pt1, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R /Pg 3 0 R /Pg 3 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if pt1.Outcome != rule.OutcomeUndecided || pt1.Counts.Passed != 0 {
		t.Fatalf("OBJR duplicate /Pg: got %s %+v %v, want undecided with 0 passed", pt1.Outcome, pt1.Counts, findingCodes(pt1))
	}

	// 2. Owning element duplicate /Pg (inherited by OBJR without /Pg) -> undecided (never pass).
	pt2, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /Pg 3 0 R /Pg 3 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if pt2.Outcome != rule.OutcomeUndecided || pt2.Counts.Passed != 0 {
		t.Fatalf("element duplicate /Pg inherited by OBJR: got %s %+v %v, want undecided with 0 passed", pt2.Outcome, pt2.Counts, findingCodes(pt2))
	}

	// 3. OBJR /Pg pointing to non-page dict -> warn (never pass).
	pt3, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R /Pg 1 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
	})
	if pt3.Outcome != rule.OutcomeWarn || pt3.Counts.Passed != 0 || !slices.Equal(findingCodes(pt3), []string{"warn:objr-pg-not-page"}) {
		t.Fatalf("OBJR /Pg non-page: got %s %+v %v, want warn:objr-pg-not-page", pt3.Outcome, pt3.Counts, findingCodes(pt3))
	}

	// 4. OBJR /Pg pointing to unlisted /Type /Page outside page tree -> warn when page tree complete,
	// undecided when page tree incomplete (never pass).
	pt4, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R /Pg 7 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
		"<< /Type /Page /MediaBox [0 0 100 100] >>",
	})
	if pt4.Outcome != rule.OutcomeWarn || pt4.Counts.Passed != 0 || !slices.Equal(findingCodes(pt4), []string{"warn:objr-pg-not-in-page-tree"}) {
		t.Fatalf("OBJR /Pg unlisted Page (complete page tree): got %s %+v %v, want warn:objr-pg-not-in-page-tree", pt4.Outcome, pt4.Counts, findingCodes(pt4))
	}

	pt4Inc, _, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R /Pg 7 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
		"<< /Type /Page /MediaBox [0 0 100 100] >>",
	})
	if pt4Inc.Outcome != rule.OutcomeUndecided || pt4Inc.Counts.Passed != 0 {
		t.Fatalf("OBJR /Pg unlisted Page (incomplete page tree): got %s %+v %v, want undecided", pt4Inc.Outcome, pt4Inc.Counts, findingCodes(pt4Inc))
	}
}

func TestIntegrityMCRWithStmOmitsLocationMCIDs(t *testing.T) {
	// MCR with /Stm and a defect (missing /Type /MCR) must not populate Location.MCIDs.
	_, _, wf := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [<< /MCID 7 /Stm 6 0 R >>] >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /StructParents 0", ""),
	})
	if wf.Outcome != rule.OutcomeWarn || len(wf.Findings) == 0 {
		t.Fatalf("expected warn for MCR missing /Type, got %s %+v", wf.Outcome, wf.Findings)
	}
	loc, _, err := wf.Findings[0].Target.Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(loc.MCIDs) != 0 {
		t.Fatalf("MCR with /Stm must not populate Location.MCIDs, got %v", loc.MCIDs)
	}
}

func TestIntegritySharedAncestorKArrayRecordsGapAndPreventsFalsePass(t *testing.T) {
	// Variant 1: Direct shared /K array (/K 8 0 R) hiding a bad /P link under child 6.
	// Root -> 5 (/K 8 0 R), 8 0 obj = [6 0 R 7 0 R], 6 (/K 8 0 R, /P 5 0 R), 7 (/P 5 0 R).
	// Because 6's /K repeats ancestor 5's array 8 0 R, 7 is a child of 6 with /P = 5 (mismatch)
	// that was skipped -> know-their-parent must be undecided (never pass), while well-formed warns cycle.
	_, kpDirectP, wfDirectP := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /K 8 0 R >>",
		"<< /Type /StructElem /S /Sect /P 5 0 R /K 8 0 R >>",
		"<< /Type /StructElem /S /P /P 5 0 R >>",
		"[6 0 R 7 0 R]",
	})
	if kpDirectP.Outcome != rule.OutcomeUndecided {
		t.Fatalf("direct ancestor /K array (bad /P): know-their-parent got %s %v, want undecided", kpDirectP.Outcome, findingCodes(kpDirectP))
	}
	if wfDirectP.Outcome != rule.OutcomeWarn || !slices.Contains(findingCodes(wfDirectP), "warn:structure-tree-cycle") {
		t.Fatalf("direct ancestor /K array (bad /P): well-formed got %s %v, want warn with structure-tree-cycle", wfDirectP.Outcome, findingCodes(wfDirectP))
	}

	// Variant 2: Direct shared /K array (/K 8 0 R) hiding MCID 0 under child 6
	// when ParentTree maps MCID 0 to 5 0 R -> parent-tree-matches-pages must be undecided (never pass).
	ptDirectMCID, _, wfDirectMCID := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /Pg 3 0 R /K 8 0 R >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K 8 0 R >>",
		"<< /Type /StructElem /S /Span /P 5 0 R >>",
		"[6 0 R 0]",
	})
	if ptDirectMCID.Outcome != rule.OutcomeUndecided {
		t.Fatalf("direct ancestor /K array (MCID): parent-tree got %s %v, want undecided", ptDirectMCID.Outcome, findingCodes(ptDirectMCID))
	}
	if wfDirectMCID.Outcome != rule.OutcomeWarn || !slices.Contains(findingCodes(wfDirectMCID), "warn:structure-tree-cycle") {
		t.Fatalf("direct ancestor /K array (MCID): well-formed got %s %v, want warn with structure-tree-cycle", wfDirectMCID.Outcome, findingCodes(wfDirectMCID))
	}

	// Variant 3: Nested ancestor /K array (/K [8 0 R]) hiding a bad /P link under child 6.
	_, kpNestedP, wfNestedP := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /K 8 0 R >>",
		"<< /Type /StructElem /S /Sect /P 5 0 R /K [8 0 R] >>",
		"<< /Type /StructElem /S /P /P 5 0 R >>",
		"[6 0 R 7 0 R]",
	})
	if kpNestedP.Outcome != rule.OutcomeUndecided {
		t.Fatalf("nested ancestor /K array (bad /P): know-their-parent got %s %v, want undecided", kpNestedP.Outcome, findingCodes(kpNestedP))
	}
	if wfNestedP.Outcome != rule.OutcomeWarn || !slices.Contains(findingCodes(wfNestedP), "warn:structure-tree-cycle") {
		t.Fatalf("nested ancestor /K array (bad /P): well-formed got %s %v, want warn with structure-tree-cycle", wfNestedP.Outcome, findingCodes(wfNestedP))
	}

	// Variant 4: Nested ancestor /K array (/K [8 0 R]) hiding MCID 0 under child 6.
	ptNestedMCID, _, wfNestedMCID := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /Pg 3 0 R /K 8 0 R >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K [8 0 R] >>",
		"<< /Type /StructElem /S /Span /P 5 0 R >>",
		"[6 0 R 0]",
	})
	if ptNestedMCID.Outcome != rule.OutcomeUndecided {
		t.Fatalf("nested ancestor /K array (MCID): parent-tree got %s %v, want undecided", ptNestedMCID.Outcome, findingCodes(ptNestedMCID))
	}
	if wfNestedMCID.Outcome != rule.OutcomeWarn || !slices.Contains(findingCodes(wfNestedMCID), "warn:structure-tree-cycle") {
		t.Fatalf("nested ancestor /K array (MCID): well-formed got %s %v, want warn with structure-tree-cycle", wfNestedMCID.Outcome, findingCodes(wfNestedMCID))
	}
}

func TestIntegrityMCRUnknownPageOmitsMCIDsAndContradictoryTypedKidsRecordGaps(t *testing.T) {
	// MCR whose own /Pg points to Catalog (non-page -> unknown page) on an element
	// that has /Pg = Page 1: neither parent-tree nor well-formed may attach Location.MCIDs
	// to page 1 for the invalid MCR.
	ptMCR, _, wfMCR := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 6 0 R >> >> /Contents 7 0 R /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0 << /Type /MCR /MCID 7 /Pg 1 0 R >>] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", "/P <</MCID 0>> BDC BT /F1 12 Tf (Hello) Tj ET EMC"),
	})
	if ptMCR.Outcome != rule.OutcomeWarn || len(ptMCR.Findings) == 0 {
		t.Fatalf("MCR non-page /Pg parent-tree: got %s %v", ptMCR.Outcome, findingCodes(ptMCR))
	}
	locPT, _, err := ptMCR.Findings[0].Target.Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(locPT.MCIDs) != 0 {
		t.Fatalf("parent-tree MCR with unknown page must not populate Location.MCIDs, got %v (page=%d)", locPT.MCIDs, locPT.Page)
	}
	if wfMCR.Outcome != rule.OutcomeWarn || len(wfMCR.Findings) == 0 {
		t.Fatalf("MCR non-page /Pg well-formed: got %s %v", wfMCR.Outcome, findingCodes(wfMCR))
	}
	locWF, _, err := wfMCR.Findings[0].Target.Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(locWF.MCIDs) != 0 {
		t.Fatalf("well-formed MCR with unknown page must not populate Location.MCIDs, got %v (page=%d)", locWF.MCIDs, locWF.Page)
	}

	// Contradictory /Type /OBJR with /S /Sect /K [7 0 R] under an element:
	// know-their-parent and parent-tree-matches-pages must not return pass/not_applicable.
	ptOBJRK, kpOBJRK, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 [5 0 R]] >> >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /K [6 0 R] >>",
		"<< /Type /OBJR /S /Sect /K [7 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
	})
	if ptOBJRK.Outcome != rule.OutcomeUndecided {
		t.Fatalf("contradictory /Type /OBJR with /K parent-tree: got %s %v, want undecided", ptOBJRK.Outcome, findingCodes(ptOBJRK))
	}
	if kpOBJRK.Outcome != rule.OutcomeUndecided {
		t.Fatalf("contradictory /Type /OBJR with /K know-their-parent: got %s %v, want undecided", kpOBJRK.Outcome, findingCodes(kpOBJRK))
	}

	// Contradictory /Type /MCR with /K [5 0 R] under StructTreeRoot:
	ptRootMCR, kpRootMCR, _ := runAllIntegrity(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K [<< /Type /MCR /K [5 0 R] >>] /ParentTree << /Nums [] >> >>",
		"<< /Type /StructElem /S /P /P 3 0 R /Pg 3 0 R /K [0] >>",
	})
	if ptRootMCR.Outcome != rule.OutcomeUndecided {
		t.Fatalf("root /Type /MCR with /K parent-tree: got %s %v, want undecided", ptRootMCR.Outcome, findingCodes(ptRootMCR))
	}
	if kpRootMCR.Outcome != rule.OutcomeUndecided {
		t.Fatalf("root /Type /MCR with /K know-their-parent: got %s %v, want undecided", kpRootMCR.Outcome, findingCodes(kpRootMCR))
	}
}
