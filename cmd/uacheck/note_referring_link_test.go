package main

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// A note that no link leads to is advice with a place. It never changes the verdict
// or the default exit code, and a report without document text has none of it.
func TestNoteReferringLink(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	const id = "note-referring-link"
	judge := func(name string, doc noteDocument, args ...string) (int, report.File, string) {
		t.Helper()
		doc.paragraph, doc.section = "14 0 R", "16 0 R"
		doc.note = ownBlock + " /ActualText (Confidential wording) /Alt (Hidden words)"
		file := writePDF(t, dir, name+".pdf", doc.pdf())
		status, out, _ := check(append(args, "-format", "json", "-rules", file)...)
		return status, decodeReport(t, out), out
	}
	result := func(r report.File) (rule.Result, []rule.Finding) {
		t.Helper()
		var found []rule.Finding
		for _, f := range r.Findings {
			if f.RuleID == id {
				found = append(found, f)
			}
		}
		for _, one := range r.Rules {
			if one.RuleID == id {
				return rule.Result{RuleID: one.RuleID, Outcome: one.Outcome, Counts: one.Counts}, found
			}
		}
		t.Fatalf("no rule %s", id)
		return rule.Result{}, nil
	}

	status, linked, out := judge("linked", noteDocument{})
	got, findings := result(linked)
	if status != ExitOK || got.Outcome != rule.OutcomePass || got.Counts != (rule.Counts{Passed: 1}) || len(findings) != 0 {
		t.Fatalf("linked: exit %d, %+v\n%s", status, got, out)
	}

	const away = "/A << /S /GoTo /D [5 0 R /XYZ 20 150 0] >>"
	status, unlinked, out := judge("unlinked", noteDocument{link: away})
	got, findings = result(unlinked)
	if status != ExitOK || got.Outcome != rule.OutcomeWarn || got.Counts != (rule.Counts{Warned: 1}) || len(findings) != 1 {
		t.Fatalf("unlinked: exit %d, %+v\n%s", status, got, out)
	}
	f := findings[0]
	l := f.Location
	if f.Outcome != rule.OutcomeWarn || f.Code != "note-not-linked" || l.Page != 1 || !strings.HasSuffix(l.StructPath, "/Note[1]") || l.Text == "" {
		t.Fatalf("finding %+v", f)
	}
	// The list leaves out the box; the view of the finding has it.
	away1 := writePDF(t, dir, "shown.pdf", noteDocument{paragraph: "14 0 R", section: "16 0 R", note: ownBlock, link: away}.pdf())
	_, listed, _ := check("-format", "json", away1)
	for _, each := range decodeReport(t, listed).Findings {
		if each.RuleID != id {
			continue
		}
		_, shownOut, _ := show(away1, each.ID, "-format", "json")
		shown := decodeShown(t, shownOut)
		if shown.Finding == nil || shown.Finding.Location.BBox == nil || shown.Finding.Location.BBox[1] < 25 || shown.Finding.Location.BBox[3] > 45 {
			t.Fatalf("show: %s", shownOut)
		}
	}
	if unlinked.Verdict != linked.Verdict || !reflect.DeepEqual(unlinked.Summary.Conformance, linked.Summary.Conformance) {
		t.Fatalf("verdict %s %+v, linked %s %+v", unlinked.Verdict, unlinked.Summary.Conformance, linked.Verdict, linked.Summary.Conformance)
	}
	if status, _, _ := judge("asked", noteDocument{link: away}, "-fail-on", "quality"); status != ExitFindings {
		t.Fatalf("-fail-on quality: exit %d", status)
	}

	status, private, out := judge("private", noteDocument{link: away}, "-no-text")
	_, hidden := result(private)
	if status != ExitOK || len(hidden) != 1 || hidden[0].ID != f.ID || hidden[0].Location.Text != "" {
		t.Fatalf("-no-text: exit %d, %+v", status, hidden)
	}
	if regexp.MustCompile(`Confidential|Hidden words|Footnote 1`).MatchString(out) {
		t.Fatalf("-no-text: %s", out)
	}
	file := writePDF(t, dir, "show.pdf", noteDocument{paragraph: "14 0 R", section: "16 0 R", note: ownBlock + " /ActualText (Confidential wording)", link: away}.pdf())
	for _, format := range []string{"text", "json"} {
		if _, out, _ := check("-format", format, "-no-text", file); strings.Contains(out, "Confidential") {
			t.Fatalf("-no-text %s: %s", format, out)
		}
	}

	// What cannot be followed leaves the rule open, without an error.
	for name, link := range map[string]string{
		"lost-name":   "/Dest (nowhere)",
		"object-zero": "/Dest [0 0 R /XYZ 20 42 0]",
		"bad-action":  "/A 0 0 R",
	} {
		status, report, out := judge(name, noteDocument{link: link})
		got, findings := result(report)
		want := rule.OutcomeUndecided
		// A reference to object 0 is null (ISO 32000-1, 7.3.10): no action at all.
		if name == "bad-action" {
			want = rule.OutcomeWarn
		}
		if status != ExitOK || got.Outcome != want || len(findings) != 1 || report.Verdict != linked.Verdict {
			t.Errorf("%s: exit %d, %+v %+v\n%s", name, status, got, findings, out)
		}
	}
}
