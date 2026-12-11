package hermes

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
	"astrorder.dev/session-daemon/internal/transport/ssh"
)

func simulateCanonicalHermesGateway(s *mockRemoteSession, workspace string, running bool) {
	go func() {
		reader := bufio.NewReader(s.stdinR)
		writer := s.stdoutW

		readyEv := map[string]any{
			"jsonrpc": "2.0",
			"method":  "event",
			"params": map[string]any{
				"type":    "gateway.ready",
				"version": "1.0.0",
			},
		}
		readyBytes, _ := json.Marshal(readyEv)
		_, _ = fmt.Fprintf(writer, "%s\n", readyBytes)

		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				return
			}
			lineStr := strings.TrimSpace(string(line))
			if lineStr == "" {
				continue
			}

			var req map[string]any
			if err := json.Unmarshal([]byte(lineStr), &req); err != nil {
				continue
			}

			id := req["id"]
			method, _ := req["method"].(string)
			params, _ := req["params"].(map[string]any)
			sid, _ := params["session_id"].(string)
			if sid == "" {
				sid = "local-ccea2890"
			}

			resp := map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
			}

			switch method {
			case "session.resume":
				resp["result"] = map[string]any{
					"session_id": sid,
					"running":    running,
					"info": map[string]any{
						"cwd":      workspace,
						"model":    "group/pro",
						"provider": "magpie",
					},
				}
			case "config.get":
				resp["result"] = map[string]any{
					"value": "xhigh",
				}
			case "session.list":
				resp["result"] = map[string]any{
					"sessions": []any{map[string]any{"session_id": sid}},
				}
			default:
				resp["result"] = map[string]any{"ok": true}
			}

			respBytes, _ := json.Marshal(resp)
			_, _ = fmt.Fprintf(writer, "%s\n", respBytes)
		}
	}()
}

func waitForHermesExited(t *testing.T, a *Adapter, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if a.exitedForReattach() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for hermes adapter exit confirmation")
}

