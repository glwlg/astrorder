package noosphere

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

var (
	chitchatNoisePhrases = map[string]bool{
		"ok": true, "okay": true, "yes": true, "no": true, "thanks": true, "thx": true, "done": true,
		"好的": true, "好": true, "收到": true, "谢谢": true, "感谢": true, "可以": true, "行": true,
		"嗯": true, "嗯嗯": true, "知道了": true, "明白": true, "继续": true, "继续吧": true, "再试试": true,
		"帮我看看": true, "看看": true, "辛苦": true, "辛苦了": true, "没问题": true, "1": true,
	}

	debugErrorIndicators = []string{
		"panic:", "goroutine ", "traceback (most recent call last)", "npm err!", "exit status ",
		"error ts", "--- fail:", "compilation failed", "syntaxerror:", "typeerror:", "referenceerror:",
		"cannot read properties of", "undefined is not", "command exited with code", "segmentation fault",
		"stack trace:", "exception in thread", "fatal error:",
	}

	decisionSignalKeywords = []string{
		"拍板", "确定", "决定", "定调", "原则", "底线", "红线", "口径", "结论", "方案", "边界",
		"风控", "止损", "仓位", "里程碑", "风险", "复盘", "统一", "改用", "不涉及", "降级", "落地",
		"优先级", "策略", "审批", "上线", "停报", "专线", "验收", "分工", "架构", "总结", "最终",
		"非我职责", "暂不", "必须", "禁止", "核心", "决策", "共识", "安排", "计划", "目标",
		"decision", "conclusion", "agreed", "milestone", "policy", "architecture",
	}

	strongDecisionKeywords = []string{
		"拍板", "确定", "决定", "定调", "原则", "底线", "红线", "口径", "结论", "边界",
		"风控", "止损", "仓位", "里程碑", "验收", "停报", "降级", "审批", "分工",
		"非我职责", "暂不", "禁止", "决策", "共识",
		"decision", "conclusion", "agreed", "milestone", "policy",
	}

	casualQueryIndicators = []string{
		"天气怎么样", "今天天气", "明天天气", "查天气", "查一下天气", "气温多少", "下雨吗",
		"现在几点", "今天几号", "今天星期几", "讲个笑话", "翻译一下", "weather",
	}

	noosphereMetaIndicators = []string{
		"orreryconstellation", "noosphereunifiedhome", "noosphererepo", "nightly_dreamer",
		"steward_session_key", "mind_capsule", "noosphere:entities", "noosphere:memories",
		"linked_paths", "星体档案", "识海星图", "识海化身", "识海统一对话主页", "心智胶囊",
		"sessions.watch", "夜间反刍", "夜间整理", "自动同化", "抽屉展示", "星图连边",
	}
)

// Assimilate scans live Astrorder sensory streams (todo decision calibrations, recorded meetings,
// and recent sessions in realm-bound projects) and distills deduplicated Soul Proposals.
func (r *Repository) Assimilate(ctx context.Context, req AssimilateRequest) (AssimilateResponse, error) {
	return r.assimilateWithClient(ctx, nil, req)
}

