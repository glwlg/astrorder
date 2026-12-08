package noosphere

import (
	"context"
	"fmt"
	"strings"
)

func defaultStandingOrders(nowRFC string) []StandingOrder {
	return []StandingOrder{
		{
			ID:             "order_oa_redline_guard",
			RealmID:        "realm_work",
			Name:           "OA 审批红线预审",
			Description:    "捕获 OA 待审变更时，自动核对红线原则并向微信/钉钉推送预审建议（不会自动通过）。",
			TriggerType:    "oa_sentinel",
			AutonomyLevel:  "L3",
			ActionKind:     "preflight_and_push_im",
			ActionTemplate: "核对安全合规与预算红线，形成预审建议并推送 IM。",
			PushIM:         true,
			Enabled:        true,
			BuiltIn:        true,
			CreatedAt:      nowRFC,
			UpdatedAt:      nowRFC,
		},
		{
			ID:             "order_ci_auto_triage",
			RealmID:        "realm_work",
			Name:           "GitLab CI 异常自动排查",
			Description:    "流水线失败或后台任务异常时，自动拉起对应项目 Agent 排查根因并推送简报。",
			TriggerType:    "gitlab_ci",
			AutonomyLevel:  "L2",
			ActionKind:     "dispatch_agent",
			ActionTemplate: "自动排查失败流水线日志并输出最小修复方案，不直接修改主分支。",
			PushIM:         true,
			Enabled:        true,
			BuiltIn:        true,
			CreatedAt:      nowRFC,
			UpdatedAt:      nowRFC,
		},
		{
			ID:             "order_overdue_nudge",
			RealmID:        "realm_work",
			Name:           "逾期承诺自动拟催办",
			Description:    "当「对方待交付」承诺逾期达到 2 天时，按对方角色自动生成温和催办草稿。",
			TriggerType:    "loop_overdue",
			OverdueMinDays: 2,
			AutonomyLevel:  "L2",
			ActionKind:     "draft_nudge",
			ActionTemplate: "生成温和推进版催办草稿，等待确认发出。",
			PushIM:         false,
			Enabled:        true,
			BuiltIn:        true,
			CreatedAt:      nowRFC,
			UpdatedAt:      nowRFC,
		},
		{
			ID:             "order_weekly_saydo",
			RealmID:        "realm_work",
			Name:           "每周精力复盘简报",
			Description:    "定期汇总近 14 天会话、会议、决策与承诺，生成精力复盘报告并推送 IM。",
			TriggerType:    "schedule",
			ScheduleCron:   "FRI 16:00",
			AutonomyLevel:  "L1",
			ActionKind:     "weekly_saydo_digest",
			ActionTemplate: "对比目标原则与实际精力投入分布，提炼 3 条调整建议。",
			PushIM:         true,
			Enabled:        true,
			BuiltIn:        true,
			CreatedAt:      nowRFC,
			UpdatedAt:      nowRFC,
		},
	}
}

func normalizeStandingOrder(in StandingOrder, nowRFC string) StandingOrder {
	out := in
	out.ID = strings.TrimSpace(out.ID)
	if out.ID == "" {
		out.ID = randomID("order")
	}
	out.RealmID = fallbackRealmID(strings.TrimSpace(out.RealmID))
	out.Name = strings.TrimSpace(out.Name)
	if out.Name == "" {
		out.Name = "未命名自动规则"
	}
	out.Description = strings.TrimSpace(out.Description)
	switch strings.ToLower(strings.TrimSpace(out.TriggerType)) {
	case "oa_sentinel", "gitlab_ci", "session_error", "loop_overdue", "schedule", "meeting_redline":
		out.TriggerType = strings.ToLower(strings.TrimSpace(out.TriggerType))
	default:
		out.TriggerType = "schedule"
	}
	switch strings.ToUpper(strings.TrimSpace(out.AutonomyLevel)) {
	case "L1", "L2", "L3":
		out.AutonomyLevel = strings.ToUpper(strings.TrimSpace(out.AutonomyLevel))
	default:
		out.AutonomyLevel = "L2"
	}
	switch strings.ToLower(strings.TrimSpace(out.ActionKind)) {
	case "preflight_and_push_im", "draft_nudge", "dispatch_agent", "weekly_saydo_digest", "push_im_alert":
		out.ActionKind = strings.ToLower(strings.TrimSpace(out.ActionKind))
	default:
		out.ActionKind = "push_im_alert"
	}
	out.MatchKeywords = cleanStrings(out.MatchKeywords)
	out.ScheduleCron = strings.TrimSpace(out.ScheduleCron)
	out.ActionTemplate = strings.TrimSpace(out.ActionTemplate)
	out.IMChannel = strings.TrimSpace(out.IMChannel)
	if out.CreatedAt == "" {
		out.CreatedAt = nowRFC
	}
	out.UpdatedAt = nowRFC
	return out
}

