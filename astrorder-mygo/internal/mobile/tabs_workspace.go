package mobile

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// =============================================================================
// 1. Noosphere Tab (识海)
// =============================================================================

func (m *MobileApp) renderNoosphereTab(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	realms := m.collectMobileRealms(snap)

	memCount := snap.NoosphereGlance.MemoryCount
	prinCount := snap.NoosphereGlance.PrincipleCount
	pendingCount := snap.NoosphereGlance.PendingCount
	identityName := "星序数字分身"
	identityTagline := "跨域记忆沉淀、准则校验与任务预审"
	syncPct := 0.0

	var proposals []api.NoosphereProposal
	var preflights []api.NoospherePreFlightPack
	var principles []api.NoospherePrinciple

	if ov := snap.NoosphereOverview; ov != nil {
		if ov.Stats.MemoryCount > 0 || memCount == 0 {
			memCount = max(ov.Stats.MemoryCount, len(ov.Memories))
		}
		if ov.Stats.PrincipleCount > 0 || prinCount == 0 {
			prinCount = max(ov.Stats.PrincipleCount, len(ov.Principles))
		}
		if ov.Identity.Name != "" {
			identityName = ov.Identity.Name
		}
		if ov.Identity.Tagline != "" {
			identityTagline = ov.Identity.Tagline
		}
		syncPct = ov.Stats.SyncScore
		if syncPct > 0 && syncPct <= 1.0 {
			syncPct *= 100
		}

		for _, pr := range ov.Proposals {
			if pr.Status != "" && pr.Status != "pending" {
				continue
			}
			if m.noosphereRealmID != "" && pr.RealmID != "" && pr.RealmID != m.noosphereRealmID {
				continue
			}
			proposals = append(proposals, pr)
		}
		for _, pf := range ov.PreFlightPacks {
			if pf.Status != "" && pf.Status != "pending" {
				continue
			}
			if m.noosphereRealmID != "" && pf.RealmID != "" && pf.RealmID != m.noosphereRealmID {
				continue
			}
			preflights = append(preflights, pf)
		}
		for _, pr := range ov.Principles {
			if m.noosphereRealmID != "" && pr.RealmID != "" && pr.RealmID != m.noosphereRealmID {
				continue
			}
			principles = append(principles, pr)
		}
		pendingCount = len(proposals) + len(preflights)
		if pendingCount == 0 && ov.Stats.PendingCount > 0 && m.noosphereRealmID == "" {
			pendingCount = ov.Stats.PendingCount
		}
	}

	ui.Scroll(c).
		Key("mob-noosphere-scroll").
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			ui.Column(c).
				WidthPercent(100).
				Padding(10, 14, 24, 14).
				Gap(10).
				Children(func() {
					// Horizontal Realm pill selector (全部 / 工作 / 生活 / 个人投资)
					ui.ScrollHorizontal(c).
						Key("mob-noosphere-realms").
						WidthPercent(100).
						Scrollbars(false).
						Gap(8).
						Children(func() {
							renderRealmPill := func(id, label string) {
								active := m.noosphereRealmID == id
								bg := p.CardBg
								border := p.Border
								fg := p.Ink
								if active {
									bg = p.Orange
									border = p.Orange
									fg = ui.Hex("#FFFFFF")
								}
								pill := ui.Row(c).
									Key("mob-realm-"+mobNonEmpty(id, "all")).
									Height(36).
									Padding(0, 14).
									Radius(99).
									Background(bg).
									Border(1, border).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Shrink(0).
									Label("领域 " + label)
								pill.Children(func() {
									ui.Text(c, label).FontSize(13).FontWeight(650).TextColor(fg).SingleLine()
								})
								if pill.Clicked() && !active {
									m.noosphereRealmID = id
									m.triggerHaptic()
									m.refreshNoosphereOverviewAsync(id)
									m.Invalidate()
								}
							}

							renderRealmPill("", "全部")
							for _, rm := range realms {
								renderRealmPill(rm.ID, rm.Name)
							}
						})

					// 识海脉搏卡片 (Pulse Hero Card + CTA)
					ui.Column(c).
						Key("mob-noosphere-pulse-card").
						WidthPercent(100).
						Padding(12, 13).
						Gap(8).
						Radius(16).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						Shadow(0, 4, 16, -4, ui.RGBA(0, 0, 0, 0.08)).
						Children(func() {
							ui.Row(c).WidthPercent(100).Gap(10).AlignItems(ui.Center).Children(func() {
								mobSkeuoIcon(c, "noosphere", "noosphere", 28, p.Violet)
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, identityName).FontSize(15).FontWeight(700).TextColor(p.Ink).SingleLine().Ellipsis("…")
									ui.Text(c, fmt.Sprintf("记忆 %d · 准则 %d · 待确认 %d", memCount, prinCount, pendingCount)).
										Font("monospace").
										FontSize(11).
										TextColor(p.Muted).
										SingleLine()
								})
								if syncPct > 0 {
									mobBadge(c, fmt.Sprintf("同步 %.0f%%", syncPct), p.Violet, p.VioletSoft)
								}
							})

							// Precision Braun metric strip: 记忆 N · 准则 M · 待确认 K
							ui.Row(c).
								WidthPercent(100).
								Padding(7, 8).
								Radius(11).
								Background(p.CardActive).
								Border(1, p.Border).
								Gap(6).
								Children(func() {
									metricCell := func(label string, val int, accent ui.Color) {
										ui.Column(c).Grow(1).AlignItems(ui.Center).Gap(1).Children(func() {
											ui.Text(c, fmt.Sprintf("%d", val)).
												Font("monospace").
												FontSize(16.5).
												FontWeight(750).
												TextColor(accent).
												SingleLine()
											ui.Text(c, label).
												FontSize(10.5).
												FontWeight(600).
												TextColor(p.Muted).
												SingleLine()
										})
									}
									metricCell("记忆", memCount, p.Ink)
									ui.Box(c).Width(1).Height(24).Background(p.Border)
									metricCell("准则", prinCount, p.Violet)
									ui.Box(c).Width(1).Height(24).Background(p.Border)
									pendCol := p.Emerald
									if pendingCount > 0 {
										pendCol = p.Orange
									}
									metricCell("待确认", pendingCount, pendCol)
								})

							_ = identityTagline

							// Prominent 44pt Dual CTAs: 进入识海对话 + 识海化身
							ui.Row(c).WidthPercent(100).Gap(8).Children(func() {
								cta := ui.Row(c).
									Key("mob-enter-noosphere-chat").
									Grow(1).
									Height(44).
									Radius(12).
									Background(p.Orange).
									Justify(ui.Center).
									AlignItems(ui.Center).
									Gap(6).
									Cursor(ui.CursorPointer).
									Label("进入识海对话")
								if cta.Pressed() {
									cta.Background(p.Orange.Alpha(0.86))
								}
								cta.Children(func() {
									mobSVGIcon(c, "sparkles", 15, ui.Hex("#FFFFFF"))
									ui.Text(c, "进入识海对话").
										FontSize(13.5).
										FontWeight(700).
										TextColor(ui.Hex("#FFFFFF")).
										SingleLine()
								})
								if cta.Clicked() {
									m.triggerHaptic()
									m.openNoosphereChat(m.noosphereRealmID)
								}

								avBtn := ui.Row(c).
									Key("mob-enter-noosphere-avatar").
									Width(116).
									Height(44).
									Radius(12).
									Background(p.VioletSoft).
									Border(1, p.Violet.Alpha(0.55)).
									Justify(ui.Center).
									AlignItems(ui.Center).
									Gap(6).
									Cursor(ui.CursorPointer).
									Shrink(0).
									Label("识海化身")
								if avBtn.Pressed() || avBtn.Hovered() {
									avBtn.Border(1, p.Violet)
								}
								avBtn.Children(func() {
									ui.Box(c).
										Size(14, 14).
										Radius(7).
										Background(p.Violet.Alpha(0.20)).
										Border(1.2, p.Violet).
										Center().
										Shrink(0).
										Children(func() {
											ui.Box(c).Size(5, 5).Radius(3).Background(p.Violet)
										})
									ui.Text(c, "识海化身").
										FontSize(13.5).
										FontWeight(700).
										TextColor(p.Violet).
										SingleLine()
								})
								if avBtn.Clicked() {
									m.openNoosphereAvatar(m.noosphereRealmID)
								}
							})
						})

					// Pending PreFlight packs
					if len(preflights) > 0 {
						mobSectionTitle(c, p, "待决任务预审", fmt.Sprintf("%d 项", len(preflights)))
						for _, pf := range preflights {
							m.renderMobilePreFlightCard(c, p, pf)
						}
					}

					// Pending assimilation proposals
					if len(proposals) > 0 {
						mobSectionTitle(c, p, "待确认同化提案", fmt.Sprintf("%d 项", len(proposals)))
						for _, pr := range proposals {
							m.renderMobileProposalCard(c, p, pr)
						}
					}

					if len(preflights) == 0 && len(proposals) == 0 {
						ui.Column(c).
							WidthPercent(100).
							Padding(18, 14).
							Radius(14).
							Background(p.CardBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Gap(6).
							Children(func() {
								mobSVGIcon(c, "check-circle", 22, p.Emerald)
								ui.Text(c, "当前领域暂无待确认提案").FontSize(13.5).FontWeight(650).TextColor(p.Ink)
								ui.Text(c, "新会话与会议中的高价值决策会自动沉淀至此。").FontSize(12).TextColor(p.Muted).Wrap()
							})
					}

					// Active Principles preview (up to 3)
					if len(principles) > 0 {
						mobSectionTitle(c, p, "生效核心准则", fmt.Sprintf("%d 条", len(principles)))
						limit := min(3, len(principles))
						for _, pr := range principles[:limit] {
							pr := pr
							ui.Column(c).
								Key("mob-prin-"+pr.ID).
								WidthPercent(100).
								Padding(12, 14).
								Gap(5).
								Radius(12).
								Background(p.CardBg).
								Border(1, p.Border).
								Children(func() {
									ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
										badgeLabel := "准则"
										badgeFg, badgeBg := p.Violet, p.VioletSoft
										if strings.EqualFold(pr.Category, "redline") {
											badgeLabel = "红线"
											badgeFg, badgeBg = p.Red, p.RedSoft
										}
										mobBadge(c, badgeLabel, badgeFg, badgeBg)
										ui.Text(c, pr.Title).FontSize(13).FontWeight(650).TextColor(p.Ink).Grow(1).MinWidth(0).Wrap()
									})
									if stmt := strings.TrimSpace(mobNonEmpty(pr.Statement, pr.Content)); stmt != "" {
										ui.Text(c, stmt).FontSize(12).LineHeight(1.48).TextColor(p.Muted).Wrap()
									}
								})
						}
					}
				})
		})
}

