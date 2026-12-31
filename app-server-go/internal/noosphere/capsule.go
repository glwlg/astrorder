package noosphere

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"astrorder.dev/app-server/internal/store"
)

const (
	defaultCapsuleMaxChars = 2200
	maxCapsuleMaxChars     = 8000
	minCapsuleMaxChars     = 260
	capsuleClosingTag      = "【识海心智胶囊结束】"
)

// CapsuleOptions controls how a realm-isolated Mind Capsule is synthesized for agent injection or Mirror mode.
type CapsuleOptions struct {
	RealmID      string
	ProjectName  string
	ProjectTags  []string
	Workspace    string
	Query        string
	MaxChars     int
	IncludeItems bool
	OnlyAuto     bool // when true, skip realms where AutoInjectCapsule is false
}

// ResolvedProjectContext holds real project metadata resolved from Astrorder's store.
type ResolvedProjectContext struct {
	ProjectKey  string
	ProjectName string
	Workspace   string
	Tags        []string
	Matched     bool
}

// ResolveProjectContextFromStore looks up a project's real name, workspace, and custom business tags
// from SQLite store without ever guessing or hardcoding tags (e.g. never assuming "公司").
func ResolveProjectContextFromStore(ctx context.Context, st *store.Store, projectName, projectKey, workspace string) ResolvedProjectContext {
	out := ResolvedProjectContext{
		ProjectKey:  strings.TrimSpace(projectKey),
		ProjectName: strings.TrimSpace(projectName),
		Workspace:   strings.TrimSpace(workspace),
	}
	if st == nil {
		return out
	}
	projects, err := st.ListProjects(ctx)
	if err != nil || len(projects) == 0 {
		return out
	}
	tagsMap, officeReg, _ := st.ReadAllProjectTags(ctx)
	return resolveProjectContextWithSnapshot(projects, tagsMap, officeReg, projectName, projectKey, workspace)
}

func resolveProjectContextWithSnapshot(
	projects []map[string]any,
	tagsMap map[string][]string,
	officeReg store.OfficeModeRegistry,
	projectName, projectKey, workspace string,
) ResolvedProjectContext {
	out := ResolvedProjectContext{
		ProjectKey:  strings.TrimSpace(projectKey),
		ProjectName: strings.TrimSpace(projectName),
		Workspace:   strings.TrimSpace(workspace),
	}
	if len(projects) == 0 {
		return out
	}

	normWS := normalizeCleanPath(out.Workspace)
	wantKey := strings.ToLower(out.ProjectKey)
	wantName := strings.ToLower(out.ProjectName)

	bestScore := 0
	var best map[string]any
	for _, p := range projects {
		pKey, _ := p["id"].(string)
		if pKey == "" {
			pKey, _ = p["key"].(string)
		}
		pID, _ := p["project_id"].(string)
		pName, _ := p["project_name"].(string)
		if pName == "" {
			pName, _ = p["name"].(string)
		}
		pWS, _ := p["workspace"].(string)
		pNormWS := normalizeCleanPath(pWS)

		sc := 0
		if normWS != "" && pNormWS != "" {
			if normWS == pNormWS {
				sc += 120
			} else if strings.HasPrefix(normWS, pNormWS+"/") {
				sc += 80
			}
		}
		if wantKey != "" && (strings.EqualFold(pKey, wantKey) || strings.EqualFold(pID, wantKey)) {
			sc += 100
		}
		if wantName != "" && (strings.EqualFold(pName, wantName) || strings.EqualFold(pKey, wantName) || strings.EqualFold(pID, wantName)) {
			sc += 90
		}
		if wantKey != "" && strings.EqualFold(pName, wantKey) {
			sc += 85
		}
		if sc > bestScore {
			bestScore = sc
			best = p
		}
	}

	if best == nil {
		return out
	}
	pKey, _ := best["id"].(string)
	if pKey == "" {
		pKey, _ = best["key"].(string)
	}
	pID, _ := best["project_id"].(string)
	pName, _ := best["project_name"].(string)
	if pName == "" {
		pName, _ = best["name"].(string)
	}
	pSource, _ := best["source_id"].(string)
	pConn, _ := best["connection_id"].(string)
	pWS, _ := best["workspace"].(string)

	if pKey != "" {
		out.ProjectKey = pKey
	} else if pID != "" && out.ProjectKey == "" {
		out.ProjectKey = pID
	}
	if pName != "" {
		out.ProjectName = pName
	}
	if pWS != "" && out.Workspace == "" {
		out.Workspace = pWS
	}
	out.Tags, _ = store.ResolveProjectTags(tagsMap, officeReg, pKey, pID, pSource, pConn, pWS)
	out.Matched = true
	return out
}

// ResolveRealmForProject matches a project's tags, name, or workspace mount to a Noosphere Realm.
// Strict isolation ensures personal/invest realms never bleed into work sessions and vice versa.
func (r *Repository) ResolveRealmForProject(ctx context.Context, projectName string, projectTags []string, workspace string) (Realm, bool) {
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return Realm{}, false
	}
	return resolveRealmForProjectFromRealms(realms, projectName, projectTags, workspace)
}

