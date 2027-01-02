package sessions

import (
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestIdleSleepProtectsViewAndResumesExactSession(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(10000, 0)
	closed := 0
	snap := refreshOwnedSnapshot("native", "a", nil, pb.RuntimeKind_RUNTIME_KIND_CODEX, pb.SessionStatus_SESSION_STATUS_IDLE)
	srv := &mockDaemonServer{protocolMinor: 2, statusCb: func() (*pb.GetStatusResponse, error) {
		return &pb.GetStatusResponse{DaemonId: "test-daemon", Sessions: []*pb.SessionSnapshot{snap}}, nil
	}, closeCb: func(r *pb.CloseSessionRequest) (*pb.CommandReceipt, error) {
		if r.Session.SessionId != "native" || r.Session.GetAgentId() != "a" {
			t.Error("wrong identity")
		}
		closed++
		return &pb.CommandReceipt{OperationState: pb.OperationState_OPERATION_STATE_COMPLETED, Outcome: &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}}}, nil
	}}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	seedRefreshAgent(t, st, "a", "codex", "")
	seedRefreshSession(t, st, "a", "display", map[string]any{"source_session_id": "native", "status": "idle"})
	since := map[string]time.Time{}
	run := func(at time.Time) {
		t.Helper()
		if err := h.reclaimIdle(ctx, at, since); err != nil {
			t.Fatal(err)
		}
	}
	run(now)
	run(now.Add(9 * time.Minute))
	if closed != 0 {
		t.Fatal("slept too early")
	}
	h.views.touch("a::display", now.Add(10*time.Minute))
	run(now.Add(10 * time.Minute))
	if closed != 0 {
		t.Fatal("closed viewed session")
	}
	run(now.Add(12 * time.Minute))
	run(now.Add(22 * time.Minute))
	if closed != 1 {
		t.Fatalf("close count %d", closed)
	}
	pref, err := st.GetPreference(ctx, sleepPreferenceKey("a", "display"))
	if err != nil || pref.Value != true {
		t.Fatal("missing sleep marker", err)
	}
	row, err := st.GetSession(ctx, "a", "display")
	if err != nil || row == nil {
		t.Fatal("lost history identity")
	}
	if err := h.ensureNativeBinding(ctx, row); err != nil {
		t.Fatal(err)
	}
	pref, _ = st.GetPreference(ctx, sleepPreferenceKey("a", "display"))
	if pref.Exists {
		t.Fatal("explicit wake kept sleep marker")
	}
}

func TestViewLeasesLatestPrefersLocalOverRemote(t *testing.T) {
	var vl viewLeases
	base := time.Unix(20000, 0)
	vl.touchWithLocality("antigravity::desktop-sess", base, true)
	vl.touchWithLocality("codex::mobile-sess", base.Add(10*time.Second), false)

	aid, sid, at := vl.latest(base.Add(20 * time.Second))
	if aid != "antigravity" || sid != "desktop-sess" || !at.Equal(base) {
		t.Fatalf("expected active local desktop viewer to win over remote viewer, got aid=%q sid=%q at=%v", aid, sid, at)
	}

	// After desktop lease expires, fallback to active remote viewer.
	aid, sid, _ = vl.latest(base.Add(95 * time.Second))
	if aid != "codex" || sid != "mobile-sess" {
		t.Fatalf("expected fallback to active remote viewer after local expiry, got aid=%q sid=%q", aid, sid)
	}

	// After all leases expire, returns empty.
	aid, sid, _ = vl.latest(base.Add(120 * time.Second))
	if aid != "" || sid != "" {
		t.Fatalf("expected empty after all leases expired, got aid=%q sid=%q", aid, sid)
	}
}

