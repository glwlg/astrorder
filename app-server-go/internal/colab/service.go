package colab

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

type persistedRuntimeMeta struct {
	CreatedAt      string `json:"created_at,omitempty"`
	RelayProtected bool   `json:"relay_protected,omitempty"`
	RelayCount     int    `json:"relay_count,omitempty"`
	DriveMounted   bool   `json:"drive_mounted,omitempty"`
	DriveCachePath string `json:"drive_cache_path,omitempty"`
}

type persistedState struct {
	Version                int                             `json:"version"`
	Settings               Settings                        `json:"settings"`
	Jobs                   []ComputeJob                    `json:"jobs,omitempty"`
	RuntimeMeta            map[string]persistedRuntimeMeta `json:"runtime_meta,omitempty"`
	ObservedRates          map[string]float64              `json:"observed_rates,omitempty"`
	DriveVerifiedEmail     string                          `json:"drive_verified_email,omitempty"`
	DriveVerifiedAt        string                          `json:"drive_verified_at,omitempty"`
	DriveVerifiedCachePath string                          `json:"drive_verified_cache_path,omitempty"`
}

// Service manages Google Colab OAuth credentials, quota telemetry, active runtimes,
// anti-abuse GPU acquisition queues, remote Jupyter execution, and workspace artifact sync.
type Service struct {
	options Options
	storage *pluginhost.Storage
	auth    *AuthManager
	client  *Client
	jupyter *JupyterClient

	parentCtx    context.Context
	parentCancel context.CancelFunc

	mu                     sync.Mutex
	notifier               SessionNotifier
	botDispatcher          BotDispatcher
	eventPublisher         EventPublisher
	settings               Settings
	account                AccountStatus
	quota                  *QuotaInfo
	driveVerifiedEmail     string
	driveVerifiedAt        string
	driveVerifiedCachePath string
	drivePreauth           *DrivePreauthStatus
	drivePreauthCancel     context.CancelFunc
	runtimes               map[string]*RuntimeInstance
	runtimeMeta            map[string]persistedRuntimeMeta
	observedRates          map[string]float64
	runtimeCancels         map[string]context.CancelFunc
	activeExecs            map[string]int
	jobs                   map[string]*ComputeJob
	jobOrder               []string
	jobCancels             map[string]context.CancelFunc
	jobFallbackSignals     map[string]chan struct{}
	driveAuthWaiters       map[string]chan struct{}
	cachedHTTPClient       *http.Client
	cachedWSClient         *http.Client
	cachedProxyURL         string
	pluginEnabledOverride  *bool
	closed                 bool
	wg                     sync.WaitGroup
}

// NewService initializes the builtin Google Colab compute plugin service.
func NewService(opts Options) *Service {
	parentCtx := opts.Context
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)

	st := pluginhost.NewStorage(opts.Store, "")
	s := &Service{
		options:            opts,
		storage:            st,
		parentCtx:          ctx,
		parentCancel:       cancel,
		notifier:           opts.SessionNotifier,
		botDispatcher:      opts.BotDispatcher,
		eventPublisher:     opts.EventPublisher,
		settings:           DefaultSettings(),
		runtimes:           map[string]*RuntimeInstance{},
		runtimeMeta:        map[string]persistedRuntimeMeta{},
		observedRates:      map[string]float64{},
		runtimeCancels:     map[string]context.CancelFunc{},
		activeExecs:        map[string]int{},
		jobs:               map[string]*ComputeJob{},
		jobCancels:         map[string]context.CancelFunc{},
		jobFallbackSignals: map[string]chan struct{}{},
		driveAuthWaiters:   map[string]chan struct{}{},
	}
	s.auth = NewAuthManager(st, opts.OAuthTokenURI, opts.UserInfoURI, s.httpClient)
	s.client = NewClient(s.auth, opts.ColabDomain, opts.ColabPAAPI, opts.ColabPublicAPI, s.httpClient)
	s.jupyter = NewJupyterClient(s.httpClient)
	s.jupyter.wsHTTPClient = s.wsHTTPClient

	s.loadPersistedState(context.Background())
	if acc, err := s.auth.Status(context.Background()); err == nil {
		s.mu.Lock()
		s.account = acc
		s.mu.Unlock()
	}
	if s.isPluginEnabled(context.Background()) {
		s.resumePersistedQueuedJobs()
		s.reattachPersistedRunningRuntimes()
	}
	return s
}

func (s *Service) isPluginEnabled(ctx context.Context) bool {
	if s == nil {
		return false
	}
	if s.options.IsEnabled != nil {
		return s.options.IsEnabled(ctx)
	}
	s.mu.Lock()
	override := s.pluginEnabledOverride
	s.mu.Unlock()
	if override != nil {
		return *override
	}
	if s.options.Store != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		if pref, err := s.options.Store.GetPreference(ctx, store.PrefPluginsEnabled); err == nil && pref.Exists {
			if saved, ok := pref.Value.(map[string]any); ok {
				if flag, exists := saved[PluginID].(bool); exists {
					return flag
				}
			}
		}
	}
	return true
}

// SetSessionNotifier binds the Astrorder Agent session wakeup notifier.
func (s *Service) SetSessionNotifier(n SessionNotifier) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.notifier = n
	s.mu.Unlock()
}

// SetBotDispatcher binds Astrorder's specialist Bots service for post-acquisition GPU handoff.
func (s *Service) SetBotDispatcher(d BotDispatcher) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.botDispatcher = d
	s.mu.Unlock()
}

// SetEventPublisher binds Astrorder's global EventHub for native notifications (Dynamic Island / Desktop / Push).
func (s *Service) SetEventPublisher(p EventPublisher) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.eventPublisher = p
	s.mu.Unlock()
}

// ListBots returns available Astrorder specialist Bots selectable as Colab GPU handoff targets.
func (s *Service) ListBots(ctx context.Context) ([]BotOption, error) {
	s.mu.Lock()
	d := s.botDispatcher
	s.mu.Unlock()
	if d == nil {
		return []BotOption{}, nil
	}
	items, err := d.ListBots(ctx)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []BotOption{}, nil
	}
	return items, nil
}

