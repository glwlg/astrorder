package ops

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type analyticsState struct {
	subTab string // "direct" | "agent"

	// Tab 1: 会话 Token (DirectTokenUsageView)
	directRange        string // today | 7d | 30d | all
	directSurface      string // all | antigravity | codex | grok | hermes
	directConnectionID string // all | <connectionId>
	knownServers       []api.UsageServerOption
	directLoaded       bool
	directLoading      bool
	directErr          string
	directData         *api.DirectUsageResponse
	directReqSeq       uint64

	// Tab 2: CLI 使用 (AgentUsageView)
	agentRange   string // 24h | 7d | 30d | all
	agentLoaded  bool
	agentLoading bool
	agentErr     string
	agentData    *api.AgentUsageReport
	agentReqSeq  uint64
}

func (p *Page) ensureAnalyticsLoaded() {
	if p.client == nil {
		return
	}
	p.mu.RLock()
	tab := p.analytics.subTab
	directReady := p.analytics.directLoaded || p.analytics.directLoading
	agentReady := p.analytics.agentLoaded || p.analytics.agentLoading
	p.mu.RUnlock()

	if tab == "agent" {
		if !agentReady {
			p.loadAgentUsage()
		}
		return
	}
	if !directReady {
		p.loadDirectUsage()
	}
}

func (p *Page) refreshAnalytics() {
	p.mu.RLock()
	tab := p.analytics.subTab
	p.mu.RUnlock()
	if tab == "agent" {
		p.loadAgentUsage()
		return
	}
	p.loadDirectUsage()
}

func (p *Page) loadDirectUsage() {
	if p.client == nil {
		return
	}
	seq := p.reqSeq.Add(1)
	p.mu.Lock()
	rangeStr := nonEmpty(p.analytics.directRange, "7d")
	surface := nonEmpty(p.analytics.directSurface, "all")
	connID := nonEmpty(p.analytics.directConnectionID, "all")
	p.analytics.directLoading = true
	p.analytics.directErr = ""
	p.analytics.directReqSeq = seq
	p.mu.Unlock()
	p.notify()

	go func(rStr, surf, cid string, mySeq uint64) {
		ctx, cancel := opsCtx()
		defer cancel()

		res, err := p.client.GetDirectSessionUsage(ctx, rStr, surf, cid)

		p.mu.Lock()
		if p.analytics.directReqSeq != mySeq {
			p.mu.Unlock()
			return
		}
		p.analytics.directLoading = false
		p.analytics.directLoaded = true
		if err != nil {
			p.analytics.directErr = "读取会话 Token 统计失败: " + err.Error()
		} else {
			cp := res
			p.analytics.directData = &cp
			p.analytics.directErr = ""
			if len(res.Servers) > 0 {
				p.analytics.knownServers = append([]api.UsageServerOption(nil), res.Servers...)
			}
		}
		p.mu.Unlock()
		p.notify()
	}(rangeStr, surface, connID, seq)
}

func (p *Page) loadAgentUsage() {
	if p.client == nil {
		return
	}
	seq := p.reqSeq.Add(1)
	p.mu.Lock()
	rangeStr := nonEmpty(p.analytics.agentRange, "7d")
	p.analytics.agentLoading = true
	p.analytics.agentErr = ""
	p.analytics.agentReqSeq = seq
	p.mu.Unlock()
	p.notify()

	go func(rStr string, mySeq uint64) {
		ctx, cancel := opsCtx()
		defer cancel()

		res, err := p.client.GetAgentUsage(ctx, rStr)

		p.mu.Lock()
		if p.analytics.agentReqSeq != mySeq {
			p.mu.Unlock()
			return
		}
		p.analytics.agentLoading = false
		p.analytics.agentLoaded = true
		if err != nil {
			p.analytics.agentErr = "读取使用统计失败: " + err.Error()
		} else {
			cp := res
			p.analytics.agentData = &cp
			p.analytics.agentErr = ""
		}
		p.mu.Unlock()
		p.notify()
	}(rangeStr, seq)
}

func (p *Page) renderAnalytics(pal theme.Palette) {
	p.mu.RLock()
	subTab := nonEmpty(p.analytics.subTab, "direct")
	p.mu.RUnlock()

	// Swiss Editorial Top Underline Tab Bar matching AnalyticsPage.tsx (会话 Token | CLI 使用)
	ui.Row().
		Key("ana-subtabs").
		Style(style.Width(style.Percent(100)), style.Padding(0, 4, 0, 4), style.Gap(18), style.BorderColor(pal.Border), style.Align(style.Center), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if !p.inUnifiedView && !p.compactMode {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(0, 8, 8, 0), style.NoShrink(true)).Children(func() {
					opsSkeuoIcon("analytics", "bolt", 22, pal.Orange)
					ui.Text("用量统计").Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
				})
				ui.Box().Style(style.Width(1), style.Height(18), style.Margin(0, 0, 8, 0), style.Background(pal.Border), style.NoShrink(true))
			}
			for _, tab := range []struct {
				id    string
				label string
				icon  string
			}{
				{"direct", "会话 Token", "bolt"},
				{"agent", "CLI 使用", "terminal"},
			} {
				tab := tab
				active := subTab == tab.id
				fg := pal.Muted
				if active {
					fg = pal.Ink
				}
				el := ui.Column().
					Key("ana-tab-"+tab.id).
					Style(style.Gap(6), style.Padding(2, 4, 0, 4), style.Cursor(style.CursorPointer), style.NoShrink(true)).Label(tab.label)

				el.Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						opsIcon(tab.icon, 13, condColor(active, pal.Orange, fg))
						txtAttrs := []style.Attr{
							style.FontSize(13),
							style.FontWeight(style.Weight(condWeight(active, 700, 500))),
							style.TextColor(fg),
							style.SingleLine(true),
						}
						if !active {
							txtAttrs = append(txtAttrs, style.Hover(style.TextColor(pal.Ink)))
						}
						ui.Text(tab.label).Style(txtAttrs...)
					})
					barCol := style.Color{}
					if active {
						barCol = pal.Orange
					}
					ui.Box().Style(style.Width(style.Percent(100)), style.Height(2.5), style.Radius(2), style.Background(barCol))
				})
				el.OnClick(func() {
					if active {
						return
					}
					p.mu.Lock()
					p.analytics.subTab = tab.id
					p.mu.Unlock()
					p.ensureAnalyticsLoaded()
					p.bump()
				})
			}
		})

	if subTab == "agent" {
		p.renderAgentUsageView(pal)
		return
	}
	p.renderDirectTokenUsageView(pal)
}

