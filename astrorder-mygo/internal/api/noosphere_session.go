package api

import (
	"context"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

// NormalizeWorkspacePath normalizes a local/WSL/Windows workspace path for stable comparison,
// matching frontend/src/features/chat/NoosphereUnifiedHome.tsx normalizeWorkspacePath.
func NormalizeWorkspacePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")
	if len(s) > 1 {
		s = strings.TrimRight(s, "/")
	}
	if len(s) >= 3 && s[0] >= 'A' && s[0] <= 'Z' && s[1] == ':' && s[2] == '/' {
		s = strings.ToLower(s[:1]) + s[1:]
	}
	return s
}

// IsManagedNoosphereWorkspace reports whether a workspace path belongs to Astrorder's
// managed per-realm Noosphere workspaces (.../noosphere-realms/<slug>), matching
// frontend/src/components/sessionRailModel.ts isManagedNoosphereWorkspace.
func IsManagedNoosphereWorkspace(raw string) bool {
	norm := strings.ToLower(NormalizeWorkspacePath(raw))
	if norm == "" {
		return false
	}
	return norm == "noosphere-realms" ||
		strings.Contains(norm, "/noosphere-realms/") ||
		strings.HasSuffix(norm, "/noosphere-realms") ||
		strings.HasPrefix(norm, "noosphere-realms/")
}

func managedNoosphereRealmSlug(raw string) string {
	norm := strings.ToLower(NormalizeWorkspacePath(raw))
	const marker = "noosphere-realms/"
	idx := strings.Index(norm, marker)
	if idx < 0 {
		return ""
	}
	if idx > 0 && norm[idx-1] != '/' {
		return ""
	}
	rest := norm[idx+len(marker):]
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		rest = rest[:slash]
	}
	return strings.TrimSpace(rest)
}

func workspaceMatchesBase(sessWS, baseWS string) bool {
	sessNorm := NormalizeWorkspacePath(sessWS)
	baseNorm := NormalizeWorkspacePath(baseWS)
	if sessNorm == "" || baseNorm == "" {
		return false
	}
	return strings.EqualFold(sessNorm, baseNorm) ||
		strings.HasPrefix(strings.ToLower(sessNorm), strings.ToLower(baseNorm)+"/")
}

// SplitScopeKey parses a canonical "<agent_id>::<session_id>" composite key.
func SplitScopeKey(raw string) (agentID, sessionID string, ok bool) {
	raw = strings.TrimSpace(raw)
	sep := strings.Index(raw, "::")
	if sep <= 0 {
		return "", "", false
	}
	agentID = strings.TrimSpace(raw[:sep])
	sessionID = strings.TrimSpace(raw[sep+2:])
	if agentID == "" || sessionID == "" {
		return "", "", false
	}
	return agentID, sessionID, true
}

