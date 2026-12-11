package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type swarmQueryMockRuntime struct {
	pb.UnimplementedRuntimeQueryServer
	mu      sync.Mutex
	lastReq *pb.NativeQueryRequest
	resp    map[string]any
	err     error
}

func (m *swarmQueryMockRuntime) QueryNative(_ context.Context, req *pb.NativeQueryRequest) (*pb.NativeQueryResponse, error) {
	m.mu.Lock()
	m.lastReq = req
	resp := m.resp
	err := m.err
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(resp)
	return &pb.NativeQueryResponse{
		Result: &pb.NativeJson{
			Schema:   "astrorder.session.swarm.v1",
			Utf8Json: b,
		},
	}, nil
}

func TestHandleGetSessionSwarmAntigravityAndNonAntigravity(t *testing.T) {
	coordID := "11111111-1111-4111-8111-111111111111"
	workerID := "22222222-2222-4222-8222-222222222222"
	rt := &swarmQueryMockRuntime{
		resp: map[string]any{
			"supported":              true,
			"available":              true,
			"active":                 true,
			"kind":                   "swarm",
			"title":                  "Swarm Demo",
			"coordinator_session_id": coordID,
			"current_session_id":     coordID,
			"is_coordinator":         true,
			"summary":                map[string]any{"total": 2, "working": 1, "waiting": 1, "stopped": 0, "killed": 0},
			"members": []any{
				map[string]any{"name": "coordinator", "is_coordinator": true, "conversation_id": coordID, "state": "waiting"},
				map[string]any{"name": "worker-1", "is_coordinator": false, "conversation_id": workerID, "state": "working"},
			},
			"board":      []any{},
			"updated_at": "2026-11-22T12:00:00Z",
		},
	}

	h, st, _, cleanup := setupTestServerWithCustomRuntime(t, &mockDaemonServer{}, rt)
	defer cleanup()
	ctx := context.Background()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "Antigravity", "status": "ready"})
	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-codex", "kind": "codex", "name": "Codex", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": coordID, "agent_id": "local-antigravity", "status": "idle", "control_state": "owned", "updated_at": "2026-11-22T12:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "codex-1", "agent_id": "local-codex", "status": "idle", "control_state": "owned", "updated_at": "2026-11-22T12:00:00Z"})

	// 1. Antigravity session query forwards member_conversation_id & member_limit and enriches agent_id/in_catalog.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity&member_conversation_id="+workerID+"&member_limit=15", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rt.lastReq == nil || rt.lastReq.GetAntigravitySessionSwarm() == nil {
		t.Fatalf("expected AntigravitySessionSwarm gRPC query, got %+v", rt.lastReq)
	}
	q := rt.lastReq.GetAntigravitySessionSwarm()
	if q.GetConversationId() != coordID || q.GetMemberConversationId() != workerID || q.GetMemberLimit() != 15 {
		t.Fatalf("unexpected gRPC query params: %+v", q)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	members := payload["members"].([]any)
	m0 := members[0].(map[string]any)
	m1 := members[1].(map[string]any)
	// Working members must be sorted ahead of waiting members.
	if m0["name"] != "worker-1" || m0["state"] != "working" || m0["in_catalog"] != false || m0["agent_id"] != "local-antigravity" {
		t.Fatalf("expected working worker-1 first with in_catalog=false, got %+v", m0)
	}
	if m1["name"] != "coordinator" || m1["state"] != "waiting" || m1["in_catalog"] != true || m1["agent_id"] != "local-antigravity" {
		t.Fatalf("expected waiting coordinator second with in_catalog=true, got %+v", m1)
	}

	// 2. Non-Antigravity session returns supported=false cleanly without hitting gRPC.
	rt.lastReq = nil
	codexReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/codex-1/swarm?agent_id=local-codex", nil)
	codexReq.Header.Set("Authorization", "Bearer browser-sec")
	codexRec := httptest.NewRecorder()
	h.ServeHTTP(codexRec, codexReq)
	if codexRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for codex, got %d: %s", codexRec.Code, codexRec.Body.String())
	}
	if rt.lastReq != nil {
		t.Fatal("non-antigravity session must not invoke QueryNative")
	}
	var codexPayload map[string]any
	_ = json.Unmarshal(codexRec.Body.Bytes(), &codexPayload)
	if codexPayload["supported"] != false || codexPayload["available"] != false {
		t.Fatalf("unexpected codex response: %+v", codexPayload)
	}

	// 3. Pre-upgrade small kernel degrades gracefully with needs_daemon_upgrade=true.
	rt.err = status.Error(codes.InvalidArgument, "native query request is invalid")
	upReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity", nil)
	upReq.Header.Set("Authorization", "Bearer browser-sec")
	upRec := httptest.NewRecorder()
	h.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected graceful 200 on pre-upgrade daemon, got %d: %s", upRec.Code, upRec.Body.String())
	}
	var upPayload map[string]any
	_ = json.Unmarshal(upRec.Body.Bytes(), &upPayload)
	if upPayload["needs_daemon_upgrade"] != true || upPayload["supported"] != true {
		t.Fatalf("expected needs_daemon_upgrade=true, got %+v", upPayload)
	}

	// 4. Existing non-ephemeral Swarm worker rows in catalog are backfilled to ephemeral=true and titled @name.
	rt.err = nil
	_, _ = st.UpsertSession(ctx, map[string]any{"id": workerID, "agent_id": "local-antigravity", "title": workerID, "status": "idle", "control_state": "unbound", "ephemeral": false, "updated_at": "2026-11-22T12:00:00Z"})
	backfillReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity", nil)
	backfillReq.Header.Set("Authorization", "Bearer browser-sec")
	backfillRec := httptest.NewRecorder()
	h.ServeHTTP(backfillRec, backfillReq)
	if backfillRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on backfill, got %d: %s", backfillRec.Code, backfillRec.Body.String())
	}
	workerRow, err := st.GetSession(ctx, "local-antigravity", workerID)
	if err != nil || workerRow == nil {
		t.Fatalf("GetSession(worker) failed: %v", err)
	}
	if workerRow["ephemeral"] != true || workerRow["title"] != "@worker-1" {
		t.Fatalf("expected worker backfilled to ephemeral=true and @worker-1, got %+v", workerRow)
	}
	coordRow, _ := st.GetSession(ctx, "local-antigravity", coordID)
	if coordRow["ephemeral"] == true {
		t.Fatalf("coordinator must remain non-ephemeral, got %+v", coordRow)
	}

	// 5. Reconciles live owned running coordinator when native summaries report all stopped.
	_, _ = st.UpsertSession(ctx, map[string]any{"id": coordID, "agent_id": "local-antigravity", "status": "running", "control_state": "owned", "updated_at": "2026-11-22T12:05:00Z"})
	rt.resp = map[string]any{
		"supported":              true,
		"available":              true,
		"active":                 false,
		"kind":                   "subagents",
		"title":                  "Review Team",
		"coordinator_session_id": coordID,
		"current_session_id":     coordID,
		"is_coordinator":         true,
		"summary":                map[string]any{"total": 3, "working": 0, "waiting": 0, "stopped": 3, "killed": 0},
		"members": []any{
			map[string]any{"name": "coordinator", "is_coordinator": true, "conversation_id": coordID, "state": "stopped", "updated_at": "2026-11-22T12:01:00Z"},
			map[string]any{"name": "old-reviewer", "is_coordinator": false, "conversation_id": workerID, "state": "stopped", "updated_at": "2026-11-22T11:00:00Z"},
			map[string]any{"name": "new-auditor", "is_coordinator": false, "conversation_id": "33333333-3333-4333-8333-333333333333", "state": "stopped", "updated_at": "2026-11-22T12:04:00Z"},
		},
		"board":      []any{},
		"updated_at": "2026-11-22T12:04:00Z",
	}
	liveReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity", nil)
	liveReq.Header.Set("Authorization", "Bearer browser-sec")
	liveRec := httptest.NewRecorder()
	h.ServeHTTP(liveRec, liveReq)
	if liveRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on live reconciliation, got %d: %s", liveRec.Code, liveRec.Body.String())
	}
	var livePayload map[string]any
	if err := json.Unmarshal(liveRec.Body.Bytes(), &livePayload); err != nil {
		t.Fatal(err)
	}
	if livePayload["title"] != "Review Team" {
		t.Fatalf("expected explicit swarm title preserved, got %v", livePayload["title"])
	}
	if livePayload["active"] != true {
		t.Fatalf("expected active=true while owned coordinator is running, got %+v", livePayload)
	}
	liveMembers := livePayload["members"].([]any)
	if liveMembers[0].(map[string]any)["name"] != "coordinator" || liveMembers[0].(map[string]any)["state"] != "working" {
		t.Fatalf("expected reconciled running coordinator first, got %+v", liveMembers[0])
	}
	if liveMembers[1].(map[string]any)["name"] != "new-auditor" {
		t.Fatalf("expected more recently updated new-auditor ahead of old-reviewer, got %+v", liveMembers[1])
	}

	// 6. When Swarm falls back to the coordinator's native title, prefer Astrorder's stored session list title.
	_, _ = st.UpdateSession(ctx, "local-antigravity", coordID, map[string]any{"title": "功能迭代"})
	rt.resp = map[string]any{
		"supported":              true,
		"available":              true,
		"active":                 false,
		"kind":                   "subagents",
		"title":                  "UI/UX Review Of Astrorder",
		"coordinator_session_id": coordID,
		"current_session_id":     coordID,
		"is_coordinator":         true,
		"summary":                map[string]any{"total": 1, "working": 0, "waiting": 0, "stopped": 1, "killed": 0},
		"members": []any{
			map[string]any{"name": "coordinator", "is_coordinator": true, "conversation_id": coordID, "title": "UI/UX Review Of Astrorder", "state": "stopped"},
		},
		"board":      []any{},
		"updated_at": "2026-11-22T12:06:00Z",
	}
	titleReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity", nil)
	titleReq.Header.Set("Authorization", "Bearer browser-sec")
	titleRec := httptest.NewRecorder()
	h.ServeHTTP(titleRec, titleReq)
	if titleRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", titleRec.Code, titleRec.Body.String())
	}
	var titlePayload map[string]any
	_ = json.Unmarshal(titleRec.Body.Bytes(), &titlePayload)
	if titlePayload["title"] != "功能迭代" {
		t.Fatalf("expected fallback swarm title replaced with stored session title, got %v", titlePayload["title"])
	}
	titleMembers := titlePayload["members"].([]any)
	if titleMembers[0].(map[string]any)["title"] != "功能迭代" {
		t.Fatalf("expected coordinator member title replaced with stored session title, got %+v", titleMembers[0])
	}

	// 7. Stale-while-revalidate: aged freshUntil with valid staleUntil returns cached body immediately
	// and refreshes in the background without blocking the HTTP handler.
	h.swarmCacheMu.Lock()
	for k, v := range h.swarmCache {
		v.freshUntil = time.Now().Add(-time.Second)
		v.staleUntil = time.Now().Add(time.Minute)
		h.swarmCache[k] = v
	}
	h.swarmCacheMu.Unlock()

	rt.mu.Lock()
	rt.resp = map[string]any{
		"supported":              true,
		"available":              true,
		"active":                 false,
		"kind":                   "subagents",
		"title":                  "Refreshed Title",
		"coordinator_session_id": coordID,
		"current_session_id":     coordID,
		"is_coordinator":         true,
		"summary":                map[string]any{"total": 1, "working": 0, "waiting": 0, "stopped": 1, "killed": 0},
		"members":                []any{},
		"board":                  []any{},
		"updated_at":             "2026-11-22T12:07:00Z",
	}
	rt.mu.Unlock()
	swrReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity", nil)
	swrReq.Header.Set("Authorization", "Bearer browser-sec")
	swrRec := httptest.NewRecorder()
	h.ServeHTTP(swrRec, swrReq)
	if swrRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on SWR stale hit, got %d", swrRec.Code)
	}
	var swrPayload map[string]any
	_ = json.Unmarshal(swrRec.Body.Bytes(), &swrPayload)
	if swrPayload["title"] != "功能迭代" {
		t.Fatalf("expected immediate stale cached title, got %v", swrPayload["title"])
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		afterReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity", nil)
		afterReq.Header.Set("Authorization", "Bearer browser-sec")
		afterRec := httptest.NewRecorder()
		h.ServeHTTP(afterRec, afterReq)
		var afterPayload map[string]any
		_ = json.Unmarshal(afterRec.Body.Bytes(), &afterPayload)
		if afterPayload["title"] == "Refreshed Title" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 8. Turning updated_at forward (typical mid-turn timestamp tick) while status & title stay
	// unchanged must still hit SWR immediately and refresh in the background without blocking.
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":            coordID,
		"agent_id":      "local-antigravity",
		"title":         "功能迭代",
		"status":        "running",
		"control_state": "owned",
		"updated_at":    "2026-11-22T12:09:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	rt.resp = map[string]any{
		"supported":              true,
		"available":              true,
		"active":                 false,
		"kind":                   "subagents",
		"title":                  "Tick Refreshed Title",
		"coordinator_session_id": coordID,
		"current_session_id":     coordID,
		"is_coordinator":         true,
		"summary":                map[string]any{"total": 1, "working": 0, "waiting": 0, "stopped": 1, "killed": 0},
		"members":                []any{},
		"board":                  []any{},
		"updated_at":             "2026-11-22T12:09:00Z",
	}
	rt.mu.Unlock()
	tickReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity", nil)
	tickReq.Header.Set("Authorization", "Bearer browser-sec")
	tickRec := httptest.NewRecorder()
	h.ServeHTTP(tickRec, tickReq)
	if tickRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on updated_at tick SWR hit, got %d", tickRec.Code)
	}
	var tickPayload map[string]any
	_ = json.Unmarshal(tickRec.Body.Bytes(), &tickPayload)
	if tickPayload["title"] != "Refreshed Title" {
		t.Fatalf("expected immediate cached body on updated_at tick, got %v", tickPayload["title"])
	}
	tickDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(tickDeadline) {
		afterReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+coordID+"/swarm?agent_id=local-antigravity", nil)
		afterReq.Header.Set("Authorization", "Bearer browser-sec")
		afterRec := httptest.NewRecorder()
		h.ServeHTTP(afterRec, afterReq)
		var afterPayload map[string]any
		_ = json.Unmarshal(afterRec.Body.Bytes(), &afterPayload)
		if afterPayload["title"] == "Tick Refreshed Title" {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("expected SWR background refresh after updated_at tick to update cached swarm payload")
}