func (p *Page) renderDirectTokenUsageView(pal theme.Palette) {
	p.mu.RLock()
	rangeStr := nonEmpty(p.analytics.directRange, "7d")
	surface := nonEmpty(p.analytics.directSurface, "all")
	connID := nonEmpty(p.analytics.directConnectionID, "all")
	knownServers := append([]api.UsageServerOption(nil), p.analytics.knownServers...)
	loading := p.analytics.directLoading
	errMsg := p.analytics.directErr
	data := p.analytics.directData
	p.mu.RUnlock()

	selectServer := func(next string) {
		if next == "" || next == connID {
			return
		}
		p.mu.Lock()
		p.analytics.directConnectionID = next
		p.mu.Unlock()
		p.bump()
		p.loadDirectUsage()
	}

	// Header: 会话 Token 统计 + subtitle + 刷新
	ui.Row().
		Key("ana-direct-header").
		Style(style.Width(style.Percent(100)), style.Gap(12), style.Align(style.Center), style.Wrap(true)).
		Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(220), style.Gap(3)).Children(func() {
				ui.Text("会话 Token 统计").Style(style.FontSize(18), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
				ui.Text("汇总本机与各 SSH 服务器的 Agent 会话 Token 消耗（含原生步骤级统计），支持查看全部服务器总和或按单台服务器筛选。").
					Style(style.FontSize(12), style.TextColor(pal.Muted))

			})
			refBtn := opsButton(pal, "ana-direct-refresh", "refresh", "刷新", false, loading)
			refBtn.OnClick(func() {
				p.loadDirectUsage()
			})
		})

	// Filter Bar (时间 + 服务器 + Agent in Braun recessed segmented troughs)
	opsCard(pal, "ana-direct-filters", func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(14), style.Align(style.Center)).Children(func() {
			// 时间
			ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text("时间").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.NoShrink(true))
				opsSegmentedWell(pal, "ana-range-well", func() {
					for _, opt := range []struct {
						val   string
						label string
					}{
						{"today", "今日"},
						{"7d", "近 7 天"},
						{"30d", "近 30 天"},
						{"all", "全部"},
					} {
						opt := opt
						seg := opsSegItem(pal, "ana-range-"+opt.val, opt.label, rangeStr == opt.val)
						seg.OnClick(func() {
							if rangeStr == opt.val {
								return
							}
							p.mu.Lock()
							p.analytics.directRange = opt.val
							p.mu.Unlock()
							p.bump()
							p.loadDirectUsage()
						})
					}
				})
			})

			// 服务器 (only when len(servers) > 0)
			if len(knownServers) > 0 {
				ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("服务器").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.NoShrink(true))
					opsSegmentedWell(pal, "ana-srv-well", func() {
						allSeg := opsSegItem(pal, "ana-srv-all", "全部服务器", connID == "all")
						allSeg.OnClick(func() {
							selectServer("all")
						})
						for _, s := range knownServers {
							s := s
							seg := opsSegItem(pal, "ana-srv-"+s.ID, nonEmpty(s.Name, s.ID), connID == s.ID)
							seg.OnClick(func() {
								selectServer(s.ID)
							})
						}
					})
				})
			}

			// Agent
			ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text("Agent").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.NoShrink(true))
				opsSegmentedWell(pal, "ana-surf-well", func() {
					for _, opt := range []struct {
						val   string
						label string
					}{
						{"all", "全部"},
						{"antigravity", "Antigravity"},
						{"codex", "Codex"},
						{"grok", "Grok"},
						{"hermes", "Hermes"},
					} {
						opt := opt
						seg := opsSegItem(pal, "ana-surf-"+opt.val, opt.label, surface == opt.val)
						seg.OnClick(func() {
							if surface == opt.val {
								return
							}
							p.mu.Lock()
							p.analytics.directSurface = opt.val
							p.mu.Unlock()
							p.bump()
							p.loadDirectUsage()
						})
					}
				})
			})
		})
	})

	if data != nil && data.DaemonUpgradeRequired {
		ui.Row().
			Key("ana-daemon-upgrade-alert").
			Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.AmberSoft), style.BorderWidth(1), style.BorderColor(pal.Amber)).
			Children(func() {
				opsIcon("alert-triangle", 14, pal.Amber)
				ui.Text("当前运行的小内核尚未支持原生会话聚合查询，请在系统托盘点击“小内核 → 更新小内核”以加载完整的 Antigravity 步骤级历史统计。").
					Style(style.FontSize(12), style.TextColor(pal.Amber), style.Grow(1), style.MinWidth(0))
			})
	}

	if loading && data == nil {
		ui.Row().
			Key("ana-direct-loading").
			Style(style.Width(style.Percent(100)), style.Padding(28, 16), style.Gap(10), style.Justify(style.Center), style.Align(style.Center), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
			Children(func() {
				theme.LiveSpinner(pal, 16)
				ui.Text("正在读取会话 Token 统计…").Style(style.FontSize(13), style.TextColor(pal.Muted))
			})
		return
	}

	if errMsg != "" {
		opsErrorBanner(pal, errMsg, func() { p.loadDirectUsage() })
		if data == nil {
			return
		}
	}

	if data == nil {
		opsEmptyState(pal, "bolt", "所选时间与筛选范围内暂无会话 Token 消耗", "连接后端后点击「刷新」加载实时会话用量统计")
		return
	}

	sum := data.Summary
	totalTokens := sum.TotalTokens
	inputTokens := sum.InputTokens
	outputTokens := sum.OutputTokens
	cacheReadTokens := sum.CacheReadInputTokens
	if cacheReadTokens == 0 {
		cacheReadTokens = sum.CachedInputTokens
	}
	reasoningTokens := sum.ReasoningOutputTokens
	requests := sum.Requests
	cacheHitRatio := clamp01(sum.CacheHitRate)
	cacheHitPct := cacheHitRatio * 100
	activeSessions := sum.ActiveSessions
	activeAgents := sum.ActiveAgents
	activeServers := sum.ActiveServers
	if activeServers == 0 && len(data.DirectAgents) > 0 {
		seen := make(map[string]struct{}, len(data.DirectAgents))
		for _, ag := range data.DirectAgents {
			if strings.TrimSpace(ag.ConnectionID) != "" {
				seen[ag.ConnectionID] = struct{}{}
			}
		}
		activeServers = len(seen)
	}
	selectedServerName := connID
	for _, s := range knownServers {
		if s.ID == connID && s.Name != "" {
			selectedServerName = s.Name
			break
		}
	}
	if selectedServerName == connID {
		for _, ag := range data.DirectAgents {
			if ag.ConnectionID == connID && ag.ConnectionName != "" {
				selectedServerName = ag.ConnectionName
				break
			}
		}
	}
	avgPerStep := int64(0)
	if requests > 0 {
		avgPerStep = int64(math.Round(float64(totalTokens) / float64(requests)))
	}

	// 4-Column KPI Ledger
	ui.Row().
		Key("ana-direct-kpi-ledger").
		Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10), style.Align(style.Stretch)).
		Children(func() {
			// Cell 1 (Hero): 总消耗 Token + 3-segment composition bar
			ui.Column().
				Key("ana-kpi-total").
				Style(style.Grow(1), style.MinWidth(220), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Overflow(style.Clip)).
				Children(func() {
					ui.Box().Style(style.Width(style.Percent(100)), style.Height(3), style.Background(pal.Orange))
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(13, 16, 14, 16), style.Gap(8)).Children(func() {
						ui.Text("总消耗 Token").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
						ui.Text(formatTokens(totalTokens)).Style(style.Font("monospace"), style.FontSize(24), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
						renderTokenCompositionBar(pal, cacheReadTokens, inputTokens, outputTokens, 6)
						ui.Textf("未缓存输入 %s · 输出 %s", formatTokens(inputTokens), formatTokens(outputTokens)).
							Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
					})
				})

			// Cell 2: 缓存命中率 + GPU-drawn circular RingGauge
			cacheValStr := "—"
			cacheValCol := pal.Ink
			ringRatio := 0.0
			if totalTokens > 0 {
				cacheValStr = fmt.Sprintf("%.1f%%", cacheHitPct)
				ringRatio = cacheHitRatio
				if cacheHitPct >= 50 {
					cacheValCol = pal.Emerald
				}
			}
			ui.Column().
				Key("ana-kpi-cache").
				Style(style.Grow(1), style.MinWidth(210), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(16, 16, 14, 16), style.Gap(8)).
				Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(10), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
							ui.Text("缓存命中率").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
							ui.Text(cacheValStr).Style(style.Font("monospace"), style.FontSize(24), style.FontWeight(style.Bold), style.TextColor(cacheValCol), style.SingleLine(true))
						})
						renderRingGauge(pal, "ana-cache-ring", ringRatio, pal.Emerald, 40)
					})
					ui.Textf("缓存读取 %s", formatTokens(cacheReadTokens)).
						Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})

			// Cell 3: 推理步数 / 请求
			reqSub := "原生步骤精确计量"
			if reasoningTokens > 0 {
				if avgPerStep > 0 {
					reqSub = fmt.Sprintf("含思考 %s · 均 %s/步", formatTokens(reasoningTokens), formatTokens(avgPerStep))
				} else {
					reqSub = fmt.Sprintf("含思考 %s", formatTokens(reasoningTokens))
				}
			} else if avgPerStep > 0 {
				reqSub = fmt.Sprintf("平均每步 %s", formatTokens(avgPerStep))
			}
			ui.Column().
				Key("ana-kpi-reqs").
				Style(style.Grow(1), style.MinWidth(200), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(16, 16, 14, 16), style.Gap(8)).
				Children(func() {
					ui.Column().Style(style.Gap(4)).Children(func() {
						ui.Text("推理步数 / 请求").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
						ui.Text(formatCommaInt(requests)).Style(style.Font("monospace"), style.FontSize(24), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
					})
					ui.Text(reqSub).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})

			// Cell 4: 活跃会话
			var sessSub string
			if connID == "all" {
				if activeServers > 0 {
					sessSub = fmt.Sprintf("%s 台服务器 · %s 个 Agent", formatCommaInt(int64(activeServers)), formatCommaInt(int64(activeAgents)))
				} else {
					sessSub = fmt.Sprintf("%s 个 Agent 节点", formatCommaInt(int64(activeAgents)))
				}
			} else {
				sessSub = fmt.Sprintf("%s · %s 个 Agent", selectedServerName, formatCommaInt(int64(activeAgents)))
			}
			ui.Column().
				Key("ana-kpi-sessions").
				Style(style.Grow(1), style.MinWidth(190), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(16, 16, 14, 16), style.Gap(8)).
				Children(func() {
					ui.Column().Style(style.Gap(4)).Children(func() {
						ui.Text("活跃会话").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
						ui.Text(formatCommaInt(int64(activeSessions))).Style(style.Font("monospace"), style.FontSize(24), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
					})
					ui.Text(sessSub).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
		})

	if totalTokens == 0 && requests == 0 {
		opsEmptyState(pal, "bolt", "所选时间与筛选范围内暂无会话 Token 消耗", "尝试切换更长的时间范围或选择「全部服务器」")
		return
	}

	// Daily Trend Chart (每日消耗趋势)
	if len(data.Days) > 0 {
		opsCard(pal, "ana-trend-card", func() {
			var peakDay api.DirectUsageDay
			for _, d := range data.Days {
				if d.TotalTokens > peakDay.TotalTokens {
					peakDay = d
				}
			}
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.Gap(8), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Text("每日消耗趋势").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
					if len(data.Days) > 1 && peakDay.TotalTokens > 0 {
						opsPill(pal, fmt.Sprintf("峰值 %s · %s", shortDateLabel(peakDay.Date), formatTokens(peakDay.TotalTokens)), pal.OrangeSoft, pal.Orange)
					}
					ui.Textf("共 %d 天有活跃记录", len(data.Days)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.NoShrink(true))
				})
			renderDailyTrendChart(pal, data.Days, totalTokens, inputTokens, cacheReadTokens, outputTokens)
		})
	}

	// 2-Column Distribution Grid (模型消耗分布 | 服务器 / Agent 分布)
	ui.Row().
		Key("ana-dist-grid").
		Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(14), style.Align(style.Stretch)).
		Children(func() {
			// Left card: 模型消耗分布
			ui.Column().Style(style.Grow(1), style.MinWidth(320)).Children(func() {
				opsCard(pal, "ana-models-dist-card", func() {
					ui.Row().
						Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							ui.Text("模型消耗分布").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
							ui.Textf("%d 个模型", len(data.Models)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
						})

					if len(data.Models) == 0 {
						opsEmptyState(pal, "bolt", "暂无模型分布数据", "")
					} else {
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(12)).Children(func() {
							for idx, m := range data.Models {
								m := m
								share := clamp01(m.ShareRatio) * 100
								if share == 0 && totalTokens > 0 && m.TotalTokens > 0 {
									share = clamp01(float64(m.TotalTokens)/float64(totalTokens)) * 100
								}
								dotCol := modelAccentColor(m.Model, m.Provider)
								barCol := dotCol
								if idx == 0 {
									barCol = pal.Orange
								}
								mCache := m.CacheReadInputTokens
								if mCache == 0 {
									mCache = m.CachedInputTokens
								}
								ui.Column().Key(fmt.Sprintf("ana-model-%d-%s", idx, m.Model)).Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
									ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
										theme.StatusDot(dotCol, 8)
										ui.Text(nonEmpty(m.Model, "unknown")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
										if m.Provider != "" {
											opsPill(pal, m.Provider, pal.WellBg, pal.Muted)
										}
										ui.Text(formatTokens(m.TotalTokens)).Style(style.Font("monospace"), style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.NoShrink(true))
										ui.Textf("%.1f%%", share).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.NoShrink(true))
									})
									opsProgressBar(pal, share, barCol)
									ui.Textf("%s 步 · 输入 %s · 缓存 %s · 输出 %s",
										formatCommaInt(m.Requests),
										formatTokens(m.InputTokens),
										formatTokens(mCache),
										formatTokens(m.OutputTokens),
									).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
								})
							}
						})
					}
				})
			})

			// Right card: 服务器 / Agent 分布
			ui.Column().Style(style.Grow(1), style.MinWidth(320)).Children(func() {
				opsCard(pal, "ana-agents-dist-card", func() {
					ui.Row().
						Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							ui.Text("服务器 / Agent 分布").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
							ui.Textf("%d 个节点", len(data.DirectAgents)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
						})

					if len(data.DirectAgents) == 0 {
						opsEmptyState(pal, "server", "暂无 Agent 节点统计", "")
					} else {
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(12)).Children(func() {
							for idx, ag := range data.DirectAgents {
								ag := ag
								share := clamp01(ag.ShareRatio) * 100
								if share == 0 && totalTokens > 0 && ag.TotalTokens > 0 {
									share = clamp01(float64(ag.TotalTokens)/float64(totalTokens)) * 100
								}
								isFilteredServer := ag.ConnectionID != "" && connID == ag.ConnectionID
								barCol := pal.Orange
								if idx == 0 {
									barCol = pal.Ink
								}
								ui.Column().Key(fmt.Sprintf("ana-ag-%d-%s", idx, ag.AgentID)).Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
									ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
										ui.Text(nonEmpty(ag.Name, ag.AgentID)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
										connLabel := nonEmpty(ag.ConnectionName, ag.ConnectionID)
										if ag.ConnectionID != "" && connLabel != "" {
											srvChip := opsChipButton(pal, fmt.Sprintf("ana-ag-srv-%d-%s", idx, ag.ConnectionID), connLabel, isFilteredServer)
											srvChip.OnClick(func() {
												if isFilteredServer {
													selectServer("all")
												} else {
													selectServer(ag.ConnectionID)
												}
											})
										} else if connLabel != "" {
											opsPill(pal, connLabel, pal.WellBg, pal.Muted)
										}
										ui.Text(formatTokens(ag.TotalTokens)).Style(style.Font("monospace"), style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.NoShrink(true))
										ui.Textf("%.1f%%", share).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.NoShrink(true))
									})
									opsProgressBar(pal, share, barCol)
									ui.Textf("%s 个会话 · %s 步 · 缓存命中 %.1f%%",
										formatCommaInt(int64(ag.Sessions)),
										formatCommaInt(ag.Requests),
										clamp01(ag.CacheHitRate)*100,
									).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
								})
							}
						})
					}
				})
			})
		})

	// 会话消耗排行 (directSessions[] table)
	if len(data.DirectSessions) > 0 {
		var maxSessionTokens int64 = 1
		for _, s := range data.DirectSessions {
			if s.TotalTokens > maxSessionTokens {
				maxSessionTokens = s.TotalTokens
			}
		}

		// Snapshot live session titles from Store if available
		storeTitles := make(map[string]string)
		if p.store != nil {
			p.store.Read(func(st *state.State) {
				for k, sess := range st.Sessions {
					if strings.TrimSpace(sess.Title) != "" {
						storeTitles[k] = strings.TrimSpace(sess.Title)
					}
				}
			})
		}

		opsCard(pal, "ana-sessions-rank-card", func() {
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Text("会话消耗排行").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
					ui.Textf("前 %d 个高消耗会话", len(data.DirectSessions)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
				})

			// Table Header
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Padding(7, 10), style.Radius(6), style.Background(pal.WellBg), style.Gap(8), style.Align(style.Center)).
				Children(func() {
					ui.Text("会话").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Grow(3), style.MinWidth(180))
					ui.Text("服务器 / Agent").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(155), style.NoShrink(true))
					ui.Text("模型").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(135), style.NoShrink(true))
					ui.Text("步数").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(62), style.NoShrink(true))
					ui.Text("输入 / 缓存 / 输出").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(155), style.NoShrink(true))
					ui.Text("总消耗").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(92), style.NoShrink(true))
				})

			// Table Rows
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
				for idx, row := range data.DirectSessions {
					row := row
					title := strings.TrimSpace(storeTitles[api.ScopeKey(row.AgentID, row.SessionID)])
					if title == "" {
						title = strings.TrimSpace(row.Title)
					}
					if title == "" {
						title = row.SessionID
					}
					rankStr := fmt.Sprintf("%02d", idx+1)
					rankCol := pal.Muted
					if idx < 3 {
						rankCol = pal.Orange
					}
					barPct := math.Max(3, float64(row.TotalTokens)/float64(maxSessionTokens)*100)

					ui.Row().
						Key(fmt.Sprintf("ana-sess-%d-%s", idx, row.SessionID)).
						Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Radius(7), style.Background(condColor(idx%2 == 0, pal.CardActive, pal.CardBg)), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(8), style.Align(style.Center)).
						Children(func() {
							// Session column: rank badge + clickable title & workspace
							sessCell := ui.Row().
								Key(fmt.Sprintf("ana-sess-open-%d-%s", idx, row.SessionID)).
								Style(style.Grow(3), style.MinWidth(180), style.Gap(8), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(title)

							sessCell.Children(func() {
								ui.Text(rankStr).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(rankCol), style.Width(22), style.NoShrink(true))
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
									ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Ink), style.Hover(style.TextColor(pal.Orange)), style.SingleLine(true), style.Ellipsis("…"))
									if strings.TrimSpace(row.Workspace) != "" {
										ui.Text(row.Workspace).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
									}
								})
							})
							sessCell.OnClick(func() {
								if p.cb.OnOpenSession != nil {
									p.cb.OnOpenSession(row.AgentID, row.SessionID)
								}
							})

							// 服务器 / Agent
							ui.Row().Style(style.Width(155), style.NoShrink(true), style.Gap(5), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
								ui.Text(nonEmpty(row.AgentName, row.AgentID)).Style(style.FontSize(12), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
								if row.ConnectionName != "" {
									opsPill(pal, row.ConnectionName, pal.WellBg, pal.Muted)
								}
							})

							// 模型
							ui.Row().Style(style.Width(135), style.NoShrink(true), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
								ui.Box().Style(style.Padding(2, 6), style.Radius(5), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
									ui.Text(nonEmpty(row.Model, "—")).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
								})
							})

							// 步数
							ui.Text(formatCommaInt(row.Requests)).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(pal.Ink), style.Width(62), style.NoShrink(true), style.SingleLine(true))

							// 输入 / 缓存 / 输出
							ui.Textf("%s / %s / %s",
								formatTokens(row.InputTokens),
								formatTokens(row.CacheReadInputTokens),
								formatTokens(row.OutputTokens),
							).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.Width(155), style.NoShrink(true), style.SingleLine(true), style.Ellipsis("…"))

							// 总消耗 + mini bar
							ui.Column().Style(style.Width(92), style.NoShrink(true), style.Gap(4)).Children(func() {
								ui.Text(formatTokens(row.TotalTokens)).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
								opsProgressBar(pal, barPct, pal.Orange)
							})
						})
				}
			})
		})
	}
}

