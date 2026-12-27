package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/rule"
)

const (
	kindMiss       = "miss"
	kindFalseAlarm = "false_alarm"
	// kindIncomplete is for a file that should pass and stays undecided on purpose.
	// One that is not listed is no surprise.
	kindIncomplete = "incomplete"

	// statusOpen is a known gap to close; statusAccepted is a disagreement we
	// keep because the standard supports our answer.
	statusOpen     = "open"
	statusAccepted = "accepted"
)

// disagreement is a miss, a false alarm or an incomplete file. The latter two have
// one entry per rule. A miss names the rule that should catch it, or none when no
// rule covers the requirement yet.
type disagreement struct {
	Corpus string `json:"corpus"`
	File   string `json:"file"`
	Kind   string `json:"kind"`
	Rule   string `json:"rule,omitempty"`
	Status string `json:"status,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type key struct{ corpus, file, kind, rule string }

// key ignores the rule of a miss: nothing failed, so the run cannot name one.
func (d disagreement) key() key {
	k := key{d.Corpus, d.File, d.Kind, d.Rule}
	if d.Kind == kindMiss {
		k.rule = ""
	}
	return k
}

func loadExpectations(path string, defs []rule.Definition) ([]disagreement, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Version int            `json:"version"`
		Entries []disagreement `json:"entries"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("expectations: %w", err)
	}
	if doc.Version != 1 {
		return nil, fmt.Errorf("expectations: version %d, want 1", doc.Version)
	}
	seen := map[key]bool{}
	var problems []error
	for _, d := range doc.Entries {
		if err := d.validate(defs); err != nil {
			problems = append(problems, fmt.Errorf("expectations: %s: %w", d.File, err))
		}
		if seen[d.key()] {
			problems = append(problems, fmt.Errorf("expectations: %s: listed twice", d.File))
		}
		seen[d.key()] = true
	}
	return doc.Entries, errors.Join(problems...)
}

func (d disagreement) validate(defs []rule.Definition) error {
	conformance := slices.ContainsFunc(defs, func(def rule.Definition) bool {
		return def.ID == d.Rule && def.Category == rule.Conformance
	})
	switch {
	case d.Corpus == "" || d.File == "":
		return errors.New("needs corpus and file")
	case d.Status != statusOpen && d.Status != statusAccepted:
		return fmt.Errorf("status %q is neither open nor accepted", d.Status)
	case !strings.Contains(d.Reason, "clause "):
		return errors.New("reason must cite the clause")
	case d.Rule != "" && !conformance:
		return fmt.Errorf("%q is not a conformance rule", d.Rule)
	case d.Kind != kindMiss && d.Rule == "":
		return errors.New("needs a rule")
	case d.Kind != kindFalseAlarm && d.Kind != kindMiss && d.Kind != kindIncomplete:
		return fmt.Errorf("unknown kind %q", d.Kind)
	}
	if d.Kind == kindMiss && d.Rule != "" {
		f, err := d.labelled()
		if err != nil {
			return err
		}
		if !slices.Contains(coveringFile(defs, f), d.Rule) {
			return fmt.Errorf("rule %q does not cover clause %s test %d", d.Rule, f.Clause, f.Test)
		}
	}
	return nil
}

// labelled returns the clause and conditions of the file that d is about.
func (d disagreement) labelled() (file, error) {
	f := file{Corpus: d.Corpus}
	var err error
	if d.Corpus != corpusDefects {
		f.Clause, f.Test, _, err = parseName(d.File)
		return f, err
	}
	cases, err := defectCases()
	for _, c := range cases {
		if f = c.file(layoutPlain); f.Name == d.File {
			return f, nil
		}
	}
	return f, errors.Join(err, errors.New("not in the defect set"))
}

func observed(results []result) []disagreement {
	var out []disagreement
	for _, r := range results {
		d := disagreement{Corpus: r.Corpus, File: r.Name}
		switch r.Class {
		case classMissed:
			d.Kind = kindMiss
			out = append(out, d)
		case classFalseAlarm, classIncomplete:
			d.Kind = string(r.Class)
			for _, id := range r.Rules {
				d.Rule = id
				out = append(out, d)
			}
		}
	}
	return out
}

// compare returns the disagreements that are not listed, the listed ones that no
// longer occur, and how many listed ones did occur by status. Entries of a
// corpus that was not run are left alone, as are files that could not be checked.
func compare(listed []disagreement, results []result, ran map[string]string) (unlisted, stale []disagreement, open, accepted int) {
	entries := make(map[key]disagreement, len(listed))
	for _, d := range listed {
		entries[d.key()] = d
	}
	for _, d := range observed(results) {
		entry, ok := entries[d.key()]
		switch {
		case !ok && d.Kind == kindIncomplete:
		case !ok:
			unlisted = append(unlisted, d)
		case entry.Status == statusOpen:
			open++
		default:
			accepted++
		}
		delete(entries, d.key())
	}
	broken := map[[2]string]bool{}
	for _, r := range results {
		if r.Class == classError {
			broken[[2]string{r.Corpus, r.Name}] = true
		}
	}
	for _, d := range listed {
		_, left := entries[d.key()]
		if _, run := ran[d.Corpus]; left && run && !broken[[2]string{d.Corpus, d.File}] {
			stale = append(stale, d)
		}
	}
	return unlisted, stale, open, accepted
}
