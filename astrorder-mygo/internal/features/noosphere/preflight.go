package noosphere

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderPreFlightTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	items := snap.preflights.Items
	if len(items) == 0 && len(snap.overview.PreFlightPacks) > 0 {
		items = snap.overview.PreFlightPacks
	}

	var filtered []api.NoospherePreFlightPack
	pendingCnt := 0
	redlineCnt := 0
	for _, pf := range items {
		isPending := pf.Status == "" || pf.Status == "pending"
		if isPending {
			pendingCnt++
			if len(pf.TriggeredRedlines) > 0 {
				redlineCnt++
			}
		}
		if p.pfStatusFilter == "all" || strings.EqualFold(pf.Status, p.pfStatusFilter) {
			filtered = append(filtered, pf)
		}
	}

	ui.Column(c).
		Key("noosphere-preflight-root").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			// Toolbar: status filters + redline alert counter + New PreFlight toggle
			ui.Row(c).
				Key("preflight-toolbar").
				FillWidth().
				Padding(8, 20).
				Gap(8).
				Background(pal.SidebarBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				AlignItems(ui.Center).
				Wrap().
				Shrink(0).
				Children(func() {
					ui.Row(c).Padding(2, 2).Gap(2).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
						for _, flt := range []struct{ id, lbl string }{
							{"all", fmt.Sprintf("全部 (%d)", len(items))},
							{"pending", fmt.Sprintf("待预审 (%d)", pendingCnt)},
							{"approved", "已批准"},
							{"rejected", "已驳回"},
							{"deferred", "已暂缓"},
						} {
							btn := braunFilterPill(c, pal, "pf-flt-"+flt.id, flt.lbl, p.pfStatusFilter == flt.id)
							if btn.Clicked() {
								p.pfStatusFilter = flt.id
							}
						}
					})
					if redlineCnt > 0 {
						braunBadge(c, fmt.Sprintf("红线告警 %d", redlineCnt), pal.Red, pal.RedSoft)
					}
					ui.Box(c).Grow(1)
					newLbl := "新建预审"
					if p.showNewPF {
						newLbl = "收起表单"
					}
					newBtn := braunBtn(c, pal, "pf-new-toggle", "plus", newLbl, tonePrimary, 28)
					if newBtn.Clicked() {
						p.showNewPF = !p.showNewPF
					}
				})

			ui.Scroll(c).Key("preflight-scroll").Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(16, 20, 28, 20).Children(func() {
					ui.Column(c).FillWidth().MaxWidth(1040).Gap(14).Children(func() {
						if p.showNewPF {
							p.renderCreatePreFlightCard(c, pal, snap, svc)
						}

						if len(filtered) == 0 {
							braunEmpty(c, pal, "approval-strict", "暂无符合条件的预审单", "点击「新建预审」提交高风险操作或外部审批单进行准则红线核验。")
							return
						}

						ui.Column(c).FillWidth().Gap(12).Children(func() {
							for _, pf := range filtered {
								p.renderPreFlightPackCard(c, pal, snap, pf, svc)
							}
						})
					})
				})
			})
		})
}

