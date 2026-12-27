package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/engine"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// testInvocation runs the real worker code in a process of the test binary. The
// file name selects a worker that misbehaves; the parent is the production one.
func testInvocation(path string) (string, []string, error) {
	program, err := filepath.Abs(os.Args[0])
	return program, []string{"-test.run=^TestCheckWorkerProcess$", "--", path}, err
}

func TestCheckWorkerProcess(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 {
		return
	}
	path := os.Args[i+1]
	switch filepath.Base(path) {
	case "saved.answer":
		answer, err := os.ReadFile(path)
		if err != nil {
			os.Exit(ExitInternal)
		}
		_, _ = os.Stdout.Write(answer)
		os.Exit(0)
	case "twice.pdf":
		// A good answer and then one that says the opposite.
		if code := runCheckWorker(path, os.Stdout, os.Stderr); code != ExitOK {
			os.Exit(code)
		}
		fmt.Println(`{"input":{},"failure":{"cause":"internal-error","message":"No."}}`)
		os.Exit(0)
	case "talks.pdf":
		fmt.Fprintln(os.Stderr, "uacheck: the cache \x1b[31m cannot be used")
	case "stalls.pdf":
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "crashes.pdf":
		// Part of an answer, then what a crash of the Go runtime looks like.
		fmt.Print(`{"input":`)
		fmt.Fprint(os.Stderr, "panic: \x1b[31mboom\u202e\n\ngoroutine 1 [running]:\n"+strings.Repeat("frame\n", 4000))
		os.Exit(2)
	case "jobs.pdf":
		fmt.Fprintln(os.Stderr, "jobs="+os.Getenv(workerJobsEnv))
	case "killed.pdf":
		if self, err := os.FindProcess(os.Getpid()); err == nil && self.Kill() == nil {
			time.Sleep(20 * time.Second)
		}
		os.Exit(0)
	case "babbles.pdf":
		fmt.Print("not an answer")
		os.Exit(0)
	case "half.pdf":
		fmt.Print(`{"input":{},"results":[]}`)
		os.Exit(0)
	case "held.pdf":
		time.Sleep(2 * time.Second)
	case "disappears.pdf":
		_ = os.Remove(path)
	}
	os.Exit(runCheckWorker(path, os.Stdout, os.Stderr))
}

// The fixtures give the exit codes 0, 1 and 6.
func cleanPDF() []byte {
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
	return pdftest.SerializeWithInfo(objects, 14)
}

func failingPDF() []byte {
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[0] = strings.Replace(objects[0], "/Marked true", "/Marked false", 1)
	return pdftest.SerializeWithInfo(objects, 14)
}

// The name of its CMap is a predefined one, whose contents uacheck does not have. So nothing
// fails, and some rules cannot read the text.
func incompletePDF() []byte { return pdftest.KoreanText("KSCms-UHC-H") }

