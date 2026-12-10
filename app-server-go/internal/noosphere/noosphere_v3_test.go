package noosphere

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

func openTestV3Repo(t *testing.T, now time.Time) (*store.Store, *Repository, *Handler) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "noosphere_v3.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	nowFn := func() time.Time { return now }
	h := NewHandler(Options{
		Store: st,
		Now:   nowFn,
	})
	repo := h.Repository()
	ctx := context.Background()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_, _ = repo.SaveIdentity(ctx, Identity{
		OwnerName:  "郭路伟",
		VoiceStyle: "结论先行、边界清晰",
	})
	return st, repo, h
}

func TestV3OpenLoopsAndGravityAlerts(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 0, 0, 0, time.Local)
	st, repo, _ := openTestV3Repo(t, now)
	ctx := context.Background()

	entPerson, err := repo.UpsertEntity(ctx, Entity{
		RealmID:    "realm_work",
		Kind:       "person",
		Name:       "王歆越",
		Summary:    "专线网络对接人",
		Importance: 4,
		Status:     "active",
	})
	if err != nil {
		t.Fatalf("upsert person: %v", err)
	}
	entBlocked, err := repo.UpsertEntity(ctx, Entity{
		RealmID:    "realm_work",
		Kind:       "project",
		Name:       "可信数据空间",
		Summary:    "金融试点待确认安全边界",
		Importance: 5,
		Status:     "blocked",
	})
	if err != nil {
		t.Fatalf("upsert blocked entity: %v", err)
	}

	// Add overdue external deliverable owed to owner + owner's own upcoming todo
	todoOwed, err := settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:     "双专线排期确认",
		Owner:    "王歆越",
		DueDate:  "2026-12-04",
		Priority: "high",
	})
	if err != nil {
		t.Fatalf("create owed todo: %v", err)
	}
	_, err = settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:     "数管系统停报复核",
		Owner:    "郭路伟",
		DueDate:  "2026-12-08",
		Priority: "medium",
	})
	if err != nil {
		t.Fatalf("create own todo: %v", err)
	}

	res, err := repo.ComputeOpenLoops(ctx, "realm_work")
	if err != nil {
		t.Fatalf("ComputeOpenLoops: %v", err)
	}
	if len(res.OwedToMe) != 1 || res.OwedToMe[0].OverdueDays != 3 {
		t.Fatalf("expected 1 owed loop overdue by 3d, got %+v", res.OwedToMe)
	}
	if len(res.MyCommitments) != 1 || res.MyCommitments[0].StatusLabel != "明日到期" {
		t.Fatalf("expected 1 my_commitments due tomorrow, got %+v", res.MyCommitments)
	}
	if len(res.StalledLoops) < 1 || res.StalledLoops[0].EntityID != entBlocked.ID {
		t.Fatalf("expected blocked entity in stalled_loops, got %+v", res.StalledLoops)
	}
	alert, ok := res.EntityAlerts[entPerson.ID]
	if !ok || alert.Severity != "overdue" {
		t.Fatalf("expected overdue entity gravity alert for person, got %+v", res.EntityAlerts)
	}

	// Draft polite owner nudge
	nudgeRes, err := repo.ResolveOpenLoop(ctx, nil, ResolveOpenLoopRequest{
		LoopID:  "todo:" + todoOwed.ID,
		RealmID: "realm_work",
		Action:  "draft_nudge",
	})
	if err != nil || !strings.Contains(nudgeRes.DraftNudge, "王歆越") {
		t.Fatalf("expected nudge draft mentioning 王歆越, got err=%v res=%+v", err, nudgeRes)
	}

	// Close loop and confirm source todo updates & disappears from radar
	closeRes, err := repo.ResolveOpenLoop(ctx, nil, ResolveOpenLoopRequest{
		LoopID:  "todo:" + todoOwed.ID,
		RealmID: "realm_work",
		Action:  "close",
	})
	if err != nil || !closeRes.Closed {
		t.Fatalf("close loop failed: err=%v res=%+v", err, closeRes)
	}
	after, _ := repo.ComputeOpenLoops(ctx, "realm_work")
	if len(after.OwedToMe) != 0 {
		t.Fatalf("expected closed loop removed from owed_to_me, got %+v", after.OwedToMe)
	}
}

