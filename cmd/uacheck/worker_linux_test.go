//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/report"
)

func shellWorker(t *testing.T, dir string) string {
	t.Helper()
	// A real /bin/sh worker, not a Go test-binary stand-in. Its sleep child
	// inherits the job group and pipe descriptors just as the Java child will.
	script := `#!/bin/sh
/bin/sleep 30 &
child=$!
printf '%s\n' "$child" > "$2/child.pid"
printf '{"partial":'
case "$1" in
  exit) exit 4 ;;
  overflow)
    i=0
    while [ "$i" -lt 4097 ]; do
      printf 'xxxxxxxxxxxxxxxx\n' >&2
      i=$((i + 1))
    done
    ;;
esac
wait "$child"
`
	path := filepath.Join(dir, "worker.sh")
	if err := os.WriteFile(path, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// descendantPID reads the worker's `child.pid` and returns the descendant it
// names. The shell worker creates the file with `>` and writes it as a separate
// step, so a reader can open it between the two and get an empty file, most often
// on a loaded host. Polling therefore
// keeps waiting while the file is missing, empty or not yet a usable PID, and
// fails with what it last saw once `timeout` passes.
func descendantPID(t *testing.T, dir string, timeout time.Duration) int {
	t.Helper()
	path := filepath.Join(dir, "child.pid")
	last := "file not created"
	for until := time.Now().Add(timeout); ; {
		if data, err := os.ReadFile(path); err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err == nil && pid > 1 {
				return pid
			}
			last = fmt.Sprintf("file holds %q", string(data))
		} else if !os.IsNotExist(err) {
			t.Fatalf("cannot read %s: %v", path, err)
		}
		if time.Now().After(until) {
			t.Fatalf("no owned descendant PID in %s: %s", path, last)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWorkerGroupRemovesDescendants(t *testing.T) {
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"timeout", ExitTimeout}, {"exit", ExitInternal}, {"overflow", ExitInternal},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			worker := shellWorker(t, dir)
			invocation := func(string) (string, []string, error) {
				return "/bin/sh", []string{worker, tc.mode, dir}, nil
			}
			deadline := 3 * time.Second
			if tc.mode == "timeout" {
				deadline = 300 * time.Millisecond
			}
			var out, log bytes.Buffer
			start := time.Now()
			code := runFileWorker("unused", deadline, &out, &log, invocation, "group-test")
			if code != tc.code || out.Len() != 0 || time.Since(start) > 5*time.Second {
				t.Fatalf("group failure boundary: code=%d stdout=%q stderr=%q", code, out.String(), log.String())
			}
			pid := descendantPID(t, dir, 3*time.Second)
			// A killed orphan can briefly be a zombie awaiting init's reap. It
			// has no runnable work/RSS; the parent has reaped its own worker.
			for until := time.Now().Add(time.Second); ; {
				stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
				if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				end := strings.LastIndex(string(stat), ")")
				if end >= 0 && len(stat) > end+2 && stat[end+2] == 'Z' {
					break
				}
				if time.Now().After(until) {
					t.Fatalf("owned descendant survived %s: %s", tc.mode, stat)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestWorkerParentProcess(t *testing.T) {
	for i, arg := range os.Args {
		if arg != "--" || i+2 >= len(os.Args) || os.Args[i+1] != "parent" {
			continue
		}
		dir := os.Args[i+2]
		invocation := func(string) (string, []string, error) {
			return "/bin/sh", []string{filepath.Join(dir, "worker.sh"), "timeout", dir}, nil
		}
		os.Exit(runFileWorker("unused", 30*time.Second, os.Stdout, os.Stderr, invocation, "signal-test"))
	}
}

func TestParentSignalCancelsWorkerGroup(t *testing.T) {
	dir := t.TempDir()
	shellWorker(t, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkerParentProcess$", "--", "parent", dir)
	var out, log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Always reap the owned parent, including test failures before its signal.
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	pid := descendantPID(t, dir, 3*time.Second)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	waited = true
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != ExitTimeout || out.Len() != 0 || !strings.Contains(log.String(), "worker cancelled") {
		t.Fatalf("signal cancellation boundary: err=%v stdout=%q stderr=%q", err, out.String(), log.String())
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	end := strings.LastIndex(string(stat), ")")
	if end < 0 || len(stat) <= end+2 || stat[end+2] != 'Z' {
		t.Fatalf("owned descendant survived parent signal: %s", stat)
	}
}

// An interrupt ends a directory run, not only the workers of the files at work.
func TestInterruptStopsDirectory(t *testing.T) {
	dir := t.TempDir()
	first := writePDF(t, dir, "a/held.pdf", cleanPDF())
	writePDF(t, dir, "b.pdf", cleanPDF())
	var out, log bytes.Buffer
	started := 0
	code := runCheck([]string{dir}, &out, &log, func(path string) (string, []string, error) {
		started++
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		return testInvocation(path)
	})
	if code != ExitTimeout || started != 1 || !strings.HasPrefix(out.String(), first+": NOT CHECKED - The check was interrupted.\n") ||
		log.String() != "uacheck check: interrupted: the output may not be complete\n" {
		t.Errorf("exit %d after %d files\n%s%s", code, started, out.String(), log.String())
	}
}

// syncBuffer can be read while a command still writes to it.
type syncBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for until := time.Now().Add(30 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("waited too long for " + what)
		}
	}
}

// interruptingWriter interrupts the command during the first write and takes the
// output only after the command noticed.
type interruptingWriter struct {
	t    *testing.T
	log  *syncBuffer
	text bytes.Buffer
}

func (w *interruptingWriter) Write(p []byte) (int, error) {
	if w.text.Len() == 0 {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			w.t.Error(err)
		}
		for until := time.Now().Add(30 * time.Second); !strings.Contains(w.log.String(), "interrupted") && time.Now().Before(until); {
			time.Sleep(10 * time.Millisecond)
		}
	}
	return w.text.Write(p)
}

// While the output is held up, one file is done and another one is being checked.
// The interrupt keeps the first, stops the second and starts no other.
func TestInterruptWhileWriting(t *testing.T) {
	dir := t.TempDir()
	done := writePDF(t, dir, "a.pdf", cleanPDF())
	running := writePDF(t, dir, "b/stalls.pdf", nil)
	writePDF(t, dir, "c.pdf", cleanPDF())
	writePDF(t, dir, "d.pdf", cleanPDF())
	log := &syncBuffer{}
	out := &interruptingWriter{t: t, log: log}
	var started atomic.Int32
	code := runCheck([]string{"-jobs", "2", dir}, out, log, func(path string) (string, []string, error) {
		started.Add(1)
		return testInvocation(path)
	})
	want := done + ": NO FAILURES FOUND - a person still has to answer 2 questions; advice from 1 rule\n" +
		running + ": NOT CHECKED - The check was interrupted.\n\n" +
		"More about one file: uacheck check " + running + "\n" +
		"2 files: 0 failed, 0 incomplete, 1 with no failures found, 1 not checked. The run was interrupted and is not complete.\n"
	if code != ExitTimeout || started.Load() != 2 || out.text.String() != want {
		t.Errorf("exit %d after %d files\n%s%s", code, started.Load(), out.text.String(), log.String())
	}
}

// TestCommandParentProcess is a command of its own, for the test below.
func TestCommandParentProcess(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || len(os.Args) < i+2 {
		return
	}
	switch args := os.Args[i+2:]; os.Args[i+1] {
	case "check":
		os.Exit(runCheck(args, os.Stdout, os.Stderr, testInvocation))
	case "show":
		os.Exit(runShow(args, os.Stdout, os.Stderr, testInvocation))
	case "structure":
		os.Exit(runStructure(args, os.Stdout, os.Stderr, testWorkerInvocation))
	}
}

// fillPipe writes to a pipe until it takes no more.
func fillPipe(t *testing.T, writer *os.File) {
	t.Helper()
	fd := int(writer.Fd()) // It is blocking from here on, as the output of a command is.
	if err := syscall.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	for size := 4096; size > 0; {
		if _, err := syscall.Write(fd, make([]byte, size)); errors.Is(err, syscall.EAGAIN) {
			size /= 2
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.SetNonblock(fd, false); err != nil {
		t.Fatal(err)
	}
}

// isWriting reports whether a thread of the process is in a write to one of the
// file descriptors. With a full pipe behind it, that write is blocked.
func isWriting(pid int, fds ...int) bool {
	threads, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/syscall", pid))
	for _, thread := range threads {
		call, _ := os.ReadFile(thread) // The number of the system call and its arguments.
		for _, fd := range fds {
			if strings.HasPrefix(string(call), fmt.Sprintf("%d %#x ", syscall.SYS_WRITE, fd)) {
				return true
			}
		}
	}
	return false
}

// Nobody reads the output. The command ends after an interrupt, whether it can
// say so or stderr is the same full pipe.
func TestInterruptWhileOutputIsBlocked(t *testing.T) {
	dir := t.TempDir()
	path := writePDF(t, dir, "talks.pdf", cleanPDF()) // Its worker writes a notice to stderr.
	for _, tt := range []struct {
		name        string
		out, errors bool // Which of the outputs goes to the full pipe.
		args        []string
		log         string // What stderr gets before the interrupt.
	}{
		{"directory", true, false, []string{"check", "-format", "jsonl", dir}, "uacheck: the cache [31m cannot be used\n"},
		{"structure", true, false, []string{"structure", path}, ""},
		{"directory, one pipe", true, true, []string{"check", "-format", "jsonl", dir}, ""},
		{"text of a directory, one pipe", true, true, []string{"check", dir}, ""},
		{"file, one pipe", true, true, []string{"check", path}, ""},
		{"show", true, false, []string{"show", path, "abc"}, "uacheck: the cache [31m cannot be used\n"},
		{"show, one pipe", true, true, []string{"show", path, "abc"}, ""},
		{"only stderr", false, true, []string{"check", dir}, ""},
		{"structure, one pipe", true, true, []string{"structure", path}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			fillPipe(t, writer)
			cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestCommandParentProcess$", "--"}, tt.args...)...)
			log := &syncBuffer{}
			cmd.Stdout, cmd.Stderr = io.Discard, log
			var full []int
			if tt.out {
				cmd.Stdout, full = writer, append(full, 1)
			}
			if tt.errors {
				cmd.Stderr, full = writer, append(full, 2)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			_ = writer.Close()
			// Before that, the interrupt would stop the worker and find nothing blocked.
			waitFor(t, "a blocked write", func() bool { return isWriting(cmd.Process.Pid, full...) })
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			kill := time.AfterFunc(outputGrace+20*time.Second, func() { _ = cmd.Process.Kill() })
			_ = cmd.Wait()
			kill.Stop()
			want := ""
			if !tt.errors {
				want = tt.log + fmt.Sprintf("uacheck %[1]s: interrupted: the output may not be complete\nuacheck %[1]s: stopped: still blocked 5s after the interrupt\n", tt.args[0])
			}
			if code := cmd.ProcessState.ExitCode(); code != ExitTimeout || log.String() != want {
				t.Errorf("%v, stderr %q", cmd.ProcessState, log.String())
			}
		})
	}
}

// A pipe or device named like a PDF is reported and never opened: opening one
// can block or have an effect.
func TestPipeAndDeviceInDirectory(t *testing.T) {
	dir := t.TempDir()
	pipe, device := filepath.Join(dir, "pipe.pdf"), filepath.Join(dir, "device.pdf")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/null", device); err != nil {
		t.Fatal(err)
	}
	watch, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(watch)
	if _, err := syscall.InotifyAddWatch(watch, pipe, syscall.IN_OPEN); err != nil {
		t.Fatal(err)
	}
	code, out, log := check("-format", "jsonl", dir)
	files := reportsByPath(t, out)
	if code != ExitUnreadable || len(files) != 2 || log != "" {
		t.Errorf("exit %d, stderr %q\n%s", code, log, out)
	}
	for _, path := range []string{pipe, device} {
		if f := files[path]; f.Verdict != report.VerdictError || len(f.Findings) != 1 || !strings.Contains(f.Findings[0].Message, "must be a regular file") {
			t.Errorf("%s: %+v", path, f.Findings)
		}
	}
	if n, err := syscall.Read(watch, make([]byte, 4096)); !errors.Is(err, syscall.EAGAIN) {
		t.Errorf("the pipe was opened: %d bytes of events, %v", n, err)
	}
}
