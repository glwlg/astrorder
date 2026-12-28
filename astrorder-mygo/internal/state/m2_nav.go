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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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

// IsPluginEnabled reports whether pluginID is currently enabled.
// Matches app-server-go/internal/httpapi/plugin_gate.go defaults (workspace-noosphere-avatar defaults to false).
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
	if id == "workspace-noosphere-avatar" || id == "wechat-mp-secret" {
		return false
	}
	return true
}
