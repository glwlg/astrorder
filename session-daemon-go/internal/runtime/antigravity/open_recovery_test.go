package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
	sshtrans "astrorder.dev/session-daemon/internal/transport/ssh"
)

func serveMockResumeACP(
	r io.Reader,
	w io.Writer,
	instanceID int,
	onResume func(instance int, sid string, attempt int) (delay time.Duration, errMsg string),
	onClose func(instance int, sid string),
) {
	var writeMu sync.Mutex
	sendJSON := func(v map[string]any) {
		raw, _ := json.Marshal(v)
		raw = append(raw, '\n')
		writeMu.Lock()
		_, _ = w.Write(raw)
		writeMu.Unlock()
	}

	var resumeMu sync.Mutex
	resumeCounts := map[string]int{}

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
				"result":  map[string]any{"sessionId": "11111111-1111-4111-8111-111111111111"},
			})
		case "session/resume":
			sid := str(params, "sessionId")
			resumeMu.Lock()
			resumeCounts[sid]++
			attempt := resumeCounts[sid]
			resumeMu.Unlock()
			go func(id any, sessionID string, att int) {
				var delay time.Duration
				var errMsg string
				if onResume != nil {
					delay, errMsg = onResume(instanceID, sessionID, att)
				}
				if delay > 0 {
					time.Sleep(delay)
				}
				if errMsg != "" {
					sendJSON(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"error": map[string]any{
							"code":    -32000,
							"message": errMsg,
						},
					})
					return
				}
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result":  map[string]any{"sessionId": sessionID},
				})
			}(rawID, sid, attempt)
		case "session/close":
			sid := str(params, "sessionId")
			if onClose != nil {
				onClose(instanceID, sid)
			}
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{},
			})
		case "session/prompt":
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		}
	}
}

func TestSpawnDetachedSingleflightSurvivesCallerTimeout(t *testing.T) {
	origDelay := antigravityAlreadyLoadingRetryDelay
	antigravityAlreadyLoadingRetryDelay = 10 * time.Millisecond
	t.Cleanup(func() { antigravityAlreadyLoadingRetryDelay = origDelay })

	var resumeCalls atomic.Int32
	sid := "3bd49eec-314b-4176-a798-82b5315955bb"

	starter := func(_ context.Context, _ sshtrans.CommandSpec) (SSHSession, error) {
		fake := newFakeAgySSHSession()
		go func() {
			serveMockResumeACP(fake.stdinR, fake.stdoutW, 1, func(_ int, gotSID string, _ int) (time.Duration, string) {
				n := resumeCalls.Add(1)
				if n > 1 {
					return 0, fmt.Sprintf("Session %s is already being loaded", gotSID)
				}
				return 220 * time.Millisecond, ""
			}, nil)
			fake.finishRemote(0)
		}()
		return fake, nil
	}
	helper := func(_ context.Context, _ map[string]any) (map[string]any, error) {
		return map[string]any{}, nil
	}

	ad := NewWithSSH(Config{
		Executable:   "/home/luwei/.local/bin/agy",
		Workspace:    "/",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-sf-timeout",
	}, starter, helper)
	defer ad.Close()

	// Caller 1 times out after 70ms while agy acp takes 220ms to resume the large conversation.
	ctx1, cancel1 := context.WithTimeout(context.Background(), 70*time.Millisecond)
	defer cancel1()
	if _, err := ad.Spawn(ctx1, core.Request{SessionID: sid, Fields: map[string]any{"cwd": "/work"}}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected caller 1 DeadlineExceeded, got %v", err)
	}

	// Caller 2 arrives 20ms later while the first detached load is still running.
	// It must join the in-flight load instead of issuing a second colliding session/resume.
	time.Sleep(20 * time.Millisecond)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	res, err := ad.Spawn(ctx2, core.Request{SessionID: sid, Fields: map[string]any{"cwd": "/work"}})
	if err != nil {
		t.Fatalf("caller 2 failed to join detached resume flight: %v", err)
	}
	if res.SessionID != sid || res.Status != "idle" {
		t.Fatalf("unexpected resumed result: %+v", res)
	}
	if got := resumeCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 session/resume RPC on agy acp, got %d", got)
	}
}

