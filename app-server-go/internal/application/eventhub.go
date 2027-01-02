package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/notifications"
	"astrorder.dev/app-server/internal/store"
)

const (
	defaultWSKeepaliveInterval = 25 * time.Second
	defaultWSPingTimeout       = 10 * time.Second
	defaultSubscriberQueueSize = 2048
)

type subscriberEntry struct {
	mu sync.Mutex
}

// EventHub manages durable event storage through store.Store and live dispatch
// to subscribed browser WebSockets.
type EventHub struct {
	store               *store.Store
	publishMu           sync.Mutex
	mu                  sync.RWMutex
	subscribers         map[chan *store.Event]*subscriberEntry
	publishedThrough    int64
	sessionCleanup      func(context.Context, string, string)
	wsKeepaliveInterval time.Duration
	wsPingTimeout       time.Duration
}

// NewEventHub creates an EventHub attached to the given durable store.
func NewEventHub(st *store.Store) *EventHub {
	hub := &EventHub{
		store:               st,
		subscribers:         make(map[chan *store.Event]*subscriberEntry),
		wsKeepaliveInterval: defaultWSKeepaliveInterval,
		wsPingTimeout:       defaultWSPingTimeout,
	}
	if st != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if latest, err := st.LatestCursor(ctx); err == nil && latest > 0 {
			hub.publishedThrough = latest
		}
		cancel()
	}
	return hub
}

// SetWSKeepalive configures periodic WebSocket keepalive & RFC 6455 ping timing.
// Passing interval <= 0 disables periodic keepalive (primarily for tests).
func (h *EventHub) SetWSKeepalive(interval, pingTimeout time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if interval <= 0 {
		h.wsKeepaliveInterval = -1
	} else {
		h.wsKeepaliveInterval = interval
	}
	if pingTimeout > 0 {
		h.wsPingTimeout = pingTimeout
	}
}

func (h *EventHub) wsKeepaliveSettings() (interval, pingTimeout time.Duration) {
	h.mu.RLock()
	interval = h.wsKeepaliveInterval
	pingTimeout = h.wsPingTimeout
	h.mu.RUnlock()
	if interval == 0 {
		interval = defaultWSKeepaliveInterval
	}
	if pingTimeout <= 0 {
		pingTimeout = defaultWSPingTimeout
	}
	return interval, pingTimeout
}

// SetSessionCleanup connects resource release to committed session deletions.
func (h *EventHub) SetSessionCleanup(cleanup func(context.Context, string, string)) {
	h.publishMu.Lock()
	defer h.publishMu.Unlock()
	h.sessionCleanup = cleanup
}

// PublishCommitted broadcasts already-persisted events directly without re-inserting them into store.
func (h *EventHub) PublishCommitted(events []store.Event) {
	if len(events) == 0 {
		return
	}
	allTransient := true
	for i := range events {
		if events[i].Cursor > 0 || !store.IsTransientEvent(events[i].Type) {
			allTransient = false
			break
		}
	}
	if allTransient {
		for i := range events {
			h.broadcast(&events[i])
		}
		return
	}
	h.publishMu.Lock()
	defer h.publishMu.Unlock()
	h.broadcastCommitted(events)
}

// Publish stores the event in the durable store and broadcasts it to live subscribers.
func (h *EventHub) Publish(ctx context.Context, eventType string, data map[string]any) error {
	id := randomID()
	var agentID, sessionID string
	if data != nil {
		if aid, ok := data["agent_id"].(string); ok {
			agentID = aid
		}
		if sid, ok := data["session_id"].(string); ok {
			sessionID = sid
		}
	}

	ev := store.Event{
		ID:        id,
		Type:      eventType,
		AgentID:   agentID,
		SessionID: sessionID,
		Data:      data,
	}

	if store.IsTransientEvent(eventType) {
		if h.store != nil {
			notices, err := notifications.Events(ctx, h.store.DB(), []store.Event{ev})
			if err != nil {
				return fmt.Errorf("create notification: %w", err)
			}
			if len(notices) == 0 {
				h.broadcast(&ev)
				return nil
			}
			h.publishMu.Lock()
			defer h.publishMu.Unlock()
			persisted, err := h.store.AppendEvents(ctx, notices)
			if err != nil {
				return fmt.Errorf("append event: %w", err)
			}
			h.broadcastCommitted(append(persisted, ev))
			return nil
		}
		h.broadcast(&ev)
		return nil
	}

	h.publishMu.Lock()
	defer h.publishMu.Unlock()

	events := []store.Event{ev}
	if h.store != nil {
		notices, err := notifications.Events(ctx, h.store.DB(), events)
		if err != nil {
			return fmt.Errorf("create notification: %w", err)
		}
		events, err = h.store.AppendEvents(ctx, append(events, notices...))
		if err != nil {
			return fmt.Errorf("append event: %w", err)
		}
	}
	h.broadcastCommitted(events)
	return nil
}

