package mobile

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

const (
	defaultMobileVoiceHoldDelay = 350 * time.Millisecond
	mobVoiceCancelJitterPx      = 12.0
	mobVoiceTapSlopPx           = 28.0
	mobVoiceSlideUpThresholdPx  = 45.0
)

func (m *MobileApp) isVoiceHoldOwnedBy(origin string) bool {
	m.mu.RLock()
	owned := (m.voiceHoldDown || m.voiceHoldActive) && m.voiceHoldOrigin == origin
	m.mu.RUnlock()
	return owned
}

func (m *MobileApp) voiceHoldDelayDuration() time.Duration {
	m.mu.RLock()
	d := m.voiceHoldDelay
	m.mu.RUnlock()
	if d > 0 {
		return d
	}
	return defaultMobileVoiceHoldDelay
}

func (m *MobileApp) voiceHoldSnapshot() (active bool, stateStr, zone, transcript string, level float32) {
	m.mu.RLock()
	active = m.voiceHoldActive
	stateStr = m.voiceStatus
	zone = m.voiceHoldZone
	transcript = m.voiceTranscript
	level = m.voiceLevel
	m.mu.RUnlock()
	return
}

// handleVoiceHoldPointer implements MyGo 1.0 press-and-hold real-time speech-to-text gesture semantics
// using native ui.PointerEvent (OnPointer + DragAxis + PR #1365 PointerCancel):
//   - On unfocused empty composer box (origin="capture", immediate=false):
//   - Hold >= 350ms without moving > 12px -> activates live STT & full-screen overlay
//   - Quick tap (< 350ms, even with slight <= 28px thumb jitter) -> focuses TextArea cleanly
//   - On mic icon button (origin="toggle", immediate=false):
//   - Quick tap -> toggles full-width "按住说话" bar (hiding software keyboard)
//   - Hold >= 350ms -> starts live STT & full-screen overlay directly
//   - On dedicated "按住说话" bar (origin="bar", immediate=true):
//   - Activates live STT immediately on pointer press
//   - While active:
//   - Slide up > 45px left of screen midpoint  -> zone "cancel" (松手取消)
//   - Slide up > 45px right of screen midpoint -> zone "edit"   (松手编辑文字)
//   - Stay down                                -> zone "draft"  (松手发送)
//   - System touch interruption (ui.PointerCancel / iOS touchesCancelled / FingerCancel):
//   - Immediately cancels active recording without ever auto-sending partial audio.
func (m *MobileApp) handleVoiceHoldPointer(ev ui.PointerEvent, snap *mobileSnap, origin string, bounds ui.Rect, wellW float32, immediate bool) {
	if ev.Button > 0 && ev.Kind == ui.PointerPress {
		return
	}

	switch ev.Kind {
	case ui.PointerPress:
		// Unlock Web Audio synchronously inside the browser pointerdown gesture (no-op on iOS/desktop).
		preparePlatformVoiceGesture()

		vw := float32(0)
		if snap != nil {
			vw = snap.ViewportW
		}
		if vw <= 0 {
			if c := m.currentCtx(); c != nil {
				vw = c.Size().Peek().Width
			}
		}

		m.mu.Lock()
		if m.voiceHoldDown || m.voiceHoldActive || (m.voiceStatus != "" && m.voiceStatus != "idle") {
			m.mu.Unlock()
			return
		}
		m.voiceHoldDown = true
		m.voiceHoldMovedFar = false
		m.voiceHoldOrigin = origin
		m.voiceHoldStartX = ev.X
		m.voiceHoldStartY = ev.Y
		m.voiceHoldOriginX = bounds.X
		m.voiceHoldOriginY = bounds.Y
		if wellW > 0 {
			m.voiceHoldWellW = wellW
		}
		// Compute exact element-local X of the viewport's horizontal center so left/right
		// Cancel vs Edit zones align visually with the full-screen overlay from any trigger.
		splitX := wellW * 0.5
		if vw > 0 && bounds.W > 0 {
			splitX = vw*0.5 - bounds.X
		} else if vw > 0 && (ev.Window.X != 0 || ev.Window.Y != 0) {
			splitX = vw*0.5 - (ev.Window.X - ev.X)
		} else if splitX <= 0 {
			splitX = 110
		}
		m.voiceHoldSplitX = splitX
		m.voiceHoldGen++
		gen := m.voiceHoldGen
		if m.voiceHoldTimer != nil {
			m.voiceHoldTimer.Stop()
			m.voiceHoldTimer = nil
		}
		delay := m.voiceHoldDelay
		if delay <= 0 {
			delay = defaultMobileVoiceHoldDelay
		}
		if immediate {
			m.mu.Unlock()
			m.activateVoiceHold(gen, snap)
			return
		}
		var snapCopy mobileSnap
		if snap != nil {
			snapCopy = *snap
		}
		m.voiceHoldTimer = time.AfterFunc(delay, func() {
			m.activateVoiceHold(gen, &snapCopy)
		})
		m.mu.Unlock()

	case ui.PointerMove:
		m.mu.Lock()
		if !m.voiceHoldDown {
			m.mu.Unlock()
			return
		}
		if !m.voiceHoldActive {
			dist := math.Hypot(float64(ev.X-m.voiceHoldStartX), float64(ev.Y-m.voiceHoldStartY))
			if dist > mobVoiceCancelJitterPx {
				if m.voiceHoldTimer != nil {
					m.voiceHoldTimer.Stop()
					m.voiceHoldTimer = nil
				}
				m.voiceHoldGen++
			}
			if dist > mobVoiceTapSlopPx {
				m.voiceHoldMovedFar = true
			}
			m.mu.Unlock()
			return
		}
		dy := float64(ev.Y - m.voiceHoldStartY)
		splitX := m.voiceHoldSplitX
		if splitX == 0 && m.voiceHoldWellW > 0 {
			splitX = m.voiceHoldWellW * 0.5
		}
		var vw float32
		if snap != nil {
			vw = snap.ViewportW
		}
		if vw <= 0 {
			if c := m.currentCtx(); c != nil {
				vw = c.Size().Peek().Width
			}
		}
		nextZone := "draft"
		if dy < -mobVoiceSlideUpThresholdPx {
			if vw > 0 && (ev.Window.X != 0 || ev.Window.Y != 0) {
				if ev.Window.X < vw*0.5 {
					nextZone = "cancel"
				} else {
					nextZone = "edit"
				}
			} else if ev.X < splitX {
				nextZone = "cancel"
			} else {
				nextZone = "edit"
			}
		}
		changed := nextZone != m.voiceHoldZone
		m.voiceHoldZone = nextZone
		m.mu.Unlock()

		if changed {
			m.triggerHaptic()
			m.notifyVoice()
		}

	case ui.PointerRelease, ui.PointerCancel:
		m.mu.Lock()
		wasDown := m.voiceHoldDown
		wasActive := m.voiceHoldActive
		movedFar := m.voiceHoldMovedFar
		heldOrigin := m.voiceHoldOrigin
		zone := m.voiceHoldZone
		if m.voiceHoldTimer != nil {
			m.voiceHoldTimer.Stop()
			m.voiceHoldTimer = nil
		}
		m.voiceHoldDown = false
		m.voiceHoldMovedFar = false
		m.voiceHoldOrigin = ""
		m.voiceHoldGen++
		canceled := ev.Kind == ui.PointerCancel
		m.mu.Unlock()

		if !wasDown {
			return
		}
		if !wasActive {
			releaseUnusedPlatformVoiceGesture()
			if !canceled && !movedFar {
				if heldOrigin == "toggle" {
					m.voiceHolding = !m.voiceHolding
					if !m.voiceHolding {
						m.cancelMobileVoiceSession()
					}
					m.triggerHaptic()
					m.notifyVoice()
				} else if !immediate {
					// Short tap (< 350ms) on unfocused empty composer box: focus TextArea so keyboard opens cleanly.
					m.focusComposer()
				}
			}
			return
		}
		m.releaseVoiceHold(snap, canceled || zone == "cancel", zone)
	}
}

