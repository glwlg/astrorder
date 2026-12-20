package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/concierge"
	"astrorder.dev/app-server/internal/desktopcontrol"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
	"github.com/coder/websocket"
)

type stubEventHub struct {
	mu   sync.Mutex
	subs map[chan *store.Event]struct{}
}

func newStubEventHub() *stubEventHub {
	return &stubEventHub{subs: make(map[chan *store.Event]struct{})}
}

func (h *stubEventHub) Subscribe() (<-chan *store.Event, func()) {
	ch := make(chan *store.Event, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *stubEventHub) Emit(evType string, data map[string]any) {
	ev := &store.Event{Type: evType, Data: data}
	h.mu.Lock()
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	h.mu.Unlock()
}

func openLiveTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "live-tools-test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestDirectTodosAndMeetingsLiveTools(t *testing.T) {
	ctx := context.Background()
	st := openLiveTestStore(t)

	// Seed personal todos.
	t1, err := settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:     "回家测试双全工语音",
		Priority: "high",
		DueDate:  "2026-12-18",
	})
	if err != nil {
		t.Fatalf("CreateTodo t1: %v", err)
	}
	_, err = settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:     "整理架构评审文档",
		Priority: "medium",
	})
	if err != nil {
		t.Fatalf("CreateTodo t2: %v", err)
	}

	// Seed a recorded meeting with decisions, risks, and action items.
	recs := []meetings.MeetingRecord{
		{
			ID:              "mtg_arch_01",
			Title:           "星序语音架构评审会",
			MeetingDate:     "2026-12-18",
			DurationSeconds: 1800,
			Participants:    []string{"郭路炜", "陈凌霄"},
			Summary:         "敲定了 Gemini Live Duplex 1 直连工具与主动回告方案。",
			Decisions:       []string{"所有审批必须二次口头确认", "双全工下默认屏蔽旧 TTS 避免重音"},
			Risks:           []string{"公网代理断连需自动续接"},
			ActionItems: []meetings.MeetingActionItem{
				{
					ID:           "mai_1",
					MeetingID:    "mtg_arch_01",
					MeetingTitle: "星序语音架构评审会",
					Text:         "补齐会议与待办直连查询工具",
					Owner:        "郭路炜",
					Status:       "open",
					Priority:     "high",
				},
			},
			MinutesMarkdown: "# 星序语音架构评审会\n核心结论：直连工具 + 后台回告。",
		},
	}
	if err := st.SetPreference(ctx, meetings.PrefMeetingsRecords, recs, true); err != nil {
		t.Fatalf("seed meetings: %v", err)
	}

	h := NewHandler(Options{Store: st})
	var refMu sync.RWMutex
	var refSeq atomic.Int32
	refs := map[string]desktopcontrol.ResolvedTarget{}
	tracker := newLiveSessionTracker(time.Now().UTC())

	// 1. list_todos returns both personal todos and open meeting action items.
	res, isErr := h.executeLiveTool(ctx, "list_todos", map[string]any{"status": "open"}, &refMu, refs, &refSeq, tracker)
	if isErr || res["ok"] != true {
		t.Fatalf("list_todos failed: %#v", res)
	}
	if res["open_personal_count"].(int) != 2 || res["open_meeting_action_count"].(int) != 1 {
		t.Fatalf("unexpected todo counts: %#v", res)
	}

	// 2. update_todo by fuzzy query marks the matching personal todo done.
	res, isErr = h.executeLiveTool(ctx, "update_todo", map[string]any{
		"query":  "双全工语音",
		"status": "done",
	}, &refMu, refs, &refSeq, tracker)
	if isErr || res["ok"] != true || res["id"] != t1.ID || res["status"] != "done" {
		t.Fatalf("update_todo failed: %#v", res)
	}

	// 3. list_meetings with query returns full detail when 1 meeting matches.
	res, isErr = h.executeLiveTool(ctx, "list_meetings", map[string]any{"query": "架构评审"}, &refMu, refs, &refSeq, tracker)
	if isErr || res["ok"] != true {
		t.Fatalf("list_meetings query failed: %#v", res)
	}
	mtg, ok := res["meeting"].(map[string]any)
	if !ok || mtg["id"] != "mtg_arch_01" {
		t.Fatalf("expected detailed meeting object, got: %#v", res)
	}
	decisions := mtg["decisions"].([]string)
	if len(decisions) != 2 {
		t.Fatalf("expected 2 decisions, got: %#v", decisions)
	}
}

