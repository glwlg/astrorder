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
	"strconv"
	"strings"
	"sync/atomic"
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

func TestCheckLatestPrefersQuotaFreeManifestOverRateLimitedAPI(t *testing.T) {
	resetGitHubAPICache()
	const validSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var apiHits atomic.Int32
	var manifestHits atomic.Int32

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version:     "0.2.0",
				Tag:         "v0.2.0",
				PublishedAt: "2026-12-04T10:00:00Z",
				Notes:       "## 更新内容\n- 免 API 配额静态清单通道",
				Assets: map[string]ReleaseManifestItem{
					"windows-amd64": {
						Filename: "Astrorder-Setup-0.2.0.exe",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.0/Astrorder-Setup-0.2.0.exe",
						SHA256:   validSHA,
						Size:     128000000,
						Kind:     "nsis",
					},
				},
			})
		default:
			apiHits.Add(1)
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	info, err := CheckLatest(context.Background(), server.Client(), Config{
		Repo:    "glwlg/astrorder",
		APIBase: server.URL,
	}, "0.1.12", "windows", "amd64")
	if err != nil {
		t.Fatalf("expected manifest check to succeed despite rate-limited API, got error: %v", err)
	}
	if manifestHits.Load() != 1 {
		t.Fatalf("expected 1 manifest hit, got %d", manifestHits.Load())
	}
	if apiHits.Load() != 0 {
		t.Fatalf("expected 0 GitHub API hits when manifest includes notes, got %d", apiHits.Load())
	}
	if info.Version != "0.2.0" || info.Tag != "v0.2.0" || !strings.Contains(info.Notes, "静态清单通道") {
		t.Fatalf("unexpected release info: %+v", info)
	}
	if info.Asset == nil || info.Asset.SHA256 != validSHA || info.Asset.Filename != "Astrorder-Setup-0.2.0.exe" {
		t.Fatalf("unexpected asset: %+v", info.Asset)
	}
	if info.HTMLURL != server.URL+"/glwlg/astrorder/releases/tag/v0.2.0" {
		t.Fatalf("unexpected html_url: %q", info.HTMLURL)
	}
}

func TestCheckLatestManifestLegacyNotesEnrichmentHandlesRateLimit(t *testing.T) {
	resetGitHubAPICache()
	const validSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	var apiHits atomic.Int32

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version:     "0.1.12",
				Tag:         "v0.1.12",
				PublishedAt: "2026-12-04T09:18:00Z",
				Notes:       "",
				Assets: map[string]ReleaseManifestItem{
					"windows-amd64": {
						Filename: "Astrorder-Setup-0.1.12.exe",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.12/Astrorder-Setup-0.1.12.exe",
						SHA256:   validSHA,
						Size:     128018028,
						Kind:     "nsis",
					},
				},
			})
		case "/repos/glwlg/astrorder/releases/tags/v0.1.12":
			apiHits.Add(1)
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)

	// Already on latest version -> must not touch API at all even when manifest notes are empty.
	infoUpToDate, err := CheckLatest(context.Background(), server.Client(), Config{
		Repo:    "glwlg/astrorder",
		APIBase: server.URL,
	}, "0.1.12", "windows", "amd64")
	if err != nil {
		t.Fatalf("up-to-date check failed: %v", err)
	}
	if apiHits.Load() != 0 {
		t.Fatalf("expected 0 API hits when already up to date, got %d", apiHits.Load())
	}
	if infoUpToDate.Version != "0.1.12" {
		t.Fatalf("unexpected version: %+v", infoUpToDate)
	}

	// Older version -> best-effort notes enrichment hits API, ignores 403 rate limit, still returns complete asset.
	infoNewer, err := CheckLatest(context.Background(), server.Client(), Config{
		Repo:    "glwlg/astrorder",
		APIBase: server.URL,
	}, "0.1.11", "windows", "amd64")
	if err != nil {
		t.Fatalf("newer check should survive rate-limited notes enrichment, got: %v", err)
	}
	if apiHits.Load() != 1 {
		t.Fatalf("expected 1 best-effort notes enrichment hit, got %d", apiHits.Load())
	}
	if infoNewer.Asset == nil || infoNewer.Asset.SHA256 != validSHA {
		t.Fatalf("expected intact manifest asset after ignored notes error, got %+v", infoNewer.Asset)
	}
}

