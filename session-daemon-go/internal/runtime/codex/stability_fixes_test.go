package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
	sshtrans "astrorder.dev/session-daemon/internal/transport/ssh"
)

// unconfirmedSSHSession mimics an SSH transport whose Wait() exits without
// confirmed remote exit (e.g. network drop / keepalive timeout / exit 255).
type unconfirmedSSHSession struct {
	*fakeSSHSession
	exitStatus sshtrans.ExitStatus
	exitErr    error
}

func newUnconfirmedSSHSession(status sshtrans.ExitStatus, exitErr error) *unconfirmedSSHSession {
	return &unconfirmedSSHSession{
		fakeSSHSession: newFakeSSHSession(),
		exitStatus:     status,
		exitErr:        exitErr,
	}
}

func (u *unconfirmedSSHSession) Wait() (sshtrans.ExitStatus, error) {
	<-u.done
	return u.exitStatus, u.exitErr
}

// ============================================================================
// D1-01 Codex 侧: tool outputDelta / progress carries tool + command_id + turn_id
// ============================================================================

func TestCodexToolOutputDeltaCarriesToolAndCommandID(t *testing.T) {
	type emittedItem struct {
		sid     string
		event   string
		payload map[string]any
		status  string
	}
	emitted := make(chan emittedItem, 32)
	fake := newFakeSSHSession()
	defer fake.Close()

	go func() {
		dec := json.NewDecoder(fake.stdinR)
		enc := json.NewEncoder(fake.stdoutW)
		for {
			var req map[string]any
			if dec.Decode(&req) != nil {
				return
			}
			method, _ := req["method"].(string)
			if method == "initialized" {
				continue
			}
			result := map[string]any{}
			switch method {
			case "thread/start":
				result["thread"] = map[string]any{"id": "tool-thread-1"}
			case "turn/start":
				result["turn"] = map[string]any{"id": "turn-tools-1"}
			}
			if enc.Encode(map[string]any{"id": req["id"], "result": result}) != nil {
				return
			}
		}
	}()

	a := NewSSHAdapter(
		Config{Executable: "/usr/bin/codex", Workspace: "/work", Allowed: []string{"/work"}, AgentID: "codex-a1"},
		func(sid, event string, payload map[string]any, status string) error {
			emitted <- emittedItem{sid: sid, event: event, payload: payload, status: status}
			return nil
		},
		func(context.Context, sshtrans.CommandSpec) (SSHSession, error) { return fake, nil },
	)
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work"}})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"prompt": "run tests", "command_id": "cmd-turn-1"},
	}); err != nil {
		t.Fatalf("send failed: %v", err)
	}

	s, err := a.session(created.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	rt := s.runtime

	// 1. item/started for commandExecution, fileChange, mcpToolCall, collabAgentToolCall
	rt.handleNotification("item/started", map[string]any{
		"method": "item/started",
		"params": map[string]any{
			"threadId": created.SessionID,
			"turnId":   "turn-tools-1",
			"item": map[string]any{
				"id":      "exec-1",
				"type":    "commandExecution",
				"command": "go test ./...",
				"cwd":     "/work",
				"status":  "in_progress",
			},
		},
	})
	rt.handleNotification("item/started", map[string]any{
		"method": "item/started",
		"params": map[string]any{
			"threadId": created.SessionID,
			"turnId":   "turn-tools-1",
			"item": map[string]any{
				"id":      "fc-1",
				"type":    "fileChange",
				"status":  "inProgress",
				"changes": []any{map[string]any{"path": "a.go"}},
			},
		},
	})
	rt.handleNotification("item/started", map[string]any{
		"method": "item/started",
		"params": map[string]any{
			"threadId": created.SessionID,
			"turnId":   "turn-tools-1",
			"item": map[string]any{
				"id":        "mcp-1",
				"type":      "mcpToolCall",
				"server":    "docs",
				"tool":      "search",
				"arguments": map[string]any{"q": "codex"},
				"status":    "inProgress",
			},
		},
	})

	// 2. Incremental delta/progress WITHOUT turnId in params
	rt.handleNotification("item/commandExecution/outputDelta", map[string]any{
		"method": "item/commandExecution/outputDelta",
		"params": map[string]any{"threadId": created.SessionID, "itemId": "exec-1", "delta": "PASS\n"},
	})
	rt.handleNotification("item/fileChange/outputDelta", map[string]any{
		"method": "item/fileChange/outputDelta",
		"params": map[string]any{"threadId": created.SessionID, "itemId": "fc-1", "delta": "@@ -1 +1 @@\n"},
	})
	rt.handleNotification("item/mcpToolCall/progress", map[string]any{
		"method": "item/mcpToolCall/progress",
		"params": map[string]any{"threadId": created.SessionID, "itemId": "mcp-1", "delta": "50%"},
	})
	// 3. Orphan delta where item/started was missed -> still falls back to method tool + active turn command_id
	rt.handleNotification("item/commandExecution/outputDelta", map[string]any{
		"method": "item/commandExecution/outputDelta",
		"params": map[string]any{"threadId": created.SessionID, "itemId": "exec-orphan", "delta": "orphan out\n"},
	})

	collected := map[string]map[string]any{}
	wantCount := 7
	for len(collected) < wantCount {
		select {
		case ev := <-emitted:
			if ev.event != "codex.notification" {
				continue
			}
			frame, _ := ev.payload["frame"].(map[string]any)
			method, _ := frame["method"].(string)
			params, _ := frame["params"].(map[string]any)
			key := method
			if item, ok := params["item"].(map[string]any); ok {
				key += ":" + item["id"].(string)
			} else if id, ok := params["itemId"].(string); ok {
				key += ":" + id
			}
			collected[key] = ev.payload
		case <-ctx.Done():
			t.Fatalf("timed out waiting for notifications, got %d/%d: %+v", len(collected), wantCount, collected)
		}
	}

	// Verify commandExecution outputDelta
	execDelta := collected["item/commandExecution/outputDelta:exec-1"]
	if execDelta["command_id"] != "cmd-turn-1" || execDelta["turn_id"] != "turn-tools-1" {
		t.Fatalf("exec outputDelta missing command_id/turn_id: %+v", execDelta)
	}
	execTool, _ := execDelta["tool"].(map[string]any)
	execArgs, _ := execTool["arguments"].(map[string]any)
	if execTool["name"] != "commandExecution" || execTool["status"] != "running" || execArgs["command"] != "go test ./..." {
		t.Fatalf("exec outputDelta wrong tool metadata: %+v", execTool)
	}
	// Mutating emitted tool map must not race or mutate internal runtime state.
	execTool["status"] = "mutated"

	// Verify fileChange outputDelta
	fcDelta := collected["item/fileChange/outputDelta:fc-1"]
	fcTool, _ := fcDelta["tool"].(map[string]any)
	if fcDelta["command_id"] != "cmd-turn-1" || fcTool["name"] != "fileChange" || fcTool["status"] != "running" {
		t.Fatalf("fileChange outputDelta wrong metadata: %+v", fcDelta)
	}

	// Verify mcpToolCall progress
	mcpDelta := collected["item/mcpToolCall/progress:mcp-1"]
	mcpTool, _ := mcpDelta["tool"].(map[string]any)
	if mcpDelta["command_id"] != "cmd-turn-1" || mcpTool["name"] != "mcp:docs/search" || mcpTool["status"] != "running" {
		t.Fatalf("mcpToolCall progress wrong metadata: %+v", mcpDelta)
	}

	// Verify orphan outputDelta still gets fallback tool + command_id
	orphanDelta := collected["item/commandExecution/outputDelta:exec-orphan"]
	orphanTool, _ := orphanDelta["tool"].(map[string]any)
	if orphanDelta["command_id"] != "cmd-turn-1" || orphanTool["name"] != "commandExecution" || orphanTool["status"] != "running" {
		t.Fatalf("orphan outputDelta wrong metadata: %+v", orphanDelta)
	}

	// Complete turn and verify itemTools cleaned up.
	rt.handleNotification("turn/completed", map[string]any{
		"method": "turn/completed",
		"params": map[string]any{"threadId": created.SessionID, "turn": map[string]any{"id": "turn-tools-1", "status": "completed"}},
	})
	rt.mu.Lock()
	remaining := len(rt.itemTools)
	rt.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected itemTools cleaned after turn/completed, got %d", remaining)
	}
}

