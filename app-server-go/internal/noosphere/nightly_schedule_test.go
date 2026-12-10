package noosphere

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestEnsureAndSyncRealmNightlyScheduleAndSensoryYield(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	// 1. Provision nightly schedule for realm_work and verify prompt contents & idempotency
	sched, created, err := EnsureRealmNightlySchedule(ctx, st, "realm_work", "codex", "sess-work-1")
	if err != nil {
		t.Fatalf("EnsureRealmNightlySchedule: %v", err)
	}
	if !created || sched == nil {
		t.Fatalf("expected schedule to be created, created=%v sched=%v", created, sched)
	}
	if sched.Name != "识海 · 工作夜间整理" || sched.DailyTime != "03:00" || sched.Timezone != "Asia/Shanghai" || sched.WhenBusy != "queue" || sched.MisfirePolicy != "skip" || !sched.Enabled || sched.NextRunAt == "" {
		t.Fatalf("unexpected nightly schedule fields: %+v", sched)
	}
	for _, mustContain := range []string{
		"astrorder-agent mind realms projects --realm realm_work",
		"project_binding",
		"noosphere-realms/*",
		"astrorder-agent meetings list",
		"BypassSandbox: true",
	} {
		if !strings.Contains(sched.Prompt, mustContain) {
			t.Fatalf("expected prompt to contain %q, got:\n%s", mustContain, sched.Prompt)
		}
	}

	// Second call must be idempotent
	again, created2, err := EnsureRealmNightlySchedule(ctx, st, "work", "codex", "sess-work-1")
	if err != nil || created2 || again.ID != sched.ID {
		t.Fatalf("expected idempotent return, created=%v id=%q want=%q err=%v", created2, again.ID, sched.ID, err)
	}

	// 2. SyncRealmNightlyScheduleTimes + PUT /api/v1/noosphere/schedule updates DailyTime & NextRunAt
	fixedNow := time.Date(2026, 12, 8, 3, 5, 0, 0, time.Local)
	h := NewHandler(Options{
		Store: st,
		Now:   func() time.Time { return fixedNow },
	})
	triggeredID := ""
	h.SetScheduleRunner(func(_ context.Context, scheduleID string) (map[string]any, error) {
		triggeredID = scheduleID
		return map[string]any{"outcome": "sent", "command_id": "cmd-nightly"}, nil
	})

	// POST /api/v1/noosphere/realms/work/nightly-schedule with run_now=true triggers runner
	reqBody := `{"agent_id":"codex","session_id":"sess-work-1","run_now":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/noosphere/realms/work/nightly-schedule", strings.NewReader(reqBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("nightly-schedule endpoint failed: %d %s", rec.Code, rec.Body.String())
	}
	if triggeredID != sched.ID {
		t.Fatalf("expected scheduleRunner triggered with %q, got %q", sched.ID, triggeredID)
	}

	// PUT /api/v1/noosphere/schedule to 04:15 updates the nightly schedule's DailyTime & NextRunAt
	putBody, _ := json.Marshal(ProactiveScheduleConfig{
		DreamHour:       4,
		DreamMinute:     15,
		MorningHour:     8,
		MorningMinute:   45,
		EveningHour:     18,
		EveningMinute:   30,
		EnableDreamer:   true,
		EnableBriefings: false,
		EnableSensory:   true,
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/noosphere/schedule", bytes.NewReader(putBody))
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /schedule failed: %d %s", putRec.Code, putRec.Body.String())
	}
	updated, err := st.GetSessionSchedule(ctx, sched.ID)
	if err != nil || updated == nil || updated.DailyTime != "04:15" || updated.NextRunAt == "" {
		t.Fatalf("expected DailyTime updated to 04:15, got %+v err=%v", updated, err)
	}

	// 3. Sensory proactive clock yields for realm_work (which has active flagship nightly schedule)
	// while still running legacy RunDreamCycle for realm_invest (which does NOT have a nightly schedule).
	dreamWindowNow := time.Date(2026, 12, 8, 4, 20, 0, 0, time.Local)
	h.checkProactiveClock(ctx, dreamWindowNow)

	workRuns, _ := h.repo.ListDreamRuns(ctx, "realm_work", 10)
	if len(workRuns) != 0 {
		t.Fatalf("expected sensory Dreamer to yield when active flagship nightly schedule exists for realm_work, got %d runs", len(workRuns))
	}
	investRuns, _ := h.repo.ListDreamRuns(ctx, "realm_invest", 10)
	if len(investRuns) == 0 {
		t.Fatalf("expected sensory Dreamer to still run for realm_invest without flagship nightly schedule")
	}
}

func TestProjectBindingProposalAutoTagsProjectAndUpdatesRealm(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}

	ws := filepath.Join(t.TempDir(), "home-budget")
	projRow, err := st.UpsertProject(ctx, map[string]any{
		"source_id":     "local",
		"project_id":    "proj-budget",
		"project_name":  "家庭理财",
		"workspace":     ws,
		"connection_id": "local",
		"session_count": 2,
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("UpsertProject: %v", err)
	}
	projKey, _ := projRow["id"].(string)

	// Pre-tag project with an existing tag to verify merge behavior
	if _, _, _, err := st.SetProjectTags(ctx, projKey, "proj-budget", "local", "local", ws, []string{"重要"}); err != nil {
		t.Fatalf("SetProjectTags seed: %v", err)
	}

	prop, created, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_life",
		Kind:       "project_binding",
		Title:      "建议将项目「家庭理财」归入生活域",
		Summary:    "家庭账本与预算管理项目",
		Confidence: 0.9,
		Payload: map[string]any{
			"project_key":  projKey,
			"project_name": "家庭理财",
			"workspace":    ws,
			"tag":          "生活",
		},
	})
	if err != nil || !created {
		t.Fatalf("EnqueueProposal: created=%v err=%v", created, err)
	}

	resolved, committedRaw, err := repo.ResolveProposal(ctx, prop.ID, "accept", nil)
	if err != nil {
		t.Fatalf("ResolveProposal(accept): %v", err)
	}
	if resolved.Status != "accepted" {
		t.Fatalf("expected status accepted, got %q", resolved.Status)
	}
	committed, ok := committedRaw.(map[string]any)
	if !ok {
		t.Fatalf("expected committed map, got %T", committedRaw)
	}
	if committed["applied_tag"] != "生活" || committed["project_key"] != projKey {
		t.Fatalf("unexpected committed payload: %+v", committed)
	}

	// Verify store project tags now contain BOTH "重要" and "生活"
	tagsMap, officeReg, _ := st.ReadAllProjectTags(ctx)
	finalTags, _ := store.ResolveProjectTags(tagsMap, officeReg, projKey, "proj-budget", "local", "local", ws)
	hasExisting, hasNew := false, false
	for _, tg := range finalTags {
		if tg == "重要" {
			hasExisting = true
		}
		if tg == "生活" {
			hasNew = true
		}
	}
	if !hasExisting || !hasNew {
		t.Fatalf("expected merged project tags [重要, 生活], got %v", finalTags)
	}

	// Verify realm_life now includes "生活" in ProjectTags
	realms, _ := repo.ListRealms(ctx)
	foundTagOnRealm := false
	for _, rm := range realms {
		if rm.ID == "realm_life" {
			for _, rt := range rm.ProjectTags {
				if rt == "生活" {
					foundTagOnRealm = true
				}
			}
		}
	}
	if !foundTagOnRealm {
		t.Fatalf("expected realm_life.ProjectTags to include 生活, got %+v", realms)
	}
}

func TestAssimilateSkipsManagedWorkspaceAndRealmSessionKeys(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}

	managedWorkWS := filepath.Join(t.TempDir(), "noosphere-realms", "work")
	regularWorkWS := filepath.Join(t.TempDir(), "company-app")
	_ = os.MkdirAll(managedWorkWS, 0o755)
	_ = os.MkdirAll(regularWorkWS, 0o755)

	// Bind regularWorkWS to realm_work via project tag "公司"
	projRow, _ := st.UpsertProject(ctx, map[string]any{
		"source_id":     "local",
		"project_id":    "proj-co",
		"project_name":  "CompanyApp",
		"workspace":     regularWorkWS,
		"connection_id": "local",
		"session_count": 2,
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	})
	projKey, _ := projRow["id"].(string)
	_, _, _, _ = st.SetProjectTags(ctx, projKey, "proj-co", "local", "local", regularWorkWS, []string{"公司"})

	// Update realm_work ManagedWorkspace
	realms, _ := repo.ListRealms(ctx)
	for _, rm := range realms {
		if rm.ID == "realm_work" {
			rm.ManagedWorkspace = managedWorkWS
			_, _ = repo.UpsertRealm(ctx, rm)
		}
	}

	// Mark "a1::s-realm-key" as active realm session in concierge:settings
	_ = st.SetPreference(ctx, "concierge:settings", map[string]any{
		"steward_session_key": "a1::s-legacy-steward",
		"realm_session_keys": map[string]string{
			"realm_work": "a1::s-realm-key",
		},
	}, true)

	nowStr := time.Now().UTC().Format(time.RFC3339)
	// 1. Managed workspace session -> MUST be skipped
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-managed", "agent_id": "a1", "title": "工作域架构拍板", "workspace": managedWorkWS, "status": "idle", "updated_at": nowStr,
	})
	// 2. Regular workspace session listed in realm_session_keys -> MUST be skipped
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-realm-key", "agent_id": "a1", "title": "重要原则拍板", "project_name": "CompanyApp", "workspace": regularWorkWS, "status": "idle", "updated_at": nowStr,
	})
	// 3. Regular workspace session NOT in realm_session_keys -> MUST be scanned
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-ordinary", "agent_id": "a1", "title": "网关架构方案拍板", "project_name": "CompanyApp", "workspace": regularWorkWS, "status": "idle", "updated_at": nowStr,
	})

	repo.SetMessageReader(func(_ context.Context, _, sessionID string, _ int) ([]map[string]any, error) {
		return []map[string]any{
			{"role": "user", "text": "我们拍板确定生产环境管理端严禁外露，作为后续架构红线原则。"},
			{"role": "assistant", "text": "结论明确：生产管理端严禁公网暴露，已定调为核心架构红线。"},
		}, nil
	})

	resp, err := repo.Assimilate(ctx, AssimilateRequest{RealmID: "realm_work", Since: "7d"})
	if err != nil {
		t.Fatalf("Assimilate: %v", err)
	}
	// Raw session transcripts (whether managed or regular) must NOT be scraped by Go heuristics;
	// full-context distillation is performed exclusively by the Realm's Flagship Agent nightly schedule.
	if resp.ScannedSessions != 0 || len(resp.Proposals) != 0 {
		t.Fatalf("expected Go Assimilate to leave raw session distillation to Flagship Agent, got scanned=%d proposals=%+v", resp.ScannedSessions, resp.Proposals)
	}
}

func TestCleanupLegacySessionSnippetProposalsAndNightlyPromptRefresh(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}

	// 1. Enqueue one legacy Go-scraped raw session fragment and two genuine proposals.
	legacyProp, _, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_work",
		Kind:       "memory",
		Title:      "[k8s] Tempo与VM备份空间及过期机制排查",
		Summary:    "关键指令：确认，请按上述方案执行。\n结论要点：最硬的红线是 K8s Master 的 etcd...",
		Confidence: 0.82,
		DedupeKey:  "sess:legacy123",
		Payload:    map[string]any{"tags": []string{"会话影子学习", "k8s"}},
		Provenance: Provenance{SourceType: "session", SourceID: "agy::s1"},
	})
	if err != nil {
		t.Fatalf("enqueue legacy: %v", err)
	}
	flagshipProp, _, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_work",
		Kind:       "memory",
		Title:      "K8s Master etcd 存储选型红线",
		Summary:    "国联 K8s 生产集群采购评估结论：Master 节点 etcd 必须使用独立低延迟 SSD（fsync < 10ms），严禁与日志盘共享机械盘导致选主抖动；外置 20 TiB 存储允许混闪或按性能指标验收以控制成本。",
		Confidence: 0.91,
		DedupeKey:  "flagship:etcd-rule",
		Provenance: Provenance{SourceType: "nightly_agent", SourceTitle: "K8s 存储选型"},
	})
	if err != nil {
		t.Fatalf("enqueue flagship: %v", err)
	}
	bindingProp, _, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_work",
		Kind:       "project_binding",
		Title:      "建议将项目「k8s」归入工作域",
		Summary:    "近 7 天包含集群架构决策",
		Confidence: 0.9,
		DedupeKey:  "proj_bind:k8s",
		Provenance: Provenance{SourceType: "agent"},
	})
	if err != nil {
		t.Fatalf("enqueue binding: %v", err)
	}

	dismissed, err := repo.CleanupLegacySessionSnippetProposals(ctx)
	if err != nil {
		t.Fatalf("CleanupLegacySessionSnippetProposals: %v", err)
	}
	if dismissed != 1 {
		t.Fatalf("expected exactly 1 legacy snippet proposal dismissed, got %d", dismissed)
	}
	pending, err := repo.ListProposals(ctx, "realm_work", "pending")
	if err != nil {
		t.Fatalf("ListProposals: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("expected 2 genuine pending proposals remaining, got %d: %+v", len(pending), pending)
	}
	for _, p := range pending {
		if p.ID == legacyProp.ID {
			t.Fatalf("legacy snippet proposal %s should have been dismissed", legacyProp.ID)
		}
	}
	foundFlagship, foundBinding := false, false
	for _, p := range pending {
		if p.ID == flagshipProp.ID {
			foundFlagship = true
		}
		if p.ID == bindingProp.ID {
			foundBinding = true
		}
	}
	if !foundFlagship || !foundBinding {
		t.Fatalf("expected flagship and project_binding proposals preserved, got %+v", pending)
	}

	// 2. Old system-generated nightly prompt auto-upgrades, while custom user prompt stays untouched.
	workOld, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:      "agy",
		SessionID:    "sess-work",
		Name:         "识海 · 工作夜间整理",
		Prompt:       "请执行「工作」域（realm_id: realm_work）的夜间整理与高价值记忆沉淀任务。\n旧版提示词",
		Enabled:      true,
		ScheduleKind: "daily",
		DailyTime:    "03:00",
		Timezone:     "Asia/Shanghai",
		LastRunAt:    "2026-12-09T19:00:00Z",
	})
	if err != nil {
		t.Fatalf("create work schedule: %v", err)
	}
	lifeCustom, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:      "agy",
		SessionID:    "sess-life",
		Name:         "识海 · 生活夜间整理",
		Prompt:       "用户自定义的生活复盘指令，请不要覆盖",
		Enabled:      true,
		ScheduleKind: "daily",
		DailyTime:    "03:00",
		Timezone:     "Asia/Shanghai",
	})
	if err != nil {
		t.Fatalf("create life custom schedule: %v", err)
	}

	refreshed, err := RefreshRealmNightlySchedulePrompts(ctx, st)
	if err != nil {
		t.Fatalf("RefreshRealmNightlySchedulePrompts: %v", err)
	}
	if refreshed != 1 {
		t.Fatalf("expected exactly 1 system nightly prompt refreshed, got %d", refreshed)
	}
	allScheds, _ := st.ListSessionSchedules(ctx, "", "")
	for _, sc := range allScheds {
		if sc.ID == workOld.ID {
			if !strings.Contains(sc.Prompt, "独立知识点硬标准") || !strings.Contains(sc.Prompt, "严禁照搬对话碎片") {
				t.Fatalf("expected upgraded knowledge-point prompt on work schedule, got: %s", sc.Prompt)
			}
		}
		if sc.ID == lifeCustom.ID {
			if sc.Prompt != "用户自定义的生活复盘指令，请不要覆盖" {
				t.Fatalf("custom user nightly prompt must not be overwritten, got: %s", sc.Prompt)
			}
		}
	}

	status := GetRealmNightlyScheduleStatus(ctx, st, "realm_work")
	if status == nil || !status.Enabled || status.ScheduleID != workOld.ID || !strings.HasPrefix(status.LastRunAt, "2026-12-09T19:00:00") {
		t.Fatalf("unexpected GetRealmNightlyScheduleStatus: %+v", status)
	}
}
