package ops

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	gitlabTwoPaneBreakpoint float32 = 580
	gitlabPollInterval              = 8 * time.Second
)

// Crisp inline Tabler SVGs matching plugins/official/gitlab-ci-viewer/src/icons.tsx 1:1.
var (
	gitlabFoxSVG      = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 14l-9 7l-9 -7l3 -11l3 7h6l3 -7z"/></svg>`))
	gitlabBellSVG     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10 5a2 2 0 1 1 4 0a7 7 0 0 1 4 6v3a4 4 0 0 0 2 3h-16a4 4 0 0 0 2 -3v-3a7 7 0 0 1 4 -6"/><path d="M9 17v1a3 3 0 0 0 6 0v-1"/></svg>`))
	gitlabBellRingSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10 5a2 2 0 0 1 4 0a7 7 0 0 1 4 6v3a4 4 0 0 0 2 3h-16a4 4 0 0 0 2 -3v-3a7 7 0 0 1 4 -6"/><path d="M9 17v1a3 3 0 0 0 6 0v-1"/><path d="M21 6.727a11.05 11.05 0 0 0 -2.794 -3.727"/><path d="M3 6.727a11.05 11.05 0 0 1 2.792 -3.727"/></svg>`))
	gitlabBellOffSVG  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9.346 5.353c.21 -.129 .428 -.246 .654 -.353a2 2 0 1 1 4 0a7 7 0 0 1 4 6v3m-1 3h-13a4 4 0 0 0 2 -3v-3a6.996 6.996 0 0 1 1.273 -3.707"/><path d="M9 17v1a3 3 0 0 0 6 0v-1"/><path d="M3 3l18 18"/></svg>`))
	gitlabPlaySVG     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M7 4v16l13 -8z"/></svg>`))
	gitlabStopSVG     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 7a2 2 0 0 1 2 -2h10a2 2 0 0 1 2 2v10a2 2 0 0 1 -2 2h-10a2 2 0 0 1 -2 -2z"/></svg>`))
	gitlabFileTextSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14 3v4a1 1 0 0 0 1 1h4"/><path d="M17 21h-10a2 2 0 0 1 -2 -2v-14a2 2 0 0 1 2 -2h7l5 5v11a2 2 0 0 1 -2 2z"/><path d="M9 9l1 0"/><path d="M9 13l6 0"/><path d="M9 17l6 0"/></svg>`))
	gitlabMinimizeSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 19v-2a2 2 0 0 1 2 -2h2"/><path d="M15 5v2a2 2 0 0 0 2 2h2"/><path d="M5 15h2a2 2 0 0 1 2 2v2"/><path d="M5 9h2a2 2 0 0 0 2 -2v-2"/></svg>`))
	gitlabQuoteSVG    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 4a3 3 0 0 1 3 3v8a3 3 0 0 1 -3 3h-5l-5 3v-3h-2a3 3 0 0 1 -3 -3v-8a3 3 0 0 1 3 -3h12z"/><path d="M13 8l3 3l-3 3"/><path d="M16 11h-8"/></svg>`))
)

type gitlabState struct {
	loaded        bool
	loading       bool
	detailLoading bool
	traceLoading  bool
	busy          bool
	watchBusy     bool
	err           string
	detailErr     string
	traceErr      string
	status        string

	instances          []api.GitLabInstance
	selectedInstanceID string
	instancePinned     bool
	activeWorkspaceKey string
	pipelinesResp      api.GitLabPipelinesResponse
	selectedPipelineID int64
	detail             *api.GitLabPipelineDetailResponse
	selectedJobID      int64
	selectedJob        *api.GitLabJobSummary
	trace              *api.GitLabJobTraceResponse

	watches       []api.GitLabPipelineWatch
	recentWatches []api.GitLabPipelineWatch

	tailLines         int // 100 | 200 | 500 (matching GitLabCIViewer.tsx)
	logOpen           bool
	traceExpanded     bool
	scopeOpen         bool
	commitMsgExpanded bool

	// Measured layout width of the GitLab container (for real responsive 2-pane split)
	panelWidth float32

	// Background polling state for active pipelines
	lastLoadedAt time.Time
	lastPollAt   time.Time
	pollInFlight bool
	pollTimer    *time.Timer

	// UI-thread buffers
	projectPathBuf string
	refBuf         string
}

func (p *Page) recordGitLabPanelWidth(w float32, svc ui.Services) {
	if p == nil || w <= 0 {
		return
	}
	prev := p.gitlab.panelWidth
	p.gitlab.panelWidth = w
	prevTwoPane := prev >= gitlabTwoPaneBreakpoint
	nextTwoPane := w >= gitlabTwoPaneBreakpoint
	if prev == 0 || prevTwoPane != nextTwoPane {
		invalidateSafe(svc)
	}
}

func (p *Page) stopGitLabPollTimer() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.gitlab.pollTimer != nil {
		p.gitlab.pollTimer.Stop()
		p.gitlab.pollTimer = nil
	}
	p.mu.Unlock()
}

// gitlabActiveSessionTarget resolves the active chat session's workspace, connection_id,
// agent_id, session_id, and session_key so GitLab CI queries & watch notifications bind
// cleanly to the current conversation 1:1 with GitLabCIViewer.tsx.
func (p *Page) gitlabActiveSessionTarget() (workspace, connectionID, agentID, sessionID, sessionKey string) {
	if p == nil || p.store == nil {
		return "", "", "", "", ""
	}
	p.store.Read(func(st *state.State) {
		sessionKey = strings.TrimSpace(st.ActiveSessionKey)
		if sessionKey != "" {
			if sess, ok := st.Sessions[sessionKey]; ok {
				workspace = strings.TrimSpace(sess.Workspace)
				connectionID = strings.TrimSpace(sess.ConnectionID)
				agentID = strings.TrimSpace(sess.AgentID)
				sessionID = strings.TrimSpace(sess.ID)
			}
		}
		if workspace == "" {
			workspace = strings.TrimSpace(st.Sidecar.GitStatus.Workspace)
		}
	})
	return workspace, connectionID, agentID, sessionID, sessionKey
}

func (p *Page) gitlabQueryParams(instanceID, projectPath, ref string) api.GitLabQueryParams {
	ws, connID, _, sessID, _ := p.gitlabActiveSessionTarget()
	p.mu.RLock()
	pinned := p.gitlab.instancePinned
	p.mu.RUnlock()
	// When querying from an active workspace without a manual instance override, omit
	// InstanceID so the backend matches the exact GitLab host configured in .git/config.
	effectiveInst := strings.TrimSpace(instanceID)
	if ws != "" && !pinned && strings.TrimSpace(projectPath) == "" {
		effectiveInst = ""
	}
	return api.GitLabQueryParams{
		Workspace:    ws,
		ConnectionID: connID,
		SessionID:    sessID,
		InstanceID:   effectiveInst,
		ProjectPath:  projectPath,
		Ref:          ref,
		Limit:        20,
	}
}

func isActiveGitLabStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "pending", "created", "preparing", "waiting_for_resource", "scheduled":
		return true
	default:
		return false
	}
}

func findJobInDetail(detail *api.GitLabPipelineDetailResponse, jobID int64) *api.GitLabJobSummary {
	if detail == nil || jobID <= 0 {
		return nil
	}
	for i := range detail.Jobs {
		if detail.Jobs[i].ID == jobID {
			j := detail.Jobs[i]
			return &j
		}
	}
	for _, stg := range detail.Stages {
		for i := range stg.Jobs {
			if stg.Jobs[i].ID == jobID {
				j := stg.Jobs[i]
				return &j
			}
		}
	}
	return nil
}

func findActiveGitLabWatch(watches []api.GitLabPipelineWatch, pipelineID int64) *api.GitLabPipelineWatch {
	if pipelineID <= 0 {
		return nil
	}
	for i := range watches {
		if watches[i].PipelineID == pipelineID && watches[i].State == "watching" {
			w := watches[i]
			return &w
		}
	}
	return nil
}

func findRecentGitLabWatch(recent []api.GitLabPipelineWatch, pipelineID int64) *api.GitLabPipelineWatch {
	if pipelineID <= 0 {
		return nil
	}
	for i := range recent {
		if recent[i].PipelineID == pipelineID {
			w := recent[i]
			return &w
		}
	}
	return nil
}

func (p *Page) loadGitLab(svc ui.Services) {
	p.loadGitLabInternal(svc, false)
}

