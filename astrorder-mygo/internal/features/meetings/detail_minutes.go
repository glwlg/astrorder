package meetings

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderBlankWelcomeView renders State A: the airy centered zen launch canvas
// matching original MeetingsPage.tsx:967-1160.
func (p *Page) renderBlankWelcomeView(pal theme.Palette, snap pageSnapshot) {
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

	ui.Column().Key("meetings-blank-welcome").
		Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxWidth(580), mygostyle.Gap(20)).
		Children(func() {
			// Quiet Date & Readiness Whisper Line
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(7), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
				ui.Text(formatReadableDate(todayDateString())).Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Subtle))
				ui.Text("·").Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Subtle))
				readyText := "准备就绪"
				if asrRunning {
					readyText = "离线转写就绪"
				} else if asrStarting {
					readyText = "本地语音引擎加载中…"
				}
				ui.Text(readyText).Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted))
			})

			// Large Borderless Editorial Title Input (1:1 MeetingsPage.tsx .mtg-blank-title)
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10)).Children(func() {
				ui.TextInput(p.blankTitleSig).
					Placeholder("未命名会议").
					Key("meetings-blank-title-input").
					Style(mygostyle.FontSize(26), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink), mygostyle.PlaceholderColor(pal.Subtle), mygostyle.Background(mygostyle.Transparent), mygostyle.BorderWidth(0), mygostyle.BorderColor(mygostyle.Transparent), mygostyle.Padding(2, 0), mygostyle.Width(mygostyle.Fill))
				ui.Divider().Style(mygostyle.Background(pal.Border))
			})

			// Centered Tactile Launch Hero: 68px Circular Mic Orb + Clean Subtitle
			ui.Column().Key("meetings-blank-launch-hero").
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(24, 16, 16, 16), mygostyle.Gap(14), mygostyle.Align(mygostyle.Center)).
				Children(func() {
					orbBg := pal.Orange
					if recordingActive {
						orbBg = pal.Red
					}
					orbBtn := ui.Box().Key("welcome-mic-orb").
						Style(
							mygostyle.Width(68), mygostyle.Height(68), mygostyle.Radius(34), mygostyle.Background(orbBg),
							mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 10, Blur: 26, Spread: -4, Color: mygostyle.RGBA(217, 83, 30, 0.36)}),
							mygostyle.Hover(mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 14, Blur: 30, Spread: -4, Color: mygostyle.RGBA(217, 83, 30, 0.48)})),
							mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
							mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
						).
						Disabled(snap.RecordingBusy).
						Label("开始实时录制")
					orbBtn.Children(func() {
						ic := "mic"
						if recordingActive {
							ic = "stop"
						}
						if svg := theme.Icon(ic); svg != nil {
							ui.Icon(svg).Style(mygostyle.FontSize(26), mygostyle.TextColor(mygostyle.Hex("#FFFFFF")))
						}
					})
					orbBtn.OnClick(func() {
						if !snap.RecordingBusy {
							if recordingActive {
								p.stopRecordingAsync()
							} else {
								p.startRecordingAsync()
							}
						}
					})

					ui.Column().Style(mygostyle.Gap(5), mygostyle.Align(mygostyle.Center)).Children(func() {
						ctaLabel := "点击开始实时录制"
						if recordingActive {
							ctaLabel = "正在录制 · 点击结束"
						}
						ctaHit := ui.Row().Key("welcome-start-rec").
							Style(mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Align(mygostyle.Center)).
							Disabled(snap.RecordingBusy).
							Label("开始录音")
						ctaHit.Children(func() {
							ui.Text(ctaLabel).Style(mygostyle.FontSize(15), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink))
						})
						ctaHit.OnClick(func() {
							if !snap.RecordingBusy {
								if recordingActive {
									p.stopRecordingAsync()
								} else {
									p.startRecordingAsync()
								}
							}
						})
						ui.Text(activeSrcLabel+" · "+captureModeLabel(p.captureMode)+" · 全局快捷键 Ctrl+Alt+R").
							Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted))
					})

					// Inline Capture Mode Switcher + Remote Source Chips (compact, calm)
					ui.Row().Key("welcome-mode-strip").
						Style(mygostyle.Padding(3), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Background(pal.WellBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border)).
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
								bg := mygostyle.Transparent
								fg := pal.Muted
								weight := mygostyle.Regular
								if act {
									bg = pal.CardBg
									fg = pal.Ink
									weight = mygostyle.Bold
								}
								mBtn := ui.Row().Key("welcome-mode-"+m.id).
									Style(mygostyle.Height(24), mygostyle.Padding(0, 10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(6), mygostyle.Background(bg), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true)).
									Label(m.label)
								mBtn.Children(func() {
									ui.Text(m.label).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(weight), mygostyle.TextColor(fg), mygostyle.NoWrap(true))
								})
								mBtn.OnClick(func() {
									p.captureMode = m.id
									p.bump()
								})
							}
						})

					// Remote companion source chips ONLY when companions are online
					if onlineCompanions > 0 {
						ui.Row().Key("welcome-audio-sources").Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true), mygostyle.Justify(mygostyle.Center)).Children(func() {
							localAct := p.selectedCompanionID == "" || p.selectedCompanionID == "local"
							localChip := segmentedChip(pal, "welcome-src-local", "本机 WASAPI", localAct).Style(mygostyle.Height(24))
							localChip.OnClick(func() {
								p.selectedCompanionID = "local"
								p.bump()
							})
							for _, comp := range snap.Companions {
								comp := comp
								chip := segmentedChip(pal, "welcome-src-"+comp.ID, "远程 · "+comp.Name, p.selectedCompanionID == comp.ID).Style(mygostyle.Height(24))
								chip.OnClick(func() {
									p.selectedCompanionID = comp.ID
									p.bump()
								})
							}
						})
					}

					// Subtle inline tool links: Remote Audio Companion · Import Audio · Paste Transcript · Blank Draft
					ui.Row().Key("welcome-tool-links").
						Style(mygostyle.Padding(8, 0, 0, 0), mygostyle.Gap(14), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Wrap(true)).
						Children(func() {
							compBtn := ui.Row().Key("welcome-companion-btn").
								Style(
									mygostyle.Height(28), mygostyle.Padding(0, 9), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center),
									mygostyle.Radius(7), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
									mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
								).
								Label("打开远程音频伴侣")
							compBtn.Children(func() {
								icCol := pal.Muted
								if onlineCompanions > 0 {
									icCol = pal.Emerald
								}
								if svg := theme.Icon("wifi"); svg != nil {
									ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(icCol))
								}
								ui.Text("远程音频伴侣").Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
								if onlineCompanions > 0 {
									badgePill(pal, fmt.Sprintf("%d 在线", onlineCompanions), pal.EmeraldSoft, pal.Emerald)
								}
							})
							compBtn.OnClick(func() {
								p.OpenCompanionModal()
							})

							impLbl := "导入本地录音"
							if snap.TranscribingFile {
								impLbl = "转写中…"
							}
							impDisabled := snap.TranscribingFile || recordingActive
							impAttrs := []mygostyle.Attr{
								mygostyle.Height(28), mygostyle.Padding(0, 9), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center),
								mygostyle.Radius(7), mygostyle.NoShrink(true),
							}
							if impDisabled {
								impAttrs = append(impAttrs, mygostyle.Cursor(mygostyle.CursorDefault))
							} else {
								impAttrs = append(impAttrs, mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Hover(mygostyle.Background(pal.CardHover)))
							}
							impBtn := ui.Row().Key("welcome-import-audio").
								Style(impAttrs...).
								Disabled(impDisabled).
								Label(impLbl)
							impBtn.Children(func() {
								if svg := theme.Icon("upload"); svg != nil {
									ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Muted))
								}
								ui.Text(impLbl).Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
							})
							impBtn.OnClick(func() {
								if !impDisabled {
									p.importAudioFileAsync(nil)
								}
							})

							pasteBtn := ui.Row().Key("welcome-toggle-paste").
								Style(
									mygostyle.Height(28), mygostyle.Padding(0, 9), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center),
									mygostyle.Radius(7), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
									mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
								).
								Label("粘贴会议记录")
							pasteBtn.Children(func() {
								if svg := theme.Icon("file"); svg != nil {
									ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Muted))
								}
								ui.Text("粘贴文字记录").Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
							})
							pasteBtn.OnClick(func() {
								p.blankPasteMode = !p.blankPasteMode
								p.bump()
							})

							draftBtn := ui.Row().Key("welcome-create-draft").
								Style(
									mygostyle.Height(28), mygostyle.Padding(0, 9), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center),
									mygostyle.Radius(7), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
									mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
								).
								Label("保存空白草稿")
							draftBtn.Children(func() {
								if svg := theme.Icon("plus"); svg != nil {
									ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Muted))
								}
								ui.Text("空白文档").Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
							})
							draftBtn.OnClick(func() {
								p.createBlankMeetingDraftAsync("", false)
							})
						})

					// Quiet Local ASR Not-Running Callout
					if !asrRunning && p.client != nil {
						ui.Row().Key("welcome-asr-callout").
							Style(mygostyle.Padding(7, 12), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Background(pal.WellBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border)).
							Children(func() {
								dotCol := pal.Subtle
								msg := "本地语音转写引擎尚未启动"
								if asrStarting {
									dotCol = pal.Amber
									msg = "正在加载本地语音识别模型…"
								}
								theme.StatusDot(dotCol, 6.5)
								ui.Text(msg).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Muted))
								if !asrStarting {
									bootBtn := smallGhostButton(pal, "welcome-boot-asr", "bolt", "立即启动").Style(mygostyle.Height(22), mygostyle.Padding(0, 8))
									bootBtn.OnClick(func() {
										p.togglePluginAsync("local-voice", true)
									})
								}
							})
					}
				})

			// Optional Paste Transcript Panel
			if p.blankPasteMode {
				ui.Column().Key("meetings-blank-paste-panel").
					Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(14, 16), mygostyle.Gap(10), mygostyle.Radius(10), mygostyle.Background(pal.SidebarBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border)).
					Children(func() {
						ui.Text("粘贴会议转写文本或笔记，立即解析时间轴并提炼纪要").Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink))
						ui.TextArea(p.blankPasteDraftSig).
							Placeholder("在此粘贴转写稿或原始会议记录（支持 [00:12] 发言人：内容 格式）…").
							Lines(5, 10).
							Key("meetings-blank-paste-input").
							Style(mygostyle.Width(mygostyle.Fill))
						ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Justify(mygostyle.End)).Children(func() {
							cancelBtn := smallGhostButton(pal, "welcome-paste-cancel", "", "取消")
							cancelBtn.OnClick(func() {
								p.blankPasteMode = false
								p.bump()
							})
							saveOnlyBtn := smallGhostButton(pal, "welcome-paste-commit", "file", "创建并保存").
								Disabled(func() bool { return strings.TrimSpace(p.blankPasteDraftSig.Get()) == "" })
							saveOnlyBtn.OnClick(func() {
								txt := p.blankPasteDraftSig.Peek()
								if strings.TrimSpace(txt) == "" {
									return
								}
								p.blankPasteMode = false
								p.blankPasteDraftSig.Set("")
								p.bump()
								p.createBlankMeetingDraftAsync(txt, false)
							})
							sumBtn := primaryAccentButtonReactive(pal, "welcome-paste-summarize", "sparkles", "提炼纪要", func() bool {
								return snap.Summarizing || strings.TrimSpace(p.blankPasteDraftSig.Get()) == ""
							}).Style(mygostyle.Height(28))
							sumBtn.OnClick(func() {
								txt := p.blankPasteDraftSig.Peek()
								if strings.TrimSpace(txt) == "" || snap.Summarizing {
									return
								}
								p.blankPasteMode = false
								p.blankPasteDraftSig.Set("")
								p.bump()
								p.createBlankMeetingDraftAsync(txt, true)
							})
						})
					})
			}
		})
}

