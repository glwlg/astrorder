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

// renderBlankWelcomeView renders State A: the airy centered zen launch canvas
// matching original MeetingsPage.tsx:967-1160.
func (p *Page) renderBlankWelcomeView(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	recordingActive := isRecordingState(snap.Recording.State)
	onlineCompanions := len(snap.Companions)

	activeSrcLabel := "本机 WASAPI"
	if p.selectedCompanionID != "" && p.selectedCompanionID != "local" {
		for _, comp := range snap.Companions {
			if comp.ID == p.selectedCompanionID {
				activeSrcLabel = "远程 · " + comp.Name
				break
			}
		}
	}

	asrState := strings.ToLower(strings.TrimSpace(snap.LocalVoicePlugin.State))
	asrRunning := asrState == "ready" || asrState == "running"
	asrStarting := asrState == "installing" || asrState == "starting"

	ui.Column(c.Key("meetings-blank-welcome")).
		FillWidth().
		MaxWidth(580).
		Gap(20).
		Children(func() {
			// Quiet Date & Readiness Whisper Line
			ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, formatReadableDate(todayDateString())).FontSize(12).TextColor(pal.Subtle)
				ui.Text(c, "·").FontSize(12).TextColor(pal.Subtle)
				readyText := "准备就绪"
				if asrRunning {
					readyText = "离线转写就绪"
				} else if asrStarting {
					readyText = "本地语音引擎加载中…"
				}
				ui.Text(c, readyText).FontSize(12).TextColor(pal.Muted)
			})

			// Large Borderless Editorial Title Input (1:1 MeetingsPage.tsx .mtg-blank-title)
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.TextInput(c.Key("meetings-blank-title-input"), &p.blankTitle).
					Placeholder("未命名会议").
					FontSize(26).
					Bold().
					TextColor(pal.Ink).
					PlaceholderColor(pal.Subtle).
					Background(ui.Transparent).
					Border(0, ui.Transparent).
					Padding(2, 0).
					FillWidth()
				ui.Divider(c).Background(pal.Border)
			})

			// Centered Tactile Launch Hero: 68px Circular Mic Orb + Clean Subtitle
			ui.Column(c.Key("meetings-blank-launch-hero")).
				FillWidth().
				Padding(24, 16, 16, 16).
				Gap(14).
				AlignItems(ui.Center).
				Children(func() {
					orbBg := pal.Orange
					if recordingActive {
						orbBg = pal.Red
					}
					orbBtn := ui.Box(c.Key("welcome-mic-orb")).
						Size(68, 68).
						Radius(34).
						Background(orbBg).
						Shadow(0, 10, 26, -4, ui.RGBA(217, 83, 30, 0.36)).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("开始实时录制")
					if orbBtn.Hovered() {
						orbBtn.Shadow(0, 14, 30, -4, ui.RGBA(217, 83, 30, 0.48))
					}
					orbBtn.Children(func() {
						ic := "mic"
						if recordingActive {
							ic = "stop"
						}
						if svg := theme.Icon(ic); svg != nil {
							ui.Icon(c, svg).FontSize(26).TextColor(ui.Hex("#FFFFFF"))
						}
					})
					if !snap.RecordingBusy && orbBtn.Clicked() {
						if recordingActive {
							p.stopRecordingAsync()
						} else {
							p.startRecordingAsync()
						}
					}

					ui.Column(c).Gap(5).AlignItems(ui.Center).Children(func() {
						ctaLabel := "点击开始实时录制"
						if recordingActive {
							ctaLabel = "正在录制 · 点击结束"
						}
						ctaHit := ui.Row(c.Key("welcome-start-rec")).
							Cursor(ui.CursorPointer).
							Label("开始录音").
							AlignItems(ui.Center)
						ctaHit.Children(func() {
							ui.Text(c, ctaLabel).FontSize(15).Bold().TextColor(pal.Ink)
						})
						if !snap.RecordingBusy && ctaHit.Clicked() {
							if recordingActive {
								p.stopRecordingAsync()
							} else {
								p.startRecordingAsync()
							}
						}
						ui.Text(c, activeSrcLabel+" · "+captureModeLabel(p.captureMode)+" · 全局快捷键 Ctrl+Alt+R").
							FontSize(12).
							TextColor(pal.Muted)
					})

					// Inline Capture Mode Switcher + Remote Source Chips (compact, calm)
					ui.Row(c.Key("welcome-mode-strip")).
						Padding(3).
						Gap(2).
						AlignItems(ui.Center).
						Radius(8).
						Background(pal.WellBg).
						Border(1, pal.Border).
						Children(func() {
							modes := []struct {
								id, label string
							}{
								{CaptureDual, "双轨采音"},
								{CaptureSystem, "仅系统声"},
								{CaptureMic, "仅麦克风"},
							}
							for _, m := range modes {
								m := m
								act := p.captureMode == m.id
								bg := ui.Transparent
								fg := pal.Muted
								if act {
									bg = pal.CardBg
									fg = pal.Ink
								}
								mBtn := ui.Row(c.Key("welcome-mode-"+m.id)).
									Height(24).
									Padding(0, 10).
									AlignItems(ui.Center).
									Radius(6).
									Background(bg).
									Cursor(ui.CursorPointer).
									Label(m.label).
									Shrink(0)
								mBtn.Children(func() {
									t := ui.Text(c, m.label).FontSize(11.5).TextColor(fg).NoWrap()
									if act {
										t.Bold()
									}
								})
								if mBtn.Clicked() {
									p.captureMode = m.id
								}
							}
						})

					// Remote companion source chips ONLY when companions are online
					if onlineCompanions > 0 {
						ui.Row(c.Key("welcome-audio-sources")).Gap(6).AlignItems(ui.Center).Wrap().Justify(ui.Center).Children(func() {
							localAct := p.selectedCompanionID == "" || p.selectedCompanionID == "local"
							localChip := segmentedChip(c, pal, "welcome-src-local", "本机 WASAPI", localAct).Height(24)
							if localChip.Clicked() {
								p.selectedCompanionID = "local"
							}
							for _, comp := range snap.Companions {
								comp := comp
								chip := segmentedChip(c, pal, "welcome-src-"+comp.ID, "远程 · "+comp.Name, p.selectedCompanionID == comp.ID).Height(24)
								if chip.Clicked() {
									p.selectedCompanionID = comp.ID
								}
							}
						})
					}

					// Subtle inline tool links: Remote Audio Companion · Import Audio · Paste Transcript · Blank Draft
					ui.Row(c.Key("welcome-tool-links")).
						Padding(8, 0, 0, 0).
						Gap(14).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Wrap().
						Children(func() {
							compBtn := ui.Row(c.Key("welcome-companion-btn")).
								Height(28).
								Padding(0, 9).
								Gap(5).
								AlignItems(ui.Center).
								Radius(7).
								Cursor(ui.CursorPointer).
								Label("打开远程音频伴侣").
								Shrink(0)
							if compBtn.Hovered() {
								compBtn.Background(pal.CardHover)
							}
							compBtn.Children(func() {
								icCol := pal.Muted
								if onlineCompanions > 0 {
									icCol = pal.Emerald
								}
								if svg := theme.Icon("wifi"); svg != nil {
									ui.Icon(c, svg).FontSize(13).TextColor(icCol)
								}
								ui.Text(c, "远程音频伴侣").FontSize(12).TextColor(pal.Muted).NoWrap()
								if onlineCompanions > 0 {
									badgePill(c, pal, fmt.Sprintf("%d 在线", onlineCompanions), pal.EmeraldSoft, pal.Emerald)
								}
							})
							if compBtn.Clicked() {
								p.OpenCompanionModal()
							}

							impLbl := "导入本地录音"
							if snap.TranscribingFile {
								impLbl = "转写中…"
							}
							impBtn := ui.Row(c.Key("welcome-import-audio")).
								Height(28).
								Padding(0, 9).
								Gap(5).
								AlignItems(ui.Center).
								Radius(7).
								Cursor(ui.CursorPointer).
								Disabled(snap.TranscribingFile || recordingActive).
								Label(impLbl).
								Shrink(0)
							if !(snap.TranscribingFile || recordingActive) && impBtn.Hovered() {
								impBtn.Background(pal.CardHover)
							}
							impBtn.Children(func() {
								if svg := theme.Icon("upload"); svg != nil {
									ui.Icon(c, svg).FontSize(13).TextColor(pal.Muted)
								}
								ui.Text(c, impLbl).FontSize(12).TextColor(pal.Muted).NoWrap()
							})
							if !snap.TranscribingFile && !recordingActive && impBtn.Clicked() {
								p.importAudioFileAsync(nil)
							}

							pasteBtn := ui.Row(c.Key("welcome-toggle-paste")).
								Height(28).
								Padding(0, 9).
								Gap(5).
								AlignItems(ui.Center).
								Radius(7).
								Cursor(ui.CursorPointer).
								Label("粘贴会议记录").
								Shrink(0)
							if pasteBtn.Hovered() {
								pasteBtn.Background(pal.CardHover)
							}
							pasteBtn.Children(func() {
								if svg := theme.Icon("file"); svg != nil {
									ui.Icon(c, svg).FontSize(13).TextColor(pal.Muted)
								}
								ui.Text(c, "粘贴文字记录").FontSize(12).TextColor(pal.Muted).NoWrap()
							})
							if pasteBtn.Clicked() {
								p.blankPasteMode = !p.blankPasteMode
							}

							draftBtn := ui.Row(c.Key("welcome-create-draft")).
								Height(28).
								Padding(0, 9).
								Gap(5).
								AlignItems(ui.Center).
								Radius(7).
								Cursor(ui.CursorPointer).
								Label("保存空白草稿").
								Shrink(0)
							if draftBtn.Hovered() {
								draftBtn.Background(pal.CardHover)
							}
							draftBtn.Children(func() {
								if svg := theme.Icon("plus"); svg != nil {
									ui.Icon(c, svg).FontSize(13).TextColor(pal.Muted)
								}
								ui.Text(c, "空白文档").FontSize(12).TextColor(pal.Muted).NoWrap()
							})
							if draftBtn.Clicked() {
								p.createBlankMeetingDraftAsync("", false)
							}
						})

					// Quiet Local ASR Not-Running Callout
					if !asrRunning && p.client != nil {
						ui.Row(c.Key("welcome-asr-callout")).
							Padding(7, 12).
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
								theme.StatusDot(c, dotCol, 6.5)
								ui.Text(c, msg).FontSize(11.5).TextColor(pal.Muted)
								if !asrStarting {
									bootBtn := smallGhostButton(c, pal, "welcome-boot-asr", "bolt", "立即启动").Height(22).Padding(0, 8)
									if bootBtn.Clicked() {
										p.togglePluginAsync("local-voice", true)
									}
								}
							})
					}
				})

			// Optional Paste Transcript Panel
			if p.blankPasteMode {
				ui.Column(c.Key("meetings-blank-paste-panel")).
					FillWidth().
					Padding(14, 16).
					Gap(10).
					Radius(10).
					Background(pal.SidebarBg).
					Border(1, pal.Border).
					Children(func() {
						ui.Text(c, "粘贴会议转写文本或笔记，立即解析时间轴并提炼纪要").FontSize(12).Bold().TextColor(pal.Ink)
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

// renderDualPaneStudio renders State B: true full-height independent dual-pane editorial studio
// (Left 36% soft flowing transcript timeline + Right 64% calm borderless editorial document paper),
// with ZERO outer scrolling! Matches original MeetingsPage.tsx .mtg-dual-stage 1:1.
func (p *Page) renderDualPaneStudio(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	isLiveDraft := false
	var rec api.MeetingRecord
	if selected != nil {
		rec = *selected
	} else {
		isLiveDraft = true
		liveTitle := strings.TrimSpace(p.blankTitle)
		if liveTitle == "" {
			liveTitle = strings.TrimSpace(snap.Recording.Title)
		}
		if liveTitle == "" {
			liveTitle = "未命名会议"
		}
		liveSegs := nativeRecordingToSegments(snap.Recording.Segments)
		rec = api.MeetingRecord{
			ID:              snap.Recording.MeetingID,
			Title:           liveTitle,
			MeetingDate:     todayDateString(),
			DurationSeconds: maxRecordingDuration(snap.Recording, liveSegs),
			Segments:        liveSegs,
			Transcript:      segmentsToTimestampedTranscript(liveSegs, snap.Recording.LiveText, snap.Recording.LiveStartSec),
		}
		if p.editTitle == "" {
			p.editTitle = liveTitle
		}
		if p.editDate == "" {
			p.editDate = todayDateString()
		}
	}

	availW, _ := c.Size()
	showSplit := availW == 0 || availW >= 960
	leftW := float32(380)
	if availW > 0 {
		stageW := availW
		if !p.sidebarCollapsed {
			stageW -= 248
		}
		calc := stageW * 0.37
		if calc < 320 {
			calc = 320
		}
		if calc > 420 {
			calc = 420
		}
		leftW = calc
	}

	if showSplit {
		ui.Row(c.Key("meetings-dual-studio")).
			Fill().
			MinHeight(0).
			Children(func() {
				// Left 37%: Independent full-height flowing transcript timeline column
				p.renderDualPaneTranscriptCol(c, pal, snap, rec, isLiveDraft, leftW)
				// Right 63%: Independent full-height editorial document paper
				p.renderDualPaneEditorCol(c, pal, snap, rec, isLiveDraft)
			})
	} else {
		// Narrow window: full-height editorial paper (user can switch to "转写原文" underline tab or full-screen transcript)
		p.renderDualPaneEditorCol(c, pal, snap, rec, isLiveDraft)
	}
}

func (p *Page) renderDualPaneTranscriptCol(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	rec api.MeetingRecord,
	isLiveDraft bool,
	width float32,
) {
	var recPtr *api.MeetingRecord
	if !isLiveDraft {
		recPtr = &rec
	}
	segs, rawFallback, showLive := p.combinedSegmentsFor(snap, recPtr)
	buckets := buildSpeakerBuckets(segs)
	suggestions := p.speakerSuggestionsFor(snap, recPtr, segs)
	vpReady := strings.EqualFold(strings.TrimSpace(snap.VoiceprintPlugin.State), "ready")
	hasAudio := !isLiveDraft && len(audioAttachmentsOf(rec)) > 0

	// Collapse >6 single-segment anonymous speakers into a clean expandable chip (1:1 MeetingsPage.tsx)
	var visibleBuckets []speakerBucket
	hiddenSingletons := 0
	anonSingletons := 0
	for _, b := range buckets {
		if b.IsGeneric && b.Count == 1 && b.Key != p.transcriptSpeakerFilt {
			anonSingletons++
		}
	}
	for _, b := range buckets {
		if !p.showAllSingletons && anonSingletons > 6 && b.IsGeneric && b.Count == 1 && b.Key != p.transcriptSpeakerFilt {
			hiddenSingletons++
			continue
		}
		visibleBuckets = append(visibleBuckets, b)
	}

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

	ui.Column(c.Key("meetings-studio-transcript-col")).
		Width(width).
		FillHeight().
		MinHeight(0).
		Background(pal.SidebarBg).
		BorderWidth(0, 1, 0, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Fixed 42px Left Column Header
			ui.Row(c.Key("inline-transcript-header")).
				FillWidth().
				Height(42).
				Padding(0, 14).
				Gap(6).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					if showLive {
						theme.StatusDot(c, pal.Red, 6.5)
						ui.Text(c, "实时转写").FontSize(12.5).Bold().TextColor(pal.Ink).NoWrap()
					} else {
						if svg := theme.Icon("mic"); svg != nil {
							ui.Icon(c, svg).FontSize(13).TextColor(pal.Muted).Shrink(0)
						}
						ui.Text(c, "转写时间轴").FontSize(12.5).Bold().TextColor(pal.Ink).NoWrap()
					}
					if len(segs) > 0 {
						ui.Text(c, fmt.Sprintf("%d", len(segs))).Font("monospace").FontSize(11).TextColor(pal.Subtle).NoWrap()
					}

					ui.Spacer(c)

					if showLive {
						folBtn := ui.Row(c.Key("inline-follow-toggle")).
							Height(22).
							Padding(0, 7).
							AlignItems(ui.Center).
							Radius(5).
							Background(func() ui.Color {
								if p.followScroll {
									return pal.OrangeSoft
								}
								return ui.Transparent
							}()).
							Cursor(ui.CursorPointer).
							Label("跟随最新").
							Shrink(0)
						folBtn.Children(func() {
							col := pal.Subtle
							if p.followScroll {
								col = pal.Orange
							}
							ui.Text(c, "跟随最新").FontSize(11).TextColor(col).NoWrap()
						})
						if folBtn.Clicked() {
							p.followScroll = !p.followScroll
						}
					}

					vpLabel := fmt.Sprintf("声纹库 (%d)", len(snap.SpeakerProfiles))
					vpBtn := ui.Row(c.Key("inline-open-voiceprints")).
						Height(22).
						Padding(0, 6).
						Gap(4).
						AlignItems(ui.Center).
						Radius(5).
						Cursor(ui.CursorPointer).
						Label(vpLabel).
						Tooltip("管理已录入的本地声纹档案与声纹识别引擎").
						Shrink(0)
					if vpBtn.Hovered() {
						vpBtn.Background(pal.CardHover)
					}
					vpBtn.Children(func() {
						ui.Text(c, vpLabel).FontSize(11).TextColor(pal.Muted).NoWrap()
					})
					if vpBtn.Clicked() {
						p.SetTab(TabSettings)
					}

					fullBtn := ui.Row(c.Key("inline-open-full-transcript")).
						Height(22).
						Padding(0, 6).
						AlignItems(ui.Center).
						Radius(5).
						Cursor(ui.CursorPointer).
						Label("实时转写").
						Tooltip("展开全屏转写搜索与校对视图").
						Shrink(0)
					if fullBtn.Hovered() {
						fullBtn.Background(pal.CardHover)
					}
					fullBtn.Children(func() {
						ui.Text(c, "全屏 →").FontSize(11).TextColor(pal.Subtle).NoWrap()
					})
					if fullBtn.Clicked() {
						p.SetTab(TabTranscript)
					}
				})

			// Compact Speaker Filter & Batch Rename Strip (only when speakers exist)
			if len(buckets) > 0 {
				ui.Column(c.Key("inline-speaker-bar-"+rec.ID)).
					FillWidth().
					Padding(8, 12).
					Gap(6).
					BorderWidth(0, 0, 1, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						ui.Row(c.Key("inline-speaker-chips-"+rec.ID)).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
							allChip := segmentedChip(c, pal, "inline-spk-all", fmt.Sprintf("全部 · %d", len(segs)), p.transcriptSpeakerFilt == "").Height(21).Padding(0, 7)
							if allChip.Clicked() {
								p.transcriptSpeakerFilt = ""
								p.speakerBatchRename = ""
								p.speakerBatchSaveVp = false
							}
							for i, b := range visibleBuckets {
								b := b
								isActive := p.transcriptSpeakerFilt == b.Key
								plainLbl := fmt.Sprintf("%s · %d", b.Label, b.Count)
								accLbl := plainLbl
								if b.HasVP {
									accLbl = "● " + plainLbl
								}
								bg := pal.CardBg
								fg := pal.Muted
								border := pal.Border
								if isActive {
									bg = pal.OrangeSoft
									fg = pal.Orange
									border = pal.Orange
								}
								chip := ui.Row(c.Key(fmt.Sprintf("inline-spk-filter-%d", i))).
									Height(21).
									Padding(0, 7).
									Gap(4).
									AlignItems(ui.Center).
									Radius(6).
									Background(bg).
									Border(1, border).
									Label(accLbl).
									Tooltip("点击筛选该发言人并可批量改名或记住声纹").
									Cursor(ui.CursorPointer).
									Shrink(0)
								if !isActive && chip.Hovered() {
									chip.Background(pal.CardHover).Border(1, pal.BorderStrong)
								}
								chip.Children(func() {
									if b.HasVP {
										theme.StatusDot(c, pal.Emerald, 5)
									}
									t := ui.Text(c, plainLbl).FontSize(11).TextColor(fg).NoWrap()
									if isActive {
										t.Bold()
									}
								})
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
							if hiddenSingletons > 0 {
								moreBtn := segmentedChip(c, pal, "inline-spk-more", fmt.Sprintf("+%d 匿名", hiddenSingletons), false).Height(21).Padding(0, 7)
								if moreBtn.Clicked() {
									p.showAllSingletons = true
								}
							} else if p.showAllSingletons && anonSingletons > 6 {
								lessBtn := segmentedChip(c, pal, "inline-spk-less", "收起匿名", false).Height(21).Padding(0, 7)
								if lessBtn.Clicked() {
									p.showAllSingletons = false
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
								Background(pal.CardBg).
								Border(1, pal.Border).
								Children(func() {
									ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
										batchIn := ui.TextInput(c.Key("inline-batch-rename-input"), &p.speakerBatchRename).
											Placeholder("批量改名「" + activeBucket.Label + "」…").
											FontSize(11.5).
											Height(26).
											Grow(1).
											MinWidth(80)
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
											p.batchReplaceSpeakerInMeeting(recPtr, *activeBucket, nextName, saveVp, firstSegID)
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
												p.batchReplaceSpeakerInMeeting(recPtr, *activeBucket, "", false, "")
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

			// Independent Full-Height Borderless Flowing Transcript Scroll
			ui.Scroll(c.Key("inline-transcript-scroll-"+rec.ID)).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).
						FillWidth().
						Padding(8, 8, 84, 8).
						Gap(2).
						Children(func() {
							if len(filtered) == 0 && (!showLive || strings.TrimSpace(snap.Recording.LiveText) == "") {
								ui.Column(c).FillWidth().Padding(28, 12).Gap(6).AlignItems(ui.Center).Children(func() {
									if rawFallback != "" {
										ui.Text(c, rawFallback).FontSize(12.5).LineHeight(1.65).TextColor(pal.Muted).Wrap()
									} else if showLive {
										ui.Text(c, "正在聆听音频流，语音识别结果将实时流式呈现…").FontSize(12).TextColor(pal.Subtle).Wrap()
									} else {
										ui.Text(c, "暂无转写片段，可在下方直接补充会议笔记。").FontSize(12).TextColor(pal.Subtle).Wrap()
									}
								})
								return
							}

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
								isEditingText := p.editingSegID != "" && p.editingSegID == seg.ID

								rowBg := ui.Transparent
								if highlighted || isEditingSpeaker || isEditingText {
									rowBg = pal.OrangeSoft
								} else if seg.Bookmarked {
									rowBg = pal.AmberSoft
								}

								row := ui.Row(c.Key(fmt.Sprintf("inline-seg-%d-%s", idx, key))).
									FillWidth().
									Padding(7, 8, 7, 6).
									Gap(8).
									AlignItems(ui.Stretch).
									Radius(7).
									Background(rowBg)
								rowHovered := row.Hovered()
								if !highlighted && !isEditingSpeaker && !isEditingText && !seg.Bookmarked && rowHovered {
									row.Background(pal.CardHover)
								}

								row.Children(func() {
									// Subtle 2px left status accent bar (bookmark / highlight only)
									barCol := ui.Transparent
									if highlighted {
										barCol = pal.Orange
									} else if seg.Bookmarked {
										barCol = pal.Amber
									}
									ui.Box(c).Width(2).Radius(1).Background(barCol).Shrink(0)

									// Clean muted monospace timestamp column (NO noisy dark LCD pill!)
									tsHit := ui.Box(c.Key("inline-seg-ts-"+key)).
										Width(38).
										Padding(2, 0, 0, 0).
										Cursor(ui.CursorPointer).
										Label("预览定位 " + ts).
										Tooltip(func() string {
											if hasAudio {
												return "点击定位音频进度至 " + ts
											}
											return "点击高亮该片段 " + ts
										}()).
										Shrink(0)
									tsHit.Children(func() {
										tsCol := pal.Subtle
										if highlighted || tsHit.Hovered() {
											tsCol = pal.Orange
										}
										ui.Text(c, ts).Font("monospace").FontSize(11).TextColor(tsCol).NoWrap()
									})
									if tsHit.Clicked() {
										p.highlightedSegmentID = seg.ID
										if hasAudio {
											p.player.seekSeconds(seg.Seconds)
											p.pushToast("已定位音频至 "+ts, state.ToastInfo)
										}
									}

									// Flowing utterance column: inline speaker header + clean text
									ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
										ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
											if isEditingSpeaker {
												badgePill(c, pal, "修改发言人 / 记声纹", pal.Orange, ui.Hex("#FFFFFF"))
											} else if seg.Kind == "note" {
												badgePill(c, pal, "笔记", pal.VioletSoft, pal.Violet)
											} else {
												spk := strings.TrimSpace(seg.Speaker)
												displaySpk := spk
												if displaySpk == "" {
													displaySpk = "标记发言人"
												}
												spkCol := speakerToneColor(spk, snap.Settings.OwnerName, pal)
												if spk == "" {
													spkCol = pal.Subtle
												}
												spkTip := "点击修改发言人、批量替换或记住声纹"
												if seg.ProfileID != "" {
													spkTip = "已匹配本地声纹库 · 点击可修改发言人或批量替换"
												}
												spkBtn := ui.Row(c.Key("inline-seg-spk-"+key)).
													Height(20).
													Padding(0, 5, 0, 2).
													Gap(4).
													AlignItems(ui.Center).
													Radius(4).
													Cursor(ui.CursorPointer).
													Label("修改发言人 " + displaySpk).
													Tooltip(spkTip).
													Shrink(1).
													MinWidth(0)
												if spkBtn.Hovered() {
													spkBtn.Background(pal.CardBg)
												}
												spkBtn.Children(func() {
													if seg.ProfileID != "" {
														theme.StatusDot(c, pal.Emerald, 5)
													}
													ui.Text(c, displaySpk).FontSize(11.5).Bold().TextColor(spkCol).SingleLine().Ellipsis("…")
													if spkBtn.Hovered() {
														if svg := theme.Icon("edit"); svg != nil {
															ui.Icon(c, svg).FontSize(9.5).TextColor(pal.Orange).Shrink(0)
														}
													}
												})
												if spkBtn.Clicked() {
													p.startEditingSpeaker(seg)
												}
											}

											ui.Spacer(c)

											// Subtle hover-only text edit & pin bookmark icons (always visible if bookmarked)
											if !isLiveDraft && !isEditingText && rowHovered {
												editBtn := ui.Box(c.Key("inline-seg-edit-"+key)).
													Size(20, 18).
													Radius(4).
													Center().
													Cursor(ui.CursorPointer).
													Label("编辑片段 " + ts).
													Tooltip("修正转写文字").
													Shrink(0)
												if editBtn.Hovered() {
													editBtn.Background(pal.WellBg)
												}
												editBtn.Children(func() {
													if svg := theme.Icon("edit"); svg != nil {
														ui.Icon(c, svg).FontSize(10.5).TextColor(pal.Muted)
													}
												})
												if editBtn.Clicked() {
													p.editingSegID = seg.ID
													p.editingSegText = seg.Text
													p.editingSpeakerSegID = ""
												}
											}

											if !isLiveDraft && (rowHovered || seg.Bookmarked) {
												bmIcon := ui.Box(c.Key(fmt.Sprintf("inline-seg-bm-%d-%s", idx, key))).
													Size(20, 18).
													Radius(4).
													Center().
													Cursor(ui.CursorPointer).
													Label("快捷标记重点 " + ts).
													Tooltip("标记或取消重点片段").
													Shrink(0)
												if bmIcon.Hovered() {
													bmIcon.Background(pal.AmberSoft)
												}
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
											}
										})

										if isEditingSpeaker {
											p.renderInlineSpeakerEditor(c, pal, snap, recPtr, seg, suggestions, vpReady, "inline-"+key)
										}

										if isEditingText && !isLiveDraft {
											ui.Column(c.Key("inline-seg-editbox-"+key)).FillWidth().Gap(5).Children(func() {
												ui.TextArea(c.Key("inline-seg-editinput-"+key), &p.editingSegText).
													Lines(2, 5).
													FontSize(12.5).
													FillWidth()
												ui.Row(c).FillWidth().Gap(5).Justify(ui.End).Children(func() {
													cancelBtn := smallGhostButton(c, pal, "inline-seg-edit-cancel-"+key, "", "取消").Height(24).Padding(0, 8)
													if cancelBtn.Clicked() {
														p.editingSegID = ""
													}
													saveBtn := primaryAccentButton(c, pal, "inline-seg-edit-save-"+key, "check", "保存转写", strings.TrimSpace(p.editingSegText) == "").Height(24).Padding(0, 8)
													if strings.TrimSpace(p.editingSegText) != "" && saveBtn.Clicked() {
														nextTxt := strings.TrimSpace(p.editingSegText)
														p.editingSegID = ""
														p.updateSegmentText(rec, seg.ID, nextTxt)
													}
												})
											})
										} else {
											txtBox := ui.Box(c.Key("inline-seg-txt-"+key)).FillWidth()
											txtBox.Children(func() {
												ui.Text(c, seg.Text).FontSize(13).LineHeight(1.65).TextColor(pal.Ink).Wrap()
											})
											if !isEditingSpeaker && txtBox.Clicked() {
												p.highlightedSegmentID = seg.ID
												if hasAudio {
													p.player.seekSeconds(seg.Seconds)
													p.pushToast("已定位音频至 "+ts, state.ToastInfo)
												}
											}
										}
									})
								})
							}

							// Live streaming partial utterance (subtle left orange pulse bar, zero heavy box)
							if showLive && strings.TrimSpace(snap.Recording.LiveText) != "" {
								ui.Row(c.Key("inline-live-partial")).
									FillWidth().
									Padding(8, 8, 8, 6).
									Gap(8).
									AlignItems(ui.Stretch).
									Radius(7).
									Background(pal.OrangeSoft).
									Children(func() {
										ui.Box(c).Width(2).Radius(1).Background(pal.Orange).Shrink(0)
										ui.Text(c, formatClock(snap.Recording.LiveStartSec)).
											Font("monospace").
											FontSize(11).
											TextColor(pal.Orange).
											Width(38).
											Shrink(0)
										ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
											ui.Text(c, "实时识别中…").FontSize(11).Bold().TextColor(pal.Orange)
											ui.Text(c, snap.Recording.LiveText).FontSize(13).LineHeight(1.6).TextColor(pal.Ink).Wrap()
										})
									})
							}
						})
				})

			// Compact Noosphere Whispers strip (pinned quietly above quick note when present)
			if len(snap.Whispers) > 0 {
				ui.Box(c).FillWidth().Padding(6, 10).BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Shrink(0).Children(func() {
					p.renderWhispersCard(c, pal, snap.Whispers, recPtr)
				})
			}

			// Pinned Bottom Quick-Note Composer (1:1 MeetingsPage.tsx:1507)
			if !isLiveDraft {
				ui.Box(c.Key("inline-quick-note-wrap")).
					FillWidth().
					Padding(8, 12).
					Background(pal.SidebarBg).
					BorderWidth(1, 0, 0, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						p.renderQuickNoteComposer(c, pal, snap, rec, "inline")
					})
			}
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

