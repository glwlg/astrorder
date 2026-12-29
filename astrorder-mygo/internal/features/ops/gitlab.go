package ops

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type gitlabState struct {
	loaded       bool
	loading      bool
	traceLoading bool
	busy         bool
	err          string
	status       string

	instances          []api.GitLabInstance
	selectedInstanceID string
	instancePinned     bool
	activeWorkspaceKey string
	pipelinesResp      api.GitLabPipelinesResponse
	selectedPipelineID int64
	detail             *api.GitLabPipelineDetailResponse
	selectedJobID      int64
	trace              *api.GitLabJobTraceResponse

	tailLines     int  // 100 | 200 | 500 (matching GitLabCIViewer.tsx)
	traceExpanded bool
	scopeOpen     bool

	// UI-thread buffers
	projectPathBuf string
	refBuf         string
}

// gitlabActiveSessionTarget resolves the active chat session's workspace, connection_id,
// and session_id so GET /api/v1/gitlab/pipelines auto-detects the repo's GitLab remote
// & matching instance 1:1 with GitLabCIViewer.tsx.
func (p *Page) gitlabActiveSessionTarget() (workspace, connectionID, sessionID string) {
	if p == nil || p.store == nil {
		return "", "", ""
	}
	p.store.Read(func(st *state.State) {
		if st.ActiveSessionKey != "" {
			if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
				workspace = strings.TrimSpace(sess.Workspace)
				connectionID = strings.TrimSpace(sess.ConnectionID)
				sessionID = strings.TrimSpace(sess.ID)
			}
		}
		if workspace == "" {
			workspace = strings.TrimSpace(st.Sidecar.GitStatus.Workspace)
		}
	})
	return workspace, connectionID, sessionID
}

