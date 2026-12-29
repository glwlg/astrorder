package state

import (
	"encoding/json"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
)

func mustMarshalEventData(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal event data: %v", err)
	}
	return raw
}

func TestSessionActivityTimePrefersLatestMessageAndIgnoresAttachUpsert(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	recentAt := now.Add(-10 * time.Minute).Format(time.RFC3339)
	oldAt := now.Add(-72 * time.Hour).Format(time.RFC3339)
	oldMsgAt := now.Add(-72*time.Hour - 5*time.Minute).Format(time.RFC3339)

	st := NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Sessions: []api.Session{
			{
				ID:        "s-recent",
				AgentID:   "ag-agy",
				Title:     "Recent Session",
				Status:    "idle",
				UpdatedAt: recentAt,
			},
			{
				ID:        "s-old",
				AgentID:   "ag-agy",
				Title:     "Old Session",
				Status:    "idle",
				UpdatedAt: oldAt,
			},
		},
	})

	// Clicking/opening the older session without sending any message.
	st.SetActiveSession("ag-agy", "s-old")

	// Even if a legacy daemon/server broadcasts an idle->idle session.upsert with updated_at=now
	// upon attach, the active idle session's timestamp must NOT jump to "刚刚".
	st.ApplyEvent(api.EventEnvelope{
		Type:      "session.upsert",
		AgentID:   "ag-agy",
		SessionID: "s-old",
		Data: mustMarshalEventData(t, api.Session{
			ID:           "s-old",
			AgentID:      "ag-agy",
			Title:        "Old Session",
			Status:       "idle",
			ControlState: "owned",
			UpdatedAt:    now.Format(time.RFC3339),
		}),
	})

	list := st.FilteredSessions(now)
	if len(list) != 2 || list[0].ID != "s-recent" || list[1].ID != "s-old" {
		t.Fatalf("attach upsert reordered sessions: got [%s, %s]", list[0].ID, list[1].ID)
	}
	st.Read(func(s *State) {
		got := s.SessionActivityTime(s.Sessions[api.ScopeKey("ag-agy", "s-old")])
		if CompareSessionTime(got, oldAt) != 0 {
			t.Fatalf("after attach upsert, SessionActivityTime = %q, want %q", got, oldAt)
		}
	})

	// Loading message history pins displayed time to the latest real message timestamp,
	// even if the session row's UpdatedAt had previously been inflated to now.
	st.Update(func(s *State) {
		sess := s.Sessions[api.ScopeKey("ag-agy", "s-old")]
		sess.UpdatedAt = now.Format(time.RFC3339)
		s.Sessions[api.ScopeKey("ag-agy", "s-old")] = sess
	})
	st.SetMessages("ag-agy", "s-old", []api.Message{
		{ID: "m1", AgentID: "ag-agy", SessionID: "s-old", Role: "user", Text: "hi", CreatedAt: now.Add(-73 * time.Hour).Format(time.RFC3339)},
		{ID: "m2", AgentID: "ag-agy", SessionID: "s-old", Role: "assistant", Text: "hello", CreatedAt: oldMsgAt},
	}, "")

	st.Read(func(s *State) {
		got := s.SessionActivityTime(s.Sessions[api.ScopeKey("ag-agy", "s-old")])
		if CompareSessionTime(got, oldMsgAt) != 0 {
			t.Fatalf("after SetMessages, SessionActivityTime = %q, want %q", got, oldMsgAt)
		}
	})

	list = st.FilteredSessions(now)
	if len(list) != 2 || list[0].ID != "s-recent" || list[1].ID != "s-old" {
		t.Fatalf("expected s-recent before s-old after SetMessages, got [%s, %s]", list[0].ID, list[1].ID)
	}

	// Filter24h must also honor latest message time (excluding 3-day-old s-old).
	st.Update(func(s *State) {
		s.Sidebar.Filter = Filter24h
	})
	list24h := st.FilteredSessions(now)
	if len(list24h) != 1 || list24h[0].ID != "s-recent" {
		t.Fatalf("Filter24h = %+v, want only s-recent", list24h)
	}
}

