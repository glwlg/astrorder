package projection

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const maxLiveToolCacheEntries = 2048

type liveToolCache struct {
	mu    sync.Mutex
	items map[string]map[string]any
	order []string
}

var liveToolMetaCache = &liveToolCache{
	items: make(map[string]map[string]any),
}

func cloneShallowMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func liveToolCacheKey(scope, aid, sid, itemID string) string {
	return scope + "\x00" + aid + "\x00" + sid + "\x00" + itemID
}

func (c *liveToolCache) put(scope, aid, sid, itemID string, meta map[string]any) {
	if aid == "" || sid == "" || itemID == "" || meta == nil {
		return
	}
	key := liveToolCacheKey(scope, aid, sid, itemID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.items[key]; !exists {
		if len(c.order) >= maxLiveToolCacheEntries {
			evict := c.order[0]
			c.order = c.order[1:]
			delete(c.items, evict)
		}
		c.order = append(c.order, key)
	}
	c.items[key] = cloneShallowMap(meta)
}

func (c *liveToolCache) get(scope, aid, sid, itemID string) map[string]any {
	if aid == "" || sid == "" || itemID == "" {
		return nil
	}
	key := liveToolCacheKey(scope, aid, sid, itemID)
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneShallowMap(c.items[key])
}

func (c *liveToolCache) del(scope, aid, sid, itemID string) {
	if aid == "" || sid == "" || itemID == "" {
		return
	}
	key := liveToolCacheKey(scope, aid, sid, itemID)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, key)
}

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
// fileChange, mcpToolCall, webSearch, dynamicToolCall, collabAgentToolCall,
// subAgentActivity) matching the exact shape returned by GET /api/v1/sessions/{id}/messages.
func codexLiveToolMessageEvent(aid, sid, method string, turnID, commandID any, item map[string]any) (store.Event, bool) {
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
	case "collabAgentToolCall", "subAgentActivity":
		name, _ := item["tool"].(string)
		if name == "" {
			name = itemType
		}
		tool = map[string]any{"name": name, "arguments": item, "status": toolStatus}
		if states, ok := item["agentsStates"]; ok && states != nil {
			output = codexLiveJSONText(states)
		}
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

	if method == "item/completed" || toolStatus == "completed" || toolStatus == "failed" {
		liveToolMetaCache.del("codex", aid, sid, itemID)
	} else {
		liveToolMetaCache.put("codex", aid, sid, itemID, tool)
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
		"command_id":  commandID,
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

func codexLiveToolDeltaEvent(aid, sid, method, itemID string, turnID, commandID any, delta string, payload, params map[string]any) store.Event {
	var tool map[string]any
	if rawTool, ok := payload["tool"].(map[string]any); ok && len(rawTool) > 0 {
		tool = cloneShallowMap(rawTool)
	}
	if tool == nil {
		tool = liveToolMetaCache.get("codex", aid, sid, itemID)
	}
	if tool == nil {
		switch method {
		case "item/commandExecution/outputDelta":
			tool = map[string]any{"name": "commandExecution", "status": "running"}
			if cmd, _ := params["command"].(string); cmd != "" {
				tool["arguments"] = map[string]any{"command": cmd}
			}
		case "item/fileChange/outputDelta":
			tool = map[string]any{"name": "fileChange", "status": "running"}
		case "item/mcpToolCall/progress":
			name := "mcp"
			if toolName, _ := params["tool"].(string); toolName != "" {
				name = "mcp:" + toolName
				if server, _ := params["server"].(string); server != "" {
					name = "mcp:" + server + "/" + toolName
				}
			}
			tool = map[string]any{"name": name, "status": "running"}
		}
	}
	event := liveMessageEvent(aid, sid, itemID, "tool", "tool", delta, commandID, true)
	event.Data["turn_id"] = turnID
	if tool != nil {
		event.Data["tool"] = tool
	}
	return event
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
