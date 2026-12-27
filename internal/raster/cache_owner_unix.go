//go:build unix

package raster

import (
	"os"
	"syscall"
)

// cacheOwnedByEffectiveUser reports whether the file's owner is the effective
// user. Only a Unix filesystem carries an owner, so this is the build that checks
// it; cache_owner_other.go is the build without it.
func cacheOwnedByEffectiveUser(info os.FileInfo) bool {
	owned, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return int(owned.Uid) == os.Geteuid()
}
