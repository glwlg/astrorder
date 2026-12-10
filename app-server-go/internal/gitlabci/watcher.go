package gitlabci

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	WatchStateWatching  = "watching"
	WatchStateCompleted = "completed"
	WatchStateCanceled  = "canceled"
	WatchStateTimedOut  = "timed_out"
	WatchStateError     = "error"

	DefaultWatchPollInterval       = 15 * time.Second
	DefaultWatchMaxDuration        = 45 * time.Minute
	DefaultWatchMaxConcurrent      = 16
	DefaultWatchCompletedRetention = 10 * time.Minute
	DefaultWatchMaxCompleted       = 64
	DefaultWatchMaxConsecErrors    = 10
	DefaultWatchFailedJobLimit     = 3
	DefaultWatchFailedLogTailLines = 80
	DefaultWatchFailedLogMaxBytes  = 8192
)

// WatchPipelineRequest configures a terminal-state watch for a GitLab CI pipeline.
type WatchPipelineRequest struct {
	Workspace           string `json:"workspace,omitempty"`
	ConnectionID        string `json:"connection_id,omitempty"`
	InstanceID          string `json:"instance_id,omitempty"`
	Project             string `json:"project,omitempty"`
	Ref                 string `json:"ref,omitempty"`
	PipelineID          int64  `json:"pipeline_id,omitempty"`
	AgentID             string `json:"agent_id,omitempty"`
	SessionID           string `json:"session_id,omitempty"`
	SessionKey          string `json:"session_key,omitempty"`
	NotifyOnSuccess     *bool  `json:"notify_on_success,omitempty"`
	AutoFetchFailedLogs *bool  `json:"auto_fetch_failed_logs,omitempty"`
}

// PipelineWatch represents the live or recently completed state of a watched pipeline.
type PipelineWatch struct {
	ID                  string  `json:"id"`
	State               string  `json:"state"`
	Workspace           string  `json:"workspace,omitempty"`
	ConnectionID        string  `json:"connection_id,omitempty"`
	InstanceID          string  `json:"instance_id"`
	InstanceName        string  `json:"instance_name,omitempty"`
	ProjectPath         string  `json:"project_path"`
	PipelineID          int64   `json:"pipeline_id"`
	Ref                 string  `json:"ref,omitempty"`
	SHA                 string  `json:"sha,omitempty"`
	ShortSHA            string  `json:"short_sha,omitempty"`
	CommitTitle         string  `json:"commit_title,omitempty"`
	WebURL              string  `json:"web_url,omitempty"`
	PipelineStatus      string  `json:"pipeline_status"`
	Duration            float64 `json:"duration,omitempty"`
	AgentID             string  `json:"agent_id,omitempty"`
	SessionID           string  `json:"session_id,omitempty"`
	SessionKey          string  `json:"session_key,omitempty"`
	NotifyOnSuccess     bool    `json:"notify_on_success"`
	AutoFetchFailedLogs bool    `json:"auto_fetch_failed_logs"`
	Notified            bool    `json:"notified"`
	NotifyError         string  `json:"notify_error,omitempty"`
	FailedJobCount      int     `json:"failed_job_count,omitempty"`
	LastError           string  `json:"last_error,omitempty"`
	PollCount           int     `json:"poll_count"`
	CreatedAt           string  `json:"created_at"`
	UpdatedAt           string  `json:"updated_at"`
	LastPolledAt        string  `json:"last_polled_at,omitempty"`
	CompletedAt         string  `json:"completed_at,omitempty"`
	ExpiresAt           string  `json:"expires_at,omitempty"`
}

// WatchFilter narrows ListWatches and CancelWatchesByFilter queries.
type WatchFilter struct {
	Workspace        string
	ConnectionID     string
	SessionID        string
	AgentID          string
	PipelineID       int64
	IncludeCompleted bool
}

// WatchStartResponse is returned by POST /api/v1/gitlab/watch and watch_pipeline.
type WatchStartResponse struct {
	Watch  PipelineWatch `json:"watch"`
	Reused bool          `json:"reused"`
}

// WatchListResponse is returned by GET /api/v1/gitlab/watch and list_watches.
type WatchListResponse struct {
	Items         []PipelineWatch `json:"items"`
	Recent        []PipelineWatch `json:"recent,omitempty"`
	ActiveCount   int             `json:"active_count"`
	MaxConcurrent int             `json:"max_concurrent"`
}

type watchEntry struct {
	record            PipelineWatch
	dedupeKey         string
	instance          Instance
	headSHA           string
	branch            string
	cancel            context.CancelFunc
	expiresAt         time.Time
	completedAt       time.Time
	consecutiveErrors int
}

// PipelineWatchManager polls running GitLab CI pipelines until terminal state
// and delivers wakeup summaries (plus failed job trace tails) via SessionNotifier.
type PipelineWatchManager struct {
	service      *Service
	parentCtx    context.Context
	parentCancel context.CancelFunc

	mu                   sync.Mutex
	notifier             SessionNotifier
	watches              map[string]*watchEntry
	dedupeIndex          map[string]string
	pollInterval         time.Duration
	maxDuration          time.Duration
	maxConcurrent        int
	completedRetention   time.Duration
	maxCompletedRetained int
	maxConsecErrors      int
	maxFailedJobs        int
	failedJobTailLines   int
	failedJobMaxBytes    int
	closed               bool
	wg                   sync.WaitGroup
}

// NewPipelineWatchManager creates a thread-safe watch manager bound to svc.
func NewPipelineWatchManager(svc *Service, parentCtx context.Context, notifier SessionNotifier) *PipelineWatchManager {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	return &PipelineWatchManager{
		service:              svc,
		parentCtx:            ctx,
		parentCancel:         cancel,
		notifier:             notifier,
		watches:              map[string]*watchEntry{},
		dedupeIndex:          map[string]string{},
		pollInterval:         DefaultWatchPollInterval,
		maxDuration:          DefaultWatchMaxDuration,
		maxConcurrent:        DefaultWatchMaxConcurrent,
		completedRetention:   DefaultWatchCompletedRetention,
		maxCompletedRetained: DefaultWatchMaxCompleted,
		maxConsecErrors:      DefaultWatchMaxConsecErrors,
		maxFailedJobs:        DefaultWatchFailedJobLimit,
		failedJobTailLines:   DefaultWatchFailedLogTailLines,
		failedJobMaxBytes:    DefaultWatchFailedLogMaxBytes,
	}
}

