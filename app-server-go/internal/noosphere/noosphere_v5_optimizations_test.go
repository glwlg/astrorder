package noosphere

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/store"
)

func openV5TestRepo(t *testing.T) (*Repository, *Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "noosphere_v5.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := NewHandler(Options{Store: st})
	return h.repo, h, st
}

func TestWebSentinelRuleNamePreFlightAndReconcile(t *testing.T) {
	repo, h, _ := openV5TestRepo(t)
	ctx := context.Background()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}

	// Mount the Web Sentinel rule explicitly onto realm_work
	if _, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:      "realm_work",
		ConnectorID:  "web_sentinel",
		ResourceID:   "rule_oa_1",
		ResourceName: "OA待审批监控",
		Enabled:      true,
	}); err != nil {
		t.Fatalf("mount web_sentinel rule: %v", err)
	}

	// Real websentinel payload uses `rule_name` and `source` (no `title` or `kind`)
	pack, created := h.HandleSensoryEvent(ctx, &store.Event{
		ID:   "ev_oa_1",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"id":           "ws_001",
			"rule_name":    "OA待审批监控",
			"source":       "extension",
			"summary":      "新增：包桢-数字化管理系统版本更新申请",
			"auth_expired": false,
		},
	})
	if !created {
		t.Fatalf("expected OA rule_name event to create PreFlightPack")
	}
	if !strings.Contains(pack.Title, "OA待审批监控") {
		t.Fatalf("expected pack title to retain rule_name, got %q", pack.Title)
	}

	// Auth-expired events must NOT pollute OA pre-flight packs
	if _, createdAuth := h.HandleSensoryEvent(ctx, &store.Event{
		ID:   "ev_oa_auth",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"id":           "ws_auth",
			"rule_name":    "OA待审批监控",
			"summary":      "登录态失效",
			"auth_expired": true,
		},
	}); createdAuth {
		t.Fatalf("expected auth_expired event to be skipped")
	}

	// Reconcile when ticket is removed from OA
	dismissed, err := repo.ReconcilePreFlightPacks(ctx, "realm_work", "oa_sentinel", []string{"其他在途审批"}, "用户已删除工单")
	if err != nil {
		t.Fatalf("ReconcilePreFlightPacks: %v", err)
	}
	if dismissed != 1 {
		t.Fatalf("expected 1 dismissed stale OA pack, got %d", dismissed)
	}
	pending, _ := repo.ListPreFlightPacks(ctx, "realm_work", "pending")
	if len(pending) != 0 {
		t.Fatalf("expected 0 pending packs after reconcile, got %d", len(pending))
	}
}

