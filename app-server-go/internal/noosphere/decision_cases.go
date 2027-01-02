package noosphere

import (
	"context"
	"sort"
	"strings"
)

const (
	PrefDecisionCases         = "noosphere:decision_cases"
	maxDecisionCases          = 500
	defaultAutoReadyMinStreak = 8
	defaultAutoReadyMinRate   = 0.90
)

// DecisionCase records a structured real-world decision outcome (human or guarded auto-exec)
// for instant few-shot learning, override correction, agreement tracking, and nightly principle distillation.
type DecisionCase struct {
	ID               string            `json:"id"`
	RealmID          string            `json:"realm_id"`
	MountID          string            `json:"mount_id,omitempty"`
	ConnectorID      string            `json:"connector_id,omitempty"`
	ConnectorName    string            `json:"connector_name,omitempty"`
	ResourceID       string            `json:"resource_id,omitempty"`
	ResourceName     string            `json:"resource_name,omitempty"`
	SubtypeID        string            `json:"subtype_id,omitempty"`
	SubtypeName      string            `json:"subtype_name,omitempty"`
	TicketID         string            `json:"ticket_id,omitempty"`
	ItemID           string            `json:"item_id,omitempty"`
	ItemTitle        string            `json:"item_title"`
	ItemSummary      string            `json:"item_summary,omitempty"`
	DetailFields     map[string]string `json:"detail_fields,omitempty"`
	BrainOptionID    string            `json:"brain_option_id,omitempty"`
	BrainOptionLabel string            `json:"brain_option_label,omitempty"`
	BrainConfidence  float64           `json:"brain_confidence,omitempty"`
	BrainReason      string            `json:"brain_reason,omitempty"`
	UserOptionID     string            `json:"user_option_id"`
	UserOptionLabel  string            `json:"user_option_label,omitempty"`
	UserInput        string            `json:"user_input,omitempty"`
	FormValues       map[string]string `json:"form_values,omitempty"`
	UserReason       string            `json:"user_reason,omitempty"`
	Agreed           bool              `json:"agreed"`
	TimingDrift      bool              `json:"timing_drift,omitempty"`
	AutoExecuted     bool              `json:"auto_executed,omitempty"`
	CreatedAt        string            `json:"created_at"`
}

// AgreementStats summarizes human-vs-brain alignment for a mount or (mount, subtype) slice.
// AutoExecuted cases are excluded from alignment calculations and tracked separately in AutoExecutedCount.
type AgreementStats struct {
	Total             int     `json:"total"`
	HumanTotal        int     `json:"human_total,omitempty"`
	AutoExecutedCount int     `json:"auto_executed_count,omitempty"`
	Agreed            int     `json:"agreed"`
	Overridden        int     `json:"overridden"`
	AgreementRate     float64 `json:"agreement_rate"`     // 0..1 (human-reviewed only)
	ConsecutiveAgreed int     `json:"consecutive_agreed"` // most recent unbroken streak of human-reviewed agreed cases
	ReadyForAuto      bool    `json:"ready_for_auto"`     // HumanTotal >= minStreak && ConsecutiveAgreed >= minStreak && AgreementRate >= 0.90
	LastDecidedAt     string  `json:"last_decided_at,omitempty"`
}

func (r *Repository) loadAllDecisionCases(ctx context.Context) []DecisionCase {
	var all []DecisionCase
	if r != nil && r.store != nil {
		_, _ = r.readJSON(ctx, PrefDecisionCases, &all)
	}
	if all == nil {
		return []DecisionCase{}
	}
	return all
}

func (r *Repository) saveAllDecisionCases(ctx context.Context, items []DecisionCase) error {
	if r == nil || r.store == nil {
		return nil
	}
	if len(items) > maxDecisionCases {
		items = items[:maxDecisionCases]
	}
	return r.writeJSON(ctx, PrefDecisionCases, items)
}

