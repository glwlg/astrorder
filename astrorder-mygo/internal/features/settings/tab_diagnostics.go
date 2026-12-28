package settings

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type diagnosticsTabState struct {
	window           string // "1h" | "6h" | "24h"
	summary          api.ClientPerfSummary
	dashboard        map[string]any
	lastCopiedReport string
	showReportText   bool
}

func (p *Page) initDiagnosticsDefaults() {
	p.diagnostics = diagnosticsTabState{
		window:    "6h",
		dashboard: map[string]any{},
	}
}

func (p *Page) loadDiagnosticsAsync(svc ui.Services) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var (
			sum    api.ClientPerfSummary
			sumErr error
			dash   map[string]any
		)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			sum, sumErr = p.client.GetClientPerfSummary(ctx, 25)
		}()
		go func() {
			defer wg.Done()
			dash, _ = p.client.GetClientPerfDashboard(ctx)
		}()
		wg.Wait()

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabDiagnostics] = false
		if sumErr != nil && dash == nil {
			p.inbox.tabErr[state.SettingsTabDiagnostics] = "加载服务端性能遥测失败：" + sumErr.Error()
		} else {
			if sumErr == nil {
				p.inbox.diagSummary = sum
				p.inbox.hasDiagSummary = true
			}
			if dash != nil {
				p.inbox.diagDashboard = dash
				p.inbox.hasDiagDashboard = true
			}
			delete(p.inbox.tabErr, state.SettingsTabDiagnostics)
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) drainDiagnosticsLocked() {
	if p.inbox.hasDiagSummary {
		p.inbox.hasDiagSummary = false
		p.diagnostics.summary = p.inbox.diagSummary
	}
	if p.inbox.hasDiagDashboard {
		p.inbox.hasDiagDashboard = false
		p.diagnostics.dashboard = p.inbox.diagDashboard
	}
}

func calcJankPercent(snap perf.Snapshot) float64 {
	if snap.FrameCount <= 0 {
		return 0
	}
	return float64(snap.Jank16ms) * 100.0 / float64(snap.FrameCount)
}

// BuildDiagnosticsMarkdown generates a crisp Markdown diagnostic report combining
// live MyGo native perf metrics and backend telemetry self-check summary.
func (p *Page) BuildDiagnosticsMarkdown(snap perf.Snapshot) string {
	jankPct := calcJankPercent(snap)
	var b strings.Builder
	b.WriteString("# 星序 MyGo 性能与诊断报告\n\n")
	b.WriteString(fmt.Sprintf("- **采样时间**: %s\n", snap.SampledAt.Format(time.RFC3339)))
	b.WriteString(fmt.Sprintf("- **观察窗口**: %s\n", firstNonEmpty(p.diagnostics.window, "6h")))
	b.WriteString(fmt.Sprintf("- **构建目标**: %s (%s/%s)\n", BuildTargetLabel(), runtime.GOOS, runtime.GOARCH))
	b.WriteString("\n## MyGo 原生引擎遥测\n")
	b.WriteString("| 指标 | 数值 |\n|---|---|\n")
	b.WriteString(fmt.Sprintf("| 采样帧数 | %d |\n", snap.FrameCount))
	b.WriteString(fmt.Sprintf("| Frame P50 | %.1f ms |\n", snap.FrameP50Ms))
	b.WriteString(fmt.Sprintf("| Frame P95 | %.1f ms |\n", snap.FrameP95Ms))
	b.WriteString(fmt.Sprintf("| Frame Max | %.1f ms |\n", snap.FrameMaxMs))
	b.WriteString(fmt.Sprintf("| Jank (>16.7ms) | %.1f%% (%d 帧, 严重 >50ms: %d) |\n", jankPct, snap.Jank16ms, snap.Severe50ms))
	b.WriteString(fmt.Sprintf("| WorkingSet 内存 | %.1f MB (Private %.1f MB) |\n", snap.WorkingSetMB, snap.PrivateMB))
	b.WriteString(fmt.Sprintf("| Go Heap | %.1f MB (Inuse %.1f MB) |\n", snap.GoHeapMB, snap.GoHeapInuseMB))
	b.WriteString(fmt.Sprintf("| Goroutines | %d |\n", snap.Goroutines))

	b.WriteString("\n## 服务端性能自检摘要\n")
	b.WriteString(fmt.Sprintf("- **在线客户端数**: %d\n", p.diagnostics.summary.ClientCount))
	if p.diagnostics.summary.UpdatedAt != "" {
		b.WriteString(fmt.Sprintf("- **遥测更新时间**: %s\n", p.diagnostics.summary.UpdatedAt))
	}
	if grade := mapString(mapSubMap(p.diagnostics.dashboard, "health"), "grade"); grade != "" {
		b.WriteString(fmt.Sprintf("- **健康评级**: %s\n", grade))
	}
	if fps, ok := mapFloat(p.diagnostics.dashboard, "fps_avg"); ok {
		b.WriteString(fmt.Sprintf("- **平均帧率**: %.1f FPS\n", fps))
	}
	return b.String()
}