func resolveRealmForProjectFromRealms(realms []Realm, projectName string, projectTags []string, workspace string) (Realm, bool) {
	normProj := strings.ToLower(strings.TrimSpace(projectName))
	normWS := normalizeCleanPath(workspace)
	tagSet := make(map[string]bool, len(projectTags))
	for _, t := range projectTags {
		if tt := strings.ToLower(strings.TrimSpace(t)); tt != "" {
			tagSet[tt] = true
		}
	}

	// Pass 0: Managed Noosphere Realm workspace match (exact, subdir, or managed folder slug)
	if normWS != "" {
		for _, rm := range realms {
			if rm.Archived {
				continue
			}
			mw := normalizeCleanPath(rm.ManagedWorkspace)
			if mw != "" && (normWS == mw || strings.HasPrefix(normWS, mw+"/")) {
				return rm, true
			}
		}
		if IsManagedNoosphereWorkspace(normWS) {
			if idx := strings.Index(strings.ToLower(normWS), "/"+ManagedRealmsDirName+"/"); idx >= 0 {
				rest := normWS[idx+len("/"+ManagedRealmsDirName+"/"):]
				slugSeg := strings.TrimSpace(strings.Split(rest, "/")[0])
				if slugSeg != "" {
					for _, rm := range realms {
						if rm.Archived {
							continue
						}
						if strings.EqualFold(SafeRealmFolderSlug(rm), slugSeg) {
							return rm, true
						}
					}
				}
			}
		}
	}
	// Pass 1: Explicit workspace mount match
	if normWS != "" {
		for _, rm := range realms {
			if rm.Archived {
				continue
			}
			for _, m := range rm.WorkspaceMounts {
				mw := normalizeCleanPath(m.Workspace)
				if mw != "" && (normWS == mw || strings.HasPrefix(normWS, mw+"/")) {
					return rm, true
				}
			}
		}
	}
	// Pass 2: Explicit project name match
	if normProj != "" {
		for _, rm := range realms {
			if rm.Archived {
				continue
			}
			for _, pn := range rm.ProjectNames {
				if strings.EqualFold(strings.TrimSpace(pn), normProj) {
					return rm, true
				}
			}
		}
	}
	// Pass 3: Business tag match (e.g. "公司" -> realm_work; NEVER office_mode)
	if len(tagSet) > 0 {
		for _, rm := range realms {
			if rm.Archived {
				continue
			}
			for _, rt := range rm.ProjectTags {
				if tagSet[strings.ToLower(strings.TrimSpace(rt))] {
					return rm, true
				}
			}
		}
	}
	return Realm{}, false
}

type graphRecallResult struct {
	Entities        []Entity
	Relations       []Relation
	DirectSeedIDs   map[string]int
	DiffusedIDs     map[string]int
	EntityByID      map[string]Entity
	ActivatedByText bool
}