func (m *MobileApp) collectMobileRealms(snap *mobileSnap) []api.NoosphereRealm {
	if snap.NoosphereOverview != nil && len(snap.NoosphereOverview.Realms) > 0 {
		return snap.NoosphereOverview.Realms
	}
	if len(snap.NoosphereGlance.Realms) > 0 {
		return snap.NoosphereGlance.Realms
	}
	return []api.NoosphereRealm{
		{ID: "work", Name: "工作"},
		{ID: "life", Name: "生活"},
		{ID: "invest", Name: "个人投资"},
	}
}

func (m *MobileApp) renderMobileProposalCard(c *ui.Context, p theme.Palette, pr api.NoosphereProposal) {
	ui.Column(c).
		Key("mob-prop-"+pr.ID).
		WidthPercent(100).
		Padding(13, 14).
		Gap(9).
		Radius(14).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		Children(func() {
			ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
				mobBadge(c, mobProposalKindLabel(pr.Kind), p.Violet, p.VioletSoft)
				if pr.Confidence > 0 {
					pct := pr.Confidence
					if pct <= 1.0 {
						pct *= 100
					}
					mobBadge(c, fmt.Sprintf("置信 %.0f%%", pct), p.Muted, p.WellBg)
				}
				ui.Spacer(c)
				if ts := mobFormatShortTime(pr.CreatedAt); ts != "" {
					ui.Text(c, ts).Font("monospace").FontSize(10.5).TextColor(p.Subtle).SingleLine()
				}
			})

			title := mobNonEmpty(pr.Title, pr.Summary, "新记忆同化提案")
			ui.Text(c, title).FontSize(14).FontWeight(680).TextColor(p.Ink).Wrap()
			if pr.Summary != "" && pr.Summary != title {
				ui.Text(c, pr.Summary).FontSize(12.5).LineHeight(1.5).TextColor(p.Muted).Wrap()
			}

			ui.Row(c).WidthPercent(100).Gap(10).Children(func() {
				acceptBtn := ui.Row(c).
					Key("mob-prop-ok-"+pr.ID).
					Grow(1).
					Height(44).
					Radius(11).
					Background(p.Emerald).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("同意入库")
				acceptBtn.Children(func() {
					mobSVGIcon(c, "check", 15, ui.Hex("#FFFFFF"))
					ui.Text(c, "同意入库").FontSize(13.5).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
				if acceptBtn.Clicked() {
					m.resolveMobileProposal(pr.ID, "accept")
				}

				skipBtn := ui.Row(c).
					Key("mob-prop-skip-"+pr.ID).
					Grow(1).
					Height(44).
					Radius(11).
					Background(p.CardActive).
					Border(1, p.BorderStrong).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("略过")
				skipBtn.Children(func() {
					mobSVGIcon(c, "x", 15, p.Muted)
					ui.Text(c, "略过").FontSize(13.5).FontWeight(650).TextColor(p.Muted).SingleLine()
				})
				if skipBtn.Clicked() {
					m.resolveMobileProposal(pr.ID, "dismiss")
				}
			})
		})
}

func (m *MobileApp) renderMobilePreFlightCard(c *ui.Context, p theme.Palette, pf api.NoospherePreFlightPack) {
	accent := p.Orange
	if len(pf.TriggeredRedlines) > 0 || pf.AutonomyLevel == "L3" {
		accent = p.Red
	}
	ui.Column(c).
		Key("mob-pf-"+pf.ID).
		WidthPercent(100).
		Padding(11, 13).
		Gap(7).
		Radius(14).
		Background(p.CardBg).
		Border(1.5, accent).
		Children(func() {
			ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				mobBadge(c, mobNonEmpty(pf.AutonomyLevel, "L2")+" 预审", accent, accent.Alpha(0.14))
				if len(pf.TriggeredRedlines) > 0 {
					mobBadge(c, fmt.Sprintf("触发 %d 条红线", len(pf.TriggeredRedlines)), p.Red, p.RedSoft)
				}
				if pf.ProjectName != "" {
					mobBadge(c, pf.ProjectName, p.Muted, p.WellBg)
				}
			})

			ui.Text(c, mobNonEmpty(pf.Title, "高风险任务预审")).FontSize(14).FontWeight(700).TextColor(p.Ink).Wrap()
			if pf.Summary != "" {
				ui.Text(c, pf.Summary).FontSize(12.5).LineHeight(1.5).TextColor(p.Muted).Wrap()
			}
			if pf.Recommendation != "" {
				ui.Row(c).
					WidthPercent(100).
					Padding(8, 10).
					Radius(9).
					Background(p.CardActive).
					Border(1, p.Border).
					Children(func() {
						ui.Text(c, "识海建议："+pf.Recommendation).FontSize(12).TextColor(p.Ink).Wrap()
					})
			}

			ui.Row(c).WidthPercent(100).Gap(10).Children(func() {
				okBtn := ui.Row(c).
					Key("mob-pf-ok-"+pf.ID).
					Grow(1).
					Height(44).
					Radius(11).
					Background(p.Orange).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("同意入库")
				okBtn.Children(func() {
					mobSVGIcon(c, "check", 15, ui.Hex("#FFFFFF"))
					ui.Text(c, "同意入库").FontSize(13.5).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
				if okBtn.Clicked() {
					m.actOnMobilePreFlight(pf.ID, "approve")
				}

				skipBtn := ui.Row(c).
					Key("mob-pf-skip-"+pf.ID).
					Grow(1).
					Height(44).
					Radius(11).
					Background(p.CardActive).
					Border(1, p.BorderStrong).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("略过")
				skipBtn.Children(func() {
					mobSVGIcon(c, "x", 15, p.Muted)
					ui.Text(c, "略过").FontSize(13.5).FontWeight(650).TextColor(p.Muted).SingleLine()
				})
				if skipBtn.Clicked() {
					m.actOnMobilePreFlight(pf.ID, "dismiss")
				}
			})
		})
}

