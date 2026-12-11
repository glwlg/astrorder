package modelgateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
	_ "modernc.org/sqlite"
)

func TestHermesNativeStateDBUsageAndFallbackCacheInference(t *testing.T) {
	// 1. Seed an isolated Hermes state.db with session_model_usage (direct + gateway rows).
	hermesHome := t.TempDir()
	t.Setenv("HERMES_HOME", hermesHome)
	stateDBPath := filepath.Join(hermesHome, "state.db")
	hdb, err := sql.Open("sqlite", stateDBPath)
	if err != nil {
		t.Fatal(err)
	}
	nowSec := float64(time.Now().Unix())
	_, err = hdb.Exec(`
		CREATE TABLE sessions (
			id TEXT PRIMARY KEY,
			source TEXT NOT NULL,
			model TEXT,
			title TEXT,
			cwd TEXT,
			started_at REAL NOT NULL,
			ended_at REAL,
			last_activity_at REAL,
			input_tokens INTEGER DEFAULT 0,
			output_tokens INTEGER DEFAULT 0,
			cache_read_tokens INTEGER DEFAULT 0,
			cache_write_tokens INTEGER DEFAULT 0,
			reasoning_tokens INTEGER DEFAULT 0,
			api_call_count INTEGER DEFAULT 0,
			billing_provider TEXT,
			billing_base_url TEXT,
			estimated_cost_usd REAL,
			actual_cost_usd REAL
		);
		CREATE TABLE session_model_usage (
			session_id TEXT NOT NULL,
			model TEXT NOT NULL,
			billing_provider TEXT NOT NULL DEFAULT '',
			billing_base_url TEXT NOT NULL DEFAULT '',
			billing_mode TEXT NOT NULL DEFAULT '',
			task TEXT NOT NULL DEFAULT '',
			api_call_count INTEGER NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0,
			output_tokens INTEGER NOT NULL DEFAULT 0,
			cache_read_tokens INTEGER NOT NULL DEFAULT 0,
			cache_write_tokens INTEGER NOT NULL DEFAULT 0,
			reasoning_tokens INTEGER NOT NULL DEFAULT 0,
			estimated_cost_usd REAL NOT NULL DEFAULT 0,
			actual_cost_usd REAL NOT NULL DEFAULT 0,
			first_seen REAL,
			last_seen REAL
		);
		INSERT INTO sessions (id, source, model, title, cwd, started_at, last_activity_at, billing_provider)
		VALUES ('hermes-s1', 'cli', 'gemini-4-neon', 'bugfix', '/repo/astrorder', ?, ?, 'google-ai-ultra'),
		       ('hermes-s2', 'cli', 'gpt-5.6-sol', 'ocx-run', '/repo/astrorder', ?, ?, 'ocx');
		INSERT INTO session_model_usage
		  (session_id, model, billing_provider, task, api_call_count, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, first_seen, last_seen)
		VALUES
		  ('hermes-s1', 'gemini-4-neon', 'google-ai-ultra', '', 194, 2100000, 210000, 37650000, 40000, 110000, ?, ?),
		  ('hermes-s2', 'gpt-5.6-sol', 'ocx', '', 10, 50000, 5000, 400000, 0, 1000, ?, ?);
	`, nowSec-300, nowSec, nowSec-200, nowSec, nowSec-300, nowSec, nowSec-200, nowSec)
	if err != nil {
		t.Fatal(err)
	}
	_ = hdb.Close()

	// 2. Seed Astrorder store with:
	//    - local-hermes-default (uses native state.db above)
	//    - ssh-hermes-offline (unreachable SSH -> falls back to token_metrics with cached_tokens=0 & total_tokens=18M)
	st, err := store.Open(filepath.Join(t.TempDir(), "astrorder.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	for _, ag := range []map[string]any{
		{"id": "local-hermes-default", "kind": "hermes", "name": "Hermes", "profile_name": "default", "status": "ready"},
		{"id": "ssh-hermes-offline", "kind": "hermes", "connection_id": "offline-box", "name": "Offline · Hermes", "profile_name": "default", "status": "disconnected"},
	} {
		if _, err := st.UpsertAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}
	todayStr := time.Now().In(time.Local).Format("2006-01-02")
	if _, err := st.UpsertTokenMetric(ctx, map[string]any{
		"agent_id":      "ssh-hermes-offline",
		"session_id":    "offline-s1",
		"model":         "gemini-4-neon",
		"provider":      "hermes",
		"date":          todayStr,
		"input_tokens":  int64(300000),
		"output_tokens": int64(50000),
		"cached_tokens": int64(0),
		"total_tokens":  int64(18350000), // 18,000,000 cached tokens omitted from cached_tokens
	}); err != nil {
		t.Fatal(err)
	}

	rawHandler, err := NewHandler(Options{Store: st})
	if err != nil {
		t.Fatal(err)
	}
	h := rawHandler.(*Handler)

	// Case A: source=sessions on local -> reads native state.db (BOTH google-ai-ultra + ocx = 40,455,000 tokens, 204 calls).
	wLocal := httptest.NewRecorder()
	h.handleGetAnalyticsUsage(wLocal, httptest.NewRequest(http.MethodGet, "/api/v1/analytics/usage?source=sessions&range=today&connection_id=local&surface=hermes", nil))
	if wLocal.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", wLocal.Code, wLocal.Body.String())
	}
	var localResp map[string]any
	if err := json.Unmarshal(wLocal.Body.Bytes(), &localResp); err != nil {
		t.Fatal(err)
	}
	sum := localResp["summary"].(map[string]any)
	// s1: 2,100,000 + 210,000 + 37,650,000 + 40,000 = 40,000,000; s2: 50,000 + 5,000 + 400,000 = 455,000
	if got := int64(sum["totalTokens"].(float64)); got != 40455000 {
		t.Fatalf("local totalTokens=%d, want 40455000; body=%s", got, wLocal.Body.String())
	}
	if got := int64(sum["requests"].(float64)); got != 204 {
		t.Fatalf("local requests=%d, want 204", got)
	}
	if got := int64(sum["cacheReadInputTokens"].(float64)); got != 38050000 {
		t.Fatalf("local cacheRead=%d, want 38050000", got)
	}

	// Case B: source=direct on local -> excludes ocx row (only google-ai-ultra = 40,000,000 tokens, 194 calls).
	wDirect := httptest.NewRecorder()
	h.handleGetAnalyticsUsage(wDirect, httptest.NewRequest(http.MethodGet, "/api/v1/analytics/usage?source=direct&range=today&connection_id=local&surface=hermes", nil))
	if wDirect.Code != http.StatusOK {
		t.Fatalf("direct status=%d body=%s", wDirect.Code, wDirect.Body.String())
	}
	var directResp map[string]any
	_ = json.Unmarshal(wDirect.Body.Bytes(), &directResp)
	dSum := directResp["summary"].(map[string]any)
	if got := int64(dSum["totalTokens"].(float64)); got != 40000000 || int64(dSum["requests"].(float64)) != 194 {
		t.Fatalf("direct expected 40000000 tokens / 194 reqs, got: %v", dSum)
	}

	// Case C: offline SSH Hermes falls back to token_metrics and infers 18M cached tokens from total_tokens.
	wOffline := httptest.NewRecorder()
	h.handleGetAnalyticsUsage(wOffline, httptest.NewRequest(http.MethodGet, "/api/v1/analytics/usage?source=sessions&range=today&connection_id=offline-box&surface=hermes", nil))
	if wOffline.Code != http.StatusOK {
		t.Fatalf("offline status=%d body=%s", wOffline.Code, wOffline.Body.String())
	}
	var offResp map[string]any
	_ = json.Unmarshal(wOffline.Body.Bytes(), &offResp)
	oSum := offResp["summary"].(map[string]any)
	if got := int64(oSum["totalTokens"].(float64)); got != 18350000 {
		t.Fatalf("offline totalTokens=%d, want 18350000; body=%s", got, wOffline.Body.String())
	}
	if got := int64(oSum["cacheReadInputTokens"].(float64)); got != 18000000 {
		t.Fatalf("offline inferred cacheRead=%d, want 18000000", got)
	}
	if got := int64(oSum["inputTokens"].(float64)); got != 300000 {
		t.Fatalf("offline uncached input=%d, want 300000", got)
	}
}
