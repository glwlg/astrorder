package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/observe"
	"astrorder.dev/app-server/internal/targetfs"
)

func withReplacedStdin(t *testing.T, payload []byte, fn func()) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = orig
		_ = r.Close()
	})
	go func() {
		_, _ = w.Write(payload)
		_ = w.Close()
	}()
	fn()
}

func TestHelperObserveAndTail(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events")

	// Missing --spool or bad flag must still exit 0 and print nothing (never block Codex).
	var out, errBuf bytes.Buffer
	if code := runHelperObserveIO(nil, strings.NewReader(`{}`), &errBuf); code != 0 {
		t.Fatalf("observe without --spool exited %d, want 0", code)
	}
	if code := run([]string{"observe", "--unknown-flag"}, &out); code != 0 || out.Len() != 0 {
		t.Fatalf("observe with invalid flag exited %d out=%q, want 0 and empty stdout", code, out.String())
	}

	// Pre-existing event written before tail starts should NOT be replayed.
	preHook := `{"hook_event_name":"Stop","session_id":"thread-pre","turn_id":"turn-pre"}`
	withReplacedStdin(t, []byte(preHook), func() {
		out.Reset()
		if code := run([]string{"observe", "--spool", spool}, &out); code != 0 || out.Len() != 0 {
			t.Fatalf("astrorderctl observe exited %d out=%q", code, out.String())
		}
	})
	entries, err := os.ReadDir(spool)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 spooled file after observe, got entries=%v err=%v", entries, err)
	}

	// tail without --spool must exit 2 (both direct and via helper dispatch).
	if code := run([]string{"tail"}, &out); code != 2 {
		t.Fatalf("tail without --spool exited %d, want 2", code)
	}
	if code := run([]string{"helper", "tail"}, &out); code != 2 {
		t.Fatalf("helper tail without --spool exited %d, want 2", code)
	}

	// Start tailing and then spool a fresh event via `helper observe`.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var tailMu sync.Mutex
	var tailOut bytes.Buffer
	lineCh := make(chan string, 4)
	tailWriter := &lineNotifyWriter{
		mu:  &tailMu,
		buf: &tailOut,
		onLine: func(line string) {
			select {
			case lineCh <- line:
			default:
			}
		},
	}

	tailDone := make(chan int, 1)
	go func() {
		var tailErr bytes.Buffer
		tailDone <- runHelperTailIO(ctx, []string{"--spool", spool, "--interval", "15ms"}, tailWriter, &tailErr)
	}()

	// Let tail record initial cursor before writing the live event.
	time.Sleep(40 * time.Millisecond)

	liveHook := `{"hook_event_name":"UserPromptSubmit","session_id":"thread-live","turn_id":"turn-live","prompt":"secret"}`
	withReplacedStdin(t, []byte(liveHook), func() {
		out.Reset()
		if code := run([]string{"helper", "observe", "--spool", spool}, &out); code != 0 || out.Len() != 0 {
			t.Fatalf("astrorderctl helper observe exited %d out=%q", code, out.String())
		}
	})

	var received string
	select {
	case received = <-lineCh:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatalf("timed out waiting for tail output; captured=%q", tailOut.String())
	}

	cancel()
	select {
	case code := <-tailDone:
		if code != 0 {
			t.Fatalf("tail exited %d after context cancel, want 0", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tail did not stop after context cancel")
	}

	if strings.Contains(received, "secret") {
		t.Fatalf("tail leaked prompt text: %s", received)
	}
	var obs observe.Observation
	if err := json.Unmarshal([]byte(received), &obs); err != nil {
		t.Fatalf("decode tail JSON line %q: %v", received, err)
	}
	if obs.Event != "UserPromptSubmit" || obs.SessionID != "thread-live" || obs.TurnID != "turn-live" {
		t.Fatalf("unexpected tailed observation: %+v", obs)
	}
}

func TestHelperStdioProtocolOneAndDispatch(t *testing.T) {
	root := t.TempDir()
	samplePath := filepath.Join(root, "hello.txt")
	wantContent := []byte("astrorderctl-stdio-payload\n")
	if err := os.WriteFile(samplePath, wantContent, 0o600); err != nil {
		t.Fatal(err)
	}

	makeReadReq := func() []byte {
		reqPayload, _ := json.Marshal(map[string]any{"path": samplePath})
		scopeData, _ := json.Marshal(map[string]any{
			"workspace":     root,
			"allowed_roots": []string{root},
			"request":       json.RawMessage(reqPayload),
		})
		req := targetfs.Request{
			Version: targetfs.ProtocolVersion,
			Action:  "read",
			Data:    scopeData,
		}
		raw, _ := json.Marshal(req)
		return append(raw, '\n')
	}

	decode := func(raw []byte) (targetfs.Response, []byte) {
		t.Helper()
		reader := bufio.NewReader(bytes.NewReader(raw))
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read response header: %v (raw=%q)", err, string(raw))
		}
		var resp targetfs.Response
		if err := json.Unmarshal(bytes.TrimSpace(line), &resp); err != nil {
			t.Fatalf("unmarshal response header %q: %v", string(line), err)
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read response body: %v", err)
		}
		return resp, body
	}

	// 1. Direct `astrorderctl --stdio --protocol 1` through run().
	var out bytes.Buffer
	withReplacedStdin(t, makeReadReq(), func() {
		if code := run([]string{"--stdio", "--protocol", "1"}, &out); code != 0 {
			t.Fatalf("astrorderctl --stdio --protocol 1 exited %d", code)
		}
	})
	resp, body := decode(out.Bytes())
	if !resp.OK || resp.PayloadSize != int64(len(wantContent)) || !bytes.Equal(body, wantContent) {
		t.Fatalf("--stdio response=%+v body=%q, want ok and %q", resp, string(body), string(wantContent))
	}

	// 2. Dispatched `astrorderctl helper --stdio --protocol 1` through run().
	out.Reset()
	withReplacedStdin(t, makeReadReq(), func() {
		if code := run([]string{"helper", "--stdio", "--protocol", "1"}, &out); code != 0 {
			t.Fatalf("astrorderctl helper --stdio --protocol 1 exited %d", code)
		}
	})
	resp, body = decode(out.Bytes())
	if !resp.OK || !bytes.Equal(body, wantContent) {
		t.Fatalf("helper --stdio response=%+v body=%q", resp, string(body))
	}

	// 3. Error codes and stderr messages match astrorder-helper exactly.
	var errOut bytes.Buffer
	out.Reset()
	if code := runHelperStdioIO(context.Background(), nil, bytes.NewReader(nil), &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "astrorder-helper: --stdio is required") {
		t.Fatalf("missing --stdio: code=%d stderr=%q", code, errOut.String())
	}

	errOut.Reset()
	out.Reset()
	if code := runHelperStdioIO(context.Background(), []string{"--stdio", "--protocol", "99"}, bytes.NewReader(nil), &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "protocol 99 is unsupported") {
		t.Fatalf("wrong protocol: code=%d stderr=%q", code, errOut.String())
	}
}

