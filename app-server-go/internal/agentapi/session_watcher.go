package agentapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const (
	prefActiveSessionWatches = "agentapi:active_session_watches"
	maxRecoveredWatchStale   = 24 * time.Hour

	SessionWatchStateWatching  = "watching"
	SessionWatchStateCompleted = "completed"
	SessionWatchStateFailed    = "failed"
	SessionWatchStateDeleted   = "deleted"
	SessionWatchStateTimedOut  = "timed_out"
	SessionWatchStateCanceled  = "canceled"

	defaultSessionWatchPollInterval       = 3 * time.Second
	defaultSessionWatchSettledUsageQuiet  = 2500 * time.Millisecond
	defaultSessionWatchSettledSilentQuiet = 8 * time.Second
	defaultSessionWatchTimeout            = 30 * time.Minute
	maxSessionWatchTimeout                = 2 * time.Hour
	minSessionWatchTimeout                = 5 * time.Second
	defaultSessionWatchMaxConcurrent      = 32
	defaultSessionWatchCompletedRetention = 15 * time.Minute
	defaultSessionWatchMaxCompleted       = 64
	maxSessionWatchSummaryRunes           = 4000
)

// SessionWatch represents the live or recently finished state of a watched child session.
type SessionWatch struct {
	ID             string `json:"id"`
	State          string `json:"state"`
	ParentKey      string `json:"parent_key"`
	ChildKey       string `json:"child_key"`
	ChildAgentID   string `json:"child_agent_id"`
	ChildSessionID string `json:"child_session_id"`
	ChildTitle     string `json:"child_title,omitempty"`
	FinalStatus    string `json:"final_status,omitempty"`
	ReplySummary   string `json:"reply_summary,omitempty"`
	Notified       bool   `json:"notified"`
	NotifyError    string `json:"notify_error,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	CompletedAt    string `json:"completed_at,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
}

// SessionWatchActivity describes a live tool, command, subagent, thinking, or approval
// event observed on a watched child session when progress emission is enabled.
type SessionWatchActivity struct {
	TurnID         string    `json:"turn_id,omitempty"`
	WatchID        string    `json:"watch_id"`
	ParentKey      string    `json:"parent_key"`
	ChildKey       string    `json:"child_key"`
	ChildAgentID   string    `json:"child_agent_id"`
	ChildSessionID string    `json:"child_session_id"`
	ActivityID     string    `json:"activity_id,omitempty"`
	Kind           string    `json:"kind"` // tool | command | subagent | thinking | approval
	ToolName       string    `json:"tool_name,omitempty"`
	Status         string    `json:"status,omitempty"`
	Title          string    `json:"title,omitempty"`
	Summary        string    `json:"summary,omitempty"`
	Command        string    `json:"command,omitempty"`
	Path           string    `json:"path,omitempty"`
	Query          string    `json:"query,omitempty"`
	URL            string    `json:"url,omitempty"`
	SubagentRole   string    `json:"subagent_role,omitempty"`
	Timestamp      time.Time `json:"timestamp"`
}

type sessionWatchStartOpts struct {
	ParentKey              string
	ChildAgentID           string
	ChildSessionID         string
	ChildTitle             string
	TurnID                 string
	EmitProgress           bool
	Timeout                time.Duration
	WaitForNewReplyOnly    bool // true for delegate (don't treat pre-dispatch empty idle as done)
	AllowImmediateIfDone   bool // true when watching an already-idle child with a final assistant reply
	BaselineAssistantCount int
	BaselineAssistantID    string
}

type sessionWatchEntry struct {
	record                 SessionWatch
	dedupeKey              string
	cancel                 context.CancelFunc
	startedAt              time.Time
	expiresAt              time.Time
	completedAt            time.Time
	turnID                 string
	emitProgress           bool
	seenActivities         map[string]bool
	sawThinkingProgress    bool
	waitForNewReplyOnly    bool
	allowImmediateIfDone   bool
	baselineAssistantCount int
	baselineAssistantID    string
	sawRunning             bool
	sawTerminalTurn        bool
	turnFailed             bool
	turnError              string
	terminalWaitTicks      int
	lastSeenStatus         string
	observedLastRole       string
	observedAssistantID    string
	observedAssistantText  string
	observedAssistantCount int
	activeToolIDs          map[string]bool
	hasPendingApproval     bool
	lastAssistantTextAt    time.Time
	lastActivityAt         time.Time
	sawPostReplyUsage      bool
	recovered              bool
}

type persistedSessionWatch struct {
	Record                 SessionWatch `json:"record"`
	WaitForNewReplyOnly    bool         `json:"wait_for_new_reply_only"`
	AllowImmediateIfDone   bool         `json:"allow_immediate_if_done"`
	BaselineAssistantCount int          `json:"baseline_assistant_count"`
	BaselineAssistantID    string       `json:"baseline_assistant_id,omitempty"`
	StartedAt              string       `json:"started_at"`
	ExpiresAt              string       `json:"expires_at"`
}

// SessionWatchManager watches child sessions until they complete their turn (idle +
// final assistant reply) or fail/delete/timeout, then automatically wakes the parent
// session via Handler.Send with a structured summary.
type SessionWatchManager struct {
	handler      *Handler
	parentCtx    context.Context
	parentCancel context.CancelFunc

	mu                   sync.Mutex
	persistMu            sync.Mutex
	watches              map[string]*sessionWatchEntry
	dedupe               map[string]string
	pollInterval         time.Duration
	settledUsageQuiet    time.Duration
	settledSilentQuiet   time.Duration
	maxConcurrent        int
	completedRetention   time.Duration
	maxCompletedRetained int
	onCompleted          func(ctx context.Context, rec SessionWatch)
	onSelfCompleted      func(ctx context.Context, rec SessionWatch)
	onProgress           func(ctx context.Context, act SessionWatchActivity)
	closed               bool
	wg                   sync.WaitGroup
}

// SetOnCompleted installs a callback notified when a concierge-owned watch finishes.
func (m *SessionWatchManager) SetOnCompleted(fn func(ctx context.Context, rec SessionWatch)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onCompleted = fn
	m.mu.Unlock()
}

// SetOnSelfCompleted installs a callback notified when a noosphere_self-owned watch finishes.
func (m *SessionWatchManager) SetOnSelfCompleted(fn func(ctx context.Context, rec SessionWatch)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onSelfCompleted = fn
	m.mu.Unlock()
}

// SetOnProgress installs a callback notified when a progress-enabled watch observes live activity.
func (m *SessionWatchManager) SetOnProgress(fn func(ctx context.Context, act SessionWatchActivity)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onProgress = fn
	m.mu.Unlock()
}

// NewSessionWatchManager constructs a background session completion watcher bound to handler
// and automatically recovers any active watches persisted before a server hot-restart.
func NewSessionWatchManager(h *Handler, parentCtx context.Context) *SessionWatchManager {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	m := &SessionWatchManager{
		handler:              h,
		parentCtx:            ctx,
		parentCancel:         cancel,
		watches:              map[string]*sessionWatchEntry{},
		dedupe:               map[string]string{},
		pollInterval:         defaultSessionWatchPollInterval,
		maxConcurrent:        defaultSessionWatchMaxConcurrent,
		completedRetention:   defaultSessionWatchCompletedRetention,
		maxCompletedRetained: defaultSessionWatchMaxCompleted,
	}
	m.restorePersisted()
	return m
}

