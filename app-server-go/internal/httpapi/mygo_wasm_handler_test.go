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
	htmlBody = []byte(`<!doctype html><html><body><script src="./wasm_exec.js"></script><script>fetch("./astrorder.wasm")</script></body></html>`)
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

func TestMyGoWasmRedirectAndAssetServing(t *testing.T) {
	wasmDir := t.TempDir()
	htmlBody, wasmBody, jsBody := createTestMyGoWasmBundle(t, wasmDir)

	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<main>React SPA</main>"), 0o600); err != nil {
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

	// 1. GET /mygo redirects 308 -> /mygo/ preserving query string.
	redir := request(t, handler, http.MethodGet, "/mygo", nil, nil)
	if redir.Code != http.StatusPermanentRedirect || redir.Header().Get("Location") != "/mygo/" {
		t.Fatalf("GET /mygo = %d Location=%q, want 308 /mygo/", redir.Code, redir.Header().Get("Location"))
	}
	redirQuery := request(t, handler, http.MethodGet, "/mygo?token=abc&perf=1", nil, nil)
	if redirQuery.Code != http.StatusPermanentRedirect || redirQuery.Header().Get("Location") != "/mygo/?token=abc&perf=1" {
		t.Fatalf("GET /mygo?query = %d Location=%q", redirQuery.Code, redirQuery.Header().Get("Location"))
	}
	redirHead := request(t, handler, http.MethodHead, "/mygo?x=1", nil, nil)
	if redirHead.Code != http.StatusPermanentRedirect || redirHead.Header().Get("Location") != "/mygo/?x=1" {
		t.Fatalf("HEAD /mygo?x=1 = %d Location=%q", redirHead.Code, redirHead.Header().Get("Location"))
	}
	postResp := request(t, handler, http.MethodPost, "/mygo/", nil, nil)
	if postResp.Code != http.StatusMethodNotAllowed || postResp.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST /mygo/ = %d Allow=%q, want 405", postResp.Code, postResp.Header().Get("Allow"))
	}

	// 2. GET /mygo/ serves index.html with text/html, no-store, COOP + COEP.
	indexResp := request(t, handler, http.MethodGet, "/mygo/", nil, nil)
	if indexResp.Code != http.StatusOK {
		t.Fatalf("GET /mygo/ status = %d, want 200", indexResp.Code)
	}
	if got := indexResp.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("GET /mygo/ Content-Type = %q, want text/html; charset=utf-8", got)
	}
	if got := indexResp.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET /mygo/ Cache-Control = %q, want no-store", got)
	}
	if got := indexResp.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Errorf("GET /mygo/ COOP = %q, want same-origin", got)
	}
	if got := indexResp.Header().Get("Cross-Origin-Embedder-Policy"); got != "credentialless" {
		t.Errorf("GET /mygo/ COEP = %q, want credentialless", got)
	}
	if !bytes.Equal(indexResp.Body.Bytes(), htmlBody) {
		t.Errorf("GET /mygo/ body mismatch")
	}

	// 3. GET /mygo/astrorder.wasm serves application/wasm, no-store, COOP+COEP, uncompressed.
	wasmResp := request(t, handler, http.MethodGet, "/mygo/astrorder.wasm", nil, map[string]string{
		"Accept-Encoding": "gzip",
	})
	if wasmResp.Code != http.StatusOK {
		t.Fatalf("GET /mygo/astrorder.wasm status = %d, want 200", wasmResp.Code)
	}
	if got := wasmResp.Header().Get("Content-Type"); got != "application/wasm" {
		t.Errorf("GET /mygo/astrorder.wasm Content-Type = %q, want application/wasm", got)
	}
	if got := wasmResp.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET /mygo/astrorder.wasm Cache-Control = %q, want no-store", got)
	}
	if got := wasmResp.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Errorf("GET /mygo/astrorder.wasm COOP = %q, want same-origin", got)
	}
	if got := wasmResp.Header().Get("Cross-Origin-Embedder-Policy"); got != "credentialless" {
		t.Errorf("GET /mygo/astrorder.wasm COEP = %q, want credentialless", got)
	}
	if got := wasmResp.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("GET /mygo/astrorder.wasm Content-Encoding = %q, want empty (uncompressed)", got)
	}
	if !bytes.Equal(wasmResp.Body.Bytes(), wasmBody) {
		t.Errorf("GET /mygo/astrorder.wasm body mismatch (got %d bytes, want %d)", wasmResp.Body.Len(), len(wasmBody))
	}

	// 4. GET /mygo/wasm_exec.js serves application/javascript + COOP/COEP.
	jsResp := request(t, handler, http.MethodGet, "/mygo/wasm_exec.js", nil, nil)
	if jsResp.Code != http.StatusOK {
		t.Fatalf("GET /mygo/wasm_exec.js status = %d, want 200", jsResp.Code)
	}
	jsMedia, _, err := mime.ParseMediaType(jsResp.Header().Get("Content-Type"))
	if err != nil || jsMedia != "application/javascript" {
		t.Errorf("GET /mygo/wasm_exec.js Content-Type = %q, want application/javascript", jsResp.Header().Get("Content-Type"))
	}
	if got := jsResp.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Errorf("GET /mygo/wasm_exec.js COOP = %q, want same-origin", got)
	}
	if got := jsResp.Header().Get("Cross-Origin-Embedder-Policy"); got != "credentialless" {
		t.Errorf("GET /mygo/wasm_exec.js COEP = %q, want credentialless", got)
	}
	if !bytes.Equal(jsResp.Body.Bytes(), jsBody) {
		t.Errorf("GET /mygo/wasm_exec.js body mismatch")
	}

	// 5. Existing React SPA root & /health & /api/* are completely unaffected.
	rootResp := request(t, handler, http.MethodGet, "/", nil, nil)
	if rootResp.Code != http.StatusOK || !strings.Contains(rootResp.Body.String(), "React SPA") {
		t.Fatalf("GET / = %d %q, want React SPA", rootResp.Code, rootResp.Body.String())
	}
	if rootResp.Header().Get("Cross-Origin-Embedder-Policy") != "" {
		t.Errorf("GET / unexpectedly received COEP header %q", rootResp.Header().Get("Cross-Origin-Embedder-Policy"))
	}
	healthResp := request(t, handler, http.MethodGet, "/health", nil, nil)
	if healthResp.Code != http.StatusOK {
		t.Fatalf("GET /health = %d, want 200", healthResp.Code)
	}
	apiMissing := request(t, handler, http.MethodGet, "/api/v1/does-not-exist", nil, nil)
	if apiMissing.Code != http.StatusNotFound || apiMissing.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("GET /api/v1/does-not-exist = %d %q", apiMissing.Code, apiMissing.Header().Get("Content-Type"))
	}
}