func writePDF(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// check runs the command and returns its exit code and both outputs.
func check(args ...string) (code int, stdout, stderr string) {
	var out, log bytes.Buffer
	code = runCheck(args, &out, &log, testInvocation)
	return code, out.String(), log.String()
}

func decodeReport(t *testing.T, line string) report.File {
	t.Helper()
	var f report.File
	if err := json.Unmarshal([]byte(line), &f); err != nil {
		t.Fatalf("not a report: %v\n%s", err, line)
	}
	if f.SchemaVersion != report.SchemaVersion || strings.Count(line, "\n") != 1 {
		t.Fatalf("not one line with a report: %s", line)
	}
	return f
}

func needsSafeInput(t *testing.T) {
	t.Helper()
	if !safeInputSupported {
		t.Skip("the platform cannot open files safely")
	}
}

func TestExitCodeOfFile(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	clean := writePDF(t, dir, "clean.pdf", cleanPDF())
	failing := writePDF(t, dir, "failing.pdf", failingPDF())
	incomplete := writePDF(t, dir, "incomplete.pdf", incompletePDF())
	for _, tt := range []struct {
		args    []string
		code    int
		verdict rule.Verdict
	}{
		{[]string{clean}, ExitOK, rule.VerdictNoFailuresFound},
		{[]string{"-fail-on", "quality", clean}, ExitFindings, rule.VerdictNoFailuresFound}, // It has no headings.
		{[]string{failing}, ExitFindings, rule.VerdictFail},
		{[]string{"-allow-incomplete", failing}, ExitFindings, rule.VerdictFail},
		{[]string{incomplete}, ExitIncomplete, rule.VerdictIncomplete},
		{[]string{"-allow-incomplete", incomplete}, ExitOK, rule.VerdictIncomplete},
		{[]string{"-allow-incomplete", "-fail-on", "quality", incomplete}, ExitFindings, rule.VerdictIncomplete},
	} {
		code, out, log := check(append([]string{"-format", "json"}, tt.args...)...)
		if f := decodeReport(t, out); code != tt.code || f.Verdict != tt.verdict || log != "" {
			t.Errorf("%v: exit %d, verdict %s, stderr %q", tt.args, code, f.Verdict, log)
		}
	}
}

func TestExitCodePolicy(t *testing.T) {
	file := func(verdict rule.Verdict, conformance, quality rule.Counts) report.File {
		f := report.File{Verdict: verdict}
		f.Summary.Conformance.Items, f.Summary.Quality.Items = conformance, quality
		return f
	}
	for _, tt := range []struct {
		name                      string
		file                      report.File
		conformance, quality, all int // Last: both -fail-on quality and -allow-incomplete.
	}{
		{"nothing", file(rule.VerdictNoFailuresFound, rule.Counts{}, rule.Counts{}), 0, 0, 0},
		{"failure", file(rule.VerdictFail, rule.Counts{Failed: 1}, rule.Counts{}), 1, 1, 1},
		{"incomplete", file(rule.VerdictIncomplete, rule.Counts{}, rule.Counts{}), 6, 6, 0},
		{"quality failure", file(rule.VerdictNoFailuresFound, rule.Counts{}, rule.Counts{Failed: 1}), 0, 1, 1},
		{"quality warning", file(rule.VerdictNoFailuresFound, rule.Counts{}, rule.Counts{Warned: 1}), 0, 1, 1},
		{"warning of a conformance rule", file(rule.VerdictNoFailuresFound, rule.Counts{Warned: 1}, rule.Counts{}), 0, 1, 1},
		{"incomplete with a quality failure", file(rule.VerdictIncomplete, rule.Counts{}, rule.Counts{Failed: 1}), 6, 1, 1},
	} {
		for opts, want := range map[checkOptions]int{
			{failOn: failOnConformance}:                    tt.conformance,
			{failOn: failOnQuality}:                        tt.quality,
			{failOn: failOnQuality, allowIncomplete: true}: tt.all,
		} {
			if got := opts.exitCode(tt.file); got != want {
				t.Errorf("%s, fail on %s: exit %d, want %d", tt.name, opts.failOn, got, want)
			}
		}
	}
}

func TestMostSeriousExitCodeWins(t *testing.T) {
	order := []int{4, 5, 3, 1, 6, 0}
	for i, a := range order {
		for _, b := range order[i:] {
			if worse(a, b) != a || worse(b, a) != a {
				t.Errorf("%d and %d give %d and %d, want %d", a, b, worse(a, b), worse(b, a), a)
			}
		}
	}
}

// A file without a result still gets a report on stdout. stderr has what only a
// developer can use, on one line with the file name.
func TestFileWithoutResult(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	encrypted, err := pdftest.EncryptWithRC4Passwords(t.Context(), pdftest.Form(false), "user-password", "owner-password")
	if err != nil {
		t.Fatal(err)
	}
	deep := pdftest.FormObjects(false)
	deep[1] = "<< /Type /Pages /Count 1000000 /Kids [3 0 R] >>"
	for name, data := range map[string][]byte{
		"text.pdf": []byte("not a PDF"), "password.pdf": encrypted, "pages.pdf": pdftest.Serialize(deep),
		"cut.pdf": pdftest.Form(false)[:200], "stalls.pdf": nil, "crashes.pdf": nil, "babbles.pdf": nil, "half.pdf": nil, "twice.pdf": cleanPDF(),
	} {
		writePDF(t, dir, name, data)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "directory.pdf")); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(writePDF(t, dir, "large.pdf", nil), pdf.DefaultLimits().Bytes+1); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name          string
		code          int
		cause         report.Cause
		message, log  string // Parts. No log means that stderr is empty.
		knowsContents bool
	}{
		{"absent.pdf", ExitUnreadable, report.CauseNotReadable, "cannot be read: no such file", "", false},
		{"directory.pdf", ExitUnreadable, report.CauseNotReadable, "regular file", "", false},
		{"large.pdf", ExitUnreadable, report.CauseTooLarge, "larger than 64 MiB", "", false},
		{"text.pdf", ExitUnreadable, report.CauseNotPDF, "PDF header", "", true},
		{"password.pdf", ExitUnreadable, report.CausePassword, "password", "", true},
		{"pages.pdf", ExitUnreadable, report.CauseTooLarge, "more pages", "page limit exceeded", true},
		{"cut.pdf", ExitUnreadable, report.CauseDamaged, "damaged", ": ", true},
		{"stalls.pdf", ExitTimeout, report.CauseDeadline, "time limit of 4s", "", false},
		{"crashes.pdf", ExitInternal, report.CauseStopped, "stopped before it was done", "worker failed: exit status 2: panic: [31mboom goroutine 1 [running]: frame", false},
		{"babbles.pdf", ExitInternal, report.CauseInternal, "cannot be used", "decode answer", false},
		{"twice.pdf", ExitInternal, report.CauseInternal, "cannot be used", "more data after the answer", false},
		{"half.pdf", ExitInternal, report.CauseInternal, "contradict", "no result for rule", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name)
			code, out, log := check("-format", "json", "-rules", "-timeout", "4s", path)
			f := decodeReport(t, out)
			if code != tt.code || f.Verdict != report.VerdictError || f.Input.Path != path || len(f.Findings) != 1 {
				t.Fatalf("exit %d, report %s", code, out)
			}
			if got := f.Findings[0]; got.Code != string(tt.cause) || !strings.Contains(got.Message, tt.message) || strings.Contains(got.Message, dir) {
				t.Errorf("finding %+v", got)
			}
			if (f.Input.SHA256 != "") != tt.knowsContents || len(f.Rules) > 0 {
				t.Errorf("input %+v with %d rules", f.Input, len(f.Rules))
			}
			if tt.log == "" && log != "" || !strings.Contains(log, tt.log) {
				t.Errorf("stderr %q", log)
			}
			if tt.log != "" {
				line, ended := strings.CutSuffix(log, "\n")
				if !ended || !strings.HasPrefix(line, "uacheck check: "+path+": ") || oneLine(line, len(line)) != line || len(line) > 2*maxLog+len(path) {
					t.Errorf("stderr is not one short safe line: %q", log)
				}
			}
			if _, _, log := check("-no-text", "-timeout", "4s", path); (log != "") != (tt.code == ExitInternal) {
				t.Errorf("with -no-text, stderr %q", log)
			}
			if code, text, _ := check("-timeout", "4s", path); code != tt.code || !strings.HasPrefix(text, path+": NOT CHECKED - ") {
				t.Errorf("text: exit %d, %q", code, text)
			}
		})
	}
}

