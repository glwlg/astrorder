package sessions

import (
	"context"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestComposerTurnTrackerLifecycleAndRestartRecovery(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "composer_origin.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	tracker := newComposerTurnTracker(st)

	// 1. Unseen external / agent-delegated session is never allowed to alert on completion.
	if tracker.AllowCompletionInApp("codex", "delegated-1", "turn-ext-1", "codex.notification") {
		t.Fatalf("expected unseen external/delegated session completion to be silenced")
	}

	// 2. Automated dispatch (e.g. sessions.delegate / bots / schedules) is silenced.
	tracker.RecordAutomatedCommand(ctx, "codex", "delegated-2", "op-delegate-1")
	if tracker.AllowCompletionInApp("codex", "delegated-2", "turn-del-1", "codex.notification") {
		t.Fatalf("expected automated dispatch completion to be silenced")
	}

	// 3. Composer-initiated turn allows completion (including Codex native turn IDs differing from client cmd ID),
	//    remains idempotent for duplicate native turn replays, and consumes ActiveComposerTurn cleanly.
	tracker.RecordComposerCommand(ctx, "codex", "user-sess-1", "cmd-ui-1")
	if !tracker.AllowCompletionInApp("codex", "user-sess-1", "task-sub-1", "task.upsert") {
		t.Fatalf("expected task.upsert during active composer turn to be allowed")
	}
	if !tracker.AllowCompletionInApp("codex", "user-sess-1", "native-turn-1", "codex.notification") {
		t.Fatalf("expected composer-initiated Codex turn completion to be allowed")
	}
	if !tracker.AllowCompletionInApp("codex", "user-sess-1", "native-turn-1", "codex.notification") {
		t.Fatalf("expected duplicate replay of same turn ID to remain idempotently allowed")
	}
	// A later external CLI turn on the same session must NOT notify completion.
	if tracker.AllowCompletionInApp("codex", "user-sess-1", "native-turn-external-2", "codex.notification") {
		t.Fatalf("expected subsequent external turn on same session to be silenced")
	}

	// 4. Subsequent automated turn on a previously composer-used session is silenced.
	tracker.RecordComposerCommand(ctx, "agy", "user-sess-2", "cmd-ui-2")
	tracker.RecordAutomatedCommand(ctx, "agy", "user-sess-2", "cmd-schedule-1")
	if tracker.AllowCompletionInApp("agy", "user-sess-2", "cmd-schedule-1", "command.upsert") {
		t.Fatalf("expected automated schedule turn on user session to be silenced")
	}

	// 5. In-flight composer turn survives astrorder-app restart via SQLite preference persistence.
	tracker.RecordComposerCommand(ctx, "codex", "restart-sess", "cmd-ui-restart")
	restarted := newComposerTurnTracker(st)
	if !restarted.AllowCompletionInApp("codex", "restart-sess", "native-turn-after-restart", "codex.notification") {
		t.Fatalf("expected persisted in-flight composer turn to remain allowed after restart")
	}

	// 6. Auto-drained queued command originally enqueued from composer stays allowed.
	restarted.RecordComposerCommand(ctx, "codex", "queue-sess", "cmd-ui-queued-1")
	restarted.RecordAutomatedCommand(ctx, "codex", "queue-sess", "cmd-ui-queued-1")
	restarted.OnQueuedCommandDispatched(ctx, "codex", "queue-sess", "cmd-ui-queued-1")
	if !restarted.AllowCompletionInApp("codex", "queue-sess", "native-turn-queued", "codex.notification") {
		t.Fatalf("expected auto-drained composer queued command to remain allowed")
	}

	// 7. Exported WithComposerOrigin tags contexts (e.g. Noosphere Steward turns) as composer-originated.
	if isComposerOrigin(ctx) {
		t.Fatalf("expected bare context not to be composer origin")
	}
	if !isComposerOrigin(WithComposerOrigin(ctx)) {
		t.Fatalf("expected WithComposerOrigin context to be composer origin")
	}

	// 8. Dispatching a non-composer automated queued command flips ownership to automated
	//    at dispatch time without silencing an earlier composer turn before it completes.
	restarted.RecordComposerCommand(ctx, "codex", "mix-sess", "cmd-ui-active")
	if !restarted.AllowCompletionInApp("codex", "mix-sess", "native-turn-ui", "codex.notification") {
		t.Fatalf("expected active composer turn to complete before automated queued command runs")
	}
	restarted.OnQueuedCommandDispatched(ctx, "codex", "mix-sess", "sched-queued-1")
	if restarted.AllowCompletionInApp("codex", "mix-sess", "native-turn-sched", "codex.notification") {
		t.Fatalf("expected dispatched automated queued command to be silenced")
	}
}