func (r *Repository) assimilateWithClient(ctx context.Context, httpClient *http.Client, req AssimilateRequest) (AssimilateResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return AssimilateResponse{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" {
		realmID = "realm_work"
	}
	realms, _ := r.ListRealms(ctx)
	var activeRealm Realm
	for _, rm := range realms {
		if rm.ID == realmID {
			activeRealm = rm
			break
		}
	}
	if activeRealm.ID == "" {
		activeRealm = Realm{ID: realmID, Name: "工作", ProjectTags: []string{"公司"}}
	}

	sinceTime := parseLookbackTime(req.Since, r.now(), 7*24*time.Hour)
	limit := req.Limit
	if limit <= 0 || limit > 40 {
		limit = 20
	}

	existingEntities, _ := r.ListEntities(ctx, realmID)
	entityByName := map[string]Entity{}
	for _, e := range existingEntities {
		entityByName[strings.ToLower(strings.TrimSpace(e.Name))] = e
	}

	existingMemories, _ := r.ListMemories(ctx, realmID, 500)
	existingMemorySourceIDs := map[string]bool{}
	existingMeetingTitles := map[string]bool{}
	for _, m := range existingMemories {
		if sid := strings.TrimSpace(m.Provenance.SourceID); sid != "" {
			existingMemorySourceIDs[sid] = true
		}
		isMeetingMem := strings.EqualFold(strings.TrimSpace(m.Provenance.SourceType), "meeting")
		if !isMeetingMem {
			for _, t := range m.Tags {
				if strings.TrimSpace(t) == "会议" {
					isMeetingMem = true
					break
				}
			}
		}
		if isMeetingMem {
			if st := normalizeMeetingTitleKey(m.Provenance.SourceTitle); st != "" {
				existingMeetingTitles[st] = true
			}
			if mt := normalizeMeetingTitleKey(m.Title); mt != "" {
				existingMeetingTitles[mt] = true
			}
		}
	}

	// Read concierge steward session key without importing concierge package (avoid import cycle)
	var stewardSessionKey string
	if r.store != nil {
		var conciergeCfg struct {
			StewardSessionKey string `json:"steward_session_key"`
		}
		if ok, _ := r.readJSON(ctx, "concierge:settings", &conciergeCfg); ok {
			stewardSessionKey = strings.TrimSpace(conciergeCfg.StewardSessionKey)
		}
	}

	resp := AssimilateResponse{
		OK:            true,
		RealmID:       realmID,
		Proposals:     []Proposal{},
		AssimilatedAt: r.nowRFC3339(),
	}

	enqueue := func(prop Proposal) {
		if resp.CreatedProposals >= limit {
			return
		}
		saved, created, err := r.EnqueueProposal(ctx, prop)
		if err != nil {
			return
		}
		if created {
			resp.CreatedProposals++
			if req.AutoCommit && saved.Confidence >= 0.85 {
				resolved, _, rErr := r.ResolveProposal(ctx, saved.ID, "accept", nil)
				if rErr == nil {
					saved = resolved
				}
			}
			resp.Proposals = append(resp.Proposals, saved)
		} else {
			resp.SkippedExisting++
		}
	}

	// 1. Ingest Todo Decision Calibrations (office:todo_feedbacks) scoped to this Realm when project_key is present
	if feedbacks, err := settingsapi.ListTodoFeedbacks(ctx, r.store, settingsapi.TodoFeedbackFilter{Limit: 80}); err == nil {
		for _, fb := range feedbacks {
			if t, ok := parseAnyTimestamp(fb.CreatedAt); ok && t.Before(sinceTime) {
				continue
			}
			if !r.projectBelongsToRealm(ctx, fb.ProjectKey, activeRealm, activeRealm.ID == "realm_work") {
				continue
			}
			resp.ScannedFeedbacks++
			dedupe := "fb:" + fb.ID
			switch fb.Decision {
			case settingsapi.TodoDecisionOutOfScope:
				title := "职责边界校准：" + trimRunes(fb.TodoText, 36)
				summary := fmt.Sprintf("你在待办校准中将其标为「非我职责」%s。建议沉淀为本域的职责边界原则，避免后续同类噪音干扰。", formatOptionalReason(fb.Reason))
				enqueue(Proposal{
					RealmID:    realmID,
					Kind:       "principle",
					Title:      title,
					Summary:    summary,
					Confidence: 0.84,
					DedupeKey:  dedupe,
					Payload: map[string]any{
						"realm_id":  realmID,
						"category":  "boundary",
						"title":     title,
						"statement": summary,
						"rationale": fb.Reason,
						"tags":      cleanStrings([]string{"校准", fb.ProjectKey}),
					},
					Provenance: Provenance{
						SourceType:  "todo_feedback",
						SourceID:    fb.ID,
						SourceTitle: fb.TodoText,
						SourcePath:  fb.SourcePath,
						Quote:       fb.Reason,
					},
				})
			case settingsapi.TodoDecisionFixInExecution:
				title := "务实权衡校准：" + trimRunes(fb.TodoText, 36)
				summary := fmt.Sprintf("你选择「降级落地调」%s。保留问题识别敏锐度，但主体可行时不强硬卡停主流程。", formatOptionalReason(fb.Reason))
				enqueue(Proposal{
					RealmID:    realmID,
					Kind:       "memory",
					Title:      title,
					Summary:    summary,
					Confidence: 0.82,
					DedupeKey:  dedupe,
					Payload: map[string]any{
						"kind":        "decision",
						"title":       title,
						"content":     summary,
						"impact":      "medium",
						"occurred_at": fb.CreatedAt,
						"tags":        cleanStrings([]string{"校准", "降级落地调", fb.ProjectKey}),
					},
					Provenance: Provenance{
						SourceType:  "todo_feedback",
						SourceID:    fb.ID,
						SourceTitle: fb.TodoText,
						SourcePath:  fb.SourcePath,
						Quote:       fb.Reason,
					},
				})
			case settingsapi.TodoDecisionAccepted:
				if strings.TrimSpace(fb.Reason) != "" {
					title := "重点采纳确认：" + trimRunes(fb.TodoText, 36)
					summary := fmt.Sprintf("你确认采纳执行该事项：%s", fb.Reason)
					enqueue(Proposal{
						RealmID:    realmID,
						Kind:       "memory",
						Title:      title,
						Summary:    summary,
						Confidence: 0.80,
						DedupeKey:  dedupe,
						Payload: map[string]any{
							"kind":        "decision",
							"title":       title,
							"content":     summary,
							"impact":      "high",
							"occurred_at": fb.CreatedAt,
							"tags":        cleanStrings([]string{"采纳", fb.ProjectKey}),
						},
						Provenance: Provenance{
							SourceType:  "todo_feedback",
							SourceID:    fb.ID,
							SourceTitle: fb.TodoText,
							SourcePath:  fb.SourcePath,
							Quote:       fb.Reason,
						},
					})
				}
			}
		}
	}

	// 2. Ingest Recorded Meetings scoped strictly to this Realm's projects
	if recs, err := meetings.ListMeetings(ctx, r.store); err == nil {
		for _, rec := range recs {
			if t, ok := parseAnyTimestamp(rec.UpdatedAt); ok && t.Before(sinceTime) {
				continue
			}
			if !r.projectBelongsToRealm(ctx, rec.ProjectKey, activeRealm, activeRealm.ID == "realm_work") {
				continue
			}
			if isTestOrDemoMeeting(rec) {
				resp.SkippedExisting++
				continue
			}
			resp.ScannedMeetings++
			meetingArchived := existingMemorySourceIDs[strings.TrimSpace(rec.ID)] ||
				existingMeetingTitles[normalizeMeetingTitleKey(rec.Title)]
			if meetingArchived {
				resp.SkippedExisting++
			} else if strings.TrimSpace(rec.Summary) != "" || len(rec.Decisions) > 0 {
				parts := make([]string, 0, 4)
				if strings.TrimSpace(rec.Summary) != "" {
					parts = append(parts, rec.Summary)
				}
				if len(rec.Decisions) > 0 {
					capDec := rec.Decisions
					if len(capDec) > 4 {
						capDec = capDec[:4]
					}
					parts = append(parts, "核心决议："+strings.Join(capDec, "；"))
				}
				content := strings.Join(parts, "\n")
				linkedIDs := matchMentionedEntityIDs(content+" "+rec.Title, existingEntities)
				enqueue(Proposal{
					RealmID:    realmID,
					Kind:       "memory",
					Title:      "会议沉淀：" + rec.Title,
					Summary:    trimRunes(content, 240),
					Confidence: 0.88,
					DedupeKey:  "mtg:" + rec.ID,
					Payload: map[string]any{
						"kind":        "decision",
						"title":       "会议沉淀：" + rec.Title,
						"content":     content,
						"impact":      "high",
						"occurred_at": rec.CreatedAt,
						"entity_ids":  linkedIDs,
						"tags":        cleanStrings([]string{"会议", rec.ProjectKey}),
					},
					Provenance: Provenance{
						SourceType:  "meeting",
						SourceID:    rec.ID,
						SourceTitle: rec.Title,
					},
				})
			}
			// Discover new participants not yet in Constellation
			for _, person := range rec.Participants {
				clean := strings.TrimSpace(person)
				if clean == "" || len([]rune(clean)) < 2 || len([]rune(clean)) > 16 {
					continue
				}
				if _, exists := entityByName[strings.ToLower(clean)]; exists {
					continue
				}
				enqueue(Proposal{
					RealmID:    realmID,
					Kind:       "entity",
					Title:      "发现新人物：" + clean,
					Summary:    fmt.Sprintf("出现在会议「%s」的参会人列表中，可加入本域人物星图。", rec.Title),
					Confidence: 0.72,
					DedupeKey:  "mtg_person:" + realmID + ":" + strings.ToLower(clean),
					Payload: map[string]any{
						"kind":       "person",
						"name":       clean,
						"summary":    fmt.Sprintf("来自会议「%s」的协同参会人", rec.Title),
						"importance": 2,
						"tags":       []string{"会议识别"},
					},
					Provenance: Provenance{
						SourceType:  "meeting",
						SourceID:    rec.ID,
						SourceTitle: rec.Title,
					},
				})
			}
		}
	}

	// 3. Ingest Recent Active Sessions belonging to this Realm's projects (with noise filtering & signal distillation)
	if r.store != nil {
		matchedProjects := r.findMatchedProjects(ctx, activeRealm)
		if len(matchedProjects) > 0 {
			// Check once whether a sensitivity-safe helper LLM is available for optional distillation
			llmCfg := resolveDefaultHelperLLM(ctx, r.store)
			llmSafety := EvaluateLLMChannelSafety(ctx, r.store, &activeRealm, "", llmCfg)
			canUseLLM := llmCfg.IsConfigured() && (!llmSafety.RequiresGuard || llmSafety.SafeForSensitive) &&
				!strings.EqualFold(strings.TrimSpace(activeRealm.Sensitivity), "high")
			llmCallsUsed := 0

			sessions, _ := r.store.ListSessions(ctx, "")
			for _, sess := range sessions {
				if resp.CreatedProposals >= limit {
					break
				}
				if eph, _ := sess["ephemeral"].(bool); eph {
					continue
				}
				projName, _ := sess["project_name"].(string)
				ws, _ := sess["workspace"].(string)
				if !sessionMatchesRealmProjects(projName, ws, matchedProjects) {
					continue
				}
				updatedRaw, _ := sess["updated_at"].(string)
				if t, ok := parseAnyTimestamp(updatedRaw); ok && t.Before(sinceTime) {
					continue
				}
				title, _ := sess["title"].(string)
				title = strings.TrimSpace(title)
				if title == "" || strings.HasPrefix(title, "@") || strings.EqualFold(title, "New Session") {
					continue
				}
				agentID, _ := sess["agent_id"].(string)
				sessID, _ := sess["id"].(string)
				sessKey := agentID + "::" + sessID
				if (stewardSessionKey != "" && sessKey == stewardSessionKey) || isNoosphereAvatarSessionTitle(title) {
					continue
				}
				resp.ScannedSessions++

				var msgs []map[string]any
				if r.msgReader != nil {
					msgs, _ = r.msgReader(ctx, agentID, sessID, 30)
				}

				distilled, worthy := extractSessionSignal(projName, title, msgs)
				if !worthy {
					continue
				}

				// Optional safe helper LLM refinement (capped at 3 calls per sweep to keep latency & cost tiny)
				if canUseLLM && llmCallsUsed < 3 && (distilled.BestUser != "" || distilled.BestAssistant != "") {
					llmCallsUsed++
					if refined, keep, ok := refineSessionSignalWithLLM(ctx, httpClient, llmCfg, activeRealm.Name, projName, title, distilled); ok {
						if !keep {
							continue
						}
						distilled = refined
					}
				}

				// Content-aware dedupe key so re-running assimilation on an unchanged session never duplicates
				dateBucket := updatedRaw[:minInt(len(updatedRaw), 10)]
				dedupe := "sess:" + shortHash(sessKey+"|"+dateBucket+"|"+trimRunes(distilled.Title, 40))
				linkedIDs := matchMentionedEntityIDs(distilled.Title+" "+projName+" "+distilled.Body, existingEntities)
				enqueue(Proposal{
					RealmID:    realmID,
					Kind:       "memory",
					Title:      distilled.Title,
					Summary:    trimRunes(distilled.Body, 220),
					Confidence: distilled.Confidence,
					DedupeKey:  dedupe,
					Payload: map[string]any{
						"kind":        distilled.Kind,
						"title":       distilled.Title,
						"content":     distilled.Body,
						"impact":      distilled.Impact,
						"occurred_at": updatedRaw,
						"entity_ids":  linkedIDs,
						"tags":        cleanStrings([]string{"会话影子学习", projName}),
					},
					Provenance: Provenance{
						SourceType:  "session",
						SourceID:    sessKey,
						SourceTitle: title,
						Quote:       trimRunes(distilled.BestUser, 120),
					},
				})
			}
		}
	}

	r.mu.Lock()
	_ = r.updateMetaLocked(ctx, func(m *Meta) { m.LastAssimilatedAt = resp.AssimilatedAt })
	r.mu.Unlock()

	return resp, nil
}

