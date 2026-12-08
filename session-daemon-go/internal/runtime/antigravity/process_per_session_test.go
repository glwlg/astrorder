package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
	sshtrans "astrorder.dev/session-daemon/internal/transport/ssh"
)

type fakeAgyStderrSSHSession struct {
	*fakeAgySSHSession
	stderr []byte
}

func (f *fakeAgyStderrSSHSession) Stderr() []byte {
	return append([]byte(nil), f.stderr...)
}

func TestBuildACPStartArgsAndCleanACPArgs(t *testing.T) {
	if got := cleanACPArgs(nil); !reflect.DeepEqual(got, []string{"acp"}) {
		t.Fatalf("cleanACPArgs(nil) = %v, want [acp]", got)
	}
	if got := buildACPStartArgs(nil, true); !reflect.DeepEqual(got, []string{"acp", "--process-per-session"}) {
		t.Fatalf("buildACPStartArgs(nil, true) = %v", got)
	}
	if got := buildACPStartArgs([]string{"--profile", "work", "acp"}, true); !reflect.DeepEqual(got, []string{"--profile", "work", "acp", "--process-per-session"}) {
		t.Fatalf("buildACPStartArgs(prefix, true) = %v", got)
	}
	if got := cleanACPArgs([]string{"--profile", "work", "acp", "--process-per-session"}); !reflect.DeepEqual(got, []string{"--profile", "work", "acp"}) {
		t.Fatalf("cleanACPArgs should strip --process-per-session for non-ACP subcommands, got %v", got)
	}
	if got := buildACPStartArgs([]string{"--profile", "work", "acp", "--process-per-session"}, true); !reflect.DeepEqual(got, []string{"--profile", "work", "acp", "--process-per-session"}) {
		t.Fatalf("buildACPStartArgs should not duplicate --process-per-session, got %v", got)
	}

	if enabled, explicit := explicitPerSessionOption([]string{"acp", "--process-per-session=false"}); !explicit || enabled {
		t.Fatalf("expected explicit opt-out, got enabled=%v explicit=%v", enabled, explicit)
	}
	if enabled, explicit := explicitPerSessionOption([]string{"acp", "--process-per-session"}); !explicit || !enabled {
		t.Fatalf("expected explicit opt-in, got enabled=%v explicit=%v", enabled, explicit)
	}
	if _, explicit := explicitPerSessionOption([]string{"acp"}); explicit {
		t.Fatalf("expected non-explicit option for plain acp")
	}
}

func TestEnsureClientFallsBackWhenProcessPerSessionUnsupportedOverSSH(t *testing.T) {
	var (
		mu              sync.Mutex
		seenArgs        [][]string
		supportIsolated atomic.Bool
	)
	const sid = "11111111-1111-4111-8111-111111111111"

	starter := func(_ context.Context, spec sshtrans.CommandSpec) (SSHSession, error) {
		mu.Lock()
		seenArgs = append(seenArgs, append([]string(nil), spec.Args...))
		mu.Unlock()

		hasFlag := slices.Contains(spec.Args, "--process-per-session")
		if hasFlag && !supportIsolated.Load() {
			base := newFakeAgySSHSession()
			fake := &fakeAgyStderrSSHSession{
				fakeAgySSHSession: base,
				stderr:            []byte("Usage: agy acp [flags]\nError: flags provided but not defined: -process-per-session\n"),
			}
			go func() {
				_ = fake.stdinR.Close()
				fake.finishRemote(1)
			}()
			return fake, nil
		}

		fake := newFakeAgySSHSession()
		go func() {
			serveMockACP(fake.stdinR, fake.stdoutW, sid, false)
			fake.finishRemote(0)
		}()
		return fake, nil
	}

	ad := NewWithSSH(Config{
		Executable:   "/usr/local/bin/agy",
		Workspace:    "/work",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-legacy",
	}, starter, nil)
	defer ad.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. First create tries --process-per-session, detects unsupported flag, and falls back to plain acp.
	if _, err := ad.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work/proj-a"}}); err != nil {
		t.Fatalf("Create with legacy agy fallback failed: %v", err)
	}
	if !ad.perSessionUnsupported {
		t.Fatalf("expected perSessionUnsupported to be latched after fallback")
	}

	mu.Lock()
	if len(seenArgs) != 2 ||
		!reflect.DeepEqual(seenArgs[0], []string{"acp", "--process-per-session"}) ||
		!reflect.DeepEqual(seenArgs[1], []string{"acp"}) {
		mu.Unlock()
		t.Fatalf("unexpected startup attempts on legacy binary: %v", seenArgs)
	}
	mu.Unlock()

	// 2. Simulate CLI upgrade + environment Shutdown: perSessionUnsupported resets and re-enables isolation.
	if _, err := ad.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if ad.perSessionUnsupported {
		t.Fatalf("expected perSessionUnsupported to reset on Shutdown")
	}
	supportIsolated.Store(true)

	if _, err := ad.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work/proj-b"}}); err != nil {
		t.Fatalf("Create after upgrade failed: %v", err)
	}
	mu.Lock()
	last := seenArgs[len(seenArgs)-1]
	mu.Unlock()
	if !reflect.DeepEqual(last, []string{"acp", "--process-per-session"}) {
		t.Fatalf("expected --process-per-session after Shutdown + upgrade, got %v", last)
	}
}

