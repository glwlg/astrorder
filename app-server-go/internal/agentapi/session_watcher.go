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

type sessionWatchStartOpts struct {
	ParentKey              string
	ChildAgentID           string
	ChildSessionID         string
	ChildTitle             string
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
	maxConcurrent        int
	completedRetention   time.Duration
	maxCompletedRetained int
	onCompleted          func(ctx context.Context, rec SessionWatch)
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

func (m *SessionWatchManager) observeEvent(entry *sessionWatchEntry, ev *store.Event) bool {
	data := ev.Data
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
		role, _ := data["role"].(string)
		if role != "" {
			entry.observedLastRole = role
		}
		if role == "assistant" {
			if txt := extractWatchMessageText(data); txt != "" {
				id, _ := data["id"].(string)
				if id == "" || id != entry.observedAssistantID {
					entry.observedAssistantCount++
				}
				entry.observedAssistantID = id
				entry.observedAssistantText = txt
			}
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
		fmt.Sprintf("（如需查看完整上下文或继续追问，可调用 `astrorder-agent sessions read --key %s`）", rec.ChildKey),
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
