package main

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigRejectsProductionAndRemoteTargets(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	for _, backend := range []string{"http://127.0.0.1:30001", "http://example.com:30102", "http://127.0.0.1:30102/api", "http://user:pass@127.0.0.1:30102", "https://127.0.0.1:30102"} {
		if _, err := loadConfig(backend, "", false); err == nil {
			t.Errorf("accepted unsafe target %q", backend)
		}
	}
	for _, name := range []string{"Astrorder", "Astrorder/a", "Astrorder/desktop"} {
		if _, err := loadConfig("", filepath.Join(os.Getenv("LOCALAPPDATA"), name), false); err == nil {
			t.Errorf("accepted production directory %q", name)
		}
	}
	if _, err := loadConfig("http://127.0.0.1:30102", "", false); err != nil {
		t.Fatal(err)
	}
}

func TestAssetsKeepBusinessRequestsOnExplicitBackend(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/test" || r.URL.Query().Get("session_id") != "isolation" {
			t.Errorf("lost route or context: %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	cfg, err := loadConfig(upstream.URL, "", false)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := assetHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/test?session_id=isolation", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"ok":true}` {
		t.Fatalf("proxy response: %d %s", w.Code, w.Body.String())
	}
	cfg.Backend = nil
	handler, err = assetHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/sessions", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured backend status = %d", w.Code)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/chat", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("React deep link status = %d", w.Code)
	}
}

func TestProxyPreservesWebviewBodyWithoutContentLength(t *testing.T) {
	const payload = `{"token":"isolated-fixture"}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != payload {
			t.Errorf("forwarded body = %q, error = %v", body, err)
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := assetHandler(Config{Backend: target})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/session", nil)
	// WebView2 supplies an opaque stream and may omit Content-Length.
	r.Body = io.NopCloser(strings.NewReader(payload))
	r.ContentLength = 0
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("proxy status = %d", w.Code)
	}
}

func TestIndexLoadsDesktopBridgeBeforeReactEntry(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	cfg, err := loadConfig("http://127.0.0.1:30102", "", false)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := assetHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/", "/index.html", "/chat/deep/link", "/integrations/site.local", "/ext-page/com.example.demo/board"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", route, nil))
		body := w.Body.String()
		bridge := strings.Index(body, `src="`+bridgePath+`"`)
		entry := strings.Index(body, `<script type="module" crossorigin`)
		if w.Code != 200 || bridge < 0 || entry < 0 || bridge > entry {
			t.Fatalf("%s: bridge must precede React entry (code=%d bridge=%d entry=%d)", route, w.Code, bridge, entry)
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", bridgePath, nil))
	script := w.Body.String()
	if !strings.Contains(script, `window.__ASTRORDER_BACKEND_HOST__ = "127.0.0.1:30102"`) || !strings.Contains(script, "svc.ReportReady()") {
		t.Fatalf("bridge script missing backend host or ready report:\n%s", script)
	}
	for _, forbidden := range []string{"CopyAccessToken", "confirm", "SaveImageDialog"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("bridge exposes privileged or bogus capability %q", forbidden)
		}
	}
	if w.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("bridge content type = %q", w.Header().Get("Content-Type"))
	}
}

func TestBridgeWithoutBackendInjectsNoHost(t *testing.T) {
	if !strings.Contains(string(bridgeScript(Config{})), `window.__ASTRORDER_BACKEND_HOST__ = "";`) {
		t.Fatal("bridge must not inject a default backend")
	}
}