// ============================================================================
// D1-02: SSH Codex unconfirmed disconnect recovery, close, delete, Shutdown
// ============================================================================

func serveFakeCodexSSH(sess *fakeSSHSession, handler func(method string, params map[string]any) (map[string]any, map[string]any)) {
	go func() {
		dec := json.NewDecoder(sess.stdinR)
		enc := json.NewEncoder(sess.stdoutW)
		for {
			var req map[string]any
			if dec.Decode(&req) != nil {
				return
			}
			method, _ := req["method"].(string)
			if method == "initialized" {
				continue
			}
			params, _ := req["params"].(map[string]any)
			res, rpcErr := handler(method, params)
			frame := map[string]any{"id": req["id"]}
			if rpcErr != nil {
				frame["error"] = rpcErr
			} else {
				if res == nil {
					res = map[string]any{}
				}
				frame["result"] = res
			}
			if enc.Encode(frame) != nil {
				return
			}
		}
	}()
}

func TestSSHCodexUnconfirmedDisconnectRecoversWhenRemoteIdle(t *testing.T) {
	var (
		mu          sync.Mutex
		starts      int
		readCount   atomic.Int32
		resumeCount atomic.Int32
		firstSess   *unconfirmedSSHSession
	)
	starter := func(ctx context.Context, spec sshtrans.CommandSpec) (SSHSession, error) {
		mu.Lock()
		starts++
		idx := starts
		mu.Unlock()
		if idx == 1 {
			sess := newUnconfirmedSSHSession(sshtrans.ExitStatus{ConfirmedRemoteExit: false, ExitCode: 255}, io.EOF)
			mu.Lock()
			firstSess = sess
			mu.Unlock()
			serveFakeCodexSSH(sess.fakeSSHSession, func(method string, params map[string]any) (map[string]any, map[string]any) {
				if method == "thread/start" {
					return map[string]any{"thread": map[string]any{"id": "ssh-thread-1"}}, nil
				}
				return map[string]any{}, nil
			})
			return sess, nil
		}
		sess := newFakeSSHSession()
		serveFakeCodexSSH(sess, func(method string, params map[string]any) (map[string]any, map[string]any) {
			switch method {
			case "thread/read":
				readCount.Add(1)
				return map[string]any{"thread": map[string]any{
					"id":     "ssh-thread-1",
					"status": map[string]any{"type": "idle"},
					"turns":  []any{map[string]any{"id": "t1", "status": "completed", "items": []any{}}},
				}}, nil
			case "thread/resume":
				resumeCount.Add(1)
				return map[string]any{"thread": map[string]any{"id": params["threadId"]}}, nil
			case "turn/start":
				return map[string]any{"turn": map[string]any{"id": "turn-after-recover"}}, nil
			}
			return map[string]any{}, nil
		})
		return sess, nil
	}

	a := NewSSHAdapter(Config{Executable: "/usr/bin/codex", Workspace: "/work", Allowed: []string{"/work"}, AgentID: "ssh-codex-1"}, nil, starter)
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work"}})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	origSess, err := a.session(created.SessionID)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate unconfirmed SSH network drop (exit 255, ConfirmedRemoteExit=false).
	mu.Lock()
	_ = firstSess.Close()
	mu.Unlock()
	select {
	case <-origSess.runtime.processDone:
	case <-ctx.Done():
		t.Fatal("processDone did not close")
	}
	select {
	case <-origSess.runtime.eventDone:
	case <-ctx.Done():
		t.Fatal("eventDone did not close")
	}

	// Strict recoverable() must stay false for unconfirmed exit, while retiredUnconfirmedRemote() is true.
	if origSess.runtime.recoverable() {
		t.Fatal("recoverable() should remain false before remote confirmation")
	}
	if !origSess.runtime.retiredUnconfirmedRemote() {
		t.Fatal("expected retiredUnconfirmedRemote() == true")
	}
	if got := a.Snapshot()[created.SessionID].Status; got != "error" {
		t.Fatalf("expected error status after disconnect, got %q", got)
	}

	// session.model.read must return ErrSessionNotOwned so App triggers exact reattach.
	if _, err := a.Command(ctx, core.Request{SessionID: created.SessionID, Action: "session.model.read"}); !errors.Is(err, core.ErrSessionNotOwned) {
		t.Fatalf("expected ErrSessionNotOwned on model read, got %v", err)
	}

	// Spawn must probe remote thread, confirm idle, retire dead runtime, and resume cleanly.
	resumed, err := a.Spawn(ctx, core.Request{SessionID: created.SessionID, Fields: map[string]any{"cwd": "/work"}})
	if err != nil {
		t.Fatalf("expected SSH unconfirmed disconnect to recover via probe, got: %v", err)
	}
	if resumed.SessionID != created.SessionID || resumed.Status != "idle" {
		t.Fatalf("unexpected resumed result: %+v", resumed)
	}
	if readCount.Load() != 1 || resumeCount.Load() != 1 {
		t.Fatalf("expected 1 probe thread/read and 1 thread/resume, got read=%d resume=%d", readCount.Load(), resumeCount.Load())
	}

	// Sending a new prompt must succeed on the recovered session.
	sent, err := a.Command(ctx, core.Request{SessionID: created.SessionID, Action: "session.send", Fields: map[string]any{"prompt": "hello again"}})
	if err != nil || sent.Payload["turn_id"] != "turn-after-recover" {
		t.Fatalf("send after recovery failed: %+v %v", sent, err)
	}
}