// AssimilateAutoRealms incrementally assimilates all non-archived Realms where AutoAssimilate is true.
// Always uses AutoCommit=false so every distilled item passes through the owner's Soul Proposal gate.
func (r *Repository) AssimilateAutoRealms(ctx context.Context, httpClient *http.Client) (int, []string, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return 0, nil, err
	}
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return 0, nil, err
	}
	meta, _ := r.GetMeta(ctx)

	// Incremental lookback from last auto run (bounded between 6h and 72h, default 24h)
	since := "24h"
	if last, ok := parseAnyTimestamp(meta.LastAutoRunAt); ok {
		elapsed := r.now().Sub(last)
		if elapsed < 6*time.Hour {
			elapsed = 6 * time.Hour
		}
		if elapsed > 72*time.Hour {
			elapsed = 72 * time.Hour
		}
		since = r.now().Add(-elapsed).UTC().Format(time.RFC3339)
	}

	totalCreated := 0
	touchedRealms := make([]string, 0)
	for _, rm := range realms {
		if rm.Archived || !rm.AutoAssimilate {
			continue
		}
		res, aErr := r.assimilateWithClient(ctx, httpClient, AssimilateRequest{
			RealmID:    rm.ID,
			Since:      since,
			AutoCommit: false,
			Limit:      12,
		})
		if aErr != nil {
			continue
		}
		if res.CreatedProposals > 0 {
			totalCreated += res.CreatedProposals
			touchedRealms = append(touchedRealms, rm.ID)
		}
	}

	nowStr := r.nowRFC3339()
	r.mu.Lock()
	_ = r.updateMetaLocked(ctx, func(m *Meta) {
		m.LastAutoRunAt = nowStr
		m.LastAssimilatedAt = nowStr
	})
	r.mu.Unlock()

	return totalCreated, touchedRealms, nil
}

