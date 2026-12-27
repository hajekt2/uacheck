package main

import (
	"bytes"
	"context"
	"flag"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"testing"
	"time"
)

func TestMemoryCeiling(t *testing.T) {
	const mib, gib, none = 1 << 20, 1 << 30, math.MaxInt64
	for _, tt := range []struct {
		name               string
		goLimit, container int64
		jobs               int
		max                int64
	}{
		{"nothing set", none, none, 1, 2 * gib},
		{"GOMEMLIMIT", 256 * mib, none, 1, 256 * mib},
		{"large GOMEMLIMIT", 64 * gib, none, 1, 2 * gib},
		{"container of 1 GiB", none, gib, 1, gib / 5 * 4},
		{"container of 512 MiB", none, 512 * mib, 1, 512 * mib / 5 * 4},
		{"large container", none, 64 * gib, 1, 2 * gib},
		{"GOMEMLIMIT below the container", 100 * mib, gib, 1, 100 * mib},
		{"container below GOMEMLIMIT", gib, 512 * mib, 1, 512 * mib / 5 * 4},
		{"jobs share the container", none, gib, 4, gib / 5 * 4 / 4},
		{"jobs do not divide GOMEMLIMIT", 256 * mib, none, 4, 256 * mib},
		{"jobs in a large container", none, 64 * gib, 4, 2 * gib},
		{"no number of jobs", none, gib, 0, gib / 5 * 4},
		{"many jobs get the smallest share", none, gib, 64, 128 * mib},
		{"a huge number of jobs", none, gib, math.MaxInt, 128 * mib},
		{"a tiny container is not exceeded", none, 100 * mib, 64, 100 * mib / 5 * 4},
		{"just room for the smallest share", none, 160 * mib, 4, 128 * mib},
		{"GOMEMLIMIT below the smallest share", 64 * mib, gib, 64, 64 * mib},
	} {
		got := memoryCeiling(tt.goLimit, tt.container, tt.jobs)
		if got != tt.max {
			t.Errorf("%s: ceiling = %d, want %d", tt.name, got, tt.max)
		}
		if limit := memoryLimitFor(64*gib, got); limit != tt.max {
			t.Errorf("%s: limit for much memory in use = %d, want %d", tt.name, limit, tt.max)
		}
	}
}

func TestWorkerJobs(t *testing.T) {
	for value, want := range map[string]int{"": 1, "four": 1, "0": 1, "-3": 1, "99999999999999999999": 1, "1": 1, "64": 64} {
		if got := workerJobs(value); got != want {
			t.Errorf("jobs for %q = %d, want %d", value, got, want)
		}
	}
}

// GOMEMLIMIT is read when a process starts, so a process of its own has it.
func TestWorkerKeepsGOMEMLIMIT(t *testing.T) {
	const child, limit = "limited-worker", 64 << 20
	if !slices.Contains(flag.Args(), child) {
		cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestWorkerKeepsGOMEMLIMIT$", "-test.v", "--", child)
		cmd.Env = append(os.Environ(), "GOMEMLIMIT=64MiB")
		out, err := cmd.CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("--- PASS: TestWorkerKeepsGOMEMLIMIT")) {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	ceiling := memoryCeiling(limit, containerMemoryLimit(), 1)
	tuneWorkerGC()
	if got := debug.SetMemoryLimit(-1); got != ceiling {
		t.Fatalf("worker memory limit = %d, want %d", got, ceiling)
	}
	// More is in use than the limit. A low limit shows that followLiveHeap has run,
	// and it must stop at the ceiling.
	document := make([]byte, 2*limit)
	debug.SetMemoryLimit(1 << 20)
	for wait := time.Now().Add(30 * time.Second); debug.SetMemoryLimit(-1) == 1<<20 && time.Now().Before(wait); {
		runtime.GC() // The limit changes some time after a collection.
		time.Sleep(time.Millisecond)
	}
	if got := debug.SetMemoryLimit(-1); got != ceiling {
		t.Fatalf("limit is %d with %d bytes in use, want %d", got, len(document), ceiling)
	}
	runtime.KeepAlive(document)
}

// jsonl starts files before it knows how many there are. The other formats know,
// so no more jobs than files share the memory.
func TestWorkersLearnTheNumberOfJobs(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	path := writePDF(t, dir, "a/jobs.pdf", cleanPDF())
	writePDF(t, dir, "b/jobs.pdf", cleanPDF())
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{path}, "jobs=1\n"},
		{[]string{"-jobs", "3", path}, "jobs=1\n"},
		{[]string{"-jobs", "3", "-format", "jsonl", dir}, "jobs=3\n"},
		{[]string{"-jobs", "3", dir}, "jobs=2\n"},
		{[]string{"-jobs", "3", "-format", "sarif", dir}, "jobs=2\n"},
	} {
		if code, _, log := check(tt.args...); code != ExitOK || log != tt.want {
			t.Errorf("%v: exit %d, stderr %q, want %q", tt.args, code, log, tt.want)
		}
	}
}

// Diff checks both versions at the same time if it may, so they share the memory too.
func TestDiffWorkersLearnTheNumberOfJobs(t *testing.T) {
	needsSafeInput(t)
	before, now := t.TempDir(), t.TempDir()
	for _, name := range []string{"a/jobs.pdf", "b/jobs.pdf"} {
		writePDF(t, before, name, cleanPDF())
		writePDF(t, now, name, cleanPDF())
	}
	pair := []string{filepath.Join(before, "a/jobs.pdf"), filepath.Join(now, "a/jobs.pdf")}
	// Of a file that is gone nothing is checked, and of a new one only the one version.
	fewer, more := t.TempDir(), t.TempDir()
	writePDF(t, fewer, "gone/jobs.pdf", cleanPDF())
	for _, name := range []string{"a/jobs.pdf", "new/jobs.pdf"} {
		writePDF(t, more, name, cleanPDF())
	}
	writePDF(t, fewer, "a/jobs.pdf", cleanPDF())
	for _, tt := range []struct {
		jobs string
		args []string
		want string
	}{
		{"1", pair, "jobs=1\n"},
		{"2", pair, "jobs=2\n"},
		{"8", pair, "jobs=2\n"},
		{"1", []string{before, now}, "jobs=1\n"},
		{"3", []string{before, now}, "jobs=3\n"},
		{"8", []string{before, now}, "jobs=4\n"},
		{"8", []string{fewer, more}, "jobs=3\n"},
	} {
		if code, out, log := compare(append([]string{"-allow-incomplete", "-jobs", tt.jobs}, tt.args...)...); code != ExitOK || log != tt.want {
			t.Errorf("-jobs %s %q: exit %d, stderr %q, want %q\n%s", tt.jobs, tt.args, code, log, tt.want, out)
		}
	}
}
