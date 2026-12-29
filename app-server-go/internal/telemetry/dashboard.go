package telemetry

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDashboardHours   = 24
	minDashboardHours       = 1
	maxDashboardHours       = 168
	maxClientPerfReadBytes  = 8 * 1024 * 1024  // bounded 8 MB tail per client-perf JSONL file
	maxAppLogReadBytes      = 16 * 1024 * 1024 // bounded 16 MB tail of app.log
	maxSingleLogLineBytes   = 512 * 1024       // guard against pathological lines
	maxRouteDurationSamples = 1024
	topAPILimit             = 10
	domBloatThreshold       = 8000
	inpPoorThresholdMs      = 200.0
)

// DashboardResponse is the aggregated self-diagnostic payload for GET /api/v1/telemetry/client-perf/dashboard.
type DashboardResponse struct {
	GeneratedAt      string               `json:"generated_at"`
	WindowHours      int                  `json:"window_hours"`
	WindowStart      string               `json:"window_start"`
	WindowEnd        string               `json:"window_end"`
	SampleCount      int                  `json:"sample_count"`
	ClientCount      int                  `json:"client_count"`
	ActiveHours      float64              `json:"active_hours"`
	Health           HealthSummary        `json:"health"`
	Loaf             LoafMetrics          `json:"loaf"`
	INP              INPMetrics           `json:"inp"`
	Heap             HeapMetrics          `json:"heap"`
	DOM              DOMMetrics           `json:"dom"`
	SessionSwitches  SessionSwitchMetrics `json:"session_switches"`
	NativeUI         *NativeUIMetrics     `json:"native_ui,omitempty"`
	API              APIMetrics           `json:"api"`
	Trend            []TrendPoint         `json:"trend"`
	ServerRuntime    map[string]any       `json:"server_runtime"`
	Sources          DashboardSources     `json:"sources"`
	MarkdownSnapshot string               `json:"markdown_snapshot"`
}

// HealthSummary describes overall health grade and concrete threshold violations.
type HealthSummary struct {
	Grade   string         `json:"grade"` // healthy | warning | degraded
	Reasons []HealthReason `json:"reasons"`
}

// HealthReason explains one triggered health threshold.
type HealthReason struct {
	Code      string `json:"code"`
	Severity  string `json:"severity"` // warning | degraded
	Metric    string `json:"metric"`
	Value     string `json:"value"`
	Threshold string `json:"threshold"`
	Message   string `json:"message"`
}

// LoafMetrics summarizes Long Animation Frame jank.
type LoafMetrics struct {
	Count              int     `json:"count"`
	PerHour            float64 `json:"per_hour"`
	BlockingSecPerHour float64 `json:"blocking_sec_per_hour"`
	BlockingTotalSec   float64 `json:"blocking_total_sec"`
	MaxMs              float64 `json:"max_ms"`
	BlockingMaxMs      float64 `json:"blocking_max_ms"`
}

// INPMetrics summarizes Interaction to Next Paint latency.
type INPMetrics struct {
	P50Ms       float64 `json:"p50_ms"`
	P95Ms       float64 `json:"p95_ms"`
	MaxMs       float64 `json:"max_ms"`
	PoorCount   int     `json:"poor_count"`
	SlowCount   int     `json:"slow_count"`
	SampleCount int     `json:"sample_count"`
}

// HeapMetrics summarizes browser JS Heap usage in MB.
type HeapMetrics struct {
	P50MB       float64 `json:"p50_mb"`
	P95MB       float64 `json:"p95_mb"`
	MaxMB       float64 `json:"max_mb"`
	SampleCount int     `json:"sample_count"`
}

// DOMMetrics summarizes DOM node counts and bloat samples (> 8,000 nodes).
type DOMMetrics struct {
	P50           int `json:"p50"`
	P95           int `json:"p95"`
	Max           int `json:"max"`
	Over8kSamples int `json:"over_8k_samples"`
	SampleCount   int `json:"sample_count"`
}

// SessionSwitchMetrics summarizes session switching latency.
type SessionSwitchMetrics struct {
	Count int     `json:"count"`
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	MaxMs float64 `json:"max_ms"`
}

// NativeWindowStat summarizes frame/render/memory metrics for one native desktop window.
type NativeWindowStat struct {
	Window          string  `json:"window"`
	Samples         int     `json:"samples"`
	RepaintedFrames int     `json:"repainted_frames"`
	PartialFrames   int     `json:"partial_frames"`
	Jank16msCount   int     `json:"jank_16ms_count"`
	Severe50msCount int     `json:"severe_50ms_count"`
	JankRatePct     float64 `json:"jank_rate_pct"`
	FrameP50Ms      float64 `json:"frame_p50_ms"`
	FrameP95Ms      float64 `json:"frame_p95_ms"`
	FrameMaxMs      float64 `json:"frame_max_ms"`
	RenderCount     int     `json:"render_count"`
	RenderP95Ms     float64 `json:"render_p95_ms"`
	RenderMaxMs     float64 `json:"render_max_ms"`
	StreamFlushes   int     `json:"stream_flushes"`
	WorkingSetP95MB float64 `json:"working_set_p95_mb"`
	WorkingSetMaxMB float64 `json:"working_set_max_mb"`
}

// NativeUIMetrics summarizes GPU frame, render, and OS memory metrics across native desktop windows.
type NativeUIMetrics struct {
	SampleCount     int                `json:"sample_count"`
	RepaintedFrames int                `json:"repainted_frames"`
	PartialFrames   int                `json:"partial_frames"`
	Jank16msCount   int                `json:"jank_16ms_count"`
	Severe50msCount int                `json:"severe_50ms_count"`
	JankRatePct     float64            `json:"jank_rate_pct"`
	FrameP50Ms      float64            `json:"frame_p50_ms"`
	FrameP95Ms      float64            `json:"frame_p95_ms"`
	FrameMaxMs      float64            `json:"frame_max_ms"`
	RenderCount     int                `json:"render_count"`
	RenderP95Ms     float64            `json:"render_p95_ms"`
	RenderMaxMs     float64            `json:"render_max_ms"`
	StreamFlushes   int                `json:"stream_flushes"`
	WorkingSetP95MB float64            `json:"working_set_p95_mb"`
	WorkingSetMaxMB float64            `json:"working_set_max_mb"`
	PrivateP95MB    float64            `json:"private_p95_mb"`
	PrivateMaxMB    float64            `json:"private_max_mb"`
	GoHeapP95MB     float64            `json:"go_heap_p95_mb"`
	GoHeapMaxMB     float64            `json:"go_heap_max_mb"`
	Windows         []NativeWindowStat `json:"windows,omitempty"`
}

// APIMetrics summarizes API frequency, latency, and error counts across sources.
type APIMetrics struct {
	Source          string         `json:"source"` // app_log | client_perf | hybrid | none
	AppLogAvailable bool           `json:"app_log_available"`
	TotalRequests   int            `json:"total_requests"`
	TotalErrors     int            `json:"total_errors"`
	Total5xx        int            `json:"total_5xx"`
	TopByFrequency  []EndpointStat `json:"top_by_frequency"`
	TopByP95        []EndpointStat `json:"top_by_p95"`
	TopBy5xx        []EndpointStat `json:"top_by_5xx"`
}

// EndpointStat describes one normalized API route's aggregated volume, latency, and errors.
type EndpointStat struct {
	Route      string  `json:"route"`
	Count      int     `json:"count"`
	ErrorCount int     `json:"error_count"`
	Count5xx   int     `json:"count_5xx"`
	P50Ms      float64 `json:"p50_ms"`
	P95Ms      float64 `json:"p95_ms"`
	MaxMs      float64 `json:"max_ms"`
	AvgKB      float64 `json:"avg_kb"`
	Source     string  `json:"source"`
}

// TrendPoint holds one time-bucketed slice for lightweight SVG charts.
type TrendPoint struct {
	BucketStart    string  `json:"bucket_start"`
	Label          string  `json:"label"`
	Samples        int     `json:"samples"`
	LoafCount      int     `json:"loaf_count"`
	LoafBlockingMs float64 `json:"loaf_blocking_ms"`
	InpMaxMs       float64 `json:"inp_max_ms"`
	HeapMaxMB      float64 `json:"heap_max_mb"`
	DomMax         int     `json:"dom_max"`
	ApiRequests    int     `json:"api_requests"`
	Api5xx         int     `json:"api_5xx"`
}

// DashboardSources reports which local files contributed to the dashboard snapshot.
type DashboardSources struct {
	TelemetryDir          string `json:"telemetry_dir,omitempty"`
	AppLogPath            string `json:"app_log_path,omitempty"`
	AppLogAvailable       bool   `json:"app_log_available"`
	ClientPerfLinesParsed int    `json:"client_perf_lines_parsed"`
	AppLogLinesParsed     int    `json:"app_log_lines_parsed"`
	CorruptLinesSkipped   int    `json:"corrupt_lines_skipped"`
}

