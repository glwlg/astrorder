package protocol

import (
	"astrorder.dev/session-daemon/internal/events"
	core "astrorder.dev/session-daemon/internal/runtime"
	"context"
	"errors"
	"strings"
	"time"
)

// validateSessionControl runs before reserving an operation: malformed
// envelopes cannot have reached native IO and must not create uncertainty.
func validateSessionControl(request map[string]any) string {
	action, _ := request["action"].(string)
	kind, _ := request["agent_type"].(string)
	id, _ := request["session_id"].(string)
	if raw, exists := request["params"]; exists {
		if _, ok := raw.(map[string]any); !ok {
			return "params must be an object"
		}
	}
	if (action == "session.create" || action == "session.spawn") && kind == "" {
		return "agent_type is required"
	}
	if action != "session.create" && action != "runtime.disconnect" && !strings.HasPrefix(action, "model_config.") && (id == "" || len(id) > 256) {
		return "session_id is invalid"
	}
	return ""
}

func (d *Daemon) RegisterRuntime(kind string, adapter core.Adapter) {
	d.registry.Register(kind, adapter)
}
func (d *Daemon) controlOnce(parent context.Context, request map[string]any) map[string]any {
	action, _ := request["action"].(string)
	switch action {
	case "session.create", "session.spawn", "session.send", "session.steer", "session.review", "session.compact", "model_config.apply", "model_config.reload":
		if err := d.journal.CheckAdmission(); err != nil {
			return errorResponse(request["request_id"], err.Error())
		}
	}
	if strings.HasPrefix(action, "model_config.") {
		return d.modelConfigControl(parent, request)
	}
	kind, _ := request["agent_type"].(string)
	id, _ := request["session_id"].(string)
	if action == "runtime.request" {
		if kind == "" {
			return errorResponse(request["request_id"], "agent_type is required")
		}
		if raw, exists := request["params"]; exists {
			if _, ok := raw.(map[string]any); !ok {
				return errorResponse(request["request_id"], "params must be an object")
			}
		}
		result, err := d.queryNativeAdmitted(parent, core.Request{AgentType: kind, Action: action, Fields: request})
		if err != nil {
			return errorResponse(request["request_id"], err.Error())
		}
		return map[string]any{"action": action + ".result", "request_id": request["request_id"], "daemon_id": d.daemonID, "result": result}
	}
	if action == "runtime.disconnect" {
		if kind == "" {
			return errorResponse(request["request_id"], "agent_type is required")
		}
		connID, _ := request["connection_id"].(string)
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		defer cancel()
		defer d.wakeModelReloads()

		disconnect := d.registry.DisconnectRuntime
		if request["confirm_active"] == true {
			disconnect = d.registry.ForceDisconnectRuntime
		}
		released, err := disconnect(ctx, kind, connID)
		if err != nil {
			return controlFailure(request["request_id"], err)
		}
		for _, sid := range released {
			_ = d.journal.TrackSession(sid, "idle")
		}
		if released == nil {
			released = []string{}
		}
		return map[string]any{
			"action":     "runtime.disconnect.result",
			"request_id": request["request_id"],
			"daemon_id":  d.daemonID,
			"result": map[string]any{
				"disconnected":      true,
				"released_sessions": released,
			},
		}
	}
	if action != "session.create" && action != "session.spawn" && !strings.HasPrefix(action, "session.") {
		return errorResponse(request["request_id"], "unsupported action")
	}
	if message := validateSessionControl(request); message != "" {
		return errorResponse(request["request_id"], message)
	}
	ctx, cancel := context.WithTimeout(parent, d.sessionControlTimeout(request))
	defer d.wakeModelReloads()
	defer cancel()
	r := core.Request{AgentType: kind, SessionID: id, Action: action, Fields: request}
	var result core.Result
	var err error
	switch action {
	case "session.disconnect":
		// Detach the App control transport, retaining daemon ownership and work.
		// Explicit runtime termination uses close/disconnect-runtime instead.
		current, exists := d.registry.Sessions()[id]
		if !exists {
			return errorResponse(request["request_id"], "session is not daemon-owned")
		}
		result = core.Result{SessionID: id, Status: current.Status, Payload: map[string]any{"disconnected": id, "keep_runtime": true}}
	case "session.create":
		result, err = d.registry.Create(ctx, r)
	case "session.spawn":
		_, previouslyOwned := d.registry.Sessions()[id]
		// Explicit attachment resumes the same persisted identity. Admit its
		// startup events before native IO, preserving the existing sequence.
		if err = d.journal.PrepareResume(id); err != nil {
			return errorResponse(request["request_id"], err.Error())
		}
		result, err = d.registry.Spawn(ctx, r)
		if err == nil {
			if params, ok := request["params"].(map[string]any); ok {
				if rc, ok := params["runtime_control"].(bool); ok && rc {
					d.BindAgentControlSession(result.SessionID, result.Payload)
					if (kind == "codex" || kind == "codex-ssh") && result.Payload["runtime_control"] == true && result.Status == "idle" {
						agentID, _ := result.Payload["agent_id"].(string)
						if agentID == "" {
							if connID, ok := result.Payload["connection_id"].(string); ok && connID != "" && connID != "local" {
								agentID = "ssh-codex-" + connID
							} else {
								agentID = "local-codex"
							}
						}
						agent := map[string]any{
							"id":            agentID,
							"kind":          "codex",
							"name":          "Codex",
							"status":        "ready",
							"control_state": "owned",
							"capabilities":  []string{"chat", "events", "history", "launch", "stop", "delete", "queue", "approvals", "task_events", "attachments"},
						}
						for _, key := range []string{"name", "runtime_id", "source_id", "connection_id"} {
							if v, ok := result.Payload[key]; ok {
								agent[key] = v
							}
						}
						err = d.Emit(result.SessionID, "connector.hello", agent, "")
					}
					if (kind == "antigravity" || kind == "antigravity-ssh") && result.Payload["runtime_control"] == true && result.Status == "idle" {
						agent := map[string]any{"id": result.Payload["agent_id"], "kind": "antigravity", "name": "Antigravity", "status": "ready", "control_state": "owned", "capabilities": []string{"chat", "events", "history", "launch", "stop", "delete", "queue", "approvals", "task_events", "attachments"}, "limitation": "基于官方 agy acp 协议接入，支持逐次权限审批、动态模型/思考强度/权限模式切换、原生上下文占用、多模态图片附件及会话删除；遵循 Google 规范不开放自动多 Agent 群聊与原生会话分叉。"}
						for _, key := range []string{"name", "runtime_id", "source_id", "connection_id"} {
							if v, ok := result.Payload[key]; ok {
								agent[key] = v
							}
						}
						err = d.Emit(result.SessionID, "connector.hello", agent, "")
					}
					if (kind == "grok" || kind == "grok-ssh") && result.Payload["runtime_control"] == true && result.Status == "idle" {
						agent := map[string]any{"id": result.Payload["agent_id"], "kind": "grok", "name": "Grok Build", "status": "ready", "control_state": "owned", "capabilities": []string{"chat", "events", "history", "launch", "delete", "queue", "approvals", "task_events", "attachments"}}
						for _, key := range []string{"name", "runtime_id", "source_id", "connection_id"} {
							if value, ok := result.Payload[key]; ok {
								agent[key] = value
							}
						}
						err = d.Emit(result.SessionID, "connector.hello", agent, "")
					}
					// A restarted App has already consumed the original hello.
					// Reannounce a confirmed live Hermes control transport.
					if previouslyOwned && result.Payload["runtime_control"] == true && result.Status == "idle" && (kind == "hermes" || kind == "ssh") {
						agent := map[string]any{"id": result.Payload["agent_id"], "kind": "hermes", "name": "Hermes", "status": "ready", "capabilities": []string{"chat", "events", "attachments", "approvals", "stop"}, "control_state": "owned"}
						for _, key := range []string{"name", "runtime_id", "source_id", "profile_name", "connection_id"} {
							if value, ok := result.Payload[key]; ok {
								agent[key] = value
							}
						}
						err = d.Emit(result.SessionID, "connector.hello", agent, "")
					}
				}
			}
		}
	default:
		if action == "session.close" {
			kind, _ = d.registry.ResolveSessionOwner(id, core.SessionReadIdentity{})
		}
		result, err = d.registry.Command(ctx, r)
	}
	if err != nil {
		return controlFailure(request["request_id"], err)
	}
	// Closing releases the native binding, but its persisted thread can wake.
	// Retiring its journal rejects startup events before TrackSession runs and
	// makes the adapter close the newly resumed transport. Only deletion retires.
	if result.Payload["deleted"] == result.SessionID || result.Payload["closed"] == true && kind == "pty" {
		err = d.journal.ForgetSession(result.SessionID)
	} else {
		if current, exists := d.registry.Sessions()[result.SessionID]; exists {
			result.Status = current.Status
		}
		err = d.journal.TrackSession(result.SessionID, result.Status)
	}
	if err != nil {
		response := errorResponse(request["request_id"], "runtime operation completed but durable session state failed: "+err.Error())
		response["session_id"] = result.SessionID
		response["runtime_result"] = result.Payload
		return response
	}
	payload := result.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	payload["status"] = result.Status
	return map[string]any{"action": action + ".result", "request_id": request["request_id"], "daemon_id": d.daemonID, "session_id": result.SessionID, "result": payload}
}

