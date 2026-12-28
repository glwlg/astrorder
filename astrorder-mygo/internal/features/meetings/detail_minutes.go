package meetings

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderBlankWelcomeView renders the airy Braun ET66 blank new meeting page.
// Crucially, both quick recording controls AND the "远程音频伴侣" button are prominently visible!
func (p *Page) renderBlankWelcomeView(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	recordingActive := isRecordingState(snap.Recording.State)
	onlineCompanions := len(snap.Companions)

	activeSrcLabel := "本机设备（Local WASAPI）"
	if p.selectedCompanionID != "" && p.selectedCompanionID != "local" {
		for _, comp := range snap.Companions {
			if comp.ID == p.selectedCompanionID {
				activeSrcLabel = "远程伴侣 · " + comp.Name
				break
			}
		}
	}

	ui.Column(c.Key("meetings-blank-welcome")).
		FillWidth().
		MaxWidth(820).
		Padding(20, 24).
		Gap(16).
		Radius(12).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			// Date & Readiness subtitle
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, formatReadableDate(todayDateString())).FontSize(12).TextColor(pal.Muted)
				ui.Text(c, "·").FontSize(12).TextColor(pal.Subtle)
				ui.Text(c, "空白新会议工作台").FontSize(12).TextColor(pal.Muted)
				ui.Spacer(c)
				badgePill(c, pal, activeSrcLabel, pal.WellBg, pal.Muted)
			})

			// New meeting title input
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "会议主题").FontSize(11.5).Bold().TextColor(pal.Muted)
				ui.TextInput(c.Key("meetings-blank-title-input"), &p.blankTitle).
					Placeholder("未命名会议（输入主题或直接开始实时录制）…").
					FontSize(15).
					Height(38).
					FillWidth()
			})

			// Quick Recording & Remote Audio Companion Launch Hero (1:1 MeetingsPage.tsx)
			ui.Column(c.Key("meetings-blank-launch-hero")).
				FillWidth().
				Padding(20, 22).
				Gap(14).
				Radius(12).
				Background(pal.CardActive).
				Border(1, pal.Border).
				Children(func() {
					ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Wrap().Children(func() {
						// Braun Tactile Microphone Orb
						orbBg := pal.Orange
						if recordingActive {
							orbBg = pal.Red
						}
						orbBtn := ui.Box(c.Key("welcome-mic-orb")).
							Size(54, 54).
							Radius(27).
							Background(orbBg).
							Border(2, pal.OrangeSoft).
							Center().
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label("一键录音按钮")
						orbBtn.Children(func() {
							ic := "mic"
							if recordingActive {
								ic = "stop"
							}
							if svg := theme.Icon(ic); svg != nil {
								ui.Icon(c, svg).FontSize(22).TextColor(ui.Hex("#FFFFFF"))
							}
						})
						if !snap.RecordingBusy && orbBtn.Clicked() {
							if recordingActive {
								p.stopRecordingAsync()
							} else {
								p.startRecordingAsync()
							}
						}

						if recordingActive {
							stopBtn := dangerButton(c, pal, "welcome-stop-rec", "stop", "结束当前录制", snap.RecordingBusy).Height(38).Padding(0, 16)
							if !snap.RecordingBusy && stopBtn.Clicked() {
								p.stopRecordingAsync()
							}
							viewLiveBtn := smallGhostButton(c, pal, "welcome-view-live", "mic", "查看实时转写").Height(38)
							if viewLiveBtn.Clicked() {
								p.SetTab(TabTranscript)
							}
						} else {
							startBtn := primaryAccentButton(c, pal, "welcome-start-rec", "mic", "开始实时录制", snap.RecordingBusy).Height(38).Padding(0, 18)
							if !snap.RecordingBusy && startBtn.Clicked() {
								p.startRecordingAsync()
							}
						}

						// Prominently visible Remote Audio Companion button on the blank new meeting page!
						compBtn := ui.Row(c.Key("welcome-companion-btn")).
							Height(38).
							Padding(0, 14).
							Gap(7).
							AlignItems(ui.Center).
							Radius(8).
							Background(pal.CardBg).
							Border(1, pal.BorderStrong).
							Label("打开远程音频伴侣").
							Cursor(ui.CursorPointer).
							Shrink(0)
						if compBtn.Hovered() {
							compBtn.Background(pal.CardHover)
						}
						compBtn.Children(func() {
							icCol := pal.Orange
							if onlineCompanions > 0 {
								icCol = pal.Emerald
							}
							if svg := theme.Icon("wifi"); svg != nil {
								ui.Icon(c, svg).FontSize(14).TextColor(icCol)
							}
							ui.Text(c, "远程音频伴侣").FontSize(12.5).Bold().TextColor(pal.Ink).NoWrap()
							if onlineCompanions > 0 {
								badgePill(c, pal, fmt.Sprintf("%d 台在线", onlineCompanions), pal.EmeraldSoft, pal.Emerald)
							}
						})
						if compBtn.Clicked() {
							p.OpenCompanionModal()
						}

						pasteBtn := smallGhostButton(c, pal, "welcome-toggle-paste", "file", "粘贴会议记录").Height(38)
						if pasteBtn.Clicked() {
							p.blankPasteMode = !p.blankPasteMode
						}

						draftBtn := smallGhostButton(c, pal, "welcome-create-draft", "plus", "保存空白草稿").Height(38)
						if draftBtn.Clicked() {
							p.createBlankMeetingDraftAsync("")
						}
					})

					// Inline Audio Source Quick Selector (Local WASAPI vs connected Remote Audio Companions)
					ui.Row(c.Key("welcome-audio-sources")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, "录音来源：").FontSize(11.5).TextColor(pal.Muted).NoWrap()
						localAct := p.selectedCompanionID == "" || p.selectedCompanionID == "local"
						localChip := segmentedChip(c, pal, "welcome-src-local", "本机 WASAPI", localAct)
						if localChip.Clicked() {
							p.selectedCompanionID = "local"
						}
						for _, comp := range snap.Companions {
							comp := comp
							chip := segmentedChip(c, pal, "welcome-src-"+comp.ID, "远程 · "+comp.Name, p.selectedCompanionID == comp.ID)
							if chip.Clicked() {
								p.selectedCompanionID = comp.ID
							}
						}
					})

					// Capture Mode Selector Row
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, "采音模式：").FontSize(11.5).TextColor(pal.Muted).NoWrap()
						modes := []struct {
							id, label string
						}{
							{CaptureDual, "双轨（我 + 系统声音）"},
							{CaptureSystem, "仅系统声音（线上会议）"},
							{CaptureMic, "仅麦克风（线下会议）"},
						}
						for _, m := range modes {
							m := m
							chip := segmentedChip(c, pal, "welcome-mode-"+m.id, m.label, p.captureMode == m.id)
							if chip.Clicked() {
								p.captureMode = m.id
							}
						}
					})

					ui.Text(c, "支持全局快捷键 Ctrl+Alt+R 一键启停原生录音；远程办公时可通过「远程音频伴侣」遥控公司笔记本进行 WASAPI 双轨采音。").
						FontSize(11.5).
						LineHeight(1.5).
						TextColor(pal.Muted)
				})

			// Optional Paste Transcript Panel
			if p.blankPasteMode {
				ui.Column(c.Key("meetings-blank-paste-panel")).
					FillWidth().
					Padding(14).
					Gap(8).
					Radius(9).
					Background(pal.WellBg).
					Border(1, pal.Border).
					Children(func() {
						ui.Text(c, "粘贴会议转写文本或笔记，立即创建并生成纪要").FontSize(12).Bold().TextColor(pal.Ink)
						ui.TextArea(c.Key("meetings-blank-paste-input"), &p.blankPasteDraft).
							Placeholder("在此粘贴转写稿或原始会议记录…").
							Lines(5, 10).
							FillWidth()
						ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
							cancelBtn := smallGhostButton(c, pal, "welcome-paste-cancel", "", "取消")
							if cancelBtn.Clicked() {
								p.blankPasteMode = false
							}
							commitBtn := primaryAccentButton(c, pal, "welcome-paste-commit", "sparkles", "创建并保存", strings.TrimSpace(p.blankPasteDraft) == "")
							if strings.TrimSpace(p.blankPasteDraft) != "" && commitBtn.Clicked() {
								txt := p.blankPasteDraft
								p.blankPasteMode = false
								p.blankPasteDraft = ""
								p.createBlankMeetingDraftAsync(txt)
							}
						})
					})
			}
		})
}

