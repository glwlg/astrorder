package ops

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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

	// Concurrency guards to discard stale async responses
	reqSeq    uint64
	detailSeq uint64

	// Background polling state for active pipelines
	lastLoadedAt time.Time
	lastPollAt   time.Time
	pollInFlight bool
	pollTimer    *time.Timer

	// UI-thread buffers & focus-preserving signals
	projectPathBuf string
	refBuf         string
	projectPathSig *ui.Signal[string]
	refSig         *ui.Signal[string]
}

func (p *Page) recordGitLabPanelWidth(w float32) {
	if p == nil || w <= 0 {
		return
	}
	p.mu.Lock()
	prev := p.gitlab.panelWidth
	p.gitlab.panelWidth = w
	p.mu.Unlock()
	prevTwoPane := prev >= gitlabTwoPaneBreakpoint
	nextTwoPane := w >= gitlabTwoPaneBreakpoint
	if prev == 0 || prevTwoPane != nextTwoPane {
		p.notify()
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

func (p *Page) loadGitLab() {
	p.loadGitLabInternal(false)
}

func (p *Page) loadGitLabInternal(silent bool) {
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
	p.gitlab.reqSeq++
	seq := p.gitlab.reqSeq
	projPath := strings.TrimSpace(p.gitlab.projectPathBuf)
	ref := strings.TrimSpace(p.gitlab.refBuf)
	p.mu.Unlock()
	if !silent {
		p.notify()
	}

	go func(reqID uint64, instID string, instPinned bool, pp, rf, workspace, connectionID, agID, sessionID string, isSilent bool) {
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
		var detailErrStr string
		detParams := params
		if detParams.InstanceID == "" && resolvedInstID != "" {
			detParams.InstanceID = resolvedInstID
		}
		if selPipID > 0 {
			if d, dErr := p.client.GetGitLabPipelineDetail(ctx, selPipID, detParams); dErr == nil {
				det = &d
			} else if !isSilent {
				detailErrStr = "加载流水线详情失败: " + dErr.Error()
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
		if p.gitlab.reqSeq != reqID {
			if isSilent {
				p.gitlab.pollInFlight = false
			}
			p.mu.Unlock()
			return
		}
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
			p.gitlab.detailErr = detailErrStr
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
		p.notify()
	}(seq, selInst, pinned, projPath, ref, ws, connID, agentID, sessID, silent)
}

func (p *Page) loadGitLabPipelineDetail(pipelineID int64, params api.GitLabQueryParams) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.detailSeq++
	dSeq := p.gitlab.detailSeq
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
	p.notify()

	go func(seq uint64) {
		ctx, cancel := opsCtx()
		defer cancel()
		det, err := p.client.GetGitLabPipelineDetail(ctx, pipelineID, params)
		p.mu.Lock()
		if p.gitlab.detailSeq != seq {
			p.mu.Unlock()
			return
		}
		p.gitlab.detailLoading = false
		if err != nil {
			p.gitlab.detailErr = "加载流水线详情失败: " + err.Error()
		} else {
			p.gitlab.detail = &det
			p.gitlab.detailErr = ""
		}
		p.mu.Unlock()
		p.notify()
	}(dSeq)
}

func (p *Page) fetchGitLabJobTrace(jobID int64, tailLines int, params api.GitLabQueryParams) {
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
	p.notify()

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
		p.notify()
	}(tailLines)
}

func (p *Page) openGitLabJobLog(job api.GitLabJobSummary, tailLines int, params api.GitLabQueryParams) {
	if job.IsBridge || job.ID <= 0 {
		return
	}
	p.mu.Lock()
	jCopy := job
	p.gitlab.selectedJob = &jCopy
	p.gitlab.logOpen = true
	p.mu.Unlock()
	p.fetchGitLabJobTrace(job.ID, tailLines, params)
}

func (p *Page) retryGitLabPipeline(pipelineID int64, params api.GitLabQueryParams) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.busy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	p.notify()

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
			p.loadGitLabInternal(true)
		}
		p.notify()
	}()
}

func (p *Page) cancelGitLabPipeline(pipelineID int64, params api.GitLabQueryParams) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.busy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	p.notify()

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
			p.loadGitLabInternal(true)
		}
		p.notify()
	}()
}

func (p *Page) retryGitLabJob(jobID int64, jobName string, params api.GitLabQueryParams) {
	if p.client == nil || jobID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.busy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	p.notify()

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
			p.loadGitLabInternal(true)
		}
		p.notify()
	}()
}

func (p *Page) playGitLabJob(job api.GitLabJobSummary, tailLines int, params api.GitLabQueryParams) {
	if p.client == nil || job.ID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.busy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	p.notify()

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
			p.openGitLabJobLog(target, tailLines, params)
			p.loadGitLabInternal(true)
		}
		p.notify()
	}()
}

