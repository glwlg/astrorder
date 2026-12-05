package modelconfig

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"astrorder.dev/session-daemon/internal/transport/ssh"
)

type testTarEntry struct {
	Name     string
	Body     []byte
	Typeflag byte
	Linkname string
	Mode     int64
}

func buildTestHelperTarGz(t *testing.T, entries []testTarEntry) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, entry := range entries {
		tf := entry.Typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := entry.Mode
		if mode == 0 {
			if tf == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o755
			}
		}
		hdr := &tar.Header{
			Name:     entry.Name,
			Mode:     mode,
			Size:     int64(len(entry.Body)),
			Typeflag: tf,
			Linkname: entry.Linkname,
		}
		if tf == tar.TypeSymlink || tf == tar.TypeLink || tf == tar.TypeDir {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %q: %v", entry.Name, err)
		}
		if tf == tar.TypeReg && len(entry.Body) > 0 {
			if _, err := tw.Write(entry.Body); err != nil {
				t.Fatalf("write tar body %q: %v", entry.Name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

func buildStandardHelperArchive(t *testing.T, modelHelperBytes []byte) ([]byte, string, string) {
	t.Helper()
	mhSum := sha256.Sum256(modelHelperBytes)
	mhDigest := hex.EncodeToString(mhSum[:])
	archive, archiveSHA := buildTestHelperTarGz(t, []testTarEntry{
		{Name: "astrorder-model-helper", Body: modelHelperBytes},
		{Name: "astrorder-helper", Body: []byte("#!/bin/sh\necho astrorder-helper\n")},
		{Name: "astrorder-agent", Body: []byte("#!/bin/sh\necho astrorder-agent\n")},
		{Name: "SHA256SUMS", Body: []byte(mhDigest + "  astrorder-model-helper\n"), Mode: 0o644},
	})
	return archive, archiveSHA, mhDigest
}

func makeMockSSHRunner(t *testing.T, platform string, expectedBinary []byte, digest string, installCount *int) SSHStreamRunner {
	t.Helper()
	remotePath := "/home/fixture/.local/lib/astrorder/model-helper/" + digest + "/astrorder-model-helper"
	return func(_ context.Context, spec ssh.CommandSpec, stdin []byte, _ int) ([]byte, ssh.ExitStatus, error) {
		if spec.Executable != "sh" {
			t.Fatalf("unexpected executable %q", spec.Executable)
		}
		if len(spec.Args) == 3 {
			return []byte(platform + "\n"), ssh.ExitStatus{ConfirmedRemoteExit: true, ExitCode: 0}, nil
		}
		if installCount != nil {
			*installCount++
		}
		if expectedBinary != nil && !bytes.Equal(stdin, expectedBinary) {
			t.Fatalf("staged binary mismatch: got %d bytes, want %d bytes", len(stdin), len(expectedBinary))
		}
		return []byte(remotePath + "\n"), ssh.ExitStatus{ConfirmedRemoteExit: true, ExitCode: 0}, nil
	}
}

func TestSSHHelperInstallerDownloadsOnDemandAndCaches(t *testing.T) {
	modelBytes := []byte("#!/bin/sh\necho downloaded-model-helper-v0.1.14\n")
	archiveBytes, archiveSHA, mhDigest := buildStandardHelperArchive(t, modelBytes)

	var directHits atomic.Int32
	var mirrorManifestHits atomic.Int32
	var mirrorArchiveHits atomic.Int32

	var directServer *httptest.Server
	directServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		http.NotFound(w, r)
	}))
	defer directServer.Close()

	manifestPath := "/glwlg/astrorder/releases/download/v0.1.14/release-manifest.json"
	archivePath := "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz"
	directArchiveURL := directServer.URL + archivePath

	mirrorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + directServer.URL + manifestPath:
			mirrorManifestHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "0.1.14",
				"tag":     "v0.1.14",
				"components": map[string]any{
					"helpers-linux-amd64": map[string]any{
						"filename": "astrorder-helpers-linux-amd64.tar.gz",
						"url":      directArchiveURL,
						"sha256":   archiveSHA,
						"size":     len(archiveBytes),
						"kind":     "helpers-tar-gz",
					},
				},
			})
		case "/" + directArchiveURL:
			mirrorArchiveHits.Add(1)
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(archiveBytes)
		default:
			t.Errorf("unexpected mirror request path: %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer mirrorServer.Close()

	assetsDir := t.TempDir()
	sourceJSON, err := json.Marshal(map[string]any{
		"repo":            "glwlg/astrorder",
		"download_mirror": mirrorServer.URL,
		"web_base":        "https://github.com",
		"version":         "0.1.14",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "source.json"), sourceJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", directServer.URL)
	t.Setenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD", "")

	installCount := 0
	installer1 := NewSSHHelperInstallerWithRunner(
		makeMockSSHRunner(t, "linux-amd64", modelBytes, mhDigest, &installCount),
		assetsDir,
	)

	gotPath, err := installer1.Ensure(context.Background())
	if err != nil {
		t.Fatalf("first Ensure with on-demand download failed: %v", err)
	}
	wantRemotePath := "/home/fixture/.local/lib/astrorder/model-helper/" + mhDigest + "/astrorder-model-helper"
	if gotPath != wantRemotePath {
		t.Fatalf("Ensure path = %q, want %q", gotPath, wantRemotePath)
	}
	if installCount != 1 {
		t.Fatalf("expected 1 remote stage call, got %d", installCount)
	}
	if mirrorManifestHits.Load() != 1 || mirrorArchiveHits.Load() != 1 {
		t.Fatalf("expected 1 mirror manifest + 1 mirror archive hit, got manifest=%d archive=%d", mirrorManifestHits.Load(), mirrorArchiveHits.Load())
	}
	if directHits.Load() != 0 {
		t.Fatalf("expected 0 direct hits when mirror succeeded, got %d", directHits.Load())
	}

	// Verify all allowlisted extracted files and .release-version are present.
	extractedDir := filepath.Join(assetsDir, "linux-amd64")
	for _, filename := range []string{"astrorder-model-helper", "astrorder-helper", "astrorder-agent", "SHA256SUMS", ".release-version"} {
		if _, err := os.Stat(filepath.Join(extractedDir, filename)); err != nil {
			t.Fatalf("expected extracted file %s: %v", filename, err)
		}
	}
	relVer, err := os.ReadFile(filepath.Join(extractedDir, ".release-version"))
	if err != nil || strings.TrimSpace(string(relVer)) != "0.1.14" {
		t.Fatalf("unexpected .release-version: %q err=%v", string(relVer), err)
	}

	// Second call with a brand-new installer (cold in-memory cache) must hit local cache with 0 HTTP calls.
	mirrorManifestHits.Store(0)
	mirrorArchiveHits.Store(0)
	directHits.Store(0)
	installer2 := NewSSHHelperInstallerWithRunner(
		makeMockSSHRunner(t, "linux-amd64", modelBytes, mhDigest, &installCount),
		assetsDir,
	)
	gotPath2, err := installer2.Ensure(context.Background())
	if err != nil {
		t.Fatalf("second Ensure from local cache failed: %v", err)
	}
	if gotPath2 != wantRemotePath {
		t.Fatalf("second Ensure path = %q, want %q", gotPath2, wantRemotePath)
	}
	if mirrorManifestHits.Load() != 0 || mirrorArchiveHits.Load() != 0 || directHits.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls on cache hit, got mirrorManifest=%d mirrorArchive=%d direct=%d",
			mirrorManifestHits.Load(), mirrorArchiveHits.Load(), directHits.Load())
	}
}

