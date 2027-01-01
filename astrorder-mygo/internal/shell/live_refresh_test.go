package shell

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
)

func TestCodexTurnCompletedTriggersTranscriptCommandsAndUsageRefresh(t *testing.T) {
	var msgHits, cmdHits, usageHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/sessions/s-codex/messages":
			msgHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []map[string]any{
					{"id": "tool-1", "session_id": "s-codex", "agent_id": "codex-1", "role": "tool", "kind": "tool", "text": "done", "completed_at": "2026-12-30T00:00:02Z", "tool": map[string]any{"name": "commandExecution", "arguments": map[string]any{"command": "ls"}, "status": "completed"}},
					{"id": "asst-1", "session_id": "s-codex", "agent_id": "codex-1", "role": "assistant", "kind": "message", "text": "任务已完成", "completed_at": "2026-12-30T00:00:03Z"},
				},
			})
		case "/api/v1/sessions/s-codex/commands":
			cmdHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"commands": []any{}})
		case "/api/v1/sessions/s-codex/usage":
			usageHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"context_window": 258000, "last_input_tokens": 19200, "used_percentage": 7.4})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{{ID: "codex-1", Kind: "codex", Name: "Codex"}},
		Sessions: []api.Session{
			{ID: "s-codex", AgentID: "codex-1", Title: "你好", Status: "running"},
			{ID: "s-bg", AgentID: "codex-1", Title: "后台", Status: "running"},
		},
	})
	st.SetActiveSession("codex-1", "s-codex")
	st.SetMessages("codex-1", "s-bg", []api.Message{{ID: "bg-1", Role: "assistant", Text: "old"}}, "")

	client := api.NewClient(api.Config{BaseURL: srv.URL})
	wb := NewWorkbench(st, client, perf.NewCollector(32))
	defer wb.Stop()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 1. Active session receives codex.notification turn/completed -> triggers coalesced refresh.
	ev := api.EventEnvelope{
		ID:        "codex-notif-1",
		Type:      "codex.notification",
		AgentID:   "codex-1",
		SessionID: "s-codex",
		Data:      json.RawMessage(`{"frame":{"method":"turn/completed","params":{"threadId":"s-codex"}}}`),
	}
	prevStatus, newTurnID := wb.capturePreEventRefreshState(ev)
	st.ApplyEvent(ev)
	wb.handleLiveEventRefresh(ctx, ev, prevStatus, newTurnID)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var ready bool
		st.Read(func(s *state.State) {
			key := api.ScopeKey("codex-1", "s-codex")
			ready = len(s.Messages[key]) == 2 && s.UsageBySession[key].LastInputTokens == 19200
		})
		if msgHits.Load() > 0 && cmdHits.Load() > 0 && usageHits.Load() > 0 && ready {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if msgHits.Load() == 0 || cmdHits.Load() == 0 || usageHits.Load() == 0 {
		t.Fatalf("expected active turn/completed refresh (msgs=%d cmds=%d usage=%d)", msgHits.Load(), cmdHits.Load(), usageHits.Load())
	}

	st.Read(func(s *state.State) {
		key := api.ScopeKey("codex-1", "s-codex")
		if len(s.Messages[key]) != 2 {
			t.Fatalf("expected refreshed messages including tool record, got %+v", s.Messages[key])
		}
		if s.UsageBySession[key].LastInputTokens != 19200 {
			t.Fatalf("expected refreshed usage, got %+v", s.UsageBySession[key])
		}
	})

	// 2. Inactive session running -> idle invalidates MessagesLoaded without fetching active session again.
	bgEv := api.EventEnvelope{
		ID:        "sess-bg-idle",
		Cursor:    10,
		Type:      "session.upsert",
		AgentID:   "codex-1",
		SessionID: "s-bg",
		Data:      json.RawMessage(`{"id":"s-bg","agent_id":"codex-1","status":"idle"}`),
	}
	prevStatus, newTurnID = wb.capturePreEventRefreshState(bgEv)
	st.ApplyEvent(bgEv)
	wb.handleLiveEventRefresh(ctx, bgEv, prevStatus, newTurnID)

	st.Read(func(s *state.State) {
		bgKey := api.ScopeKey("codex-1", "s-bg")
		if s.MessagesLoaded[bgKey] {
			t.Fatal("expected inactive session MessagesLoaded to be invalidated on running->idle")
		}
	})
}

func TestHermesSessionUpsertWithSQLiteIntBoolTriggersLiveRefresh(t *testing.T) {
	var msgHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/sessions/s-hermes/messages":
			msgHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.Message{
					{ID: "h-final", AgentID: "hermes-1", SessionID: "s-hermes", Role: "assistant", Kind: "message", Text: "发布完成"},
				},
			})
		case "/api/v1/sessions/s-hermes/commands":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.Command{}})
		case "/api/v1/sessions/s-hermes/usage":
			_ = json.NewEncoder(w).Encode(api.SessionUsage{SessionID: "s-hermes", LastInputTokens: 424046})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	key := api.ScopeKey("hermes-1", "s-hermes")
	st.Update(func(s *state.State) {
		s.ActiveSessionKey = key
		s.Sessions[key] = api.Session{ID: "s-hermes", AgentID: "hermes-1", Title: "优化", Status: "running"}
	})

	wb := &Workbench{
		store:  st,
		client: api.NewClient(api.Config{BaseURL: srv.URL}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer wb.stopLiveRefreshTimers()

	ev := api.EventEnvelope{
		ID:        "sess-hermes-idle",
		Cursor:    42,
		Type:      "session.upsert",
		AgentID:   "hermes-1",
		SessionID: "s-hermes",
		Data:      json.RawMessage(`{"id":"s-hermes","agent_id":"hermes-1","title":"优化","status":"idle","ephemeral":0,"archived":false,"handoff_context_consumed":1}`),
	}
	prevStatus, newTurnID := wb.capturePreEventRefreshState(ev)
	st.ApplyEvent(ev)
	wb.handleLiveEventRefresh(ctx, ev, prevStatus, newTurnID)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if msgHits.Load() > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if msgHits.Load() == 0 {
		t.Fatal("expected Hermes running->idle session.upsert with ephemeral=0 to refresh messages")
	}
	st.Read(func(s *state.State) {
		if s.Sessions[key].Status != "idle" {
			t.Fatalf("expected Hermes session status idle, got %q", s.Sessions[key].Status)
		}
	})
}
