package shell

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	capsuleWindowWidth  = 468
	capsuleWindowHeight = 64
)

// capsuleState owns the shared thread-safe state and Braun ET66 pill UI for
// the Floating Recording Capsule (hosted in a native frameless always-on-top
// VibrancyGlassClear window on Desktop, or an in-window floating pill overlay
// in WASM / headless tests).
type capsuleState struct {
	wb *Workbench

	mu            sync.RWMutex
	visible       bool
	inWindowMode  bool
	busy          bool
	polling       bool
	lastPollAt    time.Time
	status        api.NativeRecordingStatus
	offlineActive bool
	offlinePaused bool
	offlineStart  time.Time
	offlineAccum  time.Duration
	bookmarks     int

	platform *capsulePlatform
}

func newCapsuleState(wb *Workbench) *capsuleState {
	cs := &capsuleState{
		wb: wb,
	}
	cs.platform = newCapsulePlatform(cs)
	return cs
}

func (cs *capsuleState) Visible() bool {
	if cs == nil {
		return false
	}
	cs.mu.RLock()
	v := cs.visible
	cs.mu.RUnlock()
	return v
}

func (cs *capsuleState) InWindowVisible() bool {
	if cs == nil {
		return false
	}
	cs.mu.RLock()
	v := cs.visible && cs.inWindowMode
	cs.mu.RUnlock()
	return v
}

// Show makes the Floating Recording Capsule visible (native window on Desktop when
// mygo.App is ready, or in-window floating pill overlay in WASM / headless tests).
func (cs *capsuleState) Show() {
	if cs == nil {
		return
	}
	nativeShown := cs.platform != nil && cs.platform.show()
	cs.mu.Lock()
	cs.visible = true
	cs.inWindowMode = !nativeShown
	cs.mu.Unlock()
	cs.pollOnceAsync(true)
	cs.invalidate()
}

// Hide hides the Floating Recording Capsule without interrupting any active recording.
func (cs *capsuleState) Hide() {
	if cs == nil {
		return
	}
	cs.mu.Lock()
	cs.visible = false
	cs.inWindowMode = false
	cs.mu.Unlock()
	if cs.platform != nil {
		cs.platform.hide()
	}
	cs.invalidate()
}

// Toggle toggles Floating Recording Capsule visibility.
func (cs *capsuleState) Toggle() {
	if cs == nil {
		return
	}
	if cs.Visible() {
		cs.Hide()
	} else {
		cs.Show()
	}
}

// Close destroys any native capsule window on shutdown.
func (cs *capsuleState) Close() {
	if cs == nil {
		return
	}
	cs.mu.Lock()
	cs.visible = false
	cs.inWindowMode = false
	cs.mu.Unlock()
	if cs.platform != nil {
		cs.platform.destroy()
	}
}

func (cs *capsuleState) invalidate() {
	if cs.platform != nil {
		cs.platform.invalidate()
	}
	if cs.wb != nil {
		cs.wb.Invalidate()
	}
}

func (cs *capsuleState) snapshot(now time.Time) (api.NativeRecordingStatus, bool, int) {
	cs.mu.RLock()
	st := cs.status
	busy := cs.busy
	bms := cs.bookmarks
	if cs.wb != nil && cs.wb.client == nil {
		if cs.offlineActive {
			if cs.offlinePaused {
				st.State = "paused"
				st.ElapsedSeconds = int(cs.offlineAccum.Seconds())
				st.RMS = 0.04
			} else {
				st.State = "recording"
				elapsed := cs.offlineAccum
				if !cs.offlineStart.IsZero() && !now.IsZero() && now.After(cs.offlineStart) {
					elapsed += now.Sub(cs.offlineStart)
				}
				st.ElapsedSeconds = int(elapsed.Seconds())
				// Gentle synthetic voice activity meter for offline preview
				phase := float64(now.UnixMilli()%2400) / 2400.0 * 2 * math.Pi
				st.RMS = 0.34 + 0.24*math.Abs(math.Sin(phase))
			}
			if st.Title == "" {
				st.Title = "实时会议录音"
			}
		} else if st.State == "" {
			st.State = "idle"
		}
	}
	cs.mu.RUnlock()
	return st, busy, bms
}

