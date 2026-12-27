package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestRunGivesOneResultPerRule(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := facts.Open(t.Context(), pdftest.Form(false))
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	defs := catalogue.Definitions()
	if len(results) != len(defs) {
		t.Fatalf("got %d results, want %d", len(results), len(defs))
	}
	for i, result := range results {
		if result.RuleID != defs[i].ID {
			t.Errorf("result %d is for %s, want %s", i, result.RuleID, defs[i].ID)
		}
		if err := result.Validate(); err != nil {
			t.Error(err)
		}
		if result.Outcome == rule.OutcomeError {
			t.Errorf("%s stopped: %+v", result.RuleID, result.Findings)
		}
	}
	if got := rule.Conclude(defs, results); got != rule.VerdictFail {
		t.Errorf("verdict %s for a file without metadata", got)
	}
}

// targetFunc is a target that does something while it is located.
type targetFunc func() error

func (f targetFunc) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	err := f()
	location, identity, _ := rule.UnknownTarget("not-known").Locate(ctx)
	return location, identity, err
}

func finding(outcome rule.Outcome, code string) rule.Finding {
	return rule.Finding{RuleID: "sample", Outcome: outcome, Code: code, Message: "Seen.", Target: rule.UnknownTarget("not-known")}
}

func sample(outcome rule.Outcome, passed, warned, failed int, findings ...rule.Finding) rule.Result {
	return rule.Result{RuleID: "sample", Outcome: outcome, Counts: rule.Counts{Passed: passed, Warned: warned, Failed: failed}, Findings: findings}
}

