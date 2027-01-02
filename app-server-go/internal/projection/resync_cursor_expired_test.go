package projection_test

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/projection"
	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc"
)

func TestCursorExpiredRetentionRecovery(t *testing.T) {
	t.Run("uncheckpointed stream pruned after snapshot", func(t *testing.T) {
		epoch := "epoch-pruned-fresh"
		h := startRetiredHarness(t, epoch, nil)
		fake := &fakeEventsServer{daemonID: epoch}
		fake.subscribe = func(req *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			attempt := h.attempts.Add(1)
			cursors := make(map[string]int64, len(req.Cursors))
			for _, cur := range req.Cursors {
				cursors[cur.Session.GetSessionId()] = cur.AfterSeqId
			}
			// Path B: daemon sends Snapshot first, then discovers during ReplayPage
			// that frames 1..500 were pruned (min_seq=501, through=503) while after=0.
			if attempt == 1 {
				if cursors["pruned-stream"] != 0 {
					t.Errorf("expected initial cursor 0, got %d", cursors["pruned-stream"])
				}
				if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Snapshot{Snapshot: &pb.StateSnapshot{
					DaemonId: epoch,
					Sessions: []*pb.SessionSnapshot{
						{Session: &pb.SessionRef{SessionId: "pruned-stream"}, MinSeqId: 501, ReplayThroughSeqId: 503},
					},
				}}}); err != nil {
					return err
				}
				return stream.Send(resyncFrame("pruned-stream", 0, 501, 503, pb.ResyncReason_RESYNC_REASON_CURSOR_EXPIRED, nil))
			}

			if cursors["pruned-stream"] != 500 {
				t.Errorf("expected fast-forwarded cursor 500 on attempt %d, got %d", attempt, cursors["pruned-stream"])
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Snapshot{Snapshot: &pb.StateSnapshot{
				DaemonId: epoch,
				Sessions: []*pb.SessionSnapshot{
					{Session: &pb.SessionRef{SessionId: "pruned-stream"}, MinSeqId: 501, ReplayThroughSeqId: 503},
				},
			}}}); err != nil {
				return err
			}
			for seq := int64(501); seq <= 503; seq++ {
				if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Replay{Replay: &pb.EventEnvelope{
					DaemonId:      epoch,
					Session:       &pb.SessionRef{SessionId: "pruned-stream"},
					SeqId:         seq,
					EventType:     "ping",
					NativePayload: makeNativePayload(map[string]any{}),
				}}}); err != nil {
					return err
				}
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_LiveReady{LiveReady: &pb.LiveReady{
				DaemonId: epoch,
				Watermarks: []*pb.SessionWatermark{
					{Session: &pb.SessionRef{SessionId: "pruned-stream"}, ReplayThroughSeqId: 503},
				},
			}}}); err != nil {
				return err
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Live{Live: &pb.EventEnvelope{
				DaemonId:      epoch,
				Session:       &pb.SessionRef{SessionId: "pruned-stream"},
				SeqId:         504,
				EventType:     "ping",
				NativePayload: makeNativePayload(map[string]any{}),
			}}}); err != nil {
				return err
			}
			<-stream.Context().Done()
			return stream.Context().Err()
		}

		h.run(t, fake)
		h.waitSettled(t, true)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cp, err := h.store.GetCheckpoint(context.Background(), epoch, "pruned-stream"); err == nil && cp == 504 {
				h.cancel()
				<-h.done
				if h.attempts.Load() != 2 {
					t.Fatalf("expected 2 subscription attempts, got %d", h.attempts.Load())
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cp, err := h.store.GetCheckpoint(context.Background(), epoch, "pruned-stream")
		t.Fatalf("live frame 504 did not commit after recovery: cp=%d err=%v", cp, err)
	})

	t.Run("checkpointed stream pruned before snapshot", func(t *testing.T) {
		epoch := "epoch-pruned-checkpointed"
		h := startRetiredHarness(t, epoch, map[string]int64{"heavy-codex": 200, "healthy": 7})
		fake := &fakeEventsServer{daemonID: epoch}
		fake.subscribe = func(req *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			attempt := h.attempts.Add(1)
			cursors := make(map[string]int64, len(req.Cursors))
			for _, cur := range req.Cursors {
				cursors[cur.Session.GetSessionId()] = cur.AfterSeqId
			}
			if attempt == 1 {
				return stream.Send(resyncFrame("heavy-codex", 200, 501, 502, pb.ResyncReason_RESYNC_REASON_CURSOR_EXPIRED, nil))
			}
			if cursors["heavy-codex"] != 500 || cursors["healthy"] != 7 {
				t.Errorf("unexpected cursors after recovery: %+v", cursors)
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Snapshot{Snapshot: &pb.StateSnapshot{
				DaemonId: epoch,
				Sessions: []*pb.SessionSnapshot{
					{Session: &pb.SessionRef{SessionId: "heavy-codex"}, MinSeqId: 501, ReplayThroughSeqId: 502},
					{Session: &pb.SessionRef{SessionId: "healthy"}, MinSeqId: 1, ReplayThroughSeqId: 7},
				},
			}}}); err != nil {
				return err
			}
			for seq := int64(501); seq <= 502; seq++ {
				if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Replay{Replay: &pb.EventEnvelope{
					DaemonId:      epoch,
					Session:       &pb.SessionRef{SessionId: "heavy-codex"},
					SeqId:         seq,
					EventType:     "ping",
					NativePayload: makeNativePayload(map[string]any{}),
				}}}); err != nil {
					return err
				}
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_LiveReady{LiveReady: &pb.LiveReady{
				DaemonId: epoch,
				Watermarks: []*pb.SessionWatermark{
					{Session: &pb.SessionRef{SessionId: "heavy-codex"}, ReplayThroughSeqId: 502},
					{Session: &pb.SessionRef{SessionId: "healthy"}, ReplayThroughSeqId: 7},
				},
			}}}); err != nil {
				return err
			}
			<-stream.Context().Done()
			return stream.Context().Err()
		}

		h.run(t, fake)
		h.waitSettled(t, true)
		h.cancel()
		<-h.done
		cp, err := h.store.GetCheckpoint(context.Background(), epoch, "heavy-codex")
		if err != nil || cp != 502 {
			t.Fatalf("expected checkpoint 502, got %d err=%v", cp, err)
		}
		if h.attempts.Load() != 2 {
			t.Fatalf("expected 2 subscription attempts, got %d", h.attempts.Load())
		}
	})

	t.Run("all frames pruned by retention recovers to committed through", func(t *testing.T) {
		epoch := "epoch-pruned-all"
		h := startRetiredHarness(t, epoch, map[string]int64{"aged-stream": 50})
		fake := &fakeEventsServer{daemonID: epoch}
		fake.subscribe = func(req *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			attempt := h.attempts.Add(1)
			cursors := make(map[string]int64, len(req.Cursors))
			for _, cur := range req.Cursors {
				cursors[cur.Session.GetSessionId()] = cur.AfterSeqId
			}
			if attempt == 1 {
				// journal.Page reports MinSeq = max_seq + 1 when all frames were evicted.
				return stream.Send(resyncFrame("aged-stream", 50, 1201, 1200, pb.ResyncReason_RESYNC_REASON_CURSOR_EXPIRED, nil))
			}
			if cursors["aged-stream"] != 1200 {
				t.Errorf("expected cursor 1200 after full-prune recovery, got %d", cursors["aged-stream"])
			}
			for _, frame := range successFrames(epoch, "aged-stream", 1200) {
				if err := stream.Send(frame); err != nil {
					return err
				}
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Live{Live: &pb.EventEnvelope{
				DaemonId:      epoch,
				Session:       &pb.SessionRef{SessionId: "aged-stream"},
				SeqId:         1201,
				EventType:     "ping",
				NativePayload: makeNativePayload(map[string]any{}),
			}}}); err != nil {
				return err
			}
			<-stream.Context().Done()
			return stream.Context().Err()
		}

		h.run(t, fake)
		h.waitSettled(t, true)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cp, err := h.store.GetCheckpoint(context.Background(), epoch, "aged-stream"); err == nil && cp == 1201 {
				h.cancel()
				<-h.done
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cp, err := h.store.GetCheckpoint(context.Background(), epoch, "aged-stream")
		t.Fatalf("live frame 1201 did not commit after full-prune recovery: cp=%d err=%v", cp, err)
	})

	t.Run("mid-replay retention eviction recovers from latest applied seq", func(t *testing.T) {
		epoch := "epoch-mid-replay-prune"
		h := startRetiredHarness(t, epoch, nil)
		fake := &fakeEventsServer{daemonID: epoch}
		fake.subscribe = func(req *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			attempt := h.attempts.Add(1)
			cursors := make(map[string]int64, len(req.Cursors))
			for _, cur := range req.Cursors {
				cursors[cur.Session.GetSessionId()] = cur.AfterSeqId
			}
			if attempt == 1 {
				if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Snapshot{Snapshot: &pb.StateSnapshot{
					DaemonId: epoch,
					Sessions: []*pb.SessionSnapshot{
						{Session: &pb.SessionRef{SessionId: "mid-prune"}, MinSeqId: 1, ReplayThroughSeqId: 6},
					},
				}}}); err != nil {
					return err
				}
				for seq := int64(1); seq <= 2; seq++ {
					if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Replay{Replay: &pb.EventEnvelope{
						DaemonId:      epoch,
						Session:       &pb.SessionRef{SessionId: "mid-prune"},
						SeqId:         seq,
						EventType:     "ping",
						NativePayload: makeNativePayload(map[string]any{}),
					}}}); err != nil {
						return err
					}
				}
				// Between page 1 and page 2, daemon pruned seq 1..4 so MinSeq is now 5.
				return stream.Send(resyncFrame("mid-prune", 2, 5, 6, pb.ResyncReason_RESYNC_REASON_CURSOR_EXPIRED, nil))
			}

			if cursors["mid-prune"] != 4 {
				t.Errorf("expected cursor 4 after mid-replay prune, got %d", cursors["mid-prune"])
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Snapshot{Snapshot: &pb.StateSnapshot{
				DaemonId: epoch,
				Sessions: []*pb.SessionSnapshot{
					{Session: &pb.SessionRef{SessionId: "mid-prune"}, MinSeqId: 5, ReplayThroughSeqId: 6},
				},
			}}}); err != nil {
				return err
			}
			for seq := int64(5); seq <= 6; seq++ {
				if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Replay{Replay: &pb.EventEnvelope{
					DaemonId:      epoch,
					Session:       &pb.SessionRef{SessionId: "mid-prune"},
					SeqId:         seq,
					EventType:     "ping",
					NativePayload: makeNativePayload(map[string]any{}),
				}}}); err != nil {
					return err
				}
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_LiveReady{LiveReady: &pb.LiveReady{
				DaemonId: epoch,
				Watermarks: []*pb.SessionWatermark{
					{Session: &pb.SessionRef{SessionId: "mid-prune"}, ReplayThroughSeqId: 6},
				},
			}}}); err != nil {
				return err
			}
			<-stream.Context().Done()
			return stream.Context().Err()
		}

		h.run(t, fake)
		h.waitSettled(t, true)
		h.cancel()
		<-h.done
		cp, err := h.store.GetCheckpoint(context.Background(), epoch, "mid-prune")
		if err != nil || cp != 6 {
			t.Fatalf("expected checkpoint 6 after mid-replay recovery, got %d err=%v", cp, err)
		}
	})
}

