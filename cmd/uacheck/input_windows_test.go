//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"unsafe"
)

func windowsLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); errors.Is(err, syscall.ERROR_PRIVILEGE_NOT_HELD) {
		t.Skip("links need Developer Mode or an administrator")
	} else if err != nil {
		t.Fatal(err)
	}
}

func TestInputWindowsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.pdf")
	if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := openStructureInput(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Rename(path, path+".old"); err != nil {
		t.Errorf("the open file cannot be renamed: %v", err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "text" {
		t.Errorf("%q, %v", data, err)
	}
}

func TestInputWindowsLinks(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	if err := os.WriteFile(at("a.pdf"), []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"relative.pdf": "a.pdf", "absolute.pdf": at("a.pdf"), "twice.pdf": "relative.pdf",
		"broken.pdf": "gone.pdf", "directory.pdf": dir, "loop.pdf": "loop.pdf",
		"device.pdf": `\\.\NUL`, "pipe.pdf": `\\.\pipe\uacheck-test`, "second.pdf": "device.pdf",
	} {
		windowsLink(t, target, at(link))
	}
	for _, name := range []string{"relative.pdf", "absolute.pdf", "twice.pdf"} {
		if data, err := readStructureInput(at(name)); err != nil || string(data) != "text" {
			t.Errorf("%s: %q, %v", name, data, err)
		}
	}
	for _, name := range []string{"directory.pdf", "device.pdf", "pipe.pdf", "second.pdf"} {
		if _, err := readStructureInput(at(name)); !errors.Is(err, errNotRegular) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := readStructureInput(at("broken.pdf")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("broken link: %v", err)
	}
	if _, err := readStructureInput(at("loop.pdf")); err == nil {
		t.Error("a link to itself was read")
	}
}

// openPipe makes a pipe that nobody serves.
func openPipe(t *testing.T) string {
	t.Helper()
	path := fmt.Sprintf(`\\.\pipe\uacheck-test-%d`, os.Getpid())
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	const duplex, instances = 3, 255
	pipe, _, err := kernel32.NewProc("CreateNamedPipeW").Call(uintptr(unsafe.Pointer(name)), duplex, 0, instances, 512, 512, 0, 0)
	if syscall.Handle(pipe) == syscall.InvalidHandle {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.CloseHandle(syscall.Handle(pipe)) })
	return path
}

// The name is refused first. The handle is refused too, for a path that became a
// device or a pipe after that.
func TestInputWindowsDevice(t *testing.T) {
	for _, path := range []string{openPipe(t), `\\.\NUL`} {
		for name, open := range map[string]func(string) (*os.File, error){"name": openStructureInput, "handle": openDiskFile} {
			if f, err := open(path); !errors.Is(err, errNotRegular) {
				_ = f.Close()
				t.Errorf("%s of %s: %v", name, path, err)
			}
		}
	}
	for _, stat := range []func(string) (os.FileInfo, error){statInput, lstatInput} {
		if _, err := stat("NUL"); !errors.Is(err, errNotRegular) {
			t.Errorf("stat: %v", err)
		}
	}
	if f, err := openDiskFile(t.TempDir()); err == nil {
		_ = f.Close()
		t.Error("a directory was opened")
	}
}

func TestWindowsDeviceIsNoDirectory(t *testing.T) {
	var refused []string
	w := walk{
		ctx:  t.Context(),
		file: func(path string) error { t.Errorf("found %s", path); return nil },
		link: func(path string) { t.Errorf("link %s", path) },
		unreadable: func(dir string, err error) {
			if !errors.Is(err, errDeviceName) {
				t.Errorf("%s: %v", dir, err)
			}
			refused = append(refused, dir)
		},
	}
	names := []string{"NUL", `\\.\pipe\`}
	for _, dir := range names {
		if err := w.directory(dir); err != nil {
			t.Error(err)
		}
	}
	if !slices.Equal(refused, names) {
		t.Errorf("refused %q", refused)
	}
}

func TestInputWindowsClosesRefusedHandles(t *testing.T) {
	handles := func() uint32 {
		var count uint32
		process, err := syscall.GetCurrentProcess()
		if err != nil {
			t.Fatal(err)
		}
		if ok, _, err := kernel32.NewProc("GetProcessHandleCount").Call(uintptr(process), uintptr(unsafe.Pointer(&count))); ok == 0 {
			t.Fatal(err)
		}
		return count
	}
	const opens = 1000
	before := handles()
	for range opens {
		if _, err := openDiskFile(`\\.\NUL`); !errors.Is(err, errNotRegular) {
			t.Fatal(err)
		}
	}
	// The Go runtime can open a few of its own meanwhile.
	if after := handles(); after > before+opens/2 {
		t.Errorf("%d handles before, %d after", before, after)
	}
}
