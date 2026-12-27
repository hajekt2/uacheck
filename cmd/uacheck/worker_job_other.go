//go:build !windows

package main

import "os/exec"

// Only Windows has job objects. Unix systems stop the process group.
func holdWorkerJob(*exec.Cmd) func() { return func() {} }
