package mobile

import (
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func TestMobileDrawerUsesLatestMessageTimeAndPreservesOrder(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	recentAt := now.Add(-5 * time.Minute).Format(time.RFC3339)
	oldMsgAt := now.Add(-72 * time.Hour).Format(time.RFC3339)

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Agents = map[string]api.Agent{
			"ag-agy": {ID: "ag-agy", Kind: "antigravity", Name: "Antigravity", Status: "connected", ConnectionID: "local"},
		}
		s.Projects = []api.Project{
			{
				ID:           "proj-1",
				ProjectID:    "proj-1",
				AgentID:      "ag-agy",
				ConnectionID: "local",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				UpdatedAt:    recentAt,
			},
		}
		s.Sessions = map[string]api.Session{
			api.ScopeKey("ag-agy", "s-recent"): {
				ID:           "s-recent",
				AgentID:      "ag-agy",
				Title:        "Recent Chat",
				ProjectID:    "proj-1",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				ConnectionID: "local",
				Status:       "idle",
				UpdatedAt:    recentAt,
			},
			api.ScopeKey("ag-agy", "s-old"): {
				ID:           "s-old",
				AgentID:      "ag-agy",
				Title:        "Old Chat",
				ProjectID:    "proj-1",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				ConnectionID: "local",
				Status:       "idle",
				// Simulate previously inflated UpdatedAt while real messages are 3 days old.
				UpdatedAt: now.Format(time.RFC3339),
			},
		}
		s.ActiveSessionKey = api.ScopeKey("ag-agy", "s-old")
	})
	st.SetMessages("ag-agy", "s-old", []api.Message{
		{ID: "m-old", AgentID: "ag-agy", SessionID: "s-old", Role: "assistant", Text: "old", CreatedAt: oldMsgAt},
	}, "")

	app := NewMobileApp(st, nil, ServerConfig{ActiveURL: "http://127.0.0.1:30001"})
	snap, rows := app.getCachedDrawerData(now)

	if len(snap.Projects) != 1 || len(snap.Projects[0].Sessions) != 2 {
		t.Fatalf("expected 1 project group with 2 sessions, got %+v", snap.Projects)
	}
	if snap.Projects[0].Sessions[0].ID != "s-recent" || snap.Projects[0].Sessions[1].ID != "s-old" {
		t.Fatalf("mobile drawer order wrong: [%s, %s]", snap.Projects[0].Sessions[0].ID, snap.Projects[0].Sessions[1].ID)
	}
	var foundOld bool
	for _, r := range rows {
		if r.Session.ID == "s-old" {
			foundOld = true
			if r.RelTime != "3天前" {
				t.Fatalf("mobile drawer RelTime = %q, want '3天前'", r.RelTime)
			}
		}
	}
	if !foundOld {
		t.Fatalf("expected s-old in flattened drawer rows, got %+v", rows)
	}
	if got := mobileRelativeTime("2026-12-26 12:00:00", now); got != "3天前" {
		t.Fatalf("mobileRelativeTime(SQLite) = %q, want '3天前'", got)
	}
	if got := mobileRelativeTime("1970-01-01T00:00:00Z", now); got != "" {
		t.Fatalf("mobileRelativeTime(epoch) = %q, want empty", got)
	}
}
