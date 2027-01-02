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

type (
	principalContextKey      struct{}
	callerClaimsContextKey   struct{}
	verifiedCallerContextKey struct{}
	headerAgentIDContextKey  struct{}
)

type verifiedCallerContextValue struct {
	caller  *Caller
	session map[string]any
}

// WithPrincipal attaches the authenticated HTTP/channel principal to ctx.
func WithPrincipal(ctx context.Context, principal auth.Principal) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, principalContextKey{}, principal)
}

func principalFromContext(ctx context.Context) (auth.Principal, bool) {
	if ctx == nil {
		return "", false
	}
	p, ok := ctx.Value(principalContextKey{}).(auth.Principal)
	return p, ok && p != ""
}

// WithCallerClaims attaches cryptographically verified session token claims to ctx.
func WithCallerClaims(ctx context.Context, claims *auth.CallerClaims) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if claims == nil {
		return ctx
	}
	return context.WithValue(ctx, callerClaimsContextKey{}, claims)
}

func callerClaimsFromContext(ctx context.Context) *auth.CallerClaims {
	if ctx == nil {
		return nil
	}
	claims, _ := ctx.Value(callerClaimsContextKey{}).(*auth.CallerClaims)
	return claims
}

func withVerifiedCaller(ctx context.Context, caller *Caller, session map[string]any) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, verifiedCallerContextKey{}, verifiedCallerContextValue{
		caller:  caller,
		session: session,
	})
}

func verifiedCallerFromContext(ctx context.Context) (*Caller, map[string]any) {
	if ctx == nil {
		return nil, nil
	}
	v, ok := ctx.Value(verifiedCallerContextKey{}).(verifiedCallerContextValue)
	if !ok {
		return nil, nil
	}
	return v.caller, v.session
}

func withHeaderAgentID(ctx context.Context, agentID string) context.Context {
	if strings.TrimSpace(agentID) == "" {
		return ctx
	}
	return context.WithValue(ctx, headerAgentIDContextKey{}, strings.TrimSpace(agentID))
}

func headerAgentIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(headerAgentIDContextKey{}).(string)
	return v
}

var rawCallerFieldNames = []string{
	"caller_agent_id",
	"caller_session_id",
	"caller_connection_id",
	"caller_profile_name",
	"caller_runtime",
}

func hasRawCallerFields(payload map[string]any) bool {
	for _, k := range rawCallerFieldNames {
		if _, exists := payload[k]; exists {
			return true
		}
	}
	return false
}

func hasHighRiskRawCallerFields(payload map[string]any) bool {
	for _, k := range rawCallerFieldNames[1:] {
		if _, exists := payload[k]; exists {
			return true
		}
	}
	return false
}

func sameNormalizedWorkspace(a, b string) bool {
	na := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(a), "\\", "/"), "/")
	nb := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(b), "\\", "/"), "/")
	if na == "" || nb == "" {
		return false
	}
	return strings.EqualFold(na, nb)
}

func isSessionScopedBlackboardRequest(payload map[string]any) bool {
	if rawNS, ok := payload["namespace"].(string); ok && strings.TrimSpace(rawNS) != "" {
		ns := strings.TrimSpace(rawNS)
		if strings.HasPrefix(ns, "session:") {
			return true
		}
		return false
	}
	if rawSK, ok := payload["session_key"].(string); ok && strings.TrimSpace(rawSK) != "" {
		sk := strings.TrimSpace(rawSK)
		if strings.HasPrefix(sk, "group::") || strings.HasPrefix(sk, "swarm::") {
			return false
		}
		return true
	}
	if rawGroup, ok := payload["group_id"].(string); ok && strings.TrimSpace(rawGroup) != "" {
		return false
	}
	if rawParent, ok := payload["parent_key"].(string); ok && strings.TrimSpace(rawParent) != "" {
		return false
	}
	// Neither explicit group/swarm/global namespace nor group_id/parent_key: defaults to caller session scope.
	return true
}

