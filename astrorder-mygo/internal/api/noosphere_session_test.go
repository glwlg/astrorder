package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResolveNoosphereChatSessionIgnoresCodingProjectLiveSessions(t *testing.T) {
	realms := []NoosphereRealm{
		{ID: "realm_work", Slug: "work", Name: "工作", ManagedWorkspace: "/home/luwei/.astrorder/noosphere-realms/work"},
		{ID: "realm_invest", Slug: "invest", Name: "个人投资", ManagedWorkspace: "/home/luwei/.astrorder/noosphere-realms/invest"},
		{ID: "realm_life", Slug: "life", Name: "生活", ManagedWorkspace: "/home/luwei/.astrorder/noosphere-realms/life"},
	}

	sessions := []Session{
		// Ordinary coding project session — much newer, running in OpsCore!
		{
			ID:          "s-opscore-bugfix",
			AgentID:     "agy-1",
			Title:       "bugfix",
			ProjectName: "OpsCore",
			Workspace:   "/home/luwei/workspace/OpsCore",
			Status:      "running",
			UpdatedAt:   "2026-12-29T09:30:00Z",
		},
		// Actual bound work-realm Noosphere session (older than OpsCore bugfix!)
		{
			ID:          "s-work-steward",
			AgentID:     "agy-1",
			Title:       "工作域识海会话",
			ProjectName: "识海 · 工作",
			Workspace:   "/home/luwei/.astrorder/noosphere-realms/work",
			Status:      "idle",
			UpdatedAt:   "2026-12-29T08:00:00Z",
		},
		// Another managed life-realm session
		{
			ID:          "s-life-managed",
			AgentID:     "agy-1",
			Title:       "周末出行安排",
			ProjectName: "识海 · 生活",
			Workspace:   "/home/luwei/.astrorder/noosphere-realms/life",
			Status:      "idle",
			UpdatedAt:   "2026-12-28T20:00:00Z",
		},
	}

	cs := &ConciergeLiveState{
		BoundMode:         true,
		ActiveRealmID:     "realm_work",
		StewardSessionKey: "agy-1::s-work-steward",
		RealmSessionKeys: map[string]string{
			"realm_work": "agy-1::s-work-steward",
		},
		RealmSessionTitles: map[string]string{
			"realm_work": "工作域识海会话",
		},
	}

	// 1. Work realm MUST resolve to s-work-steward, NEVER OpsCore bugfix!
	gotWork := ResolveNoosphereChatSession(sessions, realms, cs, "realm_work")
	if gotWork == nil || gotWork.ID != "s-work-steward" {
		t.Fatalf("expected realm_work -> s-work-steward, got %+v", gotWork)
	}

	// 2. Life realm has no explicit realm_session_keys entry, resolves via managed workspace!
	gotLife := ResolveNoosphereChatSession(sessions, realms, cs, "realm_life")
	if gotLife == nil || gotLife.ID != "s-life-managed" {
		t.Fatalf("expected realm_life -> s-life-managed, got %+v", gotLife)
	}

	// 3. Invest realm has NO bound session and NO managed session -> MUST return nil (never leak OpsCore or work!)
	gotInvest := ResolveNoosphereChatSession(sessions, realms, cs, "realm_invest")
	if gotInvest != nil {
		t.Fatalf("expected realm_invest -> nil, got %+v", gotInvest)
	}

	// 4. "全部" (realmID == "") resolves to the latest Noosphere session (s-work-steward), NEVER OpsCore!
	gotAll := ResolveNoosphereChatSession(sessions, realms, cs, "")
	if gotAll == nil || gotAll.ID != "s-work-steward" {
		t.Fatalf("expected panoramic -> s-work-steward, got %+v", gotAll)
	}

	// 5. Realm indicator dots accurately reflect bound/managed sessions only!
	if !ResolveNoosphereRealmHasSession(sessions, realms, cs, "realm_work") {
		t.Fatalf("expected realm_work has session")
	}
	if !ResolveNoosphereRealmHasSession(sessions, realms, cs, "realm_life") {
		t.Fatalf("expected realm_life has session")
	}
	if ResolveNoosphereRealmHasSession(sessions, realms, cs, "realm_invest") {
		t.Fatalf("expected realm_invest has NO session")
	}
}

func TestLookupNoosphereChatSessionPrefersConciergeOverOverviewLiveSessions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(ConciergeLiveState{
				BoundMode:         true,
				ActiveRealmID:     "realm_work",
				StewardSessionKey: "agy-1::s-steward-real",
				RealmSessionKeys: map[string]string{
					"realm_work": "agy-1::s-steward-real",
				},
				RealmSessionTitles: map[string]string{
					"realm_work": "我的工作识海主会话",
				},
			})
		case "/api/v1/noosphere/overview":
			// Backend overview.live_sessions returns ordinary OpsCore coding sessions mounted into realm_work!
			_ = json.NewEncoder(w).Encode(NoosphereOverview{
				OK:            true,
				ActiveRealmID: "realm_work",
				Realms: []NoosphereRealm{
					{ID: "realm_work", Slug: "work", Name: "工作", ManagedWorkspace: "/home/luwei/.astrorder/noosphere-realms/work"},
				},
				LiveSessions: []NoosphereLiveSessionLink{
					{AgentID: "agy-1", SessionID: "s-opscore-bugfix", RealmID: "realm_work", ProjectName: "OpsCore", Title: "bugfix"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	// Even when s-steward-real is NOT yet in the local sessions slice while OpsCore IS in sessions,
	// LookupNoosphereChatSession MUST return s-steward-real (from concierge/state), NEVER s-opscore-bugfix!
	sessions := []Session{
		{ID: "s-opscore-bugfix", AgentID: "agy-1", Title: "bugfix", Workspace: "/ws/OpsCore", UpdatedAt: "2026-12-29T09:30:00Z"},
	}

	got, cs, realms, err := client.LookupNoosphereChatSessionWithState(context.Background(), sessions, "realm_work")
	if err != nil {
		t.Fatalf("LookupNoosphereChatSessionWithState error: %v", err)
	}
	if cs == nil || cs.RealmSessionKeys["realm_work"] != "agy-1::s-steward-real" {
		t.Fatalf("expected hydrated ConciergeLiveState, got %+v", cs)
	}
	if len(realms) != 1 || realms[0].ID != "realm_work" {
		t.Fatalf("expected realms hydrated, got %+v", realms)
	}
	if got == nil || got.AgentID != "agy-1" || got.ID != "s-steward-real" {
		t.Fatalf("expected authoritative concierge binding (agy-1, s-steward-real), got %+v", got)
	}
}