func TestHermesRemoteSSHReconnectsAfterTransportExit(t *testing.T) {
	workspace := "/home/luwei/workspace/glwlg/astrorder"

	var (
		mu       sync.Mutex
		sessions []*mockRemoteSession
		failNext bool
	)
	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		mu.Lock()
		defer mu.Unlock()
		if failNext {
			failNext = false
			return nil, fmt.Errorf("ssh connection refused (transient)")
		}
		ms := newMockRemoteSession()
		simulateCanonicalHermesGateway(ms, workspace, false)
		sessions = append(sessions, ms)
		return ms, nil
	}

	var child *Adapter
	multiplex := core.NewMultiplexRegistry(func(connID string, settings map[string]any) (core.Adapter, error) {
		child = NewWithCanonicalSSHStarter(Config{
			Executable:   "hermes",
			Workspace:    workspace,
			Allowed:      []string{"/"},
			AgentID:      "ssh-hermes-" + connID,
			AgentName:    "WSL · Hermes",
			ConnectionID: connID,
		}, starter)
		return child, nil
	})
	registry := core.NewRegistry()
	registry.Register("ssh", multiplex)
	defer registry.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sshParams := func(control bool) map[string]any {
		p := map[string]any{
			"connection_id": "ssh-wsl",
			"ssh_settings":  map[string]any{"host": "127.0.0.1", "port": 22},
		}
		if control {
			p["runtime_control"] = true
		}
		return p
	}

	controlReq := core.Request{
		AgentType: "ssh",
		SessionID: "probe-hermes-ssh-wsl",
		Fields:    map[string]any{"params": sshParams(true)},
	}
	if res, err := registry.Spawn(ctx, controlReq); err != nil || res.Status != "idle" {
		t.Fatalf("initial control connect failed: res=%+v err=%v", res, err)
	}

	chatReq := core.Request{
		AgentType: "ssh",
		SessionID: "local-ccea2890",
		Fields:    map[string]any{"cwd": workspace, "params": sshParams(false)},
	}
	if res, err := registry.Spawn(ctx, chatReq); err != nil || res.Status != "idle" {
		t.Fatalf("initial chat attach failed: res=%+v err=%v", res, err)
	}

	// Simulate user killing remote Hermes processes in WSL (first SSH relay dies).
	mu.Lock()
	firstRelay := sessions[0]
	mu.Unlock()
	_ = firstRelay.Close()
	waitForHermesExited(t, child, 2*time.Second)

	snap := registry.Sessions()
	if snap["probe-hermes-ssh-wsl"].Status != "error" || snap["local-ccea2890"].Status != "error" {
		t.Fatalf("expected error status after relay exit, got %+v", snap)
	}
	if _, _, err := registry.ReadSession(ctx, core.Request{SessionID: "local-ccea2890", Action: "session.model.read"}, core.SessionReadIdentity{}); !errors.Is(err, core.ErrSessionNotOwned) {
		t.Fatalf("expected ErrSessionNotOwned after confirmed exit, got %v", err)
	}

	// Transient SSH error on first reconnect attempt must fail cleanly without wedging future retries.
	mu.Lock()
	failNext = true
	mu.Unlock()
	if _, err := registry.Spawn(ctx, controlReq); err == nil {
		t.Fatal("expected transient SSH reconnect error")
	}
	if !child.exitedForReattach() {
		t.Fatal("failed reconnect attempt wedged adapter instead of preserving exited-for-reattach state")
	}

	// Clicking "接入" (runtime_control connect) must recover cleanly with a fresh SSH relay.
	res, err := registry.Spawn(ctx, controlReq)
	if err != nil || res.Status != "idle" {
		t.Fatalf("reconnect control failed: res=%+v err=%v", res, err)
	}
	mu.Lock()
	relayCount := len(sessions)
	mu.Unlock()
	if relayCount != 2 {
		t.Fatalf("expected 2 SSH relays started, got %d", relayCount)
	}

	// Discovery queries must work immediately on the recovered transport.
	if out, err := multiplex.Query(ctx, core.Request{
		AgentType: "ssh",
		Fields: map[string]any{
			"method": "session.list",
			"params": sshParams(false),
		},
	}); err != nil || out["result"] == nil {
		t.Fatalf("query after reconnect failed: out=%+v err=%v", out, err)
	}

	// Previously owned conversation session must reconcile from "error" back to "idle" on read.
	readRes, _, err := registry.ReadSession(ctx, core.Request{SessionID: "local-ccea2890", Action: "session.model.read"}, core.SessionReadIdentity{})
	if err != nil {
		t.Fatalf("read after reconnect failed: %v", err)
	}
	if readRes.Status != "idle" || readRes.Payload["model"] != "group/pro" {
		t.Fatalf("expected reconciled idle model read, got %+v", readRes)
	}
	if got := registry.Sessions()["local-ccea2890"]; got.Status != "idle" || got.Payload["transport_error"] != nil {
		t.Fatalf("expected reconciled session snapshot without transport_error, got %+v", got)
	}
}

func TestHermesRemoteSSHReattachesSessionDirectlyAfterExit(t *testing.T) {
	workspace := "/home/luwei/workspace/glwlg/astrorder"

	var (
		mu       sync.Mutex
		sessions []*mockRemoteSession
	)
	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		mu.Lock()
		defer mu.Unlock()
		ms := newMockRemoteSession()
		simulateCanonicalHermesGateway(ms, workspace, false)
		sessions = append(sessions, ms)
		return ms, nil
	}

	child := NewWithCanonicalSSHStarter(Config{
		Executable:   "hermes",
		Workspace:    workspace,
		Allowed:      []string{"/"},
		AgentID:      "ssh-hermes-wsl",
		ConnectionID: "ssh-wsl",
	}, starter)
	defer child.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	chatReq := core.Request{SessionID: "local-ccea2890", Fields: map[string]any{"cwd": workspace}}
	if _, err := child.Spawn(ctx, chatReq); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	_ = sessions[0].Close()
	mu.Unlock()
	waitForHermesExited(t, child, 2*time.Second)

	// Reattaching the chat session directly (without control connect) must also recover.
	res, err := child.Spawn(ctx, chatReq)
	if err != nil || res.Status != "idle" {
		t.Fatalf("direct chat reattach after SSH exit failed: res=%+v err=%v", res, err)
	}
	if got := child.Snapshot()["local-ccea2890"]; got.Status != "idle" {
		t.Fatalf("expected idle after direct reattach, got %+v", got)
	}
}

