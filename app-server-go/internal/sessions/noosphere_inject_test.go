package sessions

import (
	"context"
	"testing"

	"astrorder.dev/app-server/internal/noosphere"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestNormalSessionNeverInjectsNoosphereCapsule(t *testing.T) {
	var sentTexts []string
	h, st, _, closeServer := setupTestServer(t, &mockDaemonServer{
		sendCb: func(req *pb.SendRequest) (*pb.CommandReceipt, error) {
			if len(req.Input) > 0 && req.Input[0].GetText() != nil {
				sentTexts = append(sentTexts, req.Input[0].GetText().Text)
			}
			return &pb.CommandReceipt{
				Accepted:       true,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Session:        req.Session,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	})
	defer closeServer()

	ctx := context.Background()
	repo := noosphere.NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_, _ = repo.UpsertPrinciple(ctx, noosphere.Principle{
		RealmID: "realm_work", Category: "redline", Title: "安全底线", Statement: "管理端绝不外露", Confidence: 0.95, Active: true,
	})

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "name": "Agy", "kind": "antigravity", "status": "ready"}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	projRow, err := st.UpsertProject(ctx, map[string]any{
		"source_id":    "agy-1",
		"project_id":   "opscore",
		"project_name": "OpsCore",
		"workspace":    "/work/opscore",
		"updated_at":   "2026-12-07T09:00:00Z",
	})
	if err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	pKey, _ := projRow["id"].(string)
	if _, _, _, err := st.SetProjectTags(ctx, pKey, "opscore", "agy-1", "", "/work/opscore", []string{"公司"}); err != nil {
		t.Fatalf("SetProjectTags: %v", err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":            "sess-work-1",
		"agent_id":      "agy-1",
		"title":         "New Session",
		"status":        "idle",
		"workspace":     "/work/opscore",
		"project_name":  "OpsCore",
		"control_state": "owned",
		"updated_at":    "2026-12-07T09:00:00Z",
	}); err != nil {
		t.Fatalf("upsert session: %v", err)
	}

	// Ordinary project sessions MUST pass user text verbatim with ZERO hidden Noosphere injection.
	res, err := h.Submit(ctx, map[string]any{
		"id":         "cmd-1",
		"agent_id":   "agy-1",
		"session_id": "sess-work-1",
		"action":     "send",
		"text":       "帮我审一下今天上线的端口配置",
	})
	if err != nil {
		t.Fatalf("Submit turn 1: %v", err)
	}
	if len(sentTexts) != 1 || sentTexts[0] != "帮我审一下今天上线的端口配置" {
		t.Fatalf("ordinary session must send raw user prompt verbatim, got %q", sentTexts)
	}
	if _, hasMeta := res["noosphere_capsule"]; hasMeta {
		t.Fatalf("ordinary session must not attach noosphere_capsule metadata, got %#v", res["noosphere_capsule"])
	}
}
