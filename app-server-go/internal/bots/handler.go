package bots

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	botDocsCacheFreshTTL  = 60 * time.Second
	botDocsCacheStaleTTL  = 10 * time.Minute
	botDocsRefreshTimeout = 15 * time.Second
)

type cachedBotDocs struct {
	hasAgentsMD     bool
	agentsMDExcerpt string
	skills          []BotSkillSummary
	freshUntil      time.Time
	staleUntil      time.Time
}

type botDocsFlight struct {
	done chan struct{}
	docs cachedBotDocs
}

// Service owns Specialist Bot registry, workspace docs (AGENTS.md & .agents/skills),
// LLM optimization/distillation, unified job dispatch, and ephemeral Tailcat Bot sharing.
type Service struct {
	options     Options
	registry    *Registry
	httpClient  *http.Client
	shares      *botShareManager
	docsMu      sync.Mutex
	docsCache   map[string]cachedBotDocs
	docsFlights map[string]*botDocsFlight
}

// NewService creates a Bots Service (also implements http.Handler).
func NewService(options Options) *Service {
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	svc := &Service{
		options:    options,
		registry:   NewRegistry(options.Store),
		httpClient: client,
	}
	svc.shares = newBotShareManager(svc)
	return svc
}

// Matches reports whether method + path belong to the Bots REST API.
func Matches(method, reqPath string) bool {
	clean := strings.TrimRight(reqPath, "/")
	if clean == BasePath {
		return method == http.MethodGet || method == http.MethodPost
	}
	if !strings.HasPrefix(clean, BasePath+"/") {
		return false
	}
	rest := strings.TrimPrefix(clean, BasePath+"/")
	parts := strings.Split(rest, "/")
	switch len(parts) {
	case 1:
		switch parts[0] {
		case "optimize", "distill":
			return method == http.MethodPost
		case "shares":
			return method == http.MethodGet
		default:
			return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
		}
	case 2:
		if parts[0] == "tailcat" {
			return (parts[1] == "status" && method == http.MethodGet) || (parts[1] == "install" && method == http.MethodPost)
		}
		switch parts[1] {
		case "docs", "inbox":
			return method == http.MethodGet
		case "agents-md":
			return method == http.MethodPut
		case "invoke", "upload":
			return method == http.MethodPost
		case "share", "shares":
			return method == http.MethodGet || method == http.MethodPost || method == http.MethodDelete
		}
	case 3:
		if parts[1] == "skills" && parts[2] != "" {
			return method == http.MethodPut
		}
		if parts[1] == "inbox" && parts[2] == "upload" {
			return method == http.MethodPost
		}
		if (parts[1] == "share" || parts[1] == "shares") && parts[2] != "" {
			return method == http.MethodGet || method == http.MethodDelete
		}
	case 4:
		if parts[1] == "jobs" && parts[2] != "" && parts[3] == "deliverables" {
			return method == http.MethodGet
		}
	}
	return false
}

// ListProfiles returns raw persisted Bot profiles for internal services (e.g. Secret Broker authorization).
func (s *Service) ListProfiles(ctx context.Context) ([]BotProfile, error) {
	return s.registry.List(ctx)
}

// ListSummaries returns all Bots enriched with AGENTS.md, skills, and live session metrics.
func (s *Service) ListSummaries(ctx context.Context) ([]BotSummary, error) {
	profiles, err := s.registry.List(ctx)
	if err != nil {
		return nil, err
	}
	var allSessions []map[string]any
	if s.options.Store != nil {
		if loaded, listErr := s.options.Store.ListSessions(ctx, ""); listErr == nil {
			allSessions = loaded
		}
	}

	summaries := make([]BotSummary, len(profiles))
	if len(profiles) <= 1 {
		for i, bot := range profiles {
			summaries[i] = s.enrichProfile(ctx, bot, allSessions)
		}
	} else {
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		for i, bot := range profiles {
			wg.Add(1)
			go func(idx int, b BotProfile) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					summaries[idx] = s.enrichProfileWithoutDocs(b, allSessions)
					return
				}
				summaries[idx] = s.enrichProfile(ctx, b, allSessions)
			}(i, bot)
		}
		wg.Wait()
	}
	sort.SliceStable(summaries, func(i, j int) bool {
		if summaries[i].RunningCount != summaries[j].RunningCount {
			return summaries[i].RunningCount > summaries[j].RunningCount
		}
		return summaries[i].UpdatedAt > summaries[j].UpdatedAt
	})
	return summaries, nil
}