func (m *SessionWatchManager) snapshotActivePersistedLocked() []persistedSessionWatch {
	items := make([]persistedSessionWatch, 0, len(m.watches))
	for _, entry := range m.watches {
		if entry.record.State != SessionWatchStateWatching {
			continue
		}
		items = append(items, persistedSessionWatch{
			Record:                 entry.record,
			WaitForNewReplyOnly:    entry.waitForNewReplyOnly,
			AllowImmediateIfDone:   entry.allowImmediateIfDone,
			BaselineAssistantCount: entry.baselineAssistantCount,
			BaselineAssistantID:    entry.baselineAssistantID,
			StartedAt:              entry.startedAt.UTC().Format(time.RFC3339),
			ExpiresAt:              entry.expiresAt.UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Record.CreatedAt < items[j].Record.CreatedAt })
	return items
}

func (m *SessionWatchManager) savePersistedSnapshot(items []persistedSessionWatch) {
	if m == nil || m.handler == nil || m.handler.options.Store == nil {
		return
	}
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = m.handler.options.Store.SetPreference(ctx, prefActiveSessionWatches, items, true)
}

func (m *SessionWatchManager) restorePersisted() {
	if m == nil || m.handler == nil || m.handler.options.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pref, err := m.handler.options.Store.GetPreference(ctx, prefActiveSessionWatches)
	if err != nil || !pref.Exists || pref.Value == nil {
		return
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return
	}
	var saved []persistedSessionWatch
	if err := json.Unmarshal(raw, &saved); err != nil || len(saved) == 0 {
		return
	}

	now := time.Now().UTC()
	var toLaunch []*sessionWatchEntry
	var launchCtxs []context.Context
	droppedStale := false

	m.mu.Lock()
	for _, item := range saved {
		rec := item.Record
		rec.ParentKey = strings.TrimSpace(rec.ParentKey)
		rec.ChildAgentID = strings.TrimSpace(rec.ChildAgentID)
		rec.ChildSessionID = strings.TrimSpace(rec.ChildSessionID)
		if rec.ID == "" || rec.ParentKey == "" || rec.ChildAgentID == "" || rec.ChildSessionID == "" {
			droppedStale = true
			continue
		}
		if rec.ChildKey == "" {
			rec.ChildKey = rec.ChildAgentID + "::" + rec.ChildSessionID
		}
		dedupeKey := rec.ParentKey + "\x00" + rec.ChildKey
		if _, exists := m.dedupe[dedupeKey]; exists {
			continue
		}
		startedAt, errStart := time.Parse(time.RFC3339, item.StartedAt)
		if errStart != nil {
			startedAt, errStart = time.Parse(time.RFC3339, rec.CreatedAt)
		}
		if errStart != nil {
			startedAt = now
		}
		expiresAt, errExp := time.Parse(time.RFC3339, item.ExpiresAt)
		if errExp != nil {
			expiresAt, errExp = time.Parse(time.RFC3339, rec.ExpiresAt)
		}
		if errExp != nil {
			timeout := time.Duration(rec.TimeoutSeconds) * time.Second
			if timeout <= 0 {
				timeout = defaultSessionWatchTimeout
			}
			expiresAt = startedAt.Add(timeout)
		}
		if now.Sub(expiresAt) > maxRecoveredWatchStale {
			droppedStale = true
			continue
		}
		rec.State = SessionWatchStateWatching
		watchCtx, wCancel := context.WithCancel(m.parentCtx)
		entry := &sessionWatchEntry{
			record:                 rec,
			dedupeKey:              dedupeKey,
			cancel:                 wCancel,
			startedAt:              startedAt,
			expiresAt:              expiresAt,
			waitForNewReplyOnly:    item.WaitForNewReplyOnly,
			allowImmediateIfDone:   item.AllowImmediateIfDone,
			baselineAssistantCount: item.BaselineAssistantCount,
			baselineAssistantID:    item.BaselineAssistantID,
			recovered:              true,
		}
		m.watches[rec.ID] = entry
		m.dedupe[dedupeKey] = rec.ID
		m.wg.Add(1)
		toLaunch = append(toLaunch, entry)
		launchCtxs = append(launchCtxs, watchCtx)
	}
	var updatedSnapshot []persistedSessionWatch
	if droppedStale {
		updatedSnapshot = m.snapshotActivePersistedLocked()
	}
	m.mu.Unlock()

	if droppedStale {
		m.savePersistedSnapshot(updatedSnapshot)
	}
	for i, entry := range toLaunch {
		go m.runWatch(launchCtxs[i], entry)
	}
}

// Close cancels all active child session watches and waits for goroutines to exit.
func (m *SessionWatchManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	for _, entry := range m.watches {
		if entry.cancel != nil {
			entry.cancel()
		}
	}
	m.mu.Unlock()
	m.parentCancel()
	m.wg.Wait()
}

func randomWatchID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "swatch_" + hex.EncodeToString(b[:])
}

// Start registers (or deduplicates) a completion watch from parentKey onto childAgentID::childSessionID.
func (m *SessionWatchManager) Start(ctx context.Context, opts sessionWatchStartOpts) (SessionWatch, bool, error) {
	if m == nil || m.handler == nil || m.handler.options.Store == nil {
		return SessionWatch{}, false, NewAgentApiError("unavailable", "session watcher is not configured")
	}
	parentKey := strings.TrimSpace(opts.ParentKey)
	childAgentID := strings.TrimSpace(opts.ChildAgentID)
	childSessionID := strings.TrimSpace(opts.ChildSessionID)
	if parentKey == "" || childAgentID == "" || childSessionID == "" {
		return SessionWatch{}, false, NewAgentApiError("invalid_input", "parent and child session keys are required")
	}
	childKey := childAgentID + "::" + childSessionID
	if childKey == parentKey {
		return SessionWatch{}, false, NewAgentApiError("invalid_input", "a session cannot watch itself")
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultSessionWatchTimeout
	}
	if timeout < minSessionWatchTimeout {
		timeout = minSessionWatchTimeout
	}
	if timeout > maxSessionWatchTimeout {
		timeout = maxSessionWatchTimeout
	}

	dedupeKey := parentKey + "\x00" + childKey
	now := time.Now().UTC()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return SessionWatch{}, false, NewAgentApiError("unavailable", "session watcher is closed")
	}
	m.pruneCompletedLocked(now)
	if existingID, ok := m.dedupe[dedupeKey]; ok {
		if existing, exists := m.watches[existingID]; exists && existing.record.State == SessionWatchStateWatching {
			copyRec := existing.record
			m.mu.Unlock()
			return copyRec, true, nil
		}
		delete(m.dedupe, dedupeKey)
	}
	activeCount := 0
	for _, e := range m.watches {
		if e.record.State == SessionWatchStateWatching {
			activeCount++
		}
	}
	if activeCount >= m.maxConcurrent {
		m.mu.Unlock()
		return SessionWatch{}, false, NewAgentApiError("limit_exceeded", fmt.Sprintf("maximum concurrent session watches (%d) reached", m.maxConcurrent))
	}

	watchCtx, cancel := context.WithCancel(m.parentCtx)
	watchID := randomWatchID()
	expiresAt := now.Add(timeout)
	entry := &sessionWatchEntry{
		record: SessionWatch{
			ID:             watchID,
			State:          SessionWatchStateWatching,
			ParentKey:      parentKey,
			ChildKey:       childKey,
			ChildAgentID:   childAgentID,
			ChildSessionID: childSessionID,
			ChildTitle:     strings.TrimSpace(opts.ChildTitle),
			TimeoutSeconds: int(timeout.Seconds()),
			CreatedAt:      now.Format(time.RFC3339),
			UpdatedAt:      now.Format(time.RFC3339),
			ExpiresAt:      expiresAt.Format(time.RFC3339),
		},
		dedupeKey:              dedupeKey,
		cancel:                 cancel,
		startedAt:              now,
		expiresAt:              expiresAt,
		turnID:                 strings.TrimSpace(opts.TurnID),
		emitProgress:           opts.EmitProgress,
		seenActivities:         map[string]bool{},
		waitForNewReplyOnly:    opts.WaitForNewReplyOnly,
		allowImmediateIfDone:   opts.AllowImmediateIfDone,
		baselineAssistantCount: opts.BaselineAssistantCount,
		baselineAssistantID:    opts.BaselineAssistantID,
	}
	m.watches[watchID] = entry
	m.dedupe[dedupeKey] = watchID
	snapshot := entry.record
	persisted := m.snapshotActivePersistedLocked()
	m.wg.Add(1)
	m.mu.Unlock()

	m.savePersistedSnapshot(persisted)
	go m.runWatch(watchCtx, entry)
	return snapshot, false, nil
}