func (m *MobileApp) activateVoiceHold(gen uint64, snap *mobileSnap) {
	m.mu.Lock()
	if !m.voiceHoldDown || m.voiceHoldGen != gen || m.voiceHoldActive {
		m.mu.Unlock()
		return
	}
	m.voiceHoldActive = true
	m.voiceHoldZone = "draft"
	m.voiceStatus = "requesting"
	m.voiceTranscript = ""
	m.voiceLevel = 0.12
	m.voiceSubmitOnDone = false
	m.voiceSessionGen++
	sessGen := m.voiceSessionGen
	if snap != nil {
		cp := *snap
		m.voiceTargetSnap = &cp
	}
	cl := m.client
	m.mu.Unlock()

	m.triggerHaptic()
	m.notifyVoice()

	ctrl, err := startMobileVoiceStream(cl, mobileVoiceStreamCallbacks{
		onRecording: func() {
			m.mu.Lock()
			if m.voiceSessionGen != sessGen {
				m.mu.Unlock()
				return
			}
			if m.voiceStatus == "requesting" {
				m.voiceStatus = "recording"
			}
			m.mu.Unlock()
			m.notifyVoice()
		},
		onLevel: func(lv float32) {
			m.mu.Lock()
			if m.voiceSessionGen != sessGen {
				m.mu.Unlock()
				return
			}
			m.voiceLevel = lv
			m.mu.Unlock()
			m.notifyVoice()
		},
		onTranscript: func(text string) {
			m.mu.Lock()
			if m.voiceSessionGen != sessGen {
				m.mu.Unlock()
				return
			}
			m.voiceTranscript = text
			if m.voiceStatus == "requesting" {
				m.voiceStatus = "recording"
			}
			m.mu.Unlock()
			m.notifyVoice()
		},
		onDone: func(text string) {
			m.mu.Lock()
			if m.voiceSessionGen != sessGen {
				m.mu.Unlock()
				return
			}
			finalText := strings.TrimSpace(text)
			if finalText == "" {
				finalText = strings.TrimSpace(m.voiceTranscript)
			}
			autoSubmit := m.voiceSubmitOnDone
			targetSnap := m.voiceTargetSnap
			m.voiceStatus = "idle"
			m.voiceHoldActive = false
			m.voiceTranscript = ""
			m.voiceLevel = 0
			m.voiceCtrl = nil
			m.voiceTargetSnap = nil
			m.mu.Unlock()

			if finalText == "" {
				m.pushToast("未识别到语音，请重试", state.ToastInfo)
				m.notifyVoice()
				return
			}
			m.applyMobileVoiceFinalText(targetSnap, finalText, autoSubmit)
		},
		onError: func(msg string) {
			m.mu.Lock()
			if m.voiceSessionGen != sessGen {
				m.mu.Unlock()
				return
			}
			m.voiceStatus = "idle"
			m.voiceHoldActive = false
			m.voiceTranscript = ""
			m.voiceLevel = 0
			m.voiceCtrl = nil
			m.voiceTargetSnap = nil
			m.mu.Unlock()

			m.pushToast(msg, state.ToastError)
			m.notifyVoice()
		},
	})
	if err != nil {
		m.mu.Lock()
		if m.voiceSessionGen == sessGen {
			m.voiceStatus = "idle"
			m.voiceHoldActive = false
			m.voiceTranscript = ""
			m.voiceLevel = 0
			m.voiceCtrl = nil
			m.voiceTargetSnap = nil
		}
		m.mu.Unlock()
		m.pushToast(err.Error(), state.ToastError)
		m.notifyVoice()
		return
	}

	m.mu.Lock()
	if m.voiceSessionGen != sessGen {
		m.mu.Unlock()
		ctrl.Cancel()
		return
	}
	m.voiceCtrl = ctrl
	// If user already released while startMobileVoiceStream was initializing, honor their release immediately.
	if !m.voiceHoldActive {
		if m.voiceStatus == "transcribing" {
			m.mu.Unlock()
			ctrl.Stop()
			return
		}
		m.voiceCtrl = nil
		m.mu.Unlock()
		ctrl.Cancel()
		return
	}
	m.mu.Unlock()
}