// Commits from independent writers can arrive here in a different order.
// Read the durable cursor interval so an earlier event cannot be skipped by
// a browser that has already observed the later cursor.
func (h *EventHub) broadcastCommitted(events []store.Event) {
	transient := make([]store.Event, 0)
	hasDurable := false
	for _, event := range events {
		if event.Cursor == 0 && store.IsTransientEvent(event.Type) {
			transient = append(transient, event)
		} else {
			hasDurable = true
		}
	}
	if !hasDurable {
		for i := range transient {
			h.broadcast(&transient[i])
		}
		return
	}
	if h.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resync, durable, err := h.store.ReplayEvents(ctx, h.publishedThrough)
		if err != nil || resync {
			latest, latestErr := h.store.LatestCursor(ctx)
			if latestErr == nil {
				h.publishedThrough = latest
			}
			h.broadcast(&store.Event{Cursor: latest, Type: "resync_required", Data: map[string]any{"reason": "event_cursor_gap"}})
			for i := range transient {
				h.broadcast(&transient[i])
			}
			return
		}
		events = durable
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].Cursor < events[j].Cursor })
	for i := range events {
		if events[i].Cursor > 0 && events[i].Cursor <= h.publishedThrough {
			continue
		}
		if events[i].Type == "session.delete" && h.sessionCleanup != nil {
			aid, sid := events[i].AgentID, events[i].SessionID
			if aid == "" {
				aid, _ = events[i].Data["agent_id"].(string)
			}
			if sid == "" {
				sid, _ = events[i].Data["id"].(string)
			}
			if aid != "" && sid != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				h.sessionCleanup(ctx, aid, sid)
				cancel()
			}
		}
		h.broadcast(&events[i])
		if events[i].Cursor > h.publishedThrough {
			h.publishedThrough = events[i].Cursor
		}
	}
	if h.store != nil {
		for i := range transient {
			h.broadcast(&transient[i])
		}
	}
}

func eventWire(event store.Event) map[string]any {
	var agent, session any
	if event.AgentID != "" {
		agent = event.AgentID
	}
	if event.SessionID != "" {
		session = event.SessionID
	}
	return map[string]any{"id": event.ID, "cursor": event.Cursor, "type": event.Type,
		"agent_id": agent, "session_id": session, "data": event.Data}
}

type eventPriority int

const (
	priorityLow eventPriority = iota
	priorityDelta
	priorityProtected
)

func classifyEventPriority(ev *store.Event) eventPriority {
	if ev == nil {
		return priorityLow
	}
	if ev.Cursor > 0 || !store.IsTransientEvent(ev.Type) {
		return priorityProtected
	}
	switch ev.Type {
	case "message.upsert":
		return priorityProtected
	case "message.delta":
		return priorityDelta
	case "codex.notification", "hermes.stream", "hermes.notification", "grok.notification",
		"task.live", "concierge.progress", "concierge.avatar_display":
		return priorityLow
	default:
		return priorityProtected
	}
}

func deltaCoalesceKey(ev *store.Event) (string, bool) {
	if ev == nil || ev.Type != "message.delta" || ev.Data == nil {
		return "", false
	}
	id, _ := ev.Data["id"].(string)
	if id == "" {
		return "", false
	}
	role, _ := ev.Data["role"].(string)
	kind, _ := ev.Data["kind"].(string)
	return ev.AgentID + "\x00" + ev.SessionID + "\x00" + id + "\x00" + role + "\x00" + kind, true
}

func coalesceDeltaEvents(prev, next *store.Event) *store.Event {
	mergedData := make(map[string]any, len(prev.Data)+len(next.Data))
	for k, v := range prev.Data {
		mergedData[k] = v
	}
	for k, v := range next.Data {
		switch k {
		case "text", "thinking", "reasoning":
			prevStr, _ := prev.Data[k].(string)
			nextStr, _ := v.(string)
			mergedData[k] = prevStr + nextStr
		default:
			if v != nil {
				mergedData[k] = v
			}
		}
	}
	return &store.Event{
		ID:        next.ID,
		Cursor:    next.Cursor,
		Type:      next.Type,
		AgentID:   next.AgentID,
		SessionID: next.SessionID,
		Data:      mergedData,
	}
}

