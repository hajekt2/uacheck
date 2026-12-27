package report

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/rule"
)

func TestText(t *testing.T) {
	tests := []struct {
		name string
		file File
		want string
	}{
		{"failing", build(t, "broken.pdf", Options{Limit: 1}, failing(t)...), `broken.pdf: FAIL - 2 conformance rules failed, 1 could not decide everything; advice from 1 rule
PDF 1.7, 2 pages, says it follows PDF/UA-1

FAILED
  Figure has alternative text (ISO 14289-1:2014 7.3): 2 items [figure-alternative-text]
    - page 1, /Document[1]/Figure[1], under "Sales": Figure has no alternative text. [ID]
    - and 1 more
    Fix: Add alternative text that says what the figure shows, or mark a purely decorative image as an artifact.
  Heading levels are not skipped (ISO 14289-1:2014 7.4.2): 1 item [numbered-headings-do-not-skip-level]
    - page 2, /Document[1]/H4[1], text "Details": H4 follows H2. [ID]
    Fix: Change the heading tag to the next level down, for example H2 instead of H3 after H1.

COULD NOT DECIDE
  Characters map to Unicode (ISO 14289-1:2014 7.21.7 and 7.2): 1 finding [text-maps-to-unicode]
    - place not known (content-limit): A font could not be read. [ID]

ADVICE (does not change the result)
  Text contrast is sufficient: 1 item [text-contrast]
    - page 2, /Document[1]/P[4], text "Prices exclude VAT": Contrast is 3.1:1. [ID]
    Fix: Darken the text or lighten the background until the ratio is at least 4.5:1, or 3:1 for text of 18 points (14 points bold) and larger.

QUESTIONS FOR A PERSON
  Headings are present: 1 question [headings-present]
    - page 1, /Document[1]/P[2], text "Outlook": Is this paragraph a heading? [ID]
  - Does the order of the tags match the order in which the content should be read? (44 items)
  - Is every section title tagged as a heading, at the level that the layout shows? (1 item)
  - Does the alternative text of each figure say what the figure is there for? (1 item)

Shortened report: 1 finding not shown. It cannot serve as a baseline.
Summary: conformance rules: 2 failed, 1 undecided, 1 found nothing wrong, NN did not apply; quality rules: 1 with warnings only, 1 found nothing wrong, NN did not apply.

NEXT
  One finding with its evidence: uacheck show broken.pdf ID
  What its rule means: uacheck explain figure-alternative-text
  Any other finding: the same two commands, with the ID in brackets after it and the rule in brackets above it.
  All findings: uacheck check -limit 0 broken.pdf
`},
		{"clean", build(t, "clean.pdf", Options{}, clean(t)...), `clean.pdf: NO FAILURES FOUND - a person still has to answer 3 questions
PDF 1.7, 2 pages, says it follows PDF/UA-1

QUESTIONS FOR A PERSON
  - Does the order of the tags match the order in which the content should be read? (44 items)
  - Does the alternative text of each figure say what the figure is there for? (3 items)
  - Does the title clearly identify the document? (1 item)

Summary: conformance rules: 3 found nothing wrong, NN did not apply; quality rules: NN did not apply.
`},
	}
	for _, test := range tests {
		got := text(t, test.file)
		for _, finding := range test.file.Findings {
			got = strings.ReplaceAll(got, finding.ID, "ID")
		}
		got = regexp.MustCompile(`[0-9]+ did not apply`).ReplaceAllString(got, "NN did not apply") // Grows with the catalogue.
		got = strings.Replace(got, fmt.Sprintf("Not checked: %d of", len(test.file.NotChecked)), "Not checked: NN of", 1)
		if got != test.want {
			t.Errorf("%s: got\n%s", test.name, got)
		}
	}
}

const (
	failedTitle   = "FAILED"
	openTitle     = "COULD NOT DECIDE"
	adviceTitle   = "ADVICE (does not change the result)"
	questionTitle = "QUESTIONS FOR A PERSON"
)

// ruleBlocks splits a text report into the lines about each rule, by section
// title and rule ID.
func ruleBlocks(t *testing.T, report string) map[string]map[string][]string {
	t.Helper()
	blocks, title, id := map[string]map[string][]string{}, "", ""
	head := regexp.MustCompile(`^  [^ -].*: [0-9]+ [a-z]+ \[([a-z0-9-]+)\]$`)
	for _, line := range strings.Split(report, "\n") {
		switch {
		case line == failedTitle || line == openTitle || line == adviceTitle || line == questionTitle:
			title, id = line, ""
			blocks[title] = map[string][]string{}
		case line == "":
			title = ""
		case title != "" && head.MatchString(line):
			id = head.FindStringSubmatch(line)[1]
			if blocks[title][id] != nil {
				t.Errorf("%s names %s twice", title, id)
			}
			blocks[title][id] = []string{line}
		case title != "" && strings.HasPrefix(line, "    "):
			blocks[title][id] = append(blocks[title][id], line)
		}
	}
	return blocks
}

