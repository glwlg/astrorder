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
	"sync/atomic"
	"testing"
)

func buildTestTarGz(t *testing.T, entries map[string][]byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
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

func TestEnsureHelperBinaryDownloadsVerifiesCachesAndBlocksTraversal(t *testing.T) {
	helperBytes := []byte("#!/bin/sh\necho astrorder-helper-v0.1.14\n")
	modelBytes := []byte("#!/bin/sh\necho astrorder-model-helper-v0.1.14\n")
	agentBytes := []byte("#!/bin/sh\necho astrorder-agent-v0.1.14\n")
	archiveBytes, archiveSHA := buildTestTarGz(t, map[string][]byte{
		"astrorder-helper":       helperBytes,
		"astrorder-model-helper": modelBytes,
		"astrorder-agent":        agentBytes,
	})

	var manifestHits atomic.Int32
	var archiveHits atomic.Int32

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.1.14/release-manifest.json":
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.1.14",
				Tag:     "v0.1.14",
				Components: map[string]ComponentAsset{
					"helpers-linux-amd64": {
						Filename: "astrorder-helpers-linux-amd64.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.14/astrorder-helpers-linux-amd64.tar.gz",
						SHA256:   archiveSHA,
						Size:     int64(len(archiveBytes)),
						Kind:     "helpers-tar-gz",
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

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	stateDir := t.TempDir()
	svc := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.14",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})

	ctx := context.Background()
	gotHelper, err := svc.EnsureHelperBinary(ctx, "linux-amd64", "astrorder-helper")
	if err != nil {
		t.Fatalf("EnsureHelperBinary failed: %v", err)
	}
	if raw, err := os.ReadFile(gotHelper); err != nil || string(raw) != string(helperBytes) {
		t.Fatalf("downloaded astrorder-helper mismatch: err=%v got=%q", err, string(raw))
	}
	if manifestHits.Load() != 1 || archiveHits.Load() != 1 {
		t.Fatalf("expected 1 manifest hit and 1 archive hit, got manifest=%d archive=%d", manifestHits.Load(), archiveHits.Load())
	}

	// Second call for sibling binary (astrorder-agent) hits local cache with ZERO extra HTTP requests.
	gotAgent, err := svc.EnsureHelperBinary(ctx, "linux-amd64", "astrorder-agent")
	if err != nil {
		t.Fatalf("cached EnsureHelperBinary(astrorder-agent) failed: %v", err)
	}
	if raw, err := os.ReadFile(gotAgent); err != nil || string(raw) != string(agentBytes) {
		t.Fatalf("cached astrorder-agent mismatch: err=%v got=%q", err, string(raw))
	}
	if archiveHits.Load() != 1 {
		t.Fatalf("expected cache hit with 0 new downloads, got archiveHits=%d", archiveHits.Load())
	}

	// Verify SHA256SUMS for astrorder-model-helper was written properly for session-daemon-go.
	modelSum := sha256.Sum256(modelBytes)
	wantSums := hex.EncodeToString(modelSum[:]) + "  astrorder-model-helper"
	sumsRaw, err := os.ReadFile(filepath.Join(stateDir, "helpers", "linux-amd64", "SHA256SUMS"))
	if err != nil || strings.TrimSpace(string(sumsRaw)) != wantSums {
		t.Fatalf("unexpected SHA256SUMS: err=%v got=%q want=%q", err, string(sumsRaw), wantSums)
	}

	// Verify path traversal archive is rejected.
	badArchive, _ := buildTestTarGz(t, map[string][]byte{"../evil": []byte("nope")})
	badPath := filepath.Join(t.TempDir(), "bad.tar.gz")
	if err := os.WriteFile(badPath, badArchive, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractAllowedHelperArchive(badPath, t.TempDir()); err == nil {
		t.Fatal("expected traversal archive to be rejected")
	}
}

func TestEnsureBastionPuttyDownloadsOnDemandAndVerifiesPEAndSHA256(t *testing.T) {
	fakePE := append([]byte{'M', 'Z'}, bytes.Repeat([]byte{0x90}, 128)...)
	sum := sha256.Sum256(fakePE)
	peSHA := hex.EncodeToString(sum[:])

	var hits atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.1.14/release-manifest.json":
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.1.14",
				Tag:     "v0.1.14",
				Components: map[string]ComponentAsset{
					"bastion-putty-windows-amd64": {
						Filename: "astrorder-bastion-putty-windows-amd64.exe",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.1.14/astrorder-bastion-putty-windows-amd64.exe",
						SHA256:   peSHA,
						Size:     int64(len(fakePE)),
						Kind:     "binary",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.1.14/astrorder-bastion-putty-windows-amd64.exe":
			hits.Add(1)
			_, _ = w.Write(fakePE)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	stateDir := t.TempDir()
	svc := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.14",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})

	dest := filepath.Join(stateDir, "data", "bastion-ssh", "bin", "putty.exe")
	got, err := svc.EnsureBastionPutty(context.Background(), dest)
	if err != nil {
		t.Fatalf("EnsureBastionPutty failed: %v", err)
	}
	if got != dest {
		t.Fatalf("got path %q, want %q", got, dest)
	}
	if raw, err := os.ReadFile(dest); err != nil || !bytes.Equal(raw, fakePE) {
		t.Fatalf("downloaded putty.exe mismatch: err=%v len=%d", err, len(raw))
	}
	// Second call hits local cache.
	if _, err := svc.EnsureBastionPutty(context.Background(), dest); err != nil {
		t.Fatalf("cached EnsureBastionPutty failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 download hit, got %d", hits.Load())
	}

	// Non-Windows host rejects Windows putty.exe download.
	macSvc := NewService(Options{
		StateDir:       t.TempDir(),
		HTTPClient:     server.Client(),
		CurrentVersion: "0.1.14",
		TargetOS:       "darwin",
		TargetArch:     "arm64",
	})
	if _, err := macSvc.EnsureBastionPutty(context.Background(), ""); err == nil {
		t.Fatal("expected darwin EnsureBastionPutty to fail")
	}
}

func TestEnsureBastionPuttySkipsRedownloadAcrossVersionsWhenSHA256Unchanged(t *testing.T) {
	peV1 := append([]byte{'M', 'Z'}, bytes.Repeat([]byte{0x90}, 128)...)
	sumV1 := sha256.Sum256(peV1)
	shaV1 := hex.EncodeToString(sumV1[:])

	peV2 := append([]byte{'M', 'Z'}, bytes.Repeat([]byte{0xCC}, 160)...)
	sumV2 := sha256.Sum256(peV2)
	shaV2 := hex.EncodeToString(sumV2[:])

	var manifestHits atomic.Int32
	var downloadHits atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.2.3/release-manifest.json":
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.2.3",
				Tag:     "v0.2.3",
				Components: map[string]ComponentAsset{
					"bastion-putty-windows-amd64": {
						Filename: "astrorder-bastion-putty-windows-amd64.exe",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.3/astrorder-bastion-putty-windows-amd64.exe",
						SHA256:   shaV1,
						Size:     int64(len(peV1)),
						Kind:     "binary",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.2.4/release-manifest.json":
			// v0.2.4 reuses the unchanged v0.2.3 bastion-putty asset URL + SHA-256.
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.2.4",
				Tag:     "v0.2.4",
				Components: map[string]ComponentAsset{
					"bastion-putty-windows-amd64": {
						Filename: "astrorder-bastion-putty-windows-amd64.exe",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.3/astrorder-bastion-putty-windows-amd64.exe",
						SHA256:   shaV1,
						Size:     int64(len(peV1)),
						Kind:     "binary",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.2.5/release-manifest.json":
			manifestHits.Add(1)
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: "0.2.5",
				Tag:     "v0.2.5",
				Components: map[string]ComponentAsset{
					"bastion-putty-windows-amd64": {
						Filename: "astrorder-bastion-putty-windows-amd64.exe",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.5/astrorder-bastion-putty-windows-amd64.exe",
						SHA256:   shaV2,
						Size:     int64(len(peV2)),
						Kind:     "binary",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.2.3/astrorder-bastion-putty-windows-amd64.exe":
			downloadHits.Add(1)
			_, _ = w.Write(peV1)
		case "/glwlg/astrorder/releases/download/v0.2.5/astrorder-bastion-putty-windows-amd64.exe":
			downloadHits.Add(1)
			_, _ = w.Write(peV2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	stateDir := t.TempDir()
	dest := filepath.Join(stateDir, "data", "bastion-ssh", "bin", "putty.exe")

	// 1. Initial download on v0.2.3.
	svc23 := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.2.3",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})
	if _, err := svc23.EnsureBastionPutty(context.Background(), dest); err != nil {
		t.Fatalf("v0.2.3 EnsureBastionPutty failed: %v", err)
	}
	if downloadHits.Load() != 1 || manifestHits.Load() != 1 {
		t.Fatalf("after v0.2.3: downloads=%d manifests=%d, want 1/1", downloadHits.Load(), manifestHits.Load())
	}

	// 2. App upgrades to v0.2.4 where putty SHA-256 is unchanged: checks manifest once, downloads 0 times.
	svc24 := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.2.4",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})
	if _, err := svc24.EnsureBastionPutty(context.Background(), dest); err != nil {
		t.Fatalf("v0.2.4 EnsureBastionPutty failed: %v", err)
	}
	if downloadHits.Load() != 1 || manifestHits.Load() != 2 {
		t.Fatalf("after v0.2.4: downloads=%d manifests=%d, want 1/2", downloadHits.Load(), manifestHits.Load())
	}
	// Repeat call on v0.2.4 hits version marker fast path with zero HTTP requests.
	if _, err := svc24.EnsureBastionPutty(context.Background(), dest); err != nil {
		t.Fatalf("v0.2.4 cached EnsureBastionPutty failed: %v", err)
	}
	if downloadHits.Load() != 1 || manifestHits.Load() != 2 {
		t.Fatalf("after v0.2.4 repeat: downloads=%d manifests=%d, want 1/2", downloadHits.Load(), manifestHits.Load())
	}

	// 3. App upgrades to v0.2.5 where putty SHA-256 actually changed: downloads new binary.
	svc25 := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.2.5",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})
	if _, err := svc25.EnsureBastionPutty(context.Background(), dest); err != nil {
		t.Fatalf("v0.2.5 EnsureBastionPutty failed: %v", err)
	}
	if downloadHits.Load() != 2 || manifestHits.Load() != 3 {
		t.Fatalf("after v0.2.5: downloads=%d manifests=%d, want 2/3", downloadHits.Load(), manifestHits.Load())
	}
	if raw, err := os.ReadFile(dest); err != nil || !bytes.Equal(raw, peV2) {
		t.Fatalf("expected updated peV2 bytes on disk: err=%v len=%d", err, len(raw))
	}
}

func TestEnsureHelperBinarySkipsRedownloadAcrossVersionsWhenSHA256Unchanged(t *testing.T) {
	archiveBytes, archiveSHA := buildTestTarGz(t, map[string][]byte{
		"astrorder-helper":       []byte("#!/bin/sh\necho helper\n"),
		"astrorder-model-helper": []byte("#!/bin/sh\necho model\n"),
		"astrorder-agent":        []byte("#!/bin/sh\necho agent\n"),
	})

	var manifestHits atomic.Int32
	var archiveHits atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/glwlg/astrorder/releases/download/v0.2.3/release-manifest.json",
			"/glwlg/astrorder/releases/download/v0.2.4/release-manifest.json":
			manifestHits.Add(1)
			ver := "0.2.3"
			tag := "v0.2.3"
			if strings.Contains(r.URL.Path, "v0.2.4") {
				ver = "0.2.4"
				tag = "v0.2.4"
			}
			_ = json.NewEncoder(w).Encode(ReleaseManifest{
				Version: ver,
				Tag:     tag,
				Components: map[string]ComponentAsset{
					"helpers-linux-amd64": {
						Filename: "astrorder-helpers-linux-amd64.tar.gz",
						URL:      server.URL + "/glwlg/astrorder/releases/download/v0.2.3/astrorder-helpers-linux-amd64.tar.gz",
						SHA256:   archiveSHA,
						Size:     int64(len(archiveBytes)),
						Kind:     "helpers-tar-gz",
					},
				},
			})
		case "/glwlg/astrorder/releases/download/v0.2.3/astrorder-helpers-linux-amd64.tar.gz":
			archiveHits.Add(1)
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("ASTRORDER_UPDATE_WEB_BASE", server.URL)
	stateDir := t.TempDir()

	svc23 := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.2.3",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})
	if _, err := svc23.EnsureHelperBinary(context.Background(), "linux-amd64", "astrorder-helper"); err != nil {
		t.Fatalf("v0.2.3 EnsureHelperBinary failed: %v", err)
	}
	if archiveHits.Load() != 1 || manifestHits.Load() != 1 {
		t.Fatalf("after v0.2.3: archive=%d manifest=%d, want 1/1", archiveHits.Load(), manifestHits.Load())
	}

	svc24 := NewService(Options{
		StateDir:       stateDir,
		HTTPClient:     server.Client(),
		CurrentVersion: "0.2.4",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})
	if _, err := svc24.EnsureHelperBinary(context.Background(), "linux-amd64", "astrorder-agent"); err != nil {
		t.Fatalf("v0.2.4 EnsureHelperBinary failed: %v", err)
	}
	if archiveHits.Load() != 1 || manifestHits.Load() != 2 {
		t.Fatalf("after v0.2.4: archive=%d manifest=%d, want 1/2", archiveHits.Load(), manifestHits.Load())
	}
	// Repeat call on v0.2.4 uses refreshed .release-version without HTTP traffic.
	if _, err := svc24.EnsureHelperBinary(context.Background(), "linux-amd64", "astrorder-model-helper"); err != nil {
		t.Fatalf("v0.2.4 repeat EnsureHelperBinary failed: %v", err)
	}
	if archiveHits.Load() != 1 || manifestHits.Load() != 2 {
		t.Fatalf("after v0.2.4 repeat: archive=%d manifest=%d, want 1/2", archiveHits.Load(), manifestHits.Load())
	}
}
