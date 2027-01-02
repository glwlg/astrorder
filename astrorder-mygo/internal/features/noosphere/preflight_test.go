package noosphere

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func makePreFlightTester(t *testing.T, st *state.Store, p *Page, w, h float32) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		p.View()
	}, w, h)
	t.Cleanup(func() {
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("unexpected untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("unexpected owned writes: %v", ow)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Errorf("unexpected static effects: %v", se)
		}
		tt.Close()
	})
	return tt
}

func waitPreFlightCond(t *testing.T, st *state.Store, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	ch := make(chan struct{}, 16)
	unsub := st.Subscribe(func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	})
	defer unsub()

	deadline := time.After(4 * time.Second)
	for {
		tt.Frame()
		if cond() {
			return
		}
		select {
		case <-ch:
		case <-time.After(15 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for %s; visible texts=%v", desc, tt.Texts())
		}
	}
}

func sampleWebSentinelPack(id string) api.NoospherePreFlightPack {
	return api.NoospherePreFlightPack{
		ID:                     id,
		RealmID:                "realm_work",
		Source:                 "web_sentinel",
		ConnectorID:            "web_sentinel",
		ConnectorName:          "网页哨兵",
		ResourceID:             "oa-pending",
		ResourceName:           "待审批接口监听",
		SubtypeID:              "sub_oa_change",
		SubtypeName:            "OA-系统（网络）变更",
		SourceURL:              "https://oa.example.internal/workflow/detail?id=3596",
		ReasoningTier:          "fast",
		Status:                 "pending",
		Title:                  "系统（网络）变更-陈巧云-2026-12-29（标题:信创OA系统版本升级）",
		Summary:                "OA版本常规升级",
		RecommendedAction:      "approve",
		RecommendedOptionID:    "approve",
		RecommendedOptionLabel: "同意",
		Recommendation:         "经识海预审（置信度 91%），建议执行「同意」",
		Confidence:             0.91,
		CreatedAt:              "2026-12-29T09:43:00Z",
		DetailFields: map[string]string{
			"申请人":  "陈巧云",
			"影响范围": "三级",
		},
		FormFields: []api.NoosphereFormFieldSpec{
			{
				Key:          "影响范围",
				Label:        "影响范围",
				Kind:         "select",
				Options:      []string{"一级", "二级", "三级"},
				CurrentValue: "三级",
				Required:     true,
			},
		},
		Options: []api.NoosphereDecisionOption{
			{ID: "approve", Label: "同意", Style: "primary", SupportsInput: true, DefaultInput: "同意"},
			{ID: "reject", Label: "退回", Style: "danger"},
			{ID: "ignore", Label: "忽略", Style: "ghost", NoExternalExec: true},
		},
	}
}

func TestPreFlightTimeoutConstantsHaveWebSentinelHeadroom(t *testing.T) {
	if preFlightActTimeout < 90*time.Second {
		t.Fatalf("preFlightActTimeout = %v, want >= 90s to exceed server 55-60s web-sentinel timeout", preFlightActTimeout)
	}
	if preFlightReevaluateTimeout < 90*time.Second {
		t.Fatalf("preFlightReevaluateTimeout = %v, want >= 90s to exceed 45s detail refresh + LLM eval", preFlightReevaluateTimeout)
	}
	if preFlightCreateTimeout < 60*time.Second {
		t.Fatalf("preFlightCreateTimeout = %v, want >= 60s", preFlightCreateTimeout)
	}
}

