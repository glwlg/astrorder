package meetings

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

type allowAllAuth struct{}

func (allowAllAuth) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestMeetingsSummarizeOfflineAndLLM(t *testing.T) {
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})

	// 1. Offline heuristic fallback when LLM not configured
	reqBody := `{
		"title": "Q4 发布评审会",
		"meeting_date": "2026-11-25",
		"participants": ["张三", "李四"],
		"transcript": "确认周五 18:00 发布 v2.3 版本。\n风险：压测环境尚未完全就绪。\nTODO: 负责人:张三 2026-11-27 完成回归测试并同步报告。"
	}`
	req := httptest.NewRequest(http.MethodPost, BasePath+"/summarize", strings.NewReader(reqBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp SummarizeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode summarize resp: %v", err)
	}
	if resp.Mode != "prompt_only" || len(resp.ActionItems) != 1 || resp.ActionItems[0].Owner != "张三" || resp.ActionItems[0].DueDate != "2026-11-27" {
		t.Fatalf("unexpected offline summarize result: %+v", resp)
	}
	if len(resp.Decisions) != 1 || len(resp.Risks) != 1 {
		t.Fatalf("expected 1 decision and 1 risk, got decisions=%v risks=%v", resp.Decisions, resp.Risks)
	}

	// 2. LLM structured JSON extraction via mock endpoint
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "mock-gpt",
			"choices": [{
				"message": {
					"content": "{\"title\":\"Q4 发布评审会\",\"summary\":\"确认按期发布。\",\"decisions\":[\"本周五发布\"],\"risks\":[\"压测资源紧张\"],\"action_items\":[{\"text\":\"完成全量压测\",\"owner\":\"李四\",\"due_date\":\"2026-11-26\",\"priority\":\"high\"}],\"minutes_markdown\":\"# Q4 发布评审会\\n\\n## 结论\\n确认按期发布。\"}"
				}
			}]
		}`))
	}))
	defer mockLLM.Close()

	if err := st.SetPreference(context.Background(), "services:llm", map[string]any{
		"base_url": mockLLM.URL,
		"api_key":  "sk-test",
		"model":    "mock-gpt",
	}, true); err != nil {
		t.Fatalf("set llm pref: %v", err)
	}

	req2 := httptest.NewRequest(http.MethodPost, BasePath+"/summarize", strings.NewReader(reqBody))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 from LLM summarize, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var resp2 SummarizeResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("decode llm resp: %v", err)
	}
	if resp2.Mode != "llm" || len(resp2.ActionItems) != 1 || resp2.ActionItems[0].Owner != "李四" || resp2.ActionItems[0].Priority != "high" {
		t.Fatalf("unexpected LLM summarize result: %+v", resp2)
	}
}

func TestMeetingsCRUDAndActionItemPatch(t *testing.T) {
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})

	savePayload := MeetingRecord{
		Title:           "产品周会",
		MeetingDate:     "2026-11-25",
		Participants:    []string{"Alice", "Bob"},
		MinutesMarkdown: "# 产品周会\n\n确认办公套件三期范围。",
		Summary:         "确认办公套件三期范围。",
		ActionItems: []MeetingActionItem{
			{Text: "输出 PPT 预览设计稿", Owner: "Alice", DueDate: "2026-11-26", Priority: "high", Status: "open"},
			{Text: "同步对外报价单", Owner: "Bob", DueDate: "2026-11-28", Priority: "medium", Status: "open"},
		},
	}
	raw, _ := json.Marshal(savePayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, BasePath, bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("save meeting failed: %d %s", rec.Code, rec.Body.String())
	}
	var saved MeetingRecord
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.ID == "" || len(saved.ActionItems) != 2 || saved.ActionItems[0].ID == "" {
		t.Fatalf("unexpected saved record: %+v", saved)
	}

	// List open action items
	recList := httptest.NewRecorder()
	h.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, BasePath+"/action-items?status=open", nil))
	if recList.Code != http.StatusOK {
		t.Fatalf("list action items failed: %d", recList.Code)
	}
	var listResp struct {
		Items     []MeetingActionItem `json:"items"`
		OpenCount int                 `json:"open_count"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &listResp)
	if listResp.OpenCount != 2 || len(listResp.Items) != 2 {
		t.Fatalf("expected 2 open action items, got %+v", listResp)
	}

	// Patch first action item to done
	patchBody := `{"meeting_id":"` + saved.ID + `","item_id":"` + saved.ActionItems[0].ID + `","status":"done"}`
	recPatch := httptest.NewRecorder()
	h.ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, BasePath+"/action-items", strings.NewReader(patchBody)))
	if recPatch.Code != http.StatusOK {
		t.Fatalf("patch action item failed: %d %s", recPatch.Code, recPatch.Body.String())
	}

	// Verify open count is now 1
	recList2 := httptest.NewRecorder()
	h.ServeHTTP(recList2, httptest.NewRequest(http.MethodGet, BasePath+"/action-items?status=open", nil))
	var listResp2 struct {
		Items     []MeetingActionItem `json:"items"`
		OpenCount int                 `json:"open_count"`
	}
	_ = json.Unmarshal(recList2.Body.Bytes(), &listResp2)
	if listResp2.OpenCount != 1 || len(listResp2.Items) != 1 {
		t.Fatalf("expected 1 open action item after patch, got %+v", listResp2)
	}

	// Delete meeting
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, BasePath+"?id="+saved.ID, nil))
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete meeting failed: %d", recDel.Code)
	}
}