func (m *MobileApp) resolveMobileProposal(id, action string) {
	nextStatus := "dismissed"
	toastMsg := "已略过该提案"
	if action == "accept" {
		nextStatus = "accepted"
		toastMsg = "已同意入库至识海"
	}
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			if st.Noosphere.Overview != nil {
				for i := range st.Noosphere.Overview.Proposals {
					if st.Noosphere.Overview.Proposals[i].ID == id {
						st.Noosphere.Overview.Proposals[i].Status = nextStatus
					}
				}
				if st.Noosphere.Overview.Stats.PendingCount > 0 {
					st.Noosphere.Overview.Stats.PendingCount--
				}
				if action == "accept" {
					st.Noosphere.Overview.Stats.MemoryCount++
				}
			}
			if st.Noosphere.Glance.PendingCount > 0 {
				st.Noosphere.Glance.PendingCount--
			}
			if action == "accept" {
				st.Noosphere.Glance.MemoryCount++
			}
		})
	}
	m.triggerHaptic()
	m.pushToast(toastMsg, state.ToastSuccess)
	m.Invalidate()

	if m.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := m.client.ResolveNoosphereProposal(ctx, id, action, nil); err != nil {
			m.pushToast("提案操作失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

func (m *MobileApp) actOnMobilePreFlight(id, action string) {
	nextStatus := "dismissed"
	toastMsg := "已略过该预审项"
	if action == "approve" {
		nextStatus = "approved"
		toastMsg = "已批准该预审放行"
	}
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			if st.Noosphere.Overview != nil {
				for i := range st.Noosphere.Overview.PreFlightPacks {
					if st.Noosphere.Overview.PreFlightPacks[i].ID == id {
						st.Noosphere.Overview.PreFlightPacks[i].Status = nextStatus
					}
				}
			}
		})
	}
	m.triggerHaptic()
	m.pushToast(toastMsg, state.ToastSuccess)
	m.Invalidate()

	if m.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := m.client.ActOnNoospherePreFlight(ctx, id, api.NoospherePreFlightActRequest{Action: action}); err != nil {
			m.pushToast("预审操作失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

func (m *MobileApp) refreshNoosphereOverviewAsync(realmID string) {
	if m.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		ov, err := m.client.GetNoosphereOverview(ctx, realmID)
		if err != nil {
			return
		}
		if m.store != nil {
			cp := ov
			m.store.Update(func(st *state.State) {
				st.Noosphere.Overview = &cp
				st.Noosphere.ActiveRealmID = realmID
				st.Noosphere.Glance.MemoryCount = max(ov.Stats.MemoryCount, len(ov.Memories))
				st.Noosphere.Glance.PrincipleCount = max(ov.Stats.PrincipleCount, len(ov.Principles))
				st.Noosphere.Glance.PendingCount = ov.Stats.PendingCount
			})
		}
		m.Invalidate()
	}()
}

func mobProposalKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "principle", "principle_reinforce", "boundary", "redline":
		return "准则提案"
	case "relation", "new_relation", "project_link":
		return "关系脉络"
	default:
		return "记忆提案"
	}
}

// =============================================================================
// 2. Inbox Tab (待办与审批)
// =============================================================================

func (m *MobileApp) renderInboxTab(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if m.inboxFilter == "" {
		m.inboxFilter = "all"
	}

	m.mu.RLock()
	loaded := m.inboxLoaded
	loading := m.inboxLoading
	errMsg := m.inboxErr
	todos := append([]api.OfficeTodoItem(nil), m.todos...)
	meetActions := append([]api.MeetingActionItem(nil), m.meetActions...)
	m.mu.RUnlock()

	if !loaded && !loading && m.client != nil {
		m.loadMobileInboxAsync()
	}

	var pendingApprovals []api.Approval
	for _, ap := range snap.Approvals {
		if ap.State == "" || ap.State == "pending" {
			pendingApprovals = append(pendingApprovals, ap)
		}
	}
	openTodos := 0
	for _, td := range todos {
		if td.Status != "done" {
			openTodos++
		}
	}
	openMeetActions := 0
	for _, ma := range meetActions {
		if ma.Status != "done" {
			openMeetActions++
		}
	}

	ui.Column(c).
		Key("mob-inbox-tab").
		Fill().
		Background(p.CanvasBg).
		MinHeight(0).
		Children(func() {
			// Quick-add todo bar (+ 添加待办事项… + 添加)
			ui.Row(c).
				Key("mob-todo-quickadd").
				WidthPercent(100).
				Padding(10, 14, 6, 14).
				Gap(8).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					ui.Row(c).
						Grow(1).
						MinWidth(0).
						Height(44).
						Padding(0, 12).
						Radius(12).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						AlignItems(ui.Center).
						Children(func() {
							in := ui.TextInputBase(c.Key("mob-todo-input"), &m.todoDraft).
								WidthPercent(100).
								FontSize(14).
								TextColor(p.Ink).
								Placeholder("+ 添加待办事项…").
								PlaceholderColor(p.Subtle).
								FocusRing(false).
								Label("新待办输入框")
							if in.Submitted() && strings.TrimSpace(m.todoDraft) != "" {
								m.submitQuickTodo()
							}
						})

					canAdd := strings.TrimSpace(m.todoDraft) != ""
					addBg := p.SubmitDisabled
					addFg := p.Subtle
					if canAdd {
						addBg = p.Orange
						addFg = ui.Hex("#FFFFFF")
					}
					addBtn := ui.Row(c).
						Key("mob-todo-add-btn").
						Height(44).
						Padding(0, 16).
						Radius(12).
						Background(addBg).
						Justify(ui.Center).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("添加")
					addBtn.Children(func() {
						ui.Text(c, "添加").FontSize(13.5).FontWeight(700).TextColor(addFg).SingleLine()
					})
					if addBtn.Clicked() && canAdd {
						m.submitQuickTodo()
					}
				})

			// Horizontal filter chips: 全部 / 待审批 / 个人待办 / 会议行动项
			ui.ScrollHorizontal(c).
				Key("mob-inbox-filters").
				WidthPercent(100).
				Scrollbars(false).
				Padding(4, 14, 8, 14).
				Gap(8).
				Shrink(0).
				Children(func() {
					filters := []struct {
						id    string
						label string
						count int
					}{
						{"all", "全部", len(pendingApprovals) + openTodos + openMeetActions},
						{"approvals", "待审批", len(pendingApprovals)},
						{"personal", "个人待办", openTodos},
						{"meetings", "会议行动项", openMeetActions},
					}
					for _, f := range filters {
						f := f
						active := m.inboxFilter == f.id
						bg := p.CardBg
						border := p.Border
						fg := p.Ink
						if active {
							bg = p.Orange
							border = p.Orange
							fg = ui.Hex("#FFFFFF")
						}
						chip := ui.Row(c).
							Key("mob-inbox-f-"+f.id).
							Height(34).
							Padding(0, 12).
							Gap(5).
							Radius(99).
							Background(bg).
							Border(1, border).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label(f.label)
						chip.Children(func() {
							ui.Text(c, f.label).FontSize(12.5).FontWeight(650).TextColor(fg).SingleLine()
							if f.count > 0 {
								cntBg := p.WellBg
								cntFg := p.Muted
								if active {
									cntBg = ui.RGBA(255, 255, 255, 0.22)
									cntFg = ui.Hex("#FFFFFF")
								}
								ui.Box(c).Padding(1, 5).Radius(99).Background(cntBg).Children(func() {
									ui.Text(c, fmt.Sprintf("%d", f.count)).Font("monospace").FontSize(10.5).FontWeight(700).TextColor(cntFg).SingleLine()
								})
							}
						})
						if chip.Clicked() {
							m.inboxFilter = f.id
							m.triggerHaptic()
							m.Invalidate()
						}
					}
				})

			// Scrollable cards list
			ui.Scroll(c).
				Key("mob-inbox-list").
				Grow(1).
				WidthPercent(100).
				MinHeight(0).
				Children(func() {
					ui.Column(c).WidthPercent(100).Padding(4, 14, 24, 14).Gap(10).Children(func() {
						if errMsg != "" {
							ui.Row(c).WidthPercent(100).Padding(10, 12).Gap(8).Radius(11).Background(p.RedSoft).Border(1, p.Red).AlignItems(ui.Center).Children(func() {
								mobSVGIcon(c, "alert-triangle", 15, p.Red)
								ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Grow(1).MinWidth(0).Wrap()
							})
						}
						if loading && !loaded {
							ui.Row(c).WidthPercent(100).Padding(16).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
								theme.LiveSpinner(c, p, 16)
								ui.Text(c, "正在同步待办与行动项…").FontSize(13).TextColor(p.Muted)
							})
						}

						shown := 0
						if (m.inboxFilter == "all" || m.inboxFilter == "approvals") && len(pendingApprovals) > 0 {
							mobSectionTitle(c, p, "待审批操作", fmt.Sprintf("%d 项", len(pendingApprovals)))
							for _, ap := range pendingApprovals {
								m.renderMobileApprovalCard(c, p, snap, ap)
								shown++
							}
						}

						if (m.inboxFilter == "all" || m.inboxFilter == "personal") && len(todos) > 0 {
							mobSectionTitle(c, p, "个人待办", fmt.Sprintf("%d 项未完成", openTodos))
							for _, td := range todos {
								m.renderMobileTodoCard(c, p, td)
								shown++
							}
						}

						if (m.inboxFilter == "all" || m.inboxFilter == "meetings") && len(meetActions) > 0 {
							mobSectionTitle(c, p, "会议行动项", fmt.Sprintf("%d 项跟进", openMeetActions))
							for _, ma := range meetActions {
								m.renderMobileMeetingActionCard(c, p, ma)
								shown++
							}
						}

						if shown == 0 && !loading {
							ui.Column(c).
								WidthPercent(100).
								Padding(28, 16).
								Radius(14).
								Background(p.CardBg).
								Border(1, p.Border).
								AlignItems(ui.Center).
								Gap(8).
								Children(func() {
									mobSVGIcon(c, "check-circle", 24, p.Emerald)
									ui.Text(c, "全部清零，节奏清晰").FontSize(14.5).FontWeight(700).TextColor(p.Ink)
									ui.Text(c, "可在顶部快速添加个人待办，或在会议纪要中自动汇入行动项。").FontSize(12).TextColor(p.Muted).Wrap()
								})
						}
					})
				})
		})
}

