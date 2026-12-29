package sessions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const handoffSummaryPrompt = `请为接手这个会话的另一个 Agent 生成一份完整、可直接继续工作的交接摘要。
你拥有分叉时继承的完整会话上下文，请综合整个会话，而不是只复述最近几条消息。
不要执行命令、调用工具或修改文件，只输出交接摘要。
包含当前目标与用户要求、已完成工作和实际状态、关键决策及原因、相关文件、验证结果、未完成事项和风险、建议下一步。
保留具体路径、接口、错误信息和早期的重要约束。不要输出凭据。`

const handoffRefPrefix = "native-handoff-v1:"

type handoffRequest struct {
	OperationID      string `json:"operation_id"`
	SourceAgentID    string `json:"source_agent_id"`
	TargetAgentID    string `json:"target_agent_id"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	Effort           string `json:"effort"`
	ArchiveSource    bool   `json:"archive_source,omitempty"`
	MigrateSchedules bool   `json:"migrate_schedules,omitempty"`
}

type handoffReference struct {
	AgentID      string `json:"agent_id"`
	SessionID    string `json:"session_id"`
	ConnectionID string `json:"connection_id"`
	MessageID    string `json:"message_id"`
}

// The operation journal contains only identity and state, never transcript text.
func isAntigravityInternalWorkerModel(model string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(model)), "-worker")
}

func handoffOperationKey(id string) string {
	return fmt.Sprintf("native-handoff-operation:%x", sha256.Sum256([]byte(id)))
}

func (h *Handler) handleHandoff(w http.ResponseWriter, r *http.Request, sid string) {
	var req handoffRequest
	if decodeJSON(r.Body, &req) != nil || req.OperationID == "" || len(req.OperationID) > 128 || req.SourceAgentID == "" || req.TargetAgentID == "" || req.Model == "" || req.Provider == "" {
		writeJSONError(w, 422, "Invalid handoff request")
		return
	}
	result, err := h.handoff(r.Context(), sid, req)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	writeJSON(w, 200, result)
}

func (h *Handler) handleCancelHandoff(w http.ResponseWriter, r *http.Request, id string) {
	writeJSON(w, 200, map[string]any{"cancelled": h.bgTasks.cancel("handoff:" + id)})
}

func randomHandoffOperationID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "agent-handoff-" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("agent-handoff-%d", time.Now().UnixNano())
}

// HandoffSession performs a native same-environment session handoff for
// internal/Agent API callers, filling sensible defaults for same-agent target,
// model policy, schedule migration (default true), and source archival
// (default true).
func (h *Handler) HandoffSession(ctx context.Context, input map[string]any) (map[string]any, error) {
	sourceAgentID := strings.TrimSpace(stringValue(input, "source_agent_id"))
	if sourceAgentID == "" {
		sourceAgentID = strings.TrimSpace(stringValue(input, "agent_id"))
	}
	sourceSessionID := strings.TrimSpace(stringValue(input, "source_session_id"))
	if sourceSessionID == "" {
		sourceSessionID = strings.TrimSpace(stringValue(input, "session_id"))
	}
	if sourceAgentID == "" || sourceSessionID == "" {
		return nil, commandFailure(http.StatusUnprocessableEntity, "source_agent_id and source_session_id are required")
	}

	targetAgentID := strings.TrimSpace(stringValue(input, "target_agent_id"))
	if targetAgentID == "" {
		targetAgentID = sourceAgentID
	}

	archiveSource := true
	if raw, ok := input["archive_source"]; ok && raw != nil {
		if b, ok := raw.(bool); ok {
			archiveSource = b
		}
	}
	migrateSchedules := true
	if raw, ok := input["migrate_schedules"]; ok && raw != nil {
		if b, ok := raw.(bool); ok {
			migrateSchedules = b
		}
	}

	operationID := strings.TrimSpace(stringValue(input, "operation_id"))
	if operationID == "" {
		operationID = randomHandoffOperationID()
	}

	provider := strings.TrimSpace(stringValue(input, "provider"))
	model := strings.TrimSpace(stringValue(input, "model"))
	effort := strings.TrimSpace(stringValue(input, "effort"))

	source, err := h.store.GetSession(ctx, sourceAgentID, sourceSessionID)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, commandFailure(http.StatusNotFound, "Source session was not found")
	}
	targetAgent, err := h.store.GetAgent(ctx, targetAgentID)
	if err != nil {
		return nil, err
	}
	if targetAgent == nil {
		return nil, commandFailure(http.StatusNotFound, "Agent was not found")
	}
	targetKind := stringValue(targetAgent, "kind")
	if targetKind == "antigravity-ssh" {
		targetKind = "antigravity"
	}

	// Fill omitted model policy from source session metadata when handing off to
	// the same agent/kind, falling back to the target agent's remembered choice
	// or live runtime model readback for non-Antigravity agents.
	if targetAgentID == sourceAgentID {
		if provider == "" {
			provider = strings.TrimSpace(stringValue(source, "selected_model_provider"))
		}
		if model == "" {
			cand := strings.TrimSpace(stringValue(source, "selected_model"))
			if targetKind != "antigravity" || !isAntigravityInternalWorkerModel(cand) {
				model = cand
			}
		}
		if effort == "" {
			effort = strings.TrimSpace(stringValue(source, "selected_reasoning_effort"))
		}
	}

	if provider == "" || model == "" || (targetKind != "antigravity" && effort == "") {
		if remembered, ok := h.getAgentLastModelChoice(ctx, targetAgentID); ok {
			if provider == "" {
				provider = strings.TrimSpace(remembered.Provider)
			}
			if model == "" && (targetKind != "antigravity" || !isAntigravityInternalWorkerModel(remembered.Model)) {
				model = strings.TrimSpace(remembered.Model)
			}
			if targetKind != "antigravity" && effort == "" {
				effort = strings.TrimSpace(remembered.Effort)
			}
		}
	}

	if targetKind == "antigravity" {
		provider = "antigravity"
		effort = ""
	} else {
		if (provider == "" || model == "" || effort == "") && targetAgentID == sourceAgentID && h.client != nil && h.client.Runtime != nil {
			if bindErr := h.ensureNativeBinding(ctx, source); bindErr == nil {
				nativeID := stringValue(source, "source_session_id")
				if nativeID == "" {
					nativeID = sourceSessionID
				}
				sourceRef := buildSessionRef(sourceAgentID, nativeID, normalizeConnectionID(stringValue(source, "connection_id")))
				if liveModel, readErr := h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{Session: sourceRef}); readErr == nil && liveModel != nil {
					if provider == "" {
						provider = strings.TrimSpace(liveModel.GetProvider())
					}
					if model == "" {
						model = strings.TrimSpace(liveModel.GetModel())
					}
					if effort == "" {
						effort = strings.TrimSpace(liveModel.GetEffort())
					}
				}
			}
		}
		if effort == "" {
			effort = "medium"
		}
	}

	if provider == "" || model == "" {
		return nil, commandFailure(http.StatusUnprocessableEntity, "provider and model could not be inferred; please specify --provider and --model")
	}

	req := handoffRequest{
		OperationID:      operationID,
		SourceAgentID:    sourceAgentID,
		TargetAgentID:    targetAgentID,
		Provider:         provider,
		Model:            model,
		Effort:           effort,
		ArchiveSource:    archiveSource,
		MigrateSchedules: migrateSchedules,
	}
	row, err := h.handoff(ctx, sourceSessionID, req)
	if err != nil {
		return nil, err
	}

	targetID := strings.TrimSpace(stringValue(row, "id"))
	migratedCount := 0
	if n, ok := row["migrated_schedules_count"].(int); ok {
		migratedCount = n
	}
	archivedSource := false
	if srcAfter, getErr := h.store.GetSession(ctx, sourceAgentID, sourceSessionID); getErr == nil && srcAfter != nil {
		archivedSource, _ = srcAfter["archived"].(bool)
	}

	return map[string]any{
		"ok":                       true,
		"operation_id":             operationID,
		"source_agent_id":          sourceAgentID,
		"source_session_id":        sourceSessionID,
		"source_key":               sourceAgentID + "::" + sourceSessionID,
		"target_agent_id":          targetAgentID,
		"target_session_id":        targetID,
		"target_key":               targetAgentID + "::" + targetID,
		"provider":                 provider,
		"model":                    model,
		"effort":                   effort,
		"archived_source":          archivedSource,
		"migrated_schedules_count": migratedCount,
		"session":                  row,
	}, nil
}

func (h *Handler) handleGetHandoffContext(w http.ResponseWriter, r *http.Request, sid string) {
	agentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	if agentID == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "agent_id is required")
		return
	}
	ctx := r.Context()
	session, err := h.store.GetSession(ctx, agentID, sid)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if session == nil {
		writeJSONError(w, http.StatusNotFound, "Session was not found")
		return
	}
	consumed, _ := session["handoff_context_consumed"].(bool)
	fromAgentID := stringValue(session, "handoff_from_agent_id")
	fromSessionID := stringValue(session, "handoff_from_session_id")
	rawCtx := strings.TrimSpace(stringValue(session, "handoff_context"))
	if rawCtx == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"available":         false,
			"consumed":          consumed,
			"source_agent_id":   fromAgentID,
			"source_session_id": fromSessionID,
		})
		return
	}
	summary, mode, sourceKind, err := h.readHandoffSummary(ctx, rawCtx, session, true)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	var sourceAgentName, sourceSessionTitle string
	if fromAgentID != "" {
		if fromAgent, agentErr := h.store.GetAgent(ctx, fromAgentID); agentErr == nil && fromAgent != nil {
			sourceAgentName = stringValue(fromAgent, "name")
			if sourceKind == "" {
				sourceKind = stringValue(fromAgent, "kind")
			}
		}
		if fromSessionID != "" {
			if fromSession, sessErr := h.store.GetSession(ctx, fromAgentID, fromSessionID); sessErr == nil && fromSession != nil {
				sourceSessionTitle = stringValue(fromSession, "title")
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available":            true,
		"mode":                 mode,
		"summary":              summary,
		"consumed":             consumed,
		"source_agent_id":      fromAgentID,
		"source_agent_kind":    sourceKind,
		"source_agent_name":    sourceAgentName,
		"source_session_id":    fromSessionID,
		"source_session_title": sourceSessionTitle,
		"workspace":            stringValue(session, "workspace"),
	})
}

func (h *Handler) handoff(ctx context.Context, sid string, req handoffRequest) (map[string]any, error) {
	fingerprintBytes, _ := json.Marshal(struct {
		Session string
		Request handoffRequest
	}{sid, req})
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(fingerprintBytes))
	key := handoffOperationKey(req.OperationID)
	// Serialize duplicate HTTP requests, including retries while a summary runs.
	value, _ := nativeAttachLocks.LoadOrStore(key, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	if !lock.TryLock() {
		return nil, commandFailure(409, "Handoff is already running")
	}
	defer lock.Unlock()
	prior, err := h.store.GetPreference(ctx, key)
	if err != nil {
		return nil, err
	}
	if prior.Exists {
		state, _ := prior.Value.(map[string]any)
		if stringValue(state, "fingerprint") != fingerprint {
			return nil, commandFailure(409, "Handoff operation identity was reused with different options")
		}
		if state["state"] == "completed" {
			row, err := h.store.GetSession(ctx, req.TargetAgentID, stringValue(state, "target_session_id"))
			if err == nil && row == nil {
				err = commandFailure(409, "Handoff target no longer exists")
			}
			return row, err
		}
		return nil, commandFailure(409, "Handoff was already attempted; reconcile its native outcome before starting another operation")
	}
	source, err := h.store.GetSession(ctx, req.SourceAgentID, sid)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, commandFailure(404, "Source session was not found")
	}
	sourceAgent, err := h.store.GetAgent(ctx, req.SourceAgentID)
	if err != nil {
		return nil, err
	}
	targetAgent, err := h.store.GetAgent(ctx, req.TargetAgentID)
	if err != nil {
		return nil, err
	}
	if sourceAgent == nil || targetAgent == nil {
		return nil, commandFailure(404, "Agent was not found")
	}
	kind := stringValue(sourceAgent, "kind")
	if kind == "antigravity-ssh" {
		kind = "antigravity"
	}
	targetKind := stringValue(targetAgent, "kind")
	if targetKind == "antigravity-ssh" {
		targetKind = "antigravity"
	}
	if targetKind != "antigravity" && req.Effort == "" {
		return nil, commandFailure(422, "Invalid handoff request")
	}
	if kind != "hermes" && kind != "codex" && kind != "antigravity" {
		return nil, commandFailure(422, "Source Agent does not support native summary forks")
	}
	if targetKind != "hermes" && targetKind != "codex" && targetKind != "grok" && targetKind != "antigravity" {
		return nil, commandFailure(422, "Target Agent does not support handoff model selection")
	}
	connection := normalizeConnectionID(stringValue(sourceAgent, "connection_id"))
	if normalizeConnectionID(stringValue(targetAgent, "connection_id")) != connection || normalizeConnectionID(stringValue(source, "connection_id")) != connection {
		return nil, commandFailure(422, "Handoff requires Agents in the same environment")
	}
	if sourceAgent["status"] != "ready" || targetAgent["status"] != "ready" {
		return nil, commandFailure(409, "Both Agents must be ready")
	}
	if source["status"] != "idle" {
		return nil, commandFailure(409, "Source session must be idle")
	}
	if h.client == nil || h.client.Session == nil || h.client.Runtime == nil || h.client.Daemon == nil {
		return nil, commandFailure(503, "Daemon unavailable")
	}
	sourceTarget, err := h.resolveRuntimeTarget(ctx, sourceAgent)
	if err != nil {
		return nil, commandFailure(422, err.Error())
	}
	target, err := h.resolveRuntimeTarget(ctx, targetAgent)
	if err != nil {
		return nil, commandFailure(422, err.Error())
	}
	if err = h.ensureNativeBinding(ctx, source); err != nil {
		return nil, commandFailure(503, err.Error())
	}
	nativeID := stringValue(source, "source_session_id")
	if nativeID == "" {
		nativeID = sid
	}
	sourceRef := buildSessionRef(req.SourceAgentID, nativeID, connection)
	if err = h.handoffIdle(ctx, sourceAgent, sourceRef); err != nil {
		return nil, err
	}
	var model *pb.ModelState
	if kind != "antigravity" {
		model, err = h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{Session: sourceRef})
		if err != nil {
			return nil, commandFailure(503, "Source model readback unavailable")
		}
		if model.GetProvider() == "" || model.GetModel() == "" || model.GetEffort() == "" {
			return nil, commandFailure(503, "Source model policy is incomplete")
		}
	}
	taskCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err = h.bgTasks.start("handoff:"+req.OperationID, cancel); err != nil {
		return nil, commandFailure(409, err.Error())
	}
	defer h.bgTasks.finish("handoff:" + req.OperationID)
	journal := map[string]any{"fingerprint": fingerprint, "state": "started", "source_agent_id": req.SourceAgentID, "source_session_id": sid, "target_agent_id": req.TargetAgentID}
	// Reserve atomically across Handler instances before any native mutation.
	err = h.store.WithTx(taskCtx, func(tx *sql.Tx) error {
		raw, _ := json.Marshal(journal)
		result, err := tx.ExecContext(taskCtx, `INSERT INTO workspace_preferences("key",value) VALUES(?,?) ON CONFLICT("key") DO NOTHING`, key, string(raw))
		if err != nil {
			return err
		}
		n, _ := result.RowsAffected()
		if n != 1 {
			return commandFailure(409, "Handoff operation was already reserved")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	save := func() error { return h.store.SetPreference(context.WithoutCancel(ctx), key, journal, true) }
	// Keep a failed operation fenced even after an HTTP disconnect or App restart.
	defer func() {
		if journal["state"] != "completed" {
			journal["state"] = "incomplete"
			_ = save()
		}
	}()
	var handoffContextValue string
	if kind == "antigravity" {
		// Google Antigravity compliance: never fork or trigger an automated AI-to-AI
		// summary prompt on personal Antigravity accounts; deterministically build a
		// bounded handoff digest from existing local conversation messages.
		items, err := h.handoffMessages(taskCtx, sourceAgent, kind, sourceRef)
		if err != nil {
			return nil, err
		}
		handoffContextValue = buildDeterministicHandoffContext(kind, sid, stringValue(source, "workspace"), items)
	} else {
		sourceModel := model.GetModel()
		sourceEffort := model.GetEffort()
		fork, err := h.createHandoffNative(taskCtx, sourceTarget, kind, stringValue(source, "workspace"), "转交摘要", nativeID, model.GetProvider(), sourceModel, sourceEffort, true)
		if err != nil {
			return nil, err
		}
		forkID := fork.Session.SessionId
		forkRef := fork.Session
		var summaryTurn string
		defer func() {
			if journal["state"] == "completed" {
				h.cleanupCompletedHandoffFork(forkRef)
				return
			}
			intCtx, stopInt := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = h.client.Session.Interrupt(intCtx, &pb.InterruptRequest{Meta: newCommandMeta("", ""), Session: forkRef, TurnId: optString(summaryTurn)})
			stopInt()
			closeCtx, stopClose := context.WithTimeout(context.Background(), 10*time.Second)
			_, _ = h.client.Session.CloseSession(closeCtx, &pb.CloseSessionRequest{Meta: newCommandMeta("", ""), Session: forkRef})
			stopClose()
		}()
		journal["summary_session_id"] = forkID
		if err = save(); err != nil {
			return nil, err
		}
		summaryRow, err := h.store.UpsertSession(taskCtx, map[string]any{"id": forkID, "agent_id": req.SourceAgentID, "title": "转交摘要", "workspace": source["workspace"], "connection_id": sourceAgent["connection_id"], "status": "idle", "ephemeral": true, "history_state": "available", "control_state": "owned", "selected_model_provider": model.GetProvider(), "selected_model": sourceModel, "selected_reasoning_effort": sourceEffort, "updated_at": time.Now().UTC().Format(time.RFC3339Nano)})
		if err != nil {
			return nil, err
		}
		h.publishEvent(taskCtx, "session.upsert", summaryRow)
		if err = h.restoreModel(taskCtx, forkRef); err != nil {
			return nil, err
		}
		// A newest-page baseline prevents inherited assistant answers from being
		// mistaken for the summary without paging the entire thread history.
		baseline, _, err := h.handoffHistoryPage(taskCtx, sourceAgent, kind, forkRef, 50, nil)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, item := range baseline {
			if id := stringValue(item, "id"); id != "" {
				seen[id] = true
			}
		}
		sendID := req.OperationID + ":summary-send"
		send, err := h.client.Session.Send(taskCtx, &pb.SendRequest{Meta: newCommandMeta(sendID, sendID), Session: forkRef, Input: []*pb.InputPart{{Part: &pb.InputPart_Text{Text: &pb.TextInput{Text: handoffSummaryPrompt}}}}, Policy: &pb.SendPolicy{NativeOptions: &pb.NativeJson{Schema: "astrorder." + kind + ".send.options.v1", Utf8Json: []byte(`{"idle_only":true}`)}}})
		summaryTurn = send.GetTurnId()
		if err != nil {
			return nil, commandFailure(502, "Summary send outcome is unknown; it will not be retried")
		}
		if err = confirmedReceipt(send); err != nil || !send.GetAccepted() {
			return nil, commandFailure(502, "Summary send was not confirmed; it will not be retried")
		}
		summaryID, summaryText, err := h.waitHandoffSummary(taskCtx, sourceAgent, forkRef, seen, send, sendID)
		if err != nil {
			return nil, err
		}
		journal["summary_message_id"] = summaryID
		if err = save(); err != nil {
			return nil, err
		}
		handoffContextValue = formatNativeHandoffContext(kind, sid, stringValue(source, "workspace"), summaryText)
	}
	if err = taskCtx.Err(); err != nil {
		return nil, commandFailure(409, "Handoff was cancelled")
	}
	targetProvider := req.Provider
	targetEffort := req.Effort
	if targetKind == "antigravity" {
		targetProvider = "antigravity"
		targetEffort = ""
	}
	created, err := h.createHandoffNative(taskCtx, target, targetKind, stringValue(source, "workspace"), stringValue(source, "title"), "", targetProvider, req.Model, targetEffort, false)
	if err != nil {
		return nil, err
	}
	targetID := created.Session.SessionId
	journal["target_session_id"] = targetID
	if err = save(); err != nil {
		return nil, err
	}
	row, err := h.store.UpsertSession(taskCtx, map[string]any{"id": targetID, "source_session_id": targetID, "agent_id": req.TargetAgentID, "title": source["title"], "workspace": source["workspace"], "connection_id": targetAgent["connection_id"], "project_id": source["project_id"], "project_name": source["project_name"], "status": "idle", "control_state": "owned", "history_state": "available", "native_kind": "rpc", "updated_at": time.Now().UTC().Format(time.RFC3339Nano), "selected_model_provider": targetProvider, "selected_model": req.Model, "selected_reasoning_effort": targetEffort, "handoff_from_agent_id": req.SourceAgentID, "handoff_from_session_id": sid, "handoff_context": handoffContextValue})
	if err != nil {
		return nil, err
	}
	// Projection can insert the target before the HTTP request's metadata write.
	err = h.store.WithTx(taskCtx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(taskCtx, `UPDATE sessions SET handoff_from_agent_id=?,handoff_from_session_id=?,handoff_context=?,selected_model_provider=?,selected_model=?,selected_reasoning_effort=? WHERE agent_id=? AND id=? AND handoff_context IS NULL`, req.SourceAgentID, sid, handoffContextValue, targetProvider, req.Model, targetEffort, req.TargetAgentID, targetID)
		return err
	})
	if err != nil {
		return nil, err
	}
	row, err = h.store.GetSession(taskCtx, req.TargetAgentID, targetID)
	if err != nil {
		return nil, err
	}
	// Verify selected target policy before exposing it as a successful handoff.
	if err = h.restoreModel(taskCtx, created.Session); err != nil {
		return nil, err
	}
	journal["state"] = "completed"
	if err = save(); err != nil {
		return nil, err
	}
	h.composerTurns.RecordSessionCreated(taskCtx, req.TargetAgentID, targetID)
	h.publishEvent(taskCtx, "session.upsert", row)
	// Migrate schedules BEFORE archiving source so enabled schedules move cleanly
	// to the new active session without getting paused by source archival.
	if req.MigrateSchedules {
		migCtx, cancelMig := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		migrated, migErr := h.migrateSessionSchedulesToActiveTarget(migCtx, req.SourceAgentID, sid, req.TargetAgentID, targetID)
		cancelMig()
		if migErr != nil {
			slog.Warn("handoff schedule migration failed",
				"source_agent_id", req.SourceAgentID,
				"source_session_id", sid,
				"target_agent_id", req.TargetAgentID,
				"target_session_id", targetID,
				"error", migErr,
			)
		} else if len(migrated) > 0 && row != nil {
			row["migrated_schedules_count"] = len(migrated)
		}
	}
	if req.ArchiveSource {
		archiveCtx, cancelArchive := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		if _, _, archErr := h.archiveSession(archiveCtx, req.SourceAgentID, sid); archErr != nil {
			slog.Warn("handoff source auto-archive failed",
				"source_agent_id", req.SourceAgentID,
				"source_session_id", sid,
				"error", archErr,
			)
		}
		cancelArchive()
	}
	return row, nil
}

func (h *Handler) cleanupCompletedHandoffFork(forkRef *pb.SessionRef) {
	if forkRef == nil || forkRef.SessionId == "" {
		return
	}
	delCtx, stopDel := context.WithTimeout(context.Background(), 15*time.Second)
	receipt, err := h.client.Session.DeleteSession(delCtx, &pb.DeleteSessionRequest{
		Meta:    newCommandMeta("", ""),
		Session: forkRef,
	})
	stopDel()
	delErr := err
	if delErr == nil {
		delErr = confirmedReceipt(receipt)
	}
	if delErr != nil {
		slog.Warn("handoff summary fork delete failed; falling back to close",
			"agent_id", forkRef.GetAgentId(),
			"session_id", forkRef.GetSessionId(),
			"error", delErr,
		)
		closeCtx, stopClose := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = h.client.Session.CloseSession(closeCtx, &pb.CloseSessionRequest{
			Meta:    newCommandMeta("", ""),
			Session: forkRef,
		})
		stopClose()
		return
	}
	dbCtx, stopDB := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopDB()
	_, _ = h.store.DeleteSession(dbCtx, forkRef.GetAgentId(), forkRef.GetSessionId())
	_ = h.store.WithTx(dbCtx, func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(dbCtx, `DELETE FROM token_metrics WHERE agent_id=? AND session_id=?`, forkRef.GetAgentId(), forkRef.GetSessionId())
		return execErr
	})
	h.publishEvent(dbCtx, "session.delete", map[string]any{
		"id":       forkRef.GetSessionId(),
		"agent_id": forkRef.GetAgentId(),
	})
}

func (h *Handler) createHandoffNative(ctx context.Context, target *pb.RuntimeTarget, kind, workspace, title, parent, provider, model, effort string, summary bool) (*pb.CommandReceipt, error) {
	// Native history must survive runtime restart. The App hides the summary fork
	// via its catalog flag rather than making native history ephemeral.
	req := &pb.CreateSessionRequest{Meta: newCommandMeta("", ""), Target: target}
	switch kind {
	case "hermes":
		native, _ := encodeNativeJSON(kind+".create.v1", map[string]any{"cwd": workspace, "title": title, "ephemeral": false})
		req.Options = &pb.CreateSessionRequest_Hermes{Hermes: &pb.HermesCreateOptions{ParentSessionId: optString(parent), Provider: optString(provider), Model: optString(model), Effort: optString(effort), NativeOptions: native}}
	case "codex":
		// CodexCreateOptions carries typed Cwd; daemon rejects "cwd" inside NativeOptions.
		native, _ := encodeNativeJSON(kind+".create.v1", map[string]any{"title": title, "ephemeral": false})
		req.Options = &pb.CreateSessionRequest_Codex{Codex: &pb.CodexCreateOptions{Cwd: workspace, ParentSessionId: optString(parent), Provider: optString(provider), Model: optString(model), Effort: optString(effort), NativeOptions: native}}
	case "grok":
		req.Options = &pb.CreateSessionRequest_Grok{Grok: &pb.GrokCreateOptions{Cwd: workspace, Model: optString(model), Effort: optString(effort)}}
	case "antigravity":
		var agyEffort *string
		if model == "" {
			agyEffort = optString(effort)
		}
		req.Options = &pb.CreateSessionRequest_Antigravity{Antigravity: &pb.AntigravityCreateOptions{Cwd: workspace, ParentSessionId: optString(parent), Model: optString(model), Effort: agyEffort}}
	}
	receipt, err := h.client.Session.CreateSession(ctx, req)
	if err != nil {
		return nil, commandFailure(502, "Native handoff creation outcome is unknown; reconcile before retry")
	}
	if err = confirmedReceipt(receipt); err != nil {
		return nil, commandFailure(502, err.Error())
	}
	if receipt.Session == nil || receipt.Session.SessionId == "" || receipt.Session.SessionId == parent || receipt.Session.GetAgentId() != target.GetAgentId() || receipt.Session.GetConnectionId() != target.GetConnectionId() || receipt.Status != pb.SessionStatus_SESSION_STATUS_IDLE {
		return nil, commandFailure(502, "Native handoff creation identity or idle status mismatch")
	}
	return receipt, nil
}

func (h *Handler) handoffIdle(ctx context.Context, agent map[string]any, ref *pb.SessionRef) error {
	live, err := h.client.Daemon.GetStatus(ctx, &pb.GetStatusRequest{})
	if err != nil || live == nil || live.DaemonId != h.client.DaemonID() || live.StorageError != nil {
		return commandFailure(503, "Live source status unavailable")
	}
	for _, snapshot := range live.Sessions {
		if snapshotMatchesOwnedSession(snapshot, agent, ref.GetAgentId(), ref.SessionId, ref.GetConnectionId()) {
			if snapshot.Status == pb.SessionStatus_SESSION_STATUS_IDLE {
				return nil
			}
			return commandFailure(409, "Source session is active or awaiting approval")
		}
	}
	return commandFailure(503, "Source ownership was not confirmed")
}

func canFallbackHandoffCodexUnbound(err error) bool {
	switch status.Code(err) {
	case codes.DeadlineExceeded, codes.Unavailable, codes.NotFound:
		return true
	default:
		return errors.Is(err, context.DeadlineExceeded)
	}
}

func (h *Handler) handoffCodexHistoryPageUnbound(ctx context.Context, agent map[string]any, ref *pb.SessionRef, limit uint32, before *pb.NullableString) ([]map[string]any, *pb.NullableString, error) {
	if agent == nil || h.client == nil || h.client.Runtime == nil {
		return nil, nil, fmt.Errorf("unbound codex history unavailable")
	}
	target, err := h.resolveRuntimeTarget(ctx, agent)
	if err != nil {
		return nil, nil, err
	}
	query := &pb.CodexThreadItemsListQuery{ThreadId: ref.SessionId, Limit: limit}
	descending := "desc"
	query.SortDirection = &descending
	if cursor := before.GetValue(); cursor != "" {
		if !strings.HasPrefix(cursor, unboundCursorPrefix) {
			return nil, nil, fmt.Errorf("history cursor belongs to another read path")
		}
		query.Cursor = &pb.NullableString{State: &pb.NullableString_Value{Value: strings.TrimPrefix(cursor, unboundCursorPrefix)}}
	}
	response, err := h.client.Runtime.QueryNative(ctx, &pb.NativeQueryRequest{
		Target: target,
		Query:  &pb.NativeQueryRequest_CodexThreadItemsList{CodexThreadItemsList: query},
	})
	if err != nil {
		return nil, nil, err
	}
	var page struct {
		Data       []map[string]any `json:"data"`
		NextCursor *string          `json:"nextCursor"`
	}
	if err := parseNativeJSON(response.Result, &page); err != nil {
		return nil, nil, err
	}
	messages := make([]map[string]any, 0, len(page.Data))
	for i := len(page.Data) - 1; i >= 0; i-- {
		messages = append(messages, projectHistoryItem(page.Data[i], ref.GetAgentId(), ref.SessionId, ref.SessionId, ref.GetAgentId(), "codex")...)
	}
	var next *pb.NullableString
	if page.NextCursor != nil && *page.NextCursor != "" {
		next = &pb.NullableString{State: &pb.NullableString_Value{Value: unboundCursorPrefix + *page.NextCursor}}
	}
	return messages, next, nil
}

func (h *Handler) handoffHistoryPage(ctx context.Context, agent map[string]any, kind string, ref *pb.SessionRef, limit uint32, before *pb.NullableString) ([]map[string]any, *pb.NullableString, error) {
	if before != nil && strings.HasPrefix(before.GetValue(), unboundCursorPrefix) {
		items, next, err := h.handoffCodexHistoryPageUnbound(ctx, agent, ref, limit, before)
		if err != nil {
			slog.Warn("handoff unbound codex history page failed", "agent_id", ref.GetAgentId(), "session_id", ref.GetSessionId(), "error", err)
			return nil, nil, commandFailure(503, "Native handoff history unavailable")
		}
		return items, next, nil
	}
	pageCtx := ctx
	cancel := func() {}
	// Bound Codex reads wait behind any buffered stdio notifications; bound the wait
	// on page 1 when the read-only catalog fallback is available.
	if kind == "codex" && agent != nil && (before == nil || before.GetValue() == "") {
		pageCtx, cancel = context.WithTimeout(ctx, 12*time.Second)
	}
	page, err := h.client.Runtime.GetHistoryPage(pageCtx, &pb.HistoryPageRequest{Session: ref, Limit: limit, Before: before})
	cancel()
	if err != nil {
		slog.Warn("handoff history page read failed", "agent_id", ref.GetAgentId(), "session_id", ref.GetSessionId(), "kind", kind, "has_cursor", before != nil && before.GetValue() != "", "error", err)
		if kind == "codex" && agent != nil && ctx.Err() == nil && (before == nil || before.GetValue() == "") && canFallbackHandoffCodexUnbound(err) {
			items, next, fallbackErr := h.handoffCodexHistoryPageUnbound(ctx, agent, ref, limit, nil)
			if fallbackErr == nil {
				slog.Info("handoff history recovered via unbound codex read", "agent_id", ref.GetAgentId(), "session_id", ref.GetSessionId(), "items", len(items))
				return items, next, nil
			}
			slog.Warn("handoff unbound codex fallback failed", "agent_id", ref.GetAgentId(), "session_id", ref.GetSessionId(), "error", fallbackErr)
		}
		return nil, nil, commandFailure(503, "Native handoff history unavailable")
	}
	if page == nil || page.Session == nil || page.Session.SessionId != ref.SessionId || page.Session.GetAgentId() != ref.GetAgentId() || page.Session.GetConnectionId() != ref.GetConnectionId() {
		return nil, nil, commandFailure(502, "Handoff history identity mismatch")
	}
	messages := make([]map[string]any, 0, len(page.Items))
	for _, native := range page.Items {
		var item map[string]any
		if parseNativeJSON(native, &item) != nil {
			return nil, nil, commandFailure(502, "Invalid handoff history")
		}
		messages = append(messages, projectHistoryItem(item, ref.GetAgentId(), ref.SessionId, ref.SessionId, ref.GetAgentId(), kind)...)
	}
	return messages, page.NextCursor, nil
}

func (h *Handler) handoffMessages(ctx context.Context, agent map[string]any, kind string, ref *pb.SessionRef) ([]map[string]any, error) {
	var before *pb.NullableString
	messages := []map[string]any{}
	seen := map[string]bool{}
	for pages := 0; pages < 10000; pages++ {
		pageMessages, nextCursor, err := h.handoffHistoryPage(ctx, agent, kind, ref, 200, before)
		if err != nil {
			return nil, err
		}
		// Pages arrive newest-page first while each page is chronological; prepend
		// older pages so the combined transcript remains oldest-to-newest.
		if len(messages) == 0 {
			messages = pageMessages
		} else if len(pageMessages) > 0 {
			messages = append(pageMessages, messages...)
		}
		cursor := nextCursor.GetValue()
		if cursor == "" {
			return messages, nil
		}
		if seen[cursor] {
			return nil, commandFailure(502, "Handoff history cursor did not advance")
		}
		seen[cursor] = true
		before = nextCursor
	}
	return nil, commandFailure(502, "Handoff history exceeds page limit")
}

func (h *Handler) waitHandoffSummary(ctx context.Context, agent map[string]any, ref *pb.SessionRef, baseline map[string]bool, receipt *pb.CommandReceipt, commandID string) (string, string, error) {
	return h.waitHandoffSummaryWithApproval(ctx, agent, ref, baseline, receipt, commandID, nil)
}

func (h *Handler) waitHandoffSummaryWithApproval(ctx context.Context, agent map[string]any, ref *pb.SessionRef, baseline map[string]bool, receipt *pb.CommandReceipt, commandID string, onApproval func(approvalID string)) (string, string, error) {
	if err := h.awaitHandoffCompletionWithApproval(ctx, ref, receipt, commandID, onApproval); err != nil {
		return "", "", err
	}
	kind := stringValue(agent, "kind")
	expectedTurn := receipt.GetTurnId()
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		{
			var before *pb.NullableString
			seenCursors := map[string]bool{}
			for pages := 0; pages < 10; pages++ {
				items, nextCursor, err := h.handoffHistoryPage(ctx, agent, kind, ref, 50, before)
				if err != nil {
					return "", "", err
				}
				reachedBaseline := false
				for i := len(items) - 1; i >= 0; i-- {
					item := items[i]
					if baseline[stringValue(item, "id")] {
						reachedBaseline = true
						break
					}
					if expectedTurn != "" {
						if itemTurn := stringValue(item, "turn_id"); itemTurn != "" && itemTurn != expectedTurn {
							continue
						}
					}
					if item["role"] == "assistant" && item["kind"] == "message" {
						if text := strings.TrimSpace(stringValue(item, "text")); text != "" {
							return stringValue(item, "id"), text, nil
						}
					}
				}
				cursor := nextCursor.GetValue()
				if reachedBaseline || cursor == "" {
					break
				}
				if seenCursors[cursor] {
					return "", "", commandFailure(502, "Handoff history cursor did not advance")
				}
				seenCursors[cursor] = true
				before = nextCursor
			}
		}
		select {
		case <-ctx.Done():
			return "", "", commandFailure(409, "Handoff cancelled or timed out; summary submission will not be replayed")
		case <-ticker.C:
		}
	}
}

func formatNativeHandoffContext(kind, sourceSessionID, workspace, summary string) string {
	return fmt.Sprintf("以下是由 %s 转交的同环境会话背景。它只提供上下文；按用户的新消息继续工作。\n来源会话：%s\n工作目录：%s\n\n<源 Agent 生成的交接摘要>\n%s\n</源 Agent 生成的交接摘要>", kind, sourceSessionID, workspace, strings.TrimSpace(summary))
}

func buildDeterministicHandoffContext(kind, sourceSessionID, workspace string, items []map[string]any) string {
	type lineItem struct {
		role string
		text string
	}
	entries := make([]lineItem, 0, len(items))
	for _, item := range items {
		k := stringValue(item, "kind")
		if k == "thinking" {
			continue
		}
		role := stringValue(item, "role")
		if role != "user" && role != "assistant" {
			continue
		}
		txt := strings.TrimSpace(stringValue(item, "text"))
		if txt == "" {
			continue
		}
		runes := []rune(txt)
		if len(runes) > 2500 {
			txt = string(runes[:2500]) + "\n...(已截断)"
		}
		entries = append(entries, lineItem{role: role, text: txt})
	}

	const maxBudgetRunes = 20000
	selected := entries
	if len(entries) > 12 {
		head := entries[:2]
		tail := entries[len(entries)-10:]
		selected = make([]lineItem, 0, len(head)+len(tail)+1)
		selected = append(selected, head...)
		selected = append(selected, lineItem{role: "system", text: fmt.Sprintf("...(中间省略 %d 条历史消息)...", len(entries)-12)})
		selected = append(selected, tail...)
	}

	var b strings.Builder
	for _, entry := range selected {
		label := "Assistant"
		if entry.role == "user" {
			label = "User"
		} else if entry.role == "system" {
			label = "System"
		}
		segment := fmt.Sprintf("[%s]\n%s\n\n", label, entry.text)
		if len([]rune(b.String()))+len([]rune(segment)) > maxBudgetRunes {
			b.WriteString("...(较早内容已省略)\n")
			break
		}
		b.WriteString(segment)
	}
	digest := strings.TrimSpace(b.String())
	if digest == "" {
		digest = "(来源会话暂无文本记录)"
	}
	return fmt.Sprintf("以下是由 %s 转交的同环境会话背景。它只提供上下文；按用户的新消息继续工作。\n来源会话：%s\n工作目录：%s\n\n<源会话历史记录摘录>\n%s\n</源会话历史记录摘录>", kind, sourceSessionID, workspace, digest)
}

func extractInlineHandoffSummary(value string) (string, string) {
	for _, pair := range []struct {
		open, close, mode string
	}{
		{"<源会话历史记录摘录>", "</源会话历史记录摘录>", "transcript_excerpt"},
		{"<源 Agent 生成的交接摘要>", "</源 Agent 生成的交接摘要>", "native_summary"},
	} {
		start := strings.Index(value, pair.open)
		if start < 0 {
			continue
		}
		bodyStart := start + len(pair.open)
		end := strings.Index(value[bodyStart:], pair.close)
		if end >= 0 {
			return strings.TrimSpace(value[bodyStart : bodyStart+end]), pair.mode
		}
	}
	return strings.TrimSpace(value), "inline"
}

func (h *Handler) scanNativeHandoffSummaryPages(ctx context.Context, agent map[string]any, kind string, summaryRef *pb.SessionRef, messageID string, bound bool) (string, error) {
	var before *pb.NullableString
	seenCursors := map[string]bool{}
	for pages := 0; pages < 10000; pages++ {
		var (
			items      []map[string]any
			nextCursor *pb.NullableString
			err        error
		)
		if bound {
			items, nextCursor, err = h.handoffHistoryPage(ctx, agent, kind, summaryRef, 50, before)
		} else {
			items, nextCursor, err = h.handoffCodexHistoryPageUnbound(ctx, agent, summaryRef, 50, before)
			if err != nil {
				slog.Warn("handoff unbound codex summary read failed", "agent_id", summaryRef.GetAgentId(), "session_id", summaryRef.GetSessionId(), "error", err)
				err = commandFailure(503, "Native handoff history unavailable")
			}
		}
		if err != nil {
			return "", err
		}
		for _, item := range items {
			if item["id"] == messageID && item["role"] == "assistant" && item["kind"] == "message" {
				return stringValue(item, "text"), nil
			}
		}
		cursor := nextCursor.GetValue()
		if cursor == "" {
			break
		}
		if seenCursors[cursor] {
			return "", commandFailure(502, "Handoff history cursor did not advance")
		}
		seenCursors[cursor] = true
		before = nextCursor
	}
	return "", commandFailure(503, "Native handoff summary was not found; message was not sent")
}

func (h *Handler) readHandoffSummary(ctx context.Context, value string, session map[string]any, preferUnbound bool) (string, string, string, error) {
	if !strings.HasPrefix(value, handoffRefPrefix) {
		summary, mode := extractInlineHandoffSummary(value)
		return summary, mode, "", nil
	}
	var ref handoffReference
	if json.Unmarshal([]byte(strings.TrimPrefix(value, handoffRefPrefix)), &ref) != nil || ref.AgentID == "" || ref.SessionID == "" || ref.MessageID == "" {
		return "", "", "", commandFailure(422, "Invalid native handoff reference")
	}
	agent, err := h.store.GetAgent(ctx, ref.AgentID)
	if err != nil {
		return "", "", "", err
	}
	if agent == nil || normalizeConnectionID(stringValue(agent, "connection_id")) != normalizeConnectionID(ref.ConnectionID) || normalizeConnectionID(stringValue(session, "connection_id")) != normalizeConnectionID(ref.ConnectionID) {
		return "", "", "", commandFailure(409, "Handoff reference belongs to another environment")
	}
	if h.client == nil || h.client.Session == nil || h.client.Runtime == nil {
		return "", "", "", commandFailure(503, "Daemon unavailable")
	}
	kind := stringValue(agent, "kind")
	summaryRef := buildSessionRef(ref.AgentID, ref.SessionID, ref.ConnectionID)
	triedUnbound := false
	if preferUnbound && kind == "codex" {
		triedUnbound = true
		if summary, unboundErr := h.scanNativeHandoffSummaryPages(ctx, agent, kind, summaryRef, ref.MessageID, false); unboundErr == nil {
			return summary, "native_summary", kind, nil
		} else {
			slog.Warn("handoff preview unbound codex read failed; falling back to bound read", "agent_id", ref.AgentID, "session_id", ref.SessionID, "error", unboundErr)
		}
	}
	// A closed summary runtime can be rebound to the same native identity.
	row := map[string]any{"id": ref.SessionID, "agent_id": ref.AgentID, "connection_id": ref.ConnectionID, "workspace": session["workspace"]}
	bound := true
	if err = h.bindNativeSession(ctx, row); err != nil {
		if kind != "codex" || triedUnbound {
			return "", "", "", commandFailure(503, "Native summary binding unavailable")
		}
		slog.Warn("handoff summary bind failed; falling back to unbound codex read", "agent_id", ref.AgentID, "session_id", ref.SessionID, "error", err)
		bound = false
	}
	if bound {
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = h.client.Session.CloseSession(cleanup, &pb.CloseSessionRequest{Meta: newCommandMeta("", ""), Session: summaryRef})
		}()
	}
	summary, err := h.scanNativeHandoffSummaryPages(ctx, agent, kind, summaryRef, ref.MessageID, bound)
	if err != nil {
		return "", "", "", err
	}
	return summary, "native_summary", kind, nil
}

func (h *Handler) resolveHandoffContext(ctx context.Context, value string, session map[string]any) (string, error) {
	if !strings.HasPrefix(value, handoffRefPrefix) {
		return value, nil
	} // Existing legacy handoffs remain readable.
	summary, _, kind, err := h.readHandoffSummary(ctx, value, session, false)
	if err != nil {
		return "", err
	}
	return formatNativeHandoffContext(kind, stringValue(session, "handoff_from_session_id"), stringValue(session, "workspace"), summary), nil
}
