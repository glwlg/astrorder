package main

import "testing"

func TestClampRestoredWindowRectShrinksOversizedWindow(t *testing.T) {
	// Window created at 4K @ 150% DPI (2160x1350 physical) moved onto 1920x1032 work area.
	cur := windowRect{X: 100, Y: 80, Width: 2160, Height: 1350}
	work := windowRect{X: 0, Y: 0, Width: 1920, Height: 1032}

	got, changed := clampRestoredWindowRect(cur, work, 960, 640)
	if !changed {
		t.Fatal("expected oversized window to be clamped")
	}
	want := windowRect{X: 0, Y: 0, Width: 1920, Height: 1032}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestClampRestoredWindowRectPullsOffScreenWindowIntoPrimaryWorkArea(t *testing.T) {
	// Secondary monitor on the right (x=3840) was unplugged; window must move back inside 1920x1032.
	cur := windowRect{X: 4100, Y: 200, Width: 1280, Height: 820}
	work := windowRect{X: 0, Y: 0, Width: 1920, Height: 1032}

	got, changed := clampRestoredWindowRect(cur, work, 960, 620)
	if !changed {
		t.Fatal("expected off-screen window to be pulled back into work area")
	}
	want := windowRect{X: 640, Y: 200, Width: 1280, Height: 820}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestClampRestoredWindowRectHandlesNegativeOriginMonitor(t *testing.T) {
	// Left-side secondary monitor with negative X coordinates.
	cur := windowRect{X: -2400, Y: -200, Width: 1200, Height: 800}
	work := windowRect{X: -1920, Y: 0, Width: 1920, Height: 1040}

	got, changed := clampRestoredWindowRect(cur, work, 640, 460)
	if !changed {
		t.Fatal("expected window outside negative-origin monitor to be clamped")
	}
	want := windowRect{X: -1920, Y: 0, Width: 1200, Height: 800}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestClampRestoredWindowRectNoOpWhenAlreadyInside(t *testing.T) {
	cur := windowRect{X: 120, Y: 60, Width: 1440, Height: 900}
	work := windowRect{X: 0, Y: 0, Width: 1920, Height: 1032}

	got, changed := clampRestoredWindowRect(cur, work, 960, 640)
	if changed {
		t.Fatalf("expected no-op, got changed=%v rect=%+v", changed, got)
	}
	if got != cur {
		t.Fatalf("got %+v, want %+v", got, cur)
	}
}

func TestNeedsMaximizedFrameRefitDetectsStaleDPIBorders(t *testing.T) {
	// Exact regression observed when switching 3840x2160@150% -> 1920x1080@100%:
	// client matches 1920x1032, but outer frame retains stale -11px (144 DPI) borders instead of -8px (96 DPI).
	work := windowRect{X: 0, Y: 0, Width: 1920, Height: 1032}
	staleWin := windowRect{X: -11, Y: -11, Width: 1942, Height: 1054}
	curClient := windowRect{X: 0, Y: 0, Width: 1920, Height: 1032}

	if !needsMaximizedFrameRefit(staleWin, curClient, work, 8, 8) {
		t.Fatal("expected stale 144-DPI maximized borders to require refit")
	}

	wantFrame := computeMaximizedFrameRect(work, 8, 8)
	if wantFrame != (windowRect{X: -8, Y: -8, Width: 1936, Height: 1048}) {
		t.Fatalf("unexpected computed maximized frame: %+v", wantFrame)
	}
	if needsMaximizedFrameRefit(wantFrame, curClient, work, 8, 8) {
		t.Fatal("expected correctly fitted maximized frame to not require refit")
	}
}

func TestNeedsMaximizedFrameRefitDetectsWrongClientArea(t *testing.T) {
	// Client rect is still 3840x2111 while live monitor work area is 1920x1032.
	work := windowRect{X: 0, Y: 0, Width: 1920, Height: 1032}
	curWin := windowRect{X: -8, Y: -8, Width: 1936, Height: 1048}
	curClient := windowRect{X: 0, Y: 0, Width: 2560, Height: 1392}

	if !needsMaximizedFrameRefit(curWin, curClient, work, 8, 8) {
		t.Fatal("expected mismatched client dimensions to require refit")
	}
}

func TestClampFloatingWindowPos(t *testing.T) {
	work := windowRect{X: 0, Y: 0, Width: 1920, Height: 1032}

	// Previously anchored near top-right of a 2560-wide logical display.
	nx, ny, changed := clampFloatingWindowPos(2112, 24, 420, 82, work, 16)
	if !changed {
		t.Fatal("expected off-screen floating capsule to be clamped")
	}
	if nx != 1920-420-16 || ny != 24 {
		t.Fatalf("got (%d, %d), want (%d, 24)", nx, ny, 1920-420-16)
	}

	// Already cleanly inside bounds -> no-op.
	nx2, ny2, changed2 := clampFloatingWindowPos(1484, 24, 420, 82, work, 16)
	if changed2 || nx2 != 1484 || ny2 != 24 {
		t.Fatalf("expected no-op, got (%d, %d, %v)", nx2, ny2, changed2)
	}
}
