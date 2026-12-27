//go:build !unix && !windows

package main

import (
	"context"
	"os/exec"
)

// Native workers on other supported input platforms do not have descendants.
func workerRootContext() (context.Context, context.CancelFunc) {
	return context.WithCancel(context.Background())
}
func holdWorkerOwnerThread() func()       { return func() {} }
func configureWorkerGroup(cmd *exec.Cmd)  {}
func stopWorkerGroup(cmd *exec.Cmd) error { return nil }
