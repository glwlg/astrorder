package noosphere

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/store"
)

func openTestNoosphereStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "noosphere_refine.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SetPreference(context.Background(), store.PrefPluginsEnabled, map[string]any{
		PluginID: true,
	}, true); err != nil {
		_ = st.Close()
		t.Fatalf("enable %s: %v", PluginID, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestAssimilateNoiseFiltersAndArchivedMeetingDedupe(t *testing.T) {
	ctx := context.Background()
	st := openTestNoosphereStore(t)
	now := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)

	msgMap := map[string][]map[string]any{
		"agy::s-steward": {
			{"role": "user", "kind": "message", "text": "我这里的天气怎么样呢？"},
			{"role": "assistant", "kind": "message", "text": "今天晴转多云，建议合理安排出行计划并注意保暖。"},
		},
		"agy::s-meta": {
			{"role": "user", "kind": "message", "text": "帮我看看 OrreryConstellation 星体档案抽屉里的 linked_paths 和 attributes 怎么展示"},
			{"role": "assistant", "kind": "message", "text": "建议在识海星图右侧抽屉增加 linked_paths 一键复制，并确定保持摘要简洁。"},
		},
		"agy::s-real": {
			{"role": "user", "kind": "message", "text": "数管系统二开评审最终拍板：上线前必须通过安全基线验收，否则不允许切流量。"},
			{"role": "assistant", "kind": "message", "text": "已确认定调：数管系统二开验收以安全基线为硬红线，暂不接受先上线后补齐。"},
		},
	}

	repo := NewRepository(st, func() time.Time { return now })
	repo.SetMessageReader(
		func(_ context.Context, agentID, sessionID string, _ int) ([]map[string]any, error) {
			return msgMap[agentID+"::"+sessionID], nil
		},
	)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	// Register projects & realm_work tag "公司"
	_, _ = st.UpsertProject(ctx, map[string]any{
		"source_id": "local", "agent_id": "agy", "project_id": "p-shihai",
		"project_name": "识海", "workspace": "/ws/shihai", "updated_at": now.Format(time.RFC3339),
	})
	_, _ = st.UpsertProject(ctx, map[string]any{
		"source_id": "local", "agent_id": "agy", "project_id": "p-shuguan",
		"project_name": "数管系统", "workspace": "/ws/shuguan", "updated_at": now.Format(time.RFC3339),
	})
	_, _, _, _ = st.SetProjectTags(ctx, "project:local\x00p-shihai", "p-shihai", "local", "", "/ws/shihai", []string{"公司"})
	_, _, _, _ = st.SetProjectTags(ctx, "project:local\x00p-shuguan", "p-shuguan", "local", "", "/ws/shuguan", []string{"公司"})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-steward", "agent_id": "agy", "title": "识海化身 · 识海",
		"project_id": "p-shihai", "project_name": "识海", "workspace": "/ws/shihai",
		"status": "idle", "updated_at": now.Format(time.RFC3339),
	})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-meta", "agent_id": "agy", "title": "工作",
		"project_id": "p-shihai", "project_name": "识海", "workspace": "/ws/shihai",
		"status": "idle", "updated_at": now.Format(time.RFC3339),
	})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-real", "agent_id": "agy", "title": "数管二开验收评审",
		"project_id": "p-shuguan", "project_name": "数管系统", "workspace": "/ws/shuguan",
		"status": "idle", "updated_at": now.Format(time.RFC3339),
	})
	_ = st.SetPreference(ctx, "concierge:settings", map[string]any{
		"steward_session_key": "agy::s-steward",
	}, true)

	// Add 2 meetings: one already manually archived into Noosphere memories (same provenance.source_id), one fresh
	_ = st.SetPreference(ctx, meetings.PrefMeetingsRecords, []meetings.MeetingRecord{
		{
			ID:         "mtg-archived-1",
			Title:      "数管11.17双周报摸底",
			Summary:    "已手工归档的会议纪要",
			Decisions:  []string{"滴普二开限期追平进度"},
			ProjectKey: "p-shuguan",
			CreatedAt:  now.Format(time.RFC3339),
			UpdatedAt:  now.Format(time.RFC3339),
		},
		{
			ID:         "mtg-fresh-2",
			Title:      "可信空间专线评审会",
			Summary:    "讨论初期专线部署策略",
			Decisions:  []string{"初期先走单链路验证"},
			ProjectKey: "p-shuguan",
			CreatedAt:  now.Format(time.RFC3339),
			UpdatedAt:  now.Format(time.RFC3339),
		},
	}, true)
	if _, err := repo.AddMemory(ctx, Memory{
		RealmID:    "realm_work",
		Kind:       "decision",
		Title:      "数管系统11.17双周报摸底（手工归档）",
		Content:    "已手工沉淀的完整纪要",
		Impact:     "high",
		OccurredAt: now.Format(time.RFC3339),
		Provenance: Provenance{SourceType: "meeting", SourceID: "mtg-archived-1", SourceTitle: "数管11.17双周报摸底"},
	}); err != nil {
		t.Fatalf("AddMemory: %v", err)
	}

	res, err := repo.Assimilate(ctx, AssimilateRequest{RealmID: "realm_work", Since: "48h", Limit: 20})
	if err != nil {
		t.Fatalf("Assimilate: %v", err)
	}

	var titles []string
	for _, p := range res.Proposals {
		titles = append(titles, p.Title)
		if strings.Contains(p.Title, "识海化身") || strings.Contains(p.Summary, "天气") {
			t.Fatalf("expected avatar/weather chatter to be filtered out, got proposal: %+v", p)
		}
		if p.Provenance.SourceID == "agy::s-meta" {
			t.Fatalf("expected meta-noosphere conversation to be filtered out, got proposal: %+v", p)
		}
		if p.Provenance.SourceID == "mtg-archived-1" {
			t.Fatalf("expected already-archived meeting mtg-archived-1 to be skipped, got proposal: %+v", p)
		}
	}

	joined := strings.Join(titles, " | ")
	if strings.Contains(joined, "数管二开验收评审") {
		t.Fatalf("raw session transcripts must NOT be scraped into fragment proposals by Go Assimilate; got proposals: %v", titles)
	}
	if !strings.Contains(joined, "可信空间专线评审会") {
		t.Fatalf("expected fresh meeting to be assimilated, got proposals: %v", titles)
	}
}

