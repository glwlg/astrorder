package noosphere

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

func (r *Repository) loadAllDecisions(ctx context.Context) []DecisionRecord {
	var all []DecisionRecord
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefDecisions, &all)
	}
	if all == nil {
		return []DecisionRecord{}
	}
	return all
}

func (r *Repository) saveAllDecisions(ctx context.Context, items []DecisionRecord) error {
	if r.store == nil {
		return nil
	}
	if len(items) > maxDecisions {
		items = items[:maxDecisions]
	}
	return r.writeJSON(ctx, PrefDecisions, items)
}

// ListDecisions returns formal owner decisions scoped by Realm and optional filter ("", "pending", "due", "calibrated").
func (r *Repository) ListDecisions(ctx context.Context, realmRef string, statusFilter string) ([]DecisionRecord, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	all := r.loadAllDecisions(ctx)
	now := r.now()
	filter := strings.ToLower(strings.TrimSpace(statusFilter))

	out := make([]DecisionRecord, 0, len(all))
	for _, d := range all {
		if realmID != "" && d.RealmID != "" && d.RealmID != realmID {
			continue
		}
		switch filter {
		case "pending":
			if d.Outcome != "pending" {
				continue
			}
		case "due":
			if d.Outcome != "pending" {
				continue
			}
			if dueAt, ok := parseAnyTimestamp(d.ReviewDueAt); !ok || dueAt.After(now) {
				continue
			}
		case "calibrated":
			if d.Outcome == "pending" || d.Outcome == "" {
				continue
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// CreateDecision logs a formal owner decision, attaches a 7/14/30-day review checkpoint,
// and mirrors a pinned decision Memory into the Chronicle.
func (r *Repository) CreateDecision(ctx context.Context, req CreateDecisionRequest) (DecisionRecord, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return DecisionRecord{}, err
	}
	title := strings.TrimSpace(req.Title)
	verdict := strings.TrimSpace(req.Verdict)
	if title == "" {
		title = trimRunes(verdict, 48)
	}
	if title == "" || verdict == "" {
		return DecisionRecord{}, fmt.Errorf("%w: title and verdict are required", ErrInvalidInput)
	}

	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" {
		realmID = "realm_work"
	}
	reviewDays := req.ReviewDays
	if reviewDays <= 0 {
		reviewDays = 14
	}
	if reviewDays > 365 {
		reviewDays = 365
	}

	// Resolve linked principle titles and entity names for crisp rendering
	principles, _ := r.ListPrinciples(ctx, realmID, true)
	pMap := make(map[string]Principle, len(principles))
	for _, p := range principles {
		pMap[p.ID] = p
	}
	pIDs := cleanStrings(req.LinkedPrincipleIDs)
	pTitles := make([]string, 0, len(pIDs))
	for _, pid := range pIDs {
		if p, ok := pMap[pid]; ok {
			pTitles = append(pTitles, p.Title)
		}
	}

	entities, _ := r.ListEntities(ctx, realmID)
	eMap := make(map[string]Entity, len(entities))
	for _, e := range entities {
		eMap[e.ID] = e
	}
	eIDs := cleanStrings(req.LinkedEntityIDs)
	eNames := make([]string, 0, len(eIDs))
	for _, eid := range eIDs {
		if e, ok := eMap[eid]; ok {
			eNames = append(eNames, e.Name)
		}
	}

	now := r.now().UTC()
	dueAt := now.Add(time.Duration(reviewDays) * 24 * time.Hour)
	rec := DecisionRecord{
		ID:                    randomID("dec"),
		RealmID:               realmID,
		Title:                 title,
		Verdict:               verdict,
		StanceSummary:         strings.TrimSpace(req.StanceSummary),
		ReadyScript:           strings.TrimSpace(req.ReadyScript),
		LinkedPrincipleIDs:    pIDs,
		LinkedPrincipleTitles: pTitles,
		LinkedEntityIDs:       eIDs,
		LinkedEntityNames:     eNames,
		CouncilRunID:          strings.TrimSpace(req.CouncilRunID),
		ReviewDays:            reviewDays,
		DecidedAt:             now.Format(time.RFC3339),
		ReviewDueAt:           dueAt.Format(time.RFC3339),
		Outcome:               "pending",
	}

	// Mirror as a pinned high-impact decision memory in Chronicle
	memContent := verdict
	if rec.StanceSummary != "" {
		memContent += "\n依据：" + rec.StanceSummary
	}
	if rec.ReadyScript != "" {
		memContent += "\n口径：" + rec.ReadyScript
	}
	if savedMem, err := r.AddMemory(ctx, Memory{
		RealmID:    realmID,
		Kind:       "decision",
		Title:      "拍板：" + title,
		Content:    memContent,
		Impact:     "high",
		OccurredAt: rec.DecidedAt,
		EntityIDs:  eIDs,
		Tags:       []string{"正式拍板", fmt.Sprintf("%d天回访", reviewDays)},
		Pinned:     true,
		SourceRef:  "decision:" + rec.ID,
		Provenance: Provenance{
			SourceType:  "decision_journal",
			SourceID:    rec.ID,
			SourceTitle: title,
		},
	}); err == nil {
		rec.MemoryID = savedMem.ID
	}

	r.mu.Lock()
	all := r.loadAllDecisions(ctx)
	next := append([]DecisionRecord{rec}, all...)
	err := r.saveAllDecisions(ctx, next)
	r.mu.Unlock()
	if err != nil {
		return DecisionRecord{}, err
	}

	if rec.CouncilRunID != "" {
		_ = r.linkDecisionToCouncilRun(ctx, rec.CouncilRunID, rec.ID)
	}
	return rec, nil
}

// CalibrateDecision performs a 30-second post-decision outcome calibration and evolves linked Principle confidence.
func (r *Repository) CalibrateDecision(ctx context.Context, id string, req CalibrateDecisionRequest) (DecisionRecord, []Principle, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return DecisionRecord{}, nil, err
	}
	outcome := strings.ToLower(strings.TrimSpace(req.Outcome))
	switch outcome {
	case "accurate", "partial", "regret":
	default:
		return DecisionRecord{}, nil, fmt.Errorf("%w: outcome must be accurate, partial, or regret", ErrInvalidInput)
	}

	r.mu.Lock()
	all := r.loadAllDecisions(ctx)
	idx := -1
	for i := range all {
		if all[i].ID == strings.TrimSpace(id) {
			idx = i
			break
		}
	}
	if idx < 0 {
		r.mu.Unlock()
		return DecisionRecord{}, nil, fmt.Errorf("%w: 未找到该决策记录", ErrNotFound)
	}
	rec := all[idx]
	rec.Outcome = outcome
	rec.Lesson = strings.TrimSpace(req.Lesson)
	rec.CalibratedAt = r.nowRFC3339()
	if rec.ConfidenceDeltas == nil {
		rec.ConfidenceDeltas = map[string]float64{}
	}
	r.mu.Unlock()

	updatedPrinciples := make([]Principle, 0, len(rec.LinkedPrincipleIDs))
	if len(rec.LinkedPrincipleIDs) > 0 {
		principles, _ := r.ListPrinciples(ctx, rec.RealmID, true)
		pByID := make(map[string]Principle, len(principles))
		for _, p := range principles {
			pByID[p.ID] = p
		}
		for _, pid := range rec.LinkedPrincipleIDs {
			p, ok := pByID[pid]
			if !ok {
				continue
			}
			oldConf := p.Confidence
			if oldConf <= 0 {
				oldConf = 0.78
			}
			var delta float64
			switch outcome {
			case "accurate":
				delta = 0.03
				p.EvidenceCount++
			case "partial":
				delta = 0.0
			case "regret":
				delta = -0.06
			}
			newConf := math.Round(clampFloat(oldConf+delta, 0.35, 0.99)*100) / 100
			actualDelta := math.Round((newConf-oldConf)*100) / 100
			p.Confidence = newConf
			if rec.MemoryID != "" {
				p.EvidenceMemoryIDs = cleanStrings(append(p.EvidenceMemoryIDs, rec.MemoryID))
			}
			if savedP, err := r.UpsertPrinciple(ctx, p); err == nil {
				updatedPrinciples = append(updatedPrinciples, savedP)
				rec.ConfidenceDeltas[pid] = actualDelta
			}
		}
	}

	// Capture retrospective insight or refinement proposal on partial/regret outcomes
	if outcome == "regret" {
		lessonText := fallbackString(rec.Lesson, "事后复盘发现决策前提或风险评估存在盲区，下次同类场景须提高反方审查权重。")
		_, _ = r.AddMemory(ctx, Memory{
			RealmID:    rec.RealmID,
			Kind:       "insight",
			Title:      "决策反悔复盘：" + trimRunes(rec.Title, 40),
			Content:    fmt.Sprintf("原拍板：%s\n复盘教训：%s", rec.Verdict, lessonText),
			Impact:     "high",
			OccurredAt: rec.CalibratedAt,
			EntityIDs:  rec.LinkedEntityIDs,
			Tags:       []string{"决策校准", "反悔复盘"},
			Pinned:     true,
			SourceRef:  "decision_regret:" + rec.ID,
		})
	} else if outcome == "partial" && rec.Lesson != "" {
		_, _, _ = r.EnqueueProposal(ctx, Proposal{
			RealmID:    rec.RealmID,
			Kind:       "principle",
			Title:      "原则边界补充：" + trimRunes(rec.Title, 32),
			Summary:    fmt.Sprintf("回访校准记录「部分偏差」：%s。建议补充为关联原则的适用前提。", rec.Lesson),
			Confidence: 0.80,
			DedupeKey:  "decision_partial:" + rec.ID,
			Payload: map[string]any{
				"realm_id":  rec.RealmID,
				"category":  "heuristic",
				"title":     "边界修正：" + trimRunes(rec.Title, 28),
				"statement": rec.Lesson,
				"rationale": "来自决策回访校准：" + rec.Title,
				"tags":      []string{"回访演化"},
			},
			Provenance: Provenance{
				SourceType:  "decision_calibration",
				SourceID:    rec.ID,
				SourceTitle: rec.Title,
				Quote:       rec.Lesson,
			},
		})
	}

	r.mu.Lock()
	all = r.loadAllDecisions(ctx)
	for i := range all {
		if all[i].ID == rec.ID {
			all[i] = rec
			break
		}
	}
	err := r.saveAllDecisions(ctx, all)
	r.mu.Unlock()
	if err != nil {
		return DecisionRecord{}, nil, err
	}
	return rec, updatedPrinciples, nil
}

// ComputeDecisionStats aggregates real outcome-verified Decision Calibration Accuracy and Principle Evolution curves.
func (r *Repository) ComputeDecisionStats(ctx context.Context, realmRef string) (DecisionCalibrationStats, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return DecisionCalibrationStats{}, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	items, err := r.ListDecisions(ctx, realmID, "")
	if err != nil {
		return DecisionCalibrationStats{}, err
	}
	now := r.now()
	stats := DecisionCalibrationStats{
		TotalDecisions: len(items),
		Evolution:      []PrincipleEvolutionSeries{},
	}
	for _, d := range items {
		switch d.Outcome {
		case "accurate":
			stats.CalibratedCount++
			stats.AccurateCount++
		case "partial":
			stats.CalibratedCount++
			stats.PartialCount++
		case "regret":
			stats.CalibratedCount++
			stats.RegretCount++
		default:
			if dueAt, ok := parseAnyTimestamp(d.ReviewDueAt); ok && !dueAt.After(now) {
				stats.PendingDueCount++
			}
		}
	}
	if stats.CalibratedCount > 0 {
		stats.HasRealCalibration = true
		weighted := float64(stats.AccurateCount) + 0.5*float64(stats.PartialCount)
		stats.AccuracyRate = math.Round((weighted / float64(stats.CalibratedCount)) * 100)
	}

	// Build Principle confidence evolution series
	principles, _ := r.ListPrinciples(ctx, realmID, true)
	// Sort chronological calibrated decisions oldest -> newest
	calibrated := make([]DecisionRecord, 0, stats.CalibratedCount)
	for _, d := range items {
		if d.Outcome != "" && d.Outcome != "pending" {
			calibrated = append(calibrated, d)
		}
	}
	sort.Slice(calibrated, func(i, j int) bool {
		return calibrated[i].CalibratedAt < calibrated[j].CalibratedAt
	})

	seriesList := make([]PrincipleEvolutionSeries, 0, len(principles))
	for _, p := range principles {
		if !p.Active {
			continue
		}
		totalDelta := 0.0
		var events []DecisionRecord
		for _, d := range calibrated {
			if delta, ok := d.ConfidenceDeltas[p.ID]; ok {
				totalDelta += delta
				events = append(events, d)
			} else if containsString(d.LinkedPrincipleIDs, p.ID) {
				events = append(events, d)
			}
		}
		curr := p.Confidence
		if curr <= 0 {
			curr = 0.80
		}
		initial := math.Round(clampFloat(curr-totalDelta, 0.35, 0.99)*100) / 100
		pts := make([]ConfidenceSnapshot, 0, len(events)+1)
		pts = append(pts, ConfidenceSnapshot{
			Timestamp:  p.CreatedAt,
			Confidence: initial,
		})
		running := initial
		for _, d := range events {
			delta := d.ConfidenceDeltas[p.ID]
			running = math.Round(clampFloat(running+delta, 0.35, 0.99)*100) / 100
			pts = append(pts, ConfidenceSnapshot{
				Timestamp:  d.CalibratedAt,
				Confidence: running,
				DecisionID: d.ID,
				Outcome:    d.Outcome,
				Delta:      delta,
			})
		}
		if len(events) > 0 || p.Category == "redline" || p.EvidenceCount > 0 {
			seriesList = append(seriesList, PrincipleEvolutionSeries{
				PrincipleID:       p.ID,
				Title:             p.Title,
				Category:          p.Category,
				CurrentConfidence: curr,
				InitialConfidence: initial,
				Delta:             math.Round((curr-initial)*100) / 100,
				VerifiedCount:     len(events) + p.EvidenceCount,
				Points:            pts,
			})
		}
	}
	sort.SliceStable(seriesList, func(i, j int) bool {
		if len(seriesList[i].Points) != len(seriesList[j].Points) {
			return len(seriesList[i].Points) > len(seriesList[j].Points)
		}
		return seriesList[i].CurrentConfidence > seriesList[j].CurrentConfidence
	})
	if len(seriesList) > 6 {
		seriesList = seriesList[:6]
	}
	stats.Evolution = seriesList
	return stats, nil
}

func containsString(items []string, target string) bool {
	for _, it := range items {
		if it == target {
			return true
		}
	}
	return false
}
