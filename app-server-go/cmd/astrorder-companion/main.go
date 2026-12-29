package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"

	"astrorder.dev/app-server/internal/buildinfo"
)

func main() {
	var (
		configPath = flag.String("config", defaultConfigPath(), "path to companion config.json")
		pairCode   = flag.String("pair", "", "one-click pairing code copied from Astrorder")
		serverURL  = flag.String("server", "", "Astrorder server URL (e.g. https://home.example.com)")
		token      = flag.String("token", "", "Astrorder browser access token")
		deviceName = flag.String("name", "", "display name shown in Astrorder audio source list")
		openUI     = flag.Bool("open-ui", false, "open local setup/status panel on startup")
		headless   = flag.Bool("headless", false, "run without opening browser automatically")
		showVer    = flag.Bool("version", false, "print companion version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Printf("astrorder-companion %s (%s)\n", buildinfo.Version, buildinfo.Commit)
		return
	}

	releaseMutex, alreadyRunning := checkSingleInstanceOrSignalExisting()
	if alreadyRunning {
		return
	}
	defer releaseMutex()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Printf("[companion] load config warning: %v", err)
	}

	modified := false
	if strings.TrimSpace(*pairCode) != "" {
		su, tok, nm, parseErr := parsePairingCode(*pairCode)
		if parseErr != nil {
			log.Printf("[companion] invalid --pair: %v", parseErr)
			os.Exit(1)
		}
		cfg.ServerURL = su
		cfg.Token = tok
		if nm != "" {
			cfg.DeviceName = nm
		}
		modified = true
	}
	if strings.TrimSpace(*serverURL) != "" {
		cfg.ServerURL = normalizeServerURL(*serverURL)
		modified = true
	}
	if strings.TrimSpace(*token) != "" {
		cfg.Token = strings.TrimSpace(*token)
		modified = true
	}
	if strings.TrimSpace(*deviceName) != "" {
		cfg.DeviceName = strings.TrimSpace(*deviceName)
		modified = true
	}
	if modified {
		if err := saveConfig(*configPath, cfg); err != nil {
			log.Printf("[companion] save config failed: %v", err)
		}
	}

	var (
		trayMu      sync.Mutex
		trayQuit    func()
		trayRefresh func()
	)

	agent := NewCompanionAgent(*configPath, cfg, func(_ StatusSnapshot) {
		trayMu.Lock()
		rf := trayRefresh
		trayMu.Unlock()
		if rf != nil {
			rf()
		}
	})

	rootCtx, rootCancel := context.WithCancel(context.Background())
	defer rootCancel()

	setupSrv, err := startSetupServer(agent, func() {
		trayMu.Lock()
		q := trayQuit
		trayMu.Unlock()
		if q != nil {
			q()
		}
	})
	if err != nil {
		log.Fatalf("[companion] start setup server failed: %v", err)
	}
	defer setupSrv.Close()

	agent.Start(rootCtx)
	defer agent.Stop()

	if !*headless && (*openUI || !cfg.IsConfigured()) {
		_ = openBrowserURL(setupSrv.URL())
	}

	if err := runTrayLoop(agent, setupSrv.URL(), func(quitFn func(), refreshFn func()) {
		trayMu.Lock()
		trayQuit = quitFn
		trayRefresh = refreshFn
		trayMu.Unlock()
		refreshFn()
	}); err != nil {
		log.Printf("[companion] tray loop exited with error: %v", err)
	}
}
