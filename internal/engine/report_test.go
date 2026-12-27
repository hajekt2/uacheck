package engine

import (
	"context"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// A rule that uses a code reserved for the report costs only its own answer. The
// report exists and still shows that the rule counted failures.
func TestReservedCodeReachesReport(t *testing.T) {
	const broken = "note-id"
	for _, code := range []string{"failed-items-not-listed", "warned-items-not-listed"} {
		catalogue, err := rule.Builtin()
		if err != nil {
			t.Fatal(err)
		}
		counts := rule.Counts{Passed: 2, Warned: 1, Failed: 3}
		var list []Rule
		for _, def := range catalogue.Definitions() {
			result := rule.Result{RuleID: def.ID, Outcome: rule.OutcomeNotApplicable}
			if def.ID == broken {
				// The same place as in the entry that the report adds.
				result = rule.Result{RuleID: def.ID, Outcome: rule.OutcomeFail, Counts: counts, Findings: []rule.Finding{{
					RuleID: def.ID, Outcome: rule.OutcomeFail, Code: code, Message: "Seen.", Target: rule.UnknownTarget("location-not-available"),
				}}}
			}
			list = append(list, Rule{ID: def.ID, Run: func(context.Context, *facts.Document) (rule.Result, error) { return result, nil }})
		}
		results, err := run(t.Context(), catalogue.Definitions(), list, nil)
		if err != nil {
			t.Fatal(err)
		}
		f, err := report.Build(report.FileFacts{Path: "a.pdf"}, catalogue, results, report.Options{Rules: true})
		if err != nil {
			t.Fatalf("%s: no report: %v", code, err)
		}
		got := map[string]rule.Outcome{}
		for _, finding := range f.Findings {
			got[finding.Code] = finding.Outcome
		}
		if len(f.Findings) != 3 || got["rule-result-invalid"] != rule.OutcomeError ||
			got["failed-items-not-listed"] != rule.OutcomeFail || got["warned-items-not-listed"] != rule.OutcomeWarn {
			t.Errorf("%s: findings %+v", code, f.Findings)
		}
		if f.Verdict != rule.VerdictFail || f.Summary.Conformance.Items != counts {
			t.Errorf("%s: verdict %s, items %+v", code, f.Verdict, f.Summary.Conformance.Items)
		}
		for _, r := range f.Rules {
			if r.RuleID == broken && (r.Outcome != rule.OutcomeFail || r.Counts != counts || r.Open != 1) {
				t.Errorf("%s: rule %+v", code, r)
			}
		}
	}
}
