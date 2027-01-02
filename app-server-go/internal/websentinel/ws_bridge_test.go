package websentinel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type syncTestPublisher struct {
	mu     sync.Mutex
	events []publishedTestEvent
	notify chan struct{}
}

type publishedTestEvent struct {
	typ  string
	data map[string]any
}

func newSyncTestPublisher() *syncTestPublisher {
	return &syncTestPublisher{
		notify: make(chan struct{}, 32),
	}
}

func (p *syncTestPublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	cp := make(map[string]any, len(data))
	for k, v := range data {
		cp[k] = v
	}
	p.mu.Lock()
	p.events = append(p.events, publishedTestEvent{typ: eventType, data: cp})
	p.mu.Unlock()
	select {
	case p.notify <- struct{}{}:
	default:
	}
	return nil
}

func (p *syncTestPublisher) snapshot() []publishedTestEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]publishedTestEvent, len(p.events))
	copy(out, p.events)
	return out
}

func newBridgeTestServer(t *testing.T, svc *Service) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeBridge(w, r)
	}))
	t.Cleanup(srv.Close)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + BridgePrefix + "/ws"
	return srv, wsURL
}

func dialWSBridge(t *testing.T, ctx context.Context, wsURL string, headers http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	return websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: headers,
	})
}

func writeWSJSON(t *testing.T, ctx context.Context, conn *websocket.Conn, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal ws frame: %v", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("write ws frame: %v", err)
	}
}