func (r *Repository) projectBelongsToRealm(ctx context.Context, projectKey string, realm Realm, allowUnmatched bool) bool {
	pk := strings.TrimSpace(projectKey)
	if pk == "" {
		return allowUnmatched
	}
	if r.store == nil {
		return allowUnmatched
	}
	resolved := ResolveProjectContextFromStore(ctx, r.store, pk, pk, "")
	if matched, ok := r.ResolveRealmForProject(ctx, resolved.ProjectName, resolved.Tags, resolved.Workspace); ok {
		return matched.ID == realm.ID
	}
	// If projectKey is not bound to any other Realm (e.g. a freeform todo label), fall back to allowUnmatched
	return allowUnmatched
}

type sessionSignal struct {
	Title         string
	Body          string
	Kind          string // decision | insight | event | milestone
	Impact        string // high | medium
	Confidence    float64
	BestUser      string
	BestAssistant string
}

func isNoiseText(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "/") && !strings.Contains(lower, " ") {
		return true
	}
	cleaned := strings.Trim(lower, " \t\n\r.,!?;:，。！？；：~～")
	if chitchatNoisePhrases[cleaned] {
		return true
	}
	if len([]rune(cleaned)) < 10 && scoreDecisionKeywords(cleaned) == 0 {
		return true
	}
	// Detect pure stacktraces / compiler error dumps lacking any human decision context
	errHits := 0
	for _, pat := range debugErrorIndicators {
		if strings.Contains(lower, pat) {
			errHits++
		}
	}
	if errHits >= 2 && scoreDecisionKeywords(lower) == 0 {
		return true
	}
	if errHits >= 1 && len([]rune(s)) < 180 && scoreDecisionKeywords(lower) == 0 {
		return true
	}
	return false
}