func (p *Page) renderCreatePreFlightCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunCard(c, pal, "pf-create-card", func() {
		braunSkeuoSectionHeader(c, pal, "approval-strict", "plus", "新建任务预审单", "自动比对你的个人硬底线、领域原则与历史决策先例", nil)
		ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
			braunInput(c, pal, "pf-title-in", &p.pfTitleBuf, "预审标题（例如：批准供应商采购合同）").Grow(1).Basis(260)
			braunInput(c, pal, "pf-proj-in", &p.pfProjectBuf, "关联项目（可选）").Width(160)
			ui.Row(c).Padding(2, 2).Gap(2).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
				l2 := braunFilterPill(c, pal, "pf-auto-l2", "L2 建议", p.pfAutonomyBuf != "L3")
				if l2.Clicked() {
					p.pfAutonomyBuf = "L2"
				}
				l3 := braunFilterPill(c, pal, "pf-auto-l3", "L3 强审", p.pfAutonomyBuf == "L3")
				if l3.Clicked() {
					p.pfAutonomyBuf = "L3"
				}
			})
		})
		braunTextArea(c, pal, "pf-summary-in", &p.pfSummaryBuf, "描述待预审的动作详情、潜在影响与上下文…", 68)
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			cancel := braunBtn(c, pal, "pf-create-cancel", "", "取消", toneNeutral, 28)
			if cancel.Clicked() {
				p.showNewPF = false
			}
			submit := braunBtn(c, pal, "pf-create-submit", "check", "提交预审", tonePrimary, 28)
			if submit.Clicked() {
				title := strings.TrimSpace(p.pfTitleBuf)
				summary := strings.TrimSpace(p.pfSummaryBuf)
				if title != "" {
					p.createPreFlight(api.NoosphereCreatePreFlightRequest{
						RealmID:       snap.activeRealmID,
						Source:        "manual",
						AutonomyLevel: p.pfAutonomyBuf,
						Title:         title,
						Summary:       summary,
						ProjectName:   strings.TrimSpace(p.pfProjectBuf),
						Mode:          "local",
					}, svc)
				}
			}
		})
	})
}

