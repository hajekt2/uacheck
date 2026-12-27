package main

import (
	"bytes"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
)

// An interrupted directory run still ends with a complete log, which says that it
// is not complete.
func TestSARIFOfInterruptedDirectory(t *testing.T) {
	dir := t.TempDir()
	writePDF(t, dir, "a.pdf", cleanPDF())
	writePDF(t, dir, "b/stalls.pdf", nil)
	writePDF(t, dir, "c.pdf", cleanPDF())
	writePDF(t, dir, "d.pdf", cleanPDF())
	log := &syncBuffer{}
	out := &interruptingWriter{t: t, log: log} // Interrupts when a.pdf is written.
	var started atomic.Int32
	code := runCheck([]string{"-format", "sarif", "-jobs", "2", dir}, out, log, func(path string) (string, []string, error) {
		started.Add(1)
		return testInvocation(path)
	})
	run := decodeSARIF(t, out.text.String()).Runs[0]
	var notices []string
	for _, n := range run.Invocations[0].ToolExecutionNotifications {
		notices = append(notices, n.Descriptor.ID)
	}
	i := run.Invocations[0]
	if code != ExitTimeout || started.Load() != 2 || i.ExecutionSuccessful || i.ExitCode != ExitTimeout ||
		len(notices) != 3 || notices[0] != "file-not-checked" || notices[1] != "run-interrupted" {
		t.Errorf("exit %d after %d files, invocation %+v, notifications %q\n%s", code, started.Load(), i, notices, log.String())
	}
}

// An interrupt ends the wait for a free place behind a slow first file.
func TestSARIFInterruptWhileWaiting(t *testing.T) {
	const places = 2 * waitingPerJob
	dir := t.TempDir()
	writePDF(t, dir, "a/stalls.pdf", nil)
	for i := range 2 * places {
		writePDF(t, dir, fmt.Sprintf("b/%02d.pdf", i), cleanPDF())
	}
	log := &syncBuffer{}
	var out bytes.Buffer
	var started atomic.Int32
	done := make(chan int)
	go func() {
		done <- runCheck([]string{"-format", "sarif", "-jobs", "2", dir}, &out, log, func(path string) (string, []string, error) {
			started.Add(1)
			return testInvocation(path)
		})
	}()
	waitFor(t, "all places taken", func() bool { return started.Load() == places })
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	code := <-done
	run := decodeSARIF(t, out.String()).Runs[0]
	if code != ExitTimeout || started.Load() != places || len(run.Artifacts) != places || run.Invocations[0].ExecutionSuccessful {
		t.Errorf("exit %d, %d files started, %d in the log\n%s", code, started.Load(), len(run.Artifacts), log.String())
	}
}
