//go:build !windows

package git

import "os/exec"

func configureChildProcess(_ *exec.Cmd) {}
