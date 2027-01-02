package noosphere

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
)

func TestCollectCrossRealmScheduleHints_No40CapTodosMeetingsAndHTTP(t *testing.T) {
	repo, h, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	// Mark realm_work as shared so cross-realm schedule bridging tests work under NS-10 strict-isolation filtering.
	if realms, err := repo.ListRealms(ctx); err == nil {
		for _, rm := range realms {
			if rm.ID == "realm_work" {
				rm.Isolation = "shared"
				if _, uErr := repo.UpsertRealm(ctx, rm); uErr != nil {
					t.Fatalf("UpsertRealm realm_work shared: %v", uErr)
				}
			}
		}
	}

	// Seed 45 pinned work notes to verify CollectCrossRealmScheduleHints does NOT truncate at 40!
	for i := 0; i < 45; i++ {
		_, err := repo.AddMemory(ctx, Memory{
			RealmID: "realm_work",
			Kind:    "note",
			Title:   fmt.Sprintf("普通工作置顶笔记-%02d", i),
			Content: "不涉日程的常规架构记录",
			Pinned:  true,
		})
		if err != nil {
			t.Fatalf("AddMemory note %d: %v", i, err)
		}
	}
	// Add a generic routine meeting note ("例会") without ScheduledDate/TimeBlocking -> MUST be excluded!
	_, err := repo.AddMemory(ctx, Memory{
		RealmID: "realm_work",
		Kind:    "note",
		Title:   "每周例会常规纪要",
		Content: "普通例会同步内容",
		Pinned:  true,
	})
	if err != nil {
		t.Fatalf("AddMemory routine meeting: %v", err)
	}
	// Add an unpinned upcoming time-blocking Work event (placed AFTER 45 pinned notes!)
	upcomingDate := time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	savedEvt, err := repo.AddMemory(ctx, Memory{
		RealmID:       "realm_work",
		Kind:          "event",
		Title:         "跨城出差客户评审",
		Content:       "机密合同价 888 万与内部跳板机 10.77.66.55",
		ScheduledDate: upcomingDate,
		TimeRange:     "09:00-17:30",
		TimeBlocking:  true,
		Pinned:        false,
	})
	if err != nil {
		t.Fatalf("AddMemory upcoming event: %v", err)
	}

	// Add a routine office follow-up todo with DueDate ONLY (no ReminderAt, no time-occupation cue)
	// -> MUST be excluded from realm_life (no work follow-up pollution!), while visible in panoramic!
	todoDue := time.Now().AddDate(0, 0, 2).Format("2006-01-02")
	_, err = settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:     "等合作方发来普通材料清单",
		DueDate:  todoDue,
		Priority: "high",
	})
	if err != nil {
		t.Fatalf("CreateTodo routine due: %v", err)
	}
	// Add a genuine timed-reminder todo -> MUST surface in realm_life!
	_, err = settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:       "周四下午 13:30 会议室参会",
		DueDate:    todoDue,
		ReminderAt: todoDue + "T13:00:00+08:00",
		Priority:   "high",
	})
	if err != nil {
		t.Fatalf("CreateTodo timed reminder: %v", err)
	}
	// Add an open meeting action item with upcoming DueDate & time-blocking cue -> MUST surface as source="meeting_action"
	meetingDue := time.Now().AddDate(0, 0, 4).Format("2006-01-02")
	if err := st.SetPreference(ctx, meetings.PrefMeetingsRecords, []meetings.MeetingRecord{
		{
			ID:         "mtg_radar_1",
			Title:      "季度评审会",
			ProjectKey: "公司核心项目",
			ActionItems: []meetings.MeetingActionItem{
				{
					ID:      "act_radar_1",
					Text:    "周日凌晨割接演练切换窗口",
					Status:  "open",
					DueDate: meetingDue,
				},
			},
		},
	}, false); err != nil {
		t.Fatalf("SetPreference meetings: %v", err)
	}

	hints := repo.CollectCrossRealmScheduleHints(ctx, "realm_life", 14)
	foundWorkEvt, foundTodoTimed, foundMeetingAct := false, false, false
	for _, hint := range hints {
		if strings.Contains(hint.Title, "10.77.66.55") || strings.Contains(hint.Title, "888 万") {
			t.Fatalf("schedule hint leaked sensitive body: %+v", hint)
		}
		if strings.Contains(hint.Title, "每周例会常规纪要") || strings.Contains(hint.Title, "普通工作置顶笔记") || strings.Contains(hint.Title, "等合作方发来普通材料清单") {
			t.Fatalf("schedule hint must exclude generic notes, routine '例会', and non-time-blocking office follow-ups in life realm: %+v", hint)
		}
		if hint.Source == "realm_memory" && hint.Title == "跨城出差客户评审" {
			foundWorkEvt = true
			if hint.ScheduledDate != upcomingDate || hint.TimeRange != "09:00-17:30" {
				t.Fatalf("expected structured date/time_range on hint, got %+v", hint)
			}
		}
		if hint.Source == "todo" && strings.Contains(hint.Title, "周四下午 13:30 会议室参会") {
			foundTodoTimed = true
		}
		if hint.Source == "meeting_action" && strings.Contains(hint.Title, "周日凌晨割接演练切换窗口") {
			foundMeetingAct = true
		}
	}
	if !foundWorkEvt || !foundTodoTimed || !foundMeetingAct {
		t.Fatalf("expected all 3 sources (workEvt=%v todoTimed=%v meetingAct=%v), got %+v", foundWorkEvt, foundTodoTimed, foundMeetingAct, hints)
	}
	// Panoramic mode still surfaces dated high-priority todos!
	panHints := repo.CollectCrossRealmScheduleHints(ctx, "", 14)
	foundRoutineInPan := false
	for _, h := range panHints {
		if strings.Contains(h.Title, "等合作方发来普通材料清单") {
			foundRoutineInPan = true
		}
	}
	if !foundRoutineInPan {
		t.Fatalf("expected dated todo to remain visible in panoramic radar, got %+v", panHints)
	}

	// Verify HTTP GET /api/v1/noosphere/schedule-radar
	req := httptest.NewRequest(http.MethodGet, "/api/v1/noosphere/schedule-radar?realm_id=life&days=14", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET schedule-radar status=%d body=%s", rec.Code, rec.Body.String())
	}
	var radarResp ScheduleRadarResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &radarResp); err != nil {
		t.Fatalf("unmarshal schedule-radar: %v", err)
	}
	if !radarResp.OK || radarResp.RealmID != "realm_life" || len(radarResp.Items) < 3 {
		t.Fatalf("unexpected schedule-radar HTTP response: %+v", radarResp)
	}

	// Verify PUT /api/v1/noosphere/memories preserves CreatedAt while updating fields cleanly
	origCreated := savedEvt.CreatedAt
	newDate := time.Now().AddDate(0, 0, 5).Format("2006-01-02")
	putBody, _ := json.Marshal(map[string]any{
		"id":             savedEvt.ID,
		"title":          "跨城出差客户终审",
		"scheduled_date": newDate,
		"time_range":     "10:00-16:00",
		"time_blocking":  true,
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/noosphere/memories", bytes.NewReader(putBody))
	putReq.Header.Set("Content-Type", "application/json")
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT memories status=%d body=%s", putRec.Code, putRec.Body.String())
	}
	var putResp struct {
		OK     bool   `json:"ok"`
		Memory Memory `json:"memory"`
	}
	if err := json.Unmarshal(putRec.Body.Bytes(), &putResp); err != nil {
		t.Fatalf("unmarshal PUT memories: %v", err)
	}
	if putResp.Memory.CreatedAt != origCreated {
		t.Fatalf("PUT memories must preserve CreatedAt (%s != %s)", putResp.Memory.CreatedAt, origCreated)
	}
	if putResp.Memory.Title != "跨城出差客户终审" || putResp.Memory.ScheduledDate != newDate || putResp.Memory.TimeRange != "10:00-16:00" {
		t.Fatalf("PUT memories did not update fields: %+v", putResp.Memory)
	}
}