func (p *Page) loadGitLabInternal(svc ui.Services, silent bool) {
	if p.client == nil {
		return
	}
	ws, connID, agentID, sessID, _ := p.gitlabActiveSessionTarget()
	wsKey := sessID + "|" + ws + "|" + connID

	p.mu.Lock()
	selInst := p.gitlab.selectedInstanceID
	pinned := p.gitlab.instancePinned
	p.gitlab.activeWorkspaceKey = wsKey
	if silent {
		if p.gitlab.pollInFlight {
			p.mu.Unlock()
			return
		}
		p.gitlab.pollInFlight = true
	} else {
		p.gitlab.loading = true
		p.gitlab.err = ""
	}
	projPath := strings.TrimSpace(p.gitlab.projectPathBuf)
	ref := strings.TrimSpace(p.gitlab.refBuf)
	p.mu.Unlock()
	if !silent {
		invalidateSafe(svc)
	}

	go func(instID string, instPinned bool, pp, rf, workspace, connectionID, agID, sessionID string, isSilent bool) {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		insts, err := p.client.ListGitLabInstances(ctx)
		if err != nil && !isSilent {
			errs = append(errs, "实例: "+err.Error())
		}

		// Only pick a default instance fallback when there is NO workspace to auto-detect
		// or the user explicitly entered a project_path without selecting an instance.
		queryInstID := instID
		if workspace != "" && !instPinned && pp == "" {
			queryInstID = ""
		} else if queryInstID == "" && len(insts) > 0 {
			queryInstID = insts[0].ID
			for _, in := range insts {
				if in.IsDefault {
					queryInstID = in.ID
					break
				}
			}
		}

		params := api.GitLabQueryParams{
			Workspace:    workspace,
			ConnectionID: connectionID,
			SessionID:    sessionID,
			InstanceID:   queryInstID,
			ProjectPath:  pp,
			Ref:          rf,
			Limit:        20,
		}
		pips, err := p.client.ListGitLabPipelines(ctx, params)
		if err != nil && !isSilent {
			errs = append(errs, "流水线: "+err.Error())
		}

		resolvedInstID := queryInstID
		if pips.Instance != nil && strings.TrimSpace(pips.Instance.ID) != "" {
			resolvedInstID = strings.TrimSpace(pips.Instance.ID)
		} else if resolvedInstID == "" && len(insts) > 0 {
			resolvedInstID = insts[0].ID
			for _, in := range insts {
				if in.IsDefault {
					resolvedInstID = in.ID
					break
				}
			}
		}

		p.mu.RLock()
		selPipID := p.gitlab.selectedPipelineID
		selJobID := p.gitlab.selectedJobID
		logOpen := p.gitlab.logOpen
		tailLines := p.gitlab.tailLines
		p.mu.RUnlock()
		if tailLines <= 0 {
			tailLines = 200
		}

		validSel := false
		for _, pl := range pips.Pipelines {
			if pl.ID == selPipID && selPipID > 0 {
				validSel = true
				break
			}
		}
		if !validSel {
			selPipID = 0
			if pips.LatestPipeline != nil && pips.LatestPipeline.ID > 0 {
				selPipID = pips.LatestPipeline.ID
			} else if len(pips.Pipelines) > 0 {
				selPipID = pips.Pipelines[0].ID
			}
		}

		var det *api.GitLabPipelineDetailResponse
		detParams := params
		if detParams.InstanceID == "" && resolvedInstID != "" {
			detParams.InstanceID = resolvedInstID
		}
		if selPipID > 0 {
			if d, dErr := p.client.GetGitLabPipelineDetail(ctx, selPipID, detParams); dErr == nil {
				det = &d
			}
		}

		// Best-effort watch list fetch (silent if backend/mock doesn't implement /watch).
		var watchResp *api.GitLabWatchListResponse
		if pips.Matched {
			if wr, wErr := p.client.ListGitLabWatches(ctx, api.GitLabWatchFilterParams{
				Workspace:        workspace,
				ConnectionID:     connectionID,
				SessionID:        sessionID,
				AgentID:          agID,
				IncludeCompleted: true,
			}); wErr == nil {
				watchResp = &wr
			}
		}

		// If silent polling and an active job log is open, refresh trace smoothly.
		var refreshedTrace *api.GitLabJobTraceResponse
		if isSilent && logOpen && selJobID > 0 && det != nil {
			if j := findJobInDetail(det, selJobID); j != nil && !j.IsBridge && isActiveGitLabStatus(j.Status) {
				if tr, tErr := p.client.GetGitLabJobTrace(ctx, j.ID, tailLines, detParams); tErr == nil {
					refreshedTrace = &tr
				}
			}
		}

		now := time.Now()
		p.mu.Lock()
		if isSilent {
			p.gitlab.pollInFlight = false
			p.gitlab.lastPollAt = now
		} else {
			p.gitlab.loading = false
			p.gitlab.lastLoadedAt = now
			p.gitlab.lastPollAt = now
		}
		p.gitlab.loaded = true
		if insts != nil {
			p.gitlab.instances = insts
		}
		if resolvedInstID != "" {
			p.gitlab.selectedInstanceID = resolvedInstID
		}
		if err == nil || !isSilent {
			p.gitlab.pipelinesResp = pips
		}
		p.gitlab.selectedPipelineID = selPipID
		if det != nil {
			p.gitlab.detail = det
			p.gitlab.detailErr = ""
			if selJobID > 0 {
				if j := findJobInDetail(det, selJobID); j != nil {
					p.gitlab.selectedJob = j
				} else if !validSel {
					p.gitlab.selectedJobID = 0
					p.gitlab.selectedJob = nil
					p.gitlab.trace = nil
					p.gitlab.logOpen = false
				}
			}
		} else if !isSilent {
			p.gitlab.detail = nil
			p.gitlab.selectedJobID = 0
			p.gitlab.selectedJob = nil
			p.gitlab.trace = nil
			p.gitlab.logOpen = false
		}
		if watchResp != nil {
			p.gitlab.watches = watchResp.Items
			p.gitlab.recentWatches = watchResp.Recent
		}
		if refreshedTrace != nil {
			p.gitlab.trace = refreshedTrace
			p.gitlab.traceErr = ""
		}
		if !isSilent {
			p.gitlab.err = strings.Join(errs, " | ")
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}(selInst, pinned, projPath, ref, ws, connID, agentID, sessID, silent)
}

func (p *Page) loadGitLabPipelineDetail(pipelineID int64, params api.GitLabQueryParams, svc ui.Services) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.selectedPipelineID = pipelineID
	p.gitlab.detailLoading = true
	p.gitlab.detailErr = ""
	p.gitlab.selectedJobID = 0
	p.gitlab.selectedJob = nil
	p.gitlab.trace = nil
	p.gitlab.traceErr = ""
	p.gitlab.logOpen = false
	p.gitlab.traceExpanded = false
	p.gitlab.commitMsgExpanded = false
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		det, err := p.client.GetGitLabPipelineDetail(ctx, pipelineID, params)
		p.mu.Lock()
		p.gitlab.detailLoading = false
		if err != nil {
			p.gitlab.detailErr = "加载流水线详情失败: " + err.Error()
		} else {
			p.gitlab.detail = &det
			p.gitlab.detailErr = ""
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) fetchGitLabJobTrace(jobID int64, tailLines int, params api.GitLabQueryParams, svc ui.Services) {
	if p.client == nil || jobID <= 0 {
		return
	}
	if tailLines <= 0 {
		tailLines = 200
	}
	p.mu.Lock()
	p.gitlab.selectedJobID = jobID
	if j := findJobInDetail(p.gitlab.detail, jobID); j != nil {
		p.gitlab.selectedJob = j
	}
	p.gitlab.tailLines = tailLines
	p.gitlab.logOpen = true
	p.gitlab.traceLoading = true
	p.gitlab.traceErr = ""
	p.gitlab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func(tail int) {
		ctx, cancel := opsCtx()
		defer cancel()
		tr, err := p.client.GetGitLabJobTrace(ctx, jobID, tail, params)
		p.mu.Lock()
		p.gitlab.traceLoading = false
		if err != nil {
			p.gitlab.traceErr = "拉取 Job 日志失败: " + err.Error()
		} else {
			p.gitlab.trace = &tr
			p.gitlab.traceErr = ""
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}(tailLines)
}

func (p *Page) openGitLabJobLog(job api.GitLabJobSummary, tailLines int, params api.GitLabQueryParams, svc ui.Services) {
	if job.IsBridge || job.ID <= 0 {
		return
	}
	p.mu.Lock()
	jCopy := job
	p.gitlab.selectedJob = &jCopy
	p.gitlab.logOpen = true
	p.mu.Unlock()
	p.fetchGitLabJobTrace(job.ID, tailLines, params, svc)
}

func (p *Page) retryGitLabPipeline(pipelineID int64, params api.GitLabQueryParams, svc ui.Services) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.busy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		_, err := p.client.RetryGitLabPipeline(ctx, pipelineID, params)
		p.mu.Lock()
		p.gitlab.busy = false
		if err != nil {
			p.gitlab.err = "重试流水线失败: " + err.Error()
		} else {
			p.gitlab.status = fmt.Sprintf("已重新触发流水线 #%d", pipelineID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast(fmt.Sprintf("已重新触发流水线 #%d", pipelineID), state.ToastSuccess)
			p.loadGitLabInternal(svc, true)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) cancelGitLabPipeline(pipelineID int64, params api.GitLabQueryParams, svc ui.Services) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.busy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		_, err := p.client.CancelGitLabPipeline(ctx, pipelineID, params)
		p.mu.Lock()
		p.gitlab.busy = false
		if err != nil {
			p.gitlab.err = "取消流水线失败: " + err.Error()
		} else {
			p.gitlab.status = fmt.Sprintf("已取消流水线 #%d", pipelineID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast(fmt.Sprintf("已取消流水线 #%d", pipelineID), state.ToastInfo)
			p.loadGitLabInternal(svc, true)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) retryGitLabJob(jobID int64, jobName string, params api.GitLabQueryParams, svc ui.Services) {
	if p.client == nil || jobID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.busy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		_, err := p.client.RetryGitLabJob(ctx, jobID, params)
		p.mu.Lock()
		p.gitlab.busy = false
		if err != nil {
			p.gitlab.err = "重试 Job 失败: " + err.Error()
		} else {
			label := nonEmpty(jobName, fmt.Sprintf("#%d", jobID))
			p.gitlab.status = fmt.Sprintf("已重试作业「%s」", label)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast(fmt.Sprintf("已重试作业「%s」", nonEmpty(jobName, fmt.Sprintf("#%d", jobID))), state.ToastSuccess)
			p.loadGitLabInternal(svc, true)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) playGitLabJob(job api.GitLabJobSummary, tailLines int, params api.GitLabQueryParams, svc ui.Services) {
	if p.client == nil || job.ID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.busy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		played, err := p.client.PlayGitLabJob(ctx, job.ID, params)
		p.mu.Lock()
		p.gitlab.busy = false
		if err != nil {
			p.gitlab.err = "触发手动作业失败: " + err.Error()
		} else {
			p.gitlab.status = fmt.Sprintf("已触发手动作业「%s」", nonEmpty(job.Name, fmt.Sprintf("#%d", job.ID)))
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast(fmt.Sprintf("已触发手动作业「%s」", nonEmpty(job.Name, fmt.Sprintf("#%d", job.ID))), state.ToastSuccess)
			target := job
			if played.ID > 0 {
				target = played
			}
			p.openGitLabJobLog(target, tailLines, params, svc)
			p.loadGitLabInternal(svc, true)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) startGitLabWatch(pipelineID int64, params api.GitLabQueryParams, svc ui.Services) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	ws, connID, agentID, sessID, sessKey := p.gitlabActiveSessionTarget()
	p.mu.Lock()
	p.gitlab.watchBusy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		req := api.StartGitLabWatchRequest{
			Workspace:           ws,
			ConnectionID:        connID,
			InstanceID:          params.InstanceID,
			Project:             params.ProjectPath,
			Ref:                 params.Ref,
			PipelineID:          pipelineID,
			AgentID:             agentID,
			SessionID:           sessID,
			SessionKey:          sessKey,
			NotifyOnSuccess:     true,
			AutoFetchFailedLogs: true,
		}
		res, err := p.client.StartGitLabWatch(ctx, req)
		var watchList *api.GitLabWatchListResponse
		if err == nil {
			if wl, wErr := p.client.ListGitLabWatches(ctx, api.GitLabWatchFilterParams{
				Workspace:        ws,
				ConnectionID:     connID,
				SessionID:        sessID,
				AgentID:          agentID,
				IncludeCompleted: true,
			}); wErr == nil {
				watchList = &wl
			}
		}

		p.mu.Lock()
		p.gitlab.watchBusy = false
		if err != nil {
			p.gitlab.err = "开启流水线监控失败: " + err.Error()
		} else {
			if watchList != nil {
				p.gitlab.watches = watchList.Items
				p.gitlab.recentWatches = watchList.Recent
			} else if res.Watch.ID != "" {
				if res.Watch.State == "watching" {
					p.gitlab.watches = upsertGitLabWatch(p.gitlab.watches, res.Watch)
				} else {
					p.gitlab.recentWatches = upsertGitLabWatch(p.gitlab.recentWatches, res.Watch)
				}
			}
			if res.Watch.State == "completed" {
				p.gitlab.status = fmt.Sprintf("流水线 #%d 已结束", pipelineID)
			} else if res.Reused {
				p.gitlab.status = fmt.Sprintf("流水线 #%d 已在监控中，完成后将通知本会话", pipelineID)
			} else {
				p.gitlab.status = fmt.Sprintf("已开启流水线 #%d 监控：完成后通知本会话，失败自动拉日志", pipelineID)
			}
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) cancelGitLabWatch(watchID string, pipelineID int64, svc ui.Services) {
	if p.client == nil || strings.TrimSpace(watchID) == "" {
		return
	}
	ws, connID, agentID, sessID, _ := p.gitlabActiveSessionTarget()
	p.mu.Lock()
	p.gitlab.watchBusy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		canceledWatch, err := p.client.CancelGitLabWatch(ctx, watchID)
		var watchList *api.GitLabWatchListResponse
		if err == nil {
			if wl, wErr := p.client.ListGitLabWatches(ctx, api.GitLabWatchFilterParams{
				Workspace:        ws,
				ConnectionID:     connID,
				SessionID:        sessID,
				AgentID:          agentID,
				IncludeCompleted: true,
			}); wErr == nil {
				watchList = &wl
			}
		}
		p.mu.Lock()
		p.gitlab.watchBusy = false
		if err != nil {
			p.gitlab.err = "取消监控失败: " + err.Error()
		} else {
			if watchList != nil {
				p.gitlab.watches = watchList.Items
				p.gitlab.recentWatches = watchList.Recent
			} else {
				p.gitlab.watches = removeGitLabWatch(p.gitlab.watches, watchID)
				if canceledWatch.ID != "" {
					p.gitlab.recentWatches = upsertGitLabWatch(p.gitlab.recentWatches, canceledWatch)
				}
			}
			p.gitlab.status = fmt.Sprintf("已取消流水线 #%d 的完成通知监控", pipelineID)
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func upsertGitLabWatch(list []api.GitLabPipelineWatch, item api.GitLabPipelineWatch) []api.GitLabPipelineWatch {
	out := make([]api.GitLabPipelineWatch, 0, len(list)+1)
	replaced := false
	for _, existing := range list {
		if existing.ID == item.ID {
			out = append(out, item)
			replaced = true
		} else {
			out = append(out, existing)
		}
	}
	if !replaced {
		out = append([]api.GitLabPipelineWatch{item}, out...)
	}
	return out
}

func removeGitLabWatch(list []api.GitLabPipelineWatch, watchID string) []api.GitLabPipelineWatch {
	out := make([]api.GitLabPipelineWatch, 0, len(list))
	for _, existing := range list {
		if existing.ID != watchID {
			out = append(out, existing)
		}
	}
	return out
}

func (p *Page) quoteGitLabLogToComposer(repoPath, workspace string, pip *api.GitLabPipelineSummary, job *api.GitLabJobSummary, snippet string) {
	cleaned := strings.TrimSpace(snippet)
	if cleaned == "" || p.store == nil {
		return
	}
	const maxLen = 4000
	runes := []rune(cleaned)
	truncated := len(runes) > maxLen
	bodyText := cleaned
	if truncated {
		bodyText = string(runes[:maxLen])
	}
	repoLabel := nonEmpty(repoPath, workspace, "GitLab CI")
	var parts []string
	parts = append(parts, "[GitLab CI 日志片段]", repoLabel)
	if pip != nil {
		parts = append(parts, fmt.Sprintf("Pipeline #%d (%s @ %s)", pip.ID, nonEmpty(pip.Ref, "-"), nonEmpty(pip.ShortSHA, shortSHA(pip.SHA))))
	}
	if job != nil {
		_, _, _, jLabel := gitlabStatusVisual(theme.For(false), job.Status)
		parts = append(parts, fmt.Sprintf("作业 `%s` (#%d, %s)", job.Name, job.ID, jLabel))
	}
	header := strings.Join(parts, " · ")
	suffix := ""
	if truncated && job != nil {
		suffix = fmt.Sprintf("\n…（已截断，完整日志可通过 `aoa ext call gitlab-ci-viewer log --param job_id=%d` 查看）", job.ID)
	}
	quoted := fmt.Sprintf("%s\n```log\n%s%s\n```\n", header, bodyText, suffix)
	p.store.Update(func(st *state.State) {
		if strings.TrimSpace(st.Composer.Input) == "" {
			st.Composer.Input = quoted
		} else {
			st.Composer.Input = strings.TrimRight(st.Composer.Input, "\n") + "\n\n" + quoted
		}
	})
	jobLabel := "CI"
	if job != nil && strings.TrimSpace(job.Name) != "" {
		jobLabel = job.Name
	}
	p.pushToast(fmt.Sprintf("已将作业「%s」日志发送到对话框", jobLabel), state.ToastInfo)
}

func (p *Page) openGitLabURL(title, targetURL string, svc ui.Services) {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return
	}
	if p.cb.OnOpenWebViewer != nil {
		p.openWebViewer(title, targetURL)
		return
	}
	_ = bridge.OpenExternal(targetURL, svc)
}

func (p *Page) maybeScheduleGitLabPoll(active bool, svc ui.Services) {
	if p.client == nil || !active {
		p.stopGitLabPollTimer()
		return
	}
	now := time.Now()
	p.mu.Lock()
	if !p.gitlab.loaded || p.gitlab.loading || p.gitlab.pollInFlight {
		p.mu.Unlock()
		return
	}
	elapsed := now.Sub(p.gitlab.lastPollAt)
	if !p.gitlab.lastPollAt.IsZero() && elapsed >= gitlabPollInterval {
		p.mu.Unlock()
		p.loadGitLabInternal(svc, true)
		return
	}
	if p.gitlab.pollTimer == nil {
		wait := gitlabPollInterval - elapsed
		if wait < time.Second {
			wait = gitlabPollInterval
		}
		p.gitlab.pollTimer = time.AfterFunc(wait, func() {
			p.mu.Lock()
			p.gitlab.pollTimer = nil
			p.mu.Unlock()
			invalidateSafe(svc)
		})
	}
	p.mu.Unlock()
}

func (p *Page) effectiveGitLabWidth(c *ui.Context) float32 {
	if p.gitlab.panelWidth > 0 {
		return p.gitlab.panelWidth
	}
	if p.compactMode && p.store != nil {
		var sw float32
		p.store.Read(func(st *state.State) {
			if st.Sidecar.Open && st.Sidecar.Width > 0 {
				sw = st.Sidecar.Width
			}
		})
		if sw > 0 {
			return sw
		}
	}
	if c != nil {
		if w, _ := c.Size(); w > 0 {
			return w
		}
	}
	return 820
}

func (p *Page) renderGitLab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	ws, connID, _, sessID, _ := p.gitlabActiveSessionTarget()
	curWSKey := sessID + "|" + ws + "|" + connID

	p.mu.Lock()
	wsChanged := p.gitlab.loaded && p.gitlab.activeWorkspaceKey != curWSKey && !p.gitlab.loading
	if wsChanged {
		p.gitlab.activeWorkspaceKey = curWSKey
		p.gitlab.instancePinned = false
		p.gitlab.selectedInstanceID = ""
		p.gitlab.selectedPipelineID = 0
		p.gitlab.detail = nil
		p.gitlab.detailErr = ""
		p.gitlab.selectedJobID = 0
		p.gitlab.selectedJob = nil
		p.gitlab.trace = nil
		p.gitlab.traceErr = ""
		p.gitlab.logOpen = false
		p.gitlab.traceExpanded = false
		p.gitlab.commitMsgExpanded = false
		p.gitlab.watches = nil
		p.gitlab.recentWatches = nil
		p.gitlab.projectPathBuf = ""
		p.gitlab.refBuf = ""
	}
	loaded := p.gitlab.loaded
	loading := p.gitlab.loading
	detailLoading := p.gitlab.detailLoading
	traceLoading := p.gitlab.traceLoading
	busy := p.gitlab.busy
	watchBusy := p.gitlab.watchBusy
	errMsg := p.gitlab.err
	detailErr := p.gitlab.detailErr
	traceErr := p.gitlab.traceErr
	instances := append([]api.GitLabInstance(nil), p.gitlab.instances...)
	selInstID := p.gitlab.selectedInstanceID
	pipsResp := p.gitlab.pipelinesResp
	selPipID := p.gitlab.selectedPipelineID
	detail := p.gitlab.detail
	selJobID := p.gitlab.selectedJobID
	selJob := p.gitlab.selectedJob
	trace := p.gitlab.trace
	watches := append([]api.GitLabPipelineWatch(nil), p.gitlab.watches...)
	recentWatches := append([]api.GitLabPipelineWatch(nil), p.gitlab.recentWatches...)
	tailLines := p.gitlab.tailLines
	if tailLines <= 0 {
		tailLines = 200
	}
	logOpen := p.gitlab.logOpen
	logExpanded := p.gitlab.traceExpanded
	scopeOpen := p.gitlab.scopeOpen
	commitExpanded := p.gitlab.commitMsgExpanded
	p.mu.Unlock()

	if wsChanged && p.client != nil {
		p.loadGitLab(svc)
	}

	curParams := p.gitlabQueryParams(selInstID, strings.TrimSpace(p.gitlab.projectPathBuf), strings.TrimSpace(p.gitlab.refBuf))
	panelW := p.effectiveGitLabWidth(c)
	twoPane := panelW >= gitlabTwoPaneBreakpoint

	// Resolve effective active pipeline by merging detail + list summary (1:1 GitLabCIViewer.tsx:455-465).
	var listMatch *api.GitLabPipelineSummary
	for i := range pipsResp.Pipelines {
		if pipsResp.Pipelines[i].ID == selPipID {
			cp := pipsResp.Pipelines[i]
			listMatch = &cp
			break
		}
	}
	var activePip *api.GitLabPipelineSummary
	if detail != nil && detail.Pipeline.ID > 0 {
		merged := detail.Pipeline
		if listMatch != nil {
			if merged.CommitTitle == "" {
				merged.CommitTitle = listMatch.CommitTitle
			}
			if merged.CommitMessage == "" {
				merged.CommitMessage = listMatch.CommitMessage
			}
			if merged.AuthorName == "" {
				merged.AuthorName = listMatch.AuthorName
			}
			if merged.ShortSHA == "" {
				merged.ShortSHA = listMatch.ShortSHA
			}
			if merged.SHA == "" {
				merged.SHA = listMatch.SHA
			}
			if merged.Ref == "" {
				merged.Ref = listMatch.Ref
			}
			if merged.Source == "" {
				merged.Source = listMatch.Source
			}
			if merged.CreatedAt == "" {
				merged.CreatedAt = listMatch.CreatedAt
			}
			if merged.WebURL == "" {
				merged.WebURL = listMatch.WebURL
			}
			if !merged.MatchesHead && listMatch.MatchesHead {
				merged.MatchesHead = true
			}
			if merged.Duration <= 0 && listMatch.Duration > 0 {
				merged.Duration = listMatch.Duration
			}
		}
		activePip = &merged
	} else if listMatch != nil {
		activePip = listMatch
	}

	// Resolve selected job from detail when only jobID is known.
	if selJob == nil && selJobID > 0 && detail != nil {
		selJob = findJobInDetail(detail, selJobID)
	}
	if selJob == nil && trace != nil && trace.JobID > 0 && detail != nil {
		selJob = findJobInDetail(detail, trace.JobID)
	}
	if trace != nil && !logOpen && selJob != nil {
		logOpen = true
	}

	// Live background polling while selected pipeline is running/pending.
	p.maybeScheduleGitLabPoll(activePip != nil && isActiveGitLabStatus(activePip.Status), svc)

	// Resolve header repo & instance metadata.
	repo := pipsResp.Repo
	if repo == nil && detail != nil {
		repo = detail.Repo
	}
	inst := pipsResp.Instance
	if inst == nil && detail != nil {
		inst = detail.Instance
	}
	if inst == nil && len(instances) > 0 {
		for i := range instances {
			if instances[i].ID == selInstID {
				cp := instances[i]
				inst = &cp
				break
			}
		}
		if inst == nil {
			cp := instances[0]
			inst = &cp
		}
	}

	repoTitle := "GitLab CI 流水线"
	if repo != nil && strings.TrimSpace(repo.ProjectPath) != "" {
		repoTitle = strings.TrimSpace(repo.ProjectPath)
	}
	instName := ""
	if inst != nil {
		instName = nonEmpty(inst.Name, inst.Host)
	}
	branchLabel := ""
	if repo != nil && strings.TrimSpace(repo.Branch) != "" {
		branchLabel = strings.TrimSpace(repo.Branch)
	} else if activePip != nil && strings.TrimSpace(activePip.Ref) != "" {
		branchLabel = strings.TrimSpace(activePip.Ref)
	}
	headLabel := ""
	if repo != nil && strings.TrimSpace(repo.HeadSHA) != "" {
		headLabel = "HEAD " + shortSHA(repo.HeadSHA)
	} else if activePip != nil && activePip.MatchesHead && nonEmpty(activePip.ShortSHA, shortSHA(activePip.SHA)) != "" {
		headLabel = "HEAD " + nonEmpty(activePip.ShortSHA, shortSHA(activePip.SHA))
	}

	// 1. Sleek Single-Row Repo Header (.gitlab-ci-header)
	ui.Row(c).
		Key("gl-repo-header").
		FillWidth().
		Padding(9, 14).
		Gap(10).
		AlignItems(ui.Center).
		Background(pal.CardBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// GitLab fox mark
			ui.Box(c).Size(22, 22).Center().Shrink(0).Children(func() {
				ui.Icon(c, gitlabFoxSVG).FontSize(18).TextColor(ui.Hex("#E24329"))
			})

			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, repoTitle).
					FontSize(13.5).
					FontWeight(650).
					TextColor(pal.Ink).
					SingleLine().
					Ellipsis("…")

				if instName != "" || branchLabel != "" || headLabel != "" {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
						if instName != "" {
							ui.Text(c, instName).FontSize(11).TextColor(pal.Muted).SingleLine()
						}
						if branchLabel != "" {
							ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
								opsIcon(c, "git-branch", 11, pal.Muted)
								ui.Text(c, branchLabel).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine()
							})
						}
						if headLabel != "" {
							ui.Text(c, headLabel).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine()
						}
					})
				}
			})

			// Right header utility icon buttons matching Screenshot 2: [↗] [↻] [⚙]
			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				if activePip != nil && strings.TrimSpace(activePip.WebURL) != "" {
					openBtn := gitlabIconButton(c, pal, "gl-hdr-open", theme.Icon("external-link"), "在 GitLab 打开", "在 GitLab 网页中打开", pal.Muted, false, false)
					if openBtn.Clicked() {
						p.openGitLabURL(fmt.Sprintf("GitLab Pipeline #%d", activePip.ID), activePip.WebURL, svc)
					}
				}
				if loading {
					ui.Box(c).Size(26, 26).Center().Shrink(0).Children(func() {
						theme.LiveSpinner(c, pal, 14)
					})
				} else {
					refBtn := gitlabIconButton(c, pal, "gl-hdr-refresh", theme.Icon("refresh"), "刷新", "刷新 GitLab CI 流水线", pal.Muted, false, false)
					if refBtn.Clicked() {
						p.loadGitLab(svc)
					}
				}
				cfgBtn := gitlabIconButton(c, pal, "gl-hdr-scope", theme.Icon("settings"), "筛选与实例", "切换 GitLab 实例 / 手动筛选项目与分支", condColor(scopeOpen, pal.Orange, pal.Muted), scopeOpen, false)
				if cfgBtn.Clicked() {
					p.mu.Lock()
					p.gitlab.scopeOpen = !p.gitlab.scopeOpen
					p.mu.Unlock()
				}
			})
		})

	// 2. Collapsible Instance & Manual Filter Strip (hidden by default for clean 1:1 header)
	if scopeOpen {
		ui.Column(c).
			Key("gl-scope-drawer").
			FillWidth().
			Padding(8, 14).
			Gap(7).
			Background(pal.WellBg).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.Border).
			Shrink(0).
			Children(func() {
				ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "实例:").FontSize(11).Bold().TextColor(pal.Muted).Shrink(0)
					if len(instances) == 0 {
						opsPill(c, pal, "未检测到实例", pal.CardBg, pal.Muted)
					} else {
						for _, in := range instances {
							in := in
							chip := opsChipButton(c, pal, "gl-inst-"+in.ID, nonEmpty(in.Name, in.Host, in.ID), in.ID == selInstID)
							if chip.Clicked() && in.ID != selInstID {
								p.mu.Lock()
								p.gitlab.selectedInstanceID = in.ID
								p.gitlab.instancePinned = true
								p.gitlab.selectedPipelineID = 0
								p.gitlab.detail = nil
								p.gitlab.selectedJobID = 0
								p.gitlab.selectedJob = nil
								p.gitlab.trace = nil
								p.gitlab.logOpen = false
								p.mu.Unlock()
								p.loadGitLab(svc)
							}
						}
					}
				})
				ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					pIn := opsTextInput(c, pal, "gl-project", &p.gitlab.projectPathBuf, "项目路径（如 group/project）").Grow(2).MinWidth(150)
					rIn := opsTextInput(c, pal, "gl-ref", &p.gitlab.refBuf, "分支 / Ref").Grow(1).MinWidth(110)
					qBtn := opsButton(c, pal, "gl-query-btn", "search", "查询流水线", true, loading)
					if qBtn.Clicked() || pIn.Submitted() || rIn.Submitted() {
						p.loadGitLab(svc)
					}
				})
			})
	}

	if strings.TrimSpace(errMsg) != "" {
		ui.Box(c).FillWidth().Padding(8, 14, 0, 14).Shrink(0).Children(func() {
			opsErrorBanner(c, pal, errMsg, func() { p.loadGitLab(svc) })
		})
	}

	// 3. Loading / Empty States (centered card matching .gitlab-ci-empty)
	if loading && !loaded && len(pipsResp.Pipelines) == 0 {
		ui.Column(c).Key("gl-loading-state").Grow(1).FillWidth().Center().Gap(8).Padding(24).Children(func() {
			theme.LiveSpinner(c, pal, 18)
			ui.Text(c, "正在检测 GitLab 仓库并加载流水线…").FontSize(12).TextColor(pal.Muted)
		})
		return
	}

	if len(pipsResp.Pipelines) == 0 {
		ui.Column(c).Key("gl-empty-state").Grow(1).FillWidth().Center().Padding(24).Children(func() {
			ui.Column(c).
				MaxWidth(440).
				WidthPercent(100).
				Radius(12).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Padding(22, 20).
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					ui.Icon(c, gitlabFoxSVG).FontSize(28).TextColor(ui.Hex("#E24329"))
					title := "暂无 CI 流水线记录"
					if loaded && !pipsResp.Matched {
						if pipsResp.Configured {
							title = "当前仓库尚未匹配到 GitLab 实例"
						} else {
							title = "尚未配置 GitLab 实例"
						}
					}
					ui.Text(c, title).FontSize(13.5).Bold().TextColor(pal.Ink)
					reason := nonEmpty(pipsResp.Reason, "当前会话未检测到关联的 GitLab 仓库，可点击右上角设置图标手动输入项目路径。")
					ui.Text(c, reason).FontSize(12).TextColor(pal.Muted).Wrap()
					if repo != nil && strings.TrimSpace(repo.RemoteURL) != "" {
						ui.Text(c, "检测到 Remote："+repo.RemoteURL).Font("monospace").FontSize(11).TextColor(pal.Subtle).Wrap()
					}
					ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(4, 0, 0, 0).Children(func() {
						refBtn := opsButton(c, pal, "gl-empty-refresh", "refresh", "重新检测", false, loading)
						if refBtn.Clicked() {
							p.loadGitLab(svc)
						}
						filterBtn := opsButton(c, pal, "gl-empty-filter", "settings", "手动指定项目", true, false)
						if filterBtn.Clicked() {
							p.mu.Lock()
							p.gitlab.scopeOpen = true
							p.mu.Unlock()
						}
					})
				})
		})
		return
	}

	// 4. Master-Detail Body Split (.gitlab-ci-body)
	// Wide/Standard (>= 580px): Side-by-side 2-pane split matching Screenshot 2!
	// Narrow (< 580px): Top bounded scrollable list (172px) + bottom full detail & log dock!
	listPaneW := float32(254)
	if panelW < 800 {
		listPaneW = 224
	}
	if panelW < 680 {
		listPaneW = 200
	}

	renderListPane := func() {
		pane := ui.Column(c).
			Key("gl-list-pane").
			Background(pal.CardBg).
			MinHeight(0).
			Shrink(0)
		if twoPane {
			pane.Width(listPaneW).
				FillHeight().
				BorderWidth(0, 1, 0, 0).
				BorderColor(pal.Border)
		} else {
			pane.FillWidth().
				Height(172).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border)
		}
		pane.Children(func() {
			ui.Scroll(c.Key("gl-list-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).
						WidthPercent(100).
						MinWidth(0).
						Padding(8).
						Gap(5).
						Children(func() {
							for _, pip := range pipsResp.Pipelines {
								pip := pip
								isSel := pip.ID == selPipID
								stDot, _, _, stLabel := gitlabStatusVisual(pal, pip.Status)
								isWatched := findActiveGitLabWatch(watches, pip.ID) != nil

								rowBg := ui.Transparent
								rowBorder := ui.Transparent
								if isSel {
									rowBg = pal.WellBg
									rowBorder = pal.BorderStrong
								}
								card := ui.Column(c).
									Key(fmt.Sprintf("gl-pip-%d", pip.ID)).
									WidthPercent(100).
									MinWidth(0).
									Radius(8).
									Background(rowBg).
									Border(1, rowBorder).
									Padding(8, 10).
									Gap(4).
									Cursor(ui.CursorPointer)
								if !isSel && card.Hovered() {
									card.Background(pal.WellBg.Alpha(0.65))
								}
								card.Children(func() {
									// Line 1: [dot #3437 bell?]  ...  [HEAD] [运行中]
									ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
											theme.StatusDot(c, stDot, 7.5)
											ui.Text(c, fmt.Sprintf("#%d", pip.ID)).
												Font("monospace").
												FontSize(12).
												FontWeight(650).
												TextColor(pal.Ink).
												SingleLine()
											if isWatched {
												ui.Icon(c, gitlabBellRingSVG).FontSize(11.5).TextColor(pal.Blue)
											}
										})
										ui.Row(c).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
											if pip.MatchesHead {
												ui.Box(c).
													Padding(1, 5).
													Radius(4).
													Background(pal.BlueSoft).
													Shrink(0).
													Children(func() {
														ui.Text(c, "HEAD").FontSize(10).FontWeight(650).TextColor(pal.Blue).SingleLine()
													})
											}
											ui.Text(c, stLabel).FontSize(11.5).FontWeight(550).TextColor(stDot).SingleLine()
										})
									})

									// Line 2: 2-line commit title
									if strings.TrimSpace(pip.CommitTitle) != "" {
										ui.Text(c, strings.TrimSpace(pip.CommitTitle)).
											FontSize(12).
											FontWeight(500).
											LineHeight(1.38).
											TextColor(pal.Ink).
											MaxLines(2).
											Ellipsis("…")
									}

									// Line 3: branch (left) + short SHA (right)
									shaText := nonEmpty(pip.ShortSHA, shortSHA(pip.SHA))
									if pip.Ref != "" || shaText != "" {
										ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
											ui.Text(c, pip.Ref).
												Font("monospace").
												FontSize(11).
												TextColor(pal.Muted).
												SingleLine().
												Ellipsis("…").
												Grow(1).
												MinWidth(0)
											if shaText != "" {
												ui.Text(c, shaText).
													Font("monospace").
													FontSize(11).
													TextColor(pal.Muted).
													SingleLine().
													Shrink(0)
											}
										})
									}

									// Line 4: author · relative time (left) + duration (right)
									var authorTime []string
									if strings.TrimSpace(pip.AuthorName) != "" {
										authorTime = append(authorTime, strings.TrimSpace(pip.AuthorName))
									}
									if rel := formatGitLabRelativeTime(nonEmpty(pip.CreatedAt, pip.UpdatedAt)); rel != "" {
										authorTime = append(authorTime, rel)
									}
									if len(authorTime) > 0 || pip.Duration > 0 {
										ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
											ui.Text(c, strings.Join(authorTime, " · ")).
												FontSize(11).
												TextColor(pal.Subtle).
												SingleLine().
												Ellipsis("…").
												Grow(1).
												MinWidth(0)
											if pip.Duration > 0 {
												ui.Text(c, formatGitLabDuration(pip.Duration)).
													Font("monospace").
													FontSize(11).
													TextColor(pal.Subtle).
													SingleLine().
													Shrink(0)
											}
										})
									}
								})
								if card.Clicked() && pip.ID != selPipID {
									p.loadGitLabPipelineDetail(pip.ID, curParams, svc)
								}
							}
						})
				})
		})
	}

	renderDetailPane := func() {
		ui.Column(c).
			Key("gl-detail-pane").
			Grow(1).
			MinWidth(0).
			FillHeight().
			MinHeight(0).
			Background(pal.CanvasBg).
			Clip().
			Children(func() {
				// Top scrollable summary + stages (hidden only when log dock is maximized)
				if !(logOpen && logExpanded && selJob != nil && !selJob.IsBridge) {
					ui.Scroll(c.Key("gl-detail-scroll")).
						Grow(1).
						FillWidth().
						MinHeight(0).
						Children(func() {
							ui.Column(c).
								WidthPercent(100).
								MinWidth(0).
								Padding(12, 14, 16, 14).
								Gap(12).
								Children(func() {
									if detailLoading && detail == nil {
										ui.Column(c).WidthPercent(100).Padding(32, 16).Center().Gap(8).Children(func() {
											theme.LiveSpinner(c, pal, 16)
											ui.Text(c, "正在加载阶段与作业详情…").FontSize(12).TextColor(pal.Muted)
										})
										return
									}
									if detailErr != "" && detail == nil {
										opsErrorBanner(c, pal, detailErr, func() {
											p.loadGitLabPipelineDetail(selPipID, curParams, svc)
										})
										return
									}
									if activePip == nil {
										opsEmptyState(c, pal, "git-branch", "请选择流水线查看 Stage 与 Job 详情", "点击左侧任意流水线加载阶段任务与作业日志")
										return
									}

									// 4a. Pipeline Summary Card (.gitlab-ci-summary-card)
									p.renderGitLabSummaryCard(c, pal, svc, activePip, watches, recentWatches, sessID, busy, watchBusy, commitExpanded, curParams)

									// 4b. Stages & Jobs Cards (.gitlab-ci-stages-grid)
									var stages []api.GitLabStageGroup
									if detail != nil {
										stages = detail.Stages
										if len(stages) == 0 && len(detail.Jobs) > 0 {
											stages = groupGitLabJobsByStage(detail.Jobs)
										}
									}
									if len(stages) == 0 {
										if detailLoading {
											ui.Column(c).WidthPercent(100).Padding(20).Center().Gap(6).Children(func() {
												theme.LiveSpinner(c, pal, 15)
												ui.Text(c, "正在加载作业阶段…").FontSize(11.5).TextColor(pal.Muted)
											})
										} else {
											opsEmptyState(c, pal, "tasks", "该流水线暂无 Job 信息", "")
										}
										return
									}

									p.renderGitLabStages(c, pal, svc, stages, selJobID, logOpen, busy, tailLines, curParams)
								})
						})
				}

				// 4c. Collapsible Bottom Job Log Dock (.gitlab-ci-log-dock)
				if activePip != nil && logOpen && selJob != nil && !selJob.IsBridge {
					p.renderGitLabLogDock(c, pal, svc, repoTitle, ws, activePip, selJob, trace, traceLoading, traceErr, tailLines, logExpanded, twoPane, curParams)
				}
			})
	}

	if twoPane {
		ui.Row(c).
			Key("gl-body-split").
			Grow(1).
			FillWidth().
			MinWidth(0).
			MinHeight(0).
			Clip().
			Children(func() {
				renderListPane()
				renderDetailPane()
			})
	} else {
		ui.Column(c).
			Key("gl-body-stacked").
			Grow(1).
			FillWidth().
			MinWidth(0).
			MinHeight(0).
			Clip().
			Children(func() {
				renderListPane()
				renderDetailPane()
			})
	}
}

