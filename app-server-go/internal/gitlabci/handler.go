package gitlabci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const (
	repoCacheFreshTTL          = 15 * time.Second
	repoCacheStaleTTL          = 3 * time.Minute
	pipelinesCacheIdleFreshTTL = 10 * time.Second
	pipelinesCacheLiveFreshTTL = 4 * time.Second
	pipelinesCacheStaleTTL     = 5 * time.Minute
	pipelinesCacheErrorTTL     = 30 * time.Minute
	pipelinesRefreshTimeout    = 15 * time.Second
)

type cachedRepoInfo struct {
	repo       *RepoInfo
	freshUntil time.Time
	staleUntil time.Time
}

type cachedPipelinesResponse struct {
	resp       *PipelinesResponse
	freshUntil time.Time
	staleUntil time.Time
	errorUntil time.Time
}

type pipelinesFlight struct {
	done chan struct{}
	resp *PipelinesResponse
	err  error
}

// Service provides self-hosted & cloud GitLab CI integration over HTTP and Agent API.
type Service struct {
	options        Options
	registry       *Registry
	defaultClient  *http.Client
	insecureClient *http.Client
	commitCacheMu  sync.RWMutex
	commitCache    map[string]commitMeta
	repoCacheMu    sync.RWMutex
	repoCache      map[string]cachedRepoInfo
	pipeCacheMu    sync.Mutex
	pipeCache      map[string]cachedPipelinesResponse
	pipeFlights    map[string]*pipelinesFlight
	pipeCacheEpoch   uint64
	watcher          *PipelineWatchManager
	enabledMu        sync.RWMutex
	disabledExplicit *bool
}

func NewService(options Options) *Service {
	stdClient, insecureClient := newDefaultHTTPClients()
	svc := &Service{
		options:        options,
		registry:       NewRegistry(options.Store),
		defaultClient:  stdClient,
		insecureClient: insecureClient,
		commitCache:    map[string]commitMeta{},
		repoCache:      map[string]cachedRepoInfo{},
		pipeCache:      map[string]cachedPipelinesResponse{},
		pipeFlights:    map[string]*pipelinesFlight{},
	}
	svc.watcher = NewPipelineWatchManager(svc, options.Context, options.SessionNotifier)
	return svc
}

// Matches reports whether method + path belong to /api/v1/gitlab/*.
func Matches(method, reqPath string) bool {
	clean := strings.TrimRight(reqPath, "/")
	if !strings.HasPrefix(clean, BasePath+"/") {
		return false
	}
	rest := strings.TrimPrefix(clean, BasePath+"/")
	parts := strings.Split(rest, "/")
	switch len(parts) {
	case 1:
		switch parts[0] {
		case "instances":
			return method == http.MethodGet || method == http.MethodPost
		case "pipelines":
			return method == http.MethodGet
		case "watch":
			return method == http.MethodGet || method == http.MethodPost || method == http.MethodDelete
		}
	case 2:
		switch parts[0] {
		case "instances":
			if parts[1] == "test" {
				return method == http.MethodPost
			}
			return method == http.MethodPatch || method == http.MethodDelete
		case "pipelines":
			return method == http.MethodGet
		case "watch":
			return method == http.MethodGet || method == http.MethodDelete
		}
	case 3:
		switch parts[0] {
		case "pipelines":
			return method == http.MethodPost && (parts[2] == "retry" || parts[2] == "cancel")
		case "jobs":
			if parts[2] == "trace" {
				return method == http.MethodGet
			}
			return method == http.MethodPost && (parts[2] == "retry" || parts[2] == "play")
		}
	}
	return false
}

func (s *Service) isPluginEnabled(ctx context.Context) bool {
	if s == nil {
		return false
	}
	if s.options.IsEnabled != nil {
		return s.options.IsEnabled(ctx)
	}
	s.enabledMu.RLock()
	override := s.disabledExplicit
	s.enabledMu.RUnlock()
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

func writePluginDisabledError(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusForbidden, map[string]any{
		"detail":    "插件已停用",
		"plugin_id": PluginID,
	})
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.options.Authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.options.Authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	if !s.isPluginEnabled(r.Context()) {
		writePluginDisabledError(w)
		return
	}
	s.serveRoutes(w, r, strings.TrimRight(r.URL.Path, "/"))
}