func TestCapsuleIncludesLinkedPathsAndGuaranteedVoicePrinciples(t *testing.T) {
	repo, _, _ := openV5TestRepo(t)
	ctx := context.Background()

	// Seed 9 redlines/boundaries + 2 voice principles
	for i := 0; i < 9; i++ {
		_, err := repo.UpsertPrinciple(ctx, Principle{
			RealmID:    "realm_work",
			Category:   "redline",
			Title:      "硬底线规则" + string(rune('A'+i)),
			Statement:  "这是必须守住的技术架构、安全合规与在产变更红线要求。",
			Confidence: 0.95,
			Active:     true,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "voice",
		Title:      "熟人与团队内部口语直给风",
		Statement:  "给熟人及团队发消息口语直给，禁官腔和加粗标题。",
		Confidence: 0.92,
		Active:     true,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = repo.UpsertEntity(ctx, Entity{
		RealmID:     "realm_work",
		Kind:        "project",
		Name:        "国联可信数据空间",
		Summary:     "集团可信数据空间建设期项目。",
		Importance:  5,
		SourceRef:   "sys:kexin",
		LinkedPaths: []string{"/home/luwei/workspace/glgc/pm/01-可信数据空间/项目档案与台账.md"},
		Attributes: map[string]any{
			"onedrive_root_win": `C:\Users\luwei\OneDrive\4. 可信空间`,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := repo.BuildMindCapsule(ctx, CapsuleOptions{
		RealmID:  "realm_work",
		Query:    "可信空间",
		MaxChars: 2200,
	})
	if err != nil {
		t.Fatalf("BuildMindCapsule: %v", err)
	}
	if !strings.Contains(res.Text, "熟人与团队内部口语直给风") {
		t.Fatalf("expected active voice principle to be guaranteed in capsule, got:\n%s", res.Text)
	}
	if !strings.Contains(res.Text, "/home/luwei/workspace/glgc/pm/01-可信数据空间") {
		t.Fatalf("expected directly matched entity's linked_paths in capsule, got:\n%s", res.Text)
	}
}

func TestEntityAttributesShallowMergeAndDetailLookup(t *testing.T) {
	repo, _, _ := openV5TestRepo(t)
	ctx := context.Background()

	ent, err := repo.UpsertEntity(ctx, Entity{
		RealmID:   "realm_work",
		Kind:      "person",
		Name:      "万亚磊",
		SourceRef: "person:wyl",
		Attributes: map[string]any{
			"org":          "无锡数据集团",
			"onedrive_dir": "/mnt/c/kexin",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Partial update should shallow-merge without wiping existing attributes
	updated, err := repo.UpsertEntity(ctx, Entity{
		ID:      ent.ID,
		RealmID: "realm_work",
		Kind:    "person",
		Name:    "万亚磊",
		Attributes: map[string]any{
			"tone_profile": "familiar",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Attributes["org"] != "无锡数据集团" || updated.Attributes["tone_profile"] != "familiar" {
		t.Fatalf("expected shallow merge to preserve org and add tone_profile, got %#v", updated.Attributes)
	}

	detail, err := repo.GetEntityDetail(ctx, "realm_work", "person:wyl")
	if err != nil {
		t.Fatalf("GetEntityDetail: %v", err)
	}
	if detail.Entity.ID != ent.ID {
		t.Fatalf("expected entity ID %s, got %s", ent.ID, detail.Entity.ID)
	}
}

func TestStyleDNAFamiliarRoleAndVoiceSamples(t *testing.T) {
	repo, _, _ := openV5TestRepo(t)
	ctx := context.Background()

	_, _ = repo.UpsertEntity(ctx, Entity{
		RealmID:    "realm_work",
		Kind:       "person",
		Name:       "郭路伟",
		IsSelf:     true,
		Attributes: map[string]any{"employer": "无锡数据集团有限公司"},
	})
	_, _ = repo.UpsertEntity(ctx, Entity{
		RealmID:    "realm_work",
		Kind:       "person",
		Name:       "万亚磊",
		Summary:    "无锡数据集团乙方技术对接人（与郭路伟较熟，沟通口语直给不客套）",
		Attributes: map[string]any{"employer": "无锡数据集团有限公司"},
	})

	sample, err := repo.AddVoiceSample(ctx, VoiceSample{
		RealmID:      "realm_work",
		TargetName:   "万亚磊",
		AudienceRole: "familiar",
		Channel:      "wechat",
		SampleText:   "1. 复用本地到国资云专线这个方案，你跟国资云确认的同时也要找华铭确认\n2. 增配服务器清单梳理好发我，昨天主要这两件事跟进一下",
	})
	if err != nil {
		t.Fatalf("AddVoiceSample: %v", err)
	}
	if sample.AudienceRole != "familiar" {
		t.Fatalf("expected familiar role, got %q", sample.AudienceRole)
	}

	draft, err := repo.DraftGhostwrite(ctx, nil, GhostwriteRequest{
		RealmID:    "realm_work",
		TargetName: "万亚磊",
		Intent:     "确认国资云专线复用进展和服务器清单",
	}, nil)
	if err != nil {
		t.Fatalf("DraftGhostwrite: %v", err)
	}
	if draft.InferredRole != "familiar" {
		t.Fatalf("expected万亚磊 to infer familiar role (not harsh vendor), got %q", draft.InferredRole)
	}
	if len(draft.MatchedSamples) != 1 {
		t.Fatalf("expected 1 matched owner voice sample, got %d", len(draft.MatchedSamples))
	}
}

func TestDelegatedOpenLoopsModeAndMemorySupersedeAndBatchResolve(t *testing.T) {
	repo, _, _ := openV5TestRepo(t)
	ctx := context.Background()

	// 1. Memory supersede chain hides stale fact from capsule and Graph-RAG
	oldMem, err := repo.Capture(ctx, CaptureRequest{
		RealmID:   "realm_work",
		Kind:      "decision",
		Title:     "旧结论：过天涯负责可信空间日常实施",
		Content:   "日常实施问题找过天涯对接。",
		Pinned:    true,
		SourceRef: "mem:old_gty",
	})
	if err != nil {
		t.Fatal(err)
	}
	newMem, err := repo.Capture(ctx, CaptureRequest{
		RealmID:          "realm_work",
		Kind:             "decision",
		Title:            "纠偏：可信空间业务归于丹丽，过天涯仅代走合同",
		Content:          "于丹丽为真实业务负责，过天涯主责国联AI，日常实施不找过天涯。",
		Pinned:           true,
		SourceRef:        "mem:new_gty",
		SupersedesID:     "mem:old_gty",
		SupersededReason: "12.08本尊明确真实业务归属",
	})
	if err != nil {
		t.Fatal(err)
	}
	if newMem.SupersedesID != oldMem.ID {
		t.Fatalf("expected newMem.SupersedesID=%s, got %s", oldMem.ID, newMem.SupersedesID)
	}
	capRes, _ := repo.BuildMindCapsule(ctx, CapsuleOptions{RealmID: "realm_work", Query: "过天涯"})
	if strings.Contains(capRes.Text, "旧结论：过天涯负责可信空间日常实施") {
		t.Fatalf("superseded memory leaked into Mind Capsule:\n%s", capRes.Text)
	}

	// 2. Delegated loop classification (no pushy owed_to_me nudge)
	_, err = repo.Capture(ctx, CaptureRequest{
		RealmID: "realm_work",
		Kind:    "commitment",
		Title:   "容器管理平台放手滕宇主责推进，仅关键节点轻过问",
		Content: "不搞带教催办，关键节点知情即可。",
	})
	if err != nil {
		t.Fatal(err)
	}
	loops, err := repo.ComputeOpenLoops(ctx, "realm_work")
	if err != nil {
		t.Fatal(err)
	}
	if len(loops.DelegatedLoops) != 1 {
		t.Fatalf("expected 1 delegated loop, got %d (owed=%d mine=%d)", len(loops.DelegatedLoops), len(loops.OwedToMe), len(loops.MyCommitments))
	}
	if len(loops.OwedToMe) != 0 {
		t.Fatalf("expected 0 owed_to_me for delegated item, got %d", len(loops.OwedToMe))
	}

	// 3. Test-meeting noise filter
	if !isTestOrDemoMeeting(meetings.MeetingRecord{
		Title:   "项目沟通会",
		Summary: "张三和李四讨论王五的测试任务",
	}) {
		t.Fatalf("expected 张三/李四/王五 test meeting to be filtered out")
	}

	// 4. Batch proposal resolve & published session briefing
	_, _, _ = repo.EnqueueProposal(ctx, Proposal{RealmID: "realm_work", Kind: "memory", Title: "噪音1", Summary: "n1", DedupeKey: "noise:1"})
	_, _, _ = repo.EnqueueProposal(ctx, Proposal{RealmID: "realm_work", Kind: "memory", Title: "噪音2", Summary: "n2", DedupeKey: "noise:2"})
	batchRes, err := repo.ResolveProposalsBatch(ctx, BatchResolveProposalsRequest{
		RealmID:    "realm_work",
		AllPending: true,
		Action:     "dismiss",
	})
	if err != nil || batchRes.Resolved != 2 {
		t.Fatalf("ResolveProposalsBatch failed: res=%#v err=%v", batchRes, err)
	}

	brief, err := repo.PublishBattleBriefing(ctx, PublishBriefingRequest{
		RealmID:            "realm_work",
		Kind:               "morning",
		Title:              "工作日晨检 · 12-08",
		Summary:            "今日聚焦可信空间专线复用与数管材料催收。",
		RecommendedActions: []string{"跟进万亚磊专线复用", "等张辉反馈技术材料"},
	})
	if err != nil || brief.Source != "session_published" {
		t.Fatalf("PublishBattleBriefing failed: brief=%#v err=%v", brief, err)
	}
}
