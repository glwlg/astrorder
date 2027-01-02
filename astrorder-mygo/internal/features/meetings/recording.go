package meetings

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderEditorialTopBar renders the single calm 48px editorial header matching original MeetingsPage.tsx:683-809.
func (p *Page) renderEditorialTopBar(pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord, compact bool) {
	rec := snap.Recording
	active := isRecordingState(rec.State)
	paused := strings.EqualFold(rec.State, "paused")
	stopping := strings.EqualFold(rec.State, "stopping")

	ui.Row().Key("meetings-editorial-topbar").
		Style(style.Width(style.Fill), style.Height(48), style.Padding(0, 14), style.Gap(8), style.Align(style.Center), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Left Group: History Rail Toggle + Hairline + Engine/Live Status Pill
			histBg := style.Transparent
			histFg := pal.Muted
			histBorder := style.Transparent
			histWeight := style.Regular
			if !p.sidebarCollapsed {
				histBg = pal.CardBg
				histFg = pal.Ink
				histBorder = pal.Border
				histWeight = style.Bold
			}
			histBtn := ui.Row().Key("meetings-toggle-history").
				Style(
					style.Height(28), style.Padding(0, 9), style.Gap(5), style.Align(style.Center),
					style.Radius(7), style.Background(histBg), style.BorderWidth(1), style.BorderColor(histBorder),
					style.Hover(style.Background(pal.CardHover)),
					style.Cursor(style.CursorPointer), style.NoShrink(true),
				).
				Label(fmt.Sprintf("历史 (%d)", len(snap.Meetings))).
				Tooltip("展开或收起历史会议侧栏")
			histBtn.Children(func() {
				if svg := theme.Icon("clock"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(histFg))
				}
				ui.Textf("历史 (%d)", len(snap.Meetings)).Style(style.FontSize(12), style.FontWeight(histWeight), style.TextColor(histFg), style.NoWrap(true))
			})
			histBtn.OnClick(func() {
				p.sidebarCollapsed = !p.sidebarCollapsed
				p.bump()
			})

			ui.Box().Style(style.Width(1), style.Height(14), style.Background(pal.Border), style.NoShrink(true))

			// Engine Readiness or Live Recording Status Indicator
			if active {
				dotCol := pal.Red
				liveLbl := "正在录制"
				if paused {
					dotCol = pal.Amber
					liveLbl = "已暂停"
				} else if stopping {
					dotCol = pal.Amber
					liveLbl = "整理中…"
				}
				ui.Row().Key("meetings-topbar-live-pill").
					Style(style.Height(26), style.Padding(0, 9), style.Gap(6), style.Align(style.Center), style.Radius(99), style.Background(pal.RedSoft), style.NoShrink(true)).
					Children(func() {
						theme.StatusDot(dotCol, 6.5)
						ui.Text(liveLbl).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(dotCol), style.NoWrap(true))
						ui.Text(func() string {
							p.recLevelLocalRev().Track()
							_, elapsed, _ := p.recordingTelemetrySnapshot()
							return formatClock(elapsed)
						}).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.NoWrap(true))
					})
			} else if !compact {
				asrState := strings.ToLower(strings.TrimSpace(snap.LocalVoicePlugin.State))
				vpReady := strings.EqualFold(strings.TrimSpace(snap.VoiceprintPlugin.State), "ready")
				asrDot := pal.Subtle
				asrText := "本地识别未启"
				if asrState == "ready" || asrState == "running" {
					asrDot = pal.Emerald
					if vpReady {
						asrText = "离线转写 · 声纹就绪"
					} else {
						asrText = "离线转写就绪"
					}
				} else if asrState == "installing" || asrState == "starting" {
					asrDot = pal.Amber
					asrText = "语音引擎加载中…"
				} else if asrState == "error" {
					asrDot = pal.Red
					asrText = "识别引擎异常"
				}
				asrPill := ui.Row().Key("meetings-asr-status-pill").
					Style(
						style.Height(26), style.Padding(0, 8), style.Gap(5), style.Align(style.Center),
						style.Radius(99), style.Background(style.Transparent),
						style.Hover(style.Background(pal.CardHover)),
						style.Cursor(style.CursorPointer), style.NoShrink(true),
					).
					Label(asrText).
					Tooltip("查看或配置本地语音转写、声纹识别与总结模型")
				asrPill.Children(func() {
					theme.StatusDot(asrDot, 6)
					ui.Text(asrText).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.NoWrap(true))
				})
				asrPill.OnClick(func() {
					p.OpenModelConfigModal()
				})
			}

			ui.Spacer()

			// Right Group: Model Pill · Companion · Import Audio · Auto-Save · Export · + 新建
			if !compact {
				modelName := strings.TrimSpace(snap.Settings.EffectiveModel)
				if modelName == "" {
					modelName = strings.TrimSpace(snap.Settings.Model)
				}
				if modelName == "" {
					modelName = "默认模型"
				}
				cadence := "手动"
				if snap.Settings.AutoSummarize {
					iv := snap.Settings.AutoSummarizeIntervalSec
					if iv <= 0 {
						iv = 30
					}
					cadence = fmt.Sprintf("每%ds", iv)
				}
				modelPill := ui.Row().Key("meetings-toolbar-model-pill").
					Style(
						style.Height(28), style.Padding(0, 9), style.Gap(5), style.Align(style.Center),
						style.Radius(7), style.Background(style.Transparent),
						style.Hover(style.Background(pal.CardHover)),
						style.Cursor(style.CursorPointer), style.NoShrink(true),
					).
					Label("总结模型设置").
					Tooltip("配置会议总结模型、自动提炼频率与本地语音引擎")
				modelPill.Children(func() {
					if svg := theme.Icon("sparkle"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(12), style.TextColor(pal.Violet))
					}
					ui.Text(modelName).Style(style.FontSize(11.5), style.TextColor(pal.Ink), style.NoWrap(true))
					ui.Text("· "+cadence).Style(style.FontSize(11), style.TextColor(pal.Muted), style.NoWrap(true))
				})
				modelPill.OnClick(func() {
					p.OpenModelConfigModal()
				})
			}

			// Remote Audio Companion (always reachable in 1 click, clean quiet styling)
			onlineCnt := len(snap.Companions)
			compBtn := ui.Row().Key("meetings-toolbar-companion-btn").
				Style(
					style.Height(28), style.Padding(0, 8), style.Gap(5), style.Align(style.Center),
					style.Radius(7), style.Background(style.Transparent),
					style.Hover(style.Background(pal.CardHover)),
					style.Cursor(style.CursorPointer), style.NoShrink(true),
				).
				Label("远程音频伴侣").
				Tooltip("连接公司笔记本等远程音频伴侣，在 RDP 内遥控原生双轨录音")
			compBtn.Children(func() {
				icCol := pal.Muted
				if onlineCnt > 0 {
					icCol = pal.Emerald
				}
				if svg := theme.Icon("wifi"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(icCol))
				}
				ui.Text("远程音频伴侣").Style(style.FontSize(11.5), style.TextColor(pal.Ink), style.NoWrap(true))
				if onlineCnt > 0 {
					badgePill(pal, fmt.Sprintf("%d", onlineCnt), pal.EmeraldSoft, pal.Emerald)
				}
			})
			compBtn.OnClick(func() {
				p.OpenCompanionModal()
			})

			// Import Local Audio
			importLabel := "导入音频"
			if snap.TranscribingFile {
				importLabel = "转写中…"
			}
			importDisabled := snap.TranscribingFile || active
			importAttrs := []style.Attr{
				style.Height(28), style.Padding(0, 8), style.Gap(5), style.Align(style.Center),
				style.Radius(7), style.Background(style.Transparent), style.NoShrink(true),
			}
			if importDisabled {
				importAttrs = append(importAttrs, style.Cursor(style.CursorDefault))
			} else {
				importAttrs = append(importAttrs, style.Cursor(style.CursorPointer), style.Hover(style.Background(pal.CardHover)))
			}
			importBtn := ui.Row().Key("meetings-toolbar-import-audio").
				Style(importAttrs...).
				Disabled(importDisabled).
				Label(importLabel).
				Tooltip("导入本地 WAV / MP3 / M4A 录音文件自动切句、声纹分离并总结纪要")
			importBtn.Children(func() {
				icCol := pal.Muted
				txtCol := pal.Ink
				if importDisabled {
					icCol = pal.Subtle
					txtCol = pal.Subtle
				}
				if svg := theme.Icon("upload"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(icCol))
				}
				ui.Text(importLabel).Style(style.FontSize(11.5), style.TextColor(txtCol), style.NoWrap(true))
			})
			importBtn.OnClick(func() {
				if !importDisabled {
					p.importAudioFileAsync(nil)
				}
			})

			// When a meeting is open: quiet auto-save state + compact export scope/button
			if selected != nil {
				selCopy := *selected
				if !compact {
					ui.Box().Style(style.Width(1), style.Height(14), style.Background(pal.Border), style.NoShrink(true))
				}
				ui.Dynamic(func() {
					p.autoSaveLocalRev().Track()
					curSnap := p.snapshot()
					curSel := selCopy
					if latest := p.findMeeting(curSnap.Meetings, selCopy.ID); latest != nil {
						curSel = *latest
					}
					switch {
					case curSnap.SavingMeeting || curSnap.AutoSaveStatus == "saving":
						ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							theme.LiveSpinner(pal, 10)
							ui.Text("保存中…").Style(style.FontSize(11), style.TextColor(pal.Muted), style.NoWrap(true))
						})
					case curSnap.AutoSaveStatus == "error":
						retryBtn := smallGhostButton(pal, "meetings-autosave-retry", "refresh", "保存失败 · 重试").Style(style.Height(24), style.Padding(0, 7))
						retryBtn.OnClick(func() {
							p.editDirty = false
							p.autoSaveLocalRev().Bump()
							p.saveCurrentMeetingOptsAsync(curSel, false)
						})
					case p.editDirty:
						saveNow := ui.Row().Key("topbar-save-now").
							Style(
								style.Height(24), style.Padding(0, 7), style.Gap(4), style.Align(style.Center),
								style.Radius(6), style.Hover(style.Background(pal.CardHover)),
								style.Cursor(style.CursorPointer), style.NoShrink(true),
							).
							Label("保存纪要")
						saveNow.Children(func() {
							theme.StatusDot(pal.Amber, 5.5)
							ui.Text("待保存").Style(style.FontSize(11), style.TextColor(pal.Amber), style.NoWrap(true))
						})
						saveNow.OnClick(func() {
							p.editDirty = false
							p.autoSaveLocalRev().Bump()
							p.saveCurrentMeetingOptsAsync(curSel, false)
						})
					case curSnap.AutoSaveStatus == "saved" || curSnap.LastSavedAt != "":
						ui.Row().Key("topbar-autosaved").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							if svg := theme.Icon("check"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(11), style.TextColor(pal.Emerald))
							}
							ui.Text("已自动保存").Style(style.FontSize(11), style.TextColor(pal.Subtle), style.NoWrap(true))
						})
					}
				})

				if !compact {
					// Compact export scope toggle pill + Export button (1:1 MeetingsPage.tsx:764-797)
					ui.Row().Key("topbar-export-group").
						Style(style.Height(28), style.Padding(2), style.Gap(1), style.Align(style.Center), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).
						Children(func() {
							for _, sc := range []struct{ id, label string }{
								{ExportScopeMinutes, "纪要"},
								{ExportScopeTranscript, "转写稿"},
								{ExportScopeCombined, "完整版"},
							} {
								sc := sc
								act := p.exportScope == sc.id
								bg := style.Transparent
								fg := pal.Muted
								weight := style.Regular
								if act {
									bg = pal.CardBg
									fg = pal.Ink
									weight = style.Bold
								}
								sBtn := ui.Row().Key("topbar-export-scope-"+sc.id).
									Style(style.Height(22), style.Padding(0, 6), style.Align(style.Center), style.Radius(5), style.Background(bg), style.Cursor(style.CursorPointer), style.NoShrink(true)).
									Label(sc.label)
								sBtn.Children(func() {
									ui.Text(sc.label).Style(style.FontSize(11), style.FontWeight(weight), style.TextColor(fg), style.NoWrap(true))
								})
								sBtn.OnClick(func() {
									p.exportScope = sc.id
									p.bump()
								})
							}
						})
				}

				expBtn := ui.Row().Key("topbar-export-md-btn").
					Style(
						style.Height(28), style.Padding(0, 9), style.Gap(5), style.Align(style.Center),
						style.Radius(7), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border),
						style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
						style.Cursor(style.CursorPointer), style.NoShrink(true),
					).
					Label("导出 Markdown").
					Tooltip("导出当前所选范围为 Markdown 文件")
				expBtn.Children(func() {
					if svg := theme.Icon("download"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(12), style.TextColor(pal.Muted))
					}
					ui.Text("导出").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.NoWrap(true))
				})
				expBtn.OnClick(func() {
					p.exportMarkdownWithScope(selCopy)
				})
			}

			// "+ 新建" Obsidian Pill CTA (1:1 MeetingsPage.tsx .mtg-new-btn)
			newBtn := ui.Row().Key("meetings-topbar-new-btn").
				Style(style.Height(28), style.Padding(0, 11), style.Gap(4), style.Align(style.Center), style.Radius(7), style.Background(pal.Ink), style.Cursor(style.CursorPointer), style.NoShrink(true)).
				Label("新建会议").
				Tooltip("新建空白会议")
			newBtn.Children(func() {
				if svg := theme.Icon("plus"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(12), style.TextColor(pal.CardBg))
				}
				ui.Text("新建").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.CardBg), style.NoWrap(true))
			})
			newBtn.OnClick(func() {
				p.flushDirtyEdits(snap)
				p.startBlankNewMeeting()
				p.bump()
			})
		})
}