func (m *MobileApp) renderMobileTodoCard(c *ui.Context, p theme.Palette, td api.OfficeTodoItem) {
	isDone := td.Status == "done"
	ui.Row(c).
		Key("mob-todo-"+td.ID).
		WidthPercent(100).
		MinHeight(54).
		Padding(6, 12, 6, 6).
		Gap(8).
		AlignItems(ui.Center).
		Radius(13).
		Background(p.CardBg).
		Border(1, p.Border).
		Children(func() {
			// 44x44 touch-friendly checkbox toggle
			chk := ui.Box(c).
				Key("mob-todo-chk-"+td.ID).
				Size(44, 44).
				Center().
				Cursor(ui.CursorPointer).
				Shrink(0).
				Label("切换待办完成 " + td.Text)
			chk.Children(func() {
				boxBg := p.CardActive
				boxBorder := p.BorderStrong
				if isDone {
					boxBg = p.Emerald
					boxBorder = p.Emerald
				}
				ui.Box(c).
					Size(22, 22).
					Radius(7).
					Background(boxBg).
					Border(1.5, boxBorder).
					Center().
					Children(func() {
						if isDone {
							mobSVGIcon(c, "check", 13, ui.Hex("#FFFFFF"))
						}
					})
			})
			if chk.Clicked() {
				m.toggleMobileTodo(td)
			}

			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Padding(4, 0).Children(func() {
				txtCol := p.Ink
				if isDone {
					txtCol = p.Subtle
				}
				ui.Text(c, td.Text).FontSize(14).FontWeight(600).TextColor(txtCol).Wrap()
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					if td.Priority != "" {
						pLabel, pFg, pBg := "中", p.Amber, p.AmberSoft
						switch strings.ToLower(td.Priority) {
						case "high":
							pLabel, pFg, pBg = "高优", p.Red, p.RedSoft
						case "low":
							pLabel, pFg, pBg = "低", p.Muted, p.WellBg
						}
						mobBadge(c, pLabel, pFg, pBg)
					}
					if td.DueDate != "" {
						mobBadge(c, td.DueDate, p.Muted, p.WellBg)
					}
				})
			})
		})
}

func (m *MobileApp) renderMobileMeetingActionCard(c *ui.Context, p theme.Palette, ma api.MeetingActionItem) {
	isDone := ma.Status == "done"
	ui.Row(c).
		Key("mob-ma-"+ma.MeetingID+"-"+ma.ID).
		WidthPercent(100).
		MinHeight(56).
		Padding(6, 12, 6, 6).
		Gap(8).
		AlignItems(ui.Center).
		Radius(13).
		Background(p.CardBg).
		Border(1, p.Border).
		Children(func() {
			// 44x44 touch-friendly checkbox toggle
			chk := ui.Box(c).
				Key("mob-ma-chk-"+ma.ID).
				Size(44, 44).
				Center().
				Cursor(ui.CursorPointer).
				Shrink(0).
				Label("切换会议行动项 " + ma.Text)
			chk.Children(func() {
				boxBg := p.CardActive
				boxBorder := p.Blue
				if isDone {
					boxBg = p.Emerald
					boxBorder = p.Emerald
				}
				ui.Box(c).
					Size(22, 22).
					Radius(7).
					Background(boxBg).
					Border(1.5, boxBorder).
					Center().
					Children(func() {
						if isDone {
							mobSVGIcon(c, "check", 13, ui.Hex("#FFFFFF"))
						}
					})
			})
			if chk.Clicked() {
				m.toggleMobileMeetingAction(ma)
			}

			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Padding(4, 0).Children(func() {
				txtCol := p.Ink
				if isDone {
					txtCol = p.Subtle
				}
				ui.Text(c, ma.Text).FontSize(14).FontWeight(600).TextColor(txtCol).Wrap()
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					if ma.MeetingTitle != "" {
						mobBadge(c, ma.MeetingTitle, p.Blue, p.BlueSoft)
					}
					if ma.Owner != "" {
						mobBadge(c, ma.Owner, p.Muted, p.WellBg)
					}
					if ma.DueDate != "" {
						mobBadge(c, ma.DueDate, p.Amber, p.AmberSoft)
					}
				})
			})
		})
}

func (m *MobileApp) loadMobileInboxAsync() {
	m.mu.Lock()
	if m.inboxLoading {
		m.mu.Unlock()
		return
	}
	m.inboxLoading = true
	m.inboxErr = ""
	m.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		todos, openTodos, tErr := m.client.ListTodos(ctx)
		actions, openActions, mErr := m.client.ListMeetingActionItems(ctx, "open")

		var errs []string
		if tErr != nil {
			errs = append(errs, tErr.Error())
		}
		if mErr != nil {
			errs = append(errs, mErr.Error())
		}

		m.mu.Lock()
		m.inboxLoading = false
		m.inboxLoaded = true
		m.inboxCacheRev++
		if tErr == nil {
			m.todos = todos
		}
		if mErr == nil {
			m.meetActions = actions
		}
		m.inboxErr = strings.Join(errs, "；")
		m.mu.Unlock()

		if m.store != nil && (tErr == nil || mErr == nil) {
			m.store.Update(func(st *state.State) {
				st.PendingInboxCount = openTodos + openActions
			})
		}
		m.Invalidate()
	}()
}

