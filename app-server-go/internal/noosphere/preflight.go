package noosphere

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
)

const (
	preFlightLLMTimeout       = 22 * time.Second
	preFlightRejectMinConf    = 0.70
	preFlightMaxPrinciplesLLM = 24
)

func (r *Repository) loadAllPreFlightPacks(ctx context.Context) []PreFlightPack {
	var all []PreFlightPack
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefPreFlightPacks, &all)
	}
	if all == nil {
		return []PreFlightPack{}
	}
	return all
}

func (r *Repository) saveAllPreFlightPacks(ctx context.Context, items []PreFlightPack) error {
	if r.store == nil {
		return nil
	}
	if len(items) > maxPreFlightPacks {
		items = items[:maxPreFlightPacks]
	}
	return r.writeJSON(ctx, PrefPreFlightPacks, items)
}

// ListPreFlightPacks returns OA/CI/Approval pre-computed decision packages filtered by Realm and status.
func (r *Repository) ListPreFlightPacks(ctx context.Context, realmRef string, statusFilter string) ([]PreFlightPack, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	statusFilter = strings.ToLower(strings.TrimSpace(statusFilter))
	all := r.loadAllPreFlightPacks(ctx)
	out := make([]PreFlightPack, 0, len(all))
	for _, p := range all {
		if realmID != "" && p.RealmID != "" && p.RealmID != realmID {
			continue
		}
		if statusFilter != "" && !strings.EqualFold(p.Status, statusFilter) {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

type preFlightEvalInput struct {
	RealmID          string
	Source           string
	AutonomyLevel    string
	Title            string
	Summary          string
	ProjectName      string
	Workspace        string
	ApprovalTool     string
	Mode             string
	ProviderID       string
	Model            string
	AllowExternalLLM bool
}

type preFlightEvalResult struct {
	AutonomyLevel           string
	TriggeredRedlines       []string
	MatchedPrinciples       []string
	MatchedEntityIDs        []string
	MatchedEntityNames      []string
	PrecedentSummary        string
	ScopeRelevance          string
	Confidence              float64
	EvaluationMode          string
	EvaluationModel         string
	SecurityChannel         string
	SecurityBlockedExternal bool
	Recommendation          string
	RecommendedAction       string
	DraftReason             string
}

// CreatePreFlightPack evaluates an incoming OA approval, L3 agent approval, GitLab CI failure,
// or critical anomaly against the Realm's Mind Capsule (Redlines, Boundaries, Entities, Precedents)
// using semantic AI reasoning when a safe LLM channel is available, and a restrained neutral
// fallback when offline or blocked by sensitive-realm channel guards.
// Deduplicates by DedupeKey so repeated events never spam duplicate cards.
func (r *Repository) CreatePreFlightPack(ctx context.Context, req CreatePreFlightRequest) (PreFlightPack, bool, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return PreFlightPack{}, false, err
	}
	title := strings.TrimSpace(req.Title)
	summary := strings.TrimSpace(req.Summary)
	if title == "" {
		return PreFlightPack{}, false, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}
	source := strings.ToLower(strings.TrimSpace(req.Source))
	if source == "" {
		source = "manual"
	}

	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" && (req.ProjectName != "" || req.Workspace != "") {
		if matched := r.resolveRealmByProjectOrWorkspace(ctx, req.ProjectName, req.Workspace); matched != "" {
			realmID = matched
		}
	}
	if realmID == "" {
		realmID = "realm_work"
	}

	dedupeKey := strings.TrimSpace(req.DedupeKey)
	if dedupeKey == "" {
		sum := sha1.Sum([]byte(realmID + "|" + source + "|" + strings.ToLower(title)))
		dedupeKey = "pf:" + hex.EncodeToString(sum[:8])
	}

	r.mu.Lock()
	existing := r.loadAllPreFlightPacks(ctx)
	for _, it := range existing {
		if it.DedupeKey == dedupeKey && it.Status == "pending" {
			r.mu.Unlock()
			return it, false, nil
		}
	}
	r.mu.Unlock()

	eval := r.evaluatePreFlight(ctx, preFlightEvalInput{
		RealmID:          realmID,
		Source:           source,
		AutonomyLevel:    req.AutonomyLevel,
		Title:            title,
		Summary:          summary,
		ProjectName:      strings.TrimSpace(req.ProjectName),
		Workspace:        strings.TrimSpace(req.Workspace),
		ApprovalTool:     strings.TrimSpace(req.ApprovalTool),
		Mode:             req.Mode,
		ProviderID:       req.ProviderID,
		Model:            req.Model,
		AllowExternalLLM: req.AllowExternalLLM,
	})

	pack := PreFlightPack{
		ID:                      randomID("pfp"),
		RealmID:                 realmID,
		Source:                  source,
		AutonomyLevel:           eval.AutonomyLevel,
		Status:                  "pending",
		Title:                   trimRunes(title, 96),
		Summary:                 trimRunes(summary, 280),
		TriggeredRedlines:       nonNilSlice(eval.TriggeredRedlines),
		MatchedPrinciples:       nonNilSlice(eval.MatchedPrinciples),
		MatchedEntityIDs:        nonNilSlice(eval.MatchedEntityIDs),
		MatchedEntityNames:      nonNilSlice(eval.MatchedEntityNames),
		PrecedentSummary:        eval.PrecedentSummary,
		ScopeRelevance:          eval.ScopeRelevance,
		Confidence:              eval.Confidence,
		EvaluationMode:          eval.EvaluationMode,
		EvaluationModel:         eval.EvaluationModel,
		SecurityChannel:         eval.SecurityChannel,
		SecurityBlockedExternal: eval.SecurityBlockedExternal,
		Recommendation:          eval.Recommendation,
		RecommendedAction:       eval.RecommendedAction,
		DraftReason:             eval.DraftReason,
		ProjectName:             strings.TrimSpace(req.ProjectName),
		Workspace:               strings.TrimSpace(req.Workspace),
		SessionKey:              strings.TrimSpace(req.SessionKey),
		ApprovalID:              strings.TrimSpace(req.ApprovalID),
		ApprovalTool:            strings.TrimSpace(req.ApprovalTool),
		DedupeKey:               dedupeKey,
		CreatedAt:               r.nowRFC3339(),
	}

	r.mu.Lock()
	all := r.loadAllPreFlightPacks(ctx)
	next := append([]PreFlightPack{pack}, all...)
	err := r.saveAllPreFlightPacks(ctx, next)
	r.mu.Unlock()
	if err != nil {
		return PreFlightPack{}, false, err
	}
	return pack, true, nil
}

// ReevaluatePreFlightPack re-runs semantic AI (or safe local fallback) pre-flight evaluation on an existing pack.
func (r *Repository) ReevaluatePreFlightPack(ctx context.Context, id string, req ReevaluatePreFlightRequest) (PreFlightPack, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return PreFlightPack{}, err
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return PreFlightPack{}, fmt.Errorf("%w: id is required", ErrInvalidInput)
	}

	r.mu.Lock()
	all := r.loadAllPreFlightPacks(ctx)
	var target *PreFlightPack
	for i := range all {
		if all[i].ID == cleanID {
			cp := all[i]
			target = &cp
			break
		}
	}
	r.mu.Unlock()
	if target == nil {
		return PreFlightPack{}, fmt.Errorf("%w: 未找到对应待审事项", ErrNotFound)
	}

	eval := r.evaluatePreFlight(ctx, preFlightEvalInput{
		RealmID:          target.RealmID,
		Source:           target.Source,
		AutonomyLevel:    target.AutonomyLevel,
		Title:            target.Title,
		Summary:          target.Summary,
		ProjectName:      target.ProjectName,
		Workspace:        target.Workspace,
		ApprovalTool:     target.ApprovalTool,
		Mode:             req.Mode,
		ProviderID:       req.ProviderID,
		Model:            req.Model,
		AllowExternalLLM: req.AllowExternalLLM,
	})

	r.mu.Lock()
	all = r.loadAllPreFlightPacks(ctx)
	idx := -1
	for i := range all {
		if all[i].ID == cleanID {
			idx = i
			break
		}
	}
	if idx < 0 {
		r.mu.Unlock()
		return PreFlightPack{}, fmt.Errorf("%w: 未找到对应待审事项", ErrNotFound)
	}
	all[idx].AutonomyLevel = eval.AutonomyLevel
	all[idx].TriggeredRedlines = nonNilSlice(eval.TriggeredRedlines)
	all[idx].MatchedPrinciples = nonNilSlice(eval.MatchedPrinciples)
	all[idx].MatchedEntityIDs = nonNilSlice(eval.MatchedEntityIDs)
	all[idx].MatchedEntityNames = nonNilSlice(eval.MatchedEntityNames)
	all[idx].PrecedentSummary = eval.PrecedentSummary
	all[idx].ScopeRelevance = eval.ScopeRelevance
	all[idx].Confidence = eval.Confidence
	all[idx].EvaluationMode = eval.EvaluationMode
	all[idx].EvaluationModel = eval.EvaluationModel
	all[idx].SecurityChannel = eval.SecurityChannel
	all[idx].SecurityBlockedExternal = eval.SecurityBlockedExternal
	all[idx].Recommendation = eval.Recommendation
	all[idx].RecommendedAction = eval.RecommendedAction
	all[idx].DraftReason = eval.DraftReason
	updated := all[idx]
	err := r.saveAllPreFlightPacks(ctx, all)
	r.mu.Unlock()
	if err != nil {
		return PreFlightPack{}, err
	}
	return updated, nil
}

