package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestAvatarSizeForMode(t *testing.T) {
	cases := []struct {
		in       string
		wantMode string
		minW     int
		minH     int
	}{
		{"", avatarModeCompact, 100, 100},
		{"stage", avatarModeStage, 1200, 720},
		{"compact", avatarModeCompact, 100, 100},
		{"toast", avatarModeToast, 400, 140},
		{"decision", avatarModeDecision, 400, 220},
		{"drawer", avatarModeDrawer, 400, 500},
		{"unknown", avatarModeCompact, 100, 100},
	}
	for _, tc := range cases {
		mode, sz := avatarSizeForMode(tc.in)
		if mode != tc.wantMode {
			t.Errorf("avatarSizeForMode(%q) mode = %q, want %q", tc.in, mode, tc.wantMode)
		}
		if sz.Width < tc.minW || sz.Height < tc.minH {
			t.Errorf("avatarSizeForMode(%q) size = %+v, want >= (%d,%d)", tc.in, sz, tc.minW, tc.minH)
		}
	}
}

func TestAnchorForDockSideAndMagneticSnap(t *testing.T) {
	workArea := application.Rect{X: 0, Y: 0, Width: 1920, Height: 1040}

	// 1. Right-docked: expanding from compact (132x136) -> drawer (436x596) anchors bottom-right
	newX, newY := anchorForDockSide(avatarDockRight, 1782, 880, 132, 136, 436, 596, workArea)
	if newX+436 != 1782+132 {
		t.Fatalf("expected right edge anchored at %d, got %d", 1782+132, newX+436)
	}
	if newY+596 != 880+136 {
		t.Fatalf("expected bottom edge anchored at %d, got %d", 880+136, newY+596)
	}
	backX, backY := anchorForDockSide(avatarDockRight, newX, newY, 436, 596, 132, 136, workArea)
	if backX != 1782 || backY != 880 {
		t.Fatalf("expected exact right round-trip (1782, 880), got (%d, %d)", backX, backY)
	}

	// 2. Left-docked: expanding from compact at left edge (6, 880) -> drawer keeps left edge x=6!
	lx, ly := anchorForDockSide(avatarDockLeft, 6, 880, 132, 136, 436, 596, workArea)
	if lx != 6 || ly+596 != 880+136 {
		t.Fatalf("expected left-anchored expansion (x=6, bottom=1016), got (%d, bottom=%d)", lx, ly+596)
	}

	// 3. Proximity-only magnetic snap:
	//    - Free middle position (500, 400): stays put, snapped=false!
	mx, my, mSide, mSnap := computeSnapToEdge(500, 400, 132, 136, workArea)
	if mSnap || mx != 500 || my != 400 || mSide != avatarDockLeft {
		t.Fatalf("expected middle drop to stay at (500, 400, left, snapped=false), got (%d, %d, %q, %v)", mx, my, mSide, mSnap)
	}
	//    - Near left edge (48 <= 72): snaps magnetically to left edge x=6!
	sxL, syL, sideL, snapL := computeSnapToEdge(48, 400, 132, 136, workArea)
	if !snapL || sideL != avatarDockLeft || sxL != avatarEdgeGap || syL != 400 {
		t.Fatalf("expected left snap (6, 400, left, true), got (%d, %d, %q, %v)", sxL, syL, sideL, snapL)
	}
	//    - Near right edge (1920 - 132 - 40 = 1748): snaps magnetically to right edge!
	sxR, syR, sideR, snapR := computeSnapToEdge(1748, -40, 132, 136, workArea)
	if !snapR || sideR != avatarDockRight || sxR != 1920-132-avatarEdgeGap || syR != 8 {
		t.Fatalf("expected right snap + top clamp, got (%d, %d, %q, %v)", sxR, syR, sideR, snapR)
	}
}

func TestShouldAutoShowAvatarRespectsOptInPluginGate(t *testing.T) {
	// 1. Nil backend defaults to false (never prewarm when unconfigured).
	if shouldAutoShowAvatar(Config{}, nil) {
		t.Fatalf("expected shouldAutoShowAvatar=false when backend is nil")
	}

	// 2. HTTP 403 (workspace-noosphere-avatar disabled by default) -> false.
	srv403 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"detail":"插件已停用","plugin_id":"workspace-noosphere-avatar"}`))
	}))
	defer srv403.Close()
	u403, _ := url.Parse(srv403.URL)
	if shouldAutoShowAvatar(Config{Backend: u403}, nil) || isNoosphereAvatarPluginEnabled(Config{Backend: u403}, nil) {
		t.Fatalf("expected disabled avatar plugin (403) to return false")
	}

	// 3. HTTP 200 with avatar_enabled=true -> true.
	srv200 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"avatar_enabled":true}`))
	}))
	defer srv200.Close()
	u200, _ := url.Parse(srv200.URL)
	if !isNoosphereAvatarPluginEnabled(Config{Backend: u200}, nil) || !shouldAutoShowAvatar(Config{Backend: u200}, nil) {
		t.Fatalf("expected enabled avatar plugin with avatar_enabled=true to return true")
	}
}

