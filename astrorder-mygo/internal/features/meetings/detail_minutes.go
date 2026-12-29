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
// Crucially, quick recording controls, local audio import, paste transcript,
// ASR readiness callout, AND the "远程音频伴侣" button are all prominently visible!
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

	asrState := strings.ToLower(strings.TrimSpace(snap.LocalVoicePlugin.State))
	asrRunning := asrState == "ready" || asrState == "running"
	asrStarting := asrState == "installing" || asrState == "starting"

	ui.Column(c.Key("meetings-blank-welcome")).
		FillWidth().
		MaxWidth(860).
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
				readyText := "空白新会议工作台"
				if asrRunning {
					readyText = "准备就绪 · 空白新会议工作台"
				}
				ui.Text(c, readyText).FontSize(12).TextColor(pal.Muted)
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

			// Quick Recording, Import Audio & Remote Audio Companion Launch Hero (1:1 MeetingsPage.tsx)
			ui.Column(c.Key("meetings-blank-launch-hero")).
				FillWidth().
				Padding(20, 22).
				Gap(14).
				Radius(12).
				Background(pal.CardActive).
				Border(1, pal.Border).
				Children(func() {
					ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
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

						impLbl := "导入本地录音"
						if snap.TranscribingFile {
							impLbl = "转写中…"
						}
						impBtn := smallGhostButton(c, pal, "welcome-import-audio", "upload", impLbl).
							Height(38).
							Disabled(snap.TranscribingFile || recordingActive)
						if !snap.TranscribingFile && !recordingActive && impBtn.Clicked() {
							p.importAudioFileAsync(nil)
						}

						pasteBtn := smallGhostButton(c, pal, "welcome-toggle-paste", "file", "粘贴会议记录").Height(38)
						if pasteBtn.Clicked() {
							p.blankPasteMode = !p.blankPasteMode
						}

						draftBtn := smallGhostButton(c, pal, "welcome-create-draft", "plus", "保存空白草稿").Height(38)
						if draftBtn.Clicked() {
							p.createBlankMeetingDraftAsync("", false)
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

					// Local ASR Engine Not-Running Callout (1:1 MeetingsPage.tsx:1041)
					if !asrRunning && p.client != nil {
						ui.Row(c.Key("welcome-asr-callout")).
							FillWidth().
							Padding(8, 12).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Background(pal.WellBg).
							Border(1, pal.Border).
							Children(func() {
								dotCol := pal.Subtle
								msg := "本地语音转写引擎尚未启动"
								if asrStarting {
									dotCol = pal.Amber
									msg = "正在加载本地语音识别模型…"
								}
								theme.StatusDot(c, dotCol, 7)
								ui.Text(c, msg).FontSize(12).TextColor(pal.Muted).Grow(1)
								if !asrStarting {
									bootBtn := smallGhostButton(c, pal, "welcome-boot-asr", "bolt", "立即启动").Height(24).Padding(0, 9)
									if bootBtn.Clicked() {
										p.togglePluginAsync("local-voice", true)
									}
								}
							})
					}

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
						ui.Text(c, "粘贴会议转写文本或笔记，立即解析时间轴并提炼结构化纪要").FontSize(12).Bold().TextColor(pal.Ink)
						ui.TextArea(c.Key("meetings-blank-paste-input"), &p.blankPasteDraft).
							Placeholder("在此粘贴转写稿或原始会议记录（支持 [00:12] 发言人：内容 格式）…").
							Lines(5, 10).
							FillWidth()
						ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
							cancelBtn := smallGhostButton(c, pal, "welcome-paste-cancel", "", "取消")
							if cancelBtn.Clicked() {
								p.blankPasteMode = false
							}
							empty := strings.TrimSpace(p.blankPasteDraft) == ""
							saveOnlyBtn := smallGhostButton(c, pal, "welcome-paste-commit", "file", "创建并保存").Disabled(empty)
							if !empty && saveOnlyBtn.Clicked() {
								txt := p.blankPasteDraft
								p.blankPasteMode = false
								p.blankPasteDraft = ""
								p.createBlankMeetingDraftAsync(txt, false)
							}
							sumBtn := primaryAccentButton(c, pal, "welcome-paste-summarize", "sparkles", "提炼纪要", empty || snap.Summarizing).Height(28)
							if !empty && !snap.Summarizing && sumBtn.Clicked() {
								txt := p.blankPasteDraft
								p.blankPasteMode = false
								p.blankPasteDraft = ""
								p.createBlankMeetingDraftAsync(txt, true)
							}
						})
					})
			}
		})
}

func (p *Page) renderMinutesTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	availW, _ := c.Size()
	dualPane := (availW == 0 || availW >= 1120) && (len(rec.Segments) > 0 || strings.TrimSpace(rec.Transcript) != "" || len(snap.Whispers) > 0)

	renderMinutesPaper := func() {
		p.renderMinutesDocumentColumn(c, pal, snap, rec)
	}

	if dualPane {
		ui.Row(c.Key("meetings-dual-studio")).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
			// Left 34%: Live Transcript Timeline Pane + Quick Note + Noosphere Whispers (1:1 MeetingsPage.tsx dual-pane editorial studio)
			ui.Column(c.Key("meetings-studio-transcript-col")).Width(352).Shrink(0).Gap(10).Children(func() {
				p.renderInlineTranscriptTimelineCard(c, pal, snap, rec)
				if len(snap.Whispers) > 0 {
					p.renderWhispersCard(c, pal, snap.Whispers, &rec)
				}
			})
			// Right 66%: Editorial Minutes Document Paper
			ui.Column(c.Key("meetings-studio-paper-col")).Grow(1).MinWidth(0).Gap(12).Children(renderMinutesPaper)
		})
	} else {
		ui.Column(c.Key("meetings-single-paper-col")).FillWidth().Gap(12).Children(func() {
			if len(snap.Whispers) > 0 {
				p.renderWhispersCard(c, pal, snap.Whispers, &rec)
			}
			renderMinutesPaper()
		})
	}
}

