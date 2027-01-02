package websentinel

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

func seedGlobalRedactionConfig(t *testing.T, st *store.Store) {
	t.Helper()
	cfg := browser.DefaultRedactionConfig()
	cfg.Enabled = true
	cfg.RenderMode = "label"
	cfg.CustomTerms = []browser.RedactionCustomTerm{
		{ID: "term_corp", Pattern: "星辰科技", Category: "company", Enabled: true},
		{ID: "term_proj", Pattern: "Project-Apollo", Category: "project", Enabled: true},
	}
	cfg.SiteRules = []browser.RedactionSiteRule{
		{ID: "site_oa", HostPattern: "oa.secretcorp.local", FullPageMask: true, Enabled: true},
	}
	if _, err := browser.SaveRedactionConfig(context.Background(), st, cfg); err != nil {
		t.Fatalf("SaveRedactionConfig: %v", err)
	}
}

func makeTestPNGDataURL(t *testing.T, w, h int, bg color.RGBA) (string, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	raw := buf.Bytes()
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw), raw
}

func assertNoPlaintextSecrets(t *testing.T, label, text string, forbidden ...string) {
	t.Helper()
	for _, secret := range forbidden {
		if strings.Contains(text, secret) {
			t.Fatalf("%s leaked plaintext sensitive value %q in:\n%s", label, secret, text)
		}
	}
}

