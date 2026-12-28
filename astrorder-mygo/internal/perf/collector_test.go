package perf

import (
	"strings"
	"testing"
	"time"
)

func TestCollectorPercentilesAndHUD(t *testing.T) {
	c := NewCollector(8)
	durations := []time.Duration{
		2 * time.Millisecond,
		4 * time.Millisecond,
		6 * time.Millisecond,
		8 * time.Millisecond,
		10 * time.Millisecond,
		20 * time.Millisecond, // jank >= 16.7ms
		60 * time.Millisecond, // severe >= 50ms
	}
	for _, d := range durations {
		c.RecordFrame(d)
	}
	snap := c.Snapshot()
	if snap.FrameCount != 7 {
		t.Fatalf("FrameCount = %d, want 7", snap.FrameCount)
	}
	if snap.FrameP50Ms != 8.0 || snap.FrameP95Ms != 60.0 || snap.FrameMaxMs != 60.0 {
		t.Fatalf("unexpected percentiles: %+v", snap)
	}
	if snap.Jank16ms != 2 || snap.Severe50ms != 1 {
		t.Fatalf("unexpected jank counts: jank16=%d severe50=%d", snap.Jank16ms, snap.Severe50ms)
	}
	if snap.Goroutines <= 0 || snap.GoHeapMB < 0 {
		t.Fatalf("unexpected runtime stats: %+v", snap)
	}
	hud := snap.FormatHUD()
	if !strings.Contains(hud, "P50 8.0ms") || !strings.Contains(hud, "P95 60.0ms") {
		t.Fatalf("unexpected FormatHUD: %q", hud)
	}

	c.Reset()
	after := c.Snapshot()
	if after.FrameCount != 0 || after.FrameMaxMs != 0 {
		t.Fatalf("Reset did not clear metrics: %+v", after)
	}
}