// renderDualPaneStudio renders State B: true full-height independent dual-pane editorial studio
// (Left 36% soft flowing transcript timeline + Right 64% calm borderless editorial document paper),
// with ZERO outer scrolling! Matches original MeetingsPage.tsx .mtg-dual-stage 1:1.
func (p *Page) renderDualPaneStudio(pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	c := ui.Current()
	isLiveDraft := false
	var rec api.MeetingRecord
	if selected != nil {
		rec = *selected
	} else {
		isLiveDraft = true
		liveTitle := strings.TrimSpace(p.blankTitleSig.Peek())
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
		if p.editTitleSig.Peek() == "" {
			p.editTitleSig.Set(liveTitle)
		}
		if p.editDateSig.Peek() == "" {
			p.editDateSig.Set(todayDateString())
		}
	}

	sizeReader := c.Size()
	showSplitMemo := ui.NewMemo(func() bool {
		availW := sizeReader.Get().Width
		return availW == 0 || availW >= 960
	})
	leftWidthAttr := mygostyle.Width(func() float32 {
		availW := sizeReader.Get().Width
		if availW <= 0 {
			return 380
		}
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
		return calc
	})

	ui.Dynamic(func() {
		if showSplitMemo.Get() {
			ui.Row().Key("meetings-dual-studio").
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.MinHeight(0)).
				Children(func() {
					// Left 37%: Independent full-height flowing transcript timeline column
					p.renderDualPaneTranscriptCol(pal, snap, rec, isLiveDraft, leftWidthAttr)
					// Right 63%: Independent full-height editorial document paper
					p.renderDualPaneEditorCol(pal, snap, rec, isLiveDraft)
				})
		} else {
			// Narrow window: full-height editorial paper (user can switch to "转写原文" underline tab or full-screen transcript)
			p.renderDualPaneEditorCol(pal, snap, rec, isLiveDraft)
		}
	})
}