// renderFloatingRecordingDock renders the floating bottom-center glass recording pill
// overlaid cleanly at the bottom of the Dual-Pane Studio (1:1 MeetingsPage.tsx:2218-2305).
func (p *Page) renderFloatingRecordingDock(pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	rec := snap.Recording
	active := isRecordingState(rec.State)
	paused := strings.EqualFold(rec.State, "paused")
	stopping := strings.EqualFold(rec.State, "stopping")

	ui.Row().Key("meetings-floating-dock-wrap").
		Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(16), style.Justify(style.Center)).
		PassThrough(true).
		Children(func() {
			if active {
				dotCol := pal.Red
				stateBadge := "REC"
				if paused {
					dotCol = pal.Amber
					stateBadge = "PAUSED"
				} else if stopping {
					dotCol = pal.Amber
					stateBadge = "STOPPING"
				}

				ui.Row().Key("meetings-live-dock").
					Style(style.Height(46), style.Padding(0, 8, 0, 14), style.Gap(8), style.Align(style.Center), style.Radius(99), style.Background(pal.LCDBg), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, 0.14)), style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: -4, Color: style.RGBA(0, 0, 0, 0.34)}), style.NoShrink(true)).
					Children(func() {
						theme.StatusDot(dotCol, 8)
						ui.Text(stateBadge).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(dotCol), style.NoWrap(true))
						ui.Text(func() string {
							p.recLevelLocalRev().Track()
							_, elapsed, _ := p.recordingTelemetrySnapshot()
							return formatClock(elapsed)
						}).Style(style.Font("monospace"), style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.LCDInk), style.NoWrap(true))

						var rmsEl ui.Element
						ui.Effect(func() {
							p.recLevelLocalRev().Track()
							rmsEl.Repaint()
						})
						ui.Box().Key("meetings-rms-meter").
							Ref(&rmsEl).
							Style(style.Width(72), style.Height(16), style.Radius(4), style.Background(style.RGBA(255, 255, 255, 0.06))).
							Label("实时音频电平表").
							Draw(func(painter *ui.Painter, r ui.Rect) {
								rmsVal, _, isLive := p.recordingTelemetrySnapshot()
								drawPal := theme.For(p.isDarkPeek())
								drawRMSLevelMeter(painter, r, drawPal, rmsVal, isLive)
							})

						ui.Box().Style(style.Width(1), style.Height(18), style.Background(style.RGBA(255, 255, 255, 0.16)), style.NoShrink(true))

						busy := snap.RecordingBusy || stopping
						// Pause / Resume
						if paused {
							resBtn := primaryAccentButton(pal, "dock-resume-rec", "mic", "继续录音", busy).Style(style.Height(30), style.Radius(99), style.Padding(0, 12))
							resBtn.OnClick(func() {
								if !busy {
									p.resumeRecordingAsync()
								}
							})
						} else {
							pauseBtn := ui.Row().Key("dock-pause-rec").
								Style(
									style.Height(30), style.Padding(0, 11), style.Gap(5), style.Align(style.Center),
									style.Radius(99), style.Background(style.RGBA(255, 255, 255, 0.10)),
									style.Hover(style.Background(style.RGBA(255, 255, 255, 0.18))),
									style.Cursor(style.CursorPointer), style.NoShrink(true),
								).
								Disabled(busy).
								Label("暂停录音")
							pauseBtn.Children(func() {
								if svg := theme.Icon("clock"); svg != nil {
									ui.Icon(svg).Style(style.FontSize(12), style.TextColor(pal.LCDInk))
								}
								ui.Text("暂停录音").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.LCDInk), style.NoWrap(true))
							})
							pauseBtn.OnClick(func() {
								if !busy {
									p.pauseRecordingAsync()
								}
							})
						}

						// Bookmark
						bmBtn := ui.Row().Key("dock-bookmark-rec").
							Style(
								style.Height(30), style.Padding(0, 10), style.Gap(4), style.Align(style.Center),
								style.Radius(99), style.Background(style.RGBA(255, 255, 255, 0.08)),
								style.Hover(style.Background(style.RGBA(255, 255, 255, 0.16))),
								style.Cursor(style.CursorPointer), style.NoShrink(true),
							).
							Disabled(busy).
							Label("标记重点").
							Tooltip("在当前时间点打上重点标记")
						bmBtn.Children(func() {
							if svg := theme.Icon("pin"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(12), style.TextColor(pal.Amber))
							}
							ui.Text("标记重点").Style(style.FontSize(11.5), style.TextColor(pal.LCDInk), style.NoWrap(true))
						})
						bmBtn.OnClick(func() {
							if !busy {
								p.bookmarkRecordingAsync()
							}
						})

						// Floating Capsule Toggle
						capVis := p.isCapsuleVisible()
						capLabel := "显示胶囊"
						capBg := style.RGBA(255, 255, 255, 0.08)
						if capVis {
							capLabel = "悬浮胶囊"
							capBg = style.RGBA(217, 83, 30, 0.28)
						}
						capBtn := ui.Row().Key("dock-toggle-capsule").
							Style(
								style.Height(30), style.Padding(0, 10), style.Gap(5), style.Align(style.Center),
								style.Radius(99), style.Background(capBg),
								style.Hover(style.Background(style.RGBA(255, 255, 255, 0.18))),
								style.Cursor(style.CursorPointer), style.NoShrink(true),
							).
							Label(capLabel).
							Tooltip("显示或隐藏独立悬浮录音胶囊")
						capBtn.Children(func() {
							dot := pal.Subtle
							if capVis {
								dot = pal.Emerald
							}
							theme.StatusDot(dot, 5.5)
							ui.Text(capLabel).Style(style.FontSize(11.5), style.TextColor(pal.LCDInk), style.NoWrap(true))
						})
						capBtn.OnClick(func() {
							p.toggleCapsuleFromUI()
							p.bump()
						})

						// Stop Recording
						stopBtn := dangerButton(pal, "dock-stop-rec", "stop", "结束录音", busy).Style(style.Height(32), style.Radius(99), style.Padding(0, 13))
						stopBtn.OnClick(func() {
							if !busy {
								p.stopRecordingAsync()
							}
						})
					})
			} else if selected != nil {
				// Compact Finished-Session Floating Pill (1:1 MeetingsPage.tsx:2287-2302)
				ui.Row().Key("meetings-finished-dock").
					Style(style.Height(38), style.Padding(0, 5, 0, 14), style.Gap(10), style.Align(style.Center), style.Radius(99), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: -4, Color: style.RGBA(0, 0, 0, 0.16)}), style.NoShrink(true)).
					Children(func() {
						ui.Text("本次录音已结束").Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.NoWrap(true))
						newRecBtn := primaryAccentButton(pal, "dock-start-new-rec", "mic", "开始新会议录制", snap.RecordingBusy).
							Style(style.Height(28), style.Radius(99), style.Padding(0, 12))
						newRecBtn.OnClick(func() {
							if !snap.RecordingBusy {
								p.flushDirtyEdits(snap)
								p.startNewMeetingRecordingAsync()
								p.bump()
							}
						})
					})
			}
		})
}

