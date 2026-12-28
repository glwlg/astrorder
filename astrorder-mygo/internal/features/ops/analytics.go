package ops

import (
	"fmt"
	"math"
	"strings"
	"time"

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

func (p *Page) ensureAnalyticsLoaded(svc ui.Services) {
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
			p.loadAgentUsage(svc)
		}
		return
	}
	if !directReady {
		p.loadDirectUsage(svc)
	}
}

func (p *Page) refreshAnalytics(svc ui.Services) {
	p.mu.RLock()
	tab := p.analytics.subTab
	p.mu.RUnlock()
	if tab == "agent" {
		p.loadAgentUsage(svc)
		return
	}
	p.loadDirectUsage(svc)
}

func (p *Page) loadDirectUsage(svc ui.Services) {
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
	invalidateSafe(svc)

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
		invalidateSafe(svc)
	}(rangeStr, surface, connID, seq)
}

func (p *Page) loadAgentUsage(svc ui.Services) {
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
	invalidateSafe(svc)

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
		invalidateSafe(svc)
	}(rangeStr, seq)
}

func (p *Page) renderAnalytics(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	subTab := nonEmpty(p.analytics.subTab, "direct")
	p.mu.RUnlock()

	// Swiss Editorial Top Underline Tab Bar matching AnalyticsPage.tsx (会话 Token | CLI 使用)
	ui.Row(c).
		Key("ana-subtabs").
		WidthPercent(100).
		Padding(0, 4, 0, 4).
		Gap(18).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		AlignItems(ui.Center).
		Children(func() {
			if !p.inUnifiedView && !p.compactMode {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(0, 8, 8, 0).Shrink(0).Children(func() {
					opsSkeuoIcon(c, "analytics", "bolt", 22, pal.Orange)
					ui.Text(c, "用量统计").FontSize(14).Bold().TextColor(pal.Ink).SingleLine()
				})
				ui.Box(c).Width(1).Height(18).Margin(0, 0, 8, 0).Background(pal.Border).Shrink(0)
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
				el := ui.Column(c).
					Key("ana-tab-"+tab.id).
					Gap(6).
					Padding(2, 4, 0, 4).
					Label(tab.label).
					Cursor(ui.CursorPointer).
					Shrink(0)
				if !active && el.Hovered() {
					fg = pal.Ink
				}
				el.Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						opsIcon(c, tab.icon, 13, condColor(active, pal.Orange, fg))
						ui.Text(c, tab.label).
							FontSize(13).
							FontWeight(condWeight(active, 700, 500)).
							TextColor(fg).
							SingleLine()
					})
					barCol := ui.Color{}
					if active {
						barCol = pal.Orange
					}
					ui.Box(c).WidthPercent(100).Height(2.5).Radius(2).Background(barCol)
				})
				if el.Clicked() && !active {
					p.mu.Lock()
					p.analytics.subTab = tab.id
					p.mu.Unlock()
					p.ensureAnalyticsLoaded(svc)
					svc.Invalidate()
				}
			}
		})

	if subTab == "agent" {
		p.renderAgentUsageView(c, pal, svc)
		return
	}
	p.renderDirectTokenUsageView(c, pal, svc)
}

