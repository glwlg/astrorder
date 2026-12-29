package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:assets
var embedded embed.FS

const bridgePath = "/astrorder-desktop-bridge.js"

// On Windows, Wails applies WebviewWindowOptions.JS only to inline-HTML
// windows, so a URL window never runs it. The bridge is therefore served as a
// module and injected ahead of the React entry: module scripts run in document
// order, so window.astrorderDesktop exists before main.tsx reads it.
const bridgeTemplate = `import * as svc from '/bindings/astrorder.dev/desktop/desktopservice.js';
import { installFilePaths, resolvePreviewImages } from '/desktop-files.js';
import { installExternalLinks } from '/desktop-links.js';
window.__ASTRORDER_BACKEND_HOST__ = %s;
const desktopPlatform = %s;
const desktopArch = %s;
const desktopVersion = %s;
const desktopPid = %d;
const getPathForFile = installFilePaths(window);

window.astrorderDesktop = Object.freeze({
  platform: desktopPlatform,
  arch: desktopArch,
  version: desktopVersion,
  desktopPid,
  info: () => svc.Info(),
  getPathForFile,
  openPreview: async (payload) => svc.OpenPreview({ images: await resolvePreviewImages(payload.images, window), index: payload.index ?? 0 }),
  status: () => svc.Status(),
  run: (target, action) => svc.Run(String(target), String(action)),
  getStartupSettings: () => svc.GetStartupSettings(),
  setStartupEnabled: (enabled) => svc.SetStartupEnabled(Boolean(enabled)),
  saveDownload: (url, filename) => svc.SaveDownload(String(url), String(filename)),
  setClipboardFiles: (paths) => svc.SetClipboardFiles(Array.isArray(paths) ? paths.map(String) : []),
  notify: (opts) => svc.Notify(String(opts?.title ?? ''), String(opts?.body ?? ''), String(opts?.url ?? '')),
  isForeground: () => svc.IsForeground(),
  openSettings: (tab) => svc.OpenSettings(String(tab ?? '')),
  openPopupWindow: (opts) => svc.OpenPopupWindow(String(opts?.key ?? ''), String(opts?.path ?? ''), String(opts?.title ?? ''), Number(opts?.width ?? 1180), Number(opts?.height ?? 820)),
  focusMain: (path) => svc.FocusMain(String(path ?? '')),
  minimize: () => svc.Minimize(),
  maximize: () => svc.Maximize(),
  close: () => svc.Close(),
  isMaximized: () => svc.IsMaximized(),
  openDirectoryDialog: (defaultPath) => svc.OpenDirectoryDialog(String(defaultPath ?? '')),
  openFileDialog: (defaultPath) => svc.OpenFileDialog(String(defaultPath ?? '')),
  openExternal: (url) => svc.OpenExternal(String(url)),
  showEmbeddedPage: (url, bounds, refresh) => svc.ShowEmbeddedPage(String(url), { ...bounds, scale: window.devicePixelRatio }, Boolean(refresh)),
  hideEmbeddedPage: () => svc.HideEmbeddedPage(),
  showStatistics: (url, bounds, refresh) => svc.ShowStatistics(String(url), { ...bounds, scale: window.devicePixelRatio }, Boolean(refresh)),
  hideStatistics: () => svc.HideStatistics(),
  showWebAI: (slot, url, bounds, refresh) => svc.ShowWebAI(String(slot), String(url), { ...bounds, scale: window.devicePixelRatio }, Boolean(refresh)),
  hideWebAI: (slot) => svc.HideWebAI(String(slot ?? '')),
  navigateWebAI: (slot, url) => svc.NavigateWebAI(String(slot), String(url)),
  focusWebAI: (slot) => svc.FocusWebAI(String(slot ?? '')),
  extractWebAI: (slot) => svc.ExtractWebAI(String(slot ?? '')),
  setWebAIZoom: (slot, factor) => svc.SetWebAIZoom(String(slot), Number(factor)),
  webAIGoBack: (slot) => svc.WebAIGoBack(String(slot)),
  webAIGoForward: (slot) => svc.WebAIGoForward(String(slot)),
  setWebAITheme: (theme) => svc.SetWebAITheme(String(theme ?? 'light')),
  syncWebAITargets: (targets) => svc.SyncWebAITargets(Array.isArray(targets) ? targets : []),
  askWebAI: (slot, prompt, autoSubmit) => svc.AskWebAI(String(slot ?? ''), String(prompt ?? ''), Boolean(autoSubmit)),
  readClipboard: () => svc.ReadClipboard(),
  showMeetingCapsule: (state) => svc.ShowMeetingCapsule(state || {}),
  updateMeetingCapsule: (state) => svc.UpdateMeetingCapsule(state || {}),
  hideMeetingCapsule: () => svc.HideMeetingCapsule(),
  setMeetingRecordingHotkey: (spec) => svc.SetMeetingRecordingHotkey(String(spec ?? '')),
  showNoosphereAvatar: () => svc.ShowNoosphereAvatar(),
  hideNoosphereAvatar: () => svc.HideNoosphereAvatar(),
  toggleNoosphereAvatar: () => svc.ToggleNoosphereAvatar(),
  noosphereAvatarVisible: () => svc.NoosphereAvatarVisible(),
});
installExternalLinks(window, window.astrorderDesktop.openExternal);
document.documentElement.classList.add('is-desktop-app');
document.documentElement.classList.add('has-custom-titlebar');
document.documentElement.classList.add('platform-' + desktopPlatform);
// No-op unless the shell was started with --smoke-report.
void svc.ReportReady();
`