func (p *Page) renderDualPaneTranscriptCol(
	pal theme.Palette,
	snap pageSnapshot,
	rec api.MeetingRecord,
	isLiveDraft bool,
	widthAttr mygostyle.Attr,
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

	ui.Column().Key("meetings-studio-transcript-col").
		Style(widthAttr, mygostyle.Height(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.Background(pal.SidebarBg), mygostyle.BorderColor(pal.Border), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 1, 0, 0)).
		Children(func() {
			// Fixed 42px Left Column Header
			ui.Row().Key("inline-transcript-header").
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(42), mygostyle.Padding(0, 14), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(pal.Border), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					if showLive {
						theme.StatusDot(pal.Red, 6.5)
						ui.Text("实时转写").Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink), mygostyle.NoWrap(true))
					} else {
						if svg := theme.Icon("mic"); svg != nil {
							ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Muted), mygostyle.NoShrink(true))
						}
						ui.Text("转写时间轴").Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink), mygostyle.NoWrap(true))
					}
					if len(segs) > 0 {
						ui.Textf("%d", len(segs)).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
					}

					ui.Spacer()

					if showLive {
						folBg := mygostyle.Transparent
						folCol := pal.Subtle
						if p.followScroll {
							folBg = pal.OrangeSoft
							folCol = pal.Orange
						}
						folBtn := ui.Row().Key("inline-follow-toggle").
							Style(mygostyle.Height(22), mygostyle.Padding(0, 7), mygostyle.Align(mygostyle.Center), mygostyle.Radius(5), mygostyle.Background(folBg), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true)).
							Label("跟随最新")
						folBtn.Children(func() {
							ui.Text("跟随最新").Style(mygostyle.FontSize(11), mygostyle.TextColor(folCol), mygostyle.NoWrap(true))
						})
						folBtn.OnClick(func() {
							p.followScroll = !p.followScroll
							p.bump()
						})
					}

					vpLabel := fmt.Sprintf("声纹库 (%d)", len(snap.SpeakerProfiles))
					vpBtn := ui.Row().Key("inline-open-voiceprints").
						Style(
							mygostyle.Height(22), mygostyle.Padding(0, 6), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center),
							mygostyle.Radius(5), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
							mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
						).
						Label(vpLabel).
						Tooltip("管理已录入的本地声纹档案与声纹识别引擎")
					vpBtn.Children(func() {
						ui.Text(vpLabel).Style(mygostyle.FontSize(11), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
					})
					vpBtn.OnClick(func() {
						p.SetTab(TabSettings)
					})

					fullBtn := ui.Row().Key("inline-open-full-transcript").
						Style(
							mygostyle.Height(22), mygostyle.Padding(0, 6), mygostyle.Align(mygostyle.Center),
							mygostyle.Radius(5), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
							mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
						).
						Label("实时转写").
						Tooltip("展开全屏转写搜索与校对视图")
					fullBtn.Children(func() {
						ui.Text("全屏 →").Style(mygostyle.FontSize(11), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
					})
					fullBtn.OnClick(func() {
						p.SetTab(TabTranscript)
					})
				})

			// Compact Speaker Filter & Batch Rename Strip (only when speakers exist)
			if len(buckets) > 0 {
				ui.Column().Key("inline-speaker-bar-"+rec.ID).
					Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 12), mygostyle.Gap(6), mygostyle.BorderColor(pal.Border), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Row().Key("inline-speaker-chips-"+rec.ID).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(4), mygostyle.Wrap(true), mygostyle.Align(mygostyle.Center)).Children(func() {
							allChip := segmentedChip(pal, "inline-spk-all", fmt.Sprintf("全部 · %d", len(segs)), p.transcriptSpeakerFilt == "").Style(mygostyle.Height(21), mygostyle.Padding(0, 7))
							allChip.OnClick(func() {
								p.transcriptSpeakerFilt = ""
								p.speakerBatchRenameSig.Set("")
								p.speakerBatchSaveVpSig.Set(false)
								p.bump()
							})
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
								weight := mygostyle.Regular
								if isActive {
									bg = pal.OrangeSoft
									fg = pal.Orange
									border = pal.Orange
									weight = mygostyle.Bold
								}
								chipAttrs := []mygostyle.Attr{
									mygostyle.Height(21), mygostyle.Padding(0, 7), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center),
									mygostyle.Radius(6), mygostyle.Background(bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(border),
									mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
								}
								if !isActive {
									chipAttrs = append(chipAttrs, mygostyle.Hover(mygostyle.Background(pal.CardHover), mygostyle.BorderColor(pal.BorderStrong)))
								}
								chip := ui.Row().Key(fmt.Sprintf("inline-spk-filter-%d", i)).
									Style(chipAttrs...).
									Label(accLbl).
									Tooltip("点击筛选该发言人并可批量改名或记住声纹")
								chip.Children(func() {
									if b.HasVP {
										theme.StatusDot(pal.Emerald, 5)
									}
									ui.Text(plainLbl).Style(mygostyle.FontSize(11), mygostyle.FontWeight(weight), mygostyle.TextColor(fg), mygostyle.NoWrap(true))
								})
								chip.OnClick(func() {
									if isActive {
										p.transcriptSpeakerFilt = ""
										p.speakerBatchRenameSig.Set("")
										p.speakerBatchSaveVpSig.Set(false)
									} else {
										p.transcriptSpeakerFilt = b.Key
										if b.IsEmpty {
											p.speakerBatchRenameSig.Set("")
										} else {
											p.speakerBatchRenameSig.Set(b.Label)
										}
									}
									p.bump()
								})
							}
							if hiddenSingletons > 0 {
								moreBtn := segmentedChip(pal, "inline-spk-more", fmt.Sprintf("+%d 匿名", hiddenSingletons), false).Style(mygostyle.Height(21), mygostyle.Padding(0, 7))
								moreBtn.OnClick(func() {
									p.showAllSingletons = true
									p.bump()
								})
							} else if p.showAllSingletons && anonSingletons > 6 {
								lessBtn := segmentedChip(pal, "inline-spk-less", "收起匿名", false).Style(mygostyle.Height(21), mygostyle.Padding(0, 7))
								lessBtn.OnClick(func() {
									p.showAllSingletons = false
									p.bump()
								})
							}
						})

						if activeBucket != nil {
							bucketCopy := *activeBucket
							firstSegID, hasNonMic := p.bucketHasNonMicSegment(segs, bucketCopy)
							canBatchVp := snap.DiarizationSessionID != "" && vpReady && hasNonMic
							submitBatch := func() {
								nextName := strings.TrimSpace(p.speakerBatchRenameSig.Peek())
								if nextName == "" || nextName == bucketCopy.Label {
									return
								}
								saveVp := canBatchVp && p.speakerBatchSaveVpSig.Peek()
								p.batchReplaceSpeakerInMeeting(recPtr, bucketCopy, nextName, saveVp, firstSegID)
								p.transcriptSpeakerFilt = nextName
								p.speakerBatchSaveVpSig.Set(false)
								p.bump()
							}
							ui.Column().Key("inline-speaker-batch-bar").
								Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(7, 8), mygostyle.Gap(6), mygostyle.Radius(7), mygostyle.Background(pal.CardBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border)).
								Children(func() {
									ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center)).Children(func() {
										ui.TextInput(p.speakerBatchRenameSig).
											Placeholder("批量改名「"+bucketCopy.Label+"」…").
											OnSubmit(submitBatch).
											Key("inline-batch-rename-input").
											Style(mygostyle.FontSize(11.5), mygostyle.Height(26), mygostyle.Grow(1), mygostyle.MinWidth(80))
										renBtn := primaryAccentButtonReactive(
											pal,
											"inline-batch-rename-btn",
											"check",
											fmt.Sprintf("改名 (%d)", bucketCopy.Count),
											func() bool {
												v := strings.TrimSpace(p.speakerBatchRenameSig.Get())
												return v == "" || v == bucketCopy.Label
											},
										).Style(mygostyle.Height(26), mygostyle.Padding(0, 8))
										renBtn.OnClick(submitBatch)
									})
									ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
										if canBatchVp {
											ui.Checkbox(p.speakerBatchSaveVpSig, "记住声纹").Key("inline-batch-savevp")
										}
										if !bucketCopy.IsEmpty && !bucketCopy.IsGeneric {
											anonBtn := smallGhostButton(pal, "inline-batch-anon-btn", "x", "转为匿名").Style(mygostyle.Height(22), mygostyle.Padding(0, 7))
											anonBtn.OnClick(func() {
												p.batchReplaceSpeakerInMeeting(recPtr, bucketCopy, "", false, "")
												p.transcriptSpeakerFilt = ""
												p.speakerBatchRenameSig.Set("")
												p.speakerBatchSaveVpSig.Set(false)
												p.bump()
											})
										}
									})
								})
						}
					})
			}

			// Independent Full-Height Borderless Flowing Transcript Scroll
			ui.ScrollView().Key("inline-transcript-scroll-"+rec.ID).
				Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).
				Children(func() {
					ui.Column().
						Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 8, 84, 8), mygostyle.Gap(2)).
						Children(func() {
							if len(filtered) == 0 && (!showLive || strings.TrimSpace(snap.Recording.LiveText) == "") {
								ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(28, 12), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
									if rawFallback != "" {
										ui.Text(rawFallback).Style(mygostyle.FontSize(12.5), mygostyle.LineHeight(1.65), mygostyle.TextColor(pal.Muted))
									} else if showLive {
										ui.Text("正在聆听音频流，语音识别结果将实时流式呈现…").Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Subtle))
									} else {
										ui.Text("暂无转写片段，可在下方直接补充会议笔记。").Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Subtle))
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

								rowBg := mygostyle.Transparent
								if highlighted || isEditingSpeaker || isEditingText {
									rowBg = pal.OrangeSoft
								} else if seg.Bookmarked {
									rowBg = pal.AmberSoft
								}

								rowHover := ui.NewSignal(false).OwnedWrite()
								rowAttrs := []mygostyle.Attr{
									mygostyle.Width(mygostyle.Fill), mygostyle.Padding(7, 8, 7, 6), mygostyle.Gap(8),
									mygostyle.Align(mygostyle.Stretch), mygostyle.Radius(7), mygostyle.Background(rowBg),
								}
								if !highlighted && !isEditingSpeaker && !isEditingText && !seg.Bookmarked {
									rowAttrs = append(rowAttrs, mygostyle.Hover(mygostyle.Background(pal.CardHover)))
								}
								row := ui.Row().Key(fmt.Sprintf("inline-seg-%d-%s", idx, key)).
									Style(rowAttrs...).
									OnHover(func(in bool) { rowHover.Set(in) })

								row.Children(func() {
									// Subtle 2px left status accent bar (bookmark / highlight only)
									barCol := mygostyle.Transparent
									if highlighted {
										barCol = pal.Orange
									} else if seg.Bookmarked {
										barCol = pal.Amber
									}
									ui.Box().Style(mygostyle.Width(2), mygostyle.Radius(1), mygostyle.Background(barCol), mygostyle.NoShrink(true))

									// Clean muted monospace timestamp column (NO noisy dark LCD pill!)
									tsHover := ui.NewSignal(false).OwnedWrite()
									tsTip := "点击高亮该片段 " + ts
									if hasAudio {
										tsTip = "点击定位音频进度至 " + ts
									}
									tsHit := ui.Box().Key("inline-seg-ts-"+key).
										Style(mygostyle.Width(38), mygostyle.Padding(2, 0, 0, 0), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true)).
										Label("预览定位 " + ts).
										Tooltip(tsTip).
										OnHover(func(in bool) { tsHover.Set(in) })
									tsHit.Children(func() {
										ui.Text(ts).Style(
											mygostyle.Font("monospace"), mygostyle.FontSize(11),
											mygostyle.TextColor(func() mygostyle.Color {
												if highlighted || tsHover.Get() {
													return pal.Orange
												}
												return pal.Subtle
											}),
											mygostyle.NoWrap(true),
										)
									})
									tsHit.OnClick(func() {
										p.highlightedSegmentID = seg.ID
										if hasAudio {
											p.player.seekSeconds(seg.Seconds)
											p.waveLocalRev().Notify()
											p.pushToast("已定位音频至 "+ts, state.ToastInfo)
										}
										p.bump()
									})

									// Flowing utterance column: inline speaker header + clean text
									ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(3)).Children(func() {
										ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center)).Children(func() {
											if isEditingSpeaker {
												badgePill(pal, "修改发言人 / 记声纹", pal.Orange, mygostyle.Hex("#FFFFFF"))
											} else if seg.Kind == "note" {
												badgePill(pal, "笔记", pal.VioletSoft, pal.Violet)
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
												spkHover := ui.NewSignal(false).OwnedWrite()
												spkBtn := ui.Row().Key("inline-seg-spk-"+key).
													Style(
														mygostyle.Height(20), mygostyle.Padding(0, 5, 0, 2), mygostyle.Gap(4),
														mygostyle.Align(mygostyle.Center), mygostyle.Radius(4),
														mygostyle.Hover(mygostyle.Background(pal.CardBg)),
														mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Shrink(1), mygostyle.MinWidth(0),
													).
													Label("修改发言人 " + displaySpk).
													Tooltip(spkTip).
													OnHover(func(in bool) { spkHover.Set(in) })
												spkBtn.Children(func() {
													if seg.ProfileID != "" {
														theme.StatusDot(pal.Emerald, 5)
													}
													ui.Text(displaySpk).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(spkCol), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
													ui.Show(spkHover.Get, func() {
														if svg := theme.Icon("edit"); svg != nil {
															ui.Icon(svg).Style(mygostyle.FontSize(9.5), mygostyle.TextColor(pal.Orange), mygostyle.NoShrink(true))
														}
													})
												})
												spkBtn.OnClick(func() {
													p.startEditingSpeaker(seg)
													p.bump()
												})
											}

											ui.Spacer()

											// Subtle hover-only text edit & pin bookmark icons (always visible if bookmarked)
											if !isLiveDraft && !isEditingText {
												ui.Show(rowHover.Get, func() {
													editBtn := ui.Box().Key("inline-seg-edit-"+key).
														Style(
															mygostyle.Width(20), mygostyle.Height(18), mygostyle.Radius(4),
															mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
															mygostyle.Hover(mygostyle.Background(pal.WellBg)),
															mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
														).
														Label("编辑片段 " + ts).
														Tooltip("修正转写文字")
													editBtn.Children(func() {
														if svg := theme.Icon("edit"); svg != nil {
															ui.Icon(svg).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(pal.Muted))
														}
													})
													editBtn.OnClick(func() {
														p.editingSegID = seg.ID
														p.editingSegTextSig.Set(seg.Text)
														p.editingSpeakerSegID = ""
														p.bump()
													})
												})
											}

											if !isLiveDraft {
												ui.Show(func() bool { return seg.Bookmarked || rowHover.Get() }, func() {
													bmIcon := ui.Box().Key(fmt.Sprintf("inline-seg-bm-%d-%s", idx, key)).
														Style(
															mygostyle.Width(20), mygostyle.Height(18), mygostyle.Radius(4),
															mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
															mygostyle.Hover(mygostyle.Background(pal.AmberSoft)),
															mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
														).
														Label("快捷标记重点 " + ts).
														Tooltip("标记或取消重点片段")
													bmIcon.Children(func() {
														icCol := pal.Subtle
														if seg.Bookmarked {
															icCol = pal.Amber
														}
														if svg := theme.Icon("pin"); svg != nil {
															ui.Icon(svg).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(icCol))
														}
													})
													bmIcon.OnClick(func() {
														p.toggleSegmentBookmark(rec, seg.ID)
													})
												})
											}
										})

										if isEditingSpeaker {
											p.renderInlineSpeakerEditor(pal, snap, recPtr, seg, suggestions, vpReady, "inline-"+key)
										}

										if isEditingText && !isLiveDraft {
											ui.Column().Key("inline-seg-editbox-"+key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5)).Children(func() {
												ui.TextArea(p.editingSegTextSig).
													Lines(2, 5).
													Key("inline-seg-editinput-"+key).
													Style(mygostyle.FontSize(12.5), mygostyle.Width(mygostyle.Fill))
												ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5), mygostyle.Justify(mygostyle.End)).Children(func() {
													cancelBtn := smallGhostButton(pal, "inline-seg-edit-cancel-"+key, "", "取消").Style(mygostyle.Height(24), mygostyle.Padding(0, 8))
													cancelBtn.OnClick(func() {
														p.editingSegID = ""
														p.bump()
													})
													saveBtn := primaryAccentButtonReactive(pal, "inline-seg-edit-save-"+key, "check", "保存转写", func() bool {
														return strings.TrimSpace(p.editingSegTextSig.Get()) == ""
													}).Style(mygostyle.Height(24), mygostyle.Padding(0, 8))
													saveBtn.OnClick(func() {
														nextTxt := strings.TrimSpace(p.editingSegTextSig.Peek())
														if nextTxt == "" {
															return
														}
														p.editingSegID = ""
														p.bump()
														p.updateSegmentText(rec, seg.ID, nextTxt)
													})
												})
											})
										} else {
											txtBox := ui.Box().Key("inline-seg-txt-" + key).Style(mygostyle.Width(mygostyle.Fill))
											txtBox.Children(func() {
												ui.Text(seg.Text).Style(mygostyle.FontSize(13), mygostyle.LineHeight(1.65), mygostyle.TextColor(pal.Ink))
											})
											txtBox.OnClick(func() {
												if !isEditingSpeaker {
													p.highlightedSegmentID = seg.ID
													if hasAudio {
														p.player.seekSeconds(seg.Seconds)
														p.waveLocalRev().Notify()
														p.pushToast("已定位音频至 "+ts, state.ToastInfo)
													}
													p.bump()
												}
											})
										}
									})
								})
							}

							// Live streaming partial utterance (subtle left orange pulse bar, zero heavy box)
							if showLive && strings.TrimSpace(snap.Recording.LiveText) != "" {
								ui.Row().Key("inline-live-partial").
									Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 8, 8, 6), mygostyle.Gap(8), mygostyle.Align(mygostyle.Stretch), mygostyle.Radius(7), mygostyle.Background(pal.OrangeSoft)).
									Children(func() {
										ui.Box().Style(mygostyle.Width(2), mygostyle.Radius(1), mygostyle.Background(pal.Orange), mygostyle.NoShrink(true))
										ui.Text(formatClock(snap.Recording.LiveStartSec)).
											Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(pal.Orange), mygostyle.Width(38), mygostyle.NoShrink(true))
										ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
											ui.Text("实时识别中…").Style(mygostyle.FontSize(11), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Orange))
											ui.Text(snap.Recording.LiveText).Style(mygostyle.FontSize(13), mygostyle.LineHeight(1.6), mygostyle.TextColor(pal.Ink))
										})
									})
							}
						})
				})

			// Compact Noosphere Whispers strip (pinned quietly above quick note when present)
			if len(snap.Whispers) > 0 {
				ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(6, 10), mygostyle.BorderColor(pal.Border), mygostyle.NoShrink(true), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
					p.renderWhispersCard(pal, snap.Whispers, recPtr)
				})
			}

			// Pinned Bottom Quick-Note Composer (1:1 MeetingsPage.tsx:1507)
			if !isLiveDraft {
				ui.Box().Key("inline-quick-note-wrap").
					Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 12), mygostyle.Background(pal.SidebarBg), mygostyle.BorderColor(pal.Border), mygostyle.NoShrink(true), mygostyle.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						p.renderQuickNoteComposer(pal, snap, rec, "inline")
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
func (p *Page) renderDualPaneEditorCol(pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord, isLiveDraft bool) {
	isLiveForThis := isRecordingState(snap.Recording.State) &&
		(isLiveDraft || (snap.Recording.MeetingID != "" && snap.Recording.MeetingID == rec.ID))
	hasAudio := !isLiveDraft && len(audioAttachmentsOf(rec)) > 0
	var selPtr *api.MeetingRecord
	if !isLiveDraft {
		selPtr = &rec
	}

	ui.Box().Key("meetings-paper-host").
		Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.MinHeight(0), mygostyle.Background(pal.CardBg)).
		Children(func() {
			ui.ScrollView().Key("meetings-paper-scroll").
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(pal.CardBg)).
				Children(func() {
					ui.Column().Key("meetings-paper-center").
						Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Padding(26, 36, 108, 36)).
						Children(func() {
							ui.Column().Key("meetings-paper-measure").
								Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxWidth(740), mygostyle.Gap(18)).
								Children(func() {
									// 1. Conditional Audio Waveform Player — ONLY when an actual audio file attachment exists!
									if hasAudio {
										p.renderWaveformPlayer(pal, &rec)
									}

									// 2. Borderless 24px Bold Editorial Title + Calm Metadata Strip
									ui.Column().Key("meetings-paper-header").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10)).Children(func() {
										ui.TextInput(p.editTitleSig).
											Placeholder("未命名会议").
											OnChange(func() {
												if !isLiveDraft {
													p.markEditDirty()
												}
											}).
											Key("meetings-edit-title").
											Style(mygostyle.FontSize(24), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink), mygostyle.PlaceholderColor(pal.Subtle), mygostyle.Background(mygostyle.Transparent), mygostyle.BorderWidth(0), mygostyle.BorderColor(mygostyle.Transparent), mygostyle.Padding(0), mygostyle.Width(mygostyle.Fill))

										// Line A: Date · Participants · Workspace Link (quiet inline borderless fields)
										ui.Row().Key("meetings-paper-meta-row").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
											ui.TextInput(p.editDateSig).
												Placeholder("YYYY-MM-DD").
												OnChange(func() {
													if !isLiveDraft {
														p.markEditDirty()
													}
												}).
												Key("meetings-edit-date").
												Style(mygostyle.Font("monospace"), mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted), mygostyle.PlaceholderColor(pal.Subtle), mygostyle.Background(mygostyle.Transparent), mygostyle.BorderWidth(0), mygostyle.BorderColor(mygostyle.Transparent), mygostyle.Padding(2, 0), mygostyle.Width(76))

											ui.Text("·").Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Subtle))

											ui.TextInput(p.editParticipantsSig).
												Placeholder("添加参会人…").
												OnChange(func() {
													if !isLiveDraft {
														p.markEditDirty()
													}
												}).
												Key("meetings-edit-participants").
												Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted), mygostyle.PlaceholderColor(pal.Subtle), mygostyle.Background(mygostyle.Transparent), mygostyle.BorderWidth(0), mygostyle.BorderColor(mygostyle.Transparent), mygostyle.Padding(2, 0), mygostyle.Grow(1), mygostyle.MinWidth(110))

											ui.Dynamic(func() {
												if p.store != nil {
													_ = p.store.SessionsSig().Get()
												}
												projOpts := p.projectWorkspaceOptions()
												if len(projOpts) == 0 && p.editWorkspace == "" {
													return
												}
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
												wsBtn := ui.Row().Key("meetings-workspace-toggle").
													Style(
														mygostyle.Height(24), mygostyle.Padding(0, 7), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center),
														mygostyle.Radius(5), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
														mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
													).
													Label(wsLbl).
													Tooltip("关联到工作空间，便于周报归类与导出")
												wsBtn.Children(func() {
													if svg := theme.Icon("folder"); svg != nil {
														ui.Icon(svg).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Subtle))
													}
													col := pal.Subtle
													if p.editWorkspace != "" {
														col = pal.Muted
													}
													ui.Text(wsLbl).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(col), mygostyle.NoWrap(true))
												})
												wsBtn.OnClick(func() {
													p.workspacePickerOpen = !p.workspacePickerOpen
													p.bump()
												})
											})
										})

										// Expandable Workspace Link Picker Row
										if p.workspacePickerOpen {
											ui.Dynamic(func() {
												if p.store != nil {
													_ = p.store.SessionsSig().Get()
												}
												projOpts := p.projectWorkspaceOptions()
												if len(projOpts) == 0 {
													return
												}
												ui.Row().Key("meetings-workspace-picker").
													Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(7, 10), mygostyle.Gap(5), mygostyle.Wrap(true), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Background(pal.WellBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border)).
													Children(func() {
														ui.Text("关联空间：").Style(mygostyle.FontSize(11), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
														noneChip := segmentedChip(pal, "ws-pick-none", "不关联", p.editProjectKey == "" && p.editWorkspace == "").Style(mygostyle.Height(22))
														noneChip.OnClick(func() {
															p.editProjectKey = ""
															p.editWorkspace = ""
															p.workspacePickerOpen = false
															if !isLiveDraft {
																p.markEditDirty()
															}
															p.bump()
														})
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
															chip := segmentedChip(pal, fmt.Sprintf("ws-pick-%d", i), name, active).Style(mygostyle.Height(22))
															chip.OnClick(func() {
																p.editProjectKey = key
																p.editWorkspace = po.Workspace
																p.workspacePickerOpen = false
																if !isLiveDraft {
																	p.markEditDirty()
																}
																p.bump()
															})
														}
													})
											})
										}

										// Line B: Status · Duration · Model/Sync · Template Style ... Quiet Editorial AI Actions
										ui.Row().Key("meetings-paper-actions-row").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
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
												stAttrs := []mygostyle.Attr{
													mygostyle.Height(22), mygostyle.Padding(0, 6, 0, 2), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center),
													mygostyle.Radius(5), mygostyle.NoShrink(true),
												}
												if st != FilterRecording {
													stAttrs = append(stAttrs, mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Hover(mygostyle.Background(pal.CardHover)))
												} else {
													stAttrs = append(stAttrs, mygostyle.Cursor(mygostyle.CursorDefault))
												}
												stBtn := ui.Row().Key("meetings-status-toggle-pill").
													Style(stAttrs...).
													Label("切换会议状态").
													Tooltip("点击切换「已完成 / 待整理」状态")
												stBtn.Children(func() {
													theme.StatusDot(stCol, 6)
													ui.Text(meetingStatusLabel(st)).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(stCol), mygostyle.NoWrap(true))
												})
												stBtn.OnClick(func() {
													if st != FilterRecording {
														next := p.mergedRecordForSave(rec)
														wantDone := st != FilterCompleted
														next.Completed = &wantDone
														p.saveCurrentMeetingAsync(next)
													}
												})
											}

											if rec.DurationSeconds > 0 {
												ui.Text("· "+formatClock(rec.DurationSeconds)).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
											}
											if rec.Model != "" {
												ui.Text("· "+rec.Model).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
											}

											// Compact style cycler (简洁汇报 -> 详尽纪要 -> 技术评审)
											nextStyle := "detailed"
											switch p.settingsSummaryStyle {
											case "detailed":
												nextStyle = "technical"
											case "technical":
												nextStyle = "concise"
											}
											styleBtn := ui.Row().Key("minutes-style-cycle").
												Style(
													mygostyle.Height(22), mygostyle.Padding(0, 6), mygostyle.Align(mygostyle.Center),
													mygostyle.Radius(5), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
													mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
												).
												Label("纪要风格 " + summaryStyleLabel(p.settingsSummaryStyle)).
												Tooltip("点击切换总结风格：简洁汇报 / 详尽纪要 / 技术评审")
											styleBtn.Children(func() {
												ui.Text("· "+summaryStyleLabel(p.settingsSummaryStyle)+" ▾").Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
											})
											styleBtn.OnClick(func() {
												p.settingsSummaryStyle = nextStyle
												p.bump()
											})

											ui.Spacer()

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
												sumBtn := ui.Row().Key("minutes-summarize-btn").
													Style(mygostyle.Height(26), mygostyle.Padding(0, 9), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center), mygostyle.Radius(6), mygostyle.Background(pal.OrangeSoft), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true)).
													Disabled(snap.Summarizing).
													Label("生成纪要").
													Tooltip("使用 AI 重新提炼完整会议纪要、议题与待办")
												sumBtn.Children(func() {
													if snap.Summarizing {
														theme.LiveSpinner(pal, 11)
													} else if svg := theme.Icon("sparkle"); svg != nil {
														ui.Icon(svg).Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Orange))
													}
													ui.Text(sumLabel).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Orange), mygostyle.NoWrap(true))
												})
												sumBtn.OnClick(func() {
													if !snap.Summarizing {
														p.summarizeMeetingAsync(rec)
													}
												})

												triageLabel := "智能分诊"
												if snap.Triaging {
													triageLabel = "分诊中…"
												}
												triageAttrs := []mygostyle.Attr{
													mygostyle.Height(26), mygostyle.Padding(0, 7), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center),
													mygostyle.Radius(6), mygostyle.NoShrink(true),
												}
												if snap.Triaging {
													triageAttrs = append(triageAttrs, mygostyle.Cursor(mygostyle.CursorDefault))
												} else {
													triageAttrs = append(triageAttrs, mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Hover(mygostyle.Background(pal.CardHover)))
												}
												triageBtn := ui.Row().Key("minutes-triage-btn").
													Style(triageAttrs...).
													Disabled(snap.Triaging).
													Label("智能分诊").
													Tooltip("研判会议结论并给出推进建议")
												triageBtn.Children(func() {
													if svg := theme.Icon("bolt"); svg != nil {
														ui.Icon(svg).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Muted))
													}
													ui.Text(triageLabel).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
												})
												triageBtn.OnClick(func() {
													if !snap.Triaging {
														p.triageMeetingAsync(rec)
													}
												})

												shareBtn := ui.Row().Key("minutes-share-chat-btn").
													Style(
														mygostyle.Height(26), mygostyle.Padding(0, 7), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center),
														mygostyle.Radius(6), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
														mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
													).
													Label("发送到对话").
													Tooltip("将会议纪要发送到指定 AI 对话继续讨论或跟进")
												shareBtn.Children(func() {
													if svg := theme.Icon("send"); svg != nil {
														ui.Icon(svg).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Muted))
													}
													ui.Text("发送到对话").Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
												})
												shareBtn.OnClick(func() {
													merged := p.mergedRecordForSave(rec)
													md := buildScopedExportMarkdown(merged, p.exportScope)
													payload := fmt.Sprintf("以下是会议《%s》的纪要内容，请协助梳理重点并制定后续推进计划：\n\n%s", merged.Title, md)
													p.openDispatchToChatModal("分享会议纪要：《"+merged.Title+"》", payload)
												})
											}
										})
									})

									// 3. Smart Triage Result Banner (when active)
									if !isLiveDraft && snap.TriageMeetingID == rec.ID && len(snap.TriageResult) > 0 {
										p.renderTriageResultCard(pal, snap.TriageResult)
									}

									// 4. Clean 3-Tab Underline Switcher Inside Document Paper (1:1 MeetingsPage.tsx:1714-1742)
									structLbl := "会议纪要"
									if isLiveForThis {
										structLbl = "实时纪要"
									}
									docTabs := []struct {
										id, label string
									}{
										{"structured", structLbl},
										{"transcript", "转写原文"},
										{"markdown", "Markdown 原文"},
									}
									if p.docTab == "" {
										p.docTab = "structured"
									}
									ui.Row().Key("meetings-doc-tabs").
										Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(20), mygostyle.Align(mygostyle.End), mygostyle.BorderColor(pal.Border), mygostyle.BorderWidth(0, 0, 1, 0)).
										Children(func() {
											for _, dt := range docTabs {
												dt := dt
												act := p.docTab == dt.id
												tabHover := ui.NewSignal(false).OwnedWrite()
												weight := mygostyle.Regular
												if act {
													weight = mygostyle.Bold
												}
												tabEl := ui.Column().Key("doc-tab-"+dt.id).
													Style(mygostyle.Gap(7), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true)).
													Label(dt.label).
													OnHover(func(in bool) { tabHover.Set(in) })
												tabEl.Children(func() {
													ui.Text(dt.label).Style(
														mygostyle.FontSize(13), mygostyle.FontWeight(weight),
														mygostyle.TextColor(func() mygostyle.Color {
															if act || tabHover.Get() {
																return pal.Ink
															}
															return pal.Muted
														}),
														mygostyle.NoWrap(true),
													)
													indCol := mygostyle.Transparent
													if act {
														indCol = pal.Orange
													}
													ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(2), mygostyle.Radius(1), mygostyle.Background(indCol))
												})
												tabEl.OnClick(func() {
													p.docTab = dt.id
													p.bump()
												})
											}
										})

									// 5. Document Tab Content (ZERO duplication between structured minutes and Markdown!)
									switch p.docTab {
									case "transcript":
										p.renderDocTranscriptReader(pal, snap, rec, isLiveDraft)
									case "markdown":
										p.renderDocMarkdownPane(pal, snap, rec, isLiveDraft)
									default:
										p.renderDocStructuredMinutes(pal, snap, rec, isLiveDraft, isLiveForThis)
									}
								})
						})
				})
			// Floating bottom-center glass recording dock centered cleanly over the editorial paper
			p.renderFloatingRecordingDock(pal, snap, selPtr)
		})
}