func TestWebSentinelPipeline1_IngestEventRedactsAllOutboundChannelsAndScreenshot(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	seedGlobalRedactionConfig(t, st)

	pub := &fakePublisher{}
	im := &fakeIM{}
	var submittedPrompt string
	var savedDataset string
	var savedShotBytes []byte

	rawShotURL, rawPNG := makeTestPNGDataURL(t, 320, 180, color.RGBA{R: 12, G: 180, B: 40, A: 255})

	svc := NewService(Options{
		Store:    st,
		EventPub: pub,
		IM:       im,
		SecretValueProvider: func() map[string]string {
			return map[string]string{"erp_secret": "ERP_VAULT_SECRET_99887766"}
		},
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			submittedPrompt, _ = payload["text"].(string)
			return map[string]any{"ok": true}, nil
		},
		AttachmentSaver: func(_ context.Context, fileName, mediaType string, data []byte) (map[string]any, error) {
			if strings.HasPrefix(mediaType, "image/") {
				savedShotBytes = append([]byte(nil), data...)
				return map[string]any{"id": "att_img", "url": "/api/v1/attachments/att_img"}, nil
			}
			savedDataset = string(data)
			return map[string]any{"id": "att_data", "url": "/api/v1/attachments/att_data", "name": fileName}, nil
		},
		TodoCreator: func(ctx context.Context, item settingsapi.OfficeTodoItem) (settingsapi.OfficeTodoItem, error) {
			return settingsapi.CreateTodo(ctx, st, item)
		},
	})

	secrets := []string{
		"13812345678",
		"alice@secretcorp.com",
		"110101199001011237",
		"星辰科技",
		"Project-Apollo",
		"ERP_VAULT_SECRET_99887766",
		"sk-proj-abc12345678901234567890123456789",
		"super_url_token_12345",
	}

	rec, err := svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:           "oa-approval",
		RuleName:         "星辰科技 OA审批",
		Source:           "clip",
		PageURL:          "https://oa.secretcorp.local/flow?access_token=super_url_token_12345",
		PageTitle:        "Project-Apollo 审批单",
		RawText:          "联系人手机 13812345678 邮箱 alice@secretcorp.com 身份证 110101199001011237 密钥 sk-proj-abc12345678901234567890123456789 保险库 ERP_VAULT_SECRET_99887766",
		ScreenshotBase64: rawShotURL,
		DataFileName:     "clip.json",
		DataFileType:     "application/json",
		DataFileContent:  `{"company":"星辰科技","phone":"13812345678","token":"ERP_VAULT_SECRET_99887766"}`,
		Fields: map[string]string{
			"phone": "13812345678",
			"email": "alice@secretcorp.com",
		},
		Diff: EventDiff{
			Summary:    "星辰科技 Project-Apollo 审批：13812345678",
			AddedItems: []string{"身份证 110101199001011237 邮箱 alice@secretcorp.com"},
		},
		Items: []IngestItemDetail{
			{
				ItemID:     "i1",
				Title:      "星辰科技 合同审批",
				DetailBody: "联系 13812345678 / ERP_VAULT_SECRET_99887766",
				DetailFields: map[string]string{
					"email": "alice@secretcorp.com",
				},
			},
		},
		Actions: ActionSpec{
			Agent: &AgentActionSpec{
				Enabled:          true,
				Mode:             "existing",
				SessionKey:       "antigravity::sess-1",
				AttachScreenshot: true,
			},
			Todo: &TodoActionSpec{
				Enabled: true,
			},
			DynamicIsland: &DynamicIslandActionSpec{
				Enabled: true,
			},
			IM: &IMActionSpec{
				Enabled:        true,
				Channel:        "wechat",
				SendScreenshot: true,
			},
		},
	})
	if err != nil {
		t.Fatalf("IngestEvent failed: %v", err)
	}

	recJSON, _ := json.Marshal(rec)
	assertNoPlaintextSecrets(t, "EventRecord", string(recJSON), secrets...)
	assertNoPlaintextSecrets(t, "AgentPrompt", submittedPrompt, secrets...)
	assertNoPlaintextSecrets(t, "SavedDataset", savedDataset, secrets...)

	if len(im.sent) < 2 || im.sent[0].Kind != imbridge.SendKindText || im.sent[1].Kind != imbridge.SendKindImage {
		t.Fatalf("expected IM text + masked image, got %+v", im.sent)
	}
	assertNoPlaintextSecrets(t, "IMText", im.sent[0].Text, secrets...)

	// Screenshot MUST be masked by FullPageMask site rule (bytes replaced, still a valid PNG).
	if len(savedShotBytes) == 0 || bytes.Equal(savedShotBytes, rawPNG) {
		t.Fatalf("expected full-page masked screenshot to differ from raw PNG")
	}
	if _, _, err := image.Decode(bytes.NewReader(savedShotBytes)); err != nil {
		t.Fatalf("masked screenshot is not a valid image: %v", err)
	}
	if im.sent[1].DataBase64 == rawShotURL {
		t.Fatalf("expected IM screenshot to be masked, got raw unmasked data URL")
	}

	// Verify Todo & EventHub payloads have zero plaintext leaks.
	pref, err := st.GetPreference(ctx, "office:todos")
	if err != nil || !pref.Exists {
		t.Fatalf("expected persisted todo, err=%v", err)
	}
	todoJSON, _ := json.Marshal(pref.Value)
	assertNoPlaintextSecrets(t, "Todo", string(todoJSON), secrets...)

	pubJSON, _ := json.Marshal(pub.events)
	assertNoPlaintextSecrets(t, "EventPub", string(pubJSON), secrets...)

	// Verify global redaction audit dashboard recorded Web Sentinel hits.
	stats, err := browser.QueryRedactionStats(ctx, st, browser.LoadRedactionConfig(ctx, st), browser.RedactionStatsQuery{Days: 7})
	if err != nil || stats.TotalRedacted == 0 {
		t.Fatalf("expected recorded redaction stats > 0, got stats=%+v err=%v", stats, err)
	}
}