func TestMeetingsCustomModelSettingsAndIncrementalSummarize(t *testing.T) {
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})

	mockCustom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Ping test vs summarize
		if maxTok, ok := body["max_tokens"].(float64); ok && maxTok <= 16 {
			_, _ = w.Write([]byte(`{"model":"qwen-fast","choices":[{"message":{"content":"OK"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"model": "qwen-fast",
			"choices": [{
				"message": {
					"content": "{\"title\":\"实时评审会\",\"summary\":\"确认采用 R2T2 实时转写与独立模型总结。\",\"topics\":[{\"timestamp\":\"00:12\",\"title\":\"转写引擎\",\"detail\":\"统一使用本地 R2T2。\"}],\"decisions\":[\"采用 R2T2\"],\"risks\":[],\"action_items\":[{\"text\":\"完成模型配置联调\",\"owner\":\"王五\",\"due_date\":\"2026-11-26\",\"priority\":\"high\"}],\"minutes_markdown\":\"# 实时评审会\\n\\n## 核心摘要\\n确认采用 R2T2。\"}"
				}
			}]
		}`))
	}))
	defer mockCustom.Close()

	// Save custom meeting model settings
	putBody := `{
		"model_source": "custom",
		"base_url": "` + mockCustom.URL + `",
		"api_key": "sk-meeting-secret-9999",
		"model": "qwen-fast",
		"auto_summarize": true,
		"auto_summarize_interval_sec": 20,
		"summary_style": "technical"
	}`
	recPut := httptest.NewRecorder()
	h.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, BasePath+"/settings", strings.NewReader(putBody)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("put settings failed: %d %s", recPut.Code, recPut.Body.String())
	}
	var pubSettings MeetingSettings
	_ = json.Unmarshal(recPut.Body.Bytes(), &pubSettings)
	if !pubSettings.APIKeySet || pubSettings.APIKey != "" || pubSettings.EffectiveModel != "qwen-fast" || pubSettings.AutoSummarizeIntervalSec != 20 {
		t.Fatalf("unexpected public settings: %+v", pubSettings)
	}

	// Update interval without resending api_key -> must preserve secret
	putBody2 := `{
		"model_source": "custom",
		"base_url": "` + mockCustom.URL + `",
		"model": "qwen-fast",
		"auto_summarize": true,
		"auto_summarize_interval_sec": 60,
		"summary_style": "concise"
	}`
	recPut2 := httptest.NewRecorder()
	h.ServeHTTP(recPut2, httptest.NewRequest(http.MethodPut, BasePath+"/settings", strings.NewReader(putBody2)))
	var pubSettings2 MeetingSettings
	_ = json.Unmarshal(recPut2.Body.Bytes(), &pubSettings2)
	if !pubSettings2.APIKeySet || pubSettings2.AutoSummarizeIntervalSec != 60 {
		t.Fatalf("expected api_key preserved on partial settings save: %+v", pubSettings2)
	}

	// Test connectivity
	recTest := httptest.NewRecorder()
	h.ServeHTTP(recTest, httptest.NewRequest(http.MethodPost, BasePath+"/settings/test", nil))
	var testResp SettingsTestResponse
	_ = json.Unmarshal(recTest.Body.Bytes(), &testResp)
	if !testResp.OK || testResp.Model != "qwen-fast" {
		t.Fatalf("expected connectivity test OK, got %+v", testResp)
	}

	// Incremental summarize uses the dedicated custom meeting model (even though global services:llm is empty!)
	incBody := `{
		"title": "实时评审会",
		"incremental": true,
		"previous_summary": "初始摘要",
		"new_transcript": "[00:12] 大家同意采用 R2T2 实时流式转写，王五负责完成模型配置联调。",
		"previous_action_items": [{"id":"act_keep","text":"完成模型配置联调","status":"done"}]
	}`
	recSum := httptest.NewRecorder()
	h.ServeHTTP(recSum, httptest.NewRequest(http.MethodPost, BasePath+"/summarize", strings.NewReader(incBody)))
	if recSum.Code != http.StatusOK {
		t.Fatalf("incremental summarize failed: %d %s", recSum.Code, recSum.Body.String())
	}
	var sumResp SummarizeResponse
	_ = json.Unmarshal(recSum.Body.Bytes(), &sumResp)
	if sumResp.Mode != "llm" || sumResp.Model != "qwen-fast" || len(sumResp.Topics) != 1 {
		t.Fatalf("unexpected incremental summarize resp: %+v", sumResp)
	}
	// Must preserve existing action item's ID & done status on incremental merge
	if len(sumResp.ActionItems) != 1 || sumResp.ActionItems[0].ID != "act_keep" || sumResp.ActionItems[0].Status != "done" {
		t.Fatalf("expected incremental merge to preserve existing action item status: %+v", sumResp.ActionItems)
	}
}