func TestCursorExpiredGuardrailsStayFatal(t *testing.T) {
	t.Run("cursor ahead of daemon watermark resets checkpoint and marks history stale", func(t *testing.T) {
		epoch := "epoch-cursor-ahead"
		h := startRetiredHarness(t, epoch, map[string]int64{"ahead-stream": 50})
		if _, err := h.store.UpsertSession(context.Background(), map[string]any{
			"id":            "ahead-stream",
			"agent_id":      "agent-1",
			"title":         "Ahead Stream",
			"status":        "idle",
			"history_state": "available",
			"updated_at":    "2026-12-30T00:00:00Z",
		}); err != nil {
			t.Fatal(err)
		}
		fake := &fakeEventsServer{daemonID: epoch}
		fake.subscribe = func(req *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			attempt := h.attempts.Add(1)
			cursors := make(map[string]int64, len(req.Cursors))
			for _, cur := range req.Cursors {
				cursors[cur.Session.GetSessionId()] = cur.AfterSeqId
			}
			if attempt == 1 {
				if cursors["ahead-stream"] != 50 {
					t.Errorf("expected initial cursor 50, got %d", cursors["ahead-stream"])
				}
				return stream.Send(resyncFrame("ahead-stream", 50, 1, 40, pb.ResyncReason_RESYNC_REASON_CURSOR_EXPIRED, nil))
			}
			if cursors["ahead-stream"] != 40 {
				t.Errorf("expected reset cursor 40 on attempt %d, got %d", attempt, cursors["ahead-stream"])
			}
			for _, frame := range successFrames(epoch, "ahead-stream", 40) {
				if err := stream.Send(frame); err != nil {
					return err
				}
			}
			if err := stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Live{Live: &pb.EventEnvelope{
				DaemonId:      epoch,
				Session:       &pb.SessionRef{SessionId: "ahead-stream"},
				SeqId:         41,
				EventType:     "ping",
				NativePayload: makeNativePayload(map[string]any{}),
			}}}); err != nil {
				return err
			}
			<-stream.Context().Done()
			return stream.Context().Err()
		}
		h.run(t, fake)
		h.waitSettled(t, true)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cp, err := h.store.GetCheckpoint(context.Background(), epoch, "ahead-stream"); err == nil && cp == 41 {
				h.cancel()
				<-h.done
				if h.attempts.Load() != 2 {
					t.Fatalf("expected 2 subscription attempts, got %d", h.attempts.Load())
				}
				sess, err := h.store.GetSession(context.Background(), "agent-1", "ahead-stream")
				if err != nil || sess == nil || sess["history_state"] != "stale" {
					t.Fatalf("expected session history_state='stale', got %+v err=%v", sess, err)
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cp, _ := h.store.GetCheckpoint(context.Background(), epoch, "ahead-stream")
		t.Fatalf("live frame 41 did not commit after ahead-cursor reset: cp=%d", cp)
	})

	t.Run("foreign daemon epoch stays fatal", func(t *testing.T) {
		epoch := "epoch-local"
		other := "epoch-other"
		h := startRetiredHarness(t, epoch, map[string]int64{"s1": 10})
		fake := &fakeEventsServer{daemonID: epoch}
		fake.subscribe = func(req *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			h.attempts.Add(1)
			return stream.Send(resyncFrame("s1", 10, 50, 60, pb.ResyncReason_RESYNC_REASON_CURSOR_EXPIRED, &other))
		}
		h.run(t, fake)
		h.waitSettled(t, false)
		if h.attempts.Load() != 1 {
			t.Fatalf("foreign epoch must fail immediately, attempts=%d", h.attempts.Load())
		}
		cp, _ := h.store.GetCheckpoint(context.Background(), epoch, "s1")
		if cp != 10 {
			t.Fatalf("checkpoint changed on foreign epoch: %d", cp)
		}
	})

	t.Run("unbounded repeated cursor expiry hits loop cap", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := store.Open(filepath.Join(t.TempDir(), "cap.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		epoch := "epoch-loop-cap"
		var attempts atomic.Int32
		fake := &fakeEventsServer{daemonID: epoch}
		fake.subscribe = func(req *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			n := int64(attempts.Add(1))
			after := int64(0)
			for _, cur := range req.Cursors {
				if cur.Session.GetSessionId() == "runaway" {
					after = cur.AfterSeqId
				}
			}
			minRet := after + 100
			through := minRet + 50
			_ = n
			return stream.Send(resyncFrame("runaway", after, minRet, through, pb.ResyncReason_RESYNC_REASON_CURSOR_EXPIRED, nil))
		}
		addr, stop := startFakeEventsServer(t, fake)
		defer stop()
		client, err := daemonclient.Dial(ctx, daemonclient.Config{Target: addr, Credential: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		proj, err := projection.New(client, st, &testPublisher{})
		if err != nil {
			t.Fatal(err)
		}
		err = proj.Run(ctx)
		if err == nil || !projection.IsFatalProjectionError(err) || !strings.Contains(err.Error(), "RESYNC_REASON_CURSOR_EXPIRED") {
			t.Fatalf("expected fatal loop-cap error, got: %v", err)
		}
		if attempts.Load() != 9 {
			t.Fatalf("expected 9 attempts (8 recoveries + cap failure), got %d", attempts.Load())
		}
	})
}
