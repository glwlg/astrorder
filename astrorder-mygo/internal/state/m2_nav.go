package state

import (
	"strings"

	"astrorder.dev/mygo/internal/api"
)

// Route identifies a top-level Astrorder workbench destination.
type Route string

const (
	RouteChat       Route = "chat"
	RouteNoosphere  Route = "noosphere"
	RouteInbox      Route = "inbox"
	RouteMeetings   Route = "meetings"
	RouteCollab     Route = "collab"
	RouteOps        Route = "ops"
	RoutePlugins    Route = "plugins"
	RouteSettings   Route = "settings"
	RoutePluginPage Route = "plugin_page"
)

// Settings 13-tab sub-view IDs.
const (
	SettingsTabGeneral      = "general"
	SettingsTabModels       = "models"
	SettingsTabSecrets      = "secrets"
	SettingsTabRedaction    = "redaction"
	SettingsTabIntegrations = "integrations"
	SettingsTabShortcuts    = "shortcuts"
	SettingsTabPlugins      = "plugins"
	SettingsTabDiagnostics  = "diagnostics"
	SettingsTabAbout        = "about"
	SettingsTabConnections  = "connections"
	SettingsTabSkills       = "skills"
	SettingsTabRTK          = "rtk"
	SettingsTabNetwork      = "network"
)

// Noosphere sub-view IDs (1:1 aligned with NoospherePage.tsx SPACES: pulse | flow | council | constellation | codex,
// preserving legacy self / preflight / chat aliases for compatibility).
const (
	NoosphereTabChat          = "chat"
	NoosphereTabPulse         = "pulse"
	NoosphereTabFlow          = "flow"
	NoosphereTabCouncil       = "council"
	NoosphereTabConstellation = "constellation"
	NoosphereTabCodex         = "codex"
	NoosphereTabSelf          = "self"
	NoosphereTabPreFlight     = "preflight"
)

// Collab sub-view IDs.
const (
	CollabTabBots     = "bots"
	CollabTabGroups   = "groups"
	CollabTabStage    = "stage"
	CollabTabIMBridge = "im-bridge"
	CollabTabShare    = "share"
	CollabTabWeChatMP = "wechat-mp"
)

// Ops sub-view IDs.
const (
	OpsTabMonitor     = "monitor"
	OpsTabAccounts    = "accounts"
	OpsTabAnalytics   = "analytics"
	OpsTabDigest      = "digest"
	OpsTabLearning    = "learning"
	OpsTabBackups     = "backups"
	OpsTabBastion     = "bastion"
	OpsTabColab       = "colab"
	OpsTabGitLab      = "gitlab"
	OpsTabWebSentinel = "web-sentinel"
	OpsTabDBX         = "dbx"
)

// ActivePluginPage describes the currently active dynamic external or official plugin page
// mounted inside the Plugins Host / WebView bridge.
type ActivePluginPage struct {
	PluginID string
	PageID   string
	Title    string
	URL      string
}

// DefaultSubTab returns the canonical default sub-tab for a top-level Route.
func DefaultSubTab(route Route) string {
	switch route {
	case RouteNoosphere:
		return NoosphereTabPulse
	case RouteCollab:
		return CollabTabBots
	case RouteOps:
		return OpsTabMonitor
	case RouteSettings:
		return SettingsTabGeneral
	default:
		return ""
	}
}

// Navigate switches the active top-level route and optional sub-tab.
// When route is empty it defaults to RouteChat; when subTab is empty it falls back
// to the route's default sub-tab (or preserves the route's previous sub-tab if staying on the same route).
func (s *Store) Navigate(route Route, subTab string) {
	if route == "" {
		route = RouteChat
	}
	subTab = strings.TrimSpace(subTab)
	s.updateWithDomains(DomainRoute|DomainSidebar, func(st *State) {
		sameRoute := st.ActiveRoute == route
		st.ActiveRoute = route
		switch {
		case subTab != "":
			st.ActiveSubTab = subTab
		case !sameRoute || st.ActiveSubTab == "":
			st.ActiveSubTab = DefaultSubTab(route)
		}
		if route == RouteNoosphere && st.ActiveSubTab != "" {
			st.Noosphere.ActiveView = st.ActiveSubTab
		} else if route == RouteChat {
			st.Noosphere.ActiveView = NoosphereTabChat
		}
	})
}

// OpenSettings navigates to RouteSettings with the requested 13-tab Settings tab ID.
// Defaults to SettingsTabGeneral when tab is empty.
func (s *Store) OpenSettings(tab string) {
	tab = strings.TrimSpace(tab)
	if tab == "" {
		tab = SettingsTabGeneral
	}
	s.Navigate(RouteSettings, tab)
}

// OpenPluginPage navigates to RoutePluginPage and records the target dynamic plugin page metadata.
func (s *Store) OpenPluginPage(pluginID, pageID, title, targetURL string) {
	s.updateWithDomains(DomainRoute|DomainSidebar|DomainPlugins, func(st *State) {
		st.ActiveRoute = RoutePluginPage
		st.ActiveSubTab = strings.TrimSpace(pageID)
		st.ActivePluginPage = ActivePluginPage{
			PluginID: strings.TrimSpace(pluginID),
			PageID:   strings.TrimSpace(pageID),
			Title:    strings.TrimSpace(title),
			URL:      strings.TrimSpace(targetURL),
		}
	})
}

// CurrentRoute returns the active top-level route and sub-tab snapshot.
func (s *Store) CurrentRoute() (Route, string) {
	s.mu.RLock()
	r := s.state.ActiveRoute
	sub := s.state.ActiveSubTab
	s.mu.RUnlock()
	if r == "" {
		r = RouteChat
	}
	return r, sub
}