// renderDualPaneEditorCol renders the right 63% pure editorial document paper
// with independent scrolling, borderless title/meta, 3-tab underline switcher
// (会议纪要 | 转写原文 | Markdown 原文), airy zero-card-soup sections, and
// the floating bottom-center glass recording dock centered cleanly over the paper!
func (p *Page) renderDualPaneEditorCol(c *ui.Context, pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord, isLiveDraft bool) {
	isLiveForThis := isRecordingState(snap.Recording.State) &&
		(isLiveDraft || (snap.Recording.MeetingID != "" && snap.Recording.MeetingID == rec.ID))
	hasAudio := !isLiveDraft && len(audioAttachmentsOf(rec)) > 0
	var selPtr *api.MeetingRecord
	if !isLiveDraft {
		selPtr = &rec
	}

	ui.Box(c.Key("meetings-paper-host")).
		Grow(1).
		FillHeight().
		MinWidth(0).
		MinHeight(0).
		Background(pal.CardBg).
		Children(func() {
			ui.Scroll(c.Key("meetings-paper-scroll")).
				Fill().
				Background(pal.CardBg).
				Children(func() {
					ui.Column(c.Key("meetings-paper-center")).
						FillWidth().
						AlignItems(ui.Center).
						Padding(26, 36, 108, 36).
						Children(func() {
							ui.Column(c.Key("meetings-paper-measure")).
								FillWidth().
								MaxWidth(740).
								Gap(18).
								Children(func() {
									// 1. Conditional Audio Waveform Player — ONLY when an actual audio file attachment exists!
									if hasAudio {
										p.renderWaveformPlayer(c, pal, &rec)
									}

									// 2. Borderless 24px Bold Editorial Title + Calm Metadata Strip
									ui.Column(c.Key("meetings-paper-header")).FillWidth().Gap(10).Children(func() {
										titleIn := ui.TextInput(c.Key("meetings-edit-title"), &p.editTitle).
											Placeholder("未命名会议").
											FontSize(24).
											Bold().
											TextColor(pal.Ink).
											PlaceholderColor(pal.Subtle).
											Background(ui.Transparent).
											Border(0, ui.Transparent).
											Padding(0).
											FillWidth()
										if titleIn.Changed() && !isLiveDraft {
											p.markEditDirty()
										}

										// Line A: Date · Participants · Workspace Link (quiet inline borderless fields)
										projOpts := p.projectWorkspaceOptions()
										ui.Row(c.Key("meetings-paper-meta-row")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
											dateIn := ui.TextInput(c.Key("meetings-edit-date"), &p.editDate).
												Placeholder("YYYY-MM-DD").
												Font("monospace").
												FontSize(12).
												TextColor(pal.Muted).
												PlaceholderColor(pal.Subtle).
												Background(ui.Transparent).
												Border(0, ui.Transparent).
												Padding(2, 0).
												Width(76)
											if dateIn.Changed() && !isLiveDraft {
												p.markEditDirty()
											}

									ui.Text(c, "·").FontSize(12).TextColor(pal.Subtle)

									partIn := ui.TextInput(c.Key("meetings-edit-participants"), &p.editParticipants).
										Placeholder("添加参会人…").
										FontSize(12).
										TextColor(pal.Muted).
										PlaceholderColor(pal.Subtle).
										Background(ui.Transparent).
										Border(0, ui.Transparent).
										Padding(2, 0).
										Grow(1).
										MinWidth(110)
									if partIn.Changed() && !isLiveDraft {
										p.markEditDirty()
									}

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
										wsBtn := ui.Row(c.Key("meetings-workspace-toggle")).
											Height(24).
											Padding(0, 7).
											Gap(4).
											AlignItems(ui.Center).
											Radius(5).
											Cursor(ui.CursorPointer).
											Label(wsLbl).
											Tooltip("关联到工作空间，便于周报归类与导出").
											Shrink(0)
										if wsBtn.Hovered() {
											wsBtn.Background(pal.CardHover)
										}
										wsBtn.Children(func() {
											if svg := theme.Icon("folder"); svg != nil {
												ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Subtle)
											}
											col := pal.Subtle
											if p.editWorkspace != "" {
												col = pal.Muted
											}
											ui.Text(c, wsLbl).FontSize(11.5).TextColor(col).NoWrap()
										})
										if wsBtn.Clicked() {
											p.workspacePickerOpen = !p.workspacePickerOpen
										}
									}
								})

								// Expandable Workspace Link Picker Row
								if p.workspacePickerOpen && len(projOpts) > 0 {
									ui.Row(c.Key("meetings-workspace-picker")).
										FillWidth().
										Padding(7, 10).
										Gap(5).
										Wrap().
										AlignItems(ui.Center).
										Radius(8).
										Background(pal.WellBg).
										Border(1, pal.Border).
										Children(func() {
											ui.Text(c, "关联空间：").FontSize(11).TextColor(pal.Muted).NoWrap()
											noneChip := segmentedChip(c, pal, "ws-pick-none", "不关联", p.editProjectKey == "" && p.editWorkspace == "").Height(22)
											if noneChip.Clicked() {
												p.editProjectKey = ""
												p.editWorkspace = ""
												p.workspacePickerOpen = false
												if !isLiveDraft {
													p.markEditDirty()
												}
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
												chip := segmentedChip(c, pal, fmt.Sprintf("ws-pick-%d", i), name, active).Height(22)
												if chip.Clicked() {
													p.editProjectKey = key
													p.editWorkspace = po.Workspace
													p.workspacePickerOpen = false
													if !isLiveDraft {
														p.markEditDirty()
													}
												}
											}
										})
								}

								// Line B: Status · Duration · Model/Sync · Template Style ... Quiet Editorial AI Actions
								ui.Row(c.Key("meetings-paper-actions-row")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
									// Status toggle dot + label
									if !isLiveDraft {
										st := meetingStatus(rec, snap.Recording)
										stCol := pal.Amber
										switch st {
										case FilterRecording:
											stCol = pal.Red
										case FilterCompleted:
											stCol = pal.Emerald
										}
										stBtn := ui.Row(c.Key("meetings-status-toggle-pill")).
											Height(22).
											Padding(0, 6, 0, 2).
											Gap(5).
											AlignItems(ui.Center).
											Radius(5).
											Cursor(ui.CursorPointer).
											Label("切换会议状态").
											Tooltip("点击切换「已完成 / 待整理」状态").
											Shrink(0)
										if st != FilterRecording && stBtn.Hovered() {
											stBtn.Background(pal.CardHover)
										}
										stBtn.Children(func() {
											theme.StatusDot(c, stCol, 6)
											ui.Text(c, meetingStatusLabel(st)).FontSize(11.5).TextColor(stCol).NoWrap()
										})
										if st != FilterRecording && stBtn.Clicked() {
											next := p.mergedRecordForSave(rec)
											wantDone := st != FilterCompleted
											next.Completed = &wantDone
											p.saveCurrentMeetingAsync(next)
										}
									}

									if rec.DurationSeconds > 0 {
										ui.Text(c, "· "+formatClock(rec.DurationSeconds)).Font("monospace").FontSize(11.5).TextColor(pal.Subtle).NoWrap()
									}
									if rec.Model != "" {
										ui.Text(c, "· "+rec.Model).FontSize(11.5).TextColor(pal.Subtle).NoWrap()
									}

									// Compact style cycler (简洁汇报 -> 详尽纪要 -> 技术评审)
									nextStyle := "detailed"
									switch p.settingsSummaryStyle {
									case "detailed":
										nextStyle = "technical"
									case "technical":
										nextStyle = "concise"
									}
									styleBtn := ui.Row(c.Key("minutes-style-cycle")).
										Height(22).
										Padding(0, 6).
										AlignItems(ui.Center).
										Radius(5).
										Cursor(ui.CursorPointer).
										Label("纪要风格 " + summaryStyleLabel(p.settingsSummaryStyle)).
										Tooltip("点击切换总结风格：简洁汇报 / 详尽纪要 / 技术评审").
										Shrink(0)
									if styleBtn.Hovered() {
										styleBtn.Background(pal.CardHover)
									}
									styleBtn.Children(func() {
										ui.Text(c, "· "+summaryStyleLabel(p.settingsSummaryStyle)+" ▾").FontSize(11.5).TextColor(pal.Subtle).NoWrap()
									})
									if styleBtn.Clicked() {
										p.settingsSummaryStyle = nextStyle
									}

									ui.Spacer(c)

									// Quiet Editorial AI Actions (1:1 MeetingsPage.tsx:1670-1708)
									if !isLiveDraft {
										sumLabel := "重新整理"
										if strings.TrimSpace(rec.Summary) == "" && len(rec.Topics) == 0 && strings.TrimSpace(rec.MinutesMarkdown) == "" {
											sumLabel = "生成纪要"
										}
										if snap.FinalizingSummary {
											sumLabel = "整理终稿…"
										} else if snap.Summarizing {
											sumLabel = "提炼中…"
										}
										sumBtn := ui.Row(c.Key("minutes-summarize-btn")).
											Height(26).
											Padding(0, 9).
											Gap(5).
											AlignItems(ui.Center).
											Radius(6).
											Background(pal.OrangeSoft).
											Cursor(ui.CursorPointer).
											Disabled(snap.Summarizing).
											Label("生成纪要").
											Tooltip("使用 AI 重新提炼完整会议纪要、议题与待办").
											Shrink(0)
										sumBtn.Children(func() {
											if snap.Summarizing {
												theme.LiveSpinner(c, pal, 11)
											} else if svg := theme.Icon("sparkle"); svg != nil {
												ui.Icon(c, svg).FontSize(12).TextColor(pal.Orange)
											}
											ui.Text(c, sumLabel).FontSize(11.5).Bold().TextColor(pal.Orange).NoWrap()
										})
										if !snap.Summarizing && sumBtn.Clicked() {
											p.summarizeMeetingAsync(rec)
										}

										triageLabel := "智能分诊"
										if snap.Triaging {
											triageLabel = "分诊中…"
										}
										triageBtn := ui.Row(c.Key("minutes-triage-btn")).
											Height(26).
											Padding(0, 7).
											Gap(4).
											AlignItems(ui.Center).
											Radius(6).
											Cursor(ui.CursorPointer).
											Disabled(snap.Triaging).
											Label("智能分诊").
											Tooltip("研判会议结论并给出推进建议").
											Shrink(0)
										if !snap.Triaging && triageBtn.Hovered() {
											triageBtn.Background(pal.CardHover)
										}
										triageBtn.Children(func() {
											if svg := theme.Icon("bolt"); svg != nil {
												ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Muted)
											}
											ui.Text(c, triageLabel).FontSize(11.5).TextColor(pal.Muted).NoWrap()
										})
										if !snap.Triaging && triageBtn.Clicked() {
											p.triageMeetingAsync(rec)
										}

										shareBtn := ui.Row(c.Key("minutes-share-chat-btn")).
											Height(26).
											Padding(0, 7).
											Gap(4).
											AlignItems(ui.Center).
											Radius(6).
											Cursor(ui.CursorPointer).
											Label("发送到对话").
											Tooltip("将会议纪要发送到指定 AI 对话继续讨论或跟进").
											Shrink(0)
										if shareBtn.Hovered() {
											shareBtn.Background(pal.CardHover)
										}
										shareBtn.Children(func() {
											if svg := theme.Icon("send"); svg != nil {
												ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Muted)
											}
											ui.Text(c, "发送到对话").FontSize(11.5).TextColor(pal.Muted).NoWrap()
										})
										if shareBtn.Clicked() {
											merged := p.mergedRecordForSave(rec)
											md := buildScopedExportMarkdown(merged, p.exportScope)
											payload := fmt.Sprintf("以下是会议《%s》的纪要内容，请协助梳理重点并制定后续推进计划：\n\n%s", merged.Title, md)
											p.openDispatchToChatModal("分享会议纪要：《"+merged.Title+"》", payload)
										}
									}
								})
							})

							// 3. Smart Triage Result Banner (when active)
							if !isLiveDraft && snap.TriageMeetingID == rec.ID && len(snap.TriageResult) > 0 {
								p.renderTriageResultCard(c, pal, snap.TriageResult)
							}

							// 4. Clean 3-Tab Underline Switcher Inside Document Paper (1:1 MeetingsPage.tsx:1714-1742)
							docTabs := []struct {
								id, label string
							}{
								{"structured", func() string {
									if isLiveForThis {
										return "实时纪要"
									}
									return "会议纪要"
								}()},
								{"transcript", "转写原文"},
								{"markdown", "Markdown 原文"},
							}
							if p.docTab == "" {
								p.docTab = "structured"
							}
							ui.Row(c.Key("meetings-doc-tabs")).
								FillWidth().
								Gap(20).
								AlignItems(ui.End).
								BorderWidth(0, 0, 1, 0).
								BorderColor(pal.Border).
								Children(func() {
									for _, dt := range docTabs {
										dt := dt
										act := p.docTab == dt.id
										tabEl := ui.Column(c.Key("doc-tab-"+dt.id)).
											Gap(7).
											Cursor(ui.CursorPointer).
											Label(dt.label).
											Shrink(0)
										tabEl.Children(func() {
											fg := pal.Muted
											if act {
												fg = pal.Ink
											} else if tabEl.Hovered() {
												fg = pal.Ink
											}
											t := ui.Text(c, dt.label).FontSize(13).TextColor(fg).NoWrap()
											if act {
												t.Bold()
											}
											indCol := ui.Transparent
											if act {
												indCol = pal.Orange
											}
											ui.Box(c).FillWidth().Height(2).Radius(1).Background(indCol)
										})
										if tabEl.Clicked() {
											p.docTab = dt.id
										}
									}
								})

							// 5. Document Tab Content (ZERO duplication between structured minutes and Markdown!)
							switch p.docTab {
							case "transcript":
								p.renderDocTranscriptReader(c, pal, snap, rec, isLiveDraft)
							case "markdown":
								p.renderDocMarkdownPane(c, pal, snap, rec, isLiveDraft)
							default:
								p.renderDocStructuredMinutes(c, pal, snap, rec, isLiveDraft, isLiveForThis)
							}
						})
				})
			})
			// Floating bottom-center glass recording dock centered cleanly over the editorial paper
			p.renderFloatingRecordingDock(c, pal, snap, selPtr)
		})
}

