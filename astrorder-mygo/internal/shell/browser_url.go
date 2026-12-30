package shell

import (
	"net/url"
	"path"
	"strings"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
)

// navEntryToBrowserURL maps a canonical workbench NavHistoryEntry to a clean,
// brand-free browser path + query string (suitable for History API pushState/replaceState).
func navEntryToBrowserURL(e NavHistoryEntry) string {
	e = normalizeNavEntry(e)
	switch e.Route {
	case state.RouteChat:
		if e.ChatHomeActive {
			if e.RealmID != "" {
				q := url.Values{}
				q.Set("realm", e.RealmID)
				return "/chat/home?" + q.Encode()
			}
			return "/chat/home"
		}
		if e.SessionID != "" {
			p := "/chat/" + url.PathEscape(e.SessionID)
			if e.SessionAgentID != "" {
				q := url.Values{}
				q.Set("agent_id", e.SessionAgentID)
				return p + "?" + q.Encode()
			}
			return p
		}
		return "/"

	case state.RouteNoosphere:
		sub := strings.TrimSpace(e.SubTab)
		if sub == "" || sub == state.NoosphereTabPulse {
			return "/noosphere"
		}
		if sub == state.NoosphereTabChat {
			q := url.Values{}
			if e.SessionID != "" {
				q.Set("session_id", e.SessionID)
			}
			if e.SessionAgentID != "" {
				q.Set("agent_id", e.SessionAgentID)
			}
			if len(q) > 0 {
				return "/noosphere/chat?" + q.Encode()
			}
			return "/noosphere/chat"
		}
		return "/noosphere/" + url.PathEscape(sub)

	case state.RouteInbox:
		return "/inbox"

	case state.RouteMeetings:
		return "/meetings"

	case state.RouteCollab:
		switch strings.TrimSpace(e.SubTab) {
		case "", state.CollabTabBots:
			return "/bots"
		case state.CollabTabGroups:
			return "/groups"
		default:
			return "/collab/" + url.PathEscape(strings.TrimSpace(e.SubTab))
		}

	case state.RouteOps:
		switch strings.TrimSpace(e.SubTab) {
		case "", state.OpsTabMonitor:
			return "/monitor"
		case state.OpsTabAccounts:
			return "/accounts"
		case state.OpsTabAnalytics:
			return "/analytics"
		default:
			return "/ops/" + url.PathEscape(strings.TrimSpace(e.SubTab))
		}

	case state.RoutePlugins:
		return "/plugins"

	case state.RouteSettings:
		sub := strings.TrimSpace(e.SubTab)
		if sub == "" || sub == state.SettingsTabGeneral {
			return "/settings"
		}
		return "/settings/" + url.PathEscape(sub)

	case state.RoutePluginPage:
		pid := strings.TrimSpace(e.PluginPage.PluginID)
		pg := strings.TrimSpace(e.PluginPage.PageID)
		switch strings.ToLower(pid) {
		case "web-sentinel":
			return "/web-sentinel"
		case "im-bridge":
			return "/im-bridge"
		case "workspace-collab-stage":
			return "/studio"
		case "colab-compute":
			return "/colab-compute"
		case "web-viewer":
			q := url.Values{}
			if u := strings.TrimSpace(e.PluginPage.URL); u != "" {
				q.Set("url", u)
			}
			if t := strings.TrimSpace(e.PluginPage.Title); t != "" {
				q.Set("title", t)
			}
			if len(q) > 0 {
				return "/viewer?" + q.Encode()
			}
			return "/viewer"
		}
		if strings.HasPrefix(pid, "integration-") {
			id := strings.TrimSpace(strings.TrimPrefix(pid, "integration-"))
			if id != "" {
				return "/integrations/" + url.PathEscape(id)
			}
		}
		if pid == "" {
			return "/plugins"
		}
		if pg == "" || pg == pid {
			return "/plugins/" + url.PathEscape(pid)
		}
		return "/plugins/" + url.PathEscape(pid) + "/" + url.PathEscape(pg)

	default:
		return "/"
	}
}

