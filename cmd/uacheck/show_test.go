package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

func show(args ...string) (code int, stdout, stderr string) {
	var out, log bytes.Buffer
	code = runShow(args, &out, &log, testInvocation)
	return code, out.String(), log.String()
}

func decodeShown(t *testing.T, line string) report.Shown {
	t.Helper()
	var s report.Shown
	if err := json.Unmarshal([]byte(line), &s); err != nil || s.SchemaVersion != report.FindingSchemaVersion || strings.Count(line, "\n") != 1 {
		t.Fatalf("not one line with an answer: %v\n%s", err, line)
	}
	return s
}

// A finding is asked for before and after the repair, with each exit code.
func TestShowCommand(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	path := writePDF(t, dir, "a.pdf", failingPDF())
	_, out, _ := check("-format", "json", path)
	old := decodeReport(t, out).Findings[0]
	code, out, log := show(path, old.ID, "-format", "json")
	if s := decodeShown(t, out); code != ExitFindings || !s.Found || s.Finding.RuleID != "document-marked-tagged" || s.Input.Path != path || s.Input.SHA256 == "" || log != "" {
		t.Errorf("before: exit %d, stderr %q\n%s", code, log, out)
	}
	for _, id := range []string{old.ID, old.ID[:11]} {
		code, out, log := show("-rule", "note-id", path, id)
		if want := "uacheck show: finding " + old.ID + " is in this file, but belongs to rule document-marked-tagged\n"; code != ExitUsage || out != "" || log != want {
			t.Errorf("wrong rule: exit %d, stderr %q\n%s", code, log, out)
		}
	}
	for _, tt := range []struct {
		name    string
		data    []byte
		code    int
		verdict rule.Verdict
		rule    string // Its ID, outcome and part of the message.
		outcome rule.Outcome
		message string
	}{
		{"a.pdf", cleanPDF(), ExitOK, rule.VerdictNoFailuresFound, "document-marked-tagged", rule.OutcomePass, "does not prove a repair"},
		{"a.pdf", incompletePDF(), ExitIncomplete, rule.VerdictIncomplete, "document-marked-tagged", rule.OutcomePass, "does not prove a repair"},
		{"a.pdf", []byte("text"), ExitUnreadable, report.VerdictError, "file-readable", rule.OutcomeError, "nothing is known about this finding. The file has no complete PDF header."},
		{"stalls.pdf", nil, ExitTimeout, report.VerdictError, "check-finished", rule.OutcomeError, "time limit of 2s"},
		{"crashes.pdf", nil, ExitInternal, report.VerdictError, "check-finished", rule.OutcomeError, "stopped before it was done"},
	} {
		path := writePDF(t, dir, tt.name, tt.data)
		args := []string{"-rule", old.RuleID, path, old.ID}
		if tt.name == "stalls.pdf" {
			args = append(args, "-timeout", "2s")
		}
		code, out, log := show(append(args, "-format", "json")...)
		s := decodeShown(t, out)
		if code != tt.code || s.Found || s.Verdict != tt.verdict || s.Rule == nil || s.Rule.RuleID != tt.rule || s.Rule.Outcome != tt.outcome || !strings.Contains(s.Message, tt.message) {
			t.Errorf("%s: exit %d\n%s", tt.name, code, out)
		}
		if tt.code != ExitInternal && log != "" || tt.code == ExitInternal && !strings.HasPrefix(log, "uacheck show: "+path+": worker failed") {
			t.Errorf("%s: stderr %q", tt.name, log)
		}
		if code, out, _ := show(args...); code != tt.code || !strings.Contains(out, "\nNOT FOUND: "+old.ID+"\n") {
			t.Errorf("%s: exit %d\n%s", tt.name, code, out)
		}
	}
}