func (p *Page) renderGitLabSummaryCard(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	activePip *api.GitLabPipelineSummary,
	watches []api.GitLabPipelineWatch,
	recentWatches []api.GitLabPipelineWatch,
	sessID string,
	busy bool,
	watchBusy bool,
	commitExpanded bool,
	curParams api.GitLabQueryParams,
) {
	stDot, _, _, stLabel := gitlabStatusVisual(pal, activePip.Status)
	isActive := isActiveGitLabStatus(activePip.Status)
	activeWatch := findActiveGitLabWatch(watches, activePip.ID)
	recentWatch := findRecentGitLabWatch(recentWatches, activePip.ID)
	commitBody := extractGitLabCommitBody(activePip.CommitMessage, activePip.CommitTitle)

	ui.Column(c).
		Key(fmt.Sprintf("gl-summary-%d", activePip.ID)).
		WidthPercent(100).
		MinWidth(0).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Padding(12, 14).
		Gap(8).
		Children(func() {
			// Header row: Pipeline ID + badges + commit on left, action buttons on right
			ui.Row(c).
				WidthPercent(100).
				MinWidth(0).
				Wrap().
				Gap(10).
				AlignItems(ui.Start).
				Justify(ui.SpaceBetween).
				Children(func() {
					// Left meta stack
					ui.Column(c).Grow(1).MinWidth(200).Gap(5).Children(func() {
						ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
							theme.StatusDot(c, stDot, 8)
							ui.Text(c, fmt.Sprintf("Pipeline #%d", activePip.ID)).
								Font("monospace").
								FontSize(13.5).
								FontWeight(650).
								TextColor(pal.Ink).
								SingleLine()
							ui.Box(c).Padding(1.5, 7).Radius(99).Background(pal.WellBg).Shrink(0).Children(func() {
								ui.Text(c, stLabel).FontSize(11).FontWeight(550).TextColor(pal.Muted).SingleLine()
							})
							if activePip.MatchesHead {
								ui.Box(c).Padding(1.5, 7).Radius(99).Background(pal.BlueSoft).Shrink(0).Children(func() {
									ui.Text(c, "当前 HEAD").FontSize(10.5).FontWeight(600).TextColor(pal.Blue).SingleLine()
								})
							}
							if strings.TrimSpace(activePip.Source) != "" {
								ui.Box(c).Padding(1, 7).Radius(99).Border(1, pal.Border).Shrink(0).Children(func() {
									ui.Text(c, activePip.Source).FontSize(10.5).TextColor(pal.Muted).SingleLine()
								})
							}
						})

						if strings.TrimSpace(activePip.CommitTitle) != "" {
							ui.Text(c, strings.TrimSpace(activePip.CommitTitle)).
								FontSize(13).
								FontWeight(550).
								LineHeight(1.45).
								TextColor(pal.Ink).
								Wrap()
						}

						if commitBody != "" {
							toggleLabel := "▸ 查看完整提交说明"
							if commitExpanded {
								toggleLabel = "▾ 收起完整提交说明"
							}
							tog := ui.Row(c).
								Key("gl-commit-body-toggle").
								Gap(4).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label(toggleLabel).
								Children(func() {
									ui.Text(c, toggleLabel).FontSize(11.5).TextColor(pal.Muted).SingleLine()
								})
							if tog.Clicked() {
								p.mu.Lock()
								p.gitlab.commitMsgExpanded = !p.gitlab.commitMsgExpanded
								p.mu.Unlock()
							}
							if commitExpanded {
								ui.Box(c).
									WidthPercent(100).
									Radius(6).
									Background(pal.WellBg).
									Border(1, pal.Border).
									Padding(8, 10).
									Children(func() {
										ui.Scroll(c.Key("gl-commit-body-scroll")).MaxHeight(150).WidthPercent(100).Children(func() {
											ui.Text(c, commitBody).Font("monospace").FontSize(11.5).LineHeight(1.5).TextColor(pal.Ink).Wrap()
										})
									})
							}
						}

						var metaParts []string
						if activePip.Ref != "" {
							metaParts = append(metaParts, activePip.Ref)
						}
						if sha := nonEmpty(activePip.ShortSHA, shortSHA(activePip.SHA)); sha != "" {
							metaParts = append(metaParts, sha)
						}
						if strings.TrimSpace(activePip.AuthorName) != "" {
							metaParts = append(metaParts, strings.TrimSpace(activePip.AuthorName))
						}
						if activePip.Duration > 0 {
							metaParts = append(metaParts, "耗时 "+formatGitLabDuration(activePip.Duration))
						}
						if rel := formatGitLabRelativeTime(nonEmpty(activePip.CreatedAt, activePip.UpdatedAt)); rel != "" {
							metaParts = append(metaParts, rel)
						}
						if len(metaParts) > 0 {
							ui.Text(c, strings.Join(metaParts, " · ")).
								Font("monospace").
								FontSize(11).
								TextColor(pal.Muted).
								Wrap()
						}
					})

					// Right actions: Watch + Cancel (when active) OR Retry Pipeline (when terminal)
					ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Shrink(0).Children(func() {
						if isActive {
							if activeWatch == nil {
								watchDisabled := strings.TrimSpace(sessID) == "" || watchBusy
								wBg := pal.BlueSoft
								wFg := pal.Blue
								wBorder := pal.Blue.Alpha(0.25)
								if watchDisabled {
									wBg = pal.WellBg
									wFg = pal.Subtle
									wBorder = pal.Border
								}
								wBtn := ui.Row(c).
									Key("gl-watch-start-btn").
									Height(29).
									Padding(0, 10).
									Gap(5).
									AlignItems(ui.Center).
									Radius(7).
									Background(wBg).
									Border(1, wBorder).
									Disabled(watchDisabled).
									Label("完成后通知会话 / 失败自动拉日志").
									Tooltip(condString(strings.TrimSpace(sessID) != "", "后台轮询直至结束：通过时唤醒本会话，失败时自动拉取失败作业尾部日志送入会话排查", "需在关联会话中打开 CI 面板以开启会话唤醒通知")).
									Shrink(0)
								if !watchDisabled {
									wBtn.Cursor(ui.CursorPointer)
									if wBtn.Hovered() {
										wBtn.Background(pal.Blue.Alpha(0.18)).Border(1, pal.Blue.Alpha(0.45))
									}
								}
								wBtn.Children(func() {
									ui.Icon(c, gitlabBellSVG).FontSize(13).TextColor(wFg)
									ui.Text(c, "完成后通知会话 / 失败自动拉日志").FontSize(11.5).FontWeight(600).TextColor(wFg).SingleLine()
								})
								if wBtn.Clicked() {
									p.startGitLabWatch(activePip.ID, curParams, svc)
								}
							}

							cancelBtn := ui.Row(c).
								Key("gl-pip-cancel").
								Height(29).
								Padding(0, 10).
								Gap(5).
								AlignItems(ui.Center).
								Radius(7).
								Background(pal.CardBg).
								Border(1, pal.Border).
								Disabled(busy).
								Label("取消流水线").
								Tooltip("取消运行中的流水线").
								Shrink(0)
							cancelFg := pal.Ink
							if busy {
								cancelFg = pal.Subtle
							} else {
								cancelBtn.Cursor(ui.CursorPointer)
								if cancelBtn.Hovered() {
									cancelBtn.Background(pal.RedSoft).Border(1, pal.Red.Alpha(0.45))
									cancelFg = pal.Red
								}
							}
							cancelBtn.Children(func() {
								ui.Icon(c, gitlabStopSVG).FontSize(12.5).TextColor(cancelFg)
								ui.Text(c, "取消").FontSize(12).FontWeight(550).TextColor(cancelFg).SingleLine()
							})
							if cancelBtn.Clicked() {
								p.cancelGitLabPipeline(activePip.ID, curParams, svc)
							}
						} else {
							retryBtn := opsButton(c, pal, "gl-pip-retry", "refresh", "重试流水线", false, busy)
							if retryBtn.Clicked() {
								p.retryGitLabPipeline(activePip.ID, curParams, svc)
							}
						}
					})
				})

			// Active watch status bar
			if isActive && activeWatch != nil {
				ui.Row(c).
					Key("gl-watch-active-bar").
					WidthPercent(100).
					Wrap().
					Padding(6, 10).
					Gap(8).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Radius(7).
					Background(pal.BlueSoft).
					Border(1, pal.Blue.Alpha(0.35)).
					Children(func() {
						ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
							ui.Icon(c, gitlabBellRingSVG).FontSize(13.5).TextColor(pal.Blue)
							ui.Text(c, "监控中 · 完成后通知会话").FontSize(11.5).FontWeight(600).TextColor(pal.Ink).SingleLine()
							if activeWatch.AutoFetchFailedLogs {
								opsPill(c, pal, "失败自动拉日志", pal.CardBg, pal.Blue)
							}
							if activeWatch.PollCount > 0 {
								ui.Text(c, fmt.Sprintf("已轮询 %d 次", activeWatch.PollCount)).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine()
							}
						})
						cancelWatchBtn := ui.Row(c).
							Key("gl-watch-cancel-btn").
							Height(24).
							Padding(0, 8).
							Gap(4).
							AlignItems(ui.Center).
							Radius(6).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Disabled(watchBusy).
							Cursor(ui.CursorPointer).
							Label("取消监控").
							Shrink(0)
						if cancelWatchBtn.Hovered() {
							cancelWatchBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
						}
						cancelWatchBtn.Children(func() {
							ui.Icon(c, gitlabBellOffSVG).FontSize(12).TextColor(pal.Muted)
							ui.Text(c, "取消监控").FontSize(11).FontWeight(550).TextColor(pal.Muted).SingleLine()
						})
						if cancelWatchBtn.Clicked() {
							p.cancelGitLabWatch(activeWatch.ID, activePip.ID, svc)
						}
					})
			}

			// Completed / recent watch notice bar
			if !isActive && recentWatch != nil {
				noticeText := "监控已完成（未触发会话通知）"
				noticeColor := pal.Muted
				switch {
				case strings.TrimSpace(recentWatch.NotifyError) != "":
					noticeText = "自动通知发送失败：" + strings.TrimSpace(recentWatch.NotifyError)
					noticeColor = pal.Red
				case recentWatch.State == "timed_out":
					noticeText = "监控已超时自动停止"
				case recentWatch.State == "canceled":
					noticeText = "已取消该流水线的完成通知监控"
				case recentWatch.Notified:
					if recentWatch.FailedJobCount > 0 {
						noticeText = fmt.Sprintf("已自动拉取 %d 个失败作业尾部日志并唤醒本会话", recentWatch.FailedJobCount)
					} else {
						noticeText = "流水线已结束并已自动通知本会话"
					}
				}
				ui.Row(c).
					Key("gl-watch-recent-bar").
					WidthPercent(100).
					Padding(6, 10).
					Gap(6).
					AlignItems(ui.Center).
					Radius(7).
					Background(pal.WellBg).
					Border(1, pal.Border).
					Children(func() {
						ui.Icon(c, gitlabBellSVG).FontSize(12.5).TextColor(noticeColor)
						ui.Text(c, noticeText).FontSize(11.5).TextColor(noticeColor).Wrap().Grow(1).MinWidth(0)
					})
			}
		})
}