func TestSpawnRecoversFromWedgedAlreadyBeingLoadedViaSessionClose(t *testing.T) {
	origDelay := antigravityAlreadyLoadingRetryDelay
	antigravityAlreadyLoadingRetryDelay = 10 * time.Millisecond
	t.Cleanup(func() { antigravityAlreadyLoadingRetryDelay = origDelay })

	var starts atomic.Int32
	var closed atomic.Bool
	sid := "23529fc4-0adb-4bab-8b48-bd7647ca891f"

	starter := func(_ context.Context, _ sshtrans.CommandSpec) (SSHSession, error) {
		inst := int(starts.Add(1))
		fake := newFakeAgySSHSession()
		go func() {
			serveMockResumeACP(fake.stdinR, fake.stdoutW, inst, func(_ int, gotSID string, _ int) (time.Duration, string) {
				if !closed.Load() {
					return 0, fmt.Sprintf("Session %s is already being loaded", gotSID)
				}
				return 0, ""
			}, func(_ int, gotSID string) {
				if gotSID == sid {
					closed.Store(true)
				}
			})
			fake.finishRemote(0)
		}()
		return fake, nil
	}
	helper := func(_ context.Context, _ map[string]any) (map[string]any, error) {
		return map[string]any{}, nil
	}

	ad := NewWithSSH(Config{
		Executable:   "/home/luwei/.local/bin/agy",
		Workspace:    "/",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-close-recover",
	}, starter, helper)
	defer ad.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := ad.Spawn(ctx, core.Request{SessionID: sid, Fields: map[string]any{"cwd": "/work"}})
	if err != nil {
		t.Fatalf("expected recovery after session/close, got %v", err)
	}
	if res.SessionID != sid || !closed.Load() {
		t.Fatalf("expected session/close recovery, res=%+v closed=%v", res, closed.Load())
	}
	if starts.Load() != 1 {
		t.Fatalf("expected in-place recovery without rotating router, starts=%d", starts.Load())
	}
}

func TestSpawnRotatesWedgedRouterWithoutKillingSiblingSessions(t *testing.T) {
	origDelay := antigravityAlreadyLoadingRetryDelay
	antigravityAlreadyLoadingRetryDelay = 10 * time.Millisecond
	t.Cleanup(func() { antigravityAlreadyLoadingRetryDelay = origDelay })

	var starts atomic.Int32
	sidA := "11111111-1111-4111-8111-111111111111"
	sidB := "22222222-2222-4222-8222-222222222222"

	starter := func(_ context.Context, _ sshtrans.CommandSpec) (SSHSession, error) {
		inst := int(starts.Add(1))
		fake := newFakeAgySSHSession()
		go func() {
			serveMockResumeACP(fake.stdinR, fake.stdoutW, inst, func(instance int, gotSID string, _ int) (time.Duration, string) {
				// Instance 1 is permanently wedged on sidB even after session/close.
				if instance == 1 && gotSID == sidB {
					return 0, fmt.Sprintf("Session %s is already being loaded", gotSID)
				}
				return 0, ""
			}, nil)
			fake.finishRemote(0)
		}()
		return fake, nil
	}
	helper := func(_ context.Context, _ map[string]any) (map[string]any, error) {
		return map[string]any{}, nil
	}

	ad := NewWithSSH(Config{
		Executable:   "/home/luwei/.local/bin/agy",
		Workspace:    "/",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-rotate-recover",
	}, starter, helper)
	defer ad.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Open sibling session sidA on router instance #1.
	resA, err := ad.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work"}})
	if err != nil || resA.SessionID != sidA {
		t.Fatalf("Create sidA failed: res=%+v err=%v", resA, err)
	}

	// 2. Resume wedged sidB -> must retire router #1 into drainingClients and open sidB on router #2.
	resB, err := ad.Spawn(ctx, core.Request{SessionID: sidB, Fields: map[string]any{"cwd": "/work"}})
	if err != nil || resB.SessionID != sidB {
		t.Fatalf("Spawn sidB failed after router rotation: res=%+v err=%v", resB, err)
	}
	if starts.Load() != 2 {
		t.Fatalf("expected 2 ACP router instances after wedged rotation, got %d", starts.Load())
	}

	// 3. Sibling session sidA must remain alive and able to send prompts on draining router #1.
	if _, err := ad.Command(ctx, core.Request{
		Action:    "session.send",
		SessionID: sidA,
		Fields:    map[string]any{"text": "still alive"},
	}); err != nil {
		t.Fatalf("sibling session sidA failed after rotation: %v", err)
	}
	waitSessionIdle(t, ad, sidA)
}

