package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	legacyWebMountPath   = "/mygo"
	legacyWebMountPrefix = "/mygo/"
	webBundleEnvVar      = "ASTRORDER_WEB_DIR"
	legacyWebBundleEnv   = "ASTRORDER_MYGO_WASM_DIR"
	webBundleMissingHint = "Astrorder Web bundle is not available on disk.\n"
)

type mygoWasmHandler struct {
	explicitDir string
	envDir      string
	staticRoot  string
	workDir     string
	exeDir      string
}

func newMyGoWasmHandler(explicitDir, staticRoot string) *mygoWasmHandler {
	wd, _ := os.Getwd()
	exeDir := ""
	if exePath, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exePath)
	}
	envDir := strings.TrimSpace(os.Getenv(webBundleEnvVar))
	if envDir == "" {
		envDir = strings.TrimSpace(os.Getenv(legacyWebBundleEnv))
	}
	return newMyGoWasmHandlerWithContext(
		explicitDir,
		envDir,
		staticRoot,
		wd,
		exeDir,
	)
}

func newMyGoWasmHandlerWithContext(explicitDir, envDir, staticRoot, workDir, exeDir string) *mygoWasmHandler {
	return &mygoWasmHandler{
		explicitDir: strings.TrimSpace(explicitDir),
		envDir:      strings.TrimSpace(envDir),
		staticRoot:  strings.TrimSpace(staticRoot),
		workDir:     strings.TrimSpace(workDir),
		exeDir:      strings.TrimSpace(exeDir),
	}
}

func isMyGoWasmPath(requestPath string) bool {
	return requestPath == legacyWebMountPath || strings.HasPrefix(requestPath, legacyWebMountPrefix)
}