func TestV3SensoryEventBusAndPreFlightPacks(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 0, 0, 0, time.Local)
	_, repo, h := openTestV3Repo(t, now)
	ctx := context.Background()

	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "核心数据严禁外发",
		Statement:  "生产核心数据严禁通过外部云盘或未脱敏外部接口外发",
		Confidence: 0.95,
		Active:     true,
	})

	notified := 0
	h.SetOnProactiveNotice(func(_ context.Context, kind, title, summary, realmID string, pack *PreFlightPack) {
		if kind == "preflight" && pack != nil {
			notified++
		}
	})

	// Mount web_sentinel and gitlab_ci onto realm_work (zero hardcoded sniffing in sensory.go)
	if _, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:     "realm_work",
		ConnectorID: "web_sentinel",
		ResourceID:  "*",
		Enabled:     true,
	}); err != nil {
		t.Fatalf("mount web_sentinel: %v", err)
	}
	if _, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:     "realm_work",
		ConnectorID: "gitlab_ci",
		ResourceID:  "*",
		Enabled:     true,
	}); err != nil {
		t.Fatalf("mount gitlab_ci: %v", err)
	}

	// 1. Web Sentinel OA approval in offline mode (no LLM configured) -> restrained neutral L3 review (NEVER auto-reject)
	oaPack, created := h.HandleSensoryEvent(ctx, &store.Event{
		ID:   "ev-oa-1",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"kind":    "oa_approval",
			"id":      "oa-8899",
			"title":   "外部云盘接口放行申请",
			"summary": "申请临时放行核心数据通过外部云盘接口同步给第三方厂商",
		},
	})
	if !created || oaPack.AutonomyLevel != "L3" || oaPack.RecommendedAction != "review" || oaPack.EvaluationMode != "local" {
		t.Fatalf("expected restrained L3 local review OA preflight pack, got created=%v pack=%+v", created, oaPack)
	}
	if len(oaPack.TriggeredRedlines) != 0 {
		t.Fatalf("expected no fabricated triggered_redlines in offline local mode, got %+v", oaPack.TriggeredRedlines)
	}
	if len(oaPack.MatchedPrinciples) == 0 {
		t.Fatalf("expected related principle surfaced as calm reference in matched_principles, got %+v", oaPack)
	}

	// Duplicate event must dedupe
	_, createdDup := h.HandleSensoryEvent(ctx, &store.Event{
		ID:   "ev-oa-2",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"kind":  "oa_approval",
			"id":    "oa-8899",
			"title": "外部云盘接口放行申请",
		},
	})
	if createdDup {
		t.Fatalf("expected duplicate OA event to be deduped")
	}

	// 2. GitLab CI failure notification -> L2 dispatch_fix
	ciPack, createdCI := h.HandleSensoryEvent(ctx, &store.Event{
		ID:   "ev-ci-1",
		Type: "notification.created",
		Data: map[string]any{
			"source":       "gitlab",
			"id":           "pipe-42",
			"title":        "GitLab CI 构建超时失败",
			"message":      "OpsCore 镜像构建超时",
			"project_name": "OpsCore",
		},
	})
	if !createdCI || ciPack.AutonomyLevel != "L2" || ciPack.RecommendedAction != "dispatch_fix" {
		t.Fatalf("expected L2 dispatch_fix CI pack, got created=%v pack=%+v", createdCI, ciPack)
	}
	if notified != 2 {
		t.Fatalf("expected 2 proactive avatar notices, got %d", notified)
	}

	// 3. Reject OA pack -> persists decision memory & clears pending queue
	acted, err := repo.ActOnPreFlightPack(ctx, oaPack.ID, PreFlightActionRequest{
		Action: "reject",
		Note:   "请走内网专线脱敏方案",
	})
	if err != nil || acted.Status != "rejected" {
		t.Fatalf("act on preflight failed: err=%v pack=%+v", err, acted)
	}
	pending, _ := repo.ListPreFlightPacks(ctx, "realm_work", "pending")
	if len(pending) != 1 || pending[0].ID != ciPack.ID {
		t.Fatalf("expected only CI pack pending after rejecting OA pack, got %+v", pending)
	}
}

