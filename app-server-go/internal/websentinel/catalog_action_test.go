package websentinel

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCatalogBridgeAuthSaveReloadAndExtEndpoint(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	svc := NewService(Options{Store: st})

	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken failed: %v", err)
	}

	catalogReq := SyncCatalogRequest{
		Rules: []WatchRuleCatalogEntry{
			{
				ID:                   "rule-oa-approvals",
				Name:                 "集团 OA 待审批",
				Enabled:              true,
				URLPattern:           "https://oa.corp.local/todo*",
				TargetURL:            "https://oa.corp.local/todo",
				CaptureMode:          "list",
				AuthRedirectPatterns: "/login,/sso",
				Subtypes: []WatchDrilldownProfile{
					{
						ID:                  "sub-expense",
						Name:                "费用报销单",
						MatchURLPattern:     "/expense/",
						MatchKeyword:        "报销",
						MatchField:          "流程类型",
						MatchFieldPattern:   "差旅|费用",
						DetailMode:          "tab",
						LinkField:           "详情链接",
						ClickTargetSelector: "a.detail-link",
						AutoExtractBody:     true,
						Fields: []DrilldownFieldSpec{
							{Name: "申请人", Selector: ".applicant", ExtractType: "text"},
							{Name: "金额", Selector: ".amount", ExtractType: "price"},
							{Name: "附件", Selector: "a.attach", ExtractType: "attr", AttrName: "href"},
						},
						Actions: []SentinelActionTemplate{
							{
								ID:               "act-approve",
								Label:            "同意",
								Kind:             "dom_steps",
								Style:            "primary",
								HighRisk:         true,
								SupportsInput:    true,
								RequiresInput:    false,
								InputSelector:    "textarea.comment",
								DefaultInput:     "同意",
								InputPlaceholder: "填写审批意见",
								Steps: []ActionStep{
									{Type: "fill", Selector: "textarea.comment", ValueFrom: "user_input"},
									{Type: "click", Selector: "button.btn-approve"},
									{Type: "wait", MS: 500, Optional: true},
								},
							},
							{
								ID:    "act-api-reject",
								Label: "驳回",
								Kind:  "api_replay",
								Style: "danger",
								APIReplay: &ActionAPIReplay{
									URL:          "https://oa.corp.local/api/reject",
									Method:       "POST",
									Headers:      map[string]string{"X-Requested-With": "XMLHttpRequest"},
									BodyTemplate: `{"id":"{{item.id}}","reason":"{{user_input}}"}`,
								},
							},
						},
					},
				},
			},
		},
	}
	payloadBytes, err := json.Marshal(catalogReq)
	if err != nil {
		t.Fatalf("marshal catalog request: %v", err)
	}

	// 1. Disallowed origin -> 403
	reqForbidden := httptest.NewRequest(http.MethodPost, BridgePrefix+"/catalog", bytes.NewReader(payloadBytes))
	reqForbidden.Header.Set("Origin", "https://evil.example.com")
	reqForbidden.Header.Set("Authorization", "Bearer "+token)
	recForbidden := httptest.NewRecorder()
	svc.ServeBridge(recForbidden, reqForbidden)
	if recForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed origin, got %d", recForbidden.Code)
	}

	// 2. Unauthorized (missing/bad token) -> 401
	reqUnauth := httptest.NewRequest(http.MethodPost, BridgePrefix+"/catalog", bytes.NewReader(payloadBytes))
	reqUnauth.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqUnauth.Header.Set("Authorization", "Bearer wsnt_invalid")
	recUnauth := httptest.NewRecorder()
	svc.ServeBridge(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid token, got %d", recUnauth.Code)
	}

	// 3. Authorized sync -> 200 & persisted in KV key catalog_v1 with updated_at
	reqOK := httptest.NewRequest(http.MethodPost, BridgePrefix+"/catalog", bytes.NewReader(payloadBytes))
	reqOK.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqOK.Header.Set("X-Web-Sentinel-Token", token)
	recOK := httptest.NewRecorder()
	svc.ServeBridge(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid catalog sync, got %d: %s", recOK.Code, recOK.Body.String())
	}

	var syncResp struct {
		OK        bool   `json:"ok"`
		Count     int    `json:"count"`
		UpdatedAt string `json:"updated_at"`
	}
	if err := json.Unmarshal(recOK.Body.Bytes(), &syncResp); err != nil {
		t.Fatalf("decode sync response: %v", err)
	}
	if !syncResp.OK || syncResp.Count != 1 || syncResp.UpdatedAt == "" {
		t.Fatalf("unexpected sync response: %+v", syncResp)
	}

	// Verify KV key catalog_v1 exists and stores updated_at
	kv, err := svc.storage.GetKV(ctx, PluginID)
	if err != nil {
		t.Fatalf("GetKV failed: %v", err)
	}
	rawCat, ok := kv[kvCatalogKey].(map[string]any)
	if !ok || strings.TrimSpace(stringField(rawCat, "updated_at")) == "" {
		t.Fatalf("expected catalog_v1 with updated_at in KV, got %#v", kv[kvCatalogKey])
	}

	// 4. GET /api/v1/ext/web-sentinel/catalog returns { ok: true, rules: [...], extension_online: true }
	extReq := httptest.NewRequest(http.MethodGet, "/api/v1/ext/web-sentinel/catalog", nil)
	extRec := httptest.NewRecorder()
	svc.ServeExtension(extRec, extReq, "/catalog")
	if extRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /catalog, got %d: %s", extRec.Code, extRec.Body.String())
	}
	var extResp struct {
		OK              bool                    `json:"ok"`
		Rules           []WatchRuleCatalogEntry `json:"rules"`
		ExtensionOnline bool                    `json:"extension_online"`
	}
	if err := json.Unmarshal(extRec.Body.Bytes(), &extResp); err != nil {
		t.Fatalf("decode /catalog response: %v", err)
	}
	if !extResp.OK || !extResp.ExtensionOnline || len(extResp.Rules) != 1 {
		t.Fatalf("unexpected /catalog response: %+v", extResp)
	}
	rule := extResp.Rules[0]
	if rule.ID != "rule-oa-approvals" || len(rule.Subtypes) != 1 || len(rule.Subtypes[0].Actions) != 2 {
		t.Fatalf("unexpected rule details: %+v", rule)
	}
	if rule.Subtypes[0].Actions[1].APIReplay == nil || rule.Subtypes[0].Actions[1].APIReplay.URL != "https://oa.corp.local/api/reject" {
		t.Fatalf("expected APIReplay preserved, got %+v", rule.Subtypes[0].Actions[1])
	}

	// 5. Verify catalog reloads cleanly across Service restart
	svcReloaded := NewService(Options{Store: st})
	reloadedRules := svcReloaded.ListRuleCatalog(ctx)
	if len(reloadedRules) != 1 || reloadedRules[0].ID != "rule-oa-approvals" || len(reloadedRules[0].Subtypes[0].Fields) != 3 {
		t.Fatalf("expected persisted catalog after reload, got %+v", reloadedRules)
	}
}