// What a worker says about the environment reaches the user, once for a directory.
func TestNoticeOfWorker(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	path := writePDF(t, dir, "talks.pdf", cleanPDF())
	writePDF(t, dir, "sub/talks.pdf", cleanPDF())
	for _, target := range []string{path, dir} {
		if code, _, log := check(target); code != ExitOK || log != "uacheck: the cache [31m cannot be used\n" {
			t.Errorf("exit %d, stderr %q", code, log)
		}
	}
}

func TestDefaultTimeoutInHelp(t *testing.T) {
	if code, out, log := check("-h"); code != ExitOK || !strings.Contains(out, "(default 1m0s)") || !strings.Contains(out, "[-timeout 60s]") {
		t.Errorf("exit %d, stderr %q\n%s", code, log, out)
	}
}

func TestMaxFindingsInHelp(t *testing.T) {
	if want := fmt.Sprintf("the first %d failures", engine.MaxFindings); !strings.Contains(help, want) {
		t.Errorf("help does not say %q", want)
	}
}

// Every format says why a document that identifies itself as PDF/UA-2 fails. A document
// that only has the name in its title, or two values for its part, gets the general
// finding, and the same verdict, counts and exit code.
func TestIdentifiedAsPDFUA2InEveryFormat(t *testing.T) {
	needsSafeInput(t)
	const (
		id      = "pdf-ua-version-identifier-present"
		message = "The document identifies itself as PDF/UA-2, but this check tests PDF/UA-1. Use a checker for PDF/UA-2 to find out whether the document follows that part."
		missing = "The catalog metadata stream does not contain a pdfuaid:part property in http://www.aiim.org/pdfua/ns/id/."
		invalid = "The catalog metadata stream does not declare pdfuaid:part as the integer 1 in http://www.aiim.org/pdfua/ns/id/."
		fix     = "leave its identifier as it is."
	)
	for name, tt := range map[string]struct{ part, want, not string }{
		"identified": {"<pdfuaid:part>2</pdfuaid:part>", message, invalid},
		"mentioned":  {"", missing, message},
		// The line about the file says PDF/UA-1 here, so no finding may say PDF/UA-2.
		"conflicting": {`<pdfuaid:part rdf:parseType="Resource">1<rdf:value>2</rdf:value><pdfuaid:q>1</pdfuaid:q></pdfuaid:part>`, invalid, message},
	} {
		t.Run(name, func(t *testing.T) {
			xmp := strings.NewReplacer("<pdfuaid:part>1</pdfuaid:part>", tt.part, "Original test document", "About PDF/UA-2").Replace(pdftest.CatalogXMP)
			path := writePDF(t, t.TempDir(), "sample.pdf", pdftest.Catalog(xmp))
			for _, args := range [][]string{{"-format", "text"}, {"-format", "json"}, {"-format", "json", "-no-text"}, {"-format", "jsonl"}, {"-format", "sarif"}} {
				code, out, log := check(append(args, path)...)
				if code != ExitFindings || log != "" || strings.Count(out, tt.want) != 1 || strings.Contains(out, tt.not) || !strings.Contains(out, fix) {
					t.Errorf("%q: exit %d, stderr %q\n%s", args, code, log, out)
				}
			}
			_, out, _ := check("-format", "json", path)
			f := decodeReport(t, out)
			at := slices.IndexFunc(f.Findings, func(f rule.Finding) bool { return f.RuleID == id })
			if at < 0 || f.Verdict != rule.VerdictFail || f.Summary.Conformance.Items.Failed != 1 || !strings.HasSuffix(f.Guidance[id].Clause, "5") {
				t.Fatalf("report %s", out)
			}
			if code, out, _ := show(path, f.Findings[at].ID); code != ExitFindings || !strings.Contains(out, tt.want) {
				t.Errorf("show: exit %d\n%s", code, out)
			}
		})
	}
}

