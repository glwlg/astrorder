package sidebar_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/chat"
	"astrorder.dev/mygo/internal/features/sidebar"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func waitForCondition(t *testing.T, tt *ui.Tester, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if !cond() {
		t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
	}
}

func dragBetween(tt *ui.Tester, fromX, fromY, toX, toY float32) {
	tt.Press(ui.Point{X: fromX, Y: fromY}, 0)
	for k := 1; k <= 6; k++ {
		f := float32(k) / 6
		tt.MoveTo(ui.Point{X: fromX + (toX-fromX)*f, Y: fromY + (toY-fromY)*f})
	}
	tt.Release(ui.Point{X: toX, Y: toY})
}

func TestAddProjectModalDirectoryTreeMkdirAndSubmit(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var treeCalls int
	var mkdirReq struct {
		ParentPath   string `json:"parent_path"`
		Name         string `json:"name"`
		ConnectionID string `json:"connection_id"`
	}
	var createProjReq api.CreateProjectRequest
	var createSessReq api.CreateSessionRequest
	projCreated := make(chan struct{}, 2)
	sessCreated := make(chan struct{}, 2)
	mkdirDone := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{"ssh": []any{}, "wsl": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/files/tree":
			mu.Lock()
			treeCalls++
			mu.Unlock()
			parent := "/work"
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root:   "/work/projects",
				Parent: &parent,
				Items: []api.FileTreeEntry{
					{Name: "alpha", Path: "/work/projects/alpha", IsDir: true},
					{Name: "beta", Path: "/work/projects/beta", IsDir: true},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/files/mkdir":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&mkdirReq)
			mu.Unlock()
			mkdirDone <- struct{}{}
			_ = json.NewEncoder(w).Encode(api.CreateDirectoryResult{
				OK:   true,
				Path: "/work/projects/my-new-app",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&createProjReq)
			mu.Unlock()
			projCreated <- struct{}{}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": api.Project{
					ID:          "project:local\x00proj-new",
					ProjectID:   "proj-new",
					ProjectName: createProjReq.Name,
					Workspace:   createProjReq.Workspace,
					AgentID:     createProjReq.AgentID,
					SourceID:    "local",
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&createSessReq)
			mu.Unlock()
			sessCreated <- struct{}{}
			_ = json.NewEncoder(w).Encode(api.Session{
				ID:          "s-init-1",
				AgentID:     createSessReq.AgentID,
				Title:       createSessReq.Title,
				Workspace:   createSessReq.Workspace,
				ProjectID:   createSessReq.ProjectID,
				ProjectName: createSessReq.ProjectName,
				Status:      "idle",
				UpdatedAt:   fixedNow.Format(time.RFC3339),
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	st := seedWorkbenchStore()
	st.Update(func(s *state.State) {
		ag := s.Agents["ag-agy"]
		ag.Status = "ready"
		s.Agents["ag-agy"] = ag
	})

	var selectedAgent, selectedSession string
	sb := sidebar.NewSidebar(st, client, sidebar.Callbacks{
		OnSelectSession: func(agentID, sessionID string) {
			selectedAgent = agentID
			selectedSession = sessionID
		},
	})

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
		})
	}, 960, 760, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// 1. Click "新增项目" -> opens AddProjectModal and loads directory tree
	if err := tt.Click("新增项目"); err != nil {
		t.Fatalf("click 新增项目: %v", err)
	}
	if !sb.AddProjectModalOpen() {
		t.Fatalf("expected AddProjectModal to be open")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return tt.HasText("alpha") && tt.HasText("beta")
	}, "directory tree entries alpha & beta")

	mu.Lock()
	gotTreeCalls := treeCalls
	mu.Unlock()
	if gotTreeCalls == 0 {
		t.Fatalf("expected GET /api/v1/files/tree to be called")
	}

	// 2. Click "新建文件夹", type folder name, confirm mkdir
	if err := tt.Click("新建文件夹"); err != nil {
		t.Fatalf("click 新建文件夹: %v", err)
	}
	if err := tt.Click("新文件夹名称"); err != nil {
		t.Fatalf("focus 新文件夹名称: %v", err)
	}
	tt.Type("my-new-app")
	if err := tt.Click("确认新建文件夹"); err != nil {
		t.Fatalf("click 确认新建文件夹: %v", err)
	}
	select {
	case <-mkdirDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for POST /api/v1/files/mkdir")
	}
	mu.Lock()
	gotParent := mkdirReq.ParentPath
	gotName := mkdirReq.Name
	mu.Unlock()
	if gotParent != "/work/projects" || gotName != "my-new-app" {
		t.Fatalf("expected mkdir parent=/work/projects name=my-new-app, got parent=%q name=%q", gotParent, gotName)
	}

	// Wait for selected path to settle to the newly created directory
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return tt.HasText("/work/projects/my-new-app")
	}, "selected path updated to newly created directory")

	// 3. Submit "确定创建项目" -> POST /api/v1/projects + POST /api/v1/sessions
	if err := tt.Click("确定创建项目"); err != nil {
		t.Fatalf("click 确定创建项目: %v", err)
	}
	select {
	case <-projCreated:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for POST /api/v1/projects")
	}
	select {
	case <-sessCreated:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for POST /api/v1/sessions")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return !sb.AddProjectModalOpen()
	}, "AddProjectModal to close after submit")

	mu.Lock()
	pReq := createProjReq
	sReq := createSessReq
	mu.Unlock()
	if pReq.Workspace != "/work/projects/my-new-app" {
		t.Fatalf("expected project workspace /work/projects/my-new-app, got %+v", pReq)
	}
	if sReq.AgentID != "ag-agy" || sReq.ProjectID != "proj-new" || sReq.Workspace != "/work/projects/my-new-app" {
		t.Fatalf("unexpected initial CreateSession payload: %+v", sReq)
	}
	if selectedAgent != "ag-agy" || selectedSession != "s-init-1" {
		t.Fatalf("expected newly created session selected, got (%q, %q)", selectedAgent, selectedSession)
	}
	assertCleanReactivity(t, tt)
}