func (sub *subscriberEntry) enqueue(ch chan *store.Event, ev *store.Event) {
	sub.mu.Lock()
	defer sub.mu.Unlock()

	select {
	case ch <- ev:
		return
	default:
	}

	// Queue is full: shed low-priority raw protocol mirrors first in O(1).
	if classifyEventPriority(ev) == priorityLow {
		return
	}

	// Drain current buffer to shed low-priority mirror frames and coalesce
	// consecutive message.delta chunks without dropping message.upsert transitions
	// or durable events.
	capacity := cap(ch)
	drained := make([]*store.Event, 0, capacity+1)
	for {
		select {
		case existing := <-ch:
			drained = append(drained, existing)
		default:
			goto DRAINED
		}
	}
DRAINED:
	drained = append(drained, ev)

	kept := make([]*store.Event, 0, len(drained))
	var lastDeltaKey string
	for _, item := range drained {
		prio := classifyEventPriority(item)
		if prio == priorityLow {
			continue
		}
		if prio == priorityDelta {
			if key, ok := deltaCoalesceKey(item); ok && lastDeltaKey == key && len(kept) > 0 {
				kept[len(kept)-1] = coalesceDeltaEvents(kept[len(kept)-1], item)
				continue
			} else if ok {
				lastDeltaKey = key
			} else {
				lastDeltaKey = ""
			}
		} else {
			lastDeltaKey = ""
		}
		kept = append(kept, item)
	}

	// If still over capacity, shed oldest message.delta chunks while keeping all
	// message.upsert and durable events intact.
	if len(kept) > capacity {
		excess := len(kept) - capacity
		trimmed := make([]*store.Event, 0, len(kept))
		for _, item := range kept {
			if excess > 0 && classifyEventPriority(item) == priorityDelta {
				excess--
				continue
			}
			trimmed = append(trimmed, item)
		}
		kept = trimmed
	}

	// Only if the queue is still completely full of protected/durable events,
	// emit resync_required(live_queue_overflow) and preserve latest message.upsert
	// snapshots per message ID so active tool cards are not lost.
	if len(kept) > capacity {
		maxCursor := ev.Cursor
		latestUpserts := make(map[string]*store.Event)
		upsertOrder := make([]string, 0)
		for _, item := range kept {
			if item.Cursor > maxCursor {
				maxCursor = item.Cursor
			}
			if item.Type == "message.upsert" && item.Data != nil {
				if msgID, _ := item.Data["id"].(string); msgID != "" {
					ukey := item.AgentID + "\x00" + item.SessionID + "\x00" + msgID
					if _, exists := latestUpserts[ukey]; !exists {
						upsertOrder = append(upsertOrder, ukey)
					}
					latestUpserts[ukey] = item
				}
			}
		}
		resync := &store.Event{
			ID:     fmt.Sprintf("resync-live-%d", maxCursor),
			Cursor: maxCursor,
			Type:   "resync_required",
			Data:   map[string]any{"reason": "live_queue_overflow"},
		}
		kept = kept[:0]
		kept = append(kept, resync)
		maxPreserved := capacity - 1
		if maxPreserved > 0 && len(upsertOrder) > 0 {
			start := 0
			if len(upsertOrder) > maxPreserved {
				start = len(upsertOrder) - maxPreserved
			}
			for _, ukey := range upsertOrder[start:] {
				kept = append(kept, latestUpserts[ukey])
			}
		}
	}

	for _, item := range kept {
		select {
		case ch <- item:
		default:
			return
		}
	}
}

func (h *EventHub) broadcast(ev *store.Event) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch, entry := range h.subscribers {
		entry.enqueue(ch, ev)
	}
}

// Subscribe returns a live stream of committed events for in-process domain
// observers (such as turn checkpoint capture) along with an unsubscribe hook.
func (h *EventHub) Subscribe() (<-chan *store.Event, func()) {
	return h.subscribe()
}

func (h *EventHub) subscribe() (chan *store.Event, func()) {
	return h.subscribeWithCapacity(defaultSubscriberQueueSize)
}

func (h *EventHub) subscribeWithCapacity(capacity int) (chan *store.Event, func()) {
	if capacity <= 0 {
		capacity = defaultSubscriberQueueSize
	}
	ch := make(chan *store.Event, capacity)
	entry := &subscriberEntry{}
	h.mu.Lock()
	h.subscribers[ch] = entry
	h.mu.Unlock()

	unsubscribe := func() {
		h.mu.Lock()
		delete(h.subscribers, ch)
		h.mu.Unlock()
		close(ch)
	}
	return ch, unsubscribe
}

