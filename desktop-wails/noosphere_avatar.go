package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	avatarModeStage    = "stage"
	avatarModeCompact  = "compact"
	avatarModeToast    = "toast"
	avatarModeDecision = "decision"
	avatarModeDrawer   = "drawer"

	avatarDockRight      = "right"
	avatarDockLeft       = "left"
	avatarEdgeGap        = 6
	avatarSnapThreshold  = 72
	avatarVertSnapGap    = 36
	avatarMiniWindowSize = 136
	avatarMiniEdgeMargin = 20

	avatarDisplayFullscreen = "fullscreen"
	avatarDisplayMini       = "mini"
	avatarDisplayHidden     = "hidden"

	avatarCornerBottomRight = "bottom_right"
	avatarCornerBottomLeft  = "bottom_left"
	avatarCornerTopRight    = "top_right"
	avatarCornerTopLeft     = "top_left"
)

type avatarWindowSize struct {
	Width  int
	Height int
}

// AvatarPosition describes the Avatar window's top-left DIP coordinates, preferred
// inward expansion side ("left" | "right"), and whether it is magnetically snapped to an edge.
type AvatarPosition struct {
	X        int    `json:"x"`
	Y        int    `json:"y"`
	DockSide string `json:"dock_side"`
	Snapped  bool   `json:"snapped"`
}

func normalizeDockSide(side string) string {
	if strings.EqualFold(strings.TrimSpace(side), avatarDockLeft) {
		return avatarDockLeft
	}
	return avatarDockRight
}

func avatarSizeForMode(mode string) (string, avatarWindowSize) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case avatarModeStage:
		return avatarModeStage, avatarWindowSize{Width: 1440, Height: 900}
	case avatarModeToast:
		return avatarModeToast, avatarWindowSize{Width: 472, Height: 176}
	case avatarModeDecision:
		return avatarModeDecision, avatarWindowSize{Width: 472, Height: 280}
	case avatarModeDrawer:
		return avatarModeDrawer, avatarWindowSize{Width: 436, Height: 596}
	default:
		return avatarModeCompact, avatarWindowSize{Width: 132, Height: 136}
	}
}

// anchorForDockSide keeps the Avatar's anchored corner (bottom-right when docked right,
// bottom-left when docked left) stationary across dynamic resizes while clamping inside workArea.
func anchorForDockSide(dockSide string, curX, curY, curW, curH, nextW, nextH int, workArea application.Rect) (int, int) {
	bottom := curY + curH
	newY := bottom - nextH
	var newX int
	if normalizeDockSide(dockSide) == avatarDockLeft {
		newX = curX
	} else {
		right := curX + curW
		newX = right - nextW
	}

	if workArea.Width > 0 && workArea.Height > 0 {
		minX := workArea.X + avatarEdgeGap
		minY := workArea.Y + 8
		maxX := workArea.X + workArea.Width - nextW - avatarEdgeGap
		maxY := workArea.Y + workArea.Height - nextH - 8
		if maxX < minX {
			maxX = minX
		}
		if maxY < minY {
			maxY = minY
		}
		if newX < minX {
			newX = minX
		} else if newX > maxX {
			newX = maxX
		}
		if newY < minY {
			newY = minY
		} else if newY > maxY {
			newY = maxY
		}
	}
	return newX, newY
}