func (p *Page) renderDocStructuredMinutes(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	rec api.MeetingRecord,
	isLiveDraft, isLiveForThis bool,
) {
	hasSummary := strings.TrimSpace(p.editNotes) != "" || strings.TrimSpace(rec.Summary) != ""
	hasTopics := len(rec.Topics) > 0
	hasDecisionsOrRisks := len(rec.Decisions) > 0 || len(rec.Risks) > 0
	hasMarkdownOnly := !hasSummary && !hasTopics && !hasDecisionsOrRisks && strings.TrimSpace(rec.MinutesMarkdown) != ""

	if isLiveForThis && !hasSummary && !hasTopics && !hasDecisionsOrRisks && !hasMarkdownOnly {
		ui.Column(c.Key("meetings-live-waiting-summary")).
			FillWidth().
			Padding(24, 0).
			Gap(8).
			Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					theme.LiveSpinner(c, pal, 13)
					ui.Text(c, "正在实时聆听并提炼会议纪要…").FontSize(14).Bold().TextColor(pal.Ink)
				})
				ui.Text(c, "左侧实时记录每句话与发言人声纹；每隔设定周期或结束录制后，这里会自动生成结构化摘要、议题脉络、关键决议与待办清单。").
					FontSize(13).
					LineHeight(1.7).
					TextColor(pal.Muted).
					Wrap()
			})
		return
	}

	// Legacy Markdown-only meeting fallback so content is immediately readable
	if hasMarkdownOnly {
		ui.Column(c.Key("meetings-md-fallback-view")).FillWidth().Selectable().Children(func() {
			markdown.View(c, strings.TrimSpace(rec.MinutesMarkdown), &p.mdOpts)
		})
	} else {
		// Section 1: 核心摘要 (borderless crisp prose, click "编辑" for inline edit)
		ui.Column(c.Key("meetings-section-summary")).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "核心摘要").FontSize(12).Bold().TextColor(pal.Muted)
				ui.Spacer(c)
				if !isLiveDraft {
					editLbl := "编辑"
					if p.editingSummary {
						editLbl = "完成"
					}
					edBtn := ui.Row(c.Key("summary-edit-toggle")).
						Height(22).
						Padding(0, 7).
						AlignItems(ui.Center).
						Radius(5).
						Cursor(ui.CursorPointer).
						Label("编辑摘要").
						Shrink(0)
					if edBtn.Hovered() {
						edBtn.Background(pal.CardHover)
					}
					edBtn.Children(func() {
						ui.Text(c, editLbl).FontSize(11.5).TextColor(pal.Subtle).NoWrap()
					})
					if edBtn.Clicked() {
						p.editingSummary = !p.editingSummary
					}
				}
			})

			if p.editingSummary && !isLiveDraft {
				notesIn := ui.TextArea(c.Key("meetings-edit-notes"), &p.editNotes).
					Placeholder("输入核心摘要或会后补充备注，停止输入后自动保存…").
					Lines(3, 8).
					FontSize(13.5).
					FillWidth()
				if notesIn.Changed() {
					p.markEditDirty()
				}
			} else {
				summaryText := strings.TrimSpace(p.editNotes)
				if summaryText == "" {
					summaryText = strings.TrimSpace(rec.Summary)
				}
				if summaryText != "" {
					ui.Column(c.Key("meetings-summary-prose")).FillWidth().Selectable().Children(func() {
						ui.Text(c, summaryText).FontSize(14).LineHeight(1.75).TextColor(pal.Ink).Wrap()
					})
				} else {
					ui.Text(c, "暂无核心摘要，点击上方「生成纪要」自动提炼或点右侧「编辑」手写备注。").
						FontSize(13).
						LineHeight(1.6).
						TextColor(pal.Subtle).
						Wrap()
				}
			}
		})
	}

	// Section 2: 议题脉络 (airy borderless editorial bullets with in-place timestamp highlight)
	if hasTopics {
		ui.Divider(c).Background(pal.Border)
		ui.Column(c.Key("meetings-section-topics")).FillWidth().Gap(10).Children(func() {
			ui.Text(c, "议题脉络").FontSize(12).Bold().TextColor(pal.Muted)
			for i, t := range rec.Topics {
				t := t
				ui.Row(c.Key(fmt.Sprintf("topic-%d", i))).
					FillWidth().
					Gap(10).
					AlignItems(ui.Start).
					Children(func() {
						ui.Box(c).Padding(7, 0, 0, 0).Shrink(0).Children(func() {
							theme.StatusDot(c, pal.Orange, 5.5)
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
							ui.Row(c).Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, t.Title).FontSize(13.5).Bold().TextColor(pal.Ink)
								if strings.TrimSpace(t.Timestamp) != "" {
									tsBtn := ui.Row(c.Key(fmt.Sprintf("topic-ts-%d", i))).
										Height(20).
										Padding(0, 6).
										AlignItems(ui.Center).
										Radius(4).
										Background(pal.WellBg).
										Cursor(ui.CursorPointer).
										Label(t.Timestamp).
										Tooltip("点击在左侧转写时间轴高亮该议题").
										Shrink(0)
									if tsBtn.Hovered() {
										tsBtn.Background(pal.OrangeSoft)
									}
									tsBtn.Children(func() {
										ui.Text(c, t.Timestamp).Font("monospace").FontSize(10.5).TextColor(pal.Muted).NoWrap()
									})
									if tsBtn.Clicked() {
										p.jumpToTimestampInPlace(rec, t.Timestamp)
									}
								}
							})
							if strings.TrimSpace(t.Detail) != "" {
								ui.Text(c, t.Detail).FontSize(13).LineHeight(1.65).TextColor(pal.Muted).Wrap()
							}
						})
					})
			}
		})
	}

	// Section 3: 决议与风险 (unified calm borderless signal list — NO giant tinted boxes!)
	if hasDecisionsOrRisks {
		ui.Divider(c).Background(pal.Border)
		ui.Column(c.Key("meetings-section-signals")).FillWidth().Gap(9).Children(func() {
			ui.Text(c, "关键决策与风险").FontSize(12).Bold().TextColor(pal.Muted)
			for i, d := range rec.Decisions {
				ui.Row(c.Key(fmt.Sprintf("decision-%d", i))).Gap(9).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Padding(3, 0, 0, 0).Shrink(0).Children(func() {
						if svg := theme.Icon("check-circle"); svg != nil {
							ui.Icon(c, svg).FontSize(14).TextColor(pal.Emerald)
						}
					})
					ui.Text(c, d).FontSize(13.5).LineHeight(1.65).TextColor(pal.Ink).Grow(1).MinWidth(0).Wrap()
				})
			}
			for i, r := range rec.Risks {
				ui.Row(c.Key(fmt.Sprintf("risk-%d", i))).Gap(9).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Padding(3, 0, 0, 0).Shrink(0).Children(func() {
						if svg := theme.Icon("alert-triangle"); svg != nil {
							ui.Icon(c, svg).FontSize(14).TextColor(pal.Amber)
						}
					})
					ui.Text(c, r).FontSize(13.5).LineHeight(1.65).TextColor(pal.Ink).Grow(1).MinWidth(0).Wrap()
				})
			}
		})
	}

	// Section 4: 行动项 / 录音待办 (sleek flat hairline rows with inline editing & inbox sync)
	if !isLiveDraft {
		ui.Divider(c).Background(pal.Border)
		openCnt := openActionCount(rec)
		ui.Column(c.Key("meetings-minutes-inline-actions")).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, fmt.Sprintf("行动项 (%d 未完成 / 共 %d)", openCnt, len(rec.ActionItems))).
					FontSize(12).Bold().TextColor(pal.Muted).Grow(1)
				addInlineBtn := ui.Row(c.Key("minutes-inline-add-act")).
					Height(24).
					Padding(0, 7).
					Gap(4).
					AlignItems(ui.Center).
					Radius(5).
					Cursor(ui.CursorPointer).
					Label("添加待办").
					Shrink(0)
				if addInlineBtn.Hovered() {
					addInlineBtn.Background(pal.CardHover)
				}
				addInlineBtn.Children(func() {
					if svg := theme.Icon("plus"); svg != nil {
						ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Orange)
					}
					ui.Text(c, "添加").FontSize(11.5).Bold().TextColor(pal.Orange).NoWrap()
				})
				if addInlineBtn.Clicked() {
					p.addingAction = !p.addingAction
				}

				allBtn := ui.Row(c.Key("minutes-open-actions-tab")).
					Height(24).
					Padding(0, 7).
					AlignItems(ui.Center).
					Radius(5).
					Cursor(ui.CursorPointer).
					Label("待办事项").
					Tooltip("查看全部会议待办列表").
					Shrink(0)
				if allBtn.Hovered() {
					allBtn.Background(pal.CardHover)
				}
				allBtn.Children(func() {
					ui.Text(c, "全部待办 →").FontSize(11.5).TextColor(pal.Subtle).NoWrap()
				})
				if allBtn.Clicked() {
					p.SetTab(TabActions)
				}
			})

			if p.addingAction {
				p.renderNewActionForm(c, pal, rec, "minutes-act")
			}

			if len(rec.ActionItems) == 0 && !p.addingAction {
				ui.Text(c, "暂无行动项，点击「添加」手动记录或点击上方「生成纪要」自动提取。").FontSize(12.5).TextColor(pal.Subtle)
			} else if len(rec.ActionItems) > 0 {
				ui.Column(c).FillWidth().Gap(0).Children(func() {
					for idx, it := range rec.ActionItems {
						it := it
						isDone := strings.EqualFold(strings.TrimSpace(it.Status), "done")
						isTracked := isActionTrackedInInbox(it)
						isEditingAct := p.editingActionID != "" && p.editingActionID == it.ID

						if isEditingAct {
							ui.Column(c.Key("minutes-act-edit-"+it.ID)).
								FillWidth().
								Padding(10, 10).
								Gap(8).
								Radius(8).
								Background(pal.WellBg).
								Border(1, pal.Border).
								Children(func() {
									ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
										ui.TextInput(c.Key("min-act-ed-txt-"+it.ID), &p.editActionText).FontSize(12.5).Height(28).Grow(2).MinWidth(180)
										ui.TextInput(c.Key("min-act-ed-own-"+it.ID), &p.editActionOwner).Placeholder("负责人").FontSize(12).Height(28).Width(90)
										ui.TextInput(c.Key("min-act-ed-due-"+it.ID), &p.editActionDue).Placeholder("YYYY-MM-DD").Font("monospace").FontSize(11.5).Height(28).Width(112)
									})
									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										for _, pr := range []string{"high", "medium", "low"} {
											pr := pr
											chip := segmentedChip(c, pal, "min-act-ed-pr-"+it.ID+"-"+pr, formatPriorityLabel(pr), p.editActionPriority == pr).Height(22)
											if chip.Clicked() {
												p.editActionPriority = pr
											}
										}
										ui.Spacer(c)
										cancelBtn := smallGhostButton(c, pal, "min-act-ed-cancel-"+it.ID, "", "取消").Height(24)
										if cancelBtn.Clicked() {
											p.editingActionID = ""
										}
										saveBtn := primaryAccentButton(c, pal, "min-act-ed-save-"+it.ID, "check", "保存待办", strings.TrimSpace(p.editActionText) == "").Height(24)
										if strings.TrimSpace(p.editActionText) != "" && saveBtn.Clicked() {
											nextText := strings.TrimSpace(p.editActionText)
											nextOwner := strings.TrimSpace(p.editActionOwner)
											nextDue := strings.TrimSpace(p.editActionDue)
											nextPrio := p.editActionPriority
											p.editingActionID = ""
											mid := it.MeetingID
											if mid == "" {
												mid = rec.ID
											}
											p.patchActionItemAsync(api.MeetingActionItemPatchRequest{
												MeetingID: mid,
												ItemID:    it.ID,
												Text:      &nextText,
												Owner:     &nextOwner,
												DueDate:   &nextDue,
												Priority:  &nextPrio,
											})
										}
									})
								})
							continue
						}

						chkBg := ui.Transparent
						chkBorder := pal.BorderStrong
						if isDone {
							chkBg = pal.Emerald
							chkBorder = pal.Emerald
						}
						actRow := ui.Row(c.Key(fmt.Sprintf("minutes-inline-act-%d-%s", idx, it.ID))).
							FillWidth().
							Padding(9, 4).
							Gap(9).
							AlignItems(ui.Center).
							BorderWidth(0, 0, 1, 0).
							BorderColor(pal.Border)
						actHovered := actRow.Hovered()
						if actHovered {
							actRow.Background(pal.CardHover)
						}
						actRow.Children(func() {
							chk := ui.Box(c.Key("minutes-inline-chk-"+it.ID)).
								Size(17, 17).
								Radius(9).
								Background(chkBg).
								Border(1.5, chkBorder).
								Center().
								Cursor(ui.CursorPointer).
								Label("纪要待办 " + it.Text).
								Shrink(0)
							chk.Children(func() {
								if isDone {
									if svg := theme.Icon("check"); svg != nil {
										ui.Icon(c, svg).FontSize(10).TextColor(ui.Hex("#FFFFFF"))
									}
								}
							})
							if chk.Clicked() {
								p.toggleActionItemAsync(it, !isDone)
							}

							txt := ui.Text(c, it.Text).FontSize(13.5).LineHeight(1.5).Grow(1).MinWidth(0).Wrap()
							if isDone {
								txt.TextColor(pal.Subtle).Strikethrough()
							} else {
								txt.TextColor(pal.Ink)
							}

							if strings.EqualFold(it.Priority, "high") {
								badgePill(c, pal, "高", pal.RedSoft, pal.Red)
							}

							// Sync-to-Todo Inbox pill
							tBg := pal.WellBg
							tFg := pal.Subtle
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
								Tooltip("点击切换是否同步至个人待办收件箱").
								Shrink(0)
							tPill.Children(func() {
								ui.Text(c, actionTrackLabel(it)).FontSize(10.5).Bold().TextColor(tFg).NoWrap()
							})
							if tPill.Clicked() {
								p.toggleActionTrackInInboxAsync(it)
							}

							var metaParts []string
							if strings.TrimSpace(it.Owner) != "" {
								metaParts = append(metaParts, strings.TrimSpace(it.Owner))
							}
							if strings.TrimSpace(it.DueDate) != "" {
								metaParts = append(metaParts, strings.TrimSpace(it.DueDate))
							}
							if len(metaParts) > 0 {
								ui.Text(c, strings.Join(metaParts, " · ")).FontSize(11.5).TextColor(pal.Muted).NoWrap()
							}

							if actHovered {
								edBtn := ui.Box(c.Key("minutes-inline-ed-"+it.ID)).
									Size(22, 22).
									Radius(4).
									Center().
									Cursor(ui.CursorPointer).
									Label("编辑行动项 " + it.Text).
									Tooltip("编辑行动项").
									Shrink(0)
								if edBtn.Hovered() {
									edBtn.Background(pal.WellBg)
								}
								edBtn.Children(func() {
									if svg := theme.Icon("edit"); svg != nil {
										ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
									}
								})
								if edBtn.Clicked() {
									p.editingActionID = it.ID
									p.editActionText = it.Text
									p.editActionOwner = it.Owner
									p.editActionDue = it.DueDate
									p.editActionPriority = it.Priority
									if p.editActionPriority == "" {
										p.editActionPriority = "medium"
									}
								}

								sendBtn := ui.Box(c.Key("minutes-inline-send-"+it.ID)).
									Size(22, 22).
									Radius(4).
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
										ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
									}
								})
								if sendBtn.Clicked() {
									p.openDispatchToChatModal("行动项："+it.Text, buildActionDispatchPayload(rec.Title, it))
								}

								delBtn := ui.Box(c.Key("minutes-inline-del-"+it.ID)).
									Size(22, 22).
									Radius(4).
									Center().
									Cursor(ui.CursorPointer).
									Label("删除行动项 " + it.Text).
									Tooltip("删除行动项").
									Shrink(0)
								if delBtn.Hovered() {
									delBtn.Background(pal.RedSoft)
								}
								delBtn.Children(func() {
									if svg := theme.Icon("trash"); svg != nil {
										ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
									}
								})
								if delBtn.Clicked() {
									mid := it.MeetingID
									if mid == "" {
										mid = rec.ID
									}
									p.deleteActionItemAsync(mid, it.ID)
								}
							}
						})
					}
				})
			}
		})

		// Section 5: 资料附件 (minimal borderless section)
		ui.Divider(c).Background(pal.Border)
		p.renderAttachmentsSection(c, pal, snap, rec)
	}
}

