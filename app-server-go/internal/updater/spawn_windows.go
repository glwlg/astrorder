//go:build windows

package updater

import (
	"errors"
	"os/exec"
	"syscall"

	"astrorder.dev/app-server/internal/lifecycle"
)

const (
	winCreateNoWindow        = 0x08000000
	winCreateNewProcessGroup = 0x00000200
)

// startIndependentProcess launches a detached Windows child process using
// lifecycle.ConfigureIndependentProcess (which requests CREATE_BREAKAWAY_FROM_JOB).
// When the parent process runs inside a Job Object that disallows breakaway
// (for example WSL interop, Task Scheduler, or nested Windows terminals),
// CreateProcessW fails with ERROR_ACCESS_DENIED; retry without breakaway while
// preserving CREATE_NO_WINDOW, CREATE_NEW_PROCESS_GROUP, and any custom CmdLine.
func startIndependentProcess(buildCmd func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := buildCmd()
	savedCmdLine := ""
	if cmd.SysProcAttr != nil {
		savedCmdLine = cmd.SysProcAttr.CmdLine
	}
	if err := lifecycle.ConfigureIndependentProcess(cmd); err != nil {
		return nil, err
	}
	if savedCmdLine != "" {
		cmd.SysProcAttr.CmdLine = savedCmdLine
	}
	err := cmd.Start()
	if err == nil {
		return cmd, nil
	}
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return nil, err
	}

	fallback := buildCmd()
	if fallback.SysProcAttr == nil {
		fallback.SysProcAttr = &syscall.SysProcAttr{}
	}
	fallback.SysProcAttr.HideWindow = true
	fallback.SysProcAttr.CreationFlags = winCreateNoWindow | winCreateNewProcessGroup
	if savedCmdLine != "" {
		fallback.SysProcAttr.CmdLine = savedCmdLine
	}
	if retryErr := fallback.Start(); retryErr != nil {
		return nil, retryErr
	}
	return fallback, nil
}
