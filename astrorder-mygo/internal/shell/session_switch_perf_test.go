package shell

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
)

func TestDormantSessionSwitchSequencesModelsAfterMessagesAndDeduplicates(t *testing.T) {
	var (
		mu              sync.Mutex
		events          []string
		modelsCalled    atomic.Int32
		viewLeaseCalled atomic.Int32
		msgsStarted     = make(chan struct{})
		releaseMsgs     = make(chan struct{})
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages"):
			mu.Lock()
			events = append(events, "messages:start")
			mu.Unlock()
			select {
			case <-msgsStarted:
			default:
				close(msgsStarted)
			}
			<-releaseMsgs
			mu.Lock()
			events = append(events, "messages:end")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.Message{
					{ID: "m1", AgentID: "ag-1", SessionID: "s-dormant", Role: "user", Kind: "message", Text: "hello"},
				},
				"next_cursor": "",
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
			modelsCalled.Add(1)
			mu.Lock()
			events = append(events, "models:start")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.ModelChoice{{Provider: "google", Model: "gemini-pro"}},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/model"):
			_ = json.NewEncoder(w).Encode(api.SessionModelBinding{
				Provider:         "google",
				Model:            "gemini-pro",
				SupportedEfforts: []string{"low", "medium", "high"},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/view-lease"):
			viewLeaseCalled.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Sessions[api.ScopeKey("ag-1", "s-dormant")] = api.Session{
			ID:      "s-dormant",
			AgentID: "ag-1",
			Title:   "Dormant Session",
			Status:  "idle",
		}
	})
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	wb := NewWorkbench(st, client, perf.NewCollector(32))

	done := make(chan struct{})
	go func() {
		defer close(done)
		wb.loadSessionDetails(context.Background(), "ag-1", "s-dormant")
	}()

	// Wait until /messages is in flight, then verify /models has NOT fired yet (no nativeAttachLocks contention!).
	select {
	case <-msgsStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for /messages to start")
	}
	time.Sleep(60 * time.Millisecond)
	if got := modelsCalled.Load(); got != 0 {
		t.Fatalf("expected 0 /models calls while dormant /messages is in flight, got %d", got)
	}

	// Release /messages and confirm /models runs right after, exactly once, and populates SupportedEfforts.
	close(releaseMsgs)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for loadSessionDetails")
	}

	if got := modelsCalled.Load(); got != 1 {
		t.Fatalf("expected exactly 1 /models call, got %d", got)
	}
	deadline := time.Now().Add(time.Second)
	for viewLeaseCalled.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if viewLeaseCalled.Load() == 0 {
		t.Fatalf("expected POST /view-lease to be sent")
	}

	mu.Lock()
	evCopy := append([]string(nil), events...)
	mu.Unlock()
	if len(evCopy) < 3 || evCopy[0] != "messages:start" || evCopy[1] != "messages:end" || evCopy[2] != "models:start" {
		t.Fatalf("expected strict ordering [messages:start, messages:end, models:start], got %v", evCopy)
	}

	st.Read(func(s *state.State) {
		if len(s.Composer.SupportedEfforts) != 3 {
			t.Fatalf("expected SupportedEfforts populated in Store, got %v", s.Composer.SupportedEfforts)
		}
	})
}

func TestSelectSessionHydratesDiskCacheInstantlyWithoutSkeleton(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "mygo-message-cache.json")
	restorePath := state.SetMessageCachePathForTest(tmp)
	defer restorePath()

	// Seed disk cache from prior run.
	prev := state.NewStore()
	prev.EnableMessageCachePersistence(true)
	prev.SetMessages("ag-1", "s-cached", []api.Message{
		{ID: "m-cached", AgentID: "ag-1", SessionID: "s-cached", Role: "assistant", Kind: "message", Text: "秒开缓存消息"},
	}, "")
	if err := prev.FlushMessageCache(); err != nil {
		t.Fatalf("FlushMessageCache: %v", err)
	}

	// Slow backend server (simulating cold 10s dormant attach).
	releaseSlow := make(chan struct{})
	defer close(releaseSlow)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/messages") {
			<-releaseSlow
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st := state.NewStore()
	st.EnableMessageCachePersistence(true)
	if err := st.LoadMessageCache(); err != nil {
		t.Fatalf("LoadMessageCache: %v", err)
	}
	st.Update(func(s *state.State) {
		s.Sessions[api.ScopeKey("ag-1", "s-cached")] = api.Session{
			ID:      "s-cached",
			AgentID: "ag-1",
			Status:  "idle",
		}
	})
	wb := NewWorkbench(st, api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(32))

	start := time.Now()
	wb.SelectSession("ag-1", "s-cached")
	elapsed := time.Since(start)

	key := api.ScopeKey("ag-1", "s-cached")
	st.Read(func(s *state.State) {
		if s.MessagesLoading[key] {
			t.Fatalf("expected MessagesLoading=false when disk cache hydrated")
		}
		if !s.MessagesLoaded[key] || len(s.Messages[key]) != 1 || s.Messages[key][0].Text != "秒开缓存消息" {
			t.Fatalf("expected instant cached message hydration, got loaded=%v msgs=%+v", s.MessagesLoaded[key], s.Messages[key])
		}
	})
	if elapsed > 50*time.Millisecond {
		t.Fatalf("expected instant (<50ms) SelectSession hydration, took %v", elapsed)
	}
}
