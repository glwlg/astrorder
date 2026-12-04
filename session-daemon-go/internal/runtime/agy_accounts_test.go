package runtime

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

type agySwitchTestAdapter struct {
	restartScopeAdapter
	steps       []string
	stopErr     error
	duringApply func()
}

func (a *agySwitchTestAdapter) Query(_ context.Context, request Request) (map[string]any, error) {
	method := request.Fields["method"].(string)
	a.steps = append(a.steps, method)
	if method == "account.vault.check" {
		return map[string]any{"ready": true}, nil
	}
	if method == "account.vault.apply" && a.duringApply != nil {
		a.duringApply()
	}
	return map[string]any{"account_id": "next"}, nil
}

func (a *agySwitchTestAdapter) ForceShutdown(context.Context) ([]string, error) {
	a.steps = append(a.steps, "stop")
	return nil, a.stopErr
}

func TestAgySwitchRequiresConfirmedStopAndKeepsAdmissionClosed(t *testing.T) {
	ctx := context.Background()
	registry := NewRegistry()
	adapter := &agySwitchTestAdapter{stopErr: errors.New("stop unconfirmed")}
	registry.Register("antigravity", adapter)
	request := Request{AgentType: "antigravity", Action: "agy.account", Fields: map[string]any{"method": "account.switch"}}
	if _, _, err := registry.SwitchAgyAccount(ctx, request, "", true); err == nil {
		t.Fatal("switch succeeded without a confirmed stop")
	}
	if !slices.Equal(adapter.steps, []string{"account.vault.check", "stop"}) {
		t.Fatalf("unexpected sequence: %v", adapter.steps)
	}
	adapter.stopErr = nil
	adapter.steps = nil
	adapter.duringApply = func() {
		if _, err := registry.Spawn(ctx, Request{AgentType: "antigravity", SessionID: "concurrent"}); !errors.Is(err, ErrRuntimeBusy) {
			t.Fatalf("spawn during token replacement returned %v", err)
		}
	}
	result, _, err := registry.SwitchAgyAccount(ctx, request, "", true)
	if err != nil || result["account_id"] != "next" {
		t.Fatalf("switch returned %v, %v", result, err)
	}
	if !slices.Equal(adapter.steps, []string{"account.vault.check", "stop", "account.vault.apply"}) {
		t.Fatalf("unexpected sequence: %v", adapter.steps)
	}
}

type multiAgySwitchTestAdapter struct {
	mu           sync.Mutex
	steps        []string
	onQuery      func(ctx context.Context, connID, method string) (map[string]any, error)
	disconnected []string
}

func (a *multiAgySwitchTestAdapter) Create(_ context.Context, r Request) (Result, error) {
	return Result{SessionID: r.SessionID, Status: "idle"}, nil
}

func (a *multiAgySwitchTestAdapter) Spawn(_ context.Context, r Request) (Result, error) {
	return Result{SessionID: r.SessionID, Status: "idle"}, nil
}

func (a *multiAgySwitchTestAdapter) Query(ctx context.Context, request Request) (map[string]any, error) {
	method, _ := request.Fields["method"].(string)
	connID := requestConnectionID(request)
	if a.onQuery != nil {
		if res, err := a.onQuery(ctx, connID, method); res != nil || err != nil {
			return res, err
		}
	}
	a.mu.Lock()
	a.steps = append(a.steps, connID+":"+method)
	a.mu.Unlock()
	if method == "account.vault.check" {
		return map[string]any{"ready": true}, nil
	}
	return map[string]any{"account_id": "next"}, nil
}

func (a *multiAgySwitchTestAdapter) SessionsForConnection(string) []string { return nil }

func (a *multiAgySwitchTestAdapter) DisconnectConnection(_ context.Context, connID string) ([]string, error) {
	a.mu.Lock()
	a.disconnected = append(a.disconnected, connID)
	a.steps = append(a.steps, connID+":stop")
	a.mu.Unlock()
	return nil, nil
}

func (a *multiAgySwitchTestAdapter) ForceDisconnectConnection(ctx context.Context, connID string) ([]string, error) {
	return a.DisconnectConnection(ctx, connID)
}

