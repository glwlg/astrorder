package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
)

func (h *handler) resolveSummaryLLMConfig(ctx context.Context) (aiprovider.ResolvedModel, MeetingSettings) {
	settings, _ := h.loadRawSettings(ctx)
	switch settings.ModelSource {
	case "provider":
		if resolved, ok := aiprovider.Resolve(ctx, h.store, settings.ProviderID, settings.Model); ok {
			return resolved, settings
		}
	case "custom":
		return aiprovider.ResolvedModel{
			Protocol:  llmcompat.ProtocolOpenAI,
			BaseURL:   settings.BaseURL,
			APIKey:    strings.TrimSpace(settings.APIKey),
			Model:     settings.Model,
			Reasoning: settings.Reasoning,
		}, settings
	}
	return aiprovider.ResolveDefault(ctx, h.store), settings
}

// TestSettingsConnectivity validates the supplied (or persisted) meeting summary model config.
func (h *handler) TestSettingsConnectivity(ctx context.Context, incoming *MeetingSettings) SettingsTestResponse {
	started := time.Now()
	var cfg aiprovider.ResolvedModel

	if incoming != nil {
		switch strings.ToLower(strings.TrimSpace(incoming.ModelSource)) {
		case "provider":
			resolved, ok := aiprovider.Resolve(ctx, h.store, incoming.ProviderID, incoming.Model)
			if !ok {
				return SettingsTestResponse{
					OK:        false,
					Model:     strings.TrimSpace(incoming.Model),
					LatencyMs: time.Since(started).Milliseconds(),
					Error:     "所选 AI 供应商不存在或已被删除",
				}
			}
			cfg = resolved
		case "custom":
			existing, _ := h.loadRawSettings(ctx)
			apiKey := strings.TrimSpace(incoming.APIKey)
			if apiKey == "" && !incoming.APIKeyClear {
				apiKey = strings.TrimSpace(existing.APIKey)
			}
			norm := normalizeMeetingSettings(*incoming)
			cfg = aiprovider.ResolvedModel{
				Protocol:  llmcompat.ProtocolOpenAI,
				BaseURL:   norm.BaseURL,
				APIKey:    apiKey,
				Model:     norm.Model,
				Reasoning: norm.Reasoning,
			}
		case "global":
			cfg = aiprovider.ResolveDefault(ctx, h.store)
		default:
			cfg, _ = h.resolveSummaryLLMConfig(ctx)
		}
	} else {
		cfg, _ = h.resolveSummaryLLMConfig(ctx)
	}

	if !cfg.IsConfigured() {
		return SettingsTestResponse{
			OK:        false,
			Model:     cfg.Model,
			LatencyMs: time.Since(started).Milliseconds(),
			Error:     "未配置 API Key 或已接入 Agent",
		}
	}
	if llmcompat.NormalizeProtocol(cfg.Protocol) != llmcompat.ProtocolAgent && strings.TrimSpace(cfg.Model) == "" {
		return SettingsTestResponse{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Error:     "请先选择或填写模型名称",
		}
	}

	timeout := 25 * time.Second
	if llmcompat.NormalizeProtocol(cfg.Protocol) == llmcompat.ProtocolAgent {
		timeout = 60 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res, err := llmcompat.CompleteChat(callCtx, h.httpClient, cfg.ToChatRequest(16, []llmcompat.ChatMessage{{Role: "user", Content: "Reply with OK."}}))
	latency := time.Since(started).Milliseconds()
	if err != nil {
		return SettingsTestResponse{OK: false, Model: cfg.Model, LatencyMs: latency, Error: err.Error()}
	}
	if res.Status >= 400 || strings.TrimSpace(res.Content) == "" {
		detail := llmcompat.ExtractErrorMessage(res.Raw)
		if detail == "" {
			detail = fmt.Sprintf("HTTP %d", res.Status)
		}
		return SettingsTestResponse{OK: false, Model: cfg.Model, LatencyMs: latency, Error: detail}
	}
	return SettingsTestResponse{OK: true, Model: res.Model, LatencyMs: latency}
}

type llmMeetingPayload struct {
	Title           string         `json:"title"`
	Summary         string         `json:"summary"`
	Topics          []MeetingTopic `json:"topics"`
	Decisions       []string       `json:"decisions"`
	Risks           []string       `json:"risks"`
	MinutesMarkdown string         `json:"minutes_markdown"`
	ActionItems     []struct {
		Text      string `json:"text"`
		Owner     string `json:"owner"`
		DueDate   string `json:"due_date"`
		Priority  string `json:"priority"`
		Ownership string `json:"ownership"`
	} `json:"action_items"`
}

type meetingOwnerIdentity struct {
	OwnerName  string   `json:"owner_name"`
	Tagline    string   `json:"tagline"`
	Bio        string   `json:"bio"`
	CoreValues []string `json:"core_values"`
}

func loadMeetingOwnerIdentity(ctx context.Context, st *store.Store) meetingOwnerIdentity {
	if st == nil {
		return meetingOwnerIdentity{}
	}
	pref, err := st.GetPreference(ctx, "noosphere:identity")
	if err != nil || !pref.Exists || pref.Value == nil {
		return meetingOwnerIdentity{}
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return meetingOwnerIdentity{}
	}
	var id meetingOwnerIdentity
	if json.Unmarshal(raw, &id) != nil {
		return meetingOwnerIdentity{}
	}
	id.OwnerName = strings.TrimSpace(id.OwnerName)
	id.Tagline = strings.TrimSpace(id.Tagline)
	id.Bio = strings.TrimSpace(id.Bio)
	return id
}

func buildSelfNameTokens(ownerName string) []string {
	tokens := []string{"我", "本人", "本尊", "自己"}
	name := strings.TrimSpace(ownerName)
	if name == "" {
		return tokens
	}
	tokens = append(tokens, name)
	runes := []rune(name)
	if len(runes) >= 2 {
		surname := string(runes[0])
		tokens = append(tokens, surname+"老师", surname+"工", surname+"总", surname+"经理")
		if len(runes) >= 3 {
			tokens = append(tokens, string(runes[1:]))
		}
	}
	return tokens
}

func matchesSelfOwnerToken(raw, ownerName string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, tok := range buildSelfNameTokens(ownerName) {
		lt := strings.ToLower(strings.TrimSpace(tok))
		if lt == "" {
			continue
		}
		if lower == lt {
			return true
		}
		// Match multi-char self names inside composite owner strings like "郭路伟、滕宇"
		if len([]rune(lt)) >= 2 && strings.Contains(lower, lt) {
			return true
		}
	}
	return false
}

func textMentionsSelf(text, ownerName string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.TrimSpace(ownerName) == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, tok := range buildSelfNameTokens(ownerName) {
		lt := strings.ToLower(strings.TrimSpace(tok))
		if len([]rune(lt)) >= 2 && strings.Contains(lower, lt) {
			return true
		}
	}
	return false
}

func textTargetsSelfDelivery(text, ownerName string) bool {
	if !textMentionsSelf(text, ownerName) {
		return false
	}
	for _, verb := range []string{"发给", "交给", "提交给", "提交", "反馈给", "反馈", "同步给", "同步", "汇报给", "给", "供"} {
		for _, tok := range buildSelfNameTokens(ownerName) {
			if len([]rune(tok)) < 2 {
				continue
			}
			if strings.Contains(text, verb+tok) {
				return true
			}
		}
	}
	return false
}

// classifyActionItemOwnership decides whether a meeting action item belongs in the owner's
// personal Action Inbox / Open Loops ("mine" / "owed_to_me") or should stay archived in
// the meeting minutes only ("others").
func classifyActionItemOwnership(rawOwnership, owner, text, ownerName string) (string, *bool) {
	norm := normalizeOwnership(rawOwnership)
	cleanOwner := strings.TrimSpace(owner)
	cleanOwnerName := strings.TrimSpace(ownerName)

	// When no personal identity is configured and LLM did not specify ownership (e.g. legacy tests),
	// preserve backward-compatible unset state.
	if cleanOwnerName == "" && norm == "" {
		return "", nil
	}

	// 1. Explicit self owner -> mine (tracked)
	if cleanOwner != "" && matchesSelfOwnerToken(cleanOwner, cleanOwnerName) {
		return "mine", boolPtr(true)
	}

	// 2. Explicit OTHER person as owner (e.g. "王向东", "滴普-张", "张辉", "说话人 2")
	if cleanOwner != "" {
		if textTargetsSelfDelivery(text, cleanOwnerName) {
			return "owed_to_me", boolPtr(true)
		}
		if norm == "owed_to_me" && (cleanOwnerName == "" || textMentionsSelf(text, cleanOwnerName)) {
			return "owed_to_me", boolPtr(true)
		}
		// Third-party task between other attendees -> archive in meeting minutes only!
		return "others", boolPtr(false)
	}

	// 3. Unnamed owner in a multi-party meeting
	if textTargetsSelfDelivery(text, cleanOwnerName) {
		return "owed_to_me", boolPtr(true)
	}
	if textMentionsSelf(text, cleanOwnerName) {
		if norm == "owed_to_me" {
			return "owed_to_me", boolPtr(true)
		}
		return "mine", boolPtr(true)
	}
	if norm == "mine" && cleanOwnerName == "" {
		return "mine", boolPtr(true)
	}
	if norm == "owed_to_me" && cleanOwnerName == "" {
		return "owed_to_me", boolPtr(true)
	}
	// Unattributed meeting chatter without clear self involvement must NOT flood personal inbox.
	return "others", boolPtr(false)
}

func styleGuidance(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "detailed":
		return "风格要求：详尽纪要——完整保留每个议题的讨论上下文、方案对比与数据细节。"
	case "technical":
		return "风格要求：技术评审——突出架构决策、接口/性能约束、技术风险与明确负责的工程改造项。"
	default:
		return "风格要求：简洁汇报——结论先行、短句精炼，适合直接同步团队与管理者。"
	}
}

