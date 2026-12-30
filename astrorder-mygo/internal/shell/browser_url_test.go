package shell

import (
	"context"
	"testing"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
)

func TestBrowserURLRoundTripCanonicalRoutes(t *testing.T) {
	webSentinel, ok := plugins_host.LookupWebViewPluginPage("web-sentinel")
	if !ok {
		t.Fatal("missing web-sentinel plugin spec")
	}
	imBridge, ok := plugins_host.LookupWebViewPluginPage("im-bridge")
	if !ok {
		t.Fatal("missing im-bridge plugin spec")
	}
	studio, ok := plugins_host.LookupWebViewPluginPage("workspace-collab-stage")
	if !ok {
		t.Fatal("missing studio plugin spec")
	}
	colab, ok := plugins_host.LookupWebViewPluginPage("colab-compute")
	if !ok {
		t.Fatal("missing colab-compute plugin spec")
	}

	cases := []struct {
		name  string
		entry NavHistoryEntry
		url   string
	}{
		{
			name:  "root-empty-chat",
			entry: NavHistoryEntry{Route: state.RouteChat},
			url:   "/",
		},
		{
			name:  "chat-session-with-agent",
			entry: NavHistoryEntry{Route: state.RouteChat, SessionAgentID: "agy-wsl", SessionID: "sess-42"},
			url:   "/chat/sess-42?agent_id=agy-wsl",
		},
		{
			name:  "chat-session-dotted-id",
			entry: NavHistoryEntry{Route: state.RouteChat, SessionAgentID: "codex-1", SessionID: "ops.v2.run"},
			url:   "/chat/ops.v2.run?agent_id=codex-1",
		},
		{
			name:  "chat-home-default",
			entry: NavHistoryEntry{Route: state.RouteChat, ChatHomeActive: true},
			url:   "/chat/home",
		},
		{
			name:  "chat-home-realm",
			entry: NavHistoryEntry{Route: state.RouteChat, ChatHomeActive: true, RealmID: "realm-work"},
			url:   "/chat/home?realm=realm-work",
		},
		{
			name:  "noosphere-default-pulse",
			entry: NavHistoryEntry{Route: state.RouteNoosphere, SubTab: state.NoosphereTabPulse},
			url:   "/noosphere",
		},
		{
			name:  "noosphere-constellation",
			entry: NavHistoryEntry{Route: state.RouteNoosphere, SubTab: state.NoosphereTabConstellation},
			url:   "/noosphere/constellation",
		},
		{
			name:  "noosphere-codex",
			entry: NavHistoryEntry{Route: state.RouteNoosphere, SubTab: state.NoosphereTabCodex},
			url:   "/noosphere/codex",
		},
		{
			name:  "inbox",
			entry: NavHistoryEntry{Route: state.RouteInbox},
			url:   "/inbox",
		},
		{
			name:  "meetings",
			entry: NavHistoryEntry{Route: state.RouteMeetings},
			url:   "/meetings",
		},
		{
			name:  "collab-bots",
			entry: NavHistoryEntry{Route: state.RouteCollab, SubTab: state.CollabTabBots},
			url:   "/bots",
		},
		{
			name:  "collab-groups",
			entry: NavHistoryEntry{Route: state.RouteCollab, SubTab: state.CollabTabGroups},
			url:   "/groups",
		},
		{
			name:  "ops-monitor",
			entry: NavHistoryEntry{Route: state.RouteOps, SubTab: state.OpsTabMonitor},
			url:   "/monitor",
		},
		{
			name:  "ops-accounts",
			entry: NavHistoryEntry{Route: state.RouteOps, SubTab: state.OpsTabAccounts},
			url:   "/accounts",
		},
		{
			name:  "ops-analytics",
			entry: NavHistoryEntry{Route: state.RouteOps, SubTab: state.OpsTabAnalytics},
			url:   "/analytics",
		},
		{
			name:  "plugins-hub",
			entry: NavHistoryEntry{Route: state.RoutePlugins},
			url:   "/plugins",
		},
		{
			name:  "settings-default",
			entry: NavHistoryEntry{Route: state.RouteSettings, SubTab: state.SettingsTabGeneral},
			url:   "/settings",
		},
		{
			name:  "settings-redaction",
			entry: NavHistoryEntry{Route: state.RouteSettings, SubTab: state.SettingsTabRedaction},
			url:   "/settings/redaction",
		},
		{
			name:  "plugin-web-sentinel",
			entry: navEntryFromPluginSpec(webSentinel),
			url:   "/web-sentinel",
		},
		{
			name:  "plugin-im-bridge",
			entry: navEntryFromPluginSpec(imBridge),
			url:   "/im-bridge",
		},
		{
			name:  "plugin-studio",
			entry: navEntryFromPluginSpec(studio),
			url:   "/studio",
		},
		{
			name:  "plugin-colab-compute",
			entry: navEntryFromPluginSpec(colab),
			url:   "/colab-compute",
		},
		{
			name: "plugin-custom-esm",
			entry: NavHistoryEntry{
				Route:  state.RoutePluginPage,
				SubTab: "dashboard",
				PluginPage: state.ActivePluginPage{
					PluginID: "com.acme.ops",
					PageID:   "dashboard",
				},
			},
			url: "/plugins/com.acme.ops/dashboard",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			norm := normalizeNavEntry(tc.entry)
			gotURL := navEntryToBrowserURL(norm)
			if gotURL != tc.url {
				t.Fatalf("navEntryToBrowserURL(%+v) = %q, want %q", norm, gotURL, tc.url)
			}
			parsed, ok := parseBrowserURLToNavEntry(gotURL, "")
			if !ok {
				t.Fatalf("parseBrowserURLToNavEntry(%q) returned ok=false", gotURL)
			}
			if parsed != norm {
				t.Fatalf("round-trip mismatch for %q:\n got: %+v\nwant: %+v", gotURL, parsed, norm)
			}
		})
	}
}

