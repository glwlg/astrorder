//go:build windows

package sidecar

import (
	"os/exec"
	"syscall"
)

func configureTermChildProcess(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
