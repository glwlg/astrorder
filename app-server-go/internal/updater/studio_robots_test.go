package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testTarEntry struct {
	Header tar.Header
	Body   []byte
}

func buildCustomTestTarGz(t *testing.T, entries []testTarEntry) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		hdr := entry.Header
		if hdr.Typeflag == 0 {
			hdr.Typeflag = tar.TypeReg
		}
		if hdr.Mode == 0 {
			if hdr.Typeflag == tar.TypeDir {
				hdr.Mode = 0o755
			} else {
				hdr.Mode = 0o644
			}
		}
		if hdr.Typeflag == tar.TypeReg && hdr.Size == 0 {
			hdr.Size = int64(len(entry.Body))
		}
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag == tar.TypeReg && len(entry.Body) > 0 {
			if _, err := tw.Write(entry.Body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestEnsureStudioRobotsDownloadVerifyCacheAndResolve(t *testing.T) {
	codexWorking := []byte("RIFF\x10\x00\x00\x00WEBPVP8 codex-working")
	engineerIdle := []byte("RIFF\x10\x00\x00\x00WEBPVP8 engineer-idle")
	archiveBytes, archiveSHA := buildCustomTestTarGz(t, []testTarEntry{
		{Header: tar.Header{Name: "./", Typeflag: tar.TypeDir}},
		{Header: tar.Header{Name: "./codex/", Typeflag: tar.TypeDir}},
		{Header: tar.Header{Name: "./codex/working.webp", Typeflag: tar.TypeReg}, Body: codexWorking},
		{Header: tar.Header{Name: "engineer/", Typeflag: tar.TypeDir}},
		{Header: tar.Header{Name: "engineer/idle.webp", Typeflag: tar.TypeReg}, Body: engineerIdle},
	})

	var manifestHits atomic.Int32
	var archiveHits atomic.Int32
	var serveCorrupt atomic.Bool

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.1.15/release-manifest.json":
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.1.15",
				Tag:     "v0.1.15",
				Components: map[string]ComponentAsset{
					"studio-robots": {
						Filename: "astrorder-studio-robots.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.15/astrorder-studio-robots.tar.gz",
						SHA256:   archiveSHA,
						Size:     int64(len(archiveBytes)),
						Kind:     "assets-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.15/astrorder-studio-robots.tar.gz":
			archiveHits.Add(1)
			if serveCorrupt.Load() {
				_, _ = w.Write([]byte("tampered-archive-payload"))
				return
			}
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)

	// Empty stateDir returns empty cache dir and error on EnsureStudioRobots.
	noStateSvc := NewService(Options{CurrentVersion: "0.1.15"})
	if got := noStateSvc.StudioRobotsCacheDir(); got != "" {
		t.Fatalf("expected empty cache dir when StateDir is empty, got %q", got)
	}
	if _, err := noStateSvc.EnsureStudioRobots(context.Background()); err == nil {
		t.Fatal("expected EnsureStudioRobots to fail without StateDir")
	}

	stateDir := t.TempDir()
	svc := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.15",
		DefaultRepo:    "glwlg/astrorder",
	})

	wantCacheDir := filepath.Join(stateDir, "assets", "studio-robots")
	if got := svc.StudioRobotsCacheDir(); got != wantCacheDir {
		t.Fatalf("StudioRobotsCacheDir() = %q, want %q", got, wantCacheDir)
	}

	// SHA-256 mismatch must fail and leave no partial cache installed.
	serveCorrupt.Store(true)
	if _, err := svc.EnsureStudioRobots(context.Background()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	if got := svc.ResolveCachedStudioRobot("codex", "working.webp"); got != "" {
		t.Fatalf("corrupt download must not populate cache, got %q", got)
	}

	// Valid download verifies SHA-256, extracts files, and writes .release-version.
	serveCorrupt.Store(false)
	manifestHits.Store(0)
	archiveHits.Store(0)

	gotDir, err := svc.EnsureStudioRobots(context.Background())
	if err != nil {
		t.Fatalf("EnsureStudioRobots failed: %v", err)
	}
	if gotDir != wantCacheDir {
		t.Fatalf("EnsureStudioRobots dir = %q, want %q", gotDir, wantCacheDir)
	}
	if manifestHits.Load() != 1 || archiveHits.Load() != 1 {
		t.Fatalf("expected 1 manifest hit and 1 archive hit, got manifest=%d archive=%d", manifestHits.Load(), archiveHits.Load())
	}

	markerRaw, err := os.ReadFile(filepath.Join(wantCacheDir, ".release-version"))
	if err != nil || strings.TrimSpace(string(markerRaw)) != "0.1.15" {
		t.Fatalf("unexpected .release-version: err=%v got=%q", err, string(markerRaw))
	}

	gotCodex := svc.ResolveCachedStudioRobot("codex", "working.webp")
	if gotCodex != filepath.Join(wantCacheDir, "codex", "working.webp") {
		t.Fatalf("ResolveCachedStudioRobot(codex, working.webp) = %q", gotCodex)
	}
	if raw, err := os.ReadFile(gotCodex); err != nil || !bytes.Equal(raw, codexWorking) {
		t.Fatalf("codex working.webp mismatch: err=%v got=%q", err, string(raw))
	}

	gotEngineer := svc.ResolveCachedStudioRobot("engineer", "idle.webp")
	if gotEngineer != filepath.Join(wantCacheDir, "engineer", "idle.webp") {
		t.Fatalf("ResolveCachedStudioRobot(engineer, idle.webp) = %q", gotEngineer)
	}

	// ResolveCachedStudioRobot rejects default, traversal, invalid names, and missing files.
	for _, tc := range [][2]string{
		{"default", "working.webp"},
		{"..", "working.webp"},
		{"../codex", "working.webp"},
		{"Codex", "working.webp"},
		{"", "working.webp"},
		{"codex", "working.png"},
		{"codex", "../idle.webp"},
		{"codex", "missing.webp"},
		{"codex", "Working.webp"},
	} {
		if p := svc.ResolveCachedStudioRobot(tc[0], tc[1]); p != "" {
			t.Errorf("ResolveCachedStudioRobot(%q, %q) = %q, want empty", tc[0], tc[1], p)
		}
	}

	// Second call hits local cache with ZERO extra HTTP requests.
	gotDir2, err := svc.EnsureStudioRobots(context.Background())
	if err != nil {
		t.Fatalf("cached EnsureStudioRobots failed: %v", err)
	}
	if gotDir2 != wantCacheDir {
		t.Fatalf("cached EnsureStudioRobots dir = %q, want %q", gotDir2, wantCacheDir)
	}
	if manifestHits.Load() != 1 || archiveHits.Load() != 1 {
		t.Fatalf("expected cache hit with 0 extra HTTP calls, got manifest=%d archive=%d", manifestHits.Load(), archiveHits.Load())
	}
}

func TestExtractStudioRobotsArchiveSecurityRejections(t *testing.T) {
	validBody := []byte("RIFF\x10\x00\x00\x00WEBPVP8 valid")

	cases := []struct {
		name    string
		entries []testTarEntry
	}{
		{
			name: "parent traversal",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "../evil.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "nested traversal",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "codex/../evil.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "dot-slash traversal",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "./../evil.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "absolute path",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "/codex/working.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "symlink entry",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "codex/working.webp", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}},
			},
		},
		{
			name: "hardlink entry",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "codex/working.webp", Typeflag: tar.TypeLink, Linkname: "other.webp"}},
			},
		},
		{
			name: "non-webp file",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "codex/payload.sh", Typeflag: tar.TypeReg}, Body: []byte("#!/bin/sh\n")},
			},
		},
		{
			name: "root level webp",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "working.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "too deep nesting",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "codex/sub/working.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "uppercase kind rejected",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "Codex/working.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "traversal directory entry",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "../evil/", Typeflag: tar.TypeDir}},
				{Header: tar.Header{Name: "codex/working.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "only default robot rejected",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "default/working.webp", Typeflag: tar.TypeReg}, Body: validBody},
			},
		},
		{
			name: "single file exceeds 2 MiB",
			entries: []testTarEntry{
				{Header: tar.Header{Name: "codex/working.webp", Typeflag: tar.TypeReg}, Body: bytes.Repeat([]byte("A"), maxStudioRobotsFileBytes+1)},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, _ := buildCustomTestTarGz(t, tc.entries)
			archivePath := filepath.Join(t.TempDir(), "test.tar.gz")
			if err := os.WriteFile(archivePath, data, 0o600); err != nil {
				t.Fatal(err)
			}
			destDir := t.TempDir()
			if err := extractStudioRobotsArchive(archivePath, destDir); err == nil {
				t.Fatalf("expected archive %q to be rejected, but extraction succeeded", tc.name)
			}
		})
	}

	// Verify total extracted size > 32 MiB is rejected (17 files x 2 MiB = 34 MiB).
	t.Run("total size exceeds 32 MiB", func(t *testing.T) {
		chunk := bytes.Repeat([]byte("W"), maxStudioRobotsFileBytes)
		entries := make([]testTarEntry, 0, 17)
		for i := 0; i < 17; i++ {
			entries = append(entries, testTarEntry{
				Header: tar.Header{
					Name:     "codex/frame_" + string(rune('a'+i)) + ".webp",
					Typeflag: tar.TypeReg,
				},
				Body: chunk,
			})
		}
		data, _ := buildCustomTestTarGz(t, entries)
		archivePath := filepath.Join(t.TempDir(), "oversize-total.tar.gz")
		if err := os.WriteFile(archivePath, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := extractStudioRobotsArchive(archivePath, t.TempDir()); err == nil {
			t.Fatal("expected archive exceeding 32 MiB total size to be rejected")
		}
	})
}

