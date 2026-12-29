package telemetry

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
)

func newDashboardTestHandler(t *testing.T, telemetryDir, logsDir string, now time.Time) *Handler {
	t.Helper()
	authenticator := auth.New(config.Config{BrowserSecret: "test-secret"}, nil)
	return NewHandler(Options{
		Authorizer:   authenticator,
		TelemetryDir: telemetryDir,
		LogsDir:      logsDir,
		Now:          func() time.Time { return now },
	})
}

func fetchDashboard(t *testing.T, h *Handler, query string) DashboardResponse {
	t.Helper()
	path := ClientPerfDashboardPath
	if query != "" {
		path += "?" + query
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, authedReq(http.MethodGet, path, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for %s, got %d: %s", path, w.Code, w.Body.String())
	}
	var resp DashboardResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal dashboard response: %v\nbody=%s", err, w.Body.String())
	}
	return resp
}

func TestDashboardMatchesAndAuthAndHoursClamp(t *testing.T) {
	if !Matches(http.MethodGet, ClientPerfDashboardPath) {
		t.Fatal("expected GET dashboard path to match")
	}
	if Matches(http.MethodPost, ClientPerfDashboardPath) || Matches(http.MethodDelete, ClientPerfDashboardPath) {
		t.Fatal("expected non-GET methods on dashboard path not to match")
	}

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	h := newDashboardTestHandler(t, filepath.Join(t.TempDir(), "telemetry"), "", now)

	// Unauthenticated request rejected.
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, ClientPerfDashboardPath, nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", unauth.Code)
	}

	// Non-GET on dashboard returns 405.
	postW := httptest.NewRecorder()
	h.ServeHTTP(postW, authedReq(http.MethodPost, ClientPerfDashboardPath, "{}"))
	if postW.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST dashboard, got %d", postW.Code)
	}

	// Hours parsing and clamping: default 24, clamp [1, 168].
	cases := []struct {
		query string
		want  int
	}{
		{"", 24},
		{"hours=0", 1},
		{"hours=-12", 1},
		{"hours=6", 6},
		{"hours=168", 168},
		{"hours=999", 168},
		{"hours=not-a-number", 24},
	}
	for _, tc := range cases {
		resp := fetchDashboard(t, h, tc.query)
		if resp.WindowHours != tc.want {
			t.Fatalf("query %q: expected window_hours=%d, got %d", tc.query, tc.want, resp.WindowHours)
		}
	}
}

