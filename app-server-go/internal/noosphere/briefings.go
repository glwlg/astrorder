package noosphere

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/llmcompat"
)

var legacyBriefingReplacer = strings.NewReplacer(
	"晨间作战简报", "晨间简报",
	"日终复盘作战简报", "晚间复盘简报",
	"会前 30 秒作战卡", "会前简报",
	"夜间反刍待命", "夜间整理待命",
	"昨晚反刍提炼", "昨晚整理提炼",
	"夜间反刍", "夜间整理",
	"待本尊拍板预审包", "待审事项",
	"待拍板预审包", "待审事项",
	"待本尊拍板", "待审事项",
	"识海雷达", "识海承诺追踪",
)

func sanitizeLegacyBriefings(list []BattleBriefing) ([]BattleBriefing, bool) {
	changed := false
	for i := range list {
		nextTitle := legacyBriefingReplacer.Replace(list[i].Title)
		nextSub := legacyBriefingReplacer.Replace(list[i].Subtitle)
		nextSum := legacyBriefingReplacer.Replace(list[i].Summary)
		if nextTitle != list[i].Title || nextSub != list[i].Subtitle || nextSum != list[i].Summary {
			list[i].Title = nextTitle
			list[i].Subtitle = nextSub
			list[i].Summary = nextSum
			changed = true
		}
		for j := range list[i].RecommendedActions {
			nextAct := legacyBriefingReplacer.Replace(list[i].RecommendedActions[j])
			if nextAct != list[i].RecommendedActions[j] {
				list[i].RecommendedActions[j] = nextAct
				changed = true
			}
		}
	}
	return list, changed
}

