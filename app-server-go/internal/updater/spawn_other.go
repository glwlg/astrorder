//go:build !windows

package updater

import (
	"os/exec"

	"astrorder.dev/app-server/internal/lifecycle"
)

func startIndependentProcess(buildCmd func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := buildCmd()
	if err := lifecycle.ConfigureIndependentProcess(cmd); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}
