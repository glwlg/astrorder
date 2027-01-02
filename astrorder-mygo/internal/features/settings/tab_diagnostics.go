package settings

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type diagnosticsTabState struct {
	window           string // "1h" | "6h" | "24h"
	apiSort          string // "p95" | "frequency" | "5xx"
	summary          api.ClientPerfSummary
	dashboard        map[string]any
	lastCopiedReport string
	showReportText   bool
}

func (p *Page) initDiagnosticsDefaults() {
	p.diagnostics = diagnosticsTabState{
		window:    "6h",
		apiSort:   "p95",
		dashboard: map[string]any{},
	}
}

func diagWindowHours(window string) int {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "1h":
		return 1
	case "24h":
		return 24
	default:
		return 6
	}
}

func (p *Page) loadDiagnosticsAsync() {
	hours := diagWindowHours(p.diagnostics.window)
	p.mu.Lock()
	p.inbox.diagReqSeq++
	reqSeq := p.inbox.diagReqSeq
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var (
			sum     api.ClientPerfSummary
			sumErr  error
			dash    map[string]any
			dashErr error
		)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			sum, sumErr = p.client.GetClientPerfSummary(ctx, 25)
		}()
		go func() {
			defer wg.Done()
			dash, dashErr = p.client.GetClientPerfDashboardWithHours(ctx, hours)
		}()
		wg.Wait()

		p.mu.Lock()
		// Guard against stale responses from an earlier time-window switch.
		if p.inbox.diagReqSeq != reqSeq {
			p.mu.Unlock()
			return
		}
		p.inbox.tabBusy[state.SettingsTabDiagnostics] = false
		if sumErr != nil && dashErr != nil {
			p.inbox.tabErr[state.SettingsTabDiagnostics] = "加载服务端性能遥测失败：" + firstNonEmpty(dashErr.Error(), sumErr.Error())
		} else {
			if sumErr == nil {
				p.inbox.diagSummary = sum
				p.inbox.hasDiagSummary = true
			}
			if dashErr == nil && dash != nil {
				p.inbox.diagDashboard = dash
				p.inbox.hasDiagDashboard = true
			}
			delete(p.inbox.tabErr, state.SettingsTabDiagnostics)
		}
		p.mu.Unlock()
		p.notifyAsync()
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

func diagEndpointRows(dash map[string]any, sortMode string) []map[string]any {
	apiMap := mapSubMap(dash, "api")
	if apiMap == nil {
		return nil
	}
	key := "top_by_p95"
	switch sortMode {
	case "frequency":
		key = "top_by_frequency"
	case "5xx":
		key = "top_by_5xx"
	}
	return mapObjectSlice(apiMap, key)
}