func TestHelperInstallHooks(t *testing.T) {
	codexHome := t.TempDir()
	spool := filepath.Join(codexHome, "astrorder-observer", "events")
	hooksPath := filepath.Join(codexHome, "astrorder-observer", "marketplace", "plugins", "astrorder", "hooks", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooksPath), 0o755); err != nil {
		t.Fatal(err)
	}
	hooksDoc := map[string]any{
		"hooks": map[string]any{
			"Stop": []any{
				map[string]any{
					"hooks": []any{
						map[string]any{
							"type":          "command",
							"command":       "old-helper observe --spool /old",
							"statusMessage": observe.HookMarker,
						},
					},
				},
			},
		},
	}
	raw, _ := json.MarshalIndent(hooksDoc, "", "  ")
	if err := os.WriteFile(hooksPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Invalid flag exits 2.
	var out bytes.Buffer
	if code := run([]string{"install-hooks", "--bad-flag"}, &out); code != 2 {
		t.Fatalf("install-hooks bad flag exited %d, want 2", code)
	}

	// First run via `astrorderctl install-hooks --no-trust` rewrites the hook.
	out.Reset()
	code := run([]string{"install-hooks", "--codex-home", codexHome, "--spool", spool, "--no-trust"}, &out)
	if code != 0 {
		t.Fatalf("install-hooks exited %d: %s", code, out.String())
	}
	var res observe.InstallResult
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &res); err != nil {
		t.Fatalf("decode install-hooks json %q: %v", out.String(), err)
	}
	if !res.OK || res.Rewrite.Files != 1 || res.Rewrite.Handlers != 1 || !strings.Contains(res.Command, " observe --spool ") {
		t.Fatalf("unexpected first install-hooks result: %+v", res)
	}

	// Second run via `astrorderctl helper install-hooks --no-trust` is idempotent.
	out.Reset()
	code = run([]string{"helper", "install-hooks", "--codex-home", codexHome, "--spool", spool, "--no-trust"}, &out)
	if code != 0 {
		t.Fatalf("helper install-hooks exited %d: %s", code, out.String())
	}
	var res2 observe.InstallResult
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &res2); err != nil {
		t.Fatalf("decode second install-hooks json %q: %v", out.String(), err)
	}
	if !res2.OK || res2.Rewrite.Files != 0 || res2.Rewrite.Handlers != 0 || res2.Command != res.Command {
		t.Fatalf("unexpected idempotent install-hooks result: %+v", res2)
	}
}

type lineNotifyWriter struct {
	mu      *sync.Mutex
	buf     *bytes.Buffer
	pending strings.Builder
	onLine  func(string)
}

func (w *lineNotifyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	w.pending.Write(p)
	for {
		s := w.pending.String()
		idx := strings.IndexByte(s, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimSpace(s[:idx])
		rest := s[idx+1:]
		w.pending.Reset()
		w.pending.WriteString(rest)
		if line != "" && w.onLine != nil {
			w.onLine(line)
		}
	}
	return n, err
}
