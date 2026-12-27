//go:build !linux

package main

import "math"

// Only Linux control groups are read. GOMEMLIMIT works everywhere.
func containerMemoryLimit() int64 { return math.MaxInt64 }
