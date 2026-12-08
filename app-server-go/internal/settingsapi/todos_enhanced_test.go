package settingsapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

type stubTodoEventPub struct {
	events []struct {
		Type string
		Data map[string]any
	}
}

func (s *stubTodoEventPub) Publish(_ context.Context, eventType string, data map[string]any) error {
	s.events = append(s.events, struct {
		Type string
		Data map[string]any
	}{Type: eventType, Data: data})
	return nil
}

func TestTodosEnhancedFieldsRecurrenceAndReminders(t *testing.T) {
	h := newHandler(t, nil)
	ctx := context.Background()

	// 1. Create recurring todo with linked_session_key, source_path, reminder_at
	body := `{
		"text":"每周五核对集群告警报表",
		"priority":"high",
		"due_date":"2026-12-11",
		"project_key":"k8s",
		"linked_session_key":"antigravity::sess-review-1",
		"source_path":"/workspace/k8s/weekly-report.md",
		"reminder_at":"2026-12-11T09:00:00+08:00",
		"reminder_channel":"wechat",
		"recurrence":"weekly:fri"
	}`
	createRes := call(h, http.MethodPost, "/api/v1/todos", body)
	if createRes.Code != http.StatusOK {
		t.Fatalf("create enhanced todo failed: %d %s", createRes.Code, createRes.Body.String())
	}
	var created OfficeTodoItem
	if err := json.Unmarshal(createRes.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.LinkedSessionKey != "antigravity::sess-review-1" ||
		created.SourcePath != "/workspace/k8s/weekly-report.md" ||
		created.Recurrence != "weekly:fri" ||
		created.ReminderAt != "2026-12-11T09:00:00+08:00" {
		t.Fatalf("unexpected enhanced todo: %+v", created)
	}

	// 2. Process due reminders: before due -> 0 fired; at/after due -> 1 fired with IM push + dedup
	pub := &stubTodoEventPub{}
	var imSent []string
	opts := TodoReminderOptions{
		Store:    h.(*handler).Store,
		EventPub: pub,
		SendIM: func(_ context.Context, channel, target, text string) error {
			imSent = append(imSent, channel+"|"+target+"|"+text)
			return nil
		},
		Now: func() time.Time { return time.Date(2026, 12, 11, 0, 59, 0, 0, time.UTC) }, // 08:59 +08:00
	}
	if n := ProcessDueTodoReminders(ctx, opts); n != 0 {
		t.Fatalf("expected 0 fired before reminder_at, got %d", n)
	}

	opts.Now = func() time.Time { return time.Date(2026, 12, 11, 1, 1, 0, 0, time.UTC) } // 09:01 +08:00
	if n := ProcessDueTodoReminders(ctx, opts); n != 1 {
		t.Fatalf("expected 1 fired at reminder_at, got %d", n)
	}
	if len(imSent) != 1 || !strings.HasPrefix(imSent[0], "wechat||") || !strings.Contains(imSent[0], "每周五核对集群告警报表") {
		t.Fatalf("unexpected IM push: %#v", imSent)
	}
	if len(pub.events) != 2 || pub.events[0].Type != "notification.created" || pub.events[1].Type != "todos.changed" {
		t.Fatalf("unexpected published events: %+v", pub.events)
	}

	// Running again MUST NOT duplicate
	if n := ProcessDueTodoReminders(ctx, opts); n != 0 {
		t.Fatalf("expected 0 on second run (dedup), got %d", n)
	}
	if len(imSent) != 1 {
		t.Fatalf("expected exactly 1 IM send after dedup, got %d", len(imSent))
	}

	// 3. Marking recurring todo done automatically spawns next Friday (2026-12-18) with shifted reminder_at & empty reminder_sent_at
	patchRes := call(h, http.MethodPatch, "/api/v1/todos/"+created.ID, `{"status":"done"}`)
	if patchRes.Code != http.StatusOK {
		t.Fatalf("patch done failed: %d %s", patchRes.Code, patchRes.Body.String())
	}
	var patchResp struct {
		OfficeTodoItem
		NextItem *OfficeTodoItem `json:"next_item"`
	}
	if err := json.Unmarshal(patchRes.Body.Bytes(), &patchResp); err != nil {
		t.Fatal(err)
	}
	if patchResp.Status != "done" || patchResp.NextItem == nil {
		t.Fatalf("expected spawned next_item on done, got %+v", patchResp)
	}
	next := patchResp.NextItem
	if next.Status != "open" ||
		next.DueDate != "2026-12-18" ||
		next.ReminderAt != "2026-12-18T09:00:00+08:00" ||
		next.ReminderSentAt != "" ||
		next.LinkedSessionKey != created.LinkedSessionKey ||
		next.SourcePath != created.SourcePath ||
		next.Recurrence != "weekly:fri" {
		t.Fatalf("unexpected spawned next recurrence todo: %+v", next)
	}

	// 4. Weekdays recurrence skips Sat/Sun (Fri 2026-12-11 -> Mon 2026-12-14)
	if got := ComputeNextRecurrenceDate("2026-12-11", "weekdays", time.Now()); got != "2026-12-14" {
		t.Fatalf("weekdays Fri->Mon = %q, want 2026-12-14", got)
	}
	// Monthly clamping (2026-01-31 -> 2026-02-28)
	if got := ComputeNextRecurrenceDate("2026-01-31", "monthly", time.Now()); got != "2026-02-28" {
		t.Fatalf("monthly Jan31->Feb28 = %q, want 2026-02-28", got)
	}

	// 5. Invalid reminder_at or recurrence rejected with 422
	badRem := call(h, http.MethodPost, "/api/v1/todos", `{"text":"bad","reminder_at":"tomorrow"}`)
	if badRem.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid reminder_at, got %d", badRem.Code)
	}
	badRec := call(h, http.MethodPost, "/api/v1/todos", `{"text":"bad","recurrence":"yearly:mars"}`)
	if badRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid recurrence, got %d", badRec.Code)
	}
}

func TestOfficeRoutingSettingsCRUD(t *testing.T) {
	h := newHandler(t, nil)

	get1 := call(h, http.MethodGet, "/api/v1/office/routing", "")
	if get1.Code != http.StatusOK {
		t.Fatalf("get default office routing failed: %d %s", get1.Code, get1.Body.String())
	}
	var defCfg OfficeCommandCenterSettings
	if err := json.Unmarshal(get1.Body.Bytes(), &defCfg); err != nil {
		t.Fatal(err)
	}
	if defCfg.Enabled || !defCfg.Silent || !defCfg.OAOnly {
		t.Fatalf("unexpected defaults: %+v", defCfg)
	}

	bad := call(h, http.MethodPut, "/api/v1/office/routing", `{"enabled":true,"session_key":"invalid-no-sep"}`)
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid session_key, got %d", bad.Code)
	}

	put := call(h, http.MethodPut, "/api/v1/office/routing", `{"enabled":true,"session_key":"antigravity::hub-1","silent":true,"oa_only":true}`)
	if put.Code != http.StatusOK {
		t.Fatalf("put office routing failed: %d %s", put.Code, put.Body.String())
	}

	get2 := call(h, http.MethodGet, "/api/v1/office/routing", "")
	var saved OfficeCommandCenterSettings
	if err := json.Unmarshal(get2.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.Enabled || saved.SessionKey != "antigravity::hub-1" {
		t.Fatalf("unexpected saved office routing: %+v", saved)
	}
}
