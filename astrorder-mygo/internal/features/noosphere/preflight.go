package noosphere

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Long-running RPC timeouts for PreFlight operations.
// Server-side Web Sentinel actions wait up to 55–60s (and real OA executions take 25–59s),
// while detail refresh + LLM re-evaluation can take up to 45s + 45s = 90s.
// Giving 120s headroom matches WebView fetch() and lets the server return structured errors
// (e.g. extension_offline / auth_expired / timeout) instead of premature client aborts.
var (
	preFlightActTimeout        = 120 * time.Second
	preFlightReevaluateTimeout = 120 * time.Second
	preFlightCreateTimeout     = 120 * time.Second
)

var (
	pfLastActMu     sync.Mutex
	pfLastActByPage = map[*Page]map[string]api.NoospherePreFlightActRequest{}
)

func clonePreFlightActReq(req api.NoospherePreFlightActRequest) api.NoospherePreFlightActRequest {
	cp := req
	if len(req.FormValues) > 0 {
		cp.FormValues = make(map[string]string, len(req.FormValues))
		for k, v := range req.FormValues {
			cp.FormValues[k] = v
		}
	}
	return cp
}

func rememberPreFlightActReq(p *Page, packID string, req api.NoospherePreFlightActRequest) {
	if p == nil || packID == "" {
		return
	}
	pfLastActMu.Lock()
	defer pfLastActMu.Unlock()
	m := pfLastActByPage[p]
	if m == nil {
		m = make(map[string]api.NoospherePreFlightActRequest)
		pfLastActByPage[p] = m
	}
	m[packID] = clonePreFlightActReq(req)
}

func loadPreFlightActReq(p *Page, packID string) (api.NoospherePreFlightActRequest, bool) {
	if p == nil || packID == "" {
		return api.NoospherePreFlightActRequest{}, false
	}
	pfLastActMu.Lock()
	defer pfLastActMu.Unlock()
	m := pfLastActByPage[p]
	if m == nil {
		return api.NoospherePreFlightActRequest{}, false
	}
	req, ok := m[packID]
	if !ok {
		return api.NoospherePreFlightActRequest{}, false
	}
	return clonePreFlightActReq(req), true
}

func forgetPreFlightActReq(p *Page, packID string) {
	if p == nil || packID == "" {
		return
	}
	pfLastActMu.Lock()
	defer pfLastActMu.Unlock()
	m := pfLastActByPage[p]
	if m == nil {
		return
	}
	delete(m, packID)
	if len(m) == 0 {
		delete(pfLastActByPage, p)
	}
}

func formatPreFlightActionError(err error, isSentinel bool) string {
	if err == nil {
		return ""
	}
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		if detail := strings.TrimSpace(apiErr.Detail); detail != "" {
			return detail
		}
		return apiErr.Error()
	}
	low := strings.ToLower(err.Error())
	if errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(low, "context deadline exceeded") ||
		strings.Contains(low, "client.timeout") {
		if isSentinel {
			return "等待浏览器哨兵执行超时，请确认 Chrome/Edge 扩展在线并检查目标页面状态，可先点击「刷新详情」核对原页结果后再重试"
		}
		return "执行超时，后端未在限定时间内返回结果，请刷新确认状态后再重试"
	}
	if errors.Is(err, context.Canceled) || strings.Contains(low, "context canceled") {
		return "操作请求已取消，请刷新确认状态后再试"
	}
	if strings.Contains(low, "connection refused") ||
		strings.Contains(low, "connectex") ||
		strings.Contains(low, "no such host") ||
		strings.Contains(low, "eof") ||
		strings.Contains(low, "broken pipe") {
		return "与星序后端连接中断，请确认服务运行正常后重试"
	}
	return err.Error()
}

func (p *Page) renderPreFlightTab(pal theme.Palette, snap pageSnapshot) {
	items := snap.preflights.Items
	if len(items) == 0 && len(snap.overview.PreFlightPacks) > 0 {
		items = snap.overview.PreFlightPacks
	}

	var filtered []api.NoospherePreFlightPack
	pendingCnt := 0
	redlineCnt := 0
	for _, pf := range items {
		normStatus := strings.ToLower(strings.TrimSpace(pf.Status))
		if normStatus == "" {
			normStatus = "pending"
		}
		isPending := normStatus == "pending"
		if isPending {
			pendingCnt++
			if len(pf.TriggeredRedlines) > 0 {
				redlineCnt++
			}
		}
		if p.pfStatusFilter == "all" || strings.EqualFold(normStatus, p.pfStatusFilter) {
			filtered = append(filtered, pf)
		}
	}

	ui.Column().
		Key("noosphere-preflight-root").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			// Toolbar: status filters + redline alert counter + New PreFlight toggle
			ui.Row().
				Key("preflight-toolbar").
				Style(style.Width(style.Fill), style.Padding(8, 20), style.Gap(8), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.Align(style.Center), style.Wrap(true), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
						for _, flt := range []struct{ id, lbl string }{
							{"all", fmt.Sprintf("全部 (%d)", len(items))},
							{"pending", fmt.Sprintf("待判断 (%d)", pendingCnt)},
							{"approved", "已放行"},
							{"rejected", "已退回"},
							{"resolved", "已处理"},
						} {
							flt := flt
							btn := braunFilterPill(pal, "pf-flt-"+flt.id, flt.lbl, p.pfStatusFilter == flt.id)
							btn.OnClick(func() {
								p.pfStatusFilter = flt.id
								p.bump()
							})
						}
					})
					if redlineCnt > 0 {
						braunBadge(fmt.Sprintf("红线告警 %d", redlineCnt), pal.Red, pal.RedSoft)
					}
					ui.Box().Style(style.Grow(1))
					newLbl := "新建研判"
					if p.showNewPF {
						newLbl = "收起表单"
					}
					newBtn := braunBtn(pal, "pf-new-toggle", "plus", newLbl, tonePrimary, 28)
					newBtn.OnClick(func() {
						p.showNewPF = !p.showNewPF
						p.bump()
					})
				})

			ui.ScrollView().Key("preflight-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(16, 20, 28, 20)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.MaxWidth(1040), style.Gap(14)).Children(func() {
						if p.showNewPF {
							p.renderCreatePreFlightCard(pal, snap)
						}

						if len(filtered) == 0 {
							braunEmpty(pal, "approval-strict", "暂无符合条件的决策记录", "点击「新建研判」提交事项进行准则红线核验，或在工具挂载中心接入外部审批源。")
							return
						}

						ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
							for _, pf := range filtered {
								p.renderPreFlightPackCard(pal, snap, pf, "tab")
							}
						})
					})
				})
			})
		})
}