func TestDaemonStopConfirmationTreatsAmbiguityAsActive(t *testing.T) {
	cases := []struct {
		name   string
		daemon map[string]any
		want   bool
	}{
		{"unreadable", nil, true},
		{"unknown state", map[string]any{"state": "unknown"}, true},
		{"active sessions", map[string]any{"state": "running", "active_sessions": map[string]any{"s": "running"}}, true},
		{"missing activity", map[string]any{"state": "running"}, true},
		{"confirmed idle", map[string]any{"state": "running", "active_sessions": map[string]any{}}, false},
	}
	for _, tc := range cases {
		if got, _ := daemonStopNeedsConfirmation(tc.daemon); got != tc.want {
			t.Errorf("%s: needs confirmation = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDaemonStopWithoutDialogIsRefused(t *testing.T) {
	// No app/dialog: confirmation can never be granted implicitly.
	if (&ShellService{}).confirm("stop", "") {
		t.Fatal("confirmation granted without a native dialog")
	}
}

func TestOpenExternalRejectsNonWebURLs(t *testing.T) {
	s := &ShellService{}
	for _, target := range []string{"file:///C:/Windows/System32/calc.exe", "C:\\Windows\\notepad.exe", "shell:startup", "javascript:alert(1)", "http://", "ms-settings:"} {
		if err := s.OpenExternal(target); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("accepted %q: %v", target, err)
		}
	}
}

func TestPackagedAssetsAutoAuthenticateLocalWebviewAndRespectLogout(t *testing.T) {
	var seenAuth []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = append(seenAuth, r.Method+" "+r.URL.Path+"="+r.Header.Get("Authorization"))
		if r.URL.Path == "/api/v1/auth/session" && r.Method == http.MethodGet && r.Header.Get("Authorization") == "Bearer local-secret" {
			http.SetCookie(w, &http.Cookie{Name: "astrorder_session", Value: "local-secret", Path: "/", HttpOnly: true})
			_, _ = w.Write([]byte(`{"authenticated":true}`))
			return
		}
		if r.URL.Path == "/api/v1/auth/session" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	calls := 0
	provider := func(context.Context) (string, error) {
		calls++
		return "local-secret", nil
	}
	handler, err := assetHandlerWithAuth(Config{Backend: target, Packaged: true}, provider)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Fresh install GET /api/v1/auth/session auto-injects Bearer auth and gets cookie.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"authenticated":true`) {
		t.Fatalf("fresh auto-auth failed: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Set-Cookie"), "astrorder_session=local-secret") {
		t.Fatalf("missing minted HttpOnly session cookie: %q", w.Header().Get("Set-Cookie"))
	}

	// 2. Explicit logout disables auto-injection on subsequent GET /api/v1/auth/session.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/auth/session", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d", w.Code)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil))
	if got := seenAuth[len(seenAuth)-1]; got != "GET /api/v1/auth/session=" {
		t.Fatalf("expected no auto-auth after explicit logout, got %q", got)
	}

	// 3. Dev mode (Packaged: false) must never inject credentials.
	devHandler, err := assetHandlerWithAuth(Config{Backend: target, Packaged: false}, provider)
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	devHandler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil))
	if got := seenAuth[len(seenAuth)-1]; got != "GET /api/v1/auth/session=" {
		t.Fatalf("dev mode unexpectedly injected auth: %q", got)
	}
	if calls == 0 {
		t.Fatal("expected packaged token provider to be called")
	}
}

func TestProxyInjectsOriginForWebviewRequestsWithoutOrigin(t *testing.T) {
	var seenOrigins []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		seenOrigins = append(seenOrigins, origin)
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		if origin == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := assetHandler(Config{Backend: target, Packaged: true})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Missing Origin (macOS WKWebView wails:// POST) gets backend origin and strips synthetic CORS headers.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/services/updates/check", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("missing origin status = %d, want 200", w.Code)
	}
	if got := seenOrigins[len(seenOrigins)-1]; got != upstream.URL {
		t.Fatalf("upstream Origin = %q, want %q", got, upstream.URL)
	}
	if acao := w.Header().Get("Access-Control-Allow-Origin"); acao != "" {
		t.Fatalf("synthetic Origin leaked Access-Control-Allow-Origin=%q", acao)
	}

	// 2. Opaque "null" Origin (WKWebView custom scheme) is also normalized to backend origin.
	reqNull := httptest.NewRequest(http.MethodPost, "/api/v1/services/kernels/operations", nil)
	reqNull.Header.Set("Origin", "null")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, reqNull)
	if w.Code != http.StatusOK {
		t.Fatalf("null origin status = %d, want 200", w.Code)
	}
	if got := seenOrigins[len(seenOrigins)-1]; got != upstream.URL {
		t.Fatalf("null origin upstream Origin = %q, want %q", got, upstream.URL)
	}

	// 3. Explicit Origin header must be forwarded verbatim so backend CSRF checks still enforce it.
	reqExplicit := httptest.NewRequest(http.MethodPost, "/api/v1/services/updates/check", nil)
	reqExplicit.Header.Set("Origin", "http://foreign.example")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, reqExplicit)
	if got := seenOrigins[len(seenOrigins)-1]; got != "http://foreign.example" {
		t.Fatalf("explicit origin was altered: got %q", got)
	}
	if acao := w.Header().Get("Access-Control-Allow-Origin"); acao != "http://foreign.example" {
		t.Fatalf("explicit origin response ACAO = %q, want http://foreign.example", acao)
	}
}

func TestEnsureAppVersionCurrentRestartsStaleAppOnlyOnMismatch(t *testing.T) {
	healthVersion := "0.1.5"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"astrorder","protocol_version":1,"version":"` + healthVersion + `"}`))
	}))
	defer srv.Close()
	backend, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	var actions []string
	runner := func(_ context.Context, target, action string, confirm bool) (map[string]any, error) {
		actions = append(actions, target+":"+action)
		return map[string]any{"ok": true, "state": "running"}, nil
	}

	// Mismatched version triggers app restart only (never daemon).
	if err := ensureAppVersionCurrent(context.Background(), backend, "0.1.7", runner); err != nil {
		t.Fatalf("unexpected error on mismatch: %v", err)
	}
	if len(actions) != 1 || actions[0] != "app:restart" {
		t.Fatalf("expected [app:restart], got %v", actions)
	}

	// Matching version does nothing.
	actions = nil
	healthVersion = "0.1.7"
	if err := ensureAppVersionCurrent(context.Background(), backend, "v0.1.7", runner); err != nil {
		t.Fatalf("unexpected error on match: %v", err)
	}
	if len(actions) != 0 {
		t.Fatalf("matching version should not restart, got %v", actions)
	}

	// Development shell never triggers version mismatch restart.
	healthVersion = "0.1.5"
	if err := ensureAppVersionCurrent(context.Background(), backend, "0.1.0-dev", runner); err != nil {
		t.Fatalf("unexpected error on dev: %v", err)
	}
	if len(actions) != 0 {
		t.Fatalf("dev shell should not restart, got %v", actions)
	}
}

