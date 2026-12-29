//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procMessageBoxW              = user32.NewProc("MessageBoxW")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetForegroundWin         = user32.NewProc("SetForegroundWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
	procQueryFullProcessImgNameW = kernel32.NewProc("QueryFullProcessImageNameW")
)

const (
	mbOK                    = 0x00000000
	mbIconError             = 0x00000010
	mbIconInformation       = 0x00000040
	swShow                  = 5
	swRestore               = 9
	processQueryLimitedInfo = 0x1000
)

func showInfoBox(title, body string) {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	bPtr, _ := syscall.UTF16PtrFromString(body)
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(bPtr)), uintptr(unsafe.Pointer(tPtr)), mbOK|mbIconInformation)
}

func showErrorBox(title, body string) {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	bPtr, _ := syscall.UTF16PtrFromString(body)
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(bPtr)), uintptr(unsafe.Pointer(tPtr)), mbOK|mbIconError)
}

func windowTitle(hwnd uintptr) string {
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if length == 0 || length > 256 {
		return ""
	}
	buf := make([]uint16, length+1)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func processExePathForWindow(hwnd uintptr) string {
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	hProc, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if hProc == 0 {
		return ""
	}
	defer procCloseHandle.Call(hProc)

	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImgNameW.Call(hProc, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || size == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:size])
}

func bringAstrorderToFront() {
	var candidates []astrorderWindowCandidate
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		title := windowTitle(hwnd)
		if !isAstrorderMainTitle(title) {
			return 1
		}
		visible, _, _ := procIsWindowVisible.Call(hwnd)
		iconic, _, _ := procIsIconic.Call(hwnd)
		candidates = append(candidates, astrorderWindowCandidate{
			Handle:  hwnd,
			Title:   title,
			ExePath: processExePathForWindow(hwnd),
			Visible: visible != 0,
			Iconic:  iconic != 0,
		})
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)

	chosen, ok := selectBestAstrorderWindow(candidates)
	if !ok {
		return
	}
	if !chosen.Visible {
		_, _, _ = procShowWindow.Call(chosen.Handle, swShow)
	}
	if chosen.Iconic {
		_, _, _ = procShowWindow.Call(chosen.Handle, swRestore)
	}
	_, _, _ = procSetForegroundWin.Call(chosen.Handle)
}