func TestSSHCodexUnconfirmedDisconnectBlocksWhileRemoteActiveUnlessForced(t *testing.T) {
	var (
		mu        sync.Mutex
		starts    int
		firstSess *unconfirmedSSHSession
	)
	starter := func(ctx context.Context, spec sshtrans.CommandSpec) (SSHSession, error) {
		mu.Lock()
		starts++
		idx := starts
		mu.Unlock()
		if idx == 1 {
			sess := newUnconfirmedSSHSession(sshtrans.ExitStatus{ConfirmedRemoteExit: false, ExitCode: 255}, io.EOF)
			mu.Lock()
			firstSess = sess
			mu.Unlock()
			serveFakeCodexSSH(sess.fakeSSHSession, func(method string, params map[string]any) (map[string]any, map[string]any) {
				if method == "thread/start" {
					return map[string]any{"thread": map[string]any{"id": "ssh-active-1"}}, nil
				}
				return map[string]any{}, nil
			})
			return sess, nil
		}
		sess := newFakeSSHSession()
		serveFakeCodexSSH(sess, func(method string, params map[string]any) (map[string]any, map[string]any) {
			switch method {
			case "thread/read":
				return map[string]any{"thread": map[string]any{
					"id":     "ssh-active-1",
					"status": map[string]any{"type": "active"},
					"turns":  []any{map[string]any{"id": "t-running", "status": "inProgress", "items": []any{}}},
				}}, nil
			case "thread/resume":
				return map[string]any{"thread": map[string]any{"id": params["threadId"]}}, nil
			}
			return map[string]any{}, nil
		})
		return sess, nil
	}

	a := NewSSHAdapter(Config{Executable: "/usr/bin/codex", Workspace: "/work", Allowed: []string{"/work"}, AgentID: "ssh-codex-active"}, nil, starter)
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work"}})
	if err != nil {
		t.Fatal(err)
	}
	origSess, _ := a.session(created.SessionID)
	mu.Lock()
	_ = firstSess.Close()
	mu.Unlock()
	<-origSess.runtime.processDone
	<-origSess.runtime.eventDone

	// Normal Spawn / close / delete / Shutdown must refuse while remote turn is active.
	if _, err := a.Spawn(ctx, core.Request{SessionID: created.SessionID, Fields: map[string]any{"cwd": "/work"}}); err == nil || !strings.Contains(err.Error(), "still active") {
		t.Fatalf("expected active remote thread to block normal Spawn, got: %v", err)
	}
	if _, err := a.Command(ctx, core.Request{SessionID: created.SessionID, Action: "session.close"}); !errors.Is(err, core.ErrRuntimeBusy) {
		t.Fatalf("expected ErrRuntimeBusy on close with active remote thread, got: %v", err)
	}
	if _, err := a.Command(ctx, core.Request{SessionID: created.SessionID, Action: "session.delete"}); err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("expected active rejection on delete with active remote thread, got: %v", err)
	}
	if _, err := a.Shutdown(ctx); err == nil || !strings.Contains(err.Error(), "not idle") {
		t.Fatalf("expected Shutdown refusal while remote thread active, got: %v", err)
	}

	// Explicit force_reattach must break the deadlock and reattach cleanly.
	resumed, err := a.Spawn(ctx, core.Request{
		SessionID: created.SessionID,
		Fields:    map[string]any{"cwd": "/work", "force_reattach": true},
	})
	if err != nil || resumed.Status != "idle" {
		t.Fatalf("force_reattach failed: %+v %v", resumed, err)
	}
}

