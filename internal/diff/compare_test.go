package diff

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

const (
	conformanceRule = "figure-alternative-text"
	qualityRule     = "text-contrast"
)

func catalogue(t *testing.T) *rule.Catalogue {
	t.Helper()
	c, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// result is one rule with its findings, written as "id outcome", with a star after the ID
// when it may move and a question mark when the place is not known.
type result struct {
	id       string
	outcome  rule.Outcome
	counts   rule.Counts
	findings []string
}

func complete(results ...result) *report.File {
	f := &report.File{SchemaVersion: report.SchemaVersion, Profile: "ua1", Verdict: rule.VerdictNoFailuresFound, UsableAsBaseline: true}
	f.Tool.Version, f.Input.Path, f.Input.Pages = "1", "a.pdf", 1
	f.Structure = &report.Structure{Tree: report.TreePresent, Outline: []report.Heading{}}
	for _, r := range results {
		open := 0
		for _, text := range r.findings {
			id, outcome, _ := strings.Cut(text, " ")
			finding := rule.Finding{RuleID: r.id, Outcome: rule.Outcome(outcome), Code: "cause", Message: "Message.", Location: rule.Location{On: rule.OnElement, Page: 1, Text: "quote"}}
			finding.ID = strings.TrimRight(id, "*?")
			if strings.HasSuffix(id, "*") {
				finding.IDMayMove = true
			}
			if strings.HasSuffix(id, "?") {
				finding.IDMayMove, finding.Location = true, rule.Location{On: rule.OnUnknown, Why: "path-too-long"}
			}
			if isOpen(finding.Outcome) {
				open++
			}
			f.Findings = append(f.Findings, finding)
		}
		f.Rules = append(f.Rules, report.RuleResult{RuleID: r.id, Outcome: r.outcome, Counts: r.counts, Open: open})
		category := rule.Conformance
		if r.id == qualityRule {
			category = rule.Quality
		}
		switch {
		case category == rule.Quality:
		case r.outcome == rule.OutcomeFail:
			f.Verdict = rule.VerdictFail
		case open > 0 && f.Verdict != rule.VerdictFail:
			f.Verdict = rule.VerdictIncomplete
		}
	}
	return f
}

func failed(id string, findings ...string) result {
	return result{id, rule.OutcomeFail, rule.Counts{Failed: len(findings)}, findings}
}

func passed(id string) result { return result{id, rule.OutcomePass, rule.Counts{Passed: 1}, nil} }

// lists writes a group as "new: a b; resolved: c", with the reason and the notes in
// parentheses.
func lists(g Group) string {
	var parts []string
	for _, l := range []struct {
		name string
		list []Item
	}{{"new", g.New}, {"resolved", g.Resolved}, {"uncertain", g.Uncertain}, {"unchanged", g.Unchanged}} {
		var items []string
		for _, i := range l.list {
			about := slices.DeleteFunc(append([]string{i.From, i.Reason, string(i.Was)}, i.Notes...), func(s string) bool { return s == "" })
			text := i.ID
			if len(about) > 0 {
				text += "(" + strings.Join(about, " ") + ")"
			}
			items = append(items, text)
		}
		if len(items) > 0 {
			parts = append(parts, l.name+": "+strings.Join(items, " "))
		}
	}
	for _, m := range g.MoreNew {
		parts = append(parts, fmt.Sprintf("%d more %s", m.Count, m.Outcome))
	}
	return strings.Join(parts, "; ")
}

func TestCompareFindings(t *testing.T) {
	truncated := func(f *report.File, outcome rule.Outcome, n int) *report.File {
		f.FindingsTruncated = map[string]map[rule.Outcome]int{conformanceRule: {outcome: n}}
		f.UsableAsBaseline = false
		return f
	}
	noRules := func(f *report.File) *report.File { f.Rules = nil; return f }
	partly := result{conformanceRule, rule.OutcomeFail, rule.Counts{Failed: 1}, []string{"a fail", "u undecided"}}
	undecided := result{conformanceRule, rule.OutcomeUndecided, rule.Counts{}, []string{"u undecided"}}
	broken := result{conformanceRule, rule.OutcomeError, rule.Counts{}, []string{"e error"}}
	counted := func(n int) result {
		return result{conformanceRule, rule.OutcomeFail, rule.Counts{Failed: n}, []string{"a? fail"}}
	}
	for _, tt := range []struct {
		name                      string
		before, now               *report.File
		conformance, undecided    string
		status                    Status
		regressions, uncertainies string
	}{
		{"same", complete(failed(conformanceRule, "a fail")), complete(failed(conformanceRule, "a fail")), "unchanged: a", "", Unchanged, "", ""},
		{"new and resolved", complete(failed(conformanceRule, "a fail", "b fail")), complete(failed(conformanceRule, "b fail", "c fail")),
			"new: c(same-cause-gone); resolved: a(same-cause-new); unchanged: b", "", Regressed, NewFailure, ""},
		{"resolved", complete(failed(conformanceRule, "a fail")), complete(passed(conformanceRule)), "resolved: a", "", Fixed, "", ""},
		{"nothing left to check", complete(failed(conformanceRule, "a fail")), complete(result{id: conformanceRule, outcome: rule.OutcomeNotApplicable}),
			"resolved: a(rule-not-applicable)", "", Fixed, "", ""},
		{"undecided now", complete(failed(conformanceRule, "a fail")), complete(undecided), "uncertain: a(baseline rule-undecided)", "new: u", Uncertain, "", FindingNotAssessed + " " + RuleUndecided},
		{"error now", complete(failed(conformanceRule, "a fail")), complete(broken), "uncertain: a(baseline rule-error)", "new: e", Uncertain, "", FindingNotAssessed + " " + RuleUndecided},
		{"partly undecided in both", complete(result{conformanceRule, rule.OutcomeFail, rule.Counts{Failed: 2}, []string{"a fail", "b fail", "u undecided"}}), complete(partly),
			"uncertain: b(baseline rule-partly-undecided); unchanged: a", "unchanged: u", Uncertain, "", FindingNotAssessed},
		{"the same finding undecided now", complete(failed(conformanceRule, "a fail")), complete(result{conformanceRule, rule.OutcomeUndecided, rule.Counts{}, []string{"a undecided"}}),
			"uncertain: a(baseline rule-undecided)", "new: a(fail)", Uncertain, "", FindingNotAssessed + " " + RuleUndecided},
		{"decided now", complete(undecided), complete(passed(conformanceRule)), "", "resolved: u", Changed, "", ""},
		{"failed after undecided", complete(undecided), complete(failed(conformanceRule, "a fail")), "new: a(baseline-undecided)", "resolved: u", Regressed, NewFailure, ""},
		{"rule gone", complete(failed(conformanceRule, "a fail")), complete(passed(qualityRule)), "uncertain: a(baseline rule-not-in-candidate)", "", Uncertain, "", FindingNotAssessed + " " + RuleNotRun},
		{"rule gone without a finding", complete(passed(conformanceRule), passed(qualityRule)), complete(passed(qualityRule)), "", "", Uncertain, "", RuleNotRun},
		{"rule is new", complete(passed(qualityRule)), complete(passed(qualityRule), failed(conformanceRule, "a fail")), "new: a(rule-not-in-baseline)", "", Regressed, NewFailure, ""},
		{"candidate without rules", complete(failed(conformanceRule, "a fail", "b fail")), noRules(complete(failed(conformanceRule, "b fail"))),
			"uncertain: a(baseline rules-not-listed); unchanged: b", "", Uncertain, "", FindingNotAssessed},
		{"undecided without rules", complete(failed(conformanceRule, "a fail")), noRules(complete(undecided)), "uncertain: a(baseline rule-partly-undecided)", "new: u", Uncertain, "", FindingNotAssessed + " " + RuleUndecided},
		{"worse", complete(result{conformanceRule, rule.OutcomeWarn, rule.Counts{Warned: 1}, []string{"a warn"}}), complete(failed(conformanceRule, "a fail")), "new: a(warn)", "", Regressed, NewFailure, ""},
		{"better", complete(failed(conformanceRule, "a fail")), complete(result{conformanceRule, rule.OutcomeWarn, rule.Counts{Warned: 1}, []string{"a warn"}}), "unchanged: a(fail)", "", Changed, "", ""},

		{"ID may move, same", complete(failed(conformanceRule, "a* fail")), complete(failed(conformanceRule, "a* fail")), "unchanged: a(id-may-move)", "", Unchanged, "", ""},
		{"ID may move, only in the baseline", complete(failed(conformanceRule, "a* fail")), complete(failed(conformanceRule, "a fail")), "unchanged: a(id-may-move)", "", Unchanged, "", ""},
		{"ID may have moved", complete(failed(conformanceRule, "a* fail")), complete(failed(conformanceRule, "b* fail")),
			"new: b(id-may-move same-cause-gone); uncertain: a(baseline id-may-move id-may-move)", "", Regressed, NewFailure, FindingNotAssessed},
		{"ID may move, none left", complete(failed(conformanceRule, "a* fail", "b* fail")), complete(failed(conformanceRule, "b* fail")), "resolved: a(id-may-move); unchanged: b(id-may-move)", "", Fixed, "", ""},

		{"candidate leaves out", complete(failed(conformanceRule, "a fail", "b fail")), truncated(complete(failed(conformanceRule, "b fail")), rule.OutcomeFail, 1),
			"uncertain: a(baseline findings-truncated); unchanged: b", "", Uncertain, "", FindingNotAssessed + " " + FindingsLeftOut},
		{"candidate leaves out more", complete(failed(conformanceRule, "a fail")), truncated(complete(failed(conformanceRule, "a fail", "b fail")), rule.OutcomeFail, 3),
			"new: b; unchanged: a; 3 more fail", "", Regressed, NewFailure, ""},
		{"baseline leaves out", truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeFail, 1), complete(failed(conformanceRule, "a fail", "b fail")),
			"uncertain: b(candidate baseline-truncated); unchanged: a", "", Uncertain, "", FindingNotAssessed},
		{"baseline left out, all gone", truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeFail, 1), complete(passed(conformanceRule)),
			"uncertain: a(baseline findings-truncated)", "", Uncertain, "", FindingNotAssessed},
		{"both leave out, more now", truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeFail, 1), truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeFail, 4),
			"unchanged: a; 3 more fail", "", Regressed, NewFailure, FindingsLeftOut},
		{"both leave out as many", truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeFail, 2), truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeFail, 2),
			"unchanged: a", "", Uncertain, "", FindingsLeftOut},
		{"both leave out questions", truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeReview, 2), truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeReview, 2),
			"unchanged: a", "", Unchanged, "", ""},
		{"both leave out warnings", truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeWarn, 2), truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeWarn, 2),
			"unchanged: a", "", Unchanged, "", ""},
		{"both leave out undecided ones", truncated(complete(undecided), rule.OutcomeUndecided, 2), truncated(complete(undecided), rule.OutcomeUndecided, 2),
			"", "unchanged: u", Uncertain, "", FindingsLeftOut},
		{"candidate leaves out an undecided one", complete(result{conformanceRule, rule.OutcomeUndecided, rule.Counts{}, []string{"u undecided", "v undecided"}}), truncated(complete(undecided), rule.OutcomeUndecided, 1),
			"", "uncertain: v(baseline rule-undecided); unchanged: u", Uncertain, "", FindingsLeftOut},
		{"baseline leaves out an undecided one", truncated(complete(undecided), rule.OutcomeUndecided, 1), complete(result{conformanceRule, rule.OutcomeUndecided, rule.Counts{}, []string{"u undecided", "v undecided"}}),
			"", "uncertain: v(candidate baseline-truncated); unchanged: u", Uncertain, "", RuleUndecided},

		{"another item undecided", complete(undecided), complete(result{conformanceRule, rule.OutcomeUndecided, rule.Counts{}, []string{"v undecided"}}),
			"", "new: v(same-cause-gone); uncertain: u(baseline rule-undecided)", Uncertain, "", RuleUndecided},
		{"another item with an error", complete(broken), complete(result{conformanceRule, rule.OutcomeError, rule.Counts{}, []string{"f error"}}),
			"", "new: f(same-cause-gone); uncertain: e(baseline rule-error)", Uncertain, "", RuleUndecided},
		{"baseline leaves out another outcome", truncated(complete(failed(conformanceRule, "a fail")), rule.OutcomeReview, 1), complete(failed(conformanceRule, "a fail", "b fail")),
			"new: b(baseline-truncated); unchanged: a", "", Regressed, NewFailure, ""},

		{"place not known, more", complete(counted(1)), complete(counted(3)), "unchanged: a(id-may-move); 2 more fail", "", Regressed, NewFailure, ""},
		{"place not known, fewer", complete(counted(3)), complete(counted(1)), "unchanged: a(id-may-move)", "", Changed, "", ""},
		{"place not known, the new one is listed", complete(counted(1)), complete(result{conformanceRule, rule.OutcomeFail, rule.Counts{Failed: 2}, []string{"a? fail", "b fail"}}),
			"new: b; unchanged: a(id-may-move)", "", Regressed, NewFailure, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := Compare("a.pdf", tt.before, tt.now, Options{Catalogue: catalogue(t)})
			if got := lists(f.Findings.Conformance); got != tt.conformance {
				t.Errorf("conformance: %s\nwant         %s", got, tt.conformance)
			}
			if got := lists(f.Findings.Undecided); got != tt.undecided {
				t.Errorf("undecided: %s\nwant       %s", got, tt.undecided)
			}
			if got := strings.Join(f.Regressions, " "); f.Status != tt.status || got != tt.regressions || strings.Join(f.Uncertainties, " ") != tt.uncertainies {
				t.Errorf("%s, regressions %q, uncertainties %q", f.Status, got, f.Uncertainties)
			}
		})
	}
}

