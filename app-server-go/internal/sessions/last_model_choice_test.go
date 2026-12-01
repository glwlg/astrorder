package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func doTestAuthedJSON(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Authorization", "Bearer browser-sec")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func completedTestReceipt(sess *sessiondv1.SessionRef) *sessiondv1.CommandReceipt {
	return &sessiondv1.CommandReceipt{
		Accepted:       true,
		OperationState: sessiondv1.OperationState_OPERATION_STATE_COMPLETED,
		Outcome:        &sessiondv1.CommandReceipt_Completed{Completed: &sessiondv1.CommandResult{}},
		Session:        sess,
		Status:         sessiondv1.SessionStatus_SESSION_STATUS_IDLE,
	}
}

func TestRememberedAgentModelChoice_AntigravitySSH(t *testing.T) {
	ctx := context.Background()
	curProvider := "antigravity"
	curModel := "gemini-4-neon-high"
	curEffort := "high"

	var createdReqs []*sessiondv1.CreateSessionRequest
	srv := &mockDaemonServer{
		readModelCb: func(r *sessiondv1.ReadModelRequest) (*sessiondv1.ModelState, error) {
			return &sessiondv1.ModelState{
				Provider: &curProvider,
				Model:    &curModel,
				Effort:   &curEffort,
			}, nil
		},
		setModelCb: func(r *sessiondv1.SetModelRequest) (*sessiondv1.CommandReceipt, error) {
			if r.Provider != "" {
				curProvider = r.Provider
			}
			curModel = r.Model
			curEffort = antigravityEffortFromModel(r.Model)
			return completedTestReceipt(r.Session), nil
		},
		setReasoningCb: func(r *sessiondv1.SetReasoningRequest) (*sessiondv1.CommandReceipt, error) {
			curEffort = r.Effort
			curModel = "gemini-4-neon-" + r.Effort
			return completedTestReceipt(r.Session), nil
		},
		createCb: func(r *sessiondv1.CreateSessionRequest) (*sessiondv1.CommandReceipt, error) {
			createdReqs = append(createdReqs, r)
			return completedTestReceipt(&sessiondv1.SessionRef{
				SessionId:    "agy-new-" + string(rune('0'+len(createdReqs))),
				AgentId:      r.Target.AgentId,
				ConnectionId: r.Target.ConnectionId,
			}), nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	connID := "wsl"
	agentID := "ssh-antigravity-wsl"
	_, err := st.SaveSSHConnection(ctx, map[string]any{
		"id":        connID,
		"name":      "WSL",
		"host":      "127.0.0.1",
		"user":      "luwei",
		"workspace": "/home/luwei/workspace/OpsCore",
		"status":    "ready",
	})
	if err != nil {
		t.Fatalf("SaveSSHConnection: %v", err)
	}
	_, err = st.UpsertAgent(ctx, map[string]any{
		"id":            agentID,
		"kind":          "antigravity-ssh",
		"name":          "Antigravity · WSL",
		"connection_id": connID,
		"status":        "ready",
	})
	if err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}
	_, err = st.UpsertSession(ctx, map[string]any{
		"id":            "agy-existing",
		"agent_id":      agentID,
		"connection_id": connID,
		"title":         "Existing",
		"workspace":     "/home/luwei/workspace/OpsCore",
		"status":        "idle",
		"control_state": "owned",
		"updated_at":    "2026-12-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	// 1. User switches existing session to Gemini 4 Neon (XHigh) via /model
	setRec := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions/agy-existing/model",
		`{"agent_id":"ssh-antigravity-wsl","provider":"antigravity","model":"gemini-4-neon-xhigh"}`)
	if setRec.Code != http.StatusOK {
		t.Fatalf("set model failed: %d %s", setRec.Code, setRec.Body.String())
	}

	// 2. Creating a new session without explicit model/effort automatically reuses gemini-4-neon-xhigh
	createRec := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions",
		`{"agent_id":"ssh-antigravity-wsl","workspace":"/home/luwei/workspace/OpsCore"}`)
	if createRec.Code != http.StatusOK {
		t.Fatalf("create session failed: %d %s", createRec.Code, createRec.Body.String())
	}
	if len(createdReqs) != 1 {
		t.Fatalf("expected 1 CreateSession call, got %d", len(createdReqs))
	}
	agyOpts := createdReqs[0].GetAntigravity()
	if agyOpts == nil || agyOpts.GetModel() != "gemini-4-neon-xhigh" || agyOpts.Effort != nil {
		t.Fatalf("expected remembered model gemini-4-neon-xhigh without redundant effort, got %+v", agyOpts)
	}
	var createdSession map[string]any
	if err := json.Unmarshal(createRec.Body.Bytes(), &createdSession); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if createdSession["selected_model"] != "gemini-4-neon-xhigh" || createdSession["selected_reasoning_effort"] != "xhigh" {
		t.Fatalf("expected persisted selected_model/effort on new session, got %+v", createdSession)
	}

	// 3. Explicit override on create must win and must NOT clobber remembered choice
	overrideRec := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions",
		`{"agent_id":"ssh-antigravity-wsl","workspace":"/home/luwei/workspace/OpsCore","model":"gemini-4-carbon-low"}`)
	if overrideRec.Code != http.StatusOK {
		t.Fatalf("override create failed: %d %s", overrideRec.Code, overrideRec.Body.String())
	}
	if got := createdReqs[1].GetAntigravity().GetModel(); got != "gemini-4-carbon-low" {
		t.Fatalf("explicit override model = %q, want gemini-4-carbon-low", got)
	}

	// 4. Ephemeral create must NOT apply remembered choice
	ephRec := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions",
		`{"agent_id":"ssh-antigravity-wsl","workspace":"/home/luwei/workspace/OpsCore","ephemeral":true}`)
	if ephRec.Code != http.StatusOK {
		t.Fatalf("ephemeral create failed: %d %s", ephRec.Code, ephRec.Body.String())
	}
	if got := createdReqs[2].GetAntigravity().GetModel(); got != "" {
		t.Fatalf("ephemeral session should not apply remembered model, got %q", got)
	}

	// 5. Switching via /reasoning updates remembered model+effort too
	reasonRec := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions/agy-existing/reasoning",
		`{"agent_id":"ssh-antigravity-wsl","effort":"medium"}`)
	if reasonRec.Code != http.StatusOK {
		t.Fatalf("set reasoning failed: %d %s", reasonRec.Code, reasonRec.Body.String())
	}
	createRec2 := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions",
		`{"agent_id":"ssh-antigravity-wsl","workspace":"/home/luwei/workspace/OpsCore"}`)
	if createRec2.Code != http.StatusOK {
		t.Fatalf("second create failed: %d %s", createRec2.Code, createRec2.Body.String())
	}
	if got := createdReqs[3].GetAntigravity().GetModel(); got != "gemini-4-neon-medium" {
		t.Fatalf("expected updated remembered model gemini-4-neon-medium, got %q", got)
	}
}

