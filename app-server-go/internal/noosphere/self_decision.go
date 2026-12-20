package noosphere

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/store"
)

const (
	selfDecisionWakeFeature   = "noosphere.self.wake_gate"
	selfDecisionOutputFeature = "noosphere.self.output_gate"
)

// selfDecisionPrivacyMode implements Plan A (data-in-domain):
// when any authorized realm is high/strict sensitivity AND the configured
// System One decision model is not marked self-hosted, only scrubbed structural
// metadata may be sent to the decision model (never raw realm facts/notes/drafts).
func (r *Repository) selfDecisionChannel(ctx context.Context, s *selfSession) (configured bool, fullContentAllowed bool, model string) {
	if r == nil || r.store == nil || s == nil {
		return false, false, ""
	}
	info := decision.ResolveEndpoint(ctx, r.store, false, true)
	if !info.Configured {
		return false, false, ""
	}
	model = strings.TrimSpace(info.Endpoint.Model)
	hasSensitive := false
	for _, rid := range s.Realms {
		for _, rm := range s.realmList {
			if rm.ID == rid {
				sens := strings.ToLower(strings.TrimSpace(rm.Sensitivity))
				if sens == "strict" || sens == "high" || RealmRequiresSensitivityGuard(ctx, r.store, &rm, "") {
					hasSensitive = true
				}
				break
			}
		}
		if hasSensitive {
			break
		}
	}
	if !hasSensitive {
		return true, true, model
	}
	govCfg, err := r.store.ReadProjectGovernance(ctx)
	if err == nil && govCfg.IsModelSelfHosted(model) {
		return true, true, model
	}
	return true, false, model
}

// scrubForExternalDecision removes numbers/tokens, owner/project names, and
// governance-matched sensitive phrases before sending a short title externally.
func (r *Repository) scrubForExternalDecision(ctx context.Context, text string) string {
	clean := trimRunes(strings.TrimSpace(text), 48)
	if clean == "" {
		return ""
	}
	if protectedTerms.MatchString(clean) {
		return "[敏感主题已脱敏]"
	}
	if r == nil || r.store == nil {
		return clean
	}
	gov, err := r.store.ReadProjectGovernance(ctx)
	if err != nil || store.EvaluateSensitivity(gov, "", "", "", "", clean, nil).Hit {
		return "[敏感主题已脱敏]"
	}
	lower := strings.ToLower(clean)
	if owner, _, err := loadJSONPref[Identity](ctx, r.store, PrefIdentity); err == nil {
		if name := strings.TrimSpace(owner.OwnerName); name != "" && strings.Contains(lower, strings.ToLower(name)) {
			return "[敏感主题已脱敏]"
		}
	}
	if projects, err := r.store.ListProjects(ctx); err == nil {
		for _, p := range projects {
			for _, key := range []string{"name", "project_name"} {
				if name, _ := p[key].(string); strings.TrimSpace(name) != "" && strings.Contains(lower, strings.ToLower(strings.TrimSpace(name))) {
					return "[敏感主题已脱敏]"
				}
			}
		}
	}
	return clean
}

// checkSelfWakeGate runs a fast System-1 check before waking the heavy digital
// twin brain for passive triggers (感知 / 心绪 / non-urgent 惦记).
// Returns skip=true only when the decision model explicitly chooses skip_silent.
// Unconfigured or errored decision models fail open (skip=false).
func (h *Handler) checkSelfWakeGate(ctx context.Context, s *selfSession, trigger string, idx int, keys []string, rate float64, now time.Time) bool {
	if h == nil || h.repo == nil || s == nil {
		return false
	}
	// Never gate user-initiated work, child callbacks, research topics, or long review.
	if trigger == "托付统筹" || trigger == "子任务回报" || trigger == "长期反思" {
		return false
	}
	a := &s.attention
	if idx >= 0 && idx < len(a.Topics) {
		t := a.Topics[idx]
		if t.Urgent || t.Research {
			return false
		}
	}
	configured, fullContent, _ := h.repo.selfDecisionChannel(ctx, s)
	if !configured {
		return false
	}

	newFacts := 0
	for _, k := range keys {
		if !slices.Contains(a.Known, k) {
			newFacts++
		}
	}
	researchCount := 0
	for _, t := range a.Topics {
		if t.Research {
			researchCount++
		}
	}
	hoursSinceLast := 24.0
	if a.LastRun > 0 && now.Unix() > a.LastRun {
		hoursSinceLast = float64(now.Unix()-a.LastRun) / 3600.0
	}
	state := map[string]any{
		"trigger":               trigger,
		"has_evidence_change":   s.evidenceHash != a.Seen,
		"new_fact_count":        newFacts,
		"total_facts":           len(s.Facts),
		"existing_topic_count":  len(a.Topics),
		"active_research_count": researchCount,
		"used_today":            a.Used,
		"daily_limit":           a.maxDailyTurns(),
		"busy_rate":             rate,
		"hours_since_last_run":  fmt.Sprintf("%.1f", hoursSinceLast),
	}
	if s.focus != nil {
		state["signal_source"] = s.focus.Source
		state["signal_closed"] = s.focus.closed
	}
	if idx >= 0 && idx < len(a.Topics) {
		t := a.Topics[idx]
		state["topic_is_user"] = t.User
		state["topic_is_follow"] = t.Follow
		state["topic_unchanged_streak"] = t.Unchanged
		state["topic_has_correction"] = strings.TrimSpace(t.Correction) != ""
		if fullContent {
			state["topic_title"] = trimRunes(t.Title, 80)
		}
	}
	if fullContent && newFacts > 0 {
		preview := make([]string, 0, min(newFacts, 4))
		for i, k := range keys {
			if !slices.Contains(a.Known, k) && i < len(s.Facts) {
				preview = append(preview, trimRunes(s.Facts[i].Source+": "+s.Facts[i].Text, 120))
				if len(preview) >= 4 {
					break
				}
			}
		}
		state["new_fact_samples"] = preview
	}

	cacheSig := fmt.Sprintf("wake:%s:%s:%d:%d:%v:%d:%d", trigger, s.evidenceHash, newFacts, idx, fullContent, a.Used, now.Unix()/300)
	res, err := decision.Evaluate(ctx, h.repo.store, decision.EvalRequest{
		Feature: selfDecisionWakeFeature,
		State:   state,
		Questions: map[string]any{
			"should_wake": map[string]any{
				"type":         "choice",
				"instructions": "Decide whether this passive background trigger warrants waking the heavyweight digital twin brain now, or should stay silent to avoid empty patrol turns.",
				"criteria": map[string]string{
					"wake_deep":   "There are meaningful new facts, a fresh signal change, a topic with a user correction, or a genuinely worthwhile periodic reflection opportunity.",
					"skip_silent": "Routine baseline with zero new facts and no signal change (or repeated unchanged streak) where waking the main model would only produce an empty 'no new items' status.",
				},
			},
		},
		CacheKey:      cacheSig,
		CacheTTL:      5 * time.Minute,
		Timeout:       6 * time.Second,
		AllowExternal: true, // Plan A enforces metadata redaction above when non-self-hosted.
		HTTPClient:    h.repo.getHTTPClient(),
	})
	if err != nil {
		return false
	}
	ans, ok := res.Answers["should_wake"]
	return ok && strings.EqualFold(strings.TrimSpace(ans.Choice), "skip_silent")
}