func bridgeScript(cfg Config) []byte {
	host := ""
	if cfg.Backend != nil {
		host = cfg.Backend.Host
	}
	encodedHost, _ := json.Marshal(host)
	encodedPlatform, _ := json.Marshal(runtime.GOOS)
	encodedArch, _ := json.Marshal(runtime.GOARCH)
	encodedVersion, _ := json.Marshal(appVersion)
	return []byte(fmt.Sprintf(bridgeTemplate, encodedHost, encodedPlatform, encodedArch, encodedVersion, os.Getpid()))
}

func injectBridge(index []byte) ([]byte, error) {
	at := bytes.Index(index, []byte(`<script type="module"`))
	if at < 0 {
		return nil, fmt.Errorf("React index.html has no module entry for the desktop bridge")
	}
	tag := []byte(`<script type="module" src="` + bridgePath + `"></script>`)
	out := make([]byte, 0, len(index)+len(tag))
	out = append(out, index[:at]...)
	out = append(out, tag...)
	return append(out, index[at:]...), nil
}

type desktopTokenProvider func(context.Context) (string, error)

type synthesizedOriginContextKey struct{}

// newCachedDesktopTokenProvider resolves the local DPAPI/Keychain browser
// secret strictly inside Go process memory for the packaged desktop shell.
// The secret is never returned to page JavaScript or written to WebView storage.
func newCachedDesktopTokenProvider(ctl *CtlClient) desktopTokenProvider {
	if ctl == nil {
		return nil
	}
	var mu sync.Mutex
	var cached string
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		if cached != "" {
			tok := cached
			mu.Unlock()
			return tok, nil
		}
		mu.Unlock()

		loginCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		tok, err := ctl.Login(loginCtx)
		if err != nil {
			return "", err
		}
		tok = strings.TrimSpace(tok)
		if tok == "" {
			return "", fmt.Errorf("empty desktop access token")
		}
		mu.Lock()
		cached = tok
		mu.Unlock()
		return tok, nil
	}
}

func resolveDesktopAppFS(cfg Config, embeddedAssets fs.FS) (fs.FS, string, error) {
	if root := strings.TrimSpace(cfg.RootDir); root != "" {
		diskDir := filepath.Join(root, "frontend", "dist")
		if info, err := os.Stat(filepath.Join(diskDir, "index.html")); err == nil && info.Mode().IsRegular() {
			return os.DirFS(diskDir), diskDir, nil
		}
	}
	sub, err := fs.Sub(embeddedAssets, "app")
	if err != nil {
		return nil, "", err
	}
	return sub, "", nil
}

func loadDiskIndex(indexPath string) ([]byte, time.Time, int64, error) {
	f, err := os.Open(indexPath)
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, time.Time{}, 0, fmt.Errorf("%s is not a regular file", indexPath)
	}
	rawIndex, err := io.ReadAll(f)
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	injected, err := injectBridge(rawIndex)
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	return injected, info.ModTime(), info.Size(), nil
}

