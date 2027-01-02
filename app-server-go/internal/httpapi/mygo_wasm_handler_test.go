package httpapi

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func createTestMyGoWasmBundle(t *testing.T, dir string) (htmlBody, wasmBody, jsBody []byte) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	htmlBody = []byte(`<!doctype html><html><body><script src="/wasm_exec.js"></script><script>fetch("/astrorder.wasm")</script></body></html>`)
	wasmBody = append([]byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}, bytes.Repeat([]byte{0x42}, 2048)...)
	jsBody = []byte("globalThis.Go = class Go {};\n")
	if err := os.WriteFile(filepath.Join(dir, "index.html"), htmlBody, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "astrorder.wasm"), wasmBody, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wasm_exec.js"), jsBody, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "icon.png"), []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return htmlBody, wasmBody, jsBody
}

func TestRootWebBundleAndEmbeddedPluginAllowlist(t *testing.T) {
	wasmDir := t.TempDir()
	htmlBody, wasmBody, jsBody := createTestMyGoWasmBundle(t, wasmDir)

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<main>Embedded SPA</main>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(staticDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "assets", "plugin.js"), []byte("console.log('embed');"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "favicon.ico"), []byte("ICO"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig()
	cfg.StaticDir = staticDir
	handler, err := NewHandlerChecked(Options{
		Config:      cfg,
		MyGoWasmDir: wasmDir,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked: %v", err)
	}

	// 1. Root GET / serves the new Web bundle directly (no /mygo prefix) with no-store
	//    and WITHOUT Cross-Origin-Embedder-Policy so same-origin iframes (?embed=1) never get refused.
	indexResp := request(t, handler, http.MethodGet, "/", nil, nil)
	if indexResp.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", indexResp.Code)
	}
	if got := indexResp.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("GET / Content-Type = %q, want text/html; charset=utf-8", got)
	}
	if got := indexResp.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET / Cache-Control = %q, want no-store", got)
	}
	if got := indexResp.Header().Get("Cross-Origin-Embedder-Policy"); got != "" {
		t.Errorf("GET / COEP = %q, want empty (COEP blocks embedded iframes)", got)
	}
	if got := indexResp.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("GET / X-Content-Type-Options = %q, want nosniff", got)
	}
	if !bytes.Equal(indexResp.Body.Bytes(), htmlBody) {
		t.Errorf("GET / body mismatch")
	}

	// 2. GET /astrorder.wasm serves application/wasm, ETag + no-cache (304 revalidation), uncompressed when no sidecars exist, without COEP.
	wasmResp := request(t, handler, http.MethodGet, "/astrorder.wasm", nil, map[string]string{
		"Accept-Encoding": "gzip",
	})
	if wasmResp.Code != http.StatusOK {
		t.Fatalf("GET /astrorder.wasm status = %d, want 200", wasmResp.Code)
	}
	if got := wasmResp.Header().Get("Content-Type"); got != "application/wasm" {
		t.Errorf("GET /astrorder.wasm Content-Type = %q, want application/wasm", got)
	}
	if got := wasmResp.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("GET /astrorder.wasm Cache-Control = %q, want no-cache", got)
	}
	if got := wasmResp.Header().Get("ETag"); got == "" {
		t.Errorf("GET /astrorder.wasm ETag is empty, want strong ETag")
	}
	if got := wasmResp.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Errorf("GET /astrorder.wasm Vary = %q, want Accept-Encoding", got)
	}
	if got := wasmResp.Header().Get("Cross-Origin-Embedder-Policy"); got != "" {
		t.Errorf("GET /astrorder.wasm COEP = %q, want empty", got)
	}
	if got := wasmResp.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("GET /astrorder.wasm Content-Encoding = %q, want empty (no precompressed sidecar)", got)
	}
	if !bytes.Equal(wasmResp.Body.Bytes(), wasmBody) {
		t.Errorf("GET /astrorder.wasm body mismatch (got %d bytes, want %d)", wasmResp.Body.Len(), len(wasmBody))
	}
	// 2b. Revalidation with matching ETag returns 304 Not Modified.
	wasm304 := request(t, handler, http.MethodGet, "/astrorder.wasm", nil, map[string]string{
		"If-None-Match": wasmResp.Header().Get("ETag"),
	})
	if wasm304.Code != http.StatusNotModified {
		t.Errorf("GET /astrorder.wasm If-None-Match status = %d, want 304", wasm304.Code)
	}

	// 2c. Pre-compressed .br and .gz sidecars + versioned ?v= query serve Content-Encoding & immutable caching.
	brBody := []byte("BROTLI-WASM-BYTES")
	gzBody := []byte("GZIP-WASM-BYTES")
	if err := os.WriteFile(filepath.Join(wasmDir, "astrorder.wasm.br"), brBody, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wasmDir, "astrorder.wasm.gz"), gzBody, 0o600); err != nil {
		t.Fatal(err)
	}
	brResp := request(t, handler, http.MethodGet, "/astrorder.wasm?v=deadbeef1234", nil, map[string]string{
		"Accept-Encoding": "gzip, deflate, br",
	})
	if brResp.Code != http.StatusOK {
		t.Fatalf("GET /astrorder.wasm?v=... (br) status = %d, want 200", brResp.Code)
	}
	if got := brResp.Header().Get("Content-Type"); got != "application/wasm" {
		t.Errorf("br Content-Type = %q, want application/wasm", got)
	}
	if got := brResp.Header().Get("Content-Encoding"); got != "br" {
		t.Errorf("br Content-Encoding = %q, want br", got)
	}
	if got := brResp.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("br Cache-Control = %q, want public, max-age=31536000, immutable", got)
	}
	if !bytes.Equal(brResp.Body.Bytes(), brBody) {
		t.Errorf("br body mismatch: got %q, want %q", brResp.Body.Bytes(), brBody)
	}
	gzResp := request(t, handler, http.MethodGet, "/astrorder.wasm?v=deadbeef1234", nil, map[string]string{
		"Accept-Encoding": "gzip, deflate",
	})
	if gzResp.Code != http.StatusOK || gzResp.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(gzResp.Body.Bytes(), gzBody) {
		t.Errorf("gzip sidecar failed: status=%d enc=%q body=%q", gzResp.Code, gzResp.Header().Get("Content-Encoding"), gzResp.Body.Bytes())
	}
	idResp := request(t, handler, http.MethodGet, "/astrorder.wasm?v=deadbeef1234", nil, map[string]string{
		"Accept-Encoding": "br;q=0, gzip;q=0",
	})
	if idResp.Code != http.StatusOK || idResp.Header().Get("Content-Encoding") != "" || !bytes.Equal(idResp.Body.Bytes(), wasmBody) {
		t.Errorf("q=0 fallback failed: status=%d enc=%q", idResp.Code, idResp.Header().Get("Content-Encoding"))
	}
	_ = os.Remove(filepath.Join(wasmDir, "astrorder.wasm.br"))
	_ = os.Remove(filepath.Join(wasmDir, "astrorder.wasm.gz"))

	// 3. GET /wasm_exec.js serves application/javascript.
	jsResp := request(t, handler, http.MethodGet, "/wasm_exec.js", nil, nil)
	if jsResp.Code != http.StatusOK {
		t.Fatalf("GET /wasm_exec.js status = %d, want 200", jsResp.Code)
	}
	jsMedia, _, err := mime.ParseMediaType(jsResp.Header().Get("Content-Type"))
	if err != nil || jsMedia != "application/javascript" {
		t.Errorf("GET /wasm_exec.js Content-Type = %q, want application/javascript", jsResp.Header().Get("Content-Type"))
	}
	if !bytes.Equal(jsResp.Body.Bytes(), jsBody) {
		t.Errorf("GET /wasm_exec.js body mismatch")
	}

	// 4. Legacy /mygo and /mygo/* bookmarks redirect 308 -> clean brand-free root URLs.
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/mygo", "/"},
		{"/mygo/", "/"},
		{"/mygo?token=abc&perf=1", "/?token=abc&perf=1"},
		{"/mygo/chat/s-1?x=1", "/chat/s-1?x=1"},
	} {
		redir := request(t, handler, http.MethodGet, tc.path, nil, nil)
		if redir.Code != http.StatusPermanentRedirect || redir.Header().Get("Location") != tc.want {
			t.Errorf("GET %s = %d Location=%q, want 308 %q", tc.path, redir.Code, redir.Header().Get("Location"), tc.want)
		}
	}
	postResp := request(t, handler, http.MethodPost, "/mygo/", nil, nil)
	if postResp.Code != http.StatusMethodNotAllowed || postResp.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST /mygo/ = %d Allow=%q, want 405", postResp.Code, postResp.Header().Get("Allow"))
	}

	// 5. Embedded plugin/viewer/QR/mobile routes & shared static assets stay hosted in the same server.
	embeddedRoutes := []string{
		"/ext-page/drawio-viewer/drawio-viewer",
		"/sidecar-preview?kind=pdf&embed=1",
		"/im-bridge?embed=1",
		"/studio?embed=1",
		"/web-sentinel?embed=1",
		"/colab-compute?embed=1",
		"/noosphere/voice?embed=1&fullscreen=1",
		"/settings?tab=redaction&embed=1",
		"/qr-login",
		"/mobile",
	}
	for _, rt := range embeddedRoutes {
		resp := request(t, handler, http.MethodGet, rt, nil, nil)
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Embedded SPA") {
			t.Errorf("GET %s = %d %q, want Embedded SPA", rt, resp.Code, resp.Body.String())
		}
		if resp.Header().Get("Cross-Origin-Embedder-Policy") != "" {
			t.Errorf("GET %s unexpectedly received COEP header %q", rt, resp.Header().Get("Cross-Origin-Embedder-Policy"))
		}
	}
	assetResp := request(t, handler, http.MethodGet, "/assets/plugin.js", nil, nil)
	if assetResp.Code != http.StatusOK || !strings.Contains(assetResp.Body.String(), "console.log('embed')") {
		t.Errorf("GET /assets/plugin.js = %d %q", assetResp.Code, assetResp.Body.String())
	}
	icoResp := request(t, handler, http.MethodGet, "/favicon.ico", nil, nil)
	if icoResp.Code != http.StatusOK || icoResp.Body.String() != "ICO" {
		t.Errorf("GET /favicon.ico = %d %q", icoResp.Code, icoResp.Body.String())
	}

	// 6. /health & /api/* remain unaffected.
	healthResp := request(t, handler, http.MethodGet, "/health", nil, nil)
	if healthResp.Code != http.StatusOK {
		t.Fatalf("GET /health = %d, want 200", healthResp.Code)
	}
	apiMissing := request(t, handler, http.MethodGet, "/api/v1/does-not-exist", nil, nil)
	if apiMissing.Code != http.StatusNotFound || apiMissing.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("GET /api/v1/does-not-exist = %d %q", apiMissing.Code, apiMissing.Header().Get("Content-Type"))
	}
}

