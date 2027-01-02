package ops

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestGitLabAutoDetectsActiveSessionWorkspaceAndReloadsOnSwitch(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/gitlab/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.GitLabInstance{
					{ID: "inst-corp", Name: "公司自建gitlab", Host: "git.corp.local", IsDefault: true},
				},
			})
		case "/api/v1/gitlab/pipelines":
			q := r.URL.Query()
			ws := q.Get("workspace")
			cid := q.Get("connection_id")
			sid := q.Get("session_id")
			inst := q.Get("instance_id")
			mu.Lock()
			requests = append(requests, ws+"|"+cid+"|"+sid+"|"+inst)
			mu.Unlock()
			if ws == "" {
				_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
					Configured: true,
					Matched:    false,
					Reason:     "未指定或检测到 GitLab 项目路径（project_path）",
				})
				return
			}
			proj := "infra/astrorder"
			pipID := int64(801)
			ref := "master"
			if ws == "/home/luwei/workspace/payments" {
				proj = "fin/payments"
				pipID = int64(902)
				ref = "release"
			}
			pip := api.GitLabPipelineSummary{
				ID:     pipID,
				Status: "success",
				Ref:    ref,
				SHA:    "abc12345",
			}
			_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
				Configured: true,
				Matched:    true,
				Repo: &api.GitLabRepoInfo{
					Host:        "git.corp.local",
					ProjectPath: proj,
					Branch:      ref,
				},
				Instance:       &api.GitLabInstance{ID: "inst-corp", Name: "公司自建gitlab", Host: "git.corp.local"},
				LatestPipeline: &pip,
				Pipelines:      []api.GitLabPipelineSummary{pip},
			})
		case "/api/v1/gitlab/pipelines/801", "/api/v1/gitlab/pipelines/902":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelineDetailResponse{
				Pipeline: api.GitLabPipelineSummary{ID: 801, Status: "success", Ref: "master"},
				Stages:   []api.GitLabStageGroup{{Name: "build", Status: "success"}},
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Sessions: []api.Session{
			{ID: "sess-a", AgentID: "ag-1", Workspace: "/home/luwei/workspace/astrorder", ConnectionID: "wsl"},
			{ID: "sess-b", AgentID: "ag-1", Workspace: "/home/luwei/workspace/payments", ConnectionID: "wsl"},
		},
	})
	st.SetActiveSession("ag-1", "sess-a")

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})
	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.ViewSidecarPanel(state.OpsTabGitLab)
	}, 520, 820)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("infra/astrorder") && tt.HasText("#801") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("infra/astrorder") || !tt.HasText("#801") {
		t.Fatalf("expected auto-detected GitLab pipeline #801 for active workspace; texts=%v", tt.Texts())
	}

	// Verify workspace, connection_id, session_id were sent and instance_id was omitted for auto host-match.
	mu.Lock()
	firstReq := ""
	if len(requests) > 0 {
		firstReq = requests[0]
	}
	mu.Unlock()
	if firstReq != "/home/luwei/workspace/astrorder|wsl|sess-a|" {
		t.Fatalf("unexpected first gitlab pipelines query = %q", firstReq)
	}

	// Switch active session to a different workspace -> GitLab CI reloads automatically!
	st.SetActiveSession("ag-1", "sess-b")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("fin/payments") && tt.HasText("#902") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("fin/payments") || !tt.HasText("#902") {
		t.Fatalf("expected auto-reload to fin/payments #902 after switching session; texts=%v", tt.Texts())
	}
}