func (p *Page) renderMinutesTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	availW, _ := c.Size()
	dualPane := (availW == 0 || availW >= 1120) && (len(rec.Segments) > 0 || strings.TrimSpace(rec.Transcript) != "")

	renderMinutesPaper := func() {
		p.renderMinutesDocumentColumn(c, pal, snap, rec)
	}

	if dualPane {
		ui.Row(c.Key("meetings-dual-studio")).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
			// Left 34%: Live Transcript Timeline Pane (1:1 MeetingsPage.tsx dual-pane editorial studio)
			ui.Column(c.Key("meetings-studio-transcript-col")).Width(352).Shrink(0).Gap(10).Children(func() {
				p.renderInlineTranscriptTimelineCard(c, pal, snap, rec)
			})
			// Right 66%: Editorial Minutes Document Paper
			ui.Column(c.Key("meetings-studio-paper-col")).Grow(1).MinWidth(0).Gap(12).Children(renderMinutesPaper)
		})
	} else {
		ui.Column(c.Key("meetings-single-paper-col")).FillWidth().Gap(12).Children(renderMinutesPaper)
	}
}

func (p *Page) renderInlineTranscriptTimelineCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	ui.Column(c.Key("meetings-inline-transcript-"+rec.ID)).
		FillWidth().
		Padding(14, 14).
		Gap(10).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if svg := theme.Icon("mic"); svg != nil {
					ui.Icon(c, svg).FontSize(13.5).TextColor(pal.Orange).Shrink(0)
				}
				ui.Text(c, fmt.Sprintf("转写时间轴 (%d)", len(rec.Segments))).FontSize(13).Bold().TextColor(pal.Ink).Grow(1)
				fullBtn := smallGhostButton(c, pal, "inline-open-full-transcript", "", "全屏 →").Height(24).Padding(0, 8)
				if fullBtn.Clicked() {
					p.SetTab(TabTranscript)
				}
			})

			if len(rec.Segments) == 0 {
				ui.Text(c, strings.TrimSpace(rec.Transcript)).FontSize(12).LineHeight(1.55).TextColor(pal.Muted).Wrap()
				return
			}

			ui.Column(c).FillWidth().Gap(6).Children(func() {
				limit := len(rec.Segments)
				if limit > 12 {
					limit = 12
				}
				for idx, seg := range rec.Segments[:limit] {
					seg := seg
					ts := strings.TrimSpace(seg.Timestamp)
					if ts == "" {
						ts = formatClock(seg.Seconds)
					}
					highlighted := p.highlightedSegmentID != "" && p.highlightedSegmentID == seg.ID
					bg := pal.CardActive
					border := pal.Border
					if highlighted {
						bg = pal.OrangeSoft
						border = pal.Orange
					} else if seg.Bookmarked {
						bg = pal.AmberSoft
						border = pal.Amber
					}
					row := ui.Column(c.Key(fmt.Sprintf("inline-seg-%d-%s", idx, seg.ID))).
						FillWidth().
						Padding(8, 10).
						Gap(4).
						Radius(8).
						Background(bg).
						Border(1, border).
						Cursor(ui.CursorPointer).
						Label("预览定位 " + ts)
					if !highlighted && row.Hovered() {
						row.Background(pal.CardHover).Border(1, pal.BorderStrong)
					}
					row.Children(func() {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Padding(1, 6).Radius(4).Background(pal.LCDBg).Shrink(0).Children(func() {
								ui.Text(c, ts).Font("monospace").FontSize(10).Bold().TextColor(pal.LCDInk).NoWrap()
							})
							spk := strings.TrimSpace(seg.Speaker)
							if spk == "" {
								spk = "发言人"
							}
							ui.Text(c, spk).FontSize(11.5).Bold().TextColor(speakerToneColor(spk, snap.Settings.OwnerName, pal)).Grow(1).SingleLine().Ellipsis("…")
							if seg.Bookmarked {
								badgePill(c, pal, "重点", pal.AmberSoft, pal.Amber)
							}
						})
						ui.Text(c, seg.Text).FontSize(12).LineHeight(1.5).TextColor(pal.Ink).Wrap()
					})
					if row.Clicked() {
						p.highlightedSegmentID = seg.ID
						p.player.seekSeconds(seg.Seconds)
						p.pushToast("已定位音频至 "+ts, state.ToastInfo)
					}
				}
			})
		})
}