// Summarize extracts structured meeting minutes, evolving topics, decisions, risks,
// and action items (supporting both full synthesis and fast live incremental updates).
func (h *handler) Summarize(ctx context.Context, req SummarizeRequest) (*SummarizeResponse, error) {
	transcript := strings.TrimSpace(req.Transcript)
	newChunk := strings.TrimSpace(req.NewTranscript)
	extra := strings.TrimSpace(req.ExtraNotes)
	if transcript == "" && newChunk == "" && extra == "" {
		return nil, errors.New("请先开始实时录制或输入会议内容")
	}

	llmCfg, savedSettings := h.resolveSummaryLLMConfig(ctx)
	style := strings.TrimSpace(req.SummaryStyle)
	if style == "" {
		style = savedSettings.SummaryStyle
	}

	meetingDate := strings.TrimSpace(req.MeetingDate)
	if meetingDate == "" {
		meetingDate = time.Now().Format("2006-01-02")
	}
	participants := cleanStringList(req.Participants)
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "会议纪要（" + meetingDate + "）"
	}

	isIncremental := req.Incremental && (strings.TrimSpace(req.PreviousSummary) != "" || len(req.PreviousTopics) > 0 || len(req.PreviousActionItems) > 0)

	// Fast decision-model gate for live incremental summaries: skip expensive main LLM calls
	// when the new transcript chunk is only greetings, mic checks, or small talk.
	var triageVerdict *decision.MeetingGateVerdict
	if isIncremental && !req.Force && newChunk != "" && extra == "" && h.store != nil && !strings.EqualFold(strings.TrimSpace(req.Mode), "prompt_only") {
		gateCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		v, gErr := decision.EvaluateMeetingActionGate(gateCtx, h.store, decision.MeetingGateRequest{
			Title:               title,
			PreviousSummary:     req.PreviousSummary,
			NewTranscript:       newChunk,
			ExistingActionCount: len(req.PreviousActionItems),
			HTTPClient:          h.httpClient,
		})
		cancel()
		if gErr == nil && v != nil {
			triageVerdict = v
			if v.ShouldSkipIncrementalSummary {
				return &SummarizeResponse{
					OK:              true,
					Mode:            "llm",
					LLMConfigured:   llmCfg.IsConfigured(),
					Model:           llmCfg.Model,
					Title:           title,
					Summary:         req.PreviousSummary,
					Topics:          req.PreviousTopics,
					Decisions:       req.PreviousDecisions,
					Risks:           req.PreviousRisks,
					ActionItems:     req.PreviousActionItems,
					MinutesMarkdown: renderMinutesMarkdown(title, meetingDate, participants, req.PreviousSummary, req.PreviousTopics, req.PreviousDecisions, req.PreviousRisks, req.PreviousActionItems, nil),
					Message:         "最新转写片段为寒暄或无实质新增内容，已跳过本轮增量总结以节省模型调用。",
					SkippedNoop:     true,
					Triage:          v,
				}, nil
			}
		}
	}

	modeRule := "当前为【完整终稿整体总结】：请通读【会议完整转写原文】从头（00:00）到尾的全部内容，按时间与主题脉络完整覆盖各个阶段的讨论（严禁只总结最后几分钟或漏掉前半段），合并相近或碎片化发言，给出准确简洁的会议标题与核心结论，严禁使用“新增发言”“新增片段”“截至目前”“转写仍不完整”等增量过渡措辞。"
	if isIncremental {
		modeRule = "当前为【实时增量更新】：会议仍在进行中。严禁删除或顶掉【上一版实时纪要】中已有的历史议题、决议、风险与行动项！请完整保留早期时间段的议题脉络，并在其基础上融合最新发言（归并同一议题或按时间顺序追加新议题），核心摘要需兼顾会议从开头到目前的整体主线。"
	}

	ownerIdentity := loadMeetingOwnerIdentity(ctx, h.store)
	ownerGuidance := ""
	if ownerIdentity.OwnerName != "" {
		// Pass ONLY the archivist's real name for action_items.ownership routing.
		// Never inject personal tagline/bio/office-persona/mindCapsule ("运维团队周例会" / "本尊")
		// into neutral, externally shareable meeting minutes.
		ownerGuidance = fmt.Sprintf(
			"\n归档人姓名：「%s」（仅供后台判定 action_items.ownership 字段；会议正文必须保持客观中立的第三方纪要视角，直接写其姓名「%s」或中性角色，严禁出现「本尊」「本人」「我」「我方」等第一人称或内部称呼）。",
			ownerIdentity.OwnerName,
			ownerIdentity.OwnerName,
		)
	}

	systemPrompt := strings.TrimSpace(`你是一位专业会议秘书。请根据会议转写与笔记，输出客观、中立、可直接对外流转的中文会议纪要与行动项。
` + styleGuidance(style) + `
` + modeRule + ownerGuidance + `
请严格仅输出一个合法的 JSON 对象（不要输出额外说明，不要用外层代码围栏包裹，也无需重复输出 Markdown 正文），结构如下：
{
  "title": "严格基于本次转写实际讨论主题凝练的简洁会议标题（例如「数据中台使用情况沟通会」；严禁根据个人部门/职务臆测「周例会」「例会」等转写未提及的会议类型）",
  "summary": "2-4 句话客观概括会议核心结论与关键进展（第三方中立纪要口吻）",
  "topics": [
    {"timestamp": "00:12", "title": "议题短标题", "detail": "1-2 句客观概括该议题讨论要点与结论"}
  ],
  "decisions": ["已达成决议1"],
  "risks": ["待确认风险或阻塞1"],
  "action_items": [
    {"text": "具体可执行任务", "owner": "负责人真实姓名（未明确则留空）", "due_date": "YYYY-MM-DD（未明确则留空）", "priority": "high|medium|low", "ownership": "mine|owed_to_me|others"}
  ]
}
中立纪要与称谓铁律（必须严格遵守）：
- 全文（title / summary / topics / decisions / risks / action_items.text）采用客观、中立的第三方书面纪要视角，可直接对外发送；
- 严禁在任何字段中使用「本尊」「本人」「我」「我方」「主人」等私密第一人称或系统内部称呼；
- 提及具体参会人时使用转写中出现的真实姓名或职场称谓（如「郭路伟」「邓总」），姓名不明时使用中性表述（如「参会方」「提问方」「介绍方」「对方」）；
- title 必须严格忠实于转写中实际讨论的业务主题，若未提供人工指定标题，禁止臆测或套用无关例会名称。
action_items 归属判断规则（ownership 必填，仅用于内部待办分类，不改变纪要中立措辞）：
- "mine"：仅限转写中明确指派给归档人亲自执行的事项；未明确责任人或属于其他团队工作时严禁标为 "mine"；
- "owed_to_me"：仅限他人明确承诺向归档人交付材料/评估/回复且需归档人跟进闭环的事项；
- "others"：其他参会方彼此分配的工作、乙方/子企业/业务方内部任务或未明确归属归档人的事项。
要求：严禁编造转写中未提及的事实、人名或截止日期；尽量结合上下文纠正明显的语音识别同音错字但不篡改原意。`)

	var userBuf strings.Builder
	if explicitTitle := strings.TrimSpace(req.Title); explicitTitle != "" {
		userBuf.WriteString(fmt.Sprintf("人工指定标题（参考）：%s\n", explicitTitle))
	}
	userBuf.WriteString(fmt.Sprintf("会议日期：%s\n", meetingDate))
	if len(participants) > 0 {
		userBuf.WriteString("参会人员：" + strings.Join(participants, "、") + "\n")
	}

	if isIncremental {
		prevJSON, _ := json.Marshal(map[string]any{
			"summary":      req.PreviousSummary,
			"topics":       req.PreviousTopics,
			"decisions":    req.PreviousDecisions,
			"risks":        req.PreviousRisks,
			"action_items": req.PreviousActionItems,
		})
		userBuf.WriteString("\n【上一版实时纪要（请在其基础上增量融合更新，保留已有未重复条目）】\n")
		userBuf.WriteString(string(prevJSON) + "\n")
		if newChunk != "" {
			userBuf.WriteString("\n【最新实时转写片段】\n" + newChunk + "\n")
		} else if transcript != "" {
			userBuf.WriteString("\n【完整转写】\n" + transcript + "\n")
		}
	} else {
		if transcript != "" {
			userBuf.WriteString("\n【会议完整转写原文】\n" + transcript + "\n")
		} else if newChunk != "" {
			userBuf.WriteString("\n【会议完整转写原文】\n" + newChunk + "\n")
		}
	}
	if extra != "" {
		userBuf.WriteString("\n【补充笔记】\n" + extra + "\n")
	}
	userPrompt := userBuf.String()
	assembled := fmt.Sprintf("请根据以下会议转写整理结构化中文会议纪要（核心摘要、议题脉络、决议、风险与行动项）：\n\n%s", userPrompt)

	llmConfigured := llmCfg.IsConfigured() && (llmcompat.NormalizeProtocol(llmCfg.Protocol) == llmcompat.ProtocolAgent || strings.TrimSpace(llmCfg.Model) != "")
	wantMode := strings.ToLower(strings.TrimSpace(req.Mode))

	if wantMode == "prompt_only" || !llmConfigured {
		sourceText := transcript
		if sourceText == "" {
			sourceText = newChunk
		}
		draft := buildOfflineMeetingDraft(title, meetingDate, participants, sourceText, extra)
		msg := "已生成本地结构化草稿，可在右上角选择已配置的 AI 供应商或已接入 Agent 模型启用 AI 实时总结。"
		return &SummarizeResponse{
			OK:              true,
			Mode:            "prompt_only",
			LLMConfigured:   llmConfigured,
			Model:           llmCfg.Model,
			Title:           draft.Title,
			Summary:         draft.Summary,
			Topics:          draft.Topics,
			Decisions:       draft.Decisions,
			Risks:           draft.Risks,
			ActionItems:     draft.ActionItems,
			MinutesMarkdown: draft.MinutesMarkdown,
			AssembledPrompt: assembled,
			Message:         msg,
		}, nil
	}

	maxTokens := 6144
	timeout := 120 * time.Second
	if req.Incremental {
		maxTokens = 4096
		timeout = 60 * time.Second
	}

	messages := []llmcompat.ChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}

	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res, err := llmcompat.CompleteChat(callCtx, h.httpClient, llmCfg.ToChatRequest(maxTokens, messages))
	if err != nil {
		return nil, fmt.Errorf("调用总结模型失败：%w", err)
	}
	if res.Status >= 400 || strings.TrimSpace(res.Content) == "" {
		detail := llmcompat.ExtractErrorMessage(res.Raw)
		if detail != "" {
			return nil, fmt.Errorf("总结模型返回错误（HTTP %d）：%s", res.Status, detail)
		}
		return nil, fmt.Errorf("总结模型返回异常（HTTP %d）", res.Status)
	}

	parsed, parsedOK := parseMeetingLLMOutput(res.Content, title, meetingDate, participants, req.PreviousActionItems, ownerIdentity.OwnerName)
	// If full summary output was truncated mid-JSON (e.g. reasoning model hit max_tokens), retry once with higher budget and reasoning disabled.
	if !parsedOK && !isIncremental && llmcompat.NormalizeProtocol(llmCfg.Protocol) != llmcompat.ProtocolAgent {
		retryReq := llmCfg.ToChatRequest(8192, messages)
		retryReq.Reasoning = "none"
		retryCtx, retryCancel := context.WithTimeout(ctx, timeout)
		retryRes, retryErr := llmcompat.CompleteChat(retryCtx, h.httpClient, retryReq)
		retryCancel()
		if retryErr == nil && retryRes.Status < 400 && strings.TrimSpace(retryRes.Content) != "" {
			if retryParsed, ok := parseMeetingLLMOutput(retryRes.Content, title, meetingDate, participants, req.PreviousActionItems, ownerIdentity.OwnerName); ok {
				parsed = retryParsed
				parsedOK = true
				res = retryRes
			}
		}
	}

	if !parsedOK {
		if isIncremental {
			// NEVER leak half-JSON or wipe previous 00:00..now summary on a truncated incremental call.
			return &SummarizeResponse{
				OK:              true,
				Mode:            "llm",
				LLMConfigured:   true,
				Model:           res.Model,
				Title:           title,
				Summary:         req.PreviousSummary,
				Topics:          req.PreviousTopics,
				Decisions:       req.PreviousDecisions,
				Risks:           req.PreviousRisks,
				ActionItems:     req.PreviousActionItems,
				MinutesMarkdown: renderMinutesMarkdown(title, meetingDate, participants, req.PreviousSummary, req.PreviousTopics, req.PreviousDecisions, req.PreviousRisks, req.PreviousActionItems, nil),
				AssembledPrompt: assembled,
				Message:         "本轮实时总结模型返回不完整（疑似截断），已保留既有纪要并在下一轮自动补全。",
				SkippedNoop:     true,
				RetryNeeded:     true,
				Triage:          triageVerdict,
			}, nil
		}
		return nil, errors.New("总结模型返回的 JSON 被截断或格式异常，请点击「重新整体总结」重试或更换输出上限更大的模型")
	}

	if isIncremental {
		parsed = mergeIncrementalMeetingSummary(req, parsed, title, meetingDate, participants)
	}

	return &SummarizeResponse{
		OK:              true,
		Mode:            "llm",
		LLMConfigured:   true,
		Model:           res.Model,
		Title:           parsed.Title,
		Summary:         parsed.Summary,
		Topics:          parsed.Topics,
		Decisions:       parsed.Decisions,
		Risks:           parsed.Risks,
		ActionItems:     parsed.ActionItems,
		MinutesMarkdown: parsed.MinutesMarkdown,
		AssembledPrompt: assembled,
		Triage:          triageVerdict,
	}, nil
}

