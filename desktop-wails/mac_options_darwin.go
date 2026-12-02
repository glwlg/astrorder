//go:build darwin

package main

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func desktopMacOptions() application.MacOptions {
	return application.MacOptions{
		ActivationPolicy: application.ActivationPolicyRegular,
		ApplicationShouldTerminateAfterLastWindowClosed: false,
	}
}

func installPlatformMenus(app *application.App, service *ShellService) {
	if app == nil {
		return
	}
	// macOS WKWebView requires standard Edit menu roles for Cmd+C/V/X/A/Z to work.
	menu := app.NewMenu()
	appSub := menu.AddSubmenu("星序")
	appSub.Add("关于星序").OnClick(func(*application.Context) {
		_ = service.OpenSettings("about")
	})
	appSub.Add("检查更新…").OnClick(func(*application.Context) {
		_ = service.OpenSettings("about")
	})
	appSub.AddSeparator()
	appSub.Add("设置…").SetAccelerator("CmdOrCtrl+,").OnClick(func(*application.Context) {
		_ = service.OpenSettings("")
	})
	appSub.AddSeparator()
	appSub.AddRole(application.Hide)
	appSub.AddRole(application.HideOthers)
	appSub.AddRole(application.UnHide)
	appSub.AddSeparator()
	appSub.Add("退出星序（后台任务继续运行）").SetAccelerator("CmdOrCtrl+Q").OnClick(func(*application.Context) {
		go service.exitClient()
	})

	menu.AddRole(application.EditMenu)
	menu.AddRole(application.WindowMenu)
	app.Menu.SetApplicationMenu(menu)

	// Reopen main window when user clicks the Dock icon while hidden.
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(_ *application.ApplicationEvent) {
		revealWindow(service.window)
	})

	// When the user quits via Dock right-click -> Quit (bypassing exitClient),
	// still stop the big kernel gracefully so Astrorder.app can be upgraded or
	// moved to Trash cleanly without leaving an orphan astrorder-app process.
	app.Event.OnApplicationEvent(events.Mac.ApplicationWillTerminate, func(_ *application.ApplicationEvent) {
		if service == nil || service.ctl == nil {
			return
		}
		if service.quitting != nil && service.quitting.Swap(true) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = service.ctl.Run(ctx, "app", "stop", false)
	})
}

func applyPlatformMainWindowOptions(opts *application.WebviewWindowOptions) {
	// Native HiddenInset titlebar preserves macOS shadows, rounded corners,
	// Mission Control / fullscreen support, and top-left traffic lights.
	opts.Frameless = false
	opts.Mac = application.MacWindow{
		TitleBar: application.MacTitleBarHiddenInset,
	}
}

func applyPlatformCapsuleWindowOptions(opts *application.WebviewWindowOptions) {
	opts.Mac = application.MacWindow{
		DisableShadow: true,
		CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
			application.MacWindowCollectionBehaviorFullScreenAuxiliary,
	}
}

func configureSystemTray(tray *application.SystemTray, _ func()) {
	// Monochrome template PNG lets macOS invert automatically for light/dark menu bars.
	tray.SetTemplateIcon(trayTemplateIcon)
}
