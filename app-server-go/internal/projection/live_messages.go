package projection

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"astrorder.dev/app-server/internal/store"
)

var projectionEventSeq atomic.Uint64

// nextProjectionEventID produces a strictly unique event ID even when multiple
// streaming notifications arrive within the same OS clock tick (especially on
// Windows where time.Now().UnixNano() resolution can be 0.5–15.6ms).
func nextProjectionEventID(prefix string) string {
	seq := projectionEventSeq.Add(1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), seq)
}

// Live transcript payloads travel to browsers only. History belongs to the runtime.
func liveMessageEvent(aid, sid, id, role, kind, text string, commandID any, delta bool) store.Event {
	eventType := "message.upsert"
	if delta {
		eventType = "message.delta"
	}
	return store.Event{ID: nextProjectionEventID("live-" + id), Type: eventType, AgentID: aid, SessionID: sid, Data: map[string]any{
		"id": id, "agent_id": aid, "session_id": sid, "role": role, "kind": kind, "text": text, "attachments": []any{}, "tool": nil, "created_at": time.Now().UTC().Format(time.RFC3339Nano), "command_id": commandID,
	}}
}

// codexLiveToolMessageEvent builds a transient message.upsert (cursor=0, never
// persisted to app SQLite) for Codex native tool items (commandExecution,
// fileChange, mcpToolCall, webSearch, dynamicToolCall) matching the exact shape
// returned by GET /api/v1/sessions/{id}/messages (codexToolFromItem).
func codexLiveToolMessageEvent(aid, sid, method string, turnID any, item map[string]any) (store.Event, bool) {
	if aid == "" || sid == "" || item == nil {
		return store.Event{}, false
	}
	itemID, _ := item["id"].(string)
	if itemID == "" {
		return store.Event{}, false
	}
	itemType, _ := item["type"].(string)
	rawStatus, _ := item["status"].(string)
	if rawStatus == "" {
		if method == "item/completed" {
			rawStatus = "completed"
		} else {
			rawStatus = "inProgress"
		}
	}
	toolStatus := codexLiveToolStatus(rawStatus)

	var tool map[string]any
	var output string
	switch itemType {
	case "commandExecution":
		cmd, _ := item["command"].(string)
		args := map[string]any{"command": cmd}
		if cwd, _ := item["cwd"].(string); cwd != "" {
			args["cwd"] = cwd
		}
		tool = map[string]any{"name": "commandExecution", "arguments": args, "status": toolStatus}
		if code, ok := item["exitCode"]; ok && code != nil {
			tool["exit_code"] = code
		}
		output, _ = item["aggregatedOutput"].(string)
	case "fileChange":
		changes, _ := item["changes"].([]any)
		if changes == nil {
			changes = []any{}
		}
		tool = map[string]any{"name": "fileChange", "arguments": map[string]any{"changes": changes}, "status": toolStatus}
	case "mcpToolCall":
		toolName, _ := item["tool"].(string)
		name := "mcp:" + toolName
		if server, _ := item["server"].(string); server != "" {
			name = "mcp:" + server + "/" + toolName
		}
		args := item["arguments"]
		if args == nil {
			args = map[string]any{}
		}
		if result, ok := item["result"]; ok && result != nil {
			output = codexLiveJSONText(result)
		} else if failure, ok := item["error"]; ok && failure != nil {
			output = codexLiveJSONText(failure)
		}
		tool = map[string]any{"name": name, "arguments": args, "status": toolStatus}
	case "webSearch":
		args := map[string]any{}
		if query, _ := item["query"].(string); query != "" {
			args["query"] = query
		}
		tool = map[string]any{"name": "web_search", "arguments": args, "status": toolStatus}
	case "dynamicToolCall":
		name, _ := item["tool"].(string)
		if name == "" {
			name = "tool"
		}
		args := item["arguments"]
		if args == nil {
			args = map[string]any{}
		}
		if content, ok := item["contentItems"]; ok && content != nil {
			output = codexLiveJSONText(content)
		}
		tool = map[string]any{"name": name, "arguments": args, "status": toolStatus}
	default:
		return store.Event{}, false
	}

	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	data := map[string]any{
		"id":          itemID,
		"agent_id":    aid,
		"session_id":  sid,
		"role":        "tool",
		"kind":        "tool",
		"text":        output,
		"attachments": []any{},
		"tool":        tool,
		"created_at":  nowISO,
		"command_id":  nil,
		"turn_id":     turnID,
	}
	if method == "item/completed" || toolStatus == "completed" || toolStatus == "failed" {
		data["completed_at"] = nowISO
	}
	return store.Event{
		ID:        nextProjectionEventID("live-tool-" + itemID),
		Type:      "message.upsert",
		AgentID:   aid,
		SessionID: sid,
		Data:      data,
	}, true
}

func codexLiveToolStatus(native string) string {
	switch strings.ToLower(strings.TrimSpace(native)) {
	case "inprogress", "in_progress", "running":
		return "running"
	case "failed", "declined", "error":
		return "failed"
	case "completed", "succeeded":
		return "completed"
	default:
		return native
	}
}

func codexLiveJSONText(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return strings.TrimSpace(string(raw))
}
