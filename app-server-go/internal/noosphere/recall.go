package noosphere

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"astrorder.dev/app-server/internal/llmcompat"
)

const (
	recallRRFK        = 60.0
	recallMinCosine   = 0.25
	recallMaxLimit    = 30
	recallDefaultLim  = 8
	recallMaxFTSToken = 28
)

type ftsHitRow struct {
	itemType   string
	itemID     string
	realmID    string
	projectKey string
	bm25       float64
}

// buildSafeFTS5Query converts arbitrary user text (including CJK phrases, slashes, colons,
// dashes, quotes, or FTS5 reserved keywords) into a safe FTS5 MATCH expression by quoting
// every token and joining with OR so syntax errors never occur.
func buildSafeFTS5Query(query string) string {
	clean := strings.TrimSpace(query)
	if clean == "" {
		return ""
	}
	seen := map[string]struct{}{}
	tokens := make([]string, 0, 24)
	addTok := func(raw string) {
		var b strings.Builder
		for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
			if r == '"' || r < 0x20 || r == 0x7f {
				continue
			}
			b.WriteRune(r)
		}
		tok := strings.TrimSpace(b.String())
		if tok == "" {
			return
		}
		if len([]rune(tok)) < 2 {
			return
		}
		if isChineseStopword(tok) {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}

	// 1. Hybrid CJK 2/3-grams + ASCII tokens
	for _, tok := range tokenizeHybrid(clean) {
		addTok(tok)
	}
	// 2. Also split on path/symbol punctuation so code identifiers like "group/eb" or "k8s-oom:v2"
	// emit both their component parts and short alphanumeric terms.
	parts := strings.FieldsFunc(clean, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("/\\:-_.,;()[]{}\"'|+*?!@#%^&=`~<>", r)
	})
	for _, p := range parts {
		addTok(p)
	}
	// 3. Fallback for single-character CJK or alphanumeric queries if no >=2-char token was extracted.
	if len(tokens) == 0 {
		for _, r := range clean {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
				tok := strings.ToLower(string(r))
				if _, ok := seen[tok]; !ok {
					seen[tok] = struct{}{}
					tokens = append(tokens, tok)
				}
			}
		}
	}
	if len(tokens) == 0 {
		return ""
	}
	if len(tokens) > recallMaxFTSToken {
		tokens = tokens[:recallMaxFTSToken]
	}
	quoted := make([]string, len(tokens))
	for i, tok := range tokens {
		quoted[i] = `"` + tok + `"`
	}
	return strings.Join(quoted, " OR ")
}

func (r *Repository) searchFTS5Ranked(ctx context.Context, query, realmID string, allowedTypes map[string]bool, limit int) ([]ftsHitRow, bool) {
	if r == nil || r.store == nil || r.store.DB() == nil {
		return nil, false
	}
	ftsExpr := buildSafeFTS5Query(query)
	if ftsExpr == "" {
		return nil, false
	}
	if limit <= 0 {
		limit = 80
	}

	var (
		sb   strings.Builder
		args []any
	)
	sb.WriteString(`SELECT item_type, item_id, realm_id, project_key, bm25(noosphere_fts, 0.0, 0.0, 0.0, 0.0, 3.0, 2.0, 1.0) AS rank_score
		FROM noosphere_fts
		WHERE noosphere_fts MATCH ?`)
	args = append(args, ftsExpr)
	if realmID != "" {
		sb.WriteString(` AND (realm_id = ? OR realm_id = '')`)
		args = append(args, realmID)
	}
	sb.WriteString(` ORDER BY rank_score ASC LIMIT ?`)
	args = append(args, limit)

	rows, err := r.store.DB().QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, false
	}
	defer rows.Close()

	out := make([]ftsHitRow, 0, 32)
	for rows.Next() {
		var row ftsHitRow
		if err := rows.Scan(&row.itemType, &row.itemID, &row.realmID, &row.projectKey, &row.bm25); err != nil {
			continue
		}
		if len(allowedTypes) > 0 && !allowedTypes[row.itemType] {
			continue
		}
		// Strict Realm isolation: entities and memories belong strictly to one realm;
		// principles and knowledge allow same realm or universal (realm_id == "").
		if realmID != "" {
			if (row.itemType == "entity" || row.itemType == "memory") && row.realmID != realmID {
				continue
			}
			if row.realmID != "" && row.realmID != realmID {
				continue
			}
		}
		out = append(out, row)
	}
	return out, true
}