func TestListRuleCatalogFallbackFromPersistedEvents(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	svc := NewService(Options{Store: st})

	// Empty store -> returns non-nil empty slice
	if initial := svc.ListRuleCatalog(ctx); initial == nil || len(initial) != 0 {
		t.Fatalf("expected empty non-nil catalog initially, got %#v", initial)
	}

	// Persist multiple events across two unique rules (plus one duplicate rule_id)
	if _, err := svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:    "rule-oa-1",
		RuleName:  "OA 待审批",
		Source:    "xhr",
		PageURL:   "https://oa.corp.local/pending",
		PageTitle: "我的待审批",
		Diff:      EventDiff{Summary: "新增 1 条待审"},
	}); err != nil {
		t.Fatalf("IngestEvent 1 failed: %v", err)
	}
	if _, err := svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:    "rule-oa-1",
		RuleName:  "OA 待审批",
		Source:    "xhr",
		PageURL:   "https://oa.corp.local/pending",
		PageTitle: "我的待审批",
		Diff:      EventDiff{Summary: "新增 2 条待审"},
	}); err != nil {
		t.Fatalf("IngestEvent 2 failed: %v", err)
	}
	if _, err := svc.IngestEvent(ctx, IngestEventRequest{
		RuleName:  "供应商竞价看板",
		Source:    "dom",
		PageURL:   "https://bid.corp.local/board",
		PageTitle: "竞价看板",
		Diff:      EventDiff{AddedItems: []string{"新标书 #42"}},
	}); err != nil {
		t.Fatalf("IngestEvent 3 failed: %v", err)
	}

	// Restart service to confirm fallback reads persisted events_v1 when catalog_v1 KV is empty
	restarted := NewService(Options{Store: st})
	fallback := restarted.ListRuleCatalog(ctx)
	if len(fallback) != 2 {
		t.Fatalf("expected 2 synthesized unique catalog rules, got %d: %+v", len(fallback), fallback)
	}

	byName := map[string]WatchRuleCatalogEntry{}
	for _, r := range fallback {
		byName[r.Name] = r
	}
	oaRule, ok := byName["OA 待审批"]
	if !ok || oaRule.ID != "rule-oa-1" || !oaRule.Enabled || oaRule.CaptureMode != "xhr" || oaRule.TargetURL != "https://oa.corp.local/pending" {
		t.Fatalf("unexpected synthesized OA rule: %+v", oaRule)
	}
	bidRule, ok := byName["供应商竞价看板"]
	if !ok || bidRule.ID == "" || !bidRule.Enabled || bidRule.CaptureMode != "list" {
		t.Fatalf("unexpected synthesized bid rule: %+v", bidRule)
	}

	// Once real catalog is synced, ListRuleCatalog returns synced catalog instead of fallback
	if err := restarted.SaveRuleCatalog(ctx, []WatchRuleCatalogEntry{
		{ID: "synced-only", Name: "正式同步规则", Enabled: true, CaptureMode: "dom"},
	}); err != nil {
		t.Fatalf("SaveRuleCatalog failed: %v", err)
	}
	afterSync := restarted.ListRuleCatalog(ctx)
	if len(afterSync) != 1 || afterSync[0].ID != "synced-only" {
		t.Fatalf("expected synced catalog to take precedence over fallback, got %+v", afterSync)
	}
}