func (p *Page) renderDirectTokenUsageView(c *ui.Context, pal theme.Palette, svc ui.Services) {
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
		p.loadDirectUsage(svc)
	}

	// Header: 会话 Token 统计 + subtitle + 刷新
	ui.Row(c).
		Key("ana-direct-header").
		WidthPercent(100).
		Gap(12).
		AlignItems(ui.Center).
		Wrap().
		Children(func() {
			ui.Column(c).Grow(1).MinWidth(220).Gap(3).Children(func() {
				ui.Text(c, "会话 Token 统计").FontSize(18).Bold().TextColor(pal.Ink).SingleLine()
				ui.Text(c, "汇总本机与各 SSH 服务器的 Agent 会话 Token 消耗（含原生步骤级统计），支持查看全部服务器总和或按单台服务器筛选。").
					FontSize(12).
					TextColor(pal.Muted).
					Wrap()
			})
			refBtn := opsButton(c, pal, "ana-direct-refresh", "refresh", "刷新", false, loading)
			if refBtn.Clicked() {
				p.loadDirectUsage(svc)
			}
		})

	// Filter Bar (时间 + 服务器 + Agent in Braun recessed segmented troughs)
	opsCard(c, pal, "ana-direct-filters", func() {
		ui.Row(c).WidthPercent(100).Wrap().Gap(14).AlignItems(ui.Center).Children(func() {
			// 时间
			ui.Row(c).Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "时间").FontSize(11.5).Bold().TextColor(pal.Muted).Shrink(0)
				opsSegmentedWell(c, pal, "ana-range-well", func() {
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
						seg := opsSegItem(c, pal, "ana-range-"+opt.val, opt.label, rangeStr == opt.val)
						if seg.Clicked() && rangeStr != opt.val {
							p.mu.Lock()
							p.analytics.directRange = opt.val
							p.mu.Unlock()
							p.loadDirectUsage(svc)
						}
					}
				})
			})

			// 服务器 (only when len(servers) > 0)
			if len(knownServers) > 0 {
				ui.Row(c).Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "服务器").FontSize(11.5).Bold().TextColor(pal.Muted).Shrink(0)
					opsSegmentedWell(c, pal, "ana-srv-well", func() {
						allSeg := opsSegItem(c, pal, "ana-srv-all", "全部服务器", connID == "all")
						if allSeg.Clicked() {
							selectServer("all")
						}
						for _, s := range knownServers {
							s := s
							seg := opsSegItem(c, pal, "ana-srv-"+s.ID, nonEmpty(s.Name, s.ID), connID == s.ID)
							if seg.Clicked() {
								selectServer(s.ID)
							}
						}
					})
				})
			}

			// Agent
			ui.Row(c).Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "Agent").FontSize(11.5).Bold().TextColor(pal.Muted).Shrink(0)
				opsSegmentedWell(c, pal, "ana-surf-well", func() {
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
						seg := opsSegItem(c, pal, "ana-surf-"+opt.val, opt.label, surface == opt.val)
						if seg.Clicked() && surface != opt.val {
							p.mu.Lock()
							p.analytics.directSurface = opt.val
							p.mu.Unlock()
							p.loadDirectUsage(svc)
						}
					}
				})
			})
		})
	})

	if data != nil && data.DaemonUpgradeRequired {
		ui.Row(c).
			Key("ana-daemon-upgrade-alert").
			WidthPercent(100).
			Padding(10, 12).
			Gap(8).
			AlignItems(ui.Center).
			Radius(8).
			Background(pal.AmberSoft).
			Border(1, pal.Amber).
			Children(func() {
				opsIcon(c, "alert-triangle", 14, pal.Amber)
				ui.Text(c, "当前运行的小内核尚未支持原生会话聚合查询，请在系统托盘点击“小内核 → 更新小内核”以加载完整的 Antigravity 步骤级历史统计。").
					FontSize(12).
					TextColor(pal.Amber).
					Wrap().
					Grow(1).
					MinWidth(0)
			})
	}

	if loading && data == nil {
		ui.Row(c).
			Key("ana-direct-loading").
			WidthPercent(100).
			Padding(28, 16).
			Gap(10).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Radius(10).
			Background(pal.CardBg).
			Border(1, pal.Border).
			Children(func() {
				theme.LiveSpinner(c, pal, 16)
				ui.Text(c, "正在读取会话 Token 统计…").FontSize(13).TextColor(pal.Muted)
			})
		return
	}

	if errMsg != "" {
		opsErrorBanner(c, pal, errMsg, func() { p.loadDirectUsage(svc) })
		if data == nil {
			return
		}
	}

	if data == nil {
		opsEmptyState(c, pal, "bolt", "所选时间与筛选范围内暂无会话 Token 消耗", "连接后端后点击「刷新」加载实时会话用量统计")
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
	ui.Row(c).
		Key("ana-direct-kpi-ledger").
		WidthPercent(100).
		Wrap().
		Gap(10).
		AlignItems(ui.Stretch).
		Children(func() {
			// Cell 1 (Hero): 总消耗 Token + 3-segment composition bar
			ui.Column(c).
				Key("ana-kpi-total").
				Grow(1).
				MinWidth(220).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Clip().
				Children(func() {
					ui.Box(c).WidthPercent(100).Height(3).Background(pal.Orange)
					ui.Column(c).WidthPercent(100).Padding(13, 16, 14, 16).Gap(8).Children(func() {
						ui.Text(c, "总消耗 Token").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
						ui.Text(c, formatTokens(totalTokens)).Font("monospace").FontSize(24).Bold().TextColor(pal.Ink).SingleLine()
						renderTokenCompositionBar(c, pal, cacheReadTokens, inputTokens, outputTokens, 6)
						ui.Text(c, fmt.Sprintf("未缓存输入 %s · 输出 %s", formatTokens(inputTokens), formatTokens(outputTokens))).
							FontSize(11).
							TextColor(pal.Muted).
							SingleLine().
							Ellipsis("…")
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
			ui.Column(c).
				Key("ana-kpi-cache").
				Grow(1).
				MinWidth(210).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Padding(16, 16, 14, 16).
				Gap(8).
				Children(func() {
					ui.Row(c).WidthPercent(100).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
							ui.Text(c, "缓存命中率").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
							ui.Text(c, cacheValStr).Font("monospace").FontSize(24).Bold().TextColor(cacheValCol).SingleLine()
						})
						renderRingGauge(c, pal, "ana-cache-ring", ringRatio, pal.Emerald, 40)
					})
					ui.Text(c, fmt.Sprintf("缓存读取 %s", formatTokens(cacheReadTokens))).
						FontSize(11).
						TextColor(pal.Muted).
						SingleLine().
						Ellipsis("…")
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
			ui.Column(c).
				Key("ana-kpi-reqs").
				Grow(1).
				MinWidth(200).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Padding(16, 16, 14, 16).
				Gap(8).
				Children(func() {
					ui.Column(c).Gap(4).Children(func() {
						ui.Text(c, "推理步数 / 请求").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
						ui.Text(c, formatCommaInt(requests)).Font("monospace").FontSize(24).Bold().TextColor(pal.Ink).SingleLine()
					})
					ui.Text(c, reqSub).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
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
			ui.Column(c).
				Key("ana-kpi-sessions").
				Grow(1).
				MinWidth(190).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Padding(16, 16, 14, 16).
				Gap(8).
				Children(func() {
					ui.Column(c).Gap(4).Children(func() {
						ui.Text(c, "活跃会话").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
						ui.Text(c, formatCommaInt(int64(activeSessions))).Font("monospace").FontSize(24).Bold().TextColor(pal.Ink).SingleLine()
					})
					ui.Text(c, sessSub).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				})
		})

	if totalTokens == 0 && requests == 0 {
		opsEmptyState(c, pal, "bolt", "所选时间与筛选范围内暂无会话 Token 消耗", "尝试切换更长的时间范围或选择「全部服务器」")
		return
	}

	// Daily Trend Chart (每日消耗趋势)
	if len(data.Days) > 0 {
		opsCard(c, pal, "ana-trend-card", func() {
			var peakDay api.DirectUsageDay
			for _, d := range data.Days {
				if d.TotalTokens > peakDay.TotalTokens {
					peakDay = d
				}
			}
			ui.Row(c).
				WidthPercent(100).
				AlignItems(ui.Center).
				Padding(0, 0, 8, 0).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Gap(8).
				Children(func() {
					ui.Text(c, "每日消耗趋势").FontSize(13.5).Bold().TextColor(pal.Ink).Grow(1)
					if len(data.Days) > 1 && peakDay.TotalTokens > 0 {
						opsPill(c, pal, fmt.Sprintf("峰值 %s · %s", shortDateLabel(peakDay.Date), formatTokens(peakDay.TotalTokens)), pal.OrangeSoft, pal.Orange)
					}
					ui.Text(c, fmt.Sprintf("共 %d 天有活跃记录", len(data.Days))).Font("monospace").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
				})
			renderDailyTrendChart(c, pal, data.Days, totalTokens, inputTokens, cacheReadTokens, outputTokens)
		})
	}

	// 2-Column Distribution Grid (模型消耗分布 | 服务器 / Agent 分布)
	ui.Row(c).
		Key("ana-dist-grid").
		WidthPercent(100).
		Wrap().
		Gap(14).
		AlignItems(ui.Stretch).
		Children(func() {
			// Left card: 模型消耗分布
			ui.Column(c).Grow(1).MinWidth(320).Children(func() {
				opsCard(c, pal, "ana-models-dist-card", func() {
					ui.Row(c).
						WidthPercent(100).
						AlignItems(ui.Center).
						Padding(0, 0, 8, 0).
						BorderWidth(0, 0, 1, 0).
						BorderColor(pal.Border).
						Children(func() {
							ui.Text(c, "模型消耗分布").FontSize(13.5).Bold().TextColor(pal.Ink).Grow(1)
							ui.Text(c, fmt.Sprintf("%d 个模型", len(data.Models))).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
						})

					if len(data.Models) == 0 {
						opsEmptyState(c, pal, "bolt", "暂无模型分布数据", "")
					} else {
						ui.Column(c).WidthPercent(100).Gap(12).Children(func() {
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
								ui.Column(c).Key(fmt.Sprintf("ana-model-%d-%s", idx, m.Model)).WidthPercent(100).Gap(5).Children(func() {
									ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
										theme.StatusDot(c, dotCol, 8)
										ui.Text(c, nonEmpty(m.Model, "unknown")).FontSize(13).Bold().TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
										if m.Provider != "" {
											opsPill(c, pal, m.Provider, pal.WellBg, pal.Muted)
										}
										ui.Text(c, formatTokens(m.TotalTokens)).Font("monospace").FontSize(13).Bold().TextColor(pal.Ink).Shrink(0)
										ui.Text(c, fmt.Sprintf("%.1f%%", share)).Font("monospace").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
									})
									opsProgressBar(c, pal, share, barCol)
									ui.Text(c, fmt.Sprintf("%s 步 · 输入 %s · 缓存 %s · 输出 %s",
										formatCommaInt(m.Requests),
										formatTokens(m.InputTokens),
										formatTokens(mCache),
										formatTokens(m.OutputTokens),
									)).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
								})
							}
						})
					}
				})
			})

			// Right card: 服务器 / Agent 分布
			ui.Column(c).Grow(1).MinWidth(320).Children(func() {
				opsCard(c, pal, "ana-agents-dist-card", func() {
					ui.Row(c).
						WidthPercent(100).
						AlignItems(ui.Center).
						Padding(0, 0, 8, 0).
						BorderWidth(0, 0, 1, 0).
						BorderColor(pal.Border).
						Children(func() {
							ui.Text(c, "服务器 / Agent 分布").FontSize(13.5).Bold().TextColor(pal.Ink).Grow(1)
							ui.Text(c, fmt.Sprintf("%d 个节点", len(data.DirectAgents))).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
						})

					if len(data.DirectAgents) == 0 {
						opsEmptyState(c, pal, "server", "暂无 Agent 节点统计", "")
					} else {
						ui.Column(c).WidthPercent(100).Gap(12).Children(func() {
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
								ui.Column(c).Key(fmt.Sprintf("ana-ag-%d-%s", idx, ag.AgentID)).WidthPercent(100).Gap(5).Children(func() {
									ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
										ui.Text(c, nonEmpty(ag.Name, ag.AgentID)).FontSize(13).Bold().TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
										connLabel := nonEmpty(ag.ConnectionName, ag.ConnectionID)
										if ag.ConnectionID != "" && connLabel != "" {
											srvChip := opsChipButton(c, pal, fmt.Sprintf("ana-ag-srv-%d-%s", idx, ag.ConnectionID), connLabel, isFilteredServer)
											if srvChip.Clicked() {
												if isFilteredServer {
													selectServer("all")
												} else {
													selectServer(ag.ConnectionID)
												}
											}
										} else if connLabel != "" {
											opsPill(c, pal, connLabel, pal.WellBg, pal.Muted)
										}
										ui.Text(c, formatTokens(ag.TotalTokens)).Font("monospace").FontSize(13).Bold().TextColor(pal.Ink).Shrink(0)
										ui.Text(c, fmt.Sprintf("%.1f%%", share)).Font("monospace").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
									})
									opsProgressBar(c, pal, share, barCol)
									ui.Text(c, fmt.Sprintf("%s 个会话 · %s 步 · 缓存命中 %.1f%%",
										formatCommaInt(int64(ag.Sessions)),
										formatCommaInt(ag.Requests),
										clamp01(ag.CacheHitRate)*100,
									)).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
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

		opsCard(c, pal, "ana-sessions-rank-card", func() {
			ui.Row(c).
				WidthPercent(100).
				AlignItems(ui.Center).
				Padding(0, 0, 8, 0).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Children(func() {
					ui.Text(c, "会话消耗排行").FontSize(13.5).Bold().TextColor(pal.Ink).Grow(1)
					ui.Text(c, fmt.Sprintf("前 %d 个高消耗会话", len(data.DirectSessions))).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
				})

			// Table Header
			ui.Row(c).
				WidthPercent(100).
				Padding(7, 10).
				Radius(6).
				Background(pal.WellBg).
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					ui.Text(c, "会话").FontSize(11).Bold().TextColor(pal.Muted).Grow(3).MinWidth(180)
					ui.Text(c, "服务器 / Agent").FontSize(11).Bold().TextColor(pal.Muted).Width(155).Shrink(0)
					ui.Text(c, "模型").FontSize(11).Bold().TextColor(pal.Muted).Width(135).Shrink(0)
					ui.Text(c, "步数").FontSize(11).Bold().TextColor(pal.Muted).Width(62).Shrink(0)
					ui.Text(c, "输入 / 缓存 / 输出").FontSize(11).Bold().TextColor(pal.Muted).Width(155).Shrink(0)
					ui.Text(c, "总消耗").FontSize(11).Bold().TextColor(pal.Muted).Width(92).Shrink(0)
				})

			// Table Rows
			ui.Column(c).WidthPercent(100).Gap(4).Children(func() {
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

					ui.Row(c).
						Key(fmt.Sprintf("ana-sess-%d-%s", idx, row.SessionID)).
						WidthPercent(100).
						Padding(8, 10).
						Radius(7).
						Background(condColor(idx%2 == 0, pal.CardActive, pal.CardBg)).
						Border(1, pal.Border).
						Gap(8).
						AlignItems(ui.Center).
						Children(func() {
							// Session column: rank badge + clickable title & workspace
							sessCell := ui.Row(c).
								Key(fmt.Sprintf("ana-sess-open-%d-%s", idx, row.SessionID)).
								Grow(3).
								MinWidth(180).
								Gap(8).
								AlignItems(ui.Center).
								Label(title).
								Cursor(ui.CursorPointer)
							sessCell.Children(func() {
								ui.Text(c, rankStr).Font("monospace").FontSize(11.5).Bold().TextColor(rankCol).Width(22).Shrink(0)
								ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
									titleCol := pal.Ink
									if sessCell.Hovered() {
										titleCol = pal.Orange
									}
									ui.Text(c, title).FontSize(12.5).FontWeight(600).TextColor(titleCol).SingleLine().Ellipsis("…")
									if strings.TrimSpace(row.Workspace) != "" {
										ui.Text(c, row.Workspace).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
									}
								})
							})
							if sessCell.Clicked() && p.cb.OnOpenSession != nil {
								p.cb.OnOpenSession(row.AgentID, row.SessionID)
							}

							// 服务器 / Agent
							ui.Row(c).Width(155).Shrink(0).Gap(5).AlignItems(ui.Center).Clip().Children(func() {
								ui.Text(c, nonEmpty(row.AgentName, row.AgentID)).FontSize(12).TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
								if row.ConnectionName != "" {
									opsPill(c, pal, row.ConnectionName, pal.WellBg, pal.Muted)
								}
							})

							// 模型
							ui.Row(c).Width(135).Shrink(0).AlignItems(ui.Center).Clip().Children(func() {
								ui.Box(c).Padding(2, 6).Radius(5).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
									ui.Text(c, nonEmpty(row.Model, "—")).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
								})
							})

							// 步数
							ui.Text(c, formatCommaInt(row.Requests)).Font("monospace").FontSize(12).TextColor(pal.Ink).Width(62).Shrink(0).SingleLine()

							// 输入 / 缓存 / 输出
							ui.Text(c, fmt.Sprintf("%s / %s / %s",
								formatTokens(row.InputTokens),
								formatTokens(row.CacheReadInputTokens),
								formatTokens(row.OutputTokens),
							)).Font("monospace").FontSize(11).TextColor(pal.Muted).Width(155).Shrink(0).SingleLine().Ellipsis("…")

							// 总消耗 + mini bar
							ui.Column(c).Width(92).Shrink(0).Gap(4).Children(func() {
								ui.Text(c, formatTokens(row.TotalTokens)).Font("monospace").FontSize(12.5).Bold().TextColor(pal.Ink).SingleLine()
								opsProgressBar(c, pal, barPct, pal.Orange)
							})
						})
				}
			})
		})
	}
}

func (p *Page) renderAgentUsageView(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	rangeStr := nonEmpty(p.analytics.agentRange, "7d")
	loading := p.analytics.agentLoading
	errMsg := p.analytics.agentErr
	data := p.analytics.agentData
	p.mu.RUnlock()

	// Header: 星序 CLI 使用统计 + subtitle + 刷新
	ui.Row(c).
		Key("ana-agent-header").
		WidthPercent(100).
		Gap(12).
		AlignItems(ui.Center).
		Wrap().
		Children(func() {
			ui.Column(c).Grow(1).MinWidth(220).Gap(3).Children(func() {
				ui.Text(c, "星序 CLI 使用统计").FontSize(18).Bold().TextColor(pal.Ink).SingleLine()
				ui.Text(c, "统计 CLI 和其他非浏览器 Agent API 调用，启用后开始记录。未识别身份的调用单独列出。").
					FontSize(12).
					TextColor(pal.Muted).
					Wrap()
			})
			refBtn := opsButton(c, pal, "ana-agent-refresh", "refresh", "刷新", false, loading)
			if refBtn.Clicked() {
				p.loadAgentUsage(svc)
			}
		})

	// Filter Bar (时间: 近 24 小时 | 近 7 天 | 近 30 天 | 全部 in Braun recessed segmented trough)
	opsCard(c, pal, "ana-agent-filters", func() {
		ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "时间").FontSize(11.5).Bold().TextColor(pal.Muted).Shrink(0)
			opsSegmentedWell(c, pal, "ana-cli-range-well", func() {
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
					seg := opsSegItem(c, pal, "ana-cli-range-"+opt.val, opt.label, rangeStr == opt.val)
					if seg.Clicked() && rangeStr != opt.val {
						p.mu.Lock()
						p.analytics.agentRange = opt.val
						p.mu.Unlock()
						p.loadAgentUsage(svc)
					}
				}
			})
		})
	})

	if loading && data == nil {
		ui.Row(c).
			Key("ana-agent-loading").
			WidthPercent(100).
			Padding(28, 16).
			Gap(10).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Radius(10).
			Background(pal.CardBg).
			Border(1, pal.Border).
			Children(func() {
				theme.LiveSpinner(c, pal, 16)
				ui.Text(c, "正在读取使用统计…").FontSize(13).TextColor(pal.Muted)
			})
		return
	}

	if errMsg != "" {
		opsErrorBanner(c, pal, errMsg, func() { p.loadAgentUsage(svc) })
		if data == nil {
			return
		}
	}

	if data == nil {
		opsEmptyState(c, pal, "terminal", "此时间范围内暂无调用记录", "点击「刷新」同步 CLI 调用统计")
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
	ui.Row(c).
		Key("ana-agent-kpi-ledger").
		WidthPercent(100).
		Wrap().
		Gap(10).
		AlignItems(ui.Stretch).
		Children(func() {
			// Cell 1: 调用次数
			ui.Column(c).
				Key("ana-cli-kpi-calls").
				Grow(1).
				MinWidth(200).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Clip().
				Children(func() {
					ui.Box(c).WidthPercent(100).Height(3).Background(pal.Orange)
					ui.Column(c).WidthPercent(100).Padding(13, 16, 14, 16).Gap(8).Children(func() {
						ui.Text(c, "调用次数").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
						ui.Text(c, formatCommaInt(calls)).Font("monospace").FontSize(24).Bold().TextColor(pal.Ink).SingleLine()
						ui.Text(c, fmt.Sprintf("成功 %s 次", formatCommaInt(succeeded))).FontSize(11).TextColor(pal.Muted).SingleLine()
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
			ui.Column(c).
				Key("ana-cli-kpi-rate").
				Grow(1).
				MinWidth(210).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Padding(16, 16, 14, 16).
				Gap(8).
				Children(func() {
					ui.Row(c).WidthPercent(100).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
							ui.Text(c, "请求成功率").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
							ui.Text(c, rateStr).Font("monospace").FontSize(24).Bold().TextColor(rateCol).SingleLine()
						})
						renderRingGauge(c, pal, "ana-cli-success-ring", successRatio, ringCol, 40)
					})
					ui.Text(c, rateSub).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				})

			// Cell 3: 活跃 Agent
			ui.Column(c).
				Key("ana-cli-kpi-agents").
				Grow(1).
				MinWidth(190).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Padding(16, 16, 14, 16).
				Gap(8).
				Children(func() {
					ui.Column(c).Gap(4).Children(func() {
						ui.Text(c, "活跃 Agent").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
						ui.Text(c, formatCommaInt(activeAgents)).Font("monospace").FontSize(24).Bold().TextColor(pal.Ink).SingleLine()
					})
					ui.Text(c, fmt.Sprintf("覆盖 %s 项能力", formatCommaInt(int64(len(data.Capabilities))))).FontSize(11).TextColor(pal.Muted).SingleLine()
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
			ui.Column(c).
				Key("ana-cli-kpi-failed").
				Grow(1).
				MinWidth(190).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Padding(16, 16, 14, 16).
				Gap(8).
				Children(func() {
					ui.Column(c).Gap(4).Children(func() {
						ui.Text(c, "失败次数").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
						ui.Text(c, formatCommaInt(failed)).Font("monospace").FontSize(24).Bold().TextColor(failCol).SingleLine()
					})
					ui.Text(c, failSub).FontSize(11).TextColor(pal.Muted).SingleLine()
				})
		})

	if calls == 0 {
		opsEmptyState(c, pal, "terminal", "此时间范围内暂无调用记录", "CLI 或外部 Agent 调用星序 API 后将自动在此汇总")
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
	ui.Row(c).
		Key("ana-cli-grid-2").
		WidthPercent(100).
		Wrap().
		Gap(14).
		AlignItems(ui.Stretch).
		Children(func() {
			// Left: Agent 调用
			ui.Column(c).Grow(1).MinWidth(320).Children(func() {
				opsCard(c, pal, "ana-cli-agents-card", func() {
					ui.Row(c).
						WidthPercent(100).
						AlignItems(ui.Center).
						Padding(0, 0, 8, 0).
						BorderWidth(0, 0, 1, 0).
						BorderColor(pal.Border).
						Children(func() {
							ui.Text(c, "Agent 调用").FontSize(13.5).Bold().TextColor(pal.Ink).Grow(1)
							ui.Text(c, fmt.Sprintf("%d 个来源", len(data.Agents))).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
						})

					ui.Row(c).WidthPercent(100).Padding(6, 10).Radius(6).Background(pal.WellBg).Gap(8).Children(func() {
						ui.Text(c, "Agent").FontSize(11).Bold().TextColor(pal.Muted).Grow(1)
						ui.Text(c, "调用").FontSize(11).Bold().TextColor(pal.Muted).Width(68).Shrink(0)
						ui.Text(c, "失败").FontSize(11).Bold().TextColor(pal.Muted).Width(56).Shrink(0)
					})

					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
						for idx, ag := range data.Agents {
							ag := ag
							pct := math.Max(4, float64(ag.Calls)/float64(maxAgentCalls)*100)
							label := cliAgentLabel(ag.AgentID, ag.Name)
							failCol := pal.Muted
							if ag.Failed > 0 {
								failCol = pal.Red
							}
							ui.Row(c).
								Key(fmt.Sprintf("ana-cli-ag-%d-%s", idx, ag.AgentID)).
								WidthPercent(100).
								Padding(7, 10).
								Radius(7).
								Background(condColor(idx%2 == 0, pal.CardActive, pal.CardBg)).
								Border(1, pal.Border).
								Gap(8).
								AlignItems(ui.Center).
								Children(func() {
									ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
										ui.Text(c, label).FontSize(12.5).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
										if ag.AgentID != "" && ag.Name != "" && ag.Name != ag.AgentID {
											ui.Text(c, ag.AgentID).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
										}
										opsProgressBar(c, pal, pct, pal.Orange)
									})
									ui.Text(c, formatCommaInt(ag.Calls)).Font("monospace").FontSize(12.5).Bold().TextColor(pal.Ink).Width(68).Shrink(0)
									ui.Text(c, formatCommaInt(ag.Failed)).Font("monospace").FontSize(12.5).Bold().TextColor(failCol).Width(56).Shrink(0)
								})
						}
					})
				})
			})

			// Right: 能力调用
			ui.Column(c).Grow(1).MinWidth(320).Children(func() {
				opsCard(c, pal, "ana-cli-caps-card", func() {
					ui.Row(c).
						WidthPercent(100).
						AlignItems(ui.Center).
						Padding(0, 0, 8, 0).
						BorderWidth(0, 0, 1, 0).
						BorderColor(pal.Border).
						Children(func() {
							ui.Text(c, "能力调用").FontSize(13.5).Bold().TextColor(pal.Ink).Grow(1)
							ui.Text(c, fmt.Sprintf("%d 项能力", len(data.Capabilities))).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
						})

					ui.Row(c).WidthPercent(100).Padding(6, 10).Radius(6).Background(pal.WellBg).Gap(8).Children(func() {
						ui.Text(c, "能力").FontSize(11).Bold().TextColor(pal.Muted).Grow(1)
						ui.Text(c, "调用").FontSize(11).Bold().TextColor(pal.Muted).Width(68).Shrink(0)
						ui.Text(c, "失败").FontSize(11).Bold().TextColor(pal.Muted).Width(56).Shrink(0)
					})

					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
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
							ui.Row(c).
								Key(fmt.Sprintf("ana-cli-cap-%d-%s", idx, item.Capability)).
								WidthPercent(100).
								Padding(7, 10).
								Radius(7).
								Background(condColor(idx%2 == 0, pal.CardActive, pal.CardBg)).
								Border(1, pal.Border).
								Gap(8).
								AlignItems(ui.Center).
								Children(func() {
									ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
										ui.Row(c).Children(func() {
											ui.Box(c).Padding(2, 7).Radius(5).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
												ui.Text(c, capText).Font("monospace").FontSize(11.5).TextColor(pal.Ink).SingleLine().Ellipsis("…")
											})
										})
										opsProgressBar(c, pal, pct, pal.Ink)
									})
									ui.Text(c, formatCommaInt(item.Calls)).Font("monospace").FontSize(12.5).Bold().TextColor(pal.Ink).Width(68).Shrink(0)
									ui.Text(c, formatCommaInt(item.Failed)).Font("monospace").FontSize(12.5).Bold().TextColor(failCol).Width(56).Shrink(0)
								})
						}
					})
				})
			})
		})

	// 最近调用 (recent[] table)
	if len(data.Recent) > 0 {
		opsCard(c, pal, "ana-cli-recent-card", func() {
			ui.Row(c).
				WidthPercent(100).
				AlignItems(ui.Center).
				Padding(0, 0, 8, 0).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Children(func() {
					ui.Text(c, "最近调用").FontSize(13.5).Bold().TextColor(pal.Ink).Grow(1)
					ui.Text(c, fmt.Sprintf("最近 %d 条", len(data.Recent))).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
				})

			ui.Row(c).WidthPercent(100).Padding(7, 10).Radius(6).Background(pal.WellBg).Gap(8).Children(func() {
				ui.Text(c, "时间").FontSize(11).Bold().TextColor(pal.Muted).Width(122).Shrink(0)
				ui.Text(c, "Agent").FontSize(11).Bold().TextColor(pal.Muted).Grow(1).MinWidth(110)
				ui.Text(c, "能力").FontSize(11).Bold().TextColor(pal.Muted).Grow(2).MinWidth(140)
				ui.Text(c, "结果").FontSize(11).Bold().TextColor(pal.Muted).Width(74).Shrink(0)
				ui.Text(c, "耗时").FontSize(11).Bold().TextColor(pal.Muted).Width(74).Shrink(0)
			})

			ui.Column(c).WidthPercent(100).Gap(4).Children(func() {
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

					ui.Row(c).
						Key(fmt.Sprintf("ana-cli-rec-%d-%s", idx, item.OccurredAt)).
						WidthPercent(100).
						Padding(7, 10).
						Radius(7).
						Background(condColor(idx%2 == 0, pal.CardActive, pal.CardBg)).
						Border(1, pal.Border).
						Gap(8).
						AlignItems(ui.Center).
						Children(func() {
							ui.Text(c, formatDateTimeSec(item.OccurredAt)).Font("monospace").FontSize(11.5).TextColor(pal.Muted).Width(122).Shrink(0).SingleLine()
							ui.Text(c, cliAgentLabel(item.AgentID, item.Name)).FontSize(12).FontWeight(550).TextColor(pal.Ink).Grow(1).MinWidth(110).SingleLine().Ellipsis("…")
							ui.Row(c).Grow(2).MinWidth(140).Clip().Children(func() {
								ui.Box(c).Padding(2, 7).Radius(5).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
									ui.Text(c, capText).Font("monospace").FontSize(11.5).TextColor(pal.Ink).SingleLine().Ellipsis("…")
								})
							})
							ui.Row(c).Width(74).Shrink(0).AlignItems(ui.Center).Children(func() {
								ui.Row(c).Padding(2, 8).Gap(5).Radius(99).Background(resBg).AlignItems(ui.Center).Shrink(0).Children(func() {
									theme.StatusDot(c, resFg, 6)
									ui.Text(c, resLabel).FontSize(11).Bold().TextColor(resFg).SingleLine()
								})
							})
							ui.Text(c, durStr).Font("monospace").FontSize(11.5).TextColor(durCol).Width(74).Shrink(0).SingleLine()
						})
				}
			})
		})
	}
}

