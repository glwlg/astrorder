package main

import "testing"

func TestSelectBestAstrorderWindowPrefersNativeOverWails(t *testing.T) {
	// Even when Wails WebView appears first in Z-order and is visible while Native MyGo
	// is minimized/hidden in tray, the bridge must ALWAYS bring Native MyGo (Astrorder.exe) to front.
	candidates := []astrorderWindowCandidate{
		{
			Handle:  101,
			Title:   "星序",
			ExePath: `P:\DevApp\Astrorder\Astrorder-Wails.exe`,
			Visible: true,
			Iconic:  false,
		},
		{
			Handle:  102,
			Title:   "星序 · 设置",
			ExePath: `P:\DevApp\Astrorder\Astrorder.exe`,
			Visible: true,
		},
		{
			Handle:  103,
			Title:   "星序",
			ExePath: `P:\DevApp\Astrorder\Astrorder.exe`,
			Visible: false,
			Iconic:  true,
		},
	}

	chosen, ok := selectBestAstrorderWindow(candidates)
	if !ok {
		t.Fatal("expected a matching Astrorder window")
	}
	if chosen.Handle != 103 {
		t.Fatalf("selected handle=%d (%s), want native MyGo handle=103", chosen.Handle, chosen.ExePath)
	}
}

func TestSelectBestAstrorderWindowFallsBackToWailsWhenNativeAbsent(t *testing.T) {
	candidates := []astrorderWindowCandidate{
		{
			Handle:  201,
			Title:   "星序 · 快捷指挥",
			ExePath: `P:\DevApp\Astrorder\Astrorder.exe`,
			Visible: true,
		},
		{
			Handle:  202,
			Title:   "星序",
			ExePath: `P:\DevApp\Astrorder\Astrorder-Wails.exe`,
			Visible: true,
		},
	}

	chosen, ok := selectBestAstrorderWindow(candidates)
	if !ok {
		t.Fatal("expected fallback to Wails window when native main window is absent")
	}
	if chosen.Handle != 202 {
		t.Fatalf("selected handle=%d, want fallback handle=202", chosen.Handle)
	}
}

func TestSelectBestAstrorderWindowRejectsUnrelatedTitles(t *testing.T) {
	candidates := []astrorderWindowCandidate{
		{Handle: 301, Title: "星序 · 设置", ExePath: `P:\DevApp\Astrorder\Astrorder.exe`, Visible: true},
		{Handle: 302, Title: "Notepad", ExePath: `C:\Windows\notepad.exe`, Visible: true},
		{Handle: 0, Title: "星序", ExePath: `P:\DevApp\Astrorder\Astrorder.exe`, Visible: true},
	}
	if chosen, ok := selectBestAstrorderWindow(candidates); ok {
		t.Fatalf("expected no match, got %+v", chosen)
	}
}