func (p *Page) renderDocTranscriptReader(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	rec api.MeetingRecord,
	isLiveDraft bool,
) {
	var recPtr *api.MeetingRecord
	if !isLiveDraft {
		recPtr = &rec
	}
	segs, rawFallback, showLive := p.combinedSegmentsFor(snap, recPtr)
	liveText := ""
	liveStartSec := 0
	if showLive {
		liveText = snap.Recording.LiveText
		liveStartSec = snap.Recording.LiveStartSec
	}
	tsText := segmentsToTimestampedTranscript(segs, liveText, liveStartSec)
	if tsText == "" {
		tsText = rawFallback
	}
	plainText := segmentsToPlainTranscript(segs, liveText)
	if plainText == "" {
		plainText = rawFallback
	}
	display := tsText
	if p.transcriptViewMode == "plain" {
		display = plainText
	}

	ui.Column(c.Key("doc-transcript-reader")).FillWidth().Gap(14).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			tsBtn := segmentedChip(c, pal, "doc-tr-ts", "带时间戳", p.transcriptViewMode != "plain").Height(24)
			if tsBtn.Clicked() {
				p.transcriptViewMode = "timestamped"
			}
			plainBtn := segmentedChip(c, pal, "doc-tr-plain", "连续纯文本", p.transcriptViewMode == "plain").Height(24)
			if plainBtn.Clicked() {
				p.transcriptViewMode = "plain"
			}
			ui.Text(c, fmt.Sprintf("共 %d 段 · %d 字", len(segs), countVisibleChars(plainText))).FontSize(11.5).TextColor(pal.Subtle)
			ui.Spacer(c)
			cpBtn := smallGhostButton(c, pal, "doc-tr-copy", "copy", "复制原文").Height(24)
			if cpBtn.Clicked() && display != "" {
				c.WriteClipboard(display)
				p.pushToast("已复制完整转写原文", state.ToastSuccess)
			}
		})

		if strings.TrimSpace(display) == "" {
			ui.Text(c, "暂无转写原文内容。").FontSize(13).TextColor(pal.Subtle)
		} else {
			ui.Column(c.Key("doc-tr-selectable")).FillWidth().Selectable().Children(func() {
				ui.Text(c, display).FontSize(13.5).LineHeight(1.75).TextColor(pal.Ink).Wrap()
			})
		}
	})
}

