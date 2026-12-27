//go:build linux

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdf"
)

func TestStructureFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe.pdf")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	var out, log bytes.Buffer
	// Check the worker's FIFO refusal without timing subprocess initialization.
	// TestStructureNonblockingOpen independently guards against a blocking open.
	if code := runStructureWorker(path, &out, &log); code != ExitUnreadable || out.Len() != 0 || !strings.Contains(log.String(), "regular file") {
		t.Fatalf("FIFO code=%d stdout=%q stderr=%q", code, out.String(), log.String())
	}
}

// Independently test the replacement-FIFO opener under an external watchdog.
// No timing race is needed to cover the gap between preflight Stat and open.
func TestStructureNonblockingOpen(t *testing.T) {
	if path := os.Getenv("UACHECK_TEST_OPEN_STRUCTURE_FIFO"); path != "" {
		ready := os.NewFile(3, "opener-ready")
		if _, err := ready.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		if err := ready.Close(); err != nil {
			t.Fatal(err)
		}
		f, err := openStructureInput(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.Mode().IsRegular() {
			t.Fatalf("wrong FIFO descriptor: %v", err)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "replacement.pdf")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	readyReader, readyWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readyReader.Close()
	defer readyWriter.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStructureNonblockingOpen$")
	cmd.Env = append(os.Environ(), "UACHECK_TEST_OPEN_STRUCTURE_FIFO="+path)
	cmd.ExtraFiles = []*os.File{readyWriter}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = readyWriter.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ready := make(chan error, 1)
	go func() {
		var signal [1]byte
		_, err := io.ReadFull(readyReader, signal[:])
		if err == nil && signal[0] != 1 {
			err = fmt.Errorf("unexpected readiness signal: %d", signal[0])
		}
		ready <- err
	}()
	// Authority initialization can be slow under race instrumentation and package
	// load. Bound it separately so it cannot consume the opener watchdog.
	startup := time.NewTimer(2 * time.Minute)
	defer startup.Stop()
	select {
	case err := <-ready:
		if err != nil {
			cancel()
			t.Fatalf("opener child readiness failed: %v, %v\n%s", err, <-done, output.String())
		}
	case <-startup.C:
		cancel()
		t.Fatalf("opener child startup timed out: %v\n%s", <-done, output.String())
	}
	startup.Stop()
	// Include the race runtime's exit delay, but still fail a blocking FIFO open.
	watchdog := time.NewTimer(10 * time.Second)
	defer watchdog.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("nonblocking opener failed: %v\n%s", err, output.String())
		}
	case <-watchdog.C:
		cancel()
		t.Fatalf("nonblocking opener timed out: %v\n%s", <-done, output.String())
	}
}

func TestStructureOversizedInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sparse.pdf")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(pdf.DefaultLimits().Bytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	var out, log bytes.Buffer
	if code := runStructure([]string{path}, &out, &log, testWorkerInvocation); code != ExitUnreadable || out.Len() != 0 || !strings.Contains(log.String(), "byte limit") {
		t.Fatalf("oversized code=%d stdout=%q stderr=%q", code, out.String(), log.String())
	}
}
