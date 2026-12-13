package browser

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"time"

	"astrorder.dev/app-server/internal/store"
)

// BrowserSessionTargetsPreference stores the durable mapping of Astrorder sessionKey -> Chromium targetIDs
// so open browser tabs survive app-server restarts even when cross-origin pages clear window.name.
const BrowserSessionTargetsPreference = "browser:session_targets"

// TargetStore is the minimal persistence interface satisfied by *store.Store.
type TargetStore interface {
	GetPreference(ctx context.Context, key string) (store.Preference, error)
	SetPreference(ctx context.Context, key string, value any, overwrite bool) error
}

type persistedSessionTargets struct {
	Targets        []string `json:"targets"`
	Active         string   `json:"active,omitempty"`
	AdoptedTargets []string `json:"adopted_targets,omitempty"`
}

type persistedTargetState struct {
	Version  int                                `json:"version"`
	Sessions map[string]persistedSessionTargets `json:"sessions"`
}

// SetStore attaches persistent preference storage to the manager and loads any saved session tab bindings.
func (m *SessionManager) SetStore(st TargetStore) {
	m.persistMu.Lock()
	m.store = st
	m.persistMu.Unlock()
	if st != nil {
		m.loadPersistedTargets()
	}
}

func (m *SessionManager) loadPersistedTargets() {
	m.persistMu.Lock()
	st := m.store
	m.persistMu.Unlock()
	if st == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pref, err := st.GetPreference(ctx, BrowserSessionTargetsPreference)
	if err != nil {
		slog.Warn("load persisted browser session targets failed", "error", err)
		return
	}
	if !pref.Exists || pref.Value == nil {
		return
	}

	raw, err := json.Marshal(pref.Value)
	if err != nil {
		slog.Warn("marshal persisted browser session targets failed", "error", err)
		return
	}
	var state persistedTargetState
	if err := json.Unmarshal(raw, &state); err != nil {
		slog.Warn("decode persisted browser session targets failed", "error", err)
		return
	}
	if len(state.Sessions) == 0 {
		return
	}

	keys := make([]string, 0, len(state.Sessions))
	for k := range state.Sessions {
		if k != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	m.targetMu.Lock()
	defer m.targetMu.Unlock()

	claimed := make(map[string]bool)
	for _, existing := range m.sessionTargets {
		for _, id := range existing {
			claimed[id] = true
		}
	}

	for _, sessionKey := range keys {
		entry := state.Sessions[sessionKey]
		if len(entry.Targets) == 0 {
			continue
		}
		var restored []string
		for _, id := range entry.Targets {
			if id == "" || claimed[id] {
				continue
			}
			claimed[id] = true
			restored = append(restored, id)
		}
		if len(restored) == 0 {
			continue
		}
		m.sessionTargets[sessionKey] = append(m.sessionTargets[sessionKey], restored...)
		for _, adoptedID := range entry.AdoptedTargets {
			if ownsTarget(restored, adoptedID) {
				m.adoptedTargets[adoptedID] = true
			}
		}
		if entry.Active != "" && ownsTarget(m.sessionTargets[sessionKey], entry.Active) {
			m.sessionActive[sessionKey] = entry.Active
		} else if m.sessionActive[sessionKey] == "" {
			m.sessionActive[sessionKey] = restored[len(restored)-1]
		}
	}
}

func (m *SessionManager) snapshotTargetStateLocked() persistedTargetState {
	sessions := make(map[string]persistedSessionTargets, len(m.sessionTargets))
	for sessionKey, targets := range m.sessionTargets {
		if sessionKey == "" || len(targets) == 0 {
			continue
		}
		cp := make([]string, len(targets))
		copy(cp, targets)
		active := m.sessionActive[sessionKey]
		if !ownsTarget(cp, active) {
			active = cp[len(cp)-1]
		}
		var adopted []string
		for _, id := range cp {
			if m.adoptedTargets[id] {
				adopted = append(adopted, id)
			}
		}
		sessions[sessionKey] = persistedSessionTargets{
			Targets:        cp,
			Active:         active,
			AdoptedTargets: adopted,
		}
	}
	return persistedTargetState{
		Version:  1,
		Sessions: sessions,
	}
}

// persistTargets writes the latest session->target ownership map to SQLite.
// Lock order invariant: ALWAYS acquires persistMu before targetMu; NEVER call while holding targetMu.
func (m *SessionManager) persistTargets() {
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	if m.store == nil {
		return
	}

	m.targetMu.Lock()
	snapshot := m.snapshotTargetStateLocked()
	m.targetMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.store.SetPreference(ctx, BrowserSessionTargetsPreference, snapshot, true); err != nil {
		slog.Warn("persist browser session targets failed", "error", err)
	}
}
