package projection_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/projection"
	"astrorder.dev/app-server/internal/store"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestPrivateNoosphereSelfEventsNeverLeakToPublicHub(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "local-codex",
		"kind":          "codex",
		"name":          "Codex 本地",
		"status":        "ready",
		"capabilities":  map[string]any{},
		"control_state": "owned",
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	const daemonID = "daemon-priv-1"
	frames := []*sessiondv1.EventStreamFrame{
		{
			Frame: &sessiondv1.EventStreamFrame_Snapshot{
				Snapshot: &sessiondv1.StateSnapshot{
					DaemonId: daemonID,
					Sessions: []*sessiondv1.SessionSnapshot{
						{Session: &sessiondv1.SessionRef{AgentId: strPtr("local-codex"), SessionId: "self-private-1"}, ReplayThroughSeqId: 0},
					},
				},
			},
		},
		{
			Frame: &sessiondv1.EventStreamFrame_LiveReady{
				LiveReady: &sessiondv1.LiveReady{
					DaemonId: daemonID,
					Watermarks: []*sessiondv1.SessionWatermark{
						{Session: &sessiondv1.SessionRef{SessionId: "self-private-1"}, ReplayThroughSeqId: 0},
					},
				},
			},
		},
		{
			Frame: &sessiondv1.EventStreamFrame_Live{
				Live: &sessiondv1.EventEnvelope{
					DaemonId:  daemonID,
					Session:   &sessiondv1.SessionRef{AgentId: strPtr("local-codex"), SessionId: "self-private-1"},
					SeqId:     1,
					EventType: "connector.event",
					NativePayload: makeNativePayload(map[string]any{
						"agent_id": "local-codex",
						"type":     "session.upsert",
						"data": map[string]any{
							"id":        "self-private-1",
							"agent_id":  "local-codex",
							"title":     "Codex 自动标题",
							"workspace": "/home/luwei/.astrorder/noosphere-self",
							"status":    "running",
							"ephemeral": false,
						},
					}),
				},
			},
		},
		{
			Frame: &sessiondv1.EventStreamFrame_Live{
				Live: &sessiondv1.EventEnvelope{
					DaemonId:  daemonID,
					Session:   &sessiondv1.SessionRef{AgentId: strPtr("local-codex"), SessionId: "self-private-1"},
					SeqId:     2,
					EventType: "connector.event",
					NativePayload: makeNativePayload(map[string]any{
						"agent_id": "local-codex",
						"type":     "message.upsert",
						"data": map[string]any{
							"id":         "msg-priv-1",
							"agent_id":   "local-codex",
							"session_id": "self-private-1",
							"role":       "assistant",
							"kind":       "message",
							"text":       "高度私密的心室思考内容",
						},
					}),
				},
			},
		},
	}

	addr, stopServer := startFakeEventsServer(t, &fakeEventsServer{daemonID: daemonID, frames: frames})
	defer stopServer()

	client, err := daemonclient.Dial(ctx, daemonclient.Config{
		Target:         addr,
		Credential:     "test-credential",
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	pub := &testPublisher{}
	proj, err := projection.New(client, st, pub)
	if err != nil {
		t.Fatal(err)
	}

	runCtx, runCancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- proj.Run(runCtx) }()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if row, _ := st.GetSession(ctx, "local-codex", "self-private-1"); row != nil {
			if cp, _ := st.GetCheckpoint(ctx, daemonID, "self-private-1"); cp >= 2 {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	runCancel()
	<-done

	if pub.count() != 0 {
		t.Fatalf("expected 0 public EventHub events for noosphere-self session, got %d", pub.count())
	}
	row, err := st.GetSession(ctx, "local-codex", "self-private-1")
	if err != nil || row == nil {
		t.Fatalf("expected private session row persisted internally, got %+v %v", row, err)
	}
	if row["ephemeral"] != true || row["native_kind"] != store.PrivateNoosphereSelfKind {
		t.Fatalf("expected forced ephemeral=true & native_kind=noosphere_self, got %+v", row)
	}
	listed, err := st.ListSessions(ctx, "")
	if err != nil || len(listed) != 0 {
		t.Fatalf("expected private session excluded from ListSessions, got %+v %v", listed, err)
	}
}
