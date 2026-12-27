package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	reports "ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

func TestReadReport(t *testing.T) {
	const sha = "0000000000000000000000000000000000000000000000000000000000000000"
	defs := []rule.Definition{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}
	output := func(schema, verdict, sha, rules, findings string) []byte {
		return []byte(fmt.Sprintf(`{"schema_version":%q,"verdict":%q,"input":{"path":"a.pdf","sha256":%q},"rules":[%s],"findings":[%s]}`, schema, verdict, sha, rules, findings))
	}
	const (
		schema   = "uacheck-report-1"
		rules    = `{"rule_id":"a","outcome":"fail","open":1},{"rule_id":"b","outcome":"undecided"},{"rule_id":"c","outcome":"error"},{"rule_id":"d","outcome":"pass"}`
		findings = `{"rule_id":"a","outcome":"fail","code":"bad"},{"rule_id":"a","outcome":"undecided","code":"part-unread"},` +
			`{"rule_id":"b","outcome":"review","code":"look"},{"rule_id":"b","outcome":"undecided","code":"unread"},{"rule_id":"c","outcome":"error","code":"stopped"}`
	)
	got, err := readReport(defs, output(schema, "fail", sha, rules, findings), sha, rule.VerdictFail)
	want := report{
		"a": {Outcome: rule.OutcomeFail, Open: true, Reason: "part-unread"}, "b": {Outcome: rule.OutcomeUndecided, Reason: "unread"},
		"c": {Outcome: rule.OutcomeError, Reason: "stopped"}, "d": {Outcome: rule.OutcomePass},
	}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	for name, data := range map[string][]byte{
		"not JSON":     []byte("usage"),
		"other schema": output("other", "fail", sha, rules, findings),
		"other input":  output(schema, "fail", "ab", rules, findings),
		"no rules":     output(schema, "fail", sha, "", findings),
		"two reports":  append(output(schema, "fail", sha, rules, findings), output(schema, "fail", sha, rules, findings)...),
		// A second result must not replace a failure.
		"two results":       output(schema, "fail", sha, rules+`,{"rule_id":"a","outcome":"pass"}`, findings),
		"unknown outcome":   output(schema, "fail", sha, strings.Replace(rules, `"pass"`, `"fine"`, 1), findings),
		"no outcome":        output(schema, "fail", sha, strings.Replace(rules, `,"outcome":"pass"`, ``, 1), findings),
		"unknown rule":      output(schema, "fail", sha, rules+`,{"rule_id":"e","outcome":"fail"}`, findings),
		"other verdict":     output(schema, "incomplete", sha, rules, findings),
		"error, no finding": output(schema, "error", sha, rules, ""),
		"not checked":       output(schema, "error", sha, "", `{"rule_id":"file-readable","outcome":"error","code":"damaged","message":"Damaged."}`),
	} {
		if _, err := readReport(defs, data, sha, rule.VerdictFail); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// The class of a good file agrees with the verdict of its report, also when the
// rule that could not decide everything has a warning or a failure.
func TestClassAgreesWithVerdict(t *testing.T) {
	const sha = "0000000000000000000000000000000000000000000000000000000000000000"
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	unread := rule.Finding{Outcome: rule.OutcomeUndecided, Code: "part-unread", Message: "Page 9 was not read."}
	for _, tt := range []struct {
		outcome rule.Outcome
		counts  rule.Counts
		open    bool
		verdict rule.Verdict
		class   class
	}{
		{rule.OutcomeWarn, rule.Counts{Warned: 1}, false, rule.VerdictNoFailuresFound, classClean},
		{rule.OutcomeWarn, rule.Counts{Warned: 1}, true, rule.VerdictIncomplete, classIncomplete},
		{rule.OutcomeUndecided, rule.Counts{}, true, rule.VerdictIncomplete, classIncomplete},
		{rule.OutcomeFail, rule.Counts{Failed: 1}, true, rule.VerdictFail, classFalseAlarm},
	} {
		var results []rule.Result
		for _, def := range catalogue.Definitions() {
			r := rule.Result{RuleID: def.ID, Outcome: rule.OutcomeNotApplicable}
			if def.ID == "fonts-embedded" {
				r.Outcome, r.Counts = tt.outcome, tt.counts
				if tt.outcome != rule.OutcomeUndecided {
					r.Findings = append(r.Findings, rule.Finding{Outcome: tt.outcome, Code: "seen", Message: "Seen."})
				}
				if tt.open {
					r.Findings = append(r.Findings, unread)
				}
				for i := range r.Findings {
					r.Findings[i].RuleID, r.Findings[i].Target = def.ID, rule.DocumentTarget()
				}
			}
			if err := r.Complete(t.Context()); err != nil {
				t.Fatal(err)
			}
			results = append(results, r)
		}
		built, err := reports.Build(reports.FileFacts{SHA256: sha}, catalogue, results, reports.Options{Rules: true})
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(built)
		if err != nil {
			t.Fatal(err)
		}
		got, err := readReport(catalogue.Definitions(), data, sha, tt.verdict)
		if err != nil {
			t.Fatal(err)
		}
		if c := classify(catalogue.Definitions(), file{}, got).Class; built.Verdict != tt.verdict || c != tt.class {
			t.Errorf("%s, open %t: verdict %s, class %s, want %s and %s", tt.outcome, tt.open, built.Verdict, c, tt.verdict, tt.class)
		}
	}
}

// Only an exit code that comes with a result makes a report count, and only
// together with its own verdict.
func TestExitCodeOfRun(t *testing.T) {
	const sha = "0000000000000000000000000000000000000000000000000000000000000000"
	dir := t.TempDir()
	defs := []rule.Definition{{ID: "a", Category: rule.Conformance}}
	for _, tt := range []struct {
		name, report, stderr string
		exit                 int
		want                 string // Part of the error. None means that the report counts.
	}{
		{"clean", `"verdict":"no_failures_found","rules":[{"rule_id":"a","outcome":"pass"}]`, "", 0, ""},
		{"clean with a notice", `"verdict":"no_failures_found","rules":[{"rule_id":"a","outcome":"pass"}]`, "no cache", 0, ""},
		{"fail", `"verdict":"fail","rules":[{"rule_id":"a","outcome":"fail"}]`, "", 1, ""},
		{"incomplete", `"verdict":"incomplete","rules":[{"rule_id":"a","outcome":"undecided"}]`, "", 6, ""},
		{"clean, then an error", `"verdict":"no_failures_found","rules":[{"rule_id":"a","outcome":"pass"}]`, "forced internal error", 4, "exit status 4: forced internal error"},
		{"clean, exit of a failure", `"verdict":"no_failures_found","rules":[{"rule_id":"a","outcome":"pass"}]`, "", 1, "the exit code means"},
		{"failure, exit of clean", `"verdict":"fail","rules":[{"rule_id":"a","outcome":"fail"}]`, "", 0, "the exit code means"},
		{"not checked", `"verdict":"error","findings":[{"message":"The file is damaged."}]`, "bad object", 3, "exit status 3: The file is damaged.: bad object"},
		{"not checked, exit of clean", `"verdict":"error","rules":[{"rule_id":"a","outcome":"pass"}]`, "", 0, "the exit code means"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			saved, binary := filepath.Join(dir, "report.json"), filepath.Join(dir, "uacheck")
			data := `{"schema_version":"uacheck-report-1","input":{"sha256":"` + sha + `"},` + tt.report + `}`
			script := fmt.Sprintf("#!/bin/sh\ncat '%s'\nprintf '%s' >&2\nexit %d\n", saved, tt.stderr, tt.exit)
			if err := errors.Join(os.WriteFile(saved, []byte(data), 0o600), os.WriteFile(binary, []byte(script), 0o700)); err != nil {
				t.Fatal(err)
			}
			_, err := check(t.Context(), binary, time.Minute, defs, file{path: "a.pdf", sha256: sha})
			if (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v", err)
			}
		})
	}
}
