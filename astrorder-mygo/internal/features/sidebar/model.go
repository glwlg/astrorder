package sidebar

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

const defaultVisibleProjectSessions = 5

type filterOption struct {
	Value string
	Label string
}

type projectGroup struct {
	Key             string
	CatalogID       string
	ProjectID       string
	SourceID        string
	ConnectionID    string
	AgentID         string
	Label           string
	RemoteLabel     string
	Workspace       string
	Sessions        []api.Session
	TotalSessions   int
	LatestUpdatedAt string
	Pinned          bool
	MatchedBot      *api.BotSummary
	IsOffice        bool
}

type sidebarSnapshot struct {
	Dark               bool
	Connected          bool
	ConnectionError    string
	Collapsed          bool
	BotsCollapsed      bool
	HideBotProjects    bool
	ActiveSessionKey   string
	Filter             state.SidebarFilter
	ConnectionFilter   string
	AgentFilter        string
	Search             string
	Agents             map[string]api.Agent
	EnabledPlugins     map[string]bool
	SessionPins        map[string]bool
	UnreadSessions     map[string]bool
	SessionTimes       map[string]string
	ProjectAppearances      map[string]api.ProjectAppearance
	OfficeProjectKeys       map[string]bool
	OfficeProjectWorkspaces map[string]bool
	CollapsedProjects       map[string]bool
	ConnectionOptions       []filterOption
	AgentOptions            []filterOption
	PinnedSessions          []api.Session
	Projects                []projectGroup
	BotSessions             []api.Session
	ArchivedSessions        []api.Session
	BotProjectCount         int
	TotalProjectCount       int
}

type treeRowKind uint8

const (
	rowPinnedHeader treeRowKind = iota
	rowPinnedSession
	rowProjectsHeader
	rowProjectHeader
	rowProjectSession
	rowProjectExpandMore
	rowBotsHeader
	rowBotSession
	rowArchivedHeader
	rowArchivedSession
	rowEmptyState
)

type treeRow struct {
	Key           string
	Kind          treeRowKind
	Label         string
	Count         int
	Session       api.Session
	Project       *projectGroup
	Expanded      bool
	HiddenCount   int
	ShowCollapse  bool
	IsBot         bool
	ProjectHidden bool
}

func captureSidebarSnapshot(store *state.Store, now time.Time) sidebarSnapshot {
	if now.IsZero() {
		now = time.Now()
	}
	var snap sidebarSnapshot
	filtered := store.FilteredSessions(now)

	store.Read(func(st *state.State) {
		snap.Dark = st.Dark
		snap.Connected = st.Connected
		snap.ConnectionError = st.ConnectionError
		snap.Collapsed = st.Sidebar.Collapsed
		snap.BotsCollapsed = st.Sidebar.BotsCollapsed
		snap.HideBotProjects = st.Sidebar.HideBotProjects
		snap.ActiveSessionKey = st.ActiveSessionKey
		snap.Filter = st.Sidebar.Filter
		if snap.Filter == "" {
			snap.Filter = state.FilterAll
		}
		snap.ConnectionFilter = st.Sidebar.ConnectionFilter
		if snap.ConnectionFilter == "" {
			snap.ConnectionFilter = "all"
		}
		snap.AgentFilter = st.Sidebar.AgentFilter
		if snap.AgentFilter == "" {
			snap.AgentFilter = "all"
		}
		snap.Search = st.Sidebar.Search

		snap.Agents = make(map[string]api.Agent, len(st.Agents))
		for k, v := range st.Agents {
			snap.Agents[k] = v
		}
		snap.EnabledPlugins = make(map[string]bool, len(st.EnabledPlugins))
		for k, v := range st.EnabledPlugins {
			snap.EnabledPlugins[k] = v
		}
		snap.SessionPins = make(map[string]bool, len(st.SessionPins))
		for k, v := range st.SessionPins {
			if v {
				snap.SessionPins[k] = true
			}
		}
		snap.UnreadSessions = make(map[string]bool, len(st.UnreadSessions))
		for k, v := range st.UnreadSessions {
			if v {
				snap.UnreadSessions[k] = true
			}
		}
		snap.SessionTimes = make(map[string]string, len(filtered))
		for _, sess := range filtered {
			snap.SessionTimes[sess.Key()] = st.SessionActivityTime(sess)
		}
		snap.ProjectAppearances = make(map[string]api.ProjectAppearance, len(st.ProjectAppearances))
		for k, v := range st.ProjectAppearances {
			snap.ProjectAppearances[k] = v
		}
		snap.OfficeProjectKeys = make(map[string]bool, len(st.OfficeProjectKeys))
		for k, v := range st.OfficeProjectKeys {
			if v {
				snap.OfficeProjectKeys[k] = true
			}
		}
		snap.OfficeProjectWorkspaces = make(map[string]bool, len(st.OfficeProjectWorkspaces))
		for k, v := range st.OfficeProjectWorkspaces {
			if v {
				snap.OfficeProjectWorkspaces[k] = true
			}
		}
		snap.CollapsedProjects = make(map[string]bool, len(st.Sidebar.CollapsedProjects))
		for k, v := range st.Sidebar.CollapsedProjects {
			if v {
				snap.CollapsedProjects[k] = true
			}
		}

		snap.ConnectionOptions = buildConnectionOptions(st)
		snap.AgentOptions = buildAgentOptions(st)

		// Collect archived sessions matching current search/connection/agent filters
		// so both "查看已归档" filter mode and the collapsible "已归档 (N)" footer work 1:1.
		searchLower := strings.ToLower(strings.TrimSpace(st.Sidebar.Search))
		connFilter := strings.TrimSpace(st.Sidebar.ConnectionFilter)
		agentFilter := strings.TrimSpace(st.Sidebar.AgentFilter)
		for _, sess := range st.Sessions {
			if !state.IsArchivedRailSession(sess) {
				continue
			}
			if connFilter != "" && connFilter != "all" {
				sc := sess.ConnectionID
				if sc == "" {
					if ag, ok := snap.Agents[sess.AgentID]; ok && ag.ConnectionID != "" {
						sc = ag.ConnectionID
					} else {
						sc = "local"
					}
				}
				if sc != connFilter {
					continue
				}
			}
			if agentFilter != "" && agentFilter != "all" {
				ag := snap.Agents[sess.AgentID]
				if sess.AgentID != agentFilter && !strings.EqualFold(ag.Kind, agentFilter) {
					continue
				}
			}
			if searchLower != "" {
				hay := strings.ToLower(sess.Title + " " + displaySessionTitle(sess) + " " + sess.ProjectName + " " + sess.Workspace + " " + sess.ID)
				if !strings.Contains(hay, searchLower) {
					continue
				}
			}
			snap.ArchivedSessions = append(snap.ArchivedSessions, sess)
		}
		sort.Slice(snap.ArchivedSessions, func(i, j int) bool {
			ti := snap.ArchivedSessions[i].ArchivedAt
			if ti == "" {
				ti = st.SessionActivityTime(snap.ArchivedSessions[i])
			}
			tj := snap.ArchivedSessions[j].ArchivedAt
			if tj == "" {
				tj = st.SessionActivityTime(snap.ArchivedSessions[j])
			}
			if cmp := state.CompareSessionTime(ti, tj); cmp != 0 {
				return cmp > 0
			}
			return snap.ArchivedSessions[i].ID < snap.ArchivedSessions[j].ID
		})
		for _, sess := range snap.ArchivedSessions {
			if _, ok := snap.SessionTimes[sess.Key()]; !ok {
				t := sess.ArchivedAt
				if t == "" {
					t = st.SessionActivityTime(sess)
				}
				snap.SessionTimes[sess.Key()] = t
			}
		}

		if snap.Filter == state.FilterArchived {
			return
		}

		pinnedSet := make(map[string]bool)
		for _, sess := range filtered {
			if isHiddenSession(sess) {
				continue
			}
			key := sess.Key()
			if snap.SessionPins[key] {
				snap.PinnedSessions = append(snap.PinnedSessions, sess)
				pinnedSet[key] = true
			}
		}

		var regularSessions []api.Session
		for _, sess := range filtered {
			if isHiddenSession(sess) {
				continue
			}
			key := sess.Key()
			if pinnedSet[key] {
				continue
			}
			if isBotSession(sess, snap.Agents) {
				snap.BotSessions = append(snap.BotSessions, sess)
				continue
			}
			regularSessions = append(regularSessions, sess)
		}

		if snap.Filter != state.FilterPinned {
			allProjects := buildProjectGroups(st, regularSessions, snap.Agents)
			snap.TotalProjectCount = len(allProjects)
			botCount := 0
			for i := range allProjects {
				if allProjects[i].MatchedBot != nil {
					botCount++
				}
			}
			snap.BotProjectCount = botCount
			if snap.HideBotProjects && botCount > 0 {
				displayed := make([]projectGroup, 0, len(allProjects)-botCount)
				for i := range allProjects {
					if allProjects[i].MatchedBot == nil {
						displayed = append(displayed, allProjects[i])
					}
				}
				snap.Projects = displayed
			} else {
				snap.Projects = allProjects
			}
		}
	})
	return snap
}