func TestRootWebMissingAssetsAndSPAFallback(t *testing.T) {
	wasmDir := t.TempDir()
	htmlBody, _, _ := createTestMyGoWasmBundle(t, wasmDir)

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<main>Embedded SPA</main>"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig()
	cfg.StaticDir = staticDir
	handler := NewHandler(Options{
		Config:      cfg,
		MyGoWasmDir: wasmDir,
	})

	// Missing static assets with extensions must return 404 (never index.html).
	missingAssets := []string{
		"/missing.wasm",
		"/missing.js",
		"/styles.css",
		"/logo.png",
		"/icon.svg",
		"/app.js.map",
		"/nested/chunk.mjs",
	}
	for _, target := range missingAssets {
		resp := request(t, handler, http.MethodGet, target, nil, nil)
		if resp.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, resp.Code)
		}
		if bytes.Contains(resp.Body.Bytes(), htmlBody) || strings.Contains(resp.Body.String(), "Embedded SPA") {
			t.Errorf("GET %s unexpectedly returned index.html body", target)
		}
	}

	// Extensionless SPA routes AND standalone top-level plugin pages (without ?embed=1)
	// plus dynamic routes with dotted IDs fall back to the primary Web shell index.html.
	for _, spaRoute := range []string{
		"/chat",
		"/chat/sess.v2",
		"/sessions/s-42",
		"/noosphere/pulse",
		"/meetings",
		"/settings",
		"/web-sentinel",
		"/im-bridge",
		"/studio",
		"/colab-compute",
		"/plugins/com.acme.tool/main",
	} {
		resp := request(t, handler, http.MethodGet, spaRoute, nil, nil)
		if resp.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", spaRoute, resp.Code)
			continue
		}
		if !bytes.Equal(resp.Body.Bytes(), htmlBody) {
			t.Errorf("GET %s body mismatch (expected Web index.html fallback)", spaRoute)
		}
		if got := resp.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", spaRoute, got)
		}
		if got := resp.Header().Get("Cross-Origin-Embedder-Policy"); got != "" {
			t.Errorf("GET %s COEP = %q, want empty", spaRoute, got)
		}
	}
}

