package structure_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/structure"
)

func runRule(t *testing.T, fn func(context.Context, *facts.Document) (rule.Result, error), data []byte) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	res, err := fn(t.Context(), doc)
	if err != nil {
		t.Fatalf("rule returned error: %v", err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("Result.Complete failed: %v (result=%+v)", err, res)
	}
	return res
}

func pdfWithRoleMap(roleMap string, kids []string, extra ...string) []byte {
	var root strings.Builder
	root.WriteString("<< /Type /StructTreeRoot")
	if roleMap != "" {
		root.WriteString(" /RoleMap ")
		root.WriteString(roleMap)
	}
	root.WriteString(" /K [")
	for i := range kids {
		if i > 0 {
			root.WriteByte(' ')
		}
		fmt.Fprintf(&root, "%d 0 R", 5+i)
	}
	root.WriteString("] >>")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		root.String(),
	}
	objs = append(objs, kids...)
	objs = append(objs, extra...)
	return pdftest.Serialize(objs)
}

// damagedPDF corrupts startxref so references to absent objects stay
// WhyMissing instead of being proven undefined (ISO 32000-1, 7.3.10).
func damagedPDF(data []byte) []byte {
	at := bytes.LastIndex(data, []byte("startxref\n")) + len("startxref\n")
	return append(append(bytes.Clone(data[:at]), '1'), data[at:]...)
}

func TestStandardRolesNotRemapped(t *testing.T) {
	all49 := strings.Fields(`
		Document Part Art Sect Div BlockQuote Caption TOC TOCI Index NonStruct Private
		P H H1 H2 H3 H4 H5 H6 L LI Lbl LBody Table TR TH TD THead TBody TFoot
		Span Quote Note Reference BibEntry Code Link Annot Ruby RB RT RP Warichu WT WP
		Figure Formula Form`)
	if len(all49) != 49 {
		t.Fatalf("expected 49 standard types, got %d", len(all49))
	}
	for _, std := range all49 {
		t.Run("standard/"+std, func(t *testing.T) {
			data := pdfWithRoleMap("<< /"+std+" /Span >>", nil)
			res := runRule(t, structure.StandardRolesNotRemapped, data)
			if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Failed: 1}) || len(res.Findings) != 1 {
				t.Fatalf("%s: got %s %+v %+v", std, res.Outcome, res.Counts, res.Findings)
			}
			f := res.Findings[0]
			if f.Code != "standard-role-remapped" || f.Location.On != rule.OnDocument || f.Location.Page != 0 {
				t.Fatalf("%s: unexpected finding %+v", std, f)
			}
		})
	}

	cases := []struct {
		name        string
		data        []byte
		wantOutcome rule.Outcome
		wantCounts  rule.Counts
		wantCodes   []string
	}{
		{
			name:        "absent StructTreeRoot",
			data:        pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"}),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "absent RoleMap",
			data:        pdfWithRoleMap("", nil),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "empty RoleMap",
			data:        pdfWithRoleMap("<< >>", nil),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "null RoleMap",
			data:        pdfWithRoleMap("null", nil),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "null entry treated as absent",
			data:        pdfWithRoleMap("<< /P null >>", nil),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "proven-undefined entry treated as absent",
			data:        pdfWithRoleMap("<< /P 99 0 R >>", nil),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "custom roles and H7+ pass",
			data:        pdfWithRoleMap("<< /H7 /H6 /H12 /P /p /P /MyTag /MyTag /LoopA /LoopB /LoopB /LoopA /Dead /Missing >>", nil),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 7},
		},
		{
			name:        "escaped standard name fails",
			data:        pdfWithRoleMap("<< /#50 /Span >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"standard-role-remapped"},
		},
		{
			name:        "standard self-mapping fails",
			data:        pdfWithRoleMap("<< /P /P >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"standard-role-remapped"},
		},
		{
			name:        "indirect RoleMap and indirect target",
			data:        pdfWithRoleMap("5 0 R", nil, "<< /P 6 0 R /Custom 6 0 R >>", "/Span"),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"standard-role-remapped"},
		},
		{
			name:        "high-byte distinct names pass",
			data:        pdfWithRoleMap("<< /P#ff /Span /P#fe /Div /P#c3#a9 /P >>", nil),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 3},
		},
		{
			name:        "empty name source is non-standard and passes",
			data:        pdfWithRoleMap("<< / /P >>", nil),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "wrong-type RoleMap is undecided",
			data:        pdfWithRoleMap("42", nil),
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name:        "readable non-standard key with non-name value or duplicate passes standard-roles-not-remapped",
			data:        pdfWithRoleMap("<< /Custom /P /Bad 42 /Dup /P /Dup /Div /"+strings.Repeat("x", 128)+" /P >>", nil),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 4},
		},
		{
			name:        "standard key with 127-byte target name fails standard-roles-not-remapped",
			data:        pdfWithRoleMap("<< /P /"+strings.Repeat("y", 127)+" >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"standard-role-remapped"},
		},
		{
			name:        "standard key with 128-byte target name still fails standard-roles-not-remapped",
			data:        pdfWithRoleMap("<< /P /"+strings.Repeat("y", 128)+" >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"standard-role-remapped"},
		},
		{
			name:        "standard key with non-name value stays undecided",
			data:        pdfWithRoleMap("<< /Custom /P /P 42 >>", nil),
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name:        "duplicated standard key stays undecided",
			data:        pdfWithRoleMap("<< /P /Span /P /Div >>", nil),
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyDuplicateKey},
		},
		{
			name:        "readable standard remap preserved alongside damaged standard entries",
			data:        pdfWithRoleMap("<< /P /Span /H1 42 /Div /P /Div /Span /Custom /P >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"standard-role-remapped", facts.WhyWrongType, facts.WhyDuplicateKey},
		},
		{
			name:        "missing indirect target in damaged file is undecided",
			data:        damagedPDF(pdfWithRoleMap("<< /P 99 0 R >>", nil)),
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyMissing},
		},
		{
			name:        "unrelated damaged K branch does not affect RoleMap rule",
			data:        damagedPDF(pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>", "<< /Type /StructTreeRoot /K [99 0 R] /RoleMap << /Custom /P >> >>"})),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runRule(t, structure.StandardRolesNotRemapped, tc.data)
			if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
				t.Fatalf("got outcome=%s counts=%+v findings=%+v; want %s %+v", res.Outcome, res.Counts, res.Findings, tc.wantOutcome, tc.wantCounts)
			}
			assertFindingCodes(t, res, tc.wantCodes)
		})
	}
}

