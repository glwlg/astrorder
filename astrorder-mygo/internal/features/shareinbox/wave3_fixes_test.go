package shareinbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

// [CHAT-P1-16] IngestFile checks os.Stat before reading so oversized files (>25MB)
// are rejected immediately without reading them into RAM (OOM prevention).
func TestShareInboxIngestFileRejectsOversizedWithoutReading(t *testing.T) {
	var ingestHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ingestHits.Add(1)
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	m := NewModal(st, cl, Callbacks{})

	// Create a 26 MiB sparse file (instant, negligible disk & RAM).
	bigPath := filepath.Join(t.TempDir(), "huge.bin")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(26 << 20); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	m.IngestFile(context.Background(), "微信", bigPath)
	// Wait briefly to ensure no background upload was launched.
	time.Sleep(80 * time.Millisecond)

	if ingestHits.Load() != 0 {
		t.Fatalf("expected oversized file to be rejected before upload, got %d requests", ingestHits.Load())
	}
	var foundToast bool
	st.Read(func(s *state.State) {
		for _, toast := range s.Toasts {
			if strings.Contains(toast.Message, "25") || strings.Contains(toast.Message, "超过") || strings.Contains(toast.Message, "过大") {
				foundToast = true
			}
		}
	})
	if !foundToast {
		t.Fatalf("expected size-limit error toast for >25MB file")
	}
}