// ServeWebSocket serves the /ws/v1/events subscription endpoint matching Python contract.
func (h *EventHub) ServeWebSocket(response http.ResponseWriter, request *http.Request, authorizer *auth.Authenticator) {
	if authorizer != nil {
		if failure := authorizer.AuthorizeBrowserWebSocket(request); failure != nil {
			http.Error(response, failure.Detail, failure.Status)
			return
		}
	}

	rawAfter := request.URL.Query().Get("after")
	after := int64(0)
	if rawAfter != "" {
		parsed, err := strconv.ParseInt(rawAfter, 10, 64)
		if err != nil || parsed < 0 {
			http.Error(response, "Invalid cursor", http.StatusBadRequest)
			return
		}
		after = parsed
	}

	conn, err := websocket.Accept(response, request, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()

	ctx := request.Context()
	lastCursor := after

	replayDurable := func() bool {
		if h.store == nil {
			return true
		}
		resync, replay, err := h.store.ReplayEvents(ctx, lastCursor)
		if err != nil {
			_ = conn.Close(websocket.StatusInternalError, "Replay failed")
			return false
		}
		if resync {
			latest, err := h.store.LatestCursor(ctx)
			if err != nil {
				_ = conn.Close(websocket.StatusInternalError, "Latest cursor failed")
				return false
			}
			resyncMsg := map[string]any{
				"id":         fmt.Sprintf("resync-%d", latest),
				"cursor":     latest,
				"type":       "resync_required",
				"agent_id":   nil,
				"session_id": nil,
				"data":       map[string]any{"reason": "cursor_out_of_range"},
			}
			raw, _ := json.Marshal(resyncMsg)
			writeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err = conn.Write(writeCtx, websocket.MessageText, raw)
			cancel()
			if err != nil {
				return false
			}
			lastCursor = latest
			return true
		}
		for _, event := range replay {
			raw, err := json.Marshal(eventWire(event))
			if err == nil {
				writeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				err = conn.Write(writeCtx, websocket.MessageText, raw)
				cancel()
				if err != nil {
					return false
				}
				if event.Cursor > lastCursor {
					lastCursor = event.Cursor
				}
			}
		}
		return true
	}

	// Drain initial historical replay BEFORE registering as a live subscriber so
	// slow/mobile WebSocket connections do not overflow their live buffer while
	// catching up on historical durable events, then subscribe and close any small gap.
	if h.store != nil {
		if !replayDurable() {
			return
		}
	}

	ch, unsub := h.subscribe()
	defer unsub()

	if h.store != nil {
		if !replayDurable() {
			return
		}
	}

	wsCtx, wsCancel := context.WithCancel(ctx)
	defer wsCancel()

	readErrCh := make(chan error, 1)
	pongCh := make(chan struct{}, 1)
	go func() {
		for {
			mt, raw, err := conn.Read(wsCtx)
			if err != nil {
				readErrCh <- err
				return
			}
			if mt == websocket.MessageText && isWSClientPingFrame(raw) {
				select {
				case pongCh <- struct{}{}:
				default:
				}
			}
		}
	}()

	keepaliveInterval, pingTimeout := h.wsKeepaliveSettings()
	var keepaliveTicker *time.Ticker
	var keepaliveCh <-chan time.Time
	if keepaliveInterval > 0 {
		keepaliveTicker = time.NewTicker(keepaliveInterval)
		defer keepaliveTicker.Stop()
		keepaliveCh = keepaliveTicker.C
	}

	for {
		select {
		case <-wsCtx.Done():
			return
		case <-readErrCh:
			return
		case <-pongCh:
			pongRaw := fmt.Sprintf(`{"type":"pong","ts":%d}`, time.Now().UnixMilli())
			writeCtx, cancel := context.WithTimeout(wsCtx, pingTimeout)
			err := conn.Write(writeCtx, websocket.MessageText, []byte(pongRaw))
			cancel()
			if err != nil {
				return
			}
		case <-keepaliveCh:
			// Emit an application-level keepalive frame so browser WASM clients can
			// observe liveness (JS WebSocket API hides RFC 6455 control pings), and
			// also send an RFC 6455 Ping so reverse proxies stay warm and dead TCP
			// peers are evicted promptly.
			kaRaw := fmt.Sprintf(`{"type":"keepalive","ts":%d}`, time.Now().UnixMilli())
			writeCtx, cancel := context.WithTimeout(wsCtx, pingTimeout)
			err := conn.Write(writeCtx, websocket.MessageText, []byte(kaRaw))
			cancel()
			if err != nil {
				return
			}
			pingCtx, pCancel := context.WithTimeout(wsCtx, pingTimeout)
			err = conn.Ping(pingCtx)
			pCancel()
			if err != nil {
				return
			}
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.Cursor <= lastCursor && ev.Type != "resync_required" && !store.IsTransientEvent(ev.Type) {
				continue
			}
			raw, err := json.Marshal(eventWire(*ev))
			if err != nil {
				continue
			}
			writeCtx, cancel := context.WithTimeout(wsCtx, 30*time.Second)
			err = conn.Write(writeCtx, websocket.MessageText, raw)
			cancel()
			if err != nil {
				return
			}
			if ev.Cursor > lastCursor {
				lastCursor = ev.Cursor
			}
		}
	}
}

func isWSClientPingFrame(raw []byte) bool {
	if len(raw) == 0 || len(raw) > 512 {
		return false
	}
	var frame struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &frame) != nil {
		return false
	}
	return frame.Type == "ping" || frame.Type == "keepalive"
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