// computeSnapToEdge only magnetically snaps the Avatar when released within avatarSnapThreshold
// pixels of the left or right screen edge; anywhere else on the screen it stays right where dropped.
func computeSnapToEdge(curX, curY, curW, curH int, workArea application.Rect) (int, int, string, bool) {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return curX, curY, avatarDockRight, false
	}
	minX := workArea.X + avatarEdgeGap
	maxX := workArea.X + workArea.Width - curW - avatarEdgeGap
	if maxX < minX {
		maxX = minX
	}
	minY := workArea.Y + 8
	maxY := workArea.Y + workArea.Height - curH - 8
	if maxY < minY {
		maxY = minY
	}

	distLeft := curX - workArea.X
	distRight := (workArea.X + workArea.Width) - (curX + curW)
	centerX := curX + curW/2
	midX := workArea.X + workArea.Width/2

	dockSide := avatarDockRight
	if centerX < midX {
		dockSide = avatarDockLeft
	}

	targetX := curX
	snapped := false
	if distLeft <= avatarSnapThreshold && distLeft <= distRight {
		targetX = minX
		dockSide = avatarDockLeft
		snapped = true
	} else if distRight <= avatarSnapThreshold {
		targetX = maxX
		dockSide = avatarDockRight
		snapped = true
	} else {
		if targetX < minX {
			targetX = minX
		} else if targetX > maxX {
			targetX = maxX
		}
	}

	targetY := curY
	if targetY < minY {
		targetY = minY
	} else if targetY > maxY {
		targetY = maxY
	} else if targetY-minY <= avatarVertSnapGap {
		targetY = minY
	} else if maxY-targetY <= avatarVertSnapGap {
		targetY = maxY
	}
	return targetX, targetY, dockSide, snapped
}

func normalizeAvatarDisplayMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "mini", "compact", "corner", "small":
		return avatarDisplayMini
	case "hidden", "hide", "off", "none":
		return avatarDisplayHidden
	default:
		return avatarDisplayFullscreen
	}
}

func normalizeAvatarCorner(corner string) string {
	switch strings.ToLower(strings.TrimSpace(corner)) {
	case "bottom_left", "bottom-left", "bl", "left":
		return avatarCornerBottomLeft
	case "top_right", "top-right", "tr":
		return avatarCornerTopRight
	case "top_left", "top-left", "tl":
		return avatarCornerTopLeft
	default:
		return avatarCornerBottomRight
	}
}

func resolveMiniCornerBounds(workArea application.Rect, corner string) (int, int, int, int) {
	sz := avatarMiniWindowSize
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return 1280, 720, sz, sz
	}
	margin := avatarMiniEdgeMargin
	minX := workArea.X + margin
	maxX := workArea.X + workArea.Width - sz - margin
	if maxX < minX {
		maxX = minX
	}
	minY := workArea.Y + margin
	maxY := workArea.Y + workArea.Height - sz - margin
	if maxY < minY {
		maxY = minY
	}
	switch normalizeAvatarCorner(corner) {
	case avatarCornerBottomLeft:
		return minX, maxY, sz, sz
	case avatarCornerTopRight:
		return maxX, minY, sz, sz
	case avatarCornerTopLeft:
		return minX, minY, sz, sz
	default:
		return maxX, maxY, sz, sz
	}
}

// NoosphereAvatarService manages the frameless, transparent, always-on-top desktop
// Noosphere Avatar ("Jarvis") overlay window.
type NoosphereAvatarService struct {
	shell      *ShellService
	mu         sync.Mutex
	window     *application.WebviewWindow
	mode       string
	dockSide   string
	snapped    bool
	curSize    avatarWindowSize
	positioned bool

	// Explicit 3-state display mode ("fullscreen" | "mini" | "hidden") & corner preference.
	displayMode string
	miniCorner  string

	// Temporary auto-yield state while Agent desktop-control inspects or interacts with the desktop.
	yieldedForDesktop     bool
	wasVisibleBeforeYield bool
	modeBeforeYield       string
	yieldSeq              uint64
	yieldSafetyTimer      *time.Timer

	// Click-through full-screen Guide annotation overlay state.
	guideOverlayActive    bool
	wasVisibleBeforeGuide bool
	modeBeforeGuide       string

	// Optional test hooks overriding real window actions in unit tests.
	testIsVisibleFn    func() bool
	testHideFn         func()
	testRestoreFn      func()
	testApplyModeFn    func(mode, corner string)
}

