//go:build !js

package shell

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
)

type fakeKernelController struct {
	mu           sync.Mutex
	status       map[string]any
	updateCheck  map[string]any
	updateResult map[string]any
	updateErr    error
	runs         []string
	confirmFlags []bool
}

func (f *fakeKernelController) Status(_ context.Context) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, nil
}

func (f *fakeKernelController) Run(_ context.Context, target, action string, confirmActive bool) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, target+":"+action)
	f.confirmFlags = append(f.confirmFlags, confirmActive)
	if target == "daemon" && action == "update-check" {
		return f.updateCheck, nil
	}
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	return f.updateResult, nil
}

func (f *fakeKernelController) Login(_ context.Context) (string, error) {
	return "tok", nil
}

func TestDaemonStopNeedsConfirmationHandlesStoppedAndActiveStates(t *testing.T) {
	if needed, _ := daemonStopNeedsConfirmation(map[string]any{
		"ok":    true,
		"state": "stopped",
	}); needed {
		t.Fatal("already-stopped daemon must NOT require active-session confirmation")
	}
	if needed, _ := daemonStopNeedsConfirmation(map[string]any{
		"ok":              true,
		"state":           "running",
		"active_sessions": map[string]any{},
	}); needed {
		t.Fatal("running daemon with 0 active sessions must NOT require confirmation")
	}
	if needed, detail := daemonStopNeedsConfirmation(map[string]any{
		"ok":              true,
		"state":           "running",
		"active_sessions": map[string]any{"s1": "running"},
	}); !needed || !strings.Contains(detail, "1 个") {
		t.Fatalf("expected active-session confirmation, got needed=%v detail=%q", needed, detail)
	}
	if needed, _ := daemonStopNeedsConfirmation(map[string]any{
		"ok":    false,
		"state": "unknown",
	}); !needed {
		t.Fatal("unknown daemon state must require confirmation")
	}
}

func TestTrayDaemonUpdateFlowWhenStoppedSkipsConfirmAndRunsUpdate(t *testing.T) {
	origReady := trayAppReadyFn
	origActivate := trayAppActivateFn
	origDialog := trayDialogMessageFn
	t.Cleanup(func() {
		trayAppReadyFn = origReady
		trayAppActivateFn = origActivate
		trayDialogMessageFn = origDialog
	})
	trayAppReadyFn = func() bool { return true }
	trayAppActivateFn = func() {}

	var dialogMu sync.Mutex
	var dialogs []mygo.MessageOptions
	trayDialogMessageFn = func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
		dialogMu.Lock()
		dialogs = append(dialogs, opts)
		dialogMu.Unlock()
		return mygo.MessageResult{Button: 0}, nil
	}

	st := state.NewStore()
	wb := NewWorkbench(st, nil, perf.NewCollector(16))
	defer wb.Stop()

	ctrl := &fakeKernelController{
		status: map[string]any{
			"daemon": map[string]any{"ok": true, "state": "stopped"},
		},
		updateCheck:  map[string]any{"ok": true, "update_available": true, "message": "发现小内核更新"},
		updateResult: map[string]any{"ok": true, "updated": true, "message": "小内核更新完成"},
	}
	refreshed := make(chan struct{}, 2)
	wb.tray.runKernelAction(ctrl, "daemon", "update", func() {
		refreshed <- struct{}{}
	})

	select {
	case <-refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for daemon update to finish")
	}

	ctrl.mu.Lock()
	runs := append([]string(nil), ctrl.runs...)
	ctrl.mu.Unlock()
	if len(runs) != 2 || runs[0] != "daemon:update-check" || runs[1] != "daemon:update" {
		t.Fatalf("expected [daemon:update-check daemon:update], got %v", runs)
	}

	dialogMu.Lock()
	defer dialogMu.Unlock()
	if len(dialogs) != 1 || dialogs[0].Type != mygo.MessageInfo || dialogs[0].Message != "小内核更新完成" {
		t.Fatalf("expected single completion info dialog (no confirm dialog for stopped daemon), got %+v", dialogs)
	}
}

func TestTrayDaemonUpdateFlowWhenActiveConfirmsButtonZeroAndRunsUpdate(t *testing.T) {
	origReady := trayAppReadyFn
	origActivate := trayAppActivateFn
	origDialog := trayDialogMessageFn
	t.Cleanup(func() {
		trayAppReadyFn = origReady
		trayAppActivateFn = origActivate
		trayDialogMessageFn = origDialog
	})
	trayAppReadyFn = func() bool { return true }
	trayAppActivateFn = func() {}

	var dialogMu sync.Mutex
	var confirmOpts mygo.MessageOptions
	confirmBtn := 0 // Button 0 = "确认继续" (matches both TaskDialogIndirect and legacy MessageBoxW IDOK)
	trayDialogMessageFn = func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
		dialogMu.Lock()
		if opts.Type == mygo.MessageQuestion {
			confirmOpts = opts
		}
		btn := confirmBtn
		dialogMu.Unlock()
		return mygo.MessageResult{Button: btn}, nil
	}

	st := state.NewStore()
	wb := NewWorkbench(st, nil, perf.NewCollector(16))
	defer wb.Stop()

	ctrl := &fakeKernelController{
		status: map[string]any{
			"daemon": map[string]any{
				"ok":              true,
				"state":           "running",
				"active_sessions": map[string]any{"s-active": "running"},
			},
		},
		updateCheck:  map[string]any{"ok": true, "update_available": true},
		updateResult: map[string]any{"ok": true, "updated": true, "message": "小内核更新完成"},
	}

	refreshed := make(chan struct{}, 2)
	wb.tray.runKernelAction(ctrl, "daemon", "update", func() {
		refreshed <- struct{}{}
	})
	select {
	case <-refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for confirmed daemon update")
	}

	dialogMu.Lock()
	if len(confirmOpts.Buttons) != 2 || confirmOpts.Buttons[0] != "确认继续" || confirmOpts.Buttons[1] != "取消" || confirmOpts.DefaultButton != 1 || confirmOpts.CancelButton != 1 {
		dialogMu.Unlock()
		t.Fatalf("unexpected confirm dialog button layout: %+v", confirmOpts)
	}
	dialogMu.Unlock()

	ctrl.mu.Lock()
	if len(ctrl.runs) != 2 || ctrl.runs[1] != "daemon:update" || !ctrl.confirmFlags[1] {
		ctrl.mu.Unlock()
		t.Fatalf("expected confirmed daemon:update run, got runs=%v confirms=%v", ctrl.runs, ctrl.confirmFlags)
	}
	ctrl.mu.Unlock()

	// Now verify Button 1 ("取消") cleanly cancels without running daemon:update.
	dialogMu.Lock()
	confirmBtn = 1
	dialogMu.Unlock()
	ctrl.mu.Lock()
	ctrl.runs = nil
	ctrl.confirmFlags = nil
	ctrl.mu.Unlock()

	wb.tray.runKernelAction(ctrl, "daemon", "update", func() {
		refreshed <- struct{}{}
	})
	select {
	case <-refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cancelled daemon update")
	}
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if len(ctrl.runs) != 1 || ctrl.runs[0] != "daemon:update-check" {
		t.Fatalf("cancelled update must not invoke daemon:update; got %v", ctrl.runs)
	}
}