// SetSessionNotifier installs or replaces the SessionNotifier invoked on terminal states.
func (m *PipelineWatchManager) SetSessionNotifier(notifier SessionNotifier) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifier = notifier
	m.mu.Unlock()
}

// Start creates (or deduplicates) a watch for a running/pending GitLab CI pipeline.
func (m *PipelineWatchManager) Start(ctx context.Context, req WatchPipelineRequest) (*WatchStartResponse, error) {
	if m == nil || m.service == nil {
		return nil, fmt.Errorf("%w: watch manager is not initialized", ErrInvalid)
	}

	workspace := strings.TrimSpace(req.Workspace)
	connectionID := strings.TrimSpace(req.ConnectionID)
	agentID, sessionID := normalizeWatchSession(req.AgentID, req.SessionID, req.SessionKey)

	// Best-effort resolve missing agent_id / workspace / connection_id from store when only session_id was supplied,
	// and check whether sessionID exists in store before passing it to targetfs.Resolver.
	targetSessionID := ""
	if sessionID != "" && m.service.options.Store != nil {
		var sess map[string]any
		if agentID != "" {
			sess, _ = m.service.options.Store.GetSession(ctx, agentID, sessionID)
		} else {
			sess, _ = m.service.options.Store.FindSessionByID(ctx, sessionID)
		}
		if sess != nil {
			targetSessionID = sessionID
			if agentID == "" {
				if aid, ok := sess["agent_id"].(string); ok {
					agentID = strings.TrimSpace(aid)
				}
			}
			if workspace == "" {
				if ws, ok := sess["workspace"].(string); ok {
					workspace = strings.TrimSpace(ws)
				}
			}
			if connectionID == "" {
				if cid, ok := sess["connection_id"].(string); ok {
					connectionID = strings.TrimSpace(cid)
				}
			}
		}
	}

	sessionKey := buildWatchSessionKey(agentID, sessionID)
	notifyOnSuccess := true
	if req.NotifyOnSuccess != nil {
		notifyOnSuccess = *req.NotifyOnSuccess
	}
	autoFetchFailedLogs := true
	if req.AutoFetchFailedLogs != nil {
		autoFetchFailedLogs = *req.AutoFetchFailedLogs
	}

	target := QueryTarget{
		Workspace:    workspace,
		ConnectionID: connectionID,
		SessionID:    targetSessionID,
		InstanceID:   strings.TrimSpace(req.InstanceID),
		ProjectPath:  strings.TrimSpace(req.Project),
		Ref:          strings.TrimSpace(req.Ref),
		Limit:        15,
	}

	inst, repo, _, reason, err := m.service.ResolveTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	if inst == nil || repo == nil || repo.ProjectPath == "" {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, nonEmpty(reason, "未匹配到 GitLab 项目"))
	}

	var summary *PipelineSummary
	if req.PipelineID > 0 {
		summary, err = m.service.fetchPipelineSummary(ctx, *inst, repo.ProjectPath, req.PipelineID, repo.HeadSHA, repo.Branch)
		if err != nil {
			return nil, err
		}
	} else {
		pipelines, listErr := m.service.fetchPipelines(ctx, *inst, repo.ProjectPath, target.Ref, "", 15, repo.HeadSHA, repo.Branch)
		if listErr != nil {
			return nil, listErr
		}
		summary = pickActivePipeline(pipelines)
		if summary == nil {
			latest := pickLatestPipeline(pipelines)
			if latest != nil && latest.MatchesHead {
				summary = latest
			} else {
				return nil, fmt.Errorf("%w: 当前分支暂无运行中或排队中的流水线，请指定 pipeline_id 后重试", ErrNotFound)
			}
		}
	}

	dedupeKey := buildWatchDedupeKey(workspace, connectionID, inst.ID, repo.ProjectPath, summary.ID, sessionKey)
	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: GitLab CI 监控服务已停止", ErrConflict)
	}
	m.pruneLocked(now)

	// Deduplicate against any active watch for the exact same workspace+connection+pipeline+session.
	if existingID, ok := m.dedupeIndex[dedupeKey]; ok {
		if existing, exists := m.watches[existingID]; exists && existing.record.State == WatchStateWatching {
			existing.record.NotifyOnSuccess = notifyOnSuccess
			existing.record.AutoFetchFailedLogs = autoFetchFailedLogs
			existing.record.PipelineStatus = summary.Status
			if summary.CommitTitle != "" {
				existing.record.CommitTitle = summary.CommitTitle
			}
			if summary.WebURL != "" {
				existing.record.WebURL = summary.WebURL
			}
			if summary.Duration > 0 {
				existing.record.Duration = summary.Duration
			}
			existing.record.UpdatedAt = nowISO
			cp := existing.record
			m.mu.Unlock()
			return &WatchStartResponse{Watch: cp, Reused: true}, nil
		}
		delete(m.dedupeIndex, dedupeKey)
	}

	// If pipeline is ALREADY in a terminal state, avoid duplicate notification if recently finalized
	// with the same status; otherwise finalize immediately without spawning a polling loop.
	if isTerminalPipelineStatus(summary.Status) {
		for _, existing := range m.watches {
			if existing.dedupeKey == dedupeKey &&
				existing.record.State == WatchStateCompleted &&
				strings.EqualFold(existing.record.PipelineStatus, summary.Status) {
				cp := existing.record
				m.mu.Unlock()
				return &WatchStartResponse{Watch: cp, Reused: true}, nil
			}
		}
		entry := &watchEntry{
			record: PipelineWatch{
				ID:                  "glw_" + randomHex(6),
				State:               WatchStateWatching,
				Workspace:           workspace,
				ConnectionID:        connectionID,
				InstanceID:          inst.ID,
				InstanceName:        inst.Name,
				ProjectPath:         repo.ProjectPath,
				PipelineID:          summary.ID,
				Ref:                 summary.Ref,
				SHA:                 summary.SHA,
				ShortSHA:            summary.ShortSHA,
				CommitTitle:         summary.CommitTitle,
				WebURL:              summary.WebURL,
				PipelineStatus:      summary.Status,
				Duration:            summary.Duration,
				AgentID:             agentID,
				SessionID:           sessionID,
				SessionKey:          sessionKey,
				NotifyOnSuccess:     notifyOnSuccess,
				AutoFetchFailedLogs: autoFetchFailedLogs,
				PollCount:           1,
				CreatedAt:           nowISO,
				UpdatedAt:           nowISO,
				LastPolledAt:        nowISO,
			},
			dedupeKey: dedupeKey,
			instance:  *inst,
			headSHA:   repo.HeadSHA,
			branch:    repo.Branch,
		}
		m.watches[entry.record.ID] = entry
		m.mu.Unlock()

		m.finalizeTerminal(ctx, entry, *inst, *summary)

		m.mu.Lock()
		cp := entry.record
		m.mu.Unlock()
		return &WatchStartResponse{Watch: cp, Reused: false}, nil
	}

	if len(m.dedupeIndex) >= m.maxConcurrent {
		maxConc := m.maxConcurrent
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: 活跃流水线监控数量已达上限（%d），请先取消部分监控", ErrConflict, maxConc)
	}

	watchCtx, cancel := context.WithCancel(m.parentCtx)
	expiresAt := now.Add(m.maxDuration)
	entry := &watchEntry{
		record: PipelineWatch{
			ID:                  "glw_" + randomHex(6),
			State:               WatchStateWatching,
			Workspace:           workspace,
			ConnectionID:        connectionID,
			InstanceID:          inst.ID,
			InstanceName:        inst.Name,
			ProjectPath:         repo.ProjectPath,
			PipelineID:          summary.ID,
			Ref:                 summary.Ref,
			SHA:                 summary.SHA,
			ShortSHA:            summary.ShortSHA,
			CommitTitle:         summary.CommitTitle,
			WebURL:              summary.WebURL,
			PipelineStatus:      summary.Status,
			Duration:            summary.Duration,
			AgentID:             agentID,
			SessionID:           sessionID,
			SessionKey:          sessionKey,
			NotifyOnSuccess:     notifyOnSuccess,
			AutoFetchFailedLogs: autoFetchFailedLogs,
			PollCount:           0,
			CreatedAt:           nowISO,
			UpdatedAt:           nowISO,
			ExpiresAt:           expiresAt.Format(time.RFC3339),
		},
		dedupeKey: dedupeKey,
		instance:  *inst,
		headSHA:   repo.HeadSHA,
		branch:    repo.Branch,
		cancel:    cancel,
		expiresAt: expiresAt,
	}
	m.watches[entry.record.ID] = entry
	m.dedupeIndex[dedupeKey] = entry.record.ID
	m.wg.Add(1)
	cp := entry.record
	m.mu.Unlock()

	go m.runWatchLoop(watchCtx, entry)
	return &WatchStartResponse{Watch: cp, Reused: false}, nil
}

