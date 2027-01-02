package sessions

import "testing"

func TestCodexHistoryMessageKinds(t *testing.T) {
	for _, tc := range []struct{ native, kind, role string }{
		{"agentMessage", "message", "assistant"}, {"userMessage", "message", "user"},
		{"reasoning", "thinking", "assistant"}, {"plan", "message", "assistant"},
	} {
		rows := projectHistoryItem(map[string]any{"id": "item", "type": tc.native, "role": tc.role, "text": "progress"}, "a", "s", "s", "a", "codex")
		if len(rows) != 1 || rows[0]["kind"] != tc.kind || rows[0]["role"] != tc.role {
			t.Errorf("%s: %+v", tc.native, rows)
		}
	}
}

func TestProjectHistoryItemCodexToolsCarryNameAndArguments(t *testing.T) {
	command := projectHistoryItem(map[string]any{
		"id": "cmd-1", "type": "commandExecution", "command": "git status", "cwd": "/work",
		"status": "completed", "aggregatedOutput": "clean", "exitCode": float64(0),
	}, "a", "s", "native", "a", "codex")
	if len(command) != 1 {
		t.Fatalf("rows = %d", len(command))
	}
	tool, _ := command[0]["tool"].(map[string]any)
	args, _ := tool["arguments"].(map[string]any)
	if tool["name"] != "commandExecution" || args["command"] != "git status" || tool["status"] != "completed" {
		t.Fatalf("command tool = %+v", tool)
	}
	if command[0]["text"] != "clean" {
		t.Fatalf("command output = %v", command[0]["text"])
	}

	change := projectHistoryItem(map[string]any{
		"id": "fc-1", "type": "fileChange", "status": "failed",
		"changes": []any{map[string]any{"path": "a.go", "diff": "@@"}},
	}, "a", "s", "native", "a", "codex")
	tool, _ = change[0]["tool"].(map[string]any)
	args, _ = tool["arguments"].(map[string]any)
	if tool["name"] != "fileChange" || tool["status"] != "failed" || len(args["changes"].([]any)) != 1 {
		t.Fatalf("fileChange tool = %+v", tool)
	}

	mcp := projectHistoryItem(map[string]any{
		"id": "m-1", "type": "mcpToolCall", "server": "docs", "tool": "search", "status": "inProgress",
		"arguments": map[string]any{"q": "x"},
	}, "a", "s", "native", "a", "codex")
	tool, _ = mcp[0]["tool"].(map[string]any)
	if tool["name"] != "mcp:docs/search" || tool["status"] != "running" {
		t.Fatalf("mcp tool = %+v", tool)
	}
}

func TestCodexToolFromItemSubagentOutputsAndStatusNormalization(t *testing.T) {
	// collabAgentToolCall without agentsStates must NOT produce literal "null".
	subEmpty := projectHistoryItem(map[string]any{
		"id": "sub-1", "type": "collabAgentToolCall", "tool": "spawnAgent", "status": "in_progress",
	}, "a", "s", "native", "a", "codex")
	if len(subEmpty) != 1 {
		t.Fatalf("rows = %d", len(subEmpty))
	}
	subTool, _ := subEmpty[0]["tool"].(map[string]any)
	if subTool["name"] != "spawnAgent" || subTool["status"] != "running" {
		t.Fatalf("subagent tool = %+v", subTool)
	}
	if subEmpty[0]["text"] != "" {
		t.Fatalf("expected empty text when agentsStates is absent, got %q", subEmpty[0]["text"])
	}

	// subAgentActivity with message fallback and succeeded status.
	subAct := projectHistoryItem(map[string]any{
		"id": "sub-2", "type": "subAgentActivity", "status": "succeeded", "message": "child finished",
	}, "a", "s", "native", "a", "codex")
	subActTool, _ := subAct[0]["tool"].(map[string]any)
	if subActTool["name"] != "subAgentActivity" || subActTool["status"] != "completed" || subAct[0]["text"] != "child finished" {
		t.Fatalf("subAgentActivity = %+v", subAct[0])
	}

	// fileChange with aggregatedOutput and error status.
	fc := projectHistoryItem(map[string]any{
		"id": "fc-2", "type": "fileChange", "status": "error", "aggregatedOutput": "patch rejected",
		"changes": []any{map[string]any{"path": "b.go"}},
	}, "a", "s", "native", "a", "codex")
	fcTool, _ := fc[0]["tool"].(map[string]any)
	if fcTool["status"] != "failed" || fc[0]["text"] != "patch rejected" {
		t.Fatalf("fileChange = %+v", fc[0])
	}

	// mcpToolCall with progressMessage while running.
	mcpProg := projectHistoryItem(map[string]any{
		"id": "m-2", "type": "mcpToolCall", "server": "git", "tool": "diff", "status": "in_progress",
		"progressMessage": "reading repo...",
	}, "a", "s", "native", "a", "codex")
	mcpTool, _ := mcpProg[0]["tool"].(map[string]any)
	if mcpTool["status"] != "running" || mcpProg[0]["text"] != "reading repo..." {
		t.Fatalf("mcp progress = %+v", mcpProg[0])
	}
}