func buildSummarizeResponseFromPayload(
	payload llmMeetingPayload,
	fallbackTitle, meetingDate string,
	participants []string,
	previousItems []MeetingActionItem,
	ownerName string,
) SummarizeResponse {
	prevByText := make(map[string]MeetingActionItem, len(previousItems))
	for _, p := range previousItems {
		k := strings.ToLower(strings.TrimSpace(p.Text))
		if k != "" {
			prevByText[k] = p
		}
	}
	title := strings.TrimSpace(payload.Title)
	if title == "" {
		title = fallbackTitle
	}
	now := time.Now().UTC().Format(time.RFC3339)
	items := make([]MeetingActionItem, 0, len(payload.ActionItems))
	seenItem := make(map[string]bool)
	for _, raw := range payload.ActionItems {
		txt := strings.TrimSpace(raw.Text)
		key := strings.ToLower(txt)
		if txt == "" || seenItem[key] {
			continue
		}
		seenItem[key] = true
		existing, hasPrev := prevByText[key]
		id := randomID("act")
		status := "open"
		created := now
		owner := strings.TrimSpace(raw.Owner)
		ownership, trackInInbox := classifyActionItemOwnership(raw.Ownership, owner, txt, ownerName)
		if hasPrev {
			if existing.ID != "" {
				id = existing.ID
			}
			status = normalizeStatus(existing.Status)
			if existing.CreatedAt != "" {
				created = existing.CreatedAt
			}
			if existing.TrackInInbox != nil {
				v := *existing.TrackInInbox
				trackInInbox = &v
			}
			if existing.Ownership != "" {
				ownership = existing.Ownership
			}
		}
		items = append(items, MeetingActionItem{
			ID:           id,
			MeetingTitle: title,
			Text:         txt,
			Owner:        owner,
			DueDate:      strings.TrimSpace(raw.DueDate),
			Priority:     normalizePriority(raw.Priority),
			Status:       status,
			Ownership:    ownership,
			TrackInInbox: trackInInbox,
			CreatedAt:    created,
			UpdatedAt:    now,
		})
	}
	topics := cleanTopics(payload.Topics)
	decisions := cleanStringList(payload.Decisions)
	risks := cleanStringList(payload.Risks)
	summary := strings.TrimSpace(payload.Summary)
	md := strings.TrimSpace(payload.MinutesMarkdown)
	if md == "" || looksLikeMeetingJSON(md) {
		md = renderMinutesMarkdown(title, meetingDate, participants, summary, topics, decisions, risks, items, nil)
	}
	return SummarizeResponse{
		Title:           title,
		Summary:         summary,
		Topics:          topics,
		Decisions:       decisions,
		Risks:           risks,
		ActionItems:     items,
		MinutesMarkdown: md,
	}
}

