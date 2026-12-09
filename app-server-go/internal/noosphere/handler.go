package noosphere

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/auth"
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

	bgMu     sync.Mutex
	bgCancel context.CancelFunc
	bgDone   chan struct{}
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
				h.repo.EvaluateStandingOrdersForEvent(evCtx, "meeting_redline", wh.Headline, wh.Detail, wh.RealmID, nil, h.getIMSender(), h.getWarRoomDelegator())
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

	go func() {
		defer close(done)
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
	if h.auth != nil {
		if authErr := h.auth.AuthorizeBrowser(r); authErr != nil {
			writeErr(w, authErr.Status, authErr.Error())
			return
		}
	}
	sub := strings.TrimPrefix(r.URL.Path, BasePath)
	sub = strings.TrimRight(sub, "/")

	switch {
	case sub == "" || sub == "/overview":
		if r.Method == http.MethodGet {
			h.handleOverview(w, r)
			return
		}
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
	case sub == "/preflight":
		switch r.Method {
		case http.MethodGet:
			items, err := h.repo.ListPreFlightPacks(r.Context(), r.URL.Query().Get("realm_id"), r.URL.Query().Get("status"))
			if err != nil {
				writeDomainErr(w, err)
				return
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
			updated, err := h.repo.ActOnPreFlightPack(r.Context(), packID, req)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			h.notifyChanged(r.Context(), "preflight", updated.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pack": updated})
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
			h.notifyChanged(r.Context(), "preflight", updated.RealmID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pack": updated})
			return
		}
	case sub == "/dream" || sub == "/dream/runs":
		if r.Method == http.MethodGet {
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if limit <= 0 {
				limit = 8
			}
			runs, err := h.repo.ListDreamRuns(r.Context(), r.URL.Query().Get("realm_id"), limit)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": nonNilSlice(runs), "total": len(runs)})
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
			realmRef := r.URL.Query().Get("realm_id")
			days := 14
			if raw := r.URL.Query().Get("days"); raw != "" {
				if n, err := strconv.Atoi(raw); err == nil && n > 0 {
					days = n
				}
			}
			report, err := h.repo.ComputeSayDoGap(r.Context(), realmRef, days)
			if err != nil {
				writeDomainErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, report)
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

	identity, _ := h.repo.GetIdentity(ctx)
	meta, _ := h.repo.GetMeta(ctx)
	realms, _ := h.repo.ListRealms(ctx)

	allEntities, _ := h.repo.ListEntities(ctx, "")
	allPrinciples, _ := h.repo.ListPrinciples(ctx, "", true)
	allMemories, _ := h.repo.ListMemories(ctx, "", 500)

	entities, _ := h.repo.ListEntities(ctx, activeRealmID)
	relations, _ := h.repo.ListRelations(ctx, activeRealmID)
	memories, _ := h.repo.ListMemories(ctx, activeRealmID, 120)
	principles, _ := h.repo.ListPrinciples(ctx, activeRealmID, true)
	proposals, _ := h.repo.ListProposals(ctx, activeRealmID, "pending")

	liveSessions, liveTodos := h.collectLiveSignals(ctx, realms, activeRealmID)
	vaultSnap, _ := h.repo.ExportVault(ctx)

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

	checksum := vaultSnap.Checksum
	if len(checksum) > 16 {
		checksum = checksum[:16]
	}

	decStats, _ := h.repo.ComputeDecisionStats(ctx, activeRealmID)
	pendingPacks, _ := h.repo.ListPreFlightPacks(ctx, activeRealmID, "pending")
	loopsResp, _ := h.repo.ComputeOpenLoops(ctx, activeRealmID)
	crossConflicts := h.repo.BuildCrossRealmScheduleHints(ctx, activeRealmID)

	writeJSON(w, http.StatusOK, OverviewResponse{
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
			PendingPreFlightCount: len(pendingPacks),
			OpenLoopCount:         loopsResp.Counts["total"],
		},
		GeneratedAt: h.repo.nowRFC3339(),
	})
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
	_ = json.NewEncoder(w).Encode(payload)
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