// several returns n findings on pages 1 to n.
func several(outcome rule.Outcome, n int) []rule.Finding {
	var list []rule.Finding
	for i := range n {
		list = append(list, finding(outcome, "cause-"+string(outcome), "Sample.",
			place{On: rule.OnElement, Page: i + 1, StructPath: rule.StructPathStep("P", i+1)}))
	}
	return list
}

func TestTextNamesRulesWithoutShownFindings(t *testing.T) {
	const fail, warn, review, undecided = rule.OutcomeFail, rule.OutcomeWarn, rule.OutcomeReview, rule.OutcomeUndecided
	tests := []struct {
		name, ruleID string
		outcome      rule.Outcome
		counts       rule.Counts
		findings     []rule.Finding
		section      string
		want         []string
	}{
		{"warnings hide a question", "text-contrast", warn, rule.Counts{Warned: 5}, slices.Concat(several(warn, 5), several(review, 1)),
			questionTitle, []string{"  Text contrast is sufficient: 1 question [text-contrast]", "    - 1 not shown"}},
		{"undecided hides warnings", "table-rows-regular", warn, rule.Counts{Warned: 6}, slices.Concat(several(undecided, 5), several(warn, 4)),
			adviceTitle, []string{"  Table rows are regular: 6 items [table-rows-regular]", "    - 4 not shown",
				"    Fix: Add the missing cells or correct RowSpan and ColSpan so all rows have the same width."}},
		{"failures hide warnings", "note-id", fail, rule.Counts{Failed: 5, Warned: 2}, slices.Concat(several(fail, 5), several(warn, 2)),
			adviceTitle, []string{"  Note has an ID (ISO 14289-1:2014 7.9): 2 items [note-id]", "    - 2 not shown",
				"    Fix: Give each Note element a unique ID entry."}},
	}
	for _, test := range tests {
		f := build(t, "a.pdf", Options{Limit: DefaultLimit}, result(t, test.ruleID, test.outcome, test.counts, test.findings...))
		if got := ruleBlocks(t, text(t, f))[test.section][test.ruleID]; !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q in\n%s", test.name, got, text(t, f))
		}
	}
}

