package store

import (
	"sync"
)

const (
	// DefaultTransientQueueCapacity is the default bounded capacity for live event buffers,
	// large enough to absorb multi-tool bursts without tripping overflow.
	DefaultTransientQueueCapacity = 2048
	// DefaultTransientSessionMaxItems bounds retained live message/task snapshots per session.
	DefaultTransientSessionMaxItems = 256
	// DefaultTransientMaxSessions bounds how many active sessions retain live snapshots in memory.
	DefaultTransientMaxSessions = 64
)

// IsTransientEvent identifies live transcript payloads which must never enter App SQLite.
func IsTransientEvent(kind string) bool {
	switch kind {
	case "message.upsert", "message.delta", "task.live", "bot_group.message", "concierge.progress", "concierge.avatar_display", "desktop_control.overlay_yield", "desktop_control.user_aborted", "hermes.stream", "hermes.notification", "codex.notification", "grok.notification", "hermes.command_complete", "grok.completed", "codex.command_complete", "hermes.compaction":
		return true
	}
	return false
}

// IsDroppableTransientEvent identifies high-frequency incremental deltas and raw notifications
// that may be evicted oldest-first under backpressure. State-transition frames such as
// message.upsert (including tool call records), task.live, and completion events return false
// so burst output never drops visible tool cards or terminal state transitions.
func IsDroppableTransientEvent(kind string) bool {
	switch kind {
	case "message.delta", "codex.notification", "hermes.stream", "hermes.notification", "grok.notification", "concierge.progress":
		return true
	}
	return false
}

// TransientBufferStats reports eviction telemetry for a TransientEventRing.
type TransientBufferStats struct {
	Len               int
	Cap               int
	Enqueued          uint64
	DroppedDeltas     uint64
	CriticalEvictions uint64
}

// TransientEventRing is a thread-safe bounded event queue that preserves state-transition
// frames (message.upsert, task.live, durable events) under backpressure by evicting the
// oldest droppable delta instead of clearing the whole buffer.
type TransientEventRing struct {
	mu                sync.Mutex
	capacity          int
	items             []*Event
	notify            chan struct{}
	enqueued          uint64
	droppedDeltas     uint64
	criticalEvictions uint64
}

// NewTransientEventRing allocates a bounded transient-aware event ring.
// Non-positive capacity defaults to DefaultTransientQueueCapacity.
func NewTransientEventRing(capacity int) *TransientEventRing {
	if capacity <= 0 {
		capacity = DefaultTransientQueueCapacity
	}
	return &TransientEventRing{
		capacity: capacity,
		items:    make([]*Event, 0, min(capacity, 256)),
		notify:   make(chan struct{}, 1),
	}
}

// Notify returns a channel signaled whenever one or more events are pushed.
func (r *TransientEventRing) Notify() <-chan struct{} {
	return r.notify
}

// Push appends ev to the ring without ever clearing the batch.
// When full, Push evicts the oldest droppable delta (ring-eviction of deltas).
// If the ring contains only non-droppable events:
//   - a droppable incoming event is dropped without touching queued state frames;
//   - a non-droppable incoming event evicts only the single oldest entry (never the whole batch).
//
// Returns true if ev was stored, and false if the incoming droppable event was shed.
func (r *TransientEventRing) Push(ev *Event) bool {
	if ev == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.enqueued++
	if len(r.items) < r.capacity {
		r.items = append(r.items, ev)
		r.signalLocked()
		return true
	}

	incomingDroppable := IsDroppableTransientEvent(ev.Type)
	// Locate the oldest droppable delta in the ring and evict only that slot.
	dropIdx := -1
	for i, existing := range r.items {
		if existing != nil && IsDroppableTransientEvent(existing.Type) {
			dropIdx = i
			break
		}
	}
	if dropIdx >= 0 {
		copy(r.items[dropIdx:], r.items[dropIdx+1:])
		r.items[len(r.items)-1] = ev
		r.droppedDeltas++
		r.signalLocked()
		return true
	}

	// Buffer is 100% full of critical/non-droppable events.
	if incomingDroppable {
		// Shed the incoming delta rather than losing any tool upsert or durable frame.
		r.droppedDeltas++
		return false
	}

	// Both buffer and incoming event are non-droppable: ring-evict only the single oldest
	// entry instead of discarding the entire queue.
	copy(r.items, r.items[1:])
	r.items[len(r.items)-1] = ev
	r.criticalEvictions++
	r.signalLocked()
	return true
}

func (r *TransientEventRing) signalLocked() {
	select {
	case r.notify <- struct{}{}:
	default:
	}
}

// Pop removes and returns the oldest queued event, or (nil, false) if empty.
func (r *TransientEventRing) Pop() (*Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.items) == 0 {
		return nil, false
	}
	ev := r.items[0]
	copy(r.items, r.items[1:])
	r.items[len(r.items)-1] = nil
	r.items = r.items[:len(r.items)-1]
	return ev, true
}

// Drain atomically pops up to maxItems (or all items if maxItems <= 0) in FIFO order.
func (r *TransientEventRing) Drain(maxItems int) []*Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.items)
	if n == 0 {
		return nil
	}
	if maxItems > 0 && maxItems < n {
		n = maxItems
	}
	out := make([]*Event, n)
	copy(out, r.items[:n])
	remaining := len(r.items) - n
	if remaining > 0 {
		copy(r.items, r.items[n:])
		for i := remaining; i < len(r.items); i++ {
			r.items[i] = nil
		}
		r.items = r.items[:remaining]
		r.signalLocked()
	} else {
		for i := range r.items {
			r.items[i] = nil
		}
		r.items = r.items[:0]
	}
	return out
}