func (p *Page) renderInlineTranscriptTimelineCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	segs, rawFallback, showLive := p.combinedSegmentsFor(snap, &rec)
	buckets := buildSpeakerBuckets(segs)
	suggestions := p.speakerSuggestionsFor(snap, &rec, segs)
	vpReady := strings.EqualFold(strings.TrimSpace(snap.VoiceprintPlugin.State), "ready")

	var activeBucket *speakerBucket
	if p.transcriptSpeakerFilt != "" {
		for i := range buckets {
			if buckets[i].Key == p.transcriptSpeakerFilt {
				cp := buckets[i]
				activeBucket = &cp
				break
			}
		}
	}

	filtered := make([]api.MeetingTranscriptSegment, 0, len(segs))
	for _, s := range segs {
		if activeBucket != nil {
			if s.Kind == "note" {
				continue
			}
			spk := strings.TrimSpace(s.Speaker)
			if activeBucket.IsEmpty && spk != "" {
				continue
			}
			if !activeBucket.IsEmpty && spk != activeBucket.Key {
				continue
			}
		}
		filtered = append(filtered, s)
	}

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
				ui.Text(c, fmt.Sprintf("转写时间轴 (%d)", len(segs))).FontSize(13).Bold().TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
				vpLabel := fmt.Sprintf("声纹库 (%d)", len(snap.SpeakerProfiles))
				vpBtn := smallGhostButton(c, pal, "inline-open-voiceprints", "sliders", vpLabel).
					Height(24).
					Padding(0, 7).
					Tooltip("管理已录入的本地声纹档案与声纹引擎")
				if vpBtn.Clicked() {
					p.SetTab(TabSettings)
				}
				fullBtn := smallGhostButton(c, pal, "inline-open-full-transcript", "", "全屏 →").Height(24).Padding(0, 8)
				if fullBtn.Clicked() {
					p.SetTab(TabTranscript)
				}
			})

			// Compact Speaker Filter & Batch Rename/Voiceprint Strip right inside Dual-Pane! (1:1 MeetingsPage.tsx)
			if len(buckets) > 0 {
				ui.Column(c.Key("inline-speaker-bar-"+rec.ID)).FillWidth().Gap(6).Children(func() {
					ui.Row(c.Key("inline-speaker-chips-"+rec.ID)).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
						allChip := segmentedChip(c, pal, "inline-spk-all", fmt.Sprintf("全部 · %d", len(segs)), p.transcriptSpeakerFilt == "").Height(22).Padding(0, 7)
						if allChip.Clicked() {
							p.transcriptSpeakerFilt = ""
							p.speakerBatchRename = ""
							p.speakerBatchSaveVp = false
						}
						for i, b := range buckets {
							b := b
							if i >= 6 && b.Key != p.transcriptSpeakerFilt {
								continue
							}
							isActive := p.transcriptSpeakerFilt == b.Key
							lbl := fmt.Sprintf("%s · %d", b.Label, b.Count)
							if b.HasVP {
								lbl = "● " + lbl
							}
							chip := segmentedChip(c, pal, fmt.Sprintf("inline-spk-filter-%d", i), lbl, isActive).
								Height(22).
								Padding(0, 7).
								Tooltip("点击筛选该发言人并可批量改名或记住声纹")
							if chip.Clicked() {
								if isActive {
									p.transcriptSpeakerFilt = ""
									p.speakerBatchRename = ""
									p.speakerBatchSaveVp = false
								} else {
									p.transcriptSpeakerFilt = b.Key
									if b.IsEmpty {
										p.speakerBatchRename = ""
									} else {
										p.speakerBatchRename = b.Label
									}
								}
							}
						}
					})

					if activeBucket != nil {
						firstSegID, hasNonMic := p.bucketHasNonMicSegment(segs, *activeBucket)
						canBatchVp := snap.DiarizationSessionID != "" && vpReady && hasNonMic
						ui.Column(c.Key("inline-speaker-batch-bar")).
							FillWidth().
							Padding(7, 8).
							Gap(6).
							Radius(7).
							Background(pal.WellBg).
							Border(1, pal.Border).
							Children(func() {
								ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
									batchIn := ui.TextInput(c.Key("inline-batch-rename-input"), &p.speakerBatchRename).
										Placeholder("批量改名「" + activeBucket.Label + "」…").
										FontSize(11.5).
										Height(26).
										Grow(1).
										MinWidth(90)
									canRename := strings.TrimSpace(p.speakerBatchRename) != "" &&
										strings.TrimSpace(p.speakerBatchRename) != activeBucket.Label
									renBtn := primaryAccentButton(
										c,
										pal,
										"inline-batch-rename-btn",
										"check",
										fmt.Sprintf("改名 (%d)", activeBucket.Count),
										!canRename,
									).Height(26).Padding(0, 8)
									if canRename && (renBtn.Clicked() || batchIn.Submitted()) {
										nextName := strings.TrimSpace(p.speakerBatchRename)
										saveVp := canBatchVp && p.speakerBatchSaveVp
										p.batchReplaceSpeakerInMeeting(&rec, *activeBucket, nextName, saveVp, firstSegID)
										p.transcriptSpeakerFilt = nextName
										p.speakerBatchSaveVp = false
									}
								})
								ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
									if canBatchVp {
										ui.Checkbox(c.Key("inline-batch-savevp"), &p.speakerBatchSaveVp, "记住声纹")
									}
									if !activeBucket.IsEmpty && !activeBucket.IsGeneric {
										anonBtn := smallGhostButton(c, pal, "inline-batch-anon-btn", "x", "转为匿名").Height(22).Padding(0, 7)
										if anonBtn.Clicked() {
											p.batchReplaceSpeakerInMeeting(&rec, *activeBucket, "", false, "")
											p.transcriptSpeakerFilt = ""
											p.speakerBatchRename = ""
											p.speakerBatchSaveVp = false
										}
									}
								})
							})
					}
				})
			}

			if len(filtered) == 0 && (!showLive || strings.TrimSpace(snap.Recording.LiveText) == "") {
				if rawFallback != "" {
					ui.Text(c, rawFallback).FontSize(12).LineHeight(1.55).TextColor(pal.Muted).Wrap()
				} else {
					ui.Text(c, "暂无转写片段，可在下方补充会议笔记。").FontSize(12).TextColor(pal.Subtle)
				}
			} else {
				ui.Scroll(c.Key("inline-transcript-scroll-"+rec.ID)).
					FillWidth().
					MaxHeight(540).
					Children(func() {
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							for idx, seg := range filtered {
								seg := seg
								ts := strings.TrimSpace(seg.Timestamp)
								if ts == "" {
									ts = formatClock(seg.Seconds)
								}
								key := seg.ID
								if key == "" {
									key = fmt.Sprintf("seg-%d", idx)
								}
								highlighted := p.highlightedSegmentID != "" && p.highlightedSegmentID == seg.ID
								isEditingSpeaker := p.editingSpeakerSegID != "" && p.editingSpeakerSegID == seg.ID

								bg := pal.CardActive
								border := pal.Border
								if highlighted || isEditingSpeaker {
									bg = pal.OrangeSoft
									border = pal.Orange
								} else if seg.Bookmarked {
									bg = pal.AmberSoft
									border = pal.Amber
								}

								row := ui.Column(c.Key(fmt.Sprintf("inline-seg-%d-%s", idx, key))).
									FillWidth().
									Padding(8, 10).
									Gap(5).
									Radius(8).
									Background(bg).
									Border(1, border)
								if !highlighted && !isEditingSpeaker && row.Hovered() {
									row.Background(pal.CardHover).Border(1, pal.BorderStrong)
								}
								row.Children(func() {
									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										tsHit := ui.Box(c.Key("inline-seg-ts-"+key)).
											Padding(1, 6).
											Radius(4).
											Background(pal.LCDBg).
											Cursor(ui.CursorPointer).
											Label("预览定位 " + ts).
											Tooltip("点击定位音频进度至 " + ts).
											Shrink(0)
										tsHit.Children(func() {
											ui.Text(c, ts).Font("monospace").FontSize(10).Bold().TextColor(pal.LCDInk).NoWrap()
										})
										if tsHit.Clicked() {
											p.highlightedSegmentID = seg.ID
											p.player.seekSeconds(seg.Seconds)
											p.pushToast("已定位音频至 "+ts, state.ToastInfo)
										}

										if isEditingSpeaker {
											badgePill(c, pal, "修改发言人 / 记声纹", pal.Orange, ui.Hex("#FFFFFF"))
											ui.Spacer(c)
										} else if seg.Kind == "note" {
											badgePill(c, pal, "笔记", pal.VioletSoft, pal.Violet)
											ui.Spacer(c)
										} else {
											spk := strings.TrimSpace(seg.Speaker)
											displaySpk := spk
											if displaySpk == "" {
												displaySpk = "标记发言人"
											}
											spkCol := speakerToneColor(spk, snap.Settings.OwnerName, pal)
											if spk == "" {
												spkCol = pal.Muted
											}
											spkTip := "点击修改发言人、批量替换或记住声纹"
											if seg.ProfileID != "" {
												spkTip = "已匹配本地声纹库 · 点击可修改发言人或批量替换"
											}
											spkBtn := ui.Row(c.Key("inline-seg-spk-"+key)).
												Height(21).
												Padding(0, 6).
												Gap(4).
												AlignItems(ui.Center).
												Radius(5).
												Background(pal.CardBg).
												Border(1, pal.Border).
												Cursor(ui.CursorPointer).
												Label("修改发言人 " + displaySpk).
												Tooltip(spkTip).
												Shrink(1).
												MinWidth(0)
											if spkBtn.Hovered() {
												spkBtn.Border(1, pal.Orange)
											}
											spkBtn.Children(func() {
												if seg.ProfileID != "" {
													theme.StatusDot(c, pal.Emerald, 5.5)
												}
												ui.Text(c, displaySpk).FontSize(11).Bold().TextColor(spkCol).SingleLine().Ellipsis("…")
												if spkBtn.Hovered() {
													if svg := theme.Icon("edit"); svg != nil {
														ui.Icon(c, svg).FontSize(9.5).TextColor(pal.Orange).Shrink(0)
													}
												}
											})
											if spkBtn.Clicked() {
												p.startEditingSpeaker(seg)
											}
											ui.Spacer(c)
										}

										if seg.Bookmarked {
											badgePill(c, pal, "重点", pal.AmberSoft, pal.Amber)
										}
										bmIcon := ui.Box(c.Key(fmt.Sprintf("inline-seg-bm-%d-%s", idx, key))).
											Size(20, 18).
											Radius(4).
											Center().
											Cursor(ui.CursorPointer).
											Label("快捷标记重点 " + ts)
										bmIcon.Children(func() {
											icCol := pal.Subtle
											if seg.Bookmarked {
												icCol = pal.Amber
											}
											if svg := theme.Icon("pin"); svg != nil {
												ui.Icon(c, svg).FontSize(10.5).TextColor(icCol)
											}
										})
										if bmIcon.Clicked() {
											p.toggleSegmentBookmark(rec, seg.ID)
										}
									})

									if isEditingSpeaker {
										p.renderInlineSpeakerEditor(c, pal, snap, &rec, seg, suggestions, vpReady, "inline-"+key)
									}

									txtBox := ui.Box(c.Key("inline-seg-txt-"+key)).
										FillWidth().
										Cursor(ui.CursorPointer)
									txtBox.Children(func() {
										ui.Text(c, seg.Text).FontSize(12).LineHeight(1.5).TextColor(pal.Ink).Wrap()
									})
									if !isEditingSpeaker && txtBox.Clicked() {
										p.highlightedSegmentID = seg.ID
										p.player.seekSeconds(seg.Seconds)
										p.pushToast("已定位音频至 "+ts, state.ToastInfo)
									}
								})
							}

							// Live partial utterance at bottom of Dual-Pane transcript while recording
							if showLive && strings.TrimSpace(snap.Recording.LiveText) != "" {
								ui.Column(c.Key("inline-live-partial")).
									FillWidth().
									Padding(8, 10).
									Gap(4).
									Radius(8).
									Background(pal.OrangeSoft).
									Border(1, pal.Orange).
									Children(func() {
										ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
											ui.Text(c, formatClock(snap.Recording.LiveStartSec)).Font("monospace").FontSize(10).Bold().TextColor(pal.Orange)
											badgePill(c, pal, "实时识别中…", pal.Orange, ui.Hex("#FFFFFF"))
										})
										ui.Text(c, snap.Recording.LiveText).FontSize(12).LineHeight(1.45).TextColor(pal.Ink).Wrap()
									})
							}
						})
					})
			}

			// Inline quick timestamped note composer (1:1 MeetingsPage.tsx:1507)
			ui.Divider(c).Background(pal.Border)
			p.renderQuickNoteComposer(c, pal, snap, rec, "inline")
		})
}

