// Package perf collects cross-platform frame-time percentiles and process memory metrics
// for Astrorder MyGo's lightweight PerfHUD and diagnostics.
package perf

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"
	"time"
)

const (
	defaultWindowCapacity = 256
	jank16msThreshold     = 16.7
	severe50msThreshold   = 50.0
)

// Snapshot is an immutable point-in-time performance reading.
type Snapshot struct {
	FrameCount    int       `json:"frame_count"`
	FrameP50Ms    float64   `json:"frame_p50_ms"`
	FrameP95Ms    float64   `json:"frame_p95_ms"`
	FrameMaxMs    float64   `json:"frame_max_ms"`
	Jank16ms      int       `json:"jank_16ms"`
	Severe50ms    int       `json:"severe_50ms"`
	GoHeapMB      float64   `json:"go_heap_mb"`
	GoHeapInuseMB float64   `json:"go_heap_inuse_mb"`
	WorkingSetMB  float64   `json:"working_set_mb"`
	PrivateMB     float64   `json:"private_mb"`
	Goroutines    int       `json:"goroutines"`
	SampledAt     time.Time `json:"sampled_at"`
}

// Collector records rolling frame durations and samples process & Go runtime memory.
type Collector struct {
	mu       sync.Mutex
	capacity int
	samples  []float64
	writeIdx int
	total    int
	jank16   int
	severe50 int
	maxMs    float64
}

// NewCollector creates a rolling performance collector with the given sample window size
// (defaults to 256 frames when capacity <= 0).
func NewCollector(capacity int) *Collector {
	if capacity <= 0 {
		capacity = defaultWindowCapacity
	}
	return &Collector{
		capacity: capacity,
		samples:  make([]float64, 0, capacity),
	}
}

// RecordFrame records a rendered frame's CPU/present duration.
func (c *Collector) RecordFrame(d time.Duration) {
	if c == nil || d < 0 {
		return
	}
	ms := float64(d.Microseconds()) / 1000.0
	if math.IsNaN(ms) || math.IsInf(ms, 0) {
		return
	}
	c.mu.Lock()
	c.total++
	if ms >= jank16msThreshold {
		c.jank16++
	}
	if ms >= severe50msThreshold {
		c.severe50++
	}
	if ms > c.maxMs {
		c.maxMs = ms
	}
	if len(c.samples) < c.capacity {
		c.samples = append(c.samples, ms)
	} else {
		c.samples[c.writeIdx] = ms
		c.writeIdx = (c.writeIdx + 1) % c.capacity
	}
	c.mu.Unlock()
}

// Reset clears accumulated frame samples and counters.
func (c *Collector) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.samples = c.samples[:0]
	c.writeIdx = 0
	c.total = 0
	c.jank16 = 0
	c.severe50 = 0
	c.maxMs = 0
	c.mu.Unlock()
}

// Snapshot returns rolling frame percentiles alongside live Go heap, OS WorkingSet, and goroutine counts.
func (c *Collector) Snapshot() Snapshot {
	var copySamples []float64
	var total, jank16, severe50 int
	var maxMs float64

	if c != nil {
		c.mu.Lock()
		copySamples = append([]float64(nil), c.samples...)
		total = c.total
		jank16 = c.jank16
		severe50 = c.severe50
		maxMs = c.maxMs
		c.mu.Unlock()
	}

	p50, p95, windowMax := percentiles(copySamples)
	if windowMax > maxMs {
		maxMs = windowMax
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	const mb = 1024.0 * 1024.0
	wsMB, privMB := readProcessMemoryMB()

	return Snapshot{
		FrameCount:    total,
		FrameP50Ms:    round1(p50),
		FrameP95Ms:    round1(p95),
		FrameMaxMs:    round1(maxMs),
		Jank16ms:      jank16,
		Severe50ms:    severe50,
		GoHeapMB:      round1(float64(ms.HeapAlloc) / mb),
		GoHeapInuseMB: round1(float64(ms.HeapInuse) / mb),
		WorkingSetMB:  round1(wsMB),
		PrivateMB:     round1(privMB),
		Goroutines:    runtime.NumGoroutine(),
		SampledAt:     time.Now(),
	}
}

// FormatHUD formats a compact one-line string suitable for the Braun LCD PerfHUD strip.
func (s Snapshot) FormatHUD() string {
	if s.WorkingSetMB > 0 {
		return fmt.Sprintf("P50 %.1fms · P95 %.1fms · Max %.1fms · Heap %.1fMB · WS %.1fMB · %dG",
			s.FrameP50Ms, s.FrameP95Ms, s.FrameMaxMs, s.GoHeapMB, s.WorkingSetMB, s.Goroutines)
	}
	return fmt.Sprintf("P50 %.1fms · P95 %.1fms · Max %.1fms · Heap %.1fMB · %dG",
		s.FrameP50Ms, s.FrameP95Ms, s.FrameMaxMs, s.GoHeapMB, s.Goroutines)
}

func percentiles(samples []float64) (p50, p95, maxVal float64) {
	if len(samples) == 0 {
		return 0, 0, 0
	}
	sorted := append([]float64(nil), samples...)
	slices.Sort(sorted)
	p50 = sorted[percentileIndex(len(sorted), 0.50)]
	p95 = sorted[percentileIndex(len(sorted), 0.95)]
	maxVal = sorted[len(sorted)-1]
	return p50, p95, maxVal
}

func percentileIndex(n int, q float64) int {
	if n <= 1 {
		return 0
	}
	idx := int(math.Ceil(q*float64(n))) - 1
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
