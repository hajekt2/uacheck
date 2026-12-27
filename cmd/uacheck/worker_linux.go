//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func workerRootContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func holdWorkerOwnerThread() func() {
	// Linux parent-death signals follow the creating thread. Keep it alive
	// until the trusted worker is reaped, not just until fork completes.
	runtime.LockOSThread()
	return runtime.UnlockOSThread
}

func configureWorkerGroup(cmd *exec.Cmd) {
	// The trusted native worker stays in this group. It may not detach or
	// start arbitrary subprocesses. No host configuration changes.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return stopWorkerGroup(cmd) }
}

func stopWorkerGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		return fmt.Errorf("terminate worker process group: %w", err)
	}
	return waitWorkerGroup(cmd.Process.Pid)
}

func waitWorkerGroup(group int) error {
	// A zombie has ended and released its descriptors/address space. Init may
	// reap an orphan later; do not confuse that with a running descendant.
	for until := time.Now().Add(time.Second); ; {
		if err := syscall.Kill(-group, 0); err == syscall.ESRCH {
			return nil
		} else if err != nil {
			return err
		}
		paths, err := filepath.Glob("/proc/[0-9]*/stat")
		if err != nil || len(paths) == 0 {
			return fmt.Errorf("cannot confirm worker group termination")
		}
		live := false
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
				continue
			}
			if err != nil {
				return fmt.Errorf("cannot inspect worker group termination: %w", err)
			}
			end := strings.LastIndex(string(data), ")")
			if end < 0 {
				return fmt.Errorf("invalid process status")
			}
			fields := strings.Fields(string(data[end+1:]))
			if len(fields) < 3 {
				return fmt.Errorf("invalid process status fields")
			}
			id, err := strconv.Atoi(fields[2])
			if err != nil {
				return err
			}
			if id == group && fields[0] != "Z" && fields[0] != "X" {
				live = true
				break
			}
		}
		if !live {
			return nil
		}
		if time.Now().After(until) {
			return fmt.Errorf("worker group did not terminate; private workspace retained")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
