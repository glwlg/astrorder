package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestWindowsDeltaPlanDownloadAndApplyOnlyChangedComponents(t *testing.T) {
	installDir := t.TempDir()
	serverDir := filepath.Join(installDir, "server")

	// Seed installed v0.1.14 files.
	desktopBytes := []byte("MZ-desktop-v1")
	appBytesV1 := []byte("MZ-app-v1")
	appBytesV2 := []byte("MZ-app-v2-updated")
	daemonBytes := []byte("MZ-sessiond-v1")
	ctlBytes := []byte("MZ-ctl-v1")

	writeFixture := func(rel string, data []byte) {
		full := filepath.Join(installDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture("Astrorder.exe", desktopBytes)
	writeFixture("server/bin/astrorder-app.exe", appBytesV1)
	writeFixture("server/bin/astrorder-sessiond.exe", daemonBytes)
	writeFixture("server/bin/astrorderctl.exe", ctlBytes)
	writeFixture("server/frontend/dist/index.html", []byte("<html>v1</html>"))
	writeFixture("server/plugins/official/demo/entry.js", []byte("export default 1"))

	pluginsHash := strings.Repeat("1", 64)
	if err := WriteComponentState(installDir, ComponentState{
		Version: "0.1.14",
		Components: map[string]string{
			"frontend":         strings.Repeat("a", 64),
			"plugins-official": pluginsHash,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Build v0.1.15 archives where ONLY frontend and app changed.
	frontendArchive, frontendArchiveSHA := buildTestTarGz(t, map[string][]byte{
		"index.html":        []byte("<html>v2-delta</html>"),
		"assets/bundle.js":  []byte("console.log('v2')"),
	})
	appArchive, appArchiveSHA := buildTestTarGz(t, map[string][]byte{
		"server/bin/astrorder-app.exe": appBytesV2,
	})
	unusedArchive, unusedArchiveSHA := buildTestTarGz(t, map[string][]byte{
		"placeholder": []byte("unused"),
	})

	downloadedPaths := map[string]int{}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.1.15",
				Tag:     "v0.1.15",
				Notes:   "Delta update test",
				Assets: map[string]ReleaseManifestItem{
					"windows-amd64": {
						Filename: "Astrorder-Setup-0.1.15.exe",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.15/Astrorder-Setup-0.1.15.exe",
						SHA256:   strings.Repeat("f", 64),
						Size:     40 * 1024 * 1024,
						Kind:     "nsis",
					},
				},
				Delta: map[string]DeltaPackage{
					"frontend": {
						Filename:      "astrorder-frontend.tar.gz",
						URL:           server.URL + "/glwlg/astrorder/releases/download/v0.1.15/astrorder-frontend.tar.gz",
						SHA256:        frontendArchiveSHA,
						Size:          int64(len(frontendArchive)),
						Kind:          "dir-tar-gz",
						Target:        "server/frontend/dist",
						ContentSHA256: strings.Repeat("b", 64),
					},
					"plugins-official": {
						Filename:      "astrorder-plugins-official.tar.gz",
						URL:           server.URL + "/glwlg/astrorder/releases/download/v0.1.15/astrorder-plugins-official.tar.gz",
						SHA256:        unusedArchiveSHA,
						Size:          int64(len(unusedArchive)),
						Kind:          "dir-tar-gz",
						Target:        "server/plugins/official",
						ContentSHA256: pluginsHash, // unchanged!
					},
					"windows-amd64-desktop": {
						Filename: "astrorder-delta-windows-amd64-desktop.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.15/astrorder-delta-windows-amd64-desktop.tar.gz",
						SHA256:   unusedArchiveSHA,
						Size:     int64(len(unusedArchive)),
						Kind:     "files-tar-gz",
						Files:    map[string]string{"Astrorder.exe": shaHex(desktopBytes)}, // unchanged!
					},
					"windows-amd64-app": {
						Filename: "astrorder-delta-windows-amd64-app.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.15/astrorder-delta-windows-amd64-app.tar.gz",
						SHA256:   appArchiveSHA,
						Size:     int64(len(appArchive)),
						Kind:     "files-tar-gz",
						Files:    map[string]string{"server/bin/astrorder-app.exe": shaHex(appBytesV2)}, // changed!
					},
					"windows-amd64-sessiond": {
						Filename: "astrorder-delta-windows-amd64-sessiond.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.15/astrorder-delta-windows-amd64-sessiond.tar.gz",
						SHA256:   unusedArchiveSHA,
						Size:     int64(len(unusedArchive)),
						Kind:     "files-tar-gz",
						Files:    map[string]string{"server/bin/astrorder-sessiond.exe": shaHex(daemonBytes)}, // unchanged!
					},
					"windows-amd64-tools": {
						Filename: "astrorder-delta-windows-amd64-tools.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.15/astrorder-delta-windows-amd64-tools.tar.gz",
						SHA256:   unusedArchiveSHA,
						Size:     int64(len(unusedArchive)),
						Kind:     "files-tar-gz",
						Files:    map[string]string{"server/bin/astrorderctl.exe": shaHex(ctlBytes)}, // unchanged!
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.15/astrorder-frontend.tar.gz":
			downloadedPaths["frontend"]++
			_, _ = w.Write(frontendArchive)
		case "/glwlg/astrorder/releases/download/v0.1.15/astrorder-delta-windows-amd64-app.tar.gz":
			downloadedPaths["app"]++
			_, _ = w.Write(appArchive)
		default:
			t.Errorf("unexpected download for unchanged component: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	stateDir := t.TempDir()
	svc := NewService(Options{
		StateDir:       stateDir,
		RootDir:        serverDir,
		Packaged:       true,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.14",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})

	ctx := context.Background()
	if _, err := svc.Check(ctx); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if _, err := svc.StartDownload(ctx); err != nil {
		t.Fatalf("StartDownload failed: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.Status(ctx)
		if cur.Download.State == "ready" {
			break
		}
		if cur.Download.State == "error" {
			t.Fatalf("delta download failed: %s", cur.Download.Error)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cur := svc.Status(ctx)
	if cur.Download.State != "ready" || !strings.HasSuffix(cur.Download.FilePath, "delta-plan.json") {
		t.Fatalf("expected staged delta-plan.json, got %+v", cur.Download)
	}
	if downloadedPaths["frontend"] != 1 || downloadedPaths["app"] != 1 {
		t.Fatalf("expected only frontend & app downloaded, got %+v", downloadedPaths)
	}

	rawPlan, err := os.ReadFile(cur.Download.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	var plan DeltaPlan
	if err := json.Unmarshal(rawPlan, &plan); err != nil {
		t.Fatal(err)
	}
	daemonStaged, err := applyDeltaStepsToInstallDir(installDir, plan)
	if err != nil {
		t.Fatalf("applyDeltaStepsToInstallDir failed: %v", err)
	}
	if daemonStaged {
		t.Fatal("unchanged sessiond should not have been staged")
	}

	gotHTML, err := os.ReadFile(filepath.Join(installDir, "server", "frontend", "dist", "index.html"))
	if err != nil || string(gotHTML) != "<html>v2-delta</html>" {
		t.Fatalf("updated frontend index mismatch: err=%v got=%q", err, string(gotHTML))
	}
	gotApp, err := os.ReadFile(filepath.Join(installDir, "server", "bin", "astrorder-app.exe"))
	if err != nil || string(gotApp) != string(appBytesV2) {
		t.Fatalf("updated app binary mismatch: err=%v got=%q", err, string(gotApp))
	}
	gotState := ReadComponentState(installDir)
	if gotState.Version != "0.1.15" || gotState.Components["frontend"] != strings.Repeat("b", 64) {
		t.Fatalf("unexpected updated component state: %+v", gotState)
	}
}

func TestWindowsDeltaInstallsOptionalWebSentinelExtWhenMissing(t *testing.T) {
	installDir := t.TempDir()
	writeFixture := func(rel string, data []byte) {
		full := filepath.Join(installDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	desktopBytes := []byte("MZ-desktop")
	appBytes := []byte("MZ-app")
	daemonBytes := []byte("MZ-sessiond")
	ctlBytes := []byte("MZ-ctl")
	writeFixture("Astrorder.exe", desktopBytes)
	writeFixture("server/bin/astrorder-app.exe", appBytes)
	writeFixture("server/bin/astrorder-sessiond.exe", daemonBytes)
	writeFixture("server/bin/astrorderctl.exe", ctlBytes)
	writeFixture("server/frontend/dist/index.html", []byte("<html>ok</html>"))
	writeFixture("server/plugins/official/demo/entry.js", []byte("export default 1"))

	frontHash := strings.Repeat("a", 64)
	plugHash := strings.Repeat("b", 64)
	extHash := strings.Repeat("c", 64)
	if err := WriteComponentState(installDir, ComponentState{
		Version: "0.1.28",
		Components: map[string]string{
			"frontend":         frontHash,
			"plugins-official": plugHash,
		},
	}); err != nil {
		t.Fatal(err)
	}

	extArchive, extArchiveSHA := buildTestTarGz(t, map[string][]byte{
		"manifest.json":                []byte(`{"manifest_version":3,"name":"Astrorder Web Sentinel"}`),
		"background/service-worker.js": []byte("console.log('sw')"),
	})
	unusedSHA := strings.Repeat("1", 64)

	rel := &ReleaseInfo{
		Version: "0.1.29",
		Asset:   &AssetInfo{Size: 40 * 1024 * 1024},
		Delta: map[string]DeltaPackage{
			"frontend": {
				Filename: "astrorder-frontend.tar.gz", URL: "https://example.invalid/fe.tar.gz",
				SHA256: unusedSHA, Size: 100, Kind: "dir-tar-gz", Target: "server/frontend/dist", ContentSHA256: frontHash,
			},
			"plugins-official": {
				Filename: "astrorder-plugins-official.tar.gz", URL: "https://example.invalid/pl.tar.gz",
				SHA256: unusedSHA, Size: 100, Kind: "dir-tar-gz", Target: "server/plugins/official", ContentSHA256: plugHash,
			},
			"web-sentinel-ext": {
				Filename: "astrorder-web-sentinel-ext.tar.gz", URL: "https://example.invalid/ext.tar.gz",
				SHA256: extArchiveSHA, Size: int64(len(extArchive)), Kind: "dir-tar-gz", Target: "server/extensions/web-sentinel/dist", ContentSHA256: extHash,
			},
			"windows-amd64-desktop": {
				Filename: "desktop.tar.gz", URL: "https://example.invalid/d.tar.gz",
				SHA256: unusedSHA, Size: 100, Kind: "files-tar-gz", Files: map[string]string{"Astrorder.exe": shaHex(desktopBytes)},
			},
			"windows-amd64-app": {
				Filename: "app.tar.gz", URL: "https://example.invalid/a.tar.gz",
				SHA256: unusedSHA, Size: 100, Kind: "files-tar-gz", Files: map[string]string{"server/bin/astrorder-app.exe": shaHex(appBytes)},
			},
			"windows-amd64-sessiond": {
				Filename: "sessiond.tar.gz", URL: "https://example.invalid/s.tar.gz",
				SHA256: unusedSHA, Size: 100, Kind: "files-tar-gz", Files: map[string]string{"server/bin/astrorder-sessiond.exe": shaHex(daemonBytes)},
			},
			"windows-amd64-tools": {
				Filename: "tools.tar.gz", URL: "https://example.invalid/t.tar.gz",
				SHA256: unusedSHA, Size: 100, Kind: "files-tar-gz", Files: map[string]string{"server/bin/astrorderctl.exe": shaHex(ctlBytes)},
			},
		},
	}

	sel := PlanWindowsDelta(installDir, rel)
	if sel == nil || len(sel.Packages) != 1 || sel.Packages[0].Key != "web-sentinel-ext" {
		t.Fatalf("expected only web-sentinel-ext selected when missing, got %+v", sel)
	}

	archivePath := filepath.Join(t.TempDir(), "astrorder-web-sentinel-ext.tar.gz")
	if err := os.WriteFile(archivePath, extArchive, 0o644); err != nil {
		t.Fatal(err)
	}
	plan := DeltaPlan{
		Version: "0.1.29",
		Steps: []DeltaPlanStep{{
			Key:           "web-sentinel-ext",
			Kind:          "dir-tar-gz",
			Target:        "server/extensions/web-sentinel/dist",
			ArchivePath:   archivePath,
			ArchiveSHA256: extArchiveSHA,
		}},
		NextComponentState: sel.NextComponentState,
	}
	if _, err := applyDeltaStepsToInstallDir(installDir, plan); err != nil {
		t.Fatalf("applyDeltaStepsToInstallDir failed: %v", err)
	}
	gotManifest, err := os.ReadFile(filepath.Join(installDir, "server", "extensions", "web-sentinel", "dist", "manifest.json"))
	if err != nil || !strings.Contains(string(gotManifest), "Astrorder Web Sentinel") {
		t.Fatalf("expected unpacked web-sentinel manifest.json installed, err=%v got=%q", err, string(gotManifest))
	}
	// Re-planning after install should now detect zero pending updates!
	if again := PlanWindowsDelta(installDir, rel); again != nil {
		t.Fatalf("expected nil delta selection after web-sentinel-ext synced, got %+v", again)
	}
}