func TestFormatPreFlightActionError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		isSentinel bool
		wantSub    string
		forbidSub  string
	}{
		{
			name:       "sentinel deadline exceeded",
			err:        context.DeadlineExceeded,
			isSentinel: true,
			wantSub:    "等待浏览器哨兵执行超时",
			forbidSub:  "context deadline exceeded",
		},
		{
			name:       "generic deadline exceeded",
			err:        errors.New(`Post "http://127.0.0.1:30001/api/v1/noosphere/preflight/pfp_1/act": context deadline exceeded`),
			isSentinel: false,
			wantSub:    "执行超时",
			forbidSub:  "context deadline exceeded",
		},
		{
			name:       "client timeout exceeded",
			err:        errors.New(`Post "http://127.0.0.1:30001/...": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`),
			isSentinel: true,
			wantSub:    "等待浏览器哨兵执行超时",
			forbidSub:  "Client.Timeout",
		},
		{
			name:       "api error returns clean detail",
			err:        &api.APIError{Status: 400, Detail: "Chrome 网页哨兵扩展当前离线"},
			isSentinel: true,
			wantSub:    "Chrome 网页哨兵扩展当前离线",
			forbidSub:  "HTTP 400",
		},
		{
			name:       "connection refused",
			err:        errors.New("dial tcp 127.0.0.1:30001: connect: connection refused"),
			isSentinel: true,
			wantSub:    "与星序后端连接中断",
			forbidSub:  "dial tcp",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatPreFlightActionError(tc.err, tc.isSentinel)
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("formatPreFlightActionError(%v, %v) = %q, want substring %q", tc.err, tc.isSentinel, got, tc.wantSub)
			}
			if tc.forbidSub != "" && strings.Contains(got, tc.forbidSub) {
				t.Fatalf("formatPreFlightActionError(%v, %v) = %q, must not expose raw %q", tc.err, tc.isSentinel, got, tc.forbidSub)
			}
		})
	}
}

func TestPreFlightActExceedsDefaultHTTPClientTimeoutAndOmitsNoteForDynamicOption(t *testing.T) {
	var (
		mu         sync.Mutex
		pack       = sampleWebSentinelPack("pfp_3596c642bb1a")
		gotActReqs []api.NoospherePreFlightActRequest
		gotReevals int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/overview":
			mu.Lock()
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:             true,
				ActiveRealmID:  "realm_work",
				Realms:         []api.NoosphereRealm{{ID: "realm_work", Slug: "work", Name: "工作域"}},
				PreFlightPacks: []api.NoospherePreFlightPack{p},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			mu.Lock()
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoospherePreFlightListResponse{
				OK:    true,
				Items: []api.NoospherePreFlightPack{p},
				Total: 1,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/mounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []api.NoosphereToolMount{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/pfp_3596c642bb1a/reevaluate":
			// Simulate slow browser-extension refresh exceeding http.Client.Timeout (80ms).
			time.Sleep(160 * time.Millisecond)
			mu.Lock()
			gotReevals++
			pack.DetailRefreshedAt = "2026-12-29T10:44:00Z"
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pack": p})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/pfp_3596c642bb1a/act":
			var req api.NoospherePreFlightActRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			// Simulate Web Sentinel OA action taking longer than default http.Client.Timeout (80ms here vs 25s in desktop).
			time.Sleep(180 * time.Millisecond)
			mu.Lock()
			gotActReqs = append(gotActReqs, req)
			pack.Status = "approved"
			pack.ChosenOptionID = req.OptionID
			pack.ChosenOptionLabel = "同意"
			pack.FormValues = req.FormValues
			pack.UserInput = req.UserInput
			pack.UserReason = req.UserReason
			pack.ExecutionStatus = "succeeded"
			pack.ExecutionDetail = "已在 OA 提交同意"
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "execution_ok": true, "pack": p})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	// Deliberately configure a short http.Client.Timeout (80ms) to prove ActOnNoospherePreFlight
	// and ReevaluateNoospherePreFlight bypass the short default client timeout cap.
	shortHTTP := &http.Client{Timeout: 80 * time.Millisecond}
	client := api.NewClientWithHTTP(srv.URL, "tok", shortHTTP)
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabPreFlight)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveRealmID = "realm_work"
	})

	page := NewPage(st, client, PageCallbacks{})
	tt := makePreFlightTester(t, st, page, 1280, 960)

	waitPreFlightCond(t, st, tt, "preflight card loaded", func() bool {
		return tt.HasText("系统（网络）变更-陈巧云-2026-12-29（标题:信创OA系统版本升级）") &&
			tt.HasText("三级")
	})

	// 1. Slow 刷新详情 (>80ms http.Client.Timeout) must succeed cleanly.
	if err := tt.Click("刷新详情"); err != nil {
		t.Fatalf("click 刷新详情: %v", err)
	}
	waitPreFlightCond(t, st, tt, "slow refresh_detail succeeded", func() bool {
		mu.Lock()
		reevals := gotReevals
		mu.Unlock()
		page.mu.RLock()
		busy := page.pfBusyByID["pfp_3596c642bb1a"]
		page.mu.RUnlock()
		return reevals == 1 && busy == ""
	})

	// 2. Add optional teaching rationale (user_reason) and click dynamic option "同意 · 推荐".
	page.pfNoteByID["pfp_3596c642bb1a"] = "常规 OA 升级非核心系统可直接同意"
	if err := tt.Click("同意"); err != nil {
		t.Fatalf("click 同意: %v", err)
	}
	waitPreFlightCond(t, st, tt, "slow sentinel act succeeded", func() bool {
		return tt.HasText("执行动作：同意") && tt.HasText("已在 OA 提交同意")
	})

	mu.Lock()
	defer mu.Unlock()
	if len(gotActReqs) != 1 {
		t.Fatalf("expected 1 act request, got %d", len(gotActReqs))
	}
	req := gotActReqs[0]
	if req.OptionID != "approve" {
		t.Fatalf("OptionID = %q, want approve", req.OptionID)
	}
	if req.FormValues["影响范围"] != "三级" {
		t.Fatalf("FormValues = %+v, want 影响范围=三级", req.FormValues)
	}
	if req.UserInput != "同意" {
		t.Fatalf("UserInput = %q, want 同意", req.UserInput)
	}
	if req.UserReason != "常规 OA 升级非核心系统可直接同意" {
		t.Fatalf("UserReason = %q, want teaching rationale", req.UserReason)
	}
	if req.Note != "" {
		t.Fatalf("Note = %q, want empty for dynamic option so teaching rationale is never copied into OA user_input", req.Note)
	}
}