func (p *Page) renderDocStructuredMinutes(
	pal theme.Palette,
	snap pageSnapshot,
	rec api.MeetingRecord,
	isLiveDraft, isLiveForThis bool,
) {
	hasSummary := strings.TrimSpace(p.editNotesSig.Peek()) != "" || strings.TrimSpace(rec.Summary) != ""
	hasTopics := len(rec.Topics) > 0
	hasDecisionsOrRisks := len(rec.Decisions) > 0 || len(rec.Risks) > 0
	hasMarkdownOnly := !hasSummary && !hasTopics && !hasDecisionsOrRisks && strings.TrimSpace(rec.MinutesMarkdown) != ""

	if isLiveForThis && !hasSummary && !hasTopics && !hasDecisionsOrRisks && !hasMarkdownOnly {
		ui.Column().Key("meetings-live-waiting-summary").
			Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(24, 0), mygostyle.Gap(8)).
			Children(func() {
				ui.Row().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
					theme.LiveSpinner(pal, 13)
					ui.Text("正在实时聆听并提炼会议纪要…").Style(mygostyle.FontSize(14), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink))
				})
				ui.Text("左侧实时记录每句话与发言人声纹；每隔设定周期或结束录制后，这里会自动生成结构化摘要、议题脉络、关键决议与待办清单。").
					Style(mygostyle.FontSize(13), mygostyle.LineHeight(1.7), mygostyle.TextColor(pal.Muted))
			})
		return
	}

	// Legacy Markdown-only meeting fallback so content is immediately readable and natively selectable/copyable.
	if hasMarkdownOnly {
		ui.Column().Key("meetings-md-fallback-view").Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
			markdown.View(strings.TrimSpace(rec.MinutesMarkdown), &p.mdOpts)
		})
	} else {
		// Section 1: 核心摘要 (borderless crisp prose, click "编辑" for inline edit)
		ui.Column().Key("meetings-section-summary").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Gap(8)).Children(func() {
				ui.Text("核心摘要").Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Muted))
				ui.Spacer()
				if !isLiveDraft {
					editLbl := "编辑"
					if p.editingSummary {
						editLbl = "完成"
					}
					edBtn := ui.Row().Key("summary-edit-toggle").
						Style(
							mygostyle.Height(22), mygostyle.Padding(0, 7), mygostyle.Align(mygostyle.Center),
							mygostyle.Radius(5), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
							mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
						).
						Label("编辑摘要")
					edBtn.Children(func() {
						ui.Text(editLbl).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
					})
					edBtn.OnClick(func() {
						p.editingSummary = !p.editingSummary
						p.bump()
					})
				}
			})

			if p.editingSummary && !isLiveDraft {
				ui.TextArea(p.editNotesSig).
					Placeholder("输入核心摘要或会后补充备注，停止输入后自动保存…").
					Lines(3, 8).
					OnChange(func() { p.markEditDirty() }).
					Key("meetings-edit-notes").
					Style(mygostyle.FontSize(13.5), mygostyle.Width(mygostyle.Fill))
			} else {
				summaryText := strings.TrimSpace(p.editNotesSig.Peek())
				if summaryText == "" {
					summaryText = strings.TrimSpace(rec.Summary)
				}
				if summaryText != "" {
					ui.Column().Key("meetings-summary-prose").Style(mygostyle.Width(mygostyle.Fill)).Selectable().Children(func() {
						ui.Text(summaryText).Style(mygostyle.FontSize(14), mygostyle.LineHeight(1.75), mygostyle.TextColor(pal.Ink))
					})
				} else {
					ui.Text("暂无核心摘要，点击上方「生成纪要」自动提炼或点右侧「编辑」手写备注。").
						Style(mygostyle.FontSize(13), mygostyle.LineHeight(1.6), mygostyle.TextColor(pal.Subtle))
				}
			}
		})
	}

	// Section 2: 议题脉络 (airy borderless editorial bullets with in-place timestamp highlight)
	if hasTopics {
		ui.Divider().Style(mygostyle.Background(pal.Border))
		ui.Column().Key("meetings-section-topics").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10)).Children(func() {
			ui.Text("议题脉络").Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Muted))
			for i, t := range rec.Topics {
				t := t
				ui.Row().Key(fmt.Sprintf("topic-%d", i)).
					Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Start)).
					Children(func() {
						ui.Box().Style(mygostyle.Padding(7, 0, 0, 0), mygostyle.NoShrink(true)).Children(func() {
							theme.StatusDot(pal.Orange, 5.5)
						})
						ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(3)).Children(func() {
							ui.Row().Style(mygostyle.Gap(7), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
								ui.Text(t.Title).Style(mygostyle.FontSize(13.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink))
								if strings.TrimSpace(t.Timestamp) != "" {
									tsBtn := ui.Row().Key(fmt.Sprintf("topic-ts-%d", i)).
										Style(
											mygostyle.Height(20), mygostyle.Padding(0, 6), mygostyle.Align(mygostyle.Center),
											mygostyle.Radius(4), mygostyle.Background(pal.WellBg),
											mygostyle.Hover(mygostyle.Background(pal.OrangeSoft)),
											mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
										).
										Label(t.Timestamp).
										Tooltip("点击在左侧转写时间轴高亮该议题")
									tsBtn.Children(func() {
										ui.Text(t.Timestamp).Style(mygostyle.Font("monospace"), mygostyle.FontSize(10.5), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
									})
									tsBtn.OnClick(func() {
										p.jumpToTimestampInPlace(rec, t.Timestamp)
									})
								}
							})
							if strings.TrimSpace(t.Detail) != "" {
								ui.Text(t.Detail).Style(mygostyle.FontSize(13), mygostyle.LineHeight(1.65), mygostyle.TextColor(pal.Muted))
							}
						})
					})
			}
		})
	}

	// Section 3: 决议与风险 (unified calm borderless signal list — NO giant tinted boxes!)
	if hasDecisionsOrRisks {
		ui.Divider().Style(mygostyle.Background(pal.Border))
		ui.Column().Key("meetings-section-signals").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(9)).Children(func() {
			ui.Text("关键决策与风险").Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Muted))
			for i, d := range rec.Decisions {
				ui.Row().Key(fmt.Sprintf("decision-%d", i)).Style(mygostyle.Gap(9), mygostyle.Align(mygostyle.Start)).Children(func() {
					ui.Box().Style(mygostyle.Padding(3, 0, 0, 0), mygostyle.NoShrink(true)).Children(func() {
						if svg := theme.Icon("check-circle"); svg != nil {
							ui.Icon(svg).Style(mygostyle.FontSize(14), mygostyle.TextColor(pal.Emerald))
						}
					})
					ui.Text(d).Style(mygostyle.FontSize(13.5), mygostyle.LineHeight(1.65), mygostyle.TextColor(pal.Ink), mygostyle.Grow(1), mygostyle.MinWidth(0))
				})
			}
			for i, r := range rec.Risks {
				ui.Row().Key(fmt.Sprintf("risk-%d", i)).Style(mygostyle.Gap(9), mygostyle.Align(mygostyle.Start)).Children(func() {
					ui.Box().Style(mygostyle.Padding(3, 0, 0, 0), mygostyle.NoShrink(true)).Children(func() {
						if svg := theme.Icon("alert-triangle"); svg != nil {
							ui.Icon(svg).Style(mygostyle.FontSize(14), mygostyle.TextColor(pal.Amber))
						}
					})
					ui.Text(r).Style(mygostyle.FontSize(13.5), mygostyle.LineHeight(1.65), mygostyle.TextColor(pal.Ink), mygostyle.Grow(1), mygostyle.MinWidth(0))
				})
			}
		})
	}

	// Section 4: 行动项 / 录音待办 (sleek flat hairline rows with inline editing & inbox sync)
	if !isLiveDraft {
		ui.Divider().Style(mygostyle.Background(pal.Border))
		openCnt := openActionCount(rec)
		ui.Column().Key("meetings-minutes-inline-actions").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Gap(8)).Children(func() {
				ui.Textf("行动项 (%d 未完成 / 共 %d)", openCnt, len(rec.ActionItems)).
					Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Muted), mygostyle.Grow(1))
				addInlineBtn := ui.Row().Key("minutes-inline-add-act").
					Style(
						mygostyle.Height(24), mygostyle.Padding(0, 7), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center),
						mygostyle.Radius(5), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
						mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
					).
					Label("添加待办")
				addInlineBtn.Children(func() {
					if svg := theme.Icon("plus"); svg != nil {
						ui.Icon(svg).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Orange))
					}
					ui.Text("添加").Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Orange), mygostyle.NoWrap(true))
				})
				addInlineBtn.OnClick(func() {
					p.addingAction = !p.addingAction
					p.bump()
				})

				allBtn := ui.Row().Key("minutes-open-actions-tab").
					Style(
						mygostyle.Height(24), mygostyle.Padding(0, 7), mygostyle.Align(mygostyle.Center),
						mygostyle.Radius(5), mygostyle.Hover(mygostyle.Background(pal.CardHover)),
						mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
					).
					Label("待办事项").
					Tooltip("查看全部会议待办列表")
				allBtn.Children(func() {
					ui.Text("全部待办 →").Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
				})
				allBtn.OnClick(func() {
					p.SetTab(TabActions)
				})
			})

			if p.addingAction {
				p.renderNewActionForm(pal, rec, "minutes-act")
			}

			if len(rec.ActionItems) == 0 && !p.addingAction {
				ui.Text("暂无行动项，点击「添加」手动记录或点击上方「生成纪要」自动提取。").Style(mygostyle.FontSize(12.5), mygostyle.TextColor(pal.Subtle))
			} else if len(rec.ActionItems) > 0 {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(0)).Children(func() {
					for idx, it := range rec.ActionItems {
						it := it
						isDone := strings.EqualFold(strings.TrimSpace(it.Status), "done")
						isTracked := isActionTrackedInInbox(it)
						isEditingAct := p.editingActionID != "" && p.editingActionID == it.ID

						if isEditingAct {
							saveEdit := func() {
								nextText := strings.TrimSpace(p.editActionTextSig.Peek())
								if nextText == "" {
									return
								}
								nextOwner := strings.TrimSpace(p.editActionOwnerSig.Peek())
								nextDue := strings.TrimSpace(p.editActionDueSig.Peek())
								nextPrio := p.editActionPriority
								p.editingActionID = ""
								p.bump()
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
							ui.Column().Key("minutes-act-edit-"+it.ID).
								Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 10), mygostyle.Gap(8), mygostyle.Radius(8), mygostyle.Background(pal.WellBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border)).
								Children(func() {
									ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Wrap(true)).Children(func() {
										ui.TextInput(p.editActionTextSig).
											OnSubmit(saveEdit).
											Key("min-act-ed-txt-"+it.ID).
											Style(mygostyle.FontSize(12.5), mygostyle.Height(28), mygostyle.Grow(2), mygostyle.MinWidth(180))
										ui.TextInput(p.editActionOwnerSig).
											Placeholder("负责人").
											Key("min-act-ed-own-"+it.ID).
											Style(mygostyle.FontSize(12), mygostyle.Height(28), mygostyle.Width(90))
										ui.TextInput(p.editActionDueSig).
											Placeholder("YYYY-MM-DD").
											Key("min-act-ed-due-"+it.ID).
											Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.Height(28), mygostyle.Width(112))
									})
									ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
										for _, pr := range []string{"high", "medium", "low"} {
											pr := pr
											chip := segmentedChip(pal, "min-act-ed-pr-"+it.ID+"-"+pr, formatPriorityLabel(pr), p.editActionPriority == pr).Style(mygostyle.Height(22))
											chip.OnClick(func() {
												p.editActionPriority = pr
												p.bump()
											})
										}
										ui.Spacer()
										cancelBtn := smallGhostButton(pal, "min-act-ed-cancel-"+it.ID, "", "取消").Style(mygostyle.Height(24))
										cancelBtn.OnClick(func() {
											p.editingActionID = ""
											p.bump()
										})
										saveBtn := primaryAccentButtonReactive(pal, "min-act-ed-save-"+it.ID, "check", "保存待办", func() bool {
											return strings.TrimSpace(p.editActionTextSig.Get()) == ""
										}).Style(mygostyle.Height(24))
										saveBtn.OnClick(saveEdit)
									})
								})
							continue
						}

						chkBg := mygostyle.Transparent
						chkBorder := pal.BorderStrong
						if isDone {
							chkBg = pal.Emerald
							chkBorder = pal.Emerald
						}
						actHover := ui.NewSignal(false).OwnedWrite()
						actRow := ui.Row().Key(fmt.Sprintf("minutes-inline-act-%d-%s", idx, it.ID)).
							Style(
								mygostyle.Width(mygostyle.Fill), mygostyle.Padding(9, 4), mygostyle.Gap(9),
								mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(pal.Border), mygostyle.BorderWidth(0, 0, 1, 0),
								mygostyle.Hover(mygostyle.Background(pal.CardHover)),
							).
							OnHover(func(in bool) { actHover.Set(in) })
						actRow.Children(func() {
							chk := ui.Box().Key("minutes-inline-chk-"+it.ID).
								Style(mygostyle.Width(17), mygostyle.Height(17), mygostyle.Radius(9), mygostyle.Background(chkBg), mygostyle.BorderWidth(1.5), mygostyle.BorderColor(chkBorder), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true)).
								Label("纪要待办 " + it.Text)
							chk.Children(func() {
								if isDone {
									if svg := theme.Icon("check"); svg != nil {
										ui.Icon(svg).Style(mygostyle.FontSize(10), mygostyle.TextColor(mygostyle.Hex("#FFFFFF")))
									}
								}
							})
							chk.OnClick(func() {
								p.toggleActionItemAsync(it, !isDone)
							})

							txtCol := pal.Ink
							if isDone {
								txtCol = pal.Subtle
							}
							ui.Text(it.Text).Style(
								mygostyle.FontSize(13.5), mygostyle.LineHeight(1.5),
								mygostyle.TextColor(txtCol), mygostyle.Strikethrough(isDone),
								mygostyle.Grow(1), mygostyle.MinWidth(0),
							)

							if strings.EqualFold(it.Priority, "high") {
								badgePill(pal, "高", pal.RedSoft, pal.Red)
							}

							// Sync-to-Todo Inbox pill
							tBg := pal.WellBg
							tFg := pal.Subtle
							if isTracked {
								tBg = pal.EmeraldSoft
								tFg = pal.Emerald
							}
							tPill := ui.Row().Key("minutes-inline-track-"+it.ID).
								Style(mygostyle.Height(20), mygostyle.Padding(0, 7), mygostyle.Align(mygostyle.Center), mygostyle.Radius(10), mygostyle.Background(tBg), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true)).
								Label("纪要待办同步 " + it.Text).
								Tooltip("点击切换是否同步至个人待办收件箱")
							tPill.Children(func() {
								ui.Text(actionTrackLabel(it)).Style(mygostyle.FontSize(10.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(tFg), mygostyle.NoWrap(true))
							})
							tPill.OnClick(func() {
								p.toggleActionTrackInInboxAsync(it)
							})

							var metaParts []string
							if strings.TrimSpace(it.Owner) != "" {
								metaParts = append(metaParts, strings.TrimSpace(it.Owner))
							}
							if strings.TrimSpace(it.DueDate) != "" {
								metaParts = append(metaParts, strings.TrimSpace(it.DueDate))
							}
							if len(metaParts) > 0 {
								ui.Text(strings.Join(metaParts, " · ")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
							}

							ui.Show(actHover.Get, func() {
								edBtn := ui.Box().Key("minutes-inline-ed-"+it.ID).
									Style(
										mygostyle.Width(22), mygostyle.Height(22), mygostyle.Radius(4),
										mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
										mygostyle.Hover(mygostyle.Background(pal.WellBg)),
										mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
									).
									Label("编辑行动项 " + it.Text).
									Tooltip("编辑行动项")
								edBtn.Children(func() {
									if svg := theme.Icon("edit"); svg != nil {
										ui.Icon(svg).Style(mygostyle.FontSize(11), mygostyle.TextColor(pal.Muted))
									}
								})
								edBtn.OnClick(func() {
									p.editingActionID = it.ID
									p.editActionTextSig.Set(it.Text)
									p.editActionOwnerSig.Set(it.Owner)
									p.editActionDueSig.Set(it.DueDate)
									p.editActionPriority = it.Priority
									if p.editActionPriority == "" {
										p.editActionPriority = "medium"
									}
									p.bump()
								})

								sendBtn := ui.Box().Key("minutes-inline-send-"+it.ID).
									Style(
										mygostyle.Width(22), mygostyle.Height(22), mygostyle.Radius(4),
										mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
										mygostyle.Hover(mygostyle.Background(pal.WellBg)),
										mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
									).
									Label("派发行动项 " + it.Text).
									Tooltip("发送到 AI 对话协助跟进")
								sendBtn.Children(func() {
									if svg := theme.Icon("send"); svg != nil {
										ui.Icon(svg).Style(mygostyle.FontSize(11), mygostyle.TextColor(pal.Muted))
									}
								})
								sendBtn.OnClick(func() {
									p.openDispatchToChatModal("行动项："+it.Text, buildActionDispatchPayload(rec.Title, it))
								})

								delBtn := ui.Box().Key("minutes-inline-del-"+it.ID).
									Style(
										mygostyle.Width(22), mygostyle.Height(22), mygostyle.Radius(4),
										mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
										mygostyle.Hover(mygostyle.Background(pal.RedSoft)),
										mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
									).
									Label("删除行动项 " + it.Text).
									Tooltip("删除行动项")
								delBtn.Children(func() {
									if svg := theme.Icon("trash"); svg != nil {
										ui.Icon(svg).Style(mygostyle.FontSize(11), mygostyle.TextColor(pal.Muted))
									}
								})
								delBtn.OnClick(func() {
									mid := it.MeetingID
									if mid == "" {
										mid = rec.ID
									}
									p.deleteActionItemAsync(mid, it.ID)
								})
							})
						})
					}
				})
			}
		})

		// Section 5: 资料附件 (minimal borderless section)
		ui.Divider().Style(mygostyle.Background(pal.Border))
		p.renderAttachmentsSection(pal, snap, rec)
	}
}