func TestAssetsServeFromDiskFrontendDistWhenPresent(t *testing.T) {
	rootDir := t.TempDir()
	distDir := filepath.Join(rootDir, "frontend", "dist")
	if err := os.MkdirAll(filepath.Join(distDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	diskIndex := `<!doctype html><html><head><title>Disk App</title><script type="module" crossorigin src="/assets/app.js"></script></head><body><div id="root">disk-frontend-v1</div></body></html>`
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte(diskIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "assets", "app.js"), []byte(`console.log("from-disk-v1");`), 0o644); err != nil {
		t.Fatal(err)
	}

	handler, err := assetHandler(Config{RootDir: rootDir})
	if err != nil {
		t.Fatal(err)
	}

	for _, route := range []string{"/", "/index.html", "/chat/deep"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route, nil))
		body := w.Body.String()
		bridge := strings.Index(body, `src="`+bridgePath+`"`)
		entry := strings.Index(body, `<script type="module" crossorigin src="/assets/app.js">`)
		if w.Code != http.StatusOK || !strings.Contains(body, "disk-frontend-v1") || bridge < 0 || entry < 0 || bridge > entry {
			t.Fatalf("%s: expected disk index with injected bridge before module entry (code=%d bridge=%d entry=%d body=%q)", route, w.Code, bridge, entry, body)
		}
	}

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `from-disk-v1`) {
		t.Fatalf("expected disk /assets/app.js, got %d %q", w.Code, w.Body.String())
	}
}