func migrateLegacyBuiltInOrders(list []StandingOrder, nowRFC string) ([]StandingOrder, bool) {
	defaults := defaultStandingOrders(nowRFC)
	byID := make(map[string]StandingOrder, len(defaults))
	for _, d := range defaults {
		byID[d.ID] = d
	}
	legacyNames := map[string]string{
		"order_oa_redline_guard": "OA 审批红线预审官",
		"order_ci_auto_triage":   "GitLab CI 故障自愈哨兵",
		"order_overdue_nudge":    "对方逾期承诺自动拟催办",
		"order_weekly_saydo":     "每周知行偏差与进化简报",
	}
	changed := false
	for i := range list {
		def, ok := byID[list[i].ID]
		if !ok {
			continue
		}
		if list[i].Name == legacyNames[list[i].ID] {
			list[i].Name = def.Name
			changed = true
		}
		if strings.Contains(list[i].Description, "本尊") || strings.Contains(list[i].Description, "知行偏差体检报告") || strings.Contains(list[i].Description, "网页哨兵") {
			list[i].Description = def.Description
			changed = true
		}
		if strings.Contains(list[i].ActionTemplate, "本尊") || strings.Contains(list[i].ActionTemplate, "拍板") {
			list[i].ActionTemplate = def.ActionTemplate
			changed = true
		}
	}
	return list, changed
}

func (r *Repository) loadStandingOrdersUnlocked(ctx context.Context) []StandingOrder {
	nowRFC := r.nowRFC3339()
	var list []StandingOrder
	if r.store != nil {
		if ok, err := r.readJSON(ctx, PrefStandingOrders, &list); err == nil && ok && len(list) > 0 {
			if migrated, changed := migrateLegacyBuiltInOrders(list, nowRFC); changed {
				_ = r.writeJSON(ctx, PrefStandingOrders, migrated)
				return migrated
			}
			return list
		}
	}
	defaults := defaultStandingOrders(nowRFC)
	if r.store != nil {
		_ = r.writeJSON(ctx, PrefStandingOrders, defaults)
	}
	return defaults
}

func (r *Repository) saveStandingOrdersUnlocked(ctx context.Context, list []StandingOrder) error {
	if len(list) > maxStandingOrders {
		list = list[:maxStandingOrders]
	}
	if r.store == nil {
		return nil
	}
	return r.writeJSON(ctx, PrefStandingOrders, list)
}

// ListStandingOrders returns all autonomous reflex rules scoped to a realm (or all realms when empty).
func (r *Repository) ListStandingOrders(ctx context.Context, realmRef string) ([]StandingOrder, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	all := r.loadStandingOrdersUnlocked(ctx)
	r.mu.Unlock()

	realmID := ""
	if strings.TrimSpace(realmRef) != "" {
		realmID = r.ResolveRealmID(ctx, realmRef)
	}
	out := make([]StandingOrder, 0, len(all))
	for _, ord := range all {
		if realmID != "" && ord.RealmID != "" && ord.RealmID != realmID {
			continue
		}
		out = append(out, ord)
	}
	return out, nil
}

