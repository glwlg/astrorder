//go:build !windows

package bots

import "os/exec"

func configureHiddenChildProcess(*exec.Cmd) {}