func (cs *capsuleState) pollOnceAsync(force bool) {
	if cs == nil || cs.wb == nil || cs.wb.client == nil {
		return
	}
	cs.mu.Lock()
	if cs.polling {
		cs.mu.Unlock()
		return
	}
	if !force && time.Since(cs.lastPollAt) < 900*time.Millisecond {
		cs.mu.Unlock()
		return
	}
	cs.polling = true
	cs.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rec, err := cs.wb.client.GetNativeRecordingStatus(ctx)
		cs.mu.Lock()
		cs.polling = false
		cs.lastPollAt = time.Now()
		if err == nil {
			cs.status = rec
		}
		cs.mu.Unlock()
		cs.invalidate()
	}()
}

func (cs *capsuleState) togglePlayPause() {
	if cs == nil || cs.wb == nil {
		return
	}
	now := time.Now()
	if cs.wb.client == nil {
		cs.mu.Lock()
		switch {
		case !cs.offlineActive:
			cs.offlineActive = true
			cs.offlinePaused = false
			cs.offlineStart = now
			cs.offlineAccum = 0
		case cs.offlinePaused:
			cs.offlinePaused = false
			cs.offlineStart = now
		default:
			if !cs.offlineStart.IsZero() {
				cs.offlineAccum += now.Sub(cs.offlineStart)
			}
			cs.offlinePaused = true
		}
		cs.mu.Unlock()
		cs.invalidate()
		return
	}

	cs.mu.Lock()
	if cs.busy {
		cs.mu.Unlock()
		return
	}
	curState := strings.ToLower(strings.TrimSpace(cs.status.State))
	cs.busy = true
	cs.mu.Unlock()
	cs.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var (
			rec api.NativeRecordingStatus
			err error
		)
		switch curState {
		case "recording":
			rec, err = cs.wb.client.PauseNativeRecording(ctx)
		case "paused":
			rec, err = cs.wb.client.ResumeNativeRecording(ctx)
		default:
			rec, err = cs.wb.client.StartNativeRecording(ctx, api.NativeRecordingStartRequest{
				Mode: "dual",
			})
		}
		cs.mu.Lock()
		cs.busy = false
		if err == nil {
			cs.status = rec
			cs.lastPollAt = time.Now()
		}
		cs.mu.Unlock()
		if err != nil {
			cs.wb.store.PushToast("录音控制失败："+err.Error(), state.ToastError, 3*time.Second)
		}
		cs.invalidate()
	}()
}

func (cs *capsuleState) bookmark() {
	if cs == nil || cs.wb == nil {
		return
	}
	if cs.wb.client == nil {
		cs.mu.Lock()
		cs.bookmarks++
		n := cs.bookmarks
		cs.mu.Unlock()
		cs.wb.store.PushToast(fmt.Sprintf("已标记第 %d 处会议重点", n), state.ToastSuccess, 2500*time.Millisecond)
		cs.invalidate()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		rec, err := cs.wb.client.BookmarkNativeRecording(ctx)
		cs.mu.Lock()
		if err == nil {
			cs.status = rec
			cs.bookmarks++
		}
		cs.mu.Unlock()
		if err != nil {
			cs.wb.store.PushToast("标记重点失败："+err.Error(), state.ToastWarning, 3*time.Second)
		} else {
			cs.wb.store.PushToast("已标记当前片段为重点", state.ToastSuccess, 2500*time.Millisecond)
		}
		cs.invalidate()
	}()
}