func TestIngestEventGranularItemsScreenshotsAndEventHubPayload(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	pub := &fakePublisher{}

	var mu sync.Mutex
	savedFiles := []string{}
	saveCount := 0

	svc := NewService(Options{
		Store:    st,
		EventPub: pub,
		AttachmentSaver: func(_ context.Context, fileName, mediaType string, data []byte) (map[string]any, error) {
			mu.Lock()
			defer mu.Unlock()
			saveCount++
			savedFiles = append(savedFiles, fileName)
			id := fmt.Sprintf("att_%d", saveCount)
			return map[string]any{
				"id":  id,
				"url": "/api/v1/attachments/" + id,
			}, nil
		},
	})

	pngB64 := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	jpegB64 := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte{0xff, 0xd8, 0xff, 0xe0})

	req := IngestEventRequest{
		RuleID:           "rule-oa-multi",
		RuleName:         "OA 多流程待办",
		Source:           "dom",
		PageURL:          "https://oa.corp.local/inbox",
		PageTitle:        "OA 审批收件箱",
		ScreenshotBase64: pngB64,
		Fields:           map[string]string{"pending_total": "2"},
		Diff: EventDiff{
			AddedItems:   []string{"报销单 #101", "采购单 #102"},
			RemovedItems: []string{"请假单 #099"},
			Summary:      "新增 2 项待审，移除 1 项已完成",
		},
		Items: []IngestItemDetail{
			{
				ItemID:           "item-101",
				Title:            "张伟 差旅报销单 #101",
				Summary:          "上海出差差旅费 ¥3,280",
				DetailURL:        "https://oa.corp.local/expense/101",
				SubtypeID:        "sub-expense",
				SubtypeName:      "费用报销",
				DetailFields:     map[string]string{"申请人": "张伟", "金额": "3280"},
				DetailBody:       "往返机票及酒店费用明细...",
				ScreenshotBase64: pngB64,
				Actions: []SentinelActionTemplate{
					{ID: "approve", Label: "同意", Kind: "dom_steps", Steps: []ActionStep{{Type: "click", Selector: "#approve"}}},
				},
			},
			{
				ItemID:           "item-102",
				Title:            "李娜 服务器采购单 #102",
				Summary:          "GPU 节点扩容 ¥58,000",
				DetailURL:        "https://oa.corp.local/purchase/102",
				SubtypeID:        "sub-purchase",
				SubtypeName:      "采购审批",
				DetailFields:     map[string]string{"申请人": "李娜", "金额": "58000"},
				ScreenshotBase64: jpegB64,
			},
		},
		RemovedItemIDs:    []string{"item-099"},
		RemovedItemTitles: []string{"王强 请假单 #099"},
	}

	rec, err := svc.IngestEvent(ctx, req)
	if err != nil {
		t.Fatalf("IngestEvent failed: %v", err)
	}

	// Top-level screenshot + 2 per-item screenshots = 3 saved attachments
	if saveCount != 3 {
		t.Fatalf("expected 3 saved screenshots (1 event + 2 items), got %d (%v)", saveCount, savedFiles)
	}
	if rec.ScreenshotURL != "/api/v1/attachments/att_1" {
		t.Fatalf("unexpected top-level screenshot_url: %q", rec.ScreenshotURL)
	}
	if len(rec.Items) != 2 {
		t.Fatalf("expected 2 items on EventRecord, got %d", len(rec.Items))
	}
	for i, it := range rec.Items {
		if it.ScreenshotBase64 != "" {
			t.Fatalf("item[%d] ScreenshotBase64 must be cleared after saving, got %q", i, it.ScreenshotBase64)
		}
		wantURL := fmt.Sprintf("/api/v1/attachments/att_%d", i+2)
		if it.ScreenshotURL != wantURL {
			t.Fatalf("item[%d] expected screenshot_url %q, got %q", i, wantURL, it.ScreenshotURL)
		}
	}

	// Verify persisted events_v1 contains clean items without base64
	reloaded := NewService(Options{Store: st})
	persisted := reloaded.ListEvents(10)
	if len(persisted) != 1 || len(persisted[0].Items) != 2 {
		t.Fatalf("expected 1 persisted event with 2 items, got %+v", persisted)
	}
	if persisted[0].Items[0].ScreenshotBase64 != "" || persisted[0].Items[0].ScreenshotURL != "/api/v1/attachments/att_2" {
		t.Fatalf("unexpected persisted item[0]: %+v", persisted[0].Items[0])
	}

	// Verify published web_sentinel.event payload carries all new & backward-compatible fields
	var wsEv map[string]any
	for _, ev := range pub.events {
		if ev.typ == "web_sentinel.event" {
			wsEv = ev.data
			break
		}
	}
	if wsEv == nil {
		t.Fatal("expected web_sentinel.event to be published")
	}

	// Check scalar fields (both backward-compatible and new)
	expectedStrings := map[string]string{
		"id":             rec.ID,
		"event_id":       rec.ID,
		"rule_id":        "rule-oa-multi",
		"rule_name":      "OA 多流程待办",
		"title":          "OA 多流程待办",
		"source":         "dom",
		"page_url":       "https://oa.corp.local/inbox",
		"page_title":     "OA 审批收件箱",
		"summary":        "新增 2 项待审，移除 1 项已完成",
		"screenshot_url": "/api/v1/attachments/att_1",
	}
	for k, want := range expectedStrings {
		if got, _ := wsEv[k].(string); got != want {
			t.Fatalf("web_sentinel.event[%q] = %q, want %q", k, got, want)
		}
	}
	if _, ok := wsEv["auth_expired"].(bool); !ok {
		t.Fatalf("expected bool auth_expired, got %#v", wsEv["auth_expired"])
	}
	if _, ok := wsEv["timestamp"].(string); !ok {
		t.Fatalf("expected string timestamp, got %#v", wsEv["timestamp"])
	}

	// Round-trip via JSON to ensure EventHub JSON serialization matches consumer contract
	rawJSON, err := json.Marshal(wsEv)
	if err != nil {
		t.Fatalf("marshal EventHub payload: %v", err)
	}
	var decoded struct {
		EventID           string             `json:"event_id"`
		RuleID            string             `json:"rule_id"`
		Diff              EventDiff          `json:"diff"`
		Fields            map[string]string  `json:"fields"`
		Items             []IngestItemDetail `json:"items"`
		RemovedItemIDs    []string           `json:"removed_item_ids"`
		RemovedItemTitles []string           `json:"removed_item_titles"`
	}
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("unmarshal EventHub payload: %v", err)
	}
	if decoded.EventID != rec.ID || decoded.RuleID != "rule-oa-multi" {
		t.Fatalf("unexpected decoded ids: %+v", decoded)
	}
	if decoded.Fields["pending_total"] != "2" || len(decoded.Diff.AddedItems) != 2 {
		t.Fatalf("unexpected decoded diff/fields: %+v / %+v", decoded.Diff, decoded.Fields)
	}
	if len(decoded.Items) != 2 || decoded.Items[0].ItemID != "item-101" || decoded.Items[0].ScreenshotBase64 != "" || decoded.Items[0].ScreenshotURL != "/api/v1/attachments/att_2" {
		t.Fatalf("unexpected decoded items: %+v", decoded.Items)
	}
	if len(decoded.RemovedItemIDs) != 1 || decoded.RemovedItemIDs[0] != "item-099" {
		t.Fatalf("unexpected removed_item_ids: %+v", decoded.RemovedItemIDs)
	}
	if len(decoded.RemovedItemTitles) != 1 || decoded.RemovedItemTitles[0] != "王强 请假单 #099" {
		t.Fatalf("unexpected removed_item_titles: %+v", decoded.RemovedItemTitles)
	}
}