func (s *Service) httpClient() *http.Client {
	if s.options.HTTPClient != nil {
		return s.options.HTTPClient
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	proxyRaw := strings.TrimSpace(s.settings.ProxyURL)
	if s.cachedHTTPClient != nil && s.cachedProxyURL == proxyRaw {
		return s.cachedHTTPClient
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if proxyRaw != "" {
		if parsed, err := url.Parse(proxyRaw); err == nil && parsed.Scheme != "" {
			transport.Proxy = http.ProxyURL(parsed)
		}
	} else {
		transport.Proxy = http.ProxyFromEnvironment
	}
	cli := &http.Client{
		Transport: transport,
		Timeout:   90 * time.Second,
	}
	s.cachedHTTPClient = cli
	s.cachedProxyURL = proxyRaw
	return cli
}

// wsHTTPClient returns a dedicated WebSocket HTTP client with Timeout: 0 and HTTP/1.1 forced,
// matching coder/websocket requirements so long-running Jupyter kernel streams are never cut short.
func (s *Service) wsHTTPClient() *http.Client {
	if s.options.HTTPClient != nil {
		cp := *s.options.HTTPClient
		cp.Timeout = 0
		return &cp
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	proxyRaw := strings.TrimSpace(s.settings.ProxyURL)
	if s.cachedWSClient != nil && s.cachedProxyURL == proxyRaw {
		return s.cachedWSClient
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ForceAttemptHTTP2 = false
	transport.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
	if proxyRaw != "" {
		if parsed, err := url.Parse(proxyRaw); err == nil && parsed.Scheme != "" {
			transport.Proxy = http.ProxyURL(parsed)
		}
	} else {
		transport.Proxy = http.ProxyFromEnvironment
	}
	cli := &http.Client{
		Transport: transport,
		Timeout:   0,
	}
	s.cachedWSClient = cli
	s.cachedProxyURL = proxyRaw
	return cli
}

func (s *Service) loadPersistedState(ctx context.Context) {
	if s.options.Store == nil {
		return
	}
	pref, err := s.options.Store.GetPreference(ctx, prefColabStateKey)
	if err != nil || !pref.Exists || pref.Value == nil {
		return
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return
	}
	var ps persistedState
	if err := json.Unmarshal(raw, &ps); err != nil {
		return
	}
	ps.Settings.Normalize()

	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	// Upgrade legacy v1 default (15m idle auto-release) to 0 (keep-alive only, no auto-release)
	// and v2 default (auto_stop_on_complete=true) to false so scarce GPUs stay alive for multi-Bot
	// relay unless the user explicitly opts into auto-release.
	if ps.Version < 2 && ps.Settings.IdleReleaseMinutes == 15 {
		ps.Settings.IdleReleaseMinutes = 0
		changed = true
	}
	if ps.Version < 3 && ps.Settings.AutoStopOnComplete {
		ps.Settings.AutoStopOnComplete = false
		changed = true
	}
	s.settings = ps.Settings
	if len(ps.RuntimeMeta) > 0 {
		for ep, meta := range ps.RuntimeMeta {
			if clean := strings.TrimSpace(ep); clean != "" {
				s.runtimeMeta[clean] = meta
			}
		}
	}
	if len(ps.ObservedRates) > 0 {
		for acc, rate := range ps.ObservedRates {
			if clean := strings.ToUpper(strings.TrimSpace(acc)); clean != "" && rate > 0 {
				s.observedRates[clean] = rate
			}
		}
	}
	s.driveVerifiedEmail = strings.TrimSpace(ps.DriveVerifiedEmail)
	s.driveVerifiedAt = strings.TrimSpace(ps.DriveVerifiedAt)
	s.driveVerifiedCachePath = strings.TrimSpace(ps.DriveVerifiedCachePath)
	now := time.Now().UTC()
	for _, j := range ps.Jobs {
		cp := j
		if !cp.State.IsTerminal() {
			// Jobs still waiting in the acquisition queue (no GPU allocated yet) survive
			// service restarts & reboots and will auto-resume seamlessly.
			if (cp.State == JobStateQueued || cp.State == JobStateAcquiring) && strings.TrimSpace(cp.Endpoint) == "" {
				expired := false
				if cp.MaxWaitMinutes > 0 && cp.CreatedAt != "" {
					if createdAt, parseErr := time.Parse(time.RFC3339, cp.CreatedAt); parseErr == nil {
						if now.After(createdAt.Add(time.Duration(cp.MaxWaitMinutes) * time.Minute)) {
							expired = true
						}
					}
				}
				if expired {
					cp.State = JobStateFailed
					cp.StageLabel = "排队已超时"
					cp.NextRetryAt = ""
					cp.LastError = "达到最长排队等待时间，已自动停止重试"
					cp.CompletedAt = now.Format(time.RFC3339)
					cp.UpdatedAt = cp.CompletedAt
				} else {
					if ps.Version < 3 {
						cp.AutoStopOnComplete = false
						cp.IdleReleaseMinutes = 0
						cp.RelayProtected = true
						for _, phrase := range []string{"，完成后自动释放 GPU。", "，完成后自动释放 GPU", "并在完成后自动释放 GPU", "并自动释放 GPU", "并自动关机"} {
							cp.Prompt = strings.ReplaceAll(cp.Prompt, phrase, "")
						}
					}
					cp.State = JobStateQueued
					cp.NextRetryAt = ""
					cp.StageLabel = fmt.Sprintf("服务重启后已自动续排（继续第 %d 轮）", cp.AttemptCount+1)
					cp.UpdatedAt = now.Format(time.RFC3339)
					appendJobLogLocked(&cp, "info", fmt.Sprintf("星序重启后已自动恢复排队抢卡（继续第 %d 轮探测）", cp.AttemptCount+1))
				}
				changed = true
			} else if cp.State == JobStateRunning && strings.TrimSpace(cp.Endpoint) != "" && strings.TrimSpace(cp.Script) == "" {
				// Live Bot-managed / Agent-managed / Interactive GPU runtimes remain alive on Google Colab
				// across Astrorder restarts. Preserve the running job and re-attach background keep-alive.
				if ps.Version < 2 && cp.IdleReleaseMinutes == 15 {
					cp.IdleReleaseMinutes = 0
				}
				if ps.Version < 3 {
					cp.AutoStopOnComplete = false
					cp.RelayProtected = true
				}
				cp.UpdatedAt = now.Format(time.RFC3339)
				appendJobLogLocked(&cp, "info", fmt.Sprintf("星序重启后已保持 %s 运行并恢复后台保活（不自动释放）", cp.Endpoint))
				changed = true
			} else {
				// In-flight script execution cannot be blindly re-run after restart.
				cp.State = JobStateCanceled
				cp.StageLabel = "服务重启已中断"
				cp.NextRetryAt = ""
				cp.LastError = "星序服务重启，运行中任务已中断（可重新发起）"
				cp.CompletedAt = now.Format(time.RFC3339)
				cp.UpdatedAt = cp.CompletedAt
				changed = true
			}
		}
		s.jobs[cp.ID] = &cp
		s.jobOrder = append(s.jobOrder, cp.ID)
	}
	if changed {
		s.persistStateLocked()
	}
}

func (s *Service) resumePersistedQueuedJobs() {
	if !s.isPluginEnabled(context.Background()) {
		return
	}
	type resumeItem struct {
		id         string
		ctx        context.Context
		fallbackCh chan struct{}
	}
	s.mu.Lock()
	if s.closed || !s.account.Connected {
		s.mu.Unlock()
		return
	}
	var toResume []resumeItem
	for _, id := range s.jobOrder {
		j, ok := s.jobs[id]
		if !ok || j.State != JobStateQueued || strings.TrimSpace(j.Endpoint) != "" {
			continue
		}
		if _, running := s.jobCancels[id]; running {
			continue
		}
		jobCtx, jobCancel := context.WithCancel(s.parentCtx)
		fallbackCh := make(chan struct{}, 1)
		s.jobCancels[id] = jobCancel
		s.jobFallbackSignals[id] = fallbackCh
		toResume = append(toResume, resumeItem{id: id, ctx: jobCtx, fallbackCh: fallbackCh})
	}
	s.mu.Unlock()

	if len(toResume) == 0 {
		return
	}
	settle := 2 * time.Second
	if s.options.MinBackoff > 0 && s.options.MinBackoff < settle {
		settle = s.options.MinBackoff
	}
	for _, item := range toResume {
		item := item
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			// Brief startup settle so httpapi finishes wiring SessionNotifier & BotDispatcher.
			if !sleepWithCancel(item.ctx, settle, item.fallbackCh) {
				return
			}
			s.runJobLifecycle(item.ctx, item.id, item.fallbackCh)
		}()
	}
}

func (s *Service) reattachPersistedRunningRuntimes() {
	if !s.isPluginEnabled(context.Background()) {
		return
	}
	s.mu.Lock()
	if s.closed || !s.account.Connected {
		s.mu.Unlock()
		return
	}
	hasLiveRuntimeJob := false
	for _, id := range s.jobOrder {
		if j, ok := s.jobs[id]; ok && j.State == JobStateRunning && strings.TrimSpace(j.Endpoint) != "" {
			hasLiveRuntimeJob = true
			break
		}
	}
	parentCtx := s.parentCtx
	s.mu.Unlock()

	if !hasLiveRuntimeJob {
		return
	}
	settle := time.Second
	if s.options.MinBackoff > 0 && s.options.MinBackoff < settle {
		settle = s.options.MinBackoff
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		timer := time.NewTimer(settle)
		defer timer.Stop()
		select {
		case <-parentCtx.Done():
			return
		case <-timer.C:
		}
		refreshCtx, cancel := context.WithTimeout(parentCtx, 30*time.Second)
		defer cancel()
		_ = s.Refresh(refreshCtx)
	}()
}

func (s *Service) persistStateLocked() {
	if s.options.Store == nil {
		return
	}
	jobs := make([]ComputeJob, 0, len(s.jobOrder))
	start := 0
	if len(s.jobOrder) > maxPersistedJobs {
		start = len(s.jobOrder) - maxPersistedJobs
	}
	for _, id := range s.jobOrder[start:] {
		if j, ok := s.jobs[id]; ok {
			cp := *j
			if len(cp.Logs) > 40 {
				cp.Logs = append([]LogLine(nil), cp.Logs[len(cp.Logs)-40:]...)
			}
			jobs = append(jobs, cp)
		}
	}
	metaCopy := make(map[string]persistedRuntimeMeta, len(s.runtimeMeta))
	for ep, m := range s.runtimeMeta {
		if strings.TrimSpace(ep) != "" {
			metaCopy[ep] = m
		}
	}
	ratesCopy := make(map[string]float64, len(s.observedRates))
	for acc, r := range s.observedRates {
		if strings.TrimSpace(acc) != "" && r > 0 {
			ratesCopy[acc] = r
		}
	}
	ps := persistedState{
		Version:                3,
		Settings:               s.settings,
		Jobs:                   jobs,
		RuntimeMeta:            metaCopy,
		ObservedRates:          ratesCopy,
		DriveVerifiedEmail:     s.driveVerifiedEmail,
		DriveVerifiedAt:        s.driveVerifiedAt,
		DriveVerifiedCachePath: s.driveVerifiedCachePath,
	}
	raw, err := json.Marshal(ps)
	if err != nil {
		return
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = s.options.Store.SetPreference(ctx, prefColabStateKey, generic, true)
}

// OnEnabledChanged cancels background acquisition/keepalive loops when the plugin is disabled,
// and resumes persisted queued jobs / running runtimes when re-enabled.
func (s *Service) OnEnabledChanged(ctx context.Context, enabled bool) {
	flag := enabled
	s.mu.Lock()
	s.pluginEnabledOverride = &flag
	s.mu.Unlock()
	if !enabled {
		s.cancelAllBackground("plugin_disabled")
		return
	}
	if s.isPluginEnabled(ctx) {
		s.resumePersistedQueuedJobs()
		s.reattachPersistedRunningRuntimes()
	}
}

// Close shuts down all active acquisition queues and keep-alive guards cleanly.
func (s *Service) Close(ctx context.Context) error {
	s.auth.CloseFlow()
	s.cancelAllBackground("server_shutdown")
	s.parentCancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) cancelAllBackground(reason string) {
	s.mu.Lock()
	if reason == "server_shutdown" {
		s.closed = true
	}
	jobCancels := make([]context.CancelFunc, 0, len(s.jobCancels))
	for id, fn := range s.jobCancels {
		jobCancels = append(jobCancels, fn)
		delete(s.jobCancels, id)
	}
	rtCancels := make([]context.CancelFunc, 0, len(s.runtimeCancels))
	for ep, fn := range s.runtimeCancels {
		rtCancels = append(rtCancels, fn)
		delete(s.runtimeCancels, ep)
	}
	preauthCancel := s.drivePreauthCancel
	s.drivePreauthCancel = nil
	s.mu.Unlock()
	if preauthCancel != nil {
		preauthCancel()
	}
	for _, fn := range jobCancels {
		fn()
	}
	for _, fn := range rtCancels {
		fn()
	}
}

// Settings returns a normalized copy of current plugin settings.
func (s *Service) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := s.settings
	cp.DefaultGPUPriority = append([]string(nil), s.settings.DefaultGPUPriority...)
	return cp
}

// UpdateSettings validates, merges, and persists plugin settings.
// Changes to idle_release_minutes apply immediately to active runtimes so users can disable
// or adjust auto-release on already-acquired GPUs without restarting.
func (s *Service) UpdateSettings(next Settings) Settings {
	next.Normalize()
	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	idleChanged := s.settings.IdleReleaseMinutes != next.IdleReleaseMinutes
	s.settings = next
	s.cachedHTTPClient = nil
	s.cachedWSClient = nil
	if idleChanged {
		for _, rt := range s.runtimes {
			rt.IdleReleaseMinutes = next.IdleReleaseMinutes
			rt.AutoGuardEnabled = next.IdleReleaseMinutes > 0
			rt.LastActiveAt = nowStr
			if rt.BoundJobID != "" {
				if j, ok := s.jobs[rt.BoundJobID]; ok && !j.State.IsTerminal() {
					j.IdleReleaseMinutes = next.IdleReleaseMinutes
					j.UpdatedAt = nowStr
				}
			}
		}
	}
	s.persistStateLocked()
	s.mu.Unlock()
	return s.Settings()
}

// SetRuntimeIdleGuard updates the idle auto-release threshold on a specific active GPU runtime
// in place (0 disables idle auto-release while keeping background keep-alive active).
func (s *Service) SetRuntimeIdleGuard(endpoint string, idleMinutes int) (*RuntimeInstance, error) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		return nil, fmt.Errorf("%w: endpoint is required", ErrInvalid)
	}
	if idleMinutes < 0 {
		idleMinutes = 0
	}
	if idleMinutes > 360 {
		idleMinutes = 360
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()

	rt, ok := s.runtimes[ep]
	if !ok {
		return nil, fmt.Errorf("%w: runtime %q not found", ErrNotFound, ep)
	}
	rt.IdleReleaseMinutes = idleMinutes
	rt.AutoGuardEnabled = idleMinutes > 0
	rt.LastActiveAt = nowStr
	if rt.BoundJobID != "" {
		if j, exists := s.jobs[rt.BoundJobID]; exists && !j.State.IsTerminal() {
			j.IdleReleaseMinutes = idleMinutes
			j.UpdatedAt = nowStr
			if idleMinutes == 0 {
				appendJobLogLocked(j, "info", fmt.Sprintf("已关闭 %s 的空载自动释放（保持后台保活，需手动释放）", ep))
			} else {
				appendJobLogLocked(j, "info", fmt.Sprintf("已将 %s 的空载自动释放调整为 %d 分钟", ep, idleMinutes))
			}
			s.persistStateLocked()
		}
	}
	cp := *rt
	cp.proxyToken = ""
	if rt.Telemetry != nil {
		t := *rt.Telemetry
		cp.Telemetry = &t
	}
	if len(rt.DriveCachedModels) > 0 {
		cp.DriveCachedModels = append([]DriveModelEntry(nil), rt.DriveCachedModels...)
	}
	return &cp, nil
}

func (s *Service) recordRuntimeMetaLocked(rt *RuntimeInstance) {
	if rt == nil || strings.TrimSpace(rt.Endpoint) == "" {
		return
	}
	prev := s.runtimeMeta[rt.Endpoint]
	if rt.CreatedAt != "" {
		prev.CreatedAt = rt.CreatedAt
	}
	prev.RelayProtected = rt.RelayProtected
	if rt.RelayCount > prev.RelayCount {
		prev.RelayCount = rt.RelayCount
	}
	if rt.DriveMounted {
		prev.DriveMounted = true
		if rt.DriveCachePath != "" {
			prev.DriveCachePath = rt.DriveCachePath
		}
	}
	s.runtimeMeta[rt.Endpoint] = prev
}

// SetRuntimeRelayProtected toggles multi-Bot relay stop protection on a live GPU runtime.
// When enabled, Agent/Bot `colab-compute stop` capability calls will NOT release this GPU
// (unless force=true), ensuring a scarce GPU stays alive for the next Bot in the relay.
func (s *Service) SetRuntimeRelayProtected(endpoint string, protected bool) (*RuntimeInstance, error) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		return nil, fmt.Errorf("%w: endpoint is required", ErrInvalid)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()

	rt, ok := s.runtimes[ep]
	if !ok {
		return nil, fmt.Errorf("%w: runtime %q not found", ErrNotFound, ep)
	}
	rt.RelayProtected = protected
	rt.LastActiveAt = nowStr
	if rt.BoundJobID != "" {
		if j, exists := s.jobs[rt.BoundJobID]; exists && !j.State.IsTerminal() {
			j.RelayProtected = protected
			if protected {
				j.AutoStopOnComplete = false
				appendJobLogLocked(j, "info", fmt.Sprintf("已为 %s 开启「多 Bot 接力防误关保护」：Bot 调用 stop 将被跳过，仅允许用户在算力台手动释放", ep))
			} else {
				appendJobLogLocked(j, "info", fmt.Sprintf("已关闭 %s 的「多 Bot 接力防误关保护」：允许 Bot 完成后自行释放 GPU", ep))
			}
			j.UpdatedAt = nowStr
		}
	}
	s.recordRuntimeMetaLocked(rt)
	s.persistStateLocked()
	cp := *rt
	cp.proxyToken = ""
	if rt.Telemetry != nil {
		t := *rt.Telemetry
		cp.Telemetry = &t
	}
	if len(rt.DriveCachedModels) > 0 {
		cp.DriveCachedModels = append([]DriveModelEntry(nil), rt.DriveCachedModels...)
	}
	return &cp, nil
}

// HandoffRuntime hands an already-running Colab GPU runtime to another specialist Bot or
// existing Agent session without releasing or re-acquiring the GPU, optionally restarting
// the remote Jupyter kernel to clear previous VRAM while preserving Google Drive & disk files.
func (s *Service) HandoffRuntime(ctx context.Context, endpoint string, req HandoffRuntimeRequest) (*HandoffRuntimeResult, error) {
	rt, err := s.resolveRuntimeWithProxy(ctx, endpoint)
	if err != nil {
		return nil, err
	}

	targetBotID := strings.TrimSpace(req.TargetBotID)
	targetBotName := ""
	agentID, sessionID := normalizeSessionTarget(req.AgentID, req.SessionID, req.SessionKey)
	workspace := strings.TrimSpace(req.Workspace)
	connID := strings.TrimSpace(req.ConnectionID)

	if targetBotID != "" {
		s.mu.Lock()
		dispatcher := s.botDispatcher
		s.mu.Unlock()
		if dispatcher == nil {
			return nil, fmt.Errorf("%w: 当前服务未启用专业 Bot 派单能力，请改选现有会话", ErrInvalid)
		}
		if botsList, bErr := dispatcher.ListBots(ctx); bErr == nil {
			matched := false
			for _, b := range botsList {
				if strings.EqualFold(b.ID, targetBotID) || strings.EqualFold(b.Slug, targetBotID) || strings.EqualFold(b.Name, targetBotID) {
					targetBotID = b.ID
					targetBotName = b.Name
					if workspace == "" && strings.TrimSpace(b.Workspace) != "" {
						workspace = strings.TrimSpace(b.Workspace)
					}
					if connID == "" && strings.TrimSpace(b.ConnectionID) != "" {
						connID = strings.TrimSpace(b.ConnectionID)
					}
					matched = true
					break
				}
			}
			if !matched {
				return nil, fmt.Errorf("%w: 未找到目标 Bot %q", ErrNotFound, targetBotID)
			}
		}
	}

	if (workspace == "" || agentID == "") && sessionID != "" && s.options.Store != nil {
		var sess map[string]any
		if agentID != "" {
			sess, _ = s.options.Store.GetSession(ctx, agentID, sessionID)
		} else {
			sess, _ = s.options.Store.FindSessionByID(ctx, sessionID)
		}
		if sess != nil {
			if workspace == "" {
				workspace, _ = sess["workspace"].(string)
			}
			if connID == "" {
				connID, _ = sess["connection_id"].(string)
			}
			if agentID == "" {
				agentID, _ = sess["agent_id"].(string)
			}
		}
	}
	sessionKey := ""
	if agentID != "" && sessionID != "" {
		sessionKey = agentID + "::" + sessionID
	}
	if targetBotID == "" && sessionKey == "" {
		return nil, fmt.Errorf("%w: 交接 GPU 必须选择一个目标 Bot 或现有会话", ErrInvalid)
	}

	resetKernel := true
	if req.ResetKernel != nil {
		resetKernel = *req.ResetKernel
	}
	keepAlive := true
	if req.KeepGPUAlive != nil {
		keepAlive = *req.KeepGPUAlive
	}

	// Step 1: Optionally restart the remote Jupyter kernel to free VRAM held by the previous Bot,
	// while preserving mounted Google Drive cache and /content disk files.
	kernelReset := false
	kernelResetErr := ""
	if resetKernel {
		resetCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		if _, rErr := s.ResetKernel(resetCtx, rt.Endpoint, "restart"); rErr != nil {
			kernelResetErr = rErr.Error()
		} else {
			kernelReset = true
		}
		cancel()
	}

	// Step 2: Best-effort telemetry probe so the incoming Bot sees clean VRAM state.
	var tele *GPUTelemetry
	probeCtx, probeCancel := context.WithTimeout(ctx, 12*time.Second)
	if freshRT, rErr := s.resolveRuntimeWithProxy(probeCtx, rt.Endpoint); rErr == nil {
		if probed, kid, pErr := s.jupyter.ProbeGPU(probeCtx, freshRT.ProxyURL, freshRT.proxyToken, freshRT.KernelID); pErr == nil && probed != nil {
			tele = probed
			s.updateRuntimeTelemetry(rt.Endpoint, kid, probed)
		}
	}
	probeCancel()

	nowStr := time.Now().UTC().Format(time.RFC3339)
	title := strings.TrimSpace(req.Title)
	if title == "" {
		if targetBotName != "" {
			title = fmt.Sprintf("接力复用 %s · Bot「%s」", rt.Accelerator, targetBotName)
		} else {
			title = fmt.Sprintf("接力复用 %s 算力任务", rt.Accelerator)
		}
	}
	prompt := strings.TrimSpace(req.Prompt)
	outputDir := strings.TrimSpace(req.OutputDir)
	if outputDir == "" {
		outputDir = "output"
	}

	nextTargetLabel := firstNonEmpty(targetBotName, targetBotID, sessionID)

	s.mu.Lock()
	curRT, exists := s.runtimes[rt.Endpoint]
	if !exists {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: active colab runtime %q not found", ErrNotFound, rt.Endpoint)
	}
	prevJobID := curRT.BoundJobID
	prevRelayCount := curRT.RelayCount
	if prevRelayCount <= 0 {
		if prevJobID != "" {
			prevRelayCount = 1
		}
	}
	nextRelayCount := prevRelayCount + 1

	// Complete the previous non-terminal job on this GPU without releasing the runtime.
	if prevJobID != "" {
		if prevJob, hasPrev := s.jobs[prevJobID]; hasPrev && !prevJob.State.IsTerminal() {
			prevJob.State = JobStateCompleted
			prevJob.ProgressPct = 100
			prevJob.StageLabel = fmt.Sprintf("已交接给下一棒（%s）· 保留 GPU", nextTargetLabel)
			prevJob.CompletedAt = nowStr
			prevJob.UpdatedAt = nowStr
			appendJobLogLocked(prevJob, "ok", fmt.Sprintf("已将 %s (%s) 交接给下一棒「%s」（保留实例继续复用，未释放）", curRT.Accelerator, curRT.Endpoint, nextTargetLabel))
		}
	}

	driveDir := s.settings.DriveCacheDir
	if strings.HasPrefix(curRT.DriveCachePath, "/content/drive/") {
		driveDir = "/" + strings.TrimPrefix(curRT.DriveCachePath, "/content/drive/")
	}

	newJob := &ComputeJob{
		ID:                 "colab-" + randomHex(6),
		Title:              title,
		Mode:               "agent_managed",
		Template:           "custom",
		State:              JobStateRunning,
		GPUPriority:        []string{curRT.Accelerator},
		HighMem:            strings.Contains(strings.ToLower(curRT.MachineShape), "high"),
		MountDrive:         curRT.DriveMounted,
		DriveCacheDir:      driveDir,
		DriveMounted:       curRT.DriveMounted,
		Prompt:             prompt,
		OutputDir:          outputDir,
		Workspace:          workspace,
		ConnectionID:       connID,
		TargetBotID:        targetBotID,
		TargetBotName:      targetBotName,
		AgentID:            agentID,
		SessionID:          sessionID,
		SessionKey:         sessionKey,
		Endpoint:           curRT.Endpoint,
		ReusedEndpoint:     curRT.Endpoint,
		AssignedGPU:        curRT.Accelerator,
		AutoStopOnComplete: !keepAlive,
		RelayProtected:     keepAlive,
		IdleReleaseMinutes: curRT.IdleReleaseMinutes,
		NotifySession:      true,
		ProgressPct:        100,
		StageLabel:         fmt.Sprintf("已接力复用 %s（第 %d 棒）", curRT.Accelerator, nextRelayCount),
		CreatedAt:          nowStr,
		StartedAt:          nowStr,
		UpdatedAt:          nowStr,
	}
	appendJobLogLocked(newJob, "ok", fmt.Sprintf("直接复用在线 %s (%s) · 第 %d 棒交接 · 防 Bot 误关: %v", curRT.Accelerator, curRT.Endpoint, nextRelayCount, keepAlive))
	if resetKernel {
		if kernelReset {
			appendJobLogLocked(newJob, "ok", "交接前已重启远端 Jupyter Kernel 释放上一棒显存（Drive 挂载与磁盘文件完整保留）")
		} else if kernelResetErr != "" {
			appendJobLogLocked(newJob, "warn", fmt.Sprintf("交接前重启 Kernel 未完成（将继续交接，可在需要时手动 restart_kernel）：%s", kernelResetErr))
		}
	}

	s.jobs[newJob.ID] = newJob
	s.jobOrder = append(s.jobOrder, newJob.ID)

	curRT.BoundJobID = newJob.ID
	curRT.BoundJobTitle = newJob.Title
	curRT.BoundBotName = targetBotName
	curRT.BoundSessionID = sessionID
	curRT.BoundAgentID = agentID
	curRT.RelayProtected = keepAlive
	curRT.RelayCount = nextRelayCount
	curRT.LastActiveAt = nowStr
	s.recordRuntimeMetaLocked(curRT)
	s.persistStateLocked()

	dispatcher := s.botDispatcher
	rtSnapshot := *curRT
	rtSnapshot.proxyToken = ""
	if curRT.Telemetry != nil {
		t := *curRT.Telemetry
		rtSnapshot.Telemetry = &t
		if tele == nil {
			tele = &t
		}
	}
	if len(curRT.DriveCachedModels) > 0 {
		rtSnapshot.DriveCachedModels = append([]DriveModelEntry(nil), curRT.DriveCachedModels...)
	}
	jobCopy := *newJob
	s.mu.Unlock()

	teleLine := ""
	if tele != nil {
		teleLine = fmt.Sprintf("%s (VRAM %.1f / %.1f GB · Util %.0f%%)", tele.GPUName, float64(tele.VRAMUsedMB)/1024.0, float64(tele.VRAMTotalMB)/1024.0, tele.GPUUtilPct)
	}
	driveLine := "未挂载（如需要可调 mount_drive 挂载）"
	if rtSnapshot.DriveMounted {
		driveLine = fmt.Sprintf("已挂载且就绪：%s（HF_HOME / TORCH_HOME / MODELSCOPE_CACHE 已指向此目录）", firstNonEmpty(rtSnapshot.DriveCachePath, "/content/drive/MyDrive/astrorder-models"))
		if len(rtSnapshot.DriveCachedModels) > 0 {
			parts := make([]string, 0, len(rtSnapshot.DriveCachedModels))
			for _, m := range rtSnapshot.DriveCachedModels {
				parts = append(parts, fmt.Sprintf("%s (%.1f GB)", m.Name, m.SizeGB))
			}
			driveLine += " · 已有缓存：" + strings.Join(parts, ", ")
		}
	}

	brief := buildGPUHandoffBrief(&jobCopy, &rtSnapshot, teleLine, driveLine)
	if kernelReset {
		brief = strings.Replace(brief, "### 算力环境信息\n", "### 算力环境信息\n- 交接模式：多 Bot 接力复用（已重启远端 Kernel 清空上一棒显存，Google Drive 缓存与磁盘文件已保留）\n", 1)
	}

	// Step 3: Dispatch to target Bot OR wake target session.
	targetPath := PagePath
	if targetBotID != "" {
		if dispatcher == nil {
			return nil, fmt.Errorf("%w: 当前服务未启用专业 Bot 派单能力", ErrInvalid)
		}
		dispatchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		res, dErr := dispatcher.DispatchBot(dispatchCtx, BotDispatchRequest{
			Bot:                targetBotID,
			Title:              fmt.Sprintf("[Colab %s 接力] %s", rtSnapshot.Accelerator, newJob.Title),
			Prompt:             brief,
			OperationID:        "colab-handoff-" + newJob.ID,
			CallerWorkspace:    workspace,
			CallerConnectionID: connID,
		})
		cancel()
		if dErr != nil {
			s.mu.Lock()
			if j, ok := s.jobs[newJob.ID]; ok {
				j.LastError = fmt.Sprintf("Bot 接力派单失败：%v", dErr)
				j.StageLabel = fmt.Sprintf("接力复用 %s · Bot 派单失败（可重试）", rtSnapshot.Accelerator)
				j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				appendJobLogLocked(j, "error", j.LastError)
				s.persistStateLocked()
			}
			s.mu.Unlock()
			return nil, fmt.Errorf("派单给 Bot「%s」失败：%w", firstNonEmpty(targetBotName, targetBotID), dErr)
		}

		botDisplay := firstNonEmpty(res.BotName, targetBotName, targetBotID)
		s.mu.Lock()
		if j, ok := s.jobs[newJob.ID]; ok {
			j.TargetBotName = botDisplay
			j.DispatchedBotJobID = res.BotJobID
			j.DispatchedSessionID = res.SessionID
			j.DispatchedAgentID = res.AgentID
			if res.SessionID != "" {
				j.SessionID = res.SessionID
			}
			if res.AgentID != "" {
				j.AgentID = res.AgentID
			}
			if res.SessionKey != "" {
				j.SessionKey = res.SessionKey
			}
			if res.Workspace != "" {
				j.Workspace = res.Workspace
			}
			if res.ConnectionID != "" {
				j.ConnectionID = res.ConnectionID
			}
			j.StageLabel = fmt.Sprintf("已交接给 Bot「%s」· %s 第 %d 棒执行中", botDisplay, rtSnapshot.Accelerator, nextRelayCount)
			j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			appendJobLogLocked(j, "ok", fmt.Sprintf("已将 %s (%s) 交接给 Bot「%s」（Job %s · 会话 %s）", rtSnapshot.Accelerator, rtSnapshot.Endpoint, botDisplay, res.BotJobID, res.SessionID))
			s.persistStateLocked()
			jobCopy = *j
		}
		if r2, ok := s.runtimes[rtSnapshot.Endpoint]; ok {
			r2.BoundBotName = botDisplay
			if res.SessionID != "" {
				r2.BoundSessionID = res.SessionID
			}
			if res.AgentID != "" {
				r2.BoundAgentID = res.AgentID
			}
			rtSnapshot = *r2
			rtSnapshot.proxyToken = ""
		}
		s.mu.Unlock()
		if res.SessionID != "" && res.AgentID != "" {
			targetPath = fmt.Sprintf("/chat/%s?agent_id=%s", url.PathEscape(res.SessionID), url.QueryEscape(res.AgentID))
		}
	} else {
		s.notifySession(ctx, newJob.ID, brief)
		s.mu.Lock()
		if j, ok := s.jobs[newJob.ID]; ok {
			j.StageLabel = fmt.Sprintf("已交接并唤醒会话 · %s 第 %d 棒", rtSnapshot.Accelerator, nextRelayCount)
			j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			appendJobLogLocked(j, "ok", fmt.Sprintf("已向目标会话 %s 发送 GPU 接力通知并唤醒执行", sessionKey))
			s.persistStateLocked()
			jobCopy = *j
		}
		s.mu.Unlock()
		if sessionID != "" && agentID != "" {
			targetPath = fmt.Sprintf("/chat/%s?agent_id=%s", url.PathEscape(sessionID), url.QueryEscape(agentID))
		}
	}

	s.publishNotice(
		context.Background(),
		"task_completed",
		fmt.Sprintf("colab-handoff:%s:%s", rtSnapshot.Endpoint, newJob.ID),
		fmt.Sprintf("Colab %s 已交接给下一棒（第 %d 棒）", rtSnapshot.Accelerator, nextRelayCount),
		fmt.Sprintf("实例 %s 已交接给 %s（防 Bot 误关：%v）", rtSnapshot.Endpoint, firstNonEmpty(jobCopy.TargetBotName, jobCopy.SessionID, "目标会话"), keepAlive),
		newJob.ID,
		targetPath,
	)

	return &HandoffRuntimeResult{
		OK:               true,
		Runtime:          rtSnapshot,
		Job:              jobCopy,
		PreviousJobID:    prevJobID,
		KernelReset:      kernelReset,
		KernelResetError: kernelResetErr,
	}, nil
}

// StartAuthFlow launches either a one-click localhost loopback PKCE OAuth flow or a PKCE remote copy-paste flow.
func (s *Service) StartAuthFlow(mode string) (*AuthFlowSession, error) {
	return s.auth.StartAuthFlow(mode, func(ctx context.Context, code, redirectURI, verifier string) (*ProbeReport, error) {
		return s.exchangeCodeAndProbe(ctx, code, redirectURI, verifier)
	})
}

// ActiveAuthFlow returns the current or most recent OAuth2 login session status.
func (s *Service) ActiveAuthFlow() *AuthFlowSession {
	return s.auth.ActiveFlow()
}

// ExchangeAuthCode completes Google OAuth2 sign-in and triggers a read-only probe.
func (s *Service) ExchangeAuthCode(ctx context.Context, code string) (*ProbeReport, error) {
	return s.exchangeCodeAndProbe(ctx, code, "", "")
}

func (s *Service) exchangeCodeAndProbe(ctx context.Context, code, redirectURI, verifier string) (*ProbeReport, error) {
	acc, err := s.auth.ExchangeCodeWithPKCE(ctx, code, redirectURI, verifier)
	if err != nil {
		return nil, err
	}
	var oldPreauthCancel context.CancelFunc
	s.mu.Lock()
	accountChanged := acc.Email != "" && s.driveVerifiedEmail != "" && !strings.EqualFold(s.driveVerifiedEmail, acc.Email)
	if accountChanged {
		s.driveVerifiedEmail = ""
		s.driveVerifiedAt = ""
		s.driveVerifiedCachePath = ""
		s.drivePreauth = nil
		oldPreauthCancel = s.drivePreauthCancel
		s.drivePreauthCancel = nil
		s.persistStateLocked()
	}
	s.account = acc
	s.mu.Unlock()
	if oldPreauthCancel != nil {
		oldPreauthCancel()
	}
	report := s.ProbeConnectivity(ctx)
	return report, nil
}

// DisconnectAccount clears encrypted OAuth tokens and local quota/runtime cache.
func (s *Service) DisconnectAccount(ctx context.Context) error {
	if err := s.auth.Disconnect(ctx); err != nil {
		return err
	}
	s.cancelAllBackground("account_disconnected")
	s.mu.Lock()
	s.account = AccountStatus{Connected: false}
	s.quota = nil
	s.runtimes = map[string]*RuntimeInstance{}
	s.driveVerifiedEmail = ""
	s.driveVerifiedAt = ""
	s.driveVerifiedCachePath = ""
	s.drivePreauth = nil
	s.persistStateLocked()
	s.mu.Unlock()
	return nil
}

// ProbeConnectivity executes a safe, read-only check (0 CU cost, creates no VMs)
// against Google Colab's ccu-info, v1/user-info, assignments, and public API.
func (s *Service) ProbeConnectivity(ctx context.Context) *ProbeReport {
	now := time.Now().UTC().Format(time.RFC3339)
	acc, err := s.auth.Status(ctx)
	if err != nil || !acc.Connected {
		return &ProbeReport{
			OK:             false,
			ActiveRuntimes: []RuntimeInstance{},
			CheckedAt:      now,
			Message:        "尚未绑定 Google Colab 账号，请先完成 3 步授权",
		}
	}

	report := &ProbeReport{
		Email:          acc.Email,
		MaskedEmail:    acc.MaskedEmail,
		ActiveRuntimes: []RuntimeInstance{},
		CheckedAt:      now,
	}

	quota, paOK, qErr := s.client.GetQuota(ctx)
	if qErr != nil {
		report.Warnings = append(report.Warnings, "ccu-info 查询失败: "+qErr.Error())
		s.mu.Lock()
		s.account = acc
		s.account.LastError = qErr.Error()
		s.mu.Unlock()
	} else {
		report.TunnelAPIOK = true
		report.PAUserInfoOK = paOK
		report.Quota = quota
	}

	runtimes, rErr := s.client.ListAssignments(ctx)
	if rErr != nil {
		report.Warnings = append(report.Warnings, "assignments 查询失败: "+rErr.Error())
	} else {
		report.TunnelAPIOK = true
		report.ActiveRuntimes = s.mergeServerRuntimes(runtimes)
	}

	report.PublicAPIOK = s.client.CheckPublicAPI(ctx)

	if report.TunnelAPIOK {
		report.OK = true
		acc.LastVerifiedAt = now
		acc.LastError = ""
		if quota != nil && quota.SubscriptionTier != "" {
			acc.SubscriptionTier = quota.SubscriptionTier
		}
		if quota != nil {
			report.Message = fmt.Sprintf(
				"连通性正常 · 剩余 %.2f CU · 当前消耗 %.2f CU/h · 活跃实例 %d 台",
				quota.CurrentBalance, quota.ConsumptionRateHourly, len(report.ActiveRuntimes),
			)
		} else {
			report.Message = fmt.Sprintf("连通性正常 · 活跃实例 %d 台", len(report.ActiveRuntimes))
		}
		s.mu.Lock()
		s.account = acc
		if quota != nil {
			qCopy := *quota
			s.quota = &qCopy
		}
		if s.calibrateObservedRatesLocked(quota) {
			s.persistStateLocked()
		}
		if rErr == nil {
			report.ActiveRuntimes = s.snapshotRuntimesLocked()
		}
		s.mu.Unlock()
	} else {
		report.OK = false
		if len(report.Warnings) > 0 {
			report.Message = strings.Join(report.Warnings, "；")
		} else {
			report.Message = "无法连接 Google Colab 后端，请检查网络或代理设置"
		}
	}
	return report
}

// calibrateObservedRatesLocked learns exact per-accelerator CU/h burn rates from Google Colab's
// live /tun/m/ccu-info consumptionRateHourly and applies them to active runtimes.
// Returns true when s.observedRates was updated and should be persisted.
func (s *Service) calibrateObservedRatesLocked(quota *QuotaInfo) bool {
	changed := false
	if quota != nil && quota.ConsumptionRateHourly > 0 && len(s.runtimes) > 0 {
		totalRate := math.Round(quota.ConsumptionRateHourly*100) / 100
		if len(s.runtimes) == 1 && (quota.AssignmentsCount == 0 || quota.AssignmentsCount == 1) {
			for _, rt := range s.runtimes {
				acc := strings.ToUpper(strings.TrimSpace(rt.Accelerator))
				if acc != "" && totalRate > 0 {
					if prev, ok := s.observedRates[acc]; !ok || math.Abs(prev-totalRate) >= 0.01 {
						s.observedRates[acc] = totalRate
						changed = true
					}
				}
			}
		} else if len(s.runtimes) > 1 && (quota.AssignmentsCount == 0 || quota.AssignmentsCount == len(s.runtimes)) {
			// If N-1 active runtimes already have calibrated rates and only 1 accelerator is unknown,
			// infer the remaining accelerator's live burn rate from the aggregate delta.
			var unknownAcc string
			unknownCount := 0
			knownSum := 0.0
			for _, rt := range s.runtimes {
				acc := strings.ToUpper(strings.TrimSpace(rt.Accelerator))
				if r, ok := s.observedRates[acc]; ok && r > 0 {
					knownSum += r
				} else {
					unknownAcc = acc
					unknownCount++
				}
			}
			if unknownCount == 1 && unknownAcc != "" {
				delta := math.Round((totalRate-knownSum)*100) / 100
				if delta >= 0.02 {
					if prev, ok := s.observedRates[unknownAcc]; !ok || math.Abs(prev-delta) >= 0.01 {
						s.observedRates[unknownAcc] = delta
						changed = true
					}
				}
			}
		}
	}

	for _, rt := range s.runtimes {
		acc := strings.ToUpper(strings.TrimSpace(rt.Accelerator))
		if r, ok := s.observedRates[acc]; ok && r > 0 {
			rt.ApproxCUPerHour = r
			rt.RateMeasured = true
		}
	}
	return changed
}

// Refresh syncs latest quota and live runtime assignments from Google Colab (no-op if disconnected).
func (s *Service) Refresh(ctx context.Context) OverviewResponse {
	acc, err := s.auth.Status(ctx)
	if err == nil && acc.Connected {
		_ = s.ProbeConnectivity(ctx)
	}
	return s.Overview(ctx)
}

func (s *Service) mergeServerRuntimes(serverList []RuntimeInstance) []RuntimeInstance {
	type guardStart struct {
		endpoint string
		ctx      context.Context
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	seen := map[string]struct{}{}
	var toStart []guardStart
	for _, rt := range serverList {
		seen[rt.Endpoint] = struct{}{}
		var boundJob *ComputeJob
		for i := len(s.jobOrder) - 1; i >= 0; i-- {
			if j, hasJob := s.jobs[s.jobOrder[i]]; hasJob && !j.State.IsTerminal() && j.Endpoint == rt.Endpoint {
				boundJob = j
				break
			}
		}

		meta, hasMeta := s.runtimeMeta[rt.Endpoint]
		existing, ok := s.runtimes[rt.Endpoint]
		if ok {
			existing.Accelerator = rt.Accelerator
			existing.Variant = rt.Variant
			existing.MachineShape = rt.MachineShape
			existing.ProxyURL = rt.ProxyURL
			existing.TokenExpiresAt = rt.TokenExpiresAt
			if rt.proxyToken != "" {
				existing.proxyToken = rt.proxyToken
			}
			if existing.CreatedAt == "" {
				if hasMeta && meta.CreatedAt != "" {
					existing.CreatedAt = meta.CreatedAt
				} else if boundJob != nil {
					existing.CreatedAt = firstNonEmpty(boundJob.StartedAt, boundJob.CreatedAt, nowStr)
				} else {
					existing.CreatedAt = nowStr
				}
			}
			if hasMeta {
				if meta.RelayProtected && !existing.RelayProtected {
					existing.RelayProtected = true
				}
				if meta.RelayCount > existing.RelayCount {
					existing.RelayCount = meta.RelayCount
				}
				if meta.DriveMounted && !existing.DriveMounted {
					existing.DriveMounted = true
					existing.DriveMountPath = "/content/drive"
					if meta.DriveCachePath != "" {
						existing.DriveCachePath = meta.DriveCachePath
					}
				}
			}
			if existing.BoundJobID == "" && boundJob != nil {
				existing.BoundJobID = boundJob.ID
				existing.BoundJobTitle = boundJob.Title
				existing.BoundBotName = boundJob.TargetBotName
				existing.BoundSessionID = firstNonEmpty(boundJob.DispatchedSessionID, boundJob.SessionID)
				existing.BoundAgentID = firstNonEmpty(boundJob.DispatchedAgentID, boundJob.AgentID)
				existing.IdleReleaseMinutes = boundJob.IdleReleaseMinutes
				existing.AutoGuardEnabled = boundJob.IdleReleaseMinutes > 0
				if boundJob.RelayProtected {
					existing.RelayProtected = true
				}
				if boundJob.DriveMounted && !existing.DriveMounted {
					existing.DriveMounted = true
					existing.DriveMountPath = "/content/drive"
					if boundJob.DriveCacheDir != "" {
						existing.DriveCachePath = "/content/drive/" + strings.TrimLeft(boundJob.DriveCacheDir, "/")
					}
				}
			}
		} else {
			cp := rt
			cp.LastActiveAt = nowStr
			if boundJob != nil {
				cp.CreatedAt = firstNonEmpty(meta.CreatedAt, rt.CreatedAt, boundJob.StartedAt, boundJob.CreatedAt, nowStr)
				cp.BoundJobID = boundJob.ID
				cp.BoundJobTitle = boundJob.Title
				cp.BoundBotName = boundJob.TargetBotName
				cp.BoundSessionID = firstNonEmpty(boundJob.DispatchedSessionID, boundJob.SessionID)
				cp.BoundAgentID = firstNonEmpty(boundJob.DispatchedAgentID, boundJob.AgentID)
				cp.IdleReleaseMinutes = boundJob.IdleReleaseMinutes
				cp.AutoGuardEnabled = boundJob.IdleReleaseMinutes > 0
				cp.RelayProtected = boundJob.RelayProtected || (hasMeta && meta.RelayProtected)
				if hasMeta && meta.RelayCount > 0 {
					cp.RelayCount = meta.RelayCount
				}
				if boundJob.DriveMounted || (hasMeta && meta.DriveMounted) {
					cp.DriveMounted = true
					cp.DriveMountPath = "/content/drive"
					if hasMeta && meta.DriveCachePath != "" {
						cp.DriveCachePath = meta.DriveCachePath
					} else if boundJob.DriveCacheDir != "" {
						cp.DriveCachePath = "/content/drive/" + strings.TrimLeft(boundJob.DriveCacheDir, "/")
					}
				}
			} else {
				cp.CreatedAt = firstNonEmpty(meta.CreatedAt, rt.CreatedAt, nowStr)
				cp.IdleReleaseMinutes = s.settings.IdleReleaseMinutes
				cp.AutoGuardEnabled = s.settings.IdleReleaseMinutes > 0
				if hasMeta {
					cp.RelayProtected = meta.RelayProtected
					cp.RelayCount = meta.RelayCount
					if meta.DriveMounted {
						cp.DriveMounted = true
						cp.DriveMountPath = "/content/drive"
						cp.DriveCachePath = meta.DriveCachePath
					}
				}
			}
			s.runtimes[rt.Endpoint] = &cp
		}

		if !s.closed {
			if _, hasGuard := s.runtimeCancels[rt.Endpoint]; !hasGuard {
				guardCtx, guardCancel := context.WithCancel(s.parentCtx)
				s.runtimeCancels[rt.Endpoint] = guardCancel
				toStart = append(toStart, guardStart{endpoint: rt.Endpoint, ctx: guardCtx})
			}
		}
	}
	metaPruned := false
	for ep := range s.runtimes {
		if _, ok := seen[ep]; !ok {
			if cancel, has := s.runtimeCancels[ep]; has {
				cancel()
				delete(s.runtimeCancels, ep)
			}
			delete(s.runtimes, ep)
		}
	}
	for ep := range s.runtimeMeta {
		if _, ok := seen[ep]; !ok {
			delete(s.runtimeMeta, ep)
			metaPruned = true
		}
	}
	// Reconcile persisted running jobs whose remote Colab VM has already been reclaimed or unassigned.
	nowTime := time.Now().UTC()
	jobsChanged := false
	type vanishedAlert struct {
		jobID    string
		gpu      string
		endpoint string
		title    string
	}
	var vanished []vanishedAlert
	for _, id := range s.jobOrder {
		j, exists := s.jobs[id]
		if !exists || j.State != JobStateRunning || strings.TrimSpace(j.Endpoint) == "" {
			continue
		}
		if _, alive := seen[j.Endpoint]; alive {
			continue
		}
		// Give newly assigned jobs a 30s grace window before marking as released.
		if j.StartedAt != "" {
			if st, err := time.Parse(time.RFC3339, j.StartedAt); err == nil && nowTime.Sub(st) < 30*time.Second {
				continue
			}
		}
		j.State = JobStateCompleted
		j.StageLabel = "远端实例已释放或回收"
		j.CompletedAt = nowStr
		j.UpdatedAt = nowStr
		appendJobLogLocked(j, "warn", fmt.Sprintf("检测到远端实例 %s 已不在 Colab 活跃列表中（可能被 Google 回收或已释放），已同步更新任务状态", j.Endpoint))
		vanished = append(vanished, vanishedAlert{
			jobID:    j.ID,
			gpu:      firstNonEmpty(j.AssignedGPU, "GPU"),
			endpoint: j.Endpoint,
			title:    j.Title,
		})
		jobsChanged = true
	}
	if jobsChanged || metaPruned {
		s.persistStateLocked()
	}
	snapshot := s.snapshotRuntimesLocked()
	s.mu.Unlock()

	for _, v := range vanished {
		s.publishNotice(
			context.Background(),
			"approval_pending",
			fmt.Sprintf("colab-vanished:%s", v.endpoint),
			fmt.Sprintf("Colab %s 实例已离线/被回收", v.gpu),
			fmt.Sprintf("实例 %s（%s）已不在 Google Colab 活跃列表中，如需继续请重新排队抢卡。", v.endpoint, v.title),
			v.jobID,
			PagePath,
		)
	}

	for _, g := range toStart {
		g := g
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runRuntimeGuard(g.ctx, g.endpoint)
		}()
	}
	return snapshot
}

func (s *Service) snapshotRuntimesLocked() []RuntimeInstance {
	out := make([]RuntimeInstance, 0, len(s.runtimes))
	for _, rt := range s.runtimes {
		cp := *rt
		cp.proxyToken = "" // never expose proxy token to UI
		if rt.Telemetry != nil {
			t := *rt.Telemetry
			cp.Telemetry = &t
		}
		if len(rt.DriveCachedModels) > 0 {
			cp.DriveCachedModels = append([]DriveModelEntry(nil), rt.DriveCachedModels...)
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out
}

func (s *Service) snapshotJobsLocked() []ComputeJob {
	out := make([]ComputeJob, 0, len(s.jobOrder))
	for i := len(s.jobOrder) - 1; i >= 0; i-- {
		id := s.jobOrder[i]
		if j, ok := s.jobs[id]; ok {
			cp := *j
			cp.GPUPriority = append([]string(nil), j.GPUPriority...)
			cp.ArtifactPaths = append([]string(nil), j.ArtifactPaths...)
			cp.SyncedArtifacts = append([]SyncedArtifact(nil), j.SyncedArtifacts...)
			cp.Logs = append([]LogLine(nil), j.Logs...)
			out = append(out, cp)
		}
	}
	return out
}

// Overview builds the full dashboard snapshot consumed by the UI and Agent status capability.
func (s *Service) Overview(ctx context.Context) OverviewResponse {
	acc, _ := s.auth.Status(ctx)

	s.mu.Lock()
	if acc.Connected {
		if s.account.SubscriptionTier != "" {
			acc.SubscriptionTier = s.account.SubscriptionTier
		}
		if s.account.LastVerifiedAt != "" {
			acc.LastVerifiedAt = s.account.LastVerifiedAt
		}
		if s.account.LastError != "" {
			acc.LastError = s.account.LastError
		}
		if s.driveVerifiedAt != "" &&
			(s.driveVerifiedEmail == "" || acc.Email == "" || strings.EqualFold(s.driveVerifiedEmail, acc.Email)) {
			acc.DriveVerifiedAt = s.driveVerifiedAt
			acc.DriveVerifiedEmail = s.driveVerifiedEmail
			acc.DriveCachePath = s.driveVerifiedCachePath
		}
	}
	var drivePreauthCopy *DrivePreauthStatus
	if s.drivePreauth != nil {
		dp := *s.drivePreauth
		drivePreauthCopy = &dp
	}
	var quotaCopy *QuotaInfo
	if s.quota != nil {
		q := *s.quota
		quotaCopy = &q
	}
	runtimes := s.snapshotRuntimesLocked()
	jobs := s.snapshotJobsLocked()
	settings := s.settings
	settings.DefaultGPUPriority = append([]string(nil), s.settings.DefaultGPUPriority...)
	observedCopy := make(map[string]float64, len(s.observedRates))
	for acc, r := range s.observedRates {
		observedCopy[acc] = r
	}
	s.mu.Unlock()

	for i := range runtimes {
		acc := strings.ToUpper(strings.TrimSpace(runtimes[i].Accelerator))
		if r, ok := observedCopy[acc]; ok && r > 0 {
			runtimes[i].ApproxCUPerHour = r
			runtimes[i].RateMeasured = true
		}
	}

	catalog := CatalogAccelerators()
	for i := range catalog {
		if r, ok := observedCopy[catalog[i].ID]; ok && r > 0 {
			catalog[i].ApproxCUPerHour = r
			catalog[i].RateMeasured = true
		}
	}
	if quotaCopy != nil && (len(quotaCopy.EligibleGPUs) > 0 || len(quotaCopy.IneligibleGPUs) > 0) {
		eligSet := map[string]bool{}
		for _, g := range quotaCopy.EligibleGPUs {
			eligSet[strings.ToUpper(strings.TrimSpace(g))] = true
		}
		ineligSet := map[string]bool{}
		for _, g := range quotaCopy.IneligibleGPUs {
			ineligSet[strings.ToUpper(strings.TrimSpace(g))] = true
		}
		for i := range catalog {
			if eligSet[catalog[i].ID] {
				v := true
				catalog[i].Eligible = &v
			} else if ineligSet[catalog[i].ID] {
				v := false
				catalog[i].Eligible = &v
			}
		}
	}

	queued, running := 0, 0
	for _, j := range jobs {
		switch j.State {
		case JobStateQueued, JobStateAcquiring:
			queued++
		case JobStateRunning, JobStateSyncing:
			running++
		}
	}

	return OverviewResponse{
		Account:      acc,
		Quota:        quotaCopy,
		Runtimes:     runtimes,
		Jobs:         jobs,
		Catalog:      catalog,
		Settings:     settings,
		DrivePreauth: drivePreauthCopy,
		AuthURL:      BuildOAuthAuthURL(),
		ServerTime:   time.Now().UTC().Format(time.RFC3339),
		ActiveQueued: queued,
		ActiveRun:    running,
	}
}

// CreateJob enqueues a GPU acquisition + optional script execution job with anti-abuse backoff.
func (s *Service) CreateJob(ctx context.Context, req CreateJobRequest) (*ComputeJob, error) {
	acc, err := s.auth.Status(ctx)
	if err != nil || !acc.Connected {
		return nil, ErrUnauthorized
	}

	cfg := s.Settings()
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "", "agent_managed":
		mode = "agent_managed"
	case "script", "interactive":
	default:
		return nil, fmt.Errorf("%w: unsupported mode %q", ErrInvalid, req.Mode)
	}
	if strings.TrimSpace(req.Script) != "" && req.Mode == "" {
		mode = "script"
	}

	tpl := strings.ToLower(strings.TrimSpace(req.Template))
	if tpl == "" {
		tpl = "minimax_h3"
	}

	priority := req.GPUPriority
	if len(priority) == 0 {
		switch tpl {
		case "small_model":
			priority = []string{"L4", "A100", "G4", "T4"}
		case "minimax_h3":
			priority = []string{"G4", "H100", "A100"}
		default:
			priority = cfg.DefaultGPUPriority
		}
	}
	cleanPriority := make([]string, 0, len(priority))
	seen := map[string]struct{}{}
	for _, raw := range priority {
		spec, ok := LookupAccelerator(raw)
		if !ok {
			return nil, fmt.Errorf("%w: unsupported gpu %q", ErrInvalid, raw)
		}
		if _, dup := seen[spec.ID]; !dup {
			seen[spec.ID] = struct{}{}
			cleanPriority = append(cleanPriority, spec.ID)
		}
	}
	if len(cleanPriority) == 0 {
		cleanPriority = []string{"G4", "H100", "A100"}
	}

	highMem := cfg.DefaultHighMem
	if req.HighMem != nil {
		highMem = *req.HighMem
	}
	mountDrive := true
	if req.MountDrive != nil {
		mountDrive = *req.MountDrive
	}
	driveDir := strings.TrimSpace(req.DriveCacheDir)
	if driveDir == "" {
		driveDir = cfg.DriveCacheDir
	}
	offPeak := cfg.OffPeakOnly
	if req.OffPeakOnly != nil {
		offPeak = *req.OffPeakOnly
	}
	autoStop := cfg.AutoStopOnComplete
	if req.AutoStopOnComplete != nil {
		autoStop = *req.AutoStopOnComplete
	}
	if mode == "interactive" && req.AutoStopOnComplete == nil {
		autoStop = false
	}
	relayProtected := mode != "script" && !autoStop
	if req.RelayProtected != nil {
		relayProtected = *req.RelayProtected
		if relayProtected {
			autoStop = false
		}
	}
	idleMin := cfg.IdleReleaseMinutes
	if req.IdleReleaseMinutes != nil {
		idleMin = max(0, *req.IdleReleaseMinutes)
	}
	notifySession := cfg.NotifySessionOnEvent
	if req.NotifySession != nil {
		notifySession = *req.NotifySession
	}
	maxWait := cfg.MaxWaitMinutes
	if req.MaxWaitMinutes != nil {
		maxWait = max(0, *req.MaxWaitMinutes)
		if maxWait > 43200 {
			maxWait = 43200
		}
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		switch tpl {
		case "minimax_h3":
			title = "MiniMax H3 视频生成任务"
		case "small_model":
			title = "小模型推理 / 微调任务"
		default:
			title = "Colab GPU 算力任务"
		}
	}

	agentID, sessionID := normalizeSessionTarget(req.AgentID, req.SessionID, req.SessionKey)
	workspace := strings.TrimSpace(req.Workspace)
	connID := strings.TrimSpace(req.ConnectionID)
	targetBotID := strings.TrimSpace(req.TargetBotID)
	targetBotName := ""
	if targetBotID != "" {
		s.mu.Lock()
		dispatcher := s.botDispatcher
		s.mu.Unlock()
		if dispatcher == nil {
			return nil, fmt.Errorf("%w: 当前服务未启用专业 Bot 派单能力，请改选现有会话", ErrInvalid)
		}
		if botsList, bErr := dispatcher.ListBots(ctx); bErr == nil {
			matched := false
			for _, b := range botsList {
				if strings.EqualFold(b.ID, targetBotID) || strings.EqualFold(b.Slug, targetBotID) || strings.EqualFold(b.Name, targetBotID) {
					targetBotID = b.ID
					targetBotName = b.Name
					if workspace == "" && strings.TrimSpace(b.Workspace) != "" {
						workspace = strings.TrimSpace(b.Workspace)
					}
					if connID == "" && strings.TrimSpace(b.ConnectionID) != "" {
						connID = strings.TrimSpace(b.ConnectionID)
					}
					matched = true
					break
				}
			}
			if !matched {
				return nil, fmt.Errorf("%w: 未找到目标 Bot %q", ErrNotFound, targetBotID)
			}
		}
	}
	if (workspace == "" || agentID == "") && sessionID != "" && s.options.Store != nil {
		var sess map[string]any
		if agentID != "" {
			sess, _ = s.options.Store.GetSession(ctx, agentID, sessionID)
		} else {
			sess, _ = s.options.Store.FindSessionByID(ctx, sessionID)
		}
		if sess != nil {
			if workspace == "" {
				workspace, _ = sess["workspace"].(string)
			}
			if connID == "" {
				connID, _ = sess["connection_id"].(string)
			}
			if agentID == "" {
				agentID, _ = sess["agent_id"].(string)
			}
		}
	}
	sessionKey := ""
	if agentID != "" && sessionID != "" {
		sessionKey = agentID + "::" + sessionID
	}
	if mode == "agent_managed" && strings.TrimSpace(req.Script) == "" && targetBotID == "" && sessionKey == "" {
		return nil, fmt.Errorf("%w: 「交给 Agent 全托管」模式必须选择一个目标 Bot 或现有会话，否则抢到 GPU 后将无人接管", ErrInvalid)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	job := &ComputeJob{
		ID:                 "colab-" + randomHex(6),
		Title:              title,
		Mode:               mode,
		Template:           tpl,
		State:              JobStateQueued,
		GPUPriority:        cleanPriority,
		HighMem:            highMem,
		MountDrive:         mountDrive,
		DriveCacheDir:      driveDir,
		Prompt:             strings.TrimSpace(req.Prompt),
		Script:             req.Script,
		ArtifactPaths:      cleanStringList(req.ArtifactPaths),
		OutputDir:          strings.TrimSpace(req.OutputDir),
		Workspace:          strings.TrimSpace(workspace),
		ConnectionID:       strings.TrimSpace(connID),
		TargetBotID:        targetBotID,
		TargetBotName:      targetBotName,
		AgentID:            agentID,
		SessionID:          sessionID,
		SessionKey:         sessionKey,
		MaxWaitMinutes:     maxWait,
		OffPeakOnly:        offPeak,
		AutoStopOnComplete: autoStop,
		RelayProtected:     relayProtected,
		IdleReleaseMinutes: idleMin,
		NotifySession:      notifySession,
		StageLabel:         "排队等待分配 GPU",
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	handoffSummary := ""
	if targetBotName != "" {
		handoffSummary = fmt.Sprintf(" · 抢到后交给 Bot「%s」", targetBotName)
	} else if targetBotID != "" {
		handoffSummary = fmt.Sprintf(" · 抢到后交给 Bot「%s」", targetBotID)
	} else if sessionKey != "" {
		handoffSummary = " · 抢到后唤醒已选会话"
	}
	appendJobLogLocked(job, "info", fmt.Sprintf("任务已入队 · 优先链: %s%s · 自动关机止损: %v", strings.Join(cleanPriority, " → "), handoffSummary, autoStop))

	jobCtx, jobCancel := context.WithCancel(s.parentCtx)
	fallbackCh := make(chan struct{}, 1)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		jobCancel()
		return nil, ErrDisabled
	}
	s.jobs[job.ID] = job
	s.jobOrder = append(s.jobOrder, job.ID)
	s.jobCancels[job.ID] = jobCancel
	s.jobFallbackSignals[job.ID] = fallbackCh
	s.persistStateLocked()
	cp := *job
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runJobLifecycle(jobCtx, job.ID, fallbackCh)
	}()

	return &cp, nil
}

// GetJob returns a snapshot of one job by ID.
func (s *Service) GetJob(jobID string) (*ComputeJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[strings.TrimSpace(jobID)]
	if !ok {
		return nil, fmt.Errorf("%w: job %q", ErrNotFound, jobID)
	}
	cp := *j
	cp.GPUPriority = append([]string(nil), j.GPUPriority...)
	cp.ArtifactPaths = append([]string(nil), j.ArtifactPaths...)
	cp.SyncedArtifacts = append([]SyncedArtifact(nil), j.SyncedArtifacts...)
	cp.Logs = append([]LogLine(nil), j.Logs...)
	return &cp, nil
}

// CancelJob cancels a queued/running job and optionally releases its bound runtime.
func (s *Service) CancelJob(ctx context.Context, jobID string, releaseRuntime bool) (*ComputeJob, error) {
	id := strings.TrimSpace(jobID)
	s.mu.Lock()
	j, ok := s.jobs[id]
	if !ok {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: job %q", ErrNotFound, id)
	}
	cancelFn := s.jobCancels[id]
	delete(s.jobCancels, id)
	delete(s.jobFallbackSignals, id)
	endpoint := j.Endpoint
	if !j.State.IsTerminal() {
		j.State = JobStateCanceled
		j.StageLabel = "已手动取消"
		j.NextRetryAt = ""
		j.CompletedAt = time.Now().UTC().Format(time.RFC3339)
		j.UpdatedAt = j.CompletedAt
		appendJobLogLocked(j, "warn", "用户/Agent 取消了当前任务")
		s.persistStateLocked()
	}
	cp := *j
	s.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	if releaseRuntime && endpoint != "" {
		_ = s.UnassignRuntime(ctx, endpoint)
	}
	return &cp, nil
}

// TriggerJobFallback moves a queued job to the next GPU in its priority chain immediately.
func (s *Service) TriggerJobFallback(jobID string) (*ComputeJob, error) {
	id := strings.TrimSpace(jobID)
	s.mu.Lock()
	j, ok := s.jobs[id]
	if !ok {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: job %q", ErrNotFound, id)
	}
	if j.State != JobStateQueued && j.State != JobStateAcquiring {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: job is not waiting for GPU", ErrConflict)
	}
	if j.ActivePriorityIndex+1 < len(j.GPUPriority) {
		j.ActivePriorityIndex++
		nextGPU := j.GPUPriority[j.ActivePriorityIndex]
		appendJobLogLocked(j, "info", fmt.Sprintf("手动触发降级：切换目标至 %s 并立即重新尝试", nextGPU))
		j.StageLabel = fmt.Sprintf("已降级尝试 %s", nextGPU)
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		s.persistStateLocked()
	}
	sig := s.jobFallbackSignals[id]
	cp := *j
	s.mu.Unlock()

	if sig != nil {
		select {
		case sig <- struct{}{}:
		default:
		}
	}
	return &cp, nil
}

// UpdateQueuedJob updates a queued or acquiring Colab job's parameters in place (max wait duration,
// GPU priority chain, prompt, off-peak toggle, relay protection, etc.) without losing its queue state.
func (s *Service) UpdateQueuedJob(jobID string, req UpdateJobRequest) (*ComputeJob, error) {
	id := strings.TrimSpace(jobID)
	var cleanPriority []string
	if len(req.GPUPriority) > 0 {
		seen := map[string]struct{}{}
		for _, raw := range req.GPUPriority {
			spec, ok := LookupAccelerator(raw)
			if !ok {
				return nil, fmt.Errorf("%w: unsupported gpu %q", ErrInvalid, raw)
			}
			if _, dup := seen[spec.ID]; !dup {
				seen[spec.ID] = struct{}{}
				cleanPriority = append(cleanPriority, spec.ID)
			}
		}
		if len(cleanPriority) == 0 {
			return nil, fmt.Errorf("%w: gpu_priority cannot be empty", ErrInvalid)
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	j, ok := s.jobs[id]
	if !ok {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: job %q", ErrNotFound, id)
	}
	if j.State != JobStateQueued && j.State != JobStateAcquiring {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: 仅排队中的任务支持在线调整参数", ErrConflict)
	}

	var changes []string
	wakeNow := req.ProbeNow != nil && *req.ProbeNow

	if req.Title != nil {
		if t := strings.TrimSpace(*req.Title); t != "" && t != j.Title {
			j.Title = t
			changes = append(changes, "标题")
		}
	}
	if len(cleanPriority) > 0 {
		if strings.Join(cleanPriority, ",") != strings.Join(j.GPUPriority, ",") {
			j.GPUPriority = cleanPriority
			j.ActivePriorityIndex = 0
			changes = append(changes, "卡型="+strings.Join(cleanPriority, "→"))
			wakeNow = true
		}
	}
	if req.HighMem != nil && *req.HighMem != j.HighMem {
		j.HighMem = *req.HighMem
		changes = append(changes, fmt.Sprintf("High-RAM=%v", j.HighMem))
	}
	if req.MountDrive != nil && *req.MountDrive != j.MountDrive {
		j.MountDrive = *req.MountDrive
		changes = append(changes, fmt.Sprintf("挂载Drive=%v", j.MountDrive))
	}
	if req.MaxWaitMinutes != nil {
		mw := max(0, *req.MaxWaitMinutes)
		if mw > 43200 {
			mw = 43200
		}
		if mw != j.MaxWaitMinutes {
			j.MaxWaitMinutes = mw
			if mw == 0 {
				changes = append(changes, "最长排队=持续不超时")
			} else {
				changes = append(changes, fmt.Sprintf("最长排队=%dm", mw))
			}
		}
	}
	if req.OffPeakOnly != nil && *req.OffPeakOnly != j.OffPeakOnly {
		j.OffPeakOnly = *req.OffPeakOnly
		changes = append(changes, fmt.Sprintf("低峰错峰=%v", j.OffPeakOnly))
		if !j.OffPeakOnly {
			wakeNow = true
		}
	}
	if req.IdleReleaseMinutes != nil {
		im := max(0, *req.IdleReleaseMinutes)
		if im > 360 {
			im = 360
		}
		if im != j.IdleReleaseMinutes {
			j.IdleReleaseMinutes = im
			changes = append(changes, fmt.Sprintf("空载释放=%dm", im))
		}
	}
	if req.RelayProtected != nil {
		rp := *req.RelayProtected
		if rp != j.RelayProtected {
			j.RelayProtected = rp
			changes = append(changes, fmt.Sprintf("防Bot误关=%v", rp))
		}
		if rp {
			j.AutoStopOnComplete = false
		}
	}
	if req.AutoStopOnComplete != nil {
		as := *req.AutoStopOnComplete
		if j.RelayProtected && as && req.RelayProtected == nil {
			j.RelayProtected = false
		}
		if as != j.AutoStopOnComplete {
			j.AutoStopOnComplete = as
			changes = append(changes, fmt.Sprintf("跑完自动释放=%v", as))
		}
	}
	if req.Prompt != nil {
		p := strings.TrimSpace(*req.Prompt)
		if p != j.Prompt {
			j.Prompt = p
			changes = append(changes, "任务需求已更新")
		}
	}

	if len(changes) > 0 || wakeNow {
		summary := "已在线调整排队参数"
		if len(changes) > 0 {
			summary += "：" + strings.Join(changes, " · ")
		}
		if wakeNow {
			summary += "（已触发立即重新探测）"
		}
		j.UpdatedAt = nowStr
		appendJobLogLocked(j, "info", summary)
		s.persistStateLocked()
	}

	sig := s.jobFallbackSignals[id]
	cp := *j
	cp.GPUPriority = append([]string(nil), j.GPUPriority...)
	cp.Logs = append([]LogLine(nil), j.Logs...)
	s.mu.Unlock()

	if wakeNow && sig != nil {
		select {
		case sig <- struct{}{}:
		default:
		}
	}
	return &cp, nil
}

func (s *Service) runJobLifecycle(ctx context.Context, jobID string, fallbackCh <-chan struct{}) {
	defer func() {
		s.mu.Lock()
		delete(s.jobCancels, jobID)
		delete(s.jobFallbackSignals, jobID)
		s.mu.Unlock()
	}()

	job, err := s.GetJob(jobID)
	if err != nil {
		return
	}
	// Phase 1: Gentle anti-abuse GPU acquisition loop (re-evaluates live job deadline & GPU chain each round).
	rt, assigned := s.acquireWithBackoff(ctx, jobID, fallbackCh, job.AttemptCount)
	if !assigned || rt == nil {
		return
	}

	// Register runtime & start keep-alive + idle auto-release guard.
	s.registerManagedRuntime(rt, jobID)

	// Refresh latest job snapshot.
	job, err = s.GetJob(jobID)
	if err != nil || job.State.IsTerminal() {
		return
	}

	// Optional GPU telemetry probe & automatic Google Drive persistent model cache mount.
	if rt.ProxyURL != "" && rt.proxyToken != "" {
		if tele, kid, pErr := s.jupyter.ProbeGPU(ctx, rt.ProxyURL, rt.proxyToken, rt.KernelID); pErr == nil {
			s.updateRuntimeTelemetry(rt.Endpoint, kid, tele)
			if tele != nil {
				s.addJobLog(jobID, "ok", fmt.Sprintf("GPU 就绪：%s (VRAM %.1f / %.1f GB · Util %.0f%%)", tele.GPUName, tele.VRAMUsedMB/1024, tele.VRAMTotalMB/1024, tele.GPUUtilPct))
			}
		}

		if job.MountDrive {
			s.updateJobProgress(jobID, JobStateRunning, 8, "正在挂载 Google Drive 并接管模型缓存")
			s.addJobLog(jobID, "info", fmt.Sprintf("正在自动挂载 Google Drive 并将 HF/Torch/ModelScope/MiniMax-H3 缓存重定向至 %s …", job.DriveCacheDir))
			if driveSummary, dErr := s.MountDriveOnRuntime(ctx, rt.Endpoint, job.DriveCacheDir, jobID); dErr != nil {
				s.addJobLog(jobID, "warn", fmt.Sprintf("Google Drive 自动挂载未完成（可稍后在界面重试）：%v", dErr))
			} else if driveSummary != nil {
				s.addJobLog(jobID, "ok", fmt.Sprintf(
					"Google Drive 持久化缓存已就绪：%s（已缓存 %d 个模型目录 · %.2f GB，HF/Torch/ModelScope 与 /content/models 已自动接管）",
					driveSummary.CachePath, len(driveSummary.CachedModels), driveSummary.TotalSizeGB,
				))
			}
		}
	}

	// Mode: agent_managed or interactive without embedded script -> hand off live GPU to Bot / Agent / User!
	if strings.TrimSpace(job.Script) == "" {
		driveLine := "未启用 Drive 挂载"
		var teleLine string
		var targetBotID, targetBotName, callerSessionKey, callerWorkspace, callerConnID string
		var dispatcher BotDispatcher

		s.mu.Lock()
		dispatcher = s.botDispatcher
		if curRT, exists := s.runtimes[rt.Endpoint]; exists {
			if curRT.DriveMounted {
				driveLine = fmt.Sprintf("已挂载 `%s`（HF_HOME / TORCH_HOME / MODELSCOPE_CACHE / MINIMAX_H3_CACHE 与 `/content/models` 已全部指向此持久化目录，已缓存 %.2f GB）", curRT.DriveCachePath, curRT.DriveCacheSizeGB)
			} else if job.MountDrive {
				driveLine = fmt.Sprintf("目标目录 `%s`（如未完成请调用 `mount_drive`）", job.DriveCacheDir)
			}
			if curRT.Telemetry != nil && curRT.Telemetry.VRAMTotalMB > 0 {
				teleLine = fmt.Sprintf("%s（显存 %.1f / %.1f GB）", curRT.Telemetry.GPUName, curRT.Telemetry.VRAMUsedMB/1024, curRT.Telemetry.VRAMTotalMB/1024)
			}
		} else if job.MountDrive {
			driveLine = fmt.Sprintf("目标目录 `%s`（如未完成请调用 `mount_drive`）", job.DriveCacheDir)
		}
		if j, ok := s.jobs[jobID]; ok && !j.State.IsTerminal() {
			targetBotID = strings.TrimSpace(j.TargetBotID)
			targetBotName = strings.TrimSpace(j.TargetBotName)
			callerSessionKey = strings.TrimSpace(j.SessionKey)
			callerWorkspace = strings.TrimSpace(j.Workspace)
			callerConnID = strings.TrimSpace(j.ConnectionID)
			j.State = JobStateRunning
			j.ProgressPct = 100
			if targetBotID != "" {
				label := targetBotName
				if label == "" {
					label = targetBotID
				}
				j.StageLabel = fmt.Sprintf("已分配 %s · 正在派单给 Bot「%s」", rt.Accelerator, label)
			} else if callerSessionKey != "" {
				j.StageLabel = fmt.Sprintf("已分配 %s · 已唤醒 Agent 会话接管", rt.Accelerator)
			} else {
				j.StageLabel = fmt.Sprintf("已分配 %s · 等待交互使用", rt.Accelerator)
			}
			j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			if j.IdleReleaseMinutes > 0 {
				appendJobLogLocked(j, "ok", fmt.Sprintf("成功抢到 %s (%s)，已开启空载 %d 分钟自动释放守护", rt.Accelerator, rt.Endpoint, j.IdleReleaseMinutes))
			} else {
				appendJobLogLocked(j, "ok", fmt.Sprintf("成功抢到 %s (%s)，已开启后台保活（不自动释放，任务完成后请手动释放）", rt.Accelerator, rt.Endpoint))
			}
			s.persistStateLocked()
		}
		s.mu.Unlock()

		brief := buildGPUHandoffBrief(job, rt, teleLine, driveLine)

		// Branch A: Dispatch directly to a specialist Bot with the live GPU + full task prompt.
		if targetBotID != "" {
			if dispatcher == nil {
				s.addJobLog(jobID, "error", "无法派发给专业 Bot：后端未启用 Bot 派单能力")
				if callerSessionKey != "" {
					s.notifySession(ctx, jobID, brief)
				}
				return
			}
			dispatchCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			res, dErr := dispatcher.DispatchBot(dispatchCtx, BotDispatchRequest{
				Bot:                targetBotID,
				Title:              fmt.Sprintf("[Colab %s] %s", rt.Accelerator, job.Title),
				Prompt:             brief,
				OperationID:        "colab-" + jobID,
				CallerSessionKey:   callerSessionKey,
				CallerWorkspace:    callerWorkspace,
				CallerConnectionID: callerConnID,
			})
			cancel()
			if dErr != nil {
				s.mu.Lock()
				if j, ok := s.jobs[jobID]; ok && !j.State.IsTerminal() {
					j.LastError = fmt.Sprintf("Bot 派单失败：%v", dErr)
					j.StageLabel = fmt.Sprintf("已分配 %s · Bot 派单失败（请手动接管）", rt.Accelerator)
					j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					appendJobLogLocked(j, "error", fmt.Sprintf("派单给 Bot「%s」失败：%v", firstNonEmpty(targetBotName, targetBotID), dErr))
					s.persistStateLocked()
				}
				s.mu.Unlock()
				if callerSessionKey != "" {
					s.notifySession(ctx, jobID, brief+"\n\n> 注意：自动派单给 Bot 失败（"+dErr.Error()+"），已回退通知当前会话接管该 GPU。")
				}
				return
			}

			botDisplay := firstNonEmpty(res.BotName, targetBotName, targetBotID)
			s.mu.Lock()
			if j, ok := s.jobs[jobID]; ok && !j.State.IsTerminal() {
				j.TargetBotName = botDisplay
				j.DispatchedBotJobID = res.BotJobID
				j.DispatchedSessionID = res.SessionID
				j.DispatchedAgentID = res.AgentID
				if res.SessionID != "" {
					j.SessionID = res.SessionID
				}
				if res.AgentID != "" {
					j.AgentID = res.AgentID
				}
				if res.SessionKey != "" {
					j.SessionKey = res.SessionKey
				}
				if res.Workspace != "" {
					j.Workspace = res.Workspace
				}
				if res.ConnectionID != "" {
					j.ConnectionID = res.ConnectionID
				}
				j.StageLabel = fmt.Sprintf("已派发给 Bot「%s」· %s 执行中", botDisplay, rt.Accelerator)
				j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				appendJobLogLocked(j, "ok", fmt.Sprintf("已带着 %s (%s) 派单给专业 Bot「%s」（Job %s · 会话 %s）", rt.Accelerator, rt.Endpoint, botDisplay, res.BotJobID, res.SessionID))
				s.persistStateLocked()
			}
			if curRT, exists := s.runtimes[rt.Endpoint]; exists {
				curRT.BoundBotName = botDisplay
				if res.SessionID != "" {
					curRT.BoundSessionID = res.SessionID
				}
				if res.AgentID != "" {
					curRT.BoundAgentID = res.AgentID
				}
			}
			s.mu.Unlock()
			return
		}

		// Branch B: Wake bound Agent session (with full prompt + live GPU + Drive cache).
		s.notifySession(ctx, jobID, brief)
		return
	}

	// Mode: script -> execute script, pull artifacts back to workspace, auto-stop & notify.
	s.updateJobProgress(jobID, JobStateRunning, 15, fmt.Sprintf("在 %s 上执行脚本", rt.Accelerator))
	s.addJobLog(jobID, "info", "开始在远端 Jupyter Kernel 执行任务脚本…")

	execRes, execErr := s.ExecOnRuntime(ctx, rt.Endpoint, job.Script, 0, func(out ExecOutput) {
		txt := strings.TrimSpace(out.Text)
		if txt == "" && out.ErrorName != "" {
			txt = out.ErrorName + ": " + out.ErrorVal
		}
		if txt == "" {
			return
		}
		lvl := "stdout"
		if out.Type == "error" || out.Name == "stderr" {
			lvl = "stderr"
		}
		for _, line := range strings.Split(txt, "\n") {
			if clean := strings.TrimSpace(line); clean != "" {
				s.addJobLog(jobID, lvl, truncateText(clean, 300))
			}
		}
	})

	if execErr != nil || (execRes != nil && !execRes.OK) {
		errMsg := "脚本执行失败"
		if execErr != nil {
			errMsg = execErr.Error()
		} else if execRes != nil && execRes.ErrorText != "" {
			errMsg = execRes.ErrorText
		}
		s.finalizeJob(ctx, jobID, JobStateFailed, errMsg, rt.Endpoint, job.AutoStopOnComplete)
		return
	}

	// Pull declared output artifacts back into the session workspace.
	if len(job.ArtifactPaths) > 0 {
		s.updateJobProgress(jobID, JobStateSyncing, 85, "正在将远端产物拉回工作区")
		for _, remotePath := range job.ArtifactPaths {
			synced, syncErr := s.PullArtifactToWorkspace(ctx, rt.Endpoint, remotePath, job.Workspace, job.ConnectionID, job.SessionID, job.OutputDir)
			if syncErr != nil {
				s.addJobLog(jobID, "warn", fmt.Sprintf("拉回产物 %s 失败：%v", remotePath, syncErr))
				continue
			}
			s.mu.Lock()
			if j, ok := s.jobs[jobID]; ok {
				j.SyncedArtifacts = append(j.SyncedArtifacts, *synced)
				appendJobLogLocked(j, "ok", fmt.Sprintf("已拉回产物 %s -> %s (%d bytes)", synced.RemotePath, synced.WorkspacePath, synced.SizeBytes))
				s.persistStateLocked()
			}
			s.mu.Unlock()
		}
	}

	s.finalizeJob(ctx, jobID, JobStateCompleted, "", rt.Endpoint, job.AutoStopOnComplete)
}

func (s *Service) acquireWithBackoff(
	ctx context.Context,
	jobID string,
	fallbackCh <-chan struct{},
	initialAttempt int,
) (*RuntimeInstance, bool) {
	attempt := max(initialAttempt, 0)
	floorIdx := 0
	lastPriorityKey := ""
	quotaCooldownUntil := map[string]int{} // gpu -> round number until which to pause re-probing after HTTP 400
	everSawRetryable := map[string]bool{}  // gpu -> true if it ever returned capacity/transient (proves usable)

	for {
		if ctx.Err() != nil {
			return nil, false
		}

		job, err := s.GetJob(jobID)
		if err != nil || job.State.IsTerminal() {
			return nil, false
		}

		// Recompute deadline live from job.MaxWaitMinutes so in-place queue edits take effect immediately.
		if job.MaxWaitMinutes > 0 {
			baseTime := time.Now()
			if job.CreatedAt != "" {
				if parsed, parseErr := time.Parse(time.RFC3339, job.CreatedAt); parseErr == nil {
					baseTime = parsed
				}
			}
			if time.Now().After(baseTime.Add(time.Duration(job.MaxWaitMinutes) * time.Minute)) {
				s.finalizeJob(ctx, jobID, JobStateFailed, "达到最长排队等待时间，已自动停止重试", "", false)
				return nil, false
			}
		}

		cfg := s.Settings()
		baseSec := cfg.BaseBackoffSec
		if baseSec <= 0 {
			baseSec = defaultBaseBackoff
		}
		maxSec := cfg.MaxBackoffSec
		if maxSec < baseSec {
			maxSec = defaultMaxBackoff
		}

		prioKey := strings.Join(job.GPUPriority, ",")
		if lastPriorityKey != "" && prioKey != lastPriorityKey {
			floorIdx = 0
			clear(quotaCooldownUntil)
		}
		lastPriorityKey = prioKey

		if job.ActivePriorityIndex > floorIdx && job.ActivePriorityIndex < len(job.GPUPriority) {
			floorIdx = job.ActivePriorityIndex
		}

		// Respect off-peak window if enabled.
		if job.OffPeakOnly && !isWithinOffPeakWindow(time.Now(), cfg.OffPeakStartHour, cfg.OffPeakEndHour) {
			waitDur := 5 * time.Minute
			if s.options.MinBackoff > 0 && s.options.MinBackoff < waitDur {
				waitDur = s.options.MinBackoff
			}
			s.setJobRetryState(jobID, attempt, int(waitDur.Seconds()), fmt.Sprintf("等待低峰时段 (%02d:00-%02d:00)", cfg.OffPeakStartHour, cfg.OffPeakEndHour), "")
			if !sleepWithCancel(ctx, waitDur, fallbackCh) {
				return nil, false
			}
			continue
		}

		attempt++
		startIdx := floorIdx
		if startIdx < 0 || startIdx >= len(job.GPUPriority) {
			startIdx = 0
		}

		var lastAPIErr *APIError
		var lastErr error
		roundHadRetryable := false
		probedCount := 0
		quotaBlockedCount := 0
		remainingCandidates := len(job.GPUPriority) - startIdx

		for idx := startIdx; idx < len(job.GPUPriority); idx++ {
			if ctx.Err() != nil {
				return nil, false
			}
			gpu := job.GPUPriority[idx]

			// If this specific GPU returned HTTP 400 earlier while other GPUs are still retryable,
			// cool it down for several rounds so we don't spam Google's API, then re-probe gently.
			if until, cooling := quotaCooldownUntil[gpu]; cooling && attempt < until && remainingCandidates > 1 {
				continue
			}

			probedCount++
			s.mu.Lock()
			if j, ok := s.jobs[jobID]; ok && !j.State.IsTerminal() {
				j.State = JobStateAcquiring
				j.AttemptCount = attempt
				j.ActivePriorityIndex = idx
				j.StageLabel = fmt.Sprintf("正在探测并申请 %s (第 %d 轮)", gpu, attempt)
				j.NextRetryAt = ""
				j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			}
			s.mu.Unlock()

			rt, assignErr := s.client.Assign(ctx, AssignRequest{
				Accelerator: gpu,
				HighMem:     job.HighMem,
			})
			if assignErr == nil && rt != nil {
				now := time.Now().UTC().Format(time.RFC3339)
				s.mu.Lock()
				if j, ok := s.jobs[jobID]; ok {
					j.Endpoint = rt.Endpoint
					j.AssignedGPU = rt.Accelerator
					j.StartedAt = now
					j.NextRetryAt = ""
					j.LastError = ""
					j.ErrorCategory = ErrCategoryNone
					j.UpdatedAt = now
					appendJobLogLocked(j, "ok", fmt.Sprintf("第 %d 轮成功分配 %s (%s · endpoint=%s)", attempt, rt.Accelerator, rt.MachineShape, rt.Endpoint))
					s.persistStateLocked()
				}
				s.mu.Unlock()
				return rt, true
			}

			lastErr = assignErr
			var apiErr *APIError
			if errors.As(assignErr, &apiErr) {
				lastAPIErr = apiErr
				switch apiErr.Category {
				case ErrCategoryAuth:
					s.finalizeJob(ctx, jobID, JobStateCircuitBroken, "Google 授权失效，已立即熔断停止抢卡："+apiErr.Message, "", false)
					return nil, false
				case ErrCategoryQuotaOrEntitlement:
					quotaBlockedCount++
					quotaCooldownUntil[gpu] = attempt + 10
					s.addJobLog(jobID, "warn", fmt.Sprintf("%s 本轮被拒 (%d)，将暂停探测该卡 10 轮：%s", gpu, apiErr.StatusCode, apiErr.Message))
					continue
				default:
					roundHadRetryable = true
					everSawRetryable[gpu] = true
					delete(quotaCooldownUntil, gpu)
					s.addJobLog(jobID, "warn", fmt.Sprintf("%s 暂不可用 (%d)：%s", gpu, apiErr.StatusCode, apiErr.Message))
				}
			} else {
				roundHadRetryable = true
				everSawRetryable[gpu] = true
				delete(quotaCooldownUntil, gpu)
				s.addJobLog(jobID, "warn", fmt.Sprintf("%s 申请异常：%v", gpu, assignErr))
			}
		}

		anyEverRetryable := false
		for idx := startIdx; idx < len(job.GPUPriority); idx++ {
			if everSawRetryable[job.GPUPriority[idx]] {
				anyEverRetryable = true
				break
			}
		}

		// Anti-abuse circuit breaker: ONLY stop when EVERY remaining candidate GPU in the chain was
		// genuinely probed (with default shape fallback already tried) and EVERY single one returned
		// HTTP 400 with zero retryable/capacity responses across any GPU.
		if !roundHadRetryable && !anyEverRetryable && probedCount == remainingCandidates && quotaBlockedCount == remainingCandidates && lastAPIErr != nil && lastAPIErr.Category == ErrCategoryQuotaOrEntitlement {
			s.mu.Lock()
			if j, ok := s.jobs[jobID]; ok {
				j.ErrorCategory = ErrCategoryQuotaOrEntitlement
			}
			s.mu.Unlock()
			s.finalizeJob(ctx, jobID, JobStateCircuitBroken, "所有候选卡型均返回拒绝 (HTTP 400)，已停止重试："+lastAPIErr.Message, "", false)
			return nil, false
		}

		// Reset ActivePriorityIndex back to floorIdx so the next round always starts from the
		// highest-priority available GPU instead of getting stuck on the last candidate.
		s.mu.Lock()
		if j, ok := s.jobs[jobID]; ok && !j.State.IsTerminal() {
			j.ActivePriorityIndex = floorIdx
		}
		s.mu.Unlock()

		delay := computeJitteredBackoff(attempt, baseSec, maxSec, s.options.MinBackoff)
		errMsg := "目标 GPU 池满，退避重试中"
		if lastAPIErr != nil {
			errMsg = lastAPIErr.Message
		} else if lastErr != nil {
			errMsg = lastErr.Error()
		}
		s.setJobRetryState(jobID, attempt, int(delay.Seconds()), fmt.Sprintf("池满温和排队 (第 %d 轮 · 下次 %ds 后)", attempt, int(delay.Seconds())), errMsg)
		s.addJobLog(jobID, "info", fmt.Sprintf("防风控温和退避：%ds 后开始第 %d 轮探测", int(delay.Seconds()), attempt+1))

		if !sleepWithCancel(ctx, delay, fallbackCh) {
			return nil, false
		}
	}
}

func computeJitteredBackoff(attempt, baseSec, maxSec int, testOverride time.Duration) time.Duration {
	if testOverride > 0 {
		return testOverride
	}
	shift := min(max(attempt-1, 0), 6)
	sec := baseSec * (1 << shift)
	if sec > maxSec {
		sec = maxSec
	}
	// Apply +/- 20% random jitter to prevent synchronized thundering-herd retries.
	jitterFactor := 0.8 + rand.Float64()*0.4
	dur := time.Duration(float64(sec)*jitterFactor) * time.Second
	if dur < 10*time.Second {
		dur = 10 * time.Second
	}
	return dur
}

func isWithinOffPeakWindow(now time.Time, startHour, endHour int) bool {
	h := now.Hour()
	if startHour == endHour {
		return true
	}
	if startHour < endHour {
		return h >= startHour && h < endHour
	}
	return h >= startHour || h < endHour
}

func sleepWithCancel(ctx context.Context, d time.Duration, wakeCh <-chan struct{}) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wakeCh:
		return true
	case <-timer.C:
		return true
	}
}

func (s *Service) registerManagedRuntime(rt *RuntimeInstance, jobID string) {
	if rt == nil || rt.Endpoint == "" {
		return
	}
	s.mu.Lock()
	jobTitle, botName, sessID, agentID := "", "", "", ""
	idleMin := s.settings.IdleReleaseMinutes
	relayProtected := false
	if j, ok := s.jobs[jobID]; ok {
		jobTitle = j.Title
		botName = j.TargetBotName
		sessID = j.SessionID
		agentID = j.AgentID
		idleMin = j.IdleReleaseMinutes
		relayProtected = j.RelayProtected
	}
	cp := *rt
	cp.BoundJobID = jobID
	cp.BoundJobTitle = jobTitle
	cp.BoundBotName = botName
	cp.BoundSessionID = sessID
	cp.BoundAgentID = agentID
	cp.IdleReleaseMinutes = idleMin
	cp.AutoGuardEnabled = idleMin > 0
	cp.RelayProtected = relayProtected
	if cp.RelayCount <= 0 {
		cp.RelayCount = 1
	}
	cp.LastActiveAt = time.Now().UTC().Format(time.RFC3339)
	if r, ok := s.observedRates[strings.ToUpper(strings.TrimSpace(cp.Accelerator))]; ok && r > 0 {
		cp.ApproxCUPerHour = r
		cp.RateMeasured = true
	}
	s.runtimes[cp.Endpoint] = &cp
	s.recordRuntimeMetaLocked(&cp)
	s.persistStateLocked()

	if oldCancel, ok := s.runtimeCancels[cp.Endpoint]; ok {
		oldCancel()
	}
	guardCtx, guardCancel := context.WithCancel(s.parentCtx)
	s.runtimeCancels[cp.Endpoint] = guardCancel
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runRuntimeGuard(guardCtx, cp.Endpoint)
	}()
}

func (s *Service) beginExec(endpoint string) {
	if clean := strings.TrimSpace(endpoint); clean != "" {
		s.mu.Lock()
		s.activeExecs[clean]++
		s.mu.Unlock()
	}
}

func (s *Service) endExec(endpoint string) {
	if clean := strings.TrimSpace(endpoint); clean != "" {
		s.mu.Lock()
		if n := s.activeExecs[clean]; n <= 1 {
			delete(s.activeExecs, clean)
		} else {
			s.activeExecs[clean] = n - 1
		}
		s.mu.Unlock()
	}
}

// runRuntimeGuard maintains a 3-layer keep-alive loop (Tunnel Frontend ping every 60s +
// proxy token auto-refresh + lightweight idle Jupyter kernel heartbeat every 4m) so Google Colab's
// ~30m idle VM reaper never prematurely reclaims scarce GPUs, while strictly respecting any
// user-configured idle_release_minutes threshold.
func (s *Service) runRuntimeGuard(ctx context.Context, endpoint string) {
	keepAliveInterval := s.options.KeepAliveInterval
	if keepAliveInterval <= 0 {
		keepAliveInterval = 60 * time.Second
	}
	kernelHBInterval := s.options.KernelHeartbeatInterval
	if kernelHBInterval <= 0 {
		if s.options.KeepAliveInterval > 0 {
			// Fast unit-test mode: keep kernel heartbeats proportional to fast test ticks.
			kernelHBInterval = max(4*keepAliveInterval, 150*time.Millisecond)
		} else {
			kernelHBInterval = 4 * time.Minute
		}
	}

	// Fire the very first keep-alive check quickly (5s in prod, immediate in tests) so heartbeat
	// health is verified right after acquisition or service restart instead of waiting a full interval.
	initialDelay := min(5*time.Second, keepAliveInterval)
	initialTimer := time.NewTimer(initialDelay)
	defer initialTimer.Stop()

	ticker := time.NewTicker(keepAliveInterval)
	defer ticker.Stop()

	var (
		lastKernelHBAt time.Time
		lastErrLogAt   time.Time
		loggedReady    bool
	)

	runTick := func(forceKernelCheck bool) bool {
		s.mu.Lock()
		rt, ok := s.runtimes[endpoint]
		if !ok {
			s.mu.Unlock()
			return false
		}
		idleMin := rt.IdleReleaseMinutes
		lastActiveStr := rt.LastActiveAt
		boundJobID := rt.BoundJobID
		execInFlight := s.activeExecs[endpoint] > 0
		boundJobBusy := false
		if boundJobID != "" {
			if j, exists := s.jobs[boundJobID]; exists && (j.State == JobStateRunning || j.State == JobStateSyncing) && strings.TrimSpace(j.Script) != "" {
				boundJobBusy = true
			}
		}
		s.mu.Unlock()

		// 0. Enforce user-configured idle auto-release threshold (when enabled) based strictly on
		// real user/Bot LastActiveAt — background keep-alive heartbeats never reset LastActiveAt.
		if idleMin > 0 && !boundJobBusy && !execInFlight && lastActiveStr != "" {
			if lastActive, err := time.Parse(time.RFC3339, lastActiveStr); err == nil {
				if time.Since(lastActive) >= time.Duration(idleMin)*time.Minute {
					s.addJobLog(boundJobID, "warn", fmt.Sprintf("触发防忘关守护：实例 %s 连续空载超过 %d 分钟，正在自动释放止损…", endpoint, idleMin))
					_ = s.UnassignRuntime(context.Background(), endpoint)
					s.notifySession(context.Background(), boundJobID, fmt.Sprintf(
						"[Colab 算力台 · 防忘关止损] 实例 `%s` 已连续空载超过 %d 分钟，已自动释放（unassign）停止消耗 Compute Units。",
						endpoint, idleMin,
					))
					return false
				}
			}
		}

		// Layer 1: Tunnel Frontend keep-alive ping (/tun/m/<ep>/keep-alive/).
		pingCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		kaErr := s.client.KeepAlive(pingCtx, endpoint)
		cancel()

		now := time.Now().UTC()
		nowStr := now.Format(time.RFC3339)
		if kaErr == nil {
			s.mu.Lock()
			if cur, exists := s.runtimes[endpoint]; exists {
				cur.LastKeepAliveAt = nowStr
				cur.LastKeepAliveError = ""
				cur.KeepAliveCount++
			}
			s.mu.Unlock()
			if !loggedReady && boundJobID != "" {
				loggedReady = true
				s.addJobLog(boundJobID, "info", fmt.Sprintf("后台三层保活已就绪（Tunnel 每 %s 心跳 + Proxy Token 自动续期 + 空闲 Kernel 每 %s 轻量活跃保活）", keepAliveInterval.Round(time.Second), kernelHBInterval.Round(time.Second)))
			}
		} else {
			errMsg := truncateText(kaErr.Error(), 180)
			s.mu.Lock()
			if cur, exists := s.runtimes[endpoint]; exists {
				cur.LastKeepAliveError = errMsg
			}
			s.mu.Unlock()
			if boundJobID != "" && (lastErrLogAt.IsZero() || time.Since(lastErrLogAt) >= 5*time.Minute) {
				lastErrLogAt = now
				s.addJobLog(boundJobID, "warn", fmt.Sprintf("Tunnel 保活心跳异常（将自动重试）：%s", errMsg))
			}
			// If Colab explicitly reports 404/410, trigger a live assignment sync so a reclaimed VM
			// is detected and alerted immediately instead of silently lingering.
			var apiErr *APIError
			if errors.As(kaErr, &apiErr) && (apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusGone) {
				go func() {
					rCtx, rCancel := context.WithTimeout(s.parentCtx, 20*time.Second)
					defer rCancel()
					_ = s.Refresh(rCtx)
				}()
				return true
			}
		}

		// Layer 2 & 3: Proxy Token Auto-Refresh + Idle Jupyter Kernel Activity Heartbeat.
		// Google Colab's scarce-GPU (G4/A100/H100) VM reaper reclaims runtimes after ~30m of
		// zero Jupyter kernel execution even when TFE keep-alive pings succeed. Executing a
		// zero-VRAM pure-Python no-op every ~4m while idle keeps kernel.last_activity & active
		// WS connections fresh without ever touching busy kernels or allocating CUDA memory.
		if !forceKernelCheck && !lastKernelHBAt.IsZero() && time.Since(lastKernelHBAt) < kernelHBInterval {
			return true
		}

		s.mu.Lock()
		stillBusy := s.activeExecs[endpoint] > 0
		s.mu.Unlock()
		if stillBusy {
			lastKernelHBAt = now
			s.mu.Lock()
			if cur, exists := s.runtimes[endpoint]; exists {
				cur.LastKernelHeartbeatAt = nowStr
			}
			s.mu.Unlock()
			return true
		}

		hbCtx, hbCancel := context.WithTimeout(ctx, 25*time.Second)
		defer hbCancel()

		liveRT, rErr := s.resolveRuntimeWithProxy(hbCtx, endpoint)
		if rErr != nil || liveRT == nil || strings.TrimSpace(liveRT.ProxyURL) == "" || strings.TrimSpace(liveRT.proxyToken) == "" {
			return true
		}

		// Inspect kernel state first: hits <proxy_url>/api/kernels (resets proxy HTTP idle timer)
		// and ensures we NEVER interfere when any user/Bot workload is actively executing.
		kernels, kErr := s.jupyter.ListKernels(hbCtx, liveRT.ProxyURL, liveRT.proxyToken)
		if kErr == nil {
			for _, k := range kernels {
				if k.isBusy() {
					lastKernelHBAt = now
					s.mu.Lock()
					if cur, exists := s.runtimes[endpoint]; exists {
						cur.LastKernelHeartbeatAt = nowStr
					}
					s.mu.Unlock()
					return true
				}
			}
		}

		// Double-check no user exec started while we probed kernels.
		s.mu.Lock()
		if s.activeExecs[endpoint] > 0 {
			s.mu.Unlock()
			lastKernelHBAt = now
			return true
		}
		s.mu.Unlock()

		// Execute a tiny pure-stdlib Python no-op (0 MB GPU VRAM, ~150ms, no stdout) to refresh
		// Jupyter kernel last_activity + WebSocket channel traffic on Colab's backend VM reaper.
		res, hbErr := s.jupyter.ExecuteCodeWithOptions(
			hbCtx,
			liveRT.ProxyURL,
			liveRT.proxyToken,
			liveRT.KernelID,
			"_astrorder_ka = __import__('time').time()",
			ExecuteOptions{
				AllowStdin:        false,
				FreshKernel:       false,
				InterruptOnCancel: false,
			},
		)
		if hbErr == nil && res != nil && res.OK {
			lastKernelHBAt = now
			s.mu.Lock()
			if cur, exists := s.runtimes[endpoint]; exists {
				if res.KernelID != "" {
					cur.KernelID = res.KernelID
				}
				cur.LastKernelHeartbeatAt = nowStr
				// If TFE keep-alive succeeded or kernel heartbeat succeeded, keep LastKeepAliveAt fresh.
				if cur.LastKeepAliveAt == "" {
					cur.LastKeepAliveAt = nowStr
				}
			}
			s.mu.Unlock()
		}
		return true
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-initialTimer.C:
			if !runTick(false) {
				return
			}
		case <-ticker.C:
			if !runTick(false) {
				return
			}
		}
	}
}

