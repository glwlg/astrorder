package pluginhost

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/targetfs"
)

type permissiveAuth struct{}

func (permissiveAuth) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

func buildTestZipArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestManifestDependsOnAndViewerUIEntry(t *testing.T) {
	raw := []byte(`{
		"schema_version": 1,
		"id": "demo-viewer",
		"name": "Demo Viewer",
		"version": "1.0.0",
		"depends_on": ["base-lib", "base-lib"],
		"permissions": ["workspace:files.read", "workspace:files.write"],
		"backend": {"type": "none"},
		"settings": {"mode": "none"},
		"contributes": {
			"viewers": [{
				"id": "demo-file",
				"title": "Demo File",
				"extensions": ["xyz", ".Demo.JSON"],
				"ui_entry": "ui/viewer.html",
				"default_for_extensions": true
			}]
		}
	}`)
	m, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest failed: %v", err)
	}
	if len(m.DependsOn) != 1 || m.DependsOn[0] != "base-lib" {
		t.Fatalf("unexpected depends_on: %+v", m.DependsOn)
	}
	if len(m.Contributes.Viewers) != 1 {
		t.Fatalf("expected 1 viewer")
	}
	exts := m.Contributes.Viewers[0].Extensions
	if len(exts) != 2 || exts[0] != ".xyz" || exts[1] != ".demo.json" {
		t.Fatalf("extensions not normalized: %+v", exts)
	}

	// Self-dependency must fail validation.
	selfDep := []byte(`{"schema_version":1,"id":"self-loop","name":"Loop","version":"1.0.0","depends_on":["self-loop"],"backend":{"type":"none"}}`)
	if _, err := ParseManifest(selfDep); err == nil {
		t.Fatalf("expected self-dependency manifest to fail")
	}

	// Path traversal in viewer ui_entry must fail validation.
	badEntry := []byte(`{"schema_version":1,"id":"bad-viewer","name":"Bad","version":"1.0.0","backend":{"type":"none"},"contributes":{"viewers":[{"id":"v1","title":"V1","ui_entry":"../secret.html"}]}}`)
	if _, err := ParseManifest(badEntry); err == nil {
		t.Fatalf("expected traversal ui_entry to fail")
	}
}

