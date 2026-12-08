package noosphere

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

func (r *Repository) loadWarRoomMissionsUnlocked(ctx context.Context) []WarRoomMission {
	var list []WarRoomMission
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefWarRoomMissions, &list)
	}
	if list == nil {
		list = []WarRoomMission{}
	}
	return list
}

func (r *Repository) saveWarRoomMissionsUnlocked(ctx context.Context, list []WarRoomMission) error {
	if len(list) > maxWarRoomMissions {
		list = list[:maxWarRoomMissions]
	}
	if r.store == nil {
		return nil
	}
	return r.writeJSON(ctx, PrefWarRoomMissions, list)
}

// ListWarRoomMissions returns persisted Executive War Room missions (newest first).
func (r *Repository) ListWarRoomMissions(ctx context.Context, realmRef string, limit int) ([]WarRoomMission, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > maxWarRoomMissions {
		limit = 16
	}
	realmID := ""
	if strings.TrimSpace(realmRef) != "" {
		realmID = r.ResolveRealmID(ctx, realmRef)
	}
	r.mu.Lock()
	all := r.loadWarRoomMissionsUnlocked(ctx)
	r.mu.Unlock()

	out := make([]WarRoomMission, 0, minInt(limit, len(all)))
	for _, m := range all {
		if realmID != "" && m.RealmID != "" && m.RealmID != realmID {
			continue
		}
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// LaunchWarRoomMission executes Engine 3: Executive War Room Parallel DAG Orchestrator.
// It fans out parallel intelligence tracks (Graph-RAG Memory/Entity Recon, Domino Blast-Radius + Open-Loop
// Risk Audit, optional live Background Agent Delegation) and converges them into a 1-page Executive Brief
// plus a 15-second Spoken Summary ready for Avatar TTS or IM Bridge delivery.
func (r *Repository) LaunchWarRoomMission(
	ctx context.Context,
	req LaunchWarRoomRequest,
	delegator WarRoomDelegator,
	imSender IMBridgeSender,
) (WarRoomMission, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return WarRoomMission{}, err
	}
	objective := strings.TrimSpace(req.Objective)
	if objective == "" {
		return WarRoomMission{}, fmt.Errorf("%w: objective is required", ErrInvalidInput)
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	nowRFC := r.nowRFC3339()

	// Parallel fan-out: Track 1 (Graph-RAG), Track 2 (OpenLoops), Track 3 (Optional Live Agent Delegate)
	var (
		ragResp    GraphRAGResponse
		ragErr     error
		loopsResp  OpenLoopsResponse
		dominoResp DominoResponse
		hasDomino  bool
		delSessKey string
		delAgentID string
		delErr     error
		wg         sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		ragResp, ragErr = r.HybridSearch(ctx, GraphRAGRequest{
			RealmID: realmID,
			Query:   objective,
			MaxHops: 2,
			Limit:   8,
		})
	}()
	go func() {
		defer wg.Done()
		loopsResp, _ = r.ComputeOpenLoops(ctx, realmID)
	}()

	if req.AutoDispatch && delegator != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			prompt := fmt.Sprintf("【星序识海 · 专题研判】\n研判议题：%s\n请快速核查当前工作区代码、文档或流水线证据，输出 3 条关键事实发现与 1 条可执行方案。", objective)
			delSessKey, delAgentID, delErr = delegator(ctx, "专题研判 · "+trimRunes(objective, 28), prompt, realmID)
		}()
	}
	wg.Wait()

	// Run Domino Simulation anchored on the strongest matched Star Map entity
	var anchorEntity *Entity
	for i := range ragResp.Entities {
		if !ragResp.Entities[i].Entity.IsSelf {
			cp := ragResp.Entities[i].Entity
			anchorEntity = &cp
			break
		}
	}
	if anchorEntity != nil {
		if dResp, err := r.SimulateDomino(ctx, DominoRequest{
			EntityID: anchorEntity.ID,
			Scenario: objective,
			RealmID:  realmID,
			MaxHops:  3,
		}); err == nil {
			dominoResp = dResp
			hasDomino = true
		}
	}

	// Collect matched entities, redlines, risks, and moves
	matchedEntityNames := make([]string, 0, len(ragResp.Entities))
	for _, h := range ragResp.Entities {
		matchedEntityNames = append(matchedEntityNames, h.Entity.Name)
		if len(matchedEntityNames) >= 6 {
			break
		}
	}

	redlineSet := map[string]struct{}{}
	redlines := make([]string, 0, 4)
	addRedline := func(title string) {
		t := strings.TrimSpace(title)
		if t == "" {
			return
		}
		if _, ok := redlineSet[t]; ok {
			return
		}
		redlineSet[t] = struct{}{}
		redlines = append(redlines, t)
	}
	for _, p := range ragResp.Principles {
		if p.Category == "redline" {
			addRedline(p.Title)
		}
	}
	if hasDomino {
		for _, rl := range dominoResp.TriggeredRedlines {
			addRedline(rl)
		}
	}
	for _, rl := range r.matchRedlineTitles(ctx, realmID, objective) {
		addRedline(rl)
	}

	// Build tracks list
	tracks := make([]WarRoomTrack, 0, 4)
	t1Summary := ragResp.Summary
	t1Status := "completed"
	if ragErr != nil {
		t1Status = "failed"
		t1Summary = "图谱检索异常：" + ragErr.Error()
	} else if len(matchedEntityNames) > 0 {
		t1Summary = fmt.Sprintf("定位 %d 个关联节点（%s）、%d 条记忆与 %d 条历史决策。",
			len(ragResp.Entities), strings.Join(matchedEntityNames[:minInt(4, len(matchedEntityNames))], "、"),
			len(ragResp.Memories), len(ragResp.Decisions))
	}
	tracks = append(tracks, WarRoomTrack{
		ID:          randomID("trk"),
		Role:        "graphrag",
		Title:       "步骤 1 · 图谱与历史记录检索",
		Status:      t1Status,
		Summary:     t1Summary,
		StartedAt:   nowRFC,
		CompletedAt: r.nowRFC3339(),
	})

	// Count relevant open loops
	relatedLoops := make([]OpenLoop, 0, 4)
	objTokens := tokenizeHybrid(objective)
	for _, lp := range append(append([]OpenLoop(nil), loopsResp.OwedToMe...), loopsResp.MyCommitments...) {
		if scoreTextHybrid(lp.Title+" "+lp.Counterparty+" "+lp.EntityName, "", objTokens) >= 1.2 {
			relatedLoops = append(relatedLoops, lp)
		}
	}

	t2Summary := fmt.Sprintf("未发现明显连锁影响；关联 %d 项待跟进承诺。", len(relatedLoops))
	if hasDomino {
		t2Summary = fmt.Sprintf("以「%s」为起点推演波及 %d 个关联节点，命中 %d 条红线，关联 %d 项待跟进承诺。",
			dominoResp.SourceEntityName, dominoResp.BlastRadiusCount, len(redlines), len(relatedLoops))
	}
	tracks = append(tracks, WarRoomTrack{
		ID:          randomID("trk"),
		Role:        "risk_domino",
		Title:       "步骤 2 · 影响范围与红线核查",
		Status:      "completed",
		Summary:     t2Summary,
		StartedAt:   nowRFC,
		CompletedAt: r.nowRFC3339(),
	})

	if req.AutoDispatch {
		tr := WarRoomTrack{
			ID:        randomID("trk"),
			Role:      "agent_delegate",
			Title:     "步骤 3 · 后台 Agent 核查",
			StartedAt: nowRFC,
		}
		if delegator == nil {
			tr.Status = "completed"
			tr.Summary = "未配置后台委派执行体，已仅基于本地识海数据完成推演。"
			tr.CompletedAt = r.nowRFC3339()
		} else if delErr != nil {
			tr.Status = "failed"
			tr.Summary = "后台执行体派发失败：" + delErr.Error()
			tr.CompletedAt = r.nowRFC3339()
		} else {
			tr.Status = "running"
			tr.SessionKey = delSessKey
			tr.AgentID = delAgentID
			tr.Summary = fmt.Sprintf("已并行派发执行体 %s（会话 %s）同步深挖证据。", delAgentID, delSessKey)
		}
		tracks = append(tracks, tr)
	}

	// Build KeyRisks & RecommendedMoves
	keyRisks := make([]string, 0, 4)
	for _, rl := range redlines {
		keyRisks = append(keyRisks, fmt.Sprintf("红线护栏：《%s》不可退让", rl))
	}
	if hasDomino && dominoResp.BlastRadiusCount > 0 {
		keyRisks = append(keyRisks, fmt.Sprintf("连锁波及：「%s」变动将向 %d 个关联节点传导（需提前同步：%s）",
			dominoResp.SourceEntityName, dominoResp.BlastRadiusCount,
			fallbackString(strings.Join(dominoResp.NotifyPeople[:minInt(3, len(dominoResp.NotifyPeople))], "、"), "核心干系人")))
	}
	if len(relatedLoops) > 0 {
		keyRisks = append(keyRisks, fmt.Sprintf("未闭环债务：存在 %d 项关联承诺未结清（首要：%s · %s）",
			len(relatedLoops), relatedLoops[0].Title, relatedLoops[0].StatusLabel))
	}
	if len(keyRisks) == 0 {
		keyRisks = append(keyRisks, "暂无显性红线阻断，重点防范范围蔓延与口头承诺遗漏。")
	}

	moves := make([]string, 0, 4)
	if hasDomino && len(dominoResp.MitigationPlaybook) > 0 {
		moves = append(moves, dominoResp.MitigationPlaybook...)
	} else {
		moves = append(moves,
			fmt.Sprintf("先定范围与验收标准：围绕「%s」拆出 48 小时最小可验证闭环，不接受纯口头推进。", trimRunes(objective, 36)),
			"明确唯一责任人与交付时间点，同步录入识海决策日志并设置 7 天回访校准。",
		)
	}
	if len(relatedLoops) > 0 {
		moves = append(moves, fmt.Sprintf("先清历史账：在推进新动作前，要求「%s」对「%s」给出明确交付日。",
			fallbackString(relatedLoops[0].Counterparty, "责任方"), relatedLoops[0].Title))
	}

	// Draft ready-to-use opening script via Engine 5 Ghostwriter
	targetID := ""
	targetName := ""
	if anchorEntity != nil {
		targetID = anchorEntity.ID
		targetName = anchorEntity.Name
	}
	gw, _ := r.DraftGhostwrite(ctx, nil, GhostwriteRequest{
		RealmID:        realmID,
		TargetEntityID: targetID,
		TargetName:     targetName,
		Intent:         objective,
		Channel:        "meeting",
	}, nil)
	openingScript := ""
	if len(gw.Variants) > 0 {
		openingScript = gw.Variants[0].Content
	}

	// Build 1-page Executive Brief + 15-second Spoken Summary
	briefLines := []string{
		fmt.Sprintf("【研判议题】%s", objective),
		fmt.Sprintf("【背景概览】%s", t1Summary),
	}
	if len(keyRisks) > 0 {
		briefLines = append(briefLines, "【核心风险】"+strings.Join(keyRisks[:minInt(3, len(keyRisks))], "；"))
	}
	if len(moves) > 0 {
		briefLines = append(briefLines, "【推进步骤】"+strings.Join(moves[:minInt(3, len(moves))], " → "))
	}
	execBrief := strings.Join(briefLines, "\n")

	spoken := fmt.Sprintf("专题研判已完成，关于「%s」定位到 %d 个关联节点与 %d 条红线风险。建议先执行：%s",
		trimRunes(objective, 24), len(matchedEntityNames), len(redlines), moves[0])

	tracks = append(tracks, WarRoomTrack{
		ID:          randomID("trk"),
		Role:        "executive_synthesis",
		Title:       "步骤 4 · 摘要与建议汇总",
		Status:      "completed",
		Summary:     fmt.Sprintf("已汇总 %d 条风险与 %d 条推进建议，并生成建议口径。", len(keyRisks), len(moves)),
		StartedAt:   nowRFC,
		CompletedAt: r.nowRFC3339(),
	})

	mission := WarRoomMission{
		ID:                randomID("war"),
		RealmID:           realmID,
		Objective:         objective,
		Status:            "synthesized",
		Tracks:            tracks,
		ExecutiveBrief:    execBrief,
		SpokenSummary:     spoken,
		OpeningScript:     openingScript,
		KeyRisks:          keyRisks,
		RecommendedMoves:  moves,
		MatchedEntities:   matchedEntityNames,
		TriggeredRedlines: redlines,
		CreatedAt:         nowRFC,
		UpdatedAt:         r.nowRFC3339(),
	}

	r.mu.Lock()
	existing := r.loadWarRoomMissionsUnlocked(ctx)
	existing = append([]WarRoomMission{mission}, existing...)
	_ = r.saveWarRoomMissionsUnlocked(ctx, existing)
	r.mu.Unlock()

	if req.PushIM && imSender != nil {
		imMsg := fmt.Sprintf("【星序识海 · 专题研判摘要】\n%s\n\n建议口径：\n%s", execBrief, openingScript)
		_, _ = imSender(ctx, "", imMsg)
	}

	return mission, nil
}
