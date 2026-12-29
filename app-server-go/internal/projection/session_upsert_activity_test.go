package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestConnectorSessionUpsertAttachPreservesUpdatedAt(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	const agent = "local-antigravity"
	const sid = "agy-old-1"
	const original = "2026-10-01T08:00:00.000Z"

	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":            sid,
		"agent_id":      agent,
		"title":         "Historical Chat",
		"status":        "idle",
		"control_state": "unbound",
		"updated_at":    original,
	}); err != nil {
		t.Fatal(err)
	}

	projectConnectorUpsert := func(status, controlState, updatedAt string) []store.Event {
		t.Helper()
		payload := map[string]any{
			"agent_id": agent,
			"type":     "session.upsert",
			"data": map[string]any{
				"id":            sid,
				"agent_id":      agent,
				"title":         "Historical Chat",
				"status":        status,
				"control_state": controlState,
				"updated_at":    updatedAt,
			},
		}
		var events []store.Event
		if err := st.WithTx(ctx, func(tx *sql.Tx) error {
			var err error
			events, err = projectConnectorEventTx(ctx, tx, sid, agent, payload)
			return err
		}); err != nil {
			t.Fatalf("projectConnectorEventTx(%s/%s): %v", status, controlState, err)
		}
		return events
	}

	assertUpdatedAt := func(want string, events []store.Event) {
		t.Helper()
		row, err := st.GetSession(ctx, agent, sid)
		if err != nil {
			t.Fatal(err)
		}
		if got := row["updated_at"]; got != want {
			t.Fatalf("db updated_at = %v, want %v", got, want)
		}
		if len(events) != 1 || events[0].Type != "session.upsert" {
			t.Fatalf("expected 1 session.upsert event, got %+v", events)
		}
		if got := events[0].Data["updated_at"]; got != want {
			t.Fatalf("event updated_at = %v, want %v", got, want)
		}
	}

	// 1. Opening a dormant session triggers Antigravity AttachSession -> announce()
	// emitting session.upsert(status="idle", control_state="owned", updated_at=NOW).
	// Must preserve the historical conversation timestamp.
	events := projectConnectorUpsert("idle", "owned", "2026-10-09T15:30:00.000Z")
	assertUpdatedAt(original, events)

	// 2. Starting an active turn (idle -> running) MUST advance updated_at.
	const turnStart = "2026-10-05T12:00:00.000Z"
	events = projectConnectorUpsert("running", "owned", turnStart)
	assertUpdatedAt(turnStart, events)

	// 3. Completing the active turn (running -> idle) MUST advance updated_at.
	const turnEnd = "2026-10-05T12:01:00.000Z"
	events = projectConnectorUpsert("idle", "owned", turnEnd)
	assertUpdatedAt(turnEnd, events)

	// 4. Subsequent idle -> idle metadata / model-switch announce MUST NOT bump updated_at.
	events = projectConnectorUpsert("idle", "owned", "2026-10-09T20:00:00.000Z")
	assertUpdatedAt(turnEnd, events)

	// 5. Native discovery probe (control_state="unbound") advances monotonically only.
	const discovered = "2026-10-06T09:00:00.000Z"
	events = projectConnectorUpsert("idle", "unbound", discovered)
	assertUpdatedAt(discovered, events)

	// Older discovery probe must not regress updated_at.
	events = projectConnectorUpsert("idle", "unbound", "2026-10-04T00:00:00.000Z")
	assertUpdatedAt(discovered, events)
}

func TestIdleToIdleStatusProjectionPreservesUpdatedAt(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	agent := "local-antigravity"
	initial := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id":      agent,
		"id":            "s-idle",
		"status":        "idle",
		"control_state": "owned",
		"updated_at":    initial.Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	p := &Projection{}
	raw, _ := json.Marshal(map[string]any{"agent_id": agent, "session_id": "s-idle"})
	later := initial.Add(72 * time.Hour)
	env := &pb.EventEnvelope{
		Session:             &pb.SessionRef{AgentId: &agent, SessionId: "s-idle"},
		EventType:           "session.idle",
		TimestampUnixMicros: later.UnixMicro(),
		NativePayload:       &pb.NativeJson{Schema: "astrorder.event.payload.v1", Utf8Json: raw},
	}
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := p.projectEnvelopeTx(ctx, tx, env)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	row, err := st.GetSession(ctx, agent, "s-idle")
	if err != nil {
		t.Fatal(err)
	}
	at, err := store.ParseTime(row["updated_at"])
	if err != nil || !at.Equal(initial) {
		t.Fatalf("idle->idle session.idle mutated updated_at to %v, want %v (err=%v)", row["updated_at"], initial, err)
	}

	// Entering running MUST advance updated_at.
	activeEnv := &pb.EventEnvelope{
		Session:             &pb.SessionRef{AgentId: &agent, SessionId: "s-idle"},
		EventType:           "session.active",
		TimestampUnixMicros: later.UnixMicro(),
		NativePayload:       &pb.NativeJson{Schema: "astrorder.event.payload.v1", Utf8Json: raw},
	}
	if err := st.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := p.projectEnvelopeTx(ctx, tx, activeEnv)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	row, err = st.GetSession(ctx, agent, "s-idle")
	if err != nil {
		t.Fatal(err)
	}
	at, err = store.ParseTime(row["updated_at"])
	if err != nil || !at.Equal(later) {
		t.Fatalf("idle->running session.active did not advance updated_at: got %v, want %v (err=%v)", row["updated_at"], later, err)
	}
}