func TestAgySwitchPerConnectionIsolationAndDrainWait(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wslStarted := make(chan struct{})
	releaseWSL := make(chan struct{})
	debianProbeStarted := make(chan struct{})
	releaseDebianProbe := make(chan struct{})

	adapter := &multiAgySwitchTestAdapter{
		onQuery: func(_ context.Context, connID, method string) (map[string]any, error) {
			if connID == "conn-wsl" && method == "quota.read" {
				close(wslStarted)
				<-releaseWSL
				return map[string]any{"ok": true}, nil
			}
			if connID == "conn-debian" && method == "quota.read" {
				close(debianProbeStarted)
				<-releaseDebianProbe
				return map[string]any{"ok": true}, nil
			}
			return nil, nil
		},
	}

	registry := NewRegistry()
	registry.disconnectDrainTimeout = 2 * time.Second
	registry.Register("antigravity-ssh", adapter)

	// 1. Start a long-running query on WSL; switching Debian must NOT be blocked by WSL!
	wslDone := make(chan error, 1)
	go func() {
		_, err := registry.Query(ctx, Request{
			AgentType: "antigravity-ssh",
			Fields:    map[string]any{"method": "quota.read", "params": map[string]any{"connection_id": "conn-wsl"}},
		})
		wslDone <- err
	}()
	<-wslStarted

	debianSwitchReq := Request{
		AgentType: "antigravity-ssh",
		Action:    "agy.account",
		Fields:    map[string]any{"method": "account.switch", "params": map[string]any{"connection_id": "conn-debian"}},
	}
	res, _, err := registry.SwitchAgyAccount(ctx, debianSwitchReq, "conn-debian", true)
	if err != nil || res["account_id"] != "next" {
		t.Fatalf("Debian switch should succeed while WSL query is running, got res=%v err=%v", res, err)
	}
	close(releaseWSL)
	if err := <-wslDone; err != nil {
		t.Fatalf("WSL query failed: %v", err)
	}

	// 2. Start a transient probe on Debian itself; switching Debian must close admission
	// for Debian, wait for the probe to drain, allow WSL queries concurrently, and then succeed.
	debianProbeDone := make(chan error, 1)
	go func() {
		_, err := registry.Query(ctx, Request{
			AgentType: "antigravity-ssh",
			Fields:    map[string]any{"method": "quota.read", "params": map[string]any{"connection_id": "conn-debian"}},
		})
		debianProbeDone <- err
	}()
	<-debianProbeStarted

	switchDone := make(chan error, 1)
	go func() {
		_, _, err := registry.SwitchAgyAccount(ctx, debianSwitchReq, "conn-debian", true)
		switchDone <- err
	}()

	// Wait until Debian's maintenance gate is claimed.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		registry.mu.RLock()
		gated := registry.connReloading[connScopeKey("antigravity-ssh", "conn-debian")]
		registry.mu.RUnlock()
		if gated {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// New work on Debian is rejected while draining, whereas unrelated WSL work is still admitted.
	if _, err := registry.Query(ctx, Request{
		AgentType: "antigravity-ssh",
		Fields:    map[string]any{"method": "account.vault.state", "params": map[string]any{"connection_id": "conn-debian"}},
	}); !errors.Is(err, ErrRuntimeBusy) {
		t.Fatalf("expected ErrRuntimeBusy for new Debian query during switch drain, got %v", err)
	}
	if _, err := registry.Query(ctx, Request{
		AgentType: "antigravity-ssh",
		Fields:    map[string]any{"method": "account.vault.state", "params": map[string]any{"connection_id": "conn-wsl"}},
	}); err != nil {
		t.Fatalf("unrelated WSL query should stay admitted while Debian drains, got %v", err)
	}

	// Release the in-flight Debian probe; switch must drain and succeed cleanly.
	close(releaseDebianProbe)
	if err := <-debianProbeDone; err != nil {
		t.Fatalf("Debian probe failed: %v", err)
	}
	if err := <-switchDone; err != nil {
		t.Fatalf("Debian switch failed after probe drained: %v", err)
	}
	if registry.inflight != 0 || registry.operations["antigravity-ssh"] != 0 {
		t.Fatalf("registry counters leaked: inflight=%d ops=%d", registry.inflight, registry.operations["antigravity-ssh"])
	}
}
