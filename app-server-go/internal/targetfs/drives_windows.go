//go:build windows

package targetfs

import (
	"syscall"
	"unsafe"
)

var (
	kernel32DLL            = syscall.NewLazyDLL("kernel32.dll")
	procGetLogicalDrives   = kernel32DLL.NewProc("GetLogicalDrives")
	procGetDriveTypeW      = kernel32DLL.NewProc("GetDriveTypeW")
)

const (
	driveRemovable = 2
	driveFixed     = 3
	driveRemote    = 4
	driveRAMDisk   = 6
)

// LocalBrowseRoots returns mounted local drive roots (excluding empty optical
// drives) for unrestricted desktop folder browsing on Windows.
func LocalBrowseRoots() []string {
	mask, _, _ := procGetLogicalDrives.Call()
	if mask == 0 {
		return nil
	}
	roots := make([]string, 0, 8)
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		drive := string(rune('A'+i)) + `:\`
		ptr, err := syscall.UTF16PtrFromString(drive)
		if err != nil {
			continue
		}
		driveType, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(ptr)))
		switch driveType {
		case driveFixed, driveRemovable, driveRemote, driveRAMDisk:
			roots = append(roots, drive)
		}
	}
	return roots
}