func scoreDecisionKeywords(lower string) int {
	score := 0
	for _, kw := range decisionSignalKeywords {
		if strings.Contains(lower, kw) {
			score++
		}
	}
	return score
}

func scoreStrongDecisionKeywords(lower string) int {
	score := 0
	for _, kw := range strongDecisionKeywords {
		if strings.Contains(lower, kw) {
			score++
		}
	}
	return score
}

func normalizeMeetingTitleKey(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "会议沉淀：")
	s = strings.TrimPrefix(s, "会议纪要：")
	return strings.ToLower(strings.TrimSpace(s))
}

func isNoosphereAvatarSessionTitle(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	return strings.HasPrefix(lower, "识海化身") || strings.HasPrefix(lower, "noosphere avatar")
}

// isTestOrDemoMeeting filters out synthetic/test recordings (e.g. "张三/李四/王五" or "测试会议")
// so auto-assimilation and Nightly Dreamer never pollute proposals with demo fixtures.
func isTestOrDemoMeeting(rec meetings.MeetingRecord) bool {
	titleLower := strings.ToLower(strings.TrimSpace(rec.Title))
	for _, kw := range []string{"测试会议", "测试录音", "演示会议", "demo meeting", "test meeting", "test recording", "mock meeting", "样例会议"} {
		if strings.Contains(titleLower, kw) {
			return true
		}
	}
	combined := rec.Title + " " + rec.Summary + " " + strings.Join(rec.Decisions, " ")
	placeholderHits := 0
	for _, name := range []string{"张三", "李四", "王五", "赵六", "小明", "小红"} {
		if strings.Contains(combined, name) {
			placeholderHits++
		}
	}
	if placeholderHits >= 2 {
		return true
	}
	// Check transcript segments if summary itself was brief
	if len(rec.Segments) > 0 && placeholderHits == 1 {
		segHits := 0
		for i, seg := range rec.Segments {
			if i >= 12 {
				break
			}
			for _, name := range []string{"张三", "李四", "王五", "赵六"} {
				if strings.Contains(seg.Text, name) || strings.Contains(seg.Speaker, name) {
					segHits++
					break
				}
			}
		}
		if segHits >= 2 {
			return true
		}
	}
	return false
}