// Len returns the current number of buffered events.
func (r *TransientEventRing) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.items)
}

// Cap returns the configured maximum ring capacity.
func (r *TransientEventRing) Cap() int {
	return r.capacity
}

// Stats returns a snapshot of ring usage and eviction counters.
func (r *TransientEventRing) Stats() TransientBufferStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return TransientBufferStats{
		Len:               len(r.items),
		Cap:               r.capacity,
		Enqueued:          r.enqueued,
		DroppedDeltas:     r.droppedDeltas,
		CriticalEvictions: r.criticalEvictions,
	}
}

type transientSessionEntry struct {
	key    string
	order  []string
	byKey  map[string]Event
	lastOp uint64
}

// TransientSessionCache retains a bounded per-session ring of live non-droppable
// state frames (such as tool message.upsert and task.live) in memory so reconnects
// and resyncs can recover transient tool records without writing them to SQLite.
type TransientSessionCache struct {
	mu          sync.RWMutex
	maxSessions int
	maxPerSess  int
	seq         uint64
	sessions    map[string]*transientSessionEntry
}

// NewTransientSessionCache creates a bounded in-memory live snapshot cache.
func NewTransientSessionCache(maxSessions, maxPerSession int) *TransientSessionCache {
	if maxSessions <= 0 {
		maxSessions = DefaultTransientMaxSessions
	}
	if maxPerSession <= 0 {
		maxPerSession = DefaultTransientSessionMaxItems
	}
	return &TransientSessionCache{
		maxSessions: maxSessions,
		maxPerSess:  maxPerSession,
		sessions:    make(map[string]*transientSessionEntry),
	}
}

func transientSessionScopeKey(agentID, sessionID string) string {
	return agentID + "\x00" + sessionID
}

func transientItemDedupKey(ev Event) string {
	if ev.Data != nil {
		if id, ok := ev.Data["id"].(string); ok && id != "" {
			return ev.Type + "\x00" + id
		}
	}
	if ev.ID != "" {
		return ev.Type + "\x00" + ev.ID
	}
	return ""
}

func cloneEventForCache(ev Event) Event {
	cp := ev
	if ev.Data != nil {
		cp.Data = copyMap(ev.Data)
	}
	return cp
}

// Record stores or updates a live state frame (message.upsert / task.live) for its session.
// High-frequency droppable deltas are ignored so they never displace tool call records.
func (c *TransientSessionCache) Record(ev Event) {
	if c == nil || !IsTransientEvent(ev.Type) || IsDroppableTransientEvent(ev.Type) {
		return
	}
	if ev.Type != "message.upsert" && ev.Type != "task.live" {
		return
	}
	if ev.AgentID == "" || ev.SessionID == "" {
		return
	}
	itemKey := transientItemDedupKey(ev)
	if itemKey == "" {
		return
	}
	scopeKey := transientSessionScopeKey(ev.AgentID, ev.SessionID)
	cloned := cloneEventForCache(ev)

	c.mu.Lock()
	defer c.mu.Unlock()

	c.seq++
	entry, exists := c.sessions[scopeKey]
	if !exists {
		if len(c.sessions) >= c.maxSessions {
			var oldestKey string
			var oldestOp uint64
			for k, s := range c.sessions {
				if oldestKey == "" || s.lastOp < oldestOp {
					oldestKey = k
					oldestOp = s.lastOp
				}
			}
			if oldestKey != "" {
				delete(c.sessions, oldestKey)
			}
		}
		entry = &transientSessionEntry{
			key:   scopeKey,
			order: make([]string, 0, min(c.maxPerSess, 32)),
			byKey: make(map[string]Event, min(c.maxPerSess, 32)),
		}
		c.sessions[scopeKey] = entry
	}
	entry.lastOp = c.seq

	if _, seen := entry.byKey[itemKey]; seen {
		entry.byKey[itemKey] = cloned
		return
	}
	if len(entry.order) >= c.maxPerSess {
		evictKey := entry.order[0]
		copy(entry.order, entry.order[1:])
		entry.order[len(entry.order)-1] = itemKey
		delete(entry.byKey, evictKey)
	} else {
		entry.order = append(entry.order, itemKey)
	}
	entry.byKey[itemKey] = cloned
}

// Snapshot returns a copy of retained live frames for (agentID, sessionID) in insertion order.
func (c *TransientSessionCache) Snapshot(agentID, sessionID string) []Event {
	if c == nil || agentID == "" || sessionID == "" {
		return nil
	}
	scopeKey := transientSessionScopeKey(agentID, sessionID)
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, exists := c.sessions[scopeKey]
	if !exists || len(entry.order) == 0 {
		return nil
	}
	out := make([]Event, 0, len(entry.order))
	for _, itemKey := range entry.order {
		if ev, ok := entry.byKey[itemKey]; ok {
			out = append(out, cloneEventForCache(ev))
		}
	}
	return out
}

// ClearSession removes all cached transient frames for a deleted or reset session.
func (c *TransientSessionCache) ClearSession(agentID, sessionID string) {
	if c == nil || agentID == "" || sessionID == "" {
		return
	}
	c.mu.Lock()
	delete(c.sessions, transientSessionScopeKey(agentID, sessionID))
	c.mu.Unlock()
}
