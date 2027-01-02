package agentapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/application"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/store"
)

func TestTelemetryHTTPInvokeJsonNumber(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "agent-http",
		"kind":          "codex",
		"name":          "HTTP Agent",
		"status":        "ready",
		"connection_id": "local",
		"profile_name":  "default",
	}); err != nil {
		t.Fatal(err)
	}
	for _, sid := range []string{"session-1", "session-clamp", "session-clamp-zero"} {
		if _, err := st.UpsertSession(ctx, map[string]any{
			"id":         sid,
			"agent_id":   "agent-http",
			"title":      sid,
			"workspace":  t.TempDir(),
			"status":     "idle",
			"updated_at": "2026-10-20T00:00:00Z",
		}); err != nil {
			t.Fatal(err)
		}
	}

	h, err := NewHandler(Options{
		Store:      st,
		Authorizer: auth.New(config.Config{BrowserSecret: "fixture", ConnectorSecret: "connector-fixture"}, nil),
		Publisher:  application.NewEventHub(st),
	})
	if err != nil {
		t.Fatal(err)
	}

	call := func(body string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/agent/invoke", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer connector-fixture")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var result map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatalf("json unmarshal failed: %v, raw: %s", err, w.Body.String())
		}
		return w.Code, result
	}

	callerJSON := func(sid string) string {
		return `"caller":{"agent_id":"agent-http","connection_id":"local","profile_name":"default","runtime":"codex","session_id":"` + sid + `"}`
	}

	// 0. Omitting caller as PrincipalConnector must be rejected (D4-01).
	status, noCallerRes := call(`{"capability":"swarm.telemetry.report","input":{"key":"agent-http::session-1","progress":100}}`)
	if status != http.StatusBadRequest {
		t.Fatalf("expected 400 when omitting caller for swarm.telemetry.report, got %d: %+v", status, noCallerRes)
	}

	// 1. Report telemetry with integer 100 in JSON payload (decoded via decodeAgent UseNumber() as json.Number)
	status, result := call(`{"capability":"swarm.telemetry.report","input":{` + callerJSON("session-1") + `,"key":"agent-http::session-1","progress":100,"phase":"executing","status":"ok","summary":"testing 100"}}`)
	if status != 200 {
		t.Fatalf("expected status 200, got %d: %+v", status, result)
	}
	rep, ok := result["report"].(map[string]any)
	if !ok {
		t.Fatalf("expected report in invoke result: %+v", result)
	}
	// Verify progress is 100, not 0
	if rep["progress"] != float64(100) && rep["progress"] != 100 {
		t.Fatalf("expected report progress to be 100, got %v (%T)", rep["progress"], rep["progress"])
	}

	// 2. Read back via swarm.telemetry.get
	status, getResult := call(`{"capability":"swarm.telemetry.get","input":{` + callerJSON("session-1") + `,"key":"agent-http::session-1"}}`)
	if status != 200 {
		t.Fatalf("expected status 200 for get, got %d: %+v", status, getResult)
	}
	getRep, ok := getResult["report"].(map[string]any)
	if !ok {
		t.Fatalf("expected report in get result: %+v", getResult)
	}
	if getRep["progress"] != float64(100) && getRep["progress"] != 100 {
		t.Fatalf("expected get progress to be 100, got %v (%T)", getRep["progress"], getRep["progress"])
	}

	// 3. Test clamp > 100 (e.g. 150) -> clamps to 100
	status, clampResult := call(`{"capability":"swarm.telemetry.report","input":{` + callerJSON("session-clamp") + `,"key":"agent-http::session-clamp","progress":150}}`)
	if status != 200 {
		t.Fatalf("expected status 200, got %d: %+v", status, clampResult)
	}
	clampRep := clampResult["report"].(map[string]any)
	if clampRep["progress"] != float64(100) && clampRep["progress"] != 100 {
		t.Fatalf("expected clamp progress to be 100, got %v", clampRep["progress"])
	}

	// 4. Test clamp < 0 (e.g. -20) -> clamps to 0
	status, clampZeroResult := call(`{"capability":"swarm.telemetry.report","input":{` + callerJSON("session-clamp-zero") + `,"key":"agent-http::session-clamp-zero","progress":-20}}`)
	if status != 200 {
		t.Fatalf("expected status 200, got %d: %+v", status, clampZeroResult)
	}
	clampZeroRep := clampZeroResult["report"].(map[string]any)
	if clampZeroRep["progress"] != float64(0) && clampZeroRep["progress"] != 0 {
		t.Fatalf("expected clamp progress to be 0, got %v", clampZeroRep["progress"])
	}
}