func isCasualQueryText(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" {
		return false
	}
	if scoreStrongDecisionKeywords(lower) > 0 {
		return false
	}
	for _, pat := range casualQueryIndicators {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

func isNoosphereMetaConversation(projName, title, userText, assistantText string) bool {
	combined := strings.ToLower(title + " " + userText + " " + assistantText)
	hits := 0
	for _, pat := range noosphereMetaIndicators {
		if strings.Contains(combined, pat) {
			hits++
		}
	}
	if hits >= 2 {
		return true
	}
	pLower := strings.ToLower(strings.TrimSpace(projName))
	if (pLower == "识海" || pLower == "noosphere") && hits >= 1 {
		return true
	}
	return false
}

// extractSessionSignal filters out pure chitchat/debug noise and extracts crisp decision/conclusion
// highlights from a session's messages (never blindly grabbing the last "好的谢谢").
func extractSessionSignal(projName, title string, msgs []map[string]any) (sessionSignal, bool) {
	// If message reader isn't wired (no messages at all), only keep sessions whose title itself carries decision signal
	if len(msgs) == 0 {
		titleScore := scoreDecisionKeywords(strings.ToLower(title))
		if isNoiseText(title) || titleScore == 0 {
			return sessionSignal{}, false
		}
		return sessionSignal{
			Title:      fmt.Sprintf("[%s] %s", projName, trimRunes(title, 34)),
			Body:       fmt.Sprintf("在项目「%s」推进主题「%s」，可确认记录为识海记忆。", projName, title),
			Kind:       "event",
			Impact:     "medium",
			Confidence: 0.70,
		}, true
	}

	bestUser := ""
	bestUserScore := -1
	bestAssistant := ""
	bestAssistantScore := -1

	for idx, m := range msgs {
		role, _ := m["role"].(string)
		kind, _ := m["kind"].(string)
		text, _ := m["text"].(string)
		text = strings.TrimSpace(text)
		if text == "" || kind == "thinking" || kind == "tool" || strings.Contains(text, "【星序识海心智胶囊") {
			continue
		}
		if isNoiseText(text) {
			continue
		}
		lower := strings.ToLower(text)
		kwScore := scoreDecisionKeywords(lower)
		recency := idx / 5 // gentle bias toward later conclusions

		if role == "user" {
			// Skip huge pasted logs/blobs (>550 runes) when selecting concise user intent
			if len([]rune(text)) > 550 {
				continue
			}
			sc := kwScore*4 + recency
			if len([]rune(text)) >= 16 {
				sc += 2
			}
			if sc > bestUserScore {
				bestUserScore = sc
				bestUser = text
			}
		} else if role == "assistant" {
			sc := kwScore*4 + recency
			if len([]rune(text)) >= 30 {
				sc += 2
			}
			if sc > bestAssistantScore {
				bestAssistantScore = sc
				bestAssistant = text
			}
		}
	}

	// Gate: require at least one genuine non-noise signal with decision/conclusion value
	if bestUser == "" && bestAssistant == "" {
		return sessionSignal{}, false
	}
	if isCasualQueryText(bestUser) || isNoosphereMetaConversation(projName, title, bestUser, bestAssistant) {
		return sessionSignal{}, false
	}
	titleUserLower := strings.ToLower(title + " " + bestUser)
	assistantLower := strings.ToLower(bestAssistant)
	userOrTitleKW := scoreDecisionKeywords(titleUserLower)
	strongAssistantKW := scoreStrongDecisionKeywords(assistantLower)
	totalKW := scoreDecisionKeywords(titleUserLower + " " + assistantLower)
	strongTotalKW := scoreStrongDecisionKeywords(titleUserLower + " " + assistantLower)
	if totalKW == 0 && (bestUser == "" || bestAssistant == "") {
		return sessionSignal{}, false
	}
	if totalKW == 0 && len([]rune(bestUser)) < 18 && len([]rune(bestAssistant)) < 45 {
		return sessionSignal{}, false
	}
	// Avoid inflating casual prompts whose assistant reply only contained generic helper words
	if userOrTitleKW == 0 && strongAssistantKW < 2 && len([]rune(bestUser)) < 24 {
		return sessionSignal{}, false
	}

	condensedAssistant := extractConclusionSnippet(bestAssistant, 180)
	parts := make([]string, 0, 2)
	if bestUser != "" {
		parts = append(parts, "关键指令："+trimRunes(strings.ReplaceAll(bestUser, "\n", " "), 115))
	}
	if condensedAssistant != "" {
		parts = append(parts, "结论要点："+condensedAssistant)
	}
	body := strings.Join(parts, "\n")

	kind := "event"
	impact := "medium"
	conf := 0.74
	if strongTotalKW >= 2 || (totalKW >= 3 && userOrTitleKW >= 1) {
		kind = "decision"
		impact = "high"
		conf = 0.82
	} else if totalKW >= 1 {
		kind = "insight"
		conf = 0.78
	}

	return sessionSignal{
		Title:         fmt.Sprintf("[%s] %s", projName, trimRunes(title, 34)),
		Body:          body,
		Kind:          kind,
		Impact:        impact,
		Confidence:    conf,
		BestUser:      bestUser,
		BestAssistant: condensedAssistant,
	}, true
}

func extractConclusionSnippet(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip fenced code blocks so stacktraces/code don't pollute memory proposals
	var cleaned []string
	inCode := false
	for _, line := range strings.Split(s, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
			continue
		}
		if inCode || trim == "" {
			continue
		}
		cleaned = append(cleaned, trim)
	}
	if len(cleaned) == 0 {
		return trimRunes(strings.ReplaceAll(s, "\n", " "), maxRunes)
	}
	// Prefer lines containing conclusion/decision keywords
	scored := make([]string, 0, 3)
	for _, ln := range cleaned {
		if scoreDecisionKeywords(strings.ToLower(ln)) > 0 {
			scored = append(scored, ln)
			if len(scored) >= 3 {
				break
			}
		}
	}
	if len(scored) > 0 {
		return trimRunes(strings.Join(scored, "；"), maxRunes)
	}
	return trimRunes(strings.Join(cleaned[:minInt(len(cleaned), 2)], " "), maxRunes)
}

