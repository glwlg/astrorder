package shell

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/settings"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestWave3ShellPrefsThemeOLEDAccentPersistence(t *testing.T) {
	prevAppear := theme.Appearance()
	t.Cleanup(func() {
		theme.SetAppearance(prevAppear.OLEDBlack, prevAppear.AccentPreset)
	})

	prefsPath := filepath.Join(t.TempDir(), "shell-prefs.json")
	restorePath := SetShellPrefsPathForTest(prefsPath)
	t.Cleanup(restorePath)

	st1 := state.NewStore()
	wb1 := NewWorkbench(st1, nil, perf.NewCollector(16))
	defer wb1.Stop()
	wb1.EnableShellPrefsPersistence(true)

	wb1.SetAppearance(settings.AppearanceState{
		ThemeMode:    "dark",
		OLEDBlack:    true,
		AccentPreset: "cobalt",
	})
	wb1.SetDesktopNotifyEnabled(false)
	wb1.ApplyShortcutBindings(map[string]string{
		"togglePerfHud": "F9",
		"quickHud":      "Ctrl+Shift+Space",
	}, false)

	var dark1 bool
	st1.Read(func(s *state.State) { dark1 = s.Dark })
	if !dark1 {
		t.Fatalf("expected dark=true after SetAppearance(dark)")
	}
	if cur := theme.Appearance(); !cur.OLEDBlack || cur.AccentPreset != "cobalt" {
		t.Fatalf("expected theme.Appearance=(true, cobalt), got %+v", cur)
	}

	// Simulate fresh app restart: theme must NOT be overwritten by default light/system!
	theme.SetAppearance(false, theme.AccentPresetDefault)
	st2 := state.NewStore()
	wb2 := NewWorkbench(st2, nil, perf.NewCollector(16))
	defer wb2.Stop()
	wb2.EnableShellPrefsPersistence(true)
	if err := wb2.LoadShellPrefs(); err != nil {
		t.Fatalf("LoadShellPrefs failed: %v", err)
	}

	var dark2 bool
	st2.Read(func(s *state.State) { dark2 = s.Dark })
	if !dark2 {
		t.Fatalf("expected persisted dark mode restored on restart")
	}
	appear2 := wb2.Appearance()
	if appear2.ThemeMode != "dark" || !appear2.OLEDBlack || appear2.AccentPreset != "cobalt" {
		t.Fatalf("unexpected restored appearance: %+v", appear2)
	}
	if wb2.DesktopNotifyEnabled() {
		t.Fatalf("expected persisted DesktopNotifyEnabled=false on restart")
	}
	if got := wb2.ShortcutBinding("togglePerfHud"); got != "F9" {
		t.Fatalf("expected persisted togglePerfHud=F9, got %q", got)
	}

	// ToggleTheme flips dark -> light and persists the explicit light choice.
	wb2.ToggleTheme()
	if wb2.Appearance().ThemeMode != "light" {
		t.Fatalf("expected ToggleTheme to switch ThemeMode to light, got %q", wb2.Appearance().ThemeMode)
	}
	st3 := state.NewStore()
	wb3 := NewWorkbench(st3, nil, perf.NewCollector(16))
	defer wb3.Stop()
	wb3.EnableShellPrefsPersistence(true)
	if err := wb3.LoadShellPrefs(); err != nil {
		t.Fatalf("LoadShellPrefs (3rd boot) failed: %v", err)
	}
	if wb3.Appearance().ThemeMode != "light" {
		t.Fatalf("expected persisted light mode after ToggleTheme, got %q", wb3.Appearance().ThemeMode)
	}
}

