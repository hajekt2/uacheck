package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"

	"ua1.dev/uacheck/internal/rule"
)

const (
	corpusDefects = "defect-set"
	// layoutPlain is the layout that is scored. The other layouts hold the same
	// documents and are only compared with it.
	layoutPlain = "plain"
)

//go:embed defectset/cases.json
var defectCasesJSON []byte

// defectCase is one entry of cases.json, which defectset/generate.py writes.
type defectCase struct {
	ID         string   `json:"id"`
	Expect     string   `json:"expect"` // good, allowed, fail or disputed
	Base       string   `json:"base"`
	Clause     string   `json:"clause"`
	Conditions []string `json:"conditions"`
	// SHA256 is the hash of the generated file in each layout.
	SHA256 map[string]string `json:"sha256"`
}

func (c defectCase) file(layout string) file {
	f := file{
		Corpus: corpusDefects, Name: layout + "/" + c.ID + ".pdf", Clause: c.Clause, Conditions: c.Conditions,
		ExpectFail: c.Expect == "fail", Disputed: c.Expect == "disputed", layout: layout, sha256: c.SHA256[layout],
	}
	if c.Expect != "good" {
		f.base = layoutPlain + "/base-" + c.Base + ".pdf"
	}
	return f
}

func defectCases() ([]defectCase, error) {
	var cases []defectCase
	if err := json.Unmarshal(defectCasesJSON, &cases); err != nil {
		return nil, fmt.Errorf("defect set: %w", err)
	}
	return cases, nil
}

// loadDefectSet lists the generated files under root, plain layout first, and
// verifies that they are the ones the expectations were written for.
func loadDefectSet(root string) ([]file, error) {
	cases, err := defectCases()
	if err != nil {
		return nil, err
	}
	var plain, others []file
	for _, c := range cases {
		for layout := range c.SHA256 {
			f := c.file(layout)
			if f.path, err = filepath.Abs(filepath.Join(root, filepath.FromSlash(f.Name))); err != nil {
				return nil, err
			}
			if err := verify(f); err != nil {
				return nil, err
			}
			if layout == layoutPlain {
				plain = append(plain, f)
			} else {
				others = append(others, f)
			}
		}
	}
	return append(plain, others...), nil
}

// discountBases labels the defect files again without the rules that already
// fail on the base document: those do not answer the seeded defect.
func discountBases(defs []rule.Definition, results []result) {
	failed := map[string][]string{}
	for _, r := range results {
		failed[r.Name] = r.Failed
	}
	for i := range results {
		if r := &results[i]; r.base != "" && r.Class != classError {
			r.label(defs, failed[r.base])
		}
	}
}

// layoutTally says how often a document got another answer because its file is
// laid out differently.
type layoutTally struct {
	Layout   string `json:"layout"`
	Compared int    `json:"compared"`
	// Differ counts the files with other failing or undecided rules, and
	// Failures lists those whose failing rules differ.
	Differ   int      `json:"differ"`
	Failures []string `json:"failures_differ"`
}

// compareLayouts takes the results of the other layouts out of the results that
// are scored and compares them with the plain layout.
func compareLayouts(results []result) (scored []result, layouts []layoutTally) {
	plain := map[string]result{}
	for _, r := range results {
		if r.layout == "" || r.layout == layoutPlain {
			scored = append(scored, r)
			plain[filepath.Base(r.Name)] = r
		}
	}
	tallies := map[string]*layoutTally{}
	for _, r := range results {
		p := plain[filepath.Base(r.Name)]
		if r.layout == "" || r.layout == layoutPlain || r.Class == classError || p.Class == classError {
			continue
		}
		t := tallies[r.layout]
		if t == nil {
			t = &layoutTally{Layout: r.layout, Failures: []string{}}
			tallies[r.layout] = t
		}
		t.Compared++
		sameFailures := slices.Equal(r.Failed, p.Failed)
		if !sameFailures {
			t.Failures = append(t.Failures, r.Name)
		}
		if !sameFailures || !slices.Equal(sortedKeys(r.Undecided), sortedKeys(p.Undecided)) {
			t.Differ++
		}
	}
	for _, name := range sortedKeys(tallies) {
		layouts = append(layouts, *tallies[name])
	}
	return scored, layouts
}
