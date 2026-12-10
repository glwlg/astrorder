//go:build windows

package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/w32"
)

func TestIsDisplayAdaptTriggerMessage(t *testing.T) {
	cases := []struct {
		name   string
		msg    uint32
		wParam uintptr
		want   bool
	}{
		{"WM_DISPLAYCHANGE", w32.WM_DISPLAYCHANGE, 0, true},
		{"WM_DPICHANGED", w32.WM_DPICHANGED, 0, true},
		{"WM_SETTINGCHANGE SPI_SETWORKAREA", w32.WM_SETTINGCHANGE, w32.SPI_SETWORKAREA, true},
		{"WM_SETTINGCHANGE other", w32.WM_SETTINGCHANGE, 0x0014, false},
		{"WM_POWERBROADCAST resume automatic", w32.WM_POWERBROADCAST, w32.PBT_APMRESUMEAUTOMATIC, true},
		{"WM_POWERBROADCAST resume suspend", w32.WM_POWERBROADCAST, w32.PBT_APMRESUMESUSPEND, true},
		{"WM_POWERBROADCAST suspend", w32.WM_POWERBROADCAST, w32.PBT_APMSUSPEND, false},
		{"WM_WTSSESSION_CHANGE console connect", wmWTSSessionChange, wtsConsoleConnect, true},
		{"WM_WTSSESSION_CHANGE remote connect", wmWTSSessionChange, wtsRemoteConnect, true},
		{"WM_WTSSESSION_CHANGE session unlock", wmWTSSessionChange, wtsSessionUnlock, true},
		{"WM_WTSSESSION_CHANGE session lock", wmWTSSessionChange, 0x7, false},
		{"WM_MOUSEMOVE ignored", w32.WM_MOUSEMOVE, 0, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, got := isDisplayAdaptTriggerMessage(tc.msg, tc.wParam)
			if got != tc.want {
				t.Fatalf("msg=0x%x wParam=0x%x: got (%q, %v), want %v", tc.msg, tc.wParam, reason, got, tc.want)
			}
		})
	}
}

func TestWndProcInterceptorNotifiesDisplayChangeWithoutSwallowingMessage(t *testing.T) {
	options, err := desktopWindowsOptions(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var gotReasons []string
	setDisplayChangeHandler(func(reason string) {
		gotReasons = append(gotReasons, reason)
	})
	defer setDisplayChangeHandler(nil)

	if _, handled := options.WndProcInterceptor(0, w32.WM_DISPLAYCHANGE, 0, 0); handled {
		t.Fatal("WM_DISPLAYCHANGE must not be swallowed so Wails ScreenManager still runs")
	}
	if _, handled := options.WndProcInterceptor(0, w32.WM_DPICHANGED, 0, 0); handled {
		t.Fatal("WM_DPICHANGED must not be swallowed")
	}
	if _, handled := options.WndProcInterceptor(0, w32.WM_SETTINGCHANGE, w32.SPI_SETWORKAREA, 0); handled {
		t.Fatal("WM_SETTINGCHANGE(SPI_SETWORKAREA) must not be swallowed")
	}

	if len(gotReasons) != 3 {
		t.Fatalf("expected 3 display change callbacks, got %d (%v)", len(gotReasons), gotReasons)
	}
}
