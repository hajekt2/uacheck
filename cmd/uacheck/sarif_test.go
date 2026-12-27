package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

type sarifLog struct {
	Runs []struct {
		Results []struct {
			RuleID    string
			Kind      string
			Locations []struct {
				PhysicalLocation struct{ ArtifactLocation struct{ URI string } }
			}
		}
		Artifacts []struct {
			Location   struct{ URI string }
			Properties struct{ Ask []report.Question }
		}
		Invocations []struct {
			ExecutionSuccessful        bool
			ExitCode                   int
			ToolExecutionNotifications []struct{ Descriptor struct{ ID string } }
		}
	}
}

func decodeSARIF(t *testing.T, out string) sarifLog {
	t.Helper()
	var log sarifLog
	if err := json.Unmarshal([]byte(out), &log); err != nil || len(log.Runs) != 1 || len(log.Runs[0].Invocations) != 1 {
		t.Fatalf("not one SARIF run: %v\n%s", err, out)
	}
	return log
}

// One log for a directory with a broken file and links, the same for any number
// of jobs, with a result for each finding of the reports of jsonl and their
// questions beside them.
func TestSARIFOfDirectory(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	writePDF(t, dir, "clean.pdf", cleanPDF())
	writePDF(t, dir, "nested/failing.pdf", failingPDF())
	writePDF(t, dir, "broken.pdf", []byte("not a PDF"))
	if err := os.Symlink(t.TempDir(), dir+"/linked"); err != nil {
		t.Skip("no symbolic links:", err)
	}
	code, out, log := check("-format", "sarif", dir)
	if code != ExitUnreadable || !strings.Contains(log, "not followed") {
		t.Fatalf("exit %d, stderr %q", code, log)
	}
	for _, jobs := range []string{"2", "64"} {
		if _, again, _ := check("-format", "sarif", "-jobs", jobs, dir); again != out {
			t.Errorf("%s jobs give another log:\n%s\n%s", jobs, out, again)
		}
	}
	run := decodeSARIF(t, out).Runs[0]
	if i := run.Invocations[0]; i.ExecutionSuccessful || i.ExitCode != ExitUnreadable {
		t.Errorf("invocation %+v", i)
	}
	var notices []string
	for _, n := range run.Invocations[0].ToolExecutionNotifications {
		notices = append(notices, n.Descriptor.ID)
	}
	if want := []string{"file-not-checked", "link-not-followed", "questions-for-a-person"}; !slices.Equal(notices, want) {
		t.Errorf("notifications %q", notices)
	}
	var want, got []string
	questions, asked := 0, 0
	for _, a := range run.Artifacts {
		asked += len(a.Properties.Ask)
	}
	_, lines, _ := check("-format", "jsonl", dir)
	for path, f := range reportsByPath(t, lines) {
		for _, finding := range f.Findings {
			want = append(want, path+" "+finding.RuleID)
		}
		questions += len(f.Ask)
	}
	for _, r := range run.Results {
		// The temporary directory has no character that a URI escapes.
		got = append(got, strings.TrimPrefix(r.Locations[0].PhysicalLocation.ArtifactLocation.URI, "file://")+" "+r.RuleID)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("results %q\nwant %q", got, want)
	}
	if questions == 0 || asked != questions {
		t.Errorf("%d questions beside the results, want %d", asked, questions)
	}
}

