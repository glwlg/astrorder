//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"runtime"
)

func getAutostartStatus() (available bool, enabled bool) {
	return false, false
}

func setAutostartEnabled(_ bool) error {
	return errors.New("开机自启目前仅支持 Windows")
}

func openBrowserURL(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	default:
		return exec.Command("xdg-open", target).Start()
	}
}
