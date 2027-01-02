//go:build !js

package shell

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/state"
)

// Testable MyGo Power lock hooks for meeting recording anti-sleep / anti-EcoQoS verification.
var (
	powerKeepAwakeFn = func(reason string, display bool) func() {
		if !mygo.App.IsReady() {
			return func() {}
		}
		return mygo.Power.KeepAwake(reason, display)
	}
	powerKeepRunningFn = func(reason string) func() {
		if !mygo.App.IsReady() {
			return func() {}
		}
		return mygo.Power.KeepRunning(reason)
	}
)

type desktopNativeHooks struct {
	mu sync.Mutex

	installed     bool
	unsubNetwork  func()
	unsubResume   func()
	unsubUnlock   func()
	unsubDisplays func()

	hasPrevNet    bool
	prevOnline    bool
	prevMetered   bool
	lastReprobeAt time.Time

	recordingHeld    bool
	releaseAwakeFn   func()
	releaseRunningFn func()
}

func (w *Workbench) setupDesktopNativeHooks() {
	if w == nil || !mygo.App.IsReady() {
		return
	}
	w.nativeHooks.mu.Lock()
	if w.nativeHooks.installed {
		w.nativeHooks.mu.Unlock()
		return
	}
	w.nativeHooks.installed = true
	initNet := mygo.Network.Status()
	w.nativeHooks.hasPrevNet = true
	w.nativeHooks.prevOnline = initNet.Online
	w.nativeHooks.prevMetered = initNet.Metered
	w.nativeHooks.mu.Unlock()

	unsubNet := mygo.Network.OnChanged(func(st mygo.NetworkStatus) {
		w.handleNetworkStatusChanged(st)
	})
	unsubResume := mygo.Power.OnResume(func() {
		w.handlePowerOrNetworkReconnect("os_resume")
	})
	unsubUnlock := mygo.Power.OnUnlockScreen(func() {
		w.handlePowerOrNetworkReconnect("os_unlock")
	})
	unsubDisplays := mygo.Screen.OnDisplaysChanged(func() {
		w.handleDisplaysChanged()
	})

	w.nativeHooks.mu.Lock()
	if !w.nativeHooks.installed {
		w.nativeHooks.mu.Unlock()
		unsubNet()
		unsubResume()
		unsubUnlock()
		unsubDisplays()
		return
	}
	w.nativeHooks.unsubNetwork = unsubNet
	w.nativeHooks.unsubResume = unsubResume
	w.nativeHooks.unsubUnlock = unsubUnlock
	w.nativeHooks.unsubDisplays = unsubDisplays
	w.nativeHooks.mu.Unlock()
}

func (w *Workbench) closeDesktopNativeHooks() {
	if w == nil {
		return
	}
	w.nativeHooks.mu.Lock()
	w.nativeHooks.installed = false
	uNet := w.nativeHooks.unsubNetwork
	uRes := w.nativeHooks.unsubResume
	uUnl := w.nativeHooks.unsubUnlock
	uDis := w.nativeHooks.unsubDisplays
	w.nativeHooks.unsubNetwork = nil
	w.nativeHooks.unsubResume = nil
	w.nativeHooks.unsubUnlock = nil
	w.nativeHooks.unsubDisplays = nil
	relAwake := w.nativeHooks.releaseAwakeFn
	relRun := w.nativeHooks.releaseRunningFn
	w.nativeHooks.releaseAwakeFn = nil
	w.nativeHooks.releaseRunningFn = nil
	w.nativeHooks.recordingHeld = false
	w.nativeHooks.mu.Unlock()

	if uNet != nil {
		uNet()
	}
	if uRes != nil {
		uRes()
	}
	if uUnl != nil {
		uUnl()
	}
	if uDis != nil {
		uDis()
	}
	if relAwake != nil {
		relAwake()
	}
	if relRun != nil {
		relRun()
	}
}

