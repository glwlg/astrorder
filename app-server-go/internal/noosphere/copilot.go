package noosphere

import (
	"context"
	"fmt"
	"strings"
)

var redlineSignalPhrases = []string{
	"先上线", "先演示", "后补安全", "跳过评审", "跳过测试", "绕过", "临时改", "直接上生产",
	"生产直连", "外网直连", "无高可用", "口头约定", "全量切换", "不做回滚", "不脱敏",
	"明文", "硬编码", "免费试用", "先签再说", "不签合同", "拖到下月", "延期", "违约",
}

var commitmentSignalPhrases = []string{
	"我来跟进", "我负责", "我安排", "我发你", "我发给你", "会后发", "我整理", "我确认",
	"下周前", "下周一", "下周二", "下周三", "下周四", "下周五", "周三前", "周五前",
	"明天前", "今天下班前", "今晚前", "月底前", "拉通一下", "给到排期", "给一版方案",
	"承诺", "保证在", "一定按时",
}

func (r *Repository) loadMeetingWhispersUnlocked(ctx context.Context) []MeetingWhisper {
	var list []MeetingWhisper
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefMeetingWhispers, &list)
	}
	if list == nil {
		list = []MeetingWhisper{}
	}
	return list
}

func (r *Repository) appendMeetingWhispers(ctx context.Context, items []MeetingWhisper) {
	if len(items) == 0 || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing := r.loadMeetingWhispersUnlocked(ctx)
	next := append(items, existing...)
	if len(next) > maxMeetingWhispers {
		next = next[:maxMeetingWhispers]
	}
	_ = r.writeJSON(ctx, PrefMeetingWhispers, next)
}