func readWSJSON(t *testing.T, ctx context.Context, conn *websocket.Conn) map[string]any {
	t.Helper()
	_, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read ws frame: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal ws frame %q: %v", string(raw), err)
	}
	return out
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestWSBridgeAuthOriginAndDisabled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	svc := NewService(Options{Store: st})
	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	_, wsURL := newBridgeTestServer(t, svc)

	// 1. Disallowed origin -> HTTP 403 before WS upgrade
	badOriginHeaders := http.Header{"Origin": []string{"https://evil.example.com"}}
	conn, resp, err := dialWSBridge(t, ctx, wsURL, badOriginHeaders)
	if err == nil {
		_ = conn.CloseNow()
		t.Fatal("expected disallowed origin dial to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 for disallowed origin, got resp=%v err=%v", resp, err)
	}

	// 2. Disabled plugin -> HTTP 503 before WS upgrade
	svc.OnEnabledChanged(ctx, false)
	extHeaders := http.Header{"Origin": []string{"chrome-extension://abcdefghijklmnop"}}
	conn, resp, err = dialWSBridge(t, ctx, wsURL, extHeaders)
	if err == nil {
		_ = conn.CloseNow()
		t.Fatal("expected disabled plugin dial to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected HTTP 503 when disabled, got resp=%v err=%v", resp, err)
	}
	svc.OnEnabledChanged(ctx, true)

	// 3. Invalid token in first "hello" frame -> closed with 4401 ("unauthorized")
	connBad, _, err := dialWSBridge(t, ctx, wsURL, extHeaders)
	if err != nil {
		t.Fatalf("dial with extension origin: %v", err)
	}
	writeWSJSON(t, ctx, connBad, map[string]any{
		"type":    "hello",
		"token":   "wsnt_wrong_token",
		"version": "1.0.0",
	})
	_, _, readErr := connBad.Read(ctx)
	_ = connBad.CloseNow()
	if gotCode := websocket.CloseStatus(readErr); gotCode != websocket.StatusCode(4401) {
		t.Fatalf("expected close code 4401 for invalid token, got %v (err=%v)", gotCode, readErr)
	}

	// 4. Wrong first frame type (not "hello") -> closed with 4401
	connWrongType, _, err := dialWSBridge(t, ctx, wsURL, extHeaders)
	if err != nil {
		t.Fatalf("dial for wrong-type check: %v", err)
	}
	writeWSJSON(t, ctx, connWrongType, map[string]any{
		"type":  "ping",
		"token": token,
	})
	_, _, readErr = connWrongType.Read(ctx)
	_ = connWrongType.CloseNow()
	if gotCode := websocket.CloseStatus(readErr); gotCode != websocket.StatusCode(4401) {
		t.Fatalf("expected close code 4401 for non-hello first frame, got %v (err=%v)", gotCode, readErr)
	}

	// 5. Valid "hello" frame -> receives "welcome" and updates online status + tabs
	connOK, _, err := dialWSBridge(t, ctx, wsURL, extHeaders)
	if err != nil {
		t.Fatalf("dial valid extension ws: %v", err)
	}
	defer connOK.CloseNow()

	writeWSJSON(t, ctx, connOK, map[string]any{
		"type":    "hello",
		"token":   token,
		"version": "2.1.0",
		"tabs": []BrowserTabSummary{
			{ID: 7, Title: "OA 待审批", URL: "https://oa.corp.local/todo", Active: true},
		},
	})
	welcome := readWSJSON(t, ctx, connOK)
	if welcome["type"] != "welcome" || welcome["ok"] != true || stringField(welcome, "server_time") == "" {
		t.Fatalf("unexpected welcome frame: %#v", welcome)
	}
	online, lastSeen, tabs := svc.ExtensionStatus()
	if !online || lastSeen == "" || len(tabs) != 1 || tabs[0].ID != 7 {
		t.Fatalf("expected online with 1 tab after hello, got online=%v lastSeen=%q tabs=%+v", online, lastSeen, tabs)
	}
	if ov := svc.Overview(ctx); !ov.ExtensionOnline || ov.ExtensionTransport != "websocket" {
		t.Fatalf("expected Overview transport=websocket, got online=%v transport=%q", ov.ExtensionOnline, ov.ExtensionTransport)
	}

	// 6. Pre-authenticated header token -> immediate "welcome", plus subsequent "hello" updates tabs & replies "welcome"
	preAuthHeaders := http.Header{
		"Origin":               []string{"chrome-extension://abcdefghijklmnop"},
		"X-Web-Sentinel-Token": []string{token},
	}
	connPre, _, err := dialWSBridge(t, ctx, wsURL, preAuthHeaders)
	if err != nil {
		t.Fatalf("dial pre-auth ws: %v", err)
	}
	defer connPre.CloseNow()

	preWelcome := readWSJSON(t, ctx, connPre)
	if preWelcome["type"] != "welcome" || preWelcome["ok"] != true {
		t.Fatalf("expected immediate welcome on pre-auth ws, got %#v", preWelcome)
	}
	writeWSJSON(t, ctx, connPre, map[string]any{
		"type":    "hello",
		"version": "2.2.0",
		"tabs": []BrowserTabSummary{
			{ID: 8, Title: "报销系统", URL: "https://oa.corp.local/expense", Active: true},
		},
	})
	secondWelcome := readWSJSON(t, ctx, connPre)
	if secondWelcome["type"] != "welcome" || secondWelcome["ok"] != true {
		t.Fatalf("expected welcome reply to pre-auth hello, got %#v", secondWelcome)
	}
	_, _, tabs = svc.ExtensionStatus()
	if len(tabs) != 1 || tabs[0].ID != 8 {
		t.Fatalf("expected tabs updated by pre-auth hello, got %+v", tabs)
	}
}

func TestWSBridgePingAndCatalogSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	svc := NewService(Options{Store: st})
	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	_, wsURL := newBridgeTestServer(t, svc)

	conn, _, err := dialWSBridge(t, ctx, wsURL, http.Header{"Origin": []string{"chrome-extension://ext123"}})
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()

	writeWSJSON(t, ctx, conn, map[string]any{"type": "hello", "token": token, "version": "2.0.0"})
	_ = readWSJSON(t, ctx, conn) // welcome

	// Ping updates tab snapshot and returns pong
	writeWSJSON(t, ctx, conn, map[string]any{
		"type": "ping",
		"tabs": []BrowserTabSummary{
			{ID: 11, Title: "审批中心", URL: "https://oa.internal/inbox", Active: true},
			{ID: 12, Title: "控制台", URL: "https://ops.internal/dash", Active: false},
		},
	})
	pong := readWSJSON(t, ctx, conn)
	if pong["type"] != "pong" || stringField(pong, "server_time") == "" {
		t.Fatalf("unexpected pong frame: %#v", pong)
	}
	online, _, tabs := svc.ExtensionStatus()
	if !online || len(tabs) != 2 || tabs[0].ID != 11 || tabs[1].ID != 12 {
		t.Fatalf("expected 2 updated tabs after ping, got online=%v tabs=%+v", online, tabs)
	}
	if ov := svc.Overview(ctx); ov.ExtensionTransport != "websocket" {
		t.Fatalf("expected ExtensionTransport=websocket, got %q", ov.ExtensionTransport)
	}

	// Catalog sync over WS persists rule catalog and replies catalog_ack
	writeWSJSON(t, ctx, conn, map[string]any{
		"type": "catalog",
		"rules": []WatchRuleCatalogEntry{
			{
				ID:          "rule-ws-oa",
				Name:        "WS 同步 OA 规则",
				Enabled:     true,
				TargetURL:   "https://oa.internal/todo",
				CaptureMode: "list",
				Subtypes: []WatchDrilldownProfile{
					{
						ID:   "sub-leave",
						Name: "请假审批",
						Actions: []SentinelActionTemplate{
							{ID: "approve", Label: "同意", Kind: "dom_steps"},
						},
					},
				},
			},
		},
	})
	ack := readWSJSON(t, ctx, conn)
	if ack["type"] != "catalog_ack" || ack["ok"] != true || ack["count"] != float64(1) {
		t.Fatalf("unexpected catalog_ack frame: %#v", ack)
	}

	rules := svc.ListRuleCatalog(ctx)
	if len(rules) != 1 || rules[0].ID != "rule-ws-oa" || len(rules[0].Subtypes) != 1 {
		t.Fatalf("expected persisted WS catalog rule, got %+v", rules)
	}
}

