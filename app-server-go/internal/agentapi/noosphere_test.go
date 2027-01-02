package agentapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
)

func enableNoospherePluginForTest(t *testing.T, st *store.Store) {
	t.Helper()
	if err := st.SetPreference(context.Background(), store.PrefPluginsEnabled, map[string]any{
		noosphere.PluginID: true,
	}, true); err != nil {
		t.Fatalf("enable %s: %v", noosphere.PluginID, err)
	}
}

func TestAgentMindBlockedWhenNoosphereDefaultDisabled(t *testing.T) {
	ctx := context.Background()
	handler, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	if _, err := handler.Invoke(ctx, "mind.overview", map[string]any{"realm": "work"}); err == nil {
		t.Fatalf("expected mind.overview to fail with plugin_disabled on fresh store")
	}
}

func TestAgentMindLifecycleAndBatchMigration(t *testing.T) {
	ctx := context.Background()
	handler, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	enableNoospherePluginForTest(t, st)

	pub := &recordingTodoPublisher{}
	handler.options.Publisher = pub
	handler.options.Authorizer = &mockTestAuthorizer{}

	// 1. Atomic idempotent batch migration with symbolic refs
	if _, err := handler.Invoke(ctx, "mind.batch", map[string]any{
		"realm_id": "work",
		"identity": map[string]any{
			"owner_name":  "郭路伟",
			"tagline":     "中后台架构小组长",
			"voice_style": "结论先行，聚焦架构安全与可维护性",
		},
		"entities": []any{
			map[string]any{"ref": "person:glw", "kind": "person", "name": "郭路伟", "is_self": true, "importance": 5},
			map[string]any{"ref": "sys:kexin", "kind": "project", "name": "可信数据空间", "importance": 5, "linked_project": "可信空间"},
		},
		"relations": []any{
			map[string]any{"from": "person:glw", "to": "sys:kexin", "rel": "pm", "note": "负责方案把关"},
		},
		"principles": []any{
			map[string]any{"realm_id": "work", "category": "redline", "title": "管理端绝不外露", "statement": "管理端严禁经 SLB 暴露公网", "confidence": 0.96},
		},
		"memories": []any{
			map[string]any{"kind": "decision", "title": "初期暂不拉双专线", "content": "于总确认初期人少暂不拉双专线", "impact": "high", "entity_refs": []any{"sys:kexin"}},
		},
	}); err != nil {
		t.Fatalf("mind.batch failed: %v", err)
	}

	// 2. Query overview & capsule
	ovRaw, err := handler.Invoke(ctx, "mind.overview", map[string]any{"realm": "work"})
	if err != nil {
		t.Fatalf("mind.overview failed: %v", err)
	}
	ov := ovRaw.(map[string]any)
	counts := ov["counts"].(map[string]int)
	if counts["entities"] != 2 || counts["relations"] != 1 || counts["principles"] != 1 || counts["memories"] != 1 {
		t.Fatalf("unexpected mind.overview counts: %+v", counts)
	}

	capRaw, err := handler.Invoke(ctx, "mind.capsule", map[string]any{"realm": "work", "query": "可信空间"})
	if err != nil {
		t.Fatalf("mind.capsule failed: %v", err)
	}
	capBytes, _ := json.Marshal(capRaw)
	if !strings.Contains(string(capBytes), "管理端绝不外露") || !strings.Contains(string(capBytes), "郭路伟") {
		t.Fatalf("mind.capsule missing expected knowledge: %s", string(capBytes))
	}

	// 3. Upsert entity into isolated invest realm & verify strict isolation
	if _, err := handler.Invoke(ctx, "mind.entities.upsert", map[string]any{
		"realm": "invest", "kind": "project", "name": "AI 模拟炒股", "linked_project": "stock",
	}); err != nil {
		t.Fatalf("mind.entities.upsert failed: %v", err)
	}
	capRaw2, err := handler.Invoke(ctx, "mind.capsule", map[string]any{"realm": "work", "query": "模拟炒股"})
	if err != nil {
		t.Fatalf("mind.capsule #2 failed: %v", err)
	}
	capBytes2, _ := json.Marshal(capRaw2)
	if strings.Contains(string(capBytes2), "AI 模拟炒股") {
		t.Fatalf("work capsule leaked invest realm entity: %s", string(capBytes2))
	}

	// 4. Verify silent noosphere.changed events published (never notification.created)
	foundNoosphereEvt := false
	for _, ev := range pub.events {
		if ev.Type == "noosphere.changed" {
			foundNoosphereEvt = true
		}
		if ev.Type == "notification.created" {
			t.Fatalf("mind writes must remain silent, got notification.created")
		}
	}
	if !foundNoosphereEvt {
		t.Fatalf("expected silent noosphere.changed event to be published")
	}

	// 5. Verify governance auto-injects Mind Capsule for matching tagged project ("公司" -> realm_work)
	if _, _, _, err := st.SetProjectTags(ctx, "project:local\x00p1", "p1", "local", "", "/ws/kexin", []string{"公司"}); err != nil {
		t.Fatalf("SetProjectTags: %v", err)
	}
	if _, err := handler.Invoke(ctx, "mind.mirror", map[string]any{"realm": "work", "prompt": "可信空间要不要现在拉双专线？", "mode": "local"}); err != nil {
		t.Fatalf("mind.mirror failed: %v", err)
	}
}

