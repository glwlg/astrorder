package antigravity

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
)

func TestExitedTransportCanResumeExactConversationWithoutResending(t *testing.T) {
	exe, _ := os.Executable()
	home := t.TempDir()
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE conversation_summaries(conversation_id TEXT,not_fully_idle INTEGER,killed INTEGER); INSERT INTO conversation_summaries VALUES('11111111-1111-4111-8111-111111111111',0,0)`); err != nil {
		t.Fatal(err)
	}
	a := New(Config{
		Executable:  exe,
		Arguments:   []string{"-test.run=TestStreamHelper", "--"},
		Environment: []string{"ASTRORDER_AGY_HELPER=1", "ASTRORDER_AGY_EOF=1"},
		Workspace:   home,
		Allowed:     []string{home},
		Home:        home,
	})
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	created, err := a.Create(ctx, core.Request{})
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	old := a.sessions[created.SessionID]
	a.mu.Unlock()
	if _, err = a.Command(ctx, core.Request{SessionID: created.SessionID, Action: "session.send", Fields: map[string]any{"text": "uncertain", "command_id": "original"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-old.client.done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err = a.Command(ctx, core.Request{SessionID: created.SessionID, Action: "session.model.read"}); !errors.Is(err, core.ErrSessionNotOwned) {
		t.Fatalf("dead binding returned cached model: %v", err)
	}
	if _, err = db.Exec(`UPDATE conversation_summaries SET not_fully_idle=1`); err != nil {
		t.Fatal(err)
	}
	resumed, err := a.Spawn(ctx, core.Request{SessionID: created.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.SessionID != created.SessionID || resumed.Status != "idle" {
		t.Fatalf("resume: %+v", resumed)
	}
	a.mu.Lock()
	current := a.sessions[created.SessionID]
	a.mu.Unlock()
	if current == old || current.client.pid() == old.client.pid() {
		t.Fatal("ACP transport was not replaced")
	}
	current.mu.Lock()
	command := current.command
	current.mu.Unlock()
	if command != "" {
		t.Fatal("uncertain command was replayed")
	}
}

func TestErrorWhileTransportAliveDoesNotPermitReplacement(t *testing.T) {
	a := New(Config{})
	c := &acpClient{done: make(chan struct{})}
	s := newSession("11111111-1111-4111-8111-111111111111", "", c)
	s.status = "error"
	defer s.stopWorker()
	a.sessions[s.id] = s
	if _, err := a.Command(context.Background(), core.Request{SessionID: s.id, Action: "session.model.read"}); errors.Is(err, core.ErrSessionNotOwned) {
		t.Fatal("live transport was declared unowned")
	}
}

func TestSettledPromptErrorAllowsSubsequentSendModelSwitchAndClose(t *testing.T) {
	exe, _ := os.Executable()
	ws := t.TempDir()
	a := New(Config{
		Executable:  exe,
		Arguments:   []string{"-test.run=TestStreamHelper", "--"},
		Environment: []string{"ASTRORDER_AGY_HELPER=1"},
		Workspace:   ws,
		Allowed:     []string{ws},
	})
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := created.SessionID

	waitStatus := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if a.Snapshot()[sid].Status == want {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for status %q, got %q", want, a.Snapshot()[sid].Status)
	}

	// 1. Trigger a turn-level ACP RPC error (-32602 Invalid prompt) on a live transport.
	if _, err := a.Command(ctx, core.Request{
		SessionID: sid,
		Action:    "session.send",
		Fields:    map[string]any{"text": "PROMPT_ERROR", "command_id": "cmd-err-1"},
	}); err != nil {
		t.Fatalf("send PROMPT_ERROR: %v", err)
	}
	waitStatus("error")

	// 2. Queued idle-only dispatch must still refuse an errored session.
	if _, err := a.Command(ctx, core.Request{
		SessionID: sid,
		Action:    "session.send",
		Fields:    map[string]any{"text": "queued follow-up", "command_id": "cmd-queued", "idle_only": true},
	}); err == nil {
		t.Fatal("expected idle_only send to reject settled error status")
	}

	// 3. Normal user send must recover immediately instead of permanently deadlocking the conversation.
	if _, err := a.Command(ctx, core.Request{
		SessionID: sid,
		Action:    "session.send",
		Fields:    map[string]any{"text": "normal retry after error", "command_id": "cmd-ok-2"},
	}); err != nil {
		t.Fatalf("subsequent send after settled prompt error failed: %v", err)
	}
	waitStatus("idle")

	// 4. Trigger settled error again, then verify model/reasoning/approval switches and close all work.
	if _, err := a.Command(ctx, core.Request{
		SessionID: sid,
		Action:    "session.send",
		Fields:    map[string]any{"text": "PROMPT_ERROR", "command_id": "cmd-err-3"},
	}); err != nil {
		t.Fatalf("second PROMPT_ERROR send: %v", err)
	}
	waitStatus("error")

	if _, err := a.Command(ctx, core.Request{
		SessionID: sid,
		Action:    "session.model.set",
		Fields:    map[string]any{"model": "gemini-test-high", "provider": "antigravity"},
	}); err != nil {
		t.Fatalf("model switch in settled error failed: %v", err)
	}
	if _, err := a.Command(ctx, core.Request{
		SessionID: sid,
		Action:    "session.reasoning.set",
		Fields:    map[string]any{"effort": "high"},
	}); err != nil {
		t.Fatalf("reasoning switch in settled error failed: %v", err)
	}
	if _, err := a.Command(ctx, core.Request{
		SessionID: sid,
		Action:    "session.approval.set",
		Fields:    map[string]any{"mode": "auto"},
	}); err != nil {
		t.Fatalf("approval switch in settled error failed: %v", err)
	}
	if _, err := a.Command(ctx, core.Request{
		SessionID: sid,
		Action:    "session.close",
	}); err != nil {
		t.Fatalf("session.close in settled error failed: %v", err)
	}
}
