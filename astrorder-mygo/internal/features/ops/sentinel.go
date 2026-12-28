package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// sentinelFormField mirrors FormFieldSpec from app-server-go/internal/noosphere/connectors.go
// and DecisionCard.tsx so OA approvals with dynamic form dropdowns render 1:1 natively.
type sentinelFormField struct {
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	Kind         string   `json:"kind,omitempty"` // select | radio | text | textarea
	Options      []string `json:"options,omitempty"`
	CurrentValue string   `json:"current_value,omitempty"`
	Required     bool     `json:"required,omitempty"`
	Placeholder  string   `json:"placeholder,omitempty"`
}

type sentinelState struct {
	loaded  bool
	loading bool
	busy    bool
	err     string
	status  string

	subTab      string // "overview" | "setup" | "events" | "prices"
	eventFilter string // "all" | "oa" | "api" | "dom" | "auth"
	priceSearch string

	overview     api.WebSentinelOverview
	pendingOA    []api.NoospherePreFlightPack
	events       []api.WebSentinelEvent
	series       []api.WebSentinelTrackedSeries
	ensuredToken string

	// Dynamic OA form dropdown specs & user values keyed by preflight pack ID
	oaFormFields   map[string][]sentinelFormField
	oaFormValues   map[string]map[string]string
	oaDraftOrigin  map[string]map[string]string // "ai" | "page"
	oaFormErrors   map[string]string

	// UI-thread buffers
	oaReasonBuf string
}

