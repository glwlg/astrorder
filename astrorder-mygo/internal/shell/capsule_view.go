package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/meetings"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	capsulePillWidth    = 476
	capsulePillHeight   = 58
	capsuleShadowPadX   = 12
	capsuleShadowPadY   = 10
	capsuleWindowWidth  = capsulePillWidth + capsuleShadowPadX*2
	capsuleWindowHeight = capsulePillHeight + capsuleShadowPadY*2
)

// capsuleState owns the shared thread-safe state and Braun ET66 pill UI for
// the Floating Recording Capsule (hosted in a native frameless always-on-top
// transparent Panel window on Desktop, or an in-window floating pill overlay
// in WASM / headless tests).
type capsuleState struct {
	wb *Workbench

	mu             sync.RWMutex
	visible        bool
	inWindowMode   bool
	userDismissed  bool
	manualIdleOpen bool
	wasActive      bool
	lastStoreRec   bool
	meetingsBound  bool
	busy           bool
	polling        bool
	lastPollAt     time.Time
	status         api.NativeRecordingStatus
	offlineActive  bool
	offlinePaused  bool
	offlineStart   time.Time
	offlineAccum   time.Duration
	bookmarks      int
	unsubStore     func()

	revMu  sync.Mutex
	rev    *state.LocalRev
	visRev *state.LocalRev

	platform *capsulePlatform
}

func newCapsuleState(wb *Workbench) *capsuleState {
	cs := &capsuleState{
		wb:     wb,
		rev:    state.NewLocalRev(),
		visRev: state.NewLocalRev(),
	}
	cs.platform = newCapsulePlatform(cs)
	if wb != nil && wb.store != nil {
		cs.unsubStore = wb.store.Subscribe(cs.onStoreChanged)
	}
	return cs
}

func (cs *capsuleState) localRev() *state.LocalRev {
	if cs == nil {
		return nil
	}
	cs.revMu.Lock()
	if cs.rev == nil {
		cs.rev = state.NewLocalRev()
	}
	r := cs.rev
	cs.revMu.Unlock()
	return r
}

func (cs *capsuleState) visLocalRev() *state.LocalRev {
	if cs == nil {
		return nil
	}
	cs.revMu.Lock()
	if cs.visRev == nil {
		cs.visRev = state.NewLocalRev()
	}
	r := cs.visRev
	cs.revMu.Unlock()
	return r
}

// bindMeetingsCapsule connects Meetings recording controls and the Floating Recording Capsule
// so starting/resuming/pausing/stopping recording from inside Meetings automatically shows,
// syncs, and cleans up the floating capsule bubble.
func (w *Workbench) bindMeetingsCapsule() {
	if w == nil || w.meetingsPage == nil || w.capsule == nil {
		return
	}
	w.capsule.mu.Lock()
	if w.capsule.meetingsBound {
		w.capsule.mu.Unlock()
		return
	}
	w.capsule.meetingsBound = true
	w.capsule.mu.Unlock()

	w.meetingsPage.SetCapsuleCallbacks(meetings.CapsuleCallbacks{
		OnRecordingStatus: func(st api.NativeRecordingStatus, userInitiated bool) {
			w.capsule.SyncRecordingStatus(st, userInitiated)
		},
		OnToggleCapsule: func() {
			w.capsule.ToggleOrShowForActiveRecording()
		},
		IsCapsuleVisible: func() bool {
			if w.capsule == nil {
				return false
			}
			w.capsule.visLocalRev().Track()
			return w.capsule.Visible()
		},
	})
}

func (cs *capsuleState) ensureMeetingsBound() {
	if cs == nil || cs.wb == nil || cs.wb.meetingsPage == nil {
		return
	}
	cs.mu.RLock()
	bound := cs.meetingsBound
	cs.mu.RUnlock()
	if !bound {
		cs.wb.bindMeetingsCapsule()
	}
}