func TestHelperDownloadRejectsTamperedArchiveSHA256(t *testing.T) {
	modelBytes := []byte("#!/bin/sh\necho legit-helper\n")
	archiveBytes, archiveSHA, _ := buildStandardHelperArchive(t, modelBytes)
	tamperedBytes := append([]byte(nil), archiveBytes...)
	tamperedBytes[len(tamperedBytes)-1] ^= 0xff

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "0.1.14",
				"tag":     "v0.1.14",
				"components": map[string]any{
					"helpers-linux-amd64": map[string]any{
						"filename": "astrorder-helpers-linux-amd64.tar.gz",
						"url":      server.URL + "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz",
						"sha256":   archiveSHA,
						"size":     len(archiveBytes),
						"kind":     "helpers-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz":
			_, _ = w.Write(tamperedBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	assetsDir := t.TempDir()
	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	t.Setenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD", "")

	installer := NewSSHHelperInstallerWithRunner(
		makeMockSSHRunner(t, "linux-amd64", nil, "unused", nil),
		assetsDir,
	)
	_, err := installer.Ensure(context.Background())
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}

	entries, err := os.ReadDir(assetsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected no partial files left in assetsDir, found: %v", names)
	}
}

func TestHelperDownloadRejectsUntrustedMirrorURLAndFallsBackToDirect(t *testing.T) {
	modelBytes := []byte("#!/bin/sh\necho direct-verified-helper\n")
	archiveBytes, archiveSHA, mhDigest := buildStandardHelperArchive(t, modelBytes)

	var mirrorHits atomic.Int32
	var directManifestHits atomic.Int32
	var directArchiveHits atomic.Int32

	var directServer *httptest.Server
	directServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.1.14/release-manifest.json":
			directManifestHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "0.1.14",
				"tag":     "v0.1.14",
				"components": map[string]any{
					"helpers-linux-amd64": map[string]any{
						"filename": "astrorder-helpers-linux-amd64.tar.gz",
						"url":      directServer.URL + "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz",
						"sha256":   archiveSHA,
						"size":     len(archiveBytes),
						"kind":     "helpers-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz":
			directArchiveHits.Add(1)
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer directServer.Close()

	maliciousMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mirrorHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version": "0.1.14",
			"tag":     "v0.1.14",
			"components": map[string]any{
				"helpers-linux-amd64": map[string]any{
					"filename": "astrorder-helpers-linux-amd64.tar.gz",
					"url":      "https://evil.example.invalid/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz",
					"sha256":   archiveSHA,
					"size":     len(archiveBytes),
					"kind":     "helpers-tar-gz",
				},
			},
		})
	}))
	defer maliciousMirror.Close()

	assetsDir := t.TempDir()
	sourceJSON, _ := json.Marshal(map[string]any{
		"repo":            "glwlg/astrorder",
		"download_mirror": maliciousMirror.URL,
		"version":         "0.1.14",
	})
	if err := os.WriteFile(filepath.Join(assetsDir, "source.json"), sourceJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", directServer.URL)
	t.Setenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD", "")

	installCount := 0
	installer := NewSSHHelperInstallerWithRunner(
		makeMockSSHRunner(t, "linux-amd64", modelBytes, mhDigest, &installCount),
		assetsDir,
	)
	gotPath, err := installer.Ensure(context.Background())
	if err != nil {
		t.Fatalf("expected direct fallback to succeed after malicious mirror rejection, got: %v", err)
	}
	if !strings.HasSuffix(gotPath, "/model-helper/"+mhDigest+"/astrorder-model-helper") {
		t.Fatalf("unexpected installed path: %q", gotPath)
	}
	if mirrorHits.Load() != 1 {
		t.Fatalf("expected malicious mirror to be tried once and skipped afterwards, got %d hits", mirrorHits.Load())
	}
	if directManifestHits.Load() != 1 || directArchiveHits.Load() != 1 {
		t.Fatalf("expected direct fallback (manifest=1, archive=1), got manifest=%d archive=%d", directManifestHits.Load(), directArchiveHits.Load())
	}
}