// serveRoutes dispatches /api/v1/gitlab/* routes after authentication has already been verified.
func (s *Service) serveRoutes(w http.ResponseWriter, r *http.Request, clean string) {
	rest := strings.TrimPrefix(clean, BasePath+"/")
	parts := strings.Split(rest, "/")

	switch len(parts) {
	case 1:
		switch parts[0] {
		case "instances":
			if r.Method == http.MethodGet {
				s.handleListInstances(w, r)
				return
			}
			if r.Method == http.MethodPost {
				s.handleCreateInstance(w, r)
				return
			}
		case "pipelines":
			s.handleListPipelines(w, r)
			return
		case "watch":
			switch r.Method {
			case http.MethodGet:
				s.handleListWatches(w, r)
				return
			case http.MethodPost:
				s.handleStartWatch(w, r)
				return
			case http.MethodDelete:
				s.handleDeleteWatchByQuery(w, r)
				return
			}
		}
	case 2:
		switch parts[0] {
		case "instances":
			if parts[1] == "test" && r.Method == http.MethodPost {
				s.handleTestInstance(w, r)
				return
			}
			id, _ := url.PathUnescape(parts[1])
			if r.Method == http.MethodPatch {
				s.handleUpdateInstance(w, r, id)
				return
			}
			if r.Method == http.MethodDelete {
				s.handleDeleteInstance(w, r, id)
				return
			}
		case "pipelines":
			pid, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil || pid <= 0 {
				writeJSONError(w, http.StatusBadRequest, "无效的 pipeline_id")
				return
			}
			s.handleGetPipeline(w, r, pid)
			return
		case "watch":
			id, _ := url.PathUnescape(parts[1])
			if r.Method == http.MethodGet {
				s.handleGetWatch(w, r, id)
				return
			}
			if r.Method == http.MethodDelete {
				s.handleDeleteWatch(w, r, id)
				return
			}
		}
	case 3:
		switch parts[0] {
		case "pipelines":
			pid, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil || pid <= 0 {
				writeJSONError(w, http.StatusBadRequest, "无效的 pipeline_id")
				return
			}
			s.handlePipelineAction(w, r, pid, parts[2])
			return
		case "jobs":
			jid, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil || jid <= 0 {
				writeJSONError(w, http.StatusBadRequest, "无效的 job_id")
				return
			}
			if parts[2] == "trace" {
				s.handleJobTrace(w, r, jid)
				return
			}
			s.handleJobAction(w, r, jid, parts[2])
			return
		}
	}
	writeJSONError(w, http.StatusNotFound, "Not Found")
}