func TestSSHCodexUnconfirmedDisconnectCloseDeleteAndShutdownCleanup(t *testing.T) {
	setupDeadSSH := func(t *testing.T, probeMode string) (*Adapter, string, *atomic.Int32) {
		t.Helper()
		var (
			mu          sync.Mutex
			starts      int
			firstSess   *unconfirmedSSHSession
			deleteCalls atomic.Int32
		)
		starter := func(ctx context.Context, spec sshtrans.CommandSpec) (SSHSession, error) {
			mu.Lock()
			starts++
			idx := starts
			mu.Unlock()
			if idx == 1 {
				sess := newUnconfirmedSSHSession(sshtrans.ExitStatus{ConfirmedRemoteExit: false, ExitCode: 255}, io.EOF)
				mu.Lock()
				firstSess = sess
				mu.Unlock()
				serveFakeCodexSSH(sess.fakeSSHSession, func(method string, params map[string]any) (map[string]any, map[string]any) {
					if method == "thread/start" {
						return map[string]any{"thread": map[string]any{"id": "ssh-dead-" + probeMode}}, nil
					}
					return map[string]any{}, nil
				})
				return sess, nil
			}
			if probeMode == "unreachable" {
				return nil, errors.New("ssh: connection refused")
			}
			sess := newFakeSSHSession()
			serveFakeCodexSSH(sess, func(method string, params map[string]any) (map[string]any, map[string]any) {
				switch method {
				case "thread/read":
					return map[string]any{"thread": map[string]any{
						"id":     "ssh-dead-" + probeMode,
						"status": map[string]any{"type": "idle"},
						"turns":  []any{},
					}}, nil
				case "thread/delete":
					deleteCalls.Add(1)
					return map[string]any{}, nil
				}
				return map[string]any{}, nil
			})
			return sess, nil
		}
		a := NewSSHAdapter(Config{Executable: "/usr/bin/codex", Workspace: "/work", Allowed: []string{"/work"}, AgentID: "ssh-cleanup"}, nil, starter)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		created, err := a.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work"}})
		if err != nil {
			t.Fatal(err)
		}
		orig, _ := a.session(created.SessionID)
		mu.Lock()
		_ = firstSess.Close()
		mu.Unlock()
		<-orig.runtime.processDone
		<-orig.runtime.eventDone
		return a, created.SessionID, &deleteCalls
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Run("close_when_remote_idle", func(t *testing.T) {
		a, sid, _ := setupDeadSSH(t, "idle-close")
		defer a.Close()
		res, err := a.Command(ctx, core.Request{SessionID: sid, Action: "session.close"})
		if err != nil || res.Payload["closed"] != true {
			t.Fatalf("close dead idle ssh failed: %+v %v", res, err)
		}
		if len(a.Snapshot()) != 0 {
			t.Fatalf("expected dead session removed, got %+v", a.Snapshot())
		}
	})

	t.Run("close_when_ssh_unreachable", func(t *testing.T) {
		a, sid, _ := setupDeadSSH(t, "unreachable")
		defer a.Close()
		res, err := a.Command(ctx, core.Request{SessionID: sid, Action: "session.close"})
		if err != nil || res.Payload["closed"] != true || res.Payload["unconfirmed_remote_exit"] != true {
			t.Fatalf("close unreachable ssh failed: %+v %v", res, err)
		}
		if len(a.Snapshot()) != 0 {
			t.Fatalf("expected unreachable dead session removed, got %+v", a.Snapshot())
		}
	})

	t.Run("delete_when_remote_idle_runs_remote_delete", func(t *testing.T) {
		a, sid, deleteCalls := setupDeadSSH(t, "idle-del")
		defer a.Close()
		res, err := a.Command(ctx, core.Request{SessionID: sid, Action: "session.delete"})
		if err != nil || res.Payload["deleted"] != sid {
			t.Fatalf("delete dead idle ssh failed: %+v %v", res, err)
		}
		if deleteCalls.Load() != 1 {
			t.Fatalf("expected remote thread/delete to be called once, got %d", deleteCalls.Load())
		}
		if len(a.Snapshot()) != 0 {
			t.Fatalf("expected deleted session removed, got %+v", a.Snapshot())
		}
	})

	t.Run("delete_when_ssh_unreachable_cleans_local_binding", func(t *testing.T) {
		a, sid, _ := setupDeadSSH(t, "unreachable")
		defer a.Close()
		res, err := a.Command(ctx, core.Request{SessionID: sid, Action: "session.delete"})
		if err != nil || res.Payload["deleted"] != sid || res.Payload["local_cleanup_only"] != true {
			t.Fatalf("delete unreachable ssh failed: %+v %v", res, err)
		}
		if len(a.Snapshot()) != 0 {
			t.Fatalf("expected unreachable dead session removed, got %+v", a.Snapshot())
		}
	})

	t.Run("shutdown_releases_dead_unconfirmed_ssh_session", func(t *testing.T) {
		a, sid, _ := setupDeadSSH(t, "unreachable")
		defer a.Close()
		released, err := a.Shutdown(ctx)
		if err != nil || len(released) != 1 || released[0] != sid {
			t.Fatalf("Shutdown failed to release dead SSH session: released=%v err=%v", released, err)
		}
		if len(a.Snapshot()) != 0 {
			t.Fatalf("expected Shutdown to clear snapshot, got %+v", a.Snapshot())
		}
	})
}

// ============================================================================
// D1-03 Codex 侧: serverRequest/resolved emits approval_id, decision, status
// ============================================================================

func TestCodexServerRequestResolvedEmitsApprovalIDDecisionAndStatus(t *testing.T) {
	type emittedItem struct {
		event   string
		payload map[string]any
		status  string
	}
	emitted := make(chan emittedItem, 32)
	fake := newFakeSSHSession()
	defer fake.Close()

	go func() {
		dec := json.NewDecoder(fake.stdinR)
		enc := json.NewEncoder(fake.stdoutW)
		for {
			var req map[string]any
			if dec.Decode(&req) != nil {
				return
			}
			method, _ := req["method"].(string)
			if method == "initialized" {
				continue
			}
			if method == "" {
				// Response to a server request (approval) -> emit native serverRequest/resolved without decision!
				_ = enc.Encode(map[string]any{
					"method": "serverRequest/resolved",
					"params": map[string]any{"threadId": "approval-thread-1", "requestId": req["id"]},
				})
				continue
			}
			result := map[string]any{}
			switch method {
			case "thread/start":
				result["thread"] = map[string]any{"id": "approval-thread-1"}
			case "turn/start":
				result["turn"] = map[string]any{"id": "turn-ap-1"}
			}
			if enc.Encode(map[string]any{"id": req["id"], "result": result}) != nil {
				return
			}
		}
	}()

	a := NewSSHAdapter(
		Config{Executable: "/usr/bin/codex", Workspace: "/work", Allowed: []string{"/work"}, AgentID: "codex-ap"},
		func(_ string, event string, payload map[string]any, status string) error {
			emitted <- emittedItem{event: event, payload: payload, status: status}
			return nil
		},
		func(context.Context, sshtrans.CommandSpec) (SSHSession, error) { return fake, nil },
	)
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"prompt": "run rm", "command_id": "turn-cmd-1"},
	}); err != nil {
		t.Fatal(err)
	}

	s, _ := a.session(created.SessionID)
	rt := s.runtime

	// Trigger two concurrent approvals (91 and 92).
	rt.handleNotification("item/commandExecution/requestApproval", map[string]any{
		"id":     json.Number("91"),
		"method": "item/commandExecution/requestApproval",
		"params": map[string]any{"threadId": created.SessionID, "command": "rm -rf /tmp/a"},
	})
	rt.handleNotification("item/commandExecution/requestApproval", map[string]any{
		"id":     json.Number("92"),
		"method": "item/commandExecution/requestApproval",
		"params": map[string]any{"threadId": created.SessionID, "command": "echo hi"},
	})

	// Decline approval 91 with its own command_id.
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.approve",
		Fields: map[string]any{
			"approval_id": "codex:91",
			"decision":    "decline",
			"command_id":  "cmd-decline-91",
		},
	}); err != nil {
		t.Fatalf("decline 91 failed: %v", err)
	}

	waitResolved := func(wantApprovalID string) emittedItem {
		t.Helper()
		for {
			select {
			case ev := <-emitted:
				if ev.event != "codex.notification" {
					continue
				}
				frame, _ := ev.payload["frame"].(map[string]any)
				if frame["method"] == "serverRequest/resolved" && ev.payload["approval_id"] == wantApprovalID {
					return ev
				}
			case <-ctx.Done():
				t.Fatalf("timed out waiting for serverRequest/resolved %s", wantApprovalID)
			}
		}
	}

	ev91 := waitResolved("codex:91")
	if ev91.payload["decision"] != "rejected" {
		t.Fatalf("decline mapped to wrong decision: %+v", ev91.payload)
	}
	if ev91.payload["command_id"] != "cmd-decline-91" {
		t.Fatalf("resolved command_id wrong (must be approval command, not turn command): %+v", ev91.payload)
	}
	if ev91.payload["request_id"] == nil {
		t.Fatalf("resolved missing request_id: %+v", ev91.payload)
	}
	frameParams91 := ev91.payload["frame"].(map[string]any)["params"].(map[string]any)
	if frameParams91["decision"] != "rejected" {
		t.Fatalf("missing backfilled frame.params.decision: %+v", frameParams91)
	}
	// Approval 92 is still pending -> status must remain waiting_approval!
	if ev91.status != "waiting_approval" || ev91.payload["status"] != "waiting_approval" {
		t.Fatalf("expected waiting_approval while 92 still pending, got status=%q payload=%+v", ev91.status, ev91.payload)
	}

	// Accept approval 92 -> now zero pending approvals -> status must return to running!
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.approve",
		Fields: map[string]any{
			"approval_id": "codex:92",
			"decision":    "accept",
			"command_id":  "cmd-accept-92",
		},
	}); err != nil {
		t.Fatalf("accept 92 failed: %v", err)
	}
	ev92 := waitResolved("codex:92")
	if ev92.payload["decision"] != "approved" || ev92.payload["command_id"] != "cmd-accept-92" {
		t.Fatalf("accept 92 payload wrong: %+v", ev92.payload)
	}
	if ev92.status != "running" || ev92.payload["status"] != "running" {
		t.Fatalf("expected running after last approval resolved, got status=%q payload=%+v", ev92.status, ev92.payload)
	}

	// Direct server-side resolution with native "decline" (no prior session.approve):
	// must normalize to "rejected" and MUST NOT attach active turn's command_id.
	rt.handleNotification("serverRequest/resolved", map[string]any{
		"method": "serverRequest/resolved",
		"params": map[string]any{"threadId": created.SessionID, "requestId": json.Number("93"), "decision": "decline"},
	})
	ev93 := waitResolved("codex:93")
	if ev93.payload["decision"] != "rejected" {
		t.Fatalf("native decline was not normalized to rejected: %+v", ev93.payload)
	}
	if _, hasCmd := ev93.payload["command_id"]; hasCmd {
		t.Fatalf("server-side serverRequest/resolved leaked turn command_id: %+v", ev93.payload)
	}
}