func normalizeRecallLayer(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "l1":
		return "l1"
	case "l2":
		return "l2"
	default:
		return "all"
	}
}

func normalizeRecallDetail(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "l1":
		return "l1"
	case "full", "l2":
		return "full"
	default:
		return "l0"
	}
}

// Recall executes Unified RRF Hybrid Recall (k=60) across L1 Cognitive Memory (Entities,
// Memories, Principles) and L2 Knowledge Vault (Experiences, Patterns, Guides, Project Rules),
// fusing up to 4 signals:
//  1. Vector cosine similarity (2.5s timeout, sensitive-realm guarded, graceful fallback)
//  2. SQLite FTS5 BM25 on `noosphere_fts` (CJK 2/3-grams + ASCII identifiers)
//  3. 1~2 hop Star Map graph diffusion over Entities & Relations
//  4. Freshness & status filtering (default excludes stale/superseded; zero decay on principles/redlines)
func (r *Repository) Recall(ctx context.Context, req RecallRequest) (RecallResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return RecallResponse{}, err
	}
	if err := r.ensureSQLMigrated(ctx); err != nil {
		return RecallResponse{}, err
	}

	query := strings.TrimSpace(req.Query)
	layer := normalizeRecallLayer(req.Layer)
	detail := normalizeRecallDetail(req.Detail)
	limit := req.Limit
	if limit <= 0 {
		limit = recallDefaultLim
	} else if limit > recallMaxLimit {
		limit = recallMaxLimit
	}

	// Resolve Realm & Project scope cleanly with strict Realm isolation.
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	rawProjectKey := strings.TrimSpace(req.ProjectKey)
	rawWorkspace := strings.TrimSpace(req.Workspace)
	projectMatchers := map[string]bool{}
	addProjMatcher := func(v string) {
		if s := strings.ToLower(strings.TrimSpace(v)); s != "" {
			projectMatchers[s] = true
		}
	}
	addProjMatcher(rawProjectKey)

	effectiveProjectKey := rawProjectKey
	if rawProjectKey != "" || rawWorkspace != "" {
		projCtx := ResolveProjectContextFromStore(ctx, r.store, rawProjectKey, rawProjectKey, rawWorkspace)
		addProjMatcher(projCtx.ProjectKey)
		addProjMatcher(projCtx.ProjectName)
		if effectiveProjectKey == "" {
			if projCtx.ProjectName != "" {
				effectiveProjectKey = projCtx.ProjectName
			} else if projCtx.ProjectKey != "" {
				effectiveProjectKey = projCtx.ProjectKey
			}
		}
		if rawWorkspace != "" && !IsManagedNoosphereWorkspace(rawWorkspace) {
			base := strings.TrimSpace(filepath.Base(strings.ReplaceAll(rawWorkspace, "\\", "/")))
			if base != "" && base != "." && base != "/" {
				addProjMatcher(base)
				if effectiveProjectKey == "" {
					effectiveProjectKey = base
				}
			}
		}
		if realmID == "" {
			if rm, ok := r.ResolveRealmForProject(ctx, projCtx.ProjectName, projCtx.Tags, fallbackString(projCtx.Workspace, rawWorkspace)); ok {
				realmID = rm.ID
			}
		}
	}

	if query == "" {
		return RecallResponse{
			OK:         true,
			Query:      "",
			RealmID:    realmID,
			ProjectKey: effectiveProjectKey,
			Mode:       "empty_query",
			Hits:       []RecallHit{},
			Summary:    "请输入查询关键词进行识海混合召回。",
		}, nil
	}

	allowedTypes := map[string]bool{
		"entity":    true,
		"memory":    true,
		"principle": true,
		"knowledge": true,
	}
	if layer == "l1" {
		allowedTypes = map[string]bool{"entity": true, "memory": true, "principle": true}
	} else if layer == "l2" {
		allowedTypes = map[string]bool{"knowledge": true}
	}

	realmMap := r.loadRealmMap(ctx)
	var targetRealm *Realm
	if realmID != "" {
		targetRealm = realmMap[realmID]
	}

	// ---- Signal 1: Vector Cosine Similarity ----
	vectorRanks := map[string]int{}
	vectorSims := map[string]float64{}
	usedVector := false
	embeddingModel := ""
	if qVec, embCfg, safety, ok := r.queryEmbeddingVector(ctx, targetRealm, query); ok {
		embeddingModel = embCfg.Model
		rows, err := loadEmbeddingsForModel(ctx, r.store.DB(), embCfg.Model, realmID, allowedTypes)
		if err == nil && len(rows) > 0 {
			type vecScored struct {
				key string
				sim float64
			}
			scored := make([]vecScored, 0, len(rows))
			for _, row := range rows {
				// Strict realm check
				if realmID != "" {
					if (row.itemType == "entity" || row.itemType == "memory") && row.realmID != realmID {
						continue
					}
					if row.realmID != "" && row.realmID != realmID {
						continue
					}
				} else if !safety.SafeForSensitive && row.realmID != "" {
					if RealmRequiresSensitivityGuard(ctx, r.store, realmMap[row.realmID], "") {
						continue
					}
				}
				sim := float64(llmcompat.DotProduct(qVec, row.vector))
				if sim >= recallMinCosine {
					scored = append(scored, vecScored{key: row.itemType + ":" + row.itemID, sim: sim})
				}
			}
			sort.SliceStable(scored, func(i, j int) bool {
				return scored[i].sim > scored[j].sim
			})
			if len(scored) > 60 {
				scored = scored[:60]
			}
			if len(scored) > 0 {
				usedVector = true
				for i, item := range scored {
					vectorRanks[item.key] = i + 1
					vectorSims[item.key] = item.sim
				}
			}
		}
	}

	// ---- Signal 2: SQLite FTS5 BM25 ----
	ftsRanks := map[string]int{}
	usedFTS := false
	if ftsRows, ok := r.searchFTS5Ranked(ctx, query, realmID, allowedTypes, 80); ok {
		usedFTS = true
		for i, row := range ftsRows {
			key := row.itemType + ":" + row.itemID
			if _, exists := ftsRanks[key]; !exists {
				ftsRanks[key] = i + 1
			}
		}
	}

	// Load in-scope items for Graph Diffusion, fallback lexical matching, and hydration
	var (
		entities   []Entity
		relations  []Relation
		memories   []Memory
		principles []Principle
		knowledge  []KnowledgeItem
	)
	if allowedTypes["entity"] || allowedTypes["memory"] {
		entities, _ = r.ListEntities(ctx, realmID)
		relations, _ = r.ListRelations(ctx, realmID)
	}
	if allowedTypes["memory"] {
		memories, _ = r.ListMemories(ctx, realmID, 0)
	}
	if allowedTypes["principle"] {
		principles, _ = r.ListPrinciples(ctx, realmID, true)
	}
	if allowedTypes["knowledge"] {
		knowledge, _ = sqlListKnowledge(ctx, r.store.DB(), KnowledgeFilter{
			RealmID: realmID,
			Status:  "all",
			Limit:   0,
		})
	}

	entByID := make(map[string]Entity, len(entities))
	for _, e := range entities {
		entByID[e.ID] = e
	}
	memByID := make(map[string]Memory, len(memories))
	for _, m := range memories {
		memByID[m.ID] = m
	}
	priByID := make(map[string]Principle, len(principles))
	for _, p := range principles {
		priByID[p.ID] = p
	}
	knowByID := make(map[string]KnowledgeItem, len(knowledge))
	for _, k := range knowledge {
		knowByID[k.ID] = k
	}

	tokens := tokenizeHybrid(query)
	queryLower := strings.ToLower(query)

	// Lightweight lexical fallback if FTS5 produced 0 hits (e.g., exact topic_key or substring)
	if len(ftsRanks) == 0 {
		type lexScored struct {
			key string
			sc  float64
		}
		var lexHits []lexScored
		if allowedTypes["knowledge"] {
			for _, k := range knowledge {
				txt := strings.Join([]string{k.Title, k.TopicKey, k.ProjectKey, k.L0Summary, k.L1Overview, trimRunes(k.Body, 4000), strings.Join(k.Tags, " ")}, " ")
				if sc := scoreTextHybrid(txt, queryLower, tokens); sc > 0.5 || strings.Contains(strings.ToLower(txt), queryLower) {
					if sc == 0 {
						sc = 1.0
					}
					lexHits = append(lexHits, lexScored{key: "knowledge:" + k.ID, sc: sc})
				}
			}
		}
		if allowedTypes["principle"] {
			for _, p := range principles {
				txt := p.Title + " " + p.Statement + " " + p.Rationale + " " + strings.Join(p.Tags, " ")
				if sc := scoreTextHybrid(txt, queryLower, tokens); sc > 0.5 || strings.Contains(strings.ToLower(txt), queryLower) {
					if sc == 0 {
						sc = 1.0
					}
					lexHits = append(lexHits, lexScored{key: "principle:" + p.ID, sc: sc})
				}
			}
		}
		if allowedTypes["memory"] {
			for _, m := range memories {
				txt := m.Title + " " + m.Content + " " + strings.Join(m.Tags, " ")
				if sc := scoreTextHybrid(txt, queryLower, tokens); sc > 0.5 || strings.Contains(strings.ToLower(txt), queryLower) {
					if sc == 0 {
						sc = 1.0
					}
					lexHits = append(lexHits, lexScored{key: "memory:" + m.ID, sc: sc})
				}
			}
		}
		sort.SliceStable(lexHits, func(i, j int) bool { return lexHits[i].sc > lexHits[j].sc })
		for i, item := range lexHits {
			ftsRanks[item.key] = i + 1
		}
	}

	// ---- Signal 3: 1~2 Hop Star Map Graph Diffusion ----
	graphRanks := map[string]int{}
	graphReasons := map[string]string{}
	if (allowedTypes["entity"] || allowedTypes["memory"]) && len(entities) > 0 {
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

		type entAccum struct {
			entity Entity
			score  float64
			hop    int
			reason string
		}
		entHits := map[string]*entAccum{}
		for _, e := range entities {
			if e.Status == "archived" {
				continue
			}
			sc := 0.0
			reason := ""
			nameLower := strings.ToLower(e.Name)
			if nameLower != "" && (strings.Contains(queryLower, nameLower) || strings.Contains(nameLower, queryLower)) {
				sc += 8.0
				reason = "星体直命中"
			}
			for _, alias := range e.Aliases {
				al := strings.ToLower(strings.TrimSpace(alias))
				if al != "" && (strings.Contains(queryLower, al) || strings.Contains(al, queryLower)) {
					sc += 6.5
					if reason == "" {
						reason = "别名命中:" + alias
					}
					break
				}
			}
			metaText := e.Name + " " + e.Summary + " " + e.LinkedProject + " " + strings.Join(e.Tags, " ") + " " + strings.Join(e.Aliases, " ") + " " + entityAttrText(e.Attributes)
			if ts := scoreTextHybrid(metaText, queryLower, tokens); ts > 0.8 {
				sc += ts * 1.1
				if reason == "" {
					reason = "星体属性命中"
				}
			}
			// Seed graph diffusion from top vector/FTS entity matches too
			key := "entity:" + e.ID
			if vr, ok := vectorRanks[key]; ok && vr <= 12 {
				sc += 4.5 * (1.0 / float64(vr+1)) * 2.0
				if reason == "" {
					reason = "向量命中星体"
				}
			}
			if fr, ok := ftsRanks[key]; ok && fr <= 12 {
				sc += 3.5 * (1.0 / float64(fr+1)) * 2.0
				if reason == "" {
					reason = "全文命中星体"
				}
			}
			if sc > 1.2 {
				entHits[e.ID] = &entAccum{entity: e, score: sc + float64(maxInt(1, e.Importance))*0.2, hop: 0, reason: reason}
			}
		}

		frontier := make([]string, 0, len(entHits))
		for id := range entHits {
			frontier = append(frontier, id)
		}
		for hop := 1; hop <= 2 && len(frontier) > 0; hop++ {
			nextFrontier := make([]string, 0)
			attenuation := 0.46
			if hop == 2 {
				attenuation = 0.24
			}
			for _, srcID := range frontier {
				src := entHits[srcID]
				if src == nil {
					continue
				}
				for _, edge := range adj[srcID] {
					nb, ok := entByID[edge.otherID]
					if !ok || nb.Status == "archived" || (nb.IsSelf && hop >= 1) {
						continue
					}
					wFactor := 0.7 + float64(maxInt(1, edge.rel.Weight))*0.12
					prop := src.score * attenuation * wFactor
					if prop < 0.75 {
						continue
					}
					label := fallbackString(edge.rel.Label, edge.rel.Rel)
					if existing, ok := entHits[nb.ID]; ok {
						existing.score += prop * 0.35
					} else {
						entHits[nb.ID] = &entAccum{
							entity: nb,
							score:  prop,
							hop:    hop,
							reason: fmt.Sprintf("%d跳图谱扩散（%s）", hop, label),
						}
						nextFrontier = append(nextFrontier, nb.ID)
					}
				}
			}
			frontier = nextFrontier
		}

		type graphCandidate struct {
			key    string
			score  float64
			reason string
		}
		gCands := make([]graphCandidate, 0, len(entHits)+16)
		if allowedTypes["entity"] {
			for _, h := range entHits {
				gCands = append(gCands, graphCandidate{key: "entity:" + h.entity.ID, score: h.score, reason: h.reason})
			}
		}
		if allowedTypes["memory"] && len(entHits) > 0 {
			for _, m := range memories {
				if isSupersededMemory(m) && !req.IncludeStale {
					continue
				}
				mScore := 0.0
				mReason := ""
				for _, eid := range m.EntityIDs {
					if eh, ok := entHits[eid]; ok {
						mScore += math.Min(4.0, eh.score*0.45)
						if mReason == "" {
							mReason = "关联星体：" + eh.entity.Name
						}
					}
				}
				txt := m.Title + " " + m.Content
				for _, eh := range entHits {
					if eh.hop <= 1 && eh.entity.Name != "" && strings.Contains(txt, eh.entity.Name) {
						mScore += 2.0
						if mReason == "" {
							mReason = "提及星体：" + eh.entity.Name
						}
					}
				}
				if mScore >= 1.2 {
					gCands = append(gCands, graphCandidate{key: "memory:" + m.ID, score: mScore, reason: mReason})
				}
			}
		}
		sort.SliceStable(gCands, func(i, j int) bool { return gCands[i].score > gCands[j].score })
		for i, c := range gCands {
			graphRanks[c.key] = i + 1
			graphReasons[c.key] = c.reason
		}
	}

	// ---- Signal 4: RRF Fusion (k=60), Freshness & Status Filtering, Project Boost ----
	allKeys := map[string]struct{}{}
	for k := range vectorRanks {
		allKeys[k] = struct{}{}
	}
	for k := range ftsRanks {
		allKeys[k] = struct{}{}
	}
	for k := range graphRanks {
		allKeys[k] = struct{}{}
	}

	now := r.now()
	hits := make([]RecallHit, 0, len(allKeys))
	for key := range allKeys {
		parts := strings.SplitN(key, ":", 2)
		if len(parts) != 2 {
			continue
		}
		itemType, itemID := parts[0], parts[1]
		if !allowedTypes[itemType] {
			continue
		}

		// Base RRF score
		score := 0.0
		reasons := make([]string, 0, 4)
		if rk, ok := vectorRanks[key]; ok {
			score += 1.25 / (recallRRFK + float64(rk))
			reasons = append(reasons, fmt.Sprintf("向量语义 %.2f", vectorSims[key]))
		}
		if rk, ok := ftsRanks[key]; ok {
			score += 1.0 / (recallRRFK + float64(rk))
			reasons = append(reasons, "全文 BM25")
		}
		if rk, ok := graphRanks[key]; ok {
			score += 0.9 / (recallRRFK + float64(rk))
			if rsn := graphReasons[key]; rsn != "" {
				reasons = append(reasons, rsn)
			} else {
				reasons = append(reasons, "图谱扩散")
			}
		}
		if score <= 0 {
			continue
		}

		var hit RecallHit
		switch itemType {
		case "entity":
			e, ok := entByID[itemID]
			if !ok || e.Status == "archived" {
				continue
			}
			if realmID != "" && e.RealmID != realmID {
				continue
			}
			// Zero temporal decay on entities; gentle importance weight
			score *= 0.95 + float64(maxInt(1, e.Importance))*0.03
			hit = RecallHit{
				ID:           e.ID,
				ItemType:     "entity",
				Layer:        "l1",
				Kind:         e.Kind,
				RealmID:      e.RealmID,
				ProjectKey:   e.LinkedProject,
				Title:        e.Name,
				L0Summary:    fallbackString(trimRunes(e.Summary, 140), e.Name),
				Tags:         e.Tags,
				Status:       fallbackString(e.Status, "active"),
				UpdatedAt:    e.UpdatedAt,
				MatchReasons: reasons,
			}
			if detail == "l1" || detail == "full" {
				hit.L1Overview = e.Summary
			}
			if detail == "full" {
				hit.Body = buildEntityEmbedText(e)
			}

		case "memory":
			m, ok := memByID[itemID]
			if !ok {
				continue
			}
			if realmID != "" && m.RealmID != realmID {
				continue
			}
			if isSupersededMemory(m) {
				if !req.IncludeStale {
					continue
				}
				score *= 0.65
				reasons = append(reasons, "已被替代")
			}
			if m.Pinned {
				// Zero decay on pinned memories
				score *= 1.10
				reasons = append(reasons, "已置顶")
			} else {
				ageDays := 30.0
				if ts, ok := parseAnyTimestamp(fallbackString(m.OccurredAt, m.CreatedAt)); ok {
					ageDays = math.Max(0, now.Sub(ts).Hours()/24.0)
				}
				score *= 0.72 + 0.28*math.Exp(-ageDays/180.0)
			}
			if m.Impact == "high" || m.Kind == "decision" {
				score *= 1.08
			}
			hit = RecallHit{
				ID:           m.ID,
				ItemType:     "memory",
				Layer:        "l1",
				Kind:         m.Kind,
				RealmID:      m.RealmID,
				Title:        m.Title,
				L0Summary:    trimRunes(fallbackString(m.Content, m.Title), 140),
				Tags:         m.Tags,
				Status:       fallbackString(m.Status, "active"),
				UpdatedAt:    fallbackString(m.UpdatedAt, m.OccurredAt),
				MatchReasons: reasons,
			}
			if detail == "l1" || detail == "full" {
				hit.L1Overview = trimRunes(m.Content, 420)
			}
			if detail == "full" {
				hit.Body = m.Content
			}

		case "principle":
			p, ok := priByID[itemID]
			if !ok || !p.Active {
				continue
			}
			if realmID != "" && p.RealmID != "" && p.RealmID != realmID {
				continue
			}
			// ZERO temporal decay on principles & redlines!
			if p.Category == "redline" {
				score *= 1.15
				reasons = append(reasons, "核心红线")
			} else {
				score *= 1.05
			}
			hit = RecallHit{
				ID:           p.ID,
				ItemType:     "principle",
				Layer:        "l1",
				Kind:         p.Category,
				RealmID:      p.RealmID,
				Title:        p.Title,
				L0Summary:    trimRunes(p.Statement, 140),
				Tags:         p.Tags,
				Status:       "active",
				UpdatedAt:    p.UpdatedAt,
				MatchReasons: reasons,
			}
			if detail == "l1" || detail == "full" {
				hit.L1Overview = p.Statement
			}
			if detail == "full" {
				if p.Rationale != "" {
					hit.Body = p.Statement + "\n\n理由：" + p.Rationale
				} else {
					hit.Body = p.Statement
				}
			}

		case "knowledge":
			k, ok := knowByID[itemID]
			if !ok {
				continue
			}
			if realmID != "" && k.RealmID != "" && k.RealmID != realmID {
				continue
			}
			if k.Status == "stale" || k.Status == "superseded" {
				if !req.IncludeStale {
					continue
				}
				if k.Status == "stale" {
					score *= 0.80
					reasons = append(reasons, "已标过期")
				} else {
					score *= 0.65
					reasons = append(reasons, "已被替代")
				}
			}
			// Project scope boost (boost matching project; keep cross-project project_key=="" at 1.0; attenuate unrelated projects)
			if len(projectMatchers) > 0 {
				pkLower := strings.ToLower(strings.TrimSpace(k.ProjectKey))
				if pkLower != "" {
					if projectMatchers[pkLower] {
						score *= 1.35
						reasons = append(reasons, "当前项目命中")
					} else {
						score *= 0.65
					}
				}
			}
			// Gentle temporal decay based on verified_at (near-zero for project_rule)
			ageDays := 0.0
			if ts, ok := parseAnyTimestamp(fallbackString(k.VerifiedAt, k.UpdatedAt)); ok {
				ageDays = math.Max(0, now.Sub(ts).Hours()/24.0)
			}
			if k.Kind == "project_rule" {
				score *= 0.94 + 0.06*math.Exp(-ageDays/365.0)
			} else {
				score *= 0.78 + 0.22*math.Exp(-ageDays/180.0)
			}

			hit = RecallHit{
				ID:           k.ID,
				ItemType:     "knowledge",
				Layer:        "l2",
				Kind:         k.Kind,
				RealmID:      k.RealmID,
				ProjectKey:   k.ProjectKey,
				TopicKey:     k.TopicKey,
				Title:        k.Title,
				L0Summary:    fallbackString(k.L0Summary, trimRunes(k.Body, 140)),
				Tags:         k.Tags,
				Status:       k.Status,
				VerifiedAt:   k.VerifiedAt,
				UpdatedAt:    k.UpdatedAt,
				MatchReasons: reasons,
			}
			if detail == "l1" || detail == "full" {
				hit.L1Overview = k.L1Overview
			}
			if detail == "full" {
				hit.Body = k.Body
			}
		default:
			continue
		}

		// Tiny cosine similarity tie-breaker for closely-ranked vector hits
		if sim, ok := vectorSims[key]; ok {
			score += sim * 0.001
		}
		hit.Score = math.Round(score*10000) / 10000
		hits = append(hits, hit)
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].UpdatedAt > hits[j].UpdatedAt
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}

	mode := "fts_graph"
	if usedVector && usedFTS {
		mode = "hybrid_vector_fts_graph"
	} else if usedVector {
		mode = "vector_graph"
	}

	l1Count, l2Count := 0, 0
	for _, h := range hits {
		if h.Layer == "l2" {
			l2Count++
		} else {
			l1Count++
		}
	}
	summary := fmt.Sprintf("识海混合召回命中 %d 条（L1 认知 %d 条、L2 经验 %d 条，模式：%s）。", len(hits), l1Count, l2Count, mode)

	return RecallResponse{
		OK:             true,
		Query:          query,
		RealmID:        realmID,
		ProjectKey:     effectiveProjectKey,
		Mode:           mode,
		EmbeddingModel: embeddingModel,
		Hits:           hits,
		Summary:        summary,
	}, nil
}