func TestExecuteRemoteActionAllOutcomes(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	var savedShotName string
	var savedShotMedia string
	svc := NewService(Options{
		Store: st,
		AttachmentSaver: func(_ context.Context, fileName, mediaType string, data []byte) (map[string]any, error) {
			savedShotName = fileName
			savedShotMedia = mediaType
			return map[string]any{
				"id":  "att_verify_1",
				"url": "/api/v1/attachments/att_verify_1",
			}, nil
		},
	})

	sampleAction := SentinelActionTemplate{
		ID:            "act-approve",
		Label:         "同意审批",
		Kind:          "dom_steps",
		SupportsInput: true,
		Steps: []ActionStep{
			{Type: "fill", Selector: "textarea.comment", ValueFrom: "user_input"},
			{Type: "click", Selector: "button.submit"},
		},
	}

	// Case 1: Extension offline -> clean error_code = extension_offline
	resOffline, err := svc.ExecuteRemoteAction(ctx, RemoteActionRequest{
		RuleID:    "rule-oa",
		ItemID:    "item-1",
		DetailURL: "https://oa.corp.local/item/1",
		Action:    sampleAction,
		UserInput: "同意",
	})
	if err != nil {
		t.Fatalf("expected nil error on offline extension, got %v", err)
	}
	if resOffline.OK || resOffline.ErrorCode != "extension_offline" || resOffline.Error == "" {
		t.Fatalf("unexpected offline result: %+v", resOffline)
	}

	// Bring extension online via heartbeat
	svc.RecordExtensionHeartbeat([]BrowserTabSummary{{ID: 1, Title: "OA", URL: "https://oa.corp.local/inbox", Active: true}})

	// Case 2: Success with verification screenshot_base64 attachment
	verifyPNG := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G', 9, 8, 7, 6})
	var capturedCmd RemoteCommand
	doneSuccess := make(chan struct{})
	var resSuccess RemoteActionResult
	var errSuccess error
	go func() {
		defer close(doneSuccess)
		resSuccess, errSuccess = svc.ExecuteRemoteAction(ctx, RemoteActionRequest{
			RuleID:               "rule-oa",
			SubtypeID:            "sub-expense",
			ItemID:               "item-101",
			ItemTitle:            "差旅报销 #101",
			DetailURL:            "https://oa.corp.local/expense/101",
			AuthRedirectPatterns: "/sso/login",
			Action:               sampleAction,
			UserInput:            "核对无误，同意报销",
			Timeout:              5 * time.Second,
		})
	}()

	cmds := svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
	capturedCmd = cmds[0]
	if capturedCmd.Action != "execute_action" {
		t.Fatalf("expected execute_action command, got %q", capturedCmd.Action)
	}
	if stringField(capturedCmd.Payload, "detail_url") != "https://oa.corp.local/expense/101" ||
		stringField(capturedCmd.Payload, "user_input") != "核对无误，同意报销" ||
		stringField(capturedCmd.Payload, "auth_redirect_patterns") != "/sso/login" {
		t.Fatalf("unexpected command payload: %#v", capturedCmd.Payload)
	}

	if err := svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: capturedCmd.ID,
		OK:        true,
		Data: map[string]any{
			"detail":            "已提交审批意见并点击同意",
			"page_url":          "https://oa.corp.local/expense/101?done=1",
			"screenshot_base64": verifyPNG,
		},
	}); err != nil {
		t.Fatalf("CompleteRemoteCommand failed: %v", err)
	}
	<-doneSuccess
	if errSuccess != nil {
		t.Fatalf("ExecuteRemoteAction success case returned error: %v", errSuccess)
	}
	if !resSuccess.OK || resSuccess.ErrorCode != "" ||
		resSuccess.Detail != "已提交审批意见并点击同意" ||
		resSuccess.PageURL != "https://oa.corp.local/expense/101?done=1" ||
		resSuccess.ScreenshotURL != "/api/v1/attachments/att_verify_1" ||
		resSuccess.AttachmentID != "att_verify_1" {
		t.Fatalf("unexpected success result: %+v", resSuccess)
	}
	if savedShotName == "" || savedShotMedia != "image/png" {
		t.Fatalf("expected saved PNG screenshot attachment, got name=%q media=%q", savedShotName, savedShotMedia)
	}

	// Case 3: auth_expired error_code from extension
	doneAuth := make(chan struct{})
	var resAuth RemoteActionResult
	var errAuth error
	go func() {
		defer close(doneAuth)
		resAuth, errAuth = svc.ExecuteRemoteAction(ctx, RemoteActionRequest{
			RuleID:    "rule-oa",
			DetailURL: "https://oa.corp.local/expense/102",
			Action:    sampleAction,
			Timeout:   5 * time.Second,
		})
	}()
	cmds = svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command for auth_expired case, got %d", len(cmds))
	}
	_ = svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: cmds[0].ID,
		OK:        false,
		Error:     "目标页面已跳转至 SSO 登录页",
		Data: map[string]any{
			"error_code": "auth_expired",
			"page_url":   "https://sso.corp.local/login",
		},
	})
	<-doneAuth
	if errAuth != nil {
		t.Fatalf("expected nil error on auth_expired, got %v", errAuth)
	}
	if resAuth.OK || resAuth.ErrorCode != "auth_expired" || resAuth.PageURL != "https://sso.corp.local/login" || !strings.Contains(resAuth.Error, "SSO") {
		t.Fatalf("unexpected auth_expired result: %+v", resAuth)
	}

	// Case 4: selector_not_found error_code from extension
	doneSel := make(chan struct{})
	var resSel RemoteActionResult
	var errSel error
	go func() {
		defer close(doneSel)
		resSel, errSel = svc.ExecuteRemoteAction(ctx, RemoteActionRequest{
			RuleID:    "rule-oa",
			DetailURL: "https://oa.corp.local/expense/103",
			Action:    sampleAction,
			Timeout:   5 * time.Second,
		})
	}()
	cmds = svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command for selector_not_found case, got %d", len(cmds))
	}
	_ = svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: cmds[0].ID,
		OK:        false,
		Error:     "未找到元素 button.submit",
		Data: map[string]any{
			"error_code": "selector_not_found",
			"page_url":   "https://oa.corp.local/expense/103",
		},
	})
	<-doneSel
	if errSel != nil {
		t.Fatalf("expected nil error on selector_not_found, got %v", errSel)
	}
	if resSel.OK || resSel.ErrorCode != "selector_not_found" || !strings.Contains(resSel.Error, "button.submit") {
		t.Fatalf("unexpected selector_not_found result: %+v", resSel)
	}

	// Case 5: Timeout (command timeout expires without extension completing)
	resTimeout, errTimeout := svc.ExecuteRemoteAction(ctx, RemoteActionRequest{
		RuleID:    "rule-oa",
		DetailURL: "https://oa.corp.local/expense/104",
		Action:    sampleAction,
		Timeout:   60 * time.Millisecond,
	})
	if errTimeout != nil {
		t.Fatalf("expected nil error on timeout, got %v", errTimeout)
	}
	if resTimeout.OK || resTimeout.ErrorCode != "timeout" || !strings.Contains(resTimeout.Error, "超时") {
		t.Fatalf("unexpected timeout result: %+v", resTimeout)
	}
	// Drain queued command left over from timeout test
	_ = svc.PollCommands(ctx, 0)

	// Case 5b: Context deadline exceeded -> clean timeout result
	dlCtx, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()
	resCtxTimeout, errCtxTimeout := svc.ExecuteRemoteAction(dlCtx, RemoteActionRequest{
		RuleID:    "rule-oa",
		DetailURL: "https://oa.corp.local/expense/105",
		Action:    sampleAction,
		Timeout:   5 * time.Second,
	})
	if errCtxTimeout != nil {
		t.Fatalf("expected nil error on context deadline, got %v", errCtxTimeout)
	}
	if resCtxTimeout.OK || resCtxTimeout.ErrorCode != "timeout" {
		t.Fatalf("unexpected context deadline result: %+v", resCtxTimeout)
	}
	// Timed-out commands MUST be purged from pendingCmds so they are NEVER executed late after timeout!
	if leaked := svc.PollCommands(ctx, 0); len(leaked) != 0 {
		t.Fatalf("expected timed-out command to be purged from pendingCmds, got leaked: %+v", leaked)
	}

	// Case 6: Agent capability `execute_action` routes cleanly through ExecuteRemoteAction
	doneCap := make(chan struct{})
	var capRes any
	var capErr error
	go func() {
		defer close(doneCap)
		capRes, capErr = svc.InvokeCapability(ctx, "execute_action", map[string]any{
			"rule_id":     "rule-oa",
			"detail_url":  "https://oa.corp.local/expense/106",
			"user_input":  "OK",
			"timeout_sec": 5,
			"action": map[string]any{
				"id":    "act-approve",
				"label": "同意",
				"kind":  "dom_steps",
			},
		})
	}()
	cmds = svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 || cmds[0].Action != "execute_action" {
		t.Fatalf("expected execute_action from InvokeCapability, got %+v", cmds)
	}
	_ = svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: cmds[0].ID,
		OK:        true,
		Data:      map[string]any{"detail": "capability ok"},
	})
	<-doneCap
	if capErr != nil {
		t.Fatalf("InvokeCapability execute_action failed: %v", capErr)
	}
	actionRes, ok := capRes.(RemoteActionResult)
	if !ok || !actionRes.OK || actionRes.Detail != "capability ok" {
		t.Fatalf("unexpected capability result: %#v", capRes)
	}
}