func (p *Page) renderDocTranscriptReader(
	pal theme.Palette,
	snap pageSnapshot,
	rec api.MeetingRecord,
	isLiveDraft bool,
) {
	c := ui.Current()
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

	ui.Column().Key("doc-transcript-reader").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(14)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
			tsBtn := segmentedChip(pal, "doc-tr-ts", "带时间戳", p.transcriptViewMode != "plain").Style(mygostyle.Height(24))
			tsBtn.OnClick(func() {
				p.transcriptViewMode = "timestamped"
				p.bump()
			})
			plainBtn := segmentedChip(pal, "doc-tr-plain", "连续纯文本", p.transcriptViewMode == "plain").Style(mygostyle.Height(24))
			plainBtn.OnClick(func() {
				p.transcriptViewMode = "plain"
				p.bump()
			})
			ui.Textf("共 %d 段 · %d 字", len(segs), countVisibleChars(plainText)).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Subtle))
			ui.Spacer()
			cpBtn := smallGhostButton(pal, "doc-tr-copy", "copy", "复制原文").Style(mygostyle.Height(24))
			cpBtn.OnClick(func() {
				if display != "" {
					c.WriteClipboard(display)
					p.pushToast("已复制完整转写原文", state.ToastSuccess)
				}
			})
		})

		if strings.TrimSpace(display) == "" {
			ui.Text("暂无转写原文内容。").Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Subtle))
		} else {
			ui.Column().Key("doc-tr-selectable").Style(mygostyle.Width(mygostyle.Fill)).Selectable().Children(func() {
				ui.Text(display).Style(mygostyle.FontSize(13.5), mygostyle.LineHeight(1.75), mygostyle.TextColor(pal.Ink))
			})
		}
	})
}