// Get returns a single watch snapshot by ID if present (active or recently retained).
func (m *PipelineWatchManager) Get(watchID string) (*PipelineWatch, bool) {
	if m == nil {
		return nil, false
	}
	id := strings.TrimSpace(watchID)
	if id == "" {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now().UTC())
	entry, ok := m.watches[id]
	if !ok {
		return nil, false
	}
	cp := entry.record
	return &cp, true
}

// List returns active watches (and recently completed watches) matching filter.
func (m *PipelineWatchManager) List(filter WatchFilter) WatchListResponse {
	if m == nil {
		return WatchListResponse{Items: []PipelineWatch{}, MaxConcurrent: DefaultWatchMaxConcurrent}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now().UTC())

	active := make([]PipelineWatch, 0)
	recent := make([]PipelineWatch, 0)
	for _, entry := range m.watches {
		if !watchMatchesFilter(entry.record, filter) {
			continue
		}
		if entry.record.State == WatchStateWatching {
			active = append(active, entry.record)
		} else {
			recent = append(recent, entry.record)
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].CreatedAt != active[j].CreatedAt {
			return active[i].CreatedAt > active[j].CreatedAt
		}
		return active[i].ID > active[j].ID
	})
	sort.Slice(recent, func(i, j int) bool {
		if recent[i].CompletedAt != recent[j].CompletedAt {
			return recent[i].CompletedAt > recent[j].CompletedAt
		}
		return recent[i].UpdatedAt > recent[j].UpdatedAt
	})

	items := active
	if filter.IncludeCompleted && len(recent) > 0 {
		items = make([]PipelineWatch, 0, len(active)+len(recent))
		items = append(items, active...)
		items = append(items, recent...)
	}

	return WatchListResponse{
		Items:         items,
		Recent:        recent,
		ActiveCount:   len(m.dedupeIndex),
		MaxConcurrent: m.maxConcurrent,
	}
}

// FindActiveForPipeline returns an active watch for a specific pipeline + workspace/session if one exists.
func (m *PipelineWatchManager) FindActiveForPipeline(workspace, connectionID, sessionID string, pipelineID int64) *PipelineWatch {
	if m == nil || pipelineID <= 0 {
		return nil
	}
	res := m.List(WatchFilter{
		Workspace:    workspace,
		ConnectionID: connectionID,
		SessionID:    sessionID,
		PipelineID:   pipelineID,
	})
	if len(res.Items) == 0 {
		return nil
	}
	cp := res.Items[0]
	return &cp
}