func TestWSBridgeExecuteRemoteActionStreamingProgressAndScreenshot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	pub := newSyncTestPublisher()
	var savedShotMu sync.Mutex
	var savedShotMedia string
	svc := NewService(Options{
		Store:    st,
		EventPub: pub,
		AttachmentSaver: func(_ context.Context, fileName, mediaType string, data []byte) (map[string]any, error) {
			savedShotMu.Lock()
			savedShotMedia = mediaType
			savedShotMu.Unlock()
			return map[string]any{
				"id":  "att_ws_shot_1",
				"url": "/api/v1/attachments/att_ws_shot_1",
			}, nil
		},
	})
	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	_, wsURL := newBridgeTestServer(t, svc)

	conn, _, err := dialWSBridge(t, ctx, wsURL, http.Header{"Origin": []string{"chrome-extension://ext456"}})
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()

	writeWSJSON(t, ctx, conn, map[string]any{"type": "hello", "token": token, "version": "2.0.0"})
	welcome := readWSJSON(t, ctx, conn)
	if welcome["type"] != "welcome" {
		t.Fatalf("expected welcome, got %#v", welcome)
	}

	start := time.Now()
	doneCh := make(chan struct{})
	var actionRes RemoteActionResult
	var actionErr error
	go func() {
		defer close(doneCh)
		actionRes, actionErr = svc.ExecuteRemoteAction(ctx, RemoteActionRequest{
			TicketID:  "pfp_ticket_9001",
			RuleID:    "rule-oa-approvals",
			SubtypeID: "sub-expense",
			ItemID:    "item-9001",
			ItemTitle: "差旅报销单 #9001",
			DetailURL: "https://oa.corp.local/expense/9001",
			Action: SentinelActionTemplate{
				ID:    "approve",
				Label: "同意审批",
				Kind:  "dom_steps",
				Steps: []ActionStep{{Type: "click", Selector: "button.approve"}},
			},
			UserInput: "核对无误，同意",
			Timeout:   5 * time.Second,
		})
	}()

	// Receive instant pushed command over WS
	cmdFrame := readWSJSON(t, ctx, conn)
	if cmdFrame["type"] != "command" {
		t.Fatalf("expected command frame over WS, got %#v", cmdFrame)
	}
	rawCmdBytes, _ := json.Marshal(cmdFrame["command"])
	var cmd RemoteCommand
	if err := json.Unmarshal(rawCmdBytes, &cmd); err != nil {
		t.Fatalf("decode pushed command: %v", err)
	}
	if cmd.ID == "" || cmd.Action != "execute_action" {
		t.Fatalf("unexpected pushed command: %+v", cmd)
	}
	if stringField(cmd.Payload, "ticket_id") != "pfp_ticket_9001" ||
		stringField(cmd.Payload, "rule_id") != "rule-oa-approvals" ||
		stringField(cmd.Payload, "item_id") != "item-9001" {
		t.Fatalf("unexpected command payload: %#v", cmd.Payload)
	}

	// Must NOT also remain in pendingCmds (prevents double-execution on HTTP poll)
	if leaked := svc.PollCommands(ctx, 0); len(leaked) != 0 {
		t.Fatalf("expected WS-pushed command NOT to be left in pendingCmds, got %+v", leaked)
	}

	// Send real-time streaming command_progress frames
	writeWSJSON(t, ctx, conn, map[string]any{
		"type":       "command_progress",
		"command_id": cmd.ID,
		"step":       "open_detail",
		"message":    "正在后台打开审批详情页",
	})
	writeWSJSON(t, ctx, conn, map[string]any{
		"type":       "command_progress",
		"command_id": cmd.ID,
		"step":       "click_submit",
		"message":    "正在填写意见并点击同意",
	})

	waitUntil(t, 2*time.Second, func() bool {
		return len(pub.snapshot()) >= 2
	}, "2 command_progress events published to EventHub")

	events := pub.snapshot()
	if events[0].typ != "web_sentinel.command_progress" ||
		events[0].data["command_id"] != cmd.ID ||
		events[0].data["ticket_id"] != "pfp_ticket_9001" ||
		events[0].data["item_id"] != "item-9001" ||
		events[0].data["rule_id"] != "rule-oa-approvals" ||
		events[0].data["step"] != "open_detail" ||
		events[0].data["message"] != "正在后台打开审批详情页" ||
		stringField(events[0].data, "timestamp") == "" {
		t.Fatalf("unexpected first command_progress event: %+v", events[0])
	}
	if events[1].typ != "web_sentinel.command_progress" ||
		events[1].data["ticket_id"] != "pfp_ticket_9001" ||
		events[1].data["step"] != "click_submit" {
		t.Fatalf("unexpected second command_progress event: %+v", events[1])
	}

	// Send command_result with verification screenshot
	pngB64 := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4})
	writeWSJSON(t, ctx, conn, map[string]any{
		"type":       "command_result",
		"command_id": cmd.ID,
		"ok":         true,
		"data": map[string]any{
			"detail":            "已通过 WS 极速回执完成审批",
			"page_url":          "https://oa.corp.local/expense/9001?status=approved",
			"screenshot_base64": pngB64,
		},
	})

	<-doneCh
	elapsed := time.Since(start)
	if actionErr != nil {
		t.Fatalf("ExecuteRemoteAction error: %v", actionErr)
	}
	if !actionRes.OK ||
		actionRes.Detail != "已通过 WS 极速回执完成审批" ||
		actionRes.PageURL != "https://oa.corp.local/expense/9001?status=approved" ||
		actionRes.ScreenshotURL != "/api/v1/attachments/att_ws_shot_1" ||
		actionRes.AttachmentID != "att_ws_shot_1" {
		t.Fatalf("unexpected ExecuteRemoteAction result: %+v", actionRes)
	}
	savedShotMu.Lock()
	media := savedShotMedia
	savedShotMu.Unlock()
	if media != "image/png" {
		t.Fatalf("expected image/png screenshot saved, got %q", media)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected millisecond WS execution, took %v", elapsed)
	}
}

