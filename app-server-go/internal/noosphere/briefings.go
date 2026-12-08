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
		} else if kind == "morning" {
			m.LastMorningBriefAt = now
		}
	})
	r.mu.Unlock()
	return item, nil
}

// GenerateBattleBriefing builds a Pre-Meeting 30-Second Dossier or Morning/Evening Battle Briefing
// grounded in the Realm's 1-hop diffused Noosphere, Commitment Radar, PreFlight Packs, and Due Decisions.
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
				targetRealm = &realms[i]
				break
			}
		}
	}
	realmName := "工作"
	if targetRealm != nil && targetRealm.Name != "" {
		realmName = targetRealm.Name
	}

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

	// 1. Key People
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
						Detail:   fallbackString(trimRunes(e.Summary, 64), "核心干系人"),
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
			keyPeople = append(keyPeople, BriefingBullet{
				Label:    e.Name,
				Detail:   fallbackString(trimRunes(e.Summary, 64), "关联人物"),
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

	// 4. Title, Summary, Actions & Opening Script
	now := r.now()
	var title, subtitle, summary, openingScript string
	actions := make([]string, 0, 4)

	switch kind {
	case "pre_meeting":
		topicLabel := strings.TrimSpace(req.Topic)
		if topicLabel == "" {
			topicLabel = realmName + "专项对齐会"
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
		actions = append(actions, "会末明确责任人与交付日期，会后自动记录到识海承诺追踪")

	case "evening":
		title = fmt.Sprintf("晚间复盘简报 · %s", now.Format("01-02"))
		subtitle = fmt.Sprintf("%s域 · 待跟进 %d · 待审 %d · 待回访 %d", realmName, loopsResp.Counts["total"], len(packs), len(dueDecisions))
		summary = fmt.Sprintf("今日%s域共有 %d 项待跟进承诺、%d 项待审事项、%d 项到期回访决策。建议确认关键事项，其余交由 03:00 夜间整理自动归档。",
			realmName, loopsResp.Counts["total"], len(packs), len(dueDecisions))
		if len(packs) > 0 {
			actions = append(actions, fmt.Sprintf("优先处理 %d 项待审事项（首项：%s）", len(packs), trimRunes(packs[0].Title, 28)))
		}
		if len(dueDecisions) > 0 {
			actions = append(actions, fmt.Sprintf("完成「%s」决策回访", trimRunes(dueDecisions[0].Title, 24)))
		}
		if len(loopsResp.OwedToMe) > 0 {
			actions = append(actions, "明早跟进逾期项："+loopsResp.OwedToMe[0].Title)
		}

	default: // morning
		title = fmt.Sprintf("晨间简报 · %s", now.Format("01-02"))
		dreamNote := "夜间整理待命"
		if len(dreamRuns) > 0 {
			dreamNote = fmt.Sprintf("昨晚整理提炼 %d 条新提案", dreamRuns[0].CreatedProposals)
		}
		subtitle = fmt.Sprintf("%s域 · %s · 逾期/待追 %d", realmName, dreamNote, len(loopsResp.OwedToMe))
		summary = fmt.Sprintf("早安，%s。今日%s域有 %d 项待审事项、%d 项对方待交付承诺、%d 项到期决策回访。建议优先跟进逾期项并核对关键边界。",
			fallbackOwnerName(identity), realmName, len(packs), len(loopsResp.OwedToMe), len(dueDecisions))
		if len(packs) > 0 {
			actions = append(actions, fmt.Sprintf("优先处理：%s（%s）", trimRunes(packs[0].Title, 28), packs[0].Recommendation))
		}
		if len(loopsResp.OwedToMe) > 0 {
			actions = append(actions, fmt.Sprintf("一键催办：%s（%s）", loopsResp.OwedToMe[0].Title, loopsResp.OwedToMe[0].StatusLabel))
		}
		if len(dueDecisions) > 0 {
			actions = append(actions, fmt.Sprintf("决策回访：%s", trimRunes(dueDecisions[0].Title, 28)))
		}
		if len(actions) == 0 {
			actions = append(actions, "今日节奏平稳，聚焦主线推进与关键交付验收")
		}
	}

	// Optional safe LLM polish for pre_meeting opening script (strictly respects sensitivity guardrail)
	llmCfg := resolveDefaultHelperLLM(ctx, r.store)
	safety := EvaluateLLMChannelSafety(ctx, r.store, targetRealm, query, llmCfg)
	if kind == "pre_meeting" && llmCfg.IsConfigured() && (!safety.RequiresGuard || safety.SafeForSensitive || req.AllowExternalLLM) {
		client := httpClient
		if client == nil {
			client = &http.Client{Timeout: 25 * time.Second}
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		res, callErr := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(260, []llmcompat.ChatMessage{
			{
				Role: "system",
				Content: fmt.Sprintf("你是%s的会前参谋。结合下方识海脉络，用 2 句话写一段适合会议开场直接定调的话术（风格：%s）。仅输出话术正文。",
					fallbackOwnerName(identity), fallbackString(identity.VoiceStyle, "务实果断、边界清晰")),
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
			meta.LastMorningBriefAt = brief.GeneratedAt
		} else {
			meta.LastEveningBriefAt = brief.GeneratedAt
		}
		_ = r.SaveMeta(ctx, meta)
	}
	return brief, nil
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
