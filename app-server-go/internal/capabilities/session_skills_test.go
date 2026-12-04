package capabilities

import (
	"context"
	"encoding/json"
	"testing"
)

type stubAgentLookup struct {
	agents map[string]map[string]any
}

func (s stubAgentLookup) GetAgent(_ context.Context, id string) (map[string]any, error) {
	return s.agents[id], nil
}

func TestSessionSkillsPrioritizesWorkspaceAndUserBeforeOfficialAndPlugins(t *testing.T) {
	env := newEnv("local")
	env.Info.Kind = "local"
	workspace := "/work/shop-app"

	// Workspace skill (tier 0)
	env.Files[workspace+"/.agents/skills/temu-flux-pricing/SKILL.md"] = []byte("---\nname: temu-flux-pricing\ndescription: Temu 活动定价提报\n---\n")
	// Workspace override of a global skill name
	env.Files[workspace+"/.codex/skills/custom-helper/SKILL.md"] = []byte("---\nname: custom-helper\ndescription: 工作区覆盖版\n---\n")

	// User custom global skill (tier 1)
	env.Files[env.P.Codex+"/skills/temu-price-recorder/SKILL.md"] = []byte("---\nname: temu-price-recorder\ndescription: 价格记录工具\n---\n")
	env.Files[env.P.Codex+"/skills/custom-helper/SKILL.md"] = []byte("---\nname: custom-helper\ndescription: 全局版\n---\n")
	// User installed community skill tracked in .skill-lock.json (tier 2)
	env.Files[env.P.Agents+"/skills/context7/SKILL.md"] = []byte("---\nname: context7\ndescription: 文档检索\n---\n")
	env.Files[env.P.Agents+"/.skill-lock.json"] = []byte(`{"skills":{"context7":{"source":"upstash/context7","sourceUrl":"https://github.com/upstash/context7"}}}`)

	// Official Astrorder skill (tier 3)
	env.Files[env.P.Codex+"/skills/astrorder-browser/SKILL.md"] = []byte("---\nname: astrorder-browser\ndescription: Control browser\n---\n")
	// Plugin skill (tier 3)
	env.Files[env.P.Codex+"/skills/wechat-mp-publish/SKILL.md"] = []byte("---\nname: wechat-mp-publish\ndescription: 发布公众号\n---\n")
	// Unrelated grok-only skill should be excluded when filtering for codex
	env.Files[env.P.Grok+"/skills/grok-only/SKILL.md"] = []byte("---\nname: grok-only\ndescription: Only for grok\n---\n")

	svc := serviceFor(env)
	svc.Agents = stubAgentLookup{
		agents: map[string]map[string]any{
			"codex-local": {"id": "codex-local", "kind": "codex", "connection_id": ""},
		},
	}
	svc.SetPluginSkillProvider(PluginSkillProviderFunc(func(context.Context) []PluginSkill {
		return []PluginSkill{
			{PluginID: "wechat-mp-secret", Name: "wechat-mp-publish", DisplayName: "微信公众号发布", Description: "发布草稿"},
		}
	}))

	res, err := svc.SessionSkills(context.Background(), SessionSkillsRequest{
		AgentID:   "codex-local",
		Workspace: workspace,
	})
	if err != nil {
		t.Fatalf("SessionSkills failed: %v", err)
	}
	if res.TargetID != "local" || res.AgentFamily != "codex" {
		t.Fatalf("unexpected header: %+v", res)
	}

	gotNames := make([]string, 0, len(res.Items))
	byName := map[string]SessionSkill{}
	for _, item := range res.Items {
		gotNames = append(gotNames, item.Name)
		byName[item.Name] = item
	}
	if _, leaked := byName["grok-only"]; leaked {
		t.Fatalf("grok-only skill leaked into codex session: %v", gotNames)
	}

	wantOrder := []string{
		"custom-helper",       // tier 0 (workspace overrides global)
		"temu-flux-pricing",   // tier 0 (workspace)
		"temu-price-recorder", // tier 1 (user custom)
		"context7",            // tier 2 (user installed)
		"astrorder-browser",   // tier 3 (official)
		"wechat-mp-publish",   // tier 3 (plugin)
	}
	if len(gotNames) != len(wantOrder) {
		raw, _ := json.MarshalIndent(res.Items, "", "  ")
		t.Fatalf("order mismatch:\ngot:  %v\nwant: %v\nitems: %s", gotNames, wantOrder, string(raw))
	}
	for i, want := range wantOrder {
		if gotNames[i] != want {
			t.Fatalf("index %d: got %q, want %q (all=%v)", i, gotNames[i], want, gotNames)
		}
	}

	if byName["custom-helper"].Scope != "workspace" || byName["custom-helper"].Description != "工作区覆盖版" {
		t.Fatalf("workspace override failed: %+v", byName["custom-helper"])
	}
	if !byName["temu-price-recorder"].IsUser || byName["temu-price-recorder"].Origin != "user" || byName["temu-price-recorder"].Tier != 1 {
		t.Fatalf("user custom skill metadata wrong: %+v", byName["temu-price-recorder"])
	}
	if !byName["context7"].IsUser || byName["context7"].Tier != 2 {
		t.Fatalf("user installed skill metadata wrong: %+v", byName["context7"])
	}
	if byName["astrorder-browser"].IsUser || byName["astrorder-browser"].Origin != "official" || byName["astrorder-browser"].DisplayName == "" {
		t.Fatalf("official skill metadata wrong: %+v", byName["astrorder-browser"])
	}
	if byName["wechat-mp-publish"].IsUser || byName["wechat-mp-publish"].Origin != "plugin" || byName["wechat-mp-publish"].DisplayName != "微信公众号发布" {
		t.Fatalf("plugin skill metadata wrong: %+v", byName["wechat-mp-publish"])
	}
}