// Wire structs matching frontend/src/perf/clientPerf.tsx + telemetry.go ingest fields.
type clientPerfRecord struct {
	ClientID         string  `json:"client_id"`
	Surface          string  `json:"surface"`
	Route            string  `json:"route"`
	WindowDurationS  float64 `json:"window_duration_s"`
	CapturedAt       string  `json:"captured_at"`
	ServerReceivedAt string  `json:"server_received_at"`
	Memory           *struct {
		JSHeapUsedMB *float64 `json:"js_heap_used_mb"`
		DomNodes     int      `json:"dom_nodes"`
	} `json:"memory"`
	Loaf *struct {
		Supported       bool    `json:"supported"`
		Count           int     `json:"count"`
		TotalMs         float64 `json:"total_ms"`
		MaxMs           float64 `json:"max_ms"`
		BlockingTotalMs float64 `json:"blocking_total_ms"`
		BlockingMaxMs   float64 `json:"blocking_max_ms"`
		HeavyScripts    []struct {
			Script  string  `json:"script"`
			Invoker string  `json:"invoker"`
			Fn      string  `json:"fn"`
			Count   int     `json:"count"`
			TotalMs float64 `json:"total_ms"`
			MaxMs   float64 `json:"max_ms"`
		} `json:"heavy_scripts"`
	} `json:"loaf"`
	Interactions *struct {
		SlowCount      int     `json:"slow_count"`
		Poor200msCount int     `json:"poor_200ms_count"`
		P98Ms          float64 `json:"p98_ms"`
		MaxMs          float64 `json:"max_ms"`
		Worst          []struct {
			Type   string  `json:"type"`
			Target string  `json:"target"`
			Route  string  `json:"route"`
			Ms     float64 `json:"ms"`
		} `json:"worst"`
	} `json:"interactions"`
	API *struct {
		Routes []struct {
			Route  string  `json:"route"`
			Count  int     `json:"count"`
			Errors int     `json:"errors"`
			P50Ms  float64 `json:"p50_ms"`
			P95Ms  float64 `json:"p95_ms"`
			MaxMs  float64 `json:"max_ms"`
			AvgKB  float64 `json:"avg_kb"`
		} `json:"routes"`
		SlowRequests []struct {
			Method string  `json:"method"`
			Path   string  `json:"path"`
			Status int     `json:"status"`
			Ms     float64 `json:"ms"`
			Bytes  int64   `json:"bytes"`
		} `json:"slow_requests"`
	} `json:"api"`
	SessionSwitches *struct {
		Count  int     `json:"count"`
		P50Ms  float64 `json:"p50_ms"`
		P95Ms  float64 `json:"p95_ms"`
		MaxMs  float64 `json:"max_ms"`
		Recent []struct {
			Cached   bool    `json:"cached"`
			Messages int     `json:"messages"`
			Ms       float64 `json:"ms"`
			Route    string  `json:"route"`
		} `json:"recent"`
	} `json:"session_switches"`
	NativeUI *struct {
		Window          string  `json:"window"`
		RepaintedFrames int     `json:"repainted_frames"`
		PartialFrames   int     `json:"partial_frames"`
		Jank16msCount   int     `json:"jank_16ms_count"`
		Severe50msCount int     `json:"severe_50ms_count"`
		FrameP50Ms      float64 `json:"frame_p50_ms"`
		FrameP95Ms      float64 `json:"frame_p95_ms"`
		FrameMaxMs      float64 `json:"frame_max_ms"`
		RenderCount     int     `json:"render_count"`
		RenderP95Ms     float64 `json:"render_p95_ms"`
		RenderMaxMs     float64 `json:"render_max_ms"`
		StreamFlushes   int     `json:"stream_flushes"`
		GoHeapAllocMB   float64 `json:"go_heap_alloc_mb"`
		GoHeapInuseMB   float64 `json:"go_heap_inuse_mb"`
		WorkingSetMB    float64 `json:"working_set_mb"`
		PrivateMB       float64 `json:"private_mb"`
		Goroutines      int     `json:"goroutines"`
	} `json:"native_ui"`
}