// BuildMindCapsule synthesizes a compact, section-budgeted, realm-isolated Mind Capsule
// with 1-hop relation graph expansion and guaranteed preservation of pinned memories and closing tags.
func (r *Repository) BuildMindCapsule(ctx context.Context, opts CapsuleOptions) (MindCapsuleResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return MindCapsuleResponse{}, err
	}
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return MindCapsuleResponse{}, err
	}
	var targetRealm *Realm
	if strings.TrimSpace(opts.RealmID) != "" {
		resolved := r.ResolveRealmID(ctx, opts.RealmID)
		for i := range realms {
			if realms[i].ID == resolved {
				targetRealm = &realms[i]
				break
			}
		}
	} else if opts.ProjectName != "" || len(opts.ProjectTags) > 0 || opts.Workspace != "" {
		if matched, ok := resolveRealmForProjectFromRealms(realms, opts.ProjectName, opts.ProjectTags, opts.Workspace); ok {
			targetRealm = &matched
		}
	}

	if opts.OnlyAuto {
		if targetRealm == nil || !targetRealm.AutoInjectCapsule {
			return MindCapsuleResponse{OK: true}, nil
		}
	}

	realmID := ""
	realmName := "全景识海"
	isolation := "strict"
	if targetRealm != nil {
		realmID = targetRealm.ID
		realmName = targetRealm.Name
		isolation = targetRealm.Isolation
	}

	identity, _ := r.GetIdentity(ctx)
	principles, _ := r.ListPrinciples(ctx, realmID, true)
	entities, _ := r.ListEntities(ctx, realmID)
	relations, _ := r.ListRelations(ctx, realmID)
	memoriesRaw, _ := r.ListMemories(ctx, realmID, 160)
	memories := make([]Memory, 0, len(memoriesRaw))
	for _, m := range memoriesRaw {
		if isSupersededMemory(m) {
			continue
		}
		memories = append(memories, m)
	}

	activePrinciples := make([]Principle, 0, len(principles))
	for _, p := range principles {
		if p.Active {
			activePrinciples = append(activePrinciples, p)
		}
	}

	queryText := strings.TrimSpace(opts.Query + " " + opts.ProjectName)
	tokens := extractQueryTokens(queryText)

	// 1. Rank principles (redlines & query hits first, guaranteeing active voice/interaction principles survive)
	rankedPrinciples := rankPrinciples(activePrinciples, queryText, tokens)
	if len(rankedPrinciples) > 12 {
		rankedPrinciples = rankedPrinciples[:12]
	}

	// 2. P1-4: Rank entities with 1-hop relation graph expansion
	recall := rankEntitiesWithGraphDiffusion(entities, relations, queryText, tokens)
	rankedEntities := recall.Entities
	if len(rankedEntities) > 14 {
		rankedEntities = rankedEntities[:14]
	}
	expandedRelations := recall.Relations
	if len(expandedRelations) > 6 {
		expandedRelations = expandedRelations[:6]
	}

	// 3. Rank memories with graph-aware entity diffusion + pinned priority protection
	rankedMemories := rankMemoriesGraphAware(memories, tokens, recall)
	if len(rankedMemories) > 10 {
		rankedMemories = rankedMemories[:10]
	}

	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = defaultCapsuleMaxChars
	}
	if maxChars < minCapsuleMaxChars {
		maxChars = minCapsuleMaxChars
	}
	if maxChars > maxCapsuleMaxChars {
		maxChars = maxCapsuleMaxChars
	}

	// Skip generating empty boilerplate when no principles/entities/memories exist yet
	if len(rankedPrinciples) == 0 && len(rankedEntities) == 0 && len(rankedMemories) == 0 && strings.TrimSpace(identity.Bio) == "" && strings.TrimSpace(identity.Tagline) == "" {
		return MindCapsuleResponse{
			OK:        true,
			RealmID:   realmID,
			RealmName: realmName,
			Isolation: isolation,
		}, nil
	}

	// 4. P0-1: Independent Section Character Budgets + Intact Footer Reservation
	footer := "\n" + capsuleClosingTag
	footerLen := runeLen(footer)

	header := buildCapsuleHeader(realmName, identity, maxChars-footerLen-120)
	headerLen := runeLen(header)
	bodyBudget := maxChars - headerLen - footerLen
	if bodyBudget < 0 {
		bodyBudget = 0
	}

	hasPrinciples := len(rankedPrinciples) > 0
	hasEntities := len(rankedEntities) > 0 || len(expandedRelations) > 0
	hasMemories := len(rankedMemories) > 0

	// Section weights: Principles 38%, Entities+Relations 30%, Memories 32%
	wPrin, wEnt, wMem := 0, 0, 0
	if hasPrinciples {
		wPrin = 38
	}
	if hasEntities {
		wEnt = 30
	}
	if hasMemories {
		wMem = 32
	}
	totalW := wPrin + wEnt + wMem

	allocShare := func(w int) int {
		if totalW == 0 || w == 0 || bodyBudget <= 0 {
			return 0
		}
		return (bodyBudget * w) / totalW
	}

	prinBudget := allocShare(wPrin)
	entBudget := allocShare(wEnt)
	memBudget := bodyBudget - prinBudget - entBudget
	if !hasMemories {
		if hasEntities {
			entBudget += memBudget
		} else if hasPrinciples {
			prinBudget += memBudget
		}
		memBudget = 0
	}

	unused := 0
	var sections []string
	sectionChars := map[string]int{
		"header": headerLen,
		"footer": footerLen,
	}

	// Section A: Principles
	includedPrinciples := make([]Principle, 0, len(rankedPrinciples))
	if hasPrinciples && prinBudget > 24 {
		secText, picked, spent := renderPrinciplesSection(rankedPrinciples, prinBudget)
		if secText != "" {
			sections = append(sections, secText)
			includedPrinciples = picked
			sectionChars["principles"] = spent
		}
		unused += prinBudget - spent
	} else {
		unused += prinBudget
	}

	// Section B: Entities + 1-Hop Relation Graph Summary
	includedEntities := make([]Entity, 0, len(rankedEntities))
	includedRelations := make([]Relation, 0, len(expandedRelations))
	effectiveEntBudget := entBudget + unused
	unused = 0
	if hasEntities && effectiveEntBudget > 24 {
		secText, pickedEnt, pickedRel, spent := renderEntitiesAndRelationsSection(rankedEntities, expandedRelations, recall.EntityByID, recall.DirectSeedIDs, recall.ActivatedByText, effectiveEntBudget)
		if secText != "" {
			sections = append(sections, secText)
			includedEntities = pickedEnt
			includedRelations = pickedRel
			sectionChars["entities"] = spent
		}
		unused += effectiveEntBudget - spent
	} else {
		unused += effectiveEntBudget
	}

	// Section C: Pinned & High-Signal Memories (always receives its dedicated share + all upstream unused budget)
	includedMemories := make([]Memory, 0, len(rankedMemories))
	effectiveMemBudget := memBudget + unused
	if hasMemories && effectiveMemBudget > 24 {
		secText, pickedMem, spent := renderMemoriesSection(rankedMemories, effectiveMemBudget)
		if secText != "" {
			sections = append(sections, secText)
			includedMemories = pickedMem
			sectionChars["memories"] = spent
		}
	}

	var out strings.Builder
	out.WriteString(header)
	for _, sec := range sections {
		out.WriteString(sec)
	}
	out.WriteString(footer)

	text := out.String()
	// Final safety check: never exceed maxChars AND never chop off the closing tag
	if runeLen(text) > maxChars {
		allowHead := maxChars - footerLen
		if allowHead < 0 {
			allowHead = 0
		}
		text = trimRunes(strings.TrimSuffix(text, footer), allowHead) + footer
	}

	resp := MindCapsuleResponse{
		OK:             true,
		RealmID:        realmID,
		RealmName:      realmName,
		Isolation:      isolation,
		Text:           text,
		CharCount:      runeLen(text),
		PrincipleCount: len(includedPrinciples),
		EntityCount:    len(includedEntities),
		RelationCount:  len(includedRelations),
		MemoryCount:    len(includedMemories),
		SectionChars:   sectionChars,
	}
	if opts.IncludeItems {
		resp.Principles = includedPrinciples
		resp.Entities = includedEntities
		resp.Relations = includedRelations
		resp.Memories = includedMemories
	}
	return resp, nil
}

