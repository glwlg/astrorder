package antigravity

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
)

func TestSwitchModelAndReasoningOverACP(t *testing.T) {
	exe, _ := os.Executable()
	dir := t.TempDir()
	a := New(Config{
		Executable:  exe,
		Arguments:   []string{"-test.run=TestStreamHelper", "--"},
		Environment: []string{"ASTRORDER_AGY_HELPER=1"},
		Workspace:   dir,
		Allowed:     []string{dir},
	})
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	initial, err := a.Create(ctx, core.Request{Fields: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}

	// Switch thought_level via session/set_config_option.
	reasoned, err := a.Command(ctx, core.Request{SessionID: initial.SessionID, Action: "session.reasoning.set", Fields: map[string]any{"effort": "high"}})
	if err != nil || reasoned.Payload["effort"] != "high" {
		t.Fatalf("reasoning switch: %#v %v", reasoned, err)
	}
	read, err := a.Command(ctx, core.Request{SessionID: initial.SessionID, Action: "session.model.read"})
	if err != nil || read.Payload["effort"] != "high" || read.Payload["reasoning_switch_supported"] != true {
		t.Fatalf("reasoning readback: %#v %v", read, err)
	}

	// Switch to non-thinking model via session/set_model.
	changed, err := a.Command(ctx, core.Request{SessionID: initial.SessionID, Action: "session.model.set", Fields: map[string]any{"provider": "antigravity", "model": "claude-test"}})
	if err != nil {
		t.Fatal(err)
	}
	if changed.SessionID != initial.SessionID || changed.Payload["model"] != "claude-test" {
		t.Fatalf("switch: %#v", changed)
	}
	read, err = a.Command(ctx, core.Request{SessionID: initial.SessionID, Action: "session.model.read"})
	if err != nil || read.Payload["model"] != "claude-test" || read.Payload["reasoning_switch_supported"] != false {
		t.Fatalf("readback: %#v %v", read, err)
	}
	sent, err := a.Command(ctx, core.Request{SessionID: initial.SessionID, Action: "session.send", Fields: map[string]any{"text": "hello"}})
	if err != nil || sent.Payload["accepted"] != true {
		t.Fatalf("send after switch: %#v %v", sent, err)
	}
}

func TestApplyModelEffortStateForCatalogVariants(t *testing.T) {
	s := &session{
		models: []map[string]any{
			{"id": "gemini-4-neon-high", "label": "Gemini 4 Neon (High)"},
			{"id": "gemini-4-neon-xhigh", "label": "Gemini 4 Neon (XHigh)"},
			{"id": "gemini-4-neon-medium", "label": "Gemini 4 Neon (Medium)"},
			{"id": "gemini-4-neon-low", "label": "Gemini 4 Neon (Low)"},
			{"id": "gemini-4-carbon-high", "label": "Gemini 4 Carbon (High)"},
			{"id": "gemini-4-carbon-medium", "label": "Gemini 4 Carbon (Medium)"},
			{"id": "gemini-4-carbon-low", "label": "Gemini 4 Carbon (Low)"},
			{"id": "gemini-pro-orchestrator", "label": "Orchestrator (Carbon)"},
			{"id": "gpt-oss-120b-medium", "label": "GPT-OSS 120B (Medium)"},
		},
	}

	applyModelEffortStateLocked(s, "gemini-4-neon-xhigh")
	if s.effort != "xhigh" || len(s.thoughtLevels) != 4 || s.thoughtLevels[3] != "xhigh" {
		t.Fatalf("expected 4 thought levels including xhigh for Neon, got effort=%q levels=%v", s.effort, s.thoughtLevels)
	}

	applyModelEffortStateLocked(s, "gemini-4-carbon-high")
	if s.effort != "high" || len(s.thoughtLevels) != 3 || s.thoughtLevels[2] != "high" {
		t.Fatalf("expected 3 thought levels for Carbon, got effort=%q levels=%v", s.effort, s.thoughtLevels)
	}

	applyModelEffortStateLocked(s, "gpt-oss-120b-medium")
	if s.effort != "medium" || len(s.thoughtLevels) != 0 {
		t.Fatalf("expected fixed medium effort with no switchable levels for GPT-OSS, got effort=%q levels=%v", s.effort, s.thoughtLevels)
	}

	applyModelEffortStateLocked(s, "gemini-pro-orchestrator")
	if s.effort != "" || len(s.thoughtLevels) != 0 {
		t.Fatalf("expected empty effort/levels for Orchestrator, got effort=%q levels=%v", s.effort, s.thoughtLevels)
	}
}

func TestResumeSessionFallsBackWhenSavedModelUnavailable(t *testing.T) {
	exe, _ := os.Executable()
	home := t.TempDir()
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(cliDir, "conversation_summaries.db"))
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
		Environment: []string{"ASTRORDER_AGY_HELPER=1"},
		Workspace:   home,
		Allowed:     []string{home},
		Home:        home,
	})
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Creating a brand-new session with an explicit unknown model still rejects strictly.
	if _, err := a.Create(ctx, core.Request{Fields: map[string]any{"model": "stale-ultra-only-model"}}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unknown antigravity model") {
		t.Fatalf("expected strict rejection on new session with unknown model, got %v", err)
	}

	// Create a valid session, shut down transport, then resume with a stale persisted model
	// (simulating an account switch where the old model is no longer in the active catalog).
	initial, err := a.Create(ctx, core.Request{Fields: map[string]any{}})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := a.ForceShutdown(ctx); err != nil {
		t.Fatalf("ForceShutdown failed: %v", err)
	}

	resumed, err := a.Spawn(ctx, core.Request{
		SessionID: initial.SessionID,
		Fields: map[string]any{
			"params": map[string]any{
				"model":  "stale-ultra-only-model",
				"effort": "xhigh",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected resume with unavailable saved model to fall back cleanly, got error: %v", err)
	}
	if resumed.SessionID != initial.SessionID {
		t.Fatalf("unexpected resumed session ID: %q vs %q", resumed.SessionID, initial.SessionID)
	}
	if model, _ := resumed.Payload["model"].(string); model == "" || model == "stale-ultra-only-model" {
		t.Fatalf("expected active fallback model in payload, got %q", model)
	}
}
