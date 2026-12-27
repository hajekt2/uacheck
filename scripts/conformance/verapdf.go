package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/rule"
)

// testRef is a clause and test number that a veraPDF report lists as failed.
type testRef struct {
	Clause string `json:"clause"`
	Test   int    `json:"testNumber"`
}

// loadVeraPDF reads a JSON report the user produced with veraPDF. It maps each
// checked file path to its failed tests. Files without a validation result are
// left out, so that they never look like a pass.
func loadVeraPDF(path string) (map[string][]testRef, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Report struct {
			Jobs []struct {
				Item struct {
					Name string `json:"name"`
				} `json:"itemDetails"`
				Validation json.RawMessage `json:"validationResult"`
			} `json:"jobs"`
		} `json:"report"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("veraPDF report: %w", err)
	}
	type validation struct {
		Details *struct {
			Failed []testRef `json:"ruleSummaries"`
		} `json:"details"`
	}
	out := map[string][]testRef{}
	for _, job := range doc.Report.Jobs {
		if len(job.Validation) == 0 {
			continue
		}
		// Older releases write one object, newer ones a list.
		var list []validation
		if job.Validation[0] == '[' {
			err = json.Unmarshal(job.Validation, &list)
		} else {
			list = make([]validation, 1)
			err = json.Unmarshal(job.Validation, &list[0])
		}
		if err != nil {
			return nil, fmt.Errorf("veraPDF report: %s: %w", job.Item.Name, err)
		}
		if len(list) == 1 && list[0].Details != nil {
			out[filepath.ToSlash(job.Item.Name)] = list[0].Details.Failed
		}
	}
	if len(out) == 0 {
		return nil, errors.New("veraPDF report: no validation results")
	}
	return out, nil
}

// difference is one point where veraPDF and uacheck disagree about one file.
type difference struct {
	File string `json:"file"`
	// Only is the tool that reports a failure.
	Only   string `json:"only"`
	Clause string `json:"clause,omitempty"`
	Test   int    `json:"test,omitempty"`
	Rule   string `json:"rule,omitempty"`
	// State is what uacheck says where only veraPDF fails.
	State string `json:"state,omitempty"`
}

type veraSummary struct {
	Compared    int          `json:"compared"`
	Differences []difference `json:"differences"`
}

func compareVeraPDF(defs []rule.Definition, results []result, reference map[string][]testRef) *veraSummary {
	sum := &veraSummary{Differences: []difference{}}
	for _, r := range results {
		tests, ok := find(reference, r.Name)
		if !ok || r.Class == classError {
			continue
		}
		sum.Compared++
		explained := map[string]bool{}
		for _, t := range tests {
			own := covering(defs, t.Clause, t.Test)
			for _, id := range own {
				explained[id] = true
			}
			if len(intersect(r.Failed, own)) > 0 {
				continue
			}
			state := "pass"
			switch {
			case len(own) == 0:
				state = "no_rule"
			case len(intersect(sortedKeys(r.Undecided), own)) > 0:
				state = "undecided"
			}
			sum.Differences = append(sum.Differences, difference{File: r.Name, Only: "verapdf", Clause: t.Clause, Test: t.Test, State: state})
		}
		for _, id := range r.Failed {
			if !explained[id] {
				i := slices.IndexFunc(defs, func(d rule.Definition) bool { return d.ID == id })
				sum.Differences = append(sum.Differences, difference{File: r.Name, Only: "uacheck", Clause: defs[i].Clause, Rule: id})
			}
		}
	}
	return sum
}

// find matches a corpus path with the paths in another tool's report, which may
// be absolute.
func find[V any](reference map[string]V, name string) (V, bool) {
	for path, value := range reference {
		if path == name || strings.HasSuffix(path, "/"+name) {
			return value, true
		}
	}
	var none V
	return none, false
}