func (r *Repository) evaluatePreFlight(ctx context.Context, in preFlightEvalInput) preFlightEvalResult {
	queryText := strings.TrimSpace(in.Title + " " + in.Summary + " " + in.ProjectName + " " + in.ApprovalTool)
	capsule, _ := r.BuildMindCapsule(ctx, CapsuleOptions{
		RealmID:      in.RealmID,
		ProjectName:  in.ProjectName,
		Query:        queryText,
		MaxChars:     3200,
		IncludeItems: true,
	})

	var targetRealm *Realm
	if realms, err := r.ListRealms(ctx); err == nil {
		for i := range realms {
			if realms[i].ID == in.RealmID {
				targetRealm = &realms[i]
				break
			}
		}
	}

	// Collect all active principles in the Realm so boundary/routing/heuristic rules are never dropped
	// behind redlines during semantic evaluation.
	allPrinciplesRaw, _ := r.ListPrinciples(ctx, in.RealmID, true)
	activePrinciples := make([]Principle, 0, len(allPrinciplesRaw))
	for _, p := range allPrinciplesRaw {
		if p.Active {
			activePrinciples = append(activePrinciples, p)
		}
	}
	if len(activePrinciples) == 0 && len(capsule.Principles) > 0 {
		for _, p := range capsule.Principles {
			if p.Active {
				activePrinciples = append(activePrinciples, p)
			}
		}
	}

	matchedEntIDs := make([]string, 0, len(capsule.Entities))
	matchedEntNames := make([]string, 0, len(capsule.Entities))
	for i, e := range capsule.Entities {
		if i >= 4 {
			break
		}
		matchedEntIDs = append(matchedEntIDs, e.ID)
		matchedEntNames = append(matchedEntNames, e.Name)
	}

	precedent := ""
	if len(capsule.Memories) > 0 {
		m := capsule.Memories[0]
		precedent = fmt.Sprintf("先例：%s（%s）", trimRunes(m.Title, 32), trimRunes(m.Content, 56))
	}

	wantLocal := strings.EqualFold(strings.TrimSpace(in.Mode), "local")
	llmCfg, safety, blockedExternal := ResolveSafeHelperLLM(
		ctx, r.store, targetRealm, queryText, in.ProviderID, in.Model, in.AllowExternalLLM,
	)

	res := preFlightEvalResult{
		MatchedEntityIDs:        matchedEntIDs,
		MatchedEntityNames:      matchedEntNames,
		PrecedentSummary:        precedent,
		EvaluationMode:          "local",
		SecurityChannel:         safety.Channel,
		SecurityBlockedExternal: blockedExternal,
	}

	// 1. Primary path: generic AI semantic pre-flight grounded strictly in the user's Noosphere
	if !wantLocal && llmCfg.IsConfigured() && !blockedExternal {
		identity, _ := r.GetIdentity(ctx)
		owner := fallbackOwnerName(identity)
		client := r.getHTTPClient()
		if client == nil {
			client = &http.Client{Timeout: preFlightLLMTimeout + 3*time.Second}
		}
		if aiRes, ok := evaluatePreFlightWithLLM(ctx, client, llmCfg, owner, capsule, activePrinciples, in); ok {
			res.TriggeredRedlines = aiRes.TriggeredRedlines
			res.MatchedPrinciples = aiRes.MatchedPrinciples
			res.ScopeRelevance = aiRes.ScopeRelevance
			res.Confidence = aiRes.Confidence
			res.EvaluationMode = "llm"
			res.EvaluationModel = llmCfg.Model
			res.Recommendation = aiRes.Recommendation
			res.RecommendedAction = aiRes.RecommendedAction
			res.DraftReason = aiRes.DraftReason
		}
	}

	// 2. Restrained offline / local fallback: NEVER fabricates redlines or defaults approvals to reject
	if res.EvaluationMode != "llm" {
		matchedRef := matchRelatedPrinciples(queryText, activePrinciples)
		res.TriggeredRedlines = []string{}
		res.MatchedPrinciples = matchedRef
		rec, act, draft := synthesizeLocalPreFlightGuidance(
			in.Source, in.AutonomyLevel, in.Title, in.Summary, matchedRef, precedent, in.ProjectName, blockedExternal,
		)
		res.Recommendation = rec
		res.RecommendedAction = act
		res.DraftReason = draft
	}

	level := strings.ToUpper(strings.TrimSpace(in.AutonomyLevel))
	if level != "L2" && level != "L3" {
		if in.Source == "oa_sentinel" || in.Source == "session_approval" || len(res.TriggeredRedlines) > 0 {
			level = "L3"
		} else {
			level = "L2"
		}
	}
	res.AutonomyLevel = level
	return res
}

