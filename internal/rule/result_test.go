package rule

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"testing"
)

// finding returns a complete finding. The code keeps the IDs of several
// findings in one result apart.
func finding(outcome Outcome, code string) Finding {
	r := Result{RuleID: "sample-rule", Findings: []Finding{
		{RuleID: "sample-rule", Outcome: outcome, Code: code, Message: "Sample.", Target: DocumentTarget()},
	}}
	// Only the finding is used. The result around it is not valid.
	if err := r.locate(context.Background()); err != nil {
		panic(err)
	}
	return r.Findings[0]
}

func findings(outcomes ...Outcome) []Finding {
	var list []Finding
	for i, outcome := range outcomes {
		list = append(list, finding(outcome, fmt.Sprintf("cause-%d", i)))
	}
	return list
}

func TestResultValidate(t *testing.T) {
	const (
		fail, warn, review = OutcomeFail, OutcomeWarn, OutcomeReview
		undecided, failure = OutcomeUndecided, OutcomeError
	)
	tests := []struct {
		name     string
		outcome  Outcome
		counts   Counts
		findings []Finding
		valid    bool
	}{
		{"pass", OutcomePass, Counts{Passed: 1}, nil, true},
		{"pass with a question", OutcomePass, Counts{Passed: 1}, findings(review), true},
		{"fail beside passes", OutcomeFail, Counts{Passed: 2, Warned: 1, Failed: 1}, findings(fail, warn), true},
		{"fail with fewer findings than items", OutcomeFail, Counts{Failed: 2}, findings(fail), true},
		{"fail stopped by an error", OutcomeFail, Counts{Failed: 1}, findings(failure), true},
		{"warn stopped by an error", OutcomeWarn, Counts{Warned: 1}, findings(failure), true},
		{"fail with unread parts", OutcomeFail, Counts{Failed: 1}, findings(fail, undecided, undecided, failure), true},
		{"warn", OutcomeWarn, Counts{Warned: 1}, findings(warn), true},
		{"warn with an unread part", OutcomeWarn, Counts{Warned: 1}, findings(warn, undecided), true},
		{"not applicable", OutcomeNotApplicable, Counts{}, nil, true},
		{"not applicable with a question", OutcomeNotApplicable, Counts{}, findings(review), true},
		{"undecided after passes", OutcomeUndecided, Counts{Passed: 1}, findings(undecided), true},
		{"undecided for several reasons", OutcomeUndecided, Counts{}, findings(undecided, undecided, review), true},
		{"undecided until a person answers", OutcomeUndecided, Counts{Passed: 1}, findings(review), true},
		{"error", OutcomeError, Counts{}, findings(failure), true},
		{"error after undecided", OutcomeError, Counts{Passed: 1}, findings(undecided, failure), true},

		{"no outcome", "", Counts{}, nil, false},
		{"error with only a question", OutcomeError, Counts{}, findings(review), false},
		{"review as an outcome", OutcomeReview, Counts{}, findings(review), false},
		{"negative count", OutcomePass, Counts{Passed: 1, Failed: -1}, nil, false},
		{"pass with nothing checked", OutcomePass, Counts{}, nil, false},
		{"pass with a failed item", OutcomePass, Counts{Passed: 1, Failed: 1}, findings(fail), false},
		{"pass with a warned item", OutcomePass, Counts{Passed: 1, Warned: 1}, findings(warn), false},
		{"pass while undecided", OutcomePass, Counts{Passed: 1}, findings(undecided), false},
		{"pass after an error", OutcomePass, Counts{Passed: 1}, findings(failure), false},
		{"pass with a fail finding", OutcomePass, Counts{Passed: 1}, findings(fail), false},
		{"pass with a warn finding", OutcomePass, Counts{Passed: 1}, findings(warn), false},
		{"fail without a failed item", OutcomeFail, Counts{}, nil, false},
		{"fail with counts only", OutcomeFail, Counts{Failed: 1}, nil, false},
		{"fail with only an undecided finding", OutcomeFail, Counts{Failed: 1}, findings(undecided), false},
		{"fail with an unexplained warning", OutcomeFail, Counts{Warned: 1, Failed: 1}, findings(fail), false},
		{"warn with counts only", OutcomeWarn, Counts{Warned: 1}, nil, false},
		{"fail with an uncounted warning", OutcomeFail, Counts{Failed: 1}, findings(fail, warn), false},
		{"warn with a failed item", OutcomeWarn, Counts{Warned: 1, Failed: 1}, findings(warn, fail), false},
		{"warn without a warned item", OutcomeWarn, Counts{}, nil, false},
		{"warn with a fail finding", OutcomeWarn, Counts{Warned: 1}, findings(warn, fail), false},
		{"not applicable with counts", OutcomeNotApplicable, Counts{Passed: 1}, nil, false},
		{"not applicable while undecided", OutcomeNotApplicable, Counts{}, findings(undecided), false},
		{"not applicable after an error", OutcomeNotApplicable, Counts{}, findings(failure), false},
		{"undecided without a reason", OutcomeUndecided, Counts{}, nil, false},
		{"undecided with a failure", OutcomeUndecided, Counts{Failed: 1}, findings(undecided, fail), false},
		{"undecided hiding an error", OutcomeUndecided, Counts{}, findings(undecided, failure), false},
		{"error without a reason", OutcomeError, Counts{}, nil, false},
		{"error with only an undecided finding", OutcomeError, Counts{}, findings(undecided), false},
		{"error with a warned item", OutcomeError, Counts{Warned: 1}, findings(failure), false},
		{"same finding twice", OutcomeUndecided, Counts{}, append(findings(undecided), findings(undecided)...), false},
	}
	for _, test := range tests {
		result := Result{RuleID: "sample-rule", Outcome: test.outcome, Counts: test.counts, Findings: test.findings}
		if err := result.Validate(); (err == nil) != test.valid {
			t.Errorf("%s: valid=%v, got error %v", test.name, test.valid, err)
		}
	}
	if err := (Result{RuleID: "Sample Rule", Outcome: OutcomeNotApplicable}).Validate(); err == nil {
		t.Error("accepted a rule id that is not kebab-case")
	}
}