func requiresVerifiedCaller(capability string, principal auth.Principal, hasPrincipal bool, payload map[string]any) bool {
	isBrowserAdmin := hasPrincipal && principal == auth.PrincipalBrowser
	if strings.HasPrefix(capability, "secrets.") {
		return true
	}
	switch capability {
	case "swarm.lock.acquire", "swarm.lock.release", "swarm.telemetry.report", "swarm.sos.escalate":
		return !isBrowserAdmin
	case "swarm.sos.resolve", "swarm.milestone.declare", "swarm.milestone.resolve":
		return hasPrincipal && !isBrowserAdmin
	case "blackboard.get", "blackboard.set", "blackboard.delete", "blackboard.auto_render":
		if isBrowserAdmin {
			return false
		}
		if isSessionScopedBlackboardRequest(payload) {
			return true
		}
		if aid, _ := payload["agent_id"].(string); strings.TrimSpace(aid) != "" {
			return true
		}
		if sid, _ := payload["session_id"].(string); strings.TrimSpace(sid) != "" {
			return true
		}
		return false
	default:
		return false
	}
}

func isAdminOnlyCapability(capability string) bool {
	switch capability {
	case "governance.update", "plugins.configure":
		return true
	default:
		return false
	}
}

func (h *Handler) validateBlackboardCallerOwnership(ctx context.Context, caller *Caller, payload map[string]any) error {
	callerSK := caller.AgentID + "::" + caller.SessionID

	if rawNS, exists := payload["namespace"]; exists && rawNS != nil {
		ns, ok := rawNS.(string)
		if !ok {
			return NewAgentApiError("invalid_input", "namespace must be a string")
		}
		nsTrim := strings.TrimSpace(ns)
		if strings.HasPrefix(nsTrim, "session:") {
			ref := strings.TrimPrefix(nsTrim, "session:")
			if ref != "" && ref != "default" {
				if strings.Contains(ref, "::") {
					if ref != callerSK {
						return NewAgentApiError("invalid_caller", fmt.Sprintf("namespace '%s' conflicts with caller '%s'", nsTrim, callerSK))
					}
				} else if ref != caller.SessionID {
					return NewAgentApiError("invalid_caller", fmt.Sprintf("namespace '%s' conflicts with caller session '%s'", nsTrim, caller.SessionID))
				}
			}
		}
	}

	if rawSK, exists := payload["session_key"]; exists && rawSK != nil {
		if skStr, ok := rawSK.(string); ok && skStr != "" && !strings.Contains(skStr, "::") && skStr != caller.SessionID {
			return NewAgentApiError("invalid_caller", fmt.Sprintf("session_key '%s' conflicts with caller session '%s'", skStr, caller.SessionID))
		}
	}

	// Enforce Bot Group / Swarm blackboard isolation when the caller session is explicitly bound to a scope.
	if h.options.Store == nil {
		return nil
	}
	pref, err := h.options.Store.GetPreference(ctx, "blackboard_scope:"+callerSK)
	if err != nil || !pref.Exists {
		return nil
	}
	boundScope, _ := pref.Value.(string)
	boundScope = strings.TrimSpace(boundScope)
	if boundScope == "" {
		return nil
	}

	targetScope := ""
	if ns, ok := payload["namespace"].(string); ok {
		nsTrim := strings.TrimSpace(ns)
		if strings.HasPrefix(nsTrim, "group:") || strings.HasPrefix(nsTrim, "swarm:") {
			targetScope = nsTrim
		}
	}
	if targetScope == "" {
		if sk, ok := payload["session_key"].(string); ok {
			skTrim := strings.TrimSpace(sk)
			if strings.HasPrefix(skTrim, "group::") {
				targetScope = "group:" + strings.TrimPrefix(skTrim, "group::")
			} else if strings.HasPrefix(skTrim, "swarm::") {
				targetScope = "swarm:" + strings.TrimPrefix(skTrim, "swarm::")
			}
		}
	}
	if targetScope == "" {
		if gid, ok := payload["group_id"].(string); ok && strings.TrimSpace(gid) != "" {
			targetScope = "group:" + strings.TrimSpace(gid)
		}
	}
	if targetScope != "" && (strings.HasPrefix(boundScope, "group:") || strings.HasPrefix(boundScope, "swarm:")) && targetScope != boundScope {
		return NewAgentApiError("forbidden", fmt.Sprintf("caller '%s' is bound to blackboard scope '%s' and cannot access '%s'", callerSK, boundScope, targetScope))
	}
	return nil
}