func TestAddProjectModalClosesWhenProjectSucceedsButInitialSessionFails(t *testing.T) {
	ui.TakeTurn(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/files/tree":
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root:  "/work/demo-proj",
				Items: []api.FileTreeEntry{},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project": api.Project{
					ID:          "project:local\x00proj-demo",
					ProjectID:   "proj-demo",
					ProjectName: "demo-proj",
					Workspace:   "/work/demo-proj",
					SourceID:    "local",
					AgentID:     "local-codex",
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"detail": "codex workspace is outside the allowlist",
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents = map[string]api.Agent{
			"local-codex": {ID: "local-codex", Kind: "codex", Name: "Codex", Status: "ready"},
		}
	})
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	sb := sidebar.NewSidebar(st, client, sidebar.Callbacks{})

	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
		})
	}, 960, 760)
	t.Cleanup(tt.Close)

	if err := tt.Click("新增项目"); err != nil {
		t.Fatalf("click 新增项目: %v", err)
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return tt.HasText("/work/demo-proj")
	}, "directory tree loaded")

	if err := tt.Click("确定创建项目"); err != nil {
		t.Fatalf("click 确定创建项目: %v", err)
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return !sb.AddProjectModalOpen()
	}, "AddProjectModal must close once project is created even if initial session fails")

	var foundProject bool
	st.Read(func(s *state.State) {
		for _, p := range s.Projects {
			if p.ProjectID == "proj-demo" {
				foundProject = true
			}
		}
	})
	if !foundProject {
		t.Fatalf("expected created project proj-demo persisted in store")
	}
}