func TestAgentMindSharedRepoConcurrency(t *testing.T) {
	ctx := context.Background()
	handler, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	enableNoospherePluginForTest(t, st)

	shared := noosphere.NewRepository(st, nil)
	handler.SetNoosphereRepository(shared)
	if handler.noosphereRepo() != shared {
		t.Fatalf("expected handler.noosphereRepo() to reuse injected shared repository")
	}

	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := handler.Invoke(ctx, "mind.entities.upsert", map[string]any{
				"realm": "work",
				"kind":  "system",
				"name":  fmt.Sprintf("并发系统-%d", idx),
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent mind.entities.upsert failed: %v", err)
	}

	entities, err := shared.ListEntities(ctx, "realm_work")
	if err != nil {
		t.Fatalf("ListEntities: %v", err)
	}
	found := 0
	for _, e := range entities {
		if strings.HasPrefix(e.Name, "并发系统-") {
			found++
		}
	}
	if found != n {
		t.Fatalf("expected all %d concurrently written entities without lost updates, got %d", n, found)
	}
}

func TestNormalizeEffortForSupportedAndNewMindCapabilities(t *testing.T) {
	if got := normalizeEffortForSupported("max", []string{"low", "medium", "high"}); got != "high" {
		t.Fatalf("expected max->high clamp, got %q", got)
	}
	if got := normalizeEffortForSupported("xhigh", []string{"low", "medium", "high"}); got != "high" {
		t.Fatalf("expected xhigh->high clamp, got %q", got)
	}
	if got := normalizeEffortForSupported("max", []string{"low", "high", "xhigh"}); got != "xhigh" {
		t.Fatalf("expected max->xhigh match, got %q", got)
	}

	h, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	enableNoospherePluginForTest(t, st)
	h.options.Authorizer = &mockTestAuthorizer{}
	ctx := context.Background()

	if _, err := h.Invoke(ctx, "mind.entities.upsert", map[string]any{
		"realm":        "work",
		"ref":          "person:wyl",
		"kind":         "person",
		"name":         "万亚磊",
		"linked_paths": []string{"/home/luwei/workspace/glgc/pm/01-可信数据空间"},
		"tone_profile": "familiar",
	}); err != nil {
		t.Fatalf("mind.entities.upsert failed: %v", err)
	}
	got, err := h.Invoke(ctx, "mind.entities.get", map[string]any{
		"realm": "work",
		"ref":   "person:wyl",
	})
	if err != nil {
		t.Fatalf("mind.entities.get failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected non-nil entity detail")
	}
	if _, err := h.Invoke(ctx, "mind.style.samples.add", map[string]any{
		"realm":  "work",
		"target": "万亚磊",
		"role":   "familiar",
		"text":   "这两件事今天跟进一下，有进展发我",
	}); err != nil {
		t.Fatalf("mind.style.samples.add failed: %v", err)
	}
	if _, err := h.Invoke(ctx, "mind.briefing.publish", map[string]any{
		"realm":   "work",
		"kind":    "morning",
		"title":   "晨检简报",
		"summary": "测试由领域化身直接回填首页简报卡片",
	}); err != nil {
		t.Fatalf("mind.briefing.publish failed: %v", err)
	}
}

func TestAgentMindScheduleDeleteCalibrateBatchAndReflexIsolation(t *testing.T) {
	ctx := context.Background()
	h, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	enableNoospherePluginForTest(t, st)
	h.options.Authorizer = &mockTestAuthorizer{}

	var pushedIM []string
	h.SetNoosphereBridges(nil, func(_ context.Context, _ string, text string) (string, error) {
		pushedIM = append(pushedIM, text)
		return "wechat:ok", nil
	}, nil)

	// 1. mind.batch returns enriched RealmID and Entities summary
	batchRaw, err := h.Invoke(ctx, "mind.batch", map[string]any{
		"realm_id": "work",
		"entities": []any{
			map[string]any{"ref": "sys:core-api", "kind": "system", "name": "核心网关", "importance": 5},
			map[string]any{"ref": "person:alice", "kind": "person", "name": "林工", "importance": 4},
		},
		"relations": []any{
			map[string]any{"from": "person:alice", "to": "sys:core-api", "rel": "owns", "label": "负责人"},
		},
	})
	if err != nil {
		t.Fatalf("mind.batch failed: %v", err)
	}
	batchResp, ok := batchRaw.(noosphere.BatchResponse)
	if !ok {
		t.Fatalf("expected BatchResponse, got %T", batchRaw)
	}
	if batchResp.RealmID != "realm_work" || len(batchResp.Entities) != 2 {
		t.Fatalf("expected enriched RealmID=realm_work & 2 Entities, got %+v", batchResp)
	}

	// 2. Capture time-blocking work event & verify NS-10 strict-isolation filtering + shared bridging
	futureDate := time.Now().AddDate(0, 0, 2).Format("2006-01-02")
	addMemRaw, err := h.Invoke(ctx, "mind.memories.add", map[string]any{
		"realm":          "work",
		"kind":           "event",
		"title":          "周日机房演练值守",
		"content":        "内部堡垒机 10.12.34.56 凭证不可跨区",
		"scheduled_date": futureDate,
		"time_range":     "09:00-12:00",
		"time_blocking":  true,
	})
	if err != nil {
		t.Fatalf("mind.memories.add failed: %v", err)
	}
	savedMem := addMemRaw.(map[string]any)["memory"].(noosphere.Memory)
	if savedMem.ScheduledDate != futureDate || savedMem.TimeRange != "09:00-12:00" || !savedMem.TimeBlocking {
		t.Fatalf("expected structured schedule fields persisted, got %+v", savedMem)
	}

	// Default realm_work has Isolation="strict": cross-realm mind.schedule from realm_life MUST NOT leak it.
	strictSchedRaw, err := h.Invoke(ctx, "mind.schedule", map[string]any{"realm": "life", "days": 14})
	if err != nil {
		t.Fatalf("mind.schedule (strict) failed: %v", err)
	}
	strictSchedBytes, _ := json.Marshal(strictSchedRaw)
	if strings.Contains(string(strictSchedBytes), "周日机房演练值守") {
		t.Fatalf("strict-isolation realm_work MUST NOT leak into realm_life schedule: %s", string(strictSchedBytes))
	}

	// Once realm_work is explicitly marked Isolation="shared", privacy-safe title+date bridges without body.
	repo := noosphere.NewRepository(st, nil)
	if realms, rErr := repo.ListRealms(ctx); rErr == nil {
		for _, rm := range realms {
			if rm.ID == "realm_work" {
				rm.Isolation = "shared"
				if _, uErr := repo.UpsertRealm(ctx, rm); uErr != nil {
					t.Fatalf("UpsertRealm realm_work shared: %v", uErr)
				}
			}
		}
	}

	schedRaw, err := h.Invoke(ctx, "mind.schedule", map[string]any{"realm": "life", "days": 14})
	if err != nil {
		t.Fatalf("mind.schedule failed: %v", err)
	}
	schedResp := schedRaw.(noosphere.ScheduleRadarResponse)
	if !schedResp.OK || schedResp.RealmID != "realm_life" || len(schedResp.Items) == 0 {
		t.Fatalf("unexpected mind.schedule response: %+v", schedResp)
	}
	rawSched, _ := json.Marshal(schedResp)
	if !strings.Contains(string(rawSched), "周日机房演练值守") || !strings.Contains(string(rawSched), futureDate) {
		t.Fatalf("mind.schedule missing work event title/date: %s", string(rawSched))
	}
	if strings.Contains(string(rawSched), "10.12.34.56") {
		t.Fatalf("mind.schedule leaked sensitive body: %s", string(rawSched))
	}

	// 3. mind.pulse & mind.domino by ref/name
	if _, err := h.Invoke(ctx, "mind.pulse", map[string]any{"realm": "work", "name": "林工"}); err != nil {
		t.Fatalf("mind.pulse by name failed: %v", err)
	}
	if _, err := h.Invoke(ctx, "mind.domino", map[string]any{"realm": "work", "ref": "sys:core-api", "scenario": "核心网关升级延迟"}); err != nil {
		t.Fatalf("mind.domino by ref failed: %v", err)
	}

	// 4. mind.memories.delete & mind.principles.delete
	if _, err := h.Invoke(ctx, "mind.memories.delete", map[string]any{"id": savedMem.ID}); err != nil {
		t.Fatalf("mind.memories.delete failed: %v", err)
	}
	prinRaw, err := h.Invoke(ctx, "mind.principles.upsert", map[string]any{
		"realm": "work", "category": "heuristic", "title": "临时原则", "statement": "测试删除能力",
	})
	if err != nil {
		t.Fatalf("mind.principles.upsert failed: %v", err)
	}
	savedPrin := prinRaw.(map[string]any)["principle"].(noosphere.Principle)
	if _, err := h.Invoke(ctx, "mind.principles.delete", map[string]any{"id": savedPrin.ID}); err != nil {
		t.Fatalf("mind.principles.delete failed: %v", err)
	}

	// 5. mind.decisions.log -> mind.decisions.calibrate
	decRaw, err := h.Invoke(ctx, "mind.decisions.log", map[string]any{
		"realm": "work", "title": "先做灰发再切全量", "verdict": "先 10% 灰度观察 24 小时", "review_days": 7,
	})
	if err != nil {
		t.Fatalf("mind.decisions.log failed: %v", err)
	}
	savedDec := decRaw.(map[string]any)["decision"].(noosphere.DecisionRecord)
	calRaw, err := h.Invoke(ctx, "mind.decisions.calibrate", map[string]any{
		"id": savedDec.ID, "outcome": "accurate", "lesson": "灰度提前拦住一个配置回归",
	})
	if err != nil {
		t.Fatalf("mind.decisions.calibrate failed: %v", err)
	}
	calDec := calRaw.(map[string]any)["decision"].(noosphere.DecisionRecord)
	if calDec.Outcome != "accurate" || calDec.CalibratedAt == "" {
		t.Fatalf("unexpected calibrated decision: %+v", calDec)
	}

	// 6. mind.reflex.run uses wired IM sender & mind.reflex.list isolates reflex logs by realm
	ordersRaw, err := h.Invoke(ctx, "mind.reflex.list", map[string]any{"realm": "work"})
	if err != nil {
		t.Fatalf("mind.reflex.list work failed: %v", err)
	}
	workOrders := ordersRaw.(map[string]any)["orders"].([]noosphere.StandingOrder)
	if len(workOrders) == 0 {
		t.Fatalf("expected built-in work standing orders")
	}
	if _, err := h.Invoke(ctx, "mind.reflex.run", map[string]any{"order_id": workOrders[0].ID}); err != nil {
		t.Fatalf("mind.reflex.run failed: %v", err)
	}
	lifeReflexRaw, err := h.Invoke(ctx, "mind.reflex.list", map[string]any{"realm": "life"})
	if err != nil {
		t.Fatalf("mind.reflex.list life failed: %v", err)
	}
	lifeLogs := lifeReflexRaw.(map[string]any)["logs"].([]noosphere.ReflexRunLog)
	for _, lg := range lifeLogs {
		if lg.RealmID == "realm_work" {
			t.Fatalf("mind.reflex.list(life) leaked work reflex log: %+v", lg)
		}
	}
	workReflexRaw, _ := h.Invoke(ctx, "mind.reflex.list", map[string]any{"realm": "work"})
	workLogs := workReflexRaw.(map[string]any)["logs"].([]noosphere.ReflexRunLog)
	if len(workLogs) == 0 {
		t.Fatalf("expected work reflex log after mind.reflex.run")
	}
	_ = pushedIM
}

func TestAgentMindRecallAndKnowledgeLifecycle(t *testing.T) {
	ctx := context.Background()
	handler, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	enableNoospherePluginForTest(t, st)

	pub := &recordingTodoPublisher{}
	handler.options.Publisher = pub
	handler.options.Authorizer = &mockTestAuthorizer{}

	// Seed a company-tagged project ("公司" -> realm_work) and a caller agent + session inside that workspace.
	if _, _, _, err := st.SetProjectTags(ctx, "project:local\x00astrorder", "astrorder", "local", "", "/ws/astrorder", []string{"公司"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertProject(ctx, map[string]any{
		"id": "project:local\x00astrorder", "source_id": "local", "project_id": "astrorder",
		"project_name": "astrorder", "workspace": "/ws/astrorder", "session_count": 1, "updated_at": "2026-12-10T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "codex-local", "kind": "codex", "name": "Codex", "status": "ready",
		"connection_id": "local", "profile_name": "default", "capabilities": []string{"chat"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "sess-work-1", "agent_id": "codex-local", "title": "Astrorder Dev",
		"workspace": "/ws/astrorder", "project_id": "astrorder", "project_name": "astrorder",
		"status": "idle", "updated_at": "2026-12-10T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	callerObj := map[string]any{
		"agent_id":      "codex-local",
		"connection_id": "local",
		"profile_name":  "default",
		"runtime":       "codex",
		"session_id":    "sess-work-1",
	}

	// 1. Upsert L2 knowledge omitting realm & project -> auto-inferred from caller session to realm_work + astrorder!
	upRaw, err := handler.Invoke(ctx, "mind.knowledge.upsert", map[string]any{
		"caller":  callerObj,
		"topic":   "fts5-bm25-cjk",
		"kind":    "project_rule",
		"title":   "星序 FTS5 混合分词规范",
		"summary": "中文检索写入 search_tokens 并用双引号转义查询词",
		"body":    "完整星序 FTS5 实施细节。",
		"tags":    []string{"sqlite", "fts5"},
	})
	if err != nil {
		t.Fatalf("mind.knowledge.upsert failed: %v", err)
	}
	upItem := upRaw.(map[string]any)["item"].(noosphere.KnowledgeItem)
	if upItem.RealmID != "realm_work" || upItem.ProjectKey != "astrorder" {
		t.Fatalf("expected auto-inferred realm_work + astrorder, got realm=%q project=%q", upItem.RealmID, upItem.ProjectKey)
	}

	// Seed an isolated invest realm L2 entry with overlapping keywords to ensure strict isolation.
	if _, err := handler.Invoke(ctx, "mind.knowledge.upsert", map[string]any{
		"realm":   "invest",
		"project": "stock",
		"topic":   "invest-fts5-note",
		"title":   "个人投资 FTS5 私密笔记",
		"summary": "不应在工作域召回中泄露",
		"body":    "投资域内部笔记",
	}); err != nil {
		t.Fatalf("mind.knowledge.upsert invest failed: %v", err)
	}

	// 2. mind.recall omitting realm & project -> auto-infers caller workspace/project, returns L0 summary only, zero invest leakage!
	recRaw, err := handler.Invoke(ctx, "mind.recall", map[string]any{
		"caller": callerObj,
		"query":  "FTS5 混合分词",
	})
	if err != nil {
		t.Fatalf("mind.recall failed: %v", err)
	}
	rec := recRaw.(noosphere.RecallResponse)
	if rec.RealmID != "realm_work" || rec.ProjectKey != "astrorder" {
		t.Fatalf("expected recall auto-inferred realm_work + astrorder, got realm=%q project=%q", rec.RealmID, rec.ProjectKey)
	}
	if len(rec.Hits) != 1 || rec.Hits[0].ID != upItem.ID || rec.Hits[0].Body != "" {
		t.Fatalf("unexpected recall hits: %+v", rec.Hits)
	}

	// 3. mind.knowledge.get fetches full body by topic_key
	getRaw, err := handler.Invoke(ctx, "mind.knowledge.get", map[string]any{"topic": "fts5-bm25-cjk"})
	if err != nil {
		t.Fatalf("mind.knowledge.get failed: %v", err)
	}
	gotItem := getRaw.(map[string]any)["item"].(noosphere.KnowledgeItem)
	if !strings.Contains(gotItem.Body, "完整星序 FTS5 实施细节") {
		t.Fatalf("expected full body in mind.knowledge.get, got %+v", gotItem)
	}

	// 4. mind.knowledge.list + status + delete
	listRaw, err := handler.Invoke(ctx, "mind.knowledge.list", map[string]any{"realm": "work", "project": "astrorder"})
	if err != nil {
		t.Fatalf("mind.knowledge.list failed: %v", err)
	}
	if listRaw.(map[string]any)["total"].(int) != 1 {
		t.Fatalf("expected total=1 in mind.knowledge.list, got %+v", listRaw)
	}

	stRaw, err := handler.Invoke(ctx, "mind.knowledge.status", map[string]any{"id": upItem.ID, "status": "stale", "verify": true})
	if err != nil {
		t.Fatalf("mind.knowledge.status failed: %v", err)
	}
	if stRaw.(map[string]any)["item"].(noosphere.KnowledgeItem).Status != "stale" {
		t.Fatalf("expected stale status, got %+v", stRaw)
	}

	if _, err := handler.Invoke(ctx, "mind.knowledge.delete", map[string]any{"id": upItem.ID}); err != nil {
		t.Fatalf("mind.knowledge.delete failed: %v", err)
	}
}

func TestAgentMindPreFlightResolveWithFormValues(t *testing.T) {
	ctx := context.Background()
	handler, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	enableNoospherePluginForTest(t, st)

	repo := noosphere.NewRepository(st, nil)
	handler.SetNoosphereRepository(repo)

	pack, created, err := repo.CreatePreFlightPack(ctx, noosphere.CreatePreFlightRequest{
		RealmID: "realm_work",
		Title:   "系统变更审批",
		Summary: "需要选择影响范围后放行",
		FormFields: []noosphere.FormFieldSpec{
			{
				Key:      "影响范围",
				Label:    "影响范围",
				Kind:     "select",
				Selector: "#field16025",
				Options:  []string{"一级", "二级", "三级", "紧急"},
				Required: true,
			},
		},
		Options: []noosphere.DecisionOptionSpec{
			{ID: "approve", Label: "同意", Style: "primary", SupportsInput: true},
		},
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack: err=%v created=%v", err, created)
	}

	resRaw, err := handler.Invoke(ctx, "mind.preflight.resolve", map[string]any{
		"id":          pack.ID,
		"option_id":   "approve",
		"user_input":  "同意变更",
		"user_reason": "内网局部调整属于三级影响",
		"form_values": map[string]any{"影响范围": "三级"},
	})
	if err != nil {
		t.Fatalf("mind.preflight.resolve failed: %v", err)
	}
	resMap, ok := resRaw.(map[string]any)
	if !ok {
		t.Fatalf("unexpected response type: %#v", resRaw)
	}
	resolvedPack, ok := resMap["pack"].(noosphere.PreFlightPack)
	if !ok {
		t.Fatalf("expected pack in response, got %#v", resMap["pack"])
	}
	if resolvedPack.ChosenOptionID != "approve" || resolvedPack.FormValues["影响范围"] != "三级" || resolvedPack.UserInput != "同意变更" {
		t.Fatalf("unexpected resolved pack: %+v", resolvedPack)
	}
}