func (p *Page) renderMinutesDocumentColumn(c *ui.Context, pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	// 1. Metadata & Inline Edit / Action Header Card
	ui.Column(c.Key("meetings-minutes-header-card")).
		FillWidth().
		Padding(12, 14).
		Gap(8).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			// Title & Save / Summarize / Triage / Export buttons
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.TextInput(c.Key("meetings-edit-title"), &p.editTitle).
					Placeholder("会议标题…").
					FontSize(15).
					Bold().
					Height(34).
					Grow(1).
					MinWidth(180)

				saveBtn := smallGhostButton(c, pal, "minutes-save-btn", "check", "保存纪要")
				if !snap.SavingMeeting && saveBtn.Clicked() {
					p.saveCurrentMeetingAsync(rec)
				}

				sumLabel := "生成纪要"
				if snap.Summarizing {
					sumLabel = "提炼中…"
				}
				sumBtn := primaryAccentButton(c, pal, "minutes-summarize-btn", "sparkles", sumLabel, snap.Summarizing).Height(28)
				if !snap.Summarizing && sumBtn.Clicked() {
					p.summarizeMeetingAsync(rec)
				}

				triageLabel := "智能分诊"
				if snap.Triaging {
					triageLabel = "分诊中…"
				}
				triageBtn := smallGhostButton(c, pal, "minutes-triage-btn", "bolt", triageLabel)
				if !snap.Triaging && triageBtn.Clicked() {
					p.triageMeetingAsync(rec)
				}

				exportBtn := smallGhostButton(c, pal, "minutes-export-md-btn", "download", "导出 Markdown")
				if exportBtn.Clicked() {
					md := buildExportMarkdown(p.mergedRecordForSave(rec))
					c.WriteClipboard(md)
					p.pushToast("已导出并复制 Markdown 会议纪要到剪贴板", state.ToastSuccess)
				}
			})

			// Date + Participants + Quick Summary/Notes inline inputs
			ui.Row(c).FillWidth().Gap(10).Wrap().Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "日期").FontSize(11.5).TextColor(pal.Muted).NoWrap()
					ui.TextInput(c.Key("meetings-edit-date"), &p.editDate).
						Placeholder("YYYY-MM-DD").
						Font("monospace").
						FontSize(12).
						Width(116).
						Height(28)
				})

				ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(180).Children(func() {
					ui.Text(c, "参会人").FontSize(11.5).TextColor(pal.Muted).NoWrap()
					ui.TextInput(c.Key("meetings-edit-participants"), &p.editParticipants).
						Placeholder("张三, 李四, 王五…").
						FontSize(12).
						Height(28).
						Grow(1).
						MinWidth(100)
				})

				if rec.DurationSeconds > 0 {
					badgePill(c, pal, "时长 "+formatClock(rec.DurationSeconds), pal.WellBg, pal.Muted)
				}
				if rec.Model != "" {
					badgePill(c, pal, rec.Model, pal.VioletSoft, pal.Violet)
				}
			})

			// Inline summary/notes field
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "会议摘要与补充备注").FontSize(11.5).Bold().TextColor(pal.Muted)
				ui.TextArea(c.Key("meetings-edit-notes"), &p.editNotes).
					Placeholder("输入核心摘要或会后备注，点击「保存纪要」持久化…").
					Lines(1, 3).
					FillWidth()
			})
		})

	// 2. Smart Triage Result Banner (when TriageMeeting returned data for this meeting)
	if snap.TriageMeetingID == rec.ID && len(snap.TriageResult) > 0 {
		p.renderTriageResultCard(c, pal, snap.TriageResult)
	}

	// 3. Structured Topics, Decisions & Risks Card
	if len(rec.Topics) > 0 || len(rec.Decisions) > 0 || len(rec.Risks) > 0 {
		ui.Column(c.Key("meetings-structured-insights")).
			FillWidth().
			Padding(12, 14).
			Gap(9).
			Radius(10).
			Background(pal.CardBg).
			Border(1, pal.Border).
			Children(func() {
				if len(rec.Topics) > 0 {
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						ui.Text(c, "议题脉络").FontSize(12.5).Bold().TextColor(pal.Ink)
						for i, t := range rec.Topics {
							t := t
							ui.Row(c.Key(fmt.Sprintf("topic-%d", i))).
								FillWidth().
								Padding(6, 10).
								Gap(8).
								AlignItems(ui.Center).
								Radius(7).
								Background(pal.CardActive).
								Children(func() {
									theme.StatusDot(c, pal.Orange, 6)
									ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
										ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
											ui.Text(c, t.Title).FontSize(12.5).Bold().TextColor(pal.Ink)
											if t.Timestamp != "" {
												tsBtn := segmentedChip(c, pal, fmt.Sprintf("topic-ts-%d", i), t.Timestamp, false).Height(20)
												if tsBtn.Clicked() {
													p.jumpToTimestamp(rec, t.Timestamp)
												}
											}
										})
										if strings.TrimSpace(t.Detail) != "" {
											ui.Text(c, t.Detail).FontSize(12).LineHeight(1.45).TextColor(pal.Muted)
										}
									})
								})
						}
					})
				}

				if len(rec.Decisions) > 0 || len(rec.Risks) > 0 {
					ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
						if len(rec.Decisions) > 0 {
							ui.Column(c.Key("meetings-decisions-box")).
								Grow(1).
								MinWidth(240).
								Padding(10, 12).
								Gap(6).
								Radius(8).
								Background(pal.EmeraldSoft).
								Border(1, pal.Border).
								Children(func() {
									ui.Text(c, fmt.Sprintf("关键决策 (%d)", len(rec.Decisions))).FontSize(12).Bold().TextColor(pal.Emerald)
									for i, d := range rec.Decisions {
										ui.Row(c.Key(fmt.Sprintf("decision-%d", i))).Gap(6).AlignItems(ui.Start).Children(func() {
											if svg := theme.Icon("check-circle"); svg != nil {
												ui.Icon(c, svg).FontSize(13).TextColor(pal.Emerald).Shrink(0)
											}
											ui.Text(c, d).FontSize(12.5).LineHeight(1.45).TextColor(pal.Ink).Grow(1).MinWidth(0)
										})
									}
								})
						}
						if len(rec.Risks) > 0 {
							ui.Column(c.Key("meetings-risks-box")).
								Grow(1).
								MinWidth(240).
								Padding(10, 12).
								Gap(6).
								Radius(8).
								Background(pal.AmberSoft).
								Border(1, pal.Border).
								Children(func() {
									ui.Text(c, fmt.Sprintf("风险与待确认 (%d)", len(rec.Risks))).FontSize(12).Bold().TextColor(pal.Amber)
									for i, r := range rec.Risks {
										ui.Row(c.Key(fmt.Sprintf("risk-%d", i))).Gap(6).AlignItems(ui.Start).Children(func() {
											if svg := theme.Icon("alert-triangle"); svg != nil {
												ui.Icon(c, svg).FontSize(13).TextColor(pal.Amber).Shrink(0)
											}
											ui.Text(c, r).FontSize(12.5).LineHeight(1.45).TextColor(pal.Ink).Grow(1).MinWidth(0)
										})
									}
								})
						}
					})
				}
			})
	}

	// 4. Inline Action Items / 录音待办 (1:1 MeetingsPage.tsx)
	if len(rec.ActionItems) > 0 {
		openCnt := openActionCount(rec)
		ui.Column(c.Key("meetings-minutes-inline-actions")).
			FillWidth().
			Padding(14, 16).
			Gap(8).
			Radius(10).
			Background(pal.CardBg).
			Border(1, pal.Border).
			Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					if bmp := theme.UIIconBitmap("tasks"); bmp != nil {
						ui.Image(c, bmp).Size(16, 16).Fit(ui.Contain).Shrink(0)
					} else if svg := theme.Icon("tasks"); svg != nil {
						ui.Icon(c, svg).FontSize(14).TextColor(pal.Orange).Shrink(0)
					}
					ui.Text(c, fmt.Sprintf("行动项 / 录音待办 (%d 未完成 · 共 %d)", openCnt, len(rec.ActionItems))).
						FontSize(13).Bold().TextColor(pal.Ink).Grow(1)
					allBtn := smallGhostButton(c, pal, "minutes-open-actions-tab", "", "管理全部 →").Height(24).Padding(0, 8)
					if allBtn.Clicked() {
						p.SetTab(TabActions)
					}
				})
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for idx, it := range rec.ActionItems {
						it := it
						isDone := strings.EqualFold(strings.TrimSpace(it.Status), "done")
						chkBg := pal.CardBg
						chkBorder := pal.BorderStrong
						if isDone {
							chkBg = pal.Emerald
							chkBorder = pal.Emerald
						}
						ui.Row(c.Key(fmt.Sprintf("minutes-inline-act-%d-%s", idx, it.ID))).
							FillWidth().
							Padding(7, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Background(pal.CardActive).
							Border(1, pal.Border).
							Children(func() {
								chk := ui.Box(c.Key("minutes-inline-chk-"+it.ID)).
									Size(18, 18).
									Radius(4).
									Background(chkBg).
									Border(1.5, chkBorder).
									Center().
									Cursor(ui.CursorPointer).
									Label("纪要待办 " + it.Text).
									Shrink(0)
								chk.Children(func() {
									if isDone {
										if svg := theme.Icon("check"); svg != nil {
											ui.Icon(c, svg).FontSize(11).TextColor(ui.Hex("#FFFFFF"))
										}
									}
								})
								if chk.Clicked() {
									p.toggleActionItemAsync(it, !isDone)
								}
								txt := ui.Text(c, it.Text).FontSize(12.5).Grow(1).MinWidth(0)
								if isDone {
									txt.TextColor(pal.Muted).Strikethrough()
								} else {
									txt.TextColor(pal.Ink)
								}
								if it.Owner != "" {
									badgePill(c, pal, it.Owner, pal.BlueSoft, pal.Blue)
								}
								if it.DueDate != "" {
									badgePill(c, pal, it.DueDate, pal.AmberSoft, pal.Amber)
								}
							})
					}
				})
			})
	}

	// 5. Structured Minutes Markdown Viewer / Inline Editor via ui/markdown
	ui.Column(c.Key("meetings-markdown-card")).
		FillWidth().
		Padding(14, 18).
		Gap(10).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "会议纪要正文（Markdown）").FontSize(13).Bold().TextColor(pal.Ink)
				ui.Spacer(c)
				toggleLabel := "编辑 Markdown"
				if p.minutesEditMode {
					toggleLabel = "预览 Markdown"
				}
				toggleBtn := smallGhostButton(c, pal, "minutes-toggle-md-edit", "edit", toggleLabel)
				if toggleBtn.Clicked() {
					p.minutesEditMode = !p.minutesEditMode
				}
			})

			if p.minutesEditMode {
				ui.TextArea(c.Key("meetings-md-editor"), &p.editMarkdown).
					Placeholder("# 会议纪要\n\n在此编辑 Markdown 正文…").
					Lines(10, 22).
					Font("monospace").
					FontSize(12.5).
					FillWidth()
			} else {
				mdBody := strings.TrimSpace(p.editMarkdown)
				if mdBody == "" {
					mdBody = strings.TrimSpace(rec.MinutesMarkdown)
				}
				if mdBody == "" {
					ui.Column(c).FillWidth().Padding(16, 8).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "尚未生成结构化纪要正文，点击上方「生成纪要」即可自动提炼。").
							FontSize(12.5).
							TextColor(pal.Muted)
					})
				} else {
					ui.Column(c.Key("meetings-md-render-wrap")).FillWidth().Selectable().Children(func() {
						markdown.View(c, mdBody, &p.mdOpts)
					})
				}
			}
		})
}