func (p *Page) renderCreatePreFlightCard(pal theme.Palette, snap pageSnapshot) {
	braunCard(pal, "pf-create-card", func() {
		braunSkeuoSectionHeader(pal, "approval-strict", "plus", "新建识海研判", "自动比对你的个人硬底线、领域原则与历史决策先例", nil)
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
			braunInput(pal, "pf-title-in", p.textSig(sigPFTitle), "预审标题（例如：批准供应商采购合同）").Style(style.Grow(1), style.Basis(260))
			braunInput(pal, "pf-proj-in", p.textSig(sigPFProject), "关联项目（可选）").Style(style.Width(160))
			ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
				l2 := braunFilterPill(pal, "pf-auto-l2", "L2 建议", p.pfAutonomyBuf != "L3")
				l2.OnClick(func() {
					p.pfAutonomyBuf = "L2"
					p.bump()
				})
				l3 := braunFilterPill(pal, "pf-auto-l3", "L3 强审", p.pfAutonomyBuf == "L3")
				l3.OnClick(func() {
					p.pfAutonomyBuf = "L3"
					p.bump()
				})
			})
		})
		braunTextArea(pal, "pf-summary-in", p.textSig(sigPFSummary), "描述待研判的动作详情、潜在影响与上下文…", 68)
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
			cancel := braunBtn(pal, "pf-create-cancel", "", "取消", toneNeutral, 28)
			cancel.OnClick(func() {
				p.showNewPF = false
				p.bump()
			})
			submit := braunBtn(pal, "pf-create-submit", "check", "提交预审", tonePrimary, 28)
			submit.OnClick(func() {
				title := strings.TrimSpace(p.textVal(sigPFTitle))
				summary := strings.TrimSpace(p.textVal(sigPFSummary))
				if title != "" {
					p.createPreFlight(api.NoosphereCreatePreFlightRequest{
						RealmID:       snap.activeRealmID,
						Source:        "manual",
						AutonomyLevel: p.pfAutonomyBuf,
						Title:         title,
						Summary:       summary,
						ProjectName:   strings.TrimSpace(p.textVal(sigPFProject)),
					})
				}
			})
		})
	})
}

