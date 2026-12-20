package concierge

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakeDesktopInvoker struct {
	mu          sync.Mutex
	calls       []string
	lastPayload map[string]any
	topApp      string
	aborted     bool
	cleared     bool
}

func (f *fakeDesktopInvoker) InvokeCapability(_ context.Context, capID string, payload map[string]any) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if capID == "windows" {
		return map[string]any{
			"windows": []any{map[string]any{"app_name": f.topApp}},
		}, nil
	}
	f.calls = append(f.calls, capID)
	f.lastPayload = payload
	return map[string]any{"ok": true}, nil
}
func (f *fakeDesktopInvoker) TriggerAbort(_ string)    { f.mu.Lock(); f.aborted = true; f.mu.Unlock() }
func (f *fakeDesktopInvoker) ClearGuide(context.Context) { f.mu.Lock(); f.cleared = true; f.mu.Unlock() }

func TestInstantDesktopCommandsZeroModelAndBrowserGuard(t *testing.T) {
	now := time.Date(2026, 12, 18, 16, 30, 0, 0, time.UTC)
	drv := &fakeDesktopInvoker{topApp: "Notepad.exe"}
	svc := NewService(Options{
		Now: func() time.Time { return now },
	})
	svc.SetDesktopInvoker(drv)

	// 1. Scroll down + "再来一点" repeats half within 15s.
	_, act, handled := svc.tryInstantDesktopCommand(context.Background(), "向下滚")
	if !handled || act.Reason != "instant_scroll" {
		t.Fatalf("expected instant scroll handled, got handled=%v act=%+v", handled, act)
	}
	if drv.lastPayload["direction"] != "down" || drv.lastPayload["wheel_times"] != 4 {
		t.Fatalf("unexpected scroll payload: %+v", drv.lastPayload)
	}

	now = now.Add(5 * time.Second)
	_, act2, handled2 := svc.tryInstantDesktopCommand(context.Background(), "再来一点")
	if !handled2 || act2.Reason != "instant_scroll" || drv.lastPayload["wheel_times"] != 2 {
		t.Fatalf("expected half repeat scroll (wheels=2), got handled=%v payload=%+v", handled2, drv.lastPayload)
	}

	// 2. Browser-only shortcut ("刷新页面") MUST NOT fire when top app is Notepad!
	if _, _, h := svc.tryInstantDesktopCommand(context.Background(), "刷新页面"); h {
		t.Fatal("browser-only reload should fall back to model in Notepad")
	}

	// Switch top app to Chrome -> now "刷新页面" runs instantly in 0ms!
	drv.topApp = "Google Chrome"
	if _, act3, h := svc.tryInstantDesktopCommand(context.Background(), "刷新页面"); !h || act3.Reason != "instant_shortcut" {
		t.Fatalf("expected browser reload instant shortcut in Chrome, got handled=%v act=%+v", h, act3)
	}

	// 3. Multi-step task sentence ("打开微信然后发给张三") MUST NOT match instant open!
	if _, _, h := svc.tryInstantDesktopCommand(context.Background(), "打开微信然后发给张三"); h {
		t.Fatal("multi-step task sentence must fall through to model")
	}
	// Single app ("打开画图") matches cleanly and maps alias -> Paint!
	if _, act4, h := svc.tryInstantDesktopCommand(context.Background(), "打开画图"); !h || act4.Reason != "instant_open" || drv.lastPayload["name"] != "Paint" {
		t.Fatalf("expected instant open Paint, got handled=%v payload=%+v", h, drv.lastPayload)
	}

	// 4. Emergency stop & clear guide.
	if _, _, h := svc.tryInstantDesktopCommand(context.Background(), "停止操控"); !h || !drv.aborted {
		t.Fatal("expected emergency voice stop to call TriggerAbort")
	}
	if _, _, h := svc.tryInstantDesktopCommand(context.Background(), "清除标注"); !h || !drv.cleared {
		t.Fatal("expected voice clear guide to call ClearGuide")
	}
}