func (s *Service) updateRuntimeTelemetry(endpoint, kernelID string, tele *GPUTelemetry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rt, ok := s.runtimes[endpoint]
	if !ok {
		return
	}
	if kernelID != "" {
		rt.KernelID = kernelID
	}
	if tele != nil {
		cp := *tele
		rt.Telemetry = &cp
	}
	rt.LastActiveAt = time.Now().UTC().Format(time.RFC3339)
}

// MountDriveOnRuntime mounts Google Drive on an active Colab runtime using Colab's official
// dfs_ephemeral credentials-propagation protocol and redirects HF/Torch/ModelScope/MiniMax-H3 caches
// into the user's persistent Google Drive folder so models never have to be re-downloaded.
func (s *Service) MountDriveOnRuntime(ctx context.Context, endpoint, cacheSubdir, jobID string) (*DriveMountSummary, error) {
	rt, err := s.resolveRuntimeWithProxy(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cacheSubdir) == "" {
		cacheSubdir = s.Settings().DriveCacheDir
	}
	if strings.TrimSpace(jobID) == "" {
		jobID = rt.BoundJobID
	}

	mountCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	s.beginExec(rt.Endpoint)
	defer s.endExec(rt.Endpoint)

	var hookErr error
	waitedForConsent := false
	onColabReq := func(reqCtx context.Context, authType, colabMsgID string, _ jupyterWireMsg) error {
		if authType != "dfs_ephemeral" {
			return nil
		}
		prop, pErr := s.client.StartDriveCredentialPropagation(reqCtx, rt.Endpoint)
		if pErr != nil {
			hookErr = pErr
			return pErr
		}

		// Drive consent required for this runtime: surface consent URL to UI, broadcast native
		// Astrorder desktop/Dynamic-Island/Push notification, AND auto-poll every 3s so the user
		// only needs to click "Allow" in the browser (no second confirmation click required!).
		if !prop.Authorized && prop.UnauthorizedRedirectURI != "" {
			waitedForConsent = true
			waitCh := make(chan struct{}, 1)
			s.mu.Lock()
			if oldCh, exists := s.driveAuthWaiters[rt.Endpoint]; exists {
				close(oldCh)
			}
			s.driveAuthWaiters[rt.Endpoint] = waitCh
			if curRT, ok := s.runtimes[rt.Endpoint]; ok {
				curRT.DriveAuthURL = prop.UnauthorizedRedirectURI
				curRT.DriveError = ""
			}
			if s.drivePreauth != nil && s.drivePreauth.Endpoint == rt.Endpoint && isDrivePreauthActiveState(s.drivePreauth.State) {
				s.drivePreauth.State = "waiting_consent"
				s.drivePreauth.DriveAuthURL = prop.UnauthorizedRedirectURI
				s.drivePreauth.StageLabel = "等待浏览器点击一次「允许」（点完 3 秒内自动检测并继续挂载）"
				s.drivePreauth.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			}
			if jobID != "" {
				if j, ok := s.jobs[jobID]; ok {
					j.DriveAuthURL = prop.UnauthorizedRedirectURI
					j.StageLabel = "Google Drive 挂载待授权，请在浏览器点一次允许"
					appendJobLogLocked(j, "warn", "挂载 Google Drive 需在浏览器点一次「允许」（点完后星序将自动检测续挂）："+prop.UnauthorizedRedirectURI)
					s.persistStateLocked()
				}
			}
			s.mu.Unlock()

			// 1. Broadcast native Astrorder system notification (Dynamic Island + Desktop OS + Web Push)
			// even when the job has no user chat session yet (e.g. specialist Bot dispatch).
			s.publishNotice(
				reqCtx,
				"approval_pending",
				fmt.Sprintf("colab-drive-auth:%s:%d", rt.Endpoint, time.Now().Unix()),
				"Colab 算力台 · Google Drive 挂载待授权",
				fmt.Sprintf("实例 %s (%s) 需要您在浏览器点一次「允许」以挂载模型缓存（点完自动继续挂载）", rt.Accelerator, rt.Endpoint),
				jobID,
				PagePath,
			)

			// 2. Also notify bound session if available.
			s.notifySession(reqCtx, jobID, fmt.Sprintf(
				"[Colab 算力台 · Google Drive 挂载待授权]\n"+
					"实例 `%s` (%s) 需要您在浏览器批准一次 Drive 挂载权限，以便持久化复用模型权重：\n%s\n\n"+
					"在浏览器点击「允许」后，星序将在 **3 秒内自动检测并继续挂载**（也可以在「算力」页点击立即继续）。",
				rt.Endpoint, rt.Accelerator, prop.UnauthorizedRedirectURI,
			))

			defer func() {
				s.mu.Lock()
				if curCh, ok := s.driveAuthWaiters[rt.Endpoint]; ok && curCh == waitCh {
					delete(s.driveAuthWaiters, rt.Endpoint)
				}
				if curRT, ok := s.runtimes[rt.Endpoint]; ok {
					curRT.DriveAuthURL = ""
				}
				if s.drivePreauth != nil && s.drivePreauth.Endpoint == rt.Endpoint {
					s.drivePreauth.DriveAuthURL = ""
					if reqCtx.Err() == nil && s.drivePreauth.State == "waiting_consent" {
						s.drivePreauth.State = "mounting"
						s.drivePreauth.StageLabel = "已检测到授权批准，正在挂载并校验缓存目录…"
						s.drivePreauth.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					}
				}
				if jobID != "" {
					if j, ok := s.jobs[jobID]; ok {
						j.DriveAuthURL = ""
					}
				}
				s.mu.Unlock()
			}()

			pollInterval := s.options.DriveAuthPollInterval
			if pollInterval <= 0 {
				pollInterval = 3 * time.Second
			}
			pollTicker := time.NewTicker(pollInterval)
			defer pollTicker.Stop()

		waitConsent:
			for {
				select {
				case <-reqCtx.Done():
					hookErr = fmt.Errorf("等待浏览器完成 Google Drive 授权超时或已取消")
					return hookErr
				case <-waitCh:
					break waitConsent
				case <-pollTicker.C:
					// Auto-detect browser approval without requiring the user to click a second button!
					checkCtx, cancelCheck := context.WithTimeout(reqCtx, 10*time.Second)
					nextProp, checkErr := s.client.StartDriveCredentialPropagation(checkCtx, rt.Endpoint)
					cancelCheck()
					if checkErr == nil && nextProp != nil && nextProp.Authorized {
						prop = nextProp
						break waitConsent
					}
				}
			}
		}

		if fErr := s.client.FinishDriveCredentialPropagation(reqCtx, rt.Endpoint, prop.XSRFToken); fErr != nil {
			hookErr = fErr
			return fErr
		}
		return nil
	}

	summary, err := s.jupyter.MountDriveAndSetupCache(
		mountCtx,
		rt.ProxyURL,
		rt.proxyToken,
		rt.KernelID,
		cacheSubdir,
		onColabReq,
	)
	if err != nil {
		if hookErr != nil {
			err = fmt.Errorf("%v (drive propagation: %w)", err, hookErr)
		}
		s.mu.Lock()
		if curRT, ok := s.runtimes[rt.Endpoint]; ok {
			curRT.DriveError = err.Error()
		}
		s.mu.Unlock()
		return nil, err
	}
	if hookErr != nil && !summary.Mounted {
		s.mu.Lock()
		if curRT, ok := s.runtimes[rt.Endpoint]; ok {
			curRT.DriveError = hookErr.Error()
		}
		s.mu.Unlock()
		return nil, hookErr
	}

	verifiedEmail := ""
	if acc, aErr := s.auth.Status(ctx); aErr == nil && acc.Connected {
		verifiedEmail = strings.TrimSpace(acc.Email)
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	if curRT, ok := s.runtimes[rt.Endpoint]; ok {
		if summary.KernelID != "" {
			curRT.KernelID = summary.KernelID
		}
		curRT.DriveMounted = summary.Mounted
		curRT.DriveMountPath = summary.MountPath
		curRT.DriveCachePath = summary.CachePath
		curRT.DriveCacheSizeGB = summary.TotalSizeGB
		curRT.DriveCachedModels = append([]DriveModelEntry(nil), summary.CachedModels...)
		curRT.DriveAuthURL = ""
		curRT.DriveError = ""
		curRT.LastActiveAt = nowISO
		s.recordRuntimeMetaLocked(curRT)
	}
	if summary != nil && summary.Mounted {
		if verifiedEmail == "" {
			verifiedEmail = strings.TrimSpace(s.account.Email)
		}
		s.driveVerifiedEmail = verifiedEmail
		s.driveVerifiedAt = nowISO
		s.driveVerifiedCachePath = summary.CachePath
	}
	if jobID != "" {
		if j, ok := s.jobs[jobID]; ok {
			j.DriveMounted = summary.Mounted
			j.DriveAuthURL = ""
		}
	}
	s.persistStateLocked()
	s.mu.Unlock()

	if waitedForConsent && summary != nil && summary.Mounted {
		s.publishNotice(
			context.Background(),
			"task_completed",
			fmt.Sprintf("colab-drive-ready:%s:%d", rt.Endpoint, time.Now().Unix()),
			"Colab 算力台 · Google Drive 已自动挂载就绪",
			fmt.Sprintf("实例 %s 已挂载模型缓存目录 %s（%.2f GB）", rt.Accelerator, summary.CachePath, summary.TotalSizeGB),
			jobID,
			PagePath,
		)
	}

	return summary, nil
}

// ConfirmDriveAuth unblocks a runtime waiting on one-time browser Google Drive consent.
func (s *Service) ConfirmDriveAuth(endpoint string) bool {
	clean := strings.TrimSpace(endpoint)
	s.mu.Lock()
	defer s.mu.Unlock()
	if clean == "" && len(s.driveAuthWaiters) == 1 {
		for ep, ch := range s.driveAuthWaiters {
			clean = ep
			select {
			case ch <- struct{}{}:
			default:
			}
			return true
		}
	}
	if ch, ok := s.driveAuthWaiters[clean]; ok {
		select {
		case ch <- struct{}{}:
		default:
		}
		return true
	}
	return false
}

func isDrivePreauthActiveState(state string) bool {
	switch state {
	case "allocating", "mounting", "waiting_consent", "releasing":
		return true
	default:
		return false
	}
}

// DrivePreauthState returns the current or most recent Google Drive pre-authorization snapshot.
func (s *Service) DrivePreauthState() DrivePreauthStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drivePreauth == nil {
		return DrivePreauthStatus{State: "idle"}
	}
	return *s.drivePreauth
}

