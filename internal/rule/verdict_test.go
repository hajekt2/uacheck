package rule

import "testing"

func TestConclude(t *testing.T) {
	defs := []Definition{
		{ID: "first", Category: Conformance},
		{ID: "second", Category: Conformance},
		{ID: "advice", Category: Quality},
	}
	result := func(id string, outcome Outcome, counts Counts, outcomes ...Outcome) Result {
		r := Result{RuleID: id, Outcome: outcome, Counts: counts, Findings: findings(outcomes...)}
		for i := range r.Findings {
			r.Findings[i].RuleID = id
		}
		return r
	}
	const (
		fail, warn, review = OutcomeFail, OutcomeWarn, OutcomeReview
		undecided, failure = OutcomeUndecided, OutcomeError
	)
	one, warned, failed := Counts{Passed: 1}, Counts{Warned: 1}, Counts{Failed: 1}
	pass := func(id string) Result { return result(id, OutcomePass, one) }
	noID := result("second", OutcomePass, one, review)
	noID.Findings[0].ID = ""

	tests := []struct {
		name    string
		results []Result
		want    Verdict
	}{
		{"all pass", []Result{pass("first"), pass("second")}, VerdictNoFailuresFound},
		{"warn and not applicable", []Result{result("first", warn, warned, warn), result("second", OutcomeNotApplicable, Counts{})}, VerdictNoFailuresFound},
		{"failure", []Result{pass("first"), result("second", fail, failed, fail)}, VerdictFail},
		{"failure after undecided", []Result{result("first", undecided, Counts{}, undecided), result("second", fail, failed, fail)}, VerdictFail},
		{"undecided", []Result{pass("first"), result("second", undecided, Counts{}, undecided)}, VerdictIncomplete},
		{"error", []Result{pass("first"), result("second", failure, Counts{}, failure)}, VerdictIncomplete},
		{"missing result", []Result{pass("first")}, VerdictIncomplete},
		{"no results", nil, VerdictIncomplete},

		{"fail plus undecided", []Result{pass("first"), result("second", fail, failed, fail, undecided)}, VerdictFail},
		{"fail plus error", []Result{pass("first"), result("second", fail, failed, fail, failure)}, VerdictFail},
		{"warn plus undecided", []Result{pass("first"), result("second", warn, warned, warn, undecided)}, VerdictIncomplete},
		{"warn plus error", []Result{pass("first"), result("second", warn, warned, warn, failure)}, VerdictIncomplete},
		{"undecided plus error", []Result{pass("first"), result("second", failure, Counts{}, undecided, failure)}, VerdictIncomplete},
		{"only questions", []Result{result("first", OutcomeNotApplicable, Counts{}, review), result("second", OutcomePass, one, review, review)}, VerdictNoFailuresFound},
		{"undecided until a person answers", []Result{pass("first"), result("second", undecided, Counts{}, review)}, VerdictIncomplete},
		{"question plus undecided", []Result{pass("first"), result("second", undecided, Counts{}, review, undecided)}, VerdictIncomplete},
		{"question plus failure", []Result{pass("first"), result("second", fail, failed, review, fail)}, VerdictFail},

		{"no outcome", []Result{pass("first"), result("second", "", Counts{})}, VerdictIncomplete},
		{"pass with an undecided finding", []Result{pass("first"), result("second", OutcomePass, one, undecided)}, VerdictIncomplete},
		{"pass with an error finding", []Result{pass("first"), result("second", OutcomePass, one, failure)}, VerdictIncomplete},
		{"undecided without a reason", []Result{pass("first"), result("second", undecided, Counts{})}, VerdictIncomplete},
		{"finding without an id", []Result{pass("first"), noID}, VerdictIncomplete},
		{"failed count with another outcome", []Result{pass("first"), result("second", OutcomePass, failed)}, VerdictFail},
		{"fail finding with another outcome", []Result{pass("first"), result("second", OutcomePass, one, fail)}, VerdictFail},
		{"fail outcome without a failed item", []Result{pass("first"), result("second", fail, Counts{})}, VerdictFail},
		{"pass and not applicable for one rule", []Result{pass("first"), pass("second"), result("second", OutcomeNotApplicable, Counts{})}, VerdictIncomplete},
		{"same result twice", []Result{pass("first"), pass("second"), pass("second")}, VerdictIncomplete},
		{"two results, one failed", []Result{pass("first"), pass("second"), result("second", fail, failed)}, VerdictFail},

		{"failed item without a finding", []Result{pass("first"), result("second", fail, failed)}, VerdictFail},
		{"warned item without a finding", []Result{pass("first"), result("second", warn, warned)}, VerdictIncomplete},

		{"quality failure", []Result{pass("first"), pass("second"), result("advice", fail, failed, fail)}, VerdictNoFailuresFound},
		{"quality undecided", []Result{pass("first"), pass("second"), result("advice", undecided, Counts{}, undecided)}, VerdictNoFailuresFound},
		{"quality error", []Result{pass("first"), pass("second"), result("advice", failure, Counts{}, failure)}, VerdictNoFailuresFound},
	}
	for _, test := range tests {
		if got := Conclude(defs, test.results); got != test.want {
			t.Errorf("%s: got %s, want %s", test.name, got, test.want)
		}
	}
	for _, none := range [][]Definition{nil, defs[2:]} {
		if got := Conclude(none, []Result{pass("advice")}); got != VerdictIncomplete {
			t.Errorf("%d definitions without a conformance rule: got %s", len(none), got)
		}
	}
}