func buildCapsuleHeader(realmName string, identity Identity, maxHeaderRunes int) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("【星序识海心智胶囊 · %s（严格领域隔离，请内化遵循，不要复述本说明）】\n", realmName))
	if identity.OwnerName != "" {
		line := "- 本尊：" + identity.OwnerName
		if identity.Tagline != "" {
			line += "（" + trimRunes(identity.Tagline, 44) + "）"
		}
		b.WriteString(line + "\n")
	}
	if identity.VoiceStyle != "" {
		cand := "- 表达风格：" + trimRunes(identity.VoiceStyle, 80) + "\n"
		if maxHeaderRunes <= 0 || runeLen(b.String())+runeLen(cand) <= maxHeaderRunes {
			b.WriteString(cand)
		}
	}
	if len(identity.CoreValues) > 0 {
		prefix := "- 核心价值观："
		joined := strings.Join(identity.CoreValues, "；")
		valLimit := 112
		if maxHeaderRunes > 0 && maxHeaderRunes < 300 {
			valLimit = 72
		}
		if maxHeaderRunes > 0 {
			rem := maxHeaderRunes - runeLen(b.String()) - runeLen(prefix) - 1
			if rem < valLimit {
				valLimit = rem
			}
		}
		if valLimit >= 20 {
			cand := prefix + trimRunes(joined, valLimit) + "\n"
			if maxHeaderRunes <= 0 || runeLen(b.String())+runeLen(cand) <= maxHeaderRunes {
				b.WriteString(cand)
			}
		}
	}
	return b.String()
}

func renderPrinciplesSection(items []Principle, budget int) (string, []Principle, int) {
	title := "\n[核心原则与判断尺度]\n"
	titleLen := runeLen(title)
	if budget <= titleLen+12 || len(items) == 0 {
		return "", nil, 0
	}
	// Adaptive per-item cap so 8..12 principles (including voice/interaction rules) fit cleanly.
	itemCap := 104
	if len(items) >= 10 && budget >= 550 {
		itemCap = 88
	}
	if budget < 650 {
		itemCap = 78
	}
	if budget < 420 {
		itemCap = 62
	}

	// Ensure up to 2 active voice/interaction principles are never starved out by long lists of other rules.
	ordered := make([]Principle, 0, len(items))
	voiceItems := make([]Principle, 0, 2)
	otherItems := make([]Principle, 0, len(items))
	for _, p := range items {
		if p.Category == "voice" && len(voiceItems) < 2 {
			voiceItems = append(voiceItems, p)
		} else {
			otherItems = append(otherItems, p)
		}
	}
	if len(voiceItems) > 0 && len(otherItems) > 5 {
		ordered = append(ordered, otherItems[:5]...)
		ordered = append(ordered, voiceItems...)
		ordered = append(ordered, otherItems[5:]...)
	} else {
		ordered = append(ordered, otherItems...)
		ordered = append(ordered, voiceItems...)
	}

	var b strings.Builder
	b.WriteString(title)
	spent := titleLen
	picked := make([]Principle, 0, len(ordered))
	for _, p := range ordered {
		catLabel := principleCategoryLabel(p.Category)
		prefix := fmt.Sprintf("- [%s] %s：", catLabel, trimRunes(p.Title, 24))
		stmtLimit := itemCap - runeLen(prefix)
		if stmtLimit < 22 {
			stmtLimit = 22
		}
		line := prefix + trimRunes(strings.TrimSpace(p.Statement), stmtLimit) + "\n"
		lineLen := runeLen(line)
		if spent+lineLen > budget {
			// Fit a tightened final item if significant room remains
			rem := budget - spent - runeLen(prefix) - 1
			if rem >= 18 && len(picked) < 10 {
				line = prefix + trimRunes(strings.TrimSpace(p.Statement), rem) + "\n"
				lineLen = runeLen(line)
				b.WriteString(line)
				spent += lineLen
				picked = append(picked, p)
			}
			break
		}
		b.WriteString(line)
		spent += lineLen
		picked = append(picked, p)
	}
	if len(picked) == 0 {
		return "", nil, 0
	}
	return b.String(), picked, spent
}