func TestStandardKeyLongTargetBoundary(t *testing.T) {
	data127 := pdfWithRoleMap("<< /P /"+strings.Repeat("y", 127)+" >>", nil)
	data128 := pdfWithRoleMap("<< /P /"+strings.Repeat("y", 128)+" >>", nil)

	res127 := runRule(t, structure.StandardRolesNotRemapped, data127)
	if res127.Outcome != rule.OutcomeFail || res127.Counts != (rule.Counts{Failed: 1}) {
		t.Fatalf("127-byte std: got %s %+v, want fail 0/1", res127.Outcome, res127.Counts)
	}
	if _, ok := res127.Findings[0].Facts["target"]; !ok {
		t.Fatalf("127-byte std: expected target in facts, got %+v", res127.Findings[0].Facts)
	}

	res128 := runRule(t, structure.StandardRolesNotRemapped, data128)
	if res128.Outcome != rule.OutcomeFail || res128.Counts != (rule.Counts{Failed: 1}) {
		t.Fatalf("128-byte std: got %s %+v, want fail 0/1", res128.Outcome, res128.Counts)
	}
	if _, ok := res128.Findings[0].Facts["target"]; ok {
		t.Fatalf("128-byte std: unexpected target fact %+v", res128.Findings[0].Facts)
	}
	for _, fn := range []func(context.Context, *facts.Document) (rule.Result, error){
		structure.RoleMapNoLoop,
		structure.CustomRolesReachStandardType,
	} {
		res := runRule(t, fn, data128)
		if res.Outcome != rule.OutcomeUndecided {
			t.Fatalf("%s on 128-byte std target: got %s, want undecided", res.RuleID, res.Outcome)
		}
		assertFindingCodes(t, res, []string{facts.WhyLongName})
	}
}

