package websentinel

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestOfficeCommandCenterAutoRouting(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var submitted []map[string]any
	svc := NewService(Options{
		Store: st,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			submitted = append(submitted, payload)
			return map[string]any{"id": payload["id"], "state": "accepted"}, nil
		},
	})

	// Configure default office command-center hub session
	if err := st.SetPreference(ctx, PrefOfficeCommandCenter, OfficeCommandCenterConfig{
		Enabled:    true,
		SessionKey: "antigravity::office-hub-1",
		Silent:     true,
		OAOnly:     true,
	}, true); err != nil {
		t.Fatal(err)
	}

	// 1. OA approval event -> silently routed to office-hub-1
	rec, err := svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:    "oa-rule-1",
		RuleName:  "公司 OA 待审批监控",
		PageURL:   "http://oa.internal/workflow/pending",
		PageTitle: "我的待审批",
		Diff: EventDiff{
			Summary:    "新增 1 条待审批：差旅报销",
			AddedItems: []string{"差旅报销单 #1088"},
		},
	})
	if err != nil {
		t.Fatalf("IngestEvent OA failed: %v", err)
	}
	if len(submitted) != 1 {
		t.Fatalf("expected 1 office hub submission, got %d", len(submitted))
	}
	if submitted[0]["agent_id"] != "antigravity" || submitted[0]["session_id"] != "office-hub-1" {
		t.Fatalf("unexpected target session: %#v", submitted[0])
	}
	if txt, _ := submitted[0]["text"].(string); !strings.Contains(txt, "差旅报销单 #1088") || !strings.Contains(txt, "todos create") {
		t.Fatalf("unexpected triage prompt: %s", txt)
	}
	foundOutcome := false
	for _, a := range rec.Actions {
		if a.Kind == "office_hub" && a.Status == "ok" && a.SessionKey == "antigravity::office-hub-1" {
			foundOutcome = true
		}
	}
	if !foundOutcome {
		t.Fatalf("expected office_hub ok action outcome, got %+v", rec.Actions)
	}

	// 2. Non-OA price tracking event skipped when oa_only=true
	_, err = svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:    "price-rule-1",
		RuleName:  "京东显示器价格监控",
		PageURL:   "https://item.jd.com/12345.html",
		PageTitle: "4K 显示器",
		Diff:      EventDiff{Summary: "降价 ¥200"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(submitted) != 1 {
		t.Fatalf("expected non-OA event NOT routed when oa_only=true, got %d submissions", len(submitted))
	}

	// 3. Explicit rule Agent action targeting same hub session deduplicates (only 1 submission, not 2)
	_, err = svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:   "oa-rule-explicit",
		RuleName: "OA 审批直通",
		Diff:     EventDiff{Summary: "新增 1 条合同审批"},
		Actions: ActionSpec{
			Agent: &AgentActionSpec{
				Enabled:    true,
				Mode:       "existing",
				SessionKey: "antigravity::office-hub-1",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(submitted) != 2 {
		t.Fatalf("expected deduped single submission for explicit matching session (total 2), got %d", len(submitted))
	}
}