// The start of an ID that two findings have is an error that names both.
func TestShowAmbiguousID(t *testing.T) {
	needsSafeInput(t)
	path := writePDF(t, t.TempDir(), "a.pdf", incompletePDF())
	var out, log bytes.Buffer
	if code := runCheckWorker(path, &out, io.Discard); code != ExitOK {
		t.Fatal(code)
	}
	saved, err := decodeAnswer(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range saved.Results {
		if len(r.Findings) > 0 && len(names) < 2 {
			r.Findings[0].ID = []string{"abc000000001", "abc000000002"}[len(names)]
			names = append(names, r.RuleID)
		}
	}
	out.Reset()
	if err := report.WriteJSON(&out, saved); err != nil {
		t.Fatal(err)
	}
	answer := writePDF(t, t.TempDir(), "saved.answer", out.Bytes())
	invocation := func(string) (string, []string, error) { return testInvocation(answer) }
	out.Reset()
	code := runShow([]string{path, "abc"}, &out, &log, invocation)
	lines := strings.Split(log.String(), "\n")
	if code != ExitUsage || out.Len() > 0 || len(names) != 2 || len(lines) != 4 || lines[0] != "uacheck show: 2 findings have an ID that starts with abc, give more of it" ||
		!strings.HasPrefix(lines[1], names[0]+": ") || !strings.HasSuffix(lines[1], "[abc000000001]") ||
		!strings.HasPrefix(lines[2], names[1]+": ") || !strings.HasSuffix(lines[2], "[abc000000002]") {
		t.Errorf("exit %d, %v\n%s%s", code, names, out.String(), log.String())
	}
	log.Reset()
	if code := runShow([]string{path, "abc000000002"}, &out, &log, invocation); code != ExitIncomplete || !strings.Contains(out.String(), "["+names[1]+"]") {
		t.Errorf("the whole ID: exit %d\n%s%s", code, out.String(), log.String())
	}
}

// command is what a text tells the reader to run.
var command = regexp.MustCompile(`\buacheck (check|diff|show|inspect|explain|rules|structure|schema|version)\b( ('([^']|'\\'')*'|\$'[^']*'|[^ '$\n]+)+)*`)

// pasted returns a function that runs a line in the named shell, in the directory dir
// and with the built program as uacheck.
func pasted(t *testing.T, name, dir string) func(line string) (code int, stdout, stderr string) {
	t.Helper()
	needsSafeInput(t)
	shell, err := exec.LookPath(name)
	if err != nil {
		t.Skip("no " + name)
	}
	path := "PATH=" + filepath.Dir(buildValidationCLI(t)) + ":" + os.Getenv("PATH")
	return func(line string) (int, string, string) {
		var out, log bytes.Buffer
		cmd := exec.CommandContext(t.Context(), shell, "-c", line)
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, append(os.Environ(), path), &out, &log
		if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
			t.Fatal(err)
		}
		return cmd.ProcessState.ExitCode(), out.String(), log.String()
	}
}