// --- GPU Chart & Composition Primitives ---

// renderTokenCompositionBar draws the 3-segment stacked bar:
// Cache Read (emerald) + Uncached Input (blue) + Output (orange).
func renderTokenCompositionBar(c *ui.Context, pal theme.Palette, cacheRead, input, output int64, height float32) {
	denom := cacheRead + input + output
	if denom <= 0 {
		ui.Box(c).WidthPercent(100).Height(height).Radius(99).Background(pal.WellBg)
		return
	}
	cachePct := float32(cacheRead) / float32(denom) * 100
	inputPct := float32(input) / float32(denom) * 100
	outputPct := float32(output) / float32(denom) * 100

	ui.Row(c).
		WidthPercent(100).
		Height(height).
		Radius(99).
		Background(pal.WellBg).
		Gap(1).
		Clip().
		Children(func() {
			if cacheRead > 0 {
				ui.Box(c).WidthPercent(cachePct).Height(height).Background(pal.Emerald)
			}
			if input > 0 {
				ui.Box(c).WidthPercent(inputPct).Height(height).Background(pal.Blue)
			}
			if output > 0 {
				ui.Box(c).WidthPercent(outputPct).Height(height).Background(pal.Orange)
			}
		})
}

// renderRingGauge renders a GPU-accelerated circular ring gauge via ui.Painter:
// circular track ring + smooth arc polyline starting at 12 o'clock.
func renderRingGauge(c *ui.Context, pal theme.Palette, key string, ratio float64, arcColor ui.Color, size float32) {
	clamped := clamp01(ratio)
	if arcColor == (ui.Color{}) {
		arcColor = pal.Emerald
	}
	ui.Box(c.Key(key)).
		Size(size, size).
		Shrink(0).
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
			painter.Stroke(
				ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2},
				pal.WellBg,
				rad,
				strokeW,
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
	c *ui.Context,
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

		ui.Column(c).Key("ana-trend-single").WidthPercent(100).Gap(10).Children(func() {
			ui.Row(c).WidthPercent(100).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Padding(3, 9).Radius(6).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
					ui.Text(c, day.Date).Font("monospace").FontSize(12).Bold().TextColor(pal.Ink).SingleLine()
				})
				ui.Box(c).Grow(1).MinWidth(80).Children(func() {
					renderTokenCompositionBar(c, pal, cacheReadTokens, inputTokens, outputTokens, 14)
				})
				ui.Text(c, fmt.Sprintf("%s · %s 步", formatTokens(day.TotalTokens), formatCommaInt(day.Requests))).
					Font("monospace").
					FontSize(12.5).
					Bold().
					TextColor(pal.Ink).
					Shrink(0).
					SingleLine()
			})

			ui.Row(c).WidthPercent(100).Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
				renderTrendLegendItem(c, pal, pal.Emerald, fmt.Sprintf("缓存读取 %s (%s)", formatTokens(cacheReadTokens), pctText(totalTokens, cachePct)))
				renderTrendLegendItem(c, pal, pal.Blue, fmt.Sprintf("未缓存输入 %s (%s)", formatTokens(inputTokens), pctText(totalTokens, inputPct)))
				renderTrendLegendItem(c, pal, pal.Orange, fmt.Sprintf("输出 %s (%s)", formatTokens(outputTokens), pctText(totalTokens, outputPct)))
			})
		})
		return
	}

	// Multi-day GPU vertical bar chart via ui.Painter
	daysCopy := append([]api.DirectUsageDay(nil), days...)
	ui.Box(c.Key("ana-daily-bar-chart")).
		WidthPercent(100).
		Height(196).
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
				estW := float32(len(lbl)) * axisSize * 0.62
				tx := r.X + padL - 8 - estW
				if tx < r.X+2 {
					tx = r.X + 2
				}
				painter.Text(tx, y-axisSize*0.62, lbl, axisSize, pal.Muted)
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
					pw := float32(len(peakLbl)) * 10 * 0.6
					px := bx + barW/2 - pw/2
					if px < r.X+padL {
						px = r.X + padL
					}
					if px+pw > r.X+r.W-padR {
						px = r.X + r.W - padR - pw
					}
					painter.Text(px, by-14, peakLbl, 10, pal.Orange)
				}

				showLabel := idx == 0 || idx == n-1 || idx%labelStride == 0
				if showLabel {
					dl := shortDateLabel(day.Date)
					dw := float32(len(dl)) * axisSize * 0.6
					dx := bx + barW/2 - dw/2
					if dx < r.X+padL {
						dx = r.X + padL
					}
					if dx+dw > r.X+r.W-4 {
						dx = r.X + r.W - 4 - dw
					}
					painter.Text(dx, r.Y+padT+plotH+8, dl, axisSize, pal.Muted)
				}
			}
		})

	// Multi-day legend bar matching DirectTokenUsageView.tsx
	ui.Row(c).WidthPercent(100).Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
		renderTrendLegendItem(c, pal, pal.Orange, "峰值日消耗")
		barSwatch := pal.Ink.Alpha(0.78)
		if pal.Dark {
			barSwatch = pal.Blue.Alpha(0.75)
		}
		renderTrendLegendItem(c, pal, barSwatch, "日总 Token")
		renderTrendLegendItem(c, pal, pal.Emerald, fmt.Sprintf("缓存读取 %s", formatTokens(cacheReadTokens)))
		renderTrendLegendItem(c, pal, pal.Blue, fmt.Sprintf("未缓存输入 %s", formatTokens(inputTokens)))
	})
}