func TestRootWebPathTraversalRejected(t *testing.T) {
	parentDir := t.TempDir()
	secretPath := filepath.Join(parentDir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("TOP_SECRET_DATA"), 0o600); err != nil {
		t.Fatal(err)
	}
	wasmDir := filepath.Join(parentDir, "web")
	createTestMyGoWasmBundle(t, wasmDir)

	if runtime.GOOS != "windows" {
		if err := os.Symlink(secretPath, filepath.Join(wasmDir, "escape.txt")); err != nil {
			t.Fatal(err)
		}
	}

	handler := NewHandler(Options{
		Config:      testConfig(),
		MyGoWasmDir: wasmDir,
	})

	traversalPaths := []string{
		"/../secret.txt",
		"/sub/../../secret.txt",
		"/%2e%2e/secret.txt",
		"/..%5csecret.txt",
		"/sub%5c..%5c..%5csecret.txt",
		"/mygo/../secret.txt",
		"/mygo/%2e%2e/secret.txt",
	}
	for _, target := range traversalPaths {
		req := httptest.NewRequest(http.MethodGet, "http://testserver"+target, nil)
		if strings.Contains(target, "..") && !strings.Contains(target, "%") {
			req.URL.Path = target
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s status = %d, want 403 (body=%q)", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "TOP_SECRET_DATA") {
			t.Fatalf("GET %s leaked outside file content", target)
		}
	}

	if runtime.GOOS != "windows" {
		symlinkResp := request(t, handler, http.MethodGet, "/escape.txt", nil, nil)
		if symlinkResp.Code != http.StatusForbidden {
			t.Errorf("symlink escape status = %d, want 403", symlinkResp.Code)
		}
		if strings.Contains(symlinkResp.Body.String(), "TOP_SECRET_DATA") {
			t.Fatal("symlink escape leaked outside file content")
		}
	}
}