func TestMeetingsReuseAIProviderGemini(t *testing.T) {
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})

	mockGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "AIza-meeting-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"modelVersion": "gemini-2.5-flash",
			"candidates": [{
				"content": {
					"parts": [{
						"text": "{\"title\":\"Gemini 会议总结\",\"summary\":\"复用 AI 供应商成功。\",\"topics\":[],\"decisions\":[\"复用供应商\"],\"risks\":[],\"action_items\":[],\"minutes_markdown\":\"# Gemini 会议总结\\n\\n复用 AI 供应商成功。\"}"
					}]
				}
			}]
		}`))
	}))
	defer mockGemini.Close()

	key := "AIza-meeting-key"
	_, prov, err := aiprovider.UpsertProvider(context.Background(), st, aiprovider.ProviderPatch{
		Name:     "Google Gemini",
		Protocol: llmcompat.ProtocolGemini,
		BaseURL:  mockGemini.URL + "/v1beta",
		APIKey:   &key,
		Models:   []string{"gemini-2.5-flash"},
	})
	if err != nil {
		t.Fatalf("upsert gemini provider: %v", err)
	}

	putBody := `{
		"model_source": "provider",
		"provider_id": "` + prov.ID + `",
		"model": "gemini-2.5-flash",
		"auto_summarize": true,
		"auto_summarize_interval_sec": 30,
		"summary_style": "concise"
	}`
	recPut := httptest.NewRecorder()
	h.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, BasePath+"/settings", strings.NewReader(putBody)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("put provider settings failed: %d %s", recPut.Code, recPut.Body.String())
	}
	var pub MeetingSettings
	_ = json.Unmarshal(recPut.Body.Bytes(), &pub)
	if pub.ModelSource != "provider" || pub.ProviderName != "Google Gemini" || !pub.EffectiveConfigured || pub.EffectiveModel != "gemini-2.5-flash" {
		t.Fatalf("unexpected provider public settings: %+v", pub)
	}

	recTest := httptest.NewRecorder()
	h.ServeHTTP(recTest, httptest.NewRequest(http.MethodPost, BasePath+"/settings/test", strings.NewReader(putBody)))
	var testResp SettingsTestResponse
	_ = json.Unmarshal(recTest.Body.Bytes(), &testResp)
	if !testResp.OK || testResp.Model != "gemini-2.5-flash" {
		t.Fatalf("expected gemini provider connectivity test OK, got %+v", testResp)
	}

	recSum := httptest.NewRecorder()
	h.ServeHTTP(recSum, httptest.NewRequest(http.MethodPost, BasePath+"/summarize", strings.NewReader(`{"title":"测试会议","transcript":"讨论确认复用 AI 供应商。"}`)))
	if recSum.Code != http.StatusOK {
		t.Fatalf("gemini summarize failed: %d %s", recSum.Code, recSum.Body.String())
	}
	var sumResp SummarizeResponse
	_ = json.Unmarshal(recSum.Body.Bytes(), &sumResp)
	if sumResp.Mode != "llm" || sumResp.Title != "Gemini 会议总结" {
		t.Fatalf("unexpected gemini summarize resp: %+v", sumResp)
	}
}

func TestLegacyCustomMeetingProviderPersistsWhenSwitchedToProviderMode(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})

	// Seed legacy custom meeting model (no services:ai_providers persisted yet)
	if err := st.SetPreference(ctx, PrefMeetingsSettings, map[string]any{
		"model_source": "custom",
		"base_url":     "http://10.0.0.5:4000/v1",
		"api_key":      "sk-legacy-meeting-1234",
		"model":        "guolian-llm-max",
	}, true); err != nil {
		t.Fatalf("seed legacy meeting settings: %v", err)
	}

	// Switch meeting settings directly to provider mode pointing at prv_meeting_legacy
	putBody := `{
		"model_source": "provider",
		"provider_id": "prv_meeting_legacy",
		"model": "guolian-llm-max",
		"auto_summarize": true,
		"auto_summarize_interval_sec": 30,
		"summary_style": "concise"
	}`
	recPut := httptest.NewRecorder()
	h.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, BasePath+"/settings", strings.NewReader(putBody)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("put provider settings failed: %d %s", recPut.Code, recPut.Body.String())
	}
	var pub MeetingSettings
	_ = json.Unmarshal(recPut.Body.Bytes(), &pub)
	if !pub.EffectiveConfigured || pub.ProviderID != "prv_meeting_legacy" || pub.EffectiveModel != "guolian-llm-max" {
		t.Fatalf("expected migrated provider to stay configured after switch: %+v", pub)
	}

	// Reload AI providers: prv_meeting_legacy must still exist durably!
	cfg, err := aiprovider.LoadConfig(ctx, st)
	if err != nil {
		t.Fatalf("reload providers: %v", err)
	}
	found := false
	for _, p := range cfg.Providers {
		if p.ID == "prv_meeting_legacy" && p.BaseURL == "http://10.0.0.5:4000/v1" && p.APIKey == "sk-legacy-meeting-1234" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("legacy meeting provider disappeared after switching meeting model: %+v", cfg.Providers)
	}
}

func TestMeetingActionItemsTodoParity(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	// Configure office:command_center so silent calibration push is exercised
	if err := st.SetPreference(ctx, "office:command_center", map[string]any{
		"session_key": "antigravity::hub-1",
	}, true); err != nil {
		t.Fatalf("set command center pref: %v", err)
	}

	var pushedPayloads []map[string]any
	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowAllAuth{},
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			pushedPayloads = append(pushedPayloads, payload)
			return map[string]any{"ok": true}, nil
		},
	})

	// 1. Save meeting with two action items
	savePayload := MeetingRecord{
		Title:       "合同技术条款审核职责与流程对齐",
		MeetingDate: "2026-12-07",
		ProjectKey:  "可信空间",
		ActionItems: []MeetingActionItem{
			{Text: "与天涯沟通项目实施中的技术关注点", Owner: "郭路伟", DueDate: "2026-12-04", Priority: "high", Status: "open"},
			{Text: "查证内部/外部数据传输加密规定", Owner: "李四", DueDate: "2026-12-09", Priority: "medium", Status: "open"},
		},
	}
	raw, _ := json.Marshal(savePayload)
	recSave := httptest.NewRecorder()
	h.ServeHTTP(recSave, httptest.NewRequest(http.MethodPost, BasePath, bytes.NewReader(raw)))
	if recSave.Code != http.StatusOK {
		t.Fatalf("save meeting failed: %d %s", recSave.Code, recSave.Body.String())
	}
	var saved MeetingRecord
	if err := json.Unmarshal(recSave.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode saved meeting: %v", err)
	}
	act1 := saved.ActionItems[0]
	act2 := saved.ActionItems[1]

	// 2. Patch action item 1 with note, reminder_at, recurrence, linked_session_key, source_path
	patchBody := `{
		"meeting_id":"` + saved.ID + `",
		"item_id":"` + act1.ID + `",
		"note":"重点把关验收环节边界",
		"reminder_at":"2026-12-07T08:00:00Z",
		"recurrence":"weekly:fri",
		"linked_session_key":"antigravity::review-1",
		"source_path":"/workspace/docs/contract.md"
	}`
	recPatch := httptest.NewRecorder()
	h.ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, BasePath+"/action-items", strings.NewReader(patchBody)))
	if recPatch.Code != http.StatusOK {
		t.Fatalf("patch action item failed: %d %s", recPatch.Code, recPatch.Body.String())
	}
	var patched MeetingActionItem
	if err := json.Unmarshal(recPatch.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode patched item: %v", err)
	}
	if patched.Note != "重点把关验收环节边界" || patched.Recurrence != "weekly:fri" || patched.LinkedSessionKey != "antigravity::review-1" || patched.SourcePath != "/workspace/docs/contract.md" {
		t.Fatalf("unexpected patched action item: %+v", patched)
	}

	// 3. Due reminder claiming + deduplication
	claimer := h.(interface {
		ClaimDueActionItemReminders(ctx context.Context, now time.Time) []settingsapi.OfficeTodoItem
	})
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	due := claimer.ClaimDueActionItemReminders(ctx, now)
	if len(due) != 1 || due[0].ID != act1.ID || due[0].ProjectKey != "可信空间" || due[0].Note != "重点把关验收环节边界" {
		t.Fatalf("expected 1 due meeting reminder with inherited project_key & note, got %+v", due)
	}
	if dueAgain := claimer.ClaimDueActionItemReminders(ctx, now.Add(time.Minute)); len(dueAgain) != 0 {
		t.Fatalf("expected deduplicated second reminder claim to return 0, got %+v", dueAgain)
	}

	// 4. Completing recurring action item spawns next_item automatically
	doneBody := `{"meeting_id":"` + saved.ID + `","item_id":"` + act1.ID + `","status":"done"}`
	recDone := httptest.NewRecorder()
	h.ServeHTTP(recDone, httptest.NewRequest(http.MethodPatch, BasePath+"/action-items", strings.NewReader(doneBody)))
	if recDone.Code != http.StatusOK {
		t.Fatalf("complete recurring action item failed: %d %s", recDone.Code, recDone.Body.String())
	}
	var doneResp struct {
		MeetingActionItem
		NextItem *MeetingActionItem `json:"next_item"`
	}
	if err := json.Unmarshal(recDone.Body.Bytes(), &doneResp); err != nil {
		t.Fatalf("decode done resp: %v", err)
	}
	if doneResp.Status != "done" || doneResp.NextItem == nil {
		t.Fatalf("expected recurring completion to return next_item, got %+v", doneResp)
	}
	if doneResp.NextItem.Status != "open" || doneResp.NextItem.DueDate != "2026-12-11" || doneResp.NextItem.Note != "重点把关验收环节边界" {
		t.Fatalf("unexpected spawned recurring next_item: %+v", doneResp.NextItem)
	}

	// 5. One-click decision calibration feedback on act2: fix_in_execution -> low priority + shared feedback log + silent push
	fbBody := `{"meeting_id":"` + saved.ID + `","item_id":"` + act2.ID + `","decision":"fix_in_execution","reason":"落地联调时顺手核验"}`
	recFB := httptest.NewRecorder()
	h.ServeHTTP(recFB, httptest.NewRequest(http.MethodPost, BasePath+"/action-items/feedback", strings.NewReader(fbBody)))
	if recFB.Code != http.StatusOK {
		t.Fatalf("feedback action item failed: %d %s", recFB.Code, recFB.Body.String())
	}
	var fbResp struct {
		OK              bool                           `json:"ok"`
		Item            MeetingActionItem              `json:"item"`
		Feedback        settingsapi.TodoFeedbackRecord `json:"feedback"`
		NotifiedSession string                         `json:"notified_session"`
	}
	if err := json.Unmarshal(recFB.Body.Bytes(), &fbResp); err != nil {
		t.Fatalf("decode feedback resp: %v", err)
	}
	if !fbResp.OK || fbResp.Item.Priority != "low" || fbResp.Item.LastDecision != "fix_in_execution" || fbResp.NotifiedSession != "antigravity::hub-1" {
		t.Fatalf("unexpected feedback resp: %+v", fbResp)
	}
	if len(pushedPayloads) != 1 {
		t.Fatalf("expected 1 silent command center push, got %d", len(pushedPayloads))
	}

	// 6. Calibration feedback out_of_scope -> marks done
	fbBody2 := `{"meeting_id":"` + saved.ID + `","item_id":"` + act2.ID + `","decision":"out_of_scope","notify_hub":false}`
	recFB2 := httptest.NewRecorder()
	h.ServeHTTP(recFB2, httptest.NewRequest(http.MethodPost, BasePath+"/action-items/feedback", strings.NewReader(fbBody2)))
	if recFB2.Code != http.StatusOK {
		t.Fatalf("feedback out_of_scope failed: %d %s", recFB2.Code, recFB2.Body.String())
	}
	var fbResp2 struct {
		Item MeetingActionItem `json:"item"`
	}
	_ = json.Unmarshal(recFB2.Body.Bytes(), &fbResp2)
	if fbResp2.Item.Status != "done" {
		t.Fatalf("expected out_of_scope to mark item done, got %+v", fbResp2.Item)
	}

	// 7. Delete action item
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, BasePath+"/action-items?meeting_id="+saved.ID+"&item_id="+act2.ID, nil))
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete action item failed: %d %s", recDel.Code, recDel.Body.String())
	}

	recList := httptest.NewRecorder()
	h.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, BasePath+"/action-items?status=all", nil))
	var listResp struct {
		Items     []MeetingActionItem `json:"items"`
		OpenCount int                 `json:"open_count"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &listResp)
	// Remaining items: act1 (done) + spawned next_item (open); act2 deleted
	if len(listResp.Items) != 2 || listResp.OpenCount != 1 {
		t.Fatalf("expected 2 total items (1 open, 1 done) after delete, got %+v", listResp)
	}
}