func (p *Page) projectWorkspaceOptions() []api.Project {
	if p.store == nil {
		return nil
	}
	var out []api.Project
	seen := make(map[string]struct{})
	p.store.Read(func(st *state.State) {
		for _, proj := range st.Projects {
			if strings.TrimSpace(proj.Workspace) == "" {
				continue
			}
			k := strings.TrimSpace(proj.ProjectID)
			if k == "" {
				k = strings.TrimSpace(proj.ID)
			}
			if k == "" {
				k = proj.Workspace
			}
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, proj)
		}
	})
	return out
}

func (p *Page) renderMinutesDocumentColumn(c *ui.Context, pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	// 1. Metadata & Inline Edit / Action Header Card
	ui.Column(c.Key("meetings-minutes-header-card")).
		FillWidth().
		Padding(12, 14).
		Gap(9).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			// Title & Save / Summarize / Triage / Share / Export buttons
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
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
				if snap.FinalizingSummary {
					sumLabel = "整理终稿…"
				} else if snap.Summarizing {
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

				shareBtn := smallGhostButton(c, pal, "minutes-share-chat-btn", "send", "发送到对话").
					Tooltip("将会议纪要发送到指定 AI 对话继续讨论或跟进")
				if shareBtn.Clicked() {
					merged := p.mergedRecordForSave(rec)
					md := buildScopedExportMarkdown(merged, p.exportScope)
					payload := fmt.Sprintf("以下是会议《%s》的纪要内容，请协助梳理重点并制定后续推进计划：\n\n%s", merged.Title, md)
					p.openDispatchToChatModal("分享会议纪要：《"+merged.Title+"》", payload)
				}

				exportBtn := smallGhostButton(c, pal, "minutes-export-md-btn", "download", "导出 Markdown")
				if exportBtn.Clicked() {
					p.exportMarkdownWithScope(c, rec)
				}
			})

			// Second utility bar: Template/Style quick selector + Export Scope + Copy Markdown
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "模板风格：").FontSize(11).TextColor(pal.Muted).NoWrap()
				for _, st := range []struct{ id, label string }{
					{"concise", "简洁汇报"},
					{"detailed", "详尽纪要"},
					{"technical", "技术评审"},
				} {
					st := st
					chip := segmentedChip(c, pal, "minutes-style-"+st.id, st.label, p.settingsSummaryStyle == st.id).Height(22).Padding(0, 7)
					if chip.Clicked() {
						p.settingsSummaryStyle = st.id
					}
				}

				ui.Spacer(c)

				ui.Text(c, "导出范围：").FontSize(11).TextColor(pal.Muted).NoWrap()
				for _, sc := range []struct{ id, label string }{
					{ExportScopeMinutes, "纪要"},
					{ExportScopeTranscript, "转写稿"},
					{ExportScopeCombined, "完整版"},
				} {
					sc := sc
					chip := segmentedChip(c, pal, "minutes-export-scope-"+sc.id, sc.label, p.exportScope == sc.id).Height(22).Padding(0, 7)
					if chip.Clicked() {
						p.exportScope = sc.id
					}
				}

				cpMdBtn := smallGhostButton(c, pal, "minutes-copy-md-btn", "copy", "复制").Height(22).Padding(0, 7)
				if cpMdBtn.Clicked() {
					md := buildScopedExportMarkdown(p.mergedRecordForSave(rec), p.exportScope)
					c.WriteClipboard(md)
					p.pushToast("已复制 Markdown 纪要到剪贴板", state.ToastSuccess)
				}
			})

			// Date + Participants + Workspace Link + Duration / Model Badges
			projOpts := p.projectWorkspaceOptions()
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "日期").FontSize(11.5).TextColor(pal.Muted).NoWrap()
					ui.TextInput(c.Key("meetings-edit-date"), &p.editDate).
						Placeholder("YYYY-MM-DD").
						Font("monospace").
						FontSize(12).
						Width(112).
						Height(28)
				})

				ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(160).Children(func() {
					ui.Text(c, "参会人").FontSize(11.5).TextColor(pal.Muted).NoWrap()
					ui.TextInput(c.Key("meetings-edit-participants"), &p.editParticipants).
						Placeholder("张三、李四、王五…").
						FontSize(12).
						Height(28).
						Grow(1).
						MinWidth(100)
				})

				if len(projOpts) > 0 || p.editWorkspace != "" {
					wsLbl := "关联工作空间…"
					if p.editWorkspace != "" {
						wsLbl = p.editWorkspace
						for _, po := range projOpts {
							poKey := strings.TrimSpace(po.ProjectID)
							if poKey == "" {
								poKey = strings.TrimSpace(po.ID)
							}
							if (poKey != "" && poKey == p.editProjectKey) || po.Workspace == p.editWorkspace {
								if strings.TrimSpace(po.ProjectName) != "" {
									wsLbl = strings.TrimSpace(po.ProjectName)
								}
								break
							}
						}
					}
					wsBtn := smallGhostButton(c, pal, "meetings-workspace-toggle", "folder", wsLbl).
						Height(28).
						Tooltip("关联到办公/代码工作空间，便于周报归类与导出")
					if wsBtn.Clicked() {
						p.workspacePickerOpen = !p.workspacePickerOpen
					}
				}

				if rec.DurationSeconds > 0 {
					badgePill(c, pal, "时长 "+formatClock(rec.DurationSeconds), pal.WellBg, pal.Muted)
				}
				if rec.Model != "" {
					badgePill(c, pal, rec.Model, pal.VioletSoft, pal.Violet)
				}
			})

			// Expandable Workspace Link Picker Row (1:1 MeetingsPage.tsx:1650)
			if p.workspacePickerOpen && len(projOpts) > 0 {
				ui.Row(c.Key("meetings-workspace-picker")).
					FillWidth().
					Padding(8, 10).
					Gap(5).
					Wrap().
					AlignItems(ui.Center).
					Radius(8).
					Background(pal.WellBg).
					Border(1, pal.Border).
					Children(func() {
						ui.Text(c, "关联空间：").FontSize(11).TextColor(pal.Muted).NoWrap()
						noneChip := segmentedChip(c, pal, "ws-pick-none", "不关联", p.editProjectKey == "" && p.editWorkspace == "").Height(24)
						if noneChip.Clicked() {
							p.editProjectKey = ""
							p.editWorkspace = ""
							p.workspacePickerOpen = false
						}
						for i, po := range projOpts {
							po := po
							name := strings.TrimSpace(po.ProjectName)
							if name == "" {
								name = po.Workspace
							}
							key := strings.TrimSpace(po.ProjectID)
							if key == "" {
								key = strings.TrimSpace(po.ID)
							}
							if key == "" {
								key = po.Workspace
							}
							active := (key != "" && p.editProjectKey == key) || p.editWorkspace == po.Workspace
							chip := segmentedChip(c, pal, fmt.Sprintf("ws-pick-%d", i), name, active).Height(24)
							if chip.Clicked() {
								p.editProjectKey = key
								p.editWorkspace = po.Workspace
								p.workspacePickerOpen = false
							}
						}
					})
			}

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

	// 4. Inline Action Items / 录音待办 (ALWAYS visible so user can add, sync-to-todo & dispatch to chat! 1:1 MeetingsPage.tsx)
	openCnt := openActionCount(rec)
	ui.Column(c.Key("meetings-minutes-inline-actions")).
		FillWidth().
		Padding(14, 16).
		Gap(8).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
				if bmp := theme.UIIconBitmap("tasks"); bmp != nil {
					ui.Image(c, bmp).Size(16, 16).Fit(ui.Contain).Shrink(0)
				} else if svg := theme.Icon("tasks"); svg != nil {
					ui.Icon(c, svg).FontSize(14).TextColor(pal.Orange).Shrink(0)
				}
				ui.Text(c, fmt.Sprintf("行动项 / 录音待办 (%d 未完成 · 共 %d)", openCnt, len(rec.ActionItems))).
					FontSize(13).Bold().TextColor(pal.Ink).Grow(1)
				addInlineBtn := smallGhostButton(c, pal, "minutes-inline-add-act", "plus", "添加").Height(24).Padding(0, 8)
				if addInlineBtn.Clicked() {
					p.addingAction = !p.addingAction
				}
				allBtn := smallGhostButton(c, pal, "minutes-open-actions-tab", "", "管理全部 →").Height(24).Padding(0, 8)
				if allBtn.Clicked() {
					p.SetTab(TabActions)
				}
			})

			if p.addingAction {
				p.renderNewActionForm(c, pal, rec, "minutes-act")
			}

			if len(rec.ActionItems) == 0 && !p.addingAction {
				ui.Text(c, "暂无行动项，点击右上角「添加」或「生成纪要」自动提取。").FontSize(12).TextColor(pal.Subtle)
			} else if len(rec.ActionItems) > 0 {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for idx, it := range rec.ActionItems {
						it := it
						isDone := strings.EqualFold(strings.TrimSpace(it.Status), "done")
						isTracked := isActionTrackedInInbox(it)
						chkBg := pal.CardBg
						chkBorder := pal.BorderStrong
						if isDone {
							chkBg = pal.Emerald
							chkBorder = pal.Emerald
						}
						ui.Row(c.Key(fmt.Sprintf("minutes-inline-act-%d-%s", idx, it.ID))).
							FillWidth().
							Padding(7, 10).
							Gap(7).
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

								// Sync-to-Todo Inbox pill
								tBg := pal.WellBg
								tFg := pal.Muted
								if isTracked {
									tBg = pal.EmeraldSoft
									tFg = pal.Emerald
								}
								tPill := ui.Row(c.Key("minutes-inline-track-"+it.ID)).
									Height(20).
									Padding(0, 7).
									AlignItems(ui.Center).
									Radius(10).
									Background(tBg).
									Cursor(ui.CursorPointer).
									Label("纪要待办同步 " + it.Text).
									Tooltip("切换同步至个人待办收件箱").
									Shrink(0)
								tPill.Children(func() {
									ui.Text(c, actionTrackLabel(it)).FontSize(10).Bold().TextColor(tFg).NoWrap()
								})
								if tPill.Clicked() {
									p.toggleActionTrackInInboxAsync(it)
								}

								if it.Owner != "" {
									badgePill(c, pal, it.Owner, pal.BlueSoft, pal.Blue)
								}
								if it.DueDate != "" {
									badgePill(c, pal, it.DueDate, pal.AmberSoft, pal.Amber)
								}

								sendBtn := ui.Box(c.Key("minutes-inline-send-"+it.ID)).
									Size(24, 22).
									Radius(5).
									Center().
									Cursor(ui.CursorPointer).
									Label("派发行动项 " + it.Text).
									Tooltip("发送到 AI 对话协助跟进").
									Shrink(0)
								if sendBtn.Hovered() {
									sendBtn.Background(pal.WellBg)
								}
								sendBtn.Children(func() {
									if svg := theme.Icon("send"); svg != nil {
										ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Muted)
									}
								})
								if sendBtn.Clicked() {
									p.openDispatchToChatModal("行动项："+it.Text, buildActionDispatchPayload(rec.Title, it))
								}
							})
					}
				})
			}
		})

	// 5. Meeting Attachments Section (Images & Documents, 1:1 MeetingsPage.tsx:2003-2126)
	p.renderAttachmentsSection(c, pal, snap, rec)

	// 6. Structured Minutes Markdown Viewer / Inline Editor via ui/markdown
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
				copyMdBtn := smallGhostButton(c, pal, "minutes-md-copy-body", "copy", "复制正文").Height(26)
				if copyMdBtn.Clicked() {
					body := strings.TrimSpace(p.editMarkdown)
					if body == "" {
						body = strings.TrimSpace(rec.MinutesMarkdown)
					}
					if body != "" {
						c.WriteClipboard(body)
						p.pushToast("已复制会议纪要正文", state.ToastSuccess)
					}
				}
				toggleLabel := "编辑 Markdown"
				if p.minutesEditMode {
					toggleLabel = "预览 Markdown"
				}
				toggleBtn := smallGhostButton(c, pal, "minutes-toggle-md-edit", "edit", toggleLabel).Height(26)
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

	// 7. Bottom Finished-Session CTA Bar (1:1 MeetingsPage.tsx:2287)
	if !isRecordingState(snap.Recording.State) {
		ui.Row(c.Key("meetings-bottom-new-rec-dock")).
			FillWidth().
			Padding(10, 16).
			Gap(10).
			AlignItems(ui.Center).
			Radius(10).
			Background(pal.CardActive).
			Border(1, pal.Border).
			Children(func() {
				ui.Text(c, "正在浏览历史会议记录").FontSize(12).TextColor(pal.Muted).Grow(1)
				newRecBtn := primaryAccentButton(c, pal, "minutes-start-new-meeting-rec", "mic", "开始新会议录制", snap.RecordingBusy).Height(30)
				if !snap.RecordingBusy && newRecBtn.Clicked() {
					p.startNewMeetingRecordingAsync()
				}
			})
	}
}

