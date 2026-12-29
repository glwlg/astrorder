//go:build windows

package main

import (
	"log"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// isNativeAstrorderPeerRunning checks whether another Windows process named
// Astrorder.exe (the primary native MyGo desktop edition) is currently alive.
// Uses Toolhelp32 directly (zero subprocess spawning, zero console flicker).
// Fails safe (returns true) if process enumeration fails so exiting Wails
// never accidentally kills the shared big kernel when peer state is uncertain.
func isNativeAstrorderPeerRunning() bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		log.Printf("warning: failed to inspect peer Astrorder.exe processes on exit (preserving shared app-server): %v", err)
		return true
	}
	defer windows.CloseHandle(snap)

	selfPID := uint32(os.Getpid())
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return false
	}
	for {
		if entry.ProcessID != selfPID {
			exeName := windows.UTF16ToString(entry.ExeFile[:])
			if strings.EqualFold(exeName, "Astrorder.exe") {
				return true
			}
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return false
}
