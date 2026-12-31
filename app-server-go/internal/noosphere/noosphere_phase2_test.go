package noosphere

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func openPhase2TestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "noosphere_p2.db"))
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

func TestMindCapsuleSectionBudgetsPreservePinnedMemoriesAndClosingTag(t *testing.T) {
	st := openPhase2TestStore(t)
	repo := NewRepository(st, nil)
	ctx := context.Background()

	// Seed rich data matching a full real-world work realm (10 long principles, 14 entities, 8 memories incl. pinned)
	principles := make([]Principle, 0, 10)
	for i := 1; i <= 10; i++ {
		cat := "heuristic"
		if i <= 3 {
			cat = "redline"
		}
		principles = append(principles, Principle{
			RealmID:    "realm_work",
			Category:   cat,
			Title:      fmt.Sprintf("核心架构原则%d", i),
			Statement:  fmt.Sprintf("这是第 %d 条非常详细的架构与治理原则说明，强调在落地实施过程中必须严守安全红线、避免过度设计、保持系统高可用与可回滚能力，并同步所有关键干系人。", i),
			Confidence: 0.95,
			Active:     true,
		})
	}
	entities := make([]BatchEntityInput, 0, 14)
	for i := 1; i <= 14; i++ {
		entities = append(entities, BatchEntityInput{
			Ref:        fmt.Sprintf("ent:%d", i),
			Kind:       "project",
			Name:       fmt.Sprintf("重点项目节点%d", i),
			Summary:    fmt.Sprintf("负责集团级核心平台模块 %d 的研发架构评审、信创改造、安全整改与跨部门里程碑推进工作。", i),
			Importance: 4,
		})
	}
	memories := []BatchMemoryInput{
		{
			Kind:       "decision",
			Title:      "置顶拍板：管理端绝不外露红线",
			Content:    "明确可信空间与数管平台管理端严禁对公网开放，仅允许堡垒机与内网专线接入，此为 L1 不可妥协底线。",
			Impact:     "high",
			OccurredAt: "2026-12-06T09:00:00Z",
			Pinned:     true,
		},
		{
			Kind:       "decision",
			Title:      "置顶拍板：初期暂不拉双专线",
			Content:    "于总拍板初期优先复用国资云现有链路，待流量与监管要求明确后再评估双专线扩容。",
			Impact:     "high",
			OccurredAt: "2026-12-07T09:00:00Z",
			Pinned:     true,
		},
	}
	for i := 1; i <= 6; i++ {
		memories = append(memories, BatchMemoryInput{
			Kind:       "event",
			Title:      fmt.Sprintf("常规进度同步%d", i),
			Content:    fmt.Sprintf("记录第 %d 次周例会进度对齐与非阻塞项跟进。", i),
			Impact:     "medium",
			OccurredAt: fmt.Sprintf("2026-12-0%dT09:00:00Z", i),
		})
	}

	if _, err := repo.BatchUpsert(ctx, BatchRequest{
		DefaultRealmID: "realm_work",
		Identity: &Identity{
			OwnerName:  "郭路伟",
			Tagline:    "中后台架构小组长",
			VoiceStyle: "结论先行，务实抓大放小",
			CoreValues: []string{"L1红线绝不妥协", "L2落地顺手调"},
		},
		Entities:   entities,
		Principles: principles,
		Memories:   memories,
	}); err != nil {
		t.Fatalf("BatchUpsert: %v", err)
	}

	for _, capLimit := range []int{1800, 2200} {
		res, err := repo.BuildMindCapsule(ctx, CapsuleOptions{
			RealmID:  "realm_work",
			MaxChars: capLimit,
		})
		if err != nil {
			t.Fatalf("BuildMindCapsule(%d): %v", capLimit, err)
		}
		if res.CharCount > capLimit {
			t.Fatalf("capLimit=%d: CharCount=%d exceeded budget", capLimit, res.CharCount)
		}
		if !strings.HasSuffix(res.Text, capsuleClosingTag) {
			t.Fatalf("capLimit=%d: closing tag truncated! tail=%q", capLimit, trimRunes(res.Text[max(0, len(res.Text)-60):], 60))
		}
		for _, wantSection := range []string{"[核心原则与判断尺度]", "[关联关键存在与角色]", "[近期重要拍板与记忆]"} {
			if !strings.Contains(res.Text, wantSection) {
				t.Fatalf("capLimit=%d: missing section %s in capsule:\n%s", capLimit, wantSection, res.Text)
			}
		}
		if !strings.Contains(res.Text, "置顶拍板：管理端绝不外露红线") {
			t.Fatalf("capLimit=%d: pinned memory was dropped!\n%s", capLimit, res.Text)
		}
		if res.PrincipleCount == 0 || res.EntityCount == 0 || res.MemoryCount == 0 {
			t.Fatalf("capLimit=%d: expected non-zero counts, got P=%d E=%d M=%d", capLimit, res.PrincipleCount, res.EntityCount, res.MemoryCount)
		}
	}
}

