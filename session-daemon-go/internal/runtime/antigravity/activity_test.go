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
	"sync"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
	"google.golang.org/protobuf/encoding/protowire"
)

func encodeRawSummaryFields(bgTaskCount uint64, hasRunningSubagents bool) []byte {
	var b []byte
	if bgTaskCount > 0 {
		b = protowire.AppendTag(b, 29, protowire.VarintType)
		b = protowire.AppendVarint(b, bgTaskCount)
	}
	if hasRunningSubagents {
		b = protowire.AppendTag(b, 30, protowire.VarintType)
		b = protowire.AppendVarint(b, 1)
	}
	return b
}

func encodeTaskDetailsProto(taskID, logURI string, startedAt time.Time) []byte {
	var b []byte
	if taskID != "" {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendString(b, taskID)
	}
	if logURI != "" {
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendString(b, logURI)
	}
	if !startedAt.IsZero() {
		var ts []byte
		ts = protowire.AppendTag(ts, 1, protowire.VarintType)
		ts = protowire.AppendVarint(ts, uint64(startedAt.Unix()))
		b = protowire.AppendTag(b, 8, protowire.BytesType)
		b = protowire.AppendBytes(b, ts)
	}
	return b
}

func setupRealSchemaAntigravityDB(t *testing.T, home, sid, runStatus string, notFullyIdle, lastUserStep int, rawSummary []byte) {
	t.Helper()
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(filepath.Join(cliDir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(cliDir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS conversation_summaries (
		conversation_id TEXT PRIMARY KEY,
		title TEXT,
		last_modified_time TEXT,
		workspace_uris TEXT,
		status TEXT,
		not_fully_idle INTEGER,
		killed INTEGER,
		last_user_input_step_index INTEGER,
		raw_summary BLOB
	)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO conversation_summaries
		(conversation_id, title, last_modified_time, workspace_uris, status, not_fully_idle, killed, last_user_input_step_index, raw_summary)
		VALUES (?, 'life', '2026-12-09 12:04:45.552192533+00:00', '["file:///tmp"]', ?, ?, 0, ?, ?)
		ON CONFLICT(conversation_id) DO UPDATE SET
			status=excluded.status,
			not_fully_idle=excluded.not_fully_idle,
			last_user_input_step_index=excluded.last_user_input_step_index,
			raw_summary=excluded.raw_summary`,
		sid, runStatus, notFullyIdle, lastUserStep, rawSummary)
	if err != nil {
		t.Fatal(err)
	}
}

func writeConversationStepRow(t *testing.T, home, sid string, idx, status int, payload, taskDetails []byte) {
	t.Helper()
	convPath := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", sid+".db")
	db, err := sql.Open("sqlite", convPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS steps (
		idx INTEGER PRIMARY KEY,
		step_type INTEGER,
		status INTEGER,
		task_details BLOB,
		step_payload BLOB
	)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO steps(idx, step_type, status, task_details, step_payload) VALUES (?, 132, ?, ?, ?)`,
		idx, status, taskDetails, payload)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInspectConversationActivityIgnoresStaleEarlierTurnBackgroundTask(t *testing.T) {
	home := t.TempDir()
	const sid = "e5120b48-244f-44bc-9e31-feba735d0922"
	ctx := context.Background()

	// Exact regression of life session stuck running 13.5h:
	// status=CASCADE_RUN_STATUS_IDLE, not_fully_idle=1, background_task_count=1,
	// last_user_input_step_index=224, while the only running task is step 104 from an earlier turn.
	setupRealSchemaAntigravityDB(t, home, sid, "CASCADE_RUN_STATUS_IDLE", 1, 224, encodeRawSummaryFields(1, false))
	writeConversationStepRow(
		t,
		home,
		sid,
		104,
		2,
		[]byte(`{"BypassSandbox":true,"CommandLine":"cmd.exe /c start cloudmusic.exe"}`),
		encodeTaskDetailsProto(sid+"/task-104", "", time.Now()),
	)

	active, known := isConversationNotFullyIdleForHome(ctx, home, sid)
	if !known {
		t.Fatal("expected conversation activity to be known")
	}
	if active {
		t.Fatal("expected idle conversation with only earlier-turn background task to NOT be active")
	}
	if err := validateResumeStateForHome(ctx, home, sid, false); err != nil {
		t.Fatalf("expected idle conversation with stale bg task to be resumable, got %v", err)
	}
	items, err := listSessionsForHome(ctx, home, "local-antigravity", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || str(items[0], "status") != "idle" {
		t.Fatalf("expected listed session status=idle, got %#v", items)
	}
}

func TestInspectConversationActivityKeepsRunningCascadeAndSubagentsActive(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()

	const runningSID = "34139e95-18fb-4cfd-8da8-3fbf535fdd09"
	setupRealSchemaAntigravityDB(t, home, runningSID, "CASCADE_RUN_STATUS_RUNNING", 1, 100, encodeRawSummaryFields(0, false))
	if active, known := isConversationNotFullyIdleForHome(ctx, home, runningSID); !known || !active {
		t.Fatalf("expected CASCADE_RUN_STATUS_RUNNING to be active, got active=%v known=%v", active, known)
	}

	const subagentParentSID = "841f568e-d666-4c2c-b43d-a2c324d8f736"
	setupRealSchemaAntigravityDB(t, home, subagentParentSID, "CASCADE_RUN_STATUS_IDLE", 1, 39, encodeRawSummaryFields(0, true))
	if active, known := isConversationNotFullyIdleForHome(ctx, home, subagentParentSID); !known || !active {
		t.Fatalf("expected conversation with has_running_subagents=1 to stay active, got active=%v known=%v", active, known)
	}

	items, err := listSessionsForHome(ctx, home, "local-antigravity", "", true)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]string{}
	for _, it := range items {
		byID[str(it, "id")] = str(it, "status")
	}
	if byID[runningSID] != "running" || byID[subagentParentSID] != "running" {
		t.Fatalf("expected both running cascade and subagent parent to list as running, got %#v", byID)
	}
}

func TestInspectConversationActivityHandlesDaemonAndFreshVsStaleCurrentTurnTasks(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()

	// 1. Explicit IsDaemon=true in current turn -> immediately idle.
	const daemonSID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	setupRealSchemaAntigravityDB(t, home, daemonSID, "CASCADE_RUN_STATUS_IDLE", 1, 50, encodeRawSummaryFields(1, false))
	writeConversationStepRow(
		t,
		home,
		daemonSID,
		55,
		2,
		[]byte(`{"CommandLine":"npm run dev","IsDaemon":true}`),
		encodeTaskDetailsProto(daemonSID+"/task-55", "", time.Now()),
	)
	if active, known := isConversationNotFullyIdleForHome(ctx, home, daemonSID); !known || active {
		t.Fatalf("expected IsDaemon=true background task to not keep turn running, got active=%v known=%v", active, known)
	}

	// 2. Fresh non-daemon build in current turn -> stays active.
	const freshSID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	setupRealSchemaAntigravityDB(t, home, freshSID, "CASCADE_RUN_STATUS_IDLE", 1, 50, encodeRawSummaryFields(1, false))
	writeConversationStepRow(
		t,
		home,
		freshSID,
		55,
		2,
		[]byte(`{"CommandLine":"npm run build","IsDaemon":false}`),
		encodeTaskDetailsProto(freshSID+"/task-55", "", time.Now().Add(-20*time.Second)),
	)
	if active, known := isConversationNotFullyIdleForHome(ctx, home, freshSID); !known || !active {
		t.Fatalf("expected fresh non-daemon background build in current turn to stay active, got active=%v known=%v", active, known)
	}

	// 3. Silent detached non-daemon command older than staleIdleBgTaskCutoff -> settles to idle.
	const staleSID = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	setupRealSchemaAntigravityDB(t, home, staleSID, "CASCADE_RUN_STATUS_IDLE", 1, 50, encodeRawSummaryFields(1, false))
	writeConversationStepRow(
		t,
		home,
		staleSID,
		55,
		2,
		[]byte(`{"CommandLine":"cmd.exe /c start cloudmusic.exe"}`),
		encodeTaskDetailsProto(staleSID+"/task-55", "", time.Now().Add(-10*time.Minute)),
	)
	if active, known := isConversationNotFullyIdleForHome(ctx, home, staleSID); !known || active {
		t.Fatalf("expected stale silent background task (>3m idle) to settle to idle, got active=%v known=%v", active, known)
	}
}

func TestHasBackgroundToolOutputIgnoresDaemonsAndReadOnlySwarm(t *testing.T) {
	s := &session{
		toolItems: map[string]*acpToolState{
			"t1": {
				name:      "run_command",
				acpStatus: "completed",
				rawInput:  map[string]any{"CommandLine": "npm run dev", "IsDaemon": true},
				rawOutput: "Tool is running as a background task with task id: x/task-1",
			},
			"t2": {
				name:      "schedule",
				acpStatus: "completed",
				rawInput:  map[string]any{"CronExpression": "0 1 * * *", "IsDaemon": true},
			},
			"t3": {
				name:      "swarm",
				acpStatus: "completed",
				rawInput:  map[string]any{"action": "status"},
			},
		},
	}
	if s.hasBackgroundToolOutputLocked() {
		t.Fatal("expected daemon commands/crons and read-only swarm status to not trigger reactive waiting")
	}

	s.toolItems["t4"] = &acpToolState{
		name:      "run_command",
		acpStatus: "completed",
		rawInput:  map[string]any{"CommandLine": "npm run build"},
		rawOutput: "Tool is running as a background task with task id: x/task-4",
	}
	if !s.hasBackgroundToolOutputLocked() {
		t.Fatal("expected non-daemon background run_command to trigger reactive waiting")
	}
}

func serveStuckPromptMockACP(r io.Reader, w io.Writer, homeDir string) {
	var writeMu sync.Mutex
	sendJSON := func(v map[string]any) {
		raw, _ := json.Marshal(v)
		raw = append(raw, '\n')
		writeMu.Lock()
		_, _ = w.Write(raw)
		writeMu.Unlock()
	}

	const sid = "e5120b48-244f-44bc-9e31-feba735d0922"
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
		switch method {
		case "initialize":
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": map[string]any{},
				},
			})
		case "session/new":
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{"sessionId": sid},
			})
		case "session/prompt":
			// Stream complete assistant answer, then flip DB to CASCADE_RUN_STATUS_IDLE with
			// stale background_task_count=1 from step 104 < last_user_input_step_index=224,
			// and deliberately NEVER reply to session/prompt (exact agy acp hang bug!).
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": sid,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "已经整理好并落在当前生活工作空间里了。"},
					},
				},
			})
			if homeDir != "" {
				cliDir := filepath.Join(homeDir, ".gemini", "antigravity-cli")
				_ = os.MkdirAll(filepath.Join(cliDir, "conversations"), 0o755)
				if db, err := sql.Open("sqlite", filepath.Join(cliDir, "conversation_summaries.db")); err == nil {
					_, _ = db.Exec(`UPDATE conversation_summaries SET status='CASCADE_RUN_STATUS_IDLE', not_fully_idle=1, last_user_input_step_index=224 WHERE conversation_id=?`, sid)
					_ = db.Close()
				}
			}
			// Intentionally do NOT write JSON-RPC response for rawID!
		}
	}
}

