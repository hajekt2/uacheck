package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
)

// TestWorkerGCTuning proves what the worker routes do to the collector. The setting
// belongs to the whole process and cannot be taken back, so a process of its own
// makes it. An argument selects that process, because a variable could be inherited.
func TestWorkerGCTuning(t *testing.T) {
	const child = "tuned-worker"
	if !slices.Contains(flag.Args(), child) {
		// GOMEMLIMIT or a small container lowers the limit. The child has the same.
		if ceiling := memoryCeiling(debug.SetMemoryLimit(-1), containerMemoryLimit(), 1); ceiling < 512<<20 {
			t.Skipf("the memory ceiling here is %d", ceiling)
		}
		out, err := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWorkerGCTuning$", "-test.v", "--", child).CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("--- PASS: TestWorkerGCTuning")) {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	tuneWorkerGC()
	if got := debug.SetGCPercent(-1); got != 400 {
		t.Errorf("worker heap target = %d, want 400", got)
	}
	if got := debug.SetMemoryLimit(-1); got != 512<<20 {
		t.Errorf("worker memory limit = %d, want %d", got, 512<<20)
	}
	// A document that keeps more in use than the limit would collect all the time.
	// A low limit shows with little memory that it follows, also a second time. The
	// second size is much larger, so that other memory of the process cannot raise the
	// limit that far before.
	debug.SetMemoryLimit(1 << 20)
	for _, size := range []int64{8 << 20, 128 << 20} {
		if got := debug.SetMemoryLimit(-1); got >= size/2*3 {
			t.Fatalf("limit is %d before %d bytes are in use", got, size)
		}
		document := make([]byte, size)
		for wait := time.Now().Add(30 * time.Second); debug.SetMemoryLimit(-1) < size/2*3 && time.Now().Before(wait); {
			runtime.GC() // The limit changes some time after a collection.
			time.Sleep(time.Millisecond)
		}
		if got := debug.SetMemoryLimit(-1); got < size/2*3 {
			t.Fatalf("limit is %d with %d bytes in use", got, size)
		}
		runtime.KeepAlive(document)
	}
}

// Without a ceiling a small hostile file could take all memory of the computer.
func TestMemoryLimitFor(t *testing.T) {
	const gib = 1 << 30
	for inUse, want := range map[uint64]int64{0: 0, gib: gib / 2 * 3, 2 * gib: 2 * gib, 64 * gib: 2 * gib} {
		if got := memoryLimitFor(inUse, maxWorkerMemoryLimit); got != want {
			t.Errorf("limit for %d bytes in use is %d, want %d", inUse, got, want)
		}
	}
}

// TestIsWorkerRoute proves which invocations tune the collector: every worker
// route does, and the parent of a check does not.
func TestIsWorkerRoute(t *testing.T) {
	path := "/tmp/document.pdf"
	for _, tt := range []struct {
		name string
		args []string
		want bool
	}{
		{"check parent", []string{"uacheck", "check", path}, false},
		{"check worker", []string{"uacheck", checkWorkerArg, path}, true},
		{"structure worker", []string{"uacheck", structureWorkerArg, path}, true},
		{"content structure worker", []string{"uacheck", contentStructureWorkerArg, path}, true},
		{"inspect parent", []string{"uacheck", "inspect", path}, false},
		{"inspect worker", []string{"uacheck", inspectWorkerArg, path, "{}"}, true},
		{"no command", []string{"uacheck"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWorkerRoute(tt.args); got != tt.want {
				t.Fatalf("isWorkerRoute(%v) = %t, want %t", tt.args, got, tt.want)
			}
		})
	}
}

func TestExitCodes(t *testing.T) {
	for _, tt := range []struct {
		name      string
		got, want int
	}{
		{"ok", ExitOK, 0},
		{"findings", ExitFindings, 1},
		{"usage", ExitUsage, 2},
		{"unreadable", ExitUnreadable, 3},
		{"internal", ExitInternal, 4},
		{"timeout", ExitTimeout, 5},
		{"incomplete", ExitIncomplete, 6},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("exit code = %d, want %d", tt.got, tt.want)
			}
		})
	}
}