func (a *NoosphereAvatarService) authorize(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return requireWindow(ctx, a.window)
}

func (a *NoosphereAvatarService) ensureWindowLocked() (*application.WebviewWindow, error) {
	if a.window != nil {
		return a.window, nil
	}
	if a.shell == nil || a.shell.app == nil {
		return nil, errors.New("desktop application not available")
	}
	bounds := a.resolveFullScreenBoundsLocked()
	opts := application.WebviewWindowOptions{
		Name:             "noosphere-avatar",
		Title:            "识海 · 全息化身",
		X:                bounds.X,
		Y:                bounds.Y,
		Width:            bounds.Width,
		Height:           bounds.Height,
		URL:              "/noosphere-avatar.html",
		Hidden:           true,
		Frameless:        true,
		AlwaysOnTop:      true,
		DisableResize:    true,
		BackgroundType:   application.BackgroundTypeTransparent,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		Windows: application.WindowsWindow{
			HiddenOnTaskbar:                   true,
			DisableFramelessWindowDecorations: true,
		},
	}
	applyPlatformCapsuleWindowOptions(&opts)
	win := a.shell.app.Window.NewWithOptions(opts)
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if a.shell.quitting == nil || !a.shell.quitting.Load() {
			e.Cancel()
			a.hide()
		}
	})
	a.window = win
	a.mode = avatarModeStage
	a.displayMode = avatarDisplayHidden
	a.dockSide = avatarDockRight
	a.snapped = false
	a.curSize = avatarWindowSize{Width: bounds.Width, Height: bounds.Height}
	return win, nil
}

func (a *NoosphereAvatarService) resolveScreenLocked() *application.Screen {
	var screen *application.Screen
	if a.shell != nil && a.shell.window != nil {
		if s, err := a.shell.window.GetScreen(); err == nil && s != nil {
			screen = s
		}
	}
	if screen == nil && a.window != nil {
		if s, err := a.window.GetScreen(); err == nil && s != nil {
			screen = s
		}
	}
	if screen == nil && a.shell != nil && a.shell.app != nil && a.shell.app.Screen != nil {
		screen = a.shell.app.Screen.GetPrimary()
	}
	return screen
}

func (a *NoosphereAvatarService) resolveWorkAreaLocked() application.Rect {
	if screen := a.resolveScreenLocked(); screen != nil {
		return screen.WorkArea
	}
	return application.Rect{}
}

func (a *NoosphereAvatarService) resolveFullScreenBoundsLocked() application.Rect {
	if screen := a.resolveScreenLocked(); screen != nil {
		if screen.Bounds.Width > 0 && screen.Bounds.Height > 0 {
			return screen.Bounds
		}
		if screen.WorkArea.Width > 0 && screen.WorkArea.Height > 0 {
			return screen.WorkArea
		}
	}
	return application.Rect{X: 0, Y: 0, Width: 1440, Height: 900}
}

func (a *NoosphereAvatarService) fitFullScreenLocked(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	bounds := a.resolveFullScreenBoundsLocked()
	win.SetBounds(bounds)
	a.curSize = avatarWindowSize{Width: bounds.Width, Height: bounds.Height}
	a.mode = avatarModeStage
	a.positioned = true
}

// prewarm creates the hidden holographic avatar window in the background so its WebSocket
// and TTS voice engine stay hot-standby without intruding on office work screens.
func (a *NoosphereAvatarService) prewarm() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := a.ensureWindowLocked()
	return err
}

func (a *NoosphereAvatarService) stopYieldTimerLocked() {
	if a.yieldSafetyTimer != nil {
		a.yieldSafetyTimer.Stop()
		a.yieldSafetyTimer = nil
	}
}

func (a *NoosphereAvatarService) clearYieldLocked() {
	a.stopYieldTimerLocked()
	a.yieldedForDesktop = false
	a.wasVisibleBeforeYield = false
	a.modeBeforeYield = ""
}

