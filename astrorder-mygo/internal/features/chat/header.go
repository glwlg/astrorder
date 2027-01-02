package chat

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderHeader draws the 60px Braun ET66 top chat bar:
// Left: project badge + workspace environment pill (WSL/default) + inline-editable session title.
// Right: Agent brand icon + name, status pill, Export Markdown, Open Workspace, Sidecar toggle.
func (v *View) renderHeader(p theme.Palette, snap viewSnapshot, availW float32) {
	narrow := availW > 0 && availW < 820
	compactAgent := availW > 0 && availW < 720
	veryNarrow := availW > 0 && availW < 560
	ultraNarrow := availW > 0 && availW < 470

	hdrPadX := float32(20)
	hdrGap := float32(10)
	leftGap := float32(8)
	rightGap := float32(7)
	if ultraNarrow {
		hdrPadX = 10
		hdrGap = 4
		leftGap = 4
		rightGap = 4
	} else if narrow {
		hdrPadX = 12
		hdrGap = 6
		leftGap = 5
		rightGap = 5
	}

	hdr := ui.Row().
		Style(style.Height(theme.ChatHeaderHeight), style.Width(style.Percent(
			100)), style.Padding(0, hdrPadX), style.Gap(hdrGap), style.Align(style.Center), style.Background(p.CanvasBg), style.BorderColor(p.Border), style.NoShrink(true), style.Overflow(style.Clip), style.BorderWidth(0, 0, 1, 0))

	hdr.Children(func() {
		// Left cluster: Project + Workspace badge + inline editable title.
		ui.Row().Style(style.Align(style.Center), style.Gap(leftGap), style.Grow(1), style.MinWidth(0)).Children(func() {
			projLabel := projectLabelFor(snap.Session, snap.Project)
			tint := theme.ProjectTintColor(snap.ProjectApp.Color, p.Dark)
			if tint.A == 0 {
				tint = p.Orange
			}

			// Project icon / label badge
			projRow := ui.Row().Style(style.Align(style.Center), style.Gap(5), style.NoShrink(true))
			if veryNarrow {
				projRow.Tooltip(projLabel)
			}
			projRow.Children(func() {
				if bmp := theme.ProjectArtBitmap(snap.ProjectApp.Icon); bmp != nil {
					ui.Image(bmp).Fit(ui.Contain).Style(style.Width(18), style.Height(18), style.Radius(4), style.NoShrink(true))
				} else if snap.ProjectApp.Icon != "" {
					if ic := theme.ProjectIconSVG(snap.ProjectApp.Icon); ic != nil {
						ui.Icon(ic).Style(style.Width(15), style.Height(15), style.TextColor(tint), style.NoShrink(true))
					} else {
						svgIcon("folder", 15, tint)
					}
				} else {
					svgIcon("folder", 15, tint)
				}
				if !veryNarrow {
					ptAttrs := []style.Attr{style.FontSize(13), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true)}
					if narrow {
						ptAttrs = append(ptAttrs, style.MaxWidth(84), style.Ellipsis("…"))
					}
					ui.Text(projLabel).Style(ptAttrs...)
				}
			})

			// Workspace badge (WSL / SSH / default)
			if !veryNarrow {
				envBadge := workspaceEnvBadge(snap.Session, snap.Agent)
				badgePadX := float32(7)
				if narrow {
					badgePadX = 5
				}
				ui.Row().
					Style(style.Padding(2, badgePadX), style.Radius(5), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).
					Children(func() {
						ui.Text(envBadge).
							Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
					})
			}

			ui.Text("/").Style(style.FontSize(13), style.TextColor(p.Subtle), style.NoShrink(true))

			// Session Title (inline editable rename, guaranteed readable width even when Sidecar is open)
			v.renderEditableTitle(p, snap, narrow)
		})

		// Right cluster: Agent brand + name, status pill, Export, Open Workspace, Sidecar toggle.
		ui.Row().Style(style.Align(style.Center), style.Gap(rightGap), style.NoShrink(true)).Children(func() {
			// Agent brand icon + name (adapts cleanly when center column < 720px)
			agentName := agentDisplayName(snap.Session, snap.Agent)
			agentLabel := agentName
			if narrow && !compactAgent {
				agentLabel = agentShortName(snap.Session, snap.Agent)
			}
			agentKind := snap.Agent.Kind
			if agentKind == "" {
				agentKind = snap.Session.AgentID
			}
			agentPillPadX := float32(9)
			if compactAgent {
				agentPillPadX = 6
			} else if narrow {
				agentPillPadX = 7
			}
			agentPill := ui.Row().
				Style(style.Height(28), style.Padding(0, agentPillPadX), style.Gap(5), style.Align(style.Center), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).
				Tooltip(agentName)
			if compactAgent {
				agentPill.Label(agentName)
			}
			agentPill.Children(func() {
				if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
					ui.Image(bmp).Style(style.Width(16), style.Height(16), style.Radius(4), style.NoShrink(true))
				} else {
					svgIcon("bot", 14, p.Muted)
				}
				if !compactAgent {
					ui.Text(agentLabel).
						Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
				}
			})

			// Status pill (就绪 / 运行中 / 待批准 / 异常; compacts to dot-only below 430px)
			v.renderStatusPill(p, snap, narrow, availW > 0 && availW < 430)

			// Clean Skeuo icon-only topbar actions matching real Astrorder ChatPage.tsx 1:1
			// 1. Export Markdown (yields gracefully below 470px so title & core actions never clip)
			if !ultraNarrow {
				exportBtn := slimKeycap(p, false, 28, 6, 0, func() {
					svgIcon("download", 14.5, p.Muted)
				}).Tooltip("导出 Markdown").Label("导出 Markdown")
				exportBtn.OnClick(func() {
					v.exportMarkdown(snap)
				})
			}

			// 2. Open Workspace Directory (yields below 430px so Changes & Sidecar toggle never clip)
			if availW == 0 || availW >= 430 {
				openWSBtn := slimKeycap(p, false, 28, 6, 0, func() {
					if bmp := theme.UIIconBitmap("folder"); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(17), style.Height(17), style.NoShrink(true))
					} else {
						svgIcon("folder-open", 14, p.Muted)
					}
				}).Tooltip("打开工作区目录").Label("打开工作区")
				openWSBtn.OnClick(func() {
					v.openWorkspaceFolder(snap)
				})
			}

			// 2b. Code Checkpoints Panel toggle (CHAT-P1-19; yields below 720px so narrow split title stays crisp)
			if !compactAgent && snap.HasSession && snap.CodeCheckpointsEnabled && strings.TrimSpace(snap.Session.Workspace) != "" {
				cpItems, _, _ := v.sessionCheckpointsFor(snap.SessionKey)
				cpIconCol := p.Muted
				if v.cpPanelOpen {
					cpIconCol = p.Orange
				}
				cpTip := "按轮次代码检查点与安全回滚"
				if len(cpItems) > 0 {
					cpTip = "代码检查点（" + strconv.Itoa(len(cpItems)) + "）"
				}
				cpBtn := slimKeycap(p, v.cpPanelOpen, 28, 6, 4, func() {
					svgIcon("clock", 14.5, cpIconCol)
					if len(cpItems) > 0 {
						badgeText := strconv.Itoa(len(cpItems))
						if len(cpItems) > 99 {
							badgeText = "99+"
						}
						ui.Box().
							Style(style.Padding(1, 5), style.Radius(99), style.Background(p.OrangeSoft), style.NoShrink(true)).
							Children(func() {
								ui.Text(badgeText).
									Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true))
							})
					}
				}).Tooltip(cpTip).Label("代码检查点")
				cpBtn.OnClick(func() {
					v.toggleCheckpointsPanel(snap)
				})
			}

			// 2c. In-session Transcript Search (Ctrl+F, CHAT-P1-18; yields below 720px, Ctrl+F always works)
			if !compactAgent && snap.HasSession {
				findCol := p.Muted
				if v.findOpen {
					findCol = p.Orange
				}
				findBtn := slimKeycap(p, v.findOpen, 28, 6, 0, func() {
					svgIcon("search", 14, findCol)
				}).Tooltip("搜索当前会话内容 (Ctrl+F)").Label("搜索会话内容")
				findBtn.OnClick(func() {
					if v.findOpen {
						v.closeTranscriptFind()
					} else {
						v.openTranscriptFind()
					}
				})
			}

			// 2d. Session Details Inspector Drawer (CHAT-P1-20; yields below 720px)
			if !compactAgent && snap.HasSession {
				detCol := p.Muted
				if v.detailsDrawerOpen {
					detCol = p.Blue
				}
				detBtn := slimKeycap(p, v.detailsDrawerOpen, 28, 6, 0, func() {
					svgIcon("info", 14.5, detCol)
				}).Tooltip("会话详情 (Inspector)").Label("会话详情")
				detBtn.OnClick(func() {
					v.toggleDetailsDrawer()
				})
			}

			// 3. Swarm / 子代理 · 定时任务 · 产物 floating panel toggle (1:1 with ChatPage.tsx:706-742)
			chgStatus := v.changesHeaderStatus(snap)
			chgIconCol := p.Muted
			if v.changesPanelOpen || chgStatus.SwarmActive {
				chgIconCol = p.Orange
			} else if chgStatus.EnabledSchedules > 0 {
				chgIconCol = p.Blue
			}
			chgBtn := slimKeycap(p, v.changesPanelOpen, 28, 6, 4, func() {
				svgIcon("layout-dashboard", 15, chgIconCol)
				if chgStatus.SwarmActive || chgStatus.EnabledSchedules > 0 {
					dotCol := p.Blue
					if chgStatus.SwarmActive {
						dotCol = p.Orange
					}
					theme.StatusDot(dotCol, 6)
				}
				if chgStatus.TotalBadgeCount > 0 {
					badgeText := strconv.Itoa(chgStatus.TotalBadgeCount)
					if chgStatus.TotalBadgeCount > 99 {
						badgeText = "99+"
					}
					badgeBg := p.BlueSoft
					badgeFg := p.Blue
					if chgStatus.SwarmActive {
						badgeBg = p.OrangeSoft
						badgeFg = p.Orange
					}
					ui.Box().
						Style(style.Padding(1, 5), style.Radius(99), style.Background(badgeBg), style.NoShrink(true)).
						Children(func() {
							ui.Text(badgeText).
								Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(badgeFg), style.SingleLine(true))
						})
				}
			}).Tooltip(chgStatus.Tooltip).Label("子代理、定时与产物")
			chgBtn.OnClick(func() {
				v.toggleChangesPanel(snap)
			})

			// 4. AI 网页台 quick toggle (sparkle icon matching ChatPage.tsx; yields below 470px)
			if !ultraNarrow && snap.WebAIEnabled {
				webAIBtn := slimKeycap(p, snap.SidecarOpen && snap.SidecarTab == state.SidecarWebAI, 28, 6, 0, func() {
					if bmp := theme.UIIconBitmap("sparkle"); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(17), style.Height(17), style.NoShrink(true))
					} else {
						svgIcon("sparkles", 14, p.Orange)
					}
				}).Tooltip("AI 网页台（ChatGPT · Gemini · Grok · NotebookLM）").Label("打开 AI 网页台")
				webAIBtn.OnClick(func() {
					if snap.SidecarOpen && snap.SidecarTab == state.SidecarWebAI {
						v.store.ToggleSidecar()
					} else {
						v.openWebAI("", nil, "")
					}
				})
			}

			// 5. Sidecar Workspace Panel toggle (matching Screenshot 2 red arrow!)
			sidecarIcon := "panel-right"
			sidecarSkeuo := "sidebar-expand"
			sidecarTextCol := p.Ink
			if snap.SidecarOpen {
				sidecarIcon = "panel-right-close"
				sidecarSkeuo = "sidebar-collapse"
				sidecarTextCol = p.Orange
			}
			sidecarBtn := slimKeycap(p, snap.SidecarOpen, 28, 6, 4, func() {
				if bmp := theme.UIIconBitmap(sidecarSkeuo); bmp != nil {
					ui.Image(bmp).Fit(ui.Contain).Style(style.Width(17), style.Height(17), style.NoShrink(true))
				} else {
					svgIcon(sidecarIcon, 14, sidecarTextCol)
				}
			}).Label("工作台").Tooltip("展开 / 收起工作台侧边栏 (Ctrl+\\)")
			sidecarBtn.OnClick(func() {
				v.store.ToggleSidecar()
			})
		})
	})
}

