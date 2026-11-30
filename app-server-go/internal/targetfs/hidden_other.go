//go:build !windows

package targetfs

import "io/fs"

func isPlatformHiddenOrSystem(fs.FileInfo) bool {
	return false
}
