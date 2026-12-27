package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The names are only text here, so every system tests them.
func TestInputWindowsDeviceNames(t *testing.T) {
	for _, path := range []string{
		"CON", "con", "PRN", "AUX", "NUL", "nul", "COM1", "com9", "LPT1", "lpt9", "COM¹", "LPT³", "CONIN$", "conout$",
		"NUL.pdf", "con.tar.pdf", "NUL:", "COM1:9600", "NUL ", "NUL .pdf", "aux. ",
		`C:NUL`, `C:\set\NUL`, `C:/set/nul.pdf`, `.\CON`, `set\COM3.pdf`, `\NUL`, `NUL\.`, `NUL\`,
		`\\server\share\NUL.pdf`, `\\?\C:\set\NUL.pdf`,
		// Device namespaces, in each spelling that Windows accepts.
		`\\.\pipe\name`, `\\.\PIPE\name.pdf`, `//./pipe/name`, `/\./pipe/name`, `\\.\COM10`, `\\.\PhysicalDrive0`, `\\.\C:`, `\\.\C:\a.pdf`, `\\.`, `\\.\`,
		`\\?\pipe\name`, `\\?\PIPE\name.pdf`, `//?/pipe/name`, `\\?\GLOBALROOT\Device\NamedPipe\name`, `\\?\C:`, `//?/C:`, `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}`, `\\?\UNC\`, `\\?\pipe\`, `\\?`, `\\?\`,
		`//?/C:/../pipe/name`, `\??\pipe\name`, `\??\C:\a.pdf`,
		// The pipes and mailslots of a computer.
		`\\server\pipe\name`, `\\localhost\PIPE\name.pdf`, `//server/pipe/name`, `\\server\\pipe\name`, `\\server\.\pipe\name`, `\\server\pipe.\name`,
		`\\server\mailslot\name`, `\\server\IPC$\name`, `\\?\UNC\server\pipe\name`, `\\?\unc\server\IPC$\name`,
	} {
		if !namesWindowsDevice(path) {
			t.Errorf("%q is taken for a file", path)
		}
	}
	for _, path := range []string{
		"", ".", "..", `\`, `\\`, "a.pdf", ".pdf", "console.pdf", "CON1.pdf", "null.pdf", "COM.pdf", "COM0.pdf", "COM10.pdf", "COMA.pdf", "LPT.pdf", "a.NUL", "NUL-1.pdf", "x NUL.pdf",
		`C:`, `C:\`, `C:a.pdf`, `C:\set\a.pdf`, `C:/set/a.pdf`, `..\set\a.pdf`, `C:\pipe\a.pdf`, `pipe\a.pdf`, `C:\aux\a.pdf`,
		`\\server\share\a.pdf`, `\\server\share\pipe\a.pdf`, `\\pipe\share\a.pdf`, `\\server\pipeline\a.pdf`,
		`\\?\C:\set\a.pdf`, `\\?\UNC\server\share\a.pdf`, `\\?\Volume{0}\a.pdf`,
		// Root directories. os.Readlink gives the second one for a volume mounted in a directory.
		`\\?\C:\`, `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\`, `//?/C:/`, `\\?\volume{0}\`,
	} {
		if namesWindowsDevice(path) {
			t.Errorf("%q is taken for a device", path)
		}
	}
}

// Such a name is an ordinary one elsewhere.
func TestInputDeviceNameIsFileElsewhere(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the name is a device here")
	}
	path := filepath.Join(t.TempDir(), "NUL.pdf")
	if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := readStructureInput(path); err != nil || string(data) != "text" {
		t.Errorf("%q, %v", data, err)
	}
	if _, err := lstatInput(path); err != nil {
		t.Error(err)
	}
}
