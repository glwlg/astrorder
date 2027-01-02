package noosphere

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/jsoncodec"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

type Authorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

type EventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

const (
	defaultAutoAssimilateInterval     = 4 * time.Hour
	defaultAutoAssimilateInitialDelay = 2 * time.Minute
)

type Options struct {
	Store                      *store.Store
	Resolver                   *targetfs.Resolver
	DataDir                    string
	Authorizer                 Authorizer
	Publisher                  EventPublisher
	Subscriber                 EventSubscriber
	OnProactiveNotice          ProactiveNoticeCallback
	MessageReader              SessionMessageReader
	HTTPClient                 *http.Client
	Logger                     *slog.Logger
	Now                        func() time.Time
	IsEnabled                  func(context.Context) bool
	AutoAssimilateInterval     time.Duration
	AutoAssimilateInitialDelay time.Duration
}

type Handler struct {
	repo              *Repository
	store             *store.Store
	auth              Authorizer
	publisher         EventPublisher
	subscriber        EventSubscriber
	onProactiveNotice ProactiveNoticeCallback
	imSender          IMBridgeSender
	warRoomDelegator  WarRoomDelegator
	scheduleRunner    func(ctx context.Context, scheduleID string) (map[string]any, error)
	sessionMover      func(ctx context.Context, agentID, sessionID, workspace string) (map[string]any, error)
	httpClient        *http.Client
	logger            *slog.Logger
	isEnabledFn       func(context.Context) bool
	autoInterval      time.Duration
	initialDelay      time.Duration

	selfSubmit      func(context.Context, map[string]any) (map[string]any, error)
	selfMu          sync.Mutex
	selfVoiceActive func() bool
	turnBase        int
	turnCancel      context.CancelFunc

	bgMu     sync.Mutex
	bgCancel context.CancelFunc
	bgDone   chan struct{}

	overviewMu      sync.Mutex
	overviewCache   map[string]cachedOverviewEntry
	overviewFlights map[string]*overviewFlightCall
	overviewEpoch   uint64

	sayDoMu      sync.Mutex
	sayDoCache   map[string]cachedSayDoEntry
	sayDoFlights map[string]*sayDoFlightCall
	sayDoEpoch   uint64
}

const (
	overviewFreshTTL = 30 * time.Second
	overviewStaleTTL = 15 * time.Minute
	sayDoFreshTTL    = 60 * time.Second
	sayDoStaleTTL    = 15 * time.Minute
)

type cachedOverviewEntry struct {
	raw        []byte
	etag       string
	freshUntil time.Time
	staleUntil time.Time
}

type overviewFlightCall struct {
	done chan struct{}
	raw  []byte
	etag string
	err  error
}

type cachedSayDoEntry struct {
	raw        []byte
	etag       string
	freshUntil time.Time
	staleUntil time.Time
}

type sayDoFlightCall struct {
	done chan struct{}
	raw  []byte
	etag string
	err  error
}

func (h *Handler) invalidateOverviewCache() {
	if h == nil {
		return
	}
	h.overviewMu.Lock()
	h.overviewEpoch++
	clear(h.overviewCache)
	h.overviewMu.Unlock()

	h.sayDoMu.Lock()
	h.sayDoEpoch++
	clear(h.sayDoCache)
	h.sayDoMu.Unlock()
}

func NewHandler(opts Options) *Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	repo := NewRepository(opts.Store, opts.Now)
	if opts.MessageReader != nil {
		repo.SetMessageReader(opts.MessageReader)
	}
	if opts.HTTPClient != nil {
		repo.SetHTTPClient(opts.HTTPClient)
	}
	if opts.Resolver != nil || strings.TrimSpace(opts.DataDir) != "" {
		repo.SetWorkspaceRuntime(opts.Resolver, opts.DataDir)
	}
	interval := opts.AutoAssimilateInterval
	if interval <= 0 {
		interval = defaultAutoAssimilateInterval
	}
	initialDelay := opts.AutoAssimilateInitialDelay
	if initialDelay <= 0 {
		initialDelay = defaultAutoAssimilateInitialDelay
	}
	return &Handler{
		repo:              repo,
		store:             opts.Store,
		auth:              opts.Authorizer,
		publisher:         opts.Publisher,
		subscriber:        opts.Subscriber,
		onProactiveNotice: opts.OnProactiveNotice,
		httpClient:        opts.HTTPClient,
		logger:            logger,
		isEnabledFn:       opts.IsEnabled,
		autoInterval:      interval,
		initialDelay:      initialDelay,
	}
}

func (h *Handler) isPluginEnabled(ctx context.Context) bool {
	if h == nil {
		return false
	}
	if h.isEnabledFn != nil {
		return h.isEnabledFn(ctx)
	}
	return IsPluginEnabled(ctx, h.store)
}

// SetSelfNativeAgent wires the native Agent turn runner and session closer
// (Codex / Antigravity / Hermes / Grok) for the private Noosphere chamber.
func (h *Handler) SetSelfNativeAgent(run SelfNativeAgentRunner, closeFn SelfNativeAgentCloser) {
	if h == nil || h.repo == nil {
		return
	}
	h.repo.mu.Lock()
	h.repo.selfAgentRun = run
	h.repo.selfAgentClose = closeFn
	h.repo.mu.Unlock()
}

