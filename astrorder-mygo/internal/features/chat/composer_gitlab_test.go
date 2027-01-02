package chat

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

func TestComposerRemovesGoalModeButtonAndShowsGitLabStatusPill(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var gitlabCalls int
	var lastWorkspace, lastSessionID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/gitlab/pipelines" {
			mu.Lock()
			gitlabCalls++
			lastWorkspace = r.URL.Query().Get("workspace")
			lastSessionID = r.URL.Query().Get("session_id")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
				Configured: true,
				Matched:    true,
				Instance: &api.GitLabInstance{
					ID:   "gl-corp",
					Name: "Corp GitLab",
				},
				LatestPipeline: &api.GitLabPipelineSummary{
					ID:            402,
					Status:        "running",
					Ref:           "main",
					ShortSHA:      "abc1234",
					MatchesHead:   true,
					MatchesBranch: true,
					Duration:      95,
					AuthorName:    "luwei",
					CommitTitle:   "perf: eliminate desktop chat scroll jank",
					WebURL:        "https://gitlab.internal/platform/astrorder/-/pipelines/402",
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.SetPluginEnabled("gitlab-ci-viewer", true)
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "m-1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "检查流水线"},
	}, "")

	var openedTab state.SidecarTab
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, client, Callbacks{
		OnOpenSidecar: func(tab state.SidecarTab) {
			openedTab = tab
		},
	})

	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	now := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(render, 1440, 900, ui.TesterOptions{Now: now})
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Redundant "目标模式" toolbar button must NOT be rendered in Row 1.
	if tt.HasText("目标模式") {
		t.Fatalf("expected redundant '目标模式' toolbar button to be removed, texts=%v", tt.Texts())
	}

	// 2. Wait for async GitLab status fetch to resolve and render the pill.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if v.gitlabVer.Load() > 0 && tt.HasText("#402") && tt.HasText("运行中") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()

	if !tt.HasText("#402") || !tt.HasText("运行中") {
		t.Fatalf("expected GitLab status pill '#402' + '运行中', texts=%v", tt.Texts())
	}

	mu.Lock()
	calls := gitlabCalls
	ws := lastWorkspace
	sid := lastSessionID
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected exactly 1 /api/v1/gitlab/pipelines call within TTL, got %d", calls)
	}
	if ws != sess.Workspace || sid != sess.ID {
		t.Fatalf("unexpected query params workspace=%q session_id=%q", ws, sid)
	}

	// 3. Left-click opens Sidecar GitLab tab.
	if err := tt.Click("查看 GitLab CI 流水线"); err != nil {
		t.Fatalf("click GitLab CI pill failed: %v", err)
	}
	if openedTab != sidecarTabGitLab {
		t.Fatalf("expected OnOpenSidecar(%q), got %q", sidecarTabGitLab, openedTab)
	}

	// 4. Right-click quotes GitLab CI status summary into composer input.
	if err := tt.RightClick("查看 GitLab CI 流水线"); err != nil {
		t.Fatalf("right-click GitLab CI pill failed: %v", err)
	}
	var quotedInput string
	st.Read(func(s *state.State) { quotedInput = s.Composer.Input })
	if !strings.Contains(quotedInput, "[GitLab CI 状态]") || !strings.Contains(quotedInput, "Pipeline #402") {
		t.Fatalf("expected quoted GitLab CI status in composer input, got %q", quotedInput)
	}

	// 5. Underlying GoalMode state (e.g. via /goal) still renders the objective strip cleanly.
	st.Update(func(s *state.State) {
		s.Composer.GoalMode = true
	})
	tt.Frame()
	if !tt.HasText("设定目标") {
		t.Fatalf("expected GoalMode objective strip to remain functional when GoalMode=true, texts=%v", tt.Texts())
	}
}