// StartDrivePreauth initiates a one-click Google Drive mount pre-authorization flow.
// It reuses an already-idle online runtime (never stopping it!) or allocates a near-zero-cost
// temporary CPU runtime (NONE, fallback T4/L4), runs MountDriveOnRuntime (surfacing drive_auth_url
// when one-time browser consent is needed), persists DriveVerifiedAt on success, and automatically
// releases any temporary runtime immediately upon completion, failure, or cancellation.
func (s *Service) StartDrivePreauth(ctx context.Context, req PreauthDriveRequest) (*DrivePreauthStatus, error) {
	acc, err := s.auth.Status(ctx)
	if err != nil || !acc.Connected {
		return nil, ErrUnauthorized
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrDisabled
	}
	if s.drivePreauth != nil && isDrivePreauthActiveState(s.drivePreauth.State) {
		cp := *s.drivePreauth
		s.mu.Unlock()
		return &cp, nil
	}

	preauthID := "drive-preauth-" + randomHex(6)
	preauthCtx, preauthCancel := context.WithCancel(s.parentCtx)
	st := &DrivePreauthStatus{
		ID:         preauthID,
		State:      "allocating",
		StageLabel: "正在查找可用实例或申请临时低功耗 CPU 实例…",
		StartedAt:  nowISO,
		UpdatedAt:  nowISO,
	}
	s.drivePreauth = st
	s.drivePreauthCancel = preauthCancel
	cp := *st
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runDrivePreauth(preauthCtx, preauthID, req)
	}()

	return &cp, nil
}