func formatCompactEntityMeta(e Entity, maxMetaRunes int) string {
	if maxMetaRunes < 18 {
		return ""
	}
	parts := make([]string, 0, 2)
	if len(e.LinkedPaths) > 0 {
		paths := make([]string, 0, 2)
		for _, p := range e.LinkedPaths {
			p = strings.TrimSpace(p)
			if p != "" {
				paths = append(paths, trimRunes(p, 58))
				if len(paths) >= 2 {
					break
				}
			}
		}
		if len(paths) > 0 {
			parts = append(parts, "路径:"+strings.Join(paths, "; "))
		}
	}
	if len(e.Attributes) > 0 {
		priorityKeys := []string{"tone_profile", "employer", "title", "onedrive_root_win", "pm_workspace", "repo", "repos"}
		attrParts := make([]string, 0, 2)
		for _, k := range priorityKeys {
			raw, ok := e.Attributes[k]
			if !ok || raw == nil {
				continue
			}
			val := strings.TrimSpace(fmt.Sprintf("%v", raw))
			if val == "" || val == "[]" || val == "map[]" {
				continue
			}
			if strings.Contains(e.Summary, val) {
				continue
			}
			attrParts = append(attrParts, fmt.Sprintf("%s=%s", k, trimRunes(val, 36)))
			if len(attrParts) >= 2 {
				break
			}
		}
		if len(attrParts) > 0 {
			parts = append(parts, "属性:"+strings.Join(attrParts, ", "))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "｜" + trimRunes(strings.Join(parts, "｜"), maxMetaRunes)
}

func renderEntitiesAndRelationsSection(
	entities []Entity,
	relations []Relation,
	entityByID map[string]Entity,
	directSeedIDs map[string]int,
	activatedByText bool,
	budget int,
) (string, []Entity, []Relation, int) {
	if budget <= 24 || (len(entities) == 0 && len(relations) == 0) {
		return "", nil, nil, 0
	}

	relBudget := 0
	entBudget := budget
	if len(relations) > 0 && budget >= 200 {
		relBudget = (budget * 32) / 100
		if relBudget < 90 {
			relBudget = 90
		}
		if relBudget > 320 {
			relBudget = 320
		}
		entBudget = budget - relBudget
	}

	var out strings.Builder
	totalSpent := 0
	pickedEnt := make([]Entity, 0, len(entities))
	pickedRel := make([]Relation, 0, len(relations))

	// 1. Entities sub-section
	if len(entities) > 0 && entBudget > 24 {
		title := "\n[关联关键存在与角色]\n"
		titleLen := runeLen(title)
		if entBudget > titleLen+10 {
			var eb strings.Builder
			eb.WriteString(title)
			spent := titleLen
			summaryCap := 54
			if entBudget < 320 {
				summaryCap = 36
			}
			enrichedMetaCount := 0
			for _, e := range entities {
				var line string
				isDirectHit := activatedByText && directSeedIDs != nil && directSeedIDs[e.ID] > 0
				metaSuffix := ""
				if isDirectHit && enrichedMetaCount < 3 && (len(e.LinkedPaths) > 0 || len(e.Attributes) > 0) {
					metaSuffix = formatCompactEntityMeta(e, 96)
				}
				if strings.TrimSpace(e.Summary) != "" {
					sumCap := summaryCap
					if metaSuffix != "" {
						sumCap = 44
					}
					line = fmt.Sprintf("- %s（%s）：%s%s\n", trimRunes(e.Name, 18), entityKindLabel(e.Kind), trimRunes(strings.TrimSpace(e.Summary), sumCap), metaSuffix)
				} else if metaSuffix != "" {
					line = fmt.Sprintf("- %s（%s）%s\n", trimRunes(e.Name, 18), entityKindLabel(e.Kind), metaSuffix)
				} else {
					line = fmt.Sprintf("- %s（%s）\n", trimRunes(e.Name, 18), entityKindLabel(e.Kind))
				}
				ll := runeLen(line)
				if spent+ll > entBudget && metaSuffix != "" {
					// Retry with shorter meta before dropping paths completely
					shorter := formatCompactEntityMeta(e, 48)
					if strings.TrimSpace(e.Summary) != "" {
						line = fmt.Sprintf("- %s（%s）：%s%s\n", trimRunes(e.Name, 18), entityKindLabel(e.Kind), trimRunes(strings.TrimSpace(e.Summary), 36), shorter)
					} else {
						line = fmt.Sprintf("- %s（%s）%s\n", trimRunes(e.Name, 18), entityKindLabel(e.Kind), shorter)
					}
					ll = runeLen(line)
					metaSuffix = shorter
				}
				if spent+ll > entBudget {
					// Compact name-only fallback if room remains and we haven't listed enough stars
					compact := fmt.Sprintf("- %s（%s）\n", trimRunes(e.Name, 18), entityKindLabel(e.Kind))
					cl := runeLen(compact)
					if spent+cl <= entBudget && len(pickedEnt) < 8 {
						eb.WriteString(compact)
						spent += cl
						pickedEnt = append(pickedEnt, e)
						continue
					}
					break
				}
				if metaSuffix != "" {
					enrichedMetaCount++
				}
				eb.WriteString(line)
				spent += ll
				pickedEnt = append(pickedEnt, e)
			}
			if len(pickedEnt) > 0 {
				out.WriteString(eb.String())
				totalSpent += spent
			}
		}
	}

	// 2. 1-hop Relation Graph sub-section (receives its share + unused entity budget)
	remRelBudget := budget - totalSpent
	if len(relations) > 0 && remRelBudget > 36 {
		title := "\n[关键关系脉络]\n"
		titleLen := runeLen(title)
		if remRelBudget > titleLen+14 {
			var rb strings.Builder
			rb.WriteString(title)
			spent := titleLen
			for _, rel := range relations {
				fromName := rel.FromID
				if fe, ok := entityByID[rel.FromID]; ok && fe.Name != "" {
					fromName = fe.Name
				}
				toName := rel.ToID
				if te, ok := entityByID[rel.ToID]; ok && te.Name != "" {
					toName = te.Name
				}
				label := strings.TrimSpace(rel.Label)
				if label == "" {
					label = strings.TrimSpace(rel.Rel)
				}
				line := fmt.Sprintf("- %s —[%s]→ %s", trimRunes(fromName, 14), trimRunes(label, 14), trimRunes(toName, 14))
				if note := strings.TrimSpace(rel.Note); note != "" {
					line += "：" + trimRunes(note, 34)
				}
				line += "\n"
				ll := runeLen(line)
				if spent+ll > remRelBudget {
					break
				}
				rb.WriteString(line)
				spent += ll
				pickedRel = append(pickedRel, rel)
			}
			if len(pickedRel) > 0 {
				out.WriteString(rb.String())
				totalSpent += spent
			}
		}
	}

	return out.String(), pickedEnt, pickedRel, totalSpent
}

func renderMemoriesSection(items []Memory, budget int) (string, []Memory, int) {
	title := "\n[近期重要拍板与记忆]\n"
	titleLen := runeLen(title)
	if budget <= titleLen+16 || len(items) == 0 {
		return "", nil, 0
	}
	contentCap := 92
	if budget < 540 {
		contentCap = 68
	}
	if budget < 320 {
		contentCap = 46
	}
	var b strings.Builder
	b.WriteString(title)
	spent := titleLen
	picked := make([]Memory, 0, len(items))
	for _, m := range items {
		dateStr := m.OccurredAt
		if len(dateStr) >= 10 {
			dateStr = dateStr[:10]
		}
		pinMark := ""
		if m.Pinned {
			pinMark = "★"
		}
		prefix := fmt.Sprintf("- [%s]%s %s：", dateStr, pinMark, trimRunes(strings.TrimSpace(m.Title), 28))
		body := strings.ReplaceAll(strings.TrimSpace(m.Content), "\n", " ")
		line := prefix + trimRunes(body, contentCap) + "\n"
		ll := runeLen(line)
		if spent+ll > budget {
			rem := budget - spent - runeLen(prefix) - 1
			if rem >= 16 {
				line = prefix + trimRunes(body, rem) + "\n"
				ll = runeLen(line)
				b.WriteString(line)
				spent += ll
				picked = append(picked, m)
			}
			break
		}
		b.WriteString(line)
		spent += ll
		picked = append(picked, m)
	}
	if len(picked) == 0 {
		return "", nil, 0
	}
	return b.String(), picked, spent
}

const (
	// PluginID is the canonical workspace plugin ID gating Noosphere (default disabled).
	PluginID = "workspace-noosphere"
	// AvatarPluginID is the canonical workspace plugin ID gating Noosphere Avatar / Concierge (default disabled).
	AvatarPluginID = "workspace-noosphere-avatar"
)

// IsPluginEnabled reports whether the workspace-noosphere plugin is currently enabled.
// Missing preference keys fall back to store.DefaultPluginEnabled(PluginID) (false).
func IsPluginEnabled(ctx context.Context, st *store.Store) bool {
	fallback := store.DefaultPluginEnabled(PluginID)
	if st == nil {
		return fallback
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pref, err := st.GetPreference(ctx, store.PrefPluginsEnabled)
	if err != nil || !pref.Exists {
		return fallback
	}
	if saved, ok := pref.Value.(map[string]any); ok {
		if flag, exists := saved[PluginID].(bool); exists {
			return flag
		}
	}
	return fallback
}

// IsAvatarPluginEnabled reports whether Noosphere Avatar / Concierge is effectively enabled.
// Requires workspace-noosphere to be enabled AND workspace-noosphere-avatar to be explicitly enabled
// (default_enabled = false).
func IsAvatarPluginEnabled(ctx context.Context, st *store.Store) bool {
	if !IsPluginEnabled(ctx, st) {
		return false
	}
	if st == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pref, err := st.GetPreference(ctx, store.PrefPluginsEnabled)
	if err != nil || !pref.Exists {
		return false
	}
	if saved, ok := pref.Value.(map[string]any); ok {
		if flag, exists := saved[AvatarPluginID].(bool); exists {
			return flag
		}
	}
	return false
}

// BuildInjectionCapsuleForProject is a lightweight helper called by agentapi governance/delegation
// to automatically infuse the matching Realm's Mind Capsule.
func BuildInjectionCapsuleForProject(ctx context.Context, st *store.Store, projectName string, projectTags []string, workspace, prompt string) (string, string) {
	if st == nil || !IsPluginEnabled(ctx, st) {
		return "", ""
	}
	repo := NewRepository(st, nil)
	res, err := repo.BuildMindCapsule(ctx, CapsuleOptions{
		ProjectName: projectName,
		ProjectTags: projectTags,
		Workspace:   workspace,
		Query:       prompt,
		MaxChars:    1800,
		OnlyAuto:    true,
	})
	if err != nil || strings.TrimSpace(res.Text) == "" {
		return "", ""
	}
	return res.Text, res.RealmName
}

// BuildInjectionCapsuleForStoreProject dynamically resolves a project's real name, custom tags,
// and workspace from store, then synthesizes its strictly isolated auto-inject Mind Capsule.
// Never falls back to hardcoded tags (such as "公司") if the project does not belong to any auto-inject Realm.
func BuildInjectionCapsuleForStoreProject(ctx context.Context, st *store.Store, projectName, projectKey, workspace, query string, maxChars int) (MindCapsuleResponse, bool) {
	if st == nil || !IsPluginEnabled(ctx, st) {
		return MindCapsuleResponse{}, false
	}
	resolved := ResolveProjectContextFromStore(ctx, st, projectName, projectKey, workspace)
	if resolved.ProjectName == "" && len(resolved.Tags) == 0 && resolved.Workspace == "" {
		return MindCapsuleResponse{}, false
	}
	if maxChars <= 0 {
		maxChars = 1800
	}
	repo := NewRepository(st, nil)
	res, err := repo.BuildMindCapsule(ctx, CapsuleOptions{
		ProjectName: resolved.ProjectName,
		ProjectTags: resolved.Tags,
		Workspace:   resolved.Workspace,
		Query:       query,
		MaxChars:    maxChars,
		OnlyAuto:    true,
	})
	if err != nil || strings.TrimSpace(res.Text) == "" {
		return MindCapsuleResponse{}, false
	}
	return res, true
}

func extractQueryTokens(raw string) []string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return nil
	}
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",.;:!?()[]{}<>\"'，。；：！？（）【】、/\\|-_", r)
	})
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		runes := []rune(f)
		if len(runes) < 2 {
			continue
		}
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
		// Add overlapping 2-char CJK bigrams for Chinese phrases so partial matches resonate cleanly
		if len(runes) >= 4 && containsCJK(f) {
			for i := 0; i+2 <= len(runes) && i < 16; i++ {
				seg := string(runes[i : i+2])
				if !seen[seg] {
					seen[seg] = true
					out = append(out, seg)
				}
			}
		}
	}
	return out
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func matchScore(haystack string, tokens []string) int {
	if len(tokens) == 0 || haystack == "" {
		return 0
	}
	lower := strings.ToLower(haystack)
	score := 0
	for _, tok := range tokens {
		if strings.Contains(lower, tok) {
			score += 2
		}
	}
	return score
}