func TestResolveSessionCapsuleStatus_ManagedWorkspaceNativeRecallAndAgentsMD(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	managedWS := filepath.Join(t.TempDir(), "noosphere-realms", "life")
	_ = os.MkdirAll(managedWS, 0o755)
	realms, _ := repo.ListRealms(ctx)
	var lifeRealm Realm
	for _, rm := range realms {
		if rm.ID == "realm_life" {
			rm.ManagedWorkspace = managedWS
			rm.AutoInjectCapsule = false
			rm.ProjectNames = []string{"ExternalLifeNote"}
			saved, err := repo.UpsertRealm(ctx, rm)
			if err != nil {
				t.Fatalf("UpsertRealm: %v", err)
			}
			lifeRealm = saved
		}
	}
	_, _ = repo.AddMemory(ctx, Memory{RealmID: "realm_life", Kind: "preference", Title: "忌口", Content: "对海鲜过敏", Pinned: true})

	// Inside managed workspace: native recall MUST be active even when AutoInjectCapsule=false
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-managed", "agent_id": "agy", "workspace": managedWS, "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339),
	})
	stManaged := ResolveSessionCapsuleStatus(ctx, st, "agy", "s-managed", "", "", managedWS)
	if stManaged.Status != "pending" || !stManaged.AutoInject {
		t.Fatalf("managed workspace must enable native recall regardless of AutoInjectCapsule, got %+v", stManaged)
	}

	// External project session bound to same realm with AutoInjectCapsule=false: MUST stay Status="none"
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-ext", "agent_id": "agy", "workspace": "/tmp/external-life", "project_name": "ExternalLifeNote", "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339),
	})
	stExt := ResolveSessionCapsuleStatus(ctx, st, "agy", "s-ext", "ExternalLifeNote", "", "/tmp/external-life")
	if stExt.Status != "none" || stExt.AutoInject {
		t.Fatalf("external project session must honor AutoInjectCapsule=false, got %+v", stExt)
	}

	// Verify upgraded AGENTS.md template for life/invest/work
	lifeMD := RenderDefaultRealmAgentsMD(lifeRealm, realms)
	for _, want := range []string{"# 识海「", "对外表达零技术露底", "mind schedule --realm realm_life", "严禁", "BypassSandbox: true"} {
		if !strings.Contains(lifeMD, want) {
			t.Fatalf("life AGENTS.md missing %q:\n%s", want, lifeMD)
		}
	}
	if strings.Contains(lifeMD, "# AGENTS.md —") {
		t.Fatalf("AGENTS.md header must not expose raw filename:\n%s", lifeMD)
	}
}

