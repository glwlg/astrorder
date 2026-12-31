package state

import (
	"sync/atomic"
	"testing"

	"astrorder.dev/mygo/internal/api"
)

func TestM2NavigationAndSidecarTabs(t *testing.T) {
	// Verify all required SidecarTab values including M2 preview & terminal tabs.
	if SidecarPreview != "preview" || SidecarTerminal != "terminal" {
		t.Fatalf("unexpected M2 sidecar tabs: preview=%q terminal=%q", SidecarPreview, SidecarTerminal)
	}

	// Verify all required top-level Route constants exist with expected values.
	routes := []Route{
		RouteChat,
		RouteNoosphere,
		RouteInbox,
		RouteMeetings,
		RouteCollab,
		RouteOps,
		RoutePlugins,
		RouteSettings,
		RoutePluginPage,
	}
	if len(routes) != 9 {
		t.Fatalf("unexpected route count: %d", len(routes))
	}

	store := NewStore()
	var notifyCount atomic.Int32
	unsub := store.Subscribe(func() {
		notifyCount.Add(1)
	})
	defer unsub()

	// Default route starts at RouteChat.
	if r, sub := store.CurrentRoute(); r != RouteChat || sub != "" {
		t.Fatalf("initial route = (%q, %q), want (%q, %q)", r, sub, RouteChat, "")
	}

	// Navigate to Noosphere without subTab -> defaults to pulse & syncs Noosphere.ActiveView.
	store.Navigate(RouteNoosphere, "")
	if r, sub := store.CurrentRoute(); r != RouteNoosphere || sub != NoosphereTabPulse {
		t.Fatalf("Navigate(Noosphere, '') = (%q, %q), want (noosphere, pulse)", r, sub)
	}
	store.Read(func(st *State) {
		if st.Noosphere.ActiveView != NoosphereTabPulse {
			t.Fatalf("Noosphere.ActiveView = %q, want pulse", st.Noosphere.ActiveView)
		}
	})

	// Navigate within Noosphere to explicit subTab, then re-navigate with empty subTab -> preserves constellation.
	store.Navigate(RouteNoosphere, NoosphereTabConstellation)
	store.Navigate(RouteNoosphere, "")
	if r, sub := store.CurrentRoute(); r != RouteNoosphere || sub != NoosphereTabConstellation {
		t.Fatalf("preserve same-route subTab = (%q, %q), want (noosphere, constellation)", r, sub)
	}

	// OpenSettings with empty tab defaults to general; explicit tab switches cleanly.
	store.OpenSettings("")
	if r, sub := store.CurrentRoute(); r != RouteSettings || sub != SettingsTabGeneral {
		t.Fatalf("OpenSettings('') = (%q, %q), want (settings, general)", r, sub)
	}
	store.OpenSettings(SettingsTabRTK)
	if r, sub := store.CurrentRoute(); r != RouteSettings || sub != SettingsTabRTK {
		t.Fatalf("OpenSettings(rtk) = (%q, %q), want (settings, rtk)", r, sub)
	}

	// Navigate to Collab & Ops picks canonical default sub-tabs.
	store.Navigate(RouteCollab, "")
	if r, sub := store.CurrentRoute(); r != RouteCollab || sub != CollabTabBots {
		t.Fatalf("Navigate(Collab, '') = (%q, %q), want (collab, bots)", r, sub)
	}
	store.Navigate(RouteOps, "")
	if r, sub := store.CurrentRoute(); r != RouteOps || sub != OpsTabMonitor {
		t.Fatalf("Navigate(Ops, '') = (%q, %q), want (ops, monitor)", r, sub)
	}

	// OpenPluginPage sets RoutePluginPage and populates ActivePluginPage metadata.
	store.OpenPluginPage("bastion-ssh", "workbench", "Bastion SSH", "/api/v1/extensions/bastion-ssh/ui/")
	store.Read(func(st *State) {
		if st.ActiveRoute != RoutePluginPage || st.ActiveSubTab != "workbench" {
			t.Fatalf("OpenPluginPage route=(%q, %q)", st.ActiveRoute, st.ActiveSubTab)
		}
		if st.ActivePluginPage.PluginID != "bastion-ssh" || st.ActivePluginPage.PageID != "workbench" ||
			st.ActivePluginPage.Title != "Bastion SSH" || st.ActivePluginPage.URL != "/api/v1/extensions/bastion-ssh/ui/" {
			t.Fatalf("unexpected ActivePluginPage: %+v", st.ActivePluginPage)
		}
	})

	// Navigating back to empty route falls back to RouteChat & resets Noosphere.ActiveView to chat.
	store.Navigate("", "")
	store.Read(func(st *State) {
		if st.ActiveRoute != RouteChat || st.Noosphere.ActiveView != NoosphereTabChat {
			t.Fatalf("Navigate('', '') => route=%q noosphere.ActiveView=%q", st.ActiveRoute, st.Noosphere.ActiveView)
		}
	})

	if notifyCount.Load() == 0 {
		t.Fatal("expected navigation updates to notify subscribers")
	}
}

