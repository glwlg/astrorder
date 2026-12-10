package main

import (
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type windowRect struct {
	X      int
	Y      int
	Width  int
	Height int
}

func toWindowRect(r application.Rect) windowRect {
	return windowRect{
		X:      r.X,
		Y:      r.Y,
		Width:  r.Width,
		Height: r.Height,
	}
}

func intAbs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// clampRestoredWindowRect keeps a non-maximized window sized to fit inside
// workArea and positioned so its title bar and controls remain reachable after
// a resolution drop, DPI change, or secondary monitor disconnect.
func clampRestoredWindowRect(cur, workArea windowRect, minW, minH int) (windowRect, bool) {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return cur, false
	}
	next := cur
	if next.Width <= 0 {
		fallbackW := minW
		if fallbackW <= 0 {
			fallbackW = 960
		}
		next.Width = min(fallbackW, workArea.Width)
	} else if next.Width > workArea.Width {
		next.Width = workArea.Width
	}
	if next.Height <= 0 {
		fallbackH := minH
		if fallbackH <= 0 {
			fallbackH = 640
		}
		next.Height = min(fallbackH, workArea.Height)
	} else if next.Height > workArea.Height {
		next.Height = workArea.Height
	}

	maxX := workArea.X + workArea.Width - next.Width
	if next.X > maxX {
		next.X = maxX
	}
	if next.X < workArea.X {
		next.X = workArea.X
	}

	maxY := workArea.Y + workArea.Height - next.Height
	if next.Y > maxY {
		next.Y = maxY
	}
	if next.Y < workArea.Y {
		next.Y = workArea.Y
	}

	return next, next != cur
}

// computeMaximizedFrameRect returns the expected outer Win32 window frame for a
// maximized frameless window whose client area matches workArea with resize
// frame borders (borderX, borderY) hanging outside the work area.
func computeMaximizedFrameRect(workArea windowRect, borderX, borderY int) windowRect {
	if borderX < 0 {
		borderX = 0
	}
	if borderY < 0 {
		borderY = 0
	}
	return windowRect{
		X:      workArea.X - borderX,
		Y:      workArea.Y - borderY,
		Width:  workArea.Width + borderX*2,
		Height: workArea.Height + borderY*2,
	}
}

// needsMaximizedFrameRefit detects stale DPI frame borders (e.g. -11px from
// 150% DPI remaining after switching to 100% DPI where borders are -8px) or a
// client area that no longer matches the monitor's live work area.
func needsMaximizedFrameRefit(curWin, curClient, workArea windowRect, borderX, borderY int) bool {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return false
	}
	if curClient.Width != workArea.Width || curClient.Height != workArea.Height {
		return true
	}
	want := computeMaximizedFrameRect(workArea, borderX, borderY)
	if intAbs(curWin.X-want.X) > 1 || intAbs(curWin.Y-want.Y) > 1 {
		return true
	}
	if intAbs(curWin.Width-want.Width) > 2 || intAbs(curWin.Height-want.Height) > 2 {
		return true
	}
	return false
}

// clampFloatingWindowPos keeps a fixed-size floating capsule/overlay within
// workArea with at least margin pixels of breathing room where possible.
func clampFloatingWindowPos(curX, curY, width, height int, workArea windowRect, margin int) (int, int, bool) {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return curX, curY, false
	}
	if margin < 0 {
		margin = 0
	}
	minX := workArea.X + margin
	maxX := workArea.X + workArea.Width - width - margin
	if maxX < minX {
		minX = workArea.X
		maxX = max(workArea.X, workArea.X+workArea.Width-width)
	}
	minY := workArea.Y + margin
	maxY := workArea.Y + workArea.Height - height - margin
	if maxY < minY {
		minY = workArea.Y
		maxY = max(workArea.Y, workArea.Y+workArea.Height-height)
	}

	nx, ny := curX, curY
	if nx < minX {
		nx = minX
	} else if nx > maxX {
		nx = maxX
	}
	if ny < minY {
		ny = minY
	} else if ny > maxY {
		ny = maxY
	}
	return nx, ny, nx != curX || ny != curY
}

type standardWindowSpec struct {
	shell *ShellService
	minW  int
	minH  int
}

var (
	displayChangeHandlerMu sync.RWMutex
	displayChangeHandler   func(reason string)

	standardWindowSpecsMu sync.RWMutex
	standardWindowSpecs   = map[*application.WebviewWindow]standardWindowSpec{}
)

func setDisplayChangeHandler(fn func(reason string)) {
	displayChangeHandlerMu.Lock()
	displayChangeHandler = fn
	displayChangeHandlerMu.Unlock()
}

func notifyDisplayChange(reason string) {
	displayChangeHandlerMu.RLock()
	fn := displayChangeHandler
	displayChangeHandlerMu.RUnlock()
	if fn != nil {
		fn(reason)
	}
}

