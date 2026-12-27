package main

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

var testDefs = []rule.Definition{
	{ID: "title", Category: rule.Conformance, Clause: "7.1"},
	{ID: "language", Category: rule.Conformance, Clause: "7.2", Conditions: []string{"11-001"}},
	{ID: "table-cell", Category: rule.Conformance, Clause: "7.5", Conditions: []string{"09-004"}},
	{ID: "list-item", Category: rule.Conformance, Clause: "7.6", Conditions: []string{"09-005"}},
	{ID: "advice", Category: rule.Quality},
}

// outcomes is a report in which the named rules have the given outcomes and
// every other rule of testDefs passes.
func outcomes(named map[string]rule.Outcome) report {
	r := report{}
	for _, def := range testDefs {
		outcome := cmp.Or(named[def.ID], rule.OutcomePass)
		r[def.ID] = ruleResult{Outcome: outcome}
	}
	return r
}

func TestClassify(t *testing.T) {
	fail := file{Clause: "7.1", Test: 1, ExpectFail: true}
	pass := file{Clause: "7.1", Test: 1}
	tests := []struct {
		name     string
		file     file
		outcomes map[string]rule.Outcome
		want     class
		rules    []string
	}{
		{"caught", fail, map[string]rule.Outcome{"title": rule.OutcomeFail, "language": rule.OutcomeFail}, classCaught, []string{"title"}},
		{"caught by another rule", fail, map[string]rule.Outcome{"language": rule.OutcomeFail, "title": rule.OutcomeUndecided}, classOther, []string{"language"}},
		{"undecided", fail, map[string]rule.Outcome{"title": rule.OutcomeUndecided}, classUndecided, []string{"title"}},
		{"rule error is undecided", fail, map[string]rule.Outcome{"title": rule.OutcomeError}, classUndecided, []string{"title"}},
		{"undecided elsewhere is a miss", fail, map[string]rule.Outcome{"language": rule.OutcomeUndecided}, classMissed, nil},
		{"missed", fail, nil, classMissed, nil},
		{"quality does not catch", fail, map[string]rule.Outcome{"advice": rule.OutcomeFail}, classMissed, nil},
		{"clean", pass, map[string]rule.Outcome{"advice": rule.OutcomeFail}, classClean, nil},
		{"incomplete", pass, map[string]rule.Outcome{"language": rule.OutcomeUndecided}, classIncomplete, []string{"language"}},
		{"false alarm", pass, map[string]rule.Outcome{"title": rule.OutcomeFail, "language": rule.OutcomeUndecided}, classFalseAlarm, []string{"title"}},
		{"table file under 7.2", file{Clause: "7.2", Test: 9, ExpectFail: true}, map[string]rule.Outcome{"table-cell": rule.OutcomeFail}, classCaught, []string{"table-cell"}},
		{"language rule does not answer a table file", file{Clause: "7.2", Test: 9, ExpectFail: true}, map[string]rule.Outcome{"language": rule.OutcomeFail}, classOther, []string{"language"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classify(testDefs, tc.file, outcomes(tc.outcomes))
			if got.Class != tc.want || !slices.Equal(got.Rules, tc.rules) {
				t.Fatalf("got %s %v, want %s %v", got.Class, got.Rules, tc.want, tc.rules)
			}
		})
	}
}

func TestParseName(t *testing.T) {
	tests := []struct {
		name, clause string
		test         int
		fail, ok     bool
	}{
		{"a/7.21.4.1-t02-fail-b.pdf", "7.21.4.1", 2, true, true},
		{"7-18.3-t01-pass-a.pdf", "7.18.3", 1, false, true},
		{"other.pdf", "", 0, false, false},
	}
	for _, tc := range tests {
		clause, test, fail, err := parseName(tc.name)
		if clause != tc.clause || test != tc.test || fail != tc.fail || (err == nil) != tc.ok {
			t.Errorf("%s: %q %d %v %v", tc.name, clause, test, fail, err)
		}
	}
}

// Every row of the exception table must still select rules in the catalogue.
func TestConditionTableMatchesCatalogue(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range conditionsByTest {
		test := 1
		if len(row.tests) > 0 {
			test = row.tests[0]
		}
		if len(covering(catalogue.Definitions(), row.clause, test)) == 0 {
			t.Errorf("clause %s %v selects no rule", row.clause, row.conditions)
		}
	}
}

func TestExpectationsFileIsValid(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loadExpectations("expectations.json", catalogue.Definitions()); err != nil {
		t.Fatal(err)
	}
}