// SetOnProactiveNotice wires a downstream notifier (e.g., Concierge Desktop Avatar / Mobile PWA)
// invoked whenever V3 proactive engines emit a PreFlightPack or scheduled Battle Briefing.
func (h *Handler) SetOnProactiveNotice(fn ProactiveNoticeCallback) {
	if h == nil {
		return
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	h.onProactiveNotice = fn
}

// SetIMBridgeSender wires Astrorder's outbound IM Bridge (WeChat/DingTalk/Telegram) for V4 Standing Orders,
// scheduled Battle Briefings, Ghostwrite quick-send, and War Room digests.
func (h *Handler) SetIMBridgeSender(fn IMBridgeSender) {
	if h == nil {
		return
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	h.imSender = fn
}

func (h *Handler) getIMSender() IMBridgeSender {
	if h == nil {
		return nil
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	return h.imSender
}

// SetWarRoomDelegator wires live background Agent session spawning for V4 War Room & Standing Orders.
func (h *Handler) SetWarRoomDelegator(fn WarRoomDelegator) {
	if h == nil {
		return
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	h.warRoomDelegator = fn
}

func (h *Handler) getWarRoomDelegator() WarRoomDelegator {
	if h == nil {
		return nil
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	return h.warRoomDelegator
}

// SetScheduleRunner wires sessions.Handler.TriggerScheduleNow so Noosphere endpoints can run a
// Realm's nightly consolidation schedule immediately without creating a package import cycle.
func (h *Handler) SetScheduleRunner(fn func(ctx context.Context, scheduleID string) (map[string]any, error)) {
	if h == nil {
		return
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	h.scheduleRunner = fn
}

func (h *Handler) getScheduleRunner() func(ctx context.Context, scheduleID string) (map[string]any, error) {
	if h == nil {
		return nil
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	return h.scheduleRunner
}

// SetSessionMover wires sessions.Handler.MoveSessionToWorkspace for native session workspace moves.
func (h *Handler) SetSessionMover(fn func(ctx context.Context, agentID, sessionID, workspace string) (map[string]any, error)) {
	if h == nil {
		return
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	h.sessionMover = fn
}

// RegisterConnector registers a domain-agnostic ToolConnector on the Noosphere Handler/Repository.
func (h *Handler) RegisterConnector(c ToolConnector) {
	if h == nil || h.repo == nil {
		return
	}
	h.repo.RegisterConnector(c)
}

// GetConnector returns a registered ToolConnector by ID.
func (h *Handler) GetConnector(id string) (ToolConnector, bool) {
	if h == nil || h.repo == nil {
		return nil, false
	}
	return h.repo.GetConnector(id)
}

// ListConnectors returns info and mountable resources for all registered ToolConnectors.
func (h *Handler) ListConnectors(ctx context.Context) []ConnectorInfo {
	if h == nil || h.repo == nil {
		return []ConnectorInfo{}
	}
	return h.repo.ListConnectors(ctx)
}

// SetFlagshipEvaluator wires the flagship-tier evaluation callback (e.g., Realm flagship Agent).
func (h *Handler) SetFlagshipEvaluator(fn FlagshipEvaluator) {
	if h == nil || h.repo == nil {
		return
	}
	h.repo.SetFlagshipEvaluator(fn)
}

// EnsureDefaultMountsMigrated runs one-time idempotent migration from legacy OA rules/packs to ToolMounts.
func (h *Handler) EnsureDefaultMountsMigrated(ctx context.Context) ([]ToolMount, error) {
	if h == nil || h.repo == nil {
		return nil, nil
	}
	return h.repo.EnsureDefaultMountsMigrated(ctx)
}

func (h *Handler) getSessionMover() func(ctx context.Context, agentID, sessionID, workspace string) (map[string]any, error) {
	if h == nil {
		return nil
	}
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	return h.sessionMover
}

func (h *Handler) publishSessionScheduleUpsert(ctx context.Context, sched store.SessionSchedule) {
	if h == nil || h.publisher == nil {
		return
	}
	raw, err := json.Marshal(sched)
	if err != nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	_ = h.publisher.Publish(ctx, "session_schedule.upsert", payload)
}

// EvaluateMeetingWhisper runs the <20ms Live Meeting Redline Co-Pilot Ear on a streaming transcript segment,
// emits live events, and evaluates any enabled meeting_redline Standing Orders.
func (h *Handler) EvaluateMeetingWhisper(ctx context.Context, meetingID, speaker, text string, seconds int) []MeetingWhisper {
	if h == nil || h.repo == nil || !h.isPluginEnabled(ctx) {
		return nil
	}
	resp, err := h.repo.EvaluateMeetingUtterance(ctx, MeetingCoPilotRequest{
		MeetingID: meetingID,
		RealmID:   "realm_work",
		Speaker:   speaker,
		Text:      text,
		Seconds:   seconds,
	})
	if err != nil || len(resp.Whispers) == 0 {
		return nil
	}
	for _, w := range resp.Whispers {
		if w.Kind == "redline_alert" {
			go func(wh MeetingWhisper) {
				evCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				cfg := h.repo.GetScheduleConfig(evCtx)
				var whisperIMSender IMBridgeSender
				if cfg.IMBridgeEnabled {
					whisperIMSender = h.getIMSender()
				}
				h.repo.EvaluateStandingOrdersForEvent(evCtx, "meeting_redline", wh.Headline, wh.Detail, wh.RealmID, nil, whisperIMSender, h.getWarRoomDelegator())
			}(w)
		}
	}
	if h.publisher != nil {
		_ = h.publisher.Publish(ctx, "noosphere.meeting_whisper", map[string]any{
			"meeting_id": meetingID,
			"whispers":   resp.Whispers,
			"at":         h.repo.nowRFC3339(),
		})
	}
	return resp.Whispers
}

// Start launches the background periodic auto-assimilation scheduler, V3 proactive clock
// (03:00 Dreamer, 08:45 Morning Brief, 18:30 Evening Brief), and live Sensory Event Bus subscriber.
// Safe to call once on server startup; stops cleanly when ctx cancels or Close is called.
func (h *Handler) Start(ctx context.Context) {
	if h == nil || h.store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Auto-provision or rebuild managed per-Realm workspaces & AGENTS.md on startup (non-blocking).
	go func() {
		if !h.isPluginEnabled(ctx) {
			return
		}
		ensCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		if err := h.repo.ensureSQLMigrated(ensCtx); err != nil && h.logger != nil {
			h.logger.Warn("noosphere startup sqlite migration failed", "error", err)
		}
		if statuses, err := h.repo.EnsureAllRealmWorkspaces(ensCtx, "", ""); err != nil {
			if h.logger != nil {
				h.logger.Warn("noosphere startup managed workspace ensure failed", "error", err)
			}
		} else if h.logger != nil {
			rebuilt := 0
			for _, st := range statuses {
				if st.CreatedWorkspace || st.CreatedAgentsMD {
					rebuilt++
				}
			}
			if rebuilt > 0 {
				h.logger.Info("noosphere managed realm workspaces ensured", "total", len(statuses), "provisioned", rebuilt)
			}
		}
		if h.repo.ConnectorCount() > 0 {
			if migrated, mErr := h.repo.EnsureDefaultMountsMigrated(ensCtx); mErr != nil && h.logger != nil {
				h.logger.Warn("noosphere default tool mounts migration failed", "error", mErr)
			} else if len(migrated) > 0 && h.logger != nil {
				h.logger.Info("noosphere migrated default tool mounts", "count", len(migrated))
			}
		}
		if dismissed, cErr := h.repo.CleanupLegacySessionSnippetProposals(ensCtx); cErr != nil && h.logger != nil {
			h.logger.Warn("noosphere legacy snippet proposal cleanup failed", "error", cErr)
		} else if dismissed > 0 {
			h.notifyChanged(ensCtx, "proposals", "")
			if h.logger != nil {
				h.logger.Info("noosphere dismissed legacy heuristic session snippet proposals", "count", dismissed)
			}
		}
		if refreshed, rErr := RefreshRealmNightlySchedulePrompts(ensCtx, h.store); rErr != nil && h.logger != nil {
			h.logger.Warn("noosphere nightly schedule prompt refresh failed", "error", rErr)
		} else if refreshed > 0 && h.logger != nil {
			h.logger.Info("noosphere refreshed realm nightly consolidation prompts", "count", refreshed)
		}
	}()
	h.bgMu.Lock()
	if h.bgCancel != nil {
		h.bgMu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	h.bgCancel = cancel
	h.bgDone = done
	h.bgMu.Unlock()

	h.repo.StartEmbeddingIndexer(runCtx)

	go func() {
		defer close(done)
		defer h.repo.StopEmbeddingIndexer()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			h.runAutoAssimilateLoop(runCtx)
		}()
		go func() {
			defer wg.Done()
			h.runProactiveClockLoop(runCtx)
		}()
		if h.subscriber != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.runSensoryLoop(runCtx)
			}()
		}
		wg.Wait()
	}()
}

// Close stops the background auto-assimilation scheduler and waits briefly for exit.
func (h *Handler) Close(ctx context.Context) error {
	if h == nil {
		return nil
	}
	h.bgMu.Lock()
	cancel := h.bgCancel
	done := h.bgDone
	h.bgCancel = nil
	h.bgDone = nil
	h.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if h.repo != nil {
		h.repo.StopEmbeddingIndexer()
	}
	if done == nil {
		return nil
	}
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

func (h *Handler) runAutoAssimilateLoop(ctx context.Context) {
	// Gentle initial startup delay so server boot stays zero-overhead;
	// skip immediate sweep if last auto run occurred within the interval.
	initTimer := time.NewTimer(h.initialDelay)
	defer initTimer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-initTimer.C:
		if h.shouldRunAutoSweep(ctx) {
			h.executeAutoSweep(ctx)
		}
	}

	ticker := time.NewTicker(h.autoInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.executeAutoSweep(ctx)
		}
	}
}

func (h *Handler) shouldRunAutoSweep(ctx context.Context) bool {
	meta, err := h.repo.GetMeta(ctx)
	if err != nil {
		return true
	}
	if last, ok := parseAnyTimestamp(meta.LastAutoRunAt); ok {
		return h.repo.now().Sub(last) >= h.autoInterval
	}
	return true
}

func (h *Handler) executeAutoSweep(ctx context.Context) {
	if !h.isPluginEnabled(ctx) {
		return
	}
	sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	created, realms, err := h.repo.AssimilateAutoRealms(sweepCtx, h.httpClient)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("noosphere auto-assimilate sweep failed", "error", err)
		}
		return
	}
	if created > 0 {
		for _, rid := range realms {
			h.notifyChanged(sweepCtx, "auto_assimilate", rid)
		}
		if h.logger != nil {
			h.logger.Info("noosphere auto-assimilate created proposals", "count", created, "realms", realms)
		}
	}
}

func (h *Handler) Repository() *Repository {
	return h.repo
}

func Matches(method, path string) bool {
	if path != BasePath && !strings.HasPrefix(path, BasePath+"/") {
		return false
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func (h *Handler) notifyChanged(ctx context.Context, kind string, realmID string) {
	h.invalidateOverviewCache()
	if h.publisher == nil {
		return
	}
	_ = h.publisher.Publish(ctx, "noosphere.changed", map[string]any{
		"kind":     kind,
		"realm_id": realmID,
		"at":       h.repo.nowRFC3339(),
	})
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.auth == nil {
		writeErr(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if authErr := h.auth.AuthorizeBrowser(r); authErr != nil {
		writeErr(w, authErr.Status, authErr.Error())
		return
	}
	// Any mutating Noosphere request immediately invalidates the short overview cache.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		defer h.invalidateOverviewCache()
	}
	sub := strings.TrimPrefix(r.URL.Path, BasePath)
	sub = strings.TrimRight(sub, "/")

	switch {
	case sub == "" || sub == "/overview":
		if r.Method == http.MethodGet {
			h.handleOverview(w, r)
			return
		}
	case strings.HasPrefix(sub, "/self/artifacts/"):
		h.handleStudyArtifact(w, r, strings.TrimPrefix(sub, "/self/artifacts/"))
		return
	case strings.HasPrefix(sub, "/self/dreams/") && strings.HasSuffix(sub, "/image"):
		did := strings.TrimSuffix(strings.TrimPrefix(sub, "/self/dreams/"), "/image")
		h.handleSelfDreamImage(w, r, did)
		return
	case strings.HasPrefix(sub, "/self/travel/") && strings.HasSuffix(sub, "/image"):
		pid := strings.TrimSuffix(strings.TrimPrefix(sub, "/self/travel/"), "/image")
		h.handleSelfPostcardImage(w, r, pid)
		return
	case sub == "/self/messages", sub == "/self/messages/read", sub == "/self/messages/reply":
		h.handleSelfMessages(w, r, sub)
		return
	case sub == "/self":
		h.handleSelf(w, r)
		return
	case sub == "/identity":
		switch r.Method {
		case http.MethodGet:
			id, err := h.repo.GetIdentity(r.Context())
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "identity": id})
			return
		case http.MethodPut, http.MethodPost, http.MethodPatch:
			var req Identity
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			saved, err := h.repo.SaveIdentity(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "identity", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "identity": saved})
			return
		}
	case sub == "/realms":
		switch r.Method {
		case http.MethodGet:
			items, err := h.repo.ListRealms(r.Context())
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items})
			return
		case http.MethodPost, http.MethodPut:
			var req Realm
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			saved, err := h.repo.UpsertRealm(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			// Auto-provision managed per-Realm directory & AGENTS.md for new/updated Realms.
			if !saved.Archived {
				if wsStatus, wsErr := h.repo.EnsureRealmWorkspace(r.Context(), saved.ID, "", "", false); wsErr == nil && wsStatus.Workspace != "" {
					saved.ManagedWorkspace = wsStatus.Workspace
					saved.ManagedConnectionID = wsStatus.ConnectionID
				}
			}
			h.notifyChanged(r.Context(), "realm", saved.ID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "realm": saved})
			return
		}
	case sub == "/workspaces/ensure":
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			var req struct {
				ConnectionID  string `json:"connection_id,omitempty"`
				HintWorkspace string `json:"hint_workspace,omitempty"`
			}
			_ = decodeBody(r, &req)
			statuses, err := h.repo.EnsureAllRealmWorkspaces(r.Context(), req.ConnectionID, req.HintWorkspace)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "realm_workspaces", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": statuses})
			return
		}
	case strings.HasPrefix(sub, "/realms/") && strings.HasSuffix(sub, "/workspace"):
		if r.Method == http.MethodGet || r.Method == http.MethodPost {
			realmRef := strings.TrimSuffix(strings.TrimPrefix(sub, "/realms/"), "/workspace")
			connID := strings.TrimSpace(r.URL.Query().Get("connection_id"))
			hintWS := strings.TrimSpace(r.URL.Query().Get("hint_workspace"))
			st, err := h.repo.EnsureRealmWorkspace(r.Context(), realmRef, connID, hintWS, false)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "workspace": st})
			return
		}
	case strings.HasPrefix(sub, "/realms/") && strings.HasSuffix(sub, "/agents-md"):
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			realmRef := strings.TrimSuffix(strings.TrimPrefix(sub, "/realms/"), "/agents-md")
			var req struct {
				Content       string `json:"content"`
				Rebuild       bool   `json:"rebuild"`
				ConnectionID  string `json:"connection_id,omitempty"`
				HintWorkspace string `json:"hint_workspace,omitempty"`
			}
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			st, err := h.repo.SaveRealmAgentsMD(r.Context(), realmRef, req.ConnectionID, req.HintWorkspace, req.Content, req.Rebuild)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "realm_agents_md", st.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "workspace": st})
			return
		}
	case strings.HasPrefix(sub, "/realms/") && strings.HasSuffix(sub, "/nightly-schedule"):
		if r.Method == http.MethodPost {
			realmRef := strings.TrimSuffix(strings.TrimPrefix(sub, "/realms/"), "/nightly-schedule")
			var req struct {
				AgentID   string `json:"agent_id,omitempty"`
				SessionID string `json:"session_id,omitempty"`
				RunNow    bool   `json:"run_now,omitempty"`
			}
			_ = decodeBody(r, &req)
			agentID := strings.TrimSpace(req.AgentID)
			sessionID := strings.TrimSpace(req.SessionID)
			resolvedRealmID := h.repo.ResolveRealmID(r.Context(), realmRef)
			if (agentID == "" || sessionID == "") && h.store != nil && resolvedRealmID != "" {
				var conciergeCfg struct {
					StewardSessionKey string            `json:"steward_session_key"`
					RealmSessionKeys  map[string]string `json:"realm_session_keys"`
				}
				if ok, _ := h.repo.readJSON(r.Context(), "concierge:settings", &conciergeCfg); ok {
					key := strings.TrimSpace(conciergeCfg.RealmSessionKeys[resolvedRealmID])
					if key == "" && resolvedRealmID == "realm_work" {
						key = strings.TrimSpace(conciergeCfg.StewardSessionKey)
					}
					if parts := strings.SplitN(key, "::", 2); len(parts) == 2 {
						if agentID == "" {
							agentID = strings.TrimSpace(parts[0])
						}
						if sessionID == "" {
							sessionID = strings.TrimSpace(parts[1])
						}
					}
				}
			}
			if agentID == "" || sessionID == "" {
				writeErr(w, http.StatusBadRequest, "agent_id and session_id are required")
				return
			}
			sched, created, err := EnsureRealmNightlySchedule(r.Context(), h.store, realmRef, agentID, sessionID)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			if created && sched != nil {
				h.publishSessionScheduleUpsert(r.Context(), *sched)
				h.notifyChanged(r.Context(), "schedule", resolvedRealmID)
			}
			resp := map[string]any{
				"ok":       true,
				"created":  created,
				"schedule": sched,
			}
			if req.RunNow && sched != nil {
				if runner := h.getScheduleRunner(); runner != nil {
					runRes, runErr := runner(r.Context(), sched.ID)
					if runErr != nil {
						resp["triggered"] = false
						resp["run_error"] = runErr.Error()
					} else {
						resp["triggered"] = true
						resp["run"] = runRes
					}
				}
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
	case sub == "/entities":
		switch r.Method {
		case http.MethodGet:
			realmID := h.repo.ResolveRealmID(r.Context(), r.URL.Query().Get("realm_id"))
			items, err := h.repo.ListEntities(r.Context(), realmID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items, "total": len(items)})
			return
		case http.MethodPost, http.MethodPut:
			var req Entity
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if req.RealmID != "" {
				req.RealmID = h.repo.ResolveRealmID(r.Context(), req.RealmID)
			}
			saved, err := h.repo.UpsertEntity(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "entity", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entity": saved})
			return
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if err := h.repo.DeleteEntity(r.Context(), id); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "entity", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": id})
			return
		}
	case sub == "/relations":
		switch r.Method {
		case http.MethodGet:
			realmID := h.repo.ResolveRealmID(r.Context(), r.URL.Query().Get("realm_id"))
			items, err := h.repo.ListRelations(r.Context(), realmID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items, "total": len(items)})
			return
		case http.MethodPost, http.MethodPut:
			var req Relation
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if req.RealmID != "" {
				req.RealmID = h.repo.ResolveRealmID(r.Context(), req.RealmID)
			}
			if req.Label == "" {
				req.Label = humanizeRelationLabel(req.Rel)
			}
			saved, err := h.repo.UpsertRelation(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "relation", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "relation": saved})
			return
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if err := h.repo.DeleteRelation(r.Context(), id); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "relation", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": id})
			return
		}
	case sub == "/memories":
		switch r.Method {
		case http.MethodGet:
			realmID := h.repo.ResolveRealmID(r.Context(), r.URL.Query().Get("realm_id"))
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if limit <= 0 {
				limit = 100
			}
			items, err := h.repo.ListMemories(r.Context(), realmID, limit)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items, "total": len(items)})
			return
		case http.MethodPost:
			var req Memory
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if req.RealmID != "" {
				req.RealmID = h.repo.ResolveRealmID(r.Context(), req.RealmID)
			}
			saved, err := h.repo.AddMemory(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "memory", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "memory": saved})
			return
		case http.MethodPut:
			var raw map[string]any
			if err := decodeBody(r, &raw); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if rm, ok := raw["realm_id"].(string); ok && strings.TrimSpace(rm) != "" {
				raw["realm_id"] = h.repo.ResolveRealmID(r.Context(), rm)
			}
			id := strings.TrimSpace(stringFromMap(raw, "id", ""))
			if id == "" {
				id = strings.TrimSpace(r.URL.Query().Get("id"))
			}
			var (
				saved Memory
				err   error
			)
			if id != "" {
				saved, err = h.repo.PatchMemory(r.Context(), id, raw)
			} else {
				var req Memory
				encoded, _ := json.Marshal(raw)
				if uErr := json.Unmarshal(encoded, &req); uErr != nil {
					writeErr(w, http.StatusBadRequest, uErr.Error())
					return
				}
				saved, err = h.repo.AddMemory(r.Context(), req)
			}
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "memory", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "memory": saved})
			return
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if err := h.repo.DeleteMemory(r.Context(), id); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "memory", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": id})
			return
		}
	case sub == "/capture":
		if r.Method == http.MethodPost {
			var req CaptureRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			saved, err := h.repo.Capture(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "memory", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "memory": saved})
			return
		}
	case sub == "/principles":
		switch r.Method {
		case http.MethodGet:
			realmID := h.repo.ResolveRealmID(r.Context(), r.URL.Query().Get("realm_id"))
			items, err := h.repo.ListPrinciples(r.Context(), realmID, true)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items, "total": len(items)})
			return
		case http.MethodPost, http.MethodPut:
			var req Principle
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if req.RealmID != "" && !strings.EqualFold(req.RealmID, "universal") {
				req.RealmID = h.repo.ResolveRealmID(r.Context(), req.RealmID)
			} else if strings.EqualFold(req.RealmID, "universal") {
				req.RealmID = ""
			}
			saved, err := h.repo.UpsertPrinciple(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "principle", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "principle": saved})
			return
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if err := h.repo.DeletePrinciple(r.Context(), id); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "principle", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": id})
			return
		}
	case sub == "/proposals":
		if r.Method == http.MethodGet {
			realmID := h.repo.ResolveRealmID(r.Context(), r.URL.Query().Get("realm_id"))
			status := r.URL.Query().Get("status")
			items, err := h.repo.ListProposals(r.Context(), realmID, status)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items, "total": len(items)})
			return
		}
	case sub == "/proposals/resolve":
		if r.Method == http.MethodPost {
			var req struct {
				ID        string         `json:"id"`
				Action    string         `json:"action"` // accept | dismiss
				Overrides map[string]any `json:"overrides,omitempty"`
			}
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			prop, committed, err := h.repo.ResolveProposal(r.Context(), req.ID, req.Action, req.Overrides)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "proposal", prop.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "proposal": prop, "committed": committed})
			return
		}
	case sub == "/proposals/batch-resolve":
		if r.Method == http.MethodPost {
			var req BatchResolveProposalsRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			res, err := h.repo.ResolveProposalsBatch(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "proposal", req.RealmID)
			writeJSON(w, http.StatusOK, res)
			return
		}
	case sub == "/entities/detail":
		if r.Method == http.MethodGet {
			q := r.URL.Query().Get("q")
			if q == "" {
				q = r.URL.Query().Get("ref")
			}
			if q == "" {
				q = r.URL.Query().Get("id")
			}
			if q == "" {
				q = r.URL.Query().Get("name")
			}
			res, err := h.repo.GetEntityDetail(r.Context(), r.URL.Query().Get("realm_id"), q)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, res)
			return
		}
	case sub == "/batch":
		if r.Method == http.MethodPost {
			var req BatchRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			res, err := h.repo.BatchUpsert(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "batch", req.DefaultRealmID)
			writeJSON(w, http.StatusOK, res)
			return
		}
	case sub == "/assimilate":
		if r.Method == http.MethodPost {
			var req AssimilateRequest
			_ = decodeBody(r, &req)
			res, err := h.repo.assimilateWithClient(r.Context(), h.httpClient, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			if res.CreatedProposals > 0 {
				h.notifyChanged(r.Context(), "assimilate", res.RealmID)
			}
			writeJSON(w, http.StatusOK, res)
			return
		}
	case sub == "/session-context":
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			state := ResolveSessionCapsuleStatus(
				r.Context(),
				h.store,
				q.Get("agent_id"),
				q.Get("session_id"),
				q.Get("project_name"),
				q.Get("project_key"),
				q.Get("workspace"),
			)
			writeJSON(w, http.StatusOK, state)
			return
		case http.MethodPost, http.MethodPut:
			var req struct {
				AgentID     string `json:"agent_id"`
				SessionID   string `json:"session_id"`
				ProjectName string `json:"project_name,omitempty"`
				ProjectKey  string `json:"project_key,omitempty"`
				Workspace   string `json:"workspace,omitempty"`
				Disabled    bool   `json:"disabled"`
			}
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if strings.TrimSpace(req.AgentID) == "" || strings.TrimSpace(req.SessionID) == "" {
				writeErr(w, http.StatusBadRequest, "agent_id and session_id are required")
				return
			}
			if err := SetSessionCapsuleDisabled(r.Context(), h.store, req.AgentID, req.SessionID, req.Disabled); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			state := ResolveSessionCapsuleStatus(r.Context(), h.store, req.AgentID, req.SessionID, req.ProjectName, req.ProjectKey, req.Workspace)
			writeJSON(w, http.StatusOK, state)
			return
		}
	case sub == "/schedule-radar":
		if r.Method == http.MethodGet {
			realmID := h.repo.ResolveRealmID(r.Context(), r.URL.Query().Get("realm_id"))
			days := 14
			if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
				if n, err := strconv.Atoi(raw); err == nil && n > 0 {
					days = n
				}
			}
			items := h.repo.CollectCrossRealmScheduleHints(r.Context(), realmID, days)
			writeJSON(w, http.StatusOK, ScheduleRadarResponse{
				OK:          true,
				RealmID:     realmID,
				Days:        days,
				Items:       nonNilSlice(items),
				GeneratedAt: h.repo.nowRFC3339(),
			})
			return
		}
	case sub == "/capsule":
		if r.Method == http.MethodGet {
			maxChars, _ := strconv.Atoi(r.URL.Query().Get("max_chars"))
			res, err := h.repo.BuildMindCapsule(r.Context(), CapsuleOptions{
				RealmID:      r.URL.Query().Get("realm_id"),
				ProjectName:  r.URL.Query().Get("project"),
				Query:        r.URL.Query().Get("q"),
				MaxChars:     maxChars,
				IncludeItems: r.URL.Query().Get("include_items") == "true",
			})
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, res)
			return
		}
	case sub == "/mirror":
		if r.Method == http.MethodPost {
			var req MirrorRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			res, err := h.repo.Mirror(r.Context(), h.httpClient, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			if res.SavedMemory != nil {
				h.notifyChanged(r.Context(), "memory", res.SavedMemory.RealmID)
			}
			writeJSON(w, http.StatusOK, res)
			return
		}
	case sub == "/vault/export":
		if r.Method == http.MethodGet {
			format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
			if format == "markdown" || format == "md" {
				md, err := h.repo.ExportBiographyMarkdown(r.Context())
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "format": "markdown", "markdown": md})
				return
			}
			snap, err := h.repo.ExportVault(r.Context())
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "format": "json", "vault": snap})
			return
		}
	case sub == "/vault/import":
		if r.Method == http.MethodPost {
			var req struct {
				Vault   VaultSnapshot `json:"vault"`
				Replace bool          `json:"replace"`
			}
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			snap, err := h.repo.ImportVault(r.Context(), req.Vault, req.Replace)
			if err != nil {
				var partialErr *VaultImportPartialError
				if errors.As(err, &partialErr) {
					h.notifyChanged(r.Context(), "vault", "")
					writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
						"ok":           false,
						"error":        partialErr.Error(),
						"failed_count": partialErr.FailedCount,
						"errors":       partialErr.Errors,
						"vault":        snap,
					})
					return
				}
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "vault", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vault": snap})
			return
		}
	// ---- Noosphere V3: Commitment Radar, Briefings, Pre-Flight, Dreamer, Council, Decisions, Schedule ----
	case sub == "/loops":
		if r.Method == http.MethodGet {
			res, err := h.repo.ComputeOpenLoops(r.Context(), r.URL.Query().Get("realm_id"))
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, res)
			return
		}
	case sub == "/loops/resolve" || (strings.HasPrefix(sub, "/loops/") && strings.HasSuffix(sub, "/resolve")):
		if r.Method == http.MethodPost {
			var req ResolveOpenLoopRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if req.LoopID == "" && strings.HasPrefix(sub, "/loops/") && strings.HasSuffix(sub, "/resolve") {
				req.LoopID = strings.TrimSuffix(strings.TrimPrefix(sub, "/loops/"), "/resolve")
			}
			res, err := h.repo.ResolveOpenLoop(r.Context(), h.httpClient, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			if res.Closed {
				h.notifyChanged(r.Context(), "loops", req.RealmID)
			}
			writeJSON(w, http.StatusOK, res)
			return
		}
	case sub == "/briefings":
		if r.Method == http.MethodGet {
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if limit <= 0 {
				limit = 10
			}
			items, err := h.repo.ListBattleBriefings(r.Context(), r.URL.Query().Get("realm_id"), limit)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(items), "total": len(items)})
			return
		}
	case sub == "/briefings/generate":
		if r.Method == http.MethodPost {
			var req GenerateBriefingRequest
			_ = decodeBody(r, &req)
			brief, err := h.repo.GenerateBattleBriefing(r.Context(), h.httpClient, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "briefing", brief.RealmID)
			if req.BroadcastAvatar && h.onProactiveNotice != nil {
				h.onProactiveNotice(r.Context(), "briefing", brief.Title, brief.Summary, brief.RealmID, nil)
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "briefing": brief})
			return
		}
	case sub == "/briefings/publish":
		if r.Method == http.MethodPost {
			var req PublishBriefingRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			brief, err := h.repo.PublishBattleBriefing(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "briefing", brief.RealmID)
			if req.BroadcastAvatar && h.onProactiveNotice != nil {
				h.onProactiveNotice(r.Context(), "briefing", brief.Title, brief.Summary, brief.RealmID, nil)
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "briefing": brief})
			return
		}
	case sub == "/preflight/reconcile":
		if r.Method == http.MethodPost {
			var req struct {
				RealmID        string   `json:"realm_id,omitempty"`
				Source         string   `json:"source,omitempty"`
				ActiveKeywords []string `json:"active_keywords"`
				Note           string   `json:"note,omitempty"`
			}
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			dismissed, err := h.repo.ReconcilePreFlightPacks(r.Context(), req.RealmID, req.Source, req.ActiveKeywords, req.Note)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			if dismissed > 0 {
				h.notifyChanged(r.Context(), "preflight", req.RealmID)
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dismissed": dismissed})
			return
		}
	case sub == "/connectors":
		if r.Method == http.MethodGet {
			items := h.ListConnectors(r.Context())
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(items), "total": len(items)})
			return
		}
	case sub == "/mounts":
		switch r.Method {
		case http.MethodGet:
			realmRef := strings.TrimSpace(r.URL.Query().Get("realm"))
			if realmRef == "" {
				realmRef = strings.TrimSpace(r.URL.Query().Get("realm_id"))
			}
			items, err := h.repo.ListToolMounts(r.Context(), realmRef)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(items), "total": len(items)})
			return
		case http.MethodPost, http.MethodPut:
			var rawReq struct {
				ID                 string  `json:"id,omitempty"`
				RealmID            string  `json:"realm_id,omitempty"`
				Realm              string  `json:"realm,omitempty"`
				ConnectorID        string  `json:"connector_id"`
				ConnectorName      string  `json:"connector_name,omitempty"`
				ResourceID         string  `json:"resource_id,omitempty"`
				ResourceName       string  `json:"resource_name,omitempty"`
				SubtypeID          string  `json:"subtype_id,omitempty"`
				SubtypeName        string  `json:"subtype_name,omitempty"`
				Enabled            *bool   `json:"enabled,omitempty"`
				ReasoningTier      string  `json:"reasoning_tier,omitempty"`
				EscalateToFlagship *bool   `json:"escalate_to_flagship,omitempty"`
				AutonomyMode       string  `json:"autonomy_mode,omitempty"`
				AutoMinConfidence  float64 `json:"auto_min_confidence,omitempty"`
				NotifyIM           bool    `json:"notify_im,omitempty"`
				IMChannel          string  `json:"im_channel,omitempty"`
				PlaybookHint       string  `json:"playbook_hint,omitempty"`
			}
			if err := decodeBody(r, &rawReq); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			realmRef := strings.TrimSpace(rawReq.RealmID)
			if realmRef == "" {
				realmRef = strings.TrimSpace(rawReq.Realm)
			}
			enabled := true
			if rawReq.Enabled != nil {
				enabled = *rawReq.Enabled
			}
			tier := strings.ToLower(strings.TrimSpace(rawReq.ReasoningTier))
			if tier == "" {
				tier = "fast"
			}
			escalate := tier == "fast"
			if rawReq.EscalateToFlagship != nil {
				escalate = *rawReq.EscalateToFlagship
			}
			saved, err := h.repo.UpsertToolMount(r.Context(), ToolMount{
				ID:                 rawReq.ID,
				RealmID:            realmRef,
				ConnectorID:        rawReq.ConnectorID,
				ConnectorName:      rawReq.ConnectorName,
				ResourceID:         rawReq.ResourceID,
				ResourceName:       rawReq.ResourceName,
				SubtypeID:          rawReq.SubtypeID,
				SubtypeName:        rawReq.SubtypeName,
				Enabled:            enabled,
				ReasoningTier:      tier,
				EscalateToFlagship: escalate,
				AutonomyMode:       rawReq.AutonomyMode,
				AutoMinConfidence:  rawReq.AutoMinConfidence,
				NotifyIM:           rawReq.NotifyIM,
				IMChannel:          rawReq.IMChannel,
				PlaybookHint:       rawReq.PlaybookHint,
			})
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "mount", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mount": saved})
			return
		case http.MethodDelete:
			mountID := strings.TrimSpace(r.URL.Query().Get("id"))
			if err := h.repo.DeleteToolMount(r.Context(), mountID); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "mount", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": mountID})
			return
		}
	case strings.HasPrefix(sub, "/mounts/"):
		if r.Method == http.MethodDelete {
			mountID := strings.TrimPrefix(sub, "/mounts/")
			if err := h.repo.DeleteToolMount(r.Context(), mountID); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "mount", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": mountID})
			return
		}
	case sub == "/decision-cases":
		switch r.Method {
		case http.MethodGet:
			realmRef := strings.TrimSpace(r.URL.Query().Get("realm"))
			if realmRef == "" {
				realmRef = strings.TrimSpace(r.URL.Query().Get("realm_id"))
			}
			mountID := strings.TrimSpace(r.URL.Query().Get("mount_id"))
			limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
			items, err := h.repo.ListDecisionCases(r.Context(), realmRef, mountID, limit)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(items), "total": len(items)})
			return
		case http.MethodDelete:
			realmRef := strings.TrimSpace(r.URL.Query().Get("realm"))
			if realmRef == "" {
				realmRef = strings.TrimSpace(r.URL.Query().Get("realm_id"))
			}
			mountID := strings.TrimSpace(r.URL.Query().Get("mount_id"))
			connectorID := strings.TrimSpace(r.URL.Query().Get("connector_id"))
			removed, err := h.repo.ResetDecisionCases(r.Context(), realmRef, mountID, connectorID)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "preflight", realmRef)
			h.notifyChanged(r.Context(), "mount", realmRef)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
			return
		}
	case sub == "/preflight":
		switch r.Method {
		case http.MethodGet:
			realmRef := strings.TrimSpace(r.URL.Query().Get("realm"))
			if realmRef == "" {
				realmRef = strings.TrimSpace(r.URL.Query().Get("realm_id"))
			}
			statusFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
			items, err := h.repo.ListPreFlightPacks(r.Context(), realmRef, statusFilter)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			if statusFilter == "" || statusFilter == "all" {
				items = pinFailedPreFlightPacksFirst(items)
			}
			if limit, lErr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit"))); lErr == nil && limit > 0 && len(items) > limit {
				items = items[:limit]
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(items), "total": len(items)})
			return
		case http.MethodPost:
			var req CreatePreFlightRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			pack, created, err := h.repo.CreatePreFlightPack(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			if created {
				h.notifyChanged(r.Context(), "preflight", pack.RealmID)
				if h.onProactiveNotice != nil {
					h.onProactiveNotice(r.Context(), "preflight", pack.Title, pack.Recommendation, pack.RealmID, &pack)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "created": created, "pack": pack})
			return
		}
	case strings.HasPrefix(sub, "/preflight/") && strings.HasSuffix(sub, "/act"):
		if r.Method == http.MethodPost {
			packID := strings.TrimSuffix(strings.TrimPrefix(sub, "/preflight/"), "/act")
			var req PreFlightActionRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			updated, execOK, err := h.repo.ActOnTicket(r.Context(), packID, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(context.WithoutCancel(r.Context()), "preflight", updated.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "execution_ok": execOK, "pack": updated})
			return
		}
	case strings.HasPrefix(sub, "/preflight/") && strings.HasSuffix(sub, "/reevaluate"):
		if r.Method == http.MethodPost {
			packID := strings.TrimSuffix(strings.TrimPrefix(sub, "/preflight/"), "/reevaluate")
			var req ReevaluatePreFlightRequest
			_ = decodeBody(r, &req)
			updated, err := h.repo.ReevaluatePreFlightPack(r.Context(), packID, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(context.WithoutCancel(r.Context()), "preflight", updated.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pack": updated})
			return
		}
	case sub == "/dream" || sub == "/dream/runs":
		if r.Method == http.MethodGet {
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if limit <= 0 {
				limit = 8
			}
			realmRef := r.URL.Query().Get("realm_id")
			runs, err := h.repo.ListDreamRuns(r.Context(), realmRef, limit)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			payload := map[string]any{
				"ok":    true,
				"items": nonNilSlice(runs),
				"total": len(runs),
			}
			if schedStatus := GetRealmNightlyScheduleStatus(r.Context(), h.store, realmRef); schedStatus != nil {
				payload["nightly_schedule"] = schedStatus
			}
			writeJSON(w, http.StatusOK, payload)
			return
		}
	case sub == "/dream/run":
		if r.Method == http.MethodPost {
			var req DreamRunRequest
			_ = decodeBody(r, &req)
			run, err := h.repo.RunDreamCycle(r.Context(), h.httpClient, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "dream", run.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": run})
			return
		}
	case sub == "/council/runs":
		if r.Method == http.MethodGet {
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if limit <= 0 {
				limit = 15
			}
			runs, err := h.repo.ListCouncilRuns(r.Context(), r.URL.Query().Get("realm_id"), limit)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(runs), "total": len(runs)})
			return
		}
	case sub == "/council/deliberate":
		if r.Method == http.MethodPost {
			var req CouncilDeliberateRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			run, err := h.repo.DeliberateCouncil(r.Context(), h.httpClient, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "council", run.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": run})
			return
		}
	case sub == "/decisions":
		switch r.Method {
		case http.MethodGet:
			realmID := r.URL.Query().Get("realm_id")
			status := r.URL.Query().Get("status")
			items, err := h.repo.ListDecisions(r.Context(), realmID, status)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			due, _ := h.repo.ListDecisions(r.Context(), realmID, "due")
			stats, _ := h.repo.ComputeDecisionStats(r.Context(), realmID)
			writeJSON(w, http.StatusOK, DecisionsResponse{
				OK:      true,
				RealmID: h.repo.ResolveRealmID(r.Context(), realmID),
				Items:   nonNilSlice(items),
				Due:     nonNilSlice(due),
				Stats:   stats,
			})
			return
		case http.MethodPost:
			var req CreateDecisionRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			rec, err := h.repo.CreateDecision(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "decision", rec.RealmID)
			stats, _ := h.repo.ComputeDecisionStats(r.Context(), rec.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "decision": rec, "stats": stats})
			return
		}
	case strings.HasPrefix(sub, "/decisions/") && strings.HasSuffix(sub, "/calibrate"):
		if r.Method == http.MethodPost {
			decID := strings.TrimSuffix(strings.TrimPrefix(sub, "/decisions/"), "/calibrate")
			var req CalibrateDecisionRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			rec, updatedPrinciples, err := h.repo.CalibrateDecision(r.Context(), decID, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "decision", rec.RealmID)
			stats, _ := h.repo.ComputeDecisionStats(r.Context(), rec.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":                 true,
				"decision":           rec,
				"updated_principles": nonNilSlice(updatedPrinciples),
				"stats":              stats,
			})
			return
		}
	case sub == "/schedule":
		switch r.Method {
		case http.MethodGet:
			cfg := h.repo.GetScheduleConfig(r.Context())
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedule": cfg})
			return
		case http.MethodPut, http.MethodPost, http.MethodPatch:
			var req ProactiveScheduleConfig
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			saved, err := h.repo.SaveScheduleConfig(r.Context(), req)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if synced, sErr := SyncRealmNightlyScheduleTimes(r.Context(), h.store, saved.DreamHour, saved.DreamMinute); sErr == nil {
				for _, item := range synced {
					h.publishSessionScheduleUpsert(r.Context(), item)
				}
			}
			h.notifyChanged(r.Context(), "schedule", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedule": saved})
			return
		}
	// ==================== Unified Memory Recall, L2 Knowledge Vault & Embeddings ====================
	case sub == "/recall":
		if r.Method == http.MethodPost {
			var req RecallRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			resp, err := h.repo.Recall(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
	case sub == "/knowledge":
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			realmRef := strings.TrimSpace(q.Get("realm_id"))
			if realmRef == "" {
				realmRef = strings.TrimSpace(q.Get("realm"))
			}
			projectKey := strings.TrimSpace(q.Get("project_key"))
			if projectKey == "" {
				projectKey = strings.TrimSpace(q.Get("project"))
			}
			queryStr := strings.TrimSpace(q.Get("q"))
			if queryStr == "" {
				queryStr = strings.TrimSpace(q.Get("query"))
			}
			limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
			if limit <= 0 {
				limit = 100
			}
			items, err := h.repo.ListKnowledge(r.Context(), KnowledgeFilter{
				RealmID:    realmRef,
				ProjectKey: projectKey,
				Kind:       strings.TrimSpace(q.Get("kind")),
				Status:     strings.TrimSpace(q.Get("status")),
				Query:      queryStr,
				Limit:      limit,
			})
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(items), "total": len(items)})
			return
		case http.MethodPost:
			var req KnowledgeItem
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			saved, err := h.repo.UpsertKnowledge(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "knowledge", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": saved})
			return
		}
	case strings.HasPrefix(sub, "/knowledge/") && strings.HasSuffix(sub, "/status"):
		if r.Method == http.MethodPost {
			rawID := strings.TrimSuffix(strings.TrimPrefix(sub, "/knowledge/"), "/status")
			if unesc, err := url.PathUnescape(rawID); err == nil {
				rawID = unesc
			}
			var req struct {
				Status string `json:"status,omitempty"`
				Verify bool   `json:"verify,omitempty"`
			}
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			saved, err := h.repo.SetKnowledgeStatus(r.Context(), rawID, req.Status, req.Verify)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "knowledge", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": saved})
			return
		}
	case strings.HasPrefix(sub, "/knowledge/"):
		rawID := strings.TrimPrefix(sub, "/knowledge/")
		if unesc, err := url.PathUnescape(rawID); err == nil {
			rawID = unesc
		}
		switch r.Method {
		case http.MethodGet:
			item, err := h.repo.GetKnowledge(r.Context(), rawID)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item})
			return
		case http.MethodPut, http.MethodPatch:
			var req KnowledgeItem
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			req.ID = strings.TrimSpace(rawID)
			saved, err := h.repo.UpsertKnowledge(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "knowledge", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": saved})
			return
		case http.MethodDelete:
			if err := h.repo.DeleteKnowledge(r.Context(), rawID); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "knowledge", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": rawID})
			return
		}
	case sub == "/embeddings/status":
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, h.repo.GetEmbeddingIndexStatus(r.Context()))
			return
		}
	case sub == "/embeddings/reindex":
		if r.Method == http.MethodPost {
			var req struct {
				Force   bool   `json:"force,omitempty"`
				RealmID string `json:"realm_id,omitempty"`
			}
			_ = decodeBody(r, &req)
			res, err := h.repo.ReindexEmbeddings(r.Context(), req.Force, req.RealmID)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, res)
			return
		}
	// ==================== V4 100x Noosphere Engine Routes ====================
	case sub == "/graphrag":
		if r.Method == http.MethodPost {
			var req GraphRAGRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			resp, err := h.repo.HybridSearch(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
	case strings.HasPrefix(sub, "/entities/") && strings.HasSuffix(sub, "/pulse"):
		if r.Method == http.MethodGet {
			entID := strings.TrimSuffix(strings.TrimPrefix(sub, "/entities/"), "/pulse")
			pulse, err := h.repo.ComputeEntityPulse(r.Context(), entID)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pulse": pulse})
			return
		}
	case sub == "/domino":
		if r.Method == http.MethodPost {
			var req DominoRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			resp, err := h.repo.SimulateDomino(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
	case sub == "/standing-orders":
		switch r.Method {
		case http.MethodGet:
			realmRef := r.URL.Query().Get("realm_id")
			orders, err := h.repo.ListStandingOrders(r.Context(), realmRef)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			logs, _ := h.repo.ListReflexLogsByRealm(r.Context(), realmRef, 25)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"orders": nonNilSlice(orders),
				"logs":   nonNilSlice(logs),
			})
			return
		case http.MethodPost, http.MethodPut:
			var req StandingOrder
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			saved, err := h.repo.UpsertStandingOrder(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "standing_order", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order": saved})
			return
		}
	case strings.HasPrefix(sub, "/standing-orders/") && strings.HasSuffix(sub, "/run"):
		if r.Method == http.MethodPost {
			orderID := strings.TrimSuffix(strings.TrimPrefix(sub, "/standing-orders/"), "/run")
			logEntry, err := h.repo.RunStandingOrderNow(r.Context(), orderID, h.getIMSender(), h.getWarRoomDelegator())
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "reflex_log", logEntry.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "log": logEntry})
			return
		}
	case strings.HasPrefix(sub, "/standing-orders/"):
		if r.Method == http.MethodDelete {
			orderID := strings.TrimPrefix(sub, "/standing-orders/")
			if err := h.repo.DeleteStandingOrder(r.Context(), orderID); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "standing_order", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": orderID})
			return
		}
	case sub == "/reflex-logs":
		if r.Method == http.MethodGet {
			limit := 30
			if raw := r.URL.Query().Get("limit"); raw != "" {
				if n, err := strconv.Atoi(raw); err == nil && n > 0 {
					limit = n
				}
			}
			logs, err := h.repo.ListReflexLogsByRealm(r.Context(), r.URL.Query().Get("realm_id"), limit)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logs": nonNilSlice(logs)})
			return
		}
	case sub == "/style-dna":
		if r.Method == http.MethodGet {
			realmRef := r.URL.Query().Get("realm_id")
			dna, err := h.repo.AnalyzeStyleDNA(r.Context(), realmRef)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "style_dna": dna})
			return
		}
	case sub == "/style/samples":
		switch r.Method {
		case http.MethodGet:
			items, err := h.repo.ListVoiceSamples(r.Context(), r.URL.Query().Get("realm_id"), r.URL.Query().Get("target"))
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(items), "total": len(items)})
			return
		case http.MethodPost:
			var req VoiceSample
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			saved, err := h.repo.AddVoiceSample(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "style_sample", saved.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sample": saved})
			return
		}
	case strings.HasPrefix(sub, "/style/samples/"):
		if r.Method == http.MethodDelete {
			sampleID := strings.TrimPrefix(sub, "/style/samples/")
			if err := h.repo.DeleteVoiceSample(r.Context(), sampleID); err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "style_sample", "")
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": sampleID})
			return
		}
	case sub == "/ghostwrite":
		if r.Method == http.MethodPost {
			var req GhostwriteRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			resp, err := h.repo.DraftGhostwrite(r.Context(), h.httpClient, req, h.getIMSender())
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
	case sub == "/say-do-gap":
		if r.Method == http.MethodGet {
			h.handleSayDoGap(w, r)
			return
		}
	case sub == "/warroom":
		switch r.Method {
		case http.MethodGet:
			realmRef := r.URL.Query().Get("realm_id")
			items, err := h.repo.ListWarRoomMissions(r.Context(), realmRef, 16)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "missions": nonNilSlice(items)})
			return
		case http.MethodPost:
			var req LaunchWarRoomRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			mission, err := h.repo.LaunchWarRoomMission(r.Context(), req, h.getWarRoomDelegator(), h.getIMSender())
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "warroom", mission.RealmID)
			if req.BroadcastAvatar && h.onProactiveNotice != nil {
				h.onProactiveNotice(r.Context(), "warroom", "专题研判完成 · "+trimRunes(mission.Objective, 28), mission.SpokenSummary, mission.RealmID, nil)
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mission": mission})
			return
		}
	case sub == "/meeting-copilot":
		switch r.Method {
		case http.MethodGet:
			meetingID := r.URL.Query().Get("meeting_id")
			items, err := h.repo.ListMeetingWhispers(r.Context(), meetingID, 30)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "whispers": nonNilSlice(items)})
			return
		case http.MethodPost:
			var req MeetingCoPilotRequest
			if err := decodeBody(r, &req); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			resp, err := h.repo.EvaluateMeetingUtterance(r.Context(), req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
	}

	writeErr(w, http.StatusMethodNotAllowed, "unsupported noosphere endpoint or method")
}