func (h *Handler) Invoke(ctx context.Context, capability string, payload map[string]any) (any, error) {
	return h.invoke(ctx, capability, payload, nil)
}

func (h *Handler) invoke(ctx context.Context, capability string, payload map[string]any, verifiedCaller **Caller) (any, error) {
	if payload == nil {
		payload = map[string]any{}
	}

	principal, hasPrincipal := principalFromContext(ctx)
	tokenClaims := callerClaimsFromContext(ctx)
	headerAgentID := headerAgentIDFromContext(ctx)
	isBrowserAdmin := hasPrincipal && principal == auth.PrincipalBrowser

	// Admin-only governance & global configuration mutations cannot be executed by Agents/Connectors.
	if isAdminOnlyCapability(capability) {
		if !isBrowserAdmin {
			return nil, NewAgentApiError("forbidden", fmt.Sprintf("%s requires browser administrator authorization", capability))
		}
		if tokenClaims != nil {
			return nil, NewAgentApiError("forbidden", fmt.Sprintf("%s cannot be invoked with an agent caller token", capability))
		}
		if _, hasCaller := payload["caller"]; hasCaller || hasRawCallerFields(payload) {
			return nil, NewAgentApiError("forbidden", fmt.Sprintf("%s cannot be invoked on behalf of an agent caller", capability))
		}
	}

	var (
		caller        *Caller
		callerSession map[string]any
	)

	// Resolve and validate caller identity:
	// 1. Cryptographically signed caller token claims take absolute precedence and cannot be spoofed.
	// 2. Explicit payload["caller"] must pass ParseCaller + ValidateCaller.
	// 3. Omitting payload["caller"] NEVER bypasses ValidateCaller for protected capabilities or raw caller_* fields.
	if tokenClaims != nil {
		boundCaller := &Caller{
			AgentID:      tokenClaims.AgentID,
			ConnectionID: tokenClaims.ConnectionID,
			ProfileName:  tokenClaims.ProfileName,
			Runtime:      tokenClaims.Runtime,
			SessionID:    tokenClaims.SessionID,
		}
		if rawCaller, hasCaller := payload["caller"]; hasCaller {
			if rawCaller == nil {
				return nil, NewAgentApiError("invalid_caller", "caller cannot be null")
			}
			parsedCaller, err := ParseCaller(rawCaller)
			if err != nil {
				return nil, err
			}
			if *parsedCaller != *boundCaller {
				return nil, NewAgentApiError("forbidden", "caller identity conflicts with authenticated session token")
			}
		}
		sess, vErr := h.ValidateCaller(ctx, boundCaller)
		if vErr != nil {
			return nil, vErr
		}
		if tokenClaims.Workspace != "" {
			if sessWS, _ := sess["workspace"].(string); strings.TrimSpace(sessWS) != "" && !sameNormalizedWorkspace(sessWS, tokenClaims.Workspace) {
				return nil, NewAgentApiError("forbidden", "caller session workspace conflicts with authenticated session token")
			}
		}
		caller = boundCaller
		callerSession = sess
	} else if rawCaller, hasCaller := payload["caller"]; hasCaller {
		if rawCaller == nil {
			return nil, NewAgentApiError("invalid_caller", "caller cannot be null")
		}
		parsedCaller, err := ParseCaller(rawCaller)
		if err != nil {
			return nil, err
		}
		sess, vErr := h.ValidateCaller(ctx, parsedCaller)
		if vErr != nil {
			return nil, vErr
		}
		caller = parsedCaller
		callerSession = sess
	} else {
		// Reject unverified caller_* field injection when payload["caller"] is omitted.
		if hasPrincipal && hasRawCallerFields(payload) {
			return nil, NewAgentApiError("invalid_caller", "caller object is required; raw caller_* fields without validated caller are rejected")
		}
		if !hasPrincipal {
			if strings.HasPrefix(capability, "secrets.") || strings.HasPrefix(capability, "swarm.") ||
				strings.HasPrefix(capability, "schedules.") || strings.HasPrefix(capability, "governance.") ||
				capability == "sessions.delegate" {
				if hasRawCallerFields(payload) {
					return nil, NewAgentApiError("invalid_caller", "caller object is required; raw caller_* fields without validated caller are rejected")
				}
			} else if strings.HasPrefix(capability, "blackboard.") && hasHighRiskRawCallerFields(payload) {
				return nil, NewAgentApiError("invalid_caller", "caller object is required; raw caller_* fields without validated caller are rejected")
			}
		}
		if requiresVerifiedCaller(capability, principal, hasPrincipal, payload) {
			return nil, NewAgentApiError("invalid_caller", fmt.Sprintf("%s requires a validated caller object", capability))
		}
	}

	if caller != nil {
		if headerAgentID != "" && headerAgentID != caller.AgentID {
			return nil, NewAgentApiError("invalid_caller", fmt.Sprintf("x-astrorder-agent-id '%s' conflicts with caller '%s'", headerAgentID, caller.AgentID))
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
			if err := h.validateBlackboardCallerOwnership(ctx, caller, payload); err != nil {
				return nil, err
			}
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

		ctx = withVerifiedCaller(ctx, caller, callerSession)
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
	if errors.As(err, &apiError) {
		switch apiError.Code {
		case "not_found":
			code = http.StatusNotFound
		case "forbidden":
			code = http.StatusForbidden
		}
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
	type callerTokenAuthorizer interface {
		AuthorizeAgentCaller(r *http.Request) (auth.Principal, *auth.CallerClaims, *auth.Error)
	}
	var (
		principal    auth.Principal
		callerClaims *auth.CallerClaims
	)
	if path == "/api/v1/blackboard" || path == "/api/v1/agent/usage" {
		if failure := h.options.Authorizer.AuthorizeBrowser(r); failure != nil {
			agentJSON(w, failure.Status, map[string]any{"detail": failure.Detail})
			return
		}
		principal = auth.PrincipalBrowser
	} else {
		var failure *auth.Error
		if cta, ok := h.options.Authorizer.(callerTokenAuthorizer); ok {
			principal, callerClaims, failure = cta.AuthorizeAgentCaller(r)
		} else {
			principal, failure = h.options.Authorizer.AuthorizeAgent(r)
		}
		if failure != nil {
			agentJSON(w, failure.Status, map[string]any{"detail": failure.Detail})
			return
		}
	}
	reqCtx := WithPrincipal(r.Context(), principal)
	if callerClaims != nil {
		reqCtx = WithCallerClaims(reqCtx, callerClaims)
	}
	// Never trust unauthenticated x-astrorder-agent-id header to derive caller_agent_id;
	// pass it only for conflict detection when a validated caller is present.
	if hdrAgent := strings.TrimSpace(r.Header.Get("x-astrorder-agent-id")); hdrAgent != "" {
		reqCtx = withHeaderAgentID(reqCtx, hdrAgent)
	}
	var verifiedCaller *Caller
	invoke := func(capability string, payload map[string]any) (any, error) {
		if payload == nil {
			payload = map[string]any{}
		}
		return h.invoke(reqCtx, capability, payload, &verifiedCaller)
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
