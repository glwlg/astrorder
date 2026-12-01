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
	"testing"
	"time"
)

func TestSemVerComparison(t *testing.T) {
	cases := []struct {
		candidate string
		current   string
		newer     bool
	}{
		{"v0.2.0", "0.1.0", true},
		{"0.1.1", "0.1.0", true},
		{"0.1.0", "0.1.0-dev", true},
		{"0.1.0", "0.1.0", false},
		{"0.1.0-beta.2", "0.1.0-beta.1", true},
		{"0.1.0-beta.1", "0.1.0", false},
		{"1.0.0", "0.99.99", true},
	}
	for _, tc := range cases {
		got, err := IsNewerVersion(tc.candidate, tc.current)
		if err != nil {
			t.Fatalf("IsNewerVersion(%q, %q) error: %v", tc.candidate, tc.current, err)
		}
		if got != tc.newer {
			t.Fatalf("IsNewerVersion(%q, %q) = %v, want %v", tc.candidate, tc.current, got, tc.newer)
		}
	}
}

func TestCheckDownloadVerifyAndApplyHandoff(t *testing.T) {
	payload := []byte("mock-macos-release-archive-bytes-for-sha256-verification")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/glwlg/astrorder/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v0.2.0",
				"name":         "Astrorder v0.2.0",
				"body":         "macOS adaptation & online updates",
				"html_url":     "https://github.com/glwlg/astrorder/releases/tag/v0.2.0",
				"published_at": "2026-12-01T08:00:00Z",
				"assets": []map[string]any{
					{
						"name":                 "Astrorder-0.2.0-darwin-arm64.zip",
						"size":                 len(payload),
						"browser_download_url": server.URL + "/download/Astrorder-0.2.0-darwin-arm64.zip",
					},
					{
						"name":                 "Astrorder-0.2.0-darwin-arm64.dmg",
						"size":                 len(payload),
						"browser_download_url": server.URL + "/download/Astrorder-0.2.0-darwin-arm64.dmg",
					},
					{
						"name":                 "SHA256SUMS",
						"size":                 128,
						"browser_download_url": server.URL + "/download/SHA256SUMS",
					},
				},
			})
		case "/download/SHA256SUMS":
			_, _ = w.Write([]byte(hexSum + "  Astrorder-0.2.0-darwin-arm64.zip\n"))
		case "/download/Astrorder-0.2.0-darwin-arm64.zip":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	stateDir := t.TempDir()
	rootDir := filepath.Join(t.TempDir(), "Astrorder.app", "Contents", "Resources", "server")
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var appliedOpts ApplyOptions
	svc := NewService(Options{
		StateDir:       stateDir,
		RootDir:        rootDir,
		Packaged:       true,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.0",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "darwin",
		TargetArch:     "arm64",
		LaunchApply: func(opts ApplyOptions) error {
			appliedOpts = opts
			return nil
		},
	})
	t.Setenv("ASTRORDER_UPDATE_API_BASE", server.URL)

	ctx := context.Background()
	snap, err := svc.Check(ctx)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !snap.UpdateAvailable || snap.Release == nil || snap.Release.Version != "0.2.0" {
		t.Fatalf("expected 0.2.0 update available, got %+v", snap)
	}
	if snap.Release.Asset == nil || snap.Release.Asset.SHA256 != hexSum || snap.Release.Asset.Kind != "macos-app-zip" {
		t.Fatalf("unexpected primary asset: %+v", snap.Release.Asset)
	}
	if snap.Release.ManualAsset == nil || snap.Release.ManualAsset.Kind != "macos-dmg" {
		t.Fatalf("expected manual DMG asset, got %+v", snap.Release.ManualAsset)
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
			t.Fatalf("download failed: %s", cur.Download.Error)
		}
		time.Sleep(25 * time.Millisecond)
	}
	cur := svc.Status(ctx)
	if cur.Download.State != "ready" || cur.Download.SHA256 != hexSum {
		t.Fatalf("expected ready verified download, got %+v", cur.Download)
	}

	if _, err := svc.Apply(ctx, 4242); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if appliedOpts.Version != "0.2.0" || appliedOpts.ExpectedSHA256 != hexSum || appliedOpts.DesktopPID != 4242 {
		t.Fatalf("unexpected ApplyOptions: %+v", appliedOpts)
	}
	if filepath.Base(appliedOpts.InstallDir) != "Astrorder.app" {
		t.Fatalf("expected InstallDir ending with Astrorder.app, got %q", appliedOpts.InstallDir)
	}
}

func TestDownloadRejectsSHA256Mismatch(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/glwlg/astrorder/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.3.0",
				"assets": []map[string]any{
					{
						"name":                 "Astrorder-Setup-0.3.0.exe",
						"size":                 12,
						"browser_download_url": server.URL + "/download/Astrorder-Setup-0.3.0.exe",
					},
					{
						"name":                 "SHA256SUMS",
						"browser_download_url": server.URL + "/download/SHA256SUMS",
					},
				},
			})
		case "/download/SHA256SUMS":
			_, _ = w.Write([]byte("0000000000000000000000000000000000000000000000000000000000000000  Astrorder-Setup-0.3.0.exe\n"))
		case "/download/Astrorder-Setup-0.3.0.exe":
			_, _ = w.Write([]byte("tampered-exe"))
		}
	}))
	defer server.Close()

	svc := NewService(Options{
		StateDir:       t.TempDir(),
		RootDir:        t.TempDir(),
		Packaged:       true,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.0",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})
	t.Setenv("ASTRORDER_UPDATE_API_BASE", server.URL)

	ctx := context.Background()
	if _, err := svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartDownload(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.Status(ctx)
		if cur.Download.State == "error" {
			return
		}
		if cur.Download.State == "ready" {
			t.Fatal("tampered binary passed SHA-256 verification")
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("download did not fail on SHA-256 mismatch: %+v", svc.Status(ctx).Download)
}