// Cancel stops an active watch owned by parentKey, matching either watchID or childKey.
func (m *SessionWatchManager) Cancel(parentKey, watchID, childKey string) (*SessionWatch, bool) {
	if m == nil {
		return nil, false
	}
	parentKey = strings.TrimSpace(parentKey)
	watchID = strings.TrimSpace(watchID)
	childKey = strings.TrimSpace(childKey)

	m.mu.Lock()
	var target *sessionWatchEntry
	if watchID != "" {
		if e, ok := m.watches[watchID]; ok && (parentKey == "" || e.record.ParentKey == parentKey) {
			target = e
		}
	} else if childKey != "" {
		if id, ok := m.dedupe[parentKey+"\x00"+childKey]; ok {
			target = m.watches[id]
		}
	}
	if target == nil || target.record.State != SessionWatchStateWatching {
		m.mu.Unlock()
		return nil, false
	}
	now := time.Now().UTC()
	target.record.State = SessionWatchStateCanceled
	target.record.UpdatedAt = now.Format(time.RFC3339)
	target.record.CompletedAt = now.Format(time.RFC3339)
	target.completedAt = now
	delete(m.dedupe, target.dedupeKey)
	cancelFn := target.cancel
	target.cancel = nil
	rec := target.record
	persisted := m.snapshotActivePersistedLocked()
	m.mu.Unlock()

	m.savePersistedSnapshot(persisted)
	if cancelFn != nil {
		cancelFn()
	}
	return &rec, true
}

// List returns active and recently completed watches belonging to parentKey.
func (m *SessionWatchManager) List(parentKey string) (active []SessionWatch, recent []SessionWatch) {
	if m == nil {
		return []SessionWatch{}, []SessionWatch{}
	}
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneCompletedLocked(now)

	active = []SessionWatch{}
	recent = []SessionWatch{}
	for _, e := range m.watches {
		if parentKey != "" && e.record.ParentKey != parentKey {
			continue
		}
		if e.record.State == SessionWatchStateWatching {
			active = append(active, e.record)
		} else {
			recent = append(recent, e.record)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].CreatedAt > active[j].CreatedAt })
	sort.Slice(recent, func(i, j int) bool { return recent[i].UpdatedAt > recent[j].UpdatedAt })
	return active, recent
}

func (m *SessionWatchManager) pruneCompletedLocked(now time.Time) {
	var completed []*sessionWatchEntry
	for id, e := range m.watches {
		if e.record.State == SessionWatchStateWatching {
			continue
		}
		if !e.completedAt.IsZero() && now.Sub(e.completedAt) > m.completedRetention {
			delete(m.watches, id)
			continue
		}
		completed = append(completed, e)
	}
	if len(completed) > m.maxCompletedRetained {
		sort.Slice(completed, func(i, j int) bool {
			return completed[i].completedAt.After(completed[j].completedAt)
		})
		for _, drop := range completed[m.maxCompletedRetained:] {
			delete(m.watches, drop.record.ID)
		}
	}
}

func (m *SessionWatchManager) runWatch(ctx context.Context, entry *sessionWatchEntry) {
	defer m.wg.Done()

	var evCh <-chan *store.Event
	var unsub func()
	if m.handler.options.EventSub != nil {
		evCh, unsub = m.handler.options.EventSub.Subscribe()
		if unsub != nil {
			defer unsub()
		}
	}

	pollInterval := m.pollInterval
	if pollInterval <= 0 {
		pollInterval = defaultSessionWatchPollInterval
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	timeoutDur := time.Until(entry.expiresAt)
	if timeoutDur < 0 {
		timeoutDur = 0
	}
	timer := time.NewTimer(timeoutDur)
	defer timer.Stop()

	// Immediate initial check handles already-completed children (including children that
	// reached a terminal state while astrorder-app was restarting).
	if entry.recovered && (entry.record.ParentKey == "concierge" || entry.record.ParentKey == "concierge_steward") {
		m.mu.Lock()
		hasCb := m.onCompleted != nil
		m.mu.Unlock()
		if !hasCb {
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	if m.checkEntry(ctx, entry) {
		return
	}
	if entry.recovered && !time.Now().UTC().Before(entry.expiresAt) {
		m.handleTimeout(entry)
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			m.handleTimeout(entry)
			return
		case ev, ok := <-evCh:
			if !ok {
				evCh = nil
				continue
			}
			if ev == nil || !m.eventTargetsChild(ev, entry.record.ChildAgentID, entry.record.ChildSessionID) {
				continue
			}
			if entry.emitProgress {
				m.emitWatchProgress(ctx, entry, ev)
			}
			if m.observeEvent(entry, ev) {
				if m.checkEntry(ctx, entry) {
					return
				}
			}
		case <-ticker.C:
			if m.checkEntry(ctx, entry) {
				return
			}
		}
	}
}

func (m *SessionWatchManager) eventTargetsChild(ev *store.Event, childAgentID, childSessionID string) bool {
	if ev == nil || ev.Data == nil {
		return false
	}
	data := ev.Data
	aid, _ := data["agent_id"].(string)
	sid, _ := data["session_id"].(string)
	if aid == "" {
		aid = ev.AgentID
	}
	if sid == "" {
		sid = ev.SessionID
	}
	if sid == "" {
		if id, ok := data["id"].(string); ok && (ev.Type == "session.upsert" || ev.Type == "session.delete") {
			sid = id
		}
	}
	if sid == "" {
		if frame, ok := data["frame"].(map[string]any); ok {
			if params, ok := frame["params"].(map[string]any); ok {
				if tid, ok := params["threadId"].(string); ok && tid != "" {
					sid = tid
				}
			}
		}
	}
	if sid != childSessionID {
		return false
	}
	return aid == "" || aid == childAgentID
}

func (m *SessionWatchManager) emitWatchProgress(ctx context.Context, entry *sessionWatchEntry, ev *store.Event) {
	m.mu.Lock()
	cb := m.onProgress
	m.mu.Unlock()
	if cb == nil {
		return
	}

	act, ok := extractWatchActivity(ev)
	if !ok {
		return
	}
	act.TurnID = entry.turnID
	act.WatchID = entry.record.ID
	act.ParentKey = entry.record.ParentKey
	act.ChildKey = entry.record.ChildKey
	act.ChildAgentID = entry.record.ChildAgentID
	act.ChildSessionID = entry.record.ChildSessionID
	if act.Timestamp.IsZero() {
		act.Timestamp = time.Now().UTC()
	}

	if act.Kind == "thinking" {
		if entry.sawThinkingProgress {
			return
		}
		entry.sawThinkingProgress = true
		cb(ctx, act)
		return
	}

	act.ActivityID = normalizeWatchActivityID(act.ActivityID)
	hasDetail := act.Command != "" || act.Path != "" || act.Query != "" || act.Summary != "" || act.URL != ""
	if act.ActivityID != "" {
		if entry.seenActivities == nil {
			entry.seenActivities = map[string]bool{}
		}
		key := act.ActivityID
		if act.Kind == "approval" {
			key = "approval:" + key
		}
		if prevHadDetail, seen := entry.seenActivities[key]; seen {
			if prevHadDetail || !hasDetail {
				return
			}
			entry.seenActivities[key] = true
		} else {
			entry.seenActivities[key] = hasDetail
		}
	}

	cb(ctx, act)
}

func normalizeWatchActivityID(raw string) string {
	id := strings.TrimSpace(raw)
	for _, prefix := range []string{"agy:tool:", "hermes:tool:", "grok:tool:", "hermes-tool-"} {
		if strings.HasPrefix(id, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(id, prefix))
		}
	}
	return id
}

func isTerminalWatchActivityStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "complete", "succeeded", "success", "done", "failed", "errored", "error", "cancelled", "canceled", "interrupted", "declined", "rejected", "shutdown":
		return true
	default:
		return false
	}
}

