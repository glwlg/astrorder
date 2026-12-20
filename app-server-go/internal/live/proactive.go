package live

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/concierge"
	"astrorder.dev/app-server/internal/store"
)

// EventSubscriber streams committed Astrorder EventHub events (satisfied by *application.EventHub).
type EventSubscriber interface {
	Subscribe() (<-chan *store.Event, func())
}

// ProactiveUpdate represents an asynchronous Astrorder completion or approval alert
// pushed to an active Gemini Live session.
type ProactiveUpdate struct {
	ID              string `json:"id"`
	Kind            string `json:"kind"` // "job_completed" | "steward_reply" | "approval_needed"
	Title           string `json:"title"`
	Summary         string `json:"summary"`
	SpokenText      string `json:"spoken_text"`
	SessionKey      string `json:"session_key,omitempty"`
	JobID           string `json:"job_id,omitempty"`
	DecisionID      string `json:"decision_id,omitempty"`
	RealmName       string `json:"realm_name,omitempty"`
	CreatedAt       string `json:"created_at"`
	InjectedToModel bool   `json:"injected_to_model"`
}

// liveSessionTracker tracks what a live voice session has already seen, which background jobs
// it dispatched, and which asynchronous completion/approval updates should be announced.
type liveSessionTracker struct {
	mu                 sync.Mutex
	startedAt          time.Time
	seenBriefingIDs    map[string]bool
	seenDecisionIDs    map[string]bool
	lastReplyID        string
	stewardWasBusy     bool
	trackedSessionKeys map[string]bool
	trackedJobIDs      map[string]bool
	unread             []ProactiveUpdate
	history            []ProactiveUpdate
}

func newLiveSessionTracker(now time.Time) *liveSessionTracker {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return &liveSessionTracker{
		startedAt:          now,
		seenBriefingIDs:    make(map[string]bool),
		seenDecisionIDs:    make(map[string]bool),
		trackedSessionKeys: make(map[string]bool),
		trackedJobIDs:      make(map[string]bool),
	}
}

// Seed captures the initial Concierge snapshot when a live WS opens so pre-existing
// briefings, replies, and approvals are never re-announced as new.
func (t *liveSessionTracker) Seed(snap concierge.LiveState) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range snap.Briefings {
		if b.ID != "" {
			t.seenBriefingIDs[b.ID] = true
		}
	}
	for _, d := range snap.PendingDecisions {
		if d.ID != "" {
			t.seenDecisionIDs[d.ID] = true
		}
	}
	if snap.LastReply != nil && snap.LastReply.ID != "" {
		t.lastReplyID = snap.LastReply.ID
	}
	t.stewardWasBusy = snap.StewardBusy
}

// RecordDelegation records newly dispatched background jobs or a bound Steward turn triggered
// from this live voice session so its synchronous ack is not mistaken for an async completion.
func (t *liveSessionTracker) RecordDelegation(res concierge.UtteranceResponse) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, j := range res.DispatchedJobs {
		if j.ID != "" {
			t.trackedJobIDs[j.ID] = true
		}
		if j.SessionKey != "" {
			t.trackedSessionKeys[j.SessionKey] = true
		}
	}
	if res.State.LastReply != nil && res.State.LastReply.ID != "" {
		t.lastReplyID = res.State.LastReply.ID
	}
	if res.State.StewardBusy {
		t.stewardWasBusy = true
	}
}

// TrackSessionKey marks a session key sent via send_to_session as belonging to this live session.
func (t *liveSessionTracker) TrackSessionKey(sessionKey string) {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return
	}
	t.mu.Lock()
	t.trackedSessionKeys[key] = true
	t.mu.Unlock()
}

