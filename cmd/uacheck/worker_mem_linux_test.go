//go:build linux

package main

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"ua1.dev/uacheck/internal/report"
)

func TestCgroupMemoryLimit(t *testing.T) {
	const gib, none = 1 << 30, math.MaxInt64
	const v1 = "sys/fs/cgroup/memory/"
	for _, tt := range []struct {
		name   string
		groups string
		files  map[string]string
		want   int64
	}{
		{"version 2", "0::/a/b\n", map[string]string{"sys/fs/cgroup/a/b/memory.max": "1073741824\n"}, gib},
		{"smallest of the groups above", "0::/a/b/c\n", map[string]string{
			"sys/fs/cgroup/a/b/c/memory.max": "max\n",
			"sys/fs/cgroup/a/b/memory.max":   "2147483648\n",
			"sys/fs/cgroup/a/memory.max":     "1073741824\n",
			"sys/fs/cgroup/memory.max":       "4294967296\n",
		}, gib},
		{"in a cgroup namespace", "0::/\n", map[string]string{"sys/fs/cgroup/memory.max": "1073741824"}, gib},
		{"no limit", "0::/a\n", map[string]string{"sys/fs/cgroup/a/memory.max": "max\n"}, none},
		{"malformed limit", "0::/a\n", map[string]string{"sys/fs/cgroup/a/memory.max": "lots\n", "sys/fs/cgroup/memory.max": "0\n"}, none},
		{"no limit file", "0::/a\n", nil, none},
		{"malformed groups", "nonsense\n\n0:\n", map[string]string{"sys/fs/cgroup/memory.max": "1073741824"}, none},
		{"path above the root", "0::/../..\n", map[string]string{"sys/fs/cgroup/memory.max": "1073741824"}, gib},
		{"version 1", "5:cpu,cpuacct:/x\n4:memory:/a/b\n", map[string]string{
			v1 + "a/b/memory.limit_in_bytes": "9223372036854771712\n",
			v1 + "a/memory.limit_in_bytes":   "1073741824\n",
		}, gib},
		{"version 1 without a limit", "4:memory:/a\n", map[string]string{v1 + "a/memory.limit_in_bytes": "9223372036854771712\n"}, none},
		{"version 1 with the path of the host", "4:memory:/docker/123\n", map[string]string{v1 + "memory.limit_in_bytes": "1073741824"}, gib},
		{"both versions", "4:memory:/a\n0::/a\n", map[string]string{
			v1 + "a/memory.limit_in_bytes": "1073741824",
			"sys/fs/cgroup/a/memory.max":   "2147483648",
		}, gib},
	} {
		root := fstest.MapFS{"proc/self/cgroup": {Data: []byte(tt.groups)}}
		for name, data := range tt.files {
			root[name] = &fstest.MapFile{Data: []byte(data)}
		}
		if got := cgroupMemoryLimit(root); got != tt.want {
			t.Errorf("%s: limit = %d, want %d", tt.name, got, tt.want)
		}
	}
	if got := cgroupMemoryLimit(fstest.MapFS{}); got != none {
		t.Errorf("no proc: limit = %d", got)
	}
}

// A worker that the system stops says nothing, so the parent has to say what helps.
func TestKilledWorkerAdviceNamesMemoryAndJobs(t *testing.T) {
	needsSafeInput(t)
	path := writePDF(t, t.TempDir(), "killed.pdf", nil)
	named := func(text string) bool { return strings.Contains(text, "memory") && strings.Contains(text, "-jobs") }
	code, out, log := check("-format", "json", path)
	f := decodeReport(t, out)
	if code != ExitInternal || len(f.Findings) != 1 || f.Findings[0].Code != string(report.CauseStopped) {
		t.Fatalf("exit %d, report %s", code, out)
	}
	if !strings.Contains(log, "signal: killed") || !named(log) {
		t.Errorf("check: stderr %q", log)
	}
	if _, text, _ := check(path); !named(text) {
		t.Errorf("check: text %q", text)
	}
	var stdout, stderr bytes.Buffer
	if code := runFileWorker(path, time.Minute, &stdout, &stderr, testInvocation, "structure"); code != ExitInternal || !named(stderr.String()) {
		t.Errorf("structure: exit %d, stderr %q", code, stderr.String())
	}
}

func TestKilledStructureWorkerThatWroteKeepsTheAdvice(t *testing.T) {
	var out, log bytes.Buffer
	code := runStructure([]string{"test:killed"}, &out, &log, testWorkerInvocation)
	if code != ExitInternal || out.Len() != 0 {
		t.Fatalf("code=%d stdout=%q", code, out.String())
	}
	for _, part := range []string{"signal: killed", "memory", "-jobs", "a warning before the end"} {
		if !strings.Contains(log.String(), part) {
			t.Errorf("stderr lacks %q: %q", part, log.String())
		}
	}
	// A file that cannot be read is no crash: the worker's message is enough.
	log.Reset()
	if code := runStructure([]string{"absent.pdf"}, &out, &log, testWorkerInvocation); code != ExitUnreadable || strings.Contains(log.String(), "worker failed") {
		t.Errorf("code=%d stderr=%q", code, log.String())
	}
}
