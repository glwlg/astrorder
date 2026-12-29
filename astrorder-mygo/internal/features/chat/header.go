package chat

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderHeader draws the 60px Braun ET66 top chat bar:
// Left: project badge + workspace environment pill (WSL/default) + inline-editable session title.
// Right: Agent brand icon + name, status pill, Export Markdown, Open Workspace, Sidecar toggle.
func (v *View) renderHeader(c *ui.Context, p theme.Palette, snap viewSnapshot, availW float32) {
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

	hdr := ui.Row(c).
		Height(theme.ChatHeaderHeight).
		WidthPercent(100).
		Padding(0, hdrPadX).
		Gap(hdrGap).
		AlignItems(ui.Center).
		Background(p.CanvasBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0).
		Clip()

	hdr.Children(func() {
		// Left cluster: Project + Workspace badge + inline editable title.
		ui.Row(c).AlignItems(ui.Center).Gap(leftGap).Grow(1).MinWidth(0).Children(func() {
			projLabel := projectLabelFor(snap.Session, snap.Project)
			tint := theme.ProjectTintColor(snap.ProjectApp.Color, p.Dark)
			if tint.A == 0 {
				tint = p.Orange
			}

			// Project icon / label badge
			projRow := ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(0)
			if veryNarrow {
				projRow.Tooltip(projLabel)
			}
			projRow.Children(func() {
				if bmp := theme.ProjectArtBitmap(snap.ProjectApp.Icon); bmp != nil {
					ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Radius(4).Shrink(0)
				} else if snap.ProjectApp.Icon != "" {
					if ic := theme.ProjectIconSVG(snap.ProjectApp.Icon); ic != nil {
						ui.Icon(c, ic).Size(15, 15).TextColor(tint).Shrink(0)
					} else {
						svgIcon(c, "folder", 15, tint)
					}
				} else {
					svgIcon(c, "folder", 15, tint)
				}
				if !veryNarrow {
					pt := ui.Text(c, projLabel).
						FontSize(13).
						FontWeight(600).
						TextColor(p.Muted).
						SingleLine()
					if narrow {
						pt.MaxWidth(84).Ellipsis("…")
					}
				}
			})

			// Workspace badge (WSL / SSH / default)
			if !veryNarrow {
				envBadge := workspaceEnvBadge(snap.Session, snap.Agent)
				badgePadX := float32(7)
				if narrow {
					badgePadX = 5
				}
				ui.Row(c).
					Padding(2, badgePadX).
					Radius(5).
					Background(p.WellBg).
					Border(1, p.Border).
					Shrink(0).
					Children(func() {
						ui.Text(c, envBadge).
							Font("monospace").
							FontSize(10.5).
							FontWeight(600).
							TextColor(p.Muted).
							SingleLine()
					})
			}

			ui.Text(c, "/").FontSize(13).TextColor(p.Subtle).Shrink(0)

			// Session Title (inline editable rename, guaranteed readable width even when Sidecar is open)
			v.renderEditableTitle(c, p, snap, narrow)
		})

		// Right cluster: Agent brand + name, status pill, Export, Open Workspace, Sidecar toggle.
		ui.Row(c).AlignItems(ui.Center).Gap(rightGap).Shrink(0).Children(func() {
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
			agentPill := ui.Row(c).
				Height(28).
				Padding(0, agentPillPadX).
				Gap(5).
				AlignItems(ui.Center).
				Radius(8).
				Background(p.CardBg).
				Border(1, p.Border).
				Shrink(0).
				Tooltip(agentName)
			if compactAgent {
				agentPill.Label(agentName)
			}
			agentPill.Children(func() {
				if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
					ui.Image(c, bmp).Size(16, 16).Radius(4).Shrink(0)
				} else {
					svgIcon(c, "bot", 14, p.Muted)
				}
				if !compactAgent {
					ui.Text(c, agentLabel).
						FontSize(12).
						FontWeight(600).
						TextColor(p.Ink).
						SingleLine()
				}
			})

			// Status pill (就绪 / 运行中 / 待批准 / 异常; compacts to dot-only below 430px)
			v.renderStatusPill(c, p, snap, narrow, availW > 0 && availW < 430)

			// Clean Skeuo icon-only topbar actions matching real Astrorder ChatPage.tsx 1:1
			// 1. Export Markdown (yields gracefully below 470px so title & core actions never clip)
			if !ultraNarrow {
				exportBtn := slimKeycap(c, p, false, 28, 6, 0, func() {
					svgIcon(c, "download", 14.5, p.Muted)
				}).Tooltip("导出 Markdown").Label("导出 Markdown")
				if exportBtn.Clicked() {
					v.exportMarkdown(snap)
				}
			}

			// 2. Open Workspace Directory (yields below 430px so Changes & Sidecar toggle never clip)
			if availW == 0 || availW >= 430 {
				openWSBtn := slimKeycap(c, p, false, 28, 6, 0, func() {
					if bmp := theme.UIIconBitmap("folder"); bmp != nil {
						ui.Image(c, bmp).Size(17, 17).Fit(ui.Contain).Shrink(0)
					} else {
						svgIcon(c, "folder-open", 14, p.Muted)
					}
				}).Tooltip("打开工作区目录").Label("打开工作区")
				if openWSBtn.Clicked() {
					v.openWorkspaceFolder(snap)
				}
			}

			// 3. Swarm / 子代理 · 定时任务 · 产物 floating panel toggle (1:1 with ChatPage.tsx:706-742)
			chgStatus := v.changesHeaderStatus(snap)
			chgIconCol := p.Muted
			if v.changesPanelOpen || chgStatus.SwarmActive {
				chgIconCol = p.Orange
			} else if chgStatus.EnabledSchedules > 0 {
				chgIconCol = p.Blue
			}
			chgBtn := slimKeycap(c, p, v.changesPanelOpen, 28, 6, 4, func() {
				svgIcon(c, "layout-dashboard", 15, chgIconCol)
				if chgStatus.SwarmActive || chgStatus.EnabledSchedules > 0 {
					dotCol := p.Blue
					if chgStatus.SwarmActive {
						dotCol = p.Orange
					}
					theme.StatusDot(c, dotCol, 6)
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
					ui.Box(c).
						Padding(1, 5).
						Radius(99).
						Background(badgeBg).
						Shrink(0).
						Children(func() {
							ui.Text(c, badgeText).
								Font("monospace").
								FontSize(10).
								FontWeight(700).
								TextColor(badgeFg).
								SingleLine()
						})
				}
			}).Tooltip(chgStatus.Tooltip).Label("子代理、定时与产物")
			if chgBtn.Clicked() {
				v.toggleChangesPanel(snap)
			}

			// 4. AI 网页台 quick toggle (sparkle icon matching ChatPage.tsx; yields below 470px)
			if !ultraNarrow {
				webAIBtn := slimKeycap(c, p, snap.SidecarOpen && snap.SidecarTab == state.SidecarPreview, 28, 6, 0, func() {
					if bmp := theme.UIIconBitmap("sparkle"); bmp != nil {
						ui.Image(c, bmp).Size(17, 17).Fit(ui.Contain).Shrink(0)
					} else {
						svgIcon(c, "sparkles", 14, p.Orange)
					}
				}).Tooltip("AI 网页台（ChatGPT · Gemini · Grok · NotebookLM）").Label("打开 AI 网页台")
				if webAIBtn.Clicked() {
					if snap.SidecarOpen && snap.SidecarTab == state.SidecarPreview {
						v.store.ToggleSidecar()
					} else {
						v.openSidecar(state.SidecarPreview)
					}
				}
			}

			// 4. Sidecar Workspace Panel toggle (matching Screenshot 2 red arrow!)
			sidecarIcon := "panel-right"
			sidecarSkeuo := "sidebar-expand"
			sidecarTextCol := p.Ink
			if snap.SidecarOpen {
				sidecarIcon = "panel-right-close"
				sidecarSkeuo = "sidebar-collapse"
				sidecarTextCol = p.Orange
			}
			sidecarBtn := slimKeycap(c, p, snap.SidecarOpen, 28, 6, 4, func() {
				if bmp := theme.UIIconBitmap(sidecarSkeuo); bmp != nil {
					ui.Image(c, bmp).Size(17, 17).Fit(ui.Contain).Shrink(0)
				} else {
					svgIcon(c, sidecarIcon, 14, sidecarTextCol)
				}
			}).Label("工作台").Tooltip("展开 / 收起工作台侧边栏 (Ctrl+\\)")
			if sidecarBtn.Clicked() {
				v.store.ToggleSidecar()
			}
		})
	})
}