// GetSummary returns one enriched Bot by ID, slug, or name.
func (s *Service) GetSummary(ctx context.Context, ref string) (*BotSummary, error) {
	bot, err := s.registry.Find(ctx, ref)
	if err != nil {
		return nil, err
	}
	var allSessions []map[string]any
	if s.options.Store != nil {
		if loaded, listErr := s.options.Store.ListSessions(ctx, ""); listErr == nil {
			allSessions = loaded
		}
	}
	summary := s.enrichProfile(ctx, *bot, allSessions)
	return &summary, nil
}

func botDocsCacheKey(bot BotProfile) string {
	return bot.ID + "\x00" + NormalizeWorkspaceKey(bot.Workspace) + "\x00" + normalizeConnectionID(bot.ConnectionID)
}

// InvalidateDocsCache clears cached AGENTS.md and skills metadata for a Bot
// after external callers write files directly to the Bot's workspace.
func (s *Service) InvalidateDocsCache(botID string) {
	s.invalidateBotDocsCache(botID)
}

func (s *Service) invalidateBotDocsCache(botID string) {
	if strings.TrimSpace(botID) == "" {
		return
	}
	prefix := botID + "\x00"
	s.docsMu.Lock()
	for k := range s.docsCache {
		if strings.HasPrefix(k, prefix) {
			delete(s.docsCache, k)
		}
	}
	s.docsMu.Unlock()
}

func (s *Service) loadBotWorkspaceDocsDirect(ctx context.Context, bot BotProfile) cachedBotDocs {
	var out cachedBotDocs
	if s.options.Resolver == nil || strings.TrimSpace(bot.Workspace) == "" {
		return out
	}
	if _, content, exists, err := s.ReadAgentsMD(ctx, bot); err == nil && exists {
		out.hasAgentsMD = true
		out.agentsMDExcerpt = excerptAgentsMD(content)
	}
	if skills, err := s.ListSkills(ctx, bot, false); err == nil {
		out.skills = make([]BotSkillSummary, 0, len(skills))
		for _, sk := range skills {
			out.skills = append(out.skills, sk.BotSkillSummary)
		}
	}
	return out
}

func (s *Service) loadBotWorkspaceDocsCached(ctx context.Context, bot BotProfile) cachedBotDocs {
	if s.options.Resolver == nil || strings.TrimSpace(bot.Workspace) == "" {
		return cachedBotDocs{}
	}
	key := botDocsCacheKey(bot)
	now := time.Now()
	s.docsMu.Lock()
	cached, hasCached := s.docsCache[key]
	if hasCached && now.Before(cached.staleUntil) {
		isFresh := now.Before(cached.freshUntil)
		var bgFlight *botDocsFlight
		if !isFresh {
			if s.docsFlights == nil {
				s.docsFlights = make(map[string]*botDocsFlight)
			}
			if _, running := s.docsFlights[key]; !running {
				bgFlight = &botDocsFlight{done: make(chan struct{})}
				s.docsFlights[key] = bgFlight
			}
		}
		s.docsMu.Unlock()
		if bgFlight != nil {
			go s.runBotDocsFlight(key, bot, bgFlight)
		}
		return cached
	}
	if s.docsFlights == nil {
		s.docsFlights = make(map[string]*botDocsFlight)
	}
	if existing, ok := s.docsFlights[key]; ok {
		s.docsMu.Unlock()
		select {
		case <-existing.done:
			return existing.docs
		case <-ctx.Done():
			return cached
		}
	}
	flight := &botDocsFlight{done: make(chan struct{})}
	s.docsFlights[key] = flight
	s.docsMu.Unlock()

	go s.runBotDocsFlight(key, bot, flight)

	select {
	case <-flight.done:
		return flight.docs
	case <-ctx.Done():
		return cached
	}
}

func (s *Service) runBotDocsFlight(key string, bot BotProfile, flight *botDocsFlight) {
	runCtx, cancel := context.WithTimeout(context.Background(), botDocsRefreshTimeout)
	defer cancel()
	docs := s.loadBotWorkspaceDocsDirect(runCtx, bot)
	completedAt := time.Now()
	docs.freshUntil = completedAt.Add(botDocsCacheFreshTTL)
	docs.staleUntil = completedAt.Add(botDocsCacheStaleTTL)

	s.docsMu.Lock()
	if s.docsCache == nil {
		s.docsCache = make(map[string]cachedBotDocs)
	}
	s.docsCache[key] = docs
	flight.docs = docs
	if s.docsFlights[key] == flight {
		delete(s.docsFlights, key)
	}
	close(flight.done)
	s.docsMu.Unlock()
}