func TestM2PluginCatalogAndEnabledFlags(t *testing.T) {
	store := NewStore()

	// Verify backend-aligned fresh-install defaults before catalog loads.
	for _, wantOn := range []string{
		"agent-antigravity",
		"agent-codex",
		"agent-hermes",
		"agent-grok",
		"workspace-meetings",
		"workspace-agent-accounts",
		"im-bridge",
		"web-sentinel",
		"drawio-viewer",
		"command-compression",
		"code-checkpoints",
		"sidebar-integrations",
		"filetree-viewer",
		"monaco-viewer",
		"pdf-viewer",
		"docx-viewer",
		"sheet-viewer",
		"pptx-viewer",
		"html-viewer",
		"image-viewer",
		"video-viewer",
		"audio-viewer",
	} {
		if !store.IsPluginEnabled(wantOn) {
			t.Fatalf("%s should default to true", wantOn)
		}
	}
	for _, wantOff := range []string{
		"workspace-noosphere",
		"workspace-noosphere-avatar",
		"workspace-digest",
		"workspace-groups",
		"workspace-collab-stage",
		"workspace-monitor",
		"workspace-analytics-gateway",
		"workspace-backups",
		"workspace-learning-radar",
		"wechat-mp-secret",
		"excalidraw-viewer",
		"three-viewer",
		"bastion-ssh",
		"colab-compute",
		"dbx-viewer",
		"gitlab-ci-viewer",
		"desktop-control",
		"workflow-git-worktree",
		"voice-input",
		"voice-tts",
		"mermaid-viewer",
		"diff-viewer",
		"git-diff-viewer",
		"git-worktrees-viewer",
		"xterm-viewer",
		"blackboard-viewer",
		"memory-viewer",
		"agent-graph-viewer",
		"browser-mirror-viewer",
		"web-ai-viewer",
		"sidecar-chat-viewer",
	} {
		if store.IsPluginEnabled(wantOff) {
			t.Fatalf("%s should default to false", wantOff)
		}
	}

	// Verify native Agent engine helpers respect plugin toggles.
	if AgentPluginID("agy") != "agent-antigravity" || AgentPluginID("codex") != "agent-codex" {
		t.Fatalf("unexpected AgentPluginID mapping: agy=%q codex=%q", AgentPluginID("agy"), AgentPluginID("codex"))
	}
	if !store.IsAgentKindEnabled("codex") {
		t.Fatal("codex agent should be enabled by default")
	}
	store.SetPluginEnabled("agent-codex", false)
	if store.IsAgentKindEnabled("codex") {
		t.Fatal("codex agent should be disabled after agent-codex=false")
	}
	store.SetPluginEnabled("agent-codex", true)

	// SetPluginCatalog syncs PluginCatalog and EnabledPlugins.
	store.SetPluginCatalog([]api.PluginSummary{
		{ID: "im-bridge", Name: "IM Bridge", Enabled: true},
		{ID: "colab-compute", Name: "Colab Compute", Enabled: false},
	})
	if !store.IsPluginEnabled("im-bridge") || store.IsPluginEnabled("colab-compute") {
		t.Fatal("SetPluginCatalog did not sync EnabledPlugins")
	}

	// SetPluginEnabled updates both EnabledPlugins and PluginCatalog slice.
	store.SetPluginEnabled("colab-compute", true)
	store.SetPluginEnabled("workspace-noosphere-avatar", true)
	if !store.IsPluginEnabled("colab-compute") || !store.IsPluginEnabled("workspace-noosphere-avatar") {
		t.Fatal("SetPluginEnabled did not enable plugins")
	}
	store.Read(func(st *State) {
		if len(st.PluginCatalog) != 2 || !st.PluginCatalog[1].Enabled {
			t.Fatalf("PluginCatalog not updated in sync: %+v", st.PluginCatalog)
		}
	})

	// SetEnabledPlugins batch-merges toggles and syncs PluginCatalog.
	store.SetEnabledPlugins(map[string]bool{
		"im-bridge":      false,
		"bastion-ssh":    true,
		"wechat-mp-secret": true,
	})
	if store.IsPluginEnabled("im-bridge") {
		t.Fatal("im-bridge should be disabled after SetEnabledPlugins")
	}
	if !store.IsPluginEnabled("bastion-ssh") || !store.IsPluginEnabled("wechat-mp-secret") {
		t.Fatal("bastion-ssh and wechat-mp-secret should be enabled after SetEnabledPlugins")
	}
	store.Read(func(st *State) {
		if st.PluginCatalog[0].Enabled {
			t.Fatalf("PluginCatalog[0] should reflect disabled im-bridge: %+v", st.PluginCatalog[0])
		}
	})
}