func (v *View) renderEditableTitle(p theme.Palette, snap viewSnapshot, narrow bool) {
	title := strings.TrimSpace(snap.Session.Title)
	if title == "" {
		if snap.HasSession {
			title = "未命名会话"
		} else {
			title = "选择或开始对话"
		}
	}

	if snap.HasSession && v.renamingSessionKey == snap.SessionKey {
		inW := float32(260)
		if narrow {
			inW = 160
		}
		in := ui.TextInput(v.renameDraftSig).
			OnSubmit(func() {
				v.commitRename(snap, v.renameDraftSig.Peek())
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape {
					v.renamingSessionKey = ""
					v.localRev.Bump()
					return true
				}
				if k.Key == ui.KeyEnter {
					v.commitRename(snap, k.Text())
					return true
				}
				return false
			})
		v.renameInputEl = in
		in.Style(style.Width(inW), style.Height(30), style.FontSize(13.5), style.FontWeight(600)).
			AutoFocus()

		saveBtn := theme.Keycap(p, true, 26, func() {
			svgIcon("check", 13, p.Emerald)
		}).Label("保存标题")
		saveBtn.OnClick(func() {
			v.commitRename(snap, v.renameDraftSig.Peek())
		})

		cancelBtn := theme.Keycap(p, false, 26, func() {
			svgIcon("x", 13, p.Muted)
		}).Label("取消重命名")
		cancelBtn.OnClick(func() {
			v.renamingSessionKey = ""
			v.localRev.Bump()
		})
		return
	}

	titleSize := float32(14)
	if narrow {
		titleSize = 13.5
	}
	titleMinW := float32(96)
	if narrow {
		titleMinW = 48
	}
	titleAttrs := []style.Attr{
		style.Align(style.Center),
		style.Gap(5),
		style.Padding(3, 5),
		style.Radius(6),
		style.MinWidth(titleMinW),
		style.Grow(1),
		style.Shrink(1),
		style.Cursor(style.CursorPointer),
	}
	if snap.HasSession {
		titleAttrs = append(titleAttrs, style.Hover(style.Background(p.CardHover)))
	}
	titleRow := ui.Row().Style(titleAttrs...)
	titleRow.Children(func() {
		ui.Text(title).
			Style(style.FontSize(titleSize), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		if snap.HasSession {
			svgIcon("edit", 13, p.Subtle)
		}
	})
	if snap.HasSession {
		titleRow.OnClick(func() {
			v.renamingSessionKey = snap.SessionKey
			v.renameDraftSig.Set(snap.Session.Title)
			v.localRev.Bump()
		})
	}
}

func (v *View) commitRename(snap viewSnapshot, next string) {
	trimmed := strings.TrimSpace(next)
	v.renamingSessionKey = ""
	if trimmed == "" || trimmed == snap.Session.Title || !snap.HasSession {
		v.localRev.Bump()
		return
	}
	key := snap.SessionKey
	prevTitle := snap.Session.Title
	v.store.Update(func(st *state.State) {
		if s, ok := st.Sessions[key]; ok {
			s.Title = trimmed
			st.Sessions[key] = s
		}
	})
	v.localRev.Bump()

	if v.client == nil {
		v.store.PushToast("已重命名会话", state.ToastSuccess, 2500*time.Millisecond)
		return
	}

	go func(sessKey, sid, aid, nextTitle, oldTitle string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := v.client.RenameSession(ctx, sid, aid, nextTitle); err != nil {
			// Roll back optimistic title if still holding the failed rename value (CHAT-P1-10).
			v.store.Update(func(st *state.State) {
				if s, ok := st.Sessions[sessKey]; ok && s.Title == nextTitle {
					s.Title = oldTitle
					st.Sessions[sessKey] = s
				}
			})
			v.store.PushToast("重命名同步失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.localRev.Notify()
			return
		}
		v.store.PushToast("已重命名会话", state.ToastSuccess, 2500*time.Millisecond)
		v.localRev.Notify()
	}(key, snap.Session.ID, snap.Session.AgentID, trimmed, prevTitle)
}

func (v *View) renderStatusPill(p theme.Palette, snap viewSnapshot, narrow, dotOnly bool) {
	status := snap.Session.Status
	if status == "" {
		status = "idle"
	}

	var label string
	var bg, fg style.Color
	switch status {
	case "running":
		label = "运行中"
		bg = p.BlueSoft
		fg = p.Blue
	case "waiting_approval":
		label = "待批准"
		bg = p.AmberSoft
		fg = p.Amber
	case "error":
		label = "异常"
		bg = p.RedSoft
		fg = p.Red
	default:
		label = "就绪"
		bg = p.EmeraldSoft
		fg = p.Emerald
	}

	padX := float32(9)
	if dotOnly {
		padX = 6
	} else if narrow {
		padX = 7
	}
	pill := ui.Row().
		Style(style.Height(26), style.Padding(0, padX), style.Gap(5), style.Align(style.Center), style.Radius(99), style.Background(bg), style.NoShrink(true)).Tooltip("状态：" + label)

	pill.Children(func() {
		if status == "running" {
			theme.LiveSpinner(p, 12)
		} else {
			theme.StatusDot(fg, 6)
		}
		if !dotOnly {
			ui.Text(label).
				Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
		}
	})
}