func (h *Handler) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := h.repo.EnsureBootstrapped(ctx); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	activeRealmID := h.repo.ResolveRealmID(ctx, r.URL.Query().Get("realm_id"))
	bypassCache := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"

	writeRawOverview := func(raw []byte, etag string) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, no-cache")
		if strings.TrimSpace(r.Header.Get("If-None-Match")) == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}

	startOverviewFlight := func(epoch uint64, flight *overviewFlightCall) {
		runCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		go func() {
			defer cancel()
			raw, etag, err := h.buildOverviewJSON(runCtx, activeRealmID)
			completedAt := time.Now()
			h.overviewMu.Lock()
			flight.raw = raw
			flight.etag = etag
			flight.err = err
			if h.overviewFlights[activeRealmID] == flight {
				delete(h.overviewFlights, activeRealmID)
			}
			if err == nil && len(raw) > 0 && h.overviewEpoch == epoch {
				if h.overviewCache == nil {
					h.overviewCache = make(map[string]cachedOverviewEntry)
				}
				h.overviewCache[activeRealmID] = cachedOverviewEntry{
					raw:        raw,
					etag:       etag,
					freshUntil: completedAt.Add(overviewFreshTTL),
					staleUntil: completedAt.Add(overviewStaleTTL),
				}
			}
			close(flight.done)
			h.overviewMu.Unlock()
		}()
	}

	if !bypassCache {
		now := time.Now()
		h.overviewMu.Lock()
		if entry, ok := h.overviewCache[activeRealmID]; ok && now.Before(entry.staleUntil) {
			var bgFlight *overviewFlightCall
			bgEpoch := h.overviewEpoch
			if !now.Before(entry.freshUntil) {
				if h.overviewFlights == nil {
					h.overviewFlights = make(map[string]*overviewFlightCall)
				}
				if _, running := h.overviewFlights[activeRealmID]; !running {
					bgFlight = &overviewFlightCall{done: make(chan struct{})}
					h.overviewFlights[activeRealmID] = bgFlight
				}
			}
			h.overviewMu.Unlock()
			if bgFlight != nil {
				startOverviewFlight(bgEpoch, bgFlight)
			}
			writeRawOverview(entry.raw, entry.etag)
			return
		}
		if existing, ok := h.overviewFlights[activeRealmID]; ok {
			h.overviewMu.Unlock()
			select {
			case <-existing.done:
				if existing.err != nil {
					writeErr(w, http.StatusInternalServerError, existing.err.Error())
					return
				}
				writeRawOverview(existing.raw, existing.etag)
			case <-ctx.Done():
			}
			return
		}
		flight := &overviewFlightCall{done: make(chan struct{})}
		if h.overviewFlights == nil {
			h.overviewFlights = make(map[string]*overviewFlightCall)
		}
		h.overviewFlights[activeRealmID] = flight
		epoch := h.overviewEpoch
		h.overviewMu.Unlock()

		startOverviewFlight(epoch, flight)

		select {
		case <-flight.done:
			if flight.err != nil {
				writeErr(w, http.StatusInternalServerError, flight.err.Error())
				return
			}
			writeRawOverview(flight.raw, flight.etag)
		case <-ctx.Done():
		}
		return
	}

	h.overviewMu.Lock()
	epoch := h.overviewEpoch
	h.overviewMu.Unlock()
	raw, etag, err := h.buildOverviewJSON(ctx, activeRealmID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	completedAt := time.Now()
	h.overviewMu.Lock()
	if h.overviewEpoch == epoch {
		if h.overviewCache == nil {
			h.overviewCache = make(map[string]cachedOverviewEntry)
		}
		h.overviewCache[activeRealmID] = cachedOverviewEntry{
			raw:        raw,
			etag:       etag,
			freshUntil: completedAt.Add(overviewFreshTTL),
			staleUntil: completedAt.Add(overviewStaleTTL),
		}
	}
	h.overviewMu.Unlock()
	writeRawOverview(raw, etag)
}