func refineSessionSignalWithLLM(
	ctx context.Context,
	httpClient *http.Client,
	llmCfg interface {
		ToChatRequest(maxTokens int, messages []llmcompat.ChatMessage) llmcompat.ChatRequest
	},
	realmName, projName, title string,
	base sessionSignal,
) (sessionSignal, bool, bool) {
	client := httpClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	sysPrompt := "你是个人识海（Noosphere）的信号提纯器。判断以下会话片段是否包含值得长期沉淀的决策拍板、业务结论、原则边界或里程碑。若是纯代码调试/临时问答/寒暄，返回 {\"worthy\":false}；否则严格输出单行 JSON：{\"worthy\":true,\"kind\":\"decision|insight|milestone|event\",\"impact\":\"high|medium\",\"title\":\"不超过28字的精炼标题\",\"summary\":\"不超过140字的结论摘要\"}。"
	userPrompt := fmt.Sprintf("领域：%s\n项目：%s\n会话标题：%s\n%s", realmName, projName, title, base.Body)
	res, err := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(260, []llmcompat.ChatMessage{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: userPrompt},
	}))
	if err != nil || res.Status >= 400 || strings.TrimSpace(res.Content) == "" {
		return base, true, false
	}
	raw := strings.TrimSpace(res.Content)
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return base, true, false
	}
	var parsed struct {
		Worthy  bool   `json:"worthy"`
		Kind    string `json:"kind"`
		Impact  string `json:"impact"`
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &parsed); err != nil {
		return base, true, false
	}
	if !parsed.Worthy {
		return base, false, true
	}
	out := base
	if t := strings.TrimSpace(parsed.Title); t != "" {
		out.Title = fmt.Sprintf("[%s] %s", projName, trimRunes(t, 34))
	}
	if s := strings.TrimSpace(parsed.Summary); s != "" {
		out.Body = trimRunes(s, 220)
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Kind)) {
	case "decision", "insight", "milestone", "event":
		out.Kind = strings.ToLower(strings.TrimSpace(parsed.Kind))
	}
	if strings.EqualFold(strings.TrimSpace(parsed.Impact), "high") {
		out.Impact = "high"
		out.Confidence = 0.85
	}
	return out, true, true
}

