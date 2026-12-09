package noosphere

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// resolveEntityByRefOrName finds an entity by ID, symbolic SourceRef, exact name, alias, or name substring.
func resolveEntityByRefOrName(entities []Entity, rawQuery string) (Entity, bool) {
	q := strings.TrimSpace(rawQuery)
	if q == "" {
		return Entity{}, false
	}
	for _, e := range entities {
		if e.ID == q || (e.SourceRef != "" && strings.EqualFold(e.SourceRef, q)) {
			return e, true
		}
	}
	for _, e := range entities {
		if strings.EqualFold(strings.TrimSpace(e.Name), q) {
			return e, true
		}
		for _, al := range e.Aliases {
			if strings.EqualFold(strings.TrimSpace(al), q) {
				return e, true
			}
		}
	}
	qLower := strings.ToLower(q)
	for _, e := range entities {
		if strings.Contains(strings.ToLower(e.Name), qLower) {
			return e, true
		}
	}
	return Entity{}, false
}

// SimulateDomino executes Engine 6A: Star Map 1~3 hop Domino Blast-Radius Risk Simulation.
// Given a source node (by ID, source_ref, or name) and a hypothetical disruption scenario,
// it traces cascading impact waves, flags genuinely matched redlines (never fabricates unmatched ones),
// identifies stakeholders/people to notify early, and drafts a realm-tailored mitigation playbook & script.
func (r *Repository) SimulateDomino(ctx context.Context, req DominoRequest) (DominoResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return DominoResponse{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	entities, _ := r.ListEntities(ctx, realmID)
	if len(entities) == 0 && realmID == "" {
		entities, _ = r.ListEntities(ctx, "")
	}
	source, ok := resolveEntityByRefOrName(entities, req.EntityID)
	if !ok && realmID == "" {
		allEnts, _ := r.ListEntities(ctx, "")
		source, ok = resolveEntityByRefOrName(allEnts, req.EntityID)
		if ok {
			entities, _ = r.ListEntities(ctx, source.RealmID)
		}
	}
	if !ok {
		return DominoResponse{}, fmt.Errorf("%w: 未找到推演起点星体：%s", ErrNotFound, req.EntityID)
	}

	effectiveRealmID := source.RealmID
	if effectiveRealmID == "" {
		effectiveRealmID = realmID
	}
	entities, _ = r.ListEntities(ctx, effectiveRealmID)
	relations, _ := r.ListRelations(ctx, effectiveRealmID)

	var sourceRealm *Realm
	if realms, err := r.ListRealms(ctx); err == nil {
		for i := range realms {
			if realms[i].ID == effectiveRealmID {
				cp := realms[i]
				sourceRealm = &cp
				break
			}
		}
	}
	domain := realmDomainKind(sourceRealm, effectiveRealmID)

	entByID := make(map[string]Entity, len(entities))
	for _, e := range entities {
		entByID[e.ID] = e
	}
	entByID[source.ID] = source

	scenario := strings.TrimSpace(req.Scenario)
	if scenario == "" {
		scenario = defaultDominoScenario(domain, source.Kind)
	}
	maxHops := req.MaxHops
	if maxHops <= 0 || maxHops > 3 {
		maxHops = 3
	}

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

	loopsResp, _ := r.ComputeOpenLoops(ctx, effectiveRealmID)
	loopCountByEntity := map[string]int{}
	for _, lp := range append(append(loopsResp.OwedToMe, loopsResp.MyCommitments...), loopsResp.StalledLoops...) {
		if lp.EntityID != "" {
			loopCountByEntity[lp.EntityID]++
		}
	}

	// Weighted BFS 1..maxHops
	type queueItem struct {
		id         string
		hop        int
		risk       float64
		pathLabels []string
	}
	visited := map[string]bool{source.ID: true}
	queue := []queueItem{{id: source.ID, hop: 0, risk: 100.0}}

	waves := make([]DominoWaveNode, 0, 16)
	impactedEntities := []string{source.ID}
	impactedEdgeSet := map[string]struct{}{}
	notifySet := map[string]struct{}{}
	notifyPeople := make([]string, 0, 6)

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.hop >= maxHops {
			continue
		}
		for _, edge := range adj[cur.id] {
			nb, exists := entByID[edge.otherID]
			if !exists || nb.IsSelf {
				continue
			}
			impactedEdgeSet[edge.rel.ID] = struct{}{}
			if visited[nb.ID] {
				continue
			}
			visited[nb.ID] = true

			weightMul := 0.56 + float64(maxInt(1, edge.rel.Weight))*0.08
			impMul := 0.78 + float64(maxInt(1, nb.Importance))*0.06
			nextRisk := cur.risk * weightMul * impMul
			if nextRisk > 98 {
				nextRisk = 98
			}
			riskInt := int(nextRisk)
			if riskInt < 28 && cur.hop+1 >= 3 {
				continue
			}

			relLabel := fallbackString(edge.rel.Label, edge.rel.Rel)
			path := append(append([]string(nil), cur.pathLabels...), relLabel)
			sev := "medium"
			if cur.hop == 0 || riskInt >= 72 {
				sev = "critical"
			} else if riskInt >= 50 {
				sev = "high"
			}

			lpCnt := loopCountByEntity[nb.ID]
			impactReason := buildDominoImpactReason(domain, path, cur.hop+1, nb.Name, lpCnt)

			waves = append(waves, DominoWaveNode{
				EntityID:     nb.ID,
				EntityName:   nb.Name,
				EntityKind:   nb.Kind,
				Hop:          cur.hop + 1,
				Severity:     sev,
				RiskScore:    riskInt,
				PathLabels:   path,
				ImpactReason: impactReason,
				OpenLoops:    lpCnt,
			})
			impactedEntities = append(impactedEntities, nb.ID)

			if nb.Kind == "person" && (cur.hop == 0 || nb.Importance >= 4 || strings.Contains(relLabel, "拍板") || strings.Contains(relLabel, "汇报") || strings.Contains(relLabel, "负责") || strings.Contains(relLabel, "家人")) {
				if _, seen := notifySet[nb.Name]; !seen {
					notifySet[nb.Name] = struct{}{}
					notifyPeople = append(notifyPeople, nb.Name)
				}
			}

			queue = append(queue, queueItem{
				id:         nb.ID,
				hop:        cur.hop + 1,
				risk:       nextRisk,
				pathLabels: path,
			})
		}
	}

	sort.SliceStable(waves, func(i, j int) bool {
		if waves[i].Hop != waves[j].Hop {
			return waves[i].Hop < waves[j].Hop
		}
		return waves[i].RiskScore > waves[j].RiskScore
	})
	if len(waves) > 14 {
		waves = waves[:14]
	}

	impactedEdges := make([]string, 0, len(impactedEdgeSet))
	for eid := range impactedEdgeSet {
		impactedEdges = append(impactedEdges, eid)
	}

	// Cross-check Redline Principles threatened by this domino chain (STRICT genuine matches only — never fabricate).
	principles, _ := r.ListPrinciples(ctx, effectiveRealmID, true)
	combinedText := strings.ToLower(source.Name + " " + source.Summary + " " + scenario)
	for _, w := range waves {
		combinedText += " " + strings.ToLower(w.EntityName)
	}
	triggeredRedlines := make([]string, 0, 4)
	for _, p := range principles {
		if !p.Active || p.Category != "redline" {
			continue
		}
		toks := tokenizeHybrid(p.Title + " " + p.Statement)
		if scoreTextHybrid(combinedText, "", toks) >= 1.8 {
			triggeredRedlines = append(triggeredRedlines, p.Title)
			if len(triggeredRedlines) >= 3 {
				break
			}
		}
	}

	playbook, headsUp := buildDominoPlaybookAndScript(domain, source, scenario, waves, notifyPeople, triggeredRedlines)

	return DominoResponse{
		OK:                 true,
		SourceEntityID:     source.ID,
		SourceEntityName:   source.Name,
		Scenario:           scenario,
		BlastRadiusCount:   len(waves),
		ImpactedEntityIDs:  impactedEntities,
		ImpactedEdgeIDs:    impactedEdges,
		Waves:              waves,
		TriggeredRedlines:  triggeredRedlines,
		NotifyPeople:       notifyPeople,
		MitigationPlaybook: playbook,
		HeadsUpScript:      headsUp,
		SimulatedAt:        r.nowRFC3339(),
	}, nil
}

