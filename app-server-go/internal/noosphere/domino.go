package noosphere

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// SimulateDomino executes Engine 6A: Star Map 1~3 hop Domino Blast-Radius Risk Simulation.
// Given a source node and a hypothetical disruption scenario, it traces cascading impact waves,
// flags threatened redlines, identifies leaders/stakeholders to notify early, and drafts a heads-up script.
func (r *Repository) SimulateDomino(ctx context.Context, req DominoRequest) (DominoResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return DominoResponse{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	entities, _ := r.ListEntities(ctx, realmID)
	if len(entities) == 0 {
		entities, _ = r.ListEntities(ctx, "")
	}
	relations, _ := r.ListRelations(ctx, realmID)
	if len(relations) == 0 {
		relations, _ = r.ListRelations(ctx, "")
	}

	entByID := make(map[string]Entity, len(entities))
	for _, e := range entities {
		entByID[e.ID] = e
	}
	source, ok := entByID[strings.TrimSpace(req.EntityID)]
	if !ok {
		return DominoResponse{}, fmt.Errorf("未找到推演起点星体：%s", req.EntityID)
	}
	scenario := strings.TrimSpace(req.Scenario)
	if scenario == "" {
		switch source.Kind {
		case "org":
			scenario = "交付延期两周或关键接口违约"
		case "system":
			scenario = "生产变更故障或安全合规阻断"
		case "person":
			scenario = "关键决策延迟或协同链路阻塞"
		default:
			scenario = "里程碑延期或范围突变"
		}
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

	loopsResp, _ := r.ComputeOpenLoops(ctx, source.RealmID)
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
			impactReason := fmt.Sprintf("经由「%s」传导（第 %d 跳），%s 面临连带进度/协同冲击", strings.Join(path, " → "), cur.hop+1, nb.Name)
			if lpCnt > 0 {
				impactReason += fmt.Sprintf("；当前关联 %d 项未闭环承诺", lpCnt)
			}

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

			if nb.Kind == "person" && (cur.hop == 0 || nb.Importance >= 4 || strings.Contains(relLabel, "拍板") || strings.Contains(relLabel, "汇报") || strings.Contains(relLabel, "负责")) {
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

	// Cross-check Redline Principles threatened by this domino chain
	principles, _ := r.ListPrinciples(ctx, source.RealmID, true)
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
		if scoreTextHybrid(combinedText, "", toks) >= 1.8 || len(triggeredRedlines) == 0 && p.Confidence >= 0.9 {
			triggeredRedlines = append(triggeredRedlines, p.Title)
			if len(triggeredRedlines) >= 3 {
				break
			}
		}
	}

	// Generate concrete mitigation playbook + executive heads-up script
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
	impactedProj := source.Name
	for _, w := range waves {
		if w.EntityKind == "project" || w.EntityKind == "system" {
			impactedProj = w.EntityName
			break
		}
	}
	headsUp := fmt.Sprintf("%s，同步一个前置风险：受「%s」可能出现「%s」影响，关联事项「%s」存在连带波动。我这边已按既定红线准备了两套兜底方案（最小闭环先行/分阶段切换），预计今天下班前给到确认排期，先提前通个气。",
		headsUpTarget, source.Name, scenario, impactedProj)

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