// SetPluginCatalog replaces the cached plugin catalog and syncs EnabledPlugins flags from it.
func (s *Store) SetPluginCatalog(items []api.PluginSummary) {
	s.updateWithDomains(DomainPlugins|DomainSidebar, func(st *State) {
		st.PluginCatalog = append([]api.PluginSummary(nil), items...)
		if st.EnabledPlugins == nil {
			st.EnabledPlugins = make(map[string]bool, len(items))
		}
		for _, item := range items {
			if id := strings.TrimSpace(item.ID); id != "" {
				st.EnabledPlugins[id] = item.Enabled
			}
		}
	})
}

// SetEnabledPlugins merges or replaces the built-in/extension enabled plugin toggles map.
func (s *Store) SetEnabledPlugins(enabled map[string]bool) {
	s.updateWithDomains(DomainPlugins|DomainSidebar, func(st *State) {
		if st.EnabledPlugins == nil {
			st.EnabledPlugins = make(map[string]bool, len(enabled))
		}
		for k, v := range enabled {
			if id := strings.TrimSpace(k); id != "" {
				st.EnabledPlugins[id] = v
			}
		}
		for i := range st.PluginCatalog {
			if flag, ok := st.EnabledPlugins[st.PluginCatalog[i].ID]; ok {
				st.PluginCatalog[i].Enabled = flag
			}
		}
	})
}

// SetPluginEnabled updates one plugin's enabled state across EnabledPlugins and PluginCatalog.
func (s *Store) SetPluginEnabled(pluginID string, enabled bool) {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return
	}
	s.updateWithDomains(DomainPlugins|DomainSidebar, func(st *State) {
		if st.EnabledPlugins == nil {
			st.EnabledPlugins = make(map[string]bool)
		}
		st.EnabledPlugins[id] = enabled
		for i := range st.PluginCatalog {
			if st.PluginCatalog[i].ID == id {
				st.PluginCatalog[i].Enabled = enabled
			}
		}
	})
}

// DefaultDisabledPluginIDs enumerates built-in and official plugins that default
// to OFF on fresh installs until explicitly enabled by the user.
// Keep aligned with app-server-go/internal/store/plugin_settings.go,
// plugins/official/*/plugin.json, and frontend/src/features/plugins/pluginSettingsStore.ts.
var DefaultDisabledPluginIDs = map[string]bool{
	"workspace-noosphere":         true,
	"workspace-noosphere-avatar":  true,
	"workspace-digest":            true,
	"workspace-groups":            true,
	"workspace-collab-stage":      true,
	"workspace-monitor":           true,
	"workspace-analytics-gateway": true,
	"workspace-backups":           true,
	"workspace-learning-radar":    true,
	"wechat-mp-secret":            true,
	"excalidraw-viewer":           true,
	"three-viewer":                true,
	"bastion-ssh":                 true,
	"colab-compute":               true,
	"dbx-viewer":                  true,
	"gitlab-ci-viewer":            true,
	"desktop-control":             true,
	"workflow-git-worktree":       true,
	"voice-input":                 true,
	"voice-tts":                   true,
	"mermaid-viewer":              true,
	"diff-viewer":                 true,
	"git-diff-viewer":             true,
	"git-worktrees-viewer":        true,
	"xterm-viewer":                true,
	"blackboard-viewer":           true,
	"memory-viewer":               true,
	"agent-graph-viewer":          true,
	"browser-mirror-viewer":       true,
	"web-ai-viewer":               true,
	"sidecar-chat-viewer":         true,
}

// CanonicalAgentKind normalizes agent kind aliases (matching app-server-go/internal/store/plugin_settings.go).
func CanonicalAgentKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "antigravity", "antigravity-ssh", "agy":
		return "antigravity"
	case "codex", "codex-ssh":
		return "codex"
	case "hermes", "ssh-hermes", "hermes-ssh":
		return "hermes"
	case "grok", "grok-ssh":
		return "grok"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

// AgentPluginID maps an agent kind (or alias) to its built-in agent plugin ID ("agent-<kind>").
func AgentPluginID(kind string) string {
	switch CanonicalAgentKind(kind) {
	case "antigravity", "codex", "hermes", "grok":
		return "agent-" + CanonicalAgentKind(kind)
	default:
		return ""
	}
}

// IsAgentKindEnabled reports whether the native Agent engine plugin for kind is enabled.
func (s *Store) IsAgentKindEnabled(kind string) bool {
	pid := AgentPluginID(kind)
	if pid == "" {
		return true
	}
	return s.IsPluginEnabled(pid)
}

// DefaultPluginEnabled reports whether pluginID defaults to enabled when no
// explicit toggle has been hydrated or persisted.
func DefaultPluginEnabled(pluginID string) bool {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return true
	}
	return !DefaultDisabledPluginIDs[id]
}

// IsPluginEnabledInMap resolves pluginID's effective enabled state from an explicit
// toggle map, falling back to DefaultPluginEnabled when absent.
func IsPluginEnabledInMap(enabled map[string]bool, pluginID string) bool {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return true
	}
	if flag, ok := enabled[id]; ok {
		return flag
	}
	return DefaultPluginEnabled(id)
}

// IsPluginEnabled reports whether pluginID is currently enabled.
// Matches app-server-go/internal/store/plugin_settings.go defaults.
func (s *Store) IsPluginEnabled(pluginID string) bool {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if flag, ok := s.state.EnabledPlugins[id]; ok {
		return flag
	}
	for _, p := range s.state.PluginCatalog {
		if p.ID == id {
			return p.Enabled
		}
	}
	return DefaultPluginEnabled(id)
}