func buildConnectionOptions(st *state.State) []filterOption {
	opts := []filterOption{{Value: "all", Label: "全部连接"}}
	seen := map[string]string{}
	add := func(connID, label string) {
		if connID == "" {
			connID = "local"
		}
		if _, ok := seen[connID]; ok {
			return
		}
		if label == "" {
			if connID == "local" {
				label = "本机"
			} else {
				label = connID
			}
		}
		seen[connID] = label
	}
	for _, ag := range st.Agents {
		conn := ag.ConnectionID
		if conn == "" {
			conn = "local"
		}
		add(conn, resolveConnectionLabel(conn, ag, st.Agents))
	}
	for _, sess := range st.Sessions {
		if sess.Archived {
			continue
		}
		conn := sess.ConnectionID
		if conn == "" {
			if ag, ok := st.Agents[sess.AgentID]; ok && ag.ConnectionID != "" {
				conn = ag.ConnectionID
			} else {
				conn = "local"
			}
		}
		add(conn, resolveConnectionLabel(conn, st.Agents[sess.AgentID], st.Agents))
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == "local" {
			return true
		}
		if keys[j] == "local" {
			return false
		}
		return seen[keys[i]] < seen[keys[j]]
	})
	for _, k := range keys {
		opts = append(opts, filterOption{Value: k, Label: seen[k]})
	}
	return opts
}

func buildAgentOptions(st *state.State) []filterOption {
	opts := []filterOption{{Value: "all", Label: "全部 Agent"}}
	seen := map[string]string{}
	for _, ag := range st.Agents {
		k := strings.ToLower(strings.TrimSpace(ag.Kind))
		if k == "" {
			k = strings.ToLower(strings.TrimSpace(ag.ID))
		}
		if k == "" {
			continue
		}
		if _, ok := seen[k]; !ok {
			seen[k] = agentKindDisplayName(k)
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		opts = append(opts, filterOption{Value: k, Label: seen[k]})
	}
	return opts
}

func isRawSSHHashID(id string) bool {
	s := strings.ToLower(strings.TrimSpace(id))
	var rest string
	switch {
	case strings.HasPrefix(s, "ssh-"):
		rest = s[4:]
	case strings.HasPrefix(s, "hermes-ssh-"):
		rest = s[len("hermes-ssh-"):]
	default:
		return false
	}
	hexOnly := strings.ReplaceAll(rest, "-", "")
	if len(hexOnly) < 8 {
		return false
	}
	for i := 0; i < len(hexOnly); i++ {
		ch := hexOnly[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return false
		}
	}
	return true
}

func isBareAgentKindName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "antigravity", "codex", "hermes", "grok", "claude", "claude code", "agy":
		return true
	default:
		return false
	}
}

