package noosphere

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/store"
)

// Local Go runtime only. The chamber generation identifies the private session.
// Never create a catalog session, spawn a CLI or pass an ambient tool registry.
type privateRun struct {
	Session    string `json:"session,omitempty"`
	ID         string `json:"id"`
	Generation int    `json:"generation"`
	TopicID    string `json:"topic_id,omitempty"`
	Trigger    string `json:"trigger,omitempty"`
	Started    int64  `json:"started_at"`
	Finished   int64  `json:"finished_at,omitempty"`
	Requests   int    `json:"requests"`
	Tool       string `json:"tool,omitempty"`
	State      string `json:"state"`
	Summary    string `json:"summary,omitempty"`
	BookID     string `json:"book_id,omitempty"`
}

type privateCall struct {
	Name    string `json:"name"`
	Program string `json:"program,omitempty"`
	Input   string `json:"input,omitempty"`
}

var errPrivateTool = errors.New("私人 Agent 工具未授权或参数无效")

func (a *selfAttention) activeRun() *privateRun {
	if len(a.Runs) > 0 && a.Runs[0].State == "running" && a.Runs[0].Session != "" {
		return &a.Runs[0]
	}
	return nil
}

func (a *selfAttention) endRun(state string) {
	if len(a.Runs) > 0 && a.Runs[0].State == "running" {
		a.Runs[0].State = state
	}
}

func (a *selfAttention) finishRun(state string, finished int64, summary, bookID, topicID string) {
	if len(a.Runs) == 0 {
		return
	}
	run := &a.Runs[0]
	if run.State != "running" && run.State != state {
		return
	}
	run.State = state
	if finished > 0 {
		run.Finished = finished
	}
	if s := trimRunes(strings.TrimSpace(summary), 160); s != "" {
		run.Summary = s
	}
	if strings.TrimSpace(bookID) != "" {
		run.BookID = strings.TrimSpace(bookID)
	}
	if run.TopicID == "" && strings.TrimSpace(topicID) != "" {
		run.TopicID = strings.TrimSpace(topicID)
	}
}