func TestBrowserURLAliasesAndInvalidPaths(t *testing.T) {
	aliasTests := []struct {
		rawPath  string
		rawQuery string
		wantURL  string
	}{
		{"/todos", "", "/inbox"},
		{"/noosphere/pulse", "", "/noosphere"},
		{"/noosphere/self", "", "/noosphere/flow"},
		{"/sessions/s-99", "agent_id=agy", "/chat/s-99?agent_id=agy"},
		{"/settings", "tab=plugins", "/settings/plugins"},
		{"/collab/im-bridge", "", "/im-bridge"},
		{"/collab/stage", "", "/studio"},
		{"/ops/web-sentinel", "", "/web-sentinel"},
		{"/ops/colab", "", "/colab-compute"},
		{"/ops/accounts", "", "/accounts"},
		{"/collab/groups", "", "/groups"},
	}
	for _, tc := range aliasTests {
		entry, ok := parseBrowserURLToNavEntry(tc.rawPath, tc.rawQuery)
		if !ok {
			t.Errorf("parseBrowserURLToNavEntry(%q, %q) = ok=false, want true", tc.rawPath, tc.rawQuery)
			continue
		}
		if got := navEntryToBrowserURL(entry); got != tc.wantURL {
			t.Errorf("alias (%q, %q) canonicalized to %q, want %q", tc.rawPath, tc.rawQuery, got, tc.wantURL)
		}
	}

	if _, ok := parseBrowserURLToNavEntry("/nonexistent-random-page", ""); ok {
		t.Fatalf("expected unknown path to return ok=false")
	}
}

