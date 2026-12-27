//go:build !unix && !windows

package main

import (
	"errors"
	"os"
)

const safeInputSupported = false

// Fail closed until the platform has a race-safe nonblocking regular-file opener.
func openStructureInput(path string) (*os.File, error) {
	return nil, errors.New("safe input opening is not supported on this platform")
}
