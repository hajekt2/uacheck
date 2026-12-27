//go:build unix && !linux

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A worker that starts a process of its own, which keeps the output open. The real
// one starts none, but nothing may stay behind if it did.
const groupScript = `/bin/sleep 60 & echo $! > "$1/new" && mv "$1/new" "$1/child"; wait`

func groupInvocation(dir string) workerInvocation {
	return func(string) (string, []string, error) {
		return "/bin/sh", []string{"-c", groupScript, "sh", dir}, nil
	}
}

func waitForChild(t *testing.T, dir string) int {
	t.Helper()
	for until := time.Now().Add(30 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		if data, err := os.ReadFile(filepath.Join(dir, "child")); err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
	}
	t.Fatal("the worker started no process")
	return 0
}

func waitForEnd(t *testing.T, pid int) {
	t.Helper()
	for until := time.Now().Add(30 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("process %d is still there", pid)
}

func TestWorkerTimeoutKillsGroup(t *testing.T) {
	dir := t.TempDir()
	var out, log bytes.Buffer
	code := runFileWorker("unused", 2*time.Second, &out, &log, groupInvocation(dir), "test")
	if code != ExitTimeout || out.Len() != 0 || !strings.Contains(log.String(), "timeout exceeded") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), log.String())
	}
	waitForEnd(t, waitForChild(t, dir))
}

// TestWorkerGroupParent is a command of its own, for the test below.
func TestWorkerGroupParent(t *testing.T) {
	if i := slices.Index(os.Args, "--"); i >= 0 && i+1 < len(os.Args) {
		os.Exit(runFileWorker("unused", time.Minute, os.Stdout, os.Stderr, groupInvocation(os.Args[i+1]), "test"))
	}
}

func TestWorkerSignalKillsGroup(t *testing.T) {
	for _, signal := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			dir := t.TempDir()
			cmd := exec.Command(os.Args[0], "-test.run=^TestWorkerGroupParent$", "--", dir)
			var log bytes.Buffer
			cmd.Stderr = &log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill() }()
			child := waitForChild(t, dir)
			if err := cmd.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if code := cmd.ProcessState.ExitCode(); code != ExitTimeout || !strings.Contains(log.String(), "worker cancelled") {
				t.Errorf("%v, stderr %q", cmd.ProcessState, log.String())
			}
			waitForEnd(t, child)
		})
	}
}

func TestWorkerGroupAlreadyGone(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "exit 0")
	configureWorkerGroup(cmd)
	if err := stopWorkerGroup(cmd); err != nil {
		t.Errorf("not started: %v", err)
	}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if err := stopWorkerGroup(cmd); err != nil {
		t.Errorf("ended: %v", err)
	}
}