func (a *NoosphereAvatarService) fitMiniLocked(win *application.WebviewWindow, corner string) {
	if win == nil {
		return
	}
	normCorner := normalizeAvatarCorner(corner)
	workArea := a.resolveWorkAreaLocked()
	if workArea.Width <= 0 || workArea.Height <= 0 {
		workArea = a.resolveFullScreenBoundsLocked()
	}
	x, y, w, h := resolveMiniCornerBounds(workArea, normCorner)
	win.SetBounds(application.Rect{X: x, Y: y, Width: w, Height: h})
	a.curSize = avatarWindowSize{Width: w, Height: h}
	a.mode = avatarModeCompact
	a.miniCorner = normCorner
	if normCorner == avatarCornerBottomLeft || normCorner == avatarCornerTopLeft {
		a.dockSide = avatarDockLeft
	} else {
		a.dockSide = avatarDockRight
	}
	a.snapped = true
	a.positioned = true
}

func notifyAvatarVisibility(win *application.WebviewWindow, visible bool) {
	if win == nil {
		return
	}
	arg := "false"
	if visible {
		arg = "true"
	}
	win.ExecJS("window.__astrorderOnAvatarVisibility && window.__astrorderOnAvatarVisibility(" + arg + ")")
}

func (a *NoosphereAvatarService) windowVisibleLocked() bool {
	if a.testIsVisibleFn != nil {
		return a.testIsVisibleFn()
	}
	return a.window != nil && a.window.IsVisible()
}

func (a *NoosphereAvatarService) hideWindowLocked() {
	if a.testHideFn != nil {
		a.testHideFn()
		return
	}
	if a.window != nil {
		a.window.Hide()
	}
}

func (a *NoosphereAvatarService) restoreWindowFromYieldLocked(targetMode string) {
	if a.testRestoreFn != nil {
		a.testRestoreFn()
		return
	}
	if a.window == nil {
		return
	}
	if a.shell != nil {
		refreshScreensPlatform(a.shell.app)
	}
	if normalizeAvatarDisplayMode(targetMode) == avatarDisplayMini {
		a.fitMiniLocked(a.window, a.miniCorner)
		showAvatarWithoutStealingFocus(a.window)
		nudgeWebView2BoundsIfDirty(a.window)
		notifyAvatarVisibility(a.window, true)
		return
	}
	a.fitFullScreenLocked(a.window)
	showAvatarWithoutStealingFocus(a.window)
	nudgeWebView2BoundsIfDirty(a.window)
	notifyAvatarVisibility(a.window, true)
}

func (a *NoosphereAvatarService) setDisplayMode(mode, corner string) string {
	a.mu.Lock()
	defer a.mu.Unlock()

	normMode := normalizeAvatarDisplayMode(mode)
	if strings.TrimSpace(corner) != "" {
		a.miniCorner = normalizeAvatarCorner(corner)
	} else if a.miniCorner == "" {
		a.miniCorner = avatarCornerBottomRight
	}
	a.displayMode = normMode
	// Explicit display mode choice supersedes any temporary desktop-control yield or guide click-through.
	a.clearYieldLocked()
	if a.guideOverlayActive {
		a.guideOverlayActive = false
		setAvatarClickThrough(a.window, false)
	}

	if a.testApplyModeFn != nil {
		a.testApplyModeFn(normMode, a.miniCorner)
		return normMode
	}
	if normMode == avatarDisplayHidden {
		a.hideWindowLocked()
		return normMode
	}
	if a.shell != nil {
		refreshScreensPlatform(a.shell.app)
	}
	win, err := a.ensureWindowLocked()
	if err != nil || win == nil {
		return normMode
	}
	if normMode == avatarDisplayMini {
		a.fitMiniLocked(win, a.miniCorner)
		showAvatarWithoutStealingFocus(win)
		nudgeWebView2BoundsIfDirty(win)
		return normMode
	}
	a.fitFullScreenLocked(win)
	showAvatarWithoutStealingFocus(win)
	nudgeWebView2BoundsIfDirty(win)
	return normMode
}