// isEmbeddedLegacyWebRoute reports whether request targets an on-demand embedded
// plugin/viewer/mobile/QR page or Vite asset hosted from the shared static bundle
// inside the same astrorder-app server (no extra service required).
func isEmbeddedLegacyWebRoute(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	q := r.URL.Query()
	if embed := strings.ToLower(strings.TrimSpace(q.Get("embed"))); embed == "1" || embed == "true" {
		return true
	}
	clean := path.Clean("/" + strings.ReplaceAll(r.URL.Path, `\`, "/"))
	switch {
	case clean == "/assets" || strings.HasPrefix(clean, "/assets/"):
		return true
	case clean == "/studio-robots" || strings.HasPrefix(clean, "/studio-robots/"):
		return true
	case clean == "/ext-page" || strings.HasPrefix(clean, "/ext-page/"):
		return true
	case clean == "/sidecar-preview" || strings.HasPrefix(clean, "/sidecar-preview/"):
		return true
	case clean == "/noosphere/voice" || strings.HasPrefix(clean, "/noosphere/voice/"):
		return true
	case clean == "/qr-login" || strings.HasPrefix(clean, "/qr-login/"):
		return true
	case clean == "/mobile" || strings.HasPrefix(clean, "/mobile/"):
		return true
	}
	return false
}

// resolveRoot resolves the primary Web WASM bundle directory using strict precedence:
//  1. Options.MyGoWasmDir, ASTRORDER_WEB_DIR, or ASTRORDER_MYGO_WASM_DIR (authoritative)
//  2. Installed layout relative to staticRoot: <staticRoot>/../web, <staticRoot>/../mygo-web,
//     <staticRoot>/web, <staticRoot>/mygo, or dev sibling <staticRoot>/../../astrorder-mygo/dist/web
//  3. Workspace sibling fallback astrorder-mygo/dist/web (only when staticRoot is unset)
func (h *mygoWasmHandler) resolveRoot() string {
	if h == nil {
		return ""
	}
	if h.explicitDir != "" {
		return resolveExistingDir(h.explicitDir)
	}
	if h.envDir != "" {
		return resolveExistingDir(h.envDir)
	}

	if h.staticRoot != "" {
		staticBases := staticDirBases(h.staticRoot)
		relCandidates := [][]string{
			{"..", "web"},
			{"..", "mygo-web"},
			{"web"},
			{"mygo"},
			{"..", "..", "astrorder-mygo", "dist", "web"},
		}
		for _, rel := range relCandidates {
			for _, base := range staticBases {
				parts := append([]string{base}, rel...)
				if dir := resolveExistingDir(filepath.Join(parts...)); dir != "" {
					if hasValidWebBundle(dir) {
						return dir
					}
				}
			}
		}
		return ""
	}

	return findSiblingMyGoWasmDir(h.workDir, h.exeDir)
}

func hasValidWebBundle(dir string) bool {
	if _, _, ok := confinedRegularFile(dir, filepath.Join(dir, "index.html")); !ok {
		return false
	}
	if _, _, ok := confinedRegularFile(dir, filepath.Join(dir, "astrorder.wasm")); !ok {
		return false
	}
	return true
}

func staticDirBases(staticRoot string) []string {
	abs, err := filepath.Abs(staticRoot)
	if err != nil {
		return nil
	}
	bases := []string{abs}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil && resolved != "" && resolved != abs {
		bases = append(bases, resolved)
	}
	return bases
}

func findSiblingMyGoWasmDir(anchors ...string) string {
	seen := make(map[string]struct{}, 16)
	for _, anchor := range anchors {
		anchor = strings.TrimSpace(anchor)
		if anchor == "" {
			continue
		}
		abs, err := filepath.Abs(anchor)
		if err != nil {
			continue
		}
		dir := abs
		for depth := 0; depth <= 4; depth++ {
			if _, ok := seen[dir]; !ok {
				seen[dir] = struct{}{}
				candidate := filepath.Join(dir, "astrorder-mygo", "dist", "web")
				if resolved := resolveExistingDir(candidate); resolved != "" && hasValidWebBundle(resolved) {
					return resolved
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func resolveExistingDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ""
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return ""
	}
	return resolved
}

// ServeLegacyRedirect permanently redirects legacy /mygo and /mygo/* bookmarks
// to clean brand-free root URLs (preserving path suffix and query string).
func (h *mygoWasmHandler) ServeLegacyRedirect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return
	}
	sub := ""
	if strings.HasPrefix(r.URL.Path, legacyWebMountPrefix) {
		sub = strings.TrimPrefix(r.URL.Path, legacyWebMountPrefix)
	}
	if hasMyGoPathTraversal(sub) || (r.URL.RawPath != "" && hasMyGoRawTraversal(strings.TrimPrefix(r.URL.RawPath, legacyWebMountPrefix))) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	target := "/" + strings.TrimPrefix(sub, "/")
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusPermanentRedirect)
}

// ServeRoot serves the primary Astrorder Web WASM client directly at root "/".
// Returns false when no Web bundle is available on disk so callers may fall back to legacy static.
func (h *mygoWasmHandler) ServeRoot(w http.ResponseWriter, r *http.Request, sharedStatic *staticHandler) bool {
	if h == nil {
		return false
	}
	root := h.resolveRoot()
	if root == "" {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return true
	}

	subPath := strings.TrimPrefix(r.URL.Path, "/")
	rawSub := strings.TrimPrefix(r.URL.RawPath, "/")
	if hasMyGoPathTraversal(subPath) || (r.URL.RawPath != "" && hasMyGoRawTraversal(rawSub)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return true
	}

	// Never let the legacy React PWA Workbox Service Worker (/sw.js) precache the
	// primary Web WASM /index.html and hijack ?embed=1 routes into recursive nesting.
	// Serving a self-unregistering worker cleanly heals browsers & WebView2 profiles
	// that previously installed sw.js from an older Astrorder release.
	if servePrimaryWebSWCleanup(w, r, subPath) {
		return true
	}

	resolvedFile, info, err := resolveMyGoWasmFile(root, subPath)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrPermission):
			http.Error(w, "forbidden", http.StatusForbidden)
			return true
		case errors.Is(err, errMyGoBundleIndexMissing):
			// If directory exists without index.html and explicitDir/envDir wasn't forced,
			// fall back to static if available; otherwise return clear 404.
			if h.explicitDir == "" && h.envDir == "" && sharedStatic != nil {
				return false
			}
			writeMyGoWasmMissing(w, r)
			return true
		default:
			// For missing explicit asset files (.ico, .webmanifest, .js, etc.),
			// allow serving real existing files from sharedStatic (never SPA fallback).
			if sharedStatic != nil && sharedStatic.ServeExistingFile(w, r) {
				return true
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.Error(w, "Not Found", http.StatusNotFound)
			return true
		}
	}

	f, err := os.Open(resolvedFile)
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Not Found", http.StatusNotFound)
		return true
	}
	defer f.Close()

	ext := strings.ToLower(filepath.Ext(resolvedFile))
	if ct := mygoWasmContentType(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", mygoWasmCacheControl(ext))
	// Do NOT send Cross-Origin-Embedder-Policy on the root Web WASM shell:
	// Go js/wasm is single-threaded (no SharedArrayBuffer), and COEP causes
	// browsers to refuse loading same-origin embedded iframes (/web-sentinel?embed=1,
	// /im-bridge?embed=1, /studio?embed=1, /colab-compute?embed=1, /sidecar-preview,
	// /ext-page/*, /api/v1/plugins/dbx/*) as well as external integrations.
	w.Header().Set("X-Content-Type-Options", "nosniff")

	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	return true
}

var errMyGoBundleIndexMissing = errors.New("web bundle index.html missing")

const primaryWebSWCleanupScript = `// Self-unregistering cleanup worker for Astrorder primary Web mode.
// Prevents legacy Workbox navigateFallback('/index.html') from hijacking ?embed=1 routes.
self.addEventListener('install', () => {
  self.skipWaiting();
});
self.addEventListener('activate', (event) => {
  event.waitUntil((async () => {
    try {
      const keys = await caches.keys();
      await Promise.all(keys.map((k) => caches.delete(k)));
    } catch (_) {}
    try {
      await self.registration.unregister();
    } catch (_) {}
    try {
      const clients = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
      for (const client of clients) {
        try { await client.navigate(client.url); } catch (_) {}
      }
    } catch (_) {}
  })());
});
`

const primaryWebRegisterSWNoop = "// Service worker registration disabled in primary Web WASM mode.\n"

func servePrimaryWebSWCleanup(w http.ResponseWriter, r *http.Request, subPath string) bool {
	lower := strings.ToLower(strings.TrimPrefix(subPath, "/"))
	var body string
	switch lower {
	case "sw.js", "sw-astrorder.js":
		body = primaryWebSWCleanupScript
		w.Header().Set("Service-Worker-Allowed", "/")
	case "registersw.js":
		body = primaryWebRegisterSWNoop
	default:
		return false
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
	return true
}

func hasMyGoPathTraversal(subPath string) bool {
	if strings.ContainsRune(subPath, '\x00') {
		return true
	}
	normalized := strings.ReplaceAll(subPath, `\`, "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func hasMyGoRawTraversal(rawSub string) bool {
	if hasMyGoPathTraversal(rawSub) {
		return true
	}
	lower := strings.ToLower(rawSub)
	if strings.Contains(lower, "%2e%2e") || strings.Contains(lower, "%5c..") || strings.Contains(lower, "..%5c") || strings.Contains(lower, "%00") {
		return true
	}
	if unescaped, err := url.PathUnescape(rawSub); err == nil && unescaped != rawSub {
		if hasMyGoPathTraversal(unescaped) {
			return true
		}
	}
	return false
}

func resolveMyGoWasmFile(root, subPath string) (string, os.FileInfo, error) {
	normalized := strings.ReplaceAll(subPath, `\`, "/")
	clean := path.Clean("/" + normalized)
	rel := strings.TrimPrefix(clean, "/")

	if rel == "" {
		indexPath := filepath.Join(root, "index.html")
		if resolved, info, ok := confinedRegularFile(root, indexPath); ok {
			return resolved, info, nil
		}
		if _, err := os.Lstat(indexPath); err == nil {
			return "", nil, os.ErrPermission
		}
		return "", nil, errMyGoBundleIndexMissing
	}

	candidate := filepath.Join(root, filepath.FromSlash(rel))
	if !isWithin(candidate, root) {
		return "", nil, os.ErrPermission
	}

	if linfo, err := os.Lstat(candidate); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			resolved, info, ok := confinedRegularFile(root, candidate)
			if !ok {
				return "", nil, os.ErrPermission
			}
			return resolved, info, nil
		}
		if linfo.IsDir() {
			indexInDir := filepath.Join(candidate, "index.html")
			if resolved, info, ok := confinedRegularFile(root, indexInDir); ok {
				return resolved, info, nil
			}
			return "", nil, os.ErrNotExist
		}
		if resolved, info, ok := confinedRegularFile(root, candidate); ok {
			return resolved, info, nil
		}
		return "", nil, os.ErrPermission
	}

	// Missing explicit static assets (.wasm, .js, .css, .png, .svg, .ico, .map, etc.)
	// must always return 404 rather than falling back to index.html, while dynamic
	// SPA routes with dotted IDs (e.g. /chat/sess.v2, /plugins/com.acme.tool/main)
	// still fall back cleanly to index.html.
	if !isDynamicWebSPARoute(clean) && path.Ext(path.Base(clean)) != "" {
		return "", nil, os.ErrNotExist
	}

	// Extensionless SPA routes fall back to index.html.
	fallback := filepath.Join(root, "index.html")
	if resolved, info, ok := confinedRegularFile(root, fallback); ok {
		return resolved, info, nil
	}
	if _, err := os.Lstat(fallback); err == nil {
		return "", nil, os.ErrPermission
	}
	return "", nil, errMyGoBundleIndexMissing
}

func isDynamicWebSPARoute(cleanPath string) bool {
	for _, prefix := range []string{"/chat/", "/sessions/", "/plugins/", "/integrations/"} {
		if strings.HasPrefix(cleanPath, prefix) {
			return true
		}
	}
	return false
}

func writeMyGoWasmMissing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, webBundleMissingHint)
	}
}

func mygoWasmContentType(ext string) string {
	switch ext {
	case ".wasm":
		return "application/wasm"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	default:
		return mime.TypeByExtension(ext)
	}
}

func mygoWasmCacheControl(ext string) string {
	switch ext {
	case ".html", ".htm", ".wasm":
		return "no-store"
	default:
		return "no-cache"
	}
}