func (m *MobileApp) releaseVoiceHold(snap *mobileSnap, canceled bool, zone string) {
	m.mu.Lock()
	ctrl := m.voiceCtrl
	m.voiceHoldActive = false
	if snap != nil && m.voiceTargetSnap == nil {
		cp := *snap
		m.voiceTargetSnap = &cp
	}
	if canceled || zone == "cancel" {
		m.voiceSessionGen++
		m.voiceStatus = "idle"
		m.voiceTranscript = ""
		m.voiceLevel = 0
		m.voiceCtrl = nil
		m.voiceTargetSnap = nil
		m.mu.Unlock()

		if ctrl != nil {
			ctrl.Cancel()
		}
		m.triggerHaptic()
		m.pushToast("已取消语音输入", state.ToastInfo)
		m.notifyVoice()
		return
	}

	m.voiceSubmitOnDone = (zone == "draft")
	m.voiceStatus = "transcribing"
	m.mu.Unlock()

	m.triggerHaptic()
	m.notifyVoice()
	if ctrl != nil {
		ctrl.Stop()
	}
}

func (m *MobileApp) cancelMobileVoiceSession() {
	m.mu.Lock()
	if m.voiceHoldTimer != nil {
		m.voiceHoldTimer.Stop()
		m.voiceHoldTimer = nil
	}
	m.voiceHoldDown = false
	m.voiceHoldActive = false
	m.voiceHoldMovedFar = false
	m.voiceHoldOrigin = ""
	m.voiceHoldGen++
	m.voiceSessionGen++
	ctrl := m.voiceCtrl
	m.voiceCtrl = nil
	m.voiceStatus = "idle"
	m.voiceTranscript = ""
	m.voiceLevel = 0
	m.voiceTargetSnap = nil
	m.mu.Unlock()

	releaseUnusedPlatformVoiceGesture()
	if ctrl != nil {
		ctrl.Cancel()
	}
	m.notifyVoice()
}