func (p *Page) renderAttachmentsSection(c *ui.Context, pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	// Separate non-audio documents/images (audio files are also shown in waveform player, still downloadable/removable here)
	var imgAtts []api.MeetingAttachment
	var docAtts []api.MeetingAttachment
	for _, a := range rec.Attachments {
		if isImageAttachment(a) {
			imgAtts = append(imgAtts, a)
		} else {
			docAtts = append(docAtts, a)
		}
	}

	ui.Column(c.Key("meetings-attachments-card")).
		FillWidth().
		Padding(14, 16).
		Gap(10).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				if svg := theme.Icon("paperclip"); svg != nil {
					ui.Icon(c, svg).FontSize(14).TextColor(pal.Muted).Shrink(0)
				}
				lbl := "资料附件"
				if len(rec.Attachments) > 0 {
					lbl = fmt.Sprintf("资料附件 (%d)", len(rec.Attachments))
				}
				ui.Text(c, lbl).FontSize(13).Bold().TextColor(pal.Ink).Grow(1)

				upLbl := "添加附件"
				if snap.UploadingAttachments {
					upLbl = "上传中…"
				}
				upBtn := smallGhostButton(c, pal, "meetings-add-attachment-btn", "paperclip", upLbl).
					Height(26).
					Disabled(snap.UploadingAttachments)
				if !snap.UploadingAttachments && upBtn.Clicked() {
					p.uploadMeetingAttachmentsAsync(rec)
				}
			})

			if len(rec.Attachments) == 0 {
				emptyZone := ui.Row(c.Key("meetings-att-empty-zone")).
					FillWidth().
					Padding(10, 12).
					Gap(8).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Radius(8).
					Background(pal.WellBg).
					Border(1, pal.Border).
					Cursor(ui.CursorPointer).
					Label("点击上传会议资料附件")
				if emptyZone.Hovered() {
					emptyZone.Background(pal.CardHover).Border(1, pal.BorderStrong)
				}
				emptyZone.Children(func() {
					if svg := theme.Icon("paperclip"); svg != nil {
						ui.Icon(c, svg).FontSize(13).TextColor(pal.Muted)
					}
					ui.Text(c, "点击添加会议图片、PDF、Word / Excel / PPT 或录音等资料附件").
						FontSize(12).TextColor(pal.Muted)
				})
				if !snap.UploadingAttachments && emptyZone.Clicked() {
					p.uploadMeetingAttachmentsAsync(rec)
				}
			} else {
				if len(imgAtts) > 0 {
					ui.Row(c.Key("meetings-att-images")).FillWidth().Gap(8).Wrap().Children(func() {
						for idx, att := range imgAtts {
							att := att
							resolvedURL := att.URL
							if p.client != nil {
								resolvedURL = p.client.MeetingAudioURL(att.URL)
							}
							ui.Row(c.Key(fmt.Sprintf("att-img-%d-%s", idx, att.ID))).
								Padding(7, 10).
								Gap(8).
								AlignItems(ui.Center).
								Radius(8).
								Background(pal.CardActive).
								Border(1, pal.Border).
								Children(func() {
									badgePill(c, pal, "IMG", pal.VioletSoft, pal.Violet)
									nameHit := ui.Row(c.Key("att-img-preview-"+att.ID)).
										Cursor(ui.CursorPointer).
										Label("预览图片 " + att.Name)
									nameHit.Children(func() {
										ui.Text(c, att.Name).FontSize(12).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
									})
									if nameHit.Clicked() {
										if p.store != nil {
											imgs := make([]state.LightboxImage, 0, len(imgAtts))
											for _, ia := range imgAtts {
												u := ia.URL
												if p.client != nil {
													u = p.client.MeetingAudioURL(ia.URL)
												}
												imgs = append(imgs, state.LightboxImage{URL: u, Name: ia.Name, Caption: ia.Name})
											}
											p.store.OpenLightbox(imgs, idx)
										} else {
											p.openExternal(resolvedURL, c.Services())
										}
									}
									if sz := formatFileSize(att.SizeBytes); sz != "" {
										ui.Text(c, sz).FontSize(10.5).TextColor(pal.Subtle).NoWrap()
									}
									rmBtn := ui.Box(c.Key("att-rm-"+att.ID)).
										Size(20, 20).
										Radius(4).
										Center().
										Cursor(ui.CursorPointer).
										Label("删除附件 " + att.Name)
									if rmBtn.Hovered() {
										rmBtn.Background(pal.RedSoft)
									}
									rmBtn.Children(func() {
										if svg := theme.Icon("x"); svg != nil {
											ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
										}
									})
									if rmBtn.Clicked() {
										p.removeMeetingAttachmentAsync(rec, att.ID)
									}
								})
						}
					})
				}

				if len(docAtts) > 0 {
					ui.Row(c.Key("meetings-att-docs")).FillWidth().Gap(8).Wrap().Children(func() {
						for idx, att := range docAtts {
							att := att
							resolvedURL := att.URL
							if p.client != nil {
								resolvedURL = p.client.MeetingAudioURL(att.URL)
							}
							ui.Row(c.Key(fmt.Sprintf("att-doc-%d-%s", idx, att.ID))).
								Padding(7, 10).
								Gap(7).
								AlignItems(ui.Center).
								Radius(8).
								Background(pal.CardActive).
								Border(1, pal.Border).
								Children(func() {
									badgePill(c, pal, fileExtLabel(att.Name), pal.BlueSoft, pal.Blue)
									openHit := ui.Row(c.Key("att-doc-open-"+att.ID)).
										Cursor(ui.CursorPointer).
										Label("打开附件 " + att.Name)
									openHit.Children(func() {
										ui.Text(c, att.Name).FontSize(12).TextColor(pal.Ink).SingleLine().Ellipsis("…")
									})
									if openHit.Clicked() {
										p.openExternal(resolvedURL, c.Services())
									}
									if sz := formatFileSize(att.SizeBytes); sz != "" {
										ui.Text(c, sz).FontSize(10.5).TextColor(pal.Subtle).NoWrap()
									}
									rmBtn := ui.Box(c.Key("att-rm-"+att.ID)).
										Size(20, 20).
										Radius(4).
										Center().
										Cursor(ui.CursorPointer).
										Label("删除附件 " + att.Name)
									if rmBtn.Hovered() {
										rmBtn.Background(pal.RedSoft)
									}
									rmBtn.Children(func() {
										if svg := theme.Icon("x"); svg != nil {
											ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
										}
									})
									if rmBtn.Clicked() {
										p.removeMeetingAttachmentAsync(rec, att.ID)
									}
								})
						}
					})
				}
			}
		})
}

