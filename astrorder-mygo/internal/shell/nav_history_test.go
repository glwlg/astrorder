package shell

import (
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func seedNavTestStore(t *testing.T) *state.Store {
	t.Helper()
	st := state.NewStore()
	now := time.Now().UTC().Format(time.RFC3339)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents = map[string]api.Agent{
			"agy": {ID: "agy", Name: "Antigravity", Kind: "antigravity", Status: "online"},
		}
		s.Sessions = map[string]api.Session{
			api.ScopeKey("agy", "sess-1"): {
				ID: "sess-1", AgentID: "agy", Title: "导航测试会话一", Status: "idle", UpdatedAt: now,
			},
			api.ScopeKey("agy", "sess-2"): {
				ID: "sess-2", AgentID: "agy", Title: "导航测试会话二", Status: "idle", UpdatedAt: now,
			},
			api.ScopeKey("agy", "sess-3"): {
				ID: "sess-3", AgentID: "agy", Title: "导航测试会话三", Status: "idle", UpdatedAt: now,
			},
		}
		s.Noosphere.ActiveRealmID = "realm-main"
	})
	return st
}

func TestHistoryStackBrowserSemantics(t *testing.T) {
	h := newHistoryStack[string](4)
	if h.CanBack() || h.CanForward() {
		t.Fatalf("empty stack should not allow back or forward")
	}

	h.Record("A", nil)
	h.Record("A", nil) // duplicate ignored
	h.Record("B", nil)
	h.Record("C", nil)

	if items, idx := h.Snapshot(); len(items) != 3 || idx != 2 {
		t.Fatalf("got %v idx=%d, want [A B C] idx=2", items, idx)
	}

	got, ok := h.Back()
	if !ok || got != "B" {
		t.Fatalf("Back #1 = (%q, %v), want (B, true)", got, ok)
	}
	if !h.CanBack() || !h.CanForward() {
		t.Fatalf("expected both CanBack and CanForward at B")
	}

	// Navigating to a new destination truncates forward stack (C dropped).
	h.Record("D", nil)
	if h.CanForward() {
		t.Fatalf("expected CanForward=false after pushing new entry D")
	}
	if items, idx := h.Snapshot(); len(items) != 3 || idx != 2 || items[2] != "D" {
		t.Fatalf("after branch got %v idx=%d, want [A B D] idx=2", items, idx)
	}

	// Exceeding max capacity drops oldest entries cleanly.
	h.Record("E", nil)
	h.Record("F", nil)
	items, idx := h.Snapshot()
	if len(items) != 4 || idx != 3 || items[0] != "B" || items[3] != "F" {
		t.Fatalf("bounded stack got %v idx=%d, want [B D E F] idx=3", items, idx)
	}
}

