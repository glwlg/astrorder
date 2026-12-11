package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestHelperLlamaServer acts as a lightweight fake llama-server subprocess for lifecycle tests.
// It binds to the --port argument, serves /health (200) and /v1/chat/completions, and appends
// each completion request payload to FAKE_LLAMA_CAPTURE_FILE when set.
func TestHelperLlamaServer(t *testing.T) {
	if os.Getenv("GO_WANT_FAKE_LLAMA_SERVER") != "1" {
		return
	}
	port := os.Getenv("FAKE_LLAMA_PORT")
	if port == "" {
		os.Exit(2)
	}
	captureFile := os.Getenv("FAKE_LLAMA_CAPTURE_FILE")

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if captureFile != "" {
			f, err := os.OpenFile(captureFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
			if err == nil {
				_, _ = f.Write(append(body, '\n'))
				_ = f.Close()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"content": "language Chinese<asr_text>本地语音唤醒成功",
					},
				},
			},
		})
	})

	srv := &http.Server{
		Addr:    "127.0.0.1:" + port,
		Handler: mux,
	}
	if err := srv.ListenAndServe(); err != nil {
		os.Exit(0)
	}
	os.Exit(0)
}

func prepareFakeR2T2Resources(t *testing.T, resDir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(resDir, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(resDir, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe := "llama-server"
	if os.PathSeparator == '\\' {
		exe = "llama-server.exe"
	}
	if err := os.WriteFile(filepath.Join(resDir, "runtime", exe), []byte("fake-exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "runtime", runtimeVersionFile), []byte(RuntimeVersion), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "models", ModelName), []byte("fake-model"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "models", MMProjName), []byte("fake-mmproj"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func extractArgValue(args []string, flag string) (string, bool) {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag {
			return args[i+1], true
		}
	}
	return "", false
}

func TestLocalPluginDisablesRAMCacheAndPromptCache(t *testing.T) {
	resDir := t.TempDir()
	prepareFakeR2T2Resources(t, resDir)
	captureFile := filepath.Join(t.TempDir(), "captured_requests.jsonl")

	var argsMu sync.Mutex
	var launchedArgs [][]string

	factory := func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		argsMu.Lock()
		launchedArgs = append(launchedArgs, append([]string(nil), args...))
		argsMu.Unlock()

		port, ok := extractArgValue(args, "--port")
		if !ok {
			return nil, fmt.Errorf("missing --port arg in %v", args)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperLlamaServer$")
		cmd.Env = append(os.Environ(),
			"GO_WANT_FAKE_LLAMA_SERVER=1",
			"FAKE_LLAMA_PORT="+port,
			"FAKE_LLAMA_CAPTURE_FILE="+captureFile,
		)
		return cmd, nil
	}

	svc, err := NewService(Options{
		Authorizer:     testAuthenticator(),
		ResourceDir:    resDir,
		ProcessFactory: factory,
		IdleTimeout:    -1, // disable sleep for this focused assertion
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = svc.Close(ctx)
	}()

	if err := svc.plugin.Enable(true, false); err != nil {
		t.Fatalf("Enable(wait=true): %v", err)
	}

	argsMu.Lock()
	if len(launchedArgs) != 1 {
		argsMu.Unlock()
		t.Fatalf("expected 1 launch, got %d", len(launchedArgs))
	}
	gotArgs := launchedArgs[0]
	argsMu.Unlock()

	cacheRAM, ok := extractArgValue(gotArgs, "--cache-ram")
	if !ok || cacheRAM != "0" {
		t.Fatalf("expected --cache-ram 0 in launch args, got %v", gotArgs)
	}

	text, err := svc.plugin.TranscribeAudio(context.Background(), []byte("RIFFfakeWAVE"), "wav")
	if err != nil {
		t.Fatalf("TranscribeAudio: %v", err)
	}
	if text != "本地语音唤醒成功" {
		t.Fatalf("unexpected transcription: %q", text)
	}

	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read capture file: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	cachePrompt, exists := payload["cache_prompt"]
	if !exists || cachePrompt != false {
		t.Fatalf("expected payload cache_prompt=false, got %v (exists=%v)", cachePrompt, exists)
	}
}

func TestLocalPluginIdleSleepAndTransparentWake(t *testing.T) {
	resDir := t.TempDir()
	prepareFakeR2T2Resources(t, resDir)

	var spawnCount atomic.Int32
	factory := func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		spawnCount.Add(1)
		port, ok := extractArgValue(args, "--port")
		if !ok {
			return nil, fmt.Errorf("missing --port arg in %v", args)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperLlamaServer$")
		cmd.Env = append(os.Environ(),
			"GO_WANT_FAKE_LLAMA_SERVER=1",
			"FAKE_LLAMA_PORT="+port,
		)
		return cmd, nil
	}

	svc, err := NewService(Options{
		Authorizer:     testAuthenticator(),
		ResourceDir:    resDir,
		ProcessFactory: factory,
		IdleTimeout:    150 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = svc.Close(ctx)
	}()

	// 1. Start plugin and verify running
	if err := svc.plugin.Enable(true, false); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if got := spawnCount.Load(); got != 1 {
		t.Fatalf("expected spawnCount=1, got %d", got)
	}

	// 2. Hold activity guard longer than IdleTimeout -> must NOT sleep while active
	release := svc.plugin.BeginActivity()
	time.Sleep(300 * time.Millisecond)
	status := svc.plugin.Status()
	activePID, _ := status["pid"].(*int)
	if status["sleeping"] != false || activePID == nil || status["state"] != "running" {
		t.Fatalf("plugin must not sleep while activity is active, got status=%+v", status)
	}
	release()

	// 3. Wait for idle sleep
	waitUntilSleeping := func() {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			st := svc.plugin.Status()
			if st["sleeping"] == true {
				pidPtr, _ := st["pid"].(*int)
				if st["state"] != "running" || st["enabled"] != true || pidPtr != nil {
					t.Fatalf("unexpected sleeping status: %+v", st)
				}
				if !svc.plugin.IsRunning() {
					t.Fatalf("expected IsRunning()=true while enabled & sleeping")
				}
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for idle sleep; last status=%+v", svc.plugin.Status())
	}
	waitUntilSleeping()

	// 4. TranscribeAudio transparently wakes llama-server
	text, err := svc.plugin.TranscribeAudio(context.Background(), []byte("RIFFfakeWAVE"), "wav")
	if err != nil {
		t.Fatalf("TranscribeAudio wake failed: %v", err)
	}
	if text != "本地语音唤醒成功" {
		t.Fatalf("unexpected wake transcript: %q", text)
	}
	if got := spawnCount.Load(); got != 2 {
		t.Fatalf("expected spawnCount=2 after TranscribeAudio wake, got %d", got)
	}
	if st := svc.plugin.Status(); st["sleeping"] != false || func() bool { p, _ := st["pid"].(*int); return p == nil }() {
		t.Fatalf("expected active running status after wake, got %+v", st)
	}

	// 5. Wait for second idle sleep, then verify WebSocket local-stream transparently wakes it
	waitUntilSleeping()

	httpSrv := httptest.NewServer(svc.Handler())
	defer httpSrv.Close()

	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/v1/audio/local-stream?token=test-secret"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.CloseNow()

	_, readyBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read ready after wake: %v", err)
	}
	var readyMsg map[string]any
	_ = json.Unmarshal(readyBytes, &readyMsg)
	if readyMsg["type"] != "ready" {
		t.Fatalf("expected ready message after wake, got %+v", readyMsg)
	}
	if got := spawnCount.Load(); got != 3 {
		t.Fatalf("expected spawnCount=3 after WebSocket wake, got %d", got)
	}

	// Stream 1s PCM and stop
	if err := conn.Write(ctx, websocket.MessageBinary, make([]byte, 32000)); err != nil {
		t.Fatalf("write pcm: %v", err)
	}
	_, trBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	var trMsg map[string]any
	_ = json.Unmarshal(trBytes, &trMsg)
	if trMsg["type"] != "transcript" || trMsg["text"] != "本地语音唤醒成功" {
		t.Fatalf("unexpected transcript msg: %+v", trMsg)
	}

	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"stop"}`)); err != nil {
		t.Fatalf("write stop: %v", err)
	}
	_, doneBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read done: %v", err)
	}
	var doneMsg map[string]any
	_ = json.Unmarshal(doneBytes, &doneMsg)
	if doneMsg["type"] != "done" || doneMsg["text"] != "本地语音唤醒成功" {
		t.Fatalf("unexpected done msg: %+v", doneMsg)
	}
}

func TestResolveIdleTimeoutAndLogRotation(t *testing.T) {
	t.Setenv("ASTRORDER_R2T2_IDLE_TIMEOUT", "")
	if got := resolveIdleTimeout(0); got != DefaultIdleTimeout {
		t.Fatalf("expected DefaultIdleTimeout, got %v", got)
	}
	if got := resolveIdleTimeout(-1); got != 0 {
		t.Fatalf("expected disabled timeout for negative option, got %v", got)
	}
	if got := resolveIdleTimeout(5 * time.Minute); got != 5*time.Minute {
		t.Fatalf("expected explicit 5m, got %v", got)
	}

	t.Setenv("ASTRORDER_R2T2_IDLE_TIMEOUT", "15m")
	if got := resolveIdleTimeout(0); got != 15*time.Minute {
		t.Fatalf("expected env 15m, got %v", got)
	}
	t.Setenv("ASTRORDER_R2T2_IDLE_TIMEOUT", "off")
	if got := resolveIdleTimeout(0); got != 0 {
		t.Fatalf("expected env off to disable timeout, got %v", got)
	}

	logPath := filepath.Join(t.TempDir(), "llama-server.log")
	big := make([]byte, maxServerLogBytes+16)
	if err := os.WriteFile(logPath, big, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := openServerLog(logPath)
	if err != nil {
		t.Fatalf("openServerLog: %v", err)
	}
	_, _ = f.WriteString("fresh\n")
	_ = f.Close()

	if info, err := os.Stat(logPath); err != nil || info.Size() >= maxServerLogBytes {
		t.Fatalf("expected rotated fresh log, err=%v size=%v", err, info)
	}
	if info, err := os.Stat(logPath + ".old"); err != nil || info.Size() != int64(len(big)) {
		t.Fatalf("expected .old rotated backup, err=%v size=%v", err, info)
	}
}