func (p *Page) renderGitLabStages(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	stages []api.GitLabStageGroup,
	selJobID int64,
	logOpen bool,
	busy bool,
	tailLines int,
	curParams api.GitLabQueryParams,
) {
	ui.Column(c).WidthPercent(100).MinWidth(0).Gap(10).Children(func() {
		for si, stg := range stages {
			stg := stg
			stgDot, _, _, stgLabel := gitlabStatusVisual(pal, stg.Status)
			ui.Column(c).
				Key(fmt.Sprintf("gl-stage-%d-%s", si, stg.Name)).
				WidthPercent(100).
				MinWidth(0).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Clip().
				Children(func() {
					// Stage Header (.gitlab-ci-stage-header)
					ui.Row(c).
						FillWidth().
						Padding(8, 12).
						Gap(8).
						AlignItems(ui.Center).
						Background(pal.WellBg).
						BorderWidth(0, 0, 1, 0).
						BorderColor(pal.Border).
						Children(func() {
							theme.StatusDot(c, stgDot, 7.5)
							ui.Text(c, nonEmpty(stg.Name, "default")).
								FontSize(12).
								FontWeight(650).
								TextColor(pal.Ink).
								SingleLine().
								Ellipsis("…").
								Grow(1).
								MinWidth(0)
							ui.Text(c, fmt.Sprintf("%d 个作业 · %s", len(stg.Jobs), stgLabel)).
								FontSize(11.5).
								TextColor(pal.Muted).
								SingleLine().
								Shrink(0)
						})

					// Stage Job Rows (.gitlab-ci-job-row)
					for ji, job := range stg.Jobs {
						job := job
						isSel := logOpen && job.ID == selJobID
						jDot, _, _, jLabel := gitlabStatusVisual(pal, job.Status)
						jStatusLower := strings.ToLower(strings.TrimSpace(job.Status))

						rowBg := ui.Transparent
						if isSel {
							rowBg = pal.BlueSoft.Alpha(0.7)
						}
						borderBottom := float32(1)
						if ji == len(stg.Jobs)-1 {
							borderBottom = 0
						}

						row := ui.Row(c).
							Key(fmt.Sprintf("gl-job-%d", job.ID)).
							FillWidth().
							MinWidth(0).
							Background(rowBg).
							BorderWidth(0, 0, borderBottom, 0).
							BorderColor(pal.Border.Alpha(0.6)).
							AlignItems(ui.Center)
						if !isSel && row.Hovered() {
							row.Background(pal.WellBg.Alpha(0.75))
						}

						row.Children(func() {
							// 3px left accent stripe when selected (matching .gitlab-ci-job-row.is-selected)
							if isSel {
								ui.Box(c).Width(3).FillHeight().Background(pal.Blue).Shrink(0)
							}
							ui.Row(c).
								Grow(1).
								MinWidth(0).
								Padding(8, 12).
								Gap(8).
								AlignItems(ui.Center).
								Children(func() {
									// Clickable main area: dot + job name + tags + failure/runner subline
									mainEl := ui.Row(c).
										Key(fmt.Sprintf("gl-job-main-%d", job.ID)).
										Grow(1).
										MinWidth(0).
										Gap(8).
										AlignItems(ui.Center).
										Cursor(condCursor(!job.IsBridge, ui.CursorPointer, ui.CursorDefault))
									mainEl.Children(func() {
										theme.StatusDot(c, jDot, 7.5)
										ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
											ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
												ui.Text(c, nonEmpty(job.Name, fmt.Sprintf("job-%d", job.ID))).
													FontSize(12).
													FontWeight(600).
													TextColor(pal.Ink).
													SingleLine().
													Ellipsis("…").
													Shrink(1).
													MinWidth(0)
												if job.IsBridge {
													opsPill(c, pal, "下游触发", pal.VioletSoft, pal.Violet)
												}
												if job.AllowFailure && jStatusLower == "failed" {
													opsPill(c, pal, "允许失败", pal.AmberSoft, pal.Amber)
												}
											})
											if job.FailureReason != "" || job.RunnerName != "" {
												var subParts []string
												if job.FailureReason != "" {
													subParts = append(subParts, "失败原因: "+job.FailureReason)
												}
												if job.RunnerName != "" {
													subParts = append(subParts, "Runner: "+job.RunnerName)
												}
												ui.Text(c, strings.Join(subParts, " · ")).
													FontSize(11).
													TextColor(pal.Muted).
													SingleLine().
													Ellipsis("…")
											}
										})
									})
									if !job.IsBridge && mainEl.Clicked() {
										p.openGitLabJobLog(job, tailLines, curParams, svc)
									}

									// Right status + compact icon actions matching Screenshot 2
									ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
										durLabel := "--"
										if job.Duration > 0 {
											durLabel = formatGitLabDuration(job.Duration)
										}
										ui.Text(c, durLabel).
											Font("monospace").
											FontSize(11.5).
											TextColor(pal.Muted).
											SingleLine().
											Shrink(0)

										ui.Text(c, jLabel).
											FontSize(11.5).
											FontWeight(550).
											TextColor(jDot).
											SingleLine().
											Shrink(0)

										if !job.IsBridge {
											logBtn := gitlabIconButton(
												c, pal,
												fmt.Sprintf("gl-job-log-%d", job.ID),
												gitlabFileTextSVG,
												"查看日志",
												fmt.Sprintf("查看 %s 日志", job.Name),
												condColor(isSel, pal.SubmitInk, pal.Muted),
												isSel,
												false,
											)
											if logBtn.Clicked() {
												p.openGitLabJobLog(job, tailLines, curParams, svc)
											}
										}
										if !job.IsBridge && jStatusLower == "manual" {
											playBtn := gitlabIconButton(
												c, pal,
												fmt.Sprintf("gl-job-play-%d", job.ID),
												gitlabPlaySVG,
												"触发 "+job.Name,
												"手动触发此作业",
												pal.Blue,
												false,
												busy,
											)
											if playBtn.Clicked() {
												p.playGitLabJob(job, tailLines, curParams, svc)
											}
										}
										if !job.IsBridge && (jStatusLower == "failed" || jStatusLower == "canceled" || jStatusLower == "success") {
											retryBtn := gitlabIconButton(
												c, pal,
												fmt.Sprintf("gl-job-retry-%d", job.ID),
												theme.Icon("refresh"),
												"重试 Job",
												"重试此作业",
												pal.Muted,
												false,
												busy,
											)
											if retryBtn.Clicked() {
												p.retryGitLabJob(job.ID, job.Name, curParams, svc)
											}
										}
										if strings.TrimSpace(job.WebURL) != "" {
											extBtn := gitlabIconButton(
												c, pal,
												fmt.Sprintf("gl-job-ext-%d", job.ID),
												theme.Icon("external-link"),
												"在 GitLab 打开 "+job.Name,
												"在 GitLab 打开作业",
												pal.Muted,
												false,
												false,
											)
											if extBtn.Clicked() {
												p.openGitLabURL(fmt.Sprintf("GitLab Job %s", job.Name), job.WebURL, svc)
											}
										}
									})
								})
						})
					}
				})
		}
	})
}

