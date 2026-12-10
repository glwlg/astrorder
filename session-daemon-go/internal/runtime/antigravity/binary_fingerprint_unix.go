//go:build unix

package antigravity

import (
	"fmt"
	"os"
	"syscall"
)

func fileInodeIdentity(info os.FileInfo) string {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
	}
	return ""
}
