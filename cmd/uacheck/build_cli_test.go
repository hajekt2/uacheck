package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Keep the binary alive until every test and parallel subtest has finished.
// Worker subprocesses use the same TestMain but never request a CLI build.
var validationCLI struct {
	once      sync.Once
	dir, path string
	err       error
}

func TestMain(m *testing.M) {
	// A test binary has no worker entrypoint: without this exit a spawned
	// "worker" would run the whole suite again.
	if isWorkerRoute(os.Args) {
		fmt.Fprintln(os.Stderr, "test binary has no worker entrypoint")
		os.Exit(1)
	}
	code := m.Run()
	if validationCLI.dir != "" {
		if err := os.RemoveAll(validationCLI.dir); err != nil {
			fmt.Fprintln(os.Stderr, "remove test CLI:", err)
			code = 1
		}
	}
	os.Exit(code)
}

// Shared by native process-boundary tests; no external validator is involved.
// Build the unchanged product once per package process, on first use.
func buildValidationCLI(t *testing.T) string {
	t.Helper()
	validationCLI.once.Do(func() {
		validationCLI.dir, validationCLI.err = os.MkdirTemp("", "uacheck-cli-*")
		if validationCLI.err != nil {
			return
		}
		validationCLI.path = filepath.Join(validationCLI.dir, "uacheck")
		if runtime.GOOS == "windows" {
			validationCLI.path += ".exe" // Without it Windows does not find the program.
		}
		// The compiler can be slow on a busy machine with an empty cache.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "build", "-o", validationCLI.path, ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			validationCLI.err = fmt.Errorf("build CLI: %w %s", err, out)
		}
	})
	if validationCLI.err != nil {
		t.Fatal(validationCLI.err)
	}
	return validationCLI.path
}

// completedCheck reports whether the command could check the file, whatever it found.
func completedCheck(err error) bool {
	var exit *exec.ExitError
	return err == nil || errors.As(err, &exit) && (exit.ExitCode() == ExitFindings || exit.ExitCode() == ExitIncomplete)
}