func (p *Page) renderTriageResultCard(c *ui.Context, pal theme.Palette, res map[string]any) {
	summaryText := ""
	for _, key := range []string{"summary", "reason", "recommendation", "message"} {
		if v, ok := res[key]; ok {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
				summaryText = s
				break
			}
		}
	}
	if summaryText == "" {
		raw, _ := json.Marshal(res)
		summaryText = string(raw)
	}
	ui.Row(c.Key("meetings-triage-result")).
		FillWidth().
		Padding(10, 14).
		Gap(10).
		AlignItems(ui.Center).
		Radius(9).
		Background(pal.BlueSoft).
		Border(1, pal.Blue).
		Children(func() {
			if svg := theme.Icon("bolt"); svg != nil {
				ui.Icon(c, svg).FontSize(15).TextColor(pal.Blue).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "智能分诊结果").FontSize(12).Bold().TextColor(pal.Blue)
				ui.Text(c, summaryText).FontSize(12).LineHeight(1.45).TextColor(pal.Ink)
			})
			clrBtn := smallGhostButton(c, pal, "triage-dismiss", "x", "关闭分诊")
			if clrBtn.Clicked() {
				p.mu.Lock()
				p.triageResult = nil
				p.triageMeetingID = ""
				p.mu.Unlock()
			}
		})
}

