package state

import (
	"strings"
	"sync"
)

// UIPrefs captures persisted local sidebar/navigation UI preferences across Desktop, iOS, and WASM.
type UIPrefs struct {
	CollapsedProjects    map[string]bool   `json:"collapsed_projects,omitempty"`
	SidebarCollapsed     bool              `json:"sidebar_collapsed,omitempty"`
	BotsCollapsed        bool              `json:"bots_collapsed,omitempty"`
	HideBotProjects      bool              `json:"hide_bot_projects,omitempty"`
	NavFolded            bool              `json:"nav_folded,omitempty"`
	ConnectionFilter     string            `json:"connection_filter,omitempty"`
	AgentFilter          string            `json:"agent_filter,omitempty"`
	LastActiveSessionKey string            `json:"last_active_session_key,omitempty"`
	CollabStageCollapsed bool              `json:"collab_stage_collapsed,omitempty"`
	Live2DSkins          map[string]string `json:"live2d_skins,omitempty"`
	Live2DPaused         bool              `json:"live2d_paused,omitempty"`
}

var (
	uiPrefsPathMu       sync.RWMutex
	uiPrefsPathOverride string
	uiPrefsIOMu         sync.Mutex
)

// SetUIPrefsPathForTest overrides the UI prefs persistence file path for isolated tests
// and returns a restore function that reverts the override.
func SetUIPrefsPathForTest(path string) (restore func()) {
	uiPrefsPathMu.Lock()
	prev := uiPrefsPathOverride
	uiPrefsPathOverride = path
	uiPrefsPathMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			uiPrefsPathMu.Lock()
			uiPrefsPathOverride = prev
			uiPrefsPathMu.Unlock()
		})
	}
}

func getUIPrefsPathOverride() string {
	uiPrefsPathMu.RLock()
	p := uiPrefsPathOverride
	uiPrefsPathMu.RUnlock()
	return p
}

// EnableUIPrefsPersistence toggles disk/localStorage persistence for UIPrefs on this Store.
// Defaults to false in NewStore() so headless unit tests never read or pollute user config dirs.
func (s *Store) EnableUIPrefsPersistence(enabled bool) {
	if s == nil {
		return
	}
	s.uiPrefsEnabled.Store(enabled)
}

// UIPrefsPersistenceEnabled reports whether UIPrefs persistence is enabled on this Store.
func (s *Store) UIPrefsPersistenceEnabled() bool {
	if s == nil {
		return false
	}
	return s.uiPrefsEnabled.Load()
}

// SnapshotUIPrefs returns a detached copy of the current persistable Sidebar UI preferences.
func (s *Store) SnapshotUIPrefs() UIPrefs {
	var prefs UIPrefs
	if s == nil {
		return prefs
	}
	s.Read(func(st *State) {
		if len(st.Sidebar.CollapsedProjects) > 0 {
			cp := make(map[string]bool, len(st.Sidebar.CollapsedProjects))
			for k, v := range st.Sidebar.CollapsedProjects {
				if k != "" && v {
					cp[k] = true
				}
			}
			if len(cp) > 0 {
				prefs.CollapsedProjects = cp
			}
		}
		prefs.SidebarCollapsed = st.Sidebar.Collapsed
		prefs.BotsCollapsed = st.Sidebar.BotsCollapsed
		prefs.HideBotProjects = st.Sidebar.HideBotProjects
		prefs.NavFolded = st.Sidebar.NavFolded
		prefs.ConnectionFilter = strings.TrimSpace(st.Sidebar.ConnectionFilter)
		prefs.AgentFilter = strings.TrimSpace(st.Sidebar.AgentFilter)
		prefs.LastActiveSessionKey = strings.TrimSpace(st.LastActiveSessionKey)
		prefs.CollabStageCollapsed = st.CollabStageCollapsed
		prefs.Live2DPaused = st.Live2DPaused
		if len(st.Live2DSkins) > 0 {
			skins := make(map[string]string, len(st.Live2DSkins))
			for k, v := range st.Live2DSkins {
				k = strings.TrimSpace(k)
				v = strings.TrimSpace(v)
				if k != "" && v != "" {
					skins[k] = v
				}
			}
			if len(skins) > 0 {
				prefs.Live2DSkins = skins
			}
		}
	})
	return prefs
}

// LoadUIPrefs loads persisted UIPrefs via the platform backend and applies them to State.Sidebar.
// No-op when persistence has not been enabled via EnableUIPrefsPersistence(true).
func (s *Store) LoadUIPrefs() error {
	if s == nil || !s.uiPrefsEnabled.Load() {
		return nil
	}
	uiPrefsIOMu.Lock()
	prefs, found, err := loadUIPrefsPlatform()
	uiPrefsIOMu.Unlock()
	if err != nil || !found {
		return err
	}

	collapsed := make(map[string]bool, len(prefs.CollapsedProjects))
	for k, v := range prefs.CollapsedProjects {
		if k != "" && v {
			collapsed[k] = true
		}
	}
	skins := make(map[string]string, len(prefs.Live2DSkins))
	for k, v := range prefs.Live2DSkins {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			skins[k] = v
		}
	}

	s.updateWithDomains(DomainSidebar|DomainCollab|DomainActiveSession, func(st *State) {
		st.Sidebar.CollapsedProjects = collapsed
		st.Sidebar.Collapsed = prefs.SidebarCollapsed
		st.Sidebar.BotsCollapsed = prefs.BotsCollapsed
		st.Sidebar.HideBotProjects = prefs.HideBotProjects
		st.Sidebar.NavFolded = prefs.NavFolded
		st.Sidebar.ConnectionFilter = strings.TrimSpace(prefs.ConnectionFilter)
		st.Sidebar.AgentFilter = strings.TrimSpace(prefs.AgentFilter)
		st.LastActiveSessionKey = strings.TrimSpace(prefs.LastActiveSessionKey)
		st.CollabStageCollapsed = prefs.CollabStageCollapsed
		st.Live2DSkins = skins
		st.Live2DPaused = prefs.Live2DPaused
	})
	return nil
}