func (s *Service) enrichProfileWithoutDocs(bot BotProfile, allSessions []map[string]any) BotSummary {
	shareBriefs := s.shares.getBriefs(bot.ID)
	summary := BotSummary{
		BotProfile:       bot,
		Skills:           []BotSkillSummary{},
		ActiveShares:     shareBriefs,
		ActiveShareCount: len(shareBriefs),
	}
	if len(shareBriefs) > 0 {
		latest := shareBriefs[0]
		summary.ActiveShare = &latest
	}
	botWSKey := NormalizeWorkspaceKey(bot.Workspace)
	botConn := normalizeConnectionID(bot.ConnectionID)
	for _, sess := range allSessions {
		ws, _ := sess["workspace"].(string)
		if NormalizeWorkspaceKey(ws) != botWSKey {
			continue
		}
		sessConn, _ := sess["connection_id"].(string)
		if normalizeConnectionID(sessConn) != botConn {
			continue
		}
		if archived, _ := sess["archived"].(bool); archived {
			summary.ArchivedSessionCount++
			continue
		}
		summary.SessionCount++
		status, _ := sess["status"].(string)
		if status == "running" || status == "waiting_approval" {
			summary.RunningCount++
		}
		updatedAt, _ := sess["updated_at"].(string)
		if updatedAt > summary.LastActiveAt {
			summary.LastActiveAt = updatedAt
		}
	}
	return summary
}

func (s *Service) enrichProfile(ctx context.Context, bot BotProfile, allSessions []map[string]any) BotSummary {
	summary := s.enrichProfileWithoutDocs(bot, allSessions)
	if s.options.Resolver != nil && strings.TrimSpace(bot.Workspace) != "" {
		docs := s.loadBotWorkspaceDocsCached(ctx, bot)
		summary.HasAgentsMD = docs.hasAgentsMD
		summary.AgentsMDExcerpt = docs.agentsMDExcerpt
		if len(docs.skills) > 0 {
			summary.Skills = append([]BotSkillSummary(nil), docs.skills...)
		}
	}
	return summary
}

