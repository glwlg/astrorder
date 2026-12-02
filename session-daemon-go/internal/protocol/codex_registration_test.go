package protocol

import (
	core "astrorder.dev/session-daemon/internal/runtime"
	"context"
	"testing"
)

type codexRegistrationRuntime struct {
	payload map[string]any
}

func (c codexRegistrationRuntime) Spawn(_ context.Context, r core.Request) (core.Result, error) {
	return core.Result{SessionID: r.SessionID, Status: "idle", Payload: c.payload}, nil
}

func (codexRegistrationRuntime) Create(context.Context, core.Request) (core.Result, error) {
	panic("unexpected create")
}

func TestCodexControlAttachEmitsConnectorHello(t *testing.T) {
	d := New("key")
	defer d.Close()
	d.RegisterRuntime("codex", codexRegistrationRuntime{
		payload: map[string]any{
			"runtime_control": true,
			"control_state":   "owned",
			"agent_id":        "local-codex",
			"runtime_id":      "local-codex",
			"source_id":       "local-codex",
		},
	})
	d.RegisterRuntime("codex-ssh", codexRegistrationRuntime{
		payload: map[string]any{
			"runtime_control": true,
			"control_state":   "owned",
			"agent_id":        "ssh-codex-devbox",
			"name":            "DevBox · Codex",
			"connection_id":   "devbox",
			"runtime_id":      "ssh-codex-devbox",
			"source_id":       "ssh-codex-devbox",
		},
	})

	auth := true
	for _, req := range []string{
		`{"action":"session.spawn","agent_type":"codex","session_id":"probe-codex-local","params":{"runtime_control":true}}`,
		`{"action":"session.spawn","agent_type":"codex-ssh","session_id":"probe-codex-devbox","params":{"runtime_control":true,"connection_id":"devbox"}}`,
	} {
		result, _ := d.handle([]byte(req), &auth)
		if result["action"] == "error" {
			t.Fatalf("unexpected error: %v", result)
		}
	}

	synced := d.sync(map[string]any{
		"sessions": map[string]any{
			"probe-codex-local":  float64(0),
			"probe-codex-devbox": float64(0),
		},
	})
	sessions := synced["sessions"].(map[string]any)

	localFrames := sessions["probe-codex-local"].(map[string]any)["frames"].([]map[string]any)
	if len(localFrames) != 1 || localFrames[0]["event"] != "connector.hello" {
		t.Fatalf("expected connector.hello for local codex, got %v", localFrames)
	}
	localPayload := localFrames[0]["payload"].(map[string]any)
	if localPayload["id"] != "local-codex" || localPayload["kind"] != "codex" || localPayload["status"] != "ready" {
		t.Fatalf("unexpected local codex hello payload: %v", localPayload)
	}

	remoteFrames := sessions["probe-codex-devbox"].(map[string]any)["frames"].([]map[string]any)
	if len(remoteFrames) != 1 || remoteFrames[0]["event"] != "connector.hello" {
		t.Fatalf("expected connector.hello for remote codex, got %v", remoteFrames)
	}
	remotePayload := remoteFrames[0]["payload"].(map[string]any)
	for key, want := range map[string]string{
		"id":            "ssh-codex-devbox",
		"kind":          "codex",
		"name":          "DevBox · Codex",
		"connection_id": "devbox",
		"runtime_id":    "ssh-codex-devbox",
		"source_id":     "ssh-codex-devbox",
	} {
		if remotePayload[key] != want {
			t.Fatalf("remote codex hello lost %s: want %q got %v", key, want, remotePayload)
		}
	}
}