func TestWave3CustomShortcutsLiveRebindAndSidebarSaveUIPrefs(t *testing.T) {
	ui.TakeTurn(t)
	// Verify every default shortcut accelerator parses cleanly into a non-zero ui.Key binding.
	for id, acc := range DefaultWorkbenchShortcuts() {
		if _, key, ok := ParseShortcutAccelerator(acc); !ok || key == 0 {
			t.Fatalf("ParseShortcutAccelerator(%q -> %q) failed", id, acc)
		}
	}

	uiPrefsPath := filepath.Join(t.TempDir(), "ui-prefs.json")
	restoreUI := state.SetUIPrefsPathForTest(uiPrefsPath)
	t.Cleanup(restoreUI)

	st := state.NewStore()
	st.EnableUIPrefsPersistence(true)
	wb := NewWorkbench(st, nil, perf.NewCollector(16))
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	tt.Frame()

	// Rebind togglePerfHud from F12 -> F9 live and verify F9 activates PerfHUD while F12 no longer does!
	wb.ApplyShortcutBindings(map[string]string{
		"togglePerfHud": "F9",
	}, false)
	tt.Frame()

	tt.Key(0, ui.KeyF12)
	tt.Frame()
	var hudOn bool
	st.Read(func(s *state.State) { hudOn = s.PerfHUDVisible })
	if hudOn {
		t.Fatalf("expected old F12 binding to stop toggling PerfHUD after rebind to F9")
	}

	tt.Key(0, ui.KeyF9)
	tt.Frame()
	st.Read(func(s *state.State) { hudOn = s.PerfHUDVisible })
	if !hudOn || !tt.HasText("PERF") {
		t.Fatalf("expected rebound F9 shortcut to toggle PerfHUD on (hudOn=%v)", hudOn)
	}

	// Ctrl+B collapses sidebar AND persists UI prefs to disk so restart restores collapsed=true.
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	stReload := state.NewStore()
	stReload.EnableUIPrefsPersistence(true)
	if err := stReload.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs failed: %v", err)
	}
	var reloadedCollapsed bool
	stReload.Read(func(s *state.State) { reloadedCollapsed = s.Sidebar.Collapsed })
	if !reloadedCollapsed {
		t.Fatalf("expected Ctrl+B sidebar collapse to persist via SaveUIPrefs")
	}

	// Explicitly disabled plugin route is gated on Cmd+2.
	st.SetEnabledPlugins(map[string]bool{"workspace-noosphere": false})
	tt.Frame()
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()
	if rt, _ := st.CurrentRoute(); rt == state.RouteNoosphere {
		t.Fatalf("expected Cmd+2 to respect disabled workspace-noosphere plugin gate")
	}

	assertCleanShellReactivity(t, tt)
}

func TestWave3NotificationDeepLinksAndDispatch(t *testing.T) {
	// 1. CLI arg extraction (flag form, equals form, positional URI).
	if got := ExtractNotificationArg([]string{"Astrorder.exe", "--notification", "session:ag-1::s-9"}); got != "session:ag-1::s-9" {
		t.Fatalf("ExtractNotificationArg flag form = %q", got)
	}
	if got := ExtractNotificationArg([]string{"--notification=meeting:m-42"}); got != "meeting:m-42" {
		t.Fatalf("ExtractNotificationArg equals form = %q", got)
	}
	if got := ExtractNotificationArg([]string{"astrorder://meetings/m-77"}); got != "astrorder://meetings/m-77" {
		t.Fatalf("ExtractNotificationArg positional astrorder:// = %q", got)
	}
	if got := ExtractNotificationArg([]string{"astrorder-notice-abc123://open?path=%2Fgroups%2Fgrp-9"}); got == "" {
		t.Fatalf("ExtractNotificationArg astrorder-notice URI failed")
	}

	// 2. Encoding & parsing all notification deep-link formats.
	if _, ok := ParseNotificationDeepLink("/../../etc/passwd"); ok {
		t.Fatalf("path traversal deep link must be rejected")
	}
	if _, ok := ParseNotificationDeepLink("javascript:alert(1)"); ok {
		t.Fatalf("javascript: scheme must be rejected")
	}

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{{ID: "ag-1", Kind: "codex", Name: "Codex"}},
		Sessions: []api.Session{
			{ID: "s-9", AgentID: "ag-1", Title: "审批会话"},
		},
	})
	wb := NewWorkbench(st, nil, perf.NewCollector(16))
	defer wb.Stop()

	// Session / Approval click routes to exact session in RouteChat.
	if !wb.HandleNotificationClick(EncodeNotificationID("approval", "ag-1", "s-9")) {
		t.Fatalf("expected approval notification click handled")
	}
	var activeKey string
	st.Read(func(s *state.State) { activeKey = s.ActiveSessionKey })
	if rt, _ := st.CurrentRoute(); rt != state.RouteChat || activeKey != api.ScopeKey("ag-1", "s-9") {
		t.Fatalf("expected RouteChat + activeKey ag-1::s-9, got route=%q active=%q", rt, activeKey)
	}

	// Meeting URI routes to RouteMeetings with meetingID in ActiveSubTab.
	if !wb.HandleNotificationDeepLink("astrorder://meetings/mtg-88") {
		t.Fatalf("expected astrorder://meetings/mtg-88 handled")
	}
	if rt, sub := st.CurrentRoute(); rt != state.RouteMeetings || sub != "mtg-88" {
		t.Fatalf("expected RouteMeetings/mtg-88, got (%q, %q)", rt, sub)
	}

	// Group deep link routes to RouteCollab/CollabTabGroups with SelectedBotGroupID.
	if !wb.HandleNotificationDeepLink("astrorder-notice-xyz://open?path=%2Fgroups%2Fgrp-55") {
		t.Fatalf("expected astrorder-notice group deep link handled")
	}
	var selGroup string
	st.Read(func(s *state.State) { selGroup = s.SelectedBotGroupID })
	if rt, sub := st.CurrentRoute(); rt != state.RouteCollab || sub != state.CollabTabGroups || selGroup != "grp-55" {
		t.Fatalf("expected RouteCollab/groups grp-55, got (%q, %q, %q)", rt, sub, selGroup)
	}

	// 3. DispatchDesktopNotification honors DesktopNotifyEnabled and truncates safely.
	origSend := sendDesktopNotificationFn
	t.Cleanup(func() { sendDesktopNotificationFn = origSend })
	var sent []mygo.NotificationOptions
	sendDesktopNotificationFn = func(opts mygo.NotificationOptions) error {
		sent = append(sent, opts)
		return nil
	}

	wb.SetDesktopNotifyEnabled(false)
	if err := wb.DispatchDesktopNotification("session:ag-1::s-9", "标题", "正文", false); err != nil {
		t.Fatalf("DispatchDesktopNotification disabled err: %v", err)
	}
	if len(sent) != 0 {
		t.Fatalf("expected no OS notification when DesktopNotifyEnabled=false, got %d", len(sent))
	}
	if err := wb.SendTestDesktopNotification(); err == nil {
		t.Fatalf("expected SendTestDesktopNotification error when disabled")
	}

	wb.SetDesktopNotifyEnabled(true)
	longTitle := "星序超长通知标题" + string(make([]rune, 80))
	if err := wb.DispatchDesktopNotification("session:ag-1::s-9", longTitle, "详细内容", true); err != nil {
		t.Fatalf("DispatchDesktopNotification enabled err: %v", err)
	}
	if len(sent) != 1 || sent[0].ID != "session:ag-1::s-9" || len([]rune(sent[0].Title)) > 62 {
		t.Fatalf("unexpected dispatched notification: %+v", sent)
	}
	if err := wb.SendTestDesktopNotification(); err != nil {
		t.Fatalf("SendTestDesktopNotification enabled err: %v", err)
	}
	if len(sent) != 2 {
		t.Fatalf("expected 2 dispatched notifications after test send, got %d", len(sent))
	}
}

