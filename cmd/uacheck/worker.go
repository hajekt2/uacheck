package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const maxWorkerJSON = 128 << 20
const maxWorkerStderr = 64 << 10

// The worker routes each read one document and then exit, so their garbage
// collector can trade memory for CPU: a larger heap target keeps the young
// objects one document produces out of the collector's path, and a read
// allocates far more than the report keeps. No result depends on these values:
// they decide when the collector runs, never what a check reads.
//
// The soft memory limit bounds what that costs. A larger fixed one saves little
// time on ordinary documents, but many of them would use all of it. A document
// that keeps more than the limit in use would then collect all the time, so for
// those followLiveHeap raises it.
//
// It raises it to maxWorkerMemoryLimit at most, which is enough for ordinary documents.
// Without that maximum a file of 8 MB with very many long texts takes more than 8 GB. With
// it such a file is slow again, so that its time limit ends it before that.
// It is no bound: what a document keeps in use can grow past it.
//
// memoryCeiling lowers both values where the user or the system allows less.
const (
	workerGCPercent      = 400
	workerMemoryLimit    = 512 << 20
	maxWorkerMemoryLimit = 2 << 30
	// With less than this each, many jobs collect so much that ordinary files
	// reach their time limit.
	minContainerShare = 128 << 20
)

// tuneWorkerGC applies the worker collector setting, once, at worker start and
// before the document is read. Every route that is not a worker keeps the runtime
// default, so a short command and the parent of a check are unchanged.
func tuneWorkerGC() {
	jobs := workerJobs(os.Getenv(workerJobsEnv))
	// Before the first change the runtime holds GOMEMLIMIT, or math.MaxInt64.
	ceiling := memoryCeiling(debug.SetMemoryLimit(-1), containerMemoryLimit(), jobs)
	debug.SetGCPercent(workerGCPercent)
	debug.SetMemoryLimit(min(workerMemoryLimit, ceiling))
	followLiveHeap(ceiling)
}

// memoryCeiling is the most that the soft memory limit of a worker may be: the
// smallest of maxWorkerMemoryLimit, GOMEMLIMIT and the share of this worker in
// the memory limit of the container. GOMEMLIMIT and the container limit are
// math.MaxInt64 when they are not set.
//
// The share is four fifths of the container limit, divided by the workers that
// run at the same time, but at least minContainerShare where the four fifths are
// that much. The last fifth is for what the Go limit does not count, such as the
// program itself and the parent process. GOMEMLIMIT is neither divided nor
// raised: it is the user's limit of one process.
func memoryCeiling(goLimit, container int64, jobs int) int64 {
	if container < math.MaxInt64 {
		all := container / 5 * 4
		container = min(max(all/int64(max(jobs, 1)), minContainerShare), all)
	}
	return min(maxWorkerMemoryLimit, goLimit, container)
}

// workerJobs reads the value of workerJobsEnv. Anything but a positive number is
// one job: Atoi gives the largest int for one that is out of range.
func workerJobs(value string) int {
	jobs, err := strconv.Atoi(value)
	if err != nil || jobs < 1 {
		return 1
	}
	return jobs
}

// followLiveHeap raises the soft memory limit when memoryLimitFor asks for more than it
// is, for the memory that the last collection found in use. It arranges to look again.
func followLiveHeap(ceiling int64) {
	live := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(live)
	if enough := memoryLimitFor(live[0].Value.Uint64(), ceiling); enough > debug.SetMemoryLimit(-1) {
		debug.SetMemoryLimit(enough)
	}
	// Nothing refers to the new object, so its cleanup runs some time after a later
	// collection. Go does not promise when, or that it does. A late one only means that
	// the limit stays low for longer.
	runtime.AddCleanup(new(*int), followLiveHeap, ceiling)
}

// memoryLimitFor is one and a half times the memory in use, up to the ceiling. The half
// is enough to stop the constant collecting: twice as much costs more memory and saves
// hardly any time.
func memoryLimitFor(inUse uint64, ceiling int64) int64 {
	return int64(min(inUse/2*3, uint64(ceiling)))
}

// isWorkerRoute reports whether this process is one of the worker routes, whose
// whole job is the one path that they were handed. The parent of a check is
// not a worker route: it spawns one and publishes its output.
func isWorkerRoute(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[1] {
	case checkWorkerArg, structureWorkerArg, contentStructureWorkerArg, inspectWorkerArg:
		return true
	}
	return false
}