func (p *Page) mergedRecordForSave(rec api.MeetingRecord) api.MeetingRecord {
	out := rec
	if t := strings.TrimSpace(p.editTitle); t != "" {
		out.Title = t
	}
	if d := strings.TrimSpace(p.editDate); d != "" {
		out.MeetingDate = d
	}
	out.Participants = parseParticipantsCSV(p.editParticipants)
	out.Summary = strings.TrimSpace(p.editNotes)
	out.MinutesMarkdown = p.editMarkdown
	return out
}

func (p *Page) jumpToTimestamp(rec api.MeetingRecord, ts string) {
	for _, seg := range rec.Segments {
		if seg.Timestamp == ts || (len(ts) >= 4 && strings.HasPrefix(seg.Timestamp, ts[:4])) {
			p.highlightedSegmentID = seg.ID
			p.player.seekSeconds(seg.Seconds)
			p.SetTab(TabTranscript)
			return
		}
	}
	p.SetTab(TabTranscript)
}

func (p *Page) createBlankMeetingDraftAsync(transcript string) {
	title := strings.TrimSpace(p.blankTitle)
	if title == "" {
		title = "未命名会议 " + todayDateString()
	}
	rec := api.MeetingRecord{
		Title:       title,
		MeetingDate: todayDateString(),
		Transcript:  strings.TrimSpace(transcript),
		ActionItems: []api.MeetingActionItem{},
	}
	if p.client == nil {
		rec.ID = fmt.Sprintf("local-%d", time.Now().UnixNano())
		p.mu.Lock()
		p.meetings = append([]api.MeetingRecord{rec}, p.meetings...)
		p.mu.Unlock()
		p.selectMeeting(rec)
		p.invalidate()
		return
	}

	p.mu.Lock()
	p.savingMeeting = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		saved, err := p.client.SaveMeeting(ctx, rec)
		p.mu.Lock()
		p.savingMeeting = false
		if err != nil {
			p.lastError = "创建会议失败：" + err.Error()
		} else {
			p.upsertMeetingLocked(saved)
			p.pendingSelectID = saved.ID
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("创建会议失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已创建会议「"+saved.Title+"」", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) saveCurrentMeetingAsync(rec api.MeetingRecord) {
	updated := p.mergedRecordForSave(rec)
	if p.client == nil {
		p.mu.Lock()
		p.upsertMeetingLocked(updated)
		p.mu.Unlock()
		p.pushToast("已保存会议内容", state.ToastSuccess)
		p.invalidate()
		return
	}

	p.mu.Lock()
	p.savingMeeting = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		saved, err := p.client.SaveMeeting(ctx, updated)
		p.mu.Lock()
		p.savingMeeting = false
		if err != nil {
			p.lastError = "保存会议失败：" + err.Error()
		} else {
			p.upsertMeetingLocked(saved)
			p.pendingSyncSelected = true
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存会议失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("会议纪要已保存", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) summarizeMeetingAsync(rec api.MeetingRecord) {
	if p.client == nil {
		return
	}
	merged := p.mergedRecordForSave(rec)
	req := api.MeetingSummarizeRequest{
		Title:        merged.Title,
		MeetingDate:  merged.MeetingDate,
		Participants: merged.Participants,
		Transcript:   effectiveTranscript(merged),
		ExtraNotes:   merged.Summary,
		Mode:         "llm",
		SummaryStyle: p.settingsSummaryStyle,
		Force:        true,
	}

	p.mu.Lock()
	p.summarizing = true
	p.lastError = ""
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		res, err := p.client.SummarizeMeeting(ctx, req)
		if err != nil {
			p.mu.Lock()
			p.summarizing = false
			p.lastError = "生成会议纪要失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("生成纪要失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		next := merged
		if strings.TrimSpace(res.Title) != "" {
			next.Title = strings.TrimSpace(res.Title)
		}
		if strings.TrimSpace(res.Summary) != "" {
			next.Summary = strings.TrimSpace(res.Summary)
		}
		if len(res.Topics) > 0 {
			next.Topics = res.Topics
		}
		if len(res.Decisions) > 0 {
			next.Decisions = res.Decisions
		}
		if len(res.Risks) > 0 {
			next.Risks = res.Risks
		}
		if len(res.ActionItems) > 0 {
			next.ActionItems = res.ActionItems
		}
		if strings.TrimSpace(res.MinutesMarkdown) != "" {
			next.MinutesMarkdown = res.MinutesMarkdown
		}
		if res.Model != "" {
			next.Model = res.Model
		}
		done := true
		next.Completed = &done

		if saved, saveErr := p.client.SaveMeeting(ctx, next); saveErr == nil {
			next = saved
		}

		p.mu.Lock()
		p.summarizing = false
		p.upsertMeetingLocked(next)
		p.pendingSyncSelected = true
		p.mu.Unlock()
		p.pushToast("已生成结构化会议纪要与决策", state.ToastSuccess)
		p.refreshActionItemsAsync()
		p.invalidate()
	}()
}

func (p *Page) triageMeetingAsync(rec api.MeetingRecord) {
	if p.client == nil {
		return
	}
	merged := p.mergedRecordForSave(rec)
	p.mu.Lock()
	p.triaging = true
	p.lastError = ""
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := p.client.TriageMeeting(ctx, merged.Title, merged.Summary, effectiveTranscript(merged), len(merged.ActionItems))
		p.mu.Lock()
		p.triaging = false
		if err != nil {
			p.lastError = "智能分诊失败：" + err.Error()
		} else {
			p.triageResult = res
			p.triageMeetingID = merged.ID
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("智能分诊失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已完成会议智能分诊", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) upsertMeetingLocked(rec api.MeetingRecord) {
	for i := range p.meetings {
		if p.meetings[i].ID == rec.ID {
			p.meetings[i] = rec
			return
		}
	}
	p.meetings = append([]api.MeetingRecord{rec}, p.meetings...)
}