func (h *Handler) handleSayDoGap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := h.repo.EnsureBootstrapped(ctx); err != nil {
		writeDomainErr(w, err)
		return
	}
	realmRef := r.URL.Query().Get("realm_id")
	activeRealmID := h.repo.ResolveRealmID(ctx, realmRef)
	days := 14
	if rawDays := r.URL.Query().Get("days"); rawDays != "" {
		if n, err := strconv.Atoi(rawDays); err == nil && n > 0 {
			days = n
		}
	}
	bypassCache := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	cacheKey := activeRealmID + "\x00" + strconv.Itoa(days)

	writeRawSayDo := func(raw []byte, etag string) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, no-cache")
		if strings.TrimSpace(r.Header.Get("If-None-Match")) == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}

	buildSayDo := func(runCtx context.Context) ([]byte, string, error) {
		report, err := h.repo.ComputeSayDoGap(runCtx, activeRealmID, days)
		if err != nil {
			return nil, "", err
		}
		raw, err := jsoncodec.MarshalDeterministic(report)
		if err != nil {
			return nil, "", err
		}
		sum := sha256.Sum256(raw)
		etag := `W/"` + hex.EncodeToString(sum[:8]) + `"`
		return raw, etag, nil
	}

	startFlight := func(epoch uint64, flight *sayDoFlightCall) {
		runCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		go func() {
			defer cancel()
			raw, etag, err := buildSayDo(runCtx)
			completedAt := time.Now()
			h.sayDoMu.Lock()
			flight.raw = raw
			flight.etag = etag
			flight.err = err
			if h.sayDoFlights[cacheKey] == flight {
				delete(h.sayDoFlights, cacheKey)
			}
			if err == nil && len(raw) > 0 && h.sayDoEpoch == epoch {
				if h.sayDoCache == nil {
					h.sayDoCache = make(map[string]cachedSayDoEntry)
				}
				h.sayDoCache[cacheKey] = cachedSayDoEntry{
					raw:        raw,
					etag:       etag,
					freshUntil: completedAt.Add(sayDoFreshTTL),
					staleUntil: completedAt.Add(sayDoStaleTTL),
				}
			}
			close(flight.done)
			h.sayDoMu.Unlock()
		}()
	}

	if !bypassCache {
		now := time.Now()
		h.sayDoMu.Lock()
		if entry, ok := h.sayDoCache[cacheKey]; ok && now.Before(entry.staleUntil) {
			var bgFlight *sayDoFlightCall
			bgEpoch := h.sayDoEpoch
			if !now.Before(entry.freshUntil) {
				if h.sayDoFlights == nil {
					h.sayDoFlights = make(map[string]*sayDoFlightCall)
				}
				if _, running := h.sayDoFlights[cacheKey]; !running {
					bgFlight = &sayDoFlightCall{done: make(chan struct{})}
					h.sayDoFlights[cacheKey] = bgFlight
				}
			}
			h.sayDoMu.Unlock()
			if bgFlight != nil {
				startFlight(bgEpoch, bgFlight)
			}
			writeRawSayDo(entry.raw, entry.etag)
			return
		}
		if existing, ok := h.sayDoFlights[cacheKey]; ok {
			h.sayDoMu.Unlock()
			select {
			case <-existing.done:
				if existing.err != nil {
					writeDomainErr(w, existing.err)
					return
				}
				writeRawSayDo(existing.raw, existing.etag)
			case <-ctx.Done():
			}
			return
		}
		flight := &sayDoFlightCall{done: make(chan struct{})}
		if h.sayDoFlights == nil {
			h.sayDoFlights = make(map[string]*sayDoFlightCall)
		}
		h.sayDoFlights[cacheKey] = flight
		epoch := h.sayDoEpoch
		h.sayDoMu.Unlock()

		startFlight(epoch, flight)
		select {
		case <-flight.done:
			if flight.err != nil {
				writeDomainErr(w, flight.err)
				return
			}
			writeRawSayDo(flight.raw, flight.etag)
		case <-ctx.Done():
		}
		return
	}

	h.sayDoMu.Lock()
	epoch := h.sayDoEpoch
	h.sayDoMu.Unlock()
	raw, etag, err := buildSayDo(ctx)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	completedAt := time.Now()
	h.sayDoMu.Lock()
	if h.sayDoEpoch == epoch {
		if h.sayDoCache == nil {
			h.sayDoCache = make(map[string]cachedSayDoEntry)
		}
		h.sayDoCache[cacheKey] = cachedSayDoEntry{
			raw:        raw,
			etag:       etag,
			freshUntil: completedAt.Add(sayDoFreshTTL),
			staleUntil: completedAt.Add(sayDoStaleTTL),
		}
	}
	h.sayDoMu.Unlock()
	writeRawSayDo(raw, etag)
}