func (p *Page) renderDocMarkdownPane(
	pal theme.Palette,
	snap pageSnapshot,
	rec api.MeetingRecord,
	isLiveDraft bool,
) {
	c := ui.Current()
	ui.Column().Key("doc-markdown-pane").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text("Markdown 原始文档").Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Muted))
			ui.Spacer()
			cpBtn := smallGhostButton(pal, "minutes-md-copy-body", "copy", "复制正文").Style(mygostyle.Height(24))
			cpBtn.OnClick(func() {
				body := strings.TrimSpace(p.editMarkdownSig.Peek())
				if body == "" {
					body = strings.TrimSpace(rec.MinutesMarkdown)
				}
				if body != "" {
					c.WriteClipboard(body)
					p.pushToast("已复制会议纪要正文", state.ToastSuccess)
				}
			})
			if !isLiveDraft {
				toggleLabel := "编辑原文"
				if p.minutesEditMode {
					toggleLabel = "完成编辑"
				}
				toggleBtn := smallGhostButton(pal, "minutes-toggle-md-edit", "edit", toggleLabel).Style(mygostyle.Height(24))
				toggleBtn.OnClick(func() {
					p.minutesEditMode = !p.minutesEditMode
					p.bump()
				})
			}
		})

		if p.minutesEditMode && !isLiveDraft {
			ui.TextArea(p.editMarkdownSig).
				Placeholder("# 会议纪要\n\n在此编辑 Markdown 正文，停止输入后自动保存…").
				Lines(14, 28).
				OnChange(func() { p.markEditDirty() }).
				Key("meetings-md-editor").
				Style(mygostyle.Font("monospace"), mygostyle.FontSize(12.5), mygostyle.Width(mygostyle.Fill))
		} else {
			mdBody := strings.TrimSpace(p.editMarkdownSig.Peek())
			if mdBody == "" {
				mdBody = strings.TrimSpace(rec.MinutesMarkdown)
			}
			if mdBody == "" {
				ui.Text("尚未生成 Markdown 纪要正文，点击上方「生成纪要」即可自动提炼。").
					Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Subtle))
			} else {
				// Let markdown.View own its native Selectable + CopyData + ContextMenu (ShareSelection=false).
				ui.Column().Key("meetings-md-render-wrap").Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
					markdown.View(mdBody, &p.mdOpts)
				})
			}
		}
	})
}

