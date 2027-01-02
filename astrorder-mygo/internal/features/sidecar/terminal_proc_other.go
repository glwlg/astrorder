//go:build !windows

package sidecar

import "os/exec"

func configureTermChildProcess(_ *exec.Cmd) {}
