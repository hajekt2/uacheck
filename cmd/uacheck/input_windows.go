//go:build windows

package main

import (
	"os"
	"syscall"
)

const safeInputSupported = true

// securityAnonymous (SECURITY_SQOS_PRESENT with SECURITY_ANONYMOUS) keeps the server
// of a pipe from acting as this user, should a checked path become a pipe.
const securityAnonymous = 0x00100000

// openStructureInput opens a regular file, also through a link. Devices and pipes
// are refused by name before the open. If the path becomes one after that, the open
// itself does not wait for the other end of a pipe, as it does for a Unix FIFO, and
// openDiskFile refuses the handle before anything is read.
func openStructureInput(path string) (*os.File, error) {
	if err := refuseDevice(path); err != nil {
		return nil, err
	}
	return openDiskFile(path)
}

// openDiskFile opens a path and closes it again unless it is a regular file.
// Sharing everything lets other programs write, rename and delete the file
// meanwhile, as on Unix.
func openDiskFile(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL|securityAnonymous, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if kind, err := syscall.GetFileType(handle); err != nil || kind != syscall.FILE_TYPE_DISK {
		_ = syscall.CloseHandle(handle)
		return nil, errNotRegular
	}
	f := os.NewFile(uintptr(handle), path)
	// The handle of a whole disk is of the same type, but has no file information.
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errNotRegular
	}
	return f, nil
}