func TestWorkbenchDeepLinkAndPopStateNavigation(t *testing.T) {
	st := seedNavTestStore(t)
	wb := NewWorkbench(st, nil, nil)

	// 1. Deep-link directly into /web-sentinel before bootstrap.
	if !wb.applyInitialBrowserURL("/web-sentinel", "") {
		t.Fatal("applyInitialBrowserURL(/web-sentinel) returned false")
	}
	rt, sub := st.CurrentRoute()
	if rt != state.RoutePluginPage || sub != "webSentinel" {
		t.Fatalf("after /web-sentinel deep-link got (%q, %q), want (plugin_page, webSentinel)", rt, sub)
	}
	var pg state.ActivePluginPage
	st.Read(func(s *state.State) { pg = s.ActivePluginPage })
	if pg.PluginID != "web-sentinel" || pg.URL != "/web-sentinel?embed=1" {
		t.Fatalf("unexpected plugin page: %+v", pg)
	}

	// 2. Popstate back to a specific session (without agent_id -> auto-resolved from store).
	if !wb.applyBrowserPopState("/chat/sess-2", "") {
		t.Fatal("applyBrowserPopState(/chat/sess-2) returned false")
	}
	rt, _ = st.CurrentRoute()
	if rt != state.RouteChat || st.ActiveSessionID() != "sess-2" {
		t.Fatalf("after popstate /chat/sess-2 got route=%q session=%q", rt, st.ActiveSessionID())
	}

	// 3. Popstate to /noosphere/constellation.
	if !wb.applyBrowserPopState("/noosphere/constellation", "") {
		t.Fatal("applyBrowserPopState(/noosphere/constellation) returned false")
	}
	rt, sub = st.CurrentRoute()
	if rt != state.RouteNoosphere || sub != state.NoosphereTabConstellation {
		t.Fatalf("after popstate /noosphere/constellation got (%q, %q)", rt, sub)
	}

	// 4. Deep-link /chat/sess-3 (without agent_id) honored by ensureActiveSession after Bootstrap.
	st2 := seedNavTestStore(t)
	wb2 := NewWorkbench(st2, nil, nil)
	if !wb2.applyInitialBrowserURL("/chat/sess-3", "") {
		t.Fatal("applyInitialBrowserURL(/chat/sess-3) returned false")
	}
	// Before bootstrap resolves agent_id, captureCurrentNavEntry preserves pending session ID so URL won't revert to "/".
	preEntry := wb2.captureCurrentNavEntry()
	if got := navEntryToBrowserURL(preEntry); got != "/chat/sess-3" {
		t.Fatalf("pre-bootstrap URL = %q, want /chat/sess-3", got)
	}
	aid, sid := wb2.ensureActiveSession(context.Background(), false, "")
	if aid != "agy" || sid != "sess-3" {
		t.Fatalf("ensureActiveSession returned (%q, %q), want (agy, sess-3)", aid, sid)
	}
	wb2.syncNavHistory()
	postEntry := wb2.captureCurrentNavEntry()
	if got := navEntryToBrowserURL(postEntry); got != "/chat/sess-3?agent_id=agy" {
		t.Fatalf("post-bootstrap URL = %q, want /chat/sess-3?agent_id=agy", got)
	}

	// 5. Integration deep-link /integrations/grafana hydrates URL once ListIntegrations arrives.
	st3 := state.NewStore()
	wb3 := NewWorkbench(st3, nil, nil)
	if !wb3.applyInitialBrowserURL("/integrations/grafana", "") {
		t.Fatal("applyInitialBrowserURL(/integrations/grafana) returned false")
	}
	wb3.hydratePendingIntegrationPage([]api.IntegrationItem{
		{ID: "grafana", Name: "Grafana 监控", URL: "https://grafana.example.com", OpenMode: "iframe"},
	})
	st3.Read(func(s *state.State) { pg = s.ActivePluginPage })
	if pg.URL != "https://grafana.example.com" || pg.Title != "Grafana 监控" {
		t.Fatalf("hydrated integration page = %+v, want Grafana URL/Title", pg)
	}
}
