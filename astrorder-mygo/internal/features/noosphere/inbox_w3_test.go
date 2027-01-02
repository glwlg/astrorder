package noosphere_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/noosphere"
	"astrorder.dev/mygo/internal/state"
)

func TestInboxP1_6MeetingDeepLinkErrorBannerAndBadgeCount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.OfficeTodoItem{
					{ID: "td-1", Text: "核对会议深链", Status: "open", Priority: "high"},
				},
				"open_count": 1,
			})
		case "/api/v1/meetings/action-items":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.MeetingActionItem{
					{
						ID:           "act-1",
						MeetingID:    "mtg-42",
						MeetingTitle: "架构评审会",
						Text:         "落地 P1-6 会议跳转",
						Status:       "open",
						Priority:     "high",
					},
				},
				"open_count": 1,
			})
		case "/api/v1/schedules":
			// Simulate partial backend error on schedules to verify error banner surfaces non-todo failures.
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]any{"detail": "schedule store unavailable"})
		case "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{
				PendingDecisions: []api.ConciergePendingDecision{
					{ID: "dec-1", Title: "允许归档", Summary: "确认归档"},
				},
			})
		case "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(api.NoospherePreFlightListResponse{
				Items: []api.NoospherePreFlightPack{
					{ID: "pf-1", Title: "发送周报预检", Status: "pending"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.SetEnabledPlugins(map[string]bool{
		"workspace-meetings":         true,
		"workspace-noosphere":        true,
		"workspace-noosphere-avatar": true,
	})
	st.Update(func(s *state.State) {
		// Pending approval is added separately by nav_rail/mobile; PendingInboxCount must not double-count it.
		s.Approvals["ap-1"] = api.Approval{ID: "ap-1", State: "pending", Title: "审批测试"}
	})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	inbox := noosphere.NewInboxPage(st, client, nil)

	var openedMeetingID string
	inbox.SetOnOpenMeeting(func(meetingID string) {
		openedMeetingID = meetingID
	})

	tt := makeInboxTester(t, st, inbox, 1280, 900)
	waitForCondition(t, st, tt, "inbox loaded with partial error banner", func() bool {
		return tt.HasText("核对会议深链") &&
			tt.HasText("落地 P1-6 会议跳转") &&
			tt.HasText("部分收件箱数据加载失败") &&
			tt.HasText("定时提醒:")
	})

	// PendingInboxCount should count 1 todo + 1 meeting action + 1 concierge decision + 1 preflight = 4
	// (NOT double-counting st.Approvals, which nav_rail/mobile add separately).
	var pendingCnt int
	st.Read(func(s *state.State) {
		pendingCnt = s.PendingInboxCount
	})
	if pendingCnt != 4 {
		t.Fatalf("expected PendingInboxCount == 4, got %d", pendingCnt)
	}

	// Clicking meeting source link must preserve meetingID in RouteMeetings ActiveSubTab AND invoke callback.
	if err := tt.Click("打开会议 架构评审会"); err != nil {
		t.Fatalf("click meeting link: %v", err)
	}
	var route state.Route
	var subTab string
	st.Read(func(s *state.State) {
		route = s.ActiveRoute
		subTab = s.ActiveSubTab
	})
	if route != state.RouteMeetings || subTab != "mtg-42" {
		t.Fatalf("expected Navigate(RouteMeetings, \"mtg-42\"), got (%q, %q)", route, subTab)
	}
	if openedMeetingID != "mtg-42" {
		t.Fatalf("expected onOpenMeeting(\"mtg-42\"), got %q", openedMeetingID)
	}
}