func TestSessionActivityTimeFallbacksAndEpochPlaceholders(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	updatedAt := now.Add(-2 * time.Hour).Format(time.RFC3339)
	createdAt := now.Add(-5 * time.Hour).Format(time.RFC3339)

	st := NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Sessions: []api.Session{
			{ID: "s-empty", AgentID: "ag-1", Status: "idle", UpdatedAt: updatedAt, CreatedAt: createdAt},
			{ID: "s-created-only", AgentID: "ag-1", Status: "idle", CreatedAt: createdAt},
			{ID: "s-epoch-msg", AgentID: "ag-1", Status: "idle", UpdatedAt: updatedAt},
			{ID: "s-sqlite-fmt", AgentID: "ag-1", Status: "idle", UpdatedAt: "2026-12-28 08:00:00"},
		},
	})

	// Empty session and epoch-placeholder messages must fall back cleanly.
	st.SetMessages("ag-1", "s-empty", nil, "")
	st.SetMessages("ag-1", "s-epoch-msg", []api.Message{
		{ID: "m0", Role: "assistant", Text: "legacy", CreatedAt: "1970-01-01T00:00:00Z"},
	}, "")

	st.Read(func(s *State) {
		if got := s.SessionActivityTime(s.Sessions[api.ScopeKey("ag-1", "s-empty")]); got != updatedAt {
			t.Fatalf("empty session fallback = %q, want %q", got, updatedAt)
		}
		if got := s.SessionActivityTime(s.Sessions[api.ScopeKey("ag-1", "s-created-only")]); got != createdAt {
			t.Fatalf("created-only fallback = %q, want %q", got, createdAt)
		}
		if got := s.SessionActivityTime(s.Sessions[api.ScopeKey("ag-1", "s-epoch-msg")]); got != updatedAt {
			t.Fatalf("epoch-placeholder message should be ignored, got %q, want %q", got, updatedAt)
		}
		if ts, ok := ParseSessionTime("2026-12-28 08:00:00"); !ok || ts.Year() != 2026 || ts.Day() != 28 {
			t.Fatalf("SQLite timestamp did not parse cleanly: ts=%v ok=%v", ts, ok)
		}
		if _, ok := ParseSessionTime("1970-01-01T00:00:00Z"); ok {
			t.Fatal("epoch placeholder 1970-01-01T00:00:00Z should be rejected")
		}
	})
}

func TestSessionActivityTimeAdvancesOnRealNewMessageAndTurn(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	recentAt := now.Add(-10 * time.Minute).Format(time.RFC3339)
	oldAt := now.Add(-48 * time.Hour).Format(time.RFC3339)

	st := NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Sessions: []api.Session{
			{ID: "s-recent", AgentID: "ag-agy", Title: "Recent", Status: "idle", UpdatedAt: recentAt},
			{ID: "s-old", AgentID: "ag-agy", Title: "Old", Status: "idle", UpdatedAt: oldAt},
			{ID: "s-bg", AgentID: "ag-agy", Title: "Background", Status: "idle", UpdatedAt: oldAt},
		},
	})
	st.SetActiveSession("ag-agy", "s-old")
	st.SetMessages("ag-agy", "s-old", []api.Message{
		{ID: "m-old", Role: "assistant", Text: "old reply", CreatedAt: oldAt},
	}, "")
	st.SetMessages("ag-agy", "s-bg", []api.Message{
		{ID: "m-bg-old", Role: "assistant", Text: "bg old", CreatedAt: oldAt},
	}, "")

	// 1. Live new message advances s-old to the top.
	newMsgAt := now.Format(time.RFC3339)
	st.ApplyEvent(api.EventEnvelope{
		Type:      "message.upsert",
		AgentID:   "ag-agy",
		SessionID: "s-old",
		Data: mustMarshalEventData(t, api.Message{
			ID:        "m-new",
			AgentID:   "ag-agy",
			SessionID: "s-old",
			Role:      "user",
			Text:      "follow up question",
			CreatedAt: newMsgAt,
		}),
	})

	list := st.FilteredSessions(now)
	if len(list) != 3 || list[0].ID != "s-old" {
		t.Fatalf("after real new message, expected s-old at top, got %+v", list)
	}
	st.Read(func(s *State) {
		got := s.SessionActivityTime(s.Sessions[api.ScopeKey("ag-agy", "s-old")])
		if CompareSessionTime(got, newMsgAt) != 0 {
			t.Fatalf("after live message, SessionActivityTime = %q, want %q", got, newMsgAt)
		}
	})

	// 2. Background session advancing externally via session.upsert surfaces cleanly.
	bgNewAt := now.Add(time.Minute).Format(time.RFC3339)
	st.ApplyEvent(api.EventEnvelope{
		Type:      "session.upsert",
		AgentID:   "ag-agy",
		SessionID: "s-bg",
		Data: mustMarshalEventData(t, api.Session{
			ID:        "s-bg",
			AgentID:   "ag-agy",
			Title:     "Background",
			Status:    "idle",
			UpdatedAt: bgNewAt,
		}),
	})
	list = st.FilteredSessions(now.Add(time.Minute))
	if len(list) != 3 || list[0].ID != "s-bg" {
		t.Fatalf("after background external update, expected s-bg at top, got [%s, %s, %s]", list[0].ID, list[1].ID, list[2].ID)
	}

	// 3. Active turn transition (idle -> running) on active session advances activity time.
	turnAt := now.Add(2 * time.Minute).Format(time.RFC3339)
	st.ApplyEvent(api.EventEnvelope{
		Type:      "session.upsert",
		AgentID:   "ag-agy",
		SessionID: "s-old",
		Data: mustMarshalEventData(t, api.Session{
			ID:        "s-old",
			AgentID:   "ag-agy",
			Title:     "Old",
			Status:    "running",
			UpdatedAt: turnAt,
		}),
	})
	list = st.FilteredSessions(now.Add(2 * time.Minute))
	if len(list) != 3 || list[0].ID != "s-old" {
		t.Fatalf("after active running turn, expected s-old at top, got [%s, %s, %s]", list[0].ID, list[1].ID, list[2].ID)
	}
}
