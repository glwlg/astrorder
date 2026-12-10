package desktopcontrol

import (
	"context"
	"sync"
	"testing"
	"time"
)

type recordedYieldEvent struct {
	eventType string
	data      map[string]any
}

type fakeYieldPublisher struct {
	mu     sync.Mutex
	events []recordedYieldEvent
}

func (f *fakeYieldPublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make(map[string]any, len(data))
	for k, v := range data {
		cp[k] = v
	}
	f.events = append(f.events, recordedYieldEvent{eventType: eventType, data: cp})
	return nil
}

func (f *fakeYieldPublisher) snapshot() []recordedYieldEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedYieldEvent, len(f.events))
	copy(out, f.events)
	return out
}

func TestRequiresOverlayYield(t *testing.T) {
	shouldYield := []struct {
		action  string
		payload map[string]any
	}{
		{"snapshot", nil},
		{"screenshot", nil},
		{"app", map[string]any{"mode": "launch", "name": "cloudmusic"}},
		{"click", map[string]any{"x": 100, "y": 200}},
		{"type", map[string]any{"text": "hello"}},
		{"scroll", map[string]any{"direction": "down"}},
		{"move", map[string]any{"x": 10, "y": 10}},
		{"shortcut", map[string]any{"shortcut": "ctrl+f"}},
		{"visual_check", map[string]any{"context": "verify playback"}},
		{"wait", map[string]any{"condition": "window_exists"}},
	}
	for _, tc := range shouldYield {
		if !requiresOverlayYield(tc.action, tc.payload) {
			t.Errorf("expected requiresOverlayYield(%q, %v) = true", tc.action, tc.payload)
		}
	}

	shouldNotYield := []struct {
		action  string
		payload map[string]any
	}{
		{"status", nil},
		{"displays", nil},
		{"clipboard", map[string]any{"mode": "get"}},
		{"wait", map[string]any{"duration": 1}},
		{"visual_check", map[string]any{"image_path": "/tmp/a.png"}},
		{"visual_check", map[string]any{"image_paths": []any{"/tmp/a.png"}}},
	}
	for _, tc := range shouldNotYield {
		if requiresOverlayYield(tc.action, tc.payload) {
			t.Errorf("expected requiresOverlayYield(%q, %v) = false", tc.action, tc.payload)
		}
	}
}

func TestOverlayYieldCoalescesMultiStepSequenceAndRestoresOnIdle(t *testing.T) {
	pub := &fakeYieldPublisher{}
	coord := newOverlayYieldCoordinator(pub, nil, nil, overlayYieldConfig{
		settleDelay:   15 * time.Millisecond,
		idleGrace:     80 * time.Millisecond,
		leaseDuration: 5 * time.Second,
		renewInterval: 2 * time.Second,
	})
	defer coord.Close(context.Background())

	// Step 1: initial acquire waits settleDelay and publishes active=true.
	t0 := time.Now()
	rel1 := coord.Acquire(context.Background(), "snapshot")
	if elapsed := time.Since(t0); elapsed < 10*time.Millisecond {
		t.Fatalf("expected initial acquire to wait settleDelay, got %v", elapsed)
	}
	rel1()

	// Step 2 within idleGrace: zero settle delay and no duplicate hide/show flicker!
	time.Sleep(25 * time.Millisecond)
	t1 := time.Now()
	rel2 := coord.Acquire(context.Background(), "click")
	if elapsed := time.Since(t1); elapsed >= 10*time.Millisecond {
		t.Fatalf("expected coalesced acquire to skip settleDelay, got %v", elapsed)
	}
	rel2()

	evsMid := pub.snapshot()
	if len(evsMid) != 1 || evsMid[0].eventType != EventOverlayYield || evsMid[0].data["active"] != true {
		t.Fatalf("expected single active=true yield event mid-sequence, got %+v", evsMid)
	}

	// Wait past idleGrace -> automatic restore event active=false.
	time.Sleep(120 * time.Millisecond)
	evsEnd := pub.snapshot()
	if len(evsEnd) != 2 {
		t.Fatalf("expected 2 events (hide + idle restore), got %+v", evsEnd)
	}
	if evsEnd[1].data["active"] != false || evsEnd[1].data["reason"] != "idle" {
		t.Fatalf("unexpected restore event: %+v", evsEnd[1])
	}
}

