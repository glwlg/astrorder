package ops

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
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

	// Confirmation guards for dangerous GPU release / cancel operations
	confirmUnassignEndpoint string
	confirmUnassignAll      bool
	confirmCancelJobID      string
	clearCreatePending      bool

	// UI-thread form buffers (matching NewJobDrawer.tsx)
	showCreate        bool
	newTitleBuf       string
	newMode           string // "script" | "agent_managed" | "interactive"
	newTemplate       string // "minimax_h3" | "small_model" | "custom"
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
		ID:       "minimax_h3",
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
		ID:       "small_model",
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
		ID:       "custom",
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

func (p *Page) loadColab(refresh bool) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.colab.loading = true
	p.colab.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) refreshColab() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.colab.loading = true
	p.colab.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) probeColabRuntime(endpoint string) {
	if p.client == nil || endpoint == "" {
		return
	}
	p.mu.Lock()
	p.colab.probing = true
	p.colab.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) unassignColabRuntime(endpoint string) {
	if p.client == nil || endpoint == "" {
		return
	}
	p.mu.Lock()
	p.colab.busy = true
	p.colab.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) unassignAllColabRuntimes() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.colab.busy = true
	p.colab.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) createColabJob(payload map[string]any) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.colab.busy = true
	p.colab.err = ""
	p.mu.Unlock()
	p.notify()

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
			p.colab.clearCreatePending = true
			p.colab.showCreate = false
			p.colab.status = "已提交 Colab 任务：" + nonEmpty(job.Title, job.ID)
			p.appendColabLogLocked(fmt.Sprintf("[job:%s] 入队成功 (%s · %s)", job.ID, nonEmpty(job.Title, job.ID), nonEmpty(job.State, "queued")))
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("Colab 算力任务已入队", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) cancelColabJob(jobID string) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.colab.busy = true
	p.colab.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) renderColab(pal theme.Palette) {
	p.mu.Lock()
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
	confirmEndpoint := p.colab.confirmUnassignEndpoint
	confirmAll := p.colab.confirmUnassignAll
	confirmCancelID := p.colab.confirmCancelJobID
	showCreate := p.colab.showCreate
	clearCreate := p.colab.clearCreatePending
	p.colab.clearCreatePending = false
	p.mu.Unlock()

	if clearCreate {
		p.colab.newTitleBuf = ""
		p.colab.newScriptBuf = ""
	}

	compact := p.isCompact()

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
			pal, "clb-hero-header", "compute", "lightning",
			"Colab 算力台",
			"云端 GPU 智能抢卡队列、Compute Units 实时预算护栏与防断连自动释放",
			func() {
				opsPill(pal, tierLabel, pal.OrangeSoft, pal.Orange)
				ui.Row().Style(style.Padding(2, 8), style.Gap(5), style.Radius(99), style.Background(acctBg), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					theme.StatusDot(acctFg, 6)
					ui.Text(acctLabel).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(acctFg), style.SingleLine(true))
				})
			},
			func() {
				if loading {
					theme.LiveSpinner(pal, 14)
				}
				refBtn := opsButton(pal, "clb-refresh-cloud", "refresh", "同步云端状态", false, loading)
				refBtn.OnClick(func() {
					p.refreshColab()
				})
				newBtn := opsButton(pal, "clb-new-job-toggle", "plus", "创建算力任务", !showCreate, false)
				newBtn.OnClick(func() {
					p.mu.Lock()
					p.colab.showCreate = !p.colab.showCreate
					p.mu.Unlock()
					p.bump()
				})
			},
		)
	}

	opsErrorBanner(pal, errMsg, func() { p.refreshColab() })
	opsStatusBanner(pal, statusMsg)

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
	ui.Row().Key("clb-kpi-strip").Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10)).Children(func() {
		opsStatTileCompact(pal, "clb-kpi-cu", "剩余 Compute Units", balanceStr, hoursSub, pal.Orange, compact)
		opsStatTileCompact(pal, "clb-kpi-rate", "当前消耗速率", rateStr, fmt.Sprintf("活跃运行时 %d · 进行中任务 %d", len(ov.Runtimes), activeJobs), pal.Blue, compact)
		opsStatTileCompact(pal, "clb-kpi-queue", "智能抢卡队列", gpuChainLabel, eligibleSub, pal.Emerald, compact)
		if !compact {
			opsStatTileCompact(pal, "clb-kpi-drive", "Google Drive 模型缓存", driveVal, driveSub, pal.Violet, compact)
		}
	})

	renderRuntimesCard := func() {
		opsCardCompact(pal, "clb-runtimes-card", compact, func() {
			opsSectionHeaderCompact(pal, "lightning", fmt.Sprintf("活跃 GPU 实例 (%d)", len(ov.Runtimes)), "支持实时 nvidia-smi 探活与一键释放停止 CU 计费", compact, func() {
				opsPill(pal, "Auto-Guard", pal.EmeraldSoft, pal.Emerald)
				if compact || p.inUnifiedView {
					refBtn := opsButton(pal, "clb-refresh-cloud", "refresh", "同步云端状态", false, loading)
					refBtn.OnClick(func() {
						p.refreshColab()
					})
				}
				if len(ov.Runtimes) > 0 {
					allBtn := opsDangerButton(pal, "clb-unassign-all", "trash", "释放全部运行时", busy)
					allBtn.OnClick(func() {
						p.mu.Lock()
						p.colab.confirmUnassignAll = true
						p.colab.confirmUnassignEndpoint = ""
						p.mu.Unlock()
						p.bump()
					})
				}
			})

			if confirmAll && len(ov.Runtimes) > 0 {
				ui.Row().
					Key("clb-unassign-all-confirm").
					Style(style.Width(style.Percent(100)), style.Wrap(true), style.Radius(8), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red), style.Padding(8, 10), style.Gap(8), style.Align(style.Center)).
					Children(func() {
						opsIcon("alert-triangle", 13, pal.Red)
						ui.Text(fmt.Sprintf("确认立即释放全部 %d 个活跃 GPU 运行时？未落盘训练状态将丢失。", len(ov.Runtimes))).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Red), style.Grow(1))
						cBtn := opsButton(pal, "clb-unassign-all-cancel", "x", "取消", false, false)
						cBtn.OnClick(func() {
							p.mu.Lock()
							p.colab.confirmUnassignAll = false
							p.mu.Unlock()
							p.bump()
						})
						okBtn := opsDangerButton(pal, "clb-unassign-all-ok", "trash", "确认释放全部", busy)
						okBtn.OnClick(func() {
							p.mu.Lock()
							p.colab.confirmUnassignAll = false
							p.mu.Unlock()
							p.unassignAllColabRuntimes()
						})
					})
			}

			if len(ov.Runtimes) == 0 {
				opsEmptyState(pal, "lightning", "当前无在线 GPU 实例", "零 CU 消耗待机中；创建算力任务后将按抢卡队列自动拉起实例")
				return
			}

			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(9)).Children(func() {
				for _, rt := range ov.Runtimes {
					rt := rt
					ui.Column().
						Key("clb-rt-"+rt.Endpoint).
						Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(9), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(11, 12), style.Gap(8)).
						Children(func() {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
								theme.StatusDot(pal.Emerald, 8)
								ui.Text(nonEmpty(rt.Accelerator, rt.Name, rt.Endpoint)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
								if rt.MachineShape != "" {
									opsPill(pal, rt.MachineShape, pal.BlueSoft, pal.Blue)
								}
								if rt.ApproxCUPerHour > 0 {
									opsPill(pal, fmt.Sprintf("~%.2f CU/h", rt.ApproxCUPerHour), pal.OrangeSoft, pal.Orange)
								}
								if rt.DriveMounted {
									opsPill(pal, "Drive 已挂载", pal.WellBg, pal.Muted)
								}
								if rt.RelayProtected {
									opsPill(pal, "防断连保护", pal.EmeraldSoft, pal.Emerald)
								}
							})

							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
								ui.Text("Endpoint: "+rt.Endpoint).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
								if rt.BoundJobTitle != "" {
									opsPill(pal, "绑定任务: "+rt.BoundJobTitle, pal.WellBg, pal.Ink)
								}
								if !compact {
									ui.Box().Style(style.Grow(1))
								}
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
									probeBtn := opsButton(pal, "clb-probe-"+rt.Endpoint, "activity", "探活 GPU", false, probing)
									probeBtn.OnClick(func() {
										p.probeColabRuntime(rt.Endpoint)
									})
									if rt.ColabWebURL != "" && p.cb.OnOpenWebViewer != nil {
										webBtn := opsButton(pal, "clb-web-"+rt.Endpoint, "external-link", "打开 Colab", false, false)
										webBtn.OnClick(func() {
											p.openWebViewer("Colab Runtime · "+rt.Accelerator, rt.ColabWebURL)
										})
									}
									relBtn := opsDangerButton(pal, "clb-rel-"+rt.Endpoint, "x", "释放运行时", busy)
									relBtn.OnClick(func() {
										p.mu.Lock()
										p.colab.confirmUnassignEndpoint = rt.Endpoint
										p.colab.confirmUnassignAll = false
										p.mu.Unlock()
										p.bump()
									})
								})
							})
							if confirmEndpoint == rt.Endpoint {
								ui.Row().
									Key("clb-rel-confirm-"+rt.Endpoint).
									Style(style.Width(style.Percent(100)), style.Wrap(true), style.Radius(7), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red), style.Padding(7, 10), style.Gap(8), style.Align(style.Center)).
									Children(func() {
										ui.Text("确认释放 GPU 实例 "+nonEmpty(rt.Accelerator, rt.Endpoint)+" 并终止当前算力会话？").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Red), style.Grow(1))
										cBtn := opsButton(pal, "clb-rel-cancel-"+rt.Endpoint, "x", "取消", false, false)
										cBtn.OnClick(func() {
											p.mu.Lock()
											p.colab.confirmUnassignEndpoint = ""
											p.mu.Unlock()
											p.bump()
										})
										okBtn := opsDangerButton(pal, "clb-rel-ok-"+rt.Endpoint, "x", "确认释放运行时", busy)
										okBtn.OnClick(func() {
											p.mu.Lock()
											p.colab.confirmUnassignEndpoint = ""
											p.mu.Unlock()
											p.unassignColabRuntime(rt.Endpoint)
										})
									})
							}

							if rt.Telemetry != nil {
								tel := rt.Telemetry
								telMinW := float32(190)
								if compact {
									telMinW = 140
								}
								ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10)).Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(telMinW), style.Gap(4)).Children(func() {
										ui.Row().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(4)).Children(func() {
											ui.Text(nonEmpty(tel.GPUName, "显存 VRAM")).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
											ui.Textf("%.0f/%.0fMB (%.0f%%)", tel.VRAMUsedMB, tel.VRAMTotalMB, tel.VRAMPercent).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.NoShrink(true))
										})
										opsProgressBar(pal, tel.VRAMPercent, pal.Blue)
									})
									ui.Column().Style(style.Grow(1), style.MinWidth(telMinW), style.Gap(4)).Children(func() {
										ui.Row().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(4)).Children(func() {
											ui.Text("GPU 利用率").Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
											ui.Textf("%.0f%%", tel.GPUUtilPct).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(pal.Orange), style.NoShrink(true))
										})
										opsProgressBar(pal, tel.GPUUtilPct, pal.Orange)
									})
								})
							}
						})
				}
			})
		})
	}

	renderJobsCard := func() {
		opsCardCompact(pal, "clb-jobs-card", compact, func() {
			opsSectionHeaderCompact(pal, "tasks", "抢卡队列与历史任务", fmt.Sprintf("共 %d 个任务", len(ov.Jobs)), compact, func() {
				opsSegmentedWell(pal, "clb-job-tabs", func() {
					for _, jt := range []struct {
						id    string
						label string
					}{
						{"active", fmt.Sprintf("进行中 (%d)", activeJobs)},
						{"completed", fmt.Sprintf("已完成 (%d)", completedJobs)},
						{"stopped", fmt.Sprintf("已拦截 (%d)", stoppedJobs)},
					} {
						jt := jt
						seg := opsSegItem(pal, "clb-jtab-"+jt.id, jt.label, jobTab == jt.id)
						seg.OnClick(func() {
							p.mu.Lock()
							p.colab.jobTab = jt.id
							p.mu.Unlock()
							p.bump()
						})
					}
				})
				if compact || p.inUnifiedView {
					toggle := opsButton(pal, "clb-new-job-toggle", "plus", "创建算力任务", !showCreate, false)
					toggle.OnClick(func() {
						p.mu.Lock()
						p.colab.showCreate = !p.colab.showCreate
						p.mu.Unlock()
						p.bump()
					})
				}
			})

			// Inline NewJobDrawer matching plugins/official/colab-compute/src/NewJobDrawer.tsx
			if showCreate {
				p.renderColabNewJobDrawer(pal, busy, compact)
			}

			filtered := make([]api.ColabComputeJob, 0, len(ov.Jobs))
			for _, j := range ov.Jobs {
				if classifyColabJob(j.State) == jobTab {
					filtered = append(filtered, j)
				}
			}
			// If current tab is empty but jobs exist on other tabs, show helpful hint
			if len(filtered) == 0 {
				opsEmptyState(pal, "tasks", "当前分组暂无算力任务", "点击「创建算力任务」提交 GPU 排队脚本或切换上方任务状态标签")
				return
			}

			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				for _, job := range filtered {
					job := job
					cancellable := classifyColabJob(job.State) == "active"
					ui.Column().
						Key("clb-job-"+job.ID).
						Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(10, 12), style.Gap(6)).
						Children(func() {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
								ui.Text(nonEmpty(job.Title, job.ID)).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(100), style.SingleLine(true), style.Ellipsis("…"))
								opsStatusBadge(pal, nonEmpty(job.State, "queued"))
								if job.AssignedGPU != "" {
									opsPill(pal, job.AssignedGPU, pal.OrangeSoft, pal.Orange)
								}
								if job.Mode != "" {
									opsPill(pal, colabModeLabel(job.Mode), pal.WellBg, pal.Muted)
								}
								if job.EstimatedCU > 0 {
									opsPill(pal, fmt.Sprintf("~%.1f CU", job.EstimatedCU), pal.BlueSoft, pal.Blue)
								}
								if cancellable {
									cBtn := opsDangerButton(pal, "clb-cancel-"+job.ID, "stop", "取消任务", busy)
									cBtn.OnClick(func() {
										p.mu.Lock()
										p.colab.confirmCancelJobID = job.ID
										p.mu.Unlock()
										p.bump()
									})
								}
							})
							if confirmCancelID == job.ID && cancellable {
								ui.Row().
									Key("clb-cancel-confirm-"+job.ID).
									Style(style.Width(style.Percent(100)), style.Wrap(true), style.Radius(7), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red), style.Padding(7, 10), style.Gap(8), style.Align(style.Center)).
									Children(func() {
										ui.Text("确认中止任务「"+nonEmpty(job.Title, job.ID)+"」并释放其绑定 GPU？").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Red), style.Grow(1))
										noBtn := opsButton(pal, "clb-cancel-no-"+job.ID, "x", "暂不取消", false, false)
										noBtn.OnClick(func() {
											p.mu.Lock()
											p.colab.confirmCancelJobID = ""
											p.mu.Unlock()
											p.bump()
										})
										okBtn := opsDangerButton(pal, "clb-cancel-ok-"+job.ID, "stop", "确认取消任务", busy)
										okBtn.OnClick(func() {
											p.mu.Lock()
											p.colab.confirmCancelJobID = ""
											p.mu.Unlock()
											p.cancelColabJob(job.ID)
										})
									})
							}
							if len(job.GPUPriority) > 0 {
								ui.Text("抢卡链: "+strings.Join(job.GPUPriority, " → ")).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
							if job.ProgressPct > 0 || job.StageLabel != "" {
								ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Text(nonEmpty(job.StageLabel, "执行中")).Style(style.FontSize(11), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									ui.Textf("%d%%", job.ProgressPct).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.NoShrink(true))
								})
								opsProgressBar(pal, float64(job.ProgressPct), pal.Blue)
							}
							if job.LastError != "" {
								ui.Text(job.LastError).Style(style.FontSize(11.5), style.TextColor(pal.Red))
							}
						})
				}
			})
		})
	}

	renderCatalogCard := func() {
		rows := buildColabCatalog(ov)
		opsCardCompact(pal, "clb-catalog-card", compact, func() {
			opsSectionHeaderCompact(pal, "layers", "GPU 卡池可用性与成本参考", "按账号订阅档位与实时余量动态评估", compact, nil)
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
				// Header
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(5, 8), style.Radius(6), style.Background(pal.WellBg), style.Gap(6)).Children(func() {
					ui.Text("型号").Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(62), style.NoShrink(true))
					ui.Text("显存").Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(66), style.NoShrink(true))
					ui.Text("预估速率").Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(74))
					ui.Text("供需").Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(68), style.NoShrink(true))
				})
				for _, r := range rows {
					r := r
					scBg, scFg := pal.EmeraldSoft, pal.Emerald
					if r.Tone == "high" {
						scBg, scFg = pal.RedSoft, pal.Red
					} else if r.Tone == "mid" {
						scBg, scFg = pal.AmberSoft, pal.Amber
					}
					ui.Row().
						Key("clb-cat-"+r.GPU).
						Style(style.Width(style.Percent(100)), style.Padding(7, 8), style.Radius(7), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(6), style.Align(style.Center)).
						Children(func() {
							ui.Row().Style(style.Width(62), style.NoShrink(true), style.Gap(5), style.Align(style.Center)).Children(func() {
								theme.StatusDot(condColor(r.Eligible, pal.Emerald, pal.Subtle), 6)
								ui.Text(r.GPU).Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
							})
							ui.Text(r.VRAM).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.Width(66), style.NoShrink(true), style.SingleLine(true))
							ui.Text(r.CUHourly).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(74), style.SingleLine(true))
							ui.Row().Style(style.Width(68), style.NoShrink(true), style.Justify(style.End)).Children(func() {
								opsPill(pal, r.Scarcity, scBg, scFg)
							})
						})
				}
			})
		})
	}

	renderLiveLogCard := func() {
		opsCardCompact(pal, "clb-livelog-card", compact, func() {
			opsSectionHeaderCompact(pal, "terminal", "实时执行日志 & 任务遥测", "Colab 运行时探活与任务状态流水", compact, nil)
			logText := strings.Join(liveLog, "\n")
			if strings.TrimSpace(logText) == "" {
				logText = "[colab] 等待云端运行时心跳或任务日志…"
			}
			opsDarkTerminal(pal, "clb-live-terminal", logText, condFloat(compact, 140, 210))
		})
	}

	if compact {
		ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(10)).Children(func() {
			renderRuntimesCard()
			renderJobsCard()
			renderCatalogCard()
		})
		return
	}

	// Authentic 62% / 38% Split Workbench matching ColabDashboardPage.tsx
	ui.Row().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Wrap(true), style.Gap(14), style.Align(style.Start)).Children(func() {
		ui.Column().Style(style.Grow(62), style.MinWidth(440), style.Gap(12)).Children(func() {
			renderRuntimesCard()
			renderJobsCard()
		})
		ui.Column().Style(style.Grow(38), style.MinWidth(300), style.Gap(12)).Children(func() {
			renderCatalogCard()
			renderLiveLogCard()
		})
	})
}

