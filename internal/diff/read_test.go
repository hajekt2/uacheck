package diff

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

func line(t *testing.T, f *report.File) string {
	t.Helper()
	var b bytes.Buffer
	if err := report.WriteJSON(&b, f); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestRead(t *testing.T) {
	first, second := complete(failed(conformanceRule, "a fail")), headings("H1 Report")
	second.Input.Path = "sub/b.pdf"
	one := line(t, first)
	// A tool may have laid the JSON out again, or saved it with a byte order mark.
	pretty := "\xef\xbb\xbf" + strings.ReplaceAll(one, `,"`, ",\n  \"") + "\n\n" + line(t, second)
	r, err := Read([]byte(pretty))
	if err != nil || r.Len() != 2 || !slices.Equal(r.Paths, []string{"a.pdf", "sub/b.pdf"}) {
		t.Fatalf("%v %+v", err, r)
	}
	for i, want := range []*report.File{first, second} {
		if f, err := r.File(i); err != nil || line(t, f) != line(t, want) {
			t.Errorf("%v: %s", err, line(t, f))
		}
	}
	if r, err := Read([]byte(" \n")); err != nil || r.Len() != 0 {
		t.Errorf("%v %+v", err, r)
	}
}

func TestReadRejects(t *testing.T) {
	good := line(t, complete(failed(conformanceRule, "a fail")))
	change := func(old, new string) string {
		if !strings.Contains(good, old) {
			t.Fatalf("no %s in %s", old, good)
		}
		return strings.Replace(good, old, new, 1)
	}
	for name, tt := range map[string]struct {
		data, problem string
		other         bool
	}{
		"cut":                {good + good[:len(good)/2], "report 2 is not JSON", false},
		"text":               {"PDF", "report 1 is not JSON", false},
		"other object":       {`{"a":1}`, "not a report", true},
		"list":               {"[" + good + "]", "not a report", true},
		"answer of show":     {change(report.SchemaVersion, report.FindingSchemaVersion), "not a report", true},
		"wrong type":         {change(`"findings":[`, `"ask":1,"findings":[`), "report 1", false},
		"unknown verdict":    {change(`"verdict":"fail"`, `"verdict":"fine"`), "unknown verdict", false},
		"unknown outcome":    {change(`"outcome":"fail","code"`, `"outcome":"bad","code"`), "unknown outcome", false},
		"no ID":              {change(`"id":"a"`, `"id":""`), "no rule or ID", false},
		"unknown rule state": {change(`"outcome":"fail","counts"`, `"outcome":"review","counts"`), "unknown outcome", false},
		"negative count":     {change(`"failed":1`, `"failed":-1`), "negative count", false},
		"negative cut":       {change(`"structure":`, `"findings_truncated":{"a":{"fail":-1}},"structure":`), "invalid number", false},
		"headings missing":   {change(`"headings":0`, `"headings":1`), "does not fit", false},
		"negative headings":  {change(`"headings":0`, `"headings":-1`), "negative count", false},
		"negative level":     {change(`"tables":0`, `"heading_levels":{"H1":-1},"tables":0`), "negative count", false},
		"negative tables":    {change(`"tables":0`, `"tables":-1`), "negative count", false},
		"negative figures":   {change(`"figures":0`, `"figures":-1`), "negative count", false},
		"negative lists":     {change(`"lists":0`, `"lists":-1`), "negative count", false},
		"negative links":     {change(`"links":0`, `"links":-1`), "negative count", false},
		"negative bookmarks": {change(`"bookmarks":0`, `"bookmarks":-1`), "negative count", false},
		"wrong level":        {strings.Replace(change(`"headings":0`, `"headings":1`), `"outline":[]`, `"outline":[{"level":"P"}]`, 1), "invalid level", false},
		"unknown category":   {change(`"guidance":null`, `"guidance":{"a":{"category":""}}`), "unknown category", false},
		"unknown tree":       {change(`"tree":"present"`, `"tree":""`), "unknown state", false},
	} {
		_, err := Read([]byte(tt.data))
		if err == nil || !strings.Contains(err.Error(), tt.problem) || errors.Is(err, ErrOtherFormat) != tt.other || errors.Is(err, ErrNotJSON) != strings.Contains(tt.problem, "not JSON") {
			t.Errorf("%s: %v", name, err)
		}
	}
	twice := complete(failed(conformanceRule, "a fail"))
	twice.Findings = append(twice.Findings, twice.Findings[0])
	if _, err := Read([]byte(line(t, twice))); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Error(err)
	}
	twice = complete(passed(conformanceRule), passed(conformanceRule))
	if _, err := Read([]byte(line(t, twice))); err == nil || !strings.Contains(err.Error(), "two results") {
		t.Error(err)
	}
	// Another version may have rules, codes and places that this one does not know.
	other := complete(result{"future-rule", rule.OutcomeFail, rule.Counts{Failed: 1}, []string{"a fail"}})
	other.Findings[0].Location.On = "region"
	if _, err := Read([]byte(line(t, other))); err != nil {
		t.Error(err)
	}
}