func (p *Page) renderDiagnosticsTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	snap := p.collector.Snapshot()
	jankPct := calcJankPercent(snap)
	busy, _, _ := p.tabMeta(state.SettingsTabDiagnostics)
	st := tokensFor(pal)

	// 1:1 WebView heading (PerfTelemetryPanel.tsx)
	settingsPageHeading(c, pal, "诊断与性能", "只读聚合本机客户端性能遥测与服务端请求日志，快速定位卡顿与慢接口", busy, func() {
		if next, changed := braunSegmented(c, pal, "diag-window-seg", []segOption{
			{Value: "1h", Label: "1h"},
			{Value: "6h", Label: "6h"},
			{Value: "24h", Label: "24h"},
		}, p.diagnostics.window); changed {
			p.diagnostics.window = next
			p.ensureTabLoaded(state.SettingsTabDiagnostics, svc, true)
		}
		if braunButton(c, pal, "diag-refresh-btn", btnSecondary, "refresh", "刷新", busy).Clicked() {
			p.ensureTabLoaded(state.SettingsTabDiagnostics, svc, true)
		}
		if braunButton(c, pal, "diag-reset-server", btnDanger, "trash", "清空遥测", p.client == nil).Clicked() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := p.client.ResetClientPerf(ctx); err != nil {
					p.setTabStatus(state.SettingsTabDiagnostics, "清空服务端遥测失败："+err.Error(), "")
				} else {
					p.setTabStatus(state.SettingsTabDiagnostics, "", "已清空服务端性能遥测记录")
					p.loadDiagnosticsAsync(svc)
				}
				svc.Invalidate()
			}()
		}
	})

	// Health Status Banner (matching PerfTelemetryPanel.tsx)
	healthTitle := "运行状态健康"
	healthDesc := fmt.Sprintf("当前帧率与内存表现平稳（窗口 %s · 采样 %d 帧）。", p.diagnostics.window, snap.FrameCount)
	healthDot := st.okFg
	healthBg := st.okBg
	healthBorder := st.okBorder
	if snap.FrameP95Ms >= 33.0 || jankPct >= 10.0 {
		healthTitle = "检测到明显帧耗时波动"
		healthDesc = fmt.Sprintf("P95 %.1fms · Jank %.1f%%，建议复制 Markdown 报告定位瓶颈。", snap.FrameP95Ms, jankPct)
		healthDot = st.dangerFg
		healthBg = st.dangerBg
		healthBorder = st.dangerBorder
	} else if snap.FrameP95Ms >= 16.7 || jankPct >= 3.0 {
		healthTitle = "存在轻微卡顿波动"
		healthDesc = fmt.Sprintf("P95 %.1fms · Jank %.1f%%（>16.7ms 共 %d 帧）。", snap.FrameP95Ms, jankPct, snap.Jank16ms)
		healthDot = st.warnFg
		healthBg = st.warnBg
		healthBorder = st.warnBorder
	}

	ui.Row(c).
		Key("diag-health-banner").
		FillWidth().
		Padding(12, 16).
		Gap(12).
		AlignItems(ui.Center).
		Radius(11).
		Background(healthBg).
		Border(1, healthBorder).
		Children(func() {
			theme.StatusDot(c, healthDot, 9)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, healthTitle).FontSize(13.5).FontWeight(650).TextColor(pal.Ink)
				ui.Text(c, healthDesc).FontSize(12).TextColor(pal.Muted)
			})
			if braunButton(c, pal, "diag-copy-md", btnPrimary, "copy", "复制 Markdown 报告", false).Clicked() {
				md := p.BuildDiagnosticsMarkdown(snap)
				p.diagnostics.lastCopiedReport = md
				svc.WriteClipboard(md)
				p.pushToast("已复制 Markdown 诊断报告", state.ToastSuccess)
			}
		})

	// 1. Live MyGo Native Perf Dashboard
	braunCard(c, pal, "diag-native-card", "MyGo 原生渲染引擎实时性能", "直接读取内部 perf.Collector 滚动帧耗时与进程内存遥测（零额外 WebView 开销）", func() {
		if braunButton(c, pal, "diag-reset-local", btnSecondary, "refresh", "重置采样", false).Clicked() {
			p.collector.Reset()
			p.pushToast("已重置本地帧率采样窗口", state.ToastInfo)
		}
	}, func() {
		// Signature Braun ET66 dark LCD capsule
		ui.Row(c).
			Key("diag-lcd-strip").
			FillWidth().
			Padding(10, 14).
			Gap(10).
			AlignItems(ui.Center).
			Radius(9).
			Background(pal.LCDBg).
			Border(1, pal.BorderStrong).
			Children(func() {
				theme.StatusDot(c, healthDot, 8)
				ui.Text(c, snap.FormatHUD()).
					Font("monospace").
					FontSize(12.5).
					Bold().
					TextColor(pal.LCDInk).
					Grow(1).
					MinWidth(0)
				ui.Text(c, fmt.Sprintf("帧数 %d", snap.FrameCount)).
					Font("monospace").
					FontSize(11).
					TextColor(pal.LCDMuted).
					NoWrap()
			})

		// 6 Instrumentation KPI Cards
		p95Col := st.okFg
		if snap.FrameP95Ms >= 16.7 {
			p95Col = st.warnFg
		}
		if snap.FrameP95Ms >= 33.0 {
			p95Col = st.dangerFg
		}
		jankCol := st.okFg
		if jankPct >= 3.0 {
			jankCol = st.warnFg
		}
		if jankPct >= 10.0 {
			jankCol = st.dangerFg
		}
		wsVal := fmt.Sprintf("%.1f MB", snap.WorkingSetMB)
		wsSub := fmt.Sprintf("Private %.1f MB", snap.PrivateMB)
		if snap.WorkingSetMB <= 0 {
			wsVal = fmt.Sprintf("%.1f MB", snap.GoHeapInuseMB)
			wsSub = "OS WorkingSet 不可用，显示 HeapInuse"
		}

		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunMetricCard(c, pal, "diag-m-p50", "Frame P50", fmt.Sprintf("%.1f ms", snap.FrameP50Ms), "中位帧耗时", pal.Ink)
			braunMetricCard(c, pal, "diag-m-p95", "Frame P95", fmt.Sprintf("%.1f ms", snap.FrameP95Ms), "95 分位帧耗时", p95Col)
			braunMetricCard(c, pal, "diag-m-max", "Frame Max", fmt.Sprintf("%.1f ms", snap.FrameMaxMs), "峰值帧耗时", pal.Ink)
			braunMetricCard(c, pal, "diag-m-jank", "Jank 比例", fmt.Sprintf("%.1f%%", jankPct), fmt.Sprintf(">16.7ms: %d · >50ms: %d", snap.Jank16ms, snap.Severe50ms), jankCol)
			braunMetricCard(c, pal, "diag-m-ws", "WorkingSet", wsVal, wsSub, pal.Blue)
			braunMetricCard(c, pal, "diag-m-heap", "GoHeap / 协程", fmt.Sprintf("%.1f MB", snap.GoHeapMB), fmt.Sprintf("Goroutines: %d", snap.Goroutines), pal.Violet)
		})

		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if braunButton(c, pal, "diag-submit-btn", btnSecondary, "send", "上报本次采样至后端", p.client == nil).Clicked() {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					err := p.client.SubmitClientPerf(ctx, map[string]any{
						"client":         "astrorder-mygo",
						"build_target":   BuildTargetLabel(),
						"frame_p50_ms":   snap.FrameP50Ms,
						"frame_p95_ms":   snap.FrameP95Ms,
						"frame_max_ms":   snap.FrameMaxMs,
						"jank_16ms":      snap.Jank16ms,
						"working_set_mb": snap.WorkingSetMB,
						"go_heap_mb":     snap.GoHeapMB,
						"goroutines":     snap.Goroutines,
					})
					if err != nil {
						p.setTabStatus(state.SettingsTabDiagnostics, "上报采样失败："+err.Error(), "")
					} else {
						p.setTabStatus(state.SettingsTabDiagnostics, "", "已将本地性能采样上报至服务端")
					}
					svc.Invalidate()
				}()
			}
			previewLbl := "预览 Markdown 报告"
			if p.diagnostics.showReportText {
				previewLbl = "隐藏报告预览"
			}
			if braunButton(c, pal, "diag-preview-md", btnSecondary, "file", previewLbl, false).Clicked() {
				p.diagnostics.showReportText = !p.diagnostics.showReportText
				if p.diagnostics.showReportText && p.diagnostics.lastCopiedReport == "" {
					p.diagnostics.lastCopiedReport = p.BuildDiagnosticsMarkdown(snap)
				}
			}
		})

		if p.diagnostics.showReportText {
			md := p.diagnostics.lastCopiedReport
			if md == "" {
				md = p.BuildDiagnosticsMarkdown(snap)
			}
			ui.Box(c).
				Key("diag-md-preview-box").
				FillWidth().
				Padding(12).
				Radius(9).
				Background(pal.CodeBg).
				Border(1, pal.CodeBorder).
				Children(func() {
					ui.Text(c, md).Font("monospace").FontSize(11.5).LineHeight(1.5).TextColor(pal.Ink)
				})
		}
	})

	// 2. Backend Performance Self-Check Summary
	braunCard(c, pal, "diag-backend-card", "服务端性能自检摘要 (client-perf.jsonl)", "汇总后端 telemetry APIs 的多客户端运行态与健康评级（/api/v1/telemetry/client-perf）", nil, func() {
		healthGrade := firstNonEmpty(mapString(mapSubMap(p.diagnostics.dashboard, "health"), "grade"), "healthy")
		gradeCol := st.okFg
		switch healthGrade {
		case "warning":
			gradeCol = st.warnFg
		case "degraded":
			gradeCol = st.dangerFg
		}

		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			braunPill(c, st.inputBg, gradeCol, pal.Border, &gradeCol, "自检评级: "+healthGrade)
			braunPill(c, st.inputBg, pal.Ink, pal.Border, nil, fmt.Sprintf("活跃客户端: %d", p.diagnostics.summary.ClientCount))
			if fps, ok := mapFloat(p.diagnostics.dashboard, "fps_avg"); ok {
				braunPill(c, st.okBg, st.okFg, st.okBorder, nil, fmt.Sprintf("平均帧率: %.1f FPS", fps))
			}
			if p.diagnostics.summary.UpdatedAt != "" {
				braunPill(c, st.inputBg, pal.Subtle, pal.Border, nil, "更新于 "+p.diagnostics.summary.UpdatedAt)
			}
		})

		if len(p.diagnostics.summary.ServerRuntime) > 0 {
			keys := sortedMapKeys(p.diagnostics.summary.ServerRuntime)
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				for _, k := range keys {
					braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("%s=%v", k, p.diagnostics.summary.ServerRuntime[k]))
				}
			})
		}

		if len(p.diagnostics.summary.Recent) > 0 {
			ui.Text(c, fmt.Sprintf("最近 %d 条服务端采样记录已就绪。", len(p.diagnostics.summary.Recent))).
				FontSize(12).TextColor(pal.Muted)
		} else {
			ui.Text(c, "暂无服务端历史遥测样本；点击上方「上报本次采样至后端」即可写入 client-perf.jsonl。").
				FontSize(12).TextColor(pal.Subtle)
		}
	})
}