func isSPARoutePath(name string) bool {
	for _, prefix := range []string{
		"chat/",
		"groups/",
		"integrations/",
		"ext-page/",
		"agent-accounts/",
		"mobile/",
	} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func isBlockedServiceWorkerPath(rawPath string) bool {
	cleaned := path.Clean("/" + rawPath)
	return cleaned == "/sw-astrorder.js" || strings.HasPrefix(cleaned, "/workbox-") || cleaned == "/registerSW.js"
}

var (
	validStudioRobotKindRe = regexp.MustCompile(`^[a-z0-9_-]+$`)
	validStudioRobotFileRe = regexp.MustCompile(`^[a-z0-9_-]+\.webp$`)
)

func parseStudioRobotPath(rawPath string) (kind, file string, ok bool) {
	if !strings.HasPrefix(rawPath, "/studio-robots/") {
		return "", "", false
	}
	if strings.Contains(rawPath, "\\") || strings.Contains(rawPath, "..") {
		return "", "", false
	}
	rest := strings.TrimPrefix(rawPath, "/studio-robots/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		return "", "", false
	}
	kind, file = parts[0], parts[1]
	if !validStudioRobotKindRe.MatchString(kind) || !validStudioRobotFileRe.MatchString(file) {
		return "", "", false
	}
	return kind, file, true
}

func assetHandler(cfg Config) (http.Handler, error) {
	return assetHandlerWithAuth(cfg, nil)
}

func assetHandlerWithAuth(cfg Config, tokenProvider desktopTokenProvider) (http.Handler, error) {
	files, err := fs.Sub(embedded, "assets")
	if err != nil {
		return nil, err
	}
	appFiles, diskDir, err := resolveDesktopAppFS(cfg, files)
	if err != nil {
		return nil, err
	}
	var (
		indexMu        sync.RWMutex
		cachedIndex    []byte
		cachedMod      time.Time
		cachedSize     int64
		cachedServedAt = time.Now()
		indexPath      string
	)
	if diskDir != "" {
		indexPath = filepath.Join(diskDir, "index.html")
		loaded, mod, size, err := loadDiskIndex(indexPath)
		if err != nil {
			return nil, err
		}
		cachedIndex = loaded
		cachedMod = mod
		cachedSize = size
	} else {
		rawIndex, err := fs.ReadFile(appFiles, "index.html")
		if err != nil {
			return nil, err
		}
		loaded, err := injectBridge(rawIndex)
		if err != nil {
			return nil, err
		}
		cachedIndex = loaded
	}
	bridge := bridgeScript(cfg)
	var explicitLogout atomic.Bool
	var proxy *httputil.ReverseProxy
	if cfg.Backend != nil {
		proxy = httputil.NewSingleHostReverseProxy(cfg.Backend)
		proxy.FlushInterval = -1
		proxy.ModifyResponse = func(resp *http.Response) error {
			if resp != nil && resp.Request != nil {
				if synthesized, _ := resp.Request.Context().Value(synthesizedOriginContextKey{}).(bool); synthesized {
					resp.Header.Del("Access-Control-Allow-Origin")
					resp.Header.Del("Access-Control-Allow-Credentials")
				}
			}
			return nil
		}
		proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "isolated App Server is unavailable", http.StatusBadGateway)
		}
	}
	static := http.FileServer(http.FS(files))
	runtime := application.BundledAssetFileServer(files)
	app := http.FileServer(http.FS(appFiles))
	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		var content []byte
		var servedAt time.Time
		if indexPath == "" {
			content = cachedIndex
			servedAt = cachedServedAt
		} else {
			if info, err := os.Stat(indexPath); err == nil && info.Mode().IsRegular() {
				indexMu.RLock()
				unchanged := info.ModTime().Equal(cachedMod) && info.Size() == cachedSize
				if unchanged {
					content = cachedIndex
					servedAt = cachedServedAt
				}
				indexMu.RUnlock()

				if !unchanged {
					indexMu.Lock()
					if info2, err2 := os.Stat(indexPath); err2 == nil && info2.Mode().IsRegular() {
						if !info2.ModTime().Equal(cachedMod) || info2.Size() != cachedSize {
							if loaded, mod, size, loadErr := loadDiskIndex(indexPath); loadErr == nil {
								cachedIndex = loaded
								cachedMod = mod
								cachedSize = size
								cachedServedAt = time.Now()
							}
						}
					}
					content = cachedIndex
					servedAt = cachedServedAt
					indexMu.Unlock()
				}
			} else {
				indexMu.RLock()
				content = cachedIndex
				servedAt = cachedServedAt
				indexMu.RUnlock()
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "index.html", servedAt, bytes.NewReader(content))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/wails/runtime.js":
			runtime.ServeHTTP(w, r)
			return
		case r.URL.Path == bridgePath:
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(bridge)
			return
		case isBlockedServiceWorkerPath(r.URL.Path):
			http.NotFound(w, r)
			return
		case strings.HasPrefix(r.URL.Path, "/studio-robots/"):
			kind, file, ok := parseStudioRobotPath(r.URL.Path)
			if !ok {
				http.NotFound(w, r)
				return
			}
			relPath := "studio-robots/" + kind + "/" + file
			if info, err := fs.Stat(appFiles, relPath); err == nil && info.Mode().IsRegular() {
				app.ServeHTTP(w, r)
				return
			}
			if stateDir := strings.TrimSpace(cfg.StateDir); stateDir != "" {
				cachedPath := filepath.Join(stateDir, "assets", "studio-robots", kind, file)
				if info, err := os.Lstat(cachedPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
					w.Header().Set("Content-Type", "image/webp")
					w.Header().Set("Cache-Control", "public, max-age=604800")
					http.ServeFile(w, r, cachedPath)
					return
				}
			}
			if proxy != nil {
				proxy.ServeHTTP(w, r)
				return
			}
			fallbackRel := "studio-robots/default/" + file
			if info, err := fs.Stat(appFiles, fallbackRel); err == nil && info.Mode().IsRegular() {
				if raw, err := fs.ReadFile(appFiles, fallbackRel); err == nil {
					w.Header().Set("Content-Type", "image/webp")
					w.Header().Set("Cache-Control", "no-store")
					http.ServeContent(w, r, file, time.Time{}, bytes.NewReader(raw))
					return
				}
			}
			http.NotFound(w, r)
			return
		case strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") || r.URL.Path == "/health" || strings.HasPrefix(r.URL.Path, "/attachments/") || strings.HasPrefix(r.URL.Path, "/static/"):
			if proxy == nil {
				http.Error(w, "no isolated backend configured; use --backend", http.StatusServiceUnavailable)
				return
			}
			// Respect explicit user logout in the packaged desktop shell until
			// they sign back in or relaunch the desktop client.
			if r.URL.Path == "/api/v1/auth/session" {
				if r.Method == http.MethodDelete {
					explicitLogout.Store(true)
				} else if r.Method == http.MethodPost {
					explicitLogout.Store(false)
				}
			}
			cloned := false
			ensureClone := func() {
				if !cloned {
					r = r.Clone(r.Context())
					cloned = true
				}
			}
			// macOS WKWebView omits Origin (or sends "null") on same-origin
			// POST/PUT requests over Wails' custom wails:// scheme, causing
			// backend CSRF Origin checks on updates, kernel control, and QR
			// login endpoints to return 403 ("必须提供请求来源"). Supply the
			// local backend origin for in-process WebView requests while
			// preserving any explicit Origin header verbatim for validation.
			if origin := strings.TrimSpace(r.Header.Get("Origin")); (origin == "" || origin == "null") && cfg.Backend.Scheme != "" && cfg.Backend.Host != "" {
				r = r.Clone(context.WithValue(r.Context(), synthesizedOriginContextKey{}, true))
				cloned = true
				r.Header.Set("Origin", cfg.Backend.Scheme+"://"+cfg.Backend.Host)
			}
			// Packaged local desktop automatically authenticates its own WebView
			// requests in Go so first-time installs never prompt for QR login.
			// GET /api/v1/auth/session receives Bearer auth so the backend mints
			// an HttpOnly cookie on the WebView without exposing the secret to JS.
			if cfg.Packaged && tokenProvider != nil && !explicitLogout.Load() && r.Header.Get("Authorization") == "" {
				isAuthMutation := r.URL.Path == "/api/v1/auth/session" && r.Method != http.MethodGet
				isAuthSessionGet := r.URL.Path == "/api/v1/auth/session" && r.Method == http.MethodGet
				_, cookieErr := r.Cookie("astrorder_session")
				if !isAuthMutation && (isAuthSessionGet || cookieErr != nil) {
					if tok, err := tokenProvider(r.Context()); err == nil && tok != "" {
						ensureClone()
						r.Header.Set("Authorization", "Bearer "+tok)
					}
				}
			}
			// An opaque WebView2 stream can have a body without a length header.
			// ReverseProxy treats length zero as no body, so preserve it as an
			// unknown-length stream and let the transport encode it chunked.
			if r.Body != nil && r.Body != http.NoBody && r.ContentLength == 0 && r.Header.Get("Content-Length") == "" {
				r.ContentLength = -1
			}
			proxy.ServeHTTP(w, r)
			return
		case r.URL.Path == "/desktop-files.js" || r.URL.Path == "/desktop-links.js" || r.URL.Path == "/image-preview.html" || r.URL.Path == "/meeting-capsule.html" || r.URL.Path == "/noosphere-avatar.html":
			static.ServeHTTP(w, r)
			return
		case strings.HasPrefix(r.URL.Path, "/bindings/"):
			static.ServeHTTP(w, r)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" || name == "index.html" {
			serveIndex(w, r)
			return
		}
		if _, err := fs.Stat(appFiles, name); err != nil {
			if path.Ext(name) != "" && !isSPARoutePath(name) {
				http.NotFound(w, r)
				return
			}
			serveIndex(w, r)
			return
		}
		app.ServeHTTP(w, r)
	}), nil
}