// Whatever the results and the limit, each section of the text names exactly the
// rules that belong there, and text and JSON account for all their findings.
func TestReportAgreesWithResults(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	defs := builtin(t).Definitions()
	for round := range 40 {
		var results []rule.Result
		wantJSON := map[string]int{}
		want := map[string]map[string]int{failedTitle: {}, openTitle: {}, adviceTitle: {}, questionTitle: {}}
		for _, def := range defs {
			some := func() int { return max(0, random.Intn(12)-5) }
			failed, warned, undecided, stopped, asked := some(), some(), some(), some(), some()
			// Every third round has no failure, every other third is decided too.
			if def.Category == rule.Conformance && round%3 > 0 {
				failed = 0
			}
			if def.Category == rule.Conformance && round%3 > 1 {
				undecided, stopped = 0, 0
			}
			failFindings, warnFindings := failed, warned
			if stopped > 0 && random.Intn(2) == 0 {
				failFindings, warnFindings = 0, 0 // Only counted. The report adds one finding for each.
			}
			outcome := rule.OutcomePass
			switch {
			case failed > 0:
				outcome = rule.OutcomeFail
			case warned > 0:
				outcome = rule.OutcomeWarn
			case stopped > 0:
				outcome = rule.OutcomeError
			case undecided > 0:
				outcome = rule.OutcomeUndecided
			}
			results = append(results, result(t, def.ID, outcome, rule.Counts{Passed: 1, Warned: warned, Failed: failed}, slices.Concat(
				several(rule.OutcomeReview, asked), several(rule.OutcomeWarn, warnFindings), several(rule.OutcomeError, stopped),
				several(rule.OutcomeFail, failFindings), several(rule.OutcomeUndecided, undecided))...))
			add := func(title string, outcome rule.Outcome, items, findings int) {
				if items > 0 {
					want[title][def.ID] += max(findings, 1)
					wantJSON[def.ID+" "+string(outcome)] = max(findings, 1)
				}
			}
			if def.Category == rule.Conformance {
				add(failedTitle, rule.OutcomeFail, failed, failFindings)
			} else {
				add(adviceTitle, rule.OutcomeFail, failed, failFindings)
			}
			add(adviceTitle, rule.OutcomeWarn, warned, warnFindings)
			add(openTitle, rule.OutcomeUndecided, undecided, undecided)
			add(openTitle, rule.OutcomeError, stopped, stopped)
			add(questionTitle, rule.OutcomeReview, asked, asked)
		}
		f := build(t, "a.pdf", Options{Limit: round % 8}, results...)
		blocks := ruleBlocks(t, text(t, f))
		for title, rules := range want {
			got := map[string]int{}
			for id, lines := range blocks[title] {
				for _, line := range lines[1:] {
					n := 0
					switch {
					case strings.HasPrefix(line, "    Fix: "):
					case strings.HasSuffix(line, "]"):
						n = 1
					default:
						if _, err := fmt.Sscanf(strings.TrimPrefix(line, "    - and "), "%d more", &n); err != nil {
							if _, err := fmt.Sscanf(line, "    - %d not shown", &n); err != nil {
								t.Fatalf("unexpected line %q", line)
							}
						}
					}
					got[id] += n
				}
			}
			if !maps.Equal(got, rules) {
				t.Fatalf("round %d, %s: got %v, want %v", round, title, got, rules)
			}
		}
		var written struct {
			Findings  []rule.Finding            `json:"findings"`
			Truncated map[string]map[string]int `json:"findings_truncated"`
		}
		if err := json.Unmarshal([]byte(encode(t, f)), &written); err != nil {
			t.Fatal(err)
		}
		gotJSON, hidden := map[string]int{}, 0
		for _, finding := range written.Findings {
			gotJSON[finding.RuleID+" "+string(finding.Outcome)]++
		}
		for id, outcomes := range written.Truncated {
			for outcome, n := range outcomes {
				if n < 1 {
					t.Errorf("%s lists %d hidden %s findings", id, n, outcome)
				}
				gotJSON[id+" "+outcome] += n
				hidden += n
			}
		}
		if !maps.Equal(gotJSON, wantJSON) {
			t.Fatalf("round %d: JSON has %v, want %v", round, gotJSON, wantJSON)
		}
		if says := strings.Contains(text(t, f), fmt.Sprintf("Shortened report: %s not shown.", plural(hidden, "finding"))); says != (hidden > 0) {
			t.Errorf("round %d: text does not say that %d findings are hidden", round, hidden)
		}
		open, questions := 0, len(f.Ask)
		for id := range blocks[openTitle] {
			if def, _ := builtin(t).Lookup(id); def.Category == rule.Conformance {
				open++
			}
		}
		for _, n := range want[questionTitle] {
			questions += n
		}
		headline := []string{
			fmt.Sprintf("a.pdf: FAIL - %s failed, %d could not decide everything", plural(len(blocks[failedTitle]), "conformance rule"), open),
			fmt.Sprintf("a.pdf: INCOMPLETE - no failure found, but %s could not decide everything", plural(open, "conformance rule")),
			fmt.Sprintf("a.pdf: NO FAILURES FOUND - a person still has to answer %s", plural(questions, "question")),
		}[round%3] + fmt.Sprintf("; advice from %s", plural(len(blocks[adviceTitle]), "rule"))
		if got, _, _ := strings.Cut(text(t, f), "\n"); got != headline {
			t.Fatalf("round %d: got headline %q\nwant %q", round, got, headline)
		}
		c, q := f.Summary.Conformance.Rules, f.Summary.Quality.Rules
		if len(blocks[failedTitle]) != c.Fail || open != c.open() || len(blocks[openTitle])-open != q.open() {
			t.Fatalf("round %d: sections do not match the summary %+v", round, f.Summary)
		}
	}
}