type llmPreFlightDecision struct {
	ScopeRelevance    string   `json:"scope_relevance"`
	TriggeredRedlines []string `json:"triggered_redlines"`
	MatchedPrinciples []string `json:"matched_principles"`
	RecommendedAction string   `json:"recommended_action"`
	Confidence        float64  `json:"confidence"`
	Recommendation    string   `json:"recommendation"`
	DraftReason       string   `json:"draft_reason"`
}

func evaluatePreFlightWithLLM(
	ctx context.Context,
	client *http.Client,
	llmCfg aiprovider.ResolvedModel,
	owner string,
	capsule MindCapsuleResponse,
	activePrinciples []Principle,
	in preFlightEvalInput,
) (preFlightEvalResult, bool) {
	principlesBlock := formatActivePrinciplesForPreFlight(activePrinciples)
	var sys strings.Builder
	sys.WriteString("你是【" + owner + "】的个人识海预审引擎。请严格依据下方提供的「本尊识海准则、职责边界、实体脉络与历史先例」，对待审事件做客观、克制、贴合本尊真实原则的语义预审。\n\n")
	sys.WriteString("核心判断准则（必须严格遵守）：\n")
	sys.WriteString("1. 职责相关度（scope_relevance）：先结合识海中的职责边界（boundary）、实体归属与记忆，判断该事件属于：\n")
	sys.WriteString("   - \"owned\"：本尊直接主责或核心关联事项；\n")
	sys.WriteString("   - \"related\"：间接相关、跨团队协同或需知情核对；\n")
	sys.WriteString("   - \"out_of_scope\"：明显不在本尊主责范围内（如其他团队/系统的常规流程、抄送或随行审批节点）。\n")
	sys.WriteString("2. 语义真触发校验（triggered_redlines）：\n")
	sys.WriteString("   - 仅当事件意图在语义上【确实违背或即将触犯】某条硬红线（redline）时，才将其精确标题填入 triggered_redlines；\n")
	sys.WriteString("   - 严格区分“合规申请/正常执行安全动作”与“违规跳过/突破底线”，绝不可仅因出现相关词汇就误判违规；\n")
	sys.WriteString("   - 若无实质红线违背，triggered_redlines 必须返回空数组 []；\n")
	sys.WriteString("   - 若识海存在适用的职责边界、分流或权衡准则（boundary/heuristic），优先遵循并将精确标题填入 matched_principles。\n")
	sys.WriteString("3. 建议动作（recommended_action，从以下枚举择一）：\n")
	sys.WriteString("   - \"reject\"：仅限高置信度（>=0.75）确认【实质违背红线】且必须退回/拦截时使用，此时 triggered_redlines 不能为空；\n")
	sys.WriteString("   - \"approve\"：事件合规无冲突，或依据本尊的职责边界/放行准则适合轻量确认或放行；\n")
	sys.WriteString("   - \"review\"：信息不足、存在权衡或需本尊结合上下文亲自确认时使用（拿不准时宁可选 review，绝不误判 reject）；\n")
	sys.WriteString("   - \"dispatch_fix\"：CI 失败、构建或任务异常等适合派发后台 Agent 排查修复的技术问题；\n")
	sys.WriteString("   - \"dismiss\"：明显属于无关噪音或无需本尊介入的事项。\n")
	sys.WriteString("4. 文案克制准确：recommendation 用 1 句简洁中文说清判断依据（<=60字）；draft_reason 贴合 recommended_action 给出可直接复制的理由/备注（review/dismiss 可留空或简短核对提示）。绝不编造识海里不存在的原则标题或事实。\n")
	sys.WriteString("5. 必须仅输出严格 JSON 对象，不要包含 Markdown 代码块之外的多余文字：\n")
	sys.WriteString(`{"scope_relevance":"owned|related|out_of_scope","triggered_redlines":[],"matched_principles":[],"recommended_action":"approve|reject|review|dispatch_fix|dismiss","confidence":0.85,"recommendation":"...","draft_reason":"..."}`)

	if principlesBlock != "" {
		sys.WriteString("\n\n【本尊当前域全部生效准则（原则标题须严格匹配此表）】\n")
		sys.WriteString(principlesBlock)
	}
	if strings.TrimSpace(capsule.Text) != "" {
		sys.WriteString("\n\n【本尊心智胶囊（实体脉络与历史先例）】\n")
		sys.WriteString(capsule.Text)
	}

	var userMsg strings.Builder
	userMsg.WriteString("【待预审事件】\n")
	userMsg.WriteString("来源：" + fallbackString(in.Source, "manual") + "\n")
	userMsg.WriteString("标题：" + in.Title + "\n")
	if in.Summary != "" {
		userMsg.WriteString("摘要/内容：" + in.Summary + "\n")
	}
	if in.ProjectName != "" {
		userMsg.WriteString("关联项目：" + in.ProjectName + "\n")
	}
	if in.ApprovalTool != "" {
		userMsg.WriteString("审批工具：" + in.ApprovalTool + "\n")
	}

	callCtx, cancel := context.WithTimeout(ctx, preFlightLLMTimeout)
	defer cancel()

	res, err := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(520, []llmcompat.ChatMessage{
		{Role: "system", Content: sys.String()},
		{Role: "user", Content: userMsg.String()},
	}))
	if err != nil || res.Status >= 400 || strings.TrimSpace(res.Content) == "" {
		return preFlightEvalResult{}, false
	}

	var parsed llmPreFlightDecision
	if !parseLooseJSON(res.Content, &parsed) {
		return preFlightEvalResult{}, false
	}

	return sanitizeLLMPreFlightDecision(parsed, activePrinciples, in), true
}