func TestIdleSleepAntigravityAfter15MinutesProtectsViewApprovalAndResumesCleanly(t *testing.T) {
	for _, tc := range []struct {
		name    string
		agentID string
		kind    string
		connID  string
		runtime pb.RuntimeKind
	}{
		{"local antigravity", "local-antigravity", "antigravity", "", pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY},
		{"ssh antigravity", "ssh-antigravity", "antigravity-ssh", "ssh-1", pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY_SSH},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Unix(50000, 0)
			closed := 0
			attached := true
			attachCalls := 0

			var connPtr *string
			if tc.connID != "" {
				c := tc.connID
				connPtr = &c
			}
			snap := refreshOwnedSnapshot("agy-native-1", tc.agentID, connPtr, tc.runtime, pb.SessionStatus_SESSION_STATUS_IDLE)

			srv := &mockDaemonServer{
				protocolMinor: 2,
				statusCb: func() (*pb.GetStatusResponse, error) {
					if !attached {
						return &pb.GetStatusResponse{DaemonId: "test-daemon"}, nil
					}
					return &pb.GetStatusResponse{DaemonId: "test-daemon", Sessions: []*pb.SessionSnapshot{snap}}, nil
				},
				closeCb: func(r *pb.CloseSessionRequest) (*pb.CommandReceipt, error) {
					if r.Session.SessionId != "agy-native-1" || r.Session.GetAgentId() != tc.agentID {
						t.Errorf("unexpected close session identity: %+v", r.Session)
					}
					closed++
					attached = false
					return &pb.CommandReceipt{
						OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
						Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
					}, nil
				},
				readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
					if !attached {
						return nil, errNotFoundRPC()
					}
					return &pb.ModelState{Provider: optString("antigravity"), Model: optString("gemini-4-neon-xhigh")}, nil
				},
				attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
					attachCalls++
					attached = true
					return &pb.SessionReceipt{
						Session:  r.Session,
						Attached: true,
						Status:   pb.SessionStatus_SESSION_STATUS_IDLE,
					}, nil
				},
			}

			h, st, _, cleanup := setupTestServer(t, srv)
			defer cleanup()
			if tc.connID != "" {
				if _, err := st.SaveSSHConnection(ctx, map[string]any{
					"id": tc.connID, "host": "test.invalid", "workspace": "/work", "state": "ready",
				}); err != nil {
					t.Fatal(err)
				}
			}
			seedRefreshAgent(t, st, tc.agentID, tc.kind, tc.connID)
			seedRefreshSession(t, st, tc.agentID, "agy-native-1", map[string]any{
				"source_session_id": "agy-native-1",
				"connection_id":     tc.connID,
				"status":            "idle",
				"control_state":     "owned",
				"selected_model":    "gemini-4-neon-xhigh",
			})
			// Historical accepted "stop" receipt must NOT permanently block idle sleep.
			if _, _, err := st.CreateCommand(ctx, map[string]any{
				"id": "old-stop", "agent_id": tc.agentID, "session_id": "agy-native-1",
				"action": "stop", "target_id": "agy-native-1", "text": "",
			}, "accepted"); err != nil {
				t.Fatal(err)
			}

			since := map[string]time.Time{}
			run := func(at time.Time) {
				t.Helper()
				if err := h.reclaimIdle(ctx, at, since); err != nil {
					t.Fatal(err)
				}
			}

			// 1. Not closed before 15 minutes (including at 14m, unlike Codex's 10m).
			run(now)
			run(now.Add(14 * time.Minute))
			if closed != 0 {
				t.Fatalf("antigravity slept too early at 14m: closed=%d", closed)
			}

			// 2. Active UI view lease protects the session and resets the timer.
			key := tc.agentID + "::agy-native-1"
			h.views.touch(key, now.Add(15*time.Minute))
			run(now.Add(15 * time.Minute))
			if closed != 0 {
				t.Fatalf("closed viewed antigravity session: closed=%d", closed)
			}

			// 3. Pending approval protects the session from sleeping.
			if err := st.SetPreference(ctx, "approval:ap-pending-1", map[string]any{
				"id": "ap-pending-1", "agent_id": tc.agentID, "session_id": "agy-native-1",
				"state": "pending", "method": "session/request_permission",
			}, true); err != nil {
				t.Fatal(err)
			}
			run(now.Add(18 * time.Minute))
			run(now.Add(34 * time.Minute))
			if closed != 0 {
				t.Fatalf("closed antigravity session with pending approval: closed=%d", closed)
			}
			_, _ = st.DeletePreference(ctx, "approval:ap-pending-1")

			// 4. After 15 continuous idle minutes with no viewer and no pending approval, worker closes.
			run(now.Add(35 * time.Minute))
			run(now.Add(50 * time.Minute))
			if closed != 1 {
				t.Fatalf("expected antigravity worker to close after 15m idle, closed=%d", closed)
			}
			pref, err := st.GetPreference(ctx, sleepPreferenceKey(tc.agentID, "agy-native-1"))
			if err != nil || pref.Value != true {
				t.Fatalf("expected sleep preference to be set, pref=%+v err=%v", pref, err)
			}

			// 5. Reconnect recovery skips the slept Antigravity session even if status becomes error.
			if _, err := st.UpdateSession(ctx, tc.agentID, "agy-native-1", map[string]any{"status": "error"}); err != nil {
				t.Fatal(err)
			}
			if err := h.RecoverDisconnectedSessions(ctx, tc.connID, "antigravity"); err != nil {
				t.Fatal(err)
			}
			if attachCalls != 0 {
				t.Fatalf("reconnect recovery must skip slept antigravity session, attachCalls=%d", attachCalls)
			}

			// 6. Next user send / explicit wake transparently re-attaches and clears sleep preference.
			row, err := st.GetSession(ctx, tc.agentID, "agy-native-1")
			if err != nil || row == nil {
				t.Fatal("lost session row")
			}
			if err := h.ensureNativeBinding(ctx, row); err != nil {
				t.Fatalf("expected slept antigravity session to wake transparently: %v", err)
			}
			if attachCalls != 1 {
				t.Fatalf("expected 1 transparent reattach on wake, got %d", attachCalls)
			}
			pref, _ = st.GetPreference(ctx, sleepPreferenceKey(tc.agentID, "agy-native-1"))
			if pref.Exists {
				t.Fatalf("expected sleep marker to be cleared on explicit wake")
			}
		})
	}
}