func extractAgentMachineName(ag api.Agent) string {
	name := strings.TrimSpace(ag.Name)
	if name == "" {
		return ""
	}
	agentKinds := []string{"antigravity", "claude code", "codex", "hermes", "grok", "claude", "agy"}
	for changed := true; changed; {
		changed = false
		parts := strings.Split(name, "·")
		if len(parts) > 1 {
			first := strings.TrimSpace(parts[0])
			last := strings.TrimSpace(parts[len(parts)-1])
			for _, k := range agentKinds {
				if strings.EqualFold(first, k) {
					name = strings.TrimSpace(strings.Join(parts[1:], " · "))
					changed = true
					break
				}
			}
			if changed {
				continue
			}
			for _, k := range agentKinds {
				if strings.EqualFold(last, k) {
					name = strings.TrimSpace(strings.Join(parts[:len(parts)-1], " · "))
					changed = true
					break
				}
			}
		}
	}
	name = strings.TrimSpace(name)
	if name == "" || isBareAgentKindName(name) || isRawSSHHashID(name) {
		return ""
	}
	return name
}

func fallbackRemoteConnLabel(connID string) string {
	c := strings.TrimSpace(connID)
	if c == "" || strings.EqualFold(c, "local") {
		return ""
	}
	lower := strings.ToLower(c)
	if strings.HasPrefix(lower, "wsl:") {
		if distro := strings.TrimSpace(c[4:]); distro != "" {
			return distro
		}
		return "WSL"
	}
	if isRawSSHHashID(c) {
		return "远程"
	}
	return c
}

func resolveConnectionLabel(connID string, ag api.Agent, agents map[string]api.Agent) string {
	c := strings.TrimSpace(connID)
	if c == "" || strings.EqualFold(c, "local") {
		return "本机"
	}
	if label := extractAgentMachineName(ag); label != "" {
		return label
	}
	if len(agents) > 0 {
		ids := make([]string, 0, len(agents))
		for id := range agents {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			cand := agents[id]
			if strings.TrimSpace(cand.ConnectionID) == c || strings.TrimSpace(cand.SourceID) == c {
				if label := extractAgentMachineName(cand); label != "" {
					return label
				}
			}
		}
	}
	return fallbackRemoteConnLabel(c)
}

func resolveRemoteLabel(sourceID, connID, agentID string, agents map[string]api.Agent) string {
	c := strings.TrimSpace(connID)
	src := strings.TrimSpace(sourceID)
	ag, hasAg := agents[agentID]
	if c == "" && hasAg {
		c = strings.TrimSpace(ag.ConnectionID)
	}
	if strings.EqualFold(c, "local") {
		return ""
	}
	isRemote := c != "" ||
		strings.HasPrefix(strings.ToLower(src), "hermes-ssh-") ||
		strings.HasPrefix(strings.ToLower(src), "ssh-")
	if !isRemote {
		return ""
	}
	if hasAg {
		if label := extractAgentMachineName(ag); label != "" {
			return label
		}
	}
	if len(agents) > 0 {
		ids := make([]string, 0, len(agents))
		for id := range agents {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			cand := agents[id]
			matchConn := c != "" && (strings.TrimSpace(cand.ConnectionID) == c || strings.TrimSpace(cand.SourceID) == c)
			matchSrc := src != "" && strings.TrimSpace(cand.SourceID) == src
			if matchConn || matchSrc {
				if label := extractAgentMachineName(cand); label != "" {
					return label
				}
			}
		}
	}
	if label := fallbackRemoteConnLabel(c); label != "" {
		return label
	}
	return "远程"
}

func connectionLabel(connID string, ag api.Agent) string {
	return resolveConnectionLabel(connID, ag, nil)
}

