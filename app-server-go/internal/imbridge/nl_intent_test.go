package imbridge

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

func TestNaturalLanguageCommandRouterReadOnlyAndApprovalGuard(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "imbridge_nl.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		msg, _ := body.State["message"].(string)

		choice := "chat_passthrough"
		conf := 0.92
		switch msg {
		case "看看现在有哪些待审批":
			choice = "list_approvals"
		case "帮我把那个审批通过了吧":
			choice = "confirm_or_reject_approval"
		case "帮我查一下当前绑定状态":
			choice = "check_status"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"intent": map[string]any{"choice": choice, "confidence": conf},
			},
		})
	}))
	t.Cleanup(srv.Close)

	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-im",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}

	submitCalls := 0
	svc := NewService(Options{
		Store: st,
		SessionSubmit: func(_ context.Context, _ map[string]any) (map[string]any, error) {
			submitCalls++
			return map[string]any{"ok": true}, nil
		},
	})
	svc.bindings = map[string]ChatBinding{
		targetKey("telegram", "chat-nl-1"): {
			Channel:    "telegram",
			TargetID:   "chat-nl-1",
			SessionKey: "codex-1::sess-1",
		},
	}

	inMsg := InboundMessage{
		Channel:  "telegram",
		TargetID: "chat-nl-1",
	}

	// 1. Read-only NL command -> handled immediately
	if !svc.tryNaturalLanguageCommand(ctx, inMsg, "看看现在有哪些待审批") {
		t.Fatalf("expected '看看现在有哪些待审批' to be handled as list_approvals")
	}
	if !svc.tryNaturalLanguageCommand(ctx, inMsg, "帮我查一下当前绑定状态") {
		t.Fatalf("expected '帮我查一下当前绑定状态' to be handled as check_status")
	}

	// 2a. With NO pending approvals -> approval NL intent passes through instead of hijacking chat!
	if svc.tryNaturalLanguageCommand(ctx, inMsg, "帮我把那个审批通过了吧") {
		t.Fatalf("expected approval NL intent to pass through when no pending approvals exist")
	}

	// 2b. With a real pending approval -> MUST show numbered confirmation list and NEVER auto-execute!
	if _, err := st.AppendEvent(ctx, store.Event{
		ID:        "evt-appr-nl-1",
		Type:      "approval.upsert",
		AgentID:   "codex-1",
		SessionID: "sess-1",
		Data: map[string]any{
			"id":         "appr-1",
			"agent_id":   "codex-1",
			"session_id": "sess-1",
			"state":      "pending",
			"title":      "执行数据库迁移",
		},
	}); err != nil {
		t.Fatalf("AppendEvent approval: %v", err)
	}
	if !svc.tryNaturalLanguageCommand(ctx, inMsg, "帮我把那个审批通过了吧") {
		t.Fatalf("expected approval NL intent to intercept with confirmation list when approval is pending")
	}
	if submitCalls != 0 {
		t.Fatalf("expected 0 automatic approval mutations, got %d", submitCalls)
	}
	// Verify logged outbound prompt asks user to confirm by number (never blind execution)
	svc.mu.Lock()
	logs := append([]MessageLogEntry(nil), svc.logs...)
	svc.mu.Unlock()
	foundGuardHint := false
	for _, entry := range logs {
		if strings.Contains(entry.Summary, "/approve") || strings.Contains(entry.Summary, "防误操作") || strings.Contains(entry.Summary, "编号") || strings.Contains(entry.Summary, "审批") {
			foundGuardHint = true
			break
		}
	}
	if !foundGuardHint {
		t.Fatalf("expected guard hint in outbound logs, got %+v", logs)
	}

	// 3. Normal coding/chat prompt -> passes through (returns false)
	if svc.tryNaturalLanguageCommand(ctx, inMsg, "帮我修一下登录页的表单校验问题") {
		t.Fatalf("expected normal coding prompt to pass through to bound session")
	}
}
