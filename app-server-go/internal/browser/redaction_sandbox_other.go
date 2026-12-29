//go:build !windows

package browser

import "os/exec"

func configureHiddenSandboxCmd(_ *exec.Cmd) {}