// Advice and questions count only when they are asked for, and are never in the group of
// the conformance rules.
func TestCompareQuality(t *testing.T) {
	warned := func(ids ...string) result {
		return result{qualityRule, rule.OutcomeWarn, rule.Counts{Warned: len(ids)}, ids}
	}
	leftOut := func(r result) *report.File {
		f := complete(r)
		f.FindingsTruncated = map[string]map[rule.Outcome]int{qualityRule: {rule.OutcomeWarn: 1, rule.OutcomeUndecided: 1}}
		return f
	}
	open := result{qualityRule, rule.OutcomeUndecided, rule.Counts{}, []string{"u undecided"}}
	asks := result{"headings-present", rule.OutcomePass, rule.Counts{Passed: 1}, []string{"q review"}}
	for _, tt := range []struct {
		name            string
		before, now     *report.File
		quality, review string
		status, strict  Status
	}{
		{"new advice", complete(passed(qualityRule)), complete(warned("a warn")), "new: a", "", Changed, Regressed},
		{"advice not assessed", complete(warned("a warn")), complete(open), "uncertain: a(baseline rule-undecided)", "", Changed, Uncertain},
		{"advice resolved", complete(warned("a warn")), complete(passed(qualityRule)), "resolved: a", "", Fixed, Fixed},
		{"other advice left out by both", leftOut(warned("a warn")), leftOut(warned("a warn")), "unchanged: a", "", Unchanged, Uncertain},
		{"another item undecided", complete(open), complete(result{qualityRule, rule.OutcomeUndecided, rule.Counts{}, []string{"v undecided"}}), "", "", Changed, Uncertain},
		{"quality rule gone", complete(passed(qualityRule), passed(conformanceRule)), complete(passed(conformanceRule)), "", "", Changed, Uncertain},
		{"new question", complete(passed("headings-present")), complete(asks), "", "new: q", Changed, Changed},
		{"question gone", complete(asks), complete(passed("headings-present")), "", "resolved: q", Changed, Changed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for quality, want := range map[bool]Status{false: tt.status, true: tt.strict} {
				f := Compare("a.pdf", tt.before, tt.now, Options{Catalogue: catalogue(t), Quality: quality})
				if q, r := lists(f.Findings.Quality), lists(f.Findings.Review); f.Status != want || q != tt.quality || r != tt.review || lists(f.Findings.Conformance) != "" {
					t.Errorf("quality %t: %s, %q, %q", quality, f.Status, q, r)
				}
			}
		})
	}
	// A new warning of a conformance rule is advice too.
	now := complete(result{conformanceRule, rule.OutcomeWarn, rule.Counts{Warned: 1}, []string{"a warn"}})
	for quality, want := range map[bool]Status{false: Changed, true: Regressed} {
		if f := Compare("a.pdf", complete(passed(conformanceRule)), now, Options{Catalogue: catalogue(t), Quality: quality}); f.Status != want {
			t.Errorf("quality %t: %s", quality, f.Status)
		}
	}
}