func rankPrinciples(items []Principle, rawQuery string, tokens []string) []Principle {
	type scored struct {
		item  Principle
		score float64
	}
	lowerQ := strings.ToLower(strings.TrimSpace(rawQuery))
	wantsVoice := false
	for _, kw := range []string{"话术", "拟稿", "回复", "沟通", "消息", "语气", "汇报", "微信", "钉钉", "邮件", "熟人", "选项"} {
		if strings.Contains(lowerQ, kw) {
			wantsVoice = true
			break
		}
	}
	arr := make([]scored, 0, len(items))
	for _, p := range items {
		base := p.Confidence * 10
		switch p.Category {
		case "redline":
			base += 8
		case "heuristic", "boundary":
			base += 5
		case "voice":
			base += 4
			if wantsVoice {
				base += 7
			}
		}
		hay := p.Title + " " + p.Statement + " " + p.Rationale + " " + strings.Join(p.Tags, " ")
		base += float64(matchScore(hay, tokens)) * 3
		arr = append(arr, scored{item: p, score: base})
	}
	sort.SliceStable(arr, func(i, j int) bool {
		return arr[i].score > arr[j].score
	})
	out := make([]Principle, len(arr))
	for i, s := range arr {
		out[i] = s.item
	}
	return out
}

func rankEntitiesWithGraphDiffusion(items []Entity, relations []Relation, rawQuery string, tokens []string) graphRecallResult {
	res := graphRecallResult{
		DirectSeedIDs: map[string]int{},
		DiffusedIDs:   map[string]int{},
		EntityByID:    make(map[string]Entity, len(items)),
	}
	lowerQuery := strings.ToLower(strings.TrimSpace(rawQuery))

	type scored struct {
		item    Entity
		base    int
		lexical int
		diffuse int
	}
	active := make([]scored, 0, len(items))
	for _, e := range items {
		res.EntityByID[e.ID] = e
		if e.Status == "archived" {
			continue
		}
		base := e.Importance * 3
		if e.IsSelf {
			base += 10
		}
		lex := 0
		if lowerQuery != "" {
			if nm := strings.ToLower(strings.TrimSpace(e.Name)); len([]rune(nm)) >= 2 && strings.Contains(lowerQuery, nm) {
				lex += 22
			}
			for _, al := range e.Aliases {
				if aln := strings.ToLower(strings.TrimSpace(al)); len([]rune(aln)) >= 2 && strings.Contains(lowerQuery, aln) {
					lex += 18
					break
				}
			}
			if lp := strings.ToLower(strings.TrimSpace(e.LinkedProject)); len([]rune(lp)) >= 2 && strings.Contains(lowerQuery, lp) {
				lex += 16
			}
		}
		attrBuf := ""
		if len(e.Attributes) > 0 {
			for k, v := range e.Attributes {
				if v != nil {
					attrBuf += " " + k + " " + fmt.Sprintf("%v", v)
				}
			}
		}
		hay := e.Name + " " + strings.Join(e.Aliases, " ") + " " + e.Summary + " " + e.LinkedProject + " " + strings.Join(e.Tags, " ") + " " + strings.Join(e.LinkedPaths, " ") + attrBuf
		lex += matchScore(hay, tokens) * 4
		active = append(active, scored{item: e, base: base, lexical: lex})
	}

	// Identify direct lexical seeds (top 6 matched entities)
	seeds := make([]scored, 0, len(active))
	for _, s := range active {
		if s.lexical > 0 {
			seeds = append(seeds, s)
		}
	}
	sort.SliceStable(seeds, func(i, j int) bool {
		if seeds[i].lexical != seeds[j].lexical {
			return seeds[i].lexical > seeds[j].lexical
		}
		return seeds[i].base > seeds[j].base
	})
	if len(seeds) > 6 {
		seeds = seeds[:6]
	}
	for _, s := range seeds {
		res.DirectSeedIDs[s.item.ID] = s.lexical
		res.ActivatedByText = true
	}

	// 1-hop relation diffusion from matched seeds
	type scoredRel struct {
		rel   Relation
		score int
	}
	relCands := make([]scoredRel, 0)
	if len(res.DirectSeedIDs) > 0 && len(relations) > 0 {
		for _, rel := range relations {
			fromSeed := res.DirectSeedIDs[rel.FromID]
			toSeed := res.DirectSeedIDs[rel.ToID]
			if fromSeed == 0 && toSeed == 0 {
				continue
			}
			w := rel.Weight
			if w <= 0 {
				w = 2
			}
			if fromSeed > 0 {
				if target, ok := res.EntityByID[rel.ToID]; ok && target.Status != "archived" {
					boost := minInt(24, fromSeed/2+w*3)
					if boost > res.DiffusedIDs[rel.ToID] {
						res.DiffusedIDs[rel.ToID] = boost
					}
				}
			}
			if toSeed > 0 {
				if target, ok := res.EntityByID[rel.FromID]; ok && target.Status != "archived" {
					boost := minInt(24, toSeed/2+w*3)
					if boost > res.DiffusedIDs[rel.FromID] {
						res.DiffusedIDs[rel.FromID] = boost
					}
				}
			}
			edgeScore := fromSeed + toSeed + w*4
			if fromSeed > 0 && toSeed > 0 {
				edgeScore += 14
			}
			relCands = append(relCands, scoredRel{rel: rel, score: edgeScore})
		}
	}

	for i := range active {
		if d := res.DiffusedIDs[active[i].item.ID]; d > 0 {
			active[i].diffuse = d
		}
	}
	sort.SliceStable(active, func(i, j int) bool {
		si := active[i].base + active[i].lexical + active[i].diffuse
		sj := active[j].base + active[j].lexical + active[j].diffuse
		if si != sj {
			return si > sj
		}
		return active[i].lexical > active[j].lexical
	})

	res.Entities = make([]Entity, len(active))
	for i, s := range active {
		res.Entities[i] = s.item
	}

	if len(relCands) > 0 {
		sort.SliceStable(relCands, func(i, j int) bool {
			return relCands[i].score > relCands[j].score
		})
		seenEdge := map[string]bool{}
		for _, rc := range relCands {
			key := rc.rel.FromID + "|" + rc.rel.ToID + "|" + rc.rel.Rel
			if seenEdge[key] {
				continue
			}
			seenEdge[key] = true
			res.Relations = append(res.Relations, rc.rel)
		}
	}
	return res
}

