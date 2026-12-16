package notifications

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/preferences"
	"astrorder.dev/app-server/internal/store"
	webpush "github.com/SherClockHolmes/webpush-go"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.UpsertAgent(context.Background(), map[string]any{"id": "a", "kind": "codex", "name": "Codex", "status": "connected"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(context.Background(), map[string]any{"id": "s", "agent_id": "a", "title": "通知测试", "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestCanonicalNoticesDeduplicateNativeFrames(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	cases := []struct {
		name, eventType, kind string
		data                  map[string]any
	}{
		{"completion", "codex.notification", "task_completed", map[string]any{"frame": map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "t", "status": "completed"}}}}},
		{"async question", "message.upsert", "approval_pending", map[string]any{"id": "q", "role": "assistant", "delivery": "async", "questions": []any{map[string]any{"title": "private question"}}}},
		{"sync question", "approval.upsert", "approval_pending", map[string]any{"id": "rpc", "state": "pending", "method": "item/tool/requestUserInput"}},
		{"background completion", "task.upsert", "task_completed", map[string]any{"id": "build", "kind": "background", "status": "completed"}},
		{"failure", "task.upsert", "task_failed", map[string]any{"id": "build", "kind": "background", "status": "failed"}},
		{"tool", "task.upsert", "", map[string]any{"id": "tool", "kind": "tool", "status": "completed"}},
		{"codex command", "task.upsert", "", map[string]any{"id": "codex:background:x", "kind": "background", "status": "failed"}},
		{"cleared goal", "task.upsert", "", map[string]any{"id": "goal", "status": "cancelled", "progress": map[string]any{"type": "goal"}}},
		{"steer receipt", "command.upsert", "", map[string]any{"id": "steer", "action": "send", "state": "completed"}},
		{"resolved approval", "approval.upsert", "", map[string]any{"id": "rpc", "state": "approved"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			event := store.Event{ID: "raw", Type: tc.eventType, AgentID: "a", SessionID: "s", Data: tc.data}
			notices, err := Events(ctx, st.DB(), []store.Event{event})
			if err != nil {
				t.Fatal(err)
			}
			if tc.kind == "" {
				if len(notices) != 0 {
					t.Fatal(notices)
				}
				return
			}
			if len(notices) != 1 || notices[0].Data["kind"] != tc.kind {
				t.Fatal(notices)
			}
			if strings.Contains(text(notices[0].Data, "message"), "private question") {
				t.Fatal("question content leaked")
			}
			first, err := st.AppendEvents(ctx, notices)
			if err != nil || len(first) != 1 || first[0].Cursor == 0 {
				t.Fatalf("persist: %v %v", first, err)
			}
			repeated, err := Events(ctx, st.DB(), []store.Event{event})
			if err != nil {
				t.Fatal(err)
			}
			second, err := st.AppendEvents(ctx, repeated)
			if err != nil || len(second) != 0 {
				t.Fatalf("duplicate: %v %v", second, err)
			}
		})
	}
	_, err := st.DB().Exec(`UPDATE sessions SET ephemeral=1 WHERE agent_id='a' AND id='s'`)
	if err != nil {
		t.Fatal(err)
	}
	notices, err := Events(ctx, st.DB(), []store.Event{{Type: "task.upsert", AgentID: "a", SessionID: "s", Data: map[string]any{"id": "ephemeral", "status": "completed"}}})
	if err != nil || len(notices) != 0 {
		t.Fatal(notices, err)
	}
}