func TestResultJSON(t *testing.T) {
	located := finding(OutcomeFail, "missing")
	located.ID = "0123456789ab"
	located.Facts = map[string]any{"Alt": nil}
	located.Location = Location{
		On: OnElement, Page: 2, StructPath: "/Document[1]/Figure[2]", Text: "Chart", Under: "Sales",
		ElementID: "fig-2", Object: "12 0 R", MCIDs: []int{0, 3}, BBox: &[4]float64{1, 2, 3, 4},
	}
	unknown := finding(OutcomeUndecided, "stream-unreadable")
	unknown.ID = "ba9876543210"
	unknown.Location = Location{On: OnUnknown, Why: "content-limit"}
	tests := []struct {
		result Result
		want   string
	}{
		{
			Result{RuleID: "sample-rule", Outcome: OutcomeNotApplicable},
			`{"rule_id":"sample-rule","outcome":"not_applicable","counts":{"passed":0,"warned":0,"failed":0}}`,
		},
		{
			Result{RuleID: "sample-rule", Outcome: OutcomeFail, Counts: Counts{Failed: 1}, Findings: []Finding{located, unknown}},
			`{"rule_id":"sample-rule","outcome":"fail","counts":{"passed":0,"warned":0,"failed":1},"findings":[` +
				`{"id":"0123456789ab","rule_id":"sample-rule","outcome":"fail","code":"missing","message":"Sample.",` +
				`"location":{"on":"element","page":2,"struct_path":"/Document[1]/Figure[2]","text":"Chart","under":"Sales",` +
				`"element_id":"fig-2","object":"12 0 R","mcids":[0,3],"bbox":[1,2,3,4]},"facts":{"Alt":null}},` +
				`{"id":"ba9876543210","rule_id":"sample-rule","outcome":"undecided","code":"stream-unreadable","message":"Sample.",` +
				`"location":{"on":"unknown","why":"content-limit"}}]}`,
		},
	}
	for _, test := range tests {
		got, err := json.Marshal(test.result)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != test.want {
			t.Errorf("got %s\nwant %s", got, test.want)
		}
		var back Result
		if err := json.Unmarshal(got, &back); err != nil {
			t.Fatal(err)
		}
		if err := back.Validate(); err != nil {
			t.Errorf("result is invalid after a round trip: %v", err)
		}
	}
}

