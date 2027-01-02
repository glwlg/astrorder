package chat

import (
	"encoding/binary"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func encodeUTF16LEWithBOM(s string) []byte {
	u16 := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(u16)*2)
	out[0] = 0xFF
	out[1] = 0xFE
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(out[2+i*2:4+i*2], v)
	}
	return out
}

func TestResolveWorkspaceOpenTarget(t *testing.T) {
	origDetect := defaultWSLDistroFunc
	defaultWSLDistroFunc = func() string { return "Debian" }
	t.Cleanup(func() { defaultWSLDistroFunc = origDetect })

	cases := []struct {
		name        string
		goos        string
		ws          string
		sessConnID  string
		agentConnID string
		envDistro   string
		wantPath    string
		wantSSH     bool
	}{
		{
			name:       "windows WSL explicit distro in session conn",
			goos:       "windows",
			ws:         "/home/luwei/workspace/glwlg/astrorder",
			sessConnID: "wsl:Ubuntu-26.04",
			wantPath:   `\\wsl.localhost\Ubuntu-26.04\home\luwei\workspace\glwlg\astrorder`,
		},
		{
			name:        "windows WSL explicit distro in agent conn case-insensitive",
			goos:        "windows",
			ws:          "/home/luwei/workspace/glwlg/astrorder/",
			sessConnID:  "wsl",
			agentConnID: "WSL:Ubuntu-24.04",
			wantPath:    `\\wsl.localhost\Ubuntu-24.04\home\luwei\workspace\glwlg\astrorder`,
		},
		{
			name:       "windows WSL env fallback",
			goos:       "windows",
			ws:         "/home/luwei/workspace/glwlg/astrorder",
			sessConnID: "wsl",
			envDistro:  "Ubuntu-26.04",
			wantPath:   `\\wsl.localhost\Ubuntu-26.04\home\luwei\workspace\glwlg\astrorder`,
		},
		{
			name:       "windows WSL default distro detector fallback",
			goos:       "windows",
			ws:         "/home/luwei/workspace/glwlg/astrorder",
			sessConnID: "wsl",
			wantPath:   `\\wsl.localhost\Debian\home\luwei\workspace\glwlg\astrorder`,
		},
		{
			name:       "windows WSL root path",
			goos:       "windows",
			ws:         "/",
			sessConnID: "wsl:Ubuntu-26.04",
			wantPath:   `\\wsl.localhost\Ubuntu-26.04`,
		},
		{
			name:       "windows /mnt/<drive> subdir",
			goos:       "windows",
			ws:         "/mnt/p/DevApp",
			sessConnID: "wsl:Ubuntu-26.04",
			wantPath:   `P:\DevApp`,
		},
		{
			name:       "windows /mnt/<drive> root",
			goos:       "windows",
			ws:         "/mnt/c",
			sessConnID: "wsl",
			wantPath:   `C:\`,
		},
		{
			name:       "windows /mnt/non-drive treated as WSL POSIX",
			goos:       "windows",
			ws:         "/mnt/data/repo",
			sessConnID: "wsl:Ubuntu-26.04",
			wantPath:   `\\wsl.localhost\Ubuntu-26.04\mnt\data\repo`,
		},
		{
			name:     "windows drive forward slashes normalized",
			goos:     "windows",
			ws:       "C:/Projects/foo",
			wantPath: `C:\Projects\foo`,
		},
		{
			name:     "windows existing UNC path preserved",
			goos:     "windows",
			ws:       `\\wsl.localhost\Ubuntu\home\dev`,
			wantPath: `\\wsl.localhost\Ubuntu\home\dev`,
		},
		{
			name:       "windows SSH colon connection",
			goos:       "windows",
			ws:         "/srv/app",
			sessConnID: "ssh:prod-1",
			wantPath:   "",
			wantSSH:    true,
		},
		{
			name:        "windows SSH dash connection on agent",
			goos:        "windows",
			ws:          "/srv/app",
			agentConnID: "ssh-staging",
			wantPath:    "",
			wantSSH:     true,
		},
		{
			name:       "linux SSH connection",
			goos:       "linux",
			ws:         "/srv/app",
			sessConnID: "ssh:prod-1",
			wantPath:   "",
			wantSSH:    true,
		},
		{
			name:     "linux local path untouched",
			goos:     "linux",
			ws:       "/home/luwei/workspace/glwlg/astrorder",
			wantPath: "/home/luwei/workspace/glwlg/astrorder",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotPath, gotSSH := resolveWorkspaceOpenTarget(tc.goos, tc.ws, tc.sessConnID, tc.agentConnID, tc.envDistro)
			if gotPath != tc.wantPath || gotSSH != tc.wantSSH {
				t.Fatalf("resolveWorkspaceOpenTarget(%q, %q, %q, %q, %q) = (%q, %v), want (%q, %v)",
					tc.goos, tc.ws, tc.sessConnID, tc.agentConnID, tc.envDistro,
					gotPath, gotSSH, tc.wantPath, tc.wantSSH)
			}
		})
	}
}

func TestParseWSLDistroListAndEnvironments(t *testing.T) {
	utf16Out := encodeUTF16LEWithBOM("\r\n* Ubuntu-26.04\r\nDebian\r\n")
	if got := parseWSLDistroList(utf16Out); got != "Ubuntu-26.04" {
		t.Fatalf("parseWSLDistroList(UTF-16LE) = %q, want Ubuntu-26.04", got)
	}
	if got := parseWSLDistroList([]byte("\xef\xbb\xbfUbuntu-24.04\n")); got != "Ubuntu-24.04" {
		t.Fatalf("parseWSLDistroList(UTF-8 BOM) = %q, want Ubuntu-24.04", got)
	}

	envs := []api.EnvironmentInfo{
		{ID: "local", Kind: "local", Name: "Local"},
		{ID: "wsl:Ubuntu-26.04", Kind: "wsl", Name: "WSL · Ubuntu-26.04"},
	}
	if got := extractWSLDistroFromEnvironments(envs); got != "Ubuntu-26.04" {
		t.Fatalf("extractWSLDistroFromEnvironments(id) = %q, want Ubuntu-26.04", got)
	}
	envsByName := []api.EnvironmentInfo{
		{ID: "wsl-default", Kind: "wsl", Name: "WSL · Ubuntu-24.04"},
	}
	if got := extractWSLDistroFromEnvironments(envsByName); got != "Ubuntu-24.04" {
		t.Fatalf("extractWSLDistroFromEnvironments(name) = %q, want Ubuntu-24.04", got)
	}
}

func TestOpenWorkspaceFolderFlows(t *testing.T) {
	ui.TakeTurn(t)
	t.Run("Windows WSL uses environments fallback and explorer fallback", func(t *testing.T) {
		origGOOS := runtimeGOOSFunc
		origOpen := openPathFunc
		origFallback := openPlatformFallbackFunc
		t.Cleanup(func() {
			runtimeGOOSFunc = origGOOS
			openPathFunc = origOpen
			openPlatformFallbackFunc = origFallback
		})

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/environments" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []api.EnvironmentInfo{
						{ID: "wsl:Ubuntu-26.04", Kind: "wsl", Name: "WSL · Ubuntu-26.04"},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}))
		defer srv.Close()

		var openedPrimary, openedFallback string
		done := make(chan struct{}, 1)
		runtimeGOOSFunc = func() string { return "windows" }
		openPathFunc = func(path string) error {
			openedPrimary = path
			return os.ErrNotExist
		}
		openPlatformFallbackFunc = func(path string) error {
			openedFallback = path
			select {
			case done <- struct{}{}:
			default:
			}
			return nil
		}

		st, sess := makeSeededStore()
		st.Update(func(s *state.State) {
			cur := s.Sessions[sess.Key()]
			cur.Workspace = "/home/luwei/workspace/glwlg/astrorder"
			cur.ConnectionID = "wsl"
			s.Sessions[sess.Key()] = cur
		})

		client := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
		v := New(st, client, Callbacks{})
		v.openWorkspaceFolder(v.snapshot())

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for explorer fallback")
		}

		want := `\\wsl.localhost\Ubuntu-26.04\home\luwei\workspace\glwlg\astrorder`
		if openedPrimary != want || openedFallback != want {
			t.Fatalf("opened primary=%q fallback=%q, want %q", openedPrimary, openedFallback, want)
		}
	})

	t.Run("SSH opens Sidecar Files with toast instead of OS error", func(t *testing.T) {
		origOpen := openPathFunc
		t.Cleanup(func() { openPathFunc = origOpen })
		openPathCalled := false
		openPathFunc = func(path string) error {
			openPathCalled = true
			return nil
		}

		var openedTab state.SidecarTab
		st, sess := makeSeededStore()
		st.Update(func(s *state.State) {
			cur := s.Sessions[sess.Key()]
			cur.Workspace = "/srv/prod/app"
			cur.ConnectionID = "ssh:prod-1"
			s.Sessions[sess.Key()] = cur
		})
		v := New(st, nil, Callbacks{
			OnOpenSidecar: func(tab state.SidecarTab) {
				openedTab = tab
			},
		})
		v.openWorkspaceFolder(v.snapshot())

		if openPathCalled {
			t.Fatal("SSH workspace must not invoke local OpenPath")
		}
		if openedTab != state.SidecarFiles {
			t.Fatalf("expected SidecarFiles opened for SSH workspace, got %q", openedTab)
		}
		var foundToast bool
		st.Read(func(s *state.State) {
			for _, toast := range s.Toasts {
				if strings.Contains(toast.Message, "远程 SSH 目录暂不支持用本机资源管理器打开，已打开右侧文件树") {
					foundToast = true
				}
			}
		})
		if !foundToast {
			t.Fatal("expected informative SSH toast")
		}
	})

	t.Run("WASM calls POST /api/v1/system/open-file", func(t *testing.T) {
		origGOOS := runtimeGOOSFunc
		t.Cleanup(func() { runtimeGOOSFunc = origGOOS })
		runtimeGOOSFunc = func() string { return "js" }

		var gotBody map[string]string
		done := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/open-file" {
				_ = json.NewDecoder(r.Body).Decode(&gotBody)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "opened": gotBody["path"]})
				select {
				case done <- struct{}{}:
				default:
				}
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		client := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
		v := New(st, client, Callbacks{})
		v.openWorkspaceFolder(v.snapshot())

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for POST /api/v1/system/open-file")
		}
		if gotBody["path"] != sess.Workspace || gotBody["action"] != "open" || gotBody["session_id"] != sess.ID {
			t.Fatalf("unexpected open-file payload: %+v", gotBody)
		}
	})
}

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}

func TestChangesPanelSwarmSchedulesAndOutputs(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	schedules := []api.SessionSchedule{
		{
			ID:           "sch-1",
			AgentID:      "agy-wsl",
			SessionID:    "sess-1",
			Name:         "每日晨报巡检",
			Prompt:       "汇总昨日 CI 流水线结果与待处理 PR",
			Enabled:      true,
			ScheduleKind: "daily",
			DailyTime:    "09:00",
			WhenBusy:     "skip",
			NextRunAt:    time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
			LastStatus:   "sent",
		},
		{
			ID:              "sch-2",
			AgentID:         "agy-wsl",
			SessionID:       "sess-1",
			Name:            "每小时构建健康检查",
			Prompt:          "检查构建节点磁盘与测试缓存",
			Enabled:         false,
			ScheduleKind:    "interval",
			IntervalMinutes: 60,
			WhenBusy:        "queue",
			LastStatus:      "skipped_busy",
		},
	}

	var patchedEnabled *bool
	var ranScheduleID string
	var deletedScheduleID string
	var createdPayload api.SessionScheduleInput

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/sess-1/swarm":
			_ = json.NewEncoder(w).Encode(api.SessionSwarmDetail{
				Supported:            true,
				Available:            true,
				Active:               true,
				Kind:                 "swarm",
				Title:                "前端与后端并发联调",
				CoordinatorSessionID: "sess-1",
				CurrentSessionID:     "sess-1",
				IsCoordinator:        true,
				Summary:              api.SessionSwarmSummary{Total: 2, Working: 1, Waiting: 1},
				Members: []api.SessionSwarmMember{
					{
						Name:           "coordinator",
						Role:           "coordinator",
						IsCoordinator:  true,
						ConversationID: "sess-1",
						AgentID:        "agy-wsl",
						Model:          "google/gemini-neon-high",
						WorkspaceMode:  "inherit",
						State:          "waiting",
						Brief:          "统筹任务分工并整合验收",
						UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
					},
					{
						Name:           "ui-worker",
						Role:           "frontend",
						ConversationID: "conv-worker-1",
						AgentID:        "agy-wsl",
						Model:          "anthropic/claude-opus-5.5-high",
						WorkspaceMode:  "share",
						State:          "working",
						Brief:          "实现聊天顶部 Swarm 悬浮面板与定时表单",
						LastMessage:    "正在补齐定时任务切换开关与单测",
						UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
					},
				},
				Board: []api.SessionSwarmBoardItem{
					{
						ID:        "b-1",
						Kind:      "brief",
						Author:    "coordinator",
						Targets:   []string{"ui-worker"},
						Text:      "请优先补齐右上角子代理与定时任务悬浮面板",
						CreatedAt: time.Now().Add(-3 * time.Minute).UTC().Format(time.RFC3339),
					},
					{
						ID:        "b-2",
						Kind:      "message",
						Author:    "ui-worker",
						Targets:   []string{"coordinator"},
						Text:      "已完成面板框架，正在跑竞态测试",
						CreatedAt: time.Now().Add(-1 * time.Minute).UTC().Format(time.RFC3339),
					},
				},
			})
			return

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/sess-1/schedules":
			mu.Lock()
			cp := append([]api.SessionSchedule(nil), schedules...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"items": cp})
			return

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/sess-1/schedules":
			var req api.SessionScheduleInput
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			createdPayload = req
			created := api.SessionSchedule{
				ID:              "sch-3",
				AgentID:         req.AgentID,
				SessionID:       "sess-1",
				Name:            req.Name,
				Prompt:          req.Prompt,
				Enabled:         true,
				ScheduleKind:    req.ScheduleKind,
				DailyTime:       req.DailyTime,
				WeekdayMask:     req.WeekdayMask,
				IntervalMinutes: req.IntervalMinutes,
				CronExpr:        req.CronExpr,
				WhenBusy:        req.WhenBusy,
				NextRunAt:       time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
			}
			schedules = append([]api.SessionSchedule{created}, schedules...)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(created)
			return

		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/schedules/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/schedules/")
			var patch api.SessionSchedulePatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			patchedEnabled = patch.Enabled
			var updated api.SessionSchedule
			for i := range schedules {
				if schedules[i].ID == id {
					if patch.Enabled != nil {
						schedules[i].Enabled = *patch.Enabled
					}
					updated = schedules[i]
					break
				}
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(updated)
			return

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/run"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/schedules/"), "/run")
			mu.Lock()
			ranScheduleID = id
			var updated api.SessionSchedule
			for i := range schedules {
				if schedules[i].ID == id {
					schedules[i].LastStatus = "sent"
					updated = schedules[i]
					break
				}
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.SessionScheduleRunResult{
				Schedule:  updated,
				Outcome:   "sent",
				CommandID: "cmd-run-1",
			})
			return

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/schedules/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/schedules/")
			mu.Lock()
			deletedScheduleID = id
			next := schedules[:0]
			for _, s := range schedules {
				if s.ID != id {
					next = append(next, s)
				}
			}
			schedules = next
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": true, "id": id})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{
			ID: "u-1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message",
			Text: "请输出周报 Word 和配图",
			Attachments: []api.Attachment{
				{ID: "user-att-1", Name: "user-reference.txt", MediaType: "text/plain", URL: "/api/v1/attachments/user-att-1"},
			},
		},
		{
			ID: "a-1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message",
			Text: "已生成产物文档与架构配图。",
			Attachments: []api.Attachment{
				{ID: "out-docx", Name: "季度架构评审报告.docx", MediaType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", URL: "/api/v1/attachments/out-docx", Size: 48200},
				{ID: "out-png", Name: "topology.png", MediaType: "image/png", URL: "/api/v1/attachments/out-png", Size: 128400},
			},
		},
	}, "")
	st.Update(func(s *state.State) {
		s.Tasks[sess.Key()] = []api.Task{
			{
				ID:        "task-sub-1",
				SessionID: sess.ID,
				AgentID:   sess.AgentID,
				Kind:      "subagent",
				Title:     "api-auditor",
				Status:    "running",
				TargetID:  "conv-sub-2",
				Command:   "审计 OpenAPI 路由一致性",
				UpdatedAt: time.Now().UTC().Format(time.RFC3339),
			},
		}
	})

	var selectedAgent, selectedSession string
	var openedLightbox []state.LightboxImage
	var openedSidecarTab state.SidecarTab

	client := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
	v := New(st, client, Callbacks{
		OnSelectSession: func(agentID, sessionID string) {
			selectedAgent = agentID
			selectedSession = sessionID
		},
		OnOpenLightbox: func(imgs []state.LightboxImage, idx int) {
			openedLightbox = imgs
		},
		OnOpenSidecar: func(tab state.SidecarTab) {
			openedSidecarTab = tab
		},
	})

	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Wait for initial background fetch of swarm + schedules on session bind.
	waitForCondition(t, 3*time.Second, func() bool {
		sw, _, _, sc, _, _ := v.currentChangesData(sess.Key())
		return sw.Available && len(sc) == 2
	})
	tt.Frame()

	// 1. Click header button "子代理、定时与产物" to open floating panel.
	if err := tt.Click("子代理、定时与产物"); err != nil {
		t.Fatalf("click header changes button failed: %v", err)
	}
	tt.Frame()

	// Verify Swarm members + live subagent task BOTH render!
	for _, want := range []string{"Swarm 团队", "ui-worker", "api-auditor", "独立工作副本", "claude-opus-5.5-high"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Swarm panel text %q, texts=%v", want, tt.Texts())
		}
	}

	// Switch inner tab to 协作黑板 and check board log!
	if err := tt.Click("协作黑板 2"); err != nil {
		t.Fatalf("click 协作黑板 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("已完成面板框架，正在跑竞态测试") {
		t.Fatalf("expected board log message, texts=%v", tt.Texts())
	}

	// Switch back to 成员列表 and click ui-worker -> opens subagent session & closes panel!
	if err := tt.Click("成员列表 3"); err != nil {
		t.Fatalf("click 成员列表 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ui-worker"); err != nil {
		t.Fatalf("click ui-worker failed: %v", err)
	}
	tt.Frame()
	if selectedAgent != "agy-wsl" || selectedSession != "conv-worker-1" {
		t.Fatalf("clicking member opened (%q, %q), want (agy-wsl, conv-worker-1)", selectedAgent, selectedSession)
	}
	if v.changesPanelOpen {
		t.Fatal("expected panel to close after jumping to member session")
	}

	// 2. Re-open panel and switch to 定时 tab.
	if err := tt.Click("子代理、定时与产物"); err != nil {
		t.Fatalf("re-open changes panel failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("定时 2"); err != nil {
		t.Fatalf("click 定时 tab failed: %v", err)
	}
	tt.Frame()

	for _, want := range []string{"定时任务", "每日晨报巡检", "每天 09:00", "每 1 小时", "已发送", "正忙跳过"} {
		if !tt.HasText(want) {
			t.Fatalf("expected schedule text %q, texts=%v", want, tt.Texts())
		}
	}

	// Toggle schedule switch -> PATCH /api/v1/schedules/sch-1
	if err := tt.Click("切换定时任务 每日晨报巡检"); err != nil {
		t.Fatalf("toggle schedule switch failed: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		mu.Lock()
		patched := patchedEnabled != nil && !*patchedEnabled
		mu.Unlock()
		if !patched {
			return false
		}
		v.changesMu.RLock()
		busy := v.schedBusyID
		v.changesMu.RUnlock()
		return busy == ""
	})
	tt.Frame()

	// Click 立即运行 -> POST /api/v1/schedules/sch-1/run
	if err := tt.Click("立即运行 每日晨报巡检"); err != nil {
		t.Fatalf("click 立即运行 failed: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		mu.Lock()
		ran := ranScheduleID == "sch-1"
		mu.Unlock()
		if !ran {
			return false
		}
		v.changesMu.RLock()
		busy := v.schedBusyID
		v.changesMu.RUnlock()
		return busy == ""
	})
	tt.Frame()

	// Create new schedule via inline form -> POST /api/v1/sessions/sess-1/schedules
	if err := tt.Click("新建定时任务"); err != nil {
		t.Fatalf("click 新建定时任务 failed: %v", err)
	}
	tt.Frame()
	v.schedFormNameSig.Set("工作日午间复盘")
	v.schedFormPromptSig.Set("检查今日所有变更并总结风险")
	tt.Frame()
	if err := tt.Click("工作日"); err != nil {
		t.Fatalf("click 工作日 failed: %v", err)
	}
	if err := tt.Click("排队等待空闲"); err != nil {
		t.Fatalf("click 排队等待空闲 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存 failed: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		mu.Lock()
		ok := createdPayload.Prompt == "检查今日所有变更并总结风险"
		mu.Unlock()
		if !ok {
			return false
		}
		tt.Frame()
		return tt.HasText("工作日午间复盘") && tt.HasText("删除 每小时构建健康检查")
	})
	if createdPayload.ScheduleKind != "weekly" || createdPayload.WeekdayMask != 62 || createdPayload.WhenBusy != "queue" {
		t.Fatalf("unexpected create schedule payload: %+v", createdPayload)
	}
	if !tt.HasText("工作日午间复盘") {
		t.Fatalf("expected newly created schedule visible, texts=%v", tt.Texts())
	}

	// Delete schedule -> confirm -> DELETE /api/v1/schedules/sch-2
	if err := tt.Click("删除 每小时构建健康检查"); err != nil {
		t.Fatalf("click delete schedule failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除 failed: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		mu.Lock()
		gotDel := deletedScheduleID == "sch-2"
		mu.Unlock()
		if !gotDel {
			return false
		}
		_, _, _, curScheds, _, _ := v.currentChangesData(sess.Key())
		for _, s := range curScheds {
			if s.ID == "sch-2" {
				return false
			}
		}
		tt.Frame()
		return tt.HasText("已删除定时任务「每小时构建健康检查」")
	})
	if !tt.HasText("已删除定时任务「每小时构建健康检查」") {
		t.Fatalf("expected delete success toast, texts=%v", tt.Texts())
	}

	// 3. Switch to 产物 tab: only assistant attachments appear (count is 2, not 3), user attachment excluded!
	if err := tt.Click("产物 2"); err != nil {
		t.Fatalf("click 产物 tab failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("季度架构评审报告.docx") || !tt.HasText("Word 文档") || !tt.HasText("topology.png") || !tt.HasText("图片") {
		t.Fatalf("expected assistant outputs with friendly type labels, texts=%v", tt.Texts())
	}
	outputs := collectAssistantOutputs(v.snapshot().Messages)
	if len(outputs) != 2 {
		t.Fatalf("collectAssistantOutputs len = %d, want 2 (excluding user attachment): %+v", len(outputs), outputs)
	}
	for _, out := range outputs {
		if out.Name == "user-reference.txt" {
			t.Fatal("user attachments must NOT appear in assistant outputs")
		}
	}

	// Click image output -> opens Lightbox & closes panel
	if err := tt.Click("打开产物 topology.png"); err != nil {
		t.Fatalf("click image output failed: %v", err)
	}
	tt.Frame()
	if len(openedLightbox) != 1 || openedLightbox[0].Name != "topology.png" {
		t.Fatalf("expected Lightbox opened for topology.png, got %+v", openedLightbox)
	}

	// Re-open, click Word doc output -> opens Sidecar Preview
	if err := tt.Click("子代理、定时与产物"); err != nil {
		t.Fatalf("re-open changes panel failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("打开产物 季度架构评审报告.docx"); err != nil {
		t.Fatalf("click docx output failed: %v", err)
	}
	tt.Frame()
	if openedSidecarTab != state.SidecarPreview {
		t.Fatalf("expected SidecarPreview for docx output, got %q", openedSidecarTab)
	}

	// 4. Escape dismisses open panel
	if err := tt.Click("子代理、定时与产物"); err != nil {
		t.Fatalf("re-open changes panel for Escape test failed: %v", err)
	}
	tt.Frame()
	if !v.changesPanelOpen {
		t.Fatal("expected panel open before Escape")
	}
	if !v.HandleKey(0, ui.KeyEscape) || v.changesPanelOpen {
		t.Fatal("Escape should dismiss floating changes panel")
	}
	tt.Frame()
}

func TestSessionSafeAttachmentUploadAndSubmitRollback(t *testing.T) {
	ui.TakeTurn(t)
	uploadGate := make(chan struct{})
	var mu sync.Mutex
	failSend := false
	var sentAttachmentIDs []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/attachments" {
			<-uploadGate
			_ = json.NewEncoder(w).Encode(api.Attachment{
				ID:        "att-uploaded-42",
				Name:      "shot.png",
				MediaType: "image/png",
				URL:       "/api/v1/attachments/att-uploaded-42",
				Size:      128,
			})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands" {
			var payload api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&payload)
			mu.Lock()
			sentAttachmentIDs = append([]string(nil), payload.AttachmentIDs...)
			shouldFail := failSend
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "backend busy"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        payload.ID,
				AgentID:   payload.AgentID,
				SessionID: payload.SessionID,
				Action:    payload.Action,
				State:     "accepted",
				Text:      payload.Text,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	client := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
	v := New(st, client, Callbacks{})

	// Case 1: Submit while upload is still in flight -> waits for upload & sends real AttachmentID!
	v.stageAttachmentBytes("shot.png", "image/png", "", makeTinyPNG(t))
	st.Update(func(s *state.State) {
		s.Composer.Input = "附上截图请查收"
	})
	v.submitComposer(false)
	close(uploadGate)

	waitForCondition(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(sentAttachmentIDs) == 1
	})
	if sentAttachmentIDs[0] != "att-uploaded-42" {
		t.Fatalf("sent attachment IDs = %v, want [att-uploaded-42]", sentAttachmentIDs)
	}

	// Case 2: Send failure on active session restores BOTH Input and Attachments!
	mu.Lock()
	failSend = true
	mu.Unlock()

	st.Update(func(s *state.State) {
		s.Composer.Input = "失败应保留草稿和附件"
		s.Composer.Attachments = []state.ComposerAttachment{
			{
				Key:        "att-keep-1",
				Attachment: api.Attachment{ID: "att-keep-1", Name: "report.pdf", MediaType: "application/pdf"},
			},
		}
	})
	v.submitComposer(false)

	waitForCondition(t, 3*time.Second, func() bool {
		var restored bool
		st.Read(func(s *state.State) {
			restored = !s.Composer.Sending && s.Composer.Input == "失败应保留草稿和附件" && len(s.Composer.Attachments) == 1
		})
		return restored
	})

	// Case 3: Send failure after switching to another session MUST NOT clobber the new session's composer!
	st.Update(func(s *state.State) {
		s.Composer.Input = "旧会话发送文本"
		s.Composer.Attachments = nil
	})
	v.submitComposer(false)
	st.SetActiveSession(sess.AgentID, "sess-2")
	st.Update(func(s *state.State) {
		s.Composer.Input = "新会话正在输入"
	})

	waitForCondition(t, 3*time.Second, func() bool {
		var done bool
		st.Read(func(s *state.State) {
			done = !s.Composer.Sending
		})
		return done
	})
	var activeInput string
	st.Read(func(s *state.State) {
		activeInput = s.Composer.Input
	})
	if activeInput != "新会话正在输入" {
		t.Fatalf("failed send on old session clobbered new session composer: got %q", activeInput)
	}
}

func TestVisualAuditChangesPanelSnapshot(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	seedAntigravityModels(st)
	st.Update(func(s *state.State) {
		ag := s.Agents[sess.AgentID]
		ag.Name = "Antigravity · WSL"
		ag.Kind = "antigravity"
		s.Agents[sess.AgentID] = ag
		cur := s.Sessions[sess.Key()]
		cur.Title = "Swarm 协同与定时巡检面板"
		cur.Workspace = "/home/luwei/workspace/glwlg/astrorder"
		cur.ConnectionID = "wsl:Ubuntu-26.04"
		s.Sessions[sess.Key()] = cur
		s.Tasks[sess.Key()] = []api.Task{
			{
				ID:        "sub-task-1",
				SessionID: sess.ID,
				AgentID:   sess.AgentID,
				Kind:      "subagent",
				Title:     "api-auditor",
				Status:    "running",
				TargetID:  "conv-sub-2",
				Command:   "核对 schedules 与 open-file 后端路由契约",
				UpdatedAt: time.Now().UTC().Format(time.RFC3339),
			},
		}
	})
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{
			ID:        "m-u1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      "user",
			Kind:      "message",
			Text:      "请修复 Windows 下 WSL 工作区打开报错，并补齐右上角子代理、定时任务与产物悬浮面板。",
			CreatedAt: time.Now().Add(-6 * time.Minute).UTC().Format(time.RFC3339),
		},
		{
			ID:        "m-a1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      "assistant",
			Kind:      "message",
			Text:      "已完成以下两项改动：\n\n- **工作区目录解析**：自动识别 `wsl:<distro>`、`/mnt/<drive>` 与 SSH 远端，在 Windows 上解析为 `\\\\wsl.localhost\\<distro>\\...` 并支持 `explorer.exe` 无黑窗回退。\n- **右上角悬浮面板**：与 WebView 1:1 对齐 `Swarm / 子代理`、`定时任务` 与 `产物` 三个分段标签页，支持实时切换、立即运行与内联新建定时任务。",
			Attachments: []api.Attachment{
				{ID: "att-doc-1", Name: "架构变更说明.docx", MediaType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", URL: "/api/v1/attachments/att-doc-1", Size: 64500},
				{ID: "att-md-1", Name: "release-notes.md", MediaType: "text/markdown", URL: "/api/v1/attachments/att-md-1", Size: 8420},
			},
			CreatedAt: time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339),
		},
	}, "")

	v := New(st, nil, Callbacks{})
	v.changesMu.Lock()
	v.swarmBySession[sess.Key()] = api.SessionSwarmDetail{
		Supported:            true,
		Available:            true,
		Active:               true,
		Kind:                 "swarm",
		Title:                "聊天工作台并发交付组",
		CoordinatorSessionID: sess.ID,
		CurrentSessionID:     sess.ID,
		IsCoordinator:        true,
		Summary:              api.SessionSwarmSummary{Total: 3, Working: 2, Waiting: 1},
		Members: []api.SessionSwarmMember{
			{
				Name:           "coordinator",
				Role:           "coordinator",
				IsCoordinator:  true,
				ConversationID: sess.ID,
				AgentID:        sess.AgentID,
				Model:          "google/gemini-neon-high",
				WorkspaceMode:  "inherit",
				State:          "waiting",
				Brief:          "统筹任务分工、代码评审与最终验证",
				UpdatedAt:      time.Now().Add(-1 * time.Minute).UTC().Format(time.RFC3339),
			},
			{
				Name:           "ui-panel",
				Role:           "frontend",
				ConversationID: "conv-ui-panel",
				AgentID:        sess.AgentID,
				Model:          "anthropic/claude-opus-5.5-high",
				WorkspaceMode:  "share",
				State:          "working",
				Brief:          "构建 Braun ET66 右上角悬浮面板与定时表单",
				LastMessage:    "正在渲染成员名册、协作黑板与定时任务开关",
				UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
			},
			{
				Name:           "wsl-path-fix",
				Role:           "platform",
				ConversationID: "conv-wsl-fix",
				AgentID:        sess.AgentID,
				Model:          "openai/gpt-5.4-codex",
				WorkspaceMode:  "branch",
				State:          "stopped",
				Brief:          "实现 Windows WSL UNC 路径解析与 explorer.exe 回退",
				UpdatedAt:      time.Now().Add(-4 * time.Minute).UTC().Format(time.RFC3339),
			},
		},
		Board: []api.SessionSwarmBoardItem{
			{
				ID:        "b-1",
				Kind:      "brief",
				Author:    "coordinator",
				Targets:   []string{"ui-panel", "wsl-path-fix"},
				Text:      "请分别完成 WSL UNC 路径修复与右上角子代理定时面板",
				CreatedAt: time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339),
			},
		},
	}
	v.schedulesBySession[sess.Key()] = []api.SessionSchedule{
		{
			ID:           "sch-1",
			AgentID:      sess.AgentID,
			SessionID:    sess.ID,
			Name:         "每日晨报巡检",
			Prompt:       "汇总昨日 CI 流水线结果与高优待办",
			Enabled:      true,
			ScheduleKind: "daily",
			DailyTime:    "09:00",
			WhenBusy:     "skip",
			NextRunAt:    time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339),
			LastStatus:   "sent",
		},
		{
			ID:              "sch-2",
			AgentID:         sess.AgentID,
			SessionID:       sess.ID,
			Name:            "每小时构建健康检查",
			Prompt:          "检查构建节点状态与测试缓存",
			Enabled:         true,
			ScheduleKind:    "interval",
			IntervalMinutes: 60,
			WhenBusy:        "queue",
			NextRunAt:       time.Now().Add(35 * time.Minute).UTC().Format(time.RFC3339),
			LastStatus:      "skipped_busy",
		},
	}
	v.changesMu.Unlock()

	v.changesPanelOpen = true
	v.changesTab = changesTabSwarm
	v.changesTabPickedFor = sess.Key()

	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil rendered image for visual audit snapshot")
	}

	outPath := resolveChatAuditSnapshotPath(t, "audit_chat_subagents_schedules_panel.png")
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatalf("mkdir snapshot dir: %v", err)
	}
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create snapshot file %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	t.Logf("Saved visual audit snapshot to %s (%dx%d)", outPath, img.Bounds().Dx(), img.Bounds().Dy())
}
