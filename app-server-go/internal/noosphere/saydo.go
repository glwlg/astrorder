package noosphere

import (
	"context"
	"fmt"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/store"
)

type sayDoBucketSpec struct {
	category string
	label    string
	accent   string
	criteria string
}

func sayDoBucketsForDomain(domain string) []sayDoBucketSpec {
	switch domain {
	case "invest":
		return []sayDoBucketSpec{
			{category: "research", label: "深度研究与复盘", accent: "cobalt", criteria: "Deep investment research, earnings/thesis analysis, backtesting, strategy review, or portfolio retrospective."},
			{category: "discipline", label: "纪律与风控执行", accent: "teal", criteria: "Position sizing checks, stop-loss enforcement, risk hedging, or adherence to investment rules."},
			{category: "noise", label: "盘面噪音与追涨", accent: "orange", criteria: "Intraday price watching, emotional chasing, short-term noise, or reactive trading impulses."},
			{category: "allocation", label: "资产配置规划", accent: "mustard", criteria: "Long-term asset allocation, rebalancing, macro planning, cashflow/ETF structure."},
		}
	case "life":
		return []sayDoBucketSpec{
			{category: "family", label: "家人陪伴与重要人际", accent: "teal", criteria: "Family time, parents/partner/kids, friends, gatherings, trips, anniversaries, or meaningful relationships."},
			{category: "health", label: "身心健康与节律", accent: "cobalt", criteria: "Exercise, sleep, medical checkups, diet/allergies, rest, mental well-being, and daily rhythm."},
			{category: "growth", label: "兴趣与自我成长", accent: "mustard", criteria: "Reading, hobbies, personal creation, learning, travel planning, and self-reflection."},
			{category: "chores", label: "日常杂务安排", accent: "orange", criteria: "Errands, bills, home maintenance, logistics, paperwork, and routine life chores."},
		}
	default: // work & custom
		return []sayDoBucketSpec{
			{category: "strategic", label: "核心架构与主线建设", accent: "cobalt", criteria: "Core architecture, product/feature building, design, or main-line project milestones."},
			{category: "governance", label: "会议、周报与审批协同", accent: "mustard", criteria: "Meetings, weekly/status reports, OA approvals, reviews, or stakeholder coordination."},
			{category: "firefight", label: "运维救火与临时排障", accent: "orange", criteria: "Incidents, bug fixes, debugging, ops troubleshooting, alerts, or urgent ad-hoc fixes."},
			{category: "evolution", label: "识海进化与认知复盘", accent: "teal", criteria: "Personal knowledge/Noosphere, automation/tooling improvements, learning, or retrospectives."},
		}
	}
}

