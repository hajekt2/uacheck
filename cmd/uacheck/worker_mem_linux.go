//go:build linux

package main

import (
	"io/fs"
	"math"
	"os"
	"path"
	"strconv"
	"strings"
)

func containerMemoryLimit() int64 { return cgroupMemoryLimit(os.DirFS("/")) }

// cgroupMemoryLimit is the smallest memory limit of the control group of this
// process and of the groups above it, or math.MaxInt64 if none can be read. root
// is the root of the file system.
func cgroupMemoryLimit(root fs.FS) int64 {
	limit := int64(math.MaxInt64)
	groups, err := fs.ReadFile(root, "proc/self/cgroup")
	if err != nil {
		return limit
	}
	for line := range strings.Lines(string(groups)) {
		// hierarchy:controllers:path. Version 2 is hierarchy 0 without controllers.
		fields := strings.SplitN(strings.TrimSuffix(line, "\n"), ":", 3)
		if len(fields) != 3 {
			continue
		}
		var top, file string
		switch {
		case fields[0] == "0" && fields[1] == "":
			top, file = "sys/fs/cgroup", "memory.max"
		case strings.Contains(","+fields[1]+",", ",memory,"):
			top, file = "sys/fs/cgroup/memory", "memory.limit_in_bytes"
		default:
			continue
		}
		// A container can see the path of the host while only its own group is
		// mounted, at the top. Looking at every level finds that one too.
		for group := path.Clean("/" + fields[2]); ; group = path.Dir(group) {
			data, err := fs.ReadFile(root, path.Join(top, group, file))
			if err == nil {
				// Version 2 says "max" and version 1 a number near 1<<63 for no limit.
				n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
				if err == nil && n > 0 && n < 1<<60 {
					limit = min(limit, n)
				}
			}
			if group == "/" {
				break
			}
		}
	}
	return limit
}
