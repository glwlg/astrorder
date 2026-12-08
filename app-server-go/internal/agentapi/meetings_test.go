package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
)

func TestAgentMeetingsAndUnifiedTodosLifecycle(t *testing.T) {
	ctx := context.Background()
	h, st, _ := setupDelegationTestEnv(t)
	defer st.Close()

	pub := &recordingTodoPublisher{}
	h.options.Publisher = pub
	h.options.Authorizer = &mockTestAuthorizer{}

	// Seed command center and spy submitter for calibration feedback push
	if err := st.SetPreference(ctx, "office:command_center", map[string]any{
		"session_key": "codex::hub-1",
	}, true); err != nil {
		t.Fatalf("seed command center: %v", err)
	}
	var hubPushes []map[string]any
	h.options.CommandSubmit = func(_ context.Context, payload map[string]any) (map[string]any, error) {
		hubPushes = append(hubPushes, payload)
		return map[string]any{"ok": true}, nil
	}

	// Seed 1 personal todo + 1 meeting record with 3 action items
	personalTodo, err := settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:       "核对可信空间安全红线",
		Priority:   "high",
		DueDate:    "2026-12-08",
		ProjectKey: "可信空间",
	})
	if err != nil {
		t.Fatalf("seed personal todo: %v", err)
	}

	seededMeetings := []meetings.MeetingRecord{
		{
			ID:              "mtg_ops_weekly",
			Title:           "运维周例会（后半场）",
			MeetingDate:     "2026-12-07",
			ProjectKey:      "OpsCore",
			Participants:    []string{"郭路伟", "张工", "李工"},
			Summary:         "同步本周集群变更、告警降噪及值班排期。",
			Decisions:       []string{"本周四晚执行 K8s 节点升级"},
			Risks:           []string{"老业务端口未完成迁移"},
			MinutesMarkdown: "# 运维周例会\n\n确认周四升级窗口。",
			Transcript:      "[00:01] 张工：我负责把老业务端口清单整理好。\n[00:15] 郭路伟：我来复核升级回滚方案。",
			ActionItems: []meetings.MeetingActionItem{
				{
					ID:         "act_m_1",
					Text:       "复核 K8s 节点升级回滚方案",
					Owner:      "郭路伟",
					DueDate:    "2026-12-09",
					Priority:   "high",
					Status:     "open",
					Recurrence: "weekly:thu",
				},
				{
					ID:       "act_m_2",
					Text:     "整理老业务端口清单（张工负责）",
					Owner:    "张工",
					DueDate:  "2026-12-08",
					Priority: "medium",
					Status:   "open",
				},
				{
					ID:       "act_m_3",
					Text:     "安排机房巡检值班表（李工负责）",
					Owner:    "李工",
					DueDate:  "2026-12-10",
					Priority: "low",
					Status:   "open",
				},
			},
			CreatedAt: "2026-12-07T07:30:00Z",
			UpdatedAt: "2026-12-07T07:50:00Z",
		},
	}
	if err := st.SetPreference(ctx, meetings.PrefMeetingsRecords, seededMeetings, true); err != nil {
		t.Fatalf("seed meetings: %v", err)
	}

	invokeHTTP := func(capability string, input map[string]any) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"capability": capability,
			"input":      input,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/invoke", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	// 1. meetings.list returns summary with counts and status
	wList := invokeHTTP("meetings.list", map[string]any{"query": "运维周例会"})
	if wList.Code != http.StatusOK {
		t.Fatalf("meetings.list status=%d body=%s", wList.Code, wList.Body.String())
	}
	var mListResp struct {
		OK    bool                  `json:"ok"`
		Total int                   `json:"total"`
		Items []AgentMeetingSummary `json:"items"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &mListResp); err != nil {
		t.Fatalf("decode meetings.list: %v", err)
	}
	if !mListResp.OK || mListResp.Total != 1 || mListResp.Items[0].ID != "mtg_ops_weekly" ||
		mListResp.Items[0].ActionItemsCount != 3 || mListResp.Items[0].OpenActionItemsCount != 3 ||
		mListResp.Items[0].Status != "open_actions" {
		t.Fatalf("unexpected meetings.list resp: %+v", mListResp)
	}

	// 2. meetings.get returns full structured minutes and respects include_transcript=false
	wGet := invokeHTTP("meetings.get", map[string]any{"id": "mtg_ops_weekly", "include_transcript": false})
	if wGet.Code != http.StatusOK {
		t.Fatalf("meetings.get status=%d body=%s", wGet.Code, wGet.Body.String())
	}
	var mGetResp struct {
		OK      bool                   `json:"ok"`
		Meeting meetings.MeetingRecord `json:"meeting"`
	}
	if err := json.Unmarshal(wGet.Body.Bytes(), &mGetResp); err != nil {
		t.Fatalf("decode meetings.get: %v", err)
	}
	if !mGetResp.OK || mGetResp.Meeting.Title != "运维周例会（后半场）" || len(mGetResp.Meeting.ActionItems) != 3 || mGetResp.Meeting.Transcript != "" {
		t.Fatalf("unexpected meetings.get(no transcript) resp: %+v", mGetResp)
	}

	wGetFull := invokeHTTP("meetings.get", map[string]any{"id": "mtg_ops_weekly"})
	if err := json.Unmarshal(wGetFull.Body.Bytes(), &mGetResp); err != nil {
		t.Fatalf("decode full meetings.get: %v", err)
	}
	if mGetResp.Meeting.Transcript == "" {
		t.Fatalf("expected transcript present by default")
	}

	// 3. todos.list without include_meetings remains strictly backward compatible (personal only)
	wPersonalOnly := invokeHTTP("todos.list", map[string]any{})
	var unifiedResp struct {
		OK                bool              `json:"ok"`
		Total             int               `json:"total"`
		OpenCount         int               `json:"open_count"`
		PersonalOpenCount int               `json:"personal_open_count"`
		MeetingOpenCount  int               `json:"meeting_open_count"`
		Items             []UnifiedTodoItem `json:"items"`
	}
	if err := json.Unmarshal(wPersonalOnly.Body.Bytes(), &unifiedResp); err != nil {
		t.Fatalf("decode personal todos.list: %v", err)
	}
	if unifiedResp.Total != 1 || unifiedResp.Items[0].ID != personalTodo.ID || unifiedResp.Items[0].Source != "personal" {
		t.Fatalf("expected backward-compatible personal-only list, got %+v", unifiedResp)
	}

	// 4. todos.list with include_meetings=true returns merged personal + meeting action items
	wMerged := invokeHTTP("todos.list", map[string]any{"include_meetings": true})
	if wMerged.Code != http.StatusOK {
		t.Fatalf("todos.list include_meetings status=%d body=%s", wMerged.Code, wMerged.Body.String())
	}
	if err := json.Unmarshal(wMerged.Body.Bytes(), &unifiedResp); err != nil {
		t.Fatalf("decode merged todos.list: %v", err)
	}
	if unifiedResp.Total != 4 || unifiedResp.OpenCount != 4 || unifiedResp.PersonalOpenCount != 1 || unifiedResp.MeetingOpenCount != 3 {
		t.Fatalf("unexpected merged todos.list counts: %+v", unifiedResp)
	}
	foundMeeting := false
	for _, it := range unifiedResp.Items {
		if it.ID == "act_m_1" && it.Source == "meeting" && it.MeetingID == "mtg_ops_weekly" && it.ProjectKey == "OpsCore" {
			foundMeeting = true
		}
	}
	if !foundMeeting {
		t.Fatalf("expected meeting action item act_m_1 with source=meeting and meeting_id, got %+v", unifiedResp.Items)
	}

	// 5. Seamless todos.update on recurring meeting action item -> marks done & spawns next_item
	wDoneMtg := invokeHTTP("todos.update", map[string]any{
		"id":     "act_m_1",
		"status": "done",
		"note":   "已确认周四升级回滚脚本",
	})
	if wDoneMtg.Code != http.StatusOK {
		t.Fatalf("todos.update on meeting action item status=%d body=%s", wDoneMtg.Code, wDoneMtg.Body.String())
	}
	var updMtgResp struct {
		OK       bool                   `json:"ok"`
		Source   string                 `json:"source"`
		Item     AgentMeetingActionItem `json:"item"`
		NextItem *AgentMeetingActionItem `json:"next_item"`
	}
	if err := json.Unmarshal(wDoneMtg.Body.Bytes(), &updMtgResp); err != nil {
		t.Fatalf("decode updMtgResp: %v", err)
	}
	if !updMtgResp.OK || updMtgResp.Source != "meeting" || updMtgResp.Item.Status != "done" || updMtgResp.NextItem == nil || updMtgResp.NextItem.Status != "open" {
		t.Fatalf("unexpected recurring meeting action item update: %+v", updMtgResp)
	}

	// 6. Seamless todos.feedback on meeting action item act_m_2 -> out_of_scope marks done & pushes to command center
	wFB := invokeHTTP("todos.feedback", map[string]any{
		"id":       "act_m_2",
		"decision": "out_of_scope",
		"reason":   "由张工跟进，非郭路伟职责",
	})
	if wFB.Code != http.StatusOK {
		t.Fatalf("todos.feedback on meeting action item status=%d body=%s", wFB.Code, wFB.Body.String())
	}
	if len(hubPushes) != 1 {
		t.Fatalf("expected 1 silent hub push from meeting action calibration, got %d", len(hubPushes))
	}

	// 7. Seamless todos.delete on meeting action item act_m_3 removes it cleanly
	wDel := invokeHTTP("todos.delete", map[string]any{"id": "act_m_3"})
	if wDel.Code != http.StatusOK {
		t.Fatalf("todos.delete on meeting action item status=%d body=%s", wDel.Code, wDel.Body.String())
	}

	// 8. Dedicated meetings.action_items.list + delete verification
	wActList := invokeHTTP("meetings.action_items.list", map[string]any{
		"meeting_id": "mtg_ops_weekly",
		"status":     "open",
	})
	if wActList.Code != http.StatusOK {
		t.Fatalf("meetings.action_items.list status=%d body=%s", wActList.Code, wActList.Body.String())
	}
	var actListResp struct {
		OK        bool                     `json:"ok"`
		Total     int                      `json:"total"`
		OpenCount int                      `json:"open_count"`
		Items     []AgentMeetingActionItem `json:"items"`
	}
	if err := json.Unmarshal(wActList.Body.Bytes(), &actListResp); err != nil {
		t.Fatalf("decode actListResp: %v", err)
	}
	// Only the newly spawned recurring next_item from act_m_1 should still be open!
	if actListResp.Total != 1 || actListResp.OpenCount != 1 || actListResp.Items[0].ID != updMtgResp.NextItem.ID {
		t.Fatalf("expected only spawned recurring action item open, got %+v", actListResp)
	}

	// Delete act_m_2 via dedicated meetings.action_items.delete
	wActDel := invokeHTTP("meetings.action_items.delete", map[string]any{
		"meeting_id": "mtg_ops_weekly",
		"id":         "act_m_2",
	})
	if wActDel.Code != http.StatusOK {
		t.Fatalf("meetings.action_items.delete status=%d body=%s", wActDel.Code, wActDel.Body.String())
	}

	// Verify silent todos.changed events were published for all 4 mutations
	if len(pub.events) != 4 {
		t.Fatalf("expected 4 silent todos.changed events, got %d: %+v", len(pub.events), pub.events)
	}
	for i, ev := range pub.events {
		if ev.Type != "todos.changed" {
			t.Fatalf("event[%d] type=%q, want todos.changed", i, ev.Type)
		}
	}
}