func TestDirectApprovalsAndSessionsLiveTools(t *testing.T) {
	ctx := context.Background()
	st := openLiveTestStore(t)
	repo := noosphere.NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}

	// Seed a Noosphere OA PreFlightPack.
	packs := []noosphere.PreFlightPack{
		{
			ID:                "pf_oa_01",
			RealmID:           "realm_work",
			Source:            "oa_sentinel",
			AutonomyLevel:     "L2",
			Status:            "pending",
			Title:             "系统（网络）变更-包桢",
			Summary:           "申请开通两台商旅后端应用访问权限",
			RecommendedAction: "wait",
			Recommendation:    "前置流转意见尚未出现其他小组长同意，建议暂缓等待",
			WaitCondition:     "等待其他小组长在流转意见中同意",
			Confidence:        0.92,
			CreatedAt:         "2026-12-18T08:00:00Z",
		},
	}
	if err := st.SetPreference(ctx, noosphere.PrefPreFlightPacks, packs, true); err != nil {
		t.Fatalf("seed preflight packs: %v", err)
	}

	// Seed an Agent approval in store + Concierge service with a submit spy.
	var (
		submitMu      sync.Mutex
		submittedCmds []map[string]any
		watchedKeys   []string
	)
	submitFn := func(_ context.Context, payload map[string]any) (map[string]any, error) {
		submitMu.Lock()
		submittedCmds = append(submittedCmds, payload)
		submitMu.Unlock()
		return map[string]any{"ok": true}, nil
	}
	concSvc := concierge.NewService(concierge.Options{
		Store:         st,
		Noosphere:     repo,
		SessionSubmit: submitFn,
	})
	if err := st.SetPreference(ctx, `approval:["codex","sess_live_1","appr_1"]`, map[string]any{
		"id":         "appr_1",
		"agent_id":   "codex",
		"session_id": "sess_live_1",
		"state":      "pending",
		"title":      "运行生产数据库迁移脚本",
		"summary":    "执行 alembic upgrade head",
		"created_at": "2026-12-18T08:30:00Z",
	}, true); err != nil {
		t.Fatalf("seed approval: %v", err)
	}

	// Seed an active session and an archived session.
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id":   "codex",
		"id":         "sess_live_1",
		"title":      "星序语音助手开发",
		"status":     "running",
		"workspace":  "/home/luwei/workspace/glwlg/astrorder",
		"updated_at": "2026-12-18T09:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertSession active: %v", err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id":   "codex",
		"id":         "sess_old_archived",
		"title":      "已归档旧会话",
		"status":     "idle",
		"archived":   true,
		"updated_at": "2026-12-01T09:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertSession archived: %v", err)
	}

	h := NewHandler(Options{
		Store:         st,
		Concierge:     concSvc,
		Noosphere:     repo,
		SessionSubmit: submitFn,
		WatchSession: func(_ context.Context, aid, sid, _ string) (string, error) {
			submitMu.Lock()
			watchedKeys = append(watchedKeys, aid+"::"+sid)
			submitMu.Unlock()
			return "watch_live_1", nil
		},
	})
	var refMu sync.RWMutex
	var refSeq atomic.Int32
	refs := map[string]desktopcontrol.ResolvedTarget{}
	tracker := newLiveSessionTracker(time.Now().UTC())

	// 1. list_approvals aggregates both Agent/Concierge decisions and Noosphere OA PreFlightPacks.
	res, isErr := h.executeLiveTool(ctx, "list_approvals", map[string]any{}, &refMu, refs, &refSeq, tracker)
	if isErr || res["ok"] != true {
		t.Fatalf("list_approvals failed: %#v", res)
	}
	if res["agent_and_concierge_count"].(int) != 1 || res["oa_and_preflight_count"].(int) != 1 {
		t.Fatalf("unexpected approval counts: %#v", res)
	}

	// 2. resolve_approval MUST block without confirmed=true!
	res, isErr = h.executeLiveTool(ctx, "resolve_approval", map[string]any{
		"action": "approve",
	}, &refMu, refs, &refSeq, tracker)
	if !isErr || res["requires_confirmation"] != true {
		t.Fatalf("expected confirmation gate block, got isErr=%v res=%#v", isErr, res)
	}
	submitMu.Lock()
	if len(submittedCmds) != 0 {
		t.Fatalf("expected zero submitted commands before confirmation, got %d", len(submittedCmds))
	}
	submitMu.Unlock()

	// 3. resolve_approval executes once confirmed=true is passed.
	res, isErr = h.executeLiveTool(ctx, "resolve_approval", map[string]any{
		"action":    "approve",
		"confirmed": true,
	}, &refMu, refs, &refSeq, tracker)
	if isErr || res["ok"] != true {
		t.Fatalf("expected confirmed resolve_approval to succeed, got isErr=%v res=%#v", isErr, res)
	}

	// 4. list_sessions excludes archived sessions by default and reports running_count.
	res, isErr = h.executeLiveTool(ctx, "list_sessions", map[string]any{"status": "active"}, &refMu, refs, &refSeq, tracker)
	if isErr || res["ok"] != true {
		t.Fatalf("list_sessions failed: %#v", res)
	}
	if res["running_count"].(int) != 1 {
		t.Fatalf("expected running_count=1, got %#v", res)
	}
	sessList := res["sessions"].([]map[string]any)
	if len(sessList) != 1 || sessList[0]["session_key"] != "codex::sess_live_1" {
		t.Fatalf("unexpected sessions list: %#v", sessList)
	}

	// 5. send_to_session resolves by query, submits command with id + action=send, and registers watch!
	res, isErr = h.executeLiveTool(ctx, "send_to_session", map[string]any{
		"session_query": "语音助手开发",
		"prompt":        "顺便把 live 包单测也跑一遍",
	}, &refMu, refs, &refSeq, tracker)
	if isErr || res["ok"] != true || res["watch_registered"] != true {
		t.Fatalf("send_to_session failed: isErr=%v res=%#v", isErr, res)
	}
	submitMu.Lock()
	lastCmd := submittedCmds[len(submittedCmds)-1]
	if lastCmd["action"] != "send" || lastCmd["agent_id"] != "codex" || lastCmd["session_id"] != "sess_live_1" || strings.TrimSpace(lastCmd["id"].(string)) == "" {
		t.Fatalf("unexpected send_to_session command payload: %#v", lastCmd)
	}
	if len(watchedKeys) != 1 || watchedKeys[0] != "codex::sess_live_1" {
		t.Fatalf("expected watch registration for codex::sess_live_1, got %#v", watchedKeys)
	}
	submitMu.Unlock()
}