func TestLoadExpectationsRejects(t *testing.T) {
	const entry = `{"corpus":"c","file":"7.1-t01-fail-a.pdf",%s}`
	for name, fields := range map[string]string{
		"unknown status":         `"kind":"miss","status":"later","reason":"clause 7.1"`,
		"no clause in reason":    `"kind":"miss","status":"open","reason":"not done"`,
		"false alarm, no rule":   `"kind":"false_alarm","status":"open","reason":"clause 7.1"`,
		"quality rule":           `"kind":"false_alarm","rule":"advice","status":"open","reason":"clause 7.1"`,
		"miss by unrelated rule": `"kind":"miss","rule":"language","status":"open","reason":"clause 7.1"`,
		"unknown field":          `"kind":"miss","status":"open","reason":"clause 7.1","note":""`,
	} {
		path := filepath.Join(t.TempDir(), "e.json")
		data := `{"version":1,"entries":[` + fmt.Sprintf(entry, fields) + `]}`
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadExpectations(path, testDefs); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestCompare(t *testing.T) {
	of := func(name string, c class, rules ...string) result {
		return result{file: file{Corpus: "c", Name: name}, Class: c, Rules: rules}
	}
	listed := []disagreement{
		{Corpus: "c", File: "known-miss", Kind: kindMiss, Rule: "title", Status: statusOpen},
		{Corpus: "c", File: "kept", Kind: kindFalseAlarm, Rule: "title", Status: statusAccepted},
		{Corpus: "c", File: "fixed", Kind: kindMiss, Status: statusOpen},
		{Corpus: "c", File: "decided", Kind: kindIncomplete, Rule: "title", Status: statusAccepted},
		{Corpus: "c", File: "undecided", Kind: kindIncomplete, Rule: "title", Status: statusAccepted},
		{Corpus: "c", File: "unreadable", Kind: kindMiss, Status: statusOpen},
		{Corpus: "not-run", File: "x", Kind: kindMiss, Status: statusOpen},
	}
	results := []result{
		of("known-miss", classMissed),
		of("kept", classFalseAlarm, "title", "language"),
		of("fixed", classCaught, "title"),
		of("unreadable", classError),
		of("new-miss", classMissed),
		of("decided", classClean),
		of("undecided", classIncomplete, "language", "title"), // the first is not listed, which is fine
	}
	unlisted, stale, open, accepted := compare(listed, results, map[string]string{"c": "."})
	wantUnlisted := []disagreement{
		{Corpus: "c", File: "kept", Kind: kindFalseAlarm, Rule: "language"},
		{Corpus: "c", File: "new-miss", Kind: kindMiss},
	}
	if !slices.Equal(unlisted, wantUnlisted) || !slices.Equal(stale, listed[2:4]) || open != 1 || accepted != 2 {
		t.Fatalf("unlisted %v, stale %v, open %d, accepted %d", unlisted, stale, open, accepted)
	}
}

func TestCompareVeraPDF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.json")
	const data = `{"report":{"jobs":[
		{"itemDetails":{"name":"/x/d/7.1-t01-fail-a.pdf"},"validationResult":[{"details":{"ruleSummaries":[{"clause":"7.1","testNumber":1},{"clause":"7.99","testNumber":1}]}}]},
		{"itemDetails":{"name":"/x/d/7.1-t01-pass-a.pdf"},"validationResult":{"details":{"ruleSummaries":[]}}},
		{"itemDetails":{"name":"/x/d/7.1-t02-pass-a.pdf"}}]}}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	reference, err := loadVeraPDF(path)
	if err != nil {
		t.Fatal(err)
	}
	of := func(name string, failed ...string) result {
		return result{file: file{Name: name}, Failed: failed, Undecided: map[string]string{"title": "unreadable"}}
	}
	got := compareVeraPDF(testDefs, []result{
		of("d/7.1-t01-fail-a.pdf"),
		of("d/7.1-t01-pass-a.pdf", "language"),
		of("d/7.1-t02-pass-a.pdf", "title"),
	}, reference)
	want := []difference{
		{File: "d/7.1-t01-fail-a.pdf", Only: "verapdf", Clause: "7.1", Test: 1, State: "undecided"},
		{File: "d/7.1-t01-fail-a.pdf", Only: "verapdf", Clause: "7.99", Test: 1, State: "no_rule"},
		{File: "d/7.1-t01-pass-a.pdf", Only: "uacheck", Clause: "7.2", Rule: "language"},
	}
	if got.Compared != 2 || !slices.Equal(got.Differences, want) {
		t.Fatalf("compared %d: %+v", got.Compared, got.Differences)
	}
}
