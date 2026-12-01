//go:build !windows && !darwin

package main

import "errors"

func getStartupSettings(_ bool) (StartupSettings, error) {
	return StartupSettings{Available: false, Enabled: false}, nil
}

func setStartupEnabled(_ bool, _ bool) (StartupSettings, error) {
	return StartupSettings{Available: false, Enabled: false}, errors.New("startup settings are only supported on Windows and macOS")
}

func setClipboardFilesPlatform(_ []string) (bool, error) {
	return false, errors.New("setClipboardFiles is only supported on Windows and macOS")
}

func (s *ShellService) notifyPlatform(_, _ string, _ ...string) (bool, error) {
	return false, errors.New("当前系统不支持桌面通知")
}
