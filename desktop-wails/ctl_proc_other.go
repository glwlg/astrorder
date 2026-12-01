//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

func configureCtlCommand(_ *exec.Cmd) {}

func configureIndependentCtlCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
}
