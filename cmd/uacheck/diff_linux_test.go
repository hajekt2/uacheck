//go:build linux

package main

import (
	"bytes"
	"os"
	"strings"
	"syscall"
	"testing"

	"ua1.dev/uacheck/internal/diff"
)

// An interrupt starts no new file and keeps what is done. The output says that files are
// missing.
func TestInterruptStopsDiff(t *testing.T) {
	before, now := t.TempDir(), t.TempDir()
	for _, dir := range []string{before, now} {
		for _, name := range []string{"a/held.pdf", "b.pdf", "c.pdf"} {
			writePDF(t, dir, name, cleanPDF())
		}
	}
	for _, format := range []string{formatJSON, formatText} {
		var out, log bytes.Buffer
		started := 0
		code := runDiff([]string{"-format", format, before, now}, &out, &log, func(path string) (string, []string, error) {
			started++
			if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
				t.Error(err)
			}
			return testInvocation(path)
		})
		if code != ExitTimeout || started != 1 || log.String() != "uacheck diff: interrupted: the output may not be complete\n" {
			t.Errorf("%s: exit %d after %d workers, stderr %q", format, code, started, log.String())
		}
		if format == formatText {
			if !strings.Contains(out.String(), "The run is not complete, so files are missing.") {
				t.Error(out.String())
			}
			continue
		}
		if c := decodeDiff(t, out.String()); c.Complete || len(c.Files) != 1 || c.Files[0].Status != diff.NotCompared || !strings.Contains(c.Files[0].Problem, "interrupted") {
			t.Error(out.String())
		}
	}
}