// Every command that a text report names works when it is pasted into a shell,
// whatever the name of the file.
func TestCommandsInReportWork(t *testing.T) {
	dir := t.TempDir()
	bash, sh := pasted(t, "bash", dir), pasted(t, "sh", dir)
	data := incompletePDF()
	names := []string{"plain.pdf", "two  spaces.pdf", "it's \"$HOME\" `id` \\ !x.pdf", "-dash.pdf", "=x~*?.pdf", "š.pdf"}
	needBash := []string{"tab\there š\u00a0'\\.pdf", "line\n\nbreak.pdf", "byte\xff.pdf"}
	names = append(names, needBash...)
	for _, name := range names {
		writePDF(t, dir, name, data)
	}
	invocation := func(path string) (string, []string, error) {
		return buildValidationCLI(t), []string{checkWorkerArg, path}, nil
	}
	t.Chdir(dir)
	for _, name := range names {
		run, note := sh, ": uacheck show "
		if slices.Contains(needBash, name) {
			run, note = bash, " (paste into bash or zsh): uacheck show "
		}
		for _, flags := range []string{"", "-no-text -timeout 90s"} {
			var out, log bytes.Buffer
			if code := runCheck(append(strings.Fields(flags), "--", name), &out, &log, invocation); code != ExitIncomplete {
				t.Fatalf("%q: exit %d, stderr %q", name, code, log.String())
			}
			named := command.FindAllString(out.String(), -1)
			if len(named) != 2 || !strings.Contains(out.String(), "evidence"+note) {
				t.Fatalf("%q: the text names %q\n%s", name, named, out.String())
			}
			if flags != "" && !strings.HasPrefix(named[0], "uacheck show -no-text -timeout 1m30s ") {
				t.Errorf("the flags are missing: %s", named[0])
			}
			code, text, problem := run(named[0])
			if code != ExitIncomplete || problem != "" || strings.Contains(text, "NOT FOUND") || !strings.Contains(text, "\n    Meaning: ") {
				t.Errorf("%s: exit %d, stderr %q\n%s", named[0], code, problem, text)
			}
			if code, text, problem := run(named[1]); code != ExitOK || problem != "" || !strings.Contains(text, "\nMeaning: ") {
				t.Errorf("%s: exit %d, stderr %q\n%s", named[1], code, problem, text)
			}
		}
	}

	// The rule about descriptions of annotations has two findings here, so a limit
	// of one hides a finding. An element too deep for its path to be written, with
	// a description but no language, gives a failure without a place, so the check
	// of the evidence that -no-text leaves out covers one too.
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	long := strings.Repeat("a", 127)
	deep := "<< /S /Span /Lang () /Alt (x) >>"
	for range 10 {
		deep = "<< /S /" + long + " /K " + deep + " >>"
	}
	objects[4] = strings.Replace(objects[4], "/RoleMap << ", "/RoleMap << /"+long+" /Sect ", 1)
	objects[4] = strings.Replace(objects[4], "/K 6 0 R", "/K ["+deep+" 6 0 R]", 1)
	objects[2] = strings.Replace(objects[2], " /StructParents 0", " /StructParents 0 /Annots [17 0 R 18 0 R 19 0 R]", 1)
	const at = "<< /Type /Annot /Rect [10 10 20 20] /P 3 0 R "
	hiding := writePDF(t, dir, "hiding/two findings.pdf", pdftest.SerializeWithInfo(append(objects, at+"/Subtype /Link /Contents () >>", at+"/Subtype /Highlight >>", at+"/Subtype /Text /Contents (note) >>"), 14))
	for _, flags := range []string{"", "-no-text "} {
		code, text, _ := sh("uacheck check -limit 1 " + flags + "'hiding/two findings.pdf'")
		named := command.FindAllString(text, -1)
		if code != ExitFindings || len(named) != 3 || !strings.Contains(text, "Shortened report: ") {
			t.Fatalf("exit %d, %q\n%s", code, named, text)
		}
		if code, text, problem := sh(named[2]); code != ExitFindings || problem != "" || strings.Contains(text, "Shortened report: ") || strings.Contains(text, "All findings") {
			t.Errorf("%s: exit %d, stderr %q\n%s", named[2], code, problem, text)
		}
		// The first finding has a place, which the flag keeps. One without a place has
		// only the evidence that the flag leaves out.
		noPlace := regexp.MustCompile(`place not known.*\[([0-9a-f]{12})\]`).FindStringSubmatch(text)
		if noPlace == nil {
			t.Fatalf("every finding has a place:\n%s", text)
		}
		show := named[0][:strings.LastIndex(named[0], " ")+1] + noPlace[1]
		for _, line := range []string{named[0], show} {
			if _, text, _ := sh(line); strings.Contains(text, "Evidence:") != (flags == "" || line != show) || strings.Contains(text, "NOT FOUND") {
				t.Errorf("%s:\n%s", line, text)
			}
		}
	}
	if err := os.RemoveAll(filepath.Dir(hiding)); err != nil {
		t.Fatal(err)
	}

	// The command after a directory exits as the run did for that file.
	writePDF(t, dir, "advice/clean.pdf", cleanPDF())
	for _, tt := range []struct {
		args, want string
		code       int
	}{
		{"-no-text .", "uacheck check -no-text ./-dash.pdf", ExitIncomplete},
		{"-allow-incomplete .", "uacheck check -allow-incomplete ./-dash.pdf", ExitOK},
		{"-fail-on quality -allow-incomplete -timeout 90s .", "uacheck check -timeout 1m30s -fail-on quality -allow-incomplete ./-dash.pdf", ExitFindings},
		{"-fail-on quality advice", "uacheck check -fail-on quality advice/clean.pdf", ExitFindings},
		{"advice", "", ExitOK},
	} {
		code, text, _ := sh("uacheck check " + tt.args)
		if named := strings.Join(command.FindAllString(text, -1), "\n"); code != tt.code || named != tt.want {
			t.Errorf("%s: exit %d, %q\n%s", tt.args, code, named, text)
		}
		if tt.want == "" {
			continue
		}
		if code, text, problem := sh(tt.want); code != tt.code || problem != "" || strings.Contains(text, "NOT CHECKED") {
			t.Errorf("%s: exit %d, stderr %q\n%s", tt.want, code, problem, text)
		}
	}
}

// The help names a command by its full form or in the list of commands.
func TestCommandsInHelpWork(t *testing.T) {
	dir := t.TempDir()
	run := pasted(t, "sh", dir)
	writePDF(t, dir, "plain.pdf", incompletePDF())
	_, listed, _ := strings.Cut(help, "\nCOMMANDS\n")
	listed, _, _ = strings.Cut(listed, "\n\n")
	lines := command.FindAllString(help, -1)
	for line := range strings.Lines(listed) {
		usage, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
		lines = append(lines, "uacheck "+strings.ReplaceAll(usage, "|DIR", ""))
	}
	if len(lines) < 13 {
		t.Errorf("the help names only %q", lines)
	}
	_, out, _ := run("uacheck check -format json plain.pdf")
	finding := decodeReport(t, out).Findings[0]
	for _, name := range []string{"old", "new"} {
		writePDF(t, dir, name+".pdf", cleanPDF())
		writePDF(t, dir, name+".jsonl", []byte(out))
	}
	fill := strings.NewReplacer("OLD", "old.pdf", "NEW", "new.pdf", "FILE.pdf", "plain.pdf", " ID", " "+finding.ID, "RULE", finding.RuleID)
	for _, line := range lines {
		line = fill.Replace(line)
		code, text, problem := run(line)
		want := ExitOK
		if strings.Contains(line, "plain.pdf") && !strings.Contains(line, "structure") && line != "uacheck inspect plain.pdf" {
			want = ExitIncomplete
		}
		if code != want || problem != "" || text == "" || strings.Contains(text, "NOT FOUND") {
			t.Errorf("%s: exit %d, stderr %q\n%s", line, code, problem, text)
		}
		if strings.Contains(line, "-limit 0") && !decodeReport(t, text).UsableAsBaseline {
			t.Errorf("%s: not usable as a baseline", line)
		}
	}
}