// Cancel stops an active watch by its ID.
func (m *PipelineWatchManager) Cancel(watchID string) (*PipelineWatch, error) {
	if m == nil {
		return nil, fmt.Errorf("%w: watch not found", ErrNotFound)
	}
	id := strings.TrimSpace(watchID)
	if id == "" {
		return nil, fmt.Errorf("%w: watch_id is required", ErrInvalid)
	}
	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)

	m.mu.Lock()
	m.pruneLocked(now)
	entry, ok := m.watches[id]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: 流水线监控 %q 不存在或已过期", ErrNotFound, id)
	}
	var cancelFn context.CancelFunc
	if entry.record.State == WatchStateWatching {
		entry.record.State = WatchStateCanceled
		entry.record.CompletedAt = nowISO
		entry.record.UpdatedAt = nowISO
		entry.completedAt = now
		delete(m.dedupeIndex, entry.dedupeKey)
		cancelFn = entry.cancel
		entry.cancel = nil
	}
	cp := entry.record
	m.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	return &cp, nil
}

// CancelByFilter cancels all active watches matching the provided non-empty filter criteria.
func (m *PipelineWatchManager) CancelByFilter(filter WatchFilter) ([]PipelineWatch, error) {
	if m == nil {
		return nil, fmt.Errorf("%w: watch not found", ErrNotFound)
	}
	if strings.TrimSpace(filter.Workspace) == "" &&
		strings.TrimSpace(filter.SessionID) == "" &&
		strings.TrimSpace(filter.AgentID) == "" &&
		filter.PipelineID <= 0 {
		return nil, fmt.Errorf("%w: 取消监控至少需要指定 watch_id、pipeline_id、session_id 或 workspace", ErrInvalid)
	}

	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)

	m.mu.Lock()
	m.pruneLocked(now)
	var cancels []context.CancelFunc
	canceled := make([]PipelineWatch, 0)
	for _, entry := range m.watches {
		if entry.record.State != WatchStateWatching {
			continue
		}
		if !watchMatchesFilter(entry.record, filter) {
			continue
		}
		entry.record.State = WatchStateCanceled
		entry.record.CompletedAt = nowISO
		entry.record.UpdatedAt = nowISO
		entry.completedAt = now
		delete(m.dedupeIndex, entry.dedupeKey)
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
			entry.cancel = nil
		}
		canceled = append(canceled, entry.record)
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	if len(canceled) == 0 {
		return nil, fmt.Errorf("%w: 未找到匹配的活跃流水线监控", ErrNotFound)
	}
	return canceled, nil
}

// CancelAll cancels all active watches immediately without closing the manager.
func (m *PipelineWatchManager) CancelAll(reason string) {
	if m == nil {
		return
	}
	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)

	m.mu.Lock()
	var cancels []context.CancelFunc
	for _, entry := range m.watches {
		if entry.record.State != WatchStateWatching {
			continue
		}
		entry.record.State = WatchStateCanceled
		if reason != "" {
			entry.record.LastError = reason
		}
		entry.record.CompletedAt = nowISO
		entry.record.UpdatedAt = nowISO
		entry.completedAt = now
		delete(m.dedupeIndex, entry.dedupeKey)
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
			entry.cancel = nil
		}
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
}

