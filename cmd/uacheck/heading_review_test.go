package main

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// A paragraph that looks like a heading is a question for a person in every format. It
// changes neither the outcome of the rule nor an exit code. The documents are described
// in testdata/heading_review.py.
func TestHeadingReview(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "python3", "-B", "testdata/heading_review.py", dir).CombinedOutput(); err != nil {
		t.Fatalf("make the documents: %v\n%s", err, out)
	}
	const id = "headings-present"
	path := func(name string) string { return filepath.Join(dir, name+".pdf") }
	judge := func(name string, code int, args ...string) (report.File, []rule.Finding) {
		t.Helper()
		got, out, log := check(append(args, "-format", "json", "-rules", path(name))...)
		if got != code || log != "" {
			t.Fatalf("%s: exit %d, want %d, stderr %q\n%s", name, got, code, log, out)
		}
		f := decodeReport(t, out)
		return f, slices.DeleteFunc(slices.Clone(f.Findings), func(f rule.Finding) bool { return f.Outcome != rule.OutcomeReview })
	}
	result := func(f report.File) report.RuleResult {
		t.Helper()
		at := slices.IndexFunc(f.Rules, func(r report.RuleResult) bool { return r.RuleID == id })
		if at < 0 {
			t.Fatalf("no rule %s", id)
		}
		return f.Rules[at]
	}

	control, none := judge("body", ExitOK)
	if len(control.Findings) != 0 || len(none) != 0 {
		t.Fatalf("ordinary paragraphs: %+v", control.Findings)
	}
	asked, reviews := judge("next-steps", ExitOK)
	if len(asked.Findings) != 1 || len(reviews) != 1 {
		t.Fatalf("findings %+v", asked.Findings)
	}
	f := reviews[0]
	const message = "Should this paragraph be tagged as a heading? It is bold and its font size is 16, while most running text has size 11 or less."
	l := f.Location
	if f.RuleID != id || f.Code != "looks-like-heading" || f.Message != message || f.Facts != nil || f.IDMayMove ||
		l.On != rule.OnElement || l.Page != 1 || l.StructPath != "/Document[1]/P[2]" || l.Text != "Next steps" || l.Under != "Quarterly report" || l.ElementID != "step" {
		t.Errorf("finding %+v", f)
	}
	if asked.Verdict != control.Verdict || asked.Verdict != rule.VerdictNoFailuresFound || asked.Summary != control.Summary || !slices.Equal(asked.Rules, control.Rules) || !asked.UsableAsBaseline {
		t.Errorf("the question changed the result: %s %+v, without it %s %+v", asked.Verdict, asked.Summary, control.Verdict, control.Summary)
	}
	if r := result(asked); r.Outcome != rule.OutcomePass || r.Counts != (rule.Counts{Passed: 1}) || r.Open != 0 {
		t.Errorf("rule %+v", r)
	}

	t.Run("exit codes", func(t *testing.T) {
		judge("next-steps", ExitOK, "-fail-on", "quality")
		judge("many", ExitOK, "-fail-on", "quality")
		// Without a heading element the rule warns as it did. Only the warning counts.
		f, reviews := judge("untagged", ExitOK)
		if r := result(f); r.Outcome != rule.OutcomeWarn || r.Counts != (rule.Counts{Warned: 1}) || len(reviews) != 2 || len(f.Findings) != 3 {
			t.Errorf("rule %+v, findings %+v", r, f.Findings)
		}
		judge("untagged", ExitFindings, "-fail-on", "quality")
	})

	t.Run("text", func(t *testing.T) {
		_, out, _ := check(path("next-steps"))
		want := "QUESTIONS FOR A PERSON\n  Headings are present: 1 question [" + id + "]\n    - page 1, /Document[1]/P[2], ID step, text \"Next steps\", under \"Quarterly report\": " + message + " [" + f.ID + "]\n"
		if !strings.Contains(out, want) || strings.Contains(out, "ADVICE") {
			t.Errorf("want %s\n%s", want, out)
		}
	})

	t.Run("limit", func(t *testing.T) {
		f, reviews := judge("many", ExitOK)
		if len(reviews) != report.DefaultLimit || !maps.Equal(f.FindingsTruncated[id], map[rule.Outcome]int{rule.OutcomeReview: 8 - report.DefaultLimit}) {
			t.Errorf("%d shown, truncated %v", len(reviews), f.FindingsTruncated)
		}
		if _, all := judge("many", ExitOK, "-limit", "0"); len(all) != 8 {
			t.Errorf("%d of 8 with -limit 0", len(all))
		}
	})

	t.Run("show", func(t *testing.T) {
		code, out, log := show("-format", "json", path("next-steps"), f.ID)
		shown := decodeShown(t, out)
		if code != ExitOK || log != "" || !shown.Found || shown.Rule.Outcome != rule.OutcomePass {
			t.Fatalf("exit %d, stderr %q\n%s", code, log, out)
		}
		l := shown.Finding.Location
		if l.Object == "" || len(l.MCIDs) != 1 || l.BBox == nil || l.BBox[0] != 60 || l.BBox[3]-l.BBox[1] < 10 {
			t.Errorf("location %+v", l)
		}
		got, err := json.Marshal(shown.Finding.Facts)
		if err != nil {
			t.Fatal(err)
		}
		const want = `{"body_bold":false,"body_font":"DrawnTrueType","body_font_size":11,"bold":true,"characters":9,"font":"DrawnTrueType-Bold","font_size":16,"lines":1,"tag":"P"}`
		if string(got) != want {
			t.Errorf("facts %s\nwant %s", got, want)
		}
		_, out, _ = show(path("next-steps"), f.ID)
		for _, line := range []string{"Evidence:", "marked content ", "box 60 ", "font_size: 16", "body_font_size: 11"} {
			if !strings.Contains(out, line) {
				t.Errorf("no %q in\n%s", line, out)
			}
		}
	})

	t.Run("sarif", func(t *testing.T) {
		code, out, _ := check("-format", "sarif", path("next-steps"))
		var log struct {
			Runs []struct {
				Results []struct {
					RuleID, Kind, Level string
					Message             struct{ Text string }
					Locations           []struct {
						LogicalLocations []struct{ FullyQualifiedName string }
					}
					Properties struct {
						Code     string
						Location rule.Location
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(out), &log); err != nil || code != ExitOK || len(log.Runs) != 1 || len(log.Runs[0].Results) != 1 {
			t.Fatalf("exit %d, %v\n%s", code, err, out)
		}
		r := log.Runs[0].Results[0]
		if r.RuleID != id || r.Kind != "review" || r.Level != "none" || r.Properties.Code != "looks-like-heading" || r.Properties.Location.Page != 1 ||
			!strings.HasPrefix(r.Message.Text, "Question for a person: "+message) || r.Locations[0].LogicalLocations[0].FullyQualifiedName != "/Document[1]/P[2]" {
			t.Errorf("result %+v", r)
		}
	})

	t.Run("no text", func(t *testing.T) {
		file := path("next-steps")
		for _, format := range []string{"text", "json", "jsonl", "sarif"} {
			_, out, _ := check("-no-text", "-format", format, file)
			if !strings.Contains(out, "Should this paragraph be tagged as a heading?") || !strings.Contains(out, "/Document[1]/P[2]") {
				t.Errorf("%s: no question\n%s", format, out)
			}
			withoutText(t, format, out)
		}
		for _, format := range []string{"text", "json"} {
			code, out, _ := show("-no-text", "-format", format, file, f.ID)
			if code != ExitOK || !strings.Contains(out, f.ID) || strings.Contains(out, "body_font") || strings.Contains(out, `"facts"`) {
				t.Errorf("show %s: exit %d\n%s", format, code, out)
			}
			withoutText(t, "show "+format, out)
		}
	})
}

// Running text in a heading is a question too. It leaves its own rule undecided, and
// changes neither the verdict nor an exit code.
func TestRunningTextReview(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "python3", "-B", "testdata/heading_review.py", dir).CombinedOutput(); err != nil {
		t.Fatalf("make the documents: %v\n%s", err, out)
	}
	path := filepath.Join(dir, "running-text.pdf")
	code, out, log := check("-format", "json", "-rules", "-fail-on", "quality", path)
	if code != ExitOK || log != "" {
		t.Fatalf("exit %d, stderr %q\n%s", code, log, out)
	}
	asked := decodeReport(t, out)
	if len(asked.Findings) != 1 || asked.Verdict != rule.VerdictNoFailuresFound || asked.Summary.Quality.Rules.Undecided != 1 {
		t.Fatalf("verdict %s, summary %+v, findings %+v", asked.Verdict, asked.Summary, asked.Findings)
	}
	f := asked.Findings[0]
	const message = "Is this a heading? This H2 is written in sentences and looks like the running text. If it is not a title, tag it P. A screen reader reads all of it in the list of headings."
	if f.RuleID != "headings-are-titles" || f.Code != "running-text-in-heading" || f.Outcome != rule.OutcomeReview || f.Message != message || f.Location.StructPath != "/Document[1]/H2[1]" {
		t.Errorf("finding %+v", f)
	}
	at := slices.IndexFunc(asked.Rules, func(r report.RuleResult) bool { return r.RuleID == f.RuleID })
	if at < 0 || asked.Rules[at].Outcome != rule.OutcomeUndecided || asked.Rules[at].Counts != (rule.Counts{Passed: 1}) {
		t.Errorf("rules %+v", asked.Rules)
	}
	const want = "QUESTIONS FOR A PERSON\n  Headings are titles, not running text: 1 question [headings-are-titles]\n    - page 1, /Document[1]/H2[1], "
	_, listed, _ := check(path)
	_, shown, _ := show(path, f.ID)
	for _, out := range []string{listed, shown} {
		if !strings.Contains(out, want) || !strings.Contains(out, message) || strings.Contains(out, "ADVICE") || strings.Contains(out, "COULD NOT DECIDE") {
			t.Errorf("want %s\n%s", want, out)
		}
	}
	if !strings.Contains(shown, "letters: ") {
		t.Errorf("no evidence in\n%s", shown)
	}
	if _, out, _ := show("-rule", f.RuleID, path, "000000000000"); !strings.Contains(out, "could not decide everything") {
		t.Errorf("a missing finding of an undecided rule:\n%s", out)
	}
	if _, out, _ := check("-format", "sarif", path); !strings.Contains(out, "Question for a person: "+message) {
		t.Errorf("sarif\n%s", out)
	}
	// The report is a valid baseline, and the question is resolved when the text is tagged P.
	old, now := filepath.Join(dir, "old.json"), filepath.Join(dir, "new.json")
	for file, pdf := range map[string]string{old: path, now: filepath.Join(dir, "body.pdf")} {
		_, out, _ := check("-format", "json", "-rules", "-limit", "0", pdf)
		if err := os.WriteFile(file, []byte(out), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if code, out, log := compare(old, old); code != ExitOK || log != "" {
		t.Errorf("diff with itself: exit %d, %s\n%s", code, log, out)
	}
	// The exit code is that of the heading that is gone.
	if code, out, log := compare(old, now); code != ExitFindings || log != "" || !strings.Contains(out, "RESOLVED\n  - question: page 1, /Document[1]/H2[1]") {
		t.Errorf("diff: exit %d, %s\n%s", code, log, out)
	}
}

func withoutText(t *testing.T, name, out string) {
	t.Helper()
	for _, text := range []string{"Next steps", "Quarterly report", "sales and costs", "forecast", "DrawnTrueType"} {
		if strings.Contains(out, text) {
			t.Errorf("%s: %q is in\n%s", name, text, out)
		}
	}
}
