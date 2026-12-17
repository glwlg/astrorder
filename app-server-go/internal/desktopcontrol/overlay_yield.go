package desktopcontrol

import (
	"context"
	"strings"
	"sync"
	"time"
)

// EventOverlayYield is the transient event broadcast over /ws/v1/events asking
// full-screen always-on-top overlays (such as the Noosphere Holographic Avatar)
// to temporarily hide during active desktop-control inspection/input and restore
// cleanly once desktop interaction ends — unless the Agent explicitly took control
// of the avatar's display mode (fullscreen / mini / hidden).
const EventOverlayYield = "desktop_control.overlay_yield"

const (
	defaultOverlaySettleDelay      = 180 * time.Millisecond
	defaultOverlayIdleGrace        = 8 * time.Second
	defaultOverlayStewardIdleGrace = 45 * time.Second
	defaultOverlayLeaseDuration    = 45 * time.Second
	defaultOverlayRenewInterval    = 8 * time.Second
)

// EventPublisher broadcasts live events (e.g. EventHub.Publish).
type EventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

type overlayYieldConfig struct {
	settleDelay      time.Duration
	idleGrace        time.Duration
	stewardIdleGrace time.Duration
	leaseDuration    time.Duration
	renewInterval    time.Duration
	now              func() time.Time
}

type overlayYieldCoordinator struct {
	pub           EventPublisher
	shouldYield   func(ctx context.Context) bool
	isStewardBusy func() bool
	cfg           overlayYieldConfig

	mu            sync.Mutex
	closed        bool
	activeOps     int
	yielding      bool
	seq           uint64
	lastHeartbeat time.Time
	releaseTimer  *time.Timer
}

func newOverlayYieldCoordinator(pub EventPublisher, shouldYield func(ctx context.Context) bool, isStewardBusy func() bool, cfg overlayYieldConfig) *overlayYieldCoordinator {
	if cfg.settleDelay <= 0 {
		cfg.settleDelay = defaultOverlaySettleDelay
	}
	if cfg.idleGrace <= 0 {
		cfg.idleGrace = defaultOverlayIdleGrace
	}
	if cfg.stewardIdleGrace <= 0 {
		cfg.stewardIdleGrace = defaultOverlayStewardIdleGrace
	}
	if cfg.leaseDuration <= 0 {
		cfg.leaseDuration = defaultOverlayLeaseDuration
	}
	if cfg.renewInterval <= 0 {
		cfg.renewInterval = defaultOverlayRenewInterval
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	return &overlayYieldCoordinator{
		pub:           pub,
		shouldYield:   shouldYield,
		isStewardBusy: isStewardBusy,
		cfg:           cfg,
	}
}

// requiresOverlayYield reports whether a desktop-control capability interacts with
// the live screen, UIA accessibility tree, or pointer/keyboard focus and therefore
// requires full-screen overlays to temporarily yield.
func requiresOverlayYield(action string, payload map[string]any) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "snapshot", "screenshot", "app", "click", "type", "scroll", "move", "shortcut", "multi_select", "multi_edit", "steps":
		return true
	case "visual_check":
		// Only live-capture visual checks touch the desktop screen; offline image_path(s) checks do not.
		paths := extractStringSlice(payload, "image_paths")
		if single := payloadString(payload, "image_path", "path"); single != "" {
			paths = append(paths, single)
		}
		return len(paths) == 0
	case "wait":
		// Conditional waits poll live UIA/screen state; plain sleep waits do not.
		return payloadString(payload, "condition") != ""
	default:
		return false
	}
}

// Acquire requests full-screen overlays to yield for the duration of an active
// desktop-control invocation. Returns a release callback (safe to call once).
// On the first false->true transition it waits a brief settleDelay so Windows DWM
// finishes hiding the overlay before screenshots/UIA snapshots run; subsequent
// steps within the same yield session return immediately with zero added delay.
func (c *overlayYieldCoordinator) Acquire(ctx context.Context, action string) func() {
	if c == nil || c.pub == nil {
		return func() {}
	}
	if c.shouldYield != nil && !c.shouldYield(ctx) {
		return func() {}
	}

	now := c.cfg.now()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return func() {}
	}
	if c.releaseTimer != nil {
		c.releaseTimer.Stop()
		c.releaseTimer = nil
	}
	c.activeOps++
	firstTransition := !c.yielding
	needsRenew := firstTransition || c.lastHeartbeat.IsZero() || now.Sub(c.lastHeartbeat) >= c.cfg.renewInterval
	var seq uint64
	if needsRenew {
		c.yielding = true
		c.seq++
		seq = c.seq
		c.lastHeartbeat = now
	}
	c.mu.Unlock()

	if needsRenew {
		c.publish(ctx, true, action, seq)
	}
	if firstTransition && c.cfg.settleDelay > 0 {
		timer := time.NewTimer(c.cfg.settleDelay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			c.release(action)
		})
	}
}