func drawRMSLevelMeter(painter *ui.Painter, r ui.Rect, pal theme.Palette, rms float32, active bool) {
	if r.W <= 4 || r.H <= 4 {
		return
	}
	const segs = 12
	pad := float32(2)
	gap := float32(2)
	segW := (r.W - pad*2 - gap*float32(segs-1)) / float32(segs)
	if segW < 2 {
		segW = 2
	}
	// Map RMS with gentle perceptual curve so quiet speech still lights bars visibly
	level := float32(math.Sqrt(float64(clampFloat32(rms, 0, 1))))
	lit := int(math.Round(float64(level) * segs))
	if active && rms > 0.01 && lit < 1 {
		lit = 1
	}

	for i := 0; i < segs; i++ {
		x := r.X + pad + float32(i)*(segW+gap)
		barH := r.H - pad*2
		y := r.Y + pad
		col := style.RGBA(255, 255, 255, 0.14)
		if i < lit {
			switch {
			case i >= segs-2:
				col = pal.Red
			case i >= segs-4:
				col = pal.Amber
			default:
				col = pal.Emerald
			}
		}
		painter.Fill(ui.Rect{X: x, Y: y, W: segW, H: barH}, col, 1.5)
	}
}

func nativeRecordingToSegments(src []api.NativeRecordingSegment) []api.MeetingTranscriptSegment {
	if len(src) == 0 {
		return nil
	}
	out := make([]api.MeetingTranscriptSegment, 0, len(src))
	for _, ls := range src {
		if strings.TrimSpace(ls.Text) == "" {
			continue
		}
		sec := int(ls.StartSec)
		if sec < 0 {
			sec = 0
		}
		out = append(out, api.MeetingTranscriptSegment{
			ID:         ls.ID,
			Timestamp:  formatClock(sec),
			Seconds:    sec,
			Speaker:    ls.Speaker,
			ClusterID:  ls.ClusterID,
			ProfileID:  ls.ProfileID,
			Track:      ls.Track,
			Text:       ls.Text,
			Kind:       "speech",
			Bookmarked: ls.Bookmarked,
		})
	}
	return out
}

