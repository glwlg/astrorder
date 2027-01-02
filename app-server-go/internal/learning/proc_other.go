//go:build !windows

package learning

import "os/exec"

func configureSubprocess(_ *exec.Cmd) {}
