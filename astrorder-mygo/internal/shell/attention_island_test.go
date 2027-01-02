package shell

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func saveVerifyPNG(t *testing.T, name string, img *image.RGBA) {
	t.Helper()
	dir := os.Getenv("ASTRORDER_VERIFY_SHOT_DIR")
	if dir == "" {
		return
	}
	if img == nil {
		t.Fatalf("nil screenshot image for %s", name)
	}
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("skip saving %s: %v", path, err)
		return
	}
	f, err := os.Create(path)
	if err != nil {
		t.Logf("skip saving %s: %v", path, err)
		return
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

func makeAttentionIslandTestWorkbench(t *testing.T, withMessages bool, withBgSessions bool) (*Workbench, *state.Store) {
	t.Helper()
	now := time.Now().UTC()
	st := state.NewStore()
	sessions := []api.Session{
		{
			ID:                      "sess-active",
			AgentID:                 "ag-agy",
			Title:                   "重构聊天工作台布局",
			ProjectID:               "proj-ao",
			ProjectName:             "astrorder",
			Workspace:               "/home/luwei/workspace/glwlg/astrorder",
			ConnectionID:            "wsl",
			Status:                  "idle",
			SelectedModelProvider:   "antigravity",
			SelectedModel:           "gemini-neon-high",
			SelectedReasoningEffort: "high",
			SelectedApprovalMode:    "auto",
			WorktreeBranch:          "master",
			UpdatedAt:               now.Format(time.RFC3339),
		},
	}
	if withBgSessions {
		sessions = append(sessions,
			api.Session{
				ID:           "sess-bg-run",
				AgentID:      "ag-agy",
				Title:        "参考Go项目优化思路分析",
				ProjectID:    "proj-ao",
				ProjectName:  "astrorder",
				Workspace:    "/home/luwei/workspace/glwlg/astrorder",
				ConnectionID: "wsl",
				Status:       "running",
				UpdatedAt:    now.Add(-1 * time.Minute).Format(time.RFC3339),
			},
			api.Session{
				ID:           "sess-bg-unread",
				AgentID:      "ag-codex",
				Title:        "会议声纹识别与纪要优化",
				ProjectID:    "proj-ao",
				ProjectName:  "astrorder",
				Workspace:    "/home/luwei/workspace/glwlg/astrorder",
				ConnectionID: "wsl",
				Status:       "idle",
				UpdatedAt:    now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
		)
	}

	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "ag-agy", Kind: "antigravity", Name: "Antigravity · WSL", Status: "ready", ConnectionID: "wsl"},
			{ID: "ag-codex", Kind: "codex", Name: "Codex · WSL", Status: "ready", ConnectionID: "wsl"},
		},
		Projects: []api.Project{
			{
				ID:          "proj-ao",
				ProjectID:   "proj-ao",
				AgentID:     "ag-agy",
				ProjectName: "astrorder",
				Workspace:   "/home/luwei/workspace/glwlg/astrorder",
				UpdatedAt:   now.Format(time.RFC3339),
			},
		},
		Sessions: sessions,
	})
	st.SetActiveSession("ag-agy", "sess-active")
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Dark = false
		s.PerfHUDVisible = false
		s.Sidebar.Collapsed = false
		s.Sidecar.Open = false
		s.Sidecar.Width = 540
		s.ActiveRoute = state.RouteChat
		s.Noosphere.ChatHomeActive = false
		if s.EnabledPlugins == nil {
			s.EnabledPlugins = make(map[string]bool)
		}
		s.EnabledPlugins["workspace-collab-stage"] = false
		if withBgSessions {
			s.UnreadSessions[api.ScopeKey("ag-codex", "sess-bg-unread")] = true
		}
		s.Composer.SelectedModel = "gemini-neon-high"
		s.Composer.SelectedEffort = "high"
		s.Composer.WorktreeBranch = "master"
		s.UsageBySession[api.ScopeKey("ag-agy", "sess-active")] = api.SessionUsage{
			ContextWindow:   1_049_000,
			LastInputTokens: 128_400,
			UsedPercentage:  12.2,
		}
		s.Sidecar.GitStatus = api.GitStatus{
			Workspace:     "/home/luwei/workspace/glwlg/astrorder",
			CurrentBranch: "master",
			ChangedFiles:  4,
			Insertions:    142,
			Deletions:     28,
		}
	})

	if withMessages {
		st.SetMessages("ag-agy", "sess-active", []api.Message{
			{
				ID:        "m-u1",
				AgentID:   "ag-agy",
				SessionID: "sess-active",
				Role:      "user",
				Kind:      "message",
				Text:      "请确认灵动岛、会话消息区与输入框均相对整个窗口水平居中，并且点击灵动岛只展开列表、点列表项才切会话。",
				CreatedAt: now.Add(-3 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:        "m-a1",
				AgentID:   "ag-agy",
				SessionID: "sess-active",
				Role:      "assistant",
				Kind:      "message",
				Model:     "gemini-neon-high",
				Text:      "已完成 **1:1 光学居中与灵动岛交互对齐**：\n\n1. **灵动岛水平居中**：固定相对全窗口宽度 `winW / 2` 居中，不受左侧 `NavRail + Sidebar` 或右侧 `Sidecar` 偏移影响。\n2. **点击展开而非误切会话**：点击折叠灵动岛仅切换列表展开/收起；仅点击展开列表内的会话行才跳转。\n3. **消息列与输入框光学居中**：在宽屏窗口中自动补偿左侧栏不对称宽度，窄屏或打开工作台时自动回退防裁剪。\n4. **应用内通知从灵动岛弹出**：主窗口通知直接从顶部居中灵动岛胶囊弹出并自动过期隐藏。",
				CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
		}, "")
	} else {
		st.SetMessages("ag-agy", "sess-active", nil, "")
	}

	wb := NewWorkbench(st, nil, nil)
	t.Cleanup(wb.Stop)
	return wb, st
}

func assertCleanShellReactivity(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if tt == nil {
		return
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned signal writes outside handlers: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects reading no signals: %v", se)
	}
}

// Task #13: Clicking collapsed Attention Island pill ONLY toggles expand/collapse —
// it MUST NEVER immediately switch sessions! Only clicking a session row inside the
// expanded dropdown switches sessions; Escape, outside click, and dismiss × all work cleanly.
func TestAttentionIslandClickBehavior(t *testing.T) {
	ui.TakeTurn(t)
	wb, st := makeAttentionIslandTestWorkbench(t, true, true)

	tt := ui.NewTester(wb.View, 1600, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	activeKey := func() string {
		var k string
		st.Read(func(s *state.State) { k = s.ActiveSessionKey })
		return k
	}
	wantInitial := api.ScopeKey("ag-agy", "sess-active")
	if got := activeKey(); got != wantInitial {
		t.Fatalf("initial ActiveSessionKey = %q, want %q", got, wantInitial)
	}

	// Verify collapsed pill is visible at top-center while dropdown is closed.
	islandRect := wb.AttentionIslandBounds()
	if islandRect.W <= 0 || !tt.HasText("展开活动会话列表") && !tt.HasText("参考Go项目优化思路分析") {
		t.Fatalf("expected collapsed Attention Island pill visible; rect=%+v texts=%v", islandRect, tt.Texts())
	}
	if tt.HasText("活动会话 (2)") {
		t.Fatalf("expected Attention Island dropdown collapsed initially")
	}

	// 1. Click directly on the collapsed pill body (headline area, NOT the sidebar!) ->
	// MUST ONLY expand the session list, NEVER switch sessions!
	tt.ClickAt(ui.Point{X: islandRect.X + islandRect.W*0.35, Y: islandRect.Y + islandRect.H*0.5})
	tt.Frame()

	if got := activeKey(); got != wantInitial {
		t.Fatalf("clicking collapsed Attention Island switched ActiveSessionKey to %q, MUST remain %q", got, wantInitial)
	}
	if !wb.island.expanded || !tt.HasText("活动会话 (2)") || !tt.HasText("会议声纹识别与纪要优化") {
		t.Fatalf("clicking collapsed pill should expand dropdown listing all active/unread sessions; expanded=%v texts=%v",
			wb.island.expanded, tt.Texts())
	}

	// Capture 1600x900 expanded island verification screenshot when ASTRORDER_VERIFY_SHOT_DIR is set.
	saveVerifyPNG(t, "verify_1600_island_expanded_list.png", tt.Image())

	// 2. Clicking the expanded pill header toggles it back to collapsed without switching sessions.
	if err := tt.Click("收起活动会话列表"); err != nil {
		t.Fatalf("click collapse header failed: %v", err)
	}
	tt.Frame()
	if wb.island.expanded || tt.HasText("活动会话 (2)") {
		t.Fatalf("expected second pill click to collapse dropdown; expanded=%v", wb.island.expanded)
	}
	if got := activeKey(); got != wantInitial {
		t.Fatalf("collapsing pill must not switch session; got %q", got)
	}

	// 3. Re-expand and press Escape -> collapses cleanly.
	if err := tt.Click("展开活动会话列表"); err != nil {
		t.Fatalf("re-expand pill failed: %v", err)
	}
	tt.Frame()
	if !wb.island.expanded {
		t.Fatalf("expected expanded after clicking toggle")
	}
	tt.KeyPress(0, ui.KeyEscape)
	tt.KeyUp(0, ui.KeyEscape)
	tt.Frame()
	if wb.island.expanded {
		t.Fatalf("Escape should collapse expanded Attention Island dropdown")
	}

	// 4. Re-expand and click outside the island -> collapses cleanly.
	if err := tt.Click("展开活动会话列表"); err != nil {
		t.Fatalf("re-expand before outside click failed: %v", err)
	}
	tt.Frame()
	if !wb.island.expanded {
		t.Fatalf("expected expanded before outside click")
	}
	tt.ClickAt(ui.Point{X: 800, Y: 520})
	tt.Frame()
	if wb.island.expanded {
		t.Fatalf("clicking outside should collapse expanded Attention Island dropdown")
	}
	if got := activeKey(); got != wantInitial {
		t.Fatalf("outside click must not switch session; got %q", got)
	}

	// 5. Re-expand and click a specific session row inside the dropdown -> jumps to that session & closes dropdown!
	if err := tt.Click("展开活动会话列表"); err != nil {
		t.Fatalf("re-expand before row click failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("切换到 会议声纹识别与纪要优化"); err != nil {
		t.Fatalf("click dropdown session row failed: %v", err)
	}
	tt.Frame()
	wantTarget := api.ScopeKey("ag-codex", "sess-bg-unread")
	if got := activeKey(); got != wantTarget {
		t.Fatalf("clicking dropdown row did not switch session: got %q, want %q", got, wantTarget)
	}
	if wb.island.expanded {
		t.Fatalf("dropdown should close after selecting a session row")
	}

	// 6. Dismiss × hides passive pill until new activity arrives.
	if err := tt.Click("暂时隐藏状态岛"); err != nil {
		t.Fatalf("click dismiss × failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if r := wb.AttentionIslandBounds(); r.W != 0 {
		t.Fatalf("expected island pill hidden after dismiss ×; rect=%+v", r)
	}
	// New unread session arrives -> signature changes -> island reappears automatically!
	st.Update(func(s *state.State) {
		s.UnreadSessions[wantInitial] = true
	})
	tt.Frame()
	tt.Frame()
	if r := wb.AttentionIslandBounds(); r.W <= 0 {
		t.Fatalf("expected island pill to reappear when new unread activity arrives; rect=%+v", r)
	}
	assertCleanShellReactivity(t, tt)
}

// Task #12: Full-window horizontal centering (center == winW / 2) for Attention Island,
// Chat reading column, Welcome/Empty screen, and Composer on wide 1600px / 1920px windows
// (both Sidebar open & collapsed), plus unclipped clamping on narrow 1100px & Sidecar-open windows.
func TestAttentionIslandAndChatScreenCentering(t *testing.T) {
	ui.TakeTurn(t)
	wb, st := makeAttentionIslandTestWorkbench(t, true, true)

	assertCentered := func(label string, r ui.Rect, winW float32) {
		t.Helper()
		if r.W <= 0 {
			t.Fatalf("%s has zero width: %+v", label, r)
		}
		cx := r.X + r.W/2
		wantCX := winW / 2
		if math.Abs(float64(cx-wantCX)) > 1.5 {
			t.Fatalf("%s X-center = %.1f (rect=%+v), want winW/2 = %.1f", label, cx, r, wantCX)
		}
	}

	// 1. 1600x900, Sidebar OPEN (NavRail 56 + Sidebar 272 = 328), Sidecar CLOSED.
	tt := ui.NewTester(wb.View, 1600, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	assertCentered("1600px collapsed Attention Island", wb.AttentionIslandBounds(), 1600)
	colRect := wb.ChatView().ReadingColumnBounds()
	compRect := wb.ChatView().ComposerBounds()
	assertCentered("1600px Chat reading column", colRect, 1600)
	assertCentered("1600px Chat composer", compRect, 1600)
	if colRect.X < theme.NavRailWidth+theme.SidebarWidth+20 || colRect.X+colRect.W > 1600-20 {
		t.Fatalf("1600px reading column clipped: %+v", colRect)
	}

	// Save 1600x900 verification screenshot when ASTRORDER_VERIFY_SHOT_DIR is set.
	saveVerifyPNG(t, "verify_1600_island_collapsed_centered_chat.png", tt.Image())

	// Expand island at 1600x900 and verify expanded popover is ALSO centered at winW/2 = 800.
	if err := tt.Click("展开活动会话列表"); err != nil {
		t.Fatalf("expand at 1600px failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	assertCentered("1600px expanded Attention Island", wb.AttentionIslandBounds(), 1600)
	// Collapse back for subsequent layout checks.
	wb.island.expanded = false
	wb.islandRev().Bump()
	tt.Frame()

	// 2. 1920x1080, Sidebar OPEN (328), Sidecar CLOSED.
	tt.Resize(1920, 1080)
	tt.Frame()
	tt.Frame()
	assertCentered("1920px Attention Island", wb.AttentionIslandBounds(), 1920)
	assertCentered("1920px Chat reading column", wb.ChatView().ReadingColumnBounds(), 1920)
	compRect = wb.ChatView().ComposerBounds()
	assertCentered("1920px Chat composer", compRect, 1920)
	if compRect.W < 1200 {
		t.Fatalf("1920px composer width unexpectedly narrow: %.1f", compRect.W)
	}

	// 3. 1600x900, Sidebar COLLAPSED (56), Sidecar CLOSED -> full 1280px reading column centered at 800!
	st.Update(func(s *state.State) { s.Sidebar.Collapsed = true })
	tt.Resize(1600, 900)
	tt.Advance(240 * time.Millisecond) // complete 180ms sidebar collapse animation + post-layout settle
	tt.Frame()
	tt.Frame()
	assertCentered("1600px sidebar-collapsed Attention Island", wb.AttentionIslandBounds(), 1600)
	assertCentered("1600px sidebar-collapsed reading column", wb.ChatView().ReadingColumnBounds(), 1600)
	compRect = wb.ChatView().ComposerBounds()
	assertCentered("1600px sidebar-collapsed composer", compRect, 1600)
	if math.Abs(float64(compRect.W-theme.MaxReadingWidth)) > 1.5 {
		t.Fatalf("1600px sidebar-collapsed composer W = %.1f, want %.1f", compRect.W, theme.MaxReadingWidth)
	}

	// 4. 1600x900, Welcome / Empty Session with Sidebar OPEN -> welcome stage & composer centered at 800!
	st.Update(func(s *state.State) { s.Sidebar.Collapsed = false })
	st.SetMessages("ag-agy", "sess-active", nil, "")
	tt.Advance(240 * time.Millisecond) // complete 180ms sidebar expand animation + post-layout settle
	tt.Frame()
	tt.Frame()
	assertCentered("1600px welcome stage", wb.ChatView().ReadingColumnBounds(), 1600)
	assertCentered("1600px welcome composer", wb.ChatView().ComposerBounds(), 1600)

	// Restore messages for narrow & sidecar checks.
	st.SetMessages("ag-agy", "sess-active", []api.Message{
		{ID: "m1", AgentID: "ag-agy", SessionID: "sess-active", Role: "user", Kind: "message", Text: "窄屏与侧栏测试"},
		{ID: "m2", AgentID: "ag-agy", SessionID: "sess-active", Role: "assistant", Kind: "message", Text: "内容不会在左右裁剪。"},
	}, "")

	// 5. Narrow 1100x800, Sidebar OPEN (328), Sidecar CLOSED -> cleanly clamped, ZERO clipping!
	tt.Resize(1100, 800)
	tt.Frame()
	tt.Frame()
	assertCentered("1100px Attention Island", wb.AttentionIslandBounds(), 1100)
	leftEdge := theme.NavRailWidth + theme.SidebarWidth
	colRect = wb.ChatView().ReadingColumnBounds()
	compRect = wb.ChatView().ComposerBounds()
	if colRect.X < leftEdge+20 || colRect.X+colRect.W > 1100-20 {
		t.Fatalf("1100px reading column clipped: col=%+v host=[%.0f, 1100]", colRect, leftEdge)
	}
	if compRect.X < leftEdge+20 || compRect.X+compRect.W > 1100-20 || compRect.W < 700 {
		t.Fatalf("1100px composer clipped or squeezed: comp=%+v host=[%.0f, 1100]", compRect, leftEdge)
	}

	// 6. 1600x900 with Sidecar OPEN (540px) -> Attention Island still at winW/2, chat cleanly unclipped inside center pane!
	tt.Resize(1600, 900)
	st.Update(func(s *state.State) {
		s.Sidecar.Open = true
		s.Sidecar.Width = 540
	})
	tt.Frame()
	tt.Frame()
	assertCentered("1600px sidecar-open Attention Island", wb.AttentionIslandBounds(), 1600)
	centerRight := float32(1600 - 540)
	colRect = wb.ChatView().ReadingColumnBounds()
	compRect = wb.ChatView().ComposerBounds()
	if colRect.X < leftEdge+20 || colRect.X+colRect.W > centerRight-20 {
		t.Fatalf("1600px sidecar-open reading column clipped: col=%+v center=[%.0f, %.0f]", colRect, leftEdge, centerRight)
	}
	if compRect.X < leftEdge+20 || compRect.X+compRect.W > centerRight-20 {
		t.Fatalf("1600px sidecar-open composer clipped: comp=%+v center=[%.0f, %.0f]", compRect, leftEdge, centerRight)
	}
	assertCleanShellReactivity(t, tt)
}

// Task #17: Main-window in-app notifications pop directly out of the top-center Dynamic Island
// (centered at winW/2, works with & without background sessions, on Chat and non-Chat routes,
// auto-hides after TTL, dismisses on ×, and never leaks ToastWindowSettings into the main island).
func TestAttentionIslandToastNotifications(t *testing.T) {
	ui.TakeTurn(t)
	// Part A: No background sessions — island appears solely for main-window toast and auto-hides after TTL.
	// NewWorkbench wires SetSuppressMainToasts(true) by default so there MUST be zero duplicate top-right toasts!
	wb, st := makeAttentionIslandTestWorkbench(t, true, false)

	countText := func(tt *ui.Tester, target string) int {
		n := 0
		for _, txt := range tt.Texts() {
			if txt == target {
				n++
			}
		}
		return n
	}

	tt := ui.NewTesterWith(wb.View, 1600, 900, ui.TesterOptions{Now: time.Now()})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	if r := wb.AttentionIslandBounds(); r.W != 0 {
		t.Fatalf("expected Attention Island hidden with no background sessions and no toasts; rect=%+v", r)
	}

	// Settings-window toast MUST NOT pop in the main window's Attention Island!
	st.PushWindowToast(state.ToastWindowSettings, "设置窗口专属提示：已保存主题", state.ToastSuccess, 5*time.Second)
	tt.Frame()
	tt.Frame()
	if tt.HasText("设置窗口专属提示：已保存主题") || wb.AttentionIslandBounds().W != 0 {
		t.Fatalf("ToastWindowSettings leaked into main window Dynamic Island! rect=%+v texts=%v", wb.AttentionIslandBounds(), tt.Texts())
	}

	// Main-window toast pops out of top-center Dynamic Island at X-center == winW/2!
	st.PushWindowToast(state.ToastWindowMain, "已暂存到项目草稿箱", state.ToastSuccess, 3*time.Second)
	tt.Frame()
	tt.Frame()

	if !tt.HasText("已暂存到项目草稿箱") {
		t.Fatalf("expected main-window toast inside Dynamic Island; texts=%v", tt.Texts())
	}
	islandRect := wb.AttentionIslandBounds()
	if islandRect.W <= 0 || islandRect.Y > 24 {
		t.Fatalf("expected top-center Dynamic Island visible for toast; rect=%+v", islandRect)
	}
	if cx := islandRect.X + islandRect.W/2; math.Abs(float64(cx-800)) > 1.5 {
		t.Fatalf("toast Dynamic Island X-center = %.1f, want 800.0 (rect=%+v)", cx, islandRect)
	}
	// Verify toast text is strictly inside the top-center island and appears ONCE (zero duplicate top-right toast!).
	if cnt := countText(tt, "已暂存到项目草稿箱"); cnt != 1 {
		t.Fatalf("expected exactly 1 toast text node (zero duplicate top-right toast), got %d; texts=%v", cnt, tt.Texts())
	}
	msgRect, ok := tt.Find("已暂存到项目草稿箱")
	if !ok {
		t.Fatalf("toast message node not found")
	}
	if msgRect.X < islandRect.X-1 || msgRect.X+msgRect.W > islandRect.X+islandRect.W+1 || msgRect.Y > 60 {
		t.Fatalf("toast text not inside top-center Dynamic Island: msg=%+v island=%+v", msgRect, islandRect)
	}

	// Save 1600x900 verification screenshot when ASTRORDER_VERIFY_SHOT_DIR is set.
	saveVerifyPNG(t, "verify_1600_island_toast_notification.png", tt.Image())

	// Advancing past TTL auto-hides the notification and hides the island cleanly!
	tt.Advance(3500 * time.Millisecond)
	tt.Frame()
	if tt.HasText("已暂存到项目草稿箱") || wb.AttentionIslandBounds().W != 0 {
		t.Fatalf("expected toast to auto-expire & hide Dynamic Island; rect=%+v texts=%v", wb.AttentionIslandBounds(), tt.Texts())
	}
	assertCleanShellReactivity(t, tt)
	tt.Close()

	// Part B: Non-Chat route (RouteInbox) ALSO pops notifications from top-center Dynamic Island!
	// Use a fresh Tester so its virtual clock starts synced with store's wall clock (not shifted by Part A's Advance).
	wb.Navigate(state.RouteInbox, "")
	ttInbox := ui.NewTesterWith(wb.View, 1600, 900, ui.TesterOptions{Now: time.Now()})
	t.Cleanup(ttInbox.Close)
	st.PushWindowToast(state.ToastWindowMain, "已刷新行动收件箱", state.ToastInfo, 3*time.Second)
	ttInbox.Frame()
	ttInbox.Frame()
	if !ttInbox.HasText("已刷新行动收件箱") {
		t.Fatalf("expected toast on RouteInbox inside Dynamic Island")
	}
	if cnt := countText(ttInbox, "已刷新行动收件箱"); cnt != 1 {
		t.Fatalf("expected exactly 1 toast text node on RouteInbox (zero duplicate top-right toast), got %d", cnt)
	}
	islandRect = wb.AttentionIslandBounds()
	if cx := islandRect.X + islandRect.W/2; math.Abs(float64(cx-800)) > 1.5 {
		t.Fatalf("RouteInbox toast Dynamic Island X-center = %.1f, want 800.0", cx)
	}
	if inboxMsgRect, ok := ttInbox.Find("已刷新行动收件箱"); !ok || inboxMsgRect.X < islandRect.X-1 || inboxMsgRect.X+inboxMsgRect.W > islandRect.X+islandRect.W+1 {
		t.Fatalf("RouteInbox toast not inside Dynamic Island: msg=%+v island=%+v", inboxMsgRect, islandRect)
	}
	if err := ttInbox.Click("关闭通知"); err != nil {
		t.Fatalf("click toast dismiss button failed: %v", err)
	}
	ttInbox.Frame()
	if ttInbox.HasText("已刷新行动收件箱") {
		t.Fatalf("expected toast dismissed immediately after clicking 关闭通知")
	}
	assertCleanShellReactivity(t, ttInbox)

	// Part C: With active background sessions — toast foregrounds seamlessly AND expand chevron still opens list!
	wb2, st2 := makeAttentionIslandTestWorkbench(t, true, true)
	tt2 := ui.NewTesterWith(wb2.View, 1600, 900, ui.TesterOptions{Now: time.Now()})
	t.Cleanup(tt2.Close)
	tt2.Frame()
	tt2.Frame()

	st2.PushWindowToast(state.ToastWindowMain, "已复制 Markdown 回复", state.ToastSuccess, 4*time.Second)
	tt2.Frame()
	tt2.Frame()
	if !tt2.HasText("已复制 Markdown 回复") {
		t.Fatalf("expected foregrounded toast while background sessions active")
	}
	islandRect2 := wb2.AttentionIslandBounds()
	if cx := islandRect2.X + islandRect2.W/2; math.Abs(float64(cx-800)) > 1.5 {
		t.Fatalf("foregrounded toast Dynamic Island X-center = %.1f, want 800.0", cx)
	}
	// Expand chevron works even while a toast is foregrounded!
	if err := tt2.Click("展开活动会话列表"); err != nil {
		t.Fatalf("click expand chevron during foregrounded toast failed: %v", err)
	}
	tt2.Frame()
	if !tt2.HasText("活动会话 (2)") || !tt2.HasText("已复制 Markdown 回复") {
		t.Fatalf("expected both toast header and expanded session list visible simultaneously; texts=%v", tt2.Texts())
	}
	// Dismissing toast returns cleanly to normal background status pill!
	if err := tt2.Click("关闭通知"); err != nil {
		t.Fatalf("dismiss toast with background sessions failed: %v", err)
	}
	tt2.Frame()
	if tt2.HasText("已复制 Markdown 回复") || !tt2.HasText("参考Go项目优化思路分析") {
		t.Fatalf("expected return to background session island after dismissing toast; texts=%v", tt2.Texts())
	}
	assertCleanShellReactivity(t, tt2)
}

func TestAttentionIslandHydratesBootstrapUnreadAndNotifications(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Cursor: 250,
		Agents: []api.Agent{
			{ID: "ag-agy", Name: "Antigravity · WSL", Kind: "antigravity", Status: "ready"},
		},
		Sessions: []api.Session{
			{
				ID:        "sess-active",
				AgentID:   "ag-agy",
				Title:     "当前会话",
				Status:    "idle",
				UpdatedAt: "2026-12-29T12:10:00+08:00",
			},
			{
				ID:        "sess-unread",
				AgentID:   "ag-agy",
				Title:     "参考Go项目优化思路分析",
				Status:    "idle",
				UpdatedAt: "2026-12-29T12:08:00+08:00",
			},
			{
				ID:        "sess-already-read",
				AgentID:   "ag-agy",
				Title:     "已读历史会话",
				Status:    "idle",
				UpdatedAt: "2026-12-29T12:06:00+08:00",
			},
			{
				ID:        "sess-silent",
				AgentID:   "ag-agy",
				Title:     "静默后台会话",
				Status:    "idle",
				UpdatedAt: "2026-12-29T12:05:00+08:00",
			},
		},
		Notifications: []api.EventNotification{
			{
				Cursor:    240,
				Key:       "turn:unread-1",
				Kind:      "task_completed",
				Title:     "会话已完成",
				Message:   "参考Go项目优化思路分析",
				AgentID:   "ag-agy",
				SessionID: "sess-unread",
			},
			{
				Cursor:    210,
				Key:       "turn:read-1",
				Kind:      "task_completed",
				Title:     "会话已完成",
				Message:   "已读历史会话",
				AgentID:   "ag-agy",
				SessionID: "sess-already-read",
			},
			{
				Cursor:      245,
				Key:         "turn:silent-1",
				Kind:        "task_completed",
				Title:       "静默完成",
				AgentID:     "ag-agy",
				SessionID:   "sess-silent",
				SilentInApp: true,
			},
		},
		RawSessionReadMarkers: map[string]json.RawMessage{
			api.ScopeKey("ag-agy", "sess-already-read"): json.RawMessage(`{"notice_key":"turn:read-1","cursor":210}`),
		},
	})
	st.SetActiveSession("ag-agy", "sess-active")

	wb := NewWorkbench(st, nil, nil)
	t.Cleanup(wb.Stop)
	tt := ui.NewTester(wb.View, 1600, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// 1. Unread session from bootstrap.notifications immediately surfaces Dynamic Island!
	if !tt.HasText("参考Go项目优化思路分析") || !tt.HasText("1 条未读") {
		t.Fatalf("expected Dynamic Island hydrated from bootstrap.notifications; texts=%v", tt.Texts())
	}
	islandRect := wb.AttentionIslandBounds()
	if tt.HasText("已读历史会话") && islandRect.W == 0 {
		t.Fatalf("unexpected island state")
	}
	if cx := islandRect.X + islandRect.W/2; math.Abs(float64(cx-800)) > 1.5 {
		t.Fatalf("bootstrap Dynamic Island X-center = %.1f, want 800.0", cx)
	}
	// Verify NavRail enlarged width (64px) and capture visual verification PNG.
	if theme.NavRailWidth != 64 {
		t.Fatalf("expected theme.NavRailWidth == 64, got %.0f", theme.NavRailWidth)
	}
	saveVerifyPNG(t, "verify_nav64_and_bootstrap_island.png", tt.Image())

	// 2. Live notification.created SSE event marks session unread AND pops toast in Dynamic Island!
	evData, _ := json.Marshal(api.EventNotification{
		Cursor:    260,
		Key:       "turn:live-2",
		Kind:      "task_completed",
		Title:     "会话已完成",
		Message:   "已读历史会话",
		AgentID:   "ag-agy",
		SessionID: "sess-already-read",
	})
	ev := api.EventEnvelope{
		ID:        "ev-260",
		Cursor:    260,
		Type:      "notification.created",
		AgentID:   "ag-agy",
		SessionID: "sess-already-read",
		Data:      evData,
	}
	st.ApplyEvent(ev)
	wb.surfaceLiveNotificationInIsland(ev)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("会话已完成 · 已读历史会话") {
		t.Fatalf("expected live notification.created popup toast inside Dynamic Island; texts=%v", tt.Texts())
	}
	// Dismiss toast and verify 2 unread sessions now appear in Dynamic Island.
	if err := tt.Click("关闭通知"); err != nil {
		t.Fatalf("click dismiss live notification toast failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2 条未读") {
		t.Fatalf("expected 2 unread sessions after live notification.created; texts=%v", tt.Texts())
	}

	// 3. Selecting an unread session clears it AND updates ReadMarkers so repeat ApplyBootstrap doesn't resurrect it.
	wb.SelectSession("ag-agy", "sess-unread")
	tt.Frame()
	st.ApplyBootstrap(api.BootstrapPayload{
		Cursor: 260,
		Agents: []api.Agent{{ID: "ag-agy", Name: "Antigravity · WSL", Kind: "antigravity", Status: "ready"}},
		Sessions: []api.Session{
			{ID: "sess-active", AgentID: "ag-agy", Title: "当前会话", Status: "idle"},
			{ID: "sess-unread", AgentID: "ag-agy", Title: "参考Go项目优化思路分析", Status: "idle"},
			{ID: "sess-already-read", AgentID: "ag-agy", Title: "已读历史会话", Status: "idle"},
		},
		Notifications: []api.EventNotification{
			{Cursor: 240, Key: "turn:unread-1", Kind: "task_completed", AgentID: "ag-agy", SessionID: "sess-unread"},
			{Cursor: 260, Key: "turn:live-2", Kind: "task_completed", AgentID: "ag-agy", SessionID: "sess-already-read"},
		},
		RawSessionReadMarkers: map[string]json.RawMessage{
			api.ScopeKey("ag-agy", "sess-unread"): json.RawMessage(`{"notice_key":"turn:unread-1","cursor":240}`),
		},
	})
	tt.Frame()
	if !tt.HasText("1 条未读") {
		t.Fatalf("expected 1 remaining unread session after selecting sess-unread; texts=%v", tt.Texts())
	}
	assertCleanShellReactivity(t, tt)
}

func TestAttentionIslandInlineApprovalApproveAndReject(t *testing.T) {
	ui.TakeTurn(t)
	type recordedCmd struct {
		AgentID   string  `json:"agent_id"`
		SessionID string  `json:"session_id"`
		Action    string  `json:"action"`
		TargetID  *string `json:"target_id"`
	}
	var (
		mu       sync.Mutex
		recorded []recordedCmd
		failNext atomic.Bool
		gateCh   = make(chan struct{})
		useGate  atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/commands" && r.Method == http.MethodPost {
			var payload recordedCmd
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if useGate.Load() {
				<-gateCh
			}
			if failNext.Swap(false) {
				http.Error(w, "simulated approval failure", http.StatusInternalServerError)
				return
			}
			mu.Lock()
			recorded = append(recorded, payload)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        "cmd-ok-" + payload.Action,
				AgentID:   payload.AgentID,
				SessionID: payload.SessionID,
				Action:    payload.Action,
				State:     "accepted",
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	wb, st := makeAttentionIslandTestWorkbench(t, true, true)
	wb.client = api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())

	now := time.Now().UTC()
	speaker := "ag-codex"
	st.Update(func(s *state.State) {
		s.Sessions[api.ScopeKey("ag-codex", "sess-ap-1")] = api.Session{
			ID:        "sess-ap-1",
			AgentID:   "ag-codex",
			Title:     "部署生产镜像与迁移脚本",
			Status:    "waiting_approval",
			UpdatedAt: now.Add(-10 * time.Second).Format(time.RFC3339),
		}
		s.Sessions[api.ScopeKey("ag-agy", "sess-ap-2")] = api.Session{
			ID:        "sess-ap-2",
			AgentID:   "ag-agy",
			Title:     "清理历史临时构建产物",
			Status:    "waiting_approval",
			UpdatedAt: now.Add(-20 * time.Second).Format(time.RFC3339),
		}
		s.Approvals["ap-1"] = api.Approval{
			ID:        "ap-1",
			AgentID:   "ag-codex",
			SessionID: "sess-ap-1",
			Title:     "执行部署脚本",
			Detail:    "kubectl apply -f deploy/prod.yaml",
			TargetID:  "target-ap-1",
			State:     "pending",
		}
		s.Approvals["ap-2"] = api.Approval{
			ID:        "ap-2",
			AgentID:   "ag-agy",
			SessionID: "sess-ap-2",
			Title:     "删除缓存目录",
			Detail:    "rm -rf .cache/tmp",
			TargetID:  "target-ap-2",
			State:     "pending",
		}
		s.BotGroups["grp-arch"] = api.BotGroup{
			ID:            "grp-arch",
			Name:          "架构评审群",
			ActiveSpeaker: &speaker,
			MemberStates: map[string]api.BotGroupMemberState{
				"m-codex": {Status: "running"},
			},
			UpdatedAt: now.Add(-15 * time.Second).Format(time.RFC3339),
		}
	})

	tt := ui.NewTester(wb.View, 1600, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	activeKey := func() string {
		var k string
		st.Read(func(s *state.State) { k = s.ActiveSessionKey })
		return k
	}
	wantActive := api.ScopeKey("ag-agy", "sess-active")
	if got := activeKey(); got != wantActive {
		t.Fatalf("initial active session = %q, want %q", got, wantActive)
	}

	// Expand Dynamic Island to inspect pending approvals + active group + running/unread sessions.
	if err := tt.Click("展开活动会话列表"); err != nil {
		t.Fatalf("expand Dynamic Island failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	for _, wantText := range []string{
		"部署生产镜像与迁移脚本",
		"执行部署脚本 · kubectl apply -f deploy/prod.yaml",
		"批准",
		"拒绝",
		"架构评审群",
		"群聊 · 运行中",
	} {
		if !tt.HasText(wantText) {
			t.Fatalf("expanded Dynamic Island missing %q; texts=%v", wantText, tt.Texts())
		}
	}

	// Capture visual verification PNG showing inline Approve/Reject + active Bot Group inside expanded Dynamic Island.
	saveVerifyPNG(t, "verify_island_pro_approve_and_groups.png", tt.Image())

	// 1. Click inline Approve on ap-1 with HTTP gated briefly so we can verify per-approval busy state!
	useGate.Store(true)
	if err := tt.Click("批准 部署生产镜像与迁移脚本"); err != nil {
		t.Fatalf("click inline approve failed: %v", err)
	}
	tt.Frame()

	if !wb.isApprovalBusy("ap-1") {
		t.Fatalf("expected busyApprovals[ap-1] == true while HTTP is in flight")
	}
	if got := activeKey(); got != wantActive {
		t.Fatalf("inline approve MUST NOT switch active chat: got %q, want %q", got, wantActive)
	}
	st.Read(func(s *state.State) {
		if s.Approvals["ap-1"].State != "approved" {
			t.Fatalf("expected optimistic Approvals[ap-1].State == approved, got %q", s.Approvals["ap-1"].State)
		}
		if s.Sessions[api.ScopeKey("ag-codex", "sess-ap-1")].Status != "running" {
			t.Fatalf("expected sess-ap-1 status transitioned to running, got %q", s.Sessions[api.ScopeKey("ag-codex", "sess-ap-1")].Status)
		}
	})
	if !tt.HasText("已批准执行") {
		t.Fatalf("expected inline approve feedback toast; texts=%v", tt.Texts())
	}

	// Release HTTP gate and verify API call + busy flag cleared.
	useGate.Store(false)
	close(gateCh)

	waitRecorded := func(wantCount int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := len(recorded)
			mu.Unlock()
			if n >= wantCount {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %d API command calls", wantCount)
	}
	waitRecorded(1)

	deadline := time.Now().Add(2 * time.Second)
	for wb.isApprovalBusy("ap-1") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if wb.isApprovalBusy("ap-1") {
		t.Fatalf("expected busyApprovals[ap-1] cleared after HTTP completion")
	}
	mu.Lock()
	cmd1 := recorded[0]
	mu.Unlock()
	if cmd1.Action != "approve" || cmd1.AgentID != "ag-codex" || cmd1.SessionID != "sess-ap-1" || cmd1.TargetID == nil || *cmd1.TargetID != "target-ap-1" {
		t.Fatalf("unexpected approve command payload: %+v", cmd1)
	}

	// 2. Click inline Reject on ap-2 -> hits API with action:"cancel" and keeps active session unchanged!
	if err := tt.Click("拒绝 清理历史临时构建产物"); err != nil {
		t.Fatalf("click inline reject failed: %v", err)
	}
	tt.Frame()
	waitRecorded(2)

	if got := activeKey(); got != wantActive {
		t.Fatalf("inline reject MUST NOT switch active chat: got %q, want %q", got, wantActive)
	}
	st.Read(func(s *state.State) {
		if s.Approvals["ap-2"].State != "rejected" {
			t.Fatalf("expected optimistic Approvals[ap-2].State == rejected, got %q", s.Approvals["ap-2"].State)
		}
		if s.Sessions[api.ScopeKey("ag-agy", "sess-ap-2")].Status != "idle" {
			t.Fatalf("expected sess-ap-2 status transitioned to idle, got %q", s.Sessions[api.ScopeKey("ag-agy", "sess-ap-2")].Status)
		}
	})
	mu.Lock()
	cmd2 := recorded[1]
	mu.Unlock()
	if cmd2.Action != "cancel" || cmd2.AgentID != "ag-agy" || cmd2.SessionID != "sess-ap-2" || cmd2.TargetID == nil || *cmd2.TargetID != "target-ap-2" {
		t.Fatalf("unexpected reject command payload: %+v", cmd2)
	}

	// 3. Multi-approval session stays waiting_approval when another pending approval remains,
	//    and HTTP error rolls back optimistic approval state!
	st.Update(func(s *state.State) {
		s.Sessions[api.ScopeKey("ag-codex", "sess-multi")] = api.Session{
			ID:        "sess-multi",
			AgentID:   "ag-codex",
			Title:     "多步骤审批任务",
			Status:    "waiting_approval",
			UpdatedAt: now.Format(time.RFC3339),
		}
		s.Approvals["ap-m1"] = api.Approval{
			ID: "ap-m1", AgentID: "ag-codex", SessionID: "sess-multi",
			Title: "步骤一", State: "pending",
		}
		s.Approvals["ap-m2"] = api.Approval{
			ID: "ap-m2", AgentID: "ag-codex", SessionID: "sess-multi",
			Title: "步骤二", State: "pending",
		}
	})
	tt.Frame()
	if err := tt.Click("批准 多步骤审批任务"); err != nil {
		t.Fatalf("click first multi-approval failed: %v", err)
	}
	tt.Frame()
	waitRecorded(3)
	st.Read(func(s *state.State) {
		if s.Sessions[api.ScopeKey("ag-codex", "sess-multi")].Status != "waiting_approval" {
			t.Fatalf("session with remaining pending approval must stay waiting_approval, got %q",
				s.Sessions[api.ScopeKey("ag-codex", "sess-multi")].Status)
		}
	})

	// Rollback test on HTTP 500 for ap-m2:
	failNext.Store(true)
	if err := tt.Click("批准 多步骤审批任务"); err != nil {
		t.Fatalf("click failing approval failed: %v", err)
	}
	tt.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var reverted bool
		st.Read(func(s *state.State) {
			reverted = s.Approvals["ap-m2"].State == "pending"
		})
		if reverted && !wb.isApprovalBusy("ap-m2") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st.Read(func(s *state.State) {
		if s.Approvals["ap-m2"].State != "pending" {
			t.Fatalf("expected failed approval to roll back to pending, got %q", s.Approvals["ap-m2"].State)
		}
		if s.Sessions[api.ScopeKey("ag-codex", "sess-multi")].Status != "waiting_approval" {
			t.Fatalf("expected failed approval session to roll back to waiting_approval, got %q",
				s.Sessions[api.ScopeKey("ag-codex", "sess-multi")].Status)
		}
	})

	// 4. Clicking the approval item's title/body still jumps directly to that session!
	tt.Frame()
	if err := tt.Click("切换到 多步骤审批任务"); err != nil {
		t.Fatalf("click approval item body to navigate failed: %v", err)
	}
	tt.Frame()
	if got := activeKey(); got != api.ScopeKey("ag-codex", "sess-multi") {
		t.Fatalf("clicking approval item title did not jump to session: got %q", got)
	}
	if wb.island.expanded {
		t.Fatalf("expected expanded island closed after jumping to session")
	}
	assertCleanShellReactivity(t, tt)
}

func TestAttentionIslandClickableNotificationToast(t *testing.T) {
	ui.TakeTurn(t)
	wb, st := makeAttentionIslandTestWorkbench(t, true, true)
	tt := ui.NewTester(wb.View, 1600, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	activeKey := func() string {
		var k string
		st.Read(func(s *state.State) { k = s.ActiveSessionKey })
		return k
	}

	// 1. Live session notification.created -> clickable toast jumps straight to target session & dismisses toast!
	evData, _ := json.Marshal(api.EventNotification{
		Cursor:    301,
		Key:       "turn:click-1",
		Kind:      "task_completed",
		Title:     "会话已完成",
		Message:   "会议声纹识别与纪要优化",
		AgentID:   "ag-codex",
		SessionID: "sess-bg-unread",
	})
	wb.surfaceLiveNotificationInIsland(api.EventEnvelope{
		ID:        "ev-301",
		Cursor:    301,
		Type:      "notification.created",
		AgentID:   "ag-codex",
		SessionID: "sess-bg-unread",
		Data:      evData,
	})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("会话已完成 · 会议声纹识别与纪要优化") {
		t.Fatalf("expected navigable notification toast visible; texts=%v", tt.Texts())
	}
	if err := tt.Click("点击跳转"); err != nil {
		t.Fatalf("click navigable notification toast failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if got := activeKey(); got != api.ScopeKey("ag-codex", "sess-bg-unread") {
		t.Fatalf("clicking session notification toast did not jump: got %q, want %q", got, api.ScopeKey("ag-codex", "sess-bg-unread"))
	}
	if tt.HasText("会话已完成 · 会议声纹识别与纪要优化") {
		t.Fatalf("expected notification toast dismissed after click jump")
	}

	// 2. PushWindowNavToast targeting a top-level route (RouteInbox) jumps cleanly & dismisses!
	st.PushWindowNavToast(
		state.ToastWindowMain,
		"新增 2 条待办行动项",
		state.ToastInfo,
		5*time.Second,
		state.ToastTarget{Route: state.RouteInbox},
	)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("新增 2 条待办行动项") {
		t.Fatalf("expected route nav toast visible")
	}
	if err := tt.Click("新增 2 条待办行动项"); err != nil {
		t.Fatalf("click route nav toast message failed: %v", err)
	}
	tt.Frame()
	if rt, _ := st.CurrentRoute(); rt != state.RouteInbox {
		t.Fatalf("expected route jumped to RouteInbox, got %q", rt)
	}
	if tt.HasText("新增 2 条待办行动项") {
		t.Fatalf("expected route nav toast dismissed after click")
	}

	// 3. Live group notification.created -> clickable toast jumps to RouteCollab / CollabTabGroups!
	grpEvData, _ := json.Marshal(api.EventNotification{
		Cursor:  302,
		Key:     "group:notice-1",
		Kind:    "task_completed",
		Title:   "架构评审群",
		Message: "接力讨论已完成",
		GroupID: "grp-nav-1",
	})
	wb.surfaceLiveNotificationInIsland(api.EventEnvelope{
		ID:     "ev-302",
		Cursor: 302,
		Type:   "notification.created",
		Data:   grpEvData,
	})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("架构评审群 · 接力讨论已完成") {
		t.Fatalf("expected group notification toast visible; texts=%v", tt.Texts())
	}
	var observedGroupID string
	unsubGroup := st.Subscribe(func() {
		st.Read(func(s *state.State) {
			if s.SelectedBotGroupID != "" {
				observedGroupID = s.SelectedBotGroupID
			}
		})
	})
	defer unsubGroup()
	if err := tt.Click("点击跳转"); err != nil {
		t.Fatalf("click group notification toast failed: %v", err)
	}
	tt.Frame()
	rt, sub := st.CurrentRoute()
	if rt != state.RouteCollab || sub != state.CollabTabGroups || observedGroupID != "grp-nav-1" {
		t.Fatalf("expected navigation to RouteCollab/CollabTabGroups grp-nav-1, got (%q, %q, %q)", rt, sub, observedGroupID)
	}
	if tt.HasText("架构评审群 · 接力讨论已完成") {
		t.Fatalf("expected group notification toast dismissed after click")
	}
	assertCleanShellReactivity(t, tt)
}

func TestAttentionIslandToastHoverAndExpandPause(t *testing.T) {
	ui.TakeTurn(t)
	// Part A: Hovering the Dynamic Island pauses auto-dismiss past original TTL,
	// and unhovering resumes with at least 1500ms grace (NOTICE_RESUME_MIN_MS)!
	wb, st := makeAttentionIslandTestWorkbench(t, true, false)
	// Push toasts immediately BEFORE NewTesterWith so virtual clock matches CreatedAt cleanly.
	// Also push a Settings-window toast to verify Main hover-pause never affects ToastWindowSettings.
	st.PushWindowToast(state.ToastWindowSettings, "设置窗口独立提示", state.ToastInfo, 2*time.Second)
	st.PushWindowToast(state.ToastWindowMain, "导出报告已完成", state.ToastSuccess, 2*time.Second)
	tt := ui.NewTesterWith(wb.View, 1600, 900, ui.TesterOptions{Now: time.Now()})
	t.Cleanup(tt.Close)
	tt.Frame()
	islandRect := wb.AttentionIslandBounds()
	if !tt.HasText("导出报告已完成") || islandRect.W <= 0 {
		t.Fatalf("expected main toast visible inside island; rect=%+v", islandRect)
	}

	// Advance 1600ms (only ~400ms remaining, less than 1500ms resume minimum), then hover island!
	tt.Advance(1600 * time.Millisecond)
	if !tt.HasText("导出报告已完成") {
		t.Fatalf("toast expired before 2000ms TTL")
	}
	tt.MoveTo(ui.Point{X: islandRect.X + islandRect.W/2, Y: islandRect.Y + islandRect.H/2})
	tt.Frame()

	// Stay hovered for 4000ms (well past original 2000ms TTL) -> MUST stay alive!
	tt.Advance(4000 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("导出报告已完成") {
		t.Fatalf("hovered toast was dismissed prematurely! rect=%+v texts=%v", wb.AttentionIslandBounds(), tt.Texts())
	}
	// Meanwhile the Settings-window toast (not paused) SHOULD have expired cleanly!
	st.Read(func(s *state.State) {
		if len(state.FilterToastsForWindow(s.Toasts, state.ToastWindowSettings)) != 0 {
			t.Fatalf("ToastWindowSettings should not be paused by main island hover")
		}
	})

	// Move pointer away -> resumes with at least 1500ms grace (even though only ~400ms remained)!
	tt.MoveTo(ui.Point{X: 800, Y: 520})
	tt.Frame()

	tt.Advance(1000 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("导出报告已完成") {
		t.Fatalf("toast dismissed before 1500ms post-hover resume grace period")
	}

	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if tt.HasText("导出报告已完成") || wb.AttentionIslandBounds().W != 0 {
		t.Fatalf("expected toast to expire cleanly after 1500ms resume grace; rect=%+v texts=%v", wb.AttentionIslandBounds(), tt.Texts())
	}
	assertCleanShellReactivity(t, tt)

	// Part B: Expanded Dynamic Island tray ALSO pauses toast countdown even when pointer is elsewhere!
	wb2, st2 := makeAttentionIslandTestWorkbench(t, true, true)
	st2.PushWindowToast(state.ToastWindowMain, "已同步工作区配置", state.ToastInfo, 2*time.Second)
	var ctx2 *ui.Context
	tt2 := ui.NewTesterWith(func() {
		ctx2 = ui.Current()
		wb2.View()
	}, 1600, 900, ui.TesterOptions{Now: time.Now()})
	t.Cleanup(tt2.Close)
	tt2.Frame()

	// Advance 1600ms (~400ms remaining) before expanding so collapse tests the 1500ms resume clamp!
	tt2.Advance(1600 * time.Millisecond)
	if !tt2.HasText("已同步工作区配置") {
		t.Fatalf("toast expired before 2000ms TTL in Part B")
	}
	if err := tt2.Click("展开活动会话列表"); err != nil {
		t.Fatalf("expand tray during toast failed: %v", err)
	}
	if !wb2.island.expanded {
		t.Fatalf("expected Dynamic Island tray expanded")
	}
	// Move pointer completely away from the island so ONLY expanded state keeps it paused.
	tt2.MoveTo(ui.Point{X: 800, Y: 520})
	tt2.Frame()

	tt2.Advance(3500 * time.Millisecond)
	tt2.Frame()
	if !tt2.HasText("已同步工作区配置") {
		t.Fatalf("toast dismissed while Dynamic Island tray was expanded")
	}

	// Collapse via Escape -> resumes with >= 1500ms grace, then expires cleanly!
	tt2.KeyPress(0, ui.KeyEscape)
	tt2.KeyUp(0, ui.KeyEscape)
	tt2.Frame()
	if wb2.island.expanded {
		t.Fatalf("expected Escape to collapse expanded tray")
	}

	tt2.Advance(1000 * time.Millisecond)
	tt2.Frame()
	if !tt2.HasText("已同步工作区配置") {
		t.Fatalf("toast dismissed before 1500ms grace after collapsing expanded tray")
	}

	tt2.Advance(700 * time.Millisecond)
	tt2.Frame()
	if tt2.HasText("已同步工作区配置") {
		var toasts []state.Toast
		st2.Read(func(s *state.State) { toasts = append([]state.Toast(nil), s.Toasts...) })
		var lastNow2 time.Time
		if ctx2 != nil {
			lastNow2 = ctx2.Now()
		}
		t.Fatalf("expected toast expired cleanly after collapsing tray + grace; now=%v expanded=%v hovered=%v paused=%v toasts=%+v",
			lastNow2, wb2.island.expanded, wb2.island.hovered, wb2.island.toastPaused, toasts)
	}
	assertCleanShellReactivity(t, tt2)
}

func TestAttentionIslandActiveBotGroups(t *testing.T) {
	ui.TakeTurn(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/bot-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BotGroup{
					{
						ID:   "grp-core",
						Name: "核心研发协作群",
						MemberStates: map[string]api.BotGroupMemberState{
							"m1": {Status: "running"},
						},
						UpdatedAt: time.Now().UTC().Format(time.RFC3339),
					},
					{
						ID:   "grp-idle",
						Name: "闲置归档群",
						MemberStates: map[string]api.BotGroupMemberState{
							"m2": {Status: "idle"},
						},
						UpdatedAt: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
					},
				},
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	wb, st := makeAttentionIslandTestWorkbench(t, true, false)
	wb.client = api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())

	// Hydrate BotGroups via workbench.hydrateInitial -> fetches /api/v1/bot-groups!
	wb.hydrateInitial(context.Background())

	st.Read(func(s *state.State) {
		if len(s.BotGroups) != 2 {
			t.Fatalf("expected 2 hydrated BotGroups, got %d", len(s.BotGroups))
		}
		if !s.GroupsBusy {
			t.Fatalf("expected GroupsBusy == true when active bot group exists")
		}
	})

	tt := ui.NewTester(wb.View, 1600, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Active Bot Group surfaces in Dynamic Island with 群聊 · 运行中 badge; idle group is excluded!
	if !tt.HasText("核心研发协作群") || !tt.HasText("群聊 · 运行中") {
		t.Fatalf("expected active bot group surfaced in Dynamic Island; texts=%v", tt.Texts())
	}
	if tt.HasText("闲置归档群") {
		t.Fatalf("idle bot group must NOT appear in Dynamic Island")
	}

	// Expand and click active Bot Group -> jumps to RouteCollab / CollabTabGroups!
	if err := tt.Click("展开活动会话列表"); err != nil {
		t.Fatalf("expand active bot group island failed: %v", err)
	}
	tt.Frame()
	var observedCoreGroup string
	unsubCoreGroup := st.Subscribe(func() {
		st.Read(func(s *state.State) {
			if s.SelectedBotGroupID != "" {
				observedCoreGroup = s.SelectedBotGroupID
			}
		})
	})
	defer unsubCoreGroup()
	if err := tt.Click("切换到 核心研发协作群"); err != nil {
		t.Fatalf("click active bot group row failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	rt, sub := st.CurrentRoute()
	if rt != state.RouteCollab || sub != state.CollabTabGroups {
		t.Fatalf("expected navigation to (RouteCollab, CollabTabGroups), got (%q, %q)", rt, sub)
	}
	if observedCoreGroup != "grp-core" {
		t.Fatalf("expected SelectedBotGroupID == grp-core to be dispatched, got %q", observedCoreGroup)
	}

	// While already on RouteCollab / CollabTabGroups, active bot group is suppressed from Dynamic Island!
	if r := wb.AttentionIslandBounds(); r.W != 0 {
		t.Fatalf("expected active bot group suppressed while on RouteCollab/CollabTabGroups; rect=%+v", r)
	}

	// Returning to Chat re-surfaces active bot group; live bot_group.upsert (coordination:deciding) keeps it active,
	// and bot_group.delete removes it cleanly!
	wb.Navigate(state.RouteChat, "")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("核心研发协作群") {
		t.Fatalf("expected active bot group to reappear after leaving Groups tab")
	}

	st.ApplyEvent(api.EventEnvelope{
		ID:   "ev-bg-upsert",
		Type: "bot_group.upsert",
		Data: json.RawMessage(`{"id":"grp-core","name":"核心研发协作群","coordination":{"status":"deciding"}}`),
	})
	tt.Frame()
	if !tt.HasText("核心研发协作群") {
		t.Fatalf("expected coordination=deciding group to remain active in Dynamic Island")
	}

	st.ApplyEvent(api.EventEnvelope{
		ID:   "ev-bg-delete",
		Type: "bot_group.delete",
		Data: json.RawMessage(`{"id":"grp-core"}`),
	})
	tt.Frame()
	tt.Frame()
	st.Read(func(s *state.State) {
		if _, ok := s.BotGroups["grp-core"]; ok {
			t.Fatalf("expected grp-core removed on bot_group.delete")
		}
		if s.GroupsBusy {
			t.Fatalf("expected GroupsBusy == false after deleting only active bot group")
		}
	})
	if r := wb.AttentionIslandBounds(); r.W != 0 {
		t.Fatalf("expected Dynamic Island hidden after deleting active bot group; rect=%+v", r)
	}
	assertCleanShellReactivity(t, tt)
}