func (p *Page) exportMarkdownWithScope(c *ui.Context, rec api.MeetingRecord) {
	merged := p.mergedRecordForSave(rec)
	md := buildScopedExportMarkdown(merged, p.exportScope)
	fileName := meetingFileSafeName(merged.Title, merged.MeetingDate, ".md")
	saveFn := p.saveFileFn
	if saveFn == nil {
		saveFn = defaultSaveFile
	}
	if saved, _, err := saveFn("导出会议纪要为 Markdown", fileName, "md", []byte(md)); err == nil && saved {
		p.pushToast("已导出 Markdown 文件："+fileName, state.ToastSuccess)
		return
	}
	c.WriteClipboard(md)
	p.pushToast("已导出并复制 Markdown 会议纪要到剪贴板", state.ToastSuccess)
}

func (p *Page) uploadMeetingAttachmentsAsync(rec api.MeetingRecord) {
	if p.client == nil {
		p.pushToast("未连接后端服务，无法上传附件", state.ToastWarning)
		return
	}
	pickFn := p.pickAttachFilesFn
	if pickFn == nil {
		pickFn = defaultPickAttachmentFiles
	}
	base := p.mergedRecordForSave(rec)
	p.mu.Lock()
	if p.uploadingAttachments {
		p.mu.Unlock()
		return
	}
	p.uploadingAttachments = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		files, err := pickFn()
		if err != nil || len(files) == 0 {
			p.mu.Lock()
			p.uploadingAttachments = false
			p.mu.Unlock()
			if err != nil {
				p.pushToast("选择附件失败："+err.Error(), state.ToastWarning)
			}
			p.invalidate()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var added []api.MeetingAttachment
		for _, f := range files {
			if len(f.Data) == 0 {
				continue
			}
			mt := detectAttachmentMediaType(f.Name)
			up, upErr := p.client.UploadAttachment(ctx, f.Name, mt, f.Data)
			if upErr != nil {
				continue
			}
			added = append(added, api.MeetingAttachment{
				ID:        up.ID,
				Name:      up.Name,
				MediaType: up.MediaType,
				URL:       up.URL,
				SizeBytes: int64(len(f.Data)),
				CreatedAt: time.Now().UTC().Format(time.RFC3339),
			})
		}
		p.mu.Lock()
		p.uploadingAttachments = false
		p.mu.Unlock()

		if len(added) == 0 {
			p.pushToast("附件上传失败", state.ToastError)
			p.invalidate()
			return
		}
		base.Attachments = append(append([]api.MeetingAttachment(nil), base.Attachments...), added...)
		if saved, saveErr := p.client.SaveMeeting(ctx, base); saveErr == nil {
			base = saved
		}
		p.mu.Lock()
		p.upsertMeetingLocked(base)
		p.pendingSyncSelected = true
		p.autoSaveStatus = "saved"
		p.lastSavedAt = nowClockString()
		p.mu.Unlock()
		p.pushToast(fmt.Sprintf("已添加 %d 个会议附件", len(added)), state.ToastSuccess)
		p.invalidate()
	}()
}