func (cs *capsuleState) onStoreChanged() {
	if cs == nil || cs.wb == nil || cs.wb.store == nil {
		return
	}
	cs.ensureMeetingsBound()

	var recFlag bool
	cs.wb.store.Read(func(st *state.State) {
		recFlag = st.MeetingRecording
	})

	cs.mu.Lock()
	prevFlag := cs.lastStoreRec
	cs.lastStoreRec = recFlag
	cs.mu.Unlock()

	if recFlag == prevFlag {
		return
	}
	if recFlag {
		var st api.NativeRecordingStatus
		if cs.wb.meetingsPage != nil {
			st = cs.wb.meetingsPage.RecordingStatus()
		}
		if !isCapsuleActiveState(st.State) {
			st.State = "recording"
		}
		cs.SyncRecordingStatus(st, true)
	} else {
		var st api.NativeRecordingStatus
		if cs.wb.meetingsPage != nil {
			st = cs.wb.meetingsPage.RecordingStatus()
		}
		if st.State == "" || isCapsuleActiveState(st.State) {
			st.State = "idle"
		}
		cs.SyncRecordingStatus(st, false)
	}
}

func isCapsuleActiveState(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "starting", "recording", "paused", "stopping":
		return true
	default:
		return false
	}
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
	cs.ensureMeetingsBound()
	nativeShown := cs.platform != nil && cs.platform.show()
	cs.mu.Lock()
	prevVis := cs.visible
	cs.visible = true
	cs.inWindowMode = !nativeShown
	cs.userDismissed = false
	active := isCapsuleActiveState(cs.status.State) || (cs.wb != nil && cs.wb.client == nil && cs.offlineActive)
	if !active {
		cs.manualIdleOpen = true
	} else {
		cs.manualIdleOpen = false
	}
	cs.mu.Unlock()
	if !prevVis {
		cs.visLocalRev().Notify()
	}
	cs.pollOnceAsync(true)
	cs.invalidate()
}

// Hide hides the Floating Recording Capsule without interrupting any active recording.
func (cs *capsuleState) Hide() {
	cs.hideInternal(true)
}

