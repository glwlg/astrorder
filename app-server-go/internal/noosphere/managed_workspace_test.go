package noosphere

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

func TestManagedRealmWorkspacesAutoProvisionRebuildAndPreserveCustomAgentsMD(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	repo := NewRepository(st, nil)
	repo.SetWorkspaceRuntime(nil, tmp)

	// 1. Ensure all active Realms get dedicated subfolders under <dataDir>/noosphere-realms/<slug>
	statuses, err := repo.EnsureAllRealmWorkspaces(ctx, "", "")
	if err != nil {
		t.Fatalf("EnsureAllRealmWorkspaces: %v", err)
	}
	if len(statuses) < 3 {
		t.Fatalf("expected >= 3 realm workspaces (work/invest/life), got %d", len(statuses))
	}
	byID := make(map[string]RealmWorkspaceStatus, len(statuses))
	for _, s := range statuses {
		byID[s.RealmID] = s
		if !s.Exists || !IsManagedNoosphereWorkspace(s.Workspace) {
			t.Fatalf("expected managed workspace to exist: %+v", s)
		}
		if _, err := os.Stat(s.AgentsMDPath); err != nil {
			t.Fatalf("expected AGENTS.md created at %s: %v", s.AgentsMDPath, err)
		}
	}
	workSt := byID["realm_work"]
	lifeSt := byID["realm_life"]
	if workSt.Workspace == lifeSt.Workspace {
		t.Fatalf("work and life must use separate managed workspaces, both got %s", workSt.Workspace)
	}
	if !strings.Contains(lifeSt.AgentsMD, "realm_life") || !strings.Contains(lifeSt.AgentsMD, "BypassSandbox: true") {
		t.Fatalf("life AGENTS.md missing realm_life or sandbox retry guidance:\n%s", lifeSt.AgentsMD)
	}

	// 2. Customize work AGENTS.md and verify normal EnsureRealmWorkspace preserves custom edits
	customContent := "# Custom Work Digital Self\nKeep my bespoke protocol intact.\n"
	saved, err := repo.SaveRealmAgentsMD(ctx, "realm_work", "", "", customContent, false)
	if err != nil {
		t.Fatalf("SaveRealmAgentsMD: %v", err)
	}
	if saved.AgentsMD != customContent {
		t.Fatalf("expected custom AGENTS.md persisted, got %q", saved.AgentsMD)
	}
	rechecked, err := repo.EnsureRealmWorkspace(ctx, "realm_work", "", "", false)
	if err != nil {
		t.Fatalf("EnsureRealmWorkspace recheck: %v", err)
	}
	if rechecked.AgentsMD != customContent {
		t.Fatalf("normal ensure must preserve customized AGENTS.md, got %q", rechecked.AgentsMD)
	}

	// 3. Delete the life workspace directory completely -> auto-rebuilds directory & AGENTS.md!
	if err := os.RemoveAll(lifeSt.Workspace); err != nil {
		t.Fatalf("RemoveAll life workspace: %v", err)
	}
	rebuilt, err := repo.EnsureRealmWorkspace(ctx, "realm_life", "", "", false)
	if err != nil {
		t.Fatalf("EnsureRealmWorkspace rebuild: %v", err)
	}
	if !rebuilt.CreatedWorkspace || !rebuilt.CreatedAgentsMD || !rebuilt.Exists {
		t.Fatalf("expected deleted life workspace to auto-rebuild, got %+v", rebuilt)
	}
	if _, err := os.Stat(rebuilt.AgentsMDPath); err != nil {
		t.Fatalf("expected rebuilt AGENTS.md on disk: %v", err)
	}

	// 4. ResolveRealmForProject recognizes managed Realm workspaces directly
	if matched, ok := repo.ResolveRealmForProject(ctx, "", nil, lifeSt.Workspace); !ok || matched.ID != "realm_life" {
		t.Fatalf("expected managed life workspace to resolve to realm_life, got ok=%v realm=%q", ok, matched.ID)
	}
	if matched, ok := repo.ResolveRealmForProject(ctx, "", nil, workSt.Workspace); !ok || matched.ID != "realm_work" {
		t.Fatalf("expected managed work workspace to resolve to realm_work, got ok=%v realm=%q", ok, matched.ID)
	}
}

