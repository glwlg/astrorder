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