func (cs *capsuleState) hideInternal(byUser bool) {
	if cs == nil {
		return
	}
	cs.mu.Lock()
	prevVis := cs.visible
	cs.visible = false
	cs.inWindowMode = false
	cs.manualIdleOpen = false
	if byUser {
		active := isCapsuleActiveState(cs.status.State) || (cs.wb != nil && cs.wb.client == nil && cs.offlineActive)
		if active {
			cs.userDismissed = true
		}
	}
	cs.mu.Unlock()
	if cs.platform != nil {
		cs.platform.hide()
	}
	if prevVis {
		cs.visLocalRev().Notify()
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

// ToggleOrShowForActiveRecording toggles visibility from the Meetings toolbar button.
func (cs *capsuleState) ToggleOrShowForActiveRecording() {
	if cs == nil {
		return
	}
	if cs.Visible() {
		cs.Hide()
		return
	}
	cs.Show()
}

// SyncRecordingStatus updates capsule state from Meetings / backend status and automatically
// shows the floating recording bubble whenever recording starts or resumes (and hides it
// cleanly once recording stops, unless manually pinned open while idle).
func (cs *capsuleState) SyncRecordingStatus(st api.NativeRecordingStatus, userInitiated bool) {
	if cs == nil {
		return
	}
	active := isCapsuleActiveState(st.State)
	now := time.Now()

	cs.mu.Lock()
	prevActive := cs.wasActive
	cs.wasActive = active
	cs.status = st
	cs.lastPollAt = now
	if cs.wb != nil && cs.wb.client == nil {
		switch strings.ToLower(strings.TrimSpace(st.State)) {
		case "recording", "starting":
			if !cs.offlineActive {
				cs.offlineActive = true
				cs.offlinePaused = false
				cs.offlineStart = now
				cs.offlineAccum = time.Duration(st.ElapsedSeconds) * time.Second
			} else if cs.offlinePaused {
				cs.offlinePaused = false
				cs.offlineStart = now
			}
		case "paused":
			if cs.offlineActive && !cs.offlinePaused && !cs.offlineStart.IsZero() {
				cs.offlineAccum += now.Sub(cs.offlineStart)
			}
			cs.offlineActive = true
			cs.offlinePaused = true
		default:
			cs.offlineActive = false
			cs.offlinePaused = false
			cs.offlineAccum = 0
		}
	}

	shouldShow := false
	shouldHide := false
	if active {
		if userInitiated {
			cs.userDismissed = false
			cs.manualIdleOpen = false
			shouldShow = !cs.visible
		} else if !prevActive && !cs.userDismissed {
			cs.manualIdleOpen = false
			shouldShow = !cs.visible
		}
	} else {
		cs.userDismissed = false
		if prevActive && cs.visible && !cs.manualIdleOpen {
			shouldHide = true
		}
	}
	cs.mu.Unlock()

	if cs.wb != nil {
		cs.wb.SyncRecordingPowerLock(active)
	}

	if shouldShow {
		cs.Show()
		return
	}
	if shouldHide {
		cs.hideInternal(false)
		return
	}
	cs.invalidate()
}

// HandleRecordingEvent ingests real-time audio.native_recording.* events from Workbench SSE/WS
// and keeps both Meetings page and Floating Recording Capsule synchronized with zero poll lag.
func (cs *capsuleState) HandleRecordingEvent(ev api.EventEnvelope) {
	if cs == nil || len(ev.Data) == 0 {
		return
	}
	cs.ensureMeetingsBound()
	if cs.wb != nil && cs.wb.meetingsPage != nil {
		cs.wb.meetingsPage.ApplyRecordingEvent(ev)
		return
	}
	switch ev.Type {
	case "audio.native_recording.state":
		var st api.NativeRecordingStatus
		if err := json.Unmarshal(ev.Data, &st); err == nil {
			cs.SyncRecordingStatus(st, false)
		}
	case "audio.native_recording.level":
		var payload struct {
			RMS            float64 `json:"rms"`
			ElapsedSeconds int     `json:"elapsed_seconds"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err == nil {
			cs.mu.Lock()
			cs.status.RMS = payload.RMS
			if payload.ElapsedSeconds > 0 {
				cs.status.ElapsedSeconds = payload.ElapsedSeconds
			}
			cs.mu.Unlock()
			cs.invalidate()
		}
	case "audio.native_recording.partial":
		var payload struct {
			Text     string `json:"text"`
			StartSec int    `json:"start_sec"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err == nil {
			cs.mu.Lock()
			cs.status.LiveText = payload.Text
			if payload.StartSec > 0 {
				cs.status.LiveStartSec = payload.StartSec
			}
			cs.mu.Unlock()
			cs.invalidate()
		}
	}
}

// Close destroys any native capsule window and unsubscribes listeners on shutdown.
func (cs *capsuleState) Close() {
	if cs == nil {
		return
	}
	cs.mu.Lock()
	prevVis := cs.visible
	cs.visible = false
	cs.inWindowMode = false
	cs.manualIdleOpen = false
	unsub := cs.unsubStore
	cs.unsubStore = nil
	cs.mu.Unlock()
	if prevVis {
		cs.visLocalRev().Notify()
	}
	if unsub != nil {
		unsub()
	}
	if cs.wb != nil {
		cs.wb.SyncRecordingPowerLock(false)
	}
	if cs.platform != nil {
		cs.platform.destroy()
	}
}

func (cs *capsuleState) invalidate() {
	if cs == nil {
		return
	}
	cs.localRev().Notify()
	if cs.platform != nil {
		cs.platform.invalidate()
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
				if st.ElapsedSeconds <= 0 {
					st.ElapsedSeconds = int(cs.offlineAccum.Seconds())
				}
				if st.RMS <= 0 {
					st.RMS = 0.04
				}
			} else {
				st.State = "recording"
				elapsed := cs.offlineAccum
				if !cs.offlineStart.IsZero() && !now.IsZero() && now.After(cs.offlineStart) {
					elapsed += now.Sub(cs.offlineStart)
				}
				if int(elapsed.Seconds()) > st.ElapsedSeconds {
					st.ElapsedSeconds = int(elapsed.Seconds())
				}
				if st.RMS <= 0 {
					phase := float64(now.UnixMilli()%2400) / 2400.0 * 2 * math.Pi
					st.RMS = 0.34 + 0.24*math.Abs(math.Sin(phase))
				}
			}
			if st.Title == "" {
				st.Title = "实时会议录音"
			}
			if st.Mode == "" {
				st.Mode = "dual"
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
		cs.mu.Unlock()
		if err == nil {
			cs.SyncRecordingStatus(rec, false)
		} else {
			cs.invalidate()
		}
	}()
}

func (cs *capsuleState) togglePlayPause() {
	if cs == nil || cs.wb == nil {
		return
	}
	cs.ensureMeetingsBound()
	if cs.wb.meetingsPage != nil {
		rec := cs.wb.meetingsPage.RecordingStatus()
		switch strings.ToLower(strings.TrimSpace(rec.State)) {
		case "recording":
			cs.wb.meetingsPage.PauseRecording()
		case "paused":
			cs.wb.meetingsPage.ResumeRecording()
		case "stopping":
			return
		default:
			cs.wb.meetingsPage.StartRecording()
		}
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
		cs.mu.Unlock()
		if err != nil {
			cs.wb.store.PushToast("录音控制失败："+err.Error(), state.ToastError, 3*time.Second)
			cs.invalidate()
			return
		}
		cs.SyncRecordingStatus(rec, curState != "recording")
	}()
}

func (cs *capsuleState) bookmark() {
	if cs == nil || cs.wb == nil {
		return
	}
	cs.ensureMeetingsBound()
	if cs.wb.meetingsPage != nil {
		cs.wb.meetingsPage.BookmarkRecording()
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
	cs.ensureMeetingsBound()
	if cs.wb.meetingsPage != nil {
		cs.wb.meetingsPage.StopRecording()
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
		cs.hideInternal(false)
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
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		rec, err := cs.wb.client.StopNativeRecording(ctx)
		cs.mu.Lock()
		cs.busy = false
		cs.mu.Unlock()
		if err != nil {
			cs.wb.store.PushToast("停止录音失败："+err.Error(), state.ToastError, 3*time.Second)
			cs.invalidate()
			return
		}
		cs.wb.store.PushToast("录音已结束，正在同步会议纪要", state.ToastSuccess, 3*time.Second)
		cs.SyncRecordingStatus(rec, false)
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
	cs.ensureMeetingsBound()
	if cs.wb != nil && cs.wb.meetingsPage != nil {
		st := cs.wb.meetingsPage.RecordingStatus()
		if isCapsuleActiveState(st.State) {
			cs.SyncRecordingStatus(st, true)
			cs.Show()
			return
		}
	}
	if cs.wb != nil && cs.wb.client == nil {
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

// ViewWindow renders the standalone transparent native Floating Recording Capsule window.
func (cs *capsuleState) ViewWindow() {
	c := ui.Current()
	if cs == nil || c == nil {
		return
	}
	cs.ensureMeetingsBound()
	cs.localRev().BindUIContext(c)
	cs.visLocalRev().BindUIContext(c)
	if cs.wb != nil && cs.wb.store != nil {
		cs.wb.store.BindUIContext(c)
		theme.BindWindowTheme(c, cs.wb.store.DarkSig())
	}
	c.Root().Style(style.Background(style.Transparent))

	ui.Box().Key("capsule-native-stage").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Transparent)).
		Children(func() {
			cs.renderPill(true)
		})
}

// ViewOverlay renders the floating Braun ET66 Recording Capsule anchored at
// bottom-center inside the main workbench window (WASM / headless fallback).
func (cs *capsuleState) ViewOverlay() {
	c := ui.Current()
	if cs == nil || c == nil {
		return
	}
	cs.ensureMeetingsBound()
	cs.localRev().BindUIContext(c)
	cs.visLocalRev().BindUIContext(c)

	visible := ui.NewMemo(func() bool {
		cs.localRev().Track()
		return cs.InWindowVisible()
	})

	ui.Show(visible, func() {
		ui.Overlay(func() {
			ui.Row().Key("capsule-overlay-host").
				Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.Center), style.Align(style.End), style.Padding(0, 0, 22, 0)).
				PassThrough(true).
				Children(func() {
					cs.renderPill(false)
				})
		})
	})
}

func capsuleTrackBadge(rec api.NativeRecordingStatus) (label string, isRemote bool) {
	if comp := strings.TrimSpace(rec.CompanionName); comp != "" {
		return "远程·" + comp, true
	}
	if cid := strings.TrimSpace(rec.CompanionID); cid != "" && cid != "local" {
		return "远程伴侣", true
	}
	mode := strings.ToLower(strings.TrimSpace(rec.EffectiveMode))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(rec.Mode))
	}
	switch mode {
	case "system":
		return "系统声", false
	case "mic":
		return "麦克风", false
	default:
		return "双轨", false
	}
}

type capsuleTickKey struct {
	active bool
	tick   uint64
}

func (cs *capsuleState) renderPill(nativeWindow bool) {
	c := ui.Current()
	if c == nil {
		return
	}
	rev := cs.localRev()
	var darkSig *ui.Signal[bool]
	if cs.wb != nil && cs.wb.store != nil {
		darkSig = cs.wb.store.DarkSig()
	}
	vibrant := c.Vibrancy()
	tickSig := ui.NewSignal(uint64(0))

	// Periodic 1-second timer & background status poll while recording is active.
	ui.Watch(func() capsuleTickKey {
		rev.Track()
		t := tickSig.Get()
		now := c.Now()
		if now.IsZero() {
			now = time.Now()
		}
		rec, _, _ := cs.snapshot(now)
		return capsuleTickKey{active: isCapsuleActiveState(rec.State), tick: t}
	}, func(k, _ capsuleTickKey) {
		if !k.active {
			return
		}
		cs.pollOnceAsync(false)
		cancel := c.After(time.Second, func() {
			tickSig.Update(func(n uint64) uint64 { return n + 1 })
		})
		ui.OnCleanup(cancel)
	})

	pill := ui.Row().Key("recording-capsule-pill").
		Style(
			style.Width(capsulePillWidth),
			style.Height(capsulePillHeight),
			style.Padding(0, 12, 0, 14),
			style.Gap(9),
			style.Align(style.Center),
			style.Radius(29),
			style.BorderWidth(1),
			style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 20, Spread: -4, Color: style.RGBA(0, 0, 0, 0.36)}),
			style.Dynamic(func() style.Attr {
				dark := false
				if darkSig != nil {
					dark = darkSig.Get()
				}
				vib := vibrant.Get()
				pillBg := style.RGBA(20, 22, 27, 0.94)
				borderCol := style.RGBA(255, 255, 255, 0.16)
				if !dark && !vib {
					pillBg = style.RGBA(24, 27, 33, 0.95)
					borderCol = style.RGBA(255, 255, 255, 0.18)
				} else if vib {
					pillBg = style.RGBA(18, 20, 25, 0.72)
					borderCol = style.RGBA(255, 255, 255, 0.22)
				}
				return style.Of(style.Background(pillBg), style.BorderColor(borderCol))
			}),
		).
		Role(ui.RoleRegion).
		Label("星序录音悬浮胶囊")

	var ledEl, waveEl ui.Element

	pill.Children(func() {
		// Left drag area: pulsing LED + status/track/timer/live-text + crisp 12-bar RMS equalizer
		dragZone := ui.Row().Key("capsule-drag-zone").
			Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).
			Tooltip("拖动调整位置，双击回到实时会议工作台")
		if nativeWindow {
			dragZone.DragWindow().OnWindowDoubleClick(func() {
				cs.openMeetings()
			})
		} else {
			dragZone.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Clicks == 2 {
					cs.openMeetings()
				}
			})
		}
		dragZone.Children(func() {
			// Pulsing Recording LED (reads snapshot directly in Draw; repainted by Effect on state change)
			ui.Box().Key("capsule-led").
				Ref(&ledEl).
				Style(style.Width(14), style.Height(14), style.NoShrink(true)).
				Draw(func(painter *ui.Painter, r ui.Rect) {
					now := painter.Now()
					if now.IsZero() {
						now = time.Now()
					}
					rec, _, _ := cs.snapshot(now)
					st := strings.ToLower(strings.TrimSpace(rec.State))
					isRecording := st == "recording" || st == "starting"
					isPaused := st == "paused"
					isStopping := st == "stopping"
					dark := false
					if darkSig != nil {
						dark = darkSig.Peek()
					}
					pal := theme.For(dark)
					ledCol := style.Hex("#6E727C")
					if isRecording {
						ledCol = style.Hex("#EF4444")
					} else if isPaused || isStopping {
						ledCol = pal.Amber
					}
					cx := r.X + r.W/2
					cy := r.Y + r.H/2
					if isRecording {
						t := float64(now.UnixMilli()%1200) / 1200.0
						haloR := float32(3.8 + t*3.2)
						alpha := float32((1.0 - t) * 0.48)
						painter.Fill(
							ui.Rect{X: cx - haloR, Y: cy - haloR, W: haloR * 2, H: haloR * 2},
							style.RGBA(239, 68, 68, alpha),
							haloR,
						)
						painter.AnimationFrameRate(24)
					}
					dotR := float32(4.0)
					painter.Fill(
						ui.Rect{X: cx - dotR, Y: cy - dotR, W: dotR * 2, H: dotR * 2},
						ledCol,
						dotR,
					)
				})

			// Compact 2-line Braun telemetry stack:
			// Line 1: REC/PAUSED badge + dual-track / remote companion source pill
			// Line 2: Monospace elapsed clock + truncated live text preview
			ui.Column().Key("capsule-telemetry").
				Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).
				Children(func() {
					ui.Dynamic(func() {
						rev.Track()
						_ = tickSig.Get()
						dark := false
						if darkSig != nil {
							dark = darkSig.Get()
						}
						pal := theme.For(dark)
						now := c.Now()
						if now.IsZero() {
							now = time.Now()
						}
						rec, _, _ := cs.snapshot(now)
						stateStr := strings.ToLower(strings.TrimSpace(rec.State))
						isRecording := stateStr == "recording" || stateStr == "starting"
						isPaused := stateStr == "paused"
						isStopping := stateStr == "stopping"
						trackLabel, isRemote := capsuleTrackBadge(rec)

						ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center)).Children(func() {
							badge := "待机"
							badgeCol := style.Hex("#9EA6B6")
							if isRecording {
								badge = "REC"
								badgeCol = style.Hex("#F87171")
							} else if isPaused {
								badge = "PAUSED"
								badgeCol = pal.Amber
							} else if isStopping {
								badge = "整理中"
								badgeCol = pal.Amber
							}
							ui.Text(badge).
								Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(700), style.TextColor(badgeCol), style.SingleLine(true), style.NoShrink(true))

							srcBg := style.RGBA(255, 255, 255, 0.10)
							srcFg := style.Hex("#D1D5DB")
							if isRemote {
								srcBg = style.RGBA(16, 185, 129, 0.22)
								srcFg = style.Hex("#6EE7B7")
							} else if isRecording {
								srcBg = style.RGBA(249, 115, 22, 0.20)
								srcFg = style.Hex("#FDBA74")
							}
							ui.Row().Key("capsule-track-pill").
								Style(style.Height(16), style.Padding(0, 5), style.Gap(3), style.Align(style.Center), style.Radius(8), style.Background(srcBg), style.MinWidth(0), style.Shrink(1)).
								Children(func() {
									if isRemote {
										if ic := theme.Icon("wifi"); ic != nil {
											ui.Icon(ic).Style(style.FontSize(9), style.TextColor(srcFg), style.NoShrink(true))
										}
									}
									ui.Text(trackLabel).
										Style(style.FontSize(9.5), style.FontWeight(600), style.TextColor(srcFg), style.SingleLine(true), style.Ellipsis("…"))
								})
						})

						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(formatCapsuleClock(rec.ElapsedSeconds)).
								Style(style.Font("monospace"), style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#F3F4F6")), style.SingleLine(true), style.NoShrink(true))

							subText := strings.TrimSpace(rec.LiveText)
							if subText == "" {
								switch {
								case isStopping:
									subText = "正在整理纪要…"
								case isPaused:
									subText = "录音已暂停"
								case isRecording:
									subText = "实时转写中…"
								default:
									subText = "点击开始录音"
								}
							}
							ui.Text(subText).
								Style(style.FontSize(11), style.TextColor(style.Hex("#B6BCC8")), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
						})
					})
				})

			// Live RMS waveform bar (12 crisp Braun equalizer bars, fixed clean width so nothing clips)
			ui.Box().Key("capsule-waveform").
				Ref(&waveEl).
				Style(style.Width(76), style.Height(26), style.NoShrink(true), style.Radius(6), style.Background(style.RGBA(255, 255, 255, 0.06))).
				Draw(func(painter *ui.Painter, r ui.Rect) {
					now := painter.Now()
					if now.IsZero() {
						now = time.Now()
					}
					rec, _, _ := cs.snapshot(now)
					st := strings.ToLower(strings.TrimSpace(rec.State))
					isRecording := st == "recording" || st == "starting"
					isPaused := st == "paused"
					rms := float32(rec.RMS)
					if rms < 0 {
						rms = 0
					} else if rms > 1 {
						rms = 1
					}
					drawCapsuleWaveform(painter, r, rms, isRecording, isPaused)
				})
		})

		// Control cluster: Pause/Resume(Start), Bookmark, Stop, Open Meetings, Hide (—)
		ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Dynamic(func() {
				rev.Track()
				dark := false
				if darkSig != nil {
					dark = darkSig.Get()
				}
				pal := theme.For(dark)
				now := c.Now()
				if now.IsZero() {
					now = time.Now()
				}
				rec, busy, _ := cs.snapshot(now)
				stateStr := strings.ToLower(strings.TrimSpace(rec.State))
				isRecording := stateStr == "recording" || stateStr == "starting"
				isPaused := stateStr == "paused"
				isStopping := stateStr == "stopping"
				isActive := isRecording || isPaused || isStopping

				// Pause / Resume / Start
				playTip := "开始录音"
				playIcon := "mic"
				playAccent := pal.Orange
				if isRecording {
					playTip = "暂停录音"
					playIcon = "clock"
					playAccent = style.Hex("#F59E0B")
				} else if isPaused {
					playTip = "继续录音"
					playIcon = "mic"
					playAccent = pal.Emerald
				}
				playDisabled := busy || isStopping
				capsuleIconButton("capsule-play-pause", playIcon, playTip, playAccent, false, playDisabled).OnClick(func() {
					if !playDisabled {
						cs.togglePlayPause()
					}
				})

				// Bookmark
				bmDisabled := !isActive || busy || isStopping
				capsuleIconButton("capsule-bookmark", "pin", "标记重点", style.Hex("#E5E7EB"), false, bmDisabled).OnClick(func() {
					if !bmDisabled {
						cs.bookmark()
					}
				})

				// Stop
				stopDisabled := !isActive || busy || isStopping
				capsuleIconButton("capsule-stop", "stop", "停止录音", style.Hex("#EF4444"), isActive, stopDisabled).OnClick(func() {
					if !stopDisabled {
						cs.stopRecording()
					}
				})
			})

			// Open Meetings (stable)
			capsuleIconButton("capsule-open-meetings", "maximize", "打开会议工作台", style.Hex("#E5E7EB"), false, false).OnClick(func() {
				cs.openMeetings()
			})

			// Hide (—) without stopping recording (stable)
			ui.ButtonBase().Key("capsule-hide").
				Style(
					style.Width(28),
					style.Height(28),
					style.Radius(14),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Background(style.RGBA(255, 255, 255, 0.08)),
					style.Hover(style.Background(style.RGBA(255, 255, 255, 0.18))),
					style.Cursor(style.CursorPointer),
				).
				Label("隐藏录音胶囊").
				Tooltip("隐藏悬浮胶囊（不中断录音）").
				OnClick(func() {
					cs.Hide()
				}).
				Children(func() {
					ui.Text("—").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#D1D5DB")), style.SingleLine(true))
				})
		})
	})

	ui.Effect(func() {
		rev.Track()
		_ = tickSig.Get()
		if darkSig != nil {
			_ = darkSig.Get()
		}
		if ledEl.Valid() {
			ledEl.Repaint()
		}
		if waveEl.Valid() {
			waveEl.Repaint()
		}
	})
}

