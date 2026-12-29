//go:build windows

package browser

import (
	"os/exec"
	"syscall"
)

func configureHiddenSandboxCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
}