type matchedProjectSpec struct {
	Name      string
	Workspace string
}

func (r *Repository) findMatchedProjects(ctx context.Context, realm Realm) []matchedProjectSpec {
	if r.store == nil {
		return nil
	}
	projects, err := r.store.ListProjects(ctx)
	if err != nil {
		return nil
	}
	tagsMap, officeReg, _ := r.store.ReadAllProjectTags(ctx)
	wantTags := map[string]bool{}
	for _, t := range realm.ProjectTags {
		wantTags[strings.ToLower(strings.TrimSpace(t))] = true
	}
	wantNames := map[string]bool{}
	for _, n := range realm.ProjectNames {
		wantNames[strings.ToLower(strings.TrimSpace(n))] = true
	}
	mountPaths := make([]string, 0, len(realm.WorkspaceMounts))
	for _, m := range realm.WorkspaceMounts {
		if mw := normalizeCleanPath(m.Workspace); mw != "" {
			mountPaths = append(mountPaths, mw)
		}
	}

	out := make([]matchedProjectSpec, 0)
	for _, p := range projects {
		id, _ := p["id"].(string)
		projectID, _ := p["project_id"].(string)
		sourceID, _ := p["source_id"].(string)
		connID, _ := p["connection_id"].(string)
		name, _ := p["project_name"].(string)
		ws, _ := p["workspace"].(string)
		normWS := normalizeCleanPath(ws)

		matched := false
		if wantNames[strings.ToLower(strings.TrimSpace(name))] {
			matched = true
		}
		if !matched && len(wantTags) > 0 {
			tags, _ := store.ResolveProjectTags(tagsMap, officeReg, id, projectID, sourceID, connID, ws)
			for _, t := range tags {
				if wantTags[strings.ToLower(strings.TrimSpace(t))] {
					matched = true
					break
				}
			}
		}
		if !matched && normWS != "" {
			for _, mp := range mountPaths {
				if normWS == mp || strings.HasPrefix(normWS, mp+"/") {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, matchedProjectSpec{Name: name, Workspace: normWS})
		}
	}
	return out
}

func sessionMatchesRealmProjects(projName, ws string, specs []matchedProjectSpec) bool {
	np := strings.ToLower(strings.TrimSpace(projName))
	nws := normalizeCleanPath(ws)
	for _, s := range specs {
		if np != "" && strings.EqualFold(s.Name, np) {
			return true
		}
		if nws != "" && s.Workspace != "" && (nws == s.Workspace || strings.HasPrefix(nws, s.Workspace+"/")) {
			return true
		}
	}
	return false
}

func matchMentionedEntityIDs(text string, entities []Entity) []string {
	lower := strings.ToLower(text)
	ids := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, e := range entities {
		candidates := append([]string{e.Name}, e.Aliases...)
		for _, c := range candidates {
			cc := strings.ToLower(strings.TrimSpace(c))
			if len([]rune(cc)) < 2 {
				continue
			}
			if strings.Contains(lower, cc) && !seen[e.ID] {
				seen[e.ID] = true
				ids = append(ids, e.ID)
				break
			}
		}
	}
	return ids
}

func parseLookbackTime(raw string, now time.Time, def time.Duration) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return now.Add(-def).UTC()
	}
	if t, ok := parseAnyTimestamp(s); ok {
		return t
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d).UTC()
	}
	lower := strings.ToLower(s)
	if strings.HasSuffix(lower, "d") {
		if n, err := strconv.Atoi(strings.TrimSuffix(lower, "d")); err == nil && n > 0 {
			return now.Add(-time.Duration(n) * 24 * time.Hour).UTC()
		}
	}
	if strings.HasSuffix(lower, "w") {
		if n, err := strconv.Atoi(strings.TrimSuffix(lower, "w")); err == nil && n > 0 {
			return now.Add(-time.Duration(n) * 7 * 24 * time.Hour).UTC()
		}
	}
	return now.Add(-def).UTC()
}

func parseAnyTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func formatOptionalReason(reason string) string {
	r := strings.TrimSpace(reason)
	if r == "" {
		return ""
	}
	return "（批注：" + r + "）"
}

func shortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
