package remote

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestHermesOwnerRelayForwardsLargeStdinFrame(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}

	harness := `import asyncio, json, pathlib, sys, types

def mod(name, **attrs):
    m = types.ModuleType(name)
    for k, v in attrs.items():
        setattr(m, k, v)
    sys.modules[name] = m
    return m

mod('hermes_constants', get_hermes_home=lambda: pathlib.Path('/tmp'))
mod('hermes_cli')
mod('hermes_cli.gateway_runtime', ensure_gateway_runtime=lambda home, idle_exit=True: types.SimpleNamespace(state='ready', endpoint='http://127.0.0.1:0'))
mod('hermes_cli.gateway_client', _session_ticket=lambda home, ep: 't', gateway_ws_target=lambda ep, t: ('ws://127.0.0.1:0', ['hermes-gateway-v1']))

class FakeWS:
    subprotocol = 'hermes-gateway-v1'
    def __init__(self):
        self.q = asyncio.Queue()
    async def __aenter__(self): return self
    async def __aexit__(self, *a): return False
    async def send(self, text):
        frame = json.loads(text)
        await self.q.put(json.dumps({'jsonrpc': '2.0', 'id': frame['id'], 'result': {'bytes': len(text)}}))
    def __aiter__(self): return self
    async def __anext__(self):
        return await self.q.get()

mod('websockets')
mod('websockets.asyncio')
mod('websockets.asyncio.client', connect=lambda *a, **kw: FakeWS())

exec(sys.argv[1])
`

	// Exceeds asyncio.StreamReader's 64 KiB default limit (mirrors a ~110 KiB PNG in base64).
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      "req-img-1",
		"method":  "image.attach_bytes",
		"params": map[string]any{
			"session_id":     "sess-1",
			"filename":       "image.png",
			"content_base64": strings.Repeat("A", 150*1024),
		},
	}
	rawFrame, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, py, "-c", harness, hermesOwnerRelay)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() {
		_ = cmd.Wait()
		t.Fatalf("missing gateway.ready frame; stderr:\n%s", stderr.String())
	}
	if _, err := stdin.Write(append(rawFrame, '\n')); err != nil {
		t.Fatal(err)
	}
	if !scanner.Scan() {
		_ = stdin.Close()
		waitErr := cmd.Wait()
		t.Fatalf("relay dropped before response (wait=%v, scan=%v)\nstderr:\n%s", waitErr, scanner.Err(), stderr.String())
	}
	respLine := scanner.Text()
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("relay exited with error: %v\nstderr:\n%s", err, stderr.String())
	}

	var resp struct {
		ID     string         `json:"id"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(respLine), &resp); err != nil {
		t.Fatalf("invalid relay response JSON: %v (%q)", err, respLine)
	}
	if resp.ID != "req-img-1" || int(resp.Result["bytes"].(float64)) != len(rawFrame) {
		t.Fatalf("unexpected relay response: %+v (want len=%d)", resp, len(rawFrame))
	}
}
