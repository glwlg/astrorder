package ops

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type colabState struct {
	loaded  bool
	loading bool
	probing bool
	busy    bool
	err     string
	status  string

	overview api.ColabOverview
	jobTab   string // "active" | "completed" | "stopped"
	liveLog  []string

	// UI-thread form buffers (matching NewJobDrawer.tsx)
	showCreate        bool
	newTitleBuf       string
	newMode           string // "script" | "agent_managed" | "interactive"
	newTemplate       string // "video_gen" | "lora_finetune" | "custom_script"
	newGPUPriority    []string
	newGPUPriorityBuf string
	newScriptBuf      string
	newHighMem        bool
	newMountDrive     bool
}

type colabCatalogRow struct {
	GPU      string
	VRAM     string
	CUHourly string
	Scarcity string
	Tone     string // "high" | "mid" | "low"
	Eligible bool
}

var defaultColabCatalog = []colabCatalogRow{
	{GPU: "G4", VRAM: "96 GB", CUHourly: "~11.20 CU/h", Scarcity: "紧缺", Tone: "high"},
	{GPU: "H100", VRAM: "80 GB", CUHourly: "~18.05 CU/h", Scarcity: "极稀缺", Tone: "high"},
	{GPU: "A100", VRAM: "40/80 GB", CUHourly: "~10.99 CU/h", Scarcity: "抢手", Tone: "mid"},
	{GPU: "L4", VRAM: "24 GB", CUHourly: "~4.82 CU/h", Scarcity: "充裕", Tone: "low"},
	{GPU: "T4", VRAM: "16 GB", CUHourly: "~1.96 CU/h", Scarcity: "充裕", Tone: "low"},
}

type colabTemplateSpec struct {
	ID       string
	Title    string
	Desc     string
	Mode     string
	GPUs     []string
	HighMem  bool
	Drive    bool
	Script   string
	DefTitle string
}

var colabPresets = []colabTemplateSpec{
	{
		ID:       "video_gen",
		Title:    "MiniMax / 视频生成",
		Desc:     "优先 G4/H100/A100，高显存批量渲染并回写 Drive",
		Mode:     "script",
		GPUs:     []string{"G4", "H100", "A100"},
		HighMem:  true,
		Drive:    true,
		DefTitle: "视频批量生成任务",
		Script:   "python generate_video.py --fp16 --out /content/drive/MyDrive/outputs",
	},
	{
		ID:       "lora_finetune",
		Title:    "小模型推理 / LoRA 微调",
		Desc:     "优先 A100/L4，挂载 Drive 权重缓存加速训练",
		Mode:     "script",
		GPUs:     []string{"A100", "L4", "T4"},
		HighMem:  true,
		Drive:    true,
		DefTitle: "LoRA 微调与评测",
		Script:   "accelerate launch train_lora.py --epochs 3 --save_dir /content/drive/MyDrive/ckpts",
	},
	{
		ID:       "custom_script",
		Title:    "自定义 Python / Notebook",
		Desc:     "自由指定 GPU 降级队列与任意执行命令",
		Mode:     "agent_managed",
		GPUs:     []string{"A100", "L4", "T4"},
		HighMem:  false,
		Drive:    true,
		DefTitle: "自定义 Colab 算力任务",
		Script:   "nvidia-smi && python -c \"import torch; print(torch.cuda.get_device_name(0))\"",
	},
}

func (p *Page) appendColabLogLocked(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	p.colab.liveLog = append(p.colab.liveLog, line)
	if len(p.colab.liveLog) > 60 {
		p.colab.liveLog = p.colab.liveLog[len(p.colab.liveLog)-60:]
	}
}