func (p *Page) renderAgentUsageView(pal theme.Palette) {
	p.mu.RLock()
	rangeStr := nonEmpty(p.analytics.agentRange, "7d")
	loading := p.analytics.agentLoading
	errMsg := p.analytics.agentErr
	data := p.analytics.agentData
	p.mu.RUnlock()

	// Header: 星序 CLI 使用统计 + subtitle + 刷新
	ui.Row().
		Key("ana-agent-header").
		Style(style.Width(style.Percent(100)), style.Gap(12), style.Align(style.Center), style.Wrap(true)).
		Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(220), style.Gap(3)).Children(func() {
				ui.Text("星序 CLI 使用统计").Style(style.FontSize(18), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
				ui.Text("统计 CLI 和其他非浏览器 Agent API 调用，启用后开始记录。未识别身份的调用单独列出。").
					Style(style.FontSize(12), style.TextColor(pal.Muted))

			})
			refBtn := opsButton(pal, "ana-agent-refresh", "refresh", "刷新", false, loading)
			refBtn.OnClick(func() {
				p.loadAgentUsage()
			})
		})

	// Filter Bar (时间: 近 24 小时 | 近 7 天 | 近 30 天 | 全部 in Braun recessed segmented trough)
	opsCard(pal, "ana-agent-filters", func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text("时间").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.NoShrink(true))
			opsSegmentedWell(pal, "ana-cli-range-well", func() {
				for _, opt := range []struct {
					val   string
					label string
				}{
					{"24h", "近 24 小时"},
					{"7d", "近 7 天"},
					{"30d", "近 30 天"},
					{"all", "全部"},
				} {
					opt := opt
					seg := opsSegItem(pal, "ana-cli-range-"+opt.val, opt.label, rangeStr == opt.val)
					seg.OnClick(func() {
						if rangeStr == opt.val {
							return
						}
						p.mu.Lock()
						p.analytics.agentRange = opt.val
						p.mu.Unlock()
						p.bump()
						p.loadAgentUsage()
					})
				}
			})
		})
	})

	if loading && data == nil {
		ui.Row().
			Key("ana-agent-loading").
			Style(style.Width(style.Percent(100)), style.Padding(28, 16), style.Gap(10), style.Justify(style.Center), style.Align(style.Center), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
			Children(func() {
				theme.LiveSpinner(pal, 16)
				ui.Text("正在读取使用统计…").Style(style.FontSize(13), style.TextColor(pal.Muted))
			})
		return
	}

	if errMsg != "" {
		opsErrorBanner(pal, errMsg, func() { p.loadAgentUsage() })
		if data == nil {
			return
		}
	}

	if data == nil {
		opsEmptyState(pal, "terminal", "此时间范围内暂无调用记录", "点击「刷新」同步 CLI 调用统计")
		return
	}

	calls := data.Summary.Calls
	succeeded := data.Summary.Succeeded
	failed := data.Summary.Failed
	activeAgents := data.Summary.ActiveAgents
	successRatio := 0.0
	if calls > 0 {
		successRatio = clamp01(float64(succeeded) / float64(calls))
	}

	// 4-Column KPI Ledger
	ui.Row().
		Key("ana-agent-kpi-ledger").
		Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10), style.Align(style.Stretch)).
		Children(func() {
			// Cell 1: 调用次数
			ui.Column().
				Key("ana-cli-kpi-calls").
				Style(style.Grow(1), style.MinWidth(200), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Overflow(style.Clip)).
				Children(func() {
					ui.Box().Style(style.Width(style.Percent(100)), style.Height(3), style.Background(pal.Orange))
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(13, 16, 14, 16), style.Gap(8)).Children(func() {
						ui.Text("调用次数").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
						ui.Text(formatCommaInt(calls)).Style(style.Font("monospace"), style.FontSize(24), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
						ui.Textf("成功 %s 次", formatCommaInt(succeeded)).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
					})
				})

			// Cell 2: 请求成功率 + GPU RingGauge
			rateStr := "—"
			rateCol := pal.Ink
			ringCol := pal.Ink
			rateSub := "暂无样本"
			if calls > 0 {
				rateStr = fmt.Sprintf("%.1f%%", successRatio*100)
				rateSub = fmt.Sprintf("%s / %s 响应正常", formatCommaInt(succeeded), formatCommaInt(calls))
				if successRatio >= 0.9 {
					rateCol = pal.Emerald
					ringCol = pal.Emerald
				} else {
					ringCol = pal.Orange
				}
			}
			ui.Column().
				Key("ana-cli-kpi-rate").
				Style(style.Grow(1), style.MinWidth(210), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(16, 16, 14, 16), style.Gap(8)).
				Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(10), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
							ui.Text("请求成功率").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
							ui.Text(rateStr).Style(style.Font("monospace"), style.FontSize(24), style.FontWeight(style.Bold), style.TextColor(rateCol), style.SingleLine(true))
						})
						renderRingGauge(pal, "ana-cli-success-ring", successRatio, ringCol, 40)
					})
					ui.Text(rateSub).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})

			// Cell 3: 活跃 Agent
			ui.Column().
				Key("ana-cli-kpi-agents").
				Style(style.Grow(1), style.MinWidth(190), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(16, 16, 14, 16), style.Gap(8)).
				Children(func() {
					ui.Column().Style(style.Gap(4)).Children(func() {
						ui.Text("活跃 Agent").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
						ui.Text(formatCommaInt(activeAgents)).Style(style.Font("monospace"), style.FontSize(24), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
					})
					ui.Textf("覆盖 %s 项能力", formatCommaInt(int64(len(data.Capabilities)))).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
				})

			// Cell 4: 失败次数
			failCol := pal.Ink
			failSub := "运行稳定"
			if failed > 0 {
				failCol = pal.Red
				if calls > 0 {
					failSub = fmt.Sprintf("失败率 %.1f%%", float64(failed)*100/float64(calls))
				}
			}
			ui.Column().
				Key("ana-cli-kpi-failed").
				Style(style.Grow(1), style.MinWidth(190), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(16, 16, 14, 16), style.Gap(8)).
				Children(func() {
					ui.Column().Style(style.Gap(4)).Children(func() {
						ui.Text("失败次数").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
						ui.Text(formatCommaInt(failed)).Style(style.Font("monospace"), style.FontSize(24), style.FontWeight(style.Bold), style.TextColor(failCol), style.SingleLine(true))
					})
					ui.Text(failSub).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
				})
		})

	if calls == 0 {
		opsEmptyState(pal, "terminal", "此时间范围内暂无调用记录", "CLI 或外部 Agent 调用星序 API 后将自动在此汇总")
		return
	}

	var maxAgentCalls int64 = 1
	for _, ag := range data.Agents {
		if ag.Calls > maxAgentCalls {
			maxAgentCalls = ag.Calls
		}
	}
	var maxCapCalls int64 = 1
	for _, cp := range data.Capabilities {
		if cp.Calls > maxCapCalls {
			maxCapCalls = cp.Calls
		}
	}

	// 2-Column Breakdown: Agent 调用 | 能力调用
	ui.Row().
		Key("ana-cli-grid-2").
		Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(14), style.Align(style.Stretch)).
		Children(func() {
			// Left: Agent 调用
			ui.Column().Style(style.Grow(1), style.MinWidth(320)).Children(func() {
				opsCard(pal, "ana-cli-agents-card", func() {
					ui.Row().
						Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							ui.Text("Agent 调用").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
							ui.Textf("%d 个来源", len(data.Agents)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
						})

					ui.Row().Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Radius(6), style.Background(pal.WellBg), style.Gap(8)).Children(func() {
						ui.Text("Agent").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Grow(1))
						ui.Text("调用").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(68), style.NoShrink(true))
						ui.Text("失败").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(56), style.NoShrink(true))
					})

					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
						for idx, ag := range data.Agents {
							ag := ag
							pct := math.Max(4, float64(ag.Calls)/float64(maxAgentCalls)*100)
							label := cliAgentLabel(ag.AgentID, ag.Name)
							failCol := pal.Muted
							if ag.Failed > 0 {
								failCol = pal.Red
							}
							ui.Row().
								Key(fmt.Sprintf("ana-cli-ag-%d-%s", idx, ag.AgentID)).
								Style(style.Width(style.Percent(100)), style.Padding(7, 10), style.Radius(7), style.Background(condColor(idx%2 == 0, pal.CardActive, pal.CardBg)), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(8), style.Align(style.Center)).
								Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
										ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
										if ag.AgentID != "" && ag.Name != "" && ag.Name != ag.AgentID {
											ui.Text(ag.AgentID).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
										}
										opsProgressBar(pal, pct, pal.Orange)
									})
									ui.Text(formatCommaInt(ag.Calls)).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Width(68), style.NoShrink(true))
									ui.Text(formatCommaInt(ag.Failed)).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(failCol), style.Width(56), style.NoShrink(true))
								})
						}
					})
				})
			})

			// Right: 能力调用
			ui.Column().Style(style.Grow(1), style.MinWidth(320)).Children(func() {
				opsCard(pal, "ana-cli-caps-card", func() {
					ui.Row().
						Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							ui.Text("能力调用").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
							ui.Textf("%d 项能力", len(data.Capabilities)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
						})

					ui.Row().Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Radius(6), style.Background(pal.WellBg), style.Gap(8)).Children(func() {
						ui.Text("能力").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Grow(1))
						ui.Text("调用").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(68), style.NoShrink(true))
						ui.Text("失败").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(56), style.NoShrink(true))
					})

					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
						for idx, item := range data.Capabilities {
							item := item
							pct := math.Max(4, float64(item.Calls)/float64(maxCapCalls)*100)
							capText := item.Capability
							if capText == "" || capText == "unknown" {
								capText = "未知能力"
							}
							failCol := pal.Muted
							if item.Failed > 0 {
								failCol = pal.Red
							}
							ui.Row().
								Key(fmt.Sprintf("ana-cli-cap-%d-%s", idx, item.Capability)).
								Style(style.Width(style.Percent(100)), style.Padding(7, 10), style.Radius(7), style.Background(condColor(idx%2 == 0, pal.CardActive, pal.CardBg)), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(8), style.Align(style.Center)).
								Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
										ui.Row().Children(func() {
											ui.Box().Style(style.Padding(2, 7), style.Radius(5), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
												ui.Text(capText).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
											})
										})
										opsProgressBar(pal, pct, pal.Ink)
									})
									ui.Text(formatCommaInt(item.Calls)).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Width(68), style.NoShrink(true))
									ui.Text(formatCommaInt(item.Failed)).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(failCol), style.Width(56), style.NoShrink(true))
								})
						}
					})
				})
			})
		})

	// 最近调用 (recent[] table)
	if len(data.Recent) > 0 {
		opsCard(pal, "ana-cli-recent-card", func() {
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Text("最近调用").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
					ui.Textf("最近 %d 条", len(data.Recent)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
				})

			ui.Row().Style(style.Width(style.Percent(100)), style.Padding(7, 10), style.Radius(6), style.Background(pal.WellBg), style.Gap(8)).Children(func() {
				ui.Text("时间").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(122), style.NoShrink(true))
				ui.Text("Agent").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(110))
				ui.Text("能力").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Grow(2), style.MinWidth(140))
				ui.Text("结果").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(74), style.NoShrink(true))
				ui.Text("耗时").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(74), style.NoShrink(true))
			})

			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
				for idx, item := range data.Recent {
					item := item
					capText := item.Capability
					if capText == "" || capText == "unknown" {
						capText = "未知能力"
					}
					resBg, resFg, resLabel := pal.EmeraldSoft, pal.Emerald, "成功"
					if !item.Success {
						resBg, resFg, resLabel = pal.RedSoft, pal.Red, "失败"
					}
					durCol := pal.Ink
					durStr := fmt.Sprintf("%s ms", formatCommaInt(item.DurationMS))
					if item.DurationMS >= 1000 {
						durCol = pal.Amber
						durStr = fmt.Sprintf("%.1f s", float64(item.DurationMS)/1000.0)
					}

					ui.Row().
						Key(fmt.Sprintf("ana-cli-rec-%d-%s", idx, item.OccurredAt)).
						Style(style.Width(style.Percent(100)), style.Padding(7, 10), style.Radius(7), style.Background(condColor(idx%2 == 0, pal.CardActive, pal.CardBg)), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(8), style.Align(style.Center)).
						Children(func() {
							ui.Text(formatDateTimeSec(item.OccurredAt)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.Width(122), style.NoShrink(true), style.SingleLine(true))
							ui.Text(cliAgentLabel(item.AgentID, item.Name)).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(110), style.SingleLine(true), style.Ellipsis("…"))
							ui.Row().Style(style.Grow(2), style.MinWidth(140), style.Overflow(style.Clip)).Children(func() {
								ui.Box().Style(style.Padding(2, 7), style.Radius(5), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
									ui.Text(capText).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
								})
							})
							ui.Row().Style(style.Width(74), style.NoShrink(true), style.Align(style.Center)).Children(func() {
								ui.Row().Style(style.Padding(2, 8), style.Gap(5), style.Radius(99), style.Background(resBg), style.Align(style.Center), style.NoShrink(true)).Children(func() {
									theme.StatusDot(resFg, 6)
									ui.Text(resLabel).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(resFg), style.SingleLine(true))
								})
							})
							ui.Text(durStr).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(durCol), style.Width(74), style.NoShrink(true), style.SingleLine(true))
						})
				}
			})
		})
	}
}

