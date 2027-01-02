package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestCodexCollabAgentAndOutputDeltaProjection(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "codex-s1", "agent_id": "codex-a1", "title": "Codex", "status": "running", "updated_at": "2026-12-30T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateCommand(ctx, map[string]any{
		"id": "cmd-run-1", "agent_id": "codex-a1", "session_id": "codex-s1", "action": "send", "text": "go",
	}, "running"); err != nil {
		t.Fatal(err)
	}

	run := func(payload map[string]any) []store.Event {
		t.Helper()
		var evs []store.Event
		if err := st.WithTx(ctx, func(tx *sql.Tx) error {
			var e error
			evs, e = projectCodexNotificationTx(ctx, tx, "codex-s1", "codex-a1", payload)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return evs
	}

	// 1. collabAgentToolCall without agentsStates emits live tool message.upsert (not "null") + subagent task.
	collabEvs := run(map[string]any{
		"frame": map[string]any{
			"method": "item/started",
			"params": map[string]any{
				"threadId": "codex-s1",
				"turnId":   "turn-1",
				"item": map[string]any{
					"id":                "collab-1",
					"type":              "collabAgentToolCall",
					"tool":              "spawnAgent",
					"status":            "inProgress",
					"receiverThreadIds": []any{"child-1"},
					"prompt":            "audit code",
				},
			},
		},
	})
	var sawCollabMsg, sawSubagentTask bool
	for _, ev := range collabEvs {
		if ev.Type == "message.upsert" && ev.Data["id"] == "collab-1" {
			sawCollabMsg = true
			if ev.Data["text"] == "null" {
				t.Fatalf("collabAgentToolCall emitted literal 'null' text: %+v", ev.Data)
			}
			if ev.Data["command_id"] != "cmd-run-1" {
				t.Fatalf("expected command_id='cmd-run-1', got %v", ev.Data["command_id"])
			}
			tool, _ := ev.Data["tool"].(map[string]any)
			if tool["name"] != "spawnAgent" || tool["status"] != "running" {
				t.Fatalf("unexpected collab tool payload: %+v", tool)
			}
		}
		if ev.Type == "task.upsert" && ev.Data["kind"] == "subagent" {
			sawSubagentTask = true
		}
	}
	if !sawCollabMsg || !sawSubagentTask {
		t.Fatalf("collabAgentToolCall projection incomplete: msg=%v task=%v", sawCollabMsg, sawSubagentTask)
	}

	// 2. commandExecution item/started caches arguments; outputDelta preserves tool metadata + command_id.
	_ = run(map[string]any{
		"frame": map[string]any{
			"method": "item/started",
			"params": map[string]any{
				"threadId": "codex-s1",
				"turnId":   "turn-1",
				"item": map[string]any{
					"id":      "cmd-item-42",
					"type":    "commandExecution",
					"command": "go test ./...",
					"cwd":     "/repo",
					"status":  "inProgress",
				},
			},
		},
	})
	deltaEvs := run(map[string]any{
		"frame": map[string]any{
			"method": "item/commandExecution/outputDelta",
			"params": map[string]any{
				"threadId": "codex-s1",
				"turnId":   "turn-1",
				"itemId":   "cmd-item-42",
				"delta":    "PASS\n",
			},
		},
	})
	var sawCmdDelta bool
	for _, ev := range deltaEvs {
		if ev.Type == "message.delta" && ev.Data["id"] == "cmd-item-42" {
			sawCmdDelta = true
			if ev.Data["command_id"] != "cmd-run-1" {
				t.Fatalf("outputDelta missing command_id: %+v", ev.Data)
			}
			tool, _ := ev.Data["tool"].(map[string]any)
			args, _ := tool["arguments"].(map[string]any)
			if tool["name"] != "commandExecution" || args["command"] != "go test ./..." {
				t.Fatalf("outputDelta lost cached tool arguments: %+v", tool)
			}
		}
	}
	if !sawCmdDelta {
		t.Fatalf("missing message.delta for commandExecution/outputDelta")
	}

	// 3. fileChange/outputDelta and mcpToolCall/progress map to tool message.delta with tool + command_id.
	fcEvs := run(map[string]any{
		"command_id": "cmd-explicit",
		"turn_id":    "turn-2",
		"tool":       map[string]any{"name": "fileChange", "status": "running"},
		"frame": map[string]any{
			"method": "item/fileChange/outputDelta",
			"params": map[string]any{
				"threadId": "codex-s1",
				"itemId":   "fc-1",
				"delta":    "+added line\n",
			},
		},
	})
	var sawFC bool
	for _, ev := range fcEvs {
		if ev.Type == "message.delta" && ev.Data["id"] == "fc-1" && ev.Data["command_id"] == "cmd-explicit" && ev.Data["turn_id"] == "turn-2" {
			tool, _ := ev.Data["tool"].(map[string]any)
			if tool["name"] == "fileChange" && ev.Data["text"] == "+added line\n" {
				sawFC = true
			}
		}
	}
	if !sawFC {
		t.Fatalf("fileChange/outputDelta not projected cleanly: %+v", fcEvs)
	}

	mcpEvs := run(map[string]any{
		"frame": map[string]any{
			"method": "item/mcpToolCall/progress",
			"params": map[string]any{
				"threadId": "codex-s1",
				"turnId":   "turn-2",
				"itemId":   "mcp-1",
				"server":   "docs",
				"tool":     "search",
				"message":  "indexing 50%",
			},
		},
	})
	var sawMCP bool
	for _, ev := range mcpEvs {
		if ev.Type == "message.delta" && ev.Data["id"] == "mcp-1" && ev.Data["text"] == "indexing 50%" {
			tool, _ := ev.Data["tool"].(map[string]any)
			if tool["name"] == "mcp:docs/search" {
				sawMCP = true
			}
		}
	}
	if !sawMCP {
		t.Fatalf("mcpToolCall/progress not projected cleanly: %+v", mcpEvs)
	}
}

func TestCodexServerRequestResolvedDeclineRestoreAndMissingNoCrash(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s1", "agent_id": "codex-a", "title": "Codex Approval", "status": "waiting_approval", "updated_at": "2026-12-30T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent(ctx, store.Event{
		ID: "req-1", Type: "approval.upsert", AgentID: "codex-a", SessionID: "s1",
		Data: map[string]any{"id": "codex:101", "agent_id": "codex-a", "session_id": "s1", "native_id": json.Number("101"), "state": "pending"},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Native Codex decision="decline" must map to state="rejected" AND restore session to "running" with session.upsert.
	var evs []store.Event
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		var e error
		evs, e = projectCodexNotificationWithStatusTx(ctx, tx, "s1", "codex-a", map[string]any{
			"agent_id":   "codex-a",
			"session_id": "s1",
			"frame": map[string]any{
				"method": "serverRequest/resolved",
				"params": map[string]any{
					"threadId":  "s1",
					"requestId": json.Number("101"),
					"decision":  "decline",
				},
			},
		}, pb.SessionStatus_SESSION_STATUS_UNSPECIFIED)
		return e
	}); err != nil {
		t.Fatalf("unexpected error projecting decline: %v", err)
	}
	var sawRejected, sawSessionRunning bool
	for _, ev := range evs {
		if ev.Type == "approval.upsert" && ev.Data["id"] == "codex:101" && ev.Data["state"] == "rejected" {
			sawRejected = true
		}
		if ev.Type == "session.upsert" && ev.Data["status"] == "running" {
			sawSessionRunning = true
		}
		if _, err := st.AppendEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if !sawRejected || !sawSessionRunning {
		t.Fatalf("decline resolution failed: sawRejected=%v sawSessionRunning=%v evs=%+v", sawRejected, sawSessionRunning, evs)
	}
	sess, _ := st.GetSession(ctx, "codex-a", "s1")
	if sess["status"] != "running" {
		t.Fatalf("session stayed stuck at %v instead of running", sess["status"])
	}

	// 2. Unmatched/already-settled requestId must NOT return ErrCorruptedFrame (must not crash Projection.Run).
	if _, err := st.UpdateSession(ctx, "codex-a", "s1", map[string]any{"status": "waiting_approval"}); err != nil {
		t.Fatal(err)
	}
	var orphanEvs []store.Event
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		var e error
		orphanEvs, e = projectCodexNotificationWithStatusTx(ctx, tx, "s1", "codex-a", map[string]any{
			"agent_id":   "codex-a",
			"session_id": "s1",
			"frame": map[string]any{
				"method": "serverRequest/resolved",
				"params": map[string]any{
					"threadId":  "s1",
					"requestId": json.Number("99999"),
					"decision":  "cancel",
				},
			},
		}, pb.SessionStatus_SESSION_STATUS_IDLE)
		return e
	}); err != nil {
		t.Fatalf("unmatched serverRequest/resolved crashed projection: %v", err)
	}
	sess, _ = st.GetSession(ctx, "codex-a", "s1")
	if sess["status"] != "idle" {
		t.Fatalf("expected authoritative IDLE restoration on unmatched resolved event, got %v (evs=%+v)", sess["status"], orphanEvs)
	}
}