func (p *Page) loadColab(refresh bool, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.colab.loading = true
	p.colab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		ov, err := p.client.GetColabOverview(ctx, refresh)
		p.mu.Lock()
		p.colab.loading = false
		p.colab.loaded = true
		if err != nil {
			p.colab.err = "加载 Colab 算力概览失败: " + err.Error()
		} else {
			p.colab.overview = ov
			p.badgeColab = len(ov.Runtimes)
			if len(p.colab.liveLog) == 0 {
				p.appendColabLogLocked(fmt.Sprintf("[colab] 已同步算力概览: %d 个活跃 GPU 运行时, %d 个队列任务", len(ov.Runtimes), len(ov.Jobs)))
				for _, rt := range ov.Runtimes {
					if rt.Telemetry != nil {
						p.appendColabLogLocked(fmt.Sprintf("[gpu:%s] %s · VRAM %.0f/%.0fMB (%.0f%%) · Util %.0f%%",
							rt.Endpoint, nonEmpty(rt.Telemetry.GPUName, rt.Accelerator),
							rt.Telemetry.VRAMUsedMB, rt.Telemetry.VRAMTotalMB, rt.Telemetry.VRAMPercent, rt.Telemetry.GPUUtilPct))
					}
				}
			}
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) refreshColab(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.colab.loading = true
	p.colab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		ov, err := p.client.RefreshColab(ctx)
		p.mu.Lock()
		p.colab.loading = false
		p.colab.loaded = true
		if err != nil {
			p.colab.err = "刷新 Colab 云端状态失败: " + err.Error()
		} else {
			p.colab.overview = ov
			p.badgeColab = len(ov.Runtimes)
			p.colab.status = "已刷新 Colab GPU 配额与在线运行时"
			p.appendColabLogLocked(fmt.Sprintf("[sync] 云端状态刷新完成 · 在线运行时 %d · 任务 %d", len(ov.Runtimes), len(ov.Jobs)))
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已刷新 Colab 状态", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) probeColabRuntime(endpoint string, svc ui.Services) {
	if p.client == nil || endpoint == "" {
		return
	}
	p.mu.Lock()
	p.colab.probing = true
	p.colab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		tel, err := p.client.ProbeColabRuntime(ctx, endpoint)
		p.mu.Lock()
		p.colab.probing = false
		if err != nil {
			p.colab.err = "GPU 探活失败: " + err.Error()
		} else {
			next := append([]api.ColabRuntimeInstance(nil), p.colab.overview.Runtimes...)
			for i := range next {
				if next[i].Endpoint == endpoint {
					telCopy := tel
					next[i].Telemetry = &telCopy
				}
			}
			p.colab.overview.Runtimes = next
			msg := fmt.Sprintf("探活成功：%s (显存 %.0f%% · 利用率 %.0f%%)", nonEmpty(tel.GPUName, endpoint), tel.VRAMPercent, tel.GPUUtilPct)
			p.colab.status = msg
			p.appendColabLogLocked("[probe] " + msg)
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) unassignColabRuntime(endpoint string, svc ui.Services) {
	if p.client == nil || endpoint == "" {
		return
	}
	p.mu.Lock()
	p.colab.busy = true
	p.colab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.UnassignColabRuntime(ctx, endpoint)
		p.mu.Lock()
		p.colab.busy = false
		if err != nil {
			p.colab.err = "释放运行时失败: " + err.Error()
		} else {
			next := make([]api.ColabRuntimeInstance, 0, len(p.colab.overview.Runtimes))
			for _, rt := range p.colab.overview.Runtimes {
				if rt.Endpoint != endpoint {
					next = append(next, rt)
				}
			}
			p.colab.overview.Runtimes = next
			p.badgeColab = len(next)
			p.colab.status = "已释放 GPU 运行时 " + endpoint
			p.appendColabLogLocked("[release] 已释放运行时 " + endpoint + "，停止 CU 计费")
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已释放 GPU 运行时", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) unassignAllColabRuntimes(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.colab.busy = true
	p.colab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		_, err := p.client.UnassignAllColabRuntimes(ctx)
		p.mu.Lock()
		p.colab.busy = false
		if err != nil {
			p.colab.err = "批量释放运行时失败: " + err.Error()
		} else {
			p.colab.overview.Runtimes = nil
			p.badgeColab = 0
			p.colab.status = "已释放全部在线 Colab GPU 运行时"
			p.appendColabLogLocked("[release-all] 已释放全部在线 GPU 运行时")
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已释放全部 GPU 运行时", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) createColabJob(payload map[string]any, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.colab.busy = true
	p.colab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		job, err := p.client.CreateColabJob(ctx, payload)
		p.mu.Lock()
		p.colab.busy = false
		if err != nil {
			p.colab.err = "创建算力任务失败: " + err.Error()
		} else {
			p.colab.overview.Jobs = append([]api.ColabComputeJob{job}, p.colab.overview.Jobs...)
			p.colab.jobTab = "active"
			p.colab.status = "已提交 Colab 任务：" + nonEmpty(job.Title, job.ID)
			p.appendColabLogLocked(fmt.Sprintf("[job:%s] 入队成功 (%s · %s)", job.ID, nonEmpty(job.Title, job.ID), nonEmpty(job.State, "queued")))
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("Colab 算力任务已入队", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) cancelColabJob(jobID string, svc ui.Services) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.colab.busy = true
	p.colab.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		updated, err := p.client.CancelColabJob(ctx, jobID, true)
		p.mu.Lock()
		p.colab.busy = false
		if err != nil {
			p.colab.err = "取消任务失败: " + err.Error()
		} else {
			next := append([]api.ColabComputeJob(nil), p.colab.overview.Jobs...)
			for i := range next {
				if next[i].ID == jobID {
					if updated.State != "" {
						next[i].State = updated.State
					} else {
						next[i].State = "canceled"
					}
				}
			}
			p.colab.overview.Jobs = next
			p.colab.status = "已取消任务 " + jobID
			p.appendColabLogLocked("[cancel] 已中止算力任务 " + jobID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已取消 Colab 任务", state.ToastInfo)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) renderColab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	loading := p.colab.loading
	probing := p.colab.probing
	busy := p.colab.busy
	errMsg := p.colab.err
	statusMsg := p.colab.status
	ov := p.colab.overview
	ov.Runtimes = append([]api.ColabRuntimeInstance(nil), p.colab.overview.Runtimes...)
	ov.Jobs = append([]api.ColabComputeJob(nil), p.colab.overview.Jobs...)
	ov.Catalog = append([]map[string]any(nil), p.colab.overview.Catalog...)
	jobTab := nonEmpty(p.colab.jobTab, "active")
	liveLog := append([]string(nil), p.colab.liveLog...)
	p.mu.RUnlock()

	compact := p.isCompact(c)

	// 1:1 Standalone Header (ColabDashboardPage.tsx)
	if !compact && !p.inUnifiedView {
		tierLabel := nonEmpty(ov.Account.SubscriptionTier, "Standard")
		acctLabel := "未授权连接"
		acctBg, acctFg := pal.AmberSoft, pal.Amber
		if ov.Account.Connected {
			acctLabel = nonEmpty(ov.Account.MaskedEmail, ov.Account.Email, "已连接 Google Colab")
			acctBg, acctFg = pal.EmeraldSoft, pal.Emerald
		}
		opsPageHeroHeader(
			c, pal, "clb-hero-header", "compute", "lightning",
			"Colab 算力台",
			"云端 GPU 智能抢卡队列、Compute Units 实时预算护栏与防断连自动释放",
			func() {
				opsPill(c, pal, tierLabel, pal.OrangeSoft, pal.Orange)
				ui.Row(c).Padding(2, 8).Gap(5).Radius(99).Background(acctBg).AlignItems(ui.Center).Shrink(0).Children(func() {
					theme.StatusDot(c, acctFg, 6)
					ui.Text(c, acctLabel).Font("monospace").FontSize(10.5).Bold().TextColor(acctFg).SingleLine()
				})
			},
			func() {
				if loading {
					theme.LiveSpinner(c, pal, 14)
				}
				refBtn := opsButton(c, pal, "clb-refresh-cloud", "refresh", "同步云端状态", false, loading)
				if refBtn.Clicked() {
					p.refreshColab(svc)
				}
				newBtn := opsButton(c, pal, "clb-new-job-toggle", "plus", "创建算力任务", !p.colab.showCreate, false)
				if newBtn.Clicked() {
					p.colab.showCreate = !p.colab.showCreate
				}
			},
		)
	}

	opsErrorBanner(c, pal, errMsg, func() { p.refreshColab(svc) })
	opsStatusBanner(c, pal, statusMsg)

	// Derive KPI values matching ColabDashboardPage.tsx
	balanceStr := "—"
	hoursSub := "尚未同步云端配额"
	rateStr := "0.00 CU/h"
	if ov.Quota != nil {
		balanceStr = fmt.Sprintf("%.1f CU", ov.Quota.CurrentBalance)
		rateStr = fmt.Sprintf("%.2f CU/h", ov.Quota.ConsumptionRateHourly)
		hoursSub = fmt.Sprintf("预计可用 %.1f 小时", ov.Quota.EstimatedHoursLeft)
	}
	activeJobs, completedJobs, stoppedJobs := 0, 0, 0
	for _, j := range ov.Jobs {
		switch classifyColabJob(j.State) {
		case "active":
			activeJobs++
		case "completed":
			completedJobs++
		default:
			stoppedJobs++
		}
	}
	gpuChainLabel := "G4 → H100 → A100 → L4"
	eligibleSub := "按优先级自动降级抢卡"
	if ov.Quota != nil && len(ov.Quota.EligibleGPUs) > 0 {
		gpuChainLabel = strings.Join(ov.Quota.EligibleGPUs, " → ")
		eligibleSub = fmt.Sprintf("当前账号可用 %d 档 GPU", len(ov.Quota.EligibleGPUs))
	}
	driveCount := 0
	for _, rt := range ov.Runtimes {
		if rt.DriveMounted {
			driveCount++
		}
	}
	driveVal := "自动挂载就绪"
	driveSub := "复用 /content/drive 权重免重下"
	if driveCount > 0 {
		driveVal = fmt.Sprintf("已挂载 (%d 实例)", driveCount)
		driveSub = "持久化模型与产物目录活跃"
	}

	// 4-Column KPI Strip
	ui.Row(c).Key("clb-kpi-strip").WidthPercent(100).Wrap().Gap(10).Children(func() {
		opsStatTileCompact(c, pal, "clb-kpi-cu", "剩余 Compute Units", balanceStr, hoursSub, pal.Orange, compact)
		opsStatTileCompact(c, pal, "clb-kpi-rate", "当前消耗速率", rateStr, fmt.Sprintf("活跃运行时 %d · 进行中任务 %d", len(ov.Runtimes), activeJobs), pal.Blue, compact)
		opsStatTileCompact(c, pal, "clb-kpi-queue", "智能抢卡队列", gpuChainLabel, eligibleSub, pal.Emerald, compact)
		if !compact {
			opsStatTileCompact(c, pal, "clb-kpi-drive", "Google Drive 模型缓存", driveVal, driveSub, pal.Violet, compact)
		}
	})

	renderRuntimesCard := func() {
		opsCardCompact(c, pal, "clb-runtimes-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "lightning", fmt.Sprintf("活跃 GPU 实例 (%d)", len(ov.Runtimes)), "支持实时 nvidia-smi 探活与一键释放停止 CU 计费", compact, func() {
				opsPill(c, pal, "Auto-Guard", pal.EmeraldSoft, pal.Emerald)
				if compact || p.inUnifiedView {
					refBtn := opsButton(c, pal, "clb-refresh-cloud", "refresh", "同步云端状态", false, loading)
					if refBtn.Clicked() {
						p.refreshColab(svc)
					}
				}
				if len(ov.Runtimes) > 0 {
					allBtn := opsDangerButton(c, pal, "clb-unassign-all", "trash", "释放全部运行时", busy)
					if allBtn.Clicked() {
						p.unassignAllColabRuntimes(svc)
					}
				}
			})

			if len(ov.Runtimes) == 0 {
				opsEmptyState(c, pal, "lightning", "当前无在线 GPU 实例", "零 CU 消耗待机中；创建算力任务后将按抢卡队列自动拉起实例")
				return
			}

			ui.Column(c).WidthPercent(100).Gap(9).Children(func() {
				for _, rt := range ov.Runtimes {
					rt := rt
					ui.Column(c).
						Key("clb-rt-"+rt.Endpoint).
						WidthPercent(100).
						MinWidth(0).
						Radius(9).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Padding(11, 12).
						Gap(8).
						Children(func() {
							ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								theme.StatusDot(c, pal.Emerald, 8)
								ui.Text(c, nonEmpty(rt.Accelerator, rt.Name, rt.Endpoint)).FontSize(13).Bold().TextColor(pal.Ink)
								if rt.MachineShape != "" {
									opsPill(c, pal, rt.MachineShape, pal.BlueSoft, pal.Blue)
								}
								if rt.ApproxCUPerHour > 0 {
									opsPill(c, pal, fmt.Sprintf("~%.2f CU/h", rt.ApproxCUPerHour), pal.OrangeSoft, pal.Orange)
								}
								if rt.DriveMounted {
									opsPill(c, pal, "Drive 已挂载", pal.WellBg, pal.Muted)
								}
								if rt.RelayProtected {
									opsPill(c, pal, "防断连保护", pal.EmeraldSoft, pal.Emerald)
								}
							})

							ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, "Endpoint: "+rt.Endpoint).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
								if rt.BoundJobTitle != "" {
									opsPill(c, pal, "绑定任务: "+rt.BoundJobTitle, pal.WellBg, pal.Ink)
								}
								if !compact {
									ui.Box(c).Grow(1)
								}
								ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
									probeBtn := opsButton(c, pal, "clb-probe-"+rt.Endpoint, "activity", "探活 GPU", false, probing)
									if probeBtn.Clicked() {
										p.probeColabRuntime(rt.Endpoint, svc)
									}
									if rt.ColabWebURL != "" && p.cb.OnOpenWebViewer != nil {
										webBtn := opsButton(c, pal, "clb-web-"+rt.Endpoint, "external-link", "打开 Colab", false, false)
										if webBtn.Clicked() {
											p.openWebViewer("Colab Runtime · "+rt.Accelerator, rt.ColabWebURL)
										}
									}
									relBtn := opsDangerButton(c, pal, "clb-rel-"+rt.Endpoint, "x", "释放运行时", busy)
									if relBtn.Clicked() {
										p.unassignColabRuntime(rt.Endpoint, svc)
									}
								})
							})

							if rt.Telemetry != nil {
								tel := rt.Telemetry
								telMinW := float32(190)
								if compact {
									telMinW = 140
								}
								ui.Row(c).WidthPercent(100).Wrap().Gap(10).Children(func() {
									ui.Column(c).Grow(1).MinWidth(telMinW).Gap(4).Children(func() {
										ui.Row(c).WidthPercent(100).MinWidth(0).Gap(4).Children(func() {
											ui.Text(c, nonEmpty(tel.GPUName, "显存 VRAM")).Font("monospace").FontSize(10.5).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
											ui.Text(c, fmt.Sprintf("%.0f/%.0fMB (%.0f%%)", tel.VRAMUsedMB, tel.VRAMTotalMB, tel.VRAMPercent)).Font("monospace").FontSize(10.5).TextColor(pal.Muted).Shrink(0)
										})
										opsProgressBar(c, pal, tel.VRAMPercent, pal.Blue)
									})
									ui.Column(c).Grow(1).MinWidth(telMinW).Gap(4).Children(func() {
										ui.Row(c).WidthPercent(100).MinWidth(0).Gap(4).Children(func() {
											ui.Text(c, "GPU 利用率").Font("monospace").FontSize(10.5).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine()
											ui.Text(c, fmt.Sprintf("%.0f%%", tel.GPUUtilPct)).Font("monospace").FontSize(10.5).Bold().TextColor(pal.Orange).Shrink(0)
										})
										opsProgressBar(c, pal, tel.GPUUtilPct, pal.Orange)
									})
								})
							}
						})
				}
			})
		})
	}

	renderJobsCard := func() {
		opsCardCompact(c, pal, "clb-jobs-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "tasks", "抢卡队列与历史任务", fmt.Sprintf("共 %d 个任务", len(ov.Jobs)), compact, func() {
				opsSegmentedWell(c, pal, "clb-job-tabs", func() {
					for _, jt := range []struct {
						id    string
						label string
					}{
						{"active", fmt.Sprintf("进行中 (%d)", activeJobs)},
						{"completed", fmt.Sprintf("已完成 (%d)", completedJobs)},
						{"stopped", fmt.Sprintf("已拦截 (%d)", stoppedJobs)},
					} {
						jt := jt
						seg := opsSegItem(c, pal, "clb-jtab-"+jt.id, jt.label, jobTab == jt.id)
						if seg.Clicked() {
							p.mu.Lock()
							p.colab.jobTab = jt.id
							p.mu.Unlock()
						}
					}
				})
				if compact || p.inUnifiedView {
					toggle := opsButton(c, pal, "clb-new-job-toggle", "plus", "创建算力任务", !p.colab.showCreate, false)
					if toggle.Clicked() {
						p.colab.showCreate = !p.colab.showCreate
					}
				}
			})

			// Inline NewJobDrawer matching plugins/official/colab-compute/src/NewJobDrawer.tsx
			if p.colab.showCreate {
				p.renderColabNewJobDrawer(c, pal, svc, busy, compact)
			}

			filtered := make([]api.ColabComputeJob, 0, len(ov.Jobs))
			for _, j := range ov.Jobs {
				if classifyColabJob(j.State) == jobTab {
					filtered = append(filtered, j)
				}
			}
			// If current tab is empty but jobs exist on other tabs, show helpful hint
			if len(filtered) == 0 {
				opsEmptyState(c, pal, "tasks", "当前分组暂无算力任务", "点击「创建算力任务」提交 GPU 排队脚本或切换上方任务状态标签")
				return
			}

			ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
				for _, job := range filtered {
					job := job
					cancellable := classifyColabJob(job.State) == "active"
					ui.Column(c).
						Key("clb-job-"+job.ID).
						WidthPercent(100).
						MinWidth(0).
						Radius(8).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Padding(10, 12).
						Gap(6).
						Children(func() {
							ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, nonEmpty(job.Title, job.ID)).FontSize(12.5).Bold().TextColor(pal.Ink).Grow(1).MinWidth(100).SingleLine().Ellipsis("…")
								opsStatusBadge(c, pal, nonEmpty(job.State, "queued"))
								if job.AssignedGPU != "" {
									opsPill(c, pal, job.AssignedGPU, pal.OrangeSoft, pal.Orange)
								}
								if job.Mode != "" {
									opsPill(c, pal, colabModeLabel(job.Mode), pal.WellBg, pal.Muted)
								}
								if job.EstimatedCU > 0 {
									opsPill(c, pal, fmt.Sprintf("~%.1f CU", job.EstimatedCU), pal.BlueSoft, pal.Blue)
								}
								if cancellable {
									cBtn := opsDangerButton(c, pal, "clb-cancel-"+job.ID, "stop", "取消任务", busy)
									if cBtn.Clicked() {
										p.cancelColabJob(job.ID, svc)
									}
								}
							})
							if len(job.GPUPriority) > 0 {
								ui.Text(c, "抢卡链: "+strings.Join(job.GPUPriority, " → ")).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							}
							if job.ProgressPct > 0 || job.StageLabel != "" {
								ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c, nonEmpty(job.StageLabel, "执行中")).FontSize(11).TextColor(pal.Muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
									ui.Text(c, fmt.Sprintf("%d%%", job.ProgressPct)).Font("monospace").FontSize(11).Bold().TextColor(pal.Ink).Shrink(0)
								})
								opsProgressBar(c, pal, float64(job.ProgressPct), pal.Blue)
							}
							if job.LastError != "" {
								ui.Text(c, job.LastError).FontSize(11.5).TextColor(pal.Red).Wrap()
							}
						})
				}
			})
		})
	}

	renderCatalogCard := func() {
		rows := buildColabCatalog(ov)
		opsCardCompact(c, pal, "clb-catalog-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "layers", "GPU 卡池可用性与成本参考", "按账号订阅档位与实时余量动态评估", compact, nil)
			ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
				// Header
				ui.Row(c).WidthPercent(100).Padding(5, 8).Radius(6).Background(pal.WellBg).Gap(6).Children(func() {
					ui.Text(c, "型号").FontSize(10.5).Bold().TextColor(pal.Muted).Width(62).Shrink(0)
					ui.Text(c, "显存").FontSize(10.5).Bold().TextColor(pal.Muted).Width(66).Shrink(0)
					ui.Text(c, "预估速率").FontSize(10.5).Bold().TextColor(pal.Muted).Grow(1).MinWidth(74)
					ui.Text(c, "供需").FontSize(10.5).Bold().TextColor(pal.Muted).Width(68).Shrink(0)
				})
				for _, r := range rows {
					r := r
					scBg, scFg := pal.EmeraldSoft, pal.Emerald
					if r.Tone == "high" {
						scBg, scFg = pal.RedSoft, pal.Red
					} else if r.Tone == "mid" {
						scBg, scFg = pal.AmberSoft, pal.Amber
					}
					ui.Row(c).
						Key("clb-cat-"+r.GPU).
						WidthPercent(100).
						Padding(7, 8).
						Radius(7).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							ui.Row(c).Width(62).Shrink(0).Gap(5).AlignItems(ui.Center).Children(func() {
								theme.StatusDot(c, condColor(r.Eligible, pal.Emerald, pal.Subtle), 6)
								ui.Text(c, r.GPU).Font("monospace").FontSize(12).Bold().TextColor(pal.Ink).SingleLine()
							})
							ui.Text(c, r.VRAM).Font("monospace").FontSize(11).TextColor(pal.Muted).Width(66).Shrink(0).SingleLine()
							ui.Text(c, r.CUHourly).Font("monospace").FontSize(11).TextColor(pal.Ink).Grow(1).MinWidth(74).SingleLine()
							ui.Row(c).Width(68).Shrink(0).Justify(ui.End).Children(func() {
								opsPill(c, pal, r.Scarcity, scBg, scFg)
							})
						})
				}
			})
		})
	}

	renderLiveLogCard := func() {
		opsCardCompact(c, pal, "clb-livelog-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "terminal", "实时执行日志 & 任务遥测", "Colab 运行时探活与任务状态流水", compact, nil)
			logText := strings.Join(liveLog, "\n")
			if strings.TrimSpace(logText) == "" {
				logText = "[colab] 等待云端运行时心跳或任务日志…"
			}
			opsDarkTerminal(c, pal, "clb-live-terminal", logText, condFloat(compact, 140, 210))
		})
	}

	if compact {
		ui.Column(c).WidthPercent(100).MinWidth(0).Gap(10).Children(func() {
			renderRuntimesCard()
			renderJobsCard()
			renderCatalogCard()
		})
		return
	}

	// Authentic 62% / 38% Split Workbench matching ColabDashboardPage.tsx
	ui.Row(c).WidthPercent(100).MinWidth(0).Wrap().Gap(14).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(62).MinWidth(440).Gap(12).Children(func() {
			renderRuntimesCard()
			renderJobsCard()
		})
		ui.Column(c).Grow(38).MinWidth(300).Gap(12).Children(func() {
			renderCatalogCard()
			renderLiveLogCard()
		})
	})
}