// ListForAgentAPI returns a compact Bot catalog tailored for astrorder-agent bots list.
func (s *Service) ListForAgentAPI(ctx context.Context) (map[string]any, error) {
	summaries, err := s.ListSummaries(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(summaries))
	for _, b := range summaries {
		skillNames := make([]string, 0, len(b.Skills))
		for _, sk := range b.Skills {
			skillNames = append(skillNames, sk.Slug)
		}
		items = append(items, map[string]any{
			"id":                    b.ID,
			"slug":                  b.Slug,
			"name":                  b.Name,
			"description":           b.Description,
			"workspace":             b.Workspace,
			"connection_id":         nonEmpty(b.ConnectionID, "local"),
			"default_agent_id":      b.DefaultAgentID,
			"default_provider":      b.DefaultProvider,
			"default_model":         b.DefaultModel,
			"default_effort":        b.DefaultEffort,
			"agent_configs":         b.NormalizedAgentConfigs(),
			"default_approval_mode": nonEmpty(b.DefaultApprovalMode, ApprovalModeFullAccess),
			"auto_archive_days":     b.EffectiveAutoArchiveDays(),
			"tags":                  b.Tags,
			"has_agents_md":         b.HasAgentsMD,
			"skills":                skillNames,
			"running_count":         b.RunningCount,
		})
	}
	return map[string]any{"items": items}, nil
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

	clean := strings.TrimRight(r.URL.Path, "/")
	if clean == BasePath {
		switch r.Method {
		case http.MethodGet:
			s.handleList(w, r)
		case http.MethodPost:
			s.handleCreate(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
		return
	}

	rest := strings.TrimPrefix(clean, BasePath+"/")
	parts := strings.Split(rest, "/")
	if len(parts) == 1 {
		if parts[0] == "optimize" && r.Method == http.MethodPost {
			s.handleOptimize(w, r)
			return
		}
		if parts[0] == "distill" && r.Method == http.MethodPost {
			s.handleDistill(w, r)
			return
		}
		if parts[0] == "shares" && r.Method == http.MethodGet {
			s.handleListShares(w, r)
			return
		}
		id, _ := url.PathUnescape(parts[0])
		switch r.Method {
		case http.MethodGet:
			s.handleGet(w, r, id)
		case http.MethodPatch:
			s.handleUpdate(w, r, id)
		case http.MethodDelete:
			s.handleDelete(w, r, id)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
		return
	}

	if len(parts) == 2 && parts[0] == "tailcat" {
		switch {
		case parts[1] == "status" && r.Method == http.MethodGet:
			s.handleTailcatStatus(w, r)
		case parts[1] == "install" && r.Method == http.MethodPost:
			s.handleTailcatInstall(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
		return
	}

	id, _ := url.PathUnescape(parts[0])
	if len(parts) == 2 {
		switch parts[1] {
		case "docs":
			s.handleGetDocs(w, r, id)
		case "inbox":
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
				return
			}
			s.handleListInbox(w, r, id)
		case "agents-md":
			s.handlePutAgentsMD(w, r, id)
		case "invoke":
			s.handleInvoke(w, r, id)
		case "upload":
			s.handleUpload(w, r, id)
		case "share", "shares":
			s.handleBotShare(w, r, id)
		default:
			writeJSONError(w, http.StatusNotFound, "Not Found")
		}
		return
	}

	if len(parts) == 3 && parts[1] == "skills" {
		skillSlug, _ := url.PathUnescape(parts[2])
		s.handlePutSkill(w, r, id, skillSlug)
		return
	}
	if len(parts) == 3 && parts[1] == "inbox" && parts[2] == "upload" {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleInboxUpload(w, r, id)
		return
	}
	if len(parts) == 3 && (parts[1] == "share" || parts[1] == "shares") {
		shareID, _ := url.PathUnescape(parts[2])
		s.handleBotShareItem(w, r, id, shareID)
		return
	}
	if len(parts) == 4 && parts[1] == "jobs" && parts[2] != "" && parts[3] == "deliverables" {
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		jobID, _ := url.PathUnescape(parts[2])
		s.handleJobDeliverables(w, r, id, jobID)
		return
	}

	writeJSONError(w, http.StatusNotFound, "Not Found")
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	items, err := s.ListSummaries(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// CreateBot registers a Bot and optionally initializes its workspace AGENTS.md and SKILL.md.
func (s *Service) CreateBot(ctx context.Context, req CreateBotRequest) (*BotSummary, []string, error) {
	bot, err := s.registry.Create(ctx, req)
	if err != nil {
		return nil, nil, err
	}

	warnings := []string{}
	if req.WriteAgentsMD && strings.TrimSpace(req.AgentsMD) != "" {
		if _, writeErr := s.WriteAgentsMD(ctx, *bot, req.AgentsMD); writeErr != nil {
			warnings = append(warnings, "写入 AGENTS.md 失败: "+writeErr.Error())
		}
	}
	if req.WriteSkill && strings.TrimSpace(req.SkillMD) != "" {
		slug := nonEmpty(NormalizeSlug(req.SkillSlug), bot.Slug+"-workflow")
		if _, writeErr := s.WriteSkill(ctx, *bot, slug, req.SkillMD); writeErr != nil {
			warnings = append(warnings, "写入 Skill 失败: "+writeErr.Error())
		}
	}

	s.invalidateBotDocsCache(bot.ID)
	summary, sumErr := s.GetSummary(ctx, bot.ID)
	if sumErr != nil {
		fallback := BotSummary{BotProfile: *bot, Skills: []BotSkillSummary{}}
		return &fallback, warnings, nil
	}
	return summary, warnings, nil
}

func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req CreateBotRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	summary, warnings, err := s.CreateBot(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	resp := map[string]any{"bot": summary}
	if len(warnings) > 0 {
		resp["warnings"] = warnings
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Service) handleGet(w http.ResponseWriter, r *http.Request, id string) {
	summary, err := s.GetSummary(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bot": summary})
}

func (s *Service) handleUpdate(w http.ResponseWriter, r *http.Request, id string) {
	var req UpdateBotRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	bot, err := s.registry.Update(r.Context(), id, req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidateBotDocsCache(bot.ID)
	summary, err := s.GetSummary(r.Context(), bot.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"bot": bot})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bot": summary})
}

func (s *Service) handleDelete(w http.ResponseWriter, r *http.Request, id string) {
	removed, err := s.registry.Delete(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidateBotDocsCache(removed.ID)
	s.shares.stopByBot(removed.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"deleted": removed.ID,
		"message": "已取消 Bot 注册，工作区内的 AGENTS.md 与 Skills 文件均已保留。",
	})
}

func (s *Service) handleTailcatStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"tailcat": s.TailcatStatus(r.Context()),
		"shares":  s.ListShares(r.Context()),
	})
}

func (s *Service) handleTailcatInstall(w http.ResponseWriter, r *http.Request) {
	status, err := s.InstallTailcat(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"tailcat": status,
	})
}

func (s *Service) handleListShares(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.ListShares(r.Context()),
	})
}

func (s *Service) handleBotShare(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		views, err := s.ListBotShares(r.Context(), id)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		var latest *BotShareView
		if len(views) > 0 {
			cp := views[0]
			latest = &cp
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"shares":  views,
			"share":   latest,
			"tailcat": s.TailcatStatus(r.Context()),
		})
	case http.MethodPost:
		var req StartShareRequest
		if r.Body != nil && r.ContentLength != 0 {
			if err := decodeJSONBody(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
				writeJSONError(w, http.StatusBadRequest, "无效的分享配置 JSON")
				return
			}
		}
		view, err := s.StartShare(r.Context(), id, req)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		views, _ := s.ListBotShares(r.Context(), id)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"share":  view,
			"shares": views,
		})
	case http.MethodDelete:
		if shareID := strings.TrimSpace(r.URL.Query().Get("share_id")); shareID != "" {
			stopped, err := s.StopShareByID(r.Context(), id, shareID)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":       true,
				"stopped":  stopped,
				"share_id": shareID,
			})
			return
		}
		stoppedCount, err := s.StopShare(r.Context(), id)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"stopped":       stoppedCount > 0,
			"stopped_count": stoppedCount,
		})
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
	}
}

