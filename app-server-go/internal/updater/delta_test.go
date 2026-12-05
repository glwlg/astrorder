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