func (p *Page) renderColabNewJobDrawer(c *ui.Context, pal theme.Palette, svc ui.Services, busy, compact bool) {
	inputMinW := float32(180)
	if compact {
		inputMinW = 140
	}
	ui.Column(c).
		Key("clb-create-job-form").
		WidthPercent(100).
		MinWidth(0).
		Radius(9).
		Background(pal.WellBg).
		Border(1, pal.BorderStrong).
		Padding(12, 14).
		Gap(10).
		Children(func() {
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(8).Children(func() {
				opsIcon(c, "rocket", 14, pal.Orange)
				ui.Text(c, "新建 Colab GPU 算力任务").FontSize(13).Bold().TextColor(pal.Ink).Grow(1)
				closeBtn := opsButton(c, pal, "clb-drawer-close", "x", "收起", false, false)
				if closeBtn.Clicked() {
					p.colab.showCreate = false
				}
			})

			// 3 Preset Template Cards matching NewJobDrawer.tsx
			ui.Row(c).WidthPercent(100).Wrap().Gap(8).Children(func() {
				for _, tpl := range colabPresets {
					tpl := tpl
					selected := p.colab.newTemplate == tpl.ID
					card := ui.Column(c).
						Key("clb-tpl-"+tpl.ID).
						Grow(1).
						MinWidth(160).
						Radius(8).
						Background(condColor(selected, pal.SelectedBg, pal.CardBg)).
						Border(1, condColor(selected, pal.Orange, pal.Border)).
						Padding(8, 10).
						Gap(3).
						Label(tpl.Title).
						Cursor(ui.CursorPointer)
					card.Children(func() {
						ui.Text(c, tpl.Title).FontSize(12).Bold().TextColor(condColor(selected, pal.Orange, pal.Ink)).SingleLine()
						ui.Text(c, tpl.Desc).FontSize(10.5).TextColor(pal.Muted).Wrap()
					})
					if card.Clicked() {
						p.colab.newTemplate = tpl.ID
						p.colab.newMode = tpl.Mode
						p.colab.newGPUPriority = append([]string(nil), tpl.GPUs...)
						p.colab.newGPUPriorityBuf = strings.Join(tpl.GPUs, ",")
						p.colab.newHighMem = tpl.HighMem
						p.colab.newMountDrive = tpl.Drive
						if strings.TrimSpace(p.colab.newTitleBuf) == "" {
							p.colab.newTitleBuf = tpl.DefTitle
						}
						p.colab.newScriptBuf = tpl.Script
					}
				}
			})

			// Title + Mode Selector
			ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				opsTextInput(c, pal, "clb-job-title", &p.colab.newTitleBuf, "任务标题（如 LoRA 微调 / 视频批量渲染）").Grow(1).MinWidth(inputMinW)
				opsSegmentedWell(c, pal, "clb-mode-well", func() {
					for _, m := range []struct{ id, label string }{
						{"agent_managed", "Agent 托管"},
						{"script", "脚本任务"},
						{"interactive", "交互 Notebook"},
					} {
						m := m
						seg := opsSegItem(c, pal, "clb-mode-"+m.id, m.label, p.colab.newMode == m.id)
						if seg.Clicked() {
							p.colab.newMode = m.id
						}
					}
				})
			})

			// GPU Priority Chain Builder (G4 / H100 / A100 / L4 / T4) + High-RAM / Drive Toggles
			ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "抢卡优先级:").FontSize(11.5).Bold().TextColor(pal.Muted).Shrink(0)
				for _, gpu := range []string{"G4", "H100", "A100", "L4", "T4"} {
					gpu := gpu
					included := containsString(p.colab.newGPUPriority, gpu)
					chip := opsChipButton(c, pal, "clb-gpu-pick-"+gpu, gpu, included)
					if chip.Clicked() {
						if included && len(p.colab.newGPUPriority) > 1 {
							p.colab.newGPUPriority = removeString(p.colab.newGPUPriority, gpu)
						} else if !included {
							p.colab.newGPUPriority = append(p.colab.newGPUPriority, gpu)
						}
						p.colab.newGPUPriorityBuf = strings.Join(p.colab.newGPUPriority, ",")
					}
				}
				hmChip := opsChipButton(c, pal, "clb-highmem", "大内存 High-RAM", p.colab.newHighMem)
				if hmChip.Clicked() {
					p.colab.newHighMem = !p.colab.newHighMem
				}
				drvChip := opsChipButton(c, pal, "clb-drive", "挂载 Google Drive", p.colab.newMountDrive)
				if drvChip.Clicked() {
					p.colab.newMountDrive = !p.colab.newMountDrive
				}
			})

			ui.TextAreaBase(c.Key("clb-job-script"), &p.colab.newScriptBuf).
				WidthPercent(100).
				MinHeight(58).
				MaxHeight(120).
				Padding(7, 9).
				Font("monospace").
				FontSize(11.5).
				TextColor(pal.Ink).
				Placeholder("执行脚本或训练命令（例如 python train.py --epochs 3）").
				PlaceholderColor(pal.Subtle).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Radius(6)

			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(8).Children(func() {
				submitBtn := opsButton(c, pal, "clb-job-submit", "rocket", "提交算力任务", true, busy)
				if submitBtn.Clicked() {
					gpus := append([]string(nil), p.colab.newGPUPriority...)
					if len(gpus) == 0 {
						for _, part := range strings.Split(p.colab.newGPUPriorityBuf, ",") {
							if s := strings.TrimSpace(part); s != "" {
								gpus = append(gpus, s)
							}
						}
					}
					p.createColabJob(map[string]any{
						"title":        nonEmpty(strings.TrimSpace(p.colab.newTitleBuf), "Colab GPU Job"),
						"mode":         nonEmpty(p.colab.newMode, "script"),
						"template":     p.colab.newTemplate,
						"gpu_priority": gpus,
						"script":       strings.TrimSpace(p.colab.newScriptBuf),
						"high_mem":     p.colab.newHighMem,
						"mount_drive":  p.colab.newMountDrive,
					}, svc)
					p.colab.newTitleBuf = ""
					p.colab.newScriptBuf = ""
					p.colab.showCreate = false
				}
				ui.Text(c, "顺序: "+strings.Join(p.colab.newGPUPriority, " → ")).Font("monospace").FontSize(11).TextColor(pal.Muted)
			})
		})
}