func (p *Page) renderAttachmentsSection(pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	// Separate non-audio documents/images (audio files are also shown in waveform player, still downloadable/removable here)
	c := ui.Current()
	var imgAtts []api.MeetingAttachment
	var docAtts []api.MeetingAttachment
	for _, a := range rec.Attachments {
		if isImageAttachment(a) {
			imgAtts = append(imgAtts, a)
		} else {
			docAtts = append(docAtts, a)
		}
	}

	ui.Column().Key("meetings-attachments-card").
		Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10)).
		Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Gap(8)).Children(func() {
				lbl := "资料附件"
				if len(rec.Attachments) > 0 {
					lbl = fmt.Sprintf("资料附件 (%d)", len(rec.Attachments))
				}
				ui.Text(lbl).Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Muted), mygostyle.Grow(1))

				upLbl := "添加附件"
				if snap.UploadingAttachments {
					upLbl = "上传中…"
				}
				upAttrs := []mygostyle.Attr{
					mygostyle.Height(24), mygostyle.Padding(0, 7), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center),
					mygostyle.Radius(5), mygostyle.NoShrink(true),
				}
				if snap.UploadingAttachments {
					upAttrs = append(upAttrs, mygostyle.Cursor(mygostyle.CursorDefault))
				} else {
					upAttrs = append(upAttrs, mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Hover(mygostyle.Background(pal.CardHover)))
				}
				upBtn := ui.Row().Key("meetings-add-attachment-btn").
					Style(upAttrs...).
					Disabled(snap.UploadingAttachments).
					Label(upLbl)
				upBtn.Children(func() {
					if svg := theme.Icon("paperclip"); svg != nil {
						ui.Icon(svg).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Muted))
					}
					ui.Text(upLbl).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Muted), mygostyle.NoWrap(true))
				})
				upBtn.OnClick(func() {
					if !snap.UploadingAttachments {
						p.uploadMeetingAttachmentsAsync(rec)
					}
				})
			})

			if len(rec.Attachments) == 0 {
				emptyZone := ui.Row().Key("meetings-att-empty-zone").
					Style(
						mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 12), mygostyle.Gap(8),
						mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(8),
						mygostyle.Background(pal.WellBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border),
						mygostyle.Hover(mygostyle.Background(pal.CardHover), mygostyle.BorderColor(pal.BorderStrong)),
						mygostyle.Cursor(mygostyle.CursorPointer),
					).
					Label("点击上传会议资料附件")
				emptyZone.Children(func() {
					if svg := theme.Icon("paperclip"); svg != nil {
						ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Muted))
					}
					ui.Text("点击添加会议图片、PDF、Word / Excel / PPT 或录音等资料附件").
						Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Muted))
				})
				emptyZone.OnClick(func() {
					if !snap.UploadingAttachments {
						p.uploadMeetingAttachmentsAsync(rec)
					}
				})
			} else {
				if len(imgAtts) > 0 {
					ui.Row().Key("meetings-att-images").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Wrap(true)).Children(func() {
						for idx, att := range imgAtts {
							idx := idx
							att := att
							resolvedURL := att.URL
							if p.client != nil {
								resolvedURL = p.client.MeetingAudioURL(att.URL)
							}
							ui.Row().Key(fmt.Sprintf("att-img-%d-%s", idx, att.ID)).
								Style(mygostyle.Padding(7, 10), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Background(pal.CardActive), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border)).
								Children(func() {
									badgePill(pal, "IMG", pal.VioletSoft, pal.Violet)
									nameHit := ui.Row().Key("att-img-preview-" + att.ID).
										Style(mygostyle.Cursor(mygostyle.CursorPointer)).
										Label("预览图片 " + att.Name)
									nameHit.Children(func() {
										ui.Text(att.Name).Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
									})
									nameHit.OnClick(func() {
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
											p.openExternal(resolvedURL, c)
										}
									})
									if sz := formatFileSize(att.SizeBytes); sz != "" {
										ui.Text(sz).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
									}
									rmBtn := ui.Box().Key("att-rm-"+att.ID).
										Style(
											mygostyle.Width(20), mygostyle.Height(20), mygostyle.Radius(4),
											mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
											mygostyle.Hover(mygostyle.Background(pal.RedSoft)),
											mygostyle.Cursor(mygostyle.CursorPointer),
										).
										Label("删除附件 " + att.Name)
									rmBtn.Children(func() {
										if svg := theme.Icon("x"); svg != nil {
											ui.Icon(svg).Style(mygostyle.FontSize(11), mygostyle.TextColor(pal.Muted))
										}
									})
									rmBtn.OnClick(func() {
										p.removeMeetingAttachmentAsync(rec, att.ID)
									})
								})
						}
					})
				}

				if len(docAtts) > 0 {
					ui.Row().Key("meetings-att-docs").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Wrap(true)).Children(func() {
						for idx, att := range docAtts {
							att := att
							resolvedURL := att.URL
							if p.client != nil {
								resolvedURL = p.client.MeetingAudioURL(att.URL)
							}
							ui.Row().Key(fmt.Sprintf("att-doc-%d-%s", idx, att.ID)).
								Style(mygostyle.Padding(7, 10), mygostyle.Gap(7), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Background(pal.CardActive), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border)).
								Children(func() {
									badgePill(pal, fileExtLabel(att.Name), pal.BlueSoft, pal.Blue)
									openHit := ui.Row().Key("att-doc-open-" + att.ID).
										Style(mygostyle.Cursor(mygostyle.CursorPointer)).
										Label("打开附件 " + att.Name)
									openHit.Children(func() {
										ui.Text(att.Name).Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Ink), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
									})
									openHit.OnClick(func() {
										p.openExternal(resolvedURL, c)
									})
									if sz := formatFileSize(att.SizeBytes); sz != "" {
										ui.Text(sz).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(pal.Subtle), mygostyle.NoWrap(true))
									}
									rmBtn := ui.Box().Key("att-rm-"+att.ID).
										Style(
											mygostyle.Width(20), mygostyle.Height(20), mygostyle.Radius(4),
											mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
											mygostyle.Hover(mygostyle.Background(pal.RedSoft)),
											mygostyle.Cursor(mygostyle.CursorPointer),
										).
										Label("删除附件 " + att.Name)
									rmBtn.Children(func() {
										if svg := theme.Icon("x"); svg != nil {
											ui.Icon(svg).Style(mygostyle.FontSize(11), mygostyle.TextColor(pal.Muted))
										}
									})
									rmBtn.OnClick(func() {
										p.removeMeetingAttachmentAsync(rec, att.ID)
									})
								})
						}
					})
				}
			}
		})
}