// SetDisplayMode switches the desktop holographic avatar window between its three
// supported visual modes: "fullscreen", "mini" (floating corner orb), and "hidden".
func (a *NoosphereAvatarService) SetDisplayMode(ctx context.Context, mode string, corner string) (string, error) {
	if err := a.authorize(ctx); err != nil {
		return "", err
	}
	return a.setDisplayMode(mode, corner), nil
}

func (a *NoosphereAvatarService) beginDesktopYield(seq uint64, leaseMs int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	if seq > 0 && seq < a.yieldSeq {
		return a.yieldedForDesktop && a.wasVisibleBeforeYield
	}
	if seq > a.yieldSeq {
		a.yieldSeq = seq
	}

	if !a.yieldedForDesktop {
		visibleNow := a.windowVisibleLocked()
		if !visibleNow || a.displayMode == avatarDisplayHidden {
			// Avatar is already hidden; do not enter yield or later pop it up unexpectedly.
			return false
		}
		a.yieldedForDesktop = true
		a.wasVisibleBeforeYield = true
		if a.displayMode == "" {
			a.modeBeforeYield = avatarDisplayFullscreen
		} else {
			a.modeBeforeYield = a.displayMode
		}
		a.hideWindowLocked()
	}

	// Arm/refresh safety auto-restore timer so a dropped backend or WS never leaves the avatar stuck hidden.
	safetyMs := leaseMs
	if safetyMs <= 0 {
		safetyMs = 45000
	}
	if safetyMs < 2000 {
		safetyMs = 2000
	}
	if safetyMs > 90000 {
		safetyMs = 90000
	}
	safetyDur := time.Duration(safetyMs+5000) * time.Millisecond
	expectedSeq := a.yieldSeq
	a.stopYieldTimerLocked()
	a.yieldSafetyTimer = time.AfterFunc(safetyDur, func() {
		a.endDesktopYield(expectedSeq)
	})
	return true
}

func (a *NoosphereAvatarService) endDesktopYield(seq uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	if seq > 0 && seq < a.yieldSeq {
		return false
	}
	if seq > a.yieldSeq {
		a.yieldSeq = seq
	}
	if !a.yieldedForDesktop {
		a.stopYieldTimerLocked()
		return false
	}
	shouldRestore := a.wasVisibleBeforeYield && a.displayMode != avatarDisplayHidden
	restoreMode := a.modeBeforeYield
	if restoreMode == "" {
		restoreMode = a.displayMode
	}
	a.clearYieldLocked()
	if shouldRestore {
		a.restoreWindowFromYieldLocked(restoreMode)
		return true
	}
	return false
}

// BeginDesktopYield temporarily hides the visible holographic avatar window while Agent
// desktop-control is capturing or interacting with the desktop. Returns true when an
// active visible avatar was hidden (and will later auto-restore); returns false when the
// avatar was already hidden.
func (a *NoosphereAvatarService) BeginDesktopYield(ctx context.Context, seq uint64, leaseMs int) (bool, error) {
	if err := a.authorize(ctx); err != nil {
		return false, err
	}
	return a.beginDesktopYield(seq, leaseMs), nil
}

// EndDesktopYield smoothly restores the holographic avatar if it was temporarily hidden
// by BeginDesktopYield, preserving the foreground desktop app's keyboard focus.
func (a *NoosphereAvatarService) EndDesktopYield(ctx context.Context, seq uint64) (bool, error) {
	if err := a.authorize(ctx); err != nil {
		return false, err
	}
	return a.endDesktopYield(seq), nil
}

