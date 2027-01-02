//go:build !js

package shell

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
)

type stubTokenKernelCtrl struct {
	token string
}

func (s stubTokenKernelCtrl) Status(context.Context) (map[string]any, error) { return nil, nil }
func (s stubTokenKernelCtrl) Run(context.Context, string, string, bool) (map[string]any, error) {
	return nil, nil
}
func (s stubTokenKernelCtrl) Login(context.Context) (string, error) { return s.token, nil }

func TestWave3MT04GlobalHotkeyDisablesWindowRecordDuplicate(t *testing.T) {
	ui.TakeTurn(t)

	origReady := trayAppReadyFn
	origReg := trayGlobalShortcutRegisterFn
	origUnreg := trayGlobalShortcutUnregisterFn
	t.Cleanup(func() {
		trayAppReadyFn = origReady
		trayGlobalShortcutRegisterFn = origReg
		trayGlobalShortcutUnregisterFn = origUnreg
	})

	trayAppReadyFn = func() bool { return true }
	registered := make(map[string]func())
	var failRecord atomic.Bool
	trayGlobalShortcutRegisterFn = func(acc string, fn func()) error {
		if failRecord.Load() && acc == "Ctrl+Alt+R" {
			return errors.New("hotkey already taken")
		}
		registered[acc] = fn
		return nil
	}
	trayGlobalShortcutUnregisterFn = func(acc string) {
		delete(registered, acc)
	}

	st := state.NewStore()
	wb := NewWorkbench(st, nil, perf.NewCollector(16))
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Register OS global hotkeys (including Ctrl+Alt+R -> startMeetingRecording).
	wb.SetupDesktop(DesktopOptions{EnableTray: false, EnableHotkeys: true})
	if !wb.tray.IsActionGloballyRegistered("startMeetingRecording") {
		t.Fatalf("expected startMeetingRecording globally registered")
	}
	if !wb.tray.IsActionGloballyRegistered("quickHud") {
		t.Fatalf("expected quickHud globally registered")
	}
	tt.Frame()

	// Pressing Ctrl+Alt+R inside the focused window must NOT also fire the window-level handler (MT-04)!
	if wb.CapsuleVisible() {
		t.Fatalf("expected capsule initially hidden")
	}
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyR)
	tt.Frame()
	if wb.CapsuleVisible() {
		t.Fatalf("MT-04 violation: window-level Ctrl+Alt+R fired while OS GlobalShortcut was already active")
	}

	// Firing the OS global hotkey triggers quick record & shows the capsule exactly once.
	globalRecFn := registered["Ctrl+Alt+R"]
	if globalRecFn == nil {
		t.Fatalf("expected OS global hotkey callback for Ctrl+Alt+R")
	}
	globalRecFn()
	tt.Frame()
	if !wb.CapsuleVisible() {
		t.Fatalf("expected OS global hotkey Ctrl+Alt+R to open recording capsule")
	}

	// 2. When OS global registration fails (conflict), window-level fallback re-enables cleanly.
	wb.HideRecordingCapsule()
	failRecord.Store(true)
	wb.ApplyShortcutBindings(map[string]string{
		"startMeetingRecording": "Ctrl+Alt+R",
	}, false)
	if wb.tray.IsActionGloballyRegistered("startMeetingRecording") {
		t.Fatalf("expected startMeetingRecording not globally registered on conflict")
	}
	tt.Frame()
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyR)
	tt.Frame()
	if !wb.CapsuleVisible() {
		t.Fatalf("expected window-level Ctrl+Alt+R fallback to work when OS global hotkey is unavailable")
	}

	// 3. Hot-reloading custom global hotkey unregisters old accelerator and registers new one.
	failRecord.Store(false)
	wb.ApplyShortcutBindings(map[string]string{
		"startMeetingRecording": "Ctrl+Alt+M",
	}, false)
	if _, oldStill := registered["Ctrl+Alt+R"]; oldStill {
		t.Fatalf("expected old global hotkey Ctrl+Alt+R unregistered on reload")
	}
	if _, newReg := registered["Ctrl+Alt+M"]; !newReg {
		t.Fatalf("expected new global hotkey Ctrl+Alt+M registered on reload")
	}

	assertCleanShellReactivity(t, tt)
}

func TestWave3RecordingPowerLockAndConcealedClipboard(t *testing.T) {
	origAwake := powerKeepAwakeFn
	origRun := powerKeepRunningFn
	origClip := trayClipboardWriteConcealedFn
	t.Cleanup(func() {
		powerKeepAwakeFn = origAwake
		powerKeepRunningFn = origRun
		trayClipboardWriteConcealedFn = origClip
	})

	var (
		awakeAcquire   atomic.Int32
		awakeRelease   atomic.Int32
		runningAcquire atomic.Int32
		runningRelease atomic.Int32
		copiedToken    string
	)
	powerKeepAwakeFn = func(_ string, _ bool) func() {
		awakeAcquire.Add(1)
		return func() { awakeRelease.Add(1) }
	}
	powerKeepRunningFn = func(_ string) func() {
		runningAcquire.Add(1)
		return func() { runningRelease.Add(1) }
	}
	trayClipboardWriteConcealedFn = func(text string) error {
		copiedToken = text
		return nil
	}

	st := state.NewStore()
	wb := NewWorkbench(st, nil, perf.NewCollector(16))

	// Recording active -> acquires both KeepAwake & KeepRunning once (idempotent on repeated true).
	wb.SyncRecordingPowerLock(true)
	wb.SyncRecordingPowerLock(true)
	if awakeAcquire.Load() != 1 || runningAcquire.Load() != 1 {
		t.Fatalf("expected single power lock acquisition, got awake=%d running=%d", awakeAcquire.Load(), runningAcquire.Load())
	}

	// Recording stopped -> releases both locks cleanly.
	wb.SyncRecordingPowerLock(false)
	wb.SyncRecordingPowerLock(false)
	if awakeRelease.Load() != 1 || runningRelease.Load() != 1 {
		t.Fatalf("expected single power lock release, got awake=%d running=%d", awakeRelease.Load(), runningRelease.Load())
	}

	// Re-acquire and verify Workbench.Stop() guarantees release on shutdown.
	wb.SyncRecordingPowerLock(true)
	wb.Stop()
	if awakeRelease.Load() != 2 || runningRelease.Load() != 2 {
		t.Fatalf("expected Workbench.Stop to release active recording power locks, got awake=%d running=%d", awakeRelease.Load(), runningRelease.Load())
	}

	// Concealed clipboard write used when copying access token from tray.
	wb.tray.copyAccessToken(stubTokenKernelCtrl{token: "secret-access-token-xyz"})
	if copiedToken != "secret-access-token-xyz" {
		t.Fatalf("expected concealed clipboard hook called with token, got %q", copiedToken)
	}

	// Network status transition offline -> online triggers reconnect path safely without panic.
	wb.handleNetworkStatusChanged(mygo.NetworkStatus{Online: false, Metered: false})
	wb.handleNetworkStatusChanged(mygo.NetworkStatus{Online: true, Metered: true})
}