func mergeTranscriptSegments(existing, incoming []api.MeetingTranscriptSegment) []api.MeetingTranscriptSegment {
	if len(incoming) == 0 {
		return append([]api.MeetingTranscriptSegment(nil), existing...)
	}
	out := append([]api.MeetingTranscriptSegment(nil), existing...)
	seen := make(map[string]int, len(out))
	for i, s := range out {
		if s.ID != "" {
			seen[s.ID] = i
		}
	}
	for _, seg := range incoming {
		if seg.ID != "" {
			if idx, ok := seen[seg.ID]; ok {
				out[idx] = seg
				continue
			}
			seen[seg.ID] = len(out)
		}
		out = append(out, seg)
	}
	return out
}

func maxRecordingDuration(st api.NativeRecordingStatus, segs []api.MeetingTranscriptSegment) int {
	dur := st.ElapsedSeconds
	for _, s := range st.Segments {
		if end := int(math.Ceil(s.EndSec)); end > dur {
			dur = end
		}
		if start := int(math.Ceil(s.StartSec)); start > dur {
			dur = start
		}
	}
	for _, s := range segs {
		if s.Seconds > dur {
			dur = s.Seconds
		}
	}
	if dur < 0 {
		return 0
	}
	return dur
}

func recordingRecoveryKey(rec api.NativeRecordingStatus) string {
	if len(rec.Segments) == 0 {
		return ""
	}
	lastID := rec.Segments[len(rec.Segments)-1].ID
	return fmt.Sprintf("%s:%d:%s", strings.TrimSpace(rec.SessionID), len(rec.Segments), strings.TrimSpace(lastID))
}

func (p *Page) hasUnrecoveredRecording(snap pageSnapshot) bool {
	rec := snap.Recording
	if !snap.MeetingsLoaded && p.client != nil {
		return false
	}
	if isRecordingState(rec.State) || !rec.Completed || len(rec.Segments) == 0 {
		return false
	}
	key := recordingRecoveryKey(rec)
	if key == "" || key == snap.DismissedRecoveryKey {
		return false
	}
	lastSegID := strings.TrimSpace(rec.Segments[len(rec.Segments)-1].ID)
	recID := strings.TrimSpace(rec.MeetingID)
	for _, m := range snap.Meetings {
		if recID != "" && m.ID == recID && len(m.Segments) >= len(rec.Segments) {
			return false
		}
		if lastSegID != "" && len(m.Segments) >= len(rec.Segments) {
			for _, ms := range m.Segments {
				if ms.ID == lastSegID {
					return false
				}
			}
		}
	}
	return true
}