func TestSessionSkillsHTTPHandlerRoute(t *testing.T) {
	env := newEnv("local")
	env.Info.Kind = "local"
	env.Files[env.P.Codex+"/skills/my-pricing/SKILL.md"] = []byte("---\nname: my-pricing\ndescription: 我的定价技能\n---\n")
	h := NewHandler(serviceFor(env), nil)

	status, body := call(t, h, "GET", "/api/v1/skills/session?agent_kind=codex", nil)
	if status != 200 {
		t.Fatalf("status=%d body=%v", status, body)
	}
	items, _ := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 skill, got %v", items)
	}
}

func TestSessionSkillsAntigravityPluginsAndCacheRefresh(t *testing.T) {
	env := newEnv("ssh:wsl")
	env.Info.Kind = "ssh"
	workspace := "/home/u/repo"

	// Workspace user skill
	env.Files[workspace+"/.agents/skills/braun-ui-icon-production/SKILL.md"] = []byte("---\nname: braun-ui-icon-production\ndescription: Braun 图标生产\n---\n")
	// Global user skill in ~/.gemini/config/skills
	env.Files[env.P.Antigravity+"/skills/agently-mail/SKILL.md"] = []byte("---\nname: agently-mail\ndescription: 邮件助手\n---\n")
	// Enabled plugin skill
	env.Files[env.P.Antigravity+"/plugins/modern-web-guidance/plugin.json"] = []byte(`{"name":"modern-web-guidance"}`)
	env.Files[env.P.Antigravity+"/plugins/modern-web-guidance/skills/modern-web-guidance/SKILL.md"] = []byte("---\nname: modern-web-guidance\ndescription: Web best practices\n---\n")
	// Disabled plugin skill
	env.Files[env.P.Antigravity+"/plugins/disabled-plug/plugin.json"] = []byte(`{"name":"disabled-plug","disabled":true}`)
	env.Files[env.P.Antigravity+"/plugins/disabled-plug/skills/hidden-skill/SKILL.md"] = []byte("---\nname: hidden-skill\ndescription: Should not show\n---\n")

	svc := serviceFor(env)
	res, err := svc.SessionSkills(context.Background(), SessionSkillsRequest{
		AgentKind:    "antigravity-ssh",
		ConnectionID: "ssh:wsl",
		Workspace:    workspace,
	})
	if err != nil {
		t.Fatalf("SessionSkills failed: %v", err)
	}
	got := make([]string, 0, len(res.Items))
	for _, item := range res.Items {
		got = append(got, item.Name)
	}
	want := []string{"braun-ui-icon-production", "agently-mail", "modern-web-guidance"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}

	// Add a new skill on disk: cached call should still return 3 items, refresh=true should see 4.
	env.Files[workspace+"/.agents/skills/new-skill/SKILL.md"] = []byte("---\nname: new-skill\ndescription: 新增技能\n---\n")
	cachedRes, err := svc.SessionSkills(context.Background(), SessionSkillsRequest{
		AgentKind:    "antigravity-ssh",
		ConnectionID: "ssh:wsl",
		Workspace:    workspace,
	})
	if err != nil || len(cachedRes.Items) != 3 {
		t.Fatalf("expected cached 3 items, got len=%d err=%v", len(cachedRes.Items), err)
	}
	refreshedRes, err := svc.SessionSkills(context.Background(), SessionSkillsRequest{
		AgentKind:    "antigravity-ssh",
		ConnectionID: "ssh:wsl",
		Workspace:    workspace,
		Refresh:      true,
	})
	if err != nil || len(refreshedRes.Items) != 4 {
		t.Fatalf("expected refreshed 4 items, got len=%d err=%v", len(refreshedRes.Items), err)
	}
}