func (m *MobileApp) submitQuickTodo() {
	text := strings.TrimSpace(m.todoDraft)
	if text == "" {
		return
	}
	m.todoDraft = ""
	tempID := fmt.Sprintf("local-todo-%d", time.Now().UnixNano())
	localItem := api.OfficeTodoItem{
		ID:       tempID,
		Text:     text,
		Status:   "open",
		Priority: "medium",
	}

	m.mu.Lock()
	m.todos = append([]api.OfficeTodoItem{localItem}, m.todos...)
	m.inboxLoaded = true
	m.inboxCacheRev++
	m.mu.Unlock()

	m.triggerHaptic()
	m.pushToast("已添加待办："+text, state.ToastSuccess)
	m.Invalidate()

	if m.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		created, err := m.client.CreateTodo(ctx, api.OfficeTodoItem{
			Text:     text,
			Status:   "open",
			Priority: "medium",
		})
		if err != nil {
			m.pushToast("同步待办失败："+err.Error(), state.ToastError)
			m.Invalidate()
			return
		}
		m.mu.Lock()
		for i := range m.todos {
			if m.todos[i].ID == tempID {
				m.todos[i] = created
				break
			}
		}
		m.inboxCacheRev++
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) toggleMobileTodo(td api.OfficeTodoItem) {
	nextStatus := "done"
	if td.Status == "done" {
		nextStatus = "open"
	}
	m.mu.Lock()
	for i := range m.todos {
		if m.todos[i].ID == td.ID {
			m.todos[i].Status = nextStatus
			break
		}
	}
	m.inboxCacheRev++
	m.mu.Unlock()
	m.triggerHaptic()
	m.Invalidate()

	if m.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		stVal := nextStatus
		if _, err := m.client.PatchTodo(ctx, td.ID, api.OfficeTodoPatchRequest{Status: &stVal}); err != nil {
			m.pushToast("更新待办失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

func (m *MobileApp) toggleMobileMeetingAction(ma api.MeetingActionItem) {
	nextDone := ma.Status != "done"
	nextStatus := "open"
	if nextDone {
		nextStatus = "done"
	}
	m.mu.Lock()
	for i := range m.meetActions {
		if m.meetActions[i].ID == ma.ID && m.meetActions[i].MeetingID == ma.MeetingID {
			m.meetActions[i].Status = nextStatus
			break
		}
	}
	m.inboxCacheRev++
	m.mu.Unlock()
	m.triggerHaptic()
	m.Invalidate()

	if m.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := m.client.ToggleMeetingActionItem(ctx, ma.MeetingID, ma.ID, nextDone); err != nil {
			m.pushToast("更新会议行动项失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

// =============================================================================
// 3. More Tab (更多 + Subpages: accounts / analytics / meetings / bots)
// =============================================================================

func (m *MobileApp) renderMoreTab(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	switch snap.MoreSubPage {
	case "accounts":
		m.renderMoreAccountsPage(c, p)
	case "analytics":
		m.renderMoreAnalyticsPage(c, p)
	case "meetings":
		m.renderMoreMeetingsPage(c, p)
	case "bots":
		m.renderMoreBotsPage(c, p)
	default:
		m.renderMoreRootMenu(c, p, snap)
	}
}

func (m *MobileApp) renderMoreRootMenu(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.mu.RLock()
	activeURL := m.cfg.ActiveURL
	if activeURL == "" {
		activeURL = mobNonEmpty(m.cfg.LANURL, m.cfg.WANURL, "未配置地址")
	}
	m.mu.RUnlock()

	routeBadge := "LAN"
	switch strings.ToLower(strings.TrimSpace(snap.RouteKind)) {
	case "wan":
		routeBadge = "WAN"
	case "local":
		routeBadge = "本地"
	}
	connDot := p.Emerald
	connText := "已连接 · " + routeBadge
	if !snap.Connected {
		connDot = p.Amber
		connText = "待连接 · " + routeBadge
		if snap.ConnectionError != "" {
			connDot = p.Red
			connText = "连接异常 · " + routeBadge
		}
	}

	ui.Scroll(c).
		Key("mob-more-root-scroll").
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			ui.Column(c).WidthPercent(100).Padding(12, 14, 24, 14).Gap(14).Children(func() {
				// Connection Status Card (tapping opens Server Setup)
				connCard := ui.Row(c).
					Key("mob-more-conn-card").
					WidthPercent(100).
					Padding(14, 15).
					Gap(11).
					AlignItems(ui.Center).
					Radius(15).
					Background(p.CardBg).
					Border(1, p.BorderStrong).
					Cursor(ui.CursorPointer).
					Label("服务器连接状态")
				if connCard.Hovered() || connCard.Pressed() {
					connCard.Background(p.CardHover)
				}
				connCard.Children(func() {
					ui.Box(c).
						Size(40, 40).
						Radius(11).
						Background(p.CardActive).
						Border(1, p.Border).
						Center().
						Shrink(0).
						Children(func() {
							mobSkeuoIcon(c, "plug", "wifi", 22, connDot)
						})
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							theme.StatusDot(c, connDot, 8)
							ui.Text(c, connText).FontSize(14).FontWeight(700).TextColor(p.Ink).SingleLine()
						})
						ui.Text(c, activeURL).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…")
					})
					mobSVGIcon(c, "chevron-right", 16, p.Subtle)
				})
				if connCard.Clicked() {
					m.triggerHaptic()
					m.OpenSetup()
				}

				// Group 1: Ops & Collab
				mobSectionTitle(c, p, "运维与协同工作台", "")
				ui.Column(c).
					WidthPercent(100).
					Radius(15).
					Background(p.CardBg).
					Border(1, p.Border).
					Clip().
					Children(func() {
						m.renderMoreMenuRow(c, p, "accounts", "accounts", "sliders", "账号与配额", "Antigravity 多账号额度与切换", true, func() {
							m.moreSubPage = "accounts"
							m.triggerHaptic()
							m.Invalidate()
						})
						m.renderMoreMenuRow(c, p, "analytics", "analytics", "chart-line", "用量统计", "今日 Token 与分模型占比", true, func() {
							m.moreSubPage = "analytics"
							m.triggerHaptic()
							m.Invalidate()
						})
						m.renderMoreMenuRow(c, p, "meetings", "meetings", "mic", "会议与录音", "最近会议纪要与录音状态", true, func() {
							m.moreSubPage = "meetings"
							m.triggerHaptic()
							m.Invalidate()
						})
						m.renderMoreMenuRow(c, p, "bots", "groups", "bot", "Bot 与群聊", "智能体机器人与多 Agent 群聊", false, func() {
							m.moreSubPage = "bots"
							m.triggerHaptic()
							m.Invalidate()
						})
					})

				// Group 2: System & Preferences
				mobSectionTitle(c, p, "系统与偏好", "")
				ui.Column(c).
					WidthPercent(100).
					Radius(15).
					Background(p.CardBg).
					Border(1, p.Border).
					Clip().
					Children(func() {
						m.renderMoreMenuRow(c, p, "server", "settings", "settings", "服务器与线路设置", "LAN / WAN 智能选路与 Token", true, func() {
							m.triggerHaptic()
							m.OpenSetup()
						})

						// Dark mode switch row
						darkVal := snap.Dark
						ui.Row(c).
							Key("mob-more-dark-row").
							WidthPercent(100).
							MinHeight(54).
							Padding(10, 14).
							Gap(11).
							AlignItems(ui.Center).
							BorderWidth(0, 0, 1, 0).
							BorderColor(p.Border).
							Children(func() {
								iconName := "theme-moon"
								if snap.Dark {
									iconName = "theme-sun"
								}
								ui.Box(c).Size(30, 30).Radius(8).Background(p.WellBg).Center().Shrink(0).Children(func() {
									mobSVGIcon(c, iconName, 16, p.Orange)
								})
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, "深色模式").FontSize(14.5).FontWeight(600).TextColor(p.Ink).SingleLine()
									ui.Text(c, "Braun ET66 深灰高对比度界面").FontSize(11.5).TextColor(p.Muted).SingleLine()
								})
								sw := ui.Switch(c.Key("mob-dark-switch"), &darkVal).Label("深色模式开关")
								if sw.Changed() {
									if m.store != nil {
										m.store.SetDark(darkVal)
									}
									m.triggerHaptic()
									m.Invalidate()
								}
							})

						// About row
						aboutRow := ui.Row(c).
							Key("mob-more-about-row").
							WidthPercent(100).
							MinHeight(54).
							Padding(10, 14).
							Gap(11).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("关于星序 iOS 原生版")
						if aboutRow.Hovered() || aboutRow.Pressed() {
							aboutRow.Background(p.CardHover)
						}
						aboutRow.Children(func() {
							if logo := theme.BrandLogo(p.Dark); logo != nil {
								ui.Image(c, logo).Size(30, 30).Radius(8).Shrink(0)
							} else {
								mobSVGIcon(c, "info", 18, p.Orange)
							}
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								ui.Text(c, "关于星序 iOS 原生版").FontSize(14.5).FontWeight(600).TextColor(p.Ink).SingleLine()
								ui.Text(c, "MyGo Metal GPU 原生架构 · 零 WebView").FontSize(11.5).TextColor(p.Muted).SingleLine()
							})
							mobBadge(c, "iOS", p.Orange, p.OrangeSoft)
						})
						if aboutRow.Clicked() {
							m.triggerHaptic()
							m.pushToast("星序 iOS 原生版 · MyGo Metal GPU", state.ToastInfo)
						}
					})
			})
		})
}

func (m *MobileApp) renderMoreMenuRow(
	c *ui.Context,
	p theme.Palette,
	key, skeuoIcon, fallbackSVG, title, subtitle string,
	divider bool,
	onTap func(),
) {
	row := ui.Row(c).
		Key("mob-more-row-"+key).
		WidthPercent(100).
		MinHeight(56).
		Padding(10, 14).
		Gap(11).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label(title)
	if divider {
		row.BorderWidth(0, 0, 1, 0).BorderColor(p.Border)
	}
	if row.Hovered() || row.Pressed() {
		row.Background(p.CardHover)
	}
	row.Children(func() {
		ui.Box(c).Size(32, 32).Radius(9).Background(p.CardActive).Border(1, p.Border).Center().Shrink(0).Children(func() {
			mobSkeuoIcon(c, skeuoIcon, fallbackSVG, 22, p.Orange)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(14.5).FontWeight(620).TextColor(p.Ink).SingleLine()
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(11.5).TextColor(p.Muted).SingleLine().Ellipsis("…")
			}
		})
		mobSVGIcon(c, "chevron-right", 15, p.Subtle)
	})
	if row.Clicked() && onTap != nil {
		onTap()
	}
}

// --- Subpage: Accounts & Quota ("accounts") ---

