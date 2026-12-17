package desktopcontrol

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// EventUserAborted is broadcast over /ws/v1/events whenever the user double-taps Esc
// to immediately abort active desktop control.
const EventUserAborted = "desktop_control.user_aborted"

const (
	DefaultEscAbortCooldownSec = 30

	defaultEscPollInterval    = 12 * time.Millisecond
	defaultEscDoubleTapWindow = 650 * time.Millisecond
	defaultEscMinTapInterval  = 40 * time.Millisecond
	defaultEscArmGrace        = 30 * time.Second
)

type escAbortConfig struct {
	pollInterval    time.Duration
	doubleTapWindow time.Duration
	minTapInterval  time.Duration
	armGrace        time.Duration
	sampleEsc       func() (down bool, pressedSinceLast bool)
	now             func() time.Time
}

type escAbortStatus struct {
	Enabled      bool `json:"esc_abort_enabled"`
	Armed        bool `json:"esc_abort_armed"`
	Aborted      bool `json:"user_aborted"`
	RemainingSec int  `json:"abort_remaining_sec"`
}

// escAbortMonitor watches for a global double-tap Esc on the host whenever desktop
// control is actively operating (or within its post-action grace window), cancelling
// any in-flight GUI operations immediately and latching a cooldown so Agents cannot
// immediately hijack the foreground again.
type escAbortMonitor struct {
	cfg     escAbortConfig
	onAbort func(ctx context.Context, reason string, cooldown time.Duration)

	mu              sync.Mutex
	closed          bool
	polling         bool
	pollStop        chan struct{}
	armedUntil      time.Time
	activeOps       map[uint64]context.CancelFunc
	nextOpID        uint64
	abortUntil      time.Time
	suppressEscTil  time.Time
	cooldown        time.Duration
	wasDown         bool
	lastPressAt     time.Time
	activeCooldowns int
}

func newEscAbortMonitor(cfg escAbortConfig, onAbort func(ctx context.Context, reason string, cooldown time.Duration)) *escAbortMonitor {
	if cfg.pollInterval <= 0 {
		cfg.pollInterval = defaultEscPollInterval
	}
	if cfg.doubleTapWindow <= 0 {
		cfg.doubleTapWindow = defaultEscDoubleTapWindow
	}
	if cfg.minTapInterval <= 0 {
		cfg.minTapInterval = defaultEscMinTapInterval
	}
	if cfg.armGrace <= 0 {
		cfg.armGrace = defaultEscArmGrace
	}
	if cfg.sampleEsc == nil {
		cfg.sampleEsc = sampleHostEscapeKey
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	return &escAbortMonitor{
		cfg:       cfg,
		onAbort:   onAbort,
		activeOps: make(map[uint64]context.CancelFunc),
		cooldown:  DefaultEscAbortCooldownSec * time.Second,
	}
}

// Status returns the current emergency-stop state.
func (m *escAbortMonitor) Status(cooldownSec int) escAbortStatus {
	if m == nil {
		return escAbortStatus{}
	}
	now := m.cfg.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	enabled := cooldownSec > 0 && hostEscMonitorSupported()
	aborted := now.Before(m.abortUntil)
	rem := 0
	if aborted {
		rem = int(m.abortUntil.Sub(now).Seconds()) + 1
	}
	armed := m.polling || len(m.activeOps) > 0 || now.Before(m.armedUntil)
	return escAbortStatus{
		Enabled:      enabled,
		Armed:        armed,
		Aborted:      aborted,
		RemainingSec: rem,
	}
}

// CheckAborted returns ErrUserAborted if an emergency-stop cooldown is currently latched.
func (m *escAbortMonitor) CheckAborted() error {
	if m == nil {
		return nil
	}
	now := m.cfg.now()
	m.mu.Lock()
	until := m.abortUntil
	m.mu.Unlock()
	if now.Before(until) {
		rem := int(until.Sub(now).Seconds()) + 1
		return fmt.Errorf("%w: 用户已双击 Esc 主动退出电脑控制（剩余暂停 %d 秒）；请立即停止后续桌面操控并向用户汇报，切勿自动重试", ErrUserAborted, rem)
	}
	return nil
}

// BeginOperation checks the abort latch, arms the global Esc listener, and returns a
// cancellable child context + release callback for an in-flight mutating desktop action.
func (m *escAbortMonitor) BeginOperation(parent context.Context, cooldownSec int, action string, payload map[string]any) (context.Context, func(), error) {
	if m == nil || cooldownSec <= 0 {
		return parent, func() {}, nil
	}
	if err := m.CheckAborted(); err != nil {
		return nil, nil, err
	}
	if parent == nil {
		parent = context.Background()
	}

	opCtx, cancel := context.WithCancel(parent)
	now := m.cfg.now()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return nil, nil, context.Canceled
	}
	if now.Before(m.abortUntil) {
		rem := int(m.abortUntil.Sub(now).Seconds()) + 1
		m.mu.Unlock()
		cancel()
		return nil, nil, fmt.Errorf("%w: 用户已双击 Esc 主动退出电脑控制（剩余暂停 %d 秒）；请立即停止后续桌面操控并向用户汇报，切勿自动重试", ErrUserAborted, rem)
	}
	m.cooldown = time.Duration(cooldownSec) * time.Second
	if actionSendsEscape(action, payload) {
		supUntil := now.Add(500 * time.Millisecond)
		if supUntil.After(m.suppressEscTil) {
			m.suppressEscTil = supUntil
		}
	}
	m.nextOpID++
	opID := m.nextOpID
	m.activeOps[opID] = cancel
	if graceEnd := now.Add(m.cfg.armGrace); graceEnd.After(m.armedUntil) {
		m.armedUntil = graceEnd
	}
	startPoller := !m.polling && m.cfg.sampleEsc != nil
	var stopCh chan struct{}
	if startPoller {
		m.polling = true
		m.wasDown = false
		m.lastPressAt = time.Time{}
		stopCh = make(chan struct{})
		m.pollStop = stopCh
	}
	m.mu.Unlock()

	if startPoller {
		// Flush any stale GetAsyncKeyState latched press bit from before arming.
		_, _ = m.cfg.sampleEsc()
		go m.pollLoop(stopCh)
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			cancel()
			m.mu.Lock()
			delete(m.activeOps, opID)
			if graceEnd := m.cfg.now().Add(m.cfg.armGrace); graceEnd.After(m.armedUntil) {
				m.armedUntil = graceEnd
			}
			m.mu.Unlock()
		})
	}
	return opCtx, release, nil
}

