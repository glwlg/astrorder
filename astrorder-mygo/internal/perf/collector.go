// Package perf collects cross-platform frame-time percentiles and process memory metrics
// for Astrorder MyGo's lightweight PerfHUD and diagnostics.
package perf

import (
	"fmt"
	"math"
	"runtime"
	"runtime/metrics"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultWindowCapacity   = 256
	jank16msThreshold       = 16.7
	severe50msThreshold     = 50.0
	defaultMemRefreshPeriod = time.Second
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

// Collector records rolling frame durations and samples process & Go runtime memory
// without ever triggering Stop-The-World pauses on the UI render thread.
type Collector struct {
	mu       sync.Mutex
	capacity int
	samples  []float64
	writeIdx int
	total    int
	jank16   int
	severe50 int
	maxMs    float64

	memMu           sync.RWMutex
	memSampling     atomic.Bool
	cachedHeapMB    float64
	cachedHeapInuse float64
	cachedWsMB      float64
	cachedPrivMB    float64
	cachedGoros     int
	memSampledAt    time.Time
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

// readGoHeapMetricsMB reads Go heap allocation and in-use bytes via lock-free
// runtime/metrics (zero Stop-The-World pauses, unlike runtime.ReadMemStats).
func readGoHeapMetricsMB() (heapAllocMB, heapInuseMB float64) {
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"},
	}
	metrics.Read(samples)
	var objects, unused uint64
	if samples[0].Value.Kind() == metrics.KindUint64 {
		objects = samples[0].Value.Uint64()
	}
	if samples[1].Value.Kind() == metrics.KindUint64 {
		unused = samples[1].Value.Uint64()
	}
	const mb = 1024.0 * 1024.0
	return float64(objects) / mb, float64(objects+unused) / mb
}

// SampleMemoryNow refreshes the cached Go heap, OS working set, and goroutine metrics.
// Safe to invoke from a background sampler goroutine; never triggers STW ReadMemStats.
func (c *Collector) SampleMemoryNow() {
	heapMB, heapInuseMB := readGoHeapMetricsMB()
	wsMB, privMB := readProcessMemoryMB()
	goros := runtime.NumGoroutine()
	if c == nil {
		return
	}
	c.memMu.Lock()
	c.cachedHeapMB = heapMB
	c.cachedHeapInuse = heapInuseMB
	c.cachedWsMB = wsMB
	c.cachedPrivMB = privMB
	c.cachedGoros = goros
	c.memSampledAt = time.Now()
	c.memMu.Unlock()
}

// triggerAsyncMemoryRefresh schedules at most one background goroutine to refresh
// OS/runtime memory metrics without blocking the UI thread.
func (c *Collector) triggerAsyncMemoryRefresh() {
	if c == nil || !c.memSampling.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer c.memSampling.Store(false)
		c.SampleMemoryNow()
	}()
}

func (c *Collector) frameStats() (total, jank16, severe50 int, p50, p95, maxMs float64) {
	var copySamples []float64
	if c != nil {
		c.mu.Lock()
		copySamples = append([]float64(nil), c.samples...)
		total = c.total
		jank16 = c.jank16
		severe50 = c.severe50
		maxMs = c.maxMs
		c.mu.Unlock()
	}
	var windowMax float64
	p50, p95, windowMax = percentiles(copySamples)
	if windowMax > maxMs {
		maxMs = windowMax
	}
	return total, jank16, severe50, p50, p95, maxMs
}

// FastSnapshot returns rolling frame percentiles alongside the latest cached memory
// metrics without ever executing OS memory syscalls or STW runtime calls on the caller's
// thread. Stale caches trigger a coalesced background refresh automatically.
func (c *Collector) FastSnapshot() Snapshot {
	total, jank16, severe50, p50, p95, maxMs := c.frameStats()
	var (
		heapMB, heapInuseMB, wsMB, privMB float64
		goros                             int
		sampledAt                         time.Time
	)
	if c != nil {
		c.memMu.RLock()
		heapMB = c.cachedHeapMB
		heapInuseMB = c.cachedHeapInuse
		wsMB = c.cachedWsMB
		privMB = c.cachedPrivMB
		goros = c.cachedGoros
		sampledAt = c.memSampledAt
		c.memMu.RUnlock()
		if sampledAt.IsZero() || time.Since(sampledAt) >= defaultMemRefreshPeriod {
			c.triggerAsyncMemoryRefresh()
		}
	}
	if goros == 0 {
		goros = runtime.NumGoroutine()
	}
	return Snapshot{
		FrameCount:    total,
		FrameP50Ms:    round1(p50),
		FrameP95Ms:    round1(p95),
		FrameMaxMs:    round1(maxMs),
		Jank16ms:      jank16,
		Severe50ms:    severe50,
		GoHeapMB:      round1(heapMB),
		GoHeapInuseMB: round1(heapInuseMB),
		WorkingSetMB:  round1(wsMB),
		PrivateMB:     round1(privMB),
		Goroutines:    goros,
		SampledAt:     time.Now(),
	}
}

// Snapshot returns rolling frame percentiles alongside live Go heap (via lock-free
// runtime/metrics), OS WorkingSet, and goroutine counts. Prefer calling from a
// background goroutine or diagnostics RPC; UI render paths should use FastSnapshot.
func (c *Collector) Snapshot() Snapshot {
	total, jank16, severe50, p50, p95, maxMs := c.frameStats()
	heapMB, heapInuseMB := readGoHeapMetricsMB()
	wsMB, privMB := readProcessMemoryMB()
	goros := runtime.NumGoroutine()
	now := time.Now()
	if c != nil {
		c.memMu.Lock()
		c.cachedHeapMB = heapMB
		c.cachedHeapInuse = heapInuseMB
		c.cachedWsMB = wsMB
		c.cachedPrivMB = privMB
		c.cachedGoros = goros
		c.memSampledAt = now
		c.memMu.Unlock()
	}

	return Snapshot{
		FrameCount:    total,
		FrameP50Ms:    round1(p50),
		FrameP95Ms:    round1(p95),
		FrameMaxMs:    round1(maxMs),
		Jank16ms:      jank16,
		Severe50ms:    severe50,
		GoHeapMB:      round1(heapMB),
		GoHeapInuseMB: round1(heapInuseMB),
		WorkingSetMB:  round1(wsMB),
		PrivateMB:     round1(privMB),
		Goroutines:    goros,
		SampledAt:     now,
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