// SyncRecordingPowerLock acquires mygo.Power.KeepAwake & KeepRunning while a meeting
// recording is active, and automatically releases both locks as soon as recording ends.
func (w *Workbench) SyncRecordingPowerLock(active bool) {
	if w == nil {
		return
	}
	w.nativeHooks.mu.Lock()
	if active {
		if w.nativeHooks.recordingHeld {
			w.nativeHooks.mu.Unlock()
			return
		}
		w.nativeHooks.recordingHeld = true
		w.nativeHooks.mu.Unlock()

		relAwake := powerKeepAwakeFn("Astrorder meeting recording", false)
		relRun := powerKeepRunningFn("Astrorder meeting recording")

		w.nativeHooks.mu.Lock()
		if !w.nativeHooks.recordingHeld {
			// Recording stopped while acquiring locks — release immediately.
			w.nativeHooks.mu.Unlock()
			if relAwake != nil {
				relAwake()
			}
			if relRun != nil {
				relRun()
			}
			return
		}
		w.nativeHooks.releaseAwakeFn = relAwake
		w.nativeHooks.releaseRunningFn = relRun
		w.nativeHooks.mu.Unlock()
		return
	}

	if !w.nativeHooks.recordingHeld && w.nativeHooks.releaseAwakeFn == nil && w.nativeHooks.releaseRunningFn == nil {
		w.nativeHooks.mu.Unlock()
		return
	}
	w.nativeHooks.recordingHeld = false
	relAwake := w.nativeHooks.releaseAwakeFn
	relRun := w.nativeHooks.releaseRunningFn
	w.nativeHooks.releaseAwakeFn = nil
	w.nativeHooks.releaseRunningFn = nil
	w.nativeHooks.mu.Unlock()

	if relAwake != nil {
		relAwake()
	}
	if relRun != nil {
		relRun()
	}
}

func (w *Workbench) handleNetworkStatusChanged(st mygo.NetworkStatus) {
	if w == nil {
		return
	}
	w.nativeHooks.mu.Lock()
	hadPrev := w.nativeHooks.hasPrevNet
	prevOnline := w.nativeHooks.prevOnline
	prevMetered := w.nativeHooks.prevMetered
	w.nativeHooks.hasPrevNet = true
	w.nativeHooks.prevOnline = st.Online
	w.nativeHooks.prevMetered = st.Metered
	w.nativeHooks.mu.Unlock()

	if !st.Online {
		return
	}
	// Trigger re-probe & event stream recovery when returning online or switching network path (e.g. Wi-Fi <-> hotspot).
	if !hadPrev || !prevOnline || prevMetered != st.Metered {
		w.handlePowerOrNetworkReconnect("network_changed")
	}
}

func (w *Workbench) handlePowerOrNetworkReconnect(reason string) {
	if w == nil || w.client == nil {
		return
	}
	now := time.Now()
	w.nativeHooks.mu.Lock()
	if !w.nativeHooks.lastReprobeAt.IsZero() && now.Sub(w.nativeHooks.lastReprobeAt) < 1500*time.Millisecond {
		w.nativeHooks.mu.Unlock()
		return
	}
	w.nativeHooks.lastReprobeAt = now
	w.nativeHooks.mu.Unlock()

	log.Printf("astrorder-mygo: triggering desktop reconnect/resync (%s)", reason)
	w.RefreshTrayStatus()

	var connected bool
	if w.store != nil {
		w.store.Read(func(st *state.State) {
			connected = st.Connected
		})
	}
	w.mu.Lock()
	hasLifecycle := w.cancel != nil
	w.mu.Unlock()

	if !connected || !hasLifecycle {
		w.Start(context.Background())
		return
	}
	w.triggerResync(context.Background())
}

func (w *Workbench) handleDisplaysChanged() {
	if w == nil {
		return
	}
	if w.hud != nil && w.hud.platform != nil {
		w.hud.platform.reclamp()
	}
	if w.capsule != nil && w.capsule.platform != nil {
		w.capsule.platform.reclamp()
	}
}