func (p *Page) startGitLabWatch(pipelineID int64, params api.GitLabQueryParams) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	ws, connID, agentID, sessID, sessKey := p.gitlabActiveSessionTarget()
	p.mu.Lock()
	p.gitlab.watchBusy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) cancelGitLabWatch(watchID string, pipelineID int64) {
	if p.client == nil || strings.TrimSpace(watchID) == "" {
		return
	}
	ws, connID, agentID, sessID, _ := p.gitlabActiveSessionTarget()
	p.mu.Lock()
	p.gitlab.watchBusy = true
	p.gitlab.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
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

func (p *Page) openGitLabURL(title, targetURL string) {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return
	}
	if p.cb.OnOpenWebViewer != nil {
		p.openWebViewer(title, targetURL)
		return
	}
	_ = bridge.OpenExternal(targetURL, ui.Current())
}

func (p *Page) maybeScheduleGitLabPoll(active bool) {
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
		p.loadGitLabInternal(true)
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
			p.notify()
		})
	}
	p.mu.Unlock()
}

func (p *Page) effectiveGitLabWidth() float32 {
	c := ui.Current()
	p.mu.RLock()
	pw := p.gitlab.panelWidth
	p.mu.RUnlock()
	if pw > 0 {
		return pw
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
		if w := c.Size().Peek().Width; w > 0 {
			return w
		}
	}
	return 820
}