func TestRealmAwareCouncilBriefingsSayDoAndStandingOrders(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	// Seed cross-realm work schedule & life/invest data
	_, _ = repo.AddMemory(ctx, Memory{
		RealmID: "realm_work", Kind: "event", Title: "周六发版值守", Content: "核心系统割接",
		ScheduledDate: time.Now().AddDate(0, 0, 2).Format("2006-01-02"), TimeBlocking: true,
	})
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID: "realm_invest", Category: "redline", Title: "单标的仓位上限", Statement: "单只标的仓位绝不超过 20%", Confidence: 0.95, Active: true,
	})
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID: "realm_life", Category: "boundary", Title: "周末留白陪伴家人", Statement: "周六优先留给家人休息与户外散步", Confidence: 0.92, Active: true,
	})

	// 1. Realm-aware Council personas for invest & life + PreFlightID integration
	pf, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work", Source: "oa_sentinel", Title: "紧急扩容申请", Summary: "核心网关临时扩容 4 节点",
	})
	if err != nil {
		t.Fatalf("CreatePreFlightPack: %v", err)
	}
	workCouncil, err := repo.DeliberateCouncil(ctx, nil, CouncilDeliberateRequest{
		RealmID: "realm_work", Prompt: "要不要今晚批准紧急扩容？", PreFlightID: pf.ID, Mode: "local",
	})
	if err != nil {
		t.Fatalf("DeliberateCouncil work: %v", err)
	}
	if len(workCouncil.Seats) != 3 || !strings.Contains(workCouncil.Seats[0].Title, "底线守护") {
		t.Fatalf("unexpected work council seats: %+v", workCouncil.Seats)
	}

	investCouncil, err := repo.DeliberateCouncil(ctx, nil, CouncilDeliberateRequest{
		RealmID: "realm_invest", Prompt: "要不要把某科技股加仓到 30%？", Mode: "local",
	})
	if err != nil {
		t.Fatalf("DeliberateCouncil invest: %v", err)
	}
	if len(investCouncil.Seats) != 3 || !strings.Contains(investCouncil.Seats[0].Title, "风控红线") || !strings.Contains(investCouncil.Seats[1].Title, "赔率与仓位") {
		t.Fatalf("unexpected invest council seats: %+v", investCouncil.Seats)
	}

	lifeCouncil, err := repo.DeliberateCouncil(ctx, nil, CouncilDeliberateRequest{
		RealmID: "realm_life", Prompt: "周六要不要带家人自驾周边露营？", Mode: "local",
	})
	if err != nil {
		t.Fatalf("DeliberateCouncil life: %v", err)
	}
	if len(lifeCouncil.Seats) != 3 || !strings.Contains(lifeCouncil.Seats[0].Title, "身心与家庭边界") || !strings.Contains(lifeCouncil.Seats[2].Title, "长期无悔") {
		t.Fatalf("unexpected life council seats: %+v", lifeCouncil.Seats)
	}

	// 2. Realm-tailored Briefings for invest & life (zero work-jargon like 专项对齐会 / 催办 / 开场口径)
	for _, tc := range []struct {
		realm string
		kind  string
	}{
		{"realm_invest", "morning"},
		{"realm_life", "morning"},
		{"realm_life", "evening"},
	} {
		br, err := repo.GenerateBattleBriefing(ctx, nil, GenerateBriefingRequest{
			RealmID: tc.realm, Kind: tc.kind,
		})
		if err != nil {
			t.Fatalf("GenerateBattleBriefing(%s, %s): %v", tc.realm, tc.kind, err)
		}
		joined := br.Title + " " + br.Subtitle + " " + br.Summary + " " + br.OpeningScript + " " + strings.Join(br.RecommendedActions, " ")
		for _, forbidden := range []string{"专项对齐会", "催办", "开场口径"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("non-work briefing(%s, %s) must not contain %q:\n%s", tc.realm, tc.kind, forbidden, joined)
			}
		}
	}
	meta, _ := repo.GetMeta(ctx)
	if meta.RealmLastMorningBriefAt["realm_life"] == "" || meta.RealmLastEveningBriefAt["realm_life"] == "" || meta.RealmLastMorningBriefAt["realm_invest"] == "" {
		t.Fatalf("expected per-realm briefing timestamps recorded in Meta, got %+v", meta)
	}

	// 3. Realm-aware Say-Do Gap buckets + unrelated personal coding project excluded from realm_work
	investSayDo, err := repo.ComputeSayDoGap(ctx, "realm_invest", 14)
	if err != nil {
		t.Fatalf("ComputeSayDoGap invest: %v", err)
	}
	if len(investSayDo.AttentionBreakdown) == 0 || investSayDo.AttentionBreakdown[0].Label != "深度研究与复盘" {
		t.Fatalf("expected invest Say-Do buckets, got %+v", investSayDo.AttentionBreakdown)
	}
	lifeSayDo, err := repo.ComputeSayDoGap(ctx, "realm_life", 14)
	if err != nil {
		t.Fatalf("ComputeSayDoGap life: %v", err)
	}
	if len(lifeSayDo.AttentionBreakdown) == 0 || lifeSayDo.AttentionBreakdown[0].Label != "家人陪伴与重要人际" {
		t.Fatalf("expected life Say-Do buckets, got %+v", lifeSayDo.AttentionBreakdown)
	}
	// Register a work project AND an unrelated personal hobby project, then verify personal session is NOT counted in realm_work
	workProj, _ := st.UpsertProject(ctx, map[string]any{"source_id": "a1", "project_id": "p_work", "project_name": "CoreBiz", "workspace": "/work/corebiz", "updated_at": time.Now().UTC().Format(time.RFC3339)})
	_, _, _, _ = st.SetProjectTags(ctx, workProj["id"].(string), "p_work", "a1", "", "/work/corebiz", []string{"公司"})
	_, _ = st.UpsertProject(ctx, map[string]any{"source_id": "a1", "project_id": "p_hobby", "project_name": "MyHobbyGame", "workspace": "/home/me/hobby-game", "updated_at": time.Now().UTC().Format(time.RFC3339)})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-hobby", "agent_id": "a1", "title": "写个人独立游戏着色器", "project_name": "MyHobbyGame", "workspace": "/home/me/hobby-game", "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339),
	})
	workSayDo, err := repo.ComputeSayDoGap(ctx, "realm_work", 14)
	if err != nil {
		t.Fatalf("ComputeSayDoGap work: %v", err)
	}
	if workSayDo.ScannedSessions != 0 {
		t.Fatalf("unrelated personal coding session must NOT be attributed to realm_work Say-Do Gap, got ScannedSessions=%d", workSayDo.ScannedSessions)
	}

	// 4. Standing Orders scheduler (schedule & loop_overdue with daily cooldown)
	now := time.Date(2026, 12, 11, 16, 5, 0, 0, time.Local) // Friday 16:05
	_, err = repo.UpsertStandingOrder(ctx, StandingOrder{
		ID:            "so_sched_test",
		RealmID:       "realm_life",
		Name:          "周五生活复盘提醒",
		TriggerType:   "schedule",
		ScheduleCron:  "FRI 16:00",
		AutonomyLevel: "L2",
		ActionKind:    "weekly_saydo_digest",
		PushIM:        true,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("UpsertStandingOrder: %v", err)
	}
	imCount := 0
	fired1 := repo.EvaluateScheduledStandingOrders(ctx, now, func(_ context.Context, _, _ string) (string, error) {
		imCount++
		return "ok", nil
	}, nil)
	if len(fired1) == 0 || imCount == 0 {
		t.Fatalf("expected scheduled standing order to fire on FRI 16:05, fired=%d imCount=%d", len(fired1), imCount)
	}
	// Second tick same day MUST respect daily cooldown and NOT re-fire!
	fired2 := repo.EvaluateScheduledStandingOrders(ctx, now.Add(10*time.Minute), func(_ context.Context, _, _ string) (string, error) {
		imCount++
		return "ok", nil
	}, nil)
	if len(fired2) != 0 {
		t.Fatalf("expected daily cooldown to prevent re-firing same day, got fired2=%d", len(fired2))
	}
}

