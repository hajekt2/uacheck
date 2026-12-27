//go:build windows

package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestJobLimitsSize(t *testing.T) {
	if size := unsafe.Sizeof(jobLimits{}); size != 144 {
		t.Errorf("%d bytes, 64-bit Windows wants 144", size)
	}
}

// TestJobProcess is a command of its own, for the tests below. "sleep" is a
// worker that never ends, and "parent" is a uacheck that waits for one.
func TestJobProcess(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || i+1 >= len(os.Args) {
		return
	}
	switch os.Args[i+1] {
	case "sleep":
		time.Sleep(2 * time.Minute)
	case "parent":
		cmd := jobProcess("sleep")
		configureWorkerGroup(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer holdWorkerJob(cmd)()
		_, _ = os.Stdout.Write([]byte{byte(cmd.Process.Pid), byte(cmd.Process.Pid >> 8), byte(cmd.Process.Pid >> 16), byte(cmd.Process.Pid >> 24)})
		_ = cmd.Wait()
	}
	os.Exit(0)
}

func jobProcess(role string) *exec.Cmd {
	return exec.Command(os.Args[0], "-test.run=^TestJobProcess$", "--", role)
}

func TestWorkerJobEndsWithRelease(t *testing.T) {
	cmd := jobProcess("sleep")
	configureWorkerGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	release := holdWorkerJob(cmd)
	kill := time.AfterFunc(30*time.Second, func() {
		t.Error("the job did not end the worker")
		_ = cmd.Process.Kill()
	})
	defer kill.Stop()
	release()
	_ = cmd.Wait()
}

// Nothing of the parent runs when it is killed, so only Windows can end the worker.
func TestWorkerEndsWithKilledParent(t *testing.T) {
	parent := jobProcess("parent")
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Wait() }()
	defer func() { _ = parent.Process.Kill() }()
	var pid [4]byte
	if _, err := io.ReadFull(out, pid[:]); err != nil {
		t.Fatal(err)
	}
	worker, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid[0])|uint32(pid[1])<<8|uint32(pid[2])<<16|uint32(pid[3])<<24)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.CloseHandle(worker) }()
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if event, err := syscall.WaitForSingleObject(worker, 30_000); event != syscall.WAIT_OBJECT_0 {
		t.Errorf("the worker is still there: %#x, %v", event, err)
	}
}

func TestWorkerTimeoutOnWindows(t *testing.T) {
	var out, log bytes.Buffer
	start := time.Now()
	code := runFileWorker("unused", 2*time.Second, &out, &log, func(string) (string, []string, error) {
		return os.Args[0], []string{"-test.run=^TestJobProcess$", "--", "sleep"}, nil
	}, "test")
	if code != ExitTimeout || out.Len() != 0 || !strings.Contains(log.String(), "timeout exceeded") || time.Since(start) > 30*time.Second {
		t.Errorf("exit %d after %s, stdout %q, stderr %q", code, time.Since(start), out.String(), log.String())
	}
}