func TestRootWebAbsentDirGracefulFallback(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<main>Fallback SPA</main>"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig()
	cfg.StaticDir = staticDir
	// Must NOT fail server startup even when Web bundle dir does not exist on disk.
	handler, err := NewHandlerChecked(Options{
		Config:      cfg,
		MyGoWasmDir: missingDir,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked unexpectedly failed with missing Web bundle dir: %v", err)
	}

	// Falls back gracefully to StaticDir when Web bundle is absent.
	resp := request(t, handler, http.MethodGet, "/", nil, nil)
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Fallback SPA") {
		t.Fatalf("GET / with missing web dir = %d %q, want 200 Fallback SPA", resp.Code, resp.Body.String())
	}

	// Explicit empty directory without index.html returns 404 hint rather than silent confusion.
	emptyDir := t.TempDir()
	emptyHandler, err := NewHandlerChecked(Options{
		Config:      cfg,
		MyGoWasmDir: emptyDir,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked with empty Web bundle dir: %v", err)
	}
	emptyResp := request(t, emptyHandler, http.MethodGet, "/", nil, nil)
	if emptyResp.Code != http.StatusNotFound || !strings.Contains(emptyResp.Body.String(), "Astrorder Web bundle is not available") {
		t.Errorf("GET / with empty explicit web dir = %d %q", emptyResp.Code, emptyResp.Body.String())
	}
}

func TestRootWebResolutionOrder(t *testing.T) {
	base := t.TempDir()

	explicitDir := filepath.Join(base, "explicit")
	envDir := filepath.Join(base, "env")
	staticParent := filepath.Join(base, "install", "server", "frontend")
	staticRoot := filepath.Join(staticParent, "dist")
	siblingWeb := filepath.Join(staticParent, "web")
	siblingLegacyWeb := filepath.Join(staticParent, "mygo-web")
	nestedWeb := filepath.Join(staticRoot, "web")
	repoRoot := filepath.Join(base, "repo")
	workspaceWeb := filepath.Join(repoRoot, "astrorder-mygo", "dist", "web")
	appServerDir := filepath.Join(repoRoot, "app-server-go")

	for _, dir := range []string{explicitDir, envDir, staticRoot, appServerDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, bundleDir := range []string{siblingWeb, siblingLegacyWeb, nestedWeb, workspaceWeb} {
		createTestMyGoWasmBundle(t, bundleDir)
	}

	eval := func(p string) string {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 1a. Explicit Options dir takes highest precedence.
	h := newMyGoWasmHandlerWithContext(explicitDir, envDir, staticRoot, appServerDir, "")
	if got := h.resolveRoot(); got != eval(explicitDir) {
		t.Fatalf("priority 1a got %q, want %q", got, eval(explicitDir))
	}

	// 1a missing explicit dir must NOT silently leak lower-priority directories.
	hMissingExplicit := newMyGoWasmHandlerWithContext(filepath.Join(base, "nope"), envDir, staticRoot, appServerDir, "")
	if got := hMissingExplicit.resolveRoot(); got != "" {
		t.Fatalf("missing explicit dir unexpectedly fell back to %q", got)
	}

	// 1b. Env dir wins when Options dir is empty.
	h = newMyGoWasmHandlerWithContext("", envDir, staticRoot, appServerDir, "")
	if got := h.resolveRoot(); got != eval(envDir) {
		t.Fatalf("priority 1b got %q, want %q", got, eval(envDir))
	}

	// 2a. Brand-free <staticRoot>/../web wins over deprecated mygo-web.
	h = newMyGoWasmHandlerWithContext("", "", staticRoot, appServerDir, "")
	if got := h.resolveRoot(); got != eval(siblingWeb) {
		t.Fatalf("priority 2a got %q, want %q", got, eval(siblingWeb))
	}

	// 2b. Deprecated <staticRoot>/../mygo-web still works when ../web is absent.
	if err := os.RemoveAll(siblingWeb); err != nil {
		t.Fatal(err)
	}
	if got := h.resolveRoot(); got != eval(siblingLegacyWeb) {
		t.Fatalf("priority 2b got %q, want %q", got, eval(siblingLegacyWeb))
	}

	// 2c. <staticRoot>/web works next.
	if err := os.RemoveAll(siblingLegacyWeb); err != nil {
		t.Fatal(err)
	}
	if got := h.resolveRoot(); got != eval(nestedWeb) {
		t.Fatalf("priority 2c got %q, want %q", got, eval(nestedWeb))
	}

	// 2d. Isolated temp staticRoot with no sibling web dir must NOT hijack unrelated repo workDir.
	if err := os.RemoveAll(nestedWeb); err != nil {
		t.Fatal(err)
	}
	if got := h.resolveRoot(); got != "" {
		t.Fatalf("isolated staticRoot unexpectedly hijacked %q", got)
	}

	// 3. Sibling workspace fallback works when staticRoot is empty.
	hNoStatic := newMyGoWasmHandlerWithContext("", "", "", appServerDir, "")
	if got := hNoStatic.resolveRoot(); got != eval(workspaceWeb) {
		t.Fatalf("priority 3 got %q, want %q", got, eval(workspaceWeb))
	}

	// End-to-end ASTRORDER_WEB_DIR env test via NewHandlerChecked.
	t.Setenv(webBundleEnvVar, envDir)
	createTestMyGoWasmBundle(t, envDir)
	envHandler, err := NewHandlerChecked(Options{Config: testConfig()})
	if err != nil {
		t.Fatalf("NewHandlerChecked with env: %v", err)
	}
	envResp := request(t, envHandler, http.MethodGet, "/astrorder.wasm", nil, nil)
	if envResp.Code != http.StatusOK || envResp.Header().Get("Content-Type") != "application/wasm" {
		t.Fatalf("env handler GET /astrorder.wasm = %d ct=%q", envResp.Code, envResp.Header().Get("Content-Type"))
	}
}

func TestRootWebEndToEndLegacyRedirectAndSymlinkRoot(t *testing.T) {
	realBundle := t.TempDir()
	_, wasmBody, jsBody := createTestMyGoWasmBundle(t, realBundle)

	bundleRoot := realBundle
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "web-link")
		if err := os.Symlink(realBundle, link); err != nil {
			t.Fatal(err)
		}
		bundleRoot = link
	}

	handler, err := NewHandlerChecked(Options{
		Config:      testConfig(),
		MyGoWasmDir: bundleRoot,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked: %v", err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	// Follow legacy GET /mygo?perf=1 -> 308 -> /?perf=1 and verify root asset URLs resolve cleanly.
	resp, err := http.Get(srv.URL + "/mygo?perf=1")
	if err != nil {
		t.Fatalf("GET /mygo?perf=1: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("final status = %d, want 200", resp.StatusCode)
	}
	if resp.Request.URL.Path != "/" || resp.Request.URL.RawQuery != "perf=1" {
		t.Fatalf("final URL = %s, want /?perf=1", resp.Request.URL.String())
	}

	baseURL := resp.Request.URL
	wasmRef, err := baseURL.Parse("/astrorder.wasm")
	if err != nil || wasmRef.Path != "/astrorder.wasm" {
		t.Fatalf("wasm URL = %v (err=%v)", wasmRef, err)
	}
	jsRef, err := baseURL.Parse("/wasm_exec.js")
	if err != nil || jsRef.Path != "/wasm_exec.js" {
		t.Fatalf("js URL = %v (err=%v)", jsRef, err)
	}
	apiRef, err := baseURL.Parse("/api/v1/bootstrap")
	if err != nil || apiRef.Path != "/api/v1/bootstrap" {
		t.Fatalf("api URL = %v (err=%v)", apiRef, err)
	}
	wsBase, err := url.Parse(baseURL.Scheme + "://" + baseURL.Host)
	if err != nil || wsBase.Host != baseURL.Host || wsBase.Path != "" {
		t.Fatalf("origin base = %v (err=%v)", wsBase, err)
	}

	wResp, err := http.Get(wasmRef.String())
	if err != nil {
		t.Fatalf("GET %s: %v", wasmRef, err)
	}
	gotWasm, _ := io.ReadAll(wResp.Body)
	wResp.Body.Close()
	if wResp.StatusCode != http.StatusOK || !bytes.Equal(gotWasm, wasmBody) {
		t.Fatalf("fetched wasm mismatch: status=%d len=%d", wResp.StatusCode, len(gotWasm))
	}

	jResp, err := http.Get(jsRef.String())
	if err != nil {
		t.Fatalf("GET %s: %v", jsRef, err)
	}
	gotJS, _ := io.ReadAll(jResp.Body)
	jResp.Body.Close()
	if jResp.StatusCode != http.StatusOK || !bytes.Equal(gotJS, jsBody) {
		t.Fatalf("fetched wasm_exec.js mismatch: status=%d len=%d", jResp.StatusCode, len(gotJS))
	}

	// HEAD /astrorder.wasm returns 200 with headers and empty body.
	headResp, err := http.Head(wasmRef.String())
	if err != nil {
		t.Fatalf("HEAD %s: %v", wasmRef, err)
	}
	headBody, _ := io.ReadAll(headResp.Body)
	headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK || len(headBody) != 0 || headResp.Header.Get("Content-Type") != "application/wasm" {
		t.Fatalf("HEAD wasm = %d ct=%q len=%d", headResp.StatusCode, headResp.Header.Get("Content-Type"), len(headBody))
	}
}

func TestPrimaryWebServesSelfUnregisteringSWToPreventEmbedRecursion(t *testing.T) {
	staticDir := t.TempDir()
	wasmDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<!doctype html><title>Legacy React</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "sw.js"), []byte("/* legacy workbox precache */"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "registerSW.js"), []byte("navigator.serviceWorker.register('/sw.js')"), 0o644); err != nil {
		t.Fatal(err)
	}
	createTestMyGoWasmBundle(t, wasmDir)

	cfg := testConfig()
	cfg.StaticDir = staticDir
	handler, err := NewHandlerChecked(Options{Config: cfg, MyGoWasmDir: wasmDir})
	if err != nil {
		t.Fatalf("NewHandlerChecked: %v", err)
	}

	for _, swPath := range []string{"/sw.js", "/sw-astrorder.js"} {
		swResp := request(t, handler, http.MethodGet, swPath, nil, nil)
		if swResp.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", swPath, swResp.Code)
		}
		body := swResp.Body.String()
		if !strings.Contains(body, "self.registration.unregister()") {
			t.Fatalf("GET %s must serve self-unregistering cleanup worker, got: %q", swPath, body)
		}
		if strings.Contains(body, "includeUncontrolled") || strings.Contains(body, "client.navigate") {
			t.Fatalf("GET %s must never force-navigate uncontrolled windows (causes /mobile reload loop and desktop WASM reloads): %q", swPath, body)
		}
		if got := swResp.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("GET %s Cache-Control = %q, want no-store", swPath, got)
		}
		if got := swResp.Header().Get("X-Astrorder-SW-Disabled"); got != "1" {
			t.Fatalf("GET %s X-Astrorder-SW-Disabled = %q, want 1", swPath, got)
		}
	}

	regResp := request(t, handler, http.MethodGet, "/registerSW.js", nil, nil)
	if regResp.Code != http.StatusOK || strings.Contains(regResp.Body.String(), "serviceWorker.register") {
		t.Fatalf("GET /registerSW.js must be disabled no-op, got status=%d body=%q", regResp.Code, regResp.Body.String())
	}
	if got := regResp.Header().Get("X-Astrorder-SW-Disabled"); got != "1" {
		t.Fatalf("GET /registerSW.js X-Astrorder-SW-Disabled = %q, want 1", got)
	}

	embedResp := request(t, handler, http.MethodGet, "/settings?tab=redaction&embed=1", nil, nil)
	if embedResp.Code != http.StatusOK || !strings.Contains(embedResp.Body.String(), "Legacy React") {
		t.Fatalf("GET /settings?tab=redaction&embed=1 must serve legacy React SPA, got status=%d body=%q", embedResp.Code, embedResp.Body.String())
	}
}

