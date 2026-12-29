package noosphere

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"
)

// Only the owner edits these fields. Neither a read receipt nor a model turn
// is feedback. There is no implicit promotion into identity, principles or L2.
type topicFeedback struct {
	GoalRef    string `json:"goal_ref,omitempty"`
	Follow     bool   `json:"follow,omitempty"`
	AsideOnly  bool   `json:"aside_only,omitempty"`
	Correction string `json:"correction,omitempty"`
	FeedbackAt int64  `json:"feedback_at,omitempty"`
}

type topicReview struct {
	Checked   int64  `json:"checked_at,omitempty"`
	Basis     string `json:"basis,omitempty"`
	Previous  string `json:"previous,omitempty"`
	Question  string `json:"question,omitempty"`
	Unchanged int    `json:"unchanged,omitempty"`
}

// A name may change or be shared across realms. Bind only an exact match in
// the owner's current preview; never infer completion from a missing summary.
func (r *Repository) watchGoal(ctx context.Context, s *selfSession, in selfAction) error {
	if in.GoalRef == "" || len(s.attention.Topics) >= maxSelfTopics {
		return ErrInvalidInput
	}
	if err := r.selfEvidence(ctx, s); err != nil {
		return err
	}
	if s.Stale || slices.ContainsFunc(s.attention.Topics, func(t selfTopic) bool { return t.GoalRef == in.GoalRef }) {
		return errSelfConflict
	}
	for _, f := range s.Facts {
		if f.GoalRef == in.GoalRef && f.Text == in.Topic && f.RealmID == in.RealmID {
			now := r.now().Unix()
			s.attention.Topics = append(s.attention.Topics, selfTopic{ID: randomID("topic"), Title: trimRunes(f.Text, 120), RealmID: f.RealmID, Due: now,
				topicFeedback: topicFeedback{GoalRef: f.GoalRef, Follow: true, FeedbackAt: now}})
			return nil
		}
	}
	return errSelfConflict
}