// The parent writes the report from results that crossed a process border.
func TestReportOptions(t *testing.T) {
	needsSafeInput(t)
	path := writePDF(t, t.TempDir(), "failing.pdf", failingPDF())
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	code, plain, _ := check("-format", "json", path)
	f := decodeReport(t, plain)
	if code != ExitFindings || f.Input.Pages != 2 || f.Input.PDFVersion != "1.7" || f.Input.ClaimsPDFUAPart == nil || *f.Input.ClaimsPDFUAPart != 1 {
		t.Errorf("exit %d, input %+v", code, f.Input)
	}
	if len(f.Rules) != 0 || f.UsableAsBaseline || f.Tool.Version != toolVersion {
		t.Errorf("%d rules, baseline %t, tool %+v", len(f.Rules), f.UsableAsBaseline, f.Tool)
	}
	if _, lines, _ := check("-format", "jsonl", path); lines != plain {
		t.Errorf("jsonl differs from json for one file: %s", lines)
	}
	if _, full, _ := check("-format", "json", "-rules", "-limit", "0", path); len(decodeReport(t, full).Rules) != len(catalogue.Definitions()) || !decodeReport(t, full).UsableAsBaseline {
		t.Errorf("full report: %s", full)
	}
	code, text, log := check("-rules", path)
	for _, want := range []string{path + ": FAIL - 1 conformance rule failed", "[document-marked-tagged]", "Fix: ", "\nALL RULES\n  ", "\n  fail           document-marked-tagged (0 passed, 0 warned, 1 failed)\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("text without %q:\n%s", want, text)
		}
	}
	if code != ExitFindings || log != "" {
		t.Errorf("exit %d, stderr %q", code, log)
	}
}