func (m *MobileApp) renderMoreAccountsPage(c *ui.Context, p theme.Palette) {
	m.mu.RLock()
	loaded := m.accountsLoaded
	loading := m.accountsLoading
	switching := m.accountsSwitching
	errMsg := m.accountsErr
	accs := append([]api.AgyAccount(nil), m.agyAccounts...)
	agySt := m.agyState
	quotas := make(map[string]*api.AgyQuota, len(m.agyQuotas))
	for k, v := range m.agyQuotas {
		quotas[k] = v
	}
	m.mu.RUnlock()

	if !loaded && !loading && m.client != nil {
		m.loadMobileAccountsAsync(false)
	}

	ui.Scroll(c).
		Key("mob-accounts-scroll").
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			ui.Column(c).WidthPercent(100).Padding(12, 14, 24, 14).Gap(12).Children(func() {
				// Header toolbar: Antigravity badge + Refresh All button
				ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(8).Children(func() {
					if bmp := theme.AgentBrandBitmap("antigravity", p.Dark); bmp != nil {
						ui.Image(c, bmp).Size(24, 24).Fit(ui.Contain).Radius(6).Shrink(0)
					}
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						ui.Text(c, "Antigravity 多账号配额").FontSize(15).FontWeight(700).TextColor(p.Ink).SingleLine()
						ui.Text(c, fmt.Sprintf("共 %d 个账号 · 5 小时 / 每周余量", len(accs))).FontSize(11.5).TextColor(p.Muted).SingleLine()
					})

					refBtn := ui.Row(c).
						Key("mob-acc-refresh-all").
						Height(36).
						Padding(0, 12).
						Gap(5).
						Radius(10).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("刷新额度")
					refBtn.Children(func() {
						if loading {
							theme.LiveSpinner(c, p, 13)
						} else {
							mobSVGIcon(c, "refresh", 13.5, p.Orange)
						}
						ui.Text(c, "刷新额度").FontSize(12.5).FontWeight(650).TextColor(p.Ink).SingleLine()
					})
					if refBtn.Clicked() && !loading && m.client != nil {
						m.triggerHaptic()
						m.loadMobileAccountsAsync(true)
					}
				})

				if errMsg != "" {
					ui.Row(c).WidthPercent(100).Padding(10, 12).Radius(11).Background(p.RedSoft).Border(1, p.Red).Children(func() {
						ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
					})
				}

				if loading && len(accs) == 0 {
					ui.Row(c).WidthPercent(100).Padding(24).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
						theme.LiveSpinner(c, p, 16)
						ui.Text(c, "正在读取多账号配额…").FontSize(13).TextColor(p.Muted)
					})
				}

				if loaded && len(accs) == 0 && !loading {
					ui.Column(c).WidthPercent(100).Padding(24, 14).Radius(14).Background(p.CardBg).Border(1, p.Border).AlignItems(ui.Center).Gap(6).Children(func() {
						mobSVGIcon(c, "sliders", 22, p.Subtle)
						ui.Text(c, "暂无已保存的 Antigravity 账号").FontSize(13.5).FontWeight(650).TextColor(p.Ink)
					})
				}

				for _, acc := range accs {
					acc := acc
					isCurrent := acc.Current || (agySt.CurrentAccountID != "" && agySt.CurrentAccountID == acc.ID)
					q := quotas[acc.ID]
					m.renderMobileAccountCard(c, p, acc, isCurrent, q, switching || loading)
				}
			})
		})
}

func (m *MobileApp) renderMobileAccountCard(c *ui.Context, p theme.Palette, acc api.AgyAccount, isCurrent bool, q *api.AgyQuota, busy bool) {
	borderCol := p.Border
	if isCurrent {
		borderCol = p.Orange
	}

	fiveHourPct, weeklyPct, hasDualWindow, extraTiles := mobExtractAccountQuotaWindows(q)

	ui.Column(c).
		Key("mob-acc-card-"+acc.ID).
		WidthPercent(100).
		Padding(14).
		Gap(10).
		Radius(15).
		Background(p.CardBg).
		Border(1.2, borderCol).
		Children(func() {
			// Header: status dot + account name + email + badges
			ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
				dotCol := p.Subtle
				if isCurrent {
					dotCol = p.Emerald
				}
				theme.StatusDot(c, dotCol, 8)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, mobNonEmpty(acc.Name, acc.ID)).FontSize(15).FontWeight(700).TextColor(p.Ink).SingleLine().Ellipsis("…")
						if isCurrent {
							mobBadge(c, "当前使用", p.Emerald, p.EmeraldSoft)
						}
						if q != nil && mobNonEmpty(q.Plan, q.TierID) != "" {
							mobBadge(c, mobNonEmpty(q.Plan, q.TierID), p.Orange, p.OrangeSoft)
						}
					})
					if sub := mobNonEmpty(acc.Email, acc.ID); sub != "" {
						ui.Text(c, sub).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…")
					}
				})
			})

			// Compact 5 小时 / 每周 quota bars
			if hasDualWindow {
				ui.Row(c).WidthPercent(100).Gap(8).Children(func() {
					mobQuotaWindowTile(c, p, "5 小时", fiveHourPct)
					mobQuotaWindowTile(c, p, "每周", weeklyPct)
				})
			} else if len(extraTiles) > 0 {
				ui.Row(c).WidthPercent(100).Gap(8).Wrap().Children(func() {
					limit := min(4, len(extraTiles))
					for _, t := range extraTiles[:limit] {
						mobQuotaWindowTile(c, p, t.label, t.pct)
					}
				})
			} else {
				ui.Box(c).WidthPercent(100).Padding(9, 10).Radius(10).Background(p.CardActive).Border(1, p.Border).Children(func() {
					ui.Text(c, "尚未获取额度，点击「刷新额度」拉取最新配额。").FontSize(12).TextColor(p.Subtle).Wrap()
				})
			}

			// Action buttons: 刷新额度 + 切换
			ui.Row(c).WidthPercent(100).Gap(8).Children(func() {
				refOne := ui.Row(c).
					Key("mob-acc-ref-"+acc.ID).
					Grow(1).
					Height(40).
					Radius(10).
					Background(p.CardActive).
					Border(1, p.BorderStrong).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(5).
					Cursor(ui.CursorPointer).
					Label("刷新 " + acc.Name)
				refOne.Children(func() {
					mobSVGIcon(c, "refresh", 13.5, p.Muted)
					ui.Text(c, "刷新额度").FontSize(13).FontWeight(620).TextColor(p.Ink).SingleLine()
				})
				if refOne.Clicked() && !busy && m.client != nil {
					m.triggerHaptic()
					m.refreshSingleAccountQuotaAsync(acc.ID)
				}

				swBg := p.Orange
				swFg := ui.Hex("#FFFFFF")
				swLabel := "切换"
				if isCurrent {
					swBg = p.EmeraldSoft
					swFg = p.Emerald
					swLabel = "当前账号"
				}
				swBtn := ui.Row(c).
					Key("mob-acc-sw-"+acc.ID).
					Grow(1).
					Height(40).
					Radius(10).
					Background(swBg).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(5).
					Cursor(ui.CursorPointer).
					Label("切换 " + acc.Name)
				swBtn.Children(func() {
					if isCurrent {
						mobSVGIcon(c, "check", 14, swFg)
					} else {
						mobSVGIcon(c, "handoff", 14, swFg)
					}
					ui.Text(c, swLabel).FontSize(13).FontWeight(700).TextColor(swFg).SingleLine()
				})
				if swBtn.Clicked() && !isCurrent && !busy {
					m.switchMobileAccount(acc)
				}
			})
		})
}

type mobQuotaTile struct {
	label string
	pct   float64
}

func mobExtractAccountQuotaWindows(q *api.AgyQuota) (fiveH float64, weekly float64, dual bool, extras []mobQuotaTile) {
	if q == nil {
		return 0, 0, false, nil
	}
	found5h := false
	foundWk := false
	for _, grp := range q.Groups {
		for _, b := range grp.Buckets {
			pct := math.Round(b.RemainingFraction * 100)
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			low := strings.ToLower(b.Window + " " + b.Name + " " + b.ID)
			if !found5h && (strings.Contains(low, "5h") || strings.Contains(low, "5 hour") || strings.Contains(low, "5 小时") || strings.Contains(low, "short")) {
				fiveH = pct
				found5h = true
			} else if !foundWk && (strings.Contains(low, "week") || strings.Contains(low, "7d") || strings.Contains(low, "每周") || strings.Contains(low, "周")) {
				weekly = pct
				foundWk = true
			}
			lbl := mobNonEmpty(b.Window, b.Name, grp.Name, b.ID)
			extras = append(extras, mobQuotaTile{label: lbl, pct: pct})
		}
	}
	if found5h || foundWk {
		if !found5h && len(extras) > 0 {
			fiveH = extras[0].pct
		}
		if !foundWk && len(extras) > 1 {
			weekly = extras[1].pct
		}
		return fiveH, weekly, true, extras
	}
	return 0, 0, false, extras
}

func mobQuotaWindowTile(c *ui.Context, p theme.Palette, label string, pct float64) {
	barCol := p.Emerald
	if pct <= 15 {
		barCol = p.Red
	} else if pct <= 35 {
		barCol = p.Amber
	}
	ui.Column(c).
		Grow(1).
		MinWidth(0).
		Padding(9, 10).
		Gap(5).
		Radius(10).
		Background(p.CardActive).
		Border(1, p.Border).
		Children(func() {
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(p.Muted).Grow(1).SingleLine().Ellipsis("…")
				ui.Text(c, fmt.Sprintf("%.0f%%", pct)).Font("monospace").FontSize(13).FontWeight(750).TextColor(barCol).SingleLine()
			})
			ui.Row(c).WidthPercent(100).Height(6).Radius(99).Background(p.WellBg).Clip().Children(func() {
				if pct > 0 {
					ui.Box(c).WidthPercent(float32(pct)).Height(6).Radius(99).Background(barCol)
				}
			})
		})
}

