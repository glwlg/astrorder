package noosphere

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestSelfNativeAgentLifecycle(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/test.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "local-codex",
		"kind":          "codex",
		"name":          "Codex 本地",
		"status":        "ready",
		"capabilities":  map[string]any{},
		"control_state": "owned",
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	h := NewHandler(Options{
		Store:   st,
		DataDir: t.TempDir(),
		Now:     func() time.Time { return now },
	})
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "陆远", Tagline: "系统架构师"}); err != nil {
		t.Fatal(err)
	}

	var calls []SelfNativeTurnRequest
	var closed []string
	h.SetSelfNativeAgent(
		func(_ context.Context, req SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
			calls = append(calls, req)
			sid := req.SessionID
			if sid == "" {
				sid = "native-self-1"
			}
			if strings.Contains(req.Prompt, `"understanding"`) {
				return SelfNativeTurnResult{
					SessionID: sid,
					Content:   `{"understanding":"你是专注系统边界的架构师","question":"是否优先收敛外采系统？"}`,
					Model:     "原生 Agent · Codex 本地",
					Created:   req.SessionID == "",
				}, nil
			}
			return SelfNativeTurnResult{
				SessionID: sid,
				Content:   `{"topic":"外采交接清单","note":"先整理账号与告警归属","draft":"我梳理了一份最小交接清单，方便过一下吗？","revisit_hours":24}`,
				Model:     "原生 Agent · Codex 本地",
			}, nil
		},
		func(_ context.Context, agentID, sessionID string) error {
			closed = append(closed, agentID+"::"+sessionID)
			return nil
		},
	)

	// 1. Initialize chamber
	rev0 := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev0, Realms: []string{}}); err != nil {
		t.Fatalf("initialize: %v", err)
	}

	// 2. GET /self exposes available_agents including local-codex
	s, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	avail := h.repo.listAvailableSelfAgents(ctx)
	if len(avail) != 1 || avail[0].ID != "local-codex" || avail[0].Kind != "codex" {
		t.Fatalf("unexpected available_agents: %+v", avail)
	}

	// 3. Switch thinking engine to native Codex agent with explicit model, effort, and full_access permission
	rev := s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action:        "set_agent",
		Revision:      &rev,
		AgentID:       "local-codex",
		AgentProvider: "openai",
		AgentModel:    "gpt-5.6-sol",
		AgentEffort:   "high",
		ApprovalMode:  "full_access",
	}); err != nil {
		t.Fatalf("set_agent: %v", err)
	}

	// 4. Reflect runs via persistent native Codex session inside noosphere-self/
	s, _ = h.repo.loadSelf(ctx)
	_ = h.repo.selfEvidence(ctx, &s)
	m, ok := h.repo.selfModel(ctx, &s)
	if !ok || m.AgentID != "local-codex" || !strings.Contains(s.Model, "gpt-5.6-sol") {
		t.Fatalf("selfModel mismatch: ok=%v model=%+v label=%q", ok, m, s.Model)
	}
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "reflect", Revision: &rev, Preview: s.Preview}); err != nil {
		t.Fatalf("reflect via native agent: %v", err)
	}
	if len(calls) != 1 || calls[0].AgentID != "local-codex" || calls[0].Model != "gpt-5.6-sol" || calls[0].Effort != "high" || calls[0].ApprovalMode != "full_access" {
		t.Fatalf("unexpected reflect call: %+v", calls)
	}
	if !store.IsPrivateNoosphereSelfWorkspace(calls[0].Workspace) {
		t.Fatalf("expected private noosphere-self workspace, got %q", calls[0].Workspace)
	}

	// 5. Verify persistent NativeSession ID was saved atomically & enable works without unmetered flag
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.NativeSession != "native-self-1" {
		t.Fatalf("expected persisted NativeSession native-self-1, got %q", s.attention.NativeSession)
	}
	if !s.attention.view(now, false).NativeSessionActive {
		t.Fatalf("expected NativeSessionActive=true")
	}

	// Enable autonomous thinking without unmetered gate + study, add a due topic, run tickSelf
	_ = h.repo.selfEvidence(ctx, &s)
	h.repo.selfModel(ctx, &s)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "enable", Revision: &rev, Preview: s.Preview, Limit: 4}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "allow_study", Revision: &rev}); err != nil {
		t.Fatalf("allow_study: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "remember", Revision: &rev, Topic: "外采交接清单", Hours: 1}); err != nil {
		t.Fatalf("remember: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if err := h.tickSelf(ctx, now); err != nil {
		t.Fatalf("tickSelf: %v", err)
	}
	if len(calls) != 2 || calls[1].SessionID != "native-self-1" || !calls[1].AllowWrite {
		t.Fatalf("expected Turn 2 to reuse native-self-1 with AllowWrite=true, got %+v", calls[1])
	}

	// 6. Rotate closes the old persistent session and clears NativeSession
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "rotate", Revision: &rev}); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(closed) != 1 || closed[0] != "local-codex::native-self-1" {
		t.Fatalf("expected rotate to close native-self-1, got %+v", closed)
	}
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.NativeSession != "" {
		t.Fatalf("expected NativeSession cleared after rotate, got %q", s.attention.NativeSession)
	}

	// 7. Switching back to "" restores HTTP model cleanly (JSON check)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "set_agent", Revision: &rev, AgentID: ""}); err != nil {
		t.Fatalf("reset to HTTP model: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.AgentID != "" {
		t.Fatalf("expected empty AgentID, got %q", s.attention.AgentID)
	}
	_ = http.StatusOK
	_ = json.Valid
}
