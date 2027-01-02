package shell_test

import (
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/shell"
	"astrorder.dev/mygo/internal/state"
)

// TestNavRailHiddenInteractionsSnapshots audits all 4 hidden Left NavRail features
// at full 1440×900 resolution in a live composed Workbench:
//  1. audit_nav_analytics_hover.png   — Hovering 统计 reveals floating 今日模型用量 card
//  2. audit_nav_accounts_hover.png    — Hovering 账号 reveals interactive Antigravity 额度 card with quota rows & 切换
//  3. audit_nav_sidebar_peek.png      — Collapsed sidebar + hovering 会话 reveals floating 项目会话 peek rail with 固定侧栏
//  4. audit_nav_noosphere_chat_home.png — Clicking 会话 while in a chat session enters 识海会话页 keeping 会话 active
func TestNavRailHiddenInteractionsSnapshots(t *testing.T) {
	fixedNow := time.Date(2026, 12, 28, 18, 30, 0, 0, time.Local)
	resetTS := fixedNow.Add(2*time.Hour + 45*time.Minute).Unix()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/analytics/usage":
			_ = json.NewEncoder(w).Encode(api.DirectUsageResponse{
				Range:   "today",
				Surface: "all",
				Summary: api.DirectUsageSummary{
					Requests:    186,
					TotalTokens: 16_420_000,
				},
				Models: []api.DirectUsageModelRow{
					{Provider: "antigravity", Model: "gemini-3-pro-high", Requests: 94, TotalTokens: 8_950_000},
					{Provider: "antigravity", Model: "claude-opus-4-6", Requests: 56, TotalTokens: 5_180_000},
					{Provider: "codex", Model: "gpt-5.4", Requests: 24, TotalTokens: 1_640_000},
					{Provider: "deepseek", Model: "deepseek-r1", Requests: 12, TotalTokens: 650_000},
				},
			})
		case "/api/v1/agy-accounts/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AccountTarget{
					{ID: "local", Name: "本机"},
					{ID: "ssh-c5f75ce2e7c847daabe75ea7", Name: "WSL"},
				},
			})
		case "/api/v1/agy-accounts":
			q := r.URL.Query()
			envID := q.Get("environment_id")
			accID := q.Get("account_id")
			if envID != "" && accID != "" {
				if accID == "acc-main" {
					_ = json.NewEncoder(w).Encode(api.AgyQuota{
						Plan: "Google AI Ultra",
						AsOf: fixedNow.Add(-4 * time.Minute).Format(time.RFC3339),
						Groups: []api.AgyQuotaGroup{
							{
								Name: "Gemini Models",
								Buckets: []api.AgyQuotaBucket{
									{ID: "g-5h", Name: "5h", Window: "5h", RemainingFraction: 0.91, ResetAt: resetTS},
									{ID: "g-wk", Name: "weekly", Window: "weekly", RemainingFraction: 0.76, ResetAt: resetTS + 86400*3},
								},
							},
							{
								Name: "Claude and GPT models",
								Buckets: []api.AgyQuotaBucket{
									{ID: "c-5h", Name: "5h", Window: "5h", RemainingFraction: 0.68, ResetAt: resetTS},
									{ID: "c-wk", Name: "weekly", Window: "weekly", RemainingFraction: 0.54, ResetAt: resetTS + 86400*3},
								},
							},
						},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(api.AgyQuota{
					Plan: "Google AI Pro",
					AsOf: fixedNow.Add(-11 * time.Minute).Format(time.RFC3339),
					Groups: []api.AgyQuotaGroup{
						{
							Name: "Gemini Models",
							Buckets: []api.AgyQuotaBucket{
								{ID: "g-5h", Name: "5h", Window: "5h", RemainingFraction: 0.24, ResetAt: resetTS},
							},
						},
						{
							Name: "Claude and GPT models",
							Buckets: []api.AgyQuotaBucket{
								{ID: "c-5h", Name: "5h", Window: "5h", RemainingFraction: 0.0, ResetAt: resetTS},
							},
						},
					},
				})
				return
			}
			if envID != "" {
				_ = json.NewEncoder(w).Encode(api.AgyAccountState{
					CurrentAccountID:       "acc-main",
					QuotaSupported:         true,
					IsolatedQuotaSupported: true,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgyAccount{
					{ID: "acc-main", Name: "陆维 · 主力 Ultra", Current: true},
					{ID: "acc-backup", Name: "研发备用 Pro", Current: false},
				},
			})
		case "/api/v1/noosphere/overview":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"active_realm_id": "realm_work",
				"realms": []api.NoosphereRealm{
					{ID: "realm_work", Slug: "work", Name: "工作"},
					{ID: "realm_life", Slug: "life", Name: "生活"},
					{ID: "realm_invest", Slug: "invest", Name: "个人投资"},
				},
				"live_sessions": []api.NoosphereLiveSessionLink{
					{RealmID: "realm_work", AgentID: "ag-agy", SessionID: "s-noo-work"},
				},
				"stats": map[string]any{
					"pending_proposals": 3,
					"conflict_count":    2,
					"memory_count":      120,
					"principle_count":   42,
				},
			})
		case "/api/v1/sessions/s-noo-work/messages":
			msgs := []api.Message{
				{ID: "nm1", Role: "user", Content: "梳理今天工作域最优先的三件事", CreatedAt: fixedNow.Add(-8 * time.Minute).Format(time.RFC3339)},
				{ID: "nm2", Role: "assistant", Content: "1. 完成 MyGo 左侧导航隐藏交互 1:1 对齐（统计悬浮窗、账号配额悬浮窗、折叠侧栏悬浮预览与识海对话快捷入口）\n2. 核验三端产物与 1440×900 视觉快照\n3. 同步独立预览目录供验收", CreatedAt: fixedNow.Add(-7 * time.Minute).Format(time.RFC3339)},
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":    msgs,
				"messages": msgs,
			})
		case "/api/v1/noosphere/self":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"unread_count": 1,
				"summary":      "待确认 1 条记忆提案",
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.ActiveRoute = state.RouteChat
		s.PendingInboxCount = 7
		s.MeetingRecording = true
		s.GroupsBusy = true
		s.Noosphere.ConciergeBound = true
		s.Noosphere.ActiveRealmID = "realm_work"
		s.Noosphere.Glance = api.NoosphereGlance{
			ActiveRealmID:   "realm_work",
			ActiveRealmName: "工作域",
			PendingCount:    3,
			ConflictCount:   2,
			MemoryCount:     120,
			PrincipleCount:  42,
			Realms: []api.NoosphereRealm{
				{ID: "realm_work", Slug: "work", Name: "工作"},
				{ID: "realm_life", Slug: "life", Name: "生活"},
				{ID: "realm_invest", Slug: "invest", Name: "个人投资"},
			},
			LiveSessions: []api.NoosphereLiveSessionLink{
				{RealmID: "realm_work", AgentID: "ag-agy", SessionID: "s-noo-work"},
			},
			GeneratedAt: fixedNow.Format(time.RFC3339),
		}
		s.Integrations = []api.IntegrationItem{
			{
				ID:        "intg-mag",
				Name:      "",
				URL:       "https://mag.651971564.xyz/?view=usage",
				IconType:  "auto",
				IconValue: `data:image/svg+xml;utf8,<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><style>path{fill:#1c1c1e}@media (prefers-color-scheme:dark){path{fill:#f2f2f2}}</style><path d="M12 2L2 7l10 5 10-5-10-5zM2 17l10 5 10-5M2 12l10 5 10-5"/></svg>`,
				OpenMode:  "embed",
				Visible:   true,
			},
		}
		s.Agents = map[string]api.Agent{
			"ag-agy": {ID: "ag-agy", Kind: "antigravity-ssh", Name: "Antigravity · WSL", Status: "connected", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7"},
		}
		s.Projects = []api.Project{
			{ID: "proj-ao", ProjectID: "proj-ao", AgentID: "ag-agy", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", ProjectName: "astrorder", Workspace: "/home/luwei/workspace/glwlg/astrorder", UpdatedAt: fixedNow.Format(time.RFC3339)},
		}
		s.Sessions = map[string]api.Session{
			api.ScopeKey("ag-agy", "s-main"): {
				ID: "s-main", AgentID: "ag-agy", Title: "功能迭代", ProjectID: "proj-ao", ProjectName: "astrorder",
				Workspace: "/home/luwei/workspace/glwlg/astrorder", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", Status: "running",
				UpdatedAt: fixedNow.Format(time.RFC3339),
			},
			api.ScopeKey("ag-agy", "s-bg"): {
				ID: "s-bg", AgentID: "ag-agy", Title: "参考Go项目优化思路分析本项目", ProjectID: "proj-ao", ProjectName: "astrorder",
				Workspace: "/home/luwei/workspace/glwlg/astrorder", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", Status: "running",
				UpdatedAt: fixedNow.Add(-1 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-agy", "s-noo-work"): {
				ID: "s-noo-work", AgentID: "ag-agy", Title: "工作域 · 识海主对话",
				Workspace: "/home/luwei/.astrorder/noosphere-realms/work", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", Status: "idle",
				UpdatedAt: fixedNow.Add(-5 * time.Minute).Format(time.RFC3339),
			},
		}
		s.UnreadSessions[api.ScopeKey("ag-agy", "s-bg")] = true
		s.Messages[api.ScopeKey("ag-agy", "s-main")] = []api.Message{
			{ID: "m1", Role: "user", Content: "请核对左侧边栏全部隐藏交互", CreatedAt: fixedNow.Add(-2 * time.Minute).Format(time.RFC3339)},
			{ID: "m2", Role: "assistant", Content: "已按原版 WebView 1:1 补齐统计悬浮窗、账号配额悬浮窗、折叠侧栏悬浮预览与识海对话快捷入口。", CreatedAt: fixedNow.Add(-1 * time.Minute).Format(time.RFC3339)},
		}
		s.Messages[api.ScopeKey("ag-agy", "s-noo-work")] = []api.Message{
			{ID: "nm1", Role: "user", Content: "梳理今天工作域最优先的三件事", CreatedAt: fixedNow.Add(-8 * time.Minute).Format(time.RFC3339)},
			{ID: "nm2", Role: "assistant", Content: "1. 完成 MyGo 左侧导航隐藏交互 1:1 对齐\n2. 核验三端产物与性能埋点\n3. 准备下阶段发布清单", CreatedAt: fixedNow.Add(-7 * time.Minute).Format(time.RFC3339)},
		}
		s.ActiveSessionKey = api.ScopeKey("ag-agy", "s-main")
		s.EnabledPlugins["workspace-analytics-gateway"] = true
		s.EnabledPlugins["workspace-noosphere"] = true
	})

	client := api.NewClient(api.Config{BaseURL: srv.URL})
	wb := shell.NewWorkbench(st, client, nil)
	defer wb.Stop()

	ui.TakeTurn(t)
	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%v", want, tt.Texts())
	}

	snapDir := "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"

	// 1. Hover 统计 -> audit_nav_analytics_hover.png
	statRect, ok := tt.Find("统计")
	if !ok {
		t.Fatalf("missing 统计 nav button")
	}
	tt.MoveTo(ui.Point{X: statRect.X + statRect.W/2, Y: statRect.Y + statRect.H/2})
	tt.Advance(180 * time.Millisecond)
	waitText("今日模型用量")
	waitText("gemini-3-pro-high")
	saveNavSnapPNG(t, filepath.Join(snapDir, "audit_nav_analytics_hover.png"), tt.Image())

	// 2. Hover 账号 -> audit_nav_accounts_hover.png
	accRect, ok := tt.Find("账号")
	if !ok {
		t.Fatalf("missing 账号 nav button")
	}
	tt.MoveTo(ui.Point{X: accRect.X + accRect.W/2, Y: accRect.Y + accRect.H/2})
	tt.Advance(180 * time.Millisecond)
	waitText("Antigravity 额度")
	waitText("陆维 · 主力 Ultra")
	waitText("91%")
	saveNavSnapPNG(t, filepath.Join(snapDir, "audit_nav_accounts_hover.png"), tt.Image())

	// Dismiss hover card
	tt.MoveTo(ui.Point{X: 900, Y: 500})
	tt.Advance(260 * time.Millisecond)

	// 3. Collapse sidebar & hover 会话 -> audit_nav_sidebar_peek.png
	st.Update(func(s *state.State) { s.Sidebar.Collapsed = true })
	tt.Advance(240 * time.Millisecond)
	chatRect, ok := tt.Find("会话")
	if !ok {
		t.Fatalf("missing 会话 nav button")
	}
	tt.MoveTo(ui.Point{X: chatRect.X + chatRect.W/2, Y: chatRect.Y + chatRect.H/2})
	tt.Advance(180 * time.Millisecond)
	waitText("固定侧栏")
	saveNavSnapPNG(t, filepath.Join(snapDir, "audit_nav_sidebar_peek.png"), tt.Image())

	// 4. Uncollapse sidebar & click 会话 while inside normal session -> enters 识海会话页 -> audit_nav_noosphere_chat_home.png
	st.Update(func(s *state.State) { s.Sidebar.Collapsed = false })
	tt.Advance(240 * time.Millisecond)
	if err := tt.Click("会话"); err != nil {
		t.Fatalf("click 会话 to enter noosphere chat home: %v", err)
	}
	waitText("识海消息")
	waitText("120 记忆 · 42 准则")
	waitText("梳理今天工作域最优先的三件事")
	saveNavSnapPNG(t, filepath.Join(snapDir, "audit_nav_noosphere_chat_home.png"), tt.Image())

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes outside handlers: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func saveNavSnapPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		path = filepath.Join(t.TempDir(), filepath.Base(path))
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create snapshot %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode snapshot %s: %v", path, err)
	}
}