func TestEnsureClientRespectsExplicitDisableAndDoesNotRetrySSHConnectErrors(t *testing.T) {
	// Explicit opt-out via --process-per-session=false.
	var seen [][]string
	starter := func(_ context.Context, spec sshtrans.CommandSpec) (SSHSession, error) {
		seen = append(seen, append([]string(nil), spec.Args...))
		fake := newFakeAgySSHSession()
		go func() {
			serveMockACP(fake.stdinR, fake.stdoutW, "22222222-2222-4222-8222-222222222222", false)
			fake.finishRemote(0)
		}()
		return fake, nil
	}
	ad := NewWithSSH(Config{
		Executable:   "/usr/local/bin/agy",
		Arguments:    []string{"acp", "--process-per-session=false"},
		Workspace:    "/",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-optout",
	}, starter, nil)
	defer ad.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := ad.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/proj"}}); err != nil {
		t.Fatalf("Create with opt-out failed: %v", err)
	}
	if len(seen) != 1 || !reflect.DeepEqual(seen[0], []string{"acp"}) {
		t.Fatalf("expected single plain acp launch on opt-out, got %v", seen)
	}

	// Non-flag SSH dial failure must NOT trigger a redundant fallback dial.
	var dialCalls int
	dialErr := errors.New("ssh: connection refused")
	adFail := NewWithSSH(Config{
		Executable:   "/usr/local/bin/agy",
		Workspace:    "/",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-dialfail",
	}, func(_ context.Context, _ sshtrans.CommandSpec) (SSHSession, error) {
		dialCalls++
		return nil, dialErr
	}, nil)
	defer adFail.Close()

	if _, err := adFail.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/proj"}}); err == nil {
		t.Fatalf("expected SSH dial failure")
	}
	if dialCalls != 1 {
		t.Fatalf("expected 1 SSH dial attempt on connection error, got %d", dialCalls)
	}
	if adFail.perSessionUnsupported {
		t.Fatalf("connection error must not latch perSessionUnsupported")
	}
}

func TestEnsureClientLocalLegacyFallbackAndModelsStrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture test runs on POSIX")
	}
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(tmp, "invocations.log")
	bin := filepath.Join(tmp, "agy-legacy")
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
if [ "$1" = "models" ]; then
  printf 'gemini-test\tTest Gemini\n'
  exit 0
fi
for arg in "$@"; do
  if [ "$arg" = "--process-per-session" ]; then
    printf 'Error: flags provided but not defined: -process-per-session\n' >&2
    exit 1
  fi
done
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"close":{},"resume":{}}}}}\n'
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"33333333-3333-4333-8333-333333333333"}}\n'
      ;;
    *'"method":"session/close"'*)
      printf '{"jsonrpc":"2.0","id":3,"result":{}}\n'
      ;;
  esac