// Shutdown cancels all running watch goroutines and waits for clean exit until ctx expires.
func (m *PipelineWatchManager) Shutdown(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()

	m.CancelAll("shutdown")
	if m.parentCancel != nil {
		m.parentCancel()
	}

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *PipelineWatchManager) runWatchLoop(ctx context.Context, entry *watchEntry) {
	defer m.wg.Done()
	defer m.markCanceledIfWatching(entry)

	m.mu.Lock()
	interval := m.pollInterval
	remaining := time.Until(entry.expiresAt)
	m.mu.Unlock()

	if interval <= 0 {
		interval = DefaultWatchPollInterval
	}
	if remaining <= 0 {
		m.markTimedOutIfWatching(entry)
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	deadline := time.NewTimer(remaining)
	defer deadline.Stop()

	for {
		select {
		case <-ctx.Done():
			m.markCanceledIfWatching(entry)
			return
		case <-deadline.C:
			m.markTimedOutIfWatching(entry)
			return
		case <-ticker.C:
			if m.pollOnce(ctx, entry) {
				return
			}
		}
	}
}

func (m *PipelineWatchManager) pollOnce(ctx context.Context, entry *watchEntry) bool {
	m.mu.Lock()
	if entry.record.State != WatchStateWatching {
		m.mu.Unlock()
		return true
	}
	inst := entry.instance
	projectPath := entry.record.ProjectPath
	pipelineID := entry.record.PipelineID
	headSHA := entry.headSHA
	branch := entry.branch
	m.mu.Unlock()

	pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// Refresh credentials from registry best-effort in case token/settings were rotated.
	if m.service.registry != nil && inst.ID != "" {
		if latestInst, err := m.service.registry.Find(pollCtx, inst.ID); err == nil && latestInst != nil {
			inst = *latestInst
		}
	}

	summary, err := m.service.fetchPipelineSummary(pollCtx, inst, projectPath, pipelineID, headSHA, branch)
	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)

	if err != nil {
		if ctx.Err() != nil {
			m.markCanceledIfWatching(entry)
			return true
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if entry.record.State != WatchStateWatching {
			return true
		}
		entry.consecutiveErrors++
		entry.record.PollCount++
		entry.record.LastError = err.Error()
		entry.record.LastPolledAt = nowISO
		entry.record.UpdatedAt = nowISO
		if errors.Is(err, ErrNotFound) || entry.consecutiveErrors >= m.maxConsecErrors {
			entry.record.State = WatchStateError
			entry.record.CompletedAt = nowISO
			entry.completedAt = now
			delete(m.dedupeIndex, entry.dedupeKey)
			entry.cancel = nil
			return true
		}
		return false
	}

	m.mu.Lock()
	if entry.record.State != WatchStateWatching {
		m.mu.Unlock()
		return true
	}
	entry.consecutiveErrors = 0
	entry.record.PollCount++
	entry.record.LastError = ""
	entry.record.LastPolledAt = nowISO
	entry.record.UpdatedAt = nowISO
	entry.record.PipelineStatus = summary.Status
	if summary.Ref != "" {
		entry.record.Ref = summary.Ref
	}
	if summary.SHA != "" {
		entry.record.SHA = summary.SHA
		entry.record.ShortSHA = summary.ShortSHA
	}
	if summary.WebURL != "" {
		entry.record.WebURL = summary.WebURL
	}
	if summary.Duration > 0 {
		entry.record.Duration = summary.Duration
	}
	if summary.CommitTitle != "" {
		entry.record.CommitTitle = summary.CommitTitle
	}
	m.mu.Unlock()

	if !isTerminalPipelineStatus(summary.Status) {
		return false
	}

	m.finalizeTerminal(ctx, entry, inst, *summary)
	return true
}

func (m *PipelineWatchManager) finalizeTerminal(ctx context.Context, entry *watchEntry, inst Instance, summary PipelineSummary) {
	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)

	m.mu.Lock()
	if entry.record.State != WatchStateWatching {
		m.mu.Unlock()
		return
	}
	entry.record.State = WatchStateCompleted
	entry.record.PipelineStatus = summary.Status
	if summary.WebURL != "" {
		entry.record.WebURL = summary.WebURL
	}
	if summary.Duration > 0 {
		entry.record.Duration = summary.Duration
	}
	if summary.CommitTitle != "" {
		entry.record.CommitTitle = summary.CommitTitle
	}
	entry.record.CompletedAt = nowISO
	entry.record.UpdatedAt = nowISO
	entry.completedAt = now
	delete(m.dedupeIndex, entry.dedupeKey)
	entry.cancel = nil

	projectPath := entry.record.ProjectPath
	workspace := entry.record.Workspace
	headSHA := entry.headSHA
	branch := entry.branch
	notifyOnSuccess := entry.record.NotifyOnSuccess
	autoFetchFailedLogs := entry.record.AutoFetchFailedLogs
	sessionKey := entry.record.SessionKey
	notifier := m.notifier
	maxFailedJobs := m.maxFailedJobs
	tailLines := m.failedJobTailLines
	maxBytes := m.failedJobMaxBytes
	m.mu.Unlock()

	baseCtx := m.parentCtx
	if ctx != nil && ctx.Err() == nil {
		baseCtx = ctx
	}
	finalCtx, cancel := context.WithTimeout(baseCtx, 30*time.Second)
	defer cancel()

	status := strings.ToLower(strings.TrimSpace(summary.Status))
	var failedJobs []JobSummary
	var failedTraces []failedJobTrace

	if status == "failed" {
		if detSummary, _, jobs, detErr := m.service.fetchPipelineDetail(finalCtx, inst, projectPath, summary.ID, headSHA, branch); detErr == nil && detSummary != nil {
			summary = *detSummary
			failedJobs = selectFailedJobs(jobs, maxFailedJobs)
		}
		if autoFetchFailedLogs && len(failedJobs) > 0 {
			failedTraces = make([]failedJobTrace, 0, len(failedJobs))
			for _, job := range failedJobs {
				traceResp, traceErr := m.service.fetchJobTrace(finalCtx, inst, projectPath, job.ID, tailLines, true)
				if traceErr != nil {
					failedTraces = append(failedTraces, failedJobTrace{
						Job:   job,
						Error: traceErr.Error(),
					})
					continue
				}
				cleaned := scrubAndTruncateJobTrace(traceResp.Trace, tailLines, maxBytes)
				failedTraces = append(failedTraces, failedJobTrace{
					Job:        job,
					Trace:      cleaned,
					TotalLines: traceResp.TotalLines,
					Truncated:  traceResp.Truncated,
				})
			}
		}
	} else if summary.CommitTitle == "" {
		single := []PipelineSummary{summary}
		m.service.enrichPipelinesWithCommits(finalCtx, inst, projectPath, "", single)
		summary = single[0]
	}

	shouldNotify := status == "failed" || notifyOnSuccess
	notified := false
	notifyErrText := ""
	if shouldNotify && sessionKey != "" && notifier != nil {
		msg := formatWatchTerminalNotification(projectPath, summary, failedJobs, failedTraces, autoFetchFailedLogs)
		if sendErr := notifier.Send(finalCtx, sessionKey, msg); sendErr != nil {
			notifyErrText = sendErr.Error()
		} else {
			notified = true
		}
	}

	if status == "failed" && m.service != nil && m.service.options.EventPub != nil {
		jobName := ""
		stageName := ""
		if len(failedJobs) > 0 {
			jobName = failedJobs[0].Name
			stageName = failedJobs[0].Stage
		}
		projName := projectPath
		if idx := strings.LastIndex(projName, "/"); idx >= 0 && idx+1 < len(projName) {
			projName = projName[idx+1:]
		}
		summaryText := strings.TrimSpace(summary.CommitTitle)
		if jobName != "" {
			if summaryText != "" {
				summaryText = fmt.Sprintf("失败作业 %s (%s) · %s", jobName, stageName, summaryText)
			} else {
				summaryText = fmt.Sprintf("失败作业 %s (%s)", jobName, stageName)
			}
		}
		if summaryText == "" {
			summaryText = fmt.Sprintf("分支 %s 流水线 #%d 运行失败", summary.Ref, summary.ID)
		}
		pubCtx, pubCancel := context.WithTimeout(finalCtx, 2*time.Second)
		_ = m.service.options.EventPub.Publish(pubCtx, "gitlab.pipeline.failed", map[string]any{
			"pipeline_id":      strconv.FormatInt(summary.ID, 10),
			"project_path":     projectPath,
			"project_name":     projName,
			"project_id":       projectPath,
			"ref":              summary.Ref,
			"sha":              summary.SHA,
			"web_url":          summary.WebURL,
			"workspace":        workspace,
			"stage":            stageName,
			"job_name":         jobName,
			"failed_job_count": len(failedJobs),
			"title":            fmt.Sprintf("GitLab CI 失败 · %s (%s)", projName, summary.Ref),
			"summary":          summaryText,
		})
		pubCancel()
	}

	m.mu.Lock()
	if summary.CommitTitle != "" {
		entry.record.CommitTitle = summary.CommitTitle
	}
	if summary.WebURL != "" {
		entry.record.WebURL = summary.WebURL
	}
	if summary.Duration > 0 {
		entry.record.Duration = summary.Duration
	}
	entry.record.FailedJobCount = len(failedJobs)
	entry.record.Notified = notified
	entry.record.NotifyError = notifyErrText
	entry.record.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()
}