// WaitDrivePreauthReady waits briefly until a pre-auth run reaches waiting_consent or a terminal state,
// making Agent CLI invocations immediately return either the browser consent URL or final result.
func (s *Service) WaitDrivePreauthReady(ctx context.Context, preauthID string, maxWait time.Duration) DrivePreauthStatus {
	if maxWait <= 0 {
		return s.DrivePreauthState()
	}
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		st := s.DrivePreauthState()
		if preauthID != "" && st.ID != preauthID {
			return st
		}
		if st.State == "waiting_consent" || !isDrivePreauthActiveState(st.State) {
			return st
		}
		select {
		case <-ctx.Done():
			return st
		case <-deadline.C:
			return st
		case <-ticker.C:
		}
	}
}

// CancelDrivePreauth cancels an in-flight Google Drive pre-authorization run (still releasing
// any temporary CPU runtime it allocated, while leaving reused GPUs untouched).
func (s *Service) CancelDrivePreauth() DrivePreauthStatus {
	s.mu.Lock()
	cancel := s.drivePreauthCancel
	if s.drivePreauth != nil && isDrivePreauthActiveState(s.drivePreauth.State) {
		s.drivePreauth.StageLabel = "正在取消预授权并清理临时实例…"
		s.drivePreauth.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	var snap DrivePreauthStatus
	if s.drivePreauth != nil {
		snap = *s.drivePreauth
	} else {
		snap = DrivePreauthStatus{State: "idle"}
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return snap
}

func (s *Service) updateDrivePreauth(preauthID string, mutate func(st *DrivePreauthStatus)) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drivePreauth == nil || (preauthID != "" && s.drivePreauth.ID != preauthID) {
		return
	}
	mutate(s.drivePreauth)
	s.drivePreauth.UpdatedAt = nowISO
}

func (s *Service) registerPreauthTempRuntime(rt *RuntimeInstance) {
	if rt == nil || strings.TrimSpace(rt.Endpoint) == "" {
		return
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	cp := *rt
	cp.BoundJobTitle = "Google Drive 挂载预授权（临时实例，完成后自动释放）"
	cp.IdleReleaseMinutes = 10
	cp.AutoGuardEnabled = true
	cp.RelayProtected = false
	cp.LastActiveAt = nowISO
	s.runtimes[cp.Endpoint] = &cp
	if oldCancel, ok := s.runtimeCancels[cp.Endpoint]; ok {
		oldCancel()
	}
	guardCtx, guardCancel := context.WithCancel(s.parentCtx)
	s.runtimeCancels[cp.Endpoint] = guardCancel
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runRuntimeGuard(guardCtx, cp.Endpoint)
	}()
}

func (s *Service) pickIdleRuntimeForPreauth(explicitEndpoint string) (endpoint, accelerator string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clean := strings.TrimSpace(explicitEndpoint)
	if clean != "" {
		if rt, exists := s.runtimes[clean]; exists {
			return rt.Endpoint, rt.Accelerator, true
		}
		return "", "", false
	}
	var fallback *RuntimeInstance
	for _, rt := range s.runtimes {
		if rt == nil || strings.TrimSpace(rt.Endpoint) == "" {
			continue
		}
		if s.activeExecs[rt.Endpoint] > 0 {
			continue
		}
		if !rt.DriveMounted {
			return rt.Endpoint, rt.Accelerator, true
		}
		if fallback == nil {
			fallback = rt
		}
	}
	if fallback != nil {
		return fallback.Endpoint, fallback.Accelerator, true
	}
	return "", "", false
}

func (s *Service) runDrivePreauth(ctx context.Context, preauthID string, req PreauthDriveRequest) {
	var (
		allocatedTempEndpoint string
		targetEndpoint        string
		targetAcc             string
		reusedRuntime         bool
		autoReleased          bool
		releaseWarn           string
		finalState            = "failed"
		finalStage            string
		finalErr              string
		cachePath             string
		totalSizeGB           float64
	)

	defer func() {
		// Safety invariant: ONLY unassign a temporary runtime allocated by this pre-auth run;
		// NEVER touch or release an existing reused GPU runtime!
		if allocatedTempEndpoint != "" && !reusedRuntime {
			s.updateDrivePreauth(preauthID, func(st *DrivePreauthStatus) {
				st.State = "releasing"
				st.DriveAuthURL = ""
				st.StageLabel = fmt.Sprintf("正在自动释放临时 %s 实例 (%s)…", targetAcc, allocatedTempEndpoint)
			})
			relCtx, relCancel := context.WithTimeout(context.Background(), 20*time.Second)
			relErr := s.UnassignRuntime(relCtx, allocatedTempEndpoint)
			relCancel()
			if relErr == nil {
				autoReleased = true
			} else {
				releaseWarn = relErr.Error()
			}
		}

		nowISO := time.Now().UTC().Format(time.RFC3339)
		s.mu.Lock()
		if s.drivePreauth != nil && s.drivePreauth.ID == preauthID {
			s.drivePreauth.State = finalState
			s.drivePreauth.DriveAuthURL = ""
			s.drivePreauth.AutoReleased = autoReleased
			s.drivePreauth.CompletedAt = nowISO
			s.drivePreauth.UpdatedAt = nowISO
			if cachePath != "" {
				s.drivePreauth.DriveCachePath = cachePath
				s.drivePreauth.TotalSizeGB = totalSizeGB
			}
			if finalStage != "" {
				s.drivePreauth.StageLabel = finalStage
			}
			if finalState == "completed" {
				if reusedRuntime {
					s.drivePreauth.StageLabel = fmt.Sprintf("已完成 Drive 预授权（复用在线 %s 实例，实例保持运行）", targetAcc)
				} else if autoReleased {
					s.drivePreauth.StageLabel = fmt.Sprintf("已完成 Drive 预授权，临时 %s 实例已自动释放", targetAcc)
				} else if releaseWarn != "" {
					s.drivePreauth.StageLabel = fmt.Sprintf("已完成 Drive 预授权，但自动释放临时实例失败（%s），请手动释放", releaseWarn)
				}
			}
			s.drivePreauth.Error = finalErr
			s.drivePreauthCancel = nil
		}
		s.mu.Unlock()
	}()

	cacheDir := strings.TrimSpace(req.DriveCacheDir)
	if cacheDir == "" {
		cacheDir = s.Settings().DriveCacheDir
	}

	// Step 1: Try reusing an existing idle online runtime unless ForceNewCPU is requested.
	if !req.ForceNewCPU {
		if serverList, err := s.client.ListAssignments(ctx); err == nil {
			s.mergeServerRuntimes(serverList)
		}
		if ep, acc, found := s.pickIdleRuntimeForPreauth(req.Endpoint); found {
			targetEndpoint = ep
			targetAcc = acc
			reusedRuntime = true
		} else if strings.TrimSpace(req.Endpoint) != "" {
			finalErr = fmt.Sprintf("未找到指定的在线实例 %s", strings.TrimSpace(req.Endpoint))
			finalStage = "预授权失败"
			return
		}
	}

	// Step 2: Otherwise allocate the cheapest available temporary device (CPU NONE -> T4 -> L4).
	if targetEndpoint == "" {
		candidates := []string{"NONE", "T4", "L4"}
		var lastAssignErr error
		for i, cand := range candidates {
			if ctx.Err() != nil {
				finalState = "canceled"
				finalStage = "已取消 Google Drive 预授权"
				return
			}
			label := cand
			if cand == "NONE" {
				label = "CPU (低功耗)"
			}
			if i == 0 {
				s.updateDrivePreauth(preauthID, func(st *DrivePreauthStatus) {
					st.State = "allocating"
					st.StageLabel = fmt.Sprintf("当前无空闲实例，正在申请临时 %s 实例进行预授权…", label)
				})
			} else {
				s.updateDrivePreauth(preauthID, func(st *DrivePreauthStatus) {
					st.State = "allocating"
					st.StageLabel = fmt.Sprintf("切换申请临时 %s 实例进行预授权…", label)
				})
			}
			assignCtx, assignCancel := context.WithTimeout(ctx, 45*time.Second)
			rt, aErr := s.client.Assign(assignCtx, AssignRequest{
				Accelerator: cand,
				HighMem:     false,
			})
			assignCancel()
			if aErr == nil && rt != nil {
				allocatedTempEndpoint = rt.Endpoint
				targetEndpoint = rt.Endpoint
				targetAcc = rt.Accelerator
				s.registerPreauthTempRuntime(rt)
				break
			}
			lastAssignErr = aErr
			var apiErr *APIError
			if errors.As(aErr, &apiErr) && apiErr.Category == ErrCategoryAuth {
				finalErr = apiErr.Message
				finalStage = "Google 授权失效"
				return
			}
		}
		if targetEndpoint == "" {
			if ctx.Err() != nil {
				finalState = "canceled"
				finalStage = "已取消 Google Drive 预授权"
				return
			}
			if lastAssignErr != nil {
				finalErr = fmt.Sprintf("未能分配临时实例用于 Drive 预授权：%v", lastAssignErr)
			} else {
				finalErr = "当前暂无可用临时实例（CPU/T4/L4）完成预授权，请稍后重试"
			}
			finalStage = "申请临时实例失败"
			return
		}
	}

	s.updateDrivePreauth(preauthID, func(st *DrivePreauthStatus) {
		st.State = "mounting"
		st.Endpoint = targetEndpoint
		st.Accelerator = targetAcc
		st.ReusedRuntime = reusedRuntime
		if reusedRuntime {
			st.StageLabel = fmt.Sprintf("正在复用在线 %s 实例验证 Google Drive 挂载…", targetAcc)
		} else {
			st.StageLabel = fmt.Sprintf("临时 %s 实例已就绪，正在执行 Google Drive 挂载授权…", targetAcc)
		}
	})

	// Step 3: Mount Drive & verify persistent model cache folder.
	summary, mountErr := s.MountDriveOnRuntime(ctx, targetEndpoint, cacheDir, "")
	if mountErr != nil {
		if ctx.Err() != nil {
			finalState = "canceled"
			finalStage = "已取消 Google Drive 预授权"
			return
		}
		finalErr = mountErr.Error()
		finalStage = "Google Drive 挂载验证失败"
		return
	}
	if summary == nil || !summary.Mounted {
		finalErr = "Google Drive 挂载未返回就绪状态，请检查浏览器授权后重试"
		finalStage = "Google Drive 挂载未完成"
		return
	}

	finalState = "completed"
	cachePath = summary.CachePath
	totalSizeGB = summary.TotalSizeGB
	s.publishNotice(
		context.Background(),
		"task_completed",
		fmt.Sprintf("colab-drive-preauth-done:%s", preauthID),
		"Colab 算力台 · Google Drive 预授权完成",
		fmt.Sprintf("缓存目录 %s 验证通过（%.2f GB），后续抢卡任务将自动静默挂载。", summary.CachePath, summary.TotalSizeGB),
		"",
		PagePath,
	)
}

func (s *Service) setJobRetryState(jobID string, attempt, backoffSec int, stage, errMsg string) {
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[jobID]
	if !ok || j.State.IsTerminal() {
		return
	}
	j.State = JobStateQueued
	j.AttemptCount = attempt
	j.BackoffSec = backoffSec
	j.NextRetryAt = now.Add(time.Duration(backoffSec) * time.Second).Format(time.RFC3339)
	j.StageLabel = stage
	if errMsg != "" {
		j.LastError = errMsg
	}
	j.UpdatedAt = now.Format(time.RFC3339)
	s.persistStateLocked()
}

func (s *Service) updateJobProgress(jobID string, state JobState, pct int, stage string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[jobID]
	if !ok || j.State.IsTerminal() {
		return
	}
	j.State = state
	j.ProgressPct = pct
	j.StageLabel = stage
	j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.persistStateLocked()
}

func (s *Service) addJobLog(jobID, level, text string) {
	if strings.TrimSpace(jobID) == "" || strings.TrimSpace(text) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if j, ok := s.jobs[jobID]; ok {
		appendJobLogLocked(j, level, text)
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
}

func appendJobLogLocked(j *ComputeJob, level, text string) {
	if j == nil {
		return
	}
	j.Logs = append(j.Logs, LogLine{
		Timestamp: time.Now().Format("15:04:05"),
		Level:     level,
		Text:      text,
	})
	if len(j.Logs) > maxJobLogLines {
		j.Logs = j.Logs[len(j.Logs)-maxJobLogLines:]
	}
}

func (s *Service) finalizeJob(ctx context.Context, jobID string, finalState JobState, errMsg, endpoint string, autoStop bool) {
	stoppedNote := "实例保持运行（请记得用完及时释放）"
	var stopLogLevel, stopLogMsg string
	if autoStop && endpoint != "" {
		s.mu.Lock()
		gpuForLog := ""
		if j, ok := s.jobs[jobID]; ok {
			gpuForLog = j.AssignedGPU
		}
		s.mu.Unlock()

		unCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if uErr := s.UnassignRuntime(unCtx, endpoint); uErr == nil {
			stoppedNote = "已自动释放 GPU 实例停止计费"
			stopLogLevel = "ok"
			stopLogMsg = fmt.Sprintf("自动止损守护：已成功释放 %s (%s)", gpuForLog, endpoint)
		} else {
			stoppedNote = fmt.Sprintf("自动释放实例 %s 失败（%v），请手动释放", endpoint, uErr)
			stopLogLevel = "warn"
			stopLogMsg = stoppedNote
		}
		cancel()
	}

	now := time.Now().UTC()
	var (
		title     string
		gpu       string
		artifacts []SyncedArtifact
		estCU     float64
	)

	s.mu.Lock()
	j, ok := s.jobs[jobID]
	if !ok {
		s.mu.Unlock()
		return
	}
	if !j.State.IsTerminal() {
		if stopLogMsg != "" {
			appendJobLogLocked(j, stopLogLevel, stopLogMsg)
		}
		j.State = finalState
		j.LastError = errMsg
		j.NextRetryAt = ""
		j.CompletedAt = now.Format(time.RFC3339)
		j.UpdatedAt = j.CompletedAt
		if finalState == JobStateCompleted {
			j.ProgressPct = 100
			j.StageLabel = "已完成"
		} else if finalState == JobStateCircuitBroken {
			j.StageLabel = "防风控熔断停止"
		} else {
			j.StageLabel = "执行失败"
		}
		if j.StartedAt != "" {
			if st, err := time.Parse(time.RFC3339, j.StartedAt); err == nil {
				if spec, ok := LookupAccelerator(j.AssignedGPU); ok {
					j.EstimatedCU = time.Since(st).Hours() * spec.ApproxCUPerHour
				}
			}
		}
		if errMsg != "" {
			appendJobLogLocked(j, "error", errMsg)
		} else {
			appendJobLogLocked(j, "ok", "任务全部执行完成")
		}
		s.persistStateLocked()
	}
	title = j.Title
	gpu = j.AssignedGPU
	artifacts = append([]SyncedArtifact(nil), j.SyncedArtifacts...)
	estCU = j.EstimatedCU
	s.mu.Unlock()

	var b strings.Builder
	switch finalState {
	case JobStateCompleted:
		fmt.Fprintf(&b, "[Colab 算力台] 任务「%s」已完成（GPU: %s，估算消耗 %.2f CU）。\n- 实例状态：%s", title, gpu, estCU, stoppedNote)
		if len(artifacts) > 0 {
			b.WriteString("\n- 已回传工作区产物：")
			for _, a := range artifacts {
				fmt.Fprintf(&b, "\n  - `%s` (%d bytes)", a.WorkspacePath, a.SizeBytes)
			}
		}
	case JobStateCircuitBroken:
		fmt.Fprintf(&b, "[Colab 算力台 · 熔断告警] 任务「%s」已停止抢卡：%s", title, errMsg)
	default:
		fmt.Fprintf(&b, "[Colab 算力台] 任务「%s」执行失败：%s\n- 实例状态：%s", title, errMsg, stoppedNote)
	}
	s.notifySession(ctx, jobID, b.String())
}

func (s *Service) notifySession(ctx context.Context, jobID, message string) {
	if strings.TrimSpace(jobID) == "" || strings.TrimSpace(message) == "" {
		return
	}
	s.mu.Lock()
	notifier := s.notifier
	var sessionKey string
	notify := false
	if j, ok := s.jobs[jobID]; ok {
		notify = j.NotifySession
		sessionKey = j.SessionKey
	}
	s.mu.Unlock()

	if !notify || notifier == nil || strings.TrimSpace(sessionKey) == "" {
		return
	}
	sendCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = notifier.Send(sendCtx, sessionKey, message)
}

func (s *Service) publishNotice(ctx context.Context, kind, key, title, message, jobID, targetPath string) {
	s.mu.Lock()
	pub := s.eventPublisher
	agentID := "colab-compute"
	sessionID := "colab-compute"
	if strings.TrimSpace(jobID) != "" {
		if j, ok := s.jobs[jobID]; ok {
			agentID = firstNonEmpty(j.DispatchedAgentID, j.AgentID, agentID)
			sessionID = firstNonEmpty(j.DispatchedSessionID, j.SessionID, sessionID)
		}
	}
	s.mu.Unlock()
	if pub == nil || strings.TrimSpace(key) == "" || strings.TrimSpace(title) == "" {
		return
	}
	if strings.TrimSpace(targetPath) == "" {
		targetPath = PagePath
	}
	pubCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = pub.Publish(pubCtx, "notification.created", map[string]any{
		"key":         key,
		"kind":        kind,
		"title":       title,
		"message":     message,
		"agent_id":    agentID,
		"session_id":  sessionID,
		"target_path": targetPath,
		"created_at":  time.Now().UTC().Format(time.RFC3339Nano),
		"source":      "colab-compute",
	})
}

// UnassignRuntime immediately terminates a Colab GPU runtime and cancels its keep-alive guard.
func (s *Service) UnassignRuntime(ctx context.Context, endpoint string) error {
	clean := strings.TrimSpace(endpoint)
	if clean == "" {
		return fmt.Errorf("%w: endpoint is required", ErrInvalid)
	}
	err := s.client.Unassign(ctx, clean)
	s.mu.Lock()
	if cancel, ok := s.runtimeCancels[clean]; ok {
		cancel()
		delete(s.runtimeCancels, clean)
	}
	delete(s.runtimes, clean)
	if _, hasMeta := s.runtimeMeta[clean]; hasMeta {
		delete(s.runtimeMeta, clean)
		s.persistStateLocked()
	}
	s.mu.Unlock()
	return err
}

// StopRuntimeFromAgent handles the Agent/Bot `stop` capability with multi-Bot relay protection:
// any runtime marked RelayProtected is preserved (unless force=true) so one Bot finishing its
// turn cannot accidentally kill a scarce GPU reserved for the next Bot in the relay.
func (s *Service) StopRuntimeFromAgent(ctx context.Context, endpoint string, all, force bool) (map[string]any, error) {
	clean := strings.TrimSpace(endpoint)
	if clean == "" || all {
		if serverList, err := s.client.ListAssignments(ctx); err == nil {
			s.mergeServerRuntimes(serverList)
		}
		s.mu.Lock()
		type candidate struct {
			ep        string
			protected bool
			jobID     string
		}
		items := make([]candidate, 0, len(s.runtimes))
		for ep, rt := range s.runtimes {
			items = append(items, candidate{ep: ep, protected: rt.RelayProtected, jobID: rt.BoundJobID})
		}
		s.mu.Unlock()

		released := 0
		var skipped []string
		var errs []string
		for _, item := range items {
			if item.protected && !force {
				skipped = append(skipped, item.ep)
				if item.jobID != "" {
					s.addJobLog(item.jobID, "warn", fmt.Sprintf("已拦截 Agent 自动释放请求（%s）：当前开启了「多 Bot 接力防误关保护」，实例继续保活等待交接或手动释放", item.ep))
				}
				continue
			}
			if err := s.UnassignRuntime(ctx, item.ep); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", item.ep, err))
			} else {
				released++
			}
		}
		res := map[string]any{
			"ok":       len(errs) == 0,
			"released": released,
			"errors":   errs,
		}
		if len(skipped) > 0 {
			res["kept_alive"] = true
			res["relay_protected"] = true
			res["skipped_protected"] = skipped
			res["message"] = fmt.Sprintf("已保护 %d 台处于「多 Bot 接力防误关保护」中的 GPU（%s），未释放；请由用户在算力台手动释放或交接给下一棒。", len(skipped), strings.Join(skipped, ", "))
		}
		return res, nil
	}

	if !force {
		s.mu.Lock()
		rt, ok := s.runtimes[clean]
		protected := ok && rt.RelayProtected
		boundJobID := ""
		if ok {
			boundJobID = rt.BoundJobID
		}
		s.mu.Unlock()
		if protected {
			if boundJobID != "" {
				s.addJobLog(boundJobID, "warn", fmt.Sprintf("已拦截 Agent 自动释放请求（%s）：当前开启了「多 Bot 接力防误关保护」，实例继续保活等待交接或手动释放", clean))
			}
			return map[string]any{
				"ok":              true,
				"endpoint":        clean,
				"released":        false,
				"kept_alive":      true,
				"relay_protected": true,
				"message":         fmt.Sprintf("实例 %s 当前处于「多 Bot 接力防误关保护」中，已跳过释放并继续保活；请直接交付任务产物，由用户交接给下一个 Bot 或在算力台手动释放。", clean),
			}, nil
		}
	}

	if err := s.UnassignRuntime(ctx, clean); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "endpoint": clean, "released": true}, nil
}