// SetGuideOverlayMode switches the frameless transparent window into a click-through
// full-screen visual guidance layer (active=true) or restores its previous state (active=false).
func (a *NoosphereAvatarService) SetGuideOverlayMode(ctx context.Context, active bool) (bool, error) {
	if err := a.authorize(ctx); err != nil {
		return false, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	if active {
		if !a.guideOverlayActive {
			a.wasVisibleBeforeGuide = a.windowVisibleLocked()
			a.modeBeforeGuide = a.displayMode
			if a.modeBeforeGuide == "" {
				a.modeBeforeGuide = avatarDisplayHidden
			}
		}
		a.guideOverlayActive = true
		if a.shell != nil {
			refreshScreensPlatform(a.shell.app)
		}
		win, err := a.ensureWindowLocked()
		if err != nil || win == nil {
			a.guideOverlayActive = false
			return false, err
		}
		a.fitFullScreenLocked(win)
		setAvatarClickThrough(win, true)
		showAvatarWithoutStealingFocus(win)
		nudgeWebView2BoundsIfDirty(win)
		return true, nil
	}

	if !a.guideOverlayActive {
		setAvatarClickThrough(a.window, false)
		return false, nil
	}
	a.guideOverlayActive = false
	prevVis := a.wasVisibleBeforeGuide
	prevMode := a.modeBeforeGuide
	setAvatarClickThrough(a.window, false)
	if a.window == nil {
		return false, nil
	}
	if !prevVis || prevMode == avatarDisplayHidden {
		a.hideWindowLocked()
		return false, nil
	}
	if prevMode == avatarDisplayMini {
		a.fitMiniLocked(a.window, a.miniCorner)
		showAvatarWithoutStealingFocus(a.window)
		nudgeWebView2BoundsIfDirty(a.window)
		return false, nil
	}
	a.fitFullScreenLocked(a.window)
	showAvatarWithoutStealingFocus(a.window)
	nudgeWebView2BoundsIfDirty(a.window)
	return false, nil
}

func (a *NoosphereAvatarService) show() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clearYieldLocked()
	a.guideOverlayActive = false
	a.displayMode = avatarDisplayFullscreen
	if a.shell != nil {
		refreshScreensPlatform(a.shell.app)
	}
	win, err := a.ensureWindowLocked()
	if err != nil {
		return err
	}
	setAvatarClickThrough(win, false)
	a.fitFullScreenLocked(win)
	win.SetAlwaysOnTop(true)
	win.Show()
	win.Focus()
	nudgeWebView2BoundsIfDirty(win)
	notifyAvatarVisibility(win, true)
	return nil
}

func (a *NoosphereAvatarService) onDisplayChanged() {
	a.mu.Lock()
	win := a.window
	if win == nil {
		a.mu.Unlock()
		return
	}
	switch {
	case a.displayMode == avatarDisplayMini:
		a.fitMiniLocked(win, a.miniCorner)
	case a.displayMode == avatarDisplayFullscreen || a.displayMode == "" || a.mode == avatarModeStage:
		a.fitFullScreenLocked(win)
	default:
		curX, curY := win.Position()
		curW, curH := a.curSize.Width, a.curSize.Height
		if curW <= 0 || curH <= 0 {
			curW, curH = win.Size()
		}
		workArea := toWindowRect(a.resolveWorkAreaLocked())
		if nx, ny, changed := clampFloatingWindowPos(curX, curY, curW, curH, workArea, avatarEdgeGap); changed {
			win.SetPosition(nx, ny)
		}
	}
	visible := a.windowVisibleLocked()
	a.mu.Unlock()
	if visible {
		nudgeWebView2Bounds(win)
	} else {
		markWindowDisplayDirty(win)
	}
}