// workerDeadlineEnv tells a worker when its parent will stop it.
const workerDeadlineEnv = "UACHECK_WORKER_DEADLINE"

// workerJobsEnv tells a worker how many workers run at the same time.
const workerJobsEnv = "UACHECK_WORKER_JOBS"

// jobsKey holds that number in the context of a run that can have several workers.
type jobsKey struct{}

// workerContext returns a context that ends when the parent stops this worker.
func workerContext() (context.Context, context.CancelFunc) {
	deadline, err := time.Parse(time.RFC3339Nano, os.Getenv(workerDeadlineEnv))
	if err != nil {
		return context.WithCancel(context.Background()) // Started by hand.
	}
	return context.WithDeadline(context.Background(), deadline)
}

type workerInvocation func(path string) (program string, args []string, err error)

// workerRun is how one worker process ended.
type workerRun struct {
	// code is the exit code for the command. output is complete only with ExitOK.
	code   int
	output []byte
	// log is what the worker wrote to stderr, at most maxWorkerStderr bytes.
	log []byte
	// problem says why there is no output.
	problem string
	// failed means that the worker itself ended with an error, so log explains more
	// than problem does.
	failed bool
	// cancelled means that the command stopped the worker, not its deadline.
	cancelled bool
}

const (
	// outputGrace is how long the command can stay blocked after an interrupt.
	outputGrace = 5 * time.Second
	// lastWordGrace is how long the message about that can take.
	lastWordGrace = time.Second
)

// interruptible returns the context of a whole command, which ends with an
// interrupt. It says so on stderr at once, because the reader of the output can
// hold up everything else. If it still does after outputGrace, or if there is a
// second interrupt, the command ends without the rest. No write can delay that:
// stderr can be the same blocked pipe, and another goroutine can hold its lock.
// The returned function belongs after the last output.
func interruptible(stderr io.Writer, name string) (context.Context, func()) {
	ctx, stop := workerRootContext()
	written, done := make(chan struct{}), make(chan struct{})
	unregister := context.AfterFunc(ctx, func() {
		defer close(done)
		stop() // The next interrupt has its usual effect.
		giveUp := time.AfterFunc(outputGrace, func() {
			said := make(chan struct{})
			go func() {
				defer close(said)
				logLine(stderr, "uacheck %s: stopped: still blocked %s after the interrupt", name, outputGrace)
			}()
			select {
			case <-said:
			case <-time.After(lastWordGrace):
			}
			os.Exit(ExitTimeout)
		})
		defer giveUp.Stop()
		logLine(stderr, "uacheck %s: interrupted: the output may not be complete", name)
		<-written
	})
	return ctx, func() {
		close(written)
		if !unregister() {
			<-done
		}
		stop()
	}
}