func (m *MobileApp) applyMobileVoiceFinalText(snap *mobileSnap, text string, autoSubmit bool) {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return
	}
	if autoSubmit && snap != nil && snap.HasSession {
		m.sendVoiceTextMessage(snap, clean)
		return
	}
	// Edit mode (slid up-right): hand off text to UI thread so composerInputSig
	// and keyboard focus update with zero data races against layout frames.
	m.mu.Lock()
	m.pendingVoiceEditText = clean
	m.pendingVoiceEditReady = true
	m.mu.Unlock()
	m.pushToast("已填入输入框，可继续编辑", state.ToastSuccess)
	m.notifyVoice()
	m.scheduleFlushPendingUI()
}

func (m *MobileApp) sendVoiceTextMessage(snap *mobileSnap, text string) {
	if snap == nil || !snap.HasSession {
		return
	}
	agentID := snap.Session.AgentID
	sessionID := snap.Session.ID
	if agentID == "" {
		agentID = snap.Agent.ID
	}
	outgoingText := state.ExpandSystemMentions(text, api.ScopeKey(agentID, sessionID))
	enqueue := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
	var tempQueueID string
	var tempLocalMsgID string
	if m.store != nil {
		nowStr := time.Now().UTC().Format(time.RFC3339)
		if enqueue {
			tempQueueID = fmt.Sprintf("mob-vq-%d", time.Now().UnixNano())
			m.store.UpsertCommand(api.Command{
				ID:        tempQueueID,
				SessionID: sessionID,
				AgentID:   agentID,
				Action:    "enqueue",
				State:     "queued",
				Text:      outgoingText,
				CreatedAt: nowStr,
			})
			m.pushToast("语音已加入待发送队列", state.ToastSuccess)
		} else {
			tempLocalMsgID = fmt.Sprintf("optimistic-mob-vlocal-%d", time.Now().UnixNano())
			localMsg := api.Message{
				ID:        tempLocalMsgID,
				SessionID: sessionID,
				AgentID:   agentID,
				Role:      "user",
				Kind:      "message",
				Text:      outgoingText,
				CreatedAt: nowStr,
			}
			m.store.Update(func(st *state.State) {
				key := api.ScopeKey(agentID, sessionID)
				st.Messages[key] = append(st.Messages[key], localMsg)
			})
			m.pendingScrollToEnd.Store(true)
		}
	}
	m.Invalidate()

	cl := m.Client()
	if cl == nil || sessionID == "" || agentID == "" {
		return
	}
	provider := snap.Composer.SelectedProvider
	model := snap.Composer.SelectedModel
	effort := snap.Composer.SelectedEffort

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		cmd, err := cl.SendMessage(ctx, api.SendMessageRequest{
			SessionID: sessionID,
			AgentID:   agentID,
			Text:      outgoingText,
			Provider:  provider,
			Model:     model,
			Effort:    effort,
			Enqueue:   enqueue,
		})
		if err != nil {
			if m.store != nil {
				if tempQueueID != "" {
					m.store.RemoveCommand(agentID, sessionID, tempQueueID)
				}
				if tempLocalMsgID != "" {
					m.store.Update(func(st *state.State) {
						key := api.ScopeKey(agentID, sessionID)
						msgs := st.Messages[key]
						for i := len(msgs) - 1; i >= 0; i-- {
							if msgs[i].ID == tempLocalMsgID {
								st.Messages[key] = append(msgs[:i], msgs[i+1:]...)
								break
							}
						}
					})
				}
			}
			// Preserve dictated text back into the composer so the user never loses speech on send failure.
			m.mu.Lock()
			m.pendingVoiceEditText = text
			m.pendingVoiceEditReady = true
			m.mu.Unlock()
			m.pushToast("语音发送失败，已保留文字至输入框："+err.Error(), state.ToastError)
			m.scheduleFlushPendingUI()
			return
		}
		if m.store != nil {
			if tempQueueID != "" && cmd.ID != tempQueueID {
				m.store.RemoveCommand(agentID, sessionID, tempQueueID)
			}
			if cmd.ID != "" {
				m.store.UpsertCommand(cmd)
			}
		}
		m.Invalidate()
	}()
}