// renderPreFlightPackCard renders a 1:1 native DecisionCard matching frontend/src/features/noosphere/DecisionCard.tsx.
func (p *Page) renderPreFlightPackCard(
	pal theme.Palette,
	snap pageSnapshot,
	pf api.NoospherePreFlightPack,
	keyScope string,
) {
	if keyScope == "" {
		keyScope = "dc"
	}
	kp := keyScope + "-" + pf.ID

	busyKind := snap.pfBusyByID[pf.ID]
	busy := busyKind != ""
	inlineErr := snap.pfErrByID[pf.ID]

	isPending := pf.Status == "" || pf.Status == "pending"
	isAutoReconciled := pf.Status == "auto_reconciled"
	isExecFailed := !isAutoReconciled && pf.Status != "dismissed" && pf.ExecutionStatus == "failed"
	isHighRiskReject := pf.RecommendedAction == "reject" && len(pf.TriggeredRedlines) > 0
	isSentinelSource := strings.EqualFold(pf.ConnectorID, "web_sentinel") || strings.EqualFold(pf.Source, "web_sentinel")
	isWaitingPrecondition := isPending && (pf.RecommendedAction == "wait" || strings.TrimSpace(pf.UserDeferredAt) != "")
	hasDynamicOptions := len(pf.Options) > 0
	canDeferTicket := isPending && (hasDynamicOptions || isSentinelSource || pf.RecommendedAction == "approve" || pf.RecommendedAction == "wait")

	// Semantic card tone & left rail accent (1:1 DecisionCard.tsx)
	tone := "review"
	accent := pal.Orange
	switch {
	case isExecFailed || (isPending && inlineErr != ""):
		tone = "failed"
		accent = pal.Red
	case isAutoReconciled:
		tone = "reconciled"
		accent = pal.Subtle
	case !isPending:
		tone = "resolved"
		if pf.Status == "dismissed" {
			accent = pal.Subtle
		} else if pf.Status == "rejected" {
			accent = pal.Red
		} else {
			accent = pal.Emerald
		}
	case isHighRiskReject || len(pf.TriggeredRedlines) > 0:
		tone = "danger"
		accent = pal.Red
	case isWaitingPrecondition:
		tone = "wait"
		accent = pal.Amber
	case pf.RecommendedAction == "approve":
		tone = "approve"
		accent = pal.Emerald
	case pf.RecommendedAction == "dispatch_fix":
		tone = "dispatch"
		accent = pal.Blue
	case pf.RecommendedAction == "dismiss":
		tone = "dismiss"
		accent = pal.Subtle
	}

	// Status pill (1:1 DecisionCard.tsx)
	stLbl, stFg, stBg := decisionStatusPill(pal, pf, isPending, isAutoReconciled, isExecFailed, busy, inlineErr != "", hasDynamicOptions, tone)
	tierLbl, tierFg, tierBg := decisionTierBadge(pal, pf)

	// Source label: "网页哨兵 · 待审批接口监听 / OA-系统（网络）变更"
	connLbl := strings.TrimSpace(firstNonEmpty(pf.ConnectorName, fallbackDecisionSourceLabel(firstNonEmpty(pf.ConnectorID, pf.Source))))
	resLbl := strings.TrimSpace(pf.ResourceName)
	sourceText := connLbl
	if resLbl != "" && resLbl != connLbl {
		if sourceText != "" {
			sourceText += " · " + resLbl
		} else {
			sourceText = resLbl
		}
	}
	if sub := strings.TrimSpace(pf.SubtypeName); sub != "" {
		if sourceText != "" {
			sourceText += " / " + sub
		} else {
			sourceText = sub
		}
	}

	// Form fields & input option flags
	var formFields []api.NoosphereFormFieldSpec
	for _, ff := range pf.FormFields {
		if strings.TrimSpace(ff.Key) != "" && len(ff.Options) > 0 {
			formFields = append(formFields, ff)
		}
	}
	hasInputOption := false
	var defaultInputOpt *api.NoosphereDecisionOption
	for i := range pf.Options {
		opt := &pf.Options[i]
		if opt.SupportsInput || opt.RequiresInput {
			hasInputOption = true
			if defaultInputOpt == nil || opt.ID == pf.RecommendedOptionID {
				defaultInputOpt = opt
			}
		}
	}

	// Filter non-empty detail fields
	detailKeys := make([]string, 0, len(pf.DetailFields))
	for k, v := range pf.DetailFields {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			detailKeys = append(detailKeys, k)
		}
	}
	sort.Strings(detailKeys)
	hasSafeSourceURL := isSafeExternalURL(pf.SourceURL)
	hasExpandableDetails := len(detailKeys) > 0 || strings.TrimSpace(pf.DetailBody) != "" || hasSafeSourceURL

	openSourceURL := func() {
		if p.cb.OnOpenExternal != nil {
			p.cb.OnOpenExternal(pf.SourceURL)
			return
		}
		if err := bridge.OpenExternal(pf.SourceURL, ui.Current()); err != nil {
			copyWithToast(p.store, pf.SourceURL, "原页链接")
		}
	}

	ui.Column().Key("pf-pack-"+kp).
		Style(style.Width(style.Fill), style.Radius(12), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(13, 15, 13, 18), style.Gap(9)).
		Children(func() {
			// 3.5px semantic left rail
			ui.Box().
				Style(style.Position(style.Absolute), style.Left(0), style.Top(10), style.Bottom(10), style.Width(3.5), style.Background(accent), style.Radius(0, 3, 3, 0))

			// 1. Header Row: source + status + agreement stats | tier + refresh detail + reevaluate + timestamp
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
				// Source pill
				if sourceText != "" {
					ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						if ic := theme.Icon(resolveConnectorIconName(firstNonEmpty(pf.ConnectorID, pf.Source))); ic != nil {
							ui.Icon(ic).Style(style.FontSize(12.5), style.TextColor(pal.Muted), style.NoShrink(true))
						}
						ui.Text(sourceText).Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
					})
				}

				braunBadge(stLbl, stFg, stBg)

				// Per-card agreement stats pill (e.g. "一致率 82% · 97/119")
				if pf.AgreementStats != nil && pf.AgreementStats.Total > 0 {
					ratePct := int(math.Round(pf.AgreementStats.AgreementRate * 100))
					braunMonoBadge(fmt.Sprintf("一致率 %d%% · %d/%d", ratePct, pf.AgreementStats.Agreed, pf.AgreementStats.Total), pal.Emerald, pal.EmeraldSoft)
				}

				if pf.AgreementStats != nil && pf.AgreementStats.ReadyForAuto && !pf.AutoExecuted {
					braunBadge("可开启自动托管", nooGold(pal), nooGoldSoft(pal))
				}

				if pf.ProjectName != "" && sourceText == "" {
					braunMonoBadge(pf.ProjectName, pal.Muted, pal.WellBg)
				}

				ui.Box().Style(style.Grow(1))

				// Right header controls: Tier badge + 刷新详情 + 重审 + timestamp
				if tierLbl != "" {
					braunMonoBadge(tierLbl, tierFg, tierBg)
				}

				if isPending && isSentinelSource {
					refDetBtn := braunBtn(pal, "pf-refdet-"+kp, "refresh", "刷新详情", toneNeutral, 24).
						Label("刷新详情 " + pf.Title).
						Tooltip("通过网页哨兵重新抓取最新详情字段（如流转意见）并重新研判")
					refDetBtn.OnClick(func() {
						if !p.isPreFlightBusy(pf.ID) {
							p.reevaluatePreFlight(pf.ID, snap.activeRealmID, true)
						}
					})
				}

				if isPending {
					reevalBtn := braunBtn(pal, "pf-reeval-"+kp, "refresh", "重审", toneGhost, 24).
						Label("重新评估 " + pf.Title).
						Tooltip("使用当前识海准则重新研判")
					reevalBtn.OnClick(func() {
						if !p.isPreFlightBusy(pf.ID) {
							p.reevaluatePreFlight(pf.ID, snap.activeRealmID, false)
						}
					})
				}

				if pf.CreatedAt != "" {
					ui.Text(formatDecisionTimestamp(pf.CreatedAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.NoShrink(true))
				}
			})

			// 2. Title & Summary
			ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
				ui.Text(pf.Title).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink), style.LineHeight(1.35))
				if strings.TrimSpace(pf.Summary) != "" && strings.TrimSpace(pf.Summary) != strings.TrimSpace(pf.Title) {
					ui.Text(pf.Summary).Style(style.FontSize(12.2), style.TextColor(pal.Muted), style.LineHeight(1.42))
				}
			})

			// 3. Collapsible Details ("查看详情 (N 项字段) · 更新于 HH:MM")
			if hasExpandableDetails {
				expanded := p.pfExpandedDetail[pf.ID]
				detIcon := "chevron-right"
				if expanded {
					detIcon = "chevron-down"
				}
				toggleRow := ui.ButtonBase().Key("pf-detail-tog-"+kp).
					Style(
						style.Width(style.Fill),
						style.Padding(5, 8),
						style.Gap(6),
						style.Radius(7),
						style.Background(pal.WellBg),
						style.BorderWidth(1),
						style.BorderColor(pal.Border),
						style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
					).
					Label("查看详情 " + pf.Title)
				toggleRow.Children(func() {
					if ic := theme.Icon(detIcon); ic != nil {
						ui.Icon(ic).Style(style.FontSize(12), style.TextColor(pal.Muted), style.NoShrink(true))
					}
					ui.Text("查看详情").Style(style.FontSize(11.8), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
					if len(detailKeys) > 0 {
						ui.Textf("（%d 项字段）", len(detailKeys)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true))
					}
					if pf.DetailRefreshedAt != "" {
						ui.Text("· 更新于 "+formatDecisionTimestamp(pf.DetailRefreshedAt)).Style(style.Font("monospace"), style.FontSize(10.8), style.TextColor(pal.Emerald), style.SingleLine(true))
					}
					ui.Box().Style(style.Grow(1))
				})
				toggleRow.OnClick(func() {
					if p.pfExpandedDetail == nil {
						p.pfExpandedDetail = make(map[string]bool)
					}
					p.pfExpandedDetail[pf.ID] = !expanded
					p.bump()
				})

				if expanded {
					braunSubCard(pal, "pf-detail-box-"+kp, func() {
						if strings.TrimSpace(pf.DetailRefreshNote) != "" {
							ui.Box().Style(style.Width(style.Fill), style.Padding(5, 8), style.Radius(6), style.Background(pal.EmeraldSoft)).Children(func() {
								ui.Text(pf.DetailRefreshNote).Style(style.FontSize(11), style.TextColor(pal.Emerald))
							})
						}
						for idx, k := range detailKeys {
							val := pf.DetailFields[k]
							lines := splitMultilineLines(val)
							if len(lines) > 1 {
								// Multiline structured list (e.g. OA 流转意见) gets full-width stacked layout!
								ui.Column().Key(fmt.Sprintf("pf-df-%s-%d", kp, idx)).
									Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(7), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(4)).
									Children(func() {
										ui.Text(k).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(pal.Muted))
										for li, line := range lines {
											ui.Row().Key(fmt.Sprintf("pf-dfl-%s-%d-%d", kp, idx, li)).
												Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Start)).
												Children(func() {
													ui.Text("•").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.NoShrink(true))
													ui.Text(line).Style(style.FontSize(11.5), style.TextColor(pal.Ink), style.LineHeight(1.45), style.Grow(1))
												})
										}
									})
							} else {
								ui.Row().Key(fmt.Sprintf("pf-df-%s-%d", kp, idx)).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
									ui.Text(k).Style(style.FontSize(11.3), style.FontWeight(620), style.TextColor(pal.Muted), style.Width(96), style.NoShrink(true))
									ui.Text(strings.TrimSpace(val)).Style(style.FontSize(11.5), style.TextColor(pal.Ink), style.LineHeight(1.42), style.Grow(1))
								})
							}
						}
						if strings.TrimSpace(pf.DetailBody) != "" {
							ui.Text(strings.TrimSpace(pf.DetailBody)).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.LineHeight(1.45))
						}
						if hasSafeSourceURL {
							ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
								braunBtn(pal, "pf-src-url-"+kp, "external-link", "打开原页", toneGhost, 24).OnClick(openSourceURL)
							})
						}
					})
				}
			}

			// 4. Semantic Brain Judgment Box (1:1 DecisionCard.tsx & Image 1)
			recommendedText := strings.TrimSpace(pf.RecommendedOptionLabel)
			if pf.RecommendedAction == "wait" && recommendedText == "" {
				recommendedText = "暂缓等待"
			}
			if recommendedText == "" {
				recommendedText = strings.TrimSpace(pf.Recommendation)
			}
			separateReasoning := ""
			if pf.RecommendedAction == "wait" && strings.TrimSpace(pf.RecommendedOptionLabel) == "" {
				separateReasoning = strings.TrimSpace(firstNonEmpty(pf.WaitCondition, pf.Recommendation))
			} else if strings.TrimSpace(pf.RecommendedOptionLabel) != "" &&
				strings.TrimSpace(pf.Recommendation) != "" &&
				strings.TrimSpace(pf.Recommendation) != strings.TrimSpace(pf.RecommendedOptionLabel) {
				separateReasoning = strings.TrimSpace(pf.Recommendation)
			}

			hasJudgment := recommendedText != "" || separateReasoning != "" || len(pf.TriggeredRedlines) > 0 ||
				len(pf.MatchedPrinciples) > 0 || strings.TrimSpace(pf.PrecedentSummary) != "" ||
				(isPending && strings.TrimSpace(pf.UserDeferredAt) != "")
			if hasJudgment {
				boxBg := pal.WellBg
				boxBorder := pal.Border
				headIcon := "sparkles"
				headCol := pal.Ink
				if len(pf.TriggeredRedlines) > 0 {
					boxBg = pal.RedSoft.Alpha(0.65)
					boxBorder = pal.Red.Alpha(0.38)
					headIcon = "alert-triangle"
					headCol = pal.Red
				} else if isWaitingPrecondition {
					boxBg = pal.AmberSoft.Alpha(0.55)
					boxBorder = pal.Amber.Alpha(0.42)
					headIcon = "clock"
					headCol = pal.Amber
				}

				ui.Column().Key("pf-rec-"+kp).
					Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(6), style.Radius(9), style.Background(boxBg), style.BorderWidth(1), style.BorderColor(boxBorder)).
					Children(func() {
						if recommendedText != "" {
							recLine := "识海建议：" + recommendedText
							if pct := formatConfidencePct(pf.Confidence); pct != "" {
								recLine += " · 置信度 " + pct
							}
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
								if ic := theme.Icon(headIcon); ic != nil {
									ui.Icon(ic).Style(style.FontSize(13.5), style.TextColor(headCol), style.NoShrink(true))
								}
								ui.Text(recLine).Style(style.FontSize(12.5), style.FontWeight(680), style.TextColor(pal.Ink), style.Grow(1))
							})
						}
						if separateReasoning != "" {
							ui.Text(separateReasoning).Style(style.FontSize(12), style.TextColor(pal.Ink), style.LineHeight(1.45))
						}
						if isPending && strings.TrimSpace(pf.UserDeferredAt) != "" {
							deferMsg := fmt.Sprintf("已标记暂缓等待（%s）", formatDecisionTimestamp(pf.UserDeferredAt))
							if strings.TrimSpace(pf.UserDeferredReason) != "" {
								deferMsg += " · " + strings.TrimSpace(pf.UserDeferredReason)
							} else {
								deferMsg += " · 等待流转意见更新后自动重审"
							}
							ui.Row().Style(style.Width(style.Fill), style.Padding(5, 8), style.Radius(6), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Amber.Alpha(0.35)), style.Gap(6), style.Align(style.Center)).Children(func() {
								if ic := theme.Icon("clock"); ic != nil {
									ui.Icon(ic).Style(style.FontSize(12), style.TextColor(pal.Amber), style.NoShrink(true))
								}
								ui.Text(deferMsg).Style(style.FontSize(11.3), style.TextColor(pal.Ink), style.Grow(1))
							})
						}
						if len(pf.TriggeredRedlines) > 0 || len(pf.MatchedPrinciples) > 0 {
							ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
								for i, rl := range pf.TriggeredRedlines {
									if i >= 3 {
										break
									}
									braunBadge("触发红线："+rl, pal.Red, pal.RedSoft)
								}
								for i, mp := range pf.MatchedPrinciples {
									if i >= 3 {
										break
									}
									braunBadge("参考准则："+mp, pal.Violet, pal.VioletSoft)
								}
							})
						}
						if strings.TrimSpace(pf.PrecedentSummary) != "" {
							ui.Text("相似先例："+strings.TrimSpace(pf.PrecedentSummary)).Style(style.FontSize(11.3), style.TextColor(pal.Subtle), style.LineHeight(1.4))
						}
					})
			}

			// 5. Execution Failure Alert Strip (with 一键重试 + 打开原页手动处理)
			if isExecFailed || (isPending && inlineErr != "") {
				errText := inlineErr
				if errText == "" {
					errText = firstNonEmpty(pf.ExecutionError, "外部工具执行未完成，请重试或前往原页手动处理")
				}
				ui.Row().Key("pf-err-"+kp).
					Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red.Alpha(0.4)), style.Gap(8), style.Align(style.Center), style.Wrap(true)).
					Children(func() {
						if ic := theme.Icon("alert-triangle"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(13.5), style.TextColor(pal.Red), style.NoShrink(true))
						}
						ui.Text("执行未完成："+errText).Style(style.FontSize(11.8), style.FontWeight(580), style.TextColor(pal.Red), style.Grow(1))
						retryLbl := "一键重试"
						if busy {
							retryLbl = "重试中…"
						}
						braunBtn(pal, "pf-retry-"+kp, "refresh", retryLbl, toneDanger, 25).OnClick(func() {
							if !p.isPreFlightBusy(pf.ID) {
								p.retryPreFlight(pf, formFields, snap.activeRealmID)
							}
						})
						if hasSafeSourceURL {
							braunBtn(pal, "pf-err-open-"+kp, "external-link", "打开原页手动处理", toneGhost, 25).OnClick(openSourceURL)
						}
					})
			}

			// 6. Pending Interactive Controls OR Resolved Receipt
			if isPending {
				// Dynamic Form Fields (select dropdowns)
				if len(formFields) > 0 {
					if p.pfFormValuesByID == nil {
						p.pfFormValuesByID = make(map[string]map[string]string)
					}
					vals := p.pfFormValuesByID[pf.ID]
					if vals == nil {
						vals = make(map[string]string, len(formFields))
						for _, ff := range formFields {
							vals[ff.Key] = resolveInitialFormFieldValue(ff, pf)
						}
						p.pfFormValuesByID[pf.ID] = vals
					} else {
						for _, ff := range formFields {
							if _, exists := vals[ff.Key]; !exists {
								vals[ff.Key] = resolveInitialFormFieldValue(ff, pf)
							}
						}
					}
					ui.Row().Key("pf-form-"+kp).Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
						for _, ff := range formFields {
							ff := ff
							curVal := vals[ff.Key]
							pageVal := resolvePageFormValue(ff, pf.DetailFields)
							lbl := firstNonEmpty(ff.Label, ff.Key)
							ui.Column().Style(style.Grow(1), style.MinWidth(160), style.Gap(3)).Children(func() {
								ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
									ui.Text(lbl).Style(style.FontSize(11.2), style.FontWeight(620), style.TextColor(pal.Ink))
									if ff.Required && pageVal == "" {
										ui.Text("*").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(pal.Red))
									}
									if curVal != "" && pf.DraftFormValues[ff.Key] == curVal {
										braunBadge("识海预选", pal.Violet, pal.VioletSoft)
									} else if curVal != "" && pageVal == curVal {
										braunBadge("原页已选", pal.Emerald, pal.EmeraldSoft)
									}
								})
								btnTxt := curVal
								if btnTxt == "" {
									btnTxt = firstNonEmpty(ff.Placeholder, "请选择"+lbl+"…")
								}
								selBtn := mountSelectBtn(pal, "pf-ff-"+kp+"-"+ff.Key, btnTxt)
								selBtn.PopoverMenuButton(func(m *ui.Menu) {
									opts := ff.Options
									if curVal != "" {
										found := false
										for _, optVal := range opts {
											if optVal == curVal {
												found = true
												break
											}
										}
										if !found {
											opts = append([]string{curVal}, opts...)
										}
									}
									for _, optVal := range opts {
										optVal := optVal
										m.Item(optVal).Radio(curVal == optVal).OnClick(func() {
											vals[ff.Key] = optVal
											p.bump()
										})
									}
								}, popoverMenuOpts(pal))
							})
						}
					})
				}

				// Dynamic user_input field (when any option accepts/requires input)
				if hasInputOption {
					if p.pfUserInputByID == nil {
						p.pfUserInputByID = make(map[string]string)
					}
					val, exists := p.pfUserInputByID[pf.ID]
					if !exists {
						val = pf.DraftInput
						if val == "" && defaultInputOpt != nil {
							val = defaultInputOpt.DefaultInput
						}
						p.pfUserInputByID[pf.ID] = val
					}
					userInSig := p.textSigInit("pf-user-in:"+pf.ID, val)
					ph := "填写审批意见或回复内容…"
					if defaultInputOpt != nil && strings.TrimSpace(defaultInputOpt.InputPlaceholder) != "" {
						ph = defaultInputOpt.InputPlaceholder
					}
					ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
						ui.Text("处理意见 / 回复内容").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted))
						braunInput(pal, "pf-user-in-"+kp, userInSig, ph).
							OnChange(func() {
								if p.pfUserInputByID == nil {
									p.pfUserInputByID = make(map[string]string)
								}
								p.pfUserInputByID[pf.ID] = userInSig.Peek()
							}).
							Style(style.Width(style.Fill))
					})
				}

				// Collapsible "+ 顺手教识海一句理由（可选）" (1:1 Image 1)
				if p.pfReasonOpenByID != nil && p.pfReasonOpenByID[pf.ID] {
					if p.pfNoteByID == nil {
						p.pfNoteByID = make(map[string]string)
					}
					note := p.pfNoteByID[pf.ID]
					noteSig := p.textSigInit("pf-note:"+pf.ID, note)
					ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
						ui.Text("顺手教识海一句理由（可选，用于下次自动对齐你的标准）").Style(style.FontSize(11), style.TextColor(pal.Muted))
						braunInput(pal, "pf-note-"+kp, noteSig, "例如：非核心项目例行申请可直接同意，或涉及公网变更必须退回").
							OnChange(func() {
								if p.pfNoteByID == nil {
									p.pfNoteByID = make(map[string]string)
								}
								p.pfNoteByID[pf.ID] = noteSig.Peek()
							}).
							Style(style.Width(style.Fill))
					})
				} else {
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.Start)).Children(func() {
						reasonToggle := ui.ButtonBase().Key("pf-reason-tog-"+kp).
							Style(style.Padding(2, 0), style.Cursor(style.CursorPointer)).
							Label("顺手教识海一句理由")
						reasonToggle.Children(func() {
							ui.Text("+ 顺手教识海一句理由（可选）").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true))
						})
						reasonToggle.OnClick(func() {
							if p.pfReasonOpenByID == nil {
								p.pfReasonOpenByID = make(map[string]bool)
							}
							p.pfReasonOpenByID[pf.ID] = true
							p.bump()
						})
					})
				}

				// Inline "暂缓等待" panel (when toggled open)
				if p.pfDeferOpenByID != nil && p.pfDeferOpenByID[pf.ID] {
					if p.pfDeferReasonByID == nil {
						p.pfDeferReasonByID = make(map[string]string)
					}
					dReason := p.pfDeferReasonByID[pf.ID]
					if dReason == "" {
						dReason = "等待其他小组长在流转意见中同意后再放行"
						p.pfDeferReasonByID[pf.ID] = dReason
					}
					deferSig := p.textSigInit("pf-defer:"+pf.ID, dReason)
					braunSubCard(pal, "pf-defer-panel-"+kp, func() {
						ui.Text("说明暂缓原因（卡片保持待审、不调用外部审批，同时作为纠偏样本教给识海）").
							Style(style.FontSize(11), style.TextColor(pal.Muted))
						presets := []string{
							"等待其他小组长在流转意见中同意后再放行",
							"前置审批或附件信息待补充，先暂缓观察",
						}
						ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true)).Children(func() {
							for pi, preset := range presets {
								preset := preset
								braunFilterPill(pal, fmt.Sprintf("pf-def-pre-%s-%d", kp, pi), preset, dReason == preset).OnClick(func() {
									if p.pfDeferReasonByID == nil {
										p.pfDeferReasonByID = make(map[string]string)
									}
									p.pfDeferReasonByID[pf.ID] = preset
									deferSig.Set(preset)
									p.bump()
								})
							}
						})
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							braunInput(pal, "pf-def-in-"+kp, deferSig, "填写暂缓理由…").
								OnChange(func() {
									if p.pfDeferReasonByID == nil {
										p.pfDeferReasonByID = make(map[string]string)
									}
									p.pfDeferReasonByID[pf.ID] = deferSig.Peek()
								}).
								Style(style.Grow(1))
							braunBtn(pal, "pf-def-ok-"+kp, "clock", "确认暂缓", toneAccentSoft, 28).OnClick(func() {
								if p.isPreFlightBusy(pf.ID) {
									return
								}
								curReason := firstNonEmpty(p.pfDeferReasonByID[pf.ID], deferSig.Peek())
								reason := strings.TrimSpace(firstNonEmpty(curReason, p.pfNoteByID[pf.ID], "前置条件未满足（等待流转意见更新后再处理）"))
								p.pfDeferOpenByID[pf.ID] = false
								p.bump()
								p.actPreFlight(pf.ID, api.NoospherePreFlightActRequest{
									Action:     "defer",
									OptionID:   "wait",
									UserReason: reason,
								}, snap.activeRealmID)
							})
							braunBtn(pal, "pf-def-no-"+kp, "", "取消", toneGhost, 28).OnClick(func() {
								p.pfDeferOpenByID[pf.ID] = false
								p.bump()
							})
						})
					})
				}

				// Action Button Row (1:1 DecisionCard.tsx)
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					if hasDynamicOptions {
						for _, opt := range pf.Options {
							opt := opt
							isRec := pf.RecommendedAction != "wait" && pf.RecommendedOptionID != "" && opt.ID == pf.RecommendedOptionID
							bTone := toneNeutral
							icon := ""
							switch strings.ToLower(opt.Style) {
							case "danger":
								bTone = toneDanger
							case "primary":
								bTone = toneSuccess
								icon = "check"
							case "ghost":
								bTone = toneGhost
							default:
								if isRec {
									bTone = toneSuccess
									icon = "check"
								} else if opt.HighRisk {
									bTone = toneDanger
								}
							}
							if opt.HighRisk {
								icon = "alert-triangle"
							}
							lbl := opt.Label
							if isRec {
								lbl = opt.Label + " · 推荐"
							}
							btn := braunBtn(pal, "pf-opt-"+kp+"-"+opt.ID, icon, lbl, bTone, 28).Label(opt.Label)
							btn.OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitDynamicOption(pf, opt, formFields, snap.activeRealmID)
								}
							})
						}
					} else {
						switch tone {
						case "danger":
							braunBtn(pal, "pf-rej-"+kp, "alert-triangle", "一键退回并附理由", toneDanger, 28).OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitLegacyAction(pf, "reject", formFields, snap.activeRealmID)
								}
							})
							braunBtn(pal, "pf-esc-"+kp, "", "转入推演", toneGhost, 28).OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitLegacyAction(pf, "escalate_council", formFields, snap.activeRealmID)
								}
							})
							braunBtn(pal, "pf-ok-"+kp, "", "仍批准放行", toneGhost, 28).OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitLegacyAction(pf, "approve", formFields, snap.activeRealmID)
								}
							})
						case "dispatch":
							braunBtn(pal, "pf-disp-"+kp, "", "派发修复", toneAccentSoft, 28).OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitLegacyAction(pf, "dispatch_fix", formFields, snap.activeRealmID)
								}
							})
							braunBtn(pal, "pf-dis-"+kp, "", "忽略", toneGhost, 28).OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitLegacyAction(pf, "dismiss", formFields, snap.activeRealmID)
								}
							})
						default:
							okLbl := "确认放行"
							if tone == "approve" && pf.ScopeRelevance == "out_of_scope" {
								okLbl = "轻量放行"
							}
							braunBtn(pal, "pf-ok-"+kp, "check", okLbl, toneSuccess, 28).OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitLegacyAction(pf, "approve", formFields, snap.activeRealmID)
								}
							})
							braunBtn(pal, "pf-rej-"+kp, "x", "退回", toneDanger, 28).OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitLegacyAction(pf, "reject", formFields, snap.activeRealmID)
								}
							})
							braunBtn(pal, "pf-dis-"+kp, "", "忽略", toneGhost, 28).OnClick(func() {
								if !p.isPreFlightBusy(pf.ID) {
									p.submitLegacyAction(pf, "dismiss", formFields, snap.activeRealmID)
								}
							})
						}
					}

					if canDeferTicket {
						defTone := toneNeutral
						if p.pfDeferOpenByID != nil && p.pfDeferOpenByID[pf.ID] {
							defTone = toneAccentSoft
						}
						braunBtn(pal, "pf-defer-btn-"+kp, "clock", "暂缓等待", defTone, 28).OnClick(func() {
							if p.isPreFlightBusy(pf.ID) {
								return
							}
							if p.pfDeferOpenByID == nil {
								p.pfDeferOpenByID = make(map[string]bool)
							}
							next := !p.pfDeferOpenByID[pf.ID]
							p.pfDeferOpenByID[pf.ID] = next
							if next && strings.TrimSpace(p.pfNoteByID[pf.ID]) != "" {
								if p.pfDeferReasonByID == nil {
									p.pfDeferReasonByID = make(map[string]string)
								}
								noteVal := strings.TrimSpace(p.pfNoteByID[pf.ID])
								p.pfDeferReasonByID[pf.ID] = noteVal
								p.setTextVal("pf-defer:"+pf.ID, noteVal)
							}
							p.bump()
						})
					}

					ui.Box().Style(style.Grow(1))

					if aid, sid, ok := parseScopeSessionKey(pf.SessionKey); ok {
						braunBtn(pal, "pf-jump-"+kp, "chat", "查看会话", toneGhost, 26).OnClick(func() {
							p.dispatchOpenSession(aid, sid)
						})
					}
				})

				// Live Progress Strip while executing / refreshing detail / reevaluating
				if busy {
					progMsg := "正在执行操作…"
					switch busyKind {
					case "refresh_detail":
						progMsg = "正在通过浏览器哨兵抓取最新详情…"
					case "reevaluate":
						progMsg = "正在使用识海准则重新研判…"
					case "act":
						if isSentinelSource {
							progMsg = "正在下发指令至浏览器哨兵…"
						}
					}
					ui.Row().Key("pf-prog-"+kp).
						Style(style.Width(style.Fill), style.Padding(6, 10), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(8), style.Align(style.Center)).
						Children(func() {
							theme.LiveSpinner(pal, 13)
							ui.Text(progMsg).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
						})
				}
			} else if isAutoReconciled {
				// Auto-reconciled receipt
				braunSubCard(pal, "pf-rcpt-"+kp, func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						ui.Text("上游已处理 · 自动销项").Style(style.FontSize(12), style.FontWeight(640), style.TextColor(pal.Ink), style.Grow(1))
						if pf.ResolvedAt != "" {
							ui.Text(formatDecisionTimestamp(pf.ResolvedAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle))
						}
					})
					if det := firstNonEmpty(pf.ExecutionDetail, pf.ResolutionNote); det != "" {
						ui.Text(det).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
					}
				})
			} else {
				// Resolved Receipt (1:1 DecisionCard.tsx)
				braunSubCard(pal, "pf-rcpt-"+kp, func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
						chosen := firstNonEmpty(pf.ChosenOptionLabel, legacyDecisionStatusLabel(pf.Status))
						ui.Text("执行动作："+chosen).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
						if pf.AutoExecuted {
							braunBadge("已由识海自动执行", pal.Emerald, pal.EmeraldSoft)
						}
						if pf.AgreedWithBrain != nil {
							if pf.TimingDrift {
								braunBadge("时机错位（详情更新后放行）", pal.Amber, pal.AmberSoft)
							} else if *pf.AgreedWithBrain {
								braunBadge("与识海一致", pal.Emerald, pal.EmeraldSoft)
							} else {
								braunBadge("已纠偏学习", pal.Orange, pal.OrangeSoft)
							}
						}
						ui.Box().Style(style.Grow(1))
						if pf.ResolvedAt != "" {
							ui.Text(formatDecisionTimestamp(pf.ResolvedAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle))
						}
					})
					if len(pf.FormValues) > 0 {
						fKeys := make([]string, 0, len(pf.FormValues))
						for k := range pf.FormValues {
							fKeys = append(fKeys, k)
						}
						sort.Strings(fKeys)
						parts := make([]string, 0, len(fKeys))
						for _, k := range fKeys {
							parts = append(parts, k+"："+pf.FormValues[k])
						}
						ui.Text("已选表单："+strings.Join(parts, " · ")).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
					}
					if strings.TrimSpace(pf.UserInput) != "" {
						ui.Text("提交内容："+pf.UserInput).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
					}
					if strings.TrimSpace(pf.UserReason) != "" {
						ui.Text("教学理由："+pf.UserReason).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
					}
					if det := firstNonEmpty(pf.ExecutionDetail, pf.ResolutionNote); det != "" {
						ui.Text("执行回执："+det).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
					}
				})
			}
		})
}