func (h *Handler) buildOverviewJSON(ctx context.Context, activeRealmID string) ([]byte, string, error) {
	identity, _ := h.repo.GetIdentity(ctx)
	meta, _ := h.repo.GetMeta(ctx)
	realms, _ := h.repo.ListRealms(ctx)

	allEntities, _ := h.repo.ListEntities(ctx, "")
	allPrinciples, _ := h.repo.ListPrinciples(ctx, "", true)
	allMemories, _ := h.repo.ListMemories(ctx, "", 500)

	// Reuse full-scope slices when activeRealmID is empty instead of querying SQLite twice.
	var entities []Entity
	var principles []Principle
	var memories []Memory
	if activeRealmID == "" {
		entities = allEntities
		principles = allPrinciples
		if len(allMemories) > 120 {
			memories = allMemories[:120]
		} else {
			memories = allMemories
		}
	} else {
		entities, _ = h.repo.ListEntities(ctx, activeRealmID)
		principles, _ = h.repo.ListPrinciples(ctx, activeRealmID, true)
		memories, _ = h.repo.ListMemories(ctx, activeRealmID, 120)
	}
	relations, _ := h.repo.ListRelations(ctx, activeRealmID)
	proposals, _ := h.repo.ListProposals(ctx, activeRealmID, "pending")

	liveSessions, liveTodos := h.collectLiveSignals(ctx, realms, activeRealmID)
	checksum := h.repo.ComputeFastVaultChecksum(ctx, identity, meta, realms, allEntities, allPrinciples, allMemories, relations)

	// Compute vitality score per realm and overall sync gauge (0..100)
	realmVitality := map[string]float64{}
	for _, rm := range realms {
		ec, pc, mc := 0, 0, 0
		for _, e := range allEntities {
			if e.RealmID == rm.ID {
				ec++
			}
		}
		for _, p := range allPrinciples {
			if p.Active && (p.RealmID == rm.ID || p.RealmID == "") {
				pc++
			}
		}
		for _, m := range allMemories {
			if m.RealmID == rm.ID {
				mc++
			}
		}
		score := math.Min(100, 12+float64(ec)*2.4+float64(pc)*6.5+float64(mc)*3.2)
		if ec == 0 && mc == 0 && pc == 0 {
			score = 10
		}
		realmVitality[rm.ID] = math.Round(score)
	}

	syncScore := 18.0
	if activeRealmID != "" {
		if v, ok := realmVitality[activeRealmID]; ok {
			syncScore = v
		}
	} else {
		syncScore = math.Min(100, 18+float64(len(allEntities))*1.6+float64(len(allPrinciples))*5.5+float64(len(allMemories))*2.5+float64(meta.TotalConfirmed)*2.0)
		syncScore = math.Round(syncScore)
	}

	decStats, _ := h.repo.ComputeDecisionStats(ctx, activeRealmID)
	allPacks, _ := h.repo.ListPreFlightPacks(ctx, activeRealmID, "all")
	allPacks = pinFailedPreFlightPacksFirst(allPacks)
	pendingCount := 0
	overviewPacks := make([]PreFlightPack, 0, minInt(len(allPacks), 40))
	for _, p := range allPacks {
		if strings.EqualFold(p.ExecutionStatus, "failed") {
			overviewPacks = append(overviewPacks, p)
			if strings.EqualFold(p.Status, "pending") {
				pendingCount++
			}
		}
	}
	for _, p := range allPacks {
		if strings.EqualFold(p.ExecutionStatus, "failed") {
			continue
		}
		if strings.EqualFold(p.Status, "pending") {
			pendingCount++
			overviewPacks = append(overviewPacks, p)
		}
	}
	for _, p := range allPacks {
		if len(overviewPacks) >= 40 {
			break
		}
		if !strings.EqualFold(p.Status, "pending") && !strings.EqualFold(p.ExecutionStatus, "failed") {
			overviewPacks = append(overviewPacks, p)
		}
	}
	mounts, _ := h.repo.ListToolMounts(ctx, activeRealmID)
	connectorsCount := h.repo.ConnectorCount()
	loopsResp, _ := h.repo.ComputeOpenLoops(ctx, activeRealmID)
	crossConflicts := h.repo.BuildCrossRealmScheduleHints(ctx, activeRealmID)
	unreadSelfMessages, selfDraftCount, selfLatestThoughtAt := h.selfOverviewSignals(ctx)

	resp := OverviewResponse{
		OK:                  true,
		ActiveRealmID:       activeRealmID,
		Identity:            identity,
		Meta:                meta,
		Realms:              nonNilSlice(realms),
		Entities:            nonNilSlice(entities),
		Relations:           nonNilSlice(relations),
		Memories:            nonNilSlice(memories),
		Principles:          nonNilSlice(principles),
		Proposals:           nonNilSlice(proposals),
		LiveSessions:        nonNilSlice(liveSessions),
		LiveTodos:           nonNilSlice(liveTodos),
		CrossRealmConflicts: nonNilSlice(crossConflicts),
		Mounts:              nonNilSlice(mounts),
		ConnectorsCount:     connectorsCount,
		PreFlightPacks:      nonNilSlice(overviewPacks),
		VaultChecksum:       checksum,
		Stats: OverviewStats{
			RealmCount:            len(realms),
			EntityCount:           len(entities),
			RelationCount:         len(relations),
			MemoryCount:           len(memories),
			PrincipleCount:        len(principles),
			PendingProposals:      len(proposals),
			LiveSessionCount:      len(liveSessions),
			OpenTodoCount:         len(liveTodos),
			SyncScore:             syncScore,
			RealmVitality:         realmVitality,
			RealCalibrationRate:   decStats.AccuracyRate,
			CalibratedDecisions:   decStats.CalibratedCount,
			DueDecisionCount:      decStats.PendingDueCount,
			PendingPreFlightCount: pendingCount,
			OpenLoopCount:         loopsResp.Counts["total"],
			UnreadSelfMessages:    unreadSelfMessages,
			SelfDraftCount:        selfDraftCount,
			SelfLatestThoughtAt:   selfLatestThoughtAt,
		},
		GeneratedAt: h.repo.nowRFC3339(),
	}
	raw, err := jsoncodec.MarshalDeterministic(resp)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(raw)
	etag := `W/"` + hex.EncodeToString(sum[:8]) + `"`
	return raw, etag, nil
}

