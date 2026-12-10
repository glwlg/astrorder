package noosphere

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"astrorder.dev/app-server/internal/llmcompat"
)

var chineseSearchStopwords = map[string]struct{}{
	"我们": {}, "一个": {}, "可以": {}, "问题": {}, "需要": {},
	"目前": {}, "进行": {}, "相关": {}, "已经": {}, "这个": {},
	"那个": {}, "还是": {}, "如果": {}, "因为": {}, "所以": {},
	"情况": {}, "东西": {}, "方面": {},
}

func isChineseStopword(tok string) bool {
	_, ok := chineseSearchStopwords[tok]
	return ok
}

// tokenizeHybrid extracts both ASCII words and CJK bigrams/trigrams (excluding common Chinese
// stopwords) so Chinese queries match reliably without noisy false positives.
func tokenizeHybrid(text string) []string {
	clean := strings.TrimSpace(strings.ToLower(text))
	if clean == "" {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, 24)
	add := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" || len([]rune(tok)) < 2 {
			return
		}
		if isChineseStopword(tok) {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}

	var asciiBuf []rune
	var cjkRun []rune
	flushASCII := func() {
		if len(asciiBuf) >= 2 {
			add(string(asciiBuf))
		}
		asciiBuf = asciiBuf[:0]
	}
	flushCJK := func() {
		n := len(cjkRun)
		if n >= 2 {
			if n <= 8 {
				add(string(cjkRun))
			}
			for i := 0; i < n-1; i++ {
				add(string(cjkRun[i : i+2]))
				if i+3 <= n {
					add(string(cjkRun[i : i+3]))
				}
			}
		}
		cjkRun = cjkRun[:0]
	}

	for _, r := range clean {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			cjkRun = append(cjkRun, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushCJK()
			asciiBuf = append(asciiBuf, r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return out
}

func scoreTextHybrid(haystack string, queryLower string, tokens []string) float64 {
	if haystack == "" {
		return 0
	}
	lower := strings.ToLower(haystack)
	score := 0.0
	if queryLower != "" && len([]rune(queryLower)) >= 2 && !isChineseStopword(queryLower) && strings.Contains(lower, queryLower) {
		score += 4.5
	}
	matched := 0
	validTokens := 0
	for _, tok := range tokens {
		if isChineseStopword(tok) {
			continue
		}
		validTokens++
		if strings.Contains(lower, tok) {
			matched++
			w := 1.0
			if len([]rune(tok)) >= 3 {
				w = 1.45
			}
			score += w
		}
	}
	if validTokens > 0 && matched > 0 {
		coverage := float64(matched) / float64(validTokens)
		score += coverage * 2.5
	}
	return score
}

// HybridSearch executes Engine 4: Temporal Causal Graph-RAG over Star Map Entities (including IsSelf),
// weighted 1~2 hop Relations, time-decayed Memories, Principles, and formal Decisions.
func (r *Repository) HybridSearch(ctx context.Context, req GraphRAGRequest) (GraphRAGResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return GraphRAGResponse{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return GraphRAGResponse{
			OK:         true,
			RealmID:    realmID,
			Entities:   []GraphRAGEntityHit{},
			Memories:   []GraphRAGMemoryHit{},
			Principles: []Principle{},
			Decisions:  []DecisionRecord{},
			Relations:  []Relation{},
		}, nil
	}
	maxHops := req.MaxHops
	if maxHops <= 0 || maxHops > 2 {
		maxHops = 2
	}
	limit := req.Limit
	if limit <= 0 || limit > 25 {
		limit = 10
	}

	tokens := tokenizeHybrid(query)
	queryLower := strings.ToLower(query)

	entities, _ := r.ListEntities(ctx, realmID)
	relations, _ := r.ListRelations(ctx, realmID)
	memories, _ := r.ListMemories(ctx, realmID, 200)
	principles, _ := r.ListPrinciples(ctx, realmID, true)
	decisions := r.loadAllDecisions(ctx)

	// Best-effort FTS5 BM25 + Vector Cosine boost signals (graceful fallback if unconfigured/blocked)
	l1Allowed := map[string]bool{"entity": true, "memory": true, "principle": true}
	ftsEntityBoost := map[string]float64{}
	ftsMemoryBoost := map[string]float64{}
	ftsPrincipleBoost := map[string]float64{}
	if ftsRows, ok := r.searchFTS5Ranked(ctx, query, realmID, l1Allowed, 60); ok {
		for idx, row := range ftsRows {
			boost := 3.0 / (1.0 + float64(idx)*0.25)
			switch row.itemType {
			case "entity":
				if ftsEntityBoost[row.itemID] == 0 {
					ftsEntityBoost[row.itemID] = boost
				}
			case "memory":
				if ftsMemoryBoost[row.itemID] == 0 {
					ftsMemoryBoost[row.itemID] = boost
				}
			case "principle":
				if ftsPrincipleBoost[row.itemID] == 0 {
					ftsPrincipleBoost[row.itemID] = boost
				}
			}
		}
	}

	vecEntityBoost := map[string]float64{}
	vecMemoryBoost := map[string]float64{}
	vecPrincipleBoost := map[string]float64{}
	var targetRealm *Realm
	if realmID != "" {
		realmMap := r.loadRealmMap(ctx)
		targetRealm = realmMap[realmID]
	}
	if qVec, embCfg, safety, ok := r.queryEmbeddingVector(ctx, targetRealm, query); ok && r.store != nil && r.store.DB() != nil {
		if rows, err := loadEmbeddingsForModel(ctx, r.store.DB(), embCfg.Model, realmID, l1Allowed); err == nil {
			var realmMap map[string]*Realm
			if realmID == "" && !safety.SafeForSensitive {
				realmMap = r.loadRealmMap(ctx)
			}
			for _, row := range rows {
				if realmID == "" && !safety.SafeForSensitive && row.realmID != "" {
					if RealmRequiresSensitivityGuard(ctx, r.store, realmMap[row.realmID], "") {
						continue
					}
				}
				sim := float64(llmcompat.DotProduct(qVec, row.vector))
				if sim < recallMinCosine {
					continue
				}
				boost := sim * 5.0
				switch row.itemType {
				case "entity":
					vecEntityBoost[row.itemID] = boost
				case "memory":
					vecMemoryBoost[row.itemID] = boost
				case "principle":
					vecPrincipleBoost[row.itemID] = boost
				}
			}
		}
	}

	entByID := make(map[string]Entity, len(entities))
	for _, e := range entities {
		entByID[e.ID] = e
	}

	// Build adjacency list for multi-hop graph diffusion
	type adjEdge struct {
		rel     Relation
		otherID string
	}
	adj := make(map[string][]adjEdge, len(entities))
	for _, rel := range relations {
		if _, ok := entByID[rel.FromID]; !ok {
			continue
		}
		if _, ok := entByID[rel.ToID]; !ok {
			continue
		}
		adj[rel.FromID] = append(adj[rel.FromID], adjEdge{rel: rel, otherID: rel.ToID})
		adj[rel.ToID] = append(adj[rel.ToID], adjEdge{rel: rel, otherID: rel.FromID})
	}

	// Step 1: Direct lexical + alias + tag + summary + attribute scoring (Hop 0, including IsSelf)
	type accumHit struct {
		entity   Entity
		score    float64
		hop      int
		reasons  []string
		viaNames []string
	}
	hits := make(map[string]*accumHit)

	for _, e := range entities {
		score := 0.0
		reasons := make([]string, 0, 3)
		nameLower := strings.ToLower(e.Name)
		if nameLower != "" && (strings.Contains(queryLower, nameLower) || strings.Contains(nameLower, queryLower)) {
			score += 8.0
			reasons = append(reasons, "实体直命中")
		}
		for _, alias := range e.Aliases {
			al := strings.ToLower(strings.TrimSpace(alias))
			if al != "" && (strings.Contains(queryLower, al) || strings.Contains(al, queryLower)) {
				score += 6.5
				reasons = append(reasons, "别名命中:"+alias)
				break
			}
		}
		attrText := ""
		if len(e.Attributes) > 0 {
			for k, v := range e.Attributes {
				if v != nil {
					attrText += " " + k + " " + fmt.Sprintf("%v", v)
				}
			}
		}
		metaText := e.Name + " " + e.Summary + " " + e.LinkedProject + " " + strings.Join(e.Tags, " ") + " " + strings.Join(e.Aliases, " ") + " " + strings.Join(e.LinkedPaths, " ") + attrText
		if s := scoreTextHybrid(metaText, queryLower, tokens); s > 0.8 {
			score += s * 1.15
			if len(reasons) == 0 {
				reasons = append(reasons, "语义与标签命中")
			}
		}
		if vb := vecEntityBoost[e.ID]; vb > 0 {
			score += vb
			reasons = append(reasons, "向量语义命中")
		}
		if fb := ftsEntityBoost[e.ID]; fb > 0 {
			score += fb * 0.65
			if len(reasons) == 0 {
				reasons = append(reasons, "全文 BM25 命中")
			}
		}
		if score > 1.2 {
			score += float64(maxInt(1, e.Importance)) * 0.25
			hits[e.ID] = &accumHit{
				entity:  e,
				score:   score,
				hop:     0,
				reasons: reasons,
			}
		}
	}

	// Step 2: Weighted 1~2 hop graph diffusion so semantically adjacent nodes surface
	// (avoid diffusing through IsSelf at hop >= 1 to prevent hub explosion across unrelated nodes)
	frontier := make([]string, 0, len(hits))
	for id := range hits {
		frontier = append(frontier, id)
	}
	for hop := 1; hop <= maxHops && len(frontier) > 0; hop++ {
		nextFrontier := make([]string, 0)
		attenuation := 0.46
		if hop == 2 {
			attenuation = 0.24
		}
		for _, srcID := range frontier {
			srcHit := hits[srcID]
			if srcHit == nil {
				continue
			}
			for _, edge := range adj[srcID] {
				neighbor, ok := entByID[edge.otherID]
				if !ok {
					continue
				}
				if neighbor.IsSelf && hop >= 1 {
					continue
				}
				wFactor := 0.7 + float64(maxInt(1, edge.rel.Weight))*0.12
				propagated := srcHit.score * attenuation * wFactor
				if propagated < 0.75 {
					continue
				}
				label := fallbackString(edge.rel.Label, edge.rel.Rel)
				if existing, ok := hits[neighbor.ID]; ok {
					existing.score += propagated * 0.35
					if hop < existing.hop {
						existing.hop = hop
					}
				} else {
					hits[neighbor.ID] = &accumHit{
						entity:   neighbor,
						score:    propagated,
						hop:      hop,
						reasons:  []string{fmt.Sprintf("%d跳图谱扩散（%s）", hop, label)},
						viaNames: []string{srcHit.entity.Name},
					}
					nextFrontier = append(nextFrontier, neighbor.ID)
				}
			}
		}
		frontier = nextFrontier
	}

	entityHits := make([]GraphRAGEntityHit, 0, len(hits))
	for _, h := range hits {
		entityHits = append(entityHits, GraphRAGEntityHit{
			Entity:   h.entity,
			Score:    math.Round(h.score*100) / 100,
			Hop:      h.hop,
			Reasons:  h.reasons,
			ViaNames: h.viaNames,
		})
	}
	sort.SliceStable(entityHits, func(i, j int) bool {
		if entityHits[i].Score != entityHits[j].Score {
			return entityHits[i].Score > entityHits[j].Score
		}
		return entityHits[i].Hop < entityHits[j].Hop
	})
	if len(entityHits) > limit {
		entityHits = entityHits[:limit]
	}

	matchedEntMap := make(map[string]float64, len(entityHits))
	for _, eh := range entityHits {
		matchedEntMap[eh.Entity.ID] = eh.Score
	}

	// Step 3: Collect connecting relations among top retrieved entities
	matchedRels := make([]Relation, 0, 16)
	for _, rel := range relations {
		_, a := matchedEntMap[rel.FromID]
		_, b := matchedEntMap[rel.ToID]
		if a && b {
			matchedRels = append(matchedRels, rel)
		}
	}

	// Step 4: Score Memories with lexical + graph entity linkage + temporal decay
	now := r.now()
	memHits := make([]GraphRAGMemoryHit, 0, limit)
	for _, m := range memories {
		if isSupersededMemory(m) {
			continue
		}
		txt := m.Title + " " + m.Content + " " + strings.Join(m.Tags, " ")
		sc := scoreTextHybrid(txt, queryLower, tokens)
		reason := ""
		if sc > 0 {
			reason = "语义命中"
		}
		if vb := vecMemoryBoost[m.ID]; vb > 0 {
			sc += vb
			if reason == "" {
				reason = "向量语义命中"
			}
		}
		if fb := ftsMemoryBoost[m.ID]; fb > 0 {
			sc += fb * 0.65
			if reason == "" {
				reason = "全文 BM25 命中"
			}
		}
		for _, eid := range m.EntityIDs {
			if es, ok := matchedEntMap[eid]; ok {
				sc += math.Min(4.0, es*0.45)
				if reason == "" {
					reason = "关联星体图谱命中"
				}
			}
		}
		for _, eh := range entityHits {
			if eh.Hop <= 1 && eh.Entity.Name != "" && strings.Contains(txt, eh.Entity.Name) {
				sc += 2.2
				if reason == "" {
					reason = "提及关联星体：" + eh.Entity.Name
				}
			}
		}
		if sc < 1.1 {
			continue
		}
		// Temporal decay + high-impact boost
		ageDays := 30.0
		if ts, ok := parseAnyTimestamp(fallbackString(m.OccurredAt, m.CreatedAt)); ok {
			ageDays = math.Max(0, now.Sub(ts).Hours()/24.0)
		}
		decay := 0.55 + 0.45*math.Exp(-ageDays/90.0)
		impactMul := 1.0
		if m.Impact == "high" || m.Kind == "decision" {
			impactMul = 1.25
		}
		memHits = append(memHits, GraphRAGMemoryHit{
			Memory: m,
			Score:  math.Round(sc*decay*impactMul*100) / 100,
			Reason: reason,
		})
	}
	sort.SliceStable(memHits, func(i, j int) bool {
		return memHits[i].Score > memHits[j].Score
	})
	if len(memHits) > limit {
		memHits = memHits[:limit]
	}

	// Step 5: Match Principles (always surface high-confidence redlines + topically relevant ones)
	type scoredPri struct {
		p Principle
		s float64
	}
	scoredPris := make([]scoredPri, 0, len(principles))
	for _, p := range principles {
		if !p.Active {
			continue
		}
		sc := scoreTextHybrid(p.Title+" "+p.Statement, queryLower, tokens)
		if vb := vecPrincipleBoost[p.ID]; vb > 0 {
			sc += vb
		}
		if fb := ftsPrincipleBoost[p.ID]; fb > 0 {
			sc += fb * 0.65
		}
		if p.Category == "redline" {
			sc += 1.4
		}
		if sc > 1.2 {
			scoredPris = append(scoredPris, scoredPri{p: p, s: sc + p.Confidence})
		}
	}
	sort.SliceStable(scoredPris, func(i, j int) bool { return scoredPris[i].s > scoredPris[j].s })
	matchedPris := make([]Principle, 0, 6)
	for i := 0; i < len(scoredPris) && i < 6; i++ {
		matchedPris = append(matchedPris, scoredPris[i].p)
	}

	// Step 6: Match historical formal Decisions
	matchedDecs := make([]DecisionRecord, 0, 6)
	for _, d := range decisions {
		if realmID != "" && d.RealmID != "" && d.RealmID != realmID {
			continue
		}
		sc := scoreTextHybrid(d.Title+" "+d.Verdict+" "+d.Lesson, queryLower, tokens)
		for _, eid := range d.LinkedEntityIDs {
			if _, ok := matchedEntMap[eid]; ok {
				sc += 2.5
			}
		}
		if sc > 1.5 {
			matchedDecs = append(matchedDecs, d)
			if len(matchedDecs) >= 6 {
				break
			}
		}
	}

	summary := fmt.Sprintf("图谱检索命中 %d 个关联节点（含多跳扩展）、%d 条记忆、%d 条原则与 %d 条历史决策。",
		len(entityHits), len(memHits), len(matchedPris), len(matchedDecs))

	return GraphRAGResponse{
		OK:         true,
		RealmID:    realmID,
		Query:      query,
		Tokens:     tokens,
		Entities:   entityHits,
		Memories:   memHits,
		Principles: matchedPris,
		Decisions:  matchedDecs,
		Relations:  matchedRels,
		Summary:    summary,
	}, nil
}

// ComputeEntityPulse builds a living reliability, temperature, and two-way leverage dossier
// for a specific Star Map entity (accepting ID, source_ref, name, or alias) strictly isolated to its Realm.
func (r *Repository) ComputeEntityPulse(ctx context.Context, entityQuery string) (EntityPulse, error) {
	return r.ComputeEntityPulseInRealm(ctx, "", entityQuery)
}

// ComputeEntityPulseInRealm computes EntityPulse scoped to an optional Realm hint when resolving by name/ref,
// and strictly isolates Decisions and Live Sessions to target.RealmID so cross-realm signals never leak.
func (r *Repository) ComputeEntityPulseInRealm(ctx context.Context, realmRef, entityQuery string) (EntityPulse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return EntityPulse{}, err
	}
	realmHint := r.ResolveRealmID(ctx, realmRef)
	candidates, _ := r.ListEntities(ctx, realmHint)
	found, ok := resolveEntityByRefOrName(candidates, entityQuery)
	if !ok && realmHint == "" {
		allEntities, _ := r.ListEntities(ctx, "")
		found, ok = resolveEntityByRefOrName(allEntities, entityQuery)
	}
	if !ok {
		return EntityPulse{}, fmt.Errorf("%w: 未找到星体：%s", ErrNotFound, entityQuery)
	}
	target := &found

	var targetRealm *Realm
	var matchedSpecs []matchedProjectSpec
	if realms, err := r.ListRealms(ctx); err == nil {
		for i := range realms {
			if realms[i].ID == target.RealmID {
				cp := realms[i]
				targetRealm = &cp
				matchedSpecs = r.findMatchedProjects(ctx, cp)
				break
			}
		}
	}
	domain := realmDomainKind(targetRealm, target.RealmID)

	loopsResp, _ := r.ComputeOpenLoops(ctx, target.RealmID)
	memories, _ := r.ListMemories(ctx, target.RealmID, 200)
	decisions := r.loadAllDecisions(ctx)
	var rawSessions []map[string]any
	if r.store != nil {
		rawSessions, _ = r.store.ListSessions(ctx, "")
	}
	now := r.now()

	nameLower := strings.ToLower(strings.TrimSpace(target.Name))
	aliasesLower := make([]string, 0, len(target.Aliases)+1)
	if nameLower != "" {
		aliasesLower = append(aliasesLower, nameLower)
	}
	for _, al := range target.Aliases {
		if s := strings.ToLower(strings.TrimSpace(al)); s != "" {
			aliasesLower = append(aliasesLower, s)
		}
	}
	matchesText := func(txt string) bool {
		if txt == "" {
			return false
		}
		l := strings.ToLower(txt)
		for _, a := range aliasesLower {
			if len([]rune(a)) >= 2 && strings.Contains(l, a) {
				return true
			}
		}
		return false
	}

	pulse := EntityPulse{
		EntityID:           target.ID,
		EntityName:         target.Name,
		EntityKind:         target.Kind,
		ReliabilityScore:   100,
		DaysSinceLastTouch: 999,
		Timeline:           make([]EntityTimelineItem, 0, 12),
		ComputedAt:         r.nowRFC3339(),
	}

	var lastTouch time.Time
	recordTouch := func(tsStr string) {
		if ts, ok := parseAnyTimestamp(tsStr); ok {
			if ts.After(lastTouch) {
				lastTouch = ts
			}
		}
	}
	recordTouch(target.UpdatedAt)

	// 1. Open Loops (already scoped to target.RealmID)
	allLoops := make([]OpenLoop, 0, len(loopsResp.OwedToMe)+len(loopsResp.MyCommitments)+len(loopsResp.StalledLoops))
	allLoops = append(allLoops, loopsResp.OwedToMe...)
	allLoops = append(allLoops, loopsResp.MyCommitments...)
	allLoops = append(allLoops, loopsResp.StalledLoops...)

	for _, lp := range allLoops {
		hit := lp.EntityID == target.ID || matchesText(lp.Counterparty) || matchesText(lp.Title) || matchesText(lp.EntityName)
		if !hit {
			continue
		}
		recordTouch(lp.CreatedAt)
		switch lp.Category {
		case "owed_to_me":
			pulse.OwedToMeCount++
			if lp.OverdueDays > 0 {
				pulse.OverdueCount++
			}
		case "my_commitments":
			pulse.IOweCount++
		case "stalled_loops":
			if lp.OverdueDays > 0 || lp.StalledDays >= 5 {
				pulse.OverdueCount++
			}
		}
		pulse.Timeline = append(pulse.Timeline, EntityTimelineItem{
			Date:   datePrefix(lp.CreatedAt, now.Format("2006-01-02")),
			Kind:   "loop",
			Title:  lp.Title,
			Detail: lp.StatusLabel,
			Status: lp.Severity,
		})
	}

	// 2. Formal Decisions (STRICTLY filtered by target.RealmID!)
	accurateDecs := 0
	regretDecs := 0
	for _, d := range decisions {
		if target.RealmID != "" && d.RealmID != "" && d.RealmID != target.RealmID {
			continue
		}
		hit := false
		for _, eid := range d.LinkedEntityIDs {
			if eid == target.ID {
				hit = true
				break
			}
		}
		if !hit && !matchesText(d.Title+" "+d.Verdict) {
			continue
		}
		pulse.RelatedDecisionsCount++
		recordTouch(d.DecidedAt)
		if d.Outcome == "accurate" {
			accurateDecs++
		} else if d.Outcome == "regret" {
			regretDecs++
		}
		pulse.Timeline = append(pulse.Timeline, EntityTimelineItem{
			Date:   datePrefix(d.DecidedAt, now.Format("2006-01-02")),
			Kind:   "decision",
			Title:  d.Title,
			Detail: d.Verdict,
			Status: d.Outcome,
		})
	}

	// 3. Memories & Meetings (already scoped to target.RealmID)
	for _, m := range memories {
		if isSupersededMemory(m) {
			continue
		}
		hit := false
		for _, eid := range m.EntityIDs {
			if eid == target.ID {
				hit = true
				break
			}
		}
		if !hit && !matchesText(m.Title+" "+m.Content) {
			continue
		}
		recordTouch(fallbackString(m.OccurredAt, m.CreatedAt))
		if m.Provenance.SourceType == "meeting" {
			pulse.RecentMeetingsCount++
		}
		pulse.Timeline = append(pulse.Timeline, EntityTimelineItem{
			Date:   datePrefix(fallbackString(m.OccurredAt, m.CreatedAt), now.Format("2006-01-02")),
			Kind:   "memory",
			Title:  m.Title,
			Detail: trimRunes(m.Content, 80),
			Status: m.Impact,
		})
	}

	// 4. Live Sessions (STRICTLY scoped to target realm's workspaces/tags to prevent cross-realm leakage)
	projLower := strings.ToLower(strings.TrimSpace(target.LinkedProject))
	for _, s := range rawSessions {
		if eph, _ := s["ephemeral"].(bool); eph {
			continue
		}
		if arch, _ := s["archived"].(bool); arch {
			continue
		}
		projName, _ := s["project_name"].(string)
		wsPath, _ := s["workspace"].(string)
		title, _ := s["title"].(string)
		updatedAt, _ := s["updated_at"].(string)

		if targetRealm != nil {
			if domain != "work" {
				if !sessionMatchesRealmProjects(projName, wsPath, matchedSpecs) {
					continue
				}
			} else {
				if IsManagedNoosphereWorkspace(wsPath) && !sessionMatchesRealmProjects(projName, wsPath, matchedSpecs) {
					continue
				}
				if r.store != nil {
					resolvedProj := ResolveProjectContextFromStore(ctx, r.store, projName, "", wsPath)
					if otherRm, ok := r.ResolveRealmForProject(ctx, resolvedProj.ProjectName, resolvedProj.Tags, wsPath); ok && otherRm.ID != targetRealm.ID {
						continue
					}
					if len(matchedSpecs) > 0 && !sessionMatchesRealmProjects(projName, wsPath, matchedSpecs) {
						if projLower == "" || strings.ToLower(strings.TrimSpace(projName)) != projLower {
							continue
						}
					}
				}
			}
		}

		if (projLower != "" && strings.ToLower(strings.TrimSpace(projName)) == projLower) || matchesText(title+" "+projName) {
			pulse.RelatedSessionsCount++
			recordTouch(updatedAt)
		}
	}

	// Compute Reliability Score (evidence-backed)
	totalSignals := pulse.OwedToMeCount + pulse.RelatedDecisionsCount + pulse.RecentMeetingsCount
	if totalSignals > 0 {
		pulse.HasReliabilityEvidence = true
		score := 92
		score -= pulse.OverdueCount * 16
		score -= maxInt(0, pulse.OwedToMeCount-pulse.OverdueCount) * 4
		score += accurateDecs * 4
		score -= regretDecs * 10
		if target.Status == "blocked" {
			score -= 18
		} else if target.Status == "watch" {
			score -= 8
		}
		if score < 25 {
			score = 25
		}
		if score > 100 {
			score = 100
		}
		pulse.ReliabilityScore = score
	}

	// Compute Interaction Temperature
	if !lastTouch.IsZero() {
		days := int(math.Max(0, math.Floor(now.Sub(lastTouch).Hours()/24.0)))
		pulse.DaysSinceLastTouch = days
		switch {
		case days <= 3:
			pulse.Temperature = "hot"
		case days <= 10:
			pulse.Temperature = "warm"
		case days <= 25:
			pulse.Temperature = "cool"
		default:
			pulse.Temperature = "silent"
		}
	} else {
		pulse.Temperature = "silent"
		pulse.DaysSinceLastTouch = 30
	}

	// Realm-aware Risk tag & relationship guidance
	pulse.RiskTag, pulse.RelationshipHint = buildEntityPulseGuidance(domain, target, pulse)

	sort.SliceStable(pulse.Timeline, func(i, j int) bool {
		return pulse.Timeline[i].Date > pulse.Timeline[j].Date
	})
	if len(pulse.Timeline) > 10 {
		pulse.Timeline = pulse.Timeline[:10]
	}

	return pulse, nil
}

func buildEntityPulseGuidance(domain string, target *Entity, pulse EntityPulse) (string, string) {
	switch domain {
	case "life":
		switch {
		case pulse.IOweCount > 0:
			return "待兑现约定", fmt.Sprintf("还有 %d 项个人约定待安排，找个轻松的时段尽快兑现吧。", pulse.IOweCount)
		case pulse.OverdueCount > 0 || target.Status == "blocked":
			return "需留意安排", fmt.Sprintf("有 %d 项相关生活事项临近或滞后，顺手确认一下时间安排。", maxInt(1, pulse.OverdueCount))
		case pulse.Temperature == "hot":
			return "近期常联系", "最近互动很频繁，保持轻松自在的相处节奏就好。"
		case pulse.Temperature == "silent" && target.Importance >= 4:
			return "好久没联系", fmt.Sprintf("已有 %d 天没有新的互动记录了，方便时可以发句消息问候一下。", pulse.DaysSinceLastTouch)
		default:
			return "", "相处节奏自然平稳，按日常心意保持联系即可。"
		}

	case "invest":
		switch {
		case pulse.OverdueCount > 0 || target.Status == "blocked":
			return "风控关注", fmt.Sprintf("关联存在 %d 项风险或待复盘事项，请核对止损位与逻辑假设。", maxInt(1, pulse.OverdueCount))
		case pulse.IOweCount > 0:
			return "待复盘跟踪", fmt.Sprintf("有 %d 项既定复盘观察项待核验，收盘后抽空更新结论。", pulse.IOweCount)
		case pulse.Temperature == "hot":
			return "高频跟踪", "近期关注度较高，注意区分有效基本面信号与盘面噪音。"
		case pulse.Temperature == "silent" && target.Importance >= 4:
			return "长期静默观察", fmt.Sprintf("已 %d 天未更新跟踪记录，若仍在核心观察池建议做一次定期检视。", pulse.DaysSinceLastTouch)
		default:
			return "", "标的/主题运行在常规观察节奏内，按既定纪律跟踪。"
		}

	default: // work & custom
		switch {
		case pulse.OverdueCount >= 2 || target.Status == "blocked":
			return "高逾期风险", fmt.Sprintf("当前存在 %d 项逾期/卡点，建议明确交付底线时间并要求阶段产物。", maxInt(1, pulse.OverdueCount))
		case pulse.OverdueCount == 1:
			return "需跟进履约", "有 1 项待交付承诺已逾期，建议直接发温和催办口径锁定节点。"
		case pulse.IOweCount > 0:
			return "我方待反馈", fmt.Sprintf("我方尚有 %d 项未闭环承诺，建议优先给出明确结论或预期。", pulse.IOweCount)
		case pulse.Temperature == "hot":
			return "高频活跃", "近期协作节奏紧密，重点守住既定里程碑与安全红线。"
		case pulse.Temperature == "silent" && target.Importance >= 4:
			return "核心节点沉默", fmt.Sprintf("已 %d 天未见互动记录，若仍在关键路径上建议主动对齐一次状态。", pulse.DaysSinceLastTouch)
		default:
			return "", "关系推进平稳，保持常规节律追踪。"
		}
	}
}

func datePrefix(ts, fallback string) string {
	s := strings.TrimSpace(ts)
	if len(s) >= 10 {
		return s[:10]
	}
	return fallback
}