func TestMyGoWasmQRLoginAllowlist(t *testing.T) {
	wasmDir := t.TempDir()
	createTestMyGoWasmBundle(t, wasmDir)

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<main>QR React SPA</main>"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig()
	cfg.StaticDir = staticDir
	handler, err := NewHandlerChecked(Options{
		Config:      cfg,
		MyGoWasmDir: wasmDir,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked: %v", err)
	}

	iphoneUA := "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	androidUA := "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"

	for _, tc := range []struct {
		name string
		path string
		ua   string
	}{
		{"desktop /auth/qr", "/auth/qr", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0.0.0"},
		{"iphone /auth/qr", "/auth/qr", iphoneUA},
		{"android /auth/qr/scan", "/auth/qr/scan", androidUA},
		{"iphone /auth/qr/scan", "/auth/qr/scan", iphoneUA},
		{"legacy /qr-login", "/qr-login", iphoneUA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := request(t, handler, http.MethodGet, tc.path, nil, map[string]string{
				"User-Agent": tc.ua,
			})
			if resp.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d (Location=%q), want 200", tc.path, resp.Code, resp.Header().Get("Location"))
			}
			if !strings.Contains(resp.Body.String(), "QR React SPA") {
				t.Fatalf("GET %s served wrong body: %q", tc.path, resp.Body.String())
			}
		})
	}
}