// RecordDecisionCase prepends a new DecisionCase (capped at 500 most recent).
func (r *Repository) RecordDecisionCase(ctx context.Context, in DecisionCase) (DecisionCase, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return DecisionCase{}, err
	}
	in.ID = strings.TrimSpace(in.ID)
	if in.ID == "" {
		in.ID = randomID("dcase")
	}
	in.RealmID = r.ResolveRealmID(ctx, in.RealmID)
	if in.RealmID == "" {
		in.RealmID = "realm_work"
	}
	in.MountID = strings.TrimSpace(in.MountID)
	in.ConnectorID = strings.TrimSpace(in.ConnectorID)
	in.ConnectorName = strings.TrimSpace(in.ConnectorName)
	in.ResourceID = strings.TrimSpace(in.ResourceID)
	in.ResourceName = strings.TrimSpace(in.ResourceName)
	in.SubtypeID = strings.TrimSpace(in.SubtypeID)
	in.SubtypeName = strings.TrimSpace(in.SubtypeName)
	in.TicketID = strings.TrimSpace(in.TicketID)
	in.ItemID = strings.TrimSpace(in.ItemID)
	in.ItemTitle = trimRunes(strings.TrimSpace(in.ItemTitle), 140)
	in.ItemSummary = trimRunes(strings.TrimSpace(in.ItemSummary), 400)
	in.BrainOptionID = strings.TrimSpace(in.BrainOptionID)
	in.BrainOptionLabel = strings.TrimSpace(in.BrainOptionLabel)
	in.BrainConfidence = clampFloat(in.BrainConfidence, 0, 1)
	in.BrainReason = trimRunes(strings.TrimSpace(in.BrainReason), 240)
	in.UserOptionID = strings.TrimSpace(in.UserOptionID)
	in.UserOptionLabel = strings.TrimSpace(in.UserOptionLabel)
	in.UserInput = trimRunes(strings.TrimSpace(in.UserInput), 300)
	in.UserReason = trimRunes(strings.TrimSpace(in.UserReason), 360)
	// Hard invariant: unreviewed auto-executions must never fabricate Agreed=true.
	if in.AutoExecuted {
		in.Agreed = false
	}
	if strings.TrimSpace(in.CreatedAt) == "" {
		in.CreatedAt = r.nowRFC3339()
	}
	if len(in.DetailFields) > 0 {
		cleanFields := make(map[string]string, len(in.DetailFields))
		for k, v := range in.DetailFields {
			ck := strings.TrimSpace(k)
			cv := strings.TrimSpace(v)
			if ck != "" && cv != "" {
				cleanFields[ck] = trimRunes(cv, 360)
			}
		}
		in.DetailFields = cleanFields
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadAllDecisionCases(ctx)
	next := append([]DecisionCase{in}, all...)
	if err := r.saveAllDecisionCases(ctx, next); err != nil {
		return DecisionCase{}, err
	}
	return in, nil
}