func TestHermesRemoteSSHRefusesReconnectBeforeConfirmedExit(t *testing.T) {
	workspace := "/home/luwei/workspace/glwlg/astrorder"

	var (
		mu       sync.Mutex
		sessions []*mockRemoteSession
	)
	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		mu.Lock()
		defer mu.Unlock()
		ms := newMockRemoteSession()
		simulateCanonicalHermesGateway(ms, workspace, false)
		sessions = append(sessions, ms)
		return ms, nil
	}

	child := NewWithCanonicalSSHStarter(Config{
		Executable:   "hermes",
		Workspace:    workspace,
		Allowed:      []string{"/"},
		AgentID:      "ssh-hermes-wsl",
		ConnectionID: "ssh-wsl",
	}, starter)
	defer child.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	controlReq := core.Request{SessionID: "probe-hermes-wsl", Fields: map[string]any{"params": map[string]any{"runtime_control": true}}}
	if _, err := child.Spawn(ctx, controlReq); err != nil {
		t.Fatal(err)
	}

	// Mark transport failed while the underlying SSH session is still running.
	child.failTransport(context.Canceled)
	if _, err := child.Spawn(ctx, controlReq); err == nil {
		t.Fatal("reconnect allowed before previous SSH transport confirmed exit")
	}

	// Once the SSH session actually exits, reconnect succeeds cleanly.
	mu.Lock()
	_ = sessions[0].Close()
	mu.Unlock()
	waitForHermesExited(t, child, 2*time.Second)

	if res, err := child.Spawn(ctx, controlReq); err != nil || res.Status != "idle" {
		t.Fatalf("reconnect failed after confirmed SSH exit: res=%+v err=%v", res, err)
	}
}

func TestHermesRemoteSSHDoesNotKillBootingTransportOnCallerCancel(t *testing.T) {
	workspace := "/home/luwei/workspace/glwlg/astrorder"
	releaseReady := make(chan struct{})
	var starts atomic.Int32

	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		starts.Add(1)
		ms := newMockRemoteSession()
		go func() {
			<-releaseReady
			simulateCanonicalHermesGateway(ms, workspace, false)
		}()
		return ms, nil
	}

	child := NewWithCanonicalSSHStarter(Config{
		Executable:   "hermes",
		Workspace:    workspace,
		Allowed:      []string{"/"},
		AgentID:      "ssh-hermes-wsl",
		ConnectionID: "ssh-wsl",
	}, starter)
	defer child.Close()

	caller1Ctx, cancel1 := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel1()
	req := core.Request{SessionID: "probe-hermes-wsl", Fields: map[string]any{"params": map[string]any{"runtime_control": true}}}
	if _, err := child.Spawn(caller1Ctx, req); err == nil {
		t.Fatal("expected caller 1 to time out before gateway ready")
	}

	// Gateway becomes ready right after caller 1 gave up: shared SSH transport must still be alive.
	close(releaseReady)
	caller2Ctx, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	res, err := child.Spawn(caller2Ctx, req)
	if err != nil || res.Status != "idle" {
		t.Fatalf("caller 2 failed after caller 1 cancelled: res=%+v err=%v", res, err)
	}
	if starts.Load() != 1 {
		t.Fatalf("expected 1 shared SSH transport start, got %d", starts.Load())
	}
}