func controlFailure(requestID any, err error) map[string]any {
	response := errorResponse(requestID, err.Error())
	var rejected *core.RejectedBeforeDispatch
	if errors.As(err, &rejected) {
		response["rejected_before_dispatch"] = true
	}
	return response
}

// Emit commits native adapter output to the same replay/live stream.
func (d *Daemon) Emit(id, event string, payload map[string]any, status string) error {
	_, err := d.journal.Commit(id, event, payload, status)
	if err == nil && status == "idle" && event != "runtime.owner" {
		d.wakeModelReloads()
	}
	return err
}

// EmitBatch commits a burst of ordered adapter notifications in bounded atomic
// journal transactions while preserving exact per-session sequence ordering.
func (d *Daemon) EmitBatch(items []EventInput) error {
	if len(items) == 0 {
		return nil
	}
	now := float64(time.Now().UnixMicro()) / 1e6
	frames := make([]events.Frame, len(items))
	wake := false
	for i, item := range items {
		ts := now
		if item.TimestampMicros != nil {
			ts = float64(*item.TimestampMicros) / 1e6
		}
		frames[i] = events.Frame{
			Timestamp: ts,
			SessionID: item.SessionID,
			Event:     item.Event,
			Payload:   item.Payload,
			Status:    item.Status,
		}
		if item.Status == "idle" && item.Event != "runtime.owner" {
			wake = true
		}
	}
	if _, err := d.journal.CommitBatch(frames); err != nil {
		return err
	}
	if wake {
		d.wakeModelReloads()
	}
	return nil
}