func TestNoosphereAvatarDesktopYieldLifecycle(t *testing.T) {
	visible := true
	hideCalls := 0
	restoreCalls := 0

	svc := &NoosphereAvatarService{
		testIsVisibleFn: func() bool { return visible },
		testHideFn: func() {
			visible = false
			hideCalls++
		},
		testRestoreFn: func() {
			visible = true
			restoreCalls++
		},
	}

	// 1. Visible avatar hides once on BeginDesktopYield and ignores duplicate renewals without re-hiding.
	if !svc.beginDesktopYield(1, 10000) {
		t.Fatalf("expected beginDesktopYield=true when avatar is visible")
	}
	if visible || hideCalls != 1 {
		t.Fatalf("expected visible=false and hideCalls=1, got visible=%v hideCalls=%d", visible, hideCalls)
	}
	if !svc.beginDesktopYield(2, 10000) {
		t.Fatalf("expected renewal beginDesktopYield=true")
	}
	if hideCalls != 1 {
		t.Fatalf("expected no duplicate hide on lease renewal, got hideCalls=%d", hideCalls)
	}

	// Stale out-of-order end seq=1 is ignored while seq=2 is active.
	if svc.endDesktopYield(1) {
		t.Fatalf("expected stale endDesktopYield(1) to be ignored")
	}
	if visible || restoreCalls != 0 {
		t.Fatalf("expected avatar to remain hidden after stale end seq")
	}

	// Matching/newer end seq=3 restores the avatar cleanly.
	if !svc.endDesktopYield(3) {
		t.Fatalf("expected endDesktopYield(3)=true")
	}
	if !visible || restoreCalls != 1 {
		t.Fatalf("expected visible=true and restoreCalls=1, got visible=%v restoreCalls=%d", visible, restoreCalls)
	}

	// 2. Already-hidden avatar must NOT enter yield or pop open when desktop-control ends.
	visible = false
	if svc.beginDesktopYield(4, 10000) {
		t.Fatalf("expected beginDesktopYield=false when avatar is already hidden")
	}
	if svc.endDesktopYield(5) {
		t.Fatalf("expected endDesktopYield=false when avatar was hidden beforehand")
	}
	if visible || restoreCalls != 1 {
		t.Fatalf("expected already-hidden avatar to stay hidden, got visible=%v restoreCalls=%d", visible, restoreCalls)
	}

	// 3. Explicit user hide during yield cancels auto-restore.
	visible = true
	if !svc.beginDesktopYield(6, 10000) {
		t.Fatalf("expected beginDesktopYield(6)=true")
	}
	svc.hide()
	if svc.endDesktopYield(7) {
		t.Fatalf("expected explicit user hide to prevent later auto-restore")
	}
	if visible || restoreCalls != 1 {
		t.Fatalf("expected dismissed avatar to remain hidden, got visible=%v restoreCalls=%d", visible, restoreCalls)
	}

	// 4. Explicit SetDisplayMode("hidden") during yield cancels auto-restore, and mini corner bounds resolve cleanly.
	var appliedMode, appliedCorner string
	svc.testApplyModeFn = func(mode, corner string) {
		appliedMode, appliedCorner = mode, corner
		visible = mode != avatarDisplayHidden
	}
	visible = true
	svc.displayMode = avatarDisplayFullscreen
	if !svc.beginDesktopYield(8, 10000) {
		t.Fatalf("expected beginDesktopYield(8)=true")
	}
	if got := svc.setDisplayMode("hidden", ""); got != avatarDisplayHidden || appliedMode != avatarDisplayHidden {
		t.Fatalf("expected setDisplayMode(hidden), got %q/%q", got, appliedMode)
	}
	if svc.endDesktopYield(9) {
		t.Fatalf("expected explicit hidden mode to supersede yield restore")
	}
	if got := svc.setDisplayMode("mini", "bottom_left"); got != avatarDisplayMini || appliedCorner != avatarCornerBottomLeft {
		t.Fatalf("expected mini bottom_left, got mode=%q corner=%q", got, appliedCorner)
	}

	wa := application.Rect{X: 0, Y: 0, Width: 1920, Height: 1040}
	xBR, yBR, wBR, hBR := resolveMiniCornerBounds(wa, "bottom_right")
	if wBR != avatarMiniWindowSize || hBR != avatarMiniWindowSize || xBR != 1920-avatarMiniWindowSize-avatarMiniEdgeMargin || yBR != 1040-avatarMiniWindowSize-avatarMiniEdgeMargin {
		t.Fatalf("unexpected bottom_right mini bounds: (%d,%d %dx%d)", xBR, yBR, wBR, hBR)
	}
	xTL, yTL, _, _ := resolveMiniCornerBounds(wa, "top_left")
	if xTL != avatarMiniEdgeMargin || yTL != avatarMiniEdgeMargin {
		t.Fatalf("unexpected top_left mini bounds: (%d,%d)", xTL, yTL)
	}
}

func TestNoosphereAvatarMicVisibilityGuardsPresent(t *testing.T) {
	raw, err := embedded.ReadFile("assets/noosphere-avatar.html")
	if err != nil {
		t.Fatalf("read embedded noosphere-avatar.html: %v", err)
	}
	html := string(raw)
	for _, needle := range []string{
		"isNativeWindowVisible",
		"svc.IsVisible",
		"micSessionGen",
		"micStarting",
		"startMicVisibilityWatchdog",
		"__astrorderOnAvatarVisibility",
		"meeting_silent",
	} {
		if !containsString(html, needle) {
			t.Fatalf("embedded noosphere-avatar.html missing mic lifecycle guard %q", needle)
		}
	}

	binding, err := embedded.ReadFile("assets/bindings/astrorder.dev/desktop/noosphereavatarservice.js")
	if err != nil {
		t.Fatalf("read embedded noosphereavatarservice.js: %v", err)
	}
	if !containsString(string(binding), "main.NoosphereAvatarService.IsVisible") {
		t.Fatalf("embedded noosphereavatarservice.js missing IsVisible binding")
	}
}

func containsString(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && func() bool {
		for i := 0; i <= len(haystack)-len(needle); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	}())
}