func (p *Page) renderGitLab(pal theme.Palette) {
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
	projBuf := p.gitlab.projectPathBuf
	refBuf := p.gitlab.refBuf
	p.mu.Unlock()

	if p.gitlab.projectPathSig == nil {
		p.gitlab.projectPathSig = ui.NewSignal(projBuf).OwnedWrite()
	} else if p.gitlab.projectPathSig.Peek() != projBuf {
		p.gitlab.projectPathSig.Set(projBuf)
	}
	if p.gitlab.refSig == nil {
		p.gitlab.refSig = ui.NewSignal(refBuf).OwnedWrite()
	} else if p.gitlab.refSig.Peek() != refBuf {
		p.gitlab.refSig.Set(refBuf)
	}

	if wsChanged && p.client != nil {
		p.loadGitLab()
	}

	curParams := p.gitlabQueryParams(selInstID, strings.TrimSpace(projBuf), strings.TrimSpace(refBuf))
	panelW := p.effectiveGitLabWidth()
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
	p.maybeScheduleGitLabPoll(activePip != nil && isActiveGitLabStatus(activePip.Status))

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
	ui.Row().
		Key("gl-repo-header").
		Style(style.Width(style.Fill), style.Padding(9, 14), style.Gap(10), style.Align(style.Center), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// GitLab fox mark
			ui.Box().Style(style.Width(22), style.Height(22), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				ui.Icon(gitlabFoxSVG).Style(style.FontSize(18), style.TextColor(style.Hex("#E24329")))
			})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(repoTitle).
					Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))

				if instName != "" || branchLabel != "" || headLabel != "" {
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
						if instName != "" {
							ui.Text(instName).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
						}
						if branchLabel != "" {
							ui.Row().Style(style.Gap(3), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								opsIcon("git-branch", 11, pal.Muted)
								ui.Text(branchLabel).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
							})
						}
						if headLabel != "" {
							ui.Text(headLabel).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
						}
					})
				}
			})

			// Right header utility icon buttons matching Screenshot 2: [↗] [↻] [⚙]
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if activePip != nil && strings.TrimSpace(activePip.WebURL) != "" {
					openBtn := gitlabIconButton(pal, "gl-hdr-open", theme.Icon("external-link"), "在 GitLab 打开", "在 GitLab 网页中打开", pal.Muted, false, false)
					openBtn.OnClick(func() {
						p.openGitLabURL(fmt.Sprintf("GitLab Pipeline #%d", activePip.ID), activePip.WebURL)
					})
				}
				if loading {
					ui.Box().Style(style.Width(26), style.Height(26), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
						theme.LiveSpinner(pal, 14)
					})
				} else {
					refBtn := gitlabIconButton(pal, "gl-hdr-refresh", theme.Icon("refresh"), "刷新", "刷新 GitLab CI 流水线", pal.Muted, false, false)
					refBtn.OnClick(func() {
						p.loadGitLab()
					})
				}
				cfgBtn := gitlabIconButton(pal, "gl-hdr-scope", theme.Icon("settings"), "筛选与实例", "切换 GitLab 实例 / 手动筛选项目与分支", condColor(scopeOpen, pal.Orange, pal.Muted), scopeOpen, false)
				cfgBtn.OnClick(func() {
					p.mu.Lock()
					p.gitlab.scopeOpen = !p.gitlab.scopeOpen
					p.mu.Unlock()
					p.bump()
				})
			})
		})

	// 2. Collapsible Instance & Manual Filter Strip (hidden by default for clean 1:1 header)
	if scopeOpen {
		ui.Column().
			Key("gl-scope-drawer").
			Style(style.Width(style.Fill), style.Padding(8, 14), style.Gap(7), style.Background(pal.WellBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text("实例:").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.NoShrink(true))
					if len(instances) == 0 {
						opsPill(pal, "未检测到实例", pal.CardBg, pal.Muted)
					} else {
						for _, in := range instances {
							in := in
							chip := opsChipButton(pal, "gl-inst-"+in.ID, nonEmpty(in.Name, in.Host, in.ID), in.ID == selInstID)
							chip.OnClick(func() {
								if in.ID == selInstID {
									return
								}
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
								p.bump()
								p.loadGitLab()
							})
						}
					}
				})
				ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
					submitQuery := func() {
						if loading {
							return
						}
						p.loadGitLab()
					}
					opsTextInputSig(pal, "gl-project", p.gitlab.projectPathSig, nil, "项目路径（如 group/project）", func(next string) {
						p.mu.Lock()
						p.gitlab.projectPathBuf = next
						p.mu.Unlock()
					}, func(string) {
						submitQuery()
					}).Style(style.Grow(2), style.MinWidth(150))
					opsTextInputSig(pal, "gl-ref", p.gitlab.refSig, nil, "分支 / Ref", func(next string) {
						p.mu.Lock()
						p.gitlab.refBuf = next
						p.mu.Unlock()
					}, func(string) {
						submitQuery()
					}).Style(style.Grow(1), style.MinWidth(110))
					qBtn := opsButton(pal, "gl-query-btn", "search", "查询流水线", true, loading)
					qBtn.OnClick(submitQuery)
				})
			})
	}

	if strings.TrimSpace(errMsg) != "" {
		ui.Box().Style(style.Width(style.Fill), style.Padding(8, 14, 0, 14), style.NoShrink(true)).Children(func() {
			opsErrorBanner(pal, errMsg, func() { p.loadGitLab() })
		})
	}

	// 3. Loading / Empty States (centered card matching .gitlab-ci-empty)
	if loading && !loaded && len(pipsResp.Pipelines) == 0 {
		ui.Column().Key("gl-loading-state").Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(24)).Children(func() {
			theme.LiveSpinner(pal, 18)
			ui.Text("正在检测 GitLab 仓库并加载流水线…").Style(style.FontSize(12), style.TextColor(pal.Muted))
		})
		return
	}

	if len(pipsResp.Pipelines) == 0 {
		ui.Column().Key("gl-empty-state").Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24)).Children(func() {
			ui.Column().
				Style(style.MaxWidth(440), style.Width(style.Percent(
					100)), style.Radius(12), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(22, 20), style.Gap(8), style.Align(style.Center)).
				Children(func() {
					ui.Icon(gitlabFoxSVG).Style(style.FontSize(28), style.TextColor(style.Hex("#E24329")))
					title := "暂无 CI 流水线记录"
					if loaded && !pipsResp.Matched {
						if pipsResp.Configured {
							title = "当前仓库尚未匹配到 GitLab 实例"
						} else {
							title = "尚未配置 GitLab 实例"
						}
					}
					ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
					reason := nonEmpty(pipsResp.Reason, "当前会话未检测到关联的 GitLab 仓库，可点击右上角设置图标手动输入项目路径。")
					ui.Text(reason).Style(style.FontSize(12), style.TextColor(pal.Muted))
					if repo != nil && strings.TrimSpace(repo.RemoteURL) != "" {
						ui.Text("检测到 Remote："+repo.RemoteURL).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle))
					}
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(4, 0, 0, 0)).Children(func() {
						refBtn := opsButton(pal, "gl-empty-refresh", "refresh", "重新检测", false, loading)
						refBtn.OnClick(func() {
							p.loadGitLab()
						})
						filterBtn := opsButton(pal, "gl-empty-filter", "settings", "手动指定项目", true, false)
						filterBtn.OnClick(func() {
							p.mu.Lock()
							p.gitlab.scopeOpen = true
							p.mu.Unlock()
							p.bump()
						})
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
		paneAttrs := []style.Attr{style.Background(pal.CardBg), style.MinHeight(0), style.NoShrink(true)}
		if twoPane {
			paneAttrs = append(paneAttrs, style.Width(listPaneW), style.Height(style.Fill), style.BorderWidth(0, 1, 0, 0), style.BorderColor(pal.Border))
		} else {
			paneAttrs = append(paneAttrs, style.Width(style.Fill), style.Height(172), style.BorderWidth(0, 0, 1, 0), style.BorderColor(pal.Border))
		}
		pane := ui.Column().
			Key("gl-list-pane").
			Style(paneAttrs...)
		pane.Children(func() {
			ui.ScrollView().Key("gl-list-scroll").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
				Children(func() {
					ui.Column().
						Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Padding(8), style.Gap(5)).
						Children(func() {
							for _, pip := range pipsResp.Pipelines {
								pip := pip
								isSel := pip.ID == selPipID
								stDot, _, _, stLabel := gitlabStatusVisual(pal, pip.Status)
								isWatched := findActiveGitLabWatch(watches, pip.ID) != nil

								rowBg := style.Transparent
								rowBorder := style.Transparent
								if isSel {
									rowBg = pal.WellBg
									rowBorder = pal.BorderStrong
								}
								cardAttrs := []style.Attr{
									style.Width(style.Percent(100)),
									style.MinWidth(0),
									style.Radius(8),
									style.Background(rowBg),
									style.BorderWidth(1),
									style.BorderColor(rowBorder),
									style.Padding(8, 10),
									style.Gap(4),
									style.Cursor(style.CursorPointer),
								}
								if !isSel {
									cardAttrs = append(cardAttrs, style.Hover(style.Background(pal.WellBg.Alpha(0.65))))
								}
								card := ui.Column().
									Key(fmt.Sprintf("gl-pip-%d", pip.ID)).
									Style(cardAttrs...)
								card.Children(func() {
									// Line 1: [dot #3437 bell?]  ...  [HEAD] [运行中]
									ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
										ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
											theme.StatusDot(stDot, 7.5)
											ui.Textf("#%d", pip.ID).
												Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true))
											if isWatched {
												ui.Icon(gitlabBellRingSVG).Style(style.FontSize(11.5), style.TextColor(pal.Blue))
											}
										})
										ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
											if pip.MatchesHead {
												ui.Box().
													Style(style.Padding(1, 5), style.Radius(4), style.Background(pal.BlueSoft), style.NoShrink(true)).
													Children(func() {
														ui.Text("HEAD").Style(style.FontSize(10), style.FontWeight(650), style.TextColor(pal.Blue), style.SingleLine(true))
													})
											}
											ui.Text(stLabel).Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(stDot), style.SingleLine(true))
										})
									})

									// Line 2: 2-line commit title
									if strings.TrimSpace(pip.CommitTitle) != "" {
										ui.Text(strings.TrimSpace(pip.CommitTitle)).
											Style(style.FontSize(12), style.FontWeight(500), style.LineHeight(1.38), style.TextColor(pal.Ink), style.MaxLines(2), style.Ellipsis("…"))
									}

									// Line 3: branch (left) + short SHA (right)
									shaText := nonEmpty(pip.ShortSHA, shortSHA(pip.SHA))
									if pip.Ref != "" || shaText != "" {
										ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
											ui.Text(pip.Ref).
												Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
											if shaText != "" {
												ui.Text(shaText).
													Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.NoShrink(true))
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
										ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
											ui.Text(strings.Join(authorTime, " · ")).
												Style(style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
											if pip.Duration > 0 {
												ui.Text(formatGitLabDuration(pip.Duration)).
													Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.NoShrink(true))
											}
										})
									}
								})
								card.OnClick(func() {
									if pip.ID != selPipID {
										p.loadGitLabPipelineDetail(pip.ID, curParams)
									}
								})
							}
						})
				})
		})
	}

	renderDetailPane := func() {
		ui.Column().
			Key("gl-detail-pane").
			Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.MinHeight(0), style.Background(pal.CanvasBg), style.Overflow(style.Clip)).
			Children(func() {
				// Top scrollable summary + stages (hidden only when log dock is maximized)
				if !(logOpen && logExpanded && selJob != nil && !selJob.IsBridge) {
					ui.ScrollView().Key("gl-detail-scroll").
						Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
						Children(func() {
							ui.Column().
								Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Padding(12, 14, 16, 14), style.Gap(12)).
								Children(func() {
									if detailLoading && detail == nil {
										ui.Column().Style(style.Width(style.Percent(100)), style.Padding(32, 16), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
											theme.LiveSpinner(pal, 16)
											ui.Text("正在加载阶段与作业详情…").Style(style.FontSize(12), style.TextColor(pal.Muted))
										})
										return
									}
									if detailErr != "" && detail == nil {
										opsErrorBanner(pal, detailErr, func() {
											p.loadGitLabPipelineDetail(selPipID, curParams)
										})
										return
									}
									if activePip == nil {
										opsEmptyState(pal, "git-branch", "请选择流水线查看 Stage 与 Job 详情", "点击左侧任意流水线加载阶段任务与作业日志")
										return
									}

									// 4a. Pipeline Summary Card (.gitlab-ci-summary-card)
									p.renderGitLabSummaryCard(pal, activePip, watches, recentWatches, sessID, busy, watchBusy, commitExpanded, curParams)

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
											ui.Column().Style(style.Width(style.Percent(100)), style.Padding(20), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
												theme.LiveSpinner(pal, 15)
												ui.Text("正在加载作业阶段…").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
											})
										} else {
											opsEmptyState(pal, "tasks", "该流水线暂无 Job 信息", "")
										}
										return
									}

									p.renderGitLabStages(pal, stages, selJobID, logOpen, busy, tailLines, curParams)
								})
						})
				}

				// 4c. Collapsible Bottom Job Log Dock (.gitlab-ci-log-dock)
				if activePip != nil && logOpen && selJob != nil && !selJob.IsBridge {
					p.renderGitLabLogDock(pal, repoTitle, ws, activePip, selJob, trace, traceLoading, traceErr, tailLines, logExpanded, twoPane, curParams)
				}
			})
	}

	if twoPane {
		ui.Row().
			Key("gl-body-split").
			Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Overflow(style.Clip)).
			Children(func() {
				renderListPane()
				renderDetailPane()
			})
	} else {
		ui.Column().
			Key("gl-body-stacked").
			Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Overflow(style.Clip)).
			Children(func() {
				renderListPane()
				renderDetailPane()
			})
	}
}

