package desktopcontrol

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// EventUserAborted is broadcast over /ws/v1/events whenever the user double-taps Esc
// or takes over mouse/keyboard input to immediately halt active desktop control.
const EventUserAborted = "desktop_control.user_aborted"

const (
	DefaultEscAbortCooldownSec = 30

	defaultEscPollInterval       = 12 * time.Millisecond
	defaultEscDoubleTapWindow    = 650 * time.Millisecond
	defaultEscMinTapInterval     = 40 * time.Millisecond
	defaultEscArmGrace           = 30 * time.Second
	defaultTakeoverMoveThreshold = 28 // physical pointer pixels required to ignore desk vibration
)

type escAbortConfig struct {
	pollInterval          time.Duration
	doubleTapWindow       time.Duration
	minTapInterval        time.Duration
	armGrace              time.Duration
	takeoverMoveThreshold int32
	sampleEsc             func() (down bool, pressedSinceLast bool)
	startTakeoverHook     func(onInput func(kind string, x, y int32)) (func(), bool)
	now                   func() time.Time
}

type escAbortStatus struct {
	Enabled         bool   `json:"esc_abort_enabled"`
	Armed           bool   `json:"esc_abort_armed"`
	TakeoverEnabled bool   `json:"takeover_enabled"`
	TakeoverArmed   bool   `json:"takeover_armed"`
	Aborted         bool   `json:"user_aborted"`
	AbortTrigger    string `json:"abort_trigger,omitempty"`
	RemainingSec    int    `json:"abort_remaining_sec"`
}

// escAbortMonitor watches for:
//  1. Global double-tap Esc across all modes (background and foreground) to emergency-stop.
//  2. Physical user mouse/keyboard takeover during foreground operations (ignoring synthetic
//     driver events via LLKHF_INJECTED / LLMHF_INJECTED), pausing automation immediately and
//     releasing any held modifier/mouse buttons.
type escAbortMonitor struct {
	cfg     escAbortConfig
	onAbort func(ctx context.Context, reason string, cooldown time.Duration)

	mu                sync.Mutex
	closed            bool
	polling           bool
	pollStop          chan struct{}
	armedUntil        time.Time
	activeOps         map[uint64]context.CancelFunc
	activeFgOps       map[uint64]struct{}
	nextOpID          uint64
	abortUntil        time.Time
	abortTrigger      string
	suppressEscTil    time.Time
	cooldown          time.Duration
	takeoverCooldown  time.Duration
	wasDown           bool
	lastPressAt       time.Time
	takeoverArmed     bool
	takeoverHookStop  func()
	hasMouseAnchor    bool
	mouseAnchorX      int32
	mouseAnchorY      int32
	lastTakeoverCheck bool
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
	if cfg.takeoverMoveThreshold <= 0 {
		cfg.takeoverMoveThreshold = defaultTakeoverMoveThreshold
	}
	if cfg.sampleEsc == nil {
		cfg.sampleEsc = sampleHostEscapeKey
	}
	if cfg.startTakeoverHook == nil {
		cfg.startTakeoverHook = startHostTakeoverHook
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	return &escAbortMonitor{
		cfg:              cfg,
		onAbort:          onAbort,
		activeOps:        make(map[uint64]context.CancelFunc),
		activeFgOps:      make(map[uint64]struct{}),
		cooldown:         DefaultEscAbortCooldownSec * time.Second,
		takeoverCooldown: DefaultTakeoverCooldownSec * time.Second,
	}
}

// Status returns the current emergency-stop and user-takeover state.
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
	trigger := ""
	if aborted {
		rem = int(m.abortUntil.Sub(now).Seconds()) + 1
		trigger = m.abortTrigger
	}
	armed := m.polling || len(m.activeOps) > 0 || now.Before(m.armedUntil)
	return escAbortStatus{
		Enabled:         enabled,
		Armed:           armed,
		TakeoverEnabled: m.lastTakeoverCheck,
		TakeoverArmed:   m.takeoverArmed,
		Aborted:         aborted,
		AbortTrigger:    trigger,
		RemainingSec:    rem,
	}
}

func formatAbortError(trigger string, rem int) error {
	if trigger == "user_takeover" {
		return fmt.Errorf("%w: 用户已移动鼠标或敲击键盘主动接管控制权（暂停自动化 %d 秒）；请立即停止后续前台操控并等待用户指示", ErrUserTakeover, rem)
	}
	return fmt.Errorf("%w: 用户已双击 Esc 主动退出电脑控制（剩余暂停 %d 秒）；请立即停止后续桌面操控并向用户汇报，切勿自动重试", ErrUserAborted, rem)
}

// CheckAborted returns ErrUserAborted or ErrUserTakeover if a cooldown latch is currently active.
func (m *escAbortMonitor) CheckAborted() error {
	if m == nil {
		return nil
	}
	now := m.cfg.now()
	m.mu.Lock()
	until := m.abortUntil
	trigger := m.abortTrigger
	m.mu.Unlock()
	if now.Before(until) {
		rem := int(until.Sub(now).Seconds()) + 1
		return formatAbortError(trigger, rem)
	}
	return nil
}