func watchStr(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func parseWatchArgsMap(raw any) map[string]any {
	switch v := raw.(type) {
	case map[string]any:
		return v
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
			return nil
		}
		var out map[string]any
		if json.Unmarshal([]byte(trimmed), &out) == nil {
			return out
		}
	}
	return nil
}

func extractWatchCommandValue(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case []string:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				parts = append(parts, strings.TrimSpace(s))
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

func extractWatchPathFromSlice(raw any) string {
	list, ok := raw.([]any)
	if !ok {
		return ""
	}
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			if p := watchStr(m, "path", "Path", "file", "file_path", "TargetFile"); p != "" {
				return p
			}
		} else if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func populateWatchActivityFromArgs(act *SessionWatchActivity, args map[string]any) {
	if args == nil || act == nil {
		return
	}
	if act.Command == "" {
		act.Command = nonEmptyWatch(
			extractWatchCommandValue(args["command"]),
			extractWatchCommandValue(args["CommandLine"]),
			extractWatchCommandValue(args["cmd"]),
		)
	}
	if act.Summary == "" {
		act.Summary = watchStr(args, "summary", "toolSummary", "Summary", "Description", "description")
	}
	if act.Path == "" {
		act.Path = watchStr(args, "path", "Path", "TargetFile", "AbsolutePath", "DirectoryPath", "file_path", "target_file")
	}
	if act.Query == "" {
		act.Query = watchStr(args, "query", "pattern", "Query", "Pattern")
	}
	if act.URL == "" {
		act.URL = watchStr(args, "url", "Url", "Uri", "uri")
	}
	if act.SubagentRole == "" {
		act.SubagentRole = watchStr(args, "Role", "role", "subagent_role")
	}
}

func inferWatchToolActivityKind(toolName string, act SessionWatchActivity) string {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	if act.SubagentRole != "" || strings.Contains(lower, "subagent") || lower == "spawnagent" || lower == "spawn_agent" {
		return "subagent"
	}
	if act.Command != "" || lower == "run_command" || lower == "commandexecution" || lower == "command_execution" || lower == "bash" || lower == "shell" || lower == "exec_command" || lower == "terminal" {
		return "command"
	}
	return "tool"
}

func extractWatchActivity(ev *store.Event) (SessionWatchActivity, bool) {
	if ev == nil || ev.Data == nil {
		return SessionWatchActivity{}, false
	}
	data := ev.Data

	switch ev.Type {
	case "message.upsert", "message.delta":
		role := strings.ToLower(watchStr(data, "role"))
		kind := strings.ToLower(watchStr(data, "kind"))
		if ev.Type == "message.upsert" && (role == "tool" || kind == "tool") {
			toolMap := parseWatchArgsMap(data["tool"])
			status := nonEmptyWatch(watchStr(toolMap, "status"), watchStr(data, "status"))
			if isTerminalWatchActivityStatus(status) {
				return SessionWatchActivity{}, false
			}
			act := SessionWatchActivity{
				ActivityID: nonEmptyWatch(
					watchStr(toolMap, "id", "call_id", "tool_call_id"),
					watchStr(data, "id"),
				),
				ToolName: nonEmptyWatch(watchStr(toolMap, "name", "tool"), watchStr(data, "tool_name")),
				Status:   nonEmptyWatch(status, "running"),
				Title:    nonEmptyWatch(watchStr(toolMap, "title", "name"), watchStr(data, "title")),
				Summary:  watchStr(toolMap, "summary", "Summary", "Description", "description"),
			}
			if toolMap != nil {
				populateWatchActivityFromArgs(&act, parseWatchArgsMap(toolMap["arguments"]))
				populateWatchActivityFromArgs(&act, parseWatchArgsMap(toolMap["input"]))
				if act.Path == "" {
					act.Path = extractWatchPathFromSlice(toolMap["locations"])
				}
			}
			populateWatchActivityFromArgs(&act, parseWatchArgsMap(data["arguments"]))
			populateWatchActivityFromArgs(&act, parseWatchArgsMap(data["input"]))
			act.Kind = inferWatchToolActivityKind(act.ToolName, act)
			return act, true
		}

		thinking := watchStr(data, "thinking")
		if kind == "thinking" || (thinking != "" && extractWatchMessageText(data) == "") {
			return SessionWatchActivity{
				ActivityID: watchStr(data, "id"),
				Kind:       "thinking",
				Status:     "running",
				Summary:    thinking,
			}, true
		}
		return SessionWatchActivity{}, false

	case "task.live", "task.upsert":
		taskKind := strings.ToLower(watchStr(data, "kind"))
		if taskKind != "tool" && taskKind != "subagent" {
			return SessionWatchActivity{}, false
		}
		progress := parseWatchArgsMap(data["progress"])
		// Antigravity emits rich message.upsert (role="tool") with full toolSummary/arguments
		// milliseconds before its stripped task.live twin (which carries a different ID and no summary).
		// Skip the stripped task twin so it never overwrites the rich Chinese toolSummary!
		if taskKind == "tool" && strings.EqualFold(watchStr(progress, "source"), "antigravity") {
			return SessionWatchActivity{}, false
		}
		status := watchStr(data, "status")
		nativeStatus := watchStr(progress, "native_status")
		if isTerminalWatchActivityStatus(status) || (status == "" && isTerminalWatchActivityStatus(nativeStatus)) {
			return SessionWatchActivity{}, false
		}

		act := SessionWatchActivity{
			ActivityID: nonEmptyWatch(watchStr(progress, "tool_call_id"), watchStr(data, "id")),
			ToolName:   nonEmptyWatch(watchStr(progress, "tool", "name"), watchStr(data, "tool_name")),
			Status:     nonEmptyWatch(status, nativeStatus, "running"),
			Title:      watchStr(data, "title"),
			Summary:    watchStr(progress, "summary", "Summary", "Description", "description"),
			Command:    extractWatchCommandValue(data["command"]),
			SubagentRole: watchStr(progress, "subagent_role", "role", "Role", "agent_path"),
		}
		if progress != nil {
			populateWatchActivityFromArgs(&act, parseWatchArgsMap(progress["arguments"]))
			populateWatchActivityFromArgs(&act, parseWatchArgsMap(progress["input"]))
			if act.Path == "" {
				act.Path = nonEmptyWatch(
					extractWatchPathFromSlice(progress["changes"]),
					extractWatchPathFromSlice(progress["locations"]),
				)
			}
		}
		if act.ToolName == "" && taskKind == "tool" {
			act.ToolName = act.Title
		}
		if taskKind == "subagent" {
			act.Kind = "subagent"
		} else {
			act.Kind = inferWatchToolActivityKind(act.ToolName, act)
		}
		return act, true

	case "codex.notification":
		frame, _ := data["frame"].(map[string]any)
		if frame == nil {
			frame = data
		}
		if watchStr(frame, "method") != "item/started" {
			return SessionWatchActivity{}, false
		}
		params, _ := frame["params"].(map[string]any)
		item, _ := params["item"].(map[string]any)
		if item == nil {
			return SessionWatchActivity{}, false
		}
		itemType := watchStr(item, "type")
		switch itemType {
		case "commandExecution", "mcpToolCall", "webSearch", "fileChange":
		default:
			return SessionWatchActivity{}, false
		}
		status := watchStr(item, "status")
		if isTerminalWatchActivityStatus(status) {
			return SessionWatchActivity{}, false
		}
		act := SessionWatchActivity{
			ActivityID: watchStr(item, "id"),
			Status:     nonEmptyWatch(status, "running"),
			Command:    extractWatchCommandValue(item["command"]),
			Query:      watchStr(item, "query"),
		}
		populateWatchActivityFromArgs(&act, parseWatchArgsMap(item["arguments"]))
		populateWatchActivityFromArgs(&act, parseWatchArgsMap(item["input"]))
		switch itemType {
		case "commandExecution":
			act.Kind = "command"
			act.ToolName = "commandExecution"
			act.Title = nonEmptyWatch(watchStr(item, "title"), "commandExecution")
		case "mcpToolCall":
			act.Kind = "tool"
			act.ToolName = nonEmptyWatch(watchStr(item, "tool", "name"), "mcpToolCall")
			act.Title = nonEmptyWatch(watchStr(item, "tool", "title"), "mcpToolCall")
		case "webSearch":
			act.Kind = "tool"
			act.ToolName = "webSearch"
			act.Title = nonEmptyWatch(act.Query, "webSearch")
		case "fileChange":
			act.Kind = "tool"
			act.ToolName = "fileChange"
			act.Title = "fileChange"
			if act.Path == "" {
				act.Path = nonEmptyWatch(watchStr(item, "path"), extractWatchPathFromSlice(item["changes"]))
			}
		}
		return act, true

	case "approval.upsert":
		if !strings.EqualFold(watchStr(data, "state"), "pending") {
			return SessionWatchActivity{}, false
		}
		toolCall := parseWatchArgsMap(data["tool_call"])
		if toolCall == nil {
			toolCall = parseWatchArgsMap(data["toolCall"])
		}
		act := SessionWatchActivity{
			ActivityID: nonEmptyWatch(watchStr(data, "id"), watchStr(data, "target_id")),
			Kind:       "approval",
			Status:     "pending",
			ToolName:   nonEmptyWatch(watchStr(data, "tool_name"), watchStr(toolCall, "name")),
			Title:      nonEmptyWatch(watchStr(data, "title"), watchStr(toolCall, "title"), watchStr(data, "tool_name"), watchStr(data, "command")),
			Summary:    nonEmptyWatch(watchStr(data, "summary"), watchStr(data, "reason"), watchStr(data, "detail"), watchStr(data, "command")),
			Command:    extractWatchCommandValue(data["command"]),
		}
		return act, true
	}

	return SessionWatchActivity{}, false
}

func (m *SessionWatchManager) observeEvent(entry *sessionWatchEntry, ev *store.Event) bool {
	data := ev.Data
	now := time.Now().UTC()
	switch ev.Type {
	case "session.delete":
		return true
	case "session.upsert":
		if st, ok := data["status"].(string); ok {
			st = strings.TrimSpace(st)
			if st == "running" || st == "waiting_approval" {
				entry.sawRunning = true
			}
			if st == "idle" || st == "error" {
				return true
			}
		}
		return false
	case "message.upsert":
		entry.lastActivityAt = now
		role, _ := data["role"].(string)
		kind, _ := data["kind"].(string)
		if role != "" {
			entry.observedLastRole = role
		}
		if strings.EqualFold(role, "tool") || strings.EqualFold(kind, "tool") {
			toolMap := parseWatchArgsMap(data["tool"])
			toolID := normalizeWatchActivityID(nonEmptyWatch(
				watchStr(toolMap, "id", "call_id", "tool_call_id"),
				watchStr(data, "id"),
			))
			toolStatus := nonEmptyWatch(watchStr(toolMap, "status"), watchStr(data, "status"))
			if toolID != "" {
				if entry.activeToolIDs == nil {
					entry.activeToolIDs = map[string]bool{}
				}
				if isTerminalWatchActivityStatus(toolStatus) {
					delete(entry.activeToolIDs, toolID)
				} else {
					entry.activeToolIDs[toolID] = true
					entry.sawPostReplyUsage = false
				}
			}
			return false
		}
		if role == "assistant" {
			if txt := extractWatchMessageText(data); txt != "" {
				id, _ := data["id"].(string)
				changed := txt != entry.observedAssistantText || id != entry.observedAssistantID
				if id == "" || id != entry.observedAssistantID {
					entry.observedAssistantCount++
				}
				entry.observedAssistantID = id
				entry.observedAssistantText = txt
				if changed && (id == "" || id != entry.baselineAssistantID) {
					entry.lastAssistantTextAt = now
					entry.sawPostReplyUsage = false
				}
			}
			return true
		}
		return false
	case "message.delta":
		entry.lastActivityAt = now
		return false
	case "task.live", "task.upsert":
		taskKind := strings.ToLower(watchStr(data, "kind"))
		if taskKind == "tool" || taskKind == "subagent" {
			progress := parseWatchArgsMap(data["progress"])
			// For Antigravity tools, track active state from message.upsert(role="tool") above
			// so live message IDs and agy:tool:call_* IDs never drift out of sync.
			if !(taskKind == "tool" && strings.EqualFold(watchStr(progress, "source"), "antigravity")) {
				entry.lastActivityAt = now
				tid := normalizeWatchActivityID(nonEmptyWatch(watchStr(progress, "tool_call_id"), watchStr(data, "id")))
				st := nonEmptyWatch(watchStr(data, "status"), watchStr(progress, "native_status"))
				if tid != "" {
					if entry.activeToolIDs == nil {
						entry.activeToolIDs = map[string]bool{}
					}
					if isTerminalWatchActivityStatus(st) {
						delete(entry.activeToolIDs, tid)
					} else {
						entry.activeToolIDs[tid] = true
						entry.sawPostReplyUsage = false
					}
				}
			}
		}
		return false
	case "approval.upsert":
		entry.lastActivityAt = now
		entry.hasPendingApproval = strings.EqualFold(watchStr(data, "state"), "pending")
		if entry.hasPendingApproval {
			entry.sawPostReplyUsage = false
		}
		return false
	case "token.usage":
		// Antigravity runPrompt emits post-turn token.usage right after session/prompt returns,
		// even when an unrelated background GUI app (e.g. launched desktop app) keeps
		// sessions.status="running" via reactiveWaiting.
		if !entry.lastAssistantTextAt.IsZero() && entry.observedLastRole == "assistant" &&
			len(entry.activeToolIDs) == 0 && !entry.hasPendingApproval {
			entry.sawPostReplyUsage = true
			return true
		}
		return false
	case "codex.notification":
		frame, _ := data["frame"].(map[string]any)
		if frame == nil {
			frame = data
		}
		if method, _ := frame["method"].(string); method == "turn/completed" {
			entry.sawTerminalTurn = true
			if params, ok := frame["params"].(map[string]any); ok {
				if turn, ok := params["turn"].(map[string]any); ok {
					st, _ := turn["status"].(string)
					if st == "failed" || st == "interrupted" {
						entry.turnFailed = true
						entry.turnError = "turn " + st
					}
				}
			}
			return true
		}
		return false
	case "hermes.command_complete":
		entry.sawTerminalTurn = true
		outcome, _ := data["outcome"].(string)
		if data["error"] != nil || outcome == "failed" || outcome == "cancelled" {
			entry.turnFailed = true
			if errStr, ok := data["error"].(string); ok && errStr != "" {
				entry.turnError = errStr
			} else if outcome != "" {
				entry.turnError = outcome
			}
		}
		return true
	case "grok.completed":
		entry.sawTerminalTurn = true
		if data["error"] != nil || data["cancelled"] == true {
			entry.turnFailed = true
			if errStr, ok := data["error"].(string); ok && errStr != "" {
				entry.turnError = errStr
			} else {
				entry.turnError = "cancelled"
			}
		}
		return true
	case "command.upsert":
		if data["awaiting_input"] == true || data["superseded"] == true || data["steered"] == true {
			return false
		}
		action, _ := data["action"].(string)
		if action != "send" && action != "enqueue" {
			return false
		}
		state, _ := data["state"].(string)
		switch state {
		case "completed", "done":
			entry.sawTerminalTurn = true
			return true
		case "failed", "error", "cancelled", "rejected":
			entry.sawTerminalTurn = true
			entry.turnFailed = true
			if errStr, ok := data["error"].(string); ok && errStr != "" {
				entry.turnError = errStr
			} else {
				entry.turnError = state
			}
			return true
		}
	}
	return false
}

type childReplySnapshot struct {
	lastRole            string
	latestAssistantID   string
	latestAssistantText string
	assistantCount      int
}

func (m *SessionWatchManager) inspectChildMessages(ctx context.Context, agentID, sessionID string) childReplySnapshot {
	snap := childReplySnapshot{}
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, readErr := m.handler.invokeSessionsRead(readCtx, map[string]any{
		"agent_id":   agentID,
		"session_id": sessionID,
		"limit":      20,
	})
	if readErr != nil {
		return snap
	}
	resMap, ok := res.(map[string]any)
	if !ok {
		return snap
	}
	var rawItems []map[string]any
	if typed, ok := resMap["items"].([]map[string]any); ok {
		rawItems = typed
	} else if anyItems, ok2 := resMap["items"].([]any); ok2 {
		for _, raw := range anyItems {
			if item, ok3 := raw.(map[string]any); ok3 {
				rawItems = append(rawItems, item)
			}
		}
	}
	for _, msg := range rawItems {
		role, _ := msg["role"].(string)
		text := extractWatchMessageText(msg)
		if role != "" {
			snap.lastRole = role
		}
		if role == "assistant" && text != "" {
			snap.assistantCount++
			if id, ok := msg["id"].(string); ok {
				snap.latestAssistantID = id
			}
			snap.latestAssistantText = text
		}
	}
	return snap
}

func (m *SessionWatchManager) inspectChildMessagesForEntry(ctx context.Context, entry *sessionWatchEntry) childReplySnapshot {
	snap := m.inspectChildMessages(ctx, entry.record.ChildAgentID, entry.record.ChildSessionID)
	if snap.latestAssistantText == "" && entry.observedAssistantText != "" {
		snap.latestAssistantText = entry.observedAssistantText
		snap.latestAssistantID = entry.observedAssistantID
		if entry.observedAssistantCount > snap.assistantCount {
			snap.assistantCount = entry.observedAssistantCount
		}
		if snap.lastRole == "" {
			snap.lastRole = entry.observedLastRole
		}
	}
	return snap
}

func extractWatchMessageText(msg map[string]any) string {
	for _, key := range []string{"text", "content", "markdown"} {
		if s, ok := msg[key].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func truncateWatchRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return strings.TrimSpace(string(runes[:max])) + "\n…（回复较长已截断，完整内容请调用 sessions read 查看）"
}

func (m *SessionWatchManager) checkEntry(ctx context.Context, entry *sessionWatchEntry) bool {
	if ctx.Err() != nil {
		return true
	}
	sess, err := m.handler.options.Store.GetSession(ctx, entry.record.ChildAgentID, entry.record.ChildSessionID)
	if err != nil {
		return false
	}
	if sess == nil {
		m.finalizeAndNotify(entry, SessionWatchStateDeleted, "deleted", "子会话已被删除或移除。")
		return true
	}

	if title, ok := sess["title"].(string); ok && strings.TrimSpace(title) != "" {
		m.mu.Lock()
		entry.record.ChildTitle = strings.TrimSpace(title)
		m.mu.Unlock()
	}
	status, _ := sess["status"].(string)
	status = strings.TrimSpace(status)
	entry.lastSeenStatus = status

	if status == "running" || status == "waiting_approval" {
		entry.sawRunning = true
	}

	if status == "error" || entry.turnFailed {
		snap := m.inspectChildMessagesForEntry(ctx, entry)
		summary := snap.latestAssistantText
		if summary == "" {
			if entry.turnError != "" {
				summary = "子会话执行异常终止：" + entry.turnError
			} else {
				summary = "子会话进入 error 状态，未产出有效最终回复。"
			}
		} else if entry.turnError != "" {
			summary = fmt.Sprintf("子会话异常终止（%s）。最后片段：\n%s", entry.turnError, summary)
		}
		finalStatus := status
		if finalStatus == "" {
			finalStatus = "error"
		}
		m.finalizeAndNotify(entry, SessionWatchStateFailed, finalStatus, summary)
		return true
	}

	if status != "idle" {
		// In Concierge Steward voice turns, an unrelated lingering background process
		// (e.g. a desktop app launched earlier via run_command) can keep Antigravity's
		// session status in "running" (reactiveWaiting) even after the Agent's prompt RPC
		// returned its final reply + token.usage. Once a fresh assistant reply has settled
		// quietly with zero active tools and zero pending approvals, complete the watch so
		// the final spoken reply plays promptly instead of hanging!
		if entry.record.ParentKey == "concierge_steward" &&
			entry.observedAssistantText != "" &&
			entry.observedLastRole == "assistant" &&
			len(entry.activeToolIDs) == 0 &&
			!entry.hasPendingApproval &&
			!entry.lastAssistantTextAt.IsZero() {
			hasNewObserved := entry.observedAssistantCount > 0 &&
				(entry.observedAssistantID == "" || entry.observedAssistantID != entry.baselineAssistantID)
			if hasNewObserved {
				now := time.Now().UTC()
				usageQuiet := m.settledUsageQuiet
				if usageQuiet <= 0 {
					usageQuiet = defaultSessionWatchSettledUsageQuiet
				}
				silentQuiet := m.settledSilentQuiet
				if silentQuiet <= 0 {
					silentQuiet = defaultSessionWatchSettledSilentQuiet
				}
				sinceReply := now.Sub(entry.lastAssistantTextAt)
				sinceAct := now.Sub(entry.lastActivityAt)
				if (entry.sawPostReplyUsage && sinceReply >= usageQuiet && sinceAct >= usageQuiet) ||
					(sinceReply >= silentQuiet && sinceAct >= silentQuiet) {
					m.finalizeAndNotify(entry, SessionWatchStateCompleted, "idle", entry.observedAssistantText)
					return true
				}
			}
		}
		return false
	}

	snap := m.inspectChildMessagesForEntry(ctx, entry)
	hasNewReply := snap.latestAssistantText != "" &&
		(snap.assistantCount > entry.baselineAssistantCount ||
			(snap.latestAssistantID != "" && snap.latestAssistantID != entry.baselineAssistantID))

	if entry.sawTerminalTurn {
		if snap.latestAssistantText != "" || entry.terminalWaitTicks >= 1 {
			summary := snap.latestAssistantText
			if summary == "" {
				summary = "子会话已完成推理并进入 idle 状态（未检索到文本回复，请按需调用 sessions read 查看详情）。"
			}
			m.finalizeAndNotify(entry, SessionWatchStateCompleted, "idle", summary)
			return true
		}
		entry.terminalWaitTicks++
		return false
	}

	if hasNewReply {
		m.finalizeAndNotify(entry, SessionWatchStateCompleted, "idle", snap.latestAssistantText)
		return true
	}

	if !entry.waitForNewReplyOnly && entry.allowImmediateIfDone && snap.lastRole == "assistant" && snap.latestAssistantText != "" {
		m.finalizeAndNotify(entry, SessionWatchStateCompleted, "idle", snap.latestAssistantText)
		return true
	}

	return false
}

func (m *SessionWatchManager) handleTimeout(entry *sessionWatchEntry) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	snap := m.inspectChildMessagesForEntry(ctx, entry)
	summary := fmt.Sprintf("等待子会话完成超时（已超过 %d 秒，当前状态：%s）。", entry.record.TimeoutSeconds, nonEmptyWatch(entry.lastSeenStatus, "unknown"))
	if snap.latestAssistantText != "" {
		summary += "\n\n最新可见回复片段：\n" + snap.latestAssistantText
	}
	m.finalizeAndNotify(entry, SessionWatchStateTimedOut, nonEmptyWatch(entry.lastSeenStatus, "timed_out"), summary)
}

func nonEmptyWatch(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (m *SessionWatchManager) finalizeAndNotify(entry *sessionWatchEntry, state, finalStatus, rawSummary string) {
	now := time.Now().UTC()
	summary := truncateWatchRunes(rawSummary, maxSessionWatchSummaryRunes)

	m.mu.Lock()
	if entry.record.State != SessionWatchStateWatching {
		m.mu.Unlock()
		return
	}
	entry.record.State = state
	entry.record.FinalStatus = finalStatus
	entry.record.ReplySummary = summary
	entry.record.UpdatedAt = now.Format(time.RFC3339)
	entry.record.CompletedAt = now.Format(time.RFC3339)
	entry.completedAt = now
	delete(m.dedupe, entry.dedupeKey)
	cancelFn := entry.cancel
	entry.cancel = nil
	rec := entry.record
	recovered := entry.recovered
	elapsed := now.Sub(entry.startedAt).Round(time.Second)
	persisted := m.snapshotActivePersistedLocked()
	m.mu.Unlock()

	m.savePersistedSnapshot(persisted)
	if cancelFn != nil {
		cancelFn()
	}

	notifyText := formatSessionWatchWakeup(rec, elapsed)
	notifyCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var notifyErr error
	if rec.ParentKey == "concierge" || rec.ParentKey == "concierge_steward" {
		m.mu.Lock()
		cb := m.onCompleted
		m.mu.Unlock()
		if cb != nil {
			cb(notifyCtx, rec)
		}
	} else if m.isPrivateSelfParent(notifyCtx, rec.ParentKey) {
		m.mu.Lock()
		cb := m.onSelfCompleted
		m.mu.Unlock()
		if cb != nil {
			cb(notifyCtx, rec)
		}
	} else {
		notifyErr = m.handler.Send(notifyCtx, rec.ParentKey, notifyText)
		// After a hot-restart, retry briefly if the daemon gRPC link is still warming up.
		if notifyErr != nil && recovered {
			for _, backoff := range []time.Duration{1500 * time.Millisecond, 3 * time.Second} {
				if strings.Contains(strings.ToLower(notifyErr.Error()), "not_found") {
					break
				}
				select {
				case <-notifyCtx.Done():
				case <-time.After(backoff):
					notifyErr = m.handler.Send(notifyCtx, rec.ParentKey, notifyText)
				}
				if notifyErr == nil {
					break
				}
			}
		}
	}
	m.mu.Lock()
	if notifyErr != nil {
		entry.record.Notified = false
		entry.record.NotifyError = notifyErr.Error()
		if m.handler.options.Logger != nil {
			m.handler.options.Logger.Warn("session watch wakeup failed", "watch_id", rec.ID, "parent_key", rec.ParentKey, "child_key", rec.ChildKey, "error", notifyErr)
		}
	} else {
		entry.record.Notified = true
		entry.record.NotifyError = ""
	}
	entry.record.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	finalRec := entry.record
	m.mu.Unlock()

	if m.handler.options.Publisher != nil {
		_ = m.handler.options.Publisher.Publish(notifyCtx, "session_watch.completed", map[string]any{
			"watch_id":     finalRec.ID,
			"state":        finalRec.State,
			"parent_key":   finalRec.ParentKey,
			"child_key":    finalRec.ChildKey,
			"child_title":  finalRec.ChildTitle,
			"final_status": finalRec.FinalStatus,
			"notified":     finalRec.Notified,
		})
	}
}

func (m *SessionWatchManager) isPrivateSelfParent(ctx context.Context, parentKey string) bool {
	if m == nil || m.handler == nil || m.handler.options.Store == nil {
		return false
	}
	aid, sid, ok := strings.Cut(strings.TrimSpace(parentKey), "::")
	if !ok || strings.TrimSpace(aid) == "" || strings.TrimSpace(sid) == "" {
		return false
	}
	row, err := m.handler.options.Store.GetSession(ctx, strings.TrimSpace(aid), strings.TrimSpace(sid))
	if err != nil || row == nil {
		return false
	}
	return store.IsPrivateNoosphereSelfSession(row)
}

func formatSessionWatchWakeup(rec SessionWatch, elapsed time.Duration) string {
	statusLabel := rec.State
	switch rec.State {
	case SessionWatchStateCompleted:
		statusLabel = "已完成 (idle)"
	case SessionWatchStateFailed:
		statusLabel = "异常终止 (" + nonEmptyWatch(rec.FinalStatus, "error") + ")"
	case SessionWatchStateDeleted:
		statusLabel = "已删除 (deleted)"
	case SessionWatchStateTimedOut:
		statusLabel = "监听超时 (timed_out)"
	}
	lines := []string{
		"[子会话完成回调 · sessions.watch]",
		"- 子会话键: " + rec.ChildKey,
		"- 子会话标题: " + nonEmptyWatch(rec.ChildTitle, "(未命名)"),
		"- 终态: " + statusLabel,
		"- 监听耗时: " + elapsed.String(),
		"",
		"### 最终回复摘要",
		nonEmptyWatch(rec.ReplySummary, "（无文本回复）"),
		"",
		fmt.Sprintf("（如需查看完整上下文或继续追问，可调用 `aoa sessions read --key %s`）", rec.ChildKey),
	}
	return strings.Join(lines, "\n")
}

func (h *Handler) requireWatchCaller(payload map[string]any) (string, error) {
	if payload == nil {
		return "", NewAgentApiError("invalid_caller", "caller identity is required for session watches")
	}
	if _, hasCaller := payload["caller"]; !hasCaller {
		return "", NewAgentApiError("invalid_caller", "verified caller object is required for session watches")
	}
	aid, _ := payload["caller_agent_id"].(string)
	sid, _ := payload["caller_session_id"].(string)
	aid = strings.TrimSpace(aid)
	sid = strings.TrimSpace(sid)
	if aid == "" || sid == "" {
		return "", NewAgentApiError("invalid_caller", "caller agent_id and session_id are required for session watches")
	}
	return aid + "::" + sid, nil
}

func parseWatchTimeoutSeconds(payload map[string]any, keys ...string) (time.Duration, error) {
	for _, key := range keys {
		raw, exists := payload[key]
		if !exists || raw == nil {
			continue
		}
		secs, ok := parseLooseInt(raw)
		if !ok || secs <= 0 {
			return 0, NewAgentApiError("invalid_input", fmt.Sprintf("%s must be a positive integer", key))
		}
		d := time.Duration(secs) * time.Second
		if d < minSessionWatchTimeout || d > maxSessionWatchTimeout {
			return 0, NewAgentApiError("invalid_input", fmt.Sprintf("%s must be between %d and %d", key, int(minSessionWatchTimeout.Seconds()), int(maxSessionWatchTimeout.Seconds())))
		}
		return d, nil
	}
	return defaultSessionWatchTimeout, nil
}

func (h *Handler) invokeSessionsWatch(ctx context.Context, payload map[string]any) (any, error) {
	parentKey, err := h.requireWatchCaller(payload)
	if err != nil {
		return nil, err
	}
	childAgentID, childSessionID, err := parseSessionKey(payload)
	if err != nil {
		return nil, err
	}
	childSess, err := h.options.Store.GetSession(ctx, childAgentID, childSessionID)
	if err != nil {
		return nil, err
	}
	if childSess == nil {
		return nil, NewAgentApiError("not_found", fmt.Sprintf("Session '%s::%s' was not found", childAgentID, childSessionID))
	}
	timeout, err := parseWatchTimeoutSeconds(payload, "timeout_seconds", "watch_timeout_seconds")
	if err != nil {
		return nil, err
	}

	childTitle, _ := childSess["title"].(string)
	childStatus, _ := childSess["status"].(string)
	snap := h.sessionWatcher.inspectChildMessages(ctx, childAgentID, childSessionID)

	// If the child is currently running, baseline captures any earlier turns so we wait
	// strictly for a new reply; if already idle with a final assistant reply, wake immediately.
	baseCount := snap.assistantCount
	baseID := snap.latestAssistantID
	allowImmediate := strings.TrimSpace(childStatus) == "idle" && snap.lastRole == "assistant" && snap.latestAssistantText != ""

	watch, reused, err := h.sessionWatcher.Start(ctx, sessionWatchStartOpts{
		ParentKey:              parentKey,
		ChildAgentID:           childAgentID,
		ChildSessionID:         childSessionID,
		ChildTitle:             childTitle,
		Timeout:                timeout,
		WaitForNewReplyOnly:    false,
		AllowImmediateIfDone:   allowImmediate,
		BaselineAssistantCount: baseCount,
		BaselineAssistantID:    baseID,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":     true,
		"reused": reused,
		"watch":  watch,
	}, nil
}

func (h *Handler) invokeSessionsUnwatch(ctx context.Context, payload map[string]any) (any, error) {
	parentKey, err := h.requireWatchCaller(payload)
	if err != nil {
		return nil, err
	}
	watchID := strings.TrimSpace(payloadString(payload, "watch_id"))
	if watchID == "" {
		watchID = strings.TrimSpace(payloadString(payload, "id"))
	}
	childKey := strings.TrimSpace(payloadString(payload, "key"))
	if childKey == "" {
		aid := strings.TrimSpace(payloadString(payload, "agent_id"))
		sid := strings.TrimSpace(payloadString(payload, "session_id"))
		if aid != "" && sid != "" {
			childKey = aid + "::" + sid
		}
	}
	if watchID == "" && childKey == "" {
		return nil, NewAgentApiError("invalid_input", "watch_id or key is required")
	}
	rec, canceled := h.sessionWatcher.Cancel(parentKey, watchID, childKey)
	if !canceled {
		return nil, NewAgentApiError("not_found", "Active session watch not found")
	}
	return map[string]any{
		"ok":       true,
		"canceled": true,
		"watch":    rec,
	}, nil
}

func (h *Handler) invokeSessionsWatches(_ context.Context, payload map[string]any) (any, error) {
	parentKey, err := h.requireWatchCaller(payload)
	if err != nil {
		return nil, err
	}
	active, recent := h.sessionWatcher.List(parentKey)
	return map[string]any{
		"ok":           true,
		"parent_key":   parentKey,
		"items":        active,
		"recent":       recent,
		"active_count": len(active),
	}, nil
}
