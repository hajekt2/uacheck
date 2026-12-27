package structure_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/structure"
)

func openDoc(t *testing.T, data []byte) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func runAndValidate(t *testing.T, fn func(context.Context, *facts.Document) (rule.Result, error), data []byte) rule.Result {
	t.Helper()
	doc := openDoc(t, data)
	res, err := fn(t.Context(), doc)
	if err != nil {
		t.Fatalf("rule returned error: %v", err)
	}
	for i := range res.Findings {
		if res.Findings[i].RuleID == "" {
			res.Findings[i].RuleID = res.RuleID
		}
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("result Complete/Validate failed: %v (result=%+v)", err, res)
	}
	return res
}

// buildMarkingPDF creates a 1-page PDF with StructTreeRoot (obj 3), Document (obj 4),
// Page 1 (obj 5), Contents (obj 6), P (obj 7, MCID 0), and an optional Image XObject (obj 8).
func buildMarkingPDF(content string, extraRes, rootOverride, docKids, elem7 string, extraObjs ...string) []byte {
	if rootOverride == "" {
		rootOverride = "<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [7 0 R]] >> >>"
	}
	if docKids == "" {
		docKids = "[7 0 R]"
	}
	if elem7 == "" {
		elem7 = "<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R /K 0 >>"
	}
	img := pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", "\x80")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		rootOverride,
		"<< /Type /StructElem /S /Document /P 3 0 R /K " + docKids + " >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 6 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> /XObject << /Im0 8 0 R >> %s >> >>", extraRes),
		pdftest.Stream("", content),
		elem7,
		img,
	}
	objs = append(objs, extraObjs...)
	return pdftest.Serialize(objs)
}

func buildContainerPDF(roleMap string, elems ...string) []byte {
	var rootKids []string
	// Objects: 1=Catalog, 2=Pages, 3=StructTreeRoot, 4=Page, 5=Contents, 6..=elems
	for i := range elems {
		rootKids = append(rootKids, fmt.Sprintf("%d 0 R", 6+i))
	}
	rmEntry := ""
	if roleMap != "" {
		rmEntry = " /RoleMap " + roleMap
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		fmt.Sprintf("<< /Type /StructTreeRoot%s /K [%s] /ParentTree << /Nums [0 [6 0 R]] >> >>", rmEntry, strings.Join(rootKids, " ")),
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 5 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> >> >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC BT /F1 12 Tf (SecretText) Tj ET EMC"),
	}
	objs = append(objs, elems...)
	return pdftest.Serialize(objs)
}