func defaultDominoScenario(domain, kind string) string {
	switch domain {
	case "invest":
		switch kind {
		case "asset", "project":
			return "标的回撤触发止损线或核心逻辑被证伪"
		case "org":
			return "行业政策突变或核心业绩不及预期"
		default:
			return "组合波动加剧或流动性收紧"
		}
	case "life":
		switch kind {
		case "person":
			return "时间安排撞车或临时有事变动"
		case "place":
			return "天气交通变化或场地临时调整"
		default:
			return "原定计划临时改期或精力冲突"
		}
	default:
		switch kind {
		case "org":
			return "交付延期两周或关键接口违约"
		case "system":
			return "生产变更故障或安全合规阻断"
		case "person":
			return "关键决策延迟或协同链路阻塞"
		default:
			return "里程碑延期或范围突变"
		}
	}
}

func buildDominoImpactReason(domain string, path []string, hop int, name string, lpCnt int) string {
	chain := strings.Join(path, " → ")
	var reason string
	switch domain {
	case "invest":
		reason = fmt.Sprintf("经由「%s」传导（第 %d 跳），%s 可能承受连带净值或相关性波动", chain, hop, name)
	case "life":
		reason = fmt.Sprintf("经由「%s」联动（第 %d 跳），%s 的时间安排或体验会受到波及", chain, hop, name)
	default:
		reason = fmt.Sprintf("经由「%s」传导（第 %d 跳），%s 面临连带进度/协同冲击", chain, hop, name)
	}
	if lpCnt > 0 {
		reason += fmt.Sprintf("；当前关联 %d 项未闭环事项", lpCnt)
	}
	return reason
}