func (m *PipelineWatchManager) markCanceledIfWatching(entry *watchEntry) {
	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)
	m.mu.Lock()
	if entry.record.State == WatchStateWatching {
		entry.record.State = WatchStateCanceled
		entry.record.CompletedAt = nowISO
		entry.record.UpdatedAt = nowISO
		entry.completedAt = now
		delete(m.dedupeIndex, entry.dedupeKey)
		entry.cancel = nil
	}
	m.mu.Unlock()
}

func (m *PipelineWatchManager) markTimedOutIfWatching(entry *watchEntry) {
	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)
	m.mu.Lock()
	if entry.record.State == WatchStateWatching {
		entry.record.State = WatchStateTimedOut
		entry.record.LastError = fmt.Sprintf("监控已达最长时长上限（%s），已自动停止轮询", formatWatchMaxDuration(m.maxDuration))
		entry.record.CompletedAt = nowISO
		entry.record.UpdatedAt = nowISO
		entry.completedAt = now
		delete(m.dedupeIndex, entry.dedupeKey)
		entry.cancel = nil
	}
	m.mu.Unlock()
}

func (m *PipelineWatchManager) pruneLocked(now time.Time) {
	var retained []*watchEntry
	for id, entry := range m.watches {
		if entry.record.State == WatchStateWatching {
			continue
		}
		if !entry.completedAt.IsZero() && now.Sub(entry.completedAt) > m.completedRetention {
			delete(m.watches, id)
			continue
		}
		retained = append(retained, entry)
	}
	if len(retained) > m.maxCompletedRetained {
		sort.Slice(retained, func(i, j int) bool {
			return retained[i].completedAt.Before(retained[j].completedAt)
		})
		excess := len(retained) - m.maxCompletedRetained
		for i := 0; i < excess; i++ {
			delete(m.watches, retained[i].record.ID)
		}
	}
}

type failedJobTrace struct {
	Job        JobSummary
	Trace      string
	TotalLines int
	Truncated  bool
	Error      string
}

func selectFailedJobs(jobs []JobSummary, limit int) []JobSummary {
	if limit <= 0 {
		limit = DefaultWatchFailedJobLimit
	}
	primary := make([]JobSummary, 0, limit)
	allowFail := make([]JobSummary, 0, limit)
	for _, j := range jobs {
		if j.IsBridge || !strings.EqualFold(strings.TrimSpace(j.Status), "failed") {
			continue
		}
		if j.AllowFailure {
			allowFail = append(allowFail, j)
		} else {
			primary = append(primary, j)
		}
	}
	selected := primary
	if len(selected) == 0 {
		selected = allowFail
	}
	if len(selected) > limit {
		selected = selected[:limit]
	}
	return selected
}

var (
	gitlabSectionPattern        = regexp.MustCompile(`(?m)^section_(?:start|end):\d+:[^\n]*\n?`)
	gitlabTokenPattern          = regexp.MustCompile(`\bgl(?:pat|cbt|dt|rt|oas|so)-[A-Za-z0-9_\-]{8,}\b`)
	urlCredsPattern             = regexp.MustCompile(`(https?://[^/\s:@]+:)([^/\s@]+)(@)`)
	authHeaderSchemePattern     = regexp.MustCompile(`(?i)(\bAuthorization\s*[:=]\s*["']?(?:Bearer|Basic|Token|Digest)\s+)([^\s'"` + "`" + `,;]{4,})`)
	authHeaderRawPattern        = regexp.MustCompile(`(?i)(\bAuthorization\s*[:=]\s*["']?)([^\s'"` + "`" + `,;\[\]]{6,})`)
	standaloneBearerPattern     = regexp.MustCompile(`(?i)(\bBearer\s+)([A-Za-z0-9._~+/=-]{8,})`)
	secretQuotedAssignPattern   = regexp.MustCompile(`(?i)((?:^|[^A-Za-z0-9_])[A-Za-z0-9_-]*(?:PRIVATE[-_]TOKEN|API[-_]?KEY|ACCESS[-_]?TOKEN|AUTH[-_]?TOKEN|REFRESH[-_]?TOKEN|SECRET[-_]?KEY|CLIENT[-_]?SECRET|PASSWORD|PASSWD|TOKEN|SECRET)"?)(\s*[:=]\s*)(["'` + "`" + `])([^"'` + "`" + `\n]{4,})(["'` + "`" + `])`)
	secretUnquotedAssignPattern = regexp.MustCompile(`(?i)((?:^|[^A-Za-z0-9_])[A-Za-z0-9_-]*(?:PRIVATE[-_]TOKEN|API[-_]?KEY|ACCESS[-_]?TOKEN|AUTH[-_]?TOKEN|REFRESH[-_]?TOKEN|SECRET[-_]?KEY|CLIENT[-_]?SECRET|PASSWORD|PASSWD|TOKEN|SECRET))(\s*[:=]\s*)([^\s'"` + "`" + `,;\[\]]{6,})`)
)