func mapObjectSlice(m map[string]any, key string) []map[string]any {
	if m == nil {
		return nil
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch list := raw.(type) {
	case []map[string]any:
		return list
	case []any:
		out := make([]map[string]any, 0, len(list))
		for _, item := range list {
			if obj, ok := item.(map[string]any); ok {
				out = append(out, obj)
			}
		}
		return out
	default:
		return nil
	}
}

// BuildDiagnosticsMarkdown generates a crisp Markdown diagnostic report combining
// live MyGo native perf metrics and real backend telemetry dashboard metrics.
func (p *Page) BuildDiagnosticsMarkdown(snap perf.Snapshot) string {
	jankPct := calcJankPercent(snap)
	dash := p.diagnostics.dashboard
	var b strings.Builder
	b.WriteString("# 星序性能与诊断报告\n\n")
	b.WriteString(fmt.Sprintf("- **采样时间**: %s\n", snap.SampledAt.Format(time.RFC3339)))
	b.WriteString(fmt.Sprintf("- **观察窗口**: %s (%dh)\n", firstNonEmpty(p.diagnostics.window, "6h"), diagWindowHours(p.diagnostics.window)))
	b.WriteString(fmt.Sprintf("- **构建目标**: %s (%s/%s)\n", BuildTargetLabel(), runtime.GOOS, runtime.GOARCH))
	b.WriteString("\n## 原生引擎遥测\n")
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
	clientCnt := p.diagnostics.summary.ClientCount
	if dc, ok := mapFloat(dash, "client_count"); ok && int(dc) > 0 {
		clientCnt = int(dc)
	}
	b.WriteString(fmt.Sprintf("- **在线客户端数**: %d\n", clientCnt))
	if sc, ok := mapFloat(dash, "sample_count"); ok {
		b.WriteString(fmt.Sprintf("- **窗口采样数**: %.0f\n", sc))
	}
	if p.diagnostics.summary.UpdatedAt != "" {
		b.WriteString(fmt.Sprintf("- **遥测更新时间**: %s\n", p.diagnostics.summary.UpdatedAt))
	}
	healthMap := mapSubMap(dash, "health")
	if grade := mapString(healthMap, "grade"); grade != "" {
		b.WriteString(fmt.Sprintf("- **健康评级**: %s\n", grade))
	}
	for _, r := range mapObjectSlice(healthMap, "reasons") {
		if msg := mapString(r, "message"); msg != "" {
			b.WriteString(fmt.Sprintf("  - [%s] %s (%s vs %s)\n", firstNonEmpty(mapString(r, "severity"), "warn"), msg, mapString(r, "value"), mapString(r, "threshold")))
		}
	}
	if loaf := mapSubMap(dash, "loaf"); loaf != nil {
		perHr, _ := mapFloat(loaf, "per_hour")
		blkHr, _ := mapFloat(loaf, "blocking_sec_per_hour")
		maxMs, _ := mapFloat(loaf, "max_ms")
		b.WriteString(fmt.Sprintf("- **LoAF 长帧**: %.1f/h · 阻塞 %.1fs/h · 峰值 %.0fms\n", perHr, blkHr, maxMs))
	}
	if inp := mapSubMap(dash, "inp"); inp != nil {
		p95, _ := mapFloat(inp, "p95_ms")
		poor, _ := mapFloat(inp, "poor_count")
		b.WriteString(fmt.Sprintf("- **交互延迟 INP**: P95 %.0fms · >200ms 次数 %.0f\n", p95, poor))
	}
	if apiMap := mapSubMap(dash, "api"); apiMap != nil {
		reqs, _ := mapFloat(apiMap, "total_requests")
		errs, _ := mapFloat(apiMap, "total_errors")
		s5xx, _ := mapFloat(apiMap, "total_5xx")
		b.WriteString(fmt.Sprintf("- **API 请求汇总**: 总计 %.0f · 错误 %.0f · 5xx %.0f\n", reqs, errs, s5xx))
		if topP95 := mapObjectSlice(apiMap, "top_by_p95"); len(topP95) > 0 {
			b.WriteString("\n### 慢接口排行 (Top by P95)\n| 接口路由 | 请求数 | P50 | P95 | Max | 5xx |\n|---|---:|---:|---:|---:|---:|\n")
			for i, ep := range topP95 {
				if i >= 10 {
					break
				}
				cnt, _ := mapFloat(ep, "count")
				p50, _ := mapFloat(ep, "p50_ms")
				p95, _ := mapFloat(ep, "p95_ms")
				mx, _ := mapFloat(ep, "max_ms")
				e5, _ := mapFloat(ep, "count_5xx")
				b.WriteString(fmt.Sprintf("| `%s` | %.0f | %.0f ms | %.0f ms | %.0f ms | %.0f |\n",
					mapString(ep, "route"), cnt, p50, p95, mx, e5))
			}
		}
	}
	return b.String()
}

func (p *Page) renderDiagnosticsTab(pal theme.Palette) {
	snap := p.collector.Snapshot()
	jankPct := calcJankPercent(snap)
	busy, _, _ := p.tabMeta(state.SettingsTabDiagnostics)
	st := tokensFor(pal)
	dash := p.diagnostics.dashboard

	// 1:1 WebView heading (PerfTelemetryPanel.tsx)
	settingsPageHeading(pal, "诊断与性能", "只读聚合本机客户端性能遥测与服务端请求日志，快速定位卡顿与慢接口", busy, func() {
		braunSegmented(pal, "diag-window-seg", []segOption{
			{Value: "1h", Label: "1h"},
			{Value: "6h", Label: "6h"},
			{Value: "24h", Label: "24h"},
		}, p.diagnostics.window, func(next string) {
			p.diagnostics.window = next
			p.ensureTabLoaded(state.SettingsTabDiagnostics, true)
			p.bumpUI()
		})
		braunButton(pal, "diag-refresh-btn", btnSecondary, "refresh", "刷新", busy).OnClick(func() {
			p.ensureTabLoaded(state.SettingsTabDiagnostics, true)
			p.bumpUI()
		})
		braunButton(pal, "diag-reset-server", btnDanger, "trash", "清空遥测", p.client == nil).OnClick(func() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := p.client.ResetClientPerf(ctx); err != nil {
					p.setTabStatus(state.SettingsTabDiagnostics, "清空服务端遥测失败："+err.Error(), "")
				} else {
					p.setTabStatus(state.SettingsTabDiagnostics, "", "已清空服务端性能遥测记录")
					p.loadDiagnosticsAsync()
				}
				p.notifyAsync()
			}()
		})
	})

	// Health Status Banner (combining local collector + backend health.grade)
	healthMap := mapSubMap(dash, "health")
	backendGrade := firstNonEmpty(mapString(healthMap, "grade"), "healthy")
	healthReasons := mapObjectSlice(healthMap, "reasons")
	healthTitle := "运行状态健康"
	healthDesc := fmt.Sprintf("当前帧率与内存表现平稳（窗口 %s · 本地采样 %d 帧）。", p.diagnostics.window, snap.FrameCount)
	healthDot := st.okFg
	healthBg := st.okBg
	healthBorder := st.okBorder
	if snap.FrameP95Ms >= 33.0 || jankPct >= 10.0 || backendGrade == "degraded" {
		healthTitle = "检测到性能退化或明显卡顿"
		healthDesc = fmt.Sprintf("本地 P95 %.1fms · Jank %.1f%% · 服务端评级 %s，建议查看下方告警与慢接口排行。", snap.FrameP95Ms, jankPct, backendGrade)
		healthDot = st.dangerFg
		healthBg = st.dangerBg
		healthBorder = st.dangerBorder
	} else if snap.FrameP95Ms >= 16.7 || jankPct >= 3.0 || backendGrade == "warning" {
		healthTitle = "存在轻微卡顿或接口告警"
		healthDesc = fmt.Sprintf("本地 P95 %.1fms · Jank %.1f%% · 服务端评级 %s。", snap.FrameP95Ms, jankPct, backendGrade)
		healthDot = st.warnFg
		healthBg = st.warnBg
		healthBorder = st.warnBorder
	}

	ui.Row().
		Key("diag-health-banner").
		Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(12), s.Align(s.Center), s.Radius(11), s.Background(healthBg), s.BorderWidth(1), s.BorderColor(healthBorder)).
		Children(func() {
			theme.StatusDot(healthDot, 9)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(healthTitle).Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(pal.Ink))
				ui.Text(healthDesc).Style(s.FontSize(12), s.TextColor(pal.Muted))
			})
			braunButton(pal, "diag-copy-md", btnPrimary, "copy", "复制 Markdown 报告", false).OnClick(func() {
				md := p.BuildDiagnosticsMarkdown(snap)
				p.diagnostics.lastCopiedReport = md
				copyToClipboard(md)
				p.pushToast("已复制 Markdown 诊断报告", state.ToastSuccess)
				p.bumpUI()
			})
		})

	// 1. Live MyGo Native Perf Dashboard
	braunCard(pal, "diag-native-card", "原生渲染引擎实时性能", "直接读取内部 perf.Collector 滚动帧耗时与进程内存遥测（零额外 WebView 开销）", func() {
		braunButton(pal, "diag-reset-local", btnSecondary, "refresh", "重置采样", false).OnClick(func() {
			p.collector.Reset()
			p.pushToast("已重置本地帧率采样窗口", state.ToastInfo)
			p.bumpUI()
		})
	}, func() {
		ui.Row().
			Key("diag-lcd-strip").
			Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(10), s.Align(s.Center), s.Radius(9), s.Background(pal.LCDBg), s.BorderWidth(1), s.BorderColor(pal.BorderStrong)).
			Children(func() {
				theme.StatusDot(healthDot, 8)
				ui.Text(snap.FormatHUD()).
					Style(s.Font("monospace"), s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.LCDInk), s.Grow(1), s.MinWidth(0))
				ui.Textf("帧数 %d", snap.FrameCount).
					Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.LCDMuted), s.NoWrap(true))
			})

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

		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			braunMetricCard(pal, "diag-m-p50", "Frame P50", fmt.Sprintf("%.1f ms", snap.FrameP50Ms), "中位帧耗时", pal.Ink)
			braunMetricCard(pal, "diag-m-p95", "Frame P95", fmt.Sprintf("%.1f ms", snap.FrameP95Ms), "95 分位帧耗时", p95Col)
			braunMetricCard(pal, "diag-m-max", "Frame Max", fmt.Sprintf("%.1f ms", snap.FrameMaxMs), "峰值帧耗时", pal.Ink)
			braunMetricCard(pal, "diag-m-jank", "Jank 比例", fmt.Sprintf("%.1f%%", jankPct), fmt.Sprintf(">16.7ms: %d · >50ms: %d", snap.Jank16ms, snap.Severe50ms), jankCol)
			braunMetricCard(pal, "diag-m-ws", "WorkingSet", wsVal, wsSub, pal.Blue)
			braunMetricCard(pal, "diag-m-heap", "GoHeap / 协程", fmt.Sprintf("%.1f MB", snap.GoHeapMB), fmt.Sprintf("Goroutines: %d", snap.Goroutines), pal.Violet)
		})

		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			braunButton(pal, "diag-submit-btn", btnSecondary, "send", "上报本次采样至后端", p.client == nil).OnClick(func() {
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
					p.notifyAsync()
				}()
			})
			previewLbl := "预览 Markdown 报告"
			if p.diagnostics.showReportText {
				previewLbl = "隐藏报告预览"
			}
			braunButton(pal, "diag-preview-md", btnSecondary, "file", previewLbl, false).OnClick(func() {
				p.diagnostics.showReportText = !p.diagnostics.showReportText
				if p.diagnostics.showReportText && p.diagnostics.lastCopiedReport == "" {
					p.diagnostics.lastCopiedReport = p.BuildDiagnosticsMarkdown(snap)
				}
				p.bumpUI()
			})
		})

		if p.diagnostics.showReportText {
			md := p.diagnostics.lastCopiedReport
			if md == "" {
				md = p.BuildDiagnosticsMarkdown(snap)
			}
			ui.Box().
				Key("diag-md-preview-box").
				Style(s.Width(s.Fill), s.Padding(12), s.Radius(9), s.Background(pal.CodeBg), s.BorderWidth(1), s.BorderColor(pal.CodeBorder)).
				Children(func() {
					ui.Text(md).Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(pal.Ink))
				})
		}
	})

	// 2. Backend Performance Self-Check Summary (real DashboardResponse fields — zero fake fps_avg)
	braunCard(pal, "diag-backend-card", "服务端性能自检摘要", fmt.Sprintf("汇总近 %d 小时多客户端遥测与接口指标（/api/v1/telemetry/client-perf/dashboard?hours=%d）", diagWindowHours(p.diagnostics.window), diagWindowHours(p.diagnostics.window)), nil, func() {
		gradeCol := st.okFg
		switch backendGrade {
		case "warning":
			gradeCol = st.warnFg
		case "degraded":
			gradeCol = st.dangerFg
		}
		winHours := diagWindowHours(p.diagnostics.window)
		if wh, ok := mapFloat(dash, "window_hours"); ok && int(wh) > 0 {
			winHours = int(wh)
		}
		clientCnt := p.diagnostics.summary.ClientCount
		if cc, ok := mapFloat(dash, "client_count"); ok && int(cc) > 0 {
			clientCnt = int(cc)
		}
		sampleCnt, _ := mapFloat(dash, "sample_count")

		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			braunPill(st.inputBg, gradeCol, pal.Border, &gradeCol, "自检评级: "+backendGrade)
			braunPill(st.inputBg, pal.Ink, pal.Border, nil, fmt.Sprintf("窗口: %dh", winHours))
			braunPill(st.inputBg, pal.Ink, pal.Border, nil, fmt.Sprintf("活跃客户端: %d", clientCnt))
			braunPill(st.inputBg, pal.Ink, pal.Border, nil, fmt.Sprintf("窗口样本: %.0f", sampleCnt))
			if p.diagnostics.summary.UpdatedAt != "" {
				braunPill(st.inputBg, pal.Subtle, pal.Border, nil, "更新于 "+p.diagnostics.summary.UpdatedAt)
			}
		})

		// Real backend health.reasons alerts
		if len(healthReasons) > 0 {
			ui.Column().Key("diag-health-reasons").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for idx, r := range healthReasons {
					sev := firstNonEmpty(mapString(r, "severity"), "warning")
					tone := "warn"
					if sev == "degraded" {
						tone = "error"
					}
					detail := firstNonEmpty(mapString(r, "message"), mapString(r, "code"))
					if val := mapString(r, "value"); val != "" {
						detail += fmt.Sprintf("（当前 %s / 阈值 %s）", val, firstNonEmpty(mapString(r, "threshold"), "—"))
					}
					braunBanner(pal, fmt.Sprintf("diag-reason-%d", idx), tone, detail)
				}
			})
		}

		// Real backend KPI strip (LoAF / INP / Heap / DOM / NativeUI / API)
		loafMap := mapSubMap(dash, "loaf")
		inpMap := mapSubMap(dash, "inp")
		heapMap := mapSubMap(dash, "heap")
		domMap := mapSubMap(dash, "dom")
		nativeMap := mapSubMap(dash, "native_ui")
		apiMap := mapSubMap(dash, "api")

		if loafMap != nil || inpMap != nil || apiMap != nil || nativeMap != nil {
			loafPerHr, _ := mapFloat(loafMap, "per_hour")
			loafBlk, _ := mapFloat(loafMap, "blocking_sec_per_hour")
			inpP95, _ := mapFloat(inpMap, "p95_ms")
			inpPoor, _ := mapFloat(inpMap, "poor_count")
			heapP95, _ := mapFloat(heapMap, "p95_mb")
			domP95, _ := mapFloat(domMap, "p95")
			apiReqs, _ := mapFloat(apiMap, "total_requests")
			api5xx, _ := mapFloat(apiMap, "total_5xx")
			apiErrs, _ := mapFloat(apiMap, "total_errors")

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				if nativeMap != nil {
					nfP95, _ := mapFloat(nativeMap, "frame_p95_ms")
					njPct, _ := mapFloat(nativeMap, "jank_rate_pct")
					nwsP95, _ := mapFloat(nativeMap, "working_set_p95_mb")
					braunMetricCard(pal, "diag-srv-native", "服务端汇总原生 P95", fmt.Sprintf("%.1f ms", nfP95), fmt.Sprintf("Jank %.1f%% · WS %.0fMB", njPct, nwsP95), pal.Ink)
				}
				braunMetricCard(pal, "diag-srv-loaf", "LoAF 长帧", fmt.Sprintf("%.1f/h", loafPerHr), fmt.Sprintf("阻塞 %.1fs/h", loafBlk), pal.Ink)
				braunMetricCard(pal, "diag-srv-inp", "交互延迟 INP P95", fmt.Sprintf("%.0f ms", inpP95), fmt.Sprintf(">200ms: %.0f 次", inpPoor), pal.Ink)
				braunMetricCard(pal, "diag-srv-heap", "Web Heap / DOM P95", fmt.Sprintf("%.0f MB", heapP95), fmt.Sprintf("DOM P95: %.0f 节点", domP95), pal.Blue)
				apiCol := st.okFg
				if api5xx > 0 {
					apiCol = st.dangerFg
				} else if apiErrs > 0 {
					apiCol = st.warnFg
				}
				braunMetricCard(pal, "diag-srv-api", "API 请求 / 5xx", fmt.Sprintf("%.0f", apiReqs), fmt.Sprintf("错误 %.0f · 5xx %.0f", apiErrs, api5xx), apiCol)
			})
		}

		srvRuntime := p.diagnostics.summary.ServerRuntime
		if len(srvRuntime) == 0 {
			srvRuntime = mapSubMap(dash, "server_runtime")
		}
		if len(srvRuntime) > 0 {
			keys := sortedMapKeys(srvRuntime)
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				for _, k := range keys {
					braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("%s=%v", k, srvRuntime[k]))
				}
			})
		}
	})

	// 3. Slow API & Top Endpoints Leaderboard (api.top_by_p95 / top_by_frequency / top_by_5xx)
	sortMode := firstNonEmpty(p.diagnostics.apiSort, "p95")
	endpoints := diagEndpointRows(dash, sortMode)
	braunCard(pal, "diag-slow-api-card", "慢接口与高频接口排行", "基于服务端 app.log 与客户端遥测聚合的接口延迟（P50 / P95 / Max）与错误分布", func() {
		braunSegmented(pal, "diag-api-sort-seg", []segOption{
			{Value: "p95", Label: "慢接口 P95"},
			{Value: "frequency", Label: "高频调用"},
			{Value: "5xx", Label: "5xx 异常"},
		}, sortMode, func(next string) {
			p.diagnostics.apiSort = next
			p.bumpUI()
		})
	}, func() {
		if len(endpoints) == 0 {
			ui.Text("当前时间窗口内暂无慢接口或 API 耗时排行数据。").
				Style(s.FontSize(12), s.TextColor(pal.Subtle))
			return
		}
		ui.Column().Key("diag-slow-api-list").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			for idx, ep := range endpoints {
				if idx >= 10 {
					break
				}
				route := firstNonEmpty(mapString(ep, "route"), "unknown")
				cnt, _ := mapFloat(ep, "count")
				p50, _ := mapFloat(ep, "p50_ms")
				p95, _ := mapFloat(ep, "p95_ms")
				mx, _ := mapFloat(ep, "max_ms")
				errCnt, _ := mapFloat(ep, "error_count")
				c5xx, _ := mapFloat(ep, "count_5xx")
				p95Col := st.okFg
				if p95 >= 1000 {
					p95Col = st.dangerFg
				} else if p95 >= 300 {
					p95Col = st.warnFg
				}
				ui.Row().
					Key(fmt.Sprintf("diag-ep-%d-%s", idx, route)).
					Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(10), s.Align(s.Center), s.Radius(8), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
					Children(func() {
						ui.Textf("#%d", idx+1).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(650), s.TextColor(pal.Subtle), s.NoWrap(true))
						ui.Text(route).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						braunPill(st.keyBg, pal.Muted, pal.Border, nil, fmt.Sprintf("%.0f 次", cnt))
						braunPill(st.keyBg, pal.Muted, pal.Border, nil, fmt.Sprintf("P50 %.0fms", p50))
						braunPill(st.keyBg, p95Col, pal.Border, nil, fmt.Sprintf("P95 %.0fms", p95))
						braunPill(st.keyBg, pal.Subtle, pal.Border, nil, fmt.Sprintf("Max %.0fms", mx))
						if c5xx > 0 || errCnt > 0 {
							errCol := st.warnFg
							if c5xx > 0 {
								errCol = st.dangerFg
							}
							braunPill(st.dangerBg, errCol, st.dangerBorder, nil, fmt.Sprintf("err %.0f / 5xx %.0f", errCnt, c5xx))
						}
					})
			}
		})
	})
}
