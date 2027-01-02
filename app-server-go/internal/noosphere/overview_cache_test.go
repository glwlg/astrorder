package noosphere

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestOverviewCacheETagAndWriteInvalidation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "noosphere.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})

	// 1. Cold overview populates cache and returns ETag.
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, BasePath+"/overview", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("first overview status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	etag1 := rec1.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("expected ETag header on overview response")
	}

	// 2. Conditional GET with matching ETag returns 304 Not Modified.
	req2 := httptest.NewRequest(http.MethodGet, BasePath+"/overview", nil)
	req2.Header.Set("If-None-Match", etag1)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified on matching ETag, got %d", rec2.Code)
	}

	// 3. Mutating request immediately invalidates cached overview.
	putBody := []byte(`{"owner_name":"SpeedTester"}`)
	recPut := httptest.NewRecorder()
	h.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, BasePath+"/identity", bytes.NewReader(putBody)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("identity update failed: %d %s", recPut.Code, recPut.Body.String())
	}

	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, BasePath+"/overview", nil))
	if rec3.Code != http.StatusOK {
		t.Fatalf("post-write overview failed: %d", rec3.Code)
	}
	if !bytes.Contains(rec3.Body.Bytes(), []byte("SpeedTester")) {
		t.Fatalf("expected invalidated overview to reflect SpeedTester, got %s", rec3.Body.String())
	}
	if rec3.Header().Get("ETag") == etag1 {
		t.Fatal("expected new ETag after mutation")
	}
}
