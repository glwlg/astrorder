package sidebar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestDeleteNonWorktreeSessionRequiresConfirmationAndPreservesOnAPIFailure(t *testing.T) {
	ui.TakeTurn(t)
	var (
		failDelete  atomic.Bool
		deleteCalls atomic.Int32
	)
	failDelete.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v1/sessions/s-normal" {
			deleteCalls.Add(1)
			if failDelete.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "backend disk locked"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.DeleteSessionResponse{OK: true, ID: "s-normal"})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	st := state.NewStore()
	sess := api.Session{
		ID:          "s-normal",
		AgentID:     "ag-codex",
		Title:       "普通业务对话",
		Status:      "idle",
		Workspace:   "/work/demo",
		ProjectID:   "proj-demo",
		ProjectName: "Demo",
	}
	sessKey := sess.Key()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents["ag-codex"] = api.Agent{ID: "ag-codex", Kind: "codex", Name: "Codex", Status: "ready"}
		s.Projects = []api.Project{{ID: "project:local\x00proj-demo", ProjectID: "proj-demo", ProjectName: "Demo", Workspace: "/work/demo", SourceID: "local", AgentID: "ag-codex"}}
		s.Sessions[sessKey] = sess
		s.SessionPins[sessKey] = true
		s.UnreadSessions[sessKey] = true
		s.ActiveSessionKey = sessKey
	})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	sb := NewSidebar(st, client, Callbacks{})

	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
		})
	}, 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Hover action cluster MUST NOT render a high-risk direct trash button.
	if err := tt.Click("删除会话 普通业务对话"); err == nil {
		t.Fatalf("hover row must NOT expose a direct trash delete button")
	}

	// 2. Right-click -> 删除 MUST open confirmation modal and keep session intact before confirm.
	if err := tt.RightClick("普通业务对话"); err != nil {
		t.Fatalf("right-click 普通业务对话: %v", err)
	}
	if err := tt.ChooseMenuItem("删除"); err != nil {
		t.Fatalf("choose 删除: %v", err)
	}
	tt.Frame()
	if !sb.DeleteSessionModalOpen() {
		t.Fatalf("expected confirmation modal open for non-worktree session")
	}
	if deleteCalls.Load() != 0 {
		t.Fatalf("DELETE API must NOT be called before user confirms, got %d", deleteCalls.Load())
	}

	// 3. Clicking cancel closes modal without deleting.
	if err := tt.Click("取消删除会话"); err != nil {
		t.Fatalf("click 取消删除会话: %v", err)
	}
	tt.Frame()
	if sb.DeleteSessionModalOpen() {
		t.Fatalf("expected modal closed after cancel")
	}
	if !tt.HasText("普通业务对话") || deleteCalls.Load() != 0 {
		t.Fatalf("cancelled delete must preserve session and never call DELETE API")
	}

	// 4. Confirming when API fails keeps session, pin, unread, and active key intact + reports error.
	if err := tt.RightClick("普通业务对话"); err != nil {
		t.Fatalf("right-click 普通业务对话 (2): %v", err)
	}
	if err := tt.ChooseMenuItem("删除"); err != nil {
		t.Fatalf("choose 删除 (2): %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认删除会话"); err != nil {
		t.Fatalf("click 确认删除会话 (failure case): %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if deleteCalls.Load() >= 1 && tt.HasText("backend disk locked") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("backend disk locked") {
		t.Fatalf("expected API failure message displayed in confirmation modal; texts=%v", tt.Texts())
	}
	st.Read(func(s *state.State) {
		if _, ok := s.Sessions[sessKey]; !ok {
			t.Fatalf("session must be preserved in store when DELETE API fails")
		}
		if !s.SessionPins[sessKey] || !s.UnreadSessions[sessKey] || s.ActiveSessionKey != sessKey {
			t.Fatalf("pin/unread/active state must stay intact on DELETE failure")
		}
	})

	// 5. Once API recovers and user confirms again, session is deleted cleanly.
	failDelete.Store(false)
	if err := tt.Click("确认删除会话"); err != nil {
		t.Fatalf("click 确认删除会话 (success case): %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if !sb.DeleteSessionModalOpen() && !tt.HasText("普通业务对话") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sb.DeleteSessionModalOpen() || tt.HasText("普通业务对话") {
		t.Fatalf("expected session removed after confirmed DELETE succeeds")
	}

	// 6. Direct deleteSession helper must also roll back completely on API failure.
	failDelete.Store(true)
	st.Update(func(s *state.State) {
		s.Sessions[sessKey] = sess
		s.SessionPins[sessKey] = true
		s.UnreadSessions[sessKey] = true
		s.ActiveSessionKey = sessKey
	})
	sb.deleteSession(sess)
	deadline = time.Now().Add(3 * time.Second)
	restored := false
	for time.Now().Before(deadline) {
		st.Read(func(s *state.State) {
			_, has := s.Sessions[sessKey]
			if has && s.SessionPins[sessKey] && s.UnreadSessions[sessKey] && s.ActiveSessionKey == sessKey {
				restored = true
			}
		})
		if restored && deleteCalls.Load() >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !restored {
		t.Fatalf("expected direct deleteSession to roll back Sessions/Pins/Unread/ActiveSessionKey on API failure")
	}
}

func TestAddProjectModalOfficeSpacePersistsBeforeRefresh(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu             sync.Mutex
		savedOfficeCfg map[string]any
		putCount       int
		refreshSawPut  bool
		refreshDone    = make(chan struct{}, 2)
		failPut        atomic.Bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/files/tree":
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root:  "/work/office-docs",
				Items: []api.FileTreeEntry{},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": api.Project{
					ID:          "project:local\x00proj-office-1",
					ProjectID:   "proj-office-1",
					ProjectName: "Q4 汇报空间",
					Workspace:   "/work/office-docs",
					SourceID:    "local",
					AgentID:     "ag-agy",
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session": api.Session{
					ID:          "s-office-1",
					AgentID:     "ag-agy",
					Title:       "新对话",
					Status:      "idle",
					Workspace:   "/work/office-docs",
					ProjectID:   "proj-office-1",
					ProjectName: "Q4 汇报空间",
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			if failPut.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "settings store readonly"})
				return
			}
			var patch api.PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			if cfg, ok := patch.Configs["office-workspace-mode"]; ok {
				savedOfficeCfg = cfg
			}
			putCount++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Configs: patch.Configs})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			mu.Lock()
			cfg := savedOfficeCfg
			mu.Unlock()
			configs := map[string]map[string]any{}
			if cfg != nil {
				configs["office-workspace-mode"] = cfg
			}
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Configs: configs})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents["ag-agy"] = api.Agent{ID: "ag-agy", Kind: "antigravity", Name: "Antigravity", Status: "ready"}
	})
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())

	sb := NewSidebar(st, client, Callbacks{
		OnRefresh: func() {
			// Simulate Workbench.hydrateInitial() re-reading office-workspace-mode from backend and overwriting store!
			plugCfg, err := client.GetPluginSettings(context.Background())
			if err != nil {
				return
			}
			mu.Lock()
			refreshSawPut = putCount > 0
			mu.Unlock()
			nextKeys := map[string]bool{}
			nextWS := map[string]bool{}
			if modCfg, ok := plugCfg.Configs["office-workspace-mode"]; ok {
				if projMap, okP := modCfg["projects"].(map[string]any); okP {
					if rawKeys, okK := projMap["keys"].([]any); okK {
						for _, item := range rawKeys {
							if s, okS := item.(string); okS {
								nextKeys[s] = true
							}
						}
					}
					if rawWS, okW := projMap["workspaces"].([]any); okW {
						for _, item := range rawWS {
							if s, okS := item.(string); okS {
								nextWS[s] = true
							}
						}
					}
				}
			}
			st.Update(func(s *state.State) {
				s.OfficeProjectKeys = nextKeys
				s.OfficeProjectWorkspaces = nextWS
			})
			select {
			case refreshDone <- struct{}{}:
			default:
			}
		},
	})

	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
		})
	}, 960, 760)
	t.Cleanup(tt.Close)

	// Open AddProjectModal, switch to 办公空间, and submit.
	sb.OpenAddProjectModal()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("/work/office-docs") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sb.addProj.mu.Lock()
	sb.addProj.spaceKind = "office"
	sb.addProj.mu.Unlock()
	sb.requestModalRepaint()
	tt.Frame()

	if err := tt.Click("创建办公空间"); err != nil {
		t.Fatalf("click 确定创建办公空间: %v", err)
	}
	select {
	case <-refreshDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for OnRefresh after office space creation")
	}

	mu.Lock()
	sawPut := refreshSawPut
	mu.Unlock()
	if !sawPut {
		t.Fatalf("office-workspace-mode MUST be persisted via PUT /api/v1/plugins/settings BEFORE OnRefresh runs")
	}

	st.Read(func(s *state.State) {
		if !s.OfficeProjectKeys["project:local\x00proj-office-1"] {
			t.Fatalf("expected newly created office project key preserved after refresh; got keys=%v", s.OfficeProjectKeys)
		}
		if !s.OfficeProjectWorkspaces["/work/office-docs"] {
			t.Fatalf("expected newly created office workspace preserved after refresh; got workspaces=%v", s.OfficeProjectWorkspaces)
		}
	})

	// Failure path: if persisting office-workspace-mode fails, a Warning toast must be pushed.
	failPut.Store(true)
	sb.OpenAddProjectModal()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("/work/office-docs") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sb.addProj.mu.Lock()
	sb.addProj.spaceKind = "office"
	sb.addProj.mu.Unlock()
	sb.requestModalRepaint()
	tt.Frame()
	if err := tt.Click("创建办公空间"); err != nil {
		t.Fatalf("click 确定创建办公空间 (error case): %v", err)
	}
	select {
	case <-refreshDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for OnRefresh (error case)")
	}
	var gotWarn bool
	st.Read(func(s *state.State) {
		for _, toast := range s.Toasts {
			if toast.Kind == state.ToastWarning && len(toast.Message) > 0 {
				gotWarn = true
			}
		}
	})
	if !gotWarn {
		t.Fatalf("expected Warning Toast when persisting office-workspace-mode fails")
	}
}

