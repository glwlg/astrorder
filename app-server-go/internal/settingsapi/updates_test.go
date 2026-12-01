package settingsapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/updater"
)

func TestUpdatesRoutesAuthAndValidation(t *testing.T) {
	h := newHandler(t, nil).(*handler)
	h.Authorizer = auth.New(config.Config{BrowserSecret: "fixture", Listen: "127.0.0.1:30001"}, nil)
	h.Updater = updater.NewService(updater.Options{
		StateDir:       t.TempDir(),
		RootDir:        t.TempDir(),
		Packaged:       true,
		CurrentVersion: "0.1.0",
		DefaultRepo:    "glwlg/astrorder",
		TargetOS:       "darwin",
		TargetArch:     "arm64",
	})

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/services/updates/status"},
		{http.MethodPost, "/api/v1/services/updates/check"},
		{http.MethodPost, "/api/v1/services/updates/download"},
		{http.MethodPost, "/api/v1/services/updates/apply"},
		{http.MethodPut, "/api/v1/services/updates/config"},
	} {
		if !Matches(tc.method, tc.path) {
			t.Fatalf("Matches(%s, %s) = false, want true", tc.method, tc.path)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "http://localhost:30001/api/v1/services/updates/status", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "fixture"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status code = %d body=%s", rec.Code, rec.Body.String())
	}
	var snap updater.StatusSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.CurrentVersion != "0.1.0" || snap.Platform != "darwin" || snap.Arch != "arm64" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// Mutating endpoint without Origin must be rejected (CSRF protection).
	req = httptest.NewRequest(http.MethodPost, "http://localhost:30001/api/v1/services/updates/apply", strings.NewReader(`{"confirm":true}`))
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "fixture"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST apply without Origin = %d, want 403", rec.Code)
	}

	// Apply with confirm=false must be rejected with 422.
	req = httptest.NewRequest(http.MethodPost, "http://localhost:30001/api/v1/services/updates/apply", strings.NewReader(`{"confirm":false}`))
	req.Header.Set("Origin", "http://localhost:30001")
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "fixture"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST apply confirm=false = %d, want 422", rec.Code)
	}
}