func TestEntityPulseCrossRealmIsolationAndGraphRAGAndStyleDNASafeLLM(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	// Seed same-named entity or separate entities across realm_work and realm_life
	_, _ = repo.UpsertEntity(ctx, Entity{RealmID: "realm_life", Kind: "person", Name: "陈默", IsSelf: true, Importance: 5, Summary: "常住杭州"})
	lifeEnt, err := repo.UpsertEntity(ctx, Entity{RealmID: "realm_life", SourceRef: "person:dad", Kind: "person", Name: "老爸", Importance: 5, Summary: "家人，喜欢喝茶"})
	if err != nil {
		t.Fatalf("UpsertEntity life: %v", err)
	}
	// Work Realm has a decision & session mentioning "老爸" (or unrelated work project)
	_, err = repo.CreateDecision(ctx, CreateDecisionRequest{
		RealmID: "realm_work", Title: "老爸品牌营销联名合同评审", Verdict: "暂缓签署", ReviewDays: 7,
	})
	if err != nil {
		t.Fatalf("CreateDecision work: %v", err)
	}
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-work-leak", "agent_id": "a1", "title": "讨论老爸联名合同法务条款", "workspace": "/work/legal", "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339),
	})

	pulse, err := repo.ComputeEntityPulseInRealm(ctx, "realm_life", "person:dad")
	if err != nil {
		t.Fatalf("ComputeEntityPulseInRealm: %v", err)
	}
	if pulse.EntityID != lifeEnt.ID {
		t.Fatalf("expected resolved entity %s, got %s", lifeEnt.ID, pulse.EntityID)
	}
	for _, ev := range pulse.Timeline {
		if strings.Contains(ev.Title, "营销联名合同") || strings.Contains(ev.Title, "法务条款") {
			t.Fatalf("EntityPulse(realm_life) leaked realm_work decision/session: %+v", ev)
		}
	}

	// GraphRAG: IsSelf entity should be searchable AND Chinese stopwords shouldn't create false matches
	grSelf, err := repo.HybridSearch(ctx, GraphRAGRequest{RealmID: "realm_life", Query: "陈默 杭州"})
	if err != nil {
		t.Fatalf("HybridSearch self: %v", err)
	}
	foundSelf := false
	for _, e := range grSelf.Entities {
		if e.Entity.IsSelf {
			foundSelf = true
		}
	}
	if !foundSelf {
		t.Fatalf("expected IsSelf entity searchable in GraphRAG, got %+v", grSelf.Entities)
	}
	tokens := tokenizeHybrid("我们 可以 进行 一个 相关 的 问题 体检")
	for _, tok := range tokens {
		if tok == "我们" || tok == "可以" || tok == "问题" || tok == "相关" {
			t.Fatalf("Chinese stopword %q was not filtered from tokens: %v", tok, tokens)
		}
	}

	// Style DNA per-realm storage isolation + family/friend/advisor profiles
	lifeDNA, err := repo.AnalyzeStyleDNA(ctx, "realm_life")
	if err != nil {
		t.Fatalf("AnalyzeStyleDNA life: %v", err)
	}
	workDNA, err := repo.AnalyzeStyleDNA(ctx, "realm_work")
	if err != nil {
		t.Fatalf("AnalyzeStyleDNA work: %v", err)
	}
	if lifeDNA.RealmID != "realm_life" || workDNA.RealmID != "realm_work" {
		t.Fatalf("unexpected StyleDNA realms: life=%s work=%s", lifeDNA.RealmID, workDNA.RealmID)
	}
	hasFamilyProfile := false
	for _, ap := range lifeDNA.AudienceProfiles {
		if ap.Role == "family" {
			hasFamilyProfile = true
		}
	}
	if !hasFamilyProfile {
		t.Fatalf("expected family audience profile in life StyleDNA, got %+v", lifeDNA.AudienceProfiles)
	}
	cachedLife, okLife := repo.LoadCachedStyleDNA(ctx, "realm_life")
	cachedWork, okWork := repo.LoadCachedStyleDNA(ctx, "realm_work")
	if !okLife || !okWork || cachedLife.RealmID != "realm_life" || cachedWork.RealmID != "realm_work" {
		t.Fatalf("expected independent per-realm StyleDNA storage keys")
	}

	// Configure a verified local mock helper LLM (127.0.0.1) and confirm ResolveSafeHelperLLM powers
	// Mirror, Council, Briefings, AND DraftGhostwrite on sensitive realm_work WITHOUT AllowExternalLLM=true!
	srv, calls := startMockOpenAIServer(t, func(sysMsg, _ string) string {
		if strings.Contains(sysMsg, "沟通代笔") {
			return `[{"tone":"crisp","label":"本地模型直给版","content":"老爸，周六上午去公园散步，九点出发。"},{"tone":"diplomatic","label":"本地模型商量版","content":"老爸，周六上午方便一起散步吗？"},{"tone":"firm","label":"本地模型守界版","content":"老爸，这周别太累，慢慢走就好。"}]`
		}
		if strings.Contains(sysMsg, "三视角议会") || strings.Contains(sysMsg, "JSON") {
			return `{"seats":[{"role":"guardian","label":"底线守护","stance":"安全第一","arguments":["不跳过审核"],"risks":["生产风险"]},{"role":"pragmatist","label":"务实推进","stance":"分阶段灰度","arguments":["先验证最小闭环"],"risks":["延期"]},{"role":"devil","label":"反方压力测试","stance":"反向证伪","arguments":["检查隐性依赖"],"risks":["返工"]}],"verdict":"采用本地安全模型综合裁决：先灰度再推广","recommended_option":"分步灰度","action_plan":["完成安全检查"],"ready_script":"先做最小灰度验证再全量。","summary":"本地安全模型简报汇总","recommended_actions":["复核红线"],"opening_script":"直接同步结论。"}`
		}
		return "本地安全模型已接管推理：先守底线，再分阶段推进。"
	})
	_, prv, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:       "prv_local_safe",
		Name:     "Local Safe LLM",
		Protocol: llmcompat.ProtocolOpenAI,
		BaseURL:  srv.URL + "/v1",
		APIKey:   strPtr("local-key"),
		Models:   []string{"local-qwen"},
		Enabled:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	_, _ = aiprovider.SetDefault(ctx, st, prv.ID, "local-qwen", "low")

	gwResp, err := repo.DraftGhostwrite(ctx, nil, GhostwriteRequest{
		RealmID: "realm_life", TargetName: "老爸", Intent: "约周六上午去公园散步", AllowExternalLLM: false,
	}, nil)
	if err != nil {
		t.Fatalf("DraftGhostwrite with safe local LLM: %v", err)
	}
	if gwResp.InferredRole != "family" || len(gwResp.Variants) == 0 || gwResp.Variants[0].Label != "本地模型直给版" {
		t.Fatalf("expected DraftGhostwrite to use safe local LLM without AllowExternalLLM=true, got %+v", gwResp)
	}

	mirResp, err := repo.Mirror(ctx, nil, MirrorRequest{
		RealmID: "realm_work", Prompt: "这个功能今天要不要直接上生产？", AllowExternalLLM: false,
	})
	if err != nil {
		t.Fatalf("Mirror with safe local LLM: %v", err)
	}
	if mirResp.Mode != "llm" || mirResp.SecurityBlockedExternal {
		t.Fatalf("expected Mirror to use safe local LLM on realm_work, got mode=%s blocked=%v", mirResp.Mode, mirResp.SecurityBlockedExternal)
	}
	if *calls < 2 {
		t.Fatalf("expected safe local LLM to be invoked >=2 times, got %d", *calls)
	}
}