func (p *Page) submitDynamicOption(
	pf api.NoospherePreFlightPack,
	opt api.NoosphereDecisionOption,
	formFields []api.NoosphereFormFieldSpec,
	realmID string,
) {
	low := strings.ToLower(opt.ID + " " + opt.Label)
	isRejectOrIgnore := opt.NoExternalExec || opt.Style == "danger" ||
		strings.Contains(low, "ignore") || strings.Contains(low, "dismiss") ||
		strings.Contains(low, "reject") || strings.Contains(low, "return") ||
		strings.Contains(low, "退回") || strings.Contains(low, "拒绝") ||
		strings.Contains(low, "驳回") || strings.Contains(low, "忽略")

	var formVals map[string]string
	if !opt.NoExternalExec && len(formFields) > 0 {
		vals := p.pfFormValuesByID[pf.ID]
		for _, ff := range formFields {
			rawVal := ""
			if vals != nil {
				rawVal = vals[ff.Key]
			} else {
				rawVal = resolveInitialFormFieldValue(ff, pf)
			}
			v := strings.TrimSpace(rawVal)
			if !isRejectOrIgnore && ff.Required && v == "" {
				msg := fmt.Sprintf("执行「%s」前请先选择必填项「%s」", opt.Label, firstNonEmpty(ff.Label, ff.Key))
				if p.store != nil {
					p.store.PushToast(msg, state.ToastWarning, 3*time.Second)
				}
				return
			}
			if v != "" {
				if formVals == nil {
					formVals = make(map[string]string)
				}
				formVals[ff.Key] = v
			}
		}
	}

	userIn := strings.TrimSpace(p.pfUserInputByID[pf.ID])
	if opt.RequiresInput && userIn == "" {
		if p.store != nil {
			p.store.PushToast(fmt.Sprintf("执行「%s」前请先填写内容", opt.Label), state.ToastWarning, 3*time.Second)
		}
		return
	}

	// Match DecisionCard.tsx 1:1: do NOT populate legacy `Note` for dynamic options so
	// the optional Noosphere teaching rationale (`user_reason`) is never injected into OA `user_input`.
	req := api.NoospherePreFlightActRequest{
		OptionID:   opt.ID,
		FormValues: formVals,
		UserReason: strings.TrimSpace(p.pfNoteByID[pf.ID]),
	}
	if opt.SupportsInput || opt.RequiresInput {
		req.UserInput = userIn
	}
	p.actPreFlight(pf.ID, req, realmID)
}