func TestMyGoWasmMobileRedirectAndDesktopSwitch(t *testing.T) {
	wasmDir := t.TempDir()
	htmlBody, wasmBody, _ := createTestMyGoWasmBundle(t, wasmDir)

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<main>Mobile React SPA</main>"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig()
	cfg.StaticDir = staticDir
	handler, err := NewHandlerChecked(Options{
		Config:      cfg,
		MyGoWasmDir: wasmDir,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked: %v", err)
	}

	iphoneUA := "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	androidUA := "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"
	wechatUA := "Mozilla/5.0 (Linux; Android 14; 23116PN5BC) AppleWebKit/537.36 (KHTML, like Gecko) Mobile Safari/537.36 MicroMessenger/8.0.50"
	ipadUA := "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
	desktopUA := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	// 1. Mobile UAs on / and /chat/:id redirect 302 to /mobile (avoiding 50MB desktop WASM).
	for _, tc := range []struct {
		name    string
		path    string
		headers map[string]string
		wantLoc string
	}{
		{"iphone root", "/", map[string]string{"User-Agent": iphoneUA}, "/mobile"},
		{"android root", "/", map[string]string{"User-Agent": androidUA}, "/mobile"},
		{"wechat root", "/", map[string]string{"User-Agent": wechatUA}, "/mobile"},
		{"client hint mobile", "/", map[string]string{"Sec-CH-UA-Mobile": "?1"}, "/mobile"},
		{"android deep chat link", "/chat/sess-42?agent_id=codex", map[string]string{"User-Agent": androidUA}, "/mobile/chat/sess-42?agent_id=codex"},
		{"iphone settings fallback", "/settings", map[string]string{"User-Agent": iphoneUA}, "/mobile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := request(t, handler, http.MethodGet, tc.path, nil, tc.headers)
			if resp.Code != http.StatusFound || resp.Header().Get("Location") != tc.wantLoc {
				t.Fatalf("GET %s = %d Location=%q, want 302 %q", tc.path, resp.Code, resp.Header().Get("Location"), tc.wantLoc)
			}
			if got := resp.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("GET %s Cache-Control = %q, want no-store", tc.path, got)
			}
			vary := strings.Join(resp.Header().Values("Vary"), ", ")
			if !strings.Contains(vary, "User-Agent") || !strings.Contains(vary, "Sec-CH-UA-Mobile") {
				t.Errorf("GET %s Vary = %q, want User-Agent and Sec-CH-UA-Mobile", tc.path, vary)
			}
		})
	}

	// 2. Desktop UAs, iPad, and Sec-CH-UA-Mobile:?0 stay on Desktop WASM.
	for _, tc := range []struct {
		name    string
		headers map[string]string
	}{
		{"desktop chrome", map[string]string{"User-Agent": desktopUA}},
		{"ipad", map[string]string{"User-Agent": ipadUA}},
		{"request desktop site hint", map[string]string{"User-Agent": androidUA, "Sec-CH-UA-Mobile": "?0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := request(t, handler, http.MethodGet, "/", nil, tc.headers)
			if resp.Code != http.StatusOK || !bytes.Equal(resp.Body.Bytes(), htmlBody) {
				t.Fatalf("GET / (%s) = %d, want 200 Desktop WASM", tc.name, resp.Code)
			}
		})
	}

	// 3. Explicit ?desktop=1 / ?view=desktop bypasses mobile redirect and persists desktop cookie.
	for _, optPath := range []string{"/?desktop=1", "/?view=desktop"} {
		resp := request(t, handler, http.MethodGet, optPath, nil, map[string]string{"User-Agent": iphoneUA})
		if resp.Code != http.StatusOK || !bytes.Equal(resp.Body.Bytes(), htmlBody) {
			t.Fatalf("GET %s (iphone) = %d, want 200 Desktop WASM", optPath, resp.Code)
		}
		if !strings.Contains(resp.Header().Get("Set-Cookie"), webViewPrefCookieName+"="+webViewPrefDesktop) {
			t.Fatalf("GET %s missing desktop preference cookie: %q", optPath, resp.Header().Get("Set-Cookie"))
		}
	}

	// 4. Persisted desktop cookie keeps phone on Desktop WASM without repeating ?desktop=1.
	cookieResp := request(t, handler, http.MethodGet, "/", nil, map[string]string{
		"User-Agent": iphoneUA,
		"Cookie":     webViewPrefCookieName + "=" + webViewPrefDesktop,
	})
	if cookieResp.Code != http.StatusOK || !bytes.Equal(cookieResp.Body.Bytes(), htmlBody) {
		t.Fatalf("GET / with desktop cookie = %d, want 200 Desktop WASM", cookieResp.Code)
	}

	// 5. Explicit ?desktop=0 or ?view=mobile clears desktop cookie and returns to /mobile.
	backMobile := request(t, handler, http.MethodGet, "/?desktop=0", nil, map[string]string{
		"User-Agent": iphoneUA,
		"Cookie":     webViewPrefCookieName + "=" + webViewPrefDesktop,
	})
	if backMobile.Code != http.StatusFound || backMobile.Header().Get("Location") != "/mobile" {
		t.Fatalf("GET /?desktop=0 = %d Location=%q, want 302 /mobile", backMobile.Code, backMobile.Header().Get("Location"))
	}
	if !strings.Contains(backMobile.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("GET /?desktop=0 must clear desktop cookie, got %q", backMobile.Header().Get("Set-Cookie"))
	}

	// 6. Switch-back from /mobile?desktop=1 or /mobile/chat/s-1?view=desktop sets desktop cookie and redirects to desktop shell.
	switchRoot := request(t, handler, http.MethodGet, "/mobile?desktop=1", nil, map[string]string{"User-Agent": iphoneUA})
	if switchRoot.Code != http.StatusFound || switchRoot.Header().Get("Location") != "/" {
		t.Fatalf("GET /mobile?desktop=1 = %d Location=%q, want 302 /", switchRoot.Code, switchRoot.Header().Get("Location"))
	}
	if !strings.Contains(switchRoot.Header().Get("Set-Cookie"), webViewPrefCookieName+"="+webViewPrefDesktop) {
		t.Fatalf("GET /mobile?desktop=1 missing desktop cookie: %q", switchRoot.Header().Get("Set-Cookie"))
	}
	switchChat := request(t, handler, http.MethodGet, "/mobile/chat/s-1?view=desktop&agent_id=codex", nil, map[string]string{"User-Agent": iphoneUA})
	if switchChat.Code != http.StatusFound || switchChat.Header().Get("Location") != "/chat/s-1?agent_id=codex" {
		t.Fatalf("GET /mobile/chat/s-1?view=desktop = %d Location=%q, want 302 /chat/s-1?agent_id=codex", switchChat.Code, switchChat.Header().Get("Location"))
	}

	// 7. Static WASM assets are never redirected on mobile UA (needed when phone uses ?desktop=1).
	wasmAsset := request(t, handler, http.MethodGet, "/astrorder.wasm", nil, map[string]string{"User-Agent": iphoneUA})
	if wasmAsset.Code != http.StatusOK || !bytes.Equal(wasmAsset.Body.Bytes(), wasmBody) {
		t.Fatalf("GET /astrorder.wasm (iphone) = %d, want 200", wasmAsset.Code)
	}

	// 8. When StaticDir is unavailable, mobile UA must NOT redirect to a nonexistent /mobile.
	wasmOnlyHandler := NewHandler(Options{Config: testConfig(), MyGoWasmDir: wasmDir})
	noStaticResp := request(t, wasmOnlyHandler, http.MethodGet, "/", nil, map[string]string{"User-Agent": iphoneUA})
	if noStaticResp.Code != http.StatusOK || !bytes.Equal(noStaticResp.Body.Bytes(), htmlBody) {
		t.Fatalf("GET / without StaticDir = %d, want 200 WASM fallback", noStaticResp.Code)
	}
}