func TestV3CouncilDecisionEvolutionAndDreamer(t *testing.T) {
	now := time.Date(2026, 12, 7, 3, 5, 0, 0, time.Local)
	_, repo, h := openTestV3Repo(t, now)
	ctx := context.Background()

	p1, _ := repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "安全审计绝不后置",
		Statement:  "核心系统正式上线前必须完成安全审计与物理隔离验证",
		Confidence: 0.82,
		Active:     true,
	})
	entA, _ := repo.UpsertEntity(ctx, Entity{RealmID: "realm_work", Kind: "project", Name: "可信数据空间", Importance: 5})
	entB, _ := repo.UpsertEntity(ctx, Entity{RealmID: "realm_work", Kind: "system", Name: "数据中台二期", Importance: 4})

	// Seed 2 memories co-mentioning entA and entB without an existing relation -> Dreamer should discover latent relation!
	_, _ = repo.AddMemory(ctx, Memory{
		RealmID: "realm_work", Kind: "event", Title: "可信数据空间对接数据中台二期评审",
		Content: "确定可信数据空间与数据中台二期采用统一脱敏接口。", EntityIDs: []string{entA.ID, entB.ID},
	})
	_, _ = repo.AddMemory(ctx, Memory{
		RealmID: "realm_work", Kind: "decision", Title: "数据中台二期为可信数据空间提供底座",
		Content: "两项目共用鉴权体系。", EntityIDs: []string{entA.ID, entB.ID},
	})

	// 1. Council of Minds deliberation (local deterministic mode)
	run, err := repo.DeliberateCouncil(ctx, nil, CouncilDeliberateRequest{
		RealmID: "realm_work",
		Prompt:  "可信数据空间试点是否接受厂商先上线演示、后补安全审计？",
		Mode:    "local",
	})
	if err != nil {
		t.Fatalf("DeliberateCouncil: %v", err)
	}
	if len(run.Seats) != 3 {
		t.Fatalf("expected 3 council seats, got %d", len(run.Seats))
	}
	if run.Matrix.Verdict == "" || run.Matrix.ReadyScript == "" || len(run.Matrix.Checklist) < 2 {
		t.Fatalf("incomplete council matrix: %+v", run.Matrix)
	}

	// 2. Commit formal Decision & calibrate accurate -> Principle confidence rises 0.82 -> 0.85
	dec, err := repo.CreateDecision(ctx, CreateDecisionRequest{
		RealmID:            "realm_work",
		Title:              "可信空间仅批沙箱演示严锁审计门禁",
		Verdict:            run.Matrix.Verdict,
		ReadyScript:        run.Matrix.ReadyScript,
		LinkedPrincipleIDs: []string{p1.ID},
		LinkedEntityIDs:    []string{entA.ID},
		CouncilRunID:       run.ID,
		ReviewDays:         14,
	})
	if err != nil || dec.MemoryID == "" {
		t.Fatalf("CreateDecision failed: err=%v dec=%+v", err, dec)
	}

	calDec, updatedP, err := repo.CalibrateDecision(ctx, dec.ID, CalibrateDecisionRequest{
		Outcome: "accurate",
		Lesson:  "顺利通过抽检，零安全返工",
	})
	if err != nil || calDec.Outcome != "accurate" || len(updatedP) != 1 || updatedP[0].Confidence != 0.85 {
		t.Fatalf("expected confidence evolution to 0.85, got err=%v updatedP=%+v", err, updatedP)
	}

	stats, err := repo.ComputeDecisionStats(ctx, "realm_work")
	if err != nil || !stats.HasRealCalibration || stats.AccuracyRate != 100 || len(stats.Evolution) == 0 {
		t.Fatalf("unexpected decision calibration stats: err=%v stats=%+v", err, stats)
	}

	// 3. Proactive clock at 03:05 triggers Nightly Dreamer once & discovers latent entA <-> entB relation + warms morning brief
	h.checkProactiveClock(ctx, now)
	runs, _ := repo.ListDreamRuns(ctx, "realm_work", 5)
	if len(runs) != 1 || runs[0].LatentRelationsFound < 1 || !runs[0].BriefingWarmed {
		t.Fatalf("expected scheduled dream run discovering latent relation + warmed briefing, got %+v", runs)
	}
	// Second tick same day must NOT re-trigger Dreamer
	h.checkProactiveClock(ctx, now.Add(5*time.Minute))
	runsAfter, _ := repo.ListDreamRuns(ctx, "realm_work", 5)
	if len(runsAfter) != 1 {
		t.Fatalf("expected dream run deduped within same calendar day, got %d", len(runsAfter))
	}

	// 4. HTTP round-trip smoke check for V3 routes
	reqBody, _ := json.Marshal(GenerateBriefingRequest{RealmID: "realm_work", Kind: "pre_meeting", Topic: "可信空间周例会"})
	httpReq := httptest.NewRequest(http.MethodPost, BasePath+"/briefings/generate", bytes.NewReader(reqBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httpReq)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "会前简报") {
		t.Fatalf("expected 200 pre-meeting briefing, got code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestLegacyBuiltInStandingOrderCopyMigration(t *testing.T) {
	st := openTestStore(t)
	repo := NewRepository(st, nil)
	ctx := context.Background()

	legacy := []StandingOrder{
		{
			ID:             "order_oa_redline_guard",
			RealmID:        "realm_work",
			Name:           "OA 审批红线预审官",
			Description:    "网页哨兵捕获 OA 待审变更时，自动核对本尊红线原则并向微信/钉钉推送预审结论与建议（绝不越权自动通过）。",
			ActionTemplate: "核对安全合规与预算红线，形成拍板建议并推送本尊 IM。",
			Enabled:        false, // user-customized toggle must be preserved
			BuiltIn:        true,
		},
		{
			ID:      "order_weekly_saydo",
			RealmID: "realm_work",
			Name:    "每周知行偏差与进化简报",
			Enabled: true,
			BuiltIn: true,
		},
	}
	if err := repo.writeJSON(ctx, PrefStandingOrders, legacy); err != nil {
		t.Fatalf("seed legacy standing orders: %v", err)
	}

	got, err := repo.ListStandingOrders(ctx, "realm_work")
	if err != nil || len(got) != 2 {
		t.Fatalf("ListStandingOrders failed: err=%v len=%d", err, len(got))
	}
	if got[0].Name != "OA 审批红线预审" || got[0].Enabled != false {
		t.Fatalf("expected migrated name & preserved enabled=false, got %+v", got[0])
	}
	if got[1].Name != "每周精力复盘简报" {
		t.Fatalf("expected migrated weekly rule name, got %+v", got[1])
	}

	legacyBriefs := []BattleBriefing{
		{
			ID:       "brief_legacy_1",
			RealmID:  "realm_work",
			Kind:     "morning",
			Title:    "晨间作战简报 · 12-08",
			Subtitle: "工作域 · 夜间反刍待命 · 逾期/待追 0",
			Summary:  "今日工作域有 1 项待本尊拍板预审包。",
		},
	}
	if err := repo.writeJSON(ctx, PrefBriefings, legacyBriefs); err != nil {
		t.Fatalf("seed legacy briefings: %v", err)
	}
	briefs, err := repo.ListBattleBriefings(ctx, "realm_work", 5)
	if err != nil || len(briefs) != 1 {
		t.Fatalf("ListBattleBriefings failed: err=%v len=%d", err, len(briefs))
	}
	if briefs[0].Title != "晨间简报 · 12-08" || strings.Contains(briefs[0].Subtitle, "反刍") || strings.Contains(briefs[0].Summary, "本尊") {
		t.Fatalf("expected sanitized legacy briefing, got %+v", briefs[0])
	}
}