func TestPreFlightActTimeoutShowsFriendlyErrorAndRetryReplaysOriginalRequest(t *testing.T) {
	origActTimeout := preFlightActTimeout
	preFlightActTimeout = 90 * time.Millisecond
	t.Cleanup(func() { preFlightActTimeout = origActTimeout })

	var (
		mu         sync.Mutex
		pack       = sampleWebSentinelPack("pfp_timeout_retry")
		actAttempt int
		actReqs    []api.NoospherePreFlightActRequest
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/overview":
			mu.Lock()
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:             true,
				ActiveRealmID:  "realm_work",
				Realms:         []api.NoosphereRealm{{ID: "realm_work", Slug: "work", Name: "工作域"}},
				PreFlightPacks: []api.NoospherePreFlightPack{p},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			mu.Lock()
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoospherePreFlightListResponse{
				OK:    true,
				Items: []api.NoospherePreFlightPack{p},
				Total: 1,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/mounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []api.NoosphereToolMount{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/pfp_timeout_retry/act":
			var req api.NoospherePreFlightActRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			actAttempt++
			attempt := actAttempt
			actReqs = append(actReqs, req)
			mu.Unlock()
			if attempt == 1 {
				// Hang until client context deadline fires.
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
				return
			}
			// Second attempt (retry) must carry full option_id & form_values since server never saved attempt 1.
			if req.OptionID == "" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": `unsupported preflight action ""`})
				return
			}
			mu.Lock()
			pack.Status = "approved"
			pack.ChosenOptionID = req.OptionID
			pack.ChosenOptionLabel = "同意"
			pack.FormValues = req.FormValues
			pack.ExecutionStatus = "succeeded"
			pack.ExecutionDetail = "重试执行成功"
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "execution_ok": true, "pack": p})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabPreFlight)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveRealmID = "realm_work"
	})

	page := NewPage(st, client, PageCallbacks{})
	tt := makePreFlightTester(t, st, page, 1280, 960)

	waitPreFlightCond(t, st, tt, "card loaded", func() bool {
		return tt.HasText("系统（网络）变更-陈巧云-2026-12-29（标题:信创OA系统版本升级）")
	})

	// 1. First click hits the 90ms timeout -> friendly Chinese guidance, NO raw context deadline exceeded!
	if err := tt.Click("同意"); err != nil {
		t.Fatalf("click 同意: %v", err)
	}
	waitPreFlightCond(t, st, tt, "friendly timeout error rendered", func() bool {
		return tt.HasText("等待浏览器哨兵执行超时") && tt.HasText("一键重试")
	})
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "context deadline exceeded") {
			t.Fatalf("UI should not display raw context deadline exceeded, got %q", txt)
		}
	}
	if !tt.HasText("打开原页手动处理") {
		t.Fatalf("expected 打开原页手动处理 fallback link in failure alert strip")
	}

	// 2. Raise timeout and click 一键重试 -> replays original OptionID + FormValues and succeeds!
	preFlightActTimeout = 5 * time.Second
	if err := tt.Click("一键重试"); err != nil {
		t.Fatalf("click 一键重试: %v", err)
	}
	waitPreFlightCond(t, st, tt, "retry succeeded", func() bool {
		return tt.HasText("执行动作：同意") && tt.HasText("重试执行成功")
	})

	mu.Lock()
	defer mu.Unlock()
	if len(actReqs) != 2 {
		t.Fatalf("expected 2 act requests, got %d", len(actReqs))
	}
	retryReq := actReqs[1]
	if retryReq.RetryOnly {
		t.Fatalf("client-side timeout retry should replay full original request (RetryOnly=false), got %+v", retryReq)
	}
	if retryReq.OptionID != "approve" || retryReq.FormValues["影响范围"] != "三级" {
		t.Fatalf("retry lost original option/form_values: %+v", retryReq)
	}
}