func TestMindCapsuleOneHopRelationDiffusion(t *testing.T) {
	st := openPhase2TestStore(t)
	repo := NewRepository(st, nil)
	ctx := context.Background()

	if _, err := repo.BatchUpsert(ctx, BatchRequest{
		DefaultRealmID: "realm_work",
		Entities: []BatchEntityInput{
			{Ref: "org:life_ins", Kind: "org", Name: "国联人寿", Summary: "集团核心保险子公司", Importance: 2},
			{Ref: "proj:dms", Kind: "project", Name: "数据管理系统", Summary: "集团监管数据报送核心系统", Importance: 3},
			{Ref: "proj:tds", Kind: "project", Name: "可信数据空间", Summary: "集团跨域数据流通基础设施", Importance: 3},
			{Ref: "proj:noise", Kind: "project", Name: "无关测试系统", Summary: "高权重但与本次问题无关", Importance: 5},
		},
		Relations: []BatchRelationInput{
			{From: "org:life_ins", To: "proj:dms", Rel: "uses", Label: "监管报送依赖", Weight: 5, Note: "11.11曾触发监管停报风险"},
			{From: "org:life_ins", To: "proj:tds", Rel: "pilot", Label: "首批试点单位", Weight: 4, Note: "年底4家子公司跨云联调"},
		},
		Memories: []BatchMemoryInput{
			{
				Kind:       "event",
				Title:      "数管 11.11 监管停报复盘",
				Content:    "因历史接口字段变更未同步导致报送异常，要求后续变更必须提前2个工作日走评审。",
				Impact:     "high",
				OccurredAt: "2026-11-11T10:00:00Z",
				EntityRefs: []string{"proj:dms"},
			},
			{
				Kind:       "milestone",
				Title:      "可信空间试点联调窗口",
				Content:    "12月底安排子公司完成跨云专线接入与实跑验证。",
				Impact:     "high",
				OccurredAt: "2026-12-04T10:00:00Z",
				EntityRefs: []string{"proj:tds"},
			},
		},
	}); err != nil {
		t.Fatalf("BatchUpsert: %v", err)
	}

	res, err := repo.BuildMindCapsule(ctx, CapsuleOptions{
		RealmID:      "realm_work",
		Query:        "国联人寿近期需要重点关注什么风险？",
		MaxChars:     2200,
		IncludeItems: true,
	})
	if err != nil {
		t.Fatalf("BuildMindCapsule: %v", err)
	}
	if res.RelationCount < 2 {
		t.Fatalf("expected >=2 1-hop diffused relations, got %d; text:\n%s", res.RelationCount, res.Text)
	}
	for _, want := range []string{"[关键关系脉络]", "监管报送依赖", "首批试点单位", "数据管理系统", "可信数据空间", "11.11 监管停报"} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("expected 1-hop diffusion to include %q in capsule:\n%s", want, res.Text)
		}
	}
}

