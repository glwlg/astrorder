// Package decision provides a unified, sensitivity-aware, cached System One (Jev)
// decision model engine shared across Astrorder subsystems (Noosphere PreFlight,
// Assimilation, Open Loops, Say-Do Gap, Concierge Realm Routing, Web Sentinel Noise
// Gating, IM Bridge Intent Routing, and DBX SQL Risk Auditing).
package decision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/store"
)

const (
	defaultCacheLimit = 256
	defaultCacheTTL   = 5 * time.Minute
	defaultTimeout    = 10 * time.Second
)

var (
	// ErrUnconfigured indicates no System One / Jev decision model is configured.
	ErrUnconfigured = errors.New("decision model unconfigured")
	// ErrBlockedExternal indicates the configured decision model points to an unmasked
	// external endpoint while the caller requires a sensitive-safe channel.
	ErrBlockedExternal = errors.New("decision model blocked by sensitive-channel guard")
)

// ChoiceAnswer holds one parsed decision model choice plus optional calibrated confidence.
type ChoiceAnswer struct {
	Choice        string  `json:"choice"`
	Confidence    float64 `json:"confidence,omitempty"`
	HasConfidence bool    `json:"has_confidence,omitempty"`
}

// EndpointInfo describes the resolved System One endpoint and its channel safety classification.
type EndpointInfo struct {
	Endpoint         browser.JevEndpoint
	Mode             string // "gateway" | "official"
	Channel          string // "masked_gateway" | "external_unmasked" | "local_only"
	SafeForSensitive bool
	Configured       bool
	BlockedExternal  bool
}

// EvalRequest configures one decision model evaluation call.
type EvalRequest struct {
	Feature            string
	State              any
	Images             []ImageInput
	Questions          map[string]any
	CacheKey           string
	CacheTTL           time.Duration
	Timeout            time.Duration
	RequireSafeChannel bool
	AllowExternal      bool
	HTTPClient         *http.Client
}

// EvalResult holds parsed answers, channel metadata, and call latency.
type EvalResult struct {
	Answers         map[string]ChoiceAnswer
	RawAnswers      map[string]any
	Model           string
	Channel         string
	Cached          bool
	LatencyMs       int64
	Configured      bool
	BlockedExternal bool
}

// FeatureStats tracks per-feature decision model telemetry.
type FeatureStats struct {
	Calls           int64 `json:"calls"`
	ImageCalls      int64 `json:"image_calls,omitempty"`
	Successes       int64 `json:"successes"`
	CacheHits       int64 `json:"cache_hits"`
	Errors          int64 `json:"errors"`
	BlockedExternal int64 `json:"blocked_external"`
	TotalLatencyMs  int64 `json:"total_latency_ms"`
	AvgLatencyMs    int64 `json:"avg_latency_ms"`
}

// StatsSnapshot summarizes engine-wide and per-feature telemetry.
type StatsSnapshot struct {
	TotalCalls      int64                   `json:"total_calls"`
	TotalImageCalls int64                   `json:"total_image_calls,omitempty"`
	TotalSuccesses  int64                   `json:"total_successes"`
	TotalCacheHits  int64                   `json:"total_cache_hits"`
	TotalErrors     int64                   `json:"total_errors"`
	BlockedExternal int64                   `json:"blocked_external"`
	AvgLatencyMs    int64                   `json:"avg_latency_ms"`
	ByFeature       map[string]FeatureStats `json:"by_feature"`
}

type cacheEntry struct {
	answers    map[string]ChoiceAnswer
	rawAnswers map[string]any
	model      string
	channel    string
	expiresAt  time.Time
}

// Engine executes cached, sensitivity-guarded System One decision evaluations.
type Engine struct {
	mu         sync.Mutex
	maxEntries int
	order      []string
	cache      map[string]cacheEntry
	stats      map[string]*FeatureStats
	now        func() time.Time
}

// DefaultEngine is the process-wide shared decision engine with LRU caching & telemetry.
var DefaultEngine = NewEngine(defaultCacheLimit)

// NewEngine creates an isolated Engine instance (useful for tests or dedicated caches).
func NewEngine(maxEntries int) *Engine {
	if maxEntries <= 0 {
		maxEntries = defaultCacheLimit
	}
	return &Engine{
		maxEntries: maxEntries,
		cache:      make(map[string]cacheEntry, 32),
		stats:      make(map[string]*FeatureStats, 12),
		now:        time.Now,
	}
}

// Evaluate calls DefaultEngine.Evaluate.
func Evaluate(ctx context.Context, st *store.Store, req EvalRequest) (EvalResult, error) {
	return DefaultEngine.Evaluate(ctx, st, req)
}