func (p *Page) fetchSentinelOAFormMeta(ctx context.Context) (fields map[string][]sentinelFormField, drafts map[string]map[string]string) {
	if p.client == nil {
		return nil, nil
	}
	base, tok := p.client.Endpoint()
	if strings.TrimSpace(base) == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/noosphere/preflight?limit=20", nil)
	if err != nil {
		return nil, nil
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, nil
	}
	var payload struct {
		Items []struct {
			ID              string              `json:"id"`
			FormFields      []sentinelFormField `json:"form_fields"`
			DraftFormValues map[string]string   `json:"draft_form_values"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil
	}
	fields = make(map[string][]sentinelFormField)
	drafts = make(map[string]map[string]string)
	for _, it := range payload.Items {
		if len(it.FormFields) > 0 {
			fields[it.ID] = it.FormFields
		}
		if len(it.DraftFormValues) > 0 {
			drafts[it.ID] = it.DraftFormValues
		}
	}
	return fields, drafts
}

func (p *Page) loadSentinel(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.sentinel.loading = true
	p.sentinel.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		ov, err := p.client.GetWebSentinelOverview(ctx)
		if err != nil {
			errs = append(errs, "概览: "+err.Error())
		}
		oas, err := p.client.ListWebSentinelPendingOA(ctx, 20)
		if err != nil {
			errs = append(errs, "待审批 OA: "+err.Error())
		}
		formFields, draftVals := p.fetchSentinelOAFormMeta(ctx)

		events, err := p.client.ListWebSentinelEvents(ctx, 30)
		if err != nil {
			errs = append(errs, "事件流: "+err.Error())
		}
		series, err := p.client.ListWebSentinelSeries(ctx)
		if err != nil {
			errs = append(errs, "价格序列: "+err.Error())
		}

		if len(events) == 0 && len(ov.RecentEvents) > 0 {
			events = ov.RecentEvents
		}

		pendingCount := 0
		for _, oa := range oas {
			if oa.Status == "" || strings.EqualFold(oa.Status, "pending") {
				pendingCount++
			}
		}

		p.mu.Lock()
		p.sentinel.loading = false
		p.sentinel.loaded = true
		p.sentinel.overview = ov
		p.sentinel.pendingOA = oas
		p.sentinel.events = events
		p.sentinel.series = series
		p.badgeSentinel = pendingCount
		if p.sentinel.oaFormFields == nil {
			p.sentinel.oaFormFields = make(map[string][]sentinelFormField)
		}
		if p.sentinel.oaFormValues == nil {
			p.sentinel.oaFormValues = make(map[string]map[string]string)
		}
		if p.sentinel.oaDraftOrigin == nil {
			p.sentinel.oaDraftOrigin = make(map[string]map[string]string)
		}
		for id, flds := range formFields {
			p.sentinel.oaFormFields[id] = flds
			if p.sentinel.oaFormValues[id] == nil {
				p.sentinel.oaFormValues[id] = make(map[string]string)
			}
			if p.sentinel.oaDraftOrigin[id] == nil {
				p.sentinel.oaDraftOrigin[id] = make(map[string]string)
			}
			for _, f := range flds {
				if _, exists := p.sentinel.oaFormValues[id][f.Key]; exists {
					continue
				}
				if dv := strings.TrimSpace(draftVals[id][f.Key]); dv != "" {
					p.sentinel.oaFormValues[id][f.Key] = dv
					p.sentinel.oaDraftOrigin[id][f.Key] = "ai"
				} else if cv := strings.TrimSpace(f.CurrentValue); cv != "" {
					p.sentinel.oaFormValues[id][f.Key] = cv
					p.sentinel.oaDraftOrigin[id][f.Key] = "page"
				} else {
					p.sentinel.oaFormValues[id][f.Key] = ""
				}
			}
		}
		p.sentinel.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) actOnSentinelOA(preflightID, action, optionID, reason string, formVals map[string]string, svc ui.Services) {
	if p.client == nil || preflightID == "" {
		return
	}
	p.mu.Lock()
	p.sentinel.busy = true
	p.sentinel.err = ""
	if p.sentinel.oaFormErrors != nil {
		delete(p.sentinel.oaFormErrors, preflightID)
	}
	p.mu.Unlock()
	invalidateSafe(svc)

	var clonedVals map[string]string
	if len(formVals) > 0 {
		clonedVals = make(map[string]string, len(formVals))
		for k, v := range formVals {
			if strings.TrimSpace(v) != "" {
				clonedVals[k] = v
			}
		}
	}

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		var (
			updated api.NoospherePreFlightPack
			err     error
		)
		if len(clonedVals) > 0 {
			updated, err = p.client.ActOnNoospherePreFlight(ctx, preflightID, api.NoospherePreFlightActRequest{
				Action:     action,
				OptionID:   optionID,
				FormValues: clonedVals,
				UserReason: reason,
			})
		} else {
			updated, err = p.client.ActOnWebSentinelOA(ctx, preflightID, action, optionID, "", reason)
		}
		p.mu.Lock()
		p.sentinel.busy = false
		if err != nil {
			p.sentinel.err = "执行 OA 审批操作失败: " + err.Error()
		} else {
			pendingCount := 0
			for i := range p.sentinel.pendingOA {
				if p.sentinel.pendingOA[i].ID == preflightID {
					if updated.Status != "" {
						p.sentinel.pendingOA[i].Status = updated.Status
					} else if action == "approve" {
						p.sentinel.pendingOA[i].Status = "approved"
					} else {
						p.sentinel.pendingOA[i].Status = "rejected"
					}
				}
				if p.sentinel.pendingOA[i].Status == "" || strings.EqualFold(p.sentinel.pendingOA[i].Status, "pending") {
					pendingCount++
				}
			}
			p.badgeSentinel = pendingCount
			p.sentinel.status = fmt.Sprintf("OA 决策单 %s 已执行 %s", preflightID, nonEmpty(updated.Status, action))
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("OA 审批指令已提交", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) clearSentinelEvents(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.sentinel.busy = true
	p.sentinel.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.ClearWebSentinelEvents(ctx)
		p.mu.Lock()
		p.sentinel.busy = false
		if err != nil {
			p.sentinel.err = "清空事件流失败: " + err.Error()
		} else {
			p.sentinel.events = nil
			p.sentinel.status = "已清空网页哨兵事件历史"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已清空监控事件流", state.ToastInfo)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) deleteSentinelSeries(key string, svc ui.Services) {
	if p.client == nil || key == "" {
		return
	}
	p.mu.Lock()
	p.sentinel.busy = true
	p.sentinel.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.DeleteWebSentinelSeries(ctx, key)
		p.mu.Lock()
		p.sentinel.busy = false
		if err != nil {
			p.sentinel.err = "删除追踪序列失败: " + err.Error()
		} else {
			next := make([]api.WebSentinelTrackedSeries, 0, len(p.sentinel.series))
			for _, s := range p.sentinel.series {
				if s.Key != key {
					next = append(next, s)
				}
			}
			p.sentinel.series = next
			p.sentinel.status = "已删除追踪序列 " + key
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已移除价格追踪项", state.ToastInfo)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) ensureSentinelToken(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.sentinel.busy = true
	p.sentinel.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		tok, preview, err := p.client.EnsureWebSentinelToken(ctx)
		p.mu.Lock()
		p.sentinel.busy = false
		if err != nil {
			p.sentinel.err = "获取配对令牌失败: " + err.Error()
		} else {
			p.sentinel.ensuredToken = tok
			p.sentinel.overview.TokenConfigured = true
			if preview != "" {
				p.sentinel.overview.TokenPreview = preview
			}
			p.sentinel.status = "扩展配对令牌已就绪 (" + nonEmpty(preview, "configured") + ")"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("配对令牌已生成", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) renderSentinel(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	loading := p.sentinel.loading
	busy := p.sentinel.busy
	errMsg := p.sentinel.err
	statusMsg := p.sentinel.status
	subTab := nonEmpty(p.sentinel.subTab, "overview")
	evFilter := nonEmpty(p.sentinel.eventFilter, "all")
	ov := p.sentinel.overview
	oas := append([]api.NoospherePreFlightPack(nil), p.sentinel.pendingOA...)
	events := append([]api.WebSentinelEvent(nil), p.sentinel.events...)
	series := append([]api.WebSentinelTrackedSeries(nil), p.sentinel.series...)
	ensuredToken := p.sentinel.ensuredToken
	formFieldsCopy := make(map[string][]sentinelFormField, len(p.sentinel.oaFormFields))
	for k, v := range p.sentinel.oaFormFields {
		formFieldsCopy[k] = append([]sentinelFormField(nil), v...)
	}
	formErrCopy := make(map[string]string, len(p.sentinel.oaFormErrors))
	for k, v := range p.sentinel.oaFormErrors {
		formErrCopy[k] = v
	}
	originCopy := make(map[string]map[string]string, len(p.sentinel.oaDraftOrigin))
	for k, m := range p.sentinel.oaDraftOrigin {
		cp := make(map[string]string, len(m))
		for fk, fv := range m {
			cp[fk] = fv
		}
		originCopy[k] = cp
	}
	p.mu.RUnlock()

	compact := p.isCompact(c)

	pendingOA := 0
	for _, oa := range oas {
		if oa.Status == "" || strings.EqualFold(oa.Status, "pending") {
			pendingOA++
		}
	}

	// 1:1 Precision Command Header matching WebSentinelPage.tsx
	if !compact && !p.inUnifiedView {
		ui.Column(c).Key("sen-command-header").WidthPercent(100).Gap(10).Children(func() {
			opsPageHeroHeader(
				c, pal, "sen-hero", "web-sentinel", "eye",
				"网页哨兵",
				"零凭据复用浏览器登录态：自动捕获企业 OA 待办 Diff 审批、接口变更与历史价格走势",
				func() {
					opsPill(c, pal, "WEB.SENTINEL · V2.1", pal.WellBg, pal.Muted)
					if ov.TokenConfigured {
						opsPill(c, pal, "桥接就绪", pal.EmeraldSoft, pal.Emerald)
					} else {
						opsPill(c, pal, "待配对", pal.AmberSoft, pal.Amber)
					}
					extBg, extFg, extText := pal.AmberSoft, pal.Amber, "扩展离线"
					if ov.ExtensionOnline {
						extBg, extFg = pal.EmeraldSoft, pal.Emerald
						extText = fmt.Sprintf("扩展在线 · %d 标签页", len(ov.ExtensionTabs))
					}
					ui.Row(c).Padding(2, 8).Gap(5).Radius(99).Background(extBg).AlignItems(ui.Center).Shrink(0).Children(func() {
						theme.StatusDot(c, extFg, 6)
						ui.Text(c, extText).FontSize(10.5).Bold().TextColor(extFg).SingleLine()
					})
				},
				func() {
					if loading {
						theme.LiveSpinner(c, pal, 14)
					}
					refBtn := opsButton(c, pal, "sen-top-refresh", "refresh", "刷新", false, loading)
					if refBtn.Clicked() {
						p.loadSentinel(svc)
					}
				},
			)

			// 4-Tab Swiss Sub-navigation matching WebSentinelPage.tsx
			ui.Row(c).Key("sen-subtabs").WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				opsSegmentedWell(c, pal, "sen-tabs-well", func() {
					for _, tb := range []struct {
						id    string
						label string
					}{
						{"overview", fmt.Sprintf("总览工作台 (%d)", pendingOA)},
						{"setup", "接入与配置"},
						{"events", fmt.Sprintf("捕获动态 (%d)", len(events))},
						{"prices", fmt.Sprintf("价格趋势 (%d)", len(series))},
					} {
						tb := tb
						seg := opsSegItem(c, pal, "sen-tab-"+tb.id, tb.label, subTab == tb.id)
						if seg.Clicked() {
							p.mu.Lock()
							p.sentinel.subTab = tb.id
							p.mu.Unlock()
						}
					}
				})
			})
		})
	}

	opsErrorBanner(c, pal, errMsg, func() { p.loadSentinel(svc) })
	opsStatusBanner(c, pal, statusMsg)

	// 4-Column Telemetry Strip
	extState := "离线"
	extColor := pal.Amber
	if ov.ExtensionOnline {
		extState = "在线"
		extColor = pal.Emerald
	}
	allTimeLowCnt := 0
	for _, s := range series {
		if s.IsAllTimeLow {
			allTimeLowCnt++
		}
	}
	ui.Row(c).Key("sen-kpi-strip").WidthPercent(100).Wrap().Gap(8).Children(func() {
		opsStatTileCompact(c, pal, "sen-kpi-ext", "BRIDGE & DELIVERY", extState, nonEmpty(ov.ExtensionTransport, fmt.Sprintf("%d 个活跃标签页", len(ov.ExtensionTabs))), extColor, compact)
		opsStatTileCompact(c, pal, "sen-kpi-oa", "PENDING OA", fmt.Sprintf("%d", pendingOA), fmt.Sprintf("共 %d 条决策记录", len(oas)), condColor(pendingOA > 0, pal.Orange, pal.Emerald), compact)
		opsStatTileCompact(c, pal, "sen-kpi-ev", "TODAY CAPTURES", fmt.Sprintf("%d", ov.Stats.TotalEvents), fmt.Sprintf("今日 %d · 鉴权告警 %d", ov.Stats.TodayEvents, ov.Stats.AuthAlerts), pal.Blue, compact)
		opsStatTileCompact(c, pal, "sen-kpi-series", "PRICE WATCHER", fmt.Sprintf("%d", maxInt(ov.TrackedSeriesCount, len(series))), fmt.Sprintf("破史低 %d · IM 推送 %d", allTimeLowCnt, ov.Stats.IMPushes), pal.Violet, compact)
	})

	renderBridgeCard := func() {
		opsCardCompact(c, pal, "sen-bridge-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "wifi", "浏览器扩展桥接与活跃标签页", "Chrome/Edge 扩展零凭据直采内部 OA、接口 JSON 与商品价格", compact, func() {
				tokBtn := opsButton(c, pal, "sen-ensure-token", "check", "生成配对令牌", false, busy)
				if tokBtn.Clicked() {
					p.ensureSentinelToken(svc)
				}
				if p.client != nil {
					zipURL := p.client.WebSentinelExtensionZipURL()
					dlBtn := opsButton(c, pal, "sen-download-ext", "download", "下载浏览器扩展", true, false)
					if dlBtn.Clicked() {
						if p.cb.OnOpenWebViewer != nil {
							p.openWebViewer("Web Sentinel 浏览器扩展下载", zipURL)
						} else {
							p.pushToast("扩展下载地址: "+zipURL, state.ToastInfo)
						}
					}
				}
			})

			// 3-Step Pairing Stepper (WebSentinelPage.tsx)
			if !compact {
				ui.Row(c).WidthPercent(100).Wrap().Gap(8).Children(func() {
					for _, st := range []struct {
						num, title, desc string
						done             bool
					}{
						{"01", "载入扩展", "解压 extension.zip 至浏览器扩展页", ov.ExtensionZipReady},
						{"02", "鉴权通信", "复制配对令牌完成 WebSocket 握手", ov.TokenConfigured},
						{"03", "圈选 / 抓包", "在 OA 或电商页启动实时哨兵嗅探", ov.ExtensionOnline},
					} {
						ui.Row(c).
							Grow(1).
							MinWidth(180).
							Radius(8).
							Background(pal.WellBg).
							Border(1, condColor(st.done, pal.Emerald, pal.Border)).
							Padding(8, 10).
							Gap(8).
							AlignItems(ui.Center).
							Children(func() {
								opsPill(c, pal, st.num, condColor(st.done, pal.EmeraldSoft, pal.CardBg), condColor(st.done, pal.Emerald, pal.Muted))
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, st.title).FontSize(12).Bold().TextColor(pal.Ink).SingleLine()
									ui.Text(c, st.desc).FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
								})
							})
					}
				})
			}

			// Token & Status Well
			ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				if ov.TokenConfigured {
					opsPill(c, pal, "令牌已配置: "+nonEmpty(ov.TokenPreview, "***"), pal.EmeraldSoft, pal.Emerald)
				} else {
					opsPill(c, pal, "尚未配置配对令牌", pal.AmberSoft, pal.Amber)
				}
				if ensuredToken != "" {
					opsPill(c, pal, "Token Ready", pal.BlueSoft, pal.Blue)
				}
				if ov.ExtensionZipReady {
					opsPill(c, pal, "extension.zip 就绪", pal.WellBg, pal.Muted)
				}
			})

			// Live Browser Tabs List (matching WebSentinelPage.tsx extension_tabs)
			if len(ov.ExtensionTabs) > 0 {
				ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
					ui.Text(c, fmt.Sprintf("在线浏览器标签页 (%d)", len(ov.ExtensionTabs))).FontSize(11).Bold().TextColor(pal.Muted)
					limit := len(ov.ExtensionTabs)
					if compact && limit > 4 {
						limit = 4
					}
					for i := 0; i < limit; i++ {
						tab := ov.ExtensionTabs[i]
						ui.Row(c).
							Key(fmt.Sprintf("sen-ext-tab-%d-%d", tab.TabID, i)).
							WidthPercent(100).
							Radius(7).
							Background(pal.CardActive).
							Border(1, condColor(tab.Active, pal.Emerald, pal.Border)).
							Padding(6, 10).
							Gap(8).
							AlignItems(ui.Center).
							Children(func() {
								theme.StatusDot(c, condColor(tab.Active, pal.Emerald, pal.Subtle), 7)
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, nonEmpty(tab.Title, fmt.Sprintf("Tab #%d", tab.TabID))).FontSize(12).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
									if tab.URL != "" {
										ui.Text(c, tab.URL).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
									}
								})
								if tab.Active {
									opsPill(c, pal, "当前聚焦", pal.EmeraldSoft, pal.Emerald)
								}
								if tab.URL != "" && p.cb.OnOpenWebViewer != nil {
									openTabBtn := opsButton(c, pal, fmt.Sprintf("sen-tab-open-%d", i), "external-link", "查看", false, false)
									if openTabBtn.Clicked() {
										p.openWebViewer(nonEmpty(tab.Title, "哨兵标签页"), tab.URL)
									}
								}
							})
					}
				})
			}
		})
	}

	renderOACard := func() {
		opsCardCompact(c, pal, "sen-oa-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "approval-strict", "待审批 OA 决策 Diff 卡片", "支持变更 Diff 核验、表单下拉字段选择与一键批准/驳回 (noosphere/preflight)", compact, func() {
				opsPill(c, pal, fmt.Sprintf("%d 待处理", pendingOA), pal.OrangeSoft, pal.Orange)
			})

			ui.Row(c).WidthPercent(100).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "审批意见:").FontSize(12).TextColor(pal.Muted).Shrink(0)
				opsTextInput(c, pal, "sen-oa-reason", &p.sentinel.oaReasonBuf, "输入审批备注（可选，如 LGTM / 同意立项）").Grow(1).MinWidth(0)
			})

			if len(oas) == 0 {
				opsEmptyState(c, pal, "check-circle", "暂无待审批 OA 单据", "网页哨兵捕获到新 OA 流程后将自动推送 Diff 卡片与必填表单")
				return
			}

			ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
				for _, oa := range oas {
					oa := oa
					isPending := oa.Status == "" || strings.EqualFold(oa.Status, "pending")
					fields := formFieldsCopy[oa.ID]
					formErr := formErrCopy[oa.ID]
					origins := originCopy[oa.ID]

					ui.Column(c).
						Key("sen-oa-"+oa.ID).
						WidthPercent(100).
						MinWidth(0).
						Radius(9).
						Background(pal.CardActive).
						Border(1, condColor(isPending, pal.Orange, pal.Border)).
						Padding(11, 13).
						Gap(8).
						Children(func() {
							// Card Header
							ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								opsStatusBadge(c, pal, nonEmpty(oa.Status, "pending"))
								if oa.AutonomyLevel != "" {
									opsPill(c, pal, oa.AutonomyLevel, pal.VioletSoft, pal.Violet)
								}
								if oa.ConnectorName != "" || oa.Source != "" {
									opsPill(c, pal, nonEmpty(oa.ConnectorName, oa.Source), pal.BlueSoft, pal.Blue)
								}
								ui.Text(c, nonEmpty(oa.Title, oa.ID)).FontSize(13.5).Bold().TextColor(pal.Ink).Grow(1).MinWidth(120).SingleLine().Ellipsis("…")
								ui.Text(c, formatCompactTime(oa.CreatedAt)).Font("monospace").FontSize(11).TextColor(pal.Subtle)
							})

							if oa.Summary != "" {
								ui.Text(c, oa.Summary).FontSize(12).TextColor(pal.Muted).Wrap()
							}

							// Triggered Redlines
							if len(oa.TriggeredRedlines) > 0 {
								ui.Row(c).WidthPercent(100).Wrap().Gap(5).Children(func() {
									for _, rl := range oa.TriggeredRedlines {
										opsPill(c, pal, "红线: "+rl, pal.RedSoft, pal.Red)
									}
								})
							}

							// Structured Key-Value Detail Fields
							if len(oa.DetailFields) > 0 {
								ui.Row(c).WidthPercent(100).Wrap().Gap(6).Children(func() {
									keys := make([]string, 0, len(oa.DetailFields))
									for k := range oa.DetailFields {
										keys = append(keys, k)
									}
									sort.Strings(keys)
									for _, k := range keys {
										ui.Row(c).Radius(6).Background(pal.WellBg).Border(1, pal.Border).Padding(4, 8).Gap(5).Children(func() {
											ui.Text(c, k+":").FontSize(11).Bold().TextColor(pal.Muted)
											ui.Text(c, oa.DetailFields[k]).Font("monospace").FontSize(11).TextColor(pal.Ink)
										})
									}
								})
							}

							// Color-Coded OA Diff Block (- red / + emerald)
							if strings.TrimSpace(oa.DetailBody) != "" {
								renderSentinelDiffBlock(c, pal, "sen-oa-diff-"+oa.ID, oa.DetailBody)
							}

							// Interactive OA Form Dropdowns (1:1 with DecisionCard.tsx form_fields!)
							if len(fields) > 0 {
								p.mu.Lock()
								if p.sentinel.oaFormValues == nil {
									p.sentinel.oaFormValues = make(map[string]map[string]string)
								}
								if p.sentinel.oaFormValues[oa.ID] == nil {
									p.sentinel.oaFormValues[oa.ID] = make(map[string]string)
								}
								curVals := make(map[string]string, len(p.sentinel.oaFormValues[oa.ID]))
								for k, v := range p.sentinel.oaFormValues[oa.ID] {
									curVals[k] = v
								}
								p.mu.Unlock()

								ui.Column(c).
									Key("sen-oa-form-"+oa.ID).
									WidthPercent(100).
									Radius(8).
									Background(pal.WellBg).
									Border(1, pal.Border).
									Padding(9, 11).
									Gap(8).
									Children(func() {
										ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
											opsIcon(c, "sliders", 12.5, pal.Orange)
											ui.Text(c, "审批表单字段（将回填至企业 OA 页面）").FontSize(11.5).Bold().TextColor(pal.Ink)
										})
										ui.Row(c).WidthPercent(100).Wrap().Gap(10).Children(func() {
											for _, fld := range fields {
												fld := fld
												val := curVals[fld.Key]
												origin := origins[fld.Key]
												ui.Column(c).
													Key("sen-oa-fld-"+oa.ID+"-"+fld.Key).
													Grow(1).
													MinWidth(condFloat(compact, 180, 210)).
													Gap(4).
													Children(func() {
														ui.Row(c).WidthPercent(100).Gap(5).AlignItems(ui.Center).Children(func() {
															lbl := nonEmpty(fld.Label, fld.Key)
															if fld.Required {
																lbl += " *"
															}
															ui.Text(c, lbl).FontSize(11.5).Bold().TextColor(condColor(fld.Required && strings.TrimSpace(val) == "", pal.Red, pal.Ink)).SingleLine()
															if origin == "ai" {
																opsPill(c, pal, "识海预选", pal.EmeraldSoft, pal.Emerald)
															} else if origin == "page" {
																opsPill(c, pal, "原页已选", pal.CardBg, pal.Muted)
															}
														})
														if len(fld.Options) > 0 || fld.Kind == "select" || fld.Kind == "radio" {
															opts := make([]opsSelectOption, 0, len(fld.Options))
															for _, o := range fld.Options {
																opts = append(opts, opsSelectOption{Value: o, Label: o})
															}
															opsSelect(
																c, pal,
																"sen-oa-sel-"+oa.ID+"-"+fld.Key,
																&val,
																nonEmpty(fld.Placeholder, "请选择 "+nonEmpty(fld.Label, fld.Key)),
																opts, 0,
																func(next string) {
																	p.mu.Lock()
																	if p.sentinel.oaFormValues == nil {
																		p.sentinel.oaFormValues = make(map[string]map[string]string)
																	}
																	if p.sentinel.oaFormValues[oa.ID] == nil {
																		p.sentinel.oaFormValues[oa.ID] = make(map[string]string)
																	}
																	p.sentinel.oaFormValues[oa.ID][fld.Key] = next
																	if p.sentinel.oaFormErrors != nil {
																		delete(p.sentinel.oaFormErrors, oa.ID)
																	}
																	p.mu.Unlock()
																},
															)
														} else {
															opsTextInput(c, pal, "sen-oa-in-"+oa.ID+"-"+fld.Key, &val, nonEmpty(fld.Placeholder, "输入 "+nonEmpty(fld.Label, fld.Key))).WidthPercent(100)
															if val != curVals[fld.Key] {
																p.mu.Lock()
																p.sentinel.oaFormValues[oa.ID][fld.Key] = val
																p.mu.Unlock()
															}
														}
													})
											}
										})
										if formErr != "" {
											ui.Text(c, formErr).FontSize(11.5).Bold().TextColor(pal.Red).Wrap()
										}
									})
							}

							if oa.Recommendation != "" {
								ui.Row(c).WidthPercent(100).Radius(7).Background(pal.BlueSoft).Padding(7, 10).Gap(6).AlignItems(ui.Center).Children(func() {
									opsIcon(c, "sparkles", 13, pal.Blue)
									ui.Text(c, "AI 建议: "+oa.Recommendation).FontSize(11.5).TextColor(pal.Blue).Wrap().Grow(1).MinWidth(0)
								})
							}

							// Action Footer
							submitWithValidation := func(action, optID, reason string) {
								var formVals map[string]string
								if len(fields) > 0 {
									p.mu.RLock()
									srcVals := p.sentinel.oaFormValues[oa.ID]
									formVals = make(map[string]string, len(srcVals))
									for k, v := range srcVals {
										formVals[k] = v
									}
									p.mu.RUnlock()
									if action == "approve" {
										var missing []string
										for _, fld := range fields {
											if fld.Required && strings.TrimSpace(formVals[fld.Key]) == "" {
												missing = append(missing, nonEmpty(fld.Label, fld.Key))
											}
										}
										if len(missing) > 0 {
											p.mu.Lock()
											if p.sentinel.oaFormErrors == nil {
												p.sentinel.oaFormErrors = make(map[string]string)
											}
											p.sentinel.oaFormErrors[oa.ID] = "请先选择必填字段: " + strings.Join(missing, "、")
											p.mu.Unlock()
											svc.Invalidate()
											return
										}
									}
								}
								p.actOnSentinelOA(oa.ID, action, optID, reason, formVals, svc)
							}

							ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
								if oa.SourceURL != "" && p.cb.OnOpenWebViewer != nil {
									srcBtn := opsButton(c, pal, "sen-oa-src-"+oa.ID, "external-link", "查看原页面", false, false)
									if srcBtn.Clicked() {
										p.openWebViewer(oa.Title, oa.SourceURL)
									}
								}
								ui.Box(c).Grow(1)
								if isPending {
									reason := strings.TrimSpace(p.sentinel.oaReasonBuf)
									if len(oa.Options) > 0 {
										for _, opt := range oa.Options {
											opt := opt
											isPrimary := opt.ID == oa.RecommendedOptionID
											actBtn := opsButton(c, pal, "sen-oa-opt-"+oa.ID+"-"+opt.ID, "check", nonEmpty(opt.Label, opt.ID), isPrimary, busy)
											if actBtn.Clicked() {
												submitWithValidation("approve", opt.ID, reason)
											}
										}
									} else {
										okBtn := opsButton(c, pal, "sen-oa-approve-"+oa.ID, "check", "批准 OA", true, busy)
										if okBtn.Clicked() {
											submitWithValidation("approve", "", nonEmpty(reason, "LGTM"))
										}
										rejBtn := opsDangerButton(c, pal, "sen-oa-reject-"+oa.ID, "x", "驳回 OA", busy)
										if rejBtn.Clicked() {
											submitWithValidation("reject", "", nonEmpty(reason, "rejected"))
										}
									}
								}
							})
						})
				}
			})
		})
	}

	renderEventsCard := func() {
		filteredEvents := filterSentinelEvents(events, evFilter)
		opsCardCompact(c, pal, "sen-events-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "activity", "网页监控事件流", fmt.Sprintf("显示 %d / %d 条变更", len(filteredEvents), len(events)), compact, func() {
				if len(events) > 0 {
					clrBtn := opsDangerButton(c, pal, "sen-clear-events", "trash", "清空事件", busy)
					if clrBtn.Clicked() {
						p.clearSentinelEvents(svc)
					}
				}
			})

			// Source Filter Pills (WebSentinelPage.tsx)
			if !compact && len(events) > 0 {
				ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					opsSegmentedWell(c, pal, "sen-ev-filter-well", func() {
						for _, f := range []struct{ id, label string }{
							{"all", "全部"},
							{"oa", "OA / 审批"},
							{"api", "接口 JSON"},
							{"dom", "DOM / 巡检"},
							{"auth", "登录预警"},
						} {
							f := f
							seg := opsSegItem(c, pal, "sen-evf-"+f.id, f.label, evFilter == f.id)
							if seg.Clicked() {
								p.mu.Lock()
								p.sentinel.eventFilter = f.id
								p.mu.Unlock()
							}
						}
					})
				})
			}

			if len(filteredEvents) == 0 {
				opsEmptyState(c, pal, "activity", "暂无监控事件", "浏览器哨兵捕获到页面或接口 Diff 后将在此实时展示")
				return
			}

			ui.Column(c).WidthPercent(100).Gap(7).Children(func() {
				for _, ev := range filteredEvents {
					ev := ev
					ui.Column(c).
						Key("sen-ev-"+ev.ID).
						WidthPercent(100).
						MinWidth(0).
						Radius(8).
						Background(pal.CardActive).
						Border(1, condColor(ev.AuthExpired, pal.Red, pal.Border)).
						Padding(9, 11).
						Gap(5).
						Children(func() {
							ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								opsPill(c, pal, nonEmpty(ev.Source, "web"), pal.BlueSoft, pal.Blue)
								if ev.AuthExpired {
									opsPill(c, pal, "登录态过期", pal.RedSoft, pal.Red)
								}
								ui.Text(c, nonEmpty(ev.RuleName, ev.PageTitle, ev.ID)).FontSize(12).Bold().TextColor(pal.Ink).Grow(1).MinWidth(100).SingleLine().Ellipsis("…")
								ui.Text(c, formatCompactTime(ev.Timestamp)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
							})
							if ev.Summary != "" {
								ui.Text(c, ev.Summary).FontSize(11.5).TextColor(pal.Muted).Wrap()
							}
							if ev.Diff.Before != "" || ev.Diff.After != "" {
								ui.Column(c).WidthPercent(100).Radius(6).Background(pal.WellBg).Padding(5, 8).Gap(2).Children(func() {
									if ev.Diff.Before != "" {
										ui.Text(c, "- "+ev.Diff.Before).Font("monospace").FontSize(11).TextColor(pal.Red).Wrap()
									}
									if ev.Diff.After != "" {
										ui.Text(c, "+ "+ev.Diff.After).Font("monospace").FontSize(11).TextColor(pal.Emerald).Wrap()
									}
								})
							}
						})
				}
			})
		})
	}

	renderSeriesCard := func() {
		opsCardCompact(c, pal, "sen-series-card", compact, func() {
			opsSectionHeaderCompact(c, pal, "bolt", "价格与指标追踪序列", fmt.Sprintf("共 %d 条追踪项", len(series)), compact, nil)
			if !compact && len(series) > 1 {
				opsTextInput(c, pal, "sen-price-search", &p.sentinel.priceSearch, "筛选商品标题或店铺…").WidthPercent(100)
			}
			q := strings.ToLower(strings.TrimSpace(p.sentinel.priceSearch))
			var filteredSeries []api.WebSentinelTrackedSeries
			for _, s := range series {
				if q != "" && !strings.Contains(strings.ToLower(s.Title+" "+s.Shop+" "+s.Key), q) {
					continue
				}
				filteredSeries = append(filteredSeries, s)
			}
			if len(filteredSeries) == 0 {
				opsEmptyState(c, pal, "bolt", "暂无价格追踪序列", "在网页哨兵扩展中勾选商品价格或指标即可自动追踪历史走势")
				return
			}
			ui.Column(c).WidthPercent(100).Gap(9).Children(func() {
				for _, s := range filteredSeries {
					s := s
					deltaCol := pal.Muted
					sparkCol := pal.Orange
					if s.DeltaPercent < 0 {
						deltaCol = pal.Emerald
						sparkCol = pal.Emerald
					} else if s.DeltaPercent > 0 {
						deltaCol = pal.Red
						sparkCol = pal.Red
					}
					vals := make([]float64, 0, len(s.Points))
					for _, pt := range s.Points {
						vals = append(vals, pt.Value)
					}
					if len(vals) == 0 && s.CurrentValue > 0 {
						vals = []float64{s.CurrentValue}
					}

					ui.Column(c).
						Key("sen-ser-"+s.Key).
						WidthPercent(100).
						MinWidth(0).
						Radius(9).
						Background(pal.CardActive).
						Border(1, condColor(s.IsAllTimeLow, pal.Emerald, pal.Border)).
						Padding(10, 12).
						Gap(7).
						Children(func() {
							ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, nonEmpty(s.Title, s.Key)).FontSize(12.5).Bold().TextColor(pal.Ink).Grow(1).MinWidth(100).SingleLine().Ellipsis("…")
								if s.IsAllTimeLow {
									opsPill(c, pal, "破史低 · 历史新低", pal.EmeraldSoft, pal.Emerald)
								}
								if s.Shop != "" {
									opsPill(c, pal, s.Shop, pal.WellBg, pal.Muted)
								}
							})
							opsSparkline(c, pal, "sen-spark-"+s.Key, vals, sparkCol, 46)
							ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, fmt.Sprintf("%s%.2f", s.Unit, s.CurrentValue)).Font("monospace").FontSize(16).Bold().TextColor(pal.Orange)
								ui.Text(c, fmt.Sprintf("%+.1f%%", s.DeltaPercent)).Font("monospace").FontSize(11.5).Bold().TextColor(deltaCol)
								ui.Text(c, fmt.Sprintf("区间 %.2f ~ %.2f (%d 点)", s.MinValue, s.MaxValue, len(s.Points))).Font("monospace").FontSize(10.5).TextColor(pal.Muted).Grow(1).MinWidth(100).SingleLine().Ellipsis("…")
								delBtn := opsDangerButton(c, pal, "sen-del-ser-"+s.Key, "trash", "移除追踪", busy)
								if delBtn.Clicked() {
									p.deleteSentinelSeries(s.Key, svc)
								}
							})
						})
				}
			})
		})
	}

	// Compact Sidecar mode surfaces Pending OA Diff cards immediately above the fold
	if compact {
		ui.Column(c).WidthPercent(100).MinWidth(0).Gap(10).Children(func() {
			renderOACard()
			renderEventsCard()
			renderSeriesCard()
			renderBridgeCard()
		})
		return
	}

	// Sub-tab routing on Desktop WebSentinelPage
	switch subTab {
	case "setup":
		renderBridgeCard()
	case "events":
		renderEventsCard()
	case "prices":
		renderSeriesCard()
	default:
		// "overview": Full command workbench with OA Diff & Dropdowns + Bridge + Events/Prices split
		renderOACard()
		ui.Row(c).WidthPercent(100).Wrap().Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).MinWidth(340).Children(renderEventsCard)
			ui.Column(c).Grow(1).MinWidth(340).Children(renderSeriesCard)
		})
		renderBridgeCard()
	}
}

func renderSentinelDiffBlock(c *ui.Context, pal theme.Palette, key, body string) {
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	ui.Column(c).
		Key(key).
		WidthPercent(100).
		Radius(8).
		Background(pal.CodeBg).
		Border(1, pal.CodeBorder).
		Padding(8, 10).
		Gap(2).
		Clip().
		Children(func() {
			for i, line := range lines {
				trimmed := strings.TrimSpace(line)
				rowBg := ui.Color{}
				fg := pal.Ink
				if strings.HasPrefix(trimmed, "-") {
					rowBg = pal.RedSoft
					fg = pal.Red
				} else if strings.HasPrefix(trimmed, "+") {
					rowBg = pal.EmeraldSoft
					fg = pal.Emerald
				} else if strings.HasPrefix(trimmed, "@@") {
					rowBg = pal.BlueSoft
					fg = pal.Blue
				}
				r := ui.Row(c).Key(fmt.Sprintf("%s-l-%d", key, i)).WidthPercent(100).Padding(2, 6).Radius(4)
				if rowBg != (ui.Color{}) {
					r.Background(rowBg)
				}
				r.Children(func() {
					ui.Text(c, line).Font("monospace").FontSize(11.5).TextColor(fg).Wrap().Grow(1).MinWidth(0)
				})
			}
		})
}

func filterSentinelEvents(events []api.WebSentinelEvent, filter string) []api.WebSentinelEvent {
	if filter == "" || filter == "all" {
		return events
	}
	out := make([]api.WebSentinelEvent, 0, len(events))
	for _, ev := range events {
		src := strings.ToLower(strings.TrimSpace(ev.Source))
		switch filter {
		case "oa":
			if strings.Contains(src, "oa") || strings.Contains(strings.ToLower(ev.RuleName), "oa") {
				out = append(out, ev)
			}
		case "api":
			if strings.Contains(src, "api") || strings.Contains(src, "json") || strings.Contains(src, "network") {
				out = append(out, ev)
			}
		case "dom":
			if strings.Contains(src, "dom") || strings.Contains(src, "web") || strings.Contains(src, "watch") {
				out = append(out, ev)
			}
		case "auth":
			if ev.AuthExpired {
				out = append(out, ev)
			}
		}
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