// ============================================================================
// D1-08: steer race, implicit steer options, SSH localImage, empty turn_id stop
// ============================================================================

func TestExplicitSteerWaitsForInFlightTurnStartRace(t *testing.T) {
	rt := New(Config{})
	defer rt.Close()
	rt.setSession("thread-steer", "idle")
	frames := make(chan map[string]any, 8)
	rt.stdin = captureWriter{frames}
	a := NewAdapter(Config{}, nil)
	a.sessions["thread-steer"] = &adapterSession{runtime: rt}
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	sendDone := make(chan error, 1)
	go func() {
		_, err := a.Command(ctx, core.Request{
			Action:    "session.send",
			SessionID: "thread-steer",
			Fields:    map[string]any{"prompt": "initial", "command_id": "c-init"},
		})
		sendDone <- err
	}()
	startFrame := <-frames
	if startFrame["method"] != "turn/start" {
		t.Fatalf("expected turn/start, got %+v", startFrame)
	}

	// Fire explicit session.steer while turn/start is still in-flight (activeTurnID == "").
	steerDone := make(chan core.Result, 1)
	steerErr := make(chan error, 1)
	go func() {
		res, err := a.Command(ctx, core.Request{
			Action:    "session.steer",
			SessionID: "thread-steer",
			Fields:    map[string]any{"prompt": "steer while starting", "command_id": "c-steer"},
		})
		steerDone <- res
		steerErr <- err
	}()

	select {
	case err := <-steerErr:
		t.Fatalf("explicit session.steer failed prematurely before turn/start completed: %v", err)
	case <-time.After(30 * time.Millisecond):
	}

	respond := func(frame map[string]any, result map[string]any) {
		id := int(frame["id"].(float64))
		rt.mu.Lock()
		waiter := rt.pending[id]
		delete(rt.pending, id)
		rt.mu.Unlock()
		waiter.response <- result
	}
	respond(startFrame, map[string]any{"turn": map[string]any{"id": "turn-race-1"}})

	select {
	case steerFrame := <-frames:
		params := steerFrame["params"].(map[string]any)
		if steerFrame["method"] != "turn/steer" || params["expectedTurnId"] != "turn-race-1" {
			t.Fatalf("expected turn/steer for turn-race-1, got %+v", steerFrame)
		}
		respond(steerFrame, map[string]any{"turnId": "turn-race-1"})
	case <-ctx.Done():
		t.Fatal("timed out waiting for turn/steer after turn/start resolved")
	}

	if err := <-sendDone; err != nil {
		t.Fatalf("initial send failed: %v", err)
	}
	res := <-steerDone
	if err := <-steerErr; err != nil {
		t.Fatalf("explicit steer failed: %v", err)
	}
	if res.Payload["turn_id"] != "turn-race-1" {
		t.Fatalf("steer result missing turn_id: %+v", res.Payload)
	}

	// Mismatched explicit turn_id must still be rejected.
	if _, err := a.Command(ctx, core.Request{
		Action:    "session.steer",
		SessionID: "thread-steer",
		Fields:    map[string]any{"turn_id": "wrong-turn", "prompt": "bad target"},
	}); err == nil || !strings.Contains(err.Error(), "not the active") {
		t.Fatalf("expected mismatched turn_id steer rejection, got: %v", err)
	}
}