func TestWave3QuickHUDFullPoolNoInvisibleSelectionAndMeetingID(t *testing.T) {
	st := state.NewStore()
	sessions := make([]api.Session, 0, 26)
	for i := 0; i < 26; i++ {
		sessions = append(sessions, api.Session{
			ID:        fmt.Sprintf("sess-%02d", i),
			AgentID:   "ag-1",
			Title:     fmt.Sprintf("历史会话-%02d", i),
			UpdatedAt: fmt.Sprintf("2027-01-01T00:%02d:00Z", i),
		})
	}
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "ag-1", Kind: "codex", Name: "Codex"}},
		Sessions: sessions,
	})
	// Pollute sidebar search filter AND disable workspace-noosphere explicitly.
	st.Update(func(s *state.State) {
		s.Sidebar.Search = "sidebar-only-filter-that-matches-nothing"
	})
	st.SetEnabledPlugins(map[string]bool{
		"workspace-noosphere": false,
		"workspace-meetings":  true,
	})

	wb := NewWorkbench(st, nil, perf.NewCollector(16))
	defer wb.Stop()
	// Classic Wails explicitly unavailable.
	wb.SetClassicWailsAvailable(func() bool { return false })

	wb.hud.SeedData([]api.MeetingRecord{
		{ID: "mtg-target-99", Title: "季度复盘专项会", MeetingDate: "2027-01-02"},
	}, nil)

	// 1. Oldest session (index 0, outside top 16!) must remain searchable regardless of sidebar filter!
	items, _, _, _, _ := wb.hud.snapshotForRender(fixedSnapshotNow, "历史会话-00", true)
	foundOldest := false
	for _, it := range items {
		if it.ID == "sess-"+api.ScopeKey("ag-1", "sess-00") {
			foundOldest = true
			break
		}
	}
	if !foundOldest {
		t.Fatalf("expected QuickHUD to find older session sess-00 despite sidebar filter and >16 sessions")
	}

	// 2. Classic Wails & disabled workspace-noosphere must be hidden.
	allVisible, totalMatches, _, _, _ := wb.hud.snapshotForRender(fixedSnapshotNow, "", true)
	if totalMatches <= maxHUDDisplayItems {
		t.Fatalf("expected >%d total items to test visible-slice clamping, got %d", maxHUDDisplayItems, totalMatches)
	}
	if len(allVisible) != maxHUDDisplayItems {
		t.Fatalf("expected rendered slice capped at %d, got %d", maxHUDDisplayItems, len(allVisible))
	}
	for _, it := range allVisible {
		if it.ID == "act-launch-wails" {
			t.Fatalf("act-launch-wails must be hidden when HasClassicWails()==false")
		}
		if it.ID == "rt-noosphere" || it.ID == "act-constellation" {
			t.Fatalf("disabled workspace-noosphere route %q must be hidden in QuickHUD", it.ID)
		}
	}

	// 3. Keyboard navigation wraps strictly inside visible slice (never selects index >= maxHUDDisplayItems).
	wb.hud.SetQuery("")
	wb.hud.moveSelection(fixedSnapshotNow, -1)
	_, _, _, selIdx, _ := wb.hud.snapshotForRender(fixedSnapshotNow, "", false)
	if selIdx != maxHUDDisplayItems-1 {
		t.Fatalf("expected Up wrap to land on last visible item %d, got %d", maxHUDDisplayItems-1, selIdx)
	}

	// 4. Executing a meeting item jumps to RouteMeetings with exact meetingID.
	wb.hud.SetQuery("季度复盘专项会")
	wb.hud.executeSelected(fixedSnapshotNow, false)
	if rt, sub := st.CurrentRoute(); rt != state.RouteMeetings || sub != "mtg-target-99" {
		t.Fatalf("expected QuickHUD meeting jump to (RouteMeetings, mtg-target-99), got (%q, %q)", rt, sub)
	}
}

