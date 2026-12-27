package main

import (
	"errors"
	"io"
	"os"

	"ua1.dev/uacheck/internal/pdf"
)

var (
	errInputTooLarge = errors.New("input byte limit exceeded")
	errNotRegular    = errors.New("input must be a regular file")
	errDeviceName    = errors.New("the name is that of a Windows device")
)

// Preflight plus descriptor validation rejects FIFOs/devices, including a path
// changed between Stat and open. Parent process cancellation bounds file I/O.
func readStructureInput(path string) ([]byte, error) {
	return readRegularFileInput(path, pdf.DefaultLimits().Bytes, openStructureInput)
}

// Callers choose leaf-symlink policy at open; descriptor and byte checks remain
// shared. The preflight is not a race-safe substitute for opener flags.
func readRegularFileInput(path string, limit int64, open func(string) (*os.File, error)) ([]byte, error) {
	info, err := statInput(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	if info.Size() > limit {
		return nil, errInputTooLarge
	}
	f, err := open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	if info.Size() > limit {
		return nil, errInputTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errInputTooLarge
	}
	return data, nil
}
