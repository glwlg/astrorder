package noosphere

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestOverviewAndSayDoGapSWRCacheAndInvalidation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "noosphere-swr.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})

	// 1. Cold overview populates cache + returns ETag.
	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/noosphere/overview", nil)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK || rec1.Header().Get("ETag") == "" {
		t.Fatalf("overview cold=%d etag=%q", rec1.Code, rec1.Header().Get("ETag"))
	}
	etag1 := rec1.Header().Get("ETag")

	// 2. Force entry into stale-while-revalidate window and verify immediate 304 / stale serve.
	h.overviewMu.Lock()
	for k, v := range h.overviewCache {
		v.freshUntil = time.Now().Add(-time.Second)
		v.staleUntil = time.Now().Add(time.Minute)
		h.overviewCache[k] = v
	}
	h.overviewMu.Unlock()

	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/noosphere/overview", nil)
	req2.Header.Set("If-None-Match", etag1)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("expected 304 during SWR window, got %d", rec2.Code)
	}

	// 3. Cold say-do-gap populates SWR cache and serves ETag 304 on repeat.
	sdReq1 := httptest.NewRequest(http.MethodGet, "/api/v1/noosphere/say-do-gap?days=14", nil)
	sdRec1 := httptest.NewRecorder()
	h.ServeHTTP(sdRec1, sdReq1)
	if sdRec1.Code != http.StatusOK || sdRec1.Header().Get("ETag") == "" {
		t.Fatalf("say-do-gap cold=%d etag=%q body=%s", sdRec1.Code, sdRec1.Header().Get("ETag"), sdRec1.Body.String())
	}
	sdReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/noosphere/say-do-gap?days=14", nil)
	sdReq2.Header.Set("If-None-Match", sdRec1.Header().Get("ETag"))
	sdRec2 := httptest.NewRecorder()
	h.ServeHTTP(sdRec2, sdReq2)
	if sdRec2.Code != http.StatusNotModified {
		t.Fatalf("expected 304 for cached say-do-gap, got %d", sdRec2.Code)
	}

	// 4. Invalidation clears both caches and bumps epochs.
	h.invalidateOverviewCache()
	h.overviewMu.Lock()
	ovLen := len(h.overviewCache)
	h.overviewMu.Unlock()
	h.sayDoMu.Lock()
	sdLen := len(h.sayDoCache)
	h.sayDoMu.Unlock()
	if ovLen != 0 || sdLen != 0 {
		t.Fatalf("expected both caches empty after invalidation, got overview=%d sayDo=%d", ovLen, sdLen)
	}
}