func renderTrendLegendItem(c *ui.Context, pal theme.Palette, swatch ui.Color, label string) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Box(c).Size(9, 9).Radius(2).Background(swatch).Shrink(0)
		ui.Text(c, label).Font("monospace").FontSize(11.5).TextColor(pal.Muted).SingleLine()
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
func modelAccentColor(model, provider string) ui.Color {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "gpt-5.6-sol") || m == "sol":
		return ui.Hex("#EF4444")
	case strings.Contains(m, "gpt-5.6-luna") || m == "luna":
		return ui.Hex("#10B981")
	case strings.Contains(m, "deepseek"):
		return ui.Hex("#3B82F6")
	case strings.Contains(m, "gemini"):
		return ui.Hex("#2563EB")
	case strings.Contains(m, "guolian"):
		return ui.Hex("#8B5CF6")
	case strings.Contains(m, "terra"):
		return ui.Hex("#38BDF8")
	case strings.Contains(m, "grok"):
		return ui.Hex("#06B6D4")
	case strings.Contains(m, "claude"):
		return ui.Hex("#F97316")
	case strings.Contains(m, "astra"):
		return ui.Hex("#A855F7")
	case m == "unknown":
		return ui.Hex("#14B8A6")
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
	return ui.Hex(fallbacks[int(h)%len(fallbacks)])
}