func (p *Page) renderGitLabSummaryCard(
	pal theme.Palette,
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

	ui.Column().
		Key(fmt.Sprintf("gl-summary-%d", activePip.ID)).
		Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(12, 14), style.Gap(8)).
		Children(func() {
			// Header row: Pipeline ID + badges + commit on left, action buttons on right
			ui.Row().
				Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Wrap(true), style.Gap(10), style.Align(style.Start), style.Justify(style.SpaceBetween)).
				Children(func() {
					// Left meta stack
					ui.Column().Style(style.Grow(1), style.MinWidth(200), style.Gap(5)).Children(func() {
						ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
							theme.StatusDot(stDot, 8)
							ui.Textf("Pipeline #%d", activePip.ID).
								Style(style.Font("monospace"), style.FontSize(13.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true))
							ui.Box().Style(style.Padding(1.5, 7), style.Radius(99), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
								ui.Text(stLabel).Style(style.FontSize(11), style.FontWeight(550), style.TextColor(pal.Muted), style.SingleLine(true))
							})
							if activePip.MatchesHead {
								ui.Box().Style(style.Padding(1.5, 7), style.Radius(99), style.Background(pal.BlueSoft), style.NoShrink(true)).Children(func() {
									ui.Text("当前 HEAD").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(pal.Blue), style.SingleLine(true))
								})
							}
							if strings.TrimSpace(activePip.Source) != "" {
								ui.Box().Style(style.Padding(1, 7), style.Radius(99), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
									ui.Text(activePip.Source).Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true))
								})
							}
						})

						if strings.TrimSpace(activePip.CommitTitle) != "" {
							ui.Text(strings.TrimSpace(activePip.CommitTitle)).
								Style(style.FontSize(13), style.FontWeight(550), style.LineHeight(1.45), style.TextColor(pal.Ink))

						}

						if commitBody != "" {
							toggleLabel := "▸ 查看完整提交说明"
							if commitExpanded {
								toggleLabel = "▾ 收起完整提交说明"
							}
							tog := ui.Row().
								Key("gl-commit-body-toggle").
								Style(style.Gap(4), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label(toggleLabel).
								Children(func() {
									ui.Text(toggleLabel).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true))
								})
							tog.OnClick(func() {
								p.mu.Lock()
								p.gitlab.commitMsgExpanded = !p.gitlab.commitMsgExpanded
								p.mu.Unlock()
								p.bump()
							})
							if commitExpanded {
								ui.Box().
									Style(style.Width(style.Percent(100)), style.Radius(6), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(8, 10)).
									Children(func() {
										ui.ScrollView().Key("gl-commit-body-scroll").Style(style.MaxHeight(150), style.Width(style.Percent(100))).Children(func() {
											ui.Text(commitBody).Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.5), style.TextColor(pal.Ink))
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
							ui.Text(strings.Join(metaParts, " · ")).
								Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted))

						}
					})

					// Right actions: Watch + Cancel (when active) OR Retry Pipeline (when terminal)
					ui.Row().Style(style.Gap(6), style.Wrap(true), style.Align(style.Center), style.NoShrink(true)).Children(func() {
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
								wAttrs := []style.Attr{
									style.Height(29),
									style.Padding(0, 10),
									style.Gap(5),
									style.Align(style.Center),
									style.Radius(7),
									style.Background(wBg),
									style.BorderWidth(1),
									style.BorderColor(wBorder),
									style.NoShrink(true),
								}
								if !watchDisabled {
									wAttrs = append(wAttrs,
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(pal.Blue.Alpha(0.18)), style.BorderColor(pal.Blue.Alpha(0.45))),
									)
								}
								wBtn := ui.Row().
									Key("gl-watch-start-btn").
									Style(wAttrs...).Disabled(watchDisabled).
									Label("完成后通知会话 / 失败自动拉日志").
									Tooltip(condString(strings.TrimSpace(sessID) != "", "后台轮询直至结束：通过时唤醒本会话，失败时自动拉取失败作业尾部日志送入会话排查", "需在关联会话中打开 CI 面板以开启会话唤醒通知"))
								wBtn.Children(func() {
									ui.Icon(gitlabBellSVG).Style(style.FontSize(13), style.TextColor(wFg))
									ui.Text("完成后通知会话 / 失败自动拉日志").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(wFg), style.SingleLine(true))
								})
								wBtn.OnClick(func() {
									p.startGitLabWatch(activePip.ID, curParams)
								})
							}

							cancelFg := pal.Ink
							cancelAttrs := []style.Attr{
								style.Height(29),
								style.Padding(0, 10),
								style.Gap(5),
								style.Align(style.Center),
								style.Radius(7),
								style.Background(pal.CardBg),
								style.BorderWidth(1),
								style.BorderColor(pal.Border),
								style.NoShrink(true),
							}
							if busy {
								cancelFg = pal.Subtle
							} else {
								cancelAttrs = append(cancelAttrs,
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(pal.RedSoft), style.BorderColor(pal.Red.Alpha(0.45))),
								)
							}
							cancelBtn := ui.Row().
								Key("gl-pip-cancel").
								Style(cancelAttrs...).Disabled(busy).
								Label("取消流水线").
								Tooltip("取消运行中的流水线")
							cancelBtn.Children(func() {
								ui.Icon(gitlabStopSVG).Style(style.FontSize(12.5), style.TextColor(cancelFg))
								cancelTxtAttrs := []style.Attr{style.FontSize(12), style.FontWeight(550), style.TextColor(cancelFg), style.SingleLine(true)}
								if !busy {
									cancelTxtAttrs = append(cancelTxtAttrs, style.Hover(style.TextColor(pal.Red)))
								}
								ui.Text("取消").Style(cancelTxtAttrs...)
							})
							cancelBtn.OnClick(func() {
								p.cancelGitLabPipeline(activePip.ID, curParams)
							})
						} else {
							retryBtn := opsButton(pal, "gl-pip-retry", "refresh", "重试流水线", false, busy)
							retryBtn.OnClick(func() {
								p.retryGitLabPipeline(activePip.ID, curParams)
							})
						}
					})
				})

			// Active watch status bar
			if isActive && activeWatch != nil {
				ui.Row().
					Key("gl-watch-active-bar").
					Style(style.Width(style.Percent(100)), style.Wrap(true), style.Padding(6, 10), style.Gap(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Radius(7), style.Background(pal.BlueSoft), style.BorderWidth(1), style.BorderColor(pal.Blue.Alpha(0.35))).
					Children(func() {
						ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
							ui.Icon(gitlabBellRingSVG).Style(style.FontSize(13.5), style.TextColor(pal.Blue))
							ui.Text("监控中 · 完成后通知会话").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
							if activeWatch.AutoFetchFailedLogs {
								opsPill(pal, "失败自动拉日志", pal.CardBg, pal.Blue)
							}
							if activeWatch.PollCount > 0 {
								ui.Textf("已轮询 %d 次", activeWatch.PollCount).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
							}
						})
						cwAttrs := []style.Attr{
							style.Height(24),
							style.Padding(0, 8),
							style.Gap(4),
							style.Align(style.Center),
							style.Radius(6),
							style.Background(pal.CardBg),
							style.BorderWidth(1),
							style.BorderColor(pal.Border),
							style.NoShrink(true),
						}
						if !watchBusy {
							cwAttrs = append(cwAttrs,
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
							)
						}
						cancelWatchBtn := ui.Row().
							Key("gl-watch-cancel-btn").
							Style(cwAttrs...).Disabled(watchBusy).
							Label("取消监控")
						cancelWatchBtn.Children(func() {
							ui.Icon(gitlabBellOffSVG).Style(style.FontSize(12), style.TextColor(pal.Muted))
							ui.Text("取消监控").Style(style.FontSize(11), style.FontWeight(550), style.TextColor(pal.Muted), style.SingleLine(true))
						})
						cancelWatchBtn.OnClick(func() {
							p.cancelGitLabWatch(activeWatch.ID, activePip.ID)
						})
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
				ui.Row().
					Key("gl-watch-recent-bar").
					Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
					Children(func() {
						ui.Icon(gitlabBellSVG).Style(style.FontSize(12.5), style.TextColor(noticeColor))
						ui.Text(noticeText).Style(style.FontSize(11.5), style.TextColor(noticeColor), style.Grow(1), style.MinWidth(0))
					})
			}
		})
}