func (p *Page) retryPreFlight(
	pf api.NoospherePreFlightPack,
	formFields []api.NoosphereFormFieldSpec,
	realmID string,
) {
	// 1:1 with NoospherePage.tsx: if the previous failure was client/network-side (e.g. timeout)
	// and the server did not persist ExecutionStatus="failed", replay the exact original request
	// instead of sending bare retry_only=true (which fails when server ChosenOptionID is empty).
	if pf.ExecutionStatus != "failed" {
		if lastReq, ok := loadPreFlightActReq(p, pf.ID); ok && (lastReq.OptionID != "" || lastReq.Action != "") {
			lastReq.RetryOnly = false
			p.actPreFlight(pf.ID, lastReq, realmID)
			return
		}
	}
	req := api.NoospherePreFlightActRequest{RetryOnly: true}
	if len(formFields) > 0 {
		if vals := p.pfFormValuesByID[pf.ID]; len(vals) > 0 {
			changed := false
			cur := make(map[string]string, len(formFields))
			for _, ff := range formFields {
				v := strings.TrimSpace(vals[ff.Key])
				if v != "" {
					cur[ff.Key] = v
				}
				if v != strings.TrimSpace(pf.FormValues[ff.Key]) {
					changed = true
				}
			}
			if changed && len(cur) > 0 {
				req.FormValues = cur
			}
		}
	}
	if uin := strings.TrimSpace(p.pfUserInputByID[pf.ID]); uin != "" && uin != strings.TrimSpace(pf.UserInput) {
		req.UserInput = uin
	}
	if reason := strings.TrimSpace(p.pfNoteByID[pf.ID]); reason != "" && reason != strings.TrimSpace(pf.UserReason) {
		req.UserReason = reason
	}
	p.actPreFlight(pf.ID, req, realmID)
}

