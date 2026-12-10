package sessions

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const (
	prefComposerOriginTurns = "sessions:composer_origin_turns"
	maxComposerOriginStates = 256
	maxComposerCommandIDs   = 8
	composerOriginMaxAge    = 14 * 24 * time.Hour
)

type composerOriginCtxKey struct{}

// WithComposerOrigin marks a request context as originating directly from a
// user submitting in an Astrorder UI composer (HTTP /api/v1/commands or
// user-initiated Noosphere/Concierge Steward utterances).
func WithComposerOrigin(ctx context.Context) context.Context {
	return context.WithValue(ctx, composerOriginCtxKey{}, true)
}

func withComposerOrigin(ctx context.Context) context.Context {
	return WithComposerOrigin(ctx)
}

func isComposerOrigin(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(composerOriginCtxKey{}).(bool)
	return v
}

type composerOriginState struct {
	ComposerCreated    bool     `json:"composer_created,omitempty"`
	LastOrigin         string   `json:"last_origin,omitempty"` // "composer" | "automated"
	ActiveComposerTurn bool     `json:"active_composer_turn,omitempty"`
	ComposerCommandIDs []string `json:"composer_command_ids,omitempty"`
	LastAllowedTurnID  string   `json:"last_allowed_turn_id,omitempty"`
	UpdatedAt          string   `json:"updated_at,omitempty"`
}

// composerTurnTracker records which session turns were explicitly initiated by
// the user from a UI input composer vs. automated origins (Agent delegation,
// Bots, Schedules, Concierge, IM Bridge, or external CLI/IDE sessions).
// Only composer-initiated turns emit in-app "task_completed" (会话已完成 / 待验收)
// notices; non-composer sessions still surface errors and approval/question prompts.
type composerTurnTracker struct {
	store     *store.Store
	mu        sync.Mutex
	persistMu sync.Mutex
	states    map[string]*composerOriginState
}

func newComposerTurnTracker(st *store.Store) *composerTurnTracker {
	t := &composerTurnTracker{
		store:  st,
		states: map[string]*composerOriginState{},
	}
	t.load()
	return t
}

func composerSessionKey(agentID, sessionID string) string {
	return strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID)
}

func (t *composerTurnTracker) load() {
	if t == nil || t.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pref, err := t.store.GetPreference(ctx, prefComposerOriginTurns)
	if err != nil || !pref.Exists || pref.Value == nil {
		return
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return
	}
	var loaded map[string]*composerOriginState
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return
	}
	now := time.Now().UTC()
	t.mu.Lock()
	for k, st := range loaded {
		if st == nil || strings.TrimSpace(k) == "" {
			continue
		}
		if ts, err := time.Parse(time.RFC3339, st.UpdatedAt); err == nil && now.Sub(ts) > composerOriginMaxAge {
			continue
		}
		t.states[k] = st
	}
	t.mu.Unlock()
}

func (t *composerTurnTracker) snapshotLocked() map[string]composerOriginState {
	now := time.Now().UTC()
	type entry struct {
		key string
		st  composerOriginState
	}
	all := make([]entry, 0, len(t.states))
	for k, st := range t.states {
		if st == nil {
			continue
		}
		if ts, err := time.Parse(time.RFC3339, st.UpdatedAt); err == nil && now.Sub(ts) > composerOriginMaxAge {
			delete(t.states, k)
			continue
		}
		copied := *st
		if len(st.ComposerCommandIDs) > 0 {
			copied.ComposerCommandIDs = append([]string(nil), st.ComposerCommandIDs...)
		}
		all = append(all, entry{key: k, st: copied})
	}
	if len(all) > maxComposerOriginStates {
		sort.Slice(all, func(i, j int) bool { return all[i].st.UpdatedAt > all[j].st.UpdatedAt })
		keep := map[string]bool{}
		for _, item := range all[:maxComposerOriginStates] {
			keep[item.key] = true
		}
		for k := range t.states {
			if !keep[k] {
				delete(t.states, k)
			}
		}
		all = all[:maxComposerOriginStates]
	}
	out := make(map[string]composerOriginState, len(all))
	for _, item := range all {
		out[item.key] = item.st
	}
	return out
}

func (t *composerTurnTracker) persist(snapshot map[string]composerOriginState) {
	if t == nil || t.store == nil {
		return
	}
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = t.store.SetPreference(ctx, prefComposerOriginTurns, snapshot, true)
}

func (t *composerTurnTracker) getOrCreateLocked(key string) *composerOriginState {
	st, ok := t.states[key]
	if !ok || st == nil {
		st = &composerOriginState{}
		t.states[key] = st
	}
	return st
}