func TestAssimilateLifeKeywordsAndNoteDefaultKind(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	lifeNotesWS := filepath.Join(t.TempDir(), "life-notes")
	_ = os.MkdirAll(lifeNotesWS, 0o755)
	realms, _ := repo.ListRealms(ctx)
	for _, rm := range realms {
		if rm.ID == "realm_life" {
			rm.WorkspaceMounts = []WorkspaceMount{{Label: "生活笔记", Workspace: lifeNotesWS}}
			_, _ = repo.UpsertRealm(ctx, rm)
		}
	}

	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":         "s-life-assim",
		"agent_id":   "a1",
		"title":      "饮食偏好与常住地记录",
		"workspace":  lifeNotesWS,
		"status":     "idle",
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	})
	repo.SetMessageReader(func(_ context.Context, _, sessionID string, _ int) ([]map[string]any, error) {
		if sessionID == "s-life-assim" {
			return []map[string]any{
				{"role": "user", "text": "顺便记一下我对芒果和花生过敏，平时饮食有忌口，而且长期常住杭州西湖区。"},
				{"role": "assistant", "text": "好的，已记住你的饮食忌口与常住城市。"},
			}, nil
		}
		return nil, nil
	})

	// Raw session transcripts are never scraped by Go Assimilate (delegated exclusively to Flagship Agent).
	resp, err := repo.Assimilate(ctx, AssimilateRequest{RealmID: "realm_life", Since: "7d"})
	if err != nil {
		t.Fatalf("Assimilate realm_life: %v", err)
	}
	if resp.CreatedProposals != 0 {
		t.Fatalf("expected Go Assimilate to create 0 raw-session fragment proposals, got %+v", resp)
	}
	// Verify helper keyword classification still defaults ordinary non-schedule life preferences to note/insight (never event/fact).
	sig, worthy := extractSessionSignal("", "饮食偏好与常住地记录", []map[string]any{
		{"role": "user", "text": "顺便记一下我对芒果和花生过敏，平时饮食有忌口，而且长期常住杭州西湖区。"},
		{"role": "assistant", "text": "好的，已记住你的饮食忌口与常住城市。"},
	})
	if !worthy {
		t.Fatalf("expected extractSessionSignal to recognize life preference keywords")
	}
	if sig.Kind == "event" || sig.Kind == "fact" {
		t.Fatalf("ordinary non-schedule signal must not default to event/fact, got %q", sig.Kind)
	}
}
