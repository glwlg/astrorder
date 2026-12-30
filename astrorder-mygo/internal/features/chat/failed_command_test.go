package chat

import (
	"strings"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func TestFriendlyCommandErrorFormatsCodexAndHTTPEnvelopes(t *testing.T) {
	if got := friendlyCommandError("codex previous input is unconfirmed; reconcile before sending another turn"); !strings.Contains(got, "上一条消息状态未确认") {
		t.Fatalf("unexpected unconfirmed error translation: %q", got)
	}
	if got := friendlyCommandError(`HTTP 422: {"detail":"workspace outside allowed roots"}`); !strings.Contains(got, "附件暂存失败") {
		t.Fatalf("unexpected HTTP JSON unwrap: %q", got)
	}
	if got := friendlyCommandError(`HTTP 500: {"error":"custom backend error"}`); got != "custom backend error" {
		t.Fatalf("expected unwrapped error message, got %q", got)
	}
}

func TestEditQueuedCommandRestoresTextAndAttachmentsWithoutDuplication(t *testing.T) {
	st, sess := makeSeededStore()
	v := New(st, nil, Callbacks{})
	cmd := api.Command{
		ID:        "cmd-fail-1",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		State:     "failed",
		Text:      "加到 商品流量分析 这个星序定时任务里",
		Error:     "codex previous input is unconfirmed; reconcile before sending another turn",
		Attachments: []api.Attachment{
			{ID: "att-xls-1", Name: "监控数据表.xls", Size: 24576, MediaType: "application/vnd.ms-excel"},
		},
	}
	st.UpsertCommand(cmd)

	snap := v.snapshot()
	v.editQueuedCommand(&snap, cmd)

	st.Read(func(s *state.State) {
		if s.Composer.Input != cmd.Text {
			t.Fatalf("expected restored text %q, got %q", cmd.Text, s.Composer.Input)
		}
		if len(s.Composer.Attachments) != 1 || s.Composer.Attachments[0].Attachment.Name != "监控数据表.xls" {
			t.Fatalf("expected restored attachment, got %+v", s.Composer.Attachments)
		}
	})

	// Editing a second failed command with identical text/attachment should not duplicate either.
	cmd2 := cmd
	cmd2.ID = "cmd-fail-2"
	st.UpsertCommand(cmd2)
	snap = v.snapshot()
	v.editQueuedCommand(&snap, cmd2)
	st.Read(func(s *state.State) {
		if s.Composer.Input != cmd.Text {
			t.Fatalf("expected non-duplicated text %q, got %q", cmd.Text, s.Composer.Input)
		}
		if len(s.Composer.Attachments) != 1 {
			t.Fatalf("expected non-duplicated attachment, got %+v", s.Composer.Attachments)
		}
	})
}

func TestCompletedCodexCommandExecutionStepsRemainVisibleAfterTurnCompletes(t *testing.T) {
	st, sess := makeSeededStore()
	now := time.Now().UTC().Format(time.RFC3339)
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "u1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "帮我检查脚本", CreatedAt: now},
		{
			ID:          "cmd-exec-1",
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "tool",
			Kind:        "tool",
			Text:        "all checks ok",
			CreatedAt:   now,
			CompletedAt: now,
			Tool: map[string]any{
				"name":      "commandExecution",
				"status":    "completed",
				"exit_code": 0,
				"arguments": map[string]any{"command": "python check.py"},
			},
		},
		{ID: "a1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "已检查完毕", CreatedAt: now, CompletedAt: now},
	}, "")

	v := New(st, nil, Callbacks{})
	snap := v.snapshot()
	rows := v.buildStreamRows(&snap)

	var foundToolStep bool
	for _, r := range rows {
		for _, step := range r.steps {
			if step.ID == "cmd-exec-1" {
				foundToolStep = true
				if step.Command != "python check.py" || step.Detail != "all checks ok" || step.Status != "completed" {
					t.Fatalf("unexpected preserved tool step: %+v", step)
				}
			}
		}
	}
	if !foundToolStep {
		t.Fatalf("completed commandExecution step vanished from idle transcript rows: %+v", rows)
	}
}
