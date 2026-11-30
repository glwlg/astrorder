//go:build windows

package targetfs

import (
	"io/fs"
	"syscall"
)

func isPlatformHiddenOrSystem(info fs.FileInfo) bool {
	if info == nil {
		return false
	}
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || attrs == nil {
		return false
	}
	const mask = syscall.FILE_ATTRIBUTE_HIDDEN | syscall.FILE_ATTRIBUTE_SYSTEM
	return attrs.FileAttributes&mask != 0
}