// How much a rule left open counts also when no finding shows it.
func TestOpenWithoutFindings(t *testing.T) {
	rules := func(outcome rule.Outcome, open int) *report.File {
		f := complete(result{id: conformanceRule, outcome: outcome})
		f.Rules[0].Open = open
		return f
	}
	hiddenAs := func(outcome rule.Outcome, n int) *report.File {
		f := complete()
		if f.Rules = nil; n > 0 {
			f.FindingsTruncated = map[string]map[rule.Outcome]int{conformanceRule: {outcome: n}}
		}
		return f
	}
	hidden := func(n int) *report.File { return hiddenAs(rule.OutcomeUndecided, n) }
	for name, tt := range map[string]struct {
		before, now *report.File
		want        string
	}{
		"more open":              {rules(rule.OutcomePass, 1), rules(rule.OutcomePass, 2), RuleUndecided},
		"as many open":           {rules(rule.OutcomePass, 2), rules(rule.OutcomePass, 2), ""},
		"fewer open":             {rules(rule.OutcomePass, 2), rules(rule.OutcomePass, 1), ""},
		"undecided as a whole":   {rules(rule.OutcomePass, 0), rules(rule.OutcomeUndecided, 0), RuleUndecided},
		"error as a whole":       {rules(rule.OutcomePass, 0), rules(rule.OutcomeError, 0), RuleUndecided},
		"left out, none before":  {hidden(0), hidden(1), RuleUndecided},
		"error left out":         {hidden(0), hiddenAs(rule.OutcomeError, 1), RuleUndecided},
		"left out, more now":     {hidden(1), hidden(2), RuleUndecided + " " + FindingsLeftOut},
		"left out, decided now":  {hidden(1), hidden(0), ""},
		"left out, but only now": {rules(rule.OutcomePass, 1), hidden(1), ""},
	} {
		f := Compare("a.pdf", tt.before, tt.now, Options{Catalogue: catalogue(t)})
		if got := strings.Join(f.Uncertainties, " "); got != tt.want || len(f.Regressions) > 0 {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
	// A failure that is gone is not resolved while the rule left something else open.
	now := hidden(1)
	if f := Compare("a.pdf", complete(failed(conformanceRule, "a fail")), now, Options{Catalogue: catalogue(t)}); lists(f.Findings.Conformance) != "uncertain: a(baseline rule-partly-undecided)" {
		t.Errorf("%s", lists(f.Findings.Conformance))
	}
}

// The verdict counts also when no finding explains it.
func TestVerdictWithoutFindings(t *testing.T) {
	with := func(v rule.Verdict) *report.File { f := complete(); f.Verdict = v; return f }
	const good, open, bad = rule.VerdictNoFailuresFound, rule.VerdictIncomplete, rule.VerdictFail
	for _, tt := range []struct {
		before, now rule.Verdict
		want        string
	}{
		{good, bad, "[" + NewFailure + "] []"}, {open, bad, "[" + NewFailure + "] []"}, {good, open, "[] [" + RuleUndecided + "]"},
		{good, good, "[] []"}, {open, open, "[] []"}, {bad, bad, "[] []"}, {open, good, "[] []"}, {bad, good, "[] []"}, {bad, open, "[] []"},
	} {
		f := Compare("a.pdf", with(tt.before), with(tt.now), Options{Catalogue: catalogue(t)})
		if got := fmt.Sprint(f.Regressions, f.Uncertainties); got != tt.want {
			t.Errorf("%s -> %s: %s, want %s", tt.before, tt.now, got, tt.want)
		}
	}
}

// Two reports of one build about the same bytes leave out the same things.
func TestSameDocument(t *testing.T) {
	saved := func(sha, version string) *report.File {
		f := complete(failed(conformanceRule, "a fail"))
		f.FindingsTruncated = map[string]map[rule.Outcome]int{conformanceRule: {rule.OutcomeFail: 1}}
		f.Structure.Outline, f.Structure.Headings = nil, 2
		f.Input.SHA256, f.Tool.Version = sha, version
		return f
	}
	want := []string{FindingsLeftOut, HeadingsNotCompared}
	for name, tt := range map[string]struct {
		sha, version string
		want         []string
	}{"same": {"aa", "1", []string{}}, "other bytes": {"bb", "1", want}, "other build": {"aa", "2", want}} {
		if f := Compare("a.pdf", saved("aa", "1"), saved(tt.sha, tt.version), Options{Catalogue: catalogue(t)}); !slices.Equal(f.Uncertainties, tt.want) {
			t.Errorf("%s: %q", name, f.Uncertainties)
		}
	}
	old := func() *report.File { f := saved("aa", "1"); f.Structure = nil; return f }
	if f := Compare("a.pdf", old(), old(), Options{Catalogue: catalogue(t)}); len(f.Uncertainties) > 0 {
		t.Errorf("no structure: %q", f.Uncertainties)
	}
	if f := Compare("a.pdf", saved("", "1"), saved("", "1"), Options{Catalogue: catalogue(t)}); !slices.Equal(f.Uncertainties, want) {
		t.Errorf("no digest: %q", f.Uncertainties)
	}
}

func TestRuleChanges(t *testing.T) {
	state := func(outcome rule.Outcome, failed, open int) *RuleState {
		return &RuleState{Outcome: outcome, Counts: rule.Counts{Passed: failed + open, Failed: failed}, Open: open}
	}
	for want, pair := range map[string][2]*RuleState{
		RuleMissing:        {state(rule.OutcomePass, 0, 0), nil},
		RuleAdded:          {nil, state(rule.OutcomePass, 0, 0)},
		RuleBecameOpen:     {state(rule.OutcomeFail, 1, 1), state(rule.OutcomeFail, 1, 2)},
		RuleBecameDecided:  {state(rule.OutcomeUndecided, 0, 1), state(rule.OutcomeFail, 1, 0)},
		RuleBecameIdle:     {state(rule.OutcomeFail, 1, 0), state(rule.OutcomeNotApplicable, 0, 0)},
		RuleBecameActive:   {state(rule.OutcomeNotApplicable, 0, 0), state(rule.OutcomePass, 0, 0)},
		RuleOutcomeChanged: {state(rule.OutcomeFail, 1, 0), state(rule.OutcomePass, 0, 0)},
		RuleCountsChanged:  {state(rule.OutcomeFail, 1, 0), state(rule.OutcomeFail, 2, 0)},
		"":                 {{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}}, {Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 9}}},
	} {
		if got := ruleChange(pair[0], pair[1]); got != want {
			t.Errorf("%s -> %s: %q, want %q", pair[0], pair[1], got, want)
		}
	}
}