done
`, logFile)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ad := New(Config{
		Executable: bin,
		Arguments:  []string{"acp", "--process-per-session"},
		Workspace:  ws,
		Allowed:    []string{ws},
	})
	defer ad.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Models discovery must strip --process-per-session and pass plain "models".
	models, err := ad.models(ctx)
	if err != nil || len(models) != 1 {
		t.Fatalf("models discovery failed: items=%v err=%v", models, err)
	}

	// Explicit --process-per-session was configured, so make a separate default-config adapter for auto-fallback.
	adDefault := New(Config{
		Executable: bin,
		Workspace:  ws,
		Allowed:    []string{ws},
	})
	defer adDefault.Close()

	res, err := adDefault.Create(ctx, core.Request{Fields: map[string]any{"cwd": ws}})
	if err != nil {
		t.Fatalf("local legacy Create fallback failed: %v", err)
	}
	if res.SessionID != "33333333-3333-4333-8333-333333333333" {
		t.Fatalf("unexpected session id: %q", res.SessionID)
	}
	if !adDefault.perSessionUnsupported {
		t.Fatalf("expected local fallback to latch perSessionUnsupported")
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	want := []string{"models", "acp --process-per-session", "acp"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("invocations = %v, want %v", lines, want)
	}
}

func TestIsStaleWorkerBinaryError(t *testing.T) {
	positive := []string{
		"Failed to start a Antigravity process for the session: starting worker: fork/exec /home/luwei/.local/bin/agy.1796454506289821638.old: no such file or directory",
		"Antigravity ACP error (-32603): starting worker: fork/exec /usr/local/bin/agy (deleted): no such file or directory",
		"starting worker: CreateProcess C:\\bin\\agy.old.exe: The system cannot find the file specified.",
	}
	for _, msg := range positive {
		if !isStaleWorkerBinaryError(errors.New(msg)) {
			t.Fatalf("expected stale worker binary match for %q", msg)
		}
	}
	negative := []string{
		"Authentication required",
		"Antigravity ACP error (-32002): session not found",
		"Antigravity workspace is outside allowlist",
		"context deadline exceeded",
	}
	for _, msg := range negative {
		if isStaleWorkerBinaryError(errors.New(msg)) {
			t.Fatalf("unexpected stale worker binary match for %q", msg)
		}
	}
}

func serveMockStaleOnSelfUpdateACP(r io.Reader, w io.Writer, defaultSID string, staleAfterSelfUpdate *atomic.Bool, isStaleInstance bool) {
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
		case "session/new", "session/resume":
			if isStaleInstance && staleAfterSelfUpdate.Load() {
				sendJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      rawID,
					"error": map[string]any{
						"code":    -32603,
						"message": "Failed to start a Antigravity process for the session: starting worker: fork/exec /home/luwei/.local/bin/agy.1796454506289821638.old: no such file or directory",
					},
				})
				continue
			}
			sid := str(params, "sessionId")
			if sid == "" {
				sid = defaultSID
			}
			sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  map[string]any{"sessionId": sid},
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

func TestStaleRouterAutoRotatesWithoutInterruptingExistingSessions(t *testing.T) {
	const (
		sessA = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		sessB = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		sessC = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	)

	var (
		starts       atomic.Int32
		selfUpdated  atomic.Bool
		router1Done  = make(chan struct{})
		router1Close sync.Once
	)

	starter := func(_ context.Context, spec sshtrans.CommandSpec) (SSHSession, error) {
		n := starts.Add(1)
		fake := newFakeAgySSHSession()
		defaultID := sessA
		if n >= 2 {
			defaultID = sessC
		}
		go func() {
			serveMockStaleOnSelfUpdateACP(fake.stdinR, fake.stdoutW, defaultID, &selfUpdated, n == 1)
			fake.finishRemote(0)
			if n == 1 {
				router1Close.Do(func() { close(router1Done) })
			}
		}()
		return fake, nil
	}

	helper := func(_ context.Context, payload map[string]any) (map[string]any, error) {
		return map[string]any{"desktop_only": false, "active": false}, nil
	}

	ad := NewWithSSH(Config{
		Executable:   "/home/luwei/.local/bin/agy",
		Workspace:    "/",
		Allowed:      []string{"/"},
		ConnectionID: "ssh-selfupdate",
	}, starter, helper)
	defer ad.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Open Session A on Router #1 before agy self-updates.
	if _, err := ad.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work/proj-a"}}); err != nil {
		t.Fatalf("Create sessA failed: %v", err)
	}
	if starts.Load() != 1 {
		t.Fatalf("expected 1 router launch, got %d", starts.Load())
	}

	// 2. Simulate agy auto-updating on disk so Router #1 cannot fork new workers.
	selfUpdated.Store(true)

	// 3. Resuming forked/unattached Session B transparently rotates to Router #2
	// without killing Router #1 (which still serves live Session A).
	resB, err := ad.Spawn(ctx, core.Request{SessionID: sessB, Fields: map[string]any{"cwd": "/work/proj-b"}})
	if err != nil {
		t.Fatalf("Spawn sessB after self-update should transparently rotate router, got err: %v", err)
	}
	if resB.SessionID != sessB {
		t.Fatalf("unexpected sessB id: %q", resB.SessionID)
	}
	if starts.Load() != 2 {
		t.Fatalf("expected 2 router launches after rotation, got %d", starts.Load())
	}
	select {
	case <-router1Done:
		t.Fatal("Router #1 must stay alive while live Session A is still attached")
	default:
	}

	// 4. Subsequent Create uses Router #2 directly without spawning a 3rd router.
	resC, err := ad.Create(ctx, core.Request{Fields: map[string]any{"cwd": "/work/proj-c"}})
	if err != nil || resC.SessionID != sessC {
		t.Fatalf("Create sessC on fresh router failed: res=%+v err=%v", resC, err)
	}
	if starts.Load() != 2 {
		t.Fatalf("expected Router #2 reused for sessC, got %d launches", starts.Load())
	}

	// 5. Closing the last session on Router #1 (Session A) automatically reaps draining Router #1
	// while Session B and Session C on Router #2 remain healthy.
	if _, err := ad.Command(ctx, core.Request{SessionID: sessA, Action: "session.close"}); err != nil {
		t.Fatalf("session.close sessA failed: %v", err)
	}
	select {
	case <-router1Done:
	case <-time.After(3 * time.Second):
		t.Fatal("expected draining Router #1 to exit after its last live session closed")
	}

	// Router #2 must still cleanly close Session B.
	if _, err := ad.Command(ctx, core.Request{SessionID: sessB, Action: "session.close"}); err != nil {
		t.Fatalf("session.close sessB on Router #2 failed: %v", err)
	}
}
