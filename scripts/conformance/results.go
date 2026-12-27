package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/rule"
)

// resultHeader is the first line of a result file, the format in which another
// checker's answers are scored. docs/conformance-testing.md describes it.
var resultHeader = []string{"file", "rule", "clause", "conditions", "outcome"}

// otherResults holds the answers of another checker by file name.
type otherResults struct {
	defs  []rule.Definition
	files map[string]otherReport
}

type otherReport struct {
	report report
	err    error
}

func loadResults(path string) (*otherResults, error) {
	in, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	r := csv.NewReader(in)
	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("result file: %w", err)
	}
	if !slices.Equal(header, resultHeader) {
		return nil, fmt.Errorf("result file: the first line is not %q", strings.Join(resultHeader, ","))
	}
	out := &otherResults{files: map[string]otherReport{}}
	seen := map[string]rule.Definition{}
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err == nil {
			err = out.add(row, seen)
		}
		if err != nil {
			line, _ := r.FieldPos(0)
			return nil, fmt.Errorf("result file: line %d: %w", line, err)
		}
	}
}

func (o *otherResults) add(row []string, seen map[string]rule.Definition) error {
	name, outcome := row[0], rule.Outcome(row[4])
	def := rule.Definition{ID: row[1], Category: rule.Conformance, Clause: row[2], Conditions: strings.Fields(row[3])}
	got, ok := o.files[name]
	if !ok {
		got.report = report{}
	}
	switch outcome {
	case rule.OutcomeError:
		got.err = errors.New("the checker could not check the file")
	case rule.OutcomePass:
	case rule.OutcomeFail, rule.OutcomeUndecided:
		if def.ID == "" || def.Clause == "" && len(def.Conditions) == 0 {
			return fmt.Errorf("%s needs a rule, and a clause or conditions", outcome)
		}
		if known, twice := seen[def.ID]; !twice {
			seen[def.ID] = def
			o.defs = append(o.defs, def)
		} else if known.Clause != def.Clause || !slices.Equal(known.Conditions, def.Conditions) {
			return fmt.Errorf("rule %q has another clause or other conditions than before", def.ID)
		}
		r := ruleResult{Outcome: outcome}
		if before, ok := got.report[def.ID]; ok && before.Outcome != outcome {
			r = ruleResult{Outcome: rule.OutcomeFail, Open: true}
		} else if ok {
			r = before
		}
		if r.undecided() {
			r.Reason = "undecided"
		}
		got.report[def.ID] = r
	default:
		return fmt.Errorf("outcome %q is not pass, fail, undecided or error", outcome)
	}
	o.files[name] = got
	return nil
}

// get returns the answer for one file. A file without a row was not checked.
func (o *otherResults) get(f file) (report, error) {
	got, ok := find(o.files, f.Name)
	if !ok {
		return nil, errors.New("not in the result file")
	}
	return got.report, got.err
}
