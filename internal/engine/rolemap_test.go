package engine

import (
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func runAll(t *testing.T, root string, extra ...string) map[string]rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged(root, []string{""}, extra...))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	byID := make(map[string]rule.Result, len(results))
	for _, r := range results {
		byID[r.RuleID] = r
	}
	return byID
}

// TestRoleMapHeadingAndQualityCrossChecks verifies that:
//   - H7+ retains heading level semantics for heading rules even when it fails
//     custom-roles-reach-standard-type (ISO 14289-1, 7.1 and 7.4.3).
//   - Mapping H7 to H6 (or P) makes all three role-map rules pass while heading
//     rules still see the element as H7.
//   - Private subtrees do not trigger custom-roles-reach-standard-type on their
//     descendants, while private-element-placement still checks Private itself.
//   - Existing quality placement rules (Document, Part, Private, P) keep their
//     exact judgments for role-mapped types.
func TestRoleMapHeadingAndQualityCrossChecks(t *testing.T) {
	t.Run("unmapped H7 keeps heading level while failing custom-roles-reach-standard-type", func(t *testing.T) {
		kids := el("H1") + el("H2") + el("H3") + el("H4") + el("H5") + el("H6") + el("H7")
		res := runAll(t, "/K << /S /Document /K ["+kids+"] >>")

		if r := res["standard-roles-not-remapped"]; r.Outcome != rule.OutcomeNotApplicable {
			t.Errorf("standard-roles-not-remapped = %s, want not_applicable", r.Outcome)
		}
		if r := res["role-map-no-loop"]; r.Outcome != rule.OutcomeNotApplicable {
			t.Errorf("role-map-no-loop = %s, want not_applicable", r.Outcome)
		}
		if r := res["custom-roles-reach-standard-type"]; r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Passed: 7, Failed: 1}) {
			t.Errorf("custom-roles-reach-standard-type = %s %+v, want fail 7p/1f", r.Outcome, r.Counts)
		}
		// Heading rules still recognize H7 as level 7 following H6 (no skip).
		if r := res["numbered-headings-do-not-skip-level"]; r.Outcome != rule.OutcomePass {
			t.Errorf("numbered-headings-do-not-skip-level = %s, want pass", r.Outcome)
		}
		if r := res["first-numbered-heading-h1"]; r.Outcome != rule.OutcomePass {
			t.Errorf("first-numbered-heading-h1 = %s, want pass", r.Outcome)
		}
	})

	t.Run("unmapped H8 after H6 is still caught as skipped heading level", func(t *testing.T) {
		kids := el("H1") + el("H2") + el("H3") + el("H4") + el("H5") + el("H6") + el("H8")
		res := runAll(t, "/K << /S /Document /K ["+kids+"] >>")

		if r := res["custom-roles-reach-standard-type"]; r.Outcome != rule.OutcomeFail || r.Counts.Failed != 1 {
			t.Errorf("custom-roles-reach-standard-type = %s %+v, want fail 1", r.Outcome, r.Counts)
		}
		if r := res["numbered-headings-do-not-skip-level"]; r.Outcome != rule.OutcomeFail {
			t.Errorf("numbered-headings-do-not-skip-level = %s, want fail (H8 after H6 skips H7)", r.Outcome)
		}
	})

	t.Run("H7 mapped to P passes all role-map rules and retains heading level H7", func(t *testing.T) {
		kids := el("H1") + el("H2") + el("H3") + el("H4") + el("H5") + el("H6") + el("H7")
		res := runAll(t, "/RoleMap << /H7 /P >> /K << /S /Document /K ["+kids+"] >>")

		for _, id := range []string{"standard-roles-not-remapped", "role-map-no-loop", "custom-roles-reach-standard-type"} {
			if r := res[id]; r.Outcome != rule.OutcomePass {
				t.Errorf("%s = %s %+v, want pass", id, r.Outcome, r.Findings)
			}
		}
		if r := res["numbered-headings-do-not-skip-level"]; r.Outcome != rule.OutcomePass {
			t.Errorf("numbered-headings-do-not-skip-level = %s, want pass", r.Outcome)
		}
		// H7 keeps its heading interpretation rather than being judged as P placement.
		if r := res["p-element-placement"]; r.Outcome != rule.OutcomeNotApplicable {
			t.Errorf("p-element-placement = %s, want not_applicable (H7 stays a heading)", r.Outcome)
		}
	})

	t.Run("chained custom heading Deep->H7->H6 passes all role-map rules and retains heading level H7", func(t *testing.T) {
		kids := el("H1") + el("H2") + el("H3") + el("H4") + el("H5") + el("H6") + el("Deep")
		res := runAll(t, "/RoleMap << /Deep /H7 /H7 /H6 >> /K << /S /Document /K ["+kids+"] >>")

		for _, id := range []string{"standard-roles-not-remapped", "role-map-no-loop", "custom-roles-reach-standard-type"} {
			if r := res[id]; r.Outcome != rule.OutcomePass {
				t.Errorf("%s = %s %+v, want pass", id, r.Outcome, r.Findings)
			}
		}
		if r := res["numbered-headings-do-not-skip-level"]; r.Outcome != rule.OutcomePass {
			t.Errorf("numbered-headings-do-not-skip-level = %s, want pass", r.Outcome)
		}
		// H6 placement is not triggered for H7+, because Deep resolves to H7.
		if r := res["h6-element-placement"]; r.Counts.Passed != 1 || r.Counts.Failed != 0 {
			t.Errorf("h6-element-placement = %+v, want only the H6 element (1p/0f)", r.Counts)
		}
	})

	t.Run("repaired X->P control has no role-map or placement regressions", func(t *testing.T) {
		kids := el("X")
		res := runAll(t, "/RoleMap << /X /P >> /K << /S /Document /K ["+kids+"] >>")

		for _, id := range []string{"standard-roles-not-remapped", "role-map-no-loop", "custom-roles-reach-standard-type", "p-element-placement"} {
			if r := res[id]; r.Outcome != rule.OutcomePass {
				t.Errorf("%s = %s %+v, want pass", id, r.Outcome, r.Findings)
			}
		}
	})

	t.Run("Private subtree hides custom descendants while Private placement still runs", func(t *testing.T) {
		// Private directly in L fails private-element-placement (quality), while its
		// custom descendant is ignored by custom-roles-reach-standard-type.
		kids := el("L", el("Private", el("OpaqueAppTag")))
		res := runAll(t, "/RoleMap << /AppData /Private >> /K << /S /Document /K ["+kids+el("AppData", el("AnotherOpaque"))+"] >>")

		if r := res["custom-roles-reach-standard-type"]; r.Outcome != rule.OutcomePass {
			t.Errorf("custom-roles-reach-standard-type = %s %+v, want pass", r.Outcome, r.Findings)
		}
		if r := res["private-element-placement"]; r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Passed: 1, Failed: 1}) {
			t.Errorf("private-element-placement = %s %+v, want fail 1p/1f", r.Outcome, r.Counts)
		}
	})

	t.Run("role-mapped custom Document, Part and P keep placement advice intact", func(t *testing.T) {
		kids := el("MyPart", el("MyDoc", el("MyPara")))
		res := runAll(t, "/RoleMap << /MyDoc /Document /MyPart /Part /MyPara /P >> /K << /S /Document /K ["+kids+"] >>")

		for _, id := range []string{"standard-roles-not-remapped", "role-map-no-loop", "custom-roles-reach-standard-type"} {
			if r := res[id]; r.Outcome != rule.OutcomePass {
				t.Errorf("%s = %s %+v, want pass", id, r.Outcome, r.Findings)
			}
		}
		if r := res["part-element-placement"]; r.Outcome != rule.OutcomePass {
			t.Errorf("part-element-placement = %s, want pass", r.Outcome)
		}
		if r := res["document-structure-root"]; r.Outcome != rule.OutcomeWarn {
			t.Errorf("document-structure-root = %s, want warn for nested Document", r.Outcome)
		}
		if r := res["p-element-placement"]; r.Outcome != rule.OutcomePass {
			t.Errorf("p-element-placement = %s, want pass", r.Outcome)
		}
	})
}

func TestRoleMapCatalogueOrderAndSingleRegistration(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	defs := catalogue.Definitions()
	seen := map[string]int{}
	for i, d := range defs {
		seen[d.ID] = i
	}
	stdIdx, ok1 := seen["standard-roles-not-remapped"]
	loopIdx, ok2 := seen["role-map-no-loop"]
	customIdx, ok3 := seen["custom-roles-reach-standard-type"]
	if !ok1 || !ok2 || !ok3 || !(stdIdx < loopIdx && loopIdx < customIdx) {
		t.Fatalf("unexpected catalogue order: std=%d(%v) loop=%d(%v) custom=%d(%v)", stdIdx, ok1, loopIdx, ok2, customIdx, ok3)
	}
	nativeCount := map[string]int{}
	for _, r := range rules {
		nativeCount[r.ID]++
	}
	for _, id := range []string{"standard-roles-not-remapped", "role-map-no-loop", "custom-roles-reach-standard-type"} {
		if nativeCount[id] != 1 {
			t.Fatalf("native registration count for %s = %d, want 1", id, nativeCount[id])
		}
	}
}