func TestWorkbenchNavHistoryRoutesSessionsAndPlugins(t *testing.T) {
	st := seedNavTestStore(t)
	wb := NewWorkbench(st, nil, nil)

	// 1. Cold-start placeholder (RouteChat with empty session) should be replaced
	//    by the first real session instead of leaving a phantom blank entry.
	wb.SelectSession("agy", "sess-1")
	if wb.CanGoBack() {
		t.Fatalf("cold-start first session should replace placeholder, CanGoBack must be false")
	}

	// 2. Navigate across sessions, routes, sub-tabs, plugin page, and atomic OpenSessionInChat.
	wb.SelectSession("agy", "sess-2")
	wb.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
	wb.Navigate(state.RouteNoosphere, state.NoosphereTabConstellation)
	wb.Navigate(state.RouteInbox, "")
	wb.Navigate(state.RouteCollab, state.CollabTabGroups)
	wb.Navigate(state.RouteOps, state.OpsTabAnalytics)
	wb.Navigate(state.RoutePlugins, "")
	wb.OpenPluginPage("drawio-viewer", "editor", "Draw.io 流程图", "https://app.diagrams.net/")
	// Compound jump back to Chat with a different session must record ONE entry (no phantom sess-2).
	wb.OpenSessionInChat("agy", "sess-3")

	entries, idx := wb.NavHistorySnapshot()
	if len(entries) != 10 || idx != 9 {
		t.Fatalf("unexpected history len=%d idx=%d entries=%+v", len(entries), idx, entries)
	}

	// Step all the way Back verifying each destination matches in reverse order.
	wantBack := []struct {
		route  state.Route
		sub    string
		sessID string
		plugin string
	}{
		{state.RoutePluginPage, "editor", "", "drawio-viewer"},
		{state.RoutePlugins, "", "", ""},
		{state.RouteOps, state.OpsTabAnalytics, "", ""},
		{state.RouteCollab, state.CollabTabGroups, "", ""},
		{state.RouteInbox, "", "", ""},
		{state.RouteNoosphere, state.NoosphereTabConstellation, "", ""},
		{state.RouteNoosphere, state.NoosphereTabPulse, "", ""},
		{state.RouteChat, "", "sess-2", ""},
		{state.RouteChat, "", "sess-1", ""},
	}

	for i, w := range wantBack {
		if !wb.GoBack() {
			t.Fatalf("GoBack step %d returned false", i)
		}
		rt, sub := st.CurrentRoute()
		if rt != w.route || sub != w.sub {
			t.Fatalf("GoBack step %d: got route=(%q, %q), want (%q, %q)", i, rt, sub, w.route, w.sub)
		}
		if w.sessID != "" && st.ActiveSessionID() != w.sessID {
			t.Fatalf("GoBack step %d: got session=%q, want %q", i, st.ActiveSessionID(), w.sessID)
		}
		if w.plugin != "" {
			var gotPID string
			st.Read(func(s *state.State) { gotPID = s.ActivePluginPage.PluginID })
			if gotPID != w.plugin {
				t.Fatalf("GoBack step %d: got plugin=%q, want %q", i, gotPID, w.plugin)
			}
		}
	}

	if wb.GoBack() {
		t.Fatalf("GoBack at root of history should return false")
	}

	// Step Forward all the way back to sess-3.
	for i := len(wantBack) - 2; i >= 0; i-- {
		if !wb.GoForward() {
			t.Fatalf("GoForward at step %d returned false", i)
		}
	}
	if !wb.GoForward() {
		t.Fatalf("final GoForward to sess-3 returned false")
	}
	rt, _ := st.CurrentRoute()
	if rt != state.RouteChat || st.ActiveSessionID() != "sess-3" {
		t.Fatalf("after full GoForward got (%q, %q), want (chat, sess-3)", rt, st.ActiveSessionID())
	}
	if wb.CanGoForward() {
		t.Fatalf("expected CanGoForward=false at tip of history")
	}
}

func TestWorkbenchNavHistoryReturnChatHomeAndDeletedSessionSkip(t *testing.T) {
	st := seedNavTestStore(t)
	st.SetPluginEnabled("workspace-noosphere", true)
	wb := NewWorkbench(st, nil, nil)

	wb.SelectSession("agy", "sess-1")
	wb.ReturnChatHome()
	// Simulate async Noosphere realm session resolution keeping ChatHomeActive=true:
	// must NOT push a duplicate entry!
	wb.selectNoosphereHomeSession("agy", "sess-2")
	wb.syncNavHistory()

	entries, idx := wb.NavHistorySnapshot()
	if len(entries) != 2 || idx != 1 || !entries[1].ChatHomeActive {
		t.Fatalf("ReturnChatHome should produce exactly 2 entries, got len=%d idx=%d entries=%+v", len(entries), idx, entries)
	}

	// Single Back returns cleanly from 识海对话页 to normal sess-1.
	if !wb.GoBack() {
		t.Fatalf("expected GoBack from 识海对话页 to succeed")
	}
	var homeActive bool
	st.Read(func(s *state.State) { homeActive = s.Noosphere.ChatHomeActive })
	if homeActive || st.ActiveSessionID() != "sess-1" {
		t.Fatalf("after Back from 识海对话页: homeActive=%v sess=%q, want false/sess-1", homeActive, st.ActiveSessionID())
	}

	// Deleted session skip: sess-1 -> sess-2 -> sess-3, delete sess-2, Back jumps straight to sess-1.
	wb.SelectSession("agy", "sess-2")
	wb.SelectSession("agy", "sess-3")
	st.Update(func(s *state.State) {
		delete(s.Sessions, api.ScopeKey("agy", "sess-2"))
	})
	if !wb.GoBack() {
		t.Fatalf("GoBack skipping deleted session returned false")
	}
	if st.ActiveSessionID() != "sess-1" {
		t.Fatalf("expected GoBack to skip deleted sess-2 and land on sess-1, got %q", st.ActiveSessionID())
	}
}