// Summon reveals the full-screen centered holographic avatar (used when Bluetooth voice remote wakes it).
// While temporarily yielded for desktop-control, Summon avoids flashing the full-screen overlay over
// an in-flight screenshot/click (voice capture & TTS continue unobstructed in the background).
func (a *NoosphereAvatarService) Summon(ctx context.Context) error {
	if err := a.authorize(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	if a.yieldedForDesktop {
		// Ensure avatar restores cleanly as soon as desktop-control yields back.
		a.wasVisibleBeforeYield = true
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()
	return a.show()
}

func (a *NoosphereAvatarService) hide() {
	a.mu.Lock()
	a.clearYieldLocked()
	a.displayMode = avatarDisplayHidden
	win := a.window
	a.mu.Unlock()
	if win != nil {
		win.Hide()
		notifyAvatarVisibility(win, false)
	}
}

func (a *NoosphereAvatarService) isVisible() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.windowVisibleLocked()
}

func (a *NoosphereAvatarService) toggle() (bool, error) {
	if a.isVisible() {
		a.hide()
		return false, nil
	}
	if err := a.show(); err != nil {
		return false, err
	}
	return true, nil
}

// SetMode keeps the full-screen holographic stage fitted to the active display when in
// stage mode, or preserves legacy dynamic overlay resizing if explicitly requested.
func (a *NoosphereAvatarService) SetMode(ctx context.Context, mode string) error {
	if err := a.authorize(ctx); err != nil {
		return err
	}
	normMode, nextSize := avatarSizeForMode(mode)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.window == nil {
		return nil
	}
	if normMode == avatarModeStage {
		a.fitFullScreenLocked(a.window)
		return nil
	}
	if normMode == a.mode && a.curSize == nextSize {
		return nil
	}
	curX, curY := a.window.Position()
	curW, curH := a.curSize.Width, a.curSize.Height
	if curW <= 0 || curH <= 0 {
		curW, curH = a.window.Size()
	}
	workArea := a.resolveWorkAreaLocked()
	newX, newY := anchorForDockSide(a.dockSide, curX, curY, curW, curH, nextSize.Width, nextSize.Height, workArea)

	a.window.SetSize(nextSize.Width, nextSize.Height)
	a.window.SetPosition(newX, newY)
	a.mode = normMode
	a.curSize = nextSize
	return nil
}

// BeginDrag returns the window's current position and dock side so JS pointer drag tracks 1:1.
func (a *NoosphereAvatarService) BeginDrag(ctx context.Context) (AvatarPosition, error) {
	if err := a.authorize(ctx); err != nil {
		return AvatarPosition{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.window == nil {
		return AvatarPosition{DockSide: avatarDockRight}, nil
	}
	x, y := a.window.Position()
	return AvatarPosition{X: x, Y: y, DockSide: normalizeDockSide(a.dockSide), Snapped: a.snapped}, nil
}

// MoveTo moves the frameless Avatar window smoothly during pointer dragging.
func (a *NoosphereAvatarService) MoveTo(ctx context.Context, x, y int) error {
	if err := a.authorize(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.window == nil {
		return nil
	}
	a.window.SetPosition(x, y)
	return nil
}

// SnapToEdge magnetically snaps the Avatar only when released near the left or right screen
// edge; otherwise it keeps the Avatar right where dropped (clamped cleanly inside workArea).
func (a *NoosphereAvatarService) SnapToEdge(ctx context.Context) (AvatarPosition, error) {
	if err := a.authorize(ctx); err != nil {
		return AvatarPosition{}, err
	}
	a.mu.Lock()
	if a.window == nil {
		a.mu.Unlock()
		return AvatarPosition{DockSide: avatarDockRight}, nil
	}
	win := a.window
	curX, curY := win.Position()
	curW, curH := a.curSize.Width, a.curSize.Height
	if curW <= 0 || curH <= 0 {
		curW, curH = win.Size()
	}
	workArea := a.resolveWorkAreaLocked()
	targetX, targetY, dockSide, snapped := computeSnapToEdge(curX, curY, curW, curH, workArea)
	a.dockSide = dockSide
	a.snapped = snapped
	a.mu.Unlock()

	if snapped && (targetX != curX || targetY != curY) {
		const steps = 5
		for i := 1; i <= steps; i++ {
			t := float64(i) / float64(steps)
			ease := 1 - (1-t)*(1-t)*(1-t)
			nx := curX + int(float64(targetX-curX)*ease)
			ny := curY + int(float64(targetY-curY)*ease)
			win.SetPosition(nx, ny)
			if i < steps {
				time.Sleep(10 * time.Millisecond)
			}
		}
		win.SetPosition(targetX, targetY)
	} else if targetX != curX || targetY != curY {
		win.SetPosition(targetX, targetY)
	}
	return AvatarPosition{X: targetX, Y: targetY, DockSide: dockSide, Snapped: snapped}, nil
}

// GetDockSide returns the current horizontal screen edge ("left" | "right") the Avatar is docked to.
func (a *NoosphereAvatarService) GetDockSide(ctx context.Context) (string, error) {
	if err := a.authorize(ctx); err != nil {
		return avatarDockRight, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return normalizeDockSide(a.dockSide), nil
}

// FocusMain reveals the main Astrorder window and navigates to the requested route.
func (a *NoosphereAvatarService) FocusMain(ctx context.Context, path string) error {
	if err := a.authorize(ctx); err != nil {
		return err
	}
	if a.shell == nil {
		return errors.New("shell service unavailable")
	}
	return a.shell.FocusMain(path)
}

// BackendHost returns the local backend host:port so the Avatar window can open
// an authenticated WebSocket to /ws/v1/events with a short-lived ws-ticket.
func (a *NoosphereAvatarService) BackendHost(ctx context.Context) (string, error) {
	if err := a.authorize(ctx); err != nil {
		return "", err
	}
	if a.shell == nil || a.shell.config.Backend == nil {
		return "", nil
	}
	return a.shell.config.Backend.Host, nil
}

// Hide hides the Avatar overlay window (can be re-opened from system tray or Noosphere page).
func (a *NoosphereAvatarService) Hide(ctx context.Context) error {
	if err := a.authorize(ctx); err != nil {
		return err
	}
	a.hide()
	return nil
}

// IsVisible reports whether the native desktop Avatar overlay window is currently visible.
func (a *NoosphereAvatarService) IsVisible(ctx context.Context) (bool, error) {
	if err := a.authorize(ctx); err != nil {
		return false, err
	}
	return a.isVisible(), nil
}

// fetchNoosphereAvatarState queries backend concierge settings and defaults to
// disabled (false, false) whenever the workspace-noosphere-avatar plugin is off
// (HTTP 403), unreachable, or not explicitly opted-in.
func fetchNoosphereAvatarState(cfg Config, tokenProvider desktopTokenProvider) (pluginEnabled bool, avatarEnabled bool) {
	if cfg.Backend == nil {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.Backend.String(), "/")+"/api/v1/concierge/settings", nil)
	if err != nil {
		return false, false
	}
	if tokenProvider != nil {
		if tok, tokErr := tokenProvider(ctx); tokErr == nil && tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return false, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, false
	}
	var payload struct {
		AvatarEnabled *bool `json:"avatar_enabled"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return true, false
	}
	return true, payload.AvatarEnabled != nil && *payload.AvatarEnabled
}

// isNoosphereAvatarPluginEnabled reports whether the opt-in workspace-noosphere-avatar plugin is active.
func isNoosphereAvatarPluginEnabled(cfg Config, tokenProvider desktopTokenProvider) bool {
	pluginEnabled, _ := fetchNoosphereAvatarState(cfg, tokenProvider)
	return pluginEnabled
}

// shouldAutoShowAvatar checks backend concierge settings (defaulting to false so
// the opt-in Noosphere Avatar plugin never prewarms unless explicitly enabled).
func shouldAutoShowAvatar(cfg Config, tokenProvider desktopTokenProvider) bool {
	pluginEnabled, avatarEnabled := fetchNoosphereAvatarState(cfg, tokenProvider)
	return pluginEnabled && avatarEnabled
}