func (cs *capsuleState) stopRecording() {
	if cs == nil || cs.wb == nil {
		return
	}
	if cs.wb.client == nil {
		cs.mu.Lock()
		cs.offlineActive = false
		cs.offlinePaused = false
		cs.offlineAccum = 0
		cs.status.State = "idle"
		cs.status.ElapsedSeconds = 0
		cs.mu.Unlock()
		cs.wb.store.PushToast("录音已结束", state.ToastInfo, 2500*time.Millisecond)
		cs.invalidate()
		return
	}
	cs.mu.Lock()
	if cs.busy {
		cs.mu.Unlock()
		return
	}
	cs.busy = true
	cs.mu.Unlock()
	cs.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		rec, err := cs.wb.client.StopNativeRecording(ctx)
		cs.mu.Lock()
		cs.busy = false
		if err == nil {
			cs.status = rec
			cs.lastPollAt = time.Now()
		}
		cs.mu.Unlock()
		if err != nil {
			cs.wb.store.PushToast("停止录音失败："+err.Error(), state.ToastError, 3*time.Second)
		} else {
			cs.wb.store.PushToast("录音已结束，正在同步会议纪要", state.ToastSuccess, 3*time.Second)
		}
		cs.invalidate()
	}()
}

func (cs *capsuleState) openMeetings() {
	if cs == nil || cs.wb == nil {
		return
	}
	cs.wb.FocusMainWindow()
	cs.wb.Navigate(state.RouteMeetings, "")
}

// NotifyQuickRecordTriggered refreshes capsule status and ensures the capsule is visible.
func (cs *capsuleState) NotifyQuickRecordTriggered() {
	if cs == nil {
		return
	}
	if cs.wb != nil && cs.wb.client == nil {
		// Mirror meetings.TriggerQuickRecord toggle offline.
		cs.mu.Lock()
		now := time.Now()
		switch {
		case !cs.offlineActive:
			cs.offlineActive = true
			cs.offlinePaused = false
			cs.offlineStart = now
			cs.offlineAccum = 0
		case cs.offlinePaused:
			cs.offlinePaused = false
			cs.offlineStart = now
		default:
			cs.offlineActive = false
			cs.offlinePaused = false
			cs.offlineAccum = 0
		}
		cs.mu.Unlock()
	}
	cs.Show()
}

// ViewWindow renders the standalone 468x64 native Floating Recording Capsule window.
func (cs *capsuleState) ViewWindow(c *ui.Context) {
	if cs == nil || c == nil {
		return
	}
	var dark bool
	if cs.wb != nil && cs.wb.store != nil {
		cs.wb.store.Read(func(st *state.State) { dark = st.Dark })
	}
	pal := theme.For(dark)
	c.SetTheme(theme.UITheme(dark))
	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(ui.Transparent)
	}
	cs.renderPill(c, pal, true)
}

// ViewOverlay renders the floating Braun ET66 Recording Capsule anchored at
// bottom-center inside the main workbench window (WASM / headless fallback).
func (cs *capsuleState) ViewOverlay(c *ui.Context, pal theme.Palette) {
	if cs == nil || !cs.InWindowVisible() {
		return
	}
	ui.Overlay(c, func() {
		ui.Row(c.Key("capsule-overlay-host")).
			Fill().
			Justify(ui.Center).
			AlignItems(ui.End).
			Padding(0, 0, 22, 0).
			PassThrough().
			Children(func() {
				cs.renderPill(c, pal, false)
			})
	})
}

