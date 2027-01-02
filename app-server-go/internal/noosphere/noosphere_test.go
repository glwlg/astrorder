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

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "noosphere-test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SetPreference(context.Background(), store.PrefPluginsEnabled, map[string]any{
		PluginID: true,
	}, true); err != nil {
		_ = st.Close()
		t.Fatalf("enable %s in test store: %v", PluginID, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestNoosphereDisabledByDefaultOnFreshStore(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	if IsPluginEnabled(ctx, st) {
		t.Fatalf("expected %s disabled by default on fresh store", PluginID)
	}
	if IsAvatarPluginEnabled(ctx, st) {
		t.Fatalf("expected %s disabled by default on fresh store", AvatarPluginID)
	}
}

func TestNoosphereBatchIsolationCapsuleAssimilateAndVault(t *testing.T) {
	st := openTestStore(t)
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	repo := NewRepository(st, func() time.Time { return now })
	ctx := context.Background()

	// 1. Default bootstrap creates Work / Invest / Life realms
	realms, err := repo.ListRealms(ctx)
	if err != nil {
		t.Fatalf("ListRealms: %v", err)
	}
	if len(realms) != 3 {
		t.Fatalf("expected 3 default realms, got %d", len(realms))
	}

	// 2. Agent batch migration with symbolic refs across Work AND Invest realms
	batchRes, err := repo.BatchUpsert(ctx, BatchRequest{
		DefaultRealmID: "work",
		Identity: &Identity{
			OwnerName:  "郭路伟",
			Tagline:    "中后台架构小组长",
			VoiceStyle: "结论先行，重抓架构安全与可维护性",
			CoreValues: []string{"架构底线", "务实推进"},
		},
		Entities: []BatchEntityInput{
			{Ref: "person:glw", Kind: "person", Name: "郭路伟", IsSelf: true, Importance: 5, Summary: "本尊"},
			{Ref: "person:ydl", Kind: "person", Name: "于丹丽", Importance: 4, Summary: "可信空间业务拍板人"},
			{Ref: "sys:kexin", Kind: "project", Name: "可信数据空间", Importance: 5, Summary: "集团级数据流通基础设施", LinkedProject: "可信空间"},
			{Ref: "inv:stock", RealmID: "invest", Kind: "project", Name: "AI 模拟炒股", Importance: 5, Summary: "个人量化与仓位风控实验", LinkedProject: "stock"},
		},
		Relations: []BatchRelationInput{
			{From: "person:glw", To: "sys:kexin", Rel: "pm", Note: "负责技术与安全把关"},
			{From: "person:ydl", To: "sys:kexin", Rel: "business_decision_maker", Note: "初期暂不拉双专线"},
		},
		Principles: []Principle{
			{RealmID: "work", Category: "redline", Title: "管理端绝不外露", Statement: "所有生产后台管理端禁止经 SLB 对公网开放", Confidence: 0.96, Active: true},
			{RealmID: "invest", Category: "redline", Title: "单票仓位上限", Statement: "单只标的仓位绝不超过总资金 15%，严守止损线", Confidence: 0.95, Active: true},
			{RealmID: "universal", Category: "value", Title: "保留敏锐但分清轻重缓急", Statement: "绝不因一两次拒绝而后续漏报风险，严格分级排序", Confidence: 0.94, Active: true},
		},
		Memories: []BatchMemoryInput{
			{Kind: "decision", Title: "初期暂不拉双专线", Content: "于丹丽确认上线初期使用人较少，先单链路打通", Impact: "high", OccurredAt: "2026-12-07", EntityRefs: []string{"person:ydl", "sys:kexin"}},
			{RealmID: "invest", Kind: "insight", Title: "AI 模拟盘回撤复盘", Content: "高波动日降低追高频率，优先等回踩确认", Impact: "high", OccurredAt: "2026-12-06", EntityRefs: []string{"inv:stock"}},
		},
	})
	if err != nil {
		t.Fatalf("BatchUpsert: %v", err)
	}
	if batchRes.EntitiesUpserted != 4 || batchRes.RelationsUpserted != 2 || batchRes.PrinciplesUpserted != 3 || batchRes.MemoriesUpserted != 2 {
		t.Fatalf("unexpected batch counts: %+v", batchRes)
	}
	if len(batchRes.Warnings) != 0 {
		t.Fatalf("expected 0 warnings, got %v", batchRes.Warnings)
	}

	// Re-running identical batch must be idempotent (no duplicate entities/relations)
	if _, err := repo.BatchUpsert(ctx, BatchRequest{
		DefaultRealmID: "work",
		Entities: []BatchEntityInput{
			{Ref: "sys:kexin", Kind: "project", Name: "可信数据空间", Summary: "集团级数据流通基础设施"},
		},
	}); err != nil {
		t.Fatalf("idempotent BatchUpsert: %v", err)
	}
	workEntities, _ := repo.ListEntities(ctx, "realm_work")
	if len(workEntities) != 3 {
		t.Fatalf("expected 3 work entities after idempotent upsert, got %d", len(workEntities))
	}

	// 3. Strict Realm Isolation in Mind Capsule: Work capsule MUST NOT leak Invest principles/entities!
	workCapsule, err := repo.BuildMindCapsule(ctx, CapsuleOptions{
		ProjectTags: []string{"公司"},
		Query:       "可信空间专线",
		OnlyAuto:    true,
	})
	if err != nil {
		t.Fatalf("BuildMindCapsule(work): %v", err)
	}
	if !strings.Contains(workCapsule.Text, "管理端绝不外露") || !strings.Contains(workCapsule.Text, "保留敏锐但分清轻重缓急") {
		t.Fatalf("work capsule missing work/universal principles: %s", workCapsule.Text)
	}
	if strings.Contains(workCapsule.Text, "单票仓位上限") || strings.Contains(workCapsule.Text, "AI 模拟炒股") {
		t.Fatalf("work capsule leaked invest realm data! %s", workCapsule.Text)
	}

	investCapsule, err := repo.BuildMindCapsule(ctx, CapsuleOptions{
		ProjectName: "stock",
		Query:       "仓位止损",
		OnlyAuto:    true,
	})
	if err != nil {
		t.Fatalf("BuildMindCapsule(invest): %v", err)
	}
	if !strings.Contains(investCapsule.Text, "单票仓位上限") || strings.Contains(investCapsule.Text, "管理端绝不外露") {
		t.Fatalf("invest capsule isolation mismatch: %s", investCapsule.Text)
	}

	// 4. Assimilation from todo_feedbacks + proposal accept workflow + dedupe
	todoItem, err := settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:       "核查无关财务接口明细",
		Priority:   "medium",
		ProjectKey: "数据管理系统",
	})
	if err != nil {
		t.Fatalf("CreatePersonalTodo: %v", err)
	}
	notifyFalse := false
	if _, err := settingsapi.SubmitTodoFeedback(ctx, st, settingsapi.TodoFeedbackRequest{
		TodoID:    todoItem.ID,
		Decision:  settingsapi.TodoDecisionOutOfScope,
		Reason:    "业务明细归业务方，运维只盯架构与安全",
		NotifyHub: &notifyFalse,
	}, nil); err != nil {
		t.Fatalf("SubmitTodoFeedback: %v", err)
	}

	assimRes, err := repo.Assimilate(ctx, AssimilateRequest{RealmID: "work", Since: "7d"})
	if err != nil {
		t.Fatalf("Assimilate: %v", err)
	}
	if assimRes.CreatedProposals != 1 {
		t.Fatalf("expected 1 proposal from todo feedback, got %d", assimRes.CreatedProposals)
	}
	// Second run must deduplicate
	assimRes2, err := repo.Assimilate(ctx, AssimilateRequest{RealmID: "work", Since: "7d"})
	if err != nil {
		t.Fatalf("Assimilate #2: %v", err)
	}
	if assimRes2.CreatedProposals != 0 || assimRes2.SkippedExisting < 1 {
		t.Fatalf("expected deduplication on second assimilate, got %+v", assimRes2)
	}
	// Accepting proposal commits a boundary principle
	resolved, committed, err := repo.ResolveProposal(ctx, assimRes.Proposals[0].ID, "accept", nil)
	if err != nil || resolved.Status != "accepted" || committed == nil {
		t.Fatalf("ResolveProposal accept failed: err=%v resolved=%+v", err, resolved)
	}

	// 5. Mirror local resonance & Vault export/import round-trip
	mirrorRes, err := repo.Mirror(ctx, nil, MirrorRequest{
		RealmID:      "work",
		Prompt:       "可信空间要不要现在拉双专线？",
		Mode:         "local",
		SaveAsMemory: true,
	})
	if err != nil || !strings.Contains(mirrorRes.Answer, "管理端绝不外露") || mirrorRes.SavedMemory == nil {
		t.Fatalf("Mirror local failed: err=%v res=%+v", err, mirrorRes)
	}

	vault, err := repo.ExportVault(ctx)
	if err != nil || vault.Schema != VaultSchemaVersion || vault.Checksum == "" {
		t.Fatalf("ExportVault failed: err=%v vault=%+v", err, vault)
	}
	md, err := repo.ExportBiographyMarkdown(ctx)
	if err != nil || !strings.Contains(md, "郭路伟") || !strings.Contains(md, "决策原则") {
		t.Fatalf("ExportBiographyMarkdown failed: err=%v", err)
	}

	// 6. HTTP overview & batch endpoints smoke check
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})
	req := httptest.NewRequest(http.MethodGet, BasePath+"/overview?realm_id=work", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET overview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ov OverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil || !ov.OK || ov.Stats.EntityCount != 3 {
		t.Fatalf("unexpected overview payload: err=%v stats=%+v", err, ov.Stats)
	}

	capBody, _ := json.Marshal(CaptureRequest{RealmID: "work", Content: "和于丹丽同步了可信数据空间里程碑"})
	capReq := httptest.NewRequest(http.MethodPost, BasePath+"/capture", bytes.NewReader(capBody))
	capRec := httptest.NewRecorder()
	h.ServeHTTP(capRec, capReq)
	if capRec.Code != http.StatusOK {
		t.Fatalf("POST capture status=%d body=%s", capRec.Code, capRec.Body.String())
	}
}