// [CHAT-P1-16] loadNoosphereMeta only marks noosphereLoaded=true if at least one RPC succeeds,
// allowing automatic retry after transient failure.
func TestShareInboxLoadNoosphereMetaUnlocksRetryOnFailure(t *testing.T) {
	var failRPC atomic.Bool
	failRPC.Store(true)
	var overviewCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/noosphere/overview":
			overviewCalls.Add(1)
			if failRPC.Load() {
				http.Error(w, "upstream down", http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:     true,
				Realms: []api.NoosphereRealm{{ID: "realm_dev", Name: "研发"}},
			})
		case "/api/v1/concierge/state":
			if failRPC.Load() {
				http.Error(w, "upstream down", http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{ActiveRealmID: "realm_dev"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	m := NewModal(st, cl, Callbacks{})

	// First attempt: both RPCs fail -> noosphereLoaded MUST stay false.
	m.loadNoosphereMeta()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		loading := m.noosphereLoading
		loaded := m.noosphereLoaded
		m.mu.Unlock()
		if !loading && overviewCalls.Load() >= 1 {
			if loaded {
				t.Fatalf("expected noosphereLoaded=false when both RPCs failed")
			}
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Second attempt after recovery: must actually retry and succeed!
	failRPC.Store(false)
	m.loadNoosphereMeta()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		loaded := m.noosphereLoaded
		realms := len(m.realms)
		m.mu.Unlock()
		if loaded && realms == 1 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected loadNoosphereMeta retry to succeed after recovery (calls=%d)", overviewCalls.Load())
}

// [CHAT-P1-16] routeToNewSession promotes attachments BEFORE creating the session, and reuses
// the created session on retry if SendMessage fails so no orphan sessions are created.
func TestShareInboxRouteToNewSessionPreventsOrphansOnRetry(t *testing.T) {
	var (
		mu          sync.Mutex
		callOrder   []string
		createCount int
		failSend    = true
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/promote-attachments"):
			mu.Lock()
			callOrder = append(callOrder, "promote")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"attachments": []api.Attachment{
					{ID: "att-1", Name: "report.pdf", MediaType: "application/pdf", Size: 1024},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			mu.Lock()
			createCount++
			callOrder = append(callOrder, "create_session")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Session{
				ID:      "sess-created-1",
				AgentID: "ag-1",
				Title:   "转发会话",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			mu.Lock()
			shouldFail := failSend
			callOrder = append(callOrder, "send")
			mu.Unlock()
			if shouldFail {
				http.Error(w, "transient send failure", http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(api.Command{ID: "cmd-ok", State: "done"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dismiss"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	m := NewModal(st, cl, Callbacks{})
	item := api.ShareInboxItem{
		ID:        "sh-new-1",
		SourceApp: "微信",
		Text:      "请分析这份报告",
		Files:     []api.ShareInboxFile{{ID: "f-1", Name: "report.pdf", Size: 1024}},
		Status:    "pending",
	}
	m.mu.Lock()
	m.queue = []api.ShareInboxItem{item}
	m.opened = true
	m.mu.Unlock()
	m.newAgentID = "ag-1"
	m.newSessionTitleSig.Set("转发会话")
	m.newWorkspaceSig.Set("/tmp/ws")
	m.editedBodySig.Set("请分析这份报告")
	m.selectedFileIDs = map[string]bool{"f-1": true}

	waitDone := func() (bool, string) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			m.mu.RLock()
			busy := m.submitting
			errTxt := m.lastErr
			opened := m.opened
			m.mu.RUnlock()
			if !busy {
				return opened, errTxt
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("timed out waiting for routeToNewSession")
		return false, ""
	}

	// First attempt: promote -> create_session -> send (fails).
	m.routeToNewSession(item)
	_, errTxt := waitDone()
	if errTxt == "" {
		t.Fatalf("expected first attempt to fail on SendMessage")
	}

	// Second attempt (retry): must reuse sess-created-1 and NOT call CreateSession again!
	mu.Lock()
	failSend = false
	mu.Unlock()
	m.routeToNewSession(item)
	opened, errTxt := waitDone()
	if errTxt != "" || opened {
		t.Fatalf("expected retry to succeed and close modal, got opened=%v err=%q", opened, errTxt)
	}

	mu.Lock()
	gotCreates := createCount
	gotOrder := append([]string(nil), callOrder...)
	mu.Unlock()

	if gotCreates != 1 {
		t.Fatalf("expected CreateSession called exactly once (no orphan on retry), got %d (order=%v)", gotCreates, gotOrder)
	}
	if len(gotOrder) < 2 || gotOrder[0] != "promote" || gotOrder[1] != "create_session" {
		t.Fatalf("expected promote-attachments before create_session, got order=%v", gotOrder)
	}
}

// [CHAT-P1-16] routeToSession in draft mode writes composer draft BEFORE dismissing the inbox item,
// and resolveBoundNoosphereSession falls back to liveLinks when concierge has no entry for the realm.
func TestShareInboxDraftOrderAndLiveLinksFallback(t *testing.T) {
	var (
		mu              sync.Mutex
		draftAtDismiss  string
		dismissedCalled bool
	)
	st := state.NewStore()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/dismiss") {
			var cur string
			st.Read(func(s *state.State) { cur = s.Composer.Input })
			mu.Lock()
			draftAtDismiss = cur
			dismissedCalled = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	sess := api.Session{ID: "sess-target", AgentID: "ag-1", Title: "研发会话"}
	st.Update(func(s *state.State) {
		s.Sessions[sess.Key()] = sess
	})
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	m := NewModal(st, cl, Callbacks{})
	item := api.ShareInboxItem{ID: "sh-draft-1", SourceApp: "微信", Text: "草稿正文内容", Status: "pending"}
	m.mu.Lock()
	m.queue = []api.ShareInboxItem{item}
	m.opened = true
	m.mu.Unlock()
	m.editedBodySig.Set("草稿正文内容")

	m.routeToSession(item, sess.AgentID, sess.ID, "", false)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.RLock()
		busy := m.submitting
		m.mu.RUnlock()
		if !busy {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	gotDraft := draftAtDismiss
	gotDismiss := dismissedCalled
	mu.Unlock()
	if !gotDismiss {
		t.Fatalf("expected dismiss RPC to be called")
	}
	if !strings.Contains(gotDraft, "草稿正文内容") {
		t.Fatalf("expected composer draft to be written BEFORE dismiss RPC, got %q at dismiss time", gotDraft)
	}

	// Verify resolveBoundNoosphereSession falls back to liveLinks.
	liveSess := api.Session{ID: "sess-live-realm", AgentID: "ag-1", Title: "识海实时会话"}
	sessions := []api.Session{sess, liveSess}
	liveLinks := []api.NoosphereLiveSessionLink{
		{RealmID: "realm_ops", Key: liveSess.Key(), AgentID: liveSess.AgentID, SessionID: liveSess.ID, Title: liveSess.Title},
	}
	aid, sid, _ := resolveBoundNoosphereSession("realm_ops", nil, nil, sessions, liveLinks)
	if aid != liveSess.AgentID || sid != liveSess.ID {
		t.Fatalf("expected liveLinks fallback to resolve sess-live-realm, got aid=%q sid=%q", aid, sid)
	}
}