func TestTriggerStudioRobotsPrefetchSingleFlightAndCooldown(t *testing.T) {
	codexWorking := []byte("RIFF\x10\x00\x00\x00WEBPVP8 prefetch-codex")
	archiveBytes, archiveSHA := buildCustomTestTarGz(t, []testTarEntry{
		{Header: tar.Header{Name: "codex/working.webp", Typeflag: tar.TypeReg}, Body: codexWorking},
	})

	var manifestHits atomic.Int32
	var archiveHits atomic.Int32
	var failRequests atomic.Bool
	downloadStarted := make(chan struct{}, 1)
	releaseDownload := make(chan struct{})

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failRequests.Load() {
			manifestHits.Add(1)
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.1.15/release-manifest.json":
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.1.15",
				Tag:     "v0.1.15",
				Components: map[string]ComponentAsset{
					"studio-robots": {
						Filename: "astrorder-studio-robots.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.15/astrorder-studio-robots.tar.gz",
						SHA256:   archiveSHA,
						Size:     int64(len(archiveBytes)),
						Kind:     "assets-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.15/astrorder-studio-robots.tar.gz":
			archiveHits.Add(1)
			select {
			case downloadStarted <- struct{}{}:
			default:
			}
			<-releaseDownload
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)

	// Part A: Single-flight background prefetch ignores caller context cancellation and deduplicates bursts.
	svc := NewService(Options{
		StateDir:       t.TempDir(),
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.15",
		DefaultRepo:    "glwlg/astrorder",
	})

	reqCtx, cancelReq := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.TriggerStudioRobotsPrefetch(reqCtx)
		}()
	}
	wg.Wait()
	// Simulate the HTTP handler returning immediately and canceling r.Context().
	cancelReq()

	select {
	case <-downloadStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background prefetch download to start")
	}

	// Additional calls while in-flight must be dropped immediately.
	for i := 0; i < 5; i++ {
		svc.TriggerStudioRobotsPrefetch(context.Background())
	}

	close(releaseDownload)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if svc.ResolveCachedStudioRobot("codex", "working.webp") != "" && !svc.studioRobotsPrefetch().inFlight.Load() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p := svc.ResolveCachedStudioRobot("codex", "working.webp"); p == "" {
		t.Fatal("expected background prefetch to populate codex/working.webp")
	}
	if archiveHits.Load() != 1 {
		t.Fatalf("expected single-flight archive download count = 1, got %d", archiveHits.Load())
	}
	if manifestHits.Load() != 1 {
		t.Fatalf("expected single-flight manifest fetch count = 1, got %d", manifestHits.Load())
	}

	// Part B: 60s error cooldown suppresses repeated offline retries until cooldown expires.
	failRequests.Store(true)
	manifestHits.Store(0)
	archiveHits.Store(0)

	svcOffline := NewService(Options{
		StateDir:       t.TempDir(),
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.15",
		DefaultRepo:    "glwlg/astrorder",
	})

	var clockMu sync.Mutex
	fakeNow := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	st := svcOffline.studioRobotsPrefetch()
	st.mu.Lock()
	st.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return fakeNow
	}
	st.mu.Unlock()

	svcOffline.TriggerStudioRobotsPrefetch(context.Background())
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st.mu.Lock()
		hasErr := !st.lastErrorAt.IsZero()
		st.mu.Unlock()
		if hasErr && !st.inFlight.Load() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	firstHits := manifestHits.Load()
	if firstHits == 0 {
		t.Fatal("expected initial offline prefetch attempt to hit server")
	}

	// Triggers within 60s cooldown must not hit server again.
	clockMu.Lock()
	fakeNow = fakeNow.Add(30 * time.Second)
	clockMu.Unlock()
	for i := 0; i < 5; i++ {
		svcOffline.TriggerStudioRobotsPrefetch(context.Background())
	}
	time.Sleep(30 * time.Millisecond)
	if got := manifestHits.Load(); got != firstHits {
		t.Fatalf("expected cooldown to suppress retries, hits grew from %d to %d", firstHits, got)
	}

	// After 60s cooldown expires and server recovers, prefetch succeeds.
	failRequests.Store(false)
	clockMu.Lock()
	fakeNow = fakeNow.Add(31 * time.Second)
	clockMu.Unlock()
	svcOffline.TriggerStudioRobotsPrefetch(context.Background())

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if svcOffline.ResolveCachedStudioRobot("codex", "working.webp") != "" && !st.inFlight.Load() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p := svcOffline.ResolveCachedStudioRobot("codex", "working.webp"); p == "" {
		t.Fatal("expected retry after cooldown expiration to populate codex/working.webp")
	}
	if archiveHits.Load() != 1 {
		t.Fatalf("expected 1 archive download after cooldown recovery, got %d", archiveHits.Load())
	}
}