func (p *Page) renderColabNewJobDrawer(pal theme.Palette, busy, compact bool) {
	inputMinW := float32(180)
	if compact {
		inputMinW = 140
	}
	ui.Column().
		Key("clb-create-job-form").
		Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(9), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong), style.Padding(12, 14), style.Gap(10)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				opsIcon("rocket", 14, pal.Orange)
				ui.Text("新建 Colab GPU 算力任务").Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
				closeBtn := opsButton(pal, "clb-drawer-close", "x", "收起", false, false)
				closeBtn.OnClick(func() {
					p.mu.Lock()
					p.colab.showCreate = false
					p.mu.Unlock()
					p.bump()
				})
			})

			// 3 Preset Template Cards matching NewJobDrawer.tsx
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8)).Children(func() {
				for _, tpl := range colabPresets {
					tpl := tpl
					selected := p.colab.newTemplate == tpl.ID
					card := ui.Column().
						Key("clb-tpl-"+tpl.ID).
						Style(style.Grow(1), style.MinWidth(160), style.Radius(8), style.Background(condColor(selected, pal.SelectedBg, pal.CardBg)), style.BorderWidth(1), style.BorderColor(condColor(selected, pal.Orange, pal.Border)), style.Padding(8, 10), style.Gap(3), style.Cursor(style.CursorPointer)).Label(tpl.Title)

					card.Children(func() {
						ui.Text(tpl.Title).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(condColor(selected, pal.Orange, pal.Ink)), style.SingleLine(true))
						ui.Text(tpl.Desc).Style(style.FontSize(10.5), style.TextColor(pal.Muted))
					})
					card.OnClick(func() {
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
						p.bump()
					})
				}
			})

			// Title + Mode Selector
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				opsTextInput(pal, "clb-job-title", &p.colab.newTitleBuf, "任务标题（如 LoRA 微调 / 视频批量渲染）").Style(style.Grow(1), style.MinWidth(inputMinW))
				opsSegmentedWell(pal, "clb-mode-well", func() {
					for _, m := range []struct{ id, label string }{
						{"agent_managed", "Agent 托管"},
						{"script", "脚本任务"},
						{"interactive", "交互 Notebook"},
					} {
						m := m
						seg := opsSegItem(pal, "clb-mode-"+m.id, m.label, p.colab.newMode == m.id)
						seg.OnClick(func() {
							p.colab.newMode = m.id
							p.bump()
						})
					}
				})
			})

			// GPU Priority Chain Builder (G4 / H100 / A100 / L4 / T4) + High-RAM / Drive Toggles
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text("抢卡优先级:").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.NoShrink(true))
				for _, gpu := range []string{"G4", "H100", "A100", "L4", "T4"} {
					gpu := gpu
					included := containsString(p.colab.newGPUPriority, gpu)
					chip := opsChipButton(pal, "clb-gpu-pick-"+gpu, gpu, included)
					chip.OnClick(func() {
						if included && len(p.colab.newGPUPriority) > 1 {
							p.colab.newGPUPriority = removeString(p.colab.newGPUPriority, gpu)
						} else if !included {
							p.colab.newGPUPriority = append(p.colab.newGPUPriority, gpu)
						}
						p.colab.newGPUPriorityBuf = strings.Join(p.colab.newGPUPriority, ",")
						p.bump()
					})
				}
				hmChip := opsChipButton(pal, "clb-highmem", "大内存 High-RAM", p.colab.newHighMem)
				hmChip.OnClick(func() {
					p.colab.newHighMem = !p.colab.newHighMem
					p.bump()
				})
				drvChip := opsChipButton(pal, "clb-drive", "挂载 Google Drive", p.colab.newMountDrive)
				drvChip.OnClick(func() {
					p.colab.newMountDrive = !p.colab.newMountDrive
					p.bump()
				})
			})

			opsTextArea(
				pal, "clb-job-script", &p.colab.newScriptBuf,
				"执行脚本或训练命令（例如 python train.py --epochs 3）",
				style.Width(style.Percent(100)), style.MinHeight(58), style.MaxHeight(120), style.Padding(7, 9), style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Radius(6),
			)

			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				submitBtn := opsButton(pal, "clb-job-submit", "rocket", "提交算力任务", true, busy)
				submitBtn.OnClick(func() {
					gpus := append([]string(nil), p.colab.newGPUPriority...)
					if len(gpus) == 0 {
						for _, part := range strings.Split(p.colab.newGPUPriorityBuf, ",") {
							if s := strings.TrimSpace(part); s != "" {
								gpus = append(gpus, s)
							}
						}
					}
					payload := map[string]any{
						"title":        nonEmpty(strings.TrimSpace(p.colab.newTitleBuf), "Colab GPU Job"),
						"mode":         nonEmpty(p.colab.newMode, "script"),
						"template":     nonEmpty(p.colab.newTemplate, "custom"),
						"gpu_priority": gpus,
						"script":       strings.TrimSpace(p.colab.newScriptBuf),
						"high_mem":     p.colab.newHighMem,
						"mount_drive":  p.colab.newMountDrive,
					}
					p.createColabJob(payload)
				})
				ui.Text("顺序: "+strings.Join(p.colab.newGPUPriority, " → ")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted))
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
			accID := nonEmpty(mapString(item, "id", "gpu", "accelerator"), "GPU")
			gpu := nonEmpty(mapString(item, "id", "gpu", "accelerator", "label", "name"), "GPU")
			vram := nonEmpty(mapString(item, "vram_label", "vram", "memory"), "—")
			cu := nonEmpty(mapString(item, "approx_cu_per_hour", "cu_hourly"), "—")
			if cu != "—" && !strings.Contains(cu, "CU") {
				cu = "~" + cu + " CU/h"
			}
			scRaw := strings.ToLower(strings.TrimSpace(mapString(item, "scarcity", "availability")))
			scLabel := nonEmpty(mapString(item, "scarcity_label"), mapString(item, "scarcity", "availability"), "可用")
			tone := "low"
			switch scRaw {
			case "extreme", "high":
				tone = "high"
				if scLabel == scRaw {
					if scRaw == "extreme" {
						scLabel = "极难抢"
					} else {
						scLabel = "紧俏"
					}
				}
			case "medium", "mid":
				tone = "mid"
				if scLabel == scRaw {
					scLabel = "较紧"
				}
			case "low":
				tone = "low"
				if scLabel == scRaw {
					scLabel = "充裕"
				}
			default:
				if strings.Contains(scLabel, "稀缺") || strings.Contains(scLabel, "紧缺") || strings.Contains(scLabel, "紧俏") || strings.Contains(scLabel, "极难抢") || strings.Contains(scRaw, "scarce") {
					tone = "high"
				} else if strings.Contains(scLabel, "抢手") || strings.Contains(scLabel, "较紧") {
					tone = "mid"
				}
			}
			eligible := len(eligibleSet) == 0 || eligibleSet[strings.ToUpper(accID)]
			if rawElig, ok := item["eligible"].(bool); ok {
				eligible = rawElig
			}
			out = append(out, colabCatalogRow{
				GPU:      gpu,
				VRAM:     vram,
				CUHourly: cu,
				Scarcity: scLabel,
				Tone:     tone,
				Eligible: eligible,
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
