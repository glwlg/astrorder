package noosphere

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
)

func (r *Repository) loadAllCouncilRuns(ctx context.Context) []CouncilRun {
	var all []CouncilRun
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefCouncilRuns, &all)
	}
	if all == nil {
		return []CouncilRun{}
	}
	return all
}

// ListCouncilRuns returns recent Council of Minds deliberations scoped by Realm.
func (r *Repository) ListCouncilRuns(ctx context.Context, realmRef string, limit int) ([]CouncilRun, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	all := r.loadAllCouncilRuns(ctx)
	out := make([]CouncilRun, 0, len(all))
	for _, run := range all {
		if realmID != "" && run.RealmID != "" && run.RealmID != realmID {
			continue
		}
		out = append(out, run)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (r *Repository) saveCouncilRun(ctx context.Context, run CouncilRun) error {
	if r.store == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadAllCouncilRuns(ctx)
	next := append([]CouncilRun{run}, all...)
	if len(next) > maxCouncilRuns {
		next = next[:maxCouncilRuns]
	}
	return r.writeJSON(ctx, PrefCouncilRuns, next)
}

func (r *Repository) linkDecisionToCouncilRun(ctx context.Context, councilRunID, decisionID string) error {
	if r.store == nil || councilRunID == "" || decisionID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadAllCouncilRuns(ctx)
	changed := false
	for i := range all {
		if all[i].ID == councilRunID {
			all[i].DecisionID = decisionID
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	return r.writeJSON(ctx, PrefCouncilRuns, all)
}

// DeliberateCouncil convenes the 3-perspective Council of Minds (Guardian / Pragmatist / Devil's Advocate)
// grounded in the Realm's real Noosphere and synthesizes an owner-aligned Decision Matrix.
// Strictly enforces EvaluateLLMChannelSafety so sensitive realms never leak to unmasked external models.
func (r *Repository) DeliberateCouncil(ctx context.Context, httpClient *http.Client, req CouncilDeliberateRequest) (CouncilRun, error) {
	start := time.Now()
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return CouncilRun{}, fmt.Errorf("%w: prompt is required", ErrInvalidInput)
	}
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return CouncilRun{}, err
	}

	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" {
		realmID = "realm_work"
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

	capsule, err := r.BuildMindCapsule(ctx, CapsuleOptions{
		RealmID:      realmID,
		Query:        prompt,
		MaxChars:     3400,
		IncludeItems: true,
	})
	if err != nil {
		return CouncilRun{}, err
	}

	identity, _ := r.GetIdentity(ctx)
	owner := fallbackOwnerName(identity)

	var llmCfg aiprovider.ResolvedModel
	if strings.TrimSpace(req.ProviderID) != "" {
		if resolved, ok := aiprovider.Resolve(ctx, r.store, req.ProviderID, req.Model); ok {
			llmCfg = resolved
		}
	}
	if !llmCfg.IsConfigured() {
		llmCfg = resolveDefaultHelperLLM(ctx, r.store)
		if m := strings.TrimSpace(req.Model); m != "" {
			llmCfg.Model = m
		}
	}

	wantLocal := strings.EqualFold(strings.TrimSpace(req.Mode), "local")
	safety := EvaluateLLMChannelSafety(ctx, r.store, targetRealm, prompt, llmCfg)
	blockedExternal := !wantLocal && llmCfg.IsConfigured() && safety.RequiresGuard && !safety.SafeForSensitive && !req.AllowExternalLLM

	mode := "local"
	var seats []CouncilSeatOpinion
	var matrix CouncilMatrix

	if !wantLocal && llmCfg.IsConfigured() && !blockedExternal {
		client := httpClient
		if client == nil {
			client = &http.Client{Timeout: 90 * time.Second}
		}
		if llmSeats, llmMatrix, ok := runLLMCouncil(ctx, client, llmCfg, owner, identity, capsule, prompt); ok {
			mode = "llm"
			seats = llmSeats
			matrix = llmMatrix
		}
	}

	if len(seats) == 0 {
		seats, matrix = buildLocalCouncil(owner, identity, capsule, prompt)
	}

	run := CouncilRun{
		ID:                      randomID("council"),
		RealmID:                 capsule.RealmID,
		RealmName:               capsule.RealmName,
		Prompt:                  prompt,
		Mode:                    mode,
		Model:                   llmCfg.Model,
		SecurityChannel:         safety.Channel,
		SecurityBlockedExternal: blockedExternal,
		SecurityWarning:         safety.Warning,
		DurationMs:              time.Since(start).Milliseconds(),
		Seats:                   seats,
		Matrix:                  matrix,
		MatchedPrinciples:       nonNilSlice(capsule.Principles),
		MatchedEntities:         nonNilSlice(capsule.Entities),
		MatchedMemories:         nonNilSlice(capsule.Memories),
		CreatedAt:               r.nowRFC3339(),
	}
	if run.DurationMs <= 0 {
		run.DurationMs = 1
	}

	_ = r.saveCouncilRun(ctx, run)
	return run, nil
}

type seatSpec struct {
	role   string
	title  string
	accent string
	focus  string
}

func runLLMCouncil(ctx context.Context, client *http.Client, llmCfg aiprovider.ResolvedModel, owner string, id Identity, capsule MindCapsuleResponse, prompt string) ([]CouncilSeatOpinion, CouncilMatrix, bool) {
	specs := []seatSpec{
		{
			role:   "guardian",
			title:  "边界审查",
			accent: "orange",
			focus:  "你代表【" + owner + "】的「边界审查」视角。严查红线原则（redline）、职责边界（boundary）、合规安全风险与历史经验，不做模糊让步。",
		},
		{
			role:   "pragmatist",
			title:  "务实推进",
			accent: "cobalt",
			focus:  "你代表【" + owner + "】的「务实推进」视角。立足项目目标、关键干系人和时间窗口，在不碰红线的前提下找出最小可行或分期推进方案。",
		},
		{
			role:   "devil_advocate",
			title:  "风险挑战",
			accent: "amber",
			focus:  "你代表【" + owner + "】的「风险挑战」视角。专门质疑当前方案的隐含假设、承诺漂移风险、二阶副作用、责任推诿空间和最容易忽视的盲区。",
		},
	}

	seats := make([]CouncilSeatOpinion, len(specs))
	okFlags := make([]bool, len(specs))
	var wg sync.WaitGroup
	for i, sp := range specs {
		wg.Add(1)
		go func(idx int, spec seatSpec) {
			defer wg.Done()
			sys := spec.focus + "\n严格基于下方真实识海心智胶囊作答，禁止编造不存在的人或事。\n必须仅输出严格 JSON 对象，格式：" +
				`{"stance":"4-6字鲜明立场","points":["1. 精炼论点1（含原则或先例）","2. 精炼论点2"],"cited_principles":["原则标题"],"cited_entities":["实体名"],"risk_score":65}` +
				"\n\n" + capsule.Text
			callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			res, err := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(600, []llmcompat.ChatMessage{
				{Role: "system", Content: sys},
				{Role: "user", Content: "待议题：" + prompt},
			}))
			cancel()
			if err != nil || res.Status >= 400 || strings.TrimSpace(res.Content) == "" {
				return
			}
			var parsed struct {
				Stance          string   `json:"stance"`
				Points          []string `json:"points"`
				CitedPrinciples []string `json:"cited_principles"`
				CitedEntities   []string `json:"cited_entities"`
				RiskScore       int      `json:"risk_score"`
			}
			if !parseLooseJSON(res.Content, &parsed) || len(parsed.Points) == 0 {
				return
			}
			seats[idx] = CouncilSeatOpinion{
				Role:            spec.role,
				Title:           spec.title,
				Stance:          fallbackString(parsed.Stance, "审慎评估"),
				Accent:          spec.accent,
				Points:          cleanStrings(parsed.Points),
				CitedPrinciples: cleanStrings(parsed.CitedPrinciples),
				CitedEntities:   cleanStrings(parsed.CitedEntities),
				RiskScore:       clampInt(parsed.RiskScore, 10, 98),
			}
			okFlags[idx] = true
		}(i, sp)
	}
	wg.Wait()

	// Fill any seat that timed out from local fallback so the 3-column UI is always complete
	localSeats, localMatrix := buildLocalCouncil(owner, id, capsule, prompt)
	anyLLM := false
	for i := range seats {
		if okFlags[i] {
			anyLLM = true
		} else {
			seats[i] = localSeats[i]
		}
	}
	if !anyLLM {
		return nil, CouncilMatrix{}, false
	}

	// Synthesizer call: converge 3 seats into 《本尊拍板矩阵》
	var debateSummary strings.Builder
	for _, s := range seats {
		debateSummary.WriteString(fmt.Sprintf("【%s｜%s】\n", s.Title, s.Stance))
		for _, pt := range s.Points {
			debateSummary.WriteString("- " + pt + "\n")
		}
	}
	synthSys := fmt.Sprintf("你是【%s】的决策综合助手。综合三方视角，按【%s】的真实表达风格（%s）收敛出一份清晰的决策建议。\n"+
		"必须仅输出严格 JSON 对象，格式："+
		`{"verdict":"一句话结论","alignment_score":92,"checklist":["执行要点1","执行要点2","执行要点3"],"ready_script":"2句话可直接发送给对方的克制口径","recommended_review_days":14,"key_risks":["核心风险"]}`,
		owner, owner, fallbackString(id.VoiceStyle, "结论先行、边界清晰、务实克制"))
	callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	res, err := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(700, []llmcompat.ChatMessage{
		{Role: "system", Content: synthSys},
		{Role: "user", Content: "议题：" + prompt + "\n\n三方辩论记录：\n" + debateSummary.String()},
	}))
	cancel()
	matrix := localMatrix
	if err == nil && res.Status < 400 && strings.TrimSpace(res.Content) != "" {
		var parsed CouncilMatrix
		if parseLooseJSON(res.Content, &parsed) && strings.TrimSpace(parsed.Verdict) != "" {
			if parsed.AlignmentScore <= 0 || parsed.AlignmentScore > 100 {
				parsed.AlignmentScore = 90
			}
			if parsed.RecommendedReviewDays != 7 && parsed.RecommendedReviewDays != 14 && parsed.RecommendedReviewDays != 30 {
				parsed.RecommendedReviewDays = 14
			}
			if len(parsed.Checklist) == 0 {
				parsed.Checklist = localMatrix.Checklist
			}
			if strings.TrimSpace(parsed.ReadyScript) == "" {
				parsed.ReadyScript = localMatrix.ReadyScript
			}
			matrix = parsed
		}
	}
	return seats, matrix, true
}

