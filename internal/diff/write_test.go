package diff

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

func output(t *testing.T, asJSON bool, kind Kind, files ...File) string {
	t.Helper()
	var b bytes.Buffer
	set := Set{Path: "set", Kind: kind}
	o := NewOutput(&b, asJSON, Head{Tool: report.Tool{Name: "uacheck", Version: "1"}, Baseline: set, Candidate: set, FailOn: "conformance"})
	for _, f := range files {
		if err := o.Add(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := o.Close(true); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestText(t *testing.T) {
	opts := Options{Catalogue: catalogue(t)}
	before, now := headings("H1 Report | H2 Terms"), headings("H1 Report")
	before.Findings, before.Rules, before.Verdict = complete(failed(conformanceRule, "a fail", "b fail")).Findings, complete(failed(conformanceRule, "a fail", "b fail")).Rules, rule.VerdictFail
	now.Findings, now.Rules, now.Verdict = complete(failed(conformanceRule, "b fail", "c fail")).Findings, complete(failed(conformanceRule, "b fail", "c fail")).Rules, rule.VerdictFail
	f := Compare("new.pdf", before, now, opts)
	want := `new.pdf: REGRESSED - 1 lost heading, 1 new conformance failure, 1 resolved finding
Baseline a.pdf, verdict fail. Candidate a.pdf, verdict fail.

LOST HEADINGS
  - H2, page 2, text "Terms"
  Readers who go from heading to heading no longer find them, even if the page looks the same.
  Fix: Tag them as headings again in the source. If the change is intended, make a new baseline.

STRUCTURE
  - headings: 1, was 2
  - H2: 0, was 1

NEW
  - conformance fail: page 1, text "quote": Message. [figure-alternative-text] [c] (another finding with the same cause is gone, so an edit may only have changed the ID)

RESOLVED
  - conformance fail: page 1, text "quote": Message. [figure-alternative-text] [a] (the rule has a new finding with the same cause, so an edit may only have changed the ID)

Unchanged findings: 1 conformance, 0 undecided, 0 quality, 0 questions for a person.
`
	if got := output(t, false, KindPDF, f); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	fewer := Compare("fewer.pdf", complete(passed(conformanceRule), passed(qualityRule)), complete(passed(qualityRule)), opts)
	if got := output(t, false, KindPDF, fewer); !strings.HasPrefix(got, "fewer.pdf: UNCERTAIN - a rule did not run\n") {
		t.Error(got)
	}
	good := Compare("same.pdf", before, before, opts)
	set := output(t, false, KindDirectory, good, f, Compare("gone.pdf", before, nil, opts), Skipped("hidden.pdf", "The directory x could not be read."))
	for _, want := range []string{
		"same.pdf: UNCHANGED\n\nnew.pdf: REGRESSED - ", "gone.pdf: REMOVED, not in the candidate\n", "hidden.pdf: NOT COMPARED - The directory x could not be read.\n",
		"\n4 files: 1 regressed, 0 uncertain, 0 fixed, 0 changed without a regression, 1 unchanged, 0 added, 1 removed, 1 not compared.\n",
	} {
		if !strings.Contains(set, want) {
			t.Errorf("no %q in\n%s", want, set)
		}
	}
}

// Whatever a report holds, no line can send commands to a terminal or look like another.
func TestTextIsSafe(t *testing.T) {
	const bad = "\x1b[31m\u202e\nREGRESSED\x00"
	before, now := headings("H1 Report | H2 Terms | H2 End"), headings("H1 "+strings.ReplaceAll(bad, "\n", " "))
	before.Structure.Outline[1].Text = bad
	before.Tool.Version, before.Input.Path = bad, bad
	before.Structure.HeadingLevels[bad] = 1
	before.NotChecked = []rule.Condition{{ID: bad}}
	from := complete(result{bad, rule.OutcomeFail, rule.Counts{Failed: 1}, []string{"a fail"}})
	from.Findings[0].Message, from.Findings[0].Location.StructPath = bad, bad
	before.Findings, before.Rules = from.Findings, from.Rules
	before.Guidance = map[string]report.Guidance{}
	text := output(t, false, KindPDF, Compare(bad, before, now, Options{Catalogue: catalogue(t)}))
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		if strings.ContainsFunc(line, func(r rune) bool { return !unicode.IsPrint(r) }) || strings.HasPrefix(line, "REGRESSED") {
			t.Errorf("%q", line)
		}
	}
	if !strings.Contains(text, `\x1b[31m\u202e\n`) {
		t.Error(text)
	}
}

func TestLongTextIsCut(t *testing.T) {
	var ids []string
	for i := range maxLines + 5 {
		ids = append(ids, fmt.Sprintf("id%d fail", i))
	}
	f := Compare("a.pdf", complete(passed(conformanceRule)), complete(failed(conformanceRule, ids...)), Options{Catalogue: catalogue(t)})
	if text := output(t, false, KindPDF, f); !strings.Contains(text, "\n  - and 5 more, see -format json\n") || strings.Contains(text, "[id20]") || !strings.Contains(text, "25 new conformance failures") {
		t.Error(text)
	}
	if all := output(t, true, KindPDF, f); !strings.Contains(all, `"id":"id24"`) {
		t.Error(all)
	}
}

// Without text, neither format has a quote from a document, although it was compared.
func TestNoText(t *testing.T) {
	before, now := headings("H1 Secret one | H2 Secret two | H2 Secret three | H3 Secret 4 | H1 Secret move | H2 x"), headings("H1 Secret move | H2 Secret one | H2 Secret other | H3 Secret 5 | H4 Secret new | H2 x")
	from := complete(failed(conformanceRule, "a fail", "b fail"))
	from.Findings[0].Location.Text, from.Findings[1].Location.Under = "Secret", "Secret"
	before.Findings, before.Rules = from.Findings, from.Rules
	f := Compare("a.pdf", before, now, Options{Catalogue: catalogue(t), NoText: true})
	if f.Structure.HeadingsLost == 0 || f.Structure.Compared != ComparedHeadings {
		t.Errorf("%+v", f.Structure)
	}
	for _, asJSON := range []bool{false, true} {
		if out := output(t, asJSON, KindPDF, f); strings.Contains(out, "Secret") {
			t.Error(out)
		}
	}
	if before.Structure.Outline[0].Text == "" || from.Findings[0].Location.Text == "" {
		t.Error("the reports were changed")
	}
}

func TestJSONIsOneObject(t *testing.T) {
	opts := Options{Catalogue: catalogue(t)}
	f := Compare("a.pdf", headings("H1 A | H2 B"), headings("H1 A"), opts)
	for n := range 3 {
		out := output(t, true, KindReports, []File{f, f}[:n]...)
		var got struct {
			SchemaVersion string `json:"schema_version"`
			Files         []struct{ Status Status }
			Summary       Summary
			Complete      bool
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || strings.Count(out, "\n") != 1 {
			t.Fatalf("%v: %s", err, out)
		}
		if got.SchemaVersion != SchemaVersion || len(got.Files) != n || got.Summary.Files.Regressed != n || got.Summary.HeadingsLost != n || got.Summary.Regressions != n || !got.Complete {
			t.Errorf("%+v", got)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriteError(t *testing.T) {
	f := Compare("a.pdf", complete(), complete(), Options{})
	for _, asJSON := range []bool{false, true} {
		o := NewOutput(failingWriter{}, asJSON, Head{Baseline: Set{Kind: KindDirectory}})
		if err := o.Add(f); err == nil {
			t.Error("no error for a file")
		}
		if err := o.Close(true); err == nil {
			t.Error("no error for the end")
		}
	}
}