func TestAssimilateAutoRealmsAndSessionNoiseFiltering(t *testing.T) {
	st := openPhase2TestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	repo := NewRepository(st, func() time.Time { return now })
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	// Register a company-tagged project & two recent sessions: one pure noise, one real decision
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "local-agy", "name": "Agy", "kind": "antigravity", "status": "ready"}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	projRow, err := st.UpsertProject(ctx, map[string]any{
		"source_id":    "local-agy",
		"project_id":   "opscore",
		"project_name": "OpsCore",
		"workspace":    "/work/opscore",
		"updated_at":   now.Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":           "sess-noise",
		"agent_id":     "local-agy",
		"title":        "排查构建报错",
		"status":       "idle",
		"workspace":    "/work/opscore",
		"project_name": "OpsCore",
		"updated_at":   now.Add(-1 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert noise session: %v", err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":           "sess-decision",
		"agent_id":     "local-agy",
		"title":        "可信空间安全红线定调",
		"status":       "idle",
		"workspace":    "/work/opscore",
		"project_name": "OpsCore",
		"updated_at":   now.Add(-30 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert decision session: %v", err)
	}
	// Tag project OpsCore with "公司"
	pKey, _ := projRow["id"].(string)
	if _, _, _, err := st.SetProjectTags(ctx, pKey, "opscore", "local-agy", "", "/work/opscore", []string{"公司"}); err != nil {
		t.Fatalf("SetProjectTags: %v", err)
	}

	repo.SetMessageReader(func(_ context.Context, _, sessionID string, _ int) ([]map[string]any, error) {
		if sessionID == "sess-noise" {
			return []map[string]any{
				{"role": "user", "kind": "message", "text": "好的"},
				{"role": "assistant", "kind": "message", "text": "panic: runtime error\ngoroutine 1 [running]:\nexit status 2"},
				{"role": "user", "kind": "message", "text": "收到"},
			}, nil
		}
		return []map[string]any{
			{"role": "user", "kind": "message", "text": "帮我确认一下可信空间管理端上线方案，我们拍板管理端绝不外露，其余小配置落地顺手调。"},
			{"role": "assistant", "kind": "message", "text": "结论已明确：\n1. 管理端绝不外露作为L1红线固化；\n2. 其余非关键端口配置归入L2落地顺手调。"},
			{"role": "user", "kind": "message", "text": "好的谢谢"},
		}, nil
	})

	created, realms, err := repo.AssimilateAutoRealms(ctx, nil)
	if err != nil {
		t.Fatalf("AssimilateAutoRealms: %v", err)
	}
	// Raw multi-turn sessions must NEVER be scraped into out-of-context Go heuristic
	// ("关键指令：.../结论要点：...") proposals; full-context distillation belongs strictly
	// to each Realm's Flagship Agent nightly consolidation schedule.
	if created != 0 {
		t.Fatalf("expected 0 raw-session heuristic proposals, got %d (realms=%v)", created, realms)
	}
	props, err := repo.ListProposals(ctx, "realm_work", "pending")
	if err != nil || len(props) != 0 {
		t.Fatalf("expected 0 pending raw-session proposals in realm_work, got %d err=%v", len(props), err)
	}
	meta, _ := repo.GetMeta(ctx)
	if meta.LastAutoRunAt == "" || meta.LastAssimilatedAt == "" {
		t.Fatalf("expected meta.LastAutoRunAt and LastAssimilatedAt to be updated: %+v", meta)
	}
}

func TestMirrorSensitiveRealmBlocksUnmaskedExternalLLM(t *testing.T) {
	st := openPhase2TestStore(t)
	ctx := context.Background()
	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "管理端绝不外露",
		Statement:  "管理端禁止公网暴露",
		Confidence: 0.95,
		Active:     true,
	})

	// Configure a public unmasked external provider as default helper LLM
	if _, _, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:           "ext-openai",
		Name:         "External OpenAI",
		Protocol:     "openai",
		BaseURL:      "https://api.openai.com/v1",
		APIKey:       strPtr("sk-test-123456"),
		Models:       []string{"gpt-4o"},
		SetAsDefault: true,
		DefaultModel: "gpt-4o",
	}); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}

	externalCalls := 0
	mockClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			externalCalls++
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"外部模型已按你的红线给出建议"}}]}`)),
			}, nil
		}),
	}

	// 1. Without AllowExternalLLM -> MUST block external unmasked call on realm_work & stay local
	res1, err := repo.Mirror(ctx, mockClient, MirrorRequest{
		RealmID: "realm_work",
		Prompt:  "管理端能不能临时开个公网端口方便联调？",
	})
	if err != nil {
		t.Fatalf("Mirror guarded: %v", err)
	}
	if externalCalls != 0 {
		t.Fatalf("expected 0 external calls when blocked by sensitive realm guardrail, got %d", externalCalls)
	}
	if !res1.SecurityBlockedExternal || res1.Mode != "local" || res1.SecurityChannel != "external_unmasked" || res1.SecurityWarning == "" {
		t.Fatalf("unexpected guarded mirror response: %+v", res1)
	}

	// 2. With explicit AllowExternalLLM: true -> allowed to invoke external LLM
	res2, err := repo.Mirror(ctx, mockClient, MirrorRequest{
		RealmID:          "realm_work",
		Prompt:           "管理端能不能临时开个公网端口方便联调？",
		AllowExternalLLM: true,
	})
	if err != nil {
		t.Fatalf("Mirror allowed: %v", err)
	}
	if externalCalls != 1 || res2.Mode != "llm" || res2.SecurityBlockedExternal {
		t.Fatalf("expected explicit opt-in to call external LLM once, calls=%d mode=%s blocked=%v", externalCalls, res2.Mode, res2.SecurityBlockedExternal)
	}
}

func strPtr(s string) *string { return &s }