func scrubAndTruncateJobTrace(raw string, maxLines, maxBytes int) string {
	if maxLines <= 0 {
		maxLines = DefaultWatchFailedLogTailLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultWatchFailedLogMaxBytes
	}

	cleaned := strings.ReplaceAll(raw, "\r\n", "\n")
	cleaned = ansiEscapePattern.ReplaceAllString(cleaned, "")
	cleaned = gitlabSectionPattern.ReplaceAllString(cleaned, "")

	// Drop non-printable control characters while keeping newlines and tabs.
	var sb strings.Builder
	sb.Grow(len(cleaned))
	for _, r := range cleaned {
		if r == '\n' || r == '\t' || r >= 0x20 {
			sb.WriteRune(r)
		}
	}
	cleaned = sb.String()

	// Redact obvious credential/token patterns before injecting into session prompts.
	cleaned = gitlabTokenPattern.ReplaceAllString(cleaned, "[REDACTED_GITLAB_TOKEN]")
	cleaned = urlCredsPattern.ReplaceAllString(cleaned, "${1}[REDACTED]${3}")
	cleaned = authHeaderSchemePattern.ReplaceAllString(cleaned, "${1}[REDACTED]")
	cleaned = authHeaderRawPattern.ReplaceAllStringFunc(cleaned, func(match string) string {
		sub := authHeaderRawPattern.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		switch strings.ToLower(sub[2]) {
		case "bearer", "basic", "token", "digest":
			return match
		default:
			return sub[1] + "[REDACTED]"
		}
	})
	cleaned = standaloneBearerPattern.ReplaceAllString(cleaned, "${1}[REDACTED]")
	cleaned = secretQuotedAssignPattern.ReplaceAllString(cleaned, "${1}${2}${3}[REDACTED]${5}")
	cleaned = secretUnquotedAssignPattern.ReplaceAllString(cleaned, "${1}${2}[REDACTED]")

	lines := strings.Split(cleaned, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	out := strings.Join(lines, "\n")

	// Preserve the tail if byte budget is exceeded, stepping to a valid UTF-8 rune boundary.
	if len(out) > maxBytes {
		cut := len(out) - maxBytes
		for cut < len(out) && !utf8.RuneStart(out[cut]) {
			cut++
		}
		out = "...(日志过长，已保留尾部)...\n" + out[cut:]
	}

	// Prevent triple-backtick sequences in job output from breaking Markdown code fences.
	out = strings.ReplaceAll(out, "```", "` ` `")
	return strings.TrimSpace(out)
}

func formatWatchTerminalNotification(
	projectPath string,
	summary PipelineSummary,
	failedJobs []JobSummary,
	traces []failedJobTrace,
	autoFetchFailedLogs bool,
) string {
	status := strings.ToLower(strings.TrimSpace(summary.Status))
	var b strings.Builder

	switch status {
	case "success":
		fmt.Fprintf(&b, "[GitLab CI 完成通知] ✅ Pipeline #%d 已通过\n\n", summary.ID)
	case "failed":
		fmt.Fprintf(&b, "[GitLab CI 失败告警] ❌ Pipeline #%d 执行失败\n\n", summary.ID)
	case "canceled":
		fmt.Fprintf(&b, "[GitLab CI 状态通知] ⏹ Pipeline #%d 已取消\n\n", summary.ID)
	case "manual":
		fmt.Fprintf(&b, "[GitLab CI 状态通知] ⏸ Pipeline #%d 等待手动作业\n\n", summary.ID)
	default:
		fmt.Fprintf(&b, "[GitLab CI 状态通知] Pipeline #%d 已结束（%s）\n\n", summary.ID, nonEmpty(summary.Status, "unknown"))
	}

	refPart := summary.Ref
	if summary.ShortSHA != "" {
		if refPart != "" {
			refPart += " @ `" + summary.ShortSHA + "`"
		} else {
			refPart = "`" + summary.ShortSHA + "`"
		}
	}
	if projectPath != "" {
		if refPart != "" {
			fmt.Fprintf(&b, "- **仓库**: `%s` (%s)\n", projectPath, refPart)
		} else {
			fmt.Fprintf(&b, "- **仓库**: `%s`\n", projectPath)
		}
	}
	if strings.TrimSpace(summary.CommitTitle) != "" {
		fmt.Fprintf(&b, "- **提交**: %s\n", strings.TrimSpace(summary.CommitTitle))
	}
	if dur := formatWatchDuration(summary.Duration); dur != "" {
		fmt.Fprintf(&b, "- **耗时**: %s\n", dur)
	}
	if len(failedJobs) > 0 {
		parts := make([]string, 0, len(failedJobs))
		for _, job := range failedJobs {
			desc := fmt.Sprintf("`%s` (#%d, stage: `%s`", job.Name, job.ID, nonEmpty(job.Stage, "default"))
			if strings.TrimSpace(job.FailureReason) != "" {
				desc += fmt.Sprintf(", reason: `%s`", strings.TrimSpace(job.FailureReason))
			}
			desc += ")"
			parts = append(parts, desc)
		}
		fmt.Fprintf(&b, "- **失败作业 (%d)**: %s\n", len(failedJobs), strings.Join(parts, "；"))
	}
	if strings.TrimSpace(summary.WebURL) != "" {
		fmt.Fprintf(&b, "- **链接**: %s\n", strings.TrimSpace(summary.WebURL))
	}

	if status == "failed" {
		if autoFetchFailedLogs && len(traces) > 0 {
			for _, ft := range traces {
				fmt.Fprintf(&b, "\n### 失败作业日志尾部：`%s` (#%d, stage: `%s`)\n", ft.Job.Name, ft.Job.ID, nonEmpty(ft.Job.Stage, "default"))
				if ft.Error != "" {
					fmt.Fprintf(&b, "_拉取日志失败：%s_\n", ft.Error)
					continue
				}
				if ft.Trace == "" {
					b.WriteString("_（作业日志为空）_\n")
					continue
				}
				b.WriteString("```log\n")
				b.WriteString(ft.Trace)
				b.WriteString("\n```\n")
			}
			b.WriteString("\n请直接结合上述失败作业日志定位根因并给出修复方案。")
		} else if len(failedJobs) > 0 {
			fmt.Fprintf(&b, "\n可使用 `astrorder-agent ext call gitlab-ci-viewer job_log --param job_id=%d` 查看详细失败日志。", failedJobs[0].ID)
		}
	}

	return strings.TrimSpace(b.String())
}

func formatWatchDuration(seconds float64) string {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return ""
	}
	rounded := int(math.Round(seconds))
	if rounded < 60 {
		return fmt.Sprintf("%ds", rounded)
	}
	mins := rounded / 60
	rem := rounded % 60
	if mins < 60 {
		if rem > 0 {
			return fmt.Sprintf("%dm %ds", mins, rem)
		}
		return fmt.Sprintf("%dm", mins)
	}
	hours := mins / 60
	remMins := mins % 60
	if remMins > 0 {
		return fmt.Sprintf("%dh %dm", hours, remMins)
	}
	return fmt.Sprintf("%dh", hours)
}