// ResolveTarget resolves the matching GitLab instance and repository info for a workspace or explicit project.
func (s *Service) ResolveTarget(ctx context.Context, target QueryTarget) (*Instance, *RepoInfo, bool, string, error) {
	var repo *RepoInfo
	if strings.TrimSpace(target.Workspace) != "" {
		detected, err := s.DetectWorkspaceRepo(ctx, target.Workspace, target.ConnectionID, target.SessionID)
		if err == nil && detected != nil {
			repo = detected
		}
	}

	explicitProject := cleanProjectPath(target.ProjectPath)
	if explicitProject != "" {
		if repo == nil {
			repo = &RepoInfo{ProjectPath: explicitProject}
		} else {
			repo.ProjectPath = explicitProject
		}
	}

	// Explicit instance ID or name overrides host auto-matching.
	if strings.TrimSpace(target.InstanceID) != "" {
		inst, err := s.registry.Find(ctx, target.InstanceID)
		if err != nil {
			return nil, repo, true, err.Error(), err
		}
		if repo == nil || repo.ProjectPath == "" {
			return inst, repo, true, "未指定或检测到 GitLab 项目路径（project_path）", nil
		}
		return inst, repo, true, "", nil
	}

	if repo != nil && repo.Host != "" {
		inst, hasAny, err := s.registry.MatchForHost(ctx, repo.Host, repo.Port)
		if err != nil {
			return nil, repo, hasAny, err.Error(), err
		}
		if !hasAny {
			return nil, repo, false, "尚未配置 GitLab 实例", nil
		}
		if inst == nil {
			return nil, repo, true, fmt.Sprintf("未找到与仓库主机 %s 匹配的 GitLab 实例配置", repo.Host), nil
		}
		return inst, repo, true, "", nil
	}

	// Explicit project without workspace remote -> use default configured instance.
	if repo != nil && repo.ProjectPath != "" {
		inst, hasAny, err := s.registry.DefaultInstance(ctx)
		if err != nil {
			return nil, repo, hasAny, err.Error(), err
		}
		if inst == nil {
			return nil, repo, false, "尚未配置 GitLab 实例", nil
		}
		return inst, repo, true, "", nil
	}

	_, hasAny, err := s.registry.DefaultInstance(ctx)
	if err != nil {
		return nil, nil, false, err.Error(), err
	}
	if !hasAny {
		return nil, nil, false, "尚未配置 GitLab 实例", nil
	}
	return nil, nil, true, "当前工作区未检测到 Git 远程仓库地址", nil
}

func (s *Service) invalidatePipelinesCache() {
	s.pipeCacheMu.Lock()
	s.pipeCache = map[string]cachedPipelinesResponse{}
	s.pipeCacheEpoch++
	s.pipeCacheMu.Unlock()
}

func pipelinesCacheKey(target QueryTarget) string {
	limit := target.Limit
	if limit <= 0 {
		limit = 10
	}
	return strings.Join([]string{
		strings.TrimSpace(target.Workspace),
		strings.TrimSpace(target.ConnectionID),
		strings.TrimSpace(target.SessionID),
		strings.TrimSpace(target.InstanceID),
		cleanProjectPath(target.ProjectPath),
		strings.TrimSpace(target.Ref),
		strings.TrimSpace(target.SHA),
		strconv.Itoa(limit),
	}, "\x00")
}

func isTransientPipelineError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) {
		return false
	}
	return true
}

func (s *Service) queryPipelinesUncached(ctx context.Context, target QueryTarget) (*PipelinesResponse, error) {
	inst, repo, configured, reason, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	if inst == nil || repo == nil || repo.ProjectPath == "" {
		return &PipelinesResponse{
			Configured: configured,
			Matched:    false,
			Reason:     reason,
			Repo:       repo,
			Pipelines:  []PipelineSummary{},
		}, nil
	}

	limit := target.Limit
	if limit <= 0 {
		limit = 10
	}
	refFilter := strings.TrimSpace(target.Ref)
	shaFilter := strings.TrimSpace(target.SHA)

	pipelines, err := s.fetchPipelines(ctx, *inst, repo.ProjectPath, refFilter, shaFilter, limit, repo.HeadSHA, repo.Branch)
	if err != nil {
		return nil, err
	}

	latest := pickLatestPipeline(pipelines)

	pub := inst.ToPublic()
	return &PipelinesResponse{
		Configured:     true,
		Matched:        true,
		Repo:           repo,
		Instance:       &pub,
		LatestPipeline: latest,
		Pipelines:      pipelines,
	}, nil
}