func TestRefreshItemDetailAndDetailRefreshEvent(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	pub := &fakePublisher{}
	svc := NewService(Options{
		Store:    st,
		EventPub: pub,
	})

	// 1. Offline extension returns clean extension_offline result without error
	offlineRes, err := svc.RefreshItemDetail(ctx, RemoteDetailRefreshRequest{
		RuleID:    "rule-oa",
		ItemID:    "wsi_1",
		ItemTitle: "系统变更-公令辉",
	})
	if err != nil {
		t.Fatalf("RefreshItemDetail offline returned err: %v", err)
	}
	if offlineRes.OK || offlineRes.ErrorCode != "extension_offline" {
		t.Fatalf("unexpected offline refresh result: %+v", offlineRes)
	}

	// 2. Online extension dispatches refresh_detail and preserves multiline detail_fields
	svc.RecordExtensionHeartbeat([]BrowserTabSummary{{ID: 1, Title: "OA", URL: "https://oa.corp.local/portal", Active: true}})
	done := make(chan struct{})
	var refreshRes RemoteDetailRefreshResult
	var refreshErr error
	go func() {
		defer close(done)
		refreshRes, refreshErr = svc.RefreshItemDetail(ctx, RemoteDetailRefreshRequest{
			TicketID:  "pfp_123",
			RuleID:    "rule-oa",
			SubtypeID: "sub-change",
			ItemID:    "wsi_1",
			ItemTitle: "系统变更-公令辉",
			DetailURL: "https://oa.corp.local/detail/1",
			Timeout:   5 * time.Second,
		})
	}()

	cmds := svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 || cmds[0].Action != "refresh_detail" {
		t.Fatalf("expected refresh_detail command, got %+v", cmds)
	}
	multilineLog := "公令辉 · [开始 / 提交]\n杨阳 · [运维管理人员评估 / 同意]"
	if err := svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: cmds[0].ID,
		OK:        true,
		Data: map[string]any{
			"detail_url": "https://oa.corp.local/detail/1",
			"detail_fields": map[string]any{
				"流转意见": multilineLog,
			},
			"detail_body":  "最新表单正文",
			"refreshed_at": "2026-12-10T10:15:00Z",
		},
	}); err != nil {
		t.Fatalf("CompleteRemoteCommand failed: %v", err)
	}
	<-done
	if refreshErr != nil {
		t.Fatalf("RefreshItemDetail returned err: %v", refreshErr)
	}
	if !refreshRes.OK || refreshRes.DetailFields["流转意见"] != multilineLog || refreshRes.DetailBody != "最新表单正文" {
		t.Fatalf("unexpected RefreshItemDetail result: %+v", refreshRes)
	}

	// 3. Ingesting a detail_refresh event publishes detail_refresh=true onto EventPub
	if _, err := svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:        "rule-oa",
		RuleName:      "待审批",
		Source:        "xhr",
		DetailRefresh: true,
		Items: []IngestItemDetail{
			{
				ItemID:       "wsi_1",
				Title:        "系统变更-公令辉",
				DetailFields: map[string]string{"流转意见": multilineLog},
			},
		},
	}); err != nil {
		t.Fatalf("ReceiveEvent detail_refresh failed: %v", err)
	}
	foundRefreshEvent := false
	for _, ev := range pub.events {
		if ev.typ == "web_sentinel.event" {
			if dr, _ := ev.data["detail_refresh"].(bool); dr {
				foundRefreshEvent = true
			}
		}
	}
	if !foundRefreshEvent {
		t.Fatalf("expected web_sentinel.event with detail_refresh=true, got %+v", pub.events)
	}
}