func TestWave3AttentionIslandScrollAndApprovalCapability(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	sessions := make([]api.Session, 0, 14)
	for i := 0; i < 14; i++ {
		sessions = append(sessions, api.Session{
			ID:        fmt.Sprintf("bg-s-%02d", i),
			AgentID:   "ag-cap",
			Title:     fmt.Sprintf("后台任务-%02d", i),
			Status:    "running",
			UpdatedAt: fmt.Sprintf("2027-01-02T01:%02d:00Z", i),
		})
	}
	sessions = append(sessions,
		api.Session{ID: "ap-sess-yes", AgentID: "ag-cap", Title: "支持审批会话", Status: "waiting_approval", UpdatedAt: "2027-01-02T02:00:00Z"},
		api.Session{ID: "ap-sess-no", AgentID: "ag-nocap", Title: "只读引擎会话", Status: "waiting_approval", UpdatedAt: "2027-01-02T01:59:00Z"},
	)
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "ag-cap", Kind: "codex", Name: "Codex", Capabilities: []string{"chat", "approvals"}},
			{ID: "ag-nocap", Kind: "claude", Name: "ReadOnly", Capabilities: []string{"chat"}},
		},
		Sessions: sessions,
		Approvals: []api.Approval{
			{ID: "ap-yes", AgentID: "ag-cap", SessionID: "ap-sess-yes", Title: "允许执行构建", State: "pending"},
			{ID: "ap-no", AgentID: "ag-nocap", SessionID: "ap-sess-no", Title: "受限引擎确认", State: "pending"},
		},
	})

	wb := NewWorkbench(st, nil, perf.NewCollector(16))
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Expand Dynamic Island dropdown.
	if err := tt.Click("展开活动会话列表"); err != nil {
		t.Fatalf("expand AttentionIsland failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	// All 16 items (>8 old cap) are mounted inside the scrollable container.
	if !tt.HasText("活动会话 (16)") {
		t.Fatalf("expected 16 active items in AttentionIsland header, texts=%v", tt.Texts())
	}
	if !tt.HasText("后台任务-00") {
		t.Fatalf("expected item beyond old 8-item cap (后台任务-00) rendered inside ScrollView")
	}
	// Agent WITH "approvals" capability renders inline Approve button; agent WITHOUT renders "前往处理".
	if !tt.HasText("批准") || !tt.HasText("前往处理") {
		t.Fatalf("expected both inline 批准 (ag-cap) and fallback 前往处理 (ag-nocap), texts=%v", tt.Texts())
	}

	// Verify OnMainWindowHidden releases Avatar overlay cleanly and Stop unsubscribes store.
	st.SetPluginEnabled("workspace-noosphere-avatar", true)
	wb.OpenNoosphereAvatar("realm-1")
	if !wb.NoosphereAvatarOpen() {
		t.Fatalf("expected Avatar open")
	}
	wb.OnMainWindowHidden()
	if wb.NoosphereAvatarOpen() {
		t.Fatalf("expected OnMainWindowHidden to close Avatar overlay and release WebHost")
	}

	// Also verify live notification event still surfaces in island without panicking.
	evData, _ := json.Marshal(api.EventNotification{
		Kind:      "task_completed",
		Title:     "后台编译完成",
		Message:   "全部测试通过",
		AgentID:   "ag-cap",
		SessionID: "bg-s-01",
	})
	wb.surfaceLiveNotificationInIsland(api.EventEnvelope{Type: "notification.created", Data: evData})
	tt.Frame()
	if !tt.HasText("后台编译完成 · 全部测试通过") {
		t.Fatalf("expected live notification surfaced in AttentionIsland")
	}

	assertCleanShellReactivity(t, tt)
}