func TestStuckPromptMockHelper(t *testing.T) {
	if os.Getenv("ASTRORDER_AGY_STUCK_PROMPT_HELPER") != "1" {
		return
	}
	serveStuckPromptMockACP(os.Stdin, os.Stdout, os.Getenv("ASTRORDER_AGY_TEST_HOME"))
	os.Exit(0)
}

func TestRunPromptWatchdogSettlesStuckPromptWithStaleEarlierBgTask(t *testing.T) {
	prevInterval := stuckPromptCheckInterval
	prevGrace := stuckPromptSilenceGrace
	prevPolls := stuckPromptIdlePolls
	stuckPromptCheckInterval = 40 * time.Millisecond
	stuckPromptSilenceGrace = 80 * time.Millisecond
	stuckPromptIdlePolls = 2
	defer func() {
		stuckPromptCheckInterval = prevInterval
		stuckPromptSilenceGrace = prevGrace
		stuckPromptIdlePolls = prevPolls
	}()

	exe, _ := os.Executable()
	home := t.TempDir()
	ws := t.TempDir()
	const sid = "e5120b48-244f-44bc-9e31-feba735d0922"

	setupRealSchemaAntigravityDB(t, home, sid, "CASCADE_RUN_STATUS_RUNNING", 1, 224, encodeRawSummaryFields(1, false))
	writeConversationStepRow(
		t,
		home,
		sid,
		104,
		2,
		[]byte(`{"BypassSandbox":true,"CommandLine":"cmd.exe /c start cloudmusic.exe"}`),
		encodeTaskDetailsProto(sid+"/task-104", "", time.Now()),
	)

	var mu sync.Mutex
	var events []map[string]any
	a := New(Config{
		Executable:  exe,
		Arguments:   []string{"-test.run=TestStuckPromptMockHelper", "--"},
		Environment: []string{"ASTRORDER_AGY_STUCK_PROMPT_HELPER=1", "ASTRORDER_AGY_TEST_HOME=" + home},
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

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"text": "整理生活常用软件", "command_id": "cmd-stuck"},
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for a.Snapshot()[created.SessionID].Status == "running" && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if got := a.Snapshot()[created.SessionID].Status; got != "idle" {
		t.Fatalf("expected watchdog to settle stuck prompt to idle, got %s", got)
	}

	mu.Lock()
	defer mu.Unlock()
	sawCompleted := false
	for _, ev := range events {
		p, _ := ev["payload"].(map[string]any)
		if str(p, "type") == "command.upsert" {
			data, _ := p["data"].(map[string]any)
			if str(data, "id") == "cmd-stuck" && str(data, "state") == "completed" {
				sawCompleted = true
			}
		}
	}
	if !sawCompleted {
		t.Fatalf("expected cmd-stuck command.upsert state=completed after watchdog settle, events=%#v", events)
	}
}

func TestStaleRunningSummaryAfterWorkerExitIsResumable(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()

	// 1. Stale CASCADE_RUN_STATUS_RUNNING after small-kernel restart:
	// all steps in <id>.db are terminal (3=DONE, 6=CANCELED) and no -wal/-shm exists.
	const staleSID = "091c95ec-e5be-4cec-aa4a-7277b6d6d292"
	setupRealSchemaAntigravityDB(t, home, staleSID, "CASCADE_RUN_STATUS_RUNNING", 1, 11, encodeRawSummaryFields(0, false))
	writeConversationStepRow(t, home, staleSID, 33, 3, []byte(`{}`), nil)
	writeConversationStepRow(t, home, staleSID, 34, 6, []byte(`{}`), nil)

	if err := validateResumeStateForHome(ctx, home, staleSID, false); err != nil {
		t.Fatalf("expected stale CASCADE_RUN_STATUS_RUNNING with all terminal steps & no WAL to be resumable, got %v", err)
	}
	if active, known := isConversationNotFullyIdleForHome(ctx, home, staleSID); !known || active {
		t.Fatalf("expected stale running conversation to report inactive, got active=%v known=%v", active, known)
	}
	items, err := listSessionsForHome(ctx, home, "local-antigravity", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || str(items[0], "status") != "idle" {
		t.Fatalf("expected stale running conversation to list as idle, got %#v", items)
	}

	// 1b. Read-only SQLite readers can leave behind a 0-byte -wal and 32KB -shm;
	// stale cancelled conversation must still remain resumable.
	walPath := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", staleSID+".db-wal")
	shmPath := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", staleSID+".db-shm")
	if err := os.WriteFile(walPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shmPath, make([]byte, 32768), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateResumeStateForHome(ctx, home, staleSID, false); err != nil {
		t.Fatalf("expected stale cancelled conversation with 0-byte -wal and -shm to remain resumable, got %v", err)
	}

	// 2. If a non-empty -wal sidecar exists (live agy writer has active frames), stay busy/protected.
	if err := os.WriteFile(walPath, []byte("wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateResumeStateForHome(ctx, home, staleSID, false); err == nil {
		t.Fatal("expected conversation with non-empty -wal file to remain protected from external resume")
	}
	_ = os.Remove(walPath)
	_ = os.Remove(shmPath)

	// 3. If any step is still non-terminal (status=2 RUNNING), stay busy/protected.
	writeConversationStepRow(t, home, staleSID, 35, 2, []byte(`{}`), nil)
	if err := validateResumeStateForHome(ctx, home, staleSID, false); err == nil {
		t.Fatal("expected conversation with active status=2 step to remain protected from resume")
	}
}