func TestFormFieldsRoundTripIngestRefreshAndExecuteAction(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	pub := &fakePublisher{}
	svc := NewService(Options{
		Store:    st,
		EventPub: pub,
	})

	formFields := []SentinelFormField{
		{
			Key:      "影响范围",
			Label:    "影响范围",
			Kind:     "select",
			Selector: "#field16025",
			Options:  []string{"一级", "二级", "三级", "紧急"},
			Required: true,
		},
	}

	// 1. IngestEvent preserves FormFields on EventRecord and published event
	rec, err := svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:   "rule-oa",
		RuleName: "OA 变更审批",
		Source:   "xhr",
		Items: []IngestItemDetail{
			{
				ItemID:     "wsi_ff_1",
				Title:      "系统变更单",
				DetailURL:  "https://oa.corp.local/detail/99",
				FormFields: formFields,
			},
		},
	})
	if err != nil {
		t.Fatalf("IngestEvent with FormFields: %v", err)
	}
	if len(rec.Items) != 1 || len(rec.Items[0].FormFields) != 1 || rec.Items[0].FormFields[0].Key != "影响范围" || !rec.Items[0].FormFields[0].Required || len(rec.Items[0].FormFields[0].Options) != 4 {
		t.Fatalf("unexpected ingested FormFields: %+v", rec.Items)
	}

	// 2. RefreshItemDetail parses form_fields returned by extension
	svc.RecordExtensionHeartbeat([]BrowserTabSummary{{ID: 1, Title: "OA", URL: "https://oa.corp.local/portal", Active: true}})
	refreshDone := make(chan struct{})
	var refreshRes RemoteDetailRefreshResult
	var refreshErr error
	go func() {
		defer close(refreshDone)
		refreshRes, refreshErr = svc.RefreshItemDetail(ctx, RemoteDetailRefreshRequest{
			RuleID:    "rule-oa",
			ItemID:    "wsi_ff_1",
			ItemTitle: "系统变更单",
			DetailURL: "https://oa.corp.local/detail/99",
			Timeout:   5 * time.Second,
		})
	}()
	cmds := svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 || cmds[0].Action != "refresh_detail" {
		t.Fatalf("expected refresh_detail cmd, got %+v", cmds)
	}
	if err := svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: cmds[0].ID,
		OK:        true,
		Data: map[string]any{
			"detail_url": "https://oa.corp.local/detail/99",
			"form_fields": []any{
				map[string]any{
					"key":           "影响范围",
					"label":         "影响范围",
					"kind":          "select",
					"selector":      "#field16025",
					"options":       []any{"一级", "二级", "三级", "紧急"},
					"current_value": "二级",
					"required":      true,
				},
			},
		},
	}); err != nil {
		t.Fatalf("CompleteRemoteCommand refresh: %v", err)
	}
	<-refreshDone
	if refreshErr != nil || !refreshRes.OK || len(refreshRes.FormFields) != 1 || refreshRes.FormFields[0].CurrentValue != "二级" {
		t.Fatalf("unexpected RefreshItemDetail form_fields: err=%v res=%+v", refreshErr, refreshRes)
	}

	// 3. ExecuteRemoteAction forwards form_values and form_fields in execute_action command payload
	execDone := make(chan struct{})
	var execRes RemoteActionResult
	var execErr error
	go func() {
		defer close(execDone)
		execRes, execErr = svc.ExecuteRemoteAction(ctx, RemoteActionRequest{
			RuleID:    "rule-oa",
			ItemID:    "wsi_ff_1",
			ItemTitle: "系统变更单",
			DetailURL: "https://oa.corp.local/detail/99",
			Action: SentinelActionTemplate{
				ID:    "act-approve",
				Label: "同意",
				Kind:  "dom_steps",
				Steps: []ActionStep{{Type: "click", Selector: "#btn-ok"}},
			},
			UserInput:  "同意变更",
			FormValues: map[string]string{"影响范围": "三级"},
			FormFields: formFields,
			Timeout:    5 * time.Second,
		})
	}()
	execCmds := svc.PollCommands(ctx, 2*time.Second)
	if len(execCmds) != 1 || execCmds[0].Action != "execute_action" {
		t.Fatalf("expected execute_action cmd, got %+v", execCmds)
	}
	fvRaw, _ := execCmds[0].Payload["form_values"].(map[string]string)
	if fvRaw["影响范围"] != "三级" {
		t.Fatalf("expected form_values forwarded in execute_action payload, got %#v", execCmds[0].Payload["form_values"])
	}
	ffRaw, _ := execCmds[0].Payload["form_fields"].([]SentinelFormField)
	if len(ffRaw) != 1 || ffRaw[0].Selector != "#field16025" {
		t.Fatalf("expected form_fields forwarded in execute_action payload, got %#v", execCmds[0].Payload["form_fields"])
	}
	if err := svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: execCmds[0].ID,
		OK:        true,
		Data:      map[string]any{"detail": "已选影响范围=三级并提交"},
	}); err != nil {
		t.Fatalf("CompleteRemoteCommand execute_action: %v", err)
	}
	<-execDone
	if execErr != nil || !execRes.OK {
		t.Fatalf("ExecuteRemoteAction failed: err=%v res=%+v", execErr, execRes)
	}
}