type captureMeetingEventPub struct {
	events []struct {
		typ  string
		data map[string]any
	}
}

func (c *captureMeetingEventPub) Publish(_ context.Context, eventType string, data map[string]any) error {
	c.events = append(c.events, struct {
		typ  string
		data map[string]any
	}{typ: eventType, data: data})
	return nil
}

func TestSaveMeetingPublishesCompletedEventOnlyAfterFinalization(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "meetings_lifecycle.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	pub := &captureMeetingEventPub{}
	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowAllAuth{},
		EventPub:   pub,
	})

	postMeeting := func(rec MeetingRecord) MeetingRecord {
		t.Helper()
		b, _ := json.Marshal(rec)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, BasePath, strings.NewReader(string(b))))
		if rr.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/meetings status=%d body=%s", rr.Code, rr.Body.String())
		}
		var out MeetingRecord
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	inProgress := false
	finalized := true

	// 1. Recording just started -> initial auto-save with empty summary MUST NOT fire meeting.completed
	draft := postMeeting(MeetingRecord{
		Title:     "会议纪要 2026-12-10",
		Completed: &inProgress,
	})
	if len(pub.events) != 0 {
		t.Fatalf("expected 0 events on initial live recording save, got %+v", pub.events)
	}

	// 2. Mid-meeting incremental summary while still recording (completed=false) MUST NOT fire meeting.completed
	_ = postMeeting(MeetingRecord{
		ID:        draft.ID,
		Title:     "数据治理对接会",
		Summary:   "进行中的增量摘要",
		Completed: &inProgress,
	})
	if len(pub.events) != 0 {
		t.Fatalf("expected 0 events on mid-meeting incremental save, got %+v", pub.events)
	}

	// 3. Empty meeting with omitted Completed MUST NOT fire meeting.completed
	_ = postMeeting(MeetingRecord{
		Title: "空标题草稿",
	})
	if len(pub.events) != 0 {
		t.Fatalf("expected 0 events on empty draft without summary, got %+v", pub.events)
	}

	// 4. Meeting ends and final summary completes -> MUST publish exactly ONE rich meeting.completed event
	_ = postMeeting(MeetingRecord{
		ID:              draft.ID,
		Title:           "数据治理对接会",
		MeetingDate:     "2026-12-10",
		DurationSeconds: 1800,
		Participants:    []string{"马总", "张辉"},
		Summary:         "明确子企业派单与费用归属原则",
		MinutesMarkdown: "## 核心结论\n谁派单谁买单。",
		Decisions:       []string{"子企业工作单统一走治理审批"},
		ActionItems: []MeetingActionItem{
			{Text: "输出派单规范初稿", Owner: "张辉", DueDate: "2026-12-12"},
		},
		Completed: &finalized,
	})
	if len(pub.events) != 1 || pub.events[0].typ != "meeting.completed" {
		t.Fatalf("expected exactly 1 meeting.completed event on finalization, got %+v", pub.events)
	}
	evData := pub.events[0].data
	if evData["title"] != "数据治理对接会" || evData["decisions"] == "" || evData["action_items_summary"] == "" || evData["minutes_markdown"] == "" {
		t.Fatalf("expected rich completed meeting payload, got %+v", evData)
	}

	// 5. Follow-up edit on already-completed meeting MUST NOT re-fire duplicate meeting.completed
	_ = postMeeting(MeetingRecord{
		ID:        draft.ID,
		Title:     "数据治理对接会（修订）",
		Summary:   "明确子企业派单与费用归属原则",
		Completed: &finalized,
	})
	if len(pub.events) != 1 {
		t.Fatalf("expected no duplicate meeting.completed event on follow-up edit, got %d", len(pub.events))
	}
}

