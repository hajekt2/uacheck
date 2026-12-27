//go:build unix

package main

import (
	"os"
	"syscall"
)

const safeInputSupported = true

// O_NONBLOCK avoids hanging if a checked path becomes a FIFO before open.
func openStructureInput(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
