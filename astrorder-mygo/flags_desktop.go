//go:build !js && !ios

package main

import (
	"flag"
	"io"
	"os"
	"strings"
)

func parseLaunchOptions() launchOptions {
	opts, err := parseLaunchArgs(os.Args[1:], defaultPackaged == "true", os.Stderr)
	if err != nil {
		if err == flag.ErrHelp {
			os.Exit(0)
		}
		os.Exit(2)
	}
	return opts
}

func parseLaunchArgs(args []string, packagedDefault bool, errOut io.Writer) (launchOptions, error) {
	fs := flag.NewFlagSet("astrorder", flag.ContinueOnError)
	if errOut == nil {
		errOut = io.Discard
	}
	fs.SetOutput(errOut)

	apiFlag := fs.String("api", "", "Astrorder backend API base URL (overrides auto-discovery)")
	tokenFlag := fs.String("token", "", "Astrorder auth token (overrides auto-discovery)")
	backendFlag := fs.String("backend", "", "Explicit Astrorder backend origin (e.g. http://127.0.0.1:30102)")
	stateDirFlag := fs.String("state-dir", "", "Astrorder state directory")
	notificationFlag := fs.String("notification", "", "Open a notification deep link in this desktop installation")
	packagedFlag := fs.Bool("packaged", packagedDefault, "Run as primary packaged desktop application")
	checkFlag := fs.Bool("check", false, "Print desktop ShellInfo JSON and exit 0 without opening a window")
	perfFlag := fs.Bool("perf", false, "Show the floating Braun Performance HUD on startup")
	trayFlag := fs.Bool("tray", false, "Enable system tray icon (defaults to true in --packaged mode)")
	hotkeysFlag := fs.Bool("hotkeys", false, "Register OS global hotkeys Alt+Space & Ctrl+Alt+R (defaults to true in --packaged mode)")

	if err := fs.Parse(args); err != nil {
		return launchOptions{}, err
	}

	explicit := make(map[string]bool, 4)
	fs.Visit(func(f *flag.Flag) {
		explicit[f.Name] = true
	})

	packaged := *packagedFlag
	enableTray := *trayFlag
	if !explicit["tray"] {
		enableTray = packaged
	}
	enableHotkeys := *hotkeysFlag
	if !explicit["hotkeys"] {
		enableHotkeys = packaged
	}

	return launchOptions{
		APIURL:        strings.TrimRight(strings.TrimSpace(*apiFlag), "/"),
		Token:         strings.TrimSpace(*tokenFlag),
		Backend:       strings.TrimRight(strings.TrimSpace(*backendFlag), "/"),
		StateDir:      strings.TrimSpace(*stateDirFlag),
		Notification:  strings.TrimSpace(*notificationFlag),
		Packaged:      packaged,
		Check:         *checkFlag,
		PerfHUD:       *perfFlag,
		EnableTray:    enableTray,
		EnableHotkeys: enableHotkeys,
	}, nil
}