func buildLocalCouncil(owner string, id Identity, capsule MindCapsuleResponse, prompt string) ([]CouncilSeatOpinion, CouncilMatrix) {
	var redlines, heuristics []Principle
	for _, p := range capsule.Principles {
		if p.Category == "redline" || p.Category == "boundary" {
			redlines = append(redlines, p)
		} else {
			heuristics = append(heuristics, p)
		}
	}

	var peopleNames, projectNames []string
	for _, e := range capsule.Entities {
		if e.IsSelf {
			continue
		}
		if e.Kind == "person" && len(peopleNames) < 3 {
			peopleNames = append(peopleNames, e.Name)
		} else if len(projectNames) < 3 {
			projectNames = append(projectNames, e.Name)
		}
	}

	// Seat 1: Guardian
	gPoints := make([]string, 0, 3)
	gCitedP := make([]string, 0, 2)
	gStance := "严守底线"
	gRisk := 68
	if len(redlines) > 0 {
		gStance = "明确警惕"
		gRisk = 82
		gPoints = append(gPoints, fmt.Sprintf("1. 触发核心底线「%s」：%s", redlines[0].Title, trimRunes(redlines[0].Statement, 68)))
		gCitedP = append(gCitedP, redlines[0].Title)
		if len(redlines) > 1 {
			gPoints = append(gPoints, fmt.Sprintf("2. 边界约束「%s」：%s", redlines[1].Title, trimRunes(redlines[1].Statement, 64)))
			gCitedP = append(gCitedP, redlines[1].Title)
		}
	} else {
		gPoints = append(gPoints, "1. 底线核查：确保不引入不可逆的安全、合规或职责越界风险。")
	}
	if len(capsule.Memories) > 0 {
		gPoints = append(gPoints, fmt.Sprintf("%d. 历史先例参照：「%s」提示此类决策须前置书面边界。", len(gPoints)+1, trimRunes(capsule.Memories[0].Title, 32)))
	}

	// Seat 2: Pragmatist
	pPoints := make([]string, 0, 3)
	pCitedP := make([]string, 0, 2)
	if len(projectNames) > 0 || len(peopleNames) > 0 {
		scope := strings.Join(append(projectNames, peopleNames...), " / ")
		pPoints = append(pPoints, fmt.Sprintf("1. 推进焦点：围绕「%s」聚焦可演示、可验收的最小闭环交付，不因枝节卡停主线。", trimRunes(scope, 40)))
	} else {
		pPoints = append(pPoints, "1. 推进焦点：拆分「可先试行部分」与「必须严锁门禁部分」，分阶段拿到进展。")
	}
	if len(heuristics) > 0 {
		pPoints = append(pPoints, fmt.Sprintf("2. 权衡尺度「%s」：%s", heuristics[0].Title, trimRunes(heuristics[0].Statement, 68)))
		pCitedP = append(pCitedP, heuristics[0].Title)
	} else {
		pPoints = append(pPoints, "2. 折中路径：采用隔离/沙箱或试点范围先行，把正式上线与核心权限锁定为独立验收门禁。")
	}

	// Seat 3: Devil's Advocate
	dPoints := []string{
		"1. 承诺漂移风险：口头约定「先推进、后补齐」在高压排期下大概率演变为无限期拖延，必须绑定硬截止日与书面留痕。",
		"2. 责任边界盲区：若未明确谁签字、谁验收、超期如何回退，后续返工成本将倒灌到我方团队。",
	}
	if len(capsule.Memories) > 1 {
		dPoints = append(dPoints, fmt.Sprintf("3. 关联预警：参考近期「%s」，需防跨项目依赖连锁延迟。", trimRunes(capsule.Memories[1].Title, 30)))
	}

	seats := []CouncilSeatOpinion{
		{
			Role:            "guardian",
			Title:           "边界审查",
			Stance:          gStance,
			Accent:          "orange",
			Points:          gPoints,
			CitedPrinciples: gCitedP,
			CitedEntities:   projectNames,
			RiskScore:       gRisk,
		},
		{
			Role:            "pragmatist",
			Title:           "务实推进",
			Stance:          "有条件推进",
			Accent:          "cobalt",
			Points:          pPoints,
			CitedPrinciples: pCitedP,
			CitedEntities:   peopleNames,
			RiskScore:       42,
		},
		{
			Role:            "devil_advocate",
			Title:           "风险挑战",
			Stance:          "风险警示",
			Accent:          "amber",
			Points:          dPoints,
			CitedEntities:   projectNames,
			RiskScore:       74,
		},
	}

	// Synthesize Matrix
	redlineAnchor := "核心安全与职责底线"
	if len(redlines) > 0 {
		redlineAnchor = redlines[0].Title
	}
	verdict := fmt.Sprintf("有条件分层推进：守住「%s」前置硬门禁，非敏感范围按最小闭环限期验证", trimRunes(redlineAnchor, 24))
	checklist := []string{
		fmt.Sprintf("书面明确「%s」不可突破边界并留痕", trimRunes(redlineAnchor, 22)),
		"锁定 14 天复核硬截止日与唯一责任人",
	}
	if len(peopleNames) > 0 {
		checklist = append(checklist, fmt.Sprintf("同步抄送 %s 对齐口径与验收标准", strings.Join(peopleNames[:minInt(2, len(peopleNames))], " / ")))
	} else {
		checklist = append(checklist, "将回退条件与验收指标写入会议纪要或项目看板")
	}

	readyScript := fmt.Sprintf("可以按期推进阶段性验证，但明确两条底线：第一，严守「%s」绝不后置；第二，设定 14 天验收硬节点并书面确认边界，未达标不进入正式放行。", trimRunes(redlineAnchor, 22))
	alignment := 88
	if len(capsule.Principles) >= 3 {
		alignment = 93
	}

	matrix := CouncilMatrix{
		Verdict:               verdict,
		AlignmentScore:        alignment,
		Checklist:             checklist,
		ReadyScript:           readyScript,
		RecommendedReviewDays: 14,
		KeyRisks: []string{
			"口头折中导致前置门禁被架空",
			"交付边界不清引发后期返工",
		},
	}
	return seats, matrix
}

func parseLooseJSON(raw string, dst any) bool {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)
	if json.Unmarshal([]byte(trimmed), dst) == nil {
		return true
	}
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start >= 0 && end > start {
		return json.Unmarshal([]byte(trimmed[start:end+1]), dst) == nil
	}
	return false
}