func (m *MobileApp) loadMobileAccountsAsync(fresh bool) {
	m.mu.Lock()
	if m.accountsLoading {
		m.mu.Unlock()
		return
	}
	m.accountsLoading = true
	m.accountsErr = ""
	m.mu.Unlock()
	m.Invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		st, stErr := m.client.GetAgyAccountState(ctx, "local", fresh)
		accs, accErr := m.client.ListAgyAccounts(ctx)
		quotas := make(map[string]*api.AgyQuota, len(accs))
		for _, a := range accs {
			if q, err := m.client.GetAgyQuota(ctx, "local", a.ID, fresh); err == nil {
				cp := q
				quotas[a.ID] = &cp
			}
		}

		var errs []string
		if stErr != nil {
			errs = append(errs, stErr.Error())
		}
		if accErr != nil {
			errs = append(errs, accErr.Error())
		}

		m.mu.Lock()
		m.accountsLoading = false
		m.accountsLoaded = true
		if stErr == nil {
			m.agyState = st
		}
		if accErr == nil {
			m.agyAccounts = accs
		}
		if m.agyQuotas == nil {
			m.agyQuotas = make(map[string]*api.AgyQuota)
		}
		for k, v := range quotas {
			m.agyQuotas[k] = v
		}
		m.accountsErr = strings.Join(errs, "；")
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) refreshSingleAccountQuotaAsync(accountID string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		q, err := m.client.GetAgyQuota(ctx, "local", accountID, true)
		if err != nil {
			m.pushToast("刷新配额失败："+err.Error(), state.ToastError)
			m.Invalidate()
			return
		}
		cp := q
		m.mu.Lock()
		if m.agyQuotas == nil {
			m.agyQuotas = make(map[string]*api.AgyQuota)
		}
		m.agyQuotas[accountID] = &cp
		m.mu.Unlock()
		m.pushToast("已更新最新配额", state.ToastSuccess)
		m.Invalidate()
	}()
}

func (m *MobileApp) switchMobileAccount(acc api.AgyAccount) {
	m.mu.Lock()
	m.accountsSwitching = true
	m.agyState.CurrentAccountID = acc.ID
	for i := range m.agyAccounts {
		m.agyAccounts[i].Current = m.agyAccounts[i].ID == acc.ID
	}
	m.mu.Unlock()

	m.triggerHaptic()
	m.pushToast("正在切换至账号："+mobNonEmpty(acc.Name, acc.ID), state.ToastInfo)
	m.Invalidate()

	if m.client == nil {
		m.mu.Lock()
		m.accountsSwitching = false
		m.mu.Unlock()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := m.client.SwitchAgyAccount(ctx, "local", acc.ID, true)
		m.mu.Lock()
		m.accountsSwitching = false
		m.mu.Unlock()
		if err != nil {
			m.pushToast("切换账号失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已切换账号："+mobNonEmpty(acc.Name, acc.ID), state.ToastSuccess)
		}
		m.Invalidate()
	}()
}

// --- Subpage: Today's Token & Request Analytics ("analytics") ---

func (m *MobileApp) renderMoreAnalyticsPage(c *ui.Context, p theme.Palette) {
	m.mu.RLock()
	loaded := m.usageLoaded
	loading := m.usageLoading
	errMsg := m.usageErr
	usage := m.todayUsage
	m.mu.RUnlock()

	if !loaded && !loading && m.client != nil {
		m.loadMobileUsageAsync()
	}

	ui.Scroll(c).
		Key("mob-analytics-scroll").
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			ui.Column(c).WidthPercent(100).Padding(12, 14, 24, 14).Gap(12).Children(func() {
				if errMsg != "" {
					ui.Row(c).WidthPercent(100).Padding(10, 12).Radius(11).Background(p.RedSoft).Border(1, p.Red).Children(func() {
						ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
					})
				}
				if loading && usage == nil {
					ui.Row(c).WidthPercent(100).Padding(24).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
						theme.LiveSpinner(c, p, 16)
						ui.Text(c, "正在拉取今日用量统计…").FontSize(13).TextColor(p.Muted)
					})
					return
				}

				var summary api.DirectUsageSummary
				var models []api.DirectUsageModelRow
				if usage != nil {
					summary = usage.Summary
					models = usage.Models
				}

				// 2x2 KPI cards
				kpiCard := func(label, value, sub string, accent ui.Color) {
					ui.Column(c).
						Grow(1).
						MinWidth(0).
						Padding(12, 13).
						Gap(4).
						Radius(14).
						Background(p.CardBg).
						Border(1, p.Border).
						Children(func() {
							ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(p.Muted).SingleLine()
							ui.Text(c, value).Font("monospace").FontSize(19).FontWeight(750).TextColor(accent).SingleLine()
							if sub != "" {
								ui.Text(c, sub).Font("monospace").FontSize(10.5).TextColor(p.Subtle).SingleLine()
							}
						})
				}

				ui.Row(c).WidthPercent(100).Gap(10).Children(func() {
					kpiCard("今日 Token", mobFormatBigTokens(summary.TotalTokens), fmt.Sprintf("输入 %s", mobFormatBigTokens(summary.InputTokens)), p.Orange)
					kpiCard("请求次数", fmt.Sprintf("%d", summary.Requests), fmt.Sprintf("活跃会话 %d", summary.ActiveSessions), p.Blue)
				})
				ui.Row(c).WidthPercent(100).Gap(10).Children(func() {
					hitPct := summary.CacheHitRate
					if hitPct > 0 && hitPct <= 1.0 {
						hitPct *= 100
					}
					kpiCard("缓存命中率", fmt.Sprintf("%.1f%%", hitPct), fmt.Sprintf("缓存读 %s", mobFormatBigTokens(summary.CacheReadInputTokens)), p.Emerald)
					kpiCard("估算成本", fmt.Sprintf("$%.2f", summary.EstimatedCostUSD), fmt.Sprintf("推理 %s", mobFormatBigTokens(summary.ReasoningOutputTokens)), p.Violet)
				})

				// Per-model breakdown bars
				mobSectionTitle(c, p, "分模型消耗分布", fmt.Sprintf("%d 个模型", len(models)))
				ui.Column(c).WidthPercent(100).Padding(13, 14).Gap(11).Radius(14).Background(p.CardBg).Border(1, p.Border).Children(func() {
					if len(models) == 0 {
						ui.Text(c, "今日暂无模型调用记录。").FontSize(13).TextColor(p.Muted)
						return
					}
					var maxTok int64 = 1
					for _, row := range models {
						if row.TotalTokens > maxTok {
							maxTok = row.TotalTokens
						}
					}
					paletteCols := []ui.Color{p.Orange, p.Blue, p.Violet, p.Emerald, p.Amber}
					for i, row := range models {
						row := row
						col := paletteCols[i%len(paletteCols)]
						ratio := float64(row.TotalTokens) / float64(maxTok) * 100
						if row.ShareRatio > 0 {
							share := row.ShareRatio
							if share <= 1.0 {
								share *= 100
							}
							ratio = max(share, 4)
						}
						if ratio > 100 {
							ratio = 100
						}
						ui.Column(c).Key("mob-usage-model-"+row.Provider+"-"+row.Model).WidthPercent(100).Gap(4).Children(func() {
							ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, mobShortModelName(row.Model)).FontSize(13).FontWeight(650).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								ui.Text(c, fmt.Sprintf("%s · %d 次", mobFormatBigTokens(row.TotalTokens), row.Requests)).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine()
							})
							ui.Row(c).WidthPercent(100).Height(7).Radius(99).Background(p.WellBg).Clip().Children(func() {
								ui.Box(c).WidthPercent(float32(ratio)).Height(7).Radius(99).Background(col)
							})
						})
					}
				})
			})
		})
}