// ListMeetingWhispers returns recent Live Meeting Co-Pilot whispers (optionally filtered by meetingID).
func (r *Repository) ListMeetingWhispers(ctx context.Context, meetingID string, limit int) ([]MeetingWhisper, error) {
	if limit <= 0 || limit > maxMeetingWhispers {
		limit = 30
	}
	meetingID = strings.TrimSpace(meetingID)
	r.mu.Lock()
	all := r.loadMeetingWhispersUnlocked(ctx)
	r.mu.Unlock()

	out := make([]MeetingWhisper, 0, minInt(limit, len(all)))
	for _, w := range all {
		if meetingID != "" && w.MeetingID != meetingID {
			continue
		}
		out = append(out, w)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// EvaluateMeetingUtterance runs Engine 1: Live Meeting Redline Co-Pilot Ear in <20ms completely
// in-process with zero external network latency. It inspects a streaming utterance + speaker label
// against active Redline Principles, Star Map Entity Pulse/Open Loops, and Verbal Commitment patterns.
func (r *Repository) EvaluateMeetingUtterance(ctx context.Context, req MeetingCoPilotRequest) (MeetingCoPilotResponse, error) {
	text := strings.TrimSpace(req.Text)
	if len([]rune(text)) < 4 {
		return MeetingCoPilotResponse{OK: true, Whispers: []MeetingWhisper{}}, nil
	}
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return MeetingCoPilotResponse{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" {
		realmID = "realm_work"
	}
	nowRFC := r.nowRFC3339()
	lowerText := strings.ToLower(text)
	speaker := strings.TrimSpace(req.Speaker)

	entities, _ := r.ListEntities(ctx, realmID)
	principles, _ := r.ListPrinciples(ctx, realmID, true)
	loopsResp, _ := r.ComputeOpenLoops(ctx, realmID)
	identity, _ := r.GetIdentity(ctx)
	selfTokens := buildSelfTokens(identity, entities)

	whispers := make([]MeetingWhisper, 0, 3)

	// Match mentioned entities + speaker entity
	matchedEntities := make([]Entity, 0, 4)
	matchedNames := make([]string, 0, 4)
	seenEnt := map[string]bool{}
	var speakerEntity *Entity

	for _, e := range entities {
		if e.IsSelf {
			continue
		}
		nameL := strings.ToLower(strings.TrimSpace(e.Name))
		if speaker != "" && !isOwnerSelf(speaker, selfTokens) &&
			(strings.EqualFold(speaker, e.Name) || (len([]rune(nameL)) >= 2 && strings.Contains(strings.ToLower(speaker), nameL))) {
			cp := e
			speakerEntity = &cp
			if !seenEnt[e.ID] {
				seenEnt[e.ID] = true
				matchedEntities = append(matchedEntities, e)
				matchedNames = append(matchedNames, e.Name)
			}
			continue
		}
		hit := len([]rune(nameL)) >= 2 && strings.Contains(lowerText, nameL)
		if !hit {
			for _, al := range e.Aliases {
				alL := strings.ToLower(strings.TrimSpace(al))
				if len([]rune(alL)) >= 2 && strings.Contains(lowerText, alL) {
					hit = true
					break
				}
			}
		}
		if hit && !seenEnt[e.ID] {
			seenEnt[e.ID] = true
			matchedEntities = append(matchedEntities, e)
			matchedNames = append(matchedNames, e.Name)
		}
	}

	// 1. Redline Alert Check (<5ms lexical + principle scoring)
	matchedRiskPhrases := make([]string, 0, 3)
	for _, rp := range redlineSignalPhrases {
		if strings.Contains(lowerText, strings.ToLower(rp)) {
			matchedRiskPhrases = append(matchedRiskPhrases, rp)
		}
	}
	triggeredRedlines := make([]string, 0, 3)
	tokens := tokenizeHybrid(text)
	for _, p := range principles {
		if !p.Active || p.Category != "redline" {
			continue
		}
		pTokens := tokenizeHybrid(p.Title + " " + p.Statement)
		sc := scoreTextHybrid(lowerText, "", pTokens)
		if sc >= 1.6 || (len(matchedRiskPhrases) > 0 && scoreTextHybrid(p.Title+" "+p.Statement, "", tokens) >= 1.2) {
			triggeredRedlines = append(triggeredRedlines, p.Title)
			if len(triggeredRedlines) >= 2 {
				break
			}
		}
	}
	if len(triggeredRedlines) == 0 && len(matchedRiskPhrases) > 0 {
		// Attach highest-confidence redline as guard reference if explicit risk phrase spoken
		for _, p := range principles {
			if p.Active && p.Category == "redline" {
				triggeredRedlines = append(triggeredRedlines, p.Title)
				break
			}
		}
	}

	if len(matchedRiskPhrases) > 0 || len(triggeredRedlines) > 0 {
		headline := "红线风险提示"
		if len(triggeredRedlines) > 0 {
			headline = "红线预警 · " + trimRunes(triggeredRedlines[0], 26)
		}
		detail := fmt.Sprintf("检测到高风险表述「%s」，建议当场卡死边界条件，要求书面评审或兜底回滚方案后再放行。",
			fallbackString(strings.Join(matchedRiskPhrases, " / "), trimRunes(text, 28)))
		whispers = append(whispers, MeetingWhisper{
			ID:                randomID("wsp"),
			MeetingID:         strings.TrimSpace(req.MeetingID),
			RealmID:           realmID,
			Seconds:           req.Seconds,
			Speaker:           speaker,
			Kind:              "redline_alert",
			Severity:          "high",
			Headline:          headline,
			Detail:            detail,
			MatchedEntities:   matchedNames,
			TriggeredRedlines: triggeredRedlines,
			CreatedAt:         nowRFC,
		})
	}

	// 2. Verbal Commitment Detection (1-click capture into Memory/Open Loop)
	matchedCommit := ""
	for _, cp := range commitmentSignalPhrases {
		if strings.Contains(text, cp) {
			matchedCommit = cp
			break
		}
	}
	if matchedCommit != "" {
		actor := fallbackString(speaker, "参会人")
		whispers = append(whispers, MeetingWhisper{
			ID:                 randomID("wsp"),
			MeetingID:          strings.TrimSpace(req.MeetingID),
			RealmID:            realmID,
			Seconds:            req.Seconds,
			Speaker:            speaker,
			Kind:               "commitment_detected",
			Severity:           "medium",
			Headline:           fmt.Sprintf("捕获口头承诺（%s · %s）", actor, matchedCommit),
			Detail:             fmt.Sprintf("「%s」—— 建议记录到识海承诺追踪，避免会后遗漏。", trimRunes(text, 72)),
			MatchedEntities:    matchedNames,
			DetectedCommitment: fmt.Sprintf("[%s] %s", actor, trimRunes(text, 96)),
			CreatedAt:          nowRFC,
		})
	}

	// 3. Speaker or Mentioned Entity Open-Loop / Reliability Dossier Whisper
	dossierTarget := speakerEntity
	if dossierTarget == nil && len(matchedEntities) > 0 {
		cp := matchedEntities[0]
		dossierTarget = &cp
	}
	if dossierTarget != nil {
		// Check if target has open loops owed to owner
		var targetLoops []OpenLoop
		overdueCount := 0
		for _, lp := range loopsResp.OwedToMe {
			if lp.EntityID == dossierTarget.ID || strings.Contains(lp.Counterparty, dossierTarget.Name) || strings.Contains(lp.Title, dossierTarget.Name) {
				targetLoops = append(targetLoops, lp)
				if lp.OverdueDays > 0 {
					overdueCount++
				}
			}
		}
		if len(targetLoops) > 0 || dossierTarget.Status == "blocked" || dossierTarget.Status == "watch" {
			reliability := 90 - overdueCount*16 - maxInt(0, len(targetLoops)-overdueCount)*4
			if reliability < 25 {
				reliability = 25
			}
			sev := "info"
			if overdueCount > 0 || dossierTarget.Status == "blocked" {
				sev = "medium"
			}
			headline := fmt.Sprintf("人物/节点底牌 · %s（靠谱度 %d%%）", dossierTarget.Name, reliability)
			detail := fmt.Sprintf("当前有 %d 项待交付未闭环（逾期 %d 项）", len(targetLoops), overdueCount)
			if len(targetLoops) > 0 {
				detail += fmt.Sprintf("；首要事项：「%s」（%s），可顺势当场催定节点。", targetLoops[0].Title, targetLoops[0].StatusLabel)
			} else {
				detail = fmt.Sprintf("该节点当前标记为 %s：%s", dossierTarget.Status, trimRunes(dossierTarget.Summary, 64))
			}
			whispers = append(whispers, MeetingWhisper{
				ID:               randomID("wsp"),
				MeetingID:        strings.TrimSpace(req.MeetingID),
				RealmID:          realmID,
				Seconds:          req.Seconds,
				Speaker:          speaker,
				Kind:             "speaker_dossier",
				Severity:         sev,
				Headline:         headline,
				Detail:           detail,
				MatchedEntities:  []string{dossierTarget.Name},
				ReliabilityScore: reliability,
				CreatedAt:        nowRFC,
			})
		}
	}

	if len(whispers) > 0 {
		r.appendMeetingWhispers(ctx, whispers)
	}

	return MeetingCoPilotResponse{
		OK:       true,
		Whispers: whispers,
	}, nil
}