func TestMyGoWasmMissingAssetsAndSPAFallback(t *testing.T) {
	wasmDir := t.TempDir()
	htmlBody, _, _ := createTestMyGoWasmBundle(t, wasmDir)

	handler := NewHandler(Options{
		Config:      testConfig(),
		MyGoWasmDir: wasmDir,
	})

	// Missing static assets with extensions must return 404 (never index.html).
	missingAssets := []string{
		"/mygo/missing.wasm",
		"/mygo/missing.js",
		"/mygo/styles.css",
		"/mygo/logo.png",
		"/mygo/icon.svg",
		"/mygo/favicon.ico",
		"/mygo/app.js.map",
		"/mygo/nested/chunk.mjs",
	}
	for _, target := range missingAssets {
		resp := request(t, handler, http.MethodGet, target, nil, nil)
		if resp.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, resp.Code)
		}
		if bytes.Contains(resp.Body.Bytes(), htmlBody) {
			t.Errorf("GET %s unexpectedly returned index.html body", target)
		}
	}

	// Unknown extensionless SPA paths under /mygo/ fall back to index.html.
	for _, spaRoute := range []string{"/mygo/chat", "/mygo/sessions/s-42", "/mygo/noosphere/pulse"} {
		resp := request(t, handler, http.MethodGet, spaRoute, nil, nil)
		if resp.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", spaRoute, resp.Code)
			continue
		}
		if !bytes.Equal(resp.Body.Bytes(), htmlBody) {
			t.Errorf("GET %s body mismatch (expected index.html fallback)", spaRoute)
		}
		if got := resp.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", spaRoute, got)
		}
		if got := resp.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
			t.Errorf("GET %s COOP = %q, want same-origin", spaRoute, got)
		}
		if got := resp.Header().Get("Cross-Origin-Embedder-Policy"); got != "credentialless" {
			t.Errorf("GET %s COEP = %q, want credentialless", spaRoute, got)
		}
	}
}