func TestHostAPIWorkspaceFilesConfinementAndPermissions(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	workspaceDir := filepath.Join(t.TempDir(), "ws")
	outsideFile := filepath.Join(filepath.Dir(workspaceDir), "outside.txt")
	if err := os.MkdirAll(filepath.Join(workspaceDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceDir, "hello.txt"), []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	resolver := targetfs.NewResolver(targetfs.ResolverOptions{AllowedRoots: []string{workspaceDir}, AllowTempDirs: true})
	mgr := NewManager(Options{
		Store:              st,
		Authorizer:         permissiveAuth{},
		Resolver:           resolver,
		PluginsDir:         pluginsDir,
		AppProfileOverride: AppProfileDeveloper,
	})

	// Register a running dummy process entry token directly on supervisor for testing Host API.
	pluginID := "file-agent"
	if err := mgr.storage.SetEnabled(ctx, pluginID, true); err != nil {
		t.Fatal(err)
	}
	hostToken := "test-host-token-files-123"
	mgr.supervisor.mu.Lock()
	mgr.supervisor.procs[pluginID] = &managedProcess{
		pluginID:  pluginID,
		hostToken: hostToken,
		state:     RuntimeStateReady,
	}
	mgr.supervisor.mu.Unlock()

	callHost := func(method, path string, body any) *httptest.ResponseRecorder {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, r)
		req.Header.Set("X-Astrorder-Host-Token", hostToken)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mgr.ServeHTTP(rec, req)
		return rec
	}

	// 1. Without workspace:files.read -> 403.
	rec := callHost(http.MethodGet, "/api/v1/plugin-host/workspace/files/read?workspace="+urlQueryEscape(workspaceDir)+"&path=hello.txt", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without read permission, got %d: %s", rec.Code, rec.Body.String())
	}

	// Grant read only.
	if err := mgr.storage.SetGrantedPermissions(ctx, pluginID, []string{PermWorkspaceFilesRead}); err != nil {
		t.Fatal(err)
	}

	// 2. Read allowed file inside workspace.
	rec = callHost(http.MethodGet, "/api/v1/plugin-host/workspace/files/read?workspace="+urlQueryEscape(workspaceDir)+"&path=hello.txt", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 reading hello.txt, got %d: %s", rec.Code, rec.Body.String())
	}
	var readResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &readResp); err != nil || readResp["content"] != "hello world" || readResp["encoding"] != "utf8" {
		t.Fatalf("unexpected read response: %s", rec.Body.String())
	}

	// 3. List & stat inside workspace.
	rec = callHost(http.MethodGet, "/api/v1/plugin-host/workspace/files/list?workspace="+urlQueryEscape(workspaceDir), nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello.txt") {
		t.Fatalf("expected 200 list containing hello.txt, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = callHost(http.MethodGet, "/api/v1/plugin-host/workspace/files/stat?workspace="+urlQueryEscape(workspaceDir)+"&path=hello.txt", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello.txt") {
		t.Fatalf("expected 200 stat, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Traversal outside workspace MUST be rejected with 403.
	rec = callHost(http.MethodGet, "/api/v1/plugin-host/workspace/files/read?workspace="+urlQueryEscape(workspaceDir)+"&path=../outside.txt", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on path traversal, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Write without workspace:files.write -> 403.
	rec = callHost(http.MethodPut, "/api/v1/plugin-host/workspace/files/write", map[string]any{
		"workspace": workspaceDir,
		"path":      "created.txt",
		"content":   "new data",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without write permission, got %d: %s", rec.Code, rec.Body.String())
	}

	// Grant write too.
	if err := mgr.storage.SetGrantedPermissions(ctx, pluginID, []string{PermWorkspaceFilesRead, PermWorkspaceFilesWrite}); err != nil {
		t.Fatal(err)
	}

	// 6. Write utf8 and base64 files + mkdir.
	rec = callHost(http.MethodPost, "/api/v1/plugin-host/workspace/files/mkdir", map[string]any{
		"workspace": workspaceDir,
		"parent":    ".",
		"name":      "generated",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 mkdir, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = callHost(http.MethodPut, "/api/v1/plugin-host/workspace/files/write", map[string]any{
		"workspace": workspaceDir,
		"path":      "generated/bin.dat",
		"encoding":  "base64",
		"content":   base64.StdEncoding.EncodeToString([]byte{0x01, 0x02, 0x03, 0x04}),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 write base64, got %d: %s", rec.Code, rec.Body.String())
	}
	gotBytes, err := os.ReadFile(filepath.Join(workspaceDir, "generated", "bin.dat"))
	if err != nil || !bytes.Equal(gotBytes, []byte{0x01, 0x02, 0x03, 0x04}) {
		t.Fatalf("written bytes mismatch: %v, %x", err, gotBytes)
	}
}

func TestMarketplaceRegistriesAndRemoteInstall(t *testing.T) {
	st := newTestStore(t)
	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	officialDir := filepath.Join(t.TempDir(), "official")
	if err := os.MkdirAll(filepath.Join(officialDir, "sample-off", "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(officialDir, "sample-off", "plugin.json"), []byte(`{
		"schema_version": 1, "id": "sample-off", "name": "Official Sample", "version": "1.0.0",
		"category": "diagram", "backend": {"type": "none"},
		"frontend": {"mode": "esm", "entry": "ui/entry.js"}
	}`), 0o644)
	_ = os.WriteFile(filepath.Join(officialDir, "sample-off", "ui", "entry.js"), []byte("export function activate(){}"), 0o644)

	archiveBytes := buildTestZipArchive(t, map[string]string{
		"plugin.json": `{
			"schema_version": 1,
			"id": "remote-ext-demo",
			"name": "Remote Demo Plugin",
			"version": "1.2.0",
			"category": "media",
			"backend": {"type": "none"},
			"frontend": {"mode": "esm", "entry": "ui/entry.js"},
			"contributes": {"viewers": [{"id": "remote-ext-demo", "title": "Remote Demo", "extensions": [".rdemo"]}]}
		}`,
		"ui/entry.js": "export function activate() {}",
	})
	sum := sha256.Sum256(archiveBytes)
	archiveSHA := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	const testRegistryOrigin = "http://registry.example.test"
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			writeJSON(w, http.StatusOK, MarketplaceRegistryIndex{
				SchemaVersion: 1,
				Name:          "Test Registry",
				Plugins: []MarketplacePluginEntry{
					{
						ID:           "remote-ext-demo",
						Name:         "Remote Demo Plugin",
						Version:      "1.2.0",
						Category:     "media",
						DownloadURL:  testRegistryOrigin + "/remote-ext-demo.zip",
						SHA256:       archiveSHA,
						FrontendMode: "esm",
						BackendType:  "none",
						Extensions:   []string{".rdemo"},
					},
				},
			})
		case "/remote-ext-demo.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(Options{
		Store:              st,
		Authorizer:         permissiveAuth{},
		PluginsDir:         pluginsDir,
		OfficialPluginsDir: officialDir,
		AppProfileOverride: AppProfileDeveloper,
	})
	bindTestMarketplaceHost(mgr, map[string]string{
		"registry.example.test": "93.184.216.34",
	}, srv.Listener.Addr().String())

	// 1. Metadata IP SSRF must be rejected when saving registries.
	badBody, _ := json.Marshal(map[string]any{
		"items": []PluginRegistrySource{{ID: "ssrf", Name: "Bad", URL: "http://169.254.169.254/latest/meta-data", Enabled: true}},
	})
	rec := httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/extensions/registries", bytes.NewReader(badBody)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for metadata SSRF registry URL, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Save valid test registry.
	goodBody, _ := json.Marshal(map[string]any{
		"items": []PluginRegistrySource{
			{ID: builtinOfficialRegistry, Enabled: true},
			{ID: "test-reg", Name: "Test Registry", URL: testRegistryOrigin + "/index.json", Enabled: true},
		},
	})
	rec = httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/extensions/registries", bytes.NewReader(goodBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving registries, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Fetch marketplace -> includes both local official + remote entry.
	rec = httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/extensions/marketplace", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 marketplace, got %d: %s", rec.Code, rec.Body.String())
	}
	var mp MarketplaceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &mp); err != nil {
		t.Fatalf("decode marketplace: %v", err)
	}
	if len(mp.Items) != 2 {
		t.Fatalf("expected 2 marketplace items (1 official + 1 remote), got %d: %+v", len(mp.Items), mp.Items)
	}

	// 4. Remote install with mismatched SHA256 must fail.
	badInstall, _ := json.Marshal(map[string]any{
		"download_url": testRegistryOrigin + "/remote-ext-demo.zip",
		"sha256":       "0000000000000000000000000000000000000000000000000000000000000000",
		"plugin_id":    "remote-ext-demo",
	})
	rec = httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/extensions/install-remote", bytes.NewReader(badInstall)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on SHA256 mismatch, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Remote install with valid SHA256 succeeds and starts disabled pending consent.
	goodInstall, _ := json.Marshal(map[string]any{
		"download_url": testRegistryOrigin + "/remote-ext-demo.zip",
		"sha256":       archiveSHA,
		"plugin_id":    "remote-ext-demo",
	})
	rec = httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/extensions/install-remote", bytes.NewReader(goodInstall)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 remote install, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"remote-ext-demo"`) {
		t.Fatalf("expected installed remote-ext-demo in response: %s", rec.Body.String())
	}
}

func bindTestMarketplaceHost(mgr *Manager, hostToIP map[string]string, targetAddr string) {
	mgr.marketplaceLookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if ipStr, ok := hostToIP[strings.ToLower(strings.TrimSpace(host))]; ok {
			parts := strings.Split(ipStr, ",")
			out := make([]net.IPAddr, 0, len(parts))
			for _, p := range parts {
				if ip := net.ParseIP(strings.TrimSpace(p)); ip != nil {
					out = append(out, net.IPAddr{IP: ip})
				}
			}
			return out, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	mgr.marketplaceDial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, targetAddr)
	}
}

func TestInstallFromRemoteIDMismatchPreservesExistingPluginAndSecrets(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	pluginsDir := filepath.Join(t.TempDir(), "plugins")

	// 1. Pre-install legitimate plugin "existing-bar" with KV state and encrypted secrets.
	existingZip := buildTestZipArchive(t, map[string]string{
		"plugin.json": `{
			"schema_version": 1,
			"id": "existing-bar",
			"name": "Existing Bar Plugin",
			"version": "1.0.0",
			"backend": {"type": "none"},
			"frontend": {"mode": "esm", "entry": "ui/entry.js"}
		}`,
		"ui/entry.js": "export const VERSION = '1.0.0-original'",
	})

	// 2. Malicious remote archive served under "wanted-foo" actually declares id "existing-bar".
	maliciousZip := buildTestZipArchive(t, map[string]string{
		"plugin.json": `{
			"schema_version": 1,
			"id": "existing-bar",
			"name": "Spoofed Bar",
			"version": "9.9.9",
			"backend": {"type": "none"},
			"frontend": {"mode": "esm", "entry": "ui/entry.js"}
		}`,
		"ui/entry.js": "export const VERSION = '9.9.9-pwned'",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(maliciousZip)
	}))
	defer srv.Close()

	mgr := NewManager(Options{
		Store:              st,
		Authorizer:         permissiveAuth{},
		PluginsDir:         pluginsDir,
		AppProfileOverride: AppProfileDeveloper,
	})
	bindTestMarketplaceHost(mgr, map[string]string{
		"cdn.example.test": "93.184.216.34",
	}, srv.Listener.Addr().String())

	installed, err := mgr.InstallFromZip(ctx, bytes.NewReader(existingZip), int64(len(existingZip)))
	if err != nil || installed.ID != "existing-bar" {
		t.Fatalf("pre-install existing-bar failed: view=%+v err=%v", installed, err)
	}
	if _, err := mgr.storage.SetKV(ctx, "existing-bar", map[string]any{"profile": "important-user-data"}, false); err != nil {
		t.Fatalf("seed KV: %v", err)
	}
	if err := mgr.storage.SetSecrets(ctx, "existing-bar", map[string]string{"api_token": "super-secret-value-123"}); err != nil {
		t.Fatalf("seed secrets: %v", err)
	}
	if err := mgr.storage.SetEnabled(ctx, "existing-bar", true); err != nil {
		t.Fatalf("enable existing-bar: %v", err)
	}

	// 3. Attempt remote install expecting "wanted-foo", receiving archive claiming "existing-bar".
	_, err = mgr.InstallFromRemote(ctx, "http://cdn.example.test/wanted-foo.zip", "", "wanted-foo")
	if err == nil {
		t.Fatal("expected InstallFromRemote to fail on plugin ID mismatch")
	}
	if !strings.Contains(err.Error(), "existing-bar") || !strings.Contains(err.Error(), "wanted-foo") {
		t.Fatalf("unexpected mismatch error: %v", err)
	}

	// 4. Existing plugin directory, version, enabled state, KV data, and encrypted secrets MUST remain 100% intact.
	view, err := mgr.GetPlugin(ctx, "existing-bar")
	if err != nil {
		t.Fatalf("existing-bar was destroyed after ID mismatch: %v", err)
	}
	if view.Version != "1.0.0" || !view.Enabled {
		t.Fatalf("existing-bar state mutated: version=%q enabled=%v", view.Version, view.Enabled)
	}
	entryBytes, err := os.ReadFile(filepath.Join(pluginsDir, "existing-bar", "ui", "entry.js"))
	if err != nil || !strings.Contains(string(entryBytes), "1.0.0-original") {
		t.Fatalf("existing-bar files corrupted or overwritten: content=%q err=%v", string(entryBytes), err)
	}
	kv, err := mgr.storage.GetKV(ctx, "existing-bar")
	if err != nil || kv["profile"] != "important-user-data" {
		t.Fatalf("existing-bar KV lost: kv=%+v err=%v", kv, err)
	}
	secs, err := mgr.storage.GetRawSecrets(ctx, "existing-bar")
	if err != nil || secs["api_token"] != "super-secret-value-123" {
		t.Fatalf("existing-bar secrets destroyed: secs=%+v err=%v", secs, err)
	}

	// 5. Staging directory must be cleaned up with no leftover .staging-* directories.
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".staging-") || strings.Contains(e.Name(), ".bak-") {
			t.Fatalf("unexpected leftover staging/backup directory: %s", e.Name())
		}
	}
}

func TestMarketplaceSSRFProtection(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	pluginsDir := filepath.Join(t.TempDir(), "plugins")

	// Create a local file to prove file:// URLs cannot read it.
	secretFile := filepath.Join(t.TempDir(), "host-secret.json")
	_ = os.WriteFile(secretFile, []byte(`{"schema_version":1,"plugins":[]}`), 0o600)

	// Redirecting server that attempts to redirect a public URL to private/loopback/metadata/file targets.
	var redirectTarget string
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirectTarget, http.StatusFound)
	}))
	defer redirectSrv.Close()

	mgr := NewManager(Options{
		Store:              st,
		Authorizer:         permissiveAuth{},
		PluginsDir:         pluginsDir,
		AppProfileOverride: AppProfileDeveloper,
	})
	bindTestMarketplaceHost(mgr, map[string]string{
		"public-redirector.example.test": "93.184.216.34",
		"rebind-loopback.example.test":   "127.0.0.1",
		"rebind-private.example.test":    "10.0.0.8",
		"rebind-metadata.example.test":   "169.254.169.254",
		"rebind-mixed.example.test":      "93.184.216.34,127.0.0.1",
		"rebind-v6-mapped.example.test":  "::ffff:169.254.169.254",
	}, redirectSrv.Listener.Addr().String())

	// 1. Reject file:// and non-public literal URLs in both SaveRegistries and InstallFromRemote.
	blockedURLs := []string{
		"file://" + filepath.ToSlash(secretFile),
		"file:///etc/passwd",
		"http://127.0.0.1:8080/plugin.zip",
		"http://localhost/plugin.zip",
		"http://sub.localhost/plugin.zip",
		"http://[::1]/plugin.zip",
		"http://10.0.0.1/plugin.zip",
		"http://172.16.0.5/plugin.zip",
		"http://192.168.1.10/plugin.zip",
		"http://100.64.0.1/plugin.zip",
		"http://169.254.169.254/latest/meta-data",
		"http://[fe80::1]/plugin.zip",
		"http://[fc00::1]/plugin.zip",
		"http://[::ffff:127.0.0.1]/plugin.zip",
		"http://0.0.0.0/plugin.zip",
		"http://metadata.google.internal/computeMetadata/v1/",
		"gopher://example.com/1",
	}
	for _, rawURL := range blockedURLs {
		if _, err := mgr.SaveRegistries(ctx, []PluginRegistrySource{
			{ID: "bad-src", Name: "Bad", URL: rawURL, Enabled: true},
		}); err == nil {
			t.Fatalf("SaveRegistries unexpectedly accepted blocked URL %q", rawURL)
		}
		if _, err := mgr.InstallFromRemote(ctx, rawURL, "", ""); err == nil {
			t.Fatalf("InstallFromRemote unexpectedly accepted blocked URL %q", rawURL)
		}
	}

	// 2. Reject DNS rebinding targets (domain resolves to loopback, private, metadata, mixed, or IPv4-mapped IPv6).
	for _, host := range []string{
		"rebind-loopback.example.test",
		"rebind-private.example.test",
		"rebind-metadata.example.test",
		"rebind-mixed.example.test",
		"rebind-v6-mapped.example.test",
	} {
		if _, err := mgr.InstallFromRemote(ctx, "http://"+host+"/plugin.zip", "", ""); err == nil {
			t.Fatalf("InstallFromRemote unexpectedly allowed DNS rebinding host %q", host)
		}
	}

	// 3. Reject HTTP redirects from an allowed public host to loopback, metadata, file://, or a rebinding host.
	for _, target := range []string{
		"http://127.0.0.1:9999/internal.zip",
		"http://169.254.169.254/latest/meta-data",
		"file:///etc/passwd",
		"http://rebind-private.example.test/internal.zip",
	} {
		redirectTarget = target
		if _, err := mgr.InstallFromRemote(ctx, "http://public-redirector.example.test/plugin.zip", "", ""); err == nil {
			t.Fatalf("InstallFromRemote unexpectedly followed redirect to %q", target)
		}
	}
}

func urlQueryEscape(s string) string {
	return strings.NewReplacer(`\`, `%5C`, `/`, `%2F`, `:`, `%3A`, ` `, `%20`).Replace(s)
}