func buildColabCatalog(ov api.ColabOverview) []colabCatalogRow {
	eligibleSet := make(map[string]bool)
	if ov.Quota != nil {
		for _, g := range ov.Quota.EligibleGPUs {
			eligibleSet[strings.ToUpper(strings.TrimSpace(g))] = true
		}
	}
	if len(ov.Catalog) > 0 {
		out := make([]colabCatalogRow, 0, len(ov.Catalog))
		for _, item := range ov.Catalog {
			gpu := nonEmpty(mapString(item, "gpu", "accelerator", "name"), "GPU")
			vram := nonEmpty(mapString(item, "vram", "memory"), "—")
			cu := nonEmpty(mapString(item, "cu_hourly", "approx_cu_per_hour"), "—")
			if cu != "—" && !strings.Contains(cu, "CU") {
				cu = "~" + cu + " CU/h"
			}
			sc := nonEmpty(mapString(item, "scarcity", "availability"), "可用")
			tone := "low"
			if strings.Contains(sc, "稀缺") || strings.Contains(sc, "紧缺") || strings.Contains(strings.ToLower(sc), "scarce") {
				tone = "high"
			} else if strings.Contains(sc, "抢手") || strings.Contains(strings.ToLower(sc), "medium") {
				tone = "mid"
			}
			out = append(out, colabCatalogRow{
				GPU:      gpu,
				VRAM:     vram,
				CUHourly: cu,
				Scarcity: sc,
				Tone:     tone,
				Eligible: len(eligibleSet) == 0 || eligibleSet[strings.ToUpper(gpu)],
			})
		}
		return out
	}
	out := make([]colabCatalogRow, len(defaultColabCatalog))
	for i, r := range defaultColabCatalog {
		r.Eligible = len(eligibleSet) == 0 || eligibleSet[strings.ToUpper(r.GPU)]
		out[i] = r
	}
	return out
}

func classifyColabJob(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "", "queued", "acquiring", "running", "syncing":
		return "active"
	case "completed", "success", "done":
		return "completed"
	default:
		return "stopped"
	}
}

func colabModeLabel(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "agent_managed":
		return "Agent 托管"
	case "interactive":
		return "交互 Notebook"
	case "script":
		return "脚本"
	default:
		return mode
	}
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(s, target) {
			return true
		}
	}
	return false
}

func removeString(list []string, target string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if !strings.EqualFold(s, target) {
			out = append(out, s)
		}
	}
	return out
}