func TestHelperDownloadRejectsUnsafeArchiveEntries(t *testing.T) {
	modelBytes := []byte("#!/bin/sh\necho helper\n")
	mhSum := sha256.Sum256(modelBytes)
	mhDigest := hex.EncodeToString(mhSum[:])

	cases := []struct {
		name      string
		entries   []testTarEntry
		errSubstr string
	}{
		{
			name: "path-traversal",
			entries: []testTarEntry{
				{Name: "../evil", Body: []byte("pwned")},
				{Name: "astrorder-model-helper", Body: modelBytes},
				{Name: "SHA256SUMS", Body: []byte(mhDigest + "  astrorder-model-helper\n")},
			},
			errSubstr: "path traversal",
		},
		{
			name: "symlink",
			entries: []testTarEntry{
				{Name: "astrorder-helper", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
				{Name: "astrorder-model-helper", Body: modelBytes},
			},
			errSubstr: "non-regular",
		},
		{
			name: "disallowed-filename",
			entries: []testTarEntry{
				{Name: "evil.sh", Body: []byte("#!/bin/sh\nid\n")},
				{Name: "astrorder-model-helper", Body: modelBytes},
			},
			errSubstr: "disallowed file",
		},
		{
			name: "mismatched-inner-sha256sums",
			entries: []testTarEntry{
				{Name: "astrorder-model-helper", Body: modelBytes},
				{Name: "SHA256SUMS", Body: []byte(strings.Repeat("0", 64) + "  astrorder-model-helper\n")},
			},
			errSubstr: "SHA256SUMS mismatch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			archiveBytes, archiveSHA := buildTestHelperTarGz(t, tc.entries)
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"version": "0.1.14",
						"tag":     "v0.1.14",
						"components": map[string]any{
							"helpers-linux-amd64": map[string]any{
								"filename": "astrorder-helpers-linux-amd64.tar.gz",
								"url":      server.URL + "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz",
								"sha256":   archiveSHA,
								"size":     len(archiveBytes),
								"kind":     "helpers-tar-gz",
							},
						},
					})
				case "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz":
					_, _ = w.Write(archiveBytes)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			parentDir := t.TempDir()
			assetsDir := filepath.Join(parentDir, "helpers")
			t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
			t.Setenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD", "")

			_, err := ensureModelHelperAsset(context.Background(), assetsDir, "linux-amd64")
			if err == nil || !strings.Contains(err.Error(), tc.errSubstr) {
				t.Fatalf("expected error containing %q, got %v", tc.errSubstr, err)
			}
			if _, statErr := os.Stat(filepath.Join(parentDir, "evil")); !os.IsNotExist(statErr) {
				t.Fatalf("path traversal escaped outside assetsDir: %v", statErr)
			}
			if entries, readErr := os.ReadDir(assetsDir); readErr == nil && len(entries) != 0 {
				t.Fatalf("expected clean assetsDir after rejected archive, found %d entries", len(entries))
			}
		})
	}
}