func TestMyGoWasmPathTraversalRejected(t *testing.T) {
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
		"/mygo/../secret.txt",
		"/mygo/sub/../../secret.txt",
		"/mygo/%2e%2e/secret.txt",
		"/mygo/..%5csecret.txt",
		"/mygo/sub%5c..%5c..%5csecret.txt",
	}
	for _, target := range traversalPaths {
		req := httptest.NewRequest(http.MethodGet, "http://testserver"+target, nil)
		// Preserve raw path components so net/http test helpers do not pre-clean traversal segments.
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
		symlinkResp := request(t, handler, http.MethodGet, "/mygo/escape.txt", nil, nil)
		if symlinkResp.Code != http.StatusForbidden {
			t.Errorf("symlink escape status = %d, want 403", symlinkResp.Code)
		}
		if strings.Contains(symlinkResp.Body.String(), "TOP_SECRET_DATA") {
			t.Fatal("symlink escape leaked outside file content")
		}
	}
}

func TestMyGoWasmAbsentDirGraceful404(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<main>React SPA</main>"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig()
	cfg.StaticDir = staticDir
	// Must NOT fail server startup even when WASM bundle dir does not exist on disk.
	handler, err := NewHandlerChecked(Options{
		Config:      cfg,
		MyGoWasmDir: missingDir,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked unexpectedly failed with missing MyGoWasmDir: %v", err)
	}

	resp := request(t, handler, http.MethodGet, "/mygo/", nil, nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("GET /mygo/ with missing dir status = %d, want 404", resp.Code)
	}
	if !strings.Contains(resp.Body.String(), "run node scripts/desktop-mygo.mjs build-wasm") {
		t.Errorf("GET /mygo/ missing-dir body = %q, want build-wasm hint", resp.Body.String())
	}
	if strings.Contains(resp.Body.String(), "React SPA") {
		t.Errorf("GET /mygo/ fell through to React SPA when WASM dir is absent")
	}

	// Empty directory without index.html also returns graceful 404 with hint.
	emptyDir := t.TempDir()
	emptyHandler, err := NewHandlerChecked(Options{
		Config:      cfg,
		MyGoWasmDir: emptyDir,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked with empty MyGoWasmDir: %v", err)
	}
	emptyResp := request(t, emptyHandler, http.MethodGet, "/mygo/", nil, nil)
	if emptyResp.Code != http.StatusNotFound || !strings.Contains(emptyResp.Body.String(), "run node scripts/desktop-mygo.mjs build-wasm") {
		t.Errorf("GET /mygo/ with empty dir = %d %q", emptyResp.Code, emptyResp.Body.String())
	}

	// Isolated handler with no explicit/env/static/workspace candidates returns graceful 404.
	isolated := t.TempDir()
	h := newMyGoWasmHandlerWithContext("", "", "", isolated, isolated)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mygo/", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "run node scripts/desktop-mygo.mjs build-wasm") {
		t.Errorf("isolated missing bundle = %d %q", rec.Code, rec.Body.String())
	}
}

func TestMyGoWasmResolutionOrder(t *testing.T) {
	base := t.TempDir()

	explicitDir := filepath.Join(base, "explicit")
	envDir := filepath.Join(base, "env")
	staticParent := filepath.Join(base, "install", "server", "frontend")
	staticRoot := filepath.Join(staticParent, "dist")
	siblingMyGoWeb := filepath.Join(staticParent, "mygo-web")
	nestedMyGo := filepath.Join(staticRoot, "mygo")
	repoRoot := filepath.Join(base, "repo")
	workspaceWeb := filepath.Join(repoRoot, "astrorder-mygo", "dist", "web")
	appServerDir := filepath.Join(repoRoot, "app-server-go")

	for _, dir := range []string{explicitDir, envDir, staticRoot, siblingMyGoWeb, nestedMyGo, workspaceWeb, appServerDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	eval := func(p string) string {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 1a. Options.MyGoWasmDir takes highest precedence.
	h := newMyGoWasmHandlerWithContext(explicitDir, envDir, staticRoot, appServerDir, "")
	if got := h.resolveRoot(); got != eval(explicitDir) {
		t.Fatalf("priority 1a got %q, want %q", got, eval(explicitDir))
	}

	// 1a missing explicit dir must NOT silently leak lower-priority directories.
	hMissingExplicit := newMyGoWasmHandlerWithContext(filepath.Join(base, "nope"), envDir, staticRoot, appServerDir, "")
	if got := hMissingExplicit.resolveRoot(); got != "" {
		t.Fatalf("missing explicit dir unexpectedly fell back to %q", got)
	}

	// 1b. ASTRORDER_MYGO_WASM_DIR wins when Options.MyGoWasmDir is empty.
	h = newMyGoWasmHandlerWithContext("", envDir, staticRoot, appServerDir, "")
	if got := h.resolveRoot(); got != eval(envDir) {
		t.Fatalf("priority 1b got %q, want %q", got, eval(envDir))
	}

	// 2a. <staticRoot>/../mygo-web wins over <staticRoot>/mygo and workspace fallback.
	h = newMyGoWasmHandlerWithContext("", "", staticRoot, appServerDir, "")
	if got := h.resolveRoot(); got != eval(siblingMyGoWeb) {
		t.Fatalf("priority 2a got %q, want %q", got, eval(siblingMyGoWeb))
	}

	// 2b. <staticRoot>/mygo wins when <staticRoot>/../mygo-web does not exist.
	if err := os.RemoveAll(siblingMyGoWeb); err != nil {
		t.Fatal(err)
	}
	if got := h.resolveRoot(); got != eval(nestedMyGo) {
		t.Fatalf("priority 2b got %q, want %q", got, eval(nestedMyGo))
	}

	// 3. Sibling workspace fallback astrorder-mygo/dist/web wins when installed dirs are absent.
	if err := os.RemoveAll(nestedMyGo); err != nil {
		t.Fatal(err)
	}
	if got := h.resolveRoot(); got != eval(workspaceWeb) {
		t.Fatalf("priority 3 got %q, want %q", got, eval(workspaceWeb))
	}

	// End-to-end env var test via NewHandlerChecked.
	t.Setenv(mygoWasmEnvVar, envDir)
	createTestMyGoWasmBundle(t, envDir)
	envHandler, err := NewHandlerChecked(Options{Config: testConfig()})
	if err != nil {
		t.Fatalf("NewHandlerChecked with env: %v", err)
	}
	envResp := request(t, envHandler, http.MethodGet, "/mygo/astrorder.wasm", nil, nil)
	if envResp.Code != http.StatusOK || envResp.Header().Get("Content-Type") != "application/wasm" {
		t.Fatalf("env handler GET /mygo/astrorder.wasm = %d ct=%q", envResp.Code, envResp.Header().Get("Content-Type"))
	}
}

func TestMyGoWasmEndToEndRelativeResolutionAndSymlinkRoot(t *testing.T) {
	realBundle := t.TempDir()
	_, wasmBody, jsBody := createTestMyGoWasmBundle(t, realBundle)

	bundleRoot := realBundle
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "mygo-web-link")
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

	// Follow GET /mygo?perf=1 -> 308 -> /mygo/?perf=1 and verify relative asset URLs resolve cleanly.
	resp, err := http.Get(srv.URL + "/mygo?perf=1")
	if err != nil {
		t.Fatalf("GET /mygo?perf=1: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("final status = %d, want 200", resp.StatusCode)
	}
	if resp.Request.URL.Path != "/mygo/" || resp.Request.URL.RawQuery != "perf=1" {
		t.Fatalf("final URL = %s, want /mygo/?perf=1", resp.Request.URL.String())
	}

	// Relative bundle assets resolve under /mygo/, while root-relative API paths resolve at origin /.
	baseURL := resp.Request.URL
	wasmRef, err := baseURL.Parse("./astrorder.wasm")
	if err != nil || wasmRef.Path != "/mygo/astrorder.wasm" {
		t.Fatalf("relative wasm URL = %v (err=%v)", wasmRef, err)
	}
	jsRef, err := baseURL.Parse("./wasm_exec.js")
	if err != nil || jsRef.Path != "/mygo/wasm_exec.js" {
		t.Fatalf("relative js URL = %v (err=%v)", jsRef, err)
	}
	apiRef, err := baseURL.Parse("/api/v1/bootstrap")
	if err != nil || apiRef.Path != "/api/v1/bootstrap" {
		t.Fatalf("root-relative api URL = %v (err=%v)", apiRef, err)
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

	// HEAD /mygo/astrorder.wasm returns 200 with headers and empty body.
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