// ResolveEndpoint resolves the active System One endpoint and evaluates channel safety
// against the user's explicit SensitiveSafe toggle on the underlying gateway provider.
func ResolveEndpoint(ctx context.Context, st *store.Store, requireSafe, allowExternal bool) EndpointInfo {
	if st == nil {
		return EndpointInfo{Channel: "local_only"}
	}
	cfg, err := browser.GetJevConfig(ctx, st)
	if err != nil {
		return EndpointInfo{Channel: "local_only"}
	}
	endpoint, err := browser.ResolveJevConfig(ctx, st, cfg, nil)
	if err != nil || strings.TrimSpace(endpoint.URL) == "" || (strings.TrimSpace(endpoint.APIKey) == "" && !aiprovider.IsPrivateEndpoint(endpoint.URL)) {
		return EndpointInfo{Channel: "local_only"}
	}

	safe := false
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "gateway" {
		baseWithoutSuffix := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(endpoint.URL, "/"), "/systemone"), "/")
		matchedExplicit := false
		if provCfg, pErr := aiprovider.LoadConfig(ctx, st); pErr == nil {
			for _, p := range provCfg.Providers {
				pBase := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
				if pBase != "" && strings.EqualFold(pBase, baseWithoutSuffix) && p.SensitiveSafe != nil {
					safe = *p.SensitiveSafe
					matchedExplicit = true
					break
				}
			}
		}
		if !matchedExplicit {
			safe = aiprovider.IsPrivateEndpoint(endpoint.URL)
		}
	} else {
		safe = aiprovider.IsPrivateEndpoint(endpoint.URL)
	}

	channel := "external_unmasked"
	if safe {
		channel = "masked_gateway"
	}
	blocked := requireSafe && !safe && !allowExternal
	return EndpointInfo{
		Endpoint:         endpoint,
		Mode:             mode,
		Channel:          channel,
		SafeForSensitive: safe,
		Configured:       true,
		BlockedExternal:  blocked,
	}
}

// Evaluate runs a System One structured decision query with sensitivity protection,
// bounded LRU caching, timeout control, and telemetry tracking.
func (e *Engine) Evaluate(ctx context.Context, st *store.Store, req EvalRequest) (EvalResult, error) {
	feature := strings.TrimSpace(req.Feature)
	if feature == "" {
		feature = "generic"
	}
	info := ResolveEndpoint(ctx, st, req.RequireSafeChannel, req.AllowExternal)
	if !info.Configured {
		return EvalResult{
			Channel:    info.Channel,
			Configured: false,
		}, ErrUnconfigured
	}
	if info.BlockedExternal {
		e.recordBlocked(feature)
		return EvalResult{
			Model:           info.Endpoint.Model,
			Channel:         info.Channel,
			Configured:      true,
			BlockedExternal: true,
		}, ErrBlockedExternal
	}
	if len(req.Questions) == 0 {
		return EvalResult{
			Model:      info.Endpoint.Model,
			Channel:    info.Channel,
			Configured: true,
		}, errors.New("decision: questions are required")
	}

	preparedImages, imgErr := PrepareImages(req.Images)
	if imgErr != nil {
		return EvalResult{
			Model:      info.Endpoint.Model,
			Channel:    info.Channel,
			Configured: true,
		}, imgErr
	}
	hasImages := len(preparedImages) > 0
	imageURIs := make([]string, 0, len(preparedImages))
	imageHashes := make([]string, 0, len(preparedImages))
	for _, img := range preparedImages {
		imageURIs = append(imageURIs, img.DataURI)
		imageHashes = append(imageHashes, img.SHA16)
	}

	fullCacheKey := ""
	if ck := strings.TrimSpace(req.CacheKey); ck != "" {
		if len(imageHashes) > 0 {
			ck += "|img:" + strings.Join(imageHashes, ",")
		}
		fullCacheKey = info.Endpoint.URL + "\x00" + info.Endpoint.Model + "\x00" + feature + "\x00" + ck
		if cached, ok := e.getCached(fullCacheKey); ok {
			e.recordCacheHit(feature, hasImages)
			return EvalResult{
				Answers:    cloneChoiceAnswers(cached.answers),
				RawAnswers: cached.rawAnswers,
				Model:      cached.model,
				Channel:    cached.channel,
				Cached:     true,
				Configured: true,
			}, nil
		}
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := req.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: timeout + 2*time.Second}
	}
	planner := &browser.JevPlanner{
		Client:   client,
		JevKey:   info.Endpoint.APIKey,
		JevURL:   info.Endpoint.URL,
		JevModel: info.Endpoint.Model,
	}

	start := e.now()
	rawResp, err := planner.InvokeJevHTTPWithImages(callCtx, req.State, imageURIs, req.Questions)
	latencyMs := e.now().Sub(start).Milliseconds()
	if latencyMs < 0 {
		latencyMs = 0
	}
	if err != nil {
		e.recordError(feature, hasImages, latencyMs)
		return EvalResult{
			Model:      info.Endpoint.Model,
			Channel:    info.Channel,
			LatencyMs:  latencyMs,
			Configured: true,
		}, err
	}

	rawAnswers, _ := rawResp["answers"].(map[string]any)
	if len(rawAnswers) == 0 {
		e.recordError(feature, hasImages, latencyMs)
		return EvalResult{
			Model:      info.Endpoint.Model,
			Channel:    info.Channel,
			LatencyMs:  latencyMs,
			Configured: true,
		}, fmt.Errorf("决策模型未返回有效 answers")
	}

	parsed := make(map[string]ChoiceAnswer, len(rawAnswers))
	for key, val := range rawAnswers {
		ansMap, _ := val.(map[string]any)
		parsed[key] = extractChoiceAnswer(ansMap)
	}

	e.recordSuccess(feature, hasImages, latencyMs)
	if fullCacheKey != "" {
		ttl := req.CacheTTL
		if ttl <= 0 {
			ttl = defaultCacheTTL
		}
		e.setCached(fullCacheKey, cacheEntry{
			answers:    cloneChoiceAnswers(parsed),
			rawAnswers: rawAnswers,
			model:      info.Endpoint.Model,
			channel:    info.Channel,
			expiresAt:  e.now().Add(ttl),
		})
	}

	return EvalResult{
		Answers:    parsed,
		RawAnswers: rawAnswers,
		Model:      info.Endpoint.Model,
		Channel:    info.Channel,
		LatencyMs:  latencyMs,
		Configured: true,
	}, nil
}

