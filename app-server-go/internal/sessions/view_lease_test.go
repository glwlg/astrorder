package sessions

import (
	"testing"
	"time"
)

func TestViewLeaseExpiryAndRenewal(t *testing.T) {
	var v viewLeases
	now := time.Unix(1000, 0)
	if v.active("a::s", now) {
		t.Fatal("unexpected lease")
	}
	v.touch("a::s", now)
	if !v.active("a::s", now.Add(time.Minute)) {
		t.Fatal("view expired too early")
	}
	if v.active("b::s", now) {
		t.Fatal("lease crossed agent boundary")
	}
	v.touch("a::s", now.Add(time.Minute))
	if !v.active("a::s", now.Add(100*time.Second)) {
		t.Fatal("renewal lost")
	}
	if v.active("a::s", now.Add(150*time.Second)) {
		t.Fatal("expired lease is active")
	}
	v.touch("b::s", now.Add(151*time.Second))
	if len(v.until) != 1 {
		t.Fatal("expired leases were not reclaimed")
	}
}

func TestViewLeasesTracksCrossDeviceViewers(t *testing.T) {
	var v viewLeases
	now := time.Unix(2000, 0)
	v.touchWithDevice("codex::s1", now, true, "dev-desktop", "电脑星序桌面", "性能优化")
	v.touchWithDevice("agy::s2", now.Add(10*time.Second), false, "dev-iphone", "iPhone 星序", "移动端改造")

	viewers := v.activeViewers(now.Add(20 * time.Second))
	if len(viewers) != 2 {
		t.Fatalf("expected 2 active viewers, got %d", len(viewers))
	}
	// Most recently touched device appears first.
	if viewers[0].ClientID != "dev-iphone" || viewers[0].SessionTitle != "移动端改造" || viewers[0].IsLocal {
		t.Fatalf("unexpected first viewer: %+v", viewers[0])
	}
	if viewers[1].ClientID != "dev-desktop" || !viewers[1].IsLocal {
		t.Fatalf("unexpected second viewer: %+v", viewers[1])
	}

	// Desktop expires after 90s while iPhone stays alive until +100s.
	after := v.activeViewers(now.Add(95 * time.Second))
	if len(after) != 1 || after[0].ClientID != "dev-iphone" {
		t.Fatalf("expected only iphone viewer alive, got %+v", after)
	}
}