func TestAntigravityAsyncQuestionAndAwaitingInputSuppressFalseCompletion(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity", "name": "Antigravity", "status": "connected"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s-agy", "agent_id": "agy", "title": "开发", "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}

	// Pending async question emits Antigravity prompt notice.
	qNotices, err := Events(ctx, st.DB(), []store.Event{{
		ID: "msg-q", Type: "message.upsert", AgentID: "agy", SessionID: "s-agy",
		Data: map[string]any{
			"id": "q-1", "role": "assistant", "delivery": "async", "answered": false,
			"questions": []map[string]any{{"title": "选择方案？"}},
		},
	}})
	if err != nil || len(qNotices) != 1 || qNotices[0].Data["kind"] != "approval_pending" || qNotices[0].Data["title"] != "Antigravity 等待你的回答" {
		t.Fatalf("unexpected Antigravity question notice: %#v err=%v", qNotices, err)
	}

	// Answered async question emits nothing.
	answeredNotices, err := Events(ctx, st.DB(), []store.Event{{
		ID: "msg-q-done", Type: "message.upsert", AgentID: "agy", SessionID: "s-agy",
		Data: map[string]any{
			"id": "q-2", "role": "assistant", "delivery": "async", "answered": true,
			"questions": []map[string]any{{"title": "选择方案？"}},
		},
	}})
	if err != nil || len(answeredNotices) != 0 {
		t.Fatalf("expected no notice for answered question, got %#v err=%v", answeredNotices, err)
	}

	// Early turn pause for ask_question (awaiting_input=true) must NOT fire task_completed ("会话已完成").
	suppressed, err := Events(ctx, st.DB(), []store.Event{{
		ID: "cmd-pause", Type: "command.upsert", AgentID: "agy", SessionID: "s-agy",
		Data: map[string]any{"id": "turn-pause", "action": "send", "state": "completed", "awaiting_input": true},
	}})
	if err != nil || len(suppressed) != 0 {
		t.Fatalf("expected awaiting_input command to suppress completion notice, got %#v err=%v", suppressed, err)
	}

	// Genuine turn completion still fires task_completed ("会话已完成").
	completed, err := Events(ctx, st.DB(), []store.Event{{
		ID: "cmd-done", Type: "command.upsert", AgentID: "agy", SessionID: "s-agy",
		Data: map[string]any{"id": "turn-done", "action": "send", "state": "completed"},
	}})
	if err != nil || len(completed) != 1 || completed[0].Data["kind"] != "task_completed" || completed[0].Data["title"] != "会话已完成" {
		t.Fatalf("expected genuine completion notice, got %#v err=%v", completed, err)
	}
}