// --- GPU Chart & Composition Primitives ---

// renderTokenCompositionBar draws the 3-segment stacked bar:
// Cache Read (emerald) + Uncached Input (blue) + Output (orange).
func renderTokenCompositionBar(pal theme.Palette, cacheRead, input, output int64, height float32) {
	denom := cacheRead + input + output
	if denom <= 0 {
		ui.Box().Style(style.Width(style.Percent(100)), style.Height(height), style.Radius(99), style.Background(pal.WellBg))
		return
	}
	cachePct := float32(cacheRead) / float32(denom) * 100
	inputPct := float32(input) / float32(denom) * 100
	outputPct := float32(output) / float32(denom) * 100

	ui.Row().
		Style(style.Width(style.Percent(100)), style.Height(height), style.Radius(99), style.Background(pal.WellBg), style.Gap(1), style.Overflow(style.Clip)).
		Children(func() {
			if cacheRead > 0 {
				ui.Box().Style(style.Width(style.Percent(cachePct)), style.Height(height), style.Background(pal.Emerald))
			}
			if input > 0 {
				ui.Box().Style(style.Width(style.Percent(inputPct)), style.Height(height), style.Background(pal.Blue))
			}
			if output > 0 {
				ui.Box().Style(style.Width(style.Percent(outputPct)), style.Height(height), style.Background(pal.Orange))
			}
		})
}