func TestConditionsAndWarnings(t *testing.T) {
	before, now := complete(passed(conformanceRule)), complete(passed(conformanceRule))
	before.NotChecked = []rule.Condition{{ID: "01-001"}, {ID: "01-002"}}
	now.NotChecked = []rule.Condition{{ID: "01-002"}, {ID: "01-003"}}
	now.Tool.Version, now.UsableAsBaseline = "2", false
	f := Compare("a.pdf", before, now, Options{Catalogue: catalogue(t)})
	if f.Status != Uncertain || !slices.Equal(f.Uncertainties, []string{ConditionNotChecked}) || !slices.Equal(f.NotChecked.Added, []string{"01-003"}) || !slices.Equal(f.NotChecked.Removed, []string{"01-001"}) {
		t.Errorf("%s %q %+v", f.Status, f.Uncertainties, f.NotChecked)
	}
	if len(f.Warnings) != 2 || f.Warnings[0].Code != "candidate-incomplete" || f.Warnings[1].Code != "other-version" {
		t.Errorf("%+v", f.Warnings)
	}
	// More conditions than before are progress.
	if f := Compare("a.pdf", now, complete(passed(conformanceRule)), Options{Catalogue: catalogue(t)}); f.Status != Changed || len(f.Uncertainties) > 0 {
		t.Errorf("%s %q", f.Status, f.Uncertainties)
	}
}