func (p *Page) removeMeetingAttachmentAsync(rec api.MeetingRecord, attID string) {
	updated := p.mergedRecordForSave(rec)
	next := make([]api.MeetingAttachment, 0, len(updated.Attachments))
	for _, a := range updated.Attachments {
		if a.ID != attID {
			next = append(next, a)
		}
	}
	updated.Attachments = next
	p.saveCurrentMeetingAsync(updated)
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
		if inner, ok := res["triage"].(map[string]any); ok {
			for _, key := range []string{"summary", "reason", "recommendation", "message"} {
				if v, ok := inner[key]; ok {
					if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
						summaryText = s
						break
					}
				}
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
	out := cloneMeetingRecord(rec)
	if t := strings.TrimSpace(p.editTitle); t != "" {
		out.Title = t
	}
	if d := strings.TrimSpace(p.editDate); d != "" {
		out.MeetingDate = d
	}
	out.Participants = parseParticipantsCSV(p.editParticipants)
	out.ProjectKey = strings.TrimSpace(p.editProjectKey)
	out.Workspace = strings.TrimSpace(p.editWorkspace)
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
	if sec := parseTimestampSeconds(ts); sec > 0 {
		p.player.seekSeconds(sec)
	}
	p.SetTab(TabTranscript)
}

func (p *Page) createBlankMeetingDraftAsync(transcript string, autoSummarize bool) {
	title := strings.TrimSpace(p.blankTitle)
	if title == "" {
		title = "未命名会议 " + todayDateString()
	}
	raw := strings.TrimSpace(transcript)
	var segs []api.MeetingTranscriptSegment
	if raw != "" {
		segs = transcriptToSegments(raw)
	}
	rec := api.MeetingRecord{
		Title:       title,
		MeetingDate: todayDateString(),
		Transcript:  raw,
		Segments:    segs,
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
	p.autoSaveStatus = "saving"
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
			p.autoSaveStatus = "error"
		} else {
			p.upsertMeetingLocked(saved)
			p.pendingSelectID = saved.ID
			p.autoSaveStatus = "saved"
			p.lastSavedAt = nowClockString()
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("创建会议失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已创建会议「"+saved.Title+"」", state.ToastSuccess)
			if autoSummarize && raw != "" {
				p.summarizeMeetingOptsAsync(saved, false, true, false)
			}
		}
		p.invalidate()
	}()
}

