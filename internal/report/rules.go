package report

import (
	"io"

	"ua1.dev/uacheck/internal/rule"
)

// The formats of Explanation and Rules. The schema of the report describes them.
const (
	RuleSchemaVersion  = "uacheck-rule-1"
	RulesSchemaVersion = "uacheck-rules-1"
)

// RuleInfo is what is known about a rule without a file.
type RuleInfo struct {
	RuleID string `json:"rule_id"`
	Guidance
}

// Explanation says what one rule means.
type Explanation struct {
	SchemaVersion string `json:"schema_version"`
	RuleInfo
	// ConditionDetails has the text of each of Conditions.
	ConditionDetails []rule.Condition `json:"condition_details,omitempty"`
	// WhenUndecided is what to do then. It is empty for the two stand-ins.
	WhenUndecided string `json:"when_undecided,omitempty"`
}

const whenUndecided = "Check this point by hand. The finding says why the rule could not decide."

// Explain returns what a rule means. It also knows the two IDs that a report about
// a file without a result uses.
func Explain(catalogue *rule.Catalogue, id string) (Explanation, bool) {
	e := Explanation{SchemaVersion: RuleSchemaVersion}
	def, ok := catalogue.Lookup(id)
	if ok {
		e.WhenUndecided = whenUndecided
	}
	for _, standIn := range []rule.Definition{fileReadable, checkFinished} {
		if standIn.ID == id {
			def, ok = standIn, true
		}
	}
	if !ok {
		return Explanation{}, false
	}
	e.RuleInfo = ruleInfo(def)
	for _, id := range def.Conditions {
		if condition, ok := rule.LookupCondition(id); ok {
			e.ConditionDetails = append(e.ConditionDetails, condition)
		}
	}
	return e, true
}

func ruleInfo(def rule.Definition) RuleInfo {
	info := RuleInfo{RuleID: def.ID, Guidance: guidance(def)}
	info.Description = def.Description
	return info
}

// WriteText writes the explanation for a person to read.
func (e Explanation) WriteText(w io.Writer) error {
	var p page
	p.line("%s [%s]", e.head(), e.RuleID)
	if e.Category == rule.Conformance {
		p.line("Conformance rule: it decides the result.")
	} else {
		p.line("Quality rule: advice that never changes the result.")
	}
	p.line("")
	p.line("Meaning: %s", e.Description)
	p.line("Fix: %s", e.Remediation)
	if e.WhenUndecided != "" {
		p.line("If undecided: %s", e.WhenUndecided)
	}
	if len(e.ConditionDetails) > 0 {
		p.line("")
		p.line("Failure conditions it tests, by their number in the Matterhorn Protocol 1.1:")
		for _, c := range e.ConditionDetails {
			p.line("  %s  %s", c.ID, c.Title)
		}
	}
	return p.writeTo(w)
}

// Rules is the catalogue.
type Rules struct {
	SchemaVersion string           `json:"schema_version"`
	Rules         []RuleInfo       `json:"rules"`
	NotChecked    []rule.Condition `json:"not_checked"`
}

// ListRules returns every rule in the order of the catalogue, and the conditions
// that no rule tests.
func ListRules(catalogue *rule.Catalogue) Rules {
	list := Rules{SchemaVersion: RulesSchemaVersion, NotChecked: catalogue.NotChecked()}
	for _, def := range catalogue.Definitions() {
		list.Rules = append(list.Rules, ruleInfo(def))
	}
	return list
}

// WriteText writes one line per rule and condition.
func (r Rules) WriteText(w io.Writer) error {
	width, quality := 0, 0
	for _, info := range r.Rules {
		width = max(width, len(info.RuleID))
		if info.Category == rule.Quality {
			quality++
		}
	}
	var p page
	p.line("RULES (conformance: decides the result, quality: advice)")
	for _, info := range r.Rules {
		p.line("  %-11s  %-*s  %s", info.Category, width, info.RuleID, info.head())
	}
	if len(r.NotChecked) > 0 {
		p.line("")
		p.line("CONDITIONS THAT NO RULE TESTS YET (Matterhorn Protocol 1.1)")
		for _, c := range r.NotChecked {
			p.line("  %s  %s (%s)", c.ID, c.Title, c.Clause)
		}
	}
	p.line("")
	if len(r.NotChecked) > 0 {
		p.line("%s, %s. %s", plural(len(r.Rules)-quality, "conformance rule"), plural(quality, "quality rule"), notChecked(len(r.NotChecked)))
	} else {
		p.line("%s, %s. All %d conditions that software can decide have a rule.", plural(len(r.Rules)-quality, "conformance rule"), plural(quality, "quality rule"), rule.MachineConditionCount())
	}
	if len(r.Rules) > 0 {
		p.line("What a rule means: uacheck explain %s", r.Rules[0].RuleID)
	}
	return p.writeTo(w)
}