func TestHelperDownloadFallsBackToLatestAndGeneratesSHA256SUMS(t *testing.T) {
	modelBytes := []byte("#!/bin/sh\necho latest-fallback-helper\n")
	mhSum := sha256.Sum256(modelBytes)
	mhDigest := hex.EncodeToString(mhSum[:])
	// Archive without SHA256SUMS and with tar "./" prefix + "." root dir entry.
	archiveBytes, archiveSHA := buildTestHelperTarGz(t, []testTarEntry{
		{Name: "./", Typeflag: tar.TypeDir},
		{Name: "./astrorder-model-helper", Body: modelBytes},
	})

	var pinnedHits atomic.Int32
	var latestHits atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.1.13/release-manifest.json":
			pinnedHits.Add(1)
			http.NotFound(w, r)
		case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
			latestHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "0.1.14",
				"tag":     "v0.1.14",
				"components": map[string]any{
					"helpers-linux-arm64": map[string]any{
						"filename": "astrorder-helpers-linux-arm64.tar.gz",
						"url":      server.URL + "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-arm64.tar.gz",
						"sha256":   archiveSHA,
						"size":     len(archiveBytes),
						"kind":     "helpers-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-arm64.tar.gz":
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	assetsDir := t.TempDir()
	sourceJSON, _ := json.Marshal(map[string]any{"version": "0.1.13"})
	if err := os.WriteFile(filepath.Join(assetsDir, "source.json"), sourceJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	t.Setenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD", "")

	installer := NewSSHHelperInstallerWithRunner(
		makeMockSSHRunner(t, "linux-arm64", modelBytes, mhDigest, nil),
		assetsDir,
	)
	gotPath, err := installer.Ensure(context.Background())
	if err != nil {
		t.Fatalf("Ensure with latest fallback + generated SHA256SUMS failed: %v", err)
	}
	if !strings.HasSuffix(gotPath, "/model-helper/"+mhDigest+"/astrorder-model-helper") {
		t.Fatalf("unexpected installed path: %q", gotPath)
	}
	if pinnedHits.Load() != 1 || latestHits.Load() != 1 {
		t.Fatalf("expected pinned=1 and latest=1, got pinned=%d latest=%d", pinnedHits.Load(), latestHits.Load())
	}
	sums, err := os.ReadFile(filepath.Join(assetsDir, "linux-arm64", "SHA256SUMS"))
	if err != nil || strings.TrimSpace(string(sums)) != mhDigest+"  astrorder-model-helper" {
		t.Fatalf("unexpected generated SHA256SUMS: %q err=%v", string(sums), err)
	}
}

func TestHelperDownloadConcurrentDeduplicationAndDisableEnv(t *testing.T) {
	modelBytes := []byte("#!/bin/sh\necho concurrent-helper\n")
	archiveBytes, archiveSHA, _ := buildStandardHelperArchive(t, modelBytes)

	var archiveHits atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "0.1.14",
				"tag":     "v0.1.14",
				"components": map[string]any{
					"helpers-linux-amd64": map[string]any{
						"filename": "astrorder-helpers-linux-amd64.tar.gz",
						"url":      server.URL + "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz",
						"sha256":   archiveSHA,
						"size":     len(archiveBytes),
						"kind":     "helpers-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz":
			archiveHits.Add(1)
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	// Verify ASTRORDER_DISABLE_HELPER_DOWNLOAD=1 prevents any HTTP request.
	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	t.Setenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD", "1")
	disabledAssets := filepath.Join(t.TempDir(), "disabled-helpers")
	if _, err := ensureModelHelperAsset(context.Background(), disabledAssets, "linux-amd64"); err == nil {
		t.Fatal("expected error when helper download is disabled and cache is empty")
	}
	if archiveHits.Load() != 0 {
		t.Fatalf("expected 0 downloads when disabled, got %d", archiveHits.Load())
	}

	// Verify concurrent callers for the same (assetsDir, platform) only download once.
	t.Setenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD", "")
	assetsDir := filepath.Join(t.TempDir(), "fresh-helpers")
	const workers = 4
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dir, err := ensureModelHelperAsset(context.Background(), assetsDir, "linux-amd64")
			if err != nil {
				errs <- err
				return
			}
			if dir != filepath.Join(assetsDir, "linux-amd64") {
				errs <- os.ErrInvalid
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent ensureModelHelperAsset failed: %v", err)
	}
	if archiveHits.Load() != 1 {
		t.Fatalf("expected exactly 1 archive download across %d concurrent callers, got %d", workers, archiveHits.Load())
	}
}

func TestRemoteInstallSetupHelperSubprocess(t *testing.T) {
	if len(os.Args) < 4 || os.Args[len(os.Args)-3] != "--remote-install-setup-fixture" {
		t.Skip("only invoked by TestRemoteInstallServiceDownloadsOnDemand")
	}
	mode := os.Args[len(os.Args)-2]
	arg := os.Args[len(os.Args)-1]
	switch mode {
	case "platform":
		fmt.Fprintln(os.Stdout, "linux-amd64")
	case "install":
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(2)
		}
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		if digest != arg {
			os.Exit(3)
		}
		fmt.Fprintf(os.Stdout, "/home/fixture/.local/lib/astrorder/model-helper/%s/astrorder-model-helper\n", digest)
	default:
		os.Exit(4)
	}
	os.Exit(0)
}

func TestRemoteInstallServiceDownloadsOnDemand(t *testing.T) {
	modelBytes := []byte("#!/bin/sh\necho remote-install-downloaded-helper\n")
	archiveBytes, archiveSHA, mhDigest := buildStandardHelperArchive(t, modelBytes)

	var archiveHits atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/latest/download/release-manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "0.1.14",
				"tag":     "v0.1.14",
				"components": map[string]any{
					"helpers-linux-amd64": map[string]any{
						"filename": "astrorder-helpers-linux-amd64.tar.gz",
						"url":      server.URL + "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz",
						"sha256":   archiveSHA,
						"size":     len(archiveBytes),
						"kind":     "helpers-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz":
			archiveHits.Add(1)
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	assetsDir := filepath.Join(t.TempDir(), "fresh-assets")
	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	t.Setenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD", "")

	callNum := 0
	svc, err := New(Config{
		AllowedRoots:    []string{t.TempDir()},
		HelperAssetsDir: assetsDir,
		RemoteCommandRunner: func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
			callNum++
			if callNum%2 == 1 {
				return exec.CommandContext(ctx, testBinary, "-test.run=^TestRemoteInstallSetupHelperSubprocess$", "--", "--remote-install-setup-fixture", "platform", "")
			}
			return exec.CommandContext(ctx, testBinary, "-test.run=^TestRemoteInstallSetupHelperSubprocess$", "--", "--remote-install-setup-fixture", "install", mhDigest)
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	target := map[string]any{"kind": "ssh", "settings": map[string]any{"host": "fixture.invalid"}}
	gotPath, err := svc.ensureRemoteHelper(context.Background(), target)
	if err != nil {
		t.Fatalf("ensureRemoteHelper on-demand download failed: %v", err)
	}
	wantPath := "/home/fixture/.local/lib/astrorder/model-helper/" + mhDigest + "/astrorder-model-helper"
	if gotPath != wantPath {
		t.Fatalf("ensureRemoteHelper path = %q, want %q", gotPath, wantPath)
	}
	if archiveHits.Load() != 1 {
		t.Fatalf("expected 1 archive download, got %d", archiveHits.Load())
	}

	// Second call must reuse cached helper on disk without re-downloading.
	gotPath2, err := svc.ensureRemoteHelper(context.Background(), target)
	if err != nil || gotPath2 != wantPath {
		t.Fatalf("second ensureRemoteHelper failed: path=%q err=%v", gotPath2, err)
	}
	if archiveHits.Load() != 1 {
		t.Fatalf("expected 0 additional archive downloads on second call, got total=%d", archiveHits.Load())
	}
}