// UpsertStandingOrder creates or updates a Standing Order reflex rule.
func (r *Repository) UpsertStandingOrder(ctx context.Context, in StandingOrder) (StandingOrder, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return StandingOrder{}, err
	}
	nowRFC := r.nowRFC3339()
	if strings.TrimSpace(in.RealmID) != "" {
		in.RealmID = r.ResolveRealmID(ctx, in.RealmID)
	}
	norm := normalizeStandingOrder(in, nowRFC)

	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadStandingOrdersUnlocked(ctx)
	updated := false
	for i := range all {
		if all[i].ID == norm.ID {
			norm.CreatedAt = all[i].CreatedAt
			norm.BuiltIn = all[i].BuiltIn
			if norm.RunCount == 0 {
				norm.RunCount = all[i].RunCount
			}
			if norm.LastTriggeredAt == "" {
				norm.LastTriggeredAt = all[i].LastTriggeredAt
			}
			if norm.LastOutcome == "" {
				norm.LastOutcome = all[i].LastOutcome
			}
			all[i] = norm
			updated = true
			break
		}
	}
	if !updated {
		all = append([]StandingOrder{norm}, all...)
	}
	if err := r.saveStandingOrdersUnlocked(ctx, all); err != nil {
		return StandingOrder{}, err
	}
	return norm, nil
}

// DeleteStandingOrder removes a Standing Order by ID.
func (r *Repository) DeleteStandingOrder(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrInvalidInput
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadStandingOrdersUnlocked(ctx)
	next := make([]StandingOrder, 0, len(all))
	found := false
	for _, ord := range all {
		if ord.ID == id {
			found = true
			continue
		}
		next = append(next, ord)
	}
	if !found {
		return ErrNotFound
	}
	return r.saveStandingOrdersUnlocked(ctx, next)
}

// ListReflexLogs returns recent autonomous reflex execution audit logs (newest first).
func (r *Repository) ListReflexLogs(ctx context.Context, limit int) ([]ReflexRunLog, error) {
	if limit <= 0 || limit > maxReflexLogs {
		limit = 30
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var logs []ReflexRunLog
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefReflexLogs, &logs)
	}
	if logs == nil {
		logs = []ReflexRunLog{}
	}
	if len(logs) > limit {
		logs = logs[:limit]
	}
	return logs, nil
}

func (r *Repository) appendReflexLog(ctx context.Context, entry ReflexRunLog) {
	if entry.ID == "" {
		entry.ID = randomID("rflx")
	}
	if entry.RanAt == "" {
		entry.RanAt = r.nowRFC3339()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var logs []ReflexRunLog
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefReflexLogs, &logs)
	}
	logs = append([]ReflexRunLog{entry}, logs...)
	if len(logs) > maxReflexLogs {
		logs = logs[:maxReflexLogs]
	}
	if r.store != nil {
		_ = r.writeJSON(ctx, PrefReflexLogs, logs)
	}
}

func (r *Repository) recordOrderTriggered(ctx context.Context, orderID, outcome string) {
	nowRFC := r.nowRFC3339()
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadStandingOrdersUnlocked(ctx)
	for i := range all {
		if all[i].ID == orderID {
			all[i].RunCount++
			all[i].LastTriggeredAt = nowRFC
			all[i].LastOutcome = trimRunes(strings.TrimSpace(outcome), 160)
			all[i].UpdatedAt = nowRFC
			break
		}
	}
	_ = r.saveStandingOrdersUnlocked(ctx, all)
}

func (r *Repository) matchRedlineTitles(ctx context.Context, realmID, text string) []string {
	principles, _ := r.ListPrinciples(ctx, realmID, true)
	tokens := tokenizeHybrid(text)
	lower := strings.ToLower(text)
	matched := make([]string, 0, 3)
	for _, p := range principles {
		if !p.Active || p.Category != "redline" {
			continue
		}
		pTokens := tokenizeHybrid(p.Title + " " + p.Statement)
		if scoreTextHybrid(lower, "", pTokens) >= 1.5 || scoreTextHybrid(p.Title+" "+p.Statement, "", tokens) >= 1.8 {
			matched = append(matched, p.Title)
			if len(matched) >= 3 {
				break
			}
		}
	}
	return matched
}

