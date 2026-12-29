package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed assets/icon.png
var appIcon []byte

//go:embed assets/tray.ico
var trayIcon []byte

//go:embed assets/tray-dark.ico
var trayDarkIcon []byte

//go:embed assets/trayTemplate@2x.png
var trayTemplateIcon []byte

func main() {
	backend := flag.String("backend", "", "isolated App origin, e.g. http://127.0.0.1:30102")
	state := flag.String("state-dir", "", "isolated development state directory")
	check := flag.Bool("check", false, "validate configuration and embedded React assets without opening a window")
	smoke := flag.String("smoke-report", "", "write a GUI startup report and exit; development verification only")
	packaged := flag.Bool("packaged", defaultPackaged == "true", "run as packaged desktop app")
	notification := flag.String("notification", "", "open a notification in this desktop installation")
	flag.Parse()

	if *packaged && *smoke != "" {
		log.Fatal("smoke verification requires a development binary without --packaged")
	}
	cfg, err := loadConfig(*backend, *state, *packaged)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := fs.Stat(embedded, "assets/app/index.html"); err != nil {
		log.Fatal("React assets missing: run node scripts/desktop-wails.mjs build")
	}

	ctl, ctlErr := NewCtlClient(cfg.RootDir, cfg.StateDir)

	if *check {
		_ = json.NewEncoder(os.Stdout).Encode(ShellInfo{
			Framework:         desktopFramework,
			Version:           appVersion,
			Commit:            appCommit,
			Platform:          runtime.GOOS,
			Arch:              runtime.GOARCH,
			DesktopPID:        os.Getpid(),
			Packaged:          cfg.Packaged,
			BackendConfigured: cfg.Backend != nil,
			StateDir:          cfg.StateDir,
			RootDir:           cfg.RootDir,
			KernelManagement:  ctlErr == nil,
		})
		return
	}

	startupErr := preparePackaged(&cfg, ctl)
	var tokenProvider desktopTokenProvider
	if cfg.Packaged && ctl != nil {
		tokenProvider = newCachedDesktopTokenProvider(ctl)
	}
	handler, err := assetHandlerWithAuth(cfg, tokenProvider)
	if err != nil {
		log.Fatal(err)
	}

	if err := os.MkdirAll(cfg.StateDir, 0700); err != nil {
		log.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if err := os.MkdirAll(filepath.Join(cfg.StateDir, "webview2"), 0700); err != nil {
			log.Fatal(err)
		}
	}

	service := &ShellService{
		config:        cfg,
		ctl:           ctl,
		tokenProvider: tokenProvider,
		smokeReport:   *smoke,
		isPackaged:    *packaged,
	}

	service.preview = &PreviewService{shell: service}
	service.meetingCapsule = &MeetingCapsuleService{shell: service}
	service.noosphereAvatar = &NoosphereAvatarService{shell: service}
	service.statistics = &StatisticsView{shell: service}
	service.webAI = &WebAIViewPool{shell: service}
	var quitting atomic.Bool
	service.quitting = &quitting
	setDisplayChangeHandler(service.scheduleDisplayAdapt)
	windowsOptions, err := desktopWindowsOptions(filepath.Join(cfg.StateDir, "webview2"))
	if err != nil {
		log.Fatal(err)
	}

	app := application.New(application.Options{
		Name:        "Astrorder",
		Description: "星序桌面客户端",
		Icon:        appIcon,
		Services: []application.Service{
			application.NewService(&DesktopService{shell: service}),
			application.NewService(service.preview),
			application.NewService(service.meetingCapsule),
			application.NewService(service.noosphereAvatar),
		},
		Assets:  application.AssetOptions{Handler: handler, DisableLogging: true},
		Windows: windowsOptions,
		Mac:     desktopMacOptions(),
		RawMessageHandler: func(win application.Window, message string, _ *application.OriginInfo) {
			if service.webAI != nil {
				service.webAI.handleRawMessage(win, message)
			}
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: fmt.Sprintf("com.astrorder.desktop.%x", sha256.Sum256([]byte(strings.ToLower(cfg.StateDir)))),
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				if service.window != nil {
					service.openNotificationFromArgs(data.Args)
					revealWindow(service.window)
				}
			},
		},
	})

	service.app = app
	if *smoke == "" {
		service.meetingHotkey = newGlobalHotkeyManager(defaultMeetingRecordingHotkey, func() {
			if service.meetingCapsule != nil {
				_ = service.meetingCapsule.triggerQuickRecord()
			}
		})
	}
	service.quit = func() {
		quitting.Store(true)
		if service.meetingHotkey != nil {
			service.meetingHotkey.Stop()
		}
		app.Quit()
	}
	installPlatformMenus(app, service)

	// The smoke run loads the real React entry; the injected desktop bridge
	// calls ReportReady once the generated bindings resolve.
	startURL := "/"
	if *notification != "" {
		startURL, err = notificationPathFromURL(*notification, cfg.StateDir)
		if err != nil {
			log.Fatal(err)
		}
	}

	mainWindowOpts := application.WebviewWindowOptions{
		Name:             "main",
		Title:            "星序",
		Width:            1440,
		Height:           900,
		MinWidth:         960,
		MinHeight:        640,
		URL:              startURL,
		Frameless:        true,
		BackgroundColour: application.NewRGB(226, 224, 214),
		EnableFileDrop:   true,
	}
	applyPlatformMainWindowOptions(&mainWindowOpts)
	service.window = app.Window.NewWithOptions(mainWindowOpts)
	bindWindowStateEvents(service.window)
	bindWindowDisplayEvents(service, service.window, 960, 640)
	service.window.OnWindowEvent(events.Common.WindowShow, func(_ *application.WindowEvent) {
		registerSessionNotificationsPlatform(service.window)
	})
	service.window.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) {
		if service.preview != nil {
			service.preview.focusIfVisible()
		}
	})
	service.window.OnWindowEvent(events.Common.WindowUnMinimise, func(_ *application.WindowEvent) {
		if service.preview != nil {
			service.preview.focusIfVisible()
		}
	})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		registerSessionNotificationsPlatform(service.window)
		scheduleWindowRevealAdapt(service.window)
	})

	service.window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !quitting.Load() {
			service.Close()
			e.Cancel()
		}
	})

	systemTray := app.SystemTray.New()
	systemTray.SetTooltip("星序 · 正在查询内核状态")

	showMainWindow := func() {
		revealWindow(service.window)
	}

	service.installTray(systemTray, showMainWindow)

	if cfg.Packaged && *smoke == "" {
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
			go func() {
				if startupErr != nil {
					service.showError("星序初始化失败", startupErr)
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
				defer cancel()
				service.opMu.Lock()
				err := startKernels(ctx, ctl.Run)
				if err == nil && service.exitDecision().StopAppKernel {
					err = ensureAppVersionCurrent(ctx, cfg.Backend, appVersion, ctl.Run)
				}
				service.opMu.Unlock()
				service.refreshTray()
				if err != nil {
					service.showError("星序启动失败", err)
					return
				}
				service.window.SetURL(startURL)
				if shouldAutoShowAvatar(cfg, tokenProvider) {
					application.InvokeAsync(func() {
						_ = service.noosphereAvatar.prewarm()
					})
				}
			}()
		})
	} else if *smoke == "" {
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
			go func() {
				time.Sleep(800 * time.Millisecond)
				if shouldAutoShowAvatar(cfg, tokenProvider) {
					application.InvokeAsync(func() {
						_ = service.noosphereAvatar.prewarm()
					})
				}
			}()
		})
	}
	if *smoke != "" {
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
			time.AfterFunc(20*time.Second, app.Quit)
		})
	}

	defer func() {
		if service.meetingHotkey != nil {
			service.meetingHotkey.Stop()
		}
	}()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