func containsString(list []string, target string) bool {
	if target == "" {
		return false
	}
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func appendBoundedUnique(list []string, value string, limit int) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return list
	}
	out := make([]string, 0, len(list)+1)
	for _, item := range list {
		if item != value {
			out = append(out, item)
		}
	}
	out = append(out, value)
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// RecordSessionCreated records a session explicitly created via browser UI.
func (t *composerTurnTracker) RecordSessionCreated(_ context.Context, agentID, sessionID string) {
	if t == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return
	}
	key := composerSessionKey(agentID, sessionID)
	t.mu.Lock()
	st := t.getOrCreateLocked(key)
	st.ComposerCreated = true
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	snap := t.snapshotLocked()
	t.mu.Unlock()
	t.persist(snap)
}

// RecordComposerCommand marks a turn submitted by the user in a UI composer.
func (t *composerTurnTracker) RecordComposerCommand(_ context.Context, agentID, sessionID, commandID string) {
	if t == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return
	}
	key := composerSessionKey(agentID, sessionID)
	t.mu.Lock()
	st := t.getOrCreateLocked(key)
	st.LastOrigin = "composer"
	st.ActiveComposerTurn = true
	st.ComposerCommandIDs = appendBoundedUnique(st.ComposerCommandIDs, commandID, maxComposerCommandIDs)
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	snap := t.snapshotLocked()
	t.mu.Unlock()
	t.persist(snap)
}

// RecordAutomatedCommand marks a turn dispatched by a non-composer caller
// (Agent delegate/send/watch, Bot, Schedule, Concierge, IM Bridge).
func (t *composerTurnTracker) RecordAutomatedCommand(_ context.Context, agentID, sessionID, commandID string) {
	if t == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return
	}
	key := composerSessionKey(agentID, sessionID)
	t.mu.Lock()
	st := t.getOrCreateLocked(key)
	// Never downgrade a command originally queued from the user's composer.
	if containsString(st.ComposerCommandIDs, strings.TrimSpace(commandID)) {
		st.LastOrigin = "composer"
		st.ActiveComposerTurn = true
		st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		snap := t.snapshotLocked()
		t.mu.Unlock()
		t.persist(snap)
		return
	}
	st.LastOrigin = "automated"
	st.ActiveComposerTurn = false
	st.LastAllowedTurnID = ""
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	snap := t.snapshotLocked()
	t.mu.Unlock()
	t.persist(snap)
}

// OnQueuedCommandDispatched restores composer-turn ownership when an automatic
// queue drainer dispatches a command that the user originally enqueued from a
// composer, and marks automated ownership when draining a non-composer enqueue.
func (t *composerTurnTracker) OnQueuedCommandDispatched(_ context.Context, agentID, sessionID, commandID string) {
	if t == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return
	}
	key := composerSessionKey(agentID, sessionID)
	t.mu.Lock()
	st := t.getOrCreateLocked(key)
	if containsString(st.ComposerCommandIDs, strings.TrimSpace(commandID)) {
		st.LastOrigin = "composer"
		st.ActiveComposerTurn = true
	} else {
		st.LastOrigin = "automated"
		st.ActiveComposerTurn = false
		st.LastAllowedTurnID = ""
	}
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	snap := t.snapshotLocked()
	t.mu.Unlock()
	t.persist(snap)
}

// AllowCompletionInApp reports whether a task_completed notification for the
// given session/turn originated from a user composer input.
func (t *composerTurnTracker) AllowCompletionInApp(agentID, sessionID, turnID, source string) bool {
	if t == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return false
	}
	key := composerSessionKey(agentID, sessionID)
	turnID = strings.TrimSpace(turnID)

	t.mu.Lock()
	st, ok := t.states[key]
	if !ok || st == nil {
		t.mu.Unlock()
		return false
	}

	// Idempotent match for duplicate native completion events on the same turn.
	if turnID != "" && st.LastAllowedTurnID != "" && turnID == st.LastAllowedTurnID {
		t.mu.Unlock()
		return true
	}

	matchedByID := turnID != "" && containsString(st.ComposerCommandIDs, turnID)
	matchedByActive := st.ActiveComposerTurn && st.LastOrigin == "composer"
	if !matchedByID && !matchedByActive {
		t.mu.Unlock()
		return false
	}

	var snap map[string]composerOriginState
	if source != "task.upsert" {
		st.ActiveComposerTurn = false
		if turnID != "" {
			st.LastAllowedTurnID = turnID
		}
		st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		snap = t.snapshotLocked()
	}
	t.mu.Unlock()

	if snap != nil {
		t.persist(snap)
	}
	return true
}

// AllowCompletionInApp reports whether a session completion notice should alert
// the user in-app (true only for turns initiated from the Astrorder composer).
func (h *Handler) AllowCompletionInApp(agentID, sessionID, turnID, source string) bool {
	if h == nil || h.composerTurns == nil {
		return false
	}
	return h.composerTurns.AllowCompletionInApp(agentID, sessionID, turnID, source)
}