func TestBrokenRule(t *testing.T) {
	returns := func(r rule.Result, err error) func() (rule.Result, error) {
		return func() (rule.Result, error) { return r, err }
	}
	located := finding(rule.OutcomeFail, "bad")
	located.Target = targetFunc(func() error { panic("no location") })
	unprintable := finding(rule.OutcomeFail, "bad")
	unprintable.Facts = map[string]any{"ratio": math.NaN()}
	other := sample(rule.OutcomeFail, 0, 0, 1, finding(rule.OutcomeFail, "bad"))
	other.RuleID = "other"
	tests := []struct {
		name    string
		run     func() (rule.Result, error)
		outcome rule.Outcome
		counts  rule.Counts
		codes   string
	}{
		{"valid", returns(sample(rule.OutcomePass, 1, 0, 0), nil), rule.OutcomePass, rule.Counts{Passed: 1}, ""},
		{"error", returns(rule.Result{}, errors.New("broken")), rule.OutcomeError, rule.Counts{}, "rule-stopped"},
		{"panic", func() (rule.Result, error) { panic("broken") }, rule.OutcomeError, rule.Counts{}, "rule-stopped"},
		{"nothing returned", returns(rule.Result{}, nil), rule.OutcomeError, rule.Counts{}, "rule-result-invalid"},
		{"error after a failure", returns(sample(rule.OutcomeFail, 3, 0, 2, finding(rule.OutcomeFail, "bad")), errors.New("broken")), rule.OutcomeFail, rule.Counts{Passed: 3, Failed: 2}, "rule-stopped bad"},
		{"pass with a failed item", returns(sample(rule.OutcomePass, 1, 0, 2), nil), rule.OutcomeFail, rule.Counts{Passed: 1, Failed: 2}, "rule-result-invalid"},
		{"pass with a fail finding", returns(sample(rule.OutcomePass, 1, 0, 0, finding(rule.OutcomeFail, "bad")), nil), rule.OutcomeFail, rule.Counts{Passed: 1, Failed: 1}, "rule-result-invalid bad"},
		{"failed items without a finding", returns(sample(rule.OutcomeFail, 0, 0, 4), nil), rule.OutcomeFail, rule.Counts{Failed: 4}, "rule-result-invalid"},
		{"fail without a failed item", returns(sample(rule.OutcomeFail, 0, 0, 0), nil), rule.OutcomeFail, rule.Counts{Failed: 1}, "rule-result-invalid"},
		{"two causes on one item", returns(sample(rule.OutcomeFail, 0, 0, 1, finding(rule.OutcomeFail, "bad"), finding(rule.OutcomeFail, "worse")), errors.New("broken")), rule.OutcomeFail, rule.Counts{Failed: 1}, "rule-stopped bad worse"},
		{"question hides a failure", returns(sample(rule.OutcomeFail, 0, 0, 1, finding(rule.OutcomeReview, "bad"), finding(rule.OutcomeFail, "bad")), nil), rule.OutcomeFail, rule.Counts{Failed: 1}, "rule-result-invalid bad"},
		{"negative counts", returns(sample(rule.OutcomeFail, -1, -1, -1, finding(rule.OutcomeFail, "bad")), nil), rule.OutcomeFail, rule.Counts{Failed: 1}, "rule-result-invalid bad"},
		{"same finding twice", returns(sample(rule.OutcomeFail, 0, 0, 2, finding(rule.OutcomeFail, "bad"), finding(rule.OutcomeFail, "bad")), nil), rule.OutcomeFail, rule.Counts{Failed: 2}, "rule-result-invalid bad"},
		{"panic while locating", returns(sample(rule.OutcomeFail, 0, 0, 2, located, finding(rule.OutcomeFail, "worse")), nil), rule.OutcomeFail, rule.Counts{Failed: 2}, "rule-result-invalid worse"},
		{"facts JSON cannot hold", returns(sample(rule.OutcomeFail, 0, 0, 1, unprintable), nil), rule.OutcomeFail, rule.Counts{Failed: 1}, "rule-result-invalid"},
		{"result of another rule", returns(other, nil), rule.OutcomeFail, rule.Counts{Failed: 1}, "rule-result-invalid bad"},
		{"warning in a pass", returns(sample(rule.OutcomePass, 1, 0, 0, finding(rule.OutcomeWarn, "odd")), nil), rule.OutcomeWarn, rule.Counts{Passed: 1, Warned: 1}, "rule-result-invalid odd"},
		{"undecided part of a pass", returns(sample(rule.OutcomePass, 1, 0, 0, finding(rule.OutcomeUndecided, "unread")), nil), rule.OutcomeError, rule.Counts{Passed: 1}, "rule-result-invalid unread"},
	}
	defs := []rule.Definition{{ID: "sample", Category: rule.Conformance}, {ID: "after"}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, err := run(t.Context(), defs, []Rule{
				{ID: "sample", Run: func(context.Context, *facts.Document) (rule.Result, error) { return tt.run() }},
				{ID: "after", Run: func(context.Context, *facts.Document) (rule.Result, error) {
					return rule.Result{RuleID: "after", Outcome: rule.OutcomeNotApplicable}, nil
				}},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := results[0]
			var codes []string
			for _, f := range got.Findings {
				codes = append(codes, f.Code)
			}
			if got.Outcome != tt.outcome || got.Counts != tt.counts || strings.Join(codes, " ") != tt.codes {
				t.Errorf("got %s %+v %q, want %s %+v %q", got.Outcome, got.Counts, codes, tt.outcome, tt.counts, tt.codes)
			}
			if err := got.Validate(); err != nil {
				t.Error(err)
			}
			if results[1].Outcome != rule.OutcomeNotApplicable {
				t.Errorf("the next rule was affected: %+v", results[1])
			}
			if verdict := rule.Conclude(defs, results); tt.outcome == rule.OutcomeFail && verdict != rule.VerdictFail {
				t.Errorf("the failure is lost: verdict %s", verdict)
			}
		})
	}
}

func TestErrorTextIsBounded(t *testing.T) {
	got, err := broken(t.Context(), "sample", rule.Result{}, "rule-stopped", "Stopped.", errors.New("\xff"+strings.Repeat("å", 1000)), MaxFindings)
	if err != nil {
		t.Fatal(err)
	}
	text := got.Findings[0].Facts["error"].(string)
	if want := "?" + strings.Repeat("å", maxErrorText-1); text != want {
		t.Errorf("got %q", text)
	}
}