func (cs *capsuleState) renderPill(c *ui.Context, pal theme.Palette, nativeWindow bool) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	rec, busy, _ := cs.snapshot(now)
	stateStr := strings.ToLower(strings.TrimSpace(rec.State))
	isRecording := stateStr == "recording"
	isPaused := stateStr == "paused"
	isActive := isRecording || isPaused || stateStr == "stopping"

	if isActive {
		c.After(time.Second)
		cs.pollOnceAsync(false)
	}

	// Translucent Braun ET66 dark glass instrument chassis
	pillBg := ui.RGBA(20, 22, 27, 0.90)
	borderCol := ui.RGBA(255, 255, 255, 0.16)
	if !pal.Dark && !c.Vibrancy() {
		pillBg = ui.RGBA(27, 30, 36, 0.94)
		borderCol = ui.RGBA(255, 255, 255, 0.18)
	} else if c.Vibrancy() {
		pillBg = ui.RGBA(18, 20, 25, 0.56)
		borderCol = ui.RGBA(255, 255, 255, 0.22)
	}

	pill := ui.Row(c.Key("recording-capsule-pill")).
		Width(capsuleWindowWidth).
		Height(capsuleWindowHeight).
		Padding(0, 14).
		Gap(10).
		AlignItems(ui.Center).
		Radius(32).
		Background(pillBg).
		Border(1, borderCol).
		Role(ui.RoleRegion).
		Label("星序录音悬浮胶囊")
	if !nativeWindow {
		pill.Shadow(0, 12, 32, -4, ui.RGBA(0, 0, 0, 0.42))
	}

	pill.Children(func() {
		// Left drag area: pulsing LED + status/timer + live waveform
		dragZone := ui.Row(c.Key("capsule-drag-zone")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Gap(9).
			AlignItems(ui.Center)
		if nativeWindow {
			dragZone.DragWindow()
		}
		dragZone.Children(func() {
			// Pulsing Recording LED
			ledCol := ui.Hex("#6E727C")
			if isRecording {
				ledCol = ui.Hex("#EF4444")
			} else if isPaused {
				ledCol = pal.Amber
			}
			ui.Box(c.Key("capsule-led")).
				Size(16, 16).
				Shrink(0).
				Draw(func(painter *ui.Painter, r ui.Rect) {
					cx := r.X + r.W/2
					cy := r.Y + r.H/2
					if isRecording {
						t := float64(painter.Now().UnixMilli()%1200) / 1200.0
						haloR := float32(4.0 + t*3.8)
						alpha := float32((1.0 - t) * 0.45)
						painter.Fill(
							ui.Rect{X: cx - haloR, Y: cy - haloR, W: haloR * 2, H: haloR * 2},
							ui.RGBA(239, 68, 68, alpha),
							haloR,
						)
						painter.AnimationFrameRate(24)
					}
					dotR := float32(4.2)
					painter.Fill(
						ui.Rect{X: cx - dotR, Y: cy - dotR, W: dotR * 2, H: dotR * 2},
						ledCol,
						dotR,
					)
				})

			// Status label + monospace Braun LCD elapsed clock
			ui.Column(c).Gap(1).Shrink(0).Children(func() {
				badge := "待机"
				badgeCol := ui.Hex("#9EA6B6")
				if isRecording {
					badge = "REC"
					badgeCol = ui.Hex("#F87171")
				} else if isPaused {
					badge = "PAUSED"
					badgeCol = pal.Amber
				}
				ui.Text(c, badge).
					Font("monospace").
					FontSize(9.5).
					FontWeight(700).
					TextColor(badgeCol).
					SingleLine()
				ui.Text(c, formatCapsuleClock(rec.ElapsedSeconds)).
					Font("monospace").
					FontSize(13.5).
					FontWeight(700).
					TextColor(ui.Hex("#F3F4F6")).
					SingleLine()
			})

			// Live RMS waveform bar (14 Braun equalizer bars)
			rms := float32(rec.RMS)
			if rms < 0 {
				rms = 0
			} else if rms > 1 {
				rms = 1
			}
			ui.Box(c.Key("capsule-waveform")).
				Grow(1).
				MinWidth(60).
				Height(28).
				Radius(6).
				Background(ui.RGBA(255, 255, 255, 0.06)).
				Draw(func(painter *ui.Painter, r ui.Rect) {
					drawCapsuleWaveform(painter, r, rms, isRecording, isPaused)
				})
		})

		// Control cluster: Pause/Resume(Start), Bookmark, Stop, Open Meetings, Hide (—)
		ui.Row(c).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
			// Pause / Resume / Start
			playTip := "开始录音"
			playIcon := "mic"
			playAccent := pal.Orange
			if isRecording {
				playTip = "暂停录音"
				playIcon = "clock"
				playAccent = ui.Hex("#F59E0B")
			} else if isPaused {
				playTip = "继续录音"
				playIcon = "mic"
				playAccent = pal.Emerald
			}
			if capsuleIconButton(c, "capsule-play-pause", playIcon, playTip, playAccent, false, busy).Clicked() && !busy {
				cs.togglePlayPause()
			}

			// Bookmark
			if capsuleIconButton(c, "capsule-bookmark", "pin", "标记重点", ui.Hex("#E5E7EB"), false, !isActive || busy).Clicked() && isActive && !busy {
				cs.bookmark()
			}

			// Stop
			if capsuleIconButton(c, "capsule-stop", "stop", "停止录音", ui.Hex("#EF4444"), isActive, !isActive || busy).Clicked() && isActive && !busy {
				cs.stopRecording()
			}

			// Open Meetings
			if capsuleIconButton(c, "capsule-open-meetings", "maximize", "打开会议工作台", ui.Hex("#E5E7EB"), false, false).Clicked() {
				cs.openMeetings()
			}

			// Hide (—) without stopping recording
			hideBtn := ui.ButtonBase(c.Key("capsule-hide")).
				Size(28, 28).
				Radius(14).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Background(ui.RGBA(255, 255, 255, 0.08)).
				Cursor(ui.CursorPointer).
				Label("隐藏录音胶囊").
				Tooltip("隐藏悬浮胶囊（不中断录音）")
			if hideBtn.Hovered() {
				hideBtn.Background(ui.RGBA(255, 255, 255, 0.18))
			}
			hideBtn.Children(func() {
				ui.Text(c, "—").FontSize(13).FontWeight(700).TextColor(ui.Hex("#D1D5DB")).SingleLine()
			})
			if hideBtn.Clicked() {
				cs.Hide()
			}
		})
	})
}