func TestContentMarkingPDFs(t *testing.T) {
	type expectation struct {
		id      string
		ruleFn  func(context.Context, *facts.Document) (rule.Result, error)
		data    []byte
		outcome rule.Outcome
		counts  rule.Counts
	}
	containerElem := func(role, kids string) string {
		return fmt.Sprintf("<< /Type /StructElem /S /%s /P 3 0 R /Pg 4 0 R /K %s >>", role, kids)
	}
	unknownParentTree := "<< /Type /StructTreeRoot /K 4 0 R /ParentTree 42 >>"

	cases := []expectation{
		// content-tagged-or-artifact
		{"text-outside-marked", structure.ContentTaggedOrArtifact, buildMarkingPDF("BT /F1 12 Tf (Hi) Tj ET", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"text-inside-artifact", structure.ContentTaggedOrArtifact, buildMarkingPDF("/Artifact BMC BT /F1 12 Tf (Hi) Tj ET EMC", "", "", "", ""), rule.OutcomePass, rule.Counts{Passed: 1}},
		{"text-inside-tagged", structure.ContentTaggedOrArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC BT /F1 12 Tf (Hi) Tj ET EMC", "", "", "", ""), rule.OutcomePass, rule.Counts{Passed: 1}},
		{"text-inside-both-owners", structure.ContentTaggedOrArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC /Artifact BMC BT /F1 12 Tf (Hi) Tj ET EMC EMC", "", "", "", ""), rule.OutcomePass, rule.Counts{Passed: 1}},
		{"image-outside-marked", structure.ContentTaggedOrArtifact, buildMarkingPDF("/Im0 Do", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"path-outside-marked", structure.ContentTaggedOrArtifact, buildMarkingPDF("0 0 10 10 re f", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"two-outside-text-runs", structure.ContentTaggedOrArtifact, buildMarkingPDF("BT /F1 12 Tf (One) Tj (Two) Tj ET", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 2}},
		{"all-three-inside-tagged", structure.ContentTaggedOrArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC BT /F1 12 Tf (Hi) Tj ET /Im0 Do 0 0 10 10 re f EMC", "", "", "", ""), rule.OutcomePass, rule.Counts{Passed: 3}},
		{"ordered-outside-inside-outside", structure.ContentTaggedOrArtifact, buildMarkingPDF("0 0 5 5 re f /P << /MCID 0 >> BDC /Im0 Do EMC BT /F1 12 Tf (Hi) Tj ET", "", "", "", ""), rule.OutcomeFail, rule.Counts{Passed: 1, Failed: 2}},
		{"empty-content-stream", structure.ContentTaggedOrArtifact, buildMarkingPDF("", "", "", "", ""), rule.OutcomeNotApplicable, rule.Counts{}},
		{"text-with-invalid-parent-tree", structure.ContentTaggedOrArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC BT /F1 12 Tf (Hi) Tj ET EMC", "", unknownParentTree, "", ""), rule.OutcomeUndecided, rule.Counts{}},

		// tagged-content-not-artifact
		{"artifact-inside-tagged", structure.TaggedContentNotArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC /Artifact BMC EMC EMC", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"artifact-untagged", structure.TaggedContentNotArtifact, buildMarkingPDF("/Artifact BMC EMC", "", "", "", ""), rule.OutcomePass, rule.Counts{Passed: 1}},
		{"artifact-self-associated", structure.TaggedContentNotArtifact, buildMarkingPDF("/Artifact << /MCID 0 >> BDC EMC", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"non-artifact-role-in-tagged", structure.TaggedContentNotArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC /Span BMC EMC EMC", "", "", "", ""), rule.OutcomeNotApplicable, rule.Counts{}},
		{"lowercase-artifact-role", structure.TaggedContentNotArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC /artifact BMC EMC EMC", "", "", "", ""), rule.OutcomeNotApplicable, rule.Counts{}},
		{"two-artifacts-inside-tagged", structure.TaggedContentNotArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC /Artifact BMC EMC /Artifact BMC EMC EMC", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 2}},
		{"tagged-outer-artifact-inner", structure.TaggedContentNotArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC /Artifact BMC 0 0 5 5 re f EMC EMC", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"empty-marked-stream", structure.TaggedContentNotArtifact, buildMarkingPDF("", "", "", "", ""), rule.OutcomeNotApplicable, rule.Counts{}},
		{"invalid-marked-content-syntax", structure.TaggedContentNotArtifact, buildMarkingPDF("]", "", "", "", ""), rule.OutcomeUndecided, rule.Counts{}},
		{"artifact-with-invalid-parent-tree", structure.TaggedContentNotArtifact, buildMarkingPDF("/P << /MCID 0 >> BDC /Artifact BMC EMC EMC", "", unknownParentTree, "", ""), rule.OutcomeUndecided, rule.Counts{}},

		// artifact-content-not-tagged
		{"tagged-inside-artifact", structure.ArtifactContentNotTagged, buildMarkingPDF("/Artifact BMC /P << /MCID 0 >> BDC EMC EMC", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"tagged-outside-artifact", structure.ArtifactContentNotTagged, buildMarkingPDF("/P << /MCID 0 >> BDC EMC", "", "", "", ""), rule.OutcomePass, rule.Counts{Passed: 1}},
		{"associated-artifact-marker-inside-artifact", structure.ArtifactContentNotTagged, buildMarkingPDF("/Artifact << /MCID 0 >> BDC EMC", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"unassociated-marker-inside-artifact", structure.ArtifactContentNotTagged, buildMarkingPDF("/Artifact BMC /Span BMC EMC EMC", "", "", "", ""), rule.OutcomeNotApplicable, rule.Counts{}},
		{"two-tagged-inside-artifact", structure.ArtifactContentNotTagged, buildMarkingPDF("/Artifact BMC /P << /MCID 0 >> BDC EMC /P << /MCID 0 >> BDC EMC EMC", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 2}},
		{"artifact-outer-tagged-inner", structure.ArtifactContentNotTagged, buildMarkingPDF("/Artifact BMC /P << /MCID 0 >> BDC 0 0 5 5 re f EMC EMC", "", "", "", ""), rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"empty-artifact-stream", structure.ArtifactContentNotTagged, buildMarkingPDF("", "", "", "", ""), rule.OutcomeNotApplicable, rule.Counts{}},
		{"mcid-with-invalid-parent-tree", structure.ArtifactContentNotTagged, buildMarkingPDF("/Artifact BMC /P << /MCID 0 >> BDC EMC EMC", "", unknownParentTree, "", ""), rule.OutcomeUndecided, rule.Counts{}},
		{"invalid-artifact-stream", structure.ArtifactContentNotTagged, buildMarkingPDF("]", "", "", "", ""), rule.OutcomeUndecided, rule.Counts{}},

		// marked-content-sits-legal-position
		{"table-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Table", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"tr-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("TR", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"tbody-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("TBody", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"toc-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("TOC", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"list-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("L", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"document-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Document", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"div-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Div", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"part-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Part", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"sect-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Sect", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"art-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Art", "0")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"paragraph-with-direct-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("P", "0")), rule.OutcomeNotApplicable, rule.Counts{}},
		{"lowercase-table-role", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("table", "0")), rule.OutcomeNotApplicable, rule.Counts{}},
		{"table-with-objr-only", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Table", "[<< /Type /OBJR /Obj 4 0 R >>]")), rule.OutcomeNotApplicable, rule.Counts{}},
		{"table-with-mcid-and-mcr", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Table", "[0 << /Type /MCR /MCID 1 /Pg 4 0 R >>]")), rule.OutcomeWarn, rule.Counts{Warned: 1}},
		{"table-zero-children", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Table", "[]")), rule.OutcomeNotApplicable, rule.Counts{}},
		{"table-and-div-with-direct-content", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Table", "0"), containerElem("Div", "0")), rule.OutcomeWarn, rule.Counts{Warned: 2}},
		{"no-structure-root", structure.MarkedContentInLegalPosition, pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] >>", "<< /Type /Page /Parent 2 0 R >>"}), rule.OutcomeNotApplicable, rule.Counts{}},
		{"missing-structure-role", structure.MarkedContentInLegalPosition, buildContainerPDF("", "<< /Type /StructElem /P 3 0 R /Pg 4 0 R /K 0 >>"), rule.OutcomeUndecided, rule.Counts{}},
		{"negative-mcr-mcid", structure.MarkedContentInLegalPosition, buildContainerPDF("", containerElem("Table", "[<< /Type /MCR /MCID -1 >>]")), rule.OutcomeUndecided, rule.Counts{}},
	}

	if len(cases) != 49 {
		t.Fatalf("got %d content marking cases, want 49", len(cases))
	}
	for _, exp := range cases {
		t.Run(exp.id, func(t *testing.T) {
			got := runAndValidate(t, exp.ruleFn, exp.data)
			if got.Outcome != exp.outcome || got.Counts != exp.counts {
				t.Fatalf("got %s %+v (findings=%+v), want %s %+v", got.Outcome, got.Counts, got.Findings, exp.outcome, exp.counts)
			}
		})
	}
}

func TestContentMarkingNeverLeaksPageOrPrivateText(t *testing.T) {
	const secret = "TOP_SECRET_PRIVATE_STRING"
	// 1. Untagged text containing secret string -> must not appear anywhere in result.
	untagged := buildMarkingPDF("BT /F1 12 Tf ("+secret+") Tj ET", "", "", "", "")
	r1 := runAndValidate(t, structure.ContentTaggedOrArtifact, untagged)
	checkNoSecret(t, r1, secret)

	// 2. Artifact nested inside tagged content holding secret string -> Location.Text & Under cleared.
	nestedArt := buildMarkingPDF("/P << /MCID 0 >> BDC BT /F1 12 Tf ("+secret+") Tj ET /Artifact BMC 0 0 10 10 re f EMC EMC", "", "", "", "")
	r2 := runAndValidate(t, structure.TaggedContentNotArtifact, nestedArt)
	if r2.Outcome != rule.OutcomeFail || len(r2.Findings) != 1 || r2.Findings[0].Location.On != rule.OnElement {
		t.Fatalf("expected OnElement fail finding, got %+v", r2)
	}
	checkNoSecret(t, r2, secret)

	// 3. Tagged content nested inside Artifact holding secret string.
	nestedTag := buildMarkingPDF("/Artifact BMC /P << /MCID 0 >> BDC BT /F1 12 Tf ("+secret+") Tj ET EMC EMC", "", "", "", "")
	r3 := runAndValidate(t, structure.ArtifactContentNotTagged, nestedTag)
	if r3.Outcome != rule.OutcomeFail || len(r3.Findings) != 1 || r3.Findings[0].Location.On != rule.OnElement {
		t.Fatalf("expected OnElement fail finding, got %+v", r3)
	}
	checkNoSecret(t, r3, secret)
}

func checkNoSecret(t *testing.T, r rule.Result, secret string) {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), secret) {
		t.Fatalf("rule %s leaked secret text in result: %s", r.RuleID, string(b))
	}
}

func TestMarkedContentInLegalPositionRoleMapAndEscaping(t *testing.T) {
	// Custom tag with special characters mapped to Table -> warns with escaped original_type.
	// Unmapped custom tag -> ignored (not undecided).
	// Private subtree holding Table with MCID -> hidden and ignored.
	data := buildContainerPDF(
		"<< /My#23Tbl /Table >>",
		"<< /Type /StructElem /S /My#23Tbl /P 3 0 R /Pg 4 0 R /K [0 << /Type /MCR /MCID 1 /Pg 4 0 R >>] >>",
		"<< /Type /StructElem /S /CustomUnmapped /P 3 0 R /Pg 4 0 R /K 0 >>",
		"<< /Type /StructElem /S /Private /P 3 0 R /K [9 0 R] >>",
		"<< /Type /StructElem /S /Table /P 8 0 R /Pg 4 0 R /K 0 >>",
	)
	res := runAndValidate(t, structure.MarkedContentInLegalPosition, data)
	if res.Outcome != rule.OutcomeWarn || res.Counts != (rule.Counts{Warned: 1}) {
		t.Fatalf("expected 1 warn, got %s %+v (findings=%+v)", res.Outcome, res.Counts, res.Findings)
	}
	f := res.Findings[0]
	if f.Code != "content-in-structural-container" {
		t.Fatalf("unexpected code %q", f.Code)
	}
	if f.Facts["role"] != "Table" || f.Facts["marked_content_items"] != 2 || f.Facts["original_type"] != "My#23Tbl" {
		t.Fatalf("unexpected facts: %+v", f.Facts)
	}
}

func TestMarkedContentInLegalPositionAllContainerSetsWarnOnly(t *testing.T) {
	structural := []string{"Table", "THead", "TBody", "TFoot", "TR", "L", "TOC"}
	grouping := []string{"Document", "Part", "Art", "Sect", "Div"}
	for _, role := range structural {
		t.Run("structural-"+role, func(t *testing.T) {
			data := buildContainerPDF("", fmt.Sprintf("<< /Type /StructElem /S /%s /P 3 0 R /Pg 4 0 R /K 0 >>", role))
			res := runAndValidate(t, structure.MarkedContentInLegalPosition, data)
			if res.Outcome != rule.OutcomeWarn || res.Counts.Failed != 0 || res.Counts.Warned != 1 {
				t.Fatalf("%s: got %s %+v, want warn-only", role, res.Outcome, res.Counts)
			}
			if res.Findings[0].Code != "content-in-structural-container" {
				t.Fatalf("%s: code=%q", role, res.Findings[0].Code)
			}
		})
	}
	for _, role := range grouping {
		t.Run("grouping-"+role, func(t *testing.T) {
			data := buildContainerPDF("", fmt.Sprintf("<< /Type /StructElem /S /%s /P 3 0 R /Pg 4 0 R /K 0 >>", role))
			res := runAndValidate(t, structure.MarkedContentInLegalPosition, data)
			if res.Outcome != rule.OutcomeWarn || res.Counts.Failed != 0 || res.Counts.Warned != 1 {
				t.Fatalf("%s: got %s %+v, want warn-only", role, res.Outcome, res.Counts)
			}
			if res.Findings[0].Code != "content-in-grouping-container" {
				t.Fatalf("%s: code=%q", role, res.Findings[0].Code)
			}
		})
	}
}

func TestContentMarkingTargetLocateRespectsCanceledContext(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	// pageMarkingTarget
	doc1 := openDoc(t, buildMarkingPDF("0 0 10 10 re f", "", "", "", ""))
	r1, err := structure.ContentTaggedOrArtifact(t.Context(), doc1)
	if err != nil || len(r1.Findings) != 1 {
		t.Fatalf("expected 1 finding, got err=%v res=%+v", err, r1)
	}
	if _, _, err := r1.Findings[0].Target.Locate(canceled); err != context.Canceled {
		t.Fatalf("pageMarkingTarget.Locate(canceled) err = %v, want context.Canceled", err)
	}

	// nestedMarkingTarget fallback branch (ParentTree points to element 9 not listed in Tree.Elements)
	data2 := buildMarkingPDF(
		"/P << /MCID 0 >> BDC /Artifact BMC 0 0 10 10 re f EMC EMC",
		"",
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [9 0 R]] >> >>",
		"[]",
		"null",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R >>",
	)
	doc2 := openDoc(t, data2)
	r2, err := structure.TaggedContentNotArtifact(t.Context(), doc2)
	if err != nil || len(r2.Findings) != 1 {
		t.Fatalf("expected 1 nested finding, got err=%v res=%+v", err, r2)
	}
	if _, _, err := r2.Findings[0].Target.Locate(canceled); err != context.Canceled {
		t.Fatalf("nestedMarkingTarget.Locate(canceled) err = %v, want context.Canceled", err)
	}
}

func TestMarkedContentInLegalPositionDroppedContentAndKidGap(t *testing.T) {
	// Table has both an invalid MCR (DroppedContent) and an unrecognized kid
	// dictionary (element Gap). The rule must return OutcomeUndecided with
	// distinct finding IDs, never colliding with c.Done()'s addGaps().
	data := buildContainerPDF(
		"",
		"<< /Type /StructElem /S /Table /P 3 0 R /Pg 4 0 R /K [<< /Type /MCR /MCID -1 >> << /Type /Bogus >>] >>",
	)
	res := runAndValidate(t, structure.MarkedContentInLegalPosition, data)
	if res.Outcome != rule.OutcomeUndecided {
		t.Fatalf("got outcome %s (findings=%+v), want undecided", res.Outcome, res.Findings)
	}
	foundCode := false
	for _, f := range res.Findings {
		if f.Code == "content-reference-unreadable" {
			foundCode = true
		}
	}
	if !foundCode {
		t.Fatalf("expected content-reference-unreadable finding, got %+v", res.Findings)
	}
}

func TestContentMarkingIntermediateNonStructElemAncestorBothOrders(t *testing.T) {
	// Object 9 is a Page dictionary whose /P points to StructTreeRoot (3 0 R).
	// MCID 0 points directly to 9 0 R; MCID 1 points to StructElem 7 0 R whose /P is 9 0 R.
	// Regardless of which MCID is evaluated first, neither may pass 01-005.
	structRoot := "<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [9 0 R 7 0 R]] >> >>"
	elem7 := "<< /Type /StructElem /S /P /P 9 0 R /Pg 5 0 R /K 1 >>"
	pageParent := "<< /Type /Page /P 3 0 R >>"

	for _, tc := range []struct {
		name    string
		content string
	}{
		{
			name:    "mcid0-before-mcid1",
			content: "/P << /MCID 0 >> BDC 0 0 10 10 re f EMC /P << /MCID 1 >> BDC 0 0 10 10 re f EMC",
		},
		{
			name:    "mcid1-before-mcid0",
			content: "/P << /MCID 1 >> BDC 0 0 10 10 re f EMC /P << /MCID 0 >> BDC 0 0 10 10 re f EMC",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := buildMarkingPDF(tc.content, "", structRoot, "[]", elem7, pageParent)
			res := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
			if res.Outcome != rule.OutcomeFail || res.Counts.Passed != 0 || res.Counts.Failed != 2 {
				t.Fatalf("%s: got %s %+v (findings=%+v), want fail 0 passed / 2 failed", tc.name, res.Outcome, res.Counts, res.Findings)
			}
		})
	}
}

func TestContentMarkingAbsentStructParentWithUnreadableParentTree(t *testing.T) {
	structRoot := "<< /Type /StructTreeRoot /K 4 0 R /ParentTree 42 >>"

	// 1. /Im0 Do (default obj 8 without /StructParent) when ParentTree is unreadable -> 01-005 fails (not undecided).
	imgData := buildMarkingPDF("/Im0 Do", "", structRoot, "[]", "")
	r1 := runAndValidate(t, structure.ContentTaggedOrArtifact, imgData)
	if r1.Outcome != rule.OutcomeFail || r1.Counts.Failed != 1 || len(r1.Findings) != 1 || r1.Findings[0].Code != "untagged-image" {
		t.Fatalf("untagged image with unreadable ParentTree: got %s %+v (findings=%+v), want single untagged-image fail", r1.Outcome, r1.Counts, r1.Findings)
	}
	r1Tag := runAndValidate(t, structure.ArtifactContentNotTagged, imgData)
	if r1Tag.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("untagged image 01-004: got %s (findings=%+v), want not_applicable", r1Tag.Outcome, r1Tag.Findings)
	}

	// 2. /Artifact BMC /Fm0 Do EMC where /Fm0 has no /StructParent when ParentTree is unreadable -> 01-004 is not_applicable.
	formData := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		structRoot,
		"<< /Type /StructElem /S /Document /P 3 0 R /K [] >>",
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 6 0 R /Resources << /XObject << /Fm0 7 0 R >> >> >>",
		pdftest.Stream("", "/Artifact BMC /Fm0 Do EMC"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", "0 0 5 5 re f"),
	})
	r2 := runAndValidate(t, structure.ArtifactContentNotTagged, formData)
	if r2.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("untagged form inside artifact with unreadable ParentTree: got %s (findings=%+v), want not_applicable", r2.Outcome, r2.Findings)
	}

	// 3. Page without /StructParents and /P << /MCID 0 >> BDC when ParentTree is unreadable -> 01-005 fails (not undecided).
	noSPPage := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		structRoot,
		"<< /Type /StructElem /S /Document /P 3 0 R /K [] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R >>",
		pdftest.Stream("", "/P << /MCID 0 >> BDC 0 0 10 10 re f EMC"),
	})
	r3 := runAndValidate(t, structure.ContentTaggedOrArtifact, noSPPage)
	if r3.Outcome != rule.OutcomeFail || r3.Counts.Failed != 1 || len(r3.Findings) != 1 || r3.Findings[0].Code != "untagged-path" {
		t.Fatalf("page without StructParents and unreadable ParentTree: got %s %+v (findings=%+v), want single untagged-path fail", r3.Outcome, r3.Counts, r3.Findings)
	}
}

func TestContentMarkingUnreadableStructParentOutsideArtifact(t *testing.T) {
	// Image XObject with malformed /StructParent (bad) outside Artifact -> 01-004 must be undecided.
	imgData := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [] >> >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [] >>",
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 6 0 R /Resources << /XObject << /Im0 7 0 R >> >> >>",
		pdftest.Stream("", "/Im0 Do"),
		pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /StructParent (bad)", "\x00"),
	})
	rImg := runAndValidate(t, structure.ArtifactContentNotTagged, imgData)
	if rImg.Outcome != rule.OutcomeUndecided {
		t.Fatalf("image with unreadable StructParent outside Artifact: got %s (findings=%+v), want undecided", rImg.Outcome, rImg.Findings)
	}

	// Form XObject with malformed /StructParent (bad) outside Artifact -> 01-004 must be undecided.
	formData := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [] >> >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [] >>",
		"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 6 0 R /Resources << /XObject << /Fm0 7 0 R >> >> >>",
		pdftest.Stream("", "/Fm0 Do"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /StructParent (bad)", "0 0 5 5 re f"),
	})
	rForm := runAndValidate(t, structure.ArtifactContentNotTagged, formData)
	if rForm.Outcome != rule.OutcomeUndecided {
		t.Fatalf("form with unreadable StructParent outside Artifact: got %s (findings=%+v), want undecided", rForm.Outcome, rForm.Findings)
	}
}

func TestContentMarkingStrayInlineImageOperators(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"stray-EI", "/Artifact BMC 0 0 10 10 re f EMC EI"},
		{"stray-ID", "/Artifact BMC 0 0 10 10 re f EMC ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := buildMarkingPDF(tc.content, "", "", "", "")
			res := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
			if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != facts.WhyContentInvalid {
				t.Fatalf("%s: got %s (findings=%+v), want undecided with %s", tc.name, res.Outcome, res.Findings, facts.WhyContentInvalid)
			}
		})
	}
}

func TestContentMarkingEmptyPathPaintAndStrayCloseClip(t *testing.T) {
	// 1. Fill-then-stroke idiom (re f s) inside Artifact followed by untagged text:
	//    empty-path 's' must not abort scanning and hide the downstream untagged text.
	t.Run("fill-then-stroke-followed-by-untagged-text", func(t *testing.T) {
		data := buildMarkingPDF("/Artifact BMC 0 0 1 1 re f s EMC BT /F1 12 Tf (x) Tj ET", "", "", "", "")
		res := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
		if res.Outcome != rule.OutcomeFail || res.Counts.Passed != 1 || res.Counts.Failed != 1 || len(res.Findings) != 1 || res.Findings[0].Code != "untagged-text" {
			t.Fatalf("got %s %+v (findings=%+v), want fail 1 passed / 1 failed with untagged-text", res.Outcome, res.Counts, res.Findings)
		}
	})

	// 2. Empty-path f s followed by both nesting violations: 01-003 and 01-004 must both fail.
	t.Run("empty-path-followed-by-nesting-violations", func(t *testing.T) {
		content := "f s /P << /MCID 0 >> BDC /Artifact BMC EMC EMC /Artifact BMC /P << /MCID 0 >> BDC EMC EMC"
		data := buildMarkingPDF(content, "", "", "", "")
		r003 := runAndValidate(t, structure.TaggedContentNotArtifact, data)
		if r003.Outcome != rule.OutcomeFail || r003.Counts.Failed != 1 || len(r003.Findings) != 1 {
			t.Fatalf("01-003: got %s %+v (findings=%+v), want fail with 1 finding", r003.Outcome, r003.Counts, r003.Findings)
		}
		r004 := runAndValidate(t, structure.ArtifactContentNotTagged, data)
		if r004.Outcome != rule.OutcomeFail || r004.Counts.Failed != 1 || len(r004.Findings) != 1 {
			t.Fatalf("01-004: got %s %+v (findings=%+v), want fail with 1 finding", r004.Outcome, r004.Counts, r004.Findings)
		}
	})

	// 3. Stray closepath after fill (re f h) and clip with no path (W n):
	//    must never trigger undecided on any of the three conformance rules.
	t.Run("re-f-h-passes-all-conformance-rules", func(t *testing.T) {
		data := buildMarkingPDF("/P << /MCID 0 >> BDC 0 0 1 1 re f h EMC", "", "", "", "")
		r005 := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
		if r005.Outcome != rule.OutcomePass || r005.Counts.Passed != 1 || len(r005.Findings) != 0 {
			t.Fatalf("01-005: got %s %+v (findings=%+v), want pass 1", r005.Outcome, r005.Counts, r005.Findings)
		}
		r003 := runAndValidate(t, structure.TaggedContentNotArtifact, data)
		if r003.Outcome != rule.OutcomeNotApplicable || len(r003.Findings) != 0 {
			t.Fatalf("01-003: got %s %+v (findings=%+v), want not_applicable with 0 findings", r003.Outcome, r003.Counts, r003.Findings)
		}
		r004 := runAndValidate(t, structure.ArtifactContentNotTagged, data)
		if r004.Outcome != rule.OutcomePass || r004.Counts.Passed != 1 || len(r004.Findings) != 0 {
			t.Fatalf("01-004: got %s %+v (findings=%+v), want pass 1", r004.Outcome, r004.Counts, r004.Findings)
		}
	})

	t.Run("stray-clip-in-artifact-passes-all-three", func(t *testing.T) {
		data := buildMarkingPDF("/P << /MCID 0 >> BDC 0 0 1 1 re f h EMC /Artifact BMC W W* n EMC", "", "", "", "")
		for _, tc := range []struct {
			name string
			fn   func(context.Context, *facts.Document) (rule.Result, error)
		}{
			{"01-005", structure.ContentTaggedOrArtifact},
			{"01-003", structure.TaggedContentNotArtifact},
			{"01-004", structure.ArtifactContentNotTagged},
		} {
			res := runAndValidate(t, tc.fn, data)
			if res.Outcome != rule.OutcomePass || len(res.Findings) != 0 {
				t.Fatalf("%s: got %s %+v (findings=%+v), want pass", tc.name, res.Outcome, res.Counts, res.Findings)
			}
		}
	})
}

func TestContentMarkingIncompleteAndDuplicateParentTree(t *testing.T) {
	// 1. Incomplete ParentTree (one readable kid + one unreadable kid 42):
	//    an unfound MCID or StructParent must return undecided, never a false fail.
	incompleteRoot := "<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Kids [<< /Nums [0 [7 0 R]] >> 42] >> >>"

	t.Run("incomplete-parent-tree-unfound-mcid", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			incompleteRoot,
			"<< /Type /StructElem /S /Document /P 3 0 R /K [7 0 R] >>",
			"<< /Type /Page /Parent 2 0 R /StructParents 1 /Contents 6 0 R >>",
			pdftest.Stream("", "/P << /MCID 0 >> BDC 0 0 10 10 re f EMC"),
			"<< /Type /StructElem /S /P /P 4 0 R /Pg 5 0 R /K 0 >>",
		})
		r005 := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
		if r005.Outcome != rule.OutcomeUndecided || r005.Counts.Failed != 0 {
			t.Fatalf("01-005: got %s %+v (findings=%+v), want undecided without false fail", r005.Outcome, r005.Counts, r005.Findings)
		}
		r004 := runAndValidate(t, structure.ArtifactContentNotTagged, data)
		if r004.Outcome != rule.OutcomeUndecided || r004.Counts.Failed != 0 {
			t.Fatalf("01-004: got %s %+v (findings=%+v), want undecided", r004.Outcome, r004.Counts, r004.Findings)
		}
	})

	t.Run("incomplete-parent-tree-unfound-structparent", func(t *testing.T) {
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			incompleteRoot,
			"<< /Type /StructElem /S /Document /P 3 0 R /K [7 0 R] >>",
			"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 6 0 R /Resources << /XObject << /Im0 8 0 R >> >> >>",
			pdftest.Stream("", "/Im0 Do"),
			"<< /Type /StructElem /S /Figure /P 4 0 R /Pg 5 0 R /K 0 >>",
			pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /StructParent 1", "\x00"),
		})
		r005 := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
		if r005.Outcome != rule.OutcomeUndecided || r005.Counts.Failed != 0 {
			t.Fatalf("01-005: got %s %+v (findings=%+v), want undecided without false fail", r005.Outcome, r005.Counts, r005.Findings)
		}
	})

	// 2. Duplicate ParentTree /Nums key mapping to distinct values:
	//    must return undecided with WhyDuplicateKey (neither false pass nor false fail).
	dupRoot := "<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [7 0 R] 0 [4 0 R]] >> >>"

	t.Run("duplicate-parent-tree-key-mcid", func(t *testing.T) {
		data := buildMarkingPDF("/P << /MCID 0 >> BDC 0 0 10 10 re f EMC", "", dupRoot, "", "")
		r005 := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
		if r005.Outcome != rule.OutcomeUndecided || len(r005.Findings) != 1 || r005.Findings[0].Code != facts.WhyDuplicateKey {
			t.Fatalf("01-005: got %s %+v (findings=%+v), want undecided with %s", r005.Outcome, r005.Counts, r005.Findings, facts.WhyDuplicateKey)
		}
	})

	t.Run("duplicate-parent-tree-key-structparent", func(t *testing.T) {
		dupObjRoot := "<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [1 7 0 R 1 4 0 R] >> >>"
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			dupObjRoot,
			"<< /Type /StructElem /S /Document /P 3 0 R /K [7 0 R] >>",
			"<< /Type /Page /Parent 2 0 R /StructParents 0 /Contents 6 0 R /Resources << /XObject << /Im0 8 0 R >> >> >>",
			pdftest.Stream("", "/Im0 Do"),
			"<< /Type /StructElem /S /Figure /P 4 0 R /Pg 5 0 R /K 0 >>",
			pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /StructParent 1", "\x00"),
		})
		r005 := runAndValidate(t, structure.ContentTaggedOrArtifact, data)
		if r005.Outcome != rule.OutcomeUndecided || len(r005.Findings) != 1 || r005.Findings[0].Code != facts.WhyDuplicateKey {
			t.Fatalf("01-005: got %s %+v (findings=%+v), want undecided with %s", r005.Outcome, r005.Counts, r005.Findings, facts.WhyDuplicateKey)
		}
	})
}