func (p *Page) renderDocMarkdownPane(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	rec api.MeetingRecord,
	isLiveDraft bool,
) {
	ui.Column(c.Key("doc-markdown-pane")).FillWidth().Gap(12).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Markdown 原始文档").FontSize(12).Bold().TextColor(pal.Muted)
			ui.Spacer(c)
			cpBtn := smallGhostButton(c, pal, "minutes-md-copy-body", "copy", "复制正文").Height(24)
			if cpBtn.Clicked() {
				body := strings.TrimSpace(p.editMarkdown)
				if body == "" {
					body = strings.TrimSpace(rec.MinutesMarkdown)
				}
				if body != "" {
					c.WriteClipboard(body)
					p.pushToast("已复制会议纪要正文", state.ToastSuccess)
				}
			}
			if !isLiveDraft {
				toggleLabel := "编辑原文"
				if p.minutesEditMode {
					toggleLabel = "完成编辑"
				}
				toggleBtn := smallGhostButton(c, pal, "minutes-toggle-md-edit", "edit", toggleLabel).Height(24)
				if toggleBtn.Clicked() {
					p.minutesEditMode = !p.minutesEditMode
				}
			}
		})

		if p.minutesEditMode && !isLiveDraft {
			mdIn := ui.TextArea(c.Key("meetings-md-editor"), &p.editMarkdown).
				Placeholder("# 会议纪要\n\n在此编辑 Markdown 正文，停止输入后自动保存…").
				Lines(14, 28).
				Font("monospace").
				FontSize(12.5).
				FillWidth()
			if mdIn.Changed() {
				p.markEditDirty()
			}
		} else {
			mdBody := strings.TrimSpace(p.editMarkdown)
			if mdBody == "" {
				mdBody = strings.TrimSpace(rec.MinutesMarkdown)
			}
			if mdBody == "" {
				ui.Text(c, "尚未生成 Markdown 纪要正文，点击上方「生成纪要」即可自动提炼。").
					FontSize(13).
					TextColor(pal.Subtle)
			} else {
				ui.Column(c.Key("meetings-md-render-wrap")).FillWidth().Selectable().Children(func() {
					markdown.View(c, mdBody, &p.mdOpts)
				})
			}
		}
	})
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
		Gap(10).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				lbl := "资料附件"
				if len(rec.Attachments) > 0 {
					lbl = fmt.Sprintf("资料附件 (%d)", len(rec.Attachments))
				}
				ui.Text(c, lbl).FontSize(12).Bold().TextColor(pal.Muted).Grow(1)

				upLbl := "添加附件"
				if snap.UploadingAttachments {
					upLbl = "上传中…"
				}
				upBtn := ui.Row(c.Key("meetings-add-attachment-btn")).
					Height(24).
					Padding(0, 7).
					Gap(4).
					AlignItems(ui.Center).
					Radius(5).
					Cursor(ui.CursorPointer).
					Disabled(snap.UploadingAttachments).
					Label(upLbl).
					Shrink(0)
				if !snap.UploadingAttachments && upBtn.Hovered() {
					upBtn.Background(pal.CardHover)
				}
				upBtn.Children(func() {
					if svg := theme.Icon("paperclip"); svg != nil {
						ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Muted)
					}
					ui.Text(c, upLbl).FontSize(11.5).TextColor(pal.Muted).NoWrap()
				})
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