func registerStandardWindow(shell *ShellService, win *application.WebviewWindow, minW, minH int) {
	if win == nil {
		return
	}
	standardWindowSpecsMu.Lock()
	standardWindowSpecs[win] = standardWindowSpec{shell: shell, minW: minW, minH: minH}
	standardWindowSpecsMu.Unlock()
}

func unregisterStandardWindow(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	standardWindowSpecsMu.Lock()
	delete(standardWindowSpecs, win)
	standardWindowSpecsMu.Unlock()
	forgetWindowDisplayState(win)
}

func lookupStandardWindowSpec(win *application.WebviewWindow) (standardWindowSpec, bool) {
	standardWindowSpecsMu.RLock()
	spec, ok := standardWindowSpecs[win]
	standardWindowSpecsMu.RUnlock()
	return spec, ok
}

func bindWindowDisplayEvents(shell *ShellService, win *application.WebviewWindow, minW, minH int) {
	if win == nil {
		return
	}
	registerStandardWindow(shell, win, minW, minH)
	win.OnWindowEvent(events.Common.WindowDPIChanged, func(_ *application.WindowEvent) {
		if shell != nil {
			shell.scheduleDisplayAdapt("window_dpi_changed")
		}
	})
	win.OnWindowEvent(events.Common.WindowShow, func(_ *application.WindowEvent) {
		scheduleWindowRevealAdapt(win)
	})
	win.OnWindowEvent(events.Common.WindowUnMinimise, func(_ *application.WindowEvent) {
		scheduleWindowRevealAdapt(win)
	})
}

func scheduleWindowRevealAdapt(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	spec, ok := lookupStandardWindowSpec(win)
	minW, minH := 640, 460
	var app *application.App
	if ok {
		minW, minH = spec.minW, spec.minH
		if spec.shell != nil {
			app = spec.shell.app
		}
	}
	time.AfterFunc(60*time.Millisecond, func() {
		if ok && spec.shell != nil && spec.shell.quitting != nil && spec.shell.quitting.Load() {
			return
		}
		application.InvokeAsync(func() {
			refreshScreensPlatform(app)
			adaptStandardWindowPlatform(app, win, minW, minH, false)
		})
	})
}

// scheduleDisplayAdapt debounces multi-pass window and WebView2 adaptation
// after any display resolution, DPI scale, monitor topology, work-area,
// sleep/wake, or remote-desktop session change.
func (s *ShellService) scheduleDisplayAdapt(_ string) {
	if s == nil {
		return
	}
	if s.quitting != nil && s.quitting.Load() {
		return
	}
	s.displayMu.Lock()
	defer s.displayMu.Unlock()
	if s.displayTimerFast != nil {
		s.displayTimerFast.Stop()
	}
	if s.displayTimerSettle != nil {
		s.displayTimerSettle.Stop()
	}
	s.displayTimerFast = time.AfterFunc(180*time.Millisecond, func() {
		if s.quitting != nil && s.quitting.Load() {
			return
		}
		application.InvokeAsync(func() {
			s.adaptAllWindowsForDisplayChange(true)
		})
	})
	s.displayTimerSettle = time.AfterFunc(650*time.Millisecond, func() {
		if s.quitting != nil && s.quitting.Load() {
			return
		}
		application.InvokeAsync(func() {
			s.adaptAllWindowsForDisplayChange(true)
		})
	})
}

func (s *ShellService) adaptAllWindowsForDisplayChange(forceNudge bool) {
	if s == nil {
		return
	}
	if s.quitting != nil && s.quitting.Load() {
		return
	}

	// Refresh Wails's ScreenManager cache from live OS monitors first so
	// WM_NCCALCSIZE, DipToPhysicalRect, and overlay bounds all see current data.
	refreshScreensPlatform(s.app)

	if s.window != nil {
		adaptStandardWindowPlatform(s.app, s.window, 960, 640, forceNudge)
	}

	s.settingsMu.Lock()
	settingsWin := s.settingsWindow
	s.settingsMu.Unlock()
	if settingsWin != nil {
		adaptStandardWindowPlatform(s.app, settingsWin, 960, 620, forceNudge)
	}

	s.popupMu.Lock()
	popups := make([]*application.WebviewWindow, 0, len(s.popupWindows))
	for _, win := range s.popupWindows {
		if win != nil {
			popups = append(popups, win)
		}
	}
	s.popupMu.Unlock()
	for _, win := range popups {
		adaptStandardWindowPlatform(s.app, win, minPopupWidth, minPopupHeight, forceNudge)
	}

	if s.preview != nil {
		s.preview.onDisplayChanged()
	}
	if s.noosphereAvatar != nil {
		s.noosphereAvatar.onDisplayChanged()
	}
	if s.meetingCapsule != nil {
		s.meetingCapsule.onDisplayChanged()
	}
	if s.statistics != nil {
		s.statistics.invalidateBounds()
	}
	if s.webAI != nil {
		s.webAI.invalidateBounds()
	}
}