func TestDashboardEmptyAndCorruptLineResilience(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	telemetryDir := filepath.Join(root, "data", "telemetry")
	logsDir := filepath.Join(root, "logs")
	if err := os.MkdirAll(telemetryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Empty state returns healthy with non-nil arrays.
	h := newDashboardTestHandler(t, telemetryDir, "", now)
	empty := fetchDashboard(t, h, "hours=6")
	if empty.Health.Grade != "healthy" {
		t.Fatalf("expected healthy on empty dir, got %s", empty.Health.Grade)
	}
	if empty.SampleCount != 0 || empty.ClientCount != 0 {
		t.Fatalf("expected 0 samples/clients, got %d/%d", empty.SampleCount, empty.ClientCount)
	}
	if empty.Trend == nil || len(empty.Trend) != 12 {
		t.Fatalf("expected 12 trend buckets for 6h window, got %d", len(empty.Trend))
	}
	if empty.API.TopByFrequency == nil || empty.API.TopByP95 == nil || empty.API.TopBy5xx == nil || empty.Health.Reasons == nil {
		t.Fatal("expected non-nil slices in JSON response")
	}

	// Write corrupt + truncated lines alongside one valid record in both files.
	validClientLine := fmt.Sprintf(`{"client_id":"c1","surface":"desktop-wails","window_duration_s":30,"server_received_at":%q,"memory":{"js_heap_used_mb":120.5,"dom_nodes":2100}}`,
		now.Add(-10*time.Minute).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(telemetryDir, "client-perf.jsonl"), []byte(
		"not json at all\n{\"broken\":\n"+validClientLine+"\n\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	validAppLog := fmt.Sprintf(`{"time":%q,"level":"INFO","msg":"http request","method":"GET","path":"/api/v1/sessions","status":200,"bytes":2048,"duration_ms":25}`,
		now.Add(-5*time.Minute).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(logsDir, "app.log"), []byte(
		"plain startup banner\n{\"msg\":\"http request\", broken\n"+validAppLog+"\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	resp := fetchDashboard(t, h, "hours=6")
	if resp.SampleCount != 1 || resp.ClientCount != 1 {
		t.Fatalf("expected 1 valid client sample, got samples=%d clients=%d", resp.SampleCount, resp.ClientCount)
	}
	if resp.Sources.CorruptLinesSkipped < 3 {
		t.Fatalf("expected corrupt lines skipped >= 3, got %d", resp.Sources.CorruptLinesSkipped)
	}
	if !resp.Sources.AppLogAvailable || resp.API.TotalRequests != 1 {
		t.Fatalf("expected auto-derived app.log to parse 1 valid request, got available=%v total=%d",
			resp.Sources.AppLogAvailable, resp.API.TotalRequests)
	}
}

func compactJSONLine(t *testing.T, raw string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("invalid test fixture json: %v\n%s", err, raw)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDashboardJSONLAggregationPercentilesAndWindowFilter(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	telemetryDir := filepath.Join(t.TempDir(), "telemetry")
	if err := os.MkdirAll(telemetryDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Write rotated older file (.1) with one out-of-window record (10h ago) and one in-window record (2h ago).
	oldRec := compactJSONLine(t, fmt.Sprintf(`{
		"client_id":"old-client","surface":"desktop-wails","window_duration_s":1800,
		"server_received_at":%q,
		"memory":{"js_heap_used_mb":9999,"dom_nodes":99999},
		"loaf":{"supported":true,"count":500,"blocking_total_ms":50000,"max_ms":2000}
	}`, now.Add(-10*time.Hour).Format(time.RFC3339)))

	rotInWindow := compactJSONLine(t, fmt.Sprintf(`{
		"client_id":"desk-1","surface":"desktop-wails","window_duration_s":1800,
		"server_received_at":%q,
		"memory":{"js_heap_used_mb":100.0,"dom_nodes":3000},
		"loaf":{"supported":true,"count":10,"blocking_total_ms":2000,"max_ms":120,"blocking_max_ms":70},
		"interactions":{"slow_count":2,"poor_200ms_count":0,"max_ms":110,"worst":[{"ms":60},{"ms":110}]},
		"session_switches":{"count":2,"p50_ms":50,"p95_ms":90,"max_ms":90,"recent":[{"ms":50},{"ms":90}]},
		"api":{"routes":[{"route":"GET /sessions","count":40,"errors":1,"p50_ms":12,"p95_ms":45,"max_ms":80,"avg_kb":8.5}]}
	}`, now.Add(-2*time.Hour).Format(time.RFC3339)))

	if err := os.WriteFile(filepath.Join(telemetryDir, "client-perf.1.jsonl"), []byte(oldRec+"\n"+rotInWindow+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write active file with 3 in-window records (total active duration = 1800 + 600*3 = 3600s = 1.0h).
	activeLines := []string{
		compactJSONLine(t, fmt.Sprintf(`{
			"client_id":"desk-1","surface":"desktop-wails","window_duration_s":600,
			"server_received_at":%q,
			"memory":{"js_heap_used_mb":150.0,"dom_nodes":5000},
			"loaf":{"supported":true,"count":8,"blocking_total_ms":1500,"max_ms":180,"blocking_max_ms":130},
			"interactions":{"slow_count":2,"poor_200ms_count":1,"max_ms":210,"worst":[{"ms":140},{"ms":210}]},
			"session_switches":{"count":2,"recent":[{"ms":120},{"ms":180}]},
			"api":{"routes":[{"route":"GET /sessions","count":20,"errors":0,"p50_ms":18,"p95_ms":60,"max_ms":95,"avg_kb":9.0}]}
		}`, now.Add(-90*time.Minute).Format(time.RFC3339))),
		compactJSONLine(t, fmt.Sprintf(`{
			"client_id":"web-2","surface":"web-desktop","window_duration_s":600,
			"server_received_at":%q,
			"memory":{"js_heap_used_mb":null,"dom_nodes":8500},
			"loaf":{"supported":true,"count":6,"blocking_total_ms":1000,"max_ms":95,"blocking_max_ms":45},
			"interactions":{"slow_count":1,"poor_200ms_count":0,"max_ms":90,"worst":[{"ms":90}]},
			"session_switches":{"count":1,"recent":[{"ms":240}]}
		}`, now.Add(-45*time.Minute).Format(time.RFC3339))),
		compactJSONLine(t, fmt.Sprintf(`{
			"client_id":"desk-1","surface":"desktop-wails","window_duration_s":600,
			"server_received_at":%q,
			"memory":{"js_heap_used_mb":260.0,"dom_nodes":9200},
			"loaf":{"supported":true,"count":6,"blocking_total_ms":1500,"max_ms":220,"blocking_max_ms":170},
			"interactions":{"slow_count":1,"poor_200ms_count":1,"max_ms":320,"worst":[{"ms":320}]},
			"session_switches":{"count":1,"recent":[{"ms":310}]}
		}`, now.Add(-15*time.Minute).Format(time.RFC3339))),
	}
	if err := os.WriteFile(filepath.Join(telemetryDir, "client-perf.jsonl"), []byte(strings.Join(activeLines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newDashboardTestHandler(t, telemetryDir, "", now)
	resp := fetchDashboard(t, h, "hours=6")

	// Window filter excluded the 10h-old record.
	if resp.SampleCount != 4 {
		t.Fatalf("expected 4 in-window samples, got %d", resp.SampleCount)
	}
	if resp.ClientCount != 2 {
		t.Fatalf("expected 2 unique clients, got %d", resp.ClientCount)
	}
	if resp.ActiveHours != 1.0 {
		t.Fatalf("expected 1.0 active hours, got %v", resp.ActiveHours)
	}

	// LoAF: count = 10+8+6+6 = 30 in 1.0h -> 30/h; blocking = 2000+1500+1000+1500 = 6000ms = 6.0s -> 6.0s/h; max = 220ms.
	if resp.Loaf.Count != 30 || resp.Loaf.PerHour != 30.0 || resp.Loaf.BlockingSecPerHour != 6.0 || resp.Loaf.MaxMs != 220.0 {
		t.Fatalf("unexpected loaf metrics: %+v", resp.Loaf)
	}

	// INP samples: [60, 90, 110, 140, 210, 320] (len=6) -> p50 idx=2 => 110, p95 idx=5 => 320, max=320, poor=2.
	if resp.INP.P50Ms != 110 || resp.INP.P95Ms != 320 || resp.INP.MaxMs != 320 || resp.INP.PoorCount != 2 {
		t.Fatalf("unexpected inp metrics: %+v", resp.INP)
	}

	// Heap samples (null ignored): [100, 150, 260] -> p50=150, p95=260, max=260, sample_count=3.
	if resp.Heap.SampleCount != 3 || resp.Heap.P50MB != 150 || resp.Heap.P95MB != 260 || resp.Heap.MaxMB != 260 {
		t.Fatalf("unexpected heap metrics: %+v", resp.Heap)
	}

	// DOM samples: [3000, 5000, 8500, 9200] -> p50=5000, p95=9200, max=9200, over_8k=2.
	if resp.DOM.P50 != 5000 || resp.DOM.P95 != 9200 || resp.DOM.Max != 9200 || resp.DOM.Over8kSamples != 2 {
		t.Fatalf("unexpected dom metrics: %+v", resp.DOM)
	}

	// Session switches: [50, 90, 120, 180, 240, 310] -> count=6, p50=120, p95=310, max=310.
	if resp.SessionSwitches.Count != 6 || resp.SessionSwitches.P50Ms != 120 || resp.SessionSwitches.P95Ms != 310 || resp.SessionSwitches.MaxMs != 310 {
		t.Fatalf("unexpected switch metrics: %+v", resp.SessionSwitches)
	}

	// Client-perf API fallback worked.
	if resp.API.Source != "client_perf" || resp.API.TotalRequests != 60 || len(resp.API.TopByFrequency) != 1 {
		t.Fatalf("unexpected client_perf API metrics: %+v", resp.API)
	}

	// Health should be warning (INP P95=320 >= 200 and DOM max=9200 > 8000, no degraded thresholds crossed).
	if resp.Health.Grade != "warning" {
		t.Fatalf("expected warning grade, got %s (%+v)", resp.Health.Grade, resp.Health.Reasons)
	}
	if len(resp.Health.Reasons) < 2 {
		t.Fatalf("expected at least 2 warning reasons (inp & dom), got %+v", resp.Health.Reasons)
	}
}

func TestDashboardAppLogParsingSlow5xxAndTop10(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	// Mirror production layout: <StateDir>/data/telemetry + <StateDir>/logs/app.log
	telemetryDir := filepath.Join(root, "data", "telemetry")
	logsDir := filepath.Join(root, "logs")
	if err := os.MkdirAll(telemetryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var lines []string
	ts := func(minsAgo int) string {
		return now.Add(-time.Duration(minsAgo) * time.Minute).Format(time.RFC3339Nano)
	}
	logLine := func(minsAgo int, method, path string, status int, durMs int, size int) string {
		return fmt.Sprintf(`{"time":%q,"level":"INFO","msg":"http request","method":%q,"path":%q,"status":%d,"bytes":%d,"duration_ms":%d}`,
			ts(minsAgo), method, path, status, size, durMs)
	}

	// Create 12 distinct routes to verify Top 10 cap.
	for i := 1; i <= 12; i++ {
		lines = append(lines, logLine(10, "GET", fmt.Sprintf("/api/v1/route-%02d", i), 200, i*10, 512))
	}
	// Simulate DBX polling storm on normalized IDs.
	for i := 0; i < 3200; i++ {
		lines = append(lines, logLine(20, "GET", fmt.Sprintf("/api/v1/connections/%d/status", 100000+i%5), 200, 15, 256))
	}
	// Simulate slow endpoint with 5xx errors.
	for i := 0; i < 12; i++ {
		status := 200
		if i < 4 {
			status = 502
		}
		lines = append(lines, logLine(15, "POST", fmt.Sprintf("/api/v1/sessions/abcdef0123456789/commands"), status, 1200+i*200, 4096))
	}
	// Noise that must be ignored: static asset, telemetry endpoint, 101 websocket, non-http log, out-of-window log.
	lines = append(lines,
		logLine(5, "GET", "/assets/index.js", 200, 5000, 100000),
		logLine(5, "GET", "/api/v1/telemetry/client-perf/dashboard", 200, 50, 1000),
		logLine(5, "GET", "/api/v1/events", 101, 999999, 0),
		fmt.Sprintf(`{"time":%q,"level":"INFO","msg":"daemon connected"}`, ts(5)),
		logLine(120, "GET", "/api/v1/old-route", 500, 9999, 100), // outside 1h window
	)

	if err := os.WriteFile(filepath.Join(logsDir, "app.log"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pass empty LogsDir to verify automatic <parent-of-telemetryDir>/../logs/app.log discovery!
	h := newDashboardTestHandler(t, telemetryDir, "", now)
	resp := fetchDashboard(t, h, "hours=1")

	if !resp.Sources.AppLogAvailable || resp.API.Source != "app_log" {
		t.Fatalf("expected auto-discovered app_log source, got sources=%+v api.source=%s", resp.Sources, resp.API.Source)
	}
	if resp.API.Total5xx != 4 {
		t.Fatalf("expected 4 5xx errors (excluding out-of-window), got %d", resp.API.Total5xx)
	}
	if len(resp.API.TopByFrequency) != 10 {
		t.Fatalf("expected TopByFrequency capped at 10, got %d", len(resp.API.TopByFrequency))
	}
	if resp.API.TopByFrequency[0].Route != "GET /connections/:id/status" || resp.API.TopByFrequency[0].Count != 3200 {
		t.Fatalf("expected DBX polling route #1 with 3200 calls, got %+v", resp.API.TopByFrequency[0])
	}
	if resp.API.TopByP95[0].Route != "POST /sessions/:id/commands" || resp.API.TopByP95[0].P95Ms < 3000 {
		t.Fatalf("expected slow command route #1 by P95, got %+v", resp.API.TopByP95[0])
	}
	if len(resp.API.TopBy5xx) != 1 || resp.API.TopBy5xx[0].Count5xx != 4 {
		t.Fatalf("expected 1 route in TopBy5xx with 4 errors, got %+v", resp.API.TopBy5xx)
	}
	// Polling storm (>=3000 calls) + slow API (P95 >= 3000ms) -> degraded.
	if resp.Health.Grade != "degraded" {
		t.Fatalf("expected degraded grade, got %s (%+v)", resp.Health.Grade, resp.Health.Reasons)
	}
	// Markdown snapshot contains key tables and triggered reasons.
	for _, want := range []string{
		"Astrorder 性能自检摘要（最近 1h）",
		"DEGRADED",
		"GET /connections/:id/status",
		"POST /sessions/:id/commands",
		"5xx 错误接口",
	} {
		if !strings.Contains(resp.MarkdownSnapshot, want) {
			t.Fatalf("expected markdown_snapshot to contain %q\nsnapshot:\n%s", want, resp.MarkdownSnapshot)
		}
	}
}

func TestDashboardHealthGradesHealthyWarningDegraded(t *testing.T) {
	healthy := evaluateHealth(24, 3600,
		LoafMetrics{Count: 5, PerHour: 5, BlockingSecPerHour: 0.4, MaxMs: 90},
		INPMetrics{P50Ms: 40, P95Ms: 85, MaxMs: 120, PoorCount: 0},
		HeapMetrics{P50MB: 120, P95MB: 180, MaxMB: 210, SampleCount: 10},
		DOMMetrics{P50: 2200, P95: 3400, Max: 4100, Over8kSamples: 0, SampleCount: 10},
		SessionSwitchMetrics{Count: 8, P50Ms: 60, P95Ms: 140, MaxMs: 180},
		APIMetrics{
			TotalRequests: 200,
			Total5xx:      0,
			TopByP95: []EndpointStat{
				{Route: "POST /plugins/:id/query", Count: 4, P95Ms: 6718},
				{Route: "POST /ext/colab-compute/refresh", Count: 3, P95Ms: 2235},
			},
		},
		nil,
	)
	if healthy.Grade != "healthy" || len(healthy.Reasons) != 0 {
		t.Fatalf("expected healthy with 0 reasons, got %+v", healthy)
	}

	warning := evaluateHealth(24, 3600,
		LoafMetrics{Count: 10, PerHour: 10, BlockingSecPerHour: 1.0, MaxMs: 120},
		INPMetrics{P50Ms: 80, P95Ms: 150, MaxMs: 180, PoorCount: 0},
		HeapMetrics{P50MB: 200, P95MB: 400, MaxMB: 450, SampleCount: 10}, // P95 >= 384 -> warning
		DOMMetrics{P50: 3000, P95: 7000, Max: 8500, Over8kSamples: 1, SampleCount: 10},
		SessionSwitchMetrics{Count: 5, P50Ms: 120, P95Ms: 200},
		APIMetrics{TotalRequests: 300, Total5xx: 2},
		nil,
	)
	if warning.Grade != "warning" || len(warning.Reasons) != 3 {
		t.Fatalf("expected warning with 3 reasons (5xx, dom, heap), got %+v", warning)
	}

	degraded := evaluateHealth(24, 3600,
		LoafMetrics{Count: 200, PerHour: 200, BlockingSecPerHour: 45, MaxMs: 1400},
		INPMetrics{P50Ms: 180, P95Ms: 620, MaxMs: 900, PoorCount: 14},
		HeapMetrics{P50MB: 500, P95MB: 820, MaxMB: 1100, SampleCount: 10},
		DOMMetrics{P50: 12000, P95: 25000, Max: 35000, Over8kSamples: 10, SampleCount: 10},
		SessionSwitchMetrics{Count: 5, P50Ms: 600, P95Ms: 1800},
		APIMetrics{TotalRequests: 20000, Total5xx: 15},
		nil,
	)
	if degraded.Grade != "degraded" || len(degraded.Reasons) < 5 {
		t.Fatalf("expected degraded with multiple reasons, got %+v", degraded)
	}
	if degraded.Reasons[0].Severity != "degraded" {
		t.Fatalf("expected degraded reasons sorted first, got %+v", degraded.Reasons)
	}
}

func TestDashboardConcurrentAccessRaceSafe(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	telemetryDir := filepath.Join(t.TempDir(), "telemetry")
	h := newDashboardTestHandler(t, telemetryDir, "", now)

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				body := fmt.Sprintf(`{"client_id":"c-%d","surface":"desktop-wails","window_duration_s":30,"memory":{"js_heap_used_mb":120.5,"dom_nodes":2500},"loaf":{"count":1,"blocking_total_ms":40,"max_ms":90}}`, id)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, authedReq(http.MethodPost, ClientPerfPath, body))
				if w.Code != http.StatusAccepted {
					t.Errorf("ingest failed: %d", w.Code)
				}
			}
		}(i)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, authedReq(http.MethodGet, ClientPerfDashboardPath+"?hours=6", ""))
				if w.Code != http.StatusOK {
					t.Errorf("dashboard GET failed: %d", w.Code)
				}
			}
		}()
	}
	wg.Wait()
}

func TestReadBoundedTailLinesAndHybridMerge(t *testing.T) {
	// Verify bounded tail skips the mid-line truncation cleanly and reads trailing complete lines.
	p := filepath.Join(t.TempDir(), "tail.jsonl")
	var sb strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&sb, "{\"idx\":%d,\"pad\":\"abcdefghijklmnopqrstuvwxyz0123456789\"}\n", i)
	}
	if err := os.WriteFile(p, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	var seen []int
	if err := readBoundedTailLines(p, 200, func(line []byte) {
		var row struct {
			Idx int `json:"idx"`
		}
		if err := json.Unmarshal(line, &row); err != nil {
			t.Errorf("expected complete JSON line after tail seek, got %q: %v", string(line), err)
			return
		}
		seen = append(seen, row.Idx)
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) == 0 || seen[len(seen)-1] != 49 {
		t.Fatalf("expected trailing line idx=49, got %v", seen)
	}

	// Verify explicit LogsDir + hybrid merge (server route wins over duplicate client route; client-only route preserved).
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	telemetryDir := filepath.Join(t.TempDir(), "t")
	customLogsDir := filepath.Join(t.TempDir(), "custom-logs")
	if err := os.MkdirAll(telemetryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(customLogsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	clientRec := compactJSONLine(t, fmt.Sprintf(`{
		"client_id":"c1","surface":"web-desktop","window_duration_s":60,
		"server_received_at":%q,
		"api":{"routes":[
			{"route":"GET /sessions","count":5,"errors":0,"p50_ms":10,"p95_ms":20,"max_ms":30},
			{"route":"GET /client-only","count":12,"errors":1,"p50_ms":35,"p95_ms":90,"max_ms":110}
		]}
	}`, now.Add(-5*time.Minute).Format(time.RFC3339)))
	if err := os.WriteFile(filepath.Join(telemetryDir, "client-perf.jsonl"), []byte(clientRec+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appLogLine := fmt.Sprintf(`{"time":%q,"level":"INFO","msg":"http request","method":"GET","path":"/api/v1/sessions","status":200,"bytes":1024,"duration_ms":42}`,
		now.Add(-5*time.Minute).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(customLogsDir, "app.log"), []byte(appLogLine+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newDashboardTestHandler(t, telemetryDir, customLogsDir, now)
	resp := fetchDashboard(t, h, "hours=1")
	if resp.API.Source != "hybrid" {
		t.Fatalf("expected hybrid API source, got %s", resp.API.Source)
	}
	if len(resp.API.TopByFrequency) != 2 {
		t.Fatalf("expected 2 merged routes without duplication, got %+v", resp.API.TopByFrequency)
	}
	if resp.API.TotalRequests != 13 {
		t.Fatalf("expected 1 (server GET /sessions) + 12 (client GET /client-only) = 13, got %d", resp.API.TotalRequests)
	}
}

func TestDashboardExcludesBinaryDownloadsFromSlowAPIAlert(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 13, 0, 0, time.UTC)
	telemetryDir := filepath.Join(t.TempDir(), "telemetry")
	logsDir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(telemetryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var logLines strings.Builder
	for i := 0; i < 3; i++ {
		ts := now.Add(-time.Duration(i+1) * time.Minute).Format(time.RFC3339)
		fmt.Fprintf(&logLines, `{"time":%q,"level":"INFO","msg":"http request","method":"GET","path":"/api/v1/audio/companion/download","status":200,"bytes":19324928,"duration_ms":19178}`+"\n", ts)
		fmt.Fprintf(&logLines, `{"time":%q,"level":"INFO","msg":"http request","method":"GET","path":"/api/v1/attachments/abc123def456","status":200,"bytes":8388608,"duration_ms":6500}`+"\n", ts)
		fmt.Fprintf(&logLines, `{"time":%q,"level":"INFO","msg":"http request","method":"GET","path":"/api/v1/files/raw","status":200,"bytes":4194304,"duration_ms":4800}`+"\n", ts)
		fmt.Fprintf(&logLines, `{"time":%q,"level":"INFO","msg":"http request","method":"GET","path":"/api/v1/sessions","status":200,"bytes":1024,"duration_ms":18}`+"\n", ts)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "app.log"), []byte(logLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newDashboardTestHandler(t, telemetryDir, logsDir, now)
	resp := fetchDashboard(t, h, "hours=1")
	if resp.Health.Grade != "healthy" {
		t.Fatalf("expected binary downloads not to trigger degraded/warning health, got grade=%s reasons=%+v", resp.Health.Grade, resp.Health.Reasons)
	}
}

func TestDashboardAggregatesNativeDesktopTelemetryAndHealth(t *testing.T) {
	now := time.Date(2026, 12, 25, 6, 30, 0, 0, time.UTC)
	telemetryDir := filepath.Join(t.TempDir(), "telemetry")
	if err := os.MkdirAll(telemetryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec1 := compactJSONLine(t, fmt.Sprintf(`{
		"client_id":"native-noosphere-chat-100","surface":"desktop_native","route":"/native/noosphere-chat","window_duration_s":30,
		"server_received_at":%q,
		"session_switches":{"count":2,"p50_ms":80,"p95_ms":140,"max_ms":140,"recent":[{"cached":false,"messages":10,"ms":80,"route":"/native/noosphere-chat"},{"cached":false,"messages":10,"ms":140,"route":"/native/noosphere-chat"}]},
		"native_ui":{
			"window":"noosphere-chat","repainted_frames":120,"partial_frames":20,"jank_16ms_count":2,"severe_50ms_count":0,
			"frame_p50_ms":1.2,"frame_p95_ms":4.5,"frame_max_ms":19.8,
			"render_count":2,"render_p95_ms":24.0,"render_max_ms":24.0,"stream_flushes":6,
			"go_heap_alloc_mb":48.2,"go_heap_inuse_mb":64.0,"working_set_mb":112.5,"private_mb":128.0,"goroutines":42
		}
	}`, now.Add(-2*time.Minute).Format(time.RFC3339)))
	rec2 := compactJSONLine(t, fmt.Sprintf(`{
		"client_id":"native-quick-hud-100","surface":"desktop_native","route":"/native/quick-hud","window_duration_s":30,
		"server_received_at":%q,
		"native_ui":{
			"window":"quick-hud","repainted_frames":40,"partial_frames":5,"jank_16ms_count":18,"severe_50ms_count":12,
			"frame_p50_ms":14.0,"frame_p95_ms":42.5,"frame_max_ms":72.0,
			"render_count":1,"render_p95_ms":12.0,"render_max_ms":12.0,"stream_flushes":0,
			"go_heap_alloc_mb":510.0,"go_heap_inuse_mb":600.0,"working_set_mb":1150.0,"private_mb":1200.0,"goroutines":48
		}
	}`, now.Add(-1*time.Minute).Format(time.RFC3339)))

	if err := os.WriteFile(filepath.Join(telemetryDir, "client-perf.jsonl"), []byte(rec1+"\n"+rec2+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newDashboardTestHandler(t, telemetryDir, "", now)
	resp := fetchDashboard(t, h, "hours=1")
	if resp.NativeUI == nil {
		t.Fatal("expected native_ui block in dashboard response")
	}
	if resp.NativeUI.SampleCount != 2 || resp.NativeUI.RepaintedFrames != 160 || resp.NativeUI.Jank16msCount != 20 || resp.NativeUI.Severe50msCount != 12 {
		t.Fatalf("unexpected native_ui totals: %+v", resp.NativeUI)
	}
	if len(resp.NativeUI.Windows) != 2 || resp.NativeUI.Windows[0].Window != "noosphere-chat" {
		t.Fatalf("unexpected per-window native stats: %+v", resp.NativeUI.Windows)
	}
	if resp.SessionSwitches.Count != 2 {
		t.Fatalf("expected native session switches to merge into session_switches, got %+v", resp.SessionSwitches)
	}
	if resp.Health.Grade != "degraded" {
		t.Fatalf("expected degraded health for severe jank & >1GB native WorkingSet, got %s (%+v)", resp.Health.Grade, resp.Health.Reasons)
	}
	var sawJank, sawMem bool
	for _, r := range resp.Health.Reasons {
		if r.Code == "native_jank_severe" {
			sawJank = true
		}
		if r.Code == "native_mem_severe" {
			sawMem = true
		}
	}
	if !sawJank || !sawMem {
		t.Fatalf("expected native_jank_severe and native_mem_severe reasons, got %+v", resp.Health.Reasons)
	}
	if !strings.Contains(resp.MarkdownSnapshot, "原生窗口帧耗时") || !strings.Contains(resp.MarkdownSnapshot, "原生桌面窗口明细") {
		t.Fatalf("expected markdown snapshot to contain native UI summary, got:\n%s", resp.MarkdownSnapshot)
	}
}
