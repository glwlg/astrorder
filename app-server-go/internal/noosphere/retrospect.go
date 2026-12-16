package noosphere

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/store"
)

// Only calibrated decisions in the selected shared realm. The chamber stores
// fingerprints, not a second copy of the journal or its private scripts.
type reviewCase struct {
	When    int64  `json:"decided_at"`
	Title   string `json:"title"`
	Verdict string `json:"verdict"`
	Outcome string `json:"outcome"`
	Lesson  string `json:"lesson,omitempty"`
}

type reviewAnswer struct {
	Insight  string `json:"insight"`
	Earlier  int    `json:"earlier"`
	Later    int    `json:"later"`
	Change   string `json:"change,omitempty"`
	Goal     string `json:"goal,omitempty"`
	Question string `json:"question,omitempty"`
}

type reviewState struct {
	Count   int           `json:"case_count,omitempty"`
	RealmID string        `json:"realm_id"`
	Enabled bool          `json:"enabled"`
	Checked int64         `json:"checked_at,omitempty"`
	Seen    string        `json:"seen,omitempty"`
	Answer  *reviewAnswer `json:"answer,omitempty"`
}

type reviewWindow struct {
	prior string
	reviewState
	Cases   []reviewCase `json:"cases"`
	Ready   bool         `json:"ready"`
	Preview string       `json:"preview"`
}

const reviewWeek = 7 * 86400
const reviewProposalPrefix = "self_review:"

