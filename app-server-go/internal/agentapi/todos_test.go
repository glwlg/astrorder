package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"astrorder.dev/app-server/internal/settingsapi"
)

type recordedTodoEvent struct {
	Type string
	Data map[string]any
}

type recordingTodoPublisher struct {
	events []recordedTodoEvent
}

func (p *recordingTodoPublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	p.events = append(p.events, recordedTodoEvent{Type: eventType, Data: data})
	return nil
}

func TestAgentTodosSilentCRUDLifecycle(t *testing.T) {
	h, st, _ := setupDelegationTestEnv(t)
	defer st.Close()

	pub := &recordingTodoPublisher{}
	h.options.Publisher = pub
	h.options.Authorizer = &mockTestAuthorizer{}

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

	// 1. Create two todos via agent API (silent write: only todos.changed, zero notifications)
	w := invokeHTTP("todos.create", map[string]any{
		"text":        "周五前提交报销单",
		"priority":    "high",
		"due_date":    "2026-12-11",
		"owner":       "luwei",
		"project_key": "行政财务",
		"note":        "附上差旅发票",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("todos.create status=%d body=%s", w.Code, w.Body.String())
	}
	var createResp struct {
		OK   bool                       `json:"ok"`
		Item settingsapi.OfficeTodoItem `json:"item"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("decode createResp: %v", err)
	}
	if !createResp.OK || createResp.Item.ID == "" || createResp.Item.Status != "open" || createResp.Item.Priority != "high" || createResp.Item.DueDate != "2026-12-11" || createResp.Item.ProjectKey != "行政财务" {
		t.Fatalf("unexpected created todo: %+v", createResp)
	}

	w2 := invokeHTTP("todos.create", map[string]any{
		"title":    "整理下周需求评审文档",
		"priority": "low",
	})
	if w2.Code != http.StatusOK {
		t.Fatalf("second todos.create status=%d body=%s", w2.Code, w2.Body.String())
	}
	var createResp2 struct {
		Item settingsapi.OfficeTodoItem `json:"item"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &createResp2); err != nil {
		t.Fatalf("decode createResp2: %v", err)
	}

	// Verify shared settingsapi store immediately sees both items
	stored, openCount, err := settingsapi.ListTodos(context.Background(), st)
	if err != nil {
		t.Fatalf("settingsapi.ListTodos: %v", err)
	}
	if len(stored) != 2 || openCount != 2 {
		t.Fatalf("expected 2 open todos in shared store, got len=%d open=%d", len(stored), openCount)
	}

	// 2. List with filters
	wList := invokeHTTP("todos.list", map[string]any{
		"status":      "open",
		"priority":    "high",
		"project_key": "财务",
		"query":       "发票",
	})
	if wList.Code != http.StatusOK {
		t.Fatalf("todos.list status=%d body=%s", wList.Code, wList.Body.String())
	}
	var listResp struct {
		OK        bool                         `json:"ok"`
		Items     []settingsapi.OfficeTodoItem `json:"items"`
		Total     int                          `json:"total"`
		OpenCount int                          `json:"open_count"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode listResp: %v", err)
	}
	if !listResp.OK || listResp.Total != 1 || listResp.OpenCount != 2 || listResp.Items[0].ID != createResp.Item.ID {
		t.Fatalf("unexpected filtered listResp: %+v", listResp)
	}

	// 3. Update -> mark done & clear due_date
	wUpd := invokeHTTP("todos.update", map[string]any{
		"id":       createResp.Item.ID,
		"status":   "done",
		"due_date": "",
		"note":     "已提交财务审批",
	})
	if wUpd.Code != http.StatusOK {
		t.Fatalf("todos.update status=%d body=%s", wUpd.Code, wUpd.Body.String())
	}
	var updResp struct {
		OK   bool                       `json:"ok"`
		Item settingsapi.OfficeTodoItem `json:"item"`
	}
	if err := json.Unmarshal(wUpd.Body.Bytes(), &updResp); err != nil {
		t.Fatalf("decode updResp: %v", err)
	}
	if !updResp.OK || updResp.Item.Status != "done" || updResp.Item.DueDate != "" || updResp.Item.Note != "已提交财务审批" {
		t.Fatalf("unexpected updated item: %+v", updResp)
	}

	// 4. Delete second todo
	wDel := invokeHTTP("todos.delete", map[string]any{
		"id": createResp2.Item.ID,
	})
	if wDel.Code != http.StatusOK {
		t.Fatalf("todos.delete status=%d body=%s", wDel.Code, wDel.Body.String())
	}

	// Verify remaining list
	wFinal := invokeHTTP("todos.list", map[string]any{})
	if wFinal.Code != http.StatusOK {
		t.Fatalf("final todos.list status=%d body=%s", wFinal.Code, wFinal.Body.String())
	}
	if err := json.Unmarshal(wFinal.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode final listResp: %v", err)
	}
	if listResp.Total != 1 || listResp.OpenCount != 0 || listResp.Items[0].ID != createResp.Item.ID {
		t.Fatalf("unexpected final listResp: %+v", listResp)
	}

	// 5. Verify silent EventHub contract: ONLY todos.changed events, NEVER notification.created
	if len(pub.events) != 4 {
		t.Fatalf("expected 4 todos.changed events (2 create, 1 update, 1 delete), got %d: %+v", len(pub.events), pub.events)
	}
	wantActions := []string{"created", "created", "updated", "deleted"}
	for i, ev := range pub.events {
		if ev.Type != "todos.changed" {
			t.Fatalf("event[%d] type=%q, want strictly silent todos.changed", i, ev.Type)
		}
		if ev.Data["action"] != wantActions[i] || ev.Data["source"] != "agent" {
			t.Fatalf("event[%d] data=%+v, want action=%q source=agent", i, ev.Data, wantActions[i])
		}
	}
}

func TestAgentTodosValidationErrors(t *testing.T) {
	h, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	h.options.Authorizer = &mockTestAuthorizer{}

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

	cases := []struct {
		name       string
		capability string
		input      map[string]any
		wantCode   int
	}{
		{"create empty text", "todos.create", map[string]any{"text": "   "}, http.StatusBadRequest},
		{"create invalid priority", "todos.create", map[string]any{"text": "x", "priority": "urgent"}, http.StatusBadRequest},
		{"list invalid status", "todos.list", map[string]any{"status": "archived"}, http.StatusBadRequest},
		{"list invalid limit", "todos.list", map[string]any{"limit": 0}, http.StatusBadRequest},
		{"update missing id", "todos.update", map[string]any{"status": "done"}, http.StatusBadRequest},
		{"update no fields", "todos.update", map[string]any{"id": "todo_missing"}, http.StatusBadRequest},
		{"update invalid status", "todos.update", map[string]any{"id": "todo_missing", "status": "nope"}, http.StatusBadRequest},
		{"update not found", "todos.update", map[string]any{"id": "todo_missing", "status": "done"}, http.StatusNotFound},
		{"delete missing id", "todos.delete", map[string]any{}, http.StatusBadRequest},
		{"delete not found", "todos.delete", map[string]any{"id": "todo_missing"}, http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := invokeHTTP(tc.capability, tc.input)
			if w.Code != tc.wantCode {
				t.Fatalf("%s: got status %d (%s), want %d", tc.name, w.Code, w.Body.String(), tc.wantCode)
			}
		})
	}
}
