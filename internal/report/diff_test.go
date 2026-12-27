package report_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"ua1.dev/uacheck/internal/diff"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// The schema covers the comparison of reports, with every optional part.
func TestDiffMatchesSchema(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	const figures, contrast, headings, notes = "figure-alternative-text", "text-contrast", "headings-present", "note-id"
	finding := func(id, ruleID string, outcome rule.Outcome) rule.Finding {
		return rule.Finding{ID: id, RuleID: ruleID, Outcome: outcome, Code: "cause", Message: "Message.", Location: rule.Location{On: rule.OnElement, Page: 1, Text: "Text", Under: "Heading"}}
	}
	base := func(outline []report.Heading, results []report.RuleResult, findings ...rule.Finding) *report.File {
		f := &report.File{Profile: "ua1", Verdict: rule.VerdictFail, Findings: findings, Rules: results}
		f.Input.Path, f.Input.Pages, f.Tool.Version = "a.pdf", len(outline), "1"
		f.Structure = &report.Structure{Tree: report.TreePresent, Headings: len(outline), Outline: outline}
		return f
	}
	moving, noPlace := finding("aaaaaaaaaaaa", figures, rule.OutcomeFail), finding("bbbbbbbbbbbb", contrast, rule.OutcomeWarn)
	moving.IDMayMove, noPlace.IDMayMove, noPlace.Location = true, true, rule.Location{On: rule.OnUnknown, Why: "path-too-long"}
	before := base([]report.Heading{{Level: "H1", Text: "Moved", Page: 1}, {Level: "H1", Text: "A"}, {Level: "H2", Text: "Lost"}, {Level: "H2", Text: "B 1"}, {Level: "H2", Text: "C"}, {Level: "H9", Text: "D"}, {Level: "H6"}},
		[]report.RuleResult{
			{RuleID: figures, Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: 2}},
			{RuleID: contrast, Outcome: rule.OutcomeWarn, Counts: rule.Counts{Warned: 1}},
			{RuleID: headings, Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}},
			{RuleID: notes, Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}},
		},
		moving, finding("cccccccccccc", figures, rule.OutcomeFail), noPlace, finding("dddddddddddd", headings, rule.OutcomeReview))
	now := base([]report.Heading{{Level: "H1", Text: "A"}, {Level: "H2", Text: "B 2"}, {Level: "H3", Text: "C"}, {Level: "H9", Text: "E"}, {Level: "H1", Text: "Moved"}, {Level: "H4", Text: "New"}, {Level: "H5", Text: "Other"}, {Level: "H6", Text: "Third"}},
		[]report.RuleResult{
			{RuleID: figures, Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: 1}, Open: 1},
			{RuleID: contrast, Outcome: rule.OutcomeWarn, Counts: rule.Counts{Warned: 3}},
			{RuleID: headings, Outcome: rule.OutcomeNotApplicable},
		},
		finding("aaaaaaaaaaaa", figures, rule.OutcomeUndecided), finding("eeeeeeeeeeee", figures, rule.OutcomeFail), noPlace)
	now.Tool.Version = "2"
	now.NotChecked = []rule.Condition{{ID: "01-003"}}
	now.Structure.Tree, now.Structure.Tables, now.Structure.Bookmarks, now.Structure.BookmarksIncomplete = report.TreeUnknown, 1, 1, "outline-cycle"
	partial := base(now.Structure.Outline, now.Rules, now.Findings...)
	partial.Structure.Incomplete = "object-missing"
	short := base(nil, before.Rules, before.Findings...)
	short.Structure.Headings, short.FindingsTruncated = 1, map[string]map[rule.Outcome]int{figures: {rule.OutcomeFail: 4}}
	broken := &report.File{Profile: "ua1", Verdict: report.VerdictError}

	for _, opts := range []diff.Options{{Catalogue: catalogue}, {Catalogue: catalogue, Quality: true, NoText: true}} {
		var b bytes.Buffer
		set := diff.Set{Path: "a.jsonl", Kind: diff.KindReports, Root: "a/"}
		o := diff.NewOutput(&b, true, diff.Head{Tool: report.Tool{Name: "uacheck", Version: "1"}, Baseline: set, Candidate: set, FailOn: "quality"})
		var files []diff.File
		for _, pair := range [][2]*report.File{{before, now}, {now, before}, {before, partial}, {before, short}, {short, before}, {before, before}, {nil, now}, {before, nil}, {before, broken}} {
			files = append(files, diff.Compare("a.pdf", pair[0], pair[1], opts))
		}
		files = append(files, diff.Skipped("b.pdf", "The directory could not be read."))
		for _, f := range files {
			if err := o.Add(f); err != nil {
				t.Fatal(err)
			}
		}
		if err := o.Close(false); err != nil {
			t.Fatal(err)
		}
		if err := report.CheckSchema(t, "#/$defs/diff", json.RawMessage(b.Bytes())); err != nil {
			t.Errorf("%v\n%s", err, b.String())
		}
		s := files[0].Structure
		if s == nil || len(s.LostHeadings) == 0 || len(s.MovedHeadings) == 0 || len(s.ChangedHeadings) != 4 || len(s.AddedHeadings) == 0 || s.Tree == nil {
			t.Errorf("the example lacks a part of the structure: %+v", s)
		}
		if f := files[0].Findings; len(f.Conformance.New) == 0 || len(f.Conformance.Uncertain) == 0 || len(f.Quality.MoreNew) == 0 || len(f.Review.Resolved) == 0 {
			t.Errorf("the example lacks a part of the findings: %+v", f)
		}
	}
}