func (p *Page) renderPreFlightPackCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, pf api.NoospherePreFlightPack, svc ui.Services) {
	// 1:1 DecisionCard.tsx semantic tone & left accent rail
	accent := pal.Orange
	stLbl, stFg, stBg := statusColors(pal, pf.Status)
	isPending := pf.Status == "" || pf.Status == "pending"
	switch {
	case pf.ExecutionError != "" || len(pf.TriggeredRedlines) > 0 && isPending:
		accent = pal.Red
	case strings.EqualFold(pf.Status, "approved") || strings.EqualFold(pf.Status, "resolved"):
		accent = pal.Emerald
	case strings.EqualFold(pf.Status, "rejected"):
		accent = pal.Red
	case strings.EqualFold(pf.Status, "deferred"):
		accent = pal.Amber
	}

	ui.Column(c).
		Key("pf-pack-"+pf.ID).
		FillWidth().
		Radius(12).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Padding(14, 16, 14, 19).
		Gap(10).
		Children(func() {
			// 3px semantic left rail (1:1 DecisionCard.tsx)
			ui.Box(c).
				Absolute().
				Left(0).
				Top(10).
				Bottom(10).
				Width(3.5).
				Radius(0, 3, 3, 0).
				Background(accent)

			// Header row: connector Skeuo icon + status pill + L2/L3 + eval tier + confidence + time
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
				if bmp := theme.UIIconBitmap("approval-strict"); bmp != nil {
					ui.Image(c, bmp).Size(17, 17).Fit(ui.Contain).Shrink(0)
				}
				braunBadge(c, stLbl, stFg, stBg)
				if len(pf.TriggeredRedlines) > 0 && isPending {
					braunBadge(c, "红线风险 · 建议复核", pal.Red, pal.RedSoft)
				}
				if pf.AutonomyLevel != "" {
					aCol, aSoft := pal.Violet, pal.VioletSoft
					if pf.AutonomyLevel == "L3" {
						aCol, aSoft = pal.Red, pal.RedSoft
					}
					braunMonoBadge(c, pf.AutonomyLevel, aCol, aSoft)
				}
				if pf.ConnectorName != "" {
					braunBadge(c, pf.ConnectorName, pal.Blue, pal.BlueSoft)
				} else if pf.Source != "" {
					braunMonoBadge(c, pf.Source, pal.Muted, pal.WellBg)
				}
				if pf.ProjectName != "" {
					braunMonoBadge(c, pf.ProjectName, pal.Muted, pal.WellBg)
				}
				if pf.EvaluationMode != "" {
					tierLbl := pf.EvaluationMode
					if strings.Contains(strings.ToLower(tierLbl), "llm") || strings.Contains(strings.ToLower(tierLbl), "primary") {
						tierLbl = "主力研判"
					} else if strings.EqualFold(tierLbl, "local") {
						tierLbl = "本地研判"
					}
					braunMonoBadge(c, tierLbl, pal.Violet, pal.VioletSoft)
				}
				if pct := formatConfidencePct(pf.Confidence); pct != "" {
					braunMonoBadge(c, "置信 "+pct, pal.Emerald, pal.EmeraldSoft)
				}
				ui.Box(c).Grow(1)
				if pf.CreatedAt != "" {
					ui.Text(c, formatCompactTime(pf.CreatedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
				}
			})

			// Title & Summary
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				ui.Text(c, pf.Title).FontSize(14.5).FontWeight(680).TextColor(pal.Ink)
				if pf.Summary != "" {
					ui.Text(c, pf.Summary).FontSize(12.5).TextColor(pal.Muted)
				}
			})

			// Collapsible Detail Fields & Body (1:1 DecisionCard.tsx)
			if len(pf.DetailFields) > 0 || strings.TrimSpace(pf.DetailBody) != "" {
				expanded := p.pfExpandedDetail[pf.ID]
				detLbl := "查看详情"
				detIcon := "chevron-down"
				if expanded {
					detLbl = "收起详情"
					detIcon = "chevron-up"
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					detBtn := braunBtn(c, pal, "pf-detail-tog-"+pf.ID, detIcon, detLbl, toneNeutral, 24)
					if detBtn.Clicked() {
						if p.pfExpandedDetail == nil {
							p.pfExpandedDetail = make(map[string]bool)
						}
						p.pfExpandedDetail[pf.ID] = !expanded
					}
				})
				if expanded {
					braunSubCard(c, pal, "pf-detail-box-"+pf.ID, func() {
						if len(pf.DetailFields) > 0 {
							keys := make([]string, 0, len(pf.DetailFields))
							for k := range pf.DetailFields {
								keys = append(keys, k)
							}
							sort.Strings(keys)
							for idx, k := range keys {
								ui.Row(c).Key(fmt.Sprintf("pf-df-%s-%d", pf.ID, idx)).FillWidth().Gap(8).Children(func() {
									ui.Text(c, k).FontSize(11.5).FontWeight(620).TextColor(pal.Muted).Width(110).Shrink(0)
									ui.Text(c, pf.DetailFields[k]).FontSize(11.5).TextColor(pal.Ink).Grow(1)
								})
							}
						}
						if strings.TrimSpace(pf.DetailBody) != "" {
							ui.Text(c, pf.DetailBody).FontSize(11.5).TextColor(pal.Muted)
						}
					})
				}
			}

			// Dedicated Brain Judgment Box (Redlines + Matched Principles + Recommendation + Precedent)
			hasJudgment := len(pf.TriggeredRedlines) > 0 || len(pf.MatchedPrinciples) > 0 || len(pf.MatchedEntityNames) > 0 ||
				pf.Recommendation != "" || pf.DraftReason != "" || pf.PrecedentSummary != ""
			if hasJudgment {
				boxBorder := pal.Border
				boxBg := pal.CardActive
				if len(pf.TriggeredRedlines) > 0 {
					boxBorder = pal.Red.Alpha(0.35)
					boxBg = pal.RedSoft.Alpha(0.55)
				}
				ui.Column(c).
					Key("pf-rec-"+pf.ID).
					FillWidth().
					Padding(10, 12).
					Gap(7).
					Radius(9).
					Background(boxBg).
					Border(1, boxBorder).
					Children(func() {
						if pf.Recommendation != "" {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
								if bmp := theme.UIIconBitmap("brain"); bmp != nil {
									ui.Image(c, bmp).Size(15, 15).Fit(ui.Contain).Shrink(0)
								}
								ui.Text(c, "识海建议："+pf.Recommendation).FontSize(12.5).FontWeight(640).TextColor(pal.Ink).Grow(1)
							})
						}
						if len(pf.TriggeredRedlines) > 0 || len(pf.MatchedPrinciples) > 0 || len(pf.MatchedEntityNames) > 0 {
							ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
								for i, rl := range pf.TriggeredRedlines {
									ui.Box(c).Key(fmt.Sprintf("pf-rl-%s-%d", pf.ID, i)).Children(func() {
										braunBadge(c, "红线: "+rl, pal.Red, pal.RedSoft)
									})
								}
								for i, pr := range pf.MatchedPrinciples {
									ui.Box(c).Key(fmt.Sprintf("pf-pr-%s-%d", pf.ID, i)).Children(func() {
										braunBadge(c, "准则: "+pr, pal.Violet, pal.VioletSoft)
									})
								}
								for i, ent := range pf.MatchedEntityNames {
									ui.Box(c).Key(fmt.Sprintf("pf-en-%s-%d", pf.ID, i)).Children(func() {
										braunBadge(c, "@"+ent, pal.Blue, pal.BlueSoft)
									})
								}
							})
						}
						if pf.DraftReason != "" {
							ui.Text(c, "草拟理由："+pf.DraftReason).FontSize(12).TextColor(pal.Muted)
						}
						if pf.PrecedentSummary != "" {
							ui.Text(c, "历史先例："+pf.PrecedentSummary).FontSize(11.5).TextColor(pal.Subtle)
						}
					})
			}

			// Execution Receipt / Failure Strip
			if pf.ExecutionError != "" {
				ui.Row(c).FillWidth().Padding(7, 10).Radius(8).Background(pal.RedSoft).Border(1, pal.Red.Alpha(0.35)).Gap(6).AlignItems(ui.Center).Children(func() {
					if ic := theme.Icon("alert-triangle"); ic != nil {
						ui.Icon(c, ic).FontSize(13).TextColor(pal.Red).Shrink(0)
					}
					ui.Text(c, "执行错误："+pf.ExecutionError).FontSize(11.5).FontWeight(560).TextColor(pal.Red).Grow(1)
				})
			} else if pf.ExecutionDetail != "" || pf.ChosenOptionLabel != "" || pf.ResolutionNote != "" {
				ui.Row(c).FillWidth().Padding(7, 10).Radius(8).Background(pal.EmeraldSoft).Border(1, pal.Emerald.Alpha(0.35)).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if ic := theme.Icon("check-circle"); ic != nil {
						ui.Icon(c, ic).FontSize(13).TextColor(pal.Emerald).Shrink(0)
					}
					if pf.ChosenOptionLabel != "" {
						braunBadge(c, "已选: "+pf.ChosenOptionLabel, pal.Emerald, pal.CardBg)
					}
					if pf.ExecutionDetail != "" {
						ui.Text(c, "执行回执："+pf.ExecutionDetail).FontSize(11.5).FontWeight(560).TextColor(pal.Emerald)
					}
					if pf.ResolutionNote != "" {
						ui.Text(c, "批注："+pf.ResolutionNote).FontSize(11.5).TextColor(pal.Muted)
					}
				})
			}

			// Note input & Action buttons (hide pending decision controls once already resolved, 1:1 DecisionCard.tsx)
			if isPending {
				note := p.pfNoteByID[pf.ID]
				noteIn := braunInput(c, pal, "pf-note-"+pf.ID, &note, "批注 / 审批理由（可选）").FillWidth()
				if noteIn.Changed() {
					p.pfNoteByID[pf.ID] = note
				}
			}

			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				if isPending {
					if len(pf.Options) > 0 {
						for _, opt := range pf.Options {
							opt := opt
							tone := toneNeutral
							lbl := opt.Label
							icon := ""
							if opt.ID == pf.RecommendedOptionID {
								tone = toneSuccess
								icon = "check"
								lbl = "推荐 · " + opt.Label
							} else if opt.HighRisk {
								tone = toneDanger
							}
							btn := braunBtn(c, pal, "pf-opt-"+pf.ID+"-"+opt.ID, icon, lbl, tone, 27)
							if btn.Clicked() {
								p.actPreFlight(pf.ID, api.NoospherePreFlightActRequest{
									OptionID:   opt.ID,
									Note:       strings.TrimSpace(p.pfNoteByID[pf.ID]),
									UserReason: strings.TrimSpace(p.pfNoteByID[pf.ID]),
								}, snap.activeRealmID, svc)
							}
						}
					} else {
						appBtn := braunBtn(c, pal, "pf-approve-"+pf.ID, "check", "批准通过", toneSuccess, 27)
						if appBtn.Clicked() {
							p.actPreFlight(pf.ID, api.NoospherePreFlightActRequest{
								Action: "approve",
								Note:   strings.TrimSpace(p.pfNoteByID[pf.ID]),
							}, snap.activeRealmID, svc)
						}
						rejBtn := braunBtn(c, pal, "pf-reject-"+pf.ID, "x", "驳回", toneDanger, 27)
						if rejBtn.Clicked() {
							p.actPreFlight(pf.ID, api.NoospherePreFlightActRequest{
								Action: "reject",
								Note:   strings.TrimSpace(p.pfNoteByID[pf.ID]),
							}, snap.activeRealmID, svc)
						}
						defBtn := braunBtn(c, pal, "pf-defer-"+pf.ID, "clock", "暂缓", toneNeutral, 27)
						if defBtn.Clicked() {
							p.actPreFlight(pf.ID, api.NoospherePreFlightActRequest{
								Action: "defer",
								Note:   strings.TrimSpace(p.pfNoteByID[pf.ID]),
							}, snap.activeRealmID, svc)
						}
					}
				}

				ui.Box(c).Grow(1)

				reevalBtn := braunBtn(c, pal, "pf-reeval-"+pf.ID, "refresh", "重新评估", toneViolet, 27)
				if reevalBtn.Clicked() {
					p.reevaluatePreFlight(pf.ID, snap.activeRealmID, svc)
				}

				if aid, sid, ok := parseScopeSessionKey(pf.SessionKey); ok {
					jumpBtn := braunBtn(c, pal, "pf-jump-"+pf.ID, "chat", "查看会话", toneNeutral, 27)
					if jumpBtn.Clicked() {
						p.dispatchOpenSession(aid, sid)
					}
				}
			})
		})
}