func (p *Page) renderGitLabStages(
	pal theme.Palette,
	stages []api.GitLabStageGroup,
	selJobID int64,
	logOpen bool,
	busy bool,
	tailLines int,
	curParams api.GitLabQueryParams,
) {
	ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(10)).Children(func() {
		for si, stg := range stages {
			stg := stg
			stgDot, _, _, stgLabel := gitlabStatusVisual(pal, stg.Status)
			ui.Column().
				Key(fmt.Sprintf("gl-stage-%d-%s", si, stg.Name)).
				Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Overflow(style.Clip)).
				Children(func() {
					// Stage Header (.gitlab-ci-stage-header)
					ui.Row().
						Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Background(pal.WellBg), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							theme.StatusDot(stgDot, 7.5)
							ui.Text(nonEmpty(stg.Name, "default")).
								Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							ui.Textf("%d 个作业 · %s", len(stg.Jobs), stgLabel).
								Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.NoShrink(true))
						})

					// Stage Job Rows (.gitlab-ci-job-row)
					for ji, job := range stg.Jobs {
						job := job
						isSel := logOpen && job.ID == selJobID
						jDot, _, _, jLabel := gitlabStatusVisual(pal, job.Status)
						jStatusLower := strings.ToLower(strings.TrimSpace(job.Status))

						rowBg := style.Transparent
						if isSel {
							rowBg = pal.BlueSoft.Alpha(0.7)
						}
						borderBottom := float32(1)
						if ji == len(stg.Jobs)-1 {
							borderBottom = 0
						}

						rowAttrs := []style.Attr{
							style.Width(style.Fill),
							style.MinWidth(0),
							style.Background(rowBg),
							style.BorderColor(pal.Border.Alpha(0.6)),
							style.Align(style.Center),
							style.BorderWidth(0, 0, borderBottom, 0),
						}
						if !isSel {
							rowAttrs = append(rowAttrs, style.Hover(style.Background(pal.WellBg.Alpha(0.75))))
						}
						row := ui.Row().
							Key(fmt.Sprintf("gl-job-%d", job.ID)).
							Style(rowAttrs...)

						row.Children(func() {
							// 3px left accent stripe when selected (matching .gitlab-ci-job-row.is-selected)
							if isSel {
								ui.Box().Style(style.Width(3), style.Height(style.Fill), style.Background(pal.Blue), style.NoShrink(true))
							}
							ui.Row().
								Style(style.Grow(1), style.MinWidth(0), style.Padding(8, 12), style.Gap(8), style.Align(style.Center)).
								Children(func() {
									// Clickable main area: dot + job name + tags + failure/runner subline
									mainEl := ui.Row().
										Key(fmt.Sprintf("gl-job-main-%d", job.ID)).
										Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center), style.Cursor(condCursor(!job.IsBridge, style.CursorPointer, style.CursorDefault)))
									mainEl.Children(func() {
										theme.StatusDot(jDot, 7.5)
										ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
											ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
												ui.Text(nonEmpty(job.Name, fmt.Sprintf("job-%d", job.ID))).
													Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
												if job.IsBridge {
													opsPill(pal, "下游触发", pal.VioletSoft, pal.Violet)
												}
												if job.AllowFailure && jStatusLower == "failed" {
													opsPill(pal, "允许失败", pal.AmberSoft, pal.Amber)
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
												ui.Text(strings.Join(subParts, " · ")).
													Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
											}
										})
									})
									if !job.IsBridge {
										mainEl.OnClick(func() {
											p.openGitLabJobLog(job, tailLines, curParams)
										})
									}

									// Right status + compact icon actions matching Screenshot 2
									ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
										durLabel := "--"
										if job.Duration > 0 {
											durLabel = formatGitLabDuration(job.Duration)
										}
										ui.Text(durLabel).
											Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.NoShrink(true))

										ui.Text(jLabel).
											Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(jDot), style.SingleLine(true), style.NoShrink(true))

										if !job.IsBridge {
											logBtn := gitlabIconButton(
												pal,
												fmt.Sprintf("gl-job-log-%d", job.ID),
												gitlabFileTextSVG,
												"查看日志",
												fmt.Sprintf("查看 %s 日志", job.Name),
												condColor(isSel, pal.SubmitInk, pal.Muted),
												isSel,
												false,
											)
											logBtn.OnClick(func() {
												p.openGitLabJobLog(job, tailLines, curParams)
											})
										}
										if !job.IsBridge && jStatusLower == "manual" {
											playBtn := gitlabIconButton(
												pal,
												fmt.Sprintf("gl-job-play-%d", job.ID),
												gitlabPlaySVG,
												"触发 "+job.Name,
												"手动触发此作业",
												pal.Blue,
												false,
												busy,
											)
											playBtn.OnClick(func() {
												p.playGitLabJob(job, tailLines, curParams)
											})
										}
										if !job.IsBridge && (jStatusLower == "failed" || jStatusLower == "canceled" || jStatusLower == "success") {
											retryBtn := gitlabIconButton(
												pal,
												fmt.Sprintf("gl-job-retry-%d", job.ID),
												theme.Icon("refresh"),
												"重试 Job",
												"重试此作业",
												pal.Muted,
												false,
												busy,
											)
											retryBtn.OnClick(func() {
												p.retryGitLabJob(job.ID, job.Name, curParams)
											})
										}
										if strings.TrimSpace(job.WebURL) != "" {
											extBtn := gitlabIconButton(
												pal,
												fmt.Sprintf("gl-job-ext-%d", job.ID),
												theme.Icon("external-link"),
												"在 GitLab 打开 "+job.Name,
												"在 GitLab 打开作业",
												pal.Muted,
												false,
												false,
											)
											extBtn.OnClick(func() {
												p.openGitLabURL(fmt.Sprintf("GitLab Job %s", job.Name), job.WebURL)
											})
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
	pal theme.Palette,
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
	dockAttrs := []style.Attr{
		style.Width(style.Fill),
		style.MinWidth(0),
		style.MinHeight(0),
		style.Background(pal.CardBg),
		style.Overflow(style.Clip),
	}
	if logExpanded {
		dockAttrs = append(dockAttrs, style.Grow(1))
	} else {
		dockH := float32(250)
		if !twoPane {
			dockH = 210
		}
		dockAttrs = append(dockAttrs,
			style.Height(dockH),
			style.Shrink(0),
			style.BorderWidth(2, 0, 0, 0),
			style.BorderColor(pal.Border),
		)
	}
	dock := ui.Column().
		Key("gl-log-dock").
		Style(dockAttrs...)

	dock.Children(func() {
		// Log Dock Header (.gitlab-ci-log-header)
		ui.Row().
			Key("gl-log-header").
			Style(style.Width(style.Fill), style.Wrap(true), style.Padding(7, 12), style.Gap(6), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Background(pal.WellBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(140)).Children(func() {
					theme.StatusDot(jDot, 7.5)
					ui.Icon(gitlabFileTextSVG).Style(style.FontSize(13), style.TextColor(pal.Muted))
					ui.Textf("作业日志 · %s (#%d)", nonEmpty(job.Name, fmt.Sprintf("job-%d", job.ID)), job.ID).
						Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
					if trace != nil {
						lineMeta := fmt.Sprintf("共 %d 行", trace.TotalLines)
						if trace.Truncated {
							lineMeta = fmt.Sprintf("末 %d / 共 %d 行", trace.TailLines, trace.TotalLines)
						}
						ui.Text(lineMeta).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.NoShrink(true))
					}
				})

				ui.Row().Style(style.Gap(5), style.Wrap(true), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					hasTrace := trace != nil && strings.TrimSpace(trace.Trace) != ""
					quoteBtn := gitlabIconButton(
						pal,
						"gl-log-quote",
						gitlabQuoteSVG,
						"引用日志到对话框",
						"引用日志到对话框",
						condColor(hasTrace, pal.Blue, pal.Subtle),
						false,
						!hasTrace,
					)
					quoteBtn.OnClick(func() {
						if hasTrace {
							p.quoteGitLabLogToComposer(repoPath, workspace, activePip, job, trace.Trace)
						}
					})

					opsSegmentedWell(pal, "gl-tail-well", func() {
						for _, n := range []int{100, 200, 500} {
							n := n
							seg := opsSegItem(pal, fmt.Sprintf("gl-tail-%d", n), fmt.Sprintf("%d行", n), tailLines == n)
							seg.OnClick(func() {
								if tailLines != n {
									p.fetchGitLabJobTrace(job.ID, n, curParams)
								}
							})
						}
					})

					if traceLoading {
						ui.Box().Style(style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
							theme.LiveSpinner(pal, 12.5)
						})
					} else {
						refLogBtn := gitlabIconButton(pal, "gl-log-refresh", theme.Icon("refresh"), "刷新日志", "刷新作业日志", pal.Muted, false, false)
						refLogBtn.OnClick(func() {
							p.fetchGitLabJobTrace(job.ID, tailLines, curParams)
						})
					}

					copyBtn := gitlabIconButton(pal, "gl-log-copy", theme.Icon("copy"), "复制日志", "复制作业日志", condColor(hasTrace, pal.Muted, pal.Subtle), false, !hasTrace)
					copyBtn.OnClick(func() {
						if !hasTrace {
							return
						}
						if c := ui.Current(); c != nil {
							c.Clipboard().SetText(trace.Trace)
						}
						p.pushToast("已复制作业日志", state.ToastInfo)
					})

					expIcon := theme.Icon("maximize")
					expLabel := "最大化日志"
					if logExpanded {
						expIcon = gitlabMinimizeSVG
						expLabel = "还原分屏"
					}
					expBtn := gitlabIconButton(pal, "gl-log-expand", expIcon, expLabel, expLabel, pal.Muted, logExpanded, false)
					expBtn.OnClick(func() {
						p.mu.Lock()
						p.gitlab.traceExpanded = !p.gitlab.traceExpanded
						p.mu.Unlock()
						p.bump()
					})

					closeBtn := gitlabIconButton(pal, "gl-log-close", theme.Icon("x"), "关闭日志面板", "关闭日志面板", pal.Muted, false, false)
					closeBtn.OnClick(func() {
						p.mu.Lock()
						p.gitlab.logOpen = false
						p.gitlab.traceExpanded = false
						p.mu.Unlock()
						p.bump()
					})
				})
			})

		// Log Body (.gitlab-ci-log-body) — Dark monospace scrollable terminal
		ui.Column().
			Key("gl-trace-body").
			Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Background(pal.LCDBg), style.Overflow(style.Clip)).
			Children(func() {
				switch {
				case traceLoading && trace == nil:
					ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(6), style.Padding(16)).Children(func() {
						theme.LiveSpinner(pal, 15)
						ui.Textf("正在读取「%s」作业输出…", job.Name).Style(style.FontSize(11.5), style.TextColor(pal.LCDMuted))
					})
				case traceErr != "":
					ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(16)).Children(func() {
						ui.Text(traceErr).Style(style.FontSize(12), style.TextColor(pal.Red))
						retryBtn := opsButton(pal, "gl-trace-retry", "refresh", "重试加载日志", false, false)
						retryBtn.OnClick(func() {
							p.fetchGitLabJobTrace(job.ID, tailLines, curParams)
						})
					})
				default:
					traceText := "（暂无日志输出）"
					textColor := pal.LCDMuted
					if trace != nil && strings.TrimSpace(trace.Trace) != "" {
						traceText = trace.Trace
						textColor = pal.LCDInk
					}
					ui.ScrollView().Key("gl-trace-scroll").
						Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
						Children(func() {
							ui.Box().Style(style.Width(style.Percent(100)), style.Padding(10, 14)).Children(func() {
								ui.Text(traceText).
									Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.52), style.TextColor(textColor))

							})
						})
				}
			})
	})
}

func gitlabIconButton(pal theme.Palette, key string, svg *ui.SVG, label, tooltip string, tint style.Color, active, disabled bool) ui.Element {
	bg := style.Transparent
	border := style.Transparent
	fg := tint
	if active {
		bg = pal.Blue
		border = pal.Blue
		fg = pal.SubmitInk
	}
	if disabled {
		fg = pal.Subtle
	}
	btnAttrs := []style.Attr{
		style.Width(24),
		style.Height(24),
		style.Radius(6),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.NoShrink(true),
	}
	if !disabled {
		btnAttrs = append(btnAttrs, style.Cursor(style.CursorPointer))
		if !active {
			btnAttrs = append(btnAttrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.Border)))
		}
	}
	btn := ui.ButtonBase().
		Key(key).
		Style(btnAttrs...).Disabled(disabled).
		Label(label)

	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	btn.Children(func() {
		if svg != nil {
			ui.Icon(svg).Style(style.FontSize(13.5), style.TextColor(fg))
		}
	})
	return btn
}

func condCursor(cond bool, a, b style.CursorShape) style.CursorShape {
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
func gitlabStatusVisual(pal theme.Palette, status string) (dot, bg, fg style.Color, label string) {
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
