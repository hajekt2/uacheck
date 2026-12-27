//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"unsafe"
)

// Ctrl+C and Ctrl+Break both arrive as os.Interrupt.
func workerRootContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

func holdWorkerOwnerThread() func() { return func() {} }

// A process group of its own keeps Ctrl+C from the worker, so that the parent
// stops it and says so. Ctrl+Break still reaches both, and a worker that ends by it
// first is reported as failed instead of cancelled. Cancel stays the default: it terminates the worker.
func configureWorkerGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// The job of holdWorkerJob has ended everything by now.
func stopWorkerGroup(*exec.Cmd) error { return nil }

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	createJobObject          = kernel32.NewProc("CreateJobObjectW")
	setInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
)

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
)

// jobLimits is JOBOBJECT_EXTENDED_LIMIT_INFORMATION as 64-bit Windows has it.
type jobLimits struct {
	perProcessUserTimeLimit int64
	perJobUserTimeLimit     int64
	limitFlags              uint32
	minimumWorkingSetSize   uintptr
	maximumWorkingSetSize   uintptr
	activeProcessLimit      uint32
	affinity                uintptr
	priorityClass           uint32
	schedulingClass         uint32
	ioInfo                  [6]uint64
	processMemoryLimit      uintptr
	jobMemoryLimit          uintptr
	peakProcessMemoryUsed   uintptr
	peakJobMemoryUsed       uintptr
}

// holdWorkerJob puts the started worker into a job object of its own. Windows kills
// everything in the job when its last handle is closed. The returned function
// closes the only one, and Windows does that itself if this process ends in any
// other way.
//
// The worker runs for a moment before it is in the job, but it starts no
// processes. Windows can refuse the job, for example when the worker has ended
// already or in a sandbox with a job that allows no other. The time limit and an
// interrupt still end the worker then, and only the sudden end of this process
// leaves it running until its file is done.
func holdWorkerJob(cmd *exec.Cmd) func() {
	job, _, _ := createJobObject.Call(0, 0) // No name, and not inherited.
	if job == 0 {
		return func() {}
	}
	limits := jobLimits{limitFlags: jobObjectLimitKillOnJobClose}
	set, _, _ := setInformationJobObject.Call(job, jobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits))
	if set != 0 {
		_ = cmd.Process.WithHandle(func(process uintptr) { _, _, _ = assignProcessToJobObject.Call(job, process) })
	}
	return func() { _ = syscall.CloseHandle(syscall.Handle(job)) }
}
