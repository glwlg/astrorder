//go:build !windows && !js

package api

import "os/exec"

func hideChildWindow(_ *exec.Cmd) {}