func (p *Page) renderGitLabLogDock(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	repoPath string,
	workspace string,
	activePip *api.GitLabPipelineSummary,
	job *api.GitLabJobSummary,
	trace *api.GitLabJobTraceResponse,
	traceLoading bool,
	traceErr string,
	tailLines int,
	logExpanded bool,
	twoPane bool,
	curParams api.GitLabQueryParams,
) {
	jDot, _, _, _ := gitlabStatusVisual(pal, job.Status)
	dock := ui.Column(c).
		Key("gl-log-dock").
		FillWidth().
		MinWidth(0).
		MinHeight(0).
		Background(pal.CardBg).
		Clip()
	if logExpanded {
		dock.Grow(1)
	} else {
		dockH := float32(250)
		if !twoPane {
			dockH = 210
		}
		dock.Height(dockH).
			Shrink(0).
			BorderWidth(2, 0, 0, 0).
			BorderColor(pal.Border)
	}

	dock.Children(func() {
		// Log Dock Header (.gitlab-ci-log-header)
		ui.Row(c).
			Key("gl-log-header").
			FillWidth().
			Wrap().
			Padding(7, 12).
			Gap(6).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Background(pal.WellBg).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.Border).
			Shrink(0).
			Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(140).Children(func() {
					theme.StatusDot(c, jDot, 7.5)
					ui.Icon(c, gitlabFileTextSVG).FontSize(13).TextColor(pal.Muted)
					ui.Text(c, fmt.Sprintf("作业日志 · %s (#%d)", nonEmpty(job.Name, fmt.Sprintf("job-%d", job.ID)), job.ID)).
						FontSize(12).
						FontWeight(650).
						TextColor(pal.Ink).
						SingleLine().
						Ellipsis("…").
						Shrink(1).
						MinWidth(0)
					if trace != nil {
						lineMeta := fmt.Sprintf("共 %d 行", trace.TotalLines)
						if trace.Truncated {
							lineMeta = fmt.Sprintf("末 %d / 共 %d 行", trace.TailLines, trace.TotalLines)
						}
						ui.Text(c, lineMeta).FontSize(11).TextColor(pal.Muted).SingleLine().Shrink(0)
					}
				})

				ui.Row(c).Gap(5).Wrap().AlignItems(ui.Center).Shrink(0).Children(func() {
					hasTrace := trace != nil && strings.TrimSpace(trace.Trace) != ""
					quoteBtn := gitlabIconButton(
						c, pal,
						"gl-log-quote",
						gitlabQuoteSVG,
						"引用日志到对话框",
						"引用日志到对话框",
						condColor(hasTrace, pal.Blue, pal.Subtle),
						false,
						!hasTrace,
					)
					if quoteBtn.Clicked() && hasTrace {
						p.quoteGitLabLogToComposer(repoPath, workspace, activePip, job, trace.Trace)
					}

					opsSegmentedWell(c, pal, "gl-tail-well", func() {
						for _, n := range []int{100, 200, 500} {
							n := n
							seg := opsSegItem(c, pal, fmt.Sprintf("gl-tail-%d", n), fmt.Sprintf("%d行", n), tailLines == n)
							if seg.Clicked() && tailLines != n {
								p.fetchGitLabJobTrace(job.ID, n, curParams, svc)
							}
						}
					})

					if traceLoading {
						ui.Box(c).Size(24, 24).Center().Shrink(0).Children(func() {
							theme.LiveSpinner(c, pal, 12.5)
						})
					} else {
						refLogBtn := gitlabIconButton(c, pal, "gl-log-refresh", theme.Icon("refresh"), "刷新日志", "刷新作业日志", pal.Muted, false, false)
						if refLogBtn.Clicked() {
							p.fetchGitLabJobTrace(job.ID, tailLines, curParams, svc)
						}
					}

					copyBtn := gitlabIconButton(c, pal, "gl-log-copy", theme.Icon("copy"), "复制日志", "复制作业日志", condColor(hasTrace, pal.Muted, pal.Subtle), false, !hasTrace)
					if copyBtn.Clicked() && hasTrace {
						svc.WriteClipboard(trace.Trace)
						p.pushToast("已复制作业日志", state.ToastInfo)
					}

					expIcon := theme.Icon("maximize")
					expLabel := "最大化日志"
					if logExpanded {
						expIcon = gitlabMinimizeSVG
						expLabel = "还原分屏"
					}
					expBtn := gitlabIconButton(c, pal, "gl-log-expand", expIcon, expLabel, expLabel, pal.Muted, logExpanded, false)
					if expBtn.Clicked() {
						p.mu.Lock()
						p.gitlab.traceExpanded = !p.gitlab.traceExpanded
						p.mu.Unlock()
					}

					closeBtn := gitlabIconButton(c, pal, "gl-log-close", theme.Icon("x"), "关闭日志面板", "关闭日志面板", pal.Muted, false, false)
					if closeBtn.Clicked() {
						p.mu.Lock()
						p.gitlab.logOpen = false
						p.gitlab.traceExpanded = false
						p.mu.Unlock()
					}
				})
			})

		// Log Body (.gitlab-ci-log-body) — Dark monospace scrollable terminal
		ui.Column(c).
			Key("gl-trace-body").
			Grow(1).
			FillWidth().
			MinHeight(0).
			Background(pal.LCDBg).
			Clip().
			Children(func() {
				switch {
				case traceLoading && trace == nil:
					ui.Column(c).Grow(1).FillWidth().Center().Gap(6).Padding(16).Children(func() {
						theme.LiveSpinner(c, pal, 15)
						ui.Text(c, fmt.Sprintf("正在读取「%s」作业输出…", job.Name)).FontSize(11.5).TextColor(pal.LCDMuted)
					})
				case traceErr != "":
					ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Padding(16).Children(func() {
						ui.Text(c, traceErr).FontSize(12).TextColor(pal.Red).Wrap()
						retryBtn := opsButton(c, pal, "gl-trace-retry", "refresh", "重试加载日志", false, false)
						if retryBtn.Clicked() {
							p.fetchGitLabJobTrace(job.ID, tailLines, curParams, svc)
						}
					})
				default:
					traceText := "（暂无日志输出）"
					textColor := pal.LCDMuted
					if trace != nil && strings.TrimSpace(trace.Trace) != "" {
						traceText = trace.Trace
						textColor = pal.LCDInk
					}
					ui.Scroll(c.Key("gl-trace-scroll")).
						Grow(1).
						FillWidth().
						MinHeight(0).
						Children(func() {
							ui.Box(c).WidthPercent(100).Padding(10, 14).Children(func() {
								ui.Text(c, traceText).
									Font("monospace").
									FontSize(11.5).
									LineHeight(1.52).
									TextColor(textColor).
									Wrap()
							})
						})
				}
			})
	})
}