func TestFilesOfOneSet(t *testing.T) {
	opts := Options{Catalogue: catalogue(t)}
	noResult := complete()
	noResult.Verdict, noResult.Findings = report.VerdictError, []rule.Finding{{Message: "The file needs a password to open."}}
	other := complete()
	other.Profile = "ua2"
	for name, tt := range map[string]struct {
		before, now *report.File
		status      Status
		codes       string
		problem     string
	}{
		"added good":         {nil, complete(passed(conformanceRule)), Added, "[] []", ""},
		"added failing":      {nil, complete(failed(conformanceRule, "a fail")), Added, "[" + NewFailure + "] []", ""},
		"added incomplete":   {nil, complete(result{conformanceRule, rule.OutcomeUndecided, rule.Counts{}, []string{"u undecided"}}), Added, "[] [" + RuleUndecided + "]", ""},
		"added unreadable":   {nil, noResult, NotCompared, "[] []", "The candidate has no result. The file needs a password to open."},
		"removed":            {complete(failed(conformanceRule, "a fail")), nil, Removed, "[] [" + FileRemoved + "]", ""},
		"removed unreadable": {noResult, nil, NotCompared, "[] []", "The baseline has no result. The file needs a password to open."},
		"no baseline":        {noResult, complete(), NotCompared, "[] []", "The baseline has no result. The file needs a password to open."},
		"no candidate":       {complete(), noResult, NotCompared, "[] []", "The candidate has no result. The file needs a password to open."},
		"other requirement":  {complete(), other, NotCompared, "[] []", "different requirements: ua1 and ua2"},
	} {
		f := Compare("a.pdf", tt.before, tt.now, opts)
		if codes := fmt.Sprint(f.Regressions, f.Uncertainties); f.Status != tt.status || codes != tt.codes || !strings.Contains(f.Problem, tt.problem) || (f.Problem == "") != (tt.problem == "") {
			t.Errorf("%s: %s %s %q", name, f.Status, codes, f.Problem)
		}
		if len(f.Warnings) > 0 || f.Structure != nil {
			t.Errorf("%s: %+v %+v", name, f.Warnings, f.Structure)
		}
	}
}