func formatWatchMaxDuration(d time.Duration) string {
	if d >= time.Minute {
		return fmt.Sprintf("%d 分钟", int(math.Round(d.Minutes())))
	}
	return d.String()
}

func isActivePipelineStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "pending", "created", "preparing", "waiting_for_resource", "scheduled", "canceling":
		return true
	default:
		return false
	}
}

func isTerminalPipelineStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success", "failed", "canceled", "skipped", "manual":
		return true
	default:
		return false
	}
}

func pickActivePipeline(pipelines []PipelineSummary) *PipelineSummary {
	for i := range pipelines {
		if pipelines[i].MatchesBranch && isActivePipelineStatus(pipelines[i].Status) {
			cp := pipelines[i]
			return &cp
		}
	}
	for i := range pipelines {
		if pipelines[i].MatchesHead && isActivePipelineStatus(pipelines[i].Status) {
			cp := pipelines[i]
			return &cp
		}
	}
	for i := range pipelines {
		if isActivePipelineStatus(pipelines[i].Status) {
			cp := pipelines[i]
			return &cp
		}
	}
	return nil
}

func normalizeWatchSession(agentID, sessionID, sessionKey string) (string, string) {
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	key := strings.TrimSpace(sessionKey)
	if key != "" && strings.Contains(key, "::") {
		parts := strings.SplitN(key, "::", 2)
		if aid == "" {
			aid = strings.TrimSpace(parts[0])
		}
		if sid == "" {
			sid = strings.TrimSpace(parts[1])
		}
	}
	return aid, sid
}

func buildWatchSessionKey(agentID, sessionID string) string {
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	if aid != "" && sid != "" {
		return aid + "::" + sid
	}
	return sid
}

func normalizeWorkspaceKey(workspace string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(workspace, "\\", "/"))
	if trimmed == "" {
		return ""
	}
	cleaned := path.Clean(trimmed)
	if len(cleaned) >= 2 && cleaned[1] == ':' {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func buildWatchDedupeKey(workspace, connectionID, instanceID, projectPath string, pipelineID int64, sessionKey string) string {
	scope := normalizeWorkspaceKey(workspace)
	if scope == "" {
		scope = "project:" + strings.ToLower(strings.TrimSpace(instanceID)) + ":" + strings.ToLower(strings.TrimSpace(projectPath))
	}
	return scope + "\x00" + strings.TrimSpace(connectionID) + "\x00" + strconv.FormatInt(pipelineID, 10) + "\x00" + strings.TrimSpace(sessionKey)
}

func watchMatchesFilter(w PipelineWatch, f WatchFilter) bool {
	if ws := normalizeWorkspaceKey(f.Workspace); ws != "" {
		if normalizeWorkspaceKey(w.Workspace) != ws {
			return false
		}
	}
	if cid := strings.TrimSpace(f.ConnectionID); cid != "" {
		if strings.TrimSpace(w.ConnectionID) != cid {
			return false
		}
	}
	if sid := strings.TrimSpace(f.SessionID); sid != "" {
		if strings.TrimSpace(w.SessionID) != sid && strings.TrimSpace(w.SessionKey) != sid {
			return false
		}
	}
	if aid := strings.TrimSpace(f.AgentID); aid != "" {
		if strings.TrimSpace(w.AgentID) != aid {
			return false
		}
	}
	if f.PipelineID > 0 && w.PipelineID != f.PipelineID {
		return false
	}
	return true
}

// SetSessionNotifier wires a SessionNotifier onto the GitLab CI service/plugin so watched
// pipelines automatically wake up and notify the target session upon reaching a terminal state.
func (s *Service) SetSessionNotifier(notifier SessionNotifier) {
	if s == nil {
		return
	}
	if s.watcher != nil {
		s.watcher.SetSessionNotifier(notifier)
	}
}

// SetSessionNotifierFunc wires a plain callback function as the SessionNotifier.
func (s *Service) SetSessionNotifierFunc(fn func(ctx context.Context, sessionKey, text string) error) {
	if fn == nil {
		s.SetSessionNotifier(nil)
		return
	}
	s.SetSessionNotifier(SessionNotifierFunc(fn))
}

// WatchManager exposes the underlying PipelineWatchManager for inspection or lifecycle management.
func (s *Service) WatchManager() *PipelineWatchManager {
	if s == nil {
		return nil
	}
	return s.watcher
}

// StartWatch registers a terminal-state auto-watch for a GitLab CI pipeline.
func (s *Service) StartWatch(ctx context.Context, req WatchPipelineRequest) (*WatchStartResponse, error) {
	return s.watcher.Start(ctx, req)
}

// ListWatches returns active and recently completed pipeline watches matching filter.
func (s *Service) ListWatches(filter WatchFilter) WatchListResponse {
	return s.watcher.List(filter)
}

// CancelWatch cancels an active pipeline watch by ID.
func (s *Service) CancelWatch(watchID string) (*PipelineWatch, error) {
	return s.watcher.Cancel(watchID)
}

// CancelWatchesByFilter cancels active pipeline watches matching filter.
func (s *Service) CancelWatchesByFilter(filter WatchFilter) ([]PipelineWatch, error) {
	return s.watcher.CancelByFilter(filter)
}