// renderMobileVoiceOverlay draws the full-screen translucent WeChat-style press-and-hold
// live STT overlay (1:1 port of MobileVoiceHold.tsx + mobileVoice.css).
func (m *MobileApp) renderMobileVoiceOverlay() {
	c := ui.Current()
	showVoice := ui.NewMemo(func() bool {
		m.voiceRev.Track()
		active, statusStr, _, _, _ := m.voiceHoldSnapshot()
		if !active && statusStr != "transcribing" {
			return false
		}
		return statusStr != "" && statusStr != "idle"
	})

	ui.Show(showVoice, func() {
		ui.Overlay(func() {
			ui.Dynamic(func() {
				m.voiceRev.Track()
				active, statusStr, zone, transcript, level := m.voiceHoldSnapshot()
				if (!active && statusStr != "transcribing") || statusStr == "" || statusStr == "idle" {
					return
				}
				p := m.currentPalette()
				sa := c.SafeArea().Get()

				bubbleBg := p.Orange
				switch zone {
				case "cancel":
					bubbleBg = s.Hex("#DC2626")
				case "edit":
					bubbleBg = s.Hex("#10B981")
				}

				statusTitle := "松手发送"
				switch {
				case statusStr == "requesting":
					statusTitle = "正在启动麦克风…"
				case statusStr == "transcribing":
					statusTitle = "正在完成语音识别…"
				case zone == "cancel":
					statusTitle = "松手取消"
				case zone == "edit":
					statusTitle = "松手编辑文字"
				}

				safeBottom := sa.Bottom
				if safeBottom < 16 {
					safeBottom = 16
				}

				ui.Column().Key("mob-voice-overlay").
					Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.Background(s.RGBA(14, 14, 24, 0.88)), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(sa.Top+48, 20, safeBottom+20, 20)).
					Children(func() {
						ui.Spacer()

						// Center live speech bubble + live status text
						ui.Column().Key("mob-voice-center").
							Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(16)).
							Children(func() {
								hasTranscript := strings.TrimSpace(transcript) != ""
								bubbleAttrs := []s.Attr{
									s.MinHeight(108),
									s.Radius(28),
									s.Background(bubbleBg),
									s.Shadow(s.BoxShadow{X: 0, Y: 12, Blur: 36, Spread: -4, Color: s.RGBA(0, 0, 0, 0.42)}),
									s.Align(s.Center),
									s.Justify(s.Center),
								}
								if hasTranscript {
									bubbleAttrs = append(bubbleAttrs, s.Width(s.Percent(94)), s.MaxWidth(400), s.Padding(18, 22))
								} else {
									bubbleAttrs = append(bubbleAttrs, s.Width(204), s.Padding(20, 24))
								}
								ui.Column().Key("mob-voice-bubble").
									Style(bubbleAttrs...).
									Children(func() {
										if hasTranscript {
											ui.ScrollView().Style(s.Width(s.Percent(100)), s.MaxHeight(220)).Children(func() {
												ui.Text(transcript).
													Style(s.FontSize(18), s.FontWeight(550), s.LineHeight(1.55), s.TextColor(s.Hex("#FFFFFF")))
											})
										} else {
											ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(14)).Children(func() {
												mobSVGIcon("mic", 30, s.Hex("#FFFFFF"))
												// 9-bar voice-reactive waveform (1:1 MobileVoiceHold.tsx)
												ui.Row().Style(s.Height(34), s.Align(s.Center), s.Gap(3.5)).Children(func() {
													weights := []float32{0.42, 0.68, 0.90, 0.76, 1.0, 0.80, 0.92, 0.65, 0.45}
													lv := level
													if lv < 0.16 {
														lv = 0.16
													}
													for i, w := range weights {
														barH := float32(8) + 24*lv*w
														if barH > 32 {
															barH = 32
														}
														ui.Box().Key(fmt.Sprintf("mob-vbar-%d", i)).
															Style(s.Width(3.5), s.Height(barH), s.Radius(2), s.Background(s.Hex("#FFFFFF")))
													}
												})
											})
										}
									})

								ui.Text(statusTitle).
									Style(s.FontSize(17), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))

								ui.Text("左上滑取消 · 右上滑编辑").
									Style(s.FontSize(13), s.TextColor(s.RGBA(255, 255, 255, 0.72)), s.SingleLine(true))
							})

						ui.Spacer()

						// Bottom dual gesture zones: [✕ 取消] (left) and [✎ 编辑] (right)
						ui.Column().Style(s.Width(s.Percent(100)), s.Gap(16), s.Align(s.Center)).Children(func() {
							ui.Row().Key("mob-voice-zones").
								Style(s.Width(s.Percent(100)), s.Gap(18), s.Justify(s.SpaceBetween)).
								Children(func() {
									cancelBg := s.RGBA(255, 255, 255, 0.14)
									cancelBorder := s.RGBA(255, 255, 255, 0.22)
									if zone == "cancel" {
										cancelBg = s.RGBA(220, 38, 38, 0.82)
										cancelBorder = s.Hex("#FCA5A5")
									}
									ui.Row().Key("mob-voice-zone-cancel").
										Style(s.Grow(1), s.Height(74), s.Radius(37), s.Background(cancelBg), s.BorderWidth(1.5), s.BorderColor(cancelBorder), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).
										Children(func() {
											mobSVGIcon("x", 22, s.Hex("#FFFFFF"))
											ui.Text("取消").Style(s.FontSize(16), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
										})

									editBg := s.RGBA(255, 255, 255, 0.14)
									editBorder := s.RGBA(255, 255, 255, 0.22)
									if zone == "edit" {
										editBg = s.RGBA(16, 185, 129, 0.82)
										editBorder = s.Hex("#6EE7B7")
									}
									ui.Row().Key("mob-voice-zone-edit").
										Style(s.Grow(1), s.Height(74), s.Radius(37), s.Background(editBg), s.BorderWidth(1.5), s.BorderColor(editBorder), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).
										Children(func() {
											mobSVGIcon("edit", 20, s.Hex("#FFFFFF"))
											ui.Text("编辑").Style(s.FontSize(16), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
										})
								})

							// Bottom speaking dock indicator
							dockBg := s.RGBA(255, 255, 255, 0.16)
							if zone == "draft" {
								dockBg = s.RGBA(232, 93, 4, 0.36)
							}
							ui.Row().Key("mob-voice-arc").
								Style(s.Width(s.Percent(100)), s.Height(52), s.Radius(26), s.Background(dockBg), s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.24)), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).
								Children(func() {
									mobSVGIcon("mic", 17, s.Hex("#FFFFFF"))
									dockHint := "松手直接发送"
									if zone == "cancel" {
										dockHint = "松手将取消发送"
									} else if zone == "edit" {
										dockHint = "松手填入输入框编辑"
									}
									ui.Text(dockHint).Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
						})
					})
			})
		})
	})
}
