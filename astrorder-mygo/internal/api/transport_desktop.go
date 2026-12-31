//go:build !js

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/netproxy"
)

const (
	defaultDesktopBackendURL = "http://127.0.0.1:30001"
	allowRelativeBaseURL     = false
)

// DiscoverConfig resolves the live Astrorder API URL and auth token on desktop platforms
// in priority order:
//  1. Environment variables: ASTRORDER_API_URL (or ASTRORDER_BACKEND), ASTRORDER_TOKEN (or ASTRORDER_BROWSER_SECRET)
//  2. State directories: ASTRORDER_STATE_DIR, %LOCALAPPDATA%\Astrorder, /mnt/c/Users/luwei/AppData/Local/Astrorder,
//     .runtime, os.UserConfigDir()/Astrorder, ~/.local/share/Astrorder (reading production.json / app-process.json)
//  3. Local astrorderctl login --state-dir <dir> fallback.
func DiscoverConfig() Config {
	baseURL := firstNonEmpty(
		os.Getenv("ASTRORDER_API_URL"),
		os.Getenv("ASTRORDER_BACKEND"),
	)
	token := firstNonEmpty(
		os.Getenv("ASTRORDER_TOKEN"),
		os.Getenv("ASTRORDER_BROWSER_SECRET"),
	)

	dirs := candidateStateDirs()
	chosenStateDir := ""
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		if chosenStateDir == "" {
			chosenStateDir = dir
		}
		dirURL, dirToken := readStateDirCredentials(dir)
		if baseURL == "" && dirURL != "" {
			baseURL = dirURL
		}
		if token == "" && dirToken != "" {
			token = dirToken
		}
		if baseURL != "" && token != "" {
			break
		}
	}

	if token == "" {
		for _, dir := range dirs {
			if dir == "" {
				continue
			}
			if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
				continue
			}
			if tok := discoverTokenViaCtl(dir); tok != "" {
				token = tok
				if chosenStateDir == "" {
					chosenStateDir = dir
				}
				break
			}
		}
	}

	if baseURL == "" {
		baseURL = defaultDesktopBackendURL
	}
	return Config{
		BaseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:    strings.TrimSpace(token),
		StateDir: chosenStateDir,
	}
}

func candidateStateDirs() []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}

	add(os.Getenv("ASTRORDER_STATE_DIR"))
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		add(filepath.Join(local, "Astrorder"))
	}
	// WSL2 access to Windows live Astrorder state directory.
	add("/mnt/c/Users/luwei/AppData/Local/Astrorder")
	if user := strings.TrimSpace(os.Getenv("USER")); user != "" && user != "luwei" {
		add(filepath.Join("/mnt/c/Users", user, "AppData/Local/Astrorder"))
	}
	// Repo-local .runtime directory.
	if cwd, err := os.Getwd(); err == nil {
		add(filepath.Join(cwd, ".runtime"))
		add(filepath.Join(filepath.Dir(cwd), ".runtime"))
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		add(filepath.Join(cfgDir, "Astrorder"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".local", "share", "Astrorder"))
	}
	return out
}

