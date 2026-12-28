//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

const (
	winCreateNoWindow        = 0x08000000
	winCreateNewProcessGroup = 0x00000200
)

func configureCtlCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow,
	}
}

func configureIndependentCtlCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow | winCreateNewProcessGroup,
	}
}

func configureDetachedGUICommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winCreateNewProcessGroup,
	}
}