func TestEnsureStudioRobotsSkipsRedownloadAcrossVersionsWhenSHA256Unchanged(t *testing.T) {
	webpV1 := []byte("RIFF\x1a\x00\x00\x00WEBPVP8 v1-bytes")
	archiveV1, shaV1 := buildTestTarGz(t, map[string][]byte{
		"codex/working.webp": webpV1,
	})
	webpV2 := []byte("RIFF\x1a\x00\x00\x00WEBPVP8 v2-updated-bytes")
	archiveV2, shaV2 := buildTestTarGz(t, map[string][]byte{
		"codex/working.webp": webpV2,
	})

	var manifestHits atomic.Int32
	var archiveHits atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.2.3/release-manifest.json":
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.2.3",
				Tag:     "v0.2.3",
				Components: map[string]ComponentAsset{
					"studio-robots": {
						Filename: "astrorder-studio-robots.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.3/astrorder-studio-robots.tar.gz",
						SHA256:   shaV1,
						Size:     int64(len(archiveV1)),
						Kind:     "studio-robots-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.2.4/release-manifest.json":
			// v0.2.4 reuses v0.2.3 studio-robots URL and SHA-256.
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.2.4",
				Tag:     "v0.2.4",
				Components: map[string]ComponentAsset{
					"studio-robots": {
						Filename: "astrorder-studio-robots.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.3/astrorder-studio-robots.tar.gz",
						SHA256:   shaV1,
						Size:     int64(len(archiveV1)),
						Kind:     "studio-robots-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.2.5/release-manifest.json":
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.2.5",
				Tag:     "v0.2.5",
				Components: map[string]ComponentAsset{
					"studio-robots": {
						Filename: "astrorder-studio-robots.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.5/astrorder-studio-robots.tar.gz",
						SHA256:   shaV2,
						Size:     int64(len(archiveV2)),
						Kind:     "studio-robots-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.2.3/astrorder-studio-robots.tar.gz":
			archiveHits.Add(1)
			_, _ = w.Write(archiveV1)
		case "/glwlg/astrorder/releases/download/v0.2.5/astrorder-studio-robots.tar.gz":
			archiveHits.Add(1)
			_, _ = w.Write(archiveV2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	stateDir := t.TempDir()

	// 1. Initial download on v0.2.3.
	svc23 := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.2.3",
		DefaultRepo:    "glwlg/astrorder",
	})
	if _, err := svc23.EnsureStudioRobots(context.Background()); err != nil {
		t.Fatalf("v0.2.3 EnsureStudioRobots failed: %v", err)
	}
	if archiveHits.Load() != 1 || manifestHits.Load() != 1 {
		t.Fatalf("after v0.2.3: archive=%d manifest=%d, want 1/1", archiveHits.Load(), manifestHits.Load())
	}

	// 2. Upgrade to v0.2.4 where studio-robots SHA-256 is unchanged: checks manifest, skips download.
	svc24 := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.2.4",
		DefaultRepo:    "glwlg/astrorder",
	})
	if _, err := svc24.EnsureStudioRobots(context.Background()); err != nil {
		t.Fatalf("v0.2.4 EnsureStudioRobots failed: %v", err)
	}
	if archiveHits.Load() != 1 || manifestHits.Load() != 2 {
		t.Fatalf("after v0.2.4: archive=%d manifest=%d, want 1/2", archiveHits.Load(), manifestHits.Load())
	}
	// Subsequent call on v0.2.4 hits version marker with zero HTTP requests.
	if _, err := svc24.EnsureStudioRobots(context.Background()); err != nil {
		t.Fatalf("v0.2.4 repeat EnsureStudioRobots failed: %v", err)
	}
	if archiveHits.Load() != 1 || manifestHits.Load() != 2 {
		t.Fatalf("after v0.2.4 repeat: archive=%d manifest=%d, want 1/2", archiveHits.Load(), manifestHits.Load())
	}

	// 3. Upgrade to v0.2.5 where studio-robots SHA-256 actually changed: downloads new pack.
	svc25 := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.2.5",
		DefaultRepo:    "glwlg/astrorder",
	})
	if _, err := svc25.EnsureStudioRobots(context.Background()); err != nil {
		t.Fatalf("v0.2.5 EnsureStudioRobots failed: %v", err)
	}
	if archiveHits.Load() != 2 || manifestHits.Load() != 3 {
		t.Fatalf("after v0.2.5: archive=%d manifest=%d, want 2/3", archiveHits.Load(), manifestHits.Load())
	}
	resolved := svc25.ResolveCachedStudioRobot("codex", "working.webp")
	if raw, err := os.ReadFile(resolved); err != nil || string(raw) != string(webpV2) {
		t.Fatalf("expected updated webpV2 on disk: err=%v got=%q", err, string(raw))
	}
}