func (s *Service) runPipelinesFlight(cacheKey string, epoch uint64, target QueryTarget, flight *pipelinesFlight) {
	runCtx, cancel := context.WithTimeout(context.Background(), pipelinesRefreshTimeout)
	defer cancel()
	resp, err := s.queryPipelinesUncached(runCtx, target)
	completedAt := time.Now()

	s.pipeCacheMu.Lock()
	if err == nil && resp != nil && epoch == s.pipeCacheEpoch {
		if s.pipeCache == nil {
			s.pipeCache = map[string]cachedPipelinesResponse{}
		}
		if len(s.pipeCache) >= 64 {
			for k, v := range s.pipeCache {
				if !completedAt.Before(v.errorUntil) {
					delete(s.pipeCache, k)
				}
			}
		}
		freshTTL := pipelinesCacheIdleFreshTTL
		if resp.LatestPipeline != nil && isActivePipelineStatus(resp.LatestPipeline.Status) {
			freshTTL = pipelinesCacheLiveFreshTTL
		}
		s.pipeCache[cacheKey] = cachedPipelinesResponse{
			resp:       resp,
			freshUntil: completedAt.Add(freshTTL),
			staleUntil: completedAt.Add(pipelinesCacheStaleTTL),
			errorUntil: completedAt.Add(pipelinesCacheErrorTTL),
		}
	}
	flight.resp = resp
	flight.err = err
	if s.pipeFlights[cacheKey] == flight {
		delete(s.pipeFlights, cacheKey)
	}
	close(flight.done)
	s.pipeCacheMu.Unlock()
}

// QueryPipelines returns recent GitLab CI pipelines and picks the best matching latest pipeline.
func (s *Service) QueryPipelines(ctx context.Context, target QueryTarget) (*PipelinesResponse, error) {
	cacheKey := pipelinesCacheKey(target)
	now := time.Now()

	s.pipeCacheMu.Lock()
	cached, hasCached := s.pipeCache[cacheKey]
	if hasCached && cached.resp != nil && now.Before(cached.staleUntil) {
		isFresh := now.Before(cached.freshUntil)
		epoch := s.pipeCacheEpoch
		var bgFlight *pipelinesFlight
		if !isFresh {
			if s.pipeFlights == nil {
				s.pipeFlights = map[string]*pipelinesFlight{}
			}
			if _, running := s.pipeFlights[cacheKey]; !running {
				bgFlight = &pipelinesFlight{done: make(chan struct{})}
				s.pipeFlights[cacheKey] = bgFlight
			}
		}
		resp := cached.resp
		s.pipeCacheMu.Unlock()
		if bgFlight != nil {
			go s.runPipelinesFlight(cacheKey, epoch, target, bgFlight)
		}
		return resp, nil
	}
	if s.pipeFlights == nil {
		s.pipeFlights = map[string]*pipelinesFlight{}
	}
	if existing, ok := s.pipeFlights[cacheKey]; ok {
		s.pipeCacheMu.Unlock()
		select {
		case <-existing.done:
			if existing.err != nil && hasCached && cached.resp != nil && now.Before(cached.errorUntil) && isTransientPipelineError(existing.err) {
				return cached.resp, nil
			}
			return existing.resp, existing.err
		case <-ctx.Done():
			if hasCached && cached.resp != nil && now.Before(cached.errorUntil) {
				return cached.resp, nil
			}
			return nil, ctx.Err()
		}
	}
	flight := &pipelinesFlight{done: make(chan struct{})}
	s.pipeFlights[cacheKey] = flight
	epoch := s.pipeCacheEpoch
	s.pipeCacheMu.Unlock()

	go s.runPipelinesFlight(cacheKey, epoch, target, flight)

	select {
	case <-flight.done:
		if flight.err != nil && hasCached && cached.resp != nil && now.Before(cached.errorUntil) && isTransientPipelineError(flight.err) {
			return cached.resp, nil
		}
		return flight.resp, flight.err
	case <-ctx.Done():
		if hasCached && cached.resp != nil && now.Before(cached.errorUntil) {
			return cached.resp, nil
		}
		return nil, ctx.Err()
	}
}