func TestGitLabTwoPaneLayoutWatchPlayAndQuoteToComposer(t *testing.T) {
	var (
		mu            sync.Mutex
		watchStarted  bool
		watchCanceled bool
		playedJobID   bool
		activeWatches []api.GitLabPipelineWatch
		recentWatches []api.GitLabPipelineWatch
	)
	nowISO := time.Now().Add(-2 * time.Minute).Format(time.RFC3339)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/gitlab/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.GitLabInstance{
					{ID: "inst-corp", Name: "公司自建gitlab", Host: "git.corp.local", IsDefault: true},
				},
			})
		case r.URL.Path == "/api/v1/gitlab/pipelines":
			p1 := api.GitLabPipelineSummary{
				ID:            3437,
				Status:        "running",
				Source:        "push",
				Ref:           "master",
				SHA:           "02d0c891abcdef1234",
				ShortSHA:      "02d0c891",
				CommitTitle:   "feat(monitoring): 完成统一监控二期 Batch 2-5",
				CommitMessage: "feat(monitoring): 完成统一监控二期 Batch 2-5\n\n- 节点取证\n- 流量对账",
				AuthorName:    "郭路伟",
				MatchesHead:   true,
				CreatedAt:     nowISO,
				WebURL:        "https://git.corp.local/ops/OpsCore/-/pipelines/3437",
			}
			p2 := api.GitLabPipelineSummary{
				ID:          3436,
				Status:      "success",
				Ref:         "master",
				ShortSHA:    "25c3b173",
				CommitTitle: "fix(agent): config-state绑定node_id",
				AuthorName:  "guoluwei",
				Duration:    81,
				CreatedAt:   time.Now().Add(-3 * time.Hour).Format(time.RFC3339),
			}
			_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
				Configured: true,
				Matched:    true,
				Repo: &api.GitLabRepoInfo{
					Host:        "git.corp.local",
					ProjectPath: "ops/OpsCore",
					Branch:      "master",
					HeadSHA:     "02d0c891abcdef",
				},
				Instance:       &api.GitLabInstance{ID: "inst-corp", Name: "公司自建gitlab", Host: "git.corp.local"},
				LatestPipeline: &p1,
				Pipelines:      []api.GitLabPipelineSummary{p1, p2},
			})
		case r.URL.Path == "/api/v1/gitlab/pipelines/3437":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelineDetailResponse{
				Pipeline: api.GitLabPipelineSummary{
					ID:     3437,
					Status: "running",
					Source: "push",
					Ref:    "master",
					WebURL: "https://git.corp.local/ops/OpsCore/-/pipelines/3437",
				},
				Stages: []api.GitLabStageGroup{
					{
						Name:   "update-manifests",
						Status: "pending",
						Jobs: []api.GitLabJobSummary{
							{ID: 7001, Name: "update-all-manifests-manual", Stage: "update-manifests", Status: "manual", WebURL: "https://git.corp.local/ops/OpsCore/-/jobs/7001"},
						},
					},
					{
						Name:   "build",
						Status: "running",
						Jobs: []api.GitLabJobSummary{
							{ID: 7002, Name: "build-portal-frontend-image", Stage: "build", Status: "success", Duration: 81, WebURL: "https://git.corp.local/ops/OpsCore/-/jobs/7002"},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/gitlab/watch":
			mu.Lock()
			resp := api.GitLabWatchListResponse{
				Items:  append([]api.GitLabPipelineWatch(nil), activeWatches...),
				Recent: append([]api.GitLabPipelineWatch(nil), recentWatches...),
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(resp)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/gitlab/watch":
			wItem := api.GitLabPipelineWatch{
				ID:                  "watch-3437",
				State:               "watching",
				PipelineID:          3437,
				PipelineStatus:      "running",
				NotifyOnSuccess:     true,
				AutoFetchFailedLogs: true,
				PollCount:           1,
			}
			mu.Lock()
			watchStarted = true
			activeWatches = []api.GitLabPipelineWatch{wItem}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.GitLabWatchStartResponse{Watch: wItem})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/gitlab/watch/watch-3437":
			cItem := api.GitLabPipelineWatch{ID: "watch-3437", State: "canceled", PipelineID: 3437}
			mu.Lock()
			watchCanceled = true
			activeWatches = nil
			recentWatches = []api.GitLabPipelineWatch{cItem}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "watch": cItem})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/gitlab/jobs/7001/play":
			mu.Lock()
			playedJobID = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job": api.GitLabJobSummary{ID: 7001, Name: "update-all-manifests-manual", Stage: "update-manifests", Status: "running"},
			})
		case r.URL.Path == "/api/v1/gitlab/jobs/7001/trace":
			_ = json.NewEncoder(w).Encode(api.GitLabJobTraceResponse{
				JobID:      7001,
				TailLines:  200,
				TotalLines: 12,
				Trace:      "Running update-all-manifests-manual\nManifests synced OK",
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Sessions: []api.Session{
			{ID: "sess-ops", AgentID: "ag-1", Workspace: "/home/luwei/workspace/OpsCore", ConnectionID: "wsl"},
		},
	})
	st.SetActiveSession("ag-1", "sess-ops")

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})
	defer page.Close()

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.ViewSidecarPanel(state.OpsTabGitLab)
	}, 940, 760)

	waitUntil(t, tt, "gitlab 2-pane sidecar hydrated", func() bool {
		return tt.HasText("ops/OpsCore") &&
			tt.HasText("Pipeline #3437") &&
			tt.HasText("#3436") &&
			tt.HasText("update-all-manifests-manual") &&
			tt.HasText("build-portal-frontend-image")
	})

	// 1. Verify authentic 2-pane split geometry: left pipeline list (#3436) is to the LEFT of right detail (Pipeline #3437)!
	var leftX, rightX float32
	for _, n := range tt.AccessAll() {
		if n.Name == "#3436" && leftX == 0 {
			leftX = n.Bounds.X
		}
		if strings.Contains(n.Name, "Pipeline #3437") && rightX == 0 {
			rightX = n.Bounds.X
		}
	}
	if leftX == 0 || rightX == 0 || rightX <= leftX+120 {
		t.Fatalf("expected 2-pane split layout at 940px width (leftX=%.1f, rightX=%.1f)", leftX, rightX)
	}

	// 2. Expand full commit message body
	if err := tt.Click("▸ 查看完整提交说明"); err != nil {
		t.Fatalf("click 查看完整提交说明: %v", err)
	}
	tt.Frame()
	if !tt.HasText("流量对账") {
		t.Fatalf("expected expanded commit message body; texts=%v", tt.Texts())
	}

	// 3. Start & cancel watch notification
	if err := tt.Click("完成后通知会话 / 失败自动拉日志"); err != nil {
		t.Fatalf("click watch start: %v", err)
	}
	waitUntil(t, tt, "watch active banner visible", func() bool {
		mu.Lock()
		started := watchStarted
		mu.Unlock()
		return started && tt.HasText("监控中 · 完成后通知会话") && tt.HasText("取消监控")
	})
	if err := tt.Click("取消监控"); err != nil {
		t.Fatalf("click 取消监控: %v", err)
	}
	waitUntil(t, tt, "watch canceled", func() bool {
		mu.Lock()
		canceled := watchCanceled
		mu.Unlock()
		return canceled && tt.HasText("完成后通知会话 / 失败自动拉日志")
	})

	// 4. Play manual job -> opens bottom Job Log Dock and quotes log snippet into Composer!
	if err := tt.Click("触发 update-all-manifests-manual"); err != nil {
		t.Fatalf("click play manual job: %v", err)
	}
	waitUntil(t, tt, "manual job played & trace dock opened", func() bool {
		mu.Lock()
		played := playedJobID
		mu.Unlock()
		return played && tt.HasText("Manifests synced OK")
	})
	if err := tt.Click("引用日志到对话框"); err != nil {
		t.Fatalf("click 引用日志到对话框: %v", err)
	}
	tt.Frame()
	var comp string
	st.Read(func(s *state.State) { comp = s.Composer.Input })
	if !strings.Contains(comp, "[GitLab CI 日志片段]") || !strings.Contains(comp, "Manifests synced OK") {
		t.Fatalf("expected quoted GitLab log snippet in composer, got %q", comp)
	}
}
