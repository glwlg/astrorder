package sessions

import (
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (m *mockDaemonServer) GetHistoryPage(ctx context.Context, r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
	if m.getHistoryPageCb != nil {
		return m.getHistoryPageCb(r)
	}
	return &pb.HistoryPageResponse{Session: r.Session, Items: []*pb.NativeJson{{Schema: "hermes.message.v1", Utf8Json: []byte(`{"row_id":9007199254740993,"role":"user","content":"visible\n\n<memory-context>\n[System note: The following is recalled memory context, NOT new user input. fixture]\nhidden\n</memory-context>","created_at":"2026-10-09T00:00:00Z"}`)}}, NextCursor: &pb.NullableString{State: &pb.NullableString_Value{Value: "native:opaque-exact"}}}, nil
}
func TestNativeHistoryPreservesCursorAndHidesInjectedContext(t *testing.T) {
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "local-hermes-test", "kind": "hermes", "name": "test", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"agent_id": "local-hermes-test", "id": "native", "title": "history", "status": "idle", "history_state": "available", "control_state": "owned", "updated_at": "2026-10-09T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/native/messages?agent_id=local-hermes-test", nil)
	r.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "native:opaque-exact") || !strings.Contains(body, "visible") || strings.Contains(body, "hidden") {
		t.Fatalf("native page invalid: %d %s", w.Code, body)
	}
}

func TestNativeHistoryFailureNeverReturnsLegacyAppMessages(t *testing.T) {
	srv := &mockDaemonServer{
		getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			return nil, fmt.Errorf("session not owned by live daemon")
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()

	aid := "local-codex"
	sid := "codex-hist-session"

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": aid, "kind": "codex", "name": "Codex", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"agent_id": aid, "id": sid, "title": "hist", "status": "idle", "history_state": "available", "control_state": "owned", "updated_at": "2026-10-09T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}

	// Seed projected messages into store
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO messages(id,session_id,agent_id,role,kind,text,attachments,created_at) VALUES('msg-1',?,?,'user','message','Hello from historical session projection','[]','2026-10-09T00:00:00Z')`, sid, aid); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sid+"/messages?agent_id="+aid, nil)
	r.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected explicit native error, got %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "Hello from historical session projection") {
		t.Fatalf("legacy App history leaked: %s", body)
	}
}

func TestNativeHistoryRemoteIdleCacheAndTransientUnavailableFallback(t *testing.T) {
	calls := 0
	failUnavailable := false
	srv := &mockDaemonServer{
		getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			calls++
			if failUnavailable {
				return nil, status.Error(codes.Unavailable, "projection: daemon requested resync: daemon stream overflow")
			}
			return &pb.HistoryPageResponse{
				Session: r.Session,
				Items: []*pb.NativeJson{{
					Schema:   "hermes.message.v1",
					Utf8Json: []byte(`{"row_id":1,"role":"user","content":"remote cached message","created_at":"2026-12-08T01:00:00Z"}`),
				}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()

	aid := "ssh-hermes-1"
	sid := "remote-sess-1"
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": aid, "kind": "hermes", "name": "SSH Hermes", "status": "ready", "connection_id": "conn-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id":      aid,
		"id":            sid,
		"connection_id": "conn-1",
		"title":         "remote",
		"status":        "idle",
		"history_state": "available",
		"control_state": "owned",
		"updated_at":    "2026-12-08T01:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. First read fetches from daemon and populates cache.
	r1 := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sid+"/messages?agent_id="+aid, nil)
	r1.Header.Set("Authorization", "Bearer browser-sec")
	w1 := httptest.NewRecorder()
	h.ServeHTTP(w1, r1)
	if w1.Code != http.StatusOK || calls != 1 || !strings.Contains(w1.Body.String(), "remote cached message") {
		t.Fatalf("first read failed: status=%d calls=%d body=%s", w1.Code, calls, w1.Body.String())
	}

	// 2. Second read for idle remote session with unchanged updated_at hits cache (0 extra RPCs).
	r2 := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sid+"/messages?agent_id="+aid, nil)
	r2.Header.Set("Authorization", "Bearer browser-sec")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, r2)
	if w2.Code != http.StatusOK || calls != 1 || !strings.Contains(w2.Body.String(), "remote cached message") {
		t.Fatalf("expected cache hit on 2nd read: status=%d calls=%d body=%s", w2.Code, calls, w2.Body.String())
	}

	// 3. When updated_at advances and daemon transiently returns Unavailable, serves verified stale cache instead of 503.
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id":      aid,
		"id":            sid,
		"connection_id": "conn-1",
		"title":         "remote",
		"status":        "running",
		"history_state": "available",
		"control_state": "owned",
		"updated_at":    "2026-12-08T01:05:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	failUnavailable = true
	r3 := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sid+"/messages?agent_id="+aid, nil)
	r3.Header.Set("Authorization", "Bearer browser-sec")
	w3 := httptest.NewRecorder()
	h.ServeHTTP(w3, r3)
	if w3.Code != http.StatusOK || w3.Header().Get("X-Astrorder-History-Stale") != "1" || !strings.Contains(w3.Body.String(), "remote cached message") {
		t.Fatalf("expected verified stale fallback on transient Unavailable, got status=%d stale=%q body=%s", w3.Code, w3.Header().Get("X-Astrorder-History-Stale"), w3.Body.String())
	}
}

func TestHistoryDiskCacheSurvivesPast24HoursForIdleSession(t *testing.T) {
	calls := 0
	srv := &mockDaemonServer{
		getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			calls++
			return &pb.HistoryPageResponse{
				Session: r.Session,
				Items: []*pb.NativeJson{{
					Schema:   "hermes.message.v1",
					Utf8Json: []byte(`{"row_id":1,"role":"user","content":"fresh from daemon","created_at":"2026-12-08T01:00:00Z"}`),
				}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()

	aid := "local-hermes-disk"
	sid := "idle-3days-old"
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": aid, "kind": "hermes", "name": "Hermes", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	row := map[string]any{
		"agent_id":      aid,
		"id":            sid,
		"title":         "old idle session",
		"status":        "idle",
		"history_state": "available",
		"control_state": "owned",
		"updated_at":    "2026-12-05T01:00:00Z",
	}
	if _, err := st.UpsertSession(ctx, row); err != nil {
		t.Fatal(err)
	}
	storedRow, err := st.GetSession(ctx, aid, sid)
	if err != nil || storedRow == nil {
		t.Fatalf("GetSession failed: %v", err)
	}

	cacheKey := historyPageCacheKey(aid, sid, "", 50)
	versionKey := historyVersionKey(storedRow)
	rawBody := []byte(`{"items":[{"id":"m-disk","role":"user","kind":"message","text":"3-day-old disk cached message"}],"next_cursor":""}`)
	savedAt := time.Now().Add(-72 * time.Hour) // 3 days ago (> 24h, < 7d)
	dir := h.historyDiskCacheDir()
	if dir == "" {
		t.Skip("test store uses in-memory sqlite without disk cache dir")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fullPath := filepath.Join(dir, historyDiskCacheFilename(aid, sid, cacheKey))
	if err := os.WriteFile(fullPath, encodeHistoryDiskEnvelope(versionKey, `W/"disk3d"`, savedAt, rawBody), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sid+"/messages?agent_id="+aid+"&limit=50", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from 3-day-old disk cache, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "3-day-old disk cached message") {
		t.Fatalf("expected 3-day-old disk cached payload, got %s", rec.Body.String())
	}
}