func rankMemoriesGraphAware(items []Memory, tokens []string, recall graphRecallResult) []Memory {
	type scored struct {
		item        Memory
		querySignal int
		totalScore  int
	}

	// Precompute seed & 1-hop diffused entity names for text cross-linking
	seedNames := make([]string, 0, len(recall.DirectSeedIDs))
	for id := range recall.DirectSeedIDs {
		if e, ok := recall.EntityByID[id]; ok && len([]rune(strings.TrimSpace(e.Name))) >= 2 {
			seedNames = append(seedNames, strings.ToLower(strings.TrimSpace(e.Name)))
		}
	}
	diffusedNames := make([]string, 0, len(recall.DiffusedIDs))
	for id := range recall.DiffusedIDs {
		if recall.DirectSeedIDs[id] > 0 {
			continue
		}
		if e, ok := recall.EntityByID[id]; ok && len([]rune(strings.TrimSpace(e.Name))) >= 2 && !e.IsSelf {
			diffusedNames = append(diffusedNames, strings.ToLower(strings.TrimSpace(e.Name)))
		}
	}

	arr := make([]scored, 0, len(items))
	for i, m := range items {
		base := 0
		if m.Pinned {
			base += 16
		}
		if m.Impact == "high" {
			base += 6
		} else if m.Impact == "medium" {
			base += 3
		}
		if i < 10 {
			base += 10 - i
		}

		hay := m.Title + " " + m.Content + " " + strings.Join(m.Tags, " ")
		lowerHay := strings.ToLower(hay)
		qSig := matchScore(hay, tokens) * 5

		// Graph-aware entity ID intersection boost
		for _, eid := range m.EntityIDs {
			if recall.DirectSeedIDs[eid] > 0 {
				qSig += 16
			} else if recall.DiffusedIDs[eid] > 0 {
				qSig += 10
			}
		}
		// Name mention boost for seed & 1-hop diffused entities
		for _, sn := range seedNames {
			if strings.Contains(lowerHay, sn) {
				qSig += 12
				break
			}
		}
		for _, dn := range diffusedNames {
			if strings.Contains(lowerHay, dn) {
				qSig += 8
				break
			}
		}

		arr = append(arr, scored{item: m, querySignal: qSig, totalScore: base + qSig})
	}

	// Partition so pinned high-priority decision memories are NEVER crowded out,
	// while still surfacing up to 2 strong query/graph-diffused memories right up front.
	var pinnedMatched, unpinnedStrong, pinnedRest, unpinnedRest []scored
	for _, s := range arr {
		if s.item.Pinned {
			if s.querySignal >= 10 {
				pinnedMatched = append(pinnedMatched, s)
			} else {
				pinnedRest = append(pinnedRest, s)
			}
		} else if s.querySignal >= 14 {
			unpinnedStrong = append(unpinnedStrong, s)
		} else {
			unpinnedRest = append(unpinnedRest, s)
		}
	}
	sortDesc := func(list []scored) {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].totalScore != list[j].totalScore {
				return list[i].totalScore > list[j].totalScore
			}
			return list[i].querySignal > list[j].querySignal
		})
	}
	sortDesc(pinnedMatched)
	sortDesc(unpinnedStrong)
	sortDesc(pinnedRest)
	sortDesc(unpinnedRest)

	out := make([]Memory, 0, len(arr))
	for _, s := range pinnedMatched {
		out = append(out, s.item)
	}
	// Up to 2 high-confidence query/1-hop-diffused memories immediately beside pinned matches
	strongFront := unpinnedStrong
	var strongTail []scored
	if len(strongFront) > 2 {
		strongTail = strongFront[2:]
		strongFront = strongFront[:2]
	}
	for _, s := range strongFront {
		out = append(out, s.item)
	}
	for _, s := range pinnedRest {
		out = append(out, s.item)
	}
	for _, s := range strongTail {
		out = append(out, s.item)
	}
	for _, s := range unpinnedRest {
		out = append(out, s.item)
	}
	return out
}

func runeLen(s string) int {
	return len([]rune(s))
}

func normalizeCleanPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(s, `\\?\`)
	s = strings.ReplaceAll(s, `\`, `/`)
	s = strings.TrimRight(s, "/")
	return strings.ToLower(s)
}

func trimRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}

func principleCategoryLabel(cat string) string {
	switch cat {
	case "redline":
		return "硬底线"
	case "heuristic":
		return "权衡尺度"
	case "boundary":
		return "职责边界"
	case "voice":
		return "表达风格"
	case "value":
		return "价值观"
	default:
		return "心智原则"
	}
}

func entityKindLabel(kind string) string {
	switch kind {
	case "person":
		return "人物"
	case "org":
		return "组织"
	case "project":
		return "项目"
	case "system":
		return "系统"
	case "asset":
		return "资产"
	case "goal":
		return "目标"
	case "place":
		return "场所"
	case "habit":
		return "节律"
	default:
		return "概念"
	}
}