// RunStandingOrderNow executes a single Standing Order on demand (manual trigger or scheduled clock),
// recording a full ReflexRunLog and optionally pushing to IM Bridge or delegating a background agent.
func (r *Repository) RunStandingOrderNow(
	ctx context.Context,
	orderID string,
	imSender IMBridgeSender,
	delegator WarRoomDelegator,
) (ReflexRunLog, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return ReflexRunLog{}, err
	}
	r.mu.Lock()
	all := r.loadStandingOrdersUnlocked(ctx)
	r.mu.Unlock()

	var target *StandingOrder
	for i := range all {
		if all[i].ID == strings.TrimSpace(orderID) {
			cp := all[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return ReflexRunLog{}, ErrNotFound
	}
	return r.executeStandingOrder(ctx, *target, "手动立即触发 / 定时巡检", "", nil, imSender, delegator), nil
}

// EvaluateStandingOrdersForEvent matches live sensory events (OA sentinel, GitLab CI, session errors,
// live meeting redline alerts) against all enabled Standing Orders and fires matching reflexes.
func (r *Repository) EvaluateStandingOrdersForEvent(
	ctx context.Context,
	triggerType, title, summary, realmID string,
	pack *PreFlightPack,
	imSender IMBridgeSender,
	delegator WarRoomDelegator,
) []ReflexRunLog {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil
	}
	triggerType = strings.ToLower(strings.TrimSpace(triggerType))
	if triggerType == "" {
		return nil
	}
	r.mu.Lock()
	all := r.loadStandingOrdersUnlocked(ctx)
	r.mu.Unlock()

	haystack := strings.ToLower(title + " " + summary)
	results := make([]ReflexRunLog, 0, 2)
	for _, ord := range all {
		if !ord.Enabled {
			continue
		}
		if ord.TriggerType != triggerType {
			// Also let gitlab_ci order catch session_error when configured with keywords or fallback
			if !(ord.TriggerType == "gitlab_ci" && triggerType == "session_error" && strings.Contains(haystack, "ci")) {
				continue
			}
		}
		if realmID != "" && ord.RealmID != "" && ord.RealmID != realmID {
			continue
		}
		if len(ord.MatchKeywords) > 0 {
			kwHit := false
			for _, kw := range ord.MatchKeywords {
				if strings.Contains(haystack, strings.ToLower(strings.TrimSpace(kw))) {
					kwHit = true
					break
				}
			}
			if !kwHit {
				continue
			}
		}
		logEntry := r.executeStandingOrder(ctx, ord, title, summary, pack, imSender, delegator)
		results = append(results, logEntry)
	}
	return results
}