func TestRun(t *testing.T) {
	schema, err := os.ReadFile("../../spec/uacheck-report-1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name     string
		args     []string
		code     int
		out, err string
	}{
		{"empty", nil, ExitUsage, "", "usage:"},
		{"help", []string{"help"}, ExitOK, help, ""},
		{"help short", []string{"-h"}, ExitOK, help, ""},
		{"help long", []string{"--help"}, ExitOK, help, ""},
		{"help args", []string{"help", "check"}, ExitUsage, "", "no arguments"},
		{"unknown", []string{"wat"}, ExitUsage, "", "unknown command"},
		{"check", []string{"check"}, ExitUsage, "", "usage:"},
		{"structure", []string{"structure"}, ExitUsage, "", "usage:"},
		{"explain", []string{"explain"}, ExitUsage, "", "uacheck explain: expected one RULE; uacheck rules lists them"},
		{"read", []string{"read", "example.pdf"}, ExitUsage, "", "unknown command"},
		{"serve", []string{"serve"}, ExitUsage, "", "unknown command"},
		{"mcp", []string{"mcp"}, ExitUsage, "", "unknown command"},
		{"version", []string{"version"}, ExitOK, "uacheck 0.0.0-dev\n", ""},
		{"schema", []string{"schema"}, ExitOK, string(schema), ""},
		{"capabilities", []string{"capabilities"}, ExitUsage, "", "unknown command"},
		{"version args", []string{"version", "extra"}, ExitUsage, "", "no arguments"},
		{"schema args", []string{"schema", "extra"}, ExitUsage, "", "no arguments"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(tt.args, &stdout, &stderr); got != tt.code {
				t.Fatalf("code = %d, want %d", got, tt.code)
			}
			if stdout.String() != tt.out {
				t.Fatalf("stdout = %q, want %q", stdout.String(), tt.out)
			}
			if tt.err == "" && stderr.Len() != 0 || tt.err != "" && !strings.Contains(stderr.String(), tt.err) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tt.err)
			}
		})
	}
}