// ListBattleBriefings returns persisted Pre-Meeting Dossiers and Daily Briefings.
func (r *Repository) ListBattleBriefings(ctx context.Context, realmRef string, limit int) ([]BattleBriefing, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	var all []BattleBriefing
	if r.store != nil {
		r.mu.Lock()
		_, _ = r.readJSON(ctx, PrefBriefings, &all)
		if migrated, changed := sanitizeLegacyBriefings(all); changed {
			all = migrated
			_ = r.writeJSON(ctx, PrefBriefings, all)
		}
		r.mu.Unlock()
	}
	out := make([]BattleBriefing, 0, len(all))
	for _, b := range all {
		if realmID != "" && b.RealmID != "" && b.RealmID != realmID {
			continue
		}
		out = append(out, b)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (r *Repository) saveBattleBriefing(ctx context.Context, item BattleBriefing) error {
	if r.store == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []BattleBriefing
	_, _ = r.readJSON(ctx, PrefBriefings, &all)
	next := make([]BattleBriefing, 0, len(all)+1)
	next = append(next, item)
	for _, existing := range all {
		if existing.ID == item.ID {
			continue
		}
		// Keep at most one morning/evening brief per day per realm
		if item.Kind != "pre_meeting" && existing.Kind == item.Kind && existing.RealmID == item.RealmID &&
			sameCalendarDay(existing.GeneratedAt, item.GeneratedAt) {
			continue
		}
		next = append(next, existing)
		if len(next) >= maxBriefings {
			break
		}
	}
	return r.writeJSON(ctx, PrefBriefings, next)
}

// PublishBattleBriefing saves an executive briefing directly authored by a domain avatar session
// (such as a scheduled Work Morning Patrol or Monday Pre-Meeting Prep), replacing today's shallow
// auto-generated brief on the Noosphere home card.
func (r *Repository) PublishBattleBriefing(ctx context.Context, req PublishBriefingRequest) (BattleBriefing, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return BattleBriefing{}, err
	}
	title := strings.TrimSpace(req.Title)
	summary := strings.TrimSpace(req.Summary)
	if title == "" && summary == "" {
		return BattleBriefing{}, fmt.Errorf("%w: title or summary is required", ErrInvalidInput)
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" {
		realmID = "realm_work"
	}
	realmName := "工作"
	if realms, err := r.ListRealms(ctx); err == nil {
		for _, rm := range realms {
			if rm.ID == realmID && rm.Name != "" {
				realmName = rm.Name
				break
			}
		}
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	switch kind {
	case "morning", "evening", "pre_meeting":
	default:
		if strings.TrimSpace(req.Topic) != "" || len(req.Participants) > 0 {
			kind = "pre_meeting"
		} else {
			kind = "morning"
		}
	}
	now := r.nowRFC3339()
	if title == "" {
		dayTag := r.now().Format("01-02")
		switch kind {
		case "evening":
			title = fmt.Sprintf("晚间复盘简报 · %s", dayTag)
		case "pre_meeting":
			title = fmt.Sprintf("会前简报 · %s", fallbackString(strings.TrimSpace(req.Topic), dayTag))
		default:
			title = fmt.Sprintf("晨间简报 · %s", dayTag)
		}
	}
	subtitle := strings.TrimSpace(req.Subtitle)
	if subtitle == "" {
		subtitle = fmt.Sprintf("%s域 · 由领域化身同步发布", realmName)
	}
	item := BattleBriefing{
		ID:                 randomID("brief"),
		RealmID:            realmID,
		RealmName:          realmName,
		Kind:               kind,
		Title:              legacyBriefingReplacer.Replace(title),
		Subtitle:           legacyBriefingReplacer.Replace(subtitle),
		Summary:            legacyBriefingReplacer.Replace(summary),
		Topic:              strings.TrimSpace(req.Topic),
		Participants:       cleanStrings(req.Participants),
		KeyPeople:          nonNilSlice(req.KeyPeople),
		OpenLoops:          nonNilSlice(req.OpenLoops),
		Redlines:           nonNilSlice(req.Redlines),
		OpeningScript:      strings.TrimSpace(req.OpeningScript),
		RecommendedActions: nonNilSlice(cleanStrings(req.RecommendedActions)),
		Source:             "session_published",
		SourceSessionKey:   strings.TrimSpace(req.SourceSessionKey),
		SecurityChannel:    "session_native",
		GeneratedAt:        now,
		Broadcasted:        req.BroadcastAvatar,
	}
	if err := r.saveBattleBriefing(ctx, item); err != nil {
		return BattleBriefing{}, err
	}
	r.mu.Lock()
	_ = r.updateMetaLocked(ctx, func(m *Meta) {
		if kind == "evening" {
			m.LastEveningBriefAt = now
			if m.RealmLastEveningBriefAt == nil {
				m.RealmLastEveningBriefAt = map[string]string{}
			}
			m.RealmLastEveningBriefAt[realmID] = now
		} else if kind == "morning" {
			m.LastMorningBriefAt = now
			if m.RealmLastMorningBriefAt == nil {
				m.RealmLastMorningBriefAt = map[string]string{}
			}
			m.RealmLastMorningBriefAt[realmID] = now
			if req.BroadcastAvatar {
				m.LastMorningDeliveredAt = now
				if m.RealmLastMorningDeliveredAt == nil {
					m.RealmLastMorningDeliveredAt = map[string]string{}
				}
				m.RealmLastMorningDeliveredAt[realmID] = now
			}
		}
	})
	r.mu.Unlock()
	return item, nil
}

// GenerateBattleBriefing builds a realm-tailored Pre-Meeting Dossier or Morning/Evening Briefing
// grounded in the Realm's 1-hop diffused Noosphere, Commitment Radar, PreFlight Packs, Due Decisions,
// and privacy-safe cross-realm schedule conflict radar.
func (r *Repository) GenerateBattleBriefing(ctx context.Context, httpClient *http.Client, req GenerateBriefingRequest) (BattleBriefing, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return BattleBriefing{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" {
		realmID = "realm_work"
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	switch kind {
	case "pre_meeting", "morning", "evening":
	default:
		if strings.TrimSpace(req.Topic) != "" || len(req.Participants) > 0 {
			kind = "pre_meeting"
		} else {
			kind = "morning"
		}
	}

	var targetRealm *Realm
	if realms, err := r.ListRealms(ctx); err == nil {
		for i := range realms {
			if realms[i].ID == realmID {
				cp := realms[i]
				targetRealm = &cp
				break
			}
		}
	}
	realmName := "工作"
	if targetRealm != nil && targetRealm.Name != "" {
		realmName = targetRealm.Name
	}
	domain := realmDomainKind(targetRealm, realmID)

	identity, _ := r.GetIdentity(ctx)
	query := strings.TrimSpace(req.Topic + " " + strings.Join(req.Participants, " "))
	capsule, _ := r.BuildMindCapsule(ctx, CapsuleOptions{
		RealmID:      realmID,
		Query:        query,
		MaxChars:     2400,
		IncludeItems: true,
	})
	loopsResp, _ := r.ComputeOpenLoops(ctx, realmID)
	packs, _ := r.ListPreFlightPacks(ctx, realmID, "pending")
	dueDecisions, _ := r.ListDecisions(ctx, realmID, "due")
	dreamRuns, _ := r.ListDreamRuns(ctx, realmID, 1)
	scheduleHints := r.CollectCrossRealmScheduleHints(ctx, realmID, 7)

	// 1. Key People / Core Entities
	keyPeople := make([]BriefingBullet, 0, 4)
	seenPeople := map[string]bool{}
	for _, pName := range cleanStrings(req.Participants) {
		for _, e := range capsule.Entities {
			if e.Kind == "person" && !e.IsSelf && (strings.Contains(strings.ToLower(e.Name), strings.ToLower(pName)) ||
				strings.Contains(strings.ToLower(pName), strings.ToLower(e.Name))) {
				if !seenPeople[e.ID] {
					seenPeople[e.ID] = true
					keyPeople = append(keyPeople, BriefingBullet{
						Label:    e.Name,
						Detail:   fallbackString(trimRunes(e.Summary, 64), "关联人物"),
						EntityID: e.ID,
						Severity: "normal",
					})
				}
			}
		}
	}
	for _, e := range capsule.Entities {
		if len(keyPeople) >= 4 {
			break
		}
		if e.Kind == "person" && !e.IsSelf && !seenPeople[e.ID] {
			seenPeople[e.ID] = true
			fallbackDetail := "关联人物"
			if domain == "life" {
				fallbackDetail = "重要亲友"
			} else if domain == "invest" {
				fallbackDetail = "关注人物"
			}
			keyPeople = append(keyPeople, BriefingBullet{
				Label:    e.Name,
				Detail:   fallbackString(trimRunes(e.Summary, 64), fallbackDetail),
				EntityID: e.ID,
				Severity: "normal",
			})
		}
	}

	// 2. Priority Open Loops
	openLoopBullets := make([]BriefingBullet, 0, 4)
	candidateLoops := make([]OpenLoop, 0, len(loopsResp.OwedToMe)+len(loopsResp.MyCommitments)+len(loopsResp.StalledLoops))
	candidateLoops = append(candidateLoops, loopsResp.OwedToMe...)
	candidateLoops = append(candidateLoops, loopsResp.MyCommitments...)
	candidateLoops = append(candidateLoops, loopsResp.StalledLoops...)
	for _, lp := range candidateLoops {
		if len(openLoopBullets) >= 4 {
			break
		}
		if kind == "pre_meeting" && query != "" {
			if !matchesAnyToken(lp.Title+" "+lp.Counterparty+" "+lp.EntityName+" "+lp.MeetingTitle, query) && len(openLoopBullets) >= 2 {
				continue
			}
		}
		prefix := lp.StatusLabel
		if lp.Counterparty != "" {
			prefix = lp.Counterparty + " · " + prefix
		}
		openLoopBullets = append(openLoopBullets, BriefingBullet{
			Label:    prefix,
			Detail:   lp.Title,
			EntityID: lp.EntityID,
			Severity: lp.Severity,
		})
	}

	// 3. Hard Redlines & Boundaries
	redlineBullets := make([]BriefingBullet, 0, 3)
	for _, p := range capsule.Principles {
		if len(redlineBullets) >= 3 {
			break
		}
		if p.Category == "redline" || p.Category == "boundary" {
			redlineBullets = append(redlineBullets, BriefingBullet{
				Label:    p.Title,
				Detail:   trimRunes(p.Statement, 72),
				Severity: "high",
			})
		}
	}
	if len(redlineBullets) == 0 {
		for _, p := range capsule.Principles {
			if len(redlineBullets) >= 2 {
				break
			}
			redlineBullets = append(redlineBullets, BriefingBullet{
				Label:    p.Title,
				Detail:   trimRunes(p.Statement, 72),
				Severity: "medium",
			})
		}
	}

	// 4. Realm-aware Title, Summary, Actions & Opening Script
	now := r.now()
	ownerName := fallbackOwnerName(identity)
	var title, subtitle, summary, openingScript string
	actions := make([]string, 0, 5)

	scheduleHeadline := ""
	if len(scheduleHints) > 0 {
		h0 := scheduleHints[0]
		scheduleHeadline = fmt.Sprintf("「%s」（%s）", trimRunes(h0.Title, 26), fallbackString(h0.DateLabel, h0.RealmName))
	}

	switch domain {
	case "invest":
		switch kind {
		case "pre_meeting":
			topicLabel := fallbackString(strings.TrimSpace(req.Topic), realmName+"专题复盘")
			title = "专题复盘 · " + trimRunes(topicLabel, 28)
			subtitle = fmt.Sprintf("%s域 · %d 条风控原则 · %d 项待跟踪事项", realmName, len(redlineBullets), len(openLoopBullets))
			summary = fmt.Sprintf("围绕「%s」已整理投资域相关原则与近期复盘记录。", topicLabel)
			if len(redlineBullets) > 0 {
				summary += "核心风控线：" + redlineBullets[0].Label + "。"
				actions = append(actions, "复核风控底线："+redlineBullets[0].Label)
			}
			if len(dueDecisions) > 0 {
				actions = append(actions, "完成到期策略回访："+trimRunes(dueDecisions[0].Title, 28))
			}
			actions = append(actions, "核对仓位上限、证伪条件与止损预案后再做决策记录")
		case "evening":
			title = fmt.Sprintf("晚间投资复盘 · %s", now.Format("01-02"))
			subtitle = fmt.Sprintf("%s域 · 待回访策略 %d · 待跟进 %d", realmName, len(dueDecisions), loopsResp.Counts["total"])
			summary = fmt.Sprintf("今日投资域共有 %d 项待跟进事项、%d 项到期策略回访。建议冷静对照风控纪律做收盘复盘，避免受短期盘面情绪干扰。",
				loopsResp.Counts["total"], len(dueDecisions))
			if len(dueDecisions) > 0 {
				actions = append(actions, fmt.Sprintf("回访策略结果：%s", trimRunes(dueDecisions[0].Title, 28)))
			}
			if len(redlineBullets) > 0 {
				actions = append(actions, fmt.Sprintf("自查风控纪律：%s", redlineBullets[0].Label))
			}
			if scheduleHeadline != "" {
				actions = append(actions, "留意近期跨域日程："+scheduleHeadline)
			}
			if len(actions) == 0 {
				actions = append(actions, "记录今日盘面观察与纪律执行情况，保持平稳节奏")
			}
		default: // morning
			title = fmt.Sprintf("晨间投资简报 · %s", now.Format("01-02"))
			dreamNote := "夜间整理待命"
			if len(dreamRuns) > 0 {
				dreamNote = fmt.Sprintf("昨晚整理提炼 %d 条新线索", dreamRuns[0].CreatedProposals)
			}
			subtitle = fmt.Sprintf("%s域 · %s · 待回访策略 %d", realmName, dreamNote, len(dueDecisions))
			summary = fmt.Sprintf("早安，%s。今日投资域有 %d 项到期策略回访、%d 条有效风控原则在岗。",
				ownerName, len(dueDecisions), len(redlineBullets))
			if scheduleHeadline != "" {
				summary += "另提醒近期日程：" + scheduleHeadline + "。"
			}
			if len(dueDecisions) > 0 {
				actions = append(actions, fmt.Sprintf("策略回访：%s", trimRunes(dueDecisions[0].Title, 28)))
			}
			if len(redlineBullets) > 0 {
				actions = append(actions, fmt.Sprintf("盘前重温红线：%s", redlineBullets[0].Label))
			}
			if scheduleHeadline != "" {
				actions = append(actions, "防时间冲突："+scheduleHeadline)
			}
			if len(actions) == 0 {
				actions = append(actions, "保持既定仓位纪律，聚焦高确定性研究而非盘中噪音")
			}
		}

	case "life":
		switch kind {
		case "pre_meeting":
			topicLabel := fallbackString(strings.TrimSpace(req.Topic), realmName+"事项准备")
			title = "生活清单 · " + trimRunes(topicLabel, 28)
			subtitle = fmt.Sprintf("%s域 · %d 位关联亲友 · %d 项日程提醒", realmName, len(keyPeople), len(scheduleHints))
			summary = fmt.Sprintf("围绕「%s」已为你整理生活域偏好、关联亲友与近期日程提醒。", topicLabel)
			if scheduleHeadline != "" {
				summary += "需注意近期时间安排：" + scheduleHeadline + "。"
				actions = append(actions, "避开冲突日程："+scheduleHeadline)
			}
			if len(redlineBullets) > 0 {
				actions = append(actions, "留意个人习惯/边界："+redlineBullets[0].Label)
			}
			if len(actions) == 0 {
				actions = append(actions, "按轻松舒适的节奏推进，提前和相关亲友通个气")
			}
		case "evening":
			title = fmt.Sprintf("晚间生活小记 · %s", now.Format("01-02"))
			subtitle = fmt.Sprintf("%s域 · 近期日程 %d · 待办事项 %d", realmName, len(scheduleHints), loopsResp.Counts["total"])
			summary = fmt.Sprintf("今晚放松收尾吧，%s。生活域当前有 %d 项个人待跟进事项，未来 7 天共监测到 %d 条跨域日程与待办提醒。",
				ownerName, loopsResp.Counts["total"], len(scheduleHints))
			if scheduleHeadline != "" {
				summary += "最近一项是" + scheduleHeadline + "。"
				actions = append(actions, "提前确认日程："+scheduleHeadline)
			}
			if len(loopsResp.MyCommitments) > 0 {
				actions = append(actions, "记得安排："+trimRunes(loopsResp.MyCommitments[0].Title, 32))
			}
			if len(actions) == 0 {
				actions = append(actions, "早点休息，明天保持好状态")
			}
		default: // morning
			title = fmt.Sprintf("早安生活简报 · %s", now.Format("01-02"))
			subtitle = fmt.Sprintf("%s域 · 近期防冲突日程 %d · 个人事项 %d", realmName, len(scheduleHints), loopsResp.Counts["total"])
			summary = fmt.Sprintf("早安，%s。生活域今日共有 %d 项个人事项和 %d 条近 7 天跨域日程提醒。",
				ownerName, loopsResp.Counts["total"], len(scheduleHints))
			if scheduleHeadline != "" {
				summary += "近期重点时间节点：" + scheduleHeadline + "，安排个人活动时注意错开。"
				actions = append(actions, "留意跨域时间安排："+scheduleHeadline)
			}
			if len(loopsResp.MyCommitments) > 0 {
				actions = append(actions, "今日个人小事："+trimRunes(loopsResp.MyCommitments[0].Title, 32))
			}
			if len(actions) == 0 {
				actions = append(actions, "今天日程清爽，照顾好作息与饮食节奏")
			}
		}

	default: // work & custom
		switch kind {
		case "pre_meeting":
			topicLabel := strings.TrimSpace(req.Topic)
			if topicLabel == "" {
				if domain == "work" {
					topicLabel = realmName + "专项对齐会"
				} else {
					topicLabel = realmName + "专题讨论"
				}
			}
			title = "会前简报 · " + trimRunes(topicLabel, 28)
			subtitle = fmt.Sprintf("%s域 · %d 位关键人物 · %d 条核心红线", realmName, len(keyPeople), len(redlineBullets))
			summary = buildPreMeetingSummary(topicLabel, keyPeople, openLoopBullets, redlineBullets)
			openingScript = buildPreMeetingScript(identity, topicLabel, openLoopBullets, redlineBullets)
			if len(openLoopBullets) > 0 {
				actions = append(actions, "开场先核对未闭环项："+openLoopBullets[0].Detail)
			}
			if len(redlineBullets) > 0 {
				actions = append(actions, "守住核心底线："+redlineBullets[0].Label)
			}
			if scheduleHeadline != "" {
				actions = append(actions, "留意跨域日程边界："+scheduleHeadline)
			}
			actions = append(actions, "会末明确责任人与交付日期，会后自动记录到识海承诺追踪")

		case "evening":
			title = fmt.Sprintf("晚间复盘简报 · %s", now.Format("01-02"))
			subtitle = fmt.Sprintf("%s域 · 待跟进 %d · 待审 %d · 待回访 %d", realmName, loopsResp.Counts["total"], len(packs), len(dueDecisions))
			summary = fmt.Sprintf("今日%s域共有 %d 项待跟进承诺、%d 项待审事项、%d 项到期回访决策。建议确认关键事项，其余交由 03:00 夜间整理自动归档。",
				realmName, loopsResp.Counts["total"], len(packs), len(dueDecisions))
			if scheduleHeadline != "" {
				summary += "另提醒近期日程：" + scheduleHeadline + "。"
			}
			if len(packs) > 0 {
				actions = append(actions, fmt.Sprintf("优先处理 %d 项待审事项（首项：%s）", len(packs), trimRunes(packs[0].Title, 28)))
			}
			if len(dueDecisions) > 0 {
				actions = append(actions, fmt.Sprintf("完成「%s」决策回访", trimRunes(dueDecisions[0].Title, 24)))
			}
			if len(loopsResp.OwedToMe) > 0 {
				actions = append(actions, "明早跟进逾期项："+loopsResp.OwedToMe[0].Title)
			}
			if scheduleHeadline != "" {
				actions = append(actions, "核对跨域时间冲突："+scheduleHeadline)
			}

		default: // morning
			title = fmt.Sprintf("晨间简报 · %s", now.Format("01-02"))
			dreamNote := "夜间整理待命"
			if len(dreamRuns) > 0 {
				dreamNote = fmt.Sprintf("昨晚整理提炼 %d 条新提案", dreamRuns[0].CreatedProposals)
			}
			subtitle = fmt.Sprintf("%s域 · %s · 逾期/待追 %d", realmName, dreamNote, len(loopsResp.OwedToMe))
			summary = fmt.Sprintf("早安，%s。今日%s域有 %d 项待审事项、%d 项对方待交付承诺、%d 项到期决策回访。建议优先跟进逾期项并核对关键边界。",
				ownerName, realmName, len(packs), len(loopsResp.OwedToMe), len(dueDecisions))
			if scheduleHeadline != "" {
				summary += "近期跨域日程提醒：" + scheduleHeadline + "。"
			}
			if len(packs) > 0 {
				actions = append(actions, fmt.Sprintf("优先处理：%s（%s）", trimRunes(packs[0].Title, 28), packs[0].Recommendation))
			}
			if len(loopsResp.OwedToMe) > 0 {
				actions = append(actions, fmt.Sprintf("跟进逾期项：%s（%s）", loopsResp.OwedToMe[0].Title, loopsResp.OwedToMe[0].StatusLabel))
			}
			if len(dueDecisions) > 0 {
				actions = append(actions, fmt.Sprintf("决策回访：%s", trimRunes(dueDecisions[0].Title, 28)))
			}
			if scheduleHeadline != "" {
				actions = append(actions, "留意跨域日程："+scheduleHeadline)
			}
			if len(actions) == 0 {
				actions = append(actions, "今日节奏平稳，聚焦主线推进与关键交付验收")
			}
		}
	}

	// Safe helper LLM polish via ResolveSafeHelperLLM (works for verified safe/local/masked models across ALL realms).
	llmCfg, safety, llmBlocked := ResolveSafeHelperLLM(ctx, r.store, targetRealm, query, "", "", req.AllowExternalLLM)
	if isHelperModelCallable(llmCfg) && !llmBlocked {
		client := httpClient
		if client == nil {
			client = r.getHTTPClient()
		}
		if client == nil {
			client = &http.Client{Timeout: 25 * time.Second}
		}
		radarBlock := formatScheduleHintLines(scheduleHints, 260)
		if kind == "pre_meeting" && domain == "work" {
			callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			res, callErr := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(260, []llmcompat.ChatMessage{
				{
					Role: "system",
					Content: fmt.Sprintf("你是%s的会前参谋。结合下方识海脉络，用 2 句话写一段适合会议开场直接定调的话术（风格：%s）。仅输出话术正文。",
						ownerName, fallbackString(identity.VoiceStyle, "务实果断、边界清晰")),
				},
				{
					Role:    "user",
					Content: fmt.Sprintf("会议主题：%s\n现状概要：%s\n%s", req.Topic, summary, trimRunes(capsule.Text, 1200)),
				},
			}))
			cancel()
			if callErr == nil && res.Status < 400 && strings.TrimSpace(res.Content) != "" {
				openingScript = strings.TrimSpace(res.Content)
			}
		} else {
			toneGuide := "简洁务实、结论先行"
			switch domain {
			case "life":
				toneGuide = "温暖自然、像贴心生活伙伴，绝不使用“催办”“对齐会”“预审”等职场管理黑话"
			case "invest":
				toneGuide = "冷静理性、聚焦仓位与风控纪律，绝不使用“催办”“对齐会”等职场管理黑话"
			}
			callCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
			res, callErr := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(240, []llmcompat.ChatMessage{
				{
					Role: "system",
					Content: fmt.Sprintf("你是%s在「%s」域的个人简报助手。请基于提供的真实摘要、识海脉络和跨域日程提醒，润色出一段 2~3 句精炼自然的简报正文（语气：%s）。禁止编造事实或泄露敏感正文，只输出正文。",
						ownerName, realmName, toneGuide),
				},
				{
					Role:    "user",
					Content: fmt.Sprintf("简报类型：%s\n草稿摘要：%s\n建议动作：%s\n跨域日程提醒：%s\n%s", kind, summary, strings.Join(actions, "；"), fallbackString(radarBlock, "无"), trimRunes(capsule.Text, 900)),
				},
			}))
			cancel()
			if callErr == nil && res.Status < 400 && strings.TrimSpace(res.Content) != "" {
				summary = strings.TrimSpace(res.Content)
			}
		}
	}

	brief := BattleBriefing{
		ID:                 randomID("brief"),
		RealmID:            realmID,
		RealmName:          realmName,
		Kind:               kind,
		Title:              title,
		Subtitle:           subtitle,
		Summary:            summary,
		Topic:              strings.TrimSpace(req.Topic),
		Participants:       cleanStrings(req.Participants),
		KeyPeople:          nonNilSlice(keyPeople),
		OpenLoops:          nonNilSlice(openLoopBullets),
		Redlines:           nonNilSlice(redlineBullets),
		OpeningScript:      openingScript,
		RecommendedActions: nonNilSlice(actions),
		SecurityChannel:    safety.Channel,
		GeneratedAt:        r.nowRFC3339(),
		Broadcasted:        req.BroadcastAvatar,
	}

	_ = r.saveBattleBriefing(ctx, brief)
	if kind == "morning" || kind == "evening" {
		meta, _ := r.GetMeta(ctx)
		if kind == "morning" {
			if req.WarmOnly {
				// Silent 03:00 pre-warm only updates warmed timestamp so 08:45 formal delivery & IM push still fire.
				meta.LastMorningWarmedAt = brief.GeneratedAt
				if meta.RealmLastMorningWarmedAt == nil {
					meta.RealmLastMorningWarmedAt = map[string]string{}
				}
				meta.RealmLastMorningWarmedAt[realmID] = brief.GeneratedAt
			} else {
				meta.LastMorningBriefAt = brief.GeneratedAt
				if meta.RealmLastMorningBriefAt == nil {
					meta.RealmLastMorningBriefAt = map[string]string{}
				}
				meta.RealmLastMorningBriefAt[realmID] = brief.GeneratedAt
				if req.BroadcastAvatar {
					meta.LastMorningDeliveredAt = brief.GeneratedAt
					if meta.RealmLastMorningDeliveredAt == nil {
						meta.RealmLastMorningDeliveredAt = map[string]string{}
					}
					meta.RealmLastMorningDeliveredAt[realmID] = brief.GeneratedAt
				}
			}
		} else {
			meta.LastEveningBriefAt = brief.GeneratedAt
			if meta.RealmLastEveningBriefAt == nil {
				meta.RealmLastEveningBriefAt = map[string]string{}
			}
			meta.RealmLastEveningBriefAt[realmID] = brief.GeneratedAt
		}
		_ = r.SaveMeta(ctx, meta)
	}
	return brief, nil
}

// FindTodaysBattleBriefing returns an existing briefing of the given kind for realmID generated on
// the same local calendar day as nowRFC, allowing 08:45 morning delivery to reuse a 03:00 pre-warmed draft.
func (r *Repository) FindTodaysBattleBriefing(ctx context.Context, realmRef, kind, nowRFC string) (BattleBriefing, bool) {
	items, err := r.ListBattleBriefings(ctx, realmRef, 12)
	if err != nil {
		return BattleBriefing{}, false
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	if realmID == "" {
		realmID = strings.TrimSpace(realmRef)
	}
	wantKind := strings.ToLower(strings.TrimSpace(kind))
	for _, b := range items {
		if b.RealmID == realmID && strings.EqualFold(b.Kind, wantKind) && sameCalendarDay(b.GeneratedAt, nowRFC) {
			return b, true
		}
	}
	return BattleBriefing{}, false
}

// MarkMorningBriefingDelivered persists formal morning briefing delivery state (reusing a pre-warmed
// draft when present) and records RealmLastMorningDeliveredAt / RealmLastMorningBriefAt.
func (r *Repository) MarkMorningBriefingDelivered(ctx context.Context, brief BattleBriefing, broadcastAvatar bool, deliveredAt string) (BattleBriefing, error) {
	if strings.TrimSpace(deliveredAt) == "" {
		deliveredAt = r.nowRFC3339()
	}
	if broadcastAvatar && !brief.Broadcasted {
		brief.Broadcasted = true
		_ = r.saveBattleBriefing(ctx, brief)
	}
	realmID := strings.TrimSpace(brief.RealmID)
	if realmID == "" {
		realmID = "realm_work"
	}
	r.mu.Lock()
	err := r.updateMetaLocked(ctx, func(m *Meta) {
		m.LastMorningBriefAt = deliveredAt
		if m.RealmLastMorningBriefAt == nil {
			m.RealmLastMorningBriefAt = map[string]string{}
		}
		m.RealmLastMorningBriefAt[realmID] = deliveredAt
		m.LastMorningDeliveredAt = deliveredAt
		if m.RealmLastMorningDeliveredAt == nil {
			m.RealmLastMorningDeliveredAt = map[string]string{}
		}
		m.RealmLastMorningDeliveredAt[realmID] = deliveredAt
	})
	r.mu.Unlock()
	return brief, err
}

func buildPreMeetingSummary(topic string, people, loops, redlines []BriefingBullet) string {
	parts := []string{fmt.Sprintf("围绕「%s」已完成 1 跳图谱检索。", topic)}
	if len(people) > 0 {
		names := make([]string, 0, len(people))
		for _, p := range people {
			names = append(names, p.Label)
		}
		parts = append(parts, "核心人物："+strings.Join(names, " / ")+"。")
	}
	if len(loops) > 0 {
		parts = append(parts, fmt.Sprintf("关联 %d 项待核对承诺（首项：%s）。", len(loops), loops[0].Detail))
	}
	if len(redlines) > 0 {
		parts = append(parts, "首要底线："+redlines[0].Label+"。")
	}
	return strings.Join(parts, "")
}

func buildPreMeetingScript(id Identity, topic string, loops, redlines []BriefingBullet) string {
	if len(redlines) > 0 && len(loops) > 0 {
		return fmt.Sprintf("今天围绕「%s」我们直接对齐两件事：先确认「%s」的明确节点，同时守住「%s」这条底线，定完口径立刻落责。",
			trimRunes(topic, 24), trimRunes(loops[0].Detail, 24), trimRunes(redlines[0].Label, 24))
	}
	if len(redlines) > 0 {
		return fmt.Sprintf("这次「%s」先把边界定清楚：必须满足「%s」，其余执行细节按最小闭环快速推进。",
			trimRunes(topic, 24), trimRunes(redlines[0].Label, 26))
	}
	return fmt.Sprintf("围绕「%s」，大家直接报当前卡点、备选方案和明确交付时间，我们现场定调。", trimRunes(topic, 24))
}

func matchesAnyToken(haystack, query string) bool {
	lh := strings.ToLower(haystack)
	for _, tok := range strings.Fields(strings.ToLower(query)) {
		if len([]rune(tok)) >= 2 && strings.Contains(lh, tok) {
			return true
		}
	}
	return false
}

func sameCalendarDay(a, b string) bool {
	ta, okA := parseAnyTimestamp(a)
	tb, okB := parseAnyTimestamp(b)
	if !okA || !okB {
		return false
	}
	ya, ma, da := ta.Local().Date()
	yb, mb, db := tb.Local().Date()
	return ya == yb && ma == mb && da == db
}
