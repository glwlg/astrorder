//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

func desktopWindowsOptions(_ string) (application.WindowsOptions, error) {
	return application.WindowsOptions{}, nil
}