func (c *overlayYieldCoordinator) release(action string) {
	if c == nil || c.pub == nil {
		return
	}
	stewardActive := c.isStewardBusy != nil && c.isStewardBusy()

	c.mu.Lock()
	if c.activeOps > 0 {
		c.activeOps--
	}
	if c.closed || !c.yielding || c.activeOps > 0 {
		c.mu.Unlock()
		return
	}
	if c.releaseTimer != nil {
		c.releaseTimer.Stop()
	}
	// When an interactive Steward voice turn is actively running multi-step desktop control,
	// keep the overlay smoothly yielded across Agent thinking pauses between steps instead of
	// flickering back on screen every few seconds; ReleaseNow restores cleanly at turn end
	// (unless the Agent explicitly set avatar_display to mini or hidden).
	grace := c.cfg.idleGrace
	if stewardActive && c.cfg.stewardIdleGrace > grace {
		grace = c.cfg.stewardIdleGrace
	}
	expectedSeq := c.seq
	c.releaseTimer = time.AfterFunc(grace, func() {
		c.finishIdleGrace(expectedSeq, "idle")
	})
	c.mu.Unlock()
}

func (c *overlayYieldCoordinator) finishIdleGrace(expectedSeq uint64, reason string) {
	c.mu.Lock()
	if c.closed || !c.yielding || c.activeOps > 0 || (expectedSeq > 0 && c.seq != expectedSeq) {
		c.mu.Unlock()
		return
	}
	if c.releaseTimer != nil {
		c.releaseTimer.Stop()
		c.releaseTimer = nil
	}
	c.yielding = false
	c.seq++
	seq := c.seq
	c.mu.Unlock()

	c.publish(context.Background(), false, reason, seq)
}

// NotifyExplicitOverlayMode informs the yield coordinator that the Agent or user
// explicitly chose the avatar's display mode ("fullscreen", "mini", or "hidden").
// This cancels any pending auto-restore so the intentional display mode sticks instead
// of snapping back to fullscreen at turn completion.
func (c *overlayYieldCoordinator) NotifyExplicitOverlayMode(mode string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.releaseTimer != nil {
		c.releaseTimer.Stop()
		c.releaseTimer = nil
	}
	// End the temporary yield ownership cleanly without publishing a conflicting auto-restore.
	c.yielding = false
	c.seq++
	c.mu.Unlock()
}

// ReleaseNow immediately restores yielded overlays if no desktop-control call is
// currently in flight (e.g. when a Steward voice turn completes right after desktop-control).
func (c *overlayYieldCoordinator) ReleaseNow(ctx context.Context, reason string) bool {
	if c == nil || c.pub == nil {
		return false
	}
	c.mu.Lock()
	if c.closed || !c.yielding || c.activeOps > 0 {
		c.mu.Unlock()
		return false
	}
	if c.releaseTimer != nil {
		c.releaseTimer.Stop()
		c.releaseTimer = nil
	}
	c.yielding = false
	c.seq++
	seq := c.seq
	c.mu.Unlock()

	if strings.TrimSpace(reason) == "" {
		reason = "completed"
	}
	c.publish(ctx, false, reason, seq)
	return true
}

// Close cancels pending idle-restore timers and restores any active yield cleanly.
func (c *overlayYieldCoordinator) Close(ctx context.Context) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	if c.releaseTimer != nil {
		c.releaseTimer.Stop()
		c.releaseTimer = nil
	}
	wasYielding := c.yielding
	c.yielding = false
	c.activeOps = 0
	var seq uint64
	if wasYielding {
		c.seq++
		seq = c.seq
	}
	c.mu.Unlock()

	if wasYielding && c.pub != nil {
		c.publish(ctx, false, "shutdown", seq)
	}
}

func (c *overlayYieldCoordinator) publish(ctx context.Context, active bool, reason string, seq uint64) {
	if c == nil || c.pub == nil {
		return
	}
	pubCtx := ctx
	if pubCtx == nil || pubCtx.Err() != nil {
		pubCtx = context.Background()
	}
	payload := map[string]any{
		"active": active,
		"reason": strings.TrimSpace(reason),
		"seq":    seq,
	}
	if active {
		payload["lease_ms"] = int(c.cfg.leaseDuration / time.Millisecond)
	}
	_ = c.pub.Publish(pubCtx, EventOverlayYield, payload)
}
