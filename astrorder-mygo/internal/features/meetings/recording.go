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

func (p *Page) renderRecordingToolbar(c *ui.Context, pal theme.Palette, snap pageSnapshot, compact bool) {
	rec := snap.Recording
	active := isRecordingState(rec.State)
	paused := strings.EqualFold(rec.State, "paused")
	stopping := strings.EqualFold(rec.State, "stopping")

	// Resolve selected companion name
	activeCompName := ""
	if p.selectedCompanionID != "" && p.selectedCompanionID != "local" {
		for _, comp := range snap.Companions {
			if comp.ID == p.selectedCompanionID {
				activeCompName = comp.Name
				break
			}
		}
	}
	if active && strings.TrimSpace(rec.CompanionName) != "" {
		activeCompName = strings.TrimSpace(rec.CompanionName)
	}

	ui.Column(c.Key("meetings-recording-header")).
		FillWidth().
		Background(pal.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Primary toolbar row
			ui.Row(c.Key("meetings-recording-bar")).
				FillWidth().
				Height(52).
				Padding(0, 14).
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					// Collapsible History Rail Toggle Button (1:1 MeetingsPage.tsx topbar)
					histLabel := fmt.Sprintf("历史 (%d)", len(snap.Meetings))
					histBtn := segmentedChip(c, pal, "meetings-toggle-history", histLabel, !p.sidebarCollapsed).
						Height(30).
						Tooltip("展开或收起历史会议侧栏")
					if histBtn.Clicked() {
						p.sidebarCollapsed = !p.sidebarCollapsed
					}

					// Brand icon + workbench title + status pill
					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						ui.Box(c).
							Size(30, 30).
							Radius(8).
							Background(pal.OrangeSoft).
							Border(1, pal.Border).
							Center().
							Shrink(0).
							Children(func() {
								if bmp := theme.UIIconBitmap("meetings"); bmp != nil {
									ui.Image(c, bmp).Size(20, 20).Fit(ui.Contain)
								} else if svg := theme.Icon("mic"); svg != nil {
									ui.Icon(c, svg).FontSize(14).TextColor(pal.Orange)
								}
							})
						ui.Column(c).Gap(1).Children(func() {
							ui.Text(c, "会议与实时录音").FontSize(13).Bold().TextColor(pal.Ink).NoWrap()
							if !compact {
								srcText := "本机 WASAPI"
								if activeCompName != "" {
									srcText = "远程 · " + activeCompName
								}
								ui.Text(c, srcText+" · "+captureModeLabel(p.captureMode)).FontSize(10.5).TextColor(pal.Muted).NoWrap()
							}
						})
					})

					// Live Recording Console (Active vs Idle)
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

						// Braun ET66 Dark LCD Telemetry Capsule: dot + state + elapsed clock + live RMS level meter
						ui.Row(c.Key("meetings-live-lcd")).
							Height(34).
							Padding(0, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Background(pal.LCDBg).
							Border(1, pal.BorderStrong).
							Shrink(0).
							Children(func() {
								theme.StatusDot(c, dotCol, 8)
								ui.Text(c, stateBadge).Font("monospace").FontSize(10.5).Bold().TextColor(dotCol).NoWrap()
								ui.Text(c, formatClock(rec.ElapsedSeconds)).
									Font("monospace").
									FontSize(13).
									Bold().
									TextColor(pal.LCDInk).
									NoWrap()

								// Live RMS audio level meter bar drawn on ui.Box.Draw
								rmsVal := float32(clampFloat64(rec.RMS, 0, 1))
								isLive := !paused && !stopping
								ui.Box(c.Key("meetings-rms-meter")).
									Size(84, 18).
									Radius(4).
									Background(ui.RGBA(255, 255, 255, 0.06)).
									Label("实时音频电平表").
									Draw(func(painter *ui.Painter, r ui.Rect) {
										drawRMSLevelMeter(painter, r, pal, rmsVal, isLive)
									})
							})

						if !compact && rec.VadEngine != "" {
							badgePill(c, pal, rec.VadEngine, pal.WellBg, pal.Muted)
						}

						// Pause / Resume, Bookmark, Stop buttons
						if paused {
							resBtn := primaryAccentButton(c, pal, "toolbar-resume-rec", "mic", "继续录音", snap.RecordingBusy || stopping).Height(30)
							if !(snap.RecordingBusy || stopping) && resBtn.Clicked() {
								p.resumeRecordingAsync()
							}
						} else {
							pauseBtn := smallGhostButton(c, pal, "toolbar-pause-rec", "clock", "暂停录音").Height(30)
							if !(snap.RecordingBusy || stopping) && pauseBtn.Clicked() {
								p.pauseRecordingAsync()
							}
						}

						bmBtn := smallGhostButton(c, pal, "toolbar-bookmark-rec", "pin", "标记重点").Height(30)
						if !(snap.RecordingBusy || stopping) && bmBtn.Clicked() {
							p.bookmarkRecordingAsync()
						}

						stopBtn := dangerButton(c, pal, "toolbar-stop-rec", "stop", "结束录音", snap.RecordingBusy || stopping)
						if !(snap.RecordingBusy || stopping) && stopBtn.Clicked() {
							p.stopRecordingAsync()
						}
					} else {
						// Capture mode quick selector when idle
						if !compact {
							ui.Row(c.Key("meetings-capture-modes")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
								modes := []struct {
									id, label string
								}{
									{CaptureDual, "双轨"},
									{CaptureSystem, "系统声"},
									{CaptureMic, "麦克风"},
								}
								for _, m := range modes {
									m := m
									chip := segmentedChip(c, pal, "toolbar-mode-"+m.id, m.label, p.captureMode == m.id)
									if chip.Clicked() {
										p.captureMode = m.id
									}
								}
							})
						}

						// Local Voice ASR + Voiceprint status pill (clickable -> opens Quick Model & ASR Config!)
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
							asrText = "引擎加载中"
						} else if asrState == "error" {
							asrDot = pal.Red
							asrText = "识别引擎异常"
						}
						if !compact {
							asrPill := ui.Row(c.Key("meetings-asr-status-pill")).
								Height(26).
								Padding(0, 9).
								Gap(5).
								AlignItems(ui.Center).
								Radius(13).
								Background(pal.CardBg).
								Border(1, pal.Border).
								Cursor(ui.CursorPointer).
								Label(asrText).
								Tooltip("点击查看或配置本地语音转写与声纹识别引擎").
								Shrink(0)
							if asrPill.Hovered() {
								asrPill.Background(pal.CardHover).Border(1, pal.BorderStrong)
							}
							asrPill.Children(func() {
								theme.StatusDot(c, asrDot, 6)
								ui.Text(c, asrText).FontSize(11).TextColor(pal.Muted).NoWrap()
							})
							if asrPill.Clicked() {
								p.OpenModelConfigModal()
							}
						}
					}

					ui.Spacer(c)

					// Floating Recording Capsule toggle button (1:1 MeetingsPage.tsx:2266; right-aligned clear of top-center Dynamic Island)
					if active {
						capVis := p.isCapsuleVisible()
						capLabel := "显示胶囊"
						capTip := "弹出独立悬浮录音胶囊"
						if capVis {
							capLabel = "悬浮胶囊"
							capTip = "悬浮录音胶囊已开启，点击切换显示/隐藏"
						}
						capBtn := segmentedChip(c, pal, "toolbar-toggle-capsule", capLabel, capVis).
							Height(30).
							Tooltip(capTip)
						if capBtn.Clicked() {
							p.toggleCapsuleFromUI()
						}
					}

					// Summary Model & Auto-Summarize Cadence Trigger Pill (1:1 MeetingsPage.tsx)
					if !compact {
						modelName := strings.TrimSpace(snap.Settings.EffectiveModel)
						if modelName == "" {
							modelName = strings.TrimSpace(snap.Settings.Model)
						}
						if modelName == "" {
							modelName = "默认模型"
						}
						if provName := strings.TrimSpace(snap.Settings.EffectiveProviderName); provName != "" {
							modelName = provName + " · " + modelName
						}
						cadence := "手动纪要"
						if snap.Settings.AutoSummarize {
							iv := snap.Settings.AutoSummarizeIntervalSec
							if iv <= 0 {
								iv = 30
							}
							cadence = fmt.Sprintf("自动 %ds", iv)
						}
						modelPill := ui.Row(c.Key("meetings-toolbar-model-pill")).
							Height(28).
							Padding(0, 10).
							Gap(5).
							AlignItems(ui.Center).
							Radius(99).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Cursor(ui.CursorPointer).
							Label("总结模型设置").
							Tooltip("配置会议总结模型、自动提炼频率与本地语音引擎").
							Shrink(0)
						if modelPill.Hovered() {
							modelPill.Background(pal.CardHover).Border(1, pal.BorderStrong)
						}
						modelPill.Children(func() {
							if svg := theme.Icon("sparkle"); svg != nil {
								ui.Icon(c, svg).FontSize(12).TextColor(pal.Violet)
							}
							ui.Text(c, modelName).Font("monospace").FontSize(11).Bold().TextColor(pal.Ink).NoWrap()
							ui.Text(c, "· "+cadence).FontSize(10.5).TextColor(pal.Muted).NoWrap()
						})
						if modelPill.Clicked() {
							p.OpenModelConfigModal()
						}
					}

					// Import Local Audio Button (1:1 MeetingsPage.tsx topbar)
					importLabel := "导入音频"
					if snap.TranscribingFile {
						importLabel = "转写中…"
					}
					importBtn := smallGhostButton(c, pal, "meetings-toolbar-import-audio", "upload", importLabel).
						Height(30).
						Disabled(snap.TranscribingFile || active).
						Tooltip("导入本地 WAV / MP3 / M4A 等录音文件自动切句、声纹分离并总结纪要")
					if !snap.TranscribingFile && !active && importBtn.Clicked() {
						p.importAudioFileAsync(nil)
					}

					// Remote Audio Companion Trigger Button (ALWAYS visible in header!)
					onlineCnt := len(snap.Companions)
					compBtn := ui.Row(c.Key("meetings-toolbar-companion-btn")).
						Height(30).
						Padding(0, 10).
						Gap(6).
						AlignItems(ui.Center).
						Radius(7).
						Background(pal.CardBg).
						Border(1, pal.BorderStrong).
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
							ui.Icon(c, svg).FontSize(13).TextColor(icCol)
						}
						ui.Text(c, "远程音频伴侣").FontSize(12).Bold().TextColor(pal.Ink).NoWrap()
						if onlineCnt > 0 {
							badgePill(c, pal, fmt.Sprintf("%d 在线", onlineCnt), pal.EmeraldSoft, pal.Emerald)
						}
					})
					if compBtn.Clicked() {
						p.OpenCompanionModal()
					}
				})

			// Recording Notices Strip (e.g. fallback mode / companion reconnected notices)
			if active && len(rec.Notices) > 0 {
				ui.Row(c.Key("meetings-live-notices")).
					FillWidth().
					Padding(5, 16).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.BlueSoft).
					BorderWidth(1, 0, 0, 0).
					BorderColor(pal.Border).
					Children(func() {
						badgePill(c, pal, "录制提示", pal.Blue, ui.Hex("#FFFFFF"))
						ui.Text(c, strings.Join(rec.Notices, " · ")).
							FontSize(11.5).
							TextColor(pal.Ink).
							SingleLine().
							Ellipsis("…").
							Grow(1).
							MinWidth(0)
					})
			}

			// Live Transcript Tail Strip (shown when active recording has live text or latest finalized segment)
			if active {
				tail := strings.TrimSpace(rec.LiveText)
				tailPrefix := "实时转写"
				if tail == "" && len(rec.Segments) > 0 {
					last := rec.Segments[len(rec.Segments)-1]
					tail = strings.TrimSpace(last.Text)
					if last.Speaker != "" {
						tailPrefix = last.Speaker
					}
				}
				if tail == "" {
					tail = "正在聆听音频流，等待语音识别结果…"
				}
				ui.Row(c.Key("meetings-live-transcript-tail")).
					FillWidth().
					Padding(6, 16).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.OrangeSoft).
					BorderWidth(1, 0, 0, 0).
					BorderColor(pal.Border).
					Children(func() {
						badgePill(c, pal, tailPrefix, pal.Orange, ui.Hex("#FFFFFF"))
						ui.Text(c, tail).FontSize(12).TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						if snap.Settings.AutoSummarize && !paused {
							autoText := "边听边总结"
							if snap.LastSyncedAt != "" {
								autoText = "已总结 " + snap.LastSyncedAt
							}
							badgePill(c, pal, autoText, pal.VioletSoft, pal.Violet)
						}
						if rec.SegmentCount > 0 {
							ui.Text(c, fmt.Sprintf("%d 段", rec.SegmentCount)).Font("monospace").FontSize(11).TextColor(pal.Muted).NoWrap()
						}
						jumpBtn := smallGhostButton(c, pal, "toolbar-open-transcript", "", "查看转写").Height(24).Padding(0, 8)
						if jumpBtn.Clicked() {
							p.SetTab(TabTranscript)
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

// --- Native Recording & Audio File Import Async Actions ---

func (p *Page) startNewMeetingRecordingAsync() {
	p.startBlankNewMeeting()
	p.syncRecordingInputsToLocked()
	p.startRecordingAsync()
}

func (p *Page) startRecordingAsync() {
	p.mu.Lock()
	mode := p.syncedCaptureMode
	if mode == "" {
		mode = CaptureDual
	}
	compID := p.syncedCompanionID
	meetingID := p.syncedMeetingID
	title := strings.TrimSpace(p.syncedMeetingTitle)
	// Preserve immutability of already completed historical meetings: start a fresh recording.
	if meetingID != "" {
		for _, m := range p.meetings {
			if m.ID == meetingID && m.Completed != nil && *m.Completed {
				meetingID = ""
				title = ""
				break
			}
		}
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
	p.recordingBusy = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		st, err := p.client.StopNativeRecording(ctx)
		p.mu.Lock()
		p.recordingBusy = false
		if err != nil {
			p.lastError = "停止录音失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("停止录音失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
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
		finalElapsed := st.ElapsedSeconds
		if finalElapsed <= 0 {
			finalElapsed = prevRec.ElapsedSeconds
		}
		targetMtgID := strings.TrimSpace(st.MeetingID)
		if targetMtgID == "" {
			targetMtgID = strings.TrimSpace(prevRec.MeetingID)
		}
		recTitle := strings.TrimSpace(st.Title)
		if recTitle == "" {
			recTitle = strings.TrimSpace(prevRec.Title)
		}
		if recTitle == "" {
			recTitle = "会议纪要 " + todayDateString()
		}

		// Persist finalized transcript when we have captured segments so nothing is ever lost.
		if len(finalSegs) > 0 && targetMtgID != "" {
			p.mu.RLock()
			var base api.MeetingRecord
			found := false
			for _, m := range p.meetings {
				if m.ID == targetMtgID {
					base = cloneMeetingRecord(m)
					found = true
					break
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
			if saved, saveErr := p.client.SaveMeeting(ctx, base); saveErr == nil {
				p.mu.Lock()
				p.upsertMeetingLocked(saved)
				p.pendingSelectID = saved.ID
				p.autoSaveStatus = "saved"
				p.lastSavedAt = nowClockString()
				p.mu.Unlock()
				p.pushToast("录音已结束并自动保存，正在整理纪要…", state.ToastSuccess)
				p.summarizeMeetingOptsAsync(saved, false, true, true)
				p.invalidate()
				return
			}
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