// UnassignAllRuntimes terminates every active Colab runtime to stop CU billing immediately.
func (s *Service) UnassignAllRuntimes(ctx context.Context) (int, []string) {
	// Sync from server first so orphaned VMs are included too.
	if serverList, err := s.client.ListAssignments(ctx); err == nil {
		s.mergeServerRuntimes(serverList)
	}
	s.mu.Lock()
	endpoints := make([]string, 0, len(s.runtimes))
	for ep := range s.runtimes {
		endpoints = append(endpoints, ep)
	}
	s.mu.Unlock()

	released := 0
	var errs []string
	for _, ep := range endpoints {
		if err := s.UnassignRuntime(ctx, ep); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", ep, err))
		} else {
			released++
		}
	}
	return released, errs
}

func proxyTokenFresh(rt *RuntimeInstance) bool {
	if rt == nil || strings.TrimSpace(rt.ProxyURL) == "" || strings.TrimSpace(rt.proxyToken) == "" {
		return false
	}
	if strings.TrimSpace(rt.TokenExpiresAt) == "" {
		return true
	}
	exp, err := time.Parse(time.RFC3339, rt.TokenExpiresAt)
	if err != nil {
		return true
	}
	return time.Until(exp) > 5*time.Minute
}

func (s *Service) resolveRuntimeWithProxy(ctx context.Context, endpoint string) (*RuntimeInstance, error) {
	clean := strings.TrimSpace(endpoint)
	s.mu.Lock()
	if clean == "" && len(s.runtimes) == 1 {
		for _, rt := range s.runtimes {
			if proxyTokenFresh(rt) {
				cp := *rt
				s.mu.Unlock()
				return &cp, nil
			}
		}
	}
	if rt, ok := s.runtimes[clean]; ok && proxyTokenFresh(rt) {
		cp := *rt
		s.mu.Unlock()
		return &cp, nil
	}
	s.mu.Unlock()

	// Refresh live assignments from Colab in case runtime exists server-side or proxy token expired.
	list, err := s.client.ListAssignments(ctx)
	if err != nil {
		return nil, err
	}
	s.mergeServerRuntimes(list)

	s.mu.Lock()
	defer s.mu.Unlock()
	if clean == "" && len(s.runtimes) == 1 {
		for _, rt := range s.runtimes {
			cp := *rt
			return &cp, nil
		}
	}
	if rt, ok := s.runtimes[clean]; ok && rt.ProxyURL != "" && rt.proxyToken != "" {
		cp := *rt
		return &cp, nil
	}
	return nil, fmt.Errorf("%w: active colab runtime %q not found", ErrNotFound, endpoint)
}

