//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

func registerSessionNotificationsPlatform(_ *application.WebviewWindow) {}

func refreshScreensPlatform(_ *application.App) {}

func forgetWindowDisplayState(_ *application.WebviewWindow) {}

func markWindowDisplayDirty(_ *application.WebviewWindow) {}

func nudgeWebView2Bounds(_ *application.WebviewWindow) {}

func nudgeWebView2BoundsIfDirty(_ *application.WebviewWindow) {}

func adaptStandardWindowPlatform(_ *application.App, _ *application.WebviewWindow, _, _ int, _ bool) {}