// ListDecisionCases returns stored decision cases filtered by optional realm and mount_id (newest first).
func (r *Repository) ListDecisionCases(ctx context.Context, realmRef, mountID string, limit int) ([]DecisionCase, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	mountID = strings.TrimSpace(mountID)
	if limit <= 0 {
		limit = 50
	}
	if limit > maxDecisionCases {
		limit = maxDecisionCases
	}

	r.mu.Lock()
	all := r.loadAllDecisionCases(ctx)
	r.mu.Unlock()

	out := make([]DecisionCase, 0, minInt(len(all), limit))
	for _, c := range all {
		if realmID != "" && c.RealmID != "" && c.RealmID != realmID {
			continue
		}
		if mountID != "" && c.MountID != mountID {
			continue
		}
		out = append(out, c)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// ResetDecisionCases clears stored decision cases matching optional realm, mount_id, and connector_id filters,
// and refreshes AgreementStats on any pending PreFlightPacks so UI badges immediately reflect the clean baseline.
func (r *Repository) ResetDecisionCases(ctx context.Context, realmRef, mountID, connectorID string) (int, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return 0, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	mountID = strings.TrimSpace(mountID)
	connectorID = strings.TrimSpace(connectorID)

	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadAllDecisionCases(ctx)
	kept := make([]DecisionCase, 0, len(all))
	removed := 0
	for _, c := range all {
		matchesRealm := realmID == "" || c.RealmID == "" || c.RealmID == realmID
		matchesMount := mountID == "" || strings.EqualFold(strings.TrimSpace(c.MountID), mountID)
		matchesConn := connectorID == "" || strings.EqualFold(strings.TrimSpace(c.ConnectorID), connectorID)
		if matchesRealm && matchesMount && matchesConn {
			removed++
			continue
		}
		kept = append(kept, c)
	}
	if removed > 0 {
		if err := r.saveAllDecisionCases(ctx, kept); err != nil {
			return 0, err
		}
		packs := r.loadAllPreFlightPacks(ctx)
		packsChanged := false
		for i := range packs {
			if packs[i].Status != "pending" || packs[i].MountID == "" {
				continue
			}
			st := ComputeAgreementStats(kept, packs[i].MountID, packs[i].SubtypeID)
			packs[i].AgreementStats = &st
			packsChanged = true
		}
		if packsChanged {
			_ = r.saveAllPreFlightPacks(ctx, packs)
		}
	}
	return removed, nil
}

// FormatCaseDetailSnippet formats high-signal structured detail fields (prioritizing
// approval workflow logs and routing fields such as 流转意见 / 审批记录 / 当前节点 / 发起人)
// into a compact single-line summary for few-shot LLM prompts so models judge by actual
// workflow state rather than titles alone.
func FormatCaseDetailSnippet(fields map[string]string, maxRunes int) string {
	if len(fields) == 0 {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = 220
	}
	priority := []string{
		"流转意见", "审批意见", "审批记录", "审批历史", "会签意见",
		"当前节点", "流程状态", "发起人", "发起部门", "申请人",
		"receiveMember", "接收人", "类型", "业务系统选择",
	}
	used := make(map[string]bool, len(priority))
	orderedKeys := make([]string, 0, len(fields))
	for _, pk := range priority {
		for k := range fields {
			if !used[k] && strings.EqualFold(strings.TrimSpace(k), pk) {
				orderedKeys = append(orderedKeys, k)
				used[k] = true
			}
		}
	}
	rest := make([]string, 0, len(fields))
	for k := range fields {
		if !used[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	orderedKeys = append(orderedKeys, rest...)

	parts := make([]string, 0, 4)
	usedRunes := 0
	for _, k := range orderedKeys {
		ck := strings.TrimSpace(k)
		cv := strings.TrimSpace(fields[k])
		if ck == "" || cv == "" {
			continue
		}
		// Skip opaque internal keys that add noise
		lowK := strings.ToLower(ck)
		if lowK == "appname" || lowK == "subappname" || lowK == "title" {
			continue
		}
		cv = strings.ReplaceAll(cv, "\r\n", "\n")
		lines := strings.Split(cv, "\n")
		compactLines := make([]string, 0, len(lines))
		for _, ln := range lines {
			if t := strings.TrimSpace(ln); t != "" {
				compactLines = append(compactLines, t)
			}
		}
		flat := strings.Join(compactLines, " | ")
		seg := ck + "=" + trimRunes(flat, 140)
		segLen := len([]rune(seg))
		if usedRunes > 0 && usedRunes+segLen+1 > maxRunes {
			break
		}
		parts = append(parts, seg)
		usedRunes += segLen + 1
		if len(parts) >= 4 {
			break
		}
	}
	return strings.Join(parts, "；")
}

// RetrieveRelevantCases retrieves the most instructive past DecisionCases for evaluating an incoming ticket.
// Human override corrections (!Agreed with non-empty UserReason) and exact (connector, resource, subtype)
// matches are heavily prioritized so the very next ticket immediately adapts to the owner's corrections.
func (r *Repository) RetrieveRelevantCases(
	ctx context.Context,
	realmID, connectorID, resourceID, subtypeID, queryText string,
	limit int,
) []DecisionCase {
	if limit <= 0 {
		limit = 8
	}
	resolvedRealm := r.ResolveRealmID(ctx, realmID)
	connectorID = strings.TrimSpace(connectorID)
	resourceID = strings.TrimSpace(resourceID)
	subtypeID = strings.TrimSpace(subtypeID)
	qLower := strings.ToLower(strings.TrimSpace(queryText))
	qTokens := extractCaseSearchTokens(qLower)

	r.mu.Lock()
	all := r.loadAllDecisionCases(ctx)
	r.mu.Unlock()

	type scored struct {
		c     DecisionCase
		score int
		idx   int
	}
	cands := make([]scored, 0, len(all))
	for i, c := range all {
		// Enforce strict Realm isolation
		if resolvedRealm != "" && c.RealmID != "" && c.RealmID != resolvedRealm {
			continue
		}
		// Enforce connector isolation so unrelated tool cases (e.g. OA approval tickets)
		// never leak as precedents into meetings, learning radar, or todos.
		if connectorID != "" && c.ConnectorID != "" && !strings.EqualFold(c.ConnectorID, connectorID) {
			continue
		}
		score := 0
		sameConn := connectorID != "" && strings.EqualFold(c.ConnectorID, connectorID)
		sameRes := resourceID != "" && strings.EqualFold(c.ResourceID, resourceID)
		sameSub := subtypeID != "" && strings.EqualFold(c.SubtypeID, subtypeID)

		if sameConn {
			score += 12
		}
		if sameRes {
			score += 15
		}
		if sameSub {
			score += 20
		}

		// Strongly prioritize human-override correction cases, especially with explicit UserReason
		if !c.Agreed {
			score += 25
			if strings.TrimSpace(c.UserReason) != "" {
				score += 22
			}
		}

		// Lexical overlap against title, summary, detail_fields, and user_reason
		if len(qTokens) > 0 {
			var hay strings.Builder
			hay.WriteString(strings.ToLower(c.ItemTitle))
			hay.WriteByte(' ')
			hay.WriteString(strings.ToLower(c.ItemSummary))
			hay.WriteByte(' ')
			hay.WriteString(strings.ToLower(c.UserReason))
			for _, v := range c.DetailFields {
				hay.WriteByte(' ')
				hay.WriteString(strings.ToLower(v))
			}
			hayStr := hay.String()
			lexHits := 0
			for _, tok := range qTokens {
				if strings.Contains(hayStr, tok) {
					lexHits++
					if lexHits >= 8 {
						break
					}
				}
			}
			score += lexHits * 2
		}

		// Keep cases that have at least connector match, lexical match, or human correction in same realm
		if score == 0 && connectorID != "" {
			continue
		}
		cands = append(cands, scored{c: c, score: score, idx: i})
	}

	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].idx < cands[j].idx // newer first
	})

	if len(cands) > limit {
		cands = cands[:limit]
	}
	out := make([]DecisionCase, 0, len(cands))
	for _, s := range cands {
		out = append(out, s.c)
	}
	return out
}

func extractCaseSearchTokens(lower string) []string {
	if lower == "" {
		return nil
	}
	seen := map[string]bool{}
	tokens := make([]string, 0, 24)
	// ASCII words >= 3 chars
	for _, field := range strings.FieldsFunc(lower, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r >= 0x4e00 && r <= 0x9fff)
	}) {
		runes := []rune(field)
		if len(runes) == 0 {
			continue
		}
		// Check if ASCII-ish word
		if runes[0] < 0x4e00 {
			if len(runes) >= 3 && !seen[field] {
				seen[field] = true
				tokens = append(tokens, field)
			}
			continue
		}
		// CJK bigrams
		for i := 0; i < len(runes)-1; i++ {
			bg := string(runes[i : i+2])
			if preFlightStopBigrams[bg] || seen[bg] {
				continue
			}
			seen[bg] = true
			tokens = append(tokens, bg)
			if len(tokens) >= 24 {
				return tokens
			}
		}
	}
	return tokens
}

