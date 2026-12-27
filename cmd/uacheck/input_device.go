package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// statInput and lstatInput are os.Stat and os.Lstat for a path that a user or a
// directory names. On Windows both can open what the path names, and opening a
// device can have an effect, so a device is refused by its name first.
func statInput(path string) (os.FileInfo, error) {
	if err := refuseDevice(path); err != nil {
		return nil, err
	}
	return os.Stat(path)
}

func lstatInput(path string) (os.FileInfo, error) {
	if runtime.GOOS == "windows" && namesWindowsDevice(path) {
		return nil, errNotRegular
	}
	return os.Lstat(path)
}

// maxInputLinks is how many links Windows follows for one path.
const maxInputLinks = 63

// refuseDevice returns errNotRegular when a path names a Windows device or pipe, by
// itself or through links in its last part. It opens nothing that can be a device.
// Other systems have no such names. A link can change afterwards, so the opener
// still has to look at what it opened.
func refuseDevice(path string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	for range maxInputLinks {
		if namesWindowsDevice(path) {
			return errNotRegular
		}
		target, err := os.Readlink(path)
		if err != nil || target == "" {
			return nil // No link. What else can be wrong is for the caller to find.
		}
		switch {
		case filepath.IsAbs(target) || namesWindowsDevice(target):
			path = target
		case os.IsPathSeparator(target[0]):
			path = filepath.VolumeName(path) + target
		default:
			path = filepath.Join(filepath.Dir(path), target)
		}
	}
	return nil
}

// namesWindowsDevice reports whether Windows can take a path for something other
// than a file on a disk or a share: a path in a device namespace, a named pipe or
// mailslot of any computer, or a reserved name such as NUL. It goes by the text
// alone, so it works, and is tested, on every system.
//
// It refuses more than it has to. NUL.pdf is a device up to Windows 10 and can be
// a file on Windows 11.
func namesWindowsDevice(path string) bool {
	path = strings.ReplaceAll(path, "/", `\`)
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '\\' })
	if len(parts) == 0 {
		return false
	}
	switch {
	case strings.HasPrefix(path, `\??`):
		return true
	case !strings.HasPrefix(path, `\\`):
	case parts[0] == ".":
		return true
	case parts[0] == "?":
		// Only a path on a drive, a volume or a share, and ".." could lead out of it.
		if len(parts) < 2 || slices.Contains(parts, "..") {
			return true
		}
		switch root := strings.ToUpper(parts[1]); {
		case root == "UNC":
			if len(parts) < 3 || pipeShare(parts[3:]) {
				return true
			}
		case !(len(root) == 2 && root[1] == ':') && !strings.HasPrefix(root, "VOLUME{"):
			return true
		case len(parts) == 2 && !strings.HasSuffix(path, `\`):
			return true // The raw disk. With a separator at the end it is the root directory.
		}
	case pipeShare(parts[1:]):
		return true
	}
	for len(parts) > 1 && parts[len(parts)-1] == "." {
		parts = parts[:len(parts)-1]
	}
	return reservedWindowsName(parts[len(parts)-1])
}

// pipeShare reports whether the parts of a network path after its server lead to
// pipes or mailslots instead of files.
func pipeShare(parts []string) bool {
	for _, part := range parts {
		switch strings.ToUpper(strings.TrimRight(part, " .")) {
		case "": // Windows leaves "." out, and ".." does not lead above the share.
			continue
		case "PIPE", "MAILSLOT", "IPC$":
			return true
		}
		return false
	}
	return false
}

// reservedWindowsName reports whether the last part of a path is a DOS device name.
// Windows ignores the case, spaces at the end, and what follows a dot or colon.
func reservedWindowsName(name string) bool {
	if len(name) >= 2 && name[1] == ':' {
		name = name[2:] // C:NUL is NUL.
	}
	if end := strings.IndexAny(name, ".:"); end >= 0 {
		name = name[:end]
	}
	name = strings.ToUpper(strings.TrimRight(name, " "))
	switch name {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	number, found := strings.CutPrefix(name, "COM")
	if !found {
		number, found = strings.CutPrefix(name, "LPT")
	}
	return found && slices.Contains([]string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³"}, number)
}