func TestIncrementalSummarizeMonotonicallyPreservesEarlierTopicsAndActionItems(t *testing.T) {
	st := openTestStore(t)
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Simulate an LLM that only summarizes the latest 41:07 chunk and drops earlier 00:15 / 12:30 items!
		_, _ = w.Write([]byte(`{
			"model": "guolian-llm-max",
			"choices": [{
				"message": {
					"content": "{\"title\":\"期货合并项目分期推进\",\"summary\":\"围绕分期推进与元数据归集达成共识。\",\"topics\":[{\"timestamp\":\"41:07\",\"title\":\"元数据修改条目确认\",\"detail\":\"明确具体修改条目及理由。\"}],\"decisions\":[\"补充二四年可信文件\"],\"risks\":[\"字段归集粒度仍偏粗\"],\"action_items\":[{\"text\":\"整理修改清单\",\"owner\":\"于丹丽\",\"priority\":\"high\"}]}"
				}
			}]
		}`))
	}))
	defer mockLLM.Close()

	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}, HTTPClient: mockLLM.Client()}).(*handler)
	_, err := h.saveSettings(context.Background(), MeetingSettings{
		ModelSource: "custom",
		BaseURL:     mockLLM.URL + "/v1",
		APIKey:      "sk-test",
		Model:       "guolian-llm-max",
	})
	if err != nil {
		t.Fatal(err)
	}

	resp, err := h.Summarize(context.Background(), SummarizeRequest{
		Title:           "期货合并项目分期推进",
		MeetingDate:     "2026-12-10",
		Incremental:     true,
		Force:           true,
		PreviousSummary: "前期梳理了分期节奏与治理范围。",
		PreviousTopics: []MeetingTopic{
			{Timestamp: "00:15", Title: "分期推进节奏", Detail: "确定一期先整合核心交易台账。"},
			{Timestamp: "12:30", Title: "组织与职责分工", Detail: "明确数据治理牵头部门。"},
		},
		PreviousDecisions: []string{"一期先整合核心交易台账"},
		PreviousRisks:     []string{"历史系统接口文档不完整"},
		PreviousActionItems: []MeetingActionItem{
			{ID: "act_early", Text: "梳理核心接口清单", Owner: "张辉", Status: "open"},
		},
		NewTranscript: "[41:07] 于丹丽：需要明确原具体哪一条要修改。",
	})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if len(resp.Topics) != 3 {
		t.Fatalf("expected all 3 chronological topics preserved (00:15, 12:30, 41:07), got %+v", resp.Topics)
	}
	if resp.Topics[0].Timestamp != "00:15" || resp.Topics[1].Timestamp != "12:30" || resp.Topics[2].Timestamp != "41:07" {
		t.Fatalf("expected topics in chronological order, got %+v", resp.Topics)
	}
	if len(resp.Decisions) != 2 || len(resp.Risks) != 2 || len(resp.ActionItems) != 2 {
		t.Fatalf("expected monotonic merge of decisions/risks/actions, got d=%v r=%v a=%+v", resp.Decisions, resp.Risks, resp.ActionItems)
	}
	if resp.ActionItems[0].ID != "act_early" {
		t.Fatalf("expected early action item preserved with ID act_early, got %+v", resp.ActionItems)
	}
	if !strings.Contains(resp.MinutesMarkdown, "00:15") || !strings.Contains(resp.MinutesMarkdown, "41:07") {
		t.Fatalf("expected re-rendered markdown to contain both 00:15 and 41:07, got:\n%s", resp.MinutesMarkdown)
	}
}

func TestSummarizeTruncatedHalfJSONNeverLeaksOrWipesHistory(t *testing.T) {
	st := openTestStore(t)
	var nextPayload string
	callCount := 0
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.Header().Set("Content-Type", "application/json")
		body := nextPayload
		if nextPayload == "__RETRY_ONCE__" {
			if callCount == 1 {
				body = `{"title":"截断到一半`
			} else {
				body = `{"title":"完整终稿标题","summary":"覆盖从头到尾的完整纪要。","topics":[{"timestamp":"00:10","title":"开场议题","detail":"梳理背景"},{"timestamp":"41:07","title":"收尾议题","detail":"明确条目"}],"decisions":["按计划推进"],"risks":[],"action_items":[]}`
			}
		}
		raw, _ := json.Marshal(map[string]any{
			"model": "guolian-llm-max",
			"choices": []map[string]any{
				{"message": map[string]string{"content": body}},
			},
		})
		_, _ = w.Write(raw)
	}))
	defer mockLLM.Close()

	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}, HTTPClient: mockLLM.Client()}).(*handler)
	_, _ = h.saveSettings(context.Background(), MeetingSettings{
		ModelSource: "custom",
		BaseURL:     mockLLM.URL + "/v1",
		APIKey:      "sk-test",
		Model:       "guolian-llm-max",
	})

	prevTopics := []MeetingTopic{{Timestamp: "00:15", Title: "历史核心议题", Detail: "不可被截断清空"}}

	// Case A: Salvageable truncated JSON during incremental tick -> salvages valid 41:07 topic + preserves 00:15 + ZERO raw JSON!
	nextPayload = `{"title":"期货合并会","summary":"继续讨论元数据细节。","topics":[{"timestamp":"41:07","title":"元数据确认","detail":"明确修改条目"},{"timestamp":"42:10","title":"被截断的议题","detail":"输出到一半被max_tokens切`
	respA, err := h.Summarize(context.Background(), SummarizeRequest{
		Title:           "期货合并会",
		Incremental:     true,
		Force:           true,
		PreviousSummary: "前期概要。",
		PreviousTopics:  prevTopics,
		NewTranscript:   "[41:07] 明确修改条目。",
	})
	if err != nil {
		t.Fatalf("Case A failed: %v", err)
	}
	if strings.Contains(respA.Summary, "{") || strings.Contains(respA.MinutesMarkdown, `{"title"`) {
		t.Fatalf("Case A leaked raw JSON into output: summary=%q md=%q", respA.Summary, respA.MinutesMarkdown)
	}
	if len(respA.Topics) != 2 || respA.Topics[0].Timestamp != "00:15" || respA.Topics[1].Timestamp != "41:07" {
		t.Fatalf("Case A expected 00:15 + salvaged 41:07, got %+v", respA.Topics)
	}

	// Case B: Completely unparseable half-JSON during incremental tick -> preserves ALL prior history + RetryNeeded=true!
	nextPayload = `{"title":"截断到一`
	respB, err := h.Summarize(context.Background(), SummarizeRequest{
		Title:           "期货合并会",
		Incremental:     true,
		Force:           true,
		PreviousSummary: "前期概要。",
		PreviousTopics:  prevTopics,
		NewTranscript:   "[43:00] 新发言。",
	})
	if err != nil {
		t.Fatalf("Case B failed: %v", err)
	}
	if !respB.SkippedNoop || !respB.RetryNeeded {
		t.Fatalf("Case B expected SkippedNoop=true and RetryNeeded=true, got %+v", respB)
	}
	if respB.Summary != "前期概要。" || len(respB.Topics) != 1 || respB.Topics[0].Timestamp != "00:15" {
		t.Fatalf("Case B must preserve prior summary/topics intact, got %+v", respB)
	}
	if strings.Contains(respB.MinutesMarkdown, `{"title"`) {
		t.Fatalf("Case B leaked raw JSON into markdown: %q", respB.MinutesMarkdown)
	}

	// Case C: Full final summary truncated on 1st call -> automatically retries with higher token budget and succeeds!
	callCount = 0
	nextPayload = "__RETRY_ONCE__"
	respC, err := h.Summarize(context.Background(), SummarizeRequest{
		Title:       "会议纪要 2026-12-10",
		Incremental: false,
		Transcript:  "[00:10] 开场\n[41:07] 收尾",
	})
	if err != nil {
		t.Fatalf("Case C retry failed: %v", err)
	}
	if callCount != 2 || respC.Title != "完整终稿标题" || len(respC.Topics) != 2 {
		t.Fatalf("Case C expected 2 calls and complete final summary, got calls=%d resp=%+v", callCount, respC)
	}
}

