package noosphere

import (
	"context"
	"fmt"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/meetings"
)

// ComputeSayDoGap executes Engine 6B: audits the last N days of actual behavior (live sessions,
// recorded meetings, open loops, formal decisions) against stated Principles & Goals to surface
// Attention Breakdown, Say-Do Gaps with 1-click Standing Order recommendations, and Wins.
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

	// Count live sessions in window & classify attention buckets
	scannedSessions := 0
	bucketCounts := map[string]int{
		"strategic":  0, // 架构 / 产品核心建设
		"firefight":  0, // 运维救火 / 故障排查 / 临时杂务
		"governance": 0, // 会议 / 汇报 / 审批协同
		"evolution":  0, // 识海 / 自动化 / 投资与复盘
	}
	if r.store != nil {
		if sessions, err := r.store.ListSessions(ctx, ""); err == nil {
			for _, s := range sessions {
				if eph, _ := s["ephemeral"].(bool); eph {
					continue
				}
				updatedRaw, _ := s["updated_at"].(string)
				if ts, ok := parseAnyTimestamp(updatedRaw); ok && ts.Before(cutoff) {
					continue
				}
				scannedSessions++
				title, _ := s["title"].(string)
				proj, _ := s["project_name"].(string)
				comb := strings.ToLower(title + " " + proj)
				switch {
				case strings.Contains(comb, "故障") || strings.Contains(comb, "报错") || strings.Contains(comb, "排查") ||
					strings.Contains(comb, "fix") || strings.Contains(comb, "bug") || strings.Contains(comb, "运维") ||
					strings.Contains(comb, "告警") || strings.Contains(comb, "k8s"):
					bucketCounts["firefight"]++
				case strings.Contains(comb, "周报") || strings.Contains(comb, "会议") || strings.Contains(comb, "oa") ||
					strings.Contains(comb, "审批") || strings.Contains(comb, "汇报") || strings.Contains(comb, "双周"):
					bucketCounts["governance"]++
				case strings.Contains(comb, "识海") || strings.Contains(comb, "投资") || strings.Contains(comb, "复盘") ||
					strings.Contains(comb, "化身") || strings.Contains(comb, "自动化"):
					bucketCounts["evolution"]++
				default:
					bucketCounts["strategic"]++
				}
			}
		}
	}

	// Count recent meetings in window
	scannedMeetings := 0
	if r.store != nil {
		if recs, err := meetings.ListMeetings(ctx, r.store); err == nil {
			for _, m := range recs {
				if ts, ok := parseAnyTimestamp(fallbackString(m.UpdatedAt, m.CreatedAt)); ok && ts.Before(cutoff) {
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
	totalEvents := bucketCounts["strategic"] + bucketCounts["firefight"] + bucketCounts["governance"] + bucketCounts["evolution"]
	slices := []AttentionSlice{
		{Category: "strategic", Label: "核心架构与主线建设", Count: bucketCounts["strategic"], Accent: "cobalt"},
		{Category: "governance", Label: "会议、周报与审批协同", Count: bucketCounts["governance"], Accent: "mustard"},
		{Category: "firefight", Label: "运维救火与临时排障", Count: bucketCounts["firefight"], Accent: "orange"},
		{Category: "evolution", Label: "识海进化与认知复盘", Count: bucketCounts["evolution"], Accent: "teal"},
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

	// Detect concrete Say-Do Gaps
	gaps := make([]SayDoGapItem, 0, 5)
	wins := make([]string, 0, 4)
	score := 90

	// Gap 1: Firefight vs Exit-Ops / Strategic Focus goal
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

	// Gap 2: Overdue Owed-to-Me Commitments not chased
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

	// Gap 3: My Overdue Commitments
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

	// Gap 4: Stalled Decision Calibration Flywheel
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

	// Gap 5: Stalled high-importance entities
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

	if len(wins) == 0 {
		wins = append(wins, fmt.Sprintf("识海已沉淀 %d 条原则与 %d 个星图节点，结构清晰。", len(principles), len(entities)))
	}

	if score < 35 {
		score = 35
	}
	if score > 100 {
		score = 100
	}

	execSummary := fmt.Sprintf("近 %d 天统计 %d 个会话、%d 场会议与 %d 项承诺，当前目标聚焦度 %d/100。",
		windowDays, scannedSessions, scannedMeetings, totalLoops, score)
	if len(gaps) > 0 {
		execSummary += fmt.Sprintf("首要偏差为「%s」，建议设为自动规则持续跟进。", gaps[0].PrincipleOrGoal)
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