// ResetKernel interrupts, restarts, or replaces a wedged Jupyter kernel on an active Colab runtime.
func (s *Service) ResetKernel(ctx context.Context, endpoint, mode string) (map[string]any, error) {
	rt, err := s.resolveRuntimeWithProxy(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		m = "restart"
	}
	if m != "interrupt" && m != "restart" && m != "fresh" {
		return nil, fmt.Errorf("%w: unsupported reset mode %q (expected interrupt|restart|fresh)", ErrInvalid, mode)
	}

	kernels, _ := s.jupyter.ListKernels(ctx, rt.ProxyURL, rt.proxyToken)
	targetKID := strings.TrimSpace(rt.KernelID)
	if targetKID == "" && len(kernels) > 0 {
		targetKID = kernels[0].ID
	}

	var newKID string
	switch m {
	case "interrupt":
		if targetKID != "" {
			if err := s.jupyter.InterruptKernel(ctx, rt.ProxyURL, rt.proxyToken, targetKID); err != nil {
				return nil, err
			}
			newKID = targetKID
		}
		for _, k := range kernels {
			if k.ID != "" && k.ID != targetKID && k.isBusy() {
				_ = s.jupyter.InterruptKernel(ctx, rt.ProxyURL, rt.proxyToken, k.ID)
			}
		}
	case "restart":
		if targetKID != "" {
			if err := s.jupyter.RestartKernel(ctx, rt.ProxyURL, rt.proxyToken, targetKID); err == nil {
				newKID = targetKID
			}
		}
		if newKID == "" {
			kid, sErr := s.jupyter.StartKernel(ctx, rt.ProxyURL, rt.proxyToken)
			if sErr != nil {
				return nil, sErr
			}
			newKID = kid
		}
	case "fresh":
		for _, k := range kernels {
			if k.ID != "" {
				_ = s.jupyter.DeleteKernel(ctx, rt.ProxyURL, rt.proxyToken, k.ID)
			}
		}
		if targetKID != "" {
			_ = s.jupyter.DeleteKernel(ctx, rt.ProxyURL, rt.proxyToken, targetKID)
		}
		kid, sErr := s.jupyter.StartKernel(ctx, rt.ProxyURL, rt.proxyToken)
		if sErr != nil {
			return nil, sErr
		}
		newKID = kid
	}

	s.updateRuntimeTelemetry(rt.Endpoint, newKID, nil)
	return map[string]any{
		"ok":        true,
		"endpoint":  rt.Endpoint,
		"mode":      m,
		"kernel_id": newKID,
	}, nil
}