func capsuleIconButton(key, iconName, tip string, fg style.Color, tinted, disabled bool) ui.Element {
	bg := style.RGBA(255, 255, 255, 0.09)
	hoverBg := style.RGBA(255, 255, 255, 0.20)
	if tinted {
		bg = style.RGBA(239, 68, 68, 0.22)
		hoverBg = style.RGBA(239, 68, 68, 0.36)
	}
	if disabled {
		bg = style.RGBA(255, 255, 255, 0.04)
		fg = style.RGBA(255, 255, 255, 0.28)
	}
	attrs := []style.Attr{
		style.Width(28),
		style.Height(28),
		style.Radius(14),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(bg),
	}
	if !disabled {
		attrs = append(attrs, style.Cursor(style.CursorPointer), style.Hover(style.Background(hoverBg)))
	}
	btn := ui.ButtonBase().Key(key).
		Style(attrs...).
		Label(tip).
		Tooltip(tip).
		Disabled(disabled)
	btn.Children(func() {
		if ic := theme.Icon(iconName); ic != nil {
			ui.Icon(ic).Style(style.FontSize(13.5), style.TextColor(fg))
		}
	})
	return btn
}

func drawCapsuleWaveform(painter *ui.Painter, r ui.Rect, rms float32, recording, paused bool) {
	if r.W <= 8 || r.H <= 6 {
		return
	}
	const bars = 12
	padX := float32(5)
	gap := float32(2.5)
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
			if base < 0.20 {
				base = 0.20
			}
			wave := 0.55 + 0.45*float32(math.Abs(math.Sin(nowSec*4.8+float64(i)*0.62)))
			amp = base * wave
		} else if paused {
			amp = 0.18
		} else {
			amp = 0.10
		}
		h := amp * maxH
		if h < 3 {
			h = 3
		}
		y := r.Y + (r.H-h)/2
		col := style.RGBA(255, 255, 255, 0.20)
		if recording {
			if amp > 0.78 {
				col = style.Hex("#F97316")
			} else {
				col = style.Hex("#34D399")
			}
		} else if paused {
			col = style.Hex("#F59E0B")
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
