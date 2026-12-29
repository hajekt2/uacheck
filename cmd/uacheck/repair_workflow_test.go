package main

import (
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

// A person or an agent repairs a document: check, look at a finding, fix the
// source, make the PDF again and check again. The documents are described in
// testdata/repair_workflow.py.
func TestRepairWorkflow(t *testing.T) {
	dir := t.TempDir()
	run := pasted(t, "sh", dir)
	if out, err := exec.CommandContext(t.Context(), "python3", "-B", "testdata/repair_workflow.py", dir).CombinedOutput(); err != nil {
		t.Fatalf("make the documents: %v\n%s", err, out)
	}

	const (
		chart1  = "figure-alternative-text page 1 /Document[1]/Sect[1]/Figure[1]"
		chart2  = "figure-alternative-text page 1 /Document[1]/Sect[1]/Figure[2]"
		header  = "table-header-association page 2 /Document[1]/Table[1]/THead[1]/TR[1]/TH[2]"
		heading = "numbered-headings-do-not-skip-level page 3 /Document[1]/H4[1]"
	)
	for _, charts := range []string{"different", "equal"} {
		t.Run(charts, func(t *testing.T) {
			// check returns the IDs of the conformance failures by rule and place,
			// and the questions for a person.
			check := func(stage string, code int, places ...string) (ids map[string]string, questions []string) {
				t.Helper()
				got, out, log := run("uacheck check -format json " + charts + "/" + stage + ".pdf")
				if got != code || log != "" {
					t.Fatalf("%s: exit %d, want %d, stderr %q\n%s", stage, got, code, log, out)
				}
				f := decodeReport(t, out)
				ids = map[string]string{}
				looks := 0
				for _, finding := range f.Findings {
					l := finding.Location
					switch l.Text {
					case "Opening hours":
						// It looks the same as the headings, which is advice and no failure.
						if looks++; finding.RuleID != "section-titles-tagged-headings" || finding.Outcome != rule.OutcomeWarn || finding.Code != "looks-like-other-headings" ||
							l.Page != 3 || l.StructPath != "/Document[1]/P[8]" || l.Under != "Emergency" ||
							!strings.Contains(finding.Message, "looks the same as 3 headings of this document (H2; bold, size 15), such as the H2 on page 3") {
							t.Errorf("%s: finding about a paragraph that looks like a heading: %+v", stage, finding)
						}
					case "The office is open on weekdays.":
						t.Errorf("%s: %s is about an ordinary paragraph", stage, finding.RuleID)
					}
					if finding.Outcome == rule.OutcomeFail && f.Guidance[finding.RuleID].Category == rule.Conformance {
						ids[fmt.Sprintf("%s page %d %s", finding.RuleID, finding.Location.Page, finding.Location.StructPath)] = finding.ID
					}
				}
				if looks != 1 {
					t.Errorf("%s: %d findings about the paragraph that looks like a heading", stage, looks)
				}
				slices.Sort(places)
				if named := slices.Sorted(maps.Keys(ids)); !slices.Equal(named, places) || f.Summary.Conformance.Items.Failed != len(places) {
					t.Errorf("%s: %d failed items, named %q, want %q", stage, f.Summary.Conformance.Items.Failed, named, places)
				}
				for _, q := range f.Ask {
					questions = append(questions, q.RuleID+": "+q.Question)
				}
				return ids, questions
			}

			before, asked := check("broken", ExitFindings, chart1, chart2, header, heading)
			after, _ := check("described", ExitFindings, chart2, header, heading)
			for place, id := range after {
				if id == "" || id != before[place] {
					t.Errorf("%s: ID %q, was %q", place, id, before[place])
				}
			}
			_, repaired := check("repaired", ExitOK)
			_, correct := check("correct", ExitOK)
			if !slices.Equal(repaired, correct) {
				t.Errorf("repaired asks %q, correct asks %q", repaired, correct)
			}
			if !slices.ContainsFunc(repaired, func(q string) bool { return strings.HasPrefix(q, "headings-present: ") }) {
				t.Errorf("no question about headings: %q", repaired)
			}
			for _, q := range asked {
				if !slices.Contains(repaired, q) {
					t.Errorf("the repair lost the question %q", q)
				}
			}

			code, text, log := run("uacheck check " + charts + "/broken.pdf")
			_, next, found := strings.Cut(text, "\nNEXT\n")
			named := command.FindAllString(next, -1)
			if code != ExitFindings || log != "" || !found || len(named) != 2 ||
				!strings.HasPrefix(named[0], "uacheck show ") || !strings.HasPrefix(named[1], "uacheck explain ") {
				t.Fatalf("exit %d, stderr %q, commands %q\n%s", code, log, named, text)
			}
			for _, place := range []string{chart1, chart2, header, heading} {
				_, where, _ := strings.Cut(place, " ")
				if line := "- " + strings.Replace(where, " /", ", /", 1); !strings.Contains(text, line) {
					t.Errorf("the text does not name %q\n%s", line, text)
				}
			}
			// NEXT leads to the first finding, which is the first chart.
			if code, out, log := run(named[0]); code != ExitFindings || log != "" || !strings.Contains(out, before[chart1]) ||
				!strings.Contains(out, "/Document[1]/Sect[1]/Figure[1]") || strings.Contains(out, "NOT FOUND") {
				t.Errorf("%s: exit %d, stderr %q\n%s", named[0], code, log, out)
			}
			if code, out, log := run(named[1]); code != ExitOK || log != "" || !strings.Contains(out, "figure-alternative-text") || !strings.Contains(out, "7.3") {
				t.Errorf("%s: exit %d, stderr %q\n%s", named[1], code, log, out)
			}
		})
	}
}
