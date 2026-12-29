package websentinel

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

type fakePublisher struct {
	events []struct {
		typ  string
		data map[string]any
	}
}

func (f *fakePublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	f.events = append(f.events, struct {
		typ  string
		data map[string]any
	}{typ: eventType, data: data})
	return nil
}

type fakeIM struct {
	sent []imbridge.SendRequest
}

func (f *fakeIM) Send(_ context.Context, req imbridge.SendRequest) (*imbridge.SendResult, error) {
	f.sent = append(f.sent, req)
	ch := req.Channel
	if ch == "" {
		ch = "wechat"
	}
	return &imbridge.SendResult{
		OK:   true,
		Kind: req.Kind,
		Deliveries: []imbridge.ChannelDeliveryResult{
			{Channel: ch, Kind: req.Kind, OK: true},
		},
	}, nil
}

func (f *fakeIM) ShareTargets(_ context.Context) []imbridge.ShareTarget {
	return []imbridge.ShareTarget{
		{Channel: "wechat", Label: "微信", Ready: true, State: "connected"},
	}
}

type fakeBots struct {
	dispatched []struct {
		bot, prompt, title string
	}
}

func (f *fakeBots) ListBots(_ context.Context) ([]BotTarget, error) {
	return []BotTarget{{ID: "bot-oa", Name: "OA 审批助手"}}, nil
}

func (f *fakeBots) DispatchBot(_ context.Context, bot, prompt, title string) (*BotDispatchResult, error) {
	f.dispatched = append(f.dispatched, struct{ bot, prompt, title string }{bot, prompt, title})
	return &BotDispatchResult{
		BotID:      "bot-oa",
		BotName:    "OA 审批助手",
		AgentID:    "antigravity",
		SessionID:  "sess-bot-1",
		SessionKey: "antigravity::sess-bot-1",
	}, nil
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "astrorder.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestTokenAuthAndScopedCORS(t *testing.T) {
	st := openTestStore(t)
	svc := NewService(Options{Store: st})

	token, meta, err := svc.EnsureToken(context.Background())
	if err != nil {
		t.Fatalf("EnsureToken failed: %v", err)
	}
	if !strings.HasPrefix(token, "wsnt_") || meta.Preview == "" {
		t.Fatalf("unexpected token/meta: %q / %+v", token, meta)
	}

	// 1. Disallowed web origin MUST be rejected (403)
	reqEvil := httptest.NewRequest(http.MethodGet, BridgePrefix+"/ping", nil)
	reqEvil.Header.Set("Origin", "https://evil.example.com")
	reqEvil.Header.Set("Authorization", "Bearer "+token)
	recEvil := httptest.NewRecorder()
	svc.ServeBridge(recEvil, reqEvil)
	if recEvil.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for web origin, got %d", recEvil.Code)
	}

	// 2. Preflight for chrome-extension:// MUST succeed (204) with CORS headers
	reqOpt := httptest.NewRequest(http.MethodOptions, BridgePrefix+"/events", nil)
	reqOpt.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	recOpt := httptest.NewRecorder()
	svc.ServeBridge(recOpt, reqOpt)
	if recOpt.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for extension OPTIONS, got %d", recOpt.Code)
	}
	if got := recOpt.Header().Get("Access-Control-Allow-Origin"); got != "chrome-extension://abcdefghijklmnop" {
		t.Fatalf("unexpected ACAO header: %q", got)
	}

	// 3. Invalid token MUST return 401
	reqBad := httptest.NewRequest(http.MethodGet, BridgePrefix+"/ping", nil)
	reqBad.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqBad.Header.Set("Authorization", "Bearer wsnt_wrong")
	recBad := httptest.NewRecorder()
	svc.ServeBridge(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad token, got %d", recBad.Code)
	}

	// 4. Valid token MUST return 200
	reqOK := httptest.NewRequest(http.MethodGet, BridgePrefix+"/ping", nil)
	reqOK.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	reqOK.Header.Set("X-Web-Sentinel-Token", token)
	recOK := httptest.NewRecorder()
	svc.ServeBridge(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid token, got %d: %s", recOK.Code, recOK.Body.String())
	}

	// 5. Rotating token immediately invalidates previous token
	newToken, _, err := svc.RotateToken(context.Background())
	if err != nil {
		t.Fatalf("RotateToken failed: %v", err)
	}
	if newToken == token {
		t.Fatal("expected rotated token to differ")
	}
	if svc.VerifyToken(token) {
		t.Fatal("old token must fail verification after rotation")
	}
	if !svc.VerifyToken(newToken) {
		t.Fatal("new token must pass verification")
	}
}