func gitlabIconButton(c *ui.Context, pal theme.Palette, key string, svg *ui.SVG, label, tooltip string, tint ui.Color, active, disabled bool) ui.Element {
	bg := ui.Transparent
	border := ui.Transparent
	fg := tint
	if active {
		bg = pal.Blue
		border = pal.Blue
		fg = pal.SubmitInk
	}
	if disabled {
		fg = pal.Subtle
	}
	btn := ui.ButtonBase(c).
		Key(key).
		Size(24, 24).
		Radius(6).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Background(bg).
		Border(1, border).
		Disabled(disabled).
		Label(label).
		Shrink(0)
	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if !active && btn.Hovered() {
			btn.Background(pal.CardHover).Border(1, pal.Border)
			fg = pal.Ink
		}
	}
	btn.Children(func() {
		if svg != nil {
			ui.Icon(c, svg).FontSize(13.5).TextColor(fg)
		}
	})
	return btn
}

func condCursor(cond bool, a, b ui.Cursor) ui.Cursor {
	if cond {
		return a
	}
	return b
}

func shortSHA(sha string) string {
	s := strings.TrimSpace(sha)
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func extractGitLabCommitBody(message, title string) string {
	msg := strings.TrimSpace(strings.ReplaceAll(message, "\r\n", "\n"))
	if msg == "" {
		return ""
	}
	lines := strings.Split(msg, "\n")
	if len(lines) <= 1 {
		return ""
	}
	cleanTitle := strings.TrimSpace(title)
	startIdx := 1
	if cleanTitle != "" && strings.TrimSpace(lines[0]) != cleanTitle {
		startIdx = 0
	}
	for startIdx < len(lines) && strings.TrimSpace(lines[startIdx]) == "" {
		startIdx++
	}
	if startIdx >= len(lines) {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[startIdx:], "\n"))
}