func (p *Page) submitLegacyAction(
	pf api.NoospherePreFlightPack,
	action string,
	formFields []api.NoosphereFormFieldSpec,
	realmID string,
) {
	var formVals map[string]string
	if action != "dismiss" && action != "escalate_council" && len(formFields) > 0 {
		vals := p.pfFormValuesByID[pf.ID]
		for _, ff := range formFields {
			v := strings.TrimSpace(vals[ff.Key])
			if action == "approve" && ff.Required && v == "" {
				msg := fmt.Sprintf("执行「确认放行」前请先选择必填项「%s」", firstNonEmpty(ff.Label, ff.Key))
				if p.store != nil {
					p.store.PushToast(msg, state.ToastWarning, 3*time.Second)
				}
				return
			}
			if v != "" {
				if formVals == nil {
					formVals = make(map[string]string)
				}
				formVals[ff.Key] = v
			}
		}
	}
	reason := strings.TrimSpace(p.pfNoteByID[pf.ID])
	note := reason
	if note == "" && (action == "approve" || action == "reject") {
		note = pf.DraftReason
	}
	p.actPreFlight(pf.ID, api.NoospherePreFlightActRequest{
		Action:     action,
		Note:       note,
		UserReason: reason,
		FormValues: formVals,
	}, realmID)
}