// WasAborted reports whether an operation's cancellation was caused by user double-Esc abort.
func (m *escAbortMonitor) WasAborted() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.now().Before(m.abortUntil)
}

// Resume clears any active user-abort cooldown latch immediately.
func (m *escAbortMonitor) Resume() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.abortUntil = time.Time{}
	m.lastPressAt = time.Time{}
	m.mu.Unlock()
}

// TriggerAbort cancels every in-flight desktop operation, engages the cooldown latch,
// and invokes the onAbort hook (which terminates the driver subprocess and notifies UI).
func (m *escAbortMonitor) TriggerAbort(reason string) {
	if m == nil {
		return
	}
	now := m.cfg.now()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	cd := m.cooldown
	if cd <= 0 {
		cd = DefaultEscAbortCooldownSec * time.Second
	}
	m.abortUntil = now.Add(cd)
	m.lastPressAt = time.Time{}
	cancels := make([]context.CancelFunc, 0, len(m.activeOps))
	for id, fn := range m.activeOps {
		cancels = append(cancels, fn)
		delete(m.activeOps, id)
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	if m.onAbort != nil {
		m.onAbort(context.Background(), reason, cd)
	}
}

// Close stops any active polling goroutine and cancels in-flight operations.
func (m *escAbortMonitor) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	stopCh := m.pollStop
	m.pollStop = nil
	m.polling = false
	cancels := make([]context.CancelFunc, 0, len(m.activeOps))
	for id, fn := range m.activeOps {
		cancels = append(cancels, fn)
		delete(m.activeOps, id)
	}
	m.mu.Unlock()

	if stopCh != nil {
		close(stopCh)
	}
	for _, fn := range cancels {
		fn()
	}
}

func (m *escAbortMonitor) pollLoop(stopCh <-chan struct{}) {
	ticker := time.NewTicker(m.cfg.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			if m.stepPoll() {
				return
			}
		}
	}
}

// stepPoll executes one sample tick and returns true when the poller should auto-disarm and exit.
func (m *escAbortMonitor) stepPoll() bool {
	down, pressedSinceLast := m.cfg.sampleEsc()
	now := m.cfg.now()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return true
	}
	// Auto-disarm when no operations are active and the post-action grace window has expired.
	if len(m.activeOps) == 0 && !now.Before(m.armedUntil) {
		m.polling = false
		m.pollStop = nil
		m.wasDown = false
		m.lastPressAt = time.Time{}
		m.mu.Unlock()
		return true
	}

	suppressed := now.Before(m.suppressEscTil)
	wasDown := m.wasDown
	triggered := false

	// Rising edge (key pressed down), or ultra-brief tap completed between two polls.
	tapped := (!wasDown && down) || (!wasDown && !down && pressedSinceLast)
	m.wasDown = down

	if tapped && !suppressed {
		if !m.lastPressAt.IsZero() {
			dt := now.Sub(m.lastPressAt)
			if dt >= m.cfg.minTapInterval && dt <= m.cfg.doubleTapWindow {
				triggered = true
				m.lastPressAt = time.Time{}
			} else if dt > m.cfg.doubleTapWindow {
				m.lastPressAt = now
			}
		} else {
			m.lastPressAt = now
		}
	}
	m.mu.Unlock()

	if triggered {
		m.TriggerAbort("double_esc")
	}
	return false
}

// actionSendsEscape reports whether an outgoing Agent action itself injects an Escape key,
// so the Esc abort watcher briefly suppresses self-injected Escape presses.
func actionSendsEscape(action string, payload map[string]any) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "shortcut":
		sc := strings.ToLower(payloadString(payload, "shortcut", "keys"))
		return strings.Contains(sc, "esc")
	case "steps":
		steps, err := ValidateBatchSteps(payload["steps"], nil)
		if err != nil {
			return false
		}
		for _, step := range steps {
			toolName, args, _, err := inspectBatchStep(step)
			if err != nil || args == nil {
				continue
			}
			if toolName == "press_key" && strings.Contains(strings.ToLower(payloadString(args, "key")), "esc") {
				return true
			}
			if toolName == "hotkey" {
				for _, k := range extractAnyStrings(args["keys"]) {
					if strings.Contains(strings.ToLower(k), "esc") {
						return true
					}
				}
			}
		}
	}
	return false
}
