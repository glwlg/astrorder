//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// isNativeAstrorderPeerRunning checks whether another process named Astrorder
// (primary native MyGo client) is currently alive on macOS or Linux.
func isNativeAstrorderPeerRunning() bool {
	selfPID := os.Getpid()
	if runtime.GOOS == "linux" {
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return false
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			pid, err := strconv.Atoi(ent.Name())
			if err != nil || pid == selfPID {
				continue
			}
			raw, err := os.ReadFile(filepath.Join("/proc", ent.Name(), "comm"))
			if err != nil {
				continue
			}
			name := strings.TrimSpace(string(raw))
			if strings.EqualFold(name, "Astrorder") || strings.EqualFold(name, "Astrorder.exe") {
				return true
			}
		}
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pgrep", "-x", "Astrorder").Output()
	if err != nil {
		return false
	}
	for _, field := range strings.Fields(string(out)) {
		if pid, convErr := strconv.Atoi(field); convErr == nil && pid != selfPID {
			return true
		}
	}
	return false
}
