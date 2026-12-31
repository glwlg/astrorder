package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/gitlabci"
	"astrorder.dev/app-server/internal/store"
)

type stubNotifierAgentAPI struct {
	sent []string
}

func (s *stubNotifierAgentAPI) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (s *stubNotifierAgentAPI) Send(_ context.Context, sessionKey, text string) error {
	s.sent = append(s.sent, sessionKey+"::"+text)
	return nil
}

var _ gitlabci.SessionNotifier = (*stubNotifierAgentAPI)(nil)

func TestHTTPAPIIntegrationWiringDigestGitLabTelemetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rootDir := t.TempDir()
	dataDir := filepath.Join(rootDir, "data")
	logsDir := filepath.Join(rootDir, "logs")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	appLogPath := filepath.Join(logsDir, "app.log")
	if err := os.WriteFile(appLogPath, []byte(""), 0o644); err != nil {
		t.Fatalf("write app.log: %v", err)
	}

	dbPath := filepath.Join(dataDir, "astrorder.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := st.SetPreference(ctx, store.PrefPluginsEnabled, map[string]any{
		PluginDigest:       true,
		"gitlab-ci-viewer": true,
	}, true); err != nil {
		t.Fatalf("enable opt-in plugins: %v", err)
	}

	stubAgent := &stubNotifierAgentAPI{}
	handler, err := NewHandlerChecked(Options{
		Context: ctx,
		Config: config.Config{
			Listen:           "127.0.0.1:0",
			DatabasePath:     dbPath,
			BrowserSecret:    "wire-test-secret",
			DefaultWorkspace: rootDir,
		},
		Store:    st,
		AgentAPI: stubAgent,
	})
	if err != nil {
		t.Fatalf("NewHandlerChecked: %v", err)
	}

	// 1. GitLab watch endpoint is wired and reachable with browser auth.
	watchReq := httptest.NewRequest(http.MethodGet, "/api/v1/gitlab/watch", nil)
	watchReq.Header.Set("Authorization", "Bearer wire-test-secret")
	watchRec := httptest.NewRecorder()
	handler.ServeHTTP(watchRec, watchReq)
	if watchRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/gitlab/watch status=%d body=%s", watchRec.Code, watchRec.Body.String())
	}
	var watchResp struct {
		MaxConcurrent int `json:"max_concurrent"`
	}
	if err := json.Unmarshal(watchRec.Body.Bytes(), &watchResp); err != nil {
		t.Fatalf("decode watch response: %v", err)
	}
	if watchResp.MaxConcurrent <= 0 {
		t.Fatalf("expected positive max_concurrent from wired gitlab watch handler, got %d", watchResp.MaxConcurrent)
	}

	// 2. Digest handler is wired with resolver (collect returns valid JSON with 200).
	digestReq := httptest.NewRequest(http.MethodPost, "/api/v1/digest/collect", strings.NewReader(`{"projects":[]}`))
	digestReq.Header.Set("Authorization", "Bearer wire-test-secret")
	digestReq.Header.Set("Content-Type", "application/json")
	digestRec := httptest.NewRecorder()
	handler.ServeHTTP(digestRec, digestReq)
	if digestRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/digest/collect status=%d body=%s", digestRec.Code, digestRec.Body.String())
	}

	// 3. Telemetry dashboard route auto-discovers ../logs/app.log relative to data/telemetry.
	dashReq := httptest.NewRequest(http.MethodGet, "/api/v1/telemetry/client-perf/dashboard?hours=24", nil)
	dashReq.Header.Set("Authorization", "Bearer wire-test-secret")
	dashRec := httptest.NewRecorder()
	handler.ServeHTTP(dashRec, dashReq)
	if dashRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/telemetry/client-perf/dashboard status=%d body=%s", dashRec.Code, dashRec.Body.String())
	}
	var dashResp struct {
		API struct {
			AppLogAvailable bool `json:"app_log_available"`
		} `json:"api"`
	}
	if err := json.Unmarshal(dashRec.Body.Bytes(), &dashResp); err != nil {
		t.Fatalf("decode dashboard response: %v", err)
	}
	if !dashResp.API.AppLogAvailable {
		t.Fatalf("expected telemetry dashboard to auto-discover %s, body=%s", appLogPath, dashRec.Body.String())
	}
}