func TestImplicitSteerRejectsConflictingTurnOptionsWithoutLockingSession(t *testing.T) {
	rt := New(Config{})
	defer rt.Close()
	rt.setSession("thread-opts", "idle")
	frames := make(chan map[string]any, 8)
	rt.stdin = captureWriter{frames}
	a := NewAdapter(Config{}, nil)
	a.sessions["thread-opts"] = &adapterSession{runtime: rt, approval: "full_access"}
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	respondNext := func(wantMethod string, resp map[string]any) {
		t.Helper()
		go func() {
			frame := <-frames
			if frame["method"] != wantMethod {
				t.Errorf("got method %v, want %s", frame["method"], wantMethod)
			}
			id := int(frame["id"].(float64))
			rt.mu.Lock()
			waiter := rt.pending[id]
			delete(rt.pending, id)
			rt.mu.Unlock()
			waiter.response <- resp
		}()
	}

	// 1. Start turn with model=gpt-5 and approval=full_access.
	respondNext("turn/start", map[string]any{"turn": map[string]any{"id": "turn-opts-1"}})
	if _, err := a.Command(ctx, core.Request{
		Action:    "session.send",
		SessionID: "thread-opts",
		Fields:    map[string]any{"prompt": "start", "params": map[string]any{"model": "gpt-5"}},
	}); err != nil {
		t.Fatalf("initial turn/start failed: %v", err)
	}

	// 2. Plain follow-up (same unchanged session approval default, no conflicting options) MUST steer cleanly!
	respondNext("turn/steer", map[string]any{"turnId": "turn-opts-1"})
	if _, err := a.Command(ctx, core.Request{
		Action:    "session.send",
		SessionID: "thread-opts",
		Fields:    map[string]any{"prompt": "plain guidance"},
	}); err != nil {
		t.Fatalf("plain follow-up guidance with unchanged approval failed: %v", err)
	}

	// 3. Follow-up with conflicting model/effort/approvalPolicy/sandboxPolicy MUST be rejected without writing to stdin!
	for _, tc := range []struct {
		name   string
		params map[string]any
		expect string
	}{
		{"model_change", map[string]any{"model": "o3"}, "model"},
		{"effort_change", map[string]any{"effort": "high"}, "effort"},
		{"approval_change", map[string]any{"approvalPolicy": "untrusted"}, "approvalPolicy"},
		{"sandbox_change", map[string]any{"sandboxPolicy": map[string]any{"type": "workspaceWrite"}}, "sandboxPolicy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := a.Command(ctx, core.Request{
				Action:    "session.send",
				SessionID: "thread-opts",
				Fields:    map[string]any{"prompt": "change opts", "params": tc.params},
			})
			if err == nil || !strings.Contains(err.Error(), "cannot apply turn options") || !strings.Contains(err.Error(), tc.expect) {
				t.Fatalf("expected option conflict error containing %q, got: %v", tc.expect, err)
			}
			if len(frames) != 0 {
				t.Fatalf("conflicting implicit steer wrote native frame: %+v", <-frames)
			}
		})
	}

	// 4. Changing session approval mid-turn causes follow-up send to report option conflict rather than silently dropping it.
	if _, err := a.Command(ctx, core.Request{
		Action:    "session.approval.set",
		SessionID: "thread-opts",
		Fields:    map[string]any{"mode": "manual"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Command(ctx, core.Request{
		Action:    "session.send",
		SessionID: "thread-opts",
		Fields:    map[string]any{"prompt": "after approval change"},
	}); err == nil || !strings.Contains(err.Error(), "cannot apply turn options") {
		t.Fatalf("expected approval mode drift conflict, got: %v", err)
	}

	// 5. Rejections above must NOT have latched inputUnconfirmed: once turn completes, next send succeeds!
	rt.handleNotification("turn/completed", map[string]any{
		"method": "turn/completed",
		"params": map[string]any{"threadId": "thread-opts", "turn": map[string]any{"id": "turn-opts-1", "status": "completed"}},
	})
	respondNext("turn/start", map[string]any{"turn": map[string]any{"id": "turn-opts-2"}})
	if _, err := a.Command(ctx, core.Request{
		Action:    "session.send",
		SessionID: "thread-opts",
		Fields:    map[string]any{"prompt": "next turn after idle", "params": map[string]any{"model": "o3"}},
	}); err != nil {
		t.Fatalf("confirmed option rejection latched inputUnconfirmed: %v", err)
	}
}

func TestSSHCodexLocalImageValidatesRemotePOSIXPathWithoutLocalStat(t *testing.T) {
	rt := NewWithSSHStarter(Config{
		Workspace: "/remote/workspace",
		Allowed:   []string{"/remote/workspace"},
	}, func(context.Context, sshtrans.CommandSpec) (SSHSession, error) {
		t.Fatal("input validation must not dial SSH")
		return nil, nil
	})
	defer rt.Close()

	// Valid remote POSIX path (does not exist on local machine!) must pass and be cleaned.
	got, err := adapterInput(rt, map[string]any{
		"input": []any{
			map[string]any{"type": "localImage", "path": "/remote/workspace/sub/../imgs/shot.png"},
		},
	})
	if err != nil {
		t.Fatalf("valid remote localImage rejected: %v", err)
	}
	if len(got) != 1 || got[0]["type"] != "localImage" || got[0]["path"] != "/remote/workspace/imgs/shot.png" {
		t.Fatalf("unexpected cleaned remote localImage: %+v", got)
	}

	// Path traversal outside allowlist must be rejected.
	for _, bad := range []string{
		"/remote/workspace/../etc/passwd",
		"/etc/passwd",
		"/",
		"relative/img.png",
		`C:\Users\img.png`,
		"/remote/workspace/bad\x00.png",
		"",
	} {
		if _, err := adapterInput(rt, map[string]any{
			"input": []any{map[string]any{"type": "localImage", "path": bad}},
		}); err == nil {
			t.Fatalf("invalid remote localImage path %q was accepted", bad)
		}
	}
}

func TestInterruptAllowsEmptyTurnIDAndWaitsForInFlightTurnStart(t *testing.T) {
	rt := New(Config{})
	defer rt.Close()
	rt.setSession("thread-stop", "idle")
	frames := make(chan map[string]any, 8)
	rt.stdin = captureWriter{frames}
	a := NewAdapter(Config{}, nil)
	a.sessions["thread-stop"] = &adapterSession{runtime: rt}
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// 1. Idle session with empty turn_id must still fail.
	if _, err := a.Command(ctx, core.Request{
		Action:    "session.interrupt",
		SessionID: "thread-stop",
		Fields:    map[string]any{},
	}); err == nil {
		t.Fatal("idle session accepted empty turn_id interrupt")
	}

	// 2. Start a turn in-flight (turn/start pending) and concurrently interrupt with empty turn_id.
	sendDone := make(chan error, 1)
	go func() {
		_, err := a.Command(ctx, core.Request{
			Action:    "session.send",
			SessionID: "thread-stop",
			Fields:    map[string]any{"prompt": "long work"},
		})
		sendDone <- err
	}()
	startFrame := <-frames

	stopResCh := make(chan core.Result, 1)
	stopErrCh := make(chan error, 1)
	go func() {
		res, err := a.Command(ctx, core.Request{
			Action:    "session.interrupt",
			SessionID: "thread-stop",
			Fields:    map[string]any{}, // empty turn_id before projection!
		})
		stopResCh <- res
		stopErrCh <- err
	}()

	select {
	case err := <-stopErrCh:
		t.Fatalf("interrupt with empty turn_id failed prematurely during in-flight turn/start: %v", err)
	case <-time.After(30 * time.Millisecond):
	}

	// Deliver turn/started notification even BEFORE turn/start RPC replies!
	rt.handleNotification("turn/started", map[string]any{
		"method": "turn/started",
		"params": map[string]any{"threadId": "thread-stop", "turn": map[string]any{"id": "turn-early-1"}},
	})

	select {
	case intFrame := <-frames:
		params := intFrame["params"].(map[string]any)
		if intFrame["method"] != "turn/interrupt" || params["turnId"] != "turn-early-1" {
			t.Fatalf("expected turn/interrupt for turn-early-1, got %+v", intFrame)
		}
		id := int(intFrame["id"].(float64))
		rt.mu.Lock()
		waiter := rt.pending[id]
		delete(rt.pending, id)
		rt.mu.Unlock()
		waiter.response <- map[string]any{"status": "interrupted"}
	case <-ctx.Done():
		t.Fatal("timed out waiting for turn/interrupt after turn/started")
	}

	res := <-stopResCh
	if err := <-stopErrCh; err != nil {
		t.Fatalf("empty turn_id interrupt failed: %v", err)
	}
	if res.Payload["turn_id"] != "turn-early-1" {
		t.Fatalf("interrupt payload missing resolved turn_id: %+v", res.Payload)
	}

	// Mismatched explicit turn_id must still be rejected.
	if _, err := a.Command(ctx, core.Request{
		Action:    "session.interrupt",
		SessionID: "thread-stop",
		Fields:    map[string]any{"turn_id": "stale-turn"},
	}); err == nil {
		t.Fatal("mismatched explicit turn_id interrupt was accepted")
	}

	// Unblock initial turn/start cleanly.
	startID := int(startFrame["id"].(float64))
	rt.mu.Lock()
	startWaiter := rt.pending[startID]
	delete(rt.pending, startID)
	rt.mu.Unlock()
	startWaiter.response <- map[string]any{"turn": map[string]any{"id": "turn-early-1"}}
	if err := <-sendDone; err != nil {
		t.Fatalf("initial send returned error: %v", err)
	}

	// Direct Runtime.Command interrupt with empty TurnID resolves activeTurnID.
	go func() {
		intFrame := <-frames
		params := intFrame["params"].(map[string]any)
		if intFrame["method"] != "turn/interrupt" || params["turnId"] != "turn-early-1" {
			t.Errorf("runtime empty TurnID interrupt wrong frame: %+v", intFrame)
		}
		id := int(intFrame["id"].(float64))
		rt.mu.Lock()
		waiter := rt.pending[id]
		delete(rt.pending, id)
		rt.mu.Unlock()
		waiter.response <- map[string]any{"status": "interrupted"}
	}()
	directRes, err := rt.Command(ctx, Command{Action: "session.interrupt", SessionID: "thread-stop"})
	if err != nil || directRes.TurnID != "turn-early-1" {
		t.Fatalf("direct runtime empty TurnID interrupt failed: %+v %v", directRes, err)
	}
}
