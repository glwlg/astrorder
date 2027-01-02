package noosphere

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

func (r *Repository) loadAllDreamRuns(ctx context.Context) []DreamRunSummary {
	var all []DreamRunSummary
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefDreamRuns, &all)
	}
	if all == nil {
		return []DreamRunSummary{}
	}
	return all
}

// ListDreamRuns returns recent Nightly Consolidation / Dreaming summaries.
func (r *Repository) ListDreamRuns(ctx context.Context, realmRef string, limit int) ([]DreamRunSummary, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	all := r.loadAllDreamRuns(ctx)
	out := make([]DreamRunSummary, 0, len(all))
	for _, d := range all {
		if realmID != "" && d.RealmID != "" && d.RealmID != realmID {
			continue
		}
		out = append(out, d)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (r *Repository) saveDreamRun(ctx context.Context, run DreamRunSummary) error {
	if r.store == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadAllDreamRuns(ctx)
	next := append([]DreamRunSummary{run}, all...)
	if len(next) > maxDreamRuns {
		next = next[:maxDreamRuns]
	}
	return r.writeJSON(ctx, PrefDreamRuns, next)
}

// RunDreamCycle executes the V3 Nightly Consolidation ("Dreaming") engine:
// 1. Incremental assimilation with noise filtering across meetings, todos, and sessions;
// 2. Cross-entity latent relation discovery (co-occurring entities not yet linked in the graph);
// 3. Principle drift & conflict detection from recent regret/partial decision calibrations;
// 4. Optional morning battle briefing warm-up.
// All discoveries go cleanly through the Proposal gate (zero unverified vault pollution).
func (r *Repository) RunDreamCycle(ctx context.Context, httpClient *http.Client, req DreamRunRequest) (DreamRunSummary, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return DreamRunSummary{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" {
		realmID = "realm_work"
	}
	trigger := strings.ToLower(strings.TrimSpace(req.Trigger))
	if trigger != "scheduled" {
		trigger = "manual"
	}
	since := strings.TrimSpace(req.Since)
	if since == "" {
		since = "48h"
	}

	// Step 1: Run sensory assimilation sweep
	assimRes, err := r.assimilateWithClient(ctx, httpClient, AssimilateRequest{
		RealmID: realmID,
		Since:   since,
		Limit:   12,
	})
	if err != nil {
		return DreamRunSummary{}, err
	}

	proposals := make([]Proposal, 0, len(assimRes.Proposals)+8)
	proposals = append(proposals, assimRes.Proposals...)
	highlights := make([]string, 0, 6)
	if assimRes.CreatedProposals > 0 {
		highlights = append(highlights, fmt.Sprintf("同步提炼 %d 条待确认记忆", assimRes.CreatedProposals))
	}

	// Step 2: Latent Cross-Entity Relation Discovery
	latentFound := 0
	entities, _ := r.ListEntities(ctx, realmID)
	relations, _ := r.ListRelations(ctx, realmID)
	memories, _ := r.ListMemories(ctx, realmID, 120)

	existingEdges := map[string]bool{}
	for _, rel := range relations {
		existingEdges[unorderedPairKey(rel.FromID, rel.ToID)] = true
	}
	entByID := make(map[string]Entity, len(entities))
	for _, e := range entities {
		entByID[e.ID] = e
	}

	type pairStat struct {
		a, b         string
		count        int
		focusedCount int
		sample       string
	}
	pairCounts := map[string]*pairStat{}
	for _, m := range memories {
		if isSupersededMemory(m) || isSystemAuditMemory(m) {
			continue
		}
		ids := cleanStrings(m.EntityIDs)
		if len(ids) == 0 {
			ids = matchMentionedEntityIDs(m.Title+" "+m.Content, entities)
		}
		nonSelf := make([]string, 0, len(ids))
		seenInMem := map[string]bool{}
		for _, id := range ids {
			if seenInMem[id] {
				continue
			}
			ent, ok := entByID[id]
			if !ok || ent.IsSelf {
				continue
			}
			seenInMem[id] = true
			nonSelf = append(nonSelf, id)
		}
		// Require focused memories mentioning 2..3 entities so broad notes or grab-bag logs
		// never explode unrelated pairwise links.
		if len(nonSelf) < 2 || len(nonSelf) > 3 {
			continue
		}
		isFocused := len(nonSelf) <= 3
		for i := 0; i < len(nonSelf); i++ {
			ea := entByID[nonSelf[i]]
			for j := i + 1; j < len(nonSelf); j++ {
				eb := entByID[nonSelf[j]]
				pk := unorderedPairKey(ea.ID, eb.ID)
				if existingEdges[pk] {
					continue
				}
				st, ok := pairCounts[pk]
				if !ok {
					st = &pairStat{a: ea.ID, b: eb.ID, sample: m.Title}
					pairCounts[pk] = st
				}
				st.count++
				if isFocused {
					st.focusedCount++
				}
			}
		}
	}

	rankedPairs := make([]*pairStat, 0, len(pairCounts))
	for _, st := range pairCounts {
		ea, eb := entByID[st.a], entByID[st.b]
		// Pure person-to-person co-occurrence requires >= 3 focused (<=3 entities) memories
		// to avoid noisy colleague-in-same-room links.
		if ea.Kind == "person" && eb.Kind == "person" {
			if st.focusedCount >= 3 {
				rankedPairs = append(rankedPairs, st)
			}
			continue
		}
		if st.focusedCount >= 2 {
			rankedPairs = append(rankedPairs, st)
		}
	}
	sort.Slice(rankedPairs, func(i, j int) bool {
		if rankedPairs[i].focusedCount != rankedPairs[j].focusedCount {
			return rankedPairs[i].focusedCount > rankedPairs[j].focusedCount
		}
		return rankedPairs[i].count > rankedPairs[j].count
	})

	for _, st := range rankedPairs {
		if latentFound >= 3 {
			break
		}
		ea, eb := entByID[st.a], entByID[st.b]
		dedupe := "dream:rel:" + unorderedPairKey(ea.ID, eb.ID)
		relLabel := "深度关联"
		conf := 0.78
		if ea.Kind == "person" || eb.Kind == "person" {
			relLabel = "高频协同"
			if ea.Kind == "person" && eb.Kind == "person" {
				conf = 0.72
			}
		}
		title := fmt.Sprintf("新关联：%s ↔ %s", ea.Name, eb.Name)
		summary := fmt.Sprintf("夜间整理发现「%s」与「%s」在 %d 条相关记忆中共同出现（如：%s），建议建立关联。",
			ea.Name, eb.Name, st.count, trimRunes(st.sample, 32))
		saved, created, pErr := r.EnqueueProposal(ctx, Proposal{
			RealmID:    realmID,
			Kind:       "relation",
			Title:      title,
			Summary:    summary,
			Confidence: conf,
			DedupeKey:  dedupe,
			Payload: map[string]any{
				"realm_id": realmID,
				"from_id":  ea.ID,
				"to_id":    eb.ID,
				"rel":      "relates_to",
				"label":    relLabel,
				"weight":   3,
				"note":     summary,
			},
			Provenance: Provenance{
				SourceType:  "nightly_dreamer",
				SourceTitle: st.sample,
			},
		})
		if pErr == nil && created {
			latentFound++
			proposals = append(proposals, saved)
			highlights = append(highlights, title)
		}
	}

	// Step 3: Principle Drift & Conflict Detection from recent calibrated decisions
	conflictsFound := 0
	decisions, _ := r.ListDecisions(ctx, realmID, "calibrated")
	principles, _ := r.ListPrinciples(ctx, realmID, true)
	pByID := make(map[string]Principle, len(principles))
	for _, p := range principles {
		pByID[p.ID] = p
	}
	frictionByPrinciple := map[string][]DecisionRecord{}
	for _, d := range decisions {
		if d.Outcome == "regret" || d.Outcome == "partial" {
			for _, pid := range d.LinkedPrincipleIDs {
				frictionByPrinciple[pid] = append(frictionByPrinciple[pid], d)
			}
		}
	}
	for pid, recs := range frictionByPrinciple {
		if len(recs) < 1 || conflictsFound >= 2 {
			continue
		}
		p, ok := pByID[pid]
		if !ok {
			continue
		}
		dedupe := fmt.Sprintf("dream:drift:%s:%d", pid, len(recs))
		title := fmt.Sprintf("原则复核预警：%s", trimRunes(p.Title, 28))
		summary := fmt.Sprintf("近期有 %d 项关联决策回访出现偏差/反悔（最近：%s），建议复核该原则的适用条件与例外条款。",
			len(recs), trimRunes(recs[0].Title, 30))
		saved, created, pErr := r.EnqueueProposal(ctx, Proposal{
			RealmID:    realmID,
			Kind:       "principle",
			Title:      title,
			Summary:    summary,
			Confidence: 0.82,
			DedupeKey:  dedupe,
			Payload: map[string]any{
				"id":        p.ID,
				"realm_id":  p.RealmID,
				"category":  p.Category,
				"title":     p.Title,
				"statement": p.Statement + "（复核备注：" + fallbackString(recs[0].Lesson, "注意核查边界条件") + "）",
				"rationale": summary,
			},
			Provenance: Provenance{
				SourceType:  "nightly_dreamer",
				SourceID:    recs[0].ID,
				SourceTitle: recs[0].Title,
			},
		})
		if pErr == nil && created {
			conflictsFound++
			proposals = append(proposals, saved)
			highlights = append(highlights, title)
		}
	}

	// Step 4: Optionally warm morning battle briefing (silent cache warm only; never swallows 08:45 delivery)
	briefingWarmed := false
	if req.WarmBriefing {
		if _, bErr := r.GenerateBattleBriefing(ctx, httpClient, GenerateBriefingRequest{
			RealmID:  realmID,
			Kind:     "morning",
			WarmOnly: true,
		}); bErr == nil {
			briefingWarmed = true
			highlights = append(highlights, "已预热次日晨间简报")
		}
	}

	if len(highlights) == 0 {
		highlights = append(highlights, "已完成整理与去重，当前识海星图与原则记录无需更新")
	}

	run := DreamRunSummary{
		ID:                      randomID("dream"),
		RealmID:                 realmID,
		Trigger:                 trigger,
		ScannedSessions:         assimRes.ScannedSessions,
		ScannedMeetings:         assimRes.ScannedMeetings,
		ScannedFeedbacks:        assimRes.ScannedFeedbacks,
		CreatedProposals:        assimRes.CreatedProposals + latentFound + conflictsFound,
		LatentRelationsFound:    latentFound,
		PrincipleConflictsFound: conflictsFound,
		BriefingWarmed:          briefingWarmed,
		Highlights:              highlights,
		Proposals:               proposals,
		RanAt:                   r.nowRFC3339(),
	}

	_ = r.saveDreamRun(ctx, run)
	meta, _ := r.GetMeta(ctx)
	meta.LastDreamedAt = run.RanAt
	if meta.RealmLastDreamedAt == nil {
		meta.RealmLastDreamedAt = map[string]string{}
	}
	meta.RealmLastDreamedAt[realmID] = run.RanAt
	_ = r.SaveMeta(ctx, meta)

	return run, nil
}

func isSystemAuditMemory(m Memory) bool {
	src := strings.ToLower(strings.TrimSpace(m.Provenance.SourceType))
	switch src {
	case "preflight", "auto_preflight", "briefing", "nightly_dreamer", "reflex", "system", "decision_calibration", "warroom":
		return true
	}
	title := strings.TrimSpace(m.Title)
	for _, kw := range []string{
		"预审结论", "审批预审", "晨间简报", "晚间简报", "会前简报", "夜间整理", "复盘简报",
		"待审批接口监听", "网页哨兵", "OA 审批",
	} {
		if strings.Contains(title, kw) {
			return true
		}
	}
	for _, tag := range m.Tags {
		t := strings.TrimSpace(tag)
		if t == "预审" || t == "简报" || t == "自动规则" || t == "哨兵" {
			return true
		}
	}
	return false
}

func unorderedPairKey(a, b string) string {
	if a < b {
		return a + "|" + b
	}
	return b + "|" + a
}
