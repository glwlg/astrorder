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

// DeliberateCouncil convenes the realm-aware 3-perspective Council of Minds
// grounded in the Realm's real Noosphere, optional PreFlight context, and privacy-safe
// cross-realm schedule hints, synthesizing an owner-aligned Decision Matrix.
// Uses ResolveSafeHelperLLM so verified safe/local/masked models power sensitive realms too.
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
				cp := realms[i]
				targetRealm = &cp
				break
			}
		}
	}
	domain := realmDomainKind(targetRealm, realmID)

	// Honor req.PreFlightID by loading the referenced PreFlight pack summary into deliberation context.
	var preFlightCtx string
	queryText := prompt
	if pfID := strings.TrimSpace(req.PreFlightID); pfID != "" {
		for _, p := range r.loadAllPreFlightPacks(ctx) {
			if p.ID == pfID {
				var sb strings.Builder
				sb.WriteString(fmt.Sprintf("【关联待审事项】%s", p.Title))
				if strings.TrimSpace(p.Summary) != "" {
					sb.WriteString("\n摘要：" + trimRunes(p.Summary, 220))
				}
				if strings.TrimSpace(p.Recommendation) != "" {
					sb.WriteString("\n初步建议：" + trimRunes(p.Recommendation, 140))
				}
				if len(p.TriggeredRedlines) > 0 {
					sb.WriteString("\n已命中红线：" + strings.Join(p.TriggeredRedlines, " / "))
				}
				preFlightCtx = sb.String()
				queryText = prompt + " " + p.Title
				break
			}
		}
	}

	// Include privacy-safe cross-realm schedule hints (title + date/time only, zero sensitive bodies).
	scheduleHints := r.CollectCrossRealmScheduleHints(ctx, realmID, 14)
	scheduleCtx := ""
	if len(scheduleHints) > 0 {
		if formatted := formatScheduleHintLines(scheduleHints, 360); formatted != "" {
			scheduleCtx = "【跨域日程与待办防冲突参考（只读 · 仅标题与时间）】\n" + formatted
		}
	}

	capsule, err := r.BuildMindCapsule(ctx, CapsuleOptions{
		RealmID:      realmID,
		Query:        queryText,
		MaxChars:     3400,
		IncludeItems: true,
	})
	if err != nil {
		return CouncilRun{}, err
	}

	identity, _ := r.GetIdentity(ctx)
	owner := fallbackOwnerName(identity)

	wantLocal := strings.EqualFold(strings.TrimSpace(req.Mode), "local")
	llmCfg, safety, blocked := ResolveSafeHelperLLM(ctx, r.store, targetRealm, prompt, req.ProviderID, req.Model, req.AllowExternalLLM)
	blockedExternal := !wantLocal && blocked

	extraContext := strings.TrimSpace(strings.Join(cleanStrings([]string{preFlightCtx, scheduleCtx}), "\n\n"))

	mode := "local"
	var seats []CouncilSeatOpinion
	var matrix CouncilMatrix

	if !wantLocal && isHelperModelCallable(llmCfg) && !blockedExternal {
		client := httpClient
		if client == nil {
			client = r.getHTTPClient()
		}
		if client == nil {
			client = &http.Client{Timeout: 90 * time.Second}
		}
		if llmSeats, llmMatrix, ok := runLLMCouncil(ctx, client, llmCfg, domain, owner, identity, capsule, prompt, extraContext, scheduleHints, preFlightCtx); ok {
			mode = "llm"
			seats = llmSeats
			matrix = llmMatrix
		}
	}

	if len(seats) == 0 {
		seats, matrix = buildLocalCouncil(domain, owner, identity, capsule, prompt, scheduleHints, preFlightCtx)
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

func councilSeatSpecsForDomain(domain, owner string) []seatSpec {
	switch domain {
	case "invest":
		return []seatSpec{
			{
				role:   "guardian",
				title:  "风控红线",
				accent: "orange",
				focus:  "你代表【" + owner + "】投资域的「风控红线」席位。严查单票仓位上限、止损纪律、回撤边界与流动性风险，绝不为短期浮盈或情绪妥协风控（严禁建议代发实盘指令）。",
			},
			{
				role:   "pragmatist",
				title:  "赔率与仓位",
				accent: "cobalt",
				focus:  "你代表【" + owner + "】投资域的「赔率与仓位」席位。理性评估胜率、赔率结构、估值安全边际与分批建仓/减仓节奏，给出清晰可执行的纪律方案。",
			},
			{
				role:   "devil_advocate",
				title:  "反向证伪",
				accent: "amber",
				focus:  "你代表【" + owner + "】投资域的「反向证伪」席位。专门拆解当前看多/看空逻辑中最脆弱的隐含假设、确认偏误、追涨情绪与最坏情景下的最大回撤。",
			},
		}
	case "life":
		return []seatSpec{
			{
				role:   "guardian",
				title:  "身心与家庭边界",
				accent: "orange",
				focus:  "你代表【" + owner + "】生活域的「身心与家庭边界」席位。优先守护健康作息、情绪能量、家人感受与个人生活底线，提醒过度透支或跨工作域的时间冲突。",
			},
			{
				role:   "pragmatist",
				title:  "现实可行与节奏",
				accent: "cobalt",
				focus:  "你代表【" + owner + "】生活域的「现实可行与节奏」席位。结合当前日程、预算、精力与常住环境，给出轻松可执行、不折腾的现实安排。",
			},
			{
				role:   "devil_advocate",
				title:  "长期无悔视角",
				accent: "amber",
				focus:  "你代表【" + owner + "】生活域的「长期无悔视角」席位。跳出眼前琐碎，检视半年或三年后回看是否会后悔，提醒被忽视的陪伴机会、健康隐患或隐性消耗。",
			},
		}
	case "custom":
		return []seatSpec{
			{
				role:   "guardian",
				title:  "核心原则",
				accent: "orange",
				focus:  "你代表【" + owner + "】的「核心原则」席位。严格对照本域沉淀的红线、边界与历史先例，防止关键假设被突破。",
			},
			{
				role:   "pragmatist",
				title:  "务实路径",
				accent: "cobalt",
				focus:  "你代表【" + owner + "】的「务实路径」席位。在守住核心原则前提下，找出成本可控、可验证的最小可行推进路径。",
			},
			{
				role:   "devil_advocate",
				title:  "盲区检验",
				accent: "amber",
				focus:  "你代表【" + owner + "】的「盲区检验」席位。专门质疑隐含前提、二阶副作用、时间冲突与最容易忽略的执行风险。",
			},
		}
	default: // work
		return []seatSpec{
			{
				role:   "guardian",
				title:  "底线守护",
				accent: "orange",
				focus:  "你代表【" + owner + "】工作域的「底线守护」席位。严查红线原则（redline）、职责边界（boundary）、合规安全风险与历史经验，不做模糊让步。",
			},
			{
				role:   "pragmatist",
				title:  "务实推进",
				accent: "cobalt",
				focus:  "你代表【" + owner + "】工作域的「务实推进」席位。立足项目目标、关键干系人和时间窗口，在不碰红线的前提下找出最小可行或分期推进方案。",
			},
			{
				role:   "devil_advocate",
				title:  "反方压力测试",
				accent: "amber",
				focus:  "你代表【" + owner + "】工作域的「反方压力测试」席位。专门质疑当前方案的隐含假设、承诺漂移风险、二阶副作用、责任推诿空间和最容易忽视的盲区。",
			},
		}
	}
}

func runLLMCouncil(
	ctx context.Context,
	client *http.Client,
	llmCfg aiprovider.ResolvedModel,
	domain, owner string,
	id Identity,
	capsule MindCapsuleResponse,
	prompt string,
	extraContext string,
	scheduleHints []CrossRealmScheduleHint,
	preFlightCtx string,
) ([]CouncilSeatOpinion, CouncilMatrix, bool) {
	specs := councilSeatSpecsForDomain(domain, owner)

	userContent := "待议题：" + prompt
	if extraContext != "" {
		userContent += "\n\n" + extraContext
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
				{Role: "user", Content: userContent},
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
	localSeats, localMatrix := buildLocalCouncil(domain, owner, id, capsule, prompt, scheduleHints, preFlightCtx)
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

	// Synthesizer call: converge 3 seats into structured decision synthesis
	var debateSummary strings.Builder
	for _, s := range seats {
		debateSummary.WriteString(fmt.Sprintf("【%s｜%s】\n", s.Title, s.Stance))
		for _, pt := range s.Points {
			debateSummary.WriteString("- " + pt + "\n")
		}
	}
	scriptHint := "2句话可直接发出的克制沟通口径"
	switch domain {
	case "invest":
		scriptHint = "1-2句写给自己的交易纪律备忘（明确仓位、触发条件与证伪退出线）"
	case "life":
		scriptHint = "1-2句自然温和的沟通或自我安排话术（像和家人朋友说话，零职场腔）"
	}
	synthSys := fmt.Sprintf("你是【%s】的决策综合助手。综合三方视角，按【%s】的表达风格（%s）收敛出一份清晰的决策建议。\n"+
		"必须仅输出严格 JSON 对象，格式："+
		`{"verdict":"一句话结论","alignment_score":92,"checklist":["执行要点1","执行要点2","执行要点3"],"ready_script":"`+scriptHint+`","recommended_review_days":14,"key_risks":["核心风险"]}`,
		owner, owner, fallbackString(id.VoiceStyle, "结论先行、边界清晰、务实克制"))
	synthUser := "议题：" + prompt + "\n\n三方辩论记录：\n" + debateSummary.String()
	if extraContext != "" {
		synthUser += "\n补充背景：\n" + extraContext
	}
	callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	res, err := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(700, []llmcompat.ChatMessage{
		{Role: "system", Content: synthSys},
		{Role: "user", Content: synthUser},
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

func buildLocalCouncil(
	domain, owner string,
	id Identity,
	capsule MindCapsuleResponse,
	prompt string,
	scheduleHints []CrossRealmScheduleHint,
	preFlightCtx string,
) ([]CouncilSeatOpinion, CouncilMatrix) {
	specs := councilSeatSpecsForDomain(domain, owner)

	var redlines, heuristics []Principle
	for _, p := range capsule.Principles {
		if p.Category == "redline" || p.Category == "boundary" {
			redlines = append(redlines, p)
		} else {
			heuristics = append(heuristics, p)
		}
	}

	var peopleNames, itemNames []string
	for _, e := range capsule.Entities {
		if e.IsSelf {
			continue
		}
		if e.Kind == "person" && len(peopleNames) < 3 {
			peopleNames = append(peopleNames, e.Name)
		} else if len(itemNames) < 3 {
			itemNames = append(itemNames, e.Name)
		}
	}

	scheduleNote := ""
	if len(scheduleHints) > 0 {
		h := scheduleHints[0]
		scheduleNote = fmt.Sprintf("跨域日程提示：近期「%s」（%s）已占位，请提前避开时间冲突。", h.Title, fallbackString(h.DateLabel, h.RealmName))
	}

	switch domain {
	case "invest":
		return buildLocalInvestCouncil(specs, redlines, heuristics, itemNames, capsule, scheduleNote)
	case "life":
		return buildLocalLifeCouncil(specs, redlines, heuristics, peopleNames, itemNames, capsule, scheduleNote)
	case "custom":
		return buildLocalCustomCouncil(specs, redlines, heuristics, peopleNames, itemNames, capsule, scheduleNote, preFlightCtx)
	default:
		return buildLocalWorkCouncil(specs, redlines, heuristics, peopleNames, itemNames, capsule, scheduleNote, preFlightCtx)
	}
}

func buildLocalInvestCouncil(
	specs []seatSpec,
	redlines, heuristics []Principle,
	assetNames []string,
	capsule MindCapsuleResponse,
	scheduleNote string,
) ([]CouncilSeatOpinion, CouncilMatrix) {
	gPoints := make([]string, 0, 3)
	gCited := make([]string, 0, 2)
	gStance, gRisk := "严守风控", 70
	if len(redlines) > 0 {
		gStance, gRisk = "触发风控线", 82
		gPoints = append(gPoints, fmt.Sprintf("1. 风控红线「%s」：%s", redlines[0].Title, trimRunes(redlines[0].Statement, 68)))
		gCited = append(gCited, redlines[0].Title)
	} else {
		gPoints = append(gPoints, "1. 仓位与止损校验：单笔风险敞口须控制在既定上限内，严禁在无止损预案下重仓博弈。")
	}
	if len(capsule.Memories) > 0 {
		gPoints = append(gPoints, fmt.Sprintf("2. 历史复盘对照：「%s」提示高波动阶段应先保本金与流动性。", trimRunes(capsule.Memories[0].Title, 32)))
	}

	pPoints := make([]string, 0, 3)
	pCited := make([]string, 0, 2)
	if len(assetNames) > 0 {
		pPoints = append(pPoints, fmt.Sprintf("1. 赔率与分批节奏：围绕「%s」拆清胜率与盈亏比，优先小仓试探或回踩确认后再分批执行。", trimRunes(strings.Join(assetNames, " / "), 36)))
	} else {
		pPoints = append(pPoints, "1. 赔率评估：仅在赔率显著有利且安全边际清晰时分批参与，避免情绪化一把梭哈。")
	}
	if len(heuristics) > 0 {
		pPoints = append(pPoints, fmt.Sprintf("2. 策略原则「%s」：%s", heuristics[0].Title, trimRunes(heuristics[0].Statement, 68)))
		pCited = append(pCited, heuristics[0].Title)
	} else {
		pPoints = append(pPoints, "2. 执行纪律：先写明入场条件、加减仓阶梯和明确退出触发点，再进入观察清单。")
	}

	dPoints := []string{
		"1. 证伪条件检验：如果核心基本面或趋势假设在未来 1~2 周内被证伪，是否能毫不犹豫按纪律退出？",
		"2. 情绪与噪音陷阱：区分真正的结构性机会与盘中短期波动，谨防确认偏误放大仓位。",
	}
	if scheduleNote != "" {
		dPoints = append(dPoints, "3. "+scheduleNote)
	}

	seats := []CouncilSeatOpinion{
		{Role: specs[0].role, Title: specs[0].title, Stance: gStance, Accent: specs[0].accent, Points: gPoints, CitedPrinciples: gCited, CitedEntities: assetNames, RiskScore: gRisk},
		{Role: specs[1].role, Title: specs[1].title, Stance: "分批克制", Accent: specs[1].accent, Points: pPoints, CitedPrinciples: pCited, CitedEntities: assetNames, RiskScore: 44},
		{Role: specs[2].role, Title: specs[2].title, Stance: "先设证伪线", Accent: specs[2].accent, Points: dPoints, CitedEntities: assetNames, RiskScore: 76},
	}

	anchor := "单票仓位与止损红线"
	if len(redlines) > 0 {
		anchor = redlines[0].Title
	}
	alignment := 88
	if len(capsule.Principles) >= 3 {
		alignment = 93
	}
	matrix := CouncilMatrix{
		Verdict:        fmt.Sprintf("纪律优先、分批验证：严守「%s」，先定止损与证伪条件再决定仓位", trimRunes(anchor, 24)),
		AlignmentScore: alignment,
		Checklist: []string{
			fmt.Sprintf("核对「%s」与当前总仓位占比上限", trimRunes(anchor, 22)),
			"写下明确证伪条件与止损/止盈触发位",
			"录入投资决策日志并设定 7~14 天复盘回访（不自动触发实盘交易）",
		},
		ReadyScript:           fmt.Sprintf("本次决策纪律备忘：严守「%s」，仅按既定节奏小步试探；若关键假设被证伪或触及止损线，无条件执行减仓退出，7 天后复盘验证。", trimRunes(anchor, 22)),
		RecommendedReviewDays: 7,
		KeyRisks: []string{
			"短期盘面波动诱发追涨或扛单",
			"隐含逻辑证伪后未及时执行止损",
		},
	}
	return seats, matrix
}

func buildLocalLifeCouncil(
	specs []seatSpec,
	redlines, heuristics []Principle,
	peopleNames, itemNames []string,
	capsule MindCapsuleResponse,
	scheduleNote string,
) ([]CouncilSeatOpinion, CouncilMatrix) {
	gPoints := make([]string, 0, 3)
	gCited := make([]string, 0, 2)
	gStance, gRisk := "守护节奏", 52
	if len(redlines) > 0 {
		gStance, gRisk = "先护底线", 68
		gPoints = append(gPoints, fmt.Sprintf("1. 个人边界「%s」：%s", redlines[0].Title, trimRunes(redlines[0].Statement, 68)))
		gCited = append(gCited, redlines[0].Title)
	} else {
		gPoints = append(gPoints, "1. 精力与健康检查：确认这件事不会透支休息、健康或让重要家人感到被忽略。")
	}
	if scheduleNote != "" {
		gPoints = append(gPoints, "2. "+scheduleNote)
	} else if len(capsule.Memories) > 0 {
		gPoints = append(gPoints, fmt.Sprintf("2. 个人记录参考：「%s」可作为本次安排的贴合背景。", trimRunes(capsule.Memories[0].Title, 30)))
	}

	pPoints := make([]string, 0, 3)
	pCited := make([]string, 0, 2)
	if len(peopleNames) > 0 {
		pPoints = append(pPoints, fmt.Sprintf("1. 轻快落地：提前和 %s 沟通好时间与预期，选一个大家都轻松舒服的方案。", trimRunes(strings.Join(peopleNames, " / "), 28)))
	} else {
		pPoints = append(pPoints, "1. 现实节奏：把复杂计划拆成省心、可灵活微调的轻量版本，留足休息余量。")
	}
	if len(heuristics) > 0 {
		pPoints = append(pPoints, fmt.Sprintf("2. 生活偏好「%s」：%s", heuristics[0].Title, trimRunes(heuristics[0].Statement, 68)))
		pCited = append(pCited, heuristics[0].Title)
	} else {
		pPoints = append(pPoints, "2. 弹性备选：准备一个轻松的备选方案，天气、体力或工作临时变动也能从容切换。")
	}

	dPoints := []string{
		"1. 长期无悔视角：把时间拉长到半年后回看，这件事带来的是长久的开心与连接，还是一时的消耗？",
		"2. 隐性精力账：确认没有同时塞进太多安排，把真正重要的陪伴和休息留白出来。",
	}

	seats := []CouncilSeatOpinion{
		{Role: specs[0].role, Title: specs[0].title, Stance: gStance, Accent: specs[0].accent, Points: gPoints, CitedPrinciples: gCited, CitedEntities: peopleNames, RiskScore: gRisk},
		{Role: specs[1].role, Title: specs[1].title, Stance: "轻松可行", Accent: specs[1].accent, Points: pPoints, CitedPrinciples: pCited, CitedEntities: itemNames, RiskScore: 34},
		{Role: specs[2].role, Title: specs[2].title, Stance: "着眼长远", Accent: specs[2].accent, Points: dPoints, CitedEntities: peopleNames, RiskScore: 48},
	}

	checklist := []string{
		"先核对未来两周的工作与个人日程，确认无时间撞车",
		"优先照顾精力与家人感受，选择不折腾、可灵活调整的方案",
	}
	if scheduleNote != "" {
		checklist[0] = "先处理跨域时间冲突：" + trimRunes(scheduleNote, 38)
	}
	if len(peopleNames) > 0 {
		checklist = append(checklist, fmt.Sprintf("提前和 %s 轻松通个气，把时间定下来", peopleNames[0]))
	} else {
		checklist = append(checklist, "敲定后记入生活日程，给自己留一点机动留白")
	}

	readyScript := "我看了下这周的时间和精力，咱们按更轻松舒服的节奏来安排吧；先定个大概时间，有变动随时微调，不用太赶。"
	if len(peopleNames) > 0 {
		readyScript = fmt.Sprintf("%s，我看了下最近的时间安排，咱们选个大家都轻松的时段来弄这事吧，不用赶，有变化随时商量微调。", peopleNames[0])
	}
	alignment := 88
	if len(capsule.Principles) >= 2 {
		alignment = 92
	}
	matrix := CouncilMatrix{
		Verdict:               "以身心舒适与陪伴质量为先，避开时间冲突，选最省心且以后不留遗憾的节奏",
		AlignmentScore:        alignment,
		Checklist:             checklist,
		ReadyScript:           readyScript,
		RecommendedReviewDays: 14,
		KeyRisks: []string{
			"日程塞得太满导致疲惫或与工作安排撞车",
			"为了迁就一时方便而牺牲长期更在乎的陪伴与健康",
		},
	}
	return seats, matrix
}

func buildLocalCustomCouncil(
	specs []seatSpec,
	redlines, heuristics []Principle,
	peopleNames, itemNames []string,
	capsule MindCapsuleResponse,
	scheduleNote string,
	preFlightCtx string,
) ([]CouncilSeatOpinion, CouncilMatrix) {
	gPoints := []string{"1. 原则核查：优先确保核心边界与既定目标不被偏离。"}
	gCited := []string{}
	if len(redlines) > 0 {
		gPoints[0] = fmt.Sprintf("1. 关键约束「%s」：%s", redlines[0].Title, trimRunes(redlines[0].Statement, 68))
		gCited = append(gCited, redlines[0].Title)
	}
	if preFlightCtx != "" {
		gPoints = append(gPoints, "2. 待审背景已纳入核查，先确认边界再拍板。")
	}

	pPoints := []string{"1. 务实路径：拆分可先小步试行的动作与必须把关的关键节点。"}
	pCited := []string{}
	if len(heuristics) > 0 {
		pPoints = append(pPoints, fmt.Sprintf("2. 参考原则「%s」：%s", heuristics[0].Title, trimRunes(heuristics[0].Statement, 68)))
		pCited = append(pCited, heuristics[0].Title)
	}

	dPoints := []string{
		"1. 隐含假设检查：先列出最可能出错的 1~2 个前提，提前准备回退方案。",
		"2. 资源与时间校验：确认投入产出比和复盘检查点。",
	}
	if scheduleNote != "" {
		dPoints = append(dPoints, "3. "+scheduleNote)
	}

	seats := []CouncilSeatOpinion{
		{Role: specs[0].role, Title: specs[0].title, Stance: "守住原则", Accent: specs[0].accent, Points: gPoints, CitedPrinciples: gCited, CitedEntities: itemNames, RiskScore: 62},
		{Role: specs[1].role, Title: specs[1].title, Stance: "小步推进", Accent: specs[1].accent, Points: pPoints, CitedPrinciples: pCited, CitedEntities: peopleNames, RiskScore: 40},
		{Role: specs[2].role, Title: specs[2].title, Stance: "盲区复核", Accent: specs[2].accent, Points: dPoints, CitedEntities: itemNames, RiskScore: 66},
	}

	matrix := CouncilMatrix{
		Verdict:        "守住核心原则，以最小可行步骤验证，并设 14 天复盘节点",
		AlignmentScore: 89,
		Checklist: []string{
			"确认核心约束边界与可接受成本",
			"先执行最小验证闭环，收集真实反馈",
			"14 天后回访结果并迭代原则",
		},
		ReadyScript:           "这件事我们先按最小可行方案试跑一轮，核心边界先对齐清楚，两周后看实际效果再决定是否扩大投入。",
		RecommendedReviewDays: 14,
		KeyRisks:              []string{"隐含前提未验证导致返工", "时间精力分散"},
	}
	return seats, matrix
}

func buildLocalWorkCouncil(
	specs []seatSpec,
	redlines, heuristics []Principle,
	peopleNames, projectNames []string,
	capsule MindCapsuleResponse,
	scheduleNote string,
	preFlightCtx string,
) ([]CouncilSeatOpinion, CouncilMatrix) {
	// Seat 1: Guardian (底线守护)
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
	if preFlightCtx != "" {
		gPoints = append(gPoints, fmt.Sprintf("%d. 已关联待审事项背景，须按红线前置核验后再放行。", len(gPoints)+1))
	} else if len(capsule.Memories) > 0 {
		gPoints = append(gPoints, fmt.Sprintf("%d. 历史先例参照：「%s」提示此类决策须前置书面边界。", len(gPoints)+1, trimRunes(capsule.Memories[0].Title, 32)))
	}

	// Seat 2: Pragmatist (务实推进)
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
	if scheduleNote != "" {
		pPoints = append(pPoints, "3. "+scheduleNote)
	}

	// Seat 3: Devil's Advocate (反方压力测试)
	dPoints := []string{
		"1. 承诺漂移风险：口头约定「先推进、后补齐」在高压排期下大概率演变为无限期拖延，必须绑定硬截止日与书面留痕。",
		"2. 责任边界盲区：若未明确谁签字、谁验收、超期如何回退，后续返工成本将倒灌到我方团队。",
	}
	if len(capsule.Memories) > 1 {
		dPoints = append(dPoints, fmt.Sprintf("3. 关联预警：参考近期「%s」，需防跨项目依赖连锁延迟。", trimRunes(capsule.Memories[1].Title, 30)))
	}

	seats := []CouncilSeatOpinion{
		{
			Role:            specs[0].role,
			Title:           specs[0].title,
			Stance:          gStance,
			Accent:          specs[0].accent,
			Points:          gPoints,
			CitedPrinciples: gCitedP,
			CitedEntities:   projectNames,
			RiskScore:       gRisk,
		},
		{
			Role:            specs[1].role,
			Title:           specs[1].title,
			Stance:          "有条件推进",
			Accent:          specs[1].accent,
			Points:          pPoints,
			CitedPrinciples: pCitedP,
			CitedEntities:   peopleNames,
			RiskScore:       42,
		},
		{
			Role:            specs[2].role,
			Title:           specs[2].title,
			Stance:          "风险警示",
			Accent:          specs[2].accent,
			Points:          dPoints,
			CitedEntities:   projectNames,
			RiskScore:       74,
		},
	}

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
