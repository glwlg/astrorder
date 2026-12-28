//go:build !windows && !js

package perf

import (
	"os"
	"strconv"
	"strings"
)

// readProcessMemoryMB reads resident set size from /proc/self/statm when available (Linux).
func readProcessMemoryMB() (workingSetMB, privateMB float64) {
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0, 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0, 0
	}
	rssPages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0, 0
	}
	pageSize := uint64(os.Getpagesize())
	const mb = 1024.0 * 1024.0
	rssMB := float64(rssPages*pageSize) / mb
	if len(fields) >= 3 {
		if sharedPages, sErr := strconv.ParseUint(fields[2], 10, 64); sErr == nil && rssPages >= sharedPages {
			return rssMB, float64((rssPages-sharedPages)*pageSize) / mb
		}
	}
	return rssMB, rssMB
}