// pickLatestPipeline selects the newest relevant pipeline from GitLab's newest-first list:
//  1. Newest pipeline matching the current branch (MatchesBranch), so the pill stays fresh
//     even when local HEAD lags behind origin/<branch> (e.g., isolated worktree or teammate push).
//  2. Newest pipeline matching local HEAD SHA (MatchesHead), covering detached HEAD, tags,
//     and MR-only pipelines whose ref differs from the local branch name.
//  3. Newest pipeline overall in the repository.
func pickLatestPipeline(pipelines []PipelineSummary) *PipelineSummary {
	for i := range pipelines {
		if pipelines[i].MatchesBranch {
			cp := pipelines[i]
			return &cp
		}
	}
	for i := range pipelines {
		if pipelines[i].MatchesHead {
			cp := pipelines[i]
			return &cp
		}
	}
	if len(pipelines) > 0 {
		cp := pipelines[0]
		return &cp
	}
	return nil
}

// QueryPipelineDetail returns a pipeline's stage and job breakdown. When pipelineID <= 0, inspects the latest pipeline.
func (s *Service) QueryPipelineDetail(ctx context.Context, target QueryTarget, pipelineID int64) (*PipelineDetailResponse, error) {
	inst, repo, _, reason, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	if inst == nil || repo == nil || repo.ProjectPath == "" {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, nonEmpty(reason, "未匹配到 GitLab 项目"))
	}

	if pipelineID <= 0 {
		list, listErr := s.QueryPipelines(ctx, target)
		if listErr != nil {
			return nil, listErr
		}
		if list.LatestPipeline == nil {
			return nil, fmt.Errorf("%w: 项目 %s 暂无 CI 流水线记录", ErrNotFound, repo.ProjectPath)
		}
		pipelineID = list.LatestPipeline.ID
	}

	summary, stages, jobs, err := s.fetchPipelineDetail(ctx, *inst, repo.ProjectPath, pipelineID, repo.HeadSHA, repo.Branch)
	if err != nil {
		return nil, err
	}
	pub := inst.ToPublic()
	return &PipelineDetailResponse{
		Repo:     repo,
		Instance: &pub,
		Pipeline: *summary,
		Stages:   stages,
		Jobs:     jobs,
	}, nil
}

// QueryJobTrace reads the tail of a GitLab CI job's log.
func (s *Service) QueryJobTrace(ctx context.Context, target QueryTarget, jobID int64, tailLines int, stripANSI bool) (*JobTraceResponse, error) {
	if jobID <= 0 {
		return nil, fmt.Errorf("%w: job_id 必须为正整数", ErrInvalid)
	}
	inst, repo, _, reason, err := s.ResolveTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	if inst == nil || repo == nil || repo.ProjectPath == "" {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, nonEmpty(reason, "未匹配到 GitLab 项目"))
	}
	return s.fetchJobTrace(ctx, *inst, repo.ProjectPath, jobID, tailLines, stripANSI)
}

