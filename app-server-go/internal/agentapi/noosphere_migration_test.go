package agentapi

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
)

func TestMindRealmsProjectsProposalsCreateAndMigrateSession(t *testing.T) {
	ctx := context.Background()
	h, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	enableNoospherePluginForTest(t, st)

	dataDir := t.TempDir()
	repo := noosphere.NewRepository(st, nil)
	repo.SetWorkspaceRuntime(nil, dataDir)
	h.SetNoosphereRepository(repo)

	nowStr := time.Now().UTC().Format(time.RFC3339)
	workWS := filepath.Join(t.TempDir(), "company-core")
	lifeWS := filepath.Join(t.TempDir(), "family-health")
	managedWS := filepath.Join(dataDir, "noosphere-realms", "work")

	workProj, _ := st.UpsertProject(ctx, map[string]any{
		"source_id": "local", "project_id": "p-work", "project_name": "CompanyCore",
		"workspace": workWS, "connection_id": "local", "session_count": 3, "updated_at": nowStr,
	})
	lifeProj, _ := st.UpsertProject(ctx, map[string]any{
		"source_id": "local", "project_id": "p-life", "project_name": "FamilyHealth",
		"workspace": lifeWS, "connection_id": "local", "session_count": 1, "updated_at": nowStr,
	})
	_, _ = st.UpsertProject(ctx, map[string]any{
		"source_id": "local", "project_id": "p-managed", "project_name": "识海 · 工作",
		"workspace": managedWS, "connection_id": "local", "session_count": 1, "updated_at": nowStr,
	})
	workKey, _ := workProj["id"].(string)
	lifeKey, _ := lifeProj["id"].(string)
	_, _, _, _ = st.SetProjectTags(ctx, workKey, "p-work", "local", "local", workWS, []string{"公司"})

	// 1. mind.realms.projects: work matches CompanyCore, unmatched includes FamilyHealth, EXCLUDES noosphere-realms/*
	rawProj, err := h.Invoke(ctx, "mind.realms.projects", map[string]any{"realm": "work"})
	if err != nil {
		t.Fatalf("mind.realms.projects: %v", err)
	}
	projRes := rawProj.(map[string]any)
	if projRes["default_tag"] != "公司" {
		t.Fatalf("expected default_tag 公司, got %v", projRes["default_tag"])
	}
	matched := projRes["matched_projects"].([]map[string]any)
	unmatched := projRes["unmatched_projects"].([]map[string]any)
	if len(matched) != 1 || matched[0]["project_name"] != "CompanyCore" {
		t.Fatalf("unexpected matched_projects: %+v", matched)
	}
	if len(unmatched) != 1 || unmatched[0]["project_name"] != "FamilyHealth" {
		t.Fatalf("expected only FamilyHealth in unmatched_projects (managed workspace excluded), got %+v", unmatched)
	}

	// 2. mind.proposals.create (project_binding) + resolve(accept) actually tags FamilyHealth in store!
	createRaw, err := h.Invoke(ctx, "mind.proposals.create", map[string]any{
		"realm":        "life",
		"kind":         "project_binding",
		"title":        "建议将项目「FamilyHealth」归入生活域",
		"summary":      "家庭健康与体检记录",
		"confidence":   0.91,
		"project_key":  lifeKey,
		"project_name": "FamilyHealth",
		"workspace":    lifeWS,
		"tag":          "生活",
	})
	if err != nil {
		t.Fatalf("mind.proposals.create: %v", err)
	}
	createRes := createRaw.(map[string]any)
	if createRes["created"] != true {
		t.Fatalf("expected created=true, got %+v", createRes)
	}
	prop := createRes["proposal"].(noosphere.Proposal)

	// Duplicate call with same project_binding dedupes cleanly
	dupRaw, err := h.Invoke(ctx, "mind.proposals.create", map[string]any{
		"realm":        "life",
		"kind":         "project_binding",
		"title":        "建议将项目「FamilyHealth」归入生活域",
		"summary":      "家庭健康与体检记录",
		"project_key":  lifeKey,
		"project_name": "FamilyHealth",
		"workspace":    lifeWS,
		"tag":          "生活",
	})
	if err != nil || dupRaw.(map[string]any)["created"] != false {
		t.Fatalf("expected deduplicated created=false, got %+v err=%v", dupRaw, err)
	}

	// Accept proposal via mind.proposals.resolve and verify store project tags updated!
	if _, err := h.Invoke(ctx, "mind.proposals.resolve", map[string]any{
		"id":     prop.ID,
		"action": "accept",
	}); err != nil {
		t.Fatalf("mind.proposals.resolve: %v", err)
	}
	tagsMap, officeReg, _ := st.ReadAllProjectTags(ctx)
	lifeTags, _ := store.ResolveProjectTags(tagsMap, officeReg, lifeKey, "p-life", "local", "local", lifeWS)
	foundLifeTag := false
	for _, tg := range lifeTags {
		if tg == "生活" {
			foundLifeTag = true
		}
	}
	if !foundLifeTag {
		t.Fatalf("expected FamilyHealth tagged with 生活 after accepting project_binding proposal, got %v", lifeTags)
	}

	// 3. mind.realms.migrate_session: moves session, rewrites old workspace in bound schedule prompts,
	// provisions default nightly schedule, unbinds legacy project, sets active, and triggers reload hook!
	oldLegacyWS := "/home/luwei/workspace/glwlg/pm"
	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy-mig", "kind": "antigravity", "name": "Antigravity", "status": "ready", "connection_id": "local"})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "sess-mig-1", "agent_id": "agy-mig", "title": "老板总控会话", "workspace": oldLegacyWS,
		"connection_id": "local", "status": "idle", "updated_at": nowStr,
	})
	boundSched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:      "agy-mig",
		SessionID:    "sess-mig-1",
		Name:         "每日早报",
		Prompt:       "读取 " + oldLegacyWS + "/notes.md 并生成早报",
		Enabled:      true,
		ScheduleKind: "daily",
		DailyTime:    "08:30",
		Timezone:     "Asia/Shanghai",
	})
	if err != nil {
		t.Fatalf("create bound schedule: %v", err)
	}
	_ = st.SetPreference(ctx, "concierge:settings", map[string]any{
		"skin":               "orb",
		"bound_project_key":  "project:local\x00legacy-pm",
		"bound_project_name": "PM",
		"bound_workspace":    oldLegacyWS,
		"bound_agent_id":     "agy-mig",
	}, true)

	movedTargetWS := ""
	h.SetSessionMover(func(ctx context.Context, agentID, sessionID, targetWorkspace string) (map[string]any, error) {
		movedTargetWS = targetWorkspace
		return st.UpdateSession(ctx, agentID, sessionID, map[string]any{
			"workspace":    targetWorkspace,
			"project_id":   nil,
			"project_name": nil,
		})
	})
	reloadedCount := 0
	h.SetOnConciergeSettingsUpdated(func(context.Context) {
		reloadedCount++
	})

	migRaw, err := h.Invoke(ctx, "mind.realms.migrate_session", map[string]any{
		"realm":                 "work",
		"agent_id":              "agy-mig",
		"session_id":            "sess-mig-1",
		"replace_old_workspace": oldLegacyWS,
		"unbind_legacy_project": true,
		"set_active":            true,
		"ensure_nightly":        true,
	})
	if err != nil {
		t.Fatalf("mind.realms.migrate_session: %v", err)
	}
	migRes := migRaw.(map[string]any)
	if migRes["ok"] != true || migRes["realm_id"] != "realm_work" || migRes["concierge_updated"] != true {
		t.Fatalf("unexpected migrate_session result: %+v", migRes)
	}
	if !noosphere.IsManagedNoosphereWorkspace(movedTargetWS) {
		t.Fatalf("expected session moved to managed noosphere workspace, got %q", movedTargetWS)
	}
	if reloadedCount != 1 {
		t.Fatalf("expected OnConciergeSettingsUpdated called once, got %d", reloadedCount)
	}

	// Verify bound schedule prompt had oldLegacyWS replaced with movedTargetWS
	rewritten, _ := st.GetSessionSchedule(ctx, boundSched.ID)
	if rewritten == nil || strings.Contains(rewritten.Prompt, oldLegacyWS) || !strings.Contains(rewritten.Prompt, movedTargetWS+"/notes.md") {
		t.Fatalf("expected schedule prompt rewritten to %s/notes.md, got %+v", movedTargetWS, rewritten)
	}

	// Verify nightly schedule was provisioned alongside the existing schedule
	allMigScheds, _ := st.ListSessionSchedules(ctx, "agy-mig", "sess-mig-1")
	if len(allMigScheds) != 2 {
		t.Fatalf("expected 2 schedules (1 rewritten + 1 nightly), got %d: %+v", len(allMigScheds), allMigScheds)
	}

	// Verify concierge:settings unbound legacy project & updated realm_session_keys
	pref, _ := st.GetPreference(ctx, "concierge:settings")
	cfgMap, _ := pref.Value.(map[string]any)
	if cfgMap["bound_project_key"] != "" || cfgMap["bound_project_name"] != "识海" || cfgMap["bound_workspace"] != movedTargetWS {
		t.Fatalf("expected legacy project unbound cleanly, got %+v", cfgMap)
	}
	if cfgMap["steward_session_key"] != "agy-mig::sess-mig-1" || cfgMap["active_realm_id"] != "realm_work" {
		t.Fatalf("expected active realm/steward session updated, got %+v", cfgMap)
	}
	rKeys, _ := cfgMap["realm_session_keys"].(map[string]any)
	if rKeys["realm_work"] != "agy-mig::sess-mig-1" {
		t.Fatalf("expected realm_session_keys[realm_work] set, got %+v", rKeys)
	}
}