func reviewDigest(realm, binding string, cases []reviewCase) string {
	data, _ := json.Marshal([]any{realm, binding, cases}) // only strings and timestamps
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (r *Repository) reviewWindow(ctx context.Context, s *selfSession) (*reviewWindow, error) {
	v := s.attention.LongReview
	if v == nil || s.scopeLost || v.RealmID == "" || s.Sources[v.RealmID] == "" || !slices.Contains(s.Realms, v.RealmID) {
		return nil, nil
	}
	var all []DecisionRecord
	if _, err := r.readJSON(ctx, PrefDecisions, &all); err != nil {
		return nil, err
	}
	gov, err := r.store.ReadProjectGovernance(ctx)
	if err != nil {
		return nil, err
	}
	now := r.now()
	w := &reviewWindow{reviewState: *v, Cases: []reviewCase{}}
	seen := map[string]bool{}
	for _, d := range all {
		if d.RealmID != v.RealmID || d.ID == "" || seen[d.ID] || strings.TrimSpace(d.Title) == "" || strings.TrimSpace(d.Verdict) == "" {
			continue
		}
		seen[d.ID] = true
		switch d.Outcome {
		case "accurate", "partial", "regret":
		default:
			continue
		}
		at, ok := parseAnyTimestamp(d.DecidedAt)
		cal, valid := parseAnyTimestamp(d.CalibratedAt)
		if !ok || !valid || at.Before(now.AddDate(0, 0, -180)) || cal.Before(at) || cal.After(now) {
			continue
		}
		if store.EvaluateSensitivity(gov, "", "", "", "", d.Title+"\n"+d.Verdict+"\n"+d.Lesson, nil).Hit {
			continue
		}
		w.Cases = append(w.Cases, reviewCase{at.Unix(), trimRunes(d.Title, 80), trimRunes(d.Verdict, 160), d.Outcome, trimRunes(d.Lesson, 160)})
	}
	slices.SortStableFunc(w.Cases, func(a, b reviewCase) int { return int(a.When - b.When) })
	// Keep an early baseline even when several recent decisions are clustered.
	if n := len(w.Cases); n > 8 {
		w.Cases = append(w.Cases[:1], w.Cases[n-7:]...)
	}
	w.Ready = len(w.Cases) >= 2 && w.Cases[len(w.Cases)-1].When-w.Cases[0].When >= reviewWeek
	w.Preview = reviewDigest(w.RealmID, s.attention.Binding, w.Cases)
	if w.Preview != w.Seen {
		// Reconsider a hypothesis only on an append. Corrections, deletion,
		// expiry and a rolling window must not leak old material back in.
		if n := v.Count; v.Answer != nil && n >= 2 && n < len(w.Cases) && reviewDigest(w.RealmID, s.attention.Binding, w.Cases[:n]) == w.Seen {
			w.prior = v.Answer.Insight
		}
		w.Answer = nil
	}
	return w, nil
}

func (w *reviewWindow) accepts(a reviewAnswer) bool {
	return strings.TrimSpace(a.Insight) != "" && a.Earlier >= 1 && a.Later > a.Earlier && a.Later <= len(w.Cases) &&
		w.Cases[a.Later-1].When-w.Cases[a.Earlier-1].When >= reviewWeek &&
		utf8.RuneCountInString(a.Insight) <= 300 && utf8.RuneCountInString(a.Change) <= 200 && utf8.RuneCountInString(a.Goal) <= 100 && utf8.RuneCountInString(a.Question) <= 160
}

const longReviewPrompt = selfIdentityGuide + `只复盘这一个领域内本人已校准的决策，按时间从早到晚，序号从 1 开始。accurate、partial、regret 是本人事后评价，不是客观验证。prior 是旧推测而非证据，优先用新记录检验或推翻它。结合当时的选择、实际反馈和教训，找出反复出现的判断方式、可能改变的兴趣或取舍和反例。不得把沉默当反馈、把推测当身份或把目标当承诺。不足以判断时只返回 {}。否则只返回 JSON：{"earlier":1,"later":2,"insight":"有依据但可被推翻的认识，最多300字","change":"可能的变化与局限，最多200字","goal":"可选的长期目标名称，最多100字","question":"想向本人核实的一件事，最多160字"}。两条依据必须相隔至少七天。不要复述私人细节或输出推理过程。`

func (h *Handler) changeLongReview(ctx context.Context, s *selfSession, in selfAction) error {
	r := h.repo
	a := &s.attention
	if in.Action == "stop_review" {
		if a.LongReview == nil || a.LongReview.RealmID != in.RealmID || (a.Running && a.Trigger != "长期反思") {
			return errSelfConflict
		}
		a.interrupt()
		a.LongReview = nil
		return r.saveSelf(ctx, s, false)
	}
	if !a.Enabled || s.Paused || a.Running || !h.isPluginEnabled(ctx) {
		return errSelfConflict
	}
	if err := r.selfSources(ctx, s); err != nil {
		return err
	}
	for _, id := range s.Realms {
		if s.Sources[id] == "" {
			return errSelfConflict
		}
	}
	if _, ok := r.selfModel(ctx, s); !ok || s.scopeLost || s.modelKey != a.Binding || in.RealmID == "" || !slices.Contains(s.Realms, in.RealmID) || s.Sources[in.RealmID] == "" {
		return errSelfConflict
	}
	if in.Action == "preview_review" {
		if a.LongReview != nil {
			return errSelfConflict
		}
		a.LongReview = &reviewState{RealmID: in.RealmID}
		return r.saveSelf(ctx, s, false)
	}
	w, err := r.reviewWindow(ctx, s)
	if err != nil {
		return err
	}
	if w == nil || w.RealmID != in.RealmID || w.Preview != in.Preview {
		return errSelfConflict
	}
	switch in.Action {
	case "allow_review":
		if w.Enabled {
			return errSelfConflict
		}
		a.LongReview.Enabled = true
	case "dismiss_review":
		if w.Answer == nil {
			return errSelfConflict
		}
		a.LongReview.Answer = nil
	case "propose_insight", "propose_goal":
		if w.Answer == nil || !w.Enabled {
			return errSelfConflict
		}
		// The owner explicitly releases only the displayed text, never the
		// cases, lesson, private question or a model-supplied realm/payload.
		p := Proposal{RealmID: w.RealmID, Kind: "memory", Title: "长期反思 · 决策复盘", Summary: w.Answer.Insight, Payload: map[string]any{"kind": "insight"}, Provenance: Provenance{SourceType: "manual", SourceTitle: "心室 · 长期反思"}}
		if in.Action == "propose_goal" {
			if strings.TrimSpace(w.Answer.Goal) == "" {
				return ErrInvalidInput
			}
			p.Kind, p.Title, p.Summary = "entity", w.Answer.Goal, "长期反思建议的目标，待本人确认"
			p.Payload = map[string]any{"kind": "goal", "status": "watch"}
		}
		p.DedupeKey = reviewProposalPrefix + topicKey(w.RealmID+"\x00"+p.Kind+"\x00"+p.Title+"\x00"+p.Summary)
		if err := r.saveSelf(ctx, s, false); err != nil {
			return err
		}
		_, _, err = r.EnqueueProposal(ctx, p)
		return err
	default:
		return ErrInvalidInput
	}
	return r.saveSelf(ctx, s, false)
}