func TestComposerGitLabStatusPillVisibilityAndStatuses(t *testing.T) {
	// Verify all WebView 1:1 status classifications.
	cases := []struct {
		status string
		label  string
		tone   string
		active bool
	}{
		{"success", "通过", "success", false},
		{"running", "运行中", "running", true},
		{"pending", "排队中", "pending", true},
		{"created", "排队中", "pending", true},
		{"preparing", "排队中", "pending", true},
		{"scheduled", "排队中", "pending", true},
		{"failed", "失败", "failed", false},
		{"canceled", "已取消", "muted", false},
		{"manual", "待手动", "manual", false},
		{"skipped", "已跳过", "muted", false},
	}
	for _, tc := range cases {
		lbl, tone, active := classifyGitLabPipelineStatus(tc.status)
		if lbl != tc.label || tone != tc.tone || active != tc.active {
			t.Fatalf("classifyGitLabPipelineStatus(%q) = (%q,%q,%v), want (%q,%q,%v)",
				tc.status, lbl, tone, active, tc.label, tc.tone, tc.active)
		}
	}

	// 1. Plugin disabled -> zero API calls, no pill shown.
	t.Run("plugin_disabled", func(t *testing.T) {
		ui.TakeTurn(t)
		var mu sync.Mutex
		var gitlabCalls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/gitlab/pipelines" {
				mu.Lock()
				gitlabCalls++
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
					Configured: true,
					Matched:    true,
					LatestPipeline: &api.GitLabPipelineSummary{
						ID:     901,
						Status: "success",
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		st.SetPluginEnabled("gitlab-ci-viewer", false)
		st.SetMessages(sess.AgentID, sess.ID, []api.Message{
			{ID: "m-1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "hi"},
		}, "")
		v := New(st, api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), Callbacks{})
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			v.Render()
		}, 1440, 900)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()
		time.Sleep(40 * time.Millisecond)
		tt.Frame()

		mu.Lock()
		got := gitlabCalls
		mu.Unlock()
		if got != 0 {
			t.Fatalf("expected 0 GitLab API calls when gitlab-ci-viewer plugin is disabled, got %d", got)
		}
		if tt.HasText("#901") || tt.HasText("GitLab CI") {
			t.Fatalf("expected no GitLab pill when plugin disabled, texts=%v", tt.Texts())
		}
	})

	// 2. Non-GitLab repo (Matched=false) -> hidden & cached (no spam across frames).
	t.Run("unmatched_repo_hidden", func(t *testing.T) {
		ui.TakeTurn(t)
		var mu sync.Mutex
		var gitlabCalls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/gitlab/pipelines" {
				mu.Lock()
				gitlabCalls++
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
					Configured: true,
					Matched:    false,
					Reason:     "not a gitlab remote",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		st.SetPluginEnabled("gitlab-ci-viewer", true)
		st.SetMessages(sess.AgentID, sess.ID, []api.Message{
			{ID: "m-1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "hi"},
		}, "")
		v := New(st, api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), Callbacks{})
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			v.Render()
		}, 1440, 900)
		t.Cleanup(tt.Close)
		tt.Frame()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if v.gitlabVer.Load() > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		for i := 0; i < 5; i++ {
			tt.Frame()
		}

		mu.Lock()
		got := gitlabCalls
		mu.Unlock()
		if got != 1 {
			t.Fatalf("expected unmatched repo cached after 1 call, got %d", got)
		}
		if tt.HasText("GitLab CI") {
			t.Fatalf("expected no GitLab pill for unmatched repo, texts=%v", tt.Texts())
		}
	})

	// 3. Matched repo with no pipelines yet -> shows clean "GitLab CI" fallback pill;
	//    branch change triggers refresh and switches cleanly to failed pipeline state.
	t.Run("no_pipeline_fallback_and_branch_refresh", func(t *testing.T) {
		ui.TakeTurn(t)
		var mu sync.Mutex
		var gitlabCalls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/gitlab/pipelines" {
				mu.Lock()
				gitlabCalls++
				callNum := gitlabCalls
				mu.Unlock()
				if callNum == 1 {
					_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
						Configured: true,
						Matched:    true,
					})
				} else {
					_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
						Configured: true,
						Matched:    true,
						LatestPipeline: &api.GitLabPipelineSummary{
							ID:     518,
							Status: "failed",
							Ref:    "feat/ci-pill",
						},
					})
				}
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		st.SetPluginEnabled("gitlab-ci-viewer", true)
		st.Update(func(s *state.State) {
			s.Composer.WorktreeBranch = "main"
		})
		st.SetMessages(sess.AgentID, sess.ID, []api.Message{
			{ID: "m-1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "hi"},
		}, "")
		v := New(st, api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), Callbacks{})
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			v.Render()
		}, 1440, 900)
		t.Cleanup(tt.Close)
		tt.Frame()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if v.gitlabVer.Load() >= 1 && tt.HasText("GitLab CI") {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		tt.Frame()
		if !tt.HasText("GitLab CI") {
			t.Fatalf("expected 'GitLab CI' fallback pill when matched without pipelines, texts=%v", tt.Texts())
		}

		// Switch branch -> triggers immediate refresh -> updates to #518 失败.
		st.Update(func(s *state.State) {
			s.Composer.WorktreeBranch = "feat/ci-pill"
		})
		tt.Frame()
		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if v.gitlabVer.Load() >= 2 && tt.HasText("#518") && tt.HasText("失败") {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		tt.Frame()
		if !tt.HasText("#518") || !tt.HasText("失败") {
			t.Fatalf("expected refreshed failed pipeline '#518' + '失败' after branch switch, texts=%v", tt.Texts())
		}
	})
}
