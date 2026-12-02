//go:build darwin

package envtarget

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	darwinShellPathCacheTTL = 60 * time.Second
	darwinShellPathTimeout  = 1500 * time.Millisecond
	darwinPathStartMarker   = "__ASTR_PATH_START__"
	darwinPathEndMarker     = "__ASTR_PATH_END__"
)

var (
	darwinPathMu      sync.Mutex
	darwinPathCached  []string
	darwinPathExpires time.Time
)

// DarwinSystemAndShellPaths returns macOS system paths (/etc/paths,
// /etc/paths.d/*) plus the user's login-shell PATH so GUI-launched Astrorder.app
// and LaunchAgent processes inherit Homebrew, nvm, fnm, volta, mise, and custom
// shell PATH entries.
func DarwinSystemAndShellPaths() []string {
	darwinPathMu.Lock()
	if time.Now().Before(darwinPathExpires) {
		out := append([]string(nil), darwinPathCached...)
		darwinPathMu.Unlock()
		return out
	}
	darwinPathMu.Unlock()

	var dirs []string
	seen := map[string]bool{}
	add := func(dir string) {
		clean := filepath.Clean(strings.TrimSpace(dir))
		if clean == "" || clean == "." || !filepath.IsAbs(clean) || seen[clean] {
			return
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[clean] = true
			dirs = append(dirs, clean)
		}
	}

	// 1. Probe login shell PATH (picks up ~/.zprofile, ~/.bash_profile, Homebrew shellenv, etc.).
	for _, dir := range probeDarwinLoginShellPath() {
		add(dir)
	}

	// 2. Read macOS /etc/paths and /etc/paths.d/*.
	readPathFile := func(file string) {
		raw, err := os.ReadFile(file)
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				add(line)
			}
		}
	}
	readPathFile("/etc/paths")
	if entries, err := os.ReadDir("/etc/paths.d"); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				readPathFile(filepath.Join("/etc/paths.d", entry.Name()))
			}
		}
	}

	darwinPathMu.Lock()
	darwinPathCached = append([]string(nil), dirs...)
	darwinPathExpires = time.Now().Add(darwinShellPathCacheTTL)
	darwinPathMu.Unlock()
	return dirs
}

func probeDarwinLoginShellPath() []string {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" || !filepath.IsAbs(shell) {
		shell = "/bin/zsh"
	}
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), darwinShellPathTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-lc", `printf '%s%s%s' '`+darwinPathStartMarker+`' "$PATH" '`+darwinPathEndMarker+`'`)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil
	}
	text := stdout.String()
	start := strings.Index(text, darwinPathStartMarker)
	if start < 0 {
		return nil
	}
	rest := text[start+len(darwinPathStartMarker):]
	end := strings.Index(rest, darwinPathEndMarker)
	if end < 0 {
		return nil
	}
	return filepath.SplitList(strings.TrimSpace(rest[:end]))
}