// --- Async PreFlight Actions ---

func (p *Page) createPreFlight(req api.NoosphereCreatePreFlightRequest) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.preflights.Items = append([]api.NoospherePreFlightPack{{
			ID:            fmt.Sprintf("pf-local-%d", time.Now().UnixNano()),
			Title:         req.Title,
			Summary:       req.Summary,
			AutonomyLevel: req.AutonomyLevel,
			Status:        "pending",
			CreatedAt:     time.Now().Format(time.RFC3339),
		}}, p.preflights.Items...)
		p.clearPreFlightForm = true
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), preFlightCreateTimeout)
		defer cancel()
		pack, err := p.client.CreateNoospherePreFlight(ctx, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("创建研判单失败: "+formatPreFlightActionError(err, false), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		p.preflights.Items = append([]api.NoospherePreFlightPack{pack}, p.preflights.Items...)
		p.clearPreFlightForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已创建识海研判单", state.ToastSuccess, 2*time.Second)
		}
		p.loadPreFlights(p.currentActiveRealmID())
	}()
}

func (p *Page) isSentinelPreFlightLocked(id string) bool {
	for i := range p.preflights.Items {
		if p.preflights.Items[i].ID == id {
			pf := p.preflights.Items[i]
			return strings.EqualFold(pf.ConnectorID, "web_sentinel") || strings.EqualFold(pf.Source, "web_sentinel")
		}
	}
	for i := range p.overview.PreFlightPacks {
		if p.overview.PreFlightPacks[i].ID == id {
			pf := p.overview.PreFlightPacks[i]
			return strings.EqualFold(pf.ConnectorID, "web_sentinel") || strings.EqualFold(pf.Source, "web_sentinel")
		}
	}
	return false
}

func (p *Page) applyUpdatedPreFlightLocked(id string, pack api.NoospherePreFlightPack) {
	for i := range p.preflights.Items {
		if p.preflights.Items[i].ID == id {
			p.preflights.Items[i] = pack
		}
	}
	for i := range p.overview.PreFlightPacks {
		if p.overview.PreFlightPacks[i].ID == id {
			p.overview.PreFlightPacks[i] = pack
		}
	}
}

func (p *Page) actPreFlight(id string, req api.NoospherePreFlightActRequest, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.preflights.Items {
			if p.preflights.Items[i].ID == id {
				switch req.Action {
				case "approve":
					p.preflights.Items[i].Status = "approved"
				case "reject":
					p.preflights.Items[i].Status = "rejected"
				case "defer":
					p.preflights.Items[i].UserDeferredAt = time.Now().Format(time.RFC3339)
					p.preflights.Items[i].UserDeferredReason = req.UserReason
				default:
					p.preflights.Items[i].Status = "resolved"
				}
			}
		}
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	if !req.RetryOnly && (req.OptionID != "" || req.Action != "") && req.Action != "defer" && req.Action != "wait" {
		rememberPreFlightActReq(p, id, req)
	}
	p.mu.Lock()
	if p.pfBusyByID == nil {
		p.pfBusyByID = make(map[string]string)
	}
	p.pfBusyByID[id] = "act"
	delete(p.pfErrByID, id)
	isSentinel := p.isSentinelPreFlightLocked(id)
	p.mu.Unlock()
	p.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), preFlightActTimeout)
		defer cancel()
		pack, err := p.client.ActOnNoospherePreFlight(ctx, id, req)
		p.mu.Lock()
		delete(p.pfBusyByID, id)
		if err != nil {
			errMsg := formatPreFlightActionError(err, isSentinel)
			if p.pfErrByID == nil {
				p.pfErrByID = make(map[string]string)
			}
			p.pfErrByID[id] = errMsg
			p.mu.Unlock()
			if p.store != nil {
				p.store.PushToast("执行操作失败: "+errMsg, state.ToastError, 4500*time.Millisecond)
			}
			p.notifyUI()
			// Re-sync server truth in case the backend persisted failure or completed right at disconnect.
			p.loadPreFlights(realmID)
			return
		}
		if pack.ExecutionStatus != "failed" {
			forgetPreFlightActReq(p, id)
			delete(p.pfErrByID, id)
		}
		p.applyUpdatedPreFlightLocked(id, pack)
		p.mu.Unlock()

		if p.store != nil {
			msg := "已更新决策状态"
			if req.Action == "defer" {
				msg = "已标记暂缓等待，等待流转意见更新后自动重审"
			} else if pack.ExecutionStatus == "failed" && pack.ExecutionError != "" {
				msg = "执行未完成：" + pack.ExecutionError
			} else if pack.ChosenOptionLabel != "" {
				msg = "已执行：" + pack.ChosenOptionLabel
			}
			kind := state.ToastSuccess
			if pack.ExecutionStatus == "failed" {
				kind = state.ToastWarning
			}
			p.store.PushToast(msg, kind, 2800*time.Millisecond)
		}
		// Refresh both preflights and tool mounts using fresh contexts so agreement rates update immediately.
		activeRealm := p.currentActiveRealmID()
		p.loadPreFlights(activeRealm)
		mountCtx, mountCancel := apiCtx()
		defer mountCancel()
		if mounts, mErr := p.client.ListNoosphereToolMounts(mountCtx, activeRealm); mErr == nil {
			p.mu.Lock()
			p.mounts = mounts
			p.mu.Unlock()
			p.notifyUI()
		}
	}()
}

