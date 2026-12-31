package meetings

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderEditorialTopBar renders the single calm 48px editorial header matching original MeetingsPage.tsx:683-809.
func (p *Page) renderEditorialTopBar(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord, compact bool) {
	rec := snap.Recording
	active := isRecordingState(rec.State)
	paused := strings.EqualFold(rec.State, "paused")
	stopping := strings.EqualFold(rec.State, "stopping")

	ui.Row(c.Key("meetings-editorial-topbar")).
		FillWidth().
		Height(48).
		Padding(0, 14).
		Gap(8).
		AlignItems(ui.Center).
		Background(pal.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Left Group: History Rail Toggle + Hairline + Engine/Live Status Pill
			histBg := ui.Transparent
			histFg := pal.Muted
			if !p.sidebarCollapsed {
				histBg = pal.CardBg
				histFg = pal.Ink
			}
			histBtn := ui.Row(c.Key("meetings-toggle-history")).
				Height(28).
				Padding(0, 9).
				Gap(5).
				AlignItems(ui.Center).
				Radius(7).
				Background(histBg).
				Border(1, func() ui.Color {
					if !p.sidebarCollapsed {
						return pal.Border
					}
					return ui.Transparent
				}()).
				Cursor(ui.CursorPointer).
				Label(fmt.Sprintf("历史 (%d)", len(snap.Meetings))).
				Tooltip("展开或收起历史会议侧栏").
				Shrink(0)
			if histBtn.Hovered() {
				histBtn.Background(pal.CardHover)
			}
			histBtn.Children(func() {
				if svg := theme.Icon("clock"); svg != nil {
					ui.Icon(c, svg).FontSize(12.5).TextColor(histFg)
				}
				txt := ui.Text(c, fmt.Sprintf("历史 (%d)", len(snap.Meetings))).FontSize(12).TextColor(histFg).NoWrap()
				if !p.sidebarCollapsed {
					txt.Bold()
				}
			})
			if histBtn.Clicked() {
				p.sidebarCollapsed = !p.sidebarCollapsed
			}

			ui.Box(c).Size(1, 14).Background(pal.Border).Shrink(0)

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
				ui.Row(c.Key("meetings-topbar-live-pill")).
					Height(26).
					Padding(0, 9).
					Gap(6).
					AlignItems(ui.Center).
					Radius(99).
					Background(pal.RedSoft).
					Shrink(0).
					Children(func() {
						theme.StatusDot(c, dotCol, 6.5)
						ui.Text(c, liveLbl).FontSize(11.5).Bold().TextColor(dotCol).NoWrap()
						ui.Text(c, formatClock(rec.ElapsedSeconds)).Font("monospace").FontSize(11.5).Bold().TextColor(pal.Ink).NoWrap()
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
				asrPill := ui.Row(c.Key("meetings-asr-status-pill")).
					Height(26).
					Padding(0, 8).
					Gap(5).
					AlignItems(ui.Center).
					Radius(99).
					Background(ui.Transparent).
					Cursor(ui.CursorPointer).
					Label(asrText).
					Tooltip("查看或配置本地语音转写、声纹识别与总结模型").
					Shrink(0)
				if asrPill.Hovered() {
					asrPill.Background(pal.CardHover)
				}
				asrPill.Children(func() {
					theme.StatusDot(c, asrDot, 6)
					ui.Text(c, asrText).FontSize(11.5).TextColor(pal.Muted).NoWrap()
				})
				if asrPill.Clicked() {
					p.OpenModelConfigModal()
				}
			}

			ui.Spacer(c)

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
				modelPill := ui.Row(c.Key("meetings-toolbar-model-pill")).
					Height(28).
					Padding(0, 9).
					Gap(5).
					AlignItems(ui.Center).
					Radius(7).
					Background(ui.Transparent).
					Cursor(ui.CursorPointer).
					Label("总结模型设置").
					Tooltip("配置会议总结模型、自动提炼频率与本地语音引擎").
					Shrink(0)
				if modelPill.Hovered() {
					modelPill.Background(pal.CardHover)
				}
				modelPill.Children(func() {
					if svg := theme.Icon("sparkle"); svg != nil {
						ui.Icon(c, svg).FontSize(12).TextColor(pal.Violet)
					}
					ui.Text(c, modelName).FontSize(11.5).TextColor(pal.Ink).NoWrap()
					ui.Text(c, "· "+cadence).FontSize(11).TextColor(pal.Muted).NoWrap()
				})
				if modelPill.Clicked() {
					p.OpenModelConfigModal()
				}
			}

			// Remote Audio Companion (always reachable in 1 click, clean quiet styling)
			onlineCnt := len(snap.Companions)
			compBtn := ui.Row(c.Key("meetings-toolbar-companion-btn")).
				Height(28).
				Padding(0, 8).
				Gap(5).
				AlignItems(ui.Center).
				Radius(7).
				Background(ui.Transparent).
				Label("远程音频伴侣").
				Tooltip("连接公司笔记本等远程音频伴侣，在 RDP 内遥控原生双轨录音").
				Cursor(ui.CursorPointer).
				Shrink(0)
			if compBtn.Hovered() {
				compBtn.Background(pal.CardHover)
			}
			compBtn.Children(func() {
				icCol := pal.Muted
				if onlineCnt > 0 {
					icCol = pal.Emerald
				}
				if svg := theme.Icon("wifi"); svg != nil {
					ui.Icon(c, svg).FontSize(12.5).TextColor(icCol)
				}
				ui.Text(c, "远程音频伴侣").FontSize(11.5).TextColor(pal.Ink).NoWrap()
				if onlineCnt > 0 {
					badgePill(c, pal, fmt.Sprintf("%d", onlineCnt), pal.EmeraldSoft, pal.Emerald)
				}
			})
			if compBtn.Clicked() {
				p.OpenCompanionModal()
			}

			// Import Local Audio
			importLabel := "导入音频"
			if snap.TranscribingFile {
				importLabel = "转写中…"
			}
			importBtn := ui.Row(c.Key("meetings-toolbar-import-audio")).
				Height(28).
				Padding(0, 8).
				Gap(5).
				AlignItems(ui.Center).
				Radius(7).
				Background(ui.Transparent).
				Cursor(ui.CursorPointer).
				Disabled(snap.TranscribingFile || active).
				Label(importLabel).
				Tooltip("导入本地 WAV / MP3 / M4A 录音文件自动切句、声纹分离并总结纪要").
				Shrink(0)
			if !(snap.TranscribingFile || active) && importBtn.Hovered() {
				importBtn.Background(pal.CardHover)
			}
			importBtn.Children(func() {
				icCol := pal.Muted
				txtCol := pal.Ink
				if snap.TranscribingFile || active {
					icCol = pal.Subtle
					txtCol = pal.Subtle
				}
				if svg := theme.Icon("upload"); svg != nil {
					ui.Icon(c, svg).FontSize(12.5).TextColor(icCol)
				}
				ui.Text(c, importLabel).FontSize(11.5).TextColor(txtCol).NoWrap()
			})
			if !snap.TranscribingFile && !active && importBtn.Clicked() {
				p.importAudioFileAsync(nil)
			}

			// When a meeting is open: quiet auto-save state + compact export scope/button
			if selected != nil {
				if !compact {
					ui.Box(c).Size(1, 14).Background(pal.Border).Shrink(0)
				}
				switch {
				case snap.SavingMeeting || snap.AutoSaveStatus == "saving":
					ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
						theme.LiveSpinner(c, pal, 10)
						ui.Text(c, "保存中…").FontSize(11).TextColor(pal.Muted).NoWrap()
					})
				case snap.AutoSaveStatus == "error":
					retryBtn := smallGhostButton(c, pal, "meetings-autosave-retry", "refresh", "保存失败 · 重试").Height(24).Padding(0, 7)
					if retryBtn.Clicked() {
						p.editDirty = false
						p.saveCurrentMeetingOptsAsync(*selected, false)
					}
				case p.editDirty:
					saveNow := ui.Row(c.Key("topbar-save-now")).
						Height(24).
						Padding(0, 7).
						Gap(4).
						AlignItems(ui.Center).
						Radius(6).
						Cursor(ui.CursorPointer).
						Label("保存纪要").
						Shrink(0)
					if saveNow.Hovered() {
						saveNow.Background(pal.CardHover)
					}
					saveNow.Children(func() {
						theme.StatusDot(c, pal.Amber, 5.5)
						ui.Text(c, "待保存").FontSize(11).TextColor(pal.Amber).NoWrap()
					})
					if saveNow.Clicked() {
						p.editDirty = false
						p.saveCurrentMeetingOptsAsync(*selected, false)
					}
				case snap.AutoSaveStatus == "saved" || snap.LastSavedAt != "":
					ui.Row(c.Key("topbar-autosaved")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
						if svg := theme.Icon("check"); svg != nil {
							ui.Icon(c, svg).FontSize(11).TextColor(pal.Emerald)
						}
						ui.Text(c, "已自动保存").FontSize(11).TextColor(pal.Subtle).NoWrap()
					})
				}

				if !compact {
					// Compact export scope toggle pill + Export button (1:1 MeetingsPage.tsx:764-797)
					ui.Row(c.Key("topbar-export-group")).
						Height(28).
						Padding(2).
						Gap(1).
						AlignItems(ui.Center).
						Radius(7).
						Background(pal.WellBg).
						Border(1, pal.Border).
						Shrink(0).
						Children(func() {
							for _, sc := range []struct{ id, label string }{
								{ExportScopeMinutes, "纪要"},
								{ExportScopeTranscript, "转写稿"},
								{ExportScopeCombined, "完整版"},
							} {
								sc := sc
								act := p.exportScope == sc.id
								bg := ui.Transparent
								fg := pal.Muted
								if act {
									bg = pal.CardBg
									fg = pal.Ink
								}
								sBtn := ui.Row(c.Key("topbar-export-scope-"+sc.id)).
									Height(22).
									Padding(0, 6).
									AlignItems(ui.Center).
									Radius(5).
									Background(bg).
									Cursor(ui.CursorPointer).
									Label(sc.label).
									Shrink(0)
								sBtn.Children(func() {
									t := ui.Text(c, sc.label).FontSize(11).TextColor(fg).NoWrap()
									if act {
										t.Bold()
									}
								})
								if sBtn.Clicked() {
									p.exportScope = sc.id
								}
							}
						})
				}

				expBtn := ui.Row(c.Key("topbar-export-md-btn")).
					Height(28).
					Padding(0, 9).
					Gap(5).
					AlignItems(ui.Center).
					Radius(7).
					Background(pal.CardBg).
					Border(1, pal.Border).
					Cursor(ui.CursorPointer).
					Label("导出 Markdown").
					Tooltip("导出当前所选范围为 Markdown 文件").
					Shrink(0)
				if expBtn.Hovered() {
					expBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
				}
				expBtn.Children(func() {
					if svg := theme.Icon("download"); svg != nil {
						ui.Icon(c, svg).FontSize(12).TextColor(pal.Muted)
					}
					ui.Text(c, "导出").FontSize(11.5).Bold().TextColor(pal.Ink).NoWrap()
				})
				if expBtn.Clicked() {
					p.exportMarkdownWithScope(c, *selected)
				}
			}

			// "+ 新建" Obsidian Pill CTA (1:1 MeetingsPage.tsx .mtg-new-btn)
			newBtn := ui.Row(c.Key("meetings-topbar-new-btn")).
				Height(28).
				Padding(0, 11).
				Gap(4).
				AlignItems(ui.Center).
				Radius(7).
				Background(pal.Ink).
				Cursor(ui.CursorPointer).
				Label("新建会议").
				Tooltip("新建空白会议").
				Shrink(0)
			newBtn.Children(func() {
				if svg := theme.Icon("plus"); svg != nil {
					ui.Icon(c, svg).FontSize(12).TextColor(pal.CardBg)
				}
				ui.Text(c, "新建").FontSize(11.5).Bold().TextColor(pal.CardBg).NoWrap()
			})
			if newBtn.Clicked() {
				p.flushDirtyEdits(snap)
				p.startBlankNewMeeting()
			}
		})
}