// isForegroundOperation reports whether a mutating action interacts with the shared foreground
// cursor/keyboard where physical user takeover should immediately yield control.
func isForegroundOperation(cfg Config, action string, payload map[string]any) bool {
	if !IsMutatingAction(action, payload) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(action), "clipboard") {
		return false
	}
	delivery := strings.ToLower(strings.TrimSpace(payloadString(payload, "delivery_mode", "delivery")))
	if delivery == "foreground" || payloadBool(payload, "foreground", "foreground_fallback") {
		return true
	}
	if cfg.ForegroundPolicy == ForegroundPolicyAlways {
		return true
	}
	// If no window reference is bound (e.g. desktop-global coordinate click/move/shortcut),
	// the operation touches the shared desktop cursor/keyboard directly.
	hasWindow := payloadString(payload, "app", "window") != ""
	if !hasWindow {
		if _, ok := payload["pid"]; ok && payload["pid"] != nil {
			hasWindow = true
		}
		if _, ok := payload["window_id"]; ok && payload["window_id"] != nil {
			hasWindow = true
		}
		if _, ok := payload["label"]; ok && payload["label"] != nil {
			hasWindow = true
		}
		if payloadString(payload, "element_token") != "" {
			hasWindow = true
		}
	}
	return !hasWindow
}

// BeginOperation checks the abort latch, arms the global Esc listener, and returns a
// cancellable child context + release callback for an in-flight mutating desktop action.
func (m *escAbortMonitor) BeginOperation(parent context.Context, cooldownSec int, action string, payload map[string]any) (context.Context, func(), error) {
	cfg := DefaultConfig()
	cfg.EscAbortCooldownSec = cooldownSec
	cfg.TakeoverEnabled = false
	return m.BeginOperationWithConfig(parent, cfg, action, payload)
}

// BeginOperationWithConfig arms both the global double-Esc watcher and (for foreground
// operations when cfg.TakeoverEnabled is true) the physical mouse/keyboard takeover hook.
func (m *escAbortMonitor) BeginOperationWithConfig(parent context.Context, cfg Config, action string, payload map[string]any) (context.Context, func(), error) {
	if m == nil {
		return parent, func() {}, nil
	}
	escEnabled := cfg.EscAbortCooldownSec > 0
	fgOp := isForegroundOperation(cfg, action, payload)
	takeoverOn := cfg.TakeoverEnabled && fgOp
	if !escEnabled && !takeoverOn {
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
		trigger := m.abortTrigger
		m.mu.Unlock()
		cancel()
		return nil, nil, formatAbortError(trigger, rem)
	}
	if cfg.EscAbortCooldownSec > 0 {
		m.cooldown = time.Duration(cfg.EscAbortCooldownSec) * time.Second
	}
	if cfg.TakeoverCooldownSec > 0 {
		m.takeoverCooldown = time.Duration(cfg.TakeoverCooldownSec) * time.Second
	} else {
		m.takeoverCooldown = DefaultTakeoverCooldownSec * time.Second
	}
	m.lastTakeoverCheck = cfg.TakeoverEnabled
	if actionSendsEscape(action, payload) {
		supUntil := now.Add(500 * time.Millisecond)
		if supUntil.After(m.suppressEscTil) {
			m.suppressEscTil = supUntil
		}
	}
	m.nextOpID++
	opID := m.nextOpID
	m.activeOps[opID] = cancel
	if takeoverOn {
		m.activeFgOps[opID] = struct{}{}
	}
	if graceEnd := now.Add(m.cfg.armGrace); graceEnd.After(m.armedUntil) {
		m.armedUntil = graceEnd
	}
	startPoller := escEnabled && !m.polling && m.cfg.sampleEsc != nil
	var stopCh chan struct{}
	if startPoller {
		m.polling = true
		m.wasDown = false
		m.lastPressAt = time.Time{}
		stopCh = make(chan struct{})
		m.pollStop = stopCh
	}
	needTakeoverHook := takeoverOn && !m.takeoverArmed && m.cfg.startTakeoverHook != nil
	if needTakeoverHook {
		m.takeoverArmed = true
		m.hasMouseAnchor = false
	}
	m.mu.Unlock()

	if startPoller {
		// Flush any stale GetAsyncKeyState latched press bit from before arming.
		_, _ = m.cfg.sampleEsc()
		go m.pollLoop(stopCh)
	}
	if needTakeoverHook {
		stopHook, ok := m.cfg.startTakeoverHook(m.HandlePhysicalInput)
		m.mu.Lock()
		if !ok || m.closed || len(m.activeFgOps) == 0 {
			m.takeoverArmed = false
			m.hasMouseAnchor = false
			m.mu.Unlock()
			if ok && stopHook != nil {
				stopHook()
			}
		} else {
			m.takeoverHookStop = stopHook
			m.mu.Unlock()
		}
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			cancel()
			var hookToStop func()
			m.mu.Lock()
			delete(m.activeOps, opID)
			delete(m.activeFgOps, opID)
			if len(m.activeFgOps) == 0 && m.takeoverArmed {
				m.takeoverArmed = false
				m.hasMouseAnchor = false
				hookToStop = m.takeoverHookStop
				m.takeoverHookStop = nil
			}
			if graceEnd := m.cfg.now().Add(m.cfg.armGrace); graceEnd.After(m.armedUntil) {
				m.armedUntil = graceEnd
			}
			m.mu.Unlock()
			if hookToStop != nil {
				hookToStop()
			}
		})
	}
	return opCtx, release, nil
}