func (p *Page) gitlabQueryParams(instanceID, projectPath, ref string) api.GitLabQueryParams {
	ws, connID, sessID := p.gitlabActiveSessionTarget()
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

func (p *Page) loadGitLab(svc ui.Services) {
	if p.client == nil {
		return
	}
	ws, connID, sessID := p.gitlabActiveSessionTarget()
	wsKey := sessID + "|" + ws + "|" + connID

	p.mu.Lock()
	selInst := p.gitlab.selectedInstanceID
	pinned := p.gitlab.instancePinned
	p.gitlab.activeWorkspaceKey = wsKey
	p.gitlab.loading = true
	p.gitlab.err = ""
	p.mu.Unlock()
	projPath := strings.TrimSpace(p.gitlab.projectPathBuf)
	ref := strings.TrimSpace(p.gitlab.refBuf)
	invalidateSafe(svc)

	go func(instID string, instPinned bool, pp, rf, workspace, connectionID, sessionID string) {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		insts, err := p.client.ListGitLabInstances(ctx)
		if err != nil {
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
		if err != nil {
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
		p.mu.RUnlock()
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
		if selPipID > 0 {
			detParams := params
			if detParams.InstanceID == "" && resolvedInstID != "" {
				detParams.InstanceID = resolvedInstID
			}
			if d, dErr := p.client.GetGitLabPipelineDetail(ctx, selPipID, detParams); dErr == nil {
				det = &d
			}
		}

		p.mu.Lock()
		p.gitlab.loading = false
		p.gitlab.loaded = true
		if insts != nil {
			p.gitlab.instances = insts
		}
		p.gitlab.selectedInstanceID = resolvedInstID
		p.gitlab.pipelinesResp = pips
		p.gitlab.selectedPipelineID = selPipID
		p.gitlab.detail = det
		if det == nil {
			p.gitlab.selectedJobID = 0
			p.gitlab.trace = nil
		}
		p.gitlab.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		invalidateSafe(svc)
	}(selInst, pinned, projPath, ref, ws, connID, sessID)
}

func (p *Page) loadGitLabPipelineDetail(pipelineID int64, params api.GitLabQueryParams, svc ui.Services) {
	if p.client == nil || pipelineID <= 0 {
		return
	}
	p.mu.Lock()
	p.gitlab.selectedPipelineID = pipelineID
	p.gitlab.loading = true
	p.gitlab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		det, err := p.client.GetGitLabPipelineDetail(ctx, pipelineID, params)
		p.mu.Lock()
		p.gitlab.loading = false
		if err != nil {
			p.gitlab.err = "加载流水线详情失败: " + err.Error()
		} else {
			p.gitlab.detail = &det
			p.gitlab.trace = nil
			p.gitlab.selectedJobID = 0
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
	p.gitlab.tailLines = tailLines
	p.gitlab.traceLoading = true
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
			p.gitlab.err = "拉取 Job 日志失败: " + err.Error()
		} else {
			p.gitlab.trace = &tr
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}(tailLines)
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
			p.gitlab.status = fmt.Sprintf("已重试流水线 #%d", pipelineID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已触发流水线重试", state.ToastSuccess)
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
			p.pushToast("已取消流水线", state.ToastInfo)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) retryGitLabJob(jobID int64, params api.GitLabQueryParams, svc ui.Services) {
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
			p.gitlab.status = fmt.Sprintf("已重试 Job #%d", jobID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已重试 GitLab Job", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) renderGitLab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	ws, connID, sessID := p.gitlabActiveSessionTarget()
	curWSKey := sessID + "|" + ws + "|" + connID

	p.mu.Lock()
	wsChanged := p.gitlab.loaded && p.gitlab.activeWorkspaceKey != curWSKey && !p.gitlab.loading
	if wsChanged {
		p.gitlab.activeWorkspaceKey = curWSKey
		p.gitlab.instancePinned = false
		p.gitlab.selectedInstanceID = ""
		p.gitlab.selectedPipelineID = 0
		p.gitlab.detail = nil
		p.gitlab.selectedJobID = 0
		p.gitlab.trace = nil
		p.gitlab.projectPathBuf = ""
		p.gitlab.refBuf = ""
	}
	loading := p.gitlab.loading
	traceLoading := p.gitlab.traceLoading
	busy := p.gitlab.busy
	errMsg := p.gitlab.err
	statusMsg := p.gitlab.status
	instances := append([]api.GitLabInstance(nil), p.gitlab.instances...)
	selInstID := p.gitlab.selectedInstanceID
	pipsResp := p.gitlab.pipelinesResp
	selPipID := p.gitlab.selectedPipelineID
	detail := p.gitlab.detail
	selJobID := p.gitlab.selectedJobID
	trace := p.gitlab.trace
	tailLines := p.gitlab.tailLines
	if tailLines <= 0 {
		tailLines = 200
	}
	p.mu.Unlock()

	if wsChanged && p.client != nil {
		p.loadGitLab(svc)
	}

	curParams := p.gitlabQueryParams(selInstID, strings.TrimSpace(p.gitlab.projectPathBuf), strings.TrimSpace(p.gitlab.refBuf))
	compact := p.isCompact(c)

	if !compact && !p.inUnifiedView {
		opsPageHeroHeader(
			c, pal, "gl-hero-header", "git-branch", "git-branch",
			"GitLab CI 流水线",
			"实时追踪仓库流水线状态、Stage / Job 执行矩阵、一键重试取消与等宽失败日志",
			func() {
				if pipsResp.Instance != nil {
					opsPill(c, pal, nonEmpty(pipsResp.Instance.Name, pipsResp.Instance.Host), pal.OrangeSoft, pal.Orange)
				}
			},
			func() {
				if loading {
					theme.LiveSpinner(c, pal, 14)
				}
				refBtn := opsButton(c, pal, "gl-top-refresh", "refresh", "刷新", false, loading)
				if refBtn.Clicked() {
					p.loadGitLab(svc)
				}
			},
		)
	}

	opsErrorBanner(c, pal, errMsg, func() { p.loadGitLab(svc) })
	opsStatusBanner(c, pal, statusMsg)

	// Instance & Project Filter Bar (compact toggleable inputs in 520px Sidecar so stages stay above the fold!)
	opsCardCompact(c, pal, "gl-scope-card", compact, func() {
		ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "实例:").FontSize(11.5).Bold().TextColor(pal.Muted).Shrink(0)
			if len(instances) == 0 {
				opsPill(c, pal, "未检测到实例", pal.WellBg, pal.Muted)
			} else {
				for _, inst := range instances {
					inst := inst
					chip := opsChipButton(c, pal, "gl-inst-"+inst.ID, nonEmpty(inst.Name, inst.Host, inst.ID), inst.ID == selInstID)
					if chip.Clicked() && inst.ID != selInstID {
						p.mu.Lock()
						p.gitlab.selectedInstanceID = inst.ID
						p.gitlab.instancePinned = true
						p.gitlab.selectedPipelineID = 0
						p.gitlab.detail = nil
						p.gitlab.trace = nil
						p.mu.Unlock()
						p.loadGitLab(svc)
					}
				}
			}
			if pipsResp.Repo != nil && strings.TrimSpace(pipsResp.Repo.ProjectPath) != "" {
				opsPill(c, pal, pipsResp.Repo.ProjectPath, pal.BlueSoft, pal.Blue)
				if strings.TrimSpace(pipsResp.Repo.Branch) != "" {
					opsPill(c, pal, pipsResp.Repo.Branch, pal.WellBg, pal.Muted)
				}
			}
			ui.Box(c).Grow(1)
			if compact {
				scopeBtn := opsChipButton(c, pal, "gl-scope-toggle", condString(p.gitlab.scopeOpen, "收起筛选", "筛选项目"), p.gitlab.scopeOpen)
				if scopeBtn.Clicked() {
					p.gitlab.scopeOpen = !p.gitlab.scopeOpen
				}
			}
		})

		if !compact || p.gitlab.scopeOpen {
			projMinW, refMinW := float32(200), float32(130)
			if compact {
				projMinW, refMinW = 140, 110
			}
			ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				pIn := opsTextInput(c, pal, "gl-project", &p.gitlab.projectPathBuf, "项目路径（如 group/project）").Grow(2).MinWidth(projMinW)
				rIn := opsTextInput(c, pal, "gl-ref", &p.gitlab.refBuf, "分支 / Ref").Grow(1).MinWidth(refMinW)
				qBtn := opsButton(c, pal, "gl-query-btn", "search", "查询流水线", true, loading)
				if qBtn.Clicked() || pIn.Submitted() || rIn.Submitted() {
					p.loadGitLab(svc)
				}
			})
		}
	})

	renderPipelinesCard := func() {
		opsCardCompact(c, pal, "gl-pips-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "git-branch", "CI 流水线列表", fmt.Sprintf("共 %d 条流水线", len(pipsResp.Pipelines)), compact, nil)
			if len(pipsResp.Pipelines) == 0 {
				opsEmptyState(c, pal, "git-branch", "暂无流水线记录", nonEmpty(pipsResp.Reason, "输入项目路径后点击「查询流水线」"))
				return
			}
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				for _, pip := range pipsResp.Pipelines {
					pip := pip
					isSel := pip.ID == selPipID
					stDot, stBg, stFg, stLabel := gitlabStatusVisual(pal, pip.Status)
					card := ui.Column(c).
						Key(fmt.Sprintf("gl-pip-%d", pip.ID)).
						WidthPercent(100).
						MinWidth(0).
						Radius(8).
						Background(condColor(isSel, pal.SelectedBg, pal.CardActive)).
						Border(1, condColor(isSel, pal.Orange, pal.Border)).
						Padding(8, 10).
						Gap(4).
						Cursor(ui.CursorPointer)
					card.Children(func() {
						ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Row(c).Padding(2, 7).Gap(5).Radius(99).Background(stBg).AlignItems(ui.Center).Shrink(0).Children(func() {
								theme.StatusDot(c, stDot, 6)
								ui.Text(c, stLabel).FontSize(10.5).Bold().TextColor(stFg).SingleLine()
							})
							ui.Text(c, fmt.Sprintf("#%d", pip.ID)).Font("monospace").FontSize(12).Bold().TextColor(pal.Ink)
							if pip.MatchesHead {
								opsPill(c, pal, "HEAD", pal.OrangeSoft, pal.Orange)
							}
							if pip.Ref != "" {
								opsPill(c, pal, pip.Ref, pal.WellBg, pal.Muted)
							}
							ui.Box(c).Grow(1)
							if pip.ShortSHA != "" {
								ui.Text(c, pip.ShortSHA).Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
							}
						})
						if pip.CommitTitle != "" {
							ui.Text(c, pip.CommitTitle).FontSize(11.5).TextColor(pal.Ink).SingleLine().Ellipsis("…")
						}
						metaParts := make([]string, 0, 3)
						if pip.AuthorName != "" {
							metaParts = append(metaParts, pip.AuthorName)
						}
						if pip.Duration > 0 {
							metaParts = append(metaParts, formatGitLabDuration(pip.Duration))
						}
						if t := formatCompactTime(pip.CreatedAt); t != "-" {
							metaParts = append(metaParts, t)
						}
						if len(metaParts) > 0 {
							ui.Text(c, strings.Join(metaParts, " · ")).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
						}
					})
					if card.Clicked() {
						p.loadGitLabPipelineDetail(pip.ID, curParams, svc)
					}
				}
			})
		})
	}

	renderDetailAndTrace := func() {
		opsCardCompact(c, pal, "gl-detail-card", compact, func() {
			if detail == nil {
				opsEmptyState(c, pal, "git-branch", "请选择流水线查看 Stage 与 Job 详情", "点击任意流水线加载阶段任务与失败日志")
				return
			}
			pip := detail.Pipeline
			stDot, stBg, stFg, stLabel := gitlabStatusVisual(pal, pip.Status)
			subLine := nonEmpty(pip.CommitTitle, pip.ShortSHA)
			if pip.AuthorName != "" || pip.Duration > 0 {
				extra := make([]string, 0, 2)
				if pip.AuthorName != "" {
					extra = append(extra, pip.AuthorName)
				}
				if pip.Duration > 0 {
					extra = append(extra, formatGitLabDuration(pip.Duration))
				}
				if subLine != "" {
					subLine += " · " + strings.Join(extra, " · ")
				} else {
					subLine = strings.Join(extra, " · ")
				}
			}
			opsSectionHeaderCompact(c, pal, "layers", fmt.Sprintf("Pipeline #%d · %s", pip.ID, nonEmpty(pip.Ref, "main")), subLine, compact, func() {
				ui.Row(c).Padding(2, 8).Gap(5).Radius(99).Background(stBg).AlignItems(ui.Center).Shrink(0).Children(func() {
					theme.StatusDot(c, stDot, 6)
					ui.Text(c, stLabel).FontSize(10.5).Bold().TextColor(stFg).SingleLine()
				})
				retryBtn := opsButton(c, pal, "gl-pip-retry", "refresh", "重试流水线", false, busy)
				if retryBtn.Clicked() {
					p.retryGitLabPipeline(pip.ID, curParams, svc)
				}
				cancelBtn := opsDangerButton(c, pal, "gl-pip-cancel", "stop", "取消流水线", busy)
				if cancelBtn.Clicked() {
					p.cancelGitLabPipeline(pip.ID, curParams, svc)
				}
				if pip.WebURL != "" && p.cb.OnOpenWebViewer != nil {
					webBtn := opsButton(c, pal, "gl-pip-web", "external-link", "Web 打开", false, false)
					if webBtn.Clicked() {
						p.openWebViewer(fmt.Sprintf("GitLab Pipeline #%d", pip.ID), pip.WebURL)
					}
				}
			})

			stages := detail.Stages
			if len(stages) == 0 && len(detail.Jobs) > 0 {
				stages = groupGitLabJobsByStage(detail.Jobs)
			}
			if len(stages) == 0 {
				opsEmptyState(c, pal, "tasks", "该流水线暂无 Job 信息", "")
				return
			}

			ui.Column(c).WidthPercent(100).Gap(9).Children(func() {
				for si, stg := range stages {
					stg := stg
					stgDot, stgBg, stgFg, stgLabel := gitlabStatusVisual(pal, stg.Status)
					ui.Column(c).
						Key(fmt.Sprintf("gl-stage-%d-%s", si, stg.Name)).
						WidthPercent(100).
						MinWidth(0).
						Radius(8).
						Background(pal.WellBg).
						Border(1, pal.Border).
						Padding(8, 10).
						Gap(6).
						Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, strings.ToUpper(nonEmpty(stg.Name, "default"))).Font("monospace").FontSize(11).Bold().TextColor(pal.Muted)
								if stg.Status != "" {
									ui.Row(c).Padding(1, 7).Gap(4).Radius(99).Background(stgBg).AlignItems(ui.Center).Shrink(0).Children(func() {
										theme.StatusDot(c, stgDot, 5.5)
										ui.Text(c, stgLabel).FontSize(10).Bold().TextColor(stgFg).SingleLine()
									})
								}
								ui.Box(c).Grow(1)
								ui.Text(c, fmt.Sprintf("%d Job", len(stg.Jobs))).Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
							})

							for _, job := range stg.Jobs {
								job := job
								selJob := job.ID == selJobID
								jDot, jBg, jFg, jLabel := gitlabStatusVisual(pal, job.Status)
								meta := fmt.Sprintf("#%d", job.ID)
								if job.RunnerName != "" {
									meta += " · " + job.RunnerName
								}
								if job.Duration > 0 {
									meta += " · " + formatGitLabDuration(job.Duration)
								}
								if job.FailureReason != "" {
									meta += " · " + job.FailureReason
								}

								veryNarrow := false
								if c != nil {
									if w, _ := c.Size(); w > 0 && w < 420 {
										veryNarrow = true
									}
								}
								if veryNarrow {
									ui.Column(c).
										Key(fmt.Sprintf("gl-job-%d", job.ID)).
										WidthPercent(100).
										MinWidth(0).
										Radius(7).
										Background(condColor(selJob, pal.SelectedBg, pal.CardBg)).
										Border(1, condColor(selJob, pal.Orange, pal.Border)).
										Padding(7, 9).
										Gap(5).
										Children(func() {
											ui.Row(c).WidthPercent(100).MinWidth(0).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
												ui.Row(c).Padding(2, 7).Gap(4).Radius(99).Background(jBg).AlignItems(ui.Center).Shrink(0).Children(func() {
													theme.StatusDot(c, jDot, 5.5)
													ui.Text(c, jLabel).FontSize(10.5).Bold().TextColor(jFg).SingleLine()
												})
												ui.Text(c, nonEmpty(job.Name, fmt.Sprintf("job-%d", job.ID))).FontSize(12).Bold().TextColor(pal.Ink).Grow(1).MinWidth(80).SingleLine().Ellipsis("…")
												if job.IsBridge {
													opsPill(c, pal, "下游触发", pal.VioletSoft, pal.Violet)
												}
												if job.AllowFailure {
													opsPill(c, pal, "允许失败", pal.AmberSoft, pal.Amber)
												}
											})
											ui.Text(c, meta).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
											ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
												logBtn := opsButton(c, pal, fmt.Sprintf("gl-job-log-%d", job.ID), "terminal", "查看日志", selJob, traceLoading)
												if logBtn.Clicked() {
													p.fetchGitLabJobTrace(job.ID, tailLines, curParams, svc)
												}
												rJobBtn := opsButton(c, pal, fmt.Sprintf("gl-job-retry-%d", job.ID), "refresh", "重试 Job", false, busy)
												if rJobBtn.Clicked() {
													p.retryGitLabJob(job.ID, curParams, svc)
												}
											})
										})
									continue
								}

								ui.Row(c).
									Key(fmt.Sprintf("gl-job-%d", job.ID)).
									WidthPercent(100).
									Radius(7).
									Background(condColor(selJob, pal.SelectedBg, pal.CardBg)).
									Border(1, condColor(selJob, pal.Orange, pal.Border)).
									Padding(6, 9).
									Gap(7).
									AlignItems(ui.Center).
									Children(func() {
										ui.Row(c).Padding(2, 7).Gap(4).Radius(99).Background(jBg).AlignItems(ui.Center).Shrink(0).Children(func() {
											theme.StatusDot(c, jDot, 5.5)
											ui.Text(c, jLabel).FontSize(10.5).Bold().TextColor(jFg).SingleLine()
										})
										ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
											ui.Row(c).Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
												ui.Text(c, nonEmpty(job.Name, fmt.Sprintf("job-%d", job.ID))).FontSize(12).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
												if job.IsBridge {
													opsPill(c, pal, "下游触发", pal.VioletSoft, pal.Violet)
												}
												if job.AllowFailure {
													opsPill(c, pal, "允许失败", pal.AmberSoft, pal.Amber)
												}
											})
											ui.Text(c, meta).Font("monospace").FontSize(10).TextColor(pal.Muted).SingleLine().Ellipsis("…")
										})
										logBtn := opsButton(c, pal, fmt.Sprintf("gl-job-log-%d", job.ID), "terminal", "查看日志", selJob, traceLoading)
										if logBtn.Clicked() {
											p.fetchGitLabJobTrace(job.ID, tailLines, curParams, svc)
										}
										rJobBtn := opsButton(c, pal, fmt.Sprintf("gl-job-retry-%d", job.ID), "refresh", "重试 Job", false, busy)
										if rJobBtn.Clicked() {
											p.retryGitLabJob(job.ID, curParams, svc)
										}
									})
							}
						})
				}
			})
		})

		// Bottom Dark Monospace Job Trace Dock (1:1 with GitLabCIViewer.tsx tail switcher 100/200/500行)
		opsCardCompact(c, pal, "gl-trace-card", compact, func() {
			sub := "点击上方任意 Job 的「查看日志」加载原生等宽输出"
			if trace != nil {
				sub = fmt.Sprintf("Job #%d · 尾部 %d / 总计 %d 行", trace.JobID, trace.TailLines, trace.TotalLines)
			}
			opsSectionHeaderCompact(c, pal, "terminal", "Job 实时日志查看器", sub, compact, func() {
				if traceLoading {
					theme.LiveSpinner(c, pal, 14)
				}
				if trace != nil && trace.Truncated {
					opsPill(c, pal, "已截断尾部", pal.AmberSoft, pal.Amber)
				}
				opsSegmentedWell(c, pal, "gl-tail-well", func() {
					for _, n := range []int{100, 200, 500} {
						n := n
						seg := opsSegItem(c, pal, fmt.Sprintf("gl-tail-%d", n), fmt.Sprintf("%d行", n), tailLines == n)
						if seg.Clicked() && tailLines != n {
							p.mu.Lock()
							p.gitlab.tailLines = n
							p.mu.Unlock()
							if selJobID > 0 {
								p.fetchGitLabJobTrace(selJobID, n, curParams, svc)
							}
						}
					}
				})
				expBtn := opsChipButton(c, pal, "gl-trace-expand", condString(p.gitlab.traceExpanded, "收起高度", "展开高度"), p.gitlab.traceExpanded)
				if expBtn.Clicked() {
					p.gitlab.traceExpanded = !p.gitlab.traceExpanded
				}
			})
			traceText := ""
			if trace != nil {
				traceText = trace.Trace
			}
			traceH := float32(230)
			if compact {
				traceH = 195
			}
			if p.gitlab.traceExpanded {
				traceH = 390
			}
			opsDarkTerminal(c, pal, "gl-trace-lcd", traceText, traceH)
		})
	}

	if compact {
		ui.Column(c).WidthPercent(100).MinWidth(0).Gap(10).Children(func() {
			renderPipelinesCard()
			renderDetailAndTrace()
		})
		return
	}

	// Two-Pane Pipelines + Stages/Jobs & Trace Viewer
	ui.Row(c).WidthPercent(100).Wrap().Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Width(320).MinWidth(260).Grow(1).Children(renderPipelinesCard)
		ui.Column(c).Grow(2).MinWidth(380).Gap(12).Children(renderDetailAndTrace)
	})
}