func TestMatch(t *testing.T) {
	for name, tt := range map[string]struct {
		before, now string
		want        string
		from, to    string
	}{
		"same directory":             {"out/a.pdf out/sub/b.pdf", "out/sub/b.pdf out/a.pdf", "a.pdf 0 1, sub/b.pdf 1 0", "out/", "out/"},
		"two directories":            {"old/a.pdf old/b.pdf old/c.pdf", "/tmp/new/b.pdf /tmp/new/a.pdf /tmp/new/d.pdf", "a.pdf 0 1, b.pdf 1 0, c.pdf 2 -1, d.pdf -1 2", "old/", "/tmp/new/"},
		"all below one of them":      {"old/sub/a.pdf old/sub/b.pdf", "new/sub/a.pdf new/c.pdf", "c.pdf -1 1, sub/a.pdf 0 0, sub/b.pdf 1 -1", "old/", "new/"},
		"and the other way round":    {"old/sub/a.pdf old/c.pdf", "new/sub/a.pdf new/sub/b.pdf", "c.pdf 1 -1, sub/a.pdf 0 0, sub/b.pdf -1 1", "old/", "new/"},
		"written in another way":     {"./out//a.pdf ./out/x/../b.pdf", "out/a.pdf out/b.pdf", "a.pdf 0 0, b.pdf 1 1", "out/", "out/"},
		"single files":               {"old/a.pdf", "a.pdf", "a.pdf 0 0", "old/", ""},
		"absolute":                   {"/a.pdf /x/b.pdf", "/a.pdf /x/b.pdf", "a.pdf 0 0, x/b.pdf 1 1", "/", "/"},
		"nothing in common":          {"old/a.pdf", "new/b.pdf", "a.pdf 0 -1, b.pdf -1 0", "old/", "new/"},
		"one of two is left":         {"out/letter.pdf out/en/letter.pdf", "out/en/letter.pdf", "en/letter.pdf 1 0, letter.pdf 0 -1", "out/", "out/"},
		"one is new above":           {"out/en/letter.pdf", "out/letter.pdf out/en/letter.pdf", "en/letter.pdf 0 1, letter.pdf -1 0", "out/", "out/"},
		"one is gone above":          {"out/1.pdf out/a/1.pdf out/a/2.pdf", "out/a/1.pdf out/a/2.pdf", "1.pdf 0 -1, a/1.pdf 1 0, a/2.pdf 2 1", "out/", "out/"},
		"more pairs elsewhere":       {"out/en/1.pdf out/en/2.pdf", "out/1.pdf out/2.pdf out/en/1.pdf", "1.pdf -1 0, 2.pdf -1 1, en/1.pdf 0 2, en/2.pdf 1 -1", "out/", "out/"},
		"same name, other directory": {"old/x/a.pdf old/y/a.pdf", "new/x/a.pdf new/z/a.pdf", "x/a.pdf 0 0, y/a.pdf 1 -1, z/a.pdf -1 1", "old/", "new/"},
	} {
		pairs, from, to, err := Match(strings.Fields(tt.before), strings.Fields(tt.now))
		var got []string
		for _, p := range pairs {
			got = append(got, fmt.Sprintf("%s %d %d", p.Path, p.Baseline, p.Candidate))
		}
		if text := strings.Join(got, ", "); err != nil || text != tt.want || from != tt.from || to != tt.to {
			t.Errorf("%s: %v %s, from %q, to %q", name, err, text, from, to)
		}
	}
	// Two ways to pair them, and nothing shows which is right.
	for name, sets := range map[string][2]string{
		"as many pairs": {"old/en/letter.pdf", "new/letter.pdf new/en/letter.pdf"},
		"other way":     {"old/letter.pdf old/en/letter.pdf", "new/en/letter.pdf"},
		"more pairs":    {"old/en/1.pdf old/en/2.pdf", "new/1.pdf new/2.pdf new/en/1.pdf"},
	} {
		if pairs, _, _, err := Match(strings.Fields(sets[0]), strings.Fields(sets[1])); err == nil || pairs != nil || !strings.Contains(err.Error(), "do not tell which files belong together") {
			t.Errorf("%s: %v %v", name, err, pairs)
		}
	}
	if _, _, _, err := Match([]string{"a.pdf"}, []string{"x/a.pdf", "x/./a.pdf"}); err == nil || err.Error() != "there are two reports about x/a.pdf" {
		t.Error(err)
	}
}