func capsuleIconButton(c *ui.Context, key, iconName, tip string, fg ui.Color, tinted, disabled bool) ui.Element {
	bg := ui.RGBA(255, 255, 255, 0.09)
	if tinted {
		bg = ui.RGBA(239, 68, 68, 0.22)
	}
	if disabled {
		bg = ui.RGBA(255, 255, 255, 0.04)
		fg = ui.RGBA(255, 255, 255, 0.28)
	}
	btn := ui.ButtonBase(c.Key(key)).
		Size(28, 28).
		Radius(14).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Background(bg).
		Label(tip).
		Tooltip(tip).
		Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() {
			if tinted {
				btn.Background(ui.RGBA(239, 68, 68, 0.36))
			} else {
				btn.Background(ui.RGBA(255, 255, 255, 0.20))
			}
		}
	}
	btn.Children(func() {
		if ic := theme.Icon(iconName); ic != nil {
			ui.Icon(c, ic).FontSize(13.5).TextColor(fg)
		}
	})
	return btn
}

func drawCapsuleWaveform(painter *ui.Painter, r ui.Rect, rms float32, recording, paused bool) {
	if r.W <= 8 || r.H <= 6 {
		return
	}
	const bars = 14
	padX := float32(6)
	gap := float32(3)
	barW := (r.W - padX*2 - gap*float32(bars-1)) / float32(bars)
	if barW < 2 {
		barW = 2
	}
	maxH := r.H - 8
	nowSec := float64(painter.Now().UnixMilli()) / 1000.0
	if recording {
		painter.AnimationFrameRate(24)
	}

	for i := 0; i < bars; i++ {
		x := r.X + padX + float32(i)*(barW+gap)
		var amp float32
		if recording {
			base := float32(math.Sqrt(float64(rms)))
			if base < 0.18 {
				base = 0.18
			}
			wave := 0.55 + 0.45*float32(math.Abs(math.Sin(nowSec*4.8+float64(i)*0.62)))
			amp = base * wave
		} else if paused {
			amp = 0.16
		} else {
			amp = 0.10
		}
		h := amp * maxH
		if h < 3 {
			h = 3
		}
		y := r.Y + (r.H-h)/2
		col := ui.RGBA(255, 255, 255, 0.20)
		if recording {
			if amp > 0.78 {
				col = ui.Hex("#F97316")
			} else {
				col = ui.Hex("#34D399")
			}
		} else if paused {
			col = ui.Hex("#F59E0B")
		}
		painter.Fill(ui.Rect{X: x, Y: y, W: barW, H: h}, col, barW/2)
	}
}

func formatCapsuleClock(totalSec int) string {
	if totalSec < 0 {
		totalSec = 0
	}
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