func TestWorkbenchMouseSideButtonsAndOverlayPrecedenceUI(t *testing.T) {
	ui.TakeTurn(t)
	st := seedNavTestStore(t)
	wb := NewWorkbench(st, nil, nil)
	defer wb.Stop()
	wb.SelectSession("agy", "sess-1")

	tt := ui.NewTester(wb.View, 1280, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Navigate via shortcuts and direct methods across sessions & routes.
	wb.SelectSession("agy", "sess-2")
	tt.Frame()
	wb.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
	tt.Frame()
	wb.Navigate(state.RouteInbox, "")
	tt.Frame()

	// 1. Mouse Back side button (ui.KeyBack) -> RouteNoosphere(pulse)
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if rt, sub := st.CurrentRoute(); rt != state.RouteNoosphere || sub != state.NoosphereTabPulse {
		t.Fatalf("after KeyBack #1 got (%q, %q), want (noosphere, pulse)", rt, sub)
	}

	// 2. Mouse Back side button again -> RouteChat(sess-2)
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if rt, _ := st.CurrentRoute(); rt != state.RouteChat || st.ActiveSessionID() != "sess-2" {
		t.Fatalf("after KeyBack #2 got (%q, %q), want (chat, sess-2)", rt, st.ActiveSessionID())
	}

	// 3. Mouse Back side button while composer text input is focused -> STILL navigates to sess-1!
	if err := tt.Click("随心输入"); err == nil {
		tt.Frame()
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if rt, _ := st.CurrentRoute(); rt != state.RouteChat || st.ActiveSessionID() != "sess-1" {
		t.Fatalf("after KeyBack #3 (even with input focus) got (%q, %q), want (chat, sess-1)", rt, st.ActiveSessionID())
	}

	// 4. Mouse Forward side button (ui.KeyForward) -> RouteChat(sess-2) -> RouteNoosphere(pulse)
	tt.Key(0, ui.KeyForward)
	tt.Frame()
	if rt, _ := st.CurrentRoute(); rt != state.RouteChat || st.ActiveSessionID() != "sess-2" {
		t.Fatalf("after KeyForward #1 got (%q, %q), want (chat, sess-2)", rt, st.ActiveSessionID())
	}
	tt.Key(0, ui.KeyForward)
	tt.Frame()
	if rt, sub := st.CurrentRoute(); rt != state.RouteNoosphere || sub != state.NoosphereTabPulse {
		t.Fatalf("after KeyForward #2 got (%q, %q), want (noosphere, pulse)", rt, sub)
	}

	// 5. Keyboard browser equivalents: Alt+Left / Alt+Right (Windows/Linux) or Cmd+[ / Cmd+] (macOS).
	if runtime.GOOS == "darwin" {
		tt.Key(ui.Cmd, ui.KeyBracketLeft)
	} else {
		tt.Key(ui.Alt, ui.KeyLeft)
	}
	tt.Frame()
	if rt, _ := st.CurrentRoute(); rt != state.RouteChat || st.ActiveSessionID() != "sess-2" {
		t.Fatalf("after keyboard Back got (%q, %q), want (chat, sess-2)", rt, st.ActiveSessionID())
	}
	if runtime.GOOS == "darwin" {
		tt.Key(ui.Cmd, ui.KeyBracketRight)
	} else {
		tt.Key(ui.Alt, ui.KeyRight)
	}
	tt.Frame()
	if rt, sub := st.CurrentRoute(); rt != state.RouteNoosphere || sub != state.NoosphereTabPulse {
		t.Fatalf("after keyboard Forward got (%q, %q), want (noosphere, pulse)", rt, sub)
	}

	// 6. Modal precedence: Mouse Back closes Quick HUD without navigating away.
	wb.OpenQuickHUD()
	tt.Frame()
	if !wb.QuickHUDOpen() {
		t.Fatalf("expected QuickHUD to be open")
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if wb.QuickHUDOpen() {
		t.Fatalf("expected KeyBack to close QuickHUD")
	}
	if rt, _ := st.CurrentRoute(); rt != state.RouteNoosphere {
		t.Fatalf("KeyBack closing QuickHUD should not navigate away, got route=%q", rt)
	}

	// 7. Modal precedence: Mouse Back closes Lightbox without navigating away.
	st.OpenLightbox([]state.LightboxImage{{Name: "test.png", Caption: "预览图"}}, 0)
	tt.Frame()
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	var lbOpen bool
	st.Read(func(s *state.State) { lbOpen = s.Lightbox.Open })
	if lbOpen {
		t.Fatalf("expected KeyBack to close Lightbox")
	}
	if rt, _ := st.CurrentRoute(); rt != state.RouteNoosphere {
		t.Fatalf("KeyBack closing Lightbox should not navigate away, got route=%q", rt)
	}
	assertCleanShellReactivity(t, tt)
}