// DiffState inspects an incoming concierge.LiveState snapshot and returns any newly completed
// background jobs, finished bound Steward replies, or newly arrived approvals.
func (t *liveSessionTracker) DiffState(next concierge.LiveState) []ProactiveUpdate {
	t.mu.Lock()
	defer t.mu.Unlock()

	var out []ProactiveUpdate
	nowStr := time.Now().UTC().Format(time.RFC3339)

	// 1. New completion briefings (from Concierge WatchCompletion or proactive battle briefings).
	for i := len(next.Briefings) - 1; i >= 0; i-- {
		b := next.Briefings[i]
		if b.ID == "" || t.seenBriefingIDs[b.ID] {
			continue
		}
		t.seenBriefingIDs[b.ID] = true
		if b.Dismissed {
			continue
		}
		// Only announce completions (or notifications matching sessions/jobs we dispatched).
		isTracked := (b.JobID != "" && t.trackedJobIDs[b.JobID]) || (b.SessionKey != "" && t.trackedSessionKeys[b.SessionKey])
		if b.Kind != "completion" && !isTracked {
			continue
		}
		title := firstNonEmptyLive(b.Title, "后台任务")
		summary := firstNonEmptyLive(b.Summary, b.SpokenText, "任务已完成")
		spoken := firstNonEmptyLive(b.SpokenText, fmt.Sprintf("后台任务「%s」已完成。%s", trimRunesLive(title, 20), trimRunesLive(summary, 64)))
		out = append(out, ProactiveUpdate{
			ID:         b.ID,
			Kind:       "job_completed",
			Title:      trimRunesLive(title, 40),
			Summary:    trimRunesLive(summary, 220),
			SpokenText: trimRunesLive(spoken, 120),
			SessionKey: b.SessionKey,
			JobID:      b.JobID,
			RealmName:  b.RealmName,
			CreatedAt:  firstNonEmptyLive(b.CreatedAt, nowStr),
		})
	}

	// 2. Bound persistent Steward turn completed (steward_busy transitions true -> false with a fresh reply).
	if next.StewardBusy {
		t.stewardWasBusy = true
	} else if t.stewardWasBusy {
		t.stewardWasBusy = false
		if next.LastReply != nil && next.LastReply.ID != "" && next.LastReply.ID != t.lastReplyID {
			t.lastReplyID = next.LastReply.ID
			replyText := strings.TrimSpace(next.LastReply.Text)
			if replyText != "" {
				out = append(out, ProactiveUpdate{
					ID:         "steward_" + next.LastReply.ID,
					Kind:       "steward_reply",
					Title:      "识海助手执行完成",
					Summary:    trimRunesLive(replyText, 240),
					SpokenText: fmt.Sprintf("后台识海助手回复：%s", trimRunesLive(replyText, 110)),
					RealmName:  next.LastRoutedRealmName,
					CreatedAt:  firstNonEmptyLive(next.LastReply.CreatedAt, nowStr),
				})
			}
		}
	}
	if next.LastReply != nil && next.LastReply.ID != "" {
		t.lastReplyID = next.LastReply.ID
	}

	// 3. Newly arrived pending approvals / L3 decisions needing user confirmation.
	for _, d := range next.PendingDecisions {
		if d.ID == "" || t.seenDecisionIDs[d.ID] {
			continue
		}
		t.seenDecisionIDs[d.ID] = true
		title := firstNonEmptyLive(d.Title, "待审批操作")
		summary := firstNonEmptyLive(d.Summary, title)
		spoken := fmt.Sprintf("有一项新审批等你确认：%s", trimRunesLive(title, 36))
		out = append(out, ProactiveUpdate{
			ID:         "dec_" + d.ID,
			Kind:       "approval_needed",
			Title:      trimRunesLive(title, 44),
			Summary:    trimRunesLive(summary, 200),
			SpokenText: trimRunesLive(spoken, 110),
			SessionKey: d.SessionKey,
			DecisionID: d.ID,
			RealmName:  d.RealmName,
			CreatedAt:  firstNonEmptyLive(d.CreatedAt, nowStr),
		})
	}

	if len(out) > 0 {
		t.unread = append(t.unread, out...)
		if len(t.unread) > 12 {
			t.unread = t.unread[len(t.unread)-12:]
		}
		t.history = append(t.history, out...)
		if len(t.history) > 20 {
			t.history = t.history[len(t.history)-20:]
		}
	}

	return out
}

// ConsumeUnread drains any unread proactive updates so they can be piggybacked onto the
// next tool response returned to Gemini Live (giving even full-duplex models full awareness).
func (t *liveSessionTracker) ConsumeUnread() []ProactiveUpdate {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.unread) == 0 {
		return nil
	}
	cp := make([]ProactiveUpdate, len(t.unread))
	copy(cp, t.unread)
	t.unread = nil
	return cp
}

// RecentUpdates returns a non-destructive copy of recent proactive updates from this live session.
func (t *liveSessionTracker) RecentUpdates() []ProactiveUpdate {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.history) == 0 {
		return nil
	}
	cp := make([]ProactiveUpdate, len(t.history))
	copy(cp, t.history)
	return cp
}

func firstNonEmptyLive(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func trimRunesLive(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || s == "" {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}
