package report

import (
	"bytes"
	"encoding/json"
	"go/constant"
	"go/importer"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

type sarifRun struct {
	Results []struct {
		RuleID    string
		RuleIndex int
		Kind      string
		Level     string
		Message   struct{ Text string }
		Locations []struct {
			PhysicalLocation struct {
				ArtifactLocation struct {
					URI   string
					Index int
				}
				Region *struct{}
			}
			LogicalLocations []struct{ Name, FullyQualifiedName, Kind string }
		}
		PartialFingerprints map[string]string
		Properties          map[string]any
	}
	Artifacts []struct {
		Location   struct{ URI string }
		Hashes     map[string]string
		Properties map[string]any
	}
	Tool struct {
		Driver struct {
			Name, Version string
			Rules         []struct {
				ID                                      string
				ShortDescription, FullDescription, Help struct{ Text string }
				Properties                              map[string]any
			}
		}
	}
	Invocations []struct {
		ExecutionSuccessful        bool
		ExitCode                   int
		ToolExecutionNotifications []struct {
			Descriptor struct{ ID string }
			Level      string
			Message    struct{ Text string }
		}
	}
}

// writeSARIF returns the log of the files and checks what holds for every log.
func writeSARIF(t *testing.T, exit int, files ...File) (string, sarifRun) {
	t.Helper()
	var out bytes.Buffer
	log := NewSARIF(&out, "0.0.0-test", builtin(t))
	for _, f := range files {
		if err := log.Add(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(exit, exit < 3, false); err != nil {
		t.Fatal(err)
	}
	return out.String(), decodeSARIF(t, out.String())
}

func decodeSARIF(t *testing.T, text string) sarifRun {
	t.Helper()
	var log struct {
		Version string
		Runs    []sarifRun
	}
	if err := json.Unmarshal([]byte(text), &log); err != nil || log.Version != "2.1.0" || len(log.Runs) != 1 {
		t.Fatalf("not one SARIF run: %v\n%s", err, text)
	}
	run := log.Runs[0]
	for _, r := range run.Results {
		if r.Kind != "fail" && r.Level != "none" || r.Kind == "fail" && r.Level == "none" {
			t.Errorf("%s: kind %s with level %s", r.RuleID, r.Kind, r.Level)
		}
		if run.Tool.Driver.Rules[r.RuleIndex].ID != r.RuleID {
			t.Errorf("%s: ruleIndex %d names another rule", r.RuleID, r.RuleIndex)
		}
		at := r.Locations[0].PhysicalLocation
		if run.Artifacts[at.ArtifactLocation.Index].Location.URI != at.ArtifactLocation.URI || at.Region != nil {
			t.Errorf("%s: wrong place %+v", r.RuleID, at)
		}
	}
	for _, r := range run.Tool.Driver.Rules {
		if r.ShortDescription.Text == "" || r.FullDescription.Text == "" || r.Help.Text == "" {
			t.Errorf("rule %s is not described: %+v", r.ID, r)
		}
	}
	return run
}

// lines shows the results of a run without what is the same for all of them.
func (run sarifRun) lines() []string {
	var lines []string
	for _, r := range run.Results {
		lines = append(lines, strings.Join([]string{r.Kind, r.Level, r.RuleID, r.Message.Text}, " | "))
	}
	return lines
}

func (run sarifRun) notifications() []string {
	var lines []string
	for _, n := range run.Invocations[0].ToolExecutionNotifications {
		lines = append(lines, n.Level+" | "+n.Descriptor.ID+" | "+n.Message.Text)
	}
	return lines
}

// Keep a unit check for the conditions-not-checked notification when a file carries unchecked conditions.
func TestSARIFNotCheckedNotice(t *testing.T) {
	f := build(t, "a.pdf", Options{}, clean(t)...)
	f.NotChecked = []rule.Condition{{ID: "31-017", Clause: "ISO 14289-1:2014 7.21.6", Title: "Sample"}}
	_, run := writeSARIF(t, 0, f)
	want := "warning | conditions-not-checked | Not checked: 1 of the 87 conditions that software can decide have no rule yet."
	if got := run.notifications(); !slices.Contains(got, want) {
		t.Errorf("notifications %q, want %q", got, want)
	}
}

func TestSARIFFailingFile(t *testing.T) {
	f := build(t, "a.pdf", Options{Limit: 1}, failing(t)...)
	_, run := writeSARIF(t, 1, f)
	want := []string{
		`fail | error | figure-alternative-text | Figure has no alternative text. Place: page 1, /Document[1]/Figure[1], under "Sales".`,
		`fail | error | numbered-headings-do-not-skip-level | H4 follows H2. Place: page 2, /Document[1]/H4[1], text "Details".`,
		`open | none | text-maps-to-unicode | Could not be decided: A font could not be read.`,
		`fail | note | text-contrast | Advice: Contrast is 3.1:1. Place: page 2, /Document[1]/P[4], text "Prices exclude VAT".`,
		`review | none | headings-present | Question for a person: Is this paragraph a heading? Place: page 1, /Document[1]/P[2], text "Outlook".`,
	}
	if got := run.lines(); !slices.Equal(got, want) {
		t.Errorf("results:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	first := run.Results[0]
	logical := first.Locations[0].LogicalLocations
	if len(logical) != 1 || logical[0].Name != "Figure[1]" || logical[0].FullyQualifiedName != "/Document[1]/Figure[1]" || logical[0].Kind != "element" {
		t.Errorf("logical location %+v", logical)
	}
	if first.PartialFingerprints["uacheckFindingId/v1"] != f.Findings[0].ID || first.Properties["page"] != 1.0 || first.Properties["code"] != "missing" {
		t.Errorf("identity and properties: %v %v", first.PartialFingerprints, first.Properties)
	}
	figure := run.Tool.Driver.Rules[first.RuleIndex]
	if figure.Properties["clause"] != "ISO 14289-1:2014 7.3" || !reflect.DeepEqual(figure.Properties["tags"], []any{"conformance"}) ||
		figure.Properties["conditions"] == nil {
		t.Errorf("rule %+v", figure)
	}

	artifact := run.Artifacts[0]
	if artifact.Hashes["sha-256"] != f.Input.SHA256 || artifact.Properties["verdict"] != "fail" ||
		!reflect.DeepEqual(artifact.Properties["findingsTruncated"], map[string]any{"figure-alternative-text": map[string]any{"fail": 1.0}}) {
		t.Errorf("artifact %+v", artifact)
	}
	ask, _ := artifact.Properties["ask"].([]any)
	if len(ask) != 3 || !reflect.DeepEqual(ask[0], map[string]any{
		"rule_id": "content-tagged-or-artifact", "items": 44.0,
		"question": "Does the order of the tags match the order in which the content should be read?",
	}) {
		t.Errorf("ask %v", ask)
	}
	wantNotices := []string{"warning | findings-not-listed | Shortened log: 1 finding not listed because of -limit (1 fail). Without -limit all are listed.",
		"note | questions-for-a-person | 1 file has general questions for a person about the whole document. These are not results; see artifacts[].properties.ask."}
	if got := run.notifications(); !slices.Equal(got, wantNotices) {
		t.Errorf("notifications %q", got)
	}
	if i := run.Invocations[0]; !i.ExecutionSuccessful || i.ExitCode != 1 || run.Tool.Driver.Version != "0.0.0-test" {
		t.Errorf("invocation %+v", i)
	}
}

func TestSARIFUndecidedFile(t *testing.T) {
	f := build(t, "a.pdf", Options{}, result(t, "text-maps-to-unicode", rule.OutcomeUndecided, rule.Counts{},
		finding(rule.OutcomeUndecided, "font-unreadable", "A font could not be read.", rule.UnknownTarget("content-limit"))))
	_, run := writeSARIF(t, 6, f)
	want := []string{"open | none | text-maps-to-unicode | Could not be decided: A font could not be read."}
	if got := run.lines(); !slices.Equal(got, want) || run.Artifacts[0].Properties["verdict"] != "incomplete" {
		t.Errorf("verdict %v, results %q", run.Artifacts[0].Properties["verdict"], got)
	}
	if run.Results[0].Properties["idMayMove"] != true {
		t.Errorf("properties %v", run.Results[0].Properties)
	}
}

func TestSARIFUnreadableFile(t *testing.T) {
	f, err := NoResult(FileFacts{Path: "broken.pdf"}, CauseNotPDF, "The file has no complete PDF header.", Options{})
	if err != nil {
		t.Fatal(err)
	}
	text, run := writeSARIF(t, 3, f)
	want := []string{"open | none | file-readable | Could not be decided, the file was not checked: The file has no complete PDF header."}
	if got := run.lines(); !slices.Equal(got, want) {
		t.Errorf("results %q", got)
	}
	wantNotices := []string{"error | file-not-checked | Not checked: broken.pdf: The file has no complete PDF header."}
	if got := run.notifications(); !slices.Equal(got, wantNotices) || run.Invocations[0].ExecutionSuccessful {
		t.Errorf("successful %v, notifications %q", run.Invocations[0].ExecutionSuccessful, got)
	}
	if run.Artifacts[0].Properties["verdict"] != "error" || len(run.Artifacts[0].Hashes) != 0 || strings.Count(text, "\n") != 1 {
		t.Errorf("artifact %+v\n%s", run.Artifacts[0], text)
	}
}

// A run with several files, what it could not reach, and an interrupt. The order
// in which the walk met the directories does not matter.
func TestSARIFDirectory(t *testing.T) {
	broken, err := NoResult(FileFacts{Path: "set/b.pdf"}, CauseDeadline, "Too slow.", Options{})
	if err != nil {
		t.Fatal(err)
	}
	write := func(reversed bool) string {
		var out bytes.Buffer
		log := NewSARIF(&out, "0.0.0-test", builtin(t))
		for _, f := range []File{build(t, "set/a.pdf", Options{}, failing(t)...), broken, build(t, "set/c.pdf", Options{}, clean(t)...)} {
			if err := log.Add(f); err != nil {
				t.Fatal(err)
			}
		}
		notices := []func(){
			func() { log.LinkNotFollowed("set/link") },
			func() { log.UnreadableDirectory("set/locked", "permission denied") },
		}
		if reversed {
			slices.Reverse(notices)
		}
		for _, notice := range notices {
			notice()
		}
		if err := log.Close(5, false, true); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	text := write(false)
	if again := write(true); again != text {
		t.Errorf("not the same log:\n%s\n%s", text, again)
	}
	run := decodeSARIF(t, text)
	var files []string
	for _, a := range run.Artifacts {
		files = append(files, a.Location.URI+" "+a.Properties["verdict"].(string))
	}
	if want := []string{"set/a.pdf fail", "set/b.pdf error", "set/c.pdf no_failures_found"}; !slices.Equal(files, want) {
		t.Errorf("artifacts %q", files)
	}
	want := []string{
		"error | file-not-checked | Not checked: set/b.pdf: Too slow.",
		"warning | link-not-followed | Link to a directory, not followed: set/link",
		"error | directory-not-read | Directory could not be read, its files were not checked: set/locked: permission denied",
		"error | run-interrupted | The run was interrupted and is not complete.",
		"note | questions-for-a-person | 2 files have general questions for a person about the whole document. These are not results; see artifacts[].properties.ask.",
	}
	if got := run.notifications(); !slices.Equal(got, want) {
		t.Errorf("notifications:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A file that only leaves questions has no result, and the log still says that
// something is left to do.
func TestSARIFQuestionsOnly(t *testing.T) {
	_, run := writeSARIF(t, 0, build(t, "a.pdf", Options{}, clean(t)...))
	want := []string{"note | questions-for-a-person | 1 file has general questions for a person about the whole document. These are not results; see artifacts[].properties.ask."}
	if got := run.notifications(); len(run.Results) != 0 || len(run.Tool.Driver.Rules) != 0 || !slices.Equal(got, want) {
		t.Errorf("results %q, notifications %q", run.lines(), got)
	}
	if run.Artifacts[0].Properties["ask"] == nil {
		t.Errorf("artifact %+v", run.Artifacts[0])
	}
}

// A notification about a directory names it by its URI, and not at all when it
// has none.
func TestSARIFDirectoryNotificationURI(t *testing.T) {
	var out bytes.Buffer
	log := NewSARIF(&out, "0.0.0-test", builtin(t))
	log.LinkNotFollowed("set/a link#1")
	log.UnreadableDirectory("no-such/../locked", "permission denied")
	if err := log.Close(3, false, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	want := `"locations":[{"physicalLocation":{"artifactLocation":{"uri":"set/a%20link%231"}}}]`
	if !strings.Contains(text, want) || strings.Count(text, `"locations"`) != 1 {
		t.Errorf("want %s once and no other location in\n%s", want, text)
	}
}

// Without a file the log is still complete, with empty lists and not null.
func TestSARIFWithoutFiles(t *testing.T) {
	text, run := writeSARIF(t, 0)
	for _, want := range []string{`"results":[]`, `"artifacts":[]`, `"rules":[]`, `"toolExecutionNotifications":[]`} {
		if !strings.Contains(text, want) {
			t.Errorf("no %s in %s", want, text)
		}
	}
	if len(run.Results) != 0 {
		t.Errorf("results %v", run.Results)
	}
}

// What every outcome is for both categories. A new outcome breaks this test
// instead of vanishing from the log.
func TestSARIFKnowsEveryOutcome(t *testing.T) {
	type mapping struct{ kind, level, prefix string }
	const open, stopped, question = "Could not be decided: ", "Could not be decided, the check stopped with an error: ", "Question for a person: "
	want := map[rule.Outcome]map[rule.Category]mapping{
		rule.OutcomeFail: {
			rule.Conformance: {"fail", "error", ""},
			rule.Quality:     {"fail", "warning", "Advice: "},
		},
		rule.OutcomeWarn: {
			rule.Conformance: {"fail", "warning", "Warning: "},
			rule.Quality:     {"fail", "note", "Advice: "},
		},
		rule.OutcomeUndecided: {
			rule.Conformance: {"open", "none", open},
			rule.Quality:     {"open", "none", open},
		},
		rule.OutcomeError: {
			rule.Conformance: {"open", "none", stopped},
			rule.Quality:     {"open", "none", stopped},
		},
		rule.OutcomeReview: {
			rule.Conformance: {"review", "none", question},
			rule.Quality:     {"review", "none", question},
		},
		// No finding has these two, so they have no result.
		rule.OutcomePass:          nil,
		rule.OutcomeNotApplicable: nil,
	}
	// The constants as the compiler sees them, however they are declared.
	pkg, err := importer.ForCompiler(token.NewFileSet(), "source", nil).Import("ua1.dev/uacheck/internal/rule")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, name := range pkg.Scope().Names() {
		c, ok := pkg.Scope().Lookup(name).(*types.Const)
		if !ok || c.Type() != pkg.Scope().Lookup("Outcome").Type() {
			continue
		}
		found++
		if _, ok := want[rule.Outcome(constant.StringVal(c.Val()))]; !ok {
			t.Errorf("%s has no mapping in this test", name)
		}
	}
	if found != len(want) {
		t.Errorf("%d outcomes, %d in this test", found, len(want))
	}
	for outcome, categories := range want {
		for _, category := range []rule.Category{rule.Conformance, rule.Quality} {
			kind, level, prefix, ok := sarifKind(outcome, category)
			if got := (mapping{kind, level, prefix}); got != categories[category] || ok != (categories != nil) {
				t.Errorf("%s of a %s rule: %+v", outcome, category, got)
			}
		}
	}
	f := build(t, "a.pdf", Options{}, failing(t)...)
	f.Findings[0].Outcome = "new"
	if err := NewSARIF(&bytes.Buffer{}, "", builtin(t)).Add(f); err == nil {
		t.Error("an unknown outcome was passed over")
	}
}

func TestSARIFURI(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(filepath.Join(proj, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(proj)
	for path, want := range map[string]string{
		"a.pdf":                   "a.pdf",
		"./set//a.pdf":            "set/a.pdf",
		"../proj/a.pdf":           "a.pdf", // ".." leads back into the working directory.
		"../proj//b.pdf":          "b.pdf", // A second "/" does not make it absolute.
		"sub/..//a.pdf":           "a.pdf",
		"sub/..//":                "./",
		"no-such/../a.pdf":        "", // It could name another file.
		"a b/100%/#1?.pdf":        "a%20b/100%25/%231%3F.pdf",
		"c:d.pdf":                 "c%3Ad.pdf",
		"blå.pdf":                 "bl%C3%A5.pdf",
		"line\nbreak\x1b.pdf":     "line%0Abreak%1B.pdf",
		"not\xff\xfeutf8.pdf":     "not%FF%FEutf8.pdf",
		`back\slash.pdf`:          "back%5Cslash.pdf",
		"/srv/a b.pdf":            "file:///srv/a%20b.pdf",
		"//srv/./a.pdf":           "file:///srv/a.pdf",
		"/no/such/dir/../any.pdf": "",
		".":                       "./",
	} {
		if filepath.Separator != '/' {
			t.Skip("the paths are those of Unix")
		}
		if got := sarifURI(path); got != want {
			t.Errorf("%q: %s, want %s", path, got, want)
		}
	}
}

// Braces are not placeholders, and document text makes no link.
func TestSARIFText(t *testing.T) {
	f := build(t, "a.pdf", Options{}, result(t, "figure-alternative-text", rule.OutcomeFail, rule.Counts{Failed: 1},
		finding(rule.OutcomeFail, "missing", "Figure has no alternative text.", place{
			On: rule.OnElement, Page: 1, StructPath: "/Document[1]/Figure[1]", Text: "{0} [here](http://x)\x1b", ElementID: "{id}",
		})))
	_, run := writeSARIF(t, 1, f)
	want := `Figure has no alternative text. Place: page 1, /Document[1]/Figure[1], ID {{id}}, text "{{0}} [here\](http://x)\x1b".`
	if got := run.Results[0].Message.Text; got != want {
		t.Errorf("message %s\nwant %s", got, want)
	}
}

// Every "](" ends up with an odd number of backslashes before the bracket, so
// that the bracket is escaped and each backslash of the text is too.
func TestSARIFBackslashes(t *testing.T) {
	for text, want := range map[string]string{
		`[a](1)`:        `[a\](1)`,
		`[a\](1)`:       `[a\\\](1)`,
		`[a\\](1)`:      `[a\\\\\](1)`,
		`[a\\\](1)`:     `[a\\\\\\\](1)`,
		`](](`:          `\](\](`,
		`a\b \x1b \[c]`: `a\b \x1b \[c]`,
	} {
		if got := sarifText(text)["text"]; got != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
	}
}
