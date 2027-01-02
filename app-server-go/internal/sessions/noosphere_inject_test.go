package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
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

func TestNoosphereSessionInjectsBootstrapOnceOnFirstTurnOnly(t *testing.T) {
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
	if err := st.SetPreference(ctx, store.PrefPluginsEnabled, map[string]any{"workspace-noosphere": true}, true); err != nil {
		t.Fatalf("enable workspace-noosphere: %v", err)
	}
	repo := noosphere.NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_, _ = repo.AddMemory(ctx, noosphere.Memory{
		RealmID: "realm_life",
		Kind:    "preference",
		Title:   "常住城市",
		Content: "用户常住于示例城市",
		Pinned:  true,
	})

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "name": "Agy", "kind": "antigravity", "status": "ready"}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":            "sess-life-1",
		"agent_id":      "agy-1",
		"title":         "New Session",
		"status":        "idle",
		"workspace":     "/work/noosphere",
		"control_state": "owned",
		"updated_at":    "2026-12-08T12:00:00Z",
	}); err != nil {
		t.Fatalf("upsert session: %v", err)
	}
	if err := noosphere.SetPendingSessionBootstrap(ctx, st, "agy-1", "sess-life-1", "realm_life"); err != nil {
		t.Fatalf("SetPendingSessionBootstrap: %v", err)
	}

	// Turn 1: MUST inject one-time Noosphere bootstrap (Realm ID, sandbox retry guide, CLI capture guide, Mind Capsule)
	if _, err := h.Submit(ctx, map[string]any{
		"id":         "cmd-life-1",
		"agent_id":   "agy-1",
		"session_id": "sess-life-1",
		"action":     "send",
		"text":       "明天天气怎么样？",
	}); err != nil {
		t.Fatalf("Submit turn 1: %v", err)
	}
	if len(sentTexts) != 1 {
		t.Fatalf("expected 1 turn sent, got %d", len(sentTexts))
	}
	turn1 := sentTexts[0]
	for _, want := range []string{
		"<noosphere_session_bootstrap>",
		"realm_life",
		"BypassSandbox: true",
		"aoa mind capture --realm realm_life",
		"用户常住于示例城市",
		"明天天气怎么样？",
	} {
		if !strings.Contains(turn1, want) {
			t.Fatalf("turn 1 prompt missing %q:\n%s", want, turn1)
		}
	}

	// Turn 2: MUST send raw user text verbatim with ZERO repeated bootstrap!
	if _, err := h.Submit(ctx, map[string]any{
		"id":         "cmd-life-2",
		"agent_id":   "agy-1",
		"session_id": "sess-life-1",
		"action":     "send",
		"text":       "那这周末呢？",
	}); err != nil {
		t.Fatalf("Submit turn 2: %v", err)
	}
	if len(sentTexts) != 2 {
		t.Fatalf("expected 2 turns sent, got %d", len(sentTexts))
	}
	if sentTexts[1] != "那这周末呢？" {
		t.Fatalf("turn 2 must NOT re-inject bootstrap, got %q", sentTexts[1])
	}
}

