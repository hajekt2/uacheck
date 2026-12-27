//go:build !unix

package raster

import "os"

// cacheOwnedByEffectiveUser cannot read a file owner on this platform, so the
// directory and mode test is the whole private-directory check.
func cacheOwnedByEffectiveUser(os.FileInfo) bool { return true }