func readStateDirCredentials(dir string) (baseURL, token string) {
	// 1. Check production.json for browser secret & listen host/port.
	if raw, err := os.ReadFile(filepath.Join(dir, "production.json")); err == nil && len(raw) > 0 {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			token = firstNonEmpty(
				jsonString(m, "ASTRORDER_BROWSER_SECRET"),
				jsonString(m, "browser_secret"),
				jsonString(m, "token"),
			)
			if envMap, ok := m["env"].(map[string]any); ok && token == "" {
				token = firstNonEmpty(
					jsonString(envMap, "ASTRORDER_BROWSER_SECRET"),
					jsonString(envMap, "ASTRORDER_TOKEN"),
				)
			}
			if listen := firstNonEmpty(jsonString(m, "listen"), jsonString(m, "ASTRORDER_LISTEN")); listen != "" {
				baseURL = normalizeListenURL(listen)
			} else if port := jsonPort(m, "port"); port > 0 {
				host := firstNonEmpty(jsonString(m, "host"), "127.0.0.1")
				if host == "0.0.0.0" || host == "::" {
					host = "127.0.0.1"
				}
				baseURL = fmt.Sprintf("http://%s:%d", host, port)
			}
		}
	}

	// 2. Check app-process.json for active port/address if URL is still unset.
	if baseURL == "" {
		if raw, err := os.ReadFile(filepath.Join(dir, "app-process.json")); err == nil && len(raw) > 0 {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				if addr := firstNonEmpty(jsonString(m, "url"), jsonString(m, "address"), jsonString(m, "listen")); addr != "" {
					baseURL = normalizeListenURL(addr)
				} else if port := jsonPort(m, "port"); port > 0 {
					baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
				}
			}
		}
	}

	// 3. Check optional plain token file (useful for dev .runtime setups).
	if token == "" {
		for _, fname := range []string{"token", ".token", "browser_secret"} {
			if raw, err := os.ReadFile(filepath.Join(dir, fname)); err == nil {
				if s := strings.TrimSpace(string(raw)); s != "" {
					token = s
					break
				}
			}
		}
	}
	return baseURL, token
}

func normalizeListenURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return strings.TrimRight(s, "/")
	}
	s = strings.Replace(s, "0.0.0.0:", "127.0.0.1:", 1)
	if strings.HasPrefix(s, ":") {
		s = "127.0.0.1" + s
	}
	return "http://" + strings.TrimRight(s, "/")
}

func jsonString(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func jsonPort(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	default:
		return 0
	}
}

func discoverTokenViaCtl(stateDir string) string {
	binName := "astrorderctl"
	if runtime.GOOS == "windows" {
		binName = "astrorderctl.exe"
	}
	candidates := []string{
		filepath.Join(`P:\DevApp\Astrorder\server\bin`, binName),
		filepath.Join("/mnt/p/DevApp/Astrorder/server/bin", "astrorderctl.exe"),
	}
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		candidates = append(candidates, filepath.Join(local, "Programs", "Astrorder", "server", "bin", binName))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append([]string{
			filepath.Join(dir, "server", "bin", binName),
			filepath.Join(dir, binName),
			filepath.Join(filepath.Dir(dir), "app-server-go", "bin", binName),
		}, candidates...)
	}
	for _, ctl := range candidates {
		if ctl == "" {
			continue
		}
		if fi, err := os.Stat(ctl); err != nil || fi.IsDir() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		cmd := exec.CommandContext(ctx, ctl, "login", "--state-dir", stateDir)
		cmd.Stdin = nil
		hideChildWindow(cmd)
		var out bytes.Buffer
		cmd.Stdout = &out
		err := cmd.Run()
		cancel()
		if err == nil {
			if tok := strings.TrimSpace(out.String()); tok != "" {
				return tok
			}
		}
	}
	return ""
}

func defaultHTTPClient() *http.Client {
	// Rely on per-request context deadlines (with a 25s fallback in Client.doRaw when ctx
	// has no deadline) so long-running requests like meeting summarization (130s) or audio
	// file transcription (120s) are never aborted prematurely at 25s.
	return &http.Client{
		Transport: netproxy.Transport().Clone(),
	}
}

func wsDialOptions(baseURL, token string) *websocket.DialOptions {
	h := http.Header{}
	if baseURL != "" {
		h.Set("Origin", baseURL)
	}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: netproxy.Transport().Clone()},
		HTTPHeader: h,
	}
}

func browserOriginFallback() string {
	return ""
}

// PlatformTag returns a short human-readable platform identifier.
func PlatformTag() string {
	return fmt.Sprintf("Desktop · %s/%s", runtime.GOOS, runtime.GOARCH)
}
