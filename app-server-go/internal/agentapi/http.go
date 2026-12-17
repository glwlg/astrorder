package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/blackboard"
	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
)

func (h *Handler) Invoke(ctx context.Context, capability string, payload map[string]any) (any, error) {
	return h.invoke(ctx, capability, payload, nil)
}

func (h *Handler) invoke(ctx context.Context, capability string, payload map[string]any, verifiedCaller **Caller) (any, error) {
	if payload == nil {
		payload = map[string]any{}
	}

	// If caller is provided, parse and validate it, and inject verified caller metadata
	if rawCaller, hasCaller := payload["caller"]; hasCaller {
		if rawCaller == nil {
			return nil, NewAgentApiError("invalid_caller", "caller cannot be null")
		}
		caller, err := ParseCaller(rawCaller)
		if err != nil {
			return nil, err
		}
		if _, vErr := h.ValidateCaller(ctx, caller); vErr != nil {
			return nil, vErr
		}
		if verifiedCaller != nil {
			*verifiedCaller = caller
		}

		// Check all 5 caller_* fields if already present in payload: reject null, non-string, empty, or conflict
		checkCallerField := func(fieldName, expected string) error {
			if rawVal, exists := payload[fieldName]; exists {
				if rawVal == nil {
					return NewAgentApiError("invalid_caller", fmt.Sprintf("%s cannot be null", fieldName))
				}
				strVal, ok := rawVal.(string)
				if !ok || strVal == "" {
					return NewAgentApiError("invalid_caller", fmt.Sprintf("%s must be a non-empty string", fieldName))
				}
				if strVal != expected {
					return NewAgentApiError("invalid_caller", fmt.Sprintf("%s conflicts with caller (%s != %s)", fieldName, strVal, expected))
				}
			}
			return nil
		}

		if err := checkCallerField("caller_agent_id", caller.AgentID); err != nil {
			return nil, err
		}
		if err := checkCallerField("caller_session_id", caller.SessionID); err != nil {
			return nil, err
		}
		if err := checkCallerField("caller_connection_id", caller.ConnectionID); err != nil {
			return nil, err
		}
		if err := checkCallerField("caller_profile_name", caller.ProfileName); err != nil {
			return nil, err
		}
		if err := checkCallerField("caller_runtime", caller.Runtime); err != nil {
			return nil, err
		}

		// Check session_key if present: must not be null/empty/non-string
		callerSK := caller.AgentID + "::" + caller.SessionID
		if rawSK, exists := payload["session_key"]; exists {
			if rawSK == nil {
				return nil, NewAgentApiError("invalid_input", "session_key cannot be null")
			}
			skStr, ok := rawSK.(string)
			if !ok || skStr == "" {
				return nil, NewAgentApiError("invalid_input", "session_key must be a non-empty string")
			}
			if strings.Contains(skStr, "::") && !strings.HasPrefix(skStr, "group::") && !strings.HasPrefix(skStr, "swarm::") {
				if skStr != callerSK {
					return nil, NewAgentApiError("invalid_caller", fmt.Sprintf("session_key '%s' conflicts with caller '%s'", skStr, callerSK))
				}
			}
		}

		payload["caller_agent_id"] = caller.AgentID
		payload["caller_session_id"] = caller.SessionID
		payload["caller_connection_id"] = caller.ConnectionID
		payload["caller_profile_name"] = caller.ProfileName
		payload["caller_runtime"] = caller.Runtime

		// Distinguish collaboration capabilities (blackboard/telemetry/swarm) from management commands
		isBlackboard := strings.HasPrefix(capability, "blackboard.")
		isSwarm := strings.HasPrefix(capability, "swarm.")
		isSchedules := strings.HasPrefix(capability, "schedules.")

		if isBlackboard {
			// Only default session_key = callerSK when namespace, session_key, group_id, and parent_key are ALL absent
			hasNS := payload["namespace"] != nil && payload["namespace"] != ""
			hasSK := payload["session_key"] != nil && payload["session_key"] != ""
			hasGroup := payload["group_id"] != nil && payload["group_id"] != ""
			hasParent := payload["parent_key"] != nil && payload["parent_key"] != ""
			if !hasNS && !hasSK && !hasGroup && !hasParent {
				payload["session_key"] = callerSK
			}
			// Note: blackboard payload["key"] is dictionary data key (e.g. 'dataset::row'), NEVER check against callerSK!
		} else if isSwarm {
			// In swarm.telemetry.report, "key" is the worker reporting key
			if capability == "swarm.telemetry.report" {
				if rawKey, ok := payload["key"].(string); ok && rawKey != "" {
					if rawKey != callerSK {
						return nil, NewAgentApiError("invalid_caller", fmt.Sprintf("swarm.telemetry.report key '%s' conflicts with caller '%s'", rawKey, callerSK))
					}
				} else {
					payload["key"] = callerSK
				}
			}
			// In swarm.telemetry.get, caller CAN inspect other workers' telemetry, do not restrict key != callerSK
			if capability == "swarm.telemetry.get" {
				if rawKey, ok := payload["key"].(string); !ok || rawKey == "" {
					payload["key"] = callerSK
				}
			}
			// Lock ownership and SOS worker identity are bound to the verified
			// caller unless an explicit value is supplied. Conflicting explicit
			// values are rejected so one agent cannot act as another.
			switch capability {
			case "swarm.lock.acquire", "swarm.lock.release":
				if rawOwner, ok := payload["owner_key"].(string); ok && strings.TrimSpace(rawOwner) != "" {
					if rawOwner != callerSK {
						return nil, NewAgentApiError("invalid_caller", fmt.Sprintf("%s owner_key '%s' conflicts with caller '%s'", capability, rawOwner, callerSK))
					}
				} else {
					payload["owner_key"] = callerSK
				}
			case "swarm.sos.escalate":
				if rawKey, ok := payload["key"].(string); ok && strings.TrimSpace(rawKey) != "" {
					if rawKey != callerSK {
						return nil, NewAgentApiError("invalid_caller", fmt.Sprintf("swarm.sos.escalate key '%s' conflicts with caller '%s'", rawKey, callerSK))
					}
				} else {
					payload["key"] = callerSK
				}
			}
		}

		if isBlackboard || isSwarm || isSchedules {
			if aid, ok := payload["agent_id"].(string); ok && aid != "" && aid != caller.AgentID {
				return nil, NewAgentApiError("invalid_caller", fmt.Sprintf("agent_id '%s' conflicts with caller agent '%s'", aid, caller.AgentID))
			}
			if sid, ok := payload["session_id"].(string); ok && sid != "" && sid != caller.SessionID {
				return nil, NewAgentApiError("invalid_caller", fmt.Sprintf("session_id '%s' conflicts with caller session '%s'", sid, caller.SessionID))
			}
		}
	}

	if strings.HasPrefix(capability, "mind.") && !noosphere.IsPluginEnabled(ctx, h.options.Store) {
		return nil, NewAgentApiError("plugin_disabled", "插件「识海」已停用（workspace-noosphere）")
	}

	switch capability {
	case "catalog.list":
		return map[string]any{"items": h.buildCatalog(ctx)}, nil
	case "agents.list":
		return h.invokeAgentsList(ctx, payload)
	case "machines.list":
		return h.invokeMachinesList(ctx, payload)
	case "projects.list":
		return h.invokeProjectsList(ctx, payload)
	case "projects.create":
		return h.invokeProjectsCreate(ctx, payload)
	case "projects.rename":
		return h.invokeProjectsRename(ctx, payload)
	case "projects.update":
		return h.invokeProjectsUpdate(ctx, payload)
	case "sessions.list":
		return h.invokeSessionsList(ctx, payload)
	case "sessions.search":
		return h.invokeSessionsSearch(ctx, payload)
	case "sessions.read":
		return h.invokeSessionsRead(ctx, payload)
	case "sessions.digest":
		return h.invokeSessionsDigest(ctx, payload)
	case "sessions.create":
		return h.invokeSessionsCreate(ctx, payload)
	case "sessions.delete":
		return h.invokeSessionsDelete(ctx, payload)
	case "sessions.archive":
		return h.invokeSessionsArchive(ctx, payload)
	case "sessions.unarchive":
		return h.invokeSessionsUnarchive(ctx, payload)
	case "sessions.handoff":
		return h.invokeSessionsHandoff(ctx, payload)
	case "sessions.tree":
		return h.invokeSessionsTree(ctx, payload)
	case "sessions.send":
		return h.invokeSessionsSend(ctx, payload)
	case "sessions.stop":
		return h.invokeSessionsStop(ctx, payload)
	case "sessions.delegate":
		return h.invokeSessionsDelegate(ctx, payload)
	case "sessions.operation":
		return h.invokeSessionsOperation(ctx, payload)
	case "sessions.watch":
		return h.invokeSessionsWatch(ctx, payload)
	case "sessions.unwatch":
		return h.invokeSessionsUnwatch(ctx, payload)
	case "sessions.watches":
		return h.invokeSessionsWatches(ctx, payload)
	case "plugins.list":
		return h.invokePluginsList(ctx, payload)
	case "plugins.configure":
		return h.invokePluginsConfigure(ctx, payload)
	case "plugins.open":
		return h.invokePluginsOpen(ctx, payload)
	case "plugins.close":
		return h.invokePluginsClose(ctx, payload)
	case "machines.dispatch":
		return h.invokeMachinesDispatch(ctx, payload)
	case "monitor.sessions.add":
		return h.invokeMonitorSessionsAdd(ctx, payload)
	case "monitor.sessions.remove":
		return h.invokeMonitorSessionsRemove(ctx, payload)
	case "monitor.layout.set":
		return h.invokeMonitorLayoutSet(ctx, payload)
	case "browser.run":
		return h.invokeBrowserRun(ctx, payload)
	case "browser.screenshot":
		return h.invokeBrowserScreenshot(ctx, payload)
	case "browser.visual_check":
		return h.invokeBrowserVisualCheck(ctx, payload)
	case "browser.cdp":
		return h.invokeBrowserCDP(ctx, payload)
	case "browser.action":
		return h.invokeBrowserAction(ctx, payload)
	case "blackboard.get":
		return h.blackboard.Get(ctx, payload)
	case "blackboard.set":
		return h.blackboard.Set(ctx, payload)
	case "blackboard.delete":
		return h.blackboard.Delete(ctx, payload)
	case "blackboard.auto_render":
		return h.blackboard.AutoRender(ctx, payload)
	case "blackboard.components.list":
		return map[string]any{"items": blackboard.Catalog}, nil
	case "blackboard.component.schema":
		return h.invokeBlackboardComponentSchema(ctx, payload)
	case "swarm.milestone.declare":
		return h.swarm.MilestoneDeclare(ctx, payload)
	case "swarm.milestone.resolve":
		return h.swarm.MilestoneResolve(ctx, payload)
	case "swarm.milestone.list":
		return h.swarm.MilestoneList(ctx)
	case "swarm.telemetry.report":
		return h.swarm.TelemetryReport(ctx, payload)
	case "swarm.telemetry.get":
		return h.swarm.TelemetryGet(ctx, payload)
	case "swarm.sos.escalate":
		return h.swarm.SOSEscalate(ctx, payload)
	case "swarm.sos.list":
		return h.swarm.SOSList(ctx)
	case "swarm.sos.resolve":
		return h.swarm.SOSResolve(ctx, payload)
	case "swarm.lock.acquire":
		return h.swarm.LockAcquire(ctx, payload)
	case "swarm.lock.release":
		return h.swarm.LockRelease(ctx, payload)
	case "swarm.lock.list":
		return h.swarm.LockList(ctx)
	case "bots.list":
		return h.invokeBotsList(ctx, payload)
	case "bots.invoke":
		return h.invokeBotsInvoke(ctx, payload)
	case "schedules.list":
		return h.invokeSchedulesList(ctx, payload)
	case "schedules.create":
		return h.invokeSchedulesCreate(ctx, payload)
	case "schedules.update":
		return h.invokeSchedulesUpdate(ctx, payload)
	case "schedules.delete":
		return h.invokeSchedulesDelete(ctx, payload)
	case "todos.list":
		return h.invokeTodosList(ctx, payload)
	case "todos.create":
		return h.invokeTodosCreate(ctx, payload)
	case "todos.update":
		return h.invokeTodosUpdate(ctx, payload)
	case "todos.delete":
		return h.invokeTodosDelete(ctx, payload)
	case "todos.feedback":
		return h.invokeTodosFeedback(ctx, payload)
	case "todos.feedback.list":
		return h.invokeTodosFeedbackList(ctx, payload)
	case "meetings.list":
		return h.invokeMeetingsList(ctx, payload)
	case "meetings.get":
		return h.invokeMeetingsGet(ctx, payload)
	case "meetings.action_items.list":
		return h.invokeMeetingActionItemsList(ctx, payload)
	case "meetings.action_items.update":
		return h.invokeMeetingActionItemsUpdate(ctx, payload)
	case "meetings.action_items.delete":
		return h.invokeMeetingActionItemsDelete(ctx, payload)
	case "meetings.action_items.feedback":
		return h.invokeMeetingActionItemsFeedback(ctx, payload)
	case "mind.overview":
		return h.invokeMindOverview(ctx, payload)
	case "mind.identity.set":
		return h.invokeMindIdentitySet(ctx, payload)
	case "mind.realms.list":
		return h.invokeMindRealmsList(ctx, payload)
	case "mind.realms.upsert":
		return h.invokeMindRealmsUpsert(ctx, payload)
	case "mind.realms.projects":
		return h.invokeMindRealmsProjects(ctx, payload)
	case "mind.realms.migrate_session":
		return h.invokeMindRealmsMigrateSession(ctx, payload)
	case "mind.entities.list":
		return h.invokeMindEntitiesList(ctx, payload)
	case "mind.entities.get":
		return h.invokeMindEntitiesGet(ctx, payload)
	case "mind.entities.upsert":
		return h.invokeMindEntitiesUpsert(ctx, payload)
	case "mind.entities.delete":
		return h.invokeMindEntitiesDelete(ctx, payload)
	case "mind.relations.upsert":
		return h.invokeMindRelationsUpsert(ctx, payload)
	case "mind.relations.delete":
		return h.invokeMindRelationsDelete(ctx, payload)
	case "mind.memories.list":
		return h.invokeMindMemoriesList(ctx, payload)
	case "mind.memories.add":
		return h.invokeMindMemoriesAdd(ctx, payload)
	case "mind.memories.delete":
		return h.invokeMindMemoriesDelete(ctx, payload)
	case "mind.principles.list":
		return h.invokeMindPrinciplesList(ctx, payload)
	case "mind.principles.upsert":
		return h.invokeMindPrinciplesUpsert(ctx, payload)
	case "mind.principles.delete":
		return h.invokeMindPrinciplesDelete(ctx, payload)
	case "mind.schedule":
		return h.invokeMindSchedule(ctx, payload)
	case "mind.proposals.list":
		return h.invokeMindProposalsList(ctx, payload)
	case "mind.proposals.create":
		return h.invokeMindProposalsCreate(ctx, payload)
	case "mind.proposals.resolve":
		return h.invokeMindProposalsResolve(ctx, payload)
	case "mind.proposals.batch_resolve":
		return h.invokeMindProposalsBatchResolve(ctx, payload)
	case "mind.batch":
		return h.invokeMindBatch(ctx, payload)
	case "mind.capsule":
		return h.invokeMindCapsule(ctx, payload)
	case "mind.assimilate":
		return h.invokeMindAssimilate(ctx, payload)
	case "mind.mirror":
		return h.invokeMindMirror(ctx, payload)
	case "mind.loops":
		return h.invokeMindLoops(ctx, payload)
	case "mind.loops.resolve":
		return h.invokeMindLoopsResolve(ctx, payload)
	case "mind.briefing":
		return h.invokeMindBriefing(ctx, payload)
	case "mind.briefing.publish":
		return h.invokeMindBriefingPublish(ctx, payload)
	case "mind.council":
		return h.invokeMindCouncil(ctx, payload)
	case "mind.decisions.list":
		return h.invokeMindDecisionsList(ctx, payload)
	case "mind.decisions.log":
		return h.invokeMindDecisionsLog(ctx, payload)
	case "mind.decisions.calibrate":
		return h.invokeMindDecisionsCalibrate(ctx, payload)
	case "mind.preflight.list":
		return h.invokeMindPreFlightList(ctx, payload)
	case "mind.preflight.resolve":
		return h.invokeMindPreFlightResolve(ctx, payload)
	case "mind.preflight.reevaluate":
		return h.invokeMindPreFlightReevaluate(ctx, payload)
	case "mind.preflight.reconcile":
		return h.invokeMindPreFlightReconcile(ctx, payload)
	case "mind.cases.list":
		return h.invokeMindCasesList(ctx, payload)
	case "mind.cases.reset":
		return h.invokeMindCasesReset(ctx, payload)
	case "mind.mounts.list":
		return h.invokeMindMountsList(ctx, payload)
	case "mind.dream":
		return h.invokeMindDream(ctx, payload)
	case "mind.graphrag":
		return h.invokeMindGraphRAG(ctx, payload)
	case "mind.pulse":
		return h.invokeMindEntityPulse(ctx, payload)
	case "mind.domino":
		return h.invokeMindDomino(ctx, payload)
	case "mind.reflex.list":
		return h.invokeMindReflexList(ctx, payload)
	case "mind.reflex.run":
		return h.invokeMindReflexRun(ctx, payload)
	case "mind.ghostwrite":
		return h.invokeMindGhostwrite(ctx, payload)
	case "mind.style.samples.list":
		return h.invokeMindStyleSamplesList(ctx, payload)
	case "mind.style.samples.add":
		return h.invokeMindStyleSamplesAdd(ctx, payload)
	case "mind.style.samples.delete":
		return h.invokeMindStyleSamplesDelete(ctx, payload)
	case "mind.saydo":
		return h.invokeMindSayDoGap(ctx, payload)
	case "mind.warroom":
		return h.invokeMindWarRoom(ctx, payload)
	case "mind.copilot":
		return h.invokeMindCoPilot(ctx, payload)
	case "mind.recall":
		return h.invokeMindRecall(ctx, payload)
	case "mind.knowledge.list":
		return h.invokeMindKnowledgeList(ctx, payload)
	case "mind.knowledge.get":
		return h.invokeMindKnowledgeGet(ctx, payload)
	case "mind.knowledge.upsert":
		return h.invokeMindKnowledgeUpsert(ctx, payload)
	case "mind.knowledge.status":
		return h.invokeMindKnowledgeStatus(ctx, payload)
	case "mind.knowledge.delete":
		return h.invokeMindKnowledgeDelete(ctx, payload)
	case "workspace.watch.list":
		return h.invokeWorkspaceWatchList(ctx, payload)
	case "workspace.watch.add":
		return h.invokeWorkspaceWatchAdd(ctx, payload)
	case "workspace.watch.remove":
		return h.invokeWorkspaceWatchRemove(ctx, payload)
	case "governance.get":
		return h.invokeGovernanceGet(ctx, payload)
	case "governance.update":
		return h.invokeGovernanceUpdate(ctx, payload)
	case "gitlab.pipelines":
		return h.invokeGitLabPipelines(ctx, payload)
	case "gitlab.pipeline":
		return h.invokeGitLabPipeline(ctx, payload)
	case "gitlab.job_log":
		return h.invokeGitLabJobLog(ctx, payload)
	case "learning.status":
		return h.invokeLearningStatus(ctx, payload)
	case "learning.ingest":
		return h.invokeLearningIngest(ctx, payload)
	case "learning.update":
		return h.invokeLearningUpdate(ctx, payload)
	case "learning.scan":
		return h.invokeLearningScan(ctx, payload)
	case "secrets.list":
		return h.invokeSecretsList(ctx, payload)
	case "secrets.token":
		return h.invokeSecretsToken(ctx, payload)
	case "secrets.http":
		return h.invokeSecretsHTTP(ctx, payload)
	case "secrets.gateway":
		return h.invokeSecretsGateway(ctx, payload)
	case "secrets.exec_lease":
		return h.invokeSecretsExecLease(ctx, payload)
	case "ext.list":
		return h.invokeExtList(ctx)
	default:
		if strings.HasPrefix(capability, "ext.") {
			return h.invokeExtensionCapability(ctx, capability, payload)
		}
		return nil, NewAgentApiError("not_found", "Unknown capability")
	}
}
func agentJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func agentError(w http.ResponseWriter, err error) {
	code := 400
	var apiError *AgentApiError
	if errors.As(err, &apiError) && apiError.Code == "not_found" {
		code = 404
	}
	agentJSON(w, code, map[string]any{"detail": err.Error()})
}
func decodeAgent(w http.ResponseWriter, r *http.Request, value any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16000000))
	d.UseNumber()
	if err := d.Decode(value); err != nil {
		return errors.New("Invalid JSON")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("Invalid JSON")
	}
	return nil
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	if !Matches(r.Method, path) {
		agentJSON(w, 404, map[string]any{"detail": "Not Found"})
		return
	}
	// Retired MCP endpoints answer 410 before authentication so old clients get
	// an unambiguous retirement signal instead of a misleading auth error.
	if path == "/api/v1/agent/mcp" || (strings.HasPrefix(path, "/api/v1/agents/") && strings.HasSuffix(path, "/mcp")) {
		agentJSON(w, http.StatusGone, map[string]any{"detail": mcpRetiredMessage})
		return
	}
	if h.options.Authorizer == nil {
		agentJSON(w, 503, map[string]any{"detail": "Authentication is not configured"})
		return
	}
	if path == "/api/v1/blackboard" || path == "/api/v1/agent/usage" {
		if failure := h.options.Authorizer.AuthorizeBrowser(r); failure != nil {
			agentJSON(w, failure.Status, map[string]any{"detail": failure.Detail})
			return
		}
	} else {
		if _, failure := h.options.Authorizer.AuthorizeAgent(r); failure != nil {
			agentJSON(w, failure.Status, map[string]any{"detail": failure.Detail})
			return
		}
	}
	caller := r.Header.Get("x-astrorder-agent-id")
	var verifiedCaller *Caller
	invoke := func(capability string, payload map[string]any) (any, error) {
		if payload == nil {
			payload = map[string]any{}
		}
		if caller != "" && payload["caller_agent_id"] == nil {
			payload["caller_agent_id"] = caller
		}
		return h.invoke(r.Context(), capability, payload, &verifiedCaller)
	}
	switch {
	case path == "/api/v1/agent/catalog":
		agentJSON(w, 200, map[string]any{"items": h.buildCatalog(r.Context())})
	case path == "/api/v1/blackboard":
		namespace := r.URL.Query().Get("namespace")
		if namespace == "" {
			namespace = "global"
		}
		result, err := h.blackboard.Get(r.Context(), map[string]any{"namespace": namespace})
		if err != nil {
			agentError(w, err)
			return
		}
		agentJSON(w, 200, result)
	case path == "/api/v1/agent/usage":
		period := r.URL.Query().Get("range")
		if period == "" {
			period = "7d"
		}
		if period != "24h" && period != "7d" && period != "30d" && period != "all" {
			agentJSON(w, http.StatusBadRequest, map[string]any{"detail": "Invalid usage range"})
			return
		}
		report, err := h.options.Store.AgentUsage(r.Context(), period, time.Now())
		if err != nil {
			agentJSON(w, http.StatusInternalServerError, map[string]any{"detail": "Unable to read agent usage"})
			return
		}
		agentJSON(w, http.StatusOK, report)
	case path == "/api/v1/agent/invoke":
		var body struct {
			Capability string         `json:"capability"`
			Input      map[string]any `json:"input"`
		}
		if err := decodeAgent(w, r, &body); err != nil {
			agentError(w, err)
			return
		}
		if body.Capability == "" || len(body.Capability) > 128 {
			agentError(w, errors.New("Invalid capability"))
			return
		}
		started := time.Now()
		result, err := invoke(body.Capability, body.Input)
		if isAgentUsageRequest(r) {
			h.recordAgentUsage(r.Context(), body.Capability, verifiedCaller, started, err == nil)
		}
		if err != nil {
			agentError(w, err)
			return
		}
		agentJSON(w, 200, result)
	}
}

// The UI also calls /agent/invoke. CLI and headless API clients do not send
// browser fetch metadata or a browser session cookie.
func isAgentUsageRequest(r *http.Request) bool {
	if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Mode") != "" {
		return false
	}
	_, err := r.Cookie(auth.CookieName)
	return errors.Is(err, http.ErrNoCookie)
}

func (h *Handler) recordAgentUsage(ctx context.Context, capability string, caller *Caller, started time.Time, success bool) {
	known := false
	for _, item := range AllCapabilities {
		if item.ID == capability {
			known = true
			break
		}
	}
	if !known && (capability == "ext.list" || strings.HasPrefix(capability, "ext.")) {
		known = true
	}
	if !known {
		capability = "unknown"
	}
	record := store.AgentInvocation{Capability: capability, Success: success, Duration: time.Since(started), OccurredAt: time.Now()}
	if caller != nil {
		record.AgentID = caller.AgentID
		record.Runtime = caller.Runtime
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := h.options.Store.RecordAgentInvocation(recordCtx, record); err != nil {
		logger := h.options.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Error("record agent usage failed", "error", err)
	}
}
