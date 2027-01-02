package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIdleReconnectAPIsAndWASMRelativeBase(t *testing.T) {
	var (
		gotPutBody map[string]any
		gotRunPost bool
		gotOrigin  string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/connections/idle-reconnect":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"settings": map[string]any{
					"enabled":      true,
					"window_start": "02:30",
					"window_end":   "05:30",
					"min_idle_min": 15,
				},
				"running":        false,
				"next_window_at": "2027-01-03T02:30:00Z",
				"busy_reason":    "会议录音进行中",
				"last_run": map[string]any{
					"trigger":     "scheduled",
					"status":      "completed",
					"message":     "已重连 2 个空闲 Agent",
					"reconnected": 2,
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/connections/idle-reconnect":
			_ = json.NewDecoder(r.Body).Decode(&gotPutBody)
			minIdle, _ := gotPutBody["min_idle_min"].(float64)
			if minIdle < 1 || minIdle > 120 {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "空闲等待时长需在 1 到 120 分钟之间"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"settings": gotPutBody,
				"running":  false,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/connections/idle-reconnect/run":
			gotRunPost = true
			gotOrigin = r.Header.Get("Origin")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"settings": map[string]any{"enabled": true, "window_start": "03:00", "window_end": "06:00", "min_idle_min": 10},
				"last_run": map[string]any{"trigger": "manual", "status": "completed", "message": "手动巡检完成"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.URL, "secret-tok", srv.Client())
	ctx := context.Background()

	st, err := c.GetIdleReconnect(ctx)
	if err != nil {
		t.Fatalf("GetIdleReconnect: %v", err)
	}
	if !st.Settings.Enabled || st.Settings.WindowStart != "02:30" || st.Settings.MinIdleMin != 15 || st.BusyReason != "会议录音进行中" {
		t.Fatalf("unexpected decoded status: %+v", st)
	}
	if st.LastRun == nil || st.LastRun.Message != "已重连 2 个空闲 Agent" {
		t.Fatalf("unexpected last_run: %+v", st.LastRun)
	}

	saved, err := c.SaveIdleReconnect(ctx, IdleReconnectSettings{
		Enabled:     true,
		WindowStart: "03:00",
		WindowEnd:   "06:00",
		MinIdleMin:  20,
	})
	if err != nil {
		t.Fatalf("SaveIdleReconnect: %v", err)
	}
	if _, hasOldKey := gotPutBody["idle_minutes"]; hasOldKey {
		t.Fatalf("PUT body must not send legacy idle_minutes key: %v", gotPutBody)
	}
	if gotPutBody["min_idle_min"] != float64(20) || saved.Settings.MinIdleMin != 20 {
		t.Fatalf("expected min_idle_min=20, got body=%v saved=%+v", gotPutBody, saved)
	}

	// Non-2xx (422) must return error rather than swallowing it.
	if _, err := c.SaveIdleReconnect(ctx, IdleReconnectSettings{
		Enabled:     true,
		WindowStart: "03:00",
		WindowEnd:   "06:00",
		MinIdleMin:  0,
	}); err == nil || !strings.Contains(err.Error(), "1 到 120") {
		t.Fatalf("expected 422 validation error, got %v", err)
	}

	runRes, err := c.RunIdleReconnect(ctx)
	if err != nil || !gotRunPost || gotOrigin == "" || runRes.LastRun == nil || runRes.LastRun.Message != "手动巡检完成" {
		t.Fatalf("RunIdleReconnect failed: err=%v post=%v origin=%q res=%+v", err, gotRunPost, gotOrigin, runRes)
	}

	// Verify idle-reconnect methods use standard c.doJSON/c.doRaw (respecting allowRelativeBaseURL in WASM
	// rather than silently returning fake success when baseURL == "").
	emptyBaseClient := NewClientWithHTTP("", "tok", &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"settings":{"enabled":true,"window_start":"03:00","window_end":"06:00","min_idle_min":10},"last_run":{"status":"completed","message":"ok"}}`,
				)),
			}, nil
		}),
	})
	if allowRelativeBaseURL {
		if _, err := emptyBaseClient.GetIdleReconnect(ctx); err != nil {
			t.Fatalf("WASM GetIdleReconnect with empty baseURL failed: %v", err)
		}
	} else {
		if _, err := emptyBaseClient.SaveIdleReconnect(ctx, IdleReconnectSettings{Enabled: true, WindowStart: "03:00", WindowEnd: "06:00", MinIdleMin: 10}); err == nil {
			t.Fatalf("desktop SaveIdleReconnect with empty baseURL should return config error, not silent success")
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWave3SettingsExtraClientContracts(t *testing.T) {
	var (
		gotDashHours string
		gotApplyBody map[string]any
		gotRemoteReq map[string]any
		gotZipBytes  string
		gotJevPath   string
		gotSyncBody  map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/telemetry/client-perf/dashboard":
			gotDashHours = r.URL.Query().Get("hours")
			_ = json.NewEncoder(w).Encode(map[string]any{"window_hours": 1})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/updates/apply":
			_ = json.NewDecoder(r.Body).Decode(&gotApplyBody)
			_ = json.NewEncoder(w).Encode(AppUpdateStatus{
				CurrentVersion: "0.2.0",
				Download:       AppUpdateDownloadState{State: "applying"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/install-remote":
			_ = json.NewDecoder(r.Body).Decode(&gotRemoteReq)
			_ = json.NewEncoder(w).Encode(map[string]any{"item": PluginSummary{ID: "ext-demo", Name: "Demo"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/install":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer f.Close()
			raw, _ := io.ReadAll(f)
			gotZipBytes = string(raw)
			_ = json.NewEncoder(w).Encode(map[string]any{"item": PluginSummary{ID: "ext-zip", Name: "ZipExt"}})
		case r.URL.Path == "/api/v1/services/jev/config":
			gotJevPath = r.Method + " " + r.URL.Path
			_ = json.NewEncoder(w).Encode(JevConfigView{Mode: "official", Configured: true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/model-sync/preview":
			_ = json.NewDecoder(r.Body).Decode(&gotSyncBody)
			_ = json.NewEncoder(w).Encode(ModelSyncPreview{ModelCount: 12, CatalogFingerprint: "abc123"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx := context.Background()

	if _, err := c.GetClientPerfDashboardWithHours(ctx, 1); err != nil || gotDashHours != "1" {
		t.Fatalf("GetClientPerfDashboardWithHours: err=%v hours=%q", err, gotDashHours)
	}
	if _, err := c.ApplyUpdate(ctx, 4321); err != nil || gotApplyBody["confirm"] != true || gotApplyBody["desktop_pid"] != float64(4321) {
		t.Fatalf("ApplyUpdate: err=%v body=%v", err, gotApplyBody)
	}
	if item, err := c.InstallExtensionFromRemote(ctx, "https://example.com/p.zip", "deadbeef", "ext-demo"); err != nil || item.ID != "ext-demo" || gotRemoteReq["plugin_id"] != "ext-demo" {
		t.Fatalf("InstallExtensionFromRemote: err=%v item=%+v req=%v", err, item, gotRemoteReq)
	}
	if item, err := c.InstallExtensionFromZipBytes(ctx, "demo.zip", []byte("PK-TEST")); err != nil || item.ID != "ext-zip" || gotZipBytes != "PK-TEST" {
		t.Fatalf("InstallExtensionFromZipBytes: err=%v item=%+v bytes=%q", err, item, gotZipBytes)
	}
	if cfg, err := c.GetJevConfig(ctx); err != nil || !cfg.Configured || gotJevPath != "GET /api/v1/services/jev/config" {
		t.Fatalf("GetJevConfig: err=%v cfg=%+v path=%q", err, cfg, gotJevPath)
	}
	if prev, err := c.PreviewModelSync(ctx, []ModelSyncSelection{{TargetID: "local", Agents: []string{"codex"}}}); err != nil || prev.ModelCount != 12 || gotSyncBody["targets"] == nil {
		t.Fatalf("PreviewModelSync: err=%v prev=%+v body=%v", err, prev, gotSyncBody)
	}
}