func TestDreamerFiltersBroadRollCallAndWeakPersonPairs(t *testing.T) {
	ctx := context.Background()
	st := openTestNoosphereStore(t)
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	repo := NewRepository(st, func() time.Time { return now })
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	addEnt := func(kind, name string) Entity {
		e, err := repo.UpsertEntity(ctx, Entity{RealmID: "realm_work", Kind: kind, Name: name, Importance: 4})
		if err != nil {
			t.Fatalf("UpsertEntity %s: %v", name, err)
		}
		return e
	}
	pCheng := addEnt("person", "程总")
	pYang := addEnt("person", "杨阳")
	pHua := addEnt("person", "华铭")
	pGao := addEnt("person", "高磊")
	pLi := addEnt("person", "李总")
	projX := addEnt("project", "可信数据空间")

	// 1. Broad 5-person methodology memory repeated 3 times -> MUST NOT explode pairwise person links
	for i := 0; i < 3; i++ {
		_, _ = repo.AddMemory(ctx, Memory{
			RealmID:   "realm_work",
			Kind:      "insight",
			Title:     "全体例会方法论总结",
			Content:   "群组复盘记录",
			EntityIDs: []string{pCheng.ID, pYang.ID, pHua.ID, pGao.ID, pLi.ID},
		})
	}
	// 2. Weak 2-memory person<->person co-occurrence -> MUST NOT generate link (requires >= 3 focused)
	for i := 0; i < 2; i++ {
		_, _ = repo.AddMemory(ctx, Memory{
			RealmID:   "realm_work",
			Kind:      "event",
			Title:     "偶发碰头",
			Content:   "简单同步一次进度",
			EntityIDs: []string{pHua.ID, pGao.ID},
		})
	}
	// 3. Focused 2-memory person<->project co-occurrence -> SHOULD generate link
	for i := 0; i < 2; i++ {
		_, _ = repo.AddMemory(ctx, Memory{
			RealmID:   "realm_work",
			Kind:      "decision",
			Title:     "可信空间推进会",
			Content:   "杨阳负责可信数据空间专项跟进",
			EntityIDs: []string{pYang.ID, projX.ID},
		})
	}

	run, err := repo.RunDreamCycle(ctx, nil, DreamRunRequest{RealmID: "realm_work", Trigger: "manual"})
	if err != nil {
		t.Fatalf("RunDreamCycle: %v", err)
	}

	var relTitles []string
	for _, p := range run.Proposals {
		if p.Kind != "relation" {
			continue
		}
		relTitles = append(relTitles, p.Title)
		if strings.Contains(p.Title, "程总") || strings.Contains(p.Title, "华铭") || strings.Contains(p.Title, "高磊") {
			t.Fatalf("unexpected noisy person-to-person relation proposal: %+v", p)
		}
	}
	if len(relTitles) != 1 || !strings.Contains(relTitles[0], "杨阳") || !strings.Contains(relTitles[0], "可信数据空间") {
		t.Fatalf("expected exactly 1 focused person<->project relation proposal, got: %v", relTitles)
	}
}