func (h *Handler) selfOverviewSignals(ctx context.Context) (unread int, drafts int, latestThoughtAt int64) {
	if h == nil || h.repo == nil || h.store == nil {
		return 0, 0, 0
	}
	s, err := h.repo.loadSelf(ctx)
	if err != nil || s.Generation == 0 || s.Paused {
		return 0, 0, 0
	}
	if box := s.attention.Mailbox; box != "" {
		_ = h.store.DB().QueryRowContext(ctx, `SELECT count(*) FROM noosphere_messages WHERE mailbox=? AND read_at=0`, box).Scan(&unread)
	}
	for _, t := range s.attention.Topics {
		if strings.TrimSpace(t.Draft) != "" {
			drafts++
		}
		if t.Checked > latestThoughtAt {
			latestThoughtAt = t.Checked
		}
	}
	return unread, drafts, latestThoughtAt
}

func (h *Handler) collectLiveSignals(ctx context.Context, realms []Realm, activeRealmID string) ([]LiveSessionLink, []LiveTodoLink) {
	if h.store == nil {
		return nil, nil
	}

	var matchedSpecs []matchedProjectSpec
	if activeRealmID != "" {
		for _, rm := range realms {
			if rm.ID == activeRealmID {
				matchedSpecs = h.repo.findMatchedProjects(ctx, rm)
				break
			}
		}
	} else {
		for _, rm := range realms {
			matchedSpecs = append(matchedSpecs, h.repo.findMatchedProjects(ctx, rm)...)
		}
	}

	liveSessions := make([]LiveSessionLink, 0, 16)
	if sessions, err := h.store.ListSessions(ctx, ""); err == nil {
		for _, s := range sessions {
			if eph, _ := s["ephemeral"].(bool); eph {
				continue
			}
			if arch, _ := s["archived"].(bool); arch {
				continue
			}
			projName, _ := s["project_name"].(string)
			ws, _ := s["workspace"].(string)
			if activeRealmID != "" {
				if len(matchedSpecs) == 0 || !sessionMatchesRealmProjects(projName, ws, matchedSpecs) {
					continue
				}
			} else if len(matchedSpecs) > 0 && !sessionMatchesRealmProjects(projName, ws, matchedSpecs) {
				continue
			}
			agentID, _ := s["agent_id"].(string)
			sessID, _ := s["id"].(string)
			title, _ := s["title"].(string)
			status, _ := s["status"].(string)
			updated, _ := s["updated_at"].(string)
			if strings.TrimSpace(title) == "" {
				title = sessID
			}
			liveSessions = append(liveSessions, LiveSessionLink{
				Key:         agentID + "::" + sessID,
				AgentID:     agentID,
				SessionID:   sessID,
				Title:       title,
				Status:      status,
				ProjectName: projName,
				UpdatedAt:   updated,
			})
		}
		sort.SliceStable(liveSessions, func(i, j int) bool {
			return liveSessions[i].UpdatedAt > liveSessions[j].UpdatedAt
		})
		if len(liveSessions) > 20 {
			liveSessions = liveSessions[:20]
		}
	}

	liveTodos := make([]LiveTodoLink, 0, 20)
	if activeRealmID == "" || activeRealmID == "realm_work" {
		if items, _, err := settingsapi.ListTodos(ctx, h.store); err == nil {
			for _, it := range items {
				if strings.EqualFold(strings.TrimSpace(it.Status), "done") {
					continue
				}
				liveTodos = append(liveTodos, LiveTodoLink{
					ID:               it.ID,
					Source:           "personal",
					Text:             it.Text,
					Priority:         it.Priority,
					DueDate:          it.DueDate,
					Owner:            it.Owner,
					ProjectKey:       it.ProjectKey,
					Note:             it.Note,
					LinkedSessionKey: it.LinkedSessionKey,
					SourcePath:       it.SourcePath,
					LastDecision:     it.LastDecision,
				})
			}
		}
		if mItems, _, err := meetings.ListActionItems(ctx, h.store, "open"); err == nil {
			for _, it := range mItems {
				liveTodos = append(liveTodos, LiveTodoLink{
					ID:               it.ID,
					Source:           "meeting",
					MeetingID:        it.MeetingID,
					MeetingTitle:     it.MeetingTitle,
					Text:             it.Text,
					Priority:         it.Priority,
					DueDate:          it.DueDate,
					Owner:            it.Owner,
					ProjectKey:       it.ProjectKey,
					Note:             it.Note,
					LinkedSessionKey: it.LinkedSessionKey,
					SourcePath:       it.SourcePath,
					LastDecision:     it.LastDecision,
				})
			}
		}
	}

	prioRank := map[string]int{"high": 0, "medium": 1, "low": 2}
	sort.SliceStable(liveTodos, func(i, j int) bool {
		ri, rj := prioRank[liveTodos[i].Priority], prioRank[liveTodos[j].Priority]
		if ri != rj {
			return ri < rj
		}
		return liveTodos[i].DueDate < liveTodos[j].DueDate
	})
	if len(liveTodos) > 18 {
		liveTodos = liveTodos[:18]
	}

	return liveSessions, liveTodos
}

func pinFailedPreFlightPacksFirst(items []PreFlightPack) []PreFlightPack {
	if len(items) < 2 {
		return items
	}
	failedCount := 0
	for _, item := range items {
		if strings.EqualFold(item.ExecutionStatus, "failed") {
			failedCount++
		}
	}
	if failedCount == 0 || failedCount == len(items) {
		return items
	}
	out := make([]PreFlightPack, 0, len(items))
	for _, item := range items {
		if strings.EqualFold(item.ExecutionStatus, "failed") {
			out = append(out, item)
		}
	}
	for _, item := range items {
		if !strings.EqualFold(item.ExecutionStatus, "failed") {
			out = append(out, item)
		}
	}
	return out
}

func decodeBody(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("empty request body")
	}
	defer r.Body.Close()
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20)).Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := jsoncodec.MarshalWrite(w, payload); err == nil {
		_, _ = w.Write([]byte{'\n'})
	}
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func writeDomainErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrInvalidInput):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}
