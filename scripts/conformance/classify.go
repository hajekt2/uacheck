package main

import (
	"slices"

	"ua1.dev/uacheck/internal/rule"
)

type class string

const (
	// Known failures.
	classCaught    class = "caught"
	classOther     class = "caught_by_other"
	classUndecided class = "undecided"
	classMissed    class = "missed"
	// Known good files.
	classClean      class = "clean"
	classIncomplete class = "incomplete"
	classFalseAlarm class = "false_alarm"

	// classDisputed files have no agreed answer and are not scored.
	classDisputed class = "disputed"

	classError class = "error"
)

type result struct {
	file
	Class class `json:"class"`
	// Rules are the rules responsible for the class.
	Rules []string `json:"rules,omitempty"`
	// Failed and Undecided are all conformance rules in that state. A rule that
	// failed and could not decide the rest is in both.
	Failed    []string          `json:"failed,omitempty"`
	Undecided map[string]string `json:"undecided,omitempty"`
	Detail    string            `json:"detail,omitempty"`
}

// classify compares one report with what the file is labelled as.
func classify(defs []rule.Definition, f file, r report) result {
	out := result{file: f, Undecided: map[string]string{}}
	for _, def := range defs {
		if def.Category != rule.Conformance {
			continue
		}
		// A rule can be in both states. label decides which one counts.
		got := r[def.ID]
		if got.Outcome == rule.OutcomeFail {
			out.Failed = append(out.Failed, def.ID)
		}
		if got.undecided() {
			out.Undecided[def.ID] = got.Reason
		}
	}
	slices.Sort(out.Failed)
	out.label(defs, nil)
	return out
}

// label sets the class. A failure of a rule in ignore does not catch a defect.
func (r *result) label(defs []rule.Definition, ignore []string) {
	r.Rules = nil
	if r.Disputed {
		r.Class = classDisputed
		return
	}
	if !r.ExpectFail {
		switch {
		case len(r.Failed) > 0:
			r.Class, r.Rules = classFalseAlarm, r.Failed
		case len(r.Undecided) > 0:
			r.Class, r.Rules = classIncomplete, sortedKeys(r.Undecided)
		default:
			r.Class = classClean
		}
		return
	}

	failed := slices.DeleteFunc(slices.Clone(r.Failed), func(id string) bool { return slices.Contains(ignore, id) })
	own := coveringFile(defs, r.file)
	caught := intersect(failed, own)
	open := intersect(sortedKeys(r.Undecided), own)
	switch {
	case len(caught) > 0:
		r.Class, r.Rules = classCaught, caught
	case len(failed) > 0:
		r.Class, r.Rules = classOther, failed
	case len(open) > 0:
		r.Class, r.Rules = classUndecided, open
	default:
		r.Class = classMissed
	}
}

func intersect(ids, allowed []string) []string {
	var both []string
	for _, id := range ids {
		if slices.Contains(allowed, id) {
			both = append(both, id)
		}
	}
	return both
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