func TestDreamerAndAssimilateFilterPreFlightLogsAndCodingRecaps(t *testing.T) {
	ctx := context.Background()
	st := openTestNoosphereStore(t)
	now := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	repo := NewRepository(st, func() time.Time { return now })
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	// 1. Coding delivery / git commit / SQL rollout recaps MUST be filtered out by extractSessionSignal
	if _, ok := extractSessionSignal("OpsCore", "制作宣传视频", []map[string]any{
		{"role": "user", "text": "提交代码并整理变更清单"},
		{"role": "assistant", "text": "- **提交信息**：`feat(page-guide): 扩展六大核心模块使用说明按钮与模块级上传权限`\n- 后端模块权限与测试：[pageguide.go](file:///home/luwei/workspace/OpsCore/backend/pageguide.go)"},
	}); ok {
		t.Fatalf("expected git commit / file link recap to be filtered as coding delivery noise")
	}
	if _, ok := extractSessionSignal("", "统一监控", []map[string]any{
		{"role": "user", "text": "整理上线步骤"},
		{"role": "assistant", "text": "1. **在 CI 镜像滚动上线前，先在数据库管理工具中按顺序执行以下仓库内 SQL（不在 K8s 服务器执行）：**\n2. **上线同步**：\n3. **上线后使用**："},
	}); ok {
		t.Fatalf("expected CI/SQL rollout checklist to be filtered as coding delivery noise")
	}

	// 2. Empty project name MUST NEVER produce "[] 标题" and raw markdown links MUST be stripped
	sig, ok := extractSessionSignal("", "季度架构决策", []map[string]any{
		{"role": "user", "text": "拍板决定：新平台统一走脱敏网关，绝不直连外网模型"},
		{"role": "assistant", "text": "已确认 **安全红线**：详见 [方案文档](file:///home/user/doc.md) 与 `核心边界` 原则。"},
	})
	if !ok {
		t.Fatalf("expected real strategic decision to be kept")
	}
	if strings.HasPrefix(sig.Title, "[]") {
		t.Fatalf("title must never have empty brackets: %q", sig.Title)
	}
	if strings.Contains(sig.Body, "**") || strings.Contains(sig.Body, "file:///") || strings.Contains(sig.Body, "`") {
		t.Fatalf("body must strip raw markdown and file URIs, got: %q", sig.Body)
	}

	// 3. System / PreFlight audit memories MUST NOT produce bogus latent cross-entity relations
	ePerson, _ := repo.UpsertEntity(ctx, Entity{RealmID: "realm_work", Kind: "person", Name: "工程师甲", Importance: 4})
	eSystem, _ := repo.UpsertEntity(ctx, Entity{RealmID: "realm_work", Kind: "system", Name: "多引擎路由配置", Importance: 4})
	for i := 0; i < 3; i++ {
		_, _ = repo.AddMemory(ctx, Memory{
			RealmID:    "realm_work",
			Kind:       "decision",
			Title:      "预审结论（批准放行）：网页哨兵 · 待审批接口监听",
			Content:    "工程师甲 与 多引擎路由配置 在自动预审中命中规则",
			EntityIDs:  []string{ePerson.ID, eSystem.ID},
			Provenance: Provenance{SourceType: "preflight"},
		})
	}
	run, err := repo.RunDreamCycle(ctx, nil, DreamRunRequest{RealmID: "realm_work", Trigger: "manual"})
	if err != nil {
		t.Fatalf("RunDreamCycle: %v", err)
	}
	for _, p := range run.Proposals {
		if p.Kind == "relation" {
			t.Fatalf("system/preflight audit memories must NOT generate latent relations, got: %+v", p)
		}
	}
}