func parseMeetingLLMOutput(
	content, fallbackTitle, meetingDate string,
	participants []string,
	previousItems []MeetingActionItem,
	ownerName string,
) (SummarizeResponse, bool) {
	cleaned := strings.TrimSpace(content)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```JSON")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)

	if start := strings.Index(cleaned, "{"); start >= 0 {
		if end := strings.LastIndex(cleaned, "}"); end > start {
			var payload llmMeetingPayload
			if json.Unmarshal([]byte(cleaned[start:end+1]), &payload) == nil {
				return buildSummarizeResponseFromPayload(payload, fallbackTitle, meetingDate, participants, previousItems, ownerName), true
			}
		}
	}

	// If the model attempted JSON output but got truncated mid-object, salvage complete
	// structured fields cleanly and NEVER dump raw half-JSON into Summary or MinutesMarkdown.
	if looksLikeMeetingJSON(cleaned) {
		if recovered, ok := recoverPartialMeetingJSON(cleaned); ok {
			return buildSummarizeResponseFromPayload(recovered, fallbackTitle, meetingDate, participants, previousItems, ownerName), true
		}
		return SummarizeResponse{}, false
	}

	items := extractHeuristicActionItems(content, fallbackTitle)
	return SummarizeResponse{
		Title:           fallbackTitle,
		Summary:         firstNonEmptySummary(content),
		Topics:          []MeetingTopic{},
		Decisions:       []string{},
		Risks:           []string{},
		ActionItems:     items,
		MinutesMarkdown: strings.TrimSpace(content),
	}, true
}

func looksLikeMeetingJSON(s string) bool {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return true
	}
	return strings.Contains(trimmed, `"summary"`) && (strings.Contains(trimmed, `"topics"`) || strings.Contains(trimmed, `"title"`))
}

func findJSONKeyValueStart(src, key string) int {
	needle := `"` + key + `"`
	idx := 0
	for {
		pos := strings.Index(src[idx:], needle)
		if pos < 0 {
			return -1
		}
		p := idx + pos + len(needle)
		for p < len(src) && (src[p] == ' ' || src[p] == '\t' || src[p] == '\n' || src[p] == '\r') {
			p++
		}
		if p < len(src) && src[p] == ':' {
			p++
			for p < len(src) && (src[p] == ' ' || src[p] == '\t' || src[p] == '\n' || src[p] == '\r') {
				p++
			}
			return p
		}
		idx += pos + len(needle)
	}
}

func decodeJSONStringAt(src, key string) string {
	pos := findJSONKeyValueStart(src, key)
	if pos < 0 || pos >= len(src) || src[pos] != '"' {
		return ""
	}
	var out string
	dec := json.NewDecoder(strings.NewReader(src[pos:]))
	if err := dec.Decode(&out); err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func decodePartialJSONArray[T any](src, key string) []T {
	pos := findJSONKeyValueStart(src, key)
	if pos < 0 || pos >= len(src) || src[pos] != '[' {
		return nil
	}
	cur := pos + 1
	var out []T
	for cur < len(src) {
		for cur < len(src) && (src[cur] == ' ' || src[cur] == '\t' || src[cur] == '\n' || src[cur] == '\r' || src[cur] == ',') {
			cur++
		}
		if cur >= len(src) || src[cur] == ']' {
			break
		}
		dec := json.NewDecoder(strings.NewReader(src[cur:]))
		var item T
		if err := dec.Decode(&item); err != nil {
			break
		}
		consumed := int(dec.InputOffset())
		if consumed <= 0 {
			break
		}
		out = append(out, item)
		cur += consumed
	}
	return out
}

func recoverPartialMeetingJSON(cleaned string) (llmMeetingPayload, bool) {
	start := strings.Index(cleaned, "{")
	if start < 0 {
		return llmMeetingPayload{}, false
	}
	src := cleaned[start:]
	var payload llmMeetingPayload
	payload.Title = decodeJSONStringAt(src, "title")
	payload.Summary = decodeJSONStringAt(src, "summary")
	payload.Topics = decodePartialJSONArray[MeetingTopic](src, "topics")
	payload.Decisions = decodePartialJSONArray[string](src, "decisions")
	payload.Risks = decodePartialJSONArray[string](src, "risks")
	type rawAction struct {
		Text      string `json:"text"`
		Owner     string `json:"owner"`
		DueDate   string `json:"due_date"`
		Priority  string `json:"priority"`
		Ownership string `json:"ownership"`
	}
	for _, a := range decodePartialJSONArray[rawAction](src, "action_items") {
		payload.ActionItems = append(payload.ActionItems, struct {
			Text      string `json:"text"`
			Owner     string `json:"owner"`
			DueDate   string `json:"due_date"`
			Priority  string `json:"priority"`
			Ownership string `json:"ownership"`
		}{
			Text:      a.Text,
			Owner:     a.Owner,
			DueDate:   a.DueDate,
			Priority:  a.Priority,
			Ownership: a.Ownership,
		})
	}
	hasContent := payload.Summary != "" || len(payload.Topics) > 0 || len(payload.Decisions) > 0 || len(payload.Risks) > 0 || len(payload.ActionItems) > 0
	return payload, hasContent
}

func normalizeMergeKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	repl := strings.NewReplacer(" ", "", "\t", "", "\n", "", "，", "", ",", "", "。", "", ".", "", "：", "", ":", "", "（", "", "）", "", "(", "", ")", "")
	return repl.Replace(s)
}

func parseTopicClockSeconds(ts string) int {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return -1
	}
	parts := strings.Split(ts, ":")
	if len(parts) == 2 {
		m, err1 := strconv.Atoi(parts[0])
		s, err2 := strconv.Atoi(parts[1])
		if err1 == nil && err2 == nil && m >= 0 && s >= 0 {
			return m*60 + s
		}
	} else if len(parts) == 3 {
		h, err1 := strconv.Atoi(parts[0])
		m, err2 := strconv.Atoi(parts[1])
		s, err3 := strconv.Atoi(parts[2])
		if err1 == nil && err2 == nil && err3 == nil && h >= 0 && m >= 0 && s >= 0 {
			return h*3600 + m*60 + s
		}
	}
	return -1
}

func isGenericMeetingTitle(title string) bool {
	t := strings.TrimSpace(title)
	return t == "" || strings.HasPrefix(t, "会议纪要 ") || strings.HasPrefix(t, "会议纪要（") || strings.HasPrefix(t, "会议纪要 (")
}

// mergeIncrementalMeetingSummary guarantees monotonic preservation of earlier meeting chapters,
// decisions, risks, and action items during live incremental updates so late-meeting LLM calls
// can never silently wipe out earlier 00:00..N discussion history.
func mergeIncrementalMeetingSummary(
	req SummarizeRequest,
	parsed SummarizeResponse,
	fallbackTitle, meetingDate string,
	participants []string,
) SummarizeResponse {
	title := strings.TrimSpace(parsed.Title)
	if title == "" || (isGenericMeetingTitle(title) && !isGenericMeetingTitle(fallbackTitle)) {
		title = fallbackTitle
	}
	summary := strings.TrimSpace(parsed.Summary)
	if summary == "" {
		summary = strings.TrimSpace(req.PreviousSummary)
	}

	// 1. Merge Topics monotonically (preserve all prior topics; update matching chapter or append new ones).
	mergedTopics := make([]MeetingTopic, 0, len(req.PreviousTopics)+len(parsed.Topics))
	for _, pt := range cleanTopics(req.PreviousTopics) {
		mergedTopics = append(mergedTopics, pt)
	}
	for _, nt := range cleanTopics(parsed.Topics) {
		ntKey := normalizeMergeKey(nt.Title)
		ntTS := strings.TrimSpace(nt.Timestamp)
		matchedIdx := -1
		for i, existing := range mergedTopics {
			exKey := normalizeMergeKey(existing.Title)
			exTS := strings.TrimSpace(existing.Timestamp)
			if (ntKey != "" && exKey == ntKey) || (ntTS != "" && exTS == ntTS) {
				matchedIdx = i
				break
			}
		}
		if matchedIdx >= 0 {
			ex := &mergedTopics[matchedIdx]
			if ex.Timestamp == "" && ntTS != "" {
				ex.Timestamp = ntTS
			}
			if nt.Title != "" && len([]rune(nt.Title)) >= len([]rune(ex.Title)) {
				ex.Title = nt.Title
			}
			if nt.Detail != "" && (ex.Detail == "" || len([]rune(nt.Detail))*10 >= len([]rune(ex.Detail))*7) {
				ex.Detail = nt.Detail
			}
		} else {
			mergedTopics = append(mergedTopics, nt)
		}
	}
	sort.SliceStable(mergedTopics, func(i, j int) bool {
		si := parseTopicClockSeconds(mergedTopics[i].Timestamp)
		sj := parseTopicClockSeconds(mergedTopics[j].Timestamp)
		if si >= 0 && sj >= 0 && si != sj {
			return si < sj
		}
		return false
	})

	// 2. Merge Decisions & Risks monotonically without duplicates.
	mergeList := func(prev, next []string) []string {
		out := make([]string, 0, len(prev)+len(next))
		seen := make(map[string]bool, len(prev)+len(next))
		for _, item := range append(cleanStringList(prev), cleanStringList(next)...) {
			k := normalizeMergeKey(item)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, item)
		}
		return out
	}
	mergedDecisions := mergeList(req.PreviousDecisions, parsed.Decisions)
	mergedRisks := mergeList(req.PreviousRisks, parsed.Risks)

	// 3. Merge ActionItems monotonically (preserve existing IDs/statuses/metadata + enrich or append new items).
	mergedActions := make([]MeetingActionItem, 0, len(req.PreviousActionItems)+len(parsed.ActionItems))
	idxByKey := make(map[string]int, len(req.PreviousActionItems))
	for _, pa := range req.PreviousActionItems {
		k := normalizeMergeKey(pa.Text)
		if k == "" {
			continue
		}
		if _, exists := idxByKey[k]; exists {
			continue
		}
		idxByKey[k] = len(mergedActions)
		mergedActions = append(mergedActions, pa)
	}
	for _, na := range parsed.ActionItems {
		k := normalizeMergeKey(na.Text)
		if k == "" {
			continue
		}
		if idx, exists := idxByKey[k]; exists {
			ex := &mergedActions[idx]
			if ex.Owner == "" && na.Owner != "" {
				ex.Owner = na.Owner
			}
			if ex.DueDate == "" && na.DueDate != "" {
				ex.DueDate = na.DueDate
			}
			if ex.Priority == "" && na.Priority != "" {
				ex.Priority = na.Priority
			}
			if title != "" {
				ex.MeetingTitle = title
			}
		} else {
			idxByKey[k] = len(mergedActions)
			mergedActions = append(mergedActions, na)
		}
	}

	md := renderMinutesMarkdown(title, meetingDate, participants, summary, mergedTopics, mergedDecisions, mergedRisks, mergedActions, nil)
	return SummarizeResponse{
		Title:           title,
		Summary:         summary,
		Topics:          mergedTopics,
		Decisions:       mergedDecisions,
		Risks:           mergedRisks,
		ActionItems:     mergedActions,
		MinutesMarkdown: md,
	}
}

var (
	dueDateRe      = regexp.MustCompile(`\b(20\d{2}[-/]\d{1,2}[-/]\d{1,2})\b`)
	ownerPrefixRe  = regexp.MustCompile(`(?:负责人[:：]\s*|@)([^\s,，。;；()（）]{1,16})`)
	checkboxLineRe = regexp.MustCompile(`^\s*[-*]\s*\[[ xX]\]\s*(.+)$`)
	tsPrefixRe     = regexp.MustCompile(`^\[?(\d{1,2}:\d{2})\]?\s*(.+)$`)
)

func buildOfflineMeetingDraft(title, meetingDate string, participants []string, transcript, extra string) SummarizeResponse {
	combined := strings.TrimSpace(transcript)
	if extra != "" {
		if combined != "" {
			combined += "\n" + extra
		} else {
			combined = extra
		}
	}
	lines := strings.Split(strings.ReplaceAll(combined, "\r\n", "\n"), "\n")
	decisions := make([]string, 0)
	risks := make([]string, 0)
	notes := make([]string, 0)
	topics := make([]MeetingTopic, 0)
	actions := make([]MeetingActionItem, 0)
	now := time.Now().UTC().Format(time.RFC3339)

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		ts := ""
		clean := strings.TrimLeft(line, "-*•0123456789.、) ")
		if m := tsPrefixRe.FindStringSubmatch(line); m != nil {
			ts = m[1]
			clean = strings.TrimSpace(m[2])
		}
		if clean == "" {
			continue
		}
		lower := strings.ToLower(clean)
		switch {
		case checkboxLineRe.MatchString(line) ||
			strings.Contains(lower, "todo") ||
			strings.Contains(clean, "待办") ||
			strings.Contains(clean, "行动项") ||
			strings.Contains(clean, "跟进") ||
			strings.Contains(clean, "负责"):
			text := clean
			if m := checkboxLineRe.FindStringSubmatch(line); m != nil {
				text = strings.TrimSpace(m[1])
			}
			owner := ""
			if m := ownerPrefixRe.FindStringSubmatch(text); m != nil {
				owner = strings.TrimSpace(m[1])
			}
			due := ""
			if m := dueDateRe.FindStringSubmatch(text); m != nil {
				due = strings.ReplaceAll(m[1], "/", "-")
			}
			actions = append(actions, MeetingActionItem{
				ID:           randomID("act"),
				MeetingTitle: title,
				Text:         text,
				Owner:        owner,
				DueDate:      due,
				Priority:     "medium",
				Status:       "open",
				CreatedAt:    now,
				UpdatedAt:    now,
			})
		case strings.Contains(clean, "决定") || strings.Contains(clean, "决议") || strings.Contains(clean, "确认") || strings.Contains(clean, "定为"):
			decisions = append(decisions, clean)
		case strings.Contains(clean, "风险") || strings.Contains(clean, "阻塞") || strings.Contains(clean, "延期") || strings.Contains(clean, "问题"):
			risks = append(risks, clean)
		default:
			if len(notes) < 20 {
				notes = append(notes, clean)
			}
			if len(topics) < 4 {
				shortTitle := clean
				if runes := []rune(shortTitle); len(runes) > 16 {
					shortTitle = string(runes[:16]) + "…"
				}
				topics = append(topics, MeetingTopic{
					Timestamp: ts,
					Title:     shortTitle,
					Detail:    clean,
				})
			}
		}
	}

	decisions = cleanStringList(decisions)
	risks = cleanStringList(risks)
	summary := fmt.Sprintf("会议共记录 %d 条讨论要点、%d 条决议、%d 项行动项。", len(notes), len(decisions), len(actions))
	md := renderMinutesMarkdown(title, meetingDate, participants, summary, topics, decisions, risks, actions, notes)
	return SummarizeResponse{
		Title:           title,
		Summary:         summary,
		Topics:          topics,
		Decisions:       decisions,
		Risks:           risks,
		ActionItems:     actions,
		MinutesMarkdown: md,
	}
}

func extractHeuristicActionItems(content, title string) []MeetingActionItem {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	now := time.Now().UTC().Format(time.RFC3339)
	out := make([]MeetingActionItem, 0)
	for _, line := range lines {
		if m := checkboxLineRe.FindStringSubmatch(line); m != nil {
			txt := strings.TrimSpace(m[1])
			if txt == "" {
				continue
			}
			out = append(out, MeetingActionItem{
				ID:           randomID("act"),
				MeetingTitle: title,
				Text:         txt,
				Priority:     "medium",
				Status:       "open",
				CreatedAt:    now,
				UpdatedAt:    now,
			})
		}
	}
	return out
}

func firstNonEmptySummary(md string) string {
	for _, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "|") {
			continue
		}
		trimmed = strings.TrimLeft(trimmed, ">-* ")
		if len([]rune(trimmed)) > 140 {
			return string([]rune(trimmed)[:140]) + "…"
		}
		return trimmed
	}
	return ""
}

func renderMinutesMarkdown(
	title, meetingDate string,
	participants []string,
	summary string,
	topics []MeetingTopic,
	decisions, risks []string,
	actions []MeetingActionItem,
	notes []string,
) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# %s\n\n", title))
	b.WriteString(fmt.Sprintf("- **会议日期**：%s\n", meetingDate))
	if len(participants) > 0 {
		b.WriteString(fmt.Sprintf("- **参会人员**：%s\n", strings.Join(participants, "、")))
	}
	b.WriteString("\n")
	if summary != "" {
		b.WriteString("## 核心摘要\n\n" + summary + "\n\n")
	}
	if len(topics) > 0 {
		b.WriteString("## 议题脉络\n\n")
		for _, t := range topics {
			if t.Timestamp != "" {
				b.WriteString(fmt.Sprintf("- **%s**（`%s`）— %s\n", t.Title, t.Timestamp, t.Detail))
			} else {
				b.WriteString(fmt.Sprintf("- **%s** — %s\n", t.Title, t.Detail))
			}
		}
		b.WriteString("\n")
	}
	if len(decisions) > 0 {
		b.WriteString("## 关键决议\n\n")
		for _, d := range decisions {
			b.WriteString("- " + d + "\n")
		}
		b.WriteString("\n")
	}
	if len(actions) > 0 {
		b.WriteString("## 行动项\n\n")
		b.WriteString("| 事项 | 负责人 | 截止日期 | 优先级 |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, a := range actions {
			owner := a.Owner
			if owner == "" {
				owner = "-"
			}
			due := a.DueDate
			if due == "" {
				due = "-"
			}
			prio := "中"
			if a.Priority == "high" {
				prio = "高"
			} else if a.Priority == "low" {
				prio = "低"
			}
			b.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n",
				strings.ReplaceAll(a.Text, "|", "/"), owner, due, prio))
		}
		b.WriteString("\n")
	}
	if len(risks) > 0 {
		b.WriteString("## 风险与待确认\n\n")
		for _, r := range risks {
			b.WriteString("- " + r + "\n")
		}
		b.WriteString("\n")
	}
	if len(notes) > 0 && len(topics) == 0 {
		b.WriteString("## 讨论记录\n\n")
		for _, n := range notes {
			b.WriteString("- " + n + "\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String()) + "\n"
}