func (s *Service) handleListInstances(w http.ResponseWriter, r *http.Request) {
	items, err := s.registry.ListPublic(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleCreateInstance(w http.ResponseWriter, r *http.Request) {
	var req CreateInstanceRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	created, err := s.registry.Create(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidatePipelinesCache()
	writeJSON(w, http.StatusCreated, map[string]any{"instance": created.ToPublic()})
}

func (s *Service) handleUpdateInstance(w http.ResponseWriter, r *http.Request, id string) {
	var req UpdateInstanceRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	updated, err := s.registry.Update(r.Context(), id, req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidatePipelinesCache()
	writeJSON(w, http.StatusOK, map[string]any{"instance": updated.ToPublic()})
}

func (s *Service) handleDeleteInstance(w http.ResponseWriter, r *http.Request, id string) {
	removed, err := s.registry.Delete(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidatePipelinesCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": removed.ID})
}

func (s *Service) handleTestInstance(w http.ResponseWriter, r *http.Request) {
	var req TestInstanceRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	var inst Instance
	if strings.TrimSpace(req.InstanceID) != "" {
		found, err := s.registry.Find(r.Context(), req.InstanceID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		inst = *found
	}
	if strings.TrimSpace(req.BaseURL) != "" {
		norm, err := normalizeBaseURL(req.BaseURL)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		inst.BaseURL = norm
	}
	if strings.TrimSpace(req.Token) != "" {
		inst.Token = strings.TrimSpace(req.Token)
	}
	if req.InsecureSkipVerify != nil {
		inst.InsecureSkipVerify = *req.InsecureSkipVerify
	}
	if inst.BaseURL == "" {
		writeJSONError(w, http.StatusBadRequest, "请填写 GitLab 服务地址")
		return
	}
	if inst.Token == "" {
		writeJSONError(w, http.StatusBadRequest, "请填写 GitLab Personal Access Token")
		return
	}
	resp, err := s.TestConnection(r.Context(), inst)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func queryTargetFromRequest(r *http.Request) QueryTarget {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	return QueryTarget{
		Workspace:    q.Get("workspace"),
		ConnectionID: q.Get("connection_id"),
		SessionID:    q.Get("session_id"),
		InstanceID:   q.Get("instance_id"),
		ProjectPath:  q.Get("project"),
		Ref:          nonEmpty(q.Get("ref"), q.Get("branch")),
		SHA:          q.Get("sha"),
		Limit:        limit,
	}
}

func (s *Service) handleListPipelines(w http.ResponseWriter, r *http.Request) {
	resp, err := s.QueryPipelines(r.Context(), queryTargetFromRequest(r))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleGetPipeline(w http.ResponseWriter, r *http.Request, pipelineID int64) {
	resp, err := s.QueryPipelineDetail(r.Context(), queryTargetFromRequest(r), pipelineID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleJobTrace(w http.ResponseWriter, r *http.Request, jobID int64) {
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	resp, err := s.QueryJobTrace(r.Context(), queryTargetFromRequest(r), jobID, tail, true)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handlePipelineAction(w http.ResponseWriter, r *http.Request, pipelineID int64, action string) {
	target := queryTargetFromRequest(r)
	var body struct {
		Workspace    string `json:"workspace"`
		ConnectionID string `json:"connection_id"`
		SessionID    string `json:"session_id"`
		InstanceID   string `json:"instance_id"`
		Project      string `json:"project"`
	}
	if r.Body != nil {
		_ = decodeJSONBody(w, r, &body)
		if body.Workspace != "" {
			target.Workspace = body.Workspace
		}
		if body.ConnectionID != "" {
			target.ConnectionID = body.ConnectionID
		}
		if body.SessionID != "" {
			target.SessionID = body.SessionID
		}
		if body.InstanceID != "" {
			target.InstanceID = body.InstanceID
		}
		if body.Project != "" {
			target.ProjectPath = body.Project
		}
	}
	inst, repo, _, reason, err := s.ResolveTarget(r.Context(), target)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if inst == nil || repo == nil || repo.ProjectPath == "" {
		writeJSONError(w, http.StatusNotFound, nonEmpty(reason, "未匹配到 GitLab 项目"))
		return
	}
	summary, err := s.triggerPipelineAction(r.Context(), *inst, repo.ProjectPath, pipelineID, action)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidatePipelinesCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pipeline": summary})
}

func (s *Service) handleJobAction(w http.ResponseWriter, r *http.Request, jobID int64, action string) {
	target := queryTargetFromRequest(r)
	var body struct {
		Workspace    string `json:"workspace"`
		ConnectionID string `json:"connection_id"`
		SessionID    string `json:"session_id"`
		InstanceID   string `json:"instance_id"`
		Project      string `json:"project"`
	}
	if r.Body != nil {
		_ = decodeJSONBody(w, r, &body)
		if body.Workspace != "" {
			target.Workspace = body.Workspace
		}
		if body.ConnectionID != "" {
			target.ConnectionID = body.ConnectionID
		}
		if body.SessionID != "" {
			target.SessionID = body.SessionID
		}
		if body.InstanceID != "" {
			target.InstanceID = body.InstanceID
		}
		if body.Project != "" {
			target.ProjectPath = body.Project
		}
	}
	inst, repo, _, reason, err := s.ResolveTarget(r.Context(), target)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if inst == nil || repo == nil || repo.ProjectPath == "" {
		writeJSONError(w, http.StatusNotFound, nonEmpty(reason, "未匹配到 GitLab 项目"))
		return
	}
	summary, err := s.triggerJobAction(r.Context(), *inst, repo.ProjectPath, jobID, action)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidatePipelinesCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": summary})
}

func (s *Service) handleStartWatch(w http.ResponseWriter, r *http.Request) {
	var req WatchPipelineRequest
	if r.Body != nil {
		if err := decodeJSONBody(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
	}
	q := r.URL.Query()
	if strings.TrimSpace(req.Workspace) == "" {
		req.Workspace = q.Get("workspace")
	}
	if strings.TrimSpace(req.ConnectionID) == "" {
		req.ConnectionID = q.Get("connection_id")
	}
	if strings.TrimSpace(req.InstanceID) == "" {
		req.InstanceID = q.Get("instance_id")
	}
	if strings.TrimSpace(req.Project) == "" {
		req.Project = nonEmpty(q.Get("project"), q.Get("project_path"))
	}
	if strings.TrimSpace(req.Ref) == "" {
		req.Ref = nonEmpty(q.Get("ref"), q.Get("branch"))
	}
	if strings.TrimSpace(req.AgentID) == "" {
		req.AgentID = q.Get("agent_id")
	}
	if strings.TrimSpace(req.SessionID) == "" {
		req.SessionID = q.Get("session_id")
	}
	if strings.TrimSpace(req.SessionKey) == "" {
		req.SessionKey = q.Get("session_key")
	}
	if req.PipelineID <= 0 {
		if raw := strings.TrimSpace(q.Get("pipeline_id")); raw != "" {
			if pid, err := strconv.ParseInt(raw, 10, 64); err == nil && pid > 0 {
				req.PipelineID = pid
			}
		}
	}

	resp, err := s.StartWatch(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	status := http.StatusCreated
	if resp.Reused || resp.Watch.State != WatchStateWatching {
		status = http.StatusOK
	}
	writeJSON(w, status, resp)
}

func watchFilterFromRequest(r *http.Request) WatchFilter {
	q := r.URL.Query()
	pid, _ := strconv.ParseInt(strings.TrimSpace(q.Get("pipeline_id")), 10, 64)
	inc := parseTruthyQuery(q.Get("include_completed"))
	return WatchFilter{
		Workspace:        q.Get("workspace"),
		ConnectionID:     q.Get("connection_id"),
		SessionID:        q.Get("session_id"),
		AgentID:          q.Get("agent_id"),
		PipelineID:       pid,
		IncludeCompleted: inc,
	}
}

func parseTruthyQuery(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (s *Service) handleListWatches(w http.ResponseWriter, r *http.Request) {
	resp := s.ListWatches(watchFilterFromRequest(r))
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleGetWatch(w http.ResponseWriter, _ *http.Request, id string) {
	watch, ok := s.watcher.Get(id)
	if !ok {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("流水线监控 %q 不存在或已过期", id))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watch": watch})
}

func (s *Service) handleDeleteWatch(w http.ResponseWriter, _ *http.Request, id string) {
	canceled, err := s.CancelWatch(id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "watch": canceled})
}

func (s *Service) handleDeleteWatchByQuery(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if id := nonEmpty(q.Get("id"), q.Get("watch_id")); id != "" {
		s.handleDeleteWatch(w, r, id)
		return
	}
	canceled, err := s.CancelWatchesByFilter(watchFilterFromRequest(r))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	payload := map[string]any{
		"ok":       true,
		"canceled": canceled,
	}
	if len(canceled) > 0 {
		payload["watch"] = canceled[0]
	}
	writeJSON(w, http.StatusOK, payload)
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, out any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBodySize))
	return dec.Decode(out)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]any{"detail": detail})
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrConflict):
		writeJSONError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSONError(w, http.StatusBadGateway, err.Error())
	}
}