// renderRingGauge renders a GPU-accelerated circular ring gauge via ui.Painter:
// circular track ring + smooth arc polyline starting at 12 o'clock.
func renderRingGauge(pal theme.Palette, key string, ratio float64, arcColor style.Color, size float32) {
	clamped := clamp01(ratio)
	if arcColor == (style.Color{}) {
		arcColor = pal.Emerald
	}
	ui.Box().Key(key).
		Style(style.Width(size), style.Height(size), style.NoShrink(true)).
		Label(fmt.Sprintf("%.1f%%", clamped*100)).
		Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.W <= 4 || r.H <= 4 {
				return
			}
			strokeW := float32(3.5)
			cx := r.X + r.W/2
			cy := r.Y + r.H/2
			rad := min(r.W, r.H)/2 - strokeW
			if rad <= 1 {
				return
			}
			// Circular background track
			painter.Border(
				ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2},
				pal.WellBg,

				strokeW, rad,
			)
			if clamped <= 0.001 {
				return
			}
			// Smooth arc polyline sweeping clockwise from -pi/2
			const maxSegs = 56
			segs := int(math.Ceil(clamped * maxSegs))
			if segs < 2 {
				segs = 2
			}
			sweep := clamped * 2 * math.Pi
			pts := make([][2]float32, 0, segs+1)
			startAngle := -math.Pi / 2
			for i := 0; i <= segs; i++ {
				ang := startAngle + sweep*float64(i)/float64(segs)
				px := cx + float32(math.Cos(ang))*rad
				py := cy + float32(math.Sin(ang))*rad
				pts = append(pts, [2]float32{px, py})
			}
			painter.StrokePolyline(pts, strokeW, arcColor)

			// Rounded end caps for crisp SVG-like finish
			capR := strokeW / 2
			first := pts[0]
			last := pts[len(pts)-1]
			painter.Fill(ui.Rect{X: first[0] - capR, Y: first[1] - capR, W: strokeW, H: strokeW}, arcColor, capR)
			painter.Fill(ui.Rect{X: last[0] - capR, Y: last[1] - capR, W: strokeW, H: strokeW}, arcColor, capR)
		})
}