func TestRoleMapNoLoop(t *testing.T) {
	cases := []struct {
		name        string
		data        []byte
		wantOutcome rule.Outcome
		wantCounts  rule.Counts
		wantCodes   []string
	}{
		{
			name:        "absent RoleMap",
			data:        pdfWithRoleMap("", nil),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "acyclic chain and unmapped endpoint pass",
			data:        pdfWithRoleMap("<< /A /B /B /P /C /Missing /Case /case >>", nil),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 4},
		},
		{
			name:        "standard remapped acyclically passes loop check",
			data:        pdfWithRoleMap("<< /X /P /P /Span >>", nil),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "custom self-mapping fails",
			data:        pdfWithRoleMap("<< /A /A >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"role-map-self-loop"},
		},
		{
			name:        "standard self-mapping fails",
			data:        pdfWithRoleMap("<< /P /P >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"role-map-self-loop"},
		},
		{
			name:        "two-node custom cycle fails",
			data:        pdfWithRoleMap("<< /A /B /B /A >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"role-map-loop", "role-map-loop"},
		},
		{
			name:        "three-node custom cycle fails",
			data:        pdfWithRoleMap("<< /A /B /B /C /C /A >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 3},
			wantCodes:   []string{"role-map-loop", "role-map-loop", "role-map-loop"},
		},
		{
			name:        "tail into cycle fails all entries on lasso",
			data:        pdfWithRoleMap("<< /X /Y /Y /A /A /B /B /A >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 4},
			wantCodes:   []string{"role-map-leads-to-loop", "role-map-leads-to-loop", "role-map-loop", "role-map-loop"},
		},
		{
			name:        "tail into standard cycle fails all entries",
			data:        pdfWithRoleMap("<< /X /P /P /Div /Div /P >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 3},
			wantCodes:   []string{"role-map-leads-to-loop", "role-map-loop", "role-map-loop"},
		},
		{
			name:        "escaped self-mapping fails",
			data:        pdfWithRoleMap("<< /#41 /A >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"role-map-self-loop"},
		},
		{
			name:        "loop preserved alongside damaged entry",
			data:        pdfWithRoleMap("<< /A /A /B /Bad /Bad 42 /Good /P >>", nil),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"role-map-self-loop", facts.WhyWrongType, facts.WhyWrongType},
		},
		{
			name:        "chain into damaged entry without loop is undecided",
			data:        pdfWithRoleMap("<< /A /Bad /Bad 42 /Good /P >>", nil),
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{facts.WhyWrongType, facts.WhyWrongType},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runRule(t, structure.RoleMapNoLoop, tc.data)
			if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
				t.Fatalf("got outcome=%s counts=%+v findings=%+v; want %s %+v", res.Outcome, res.Counts, res.Findings, tc.wantOutcome, tc.wantCounts)
			}
			assertFindingCodes(t, res, tc.wantCodes)
		})
	}
}

func TestCustomRolesReachStandardType(t *testing.T) {
	elem := func(s string, extra ...string) string {
		e := "<< /Type /StructElem /S /" + s + " /P 4 0 R"
		for _, x := range extra {
			e += " " + x
		}
		return e + " >>"
	}

	cases := []struct {
		name        string
		data        []byte
		wantOutcome rule.Outcome
		wantCounts  rule.Counts
		wantCodes   []string
	}{
		{
			name:        "absent StructTreeRoot",
			data:        pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"}),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "empty tree and empty RoleMap",
			data:        pdfWithRoleMap("<< >>", nil),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "standard element without RoleMap passes",
			data:        pdfWithRoleMap("", []string{elem("P")}),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "unmapped custom element without RoleMap fails",
			data:        pdfWithRoleMap("", []string{elem("MyPara")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"custom-role-not-mapped"},
		},
		{
			name:        "unmapped H7 fails (ISO 14289-1 7.1 NOTE 3 and 7.4.3)",
			data:        pdfWithRoleMap("", []string{elem("H7")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"deep-heading-not-mapped"},
		},
		{
			name:        "H7 mapped to H6 passes",
			data:        pdfWithRoleMap("<< /H7 /H6 >>", []string{elem("H7")}),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "custom mapped to unmapped H7 fails both entry and element",
			data:        pdfWithRoleMap("<< /Deep /H7 >>", []string{elem("Deep")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"role-map-target-not-standard", "custom-role-ends-at-deep-heading"},
		},
		{
			name:        "custom mapped through H7 to H6 passes",
			data:        pdfWithRoleMap("<< /Deep /H7 /H7 /H6 >>", []string{elem("Deep")}),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 3},
		},
		{
			name:        "multi-hop chain ending at unmapped type fails every entry and element",
			data:        pdfWithRoleMap("<< /A /B /B /Missing >>", []string{elem("A")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 3},
			wantCodes:   []string{"role-map-target-not-standard", "role-map-target-not-standard", "custom-role-chain-unmapped"},
		},
		{
			name:        "custom cycle fails entries and element",
			data:        pdfWithRoleMap("<< /A /B /B /A >>", []string{elem("A")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 3},
			wantCodes:   []string{"role-map-cycle-no-standard-type", "role-map-cycle-no-standard-type", "custom-role-cycles"},
		},
		{
			name:        "custom self-mapping fails entry and element",
			data:        pdfWithRoleMap("<< /A /A >>", []string{elem("A")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"role-map-cycle-no-standard-type", "custom-role-cycles"},
		},
		{
			name:        "standard self-mapping passes reachability",
			data:        pdfWithRoleMap("<< /P /P >>", []string{elem("P")}),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "chain hitting standard type remapped to standard passes reachability",
			data:        pdfWithRoleMap("<< /X /P /P /Span >>", []string{elem("X")}),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 3},
		},
		{
			name:        "chain hitting standard type remapped to unmapped: X passes, P->Unmapped fails",
			data:        pdfWithRoleMap("<< /X /P /P /Unmapped >>", []string{elem("X")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 2, Failed: 1},
			wantCodes:   []string{"role-map-target-not-standard"},
		},
		{
			name:        "chain hitting standard cycle passes reachability",
			data:        pdfWithRoleMap("<< /X /P /P /Div /Div /P >>", []string{elem("X")}),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 4},
		},
		{
			name:        "Private subtree descendants are ignored (ISO 32000-1 Table 333)",
			data:        pdfWithRoleMap("", []string{elem("Private", "/K [6 0 R]")}, "<< /Type /StructElem /S /CustomInside /P 5 0 R >>"),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "role-mapped Private subtree descendants are ignored",
			data:        pdfWithRoleMap("<< /AppData /Private >>", []string{elem("AppData", "/K [6 0 R]")}, "<< /Type /StructElem /S /CustomInside /P 5 0 R >>"),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "shared kid first in Private then outside Private leaves undecided gap",
			data:        pdfWithRoleMap("", []string{elem("Private", "/K [7 0 R]"), elem("Document", "/K [7 0 R]")}, "<< /Type /StructElem /S /CustomInside /P 5 0 R >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 2},
			wantCodes:   []string{facts.WhySharedKid},
		},
		{
			name:        "missing S entry on element is undecided; readable unmapped sibling still fails",
			data:        pdfWithRoleMap("", []string{"<< /Type /StructElem /P 4 0 R >>", elem("Unmapped")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{facts.WhyNoType, "custom-role-not-mapped"},
		},
		{
			name:        "element with damaged S and lost K does not collide finding IDs",
			data:        damagedPDF(pdfWithRoleMap("", []string{"<< /Type /StructElem /S 42 /P 4 0 R /K [99 0 R] >>"})),
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name:        "readable unmapped element fails even when sibling branch is missing",
			data:        damagedPDF(pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>", "<< /Type /StructTreeRoot /K [5 0 R 99 0 R] >>", elem("Unmapped")})),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"custom-role-not-mapped", facts.WhyMissing},
		},
		{
			name:        "readable element fails even when unrelated RoleMap entry is damaged",
			data:        pdfWithRoleMap("<< /Bad 42 >>", []string{elem("Unmapped")}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{facts.WhyWrongType, "custom-role-not-mapped"},
		},
		{
			name:        "empty S name fails without RoleMap and passes when mapped",
			data:        pdfWithRoleMap("", []string{"<< /Type /StructElem /S / /P 4 0 R >>"}),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"custom-role-not-mapped"},
		},
		{
			name:        "empty S name mapped in RoleMap passes",
			data:        pdfWithRoleMap("<< / /P >>", []string{"<< /Type /StructElem /S / /P 4 0 R >>"}),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runRule(t, structure.CustomRolesReachStandardType, tc.data)
			if res.Outcome != tc.wantOutcome || res.Counts != tc.wantCounts {
				t.Fatalf("got outcome=%s counts=%+v findings=%+v; want %s %+v", res.Outcome, res.Counts, res.Findings, tc.wantOutcome, tc.wantCounts)
			}
			assertFindingCodes(t, res, tc.wantCodes)
		})
	}
}

func TestRuleIndependenceAcrossAllThreeRules(t *testing.T) {
	cases := []struct {
		name                            string
		data                            []byte
		wantStd, wantNoLoop, wantCustom rule.Outcome
	}{
		{
			name:       "only standard-roles-not-remapped fails",
			data:       pdfWithRoleMap("<< /P /Span >>", []string{"<< /Type /StructElem /S /P /P 4 0 R >>"}),
			wantStd:    rule.OutcomeFail,
			wantNoLoop: rule.OutcomePass,
			wantCustom: rule.OutcomePass,
		},
		{
			name:       "only custom-roles-reach-standard-type fails",
			data:       pdfWithRoleMap("<< /Foo /Bar >>", []string{"<< /Type /StructElem /S /Foo /P 4 0 R >>"}),
			wantStd:    rule.OutcomePass,
			wantNoLoop: rule.OutcomePass,
			wantCustom: rule.OutcomeFail,
		},
		{
			name:       "custom cycle fails loop and reachability while standard-not-remapped passes",
			data:       pdfWithRoleMap("<< /A /B /B /A >>", []string{"<< /Type /StructElem /S /A /P 4 0 R >>"}),
			wantStd:    rule.OutcomePass,
			wantNoLoop: rule.OutcomeFail,
			wantCustom: rule.OutcomeFail,
		},
		{
			name:       "standard self-mapping fails standard-not-remapped and loop while reachability passes",
			data:       pdfWithRoleMap("<< /P /P >>", []string{"<< /Type /StructElem /S /P /P 4 0 R >>"}),
			wantStd:    rule.OutcomeFail,
			wantNoLoop: rule.OutcomeFail,
			wantCustom: rule.OutcomePass,
		},
		{
			name:       "valid custom chain passes all three",
			data:       pdfWithRoleMap("<< /Chapter /Sect /H7 /H6 >>", []string{"<< /Type /StructElem /S /Chapter /P 4 0 R >>", "<< /Type /StructElem /S /H7 /P 4 0 R >>"}),
			wantStd:    rule.OutcomePass,
			wantNoLoop: rule.OutcomePass,
			wantCustom: rule.OutcomePass,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := facts.Open(t.Context(), tc.data)
			if err != nil {
				t.Fatal(err)
			}
			r1, err := structure.StandardRolesNotRemapped(t.Context(), doc)
			if err != nil || r1.Complete(t.Context()) != nil || r1.Outcome != tc.wantStd {
				t.Errorf("standard-roles-not-remapped = %s (err=%v), want %s", r1.Outcome, err, tc.wantStd)
			}
			r2, err := structure.RoleMapNoLoop(t.Context(), doc)
			if err != nil || r2.Complete(t.Context()) != nil || r2.Outcome != tc.wantNoLoop {
				t.Errorf("role-map-no-loop = %s (err=%v), want %s", r2.Outcome, err, tc.wantNoLoop)
			}
			r3, err := structure.CustomRolesReachStandardType(t.Context(), doc)
			if err != nil || r3.Complete(t.Context()) != nil || r3.Outcome != tc.wantCustom {
				t.Errorf("custom-roles-reach-standard-type = %s (err=%v), want %s", r3.Outcome, err, tc.wantCustom)
			}
		})
	}
}

func TestNoPrivateTextInMessagesAndBoundedDoubts(t *testing.T) {
	// Ensure custom tag names or element content do not leak into Finding.Message
	// while remaining available (escaped) in Facts.
	secretName := "ConfidentialSalaryTag"
	data := pdfWithRoleMap("<< /"+secretName+" /"+secretName+" >>", []string{"<< /Type /StructElem /S /" + secretName + " /P 4 0 R >>"})
	for _, fn := range []func(context.Context, *facts.Document) (rule.Result, error){
		structure.RoleMapNoLoop,
		structure.CustomRolesReachStandardType,
	} {
		res := runRule(t, fn, data)
		if res.Outcome != rule.OutcomeFail {
			t.Fatalf("expected fail, got %s", res.Outcome)
		}
		for _, f := range res.Findings {
			if strings.Contains(f.Message, secretName) {
				t.Errorf("finding message leaked custom document name: %q", f.Message)
			}
			if f.Location.Page != 0 {
				t.Errorf("fabricated page %d on document without page content", f.Location.Page)
			}
		}
	}

	// Many damaged RoleMap entries are capped at maxDoubts via Result.Dropped.
	var bad strings.Builder
	bad.WriteString("<< ")
	for i := range 250 {
		fmt.Fprintf(&bad, "/Bad%d 42 ", i)
	}
	bad.WriteString(">>")
	for _, fn := range []func(context.Context, *facts.Document) (rule.Result, error){
		structure.RoleMapNoLoop,
		structure.CustomRolesReachStandardType,
	} {
		res := runRule(t, fn, pdfWithRoleMap(bad.String(), nil))
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 100 || res.Dropped[rule.OutcomeUndecided] != 150 {
			t.Fatalf("%s bounded doubts: outcome=%s findings=%d dropped=%v", res.RuleID, res.Outcome, len(res.Findings), res.Dropped)
		}
	}
}

// TestRoleMapLimitBehavior verifies both halves of the 100,000-entry limit:
//   - a standard remap after 100,000 custom entries still fails standard-roles-not-remapped
//     (and preserves role-map-limit uncertainty when custom entries are truncated);
//   - a custom entry past 100,000 keeps all three rules undecided with role-map-limit
//     and never returns a pass.
func TestRoleMapLimitBehavior(t *testing.T) {
	const limit = 100_000
	var custom strings.Builder
	custom.Grow(limit * 12)
	for i := range limit {
		fmt.Fprintf(&custom, "/C%d /P ", i)
	}
	base := custom.String()

	t.Run("custom entry after 100k stays undecided across all three rules", func(t *testing.T) {
		data := pdfWithRoleMap("5 0 R", nil, "<< "+base+"/CExtra /P >>")
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		for _, fn := range []func(context.Context, *facts.Document) (rule.Result, error){
			structure.StandardRolesNotRemapped,
			structure.RoleMapNoLoop,
			structure.CustomRolesReachStandardType,
		} {
			res, err := fn(t.Context(), doc)
			if err != nil || res.Complete(t.Context()) != nil {
				t.Fatalf("%s: err=%v", res.RuleID, err)
			}
			if res.Outcome != rule.OutcomeUndecided {
				t.Fatalf("%s: outcome=%s, want undecided (never pass on truncated RoleMap)", res.RuleID, res.Outcome)
			}
			hasLimit := false
			for _, f := range res.Findings {
				if f.Code == facts.WhyRoleMapLimit {
					hasLimit = true
					break
				}
			}
			if !hasLimit {
				t.Fatalf("%s: missing %s finding in %+v", res.RuleID, facts.WhyRoleMapLimit, res.Findings)
			}
		}
	})

	t.Run("standard remap after 100k custom entries still fails standard-roles-not-remapped", func(t *testing.T) {
		data := pdfWithRoleMap("5 0 R", nil, "<< "+base+"/P /Span >>")
		res := runRule(t, structure.StandardRolesNotRemapped, data)
		if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Passed: limit, Failed: 1}) {
			t.Fatalf("got outcome=%s counts=%+v, want fail %d/1", res.Outcome, res.Counts, limit)
		}
		assertFindingCodes(t, res, []string{"standard-role-remapped"})
	})

	t.Run("standard remap after 100k+1 custom entries fails and preserves role-map-limit", func(t *testing.T) {
		data := pdfWithRoleMap("5 0 R", nil, "<< "+base+"/CExtra /P /P /Span >>")
		res := runRule(t, structure.StandardRolesNotRemapped, data)
		if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Passed: limit, Failed: 1}) {
			t.Fatalf("got outcome=%s counts=%+v, want fail %d/1", res.Outcome, res.Counts, limit)
		}
		assertFindingCodes(t, res, []string{"standard-role-remapped", facts.WhyRoleMapLimit})
	})
}

func TestCancellationAndRetry(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdfWithRoleMap("<< /P /Span /A /A >>", []string{"<< /Type /StructElem /S /Unmapped /P 4 0 R >>"}))
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, fn := range []func(context.Context, *facts.Document) (rule.Result, error){
		structure.StandardRolesNotRemapped,
		structure.RoleMapNoLoop,
		structure.CustomRolesReachStandardType,
	} {
		if _, err := fn(canceled, doc); err != context.Canceled {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		res, err := fn(t.Context(), doc)
		if err != nil || res.Complete(t.Context()) != nil || res.Outcome != rule.OutcomeFail {
			t.Fatalf("retry failed: outcome=%s err=%v", res.Outcome, err)
		}
	}
}

// TestRepairGuidanceConsistencyAndRedGreen verifies that finding messages across
// all three rules give non-conflicting repair advice and that applying the
// advised repair turns every broken document green across all three rules.
func TestRepairGuidanceConsistencyAndRedGreen(t *testing.T) {
	elem := func(s string) string { return "<< /Type /StructElem /S /" + s + " /P 4 0 R >>" }

	runAllThree := func(t *testing.T, data []byte) (std, loop, custom rule.Result) {
		t.Helper()
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		for _, pair := range []struct {
			fn  func(context.Context, *facts.Document) (rule.Result, error)
			dst *rule.Result
		}{
			{structure.StandardRolesNotRemapped, &std},
			{structure.RoleMapNoLoop, &loop},
			{structure.CustomRolesReachStandardType, &custom},
		} {
			r, err := pair.fn(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Complete(t.Context()); err != nil {
				t.Fatal(err)
			}
			*pair.dst = r
		}
		return std, loop, custom
	}

	assertClean := func(t *testing.T, label string, data []byte) {
		t.Helper()
		std, loop, custom := runAllThree(t, data)
		for _, r := range []rule.Result{std, loop, custom} {
			if r.Outcome != rule.OutcomePass && r.Outcome != rule.OutcomeNotApplicable {
				t.Fatalf("%s repaired: %s = %s (findings=%+v), want pass/not_applicable", label, r.RuleID, r.Outcome, r.Findings)
			}
		}
	}

	t.Run("X->P and P->Unmapped advises removing P without redirecting it", func(t *testing.T) {
		broken := pdfWithRoleMap("<< /X /P /P /Unmapped >>", []string{elem("X")})
		std, loop, custom := runAllThree(t, broken)
		if std.Outcome != rule.OutcomeFail || loop.Outcome != rule.OutcomePass || custom.Outcome != rule.OutcomeFail {
			t.Fatalf("broken outcomes = %s / %s / %s", std.Outcome, loop.Outcome, custom.Outcome)
		}
		for _, f := range append(std.Findings, custom.Findings...) {
			if !strings.Contains(f.Message, "Remove this entry from the RoleMap") {
				t.Errorf("%s message does not instruct removing standard entry: %q", f.RuleID, f.Message)
			}
			if strings.Contains(f.Message, "add a RoleMap entry") || strings.Contains(f.Message, "Map it directly") {
				t.Errorf("%s message conflicts by suggesting retaining/redirecting standard entry: %q", f.RuleID, f.Message)
			}
		}
		assertClean(t, "remove P->Unmapped leaving X->P", pdfWithRoleMap("<< /X /P >>", []string{elem("X")}))
	})

	t.Run("standard self-map P->P advises removal in both rules", func(t *testing.T) {
		broken := pdfWithRoleMap("<< /P /P >>", []string{elem("P")})
		std, loop, custom := runAllThree(t, broken)
		if std.Outcome != rule.OutcomeFail || loop.Outcome != rule.OutcomeFail || custom.Outcome != rule.OutcomePass {
			t.Fatalf("broken outcomes = %s / %s / %s", std.Outcome, loop.Outcome, custom.Outcome)
		}
		for _, f := range append(std.Findings, loop.Findings...) {
			if !strings.Contains(f.Message, "Remove this entry from the RoleMap") {
				t.Errorf("%s message does not instruct removing P->P: %q", f.RuleID, f.Message)
			}
			if strings.Contains(f.Message, "map a custom type") {
				t.Errorf("%s message misclassifies standard P->P as custom: %q", f.RuleID, f.Message)
			}
		}
		assertClean(t, "remove P->P", pdfWithRoleMap("", []string{elem("P")}))
	})

	t.Run("standard key entering custom cycle and custom tail into standard cycle", func(t *testing.T) {
		broken1 := pdfWithRoleMap("<< /P /A /A /B /B /A >>", []string{elem("P")})
		std, loop, custom := runAllThree(t, broken1)
		if std.Outcome != rule.OutcomeFail || loop.Outcome != rule.OutcomeFail || custom.Outcome != rule.OutcomeFail {
			t.Fatalf("broken1 outcomes = %s / %s / %s", std.Outcome, loop.Outcome, custom.Outcome)
		}
		for _, res := range []rule.Result{std, loop, custom} {
			for _, f := range res.Findings {
				if f.Facts["source"] == "P" && !strings.Contains(f.Message, "Remove this entry from the RoleMap") {
					t.Errorf("%s finding for standard source P does not advise removal: %q", f.RuleID, f.Message)
				}
			}
		}

		broken2 := pdfWithRoleMap("<< /X /P /P /Div /Div /P >>", []string{elem("X")})
		std2, loop2, custom2 := runAllThree(t, broken2)
		if std2.Outcome != rule.OutcomeFail || loop2.Outcome != rule.OutcomeFail || custom2.Outcome != rule.OutcomePass {
			t.Fatalf("broken2 outcomes = %s / %s / %s", std2.Outcome, loop2.Outcome, custom2.Outcome)
		}
		for _, f := range loop2.Findings {
			if f.Facts["source"] == "X" && !strings.Contains(f.Message, "Remove the prohibited remapping of any standard structure type") {
				t.Errorf("custom tail X into standard cycle message = %q", f.Message)
			}
		}
		assertClean(t, "remove standard cycle leaving X->P", pdfWithRoleMap("<< /X /P >>", []string{elem("X")}))
	})

	t.Run("custom/heading tails crossing a standard remap into a custom cycle advise removing the standard remap", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			brokenRM    string
			repairedRM  string
			elemS       string
			tailSources []string
		}{
			{
				name:        "H7->H6->A<->B tail-first",
				brokenRM:    "<< /H7 /H6 /H6 /A /A /B /B /A >>",
				repairedRM:  "<< /H7 /H6 >>",
				elemS:       "H7",
				tailSources: []string{"H7"},
			},
			{
				name:        "H7->H6->A<->B cycle-first",
				brokenRM:    "<< /A /B /B /A /H6 /A /H7 /H6 >>",
				repairedRM:  "<< /H7 /H6 >>",
				elemS:       "H7",
				tailSources: []string{"H7"},
			},
			{
				name:        "X->P->A<->B tail-first",
				brokenRM:    "<< /X /P /P /A /A /B /B /A >>",
				repairedRM:  "<< /X /P >>",
				elemS:       "X",
				tailSources: []string{"X"},
			},
			{
				name:        "X->P->A<->B cycle-first",
				brokenRM:    "<< /A /B /B /A /P /A /X /P >>",
				repairedRM:  "<< /X /P >>",
				elemS:       "X",
				tailSources: []string{"X"},
			},
			{
				name:        "Custom->H7->H6->A<->B tail-first",
				brokenRM:    "<< /Custom /H7 /H7 /H6 /H6 /A /A /B /B /A >>",
				repairedRM:  "<< /Custom /H7 /H7 /H6 >>",
				elemS:       "Custom",
				tailSources: []string{"Custom", "H7"},
			},
			{
				name:        "Custom->H7->H6->A<->B cycle-first",
				brokenRM:    "<< /A /B /B /A /H6 /A /H7 /H6 /Custom /H7 >>",
				repairedRM:  "<< /Custom /H7 /H7 /H6 >>",
				elemS:       "Custom",
				tailSources: []string{"Custom", "H7"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				std, loop, custom := runAllThree(t, pdfWithRoleMap(tc.brokenRM, []string{elem(tc.elemS)}))
				if std.Outcome != rule.OutcomeFail || loop.Outcome != rule.OutcomeFail || custom.Outcome != rule.OutcomeFail {
					t.Fatalf("broken outcomes = %s / %s / %s", std.Outcome, loop.Outcome, custom.Outcome)
				}
				seenTail := map[string]bool{}
				for _, f := range loop.Findings {
					src, _ := f.Facts["source"].(string)
					for _, wantTail := range tc.tailSources {
						if src == wantTail {
							seenTail[src] = true
							if !strings.Contains(f.Message, "Remove the prohibited remapping of any standard structure type") {
								t.Errorf("tail %s loop message = %q, want standard-remap removal advice", src, f.Message)
							}
							if strings.Contains(f.Message, "map it to H6") || strings.Contains(f.Message, "Map the custom types in the cycle") {
								t.Errorf("tail %s loop message gave misleading advice: %q", src, f.Message)
							}
						}
					}
				}
				for _, wantTail := range tc.tailSources {
					if !seenTail[wantTail] {
						t.Errorf("missing loop finding for tail %s", wantTail)
					}
				}
				assertClean(t, tc.name+" repaired", pdfWithRoleMap(tc.repairedRM, []string{elem(tc.elemS)}))
			})
		}
	})

	t.Run("used custom self-map X->X advises mapping to standard type, not bare removal", func(t *testing.T) {
		broken := pdfWithRoleMap("<< /X /X >>", []string{elem("X")})
		std, loop, custom := runAllThree(t, broken)
		if std.Outcome != rule.OutcomePass || loop.Outcome != rule.OutcomeFail || custom.Outcome != rule.OutcomeFail {
			t.Fatalf("broken outcomes = %s / %s / %s", std.Outcome, loop.Outcome, custom.Outcome)
		}
		for _, f := range append(loop.Findings, custom.Findings...) {
			if !strings.Contains(f.Message, "closest functionally equivalent standard structure type") {
				t.Errorf("%s message for used X->X missing mapping advice: %q", f.RuleID, f.Message)
			}
			if strings.Contains(f.Message, "Remove the self-mapping") {
				t.Errorf("%s message for used X->X advises bare removal: %q", f.RuleID, f.Message)
			}
		}
		assertClean(t, "remap X->P", pdfWithRoleMap("<< /X /P >>", []string{elem("X")}))
	})

	t.Run("direct and chained H7+ headings advise keeping heading tag and mapping to H6, not P", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			broken   []byte
			repaired []byte
		}{
			{
				name:     "direct unmapped H7",
				broken:   pdfWithRoleMap("", []string{elem("H7")}),
				repaired: pdfWithRoleMap("<< /H7 /H6 >>", []string{elem("H7")}),
			},
			{
				name:     "chained Deep->H7 unmapped",
				broken:   pdfWithRoleMap("<< /Deep /H7 >>", []string{elem("Deep")}),
				repaired: pdfWithRoleMap("<< /Deep /H7 /H7 /H6 >>", []string{elem("Deep")}),
			},
			{
				name:     "H7 self-map",
				broken:   pdfWithRoleMap("<< /H7 /H7 >>", []string{elem("H7")}),
				repaired: pdfWithRoleMap("<< /H7 /H6 >>", []string{elem("H7")}),
			},
			{
				name:     "H7 mapped to unmapped custom",
				broken:   pdfWithRoleMap("<< /H7 /Missing >>", []string{elem("H7")}),
				repaired: pdfWithRoleMap("<< /H7 /H6 >>", []string{elem("H7")}),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, loop, custom := runAllThree(t, tc.broken)
				all := append(loop.Findings, custom.Findings...)
				if len(all) == 0 {
					t.Fatal("expected findings on broken heading fixture")
				}
				for _, f := range all {
					if !strings.Contains(f.Message, "Keep the heading tag") || !strings.Contains(f.Message, "H6") {
						t.Errorf("%s message missing H6/keep-tag guidance: %q", f.RuleID, f.Message)
					}
					if strings.Contains(f.Message, "H6 or P") {
						t.Errorf("%s message still recommends P for H7+ heading: %q", f.RuleID, f.Message)
					}
				}
				assertClean(t, tc.name, tc.repaired)
			})
		}
	})

	t.Run("127-byte name limit is described as uacheck implementation limit (Annex C.1)", func(t *testing.T) {
		long := strings.Repeat("a", 128)
		data := pdfWithRoleMap("<< /A /"+long+" /Tail /A >>", []string{elem(long)})
		std, loop, custom := runAllThree(t, data)
		foundLong := 0
		for _, res := range []rule.Result{std, loop, custom} {
			for _, f := range res.Findings {
				if f.Code == facts.WhyLongName {
					foundLong++
					if !strings.Contains(f.Message, "uacheck's 127-byte name length limit") || !strings.Contains(f.Message, "Annex C.1") {
						t.Errorf("%s long-name message = %q", f.RuleID, f.Message)
					}
				}
			}
		}
		if foundLong < 4 {
			t.Fatalf("expected at least 4 long-name findings across entry/chain/element, got %d", foundLong)
		}
	})
}

func assertFindingCodes(t *testing.T, res rule.Result, want []string) {
	t.Helper()
	if len(res.Findings) != len(want) {
		t.Fatalf("got %d findings (%+v), want %d (%v)", len(res.Findings), res.Findings, len(want), want)
	}
	for i, code := range want {
		if res.Findings[i].Code != code {
			t.Errorf("finding[%d].Code = %q, want %q", i, res.Findings[i].Code, code)
		}
	}
}