func TestNewSessionDialogEnvFilterSwitchAgentNoStaleModelAndWorktree(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var gotCreate api.CreateSessionRequest
	createdCh := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/git/worktrees":
			_ = json.NewEncoder(w).Encode(api.GitWorktreesResponse{
				IsGitRepo:     true,
				MainWorkspace: "/work/astrorder",
				CurrentBranch: "main",
				DefaultBranch: "main",
				Branches: []api.GitWorktreeBranch{
					{Name: "main", IsCurrent: true},
					{Name: "dev"},
				},
				CopyableFiles: []api.GitWorktreeCopyCandidate{
					{Path: ".env.local", Size: 128},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&gotCreate)
			mu.Unlock()
			createdCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(api.Session{
				ID:                    "s-new-wt",
				AgentID:               gotCreate.AgentID,
				Title:                 gotCreate.Title,
				Workspace:             "/work/astrorder/.worktrees/feat/my-wt",
				WorktreeRootWorkspace: "/work/astrorder",
				WorktreeBranch:        "feat/my-wt",
				ProjectID:             gotCreate.ProjectID,
				ProjectName:           gotCreate.ProjectName,
				Status:                "idle",
				UpdatedAt:             fixedNow.Format(time.RFC3339),
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		// Seed stale composer model/provider/effort from a prior Codex session to verify NO leakage!
		s.Composer.SelectedProvider = "openai"
		s.Composer.SelectedModel = "gpt-5.4-codex"
		s.Composer.SelectedEffort = "xhigh"
		s.Agents = map[string]api.Agent{
			"ag-codex-local": {
				ID:           "ag-codex-local",
				Kind:         "codex",
				Name:         "Codex Local",
				Status:       "ready",
				ConnectionID: "local",
			},
			"ag-agy-local": {
				ID:           "ag-agy-local",
				Kind:         "antigravity",
				Name:         "Antigravity Local",
				Status:       "ready",
				ConnectionID: "local",
			},
			"ag-wsl-codex": {
				ID:           "ag-wsl-codex",
				Kind:         "codex",
				Name:         "Codex WSL",
				Status:       "ready",
				ConnectionID: "wsl:Ubuntu",
			},
		}
		s.Projects = []api.Project{
			{
				ID:           "proj-local",
				ProjectID:    "proj-local",
				AgentID:      "ag-codex-local",
				ConnectionID: "local",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				UpdatedAt:    fixedNow.Format(time.RFC3339),
			},
		}
		s.Sessions = map[string]api.Session{
			api.ScopeKey("ag-codex-local", "s-existing"): {
				ID:           "s-existing",
				AgentID:      "ag-codex-local",
				Title:        "Codex 主会话",
				ProjectID:    "proj-local",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				ConnectionID: "local",
				Status:       "idle",
				UpdatedAt:    fixedNow.Format(time.RFC3339),
			},
		}
		s.ActiveSessionKey = api.ScopeKey("ag-codex-local", "s-existing")
		s.EnabledPlugins["workflow-git-worktree"] = true
	})

	var selectedAgent, selectedSession string
	sb := sidebar.NewSidebar(st, client, sidebar.Callbacks{
		OnSelectSession: func(agentID, sessionID string) {
			selectedAgent = agentID
			selectedSession = sessionID
		},
	})

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
		})
	}, 980, 820, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// Click project "+" button -> opens NewSessionDialog
	if err := tt.Click("在 Astrorder Core 中新建会话"); err != nil {
		t.Fatalf("click project + button: %v", err)
	}
	if !sb.NewSessionDialogOpen() {
		t.Fatalf("expected NewSessionDialog open")
	}

	// Wait for worktree probe to complete
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return tt.HasText("新建 Worktree")
	}, "Git Worktree probe UI")

	// Open Agent dropdown (click trigger displaying current agent) -> verify local agents present & WSL agent filtered OUT!
	if err := tt.Click("Codex · Codex Local · 本机"); err != nil {
		t.Fatalf("open agent dropdown: %v", err)
	}
	if tt.HasText("Codex WSL") {
		t.Fatalf("WSL agent should be filtered out for local project! texts=%v", tt.Texts())
	}
	if !tt.HasText("Antigravity · Antigravity Local · 本机") {
		t.Fatalf("expected local Antigravity option in dropdown; texts=%v", tt.Texts())
	}
	// Switch Codex -> Antigravity!
	if err := tt.Click("Antigravity · Antigravity Local · 本机"); err != nil {
		t.Fatalf("select Antigravity Local: %v", err)
	}

	// Switch Worktree mode to "新建 Worktree"
	if err := tt.Click("新建 Worktree"); err != nil {
		t.Fatalf("click 新建 Worktree: %v", err)
	}

	// Submit dialog ("创建 Worktree 并新建会话")
	if err := tt.Click("创建 Worktree 并新建会话"); err != nil {
		t.Fatalf("click submit button: %v", err)
	}
	select {
	case <-createdCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for POST /api/v1/sessions")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return !sb.NewSessionDialogOpen()
	}, "NewSessionDialog to close")

	mu.Lock()
	req := gotCreate
	mu.Unlock()
	if req.AgentID != "ag-agy-local" {
		t.Fatalf("expected switched agent_id=ag-agy-local, got %q", req.AgentID)
	}
	// CRITICAL: Must NEVER leak stale Composer Provider/Model/Effort!
	if req.Provider != "" || req.Model != "" || req.Effort != "" {
		t.Fatalf("stale composer provider/model/effort leaked into CreateSessionRequest: %+v", req)
	}
	if req.Worktree == nil || req.Worktree.Mode != "create" || req.Worktree.Branch == "" || req.Worktree.Path == "" {
		t.Fatalf("expected properly built Worktree payload, got %+v", req.Worktree)
	}
	if len(req.Worktree.CopyFiles) != 1 || req.Worktree.CopyFiles[0] != ".env.local" {
		t.Fatalf("expected copy_files=[.env.local], got %+v", req.Worktree.CopyFiles)
	}
	if selectedAgent != "ag-agy-local" || selectedSession != "s-new-wt" {
		t.Fatalf("expected created session selected, got (%q, %q)", selectedAgent, selectedSession)
	}
	assertCleanReactivity(t, tt)
}