// lockedWriter lets several goroutines write whole lines to stderr.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// runWorker runs one worker process on one file, for every command that reads a
// PDF. The deadline is the whole time guard per file: it kills the worker and
// everything it started. The worker is told when that is, so that the contrast
// check can stop drawing pages in time; no other check measures its own work
// against the clock. It starts nothing once parent has ended.
func runWorker(parent context.Context, path string, timeout time.Duration, invocation workerInvocation) workerRun {
	if parent.Err() != nil {
		return workerRun{code: ExitTimeout, problem: "worker cancelled", cancelled: true}
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	unlock := holdWorkerOwnerThread()
	defer unlock()
	program, workerArgs, err := invocation(path)
	if err != nil {
		return workerRun{code: ExitInternal, problem: fmt.Sprintf("locate worker: %v", err)}
	}
	cmd := exec.CommandContext(ctx, program, workerArgs...)
	if deadline, limited := ctx.Deadline(); limited {
		jobs, _ := parent.Value(jobsKey{}).(int)
		cmd.Env = append(os.Environ(), workerDeadlineEnv+"="+deadline.Format(time.RFC3339Nano),
			workerJobsEnv+"="+strconv.Itoa(max(jobs, 1)))
	}
	configureWorkerGroup(cmd)
	cmd.WaitDelay = time.Second
	output := cappedBuffer{limit: maxWorkerJSON, cancel: cancel}
	log := cappedBuffer{limit: maxWorkerStderr, cancel: cancel}
	cmd.Stdout, cmd.Stderr = &output, &log
	if err = cmd.Start(); err == nil {
		release := holdWorkerJob(cmd)
		err = cmd.Wait()
		release()
	}
	run := workerRun{code: ExitInternal, log: log.buffer.Bytes()}
	// Also remove residual descendants after an unexpected worker exit.
	if cleanupErr := stopWorkerGroup(cmd); cleanupErr != nil {
		run.problem = cleanupErr.Error()
		return run
	}
	var exit *exec.ExitError
	switch {
	case output.overflow || log.overflow:
		run.problem = "worker output limit exceeded"
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		// The deadline says nothing about the file, so it has its own exit code.
		run.code, run.problem = ExitTimeout, "per-file timeout exceeded"
	case err != nil && ctx.Err() != nil:
		run.code, run.problem, run.cancelled = ExitTimeout, "worker cancelled", true
	case err != nil:
		run.problem, run.failed = fmt.Sprintf("worker failed: %v", err), true
		if errors.As(err, &exit) {
			switch exit.ExitCode() {
			case ExitUnreadable:
				run.code = ExitUnreadable
			case -1: // A signal ended it. The system does that when memory runs out.
				run.problem += "; memory may have run out: give it more, or check fewer files at the same time (-jobs)"
			}
		}
	case output.buffer.Len() == 0:
		run.problem = "worker returned no JSON"
	default:
		run.code, run.output = ExitOK, output.buffer.Bytes()
	}
	return run
}

// runFileWorker publishes the output of a worker as it is. Nothing reaches
// stdout unless the worker succeeded, so a reader never gets part of a document.
func runFileWorker(path string, timeout time.Duration, stdout, stderr io.Writer, invocation workerInvocation, name string) int {
	stderr = &lockedWriter{w: stderr}
	ctx, end := interruptible(stderr, name)
	defer end()
	run := runWorker(ctx, path, timeout, invocation)
	if run.code == ExitOK && !json.Valid(run.output) {
		run.code, run.problem = ExitInternal, "worker output is not one JSON document"
	}
	explained := (run.code == ExitOK || run.failed) && len(run.log) > 0
	// A worker that cannot read the file says why. Any other end needs problem too:
	// only that says that a signal stopped the worker.
	if run.code != ExitOK && (!explained || run.code != ExitUnreadable) {
		logLine(stderr, "uacheck %s: %s", name, run.problem)
	}
	if explained {
		logLine(stderr, "%s", run.log)
	}
	if run.code != ExitOK {
		return run.code
	}
	n, err := stdout.Write(run.output)
	if err == nil && n != len(run.output) {
		err = io.ErrShortWrite
	}
	if err != nil {
		logLine(stderr, "uacheck %s: write output: %v", name, err)
		return ExitInternal
	}
	return ExitOK
}

// maxLine is more than the longest path with its error.
const maxLine = 8 << 10

// logLine writes one line to stderr. Everything that can hold a path, an argument
// or an error goes through it, because those can hold commands for a terminal.
func logLine(stderr io.Writer, format string, args ...any) {
	fmt.Fprintln(stderr, oneLine(fmt.Sprintf(format, args...), maxLine))
}

// oneLine makes text from a worker or a file name safe for one line on a
// terminal: every run of spaces, line breaks, control and invisible characters
// becomes one space, and at most limit characters stay.
func oneLine(text string, limit int) string {
	words := strings.FieldsFunc(strings.ToValidUTF8(text, "?"), func(r rune) bool {
		return r == ' ' || !unicode.IsPrint(r)
	})
	line := []rune(strings.Join(words, " "))
	if len(line) > limit {
		return string(line[:limit]) + "..."
	}
	return string(line)
}

// Do not embed bytes.Buffer: its promoted ReadFrom would let io.Copy bypass
// Write's cap on subprocess pipes.
type cappedBuffer struct {
	buffer   bytes.Buffer
	limit    int
	overflow bool
	cancel   context.CancelFunc
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buffer.Len() {
		b.overflow = true
		b.cancel()
		return 0, fmt.Errorf("worker output limit exceeded")
	}
	return b.buffer.Write(p)
}