// ComputeSayDoGap executes Engine 6B: audits the last N days of actual behavior (live sessions,
// recorded meetings, open loops, formal decisions) against stated Principles & Goals to surface
// realm-aware Attention Breakdown, Say-Do Gaps with Standing Order recommendations, and Wins.
func (r *Repository) ComputeSayDoGap(ctx context.Context, realmRef string, windowDays int) (SayDoGapReport, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return SayDoGapReport{}, err
	}
	if windowDays <= 0 || windowDays > 90 {
		windowDays = 14
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	now := r.now()
	cutoff := now.Add(-time.Duration(windowDays) * 24 * time.Hour)

	principles, _ := r.ListPrinciples(ctx, realmID, true)
	entities, _ := r.ListEntities(ctx, realmID)
	loopsResp, _ := r.ComputeOpenLoops(ctx, realmID)
	decisions := r.loadAllDecisions(ctx)

	var targetRealm *Realm
	var matchedSpecs []matchedProjectSpec
	allRealms, rErr := r.ListRealms(ctx)
	if rErr == nil {
		for i := range allRealms {
			if allRealms[i].ID == realmID {
				cp := allRealms[i]
				targetRealm = &cp
				matchedSpecs = r.findMatchedProjects(ctx, cp)
				break
			}
		}
	}
	domain := realmDomainKind(targetRealm, realmID)
	isNonWorkRealm := targetRealm != nil && domain != "work"

	bucketSpecs := sayDoBucketsForDomain(domain)
	bucketCounts := make(map[string]int, len(bucketSpecs))
	for _, bs := range bucketSpecs {
		bucketCounts[bs.category] = 0
	}

	// Count live sessions in window strictly isolated to the target Realm.
	scannedSessions := 0
	if r.store != nil {
		if sessions, err := r.store.ListSessions(ctx, ""); err == nil {
			// Hoist project/tag/realm snapshots once before scanning sessions to avoid N+1 SQLite queries.
			var (
				allProjects []map[string]any
				tagsMap     map[string][]string
				officeReg   store.OfficeModeRegistry
			)
			if targetRealm != nil && !isNonWorkRealm {
				allProjects, _ = r.store.ListProjects(ctx)
				if len(allProjects) > 0 {
					tagsMap, officeReg, _ = r.store.ReadAllProjectTags(ctx)
				}
			}
			type windowSess struct {
				key       string
				title     string
				project   string
				updatedAt string
			}
			inWindow := make([]windowSess, 0, 24)
			for _, s := range sessions {
				if eph, _ := s["ephemeral"].(bool); eph {
					continue
				}
				if arch, _ := s["archived"].(bool); arch {
					continue
				}
				updatedRaw, _ := s["updated_at"].(string)
				if ts, ok := parseAnyTimestamp(updatedRaw); ok && ts.Before(cutoff) {
					continue
				}
				title, _ := s["title"].(string)
				proj, _ := s["project_name"].(string)
				wsPath, _ := s["workspace"].(string)

				if targetRealm != nil {
					if isNonWorkRealm {
						if !sessionMatchesRealmProjects(proj, wsPath, matchedSpecs) {
							continue
						}
					} else {
						// Work realm: never attribute other realms' managed workspaces, other realms' projects,
						// or unrelated personal coding projects to realm_work.
						if IsManagedNoosphereWorkspace(wsPath) && !sessionMatchesRealmProjects(proj, wsPath, matchedSpecs) {
							continue
						}
						resolvedProj := resolveProjectContextWithSnapshot(allProjects, tagsMap, officeReg, proj, "", wsPath)
						if otherRm, ok := resolveRealmForProjectFromRealms(allRealms, resolvedProj.ProjectName, resolvedProj.Tags, wsPath); ok && otherRm.ID != targetRealm.ID {
							continue
						}
						if len(matchedSpecs) > 0 {
							if !sessionMatchesRealmProjects(proj, wsPath, matchedSpecs) {
								continue
							}
						} else if resolvedProj.Matched {
							// Project is registered in Astrorder store but matched none of realm_work's tags/names/mounts.
							continue
						}
					}
				}
				scannedSessions++
				aid, _ := s["agent_id"].(string)
				sid, _ := s["id"].(string)
				inWindow = append(inWindow, windowSess{
					key:       aid + "::" + sid,
					title:     strings.TrimSpace(title),
					project:   strings.TrimSpace(proj),
					updatedAt: updatedRaw,
				})
			}

			// One cached batched Decision Model call for up to 24 sessions
			decidedBuckets := map[int]string{}
			if len(inWindow) > 0 {
				batchN := minInt(len(inWindow), 24)
				sessState := make([]map[string]any, 0, batchN)
				questions := make(map[string]any, batchN)
				criteriaMap := make(map[string]string, len(bucketSpecs))
				for _, bs := range bucketSpecs {
					criteriaMap[bs.category] = bs.criteria
				}
				var sig strings.Builder
				sig.WriteString(realmID + ":" + domain)
				goalNames := make([]string, 0, 6)
				for _, e := range entities {
					if (e.Kind == "goal" || e.Kind == "project" || e.Kind == "asset") && len(goalNames) < 6 {
						goalNames = append(goalNames, e.Name)
					}
				}
				for i := 0; i < batchN; i++ {
					ws := inWindow[i]
					sessState = append(sessState, map[string]any{
						"index":   i,
						"title":   ws.title,
						"project": ws.project,
					})
					sig.WriteString("|")
					sig.WriteString(ws.key)
					sig.WriteString(":")
					sig.WriteString(ws.title)
					questions[fmt.Sprintf("sess_%d", i)] = map[string]any{
						"type": "choice",
						"instructions": fmt.Sprintf(
							"Classify session index %d (title=%q, project=%q) into the single best attention bucket relative to state.goals.",
							i, ws.title, ws.project,
						),
						"criteria": criteriaMap,
					}
				}
				requireSafe := RealmRequiresSensitivityGuard(ctx, r.store, targetRealm, "")
				if evalRes, evalErr := decision.Evaluate(ctx, r.store, decision.EvalRequest{
					Feature: "noosphere.saydo",
					State: map[string]any{
						"domain":   domain,
						"goals":    goalNames,
						"sessions": sessState,
					},
					Questions:          questions,
					CacheKey:           "saydo:" + shortHash(sig.String()),
					CacheTTL:           10 * time.Minute,
					Timeout:            10 * time.Second,
					RequireSafeChannel: requireSafe,
					HTTPClient:         r.getHTTPClient(),
				}); evalErr == nil {
					for i := 0; i < batchN; i++ {
						ans := evalRes.Choice(fmt.Sprintf("sess_%d", i))
						if _, ok := bucketCounts[ans.Choice]; ok && (!ans.HasConfidence || ans.Confidence >= 0.65) {
							decidedBuckets[i] = ans.Choice
						}
					}
				}
			}

			for i, ws := range inWindow {
				if bucket, ok := decidedBuckets[i]; ok {
					bucketCounts[bucket]++
					continue
				}
				bucketCounts[classifySessionAttentionHeuristicForDomain(domain, ws.title, ws.project)]++
			}
		}
	}

	// Count recent meetings in window (Work / Panoramic only; never leak office meetings into Life/Invest)
	scannedMeetings := 0
	if r.store != nil && !isNonWorkRealm {
		if recs, err := meetings.ListMeetings(ctx, r.store); err == nil {
			for _, m := range recs {
				if ts, ok := parseAnyTimestamp(fallbackString(m.UpdatedAt, m.CreatedAt)); ok && ts.Before(cutoff) {
					continue
				}
				if targetRealm != nil && !r.projectBelongsToRealm(ctx, m.ProjectKey, *targetRealm, targetRealm.ID == "realm_work") {
					continue
				}
				scannedMeetings++
				bucketCounts["governance"]++
			}
		}
	}

	// Filter decisions & pending calibration reviews
	recentDecisions := 0
	dueReviews := 0
	calibratedTotal := 0
	accurateTotal := 0
	for _, d := range decisions {
		if realmID != "" && d.RealmID != "" && d.RealmID != realmID {
			continue
		}
		if ts, ok := parseAnyTimestamp(d.DecidedAt); ok && !ts.Before(cutoff) {
			recentDecisions++
		}
		if d.Outcome == "pending" {
			if dueTs, ok := parseAnyTimestamp(d.ReviewDueAt); ok && !dueTs.After(now) {
				dueReviews++
			}
		} else {
			calibratedTotal++
			if d.Outcome == "accurate" {
				accurateTotal++
			}
		}
	}

	overdueOwed := 0
	for _, lp := range loopsResp.OwedToMe {
		if lp.OverdueDays > 0 {
			overdueOwed++
		}
	}
	overdueMine := 0
	for _, lp := range loopsResp.MyCommitments {
		if lp.OverdueDays > 0 {
			overdueMine++
		}
	}
	totalLoops := len(loopsResp.OwedToMe) + len(loopsResp.MyCommitments) + len(loopsResp.StalledLoops)

	// Build normalized Attention Breakdown
	totalEvents := 0
	slices := make([]AttentionSlice, 0, len(bucketSpecs))
	for _, bs := range bucketSpecs {
		cnt := bucketCounts[bs.category]
		totalEvents += cnt
		slices = append(slices, AttentionSlice{
			Category: bs.category,
			Label:    bs.label,
			Count:    cnt,
			Accent:   bs.accent,
		})
	}
	if totalEvents > 0 {
		sumPct := 0
		for i := range slices {
			slices[i].Percent = (slices[i].Count * 100) / totalEvents
			sumPct += slices[i].Percent
		}
		if sumPct < 100 {
			slices[0].Percent += 100 - sumPct
		}
	}

	// Detect concrete realm-aware Say-Do Gaps
	gaps := make([]SayDoGapItem, 0, 5)
	wins := make([]string, 0, 4)
	score := 90

	switch domain {
	case "invest":
		noisePct := slices[2].Percent
		if noisePct >= 30 || bucketCounts["noise"] >= 4 {
			score -= 16
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_invest_noise",
				Severity:             "high",
				PrincipleOrGoal:      "聚焦深度研究与风控纪律，远离盘面噪音追涨",
				ActualBehavior:       fmt.Sprintf("近 %d 天有 %d 次偏短期情绪/盯盘会话（占投资域精力 %d%%）", windowDays, bucketCounts["noise"], noisePct),
				EvidenceSummary:      "高频盯盘和情绪化交易最容易破坏仓位上限与止损纪律。",
				RecommendedReflex:    "把临时想法先沉淀为观察清单，固定收盘后复盘而非盘中冲动决策。",
				SuggestedOrderName:   "每周投资纪律复盘",
				SuggestedTriggerType: "schedule",
			})
		} else if scannedSessions > 0 {
			wins = append(wins, fmt.Sprintf("投资精力结构稳健：盘面噪音仅占 %d%%，研究与纪律保持主导。", noisePct))
		}
		if dueReviews > 0 {
			score -= minInt(14, dueReviews*5)
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_invest_calibration",
				Severity:             "medium",
				PrincipleOrGoal:      "关键交易/配置判断按期回访校准",
				ActualBehavior:       fmt.Sprintf("有 %d 条投资决策已到复盘期尚未录入结果", dueReviews),
				EvidenceSummary:      "及时校准判断胜率与证伪原因，才能真正进化个人交易体系。",
				RecommendedReflex:    "开启每周复盘提醒，对照实际走势完成决策校准。",
				SuggestedOrderName:   "每周投资决策校准提醒",
				SuggestedTriggerType: "schedule",
			})
		} else if calibratedTotal > 0 {
			rate := (accurateTotal * 100) / calibratedTotal
			wins = append(wins, fmt.Sprintf("投资决策回访完整：已完成 %d 次复盘校准，命中率 %d%%。", calibratedTotal, rate))
		}

	case "life":
		choresPct := slices[3].Percent
		if choresPct >= 35 || bucketCounts["chores"] >= 4 {
			score -= 12
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_life_chores",
				Severity:             "medium",
				PrincipleOrGoal:      "把时间留给家人陪伴、健康作息与真正热爱的事",
				ActualBehavior:       fmt.Sprintf("近 %d 天日常杂务占生活域互动 %d%%（%d 次）", windowDays, choresPct, bucketCounts["chores"]),
				EvidenceSummary:      "琐碎杂务集中挤占周末与晚间休息，容易挤压陪伴与恢复精力。",
				RecommendedReflex:    "把例行杂务集中到一个固定时段批量处理，周末优先留给家人和休息。",
				SuggestedOrderName:   "周末生活节奏小提醒",
				SuggestedTriggerType: "schedule",
			})
		} else if scannedSessions > 0 {
			wins = append(wins, fmt.Sprintf("生活节奏舒适：杂务占比仅 %d%%，陪伴与健康保持良好平衡。", choresPct))
		}
		if overdueMine > 0 {
			score -= minInt(12, overdueMine*4)
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_life_commitments",
				Severity:             "medium",
				PrincipleOrGoal:      "对自己与家人的重要约定按时兑现",
				ActualBehavior:       fmt.Sprintf("当前有 %d 项生活约定或提醒已过计划时间", overdueMine),
				EvidenceSummary:      "建议尽快安排或温和同步新时间，避免把小事拖成心理负担。",
				RecommendedReflex:    "在生活域晨间提醒里置顶近期约定，提前错开工作加班时段。",
				SuggestedOrderName:   "生活重要约定提醒",
				SuggestedTriggerType: "schedule",
			})
		}

	default: // work & custom
		firefightPct := slices[2].Percent
		exitOpsGoal := ""
		for _, e := range entities {
			if e.Kind == "goal" && (strings.Contains(e.Name, "退出") || strings.Contains(e.Name, "运维") || strings.Contains(e.Name, "架构") || strings.Contains(e.Name, "专注")) {
				exitOpsGoal = e.Name
				break
			}
		}
		if exitOpsGoal == "" {
			for _, p := range principles {
				if strings.Contains(p.Title+p.Statement, "救火") || strings.Contains(p.Title+p.Statement, "琐事") || strings.Contains(p.Title+p.Statement, "聚焦") {
					exitOpsGoal = p.Title
					break
				}
			}
		}
		if firefightPct >= 30 || bucketCounts["firefight"] >= 4 {
			score -= 14
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_firefight_drift",
				Severity:             "high",
				PrincipleOrGoal:      fallbackString(exitOpsGoal, "聚焦高杠杆决策，退出一线重复运维救火"),
				ActualBehavior:       fmt.Sprintf("近 %d 天仍有 %d 次运维/排障救火会话（占总精力 %d%%）", windowDays, bucketCounts["firefight"], firefightPct),
				EvidenceSummary:      "高频一线救火正在挤占核心战略与架构演进带宽。",
				RecommendedReflex:    "开启「CI / 运维异常自动排查」规则，让后台 Agent 先出根因报告与修复方案，你只审结果。",
				SuggestedOrderName:   "运维异常自动排查",
				SuggestedTriggerType: "session_error",
			})
		} else if scannedSessions > 0 {
			wins = append(wins, fmt.Sprintf("精力分配健康：运维排障仅占 %d%%，主线投入保持聚焦。", firefightPct))
		}

		if overdueOwed > 0 {
			score -= minInt(18, overdueOwed*6)
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_overdue_owed",
				Severity:             "high",
				PrincipleOrGoal:      "对外承诺按期闭环",
				ActualBehavior:       fmt.Sprintf("当前有 %d 项「对方待交付」已逾期仍未闭环", overdueOwed),
				EvidenceSummary:      "逾期事项缺乏自动提醒与温和催办节奏，容易拖成交付风险。",
				RecommendedReflex:    "启用「逾期承诺自动拟催办」规则，第一时间确认交付预期。",
				SuggestedOrderName:   "逾期承诺自动催办",
				SuggestedTriggerType: "loop_overdue",
			})
		} else if len(loopsResp.OwedToMe) == 0 {
			wins = append(wins, "对外承诺无逾期：目前没有挂起的外部待交付项。")
		}

		if overdueMine > 0 {
			score -= minInt(15, overdueMine*5)
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_my_commitments",
				Severity:             "medium",
				PrincipleOrGoal:      "我方承诺按时兑现",
				ActualBehavior:       fmt.Sprintf("我方尚有 %d 项承诺已过截止日未标记完成", overdueMine),
				EvidenceSummary:      "建议在每日晨报前优先清掉 1 项我方承诺，或提前向相关方同步新预期。",
				RecommendedReflex:    "在晨间简报中置顶我方逾期承诺，并快速生成预期同步草稿。",
				SuggestedOrderName:   "我方承诺晨间提醒",
				SuggestedTriggerType: "schedule",
			})
		}

		if dueReviews > 0 {
			score -= minInt(12, dueReviews*4)
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_decision_calibration",
				Severity:             "medium",
				PrincipleOrGoal:      "关键决策 7~14 天按期回访复盘",
				ActualBehavior:       fmt.Sprintf("有 %d 条历史决策已到回访期，但尚未录入结果", dueReviews),
				EvidenceSummary:      "未回访的决策记录无法持续更新原则权重，建议按期复盘。",
				RecommendedReflex:    "开启每周五精力复盘简报并推送微信/钉钉，快速完成回访记录。",
				SuggestedOrderName:   "每周决策回访提醒",
				SuggestedTriggerType: "schedule",
			})
		} else if calibratedTotal > 0 {
			rate := (accurateTotal * 100) / calibratedTotal
			wins = append(wins, fmt.Sprintf("决策回访记录完整：已完成 %d 次结果回访，命中率 %d%%。", calibratedTotal, rate))
		}

		if len(loopsResp.StalledLoops) >= 3 {
			score -= 8
			gaps = append(gaps, SayDoGapItem{
				ID:                   "gap_stalled_threads",
				Severity:             "low",
				PrincipleOrGoal:      "核心项目与关键人物保持稳定推进",
				ActualBehavior:       fmt.Sprintf("星图中有 %d 个高优事项或节点已连续停滞", len(loopsResp.StalledLoops)),
				EvidenceSummary:      "长期停滞的核心项目容易在关键评审前暴露风险。",
				RecommendedReflex:    "在星图对停滞节点做一次影响推演，决定主动推进或正式归档。",
				SuggestedOrderName:   "核心节点停滞提醒",
				SuggestedTriggerType: "schedule",
			})
		}
	}

	if len(wins) == 0 {
		wins = append(wins, fmt.Sprintf("识海已沉淀 %d 条原则与 %d 个星图节点，结构清晰。", len(principles), len(entities)))
	}

	if score < 35 {
		score = 35
	}
	if score > 100 {
		score = 100
	}

	var execSummary string
	switch domain {
	case "invest":
		execSummary = fmt.Sprintf("近 %d 天投资域统计 %d 个对话、%d 条正式决策与 %d 项跟进，当前纪律聚焦度 %d/100。",
			windowDays, scannedSessions, recentDecisions, totalLoops, score)
	case "life":
		execSummary = fmt.Sprintf("近 %d 天生活域统计 %d 个对话与 %d 项个人事项，当前生活平衡度 %d/100。",
			windowDays, scannedSessions, totalLoops, score)
	default:
		execSummary = fmt.Sprintf("近 %d 天统计 %d 个会话、%d 场会议与 %d 项承诺，当前目标聚焦度 %d/100。",
			windowDays, scannedSessions, scannedMeetings, totalLoops, score)
	}
	if len(gaps) > 0 {
		execSummary += fmt.Sprintf("首要关注点为「%s」。", gaps[0].PrincipleOrGoal)
	} else {
		execSummary += "原则、承诺与精力投入高度一致，继续保持当前节奏。"
	}

	return SayDoGapReport{
		OK:                 true,
		RealmID:            realmID,
		WindowDays:         windowDays,
		AlignmentScore:     score,
		ScannedSessions:    scannedSessions,
		ScannedMeetings:    scannedMeetings,
		ScannedDecisions:   recentDecisions,
		ScannedLoops:       totalLoops,
		AttentionBreakdown: slices,
		Gaps:               gaps,
		Wins:               wins,
		ExecutiveSummary:   execSummary,
		GeneratedAt:        r.nowRFC3339(),
	}, nil
}