// ComputeAgreementStats calculates human-vs-brain alignment metrics for a mount (and optional subtype).
func ComputeAgreementStats(cases []DecisionCase, mountID, subtypeID string) AgreementStats {
	return ComputeAgreementStatsWithMinStreak(cases, mountID, subtypeID, defaultAutoReadyMinStreak)
}

// ComputeAgreementStatsWithMinStreak calculates agreement metrics using a configurable minimum
// consecutive agreement streak for ReadyForAuto (default 8, with AgreementRate >= 0.90).
func ComputeAgreementStatsWithMinStreak(cases []DecisionCase, mountID, subtypeID string, minStreak int) AgreementStats {
	if minStreak <= 0 {
		minStreak = defaultAutoReadyMinStreak
	}
	mountID = strings.TrimSpace(mountID)
	subtypeID = strings.TrimSpace(subtypeID)

	humanMatched := make([]DecisionCase, 0, len(cases))
	autoCount := 0
	latestAutoAt := ""
	for _, c := range cases {
		if mountID != "" && c.MountID != mountID {
			continue
		}
		if subtypeID != "" && !strings.EqualFold(strings.TrimSpace(c.SubtypeID), subtypeID) {
			continue
		}
		if c.AutoExecuted {
			autoCount++
			if c.CreatedAt > latestAutoAt {
				latestAutoAt = c.CreatedAt
			}
			continue
		}
		humanMatched = append(humanMatched, c)
	}
	if len(humanMatched) == 0 {
		return AgreementStats{
			AutoExecutedCount: autoCount,
			LastDecidedAt:     latestAutoAt,
		}
	}

	// Sort newest-first by CreatedAt while preserving original order on equal timestamps
	// (stored cases are already newest-first).
	sort.SliceStable(humanMatched, func(i, j int) bool {
		if humanMatched[i].CreatedAt != humanMatched[j].CreatedAt {
			return humanMatched[i].CreatedAt > humanMatched[j].CreatedAt
		}
		return false
	})

	lastAt := humanMatched[0].CreatedAt
	if latestAutoAt > lastAt {
		lastAt = latestAutoAt
	}
	stats := AgreementStats{
		Total:             len(humanMatched),
		HumanTotal:        len(humanMatched),
		AutoExecutedCount: autoCount,
		LastDecidedAt:     lastAt,
	}
	streakBroken := false
	for _, c := range humanMatched {
		if c.Agreed && !c.TimingDrift {
			stats.Agreed++
			if !streakBroken {
				stats.ConsecutiveAgreed++
			}
		} else {
			stats.Overridden++
			streakBroken = true
		}
	}
	stats.AgreementRate = float64(stats.Agreed) / float64(stats.HumanTotal)
	stats.ReadyForAuto = stats.HumanTotal >= minStreak && stats.ConsecutiveAgreed >= minStreak && stats.AgreementRate >= defaultAutoReadyMinRate
	return stats
}