func gitlabStatusVisual(pal theme.Palette, status string) (dot, bg, fg ui.Color, label string) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success", "passed":
		return pal.Emerald, pal.EmeraldSoft, pal.Emerald, "已通过"
	case "failed", "error":
		return pal.Red, pal.RedSoft, pal.Red, "失败"
	case "running":
		return pal.Blue, pal.BlueSoft, pal.Blue, "运行中"
	case "pending", "created", "preparing", "waiting_for_resource":
		return pal.Amber, pal.AmberSoft, pal.Amber, "等待中"
	case "canceled", "cancelled":
		return pal.Subtle, pal.WellBg, pal.Subtle, "已取消"
	case "manual":
		return pal.Violet, pal.VioletSoft, pal.Violet, "手动"
	case "skipped":
		return pal.Subtle, pal.WellBg, pal.Muted, "已跳过"
	default:
		return pal.Muted, pal.WellBg, pal.Muted, nonEmpty(status, "未知")
	}
}

func formatGitLabDuration(sec float64) string {
	total := int(math.Round(sec))
	if total < 60 {
		return fmt.Sprintf("%ds", total)
	}
	mins := total / 60
	rem := total % 60
	if mins < 60 {
		return fmt.Sprintf("%dm %ds", mins, rem)
	}
	hrs := mins / 60
	remM := mins % 60
	return fmt.Sprintf("%dh %dm", hrs, remM)
}

func groupGitLabJobsByStage(jobs []api.GitLabJobSummary) []api.GitLabStageGroup {
	order := make([]string, 0)
	byStage := make(map[string][]api.GitLabJobSummary)
	for _, j := range jobs {
		stg := nonEmpty(j.Stage, "jobs")
		if _, ok := byStage[stg]; !ok {
			order = append(order, stg)
		}
		byStage[stg] = append(byStage[stg], j)
	}
	out := make([]api.GitLabStageGroup, 0, len(order))
	for _, name := range order {
		out = append(out, api.GitLabStageGroup{
			Name: name,
			Jobs: byStage[name],
		})
	}
	return out
}