// uacheck did its work when it checked the file, whatever it found.
func TestSARIFExecution(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	clean := writePDF(t, dir, "clean.pdf", cleanPDF())
	failing := writePDF(t, dir, "failing.pdf", failingPDF())
	incomplete := writePDF(t, dir, "incomplete.pdf", incompletePDF())
	broken := writePDF(t, dir, "broken.pdf", []byte("not a PDF"))
	for _, tt := range []struct {
		args       []string
		exit       int
		successful bool
	}{
		{[]string{clean}, ExitOK, true},
		{[]string{failing}, ExitFindings, true},
		{[]string{incomplete}, ExitIncomplete, true},
		{[]string{"-allow-incomplete", incomplete}, ExitOK, true},
		{[]string{broken}, ExitUnreadable, false},
	} {
		code, out, _ := check(append([]string{"-format", "sarif"}, tt.args...)...)
		i := decodeSARIF(t, out).Runs[0].Invocations[0]
		if code != tt.exit || i.ExitCode != tt.exit || i.ExecutionSuccessful != tt.successful {
			t.Errorf("%v: exit %d, invocation %+v", tt.args, code, i)
		}
	}
	// As in the other formats, a directory without a PDF is a mistake and no report.
	if code, out, _ := check("-format", "sarif", t.TempDir()); code != ExitUsage || out != "" {
		t.Errorf("empty directory: exit %d\n%s", code, out)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A slow first file holds back a SARIF log. Only so many files are started then,
// so that their reports do not pile up, and a failing output ends the wait.
func TestSARIFBoundsWaitingFiles(t *testing.T) {
	needsSafeInput(t)
	const files, jobs, places = 21, 2, 2 * waitingPerJob
	dir := t.TempDir()
	writePDF(t, dir, "a/held.pdf", cleanPDF()) // Its worker takes 2 seconds.
	for i := range files - 1 {
		writePDF(t, dir, fmt.Sprintf("b/%02d.pdf", i), cleanPDF())
	}
	for _, tt := range []struct{ accepts, exit, atMost int }{
		{files + 1, ExitOK, files},
		{0, ExitInternal, places},
		{1, ExitInternal, places + 1}, // One file was written and freed its place.
	} {
		var started atomic.Int32
		writes, atFirstWrite := 0, 0
		out := writerFunc(func(p []byte) (int, error) {
			if writes++; writes == 1 {
				atFirstWrite = int(started.Load())
			}
			if writes > tt.accepts {
				return 0, errors.New("disk full")
			}
			return len(p), nil
		})
		var log bytes.Buffer
		code := runCheck([]string{"-format", "sarif", "-jobs", fmt.Sprint(jobs), dir}, out, &log, func(path string) (string, []string, error) {
			started.Add(1)
			return testInvocation(path)
		})
		if code != tt.exit || atFirstWrite > places || int(started.Load()) > tt.atMost || code == ExitOK && int(started.Load()) != files {
			t.Errorf("%d writes accepted: exit %d, %d files started before the first write and %d in all, stderr %q",
				tt.accepts, code, atFirstWrite, started.Load(), log.String())
		}
	}
}

// A log has every finding (SARIF 2.1.0, 3.14.23), unless the user gives -limit.
func TestSARIFLimit(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	source := writePDF(t, dir, "a.pdf", cleanPDF())
	var out bytes.Buffer
	if code := runCheckWorker(source, &out, io.Discard); code != ExitOK {
		t.Fatal(code)
	}
	saved, err := decodeAnswer(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	const figure = "figure-alternative-text"
	for i, r := range saved.Results {
		if r.RuleID != figure {
			continue
		}
		r.Outcome, r.Counts = rule.OutcomeFail, rule.Counts{Failed: 7}
		for n := range 7 {
			r.Findings = append(r.Findings, rule.Finding{ID: fmt.Sprintf("%012d", n), RuleID: figure, Outcome: rule.OutcomeFail,
				Code: "missing", Message: "Figure has no alternative text.", Location: rule.Location{On: rule.OnDocument}})
		}
		saved.Results[i] = r
	}
	out.Reset()
	if err := report.WriteJSON(&out, saved); err != nil {
		t.Fatal(err)
	}
	answer := writePDF(t, t.TempDir(), "saved.answer", out.Bytes())
	invocation := func(string) (string, []string, error) { return testInvocation(answer) }
	for _, tt := range []struct {
		args []string
		want int
	}{
		{[]string{"-format", "sarif", source}, 7},
		{[]string{source, "-format", "sarif"}, 7},
		{[]string{"-format", "sarif", dir}, 7},
		{[]string{"-format", "sarif", "-limit", "5", source}, 5},
		{[]string{"-format", "sarif", dir, "-limit", "2"}, 2},
		{[]string{"-format", "sarif", "-limit", "0", source}, 7},
		{[]string{"-format", "json", source}, 5},
	} {
		var stdout, log bytes.Buffer
		runCheck(tt.args, &stdout, &log, invocation)
		got, noted := 0, false
		if slices.Contains(tt.args, "json") {
			for _, f := range decodeReport(t, stdout.String()).Findings {
				if f.RuleID == figure {
					got++
				}
			}
		} else {
			run := decodeSARIF(t, stdout.String()).Runs[0]
			for _, r := range run.Results {
				if r.RuleID == figure {
					got++
				}
			}
			for _, n := range run.Invocations[0].ToolExecutionNotifications {
				noted = noted || n.Descriptor.ID == "findings-not-listed"
			}
		}
		if got != tt.want || noted != (tt.want < 7 && !slices.Contains(tt.args, "json")) {
			t.Errorf("%q: %d findings, noted %v, stderr %q", tt.args, got, noted, log.String())
		}
	}
}

// ".." after a link leads elsewhere than a reader of the URI would think, for a
// file and for a directory.
func TestSARIFPathThroughLink(t *testing.T) {
	needsSafeInput(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writePDF(t, base, "names/sub/notes.txt", nil)
	writePDF(t, base, "names/test.pdf", failingPDF())
	writePDF(t, base, "test.pdf", cleanPDF()) // What "l/../test.pdf" would name as a URI.
	writePDF(t, base, "proj/b.pdf", cleanPDF())
	for link, target := range map[string]string{"l": "names/sub", "here": "."} {
		if err := os.Symlink(target, filepath.Join(base, link)); err != nil {
			t.Skip("no symbolic links:", err)
		}
	}
	for _, tt := range []struct{ from, path, want string }{
		{".", "l/../test.pdf", "names/test.pdf"},
		{".", "l/..", "names/test.pdf"},
		{"here", "l/../test.pdf", "names/test.pdf"}, // The working directory is named through a link.
		{"l", "../test.pdf", "file://" + base + "/names/test.pdf"},
		{"l", "..", "file://" + base + "/names/test.pdf"},
		{"proj", "../proj//b.pdf", "b.pdf"}, // A file and a directory with a second "/".
		{"proj", "../proj//", "b.pdf"},
	} {
		t.Chdir(filepath.Join(base, tt.from))
		_, out, log := check("-format", "sarif", tt.path)
		var uris []string
		for _, a := range decodeSARIF(t, out).Runs[0].Artifacts {
			uris = append(uris, a.Location.URI)
		}
		if !slices.Equal(uris, []string{tt.want}) || log != "" {
			t.Errorf("%s from %s: %q, want %s, stderr %q", tt.path, tt.from, uris, tt.want, log)
		}
	}
}

// Without "absent" the file system cannot follow "..", but a reader of a URI can,
// and would arrive at target.pdf. The log names no file then, only the path.
func TestSARIFUnresolvedPath(t *testing.T) {
	needsSafeInput(t)
	base := t.TempDir()
	writePDF(t, base, "target.pdf", cleanPDF())
	t.Chdir(base)
	for _, path := range []string{"absent/../target.pdf", base + "/absent/../target.pdf"} {
		code, out, _ := check("-format", "sarif", path)
		var log struct {
			Runs []struct {
				Results []struct {
					Message   struct{ Text string }
					Locations []any
				}
				Artifacts []struct {
					Location struct {
						URI         *string
						Index       *int
						Description struct{ Text string }
					}
				}
				Invocations []struct {
					ToolExecutionNotifications []struct {
						Message   struct{ Text string }
						Locations []any
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(out), &log); err != nil || code != ExitUnreadable {
			t.Fatal(code, err, out)
		}
		run := log.Runs[0]
		at := run.Artifacts[0].Location
		if at.URI != nil || at.Index == nil || *at.Index != 0 || at.Description.Text != path || strings.Contains(out, `"uri"`) {
			t.Errorf("%s: a URI in\n%s", path, out)
		}
		notice := run.Invocations[0].ToolExecutionNotifications[0]
		if !strings.Contains(run.Results[0].Message.Text, path) || !strings.Contains(notice.Message.Text, path) {
			t.Errorf("%s: the path is not in the messages %q and %q", path, run.Results[0].Message.Text, notice.Message.Text)
		}
	}
}