// --- Async PreFlight Actions ---

func (p *Page) createPreFlight(req api.NoosphereCreatePreFlightRequest, svc ui.Services) {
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
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		pack, err := p.client.CreateNoospherePreFlight(ctx, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("创建预审单失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.preflights.Items = append([]api.NoospherePreFlightPack{pack}, p.preflights.Items...)
		p.clearPreFlightForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已创建任务预审单", state.ToastSuccess, 2*time.Second)
		}
		p.loadPreFlights(req.RealmID, svc)
	}()
}

func (p *Page) actPreFlight(id string, req api.NoospherePreFlightActRequest, realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.preflights.Items {
			if p.preflights.Items[i].ID == id {
				switch req.Action {
				case "approve":
					p.preflights.Items[i].Status = "approved"
				case "reject":
					p.preflights.Items[i].Status = "rejected"
				default:
					p.preflights.Items[i].Status = "resolved"
				}
			}
		}
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		pack, err := p.client.ActOnNoospherePreFlight(ctx, id, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("执行预审操作失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.preflights.Items {
			if p.preflights.Items[i].ID == id {
				p.preflights.Items[i] = pack
			}
		}
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已更新预审状态: "+pack.Status, state.ToastSuccess, 2*time.Second)
		}
		p.loadPreFlights(realmID, svc)
	}()
}

func (p *Page) reevaluatePreFlight(id, realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		pack, err := p.client.ReevaluateNoospherePreFlight(ctx, id, "local", false)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("重新评估失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.preflights.Items {
			if p.preflights.Items[i].ID == id {
				p.preflights.Items[i] = pack
			}
		}
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已完成预审重估", state.ToastSuccess, 2*time.Second)
		}
		p.loadPreFlights(realmID, svc)
	}()
}
