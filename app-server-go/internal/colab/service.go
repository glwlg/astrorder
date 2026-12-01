package colab

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"astrorder.dev/app-server/internal/targetfs"
)

type persistedState struct {
	Version  int          `json:"version"`
	Settings Settings     `json:"settings"`
	Jobs     []ComputeJob `json:"jobs,omitempty"`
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

	mu                 sync.Mutex
	notifier           SessionNotifier
	botDispatcher      BotDispatcher
	settings           Settings
	account            AccountStatus
	quota              *QuotaInfo
	runtimes           map[string]*RuntimeInstance
	runtimeCancels     map[string]context.CancelFunc
	jobs               map[string]*ComputeJob
	jobOrder           []string
	jobCancels         map[string]context.CancelFunc
	jobFallbackSignals map[string]chan struct{}
	driveAuthWaiters   map[string]chan struct{}
	cachedHTTPClient   *http.Client
	cachedWSClient     *http.Client
	cachedProxyURL     string
	closed             bool
	wg                 sync.WaitGroup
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
		settings:           DefaultSettings(),
		runtimes:           map[string]*RuntimeInstance{},
		runtimeCancels:     map[string]context.CancelFunc{},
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
	s.resumePersistedQueuedJobs()
	s.reattachPersistedRunningRuntimes()
	return s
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
	// so scarce GPUs acquired for Bot/Agent workflows are never prematurely reclaimed.
	if ps.Version < 2 && ps.Settings.IdleReleaseMinutes == 15 {
		ps.Settings.IdleReleaseMinutes = 0
		changed = true
	}
	s.settings = ps.Settings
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
	ps := persistedState{
		Version:  2,
		Settings: s.settings,
		Jobs:     jobs,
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

// OnEnabledChanged cancels background acquisition/keepalive loops when the plugin is disabled.
func (s *Service) OnEnabledChanged(_ context.Context, enabled bool) {
	if !enabled {
		s.cancelAllBackground("plugin_disabled")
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
	s.mu.Unlock()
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
	s.mu.Lock()
	s.account = acc
	s.mu.Unlock()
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
			if existing.BoundJobID == "" && boundJob != nil {
				existing.BoundJobID = boundJob.ID
				existing.BoundJobTitle = boundJob.Title
				existing.BoundBotName = boundJob.TargetBotName
				existing.BoundSessionID = firstNonEmpty(boundJob.DispatchedSessionID, boundJob.SessionID)
				existing.BoundAgentID = firstNonEmpty(boundJob.DispatchedAgentID, boundJob.AgentID)
				existing.IdleReleaseMinutes = boundJob.IdleReleaseMinutes
				existing.AutoGuardEnabled = boundJob.IdleReleaseMinutes > 0
			}
		} else {
			cp := rt
			cp.LastActiveAt = nowStr
			if boundJob != nil {
				cp.BoundJobID = boundJob.ID
				cp.BoundJobTitle = boundJob.Title
				cp.BoundBotName = boundJob.TargetBotName
				cp.BoundSessionID = firstNonEmpty(boundJob.DispatchedSessionID, boundJob.SessionID)
				cp.BoundAgentID = firstNonEmpty(boundJob.DispatchedAgentID, boundJob.AgentID)
				cp.IdleReleaseMinutes = boundJob.IdleReleaseMinutes
				cp.AutoGuardEnabled = boundJob.IdleReleaseMinutes > 0
			} else {
				cp.IdleReleaseMinutes = s.settings.IdleReleaseMinutes
				cp.AutoGuardEnabled = s.settings.IdleReleaseMinutes > 0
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
	for ep := range s.runtimes {
		if _, ok := seen[ep]; !ok {
			if cancel, has := s.runtimeCancels[ep]; has {
				cancel()
				delete(s.runtimeCancels, ep)
			}
			delete(s.runtimes, ep)
		}
	}
	snapshot := s.snapshotRuntimesLocked()
	s.mu.Unlock()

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
	s.mu.Unlock()

	catalog := CatalogAccelerators()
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
	var deadline time.Time
	if job.MaxWaitMinutes > 0 {
		baseTime := time.Now()
		if job.CreatedAt != "" {
			if parsed, parseErr := time.Parse(time.RFC3339, job.CreatedAt); parseErr == nil {
				baseTime = parsed
			}
		}
		deadline = baseTime.Add(time.Duration(job.MaxWaitMinutes) * time.Minute)
	}
	cfg := s.Settings()

	// Phase 1: Gentle anti-abuse GPU acquisition loop.
	rt, assigned := s.acquireWithBackoff(ctx, jobID, deadline, cfg, fallbackCh, job.AttemptCount)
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
	deadline time.Time,
	cfg Settings,
	fallbackCh <-chan struct{},
	initialAttempt int,
) (*RuntimeInstance, bool) {
	baseSec := cfg.BaseBackoffSec
	if baseSec <= 0 {
		baseSec = defaultBaseBackoff
	}
	maxSec := cfg.MaxBackoffSec
	if maxSec < baseSec {
		maxSec = defaultMaxBackoff
	}

	attempt := max(initialAttempt, 0)
	floorIdx := 0
	quotaCooldownUntil := map[string]int{} // gpu -> round number until which to pause re-probing after HTTP 400
	everSawRetryable := map[string]bool{}  // gpu -> true if it ever returned capacity/transient (proves usable)

	for {
		if ctx.Err() != nil {
			return nil, false
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			s.finalizeJob(ctx, jobID, JobStateFailed, "达到最长排队等待时间，已自动停止重试", "", false)
			return nil, false
		}

		job, err := s.GetJob(jobID)
		if err != nil || job.State.IsTerminal() {
			return nil, false
		}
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
	if j, ok := s.jobs[jobID]; ok {
		jobTitle = j.Title
		botName = j.TargetBotName
		sessID = j.SessionID
		agentID = j.AgentID
		idleMin = j.IdleReleaseMinutes
	}
	cp := *rt
	cp.BoundJobID = jobID
	cp.BoundJobTitle = jobTitle
	cp.BoundBotName = botName
	cp.BoundSessionID = sessID
	cp.BoundAgentID = agentID
	cp.IdleReleaseMinutes = idleMin
	cp.AutoGuardEnabled = idleMin > 0
	cp.LastActiveAt = time.Now().UTC().Format(time.RFC3339)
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

// runRuntimeGuard maintains gentle keep-alive pings and enforces the idle auto-release guard
// so users never accidentally burn through their 2,000 CU balance overnight.
func (s *Service) runRuntimeGuard(ctx context.Context, endpoint string) {
	keepAliveInterval := s.options.KeepAliveInterval
	if keepAliveInterval <= 0 {
		keepAliveInterval = 2 * time.Minute
	}
	ticker := time.NewTicker(keepAliveInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			rt, ok := s.runtimes[endpoint]
			if !ok {
				s.mu.Unlock()
				return
			}
			idleMin := rt.IdleReleaseMinutes
			lastActiveStr := rt.LastActiveAt
			boundJobID := rt.BoundJobID
			boundJobBusy := false
			if boundJobID != "" {
				if j, exists := s.jobs[boundJobID]; exists && (j.State == JobStateRunning || j.State == JobStateSyncing) && strings.TrimSpace(j.Script) != "" {
					boundJobBusy = true
				}
			}
			s.mu.Unlock()

			// Check idle auto-release threshold when no managed script is actively running.
			if idleMin > 0 && !boundJobBusy && lastActiveStr != "" {
				if lastActive, err := time.Parse(time.RFC3339, lastActiveStr); err == nil {
					if time.Since(lastActive) >= time.Duration(idleMin)*time.Minute {
						s.addJobLog(boundJobID, "warn", fmt.Sprintf("触发防忘关守护：实例 %s 连续空载超过 %d 分钟，正在自动释放止损…", endpoint, idleMin))
						_ = s.UnassignRuntime(context.Background(), endpoint)
						s.notifySession(context.Background(), boundJobID, fmt.Sprintf(
							"[Colab 算力台 · 防忘关止损] 实例 `%s` 已连续空载超过 %d 分钟，已自动释放（unassign）停止消耗 Compute Units。",
							endpoint, idleMin,
						))
						return
					}
				}
			}

			// Send lightweight Tunnel Frontend keep-alive ping.
			pingCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := s.client.KeepAlive(pingCtx, endpoint)
			cancel()
			if err == nil {
				s.mu.Lock()
				if cur, exists := s.runtimes[endpoint]; exists {
					cur.LastKeepAliveAt = time.Now().UTC().Format(time.RFC3339)
				}
				s.mu.Unlock()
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

	var hookErr error
	onColabReq := func(reqCtx context.Context, authType, colabMsgID string, _ jupyterWireMsg) error {
		if authType != "dfs_ephemeral" {
			return nil
		}
		prop, pErr := s.client.StartDriveCredentialPropagation(reqCtx, rt.Endpoint)
		if pErr != nil {
			hookErr = pErr
			return pErr
		}

		// First-time Drive consent required on this Google account: surface consent URL to UI & session
		// and wait for user click on "我已点允许，继续挂载" (subsequent sessions mount silently!).
		if !prop.Authorized && prop.UnauthorizedRedirectURI != "" {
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
			if jobID != "" {
				if j, ok := s.jobs[jobID]; ok {
					j.DriveAuthURL = prop.UnauthorizedRedirectURI
					j.StageLabel = "首次挂载 Google Drive，请在浏览器点一次允许"
					appendJobLogLocked(j, "warn", "首次挂载 Google Drive 需在浏览器批准一次权限（以后永久自动静默挂载）："+prop.UnauthorizedRedirectURI)
					s.persistStateLocked()
				}
			}
			s.mu.Unlock()

			s.notifySession(reqCtx, jobID, fmt.Sprintf(
				"[Colab 算力台 · 首次挂载 Google Drive]\n"+
					"为了把 MiniMax H3 和小模型权重持久化保存到您的 Google Drive（以后换卡无需重复下载），请先在浏览器打开下方链接点一次「允许」：\n%s\n\n"+
					"批准完成后，请在星序「算力台」点击 **「我已点允许，继续挂载」**（以后新开 GPU 将全自动静默挂载，不再弹窗）。",
				prop.UnauthorizedRedirectURI,
			))

			defer func() {
				s.mu.Lock()
				if curCh, ok := s.driveAuthWaiters[rt.Endpoint]; ok && curCh == waitCh {
					delete(s.driveAuthWaiters, rt.Endpoint)
				}
				if curRT, ok := s.runtimes[rt.Endpoint]; ok {
					curRT.DriveAuthURL = ""
				}
				if jobID != "" {
					if j, ok := s.jobs[jobID]; ok {
						j.DriveAuthURL = ""
					}
				}
				s.mu.Unlock()
			}()

			select {
			case <-reqCtx.Done():
				hookErr = fmt.Errorf("等待浏览器完成 Google Drive 首次授权超时或已取消")
				return hookErr
			case <-waitCh:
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
		curRT.LastActiveAt = time.Now().UTC().Format(time.RFC3339)
	}
	if jobID != "" {
		if j, ok := s.jobs[jobID]; ok {
			j.DriveMounted = summary.Mounted
			j.DriveAuthURL = ""
			s.persistStateLocked()
		}
	}
	s.mu.Unlock()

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
	s.mu.Unlock()
	return err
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
	return time.Until(exp) > 2*time.Minute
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
	b.WriteString(fmt.Sprintf("[Colab 算力台] 已抢到并就绪 **%s (%s)** GPU 实例（endpoint: `%s`）。\n\n", rt.Accelerator, rt.MachineShape, rt.Endpoint))
	b.WriteString("### 算力环境信息\n")
	b.WriteString(fmt.Sprintf("- 任务标题：%s\n", job.Title))
	if telemetryLine != "" {
		b.WriteString(fmt.Sprintf("- 实测 GPU：%s\n", telemetryLine))
	}
	b.WriteString(fmt.Sprintf("- Google Drive 模型缓存：%s\n", driveLine))
	if job.IdleReleaseMinutes > 0 {
		b.WriteString(fmt.Sprintf("- 防忘关保护：空载 %d 分钟自动释放止损\n", job.IdleReleaseMinutes))
	} else {
		b.WriteString("- 实例保活策略：后台自动保活中（已关闭空载自动释放，请务必在任务彻底完成后手动释放 GPU 止损）\n")
	}
	if prompt := strings.TrimSpace(job.Prompt); prompt != "" {
		b.WriteString("\n### 任务需求说明\n")
		b.WriteString(prompt)
		b.WriteString("\n")
	}
	b.WriteString("\n### 远端执行与止损指引\n")
	b.WriteString(fmt.Sprintf("1. 远端执行 Python / `!shell`：`astrorder-agent ext call colab-compute exec --param endpoint=%s --param code=\"...\"`（下载大模型或长耗时推理请用 `nohup ... > /tmp/run.log 2>&1 &` 后台执行并轮询日志，避免单次同步阻塞）\n", rt.Endpoint))
	b.WriteString(fmt.Sprintf("2. 如远端 Kernel 卡死可一键重置：`astrorder-agent ext call colab-compute restart_kernel --param endpoint=%s --param mode=fresh`\n", rt.Endpoint))
	b.WriteString(fmt.Sprintf("3. 将生成产物拉回当前工作区：`astrorder-agent ext call colab-compute download --param endpoint=%s --param remote_path=/content/... --param output_dir=%s`\n", rt.Endpoint, firstNonEmpty(job.OutputDir, "output")))
	b.WriteString(fmt.Sprintf("4. **任务完成后按用户要求决定是否释放 GPU 停止计费**：`astrorder-agent ext call colab-compute stop --param endpoint=%s`\n", rt.Endpoint))
	return b.String()
}