// selfMu serializes all chamber turns. Register before reserving, so a
// controller can stop the exact turn it saw start without awaiting HTTP.
func (h *Handler) startSelfTurn(ctx context.Context, s *selfSession, idx int) (context.Context, context.CancelFunc) {
	a := &s.attention
	recorded := false
	if idx >= 0 {
		t := &a.Topics[idx]
		if t.AgentSession == "" && a.Study && a.Limit >= 2 && t.Research && !t.NoStudy && t.Page == "" && t.PublicQuery == "" && t.SignalRef == "" {
			t.AgentSession = rand.Text()
		}
		if t.AgentSession != "" {
			run := privateRun{Session: t.AgentSession, ID: rand.Text(), Generation: s.Generation, TopicID: t.ID, Trigger: a.Trigger, Started: a.LastRun, Requests: 1, State: "running"}
			if t.PublicQuery != "" {
				run.Tool = "search"
			}
			a.Runs = append([]privateRun{run}, a.Runs[:min(len(a.Runs), 11)]...)
			recorded = true
		}
	}
	if !recorded && a.isNativeAgent() && a.Running {
		tid := ""
		if idx >= 0 && idx < len(a.Topics) {
			tid = a.Topics[idx].ID
		}
		run := privateRun{ID: rand.Text(), Generation: s.Generation, TopicID: tid, Trigger: a.Trigger, Started: a.LastRun, Requests: 1, State: "running"}
		a.Runs = append([]privateRun{run}, a.Runs[:min(len(a.Runs), 11)]...)
	}
	timeout := selfTurnTimeout
	if strings.TrimSpace(a.AgentID) != "" {
		timeout = selfNativeTurnTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	h.bgMu.Lock()
	h.turnBase, h.turnCancel = s.Revision, cancel
	h.bgMu.Unlock()
	return ctx, func() {
		cancel()
		h.bgMu.Lock()
		h.turnBase, h.turnCancel = 0, nil
		h.bgMu.Unlock()
	}
}

func (h *Handler) changePrivateAgent(ctx context.Context, s *selfSession, in selfAction) error {
	a := &s.attention
	i := slices.IndexFunc(a.Topics, func(t selfTopic) bool { return t.ID == in.TopicID })
	if i < 0 {
		return ErrInvalidInput
	}
	t := &a.Topics[i]
	if t.PublicQuery != "" {
		return ErrInvalidInput
	}
	if in.Action == "stop_agent" {
		if t.AgentSession == "" || t.AgentSession != in.AgentSession {
			return errSelfConflict
		}
		if a.Running {
			if run := a.activeRun(); run == nil || run.Session != t.AgentSession || run.TopicID != t.ID {
				return errSelfConflict
			}
			a.interrupt()
		}
		t.AgentSession = ""
		return nil
	}
	if !a.Enabled || !a.Study || a.activeRun() != nil || s.Paused || !t.Research || t.NoStudy || t.Page != "" || t.SignalRef != "" || a.Limit < 2 {
		return ErrInvalidInput
	}
	if err := h.repo.selfEvidence(ctx, s); err != nil {
		return err
	}
	if _, ok := h.repo.selfModel(ctx, s); !ok || s.scopeLost || s.modelKey != a.Binding || !h.isPluginEnabled(ctx) || (t.RealmID != "" && !slices.Contains(s.Realms, t.RealmID)) {
		return errSelfConflict
	}
	if h.repo.ensureSelfWorkspace() != nil {
		return errStudyFile
	}
	if t.AgentSession == "" {
		t.AgentSession = rand.Text()
	}
	t.Draft, t.DraftAt = "", 0
	if !t.Snoozed {
		t.Due = h.repo.now().Unix()
	}
	return nil
}

// After network I/O, check the persisted reservation before touching the shelf
// or submitting another request. Never trust a model-supplied scope or run ID.
func (h *Handler) checkPrivateRun(ctx context.Context, s *selfSession, idx int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := h.repo.loadSelf(ctx)
	if err != nil {
		return err
	}
	a := &current.attention
	run := a.activeRun()
	original := s.attention.activeRun()
	if run == nil || original == nil || *run != *original || run.Generation != current.Generation || current.Generation != s.Generation || current.Revision != s.Revision || current.attentionRaw != s.attentionRaw {
		return errSelfConflict
	}
	if !a.Running || !a.Enabled || !a.Study || current.Paused || idx < 0 || idx >= len(a.Topics) || !h.isPluginEnabled(ctx) {
		return errSelfConflict
	}
	t := a.Topics[idx]
	if idx >= len(s.attention.Topics) || t.PublicQuery != s.attention.Topics[idx].PublicQuery || t.ID != s.attention.Topics[idx].ID {
		return errSelfConflict
	}
	if run.TopicID != t.ID || run.Session == "" || run.Session != t.AgentSession || !t.Research || t.NoStudy || t.Page != "" || t.SignalRef != "" || (t.RealmID != "" && !slices.Contains(current.Realms, t.RealmID)) {
		return errSelfConflict
	}
	if err := h.repo.selfEvidence(ctx, &current); err != nil {
		return err
	}
	if _, ok := h.repo.selfModel(ctx, &current); !ok || current.scopeLost || current.evidenceHash != s.evidenceHash || current.modelKey != s.modelKey || current.modelKey != a.Binding {
		return errSelfConflict
	}
	if h.repo.ensureSelfWorkspace() != nil {
		return errStudyFile
	}
	return nil
}

// The only readable file is chosen by the host. Do not return source, raw
// web excerpts, file paths, test inputs or an earlier model's transcript.
func (r *Repository) latestStudy(s *selfSession, t selfTopic) (map[string]string, error) {
	for _, b := range s.attention.Shelf {
		if b.TopicID != t.ID || !b.allowed(s) {
			continue
		}
		if t.RealmID != "" && (len(b.Realms) != 1 || b.Realms[0] != t.RealmID) {
			return nil, errPrivateTool
		}
		root, err := r.openStudy()
		if err != nil {
			return nil, errStudyFile
		}
		defer root.Close()
		doc, err := readBook(root, b)
		if err != nil || doc.TopicID != t.ID {
			return nil, errStudyFile
		}
		if doc.Page != "" || len(doc.References) > 0 || doc.Evidence != s.evidenceHash || doc.Created <= t.FeedbackAt {
			break
		}
		return map[string]string{"status": doc.Status, "method": trimRunes(doc.Method, 600), "limits": trimRunes(doc.Limits, 200)}, nil
	}
	return map[string]string{"status": "没有当前可用的同课题成果"}, nil
}

// Read-only verification strictly scoped to the topic's own authorized shared realm.
// The host pins t.RealmID; the model never chooses a realm or accesses raw files/transcripts.
func (r *Repository) recallRealmFacts(ctx context.Context, s *selfSession, t selfTopic, rawQuery string) ([]map[string]string, error) {
	if t.RealmID == "" || !slices.Contains(s.Realms, t.RealmID) || s.Sources[t.RealmID] == "" {
		return nil, errPrivateTool
	}
	q := strings.TrimSpace(rawQuery)
	if n := utf8.RuneCountInString(q); n < 2 || n > 64 || strings.ContainsAny(q, "\r\n") {
		return nil, errPrivateTool
	}
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return nil, err
	}
	shareable := false
	allowSelfHosted := r.selfBrainIsSelfHosted(ctx, s)
	for _, rm := range realms {
		if rm.ID == t.RealmID && !rm.Archived && r.shareableSelfSource(ctx, rm, allowSelfHosted) {
			shareable = true
			break
		}
	}
	if !shareable {
		return nil, errSelfConflict
	}
	gov, err := r.store.ReadProjectGovernance(ctx)
	if err != nil {
		return nil, err
	}
	terms := strings.Fields(strings.ToLower(q))
	scoreText := func(parts ...string) int {
		joined := strings.ToLower(strings.Join(parts, " "))
		score := 0
		for _, term := range terms {
			if strings.Contains(joined, term) {
				score++
			}
		}
		return score
	}
	type hit struct {
		score int
		item  map[string]string
	}
	var hits []hit
	add := func(kind, title, summary, date string, score int) {
		if score == 0 {
			return
		}
		if store.EvaluateSensitivity(gov, "", "", "", "", title+" "+summary, nil).Hit {
			return
		}
		item := map[string]string{
			"kind":    kind,
			"title":   trimRunes(strings.TrimSpace(title), 80),
			"summary": trimRunes(strings.Join(strings.Fields(summary), " "), 160),
		}
		if date != "" {
			item["date"] = trimRunes(date, 24)
		}
		hits = append(hits, hit{score: score, item: item})
	}
	memories, err := r.ListMemories(ctx, t.RealmID, 60)
	if err != nil {
		return nil, err
	}
	for _, m := range memories {
		if m.RealmID != t.RealmID || m.SupersededByID != "" || (m.Status != "" && m.Status != "active") {
			continue
		}
		add("记忆", m.Title, m.Content, m.OccurredAt, scoreText(m.Title, m.Content))
	}
	decisions, err := r.ListDecisions(ctx, t.RealmID, "")
	if err != nil {
		return nil, err
	}
	for _, d := range decisions {
		if d.RealmID != t.RealmID {
			continue
		}
		summary := d.Verdict
		if d.Lesson != "" {
			summary += " · 复盘：" + d.Lesson
		}
		add("决定", d.Title, summary, d.DecidedAt, scoreText(d.Title, d.Verdict, d.Lesson))
	}
	entities, err := r.ListEntities(ctx, t.RealmID)
	if err != nil {
		return nil, err
	}
	for _, e := range entities {
		if e.RealmID != t.RealmID || e.Status == "archived" || e.IsSelf {
			continue
		}
		add("实体", e.Name, e.Summary, "", scoreText(e.Name, strings.Join(e.Aliases, " "), e.Summary))
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	out := make([]map[string]string, 0, min(len(hits), 5))
	for _, h := range hits[:min(len(hits), 5)] {
		out = append(out, h.item)
	}
	return out, nil
}

// Reserve the second request durably before using the same pinned channel.
func (h *Handler) reserveReview(ctx context.Context, s *selfSession, idx int, tool string) error {
	if err := h.checkPrivateRun(ctx, s, idx); err != nil {
		return err
	}
	a := &s.attention
	run := a.activeRun()
	if (tool == "search") != (a.Topics[idx].PublicQuery != "") || run.Requests != 1 || a.Used >= min(a.Limit, 10) || a.Day != h.repo.now().Local().Format(time.DateOnly) {
		return errPrivateTool
	}
	run.Tool, run.Requests = tool, 2
	a.Used++
	if err := h.repo.saveSelf(ctx, s, false); err != nil {
		return err
	}
	return h.checkPrivateRun(ctx, s, idx)
}

func (h *Handler) privateStep(ctx context.Context, s *selfSession, idx int, call privateCall) (any, error) {
	if err := h.checkPrivateRun(ctx, s, idx); err != nil {
		return nil, err
	}
	a := &s.attention
	run := a.activeRun()
	if a.Topics[idx].PublicQuery != "" || run.Requests != 1 || a.Used >= min(a.Limit, 10) || a.Day != h.repo.now().Local().Format(time.DateOnly) {
		return nil, errPrivateTool
	}
	var observation any
	switch call.Name {
	case "latest":
		if call.Program != "" || call.Input != "" {
			return nil, errPrivateTool
		}
		doc, err := h.repo.latestStudy(s, a.Topics[idx])
		if err != nil {
			return nil, err
		}
		observation = doc
	case "recall":
		if call.Program != "" || a.Topics[idx].RealmID == "" {
			return nil, errPrivateTool
		}
		hits, err := h.repo.recallRealmFacts(ctx, s, a.Topics[idx], call.Input)
		if err != nil {
			return nil, err
		}
		observation = hits
	case "formula", "extract":
		if !a.Experiments {
			return nil, errPrivateTool
		}
		result, err := runPrototype(ctx, call.Name, call.Program, call.Input)
		if err != nil {
			return nil, errPrivateTool
		}
		observation = result
	default:
		return nil, errPrivateTool
	}
	if err := h.reserveReview(ctx, s, idx, call.Name); err != nil {
		return nil, err
	}
	return map[string]any{"tool": call, "result": observation}, nil
}
