//go:build unix && !linux

package main

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Opening a pipe that nobody writes to returns at once, and the pipe is refused.
func TestInputPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe.pdf")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readStructureInput(path); !errors.Is(err, errNotRegular) {
		t.Errorf("read: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		f, err := openStructureInput(path) // Without the check before it.
		if err == nil {
			err = f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the open waits for a writer")
	}
}