// ExecOnRuntime executes code on an active Colab runtime and touches its activity timestamp.
func (s *Service) ExecOnRuntime(
	ctx context.Context,
	endpoint string,
	code string,
	timeoutSec int,
	onOutput func(ExecOutput),
) (*ExecResponse, error) {
	return s.ExecOnRuntimeWithOptions(ctx, endpoint, code, timeoutSec, false, onOutput)
}

// ExecOnRuntimeWithOptions executes code on an active Colab runtime with optional fresh-kernel creation.
func (s *Service) ExecOnRuntimeWithOptions(
	ctx context.Context,
	endpoint string,
	code string,
	timeoutSec int,
	freshKernel bool,
	onOutput func(ExecOutput),
) (*ExecResponse, error) {
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("%w: code is required", ErrInvalid)
	}
	rt, err := s.resolveRuntimeWithProxy(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	execCtx := ctx
	var cancel context.CancelFunc
	if timeoutSec > 0 {
		execCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
		defer cancel()
	}

	s.beginExec(rt.Endpoint)
	defer s.endExec(rt.Endpoint)

	res, err := s.jupyter.ExecuteCodeWithOptions(execCtx, rt.ProxyURL, rt.proxyToken, rt.KernelID, code, ExecuteOptions{
		AllowStdin:        false,
		FreshKernel:       freshKernel,
		InterruptOnCancel: true,
		OnOutput:          onOutput,
	})
	if res != nil {
		res.Endpoint = rt.Endpoint
		s.updateRuntimeTelemetry(rt.Endpoint, res.KernelID, nil)
	}
	return res, err
}

// UploadWorkspaceFile reads a confined file from an Astrorder workspace and uploads it to a Colab runtime.
func (s *Service) UploadWorkspaceFile(ctx context.Context, endpoint, workspace, connectionID, sessionID, localPath, remotePath string) (map[string]any, error) {
	rt, err := s.resolveRuntimeWithProxy(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	data, resolvedPath, err := s.readWorkspaceFile(ctx, workspace, connectionID, sessionID, localPath)
	if err != nil {
		return nil, err
	}
	targetRemote := strings.TrimSpace(remotePath)
	if targetRemote == "" {
		targetRemote = "/content/" + path.Base(strings.ReplaceAll(resolvedPath, "\\", "/"))
	}
	if err := s.jupyter.UploadFile(ctx, rt.ProxyURL, rt.proxyToken, targetRemote, data); err != nil {
		return nil, err
	}
	s.updateRuntimeTelemetry(rt.Endpoint, rt.KernelID, nil)
	return map[string]any{
		"ok":          true,
		"endpoint":    rt.Endpoint,
		"local_path":  resolvedPath,
		"remote_path": targetRemote,
		"size_bytes":  len(data),
	}, nil
}

// PullArtifactToWorkspace downloads a file from a Colab runtime and writes it atomically into the workspace.
func (s *Service) PullArtifactToWorkspace(
	ctx context.Context,
	endpoint, remotePath, workspace, connectionID, sessionID, outputDir string,
) (*SyncedArtifact, error) {
	rt, err := s.resolveRuntimeWithProxy(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	data, err := s.jupyter.DownloadFile(ctx, rt.ProxyURL, rt.proxyToken, remotePath)
	if err != nil {
		return nil, err
	}
	baseName := path.Base(strings.TrimSpace(remotePath))
	if baseName == "" || baseName == "." || baseName == "/" {
		baseName = "colab_output.bin"
	}
	relDest := baseName
	if cleanOut := strings.Trim(strings.TrimSpace(outputDir), "/\\"); cleanOut != "" {
		relDest = cleanOut + "/" + baseName
	}

	writtenPath, err := s.writeWorkspaceFile(ctx, workspace, connectionID, sessionID, relDest, data)
	if err != nil {
		return nil, err
	}
	s.updateRuntimeTelemetry(rt.Endpoint, rt.KernelID, nil)
	mt := mime.TypeByExtension(strings.ToLower(path.Ext(baseName)))
	if mt == "" {
		mt = "application/octet-stream"
	}
	return &SyncedArtifact{
		RemotePath:    remotePath,
		WorkspacePath: writtenPath,
		SizeBytes:     int64(len(data)),
		MediaType:     mt,
		SyncedAt:      time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (s *Service) readWorkspaceFile(ctx context.Context, workspace, connectionID, sessionID, rawPath string) ([]byte, string, error) {
	cleanRel := strings.TrimSpace(rawPath)
	if cleanRel == "" {
		return nil, "", fmt.Errorf("%w: local_path is required", ErrInvalid)
	}
	if s.options.Resolver != nil && strings.TrimSpace(workspace) != "" {
		resolved, err := s.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
			Workspace:    targetfs.CleanPath(workspace),
			ConnectionID: strings.TrimSpace(connectionID),
			SessionID:    strings.TrimSpace(sessionID),
		})
		if err == nil {
			root := resolved.Workspace
			if root == "" {
				root = workspace
			}
			posix := isPosixTarget(resolved.Kind, root)
			full, err := confineTargetPath(root, cleanRel, posix)
			if err != nil {
				return nil, "", err
			}
			readRes, err := resolved.FileSystem.Read(ctx, full)
			if err != nil {
				return nil, "", err
			}
			defer readRes.Reader.Close()
			data, err := io.ReadAll(io.LimitReader(readRes.Reader, maxArtifactBytes))
			return data, full, err
		}
	}
	if strings.TrimSpace(workspace) == "" {
		return nil, "", fmt.Errorf("%w: workspace is required to read local files", ErrInvalid)
	}
	full, err := confineRelativePath(workspace, cleanRel)
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(full)
	return data, full, err
}

func (s *Service) writeWorkspaceFile(ctx context.Context, workspace, connectionID, sessionID, relPath string, data []byte) (string, error) {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return "", fmt.Errorf("%w: workspace is required to save synced artifacts", ErrInvalid)
	}
	if s.options.Resolver != nil {
		resolved, err := s.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
			Workspace:    targetfs.CleanPath(ws),
			ConnectionID: strings.TrimSpace(connectionID),
			SessionID:    strings.TrimSpace(sessionID),
		})
		if err == nil {
			root := resolved.Workspace
			if root == "" {
				root = ws
			}
			posix := isPosixTarget(resolved.Kind, root)
			full, err := confineTargetPath(root, relPath, posix)
			if err != nil {
				return "", err
			}
			parent := path.Dir(strings.ReplaceAll(full, "\\", "/"))
			cleanRootNorm := strings.ReplaceAll(root, "\\", "/")
			if parent != "" && parent != "." && parent != cleanRootNorm {
				_ = ensureRemoteParentDirs(ctx, resolved.FileSystem, root, full, posix)
			}
			info, err := resolved.FileSystem.WriteAtomic(ctx, full, bytes.NewReader(data), 0o644)
			if err != nil {
				return "", err
			}
			if info.Path != "" {
				return info.Path, nil
			}
			return full, nil
		}
	}

	full, err := confineRelativePath(ws, relPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return "", err
	}
	return full, nil
}

func isPosixTarget(kind, root string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "ssh" || k == "wsl" {
		return true
	}
	if k == "local" {
		// On Windows, a local path has a drive letter (C:\...) or UNC (\\...);
		// on Linux/macOS, local paths start with '/'.
		r := strings.TrimSpace(root)
		return strings.HasPrefix(r, "/") && !strings.HasPrefix(r, "//")
	}
	r := strings.TrimSpace(root)
	return strings.HasPrefix(r, "/") && !strings.HasPrefix(r, "//")
}

func ensureRemoteParentDirs(ctx context.Context, fs targetfs.FileSystem, root, fullPath string, posix bool) error {
	if posix {
		cleanRoot := path.Clean(strings.ReplaceAll(strings.TrimSpace(root), "\\", "/"))
		cleanFull := path.Clean(strings.ReplaceAll(strings.TrimSpace(fullPath), "\\", "/"))
		parent := path.Dir(cleanFull)
		if parent == cleanRoot || parent == "." || parent == "" {
			return nil
		}
		rel := strings.TrimPrefix(parent, cleanRoot)
		rel = strings.TrimLeft(rel, "/")
		if rel == "" {
			return nil
		}
		cur := cleanRoot
		for _, seg := range strings.Split(rel, "/") {
			if seg == "" || seg == "." || seg == ".." {
				continue
			}
			_, _ = fs.Mkdir(ctx, targetfs.MkdirRequest{Parent: cur, Name: seg})
			cur = path.Join(cur, seg)
		}
		return nil
	}

	rel, err := filepath.Rel(root, fullPath)
	if err != nil {
		return nil
	}
	dir := filepath.Dir(rel)
	if dir == "." || dir == "" {
		return nil
	}
	cur := root
	for _, seg := range strings.Split(filepath.ToSlash(dir), "/") {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		_, _ = fs.Mkdir(ctx, targetfs.MkdirRequest{Parent: cur, Name: seg})
		cur = filepath.Join(cur, seg)
	}
	return nil
}

func confineRelativePath(root, raw string) (string, error) {
	return confineTargetPath(root, raw, isPosixTarget("", root))
}

func confineTargetPath(root, raw string, posix bool) (string, error) {
	if posix {
		cleanRoot := path.Clean(strings.ReplaceAll(strings.TrimSpace(root), "\\", "/"))
		if cleanRoot == "" || cleanRoot == "." || !strings.HasPrefix(cleanRoot, "/") {
			return "", fmt.Errorf("%w: invalid workspace root", ErrInvalid)
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.ContainsRune(trimmed, 0) {
			return "", fmt.Errorf("%w: invalid path", ErrInvalid)
		}
		norm := strings.ReplaceAll(trimmed, "\\", "/")
		var candidate string
		if strings.HasPrefix(norm, "/") {
			candidate = path.Clean(norm)
		} else {
			candidate = path.Clean(path.Join(cleanRoot, norm))
		}
		if cleanRoot == "/" {
			if !strings.HasPrefix(candidate, "/") {
				return "", fmt.Errorf("%w: path %q escapes workspace root", ErrInvalid, raw)
			}
			return candidate, nil
		}
		if candidate != cleanRoot && !strings.HasPrefix(candidate, cleanRoot+"/") {
			return "", fmt.Errorf("%w: path %q escapes workspace root", ErrInvalid, raw)
		}
		return candidate, nil
	}

	cleanRoot := filepath.Clean(strings.TrimSpace(root))
	if cleanRoot == "" || cleanRoot == "." {
		return "", fmt.Errorf("%w: invalid workspace root", ErrInvalid)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return "", fmt.Errorf("%w: invalid path", ErrInvalid)
	}
	var candidate string
	if filepath.IsAbs(trimmed) {
		candidate = filepath.Clean(trimmed)
	} else {
		candidate = filepath.Clean(filepath.Join(cleanRoot, trimmed))
	}
	rel, err := filepath.Rel(cleanRoot, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: path %q escapes workspace root", ErrInvalid, raw)
	}
	return candidate, nil
}

func normalizeSessionTarget(agentID, sessionID, sessionKey string) (string, string) {
	a := strings.TrimSpace(agentID)
	s := strings.TrimSpace(sessionID)
	k := strings.TrimSpace(sessionKey)
	if k != "" && (a == "" || s == "") {
		if parts := strings.SplitN(k, "::", 2); len(parts) == 2 {
			if a == "" {
				a = strings.TrimSpace(parts[0])
			}
			if s == "" {
				s = strings.TrimSpace(parts[1])
			}
		}
	}
	return a, s
}

func cleanStringList(items []string) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// buildGPUHandoffBrief composes the complete operational brief delivered to either a specialist Bot
// or an existing Agent session once a Colab GPU runtime is allocated and Drive-mounted.
func buildGPUHandoffBrief(job *ComputeJob, rt *RuntimeInstance, telemetryLine, driveLine string) string {
	var b strings.Builder
	if job.ReusedEndpoint != "" {
		b.WriteString(fmt.Sprintf("[Colab 算力台 · GPU 接力复用] 已将在线 **%s (%s)** GPU 实例交接给你（endpoint: `%s`，第 %d 棒）。\n\n", rt.Accelerator, rt.MachineShape, rt.Endpoint, max(1, rt.RelayCount)))
	} else {
		b.WriteString(fmt.Sprintf("[Colab 算力台] 已抢到并就绪 **%s (%s)** GPU 实例（endpoint: `%s`）。\n\n", rt.Accelerator, rt.MachineShape, rt.Endpoint))
	}
	b.WriteString("### 算力环境信息\n")
	b.WriteString(fmt.Sprintf("- 任务标题：%s\n", job.Title))
	if telemetryLine != "" {
		b.WriteString(fmt.Sprintf("- 实测 GPU：%s\n", telemetryLine))
	}
	b.WriteString(fmt.Sprintf("- Google Drive 模型缓存：%s\n", driveLine))
	if job.IdleReleaseMinutes > 0 {
		b.WriteString(fmt.Sprintf("- 防忘关保护：空载 %d 分钟自动释放止损\n", job.IdleReleaseMinutes))
	} else {
		b.WriteString("- 实例保活策略：后台自动保活中（已关闭空载自动释放）\n")
	}
	keepAlive := rt.RelayProtected || job.RelayProtected || !job.AutoStopOnComplete
	if keepAlive {
		b.WriteString("- **多 Bot 接力复用保护**：已开启防误关保护（任务完成后保留本 GPU 供用户交接给下一个 Bot）\n")
	}
	if prompt := strings.TrimSpace(job.Prompt); prompt != "" {
		b.WriteString("\n### 任务需求说明\n")
		b.WriteString(prompt)
		b.WriteString("\n")
	}
	b.WriteString("\n### 远端执行与止损指引\n")
	b.WriteString(fmt.Sprintf("1. 远端执行 Python / `!shell`：`aoa ext call colab-compute exec --param endpoint=%s --param code=\"...\"`（下载大模型或长耗时推理请用 `nohup ... > /tmp/run.log 2>&1 &` 后台执行并轮询日志，避免单次同步阻塞）\n", rt.Endpoint))
	b.WriteString(fmt.Sprintf("2. 如远端 Kernel 卡死或显存未释放可一键重置：`aoa ext call colab-compute restart_kernel --param endpoint=%s --param mode=restart`\n", rt.Endpoint))
	b.WriteString(fmt.Sprintf("3. 将生成产物拉回当前工作区：`aoa ext call colab-compute download --param endpoint=%s --param remote_path=/content/... --param output_dir=%s`\n", rt.Endpoint, firstNonEmpty(job.OutputDir, "output")))
	if keepAlive {
		b.WriteString(fmt.Sprintf("4. **【请勿释放 GPU】本卡处于多 Bot 接力复用模式**：完成任务并回传产物后，**不要调用 `aoa ext call colab-compute stop --param endpoint=%s`**（系统已开启防误关保护），直接汇报完成结果即可，由用户在算力台交接给下一个 Bot 或统一手动释放。\n", rt.Endpoint))
	} else {
		b.WriteString(fmt.Sprintf("4. **任务完成并确认产物已回传后，请立即释放 GPU 停止计费**：`aoa ext call colab-compute stop --param endpoint=%s`\n", rt.Endpoint))
	}
	return b.String()
}
