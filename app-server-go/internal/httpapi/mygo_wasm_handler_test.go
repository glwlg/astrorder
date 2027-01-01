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

	swResp := request(t, handler, http.MethodGet, "/sw.js", nil, nil)
	if swResp.Code != http.StatusOK {
		t.Fatalf("GET /sw.js = %d", swResp.Code)
	}
	if !strings.Contains(swResp.Body.String(), "self.registration.unregister()") {
		t.Fatalf("GET /sw.js must serve self-unregistering cleanup worker, got: %q", swResp.Body.String())
	}
	if got := swResp.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("GET /sw.js Cache-Control = %q, want no-store", got)
	}

	regResp := request(t, handler, http.MethodGet, "/registerSW.js", nil, nil)
	if regResp.Code != http.StatusOK || strings.Contains(regResp.Body.String(), "serviceWorker.register") {
		t.Fatalf("GET /registerSW.js must be disabled no-op, got status=%d body=%q", regResp.Code, regResp.Body.String())
	}

	embedResp := request(t, handler, http.MethodGet, "/settings?tab=redaction&embed=1", nil, nil)
	if embedResp.Code != http.StatusOK || !strings.Contains(embedResp.Body.String(), "Legacy React") {
		t.Fatalf("GET /settings?tab=redaction&embed=1 must serve legacy React SPA, got status=%d body=%q", embedResp.Code, embedResp.Body.String())
	}
}