func TestIdleSleepDoesNotBlockViewLeasesDuringCloseRPC(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(70000, 0)
	closeStarted := make(chan struct{})
	releaseClose := make(chan struct{})

	snap := refreshOwnedSnapshot("native-slow", "a", nil, pb.RuntimeKind_RUNTIME_KIND_CODEX, pb.SessionStatus_SESSION_STATUS_IDLE)
	srv := &mockDaemonServer{
		protocolMinor: 2,
		statusCb: func() (*pb.GetStatusResponse, error) {
			return &pb.GetStatusResponse{DaemonId: "test-daemon", Sessions: []*pb.SessionSnapshot{snap}}, nil
		},
		closeCb: func(r *pb.CloseSessionRequest) (*pb.CommandReceipt, error) {
			close(closeStarted)
			<-releaseClose
			return &pb.CommandReceipt{
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	seedRefreshAgent(t, st, "a", "codex", "")
	seedRefreshSession(t, st, "a", "display-slow", map[string]any{"source_session_id": "native-slow", "status": "idle"})

	since := map[string]time.Time{}
	if err := h.reclaimIdle(ctx, now, since); err != nil {
		t.Fatal(err)
	}

	reclaimDone := make(chan error, 1)
	go func() {
		reclaimDone <- h.reclaimIdle(ctx, now.Add(11*time.Minute), since)
	}()

	select {
	case <-closeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("CloseSession was not called")
	}

	// While CloseSession is blocked, view-lease renewals and presence reads MUST NOT block.
	leaseDone := make(chan struct{})
	go func() {
		h.views.touchWithDevice("other::sess", now.Add(11*time.Minute), true, "cli-1", "桌面端", "Other")
		_ = h.views.activeViewers(now.Add(11 * time.Minute))
		// Also renew the closing session itself so reclaimIdle rolls back the sleep marker.
		h.views.touch("a::display-slow", now.Add(11*time.Minute))
		close(leaseDone)
	}()

	select {
	case <-leaseDone:
	case <-time.After(150 * time.Millisecond):
		close(releaseClose)
		t.Fatal("viewLeases blocked while CloseSession RPC was in flight")
	}

	close(releaseClose)
	if err := <-reclaimDone; err != nil {
		t.Fatal(err)
	}

	// Because the viewer renewed the lease during CloseSession, sleep preference must be cleared.
	pref, err := st.GetPreference(ctx, sleepPreferenceKey("a", "display-slow"))
	if err != nil {
		t.Fatal(err)
	}
	if pref.Exists {
		t.Fatalf("expected sleep marker to be rolled back on concurrent view renewal, got %+v", pref)
	}
}

func TestKeyedMutexCleansUpKeysAfterUnlock(t *testing.T) {
	km := newKeyedMutex()
	var wg sync.WaitGroup
	const workers = 16
	const keysPerWorker = 25

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < keysPerWorker; i++ {
				key := fmt.Sprintf("key-%d-%d", id%4, i)
				unlock := km.Lock(key)
				if _, ok := km.TryLock(key); ok {
					t.Errorf("TryLock succeeded while key %q was held", key)
				}
				unlock()
				// Calling unlock twice must be idempotent and not underflow refs.
				unlock()
			}
		}(w)
	}
	wg.Wait()

	if got := km.Len(); got != 0 {
		t.Fatalf("keyedMutex leaked %d entries after all unlocks", got)
	}
}