func TestHermesWaitingApprovalStickyDeadlockUnlockedAndStructuredError(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "h1", "agent_id": "hermes-a", "title": "Hermes", "status": "waiting_approval", "updated_at": "2026-12-30T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent(ctx, store.Event{
		ID: "h-ap-1", Type: "approval.upsert", AgentID: "hermes-a", SessionID: "h1",
		Data: map[string]any{"id": "ap-1", "agent_id": "hermes-a", "session_id": "h1", "state": "pending"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateCommand(ctx, map[string]any{
		"id": "hcmd-1", "agent_id": "hermes-a", "session_id": "h1", "action": "send", "text": "hello",
	}, "running"); err != nil {
		t.Fatal(err)
	}

	// Authoritative IDLE command_complete MUST unlock waiting_approval and settle stale pending approvals.
	var evs []store.Event
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		var e error
		evs, e = projectHermesCommandCompleteTx(ctx, tx, "h1", map[string]any{
			"agent_id":   "hermes-a",
			"session_id": "h1",
			"command_id": "hcmd-1",
		}, pb.SessionStatus_SESSION_STATUS_IDLE)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if _, err := st.AppendEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	sess, _ := st.GetSession(ctx, "hermes-a", "h1")
	if sess["status"] != "idle" {
		t.Fatalf("Hermes waiting_approval remained sticky! got status=%v", sess["status"])
	}
	pending, _ := st.PendingApprovals(ctx)
	if len(pending) != 0 {
		t.Fatalf("expected stale pending approval to be cleaned up on IDLE, got %+v", pending)
	}

	// Structured JSON error object in payload["error"] must mark command failed and transition to error.
	if _, _, err := st.CreateCommand(ctx, map[string]any{
		"id": "hcmd-2", "agent_id": "hermes-a", "session_id": "h1", "action": "send", "text": "retry",
	}, "running"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateSession(ctx, "hermes-a", "h1", map[string]any{"status": "waiting_approval"}); err != nil {
		t.Fatal(err)
	}
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		_, e := projectHermesCommandCompleteTx(ctx, tx, "h1", map[string]any{
			"agent_id":   "hermes-a",
			"session_id": "h1",
			"command_id": "hcmd-2",
			"error":      map[string]any{"message": "upstream rate limit exceeded", "code": "429"},
		}, pb.SessionStatus_SESSION_STATUS_UNSPECIFIED)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	cmd2, _ := st.GetCommand(ctx, "hermes-a", "h1", "hcmd-2")
	if cmd2["state"] != "failed" || !strings.Contains(cmd2["error"].(string), "rate limit") {
		t.Fatalf("structured error object not extracted: %+v", cmd2)
	}
	sess, _ = st.GetSession(ctx, "hermes-a", "h1")
	if sess["status"] != "error" {
		t.Fatalf("expected error status on structured failure, got %v", sess["status"])
	}

	// session.error must also fail active commands and reject lingering pending approvals.
	if _, err := st.UpdateSession(ctx, "hermes-a", "h1", map[string]any{"status": "waiting_approval"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent(ctx, store.Event{
		ID: "h-ap-2", Type: "approval.upsert", AgentID: "hermes-a", SessionID: "h1",
		Data: map[string]any{"id": "ap-2", "agent_id": "hermes-a", "session_id": "h1", "state": "pending"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateCommand(ctx, map[string]any{
		"id": "hcmd-3", "agent_id": "hermes-a", "session_id": "h1", "action": "send", "text": "crash",
	}, "running"); err != nil {
		t.Fatal(err)
	}
	var errEvs []store.Event
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		var e error
		errEvs, e = projectSimpleSessionStatusTx(ctx, tx, "h1", "hermes-a", "error", "session.error", map[string]any{
			"agent_id":   "hermes-a",
			"session_id": "h1",
			"command_id": "hcmd-3",
			"error":      "ssh transport disconnected",
		})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range errEvs {
		if _, err := st.AppendEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	cmd3, _ := st.GetCommand(ctx, "hermes-a", "h1", "hcmd-3")
	if cmd3["state"] != "failed" || !strings.Contains(cmd3["error"].(string), "ssh transport disconnected") {
		t.Fatalf("session.error did not fail active command: %+v", cmd3)
	}
	pending, _ = st.PendingApprovals(ctx)
	if len(pending) != 0 {
		t.Fatalf("session.error left pending approvals: %+v", pending)
	}
}

func TestConnectorMessageDeltaProjectsTransientEvent(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var evs []store.Event
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		var e error
		evs, e = projectConnectorEventTx(ctx, tx, "agy-s1", "local-antigravity", map[string]any{
			"agent_id":   "local-antigravity",
			"session_id": "agy-s1",
			"type":       "message.delta",
			"data": map[string]any{
				"id":       "agy:live:1",
				"role":     "assistant",
				"kind":     "message",
				"text":     "hello ",
				"thinking": "step 1",
			},
		})
		return e
	}); err != nil {
		t.Fatalf("connector message.delta failed: %v", err)
	}
	if len(evs) != 1 || evs[0].Type != "message.delta" || evs[0].Data["text"] != "hello " || evs[0].Data["thinking"] != "step 1" {
		t.Fatalf("unexpected projected message.delta: %+v", evs)
	}
}

func TestGrokToolCallUpdatePreservesCachedInputAndTurnCompleteEmitsTaskUpsert(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "g1", "agent_id": "grok-a", "title": "Grok", "status": "running", "updated_at": "2026-12-30T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Initial tool_call with rawInput; projectTaskUpsertTx strips rawInput from SQLite,
	//    but liveToolMetaCache preserves it for subsequent tool_call_update.
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		_, e := handleGrokNotificationTx(ctx, tx, "g1", map[string]any{
			"agent_id":   "grok-a",
			"session_id": "g1",
			"frame": map[string]any{
				"params": map[string]any{
					"update": map[string]any{
						"sessionUpdate": "tool_call",
						"toolCallId":    "tc-grok-1",
						"title":         "Run shell",
						"kind":          "execute",
						"status":        "in_progress",
						"rawInput":      map[string]any{"command": "ls -la"},
					},
				},
			},
		})
		return e
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Incremental tool_call_update omitting rawInput must retain command/input!
	var updEvs []store.Event
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		var e error
		updEvs, e = handleGrokNotificationTx(ctx, tx, "g1", map[string]any{
			"agent_id":   "grok-a",
			"session_id": "g1",
			"frame": map[string]any{
				"params": map[string]any{
					"update": map[string]any{
						"sessionUpdate": "tool_call_update",
						"toolCallId":    "tc-grok-1",
						"status":        "in_progress",
						"rawOutput":     "total 12\n",
					},
				},
			},
		})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	var preservedInput bool
	for _, ev := range updEvs {
		if ev.Type == "message.upsert" && ev.Data["role"] == "tool" {
			tool, _ := ev.Data["tool"].(map[string]any)
			inp, _ := tool["input"].(map[string]any)
			if inp != nil && inp["command"] == "ls -la" {
				preservedInput = true
			}
		}
	}
	if !preservedInput {
		t.Fatalf("incremental grok tool_call_update wiped rawInput: %+v", updEvs)
	}

	// 3. turn_completed updates running tool tasks AND broadcasts task.upsert.
	var doneEvs []store.Event
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		var e error
		doneEvs, e = handleGrokNotificationTx(ctx, tx, "g1", map[string]any{
			"agent_id":   "grok-a",
			"session_id": "g1",
			"frame": map[string]any{
				"params": map[string]any{
					"update": map[string]any{
						"sessionUpdate": "turn_completed",
					},
				},
			},
		})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	var sawTaskUpsert bool
	for _, ev := range doneEvs {
		if ev.Type == "task.upsert" && ev.Data["id"] == "grok:tool:tc-grok-1" && ev.Data["status"] == "completed" {
			sawTaskUpsert = true
		}
	}
	if !sawTaskUpsert {
		t.Fatalf("turn_completed did not broadcast task.upsert for finalized running tool task: %+v", doneEvs)
	}
}