func TestWSBridgeInstantOfflineDetectionAndHTTPPollFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	svc := NewService(Options{Store: st})
	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	_, wsURL := newBridgeTestServer(t, svc)

	// Connect WS
	conn, _, err := dialWSBridge(t, ctx, wsURL, http.Header{"Origin": []string{"chrome-extension://ext789"}})
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	writeWSJSON(t, ctx, conn, map[string]any{"type": "hello", "token": token})
	_ = readWSJSON(t, ctx, conn) // welcome

	if online, _, _ := svc.ExtensionStatus(); !online || svc.ExtensionTransport() != "websocket" {
		t.Fatalf("expected online websocket transport, got online=%v transport=%q", online, svc.ExtensionTransport())
	}

	// Close WS client -> instant offline detection (no 45s grace wait!)
	_ = conn.Close(websocket.StatusNormalClosure, "bye")
	waitUntil(t, 2*time.Second, func() bool {
		online, _, _ := svc.ExtensionStatus()
		return !online
	}, "instant offline detection after WS disconnect")

	if ov := svc.Overview(ctx); ov.ExtensionOnline || ov.ExtensionTransport != "offline" {
		t.Fatalf("expected offline Overview immediately after WS disconnect, got online=%v transport=%q", ov.ExtensionOnline, ov.ExtensionTransport)
	}

	// New ExecuteRemoteAction immediately sees extension_offline
	offlineRes, err := svc.ExecuteRemoteAction(ctx, RemoteActionRequest{
		RuleID: "rule-1",
		Action: SentinelActionTemplate{ID: "approve", Label: "同意"},
	})
	if err != nil {
		t.Fatalf("ExecuteRemoteAction offline returned err: %v", err)
	}
	if offlineRes.OK || offlineRes.ErrorCode != "extension_offline" {
		t.Fatalf("expected extension_offline immediately after WS close, got %+v", offlineRes)
	}

	// HTTP poll fallback brings status back online with transport="http_poll"
	svc.RecordExtensionHeartbeat([]BrowserTabSummary{{ID: 1, Title: "HTTP Tab", URL: "https://example.com"}})
	if ov := svc.Overview(ctx); !ov.ExtensionOnline || ov.ExtensionTransport != "http_poll" {
		t.Fatalf("expected http_poll transport after HTTP heartbeat fallback, got online=%v transport=%q", ov.ExtensionOnline, ov.ExtensionTransport)
	}
}