// parseBrowserURLToNavEntry parses a browser pathname and query string back into a
// canonical NavHistoryEntry. Accepts either separate (pathname, search) or a combined
// "/path?query" string in rawPath when rawQuery is empty.
func parseBrowserURLToNavEntry(rawPath, rawQuery string) (NavHistoryEntry, bool) {
	p := strings.TrimSpace(rawPath)
	qStr := strings.TrimSpace(rawQuery)
	if idx := strings.IndexByte(p, '#'); idx >= 0 {
		p = p[:idx]
	}
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		if qStr == "" {
			qStr = p[idx+1:]
		}
		p = p[:idx]
	}
	qStr = strings.TrimPrefix(qStr, "?")
	q, _ := url.ParseQuery(qStr)

	clean := path.Clean("/" + strings.ReplaceAll(p, `\`, "/"))
	if clean == "/" || clean == "." {
		return normalizeNavEntry(NavHistoryEntry{Route: state.RouteChat}), true
	}

	rawSegs := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	segs := make([]string, 0, len(rawSegs))
	for _, s := range rawSegs {
		if s == "" {
			continue
		}
		if dec, err := url.PathUnescape(s); err == nil {
			segs = append(segs, dec)
		} else {
			segs = append(segs, s)
		}
	}
	if len(segs) == 0 {
		return normalizeNavEntry(NavHistoryEntry{Route: state.RouteChat}), true
	}

	head := strings.ToLower(strings.TrimSpace(segs[0]))
	switch head {
	case "chat", "sessions":
		if len(segs) == 1 {
			return normalizeNavEntry(NavHistoryEntry{Route: state.RouteChat}), true
		}
		second := strings.TrimSpace(segs[1])
		if strings.EqualFold(second, "home") && head == "chat" {
			return normalizeNavEntry(NavHistoryEntry{
				Route:          state.RouteChat,
				ChatHomeActive: true,
				RealmID:        strings.TrimSpace(q.Get("realm")),
			}), true
		}
		return normalizeNavEntry(NavHistoryEntry{
			Route:          state.RouteChat,
			SessionID:      second,
			SessionAgentID: strings.TrimSpace(q.Get("agent_id")),
		}), true

	case "noosphere":
		sub := state.NoosphereTabPulse
		if len(segs) >= 2 && strings.TrimSpace(segs[1]) != "" {
			sub = strings.ToLower(strings.TrimSpace(segs[1]))
		}
		entry := NavHistoryEntry{
			Route:  state.RouteNoosphere,
			SubTab: sub,
		}
		if sub == state.NoosphereTabChat {
			entry.SessionID = strings.TrimSpace(q.Get("session_id"))
			entry.SessionAgentID = strings.TrimSpace(q.Get("agent_id"))
		}
		return normalizeNavEntry(entry), true

	case "inbox", "todos":
		return normalizeNavEntry(NavHistoryEntry{Route: state.RouteInbox}), true

	case "meetings":
		return normalizeNavEntry(NavHistoryEntry{Route: state.RouteMeetings}), true

	case "bots":
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RouteCollab,
			SubTab: state.CollabTabBots,
		}), true

	case "groups":
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RouteCollab,
			SubTab: state.CollabTabGroups,
		}), true

	case "collab":
		sub := state.CollabTabBots
		if len(segs) >= 2 && strings.TrimSpace(segs[1]) != "" {
			sub = strings.ToLower(strings.TrimSpace(segs[1]))
		}
		if spec, ok := plugins_host.LookupWebViewPluginByRoute(state.RouteCollab, sub); ok {
			return navEntryFromPluginSpec(spec), true
		}
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RouteCollab,
			SubTab: sub,
		}), true

	case "monitor":
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RouteOps,
			SubTab: state.OpsTabMonitor,
		}), true

	case "accounts":
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RouteOps,
			SubTab: state.OpsTabAccounts,
		}), true

	case "analytics":
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RouteOps,
			SubTab: state.OpsTabAnalytics,
		}), true

	case "ops":
		sub := state.OpsTabMonitor
		if len(segs) >= 2 && strings.TrimSpace(segs[1]) != "" {
			sub = strings.ToLower(strings.TrimSpace(segs[1]))
		}
		if spec, ok := plugins_host.LookupWebViewPluginByRoute(state.RouteOps, sub); ok {
			return navEntryFromPluginSpec(spec), true
		}
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RouteOps,
			SubTab: sub,
		}), true

	case "settings":
		sub := state.SettingsTabGeneral
		if len(segs) >= 2 && strings.TrimSpace(segs[1]) != "" {
			sub = strings.ToLower(strings.TrimSpace(segs[1]))
		} else if tab := strings.TrimSpace(q.Get("tab")); tab != "" {
			sub = strings.ToLower(tab)
		}
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RouteSettings,
			SubTab: sub,
		}), true

	case "web-sentinel":
		if spec, ok := plugins_host.LookupWebViewPluginPage("web-sentinel"); ok {
			return navEntryFromPluginSpec(spec), true
		}
	case "im-bridge":
		if spec, ok := plugins_host.LookupWebViewPluginPage("im-bridge"); ok {
			return navEntryFromPluginSpec(spec), true
		}
	case "studio":
		if spec, ok := plugins_host.LookupWebViewPluginPage("workspace-collab-stage"); ok {
			return navEntryFromPluginSpec(spec), true
		}
	case "colab-compute":
		if spec, ok := plugins_host.LookupWebViewPluginPage("colab-compute"); ok {
			return navEntryFromPluginSpec(spec), true
		}

	case "integrations":
		if len(segs) >= 2 && strings.TrimSpace(segs[1]) != "" {
			id := strings.TrimSpace(segs[1])
			return normalizeNavEntry(NavHistoryEntry{
				Route:  state.RoutePluginPage,
				SubTab: id,
				PluginPage: state.ActivePluginPage{
					PluginID: "integration-" + id,
					PageID:   id,
					Title:    strings.TrimSpace(q.Get("title")),
					URL:      strings.TrimSpace(q.Get("url")),
				},
			}), true
		}

	case "viewer":
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RoutePluginPage,
			SubTab: "viewer",
			PluginPage: state.ActivePluginPage{
				PluginID: "web-viewer",
				PageID:   "viewer",
				Title:    strings.TrimSpace(q.Get("title")),
				URL:      strings.TrimSpace(q.Get("url")),
			},
		}), true

	case "plugins":
		if len(segs) == 1 {
			return normalizeNavEntry(NavHistoryEntry{Route: state.RoutePlugins}), true
		}
		pid := strings.TrimSpace(segs[1])
		pg := pid
		if len(segs) >= 3 && strings.TrimSpace(segs[2]) != "" {
			pg = strings.TrimSpace(segs[2])
		}
		if spec, ok := plugins_host.LookupWebViewPluginPage(pid); ok {
			return navEntryFromPluginSpec(spec), true
		}
		for _, ov := range plugins_host.OfficialHeavyViewers() {
			if strings.EqualFold(ov.PluginID, pid) {
				if len(segs) >= 3 && strings.TrimSpace(segs[2]) != "" {
					ov.PageID = pg
				}
				return navEntryFromPluginSpec(ov), true
			}
		}
		return normalizeNavEntry(NavHistoryEntry{
			Route:  state.RoutePluginPage,
			SubTab: pg,
			PluginPage: state.ActivePluginPage{
				PluginID: pid,
				PageID:   pg,
				Title:    strings.TrimSpace(q.Get("title")),
				URL:      strings.TrimSpace(q.Get("url")),
			},
		}), true
	}

	return NavHistoryEntry{}, false
}

func navEntryFromPluginSpec(spec plugins_host.ViewerSpec) NavHistoryEntry {
	return normalizeNavEntry(NavHistoryEntry{
		Route:  state.RoutePluginPage,
		SubTab: spec.PageID,
		PluginPage: state.ActivePluginPage{
			PluginID: spec.PluginID,
			PageID:   spec.PageID,
			Title:    spec.Title,
			URL:      spec.TargetURL,
		},
	})
}

func browserTitleForNavEntry(e NavHistoryEntry) string {
	e = normalizeNavEntry(e)
	var prefix string
	switch e.Route {
	case state.RouteChat:
		if e.ChatHomeActive {
			prefix = "识海对话"
		}
	case state.RouteNoosphere:
		prefix = "识海"
	case state.RouteInbox:
		prefix = "待办"
	case state.RouteMeetings:
		prefix = "会议"
	case state.RouteCollab:
		if e.SubTab == state.CollabTabGroups {
			prefix = "群聊"
		} else {
			prefix = "Bot"
		}
	case state.RouteOps:
		switch e.SubTab {
		case state.OpsTabAccounts:
			prefix = "账号"
		case state.OpsTabAnalytics:
			prefix = "统计"
		default:
			prefix = "矩阵"
		}
	case state.RoutePlugins:
		prefix = "插件"
	case state.RouteSettings:
		prefix = "设置"
	case state.RoutePluginPage:
		spec := viewerSpecFromActivePluginPage(e.PluginPage)
		prefix = strings.TrimSpace(spec.Title)
	}
	if prefix == "" {
		return WindowTitle
	}
	return prefix + " · " + WindowTitle
}

// applyInitialBrowserURL applies a deep-linked browser URL directly to Workbench state
// before initial nav-history seeding and backend bootstrap hydration.
func (w *Workbench) applyInitialBrowserURL(rawPath, rawQuery string) bool {
	if w == nil || w.store == nil {
		return false
	}
	entry, ok := parseBrowserURLToNavEntry(rawPath, rawQuery)
	if !ok {
		return false
	}
	// Plain root "/" uses default startup behavior (RouteChat + auto-selected active session).
	if entry.Route == state.RouteChat && !entry.ChatHomeActive && entry.SessionID == "" {
		return false
	}

	switch entry.Route {
	case state.RouteChat:
		if entry.ChatHomeActive {
			w.store.Update(func(st *state.State) {
				st.ActiveRoute = state.RouteChat
				st.ActiveSubTab = ""
				st.Noosphere.ChatHomeActive = true
				st.Noosphere.ActiveView = state.NoosphereTabChat
				if entry.RealmID != "" {
					st.Noosphere.ActiveRealmID = entry.RealmID
				}
			})
			return true
		}
		if entry.SessionID != "" {
			w.mu.Lock()
			w.pendingURLSessionID = entry.SessionID
			w.pendingURLAgentID = entry.SessionAgentID
			w.mu.Unlock()
			w.store.Update(func(st *state.State) {
				st.ActiveRoute = state.RouteChat
				st.ActiveSubTab = ""
				st.Noosphere.ChatHomeActive = false
				st.Noosphere.ActiveView = state.NoosphereTabChat
				if entry.SessionAgentID != "" {
					st.ActiveSessionKey = api.ScopeKey(entry.SessionAgentID, entry.SessionID)
				}
			})
			return true
		}

	case state.RoutePluginPage:
		w.store.OpenPluginPage(
			entry.PluginPage.PluginID,
			entry.PluginPage.PageID,
			entry.PluginPage.Title,
			entry.PluginPage.URL,
		)
		return true

	case state.RouteSettings:
		sub := entry.SubTab
		if sub == "" {
			sub = state.SettingsTabGeneral
		}
		w.store.OpenSettings(sub)
		if w.settingsPage != nil {
			w.settingsPage.SetTab(sub)
		}
		return true

	default:
		w.mu.Lock()
		w.prevNonPluginRt = entry.Route
		w.prevNonPluginSub = entry.SubTab
		w.prevNonSettingsRt = entry.Route
		w.prevNonSettingsSub = entry.SubTab
		w.mu.Unlock()
		w.store.Navigate(entry.Route, entry.SubTab)
		if entry.Route == state.RouteNoosphere && entry.SubTab == state.NoosphereTabChat && entry.SessionID != "" {
			w.mu.Lock()
			w.pendingURLSessionID = entry.SessionID
			w.pendingURLAgentID = entry.SessionAgentID
			w.mu.Unlock()
			if entry.SessionAgentID != "" {
				w.store.Update(func(st *state.State) {
					st.ActiveSessionKey = api.ScopeKey(entry.SessionAgentID, entry.SessionID)
				})
			}
		}
		w.syncPageSubTab(entry.Route, entry.SubTab)
		return true
	}

	return false
}

// applyBrowserPopState handles browser Back/Forward (window popstate) navigation
// without pushing a duplicate history entry.
func (w *Workbench) applyBrowserPopState(rawPath, rawQuery string) bool {
	if w == nil || w.store == nil {
		return false
	}
	entry, ok := parseBrowserURLToNavEntry(rawPath, rawQuery)
	if !ok {
		entry = normalizeNavEntry(NavHistoryEntry{Route: state.RouteChat})
	}
	if (entry.Route == state.RouteChat && !entry.ChatHomeActive && entry.SessionID != "" && entry.SessionAgentID == "") ||
		(entry.Route == state.RouteNoosphere && entry.SubTab == state.NoosphereTabChat && entry.SessionID != "" && entry.SessionAgentID == "") {
		entry.SessionAgentID = w.resolveSessionAgentID(entry.SessionID)
	}
	if entry.Route == state.RoutePluginPage && strings.HasPrefix(entry.PluginPage.PluginID, "integration-") && entry.PluginPage.URL == "" {
		entry.PluginPage = w.hydrateIntegrationPluginPage(entry.PluginPage)
	}

	w.navMu.Lock()
	if w.navApplying {
		w.navMu.Unlock()
		return false
	}
	w.navApplying = true
	switch {
	case w.navHist.index > 0 && w.navHist.items[w.navHist.index-1] == entry:
		w.navHist.index--
	case w.navHist.index >= 0 && w.navHist.index+1 < len(w.navHist.items) && w.navHist.items[w.navHist.index+1] == entry:
		w.navHist.index++
	default:
		w.navHist.RecordWithMode(entry, shouldReplaceNavEntry)
	}
	w.navMu.Unlock()

	defer func() {
		w.navMu.Lock()
		w.navApplying = false
		w.navMu.Unlock()
	}()

	if w.NoosphereAvatarOpen() {
		w.CloseNoosphereAvatar()
	}
	w.applyNavEntry(entry)
	return true
}

func (w *Workbench) consumePendingURLSession() (agentID, sessionID string) {
	if w == nil {
		return "", ""
	}
	w.mu.Lock()
	agentID = strings.TrimSpace(w.pendingURLAgentID)
	sessionID = strings.TrimSpace(w.pendingURLSessionID)
	w.pendingURLAgentID = ""
	w.pendingURLSessionID = ""
	w.mu.Unlock()
	return agentID, sessionID
}

func (w *Workbench) resolveSessionAgentID(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if w == nil || w.store == nil || sessionID == "" {
		return ""
	}
	var found string
	w.store.Read(func(st *state.State) {
		for _, s := range st.Sessions {
			if s.ID == sessionID && s.AgentID != "" {
				found = s.AgentID
				return
			}
		}
	})
	return found
}

func (w *Workbench) hydrateIntegrationPluginPage(pg state.ActivePluginPage) state.ActivePluginPage {
	if w == nil || w.store == nil || !strings.HasPrefix(pg.PluginID, "integration-") {
		return pg
	}
	targetID := strings.TrimSpace(strings.TrimPrefix(pg.PluginID, "integration-"))
	if targetID == "" {
		return pg
	}
	w.store.Read(func(st *state.State) {
		for _, it := range st.Integrations {
			if strings.EqualFold(strings.TrimSpace(it.ID), targetID) || strings.EqualFold(strings.TrimSpace(it.Name), targetID) {
				if strings.TrimSpace(pg.URL) == "" {
					pg.URL = strings.TrimSpace(it.URL)
				}
				if strings.TrimSpace(pg.Title) == "" {
					pg.Title = strings.TrimSpace(it.Name)
				}
				return
			}
		}
	})
	return pg
}

func (w *Workbench) hydratePendingIntegrationPage(integrations []api.IntegrationItem) {
	if w == nil || w.store == nil || len(integrations) == 0 {
		return
	}
	var curRt state.Route
	var curPg state.ActivePluginPage
	w.store.Read(func(st *state.State) {
		curRt = st.ActiveRoute
		curPg = st.ActivePluginPage
	})
	if curRt != state.RoutePluginPage || !strings.HasPrefix(curPg.PluginID, "integration-") || strings.TrimSpace(curPg.URL) != "" {
		return
	}
	targetID := strings.TrimSpace(strings.TrimPrefix(curPg.PluginID, "integration-"))
	for _, it := range integrations {
		if strings.EqualFold(strings.TrimSpace(it.ID), targetID) || strings.EqualFold(strings.TrimSpace(it.Name), targetID) {
			urlStr := strings.TrimSpace(it.URL)
			title := strings.TrimSpace(it.Name)
			if urlStr != "" {
				w.store.OpenPluginPage(curPg.PluginID, curPg.PageID, title, urlStr)
				w.Invalidate()
			}
			return
		}
	}
}