func TestIngestEventRunsAllActions(t *testing.T) {
	st := openTestStore(t)
	pub := &fakePublisher{}
	im := &fakeIM{}
	bots := &fakeBots{}
	var submittedPayload map[string]any
	var savedScreenshotName string

	svc := NewService(Options{
		Store:    st,
		EventPub: pub,
		IM:       im,
		BotDispatcher: bots,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			submittedPayload = payload
			return map[string]any{"ok": true}, nil
		},
		AttachmentSaver: func(_ context.Context, fileName, mediaType string, data []byte) (map[string]any, error) {
			savedScreenshotName = fileName
			return map[string]any{"id": "att_shot_1", "url": "/api/v1/attachments/att_shot_1"}, nil
		},
		TodoCreator: func(ctx context.Context, item settingsapi.OfficeTodoItem) (settingsapi.OfficeTodoItem, error) {
			return settingsapi.CreateTodo(ctx, st, item)
		},
	})

	token, _, err := svc.EnsureToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	shotB64 := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4})
	beforeVal := 1.0
	afterVal := 2.0
	deltaVal := 1.0
	body, _ := json.Marshal(IngestEventRequest{
		RuleID:           "rule-oa",
		RuleName:         "公司OA审批",
		Source:           "dom",
		PageURL:          "https://oa.corp.local/approvals",
		PageTitle:        "待我审批",
		ScreenshotBase64: shotB64,
		Fields:           map[string]string{"applicant": "李四", "amount": "5800元"},
		Diff: EventDiff{
			AddedItems:    []string{"李四提交了采购申请（5800元）"},
			NumericBefore: &beforeVal,
			NumericAfter:  &afterVal,
			NumericDelta:  &deltaVal,
			Summary:       "新增 1 条 OA 审批",
		},
		Actions: ActionSpec{
			Agent: &AgentActionSpec{
				Enabled:          true,
				Mode:             "existing",
				SessionKey:       "antigravity::sess-1",
				PromptTemplate:   "OA新单：{{fields.applicant}} 申请 {{fields.amount}}，变化：{{diff.delta}}，链接：{{page.url}}",
				AttachScreenshot: true,
			},
			Todo: &TodoActionSpec{
				Enabled:       true,
				TitleTemplate: "审批 {{fields.applicant}} 采购单（{{fields.amount}}）",
				Priority:      "high",
				DueToday:      true,
			},
			DynamicIsland: &DynamicIslandActionSpec{
				Enabled: true,
				Kind:    "approval_pending",
			},
			IM: &IMActionSpec{
				Enabled:        true,
				Channel:        "wechat",
				SendScreenshot: true,
			},
		},
	})

	req := httptest.NewRequest(http.MethodPost, BridgePrefix+"/events", bytes.NewReader(body))
	req.Header.Set("Origin", "chrome-extension://xyz")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	svc.ServeBridge(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if savedScreenshotName == "" {
		t.Fatal("expected screenshot attachment to be saved")
	}
	if submittedPayload == nil {
		t.Fatal("expected SessionSubmit to be invoked")
	}
	gotText, _ := submittedPayload["text"].(string)
	if !strings.Contains(gotText, "李四") || !strings.Contains(gotText, "5800元") || !strings.Contains(gotText, "https://oa.corp.local/approvals") {
		t.Fatalf("unexpected rendered prompt: %q", gotText)
	}
	if atts, ok := submittedPayload["attachment_ids"].([]any); !ok || len(atts) != 1 || atts[0] != "att_shot_1" {
		t.Fatalf("expected attachment_ids=[att_shot_1], got %#v", submittedPayload["attachment_ids"])
	}

	// Verify IM received both text AND image
	if len(im.sent) != 2 || im.sent[0].Kind != imbridge.SendKindText || im.sent[1].Kind != imbridge.SendKindImage {
		t.Fatalf("expected text+image IM calls, got %+v", im.sent)
	}

	// Verify EventHub received todos.changed, notification.created, web_sentinel.event
	seenTypes := map[string]bool{}
	for _, ev := range pub.events {
		seenTypes[ev.typ] = true
	}
	for _, want := range []string{"todos.changed", "notification.created", "web_sentinel.event"} {
		if !seenTypes[want] {
			t.Fatalf("expected published event %q, got %v", want, seenTypes)
		}
	}

	// Verify persisted todo exists in store
	pref, err := st.GetPreference(context.Background(), "office:todos")
	if err != nil || !pref.Exists {
		t.Fatalf("expected office:todos preference to be saved, err=%v", err)
	}

	// Verify overview reflects stats
	ov := svc.Overview(context.Background())
	if ov.Stats.TotalEvents != 1 || ov.Stats.AgentRuns != 1 || ov.Stats.TodosCreated != 1 || ov.Stats.IMPushes != 1 {
		t.Fatalf("unexpected stats: %+v", ov.Stats)
	}

	// Verify Dynamic Island notification without Agent action deep-links directly to captured events tab
	pub2 := &fakePublisher{}
	svc2 := NewService(Options{Store: st, EventPub: pub2, ServerURL: "http://127.0.0.1:30001"})
	ev2, err := svc2.IngestEvent(context.Background(), IngestEventRequest{
		RuleName: "OA审批",
		Source:   "dom",
		Actions: ActionSpec{
			DynamicIsland: &DynamicIslandActionSpec{Enabled: true},
		},
	})
	if err != nil {
		t.Fatalf("IngestEvent failed: %v", err)
	}
	var gotTargetPath string
	for _, ev := range pub2.events {
		if ev.typ == "notification.created" {
			gotTargetPath, _ = ev.data["target_path"].(string)
		}
	}
	wantPath := "/web-sentinel?tab=events&event=" + ev2.ID
	if gotTargetPath != wantPath {
		t.Fatalf("expected notification target_path %q, got %q", wantPath, gotTargetPath)
	}
	if ov2 := svc2.Overview(context.Background()); ov2.ServerURL != "http://127.0.0.1:30001" {
		t.Fatalf("expected overview server_url, got %q", ov2.ServerURL)
	}
}