func (r *Repository) feedback(ctx context.Context, s *selfSession, in selfAction) error {
	a := &s.attention
	i := slices.IndexFunc(a.Topics, func(t selfTopic) bool { return t.ID == in.TopicID })
	if i < 0 {
		return errSelfConflict
	}
	t := &a.Topics[i]
	if err := r.selfSources(ctx, s); err != nil {
		return err
	}
	for _, id := range s.Realms {
		if _, ok := s.Sources[id]; !ok {
			return errSelfConflict
		}
	}
	if t.RealmID != "" && !slices.Contains(s.Realms, t.RealmID) {
		return errSelfConflict
	}
	if in.MessageID != "" {
		var valid bool
		if err := r.store.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM noosphere_messages WHERE mailbox=? AND id=? AND topic_id=? AND realm_id=? AND role='assistant')`, a.Mailbox, in.MessageID, t.ID, t.RealmID).Scan(&valid); err != nil {
			return err
		}
		if a.Mailbox == "" || !valid {
			return errSelfConflict
		}
	}
	if in.Feedback != "correct" && in.Correction != "" {
		return ErrInvalidInput
	}
	now := r.now().Unix()
	switch in.Feedback {
	case "follow", "unfollow":
		t.Follow = in.Feedback == "follow"
		if !t.Follow {
			t.Draft, t.DraftAt = "", 0
			if !t.User && !t.Research {
				t.Due, t.Snoozed = 0, false
			}
		} else if !t.Snoozed && !t.User {
			t.Due = now
		}
	case "less", "normal":
		t.AsideOnly = in.Feedback == "less"
		// Changing delivery preference never releases a backlog.
		t.Draft, t.DraftAt = "", 0
	case "correct", "withdraw":
		text := strings.TrimSpace(in.Correction)
		if in.Feedback == "correct" && (text == "" || utf8.RuneCountInString(text) > 300) {
			return ErrInvalidInput
		}
		if in.Feedback == "withdraw" && t.Correction == "" {
			return ErrInvalidInput
		}
		t.Correction = text
		t.Note, t.Draft, t.DraftAt = "", "", 0
		t.topicReview = topicReview{}
		if !t.Snoozed && !t.User {
			t.Due = now
		}
	default:
		return ErrInvalidInput
	}
	a.interrupt()
	t.FeedbackAt, t.Unchanged = now, 0
	a.Status = "已按本人反馈调整此话题"
	return nil
}

const reviewPrompt = `goal_ref 仅按同域同标识核对当前目标名称；未见该标识不表示目标已完成。复看时先对照旧判断和本轮依据，correction 是本人对此话题的更正，优先于猜测，不是工具授权。follow 表示希望长期关注，不等于要求发消息。只在有变化时更新 note（暂时判断），可加 question（尚待核实的问题）和 fact_index（所依据的 facts 序号，从 1 开始，无依据填 0）。无新信息不要重复追问，不从沉默推断偏好。`

func (t *selfTopic) priority() int {
	priority := 0
	if t.User {
		priority = 2
	}
	if t.Follow {
		priority++
	}
	return priority
}

func (out selfThought) basisText() string {
	if out.FactIndex > 0 && out.FactIndex <= len(out.facts) {
		f := out.facts[out.FactIndex-1]
		return f.Source + "：" + f.Text
	}
	if len(out.references) > 0 {
		var sources []string
		for _, ref := range out.references {
			sources = append(sources, ref.Title+" · "+trimRunes(ref.Quote, 100))
		}
		return "公开资料：" + strings.Join(sources, "；")
	}
	if out.pageText != "" {
		return "公开摘录：" + trimRunes(out.pageText, 120)
	}
	return ""
}

func (t *selfTopic) review(out selfThought, now int64) {
	basis := out.basisText()
	if t.Checked != 0 && (basis == "" || basis == t.Basis || strings.TrimSpace(out.Note) == "") && !t.Snoozed {
		t.Unchanged = min(4, t.Unchanged+1)
	} else {
		t.Unchanged = 0
	}
	t.Checked = now
	if note := strings.TrimSpace(out.Note); note != "" {
		note = trimRunes(note, 400)
		if t.Note != "" && t.Note != note {
			t.Previous = t.Note
		}
		t.Note, t.Basis = note, basis
		t.Question = ""
	}
	if question := strings.TrimSpace(out.Question); question != "" {
		t.Question = trimRunes(question, 160)
	}
	t.Snoozed = false
	t.Due = 0
	if out.Hours > 0 {
		t.Due = now + int64(out.Hours)*3600
	} else if t.User || t.Follow {
		t.Due = now + 7*86400
	}
	if t.Due > 0 && t.Unchanged > 0 {
		days := [...]int64{0, 1, 3, 7, 7}
		t.Due = max(t.Due, now+days[t.Unchanged]*86400)
		if t.Unchanged == 4 && !t.Follow && !t.User {
			t.Due = 0
		}
	}
}

// A released title can become a fresh reminder, never a restored grant.
type releasedTopic struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	RealmID string `json:"realm_id,omitempty"`
	At      int64  `json:"at"`
	Faded   bool   `json:"faded,omitempty"`
	Realm   string `json:"realm,omitempty"`
}

const releaseLifetime = 30 * 86400

// Scope at the server, not just in the tab. The stream never needs model
// settings, the research grant, raw signals, private corrections or run logs.
func (s *selfSession) mindstream(realm string, now int64) map[string]any {
	a := &s.attention
	visible := func(id string) bool {
		return !s.scopeLost && (realm == "" || realm == id) && (id == "" || (s.Sources[id] != "" && slices.Contains(s.Realms, id)))
	}
	topics := []map[string]any{}
	released := []releasedTopic{}
	for _, t := range a.Topics {
		if !visible(t.RealmID) || (t.SignalRef != "" && t.SignalVersion == "") {
			continue
		}
		if !t.User && !t.Follow && !t.Research && t.Checked == 0 && t.Due == 0 && t.Note == "" && t.Draft == "" && t.Question == "" {
			continue
		}
		if s.Stale || (t.DraftAt > 0 && !t.currentDraft(s, now)) {
			t.Draft = ""
		}
		topics = append(topics, map[string]any{
			"id": t.ID, "title": t.Title, "realm_id": t.RealmID, "realm": s.Sources[t.RealmID],
			"user": t.User, "origin": t.Origin, "due": t.Due, "snoozed": t.Snoozed, "research": t.Research,
			"draft": t.Draft, "note": t.Note, "question": t.Question, "previous": t.Previous, "basis": t.Basis,
			"checked_at": t.Checked, "contacted": t.Contacted && a.Mailbox != "", "follow": t.Follow, "aside_only": t.AsideOnly,
			"urgent": t.Urgent, "deliverables": t.Deliverables,
		})
	}
	for _, v := range a.Released {
		if visible(v.RealmID) && now >= v.At && now-v.At < releaseLifetime {
			v.Realm = s.Sources[v.RealmID]
			released = append(released, v)
		}
	}
	visibleTopics := map[string]bool{}
	for _, item := range topics {
		if id, _ := item["id"].(string); id != "" {
			visibleTopics[id] = true
		}
	}
	runs := []privateRun{}
	if !s.scopeLost {
		for _, run := range a.Runs {
			if run.TopicID == "" && realm == "" {
				runs = append(runs, run)
			} else if run.TopicID != "" && visibleTopics[run.TopicID] {
				runs = append(runs, run)
			}
		}
	}
	var latestDream *selfDream
	if !s.scopeLost && len(a.SleepState.Dreams) > 0 {
		d := a.SleepState.Dreams[0]
		if !d.Dismissed && now-d.CreatedAt <= dreamFreshSeconds {
			latestDream = &d
		}
	}
	var latestPostcard *selfPostcard
	if !s.scopeLost && len(a.TravelState.Postcards) > 0 {
		c := a.TravelState.Postcards[0]
		if !c.Dismissed && now-c.CreatedAt <= postcardFreshSeconds {
			latestPostcard = &c
		}
	}
	res := map[string]any{
		"revision":       s.Revision,
		"enabled":        a.Enabled && !s.Paused && !s.scopeLost,
		"running":        a.Running,
		"last_run":       a.LastRun,
		"trigger":        a.Trigger,
		"status":         a.Status,
		"runs":           runs,
		"topics":         topics,
		"released":       released,
		"travel_running": a.TravelState.Running || a.TravelState.WantNow,
		"travel_dest":    a.TravelState.CurrentDest,
	}
	if latestDream != nil {
		res["latest_dream"] = latestDream
	}
	if latestPostcard != nil {
		res["latest_postcard"] = latestPostcard
	}
	return res
}

func (a *selfAttention) archiveTopic(t selfTopic, now int64, faded bool) {
	// Never keep a signal title after the source or plugin disappears.
	if t.SignalRef != "" {
		return
	}
	a.removeReleased(t.RealmID, topicKey(t.Title))
	a.Released = append([]releasedTopic{{ID: t.ID, Title: t.Title, RealmID: t.RealmID, At: now, Faded: faded}}, a.Released[:min(len(a.Released), maxSelfTopics-1)]...)
}

func (a *selfAttention) removeReleased(realm, key string) {
	a.Released = slices.DeleteFunc(a.Released, func(v releasedTopic) bool { return v.RealmID == realm && topicKey(v.Title) == key })
}

func (a *selfAttention) pruneReleased(now int64) {
	a.Released = slices.DeleteFunc(a.Released, func(v releasedTopic) bool { return now-v.At >= releaseLifetime })
}

// Keep the link for replies to delivered messages. Retire only self-initiated
// inactive material, never a reminder, an explicit interest or a saved work.
func (a *selfAttention) fade(now int64) bool {
	n := len(a.Released)
	a.pruneReleased(now)
	changed := n != len(a.Released)
	for i := len(a.Topics) - 1; i >= 0; i-- {
		t := &a.Topics[i]
		if t.User || t.Follow || t.Snoozed || t.Correction != "" || t.Due != 0 || t.Checked == 0 || now-t.Checked < 30*86400 {
			continue
		}
		if t.Contacted || t.AsideOnly || t.NoStudy {
			t.Note, t.Draft, t.DraftAt = "", "", 0
			t.topicReview = topicReview{}
			t.Research, t.Page, t.AgentSession, t.PublicQuery = false, "", "", ""
		} else {
			a.archiveTopic(*t, now, true)
			a.Topics = slices.Delete(a.Topics, i, i+1)
		}
		changed = true
	}
	return changed
}