// A report never claims that a document is good.
func TestTextMakesNoClaim(t *testing.T) {
	var all strings.Builder
	d := &Directory{}
	for _, f := range []File{build(t, "clean.pdf", Options{}, clean(t)...), build(t, "empty.pdf", Options{})} {
		all.WriteString(text(t, f))
		if err := d.WriteFile(&all, f, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.WriteTotals(&all); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"compliant", "accessible", "passed"} {
		if strings.Contains(strings.ToLower(all.String()), word) {
			t.Errorf("text says %q:\n%s", word, all.String())
		}
	}
}

// A command to check again keeps the flags that decide the exit code; show has none
// of them.
func TestFlagsOfNamedCommands(t *testing.T) {
	opts := Options{Limit: 1, NoText: true, Flags: "-timeout 2m0s", CheckFlags: "-fail-on quality"}
	got := text(t, build(t, "a\nb.pdf", opts, failing(t)...))
	for _, want := range []string{
		`evidence (paste into bash or zsh): uacheck show -no-text -timeout 2m0s 'a'$'\012''b.pdf' `,
		`All findings (paste into bash or zsh): uacheck check -limit 0 -no-text -timeout 2m0s -fail-on quality 'a'$'\012''b.pdf'`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
}

func TestTextOfDirectory(t *testing.T) {
	unreadable, err := NoResult(FileFacts{Path: "d.pdf"}, CauseNotPDF, "The file has no PDF header.", Options{})
	if err != nil {
		t.Fatal(err)
	}
	undecided := result(t, "fonts-embedded", rule.OutcomeUndecided, rule.Counts{},
		finding(rule.OutcomeUndecided, "content-limit", "Page 9 was not read.", rule.UnknownTarget("content-limit")))
	long := result(t, "note-id", rule.OutcomeFail, rule.Counts{Failed: 9}, several(rule.OutcomeFail, 3)...)
	long.Drop(rule.OutcomeFail, 6)
	var b strings.Builder
	d := &Directory{}
	for _, f := range []File{
		build(t, "a.pdf", Options{}, failing(t)...), build(t, "b.pdf", Options{}, undecided), build(t, "c.pdf", Options{}, clean(t)...), unreadable, build(t, "e.pdf", Options{Limit: 1}, long),
	} {
		if err := d.WriteFile(&b, f, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.WriteTotals(&b); err != nil {
		t.Fatal(err)
	}
	want := `a.pdf: FAIL - 2 conformance rules failed, 1 could not decide everything; advice from 1 rule
b.pdf: INCOMPLETE - no failure found, but 1 conformance rule could not decide everything
c.pdf: NO FAILURES FOUND - a person still has to answer 3 questions
d.pdf: NOT CHECKED - The file has no PDF header.
e.pdf: FAIL - 1 conformance rule failed; only counted, even with -limit 0: 6 findings

More about one file: uacheck check a.pdf
5 files: 2 failed, 1 incomplete, 1 with no failures found, 1 not checked.
`
	if b.String() != want {
		t.Errorf("got\n%s", b.String())
	}
	for i, end := range []string{
		"1 not checked. 1 directory could not be read, its files are not counted.\n",
		"1 not checked. 2 directories could not be read, their files are not counted.\n",
	} {
		d.AddUnreadableDirectory()
		b.Reset()
		if err := d.WriteTotals(&b); err != nil || !strings.HasSuffix(b.String(), end) {
			t.Errorf("%d unreadable directories: %q, %v", i+1, b.String(), err)
		}
	}
	if got := text(t, unreadable); !strings.Contains(got, "whole document: The file has no PDF header.") || !strings.Contains(got, "Fix: ") {
		t.Errorf("got\n%s", got)
	}
}

func TestHostileText(t *testing.T) {
	attack := "a\nFAIL\r\x1b[2J\x00\x7f\u009b\u202e\u2028\u00a0\\é" // Text reaches rules as valid UTF-8.
	long := strings.Repeat("\u202e", rule.MaxLocationText)
	bad := finding(rule.OutcomeFail, "missing", attack, place{
		On: rule.OnElement, Page: 1, StructPath: rule.StructPathStep("A\n\x1bB", 1), ElementID: rule.ElementIDText(attack), Text: attack, Under: long,
	})
	f := build(t, "x\n\x1b]0;y\x07\xfe.pdf", Options{}, result(t, "figure-alternative-text", rule.OutcomeFail, rule.Counts{Failed: 1}, bad))
	f.Input.PDFVersion = "1.7\x1b[31m"

	got := text(t, f)
	plain := text(t, build(t, "x.pdf", Options{}, result(t, "figure-alternative-text", rule.OutcomeFail, rule.Counts{Failed: 1},
		finding(rule.OutcomeFail, "missing", "Missing.", place{On: rule.OnElement, Page: 1}))))
	if strings.Count(got, "\n") != strings.Count(plain, "\n") {
		t.Errorf("text broke out of its line:\n%q", got)
	}
	for _, r := range strings.ReplaceAll(got, "\n", "") {
		if !unicode.IsPrint(r) {
			t.Errorf("text output contains %U", r)
		}
	}
	if want := `a\nFAIL\r\x1b[2J\x00\x7f\u009b\u202e\u2028 \é`; !strings.Contains(got, want) || !utf8.ValidString(got) {
		t.Errorf("escaped text is missing:\n%s", got)
	}

	output := encode(t, f)
	if strings.Count(output, "\n") != 1 || !utf8.ValidString(output) {
		t.Errorf("JSON is not one line of UTF-8: %q", output)
	}
	var back File
	if err := json.Unmarshal([]byte(output), &back); err != nil {
		t.Fatal(err)
	}
	if l := back.Findings[0].Location; l.Text != attack || l.Under != long {
		t.Errorf("JSON changed the text: %+q", l.Text+l.Under)
	}
}