func buildDominoPlaybookAndScript(domain string, source Entity, scenario string, waves []DominoWaveNode, notifyPeople, triggeredRedlines []string) ([]string, string) {
	impactedTarget := source.Name
	for _, w := range waves {
		if w.EntityKind == "project" || w.EntityKind == "system" || w.EntityKind == "asset" || w.EntityKind == "goal" {
			impactedTarget = w.EntityName
			break
		}
	}

	switch domain {
	case "invest":
		playbook := []string{
			fmt.Sprintf("先核对「%s」在组合中的实际仓位占比，对照「%s」情景确认最大可承受回撤。", source.Name, scenario),
		}
		if len(triggeredRedlines) > 0 {
			playbook = append(playbook, fmt.Sprintf("严格执行风控红线《%s》，触线即按计划减仓或对冲，不做情绪扛单。", triggeredRedlines[0]))
		} else {
			playbook = append(playbook, "提前写明分批减仓/对冲触发条件，检验关联标的之间是否存在同向集中暴露。")
		}
		playbook = append(playbook, "将情景假设与应对边界记入投资决策日志，7 天后复盘校验。")
		script := fmt.Sprintf("风控预案备忘：若「%s」出现「%s」，将直接波及「%s」；按既定纪律执行分批降仓与止损观察，绝不情绪化补仓摊平。",
			source.Name, scenario, impactedTarget)
		return playbook, script

	case "life":
		playbook := []string{
			fmt.Sprintf("针对「%s」可能出现的「%s」，提前准备一个轻松不折腾的备选方案。", source.Name, scenario),
		}
		if len(notifyPeople) > 0 {
			playbook = append(playbook, fmt.Sprintf("提前和 %s 打声招呼沟通备选时间，避免临时赶场或爽约。", strings.Join(notifyPeople[:minInt(3, len(notifyPeople))], "、")))
		}
		if len(triggeredRedlines) > 0 {
			playbook = append(playbook, fmt.Sprintf("照顾好既定边界《%s》，不要为了硬凑行程透支休息。", triggeredRedlines[0]))
		} else {
			playbook = append(playbook, "顺手核对跨工作域日程，把冲突时段提前留白。")
		}
		who := "大家"
		if len(notifyPeople) > 0 {
			who = notifyPeople[0]
		}
		script := fmt.Sprintf("%s，提前跟你说一声：「%s」这边可能会碰到「%s」，我先备了个更轻松的替代安排，万一有变动咱们随时顺手切换，不用急。",
			who, source.Name, scenario)
		return playbook, script

	default: // work & custom
		playbook := []string{
			fmt.Sprintf("立即隔离冲击源「%s」：明确「%s」的止损边界与替代方案，避免波及第 2 跳项目。", source.Name, scenario),
		}
		if len(notifyPeople) > 0 {
			playbook = append(playbook, fmt.Sprintf("提前向关键人（%s）同步风险预警与备选方案，不带裸问题上报。", strings.Join(notifyPeople[:minInt(3, len(notifyPeople))], "、")))
		}
		if len(triggeredRedlines) > 0 {
			playbook = append(playbook, fmt.Sprintf("死守红线《%s》，绝不因赶进度牺牲生产安全与可维护性。", triggeredRedlines[0]))
		} else {
			playbook = append(playbook, "将本次应对拆解为 48 小时可验证里程碑，并录入决策日志设置 7 天回访。")
		}
		headsUpTarget := "各位"
		if len(notifyPeople) > 0 {
			headsUpTarget = notifyPeople[0]
		}
		headsUp := fmt.Sprintf("%s，同步一个前置风险：受「%s」可能出现「%s」影响，关联事项「%s」存在连带波动。我这边已准备了两套兜底方案（最小闭环先行/分阶段切换），预计今天下班前给到确认排期，先提前通个气。",
			headsUpTarget, source.Name, scenario, impactedTarget)
		return playbook, headsUp
	}
}