// renderDailyTrendChart renders the single-day stacked bar (when len(days)==1) or
// the GPU-drawn vertical bar chart via ui.Painter (Height 196, when len(days)>1).
func renderDailyTrendChart(

	pal theme.Palette,
	days []api.DirectUsageDay,
	totalTokens, inputTokens, cacheReadTokens, outputTokens int64,
) {
	if len(days) == 1 {
		day := days[0]
		denom := inputTokens + cacheReadTokens + outputTokens
		if denom <= 0 {
			denom = 1
		}
		cachePct := float64(cacheReadTokens) / float64(denom) * 100
		inputPct := float64(inputTokens) / float64(denom) * 100
		outputPct := float64(outputTokens) / float64(denom) * 100

		ui.Column().Key("ana-trend-single").Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(12), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Padding(3, 9), style.Radius(6), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
					ui.Text(day.Date).Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
				})
				ui.Box().Style(style.Grow(1), style.MinWidth(80)).Children(func() {
					renderTokenCompositionBar(pal, cacheReadTokens, inputTokens, outputTokens, 14)
				})
				ui.Textf("%s · %s 步", formatTokens(day.TotalTokens), formatCommaInt(day.Requests)).
					Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.NoShrink(true), style.SingleLine(true))
			})

			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(16), style.Align(style.Center)).Children(func() {
				renderTrendLegendItem(pal, pal.Emerald, fmt.Sprintf("缓存读取 %s (%s)", formatTokens(cacheReadTokens), pctText(totalTokens, cachePct)))
				renderTrendLegendItem(pal, pal.Blue, fmt.Sprintf("未缓存输入 %s (%s)", formatTokens(inputTokens), pctText(totalTokens, inputPct)))
				renderTrendLegendItem(pal, pal.Orange, fmt.Sprintf("输出 %s (%s)", formatTokens(outputTokens), pctText(totalTokens, outputPct)))
			})
		})
		return
	}

	// Multi-day GPU vertical bar chart via ui.Painter
	daysCopy := append([]api.DirectUsageDay(nil), days...)
	ui.Box().Key("ana-daily-bar-chart").
		Style(style.Width(style.Percent(100)), style.Height(196)).
		Label("每日消耗趋势柱状图").
		Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.W <= 80 || r.H <= 50 || len(daysCopy) == 0 {
				return
			}
			var maxTok int64 = 1
			for _, d := range daysCopy {
				if d.TotalTokens > maxTok {
					maxTok = d.TotalTokens
				}
			}

			padL := float32(62)
			padR := float32(14)
			padT := float32(20)
			padB := float32(28)
			plotW := r.W - padL - padR
			plotH := r.H - padT - padB
			if plotW <= 10 || plotH <= 10 {
				return
			}

			// 3 horizontal grid lines (0%, 50%, 100%) + Y-axis token labels
			gridCol := pal.Border
			axisSize := float32(10.5)
			for _, tick := range []float32{0, 0.5, 1.0} {
				y := r.Y + padT + plotH*(1-tick)
				painter.Line(r.X+padL, y, r.X+r.W-padR, y, 1, gridCol)
				lbl := "0"
				if tick > 0 {
					lbl = formatTokens(int64(math.Round(float64(maxTok) * float64(tick))))
				}
				l := painter.ShapeText(lbl, style.FontSize(axisSize), 0)
				tx := r.X + padL - 8 - l.Width
				if tx < r.X+2 {
					tx = r.X + 2
				}
				painter.Text(l, tx, y-axisSize*0.62, pal.Muted)
			}

			n := len(daysCopy)
			step := plotW / float32(n)
			barW := step * 0.56
			if barW < 8 {
				barW = 8
			}
			if barW > 36 {
				barW = 36
			}
			if barW > step-2 && step > 3 {
				barW = step - 2
			}
			labelStride := (n + 7) / 8
			if labelStride < 1 {
				labelStride = 1
			}

			normalBarCol := pal.Ink.Alpha(0.78)
			if pal.Dark {
				normalBarCol = pal.Blue.Alpha(0.75)
			}

			for idx, day := range daysCopy {
				val := day.TotalTokens
				h := float32(0)
				if val > 0 {
					h = float32(float64(val) / float64(maxTok) * float64(plotH))
					if h < 3 {
						h = 3
					}
				}
				bx := r.X + padL + float32(idx)*step + (step-barW)/2
				by := r.Y + padT + plotH - h
				isPeak := val == maxTok && val > 0

				barCol := normalBarCol
				if isPeak {
					barCol = pal.Orange
				}
				if h > 0 {
					painter.Fill(ui.Rect{X: bx, Y: by, W: barW, H: h}, barCol, 3)
				}
				if isPeak {
					peakLbl := formatTokens(val)
					pl := painter.ShapeText(peakLbl, style.FontSize(10), 0)
					px := bx + barW/2 - pl.Width/2
					if px < r.X+padL {
						px = r.X + padL
					}
					if px+pl.Width > r.X+r.W-padR {
						px = r.X + r.W - padR - pl.Width
					}
					painter.Text(pl, px, by-14, pal.Orange)
				}

				showLabel := idx == 0 || idx == n-1 || idx%labelStride == 0
				if showLabel {
					dl := shortDateLabel(day.Date)
					dlLayout := painter.ShapeText(dl, style.FontSize(axisSize), 0)
					dx := bx + barW/2 - dlLayout.Width/2
					if dx < r.X+padL {
						dx = r.X + padL
					}
					if dx+dlLayout.Width > r.X+r.W-4 {
						dx = r.X + r.W - 4 - dlLayout.Width
					}
					painter.Text(dlLayout, dx, r.Y+padT+plotH+8, pal.Muted)
				}
			}
		})

	// Multi-day legend bar matching DirectTokenUsageView.tsx
	ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(16), style.Align(style.Center)).Children(func() {
		renderTrendLegendItem(pal, pal.Orange, "峰值日消耗")
		barSwatch := pal.Ink.Alpha(0.78)
		if pal.Dark {
			barSwatch = pal.Blue.Alpha(0.75)
		}
		renderTrendLegendItem(pal, barSwatch, "日总 Token")
		renderTrendLegendItem(pal, pal.Emerald, fmt.Sprintf("缓存读取 %s", formatTokens(cacheReadTokens)))
		renderTrendLegendItem(pal, pal.Blue, fmt.Sprintf("未缓存输入 %s", formatTokens(inputTokens)))
	})
}