// An explicit help request for a subcommand prints its usage line and every
// flag description to stdout, with exit 0 and an empty stderr.
func TestSubcommandHelpGoesToStdout(t *testing.T) {
	for _, tt := range []struct {
		name  string
		args  []string
		usage string
		flag  string
	}{
		{"check short", []string{"check", "-h"}, checkUsage, "-fail-on"},
		{"check long", []string{"check", "--help"}, checkUsage, "-allow-incomplete"},
		{"diff short", []string{"diff", "-h"}, diffUsage, "-allow-incomplete"},
		{"diff long", []string{"diff", "a.pdf", "--help"}, diffUsage, "-jobs"},
		{"structure short", []string{"structure", "-h"}, structureUsage, "-content-facts"},
		{"show", []string{"show", "-h"}, showUsage, "-rule"},
		{"explain", []string{"explain", "text-contrast", "-h"}, explainUsage, "-format"},
		{"rules", []string{"rules", "--help"}, rulesUsage, "-format"},
		{"structure long", []string{"structure", "--help"}, structureUsage, "-timeout"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(tt.args, &stdout, &stderr); got != ExitOK {
				t.Fatalf("code = %d, want %d (stderr %q)", got, ExitOK, stderr.String())
			}
			if !strings.HasPrefix(stdout.String(), tt.usage+"\n") || !strings.Contains(stdout.String(), tt.flag) {
				t.Fatalf("stdout = %q, want usage line and %s", stdout.String(), tt.flag)
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

// A usage error keeps its diagnostic on stderr with exit 2 and writes nothing
// to stdout.
func TestSubcommandUsageErrorGoesToStderr(t *testing.T) {
	for _, tt := range []struct {
		name  string
		args  []string
		usage string
		err   string
	}{
		{"check no file", []string{"check"}, checkUsage, "uacheck check: missing FILE.pdf or DIR"},
		{"check unknown flag", []string{"check", "-bogus", "a.pdf"}, checkUsage, "flag provided but not defined: -bogus"},
		{"check json directory", []string{"check", "-format", "json", "."}, checkUsage, "use -format jsonl for a directory"},
		{"check negative limit", []string{"check", "-limit", "-1", "a.pdf"}, checkUsage, "uacheck check: -limit -1 is negative"},
		{"check repeated fail-on", []string{"check", "-fail-on", "quality", "-fail-on", "conformance", "a.pdf"}, checkUsage, "only once"},
		{"check bad flag after path", []string{"check", "a.pdf", "-format", "html"}, checkUsage, `invalid value "html" for flag -format: must be text or json or jsonl or sarif`},
		{"check second fail-on after path", []string{"check", "-fail-on", "quality", "a.pdf", "-fail-on", "conformance"}, checkUsage, "only once"},
		{"check two paths apart", []string{"check", "a.pdf", "-rules", "b.pdf"}, checkUsage, "got 2 arguments"},
		{"check flag after dashes", []string{"check", "-rules", "--", "a.pdf", "-rules"}, checkUsage, "got 2 arguments"},
		{"diff nothing", []string{"diff"}, diffUsage, "uacheck diff: expected BASELINE and CANDIDATE, got 0 arguments"},
		{"diff one", []string{"diff", "a.pdf"}, diffUsage, "got 1 arguments"},
		{"diff three", []string{"diff", "a.pdf", "b.pdf", "c.pdf"}, diffUsage, "got 3 arguments"},
		{"diff jsonl", []string{"diff", "-format", "jsonl", "a.pdf", "b.pdf"}, diffUsage, `invalid value "jsonl" for flag -format: must be text or json`},
		{"diff bad fail-on", []string{"diff", "a.pdf", "b.pdf", "-fail-on", "none"}, diffUsage, `invalid value "none" for flag -fail-on: must be conformance or quality`},
		{"diff zero jobs", []string{"diff", "-jobs", "0", "a.pdf", "b.pdf"}, diffUsage, "uacheck diff: -jobs 0 is not at least 1"},
		{"diff zero timeout", []string{"diff", "-timeout", "0", "a.pdf", "b.pdf"}, diffUsage, "uacheck diff: -timeout 0s is not positive"},
		{"show no id", []string{"show", "a.pdf"}, showUsage, "uacheck show: expected FILE.pdf and the ID of a finding"},
		{"show too much", []string{"show", "a.pdf", "b.pdf", "abc"}, showUsage, "uacheck show: expected FILE.pdf and the ID"},
		{"show empty id", []string{"show", "a.pdf", ""}, showUsage, `uacheck show: "" is not an ID`},
		{"show arguments swapped", []string{"show", "0123456789ab", "a.pdf"}, showUsage, `uacheck show: "a.pdf" is not an ID`},
		{"show long id", []string{"show", "a.pdf", "0123456789abc"}, showUsage, `uacheck show: "0123456789abc" is not an ID`},
		{"show directory", []string{"show", ".", "abc"}, showUsage, "uacheck show: . is a directory"},
		{"show unknown rule", []string{"show", "-rule", "nope", "a.pdf", "abc"}, showUsage, `invalid value "nope" for flag -rule: no rule has the ID "nope"; uacheck rules lists them`},
		{"show jsonl", []string{"show", "-format", "jsonl", "a.pdf", "abc"}, showUsage, `invalid value "jsonl" for flag -format: must be text or json`},
		{"show zero timeout", []string{"show", "-timeout", "0", "a.pdf", "abc"}, showUsage, "uacheck show: -timeout 0s is not positive"},
		{"explain unknown rule", []string{"explain", "nope"}, explainUsage, `uacheck explain: no rule has the ID "nope"`},
		{"explain two rules", []string{"explain", "text-contrast", "note-id"}, explainUsage, "uacheck explain: expected one RULE"},
		{"explain bad format", []string{"explain", "text-contrast", "-format", "jsonl"}, explainUsage, `invalid value "jsonl" for flag -format: must be text or json`},
		{"rules argument", []string{"rules", "note-id"}, rulesUsage, "uacheck rules: expected no arguments; uacheck explain RULE"},
		{"rules bad format", []string{"rules", "-format", "html"}, rulesUsage, `invalid value "html" for flag -format: must be text or json`},
		{"check two paths", []string{"check", "a.pdf", "b.pdf"}, checkUsage, "uacheck check: expected one FILE.pdf or DIR, got 2 arguments"},
		{"check bad format", []string{"check", "-format", "html", "a.pdf"}, checkUsage, `invalid value "html" for flag -format: must be text or json or jsonl or sarif`},
		{"check bad fail-on", []string{"check", "-fail-on", "info", "a.pdf"}, checkUsage, `invalid value "info" for flag -fail-on: must be conformance or quality`},
		{"check zero jobs", []string{"check", "-jobs", "0", "a.pdf"}, checkUsage, "uacheck check: -jobs 0 is not at least 1"},
		{"check zero timeout", []string{"check", "-timeout", "0", "a.pdf"}, checkUsage, "uacheck check: -timeout 0s is not positive"},
		{"check profile", []string{"check", "-profile", "ua2", "a.pdf"}, checkUsage, `invalid value "ua2" for flag -profile: must be ua1`},
		{"structure no file", []string{"structure"}, structureUsage, ""},
		{"structure bad timeout", []string{"structure", "-timeout", "no", "a.pdf"}, structureUsage, "invalid value \"no\" for flag -timeout"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(tt.args, &stdout, &stderr); got != ExitUsage {
				t.Fatalf("code = %d, want %d", got, ExitUsage)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.usage+"\n") || (tt.err != "" && !strings.Contains(stderr.String(), tt.err)) {
				t.Fatalf("stderr = %q, want usage line and %q", stderr.String(), tt.err)
			}
		})
	}
}

// A flag without its value takes the next word, which can be another flag or "--".
// A later valid value must not hide that the other flag was lost.
func TestForgottenFlagValue(t *testing.T) {
	var forgotten [][]string // Command, flag and a valid value.
	for _, command := range []string{"check", "diff", "show", "explain", "rules"} {
		forgotten = append(forgotten, []string{command, "-format", "json"})
	}
	forgotten = append(forgotten, []string{"check", "-fail-on", "quality"}, []string{"diff", "-fail-on", "quality"}, []string{"check", "-profile", "ua1"}, []string{"show", "-rule", "note-id"})
	arguments := map[string][]string{"check": {"a.pdf"}, "diff": {"a.pdf", "b.pdf"}, "show": {"a.pdf", "abc"}, "explain": {"note-id"}, "rules": nil}
	for _, f := range forgotten {
		for _, taken := range []string{"-no-text", "--"} {
			command, name, value, rest := f[0], f[1], f[2], arguments[f[0]]
			for _, args := range [][]string{
				slices.Concat([]string{command, name, taken}, rest, []string{name, value}),
				slices.Concat([]string{command, name, taken, name, value}, rest),
				slices.Concat([]string{command}, rest, []string{name, taken, name, value}),
				slices.Concat([]string{command, name, value}, rest, []string{name, taken}),
			} {
				var stdout, stderr bytes.Buffer
				want := fmt.Sprintf("invalid value %q for flag %s: ", taken, name)
				if code := run(args, &stdout, &stderr); code != ExitUsage || stdout.Len() > 0 || !strings.HasPrefix(stderr.String(), want) {
					t.Errorf("%q: exit %d, stderr %q", args, code, stderr.String())
				}
			}
		}
	}
}

// Nothing on stderr can hold commands for a terminal, whichever command wrote it.
func TestStderrIsSafe(t *testing.T) {
	const bad = "\x1b[31m\u202e\n"
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty"+bad)
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	damaged := writePDF(t, dir, "damaged"+bad+".pdf", []byte("%PDF-1.7\n"+bad))
	absent := filepath.Join(dir, "absent"+bad+".pdf")
	for _, args := range [][]string{
		{bad}, {"check", "-" + bad}, {"check", "-timeout", bad, "a.pdf"}, {"check", "-format", bad, "a.pdf"}, {"check", "a.pdf", "-" + bad},
		{"show", bad, bad}, {"show", damaged, "abc"}, {"show", "-rule", bad, damaged, "abc"}, {"show", empty, "abc"}, {"explain", bad}, {"rules", bad},
		{"check", empty}, {"check", damaged}, {"structure", "-" + bad}, {"structure", "-timeout", bad, "a.pdf"}, {"structure", absent}, {"structure", damaged},
		{"diff", bad}, {"diff", absent, absent}, {"diff", damaged, damaged}, {"diff", empty, empty}, {"diff", "-" + bad}, {"diff", empty, damaged},
	} {
		var stdout, stderr bytes.Buffer
		var code int
		switch args[0] {
		case "check":
			code = runCheck(args[1:], &stdout, &stderr, testInvocation)
		case "diff":
			code = runDiff(args[1:], &stdout, &stderr, testInvocation)
		case "show":
			code = runShow(args[1:], &stdout, &stderr, testInvocation)
		case "structure":
			code = runStructure(args[1:], &stdout, &stderr, testWorkerInvocation)
		default:
			code = run(args, &stdout, &stderr)
		}
		if code != ExitUsage && code != ExitUnreadable || stderr.Len() == 0 {
			t.Errorf("%q: exit %d, stderr %q", args, code, stderr.String())
		}
		for line := range strings.Lines(strings.NewReplacer(checkUsage, "", diffUsage, "").Replace(stderr.String())) {
			if line = strings.TrimSuffix(line, "\n"); strings.ContainsFunc(line, func(r rune) bool { return !unicode.IsPrint(r) }) {
				t.Errorf("%q: stderr %q", args, line)
			}
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestOutputFailure(t *testing.T) {
	var stderr bytes.Buffer
	for _, args := range [][]string{{"version"}, {"help"}, {"rules"}, {"explain", "note-id"}, {"show", "absent.pdf", "abc"}} {
		stderr.Reset()
		var got int
		if args[0] == "show" {
			got = runShow(args[1:], failingWriter{}, &stderr, testInvocation)
		} else {
			got = run(args, failingWriter{}, &stderr)
		}
		if got != ExitInternal || !strings.Contains(stderr.String(), "write output") {
			t.Errorf("%v: code %d, stderr %q", args, got, stderr.String())
		}
	}
}