func (p *Page) saveCurrentMeetingAsync(rec api.MeetingRecord) {
	updated := p.mergedRecordForSave(rec)
	// Preserve caller's explicit slices/flags if they modified Segments, ActionItems, Attachments, Completed directly on rec.
	updated.Segments = rec.Segments
	if len(rec.Segments) > 0 {
		updated.Transcript = segmentsToTimestampedTranscript(rec.Segments, "", 0)
	}
	updated.ActionItems = rec.ActionItems
	updated.Attachments = rec.Attachments
	updated.Completed = rec.Completed
	p.persistMeetingRecordAsync(updated)
}

// persistMeetingRecordAsync persists an already-built MeetingRecord safely from any goroutine
// without touching UI-thread form fields.
func (p *Page) persistMeetingRecordAsync(updated api.MeetingRecord) {
	if p.client == nil {
		p.mu.Lock()
		p.upsertMeetingLocked(updated)
		p.pendingSyncSelected = true
		p.autoSaveStatus = "saved"
		p.lastSavedAt = nowClockString()
		p.mu.Unlock()
		p.pushToast("已保存会议内容", state.ToastSuccess)
		p.invalidate()
		return
	}

	p.mu.Lock()
	p.savingMeeting = true
	p.autoSaveStatus = "saving"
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
			p.autoSaveStatus = "error"
		} else {
			p.upsertMeetingLocked(saved)
			p.pendingSyncSelected = true
			p.autoSaveStatus = "saved"
			p.lastSavedAt = nowClockString()
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存会议失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("会议纪要已保存", state.ToastSuccess)
			p.refreshActionItemsAsync()
		}
		p.invalidate()
	}()
}