// gitlabStatusVisual matches plugins/official/gitlab-ci-viewer/src/useGitLabCI.ts gitLabStatusMeta 1:1.
func gitlabStatusVisual(pal theme.Palette, status string) (dot, bg, fg ui.Color, label string) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success", "passed":
		return pal.Emerald, pal.EmeraldSoft, pal.Emerald, "通过"
	case "failed", "error":
		return pal.Red, pal.RedSoft, pal.Red, "失败"
	case "running":
		return pal.Blue, pal.BlueSoft, pal.Blue, "运行中"
	case "pending", "created", "preparing", "waiting_for_resource", "scheduled":
		return pal.Amber, pal.AmberSoft, pal.Amber, "排队中"
	case "canceled", "cancelled", "canceling":
		return pal.Subtle, pal.WellBg, pal.Subtle, "已取消"
	case "manual":
		return pal.Blue, pal.BlueSoft, pal.Blue, "待手动"
	case "skipped":
		return pal.Subtle, pal.WellBg, pal.Muted, "已跳过"
	default:
		return pal.Muted, pal.WellBg, pal.Muted, nonEmpty(status, "未知")
	}
}

func formatGitLabDuration(sec float64) string {
	if sec <= 0 {
		return "--"
	}
	total := int(math.Round(sec))
	if total < 60 {
		return fmt.Sprintf("%ds", total)
	}
	mins := total / 60
	rem := total % 60
	if mins < 60 {
		if rem > 0 {
			return fmt.Sprintf("%dm %ds", mins, rem)
		}
		return fmt.Sprintf("%dm", mins)
	}
	hours := mins / 60
	remMins := mins % 60
	if remMins > 0 {
		return fmt.Sprintf("%dh %dm", hours, remMins)
	}
	return fmt.Sprintf("%dh", hours)
}