func (p *Page) exportMarkdownWithScope(rec api.MeetingRecord) {
	c := ui.Current()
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
		saved, saveErr := p.client.SaveMeeting(ctx, base)
		if saveErr != nil {
			p.mu.Lock()
			p.autoSaveStatus = "error"
			p.lastError = "保存会议附件失败：" + saveErr.Error()
			p.mu.Unlock()
			p.pushToast("保存会议附件失败："+saveErr.Error(), state.ToastError)
			p.invalidate()
			return
		}
		base = saved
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

func (p *Page) renderTriageResultCard(pal theme.Palette, res map[string]any) {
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
	ui.Row().Key("meetings-triage-result").
		Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 14), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(9), mygostyle.Background(pal.BlueSoft), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Blue)).
		Children(func() {
			if svg := theme.Icon("bolt"); svg != nil {
				ui.Icon(svg).Style(mygostyle.FontSize(15), mygostyle.TextColor(pal.Blue), mygostyle.NoShrink(true))
			}
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
				ui.Text("智能分诊结果").Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Blue))
				ui.Text(summaryText).Style(mygostyle.FontSize(12), mygostyle.LineHeight(1.45), mygostyle.TextColor(pal.Ink))
			})
			clrBtn := smallGhostButton(pal, "triage-dismiss", "x", "关闭分诊")
			clrBtn.OnClick(func() {
				p.mu.Lock()
				p.triageResult = nil
				p.triageMeetingID = ""
				p.mu.Unlock()
				p.bump()
			})
		})
}

func (p *Page) mergedRecordForSave(rec api.MeetingRecord) api.MeetingRecord {
	p.initFormSignals()
	out := cloneMeetingRecord(rec)
	if t := strings.TrimSpace(p.editTitleSig.Peek()); t != "" {
		out.Title = t
	}
	if d := strings.TrimSpace(p.editDateSig.Peek()); d != "" {
		out.MeetingDate = d
	}
	out.Participants = parseParticipantsCSV(p.editParticipantsSig.Peek())
	out.ProjectKey = strings.TrimSpace(p.editProjectKey)
	out.Workspace = strings.TrimSpace(p.editWorkspace)
	out.Summary = strings.TrimSpace(p.editNotesSig.Peek())
	out.MinutesMarkdown = p.editMarkdownSig.Peek()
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
				p.waveLocalRev().Notify()
				p.pushToast("已定位至 "+seg.Timestamp, state.ToastInfo)
			}
			p.bump()
			return
		}
	}
	if hasAudio {
		if sec := parseTimestampSeconds(ts); sec > 0 {
			p.player.seekSeconds(sec)
			p.waveLocalRev().Notify()
			p.pushToast("已定位音频至 "+ts, state.ToastInfo)
		}
	}
}

func (p *Page) createBlankMeetingDraftAsync(transcript string, autoSummarize bool) {
	p.initFormSignals()
	title := strings.TrimSpace(p.blankTitleSig.Peek())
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
		p.upsertMeetingLocked(rec)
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
	// If the user explicitly edits/saves a meeting that is NOT actively being recorded,
	// ensure Completed is transitioned to true so manual minutes & action items enter the Inbox.
	p.mu.RLock()
	isActivelyRecordingThis := isRecordingState(p.recording.State) &&
		(p.recording.MeetingID != "" && p.recording.MeetingID == updated.ID)
	p.mu.RUnlock()
	if !isActivelyRecordingThis && updated.Completed != nil && !*updated.Completed {
		done := true
		updated.Completed = &done
	}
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
		p.autoSaveLocalRev().Notify()
		p.invalidate()
		return
	}

	p.mu.Lock()
	p.savingMeeting = true
	p.autoSaveStatus = "saving"
	p.mu.Unlock()
	if silent {
		p.autoSaveLocalRev().Notify()
	} else {
		p.invalidate()
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		saved, err := p.client.SaveMeeting(ctx, updated)
		p.mu.Lock()
		p.savingMeeting = false
		if err != nil {
			p.lastError = "保存会议失败：" + err.Error()
			p.autoSaveStatus = "error"
			p.pendingRestoreDirty = true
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
		p.autoSaveLocalRev().Notify()
		p.invalidate()
	}()
}

func (p *Page) summarizeMeetingAsync(rec api.MeetingRecord) {
	merged := p.mergedRecordForSave(rec)
	p.summarizeMeetingOptsAsync(merged, false, false, false)
}

func (p *Page) summarizeMeetingOptsAsync(merged api.MeetingRecord, incremental, isFinalFull, silentError bool) {
	p.summarizeMeetingDeltaOptsAsync(merged, incremental, isFinalFull, silentError, "")
}

func (p *Page) summarizeMeetingDeltaOptsAsync(merged api.MeetingRecord, incremental, isFinalFull, silentError bool, deltaTranscript string) {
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
	hasPriorMinutes := strings.TrimSpace(merged.Summary) != "" || len(merged.Topics) > 0 || len(merged.ActionItems) > 0
	reqTranscript := tr
	reqNewTranscript := ""
	if incremental {
		if hasPriorMinutes && strings.TrimSpace(deltaTranscript) != "" {
			// True rolling incremental update: pass ONLY newly transcribed delta segments + prior rolling summary.
			reqNewTranscript = strings.TrimSpace(deltaTranscript)
			reqTranscript = reqNewTranscript
		} else {
			reqNewTranscript = tr
		}
	}
	req := api.MeetingSummarizeRequest{
		Title:               merged.Title,
		MeetingDate:         merged.MeetingDate,
		Participants:        merged.Participants,
		Transcript:          reqTranscript,
		ExtraNotes:          merged.Summary,
		Mode:                "llm",
		SummaryStyle:        style,
		Incremental:         incremental,
		PreviousActionItems: merged.ActionItems,
		Force:               !incremental,
	}
	if incremental {
		req.NewTranscript = reqNewTranscript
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
			// Decouple recording completion from final LLM summarization: if recording has already ended
			// and final summarization fails, still mark Completed=true on the backend so existing
			// action items sync to Action Inbox and surface a one-click retry banner!
			if isFinalFull && strings.TrimSpace(merged.ID) != "" {
				completedRec := cloneMeetingRecord(merged)
				done := true
				completedRec.Completed = &done
				saveCtx, saveCancel := context.WithTimeout(context.Background(), 15*time.Second)
				saved, saveErr := p.client.SaveMeeting(saveCtx, completedRec)
				saveCancel()
				if saveErr == nil {
					completedRec = saved
				}
				p.mu.Lock()
				p.upsertMeetingLocked(completedRec)
				p.failedSummaryMeetingID = completedRec.ID
				p.failedSummaryErr = err.Error()
				p.mu.Unlock()
				p.refreshActionItemsAsync()
			}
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
		if saveErr != nil {
			p.autoSaveStatus = "error"
			p.lastError = "纪要已生成但保存失败：" + saveErr.Error()
		} else {
			p.autoSaveStatus = "saved"
			p.lastSavedAt = nowClockString()
			if p.failedSummaryMeetingID == next.ID {
				p.failedSummaryMeetingID = ""
				p.failedSummaryErr = ""
			}
		}
		if incremental && next.ID != "" && isRecordingState(p.recording.State) && (liveSessionAtStart == "" || p.recording.SessionID == liveSessionAtStart) {
			p.activeLiveMeetingID = next.ID
			if strings.TrimSpace(p.recording.MeetingID) == "" {
				p.recording.MeetingID = next.ID
			}
		}
		p.upsertMeetingLocked(next)
		p.pendingSyncSelected = true
		p.mu.Unlock()
		if saveErr != nil {
			p.pushToast("保存会议纪要失败："+saveErr.Error(), state.ToastError)
		} else if isFinalFull {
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
	cp := cloneMeetingRecord(rec)
	next := make([]api.MeetingRecord, len(p.meetings))
	copy(next, p.meetings)
	for i := range next {
		if next[i].ID == cp.ID {
			next[i] = cp
			p.meetings = next
			return
		}
	}
	p.meetings = append([]api.MeetingRecord{cp}, next...)
}