func TestLocationJSON(t *testing.T) {
	tests := []struct {
		name     string
		location Location
		want     map[string]any
	}{
		{"no element id", Location{On: OnElement, Page: 1}, map[string]any{"on": "element", "page": 1.0}},
		{"empty element id", Location{On: OnElement, ElementID: ElementIDText("")}, map[string]any{"on": "element", "element_id": "<>"}},
		{"element id <>", Location{On: OnElement, ElementID: ElementIDText("<>")}, map[string]any{"on": "element", "element_id": "<3C3E>"}},
		{"font name", Location{On: OnFont, Font: EscapeName("My/Font")}, map[string]any{"on": "font", "font": "My#2FFont"}},
	}
	for _, test := range tests {
		if err := test.location.validate(); err != nil {
			t.Errorf("%s: %v", test.name, err)
		}
		data, err := json.Marshal(test.location)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: got %s, want %v", test.name, data, test.want)
		}
	}
}

// Dropped findings count like listed ones, so an answer cannot lose its reason.
func TestDropped(t *testing.T) {
	tests := []struct {
		name     string
		outcome  Outcome
		counts   Counts
		findings []Finding
		dropped  map[Outcome]int
		valid    bool
	}{
		{"some of each outcome", OutcomeFail, Counts{Failed: 9, Warned: 9}, findings(OutcomeFail, OutcomeWarn, OutcomeUndecided), map[Outcome]int{OutcomeFail: 8, OutcomeWarn: 8, OutcomeUndecided: 3}, true},
		{"question", OutcomePass, Counts{Passed: 1}, findings(OutcomeReview), map[Outcome]int{OutcomeReview: 1}, true},
		{"every failure beside an error", OutcomeFail, Counts{Failed: 9}, findings(OutcomeError), map[Outcome]int{OutcomeFail: 9}, true},
		{"failure in a pass", OutcomePass, Counts{Passed: 1}, findings(OutcomeReview), map[Outcome]int{OutcomeFail: 1}, false},
		{"undecided in a pass", OutcomePass, Counts{Passed: 1}, findings(OutcomeReview), map[Outcome]int{OutcomeUndecided: 1}, false},
		{"warning without a warned item", OutcomeFail, Counts{Failed: 1}, findings(OutcomeFail), map[Outcome]int{OutcomeWarn: 1}, false},
		{"nothing listed", OutcomeUndecided, Counts{}, nil, map[Outcome]int{OutcomeUndecided: 1}, false},
		{"none", OutcomeUndecided, Counts{}, findings(OutcomeUndecided), map[Outcome]int{OutcomeUndecided: 0}, false},
		{"no outcome of a finding", OutcomeUndecided, Counts{}, findings(OutcomeUndecided), map[Outcome]int{OutcomePass: 1}, false},
	}
	for _, test := range tests {
		r := Result{RuleID: "sample-rule", Outcome: test.outcome, Counts: test.counts, Findings: test.findings, Dropped: test.dropped}
		if err := r.Validate(); (err == nil) != test.valid {
			t.Errorf("%s: valid=%v, got error %v", test.name, test.valid, err)
		}
	}
	r := Result{RuleID: "sample-rule", Outcome: OutcomeFail, Counts: Counts{Failed: 9}, Findings: findings(OutcomeError), Dropped: map[Outcome]int{OutcomeFail: 9}}
	if list := r.UnlistedItems(); list != nil {
		t.Errorf("a finding stands in for dropped ones, which a report counts itself: %+v", list)
	}
}

func TestDropSaturates(t *testing.T) {
	r := Result{RuleID: "sample-rule", Outcome: OutcomeUndecided, Findings: findings(OutcomeUndecided)}
	r.Drop(OutcomeUndecided, math.MaxInt-5)
	r.Drop(OutcomeUndecided, 100)
	if got := r.Dropped[OutcomeUndecided]; got != math.MaxInt {
		t.Fatalf("Dropped[undecided] = %d, want math.MaxInt", got)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate after saturated Drop failed: %v", err)
	}
}