func (p *Page) renderUnrecoveredRecordingBanner(pal theme.Palette, snap pageSnapshot) {
	if !p.hasUnrecoveredRecording(snap) {
		return
	}
	rec := snap.Recording
	segs := nativeRecordingToSegments(rec.Segments)
	dur := maxRecordingDuration(rec, segs)
	summary := fmt.Sprintf("检测到上次录音尚未保存（共 %d 段 · %s），点击即可找回完整转写并生成纪要", len(segs), formatClock(dur))

	ui.Row().Key("meetings-recovery-banner").
		Style(style.Width(style.Fill), style.Padding(9, 16), style.Gap(10), style.Align(style.Center), style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if svg := theme.Icon("mic"); svg != nil {
				ui.Icon(svg).Style(style.FontSize(14), style.TextColor(pal.Orange), style.NoShrink(true))
			}
			ui.Text(summary).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
			busy := snap.SavingMeeting || snap.RecordingBusy
			recBtn := primaryAccentButton(pal, "meetings-recover-last-btn", "check", "恢复并保存会议", busy).Style(style.Height(28))
			recBtn.OnClick(func() {
				if !busy {
					p.recoverLastRecordingAsync()
				}
			})
			ignBtn := smallGhostButton(pal, "meetings-recover-dismiss-btn", "x", "忽略").Style(style.Height(28))
			ignBtn.OnClick(func() {
				key := recordingRecoveryKey(rec)
				p.mu.Lock()
				p.dismissedRecoveryKey = key
				p.mu.Unlock()
				p.bump()
			})
		})
}

func appendUniqueAttachment(existing []api.MeetingAttachment, att *api.MeetingAttachment) []api.MeetingAttachment {
	if att == nil || strings.TrimSpace(att.ID) == "" || strings.TrimSpace(att.URL) == "" {
		return existing
	}
	for _, cur := range existing {
		if cur.ID == att.ID || cur.URL == att.URL {
			return existing
		}
	}
	out := make([]api.MeetingAttachment, len(existing)+1)
	copy(out, existing)
	out[len(existing)] = *att
	return out
}

func (p *Page) renderFailedSummaryBanner(pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	if selected == nil || snap.FailedSummaryMeetingID == "" || selected.ID != snap.FailedSummaryMeetingID {
		return
	}
	selCopy := *selected
	errDetail := strings.TrimSpace(snap.FailedSummaryErr)
	msg := "终稿 AI 总结未能完成，录音转写与待办已安全保存并入库，可随时重试生成纪要。"
	if errDetail != "" {
		msg = "终稿 AI 总结失败（" + errDetail + "），录音与转写已安全保存，点击重试即可补全纪要。"
	}
	ui.Row().Key("meetings-failed-summary-banner").
		Style(style.Width(style.Fill), style.Padding(8, 16), style.Gap(10), style.Align(style.Center), style.Background(pal.AmberSoft), style.BorderColor(pal.Amber), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if svg := theme.Icon("alert-triangle"); svg != nil {
				ui.Icon(svg).Style(style.FontSize(14), style.TextColor(pal.Amber), style.NoShrink(true))
			}
			ui.Text(msg).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
			retryBtn := primaryAccentButton(pal, "meetings-retry-final-summary", "refresh", "重试生成纪要", snap.Summarizing).Style(style.Height(26))
			retryBtn.OnClick(func() {
				if !snap.Summarizing {
					p.summarizeMeetingOptsAsync(selCopy, false, true, false)
				}
			})
			disBtn := smallGhostButton(pal, "meetings-dismiss-failed-summary", "x", "忽略").Style(style.Height(26))
			disBtn.OnClick(func() {
				p.mu.Lock()
				p.failedSummaryMeetingID = ""
				p.failedSummaryErr = ""
				p.mu.Unlock()
				p.bump()
			})
		})
}