func TestLiveSessionTrackerDiffsAndProactiveWSBridge(t *testing.T) {
	// Unit test liveSessionTracker transitions first.
	tr := newLiveSessionTracker(time.Now().UTC())
	tr.Seed(concierge.LiveState{
		Briefings: []concierge.BriefingNotice{
			{ID: "brief_old", Kind: "completion", Title: "旧任务", Summary: "连接前已完成"},
		},
		PendingDecisions: []concierge.PendingDecision{
			{ID: "dec_old", Title: "旧审批"},
		},
		LastReply:   &concierge.ReplySnapshot{ID: "rep_old", Text: "旧回复"},
		StewardBusy: false,
	})

	// Replaying identical state emits zero updates.
	if upds := tr.DiffState(concierge.LiveState{
		Briefings:        []concierge.BriefingNotice{{ID: "brief_old", Kind: "completion", Title: "旧任务"}},
		PendingDecisions: []concierge.PendingDecision{{ID: "dec_old", Title: "旧审批"}},
		LastReply:        &concierge.ReplySnapshot{ID: "rep_old", Text: "旧回复"},
	}); len(upds) != 0 {
		t.Fatalf("expected 0 updates for seeded state, got %#v", upds)
	}

	// Simulate Steward becoming busy, then finishing + new completion briefing + new approval.
	_ = tr.DiffState(concierge.LiveState{
		StewardBusy: true,
		LastReply:   &concierge.ReplySnapshot{ID: "rep_ack", Text: "已交给常驻化身处理"},
	})
	upds := tr.DiffState(concierge.LiveState{
		StewardBusy: false,
		LastReply:   &concierge.ReplySnapshot{ID: "rep_done", Text: "已经帮你把所有单测跑完了，全部通过。"},
		Briefings: []concierge.BriefingNotice{
			{ID: "brief_new", Kind: "completion", Title: "单测回归", Summary: "18 个测试全部通过", SpokenText: "单测回归已完成，18 个测试全部通过。"},
			{ID: "brief_old", Kind: "completion", Title: "旧任务"},
		},
		PendingDecisions: []concierge.PendingDecision{
			{ID: "dec_old", Title: "旧审批"},
			{ID: "dec_new", Title: "推送代码到远端仓库", Summary: "git push origin main"},
		},
	})
	if len(upds) != 3 {
		t.Fatalf("expected 3 proactive updates (job_completed, steward_reply, approval_needed), got %d: %#v", len(upds), upds)
	}
	kinds := map[string]bool{}
	for _, u := range upds {
		kinds[u.Kind] = true
	}
	if !kinds["job_completed"] || !kinds["steward_reply"] || !kinds["approval_needed"] {
		t.Fatalf("missing expected update kinds: %#v", upds)
	}
	if drained := tr.ConsumeUnread(); len(drained) != 3 {
		t.Fatalf("expected 3 unread updates on ConsumeUnread, got %d", len(drained))
	}
	if drainedAgain := tr.ConsumeUnread(); len(drainedAgain) != 0 {
		t.Fatalf("expected 0 unread updates after drain, got %d", len(drainedAgain))
	}

	// End-to-end WebSocket proactive bridge test on BOTH gemini-live-1 (injected_to_model=true)
	// and gemini-live-duplex-1 (injected_to_model=false + piggybacked on next tool result).
	for _, tc := range []struct {
		model          string
		expectInjected bool
	}{
		{model: "gemini-live-1", expectInjected: true},
		{model: "gemini-live-duplex-1", expectInjected: false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			var (
				upMu          sync.Mutex
				injectedTexts []string
				toolResults   []map[string]any
			)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					return
				}
				defer c.CloseNow()
				_, _, _ = c.Read(r.Context()) // interaction.create
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"interaction.created","interaction_id":"int_pro_1"}`))
				for {
					_, raw, err := c.Read(r.Context())
					if err != nil {
						return
					}
					var msg map[string]any
					_ = json.Unmarshal(raw, &msg)
					if msg["event_type"] == "input" {
						if content, ok := msg["content"].([]any); ok && len(content) > 0 {
							if first, ok := content[0].(map[string]any); ok {
								if txt, _ := first["text"].(string); txt != "" {
									upMu.Lock()
									injectedTexts = append(injectedTexts, txt)
									upMu.Unlock()
								}
							}
						}
					}
					if msg["event_type"] == "function_result" {
						upMu.Lock()
						toolResults = append(toolResults, msg)
						upMu.Unlock()
					}
				}
			}))
			defer upstream.Close()

			st := openLiveTestStore(t)
			concSvc := concierge.NewService(concierge.Options{Store: st})
			_ = concSvc.UpdateSettings(context.Background(), concierge.SettingsPatch{
				LiveDuplexAPIKey:  ptrStr("AIza-test-key"),
				LiveDuplexBaseURL: ptrStr(upstream.URL + "/v1beta"),
				LiveDuplexModel:   ptrStr(tc.model),
			})
			hub := newStubEventHub()
			h := NewHandler(Options{
				Store:     st,
				Concierge: concSvc,
				EventHub:  hub,
			})

			apiSrv := httptest.NewServer(http.HandlerFunc(h.ServeWS))
			defer apiSrv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			wsURL := "ws" + strings.TrimPrefix(apiSrv.URL, "http")
			clientWS, _, err := websocket.Dial(ctx, wsURL, nil)
			if err != nil {
				t.Fatalf("Dial live WS: %v", err)
			}
			defer clientWS.CloseNow()

			// Read initial "ready" frame.
			_, rawReady, err := clientWS.Read(ctx)
			if err != nil {
				t.Fatalf("read ready: %v", err)
			}
			var readyMsg map[string]any
			_ = json.Unmarshal(rawReady, &readyMsg)
			if readyMsg["type"] != "ready" {
				t.Fatalf("expected ready message, got %#v", readyMsg)
			}

			// Emit a background completion briefing via EventHub.
			liveState := concierge.LiveState{
				Briefings: []concierge.BriefingNotice{
					{
						ID:         "brief_cb_1",
						Kind:       "completion",
						Title:      "代码检查",
						Summary:    "所有检查已通过",
						SpokenText: "代码检查已完成，所有检查已通过。",
						CreatedAt:  time.Now().UTC().Format(time.RFC3339),
					},
				},
			}
			rawState, _ := json.Marshal(liveState)
			var stateMap map[string]any
			_ = json.Unmarshal(rawState, &stateMap)
			hub.Emit("concierge.state", stateMap)

			// Client must receive proactive_update!
			_, rawUpd, err := clientWS.Read(ctx)
			if err != nil {
				t.Fatalf("read proactive_update: %v", err)
			}
			var updMsg map[string]any
			_ = json.Unmarshal(rawUpd, &updMsg)
			if updMsg["type"] != "proactive_update" || updMsg["kind"] != "job_completed" {
				t.Fatalf("unexpected proactive_update payload: %#v", updMsg)
			}
			if updMsg["injected_to_model"] != tc.expectInjected {
				t.Fatalf("injected_to_model = %v, want %v", updMsg["injected_to_model"], tc.expectInjected)
			}

			if tc.expectInjected {
				// Poll briefly for upstream mock to record text injection.
				deadline := time.Now().Add(time.Second)
				for time.Now().Before(deadline) {
					upMu.Lock()
					n := len(injectedTexts)
					upMu.Unlock()
					if n > 0 {
						break
					}
					time.Sleep(15 * time.Millisecond)
				}
				upMu.Lock()
				if len(injectedTexts) == 0 || !strings.Contains(injectedTexts[0], "代码检查") {
					t.Fatalf("expected upstream text injection for gemini-live-1, got %#v", injectedTexts)
				}
				upMu.Unlock()
			}
		})
	}
}

func ptrStr(s string) *string { return &s }