// checkSelfOutputGate validates passive autonomous outputs before saving a new
// Mindstream card or queuing a proactive draft message.
// Returns (keepCard, keepDraft). Fails open (true, true) on error/unconfigured.
func (h *Handler) checkSelfOutputGate(ctx context.Context, s *selfSession, trigger string, idx int, out selfThought, sameEvidence bool) (keepCard bool, keepDraft bool) {
	keepCard, keepDraft = true, true
	if h == nil || h.repo == nil || s == nil {
		return true, true
	}
	if trigger == "托付统筹" || trigger == "子任务回报" {
		return true, true
	}
	a := &s.attention
	isUserTopic := idx >= 0 && idx < len(a.Topics) && (a.Topics[idx].User || a.Topics[idx].Urgent || a.Topics[idx].Research)
	checkCard := idx < 0 && strings.TrimSpace(out.Topic) != "" && out.Work == nil && len(out.Deliverables) == 0
	checkDraft := strings.TrimSpace(out.Draft) != "" && !isUserTopic
	if !checkCard && !checkDraft {
		return true, true
	}
	configured, fullContent, _ := h.repo.selfDecisionChannel(ctx, s)
	if !configured {
		return true, true
	}

	state := map[string]any{
		"trigger":            trigger,
		"same_evidence":      sameEvidence,
		"has_work":           out.Work != nil,
		"deliverables_count": len(out.Deliverables),
		"revisit_hours":      out.Hours,
		"has_draft":          strings.TrimSpace(out.Draft) != "",
		"has_question":       strings.TrimSpace(out.Question) != "",
		"note_rune_len":      utf8.RuneCountInString(strings.TrimSpace(out.Note)),
		"redacted_mode":      !fullContent,
	}
	if fullContent {
		state["topic"] = trimRunes(strings.TrimSpace(out.Topic), 80)
		state["note"] = trimRunes(strings.TrimSpace(out.Note), 240)
		state["draft"] = trimRunes(strings.TrimSpace(out.Draft), 240)
	} else {
		state["topic"] = h.repo.scrubForExternalDecision(ctx, out.Topic)
	}

	questions := map[string]any{}
	if checkCard {
		questions["card_worth_keeping"] = map[string]any{
			"type":         "choice",
			"instructions": "Decide whether this autonomously created Mindstream card contains genuine new value or is an empty patrol/no-change filler card (e.g. '无新增可推进事项', '常规巡检正常', '无新事实'). When topic is '[敏感主题已脱敏]', keep it unless revisit_hours==0 and has_draft==false and has_question==false and same_evidence==true.",
			"criteria": map[string]string{
				"keep":        "Substantive new insight, concrete issue, or actionable follow-up worth showing on the owner's Mindstream.",
				"drop_filler": "Empty status report, 'no new actionable items', 'baseline unchanged', or trivial patrol check-in that should stay silent.",
			},
		}
	}
	if checkDraft {
		questions["draft_worth_sending"] = map[string]any{
			"type":         "choice",
			"instructions": "Decide whether this autonomous draft message warrants proactively interrupting the owner.",
			"criteria": map[string]string{
				"send":     "Actionable insight, concrete deliverable, or decision truly worth messaging the owner about.",
				"suppress": "Low-value check-in or minor status note better kept silently in Mindstream without messaging.",
			},
		}
	}

	res, err := decision.Evaluate(ctx, h.repo.store, decision.EvalRequest{
		Feature:       selfDecisionOutputFeature,
		State:         state,
		Questions:     questions,
		Timeout:       6 * time.Second,
		AllowExternal: true,
		HTTPClient:    h.repo.getHTTPClient(),
	})
	if err != nil {
		return true, true
	}
	if checkCard {
		if ans, ok := res.Answers["card_worth_keeping"]; ok && strings.EqualFold(strings.TrimSpace(ans.Choice), "drop_filler") {
			keepCard = false
		}
	}
	if checkDraft {
		if ans, ok := res.Answers["draft_worth_sending"]; ok && strings.EqualFold(strings.TrimSpace(ans.Choice), "suppress") {
			keepDraft = false
		}
	}
	return keepCard, keepDraft
}
