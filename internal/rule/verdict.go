package rule

import "slices"

// Verdict is the conformance answer for one document.
type Verdict string

const (
	// VerdictFail means a conformance rule failed.
	VerdictFail Verdict = "fail"
	// VerdictIncomplete means no conformance rule failed, but at least one
	// has something it could not decide.
	VerdictIncomplete Verdict = "incomplete"
	// VerdictNoFailuresFound means every conformance rule was decided and
	// none failed. It is not a claim that the document is accessible.
	VerdictNoFailuresFound Verdict = "no_failures_found"
)

// Conclude derives the verdict from the results of the conformance rules in
// defs. A conformance rule counts as incomplete unless it has exactly one
// result, free of contradictions and of undecided and error findings. Any sign
// of a failure wins over that. Quality results and review findings are ignored.
// Without any conformance rule nothing was checked, which is incomplete too.
func Conclude(defs []Definition, results []Result) Verdict {
	byID := make(map[string][]Result, len(results))
	for _, result := range results {
		byID[result.RuleID] = append(byID[result.RuleID], result)
	}
	verdict := VerdictNoFailuresFound
	if !slices.ContainsFunc(defs, func(def Definition) bool { return def.Category == Conformance }) {
		verdict = VerdictIncomplete
	}
	for _, def := range defs {
		if def.Category != Conformance {
			continue
		}
		own := byID[def.ID]
		if len(own) != 1 {
			verdict = VerdictIncomplete
		}
		for _, result := range own {
			if result.Outcome == OutcomeFail || result.Counts.Failed > 0 || result.has(OutcomeFail) {
				return VerdictFail
			}
			if result.Outcome == OutcomeUndecided || result.has(OutcomeUndecided) || result.has(OutcomeError) || result.Validate() != nil {
				verdict = VerdictIncomplete
			}
		}
	}
	return verdict
}
