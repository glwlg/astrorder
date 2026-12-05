package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestStaticHandlerStudioRobotsCachedPrefetchAndFallback(t *testing.T) {
	staticRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticRoot, "index.html"), []byte("<!doctype html><html><body>app</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	defaultDir := filepath.Join(staticRoot, "studio-robots", "default")
	if err := os.MkdirAll(defaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	defaultWorking := []byte("RIFF-default-working")
	if err := os.WriteFile(filepath.Join(defaultDir, "working.webp"), defaultWorking, 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := t.TempDir()
	cachedCodexPath := filepath.Join(cacheDir, "codex", "working.webp")
	var cachedReady atomic.Bool
	var prefetchCalls atomic.Int32

	handler := newStaticHandler(staticRoot)
	if handler == nil {
		t.Fatal("newStaticHandler returned nil")
	}
	handler.resolveStudioRobot = func(kind, filename string) string {
		if cachedReady.Load() && kind == "codex" && filename == "working.webp" {
			return cachedCodexPath
		}
		return ""
	}
	handler.prefetchStudioRobots = func(_ context.Context) {
		prefetchCalls.Add(1)
	}

	// 1. Bundled default serves directly with 0 prefetch calls.
	rec := httptest.NewRecorder()
	if !handler.Serve(rec, httptest.NewRequest(http.MethodGet, "/studio-robots/default/working.webp", nil)) {
		t.Fatal("expected bundled default sprite to be handled")
	}
	if rec.Code != http.StatusOK || rec.Body.String() != string(defaultWorking) {
		t.Fatalf("bundled default response = %d %q", rec.Code, rec.Body.String())
	}
	if prefetchCalls.Load() != 0 {
		t.Fatalf("expected 0 prefetch calls for bundled default, got %d", prefetchCalls.Load())
	}

	// 2. Uncached non-default triggers background prefetch and returns default fallback with no-store.
	rec = httptest.NewRecorder()
	if !handler.Serve(rec, httptest.NewRequest(http.MethodGet, "/studio-robots/codex/working.webp", nil)) {
		t.Fatal("expected uncached codex sprite to be handled")
	}
	if rec.Code != http.StatusOK || rec.Body.String() != string(defaultWorking) {
		t.Fatalf("fallback response = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("fallback Cache-Control = %q, want no-store", got)
	}
	if prefetchCalls.Load() != 1 {
		t.Fatalf("expected 1 prefetch call, got %d", prefetchCalls.Load())
	}

	// 3. Once cached on disk, serves the cached sprite directly with long cache TTL.
	cachedCodex := []byte("RIFF-cached-codex-working")
	if err := os.MkdirAll(filepath.Dir(cachedCodexPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachedCodexPath, cachedCodex, 0o644); err != nil {
		t.Fatal(err)
	}
	cachedReady.Store(true)

	rec = httptest.NewRecorder()
	if !handler.Serve(rec, httptest.NewRequest(http.MethodGet, "/studio-robots/codex/working.webp", nil)) {
		t.Fatal("expected cached codex sprite to be handled")
	}
	if rec.Code != http.StatusOK || rec.Body.String() != string(cachedCodex) {
		t.Fatalf("cached response = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=604800" {
		t.Fatalf("cached Cache-Control = %q, want public, max-age=604800", got)
	}
	if prefetchCalls.Load() != 1 {
		t.Fatalf("expected no extra prefetch on cache hit, got %d", prefetchCalls.Load())
	}

	// 4. Malformed or non-webp requests under /studio-robots/ return 404 (never index.html).
	for _, bad := range []string{"/studio-robots/codex/working.png", "/studio-robots/a/b/c.webp", "/studio-robots/BAD/working.webp"} {
		rec = httptest.NewRecorder()
		if !handler.Serve(rec, httptest.NewRequest(http.MethodGet, bad, nil)) {
			t.Fatalf("expected %s to be handled as 404", bad)
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404 (body=%q)", bad, rec.Code, rec.Body.String())
		}
	}
}
