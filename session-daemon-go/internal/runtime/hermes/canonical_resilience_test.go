package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
)

func startInlineRPC(a *Adapter, handler func(method string, params map[string]any) (map[string]any, *rpcErrorObject)) func() {
	reader, writer := io.Pipe()
	a.stdin = writer
	a.processDone = make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(reader)
		dec.UseNumber()
		for {
			var req map[string]any
			if dec.Decode(&req) != nil {
				return
			}
			method, _ := req["method"].(string)
			params, _ := req["params"].(map[string]any)
			res, rpcErr := handler(method, params)
			idStr := req["id"].(string)
			a.mu.Lock()
			pending := a.pending[idStr]
			delete(a.pending, idStr)
			a.mu.Unlock()
			pending.ch <- &rpcMessage{Result: res, Error: rpcErr}
		}
	}()
	return func() {
		_ = writer.Close()
		_ = reader.Close()
		<-done
	}
}

func TestCanonicalRunningSteerWithoutCommandIDAndRejectBeforeDispatch(t *testing.T) {
	a := New(Config{AgentID: "hermes-ssh"})
	a.canonical = true
	s := &SessionState{SessionID: "local-1", Handle: "local-1", Status: "running", CommandID: "", Metadata: map[string]any{}}
	a.sessions["local-1"] = s

	var methods []string
	var steerResponse map[string]any = map[string]any{"status": "queued"}
	cleanup := startInlineRPC(a, func(method string, params map[string]any) (map[string]any, *rpcErrorObject) {
		methods = append(methods, method)
		switch method {
		case "session.resume":
			return map[string]any{"session_id": "local-1", "execution_generation": json.Number("7"), "running": true}, nil
		case "session.steer":
			if params["execution_generation"] != json.Number("7") {
				t.Errorf("missing execution_generation: %+v", params)
			}
			return steerResponse, nil
		default:
			return nil, &rpcErrorObject{Code: -32601, Message: "unexpected " + method}
		}
	})
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Reattached canonical running session (CommandID == "") accepts guidance_only steer.
	res, err := a.handleSend(ctx, s, core.Request{
		Fields: map[string]any{
			"text":       "focus on tests",
			"command_id": "cmd-steer-1",
			"params":     map[string]any{"guidance_only": true},
		},
	})
	if err != nil {
		t.Fatalf("canonical reattached steer failed: %v", err)
	}
	if res.Payload["accepted"] != true || res.Payload["completed"] != true {
		t.Fatalf("unexpected steer result: %+v", res)
	}
	if len(methods) != 2 || methods[0] != "session.resume" || methods[1] != "session.steer" {
		t.Fatalf("unexpected RPC sequence: %v", methods)
	}

	// If Hermes confirms delivered=false (turn finished in the race window), reject cleanly before dispatch.
	steerResponse = map[string]any{"status": "rejected", "delivered": false}
	_, err = a.handleSend(ctx, s, core.Request{
		Fields: map[string]any{
			"text":   "too late",
			"params": map[string]any{"guidance_only": true},
		},
	})
	var rejected *core.RejectedBeforeDispatch
	if !errors.As(err, &rejected) {
		t.Fatalf("expected RejectedBeforeDispatch for delivered=false, got: %v", err)
	}

	// Idle session guidance_only must reject before dispatch (never uncertain/unknown).
	s.Status = "idle"
	_, err = a.handleSend(ctx, s, core.Request{
		Fields: map[string]any{
			"text":   "late guidance",
			"params": map[string]any{"guidance_only": true},
		},
	})
	if !errors.As(err, &rejected) || err.Error() != "Hermes guidance requires an owned running command" {
		t.Fatalf("expected RejectedBeforeDispatch for idle guidance, got: %T %v", err, err)
	}
}