// formatGitLabRelativeTime matches plugins/official/gitlab-ci-viewer/src/useGitLabCI.ts formatRelativeTime 1:1.
func formatGitLabRelativeTime(iso string) string {
	s := strings.TrimSpace(iso)
	if s == "" {
		return ""
	}
	var parsed time.Time
	var err error
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err = time.Parse(layout, s); err == nil {
			break
		}
	}
	if err != nil {
		return formatCompactTime(s)
	}
	diffSec := int64(time.Since(parsed).Seconds())
	if diffSec < 0 {
		diffSec = 0
	}
	if diffSec < 60 {
		return "刚刚"
	}
	diffMin := diffSec / 60
	if diffMin < 60 {
		return fmt.Sprintf("%d 分钟前", diffMin)
	}
	diffHour := diffMin / 60
	if diffHour < 24 {
		return fmt.Sprintf("%d 小时前", diffHour)
	}
	diffDay := diffHour / 24
	if diffDay < 30 {
		return fmt.Sprintf("%d 天前", diffDay)
	}
	return parsed.Local().Format("2006/01/02")
}

func groupGitLabJobsByStage(jobs []api.GitLabJobSummary) []api.GitLabStageGroup {
	order := make([]string, 0)
	byStage := make(map[string]*api.GitLabStageGroup)
	for _, j := range jobs {
		name := nonEmpty(j.Stage, "default")
		g, ok := byStage[name]
		if !ok {
			g = &api.GitLabStageGroup{Name: name, Status: j.Status}
			byStage[name] = g
			order = append(order, name)
		}
		g.Jobs = append(g.Jobs, j)
		if strings.EqualFold(j.Status, "failed") {
			g.Status = "failed"
		} else if strings.EqualFold(j.Status, "running") && !strings.EqualFold(g.Status, "failed") {
			g.Status = "running"
		}
	}
	out := make([]api.GitLabStageGroup, 0, len(order))
	for _, name := range order {
		out = append(out, *byStage[name])
	}
	return out
}
