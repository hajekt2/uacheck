package rule

import (
	"errors"
	"fmt"
	"math"
	"regexp"
)

// Outcome is what one rule concluded about one document, or what one finding
// says. For a rule the first that applies wins: fail, warn, error, undecided.
type Outcome string

const (
	OutcomePass          Outcome = "pass"
	OutcomeFail          Outcome = "fail"
	OutcomeWarn          Outcome = "warn"
	OutcomeNotApplicable Outcome = "not_applicable"
	OutcomeUndecided     Outcome = "undecided"
	// OutcomeError means the rule stopped before it was done.
	OutcomeError Outcome = "error"
	// OutcomeReview is for findings only, never for a result.
	OutcomeReview Outcome = "review"
)

// ofFinding reports whether a finding can have the outcome.
func (o Outcome) ofFinding() bool {
	switch o {
	case OutcomeFail, OutcomeWarn, OutcomeReview, OutcomeUndecided, OutcomeError:
		return true
	}
	return false
}

// Counts is the number of checked items by result.
type Counts struct {
	Passed int `json:"passed"`
	Warned int `json:"warned"`
	Failed int `json:"failed"`
}

// Result is what one rule reports. A fail or warn result may also carry
// undecided and error findings for the parts the rule could not check.
type Result struct {
	RuleID   string    `json:"rule_id"`
	Outcome  Outcome   `json:"outcome"`
	Counts   Counts    `json:"counts"`
	Findings []Finding `json:"findings,omitempty"`
	// Dropped counts the findings that are not in Findings because there are too
	// many, by outcome. It says nothing new about Counts or Outcome.
	Dropped map[Outcome]int `json:"dropped,omitempty"`
}

// Drop counts n findings that the caller leaves out.
func (r *Result) Drop(outcome Outcome, n int) {
	if r.Dropped == nil {
		r.Dropped = map[Outcome]int{}
	}
	r.Dropped[outcome] = satAdd(r.Dropped[outcome], n)
}

func satAdd(a, b int) int {
	if b > 0 && a > math.MaxInt-b {
		return math.MaxInt
	}
	if b < 0 && a < math.MinInt-b {
		return math.MinInt
	}
	return a + b
}

var kebabCase = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// has reports whether any finding has the outcome, also one that was dropped.
func (r Result) has(outcome Outcome) bool {
	if r.Dropped[outcome] > 0 {
		return true
	}
	for _, f := range r.Findings {
		if f.Outcome == outcome {
			return true
		}
	}
	return false
}

// Validate rejects a result whose parts contradict each other. Findings need
// their location and ID, so call Complete first.
func (r Result) Validate() error {
	if err := r.validate(Finding.validate); err != nil {
		return err
	}
	seen := make(map[string]int, len(r.Findings))
	for i, f := range r.Findings {
		if first, ok := seen[f.ID]; ok {
			return fmt.Errorf("rule: result %s: findings %d and %d have the same id %s", r.RuleID, first, i, f.ID)
		}
		seen[f.ID] = i
	}
	return nil
}

// ValidateReported rejects what Validate would reject about the part that the rule
// wrote itself. It needs no location or ID, so it is cheap for any number of findings.
func (r Result) ValidateReported() error { return r.validate(Finding.ValidateReported) }

func (r Result) validate(finding func(f Finding, ruleID string) error) error {
	if !kebabCase.MatchString(r.RuleID) {
		return fmt.Errorf("rule: result has invalid rule id %q", r.RuleID)
	}
	if err := r.ValidateOutcome(); err != nil {
		return fmt.Errorf("rule: result %s: %w", r.RuleID, err)
	}
	if len(r.Dropped) > 0 && len(r.Findings) == 0 {
		return fmt.Errorf("rule: result %s: every finding was dropped", r.RuleID)
	}
	for i, f := range r.Findings {
		if err := finding(f, r.RuleID); err != nil {
			return fmt.Errorf("rule: result %s: finding %d: %w", r.RuleID, i, err)
		}
	}
	return nil
}

// ValidateOutcome compares the outcome with the counts and findings, and looks at
// nothing else. Failed items need at least one fail finding and the other way round,
// and so do warned items. Only a rule that stopped with an error may lack them. One
// finding can stand for several items, so the numbers can differ. Review findings
// go with every outcome, and are reason enough for an undecided one: then a person
// has to decide. Dropped findings count like listed ones.
func (r Result) ValidateOutcome() error {
	for outcome, n := range r.Dropped {
		if !outcome.ofFinding() || n < 1 {
			return fmt.Errorf("invalid number of dropped findings: %d %q", n, outcome)
		}
	}
	c := r.Counts
	open := r.has(OutcomeUndecided) || r.has(OutcomeError)
	switch {
	case c.Passed < 0 || c.Warned < 0 || c.Failed < 0:
		return errors.New("negative count")
	case r.has(OutcomeFail) && c.Failed == 0:
		return errors.New("fail finding without a failed item")
	case r.has(OutcomeWarn) && c.Warned == 0:
		return errors.New("warn finding without a warned item")
	case c.Failed > 0 && !r.has(OutcomeFail) && !r.has(OutcomeError):
		return errors.New("failed item without a fail finding")
	case c.Warned > 0 && !r.has(OutcomeWarn) && !r.has(OutcomeError):
		return errors.New("warned item without a warn finding")
	}
	switch r.Outcome {
	case OutcomeFail:
		if c.Failed == 0 {
			return errors.New("fail without a failed item")
		}
	case OutcomeWarn:
		if c.Warned == 0 || c.Failed > 0 {
			return errors.New("warn needs warned items and no failed item")
		}
	case OutcomePass:
		if c.Passed == 0 || c.Warned > 0 || c.Failed > 0 || open {
			return errors.New("pass needs passed items only")
		}
	case OutcomeNotApplicable:
		if c != (Counts{}) || open {
			return errors.New("not_applicable cannot carry counts, undecided or error findings")
		}
	case OutcomeUndecided, OutcomeError:
		if c.Warned > 0 || c.Failed > 0 {
			return fmt.Errorf("%s cannot carry warned or failed items", r.Outcome)
		}
		if !r.has(r.Outcome) && (r.Outcome == OutcomeError || !r.has(OutcomeReview)) {
			return fmt.Errorf("%s needs a finding that names the reason", r.Outcome)
		}
		if r.Outcome == OutcomeUndecided && r.has(OutcomeError) {
			return errors.New("undecided hides an error finding")
		}
	default:
		return fmt.Errorf("invalid result outcome %q", r.Outcome)
	}
	return nil
}