func (v *View) renderEditableTitle(c *ui.Context, p theme.Palette, snap viewSnapshot, narrow bool) {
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
		in := ui.TextInput(c, &v.renameDraft).
			Bind(&v.renameInputHandle).
			Width(inW).
			Height(30).
			FontSize(13.5).
			FontWeight(600).
			AutoFocus()

		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEscape {
				v.renamingSessionKey = ""
				v.invalidate()
				return true
			}
			if k.Key == ui.KeyEnter {
				v.commitRename(snap, k.Text())
				return true
			}
			return false
		})

		saveBtn := theme.Keycap(c, p, true, 26, func() {
			svgIcon(c, "check", 13, p.Emerald)
		}).Label("保存标题")
		if saveBtn.Clicked() || in.Submitted() {
			v.commitRename(snap, v.renameDraft)
		}

		cancelBtn := theme.Keycap(c, p, false, 26, func() {
			svgIcon(c, "x", 13, p.Muted)
		}).Label("取消重命名")
		if cancelBtn.Clicked() {
			v.renamingSessionKey = ""
		}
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
	titleRow := ui.Row(c).
		AlignItems(ui.Center).
		Gap(5).
		Padding(3, 5).
		Radius(6).
		MinWidth(titleMinW).
		Grow(1).
		Shrink(1).
		Cursor(ui.CursorPointer)
	if titleRow.Hovered() && snap.HasSession {
		titleRow.Background(p.CardHover)
	}
	titleRow.Children(func() {
		ui.Text(c, title).
			FontSize(titleSize).
			FontWeight(650).
			TextColor(p.Ink).
			SingleLine().
			Ellipsis("…").
			MinWidth(0).
			Shrink(1)
		if snap.HasSession {
			svgIcon(c, "edit", 13, p.Subtle)
		}
	})
	if snap.HasSession && titleRow.Clicked() {
		v.renamingSessionKey = snap.SessionKey
		v.renameDraft = snap.Session.Title
		v.renameInputHandle.SelectAll(c)
	}
}