func TestAssetsReloadDiskIndexOnUpdate(t *testing.T) {
	rootDir := t.TempDir()
	distDir := filepath.Join(rootDir, "frontend", "dist")
	if err := os.MkdirAll(filepath.Join(distDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(distDir, "index.html")
	v1 := `<!doctype html><html><head><script type="module" crossorigin src="/assets/v1.js"></script></head><body>disk-v1</body></html>`
	if err := os.WriteFile(indexPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}

	handler, err := assetHandler(Config{RootDir: rootDir})
	if err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "disk-v1") {
		t.Fatalf("initial index response: %d %q", w.Code, w.Body.String())
	}

	v2 := `<!doctype html><html><head><script type="module" crossorigin src="/assets/v2.js"></script></head><body>disk-v2-hot-reloaded</body></html>`
	if err := os.WriteFile(indexPath, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "assets", "v2.js"), []byte(`console.log("v2");`), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(indexPath, future, future); err != nil {
		t.Fatal(err)
	}

	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	bridge := strings.Index(body, `src="`+bridgePath+`"`)
	entry := strings.Index(body, `<script type="module" crossorigin src="/assets/v2.js">`)
	if w.Code != http.StatusOK || !strings.Contains(body, "disk-v2-hot-reloaded") || strings.Contains(body, "disk-v1") || bridge < 0 || entry < 0 || bridge > entry {
		t.Fatalf("updated index response did not reload with bridge (code=%d bridge=%d entry=%d body=%q)", w.Code, bridge, entry, body)
	}

	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/assets/v2.js", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `console.log("v2")`) {
		t.Fatalf("expected updated /assets/v2.js, got %d %q", w.Code, w.Body.String())
	}
}