func TestWebSentinelPipeline2_AICopilotRedactsBeforeHelperLLMAndEnforcesGovernance(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	seedGlobalRedactionConfig(t, st)

	var capturedBodies []string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		capturedBodies = append(capturedBodies, string(raw))
		w.Header().Set("Content-Type", "application/json")
		// Return valid JSON matching Plan / Heal / Clean schemas depending on prompt contents.
		content := `{"intent":"scrape","name":"计划","explanation":"ok","mode":"list","item_selector":"div.row","fields":[{"name":"标题","selector":".title","extract_type":"text"}],"pagination_mode":"none","max_pages":2}`
		if strings.Contains(string(raw), "new_selector") {
			content = `{"new_selector":"div.row-v2","confidence":"high","explanation":"fixed"}`
		} else if strings.Contains(string(raw), "added_columns") {
			content = `{"added_columns":["分类"],"patches":[{"分类":"办公"}],"explanation":"cleaned"}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": content}},
			},
		})
	}))
	t.Cleanup(llmSrv.Close)

	safeTrue := true
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{
		DefaultProviderID: "p-helper",
		DefaultModel:      "gpt-test",
		Providers: []aiprovider.Provider{
			{
				ID:            "p-helper",
				Name:          "Test Helper",
				Protocol:      "openai",
				BaseURL:       llmSrv.URL + "/v1",
				APIKey:        "sk-test-helper",
				Models:        []string{"gpt-test"},
				Enabled:       true,
				SensitiveSafe: &safeTrue,
			},
		},
	}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	svc := NewService(Options{
		Store: st,
		SecretValueProvider: func() map[string]string {
			return map[string]string{"vault_k": "VAULT_COPILOT_SECRET_8899"}
		},
	})

	secrets := []string{"13812345678", "alice@secretcorp.com", "星辰科技", "Project-Apollo", "VAULT_COPILOT_SECRET_8899", "tok_live_987654"}

	// 1. PlanWithAI
	plan := svc.PlanWithAI(ctx, AIPlanRequest{
		Goal:      "采集 星辰科技 Project-Apollo 客户表 联系 13812345678",
		PageURL:   "https://crm.example.com/list?token=tok_live_987654",
		PageTitle: "星辰科技 CRM",
		Candidates: []PageCandidateBlock{
			{
				ID:           "c1",
				Kind:         "table",
				Label:        "星辰科技订单",
				ItemSelector: "div.row",
				SampleText:   "电话 13812345678 邮箱 alice@secretcorp.com",
				SampleRows:   []map[string]string{{"客户": "星辰科技", "秘密": "VAULT_COPILOT_SECRET_8899"}},
				DetectedFields: []map[string]string{
					{"name": "标题", "selector": ".title", "extract_type": "text"},
				},
			},
		},
		RecentAPIs: []RecordedAPICall{
			{
				ID:           "api1",
				URL:          "https://crm.example.com/api/orders?access_token=tok_live_987654",
				Method:       "GET",
				Status:       200,
				SampleRecord: map[string]any{"phone": "13812345678", "email": "alice@secretcorp.com"},
			},
		},
		DOMOutline: "table > tr (星辰科技 alice@secretcorp.com)",
	})
	if !plan.UsedLLM || plan.ItemSelector != "div.row" {
		t.Fatalf("expected PlanWithAI to call Helper LLM with intact CSS selector, got %+v", plan)
	}

	// 2. HealSelectorWithAI
	healed := svc.HealSelectorWithAI(ctx, AIHealRequest{
		OldSelector:  "div.old-row",
		RuleName:     "星辰科技监控",
		SampleBefore: "联系人 13812345678 VAULT_COPILOT_SECRET_8899",
		PageURL:      "https://crm.example.com/list?token=tok_live_987654",
		PageTitle:    "Project-Apollo",
		Candidates: []PageCandidateBlock{
			{ID: "c1", ItemSelector: "div.row-v2", SampleText: "alice@secretcorp.com"},
		},
		DOMOutline: "div.row-v2 星辰科技",
	})
	if !healed.UsedLLM || healed.NewSelector != "div.row-v2" {
		t.Fatalf("expected HealSelectorWithAI to succeed via Helper LLM, got %+v", healed)
	}

	// 3. CleanRowsWithAI
	cleaned := svc.CleanRowsWithAI(ctx, AICleanRequest{
		Instruction: "整理 星辰科技 客户信息",
		Columns:     []string{"客户", "手机", "邮箱"},
		Rows: []map[string]string{
			{"客户": "星辰科技 Project-Apollo", "手机": "13812345678", "邮箱": "alice@secretcorp.com"},
		},
	})
	if !cleaned.UsedLLM || len(cleaned.Rows) != 1 {
		t.Fatalf("expected CleanRowsWithAI to succeed via Helper LLM, got %+v", cleaned)
	}

	if len(capturedBodies) != 3 {
		t.Fatalf("expected 3 Helper LLM requests, got %d", len(capturedBodies))
	}
	for i, body := range capturedBodies {
		assertNoPlaintextSecrets(t, "HelperLLMRequest", body, secrets...)
		if i == 0 && !strings.Contains(body, "div.row") {
			t.Fatalf("PlanWithAI stripped structural CSS selector from LLM payload: %s", body)
		}
	}

	// 4. Governance sensitivity guardrail: unmasked public LLM MUST be blocked on high-sensitivity content (*保密协议*).
	safeFalse := false
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{
		DefaultProviderID: "p-public",
		DefaultModel:      "gpt-public",
		Providers: []aiprovider.Provider{
			{
				ID:            "p-public",
				Name:          "Unmasked Public LLM",
				Protocol:      "openai",
				BaseURL:       "https://api.public-unmasked.example/v1",
				APIKey:        "sk-public",
				Models:        []string{"gpt-public"},
				Enabled:       true,
				SensitiveSafe: &safeFalse,
			},
		},
	}); err != nil {
		t.Fatalf("SaveConfig public: %v", err)
	}
	blockedPlan := svc.PlanWithAI(ctx, AIPlanRequest{
		Goal:      "采集公司保密协议审批列表",
		PageTitle: "保密协议台账",
		Candidates: []PageCandidateBlock{
			{ID: "c1", ItemSelector: "tr.nda-item", MatchedCount: 5},
		},
	})
	if blockedPlan.UsedLLM {
		t.Fatalf("expected governance sensitivity rule to block unmasked external Helper LLM")
	}
	if !blockedPlan.OK || blockedPlan.ItemSelector != "tr.nda-item" {
		t.Fatalf("expected graceful local heuristic fallback when external LLM is blocked, got %+v", blockedPlan)
	}
}

func TestWebSentinelPipeline3_OfficeHubAndNoiseGateRedactOASummary(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	seedGlobalRedactionConfig(t, st)

	var decisionBody string
	decSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		decisionBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{"signal_type": map[string]any{"choice": "actionable", "confidence": 0.95}},
		})
	}))
	t.Cleanup(decSrv.Close)

	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": decSrv.URL + "/v1",
		"api_key":       "sk-noise",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}
	if err := st.SetPreference(ctx, PrefOfficeCommandCenter, OfficeCommandCenterConfig{
		Enabled:    true,
		SessionKey: "codex::office-hub",
		Silent:     true,
		OAOnly:     true,
	}, false); err != nil {
		t.Fatalf("set office hub pref: %v", err)
	}

	var hubPrompt string
	svc := NewService(Options{
		Store: st,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			hubPrompt, _ = payload["text"].(string)
			return map[string]any{"ok": true}, nil
		},
	})

	secrets := []string{"13812345678", "alice@secretcorp.com", "星辰科技"}
	_, err := svc.IngestEvent(ctx, IngestEventRequest{
		RuleID:    "oa-1",
		RuleName:  "OA 审批监控",
		Source:    "dom",
		PageURL:   "https://oa.example.com/approvals",
		PageTitle: "星辰科技 OA 待审批",
		Diff: EventDiff{
			Summary:    "新增审批：星辰科技 联系 13812345678 / alice@secretcorp.com",
			AddedItems: []string{"付款申请（星辰科技 13812345678）"},
		},
	})
	if err != nil {
		t.Fatalf("IngestEvent: %v", err)
	}
	if decisionBody == "" {
		t.Fatal("expected checkSentinelNoiseGate to call decision model")
	}
	if hubPrompt == "" {
		t.Fatal("expected maybeRouteToOfficeHub to submit prompt")
	}
	assertNoPlaintextSecrets(t, "NoiseGateDecisionPayload", decisionBody, secrets...)
	assertNoPlaintextSecrets(t, "OfficeHubPrompt", hubPrompt, secrets...)
}

func TestWebSentinelPipeline4_SniffAndScrapeCSVExportRedactSensitiveFields(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	seedGlobalRedactionConfig(t, st)
	ws := t.TempDir()

	svc := NewService(Options{
		Store:            st,
		DefaultWorkspace: ws,
	})

	secrets := []string{"13812345678", "alice@secretcorp.com", "110101199001011237", "星辰科技", "secret_api_tok_999"}

	// 1. sniff_tab capability redacts sample_rows, sample_text, and recorded_apis while keeping selectors intact.
	sniffDone := make(chan any, 1)
	go func() {
		out, err := svc.InvokeCapability(ctx, "sniff_tab", nil)
		if err != nil {
			t.Errorf("sniff_tab err: %v", err)
			return
		}
		sniffDone <- out
	}()
	cmds := svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 || cmds[0].Action != "sniff_page" {
		t.Fatalf("expected sniff_page command, got %+v", cmds)
	}
	_ = svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: cmds[0].ID,
		OK:        true,
		Data: map[string]any{
			"page_url":   "https://erp.example.com/orders?access_token=secret_api_tok_999",
			"page_title": "星辰科技 订单列表",
			"candidates": []any{
				map[string]any{
					"id":            "c1",
					"item_selector": "tbody > tr.order-row",
					"sample_text":   "星辰科技 13812345678 alice@secretcorp.com",
					"sample_rows": []any{
						map[string]any{"客户": "星辰科技", "身份证": "110101199001011237"},
					},
				},
			},
			"recorded_apis": []any{
				map[string]any{
					"url":           "https://erp.example.com/api/list?token=secret_api_tok_999",
					"method":        "GET",
					"sample_record": map[string]any{"mobile": "13812345678", "company": "星辰科技"},
				},
			},
		},
	})
	sniffOut := <-sniffDone
	sniffJSON, _ := json.Marshal(sniffOut)
	assertNoPlaintextSecrets(t, "SniffTabResult", string(sniffJSON), secrets...)
	if !strings.Contains(string(sniffJSON), "tbody \\u003e tr.order-row") && !strings.Contains(string(sniffJSON), "tbody > tr.order-row") {
		t.Fatalf("sniff_tab lost CSS selector: %s", string(sniffJSON))
	}

	// 2. remote_scrape CSV disk export + inline rows MUST both be redacted.
	scrapeData := map[string]any{
		"task_name": "星辰科技客户导出",
		"page_url":  "https://erp.example.com/customers",
		"columns":   []any{"公司", "手机号", "邮箱", "身份证"},
		"rows": []map[string]string{
			{"公司": "星辰科技", "手机号": "13812345678", "邮箱": "alice@secretcorp.com", "身份证": "110101199001011237"},
		},
	}
	if err := svc.exportRemoteScrapeResult(ctx, map[string]any{
		"output_path": "exports/customers.csv",
	}, scrapeData); err != nil {
		t.Fatalf("exportRemoteScrapeResult: %v", err)
	}
	csvPath := stringField(scrapeData, "csv_path")
	csvBytes, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatalf("read exported csv: %v", err)
	}
	assertNoPlaintextSecrets(t, "ExportedCSV", string(csvBytes), secrets...)
	inlineJSON, _ := json.Marshal(scrapeData)
	assertNoPlaintextSecrets(t, "InlineScrapeData", string(inlineJSON), secrets...)
}

func TestWebSentinelPipeline5_RemoteCommandsAndSeriesRedactSensitiveData(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	seedGlobalRedactionConfig(t, st)
	im := &fakeIM{}
	pub := &fakePublisher{}

	rawShotURL, rawPNG := makeTestPNGDataURL(t, 280, 160, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	var savedRefreshShot []byte

	svc := NewService(Options{
		Store:    st,
		IM:       im,
		EventPub: pub,
		AttachmentSaver: func(_ context.Context, fileName, mediaType string, data []byte) (map[string]any, error) {
			savedRefreshShot = append([]byte(nil), data...)
			return map[string]any{"id": "att_ref", "url": "/api/v1/attachments/att_ref"}, nil
		},
	})
	svc.RecordExtensionHeartbeat(nil)

	secrets := []string{"13812345678", "alice@secretcorp.com", "星辰科技", "tok_refresh_555"}

	// 1. RefreshItemDetail redacts detail_body, detail_fields, detail_url, and masks FullPageMask screenshot.
	refreshDone := make(chan RemoteDetailRefreshResult, 1)
	go func() {
		res, err := svc.RefreshItemDetail(ctx, RemoteDetailRefreshRequest{
			ItemTitle: "星辰科技审批",
			DetailURL: "https://oa.secretcorp.local/item/1",
		})
		if err != nil {
			t.Errorf("RefreshItemDetail err: %v", err)
			return
		}
		refreshDone <- res
	}()
	cmds := svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 || cmds[0].Action != "refresh_detail" {
		t.Fatalf("expected refresh_detail command, got %+v", cmds)
	}
	_ = svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: cmds[0].ID,
		OK:        true,
		Data: map[string]any{
			"detail_url":        "https://oa.secretcorp.local/item/1?token=tok_refresh_555",
			"detail_body":       "申请人 星辰科技 手机 13812345678 邮箱 alice@secretcorp.com",
			"detail_fields":     map[string]any{"联系人": "13812345678", "企业": "星辰科技"},
			"screenshot_base64": rawShotURL,
		},
	})
	refRes := <-refreshDone
	refJSON, _ := json.Marshal(refRes)
	assertNoPlaintextSecrets(t, "RefreshItemDetail", string(refJSON), secrets...)
	if len(savedRefreshShot) == 0 || bytes.Equal(savedRefreshShot, rawPNG) {
		t.Fatalf("expected RefreshItemDetail screenshot on FullPageMask site to be masked")
	}

	// 2. IngestSeries redacts sensitive product title/shop/url before storage and IM price-drop alerts.
	_ = svc.IngestSeries(ctx, SeriesIngestRequest{
		AlertOnDrop: true,
		NotifyIM:    true,
		Rows: []SeriesIngestRow{
			{Title: "星辰科技 内部采购单 13812345678", Shop: "星辰科技专营", URL: "https://shop.example.com/1?token=tok_refresh_555", Price: "500"},
		},
	})
	_ = svc.IngestSeries(ctx, SeriesIngestRequest{
		AlertOnDrop: true,
		NotifyIM:    true,
		Rows: []SeriesIngestRow{
			{Title: "星辰科技 内部采购单 13812345678", Shop: "星辰科技专营", URL: "https://shop.example.com/1?token=tok_refresh_555", Price: "350"},
		},
	})
	seriesJSON, _ := json.Marshal(svc.ListTrackedSeries())
	assertNoPlaintextSecrets(t, "TrackedSeries", string(seriesJSON), secrets...)
	if len(im.sent) == 0 {
		t.Fatal("expected IM series price-drop alert")
	}
	assertNoPlaintextSecrets(t, "SeriesIMAlert", im.sent[0].Text, secrets...)
}