// SaveUIPrefs snapshots the current Sidebar collapse and filter state and persists it atomically.
// No-op when persistence has not been enabled via EnableUIPrefsPersistence(true).
func (s *Store) SaveUIPrefs() error {
	if s == nil || !s.uiPrefsEnabled.Load() {
		return nil
	}
	prefs := s.SnapshotUIPrefs()
	uiPrefsIOMu.Lock()
	defer uiPrefsIOMu.Unlock()
	return saveUIPrefsPlatform(prefs)
}

// SetProjectCollapsed updates a single project's collapsed state (keeping explicit true when
// collapsed and deleting the key when expanded) and immediately persists UIPrefs.
func (s *Store) SetProjectCollapsed(projectKey string, collapsed bool) {
	if s == nil || projectKey == "" {
		return
	}
	s.updateWithDomains(DomainSidebar, func(st *State) {
		if st.Sidebar.CollapsedProjects == nil {
			st.Sidebar.CollapsedProjects = make(map[string]bool)
		}
		if collapsed {
			st.Sidebar.CollapsedProjects[projectKey] = true
		} else {
			delete(st.Sidebar.CollapsedProjects, projectKey)
		}
	})
	_ = s.SaveUIPrefs()
}

// SetAllProjectsCollapsed collapses or expands all given project keys in one atomic Store update
// and immediately persists UIPrefs.
func (s *Store) SetAllProjectsCollapsed(projectKeys []string, collapsed bool) {
	if s == nil {
		return
	}
	s.updateWithDomains(DomainSidebar, func(st *State) {
		if st.Sidebar.CollapsedProjects == nil {
			st.Sidebar.CollapsedProjects = make(map[string]bool)
		}
		if collapsed {
			for _, key := range projectKeys {
				if key != "" {
					st.Sidebar.CollapsedProjects[key] = true
				}
			}
		} else if len(projectKeys) == 0 {
			clear(st.Sidebar.CollapsedProjects)
		} else {
			for _, key := range projectKeys {
				delete(st.Sidebar.CollapsedProjects, key)
			}
		}
	})
	_ = s.SaveUIPrefs()
}

// SetHideBotProjects updates Sidebar.HideBotProjects and immediately persists UIPrefs.
func (s *Store) SetHideBotProjects(hide bool) {
	if s == nil {
		return
	}
	s.updateWithDomains(DomainSidebar, func(st *State) {
		st.Sidebar.HideBotProjects = hide
	})
	_ = s.SaveUIPrefs()
}

// SetCollabStageCollapsed updates State.CollabStageCollapsed and immediately persists UIPrefs.
func (s *Store) SetCollabStageCollapsed(collapsed bool) {
	if s == nil {
		return
	}
	s.updateWithDomains(DomainCollab, func(st *State) {
		st.CollabStageCollapsed = collapsed
	})
	_ = s.SaveUIPrefs()
}

// SetLive2DSkin assigns (or removes when charID is blank) the Live2D skin for actorKey and persists UIPrefs.
func (s *Store) SetLive2DSkin(actorKey, charID string) {
	if s == nil {
		return
	}
	actorKey = strings.TrimSpace(actorKey)
	if actorKey == "" {
		return
	}
	charID = strings.TrimSpace(charID)
	s.updateWithDomains(DomainCollab, func(st *State) {
		if st.Live2DSkins == nil {
			st.Live2DSkins = make(map[string]string)
		}
		if charID == "" {
			delete(st.Live2DSkins, actorKey)
		} else {
			st.Live2DSkins[actorKey] = charID
		}
	})
	_ = s.SaveUIPrefs()
}

// SetLive2DPaused updates State.Live2DPaused and immediately persists UIPrefs.
func (s *Store) SetLive2DPaused(paused bool) {
	if s == nil {
		return
	}
	s.updateWithDomains(DomainCollab, func(st *State) {
		st.Live2DPaused = paused
	})
	_ = s.SaveUIPrefs()
}

// parseBoolStorageValue parses a boolean stored in web localStorage ("1"/"true" or "0"/"false").
func parseBoolStorageValue(raw string) (val bool, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true":
		return true, true
	case "0", "false":
		return false, true
	default:
		return false, false
	}
}

// toWebCollapsedProjectKey converts a MyGo project group key into the exact key format stored
// by frontend/src/components/SessionRail.tsx (`project:${project.key}`) in localStorage.
func toWebCollapsedProjectKey(projectKey string) string {
	if strings.HasPrefix(projectKey, "project:project:") ||
		strings.HasPrefix(projectKey, "project:workspace:") ||
		strings.HasPrefix(projectKey, "project:unmarked:") {
		return projectKey
	}
	return "project:" + projectKey
}

// fromWebCollapsedProjectKey normalizes a key read from localStorage `"astrorder:collapsed-projects"`
// (handling both SessionRail.tsx's `project:${project.key}` wrapper and raw canonical project keys).
func fromWebCollapsedProjectKey(storageKey string) string {
	if strings.HasPrefix(storageKey, "project:project:") ||
		strings.HasPrefix(storageKey, "project:workspace:") ||
		strings.HasPrefix(storageKey, "project:unmarked:") {
		return strings.TrimPrefix(storageKey, "project:")
	}
	if strings.HasPrefix(storageKey, "project:") && !strings.Contains(storageKey, "\x00") {
		return strings.TrimPrefix(storageKey, "project:")
	}
	return storageKey
}
