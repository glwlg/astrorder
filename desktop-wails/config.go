package main

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Config intentionally has no production defaults. Backend attachment is opt-in.
type Config struct {
	Backend  *url.URL
	StateDir string
	RootDir  string
	Packaged bool
}

func resolvePackagedRootDir(exe string) string {
	exeDir := filepath.Dir(exe)
	// macOS bundle layout: Astrorder.app/Contents/MacOS/Astrorder -> Contents/Resources/server
	if runtime.GOOS == "darwin" || (strings.EqualFold(filepath.Base(exeDir), "MacOS") && strings.EqualFold(filepath.Base(filepath.Dir(exeDir)), "Contents")) {
		bundleServer := filepath.Join(filepath.Dir(exeDir), "Resources", "server")
		if info, err := os.Stat(bundleServer); err == nil && info.IsDir() {
			return bundleServer
		}
		if strings.EqualFold(filepath.Base(exeDir), "MacOS") {
			return bundleServer
		}
	}
	return filepath.Join(exeDir, "server")
}

func defaultStateBaseDir() (string, error) {
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		return local, nil
	}
	if runtime.GOOS == "windows" {
		return "", fmt.Errorf("LOCALAPPDATA is required; pass --state-dir explicitly")
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return cfgDir, nil
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if runtime.GOOS == "darwin" {
			return filepath.Join(home, "Library", "Application Support"), nil
		}
		return filepath.Join(home, ".local", "share"), nil
	}
	return "", fmt.Errorf("state base directory is unavailable; pass --state-dir explicitly")
}

func loadConfig(backend, stateDir string, packaged bool) (Config, error) {
	root, err := filepath.Abs("..")
	if err != nil {
		root = "."
	}
	if packaged {
		// Packaged layout: <install>/Astrorder.exe -> <install>/server on Windows,
		// or Astrorder.app/Contents/MacOS/Astrorder -> Contents/Resources/server on macOS.
		exe, err := os.Executable()
		if err == nil {
			root = resolvePackagedRootDir(exe)
		}
	}

	baseDir, baseErr := defaultStateBaseDir()
	if stateDir == "" {
		if baseErr != nil {
			return Config{}, baseErr
		}
		if packaged {
			stateDir = filepath.Join(baseDir, "Astrorder")
		} else {
			stateDir = filepath.Join(baseDir, "Astrorder-Wails-Dev")
		}
	}
	absolute, err := filepath.Abs(stateDir)
	if err != nil {
		return Config{}, err
	}
	if !packaged && baseDir != "" {
		production := filepath.Join(baseDir, "Astrorder")
		rel, err := filepath.Rel(production, absolute)
		if err != nil {
			return Config{}, err
		}
		if rel == "." || (!filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return Config{}, fmt.Errorf("development shell must not use the production state directory")
		}
	}
	cfg := Config{StateDir: absolute, RootDir: root, Packaged: packaged}
	if backend == "" {
		return cfg, nil
	}
	u, err := url.Parse(backend)
	if err != nil {
		return Config{}, fmt.Errorf("invalid backend URL: %w", err)
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "http" || ip == nil || !ip.IsLoopback() || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Port() == "" || u.Port() == "30001" {
		return Config{}, fmt.Errorf("backend must be an explicit loopback HTTP origin with a non-production port")
	}
	cfg.Backend = u
	return cfg, nil
}