func TestSessionContextMenuCopyIDForkHandoffQuoteAndDeleteWorktree(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var forkReqs []api.ForkSessionRequest
	var handoffReq api.HandoffSessionRequest
	var moveReq api.UpdateSessionRequest
	var deleteQuery string

	forkCh := make(chan struct{}, 4)
	handoffCh := make(chan struct{}, 2)
	moveCh := make(chan struct{}, 2)
	delCh := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s-codex-1/fork":
			var req api.ForkSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			forkReqs = append(forkReqs, req)
			n := len(forkReqs)
			mu.Unlock()
			forkCh <- struct{}{}
			id := "s-fork-direct"
			title := "Codex 主会话 (分叉)"
			if req.CreateWorktree {
				id = "s-fork-wt"
				title = "Worktree 分叉会话"
			}
			_ = json.NewEncoder(w).Encode(api.Session{
				ID:        id,
				AgentID:   req.AgentID,
				Title:     title,
				Workspace: "/work/astrorder",
				ProjectID: "proj-1",
				Status:    "idle",
				UpdatedAt: fixedNow.Add(time.Duration(n) * time.Second).Format(time.RFC3339),
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/git/worktrees":
			_ = json.NewEncoder(w).Encode(api.GitWorktreesResponse{
				IsGitRepo:     true,
				MainWorkspace: "/work/astrorder",
				CurrentBranch: "main",
				DefaultBranch: "main",
				Branches:      []api.GitWorktreeBranch{{Name: "main", IsCurrent: true}},
				Worktrees: []api.GitWorktreeEntry{
					{
						Path:         "/work/astrorder/.worktrees/feat/dirty-wt",
						Branch:       "feat/dirty-wt",
						Dirty:        true,
						ChangedFiles: 3,
					},
				},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.ModelChoice{
					{Provider: "openai", Model: "gpt-5.4", Label: "GPT-5.4"},
					{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
					{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
				},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/schedules"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.SessionSchedule{
					{ID: "sched-1", Name: "每日巡检"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s-codex-1/handoff":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&handoffReq)
			mu.Unlock()
			handoffCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(api.HandoffSessionResponse{
				Session: api.Session{
					ID:          "s-handed-off",
					AgentID:     handoffReq.TargetAgentID,
					Title:       "已交接会话",
					Workspace:   "/work/astrorder",
					ProjectID:   "proj-1",
					ProjectName: "Astrorder Core",
					Status:      "idle",
					UpdatedAt:   fixedNow.Add(10 * time.Second).Format(time.RFC3339),
				},
				MigratedSchedulesCount: 1,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/sessions/s-codex-1":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&moveReq)
			mu.Unlock()
			moveCh <- struct{}{}
			ws := ""
			if moveReq.Workspace != nil {
				ws = *moveReq.Workspace
			}
			_ = json.NewEncoder(w).Encode(api.Session{
				ID:          "s-codex-1",
				AgentID:     "ag-codex",
				Title:       "Codex 主会话",
				Workspace:   ws,
				ProjectName: "Second Repo",
				Status:      "idle",
				UpdatedAt:   fixedNow.Format(time.RFC3339),
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/sessions/s-wt-dirty":
			mu.Lock()
			deleteQuery = r.URL.RawQuery
			mu.Unlock()
			delCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(api.DeleteSessionResponse{
				OK:                    true,
				ID:                    "s-wt-dirty",
				WorktreeRemoved:       true,
				WorktreeBranchDeleted: true,
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents = map[string]api.Agent{
			"ag-codex": {ID: "ag-codex", Kind: "codex", Name: "Codex", Status: "ready", ConnectionID: "local"},
			"ag-agy":   {ID: "ag-agy", Kind: "antigravity", Name: "Antigravity", Status: "ready", ConnectionID: "local"},
		}
		s.Projects = []api.Project{
			{ID: "proj-1", ProjectID: "proj-1", AgentID: "ag-codex", ConnectionID: "local", ProjectName: "Astrorder Core", Workspace: "/work/astrorder", UpdatedAt: fixedNow.Format(time.RFC3339)},
			{ID: "proj-2", ProjectID: "proj-2", AgentID: "ag-codex", ConnectionID: "local", ProjectName: "Second Repo", Workspace: "/work/second", UpdatedAt: fixedNow.Add(-time.Hour).Format(time.RFC3339)},
		}
		s.Sessions = map[string]api.Session{
			api.ScopeKey("ag-codex", "s-codex-1"): {
				ID:                      "s-codex-1",
				AgentID:                 "ag-codex",
				Title:                   "Codex 主会话",
				ProjectID:               "proj-1",
				ProjectName:             "Astrorder Core",
				Workspace:               "/work/astrorder",
				ConnectionID:            "local",
				Status:                  "idle",
				SelectedModel:           "gpt-5.4",
				SelectedReasoningEffort: "high",
				UpdatedAt:               fixedNow.Add(-1 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-codex", "s-wt-dirty"): {
				ID:                    "s-wt-dirty",
				AgentID:               "ag-codex",
				Title:                 "Dirty Worktree 会话",
				ProjectID:             "proj-1",
				ProjectName:           "Astrorder Core",
				Workspace:             "/work/astrorder/.worktrees/feat/dirty-wt",
				WorktreeRootWorkspace: "/work/astrorder",
				WorktreeBranch:        "feat/dirty-wt",
				ConnectionID:          "local",
				Status:                "idle",
				UpdatedAt:             fixedNow.Add(-2 * time.Minute).Format(time.RFC3339),
			},
		}
		s.ActiveSessionKey = api.ScopeKey("ag-codex", "s-codex-1")
	})

	var quotedRefs []state.ComposerSessionRef
	var selectedHistory []string
	sb := sidebar.NewSidebar(st, client, sidebar.Callbacks{
		OnSelectSession: func(agentID, sessionID string) {
			selectedHistory = append(selectedHistory, api.ScopeKey(agentID, sessionID))
		},
		OnQuoteSession: func(ref state.ComposerSessionRef) {
			quotedRefs = append(quotedRefs, ref)
			st.AddComposerSessionRef(ref)
		},
	})

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
		})
	}, 960, 820, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// 1. 复制会话 ID
	if err := tt.RightClick("Codex 主会话"); err != nil {
		t.Fatalf("right-click Codex 主会话: %v", err)
	}
	if err := tt.ChooseMenuItem("复制会话 ID"); err != nil {
		t.Fatalf("choose 复制会话 ID: %v", err)
	}
	if got := tt.Clipboard(); got != "s-codex-1" {
		t.Fatalf("expected clipboard s-codex-1, got %q", got)
	}

	// 2. 复制工作区路径
	if err := tt.RightClick("Codex 主会话"); err != nil {
		t.Fatalf("right-click for workspace path: %v", err)
	}
	if err := tt.ChooseMenuItem("复制工作区路径"); err != nil {
		t.Fatalf("choose 复制工作区路径: %v", err)
	}
	if got := tt.Clipboard(); got != "/work/astrorder" {
		t.Fatalf("expected clipboard /work/astrorder, got %q", got)
	}

	// 3. 引用到输入框
	if err := tt.RightClick("Codex 主会话"); err != nil {
		t.Fatalf("right-click for quote: %v", err)
	}
	if err := tt.ChooseMenuItem("引用到输入框"); err != nil {
		t.Fatalf("choose 引用到输入框: %v", err)
	}
	if len(quotedRefs) != 1 || quotedRefs[0].Key != "ag-codex::s-codex-1" {
		t.Fatalf("expected quoted ref ag-codex::s-codex-1, got %+v", quotedRefs)
	}

	// 4. 分叉 -> 创建聊天分支 (same workspace)
	st.SetPluginEnabled("workflow-git-worktree", true)
	tt.Frame()
	if err := tt.RightClick("Codex 主会话"); err != nil {
		t.Fatalf("right-click for direct fork: %v", err)
	}
	if err := tt.ChooseMenuItem("分叉", "创建聊天分支"); err != nil {
		t.Fatalf("choose 分叉 -> 创建聊天分支: %v", err)
	}
	select {
	case <-forkCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for direct fork HTTP call")
	}
	mu.Lock()
	if len(forkReqs) != 1 || forkReqs[0].CreateWorktree || forkReqs[0].AgentID != "ag-codex" {
		t.Fatalf("unexpected direct fork request: %+v", forkReqs)
	}
	mu.Unlock()

	// 5. 分叉 -> 在新 Worktree 中分叉 (ForkWorktreeDialog)
	if err := tt.RightClick("Codex 主会话"); err != nil {
		t.Fatalf("right-click for worktree fork: %v", err)
	}
	if err := tt.ChooseMenuItem("分叉", "在新 Worktree 中分叉"); err != nil {
		t.Fatalf("choose 分叉 -> 在新 Worktree 中分叉: %v", err)
	}
	if !sb.ForkWorktreeDialogOpen() {
		t.Fatalf("expected ForkWorktreeDialog open")
	}
	if err := tt.Click("确认创建分叉"); err != nil {
		t.Fatalf("click 确认创建分叉: %v", err)
	}
	select {
	case <-forkCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for worktree fork HTTP call")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return !sb.ForkWorktreeDialogOpen()
	}, "ForkWorktreeDialog to close")
	mu.Lock()
	if len(forkReqs) != 2 || !forkReqs[1].CreateWorktree || forkReqs[1].WorktreeBranch == "" {
		t.Fatalf("unexpected worktree fork request: %+v", forkReqs)
	}
	mu.Unlock()

	// 6.5. 移动到其他项目 (MoveSessionModal -> PATCH /api/v1/sessions/s-codex-1)
	if err := tt.RightClick("Codex 主会话"); err != nil {
		t.Fatalf("right-click for move project: %v", err)
	}
	if err := tt.ChooseMenuItem("移动到其他项目"); err != nil {
		t.Fatalf("choose 移动到其他项目: %v", err)
	}
	if !sb.MoveSessionModalOpen() {
		t.Fatalf("expected MoveSessionModal open")
	}
	if err := tt.Click("选择要移入的目标项目"); err != nil {
		t.Fatalf("open target project dropdown: %v", err)
	}
	if err := tt.Click("Second Repo (/work/second)"); err != nil {
		t.Fatalf("choose Second Repo: %v", err)
	}
	if err := tt.Click("确认移动"); err != nil {
		t.Fatalf("click 确认移动: %v", err)
	}
	select {
	case <-moveCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for PATCH move session")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return !sb.MoveSessionModalOpen()
	}, "MoveSessionModal to close")
	mu.Lock()
	if moveReq.Workspace == nil || *moveReq.Workspace != "/work/second" {
		t.Fatalf("expected moved workspace=/work/second, got %+v", moveReq)
	}
	mu.Unlock()

	// 7. 转交其他 Agent (HandoffDialog)
	if err := tt.RightClick("Codex 主会话"); err != nil {
		t.Fatalf("right-click for handoff: %v", err)
	}
	if err := tt.ChooseMenuItem("转交其他 Agent"); err != nil {
		t.Fatalf("choose 转交其他 Agent: %v", err)
	}
	if !sb.HandoffDialogOpen() {
		t.Fatalf("expected HandoffDialog open")
	}
	// Wait for models & schedules to load
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return tt.HasText("GPT-5.4") && tt.HasText("每日巡检")
	}, "HandoffDialog models & schedules loaded")

	if err := tt.Click("确认交接"); err != nil {
		t.Fatalf("click 确认交接: %v", err)
	}
	select {
	case <-handoffCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for POST /handoff")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return !sb.HandoffDialogOpen()
	}, "HandoffDialog to close")
	mu.Lock()
	hReq := handoffReq
	mu.Unlock()
	if hReq.SourceAgentID != "ag-codex" || hReq.Model != "gpt-5.4" || !hReq.ArchiveSource || !hReq.MigrateSchedules {
		t.Fatalf("unexpected handoff payload: %+v", hReq)
	}
	st.Read(func(s *state.State) {
		if !s.Sessions["ag-codex::s-codex-1"].Archived {
			t.Fatalf("expected source session archived after handoff")
		}
		if _, ok := s.Sessions["ag-codex::s-handed-off"]; !ok {
			t.Fatalf("expected handed-off session inserted into store")
		}
	})

	// 7. 删除 linked-worktree session -> opens Worktree cleanup confirmation modal!
	if err := tt.RightClick("Dirty Worktree 会话"); err != nil {
		t.Fatalf("right-click Dirty Worktree 会话: %v", err)
	}
	if err := tt.ChooseMenuItem("删除"); err != nil {
		t.Fatalf("choose 删除 on linked worktree session: %v", err)
	}
	if !sb.DeleteSessionModalOpen() {
		t.Fatalf("expected DeleteSessionWorktreeModal open for linked worktree session")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return tt.HasText("检测到该 Worktree 有 3 处未提交修改。")
	}, "dirty worktree warning")

	if err := tt.Click("同时清理 Worktree 目录 (feat/dirty-wt)"); err != nil {
		t.Fatalf("check remove worktree: %v", err)
	}
	if err := tt.Click("强制删除未提交修改（将丢弃未提交更改）"); err != nil {
		t.Fatalf("check force remove worktree: %v", err)
	}
	if err := tt.Click("确认删除会话"); err != nil {
		t.Fatalf("click 确认删除会话: %v", err)
	}
	select {
	case <-delCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for DELETE linked worktree session")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return !sb.DeleteSessionModalOpen()
	}, "DeleteSessionWorktreeModal to close")

	mu.Lock()
	gotDelQ := deleteQuery
	mu.Unlock()
	for _, want := range []string{"agent_id=ag-codex", "remove_worktree=1", "delete_worktree_branch=1", "force_remove_worktree=1"} {
		if !strings.Contains(gotDelQ, want) {
			t.Fatalf("expected DELETE query to contain %q, got %q", want, gotDelQ)
		}
	}
	if len(selectedHistory) == 0 {
		t.Fatalf("expected forked/handed-off sessions to be selected")
	}
	assertCleanReactivity(t, tt)
}

func TestProjectContextMenuDeleteProjectOfficeModeAndBatchDelete(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var officePatch api.PluginSettingsPatch
	var delProjReq api.DeleteProjectFullRequest
	var batchDelBody struct {
		Sessions []api.SessionKeyRef `json:"sessions"`
	}
	officeCh := make(chan struct{}, 4)
	delProjCh := make(chan struct{}, 2)
	batchDelCh := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&officePatch)
			mu.Unlock()
			officeCh <- struct{}{}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/delete":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&delProjReq)
			mu.Unlock()
			delProjCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(api.DeleteProjectResponse{
				OK:              true,
				DeletedSessions: delProjReq.SessionKeys,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/batch-delete":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&batchDelBody)
			mu.Unlock()
			batchDelCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(api.BatchDeleteSessionsResponse{
				OK:      true,
				Deleted: batchDelBody.Sessions,
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	st := seedWorkbenchStore()
	sb := sidebar.NewSidebar(st, client, sidebar.Callbacks{})

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
		})
	}, 960, 820, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// 1. Toggle project to Office Mode ("切换为办公模式")
	if err := tt.RightClick("Astrorder Core"); err != nil {
		t.Fatalf("right-click Astrorder Core: %v", err)
	}
	if err := tt.ChooseMenuItem("切换为办公模式"); err != nil {
		t.Fatalf("choose 切换为办公模式: %v", err)
	}
	select {
	case <-officeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for PUT /api/v1/plugins/settings")
	}
	tt.Frame()
	if !tt.HasText("办公") {
		t.Fatalf("expected 办公 badge on project header after toggle; texts=%v", tt.Texts())
	}
	mu.Lock()
	_, hasOfficeCfg := officePatch.Configs["office-workspace-mode"]
	mu.Unlock()
	if !hasOfficeCfg {
		t.Fatalf("expected office-workspace-mode persisted in plugin settings patch: %+v", officePatch)
	}

	// Toggle back to Dev Mode ("切换为研发模式")
	if err := tt.RightClick("Astrorder Core"); err != nil {
		t.Fatalf("right-click Astrorder Core 2: %v", err)
	}
	if err := tt.ChooseMenuItem("切换为研发模式"); err != nil {
		t.Fatalf("choose 切换为研发模式: %v", err)
	}
	select {
	case <-officeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for second PUT /api/v1/plugins/settings")
	}

	// 2. Copy project path ("复制项目路径")
	if err := tt.RightClick("Astrorder Core"); err != nil {
		t.Fatalf("right-click for copy path: %v", err)
	}
	if err := tt.ChooseMenuItem("复制项目路径"); err != nil {
		t.Fatalf("choose 复制项目路径: %v", err)
	}
	if got := tt.Clipboard(); got != "/work/astrorder" {
		t.Fatalf("expected clipboard /work/astrorder, got %q", got)
	}

	// 3. Delete Project ("删除项目") -> confirmation modal -> POST /api/v1/projects/delete
	if err := tt.RightClick("Astrorder Core"); err != nil {
		t.Fatalf("right-click for delete project: %v", err)
	}
	if err := tt.ChooseMenuItem("删除项目"); err != nil {
		t.Fatalf("choose 删除项目: %v", err)
	}
	if !sb.DeleteProjectModalOpen() {
		t.Fatalf("expected DeleteProjectModal open")
	}
	if err := tt.Click("确认删除项目"); err != nil {
		t.Fatalf("click 确认删除项目: %v", err)
	}
	select {
	case <-delProjCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for POST /api/v1/projects/delete")
	}
	waitForCondition(t, tt, 3*time.Second, func() bool {
		return !sb.DeleteProjectModalOpen() && !tt.HasText("Astrorder Core")
	}, "deleted project removed from sidebar")

	mu.Lock()
	gotDelProj := delProjReq
	mu.Unlock()
	if gotDelProj.DeleteSessions == nil || !*gotDelProj.DeleteSessions {
		t.Fatalf("expected delete_sessions=true, got %+v", gotDelProj)
	}
	if gotDelProj.Workspace != "/work/astrorder" {
		t.Fatalf("expected workspace=/work/astrorder, got %+v", gotDelProj)
	}

	// 4. Overflow menu -> "批量管理会话" -> 全选 -> 批量删除
	if err := tt.Click("更多操作"); err != nil {
		t.Fatalf("click 更多操作: %v", err)
	}
	if err := tt.ChooseMenuItem("批量管理会话"); err != nil {
		t.Fatalf("choose 批量管理会话: %v", err)
	}
	if err := tt.Click("全选会话"); err != nil {
		t.Fatalf("click 全选会话: %v", err)
	}
	if err := tt.Click("批量删除"); err != nil {
		t.Fatalf("click 批量删除: %v", err)
	}
	if !sb.BatchConfirmModalOpen() {
		t.Fatalf("expected BatchConfirmModal open")
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	select {
	case <-batchDelCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for POST /api/v1/sessions/batch-delete")
	}
	mu.Lock()
	gotBatchCount := len(batchDelBody.Sessions)
	mu.Unlock()
	if gotBatchCount == 0 {
		t.Fatalf("expected at least 1 session in batch-delete payload")
	}
}

func TestDragSessionFromSidebarToComposerAndOutgoingText(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var sentCmd api.CommandPayload
	cmdCh := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands" {
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&sentCmd)
			mu.Unlock()
			cmdCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        sentCmd.ID,
				AgentID:   sentCmd.AgentID,
				SessionID: sentCmd.SessionID,
				Action:    sentCmd.Action,
				State:     "accepted",
				Text:      sentCmd.Text,
			})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	st := seedWorkbenchStore()
	st.Update(func(s *state.State) {
		// Ensure active session is idle so Composer renders "发送" button
		alpha := s.Sessions[api.ScopeKey("ag-agy", "s-alpha")]
		alpha.Status = "idle"
		s.Sessions[api.ScopeKey("ag-agy", "s-alpha")] = alpha
	})
	sb := sidebar.NewSidebar(st, client, sidebar.Callbacks{
		OnSelectSession: func(agentID, sessionID string) {
			st.SetActiveSession(agentID, sessionID)
		},
	})
	cv := chat.New(st, client, chat.Callbacks{})

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
			ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
				cv.Render()
			})
		})
	}, 1160, 760, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// 1. Short click still selects session normally without starting drag
	if err := tt.Click("会话 Alpha"); err != nil {
		t.Fatalf("short click 会话 Alpha: %v", err)
	}
	st.Read(func(s *state.State) {
		if len(s.Composer.SessionRefs) != 0 {
			t.Fatalf("short click must not trigger session drag-drop, got %+v", s.Composer.SessionRefs)
		}
	})

	// 2. Drag "会话 Beta" from Sidebar onto Chat Composer ("聊天输入框")
	srcRect, ok := tt.Find("会话 Beta")
	if !ok {
		t.Fatalf("could not locate 会话 Beta row; texts=%v", tt.Texts())
	}
	dstRect, ok := tt.Find("聊天输入框")
	if !ok {
		t.Fatalf("could not locate 聊天输入框 composer card; texts=%v", tt.Texts())
	}

	// Verify mid-drag overlay highlights with "松开以引用会话：会话 Beta"
	fromX, fromY := srcRect.X+srcRect.W/2, srcRect.Y+srcRect.H/2
	toX, toY := dstRect.X+dstRect.W/2, dstRect.Y+dstRect.H/2
	tt.Press(ui.Point{X: fromX, Y: fromY}, 0)
	for k := 1; k <= 6; k++ {
		f := float32(k) / 6
		tt.MoveTo(ui.Point{X: fromX + (toX-fromX)*f, Y: fromY + (toY-fromY)*f})
	}
	if !tt.HasText("松开以引用会话：会话 Beta") {
		t.Fatalf("expected drop overlay text while hovering Composer; texts=%v", tt.Texts())
	}
	tt.Release(ui.Point{X: toX, Y: toY})
	tt.Frame()

	// 3. Verify SessionRef chip staged in Store & rendered in Composer
	st.Read(func(s *state.State) {
		if len(s.Composer.SessionRefs) != 1 {
			t.Fatalf("expected 1 ComposerSessionRef after drop, got %+v", s.Composer.SessionRefs)
		}
		ref := s.Composer.SessionRefs[0]
		if ref.Key != "ag-agy::s-beta" || ref.Title != "会话 Beta" {
			t.Fatalf("unexpected dropped SessionRef: %+v", ref)
		}
	})
	if _, foundRemove := tt.Find("移除引用 会话 Beta"); !foundRemove {
		t.Fatalf("expected session reference chip remove button rendered in composer")
	}

	// 4. Send message with quoted session ref -> verify exact 1:1 ChatComposer.tsx outgoing text!
	st.Update(func(s *state.State) {
		s.Composer.Input = "请结合这个会话排查问题"
	})
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("click 发送: %v", err)
	}
	select {
	case <-cmdCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for POST /api/v1/commands")
	}
	mu.Lock()
	outgoing := sentCmd.Text
	mu.Unlock()
	if !strings.Contains(outgoing, "星序会话引用：\n- 会话 Beta (ag-agy::s-beta)") {
		t.Fatalf("expected 1:1 session reference header in outgoing text, got:\n%s", outgoing)
	}
	if !strings.Contains(outgoing, "aoa sessions read --key <会话键>") {
		t.Fatalf("expected aoa sessions read guidance in outgoing text, got:\n%s", outgoing)
	}
	if !strings.HasSuffix(outgoing, "\n\n请结合这个会话排查问题") {
		t.Fatalf("expected user message appended after reference block, got:\n%s", outgoing)
	}
	st.Read(func(s *state.State) {
		if len(s.Composer.SessionRefs) != 0 {
			t.Fatalf("expected Composer.SessionRefs cleared after send, got %+v", s.Composer.SessionRefs)
		}
	})

	// 5. Also verify chip removal button works directly
	dragBetween(tt, fromX, fromY, toX, toY)
	tt.Frame()
	if err := tt.Click("移除引用 会话 Beta"); err != nil {
		t.Fatalf("click 移除引用 会话 Beta: %v", err)
	}
	st.Read(func(s *state.State) {
		if len(s.Composer.SessionRefs) != 0 {
			t.Fatalf("expected Composer.SessionRefs empty after clicking remove, got %+v", s.Composer.SessionRefs)
		}
	})
	assertCleanReactivity(t, tt)
}