func (r *Repository) executeStandingOrder(
	ctx context.Context,
	ord StandingOrder,
	triggerTitle, triggerSummary string,
	pack *PreFlightPack,
	imSender IMBridgeSender,
	delegator WarRoomDelegator,
) ReflexRunLog {
	nowRFC := r.nowRFC3339()
	entry := ReflexRunLog{
		ID:             randomID("rflx"),
		OrderID:        ord.ID,
		OrderName:      ord.Name,
		RealmID:        ord.RealmID,
		TriggerType:    ord.TriggerType,
		TriggerSummary: trimRunes(fallbackString(triggerTitle, ord.Name), 120),
		AutonomyLevel:  ord.AutonomyLevel,
		ActionKind:     ord.ActionKind,
		RanAt:          nowRFC,
	}

	combined := triggerTitle + " " + triggerSummary
	if pack != nil {
		combined += " " + pack.Title + " " + pack.Summary
		entry.MatchedRedlines = append(entry.MatchedRedlines, pack.TriggeredRedlines...)
	}
	if len(entry.MatchedRedlines) == 0 && strings.TrimSpace(combined) != "" {
		entry.MatchedRedlines = r.matchRedlineTitles(ctx, ord.RealmID, combined)
	}

	var pushBody string

	switch ord.ActionKind {
	case "weekly_saydo_digest":
		report, err := r.ComputeSayDoGap(ctx, ord.RealmID, 14)
		if err != nil {
			entry.Status = "failed"
			entry.OutputSummary = "精力复盘计算失败：" + err.Error()
		} else {
			entry.Status = "executed"
			entry.OutputSummary = fmt.Sprintf("目标聚焦度 %d 分（统计 %d 会话 / %d 会议 / %d 承诺）：%s",
				report.AlignmentScore, report.ScannedSessions, report.ScannedMeetings, report.ScannedLoops, report.ExecutiveSummary)
			lines := []string{
				fmt.Sprintf("【星序识海 · 精力复盘周报】聚焦度 %d/100", report.AlignmentScore),
				report.ExecutiveSummary,
			}
			for i, g := range report.Gaps {
				if i >= 2 {
					break
				}
				lines = append(lines, fmt.Sprintf("• 偏差%d：%s → %s", i+1, g.PrincipleOrGoal, g.RecommendedReflex))
			}
			pushBody = strings.Join(lines, "\n")
		}

	case "draft_nudge":
		loopsResp, _ := r.ComputeOpenLoops(ctx, ord.RealmID)
		minDays := ord.OverdueMinDays
		if minDays < 0 {
			minDays = 0
		}
		var picked *OpenLoop
		for i := range loopsResp.OwedToMe {
			if loopsResp.OwedToMe[i].OverdueDays >= minDays {
				cp := loopsResp.OwedToMe[i]
				picked = &cp
				break
			}
		}
		if picked == nil && len(loopsResp.OwedToMe) > 0 {
			cp := loopsResp.OwedToMe[0]
			picked = &cp
		}
		if picked == nil {
			entry.Status = "skipped"
			entry.OutputSummary = "当前无符合逾期条件的「对方待交付」承诺，静默跳过。"
		} else {
			gw, _ := r.DraftGhostwrite(ctx, nil, GhostwriteRequest{
				RealmID:        ord.RealmID,
				TargetEntityID: picked.EntityID,
				TargetName:     fallbackString(picked.Counterparty, picked.EntityName),
				Intent:         fmt.Sprintf("跟进「%s」最新进展并确认交付时间（当前状态：%s）", picked.Title, picked.StatusLabel),
				Channel:        "wechat",
			}, nil)
			draft := ""
			if len(gw.Variants) > 1 {
				draft = gw.Variants[1].Content // 温和推进版
			} else if len(gw.Variants) > 0 {
				draft = gw.Variants[0].Content
			}
			entry.Status = "drafted"
			entry.OutputSummary = fmt.Sprintf("已为「%s · %s」拟好温和催办草稿：%s",
				fallbackString(picked.Counterparty, "对方"), picked.Title, trimRunes(draft, 120))
			pushBody = fmt.Sprintf("【识海提醒 · 逾期催办草稿】\n事项：%s（%s）\n可直接转发：\n%s", picked.Title, picked.StatusLabel, draft)
		}

	case "dispatch_agent":
		if ord.AutonomyLevel == "L3" {
			entry.Status = "escalated_l3"
			entry.OutputSummary = fmt.Sprintf("需人工确认，已挂起等待处理：%s", fallbackString(triggerTitle, ord.ActionTemplate))
			pushBody = fmt.Sprintf("【识海待确认】%s\n%s", ord.Name, entry.OutputSummary)
		} else if delegator != nil {
			prompt := fmt.Sprintf("【识海自动规则：%s】\n触发事件：%s\n详情：%s\n执行约束：%s\n请快速诊断根因并产出可执行修复建议，避免越权变更生产环境。",
				ord.Name, fallbackString(triggerTitle, "例行巡检"), fallbackString(triggerSummary, ord.Description), fallbackString(ord.ActionTemplate, "仅分析并给出最小修复方案"))
			sessKey, agentID, err := delegator(ctx, "规则 · "+ord.Name, prompt, ord.RealmID)
			if err != nil {
				entry.Status = "drafted"
				entry.OutputSummary = fmt.Sprintf("后台 Agent 派发未就绪（%v），已转为待审事项。", err)
			} else {
				entry.Status = "executed"
				entry.OutputSummary = fmt.Sprintf("已自动派发 %s（会话 %s）排查「%s」。", agentID, sessKey, fallbackString(triggerTitle, ord.Name))
			}
			pushBody = fmt.Sprintf("【识海规则已触发】%s\n%s", ord.Name, entry.OutputSummary)
		} else {
			entry.Status = "drafted"
			entry.OutputSummary = fmt.Sprintf("已生成排查清单「%s」：%s", fallbackString(triggerTitle, ord.Name), fallbackString(ord.ActionTemplate, ord.Description))
			pushBody = fmt.Sprintf("【识海规则提示】%s\n%s", ord.Name, entry.OutputSummary)
		}

	case "preflight_and_push_im":
		if pack == nil && strings.TrimSpace(triggerSummary) != "" {
			createdPack, _, _ := r.CreatePreFlightPack(ctx, CreatePreFlightRequest{
				RealmID:       ord.RealmID,
				Source:        ord.TriggerType,
				AutonomyLevel: ord.AutonomyLevel,
				Title:         fallbackString(triggerTitle, ord.Name),
				Summary:       triggerSummary,
			})
			if createdPack.ID != "" {
				pack = &createdPack
			}
		}
		if pack != nil {
			if ord.AutonomyLevel == "L3" {
				entry.Status = "escalated_l3"
			} else {
				entry.Status = "drafted"
			}
			entry.OutputSummary = fmt.Sprintf("预审包已就绪「%s」→ %s", pack.Title, pack.Recommendation)
			redlineLine := ""
			if len(pack.TriggeredRedlines) > 0 {
				redlineLine = "\n命中红线：" + strings.Join(pack.TriggeredRedlines, " / ")
			}
			pushBody = fmt.Sprintf("【识海 %s 预审提醒】%s%s\n建议：%s\n可在星序「识海 · 总览」确认。",
				ord.AutonomyLevel, pack.Title, redlineLine, pack.Recommendation)
		} else {
			pending, _ := r.ListPreFlightPacks(ctx, ord.RealmID, "pending")
			entry.Status = "executed"
			entry.OutputSummary = fmt.Sprintf("巡检完成：当前待审事项 %d 项。", len(pending))
			if len(pending) > 0 {
				pushBody = fmt.Sprintf("【识海预审提醒】当前有 %d 项待审事项，首要事项：%s（%s）。",
					len(pending), pending[0].Title, pending[0].Recommendation)
			}
		}

	default: // push_im_alert
		entry.Status = "executed"
		entry.OutputSummary = fmt.Sprintf("已触发即时预警：%s %s", fallbackString(triggerTitle, ord.Name), trimRunes(triggerSummary, 100))
		pushBody = fmt.Sprintf("【识海即时预警 · %s】\n%s\n%s", ord.Name, fallbackString(triggerTitle, ""), trimRunes(triggerSummary, 220))
	}

	if ord.PushIM && imSender != nil && strings.TrimSpace(pushBody) != "" {
		if sentMsg, err := imSender(ctx, ord.IMChannel, pushBody); err == nil {
			entry.IMPushed = true
			if entry.Status == "executed" {
				entry.Status = "pushed_im"
			}
			if strings.TrimSpace(sentMsg) != "" {
				entry.OutputSummary += "（IM已送达：" + trimRunes(sentMsg, 48) + "）"
			}
		}
	}

	r.recordOrderTriggered(ctx, ord.ID, entry.OutputSummary)
	r.appendReflexLog(ctx, entry)
	return entry
}
