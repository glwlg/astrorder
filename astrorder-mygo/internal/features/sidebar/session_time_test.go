package sidebar_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/sidebar"
	"astrorder.dev/mygo/internal/state"
)

func TestSidebarOpeningOldSessionShowsLatestMessageTimeAndPreservesOrder(t *testing.T) {
	ui.TakeTurn(t)
	now := fixedNow
	recentAt := now.Add(-5 * time.Minute).Format(time.RFC3339)
	oldAt := now.Add(-72 * time.Hour).Format(time.RFC3339)

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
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
				Title:        "最新会话",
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
				Title:        "三天前历史会话",
				ProjectID:    "proj-1",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				ConnectionID: "local",
				Status:       "idle",
				UpdatedAt:    oldAt,
			},
		}
		s.ActiveSessionKey = api.ScopeKey("ag-agy", "s-recent")
	})

	// Simulate clicking the older session, receiving an attach session.upsert with now,
	// and loading its 3-day-old message history.
	st.SetActiveSession("ag-agy", "s-old")
	attachData, _ := json.Marshal(api.Session{
		ID:           "s-old",
		AgentID:      "ag-agy",
		Title:        "三天前历史会话",
		ProjectID:    "proj-1",
		ProjectName:  "Astrorder Core",
		Workspace:    "/work/astrorder",
		ConnectionID: "local",
		Status:       "idle",
		ControlState: "owned",
		UpdatedAt:    now.Format(time.RFC3339),
	})
	st.ApplyEvent(api.EventEnvelope{
		Type:      "session.upsert",
		AgentID:   "ag-agy",
		SessionID: "s-old",
		Data:      attachData,
	})
	st.SetMessages("ag-agy", "s-old", []api.Message{
		{ID: "m-1", AgentID: "ag-agy", SessionID: "s-old", Role: "user", Text: "三天前的问题", CreatedAt: now.Add(-73 * time.Hour).Format(time.RFC3339)},
		{ID: "m-2", AgentID: "ag-agy", SessionID: "s-old", Role: "assistant", Text: "三天前的回答", CreatedAt: oldAt},
	}, "")

	rail := sidebar.NewNavRail(st, nil, sidebar.Callbacks{})
	sb := sidebar.NewSidebar(st, nil, sidebar.Callbacks{})
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 640, 680, ui.TesterOptions{Now: now})
	t.Cleanup(tt.Close)

	if tt.HasText("刚刚") {
		t.Fatalf("opening older session must NOT display '刚刚'; rendered texts=%v", tt.Texts())
	}
	if !tt.HasText("3天前") || !tt.HasText("5分钟前") {
		t.Fatalf("expected '3天前' and '5分钟前' in sidebar; got %v", tt.Texts())
	}
	indexOf := func(items []string, needle string) int {
		for i, s := range items {
			if s == needle {
				return i
			}
		}
		return -1
	}
	texts := tt.Texts()
	recentIdx := indexOf(texts, "最新会话")
	oldIdx := indexOf(texts, "三天前历史会话")
	if recentIdx < 0 || oldIdx < 0 {
		t.Fatalf("expected both sessions rendered; texts=%v", texts)
	}
	if recentIdx >= oldIdx {
		t.Fatalf("older session jumped above recent session: recentIdx=%d oldIdx=%d texts=%v", recentIdx, oldIdx, texts)
	}

	// Sending/receiving a real new message MUST refresh time to "刚刚" and sort s-old to the top.
	msgData, _ := json.Marshal(api.Message{
		ID:        "m-new",
		AgentID:   "ag-agy",
		SessionID: "s-old",
		Role:      "user",
		Text:      "新的追问",
		CreatedAt: now.Format(time.RFC3339),
	})
	st.ApplyEvent(api.EventEnvelope{
		Type:      "message.upsert",
		AgentID:   "ag-agy",
		SessionID: "s-old",
		Data:      msgData,
	})
	tt.Frame()

	if !tt.HasText("刚刚") {
		t.Fatalf("after real new message, expected '刚刚' in sidebar; got %v", tt.Texts())
	}
	texts = tt.Texts()
	recentIdx = indexOf(texts, "最新会话")
	oldIdx = indexOf(texts, "三天前历史会话")
	if recentIdx < 0 || oldIdx < 0 {
		t.Fatalf("expected both sessions after live message; texts=%v", texts)
	}
	if oldIdx >= recentIdx {
		t.Fatalf("after real new message, expected s-old above s-recent: oldIdx=%d recentIdx=%d texts=%v", oldIdx, recentIdx, texts)
	}
}