// HandlePhysicalInput processes a verified non-injected physical mouse or keyboard event
// while foreground desktop automation is active.
func (m *escAbortMonitor) HandlePhysicalInput(kind string, x, y int32) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed || !m.takeoverArmed || len(m.activeFgOps) == 0 {
		m.mu.Unlock()
		return
	}
	trigger := false
	switch kind {
	case "keyboard", "mouse_button", "mouse_wheel":
		trigger = true
	case "mouse_move":
		if !m.hasMouseAnchor {
			m.hasMouseAnchor = true
			m.mouseAnchorX = x
			m.mouseAnchorY = y
		} else {
			dx := float64(x - m.mouseAnchorX)
			dy := float64(y - m.mouseAnchorY)
			if math.Hypot(dx, dy) >= float64(m.cfg.takeoverMoveThreshold) {
				trigger = true
			}
		}
	}
	m.mu.Unlock()

	if trigger {
		// Dispatch asynchronously so the Windows LL hook callback returns immediately without stalling OS input.
		go m.triggerWithCooldown("user_takeover", true)
	}
}

// WasAborted reports whether an operation's cancellation was caused by user double-Esc or takeover.
func (m *escAbortMonitor) WasAborted() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.now().Before(m.abortUntil)
}

// LastAbortTrigger returns "double_esc", "user_takeover", "manual_api", or "" when not latched.
func (m *escAbortMonitor) LastAbortTrigger() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cfg.now().Before(m.abortUntil) {
		return ""
	}
	return m.abortTrigger
}

// Resume clears any active user-abort / takeover cooldown latch immediately.
func (m *escAbortMonitor) Resume() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.abortUntil = time.Time{}
	m.abortTrigger = ""
	m.lastPressAt = time.Time{}
	m.mu.Unlock()
}

// TriggerAbort cancels every in-flight desktop operation, engages the cooldown latch,
// and invokes the onAbort hook (which terminates the driver subprocess and notifies UI).
func (m *escAbortMonitor) TriggerAbort(reason string) {
	m.triggerWithCooldown(reason, false)
}

func (m *escAbortMonitor) triggerWithCooldown(reason string, useTakeoverCooldown bool) {
	if m == nil {
		return
	}
	now := m.cfg.now()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	// Deduplicate concurrent hook bursts once a takeover/abort has already fired for this batch.
	if useTakeoverCooldown && now.Before(m.abortUntil) && len(m.activeOps) == 0 {
		m.mu.Unlock()
		return
	}
	cd := m.cooldown
	if useTakeoverCooldown {
		cd = m.takeoverCooldown
		if cd <= 0 {
			cd = DefaultTakeoverCooldownSec * time.Second
		}
	}
	if cd <= 0 {
		cd = DefaultEscAbortCooldownSec * time.Second
	}
	m.abortUntil = now.Add(cd)
	m.abortTrigger = reason
	m.lastPressAt = time.Time{}
	cancels := make([]context.CancelFunc, 0, len(m.activeOps))
	for id, fn := range m.activeOps {
		cancels = append(cancels, fn)
		delete(m.activeOps, id)
	}
	for id := range m.activeFgOps {
		delete(m.activeFgOps, id)
	}
	var hookToStop func()
	if m.takeoverArmed {
		m.takeoverArmed = false
		m.hasMouseAnchor = false
		hookToStop = m.takeoverHookStop
		m.takeoverHookStop = nil
	}
	m.mu.Unlock()

	if hookToStop != nil {
		hookToStop()
	}
	for _, fn := range cancels {
		fn()
	}
	if m.onAbort != nil {
		m.onAbort(context.Background(), reason, cd)
	}
}

// Close stops any active polling goroutine, unhooks takeover listeners, and cancels in-flight operations.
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
	hookToStop := m.takeoverHookStop
	m.takeoverHookStop = nil
	m.takeoverArmed = false
	cancels := make([]context.CancelFunc, 0, len(m.activeOps))
	for id, fn := range m.activeOps {
		cancels = append(cancels, fn)
		delete(m.activeOps, id)
	}
	for id := range m.activeFgOps {
		delete(m.activeFgOps, id)
	}
	m.mu.Unlock()

	if hookToStop != nil {
		hookToStop()
	}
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