func TestHandleGetSessionSwarmHermesSubagentsAndPreview(t *testing.T) {
	parentSID := "hermes-parent-1"
	childSID := "20261211_110000_child1"
	rt := &swarmQueryMockRuntime{
		resp: map[string]any{
			"result": map[string]any{
				"session_id": parentSID,
				"info": map[string]any{
					"title": "Hermes 主会话",
					"model": "google/gemini-4-neon",
				},
				"messages": []any{
					map[string]any{
						"id":        "m-dispatch",
						"role":      "tool",
						"tool_name": "delegate_task",
						"content":   `{"status":"dispatched","mode":"background","count":1,"delegation_id":"deleg_hist1","goals":["审查历史代码变更"],"subagent_ids":["sa-hist-1"]}`,
						"timestamp": float64(1787885907),
					},
					map[string]any{
						"id":        "m-complete",
						"role":      "user",
						"content":   "[ASYNC DELEGATION BATCH COMPLETE — deleg_hist1]\nRole: leaf   Model: gpt-5.6-sol   Total duration: 12.3s\n\n--- ✓ TASK 1/1: 审查历史代码变更\nPASS — 未发现 blocker 问题。",
						"timestamp": float64(1787886000),
					},
				},
			},
		},
	}

	h, st, _, cleanup := setupTestServerWithCustomRuntime(t, &mockDaemonServer{}, rt)
	defer cleanup()
	ctx := context.Background()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-hermes-default", "kind": "hermes", "name": "Hermes", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":             parentSID,
		"agent_id":       "local-hermes-default",
		"title":          "Hermes 主会话",
		"status":         "running",
		"control_state":  "owned",
		"selected_model": "google/gemini-4-neon",
		"updated_at":     "2026-12-11T03:00:00Z",
	})
	// Seed one live subagent task (running) with child_session_id and tool_history
	_, err := st.UpsertTask(ctx, map[string]any{
		"id":         "hermes:subagent:sa-live-1",
		"session_id": parentSID,
		"agent_id":   "local-hermes-default",
		"kind":       "subagent",
		"title":      "并行排查前端单测",
		"status":     "running",
		"target_id":  childSID,
		"progress": map[string]any{
			"source":           "hermes",
			"subagent_id":      "sa-live-1",
			"child_session_id": childSID,
			"goal":             "并行排查前端单测",
			"model":            "gpt-5.6-sol",
			"tool_name":        "terminal",
			"tool_preview":     "npx vitest run",
			"tool_history": []any{
				map[string]any{"tool": "read_file", "preview": "WorkspaceChangesPanel.tsx"},
				map[string]any{"tool": "terminal", "preview": "npx vitest run"},
			},
		},
		"logs":       []any{},
		"created_at": "2026-12-11T03:00:00Z",
		"updated_at": "2026-12-11T03:00:00Z",
	})
	if err != nil {
		t.Fatalf("UpsertTask failed: %v", err)
	}

	// 1. Roster query merges live running task + historical completed delegation
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+parentSID+"/swarm?agent_id=local-hermes-default", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["supported"] != true || payload["available"] != true || payload["active"] != true || payload["kind"] != "subagents" {
		t.Fatalf("unexpected hermes swarm envelope: %+v", payload)
	}
	members, _ := payload["members"].([]any)
	if len(members) != 3 {
		t.Fatalf("expected 3 members (coordinator + live subagent + historical subagent), got %d: %+v", len(members), members)
	}
	// Check both subagents exist with expected states
	byConv := map[string]map[string]any{}
	for _, raw := range members {
		m := raw.(map[string]any)
		byConv[stringValue(m, "conversation_id")] = m
	}
	if byConv[childSID]["state"] != "working" || byConv[childSID]["model"] != "gpt-5.6-sol" {
		t.Fatalf("expected live child working with model gpt-5.6-sol, got %+v", byConv[childSID])
	}
	histMember := byConv["subagent:sa-hist-1"]
	if histMember == nil || histMember["state"] != "stopped" || histMember["model"] != "gpt-5.6-sol" {
		t.Fatalf("expected completed historical delegation subagent:sa-hist-1 stopped, got %+v", histMember)
	}

	// 2. Preview query for synthetic subagent ID synthesizes messages cleanly without failing
	prevReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+parentSID+"/swarm?agent_id=local-hermes-default&member_conversation_id=subagent:sa-hist-1&member_limit=10", nil)
	prevReq.Header.Set("Authorization", "Bearer browser-sec")
	prevRec := httptest.NewRecorder()
	h.ServeHTTP(prevRec, prevReq)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on preview, got %d: %s", prevRec.Code, prevRec.Body.String())
	}
	var prevPayload map[string]any
	_ = json.Unmarshal(prevRec.Body.Bytes(), &prevPayload)
	msgs, _ := prevPayload["member_messages"].([]any)
	if len(msgs) < 2 {
		t.Fatalf("expected synthesized goal + summary preview messages, got %+v", msgs)
	}
}