func TestAssetsBlockServiceWorkerFiles(t *testing.T) {
	rootDir := t.TempDir()
	distDir := filepath.Join(rootDir, "frontend", "dist")
	if err := os.MkdirAll(filepath.Join(distDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte(`<!doctype html><html><head><script type="module" crossorigin src="/assets/app.js"></script></head><body></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "assets", "app.js"), []byte(`console.log("ok");`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, swFile := range []string{"sw-astrorder.js", "workbox-1234.js", "registerSW.js"} {
		if err := os.WriteFile(filepath.Join(distDir, swFile), []byte(`// sw`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	handler, err := assetHandler(Config{RootDir: rootDir})
	if err != nil {
		t.Fatal(err)
	}

	for _, swPath := range []string{"/sw-astrorder.js", "/workbox-1234.js", "/registerSW.js"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, swPath, nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404, got %d", swPath, w.Code)
		}
	}

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("/assets/app.js: expected 200, got %d", w.Code)
	}
}

func TestAssetsFallbackToEmbeddedWhenDiskDistMissing(t *testing.T) {
	rootDir := t.TempDir()
	files, err := fs.Sub(embedded, "assets")
	if err != nil {
		t.Fatal(err)
	}
	_, diskDir, err := resolveDesktopAppFS(Config{RootDir: rootDir}, files)
	if err != nil {
		t.Fatal(err)
	}
	if diskDir != "" {
		t.Fatalf("expected embedded fallback (diskDir == \"\"), got %q", diskDir)
	}

	rawEmbedded, err := fs.ReadFile(embedded, "assets/app/index.html")
	if err != nil {
		t.Fatal(err)
	}
	wantIndex, err := injectBridge(rawEmbedded)
	if err != nil {
		t.Fatal(err)
	}

	handler, err := assetHandler(Config{RootDir: rootDir})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK || w.Body.String() != string(wantIndex) {
		t.Fatalf("expected embedded fallback index (code=%d, len=%d, wantLen=%d)", w.Code, w.Body.Len(), len(wantIndex))
	}
}

func TestAssetsStudioRobotsBundledCacheProxyAndOfflineFallback(t *testing.T) {
	rootDir := t.TempDir()
	distDir := filepath.Join(rootDir, "frontend", "dist")
	defaultDir := filepath.Join(distDir, "studio-robots", "default")
	if err := os.MkdirAll(defaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte(`<!doctype html><html><head><script type="module" crossorigin src="/assets/app.js"></script></head><body></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	bundledDefault := []byte("RIFF\x10\x00\x00\x00WEBPVP8 bundled-default")
	if err := os.WriteFile(filepath.Join(defaultDir, "working.webp"), bundledDefault, 0o644); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	cachedCodexDir := filepath.Join(stateDir, "assets", "studio-robots", "codex")
	if err := os.MkdirAll(cachedCodexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachedCodex := []byte("RIFF\x10\x00\x00\x00WEBPVP8 cached-codex")
	if err := os.WriteFile(filepath.Join(cachedCodexDir, "working.webp"), cachedCodex, 0o644); err != nil {
		t.Fatal(err)
	}

	proxiedBody := []byte("RIFF\x10\x00\x00\x00WEBPVP8 proxied-fallback")
	var proxiedPaths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxiedPaths = append(proxiedPaths, r.URL.Path)
		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(proxiedBody)
	}))
	defer upstream.Close()
	backendURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	handler, err := assetHandler(Config{
		Backend:  backendURL,
		StateDir: stateDir,
		RootDir:  rootDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Step 1: Bundled studio-robots/default/working.webp served directly from appFiles.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/studio-robots/default/working.webp", nil))
	if w.Code != http.StatusOK || w.Body.String() != string(bundledDefault) {
		t.Fatalf("bundled default response = %d %q", w.Code, w.Body.String())
	}
	if len(proxiedPaths) != 0 {
		t.Fatalf("bundled default unexpectedly hit backend proxy: %v", proxiedPaths)
	}

	// Step 2: Cached non-default robot served from StateDir/assets/studio-robots with cache & content-type headers.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/studio-robots/codex/working.webp", nil))
	if w.Code != http.StatusOK || w.Body.String() != string(cachedCodex) {
		t.Fatalf("cached robot response = %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "public, max-age=604800" {
		t.Fatalf("cached robot Cache-Control = %q, want public, max-age=604800", got)
	}
	if got := w.Header().Get("Content-Type"); got != "image/webp" {
		t.Fatalf("cached robot Content-Type = %q, want image/webp", got)
	}
	if len(proxiedPaths) != 0 {
		t.Fatalf("cached robot unexpectedly hit backend proxy: %v", proxiedPaths)
	}

	// Step 3: Uncached non-default robot proxied to backend astrorder-app.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/studio-robots/engineer/working.webp", nil))
	if w.Code != http.StatusOK || w.Body.String() != string(proxiedBody) {
		t.Fatalf("proxied robot response = %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("proxied robot Cache-Control = %q, want no-store", got)
	}
	if len(proxiedPaths) != 1 || proxiedPaths[0] != "/studio-robots/engineer/working.webp" {
		t.Fatalf("expected backend proxy for /studio-robots/engineer/working.webp, got %v", proxiedPaths)
	}

	// Step 4: No backend configured falls back to studio-robots/default/<file> with Cache-Control: no-store.
	offlineHandler, err := assetHandler(Config{
		Backend:  nil,
		StateDir: stateDir,
		RootDir:  rootDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	offlineHandler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/studio-robots/engineer/working.webp", nil))
	if w.Code != http.StatusOK || w.Body.String() != string(bundledDefault) {
		t.Fatalf("offline fallback response = %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("offline fallback Cache-Control = %q, want no-store", got)
	}
	if got := w.Header().Get("Content-Type"); got != "image/webp" {
		t.Fatalf("offline fallback Content-Type = %q, want image/webp", got)
	}

	// Missing fallback file returns 404.
	w = httptest.NewRecorder()
	offlineHandler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/studio-robots/engineer/missing.webp", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing robot file status = %d, want 404", w.Code)
	}

	// Invalid / traversal / non-webp studio-robots paths return 404 (never index.html).
	for _, badPath := range []string{
		"/studio-robots/../index.html",
		"/studio-robots/codex/working.png",
		"/studio-robots/Codex/working.webp",
		"/studio-robots/codex",
		"/studio-robots/codex/sub/working.webp",
	} {
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, badPath, nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404, got %d", badPath, w.Code)
		}
	}
}