// A report with parts that contradict each other proves nothing. A failure that only its rule
// still has would look resolved.
func TestReadRejectsContradictions(t *testing.T) {
	const good, open, bad = rule.VerdictNoFailuresFound, rule.VerdictIncomplete, rule.VerdictFail
	warned := func(id string) result {
		return result{id, rule.OutcomeWarn, rule.Counts{Warned: 1}, []string{"w warn"}}
	}
	undecided := func(id string) result {
		return result{id, rule.OutcomeUndecided, rule.Counts{}, []string{"u undecided"}}
	}
	broken := result{conformanceRule, rule.OutcomeError, rule.Counts{}, []string{"e error"}}
	partly := result{conformanceRule, rule.OutcomeFail, rule.Counts{Failed: 1}, []string{"a fail", "u undecided"}}
	type edit = func(f *report.File)
	noFindings := func(f *report.File) { f.Findings = nil }
	noRules := func(f *report.File) { f.Rules, f.UsableAsBaseline = nil, false }
	cut := func(id string, outcome rule.Outcome) edit {
		return func(f *report.File) {
			f.UsableAsBaseline, f.FindingsTruncated = false, map[string]map[rule.Outcome]int{id: {outcome: 1}}
		}
	}
	verdict := func(v rule.Verdict) edit { return func(f *report.File) { f.Verdict = v } }
	first := func(change func(r *report.RuleResult)) edit { return func(f *report.File) { change(&f.Rules[0]) } }
	for _, tt := range []struct {
		name    string
		of      result
		edits   []edit
		problem string // Empty when the report is fine.
	}{
		{"failures not listed", failed(conformanceRule, "a fail", "b fail"), []edit{noFindings}, "rule " + conformanceRule + ": failed item without a fail finding"},
		{"failures not listed, good verdict", failed(conformanceRule, "a fail"), []edit{noFindings, verdict(good)}, "failed item without"},
		{"failures not listed, quality", failed(qualityRule, "a fail"), []edit{noFindings}, "failed item without"},
		{"failures not listed, unknown rule", failed("future-rule", "a fail"), []edit{noFindings}, "failed item without"},
		{"failures not listed, others left out", failed(conformanceRule, "a fail"), []edit{noFindings, cut(conformanceRule, rule.OutcomeReview)}, "failed item without"},
		{"failures left out", failed(conformanceRule, "a fail"), []edit{noFindings, cut(conformanceRule, rule.OutcomeFail)}, ""},
		{"one of two failures left out", failed(conformanceRule, "a fail"), []edit{cut(conformanceRule, rule.OutcomeFail)}, ""},
		{"one finding for many items", result{conformanceRule, rule.OutcomeFail, rule.Counts{Failed: 7}, []string{"a? fail"}}, nil, ""},
		{"fail without a number", failed(conformanceRule, "a fail"), []edit{first(func(r *report.RuleResult) { r.Counts.Failed = 0 })}, "fail finding without a failed item"},
		{"nothing failed", failed(conformanceRule), nil, "fail without a failed item"},
		{"fail finding of a rule that passed", failed(conformanceRule, "a fail"), []edit{first(func(r *report.RuleResult) { r.Outcome, r.Counts = rule.OutcomePass, rule.Counts{Passed: 1} })}, "fail finding without a failed item"},
		{"failure left out of a rule that passed", passed(conformanceRule), []edit{cut(conformanceRule, rule.OutcomeFail)}, "fail finding without a failed item"},
		{"passed with failed items", failed(conformanceRule, "a fail"), []edit{first(func(r *report.RuleResult) { r.Outcome, r.Counts.Passed = rule.OutcomePass, 1 })}, "pass needs passed items only"},
		{"undecided with failed items", partly, []edit{first(func(r *report.RuleResult) { r.Outcome = rule.OutcomeUndecided })}, "undecided cannot carry warned or failed items"},

		{"warning", warned(qualityRule), nil, ""},
		{"warning of a conformance rule", warned(conformanceRule), nil, ""},
		{"warnings not listed", warned(qualityRule), []edit{noFindings}, "warned item without a warn finding"},
		{"warnings left out", warned(qualityRule), []edit{noFindings, cut(qualityRule, rule.OutcomeWarn)}, ""},
		{"warn without a number", warned(qualityRule), []edit{first(func(r *report.RuleResult) { r.Counts.Warned = 0 })}, "warn finding without a warned item"},
		{"warn with a failed item", result{conformanceRule, rule.OutcomeWarn, rule.Counts{Warned: 1, Failed: 1}, []string{"a fail", "w warn"}}, []edit{verdict(bad)}, "warn needs warned items and no failed item"},

		{"nothing passed", result{id: conformanceRule, outcome: rule.OutcomePass}, nil, "pass needs passed items only"},
		{"passed with a question", result{conformanceRule, rule.OutcomePass, rule.Counts{Passed: 1}, []string{"q review"}}, nil, ""},
		{"passed and undecided", result{conformanceRule, rule.OutcomePass, rule.Counts{Passed: 1}, []string{"u undecided"}}, nil, "pass needs passed items only"},
		{"passed with something open", passed(conformanceRule), []edit{first(func(r *report.RuleResult) { r.Open = 1 })}, "open is 1, but 0 findings are undecided or an error"},
		{"not applicable", result{id: conformanceRule, outcome: rule.OutcomeNotApplicable}, nil, ""},
		{"not applicable with items", result{id: conformanceRule, outcome: rule.OutcomeNotApplicable, counts: rule.Counts{Passed: 1}}, nil, "not_applicable cannot carry counts"},

		{"undecided", undecided(conformanceRule), nil, ""},
		{"error", broken, nil, ""},
		{"partly undecided", partly, nil, ""},
		{"undecided without a reason", undecided(conformanceRule), []edit{noFindings, first(func(r *report.RuleResult) { r.Open = 0 })}, "undecided needs a finding"},
		{"undecided, reason left out", undecided(conformanceRule), []edit{noFindings, cut(conformanceRule, rule.OutcomeUndecided)}, ""},
		{"error without a reason", broken, []edit{noFindings}, "error needs a finding"},
		{"undecided with an error", broken, []edit{first(func(r *report.RuleResult) { r.Outcome = rule.OutcomeUndecided })}, "undecided needs a finding"},
		{"more open than listed", undecided(conformanceRule), []edit{first(func(r *report.RuleResult) { r.Open = 2 })}, "open is 2, but 1 findings"},
		{"fewer open than listed", partly, []edit{first(func(r *report.RuleResult) { r.Open = 0 })}, "open is 0, but 1 findings"},
		{"open ones left out", partly, []edit{cut(conformanceRule, rule.OutcomeError), first(func(r *report.RuleResult) { r.Open = 2 })}, ""},

		{"finding of a rule that is not listed", failed(conformanceRule, "a fail"), []edit{first(func(r *report.RuleResult) { r.RuleID = "other" })}, "rule " + conformanceRule + " has findings but no result"},
		{"rule failed, verdict not", failed(conformanceRule, "a fail"), []edit{verdict(good)}, "verdict no_failures_found, but the conformance rule " + conformanceRule + " failed"},
		{"rule failed, verdict incomplete", failed(conformanceRule, "a fail"), []edit{verdict(open)}, "verdict incomplete, but"},
		{"quality rule failed", failed(qualityRule, "a fail"), nil, ""},
		{"quality rule undecided", undecided(qualityRule), nil, ""},
		{"rule of another version failed", failed("future-rule", "a fail"), []edit{verdict(good)}, ""},
		{"verdict fail, no rule failed", passed(conformanceRule), []edit{verdict(bad)}, "verdict fail, but no conformance rule failed"},
		{"verdict fail, only a quality rule failed", failed(qualityRule, "a fail"), []edit{verdict(bad)}, "no conformance rule failed"},
		{"rule undecided, verdict not", undecided(conformanceRule), []edit{verdict(good)}, "verdict no_failures_found, but the conformance rule " + conformanceRule + " is not fully decided"},
		{"rule stopped, verdict not", broken, []edit{verdict(good)}, "is not fully decided"},
		{"verdict incomplete, all decided", passed(conformanceRule), []edit{verdict(open)}, "verdict incomplete, but no conformance rule is undecided"},

		{"no rules", failed(conformanceRule, "a fail"), []edit{noRules}, ""},
		{"no rules, failures left out", failed(conformanceRule, "a fail"), []edit{noFindings, noRules, cut(conformanceRule, rule.OutcomeFail)}, ""},
		{"no rules, no failure", failed(conformanceRule, "a fail"), []edit{noFindings, noRules}, "verdict fail, but no conformance rule failed"},
		{"no rules, verdict too good", failed(conformanceRule, "a fail"), []edit{noRules, verdict(good)}, "failed"},
		{"no rules, failure left out, verdict too good", passed(conformanceRule), []edit{noRules, cut(conformanceRule, rule.OutcomeFail)}, "failed"},
		{"no rules, undecided, verdict too good", undecided(conformanceRule), []edit{noRules, verdict(good)}, "not fully decided"},
		{"no rules, nothing undecided", passed(conformanceRule), []edit{noRules, verdict(open)}, "no conformance rule is undecided"},

		{"complete without rules", passed(conformanceRule), []edit{func(f *report.File) { f.Rules = nil }}, "usable_as_baseline is true"},
		{"complete with findings left out", failed(conformanceRule, "a fail"), []edit{cut(conformanceRule, rule.OutcomeFail), func(f *report.File) { f.UsableAsBaseline = true }}, "usable_as_baseline is true"},
		{"complete without a result", passed(conformanceRule), []edit{verdict(report.VerdictError)}, "usable_as_baseline is true"},
		{"no result", result{"file-readable", rule.OutcomeError, rule.Counts{}, []string{"e error"}}, []edit{noRules, verdict(report.VerdictError)}, ""},
	} {
		f := complete(tt.of)
		for _, edit := range tt.edits {
			edit(f)
		}
		_, err := Read([]byte(line(t, f)))
		if (err == nil) != (tt.problem == "") || err != nil && (!strings.Contains(err.Error(), tt.problem) || errors.Is(err, ErrNotJSON) || errors.Is(err, ErrOtherFormat)) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.problem)
		}
	}
	// What the report itself says about a rule counts more than this catalogue.
	f := complete(failed(conformanceRule, "a fail"))
	f.Verdict, f.Guidance = good, map[string]report.Guidance{conformanceRule: {Category: rule.Quality}}
	if _, err := Read([]byte(line(t, f))); err != nil {
		t.Error(err)
	}
}
