package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
	sshtrans "astrorder.dev/session-daemon/internal/transport/ssh"
)

func TestDisableAutoUpdateEnvInjectedByDefault(t *testing.T) {
	a := New(Config{Executable: "/home/luwei/.local/bin/agy"})
	sshEnv := a.agySSHEnv()
	if sshEnv[agyDisableAutoUpdateEnv] != "true" {
		t.Fatalf("expected SSH env %s=true, got %#v", agyDisableAutoUpdateEnv, sshEnv)
	}

	// Explicit false opt-out in adapter Environment disables injection.
	aOptOut := New(Config{
		Executable:  "/home/luwei/.local/bin/agy",
		Environment: []string{agyDisableAutoUpdateEnv + "=false"},
	})
	if env := aOptOut.agySSHEnv(); env != nil {
		t.Fatalf("expected nil SSH env on explicit opt-out, got %#v", env)
	}

	localEnv := agyLocalEnv(nil)
	found := false
	for _, entry := range localEnv {
		if entry == agyDisableAutoUpdateEnv+"=true" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected %s=true in local env", agyDisableAutoUpdateEnv)
	}

	// Verify SSH transport allowlists AGY_CLI_DISABLE_AUTO_UPDATE without error.
	if _, err := sshtrans.BuildRemoteCommand(sshtrans.CommandSpec{
		Executable:  "/home/luwei/.local/bin/agy",
		Args:        []string{"acp", "--process-per-session"},
		Environment: sshEnv,
	}); err != nil {
		t.Fatalf("BuildRemoteCommand rejected %s: %v", agyDisableAutoUpdateEnv, err)
	}
}

func serveMockRotatableACP(
	r io.Reader,
	w io.Writer,
	instanceID int,
	defaultSID string,
	emitStaleToolErrOnFirstPrompt bool,
	promptHits *atomic.Int32,
	promptByInstance func(instance int, sid string),
) {
	var writeMu sync.Mutex
	sendJSON := func(v map[string]any) {
		raw, _ := json.Marshal(v)
		raw = append(raw, '\n')
		writeMu.Lock()
		_, _ = w.Write(raw)
		writeMu.Unlock()
	}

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
					"protocolVersion": 1,
					"agentCapabilities": map[string]any{
						"sessionCapabilities": map[string]any{
							"resume": map[string]any{},
							"close":  map[string]any{},
						},
					},
				},
			})
		case "session/new":
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{"sessionId": defaultSID},
			})
		case "session/resume":
			sid := str(params, "sessionId")
			if sid == "" {
				sid = defaultSID
			}
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{"sessionId": sid},
			})
		case "session/prompt":
			sid := str(params, "sessionId")
			n := promptHits.Add(1)
			if promptByInstance != nil {
				promptByInstance(instanceID, sid)
			}
			if emitStaleToolErrOnFirstPrompt && instanceID == 1 && n == 1 {
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "tc-stale-1",
							"title":         "run_command",
							"status":        "failed",
							"error":         "fork/exec /home/luwei/.local/bin/agy.1796776550053739030.old: no such file or directory",
						},
					},
				})
			}
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		case "session/close":
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{},
			})
		}
	}
}

