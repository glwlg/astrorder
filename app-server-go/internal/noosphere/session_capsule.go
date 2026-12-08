package noosphere

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const prefSessionCapsulePrefix = "noosphere:sess_capsule:"

// SessionCapsuleState records whether a normal user session has a matching auto-inject
// Mind Capsule, has already received its first-turn injection, or was opted out by the user.
type SessionCapsuleState struct {
	OK             bool   `json:"ok,omitempty"`
	SessionKey     string `json:"session_key,omitempty"`
	Status         string `json:"status"` // "pending" | "injected" | "disabled" | "none"
	Matched        bool   `json:"matched"`
	RealmID        string `json:"realm_id,omitempty"`
	RealmName      string `json:"realm_name,omitempty"`
	Isolation      string `json:"isolation,omitempty"`
	AutoInject     bool   `json:"auto_inject_capsule"`
	DisabledByUser bool   `json:"disabled_by_user,omitempty"`
	CommandID      string `json:"command_id,omitempty"`
	CharCount      int    `json:"char_count,omitempty"`
	PrincipleCount int    `json:"principle_count,omitempty"`
	EntityCount    int    `json:"entity_count,omitempty"`
	MemoryCount    int    `json:"memory_count,omitempty"`
	InjectedAt     string `json:"injected_at,omitempty"`
}

// SessionCapsulePrefKey builds the workspace_preferences key for one session's capsule state.
func SessionCapsulePrefKey(agentID, sessionID string) string {
	return prefSessionCapsulePrefix + strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID)
}

// GetSessionCapsuleState loads persisted per-session Mind Capsule status, if any.
func GetSessionCapsuleState(ctx context.Context, st *store.Store, agentID, sessionID string) (SessionCapsuleState, bool) {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return SessionCapsuleState{}, false
	}
	pref, err := st.GetPreference(ctx, SessionCapsulePrefKey(agentID, sessionID))
	if err != nil || !pref.Exists || pref.Value == nil {
		return SessionCapsuleState{}, false
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return SessionCapsuleState{}, false
	}
	var state SessionCapsuleState
	if err := json.Unmarshal(raw, &state); err != nil {
		return SessionCapsuleState{}, false
	}
	return state, true
}

// SetSessionCapsuleDisabled toggles per-session opt-out for Mind Capsule auto-injection.
func SetSessionCapsuleDisabled(ctx context.Context, st *store.Store, agentID, sessionID string, disabled bool) error {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	key := SessionCapsulePrefKey(agentID, sessionID)
	existing, ok := GetSessionCapsuleState(ctx, st, agentID, sessionID)
	if ok && existing.Status == "injected" {
		// Already injected on turn 1; keep historical record intact
		return nil
	}
	if !disabled {
		// Re-enable before first turn by clearing the opt-out record
		return st.SetPreference(ctx, key, map[string]any{
			"session_key":      strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID),
			"status":           "pending",
			"disabled_by_user": false,
		}, true)
	}
	return st.SetPreference(ctx, key, map[string]any{
		"session_key":      strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID),
		"status":           "disabled",
		"disabled_by_user": true,
	}, true)
}

// MarkSessionCapsuleInjected persists attribution metadata after a normal session receives its first-turn Mind Capsule.
func MarkSessionCapsuleInjected(ctx context.Context, st *store.Store, agentID, sessionID, commandID string, capsule MindCapsuleResponse) error {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	state := SessionCapsuleState{
		SessionKey:     strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID),
		Status:         "injected",
		Matched:        true,
		RealmID:        capsule.RealmID,
		RealmName:      capsule.RealmName,
		Isolation:      capsule.Isolation,
		AutoInject:     true,
		CommandID:      strings.TrimSpace(commandID),
		CharCount:      capsule.CharCount,
		PrincipleCount: capsule.PrincipleCount,
		EntityCount:    capsule.EntityCount,
		MemoryCount:    capsule.MemoryCount,
		InjectedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	return st.SetPreference(ctx, SessionCapsulePrefKey(agentID, sessionID), state, true)
}

// ClearSessionCapsuleInjected reverts an injected flag if first-turn native dispatch was definitively rejected.
func ClearSessionCapsuleInjected(ctx context.Context, st *store.Store, agentID, sessionID string) error {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return st.SetPreference(ctx, SessionCapsulePrefKey(agentID, sessionID), map[string]any{
		"session_key": strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID),
		"status":      "pending",
	}, true)
}

// ResolveSessionCapsuleStatus inspects both persisted session state and dynamic Realm matching
// so the frontend composer can transparently show which Realm capsule will be (or has been) injected.
func ResolveSessionCapsuleStatus(ctx context.Context, st *store.Store, agentID, sessionID, projectName, projectKey, workspace string) SessionCapsuleState {
	out := SessionCapsuleState{
		OK:     true,
		Status: "none",
	}
	if st == nil {
		return out
	}

	// If session_id is supplied without explicit project/workspace, enrich from stored session row
	if strings.TrimSpace(agentID) != "" && strings.TrimSpace(sessionID) != "" {
		out.SessionKey = strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID)
		if sess, err := st.GetSession(ctx, agentID, sessionID); err == nil && sess != nil {
			if eph, _ := sess["ephemeral"].(bool); eph {
				return out
			}
			if projectName == "" {
				projectName, _ = sess["project_name"].(string)
			}
			if projectKey == "" {
				projectKey, _ = sess["project_id"].(string)
			}
			if workspace == "" {
				workspace, _ = sess["workspace"].(string)
			}
		}
		if saved, ok := GetSessionCapsuleState(ctx, st, agentID, sessionID); ok {
			if saved.Status == "injected" {
				saved.OK = true
				saved.Matched = true
				return saved
			}
			if saved.DisabledByUser || saved.Status == "disabled" {
				out.DisabledByUser = true
			}
		}
	}

	resolved := ResolveProjectContextFromStore(ctx, st, projectName, projectKey, workspace)
	if resolved.ProjectName == "" && len(resolved.Tags) == 0 && resolved.Workspace == "" {
		return out
	}
	repo := NewRepository(st, nil)
	rm, ok := repo.ResolveRealmForProject(ctx, resolved.ProjectName, resolved.Tags, resolved.Workspace)
	if !ok {
		return out
	}
	out.Matched = true
	out.RealmID = rm.ID
	out.RealmName = rm.Name
	out.Isolation = rm.Isolation
	out.AutoInject = rm.AutoInjectCapsule

	if !rm.AutoInjectCapsule {
		out.Status = "none"
		return out
	}
	if out.DisabledByUser {
		out.Status = "disabled"
		return out
	}

	// Check if this Realm actually has substantive content to inject (principles/entities/memories)
	principles, _ := repo.ListPrinciples(ctx, rm.ID, true)
	entities, _ := repo.ListEntities(ctx, rm.ID)
	memories, _ := repo.ListMemories(ctx, rm.ID, 50)
	out.PrincipleCount = len(principles)
	out.EntityCount = len(entities)
	out.MemoryCount = len(memories)

	if len(principles) == 0 && len(entities) == 0 && len(memories) == 0 {
		out.Status = "none"
		return out
	}
	out.Status = "pending"
	return out
}