// jumpToTimestampInPlace highlights the matching segment right in the left Dual-Pane transcript
// column without kicking the user out of the editorial studio, and seeks audio only if audio exists.
func (p *Page) jumpToTimestampInPlace(rec api.MeetingRecord, ts string) {
	hasAudio := len(audioAttachmentsOf(rec)) > 0
	for _, seg := range rec.Segments {
		if seg.Timestamp == ts || (len(ts) >= 4 && strings.HasPrefix(seg.Timestamp, ts[:4])) {
			p.highlightedSegmentID = seg.ID
			if hasAudio {
				p.player.seekSeconds(seg.Seconds)
				p.pushToast("已定位至 "+seg.Timestamp, state.ToastInfo)
			}
			return
		}
	}
	if hasAudio {
		if sec := parseTimestampSeconds(ts); sec > 0 {
			p.player.seekSeconds(sec)
			p.pushToast("已定位音频至 "+ts, state.ToastInfo)
		}
	}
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
	p.saveCurrentMeetingOptsAsync(rec, false)
}

func (p *Page) saveCurrentMeetingOptsAsync(rec api.MeetingRecord, silent bool) {
	updated := p.mergedRecordForSave(rec)
	// Preserve caller's explicit slices/flags if they modified Segments, ActionItems, Attachments, Completed directly on rec.
	updated.Segments = rec.Segments
	if len(rec.Segments) > 0 {
		updated.Transcript = segmentsToTimestampedTranscript(rec.Segments, "", 0)
	}
	updated.ActionItems = rec.ActionItems
	updated.Attachments = rec.Attachments
	updated.Completed = rec.Completed
	p.persistMeetingRecordOptsAsync(updated, silent)
}

