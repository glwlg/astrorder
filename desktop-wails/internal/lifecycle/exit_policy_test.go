package lifecycle

import "testing"

func TestIsClassicSecondaryBinary(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{`P:\DevApp\Astrorder\Astrorder-Wails.exe`, true},
		{`C:\Users\luwei\AppData\Local\Programs\Astrorder\astrorder-wails.exe`, true},
		{`/Applications/Astrorder.app/Contents/MacOS/Astrorder-Wails`, true},
		{`P:\DevApp\Astrorder\Astrorder-Legacy.exe`, true},
		{`/opt/astrorder/Astrorder-Legacy`, true},
		{`P:\DevApp\Astrorder\Astrorder.exe`, false},
		{`/Applications/Astrorder.app/Contents/MacOS/Astrorder`, false},
		{`desktop-wails/bin/astrorder-desktop-dev.exe`, false},
		{``, false},
	}
	for _, tc := range cases {
		if got := IsClassicSecondaryBinary(tc.path); got != tc.want {
			t.Errorf("IsClassicSecondaryBinary(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestDecideExitActionClassicSecondaryNeverStopsBigKernel(t *testing.T) {
	probeCalls := 0
	probe := func() bool {
		probeCalls++
		return false
	}

	for _, exe := range []string{
		`P:\DevApp\Astrorder\Astrorder-Wails.exe`,
		`C:\Program Files\Astrorder\ASTRORDER-WAILS.EXE`,
		`/Applications/Astrorder.app/Contents/MacOS/Astrorder-Wails`,
		`P:\DevApp\Astrorder\Astrorder-Legacy.exe`,
	} {
		dec := DecideExitAction(exe, probe)
		if dec.StopAppKernel {
			t.Fatalf("exe=%q: StopAppKernel = true, want false (must never stop shared big kernel in classic secondary mode)", exe)
		}
		if dec.Reason != "classic_secondary_binary" {
			t.Fatalf("exe=%q: Reason = %q, want classic_secondary_binary", exe, dec.Reason)
		}
	}
	if probeCalls != 0 {
		t.Fatalf("expected classic secondary check to short-circuit without invoking peer probe, got %d calls", probeCalls)
	}
}

func TestDecideExitActionNativePeerAlivePreservesBigKernel(t *testing.T) {
	dec := DecideExitAction(`P:\DevApp\Astrorder\Astrorder.exe`, func() bool { return true })
	if dec.StopAppKernel {
		t.Fatalf("StopAppKernel = true when native Astrorder.exe peer is running; want false")
	}
	if dec.Reason != "native_peer_running" {
		t.Fatalf("Reason = %q, want native_peer_running", dec.Reason)
	}

	decEmpty := DecideExitAction("", func() bool { return true })
	if decEmpty.StopAppKernel || decEmpty.Reason != "native_peer_running" {
		t.Fatalf("unexpected decision for empty exe with live peer: %+v", decEmpty)
	}
}

func TestDecideExitActionStandaloneFallbackStopsBigKernel(t *testing.T) {
	dec := DecideExitAction(`P:\DevApp\Astrorder\Astrorder.exe`, func() bool { return false })
	if !dec.StopAppKernel {
		t.Fatalf("StopAppKernel = false in standalone mode with no native peer; want true")
	}
	if dec.Reason != "standalone_primary" {
		t.Fatalf("Reason = %q, want standalone_primary", dec.Reason)
	}

	decNilProbe := DecideExitAction(`P:\DevApp\Astrorder\Astrorder.exe`, nil)
	if !decNilProbe.StopAppKernel {
		t.Fatalf("StopAppKernel = false with nil probe in standalone mode; want true")
	}
}

func TestTrayExitMenuLabelAndStartupGuard(t *testing.T) {
	if got := TrayExitMenuLabel(`P:\DevApp\Astrorder\Astrorder-Wails.exe`); got != ClassicSecondaryTrayExitLabel {
		t.Fatalf("classic label = %q, want %q", got, ClassicSecondaryTrayExitLabel)
	}
	if got := TrayExitMenuLabel(`P:\DevApp\Astrorder\Astrorder.exe`); got != DefaultTrayExitLabel {
		t.Fatalf("default label = %q, want %q", got, DefaultTrayExitLabel)
	}

	if ShouldManageAppVersionOnStartup(`P:\DevApp\Astrorder\Astrorder-Wails.exe`, func() bool { return false }) {
		t.Fatal("classic secondary binary must not restart shared app-server on startup")
	}
	if ShouldManageAppVersionOnStartup(`P:\DevApp\Astrorder\Astrorder.exe`, func() bool { return true }) {
		t.Fatal("Wails must not restart shared app-server when native peer is running")
	}
	if !ShouldManageAppVersionOnStartup(`P:\DevApp\Astrorder\Astrorder.exe`, func() bool { return false }) {
		t.Fatal("standalone primary Wails should retain startup version check")
	}
}
