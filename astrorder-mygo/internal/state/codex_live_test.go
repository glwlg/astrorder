package state

import (
	"encoding/json"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
)

func TestTransientLiveEventsWithCollidingIDsAreNotDropped(t *testing.T) {
	store := NewStore()
	now := time.Now().UTC().Format(time.RFC3339)
	store.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "codex-1", Kind: "codex", Name: "Codex"}},
		Sessions: []api.Session{{ID: "s1", AgentID: "codex-1", Title: "你好", Status: "running", UpdatedAt: now}},
	})
	store.SetActiveSession("codex-1", "s1")

	// Simulate an older Windows app-server emitting two rapid Cursor==0 deltas with identical UnixNano IDs.
	d1 := api.EventEnvelope{
		ID: "live-m1-12345", Cursor: 0, Type: "message.delta", AgentID: "codex-1", SessionID: "s1",
		Data: json.RawMessage(`{"id":"m1","session_id":"s1","agent_id":"codex-1","role":"assistant","kind":"message","text":"你好，"}`),
	}
	d2 := api.EventEnvelope{
		ID: "live-m1-12345", Cursor: 0, Type: "message.delta", AgentID: "codex-1", SessionID: "s1",
		Data: json.RawMessage(`{"id":"m1","session_id":"s1","agent_id":"codex-1","role":"assistant","kind":"message","text":"世界"}`),
	}
	if !store.ApplyEvent(d1) {
		t.Fatal("first transient delta must apply")
	}
	if !store.ApplyEvent(d2) {
		t.Fatal("second transient delta with same coarse clock ID must NOT be dropped")
	}

	store.Read(func(st *State) {
		key := api.ScopeKey("codex-1", "s1")
		if len(st.Messages[key]) != 1 || st.Messages[key][0].Text != "你好，世界" {
			t.Fatalf("expected concatenated live text, got %+v", st.Messages[key])
		}
	})
}

func TestCodexLiveToolStreamPreservesStdoutAndIsNotClobberedByTaskUpsert(t *testing.T) {
	store := NewStore()
	now := time.Now().UTC().Format(time.RFC3339)
	store.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "codex-1", Kind: "codex", Name: "Codex"}},
		Sessions: []api.Session{{ID: "s1", AgentID: "codex-1", Title: "你好", Status: "running", UpdatedAt: now}},
	})
	store.SetActiveSession("codex-1", "s1")

	store.ApplyEvent(api.EventEnvelope{
		ID: "live-t1-1", Cursor: 0, Type: "message.upsert", AgentID: "codex-1", SessionID: "s1",
		Data: json.RawMessage(`{"id":"cmd-1","session_id":"s1","agent_id":"codex-1","role":"tool","kind":"tool","tool":{"name":"commandExecution","arguments":{"command":"echo ok"},"status":"running"}}`),
	})
	store.ApplyEvent(api.EventEnvelope{
		ID: "live-t1-2", Cursor: 0, Type: "message.delta", AgentID: "codex-1", SessionID: "s1",
		Data: json.RawMessage(`{"id":"cmd-1","session_id":"s1","agent_id":"codex-1","role":"tool","kind":"tool","text":"ok\n"}`),
	})
	// Empty-text completion upsert must preserve streamed stdout.
	store.ApplyEvent(api.EventEnvelope{
		ID: "live-t1-3", Cursor: 0, Type: "message.upsert", AgentID: "codex-1", SessionID: "s1",
		Data: json.RawMessage(`{"id":"cmd-1","session_id":"s1","agent_id":"codex-1","role":"tool","kind":"tool","completed_at":"2026-12-30T00:00:05Z","tool":{"name":"commandExecution","arguments":{"command":"echo ok"},"status":"completed","exit_code":0}}`),
	})
	// Bare task.upsert with same ID must merge conservatively rather than erasing Detail/ToolPayload.
	store.ApplyEvent(api.EventEnvelope{
		ID: "task-cmd-1", Cursor: 55, Type: "task.upsert", AgentID: "codex-1", SessionID: "s1",
		Data: json.RawMessage(`{"id":"cmd-1","session_id":"s1","agent_id":"codex-1","kind":"tool","title":"commandExecution","command":"echo ok","status":"completed"}`),
	})

	store.Read(func(st *State) {
		key := api.ScopeKey("codex-1", "s1")
		if len(st.Messages[key]) != 1 {
			t.Fatalf("expected 1 tool message, got %+v", st.Messages[key])
		}
		if st.Messages[key][0].Text != "ok\n" {
			t.Fatalf("streamed tool stdout lost: %q", st.Messages[key][0].Text)
		}
		if len(st.ProcessSteps[key]) != 1 {
			t.Fatalf("expected 1 merged process step, got %+v", st.ProcessSteps[key])
		}
		step := st.ProcessSteps[key][0]
		if step.Detail != "ok" || step.Command != "echo ok" || step.Status != "completed" || step.ToolName != "commandExecution" {
			t.Fatalf("process step clobbered by task.upsert: %+v", step)
		}
	})
}

