//go:build !darwin

package main

import "github.com/wailsapp/wails/v3/pkg/application"

func desktopMacOptions() application.MacOptions {
	return application.MacOptions{}
}

func installPlatformMenus(_ *application.App, _ *ShellService) {}

func applyPlatformMainWindowOptions(opts *application.WebviewWindowOptions) {
	opts.Frameless = true
}

func applyPlatformCapsuleWindowOptions(_ *application.WebviewWindowOptions) {}

func configureSystemTray(tray *application.SystemTray, show func()) {
	tray.SetIcon(trayIcon)
	tray.SetDarkModeIcon(trayDarkIcon)
	tray.OnClick(show)
	tray.OnDoubleClick(show)
}