func TestActionItemOwnershipFilteringAndInboxGating(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	if err := st.SetPreference(ctx, "noosphere:identity", map[string]any{
		"owner_name": "郭路伟",
		"tagline":    "中后台架构小组长",
		"bio":        "负责技术架构与建设期项目技术方案把关",
	}, true); err != nil {
		t.Fatal(err)
	}

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "guolian-llm-max",
			"choices": [{
				"message": {
					"content": "{\"title\":\"四方数据治理会\",\"summary\":\"各方对齐调研与方案节奏。\",\"topics\":[{\"timestamp\":\"00:10\",\"title\":\"调研安排\",\"detail\":\"确定四家子企业调研分工\"}],\"decisions\":[],\"risks\":[],\"action_items\":[{\"text\":\"编写四家调研的整体运营方案，下周一提交于总审核\",\"owner\":\"王向东\",\"priority\":\"high\",\"ownership\":\"mine\"},{\"text\":\"与营销部门沟通调研行程安排\",\"owner\":\"\",\"priority\":\"medium\",\"ownership\":\"\"},{\"text\":\"把技术方案发给郭老师评估\",\"owner\":\"\",\"priority\":\"high\",\"ownership\":\"\"},{\"text\":\"复核可信数据空间安全架构\",\"owner\":\"郭路伟\",\"priority\":\"high\",\"ownership\":\"mine\"}]}"
				}
			}]
		}`))
	}))
	defer mockLLM.Close()

	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}, HTTPClient: mockLLM.Client()}).(*handler)
	_, _ = h.saveSettings(ctx, MeetingSettings{
		ModelSource: "custom",
		BaseURL:     mockLLM.URL + "/v1",
		APIKey:      "sk-test",
		Model:       "guolian-llm-max",
	})

	sumResp, err := h.Summarize(ctx, SummarizeRequest{
		Title:      "四方数据治理会",
		Transcript: "[00:10] 王向东负责编写方案提交于总；把技术方案发给郭老师评估；郭路伟复核安全架构。",
	})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if len(sumResp.ActionItems) != 4 {
		t.Fatalf("expected all 4 items kept in meeting minutes, got %d", len(sumResp.ActionItems))
	}
	byText := map[string]MeetingActionItem{}
	for _, it := range sumResp.ActionItems {
		byText[it.Text] = it
	}
	if it := byText["编写四家调研的整体运营方案，下周一提交于总审核"]; it.Ownership != "others" || it.TrackInInbox == nil || *it.TrackInInbox {
		t.Fatalf("expected third-party 王向东->于总 item classified as others/untracked, got %+v", it)
	}
	if it := byText["与营销部门沟通调研行程安排"]; it.Ownership != "others" || it.TrackInInbox == nil || *it.TrackInInbox {
		t.Fatalf("expected unowned chatter item classified as others/untracked, got %+v", it)
	}
	if it := byText["把技术方案发给郭老师评估"]; it.Ownership != "owed_to_me" || it.TrackInInbox == nil || !*it.TrackInInbox {
		t.Fatalf("expected delivery-to-self item classified as owed_to_me/tracked, got %+v", it)
	}
	if it := byText["复核可信数据空间安全架构"]; it.Ownership != "mine" || it.TrackInInbox == nil || !*it.TrackInInbox {
		t.Fatalf("expected self-owned item classified as mine/tracked, got %+v", it)
	}

	// 1. While recording is in progress (completed=false), ZERO items surface into ListActionItems!
	recording := false
	savedLive, err := h.saveMeeting(ctx, MeetingRecord{
		Title:       sumResp.Title,
		Summary:     sumResp.Summary,
		ActionItems: sumResp.ActionItems,
		Completed:   &recording,
	})
	if err != nil {
		t.Fatal(err)
	}
	liveItems, liveOpen, err := ListActionItems(ctx, st, "open")
	if err != nil {
		t.Fatal(err)
	}
	if len(liveItems) != 0 || liveOpen != 0 {
		t.Fatalf("in-progress meeting MUST NOT surface any items to inbox, got %+v", liveItems)
	}

	// 2. Once completed=true, ONLY the 2 relevant items (mine + owed_to_me) surface; 2 others stay archive-only!
	done := true
	savedDone, err := h.saveMeeting(ctx, MeetingRecord{
		ID:          savedLive.ID,
		Title:       sumResp.Title,
		Summary:     sumResp.Summary,
		ActionItems: sumResp.ActionItems,
		Completed:   &done,
	})
	if err != nil {
		t.Fatal(err)
	}
	inboxItems, inboxOpen, err := ListActionItems(ctx, st, "open")
	if err != nil {
		t.Fatal(err)
	}
	if len(inboxItems) != 2 || inboxOpen != 2 {
		t.Fatalf("expected only 2 tracked items (mine + owed_to_me) in inbox, got %d: %+v", len(inboxItems), inboxItems)
	}

	// 3. One-click promote an archive-only item via PatchActionItem(track_in_inbox=true) -> immediately enters inbox!
	var otherID string
	for _, it := range savedDone.ActionItems {
		if it.Ownership == "others" {
			otherID = it.ID
			break
		}
	}
	promote := true
	if _, _, err := PatchActionItem(ctx, st, ActionItemPatchRequest{
		MeetingID:    savedDone.ID,
		ItemID:       otherID,
		TrackInInbox: &promote,
	}); err != nil {
		t.Fatalf("PatchActionItem promote: %v", err)
	}
	afterPromote, _, _ := ListActionItems(ctx, st, "open")
	if len(afterPromote) != 3 {
		t.Fatalf("expected 3 items in inbox after promoting 1 archive-only item, got %d", len(afterPromote))
	}
}

func TestMeetingAttachmentsPersistAndSanitizeURLs(t *testing.T) {
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}}).(*handler)
	ctx := context.Background()

	saved, err := h.saveMeeting(ctx, MeetingRecord{
		Title:       "架构评审会",
		MeetingDate: "2026-12-11",
		Attachments: []MeetingAttachment{
			{ID: "att_img_1", Name: "架构图.png", MediaType: "image/png", URL: "/api/v1/attachments/att_img_1", SizeBytes: 20480},
			{ID: "att_pdf_1", Name: "方案.pdf", MediaType: "application/pdf", URL: "/api/v1/attachments/att_pdf_1", SizeBytes: 102400},
			{ID: "att_img_1", Name: "重复.png", MediaType: "image/png", URL: "/api/v1/attachments/att_img_1", SizeBytes: 1},
			{ID: "att_bad_js", Name: "xss.html", MediaType: "text/html", URL: "javascript:alert(1)"},
			{ID: "att_bad_ext", Name: "evil.pdf", MediaType: "application/pdf", URL: "https://evil.example/a.pdf"},
			{ID: "att_bad_trav", Name: "dot.txt", MediaType: "text/plain", URL: "/api/v1/attachments/../etc/passwd"},
		},
	})
	if err != nil {
		t.Fatalf("saveMeeting: %v", err)
	}
	if len(saved.Attachments) != 2 {
		t.Fatalf("expected 2 valid unique attachments, got %+v", saved.Attachments)
	}
	if saved.Attachments[0].ID != "att_img_1" || saved.Attachments[1].ID != "att_pdf_1" {
		t.Fatalf("unexpected saved attachments: %+v", saved.Attachments)
	}
	list, err := loadMeetingsFromStore(ctx, st)
	if err != nil || len(list) == 0 || len(list[0].Attachments) != 2 {
		t.Fatalf("reloaded meeting attachments mismatch: err=%v list=%+v", err, list)
	}
}

func TestMeetingSummarizePromptStaysNeutralAndUnpolluted(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.SetPreference(ctx, "noosphere:identity", map[string]any{
		"owner_name": "郭路伟",
		"tagline":    "外包运维团队 · 组长",
		"bio":        "周一13:30例会口头同步为主",
	}, false); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, "office:persona", map[string]any{
		"role":       "运维团队小组长",
		"department": "运维团队",
	}, false); err != nil {
		t.Fatal(err)
	}

	var capturedSystem, capturedUser string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, m := range body.Messages {
			if m.Role == "system" {
				capturedSystem = m.Content
			} else if m.Role == "user" {
				capturedUser = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "test-model",
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `{"title":"数据中台数据使用情况沟通会","summary":"本次会议围绕数据中台表数量与API调用情况展开。","topics":[{"timestamp":"01:03","title":"数据使用情况","detail":"郭路伟确认关注表数量与存储量。"}],"decisions":[],"risks":[],"action_items":[]}`,
				},
			}},
		})
	}))
	t.Cleanup(srv.Close)

	if err := st.SetPreference(ctx, "meetings:settings", MeetingSettings{
		ModelSource: "custom",
		BaseURL:     srv.URL + "/v1",
		APIKey:      "sk-test",
		Model:       "test-model",
	}, false); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowAllAuth{},
		HTTPClient: srv.Client(),
		MindCapsule: func(context.Context, string, string) string {
			return "【星序识海心智胶囊】\n- 本尊：郭路伟（运维团队周例会）"
		},
	}).(*handler)

	resp, err := h.Summarize(ctx, SummarizeRequest{
		MeetingDate: "2026-12-24",
		Transcript:  "[01:03] 郭路伟: 今天主要想了解一下数据中台的实际数据使用情况。",
	})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if strings.Contains(capturedSystem, "运维团队") || strings.Contains(capturedSystem, "周一13:30例会") || strings.Contains(capturedSystem, "心智胶囊") {
		t.Fatalf("personal bio/office persona/mindCapsule leaked into neutral meeting prompt: %s", capturedSystem)
	}
	if strings.Contains(capturedSystem, "本尊身份") || strings.Contains(capturedSystem, "归属本尊") {
		t.Fatalf("internal '本尊' phrasing leaked into prompt instructions: %s", capturedSystem)
	}
	if !strings.Contains(capturedSystem, "严禁在任何字段中使用「本尊」") {
		t.Fatalf("missing explicit neutral third-person prohibition in prompt: %s", capturedSystem)
	}
	if strings.Contains(capturedUser, "会议纪要（2026-12-24）") {
		t.Fatalf("synthetic fallback title should not be injected into user prompt: %s", capturedUser)
	}
	if resp.Title != "数据中台数据使用情况沟通会" {
		t.Fatalf("unexpected title: %q", resp.Title)
	}
}

func TestUpsertNativeRecordingPreservesMinutesAndMergesSegments(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	// 1. First periodic backend persist creates an in-progress meeting with canonical ID.
	first, err := UpsertNativeRecording(ctx, st, MeetingRecord{
		ID:              "mtg_canonical_01",
		Title:           "会议纪要 2026-01-15 09:47",
		MeetingDate:     "2026-01-15",
		DurationSeconds: 120,
		Segments: []MeetingTranscriptSegment{
			{ID: "seg_1", Seconds: 0, Speaker: "说话人 1", Text: "先对齐本季度发布计划"},
			{ID: "seg_2", Seconds: 65, Speaker: "说话人 2", Text: "同意，先把测试环境拆出来"},
		},
	})
	if err != nil {
		t.Fatalf("first UpsertNativeRecording: %v", err)
	}
	if first.ID != "mtg_canonical_01" || first.DurationSeconds != 120 || len(first.Segments) != 2 {
		t.Fatalf("unexpected first record: %+v", first)
	}
	if first.Completed == nil || *first.Completed {
		t.Fatalf("expected live upserted record Completed=false, got %v", first.Completed)
	}

	// 2. Simulate incremental AI summary saving structured minutes + real title + action item under the SAME ID.
	h := NewHandler(Options{Store: st}).(*handler)
	inProgress := false
	_, err = h.saveMeeting(ctx, MeetingRecord{
		ID:              "mtg_canonical_01",
		Title:           "季度发布准备沟通会",
		MeetingDate:     "2026-01-15",
		DurationSeconds: 120,
		Segments: append(first.Segments, MeetingTranscriptSegment{
			ID:        "note_1",
			Timestamp: "02:00",
			Seconds:   120,
			Text:      "人工补充笔记：重点关注节点排期",
			Kind:      "note",
		}),
		Summary: "初步对齐发布目标。",
		ActionItems: []MeetingActionItem{
			{ID: "act_1", Text: "整理各模块交付计划", Owner: "张三", Priority: "high"},
		},
		Completed: &inProgress,
	})
	if err != nil {
		t.Fatalf("saveMeeting incremental: %v", err)
	}

	// 3. Final Stop backend persist arrives 40 minutes later with refined speakers + new segments + generic title.
	finalRec, err := UpsertNativeRecording(ctx, st, MeetingRecord{
		ID:              "mtg_canonical_01",
		Title:           "会议纪要 2026-01-15 09:47",
		MeetingDate:     "2026-01-15",
		DurationSeconds: 2520,
		Segments: []MeetingTranscriptSegment{
			{ID: "seg_1", Seconds: 0, Speaker: "张工", ClusterID: "spk_1", Text: "先对齐本季度发布计划"},
			{ID: "seg_2", Seconds: 65, Speaker: "李工", ClusterID: "spk_2", Text: "同意，先把测试环境拆出来"},
			{ID: "seg_3", Seconds: 2500, Speaker: "张工", ClusterID: "spk_1", Text: "最后汇总一份完整计划表"},
		},
	})
	if err != nil {
		t.Fatalf("final UpsertNativeRecording: %v", err)
	}

	list, err := ListMeetings(ctx, st)
	if err != nil {
		t.Fatalf("ListMeetings: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected strictly 1 meeting (zero duplicates), got %d", len(list))
	}
	if finalRec.Title != "季度发布准备沟通会" {
		t.Fatalf("expected AI title preserved, got %q", finalRec.Title)
	}
	if finalRec.Summary != "初步对齐发布目标。" || len(finalRec.ActionItems) != 1 {
		t.Fatalf("expected existing summary and action items preserved, got summary=%q actions=%d", finalRec.Summary, len(finalRec.ActionItems))
	}
	if finalRec.DurationSeconds != 2520 {
		t.Fatalf("expected DurationSeconds=2520, got %d", finalRec.DurationSeconds)
	}
	// Must contain all 3 speech segments (with refined speakers) + preserved inline user note!
	if len(finalRec.Segments) != 4 {
		t.Fatalf("expected 4 merged segments (3 speech + 1 note), got %d: %+v", len(finalRec.Segments), finalRec.Segments)
	}
	if finalRec.Segments[0].Speaker != "张工" || finalRec.Segments[3].ID != "seg_3" {
		t.Fatalf("expected refined speakers and appended late segment, got %+v", finalRec.Segments)
	}
}

// [MT-06] Verify concurrent read/write operations on meetings records are race-free.
func TestMeetingsConcurrentReadWriteRaceSafety(t *testing.T) {
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}}).(*handler)
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := "mtg_race_" + string(rune('a'+idx))
			for j := 0; j < 5; j++ {
				_, _ = UpsertNativeRecording(ctx, st, MeetingRecord{
					ID:    id,
					Title: "并发会议",
					Segments: []MeetingTranscriptSegment{
						{ID: "seg_1", Seconds: j, Text: "并发写入测试"},
					},
				})
				_, _ = AttachMeetingAttachment(ctx, st, id, "并发会议", 12, MeetingAttachment{
					ID:        "att_" + id,
					Name:      "rec.wav",
					MediaType: "audio/wav",
					URL:       "/api/v1/attachments/att_" + id,
					SizeBytes: 1024,
				})
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, BasePath, nil))
				_, _, _ = ListActionItems(ctx, st, "all")
				h.SetSessionSubmitter(func(context.Context, map[string]any) (map[string]any, error) { return nil, nil })
			}
		}(i)
	}
	wg.Wait()
}

// [MT-03 / MT-09] Verify AttachMeetingAttachment works with 0 segments and meeting.completed
// still fires when final summary succeeds after an earlier Completed=true save with empty minutes.
func TestAttachMeetingAttachmentAndCompletedRetryEvent(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	// 1. Attach WAV audio even when ASR yielded 0 segments
	attached, err := AttachMeetingAttachment(ctx, st, "mtg_zero_seg", "纯音频留存", 45, MeetingAttachment{
		ID:        "att_wav_1",
		Name:      "纯音频留存.wav",
		MediaType: "audio/wav",
		URL:       "/api/v1/attachments/att_wav_1",
		SizeBytes: 88244,
	})
	if err != nil {
		t.Fatalf("AttachMeetingAttachment: %v", err)
	}
	if len(attached.Attachments) != 1 || attached.Attachments[0].ID != "att_wav_1" {
		t.Fatalf("expected attached wav, got %+v", attached.Attachments)
	}

	// 2. Simulate final summary failing: meeting saved as Completed=true with NO minutes yet.
	pub := &captureMeetingEventPub{}
	h := NewHandler(Options{
		Store:    st,
		EventPub: pub,
	}).(*handler)
	done := true
	_, err = h.saveMeeting(ctx, MeetingRecord{
		ID:          "mtg_retry_sum",
		Title:       "总结重试测试",
		MeetingDate: "2026-12-28",
		Completed:   &done,
	})
	if err != nil {
		t.Fatalf("saveMeeting without minutes: %v", err)
	}
	if len(pub.events) != 0 {
		t.Fatalf("expected 0 completed events without substantive minutes, got %d", len(pub.events))
	}

	// 3. Retry summary succeeds later -> MUST publish meeting.completed!
	_, err = h.saveMeeting(ctx, MeetingRecord{
		ID:              "mtg_retry_sum",
		Title:           "总结重试测试",
		MeetingDate:     "2026-12-28",
		Summary:         "重试后成功生成完整纪要。",
		MinutesMarkdown: "# 总结重试测试\n\n重试后成功生成完整纪要。",
		Completed:       &done,
	})
	if err != nil {
		t.Fatalf("saveMeeting retry with minutes: %v", err)
	}
	if len(pub.events) != 1 || pub.events[0].typ != "meeting.completed" {
		t.Fatalf("expected 1 meeting.completed event after summary retry succeeded, got %v", pub.events)
	}
}
