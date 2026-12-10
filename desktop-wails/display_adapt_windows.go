//go:build windows

package main

import (
	"math"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

const (
	wmWTSSessionChange   = 0x02B1
	wtsConsoleConnect    = 0x1
	wtsRemoteConnect     = 0x3
	wtsSessionUnlock     = 0x8
	notifyForThisSession = 0

	smCXSizeFrame    = 32
	smCYSizeFrame    = 33
	smCXPaddedBorder = 92
)

var (
	displayUser32                         = syscall.NewLazyDLL("user32.dll")
	displayIsIconic                       = displayUser32.NewProc("IsIconic")
	displayWtsapi32                       = syscall.NewLazyDLL("wtsapi32.dll")
	displayWTSRegisterSessionNotification = displayWtsapi32.NewProc("WTSRegisterSessionNotification")
)

type hwndDisplaySnapshot struct {
	monitor  windowRect
	workArea windowRect
	dpi      uint32
}

type hwndDisplayState struct {
	snap  hwndDisplaySnapshot
	valid bool
	dirty bool
}

var (
	displayStateMu       sync.Mutex
	hwndDisplayStates    = map[uintptr]hwndDisplayState{}
	hwndNudgeGens        = map[uintptr]uint64{}
	sessionNotifiedHwnds = map[uintptr]bool{}
)

func isDisplayAdaptTriggerMessage(msg uint32, wParam uintptr) (string, bool) {
	switch msg {
	case w32.WM_DISPLAYCHANGE:
		return "display_change", true
	case w32.WM_DPICHANGED:
		return "dpi_changed", true
	case w32.WM_SETTINGCHANGE:
		if wParam == w32.SPI_SETWORKAREA {
			return "work_area", true
		}
	case w32.WM_POWERBROADCAST:
		if wParam == w32.PBT_APMRESUMEAUTOMATIC || wParam == w32.PBT_APMRESUMESUSPEND {
			return "power_resume", true
		}
	case wmWTSSessionChange:
		if wParam == wtsConsoleConnect || wParam == wtsRemoteConnect || wParam == wtsSessionUnlock {
			return "session_reconnect", true
		}
	}
	return "", false
}

func isWindowIconic(hwnd uintptr) bool {
	if hwnd == 0 || displayIsIconic.Find() != nil {
		return false
	}
	r, _, _ := displayIsIconic.Call(hwnd)
	return r != 0
}

func getWindowDPI(hwnd uintptr) uint32 {
	if hwnd != 0 && w32.HasGetDpiForWindowFunc() {
		if dpi := uint32(w32.GetDpiForWindow(hwnd)); dpi > 0 {
			return dpi
		}
	}
	return 96
}

func getSystemMetricForDPI(index int, dpi uint32) int {
	if dpi > 0 {
		if val := w32.GetSystemMetricsForDpi(index, w32.UINT(dpi)); val > 0 {
			return val
		}
	}
	return w32.GetSystemMetrics(index)
}

func makeSizeLParam(width, height int) uintptr {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	return uintptr(uint16(width)) | (uintptr(uint16(height)) << 16)
}

func rectFromW32(r *w32.RECT) windowRect {
	if r == nil {
		return windowRect{}
	}
	return windowRect{
		X:      int(r.Left),
		Y:      int(r.Top),
		Width:  int(r.Right - r.Left),
		Height: int(r.Bottom - r.Top),
	}
}

func currentWindowDisplaySnapshot(hwnd uintptr) (hwndDisplaySnapshot, bool) {
	if hwnd == 0 {
		return hwndDisplaySnapshot{}, false
	}
	monInfo := w32.GetMonitorInfoForWindow(hwnd)
	if monInfo == nil {
		return hwndDisplaySnapshot{}, false
	}
	return hwndDisplaySnapshot{
		monitor:  rectFromW32(&monInfo.RcMonitor),
		workArea: rectFromW32(&monInfo.RcWork),
		dpi:      getWindowDPI(hwnd),
	}, true
}

func registerSessionNotificationsPlatform(win *application.WebviewWindow) {
	if win == nil || displayWTSRegisterSessionNotification.Find() != nil {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd == 0 {
		return
	}
	displayStateMu.Lock()
	if sessionNotifiedHwnds[hwnd] {
		displayStateMu.Unlock()
		return
	}
	sessionNotifiedHwnds[hwnd] = true
	displayStateMu.Unlock()
	r, _, _ := displayWTSRegisterSessionNotification.Call(hwnd, notifyForThisSession)
	if r == 0 {
		displayStateMu.Lock()
		delete(sessionNotifiedHwnds, hwnd)
		displayStateMu.Unlock()
	}
}

func refreshScreensPlatform(app *application.App) {
	if app == nil || app.Screen == nil {
		return
	}
	allScreens, err := w32.GetAllScreens()
	if err != nil || len(allScreens) == 0 {
		return
	}
	screens := make([]*application.Screen, 0, len(allScreens))
	for _, screen := range allScreens {
		if screen == nil {
			continue
		}
		x := int(screen.MONITORINFOEX.RcMonitor.Left)
		y := int(screen.MONITORINFOEX.RcMonitor.Top)
		width := int(screen.MONITORINFOEX.RcMonitor.Right) - x
		height := int(screen.MONITORINFOEX.RcMonitor.Bottom) - y
		workArea := application.Rect{
			X:      int(screen.MONITORINFOEX.RcWork.Left),
			Y:      int(screen.MONITORINFOEX.RcWork.Top),
			Width:  int(screen.MONITORINFOEX.RcWork.Right - screen.MONITORINFOEX.RcWork.Left),
			Height: int(screen.MONITORINFOEX.RcWork.Bottom - screen.MONITORINFOEX.RcWork.Top),
		}
		screens = append(screens, &application.Screen{
			ID:               strconv.Itoa(int(screen.HMonitor)),
			Name:             windows.UTF16ToString(screen.MONITORINFOEX.SzDevice[:]),
			X:                x,
			Y:                y,
			Size:             application.Size{Width: width, Height: height},
			Bounds:           application.Rect{X: x, Y: y, Width: width, Height: height},
			PhysicalBounds:   application.Rect{X: x, Y: y, Width: width, Height: height},
			WorkArea:         workArea,
			PhysicalWorkArea: workArea,
			IsPrimary:        screen.IsPrimary,
			ScaleFactor:      screen.ScaleFactor,
			Rotation:         0,
		})
	}
	if len(screens) > 0 {
		_ = app.Screen.LayoutScreens(screens)
	}
}

func forgetWindowDisplayState(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd == 0 {
		return
	}
	displayStateMu.Lock()
	delete(hwndDisplayStates, hwnd)
	delete(hwndNudgeGens, hwnd)
	delete(sessionNotifiedHwnds, hwnd)
	displayStateMu.Unlock()
}

func markWindowDisplayDirty(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd == 0 {
		return
	}
	displayStateMu.Lock()
	st := hwndDisplayStates[hwnd]
	st.dirty = true
	hwndDisplayStates[hwnd] = st
	displayStateMu.Unlock()
}

// nudgeWebView2Bounds forces WebView2 to re-query its monitor/position and
// flush Blink's SynchronizeVisualProperties with a real 1px bounds delta
// (cw-1 -> cw), without un-maximizing or visibly flickering the host window.
func nudgeWebView2Bounds(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd == 0 || !w32.IsWindowVisible(hwnd) || isWindowIconic(hwnd) {
		return
	}
	client := w32.GetClientRect(hwnd)
	if client == nil {
		return
	}
	cw := int(client.Right - client.Left)
	ch := int(client.Bottom - client.Top)
	if cw <= 16 || ch <= 16 {
		return
	}

	displayStateMu.Lock()
	gen := hwndNudgeGens[hwnd] + 1
	hwndNudgeGens[hwnd] = gen
	displayStateMu.Unlock()

	sizeType := uintptr(w32.SIZE_RESTORED)
	if w32.IsZoomed(hwnd) {
		sizeType = uintptr(w32.SIZE_MAXIMIZED)
	}
	w32.PostMessage(hwnd, w32.WM_MOVE, 0, 0)
	w32.PostMessage(hwnd, w32.WM_SIZE, sizeType, makeSizeLParam(cw-1, ch))

	time.AfterFunc(45*time.Millisecond, func() {
		application.InvokeAsync(func() {
			displayStateMu.Lock()
			latest := hwndNudgeGens[hwnd]
			displayStateMu.Unlock()
			if latest != gen {
				return
			}
			if !w32.IsWindowVisible(hwnd) || isWindowIconic(hwnd) {
				return
			}
			fresh := w32.GetClientRect(hwnd)
			if fresh == nil {
				return
			}
			fw := int(fresh.Right - fresh.Left)
			fh := int(fresh.Bottom - fresh.Top)
			if fw <= 16 || fh <= 16 {
				return
			}
			finalType := uintptr(w32.SIZE_RESTORED)
			if w32.IsZoomed(hwnd) {
				finalType = uintptr(w32.SIZE_MAXIMIZED)
			}
			w32.PostMessage(hwnd, w32.WM_SIZE, finalType, makeSizeLParam(fw, fh))
			win.ExecJS("window.dispatchEvent(new Event('resize'))")
		})
	})
}

func nudgeWebView2BoundsIfDirty(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd == 0 || !w32.IsWindowVisible(hwnd) || isWindowIconic(hwnd) {
		return
	}
	snap, ok := currentWindowDisplaySnapshot(hwnd)
	if !ok {
		return
	}
	displayStateMu.Lock()
	st := hwndDisplayStates[hwnd]
	needs := st.dirty || (st.valid && st.snap != snap)
	hwndDisplayStates[hwnd] = hwndDisplayState{snap: snap, valid: true, dirty: false}
	displayStateMu.Unlock()
	if needs {
		nudgeWebView2Bounds(win)
	}
}

func adaptStandardWindowPlatform(_ *application.App, win *application.WebviewWindow, minW, minH int, forceNudge bool) {
	if win == nil {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd == 0 {
		return
	}
	if isWindowIconic(hwnd) {
		if forceNudge {
			markWindowDisplayDirty(win)
		}
		return
	}
	snap, ok := currentWindowDisplaySnapshot(hwnd)
	if !ok {
		return
	}
	visible := w32.IsWindowVisible(hwnd)
	workArea := snap.workArea
	dpi := snap.dpi
	refitted := false

	if w32.IsZoomed(hwnd) {
		borderX := getSystemMetricForDPI(smCXSizeFrame, dpi) + getSystemMetricForDPI(smCXPaddedBorder, dpi)
		borderY := getSystemMetricForDPI(smCYSizeFrame, dpi) + getSystemMetricForDPI(smCXPaddedBorder, dpi)
		curWin := rectFromW32(w32.GetWindowRect(hwnd))
		curClient := rectFromW32(w32.GetClientRect(hwnd))
		if needsMaximizedFrameRefit(curWin, curClient, workArea, borderX, borderY) {
			target := computeMaximizedFrameRect(workArea, borderX, borderY)
			w32.SetWindowPos(
				hwnd,
				0,
				target.X,
				target.Y,
				target.Width,
				target.Height,
				w32.SWP_NOZORDER|w32.SWP_NOACTIVATE|w32.SWP_FRAMECHANGED,
			)
			refitted = true
		}
	} else {
		curWin := rectFromW32(w32.GetWindowRect(hwnd))
		scale := float64(dpi) / 96.0
		scaledMinW := int(math.Round(float64(minW) * scale))
		scaledMinH := int(math.Round(float64(minH) * scale))
		if target, changed := clampRestoredWindowRect(curWin, workArea, scaledMinW, scaledMinH); changed {
			w32.SetWindowPos(
				hwnd,
				0,
				target.X,
				target.Y,
				target.Width,
				target.Height,
				w32.SWP_NOZORDER|w32.SWP_NOACTIVATE|w32.SWP_FRAMECHANGED,
			)
			refitted = true
		}
	}

	if !visible {
		if forceNudge || refitted {
			markWindowDisplayDirty(win)
		}
		return
	}

	displayStateMu.Lock()
	st := hwndDisplayStates[hwnd]
	needsNudge := forceNudge || refitted || st.dirty || (st.valid && st.snap != snap)
	hwndDisplayStates[hwnd] = hwndDisplayState{snap: snap, valid: true, dirty: false}
	displayStateMu.Unlock()

	if needsNudge {
		nudgeWebView2Bounds(win)
		if w32.IsZoomed(hwnd) {
			win.ExecJS("window.dispatchEvent(new CustomEvent('astrorder:window-state',{detail:{maximized:true}}))")
		}
	}
}