func TestCrossRealmScheduleRadarBridgesConflictsWithoutLeakingSensitiveBody(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	var err error

	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}
	// Mark realm_work as shared so this test exercises shared-realm schedule conflict bridging
	// while strict-isolation / high-sensitivity realms remain filtered out (NS-10).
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

	// Work Realm has a Sunday overtime event containing sensitive internal body text
	_, err = repo.AddMemory(ctx, Memory{
		RealmID: "realm_work",
		Kind:    "event",
		Title:   "周日安排核心集群升级加班",
		Content: "内部跳板机 10.99.88.77 秘密割接窗口 09:00-18:00",
		Pinned:  true,
	})
	if err != nil {
		t.Fatalf("AddMemory work: %v", err)
	}
	// Ordinary work project status memo & generic work todo MUST NOT pollute cross-realm schedule radar
	_, err = repo.AddMemory(ctx, Memory{
		RealmID: "realm_work",
		Kind:    "fact",
		Title:   "数据管理系统未立项未正式上线",
		Content: "本周跟进技术材料，上线前完成评审汇报",
		Pinned:  true,
	})
	if err != nil {
		t.Fatalf("AddMemory work fact: %v", err)
	}
	_, err = settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:     "[项目] 等对接人确认网络专线方案",
		Priority: "medium",
	})
	if err != nil {
		t.Fatalf("CreateTodo generic work: %v", err)
	}

	// Life Realm has user's home city preference
	_, err = repo.AddMemory(ctx, Memory{
		RealmID: "realm_life",
		Kind:    "preference",
		Title:   "常住城市",
		Content: "常住示例城市",
		Pinned:  true,
	})
	if err != nil {
		t.Fatalf("AddMemory life: %v", err)
	}
	// Action Inbox has an open Sunday todo
	_, err = settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:     "周日上午值班巡检",
		DueDate:  time.Now().AddDate(0, 0, 2).Format("2006-01-02"),
		Priority: "high",
	})
	if err != nil {
		t.Fatalf("CreateTodo: %v", err)
	}

	// New session in Life Realm: MUST see Sunday work overtime title + todo for conflict prevention,
	// MUST include Life Realm's own memory, and MUST NOT leak Work Realm's sensitive internal IP body!
	boot, _, ok := BuildStewardSessionBootstrap(ctx, st, "realm_life", "周日去哪玩", 1400)
	if !ok {
		t.Fatalf("expected BuildStewardSessionBootstrap ok=true")
	}
	for _, want := range []string{
		"realm_life",
		"跨域日程与待办防冲突联动",
		"周日安排核心集群升级加班",
		"周日上午值班巡检",
		"常住示例城市",
	} {
		if !strings.Contains(boot, want) {
			t.Fatalf("bootstrap missing expected %q:\n%s", want, boot)
		}
	}
	if strings.Contains(boot, "10.99.88.77") {
		t.Fatalf("cross-realm radar MUST NOT leak sensitive body text from other realm:\n%s", boot)
	}
	if strings.Contains(boot, "数据管理系统未立项未正式上线") || strings.Contains(boot, "等对接人确认网络专线方案") {
		t.Fatalf("cross-realm radar MUST NOT include ordinary work project memos/todos:\n%s", boot)
	}

	// Verify structured cross-realm schedule hints for UI cards also bridge title/date without body text
	hints := repo.BuildCrossRealmScheduleHints(ctx, "realm_life")
	if len(hints) < 2 {
		t.Fatalf("expected >= 2 cross-realm schedule hints (work event + todo), got %+v", hints)
	}
	foundWorkHint := false
	for _, h := range hints {
		if strings.Contains(h.Title, "10.99.88.77") || strings.Contains(h.Title, "数据管理系统") || strings.Contains(h.Title, "网络专线") {
			t.Fatalf("schedule hint leaked sensitive body or ordinary work memo: %+v", h)
		}
		if h.RealmID == "realm_work" && strings.Contains(h.Title, "周日安排核心集群升级加班") {
			foundWorkHint = true
		}
	}
	if !foundWorkHint {
		t.Fatalf("expected work schedule hint in life overview radar, got %+v", hints)
	}
}

func TestReflexLogsAndSayDoGapStrictlyIsolateWorkFromLifeRealm(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "iso.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}

	// Append a Work OA reflex log and a Work session
	repo.appendReflexLog(ctx, ReflexRunLog{
		OrderID:       "ord_work_oa",
		OrderName:     "OA 审批红线预审",
		RealmID:       "realm_work",
		Status:        "executed",
		OutputSummary: "OA 审批预审包已就绪",
	})
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id":     "local-codex",
		"id":           "s-work-ops",
		"title":        "线上集群故障排查",
		"project_name": "OpsCore",
		"workspace":    "/home/fixture/workspace/OpsCore",
		"status":       "idle",
		"updated_at":   "2026-12-08T10:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	// Life realm reflex logs MUST NOT include Work OA logs
	lifeLogs, err := repo.ListReflexLogsByRealm(ctx, "realm_life", 20)
	if err != nil {
		t.Fatalf("ListReflexLogsByRealm life: %v", err)
	}
	if len(lifeLogs) != 0 {
		t.Fatalf("expected 0 reflex logs in realm_life, got %+v", lifeLogs)
	}
	workLogs, err := repo.ListReflexLogsByRealm(ctx, "realm_work", 20)
	if err != nil || len(workLogs) != 1 {
		t.Fatalf("expected 1 reflex log in realm_work, got %d err=%v", len(workLogs), err)
	}

	// Life realm Say-Do Gap MUST NOT count Work coding/ops sessions
	lifeReport, err := repo.ComputeSayDoGap(ctx, "realm_life", 14)
	if err != nil {
		t.Fatalf("ComputeSayDoGap life: %v", err)
	}
	if lifeReport.ScannedSessions != 0 || lifeReport.ScannedMeetings != 0 {
		t.Fatalf("expected realm_life say-do gap to scan 0 work sessions/meetings, got sessions=%d meetings=%d", lifeReport.ScannedSessions, lifeReport.ScannedMeetings)
	}
}