func renderTrendLegendItem(pal theme.Palette, swatch style.Color, label string) {
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Box().Style(style.Width(9), style.Height(9), style.Radius(2), style.Background(swatch), style.NoShrink(true))
		ui.Text(label).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true))
	})
}

func pctText(total int64, pct float64) string {
	if total <= 0 {
		return "0%"
	}
	return fmt.Sprintf("%.1f%%", pct)
}

func shortDateLabel(dateStr string) string {
	s := strings.TrimSpace(dateStr)
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[5:10]
	}
	return s
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func cliAgentLabel(agentID, name string) string {
	if strings.TrimSpace(agentID) == "" {
		return "未识别"
	}
	if strings.TrimSpace(name) != "" {
		return name
	}
	return agentID
}

func formatDateTimeSec(ts string) string {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return "-"
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, ts); err == nil {
			return t.Local().Format("01-02 15:04:05")
		}
	}
	if len(ts) > 19 {
		return ts[:19]
	}
	return ts
}

// modelAccentColor mirrors frontend/src/features/analytics/usageFormat.ts getModelColor.
func modelAccentColor(model, provider string) style.Color {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "gpt-5.6-sol") || m == "sol":
		return style.Hex("#EF4444")
	case strings.Contains(m, "gpt-5.6-luna") || m == "luna":
		return style.Hex("#10B981")
	case strings.Contains(m, "deepseek"):
		return style.Hex("#3B82F6")
	case strings.Contains(m, "gemini"):
		return style.Hex("#2563EB")
	case strings.Contains(m, "guolian"):
		return style.Hex("#8B5CF6")
	case strings.Contains(m, "terra"):
		return style.Hex("#38BDF8")
	case strings.Contains(m, "grok"):
		return style.Hex("#06B6D4")
	case strings.Contains(m, "claude"):
		return style.Hex("#F97316")
	case strings.Contains(m, "astra"):
		return style.Hex("#A855F7")
	case m == "unknown":
		return style.Hex("#14B8A6")
	}
	// Deterministic vibrant fallback palette
	key := provider + "/" + model
	var h uint32
	for i := 0; i < len(key); i++ {
		h = h*31 + uint32(key[i])
	}
	fallbacks := []string{
		"#2563EB", "#D9531E", "#10B981", "#8B5CF6", "#06B6D4",
		"#F59E0B", "#EC4899", "#14B8A6", "#6366F1", "#E11D48",
	}
	return style.Hex(fallbacks[int(h)%len(fallbacks)])
}