func TestCanonicalStreamAndCompleteWithoutCommandID(t *testing.T) {
	type emitted struct {
		event   string
		payload map[string]any
		status  string
	}
	var events []emitted
	a := New(Config{
		AgentID: "hermes-ssh",
		Emit: func(sid, event string, payload map[string]any, status string) error {
			events = append(events, emitted{event: event, payload: payload, status: status})
			return nil
		},
	})
	a.canonical = true
	a.sessions["local-1"] = &SessionState{SessionID: "local-1", Handle: "local-1", Status: "running", CommandID: "", Metadata: map[string]any{}}
	a.handleToSession["local-1"] = "local-1"

	a.handleGatewayEvent(map[string]any{"type": "message.delta", "session_id": "local-1", "payload": map[string]any{"text": "Hello "}})
	a.handleGatewayEvent(map[string]any{"type": "message.delta", "session_id": "local-1", "payload": map[string]any{"text": "world"}})
	a.handleGatewayEvent(map[string]any{
		"type":       "message.complete",
		"session_id": "local-1",
		"payload": map[string]any{
			"text":           "Hello world",
			"persisted_turn": map[string]any{"final_assistant_row_id": json.Number("42")},
		},
	})

	if len(events) != 3 {
		t.Fatalf("expected 3 emitted events, got %d: %+v", len(events), events)
	}
	streamID, _ := events[0].payload["stream_id"].(string)
	if events[0].event != "hermes.stream" || streamID == "" || !strings.HasPrefix(events[0].payload["id"].(string), "hermes-stream-") {
		t.Fatalf("unexpected first stream event: %+v", events[0])
	}
	if events[1].payload["stream_id"] != streamID || events[1].payload["id"] != events[0].payload["id"] {
		t.Fatalf("second delta did not reuse stream id: %+v vs %+v", events[1], events[0])
	}
	if events[2].event != "hermes.command_complete" || events[2].payload["stream_id"] != streamID || events[2].status != "idle" {
		t.Fatalf("completion did not carry stream_id or idle status: %+v", events[2])
	}
}

func TestRuntimeControlApprovalReadDoesNotResumeConversation(t *testing.T) {
	a := New(Config{AgentID: "hermes-ssh"})
	a.canonical = true
	s := &SessionState{
		SessionID: "probe-hermes-ssh",
		Status:    "idle",
		Metadata:  map[string]any{"runtime_control": true},
	}
	a.sessions[s.SessionID] = s

	var sawResume bool
	cleanup := startInlineRPC(a, func(method string, params map[string]any) (map[string]any, *rpcErrorObject) {
		if method == "session.resume" {
			sawResume = true
			return nil, &rpcErrorObject{Code: 4007, Message: "must not resume"}
		}
		if method == "config.get" && params["key"] == "approvals.mode" {
			if _, hasSID := params["session_id"]; hasSID {
				t.Errorf("control probe should not send session_id: %+v", params)
			}
			return map[string]any{"value": "off"}, nil
		}
		return nil, &rpcErrorObject{Code: -32601, Message: "unexpected " + method}
	})
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := a.handleApprovalRead(ctx, s)
	if err != nil {
		t.Fatalf("control approval read failed: %v", err)
	}
	if sawResume {
		t.Fatal("control approval read attempted session.resume")
	}
	if res.Payload["mode"] != "full_access" {
		t.Fatalf("expected full_access, got %+v", res.Payload)
	}
}

func TestCanonicalProcessesAndInterruptEnsureHandle(t *testing.T) {
	root := t.TempDir()
	var idleEmitted bool
	a := New(Config{
		AgentID: "hermes-ssh",
		Allowed: []string{root},
		Emit: func(sid, event string, payload map[string]any, status string) error {
			if event == "session.idle" && sid == "local-2" && status == "idle" {
				idleEmitted = true
			}
			return nil
		},
	})
	a.canonical = true
	s := &SessionState{SessionID: "local-2", Handle: "", Status: "running", Metadata: map[string]any{}}
	a.sessions["local-2"] = s

	var sawProcessHandle, sawInterruptHandle string
	cleanup := startInlineRPC(a, func(method string, params map[string]any) (map[string]any, *rpcErrorObject) {
		switch method {
		case "session.resume":
			return map[string]any{
				"session_id":           "local-2",
				"execution_generation": json.Number("3"),
				"running":              true,
				"info":                 map[string]any{"cwd": root},
			}, nil
		case "session.control.read":
			return map[string]any{}, nil
		case "process.list":
			sawProcessHandle, _ = params["session_id"].(string)
			return map[string]any{"processes": []any{}}, nil
		case "session.active_list":
			return nil, &rpcErrorObject{Code: -32000, Message: "temporary list failure"}
		case "session.interrupt":
			sawInterruptHandle, _ = params["session_id"].(string)
			return map[string]any{"status": "interrupted"}, nil
		default:
			return nil, &rpcErrorObject{Code: -32601, Message: "unexpected " + method}
		}
	})
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if _, err := a.Command(ctx, core.Request{SessionID: "local-2", Action: "session.processes"}); err != nil {
		t.Fatalf("session.processes failed: %v", err)
	}
	if sawProcessHandle != "local-2" {
		t.Fatalf("expected process.list with ensured handle local-2, got %q", sawProcessHandle)
	}

	s.Handle = ""
	res, err := a.Command(ctx, core.Request{SessionID: "local-2", Action: "session.interrupt"})
	if err != nil {
		t.Fatalf("canonical interrupt failed: %v", err)
	}
	if sawInterruptHandle != "local-2" || res.Status != "idle" || !idleEmitted {
		t.Fatalf("unexpected interrupt outcome: handle=%q res=%+v idleEmitted=%v", sawInterruptHandle, res, idleEmitted)
	}
}