func TestPreFlightActServerExtensionOfflineAndRetryOnlyRecovery(t *testing.T) {
	var (
		mu      sync.Mutex
		pack    = sampleWebSentinelPack("pfp_ext_offline")
		attempt int
		actReqs []api.NoospherePreFlightActRequest
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/overview":
			mu.Lock()
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:             true,
				ActiveRealmID:  "realm_work",
				Realms:         []api.NoosphereRealm{{ID: "realm_work", Slug: "work", Name: "工作域"}},
				PreFlightPacks: []api.NoospherePreFlightPack{p},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			mu.Lock()
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoospherePreFlightListResponse{
				OK:    true,
				Items: []api.NoospherePreFlightPack{p},
				Total: 1,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/mounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []api.NoosphereToolMount{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/pfp_ext_offline/act":
			var req api.NoospherePreFlightActRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			attempt++
			cur := attempt
			actReqs = append(actReqs, req)
			if cur == 1 {
				pack.Status = "pending"
				pack.ChosenOptionID = req.OptionID
				pack.FormValues = req.FormValues
				pack.ExecutionStatus = "failed"
				pack.ExecutionErrorCode = "extension_offline"
				pack.ExecutionError = "Chrome 网页哨兵扩展当前离线，请确认浏览器已打开并配对连接"
				p := pack
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "execution_ok": false, "pack": p})
				return
			}
			pack.Status = "approved"
			pack.ChosenOptionLabel = "同意"
			pack.ExecutionStatus = "succeeded"
			pack.ExecutionError = ""
			pack.ExecutionDetail = "扩展恢复在线，已提交 OA 审批"
			p := pack
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "execution_ok": true, "pack": p})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabPreFlight)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveRealmID = "realm_work"
	})

	page := NewPage(st, client, PageCallbacks{})
	tt := makePreFlightTester(t, st, page, 1280, 960)

	waitPreFlightCond(t, st, tt, "card loaded", func() bool {
		return tt.HasText("系统（网络）变更-陈巧云-2026-12-29（标题:信创OA系统版本升级）")
	})

	// 1. Server reports extension_offline -> card stays pending and shows clear extension offline reason.
	if err := tt.Click("同意"); err != nil {
		t.Fatalf("click 同意: %v", err)
	}
	waitPreFlightCond(t, st, tt, "extension offline message rendered", func() bool {
		return tt.HasText("Chrome 网页哨兵扩展当前离线") && tt.HasText("一键重试")
	})

	// 2. Click 一键重试 -> sends retry_only=true and resolves cleanly.
	if err := tt.Click("一键重试"); err != nil {
		t.Fatalf("click 一键重试: %v", err)
	}
	waitPreFlightCond(t, st, tt, "retry_only succeeded", func() bool {
		return tt.HasText("执行动作：同意") && tt.HasText("扩展恢复在线，已提交 OA 审批")
	})

	mu.Lock()
	defer mu.Unlock()
	if len(actReqs) != 2 || !actReqs[1].RetryOnly {
		t.Fatalf("expected second act request to have RetryOnly=true, got %+v", actReqs)
	}
}