func waitSessionIdle(t *testing.T, ad *Adapter, sid string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap := ad.Snapshot()
		if res, ok := snap[sid]; ok && res.Status == "idle" {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("session %s did not return to idle: %#v", sid, ad.Snapshot()[sid])
}

func TestIdleSessionProactivelyRotatesWhenBinaryFingerprintChanges(t *testing.T) {
	var starts atomic.Int32
	var promptHits atomic.Int32
	var mu sync.Mutex
	var promptInstances []int
	var currentFP atomic.Value
	currentFP.Store("1000:111111:1:101")

	sid := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	var seenEnv []map[string]string

	starter := func(_ context.Context, spec sshtrans.CommandSpec) (SSHSession, error) {
		inst := int(starts.Add(1))
		mu.Lock()
		seenEnv = append(seenEnv, spec.Environment)
		mu.Unlock()
		fake := newFakeAgySSHSession()
		go func() {
			serveMockRotatableACP(fake.stdinR, fake.stdoutW, inst, sid, false, &promptHits, func(i int, _ string) {
				mu.Lock()
				promptInstances = append(promptInstances, i)
				mu.Unlock()
			})
			fake.finishRemote(0)
		}()
		return fake, nil
	}

	helper := func(_ context.Context, payload map[string]any) (map[string]any, error) {
		if str(payload, "action") == "binary_fingerprint" {
			return map[string]any{"fingerprint": currentFP.Load().(string)}, nil
		}
		return map[string]any{}, nil
	}

	ad := NewWithSSH(Config{
		Executable:   "/home/luwei/.local/bin/agy",
		Workspace:    "/",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-fp-rotate",
	}, starter, helper)
	defer ad.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Create session on binary v1.
	res, err := ad.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work"}})
	if err != nil || res.SessionID != sid {
		t.Fatalf("Create failed: res=%+v err=%v", res, err)
	}
	if starts.Load() != 1 {
		t.Fatalf("expected 1 ACP start, got %d", starts.Load())
	}
	mu.Lock()
	env0 := seenEnv[0]
	mu.Unlock()
	if env0[agyDisableAutoUpdateEnv] != "true" {
		t.Fatalf("expected AGY_CLI_DISABLE_AUTO_UPDATE=true on SSH launch, got %#v", env0)
	}

	// 2. Simulate external `agy update` replacing the binary on disk while session sits idle.
	currentFP.Store("2000:222222:1:202")
	ad.binaryProbeMu.Lock()
	ad.binaryProbeAt = time.Time{} // bypass 5s cache in unit test
	ad.binaryProbeMu.Unlock()

	// 3. Send a new turn to the ALREADY-ATTACHED session -> must transparently rotate to instance #2 BEFORE prompt!
	if _, err := ad.Command(ctx, core.Request{
		Action:    "session.send",
		SessionID: sid,
		Fields:    map[string]any{"text": "hello after upgrade"},
	}); err != nil {
		t.Fatalf("Command session.send failed: %v", err)
	}
	waitSessionIdle(t, ad, sid)

	if starts.Load() != 2 {
		t.Fatalf("expected transparent rotation to 2nd ACP instance, got %d starts", starts.Load())
	}
	mu.Lock()
	gotInstances := append([]int(nil), promptInstances...)
	mu.Unlock()
	if len(gotInstances) != 1 || gotInstances[0] != 2 {
		t.Fatalf("expected prompt dispatched directly to fresh instance #2, got %v", gotInstances)
	}
}

func TestMidTurnStaleToolErrorTriggersAutomaticRotationOnNextSend(t *testing.T) {
	var starts atomic.Int32
	var promptHits atomic.Int32
	var mu sync.Mutex
	var promptInstances []int

	sid := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"

	starter := func(_ context.Context, _ sshtrans.CommandSpec) (SSHSession, error) {
		inst := int(starts.Add(1))
		fake := newFakeAgySSHSession()
		go func() {
			serveMockRotatableACP(fake.stdinR, fake.stdoutW, inst, sid, true, &promptHits, func(i int, _ string) {
				mu.Lock()
				promptInstances = append(promptInstances, i)
				mu.Unlock()
			})
			fake.finishRemote(0)
		}()
		return fake, nil
	}

	// No remoteHelper fingerprint support -> relies purely on Layer 3 tool-error detection!
	ad := NewWithSSH(Config{
		Executable:   "/home/luwei/.local/bin/agy",
		Workspace:    "/",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-tool-stale",
	}, starter, nil)
	defer ad.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := ad.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work"}}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Turn 1 hits `.old` fork/exec error inside run_command tool result.
	if _, err := ad.Command(ctx, core.Request{
		Action:    "session.send",
		SessionID: sid,
		Fields:    map[string]any{"text": "run rg"},
	}); err != nil {
		t.Fatalf("Turn 1 send failed: %v", err)
	}
	waitSessionIdle(t, ad, sid)

	// Turn 2 ("继续") must automatically rotate the session off stale instance #1 onto fresh instance #2!
	if _, err := ad.Command(ctx, core.Request{
		Action:    "session.send",
		SessionID: sid,
		Fields:    map[string]any{"text": "继续"},
	}); err != nil {
		t.Fatalf("Turn 2 send failed: %v", err)
	}
	waitSessionIdle(t, ad, sid)

	if starts.Load() != 2 {
		t.Fatalf("expected automatic rotation to 2nd ACP instance after tool .old error, got %d starts", starts.Load())
	}
	mu.Lock()
	gotInstances := append([]int(nil), promptInstances...)
	mu.Unlock()
	if len(gotInstances) != 2 || gotInstances[0] != 1 || gotInstances[1] != 2 {
		t.Fatalf("expected turn 1 on instance #1 and turn 2 on fresh instance #2, got %v", gotInstances)
	}
}