// persistMeetingRecordAsync persists an already-built MeetingRecord safely from any goroutine
// without touching UI-thread form fields.
func (p *Page) persistMeetingRecordAsync(updated api.MeetingRecord) {
	p.persistMeetingRecordOptsAsync(updated, false)
}

func (p *Page) persistMeetingRecordOptsAsync(updated api.MeetingRecord, silent bool) {
	if p.client == nil {
		p.mu.Lock()
		p.upsertMeetingLocked(updated)
		p.pendingSyncSelected = true
		p.autoSaveStatus = "saved"
		p.lastSavedAt = nowClockString()
		p.mu.Unlock()
		if !silent {
			p.pushToast("已保存会议内容", state.ToastSuccess)
		}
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
			if !silent {
				p.pushToast("会议纪要已保存", state.ToastSuccess)
			}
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
		if isFinalFull {
			cp := cloneMeetingRecord(merged)
			p.pendingFinalFull = &cp
			p.finalizingSummary = true
		}
		p.mu.Unlock()
		return
	}
	p.summarizing = true
	if isFinalFull {
		p.finalizingSummary = true
	}
	liveSessionAtStart := ""
	if incremental {
		liveSessionAtStart = p.recording.SessionID
	}
	p.lastError = ""
	p.mu.Unlock()
	p.invalidate()

	drainPendingFinal := func() *api.MeetingRecord {
		p.mu.Lock()
		p.summarizing = false
		queued := p.pendingFinalFull
		p.pendingFinalFull = nil
		p.finalizingSummary = queued != nil
		p.mu.Unlock()
		return queued
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 130*time.Second)
		defer cancel()
		res, err := p.client.SummarizeMeeting(ctx, req)
		if err != nil {
			queued := drainPendingFinal()
			p.mu.Lock()
			if !silentError {
				p.lastError = "生成会议纪要失败：" + err.Error()
			}
			p.mu.Unlock()
			if !silentError {
				p.pushToast("生成纪要失败："+err.Error(), state.ToastError)
			}
			p.invalidate()
			if queued != nil {
				p.summarizeMeetingOptsAsync(*queued, false, true, false)
			}
			return
		}
		if res.SkippedNoop {
			queued := drainPendingFinal()
			p.mu.Lock()
			p.lastSyncedAt = nowClockString()
			p.mu.Unlock()
			p.invalidate()
			if queued != nil {
				p.summarizeMeetingOptsAsync(*queued, false, true, false)
			}
			return
		}

		// Re-merge with the latest recording / stored meeting state before saving so a 20s LLM
		// response never drops newer segments, clobbers an already-finished meeting, or creates
		// a duplicate meeting with an empty ID!
		p.mu.RLock()
		if incremental && (!isRecordingState(p.recording.State) || (liveSessionAtStart != "" && p.recording.SessionID != liveSessionAtStart)) {
			p.mu.RUnlock()
			queued := drainPendingFinal()
			p.invalidate()
			if queued != nil {
				p.summarizeMeetingOptsAsync(*queued, false, true, false)
			}
			return
		}
		next := cloneMeetingRecord(merged)
		if strings.TrimSpace(next.ID) == "" && incremental {
			if sid := strings.TrimSpace(p.activeLiveMeetingID); sid != "" {
				next.ID = sid
			} else if rid := strings.TrimSpace(p.recording.MeetingID); rid != "" {
				next.ID = rid
			}
		}
		if incremental && isRecordingState(p.recording.State) && (liveSessionAtStart == "" || p.recording.SessionID == liveSessionAtStart) {
			latestLiveSegs := nativeRecordingToSegments(p.recording.Segments)
			if len(latestLiveSegs) > 0 {
				next.Segments = mergeTranscriptSegments(next.Segments, latestLiveSegs)
				next.Transcript = segmentsToTimestampedTranscript(next.Segments, p.recording.LiveText, p.recording.LiveStartSec)
			}
			if curDur := maxRecordingDuration(p.recording, next.Segments); curDur > next.DurationSeconds {
				next.DurationSeconds = curDur
			}
		}
		p.mu.RUnlock()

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
		if incremental {
			inProgress := false
			next.Completed = &inProgress
		} else {
			done := true
			next.Completed = &done
		}

		saveCtx, saveCancel := context.WithTimeout(context.Background(), 20*time.Second)
		saved, saveErr := p.client.SaveMeeting(saveCtx, next)
		saveCancel()
		if saveErr == nil {
			next = saved
		}

		queued := drainPendingFinal()
		p.mu.Lock()
		p.lastSyncedAt = nowClockString()
		p.autoSaveStatus = "saved"
		p.lastSavedAt = nowClockString()
		if incremental && next.ID != "" && isRecordingState(p.recording.State) && (liveSessionAtStart == "" || p.recording.SessionID == liveSessionAtStart) {
			p.activeLiveMeetingID = next.ID
			if strings.TrimSpace(p.recording.MeetingID) == "" {
				p.recording.MeetingID = next.ID
			}
		}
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
		if queued != nil {
			if strings.TrimSpace(queued.ID) == "" && next.ID != "" {
				queued.ID = next.ID
			}
			p.summarizeMeetingOptsAsync(*queued, false, true, false)
		}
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
