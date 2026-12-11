package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
	"google.golang.org/protobuf/encoding/protowire"
)

func serveReactiveQuestionMockACP(r io.Reader, w io.Writer, homeDir string) {
	var writeMu sync.Mutex
	sendJSON := func(v map[string]any) {
		raw, _ := json.Marshal(v)
		raw = append(raw, '\n')
		writeMu.Lock()
		_, _ = w.Write(raw)
		writeMu.Unlock()
	}

	setNotFullyIdle := func(sid string, active int) {
		if homeDir == "" {
			return
		}
		dbDir := filepath.Join(homeDir, ".gemini", "antigravity-cli")
		_ = os.MkdirAll(dbDir, 0o755)
		db, err := sql.Open("sqlite", filepath.Join(dbDir, "conversation_summaries.db"))
		if err != nil {
			return
		}
		defer db.Close()
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			title TEXT,
			updated_at TEXT,
			workspace_uris TEXT,
			not_fully_idle INTEGER,
			killed INTEGER
		)`)
		_, _ = db.Exec(`INSERT INTO conversation_summaries(conversation_id,title,updated_at,workspace_uris,not_fully_idle,killed)
			VALUES(?,'开发','2026-11-18T09:37:54Z','[]',?,0)
			ON CONFLICT(conversation_id) DO UPDATE SET not_fully_idle=excluded.not_fully_idle`, sid, active)
	}

	const sid = "22222222-2222-4222-8222-222222222222"
	var promptMu sync.Mutex
	var stuckAskID any
	var stuckAskToolID string
	var stuckAskCounter int
	var stuckDeadlocked bool

	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 65536), 4_000_000)
	for scan.Scan() {
		line := bytes.TrimSpace(scan.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg map[string]any
		if json.Unmarshal(line, &msg) != nil {
			return
		}
		method := str(msg, "method")
		rawID := msg["id"]
		params, _ := msg["params"].(map[string]any)

		switch method {
		case "initialize":
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": map[string]any{"promptCapabilities": map[string]any{"image": true}},
				},
			})
		case "session/new":
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{"sessionId": sid},
			})
		case "session/cancel":
			promptMu.Lock()
			pendingID := stuckAskID
			toolID := stuckAskToolID
			stuckAskID = nil
			stuckAskToolID = ""
			promptMu.Unlock()
			if pendingID != nil {
				// Reproduce exact agy 1.5.27 session/cancel sequence:
				// tool_call_update(in_progress) -> tool_call_update(failed) -> prompt stopReason=cancelled.
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    toolID,
							"status":        "in_progress",
						},
					},
				})
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    toolID,
							"status":        "failed",
						},
					},
				})
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      pendingID,
					"result":  map[string]any{"stopReason": "cancelled"},
				})
			}
		case "session/prompt":
			var text string
			if blocks, ok := params["prompt"].([]any); ok {
				for _, b := range blocks {
					if m, ok := b.(map[string]any); ok {
						text += str(m, "text")
					}
				}
			}
			// Reproduce agy 1.5.27 steering deadlock: if a new session/prompt arrives
			// while a previous ask_question prompt is still uncancelled, close #1 with
			// end_turn and leave #2 hanging indefinitely.
			promptMu.Lock()
			if stuckAskID != nil {
				prevID := stuckAskID
				stuckAskID = nil
				stuckDeadlocked = true
				promptMu.Unlock()
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      prevID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
				continue
			}
			deadlocked := stuckDeadlocked
			promptMu.Unlock()
			if deadlocked {
				continue
			}

			switch {
			case strings.Contains(text, "STUCK_ASK"):
				promptMu.Lock()
				stuckAskCounter++
				toolID := "call-stuck-ask-" + string(rune('0'+stuckAskCounter))
				stuckAskID = rawID
				stuckAskToolID = toolID
				promptMu.Unlock()
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    toolID,
							"title":         "ask_question",
							"kind":          "other",
							"status":        "in_progress",
							"rawInput": map[string]any{
								"questions": []map[string]any{
									{
										"question":        "优先采用哪种制作路线？",
										"options":         []string{"(Recommended) 2K 视觉纪录片风", "实拍录屏快剪"},
										"is_multi_select": false,
									},
								},
							},
						},
					},
				})
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    toolID,
							"title":         "ask_question",
							"kind":          "other",
							"status":        "pending",
						},
					},
				})
				// Intentionally do NOT return end_turn — matches agy 1.5.27 regression!

			case strings.Contains(text, "ANSWER_STUCK"):
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "GOT_STUCK_ANSWER:" + text},
						},
					},
				})
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      rawID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})

			case strings.Contains(text, "ASK_QUESTION"):
				// 1. in_progress tool_call
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call-ask-1",
							"title":         "ask_question",
							"kind":          "other",
							"status":        "in_progress",
							"rawInput": map[string]any{
								"questions": []map[string]any{
									{
										"question":        "选择展示方式？",
										"options":         []string{"新增直连标签页", "合并总览"},
										"is_multi_select": true,
									},
								},
							},
						},
					},
				})
				// 2. pending tool_call_update followed immediately by end_turn
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call-ask-1",
							"title":         "ask_question",
							"kind":          "other",
							"status":        "pending",
						},
					},
				})
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      rawID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})

			case strings.Contains(text, "ANSWER_QUESTION"):
				// agy completes the previous pending ask_question without repeating rawInput/title
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call-ask-1",
							"status":        "completed",
						},
					},
				})
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "收到选择，开始实现。"},
						},
					},
				})
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      rawID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})

			case strings.Contains(text, "BG_BUILD"):
				setNotFullyIdle(sid, 1)
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call-bg-1",
							"name":          "run_command",
							"status":        "completed",
							"rawInput":      map[string]any{"CommandLine": "npm run build"},
							"rawOutput":     "Tool is running as a background task with task id: " + sid + "/task-1",
						},
					},
				})
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "正在编译前后端产物，完成后继续发布。"},
						},
					},
				})
				// Return session/prompt early while background task is still running!
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      rawID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
				// Simulate background task finishing 450ms later and waking agy acp reactively
				go func() {
					time.Sleep(450 * time.Millisecond)
					sendJSON(map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": sid,
							"update": map[string]any{
								"sessionUpdate": "agent_thought_chunk",
								"content":       map[string]any{"type": "text", "text": "编译已完成，开始执行最终校验"},
							},
						},
					})
					sendJSON(map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": sid,
							"update": map[string]any{
								"sessionUpdate": "agent_message_chunk",
								"content":       map[string]any{"type": "text", "text": "全部编译与发布已完成。"},
							},
						},
					})
					time.Sleep(100 * time.Millisecond)
					setNotFullyIdle(sid, 0)
				}()
			}
		}
	}
}

func TestReactiveQuestionHelper(t *testing.T) {
	if os.Getenv("ASTRORDER_AGY_RQ_HELPER") != "1" {
		return
	}
	serveReactiveQuestionMockACP(os.Stdin, os.Stdout, os.Getenv("ASTRORDER_AGY_TEST_HOME"))
	os.Exit(0)
}

func TestAskQuestionPendingAndBackgroundReactiveLifecycle(t *testing.T) {
	exe, _ := os.Executable()
	home := t.TempDir()
	ws := t.TempDir()

	var mu sync.Mutex
	var events []map[string]any
	a := New(Config{
		Executable:  exe,
		Arguments:   []string{"-test.run=TestReactiveQuestionHelper", "--"},
		Environment: []string{"ASTRORDER_AGY_RQ_HELPER=1", "ASTRORDER_AGY_TEST_HOME=" + home},
		Workspace:   ws,
		Allowed:     []string{ws},
		Home:        home,
		AgentID:     "local-antigravity",
		Emit: func(id, event string, p map[string]any, status string) error {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, map[string]any{"event": event, "payload": p, "status": status})
			return nil
		},
	})
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{})
	if err != nil {
		t.Fatal(err)
	}

	// Part 1: ask_question pauses cleanly with awaiting_input=true and async question message.
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"text": "ASK_QUESTION", "command_id": "cmd-ask"},
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for a.Snapshot()[created.SessionID].Status == "running" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := a.Snapshot()[created.SessionID].Status; got != "idle" {
		t.Fatalf("expected idle while awaiting async question input, got %s", got)
	}

	mu.Lock()
	var sawAsyncQuestion, sawAwaitingCmd, sawRawAskTool bool
	for _, ev := range events {
		p, _ := ev["payload"].(map[string]any)
		if str(p, "type") == "message.upsert" {
			data, _ := p["data"].(map[string]any)
			if str(data, "delivery") == "async" && str(data, "role") == "assistant" {
				sawAsyncQuestion = true
				qs, _ := data["questions"].([]map[string]any)
				if len(qs) != 1 || qs[0]["multi_select"] != true {
					t.Fatalf("expected multi_select async question, got %#v", data)
				}
			}
			if str(data, "role") == "tool" {
				toolMap, _ := data["tool"].(map[string]any)
				if str(toolMap, "name") == "ask_question" {
					sawRawAskTool = true
				}
			}
		}
		if str(p, "type") == "command.upsert" {
			data, _ := p["data"].(map[string]any)
			if str(data, "id") == "cmd-ask" && str(data, "state") == "completed" && data["awaiting_input"] == true {
				sawAwaitingCmd = true
			}
		}
	}
	events = nil
	mu.Unlock()

	if !sawAsyncQuestion || !sawAwaitingCmd || sawRawAskTool {
		t.Fatalf("ask_question mismatch: async=%v awaitingCmd=%v rawTool=%v", sawAsyncQuestion, sawAwaitingCmd, sawRawAskTool)
	}

	// Answering ask_question must not emit an orphan generic tool message.
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"text": "ANSWER_QUESTION", "command_id": "cmd-answer"},
	}); err != nil {
		t.Fatal(err)
	}
	for a.Snapshot()[created.SessionID].Status == "running" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	for _, ev := range events {
		p, _ := ev["payload"].(map[string]any)
		if str(p, "type") == "message.upsert" {
			data, _ := p["data"].(map[string]any)
			if str(data, "role") == "tool" {
				t.Fatalf("unexpected orphan tool message on ask_question completion: %#v", data)
			}
		}
	}
	events = nil
	mu.Unlock()

	// Part 2: Background task keeps session running across intermediate reply until reactive wakeup finishes.
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"text": "BG_BUILD", "command_id": "cmd-bg"},
	}); err != nil {
		t.Fatal(err)
	}

	// Wait 200ms: session/prompt has already returned after "正在编译前后端产物...",
	// but task-1 is still running (not_fully_idle=1), so session MUST stay running and cmd-bg MUST NOT complete yet!
	time.Sleep(200 * time.Millisecond)
	if got := a.Snapshot()[created.SessionID].Status; got != "running" {
		t.Fatalf("session prematurely became %s while background task was still running", got)
	}
	mu.Lock()
	for _, ev := range events {
		p, _ := ev["payload"].(map[string]any)
		if str(p, "type") == "command.upsert" {
			data, _ := p["data"].(map[string]any)
			if str(data, "id") == "cmd-bg" && str(data, "state") == "completed" {
				mu.Unlock()
				t.Fatalf("premature command.upsert completed while background task still active: %#v", data)
			}
		}
	}
	mu.Unlock()

	// Wait for reactive wakeup to complete and clear not_fully_idle=0.
	deadline = time.Now().Add(6 * time.Second)
	for a.Snapshot()[created.SessionID].Status == "running" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := a.Snapshot()[created.SessionID].Status; got != "idle" {
		t.Fatalf("session did not settle to idle after reactive turn finished: %s", got)
	}

	mu.Lock()
	defer mu.Unlock()
	completedCount := 0
	msgIDs := map[string]string{}
	for _, ev := range events {
		p, _ := ev["payload"].(map[string]any)
		if str(p, "type") == "command.upsert" {
			data, _ := p["data"].(map[string]any)
			if str(data, "id") == "cmd-bg" && str(data, "state") == "completed" {
				completedCount++
			}
		}
		if str(p, "type") == "message.upsert" {
			data, _ := p["data"].(map[string]any)
			if str(data, "role") == "assistant" && str(data, "text") != "" {
				msgIDs[str(data, "id")] = str(data, "text")
			}
		}
	}
	if completedCount != 1 {
		t.Fatalf("expected exactly 1 terminal command.upsert after reactive completion, got %d", completedCount)
	}
	if len(msgIDs) < 2 {
		t.Fatalf("expected distinct live assistant messages across initial + reactive turns, got %#v", msgIDs)
	}
}

func TestDecodeStepAskQuestionPendingAndCompleted(t *testing.T) {
	sid := "33333333-3333-4333-8333-333333333333"
	rawQuestions := `[{"question":"统计范围？","options":["(Recommended) 全部直连","仅 Antigravity"],"is_multi_select":false}]`

	var metaTool []byte
	metaTool = protowire.AppendTag(metaTool, 2, protowire.BytesType)
	metaTool = protowire.AppendString(metaTool, "ask_question")

	var meta []byte
	meta = protowire.AppendTag(meta, 4, protowire.BytesType)
	meta = protowire.AppendBytes(meta, metaTool)

	var kv []byte
	kv = protowire.AppendTag(kv, 1, protowire.BytesType)
	kv = protowire.AppendString(kv, "questions")
	kv = protowire.AppendTag(kv, 2, protowire.BytesType)
	kv = protowire.AppendString(kv, rawQuestions)

	var d140 []byte
	d140 = protowire.AppendTag(d140, 1, protowire.BytesType)
	d140 = protowire.AppendBytes(d140, kv)

	var step []byte
	step = protowire.AppendTag(step, 1, protowire.VarintType)
	step = protowire.AppendVarint(step, 99)
	step = protowire.AppendTag(step, 140, protowire.BytesType)
	step = protowire.AppendBytes(step, d140)

	pendingItem, err := decodeStep(sid, 10, 99, 1, step, meta)
	if err != nil {
		t.Fatal(err)
	}
	if pendingItem["role"] != "assistant" || pendingItem["kind"] != "message" || pendingItem["delivery"] != "async" || pendingItem["answered"] != false {
		t.Fatalf("unexpected pending ask_question item: %#v", pendingItem)
	}

	completedItem, err := decodeStep(sid, 10, 99, 3, step, meta)
	if err != nil {
		t.Fatal(err)
	}
	if completedItem["answered"] != true {
		t.Fatalf("expected completed ask_question to mark answered=true, got %#v", completedItem)
	}

	// Auto-released ask_question steps are persisted with status=6 (CANCELED) and no error details.
	// They must still decode as an async question card (not a raw failed tool JSON block).
	cancelledItem, err := decodeStep(sid, 10, 99, 6, step, meta)
	if err != nil {
		t.Fatal(err)
	}
	if cancelledItem["role"] != "assistant" || cancelledItem["kind"] != "message" || cancelledItem["delivery"] != "async" || cancelledItem["answered"] != false {
		t.Fatalf("expected cancelled ask_question without raw error to decode as async question, got %#v", cancelledItem)
	}

	// True failure status (state=7) still decodes as a tool error.
	failedItem, err := decodeStep(sid, 10, 99, 7, step, meta)
	if err != nil {
		t.Fatal(err)
	}
	if failedItem["role"] != "tool" || failedItem["kind"] != "tool" {
		t.Fatalf("expected state=7 ask_question to remain tool error, got %#v", failedItem)
	}
}

func TestStuckAskQuestionAutoReleaseGraceAndImmediateAnswer(t *testing.T) {
	origGrace := askQuestionPendingReleaseGraceNS.Load()
	origWait := askQuestionReleaseWaitTimeoutNS.Load()
	defer func() {
		askQuestionPendingReleaseGraceNS.Store(origGrace)
		askQuestionReleaseWaitTimeoutNS.Store(origWait)
	}()
	askQuestionReleaseWaitTimeoutNS.Store(int64(3 * time.Second))

	exe, _ := os.Executable()
	home := t.TempDir()
	ws := t.TempDir()

	var mu sync.Mutex
	var events []map[string]any
	a := New(Config{
		Executable:  exe,
		Arguments:   []string{"-test.run=TestReactiveQuestionHelper", "--"},
		Environment: []string{"ASTRORDER_AGY_RQ_HELPER=1", "ASTRORDER_AGY_TEST_HOME=" + home},
		Workspace:   ws,
		Allowed:     []string{ws},
		Home:        home,
		AgentID:     "local-antigravity",
		Emit: func(id, event string, p map[string]any, status string) error {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, map[string]any{"event": event, "payload": p, "status": status})
			return nil
		},
	})
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{})
	if err != nil {
		t.Fatal(err)
	}

	// Layer 1: agy 1.5.27 holds session/prompt open after ask_question(pending).
	// Grace timer auto-cancels the stuck prompt cleanly, preserves async question card,
	// marks cmd completed with awaiting_input=true, and lets the follow-up answer run without deadlocking.
	askQuestionPendingReleaseGraceNS.Store(int64(80 * time.Millisecond))
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"text": "STUCK_ASK", "command_id": "cmd-stuck-ask-1"},
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for a.Snapshot()[created.SessionID].Status == "running" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := a.Snapshot()[created.SessionID].Status; got != "idle" {
		t.Fatalf("Layer 1 failed to auto-release stuck ask_question to idle, got %s", got)
	}

	mu.Lock()
	var sawAsyncQ, sawCompletedAwaiting, sawFailedTask, sawRawTool bool
	for _, ev := range events {
		p, _ := ev["payload"].(map[string]any)
		switch str(p, "type") {
		case "message.upsert":
			data, _ := p["data"].(map[string]any)
			if str(data, "delivery") == "async" && str(data, "role") == "assistant" {
				sawAsyncQ = true
			}
			if str(data, "role") == "tool" {
				sawRawTool = true
			}
		case "task.upsert":
			data, _ := p["data"].(map[string]any)
			if str(data, "status") == "failed" {
				sawFailedTask = true
			}
		case "command.upsert":
			data, _ := p["data"].(map[string]any)
			if str(data, "id") == "cmd-stuck-ask-1" {
				if str(data, "state") == "completed" && data["error"] == nil && data["awaiting_input"] == true {
					sawCompletedAwaiting = true
				} else {
					mu.Unlock()
					t.Fatalf("unexpected command.upsert for auto-released ask_question: %#v", data)
				}
			}
		}
	}
	events = nil
	mu.Unlock()
	if !sawAsyncQ || !sawCompletedAwaiting || sawFailedTask || sawRawTool {
		t.Fatalf("Layer 1 mismatch: asyncQ=%v completedAwaiting=%v failedTask=%v rawTool=%v", sawAsyncQ, sawCompletedAwaiting, sawFailedTask, sawRawTool)
	}

	// Send the answer after Layer 1 settled: must succeed cleanly without deadlocking.
	res1, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"text": "ANSWER_STUCK:2K视觉", "command_id": "cmd-stuck-ans-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res1.Payload["steered"] == true {
		t.Fatalf("expected non-steering send after Layer 1 auto-release, got %#v", res1.Payload)
	}
	deadline = time.Now().Add(4 * time.Second)
	for a.Snapshot()[created.SessionID].Status == "running" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := a.Snapshot()[created.SessionID].Status; got != "idle" {
		t.Fatalf("answer turn after Layer 1 did not finish cleanly, status=%s", got)
	}

	mu.Lock()
	var sawReply1, sawAnsCmd1 bool
	for _, ev := range events {
		p, _ := ev["payload"].(map[string]any)
		switch str(p, "type") {
		case "message.upsert":
			data, _ := p["data"].(map[string]any)
			if strings.Contains(str(data, "text"), "GOT_STUCK_ANSWER:ANSWER_STUCK:2K视觉") {
				sawReply1 = true
			}
		case "command.upsert":
			data, _ := p["data"].(map[string]any)
			if str(data, "id") == "cmd-stuck-ans-1" && str(data, "state") == "completed" {
				if data["awaiting_input"] == true {
					mu.Unlock()
					t.Fatalf("answer turn must not carry stale awaiting_input=true: %#v", data)
				}
				sawAnsCmd1 = true
			}
		}
	}
	events = nil
	mu.Unlock()
	if !sawReply1 || !sawAnsCmd1 {
		t.Fatalf("Layer 1 answer turn failed: reply=%v cmd=%v", sawReply1, sawAnsCmd1)
	}

	// Layer 2: User submits answer IMMEDIATELY before grace timer fires (grace = 5s).
	// session.send must synchronously cancel the stuck ask_question prompt, wait for idle,
	// and dispatch the answer as a non-steering prompt.
	askQuestionPendingReleaseGraceNS.Store(int64(5 * time.Second))
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"text": "STUCK_ASK", "command_id": "cmd-stuck-ask-2"},
	}); err != nil {
		t.Fatal(err)
	}

	// Wait until the async question card is emitted while session is still running.
	waitCard := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitCard) {
		mu.Lock()
		found := false
		for _, ev := range events {
			p, _ := ev["payload"].(map[string]any)
			if str(p, "type") == "message.upsert" {
				data, _ := p["data"].(map[string]any)
				if str(data, "delivery") == "async" && str(data, "role") == "assistant" {
					found = true
					break
				}
			}
		}
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := a.Snapshot()[created.SessionID].Status; got != "running" {
		t.Fatalf("expected session still running before Layer 2 immediate answer, got %s", got)
	}

	res2, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"text": "ANSWER_STUCK:立即回答", "command_id": "cmd-stuck-ans-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Payload["steered"] == true {
		t.Fatalf("Layer 2 must unblock and dispatch non-steering prompt, got %#v", res2.Payload)
	}

	deadline = time.Now().Add(4 * time.Second)
	for a.Snapshot()[created.SessionID].Status == "running" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := a.Snapshot()[created.SessionID].Status; got != "idle" {
		t.Fatalf("Layer 2 immediate answer turn did not finish cleanly, status=%s", got)
	}

	mu.Lock()
	defer mu.Unlock()
	var ask2DoneIdx, ans2DoneIdx = -1, -1
	var sawReply2, sawRawTool2 bool
	for idx, ev := range events {
		p, _ := ev["payload"].(map[string]any)
		switch str(p, "type") {
		case "message.upsert":
			data, _ := p["data"].(map[string]any)
			if str(data, "role") == "tool" {
				sawRawTool2 = true
			}
			if strings.Contains(str(data, "text"), "GOT_STUCK_ANSWER:ANSWER_STUCK:立即回答") {
				sawReply2 = true
			}
		case "command.upsert":
			data, _ := p["data"].(map[string]any)
			if str(data, "id") == "cmd-stuck-ask-2" && str(data, "state") == "completed" && data["awaiting_input"] == true {
				ask2DoneIdx = idx
			}
			if str(data, "id") == "cmd-stuck-ans-2" && str(data, "state") == "completed" {
				ans2DoneIdx = idx
			}
		}
	}
	if ask2DoneIdx < 0 || ans2DoneIdx < 0 || ask2DoneIdx >= ans2DoneIdx || !sawReply2 || sawRawTool2 {
		t.Fatalf("Layer 2 mismatch: ask2Idx=%d ans2Idx=%d reply=%v rawTool=%v", ask2DoneIdx, ans2DoneIdx, sawReply2, sawRawTool2)
	}
}

func TestReadHistoryCancelledAskQuestionMarksAnsweredAfterUserInput(t *testing.T) {
	dir := t.TempDir()
	sid := "44444444-4444-4444-8444-444444444444"
	dbPath := filepath.Join(dir, sid+".db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE steps (
		idx INTEGER PRIMARY KEY,
		step_type INTEGER,
		status INTEGER,
		step_format INTEGER,
		step_payload BLOB,
		metadata BLOB
	)`); err != nil {
		t.Fatal(err)
	}

	rawQuestions := `[{"question":"确认方案？","options":["(Recommended) 方案A","方案B"],"is_multi_select":false}]`
	var metaTool []byte
	metaTool = protowire.AppendTag(metaTool, 2, protowire.BytesType)
	metaTool = protowire.AppendString(metaTool, "ask_question")
	var meta []byte
	meta = protowire.AppendTag(meta, 4, protowire.BytesType)
	meta = protowire.AppendBytes(meta, metaTool)
	var kv []byte
	kv = protowire.AppendTag(kv, 1, protowire.BytesType)
	kv = protowire.AppendString(kv, "questions")
	kv = protowire.AppendTag(kv, 2, protowire.BytesType)
	kv = protowire.AppendString(kv, rawQuestions)
	var d140 []byte
	d140 = protowire.AppendTag(d140, 1, protowire.BytesType)
	d140 = protowire.AppendBytes(d140, kv)
	var askStep []byte
	askStep = protowire.AppendTag(askStep, 1, protowire.VarintType)
	askStep = protowire.AppendVarint(askStep, 132)
	askStep = protowire.AppendTag(askStep, 140, protowire.BytesType)
	askStep = protowire.AppendBytes(askStep, d140)

	if _, err := db.Exec(`INSERT INTO steps(idx, step_type, status, step_format, step_payload, metadata) VALUES(1, 132, 6, 0, ?, ?)`, askStep, meta); err != nil {
		t.Fatal(err)
	}

	// Before user answers, page reload keeps the auto-cancelled question open & answerable.
	items, _, err := readHistory(context.Background(), dir, sid, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0]["delivery"] != "async" || items[0]["answered"] != false {
		t.Fatalf("expected unanswered async question before user reply, got %#v", items)
	}

	// Once user submits an answer (step_type=14), history marks the earlier cancelled question answered=true.
	var userBody []byte
	userBody = protowire.AppendTag(userBody, 1, protowire.BytesType)
	userBody = protowire.AppendString(userBody, "(Recommended) 方案A")
	var userStep []byte
	userStep = protowire.AppendTag(userStep, 1, protowire.VarintType)
	userStep = protowire.AppendVarint(userStep, 14)
	userStep = protowire.AppendTag(userStep, 19, protowire.BytesType)
	userStep = protowire.AppendBytes(userStep, userBody)
	if _, err := db.Exec(`INSERT INTO steps(idx, step_type, status, step_format, step_payload, metadata) VALUES(2, 14, 3, 0, ?, ?)`, userStep, []byte{}); err != nil {
		t.Fatal(err)
	}

	items, _, err = readHistory(context.Background(), dir, sid, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0]["delivery"] != "async" || items[0]["answered"] != true || items[1]["role"] != "user" {
		t.Fatalf("expected cancelled ask_question to become answered=true after user input, got %#v", items)
	}
}
