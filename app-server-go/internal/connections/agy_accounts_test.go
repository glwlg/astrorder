package connections_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/connections"
	"astrorder.dev/contracts/agycredential"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *fakeDaemonService) ManageAgyAccount(ctx context.Context, req *pb.AgyAccountRequest) (*pb.AgyAccountResponse, error) {
	if err := s.checkAuth(ctx); err != nil {
		return nil, err
	}
	if s.agyAccount == nil {
		return nil, status.Error(codes.Unimplemented, "unused by test")
	}
	return s.agyAccount(req)
}

func (s *fakeDaemonService) QueryNative(ctx context.Context, req *pb.NativeQueryRequest) (*pb.NativeQueryResponse, error) {
	if err := s.checkAuth(ctx); err != nil {
		return nil, err
	}
	if s.queryNative == nil {
		return nil, status.Error(codes.Unimplemented, "unused by test")
	}
	return s.queryNative(req)
}

func TestAgyImportOnceAndApplyToTwoTargets(t *testing.T) {
	const base = "/api/v1/agy-accounts"
	credential := []byte("{\n \"token\": {\"access_token\":\"synthetic-import\"}\n}\n")
	identity, _ := agycredential.Identity(credential)
	oldIdentity, _ := agycredential.Identity([]byte(`{"token":{"access_token":"other-synthetic"}}`))
	active := map[string]string{"": oldIdentity}
	fake := &fakeDaemonService{agyAccount: func(req *pb.AgyAccountRequest) (*pb.AgyAccountResponse, error) {
		target := req.Target.GetConnectionId()
		var payload map[string]any
		switch req.Action {
		case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_STATE:
			payload = map[string]any{"identity": active[target], "quota_supported": true}
		case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_APPLY_CREDENTIAL:
			if !bytes.Equal(req.Credential, credential) {
				return nil, status.Error(codes.FailedPrecondition, "credential did not match original bytes")
			}
			if target == "remote" && req.Target.GetSsh().GetHost() != "remote.example.test" {
				return nil, status.Error(codes.FailedPrecondition, "wrong remote target")
			}
			active[target] = identity
			payload = map[string]any{"account_id": req.AccountId}
		default:
			return nil, status.Error(codes.Unimplemented, "unexpected account operation")
		}
		raw, _ := json.Marshal(payload)
		return &pb.AgyAccountResponse{Result: &pb.NativeJson{Schema: "astrorder.agy-account-vault-result.v1", Utf8Json: raw}}, nil
	}}
	h, st := setupRestoreFixture(t, fake, &recordingResolver{results: map[string]string{"antigravity": "/usr/bin/agy"}})
	request := func(method, path string, payload map[string]any, code int) string {
		t.Helper()
		raw, _ := json.Marshal(payload)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(raw)))
		if w.Code != code {
			t.Fatalf("%s %s returned %d, expected %d: %s", method, path, w.Code, code, w.Body)
		}
		if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "synthetic-import") || strings.Contains(w.Body.String(), identity) {
			t.Fatal("account API exposed credential data")
		}
		return w.Body.String()
	}
	request(http.MethodPost, base+"/import", map[string]any{"name": "导入账号", "credential": "{}"}, http.StatusUnprocessableEntity)
	if !strings.Contains(request(http.MethodGet, base, nil, http.StatusOK), `"items":[]`) {
		t.Fatal("invalid import created an account")
	}
	response := request(http.MethodPost, base+"/import", map[string]any{"name": "导入账号", "credential": string(credential)}, http.StatusOK)
	var imported struct {
		ID string `json:"account_id"`
	}
	if json.Unmarshal([]byte(response), &imported) != nil || imported.ID == "" {
		t.Fatal("import did not return an account ID")
	}
	if _, err := st.SaveSSHConnection(t.Context(), map[string]any{"id": "remote", "host": "remote.example.test", "user": "fixture"}); err != nil {
		t.Fatal(err)
	}
	for id, kind := range map[string]string{"local": "antigravity", "remote": "antigravity-ssh"} {
		if _, err := st.UpsertAgent(t.Context(), map[string]any{"id": "agy-" + id, "kind": kind, "name": "AGY", "status": "ready", "connection_id": id}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(request(http.MethodGet, base+"?environment_id=local", nil, http.StatusOK), `"current_account_id":"current"`) {
		t.Fatal("target's unsaved current login was not detected")
	}
	for _, target := range []string{"local", "remote"} {
		path := base + "?environment_id=" + target
		request(http.MethodPost, path, map[string]any{"action": "switch", "account_id": imported.ID}, http.StatusOK)
		if !strings.Contains(request(http.MethodGet, path, nil, http.StatusOK), `"current_account_id":"`+imported.ID+`"`) {
			t.Fatalf("%s did not report the imported account as current", target)
		}
	}
	if items := request(http.MethodGet, base, nil, http.StatusOK); strings.Count(items, imported.ID) != 1 {
		t.Fatal("cross-target application duplicated the saved account")
	}
}

func TestAgyQuotaQueriesActiveAccountOnlyAndRejectsInactive(t *testing.T) {
	const base = "/api/v1/agy-accounts"
	activeCred := []byte(`{"token":{"access_token":"synthetic-active-account"}}`)
	inactiveCred := []byte(`{"token":{"access_token":"synthetic-inactive-account"}}`)
	activeIdentity, _ := agycredential.Identity(activeCred)

	var stateHits atomic.Int32
	var nativeQuotaHits atomic.Int32
	var vaultQuotaHits atomic.Int32
	currentIdentity := activeIdentity

	fake := &fakeDaemonService{
		agyAccount: func(req *pb.AgyAccountRequest) (*pb.AgyAccountResponse, error) {
			switch req.Action {
			case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_STATE:
				stateHits.Add(1)
				// Even when daemon reports quota_supported=false (e.g. Windows without bwrap),
				// active-account quota via official `agy -p '/usage'` works everywhere.
				raw, _ := json.Marshal(map[string]any{"identity": currentIdentity, "quota_supported": false})
				return &pb.AgyAccountResponse{Result: &pb.NativeJson{Schema: "astrorder.agy-account-vault-result.v1", Utf8Json: raw}}, nil
			case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_QUOTA:
				vaultQuotaHits.Add(1)
				return nil, status.Error(codes.Internal, "must never call isolated ManageAgyAccount READ_QUOTA")
			default:
				return nil, status.Error(codes.Unimplemented, "unexpected")
			}
		},
		queryNative: func(req *pb.NativeQueryRequest) (*pb.NativeQueryResponse, error) {
			if _, ok := req.Query.(*pb.NativeQueryRequest_AntigravityQuotaRead); !ok {
				return nil, status.Error(codes.Unimplemented, "unexpected native query")
			}
			nativeQuotaHits.Add(1)
			raw, _ := json.Marshal(map[string]any{
				"provider":  "antigravity",
				"source":    "agy_cli_usage",
				"plan_name": "Google AI Pro",
				"tier_id":   "pro-tier",
				"as_of":     "2026-12-01T03:00:00Z",
				"groups": []map[string]any{
					{
						"name": "Gemini Models",
						"buckets": []map[string]any{
							{"id": "gemini-5h", "name": "Five Hour", "window": "5h", "remaining_fraction": 0.88, "reset_at": int64(1796099600000)},
						},
					},
				},
			})
			return &pb.NativeQueryResponse{
				Target: req.Target,
				Result: &pb.NativeJson{Schema: "astrorder.runtime.native-query-result.v1", Utf8Json: raw},
			}, nil
		},
	}

	h, st := setupRestoreFixture(t, fake, &recordingResolver{results: map[string]string{"antigravity": "/usr/bin/agy"}})
	if _, err := st.UpsertAgent(t.Context(), map[string]any{"id": "agy-local", "kind": "antigravity", "name": "AGY", "status": "ready", "connection_id": "local"}); err != nil {
		t.Fatal(err)
	}

	importAccount := func(name string, cred []byte) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": name, "credential": string(cred)})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, base+"/import", bytes.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("import %s failed: %d %s", name, w.Code, w.Body.String())
		}
		var out struct {
			AccountID string `json:"account_id"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.AccountID == "" {
			t.Fatalf("invalid import response: %s", w.Body.String())
		}
		return out.AccountID
	}

	activeID := importAccount("主力账号", activeCred)
	inactiveID := importAccount("备用账号", inactiveCred)

	// READ_STATE advertises quota_supported=true, quota_paused=false, quota_current_only=true.
	wState := httptest.NewRecorder()
	h.ServeHTTP(wState, httptest.NewRequest(http.MethodGet, base+"?environment_id=local", nil))
	if wState.Code != http.StatusOK {
		t.Fatalf("READ_STATE failed: %d %s", wState.Code, wState.Body.String())
	}
	var stateBody map[string]any
	if err := json.Unmarshal(wState.Body.Bytes(), &stateBody); err != nil {
		t.Fatal(err)
	}
	if stateBody["current_account_id"] != activeID || stateBody["quota_supported"] != true || stateBody["isolated_quota_supported"] != false || stateBody["quota_paused"] != false || stateBody["quota_current_only"] != true {
		t.Fatalf("unexpected READ_STATE payload: %s", wState.Body.String())
	}

	// Inactive account MUST be hard-rejected with 403 and ZERO daemon quota calls when not manual.
	wInactive := httptest.NewRecorder()
	h.ServeHTTP(wInactive, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id="+inactiveID, nil))
	if wInactive.Code != http.StatusForbidden || !strings.Contains(wInactive.Body.String(), "agy_current_account_only") {
		t.Fatalf("expected HTTP 403 agy_current_account_only for inactive account, got %d %s", wInactive.Code, wInactive.Body.String())
	}
	// Even with manual=1, a non-Linux target (isolated_quota_supported=false) rejects cleanly without calling daemon READ_QUOTA.
	wUnsupported := httptest.NewRecorder()
	h.ServeHTTP(wUnsupported, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id="+inactiveID+"&manual=1&fresh=1", nil))
	if wUnsupported.Code != http.StatusConflict || !strings.Contains(wUnsupported.Body.String(), "isolated_quota_unsupported") {
		t.Fatalf("expected HTTP 409 isolated_quota_unsupported on non-Linux target, got %d %s", wUnsupported.Code, wUnsupported.Body.String())
	}
	if nativeQuotaHits.Load() != 0 || vaultQuotaHits.Load() != 0 {
		t.Fatalf("expected 0 daemon quota calls for inactive account, got native=%d vault=%d", nativeQuotaHits.Load(), vaultQuotaHits.Load())
	}

	// Active account succeeds via QueryNative(AntigravityQuotaRead), never calling ManageAgyAccount(READ_QUOTA).
	wActive := httptest.NewRecorder()
	h.ServeHTTP(wActive, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id="+activeID, nil))
	if wActive.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for active account quota, got %d %s", wActive.Code, wActive.Body.String())
	}
	if !strings.Contains(wActive.Body.String(), `"plan":"Google AI Pro"`) || !strings.Contains(wActive.Body.String(), `"remaining_fraction":0.88`) {
		t.Fatalf("unexpected active quota payload: %s", wActive.Body.String())
	}
	if nativeQuotaHits.Load() != 1 || vaultQuotaHits.Load() != 0 {
		t.Fatalf("expected 1 QueryNative quota hit and 0 vault quota hits, got native=%d vault=%d", nativeQuotaHits.Load(), vaultQuotaHits.Load())
	}

	// Not logged in -> 409 Conflict with ZERO quota probes (using fresh=1 to bypass cached state).
	currentIdentity = ""
	wNotLoggedIn := httptest.NewRecorder()
	h.ServeHTTP(wNotLoggedIn, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id=current&fresh=1", nil))
	if wNotLoggedIn.Code != http.StatusConflict || !strings.Contains(wNotLoggedIn.Body.String(), "not_logged_in") {
		t.Fatalf("expected HTTP 409 not_logged_in when logged out, got %d %s", wNotLoggedIn.Code, wNotLoggedIn.Body.String())
	}
	if nativeQuotaHits.Load() != 1 || vaultQuotaHits.Load() != 0 {
		t.Fatalf("expected no quota probe when logged out, got native=%d vault=%d", nativeQuotaHits.Load(), vaultQuotaHits.Load())
	}

	// Explicit pause toggle still short-circuits cleanly if enabled.
	restore := connections.SetAgyQuotaQueryPausedForTest(true)
	defer restore()
	wPaused := httptest.NewRecorder()
	h.ServeHTTP(wPaused, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id=current", nil))
	if wPaused.Code != http.StatusServiceUnavailable || !strings.Contains(wPaused.Body.String(), "agy_quota_paused") {
		t.Fatalf("expected HTTP 503 agy_quota_paused when paused override is enabled, got %d %s", wPaused.Code, wPaused.Body.String())
	}
}

func TestAgyReadStateCacheAndConcurrentQuotaSingleflight(t *testing.T) {
	const base = "/api/v1/agy-accounts"
	var stateHits atomic.Int32
	var quotaHits atomic.Int32
	quotaStarted := make(chan struct{}, 2)
	releaseQuota := make(chan struct{})
	fake := &fakeDaemonService{
		agyAccount: func(req *pb.AgyAccountRequest) (*pb.AgyAccountResponse, error) {
			switch req.Action {
			case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_STATE:
				stateHits.Add(1)
				raw, _ := json.Marshal(map[string]any{"identity": "active-unsaved-identity", "quota_supported": true})
				return &pb.AgyAccountResponse{Result: &pb.NativeJson{Schema: "astrorder.agy-account-vault-result.v1", Utf8Json: raw}}, nil
			default:
				return nil, status.Error(codes.Unimplemented, "unexpected")
			}
		},
		queryNative: func(req *pb.NativeQueryRequest) (*pb.NativeQueryResponse, error) {
			if _, ok := req.Query.(*pb.NativeQueryRequest_AntigravityQuotaRead); !ok {
				return nil, status.Error(codes.Unimplemented, "unexpected native query")
			}
			quotaHits.Add(1)
			select {
			case quotaStarted <- struct{}{}:
			default:
			}
			<-releaseQuota
			raw, _ := json.Marshal(map[string]any{
				"as_of": "2026-12-01T06:00:00Z",
				"plan":  "Google AI Pro",
				"groups": []map[string]any{
					{"name": "Gemini Models", "buckets": []map[string]any{{"id": "5h", "window": "5h", "remaining_fraction": 0.9}}},
				},
			})
			return &pb.NativeQueryResponse{
				Target: req.Target,
				Result: &pb.NativeJson{Schema: "astrorder.runtime.native-query-result.v1", Utf8Json: raw},
			}, nil
		},
	}
	h, st := setupRestoreFixture(t, fake, &recordingResolver{results: map[string]string{"antigravity": "/usr/bin/agy"}})
	if _, err := st.UpsertAgent(t.Context(), map[string]any{"id": "agy-local", "kind": "antigravity", "name": "AGY", "status": "ready", "connection_id": "local"}); err != nil {
		t.Fatal(err)
	}

	// Sequential READ_STATE calls hit the short-TTL cache.
	for range 3 {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, base+"?environment_id=local", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("READ_STATE failed: %d %s", w.Code, w.Body.String())
		}
	}
	if got := stateHits.Load(); got != 1 {
		t.Fatalf("expected 1 upstream READ_STATE call due to TTL cache, got %d", got)
	}

	// Concurrent active-account quota calls coalesce into a single upstream QueryNative RPC.
	var wg sync.WaitGroup
	codesOut := make([]int, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id=current", nil))
			codesOut[idx] = w.Code
		}(i)
	}
	select {
	case <-quotaStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("quota call never started")
	}
	// Give the second goroutine a brief moment to join the in-flight call.
	time.Sleep(30 * time.Millisecond)
	close(releaseQuota)
	wg.Wait()
	for i, code := range codesOut {
		if code != http.StatusOK {
			t.Fatalf("concurrent quota caller %d got HTTP %d", i, code)
		}
	}
	if got := quotaHits.Load(); got != 1 {
		t.Fatalf("expected 1 upstream QueryNative quota call due to singleflight coalescing, got %d", got)
	}

	// Subsequent active quota call within the short TTL hits cache without spawning another probe.
	wCached := httptest.NewRecorder()
	h.ServeHTTP(wCached, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id=current", nil))
	if wCached.Code != http.StatusOK || quotaHits.Load() != 1 {
		t.Fatalf("expected cached active quota hit: status=%d hits=%d", wCached.Code, quotaHits.Load())
	}

	// Explicit fresh=1 bypasses the quota TTL cache.
	wFresh := httptest.NewRecorder()
	h.ServeHTTP(wFresh, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id=current&fresh=1", nil))
	if wFresh.Code != http.StatusOK || quotaHits.Load() != 2 {
		t.Fatalf("expected fresh=1 to bypass quota cache: status=%d hits=%d", wFresh.Code, quotaHits.Load())
	}
}

func TestAgySwitchRetriesTransientBusyAndReturnsGuidanceOnTimeout(t *testing.T) {
	restoreRetry := connections.SetAgySwitchBusyRetryForTest(10*time.Millisecond, 120*time.Millisecond)
	defer restoreRetry()

	const base = "/api/v1/agy-accounts"
	var attempts atomic.Int32
	var alwaysBusy atomic.Bool
	fake := &fakeDaemonService{
		agyAccount: func(req *pb.AgyAccountRequest) (*pb.AgyAccountResponse, error) {
			if req.Action != pb.AgyAccountAction_AGY_ACCOUNT_ACTION_APPLY_CREDENTIAL {
				return nil, status.Error(codes.Unimplemented, "unexpected")
			}
			n := attempts.Add(1)
			if alwaysBusy.Load() || n <= 2 {
				return nil, status.Error(codes.FailedPrecondition, "runtime activity is not confirmed idle")
			}
			raw, _ := json.Marshal(map[string]any{"account_id": req.AccountId})
			return &pb.AgyAccountResponse{
				Result: &pb.NativeJson{Schema: "astrorder.agy-account-vault-result.v1", Utf8Json: raw},
			}, nil
		},
	}
	h, st := setupRestoreFixture(t, fake, &recordingResolver{results: map[string]string{"antigravity": "/usr/bin/agy"}})
	if _, err := st.UpsertAgent(t.Context(), map[string]any{"id": "agy-local", "kind": "antigravity", "name": "AGY", "status": "ready", "connection_id": "local"}); err != nil {
		t.Fatal(err)
	}
	// Import one account into the vault.
	wImp := httptest.NewRecorder()
	h.ServeHTTP(wImp, httptest.NewRequest(http.MethodPost, base+"/import", strings.NewReader(`{"name":"备用号","credential":"{\"token\":{\"access_token\":\"tok-retry-1\",\"refresh_token\":\"ref-retry-1\"}}"}`)))
	if wImp.Code != http.StatusOK {
		t.Fatalf("import failed: %d %s", wImp.Code, wImp.Body.String())
	}
	var imported struct {
		ID string `json:"account_id"`
	}
	if err := json.Unmarshal(wImp.Body.Bytes(), &imported); err != nil || imported.ID == "" {
		t.Fatalf("parse import id: %v %s", err, wImp.Body.String())
	}

	// 1. Transient runtime-busy clears on the 3rd attempt -> HTTP 200 OK.
	wOK := httptest.NewRecorder()
	h.ServeHTTP(wOK, httptest.NewRequest(http.MethodPost, base+"?environment_id=local", strings.NewReader(`{"action":"switch","account_id":"`+imported.ID+`"}`)))
	if wOK.Code != http.StatusOK {
		t.Fatalf("expected retry to recover from transient busy, got %d %s", wOK.Code, wOK.Body.String())
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts.Load())
	}

	// 2. Persistent runtime-busy past retry deadline -> HTTP 409 with clear Chinese guidance.
	alwaysBusy.Store(true)
	wBusy := httptest.NewRecorder()
	h.ServeHTTP(wBusy, httptest.NewRequest(http.MethodPost, base+"?environment_id=local", strings.NewReader(`{"action":"switch","account_id":"`+imported.ID+`"}`)))
	if wBusy.Code != http.StatusConflict || !strings.Contains(wBusy.Body.String(), "AGY 运行时当前仍有后台请求未结束") {
		t.Fatalf("expected HTTP 409 with Chinese guidance on persistent busy, got %d %s", wBusy.Code, wBusy.Body.String())
	}
}

func TestAgyDeleteAndManualInactiveQuotaRefresh(t *testing.T) {
	const base = "/api/v1/agy-accounts"
	activeCred := []byte(`{"token":{"access_token":"synthetic-active-linux"}}`)
	inactiveCred := []byte(`{"token":{"access_token":"synthetic-inactive-linux"}}`)
	activeIdentity, _ := agycredential.Identity(activeCred)

	var nativeQuotaHits atomic.Int32
	var vaultQuotaHits atomic.Int32
	var seenVaultAccountID string

	fake := &fakeDaemonService{
		agyAccount: func(req *pb.AgyAccountRequest) (*pb.AgyAccountResponse, error) {
			switch req.Action {
			case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_STATE:
				raw, _ := json.Marshal(map[string]any{"identity": activeIdentity, "quota_supported": true})
				return &pb.AgyAccountResponse{Result: &pb.NativeJson{Schema: "astrorder.agy-account-vault-result.v1", Utf8Json: raw}}, nil
			case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_QUOTA:
				vaultQuotaHits.Add(1)
				seenVaultAccountID = req.AccountId
				if !bytes.Equal(req.Credential, inactiveCred) {
					return nil, status.Error(codes.FailedPrecondition, "unexpected credential for isolated quota")
				}
				raw, _ := json.Marshal(map[string]any{
					"plan":  "Google AI Ultra",
					"as_of": "2026-12-21T02:30:00Z",
					"groups": []map[string]any{
						{"name": "Gemini Models", "buckets": []map[string]any{{"id": "5h", "window": "5h", "remaining_fraction": 0.92}}},
					},
				})
				return &pb.AgyAccountResponse{Result: &pb.NativeJson{Schema: "astrorder.agy-account-vault-result.v1", Utf8Json: raw}}, nil
			default:
				return nil, status.Error(codes.Unimplemented, "unexpected")
			}
		},
		queryNative: func(req *pb.NativeQueryRequest) (*pb.NativeQueryResponse, error) {
			if _, ok := req.Query.(*pb.NativeQueryRequest_AntigravityQuotaRead); !ok {
				return nil, status.Error(codes.Unimplemented, "unexpected native query")
			}
			nativeQuotaHits.Add(1)
			raw, _ := json.Marshal(map[string]any{
				"plan":  "Google AI Pro",
				"as_of": "2026-12-21T02:31:00Z",
				"groups": []map[string]any{
					{"name": "Gemini Models", "buckets": []map[string]any{{"id": "5h", "window": "5h", "remaining_fraction": 0.77}}},
				},
			})
			return &pb.NativeQueryResponse{
				Target: req.Target,
				Result: &pb.NativeJson{Schema: "astrorder.runtime.native-query-result.v1", Utf8Json: raw},
			}, nil
		},
	}

	h, st := setupRestoreFixture(t, fake, &recordingResolver{results: map[string]string{"antigravity": "/usr/bin/agy"}})
	if _, err := st.UpsertAgent(t.Context(), map[string]any{"id": "agy-local", "kind": "antigravity", "name": "AGY", "status": "ready", "connection_id": "local"}); err != nil {
		t.Fatal(err)
	}

	importAccount := func(name string, cred []byte) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": name, "credential": string(cred)})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, base+"/import", bytes.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("import %s failed: %d %s", name, w.Code, w.Body.String())
		}
		var out struct {
			AccountID string `json:"account_id"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.AccountID == "" {
			t.Fatalf("invalid import response: %s", w.Body.String())
		}
		return out.AccountID
	}

	activeID := importAccount("主力账号", activeCred)
	inactiveID := importAccount("备用账号", inactiveCred)

	// 1. READ_STATE advertises isolated_quota_supported=true on Linux targets.
	wState := httptest.NewRecorder()
	h.ServeHTTP(wState, httptest.NewRequest(http.MethodGet, base+"?environment_id=local", nil))
	if wState.Code != http.StatusOK || !strings.Contains(wState.Body.String(), `"isolated_quota_supported":true`) {
		t.Fatalf("expected isolated_quota_supported=true, got %d %s", wState.Code, wState.Body.String())
	}

	// 2. Non-manual inactive quota request is STILL blocked with 403.
	wAuto := httptest.NewRecorder()
	h.ServeHTTP(wAuto, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id="+inactiveID, nil))
	if wAuto.Code != http.StatusForbidden || vaultQuotaHits.Load() != 0 {
		t.Fatalf("expected 403 for non-manual inactive read, got %d hits=%d body=%s", wAuto.Code, vaultQuotaHits.Load(), wAuto.Body.String())
	}

	// 3. Explicit manual=1 inactive quota request executes isolated READ_QUOTA.
	wManual := httptest.NewRecorder()
	h.ServeHTTP(wManual, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id="+inactiveID+"&fresh=1&manual=1", nil))
	if wManual.Code != http.StatusOK || !strings.Contains(wManual.Body.String(), `"Google AI Ultra"`) || vaultQuotaHits.Load() != 1 || seenVaultAccountID != inactiveID {
		t.Fatalf("expected isolated quota success for manual inactive refresh: code=%d hits=%d id=%q body=%s", wManual.Code, vaultQuotaHits.Load(), seenVaultAccountID, wManual.Body.String())
	}

	// 4. Active account with manual=1 STILL uses fast QueryNative(AntigravityQuotaRead), never isolated READ_QUOTA.
	wActive := httptest.NewRecorder()
	h.ServeHTTP(wActive, httptest.NewRequest(http.MethodGet, base+"?environment_id=local&account_id="+activeID+"&fresh=1&manual=1", nil))
	if wActive.Code != http.StatusOK || nativeQuotaHits.Load() != 1 || vaultQuotaHits.Load() != 1 {
		t.Fatalf("expected active manual refresh to use QueryNative: code=%d native=%d vault=%d body=%s", wActive.Code, nativeQuotaHits.Load(), vaultQuotaHits.Load(), wActive.Body.String())
	}

	// 5. Delete works without environment_id, rejects invalid/current IDs, removes from vault, and invalidates state cache.
	wBadDel := httptest.NewRecorder()
	h.ServeHTTP(wBadDel, httptest.NewRequest(http.MethodPost, base, strings.NewReader(`{"action":"delete","account_id":"current"}`)))
	if wBadDel.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for deleting current, got %d %s", wBadDel.Code, wBadDel.Body.String())
	}

	wDel := httptest.NewRecorder()
	h.ServeHTTP(wDel, httptest.NewRequest(http.MethodPost, base, strings.NewReader(`{"action":"delete","account_id":"`+inactiveID+`"}`)))
	if wDel.Code != http.StatusOK || !strings.Contains(wDel.Body.String(), `"deleted":true`) {
		t.Fatalf("expected 200 delete response, got %d %s", wDel.Code, wDel.Body.String())
	}

	wList := httptest.NewRecorder()
	h.ServeHTTP(wList, httptest.NewRequest(http.MethodGet, base, nil))
	if wList.Code != http.StatusOK || strings.Contains(wList.Body.String(), inactiveID) || !strings.Contains(wList.Body.String(), activeID) {
		t.Fatalf("expected deleted account removed from vault list, got %d %s", wList.Code, wList.Body.String())
	}

	// Deleting the active saved account succeeds and invalidates cached state so target now shows "current" (unsaved).
	wDelActive := httptest.NewRecorder()
	h.ServeHTTP(wDelActive, httptest.NewRequest(http.MethodPost, base, strings.NewReader(`{"action":"delete","account_id":"`+activeID+`"}`)))
	if wDelActive.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting active saved account, got %d %s", wDelActive.Code, wDelActive.Body.String())
	}
	wAfterDelState := httptest.NewRecorder()
	h.ServeHTTP(wAfterDelState, httptest.NewRequest(http.MethodGet, base+"?environment_id=local", nil))
	if wAfterDelState.Code != http.StatusOK || !strings.Contains(wAfterDelState.Body.String(), `"current_account_id":"current"`) {
		t.Fatalf("expected active login to show as unsaved current after vault deletion, got %d %s", wAfterDelState.Code, wAfterDelState.Body.String())
	}
}
