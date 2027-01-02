package noosphere_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/noosphere"
	"astrorder.dev/mygo/internal/state"
)

type councilDeliberateCapture struct {
	RealmID          string `json:"realm_id"`
	Prompt           string `json:"prompt"`
	Mode             string `json:"mode"`
	AllowExternalLLM bool   `json:"allow_external_llm"`
}

// NS-02: Verify MyGo Council "开始推演" defaults allow_external_llm to false,
// enforces high-sensitivity realm protections, renders blocked_external guard banner,
// resets explicit toggle on realm switch, and only sends allow_external_llm=true on explicit confirmation.
func TestCouncilPrivacyGuardDefaultsAndHighSensitivityProtection(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu       sync.Mutex
		requests []councilDeliberateCapture
	)

	realms := []api.NoosphereRealm{
		{ID: "realm_work", Slug: "work", Name: "工作", Isolation: "strict", Sensitivity: "normal", ProjectTags: []string{"公司"}},
		{ID: "realm_life", Slug: "life", Name: "生活", Isolation: "strict", Sensitivity: "high"},
		{ID: "realm_open", Slug: "open", Name: "公开研究", Isolation: "shared", Sensitivity: "normal"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/overview":
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:     true,
				Realms: realms,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/council/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []api.NoosphereCouncilRun{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/decisions":
			_ = json.NewEncoder(w).Encode(api.NoosphereDecisionsResponse{OK: true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/style-dna":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "style_dna": api.NoosphereStyleDNAProfile{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/council/deliberate":
			var body councilDeliberateCapture
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			requests = append(requests, body)
			reqIdx := len(requests)
			mu.Unlock()

			blocked := !body.AllowExternalLLM && (body.RealmID == "" || body.RealmID == "realm_work" || body.RealmID == "realm_life")
			mode := "llm"
			warning := ""
			if blocked {
				mode = "local"
				warning = "当前域受敏感域脱敏策略保护，已自动切换为本地识海推演。"
			}
			run := api.NoosphereCouncilRun{
				ID:                      fmt.Sprintf("cr-%d", reqIdx),
				RealmID:                 body.RealmID,
				Prompt:                  body.Prompt,
				Mode:                    mode,
				SecurityChannel:         "external_unmasked",
				SecurityBlockedExternal: blocked,
				SecurityWarning:         warning,
				Matrix: api.NoosphereCouncilMatrix{
					Verdict:        "推演结论 " + body.Prompt,
					AlignmentScore: 90,
				},
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "run": run})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabCouncil)
	st.Update(func(s *state.State) {
		s.Noosphere.ActiveRealmID = "realm_work"
		s.Noosphere.Glance.ActiveRealmID = "realm_work"
		s.Noosphere.Glance.Realms = realms
	})
	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	page := noosphere.NewPage(st, client, noosphere.PageCallbacks{})
	tt := makePageTester(t, st, page, 1280, 960)

	// Wait for council tab to load realms
	waitForCondition(t, st, tt, "work realm council loaded", func() bool {
		return tt.HasText("推演与决策台") && tt.HasText("敏感保护 · 默认本地/脱敏") && tt.HasText("允许外部模型：关")
	})

	// 1. Default click on 「开始推演」 in realm_work MUST send allow_external_llm: false!
	if err := tt.Click("描述你正在权衡的决策议题、约束条件与备选方案…"); err != nil {
		t.Fatalf("focus council prompt: %v", err)
	}
	tt.Type("评估公司核心系统重构方案")
	if err := tt.Click("开始推演"); err != nil {
		t.Fatalf("click 开始推演: %v", err)
	}
	waitForCondition(t, st, tt, "work realm blocked_external banner shown", func() bool {
		return tt.HasText("敏感域外发保护已触发") && tt.HasText("切换内网/脱敏模型") && tt.HasText("已知晓风险，仅本次允许外发")
	})

	mu.Lock()
	if len(requests) != 1 || requests[0].AllowExternalLLM {
		mu.Unlock()
		t.Fatalf("NS-02 regression: default 开始推演 must send allow_external_llm=false, got %+v", requests)
	}
	mu.Unlock()

	// 2. Clicking explicit override button 「已知晓风险，仅本次允许外发」 sends allow_external_llm: true once.
	if err := tt.Click("已知晓风险，仅本次允许外发"); err != nil {
		t.Fatalf("click override button: %v", err)
	}
	waitForCondition(t, st, tt, "explicit override sent", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(requests) == 2
	})
	mu.Lock()
	if !requests[1].AllowExternalLLM || requests[1].Mode != "llm" {
		mu.Unlock()
		t.Fatalf("expected explicit override request with allow_external_llm=true, got %+v", requests[1])
	}
	mu.Unlock()

	// 3. Enable explicit toggle in open realm, then switch to high-sensitivity realm_life ->
	//    toggle MUST be reset and hidden, and external sending prohibited!
	if err := tt.Click("公开研究"); err != nil {
		t.Fatalf("switch to open realm: %v", err)
	}
	waitForCondition(t, st, tt, "switched to realm_open", func() bool {
		return tt.HasText("允许外部模型：关") && !tt.HasText("高敏域 · 禁止外发")
	})
	if err := tt.Click("允许外部模型：关"); err != nil {
		t.Fatalf("enable toggle on open realm: %v", err)
	}
	waitForCondition(t, st, tt, "toggle turned on in open realm", func() bool {
		return tt.HasText("允许外部模型：开")
	})

	if err := tt.Click("生活"); err != nil {
		t.Fatalf("switch to high-sensitivity realm_life: %v", err)
	}
	waitForCondition(t, st, tt, "high sensitivity realm_life active", func() bool {
		return tt.HasText("高敏域 · 禁止外发")
	})
	if tt.HasText("允许外部模型：开") || tt.HasText("允许外部模型：关") {
		t.Fatal("high-sensitivity realm must not expose allow-external toggle")
	}

	if err := tt.Click("开始推演"); err != nil {
		t.Fatalf("click 开始推演 in realm_life: %v", err)
	}
	waitForCondition(t, st, tt, "realm_life blocked banner without override", func() bool {
		return tt.HasText("敏感域外发保护已触发") && tt.HasText("高敏域已禁止外发")
	})
	if tt.HasText("已知晓风险，仅本次允许外发") {
		t.Fatal("high-sensitivity realm must NOT offer external override button")
	}
	mu.Lock()
	if len(requests) != 3 || requests[2].AllowExternalLLM || requests[2].RealmID != "realm_life" {
		mu.Unlock()
		t.Fatalf("expected realm_life deliberation with allow_external_llm=false, got %+v", requests)
	}
	mu.Unlock()

	// 4. Clicking 「切换内网/脱敏模型」 navigates to Settings -> Models tab.
	if err := tt.Click("切换内网/脱敏模型"); err != nil {
		t.Fatalf("click 切换内网/脱敏模型: %v", err)
	}
	route, sub := st.CurrentRoute()
	if route != state.RouteSettings || sub != state.SettingsTabModels {
		t.Fatalf("expected navigation to settings/models, got route=%s sub=%s", route, sub)
	}
}