func TestMissingRuleIsAnError(t *testing.T) {
	defs := []rule.Definition{{ID: "sample", Category: rule.Conformance}}
	results, err := run(t.Context(), defs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Outcome != rule.OutcomeError || results[0].Validate() != nil || results[0].Findings[0].Code != "rule-not-run" {
		t.Errorf("got %+v", results)
	}
	if got := rule.Conclude(defs, results); got != rule.VerdictIncomplete {
		t.Errorf("verdict %s", got)
	}
}

func TestRuleListMistakesStopTheRun(t *testing.T) {
	pass := Rule{ID: "sample", Run: func(context.Context, *facts.Document) (rule.Result, error) {
		return sample(rule.OutcomePass, 1, 0, 0), nil
	}}
	defs := []rule.Definition{{ID: "sample"}}
	if results, err := run(t.Context(), defs, []Rule{pass, pass}, nil); err == nil || results != nil {
		t.Errorf("rule listed twice: got %+v, %v", results, err)
	}
	if results, err := run(t.Context(), nil, []Rule{pass}, nil); err == nil || results != nil {
		t.Errorf("rule outside the catalogue: got %+v, %v", results, err)
	}
}

func TestCancellationStopsTheRun(t *testing.T) {
	pass := sample(rule.OutcomePass, 1, 0, 0)
	tests := []struct {
		name string
		run  func(cancel func()) (rule.Result, error)
		want error
	}{
		{"rule returns it", func(cancel func()) (rule.Result, error) {
			cancel()
			return rule.Result{}, context.Canceled
		}, context.Canceled},
		{"rule ignores it", func(cancel func()) (rule.Result, error) { cancel(); return pass, nil }, context.Canceled},
		{"rule returns another error", func(cancel func()) (rule.Result, error) { cancel(); return pass, errors.New("broken") }, context.Canceled},
		{"rule panics", func(cancel func()) (rule.Result, error) { cancel(); panic("broken") }, context.Canceled},
		{"deadline of the reader", func(func()) (rule.Result, error) {
			return rule.Result{}, fmt.Errorf("read: %w", context.DeadlineExceeded)
		}, context.DeadlineExceeded},
	}
	defs := []rule.Definition{{ID: "sample"}, {ID: "after"}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			results, err := run(ctx, defs, []Rule{
				{ID: "sample", Run: func(context.Context, *facts.Document) (rule.Result, error) { return tt.run(cancel) }},
				{ID: "after", Run: func(context.Context, *facts.Document) (rule.Result, error) {
					t.Error("the run went on")
					return rule.Result{}, nil
				}},
			}, nil)
			if !errors.Is(err, tt.want) || results != nil {
				t.Errorf("got %+v, %v, want %v", results, err, tt.want)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(ctx, &facts.Document{}); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v before the first rule", err)
	}
}

// Findings are located after the rule has returned, so a stop can also arrive
// there. The rule under test is the only one: no later rule can notice for it.
func TestStopWhileLocatingStopsTheRun(t *testing.T) {
	notes := func(cancel func()) error { cancel(); return context.Canceled }
	ignores := func(cancel func()) error { cancel(); return nil }
	panics := func(cancel func()) error { cancel(); panic("no location") }
	readerDeadline := func(func()) error { return fmt.Errorf("read: %w", context.DeadlineExceeded) }
	broke := errors.New("broken")
	tests := []struct {
		name   string
		locate func(cancel func()) error
		err    error // what the rule returns beside its result
		want   error
	}{
		{"target returns it", notes, nil, context.Canceled},
		{"target ignores it", ignores, nil, context.Canceled},
		{"target panics", panics, nil, context.Canceled},
		{"deadline of the reader", readerDeadline, nil, context.DeadlineExceeded},
		{"broken rule, target returns it", notes, broke, context.Canceled},
		{"broken rule, target ignores it", ignores, broke, context.Canceled},
		{"broken rule, target panics", panics, broke, context.Canceled},
		{"broken rule, deadline of the reader", readerDeadline, broke, context.DeadlineExceeded},
	}
	defs := []rule.Definition{{ID: "sample"}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := finding(rule.OutcomeFail, "bad")
			f.Target = targetFunc(func() error { return tt.locate(cancel) })
			results, err := run(ctx, defs, []Rule{{ID: "sample", Run: func(context.Context, *facts.Document) (rule.Result, error) {
				return sample(rule.OutcomeFail, 0, 0, 1, f), tt.err
			}}}, nil)
			if !errors.Is(err, tt.want) || results != nil {
				t.Errorf("got %+v, %v, want %v", results, err, tt.want)
			}
		})
	}
	// Without rules only the results for missing checks are left to notice.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if results, err := run(ctx, defs, nil, nil); !errors.Is(err, context.Canceled) || results != nil {
		t.Errorf("missing check: got %+v, %v", results, err)
	}
}

// Every rule of the catalogue has exactly one check.
func TestEveryRuleHasOneCheck(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]int{}
	for _, r := range rules {
		checks[r.ID]++
	}
	for _, def := range catalogue.Definitions() {
		if checks[def.ID] != 1 {
			t.Errorf("%s has %d checks", def.ID, checks[def.ID])
		}
		delete(checks, def.ID)
	}
	if len(checks) > 0 {
		t.Errorf("not in the catalogue: %v", slices.Sorted(maps.Keys(checks)))
	}
}