func TestCheckLatestManifestRejectsTamperedMirrorAndFallsBackToDirect(t *testing.T) {
	resetGitHubAPICache()
	const validSHA = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	var mirrorHits atomic.Int32
	var directHits atomic.Int32

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/mirror/") {
			mirrorHits.Add(1)
			// Simulate a malicious/broken mirror returning an untrusted download host.
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.2.5",
				Tag:     "v0.2.5",
				Assets: map[string]ReleaseManifestItem{
					"windows-amd64": {
						Filename: "Astrorder-Setup-0.2.5.exe",
						URL:      "https://evil.example/Astrorder-Setup-0.2.5.exe",
						SHA256:   validSHA,
						Size:     100,
						Kind:     "nsis",
					},
				},
			})
			return
		}
		if r.URL.Path == "/glwlg/astrorder/releases/latest/download/release-manifest.json" {
			directHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.2.5",
				Tag:     "v0.2.5",
				Notes:   "Direct verified manifest",
				Assets: map[string]ReleaseManifestItem{
					"windows-amd64": {
						Filename: "Astrorder-Setup-0.2.5.exe",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.5/Astrorder-Setup-0.2.5.exe",
						SHA256:   validSHA,
						Size:     2048,
						Kind:     "nsis",
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	info, err := CheckLatest(context.Background(), server.Client(), Config{
		Repo:           "glwlg/astrorder",
		APIBase:        server.URL,
		DownloadMirror: server.URL + "/mirror",
	}, "0.1.12", "windows", "amd64")
	if err != nil {
		t.Fatalf("expected fallback to direct manifest, got: %v", err)
	}
	if mirrorHits.Load() != 1 || directHits.Load() != 1 {
		t.Fatalf("expected 1 mirror hit and 1 direct fallback hit, got mirror=%d direct=%d", mirrorHits.Load(), directHits.Load())
	}
	if info.Asset == nil || !strings.HasPrefix(info.Asset.URL, server.URL+"/glwlg/astrorder/releases/download/") {
		t.Fatalf("expected trusted direct asset URL, got %+v", info.Asset)
	}
}

func TestCheckLatestAPIFallbackUsesETagCacheAndFormatsRateLimitReset(t *testing.T) {
	resetGitHubAPICache()
	const validSHA = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	var apiCalls atomic.Int32
	var sawIfNoneMatch atomic.Bool

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
			http.NotFound(w, r)
		case "/repos/glwlg/astrorder/releases/latest":
			call := apiCalls.Add(1)
			if r.Header.Get("If-None-Match") == `"etag-v0.2.1"` {
				sawIfNoneMatch.Store(true)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			if call == 1 {
				w.Header().Set("ETag", `"etag-v0.2.1"`)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"tag_name": "v0.2.1",
					"name":     "Astrorder v0.2.1",
					"body":     "Fallback API release",
					"assets": []map[string]any{
						{
							"name":                 "Astrorder-Setup-0.2.1.exe",
							"size":                 4096,
							"browser_download_url": server.URL + "/download/Astrorder-Setup-0.2.1.exe",
							"digest":               "sha256:" + validSHA,
						},
					},
				})
				return
			}
			http.Error(w, "unexpected call", http.StatusInternalServerError)
		case "/repos/glwlg/rate-limited/releases/latest":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(15*time.Minute).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	t.Setenv("ASTRORDER_GITHUB_TOKEN", "")

	first, err := CheckLatest(context.Background(), server.Client(), Config{
		Repo:    "glwlg/astrorder",
		APIBase: server.URL,
	}, "0.1.12", "windows", "amd64")
	if err != nil || first.Version != "0.2.1" {
		t.Fatalf("first fallback API check failed: info=%+v err=%v", first, err)
	}

	second, err := CheckLatest(context.Background(), server.Client(), Config{
		Repo:    "glwlg/astrorder",
		APIBase: server.URL,
	}, "0.1.12", "windows", "amd64")
	if err != nil || second.Version != "0.2.1" {
		t.Fatalf("second cached 304 check failed: info=%+v err=%v", second, err)
	}
	if !sawIfNoneMatch.Load() {
		t.Fatal("expected second API request to send If-None-Match ETag header")
	}

	_, rlErr := CheckLatest(context.Background(), server.Client(), Config{
		Repo:    "glwlg/rate-limited",
		APIBase: server.URL,
	}, "0.1.12", "windows", "amd64")
	if rlErr == nil {
		t.Fatal("expected rate limit error")
	}
	msg := rlErr.Error()
	if !strings.Contains(msg, "预计约") || !strings.Contains(msg, "ASTRORDER_GITHUB_TOKEN") {
		t.Fatalf("expected reset countdown and token hint in rate limit error, got: %q", msg)
	}
}