func conciergeSettingString(cs *ConciergeLiveState, key string) string {
	if cs == nil || cs.Settings == nil {
		return ""
	}
	if v, ok := cs.Settings[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// ConciergeRealmSessionKeys returns the merged authoritative realm_id -> "agent_id::session_id"
// binding map from GET /api/v1/concierge/state (top-level RealmSessionKeys overrides settings).
func ConciergeRealmSessionKeys(cs *ConciergeLiveState) map[string]string {
	out := make(map[string]string)
	if cs == nil {
		return out
	}
	if cs.Settings != nil {
		if raw, ok := cs.Settings["realm_session_keys"].(map[string]any); ok {
			for k, v := range raw {
				if s, okS := v.(string); okS && strings.TrimSpace(s) != "" {
					out[strings.TrimSpace(k)] = strings.TrimSpace(s)
				}
			}
		}
		if raw, ok := cs.Settings["realm_session_keys"].(map[string]string); ok {
			for k, v := range raw {
				if strings.TrimSpace(v) != "" {
					out[strings.TrimSpace(k)] = strings.TrimSpace(v)
				}
			}
		}
	}
	for k, v := range cs.RealmSessionKeys {
		if strings.TrimSpace(v) != "" {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// ConciergeStewardSessionKey returns the authoritative steward_session_key from ConciergeLiveState.
func ConciergeStewardSessionKey(cs *ConciergeLiveState) string {
	if cs == nil {
		return ""
	}
	if k := strings.TrimSpace(cs.StewardSessionKey); k != "" {
		return k
	}
	return conciergeSettingString(cs, "steward_session_key")
}

// ConciergeActiveRealmID returns the active_realm_id stored on ConciergeLiveState.
func ConciergeActiveRealmID(cs *ConciergeLiveState) string {
	if cs == nil {
		return ""
	}
	if r := strings.TrimSpace(cs.ActiveRealmID); r != "" {
		return r
	}
	return conciergeSettingString(cs, "active_realm_id")
}

func extractBoundProjectID(boundProjectKey string) string {
	sep := strings.IndexByte(boundProjectKey, '\x00')
	if sep < 0 {
		return ""
	}
	pid := strings.TrimSpace(boundProjectKey[sep+1:])
	if pid == "" || pid == "__no_project__" {
		return ""
	}
	return pid
}

func isNoosphereHiddenSession(s Session) bool {
	if s.Archived || s.Ephemeral {
		return true
	}
	title := strings.TrimSpace(s.Title)
	if title == "[侧边聊天]" {
		return true
	}
	nk := strings.ToLower(strings.TrimSpace(s.NativeKind))
	if nk == "smoke" || nk == "schedule" || strings.HasPrefix(nk, "scheduled") {
		return true
	}
	lowerTitle := strings.ToLower(title)
	return strings.Contains(lowerTitle, "native connector smoke") ||
		strings.Contains(title, "冒烟测试") ||
		strings.Contains(title, "每晚整理") ||
		strings.Contains(title, "OV 记忆") ||
		strings.HasPrefix(title, "补发柳如烟")
}

func parseSessionUpdatedUnixNano(s Session) int64 {
	raw := strings.TrimSpace(s.UpdatedAt)
	if raw == "" {
		raw = strings.TrimSpace(s.CreatedAt)
	}
	if raw == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UnixNano()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UnixNano()
	}
	return 0
}

func canonicalRealmID(realms []NoosphereRealm, raw string) (id, slug string) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return "", ""
	}
	for _, rm := range realms {
		if rm.ID == q || strings.EqualFold(rm.Slug, q) || strings.EqualFold(strings.TrimPrefix(rm.ID, "realm_"), q) {
			return rm.ID, strings.TrimSpace(rm.Slug)
		}
	}
	return q, strings.TrimPrefix(strings.ToLower(q), "realm_")
}

func effectiveSessionWorkspace(s Session) string {
	if ws := strings.TrimSpace(s.WorktreeRootWorkspace); ws != "" {
		return ws
	}
	return strings.TrimSpace(s.Workspace)
}

func normalizeConnID(conn string) string {
	v := strings.TrimSpace(conn)
	if v == "" || strings.EqualFold(v, "local") {
		return "local"
	}
	return v
}

type legacyBoundWorkHint struct {
	boundWorkspace   string
	boundProjectID   string
	boundProjectName string
	boundConnID      string
}

func buildLegacyBoundWorkHint(cs *ConciergeLiveState) legacyBoundWorkHint {
	if cs == nil {
		return legacyBoundWorkHint{}
	}
	return legacyBoundWorkHint{
		boundWorkspace:   NormalizeWorkspacePath(conciergeSettingString(cs, "bound_workspace")),
		boundProjectID:   extractBoundProjectID(conciergeSettingString(cs, "bound_project_key")),
		boundProjectName: strings.ToLower(conciergeSettingString(cs, "bound_project_name")),
		boundConnID:      conciergeSettingString(cs, "bound_connection_id"),
	}
}

// matchNoosphereSessionToRealm mirrors frontend/src/features/chat/NoosphereUnifiedHome.tsx
// matchSessionToRealm, intentionally excluding ordinary coding project workspace_mounts so
// coding sessions (e.g. OpsCore) are never misidentified as a realm's Noosphere chat session.
func matchNoosphereSessionToRealm(
	s Session,
	realms []NoosphereRealm,
	realmKeys map[string]string,
	legacy legacyBoundWorkHint,
) *NoosphereRealm {
	if len(realms) == 0 {
		return nil
	}
	key := s.Key()
	for i := range realms {
		rm := &realms[i]
		if strings.TrimSpace(realmKeys[rm.ID]) == key {
			return rm
		}
	}
	sessWS := NormalizeWorkspacePath(effectiveSessionWorkspace(s))
	if sessWS != "" {
		for i := range realms {
			rm := &realms[i]
			if rm.ManagedWorkspace != "" && workspaceMatchesBase(sessWS, rm.ManagedWorkspace) {
				return rm
			}
		}
		if slugSeg := managedNoosphereRealmSlug(sessWS); slugSeg != "" {
			for i := range realms {
				rm := &realms[i]
				rmSlug := strings.ToLower(strings.TrimSpace(rm.Slug))
				rmIDSlug := strings.ToLower(strings.TrimPrefix(rm.ID, "realm_"))
				if slugSeg == rmSlug || slugSeg == rmIDSlug || slugSeg == strings.ToLower(rm.ID) {
					return rm
				}
			}
		}
	}
	if legacy.boundWorkspace != "" || legacy.boundProjectID != "" || legacy.boundProjectName != "" {
		isLegacyMatch := (legacy.boundWorkspace != "" && !IsManagedNoosphereWorkspace(legacy.boundWorkspace) && workspaceMatchesBase(sessWS, legacy.boundWorkspace)) ||
			(legacy.boundProjectID != "" && s.ProjectID == legacy.boundProjectID) ||
			(legacy.boundWorkspace == "" && legacy.boundProjectID == "" && legacy.boundProjectName != "" &&
				strings.ToLower(strings.TrimSpace(s.ProjectName)) == legacy.boundProjectName)
		if isLegacyMatch {
			for i := range realms {
				rm := &realms[i]
				if rm.ID == "realm_work" || strings.EqualFold(rm.Slug, "work") {
					return rm
				}
			}
			return &realms[0]
		}
	}
	return nil
}

// resolveNoosphereCandidateSessions collects ONLY genuine Noosphere sessions
// (authoritative concierge bindings + managed noosphere-realms workspaces + legacy bound steward project),
// sorted oldest -> newest matching NoosphereUnifiedHome.tsx resolveNoosphereProjectSessions.
func resolveNoosphereCandidateSessions(
	sessions []Session,
	realms []NoosphereRealm,
	cs *ConciergeLiveState,
) []Session {
	stewardKey := ConciergeStewardSessionKey(cs)
	realmKeys := ConciergeRealmSessionKeys(cs)
	pinned := make(map[string]bool, len(realmKeys)+1)
	if stewardKey != "" {
		pinned[stewardKey] = true
	}
	for _, k := range realmKeys {
		if k != "" {
			pinned[k] = true
		}
	}
	legacy := buildLegacyBoundWorkHint(cs)

	managedBases := make([]string, 0, len(realms))
	for _, rm := range realms {
		if mw := NormalizeWorkspacePath(rm.ManagedWorkspace); mw != "" {
			managedBases = append(managedBases, mw)
		}
	}

	matched := make(map[string]Session)
	for _, s := range sessions {
		key := s.Key()
		if key == "::" || s.AgentID == "" || s.ID == "" {
			continue
		}
		isPinned := pinned[key]
		if !isPinned && isNoosphereHiddenSession(s) {
			continue
		}
		if isPinned {
			matched[key] = s
			continue
		}
		sessWS := NormalizeWorkspacePath(effectiveSessionWorkspace(s))
		connOK := legacy.boundConnID == "" || normalizeConnID(s.ConnectionID) == normalizeConnID(legacy.boundConnID)

		if sessWS != "" && IsManagedNoosphereWorkspace(sessWS) {
			matched[key] = s
			continue
		}
		wsHit := false
		for _, base := range managedBases {
			if workspaceMatchesBase(sessWS, base) {
				wsHit = true
				break
			}
		}
		if wsHit {
			matched[key] = s
			continue
		}
		if legacy.boundWorkspace != "" && connOK && workspaceMatchesBase(sessWS, legacy.boundWorkspace) {
			matched[key] = s
			continue
		}
		if legacy.boundProjectID != "" && connOK && s.ProjectID == legacy.boundProjectID {
			matched[key] = s
			continue
		}
		if legacy.boundWorkspace == "" && legacy.boundProjectID == "" && legacy.boundProjectName != "" &&
			strings.ToLower(strings.TrimSpace(s.ProjectName)) == legacy.boundProjectName {
			matched[key] = s
		}
	}

	ordered := make([]Session, 0, len(matched))
	for _, s := range matched {
		ordered = append(ordered, s)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		ta := parseSessionUpdatedUnixNano(ordered[i])
		tb := parseSessionUpdatedUnixNano(ordered[j])
		if ta != tb {
			return ta < tb
		}
		ka := ordered[i].Key()
		kb := ordered[j].Key()
		if stewardKey != "" && ka == stewardKey && kb != stewardKey {
			return false
		}
		if stewardKey != "" && kb == stewardKey && ka != stewardKey {
			return true
		}
		return ordered[i].ID < ordered[j].ID
	})
	return ordered
}

// ResolveNoosphereChatSession resolves the authoritative Noosphere chat session for realmID
// (or the latest Noosphere session across all realms when realmID == "") using the exact same
// backend-controlled concierge bindings + managed realm workspaces semantics as Web
// NoosphereUnifiedHome.tsx.
//
// It NEVER consults overview.live_sessions (which lists ordinary coding project sessions mounted
// into a realm, e.g. OpsCore / astrorder).
func ResolveNoosphereChatSession(
	sessions []Session,
	realms []NoosphereRealm,
	cs *ConciergeLiveState,
	realmID string,
) *Session {
	byKey := make(map[string]Session, len(sessions))
	for _, s := range sessions {
		byKey[s.Key()] = s
	}
	realmKeys := ConciergeRealmSessionKeys(cs)
	stewardKey := ConciergeStewardSessionKey(cs)
	targetID, targetSlug := canonicalRealmID(realms, realmID)

	resolveKeyToSession := func(key, fallbackTitle string) *Session {
		key = strings.TrimSpace(key)
		if key == "" {
			return nil
		}
		if s, ok := byKey[key]; ok {
			cp := s
			return &cp
		}
		if aid, sid, ok := SplitScopeKey(key); ok {
			title := strings.TrimSpace(fallbackTitle)
			if title == "" {
				title = sid
			}
			return &Session{ID: sid, AgentID: aid, Title: title}
		}
		return nil
	}

	// 1. Authoritative per-realm backend binding from GET /api/v1/concierge/state.
	if targetID != "" {
		mappedKey := strings.TrimSpace(realmKeys[targetID])
		if mappedKey == "" && realmID != "" && realmID != targetID {
			mappedKey = strings.TrimSpace(realmKeys[realmID])
		}
		if mappedKey != "" {
			titleHint := ""
			if cs != nil && cs.RealmSessionTitles != nil {
				titleHint = cs.RealmSessionTitles[targetID]
				if titleHint == "" {
					titleHint = cs.RealmSessionTitles[realmID]
				}
			}
			if found := resolveKeyToSession(mappedKey, titleHint); found != nil {
				return found
			}
		}
	}

	ordered := resolveNoosphereCandidateSessions(sessions, realms, cs)
	legacy := buildLegacyBoundWorkHint(cs)

	// 2. "全部" (panoramic Noosphere view): latest active Noosphere session, or steward_session_key.
	if targetID == "" {
		if len(ordered) > 0 {
			cp := ordered[len(ordered)-1]
			return &cp
		}
		if stewardKey != "" {
			titleHint := ""
			if cs != nil {
				titleHint = cs.StewardSessionTitle
			}
			if found := resolveKeyToSession(stewardKey, titleHint); found != nil {
				return found
			}
		}
		if activeR := ConciergeActiveRealmID(cs); activeR != "" {
			if k := strings.TrimSpace(realmKeys[activeR]); k != "" {
				titleHint := ""
				if cs != nil && cs.RealmSessionTitles != nil {
					titleHint = cs.RealmSessionTitles[activeR]
				}
				if found := resolveKeyToSession(k, titleHint); found != nil {
					return found
				}
			}
		}
		return nil
	}

	// 3. Realm-scoped managed sessions matching targetID (direct realm match).
	var direct []Session
	for _, s := range ordered {
		matched := matchNoosphereSessionToRealm(s, realms, realmKeys, legacy)
		if matched != nil && matched.ID == targetID {
			direct = append(direct, s)
			continue
		}
		// Fallback when realms list wasn't hydrated yet: match /noosphere-realms/<slug> directly.
		if len(realms) == 0 && targetSlug != "" {
			if slug := managedNoosphereRealmSlug(effectiveSessionWorkspace(s)); slug != "" &&
				(slug == targetSlug || slug == strings.ToLower(targetID)) {
				direct = append(direct, s)
			}
		}
	}
	if len(direct) > 0 {
		cp := direct[len(direct)-1]
		return &cp
	}

	// 4. Legacy continuity (1:1 NoosphereUnifiedHome.tsx:1248-1257):
	// Only when target realm has no explicit binding of its own AND is the active realm
	// (or default work realm when active_realm_id is unset).
	activeRealm := ConciergeActiveRealmID(cs)
	isDefaultWork := targetID == "realm_work" || strings.EqualFold(targetSlug, "work")
	if activeRealm == targetID || (activeRealm == "" && isDefaultWork) {
		var unmatched []Session
		for _, s := range ordered {
			if matchNoosphereSessionToRealm(s, realms, realmKeys, legacy) == nil {
				unmatched = append(unmatched, s)
			}
		}
		if len(unmatched) > 0 {
			cp := unmatched[len(unmatched)-1]
			return &cp
		}
		if stewardKey != "" {
			// Ensure steward_session_key isn't explicitly bound to a different realm.
			boundElsewhere := false
			for rID, k := range realmKeys {
				if rID != targetID && strings.TrimSpace(k) == stewardKey {
					boundElsewhere = true
					break
				}
			}
			if !boundElsewhere {
				titleHint := ""
				if cs != nil {
					titleHint = cs.StewardSessionTitle
				}
				if found := resolveKeyToSession(stewardKey, titleHint); found != nil {
					return found
				}
			}
		}
	}

	return nil
}

// ResolveNoosphereRealmHasSession reports whether the given realm has a real bound or managed
// Noosphere chat session (used for GlanceBar tab indicator dots, matching Web realmHasSessions).
func ResolveNoosphereRealmHasSession(
	sessions []Session,
	realms []NoosphereRealm,
	cs *ConciergeLiveState,
	realmID string,
) bool {
	targetID, targetSlug := canonicalRealmID(realms, realmID)
	if targetID == "" {
		return false
	}
	realmKeys := ConciergeRealmSessionKeys(cs)
	if strings.TrimSpace(realmKeys[targetID]) != "" {
		return true
	}
	ordered := resolveNoosphereCandidateSessions(sessions, realms, cs)
	legacy := buildLegacyBoundWorkHint(cs)
	for _, s := range ordered {
		if matched := matchNoosphereSessionToRealm(s, realms, realmKeys, legacy); matched != nil && matched.ID == targetID {
			return true
		}
		if len(realms) == 0 && targetSlug != "" && managedNoosphereRealmSlug(effectiveSessionWorkspace(s)) == targetSlug {
			return true
		}
	}
	return false
}

// LookupNoosphereChatSessionWithState fetches the authoritative ConciergeLiveState and
// NoosphereOverview from the backend in parallel, then resolves the bound Noosphere chat session
// for realmID (never consulting overview.live_sessions).
func (c *Client) LookupNoosphereChatSessionWithState(
	ctx context.Context,
	sessions []Session,
	realmID string,
) (*Session, *ConciergeLiveState, []NoosphereRealm, error) {
	var (
		wg    sync.WaitGroup
		cs    ConciergeLiveState
		csErr error
		ov    NoosphereOverview
		ovErr error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		cs, csErr = c.GetConciergeState(ctx)
	}()
	go func() {
		defer wg.Done()
		ov, ovErr = c.GetNoosphereOverview(ctx, realmID)
	}()
	wg.Wait()

	if csErr != nil && ovErr != nil {
		return nil, nil, nil, ovErr
	}
	var csPtr *ConciergeLiveState
	if csErr == nil {
		cp := cs
		csPtr = &cp
	}
	realms := ov.Realms
	found := ResolveNoosphereChatSession(sessions, realms, csPtr, realmID)
	return found, csPtr, realms, nil
}

// Helper for path cleanups when constructing managed realm display hints.
func RealmWorkspaceSlug(ws string) string {
	if slug := managedNoosphereRealmSlug(ws); slug != "" {
		return slug
	}
	return path.Base(NormalizeWorkspacePath(ws))
}