func TestHermesCoalescesMessageDeltasAndFiltersUnhandledBroadcasts(t *testing.T) {
	const totalChunks = 500

	var (
		mu           sync.Mutex
		streamEvents int
		combined     strings.Builder
		completedAt  int
		completedCh  = make(chan struct{})
		emitCount    atomic.Int32
	)
	var completeOnce sync.Once

	a := New(Config{
		AgentID: "ssh-hermes-wsl",
		Emit: func(sessionID, event string, payload map[string]any, status string) error {
			n := int(emitCount.Add(1))
			switch event {
			case "hermes.stream":
				// Simulate Windows NTFS / SQLite WAL fsync stall on every emit.
				time.Sleep(15 * time.Millisecond)
				mu.Lock()
				streamEvents++
				delta, _ := payload["delta"].(string)
				combined.WriteString(delta)
				mu.Unlock()
			case "hermes.command_complete":
				mu.Lock()
				completedAt = n
				mu.Unlock()
				completeOnce.Do(func() { close(completedCh) })
			}
			return nil
		},
	})
	defer a.Close()

	a.sessions["local-ccea2890"] = &SessionState{
		SessionID: "local-ccea2890",
		Handle:    "local-ccea2890",
		CommandID: "cmd-1",
		Status:    "running",
		Metadata:  map[string]any{},
	}
	a.handleToSession["local-ccea2890"] = "local-ccea2890"

	ms := newMockRemoteSession()
	defer ms.Close()

	a.mu.Lock()
	a.sshSession = ms
	a.stdin = ms.Stdin()
	a.stdout = ms.Stdout()
	a.readyCh = make(chan struct{})
	a.processDone = make(chan struct{})
	queue, stop, done := a.eventQueue, a.eventStop, a.eventDone
	a.mu.Unlock()

	go a.readStdoutSession(ms.Stdout(), ms, queue, stop, done)

	var expected strings.Builder
	writeFrame := func(frame map[string]any) {
		b, err := json.Marshal(frame)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ms.stdoutW.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}

	// Blast 500 reasoning.delta + 500 message.delta + global broadcasts + message.complete.
	for i := range totalChunks {
		writeFrame(map[string]any{
			"jsonrpc": "2.0",
			"method":  "event",
			"params": map[string]any{
				"type":       "reasoning.delta",
				"session_id": "local-ccea2890",
				"payload":    map[string]any{"text": fmt.Sprintf("think-%d ", i)},
			},
		})
		if i%10 == 0 {
			writeFrame(map[string]any{
				"jsonrpc": "2.0",
				"method":  "event",
				"params": map[string]any{
					"type":    "sessions.changed",
					"payload": map[string]any{"reason": "tick"},
				},
			})
		}
		chunk := fmt.Sprintf("[%d]", i)
		expected.WriteString(chunk)
		writeFrame(map[string]any{
			"jsonrpc": "2.0",
			"method":  "event",
			"params": map[string]any{
				"type":       "message.delta",
				"session_id": "local-ccea2890",
				"payload":    map[string]any{"text": chunk},
			},
		})
	}
	writeFrame(map[string]any{
		"jsonrpc": "2.0",
		"method":  "event",
		"params": map[string]any{
			"type":       "message.complete",
			"session_id": "local-ccea2890",
			"payload":    map[string]any{"content": expected.String()},
		},
	})

	select {
	case <-completedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for hermes.command_complete under streaming burst")
	}

	mu.Lock()
	gotText := combined.String()
	gotStreams := streamEvents
	gotCompleteAt := completedAt
	mu.Unlock()

	if gotText != expected.String() {
		t.Fatalf("stream text mismatch: got len=%d want len=%d", len(gotText), expected.Len())
	}
	if gotStreams >= 100 {
		t.Fatalf("expected message.delta coalescing to reduce emits well below %d, got %d", totalChunks, gotStreams)
	}
	if gotCompleteAt <= gotStreams {
		t.Fatalf("command_complete overtook stream deltas: completedAt=%d streamEvents=%d", gotCompleteAt, gotStreams)
	}
	if snap := a.Snapshot()["local-ccea2890"]; snap.Status != "idle" {
		t.Fatalf("expected idle after streaming burst, got %+v", snap)
	}
}