func TestSpawnAdoptsCompletedDetachedResumeFlightAfterCallerTimeout(t *testing.T) {
	var resumeCalls atomic.Int32
	sid := "7a951ceb-8e3a-49f0-a24f-26e59ea36f53"

	starter := func(_ context.Context, _ sshtrans.CommandSpec) (SSHSession, error) {
		fake := newFakeAgySSHSession()
		go func() {
			serveMockResumeACP(fake.stdinR, fake.stdoutW, 1, func(_ int, gotSID string, _ int) (time.Duration, string) {
				n := resumeCalls.Add(1)
				if n > 1 {
					return 0, fmt.Sprintf("Session %s is already being loaded", gotSID)
				}
				return 160 * time.Millisecond, ""
			}, nil)
			fake.finishRemote(0)
		}()
		return fake, nil
	}
	helper := func(_ context.Context, _ map[string]any) (map[string]any, error) {
		return map[string]any{}, nil
	}

	reg := core.NewRegistry()
	mux := core.NewMultiplexRegistry(func(connectionID string, _ map[string]any) (core.Adapter, error) {
		return NewWithSSH(Config{
			Executable:   "/home/luwei/.local/bin/agy",
			Workspace:    "/",
			Allowed:      []string{"/"},
			ConnectionID: connectionID,
		}, starter, helper), nil
	})
	defer mux.Close()
	reg.Register("antigravity-ssh", mux)

	req := core.Request{
		AgentType: "antigravity-ssh",
		SessionID: sid,
		Fields: map[string]any{
			"cwd": "/work",
			"params": map[string]any{
				"connection_id": "ssh-c5f75ce2",
				"ssh_settings": map[string]any{
					"host": "127.0.0.1",
					"user": "luwei",
				},
			},
		},
	}

	// Caller 1 cancels at 60ms while session/resume takes 160ms. Neither Registry nor
	// MultiplexRegistry records ownership because Spawn returned DeadlineExceeded.
	ctx1, cancel1 := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel1()
	if _, err := reg.Spawn(ctx1, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected caller 1 DeadlineExceeded, got %v", err)
	}

	// Wait until the detached flight has completely finished and removed itself from openingFlights.
	time.Sleep(240 * time.Millisecond)

	// Caller 2 arrives AFTER the detached flight already stored the live idle session in Adapter.
	// Spawn must adopt that unclaimed live session instead of bricking with "recovery is unsafe".
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	res, err := reg.Spawn(ctx2, req)
	if err != nil {
		t.Fatalf("caller 2 failed to adopt completed detached flight: %v", err)
	}
	if res.SessionID != sid || res.Status != "idle" {
		t.Fatalf("unexpected adopted result: %+v", res)
	}
	if got := resumeCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 session/resume RPC, got %d", got)
	}

	// Subsequent Command calls through Registry must now succeed normally.
	if _, err := reg.Command(ctx2, core.Request{
		AgentType: "antigravity-ssh",
		SessionID: sid,
		Action:    "session.model.read",
	}); err != nil {
		t.Fatalf("session.model.read failed after adoption: %v", err)
	}
	if _, err := reg.Command(ctx2, core.Request{
		AgentType: "antigravity-ssh",
		SessionID: sid,
		Action:    "session.send",
		Fields:    map[string]any{"text": "hello after adopt"},
	}); err != nil {
		t.Fatalf("session.send failed after adoption: %v", err)
	}
}
