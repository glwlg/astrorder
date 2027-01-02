package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestAsyncQuestionCardVerticalLayoutCustomInputAndSubmit(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu          sync.Mutex
		gotPayloads []api.CommandPayload
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			var p api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			gotPayloads = append(gotPayloads, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        p.ID,
				AgentID:   p.AgentID,
				SessionID: p.SessionID,
				Action:    p.Action,
				State:     "accepted",
				Text:      p.Text,
				TargetID:  "msg-q-1",
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/messages"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "agy-1", Name: "Antigravity", Kind: "agy", Status: "online"}},
		Sessions: []api.Session{{ID: "sess-q-1", AgentID: "agy-1", Title: "发版确认", Status: "idle"}},
	})
	st.SetActiveSession("agy-1", "sess-q-1")

	msg := api.Message{
		ID:        "msg-q-1",
		AgentID:   "agy-1",
		SessionID: "sess-q-1",
		Role:      "assistant",
		Kind:      "message",
		Delivery:  "async",
		Questions: []api.MessageQuestion{
			{
				Title: "本次 GitHub Release 桌面客户端打包策略?",
				Options: []string{
					"(Recommended) 升级发版流水线为 MyGo 主客户端 + 保留经典回退",
					"升级发版流水线为纯 MyGo 客户端",
					"先按现有 Wails 发版脚本直接发布",
				},
			},
			{
				Title: "本次发版版本号?",
				Options: []string{
					"(Recommended) v0.2.0",
					"v0.1.30",
				},
			},
		},
	}
	st.SetMessages("agy-1", "sess-q-1", []api.Message{msg}, "")

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	tt := ui.NewTester(func() {
		c := ui.Current()
		v.bindContexts(c)
		c.SetTheme(theme.UITheme(false))
		ui.ScrollView().Key("aq-test-scroll").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.ColorCanvasBg)).Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(16, 20)).Children(func() {
				ui.Dynamic(func() {
					v.streamRev.Track()
					_ = v.store.MessagesSig().Get()
					_ = v.store.ApprovalsSig().Get()
					p := theme.For(v.store.DarkSig().Get())
					snap := v.snapshot()
					v.renderAsyncQuestionCard(p, snap, msg, false)
				})
			})
		})
	}, 1280, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Verify vertical stacked option rows (NOT side-by-side horizontal pills) & custom inputs present!
	if !tt.HasText("Antigravity 向你提问") || !tt.HasText("自行填写") || !tt.HasText("发送回答") {
		t.Fatalf("missing expected async question card elements; texts=%v", tt.Texts())
	}
	var opt1Y, opt2Y, opt1H, opt1W float32
	for _, n := range tt.AccessAll() {
		if n.Name == "(Recommended) 升级发版流水线为 MyGo 主客户端 + 保留经典回退" {
			opt1Y = n.Bounds.Y
			opt1H = n.Bounds.H
			opt1W = n.Bounds.W
		}
		if n.Name == "升级发版流水线为纯 MyGo 客户端" {
			opt2Y = n.Bounds.Y
		}
	}
	if opt1W == 0 || opt1W > 720 {
		t.Fatalf("expected option row inside max-width 720px card, got width=%.1f", opt1W)
	}
	if opt2Y < opt1Y+opt1H {
		t.Fatalf("expected vertical stacked option rows (opt1Y=%.1f opt1H=%.1f opt2Y=%.1f)", opt1Y, opt1H, opt2Y)
	}

	// 2. Pick radio option for Q1 and type custom answer into Q2 "自行填写"
	if err := tt.Click("(Recommended) 升级发版流水线为 MyGo 主客户端 + 保留经典回退"); err != nil {
		t.Fatalf("click Q1 option 1: %v", err)
	}
	tt.Frame()
	if err := tt.Click("本次发版版本号? 自行填写"); err != nil {
		t.Fatalf("click Q2 custom input: %v", err)
	}
	tt.Type("v0.2.1-custom")
	tt.Frame()

	// 3. Submit and verify CommandPayload + answered "我的回答" receipt
	if err := tt.Click("发送回答"); err != nil {
		t.Fatalf("click 发送回答: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("回答已接收。") && tt.HasText("我的回答") && tt.HasText("v0.2.1-custom") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("回答已接收。") || !tt.HasText("我的回答") || !tt.HasText("v0.2.1-custom") {
		t.Fatalf("expected answered receipt with custom answer; texts=%v", tt.Texts())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gotPayloads) != 1 {
		t.Fatalf("expected 1 POST /api/v1/commands call, got %d", len(gotPayloads))
	}
	got := gotPayloads[0]
	if got.ID != "async-answer:msg-q-1" || got.TargetID == nil || *got.TargetID != "msg-q-1" {
		t.Fatalf("unexpected command metadata: %+v", got)
	}
	if !strings.Contains(got.Text, "MyGo 主客户端") || !strings.Contains(got.Text, "本次发版版本号?\nv0.2.1-custom") {
		t.Fatalf("unexpected combined answer text: %q", got.Text)
	}
}