func TestWSBridgeFlushesPendingOnConnectAndPrefersLatestClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	svc := NewService(Options{Store: st})
	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	_, wsURL := newBridgeTestServer(t, svc)

	// 1. Queue a command BEFORE any WS client is connected
	pendingDone := make(chan struct{})
	var pendingRes RemoteCommandResult
	var pendingErr error
	go func() {
		defer close(pendingDone)
		pendingRes, pendingErr = svc.DispatchRemoteCommand(ctx, "list_tabs", map[string]any{"source": "pre_queued"}, 5*time.Second)
	}()
	waitUntil(t, 2*time.Second, func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return len(svc.pendingCmds) == 1
	}, "command queued in pendingCmds")

	// Connect client 1 -> must receive "welcome" FIRST, then flushed "command" immediately
	conn1, _, err := dialWSBridge(t, ctx, wsURL, http.Header{"Origin": []string{"chrome-extension://ext-a"}})
	if err != nil {
		t.Fatalf("dial ws client 1: %v", err)
	}
	defer conn1.CloseNow()
	writeWSJSON(t, ctx, conn1, map[string]any{"type": "hello", "token": token})

	f1 := readWSJSON(t, ctx, conn1)
	if f1["type"] != "welcome" {
		t.Fatalf("expected welcome as first frame, got %#v", f1)
	}
	f2 := readWSJSON(t, ctx, conn1)
	if f2["type"] != "command" {
		t.Fatalf("expected flushed pending command after welcome, got %#v", f2)
	}
	cmdMap, _ := f2["command"].(map[string]any)
	cmdID := stringField(cmdMap, "id")
	writeWSJSON(t, ctx, conn1, map[string]any{
		"type":       "command_result",
		"command_id": cmdID,
		"ok":         true,
		"data":       map[string]any{"flushed": true},
	})
	<-pendingDone
	if pendingErr != nil || !pendingRes.OK || pendingRes.Data["flushed"] != true {
		t.Fatalf("unexpected flushed pending result: res=%+v err=%v", pendingRes, pendingErr)
	}

	// 2. Connect client 2 (more recent) -> new commands go to client 2
	conn2, _, err := dialWSBridge(t, ctx, wsURL, http.Header{"Origin": []string{"chrome-extension://ext-b"}})
	if err != nil {
		t.Fatalf("dial ws client 2: %v", err)
	}
	defer conn2.CloseNow()
	writeWSJSON(t, ctx, conn2, map[string]any{"type": "hello", "token": token})
	_ = readWSJSON(t, ctx, conn2) // welcome

	latestDone := make(chan struct{})
	var latestRes RemoteCommandResult
	var latestErr error
	go func() {
		defer close(latestDone)
		latestRes, latestErr = svc.DispatchRemoteCommand(ctx, "sniff_page", map[string]any{"tab_id": 2}, 5*time.Second)
	}()

	pushed := readWSJSON(t, ctx, conn2)
	if pushed["type"] != "command" {
		t.Fatalf("expected latest WS client (conn2) to receive command, got %#v", pushed)
	}
	pushedCmd, _ := pushed["command"].(map[string]any)
	writeWSJSON(t, ctx, conn2, map[string]any{
		"type":       "command_result",
		"command_id": stringField(pushedCmd, "id"),
		"ok":         true,
		"data":       map[string]any{"handled_by": "conn2"},
	})
	<-latestDone
	if latestErr != nil || !latestRes.OK || latestRes.Data["handled_by"] != "conn2" {
		t.Fatalf("unexpected latest client dispatch result: res=%+v err=%v", latestRes, latestErr)
	}

	// Closing conn2 while conn1 is still connected keeps status online
	_ = conn2.Close(websocket.StatusNormalClosure, "bye2")
	waitUntil(t, 2*time.Second, func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return len(svc.wsClients) == 1
	}, "conn2 removed while conn1 stays connected")
	if online, _, _ := svc.ExtensionStatus(); !online || svc.ExtensionTransport() != "websocket" {
		t.Fatalf("expected still online via conn1, got online=%v transport=%q", online, svc.ExtensionTransport())
	}

	// Closing last remaining client (conn1) immediately transitions to offline
	_ = conn1.Close(websocket.StatusNormalClosure, "bye1")
	waitUntil(t, 2*time.Second, func() bool {
		online, _, _ := svc.ExtensionStatus()
		return !online
	}, "instant offline after last WS client disconnects")
}