func TestSetMessagesPreservesFreshOptimisticUserBubble(t *testing.T) {
	store := NewStore()
	now := time.Now().UTC().Format(time.RFC3339)
	key := api.ScopeKey("codex-1", "s1")
	store.Update(func(st *State) {
		st.Messages[key] = []api.Message{
			{ID: "optimistic-c1", AgentID: "codex-1", SessionID: "s1", Role: "user", Kind: "message", Text: "帮我加到定时任务里", CommandID: "c1", CreatedAt: now},
		}
	})

	// Background ListMessages returns history before the new user message has landed in native history.
	store.SetMessages("codex-1", "s1", []api.Message{
		{ID: "m-old", AgentID: "codex-1", SessionID: "s1", Role: "assistant", Kind: "message", Text: "旧回复", CreatedAt: now},
	}, "")

	store.Read(func(st *State) {
		if len(st.Messages[key]) != 2 || st.Messages[key][1].ID != "optimistic-c1" {
			t.Fatalf("expected fresh optimistic user bubble preserved, got %+v", st.Messages[key])
		}
	})

	// Once native transcript includes the user message, optimistic bubble is no longer duplicated.
	store.SetMessages("codex-1", "s1", []api.Message{
		{ID: "m-old", AgentID: "codex-1", SessionID: "s1", Role: "assistant", Kind: "message", Text: "旧回复", CreatedAt: now},
		{ID: "m-real", AgentID: "codex-1", SessionID: "s1", Role: "user", Kind: "message", Text: "帮我加到定时任务里", CreatedAt: now},
	}, "")
	store.Read(func(st *State) {
		if len(st.Messages[key]) != 2 || st.Messages[key][1].ID != "m-real" {
			t.Fatalf("expected optimistic user bubble reconciled once real message landed, got %+v", st.Messages[key])
		}
	})
}

func TestSessionUpsertDecodesSQLiteIntBooleansAndTransitionsHermesToIdle(t *testing.T) {
	store := NewStore()
	aid := "ssh-hermes-1"
	sid := "local-43f69030"
	key := api.ScopeKey(aid, sid)
	store.Update(func(st *State) {
		st.ActiveSessionKey = key
		st.Sessions[key] = api.Session{
			ID:                    sid,
			AgentID:               aid,
			Title:                 "优化",
			Workspace:             "/work/astrorder",
			Status:                "running",
			WorktreeBranch:        "feat/perf",
			WorktreeRootWorkspace: "/work/astrorder",
			WorktreeManaged:       true,
			Tags:                  []string{"重点"},
			UpdatedAt:             "2026-12-30T03:25:50.802Z",
		}
		st.StreamingMessageIDs[key] = map[string]bool{"hermes-stream-1": true}
	})

	// Exact shape emitted by older SQLite SELECT * FROM sessions events (ephemeral=0 int, handoff_context_consumed=1 int).
	changed := store.ApplyEvent(api.EventEnvelope{
		ID:        "sess-hermes-idle-1",
		Cursor:    3689028,
		Type:      "session.upsert",
		AgentID:   aid,
		SessionID: sid,
		Data: json.RawMessage(`{
			"id":"local-43f69030",
			"agent_id":"ssh-hermes-1",
			"title":"优化",
			"workspace":"/work/astrorder",
			"status":"idle",
			"archived":false,
			"archived_at":null,
			"ephemeral":0,
			"handoff_context_consumed":1,
			"row_id":3415,
			"updated_at":"2026-12-30T03:26:00.888Z"
		}`),
	})
	if !changed {
		t.Fatal("expected session.upsert with SQLite int ephemeral=0 to be applied, not silently dropped")
	}

	store.Read(func(st *State) {
		sess := st.Sessions[key]
		if sess.Status != "idle" {
			t.Fatalf("expected Hermes session transitioned to idle, got %q", sess.Status)
		}
		if sess.Ephemeral {
			t.Fatal("expected ephemeral=0 decoded as false")
		}
		if len(st.StreamingMessageIDs[key]) != 0 {
			t.Fatalf("expected StreamingMessageIDs cleared on idle, got %+v", st.StreamingMessageIDs[key])
		}
		if sess.WorktreeBranch != "feat/perf" || !sess.WorktreeManaged {
			t.Fatalf("expected worktree metadata preserved across raw session.upsert, got branch=%q managed=%v", sess.WorktreeBranch, sess.WorktreeManaged)
		}
		if len(sess.Tags) != 1 || sess.Tags[0] != "重点" {
			t.Fatalf("expected tags preserved across raw session.upsert, got %+v", sess.Tags)
		}
	})

	// Resilient fallback when an unrelated optional field has unexpected JSON type (e.g. tags as object).
	changed = store.ApplyEvent(api.EventEnvelope{
		ID:        "sess-hermes-running-fallback",
		Cursor:    3689029,
		Type:      "session.upsert",
		AgentID:   aid,
		SessionID: sid,
		Data:      json.RawMessage(`{"id":"local-43f69030","agent_id":"ssh-hermes-1","status":"running","ephemeral":1,"tags":{"unexpected":true}}`),
	})
	if !changed {
		t.Fatal("expected fallback decoder to still accept core session.upsert fields")
	}
	store.Read(func(st *State) {
		if st.Sessions[key].Status != "running" || !st.Sessions[key].Ephemeral {
			t.Fatalf("expected fallback decoded status=running ephemeral=true, got %+v", st.Sessions[key])
		}
	})
}