func formatActivePrinciplesForPreFlight(principles []Principle) string {
	if len(principles) == 0 {
		return ""
	}
	ordered := append([]Principle(nil), principles...)
	catRank := func(c string) int {
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "redline":
			return 0
		case "boundary":
			return 1
		case "heuristic":
			return 2
		case "value":
			return 3
		default:
			return 4
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		ri, rj := catRank(ordered[i].Category), catRank(ordered[j].Category)
		if ri != rj {
			return ri < rj
		}
		return ordered[i].Confidence > ordered[j].Confidence
	})
	if len(ordered) > preFlightMaxPrinciplesLLM {
		ordered = ordered[:preFlightMaxPrinciplesLLM]
	}

	var b strings.Builder
	for _, p := range ordered {
		cat := strings.TrimSpace(p.Category)
		if cat == "" {
			cat = "heuristic"
		}
		b.WriteString(fmt.Sprintf("- [%s] 《%s》：%s", cat, strings.TrimSpace(p.Title), trimRunes(strings.TrimSpace(p.Statement), 140)))
		if rat := strings.TrimSpace(p.Rationale); rat != "" {
			b.WriteString("（依据：" + trimRunes(rat, 80) + "）")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func sanitizeLLMPreFlightDecision(raw llmPreFlightDecision, activePrinciples []Principle, in preFlightEvalInput) preFlightEvalResult {
	byTitle := make(map[string]Principle, len(activePrinciples))
	for _, p := range activePrinciples {
		key := normalizePrincipleTitleKey(p.Title)
		if key != "" {
			byTitle[key] = p
		}
	}

	redlines := make([]string, 0, 3)
	matched := make([]string, 0, 4)
	seenRedline := map[string]bool{}
	seenMatched := map[string]bool{}

	for _, t := range raw.TriggeredRedlines {
		if p, ok := resolveKnownPrinciple(t, byTitle); ok {
			if strings.EqualFold(p.Category, "redline") {
				if !seenRedline[p.Title] {
					seenRedline[p.Title] = true
					redlines = append(redlines, p.Title)
				}
			} else if !seenMatched[p.Title] {
				// Non-redline principle (e.g. boundary/heuristic) belongs in MatchedPrinciples, not TriggeredRedlines.
				seenMatched[p.Title] = true
				matched = append(matched, p.Title)
			}
		}
	}
	for _, t := range raw.MatchedPrinciples {
		if p, ok := resolveKnownPrinciple(t, byTitle); ok {
			if !seenRedline[p.Title] && !seenMatched[p.Title] {
				seenMatched[p.Title] = true
				matched = append(matched, p.Title)
			}
		}
	}
	if len(redlines) > 3 {
		redlines = redlines[:3]
	}
	if len(matched) > 3 {
		matched = matched[:3]
	}

	scope := strings.ToLower(strings.TrimSpace(raw.ScopeRelevance))
	switch scope {
	case "owned", "related", "out_of_scope":
	default:
		scope = "related"
	}

	conf := raw.Confidence
	if conf < 0 {
		conf = 0
	}
	if conf > 1 {
		conf = 1
	}

	action := strings.ToLower(strings.TrimSpace(raw.RecommendedAction))
	switch action {
	case "approve", "reject", "review", "dispatch_fix", "escalate_council", "dismiss":
	default:
		action = "review"
	}

	rec := trimRunes(strings.TrimSpace(raw.Recommendation), 140)
	draft := trimRunes(strings.TrimSpace(raw.DraftReason), 240)

	// Anti-false-positive safety valve: never emit a red "reject" recommendation without
	// a verified active redline, adequate confidence, and in-scope ownership relevance.
	if action == "reject" && (len(redlines) == 0 || conf < preFlightRejectMinConf || scope == "out_of_scope") {
		action = "review"
		if rec == "" {
			rec = "存在待核对项但红线依据不足，建议本尊确认或转入推演"
		}
	}

	if rec == "" {
		switch action {
		case "reject":
			rec = fmt.Sprintf("高置信度触及红线「%s」，建议退回核实", redlines[0])
		case "approve":
			if scope == "out_of_scope" {
				rec = "非本尊主责范围且未见红线冲突，可按既定边界轻量放行"
			} else {
				rec = "经语义核对未见红线冲突，可确认放行"
			}
		case "dispatch_fix":
			proj := fallbackString(in.ProjectName, "对应项目")
			rec = fmt.Sprintf("已定位异常上下文，建议派发 %s Agent 自动排查修复", proj)
		case "dismiss":
			rec = "与本尊当前职责关联较弱，可直接忽略移出队列"
		default:
			rec = "建议本尊结合背景确认，必要时转入推演细审"
		}
	}

	return preFlightEvalResult{
		TriggeredRedlines: redlines,
		MatchedPrinciples: matched,
		ScopeRelevance:    scope,
		Confidence:        conf,
		Recommendation:    rec,
		RecommendedAction: action,
		DraftReason:       draft,
	}
}

func normalizePrincipleTitleKey(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "《》「」『』\"'[]")
	return strings.ToLower(strings.TrimSpace(s))
}

func resolveKnownPrinciple(candidate string, byTitle map[string]Principle) (Principle, bool) {
	key := normalizePrincipleTitleKey(candidate)
	if key == "" {
		return Principle{}, false
	}
	if p, ok := byTitle[key]; ok {
		return p, true
	}
	return Principle{}, false
}

// ActOnPreFlightPack records a human-in-the-loop decision on a PreFlightPack.
func (r *Repository) ActOnPreFlightPack(ctx context.Context, id string, req PreFlightActionRequest) (PreFlightPack, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return PreFlightPack{}, err
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	var nextStatus string
	switch action {
	case "approve":
		nextStatus = "approved"
	case "reject":
		nextStatus = "rejected"
	case "dispatch_fix":
		nextStatus = "dispatched"
	case "escalate_council":
		nextStatus = "escalated"
	case "dismiss":
		nextStatus = "dismissed"
	default:
		return PreFlightPack{}, fmt.Errorf("%w: unsupported preflight action %q", ErrInvalidInput, action)
	}

	r.mu.Lock()
	all := r.loadAllPreFlightPacks(ctx)
	idx := -1
	for i := range all {
		if all[i].ID == strings.TrimSpace(id) {
			idx = i
			break
		}
	}
	if idx < 0 {
		r.mu.Unlock()
		return PreFlightPack{}, fmt.Errorf("%w: 未找到对应待审事项", ErrNotFound)
	}
	all[idx].Status = nextStatus
	all[idx].ResolvedAt = r.nowRFC3339()
	all[idx].ResolutionNote = strings.TrimSpace(req.Note)
	updated := all[idx]
	err := r.saveAllPreFlightPacks(ctx, all)
	r.mu.Unlock()
	if err != nil {
		return PreFlightPack{}, err
	}

	// Record L3 approvals/rejections into Chronicle for future precedent matching
	if updated.AutonomyLevel == "L3" && (nextStatus == "approved" || nextStatus == "rejected") {
		verb := "批准放行"
		if nextStatus == "rejected" {
			verb = "退回拦截"
		}
		note := fallbackString(updated.ResolutionNote, updated.DraftReason)
		_, _ = r.AddMemory(ctx, Memory{
			RealmID:    updated.RealmID,
			Kind:       "decision",
			Title:      fmt.Sprintf("预审结论（%s）：%s", verb, trimRunes(updated.Title, 38)),
			Content:    fmt.Sprintf("来源：%s\n结论：%s\n理由：%s", updated.Source, verb, note),
			Impact:     "medium",
			OccurredAt: updated.ResolvedAt,
			EntityIDs:  updated.MatchedEntityIDs,
			Tags:       []string{"预审结论", updated.Source},
			SourceRef:  "preflight:" + updated.ID,
		})
	}

	return updated, nil
}

// ReconcilePreFlightPacks auto-dismisses stale pending packs of a given source (e.g. oa_sentinel)
// that are no longer present in activeKeywords (such as deleted or already-approved OA tickets).
func (r *Repository) ReconcilePreFlightPacks(ctx context.Context, realmRef, source string, activeKeywords []string, note string) (int, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return 0, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	source = strings.ToLower(strings.TrimSpace(source))
	if source == "" {
		source = "oa_sentinel"
	}
	cleanActive := make([]string, 0, len(activeKeywords))
	for _, kw := range activeKeywords {
		if t := strings.ToLower(strings.TrimSpace(kw)); t != "" {
			cleanActive = append(cleanActive, t)
		}
	}
	if strings.TrimSpace(note) == "" {
		note = "上游待审列表已移除该工单，自动销项"
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadAllPreFlightPacks(ctx)
	dismissed := 0
	now := r.nowRFC3339()
	for i := range all {
		p := &all[i]
		if !strings.EqualFold(p.Status, "pending") {
			continue
		}
		if realmID != "" && p.RealmID != "" && p.RealmID != realmID {
			continue
		}
		if !strings.EqualFold(p.Source, source) {
			continue
		}
		hay := strings.ToLower(p.Title + " " + p.Summary + " " + p.DedupeKey)
		stillActive := false
		for _, kw := range cleanActive {
			if strings.Contains(hay, kw) {
				stillActive = true
				break
			}
		}
		if !stillActive {
			p.Status = "dismissed"
			p.ResolvedAt = now
			p.ResolutionNote = note
			dismissed++
		}
	}
	if dismissed > 0 {
		if err := r.saveAllPreFlightPacks(ctx, all); err != nil {
			return 0, err
		}
	}
	return dismissed, nil
}

func (r *Repository) resolveRealmByProjectOrWorkspace(ctx context.Context, projectName, workspace string) string {
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return ""
	}
	lp := strings.ToLower(strings.TrimSpace(projectName))
	lw := strings.ToLower(strings.TrimSpace(workspace))
	for _, rm := range realms {
		for _, pn := range rm.ProjectNames {
			if lp != "" && strings.EqualFold(strings.TrimSpace(pn), lp) {
				return rm.ID
			}
		}
		for _, mount := range rm.WorkspaceMounts {
			if lw != "" && mount.Workspace != "" && strings.Contains(lw, strings.ToLower(strings.TrimSpace(mount.Workspace))) {
				return rm.ID
			}
		}
	}
	return ""
}

// Generic process/approval boilerplate excluded from local lexical reference matching
// so benign workflow titles never trigger spurious collisions.
var preFlightStopBigrams = map[string]bool{
	"审批": true, "申请": true, "流程": true, "变更": true, "系统": true, "平台": true,
	"项目": true, "管理": true, "工作": true, "事项": true, "公司": true, "确认": true,
	"处理": true, "通知": true, "提醒": true, "监控": true, "待办": true, "新增": true,
	"更新": true, "版本": true, "提交": true, "通过": true, "需要": true, "必须": true,
	"原则": true, "规则": true, "标准": true, "规范": true, "进行": true, "相关": true,
	"当前": true, "部门": true, "团队": true, "人员": true, "情况": true, "问题": true,
	"方案": true, "计划": true, "时间": true, "节点": true, "记录": true, "文档": true,
	"待审": true, "审阅": true, "核对": true, "信息": true, "内容": true, "结果": true,
}

// matchRelatedPrinciples surfaces up to 3 potentially relevant principles as calm
// reference hints during offline/local fallback. It NEVER classifies them as redline violations.
func matchRelatedPrinciples(text string, principles []Principle) []string {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" || len(principles) == 0 {
		return []string{}
	}
	type candidate struct {
		title string
		score int
	}
	cands := make([]candidate, 0, len(principles))
	for _, p := range principles {
		if !p.Active {
			continue
		}
		score := principleLexicalRelevance(lower, p)
		if score >= 3 {
			cands = append(cands, candidate{title: p.Title, score: score})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		return cands[i].score > cands[j].score
	})
	hits := make([]string, 0, 3)
	for _, c := range cands {
		hits = append(hits, c.title)
		if len(hits) >= 3 {
			break
		}
	}
	return cleanStrings(hits)
}