func TestOverlayYieldEarlyReleaseOnTurnCompletion(t *testing.T) {
	pub := &fakeYieldPublisher{}
	coord := newOverlayYieldCoordinator(pub, nil, nil, overlayYieldConfig{
		settleDelay:   5 * time.Millisecond,
		idleGrace:     5 * time.Second,
		leaseDuration: 15 * time.Second,
	})
	defer coord.Close(context.Background())

	rel := coord.Acquire(context.Background(), "screenshot")
	// Cannot release early while operation is still in flight.
	if coord.ReleaseNow(context.Background(), "turn_completed") {
		t.Fatalf("expected ReleaseNow=false while op is in flight")
	}
	rel()

	// Once op finishes, ReleaseNow immediately restores without waiting 5s idleGrace.
	if !coord.ReleaseNow(context.Background(), "turn_completed") {
		t.Fatalf("expected ReleaseNow=true once ops finished")
	}
	evs := pub.snapshot()
	if len(evs) != 2 || evs[1].data["active"] != false || evs[1].data["reason"] != "turn_completed" {
		t.Fatalf("expected immediate turn_completed restore event, got %+v", evs)
	}
}

func TestOverlayYieldRespectsShouldYieldGate(t *testing.T) {
	pub := &fakeYieldPublisher{}
	coord := newOverlayYieldCoordinator(pub, func(context.Context) bool { return false }, nil, overlayYieldConfig{
		settleDelay: 50 * time.Millisecond,
	})
	defer coord.Close(context.Background())

	t0 := time.Now()
	rel := coord.Acquire(context.Background(), "snapshot")
	rel()
	if time.Since(t0) >= 40*time.Millisecond {
		t.Fatalf("expected gated-off yield to return immediately without waiting settleDelay")
	}
	if len(pub.snapshot()) != 0 {
		t.Fatalf("expected 0 published events when shouldYield=false")
	}
}

func TestOverlayYieldHoldsAcrossStewardStepsAndRespectsExplicitModeOverride(t *testing.T) {
	pub := &fakeYieldPublisher{}
	stewardBusy := true
	coord := newOverlayYieldCoordinator(pub, nil, func() bool { return stewardBusy }, overlayYieldConfig{
		settleDelay:      5 * time.Millisecond,
		idleGrace:        40 * time.Millisecond,
		stewardIdleGrace: 400 * time.Millisecond,
		leaseDuration:    5 * time.Second,
		renewInterval:    2 * time.Second,
	})
	defer coord.Close(context.Background())

	// Step 1 finishes, then Agent thinks for 120ms (> regular 40ms idleGrace, < 400ms stewardIdleGrace).
	rel1 := coord.Acquire(context.Background(), "snapshot")
	rel1()
	time.Sleep(120 * time.Millisecond)

	// Must NOT flicker back on screen between multi-step Steward actions!
	evs := pub.snapshot()
	if len(evs) != 1 || evs[0].data["active"] != true {
		t.Fatalf("expected overlay to stay yielded during active Steward thinking gap, got %+v", evs)
	}

	// Agent explicitly switches avatar to "hidden" (e.g. user opened Bilibili video).
	coord.NotifyExplicitOverlayMode("hidden")

	// When Steward turn finishes right after, ReleaseNow must NOT emit a conflicting auto-restore!
	stewardBusy = false
	if coord.ReleaseNow(context.Background(), "turn_completed") {
		t.Fatalf("expected ReleaseNow=false after explicit mode override")
	}
	time.Sleep(80 * time.Millisecond)
	if len(pub.snapshot()) != 1 {
		t.Fatalf("expected no conflicting auto-restore after explicit override, got %+v", pub.snapshot())
	}
}