func (p *Page) summarizeMeetingAsync(rec api.MeetingRecord) {
	merged := p.mergedRecordForSave(rec)
	p.summarizeMeetingOptsAsync(merged, false, false, false)
}

func (p *Page) summarizeMeetingOptsAsync(merged api.MeetingRecord, incremental, isFinalFull, silentError bool) {
	if p.client == nil {
		return
	}
	p.mu.RLock()
	style := p.syncedSummaryStyle
	if style == "" {
		style = p.settings.SummaryStyle
	}
	p.mu.RUnlock()

	tr := effectiveTranscript(merged)
	req := api.MeetingSummarizeRequest{
		Title:               merged.Title,
		MeetingDate:         merged.MeetingDate,
		Participants:        merged.Participants,
		Transcript:          tr,
		ExtraNotes:          merged.Summary,
		Mode:                "llm",
		SummaryStyle:        style,
		Incremental:         incremental,
		PreviousActionItems: merged.ActionItems,
		Force:               !incremental,
	}
	if incremental {
		req.NewTranscript = tr
		req.PreviousSummary = merged.Summary
		req.PreviousTopics = merged.Topics
		req.PreviousDecisions = merged.Decisions
		req.PreviousRisks = merged.Risks
	}

	p.mu.Lock()
	if p.summarizing {
		p.mu.Unlock()
		return
	}
	p.summarizing = true
	if isFinalFull {
		p.finalizingSummary = true
	}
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
			p.finalizingSummary = false
			if !silentError {
				p.lastError = "生成会议纪要失败：" + err.Error()
			}
			p.mu.Unlock()
			if !silentError {
				p.pushToast("生成纪要失败："+err.Error(), state.ToastError)
			}
			p.invalidate()
			return
		}
		if res.SkippedNoop {
			p.mu.Lock()
			p.summarizing = false
			p.finalizingSummary = false
			p.lastSyncedAt = nowClockString()
			p.mu.Unlock()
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
		if !incremental {
			done := true
			next.Completed = &done
		}

		if saved, saveErr := p.client.SaveMeeting(ctx, next); saveErr == nil {
			next = saved
		}

		p.mu.Lock()
		p.summarizing = false
		p.finalizingSummary = false
		p.lastSyncedAt = nowClockString()
		p.autoSaveStatus = "saved"
		p.lastSavedAt = nowClockString()
		p.upsertMeetingLocked(next)
		p.pendingSyncSelected = true
		p.mu.Unlock()
		if isFinalFull {
			p.pushToast("已完成会议整体总结并自动保存", state.ToastSuccess)
		} else if !incremental {
			p.pushToast("已生成结构化会议纪要与决策", state.ToastSuccess)
		}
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