func TestBuildExtensionZip(t *testing.T) {
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "manifest.json"), []byte(`{"manifest_version":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{ExtensionDistDir: dist})
	z, err := svc.BuildExtensionZip()
	if err != nil {
		t.Fatalf("BuildExtensionZip failed: %v", err)
	}
	if len(z) < 30 || z[0] != 'P' || z[1] != 'K' {
		t.Fatalf("expected valid zip header, got %d bytes", len(z))
	}
}

func TestAICopilotHeuristicAndClean(t *testing.T) {
	st := openTestStore(t)
	svc := NewService(Options{Store: st})

	plan := svc.PlanWithAI(context.Background(), AIPlanRequest{
		Goal:      "帮我把前3页商品价格和标题抓下来比价",
		PageURL:   "https://shop.example.com/search?q=mouse",
		PageTitle: "无线鼠标搜索",
		Candidates: []PageCandidateBlock{
			{
				ID:           "c1",
				Kind:         "product_grid",
				ItemSelector: "div.product-card",
				MatchedCount: 40,
				DetectedFields: []map[string]string{
					{"name": "商品标题", "selector": ".title", "extractType": "text"},
					{"name": "价格", "selector": ".price", "extractType": "price"},
				},
			},
		},
		NextButtons: []PageNextButton{{Selector: "a.next-page", Text: "下一页", Disabled: false}},
	})
	if !plan.OK || plan.Intent != "scrape" || plan.MaxPages != 3 || plan.ItemSelector != "div.product-card" || plan.NextPageSelector != "a.next-page" || !plan.PreScrollPage {
		t.Fatalf("unexpected heuristic AI plan: %+v", plan)
	}

	cleaned := svc.CleanRowsWithAI(context.Background(), AICleanRequest{
		Instruction: "拆出规格与颜色",
		Columns:     []string{"商品标题", "价格"},
		Rows: []map[string]string{
			{"商品标题": "【百亿补贴】旗舰无线鼠标 黑色 100g 1000Hz", "价格": "299"},
		},
	})
	if !cleaned.OK || len(cleaned.Rows) != 1 || cleaned.Rows[0]["颜色"] != "黑色" || cleaned.Rows[0]["卖点标签"] != "百亿补贴" {
		t.Fatalf("unexpected cleaned rows: %+v", cleaned)
	}

	// Detail drill-down auto-planning: OA list without real href -> click_row; product list with href -> tab
	oaPlan := svc.PlanWithAI(context.Background(), AIPlanRequest{
		Goal:      "抓取待办列表并进入详情页抓审批详情",
		Intent:    "scrape",
		PageTitle: "OA 门户中心",
		Candidates: []PageCandidateBlock{
			{
				ID:           "cand_1",
				Kind:         "list",
				ItemSelector: "div.todo-row",
				MatchedCount: 7,
				HasRealLinks: false,
				DetectedFields: []map[string]string{
					{"name": "标题", "selector": "span.title", "extract_type": "text"},
				},
			},
		},
	})
	if oaPlan.DetailEnrich == nil || !oaPlan.DetailEnrich.Enabled || oaPlan.DetailEnrich.Mode != "click_row" || !oaPlan.DetailEnrich.AutoExtractBody {
		t.Fatalf("expected OA detail plan to enable click_row drill-down, got %+v", oaPlan.DetailEnrich)
	}

	shopPlan := svc.PlanWithAI(context.Background(), AIPlanRequest{
		Goal:      "抓前3页商品并下钻商品详情参数",
		Intent:    "scrape",
		PageTitle: "电商搜索",
		Candidates: []PageCandidateBlock{
			{
				ID:           "cand_1",
				Kind:         "product_grid",
				ItemSelector: "div.product-card",
				MatchedCount: 30,
				HasRealLinks: true,
				DetectedFields: []map[string]string{
					{"name": "商品标题", "selector": "a.title", "extract_type": "text"},
					{"name": "商品链接", "selector": "a.title", "extract_type": "href"},
				},
			},
		},
	})
	if shopPlan.DetailEnrich == nil || !shopPlan.DetailEnrich.Enabled || shopPlan.DetailEnrich.Mode != "tab" || shopPlan.DetailEnrich.LinkColumn != "商品链接" {
		t.Fatalf("expected shop detail plan to enable tab drill-down via 商品链接, got %+v", shopPlan.DetailEnrich)
	}

	drawerPlan := svc.PlanWithAI(context.Background(), AIPlanRequest{
		Goal:      "采集这个商品列表，点每个商品的查看详情弹开抽屉，获取抽屉里的流量明细表格",
		Intent:    "scrape",
		PageTitle: "商品流量 · 欧区",
		Candidates: []PageCandidateBlock{
			{
				ID:           "cand_1",
				Kind:         "table",
				ItemSelector: "tbody tr",
				MatchedCount: 10,
				HasRealLinks: false,
				DetectedFields: []map[string]string{
					{"name": "商品信息", "selector": "td:nth-child(2)", "extract_type": "text"},
				},
			},
		},
	})
	if drawerPlan.DetailEnrich == nil || !drawerPlan.DetailEnrich.Enabled || drawerPlan.DetailEnrich.Mode != "click_row" ||
		drawerPlan.DetailEnrich.ClickTargetText != "查看详情" ||
		drawerPlan.DetailEnrich.DetailTable == nil || !drawerPlan.DetailEnrich.DetailTable.Enabled || !drawerPlan.DetailEnrich.DetailTable.ExpandRows {
		t.Fatalf("expected drawer table plan to enable click_row + detail_table expand, got %+v", drawerPlan.DetailEnrich)
	}
	if drawerPlan.DeliverFormat != "csv" {
		t.Fatalf("expected drawer table plan deliver_format=csv, got %q", drawerPlan.DeliverFormat)
	}
}

func TestRemoteCommandRoundTripAndSeriesPriceDrop(t *testing.T) {
	st := openTestStore(t)
	pub := &fakePublisher{}
	im := &fakeIM{}
	svc := NewService(Options{Store: st, EventPub: pub, IM: im})

	// 1. Remote command broker round-trip (Agent -> Poll -> Complete)
	doneCh := make(chan RemoteCommandResult, 1)
	go func() {
		res, err := svc.DispatchRemoteCommand(context.Background(), "run_scrape", map[string]any{"goal": "前2页"}, 5*time.Second)
		if err == nil {
			doneCh <- res
		}
	}()
	cmds := svc.PollCommands(context.Background(), 2*time.Second)
	if len(cmds) != 1 || cmds[0].Action != "run_scrape" {
		t.Fatalf("expected 1 polled command, got %+v", cmds)
	}
	if err := svc.CompleteRemoteCommand(RemoteCommandResult{
		CommandID: cmds[0].ID,
		OK:        true,
		Data:      map[string]any{"rows": 12},
	}); err != nil {
		t.Fatalf("CompleteRemoteCommand failed: %v", err)
	}
	res := <-doneCh
	if !res.OK || res.Data["rows"] != 12 {
		t.Fatalf("unexpected remote command result: %+v", res)
	}

	// 2. Price time-series ingestion & all-time-low alert
	r1 := svc.IngestSeries(context.Background(), SeriesIngestRequest{
		AlertOnDrop: true,
		NotifyIM:    true,
		Rows: []SeriesIngestRow{
			{Title: "机械键盘 K8", URL: "https://shop.example.com/item/100", Price: "399.00", Shop: "自营店"},
		},
	})
	if r1.Ingested != 1 || len(r1.Alerts) != 0 {
		t.Fatalf("unexpected first series ingest: %+v", r1)
	}
	r2 := svc.IngestSeries(context.Background(), SeriesIngestRequest{
		AlertOnDrop: true,
		NotifyIM:    true,
		Rows: []SeriesIngestRow{
			{Title: "机械键盘 K8", URL: "https://shop.example.com/item/100", Price: "329.00", Shop: "自营店"},
		},
	})
	if r2.Ingested != 1 || len(r2.Alerts) != 1 || r2.Alerts[0].Kind != "all_time_low" {
		t.Fatalf("expected all_time_low alert on price drop, got %+v", r2)
	}
	if len(im.sent) == 0 {
		t.Fatal("expected IM price-drop notification to be sent")
	}
	items := svc.ListTrackedSeries()
	if len(items) != 1 || len(items[0].Points) != 2 || !items[0].IsAllTimeLow {
		t.Fatalf("unexpected tracked series: %+v", items)
	}
}

type failingIM struct {
	result *imbridge.SendResult
	sent   []imbridge.SendRequest
}

func (f *failingIM) Send(_ context.Context, req imbridge.SendRequest) (*imbridge.SendResult, error) {
	f.sent = append(f.sent, req)
	return f.result, nil
}

func (f *failingIM) ShareTargets(_ context.Context) []imbridge.ShareTarget {
	return []imbridge.ShareTarget{{Channel: "wechat", Label: "微信", Ready: true, State: "connected"}}
}

func TestIMActionReportsQueuedOrRejectedDeliveryAccurately(t *testing.T) {
	st := openTestStore(t)

	// Case 1: WeChat context_token expired -> imbridge returns (res{OK:false, Queued:true}, nil)
	queuedIM := &failingIM{
		result: &imbridge.SendResult{
			OK:     false,
			Queued: true,
			Deliveries: []imbridge.ChannelDeliveryResult{
				{Channel: "wechat", OK: false, Queued: true, NeedsWeChatPing: true, Error: "context expired"},
			},
		},
	}
	svc1 := NewService(Options{Store: st, IM: queuedIM})
	rec1, err := svc1.IngestEvent(context.Background(), IngestEventRequest{
		RuleName: "待审批新增",
		Source:   "scheduled",
		Diff:     EventDiff{Summary: "新增 1 项"},
		Actions: ActionSpec{
			IM: &IMActionSpec{Enabled: true, Channel: "wechat"},
		},
	})
	if err != nil {
		t.Fatalf("IngestEvent failed: %v", err)
	}
	if len(rec1.Actions) != 1 || rec1.Actions[0].Status != "error" || !strings.Contains(rec1.Actions[0].Error, "上下文已过期") {
		t.Fatalf("expected queued WeChat push to report error/ping hint, got %+v", rec1.Actions)
	}

	// Case 2: Hard WeChat API rejection -> must surface exact error, never "已推送到 wechat"
	rejectedIM := &failingIM{
		result: &imbridge.SendResult{
			OK: false,
			Deliveries: []imbridge.ChannelDeliveryResult{
				{Channel: "wechat", OK: false, Error: "wechat sendmessage failed: ret=-1001"},
			},
		},
	}
	svc2 := NewService(Options{Store: st, IM: rejectedIM})
	rec2, err := svc2.IngestEvent(context.Background(), IngestEventRequest{
		RuleName: "待审批新增",
		Source:   "scheduled",
		Diff:     EventDiff{Summary: "新增 1 项"},
		Actions: ActionSpec{
			IM: &IMActionSpec{Enabled: true, Channel: "wechat"},
		},
	})
	if err != nil {
		t.Fatalf("IngestEvent failed: %v", err)
	}
	if len(rec2.Actions) != 1 || rec2.Actions[0].Status != "error" || !strings.Contains(rec2.Actions[0].Error, "ret=-1001") {
		t.Fatalf("expected rejected WeChat push to surface exact error, got %+v", rec2.Actions)
	}
}

func TestDynamicIslandAndSeriesNotificationsAlwaysSkipGlobalIMForward(t *testing.T) {
	st := openTestStore(t)
	pub := &fakePublisher{}
	im := &fakeIM{}
	svc := NewService(Options{Store: st, EventPub: pub, IM: im})

	// 1. Dynamic Island enabled while IM action is explicitly disabled: must NOT leak to global IM Bridge forwarder.
	_, err := svc.IngestEvent(context.Background(), IngestEventRequest{
		RuleName: "待审批接口监听",
		Source:   "xhr",
		Diff:     EventDiff{Summary: "新增 1 项"},
		Actions: ActionSpec{
			DynamicIsland: &DynamicIslandActionSpec{Enabled: true, Kind: "approval_pending"},
			IM:            &IMActionSpec{Enabled: false, Channel: "wechat"},
		},
	})
	if err != nil {
		t.Fatalf("IngestEvent failed: %v", err)
	}
	if len(im.sent) != 0 {
		t.Fatalf("expected zero direct IM sends when IM action disabled, got %+v", im.sent)
	}
	var foundEventNotice bool
	for _, ev := range pub.events {
		if ev.typ != "notification.created" {
			continue
		}
		foundEventNotice = true
		if skip, _ := ev.data["skip_im_forward"].(bool); !skip {
			t.Fatalf("expected skip_im_forward=true on Dynamic Island notification, got %+v", ev.data)
		}
	}
	if !foundEventNotice {
		t.Fatal("expected notification.created event to be published")
	}

	// 2. Price-drop series notification with NotifyIM=false: must also set skip_im_forward=true.
	pub.events = nil
	_ = svc.IngestSeries(context.Background(), SeriesIngestRequest{
		AlertOnDrop: true,
		NotifyIM:    false,
		Rows:        []SeriesIngestRow{{Title: "耳机", URL: "https://shop.example.com/item/200", Price: "299.00"}},
	})
	_ = svc.IngestSeries(context.Background(), SeriesIngestRequest{
		AlertOnDrop: true,
		NotifyIM:    false,
		Rows:        []SeriesIngestRow{{Title: "耳机", URL: "https://shop.example.com/item/200", Price: "199.00"}},
	})
	if len(im.sent) != 0 {
		t.Fatalf("expected zero IM sends when NotifyIM=false, got %+v", im.sent)
	}
	var foundSeriesNotice bool
	for _, ev := range pub.events {
		if ev.typ != "notification.created" {
			continue
		}
		foundSeriesNotice = true
		if skip, _ := ev.data["skip_im_forward"].(bool); !skip {
			t.Fatalf("expected skip_im_forward=true on price-drop notification, got %+v", ev.data)
		}
	}
	if !foundSeriesNotice {
		t.Fatal("expected series notification.created event to be published")
	}
}