// Choice extracts one named ChoiceAnswer safely.
func (r EvalResult) Choice(name string) ChoiceAnswer {
	if r.Answers == nil {
		return ChoiceAnswer{}
	}
	return r.Answers[name]
}

// ResetCache clears cached entries (helpful after principles/realms change or in tests).
func (e *Engine) ResetCache() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cache = make(map[string]cacheEntry, 32)
	e.order = nil
}

// Stats returns a thread-safe snapshot of telemetry counters.
func (e *Engine) Stats() StatsSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	snap := StatsSnapshot{
		ByFeature: make(map[string]FeatureStats, len(e.stats)),
	}
	var totalLat int64
	var totalRemote int64
	for feat, st := range e.stats {
		cp := *st
		remote := cp.Successes + cp.Errors
		if remote > 0 {
			cp.AvgLatencyMs = cp.TotalLatencyMs / remote
		}
		snap.ByFeature[feat] = cp
		snap.TotalCalls += cp.Calls
		snap.TotalImageCalls += cp.ImageCalls
		snap.TotalSuccesses += cp.Successes
		snap.TotalCacheHits += cp.CacheHits
		snap.TotalErrors += cp.Errors
		snap.BlockedExternal += cp.BlockedExternal
		totalLat += cp.TotalLatencyMs
		totalRemote += remote
	}
	if totalRemote > 0 {
		snap.AvgLatencyMs = totalLat / totalRemote
	}
	return snap
}

func (e *Engine) featureLocked(feature string) *FeatureStats {
	st, ok := e.stats[feature]
	if !ok {
		st = &FeatureStats{}
		e.stats[feature] = st
	}
	return st
}

func (e *Engine) recordBlocked(feature string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.featureLocked(feature)
	st.Calls++
	st.BlockedExternal++
}

func (e *Engine) recordCacheHit(feature string, hasImages bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.featureLocked(feature)
	st.Calls++
	if hasImages {
		st.ImageCalls++
	}
	st.CacheHits++
	st.Successes++
}

func (e *Engine) recordSuccess(feature string, hasImages bool, latencyMs int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.featureLocked(feature)
	st.Calls++
	if hasImages {
		st.ImageCalls++
	}
	st.Successes++
	st.TotalLatencyMs += latencyMs
}

func (e *Engine) recordError(feature string, hasImages bool, latencyMs int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.featureLocked(feature)
	st.Calls++
	if hasImages {
		st.ImageCalls++
	}
	st.Errors++
	st.TotalLatencyMs += latencyMs
}

func (e *Engine) getCached(key string) (cacheEntry, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	entry, ok := e.cache[key]
	if !ok {
		return cacheEntry{}, false
	}
	if e.now().After(entry.expiresAt) {
		delete(e.cache, key)
		return cacheEntry{}, false
	}
	return entry, true
}

func (e *Engine) setCached(key string, entry cacheEntry) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.cache[key]; !exists {
		if len(e.order) >= e.maxEntries {
			evict := e.order[0]
			e.order = e.order[1:]
			delete(e.cache, evict)
		}
		e.order = append(e.order, key)
	}
	e.cache[key] = entry
}

func extractChoiceAnswer(answer map[string]any) ChoiceAnswer {
	if answer == nil {
		return ChoiceAnswer{}
	}
	rawChoice, _ := answer["choice"].(string)
	out := ChoiceAnswer{
		Choice: strings.ToLower(strings.TrimSpace(rawChoice)),
	}
	if rawConf, exists := answer["confidence"]; exists && rawConf != nil {
		switch v := rawConf.(type) {
		case float64:
			out.Confidence, out.HasConfidence = clamp01(v), true
		case json.Number:
			if f, err := v.Float64(); err == nil {
				out.Confidence, out.HasConfidence = clamp01(f), true
			}
		}
	}
	return out
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func cloneChoiceAnswers(src map[string]ChoiceAnswer) map[string]ChoiceAnswer {
	if src == nil {
		return nil
	}
	dst := make(map[string]ChoiceAnswer, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