func (s *Service) handleBotShareItem(w http.ResponseWriter, r *http.Request, id, shareID string) {
	switch r.Method {
	case http.MethodGet:
		view, err := s.GetShareByID(r.Context(), id, shareID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"share": view,
		})
	case http.MethodDelete:
		stopped, err := s.StopShareByID(r.Context(), id, shareID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"stopped":  stopped,
			"share_id": shareID,
		})
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
	}
}

func (s *Service) handleGetDocs(w http.ResponseWriter, r *http.Request, id string) {
	bot, err := s.registry.Find(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	agentsPath, agentsMD, exists, err := s.ReadAgentsMD(r.Context(), *bot)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	skills, err := s.ListSkills(r.Context(), *bot, true)
	if err != nil {
		skills = []BotSkillDoc{}
	}
	writeJSON(w, http.StatusOK, BotDocsResponse{
		Bot:              *bot,
		AgentsMDPath:     agentsPath,
		AgentsMDExists:   exists,
		AgentsMD:         agentsMD,
		Skills:           skills,
		ReferencedSkills: extractReferencedExternalSkills(agentsMD, skills),
	})
}

func (s *Service) handlePutAgentsMD(w http.ResponseWriter, r *http.Request, id string) {
	bot, err := s.registry.Find(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	var req SaveAgentsMDRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	filePath, err := s.WriteAgentsMD(r.Context(), *bot, req.Content)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidateBotDocsCache(bot.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"path":    filePath,
		"content": req.Content,
	})
}

func (s *Service) handlePutSkill(w http.ResponseWriter, r *http.Request, id, skillSlug string) {
	bot, err := s.registry.Find(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	var req SaveSkillRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	doc, err := s.WriteSkill(r.Context(), *bot, skillSlug, req.Content)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.invalidateBotDocsCache(bot.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"skill": doc,
	})
}

func (s *Service) handleOptimize(w http.ResponseWriter, r *http.Request) {
	var req OptimizeRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	resp, err := s.Optimize(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleDistill(w http.ResponseWriter, r *http.Request) {
	var req DistillRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	resp, err := s.Distill(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleInvoke(w http.ResponseWriter, r *http.Request, id string) {
	var req InvokeRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
		return
	}
	req.Bot = id
	resp, err := s.Invoke(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleUpload(w http.ResponseWriter, r *http.Request, id string) {
	bot, err := s.registry.Find(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	const maxUploadTotalBytes = 64 << 20 // 64 MiB
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadTotalBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeJSONError(w, http.StatusBadRequest, "解析上传文件失败（单次总大小上限 64MB）: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	var inputs []UploadInput
	if r.MultipartForm != nil {
		for _, fieldName := range []string{"files", "file"} {
			for _, fh := range r.MultipartForm.File[fieldName] {
				f, openErr := fh.Open()
				if openErr != nil {
					writeJSONError(w, http.StatusBadRequest, "读取上传文件失败: "+openErr.Error())
					return
				}
				data, readErr := readBoundedAttachment(f, maxUploadTotalBytes)
				_ = f.Close()
				if readErr != nil {
					writeJSONError(w, http.StatusBadRequest, "上传文件超过限制: "+readErr.Error())
					return
				}
				inputs = append(inputs, UploadInput{Name: fh.Filename, Data: data})
			}
		}
	}
	uploaded, err := s.StageUploadedFilesToInbox(r.Context(), *bot, inputs)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"files": uploaded,
	})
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
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	}
}
