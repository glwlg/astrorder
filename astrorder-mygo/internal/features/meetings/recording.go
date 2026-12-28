package meetings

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
				Padding(0, 16).
				Gap(10).
				AlignItems(ui.Center).
				Children(func() {
					// Brand icon + workbench title + status pill
					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						ui.Box(c).
							Size(32, 32).
							Radius(8).
							Background(pal.OrangeSoft).
							Border(1, pal.Border).
							Center().
							Shrink(0).
							Children(func() {
								if bmp := theme.UIIconBitmap("meetings"); bmp != nil {
									ui.Image(c, bmp).Size(22, 22).Fit(ui.Contain)
								} else if svg := theme.Icon("mic"); svg != nil {
									ui.Icon(c, svg).FontSize(15).TextColor(pal.Orange)
								}
							})
						ui.Column(c).Gap(1).Children(func() {
							ui.Text(c, "会议与实时录音").FontSize(13.5).Bold().TextColor(pal.Ink).NoWrap()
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

						// Local Voice ASR status pill
						asrState := strings.ToLower(strings.TrimSpace(snap.LocalVoicePlugin.State))
						asrDot := pal.Subtle
						asrText := "本地识别未启"
						if asrState == "ready" || asrState == "running" {
							asrDot = pal.Emerald
							asrText = "离线转写就绪"
						} else if asrState == "installing" || asrState == "starting" {
							asrDot = pal.Amber
							asrText = "引擎加载中"
						}
						if !compact {
							ui.Row(c.Key("meetings-asr-status-pill")).
								Height(26).
								Padding(0, 9).
								Gap(5).
								AlignItems(ui.Center).
								Radius(13).
								Background(pal.CardBg).
								Border(1, pal.Border).
								Cursor(ui.CursorPointer).
								Label(asrText).
								Shrink(0).
								Children(func() {
									theme.StatusDot(c, asrDot, 6)
									ui.Text(c, asrText).FontSize(11).TextColor(pal.Muted).NoWrap()
								})
						}
					}

					ui.Spacer(c)

					// Summary Model & Auto-Summarize Cadence Trigger Pill (1:1 MeetingsPage.tsx)
					if !compact {
						modelName := strings.TrimSpace(snap.Settings.EffectiveModel)
						if modelName == "" {
							modelName = strings.TrimSpace(snap.Settings.Model)
						}
						if modelName == "" {
							modelName = "默认模型"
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
							Tooltip("配置会议总结模型与自动提炼频率").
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
							p.SetTab(TabSettings)
						}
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

// --- Native Recording Async Actions ---

func (p *Page) startRecordingAsync() {
	p.mu.Lock()
	mode := p.syncedCaptureMode
	if mode == "" {
		mode = CaptureDual
	}
	compID := p.syncedCompanionID
	meetingID := p.syncedMeetingID
	title := strings.TrimSpace(p.syncedMeetingTitle)
	if title == "" {
		title = "会议纪要 " + todayDateString()
	}
	if p.client == nil {
		p.recording = api.NativeRecordingStatus{
			State:         "recording",
			Mode:          mode,
			EffectiveMode: mode,
			CompanionID:   compID,
			MeetingID:     meetingID,
			Title:         title,
		}
		p.mu.Unlock()
		p.invalidate()
		return
	}
	if p.recordingBusy {
		p.mu.Unlock()
		return
	}
	p.recordingBusy = true
	p.lastError = ""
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
			p.recording = st
			p.lastRecPoll = time.Now()
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("启动录音失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已开始原生实时录音", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) pauseRecordingAsync() {
	if p.client == nil {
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
			p.recording = st
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("暂停录音失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("录音已暂停", state.ToastInfo)
		}
		p.invalidate()
	}()
}

func (p *Page) resumeRecordingAsync() {
	if p.client == nil {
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
			p.recording = st
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("继续录音失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已恢复录音", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) bookmarkRecordingAsync() {
	if p.client == nil {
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
			p.recording = st
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("标记重点失败："+err.Error(), state.ToastWarning)
		} else {
			p.pushToast("已标记当前片段为重点", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) stopRecordingAsync() {
	if p.client == nil {
		p.mu.Lock()
		p.recording.State = "idle"
		p.mu.Unlock()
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
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		st, err := p.client.StopNativeRecording(ctx)
		p.mu.Lock()
		p.recordingBusy = false
		if err != nil {
			p.lastError = "停止录音失败：" + err.Error()
		} else {
			p.recording = st
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("停止录音失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("录音已结束，正在同步会议列表", state.ToastSuccess)
			p.refreshMeetingsAsync()
		}
		p.invalidate()
	}()
}