func (m *MobileApp) loadMobileUsageAsync() {
	m.mu.Lock()
	if m.usageLoading {
		m.mu.Unlock()
		return
	}
	m.usageLoading = true
	m.usageErr = ""
	m.mu.Unlock()
	m.Invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := m.client.GetTodayAnalyticsUsage(ctx)
		m.mu.Lock()
		m.usageLoading = false
		m.usageLoaded = true
		if err != nil {
			m.usageErr = "加载今日统计失败：" + err.Error()
		} else {
			cp := res
			m.todayUsage = &cp
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

// --- Subpage: Meetings & Recording ("meetings") ---

func (m *MobileApp) renderMoreMeetingsPage(c *ui.Context, p theme.Palette) {
	m.mu.RLock()
	loaded := m.meetingsLoaded
	loading := m.meetingsLoading
	meetings := append([]api.MeetingRecord(nil), m.meetings...)
	m.mu.RUnlock()

	if !loaded && !loading && m.client != nil {
		m.loadMobileMeetingsAsync()
	}

	recording := false
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			recording = st.MeetingRecording
		})
	}

	ui.Scroll(c).
		Key("mob-meetings-scroll").
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			ui.Column(c).WidthPercent(100).Padding(12, 14, 24, 14).Gap(12).Children(func() {
				// Native recording status card
				recDot := p.Emerald
				recTitle := "原生会议录音待命"
				recDesc := "支持后台音频保活与实时转写摘要"
				if recording {
					recDot = p.Red
					recTitle = "正在录音中"
					recDesc = "音频流正实时写入服务端会议纪要"
				}
				ui.Row(c).
					Key("mob-meeting-rec-card").
					WidthPercent(100).
					Padding(14, 15).
					Gap(11).
					AlignItems(ui.Center).
					Radius(15).
					Background(p.CardBg).
					Border(1, p.BorderStrong).
					Children(func() {
						ui.Box(c).Size(38, 38).Radius(19).Background(recDot.Alpha(0.14)).Center().Shrink(0).Children(func() {
							mobSVGIcon(c, "mic", 18, recDot)
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								theme.StatusDot(c, recDot, 7)
								ui.Text(c, recTitle).FontSize(14).FontWeight(700).TextColor(p.Ink).SingleLine()
							})
							ui.Text(c, recDesc).FontSize(11.5).TextColor(p.Muted).Wrap()
						})
					})

				mobSectionTitle(c, p, "最近会议记录", fmt.Sprintf("%d 场", len(meetings)))
				if loading && len(meetings) == 0 {
					ui.Row(c).WidthPercent(100).Padding(20).Justify(ui.Center).Gap(8).Children(func() {
						theme.LiveSpinner(c, p, 15)
						ui.Text(c, "正在加载会议列表…").FontSize(13).TextColor(p.Muted)
					})
					return
				}
				if len(meetings) == 0 {
					ui.Column(c).WidthPercent(100).Padding(22, 14).Radius(14).Background(p.CardBg).Border(1, p.Border).AlignItems(ui.Center).Gap(6).Children(func() {
						mobSVGIcon(c, "mic", 22, p.Subtle)
						ui.Text(c, "暂无历史会议记录").FontSize(13.5).FontWeight(650).TextColor(p.Ink)
					})
					return
				}

				for _, mt := range meetings {
					mt := mt
					ui.Column(c).
						Key("mob-mt-"+mt.ID).
						WidthPercent(100).
						Padding(13, 14).
						Gap(6).
						Radius(14).
						Background(p.CardBg).
						Border(1, p.Border).
						Children(func() {
							ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, mobNonEmpty(mt.Title, "未命名会议")).FontSize(14.5).FontWeight(680).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								if mt.DurationSeconds > 0 {
									mobBadge(c, fmt.Sprintf("%d 分钟", max(1, mt.DurationSeconds/60)), p.Muted, p.WellBg)
								}
							})
							if mt.Summary != "" {
								ui.Text(c, mt.Summary).FontSize(12.5).LineHeight(1.48).TextColor(p.Muted).Wrap()
							}
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								if mt.MeetingDate != "" {
									ui.Text(c, mt.MeetingDate).Font("monospace").FontSize(11).TextColor(p.Subtle).SingleLine()
								}
								if len(mt.ActionItems) > 0 {
									mobBadge(c, fmt.Sprintf("%d 项行动项", len(mt.ActionItems)), p.Orange, p.OrangeSoft)
								}
							})
						})
				}
			})
		})
}

func (m *MobileApp) loadMobileMeetingsAsync() {
	m.mu.Lock()
	if m.meetingsLoading {
		m.mu.Unlock()
		return
	}
	m.meetingsLoading = true
	m.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		items, err := m.client.ListMeetings(ctx)
		m.mu.Lock()
		m.meetingsLoading = false
		m.meetingsLoaded = true
		if err == nil {
			m.meetings = items
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

// --- Subpage: Bots & Bot Groups ("bots") ---

func (m *MobileApp) renderMoreBotsPage(c *ui.Context, p theme.Palette) {
	m.mu.RLock()
	loaded := m.collabLoaded
	loading := m.collabLoading
	bots := append([]api.BotSummary(nil), m.bots...)
	groups := append([]api.BotGroup(nil), m.groups...)
	m.mu.RUnlock()

	if !loaded && !loading && m.client != nil {
		m.loadMobileCollabAsync()
	}

	ui.Scroll(c).
		Key("mob-bots-scroll").
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			ui.Column(c).WidthPercent(100).Padding(12, 14, 24, 14).Gap(12).Children(func() {
				if loading && len(bots) == 0 && len(groups) == 0 {
					ui.Row(c).WidthPercent(100).Padding(24).Justify(ui.Center).Gap(8).Children(func() {
						theme.LiveSpinner(c, p, 16)
						ui.Text(c, "正在加载 Bot 与群聊…").FontSize(13).TextColor(p.Muted)
					})
					return
				}

				mobSectionTitle(c, p, "多智能体群聊", fmt.Sprintf("%d 个", len(groups)))
				if len(groups) == 0 {
					ui.Box(c).WidthPercent(100).Padding(14).Radius(13).Background(p.CardBg).Border(1, p.Border).Children(func() {
						ui.Text(c, "暂无已创建的群聊").FontSize(13).TextColor(p.Muted)
					})
				} else {
					for _, grp := range groups {
						grp := grp
						card := ui.Row(c).
							Key("mob-grp-"+grp.ID).
							WidthPercent(100).
							MinHeight(58).
							Padding(12, 14).
							Gap(10).
							AlignItems(ui.Center).
							Radius(14).
							Background(p.CardBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Label(grp.Name)
						if card.Hovered() || card.Pressed() {
							card.Background(p.CardHover)
						}
						card.Children(func() {
							mobSkeuoIcon(c, "groups", "orbit", 26, p.Violet)
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, grp.Name).FontSize(14.5).FontWeight(680).TextColor(p.Ink).SingleLine().Ellipsis("…")
								desc := mobNonEmpty(grp.Description, fmt.Sprintf("%d 位成员协同", len(grp.Members)))
								ui.Text(c, desc).FontSize(12).TextColor(p.Muted).SingleLine().Ellipsis("…")
							})
							mobBadge(c, fmt.Sprintf("%d 人", len(grp.Members)), p.Violet, p.VioletSoft)
							mobSVGIcon(c, "chevron-right", 14, p.Subtle)
						})
						if card.Clicked() {
							m.triggerHaptic()
							m.pushToast("已选择群聊："+grp.Name, state.ToastInfo)
							m.activeTab = TabChat
							m.moreSubPage = ""
							m.Invalidate()
						}
					}
				}

				mobSectionTitle(c, p, "专属 Bot", fmt.Sprintf("%d 个", len(bots)))
				if len(bots) == 0 {
					ui.Box(c).WidthPercent(100).Padding(14).Radius(13).Background(p.CardBg).Border(1, p.Border).Children(func() {
						ui.Text(c, "暂无已配置的 Bot").FontSize(13).TextColor(p.Muted)
					})
				} else {
					for _, bot := range bots {
						bot := bot
						card := ui.Row(c).
							Key("mob-bot-"+bot.ID).
							WidthPercent(100).
							MinHeight(58).
							Padding(12, 14).
							Gap(10).
							AlignItems(ui.Center).
							Radius(14).
							Background(p.CardBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Label(bot.Name)
						if card.Hovered() || card.Pressed() {
							card.Background(p.CardHover)
						}
						card.Children(func() {
							mobSkeuoIcon(c, "bot", "bot", 26, p.Orange)
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, bot.Name).FontSize(14.5).FontWeight(680).TextColor(p.Ink).SingleLine().Ellipsis("…")
								sub := mobNonEmpty(bot.Description, bot.DefaultModel, bot.Workspace)
								ui.Text(c, sub).FontSize(12).TextColor(p.Muted).SingleLine().Ellipsis("…")
							})
							if bot.RunningCount > 0 {
								mobBadge(c, "运行中", p.Blue, p.BlueSoft)
							}
							mobSVGIcon(c, "chevron-right", 14, p.Subtle)
						})
						if card.Clicked() {
							m.triggerHaptic()
							m.moreSubPage = ""
							m.activeTab = TabChat
							m.createNewSession(bot.ID)
							m.pushToast("已打开 Bot："+bot.Name, state.ToastSuccess)
						}
					}
				}
			})
		})
}

func (m *MobileApp) loadMobileCollabAsync() {
	m.mu.Lock()
	if m.collabLoading {
		m.mu.Unlock()
		return
	}
	m.collabLoading = true
	m.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		bots, bErr := m.client.ListBots(ctx)
		groups, gErr := m.client.ListBotGroups(ctx)
		m.mu.Lock()
		m.collabLoading = false
		m.collabLoaded = true
		if bErr == nil {
			m.bots = bots
		}
		if gErr == nil {
			m.groups = groups
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

// --- Shared Workspace Section & Formatting Helpers ---

func mobSectionTitle(c *ui.Context, p theme.Palette, title, right string) {
	ui.Row(c).WidthPercent(100).Padding(4, 2, 0, 2).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(12.5).FontWeight(700).TextColor(p.Muted).Grow(1).SingleLine()
		if right != "" {
			ui.Text(c, right).Font("monospace").FontSize(11).TextColor(p.Subtle).SingleLine()
		}
	})
}

func mobFormatBigTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000.0)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000.0)
	default:
		return fmt.Sprintf("%d", n)
	}
}