func (v *View) commitRename(snap viewSnapshot, next string) {
	trimmed := strings.TrimSpace(next)
	v.renamingSessionKey = ""
	if trimmed == "" || trimmed == snap.Session.Title || !snap.HasSession {
		v.invalidate()
		return
	}
	key := snap.SessionKey
	v.store.Update(func(st *state.State) {
		if s, ok := st.Sessions[key]; ok {
			s.Title = trimmed
			st.Sessions[key] = s
		}
	})
	v.store.PushToast("已重命名会话", state.ToastSuccess, 2500*time.Millisecond)
	v.invalidate()

	if v.client != nil {
		go func(sid, aid, t string) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := v.client.RenameSession(ctx, sid, aid, t); err != nil {
				v.store.PushToast("重命名同步失败："+err.Error(), state.ToastWarning, 3*time.Second)
				v.invalidate()
			}
		}(snap.Session.ID, snap.Session.AgentID, trimmed)
	}
}

func (v *View) renderStatusPill(c *ui.Context, p theme.Palette, snap viewSnapshot, narrow, dotOnly bool) {
	status := snap.Session.Status
	if status == "" {
		status = "idle"
	}

	var label string
	var bg, fg ui.Color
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
	pill := ui.Row(c).
		Height(26).
		Padding(0, padX).
		Gap(5).
		AlignItems(ui.Center).
		Radius(99).
		Background(bg).
		Tooltip("状态：" + label).
		Shrink(0)
	pill.Children(func() {
		if status == "running" {
			theme.LiveSpinner(c, p, 12)
		} else {
			theme.StatusDot(c, fg, 6)
		}
		if !dotOnly {
			ui.Text(c, label).
				FontSize(11.5).
				FontWeight(650).
				TextColor(fg).
				SingleLine()
		}
	})
}