func TestCapsuleHeaderBudgetKeepsFourCoreValuesIntact(t *testing.T) {
	ctx := context.Background()
	st := openTestNoosphereStore(t)
	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	values := []string{
		"结论先行与边界清晰",
		"重架构安全与可维护性",
		"务实推进不因小问题卡停",
		"不替他人越权拍板且留痕",
	}
	if _, err := repo.SaveIdentity(ctx, Identity{
		OwnerName:  "郭路伟",
		Tagline:    "中后台架构小组长",
		VoiceStyle: "结论先行，务实直接",
		CoreValues: values,
	}); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:   "realm_work",
		Category:  "redline",
		Title:     "管理端不外露",
		Statement: "严禁暴露公网",
	})

	capRes, err := repo.BuildMindCapsule(ctx, CapsuleOptions{RealmID: "realm_work"})
	if err != nil {
		t.Fatalf("BuildMindCapsule: %v", err)
	}
	if !strings.Contains(capRes.Text, "不替他人越权拍板且留痕") {
		t.Fatalf("expected 4th core value to remain intact in default capsule, got:\n%s", capRes.Text)
	}
}

func TestEntityReplaceLinkedPathsAndAttributes(t *testing.T) {
	ctx := context.Background()
	st := openTestNoosphereStore(t)
	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	ent, err := repo.UpsertEntity(ctx, Entity{
		RealmID:     "realm_work",
		Kind:        "system",
		Name:        "数管系统",
		LinkedPaths: []string{`P:\OneDrive\数管`, `/ws/shuguan`},
		Attributes:  map[string]any{"厂商": "滴普科技", "状态": "在产二开"},
	})
	if err != nil {
		t.Fatalf("initial UpsertEntity: %v", err)
	}
	// Additive update preserves existing paths & attributes
	updated, err := repo.UpsertEntity(ctx, Entity{
		ID:          ent.ID,
		RealmID:     "realm_work",
		Kind:        "system",
		Name:        "数管系统",
		LinkedPaths: []string{`/ws/shuguan-docs`},
	})
	if err != nil {
		t.Fatalf("additive UpsertEntity: %v", err)
	}
	if len(updated.LinkedPaths) != 3 || updated.Attributes["厂商"] != "滴普科技" {
		t.Fatalf("expected additive merge to preserve existing paths/attrs, got %+v", updated)
	}

	// Explicit UI replacement removes deleted path and attribute cleanly
	replaced, err := repo.UpsertEntity(ctx, Entity{
		ID:                 ent.ID,
		RealmID:            "realm_work",
		Kind:               "system",
		Name:               "数管系统",
		LinkedPaths:        []string{`P:\OneDrive\数管`},
		Attributes:         map[string]any{"厂商": "滴普科技"},
		ReplaceLinkedPaths: true,
		ReplaceAttributes:  true,
	})
	if err != nil {
		t.Fatalf("replace UpsertEntity: %v", err)
	}
	if len(replaced.LinkedPaths) != 1 || replaced.LinkedPaths[0] != `P:\OneDrive\数管` {
		t.Fatalf("expected replaced LinkedPaths, got %+v", replaced.LinkedPaths)
	}
	if len(replaced.Attributes) != 1 || replaced.Attributes["厂商"] != "滴普科技" {
		t.Fatalf("expected replaced Attributes, got %+v", replaced.Attributes)
	}
	if replaced.ReplaceLinkedPaths || replaced.ReplaceAttributes {
		t.Fatalf("expected transient replace flags to be cleared before save")
	}
}
