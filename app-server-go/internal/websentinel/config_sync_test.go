package websentinel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSyncedConfigBridgeAuthSanitizePersistAndConflict(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	svc := NewService(Options{Store: st})

	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken failed: %v", err)
	}

	// 1. Disallowed origin -> 403; bad token -> 401
	reqForbidden := httptest.NewRequest(http.MethodGet, BridgePrefix+"/config", nil)
	reqForbidden.Header.Set("Origin", "https://evil.example")
	reqForbidden.Header.Set("X-Web-Sentinel-Token", token)
	rec := httptest.NewRecorder()
	svc.ServeBridge(rec, reqForbidden)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}

	reqUnauth := httptest.NewRequest(http.MethodGet, BridgePrefix+"/config", nil)
	reqUnauth.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqUnauth.Header.Set("X-Web-Sentinel-Token", "wsnt_wrong")
	rec = httptest.NewRecorder()
	svc.ServeBridge(rec, reqUnauth)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// 2. Empty initial state -> exists=false
	reqGet := httptest.NewRequest(http.MethodGet, BridgePrefix+"/config", nil)
	reqGet.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqGet.Header.Set("X-Web-Sentinel-Token", token)
	rec = httptest.NewRecorder()
	svc.ServeBridge(rec, reqGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var getResp struct {
		OK     bool          `json:"ok"`
		Exists bool          `json:"exists"`
		Config *SyncedConfig `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("decode getResp: %v", err)
	}
	if !getResp.OK || getResp.Exists || getResp.Config != nil {
		t.Fatalf("expected empty config, got %+v", getResp)
	}

	// 3. Invalid rules JSON (object instead of array) -> 400
	badBody := []byte(`{"base_revision":0,"settings":{},"rules":{"bad":1},"scrape_tasks":[]}`)
	reqBad := httptest.NewRequest(http.MethodPost, BridgePrefix+"/config", bytes.NewReader(badBody))
	reqBad.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqBad.Header.Set("X-Web-Sentinel-Token", token)
	rec = httptest.NewRecorder()
	svc.ServeBridge(rec, reqBad)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-array rules, got %d", rec.Code)
	}

	// 4. Save valid config including forbidden pairing fields -> stripped & persisted as rev 1
	saveReq := map[string]any{
		"base_revision": 0,
		"settings": map[string]any{
			"serverUrl":             "http://127.0.0.1:30001",
			"pairingToken":          "wsnt_should_not_persist",
			"pairing_token":         "wsnt_snake",
			"quietHoursEnabled":     true,
			"quietStart":            "23:00",
			"quietEnd":              "07:30",
			"workdaysOnly":          true,
			"globalRedactPatterns":  []string{"secret=\\S+"},
			"defaultClipSessionKey": "codex::s1",
		},
		"rules": []map[string]any{
			{"id": "r1", "name": "OA审批", "enabled": true, "customFutureField": "kept"},
		},
		"scrape_tasks": []map[string]any{
			{"id": "t1", "name": "比价采集", "maxPages": 5},
		},
	}
	bodyBytes, _ := json.Marshal(saveReq)
	reqPost := httptest.NewRequest(http.MethodPost, BridgePrefix+"/config", bytes.NewReader(bodyBytes))
	reqPost.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqPost.Header.Set("X-Web-Sentinel-Token", token)
	rec = httptest.NewRecorder()
	svc.ServeBridge(rec, reqPost)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on save, got %d: %s", rec.Code, rec.Body.String())
	}
	var postResp struct {
		OK     bool          `json:"ok"`
		Config *SyncedConfig `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &postResp); err != nil {
		t.Fatalf("decode postResp: %v", err)
	}
	if !postResp.OK || postResp.Config == nil || postResp.Config.Revision != 1 {
		t.Fatalf("expected revision 1, got %+v", postResp)
	}
	for _, forbidden := range []string{"serverUrl", "pairingToken", "pairing_token", "server_url"} {
		if _, exists := postResp.Config.Settings[forbidden]; exists {
			t.Fatalf("pairing field %q leaked into synced settings", forbidden)
		}
	}
	if postResp.Config.Settings["quietStart"] != "23:00" {
		t.Fatalf("expected quietStart=23:00, got %v", postResp.Config.Settings["quietStart"])
	}

	// 5. Stale base_revision (e.g. fresh browser with 0) -> 409 conflict returning latest rev 1
	staleBody := []byte(`{"base_revision":0,"settings":{},"rules":[],"scrape_tasks":[]}`)
	reqStale := httptest.NewRequest(http.MethodPost, BridgePrefix+"/config", bytes.NewReader(staleBody))
	reqStale.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqStale.Header.Set("X-Web-Sentinel-Token", token)
	rec = httptest.NewRecorder()
	svc.ServeBridge(rec, reqStale)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 conflict, got %d: %s", rec.Code, rec.Body.String())
	}
	var conflictResp struct {
		Conflict bool          `json:"conflict"`
		Config   *SyncedConfig `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &conflictResp); err != nil {
		t.Fatalf("decode conflictResp: %v", err)
	}
	if !conflictResp.Conflict || conflictResp.Config == nil || conflictResp.Config.Revision != 1 {
		t.Fatalf("expected conflict payload with rev 1, got %+v", conflictResp)
	}

	// 6. Reload fresh Service from same SQLite store -> config & opaque fields survive restart
	svcReloaded := NewService(Options{Store: st})
	loaded := svcReloaded.GetSyncedConfig(ctx)
	if loaded == nil || loaded.Revision != 1 {
		t.Fatalf("expected persisted revision 1 after reload, got %+v", loaded)
	}
	if !bytes.Contains(loaded.Rules, []byte(`"customFutureField":"kept"`)) {
		t.Fatalf("expected opaque rule fields preserved, got %s", string(loaded.Rules))
	}
	if !bytes.Contains(loaded.ScrapeTasks, []byte(`"id":"t1"`)) {
		t.Fatalf("expected scrape_tasks preserved, got %s", string(loaded.ScrapeTasks))
	}

	// 7. Extension UI endpoint GET /api/v1/ext/web-sentinel/config works
	reqExt := httptest.NewRequest(http.MethodGet, "/api/v1/ext/web-sentinel/config", nil)
	rec = httptest.NewRecorder()
	svcReloaded.ServeExtension(rec, reqExt, "/config")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ext GET /config, got %d", rec.Code)
	}

	// 8. Force overwrite bumps revision to 2
	forceBody := []byte(`{"base_revision":0,"force":true,"settings":{"workdaysOnly":false},"rules":[],"scrape_tasks":[]}`)
	reqForce := httptest.NewRequest(http.MethodPost, BridgePrefix+"/config", bytes.NewReader(forceBody))
	reqForce.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqForce.Header.Set("X-Web-Sentinel-Token", token)
	rec = httptest.NewRecorder()
	svcReloaded.ServeBridge(rec, reqForce)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on force save, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := svcReloaded.GetSyncedConfig(ctx); got == nil || got.Revision != 2 {
		t.Fatalf("expected revision 2 after force save, got %+v", got)
	}
}
