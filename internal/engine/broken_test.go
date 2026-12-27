package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// The errors below break in the code that looks at them. A nil pointer of the
// first type is an error that is not nil.
type nilError struct{ cause error }

func (e *nilError) Error() string { return "read: " + e.cause.Error() }
func (e *nilError) Unwrap() error { return e.cause }

type panickingIs struct{}

func (panickingIs) Error() string { return "broken" }
func (panickingIs) Is(error) bool { panic("no answer") }

// panickingText panics again when the text of its panic is written.
type panickingText struct{}

func (panickingText) Error() string { panic(panickingText{}) }

func TestErrorThatPanicsCostsOneRule(t *testing.T) {
	var typedNil *nilError
	lost := finding(rule.OutcomeFail, "lost")
	lost.Target = targetFunc(func() error { return typedNil })
	tests := map[string]func() (rule.Result, error){
		"unwrap":             func() (rule.Result, error) { return rule.Result{}, typedNil },
		"wrapped unwrap":     func() (rule.Result, error) { return rule.Result{}, fmt.Errorf("rule: %w", typedNil) },
		"is":                 func() (rule.Result, error) { return rule.Result{}, panickingIs{} },
		"text":               func() (rule.Result, error) { return rule.Result{}, panickingText{} },
		"text of a panic":    func() (rule.Result, error) { panic(panickingText{}) },
		"error of a target":  func() (rule.Result, error) { return sample(rule.OutcomeFail, 0, 0, 1, lost), nil },
		"target, broke also": func() (rule.Result, error) { return sample(rule.OutcomeFail, 0, 0, 1, lost), typedNil },
	}
	defs := []rule.Definition{{ID: "sample"}, {ID: "after"}}
	for name, returned := range tests {
		t.Run(name, func(t *testing.T) {
			results, err := run(t.Context(), defs, []Rule{
				{ID: "sample", Run: func(context.Context, *facts.Document) (rule.Result, error) { return returned() }},
				{ID: "after", Run: func(context.Context, *facts.Document) (rule.Result, error) {
					return rule.Result{RuleID: "after", Outcome: rule.OutcomeNotApplicable}, nil
				}},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := results[0].Validate(); err != nil {
				t.Error(err)
			}
			if len(results[0].Findings) != 1 || results[0].Findings[0].Facts["error"] == "" {
				t.Errorf("got %+v", results[0])
			}
			if results[1].Outcome != rule.OutcomeNotApplicable {
				t.Errorf("the next rule was affected: %+v", results[1])
			}
		})
	}
}

// generated is a finding of a rule, with what the test knows about it.
type generated struct {
	finding rule.Finding
	usable  bool
	// id stands for the ID: findings with the same code and target share it.
	id string
}

func generateFinding(r *rand.Rand, n int) generated {
	outcomes := []rule.Outcome{rule.OutcomeFail, rule.OutcomeWarn, rule.OutcomeError, rule.OutcomeUndecided, rule.OutcomeReview}
	// The codes of the engine are allowed for rules too.
	codes := []string{"bad", "odd", "rule-stopped", "rule-result-invalid"}
	targets := []rule.Target{rule.DocumentTarget(), rule.UnknownTarget("not-known"), rule.UnknownTarget("not-read")}
	code, target := r.IntN(len(codes)), r.IntN(len(targets))
	g := generated{usable: true, id: fmt.Sprint(code, target), finding: rule.Finding{
		RuleID: "sample", Outcome: outcomes[r.IntN(len(outcomes))], Code: codes[code],
		Message: fmt.Sprintf("Seen %d.", n), Target: targets[target],
	}}
	if r.IntN(5) == 0 {
		g.finding.RuleID, g.usable = "other", false
		return g
	}
	if r.IntN(3) > 0 {
		return g
	}
	g.usable = false
	switch r.IntN(7) {
	case 0:
		g.finding.Outcome = "surprise"
	case 1:
		g.finding.Code = "Not a code"
	case 2:
		g.finding.Message = ""
	case 3:
		g.finding.Facts = map[string]any{"ratio": math.NaN()}
	case 4:
		g.finding.Target = nil
	case 5:
		g.finding.Target = targetFunc(func() error { panic("no location") })
	case 6:
		g.finding.Target = targetFunc(func() error { return errors.New("no location") })
	}
	return g
}

// Whatever a broken rule returned that is usable is in the result, and nothing
// is added except the finding of the engine.
func TestBrokenRuleKeepsWhatIsUsable(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	outcomes := append([]rule.Outcome{rule.OutcomePass, rule.OutcomeNotApplicable, "", "surprise"}, bySeverity...)
	counts := []int{-3, 0, 0, 1, 2, 7}
	broke, normal := 0, 0
	for range 20000 {
		reported := rule.Result{RuleID: "sample", Outcome: outcomes[r.IntN(len(outcomes))], Counts: rule.Counts{
			Passed: counts[r.IntN(len(counts))], Warned: counts[r.IntN(len(counts))], Failed: counts[r.IntN(len(counts))],
		}}
		if r.IntN(10) == 0 {
			reported.RuleID = "other"
		}
		var all []generated
		for n := range r.IntN(5) {
			g := generateFinding(r, n)
			all = append(all, g)
			reported.Findings = append(reported.Findings, g.finding)
		}
		var ruleErr error
		if r.IntN(3) == 0 {
			ruleErr = errors.New("broken")
		}
		complete := reported
		complete.Findings = slices.Clone(reported.Findings)
		valid := ruleErr == nil && reported.RuleID == "sample" && guard(func() error { return complete.Complete(t.Context()) }) == nil

		got, err := runRule(t.Context(), Rule{ID: "sample", Run: func(context.Context, *facts.Document) (rule.Result, error) {
			returned := reported
			returned.Findings = slices.Clone(reported.Findings)
			return returned, ruleErr
		}}, nil, MaxFindings)
		if err != nil {
			t.Fatal(err)
		}
		if err := got.Validate(); err != nil {
			t.Fatalf("%+v\nbecame %+v: %v", reported, got, err)
		}

		// What the result must hold, worked out from the generated findings.
		want := map[string]string{} // message by id
		best := map[string]int{}
		var order []string
		proved := map[rule.Outcome]bool{reported.Outcome: true}
		for _, g := range all {
			if g.finding.RuleID == "sample" {
				proved[g.finding.Outcome] = true
			}
			if !g.usable {
				continue
			}
			rank := slices.Index(bySeverity, g.finding.Outcome)
			if known, ok := best[g.id]; !ok {
				order = append(order, g.id)
			} else if rank >= known {
				continue
			}
			best[g.id], want[g.id] = rank, g.finding.Message
		}
		count := func(n int, outcome rule.Outcome) int {
			if n <= 0 && proved[outcome] {
				return 1
			}
			return max(0, n)
		}
		wantCounts := rule.Counts{Passed: max(0, reported.Counts.Passed), Warned: count(reported.Counts.Warned, rule.OutcomeWarn), Failed: count(reported.Counts.Failed, rule.OutcomeFail)}
		wantOutcome := rule.OutcomeError
		if wantCounts.Warned > 0 {
			wantOutcome = rule.OutcomeWarn
		}
		if wantCounts.Failed > 0 {
			wantOutcome = rule.OutcomeFail
		}
		var messages []string
		for _, id := range order {
			messages = append(messages, want[id])
		}
		findings := got.Findings
		if valid {
			// A rule that ends normally keeps its answer as it is.
			normal++
			wantCounts, wantOutcome = reported.Counts, reported.Outcome
		} else {
			broke++
			own := findings[0]
			if _, identity, _ := own.Target.Locate(t.Context()); identity.Type != "engine" || own.Outcome != rule.OutcomeError || own.Location.On != rule.OnDocument {
				t.Fatalf("%+v\nbecame %+v: the first finding is not the engine's", reported, got)
			}
			findings = findings[1:]
		}
		var kept []string
		for _, f := range findings {
			kept = append(kept, f.Message)
		}
		if got.RuleID != "sample" || got.Outcome != wantOutcome || got.Counts != wantCounts || !slices.Equal(kept, messages) {
			t.Fatalf("%+v\nbecame %+v\nwant %s %+v %q", reported, got, wantOutcome, wantCounts, messages)
		}
	}
	if broke < 1000 || normal < 50 {
		t.Errorf("%d broken and %d normal answers are too few to prove anything", broke, normal)
	}
}

func panicForTest() { panic("broken") }

// The report of a broken rule says where it panicked.
func TestPanicNamesItsPlace(t *testing.T) {
	var none *facts.Document
	for want, run := range map[string]func(context.Context, *facts.Document) (rule.Result, error){
		`^panic in engine\.panicForTest, broken_test\.go:\d+: broken$`: func(context.Context, *facts.Document) (rule.Result, error) {
			panicForTest()
			return rule.Result{}, nil
		},
		`^panic in engine\.TestPanicNamesItsPlace\.func2, broken_test\.go:\d+: runtime error: invalid memory address`: func(context.Context, *facts.Document) (rule.Result, error) {
			return rule.Result{RuleID: none.SHA256}, nil
		},
	} {
		results, err := runOne(t, run)
		if err != nil {
			t.Fatal(err)
		}
		if text := results[0].Findings[0].Facts["error"].(string); !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("got %q, want %s", text, want)
		}
	}
}

func runOne(t *testing.T, f func(context.Context, *facts.Document) (rule.Result, error)) ([]rule.Result, error) {
	t.Helper()
	return run(t.Context(), []rule.Definition{{ID: "sample"}}, []Rule{{ID: "sample", Run: f}}, nil)
}

// A finding may leave out the ID of its rule, but not name another one. Then it is
// dropped, and nothing is counted for it.
func TestRuleIDOfFinding(t *testing.T) {
	own := finding(rule.OutcomeWarn, "odd")
	for id, want := range map[string]rule.Result{
		"":       {Outcome: rule.OutcomeFail, Counts: rule.Counts{Warned: 1, Failed: 1}, Findings: []rule.Finding{{Code: "bad"}, {Code: "odd"}}},
		"sample": {Outcome: rule.OutcomeFail, Counts: rule.Counts{Warned: 1, Failed: 1}, Findings: []rule.Finding{{Code: "bad"}, {Code: "odd"}}},
		"other":  {Outcome: rule.OutcomeWarn, Counts: rule.Counts{Warned: 1}, Findings: []rule.Finding{{Code: "rule-result-invalid"}, {Code: "odd"}}},
	} {
		f := finding(rule.OutcomeFail, "bad")
		f.RuleID = id
		// The rule counts the failure only when the finding is about it.
		outcome, failed := rule.OutcomeFail, 1
		if id == "other" {
			outcome, failed = rule.OutcomeWarn, 0
		}
		results, err := runOne(t, func(context.Context, *facts.Document) (rule.Result, error) {
			return sample(outcome, 0, 1, failed, f, own), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		got := results[0]
		sameCode := func(a, b rule.Finding) bool { return a.Code == b.Code && a.RuleID == "sample" }
		if got.Outcome != want.Outcome || got.Counts != want.Counts || !slices.EqualFunc(got.Findings, want.Findings, sameCode) {
			t.Errorf("%q: %+v", id, got)
		}
	}
}
