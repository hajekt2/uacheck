package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

func TestDefectCasesAreValid(t *testing.T) {
	cases, err := defectCases()
	if err != nil {
		t.Fatal(err)
	}
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	conditions := map[string]bool{} // claimed by a rule, or known to have none
	for _, def := range catalogue.Definitions() {
		for _, id := range def.Conditions {
			conditions[id] = true
		}
	}
	for _, condition := range catalogue.NotChecked() {
		conditions[condition.ID] = true
	}
	bases := map[string]bool{}
	for _, c := range cases {
		if c.Expect == "good" {
			bases[c.ID] = true
		}
	}
	for _, c := range cases {
		if !slices.Contains([]string{"good", "allowed", "fail", "disputed"}, c.Expect) {
			t.Errorf("%s: expectation %q", c.ID, c.Expect)
		}
		if !bases["base-"+c.Base] || (c.Clause == "") != (c.Expect == "good") || len(c.SHA256) != 4 || c.SHA256[layoutPlain] == "" {
			t.Errorf("%s: base %q, clause %q, %d hashes", c.ID, c.Base, c.Clause, len(c.SHA256))
		}
		if slices.ContainsFunc(c.Conditions, func(s string) bool { return !conditions[s] }) {
			t.Errorf("%s: conditions %q", c.ID, c.Conditions)
		}
	}
}

