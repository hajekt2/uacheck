//go:build unix && !linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

func workerRootContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// Only Linux can end a worker when its parent dies without a chance to do so.
// Here such a worker goes on until its file is done.
func holdWorkerOwnerThread() func() { return func() {} }

func configureWorkerGroup(cmd *exec.Cmd) {
	// The worker stays in this group, as on Linux.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return stopWorkerGroup(cmd) }
}

// stopWorkerGroup kills the whole group. It does not confirm the end of each
// process, because only Linux has /proc for that, but no process can refuse
// SIGKILL.
func stopWorkerGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	// ESRCH: the group is gone. macOS says EPERM when only processes are left that
	// have ended and wait to be reaped. Every process of the group is of this user,
	// so EPERM has no other cause.
	if err != nil && !errors.Is(err, syscall.ESRCH) && !errors.Is(err, syscall.EPERM) {
		return fmt.Errorf("terminate worker process group: %w", err)
	}
	return nil
}
