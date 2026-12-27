package engine

import (
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// runOn returns the results of a whole run by rule.
func runOn(t *testing.T, data []byte) map[string]rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	byRule := map[string]rule.Result{}
	for _, r := range results {
		byRule[r.RuleID] = r
	}
	return byRule
}