func TestContentMarkingStackDepthLimit256(t *testing.T) {
	// Depth 256 succeeds cleanly.
	okContent := strings.Repeat("/Span BMC ", 256) + strings.Repeat("EMC ", 256)
	rOK := runAndValidate(t, structure.ContentTaggedOrArtifact, buildMarkingPDF(okContent, "", "", "", ""))
	if rOK.Outcome != rule.OutcomeNotApplicable || len(rOK.Findings) != 0 {
		t.Fatalf("depth 256: got %s (findings=%+v), want not_applicable with 0 findings", rOK.Outcome, rOK.Findings)
	}

	// Depth 257 exceeds maxMarkingStackDepth and produces undecided with WhyDepthLimit on all 3 rules.
	overContent := strings.Repeat("/Span BMC ", 257) + strings.Repeat("EMC ", 257)
	overData := buildMarkingPDF(overContent, "", "", "", "")
	for _, tc := range []struct {
		name string
		fn   func(context.Context, *facts.Document) (rule.Result, error)
	}{
		{"01-005", structure.ContentTaggedOrArtifact},
		{"01-003", structure.TaggedContentNotArtifact},
		{"01-004", structure.ArtifactContentNotTagged},
	} {
		res := runAndValidate(t, tc.fn, overData)
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != facts.WhyDepthLimit {
			t.Fatalf("%s depth 257: got %s (findings=%+v), want undecided with %s", tc.name, res.Outcome, res.Findings, facts.WhyDepthLimit)
		}
	}
}
