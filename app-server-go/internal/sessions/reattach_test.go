package sessions

import (
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"context"
	"encoding/json"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHistoryReattachesMissingHermesOwnerAfterDaemonRestart(t *testing.T) {
	testHistoryReattach(t, codes.NotFound)
}

func TestHistoryReattachesUnavailableHermesViewer(t *testing.T) {
	testHistoryReattach(t, codes.Unavailable)
}

func testHistoryReattach(t *testing.T, code codes.Code) {
	attached := false
	calls := 0
	srv := &mockDaemonServer{
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			if !attached {
				return nil, status.Error(code, "owner lost")
			}
			return &pb.ModelState{}, nil
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			calls++
			if r.Session.SessionId != "native" || r.Target.GetAgentId() != "a" || r.GetCwd() != "C:/work" || r.RuntimeControl {
				t.Errorf("incorrect resume: %+v", r)
			}
			attached = true
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "a", "kind": "hermes", "name": "test", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "native", "agent_id": "a", "title": "resume", "workspace": "C:/work", "status": "idle", "control_state": "owned", "history_state": "available", "updated_at": "2026-10-09T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/native/messages?agent_id=a", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !attached || calls != 1 {
		t.Fatalf("history failed to resume: %d %s attach=%d", w.Code, w.Body.String(), calls)
	}
}

func TestReattachAntigravityFallsBackWhenSavedModelUnavailable(t *testing.T) {
	ctx := context.Background()
	attached := false
	attachCalls := 0
	fallbackProvider := "antigravity"
	fallbackModel := "gemini-4-hydrogen-xhigh"
	fallbackEffort := "xhigh"

	srv := &mockDaemonServer{
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			if !attached {
				return nil, status.Error(codes.NotFound, "owner lost")
			}
			return &pb.ModelState{
				Provider: &fallbackProvider,
				Model:    &fallbackModel,
				Effort:   &fallbackEffort,
			}, nil
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			attachCalls++
			var opts map[string]any
			if r.GetNativeOptions() != nil && len(r.GetNativeOptions().GetUtf8Json()) > 0 {
				_ = json.Unmarshal(r.GetNativeOptions().GetUtf8Json(), &opts)
			}
			if m, _ := opts["model"].(string); m == "stale-ultra-only-model" {
				return nil, status.Error(codes.FailedPrecondition, "unknown Antigravity model")
			}
			attached = true
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "AGY", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":                      "agy-stale",
		"agent_id":                "local-antigravity",
		"title":                   "stale model",
		"workspace":               "C:/work",
		"status":                  "idle",
		"control_state":           "owned",
		"history_state":           "available",
		"selected_model_provider": "antigravity",
		"selected_model":          "stale-ultra-only-model",
		"updated_at":              "2026-12-04T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/agy-stale/messages?agent_id=local-antigravity", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !attached || attachCalls != 2 {
		t.Fatalf("expected reattach fallback to succeed on 2nd attempt, got status=%d attached=%v calls=%d body=%s", w.Code, attached, attachCalls, w.Body.String())
	}

	updated, err := st.GetSession(ctx, "local-antigravity", "agy-stale")
	if err != nil || updated == nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got := stringValue(updated, "selected_model"); got != fallbackModel {
		t.Fatalf("expected persisted selected_model to sync to %q, got %q", fallbackModel, got)
	}
}

func TestReattachRetriesWhenSessionAlreadyBeingLoaded(t *testing.T) {
	origDelays := alreadyLoadingRetryDelays
	alreadyLoadingRetryDelays = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond}
	t.Cleanup(func() {
		alreadyLoadingRetryDelays = origDelays
	})

	t.Run("recovers via ReadModel once concurrent load finishes", func(t *testing.T) {
		ctx := context.Background()
		readCalls := 0
		attachCalls := 0
		srv := &mockDaemonServer{
			readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
				readCalls++
				if attachCalls == 0 {
					return nil, status.Error(codes.NotFound, "not attached")
				}
				return &pb.ModelState{}, nil
			},
			attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
				attachCalls++
				return nil, status.Error(codes.FailedPrecondition, "daemon command was rejected before a confirmed receipt: Session agy-loading-1 is already being loaded")
			},
		}
		h, st, _, cleanup := setupTestServer(t, srv)
		defer cleanup()

		if _, err := st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "AGY", "status": "ready"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpsertSession(ctx, map[string]any{
			"id":            "agy-loading-1",
			"agent_id":      "local-antigravity",
			"title":         "concurrent load",
			"workspace":     "C:/work",
			"status":        "idle",
			"control_state": "unbound",
			"history_state": "available",
			"updated_at":    "2026-12-08T01:58:00Z",
		}); err != nil {
			t.Fatal(err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/agy-loading-1/messages?agent_id=local-antigravity", nil)
		req.Header.Set("Authorization", "Bearer browser-sec")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected HTTP 200 after concurrent load recovery, got %d body=%s", w.Code, w.Body.String())
		}
		if attachCalls != 1 {
			t.Fatalf("expected 1 AttachSession call followed by ReadModel recovery, got attachCalls=%d readCalls=%d", attachCalls, readCalls)
		}
		updated, err := st.GetSession(ctx, "local-antigravity", "agy-loading-1")
		if err != nil || stringValue(updated, "control_state") != "owned" {
			t.Fatalf("expected control_state=owned after recovery, got %+v err=%v", updated, err)
		}
	})

	t.Run("recovers via AttachSession retry", func(t *testing.T) {
		ctx := context.Background()
		attached := false
		attachCalls := 0
		srv := &mockDaemonServer{
			readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
				if !attached {
					return nil, status.Error(codes.Unavailable, "session loading")
				}
				return &pb.ModelState{}, nil
			},
			attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
				attachCalls++
				if attachCalls < 3 {
					return nil, status.Error(codes.FailedPrecondition, "daemon command was rejected before a confirmed receipt: Session agy-loading-2 is already being loaded")
				}
				attached = true
				return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
			},
		}
		h, st, _, cleanup := setupTestServer(t, srv)
		defer cleanup()

		if _, err := st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "AGY", "status": "ready"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpsertSession(ctx, map[string]any{
			"id":            "agy-loading-2",
			"agent_id":      "local-antigravity",
			"title":         "retry attach",
			"workspace":     "C:/work",
			"status":        "idle",
			"control_state": "owned",
			"history_state": "available",
			"updated_at":    "2026-12-08T01:58:00Z",
		}); err != nil {
			t.Fatal(err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/agy-loading-2/messages?agent_id=local-antigravity", nil)
		req.Header.Set("Authorization", "Bearer browser-sec")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !attached || attachCalls != 3 {
			t.Fatalf("expected retry attach to succeed on 3rd attempt, got status=%d attached=%v calls=%d body=%s", w.Code, attached, attachCalls, w.Body.String())
		}
	})

	t.Run("returns stale history cache immediately without retry storm when already loading", func(t *testing.T) {
		ctx := context.Background()
		attachCalls := 0
		srv := &mockDaemonServer{
			readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
				return nil, status.Error(codes.NotFound, "not attached")
			},
			attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
				attachCalls++
				return nil, status.Error(codes.FailedPrecondition, "daemon command was rejected before a confirmed receipt: Session agy-loading-cache is already being loaded")
			},
		}
		h, st, _, cleanup := setupTestServer(t, srv)
		defer cleanup()

		if _, err := st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "AGY", "status": "ready"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpsertSession(ctx, map[string]any{
			"id":            "agy-loading-cache",
			"agent_id":      "local-antigravity",
			"title":         "cached while loading",
			"workspace":     "C:/work",
			"status":        "running",
			"control_state": "owned",
			"history_state": "available",
			"updated_at":    "2026-12-08T01:58:00Z",
		}); err != nil {
			t.Fatal(err)
		}
		cacheKey := historyPageCacheKey("local-antigravity", "agy-loading-cache", "", 50)
		raw, etag, err := encodeMessagesJSON(map[string]any{"items": []any{map[string]any{"id": "m1", "role": "assistant", "text": "cached"}}, "next_cursor": nil})
		if err != nil {
			t.Fatal(err)
		}
		// Mark storedAt old enough to bypass the 3s running fresh window while keeping staleUntil valid.
		h.historyCacheMu.Lock()
		h.historyCache = map[string]cachedHistoryPage{
			cacheKey: {
				sessionKey: "local-antigravity\x00agy-loading-cache",
				versionKey: "stale-version",
				raw:        raw,
				etag:       etag,
				storedAt:   time.Now().Add(-10 * time.Second),
				freshUntil: time.Now().Add(-5 * time.Second),
				staleUntil: time.Now().Add(time.Hour),
			},
		}
		h.historyCacheMu.Unlock()

		// Use huge retry delays to prove the fast-fallback path never sleeps through retry delays.
		alreadyLoadingRetryDelays = []time.Duration{10 * time.Second}
		start := time.Now()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/agy-loading-cache/messages?agent_id=local-antigravity", nil)
		req.Header.Set("Authorization", "Bearer browser-sec")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		elapsed := time.Since(start)
		if w.Code != http.StatusOK {
			t.Fatalf("expected HTTP 200 stale cache fallback, got %d body=%s", w.Code, w.Body.String())
		}
		if w.Header().Get("X-Astrorder-History-Stale") != "1" {
			t.Fatalf("expected X-Astrorder-History-Stale=1, got %q", w.Header().Get("X-Astrorder-History-Stale"))
		}
		if elapsed > 2*time.Second {
			t.Fatalf("expected immediate stale fallback without sleeping retry delays, took %v", elapsed)
		}
		if attachCalls == 0 {
			t.Fatalf("expected initial AttachSession check, got %d", attachCalls)
		}
	})
}

func TestSyncReturnsStoredIdleRowWhenSessionIsIntentionallySlept(t *testing.T) {
	ctx := context.Background()
	srv := &refreshDaemonServer{}
	h, st, _, cleanup := setupRefreshServer(t, srv)
	defer cleanup()

	seedRefreshAgent(t, st, "local-antigravity", "antigravity", "")
	seedRefreshSession(t, st, "local-antigravity", "agy-slept-sync", map[string]any{
		"status":        "idle",
		"control_state": "owned",
	})
	if err := st.SetPreference(ctx, sleepPreferenceKey("local-antigravity", "agy-slept-sync"), true, true); err != nil {
		t.Fatal(err)
	}

	rec := refreshCall(h, http.MethodPost, "/api/v1/sessions/agy-slept-sync/sync?agent_id=local-antigravity", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for idle-slept session sync, got %d body=%s", rec.Code, rec.Body.String())
	}
}