func (p *Page) reevaluatePreFlight(id, realmID string, refreshDetail bool) {
	if !canFetchClient(p.client) {
		return
	}
	busyTag := "reevaluate"
	if refreshDetail {
		busyTag = "refresh_detail"
	}
	p.mu.Lock()
	if p.pfBusyByID == nil {
		p.pfBusyByID = make(map[string]string)
	}
	p.pfBusyByID[id] = busyTag
	delete(p.pfErrByID, id)
	p.mu.Unlock()
	p.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), preFlightReevaluateTimeout)
		defer cancel()
		// Pass mode="" so backend uses the configured decision model (never hardcode "local").
		pack, err := p.client.ReevaluateNoospherePreFlight(ctx, id, "", refreshDetail)
		p.mu.Lock()
		delete(p.pfBusyByID, id)
		if err != nil {
			errMsg := formatPreFlightActionError(err, refreshDetail)
			p.mu.Unlock()
			if p.store != nil {
				lbl := "重新研判失败: "
				if refreshDetail {
					lbl = "刷新详情失败: "
				}
				p.store.PushToast(lbl+errMsg, state.ToastError, 4000*time.Millisecond)
			}
			p.notifyUI()
			return
		}
		p.applyUpdatedPreFlightLocked(id, pack)
		p.mu.Unlock()
		if p.store != nil {
			msg := "已完成重新研判"
			if refreshDetail {
				msg = "已刷新最新详情并重新研判"
			}
			p.store.PushToast(msg, state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadPreFlights(p.currentActiveRealmID())
	}()
}

// --- DecisionCard Pure Helpers (1:1 DecisionCard.tsx) ---

func decisionStatusPill(
	pal theme.Palette,
	pf api.NoospherePreFlightPack,
	isPending, isAutoReconciled, isExecFailed, busy, hasInlineErr, hasDynOpts bool,
	tone string,
) (string, style.Color, style.Color) {
	if isExecFailed || (isPending && hasInlineErr) {
		return "执行未完成", pal.Red, pal.RedSoft
	}
	if isPending && busy {
		return "正在执行…", pal.Orange, pal.OrangeSoft
	}
	if isAutoReconciled {
		return "上游已销项", pal.Blue, pal.BlueSoft
	}
	if !isPending {
		if pf.AutoExecuted {
			return "已自动托管", pal.Emerald, pal.EmeraldSoft
		}
		if pf.Status == "dismissed" {
			return "已忽略", pal.Muted, pal.WellBg
		}
		if pf.Status == "approved" {
			return "已批准", pal.Emerald, pal.EmeraldSoft
		}
		if pf.Status == "rejected" {
			return "已退回", pal.Red, pal.RedSoft
		}
		return "已执行", pal.Emerald, pal.EmeraldSoft
	}
	if strings.TrimSpace(pf.UserDeferredAt) != "" {
		return "已暂缓等待", pal.Amber, pal.AmberSoft
	}
	if pf.RecommendedAction == "wait" {
		return "等待前置条件", pal.Amber, pal.AmberSoft
	}
	if !hasDynOpts {
		switch tone {
		case "danger":
			return "红线风险 · 建议退回", pal.Red, pal.RedSoft
		case "approve":
			if pf.ScopeRelevance == "out_of_scope" {
				return "非主责 · 建议放行", pal.Emerald, pal.EmeraldSoft
			}
			return "合规 · 建议放行", pal.Emerald, pal.EmeraldSoft
		case "dispatch":
			return "异常诊断 · 可派发", pal.Blue, pal.BlueSoft
		case "dismiss":
			return "低优先 · 可忽略", pal.Muted, pal.WellBg
		}
		if pf.EvaluationMode == "local" {
			return "本地待确认", pal.Amber, pal.AmberSoft
		}
	}
	return "待我判断", pal.Amber, pal.AmberSoft
}

func decisionTierBadge(pal theme.Palette, pf api.NoospherePreFlightPack) (string, style.Color, style.Color) {
	switch strings.ToLower(strings.TrimSpace(pf.ReasoningTier)) {
	case "flagship":
		return "主力研判", pal.Violet, pal.VioletSoft
	case "escalated":
		return "升级复核", pal.Ink, pal.WellBg
	case "fast":
		return "快速研判", pal.Muted, pal.WellBg
	case "local":
		return "本地研判", pal.Subtle, pal.WellBg
	}
	switch strings.ToLower(strings.TrimSpace(pf.EvaluationMode)) {
	case "flagship", "llm":
		return "主力研判", pal.Violet, pal.VioletSoft
	case "decision_model":
		return "快速研判", pal.Muted, pal.WellBg
	case "local":
		return "本地研判", pal.Subtle, pal.WellBg
	}
	return "", style.Color{}, style.Color{}
}

func fallbackDecisionSourceLabel(src string) string {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "web_sentinel":
		return "网页哨兵"
	case "oa_sentinel", "oa":
		return "企业 OA"
	case "meetings":
		return "会议纪要"
	case "gitlab_ci":
		return "GitLab CI"
	case "im_bridge":
		return "IM 桥接"
	case "bastion_ssh":
		return "堡垒机 SSH"
	case "todos":
		return "待办事项"
	case "manual":
		return "手动研判"
	default:
		return src
	}
}

func legacyDecisionStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "approved":
		return "已确认放行"
	case "rejected":
		return "已退回"
	case "dispatched":
		return "已派发处理"
	case "escalated":
		return "已转入推演"
	case "dismissed":
		return "已忽略"
	case "resolved":
		return "已处理"
	case "auto_reconciled":
		return "上游已处理"
	default:
		return status
	}
}

func (p *Page) isPreFlightBusy(id string) bool {
	if p == nil || id == "" {
		return false
	}
	p.mu.RLock()
	busy := p.pfBusyByID != nil && p.pfBusyByID[id] != ""
	p.mu.RUnlock()
	return busy
}

func formatDecisionTimestamp(iso string) string {
	iso = strings.TrimSpace(iso)
	if iso == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, iso); err == nil {
			loc := parsed.Local()
			now := time.Now()
			if loc.Year() == now.Year() && loc.Month() == now.Month() && loc.Day() == now.Day() {
				return loc.Format("15:04")
			}
			return loc.Format("01-02 15:04")
		}
	}
	return formatCompactTime(iso)
}

func splitMultilineLines(raw string) []string {
	norm := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	parts := strings.Split(norm, "\n")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func resolvePageFormValue(ff api.NoosphereFormFieldSpec, detailFields map[string]string) string {
	if v := strings.TrimSpace(ff.CurrentValue); v != "" {
		return v
	}
	if len(detailFields) == 0 {
		return ""
	}
	raw := strings.TrimSpace(detailFields[ff.Key])
	if raw == "" && ff.Label != "" {
		raw = strings.TrimSpace(detailFields[ff.Label])
	}
	if raw == "" {
		return ""
	}
	for _, opt := range ff.Options {
		if strings.EqualFold(strings.TrimSpace(opt), raw) {
			return strings.TrimSpace(opt)
		}
	}
	return ""
}

func resolveInitialFormFieldValue(ff api.NoosphereFormFieldSpec, pf api.NoospherePreFlightPack) string {
	if v := strings.TrimSpace(pf.FormValues[ff.Key]); v != "" {
		return v
	}
	if v := strings.TrimSpace(pf.DraftFormValues[ff.Key]); v != "" {
		return v
	}
	return resolvePageFormValue(ff, pf.DetailFields)
}

func isSafeExternalURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://")
}
