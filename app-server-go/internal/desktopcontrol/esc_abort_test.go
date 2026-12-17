package desktopcontrol

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeAbortPublisher struct {
	mu     sync.Mutex
	events []string
}

func (p *fakeAbortPublisher) Publish(_ context.Context, eventType string, _ map[string]any) error {
	p.mu.Lock()
	p.events = append(p.events, eventType)
	p.mu.Unlock()
	return nil
}

func (p *fakeAbortPublisher) has(kind string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ev := range p.events {
		if ev == kind {
			return true
		}
	}
	return false
}

type blockingFakeDriver struct {
	started chan struct{}
	closed  atomic.Bool
}

func (d *blockingFakeDriver) Platform() string    { return "windows" }
func (d *blockingFakeDriver) BackendName() string { return BackendCuaDriver }
func (d *blockingFakeDriver) Info(_ context.Context) DriverInfo {
	return DriverInfo{Platform: "windows", Backend: BackendCuaDriver, Supported: true, Running: !d.closed.Load()}
}
func (d *blockingFakeDriver) Invoke(ctx context.Context, action string, _ map[string]any) (*CallResult, error) {
	if action == "steps" {
		select {
		case d.started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &CallResult{Platform: "windows", Backend: BackendCuaDriver, Action: action, Text: "ok"}, nil
}
func (d *blockingFakeDriver) TestConnection(ctx context.Context, _ *Config) (DriverInfo, string, error) {
	return d.Info(ctx), "ok", nil
}
func (d *blockingFakeDriver) Close(_ context.Context) error {
	d.closed.Store(true)
	return nil
}

func TestEscAbortMonitorDoubleTapStateMachine(t *testing.T) {
	var (
		mu       sync.Mutex
		now      = time.Date(2026, 12, 16, 15, 45, 0, 0, time.UTC)
		escDown  = false
		escPulse = false
		aborts   atomic.Int32
	)
	setKey := func(down, pulse bool) {
		mu.Lock()
		escDown, escPulse = down, pulse
		mu.Unlock()
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	mon := newEscAbortMonitor(escAbortConfig{
		pollInterval:    time.Hour, // drive stepPoll deterministically
		doubleTapWindow: 650 * time.Millisecond,
		minTapInterval:  40 * time.Millisecond,
		armGrace:        10 * time.Second,
		sampleEsc: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			d, p := escDown, escPulse
			escPulse = false
			return d, p
		},
		now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	}, func(_ context.Context, _ string, _ time.Duration) {
		aborts.Add(1)
	})
	defer mon.Close()

	_, release, err := mon.BeginOperation(context.Background(), 30, "click", map[string]any{"loc": "10,20"})
	if err != nil {
		t.Fatalf("BeginOperation: %v", err)
	}
	defer release()

	// 1. Holding Esc continuously must NOT trigger double-tap abort.
	setKey(true, false)
	mon.stepPoll()
	advance(100 * time.Millisecond)
	mon.stepPoll()
	advance(150 * time.Millisecond)
	mon.stepPoll()
	if aborts.Load() != 0 {
		t.Fatalf("holding Esc should not trigger abort, got %d", aborts.Load())
	}

	// Release Esc and wait beyond doubleTapWindow -> second press must NOT trigger abort.
	setKey(false, false)
	mon.stepPoll()
	advance(750 * time.Millisecond)
	setKey(true, false)
	mon.stepPoll()
	if aborts.Load() != 0 {
		t.Fatalf("slow second Esc (>650ms) should not trigger abort, got %d", aborts.Load())
	}

	// 2. Release and tap again within 220ms -> MUST trigger abort!
	setKey(false, false)
	mon.stepPoll()
	advance(220 * time.Millisecond)
	setKey(true, false)
	mon.stepPoll()
	if aborts.Load() != 1 {
		t.Fatalf("expected double-tap Esc within 220ms to trigger abort once, got %d", aborts.Load())
	}
	if err := mon.CheckAborted(); !errors.Is(err, ErrUserAborted) {
		t.Fatalf("expected ErrUserAborted latched after double-tap, got %v", err)
	}

	// 3. Resume clears latch cleanly.
	mon.Resume()
	if err := mon.CheckAborted(); err != nil {
		t.Fatalf("expected nil after Resume, got %v", err)
	}

	// 4. Self-injected Escape shortcut suppresses false self-abort.
	setKey(false, false)
	mon.stepPoll()
	_, relEsc, err := mon.BeginOperation(context.Background(), 30, "shortcut", map[string]any{"shortcut": "escape"})
	if err != nil {
		t.Fatalf("BeginOperation shortcut escape: %v", err)
	}
	defer relEsc()
	advance(100 * time.Millisecond)
	setKey(true, false)
	mon.stepPoll()
	setKey(false, false)
	mon.stepPoll()
	advance(150 * time.Millisecond)
	setKey(true, false)
	mon.stepPoll()
	if aborts.Load() != 1 {
		t.Fatalf("self-injected Escape shortcut should be suppressed, got aborts=%d", aborts.Load())
	}
}

func TestServiceDoubleEscCancelsInFlightAndLatchesCooldown(t *testing.T) {
	drv := &blockingFakeDriver{started: make(chan struct{}, 1)}
	pub := &fakeAbortPublisher{}
	svc := NewService(Options{
		ReadConfig: func(context.Context) (map[string]any, error) {
			return map[string]any{
				"mode":                   ModeInteractive,
				"esc_abort_cooldown_sec": 30,
			}, nil
		},
		Driver:         drv,
		EventPublisher: pub,
	})
	defer func() { _ = svc.Close(context.Background()) }()

	errCh := make(chan error, 1)
	go func() {
		_, err := svc.InvokeCapability(context.Background(), "steps", map[string]any{
			"steps": `[{"tool":"drag","args":{"from_x":10,"from_y":10,"to_x":100,"to_y":100}}]`,
		})
		errCh <- err
	}()

	select {
	case <-drv.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for blocking driver invoke to start")
	}

	// Simulate user double-tapping Esc mid-operation.
	svc.escAbort.TriggerAbort("double_esc")

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrUserAborted) {
			t.Fatalf("expected ErrUserAborted from cancelled invoke, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cancelled invoke to return")
	}

	if !drv.closed.Load() {
		t.Fatal("expected driver.Close() to be called immediately on double-tap Esc")
	}
	if !pub.has(EventUserAborted) {
		t.Fatalf("expected %q event published, got %v", EventUserAborted, pub.events)
	}

	// Subsequent mutating action must be rejected immediately during cooldown.
	if _, err := svc.InvokeCapability(context.Background(), "click", map[string]any{"loc": "10,20"}); !errors.Is(err, ErrUserAborted) {
		t.Fatalf("expected ErrUserAborted during cooldown latch, got %v", err)
	}

	// Read-only status still succeeds and surfaces user_aborted=true.
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, httptest.NewRequest(http.MethodGet, "/status", nil), "/status")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"user_aborted":true`) {
		t.Fatalf("GET /status unexpected body: %s", rec.Body.String())
	}

	// POST /resume clears cooldown so subsequent click succeeds.
	resRec := httptest.NewRecorder()
	svc.ServeExtension(resRec, httptest.NewRequest(http.MethodPost, "/resume", nil), "/resume")
	if resRec.Code != http.StatusOK || !strings.Contains(resRec.Body.String(), `"user_aborted":false`) {
		t.Fatalf("POST /resume unexpected body: %s", resRec.Body.String())
	}
	if _, err := svc.InvokeCapability(context.Background(), "click", map[string]any{"loc": "10,20"}); err != nil {
		t.Fatalf("expected click to succeed after resume, got %v", err)
	}
}