func (p *Page) recoverLastRecordingAsync() {
	p.mu.Lock()
	rec := cloneRecordingStatus(p.recording)
	if p.savingMeeting || len(rec.Segments) == 0 {
		p.mu.Unlock()
		return
	}
	finalSegs := nativeRecordingToSegments(rec.Segments)
	if len(finalSegs) == 0 {
		p.mu.Unlock()
		return
	}
	targetID := strings.TrimSpace(rec.MeetingID)
	var base api.MeetingRecord
	found := false
	if targetID != "" {
		for _, m := range p.meetings {
			if m.ID == targetID {
				base = cloneMeetingRecord(m)
				found = true
				break
			}
		}
	}
	recTitle := strings.TrimSpace(rec.Title)
	if recTitle == "" {
		recTitle = "会议纪要 " + todayDateString()
	}
	if !found {
		base = api.MeetingRecord{
			ID:          targetID,
			Title:       recTitle,
			MeetingDate: todayDateString(),
			ActionItems: []api.MeetingActionItem{},
		}
	}
	base.Segments = mergeTranscriptSegments(base.Segments, finalSegs)
	base.Transcript = segmentsToTimestampedTranscript(base.Segments, "", 0)
	base.Attachments = appendUniqueAttachment(base.Attachments, rec.AudioAttachment)
	if dur := maxRecordingDuration(rec, finalSegs); dur > base.DurationSeconds {
		base.DurationSeconds = dur
	}
	inProgress := false
	base.Completed = &inProgress

	if p.client == nil {
		if base.ID == "" {
			base.ID = fmt.Sprintf("local-rec-%d", time.Now().UnixNano())
		}
		p.upsertMeetingLocked(base)
		p.pendingSelectID = base.ID
		p.dismissedRecoveryKey = recordingRecoveryKey(rec)
		p.mu.Unlock()
		p.pushToast("已恢复完整录音原文", state.ToastSuccess)
		p.invalidate()
		return
	}
	p.savingMeeting = true
	p.autoSaveStatus = "saving"
	p.lastError = ""
	p.mu.Unlock()
	p.invalidate()

	go func() {
		saveCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		saved, err := p.client.SaveMeeting(saveCtx, base)
		p.mu.Lock()
		p.savingMeeting = false
		if err != nil {
			p.autoSaveStatus = "error"
			p.lastError = "恢复保存会议失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("恢复保存会议失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		p.upsertMeetingLocked(saved)
		p.pendingSelectID = saved.ID
		p.autoSaveStatus = "saved"
		p.lastSavedAt = nowClockString()
		p.dismissedRecoveryKey = recordingRecoveryKey(rec)
		p.mu.Unlock()
		p.pushToast(fmt.Sprintf("已恢复全部 %d 段转写，正在整理完整会议纪要…", len(saved.Segments)), state.ToastSuccess)
		p.summarizeMeetingOptsAsync(saved, false, true, false)
		p.invalidate()
	}()
}

// --- Native Recording & Audio File Import Async Actions ---

func (p *Page) startNewMeetingRecordingAsync() {
	p.startBlankNewMeeting()
	p.syncRecordingInputsToLocked()
	p.startRecordingWithOpts(true)
}

func (p *Page) startRecordingAsync() {
	p.startRecordingWithOpts(false)
}

func (p *Page) startRecordingWithOpts(forceFresh bool) {
	p.mu.Lock()
	mode := p.syncedCaptureMode
	if mode == "" {
		mode = CaptureDual
	}
	compID := p.syncedCompanionID
	meetingID := p.syncedMeetingID
	title := strings.TrimSpace(p.syncedMeetingTitle)
	if forceFresh {
		meetingID = ""
		title = ""
	}
	startingFresh := false
	// Preserve immutability of already completed historical meetings (or meetings that already have
	// transcript/minutes): start a fresh recording instead of appending onto an old meeting.
	if meetingID != "" {
		for _, m := range p.meetings {
			if m.ID == meetingID {
				alreadyCompleted := m.Completed != nil && *m.Completed
				hasPriorContent := len(m.Segments) > 0 || strings.TrimSpace(m.Summary) != "" || strings.TrimSpace(m.MinutesMarkdown) != ""
				if alreadyCompleted || hasPriorContent {
					meetingID = ""
					title = ""
					startingFresh = true
				}
				break
			}
		}
	} else if forceFresh {
		startingFresh = true
	}
	if startingFresh {
		p.pendingClearSelected = true
	}
	if title == "" {
		title = "会议纪要 " + todayDateString()
	}
	if p.client == nil {
		st := api.NativeRecordingStatus{
			State:         "recording",
			Mode:          mode,
			EffectiveMode: mode,
			CompanionID:   compID,
			MeetingID:     meetingID,
			Title:         title,
		}
		p.recording = st
		p.activeLiveMeetingID = meetingID
		p.clearSpeakerOverridesLocked()
		p.mu.Unlock()
		p.syncStoreRecordingFlag(true)
		p.notifyRecordingStatus(st, true)
		p.invalidate()
		return
	}
	if p.recordingBusy {
		p.mu.Unlock()
		return
	}
	p.recordingBusy = true
	p.lastError = ""
	p.lastAutoSumAt = time.Now()
	p.lastSumChars = 0
	p.lastSumSegIDs = make(map[string]struct{})
	p.lastWhisperSegCnt = 0
	p.whispers = nil
	p.activeLiveMeetingID = meetingID
	p.pendingFinalFull = nil
	p.mu.Unlock()
	p.invalidate()

	req := api.NativeRecordingStartRequest{
		Mode:        mode,
		CompanionID: compID,
		MeetingID:   meetingID,
		Title:       title,
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		st, err := p.client.StartNativeRecording(ctx, req)
		p.mu.Lock()
		p.recordingBusy = false
		if err != nil {
			p.lastError = "启动原生录音失败：" + err.Error()
		} else {
			if st.SessionID != "" && st.SessionID != p.diarizationSessionID {
				p.diarizationSessionID = st.SessionID
				p.clearSpeakerOverridesLocked()
			}
			if strings.TrimSpace(st.MeetingID) != "" {
				p.activeLiveMeetingID = strings.TrimSpace(st.MeetingID)
				p.syncedMeetingID = p.activeLiveMeetingID
			}
			p.applySpeakerOverridesToRecordingLocked(&st)
			p.recording = st
			p.lastRecPoll = time.Now()
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("启动录音失败："+err.Error(), state.ToastError)
		} else {
			p.syncStoreRecordingFlag(true)
			p.notifyRecordingStatus(st, true)
			p.pushToast("已开始原生实时录音", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) pauseRecordingAsync() {
	if p.client == nil {
		p.mu.Lock()
		p.recording.State = "paused"
		st := cloneRecordingStatus(p.recording)
		p.mu.Unlock()
		p.notifyRecordingStatus(st, false)
		p.pushToast("录音已暂停", state.ToastInfo)
		p.invalidate()
		return
	}
	p.mu.Lock()
	if p.recordingBusy {
		p.mu.Unlock()
		return
	}
	p.recordingBusy = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := p.client.PauseNativeRecording(ctx)
		p.mu.Lock()
		p.recordingBusy = false
		if err != nil {
			p.lastError = "暂停录音失败：" + err.Error()
		} else {
			p.applySpeakerOverridesToRecordingLocked(&st)
			p.recording = st
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("暂停录音失败："+err.Error(), state.ToastError)
		} else {
			p.notifyRecordingStatus(st, false)
			p.pushToast("录音已暂停", state.ToastInfo)
		}
		p.invalidate()
	}()
}

func (p *Page) resumeRecordingAsync() {
	if p.client == nil {
		p.mu.Lock()
		p.recording.State = "recording"
		st := cloneRecordingStatus(p.recording)
		p.mu.Unlock()
		p.syncStoreRecordingFlag(true)
		p.notifyRecordingStatus(st, true)
		p.pushToast("已恢复录音", state.ToastSuccess)
		p.invalidate()
		return
	}
	p.mu.Lock()
	if p.recordingBusy {
		p.mu.Unlock()
		return
	}
	p.recordingBusy = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := p.client.ResumeNativeRecording(ctx)
		p.mu.Lock()
		p.recordingBusy = false
		if err != nil {
			p.lastError = "继续录音失败：" + err.Error()
		} else {
			p.applySpeakerOverridesToRecordingLocked(&st)
			p.recording = st
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("继续录音失败："+err.Error(), state.ToastError)
		} else {
			p.syncStoreRecordingFlag(true)
			p.notifyRecordingStatus(st, true)
			p.pushToast("已恢复录音", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) bookmarkRecordingAsync() {
	if p.client == nil {
		p.mu.Lock()
		if len(p.recording.Segments) > 0 {
			p.recording.Segments[len(p.recording.Segments)-1].Bookmarked = true
		}
		st := cloneRecordingStatus(p.recording)
		p.mu.Unlock()
		p.notifyRecordingStatus(st, false)
		p.pushToast("已标记当前片段为重点", state.ToastSuccess)
		p.invalidate()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := p.client.BookmarkNativeRecording(ctx)
		p.mu.Lock()
		if err != nil {
			p.lastError = "标记重点失败：" + err.Error()
		} else {
			p.applySpeakerOverridesToRecordingLocked(&st)
			p.recording = st
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("标记重点失败："+err.Error(), state.ToastWarning)
		} else {
			p.notifyRecordingStatus(st, false)
			p.pushToast("已标记当前片段为重点", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) stopRecordingAsync() {
	if p.client == nil {
		p.mu.Lock()
		p.recording.State = "idle"
		p.recording.Completed = true
		st := cloneRecordingStatus(p.recording)
		p.mu.Unlock()
		p.syncStoreRecordingFlag(false)
		p.notifyRecordingStatus(st, false)
		p.invalidate()
		return
	}
	p.mu.Lock()
	if p.recordingBusy {
		p.mu.Unlock()
		return
	}
	prevRec := cloneRecordingStatus(p.recording)
	prevLiveMtgID := strings.TrimSpace(p.activeLiveMeetingID)
	p.recordingBusy = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 60*time.Second)
		st, err := p.client.StopNativeRecording(stopCtx)
		stopCancel()
		p.mu.Lock()
		p.recordingBusy = false
		if err != nil {
			p.lastError = "停止录音失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("停止录音失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		if strings.TrimSpace(st.MeetingID) == "" && prevLiveMtgID != "" {
			st.MeetingID = prevLiveMtgID
		}
		p.applySpeakerOverridesToRecordingLocked(&st)
		p.recording = st
		p.mu.Unlock()
		p.syncStoreRecordingFlag(false)
		p.notifyRecordingStatus(st, false)

		// Collect finalized segments from either stop response or last polled status.
		finalRawSegs := st.Segments
		if len(finalRawSegs) == 0 && len(prevRec.Segments) > 0 {
			finalRawSegs = prevRec.Segments
		}
		finalSegs := nativeRecordingToSegments(finalRawSegs)
		finalElapsed := maxRecordingDuration(st, finalSegs)
		if prevDur := maxRecordingDuration(prevRec, finalSegs); prevDur > finalElapsed {
			finalElapsed = prevDur
		}
		targetMtgID := strings.TrimSpace(st.MeetingID)
		if targetMtgID == "" {
			targetMtgID = strings.TrimSpace(prevRec.MeetingID)
		}
		if targetMtgID == "" {
			targetMtgID = prevLiveMtgID
		}
		recTitle := strings.TrimSpace(st.Title)
		if recTitle == "" {
			recTitle = strings.TrimSpace(prevRec.Title)
		}
		if recTitle == "" {
			recTitle = "会议纪要 " + todayDateString()
		}

		// ALWAYS persist finalized transcript & recorded audio attachment when we have captured
		// segments or a recorded WAV file — even when targetMtgID was empty so nothing is ever lost!
		if len(finalSegs) > 0 || st.AudioAttachment != nil {
			p.mu.RLock()
			var base api.MeetingRecord
			found := false
			if targetMtgID != "" {
				for _, m := range p.meetings {
					if m.ID == targetMtgID {
						base = cloneMeetingRecord(m)
						found = true
						break
					}
				}
			}
			p.mu.RUnlock()
			if !found {
				base = api.MeetingRecord{
					ID:          targetMtgID,
					Title:       recTitle,
					MeetingDate: todayDateString(),
					ActionItems: []api.MeetingActionItem{},
				}
			}
			base.Segments = mergeTranscriptSegments(base.Segments, finalSegs)
			if len(base.Segments) > 0 {
				base.Transcript = segmentsToTimestampedTranscript(base.Segments, "", 0)
			}
			base.Attachments = appendUniqueAttachment(base.Attachments, st.AudioAttachment)
			if finalElapsed > base.DurationSeconds {
				base.DurationSeconds = finalElapsed
			}
			if len(finalSegs) == 0 {
				done := true
				base.Completed = &done
			} else {
				inProgress := false
				base.Completed = &inProgress
			}

			saveCtx, saveCancel := context.WithTimeout(context.Background(), 20*time.Second)
			saved, saveErr := p.client.SaveMeeting(saveCtx, base)
			saveCancel()
			if saveErr == nil {
				p.mu.Lock()
				p.activeLiveMeetingID = saved.ID
				if p.recording.MeetingID == "" {
					p.recording.MeetingID = saved.ID
				}
				p.upsertMeetingLocked(saved)
				p.pendingSelectID = saved.ID
				p.autoSaveStatus = "saved"
				p.lastSavedAt = nowClockString()
				p.mu.Unlock()
				if len(finalSegs) > 0 {
					p.pushToast("录音已结束并自动保存，正在整理完整纪要…", state.ToastSuccess)
					p.summarizeMeetingOptsAsync(saved, false, true, false)
				} else {
					p.pushToast("录音音频已保存，可回放波形或点击重新转写", state.ToastSuccess)
				}
				p.invalidate()
				return
			}
			p.mu.Lock()
			p.lastError = "录音已结束但自动保存失败（可点击上方恢复）：" + saveErr.Error()
			p.autoSaveStatus = "error"
			p.mu.Unlock()
			p.pushToast("保存录音失败："+saveErr.Error(), state.ToastError)
			p.invalidate()
			return
		}

		p.pushToast("录音已结束，正在同步会议列表", state.ToastSuccess)
		p.refreshMeetingsAsync()
		p.invalidate()
	}()
}

// importAudioFileAsync opens a file picker (or testable hook) and transcribes the chosen audio file
// via POST /api/v1/audio/transcribe-meeting (falling back to /api/v1/audio/transcriptions).
func (p *Page) importAudioFileAsync(target *api.MeetingRecord) {
	if p.client == nil {
		p.pushToast("当前未连接后端服务，无法导入音频", state.ToastWarning)
		return
	}
	pickFn := p.pickAudioFileFn
	if pickFn == nil {
		pickFn = defaultPickAudioFile
	}
	var targetCopy *api.MeetingRecord
	if target != nil {
		cp := cloneMeetingRecord(*target)
		targetCopy = &cp
	}
	go func() {
		pf, err := pickFn()
		if err != nil {
			p.pushToast("无法选择音频文件："+err.Error(), state.ToastWarning)
			return
		}
		if len(pf.Data) == 0 {
			return
		}
		p.transcribeAudioBytesWithOptsAsync(pf.Name, pf.Data, targetCopy, true)
	}()
}

// retranscribeAttachmentAsync fetches an existing meeting audio attachment and re-runs diarized transcription.
func (p *Page) retranscribeAttachmentAsync(rec api.MeetingRecord, att api.MeetingAttachment) {
	if p.client == nil || strings.TrimSpace(att.URL) == "" {
		p.pushToast("未找到可重新转写的音频附件", state.ToastWarning)
		return
	}
	cp := cloneMeetingRecord(rec)
	p.mu.Lock()
	if p.transcribingFile {
		p.mu.Unlock()
		return
	}
	p.transcribingFile = true
	p.lastError = ""
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		raw, err := p.client.FetchMeetingAudio(ctx, att.URL)
		if err != nil {
			p.mu.Lock()
			p.transcribingFile = false
			p.lastError = "下载音频附件失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("重新转写失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		p.mu.Lock()
		p.transcribingFile = false
		p.mu.Unlock()
		p.transcribeAudioBytesWithOptsAsync(att.Name, raw, &cp, false)
	}()
}

func (p *Page) transcribeAudioBytesAsync(fileName string, data []byte, target *api.MeetingRecord) {
	p.transcribeAudioBytesWithOptsAsync(fileName, data, target, target == nil)
}

func (p *Page) transcribeAudioBytesWithOptsAsync(fileName string, data []byte, target *api.MeetingRecord, shouldAttachAudio bool) {
	if p.client == nil || len(data) == 0 {
		return
	}
	p.mu.Lock()
	if p.transcribingFile {
		p.mu.Unlock()
		return
	}
	p.transcribingFile = true
	p.lastError = ""
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		var (
			segs        []api.MeetingTranscriptSegment
			sessionID   string
			durationSec int
			audioAtt    *api.MeetingAttachment
		)

		// 1. Prefer diarized meeting transcription (/api/v1/audio/transcribe-meeting)
		if diarized, err := p.client.TranscribeMeetingAudioWithOpts(ctx, fileName, data, !shouldAttachAudio); err == nil {
			sessionID = diarized.SessionID
			audioAtt = diarized.AudioAttachment
			if diarized.DurationSeconds > 0 {
				durationSec = int(math.Round(diarized.DurationSeconds))
			}
			if len(diarized.Segments) > 0 {
				segs = diarized.Segments
			} else if strings.TrimSpace(diarized.Text) != "" {
				segs = transcriptToSegments(diarized.Text)
			}
		}

		// 2. Fallback to single-shot audio transcription (/api/v1/audio/transcriptions)
		if len(segs) == 0 {
			text, err := p.client.TranscribeAudioFile(ctx, fileName, data)
			if err != nil {
				p.mu.Lock()
				p.transcribingFile = false
				p.lastError = "音频转写失败：" + err.Error()
				p.mu.Unlock()
				p.pushToast("音频转写失败："+err.Error(), state.ToastError)
				p.invalidate()
				return
			}
			if strings.TrimSpace(text) == "" {
				p.mu.Lock()
				p.transcribingFile = false
				p.mu.Unlock()
				p.pushToast("未识别到有效语音内容", state.ToastWarning)
				p.invalidate()
				return
			}
			segs = transcriptToSegments(text)
		}

		// 3. Persist imported audio file as meeting attachment when backend transcribe endpoint
		// did not already attach it (e.g. fallback endpoint or older server), enabling waveform playback.
		if shouldAttachAudio && audioAtt == nil {
			mt := detectAttachmentMediaType(fileName)
			if mt == "application/octet-stream" {
				mt = "audio/wav"
			}
			if up, upErr := p.client.UploadAttachment(ctx, fileName, mt, data); upErr == nil && strings.TrimSpace(up.ID) != "" && strings.TrimSpace(up.URL) != "" {
				attName := strings.TrimSpace(up.Name)
				if attName == "" {
					attName = filepath.Base(strings.TrimSpace(fileName))
				}
				attMime := strings.TrimSpace(up.MediaType)
				if attMime == "" {
					attMime = mt
				}
				audioAtt = &api.MeetingAttachment{
					ID:        up.ID,
					Name:      attName,
					MediaType: attMime,
					URL:       up.URL,
					SizeBytes: int64(len(data)),
					CreatedAt: time.Now().UTC().Format(time.RFC3339),
				}
			}
		}

		var rec api.MeetingRecord
		if target != nil {
			rec = cloneMeetingRecord(*target)
			rec.Segments = segs
			rec.Transcript = segmentsToTimestampedTranscript(segs, "", 0)
			if durationSec > 0 {
				rec.DurationSeconds = durationSec
			}
			rec.Attachments = appendUniqueAttachment(rec.Attachments, audioAtt)
		} else {
			stem := strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName))
			if strings.TrimSpace(stem) == "" {
				stem = "导入会议 " + todayDateString()
			}
			done := true
			rec = api.MeetingRecord{
				Title:           stem,
				MeetingDate:     todayDateString(),
				DurationSeconds: durationSec,
				Segments:        segs,
				Transcript:      segmentsToTimestampedTranscript(segs, "", 0),
				ActionItems:     []api.MeetingActionItem{},
				Attachments:     appendUniqueAttachment(nil, audioAtt),
				Completed:       &done,
			}
		}

		saved, saveErr := p.client.SaveMeeting(ctx, rec)
		if saveErr != nil {
			p.mu.Lock()
			p.transcribingFile = false
			if sessionID != "" {
				p.diarizationSessionID = sessionID
			}
			p.autoSaveStatus = "error"
			p.lastError = "保存导入会议失败：" + saveErr.Error()
			p.mu.Unlock()
			p.pushToast("保存导入会议失败："+saveErr.Error(), state.ToastError)
			p.invalidate()
			return
		}
		rec = saved

		p.mu.Lock()
		p.transcribingFile = false
		if sessionID != "" {
			p.diarizationSessionID = sessionID
		}
		p.upsertMeetingLocked(rec)
		p.pendingSelectID = rec.ID
		p.autoSaveStatus = "saved"
		p.lastSavedAt = nowClockString()
		p.mu.Unlock()

		p.pushToast(fmt.Sprintf("录音已切分 %d 段并完成转写，正在提炼纪要…", len(segs)), state.ToastSuccess)
		p.summarizeMeetingOptsAsync(rec, false, true, false)
		p.invalidate()
	}()
}