func TestMyGoWasmXForwardedHostAndSecureCookie(t *testing.T) {
	handler := NewHandler(Options{Config: testConfig()})

	// 1. Reverse-proxied POST /api/v1/auth/session with X-Forwarded-Host + X-Forwarded-Proto: https.
	loginResp := request(t, handler, http.MethodPost, "/api/v1/auth/session", strings.NewReader(`{"token":"browser-secret"}`), map[string]string{
		"Origin":            "https://ao.651971564.xyz",
		"X-Forwarded-Host":  "ao.651971564.xyz, 127.0.0.1:30002",
		"X-Forwarded-Proto": "https",
		"Content-Type":      "application/json",
	})
	if loginResp.Code != http.StatusOK {
		t.Fatalf("proxied login = %d %s, want 200", loginResp.Code, loginResp.Body.String())
	}
	if sc := loginResp.Header().Get("Set-Cookie"); !strings.Contains(sc, "Secure") || !strings.Contains(sc, "HttpOnly") {
		t.Fatalf("proxied HTTPS login cookie missing Secure/HttpOnly: %q", sc)
	}

	// 2. Mismatched Origin or malformed X-Forwarded-Host is still rejected with 403.
	badOrigin := request(t, handler, http.MethodPost, "/api/v1/auth/session", strings.NewReader(`{"token":"browser-secret"}`), map[string]string{
		"Origin":           "https://evil.tld",
		"X-Forwarded-Host": "ao.651971564.xyz",
		"Content-Type":     "application/json",
	})
	if badOrigin.Code != http.StatusForbidden {
		t.Fatalf("mismatched Origin = %d, want 403", badOrigin.Code)
	}
	malformedXFH := request(t, handler, http.MethodPost, "/api/v1/auth/session", strings.NewReader(`{"token":"browser-secret"}`), map[string]string{
		"Origin":           "https://evil.tld",
		"X-Forwarded-Host": "evil.tld/injected",
		"Content-Type":     "application/json",
	})
	if malformedXFH.Code != http.StatusForbidden {
		t.Fatalf("malformed X-Forwarded-Host = %d, want 403", malformedXFH.Code)
	}

	// 3. Reverse-proxied QR create accepts X-Forwarded-Host and sets Secure cookie on HTTPS.
	qrResp := request(t, handler, http.MethodPost, "/api/v1/auth/qr/create", strings.NewReader(`{}`), map[string]string{
		"Origin":            "https://ao.651971564.xyz",
		"X-Forwarded-Host":  "ao.651971564.xyz",
		"X-Forwarded-Proto": "https",
		"Content-Type":      "application/json",
	})
	if qrResp.Code != http.StatusOK {
		t.Fatalf("proxied QR create = %d %s, want 200", qrResp.Code, qrResp.Body.String())
	}
	if sc := qrResp.Header().Get("Set-Cookie"); !strings.Contains(sc, "Secure") {
		t.Fatalf("proxied HTTPS QR cookie missing Secure: %q", sc)
	}

	// 4. Reverse-proxied DELETE /api/v1/auth/session accepts X-Forwarded-Host and clears Secure cookie.
	logoutResp := request(t, handler, http.MethodDelete, "/api/v1/auth/session", nil, map[string]string{
		"Origin":            "https://ao.651971564.xyz",
		"X-Forwarded-Host":  "ao.651971564.xyz",
		"X-Forwarded-Proto": "https",
	})
	if logoutResp.Code != http.StatusNoContent {
		t.Fatalf("proxied logout = %d, want 204", logoutResp.Code)
	}
	if sc := logoutResp.Header().Get("Set-Cookie"); !strings.Contains(sc, "Secure") || !strings.Contains(sc, "Max-Age=0") {
		t.Fatalf("proxied HTTPS logout cookie invalid: %q", sc)
	}
}