func classifySessionAttentionHeuristic(title, proj string) string {
	return classifySessionAttentionHeuristicForDomain("work", title, proj)
}

func classifySessionAttentionHeuristicForDomain(domain, title, proj string) string {
	comb := strings.ToLower(title + " " + proj)
	switch domain {
	case "invest":
		switch {
		case strings.Contains(comb, "追涨") || strings.Contains(comb, "盯盘") || strings.Contains(comb, "盘中") ||
			strings.Contains(comb, "噪音") || strings.Contains(comb, "短线") || strings.Contains(comb, "情绪") ||
			strings.Contains(comb, "追高") || strings.Contains(comb, "打板"):
			return "noise"
		case strings.Contains(comb, "止损") || strings.Contains(comb, "仓位") || strings.Contains(comb, "风控") ||
			strings.Contains(comb, "纪律") || strings.Contains(comb, "减仓") || strings.Contains(comb, "清仓"):
			return "discipline"
		case strings.Contains(comb, "配置") || strings.Contains(comb, "资产") || strings.Contains(comb, "组合") ||
			strings.Contains(comb, "etf") || strings.Contains(comb, "再平衡") || strings.Contains(comb, "宏观"):
			return "allocation"
		default:
			return "research"
		}
	case "life":
		switch {
		case strings.Contains(comb, "家人") || strings.Contains(comb, "父母") || strings.Contains(comb, "孩子") ||
			strings.Contains(comb, "聚餐") || strings.Contains(comb, "生日") || strings.Contains(comb, "纪念日") ||
			strings.Contains(comb, "陪伴") || strings.Contains(comb, "朋友") || strings.Contains(comb, "出游") ||
			strings.Contains(comb, "旅游") || strings.Contains(comb, "露营"):
			return "family"
		case strings.Contains(comb, "体检") || strings.Contains(comb, "运动") || strings.Contains(comb, "跑步") ||
			strings.Contains(comb, "睡眠") || strings.Contains(comb, "饮食") || strings.Contains(comb, "过敏") ||
			strings.Contains(comb, "看病") || strings.Contains(comb, "复诊") || strings.Contains(comb, "健身") ||
			strings.Contains(comb, "健康"):
			return "health"
		case strings.Contains(comb, "报销") || strings.Contains(comb, "缴费") || strings.Contains(comb, "维修") ||
			strings.Contains(comb, "搬家") || strings.Contains(comb, "快递") || strings.Contains(comb, "杂务") ||
			strings.Contains(comb, "采购") || strings.Contains(comb, "物业") || strings.Contains(comb, "账单"):
			return "chores"
		default:
			return "growth"
		}
	default:
		switch {
		case strings.Contains(comb, "故障") || strings.Contains(comb, "报错") || strings.Contains(comb, "排查") ||
			strings.Contains(comb, "fix") || strings.Contains(comb, "bug") || strings.Contains(comb, "运维") ||
			strings.Contains(comb, "告警") || strings.Contains(comb, "k8s"):
			return "firefight"
		case strings.Contains(comb, "周报") || strings.Contains(comb, "会议") || strings.Contains(comb, "oa") ||
			strings.Contains(comb, "审批") || strings.Contains(comb, "汇报") || strings.Contains(comb, "双周"):
			return "governance"
		case strings.Contains(comb, "识海") || strings.Contains(comb, "投资") || strings.Contains(comb, "复盘") ||
			strings.Contains(comb, "化身") || strings.Contains(comb, "自动化"):
			return "evolution"
		default:
			return "strategic"
		}
	}
}
