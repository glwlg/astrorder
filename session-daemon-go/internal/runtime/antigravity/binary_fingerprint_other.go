//go:build !unix

package antigravity

import "os"

func fileInodeIdentity(os.FileInfo) string {
	return ""
}