// renderFloatingRecordingDock renders the floating bottom-center glass recording pill
// overlaid cleanly at the bottom of the Dual-Pane Studio (1:1 MeetingsPage.tsx:2218-2305).
func (p *Page) renderFloatingRecordingDock(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	rec := snap.Recording
	active := isRecordingState(rec.State)
	paused := strings.EqualFold(rec.State, "paused")
	stopping := strings.EqualFold(rec.State, "stopping")

	ui.Row(c.Key("meetings-floating-dock-wrap")).
		Absolute().
		Left(0).
		Right(0).
		Bottom(16).
		Justify(ui.Center).
		PassThrough().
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

				ui.Row(c.Key("meetings-live-dock")).
					Height(46).
					Padding(0, 8, 0, 14).
					Gap(8).
					AlignItems(ui.Center).
					Radius(99).
					Background(pal.LCDBg).
					Border(1, ui.RGBA(255, 255, 255, 0.14)).
					Shadow(0, 12, 32, -4, ui.RGBA(0, 0, 0, 0.34)).
					Shrink(0).
					Children(func() {
						theme.StatusDot(c, dotCol, 8)
						ui.Text(c, stateBadge).Font("monospace").FontSize(10.5).Bold().TextColor(dotCol).NoWrap()
						ui.Text(c, formatClock(rec.ElapsedSeconds)).
							Font("monospace").
							FontSize(13.5).
							Bold().
							TextColor(pal.LCDInk).
							NoWrap()

						rmsVal := float32(clampFloat64(rec.RMS, 0, 1))
						isLive := !paused && !stopping
						ui.Box(c.Key("meetings-rms-meter")).
							Size(72, 16).
							Radius(4).
							Background(ui.RGBA(255, 255, 255, 0.06)).
							Label("实时音频电平表").
							Draw(func(painter *ui.Painter, r ui.Rect) {
								drawRMSLevelMeter(painter, r, pal, rmsVal, isLive)
							})

						ui.Box(c).Size(1, 18).Background(ui.RGBA(255, 255, 255, 0.16)).Shrink(0)

						// Pause / Resume
						if paused {
							resBtn := primaryAccentButton(c, pal, "dock-resume-rec", "mic", "继续录音", snap.RecordingBusy || stopping).Height(30).Radius(99).Padding(0, 12)
							if !(snap.RecordingBusy || stopping) && resBtn.Clicked() {
								p.resumeRecordingAsync()
							}
						} else {
							pauseBtn := ui.Row(c.Key("dock-pause-rec")).
								Height(30).
								Padding(0, 11).
								Gap(5).
								AlignItems(ui.Center).
								Radius(99).
								Background(ui.RGBA(255, 255, 255, 0.10)).
								Cursor(ui.CursorPointer).
								Label("暂停录音").
								Shrink(0)
							if pauseBtn.Hovered() {
								pauseBtn.Background(ui.RGBA(255, 255, 255, 0.18))
							}
							pauseBtn.Children(func() {
								if svg := theme.Icon("clock"); svg != nil {
									ui.Icon(c, svg).FontSize(12).TextColor(pal.LCDInk)
								}
								ui.Text(c, "暂停录音").FontSize(11.5).Bold().TextColor(pal.LCDInk).NoWrap()
							})
							if !(snap.RecordingBusy || stopping) && pauseBtn.Clicked() {
								p.pauseRecordingAsync()
							}
						}

						// Bookmark
						bmBtn := ui.Row(c.Key("dock-bookmark-rec")).
							Height(30).
							Padding(0, 10).
							Gap(4).
							AlignItems(ui.Center).
							Radius(99).
							Background(ui.RGBA(255, 255, 255, 0.08)).
							Cursor(ui.CursorPointer).
							Label("标记重点").
							Tooltip("在当前时间点打上重点标记").
							Shrink(0)
						if bmBtn.Hovered() {
							bmBtn.Background(ui.RGBA(255, 255, 255, 0.16))
						}
						bmBtn.Children(func() {
							if svg := theme.Icon("pin"); svg != nil {
								ui.Icon(c, svg).FontSize(12).TextColor(pal.Amber)
							}
							ui.Text(c, "标记重点").FontSize(11.5).TextColor(pal.LCDInk).NoWrap()
						})
						if !(snap.RecordingBusy || stopping) && bmBtn.Clicked() {
							p.bookmarkRecordingAsync()
						}

						// Floating Capsule Toggle
						capVis := p.isCapsuleVisible()
						capLabel := "显示胶囊"
						capBg := ui.RGBA(255, 255, 255, 0.08)
						if capVis {
							capLabel = "悬浮胶囊"
							capBg = ui.RGBA(217, 83, 30, 0.28)
						}
						capBtn := ui.Row(c.Key("dock-toggle-capsule")).
							Height(30).
							Padding(0, 10).
							Gap(5).
							AlignItems(ui.Center).
							Radius(99).
							Background(capBg).
							Cursor(ui.CursorPointer).
							Label(capLabel).
							Tooltip("显示或隐藏独立悬浮录音胶囊").
							Shrink(0)
						if capBtn.Hovered() {
							capBtn.Background(ui.RGBA(255, 255, 255, 0.18))
						}
						capBtn.Children(func() {
							dot := pal.Subtle
							if capVis {
								dot = pal.Emerald
							}
							theme.StatusDot(c, dot, 5.5)
							ui.Text(c, capLabel).FontSize(11.5).TextColor(pal.LCDInk).NoWrap()
						})
						if capBtn.Clicked() {
							p.toggleCapsuleFromUI()
						}

						// Stop Recording
						stopBtn := dangerButton(c, pal, "dock-stop-rec", "stop", "结束录音", snap.RecordingBusy || stopping).Height(32).Radius(99).Padding(0, 13)
						if !(snap.RecordingBusy || stopping) && stopBtn.Clicked() {
							p.stopRecordingAsync()
						}
					})
			} else if selected != nil {
				// Compact Finished-Session Floating Pill (1:1 MeetingsPage.tsx:2287-2302)
				ui.Row(c.Key("meetings-finished-dock")).
					Height(38).
					Padding(0, 5, 0, 14).
					Gap(10).
					AlignItems(ui.Center).
					Radius(99).
					Background(pal.CardBg).
					Border(1, pal.BorderStrong).
					Shadow(0, 8, 24, -4, ui.RGBA(0, 0, 0, 0.16)).
					Shrink(0).
					Children(func() {
						ui.Text(c, "本次录音已结束").FontSize(11.5).TextColor(pal.Muted).NoWrap()
						newRecBtn := primaryAccentButton(c, pal, "dock-start-new-rec", "mic", "开始新会议录制", snap.RecordingBusy).
							Height(28).
							Radius(99).
							Padding(0, 12)
						if !snap.RecordingBusy && newRecBtn.Clicked() {
							p.flushDirtyEdits(snap)
							p.startNewMeetingRecordingAsync()
						}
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
		col := ui.RGBA(255, 255, 255, 0.14)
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

func (p *Page) renderUnrecoveredRecordingBanner(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	if !p.hasUnrecoveredRecording(snap) {
		return
	}
	rec := snap.Recording
	segs := nativeRecordingToSegments(rec.Segments)
	dur := maxRecordingDuration(rec, segs)
	summary := fmt.Sprintf("检测到上次录音尚未保存（共 %d 段 · %s），点击即可找回完整转写并生成纪要", len(segs), formatClock(dur))

	ui.Row(c.Key("meetings-recovery-banner")).
		FillWidth().
		Padding(9, 16).
		Gap(10).
		AlignItems(ui.Center).
		Background(pal.OrangeSoft).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Orange).
		Shrink(0).
		Children(func() {
			if svg := theme.Icon("mic"); svg != nil {
				ui.Icon(c, svg).FontSize(14).TextColor(pal.Orange).Shrink(0)
			}
			ui.Text(c, summary).FontSize(12).Bold().TextColor(pal.Ink).Grow(1).MinWidth(0)
			recBtn := primaryAccentButton(c, pal, "meetings-recover-last-btn", "check", "恢复并保存会议", snap.SavingMeeting || snap.RecordingBusy).Height(28)
			if !(snap.SavingMeeting || snap.RecordingBusy) && recBtn.Clicked() {
				p.recoverLastRecordingAsync()
			}
			ignBtn := smallGhostButton(c, pal, "meetings-recover-dismiss-btn", "x", "忽略").Height(28)
			if ignBtn.Clicked() {
				key := recordingRecoveryKey(rec)
				p.mu.Lock()
				p.dismissedRecoveryKey = key
				p.mu.Unlock()
			}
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
	p.lastWhisperSegCnt = 0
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

		// ALWAYS persist finalized transcript when we have captured segments — even when
		// targetMtgID was empty (e.g. hotkey start against an older backend) so nothing is ever lost!
		if len(finalSegs) > 0 {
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
			base.Transcript = segmentsToTimestampedTranscript(base.Segments, "", 0)
			if finalElapsed > base.DurationSeconds {
				base.DurationSeconds = finalElapsed
			}
			inProgress := false
			base.Completed = &inProgress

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
				p.pushToast("录音已结束并自动保存，正在整理完整纪要…", state.ToastSuccess)
				p.summarizeMeetingOptsAsync(saved, false, true, false)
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
		p.transcribeAudioBytesAsync(pf.Name, pf.Data, targetCopy)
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
		p.transcribeAudioBytesAsync(att.Name, raw, &cp)
	}()
}

func (p *Page) transcribeAudioBytesAsync(fileName string, data []byte, target *api.MeetingRecord) {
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
		)

		// 1. Prefer diarized meeting transcription (/api/v1/audio/transcribe-meeting)
		if diarized, err := p.client.TranscribeMeetingAudio(ctx, fileName, data); err == nil {
			sessionID = diarized.SessionID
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

		var rec api.MeetingRecord
		if target != nil {
			rec = cloneMeetingRecord(*target)
			rec.Segments = segs
			rec.Transcript = segmentsToTimestampedTranscript(segs, "", 0)
			if durationSec > 0 {
				rec.DurationSeconds = durationSec
			}
		} else {
			stem := strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName))
			if strings.TrimSpace(stem) == "" {
				stem = "导入会议 " + todayDateString()
			}
			rec = api.MeetingRecord{
				Title:           stem,
				MeetingDate:     todayDateString(),
				DurationSeconds: durationSec,
				Segments:        segs,
				Transcript:      segmentsToTimestampedTranscript(segs, "", 0),
				ActionItems:     []api.MeetingActionItem{},
			}
		}

		saved, saveErr := p.client.SaveMeeting(ctx, rec)
		if saveErr == nil {
			rec = saved
		}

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
		p.summarizeMeetingOptsAsync(rec, false, true, true)
		p.invalidate()
	}()
}
