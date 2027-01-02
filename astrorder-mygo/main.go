//go:build !ios

package main

import (
	"context"
	"log"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/ja"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	_ "github.com/egoist/mygo/locales/zh-Hant"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/shell"
	"astrorder.dev/mygo/internal/state"
)

// Build & packaging metadata injected at link time via -ldflags -X.
var (
	defaultPackaged = "false"
	appVersion      = "0.1.0-dev"
	appCommit       = "unknown"
	appBuildDate    = "unknown"
	appUpdateRepo   = "glwlg/astrorder"
)

type launchOptions struct {
	APIURL        string
	Token         string
	Backend       string
	StateDir      string
	Notification  string
	Packaged      bool
	Check         bool
	PerfHUD       bool
	EnableTray    bool
	EnableHotkeys bool
}

func main() {
	opts := parseLaunchOptions()

	pkgArgs := packagedBootstrapArgs{
		Packaged:     opts.Packaged,
		Check:        opts.Check,
		Backend:      opts.Backend,
		APIURL:       opts.APIURL,
		Token:        opts.Token,
		StateDir:     opts.StateDir,
		Notification: opts.Notification,
	}
	pkgSess, shouldExit, err := preparePackagedSession(pkgArgs)
	if err != nil {
		log.Fatal(err)
	}
	if shouldExit {
		return
	}

	mygo.App.SetName(shell.WindowTitle)
	mygo.App.SetVersion(appVersion)
	bridge.ConfigureWebViewLocale()

	cfg := api.DiscoverConfig()
	pkgSess.ApplyDiscovery(&cfg, pkgArgs)
	if runtime.GOOS == "js" {
		api.SanitizeBrowserConfig(&cfg)
	}

	store := state.NewStore()
	store.EnableUIPrefsPersistence(true)
	_ = store.LoadUIPrefs()
	store.EnableComposerDraftPersistence(true)
	_ = store.LoadComposerDrafts()
	store.EnableMessageCachePersistence(true)
	_ = store.LoadMessageCache()
	if opts.PerfHUD {
		store.Update(func(st *state.State) {
			st.PerfHUDVisible = true
		})
	}

	client := api.NewClient(cfg)
	collector := perf.NewCollector(256)
	wb := shell.NewWorkbench(store, client, collector)
	wb.EnableShellPrefsPersistence(true)
	_ = wb.LoadShellPrefs()

	wb.SetClassicWailsLauncher(pkgSess.ClassicWailsLauncher())
	wb.SetClassicWailsAvailable(pkgSess.HasClassicWails)
	if ctrl := pkgSess.KernelController(); ctrl != nil {
		wb.SetKernelController(ctrl)
	}

	// Register OS notification click & custom URL scheme deep links BEFORE mygo.App.Run().
	mygo.App.OnNotificationClick(func(id string) {
		wb.HandleNotificationClick(id)
	})
	mygo.App.OnOpenURL(func(rawURL string) {
		wb.HandleNotificationDeepLink(rawURL)
	})

	if !pkgSess.AcquireSingleInstance(func(args []string) {
		wb.FocusMainWindow()
		if notifArg := shell.ExtractNotificationArg(args); notifArg != "" {
			wb.HandleNotificationDeepLink(notifArg)
		}
		wb.SyncPendingShareInbox()
	}) {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var quitting atomic.Bool
	requestQuit := func() {
		quitting.Store(true)
		mygo.App.Quit()
	}
	wb.SetQuitHandler(requestQuit)

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		quitting.Store(true)
		_ = store.FlushComposerDrafts()
		_ = store.FlushMessageCache()
	})
	mygo.App.OnQuit(func() {
		quitting.Store(true)
		_ = store.FlushComposerDrafts()
		_ = store.FlushMessageCache()
		cancel()
		wb.Stop()
	})

	mygo.App.WhenReady(func() {
		bridge.SyncWebViewLocaleFromApp()
		if opts.Packaged && runtime.GOOS != "js" {
			_ = mygo.App.RegisterURLScheme("astrorder")
		}
		tbStyle := mygo.TitleBarHidden
		if runtime.GOOS == "darwin" {
			tbStyle = mygo.TitleBarHiddenInset
		}
		startHidden := opts.EnableTray && runtime.GOOS != "js" && mygo.App.WasOpenedAtLogin() && strings.TrimSpace(opts.Notification) == ""
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:             shell.WindowTitle,
			Width:             1440,
			Height:            900,
			MinWidth:          960,
			MinHeight:         640,
			Hidden:            startHidden,
			TitleBarStyle:     tbStyle,
			TitleBarHeight:    int(shell.BraunTitleBarHeight),
			HideWindowButtons: runtime.GOOS != "darwin",
			BackgroundColor:   "light-dark(#F5F4F0, #131416)",
			StateKey:          "astrorder-workbench",
			Content:           ui.View(wb.View),
		})
		wb.AttachWindow(win)
		if opts.EnableTray {
			win.OnClose(func(e *mygo.CloseEvent) {
				if !quitting.Load() {
					e.PreventDefault()
					wb.OnMainWindowHidden()
					win.Hide()
				}
			})
		}
		wb.SetupDesktop(shell.DesktopOptions{
			EnableTray:    opts.EnableTray,
			EnableHotkeys: opts.EnableHotkeys,
		})
		win.OnClosed(func() {
			cancel()
			wb.Stop()
		})
		wb.Start(ctx)
		if notifArg := strings.TrimSpace(opts.Notification); notifArg != "" {
			wb.HandleNotificationDeepLink(notifArg)
		}
		pkgSess.StartBackground(
			ctx,
			client,
			func(baseURL, token string) {
				wb.UpdateEndpoint(ctx, baseURL, token)
			},
			func() {
				wb.RefreshTrayStatus()
			},
			func(msg string) {
				store.PushToast(msg, state.ToastError, 6*time.Second)
			},
		)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
