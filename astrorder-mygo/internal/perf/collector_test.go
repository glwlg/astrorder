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

func TestWave3FastSnapshotNonSTWConcurrent(t *testing.T) {
	c := NewCollector(16)
	c.RecordFrame(4 * time.Millisecond)
	c.RecordFrame(12 * time.Millisecond)

	// Explicit memory sample via runtime/metrics populates cached GoHeapMB cleanly.
	c.SampleMemoryNow()
	fast := c.FastSnapshot()
	if fast.FrameCount != 2 || fast.Goroutines <= 0 || fast.GoHeapMB <= 0 {
		t.Fatalf("expected valid FastSnapshot after SampleMemoryNow, got %+v", fast)
	}

	// Concurrent FastSnapshot + RecordFrame + Snapshot must be race-free.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 40; i++ {
			c.RecordFrame(time.Duration(i%10+1) * time.Millisecond)
			_ = c.Snapshot()
		}
	}()
	for i := 0; i < 40; i++ {
		_ = c.FastSnapshot()
	}
	<-done
}