func TestCoveringFileInDefectSet(t *testing.T) {
	defs := append(slices.Clone(testDefs), rule.Definition{ID: "marked", Category: rule.Conformance, Clause: "7.1"})
	for _, tc := range []struct {
		name       string
		clause     string
		conditions []string
		want       []string
	}{
		{"shared condition", "7.2", []string{"09-004"}, []string{"table-cell"}},
		{"condition without a rule", "7.5", []string{"15-003"}, nil},
		{"clause without a condition", "7.1", nil, []string{"title", "marked"}},
		{"rule for a condition does not answer the clause", "7.2", nil, nil},
	} {
		f := file{Corpus: corpusDefects, Clause: tc.clause, Conditions: tc.conditions, ExpectFail: true}
		if got := coveringFile(defs, f); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDiscountBases(t *testing.T) {
	fails := func(name, base string, failed ...string) result {
		f := file{Corpus: corpusDefects, Name: name, Clause: "7.1", base: base, ExpectFail: base != ""}
		return result{file: f, Failed: failed}
	}
	results := []result{
		fails("base", "", "title"),
		fails("defect-the-base-alarm-hides", "base", "title"),
		fails("defect-another-rule-sees", "base", "language", "title"),
	}
	discountBases(testDefs, results)
	if results[1].Class != classMissed || results[2].Class != classOther || !slices.Equal(results[2].Rules, []string{"language"}) {
		t.Fatalf("got %s and %s %v", results[1].Class, results[2].Class, results[2].Rules)
	}
}

// A rule that fails on the base too does not catch the defect, but what else it
// could not decide keeps the defect from being a miss.
func TestDiscountKeepsOpenRules(t *testing.T) {
	seeded := file{Corpus: corpusDefects, Name: "defect", Clause: "7.1", base: "base", ExpectFail: true}
	both := report{"title": {Outcome: rule.OutcomeFail, Open: true, Reason: "part-unread"}}
	results := []result{
		classify(testDefs, file{Corpus: corpusDefects, Name: "base"}, both),
		classify(testDefs, seeded, both),
	}
	if results[0].Class != classFalseAlarm || results[1].Class != classCaught {
		t.Errorf("a failure must win: %s and %s", results[0].Class, results[1].Class)
	}
	discountBases(testDefs, results)
	if r := results[1]; r.Class != classUndecided || !slices.Equal(r.Rules, []string{"title"}) || r.Undecided["title"] != "part-unread" {
		t.Errorf("got %+v", r)
	}
}

// The rows of another checker for one rule and file add up, in any order.
func TestLoadResultsKeepsBothStates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.csv")
	const data = "file,rule,clause,conditions,outcome\na.pdf,x,7.1,,fail\na.pdf,x,7.1,,undecided\na.pdf,x,7.1,,fail\n" +
		"b.pdf,x,7.1,,undecided\nb.pdf,x,7.1,,fail\nc.pdf,x,7.1,,fail\nd.pdf,x,7.1,,undecided\nd.pdf,x,7.1,,undecided\n"
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := loadResults(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]ruleResult{
		"a.pdf": {rule.OutcomeFail, true, "undecided"}, "b.pdf": {rule.OutcomeFail, true, "undecided"},
		"c.pdf": {rule.OutcomeFail, false, ""}, "d.pdf": {rule.OutcomeUndecided, false, "undecided"},
	} {
		if r := got.files[name].report["x"]; r != want {
			t.Errorf("%s: got %+v, want %+v", name, r, want)
		}
	}
}

func TestLoadResultsRejects(t *testing.T) {
	const header = "file,rule,clause,conditions,outcome\n"
	for name, data := range map[string]string{
		"empty file":           "",
		"other header":         "file,rule,outcome\n",
		"missing column":       header + "a.pdf,x,7.1,fail\n",
		"unknown outcome":      header + "a.pdf,x,7.1,,failed\n",
		"failure without rule": header + "a.pdf,,7.1,,fail\n",
		"failure, no clause":   header + "a.pdf,x,,,fail\n",
		"two clauses":          header + "a.pdf,x,7.1,,fail\nb.pdf,x,7.2,,fail\n",
	} {
		path := filepath.Join(t.TempDir(), "r.csv")
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadResults(path); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// TestRunDefectSet scores the answers of another checker on a small set.
func TestRunDefectSet(t *testing.T) {
	dir := t.TempDir()
	const sha = "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb" // of "a"
	entry := func(id, expect, clause, conditions string) string {
		return fmt.Sprintf(`{"id":%q,"expect":%q,"base":"b","clause":%q,"conditions":[%s],"sha256":{"plain":%q,"renum":%[5]q}}`,
			id, expect, clause, conditions, sha)
	}
	pinned := defectCasesJSON
	t.Cleanup(func() { defectCasesJSON = pinned })
	defectCasesJSON = []byte("[" + strings.Join([]string{
		entry("base-b", "good", "", ""), entry("ok", "allowed", "7.3", ""), entry("seen", "fail", "7.3", `"13-004"`),
		entry("silent", "fail", "7.3", `"13-004"`), entry("argued", "disputed", "7.1", ""),
	}, ",") + "]")
	write := func(name, data string) string {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, id := range []string{"base-b", "ok", "seen", "silent", "argued"} {
		write("plain/"+id+".pdf", "a")
		write("renum/"+id+".pdf", "a")
	}
	const answers = `file,rule,clause,conditions,outcome
/set/plain/base-b.pdf,,,,pass
/set/plain/ok.pdf,lang,7.2,,undecided
/set/plain/seen.pdf,alt,,13-004 13-005,fail
/set/plain/silent.pdf,,,,pass
/set/plain/argued.pdf,alt,,13-004 13-005,fail
/set/renum/seen.pdf,,,,pass
`
	o := options{defects: dir, results: write("r.csv", answers), jsonPath: "-", jobs: 2}
	o.expectations = write("none.json", `{"version":1,"entries":[]}`)
	var out bytes.Buffer
	if code, err := run(context.Background(), o, &out); code != exitOK {
		t.Fatalf("exit %d, %v", code, err)
	}
	var sum summary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if want := (tally{Clause: "total", Caught: 1, Missed: 1, Clean: 1, Incomplete: 1}); sum.Total != want {
		t.Errorf("total %+v, want %+v", sum.Total, want)
	}
	if len(sum.Layouts) != 1 || sum.Layouts[0].Compared != 1 || !slices.Equal(sum.Layouts[0].Failures, []string{"renum/seen.pdf"}) {
		t.Errorf("layouts %+v", sum.Layouts)
	}

	o.results = write("r.csv", strings.Replace(answers, "/set/plain/ok.pdf,lang,7.2,,undecided\n", "", 1))
	if code, _ := run(context.Background(), o, &out); code != exitBroken {
		t.Errorf("file without an answer: exit %d", code)
	}
	write("renum/ok.pdf", "changed")
	if code, _ := run(context.Background(), o, &out); code != exitBroken {
		t.Errorf("changed file: exit %d", code)
	}
}

func TestOptions(t *testing.T) {
	for name, tc := range map[string]struct {
		o    options
		want bool
	}{
		"corpus and suite":      {options{corpus: "c", reference: "r", jobs: 1}, true},
		"defect set":            {options{defects: "d", verapdf: "v", jobs: 1}, true},
		"nothing to measure":    {options{jobs: 1}, false},
		"both sets":             {options{corpus: "c", defects: "d", jobs: 1}, false},
		"suite with defect set": {options{defects: "d", reference: "r", jobs: 1}, false},
		"two other checkers":    {options{defects: "d", results: "r", verapdf: "v", jobs: 1}, false},
	} {
		if got := tc.o.valid(); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// The second clause of a rule is for reports. Scoring goes by the first one and the
// conditions, also in a result file.
func TestScoringGoesByTheFirstClause(t *testing.T) {
	const id = "text-maps-to-unicode"
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	def, _ := catalogue.Lookup(id)
	if def.Clause != "7.21.7" || def.AlsoClause != "7.2" || !slices.Equal(def.Conditions, []string{"10-001", "17-003", "31-027"}) {
		t.Fatalf("%+v", def)
	}
	defs := catalogue.Definitions()
	if !slices.Contains(covering(defs, "7.21.7", 1), id) || slices.Contains(covering(defs, "7.2", 34), id) {
		t.Error("the corpus files of another clause are scored with the rule")
	}
	path := filepath.Join(t.TempDir(), "results.csv")
	row := []string{"a.pdf", id, def.Clause, strings.Join(def.Conditions, " "), "fail"}
	if err := os.WriteFile(path, []byte(strings.Join(resultHeader, ",")+"\n"+strings.Join(row, ",")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := loadResults(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.defs) != 1 || got.defs[0].Clause != def.Clause || !slices.Equal(got.defs[0].Conditions, def.Conditions) {
		t.Fatalf("%+v", got.defs)
	}
}