// Nothing that a command writes has an internal identifier or reason, such as
// XY1-0abc or some_reason_unknown, an unexpected abbreviation, or a path of this
// computer that the reader did not give.
func TestNoOldNamesOrPrivatePaths(t *testing.T) {
	needsSafeInput(t)
	oldName := regexp.MustCompile(`\b[A-Z]+[0-9]+-(0x)?[0-9a-f]{2,}|\b0x0[0-9a-f]{7}\b|\b[a-z0-9_]+_(unknown|no_result|assessed)\b|\bev_[0-9a-f]{6}`)
	abbreviation := regexp.MustCompile(`\b[A-Z]{3}\b`)
	known := []string{"ISO", "PDF", "XMP", "TOC", "XFA", "XML", "XYZ", "CID", "UTF", "DIR", "HOW", "ALL", "FOR", "NOT", "YET", "EOF", "OLD", "NEW", "AND", "ARE", "BUT"}
	dir := t.TempDir()
	source, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	inspect := func(code int, out, log string, args ...string) {
		t.Helper()
		if code == ExitUsage || out == "" {
			t.Errorf("%q: exit %d, stderr %q", args, code, log)
		}
		text := strings.ReplaceAll(out+log, dir, "")
		text = strings.ReplaceAll(text, "KSCms-UHC-H", "") // the CMap of incomplete.pdf
		if found := oldName.FindString(text); found != "" {
			t.Errorf("%q: the output has %q", args, found)
		}
		for _, path := range []string{filepath.Dir(filepath.Dir(source)), home, os.TempDir()} {
			if path != "/" && strings.Contains(text, path) {
				t.Errorf("%q: the output has the path %s\n%s", args, path, text)
			}
		}
		for _, found := range abbreviation.FindAllString(text, -1) {
			if !slices.Contains(known, found) {
				t.Errorf("%q: the output has %q", args, found)
			}
		}
	}
	formats := []string{formatText, formatJSON}
	for name, data := range map[string][]byte{
		"clean.pdf": cleanPDF(), "failing.pdf": failingPDF(), "incomplete.pdf": incompletePDF(), "form.pdf": pdftest.Form(false),
		"text.pdf": []byte("text"), "cut.pdf": failingPDF()[:300], "crashes.pdf": nil,
	} {
		path := writePDF(t, dir, name, data)
		_, out, _ := check("-format", "json", path)
		first := decodeReport(t, out).Findings[0]
		for _, format := range formats {
			args := []string{"-format", format, "-rules", "-limit", "0", path}
			code, out, log := check(args...)
			inspect(code, out, log, args...)
			for _, id := range []string{first.ID, "000000000000"} {
				args := []string{"-format", format, "-rule", first.RuleID, path, id}
				code, out, log := show(args...)
				inspect(code, out, log, args...)
			}
			if code, _, _ := look(path); code == ExitOK {
				for _, args := range [][]string{{"-finding", first.ID}, {"-view", "tree"}, {"-view", "reading-order"}, {"-view", "fonts"}} {
					args = append(args, "-format", format, path)
					code, out, log := look(args...)
					inspect(code, out, log, args...)
				}
			}
		}
	}
	for _, format := range []string{formatText, formatJSONL} {
		code, out, log := check("-format", format, dir)
		inspect(code, out, log, "-format", format, dir)
	}
	for _, format := range formats {
		for _, args := range [][]string{{filepath.Join(dir, "clean.pdf"), filepath.Join(dir, "incomplete.pdf")}, {dir, dir}} {
			args = append(args, "-format", format)
			code, out, log := compare(args...)
			inspect(code, out, log, args...)
		}
	}
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	commands := [][]string{{"help"}, {"schema"}, {"version"}, {"check", "-h"}, {"diff", "-h"}, {"show", "-h"}, {"inspect", "-h"}, {"explain", "-h"}, {"rules", "-h"}, {"structure", "-h"}}
	for _, format := range formats {
		commands = append(commands, []string{"rules", "-format", format})
		for _, def := range catalogue.Definitions() {
			commands = append(commands, []string{"explain", def.ID, "-format", format})
		}
	}
	for _, args := range commands {
		var out, log bytes.Buffer
		code := run(args, &out, &log)
		inspect(code, out.String(), log.String(), args...)
	}
}
