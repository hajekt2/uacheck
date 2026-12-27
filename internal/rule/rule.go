// Package rule holds the types every check shares and the catalogue that
// describes each rule. It imports the standard library only.
package rule

// Category says whether a rule decides the conformance verdict.
type Category string

const (
	// Conformance rules cite a standard clause and decide the verdict.
	Conformance Category = "conformance"
	// Quality rules are advice and never change the verdict.
	Quality Category = "quality"
)

// Severity is how serious a finding is. It does not decide the verdict; the
// category does.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Definition describes one rule. Conformance rules need a Standard and Clause.
// Conditions are Matterhorn failure conditions, empty when none covers the rule.
type Definition struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Category    Category `json:"category"`
	Standard    string   `json:"standard,omitempty"`
	Clause      string   `json:"clause,omitempty"`
	Conditions  []string `json:"conditions,omitempty"`
	WCAG        []string `json:"wcag,omitempty"`
	Severity    Severity `json:"severity"`
	Remediation string   `json:"remediation"`
	// AlsoClause is a second clause that the rule implements. A report cites both. Scoring
	// goes by Clause and Conditions only.
	AlsoClause string `json:"-"`
}