func TestNavRailHidesDevOnlyDestinationsInOfficeProfile(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.EnabledPlugins["workspace-monitor"] = true
		s.EnabledPlugins["workspace-analytics-gateway"] = true
		s.EnabledPlugins["workspace-agent-accounts"] = true
		s.EnabledPlugins["workspace-meetings"] = true
		s.Sidebar.NavFolded = false
	})

	nr := NewNavRail(st, nil, Callbacks{})
	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			nr.View()
		})
	}, 240, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	for _, devLabel := range []string{"矩阵", "统计", "账号"} {
		if !tt.HasText(devLabel) {
			t.Fatalf("expected dev nav item %q visible in developer mode; texts=%v", devLabel, tt.Texts())
		}
	}

	nr.SetAppProfile("office")
	tt.Frame()
	for _, devLabel := range []string{"矩阵", "统计", "账号"} {
		if tt.HasText(devLabel) {
			t.Fatalf("expected dev nav item %q hidden in office mode; texts=%v", devLabel, tt.Texts())
		}
	}
	for _, officeLabel := range []string{"会话", "Bot", "待办", "会议", "设置"} {
		if !tt.HasText(officeLabel) {
			t.Fatalf("expected office nav item %q visible in office mode; texts=%v", officeLabel, tt.Texts())
		}
	}
}