func principleLexicalRelevance(lowerEvent string, p Principle) int {
	score := 0
	// Exact tag matches are strong topical hints
	for _, tag := range p.Tags {
		t := strings.ToLower(strings.TrimSpace(tag))
		if len([]rune(t)) >= 2 && !preFlightStopBigrams[t] && strings.Contains(lowerEvent, t) {
			score += 2
		}
	}
	// Distinct non-boilerplate bigrams from title + statement
	target := strings.ToLower(p.Title + " " + p.Statement)
	runes := []rune(target)
	seen := make(map[string]bool)
	for i := 0; i < len(runes)-1; i++ {
		bg := string(runes[i : i+2])
		if seen[bg] || preFlightStopBigrams[bg] {
			continue
		}
		if strings.TrimSpace(bg) == "" || strings.ContainsAny(bg, "，。、：；！？（）()[]\"'·-_/\\| ") {
			continue
		}
		if strings.Contains(lowerEvent, bg) {
			seen[bg] = true
			score++
		}
	}
	return score
}

func synthesizeLocalPreFlightGuidance(
	source, level, title, summary string,
	matchedPrinciples []string,
	precedent, projectName string,
	blockedExternal bool,
) (recommendation, action, draftReason string) {
	switch source {
	case "gitlab_ci", "session_error":
		proj := fallbackString(projectName, "对应项目")
		recommendation = fmt.Sprintf("已定位异常上下文，建议派发 %s Agent 排查修复", proj)
		action = "dispatch_fix"
		draftReason = fmt.Sprintf("请基于异常摘要排查并给出修复方案与验证结果：%s（%s）", trimRunes(title, 60), trimRunes(summary, 100))
		return
	default:
		// Restrained offline fallback: NEVER auto-recommend "reject" without semantic AI verification.
		action = "review"
		draftReason = ""
		if blockedExternal {
			if len(matchedPrinciples) > 0 {
				recommendation = fmt.Sprintf("敏感域未启用安全 AI 通道，已关联参考准则「%s」，待本尊确认或转入推演", matchedPrinciples[0])
			} else {
				recommendation = "敏感域未启用安全 AI 通道，本地模式不做自动拦截，待本尊确认或转入推演"
			}
			return
		}
		if len(matchedPrinciples) > 0 {
			recommendation = fmt.Sprintf("本地模式已关联参考准则「%s」，待本尊结合上下文确认或转入推演", matchedPrinciples[0])
			return
		}
		if strings.ToUpper(strings.TrimSpace(level)) == "L2" && source == "manual" {
			recommendation = "本地模式已收纳，待本尊确认处理方式或转入推演"
			return
		}
		if precedent != "" {
			recommendation = "本地模式不做自动拦截判定，可参考历史先例确认或转入推演"
			return
		}
		recommendation = "本地模式不做自动拦截判定，请本尊结合上下文确认或转入推演"
		return
	}
}