func TestAntigravitySteerHandoffSuppressesPrematureCompletionNotice(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		agentID   string
		agentKind string
		steerAct  string
	}{
		{"local send steer", "agy-local", "antigravity", "send"},
		{"ssh enqueue steer", "agy-ssh", "antigravity-ssh", "enqueue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := testStore(t)
			if _, err := st.UpsertAgent(ctx, map[string]any{"id": tc.agentID, "kind": tc.agentKind, "name": "Antigravity", "status": "connected"}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.UpsertSession(ctx, map[string]any{"id": "s-steer", "agent_id": tc.agentID, "title": "功能迭代", "status": "running", "updated_at": time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := st.CreateCommand(ctx, map[string]any{"id": "cmd-1", "agent_id": tc.agentID, "session_id": "s-steer", "action": "send", "text": "初始任务"}, "accepted"); err != nil {
				t.Fatal(err)
			}
			// User sends a steering/guidance message while cmd-1 is running (starts as received, then accepted).
			if _, _, err := st.CreateCommand(ctx, map[string]any{"id": "cmd-2", "agent_id": tc.agentID, "session_id": "s-steer", "action": tc.steerAct, "text": "引导消息"}, "received"); err != nil {
				t.Fatal(err)
			}

			// Prompt #1 immediately resolves completed on handoff while cmd-2 is still received.
			if _, err := st.SetCommandState(ctx, tc.agentID, "s-steer", "cmd-1", "completed", nil, false); err != nil {
				t.Fatal(err)
			}
			handoffNotices, err := Events(ctx, st.DB(), []store.Event{{
				ID: "ev-handoff-1", Type: "command.upsert", AgentID: tc.agentID, SessionID: "s-steer",
				Data: map[string]any{"id": "cmd-1", "action": "send", "state": "completed"},
			}})
			if err != nil || len(handoffNotices) != 0 {
				t.Fatalf("expected no completion notice during steer handoff (cmd-2 received), got %#v err=%v", handoffNotices, err)
			}

			// Still suppressed when cmd-2 has transitioned to accepted.
			if _, err := st.SetCommandState(ctx, tc.agentID, "s-steer", "cmd-2", "accepted", nil, false); err != nil {
				t.Fatal(err)
			}
			handoffAccepted, err := Events(ctx, st.DB(), []store.Event{{
				ID: "ev-handoff-2", Type: "command.upsert", AgentID: tc.agentID, SessionID: "s-steer",
				Data: map[string]any{"id": "cmd-1", "action": "send", "state": "completed"},
			}})
			if err != nil || len(handoffAccepted) != 0 {
				t.Fatalf("expected no completion notice during steer handoff (cmd-2 accepted), got %#v err=%v", handoffAccepted, err)
			}

			// A separate unstarted queued draft does not block genuine completion of the final steered prompt.
			if _, _, err := st.CreateCommand(ctx, map[string]any{"id": "cmd-queued", "agent_id": tc.agentID, "session_id": "s-steer", "action": "enqueue", "text": "后续排队"}, "queued"); err != nil {
				t.Fatal(err)
			}

			// Final steered prompt cmd-2 genuinely finishes (sessions.status is still "running" until the next session.upsert frame).
			if _, err := st.SetCommandState(ctx, tc.agentID, "s-steer", "cmd-2", "completed", nil, false); err != nil {
				t.Fatal(err)
			}
			finalNotices, err := Events(ctx, st.DB(), []store.Event{{
				ID: "ev-final", Type: "command.upsert", AgentID: tc.agentID, SessionID: "s-steer",
				Data: map[string]any{"id": "cmd-2", "action": tc.steerAct, "state": "completed"},
			}})
			if err != nil || len(finalNotices) != 1 || finalNotices[0].Data["kind"] != "task_completed" || finalNotices[0].Data["title"] != "会话已完成" {
				t.Fatalf("expected exactly one final completion notice, got %#v err=%v", finalNotices, err)
			}

			// Cancelling a queued draft must not fire task_failed ("会话未完成").
			cancelNotices, err := Events(ctx, st.DB(), []store.Event{{
				ID: "ev-cancel-q", Type: "command.upsert", AgentID: tc.agentID, SessionID: "s-steer",
				Data: map[string]any{"id": "cmd-queued", "action": "enqueue", "state": "cancelled"},
			}})
			if err != nil || len(cancelNotices) != 0 {
				t.Fatalf("expected no failure notice when cancelling queued draft, got %#v err=%v", cancelNotices, err)
			}
		})
	}
}

func TestAntigravityFailedSteerWhileOriginalActiveSuppressesFalseFailure(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity", "name": "Antigravity", "status": "connected"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s-fail", "agent_id": "agy", "title": "功能迭代", "status": "running", "updated_at": time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateCommand(ctx, map[string]any{"id": "cmd-orig", "agent_id": "agy", "session_id": "s-fail", "action": "send", "text": "原任务"}, "accepted"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateCommand(ctx, map[string]any{"id": "cmd-steer", "agent_id": "agy", "session_id": "s-fail", "action": "send", "text": "失败引导"}, "failed"); err != nil {
		t.Fatal(err)
	}

	// Failed steer while original turn is still running must not announce session failure.
	notices, err := Events(ctx, st.DB(), []store.Event{{
		ID: "ev-steer-fail", Type: "command.upsert", AgentID: "agy", SessionID: "s-fail",
		Data: map[string]any{"id": "cmd-steer", "action": "send", "state": "failed"},
	}})
	if err != nil || len(notices) != 0 {
		t.Fatalf("expected no failure notice while original prompt is active, got %#v err=%v", notices, err)
	}

	// Explicit superseded/steered flag also suppresses notices.
	supersededNotices, err := Events(ctx, st.DB(), []store.Event{{
		ID: "ev-superseded", Type: "command.upsert", AgentID: "agy", SessionID: "s-fail",
		Data: map[string]any{"id": "cmd-orig", "action": "send", "state": "completed", "superseded": true},
	}})
	if err != nil || len(supersededNotices) != 0 {
		t.Fatalf("expected no notice for superseded command, got %#v err=%v", supersededNotices, err)
	}
}

func browserSubscription(t *testing.T) subscription {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authKey := make([]byte, 16)
	if _, err = rand.Read(authKey); err != nil {
		t.Fatal(err)
	}
	return subscription{Subscription: webpush.Subscription{Endpoint: "https://push.example.test/send/device", Keys: webpush.Keys{Auth: base64.RawURLEncoding.EncodeToString(authKey), P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())}}, Origin: "https://astrorder.example.test", Mobile: true}
}

type httpFunc func(*http.Request) (*http.Response, error)

func (f httpFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestPushPersistenceDeliveryRetryAndRenewal(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	authorizer := auth.New(config.Config{BrowserSecret: "test-secret"}, nil)
	s, err := New(ctx, st, authorizer, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close() // Drive delivery deterministically, without a timer.
	next, err := New(ctx, st, authorizer, nil)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
	if s.keys != next.keys {
		t.Fatal("VAPID changed after restart")
	}
	sub := browserSubscription(t)
	key := subscriptionKey(sub.Endpoint)
	if err := st.SetPreference(ctx, key, sub, true); err != nil {
		t.Fatal(err)
	}
	notice := store.Event{ID: "push-1", Type: EventType, AgentID: "a", SessionID: "s", Data: map[string]any{"key": "push-1", "kind": "task_completed", "title": "完成", "message": "通知测试", "created_at": time.Now().UTC().Format(time.RFC3339Nano)}}
	ev, err := st.AppendEvent(ctx, notice)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	status := 503
	s.client = httpFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		payload, _ := io.ReadAll(r.Body)
		if r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("Authorization") == "" || strings.Contains(string(payload), "通知测试") {
			t.Fatal("push payload not encrypted/authenticated")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if err = s.deliverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.readSubscription(ctx, key, &sub); err != nil {
		t.Fatal(err)
	}
	if sub.Cursor != 0 || sub.Failures != 1 || sub.RetryAt.IsZero() {
		t.Fatalf("failed push advanced: %+v", sub)
	}
	if err = s.deliverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("backoff ignored")
	}
	sub.RetryAt = time.Time{}
	if err = st.SetPreference(ctx, key, sub, true); err != nil {
		t.Fatal(err)
	}
	status = 201
	if err = s.deliverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.readSubscription(ctx, key, &sub); err != nil {
		t.Fatal(err)
	}
	if sub.Cursor != ev.Cursor || sub.Failures != 0 {
		t.Fatalf("successful push cursor=%d", sub.Cursor)
	}
	if err = s.deliverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal("delivered event resent")
	}
	notice.ID = "push-2"
	if _, err = st.AppendEvent(ctx, notice); err != nil {
		t.Fatal(err)
	}
	s.client = httpFunc(func(r *http.Request) (*http.Response, error) {
		renewed := sub
		renewed.Mobile = false
		if err := st.SetPreference(ctx, key, renewed, true); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 410, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if err = s.deliverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.readSubscription(ctx, key, &sub); err != nil {
		t.Fatal("renewal lost", err)
	}
	s.client = httpFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 410, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if err = s.deliverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.readSubscription(ctx, key, &sub); err != sql.ErrNoRows {
		t.Fatalf("expired subscription retained: %v", err)
	}
	public, err := preferences.Read(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(public)
	if strings.Contains(string(raw), s.keys.Private) || strings.Contains(string(raw), "web_push") {
		t.Fatal("push credentials exposed")
	}
}

func TestPushAPIAndBoundaryValidation(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	s, err := New(ctx, st, auth.New(config.Config{BrowserSecret: "test-secret"}, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sub := browserSubscription(t)
	raw, _ := json.Marshal(sub)
	call := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", pushPath, "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("GET", pushPath, "", "test-secret"); w.Code != 200 || strings.Contains(w.Body.String(), s.keys.Private) {
		t.Fatal(w.Body.String())
	}
	if w := call("PUT", pushPath, string(raw), "test-secret"); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var stored subscription
	if err := s.readSubscription(ctx, subscriptionKey(sub.Endpoint), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Cursor != 0 || !stored.Mobile {
		t.Fatal("subscription not saved")
	}
	for _, endpoint := range []string{"http://push.example.test", "https://127.0.0.1/push", "https://[::1]/push", "https://10.0.0.1/push", "https://100.64.0.1/push", "https://user:pass@push.example.test", "https://push.example.test:8443"} {
		bad := sub.Subscription
		bad.Endpoint = endpoint
		if validateSubscription(bad, sub.Origin, sub.Origin) == nil {
			t.Fatalf("accepted %s", endpoint)
		}
	}
	if validateSubscription(sub.Subscription, sub.Origin, "https://evil.test") == nil {
		t.Fatal("cross origin accepted")
	}
	if publicIP(net.ParseIP("192.168.1.1")) || !publicIP(net.ParseIP("8.8.8.8")) {
		t.Fatal("public address check")
	}
	if w := call("DELETE", pushPath, string(raw), "test-secret"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := call("POST", pushPath+"/test", string(raw), "test-secret"); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestResolvedAndExpiredQuestionsAreNotPushed(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	s := &Service{store: st}
	n := Notice{Source: "message.upsert", Kind: "approval_pending", AgentID: "a", SessionID: "s", TargetID: "q", CreatedAt: time.Now()}
	if ok, err := s.stillRelevant(ctx, n); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, _, err := st.CreateCommand(ctx, map[string]any{"id": "answer", "agent_id": "a", "session_id": "s", "action": "send", "text": "answer", "target_id": "q"}, "completed"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.stillRelevant(ctx, n); err != nil || ok {
		t.Fatal("answered question", ok, err)
	}
	n.TargetID = "new"
	n.CreatedAt = time.Now().Add(-6 * time.Minute)
	if ok, err := s.stillRelevant(ctx, n); err != nil || ok {
		t.Fatal("expired question", ok, err)
	}
}

func TestLatestNoticesIgnoreSessionMetadataAndRespectSnapshotCursor(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	first, err := st.AppendEvent(ctx, store.Event{ID: "n1", Type: EventType, AgentID: "a", SessionID: "s", Data: map[string]any{"key": "n1", "agent_id": "a", "session_id": "s"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.AppendEvent(ctx, store.Event{ID: "metadata", Type: "session.upsert", AgentID: "a", SessionID: "s", Data: map[string]any{"id": "s", "agent_id": "a", "status": "error", "updated_at": "2099-01-01T00:00:00Z"}}); err != nil {
		t.Fatal(err)
	}
	rows, err := Latest(ctx, st, first.Cursor+1)
	if err != nil || len(rows) != 1 || rows[0]["key"] != "n1" || rows[0]["cursor"] != first.Cursor {
		t.Fatalf("metadata became unread: %v %v", rows, err)
	}
	second, err := st.AppendEvent(ctx, store.Event{ID: "n2", Type: EventType, AgentID: "a", SessionID: "s", Data: map[string]any{"key": "n2", "agent_id": "a", "session_id": "s"}})
	if err != nil {
		t.Fatal(err)
	}
	rows, err = Latest(ctx, st, first.Cursor)
	if err != nil || len(rows) != 1 || rows[0]["key"] != "n1" {
		t.Fatal("snapshot skipped an unseen event", rows, err)
	}
	rows, err = Latest(ctx, st, second.Cursor)
	if err != nil || len(rows) != 1 || rows[0]["key"] != "n2" {
		t.Fatal(rows, err)
	}
}

func TestIMOriginatedRepliesAreMarkedSilentInAppAndSkippedByLatestAndPush(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity-ssh", "name": "WSL AGY", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s-im", "agent_id": "agy", "title": "hi", "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}

	// 1. Command ID with "im-" prefix automatically marks task_completed as silent_in_app=true.
	imNotices, err := Events(ctx, st.DB(), []store.Event{
		{
			ID: "e-im-cmd", Type: "command.upsert", AgentID: "agy", SessionID: "s-im",
			Data: map[string]any{"id": "im-abc123", "action": "send", "state": "completed"},
		},
	})
	if err != nil || len(imNotices) != 1 {
		t.Fatalf("expected 1 notice for im- command, got len=%d err=%v", len(imNotices), err)
	}
	if silent, _ := imNotices[0].Data["silent_in_app"].(bool); !silent {
		t.Fatalf("expected silent_in_app=true for im- command, got %+v", imNotices[0].Data)
	}

	// 2. Registered InAppSuppressor marks task_completed silent_in_app=true even for native turn IDs (e.g. Codex/Hermes),
	//    while leaving approval_pending visible inside Astrorder.
	SetInAppSuppressor(func(agentID, sessionID, kind, _, _ string) bool {
		return agentID == "a" && sessionID == "s" && (kind == "task_completed" || kind == "task_failed")
	})
	defer SetInAppSuppressor(nil)

	suppressedNotices, err := Events(ctx, st.DB(), []store.Event{
		{
			ID: "e-codex-turn", Type: "codex.notification", AgentID: "a", SessionID: "s",
			Data: map[string]any{"frame": map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "turn-native-1", "status": "completed"}}}},
		},
		{
			ID: "e-approval", Type: "approval.upsert", AgentID: "a", SessionID: "s",
			Data: map[string]any{"id": "ap-1", "state": "pending", "turn_id": "turn-native-1"},
		},
	})
	if err != nil || len(suppressedNotices) != 2 {
		t.Fatalf("expected 2 notices, got len=%d err=%v", len(suppressedNotices), err)
	}
	if silent, _ := suppressedNotices[0].Data["silent_in_app"].(bool); !silent {
		t.Fatalf("expected silent_in_app=true on suppressed task_completed, got %+v", suppressedNotices[0].Data)
	}
	if silent, _ := suppressedNotices[1].Data["silent_in_app"].(bool); silent {
		t.Fatalf("approval_pending must remain visible in-app, got %+v", suppressedNotices[1].Data)
	}

	// 3. Latest() excludes silent_in_app notices so bootstrap never resurrects unread badges for IM replies.
	if _, err := st.AppendEvent(ctx, imNotices[0]); err != nil {
		t.Fatal(err)
	}
	latest, err := Latest(ctx, st, 999999)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range latest {
		if row["key"] == imNotices[0].ID {
			t.Fatalf("Latest() must exclude silent_in_app notice: %+v", row)
		}
	}

	// 4. Web Push stillRelevant skips silent_in_app notices.
	pushSvc := &Service{store: st}
	deliver, err := pushSvc.stillRelevant(ctx, Notice{
		Kind:        "task_completed",
		AgentID:     "agy",
		SessionID:   "s-im",
		CreatedAt:   time.Now(),
		SilentInApp: true,
	})
	if err != nil || deliver {
		t.Fatalf("Web Push must skip silent_in_app notice, got deliver=%v err=%v", deliver, err)
	}
}

func TestCompletionInAppAllowlistSilencesNonComposerButKeepsErrorsAndApprovals(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-delegated", "agent_id": "a", "title": "可信空间实施关注点与集团制度对标",
		"status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339Nano),
	})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "s-user", "agent_id": "a", "title": "我手动发起的会话",
		"status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339Nano),
	})

	SetCompletionInAppAllowlist(func(agentID, sessionID, turnID, source string) bool {
		return agentID == "a" && sessionID == "s-user"
	})
	defer SetCompletionInAppAllowlist(nil)

	notices, err := Events(ctx, st.DB(), []store.Event{
		{
			ID: "e-del-done", Type: "codex.notification", AgentID: "a", SessionID: "s-delegated",
			Data: map[string]any{"frame": map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "t-del-1", "status": "completed"}}}},
		},
		{
			ID: "e-del-fail", Type: "codex.notification", AgentID: "a", SessionID: "s-delegated",
			Data: map[string]any{"frame": map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "t-del-2", "status": "failed"}}}},
		},
		{
			ID: "e-del-ap", Type: "approval.upsert", AgentID: "a", SessionID: "s-delegated",
			Data: map[string]any{"id": "ap-del-1", "state": "pending", "turn_id": "t-del-3"},
		},
		{
			ID: "e-user-done", Type: "codex.notification", AgentID: "a", SessionID: "s-user",
			Data: map[string]any{"frame": map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "t-user-1", "status": "completed"}}}},
		},
	})
	if err != nil || len(notices) != 4 {
		t.Fatalf("expected 4 notices, got %d err=%v", len(notices), err)
	}

	// 1. Delegated completion is silenced in-app & skipped by IM proactive forwarder.
	if silent, _ := notices[0].Data["silent_in_app"].(bool); !silent || notices[0].Data["origin"] != "non_composer" || notices[0].Data["skip_im_forward"] != true {
		t.Fatalf("expected non-composer task_completed to be silent_in_app & skip_im_forward, got %+v", notices[0].Data)
	}
	// 2. Delegated failure STILL alerts the user in-app.
	if silent, _ := notices[1].Data["silent_in_app"].(bool); silent || notices[1].Data["kind"] != "task_failed" {
		t.Fatalf("expected non-composer task_failed to remain visible in-app, got %+v", notices[1].Data)
	}
	// 3. Delegated approval/question STILL alerts the user in-app.
	if silent, _ := notices[2].Data["silent_in_app"].(bool); silent || notices[2].Data["kind"] != "approval_pending" {
		t.Fatalf("expected non-composer approval_pending to remain visible in-app, got %+v", notices[2].Data)
	}
	// 4. Composer-initiated completion alerts the user in-app and is tagged origin=composer.
	if silent, _ := notices[3].Data["silent_in_app"].(bool); silent || notices[3].Data["origin"] != "composer" {
		t.Fatalf("expected composer task_completed to alert in-app with origin=composer, got %+v", notices[3].Data)
	}

	// 5. Latest() returns composer completion + non-composer error/approval, never non-composer completion.
	for _, n := range notices {
		if _, err := st.AppendEvent(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	latest, err := Latest(ctx, st, 999999)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range latest {
		if row["key"] == notices[0].ID {
			t.Fatalf("Latest() must exclude silenced non-composer completion: %+v", row)
		}
	}
	foundUserDone := false
	for _, row := range latest {
		if row["key"] == notices[3].ID {
			foundUserDone = true
		}
	}
	if !foundUserDone {
		t.Fatalf("Latest() must retain composer-initiated completion notice: %+v", latest)
	}
}

func TestLatestNoticesSurviveEventsRollingRetentionPruningAndExcludeArchived(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenWithOptions(filepath.Join(t.TempDir(), "retention.db"), store.Options{
		SchemaMode:     store.SchemaMigrate,
		EventRetention: 5,
	})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity-ssh", "name": "AGY", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-user", "agent_id": "agy", "title": "普通用户会话", "status": "idle",
		"updated_at": time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-noosphere", "agent_id": "agy", "title": "识海 · 工作", "workspace": "/home/luwei/.astrorder/noosphere-realms/work",
		"status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}

	userNotice, err := st.AppendEvent(ctx, store.Event{
		ID: "notice-user-1", Type: EventType, AgentID: "agy", SessionID: "s-user",
		Data: map[string]any{"key": "notice-user-1", "kind": "task_completed", "origin": "composer", "agent_id": "agy", "session_id": "s-user", "title": "会话已完成"},
	})
	if err != nil || userNotice == nil {
		t.Fatalf("append user notice: %v", err)
	}
	realmNotice, err := st.AppendEvent(ctx, store.Event{
		ID: "notice-realm-1", Type: EventType, AgentID: "agy", SessionID: "s-noosphere",
		Data: map[string]any{"key": "notice-realm-1", "kind": "task_completed", "origin": "composer", "agent_id": "agy", "session_id": "s-noosphere", "title": "会话已完成"},
	})
	if err != nil || realmNotice == nil {
		t.Fatalf("append realm notice: %v", err)
	}

	// Emit a silent scheduled-patrol notice on s-user plus 20 noisy events so
	// the events table (retention=5) completely purges both notification.created rows.
	if _, err := st.AppendEvent(ctx, store.Event{
		ID: "notice-user-silent", Type: EventType, AgentID: "agy", SessionID: "s-user",
		Data: map[string]any{"key": "notice-user-silent", "kind": "task_completed", "origin": "non_composer", "silent_in_app": true, "agent_id": "agy", "session_id": "s-user"},
	}); err != nil {
		t.Fatal(err)
	}
	var lastCursor int64
	for i := 0; i < 20; i++ {
		ev, aErr := st.AppendEvent(ctx, store.Event{
			ID:        fmt.Sprintf("noise-%d", i),
			Type:      "session.upsert",
			AgentID:   "agy",
			SessionID: "s-user",
			Data:      map[string]any{"id": "s-user", "agent_id": "agy", "status": "idle"},
		})
		if aErr != nil {
			t.Fatal(aErr)
		}
		lastCursor = ev.Cursor
	}

	// Confirm the raw events table actually pruned the original notification rows.
	rawRows, err := st.QueryRows(ctx, `SELECT count(*) AS cnt FROM events WHERE type=?`, EventType)
	if err != nil {
		t.Fatal(err)
	}
	if cnt, _ := rawRows[0]["cnt"].(int64); cnt != 0 {
		t.Fatalf("expected events table to have pruned old notification.created rows, got cnt=%d", cnt)
	}

	// Latest() MUST still return both non-silent notices (ordinary + Noosphere realm).
	SetCompletionInAppAllowlist(func(agentID, sessionID, turnID, source string) bool { return true })
	defer SetCompletionInAppAllowlist(nil)

	latest, err := Latest(ctx, st, lastCursor)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]int64{}
	for _, row := range latest {
		key, _ := row["key"].(string)
		cursor, _ := row["cursor"].(int64)
		found[key] = cursor
	}
	if found["notice-user-1"] != userNotice.Cursor {
		t.Fatalf("expected ordinary user notice to survive events pruning, got %+v", found)
	}
	if found["notice-realm-1"] != realmNotice.Cursor {
		t.Fatalf("expected Noosphere realm notice to survive events pruning, got %+v", found)
	}

	// Archiving s-user excludes it from Latest() while keeping s-noosphere intact.
	if _, err := st.UpdateSession(ctx, "agy", "s-user", map[string]any{"archived": true, "archived_at": time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	latestAfterArchive, err := Latest(ctx, st, lastCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(latestAfterArchive) != 1 || latestAfterArchive[0]["key"] != "notice-realm-1" {
		t.Fatalf("expected archived session to be excluded from Latest(), got %+v", latestAfterArchive)
	}
}

func TestAntigravityStaleHistoricalAcceptedCommandDoesNotBlockCompletionNotice(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity-ssh", "name": "AGY SSH", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-zombie", "agent_id": "agy", "title": "功能迭代", "status": "running",
		"updated_at": time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}

	// Seed an orphaned historical "send" command stuck in "accepted" from weeks ago.
	if _, _, err := st.CreateCommand(ctx, map[string]any{
		"id": "cmd-zombie-old", "agent_id": "agy", "session_id": "s-zombie", "action": "send", "text": "旧任务",
	}, "accepted"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, `UPDATE commands SET created_at='2026-11-23 12:23:03', updated_at='2026-11-23 12:23:03' WHERE id='cmd-zombie-old'`); err != nil {
		t.Fatal(err)
	}

	// Today's new user command completes cleanly.
	if _, _, err := st.CreateCommand(ctx, map[string]any{
		"id": "cmd-today-done", "agent_id": "agy", "session_id": "s-zombie", "action": "send", "text": "新任务",
	}, "completed"); err != nil {
		t.Fatal(err)
	}

	notices, err := Events(ctx, st.DB(), []store.Event{{
		ID: "ev-today-done", Type: "command.upsert", AgentID: "agy", SessionID: "s-zombie",
		Data: map[string]any{"id": "cmd-today-done", "action": "send", "state": "completed"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(notices) != 1 || notices[0].Data["kind"] != "task_completed" || notices[0].Data["turn_id"] != "cmd-today-done" {
		t.Fatalf("stale historical accepted command must not block newer completion notice, got %+v", notices)
	}

	// Today's failed command must also alert even with the 17-day-old zombie row present.
	if _, _, err := st.CreateCommand(ctx, map[string]any{
		"id": "cmd-today-fail", "agent_id": "agy", "session_id": "s-zombie", "action": "send", "text": "失败任务",
	}, "failed"); err != nil {
		t.Fatal(err)
	}
	failNotices, err := Events(ctx, st.DB(), []store.Event{{
		ID: "ev-today-fail", Type: "command.upsert", AgentID: "agy", SessionID: "s-zombie",
		Data: map[string]any{"id": "cmd-today-fail", "action": "send", "state": "failed"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(failNotices) != 1 || failNotices[0].Data["kind"] != "task_failed" {
		t.Fatalf("stale historical accepted command must not block newer failure notice, got %+v", failNotices)
	}
}

func TestNoosphereProactiveMessageWebPushPrivacyAndReadGate(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	authorizer := auth.New(config.Config{BrowserSecret: "test-secret"}, nil)
	s, err := New(ctx, st, authorizer, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	sub := browserSubscription(t)
	key := subscriptionKey(sub.Endpoint)
	if err := st.SetPreference(ctx, key, sub, true); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	insertMsg := func(id, role, replyTo string, readAt int64) {
		t.Helper()
		if _, err := st.DB().ExecContext(ctx,
			`INSERT INTO noosphere_messages (mailbox,id,topic_id,realm_id,title,body,role,reply_to,origin,created_at,read_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			"box1", id, "topic1", "realm_work", "机密主题标题", "绝对禁止外泄的私人正文", role, replyTo, "惦记", now, readAt); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AppendEvent(ctx, store.Event{ID: "noosphere.message.created:" + id, Type: noosphereMessageEventType, Data: map[string]any{"message_id": id}}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Unread proactive assistant message -> MUST push, with privacy-safe notice only.
	insertMsg("msg_unread", "assistant", "", 0)
	// 2. Already read proactive message -> MUST NOT push.
	insertMsg("msg_read", "assistant", "", now)
	// 3. User quoted reply -> MUST NOT push.
	insertMsg("reply_user", "user", "msg_unread", now)
	// 4. Assistant answer to user reply -> MUST NOT push.
	insertMsg("answer_reply", "assistant", "reply_user", 0)

	// Verify notice helper never includes private title or body.
	n, ok, err := s.noosphereMessageNotice(ctx, map[string]any{"message_id": "msg_unread"})
	if err != nil || !ok {
		t.Fatalf("noosphereMessageNotice(msg_unread) = (%+v, %v, %v)", n, ok, err)
	}
	if strings.Contains(n.Title+n.Message, "机密") || strings.Contains(n.Title+n.Message, "私人正文") {
		t.Fatalf("private text leaked into push notice: %+v", n)
	}
	if got := noticePath(n, true); got != "/mobile" {
		t.Fatalf("mobile noticePath = %q, want /mobile", got)
	}
	if got := noticePath(n, false); got != "/" {
		t.Fatalf("desktop noticePath = %q, want /", got)
	}

	calls := 0
	s.client = httpFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Content-Encoding") != "aes128gcm" {
			t.Fatal("push payload not encrypted")
		}
		return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if err := s.deliverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 web push (unread proactive assistant only), got %d", calls)
	}
}