func normalizeBotWorkspace(ws string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(ws), `\`, "/"), "/")
	if len(norm) >= 7 && strings.HasPrefix(strings.ToLower(norm), "//?/") && norm[5] == ':' && norm[6] == '/' {
		norm = norm[4:]
	}
	if len(norm) >= 2 && norm[1] == ':' {
		return strings.ToLower(norm)
	}
	return norm
}

func normalizeBotConnection(connID string) string {
	trimmed := strings.TrimSpace(connID)
	if trimmed == "" || strings.EqualFold(trimmed, "local") {
		return ""
	}
	return trimmed
}

func findBotForWorkspace(bots []api.BotSummary, workspace, connectionID string) *api.BotSummary {
	targetWs := normalizeBotWorkspace(workspace)
	if targetWs == "" || len(bots) == 0 {
		return nil
	}
	targetWsLower := strings.ToLower(targetWs)
	targetConn := normalizeBotConnection(connectionID)

	for i := range bots {
		if normalizeBotWorkspace(bots[i].Workspace) == targetWs &&
			normalizeBotConnection(bots[i].ConnectionID) == targetConn {
			matched := bots[i]
			return &matched
		}
	}
	for i := range bots {
		if strings.ToLower(normalizeBotWorkspace(bots[i].Workspace)) == targetWsLower &&
			normalizeBotConnection(bots[i].ConnectionID) == targetConn {
			matched := bots[i]
			return &matched
		}
	}
	return nil
}

func normalizeOfficeWorkspacePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	norm := strings.TrimRight(strings.ReplaceAll(s, `\`, "/"), "/")
	if len(norm) >= 7 && strings.HasPrefix(strings.ToLower(norm), "//?/") && norm[5] == ':' && norm[6] == '/' {
		norm = norm[4:]
	}
	return strings.ToLower(norm)
}

func isProjectInOfficeMode(officeKeys, officeWorkspaces map[string]bool, g *projectGroup) bool {
	if g == nil {
		return false
	}
	if g.MatchedBot != nil && g.MatchedBot.OfficeMode {
		return true
	}
	if len(officeKeys) > 0 {
		if officeKeys[g.Key] ||
			(g.CatalogID != "" && officeKeys[g.CatalogID]) ||
			(g.ProjectID != "" && officeKeys[g.ProjectID]) {
			return true
		}
		if g.ProjectID != "" && g.ProjectID != "__no_project__" {
			suffix := "\x00" + g.ProjectID
			for k, enabled := range officeKeys {
				if enabled && strings.HasSuffix(k, suffix) {
					return true
				}
			}
		}
	}
	if len(officeWorkspaces) > 0 {
		if normWs := normalizeOfficeWorkspacePath(g.Workspace); normWs != "" {
			if officeWorkspaces[normWs] {
				return true
			}
			for wsKey, enabled := range officeWorkspaces {
				if enabled && normalizeOfficeWorkspacePath(wsKey) == normWs {
					return true
				}
			}
		}
	}
	return false
}

func effectiveProjectConnectionID(g *projectGroup, agents map[string]api.Agent) string {
	if g == nil {
		return ""
	}
	if c := strings.TrimSpace(g.ConnectionID); c != "" {
		return c
	}
	for _, sess := range g.Sessions {
		if c := strings.TrimSpace(sess.ConnectionID); c != "" {
			return c
		}
	}
	if g.AgentID != "" {
		if ag, ok := agents[g.AgentID]; ok && strings.TrimSpace(ag.ConnectionID) != "" {
			return strings.TrimSpace(ag.ConnectionID)
		}
	}
	return ""
}

func agentKindDisplayName(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "antigravity", "agy":
		return "Antigravity"
	case "codex", "openai":
		return "Codex"
	case "hermes":
		return "Hermes"
	case "grok":
		return "Grok"
	case "claude":
		return "Claude"
	default:
		if kind == "" {
			return "Agent"
		}
		return strings.ToUpper(kind[:1]) + kind[1:]
	}
}

func isHiddenSession(sess api.Session) bool {
	return state.IsHiddenRailSession(sess)
}

func isManagedNoosphereWorkspace(ws string) bool {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(ws), `\`, "/"))
	return strings.Contains(norm, "/noosphere-realms/") || strings.HasSuffix(norm, "/noosphere-realms")
}

func isBotSession(sess api.Session, agents map[string]api.Agent) bool {
	nk := strings.ToLower(strings.TrimSpace(sess.NativeKind))
	if nk == "bot" || nk == "bot_group" || strings.HasPrefix(nk, "bot-") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(sess.ProjectID)), "bot:") {
		return true
	}
	for _, tag := range sess.Tags {
		t := strings.ToLower(strings.TrimSpace(tag))
		if t == "bot" || strings.HasPrefix(t, "bot:") {
			return true
		}
	}
	if ag, ok := agents[sess.AgentID]; ok {
		ak := strings.ToLower(strings.TrimSpace(ag.Kind))
		if ak == "bot" || strings.HasPrefix(ak, "bot-") {
			return true
		}
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(sess.AgentID)), "bot:")
}

func (g *projectGroup) newSessionTarget() string {
	if g == nil {
		return ""
	}
	if g.CatalogID != "" {
		return g.CatalogID
	}
	if g.ProjectID != "" {
		return g.ProjectID
	}
	return g.Key
}

func workspaceKeyExact(ws string) string {
	v := strings.TrimSpace(ws)
	if v == "" {
		return ""
	}
	isWin := (len(v) >= 3 && ((v[0] >= 'a' && v[0] <= 'z') || (v[0] >= 'A' && v[0] <= 'Z')) && v[1] == ':' && (v[2] == '\\' || v[2] == '/')) ||
		strings.HasPrefix(v, `\\`) ||
		strings.HasPrefix(v, `//`)
	if !isWin {
		trimmed := strings.TrimRight(v, "/")
		if trimmed == "" {
			return "/"
		}
		return trimmed
	}
	norm := strings.ReplaceAll(v, `\`, "/")
	lower := strings.ToLower(norm)
	if strings.HasPrefix(lower, "//?/unc/") {
		norm = "//" + norm[8:]
	} else if len(norm) >= 7 && strings.HasPrefix(lower, "//?/") && norm[5] == ':' && norm[6] == '/' {
		norm = norm[4:]
	}
	return strings.ToLower(strings.TrimRight(norm, "/"))
}

func projectSourceKey(sourceID, connectionID, agentID string, agents map[string]api.Agent) string {
	if s := strings.TrimSpace(sourceID); s != "" {
		return s
	}
	if agentID != "" {
		if ag, ok := agents[agentID]; ok && strings.TrimSpace(ag.SourceID) != "" {
			return strings.TrimSpace(ag.SourceID)
		}
	}
	if c := strings.TrimSpace(connectionID); c != "" {
		return c
	}
	if agentID != "" {
		if ag, ok := agents[agentID]; ok && strings.TrimSpace(ag.ConnectionID) != "" {
			return strings.TrimSpace(ag.ConnectionID)
		}
	}
	if a := strings.TrimSpace(agentID); a != "" {
		return a
	}
	return "unknown-source"
}

func projectConnectionScope(source, connectionID string, ag api.Agent, hasAg bool) string {
	conn := strings.TrimSpace(connectionID)
	if conn == "" && hasAg {
		conn = strings.TrimSpace(ag.ConnectionID)
	}
	if conn != "" {
		return "connection:" + conn
	}
	if hasAg ||
		source == "local" ||
		source == "local-codex" ||
		source == "local-antigravity" ||
		source == "local-grok" ||
		strings.HasPrefix(source, "local-hermes-") ||
		strings.HasPrefix(source, "hermes-local-") {
		return "connection:local"
	}
	return "source:" + source
}

func normalizeWorkspacePath(ws string) string {
	s := strings.TrimSpace(ws)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")
	s = strings.TrimRight(s, "/")
	return strings.ToLower(s)
}

func workspaceBasename(ws string) string {
	s := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(ws), `\`, "/"), "/")
	if s == "" {
		return ""
	}
	b := path.Base(s)
	if b == "." || b == "/" {
		return s
	}
	return b
}

func buildProjectGroups(st *state.State, sessions []api.Session, agents map[string]api.Agent) []projectGroup {
	groups := make(map[string]*projectGroup)
	projectAliases := make(map[string]string)
	byProjectID := make(map[string]string)
	byWorkspaceScope := make(map[string]string)
	byName := make(map[string]string)

	connFilter := strings.TrimSpace(st.Sidebar.ConnectionFilter)
	agentFilter := strings.TrimSpace(st.Sidebar.AgentFilter)
	search := strings.ToLower(strings.TrimSpace(st.Sidebar.Search))

	matchesConnAndAgent := func(connID, agentID string) bool {
		if connFilter != "" && connFilter != "all" {
			c := connID
			if c == "" {
				if ag, ok := agents[agentID]; ok && ag.ConnectionID != "" {
					c = ag.ConnectionID
				} else {
					c = "local"
				}
			}
			if c != connFilter {
				return false
			}
		}
		if agentFilter != "" && agentFilter != "all" && agentID != "" {
			ag := agents[agentID]
			if agentID != agentFilter && !strings.EqualFold(ag.Kind, agentFilter) {
				return false
			}
		}
		return true
	}

	for _, p := range st.Projects {
		if isManagedNoosphereWorkspace(p.Workspace) {
			continue
		}
		if !matchesConnAndAgent(p.ConnectionID, p.AgentID) {
			continue
		}
		source := projectSourceKey(p.SourceID, p.ConnectionID, p.AgentID, agents)
		ag, hasAg := agents[p.AgentID]
		loc := projectConnectionScope(source, p.ConnectionID, ag, hasAg)
		wsExact := workspaceKeyExact(p.Workspace)
		wsNorm := normalizeWorkspacePath(p.Workspace)
		wsScope := loc + "\x00" + wsExact
		wsScopeNorm := loc + "\x00" + wsNorm

		var key string
		if strings.TrimSpace(p.ProjectID) != "" {
			key = "project:" + source + "\x00" + strings.TrimSpace(p.ProjectID)
		} else if wsExact != "" {
			key = "workspace:" + loc + "\x00" + wsExact
		} else if strings.TrimSpace(p.ID) != "" {
			key = strings.TrimSpace(p.ID)
		} else {
			key = "unmarked:" + source
		}

		if wsExact != "" && p.ProjectID != "__no_project__" {
			existingKey := byWorkspaceScope[wsScope]
			if existingKey == "" && wsNorm != "" {
				existingKey = byWorkspaceScope[wsScopeNorm]
			}
			if existingKey != "" {
				projectAliases[key] = existingKey
				if existing := groups[existingKey]; existing != nil && p.SessionCount > 0 {
					existing.TotalSessions += p.SessionCount
				}
				if p.ID != "" {
					byProjectID[p.ID] = existingKey
				}
				if p.ProjectID != "" {
					byProjectID[p.ProjectID] = existingKey
				}
				continue
			}
		}

		label := strings.TrimSpace(p.ProjectName)
		if label == "" {
			label = workspaceBasename(p.Workspace)
		}
		if label == "" {
			label = "未标记项目"
		}
		remote := resolveRemoteLabel(p.SourceID, p.ConnectionID, p.AgentID, agents)
		initialCount := p.SessionCount
		if initialCount < 0 {
			initialCount = 0
		}
		g := &projectGroup{
			Key:             key,
			CatalogID:       p.ID,
			ProjectID:       p.ProjectID,
			SourceID:        p.SourceID,
			ConnectionID:    p.ConnectionID,
			AgentID:         p.AgentID,
			Label:           label,
			RemoteLabel:     remote,
			Workspace:       p.Workspace,
			TotalSessions:   initialCount,
			LatestUpdatedAt: p.UpdatedAt,
			Pinned:          st.PinnedProjects[key] || st.PinnedProjects[p.ID] || st.PinnedProjects[p.ProjectID],
		}
		groups[key] = g
		if p.ID != "" {
			byProjectID[p.ID] = key
		}
		if p.ProjectID != "" && p.ProjectID != "__no_project__" {
			byProjectID[p.ProjectID] = key
		}
		if wsExact != "" && p.ProjectID != "__no_project__" {
			byWorkspaceScope[wsScope] = key
			if wsNorm != "" {
				byWorkspaceScope[wsScopeNorm] = key
			}
		}
		if ln := strings.ToLower(strings.TrimSpace(p.ProjectName)); ln != "" && p.ProjectID != "__no_project__" {
			byName[source+"\x00"+ln] = key
		}
	}

	for _, sess := range sessions {
		ws := sess.WorktreeRootWorkspace
		if ws == "" {
			ws = sess.Workspace
		}
		if isManagedNoosphereWorkspace(ws) {
			continue
		}
		source := projectSourceKey(sess.SourceID, sess.ConnectionID, sess.AgentID, agents)
		ag, hasAg := agents[sess.AgentID]
		loc := projectConnectionScope(source, sess.ConnectionID, ag, hasAg)
		wsExact := workspaceKeyExact(ws)
		wsNorm := normalizeWorkspacePath(ws)
		wsScope := loc + "\x00" + wsExact
		wsScopeNorm := loc + "\x00" + wsNorm
		pname := strings.ToLower(strings.TrimSpace(sess.ProjectName))
		pid := strings.TrimSpace(sess.ProjectID)

		targetKey := "unmarked:" + source
		nativeKey := "project:" + source + "\x00" + pid
		if pid != "" && pid != "__no_project__" {
			if _, ok := groups[nativeKey]; ok {
				targetKey = nativeKey
			} else if alias, ok := projectAliases[nativeKey]; ok {
				targetKey = alias
			} else if k, ok := byProjectID[pid]; ok {
				targetKey = k
			} else if wsExact != "" {
				if k, ok := byWorkspaceScope[wsScope]; ok {
					targetKey = k
				} else if k, ok := byWorkspaceScope[wsScopeNorm]; ok {
					targetKey = k
				} else {
					targetKey = "workspace:" + loc + "\x00" + wsExact
				}
			} else if pname != "" && byName[source+"\x00"+pname] != "" {
				targetKey = byName[source+"\x00"+pname]
			} else {
				targetKey = nativeKey
			}
		} else if wsExact != "" {
			if k, ok := byWorkspaceScope[wsScope]; ok {
				targetKey = k
			} else if k, ok := byWorkspaceScope[wsScopeNorm]; ok {
				targetKey = k
			} else {
				targetKey = "workspace:" + loc + "\x00" + wsExact
			}
		} else if pname != "" && byName[source+"\x00"+pname] != "" {
			targetKey = byName[source+"\x00"+pname]
		} else if pid == "__no_project__" || pname == "home" {
			homeKey := "project:" + source + "\x00__no_project__"
			if _, ok := groups[homeKey]; ok {
				targetKey = homeKey
			}
		}

		g, ok := groups[targetKey]
		if !ok {
			label := strings.TrimSpace(sess.ProjectName)
			if label == "" {
				label = workspaceBasename(ws)
			}
			if label == "" {
				label = "未标记项目"
			}
			remote := resolveRemoteLabel(sess.SourceID, sess.ConnectionID, sess.AgentID, agents)
			g = &projectGroup{
				Key:             targetKey,
				ProjectID:       sess.ProjectID,
				SourceID:        sess.SourceID,
				ConnectionID:    sess.ConnectionID,
				AgentID:         sess.AgentID,
				Label:           label,
				RemoteLabel:     remote,
				Workspace:       ws,
				LatestUpdatedAt: st.SessionActivityTime(sess),
				Pinned:          st.PinnedProjects[targetKey] || st.PinnedProjects[sess.ProjectID],
			}
			groups[targetKey] = g
			if pid != "" && pid != "__no_project__" {
				byProjectID[pid] = targetKey
			}
			if wsExact != "" {
				byWorkspaceScope[wsScope] = targetKey
				if wsNorm != "" {
					byWorkspaceScope[wsScopeNorm] = targetKey
				}
			}
		}
		if g.AgentID == "" {
			g.AgentID = sess.AgentID
		}
		if g.SourceID == "" {
			g.SourceID = sess.SourceID
		}
		if g.ConnectionID == "" {
			g.ConnectionID = sess.ConnectionID
		}
		if g.ProjectID == "" {
			g.ProjectID = sess.ProjectID
		}
		if g.Workspace == "" {
			g.Workspace = ws
		}
		g.Sessions = append(g.Sessions, sess)
		if len(g.Sessions) > g.TotalSessions {
			g.TotalSessions = len(g.Sessions)
		}
		if sessAt := st.SessionActivityTime(sess); state.CompareSessionTime(sessAt, g.LatestUpdatedAt) > 0 {
			g.LatestUpdatedAt = sessAt
		}
	}

	unfiltered := st.Sidebar.Filter == state.FilterAll && search == ""
	orderIdx := make(map[string]int, len(st.ProjectOrder))
	for i, k := range st.ProjectOrder {
		orderIdx[k] = i
	}
	orderOf := func(g projectGroup) (int, bool) {
		for _, k := range []string{g.Key, g.CatalogID, g.ProjectID} {
			if k != "" {
				if idx, ok := orderIdx[k]; ok {
					return idx, true
				}
			}
		}
		return 0, false
	}

	out := make([]projectGroup, 0, len(groups))
	for _, g := range groups {
		if st.Sidebar.Filter != state.FilterAll && len(g.Sessions) == 0 {
			continue
		}
		if search != "" && len(g.Sessions) == 0 && !strings.Contains(strings.ToLower(g.Label), search) {
			continue
		}
		if !unfiltered {
			g.TotalSessions = len(g.Sessions)
		}
		effConn := effectiveProjectConnectionID(g, agents)
		g.RemoteLabel = resolveRemoteLabel(g.SourceID, effConn, g.AgentID, agents)
		g.MatchedBot = findBotForWorkspace(st.Bots, g.Workspace, effConn)
		g.IsOffice = isProjectInOfficeMode(st.OfficeProjectKeys, st.OfficeProjectWorkspaces, g)
		out = append(out, *g)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		oi, hasI := orderOf(out[i])
		oj, hasJ := orderOf(out[j])
		if hasI != hasJ {
			return hasI
		}
		if hasI && oi != oj {
			return oi < oj
		}
		if cmp := state.CompareSessionTime(out[i].LatestUpdatedAt, out[j].LatestUpdatedAt); cmp != 0 {
			return cmp > 0
		}
		li := strings.ToLower(out[i].Label)
		lj := strings.ToLower(out[j].Label)
		if li != lj {
			return li < lj
		}
		return out[i].Key < out[j].Key
	})

	return out
}

func flattenTreeRows(snap *sidebarSnapshot, expandedMore map[string]bool, archivedExpanded bool) []treeRow {
	var rows []treeRow

	if snap.Filter == state.FilterArchived {
		for _, sess := range snap.ArchivedSessions {
			rows = append(rows, treeRow{
				Key:     "arch:" + sess.Key(),
				Kind:    rowArchivedSession,
				Session: sess,
			})
		}
		if len(rows) == 0 {
			rows = append(rows, treeRow{
				Key:   "empty",
				Kind:  rowEmptyState,
				Label: "暂无已归档会话",
			})
		}
		return rows
	}

	if len(snap.PinnedSessions) > 0 {
		rows = append(rows, treeRow{
			Key:   "sec:pinned",
			Kind:  rowPinnedHeader,
			Label: "置顶",
			Count: len(snap.PinnedSessions),
		})
		for _, sess := range snap.PinnedSessions {
			rows = append(rows, treeRow{
				Key:     "pin:" + sess.Key(),
				Kind:    rowPinnedSession,
				Session: sess,
			})
		}
	}

	if len(snap.Projects) > 0 || (snap.HideBotProjects && snap.BotProjectCount > 0) {
		rows = append(rows, treeRow{
			Key:   "sec:projects",
			Kind:  rowProjectsHeader,
			Label: "项目",
			Count: len(snap.Projects),
		})
		for i := range snap.Projects {
			proj := &snap.Projects[i]
			collapsed := snap.CollapsedProjects[proj.Key]
			rows = append(rows, treeRow{
				Key:      "proj:" + proj.Key,
				Kind:     rowProjectHeader,
				Project:  proj,
				Expanded: !collapsed,
				Count:    proj.TotalSessions,
			})
			if collapsed {
				continue
			}
			visible := len(proj.Sessions)
			isExpandedMore := expandedMore[proj.Key]
			if !isExpandedMore && visible > defaultVisibleProjectSessions {
				visible = defaultVisibleProjectSessions
			}
			for j := 0; j < visible; j++ {
				sess := proj.Sessions[j]
				rows = append(rows, treeRow{
					Key:     "sess:" + sess.Key(),
					Kind:    rowProjectSession,
					Session: sess,
					Project: proj,
				})
			}
			if len(proj.Sessions) > defaultVisibleProjectSessions {
				if !isExpandedMore {
					rows = append(rows, treeRow{
						Key:         "more:" + proj.Key,
						Kind:        rowProjectExpandMore,
						Project:     proj,
						HiddenCount: len(proj.Sessions) - visible,
					})
				} else {
					rows = append(rows, treeRow{
						Key:          "less:" + proj.Key,
						Kind:         rowProjectExpandMore,
						Project:      proj,
						ShowCollapse: true,
					})
				}
			}
		}
	}

	if len(snap.BotSessions) > 0 {
		rows = append(rows, treeRow{
			Key:      "sec:bots",
			Kind:     rowBotsHeader,
			Label:    fmt.Sprintf("Bot (%d)", len(snap.BotSessions)),
			Count:    len(snap.BotSessions),
			Expanded: !snap.BotsCollapsed,
		})
		if !snap.BotsCollapsed {
			for _, sess := range snap.BotSessions {
				rows = append(rows, treeRow{
					Key:     "bot:" + sess.Key(),
					Kind:    rowBotSession,
					Session: sess,
					IsBot:   true,
				})
			}
		}
	}

	if len(snap.ArchivedSessions) > 0 {
		activeIsArchived := false
		for _, sess := range snap.ArchivedSessions {
			if sess.Key() == snap.ActiveSessionKey {
				activeIsArchived = true
				break
			}
		}
		showArch := archivedExpanded || activeIsArchived
		rows = append(rows, treeRow{
			Key:      "sec:archived",
			Kind:     rowArchivedHeader,
			Label:    fmt.Sprintf("已归档 (%d)", len(snap.ArchivedSessions)),
			Count:    len(snap.ArchivedSessions),
			Expanded: showArch,
		})
		if showArch {
			for _, sess := range snap.ArchivedSessions {
				rows = append(rows, treeRow{
					Key:     "arch:" + sess.Key(),
					Kind:    rowArchivedSession,
					Session: sess,
				})
			}
		}
	}

	if len(rows) == 0 {
		msg := "尚无会话"
		if snap.Search != "" || snap.Filter != state.FilterAll || snap.ConnectionFilter != "all" || snap.AgentFilter != "all" {
			msg = "没有符合筛选条件的会话"
		}
		rows = append(rows, treeRow{
			Key:   "empty",
			Kind:  rowEmptyState,
			Label: msg,
		})
	}

	return rows
}

func lookupProjectAppearanceWithKey(
	appearances map[string]api.ProjectAppearance,
	agents map[string]api.Agent,
	g *projectGroup,
) (api.ProjectAppearance, string, bool) {
	if g == nil || len(appearances) == 0 {
		return api.ProjectAppearance{}, "", false
	}

	var candidates []string
	addCand := func(k string) {
		if k != "" {
			candidates = append(candidates, k)
		}
	}

	// 1. Exact proj.Key
	addCand(g.Key)

	// 2. Exact project:<source>\x00<project_id>
	if g.ProjectID != "" {
		var sources []string
		addSrc := func(s string) {
			s = strings.TrimSpace(s)
			if s == "" {
				return
			}
			for _, ex := range sources {
				if ex == s {
					return
				}
			}
			sources = append(sources, s)
		}
		addSrc(projectSourceKey(g.SourceID, g.ConnectionID, g.AgentID, agents))
		addSrc(g.SourceID)
		addSrc(g.ConnectionID)
		addSrc(g.AgentID)
		if ag, ok := agents[g.AgentID]; ok {
			addSrc(ag.SourceID)
			addSrc(ag.ConnectionID)
		}
		for _, src := range sources {
			addCand("project:" + src + "\x00" + g.ProjectID)
		}
	}

	// 3. Exact workspace:connection:<conn>\x00<norm_ws> & workspace:<scope>\x00<wsKey>
	if g.Workspace != "" {
		ag, hasAg := agents[g.AgentID]
		src := projectSourceKey(g.SourceID, g.ConnectionID, g.AgentID, agents)
		scope := projectConnectionScope(src, g.ConnectionID, ag, hasAg)
		wsExact := workspaceKeyExact(g.Workspace)
		wsNorm := normalizeWorkspacePath(g.Workspace)
		for _, sc := range []string{scope, "connection:local"} {
			if wsExact != "" {
				addCand("workspace:" + sc + "\x00" + wsExact)
			}
			if wsNorm != "" && wsNorm != wsExact {
				addCand("workspace:" + sc + "\x00" + wsNorm)
			}
		}
	}

	// Legacy direct keys (CatalogID / ProjectID / Workspace)
	addCand(g.CatalogID)
	addCand(g.ProjectID)
	addCand(g.Workspace)

	for _, k := range candidates {
		if ap, ok := appearances[k]; ok {
			return ap, k, true
		}
	}

	// 4. Deterministic smart fallback scan:
	//    any appearance map key ending with "\x00" + proj.ProjectID or matching normalized workspace.
	keys := make([]string, 0, len(appearances))
	for k := range appearances {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if g.ProjectID != "" && g.ProjectID != "__no_project__" {
		suffix := "\x00" + g.ProjectID
		for _, k := range keys {
			if strings.HasSuffix(k, suffix) {
				return appearances[k], k, true
			}
		}
	}
	if wsNorm := normalizeWorkspacePath(g.Workspace); wsNorm != "" {
		for _, k := range keys {
			tail := k
			if idx := strings.LastIndexByte(k, 0); idx >= 0 {
				tail = k[idx+1:]
			} else if strings.HasPrefix(k, "workspace:") {
				tail = strings.TrimPrefix(k, "workspace:")
			} else if strings.HasPrefix(k, "ws:") {
				tail = strings.TrimPrefix(k, "ws:")
			}
			if normalizeWorkspacePath(tail) == wsNorm {
				return appearances[k], k, true
			}
		}
	}
	return api.ProjectAppearance{}, "", false
}

func lookupProjectAppearance(appearances map[string]api.ProjectAppearance, agents map[string]api.Agent, g *projectGroup) api.ProjectAppearance {
	ap, _, _ := lookupProjectAppearanceWithKey(appearances, agents, g)
	return ap
}

func displaySessionTitle(sess api.Session) string {
	t := strings.TrimSpace(sess.Title)
	lower := strings.ToLower(t)
	switch lower {
	case "", "untitled", "untitled session", "astrorder 远程会话", "未命名", "未命名会话", "new session", "新会话":
		if strings.Contains(strings.ToLower(sess.AgentID), "hermes") {
			return "未命名会话"
		}
		if base := workspaceBasename(sess.Workspace); base != "" {
			return base
		}
		return "未命名会话"
	default:
		return t
	}
}

func formatRelativeTime(iso string, now time.Time) string {
	s := strings.TrimSpace(iso)
	if s == "" {
		return ""
	}
	ts, ok := state.ParseSessionTime(s)
	if !ok {
		if len(s) >= 10 && !strings.HasPrefix(s, "1970-") {
			return s[5:10]
		}
		return ""
	}
	if now.IsZero() {
		now = time.Now()
	}
	diff := now.Sub(ts)
	if diff < 0 {
		return ts.Format("01-02")
	}
	switch {
	case diff < time.Minute:
		return "刚刚"
	case diff < time.Hour:
		return fmt.Sprintf("%d分钟前", int(diff/time.Minute))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%d小时前", int(diff/time.Hour))
	case diff < 48*time.Hour:
		return "昨天"
	case diff < 7*24*time.Hour:
		return fmt.Sprintf("%d天前", int(diff/(24*time.Hour)))
	case ts.Year() == now.Year():
		return ts.Format("01-02")
	default:
		return ts.Format("2006-01-02")
	}
}

func findOptionLabel(opts []filterOption, val string) string {
	for _, o := range opts {
		if o.Value == val {
			return o.Label
		}
	}
	if len(opts) > 0 {
		return opts[0].Label
	}
	return ""
}

func canonicalAgentKind(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "antigravity-ssh" {
		return "antigravity"
	}
	return k
}

// isLinkedWorktreeSession matches SessionRail.tsx:808-814.
func isLinkedWorktreeSession(sess api.Session) bool {
	root := normalizeWorkspacePath(sess.WorktreeRootWorkspace)
	ws := normalizeWorkspacePath(sess.Workspace)
	return root != "" && ws != "" && root != ws
}

// isSessionOfficeMode matches officeWorkspaceMode.ts isSessionInOfficeMode.
func isSessionOfficeMode(officeKeys, officeWorkspaces map[string]bool, globalOffice bool, sess api.Session) bool {
	if globalOffice {
		return true
	}
	ws := sess.WorktreeRootWorkspace
	if strings.TrimSpace(ws) == "" {
		ws = sess.Workspace
	}
	if normWS := normalizeOfficeWorkspacePath(ws); normWS != "" {
		if officeWorkspaces[normWS] {
			return true
		}
		for k, on := range officeWorkspaces {
			if on && normalizeOfficeWorkspacePath(k) == normWS {
				return true
			}
		}
	}
	if pid := strings.TrimSpace(sess.ProjectID); pid != "" && pid != "__no_project__" {
		suffix := "\x00" + pid
		for k, on := range officeKeys {
			if on && (k == pid || strings.HasSuffix(k, suffix)) {
				return true
			}
		}
	}
	return false
}

// canMoveSessionProject matches SessionRail.tsx:631-643.
func canMoveSessionProject(sess api.Session, agents map[string]api.Agent) bool {
	ag, ok := agents[sess.AgentID]
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(ag.Kind)) {
	case "antigravity", "antigravity-ssh", "codex", "codex-ssh", "hermes", "ssh", "grok", "grok-ssh":
		return true
	default:
		return false
	}
}

// sessionHandoffTargets matches frontend/src/domain/handoff.ts + HandoffDialog.tsx:42-45.
func sessionHandoffTargets(sess api.Session, agents map[string]api.Agent, enabledPlugins map[string]bool) []api.Agent {
	source, ok := agents[sess.AgentID]
	if !ok {
		return nil
	}
	srcKind := canonicalAgentKind(source.Kind)
	if srcKind != "codex" && srcKind != "hermes" && srcKind != "antigravity" {
		return nil
	}
	env := normalizeAgentEnv(source.ConnectionID)
	sessEnv := normalizeAgentEnv(sess.ConnectionID)
	if sessEnv != env {
		return nil
	}
	var out []api.Agent
	for _, ag := range agents {
		k := canonicalAgentKind(ag.Kind)
		if k != "codex" && k != "hermes" && k != "grok" && k != "antigravity" {
			continue
		}
		if normalizeAgentEnv(ag.ConnectionID) != env {
			continue
		}
		if !isAgentReadyForModal(ag) || !isAgentKindEnabledForModal(enabledPlugins, ag.Kind) {
			continue
		}
		out = append(out, ag)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID == sess.AgentID && out[j].ID != sess.AgentID {
			return true
		}
		if out[j].ID == sess.AgentID && out[i].ID != sess.AgentID {
			return false
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// moveProjectInOrder moves source before/after target in order (matching projectOrder.ts moveProject).
func moveProjectInOrder(order []string, source, target string) []string {
	if source == "" || target == "" || source == target {
		return append([]string(nil), order...)
	}
	res := make([]string, 0, len(order)+2)
	seen := make(map[string]bool, len(order)+2)
	for _, k := range order {
		if k != "" && !seen[k] {
			seen[k] = true
			res = append(res, k)
		}
	}
	if !seen[source] {
		res = append(res, source)
	}
	if !seen[target] {
		res = append(res, target)
	}
	srcIdx, dstIdx := -1, -1
	for i, k := range res {
		if k == source {
			srcIdx = i
		}
		if k == target {
			dstIdx = i
		}
	}
	if srcIdx < 0 || dstIdx < 0 || srcIdx == dstIdx {
		return res
	}
	item := res[srcIdx]
	res = append(res[:srcIdx], res[srcIdx+1:]...)
	if dstIdx > len(res) {
		dstIdx = len(res)
	}
	out := make([]string, 0, len(res)+1)
	out = append(out, res[:dstIdx]...)
	out = append(out, item)
	out = append(out, res[dstIdx:]...)
	return out
}