func TestManagedRealmWorkspaceAutoRecallsAndEmitsTurn2ScheduleDelta(t *testing.T) {
	var sentTexts []string
	h, st, _, closeServer := setupTestServer(t, &mockDaemonServer{
		createCb: func(req *pb.CreateSessionRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				Accepted:       true,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Session: &pb.SessionRef{
					AgentId:   req.Target.AgentId,
					SessionId: "sess-managed-life-1",
				},
				Status:  pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome: &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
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
	if err := st.SetPreference(ctx, store.PrefPluginsEnabled, map[string]any{"workspace-noosphere": true}, true); err != nil {
		t.Fatalf("enable workspace-noosphere: %v", err)
	}
	repo := noosphere.NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	managedWS := filepath.Join(t.TempDir(), "noosphere-realms", "life")
	if err := os.MkdirAll(managedWS, 0o755); err != nil {
		t.Fatalf("mkdir managedWS: %v", err)
	}
	// Explicitly set AutoInjectCapsule=false on realm_life to verify managed workspace STILL recalls natively!
	realms, _ := repo.ListRealms(ctx)
	for _, rm := range realms {
		if rm.ID == "realm_life" {
			rm.ManagedWorkspace = managedWS
			rm.AutoInjectCapsule = false
			if _, err := repo.UpsertRealm(ctx, rm); err != nil {
				t.Fatalf("UpsertRealm life: %v", err)
			}
		}
		if rm.ID == "realm_work" {
			// NS-10 enforces that strict/high-sensitivity realms never leak cross-realm schedule hints.
			// Explicitly opt realm_work into shared/normal isolation for this cross-realm schedule delta test.
			rm.Isolation = "shared"
			rm.Sensitivity = "normal"
			if _, err := repo.UpsertRealm(ctx, rm); err != nil {
				t.Fatalf("UpsertRealm work: %v", err)
			}
		}
	}
	_, _ = repo.AddMemory(ctx, noosphere.Memory{
		RealmID: "realm_life",
		Kind:    "preference",
		Title:   "常住城市",
		Content: "用户常住于杭州西湖区",
		Pinned:  true,
	})

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "name": "Agy", "kind": "antigravity", "status": "ready"}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}

	// Create session inside realm_life's managed workspace WITHOUT specifying noosphere_realm_id!
	createBody, _ := json.Marshal(map[string]any{
		"agent_id":  "agy-1",
		"workspace": managedWS,
		"title":     "周末安排",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", bytes.NewReader(createBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer browser-sec")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("create session status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Turn 1: MUST auto-inject one-time bootstrap for realm_life (despite AutoInjectCapsule=false & omitted noosphere_realm_id)
	if _, err := h.Submit(ctx, map[string]any{
		"id":         "cmd-m-1",
		"agent_id":   "agy-1",
		"session_id": "sess-managed-life-1",
		"action":     "send",
		"text":       "这周六适合带家人去哪转转？",
	}); err != nil {
		t.Fatalf("Submit turn 1: %v", err)
	}
	if len(sentTexts) != 1 || !strings.Contains(sentTexts[0], "<noosphere_session_bootstrap>") || !strings.Contains(sentTexts[0], "杭州西湖区") {
		t.Fatalf("expected managed realm workspace native recall on Turn 1, got:\n%s", sentTexts[0])
	}
	if !strings.Contains(sentTexts[0], "mind schedule --realm realm_life") {
		t.Fatalf("expected privacy-safe mind schedule guide in bootstrap:\n%s", sentTexts[0])
	}

	// Turn 2 (no cross-realm schedule change): MUST be verbatim with ZERO overhead!
	if _, err := h.Submit(ctx, map[string]any{
		"id":         "cmd-m-2",
		"agent_id":   "agy-1",
		"session_id": "sess-managed-life-1",
		"action":     "send",
		"text":       "顺便看下附近停车方便吗",
	}); err != nil {
		t.Fatalf("Submit turn 2: %v", err)
	}
	if sentTexts[1] != "顺便看下附近停车方便吗" {
		t.Fatalf("Turn 2 unchanged must be verbatim, got %q", sentTexts[1])
	}

	// Now Work Realm adds a new time-blocking weekend event with sensitive body
	_, err := repo.AddMemory(ctx, noosphere.Memory{
		RealmID:       "realm_work",
		Kind:          "event",
		Title:         "周六核心集群割接值守",
		Content:       "内部密码 10.66.77.88 严禁泄露给生活域",
		ScheduledDate: time.Now().AddDate(0, 0, 2).Format("2006-01-02"),
		TimeRange:     "09:00-14:00",
		TimeBlocking:  true,
	})
	if err != nil {
		t.Fatalf("AddMemory work event: %v", err)
	}

	// Turn 3: MUST prepend compact <cross_realm_schedule_update> (<= 360 runes, zero sensitive body!)
	if _, err := h.Submit(ctx, map[string]any{
		"id":         "cmd-m-3",
		"agent_id":   "agy-1",
		"session_id": "sess-managed-life-1",
		"action":     "send",
		"text":       "那就定周六上午出发吧",
	}); err != nil {
		t.Fatalf("Submit turn 3: %v", err)
	}
	turn3 := sentTexts[2]
	if !strings.Contains(turn3, "<cross_realm_schedule_update>") || !strings.Contains(turn3, "周六核心集群割接值守") {
		t.Fatalf("Turn 3 must emit cross_realm_schedule_update delta, got:\n%s", turn3)
	}
	if strings.Contains(turn3, "10.66.77.88") {
		t.Fatalf("Turn 3 delta leaked sensitive body text:\n%s", turn3)
	}
	// Verify the delta block itself stays <= 360 runes
	deltaEnd := strings.Index(turn3, "</cross_realm_schedule_update>")
	if deltaEnd < 0 {
		t.Fatalf("missing closing tag in Turn 3:\n%s", turn3)
	}
	deltaBlock := turn3[:deltaEnd+len("</cross_realm_schedule_update>")]
	if utf8.RuneCountInString(deltaBlock) > 360 {
		t.Fatalf("delta block exceeded 360 runes (%d):\n%s", utf8.RuneCountInString(deltaBlock), deltaBlock)
	}

	// Turn 4 (no further schedule change): MUST be verbatim again!
	if _, err := h.Submit(ctx, map[string]any{
		"id":         "cmd-m-4",
		"agent_id":   "agy-1",
		"session_id": "sess-managed-life-1",
		"action":     "send",
		"text":       "那改到周日下午吧",
	}); err != nil {
		t.Fatalf("Submit turn 4: %v", err)
	}
	if sentTexts[3] != "那改到周日下午吧" {
		t.Fatalf("Turn 4 unchanged must be verbatim, got %q", sentTexts[3])
	}
}