func TestHTTPCommandsPollSupportsBodyWaitSecAndQueryWait(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	svc := NewService(Options{Store: st})
	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	srv, _ := newBridgeTestServer(t, svc)

	doPoll := func(pathSuffix, body string) (time.Duration, []RemoteCommand) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+BridgePrefix+"/commands/poll"+pathSuffix, strings.NewReader(body))
		if err != nil {
			t.Fatalf("new poll req: %v", err)
		}
		req.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
		req.Header.Set("X-Web-Sentinel-Token", token)
		req.Header.Set("Content-Type", "application/json")
		started := time.Now()
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("do poll req: %v", err)
		}
		defer resp.Body.Close()
		elapsed := time.Since(started)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("poll status=%d, want 200", resp.StatusCode)
		}
		var out struct {
			OK       bool            `json:"ok"`
			Commands []RemoteCommand `json:"commands"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode poll response: %v", err)
		}
		if !out.OK {
			t.Fatalf("expected ok=true in poll response")
		}
		return elapsed, out.Commands
	}

	// 1. Body-only wait_sec=1 must genuinely long-poll (not return in <100ms) and wake on command dispatch.
	type pollRes struct {
		elapsed time.Duration
		cmds    []RemoteCommand
	}
	resCh := make(chan pollRes, 1)
	go func() {
		elapsed, cmds := doPoll("", `{"tabs":[{"id":1,"title":"ERP","url":"https://erp.local"}],"wait_sec":1}`)
		resCh <- pollRes{elapsed: elapsed, cmds: cmds}
	}()

	waitUntil(t, 2*time.Second, func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return len(svc.pollWaiters) == 1
	}, "body wait_sec long-poll waiter registered")

	dispatchDone := make(chan struct{})
	go func() {
		defer close(dispatchDone)
		_, _ = svc.DispatchRemoteCommand(ctx, "list_tabs", nil, 3*time.Second)
	}()

	got := <-resCh
	if len(got.cmds) != 1 || got.cmds[0].Action != "list_tabs" {
		t.Fatalf("expected 1 list_tabs command woken via body wait_sec, got %+v", got.cmds)
	}
	_ = svc.CompleteRemoteCommand(RemoteCommandResult{CommandID: got.cmds[0].ID, OK: true})
	<-dispatchDone

	// 2. Idle body wait_sec=1 blocks ~1s instead of spinning immediately.
	idleElapsed, idleCmds := doPoll("", `{"tabs":[],"wait_sec":1}`)
	if len(idleCmds) != 0 {
		t.Fatalf("expected 0 idle commands, got %+v", idleCmds)
	}
	if idleElapsed < 750*time.Millisecond {
		t.Fatalf("expected body wait_sec=1 to long-poll ~1s, returned too fast in %v", idleElapsed)
	}

	// 3. Query ?wait=1 also long-polls when body omits wait_sec.
	queryElapsed, queryCmds := doPoll("?wait=1", `{"tabs":[]}`)
	if len(queryCmds) != 0 {
		t.Fatalf("expected 0 idle commands on ?wait=1, got %+v", queryCmds)
	}
	if queryElapsed < 750*time.Millisecond {
		t.Fatalf("expected ?wait=1 to long-poll ~1s, returned too fast in %v", queryElapsed)
	}
}

func TestWSBridgeReadTimeoutEvictsZombieClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	svc := NewService(Options{Store: st})
	svc.mu.Lock()
	svc.wsReadTimeout = 180 * time.Millisecond
	svc.wsPingInterval = 5 * time.Second // isolate read-timeout path
	svc.wsPingTimeout = 1 * time.Second
	svc.mu.Unlock()

	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	_, wsURL := newBridgeTestServer(t, svc)
	extHeaders := http.Header{"Origin": []string{"chrome-extension://abcdefghijklmnop"}}

	conn, _, err := dialWSBridge(t, ctx, wsURL, extHeaders)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()

	writeWSJSON(t, ctx, conn, map[string]any{"type": "hello", "token": token})
	_ = readWSJSON(t, ctx, conn) // welcome
	if online, _, _ := svc.ExtensionStatus(); !online {
		t.Fatal("expected online right after hello/welcome")
	}

	// Stay completely silent past wsReadTimeout -> server must evict zombie client and go offline.
	waitUntil(t, 2*time.Second, func() bool {
		svc.mu.Lock()
		n := len(svc.wsClients)
		svc.mu.Unlock()
		online, _, _ := svc.ExtensionStatus()
		return n == 0 && !online
	}, "zombie client evicted after read timeout")
}

func TestWSBridgeServerPingTimeoutEvictsUnresponsiveClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	svc := NewService(Options{Store: st})
	svc.mu.Lock()
	svc.wsReadTimeout = 10 * time.Second
	svc.wsPingInterval = 80 * time.Millisecond
	svc.wsPingTimeout = 120 * time.Millisecond
	svc.mu.Unlock()

	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	_, wsURL := newBridgeTestServer(t, svc)
	extHeaders := http.Header{"Origin": []string{"chrome-extension://abcdefghijklmnop"}}

	conn, _, err := dialWSBridge(t, ctx, wsURL, extHeaders)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()

	writeWSJSON(t, ctx, conn, map[string]any{"type": "hello", "token": token})
	_ = readWSJSON(t, ctx, conn) // welcome

	// Do NOT call conn.Read() on client side -> client never answers server Ping control frames.
	waitUntil(t, 2*time.Second, func() bool {
		svc.mu.Lock()
		n := len(svc.wsClients)
		svc.mu.Unlock()
		online, _, _ := svc.ExtensionStatus()
		return n == 0 && !online
	}, "unresponsive half-open client evicted by server ping timeout")
}

func TestWSBridgeStaleClientPrunedOnDispatchFallsBackToPendingQueue(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st := openTestStore(t)
	svc := NewService(Options{Store: st})
	token, _, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	_, wsURL := newBridgeTestServer(t, svc)
	extHeaders := http.Header{"Origin": []string{"chrome-extension://abcdefghijklmnop"}}

	conn, _, err := dialWSBridge(t, ctx, wsURL, extHeaders)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()

	writeWSJSON(t, ctx, conn, map[string]any{"type": "hello", "token": token})
	_ = readWSJSON(t, ctx, conn)

	// Artificially age client.lastSeen beyond wsDefaultReadTimeout to simulate a stuck socket before timeout fires.
	svc.mu.Lock()
	for c := range svc.wsClients {
		c.lastSeen = time.Now().Add(-2 * time.Minute)
	}
	svc.lastExtensionSeen = time.Now().Add(-2 * time.Minute)
	svc.mu.Unlock()

	if online, _, _ := svc.ExtensionStatus(); online {
		t.Fatal("expected ExtensionStatus to treat stale WS client as offline and prune it")
	}

	// Re-insert a stale client directly to verify DispatchRemoteCommand prunes it and queues for HTTP poll.
	staleClient := &wsBridgeClient{
		connectedAt: time.Now().Add(-2 * time.Minute),
		lastSeen:    time.Now().Add(-2 * time.Minute),
		seq:         999,
	}
	svc.mu.Lock()
	svc.wsClients[staleClient] = struct{}{}
	svc.mu.Unlock()

	done := make(chan struct{})
	var gotRes RemoteCommandResult
	var gotErr error
	go func() {
		defer close(done)
		gotRes, gotErr = svc.DispatchRemoteCommand(ctx, "list_tabs", nil, 3*time.Second)
	}()

	cmds := svc.PollCommands(ctx, 2*time.Second)
	if len(cmds) != 1 || cmds[0].Action != "list_tabs" {
		t.Fatalf("expected stale WS client to be skipped so HTTP PollCommands receives command, got %+v", cmds)
	}
	_ = svc.CompleteRemoteCommand(RemoteCommandResult{CommandID: cmds[0].ID, OK: true, Data: map[string]any{"via": "http"}})
	<-done
	if gotErr != nil || !gotRes.OK || gotRes.Data["via"] != "http" {
		t.Fatalf("unexpected fallback result: res=%+v err=%v", gotRes, gotErr)
	}
}
