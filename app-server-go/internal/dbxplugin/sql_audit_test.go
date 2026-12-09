package dbxplugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

func TestAuditSQLWithDecisionModelFailClosedAndSemanticEscalation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dbx_audit.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()

	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sqlText, _ := body.State["sql"].(string)

		choice := "safe_readonly"
		if strings.Contains(sqlText, "pg_terminate_backend") || strings.Contains(sqlText, "SELECT * FROM orders") {
			choice = "require_confirmation"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"sql_risk": map[string]any{"choice": choice, "confidence": 0.94},
			},
		})
	}))
	t.Cleanup(srv.Close)

	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-dbx",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}

	// 1. Fail-closed invariant: static destructive SQL is NEVER downgraded (and doesn't waste a Decision Model call)
	delBase := ClassifySQL("DELETE FROM users")
	delAudited := AuditSQLWithDecisionModel(ctx, st, nil, "DELETE FROM users", delBase, true, "prod_db")
	if delAudited.ReadOnlyAllowed || delAudited.RiskLevel != RiskDestructive || calls != 0 {
		t.Fatalf("expected fail-closed DELETE preserved with 0 decision calls, got %+v calls=%d", delAudited, calls)
	}

	// 2. Fast-path bounded query on prod -> 0ms overhead (0 Decision Model calls)
	boundedSQL := "SELECT id, status FROM orders WHERE id = 42 LIMIT 10"
	boundedBase := ClassifySQL(boundedSQL)
	boundedAudited := AuditSQLWithDecisionModel(ctx, st, nil, boundedSQL, boundedBase, true, "prod_db")
	if !boundedAudited.ReadOnlyAllowed || calls != 0 {
		t.Fatalf("expected fast-path bounded query to skip audit, got %+v calls=%d", boundedAudited, calls)
	}

	// 3. Unbounded prod full-table SELECT -> audited & escalated to require confirmation!
	unboundedSQL := "SELECT * FROM orders"
	unboundedBase := ClassifySQL(unboundedSQL)
	unboundedAudited := AuditSQLWithDecisionModel(ctx, st, nil, unboundedSQL, unboundedBase, true, "prod_db")
	if unboundedAudited.ReadOnlyAllowed || unboundedAudited.SemanticRisk != "high_risk" || !unboundedAudited.SemanticAudited {
		t.Fatalf("expected unbounded prod SELECT escalated to require confirmation, got %+v", unboundedAudited)
	}

	// 4. Side-effect admin function disguised as SELECT -> escalated even on non-prod!
	adminSQL := "SELECT pg_terminate_backend(12345)"
	adminBase := ClassifySQL(adminSQL)
	adminAudited := AuditSQLWithDecisionModel(ctx, st, nil, adminSQL, adminBase, false, "dev_db")
	if adminAudited.ReadOnlyAllowed || adminAudited.SemanticRisk != "high_risk" {
		t.Fatalf("expected pg_terminate_backend SELECT escalated to require confirmation, got %+v", adminAudited)
	}
}