// Structured JSON log line emitted by httpapi.accessLog via slog.NewJSONHandler.
type appLogRecord struct {
	Time       string  `json:"time"`
	Level      string  `json:"level"`
	Msg        string  `json:"msg"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Status     int     `json:"status"`
	Bytes      int64   `json:"bytes"`
	DurationMs float64 `json:"duration_ms"`
}

type serverRouteAcc struct {
	route      string
	count      int
	errorCount int
	count5xx   int
	durations  []float64
	maxMs      float64
	totalBytes int64
}

type clientRouteAcc struct {
	route      string
	count      int
	errorCount int
	count5xx   int
	p50Samples []float64
	p95Samples []float64
	maxMs      float64
	totalKB    float64
}

type heavyScriptAcc struct {
	script  string
	fn      string
	count   int
	totalMs float64
	maxMs   float64
}

type nativeWindowAcc struct {
	window          string
	samples         int
	repaintedFrames int
	partialFrames   int
	jank16msCount   int
	severe50msCount int
	frameP50Samples []float64
	frameP95Samples []float64
	frameMaxMs      float64
	renderCount     int
	renderP95s      []float64
	renderMaxMs     float64
	streamFlushes   int
	wsSamples       []float64
	wsMaxMB         float64
}

func (h *Handler) handleDashboard(w http.ResponseWriter, r *http.Request) {
	hours := parseDashboardHours(r.URL.Query().Get("hours"))
	resp := h.buildDashboard(hours)
	writeJSON(w, http.StatusOK, resp)
}

func parseDashboardHours(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultDashboardHours
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return defaultDashboardHours
	}
	if parsed < minDashboardHours {
		return minDashboardHours
	}
	if parsed > maxDashboardHours {
		return maxDashboardHours
	}
	return parsed
}

func (h *Handler) resolveAppLogPath() (string, bool) {
	if h.logsDir != "" {
		candidate := filepath.Clean(filepath.Join(h.logsDir, "app.log"))
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, true
		}
		return candidate, false
	}
	if h.telemetryDir == "" {
		return "", false
	}
	parent := filepath.Dir(filepath.Clean(h.telemetryDir))
	candidates := []string{
		filepath.Clean(filepath.Join(parent, "..", "logs", "app.log")),
		filepath.Clean(filepath.Join(parent, "logs", "app.log")),
		filepath.Clean(filepath.Join(parent, "app.log")),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, true
		}
	}
	return candidates[0], false
}

func (h *Handler) buildDashboard(hours int) DashboardResponse {
	now := h.now().UTC()
	windowDuration := time.Duration(hours) * time.Hour
	windowStart := now.Add(-windowDuration)
	windowSkewEnd := now.Add(5 * time.Minute)

	bucketCount := 24
	if hours <= 6 {
		bucketCount = 12
	}
	bucketSpan := windowDuration / time.Duration(bucketCount)
	trend := make([]TrendPoint, bucketCount)
	for i := 0; i < bucketCount; i++ {
		bStart := windowStart.Add(time.Duration(i) * bucketSpan)
		label := bStart.Format("15:04")
		if hours > 24 {
			label = bStart.Format("01-02 15h")
		}
		trend[i] = TrendPoint{
			BucketStart: bStart.Format(time.RFC3339),
			Label:       label,
		}
	}
	bucketIndex := func(ts time.Time) int {
		if ts.Before(windowStart) {
			return 0
		}
		idx := int(ts.Sub(windowStart) / bucketSpan)
		if idx < 0 {
			return 0
		}
		if idx >= bucketCount {
			return bucketCount - 1
		}
		return idx
	}

	sources := DashboardSources{
		TelemetryDir: h.telemetryDir,
	}

	// Accumulators for client perf
	clientsSeen := make(map[string]struct{})
	var (
		sampleCount         int
		activeSeconds       float64
		loafCount           int
		loafBlockingTotalMs float64
		loafMaxMs           float64
		loafBlockingMaxMs   float64
		inpSamples          []float64
		inpMaxMs            float64
		inpPoorCount        int
		inpSlowCount        int
		heapSamples         []float64
		domSamples          []int
		domOver8k           int
		switchCount         int
		switchSamples       []float64
		switchMaxMs         float64
		clientAPIRequests   int
	)
	clientAPIs := make(map[string]*clientRouteAcc)
	clientBucketReqs := make([]int, bucketCount)
	clientBucket5xx := make([]int, bucketCount)
	heavyScripts := make(map[string]*heavyScriptAcc)

	// Native desktop window accumulators
	var (
		nativeSampleCount     int
		nativeRepaintedFrames int
		nativePartialFrames   int
		nativeJank16msCount   int
		nativeSevere50msCount int
		nativeFrameP50s       []float64
		nativeFrameP95s       []float64
		nativeFrameMaxMs      float64
		nativeRenderCount     int
		nativeRenderP95s      []float64
		nativeRenderMaxMs     float64
		nativeStreamFlushes   int
		nativeWSSamples       []float64
		nativeWSMaxMB         float64
		nativePrivSamples     []float64
		nativePrivMaxMB       float64
		nativeGoHeapSamples   []float64
		nativeGoHeapMaxMB     float64
	)
	nativeWindows := make(map[string]*nativeWindowAcc)

	processClientPerfLine := func(line []byte) {
		var rec clientPerfRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			sources.CorruptLinesSkipped++
			return
		}
		ts, ok := parseTimestamp(rec.ServerReceivedAt)
		if !ok {
			ts, ok = parseTimestamp(rec.CapturedAt)
		}
		if !ok || ts.Before(windowStart) || ts.After(windowSkewEnd) {
			return
		}
		sources.ClientPerfLinesParsed++
		sampleCount++
		if rec.ClientID != "" {
			clientsSeen[rec.ClientID] = struct{}{}
		}
		winSec := rec.WindowDurationS
		if winSec <= 0 {
			winSec = 30
		} else if winSec > 3600 {
			winSec = 3600
		}
		activeSeconds += winSec

		bIdx := bucketIndex(ts)
		trend[bIdx].Samples++

		if rec.Loaf != nil {
			if rec.Loaf.Count > 0 {
				loafCount += rec.Loaf.Count
				trend[bIdx].LoafCount += rec.Loaf.Count
			}
			if rec.Loaf.BlockingTotalMs > 0 {
				loafBlockingTotalMs += rec.Loaf.BlockingTotalMs
				trend[bIdx].LoafBlockingMs = round1(trend[bIdx].LoafBlockingMs + rec.Loaf.BlockingTotalMs)
			}
			if rec.Loaf.MaxMs > loafMaxMs {
				loafMaxMs = rec.Loaf.MaxMs
			}
			if rec.Loaf.BlockingMaxMs > loafBlockingMaxMs {
				loafBlockingMaxMs = rec.Loaf.BlockingMaxMs
			}
			for _, sc := range rec.Loaf.HeavyScripts {
				if sc.TotalMs <= 0 {
					continue
				}
				key := sc.Script + "|" + sc.Fn
				acc := heavyScripts[key]
				if acc == nil {
					acc = &heavyScriptAcc{script: sc.Script, fn: sc.Fn}
					heavyScripts[key] = acc
				}
				acc.count += sc.Count
				acc.totalMs += sc.TotalMs
				if sc.MaxMs > acc.maxMs {
					acc.maxMs = sc.MaxMs
				}
			}
		}

		if rec.Interactions != nil {
			if rec.Interactions.SlowCount > 0 {
				inpSlowCount += rec.Interactions.SlowCount
			}
			if rec.Interactions.MaxMs > inpMaxMs {
				inpMaxMs = rec.Interactions.MaxMs
			}
			if rec.Interactions.MaxMs > trend[bIdx].InpMaxMs {
				trend[bIdx].InpMaxMs = round1(rec.Interactions.MaxMs)
			}
			worstPoor := 0
			for _, wItem := range rec.Interactions.Worst {
				if wItem.Ms <= 0 {
					continue
				}
				inpSamples = append(inpSamples, wItem.Ms)
				if wItem.Ms > inpMaxMs {
					inpMaxMs = wItem.Ms
				}
				if wItem.Ms > trend[bIdx].InpMaxMs {
					trend[bIdx].InpMaxMs = round1(wItem.Ms)
				}
				if wItem.Ms >= inpPoorThresholdMs {
					worstPoor++
				}
			}
			if len(rec.Interactions.Worst) == 0 {
				if rec.Interactions.P98Ms > 0 {
					inpSamples = append(inpSamples, rec.Interactions.P98Ms)
				} else if rec.Interactions.MaxMs > 0 {
					inpSamples = append(inpSamples, rec.Interactions.MaxMs)
				}
			}
			if rec.Interactions.Poor200msCount > 0 {
				inpPoorCount += rec.Interactions.Poor200msCount
			} else if worstPoor > 0 {
				inpPoorCount += worstPoor
			}
		}

		if rec.Memory != nil {
			if rec.Memory.JSHeapUsedMB != nil && *rec.Memory.JSHeapUsedMB > 0 {
				v := *rec.Memory.JSHeapUsedMB
				heapSamples = append(heapSamples, v)
				if v > trend[bIdx].HeapMaxMB {
					trend[bIdx].HeapMaxMB = round1(v)
				}
			}
			if rec.Memory.DomNodes > 0 {
				d := rec.Memory.DomNodes
				domSamples = append(domSamples, d)
				if d > domBloatThreshold {
					domOver8k++
				}
				if d > trend[bIdx].DomMax {
					trend[bIdx].DomMax = d
				}
			}
		}

		if rec.SessionSwitches != nil {
			if rec.SessionSwitches.Count > 0 {
				switchCount += rec.SessionSwitches.Count
			} else if len(rec.SessionSwitches.Recent) > 0 {
				switchCount += len(rec.SessionSwitches.Recent)
			}
			if rec.SessionSwitches.MaxMs > switchMaxMs && rec.SessionSwitches.MaxMs <= 60000 {
				switchMaxMs = rec.SessionSwitches.MaxMs
			}
			addedRecent := 0
			for _, sw := range rec.SessionSwitches.Recent {
				if sw.Ms < 0 || sw.Ms > 60000 {
					continue
				}
				switchSamples = append(switchSamples, sw.Ms)
				addedRecent++
				if sw.Ms > switchMaxMs {
					switchMaxMs = sw.Ms
				}
			}
			if addedRecent == 0 && rec.SessionSwitches.Count > 0 {
				if rec.SessionSwitches.P50Ms > 0 && rec.SessionSwitches.P50Ms <= 60000 {
					switchSamples = append(switchSamples, rec.SessionSwitches.P50Ms)
				}
				if rec.SessionSwitches.P95Ms > 0 && rec.SessionSwitches.P95Ms <= 60000 && rec.SessionSwitches.P95Ms != rec.SessionSwitches.P50Ms {
					switchSamples = append(switchSamples, rec.SessionSwitches.P95Ms)
				}
			}
		}

		if rec.NativeUI != nil {
			n := rec.NativeUI
			nativeSampleCount++
			if n.RepaintedFrames > 0 {
				nativeRepaintedFrames += n.RepaintedFrames
			}
			if n.PartialFrames > 0 {
				nativePartialFrames += n.PartialFrames
			}
			if n.Jank16msCount > 0 {
				nativeJank16msCount += n.Jank16msCount
			}
			if n.Severe50msCount > 0 {
				nativeSevere50msCount += n.Severe50msCount
			}
			if n.FrameP50Ms > 0 {
				nativeFrameP50s = append(nativeFrameP50s, n.FrameP50Ms)
			}
			if n.FrameP95Ms > 0 {
				nativeFrameP95s = append(nativeFrameP95s, n.FrameP95Ms)
			}
			if n.FrameMaxMs > nativeFrameMaxMs {
				nativeFrameMaxMs = n.FrameMaxMs
			}
			if n.RenderCount > 0 {
				nativeRenderCount += n.RenderCount
			}
			if n.RenderP95Ms > 0 {
				nativeRenderP95s = append(nativeRenderP95s, n.RenderP95Ms)
			}
			if n.RenderMaxMs > nativeRenderMaxMs {
				nativeRenderMaxMs = n.RenderMaxMs
			}
			if n.StreamFlushes > 0 {
				nativeStreamFlushes += n.StreamFlushes
			}
			if n.WorkingSetMB > 0 {
				nativeWSSamples = append(nativeWSSamples, n.WorkingSetMB)
				if n.WorkingSetMB > nativeWSMaxMB {
					nativeWSMaxMB = n.WorkingSetMB
				}
			}
			if n.PrivateMB > 0 {
				nativePrivSamples = append(nativePrivSamples, n.PrivateMB)
				if n.PrivateMB > nativePrivMaxMB {
					nativePrivMaxMB = n.PrivateMB
				}
			}
			if n.GoHeapAllocMB > 0 {
				nativeGoHeapSamples = append(nativeGoHeapSamples, n.GoHeapAllocMB)
				if n.GoHeapAllocMB > nativeGoHeapMaxMB {
					nativeGoHeapMaxMB = n.GoHeapAllocMB
				}
			}

			winKey := strings.TrimSpace(n.Window)
			if winKey == "" {
				winKey = strings.TrimSpace(rec.Route)
			}
			if winKey == "" {
				winKey = "native-window"
			}
			acc := nativeWindows[winKey]
			if acc == nil {
				acc = &nativeWindowAcc{window: winKey}
				nativeWindows[winKey] = acc
			}
			acc.samples++
			if n.RepaintedFrames > 0 {
				acc.repaintedFrames += n.RepaintedFrames
			}
			if n.PartialFrames > 0 {
				acc.partialFrames += n.PartialFrames
			}
			if n.Jank16msCount > 0 {
				acc.jank16msCount += n.Jank16msCount
			}
			if n.Severe50msCount > 0 {
				acc.severe50msCount += n.Severe50msCount
			}
			if n.FrameP50Ms > 0 {
				acc.frameP50Samples = append(acc.frameP50Samples, n.FrameP50Ms)
			}
			if n.FrameP95Ms > 0 {
				acc.frameP95Samples = append(acc.frameP95Samples, n.FrameP95Ms)
			}
			if n.FrameMaxMs > acc.frameMaxMs {
				acc.frameMaxMs = n.FrameMaxMs
			}
			if n.RenderCount > 0 {
				acc.renderCount += n.RenderCount
			}
			if n.RenderP95Ms > 0 {
				acc.renderP95s = append(acc.renderP95s, n.RenderP95Ms)
			}
			if n.RenderMaxMs > acc.renderMaxMs {
				acc.renderMaxMs = n.RenderMaxMs
			}
			if n.StreamFlushes > 0 {
				acc.streamFlushes += n.StreamFlushes
			}
			if n.WorkingSetMB > 0 {
				acc.wsSamples = append(acc.wsSamples, n.WorkingSetMB)
				if n.WorkingSetMB > acc.wsMaxMB {
					acc.wsMaxMB = n.WorkingSetMB
				}
			}
		}

		if rec.API != nil {
			for _, rStat := range rec.API.Routes {
				normKey := normalizeRouteKey(rStat.Route)
				if normKey == "" || strings.Contains(normKey, "/telemetry/") || rStat.Count <= 0 {
					continue
				}
				acc := clientAPIs[normKey]
				if acc == nil {
					acc = &clientRouteAcc{route: normKey}
					clientAPIs[normKey] = acc
				}
				acc.count += rStat.Count
				acc.errorCount += rStat.Errors
				if rStat.P50Ms > 0 {
					acc.p50Samples = append(acc.p50Samples, rStat.P50Ms)
				}
				if rStat.P95Ms > 0 {
					acc.p95Samples = append(acc.p95Samples, rStat.P95Ms)
				}
				if rStat.MaxMs > acc.maxMs {
					acc.maxMs = rStat.MaxMs
				}
				if rStat.AvgKB > 0 {
					acc.totalKB += rStat.AvgKB * float64(rStat.Count)
				}
				clientAPIRequests += rStat.Count
				clientBucketReqs[bIdx] += rStat.Count
			}
			for _, slow := range rec.API.SlowRequests {
				if strings.Contains(slow.Path, "/telemetry/") {
					continue
				}
				normKey := strings.ToUpper(strings.TrimSpace(slow.Method)) + " " + normalizeAPIPath(slow.Path)
				if strings.TrimSpace(slow.Method) == "" {
					normKey = "GET " + normalizeAPIPath(slow.Path)
				}
				acc := clientAPIs[normKey]
				if acc == nil {
					acc = &clientRouteAcc{route: normKey}
					clientAPIs[normKey] = acc
				}
				if slow.Status >= 500 {
					acc.count5xx++
					clientBucket5xx[bIdx]++
				}
				if slow.Ms > acc.maxMs {
					acc.maxMs = slow.Ms
				}
			}
		}
	}

	// Read client-perf JSONL files (rotated older file first, then active file)
	filesRead := 0
	if h.telemetryDir != "" {
		for _, name := range []string{"client-perf.1.jsonl", "client-perf.jsonl"} {
			p := filepath.Join(h.telemetryDir, name)
			if err := readBoundedTailLines(p, maxClientPerfReadBytes, processClientPerfLine); err == nil {
				filesRead++
			}
		}
	}
	// Fallback to in-memory ring when running without TelemetryDir (or before first file exists)
	if filesRead == 0 {
		h.mu.Lock()
		recentCopy := make([]json.RawMessage, len(h.recent))
		copy(recentCopy, h.recent)
		h.mu.Unlock()
		for _, raw := range recentCopy {
			processClientPerfLine(raw)
		}
	}

	// Parse app.log HTTP request JSON lines (bounded tail)
	serverAPIs := make(map[string]*serverRouteAcc)
	var (
		appLogTotalReqs   int
		appLogTotalErrors int
		appLogTotal5xx    int
	)
	appLogPath, appLogExists := h.resolveAppLogPath()
	sources.AppLogPath = appLogPath
	sources.AppLogAvailable = appLogExists

	if appLogExists {
		_ = readBoundedTailLines(appLogPath, maxAppLogReadBytes, func(line []byte) {
			if !bytes.Contains(line, []byte(`"http request"`)) {
				return
			}
			var rec appLogRecord
			if err := json.Unmarshal(line, &rec); err != nil {
				sources.CorruptLinesSkipped++
				return
			}
			if rec.Msg != "http request" {
				return
			}
			ts, ok := parseTimestamp(rec.Time)
			if !ok || ts.Before(windowStart) || ts.After(windowSkewEnd) {
				return
			}
			if !isTrackableAPIPath(rec.Path) || rec.Status == http.StatusSwitchingProtocols {
				return
			}
			sources.AppLogLinesParsed++
			method := strings.ToUpper(strings.TrimSpace(rec.Method))
			if method == "" {
				method = http.MethodGet
			}
			routeKey := method + " " + normalizeAPIPath(rec.Path)
			acc := serverAPIs[routeKey]
			if acc == nil {
				acc = &serverRouteAcc{route: routeKey}
				serverAPIs[routeKey] = acc
			}
			acc.count++
			if rec.Status >= 400 {
				acc.errorCount++
				appLogTotalErrors++
			}
			if rec.Status >= 500 {
				acc.count5xx++
				appLogTotal5xx++
			}
			dur := rec.DurationMs
			if dur < 0 {
				dur = 0
			}
			if dur > acc.maxMs {
				acc.maxMs = dur
			}
			if len(acc.durations) < maxRouteDurationSamples {
				acc.durations = append(acc.durations, dur)
			} else {
				acc.durations[acc.count%maxRouteDurationSamples] = dur
			}
			if rec.Bytes > 0 {
				acc.totalBytes += rec.Bytes
			}
			appLogTotalReqs++
			bIdx := bucketIndex(ts)
			trend[bIdx].ApiRequests++
			if rec.Status >= 500 {
				trend[bIdx].Api5xx++
			}
		})
	}

	// If app.log had no HTTP entries in this window, populate API trend from client-perf buckets
	if appLogTotalReqs == 0 && clientAPIRequests > 0 {
		for i := 0; i < bucketCount; i++ {
			trend[i].ApiRequests = clientBucketReqs[i]
			trend[i].Api5xx = clientBucket5xx[i]
		}
	}

	// Merge server API stats + client API stats (server takes precedence per route)
	mergedRoutes := make([]EndpointStat, 0, len(serverAPIs)+len(clientAPIs))
	seenRoutes := make(map[string]struct{}, len(serverAPIs))
	usedServer := false
	usedClient := false

	for route, acc := range serverAPIs {
		seenRoutes[route] = struct{}{}
		usedServer = true
		avgKB := 0.0
		if acc.count > 0 && acc.totalBytes > 0 {
			avgKB = round1(float64(acc.totalBytes) / float64(acc.count) / 1024.0)
		}
		mergedRoutes = append(mergedRoutes, EndpointStat{
			Route:      route,
			Count:      acc.count,
			ErrorCount: acc.errorCount,
			Count5xx:   acc.count5xx,
			P50Ms:      percentileFloat(acc.durations, 50),
			P95Ms:      percentileFloat(acc.durations, 95),
			MaxMs:      round1(acc.maxMs),
			AvgKB:      avgKB,
			Source:     "app_log",
		})
	}
	clientOnlyReqs := 0
	clientOnlyErrors := 0
	clientOnly5xx := 0
	for route, acc := range clientAPIs {
		if _, exists := seenRoutes[route]; exists {
			continue
		}
		usedClient = true
		count := acc.count
		if count == 0 && (acc.count5xx > 0 || acc.maxMs > 0) {
			count = maxInt(acc.count5xx, 1)
		}
		avgKB := 0.0
		if count > 0 && acc.totalKB > 0 {
			avgKB = round1(acc.totalKB / float64(count))
		}
		p50 := percentileFloat(acc.p50Samples, 50)
		p95 := percentileFloat(acc.p95Samples, 95)
		if p95 == 0 && acc.maxMs > 0 {
			p95 = round1(acc.maxMs)
		}
		errCount := acc.errorCount
		if acc.count5xx > errCount {
			errCount = acc.count5xx
		}
		clientOnlyReqs += count
		clientOnlyErrors += errCount
		clientOnly5xx += acc.count5xx
		mergedRoutes = append(mergedRoutes, EndpointStat{
			Route:      route,
			Count:      count,
			ErrorCount: errCount,
			Count5xx:   acc.count5xx,
			P50Ms:      p50,
			P95Ms:      p95,
			MaxMs:      round1(acc.maxMs),
			AvgKB:      avgKB,
			Source:     "client_perf",
		})
	}

	apiSource := "none"
	switch {
	case usedServer && usedClient:
		apiSource = "hybrid"
	case usedServer:
		apiSource = "app_log"
	case usedClient:
		apiSource = "client_perf"
	}

	topByFreq := sortAndCapEndpoints(mergedRoutes, func(a, b EndpointStat) bool {
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.P95Ms != b.P95Ms {
			return a.P95Ms > b.P95Ms
		}
		return a.Route < b.Route
	})
	topByP95 := sortAndCapEndpoints(mergedRoutes, func(a, b EndpointStat) bool {
		if a.P95Ms != b.P95Ms {
			return a.P95Ms > b.P95Ms
		}
		if a.MaxMs != b.MaxMs {
			return a.MaxMs > b.MaxMs
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Route < b.Route
	})
	only5xx := make([]EndpointStat, 0)
	for _, ep := range mergedRoutes {
		if ep.Count5xx > 0 {
			only5xx = append(only5xx, ep)
		}
	}
	topBy5xx := sortAndCapEndpoints(only5xx, func(a, b EndpointStat) bool {
		if a.Count5xx != b.Count5xx {
			return a.Count5xx > b.Count5xx
		}
		if a.ErrorCount != b.ErrorCount {
			return a.ErrorCount > b.ErrorCount
		}
		if a.P95Ms != b.P95Ms {
			return a.P95Ms > b.P95Ms
		}
		return a.Route < b.Route
	})

	activeHours := activeSeconds / 3600.0
	loafPerHour := 0.0
	loafBlockingSecPerHour := 0.0
	loafBlockingTotalSec := loafBlockingTotalMs / 1000.0
	if activeHours > 0 {
		loafPerHour = round1(float64(loafCount) / activeHours)
		loafBlockingSecPerHour = round1(loafBlockingTotalSec / activeHours)
	}

	loafMetrics := LoafMetrics{
		Count:              loafCount,
		PerHour:            loafPerHour,
		BlockingSecPerHour: loafBlockingSecPerHour,
		BlockingTotalSec:   round1(loafBlockingTotalSec),
		MaxMs:              round1(loafMaxMs),
		BlockingMaxMs:      round1(loafBlockingMaxMs),
	}
	inpMetrics := INPMetrics{
		P50Ms:       percentileFloat(inpSamples, 50),
		P95Ms:       percentileFloat(inpSamples, 95),
		MaxMs:       round1(inpMaxMs),
		PoorCount:   inpPoorCount,
		SlowCount:   inpSlowCount,
		SampleCount: len(inpSamples),
	}
	heapMetrics := HeapMetrics{
		P50MB:       percentileFloat(heapSamples, 50),
		P95MB:       percentileFloat(heapSamples, 95),
		MaxMB:       maxFloat(heapSamples),
		SampleCount: len(heapSamples),
	}
	domMetrics := DOMMetrics{
		P50:           percentileInt(domSamples, 50),
		P95:           percentileInt(domSamples, 95),
		Max:           maxIntSlice(domSamples),
		Over8kSamples: domOver8k,
		SampleCount:   len(domSamples),
	}
	switchMetrics := SessionSwitchMetrics{
		Count: switchCount,
		P50Ms: percentileFloat(switchSamples, 50),
		P95Ms: percentileFloat(switchSamples, 95),
		MaxMs: round1(switchMaxMs),
	}
	apiMetrics := APIMetrics{
		Source:          apiSource,
		AppLogAvailable: appLogExists,
		TotalRequests:   appLogTotalReqs + clientOnlyReqs,
		TotalErrors:     appLogTotalErrors + clientOnlyErrors,
		Total5xx:        appLogTotal5xx + clientOnly5xx,
		TopByFrequency:  topByFreq,
		TopByP95:        topByP95,
		TopBy5xx:        topBy5xx,
	}

	var nativeUIMetrics *NativeUIMetrics
	if nativeSampleCount > 0 {
		jankRate := 0.0
		if nativeRepaintedFrames > 0 {
			jankRate = round1(float64(nativeJank16msCount) * 100.0 / float64(nativeRepaintedFrames))
		}
		winStats := make([]NativeWindowStat, 0, len(nativeWindows))
		for _, acc := range nativeWindows {
			winJankRate := 0.0
			if acc.repaintedFrames > 0 {
				winJankRate = round1(float64(acc.jank16msCount) * 100.0 / float64(acc.repaintedFrames))
			}
			winStats = append(winStats, NativeWindowStat{
				Window:          acc.window,
				Samples:         acc.samples,
				RepaintedFrames: acc.repaintedFrames,
				PartialFrames:   acc.partialFrames,
				Jank16msCount:   acc.jank16msCount,
				Severe50msCount: acc.severe50msCount,
				JankRatePct:     winJankRate,
				FrameP50Ms:      percentileFloat(acc.frameP50Samples, 50),
				FrameP95Ms:      percentileFloat(acc.frameP95Samples, 95),
				FrameMaxMs:      round1(acc.frameMaxMs),
				RenderCount:     acc.renderCount,
				RenderP95Ms:     percentileFloat(acc.renderP95s, 95),
				RenderMaxMs:     round1(acc.renderMaxMs),
				StreamFlushes:   acc.streamFlushes,
				WorkingSetP95MB: percentileFloat(acc.wsSamples, 95),
				WorkingSetMaxMB: round1(acc.wsMaxMB),
			})
		}
		sort.Slice(winStats, func(i, j int) bool {
			if winStats[i].RepaintedFrames != winStats[j].RepaintedFrames {
				return winStats[i].RepaintedFrames > winStats[j].RepaintedFrames
			}
			return winStats[i].Window < winStats[j].Window
		})
		nativeUIMetrics = &NativeUIMetrics{
			SampleCount:     nativeSampleCount,
			RepaintedFrames: nativeRepaintedFrames,
			PartialFrames:   nativePartialFrames,
			Jank16msCount:   nativeJank16msCount,
			Severe50msCount: nativeSevere50msCount,
			JankRatePct:     jankRate,
			FrameP50Ms:      percentileFloat(nativeFrameP50s, 50),
			FrameP95Ms:      percentileFloat(nativeFrameP95s, 95),
			FrameMaxMs:      round1(nativeFrameMaxMs),
			RenderCount:     nativeRenderCount,
			RenderP95Ms:     percentileFloat(nativeRenderP95s, 95),
			RenderMaxMs:     round1(nativeRenderMaxMs),
			StreamFlushes:   nativeStreamFlushes,
			WorkingSetP95MB: percentileFloat(nativeWSSamples, 95),
			WorkingSetMaxMB: round1(nativeWSMaxMB),
			PrivateP95MB:    percentileFloat(nativePrivSamples, 95),
			PrivateMaxMB:    round1(nativePrivMaxMB),
			GoHeapP95MB:     percentileFloat(nativeGoHeapSamples, 95),
			GoHeapMaxMB:     round1(nativeGoHeapMaxMB),
			Windows:         winStats,
		}
	}

	health := evaluateHealth(hours, activeSeconds, loafMetrics, inpMetrics, heapMetrics, domMetrics, switchMetrics, apiMetrics, nativeUIMetrics)
	serverRuntime := captureServerRuntime()

	resp := DashboardResponse{
		GeneratedAt:     now.Format(time.RFC3339),
		WindowHours:     hours,
		WindowStart:     windowStart.Format(time.RFC3339),
		WindowEnd:       now.Format(time.RFC3339),
		SampleCount:     sampleCount,
		ClientCount:     len(clientsSeen),
		ActiveHours:     round2(activeHours),
		Health:          health,
		Loaf:            loafMetrics,
		INP:             inpMetrics,
		Heap:            heapMetrics,
		DOM:             domMetrics,
		SessionSwitches: switchMetrics,
		NativeUI:        nativeUIMetrics,
		API:             apiMetrics,
		Trend:           trend,
		ServerRuntime:   serverRuntime,
		Sources:         sources,
	}
	resp.MarkdownSnapshot = formatMarkdownSnapshot(&resp, topHeavyScripts(heavyScripts, 3))
	return resp
}

func evaluateHealth(
	windowHours int,
	activeSeconds float64,
	loaf LoafMetrics,
	inp INPMetrics,
	heap HeapMetrics,
	dom DOMMetrics,
	switches SessionSwitchMetrics,
	api APIMetrics,
	nativeUI *NativeUIMetrics,
) HealthSummary {
	reasons := make([]HealthReason, 0)
	add := func(code, severity, metric, value, threshold, msg string) {
		reasons = append(reasons, HealthReason{
			Code:      code,
			Severity:  severity,
			Metric:    metric,
			Value:     value,
			Threshold: threshold,
			Message:   msg,
		})
	}

	// 1. Backend 5xx errors
	if api.Total5xx >= 10 {
		add("api_5xx_high", "degraded", "api.total_5xx", strconv.Itoa(api.Total5xx), ">= 10",
			fmt.Sprintf("后端出现高频 5xx 错误（%d 次）", api.Total5xx))
	} else if api.Total5xx >= 1 {
		add("api_5xx", "warning", "api.total_5xx", strconv.Itoa(api.Total5xx), ">= 1",
			fmt.Sprintf("后端出现 %d 次 5xx 错误", api.Total5xx))
	}

	// 2. LoAF main-thread jank
	hasRateBaseline := activeSeconds >= 60 || loaf.Count >= 5
	switch {
	case (hasRateBaseline && (loaf.BlockingSecPerHour >= 30 || loaf.PerHour >= 120)) || loaf.MaxMs >= 1000:
		add("loaf_severe", "degraded", "loaf",
			fmt.Sprintf("%.1f/h · 阻塞 %.1fs/h · 峰值 %.0fms", loaf.PerHour, loaf.BlockingSecPerHour, loaf.MaxMs),
			">= 120/h 或 阻塞 >= 30s/h 或 峰值 >= 1000ms",
			fmt.Sprintf("主线程 LoAF 卡顿严重（%.1f 次/h，阻塞 %.1fs/h，峰值 %.0fms）", loaf.PerHour, loaf.BlockingSecPerHour, loaf.MaxMs))
	case (hasRateBaseline && (loaf.BlockingSecPerHour >= 10 || loaf.PerHour >= 40)) || loaf.MaxMs >= 400:
		add("loaf_elevated", "warning", "loaf",
			fmt.Sprintf("%.1f/h · 阻塞 %.1fs/h · 峰值 %.0fms", loaf.PerHour, loaf.BlockingSecPerHour, loaf.MaxMs),
			">= 40/h 或 阻塞 >= 10s/h 或 峰值 >= 400ms",
			fmt.Sprintf("主线程 LoAF 卡顿偏高（%.1f 次/h，阻塞 %.1fs/h，峰值 %.0fms）", loaf.PerHour, loaf.BlockingSecPerHour, loaf.MaxMs))
	}

	// 3. INP responsiveness
	switch {
	case inp.P95Ms >= 500 || inp.PoorCount >= 10:
		add("inp_severe", "degraded", "inp.p95_ms",
			fmt.Sprintf("P95 %.0fms · Poor %d 次", inp.P95Ms, inp.PoorCount),
			"P95 >= 500ms 或 Poor >= 10",
			fmt.Sprintf("交互响应（INP）严重偏慢（P95 %.0fms，≥200ms 交互 %d 次）", inp.P95Ms, inp.PoorCount))
	case inp.P95Ms >= 200 || inp.PoorCount >= 1:
		add("inp_elevated", "warning", "inp.p95_ms",
			fmt.Sprintf("P95 %.0fms · Poor %d 次", inp.P95Ms, inp.PoorCount),
			"P95 >= 200ms 或 Poor >= 1",
			fmt.Sprintf("交互响应（INP）出现卡顿（P95 %.0fms，≥200ms 交互 %d 次）", inp.P95Ms, inp.PoorCount))
	}

	// 4. DOM node bloat
	switch {
	case dom.Max >= 15000 || dom.P95 >= 10000:
		add("dom_bloat_severe", "degraded", "dom.max",
			fmt.Sprintf("P95 %d · 峰值 %d", dom.P95, dom.Max),
			"峰值 >= 15000 或 P95 >= 10000",
			fmt.Sprintf("DOM 节点严重膨胀（P95 %d，峰值 %d，超 8k 样本 %d 次）", dom.P95, dom.Max, dom.Over8kSamples))
	case dom.Max > domBloatThreshold || dom.Over8kSamples >= 1:
		add("dom_bloat", "warning", "dom.max",
			fmt.Sprintf("P95 %d · 峰值 %d", dom.P95, dom.Max),
			"> 8000 节点",
			fmt.Sprintf("DOM 节点数超过 8k 警戒线（P95 %d，峰值 %d，超 8k 样本 %d 次）", dom.P95, dom.Max, dom.Over8kSamples))
	}

	// 5. JS Heap pressure
	switch {
	case heap.MaxMB >= 1024 || heap.P95MB >= 768:
		add("heap_severe", "degraded", "heap.p95_mb",
			fmt.Sprintf("P95 %.1fMB · 峰值 %.1fMB", heap.P95MB, heap.MaxMB),
			"峰值 >= 1024MB 或 P95 >= 768MB",
			fmt.Sprintf("前端 JS 堆内存占用过高（P95 %.1fMB，峰值 %.1fMB）", heap.P95MB, heap.MaxMB))
	case heap.MaxMB >= 512 || heap.P95MB >= 384:
		add("heap_elevated", "warning", "heap.p95_mb",
			fmt.Sprintf("P95 %.1fMB · 峰值 %.1fMB", heap.P95MB, heap.MaxMB),
			"峰值 >= 512MB 或 P95 >= 384MB",
			fmt.Sprintf("前端 JS 堆内存偏高（P95 %.1fMB，峰值 %.1fMB）", heap.P95MB, heap.MaxMB))
	}

	// 6. Session switch latency
	switch {
	case switches.P95Ms >= 1500:
		add("switch_slow_severe", "degraded", "session_switches.p95_ms",
			fmt.Sprintf("P95 %.0fms", switches.P95Ms), ">= 1500ms",
			fmt.Sprintf("会话切换耗时过长（P95 %.0fms）", switches.P95Ms))
	case switches.P95Ms >= 500:
		add("switch_slow", "warning", "session_switches.p95_ms",
			fmt.Sprintf("P95 %.0fms", switches.P95Ms), ">= 500ms",
			fmt.Sprintf("会话切换耗时偏慢（P95 %.0fms）", switches.P95Ms))
	}

	// 7. API polling storm & slow API endpoints
	if len(api.TopByFrequency) > 0 {
		top := api.TopByFrequency[0]
		ratePerHour := float64(top.Count) / float64(maxInt(windowHours, 1))
		if top.Count >= 3000 && ratePerHour >= 500 {
			add("api_polling_storm", "degraded", "api.top_frequency",
				fmt.Sprintf("%s (%d 次)", top.Route, top.Count), ">= 3000 次且 >= 500/h",
				fmt.Sprintf("疑似高频轮询风暴：%s 累计调用 %d 次（%.0f 次/h）", top.Route, top.Count, ratePerHour))
		} else if top.Count >= 1000 && ratePerHour >= 200 {
			add("api_high_frequency", "warning", "api.top_frequency",
				fmt.Sprintf("%s (%d 次)", top.Route, top.Count), ">= 1000 次且 >= 200/h",
				fmt.Sprintf("单接口调用频次偏高：%s 累计调用 %d 次（%.0f 次/h）", top.Route, top.Count, ratePerHour))
		}
	}
	for _, ep := range api.TopByP95 {
		if ep.Count < 3 || isLongRunningToolRPC(ep.Route) {
			continue
		}
		if ep.P95Ms >= 3000 {
			add("api_slow_severe", "degraded", "api.top_p95",
				fmt.Sprintf("%s (P95 %.0fms)", ep.Route, ep.P95Ms), "P95 >= 3000ms",
				fmt.Sprintf("接口响应极慢：%s P95 %.0fms（%d 次）", ep.Route, ep.P95Ms, ep.Count))
			break
		}
		if ep.P95Ms >= 1000 {
			add("api_slow", "warning", "api.top_p95",
				fmt.Sprintf("%s (P95 %.0fms)", ep.Route, ep.P95Ms), "P95 >= 1000ms",
				fmt.Sprintf("接口响应偏慢：%s P95 %.0fms（%d 次）", ep.Route, ep.P95Ms, ep.Count))
			break
		}
	}

	// 8. Native desktop window frame & OS memory health
	if nativeUI != nil && nativeUI.SampleCount > 0 {
		switch {
		case nativeUI.FrameP95Ms >= 33.4 || (nativeUI.RepaintedFrames >= 30 && nativeUI.JankRatePct >= 25) || nativeUI.Severe50msCount >= 10:
			add("native_jank_severe", "degraded", "native_ui.frame_p95_ms",
				fmt.Sprintf("P95 %.1fms · 掉帧 %.1f%% · ≥50ms %d 次", nativeUI.FrameP95Ms, nativeUI.JankRatePct, nativeUI.Severe50msCount),
				"P95 >= 33.4ms 或 掉帧率 >= 25% 或 ≥50ms >= 10 次",
				fmt.Sprintf("原生桌面窗口渲染卡顿严重（帧提交 P95 %.1fms，掉帧率 %.1f%%）", nativeUI.FrameP95Ms, nativeUI.JankRatePct))
		case nativeUI.FrameP95Ms >= 16.7 || (nativeUI.RepaintedFrames >= 30 && nativeUI.JankRatePct >= 10) || nativeUI.Severe50msCount >= 3:
			add("native_jank_elevated", "warning", "native_ui.frame_p95_ms",
				fmt.Sprintf("P95 %.1fms · 掉帧 %.1f%% · ≥50ms %d 次", nativeUI.FrameP95Ms, nativeUI.JankRatePct, nativeUI.Severe50msCount),
				"P95 >= 16.7ms 或 掉帧率 >= 10% 或 ≥50ms >= 3 次",
				fmt.Sprintf("原生桌面窗口出现掉帧（帧提交 P95 %.1fms，掉帧率 %.1f%%）", nativeUI.FrameP95Ms, nativeUI.JankRatePct))
		}
		switch {
		case nativeUI.WorkingSetMaxMB >= 1024 || nativeUI.WorkingSetP95MB >= 768:
			add("native_mem_severe", "degraded", "native_ui.working_set_p95_mb",
				fmt.Sprintf("P95 %.1fMB · 峰值 %.1fMB", nativeUI.WorkingSetP95MB, nativeUI.WorkingSetMaxMB),
				"峰值 >= 1024MB 或 P95 >= 768MB",
				fmt.Sprintf("原生桌面进程内存占用过高（WorkingSet P95 %.1fMB，峰值 %.1fMB）", nativeUI.WorkingSetP95MB, nativeUI.WorkingSetMaxMB))
		case nativeUI.WorkingSetMaxMB >= 512 || nativeUI.WorkingSetP95MB >= 384:
			add("native_mem_elevated", "warning", "native_ui.working_set_p95_mb",
				fmt.Sprintf("P95 %.1fMB · 峰值 %.1fMB", nativeUI.WorkingSetP95MB, nativeUI.WorkingSetMaxMB),
				"峰值 >= 512MB 或 P95 >= 384MB",
				fmt.Sprintf("原生桌面进程内存偏高（WorkingSet P95 %.1fMB，峰值 %.1fMB）", nativeUI.WorkingSetP95MB, nativeUI.WorkingSetMaxMB))
		}
	}

	sort.SliceStable(reasons, func(i, j int) bool {
		if reasons[i].Severity != reasons[j].Severity {
			return reasons[i].Severity == "degraded"
		}
		return false
	})

	grade := "healthy"
	for _, reason := range reasons {
		if reason.Severity == "degraded" {
			grade = "degraded"
			break
		}
		if reason.Severity == "warning" {
			grade = "warning"
		}
	}
	return HealthSummary{
		Grade:   grade,
		Reasons: reasons,
	}
}

// isLongRunningToolRPC identifies agent-to-agent capability RPC endpoints,
// external I/O plugin tool executions (e.g. browser automation, CI wait,
// remote DB SQL queries, Colab remote probes), and bandwidth-bound binary/media
// transfer routes (e.g. companion installer downloads, attachment/audio streaming)
// that legitimately take several seconds over WAN and should not trip
// interactive JSON API latency alerts.
func isLongRunningToolRPC(route string) bool {
	switch route {
	case "POST /agent/invoke",
		"POST /plugins/:id/query",
		"POST /ext/colab-compute/refresh",
		"GET /audio/companion/download",
		"GET /attachments/:id",
		"GET /files/raw",
		"GET /files/download",
		"GET /meetings/:id/audio",
		"POST /meetings/import":
		return true
	}
	return strings.HasPrefix(route, "GET /") && (strings.HasSuffix(route, "/download") || strings.HasSuffix(route, "/audio"))
}

func formatMarkdownSnapshot(d *DashboardResponse, topScripts []heavyScriptAcc) string {
	var b strings.Builder
	gradeLabel := map[string]string{
		"healthy":  "HEALTHY（健康）",
		"warning":  "WARNING（需关注）",
		"degraded": "DEGRADED（性能退化）",
	}[d.Health.Grade]
	if gradeLabel == "" {
		gradeLabel = d.Health.Grade
	}

	fmt.Fprintf(&b, "## Astrorder 性能自检摘要（最近 %dh）\n\n", d.WindowHours)
	fmt.Fprintf(&b, "- **生成时间**: %s\n", d.GeneratedAt)
	fmt.Fprintf(&b, "- **健康等级**: **%s**\n", gradeLabel)
	fmt.Fprintf(&b, "- **采样覆盖**: %d 条客户端快照 · %d 个客户端 · 累计活跃 %.2fh · 接口数据源 `%s`\n",
		d.SampleCount, d.ClientCount, d.ActiveHours, d.API.Source)
	if heapAlloc, ok := d.ServerRuntime["heap_alloc_mb"]; ok {
		fmt.Fprintf(&b, "- **App Server 运行时**: HeapAlloc `%v MB` · Goroutines `%v`\n",
			heapAlloc, d.ServerRuntime["goroutines"])
	}

	b.WriteString("\n### 健康判定与触发原因\n")
	if len(d.Health.Reasons) == 0 {
		b.WriteString("- 各项指标均处于健康阈值内。\n")
	} else {
		for _, r := range d.Health.Reasons {
			fmt.Fprintf(&b, "- [%s] %s（当前: `%s`，阈值: `%s`）\n", strings.ToUpper(r.Severity), r.Message, r.Value, r.Threshold)
		}
	}

	b.WriteString("\n### 核心指标\n")
	b.WriteString("| 指标 | 当前值 | 补充明细 |\n")
	b.WriteString("| --- | --- | --- |\n")
	fmt.Fprintf(&b, "| LoAF 卡顿 | %.1f 次/h | 阻塞 %.1fs/h · 峰值 %.1fms · 共 %d 次 |\n",
		d.Loaf.PerHour, d.Loaf.BlockingSecPerHour, d.Loaf.MaxMs, d.Loaf.Count)
	fmt.Fprintf(&b, "| INP 交互延迟 | P95 %.1f ms | P50 %.1fms · 峰值 %.1fms · ≥200ms %d 次 |\n",
		d.INP.P95Ms, d.INP.P50Ms, d.INP.MaxMs, d.INP.PoorCount)
	fmt.Fprintf(&b, "| JS Heap 内存 | P95 %.1f MB | P50 %.1fMB · 峰值 %.1fMB（%d 样本） |\n",
		d.Heap.P95MB, d.Heap.P50MB, d.Heap.MaxMB, d.Heap.SampleCount)
	fmt.Fprintf(&b, "| DOM 节点数 | P95 %d | P50 %d · 峰值 %d · 超 8k 样本 %d 次 |\n",
		d.DOM.P95, d.DOM.P50, d.DOM.Max, d.DOM.Over8kSamples)
	fmt.Fprintf(&b, "| 会话切换延迟 | P95 %.1f ms | P50 %.1fms · 峰值 %.1fms · 共 %d 次 |\n",
		d.SessionSwitches.P95Ms, d.SessionSwitches.P50Ms, d.SessionSwitches.MaxMs, d.SessionSwitches.Count)
	fmt.Fprintf(&b, "| 后端 API & 5xx | %d 次 5xx | 总请求 %d · 4xx/5xx 异常 %d |\n",
		d.API.Total5xx, d.API.TotalRequests, d.API.TotalErrors)
	if d.NativeUI != nil && d.NativeUI.SampleCount > 0 {
		fmt.Fprintf(&b, "| 原生窗口帧耗时 | P95 %.1f ms | P50 %.1fms · 峰值 %.1fms · 掉帧(≥16.7ms) %.1f%% (%d/%d) |\n",
			d.NativeUI.FrameP95Ms, d.NativeUI.FrameP50Ms, d.NativeUI.FrameMaxMs, d.NativeUI.JankRatePct, d.NativeUI.Jank16msCount, d.NativeUI.RepaintedFrames)
		fmt.Fprintf(&b, "| 原生桌面内存 | P95 %.1f MB | 峰值 %.1fMB · GoHeap P95 %.1fMB · 排版 P95 %.1fms |\n",
			d.NativeUI.WorkingSetP95MB, d.NativeUI.WorkingSetMaxMB, d.NativeUI.GoHeapP95MB, d.NativeUI.RenderP95Ms)
	}

	if d.NativeUI != nil && len(d.NativeUI.Windows) > 0 {
		b.WriteString("\n### 原生桌面窗口明细\n")
		b.WriteString("| 窗口 | 重绘帧数 | 帧提交 P50 / P95 / Max (ms) | 掉帧率 | 排版 P95 (ms) | 进程内存 P95 (MB) |\n")
		b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: |\n")
		for _, w := range d.NativeUI.Windows {
			fmt.Fprintf(&b, "| `%s` | %d | %.1f / %.1f / %.1f | %.1f%% | %.1f | %.1f |\n",
				w.Window, w.RepaintedFrames, w.FrameP50Ms, w.FrameP95Ms, w.FrameMaxMs, w.JankRatePct, w.RenderP95Ms, w.WorkingSetP95MB)
		}
	}

	if len(d.API.TopByFrequency) > 0 {
		b.WriteString("\n### 高频 API（Top 5）\n")
		b.WriteString("| 接口 | 调用次数 | P50 (ms) | P95 (ms) | Max (ms) | 5xx |\n")
		b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: |\n")
		for i, ep := range d.API.TopByFrequency {
			if i >= 5 {
				break
			}
			fmt.Fprintf(&b, "| `%s` | %d | %.1f | %.1f | %.1f | %d |\n",
				ep.Route, ep.Count, ep.P50Ms, ep.P95Ms, ep.MaxMs, ep.Count5xx)
		}
	}

	if len(d.API.TopByP95) > 0 {
		b.WriteString("\n### 最慢 API（按 P95 Top 5）\n")
		b.WriteString("| 接口 | P95 (ms) | Max (ms) | 调用次数 | 5xx |\n")
		b.WriteString("| --- | ---: | ---: | ---: | ---: |\n")
		for i, ep := range d.API.TopByP95 {
			if i >= 5 {
				break
			}
			fmt.Fprintf(&b, "| `%s` | %.1f | %.1f | %d | %d |\n",
				ep.Route, ep.P95Ms, ep.MaxMs, ep.Count, ep.Count5xx)
		}
	}

	if len(d.API.TopBy5xx) > 0 {
		b.WriteString("\n### 5xx 错误接口（Top 5）\n")
		for i, ep := range d.API.TopBy5xx {
			if i >= 5 {
				break
			}
			fmt.Fprintf(&b, "- `%s`: **%d 次 5xx**（总调用 %d，P95 %.1fms）\n",
				ep.Route, ep.Count5xx, ep.Count, ep.P95Ms)
		}
	}

	if len(topScripts) > 0 {
		b.WriteString("\n### 主要卡顿脚本（Top 3）\n")
		for _, sc := range topScripts {
			fn := sc.fn
			if fn == "" {
				fn = "(anonymous)"
			}
			fmt.Fprintf(&b, "- `%s` `%s`: 累计 %.1fms（%d 次，峰值 %.1fms）\n",
				sc.script, fn, round1(sc.totalMs), sc.count, round1(sc.maxMs))
		}
	}

	if d.Sources.TelemetryDir != "" || d.Sources.AppLogPath != "" {
		b.WriteString("\n### 本地数据源\n")
		if d.Sources.TelemetryDir != "" {
			fmt.Fprintf(&b, "- `client-perf.jsonl`: `%s`\n", filepath.Join(d.Sources.TelemetryDir, "client-perf.jsonl"))
		}
		if d.Sources.AppLogPath != "" {
			status := "可用"
			if !d.Sources.AppLogAvailable {
				status = "未找到"
			}
			fmt.Fprintf(&b, "- `app.log` (%s): `%s`\n", status, d.Sources.AppLogPath)
		}
	}

	return strings.TrimSpace(b.String())
}

func topHeavyScripts(m map[string]*heavyScriptAcc, limit int) []heavyScriptAcc {
	if len(m) == 0 {
		return nil
	}
	list := make([]heavyScriptAcc, 0, len(m))
	for _, v := range m {
		list = append(list, *v)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].totalMs != list[j].totalMs {
			return list[i].totalMs > list[j].totalMs
		}
		return list[i].script < list[j].script
	})
	if len(list) > limit {
		list = list[:limit]
	}
	return list
}

func readBoundedTailLines(path string, maxBytes int64, handle func(line []byte)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("path is directory")
	}

	skipFirstPartial := false
	if maxBytes > 0 && info.Size() > maxBytes {
		if _, err := f.Seek(info.Size()-maxBytes, io.SeekStart); err != nil {
			return err
		}
		skipFirstPartial = true
	}

	reader := bufio.NewReaderSize(f, 64*1024)
	if skipFirstPartial {
		_, err := reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
	}

	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && len(line) <= maxSingleLogLineBytes {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				handle(trimmed)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func parseTimestamp(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts.UTC(), true
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), true
	}
	return time.Time{}, false
}

func isTrackableAPIPath(rawPath string) bool {
	if !strings.HasPrefix(rawPath, "/api/") {
		return false
	}
	if strings.Contains(rawPath, "/telemetry/") {
		return false
	}
	return true
}

var apiIDParents = map[string]struct{}{
	"sessions":         {},
	"commands":         {},
	"schedules":        {},
	"groups":           {},
	"integrations":     {},
	"attachments":      {},
	"handoffs":         {},
	"background-tasks": {},
	"rtk":              {},
	"agents":           {},
	"connections":      {},
	"jobs":             {},
	"backups":          {},
	"runs":             {},
	"bots":             {},
	"meetings":         {},
	"projects":         {},
	"tasks":            {},
	"approvals":        {},
	"plugins":          {},
}

var apiNonIDKeywords = map[string]struct{}{
	"refresh-activity": {},
	"batch-delete":     {},
	"handoff-curate":   {},
	"preview":          {},
	"upgrade":          {},
	"targets":          {},
	"local-plugin":     {},
	"qr":               {},
	"session":          {},
	"status":           {},
	"summary":          {},
	"health":           {},
	"list":             {},
	"search":           {},
}

func normalizeRouteKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parts := strings.SplitN(trimmed, " ", 2)
	if len(parts) == 2 {
		return strings.ToUpper(strings.TrimSpace(parts[0])) + " " + normalizeAPIPath(strings.TrimSpace(parts[1]))
	}
	return normalizeAPIPath(trimmed)
}

func normalizeAPIPath(rawPath string) string {
	p := strings.TrimSpace(rawPath)
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		p = p[:idx]
	}
	if strings.HasPrefix(p, "/api/v1") {
		p = strings.TrimPrefix(p, "/api/v1")
	}
	if p == "" {
		return "/"
	}
	segments := strings.Split(p, "/")
	for i, seg := range segments {
		if seg == "" {
			continue
		}
		prev := ""
		if i > 0 {
			prev = segments[i-1]
		}
		if _, isParent := apiIDParents[prev]; isParent {
			if _, isKeyword := apiNonIDKeywords[seg]; !isKeyword {
				segments[i] = ":id"
				continue
			}
		}
		if looksLikeIDSegment(seg) {
			segments[i] = ":id"
		}
	}
	out := strings.Join(segments, "/")
	if out == "" {
		return "/"
	}
	return out
}

func looksLikeIDSegment(seg string) bool {
	if len(seg) >= 6 {
		allDigits := true
		for i := 0; i < len(seg); i++ {
			if seg[i] < '0' || seg[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return true
		}
	}
	if len(seg) >= 16 {
		hexOrDash := true
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == '-') {
				hexOrDash = false
				break
			}
		}
		if hexOrDash {
			return true
		}
	}
	return false
}

func sortAndCapEndpoints(items []EndpointStat, less func(a, b EndpointStat) bool) []EndpointStat {
	if len(items) == 0 {
		return []EndpointStat{}
	}
	out := make([]EndpointStat, len(items))
	copy(out, items)
	sort.Slice(out, func(i, j int) bool {
		return less(out[i], out[j])
	})
	if len(out) > topAPILimit {
		out = out[:topAPILimit]
	}
	return out
}

func percentileFloat(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := make([]float64, len(values))
	copy(sorted, values)
	sort.Float64s(sorted)
	idx := int(math.Ceil((p/100.0)*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return round1(sorted[idx])
}

func percentileInt(values []int, p float64) int {
	if len(values) == 0 {
		return 0
	}
	sorted := make([]int, len(values))
	copy(sorted, values)
	sort.Ints(sorted)
	idx := int(math.Ceil((p/100.0)*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func maxFloat(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	m := values[0]
	for _, v := range values[1:] {
		if v > m {
			m = v
		}
	}
	return round1(m)
}

func maxIntSlice(values []int) int {
	if len(values) == 0 {
		return 0
	}
	m := values[0]
	for _, v := range values[1:] {
		if v > m {
			m = v
		}
	}
	return m
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