func TestAsyncQuestionCardMultiSelectAndSyncUserInputCard(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu          sync.Mutex
		gotSyncBody api.RespondUserInputPayload
		syncCalls   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/user-input") {
			var body api.RespondUserInputPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotSyncBody = body
			syncCalls++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"accepted": true, "request_id": body.RequestID})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{})
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "codex-1", Name: "Codex", Kind: "codex", Status: "online"}},
		Sessions: []api.Session{{ID: "sess-ui-1", AgentID: "codex-1", Title: "UserInput 测试", Status: "waiting_approval"}},
	})
	st.SetActiveSession("codex-1", "sess-ui-1")

	multiMsg := api.Message{
		ID:        "msg-multi-1",
		AgentID:   "codex-1",
		SessionID: "sess-ui-1",
		Role:      "assistant",
		Delivery:  "async",
		Questions: []api.MessageQuestion{{
			Title:       "需要包含哪些目标平台?",
			MultiSelect: true,
			Options:     []string{"Windows", "macOS", "Web WASM"},
		}},
	}
	ap := api.Approval{
		ID:        "req-ui-1",
		AgentID:   "codex-1",
		SessionID: "sess-ui-1",
		State:     "pending",
		Data: map[string]any{
			"method": "item/tool/requestUserInput",
			"questions": []any{
				map[string]any{
					"id":       "q_env",
					"question": "选择部署目标环境",
					"isOther":  true,
					"options": []any{
						map[string]any{"label": "Staging", "description": "预发验证集群"},
						map[string]any{"label": "Production", "description": "生产集群"},
					},
				},
			},
		},
	}

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	tt := ui.NewTester(func() {
		c := ui.Current()
		v.bindContexts(c)
		c.SetTheme(theme.UITheme(false))
		ui.ScrollView().Key("ui-multi-scroll").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.ColorCanvasBg)).Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(16, 20), s.Gap(16)).Children(func() {
				ui.Dynamic(func() {
					v.streamRev.Track()
					_ = v.store.MessagesSig().Get()
					_ = v.store.ApprovalsSig().Get()
					p := theme.For(v.store.DarkSig().Get())
					snap := v.snapshot()
					v.renderAsyncQuestionCard(p, snap, multiMsg, false)
					v.renderApprovalCard(p, &snap, ap)
				})
			})
		})
	}, 1100, 960)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Multi-select checkboxes combine multiple options + custom note
	if err := tt.Click("Windows"); err != nil {
		t.Fatalf("click Windows: %v", err)
	}
	if err := tt.Click("macOS"); err != nil {
		t.Fatalf("click macOS: %v", err)
	}
	if err := tt.Click("需要包含哪些目标平台? 自行填写"); err != nil {
		t.Fatalf("click multi custom: %v", err)
	}
	tt.Type("含 iOS")
	tt.Frame()
	form := v.asyncQuestionFormFor("msg-multi-1")
	v.metaMu.RLock()
	gotMulti := strings.Join(form.MultiValues[0], ",") + "|" + form.CustomValues[0]
	v.metaMu.RUnlock()
	if gotMulti != "Windows,macOS|含 iOS" {
		t.Fatalf("unexpected multi-select state: %q", gotMulti)
	}

	// 2. Sync Codex UserInputCard renders option descriptions + 自行填写 + RespondUserInput API!
	if !tt.HasText("Codex 等待你的回答") || !tt.HasText("预发验证集群") || !tt.HasText("跳过") {
		t.Fatalf("expected Codex UserInputCard with option descriptions; texts=%v", tt.Texts())
	}
	if err := tt.Click("Staging"); err != nil {
		t.Fatalf("click Staging: %v", err)
	}
	tt.Frame()
	// Click the second "发送回答" (belongs to sync UserInputCard)
	var syncSubmitBounds ui.Rect
	foundSyncBtn := false
	for _, n := range tt.AccessAll() {
		if n.Name == "发送回答" {
			syncSubmitBounds = n.Bounds
			foundSyncBtn = true
		}
	}
	if !foundSyncBtn {
		t.Fatalf("missing sync 发送回答 button")
	}
	tt.ClickAt(ui.Point{X: syncSubmitBounds.X + syncSubmitBounds.W/2, Y: syncSubmitBounds.Y + syncSubmitBounds.H/2})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		mu.Lock()
		n := syncCalls
		mu.Unlock()
		if n == 1 && tt.HasText("回答已发送，等待 Codex 继续。") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if syncCalls != 1 || gotSyncBody.RequestID != "req-ui-1" || len(gotSyncBody.Answers["q_env"].Answers) != 1 || gotSyncBody.Answers["q_env"].Answers[0] != "Staging" {
		t.Fatalf("unexpected RespondUserInput submission: calls=%d body=%+v", syncCalls, gotSyncBody)
	}
}