func TestRememberedAgentModelChoice_CodexReconcilesEffortAndIsolatesAgents(t *testing.T) {
	ctx := context.Background()
	curProvider := "openai"
	curModel := "gpt-5.4"
	curEffort := ""
	var setReasoningCalls []*sessiondv1.SetReasoningRequest
	var createdReqs []*sessiondv1.CreateSessionRequest

	srv := &mockDaemonServer{
		readModelCb: func(r *sessiondv1.ReadModelRequest) (*sessiondv1.ModelState, error) {
			// Simulate newly created Codex thread where thread/start ignored effort until SetReasoning runs.
			if r.GetSession().GetSessionId() == "codex-new" {
				empty := ""
				return &sessiondv1.ModelState{Provider: &curProvider, Model: &curModel, Effort: &empty}, nil
			}
			return &sessiondv1.ModelState{Provider: &curProvider, Model: &curModel, Effort: &curEffort}, nil
		},
		setModelCb: func(r *sessiondv1.SetModelRequest) (*sessiondv1.CommandReceipt, error) {
			curProvider = r.Provider
			curModel = r.Model
			return completedTestReceipt(r.Session), nil
		},
		setReasoningCb: func(r *sessiondv1.SetReasoningRequest) (*sessiondv1.CommandReceipt, error) {
			setReasoningCalls = append(setReasoningCalls, r)
			curEffort = r.Effort
			return completedTestReceipt(r.Session), nil
		},
		createCb: func(r *sessiondv1.CreateSessionRequest) (*sessiondv1.CommandReceipt, error) {
			createdReqs = append(createdReqs, r)
			sid := "codex-new"
			if r.Target.GetAgentId() == "local-grok" {
				sid = "grok-new"
			}
			return completedTestReceipt(&sessiondv1.SessionRef{
				SessionId: sid,
				AgentId:   r.Target.AgentId,
			}), nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-codex", "kind": "codex", "name": "Codex", "status": "ready"})
	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-grok", "kind": "grok", "name": "Grok", "status": "ready"})
	_, err := st.UpsertSession(ctx, map[string]any{
		"id":            "codex-1",
		"agent_id":      "local-codex",
		"title":         "C1",
		"workspace":     "/ws",
		"status":        "idle",
		"control_state": "owned",
		"updated_at":    "2026-12-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	// Set Codex model and reasoning effort
	w1 := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions/codex-1/model",
		`{"agent_id":"local-codex","provider":"openai","model":"gpt-5.4"}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("codex set model failed: %d %s", w1.Code, w1.Body.String())
	}

	w2 := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions/codex-1/reasoning",
		`{"agent_id":"local-codex","effort":"high"}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("codex set reasoning failed: %d %s", w2.Code, w2.Body.String())
	}

	// Create new Codex session -> passes remembered provider/model/effort and reconciles effort post-create
	w3 := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions",
		`{"agent_id":"local-codex","workspace":"/ws"}`)
	if w3.Code != http.StatusOK {
		t.Fatalf("codex create failed: %d %s", w3.Code, w3.Body.String())
	}
	codexOpts := createdReqs[0].GetCodex()
	if codexOpts == nil || codexOpts.GetProvider() != "openai" || codexOpts.GetModel() != "gpt-5.4" || codexOpts.GetEffort() != "high" {
		t.Fatalf("unexpected codex create options: %+v", codexOpts)
	}
	if len(setReasoningCalls) != 2 || setReasoningCalls[1].GetSession().GetSessionId() != "codex-new" || setReasoningCalls[1].GetEffort() != "high" {
		t.Fatalf("expected post-create SetReasoning(high) on codex-new, got %+v", setReasoningCalls)
	}

	// Create new Grok session -> completely isolated from Codex's remembered choice
	w4 := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions",
		`{"agent_id":"local-grok","workspace":"/ws"}`)
	if w4.Code != http.StatusOK {
		t.Fatalf("grok create failed: %d %s", w4.Code, w4.Body.String())
	}
	if grokOpts := createdReqs[1].GetGrok(); grokOpts == nil || grokOpts.GetModel() != "" || grokOpts.GetEffort() != "" {
		t.Fatalf("grok create should not inherit codex choice: %+v", grokOpts)
	}
}

func TestRememberedAgentModelChoice_FallsBackAndClearsStaleModel(t *testing.T) {
	ctx := context.Background()
	var calls []*sessiondv1.CreateSessionRequest

	srv := &mockDaemonServer{
		createCb: func(r *sessiondv1.CreateSessionRequest) (*sessiondv1.CommandReceipt, error) {
			calls = append(calls, r)
			if r.GetAntigravity().GetModel() == "stale-removed-model" {
				return &sessiondv1.CommandReceipt{
					Accepted:       false,
					OperationState: sessiondv1.OperationState_OPERATION_STATE_COMPLETED,
					Outcome: &sessiondv1.CommandReceipt_Rejected{
						Rejected: &sessiondv1.BusinessError{Message: "unknown Antigravity model"},
					},
				}, nil
			}
			return completedTestReceipt(&sessiondv1.SessionRef{
				SessionId: "agy-fallback",
				AgentId:   r.Target.AgentId,
			}), nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "Antigravity", "status": "ready"})
	if err := st.SetPreference(ctx, agentLastModelPreferenceKey("local-antigravity"), agentLastModelChoice{
		Provider: "antigravity",
		Model:    "stale-removed-model",
		Effort:   "xhigh",
	}, true); err != nil {
		t.Fatalf("seed stale pref: %v", err)
	}

	rec := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions",
		`{"agent_id":"local-antigravity","workspace":"/ws"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected fallback create to succeed, got %d %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 2 {
		t.Fatalf("expected 2 CreateSession attempts (stale + fallback), got %d", len(calls))
	}
	if calls[0].GetAntigravity().GetModel() != "stale-removed-model" {
		t.Fatalf("attempt 1 model = %q, want stale-removed-model", calls[0].GetAntigravity().GetModel())
	}
	if calls[1].GetAntigravity().GetModel() != "" || calls[1].GetAntigravity().GetEffort() != "" {
		t.Fatalf("attempt 2 should use native default, got %+v", calls[1].GetAntigravity())
	}

	// Stale preference must be cleared after successful fallback
	pref, err := st.GetPreference(ctx, agentLastModelPreferenceKey("local-antigravity"))
	if err != nil {
		t.Fatalf("GetPreference: %v", err)
	}
	if pref.Exists {
		t.Fatalf("expected stale remembered choice to be deleted after fallback, got %+v", pref.Value)
	}
}

func TestRememberedAgentModelChoice_PreservesPreferenceWhenDaemonUnavailable(t *testing.T) {
	ctx := context.Background()
	attempts := 0

	srv := &mockDaemonServer{
		createCb: func(r *sessiondv1.CreateSessionRequest) (*sessiondv1.CommandReceipt, error) {
			attempts++
			return nil, status.Error(codes.Unavailable, "daemon temporarily down")
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "Antigravity", "status": "ready"})
	_ = st.SetPreference(ctx, agentLastModelPreferenceKey("local-antigravity"), agentLastModelChoice{
		Provider: "antigravity",
		Model:    "gemini-4-neon-xhigh",
		Effort:   "xhigh",
	}, true)

	rec := doTestAuthedJSON(h, http.MethodPost, "/api/v1/sessions",
		`{"agent_id":"local-antigravity","workspace":"/ws"}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on daemon unavailable, got %d", rec.Code)
	}
	if attempts != 1 {
		t.Fatalf("should not retry when daemon is unavailable, got %d attempts", attempts)
	}
	pref, _ := st.GetPreference(ctx, agentLastModelPreferenceKey("local-antigravity"))
	if !pref.Exists {
		t.Fatalf("must preserve remembered choice when daemon is unavailable")
	}
}
