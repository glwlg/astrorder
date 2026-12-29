package ops

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		page.ViewSidecarPanel(c, state.OpsTabGitLab)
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
