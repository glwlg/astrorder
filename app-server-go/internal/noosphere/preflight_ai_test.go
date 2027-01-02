package noosphere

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

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

func openPreFlightAITestEnv(t *testing.T) (*Repository, *Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "preflight_ai.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})
	ctx := context.Background()
	if err := h.repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	return h.repo, h, st
}

func startMockOpenAIServer(t *testing.T, replyFn func(systemMsg, userMsg string) string) (*httptest.Server, *int) {
	t.Helper()
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var sysMsg, usrMsg string
		for _, m := range req.Messages {
			if m.Role == "system" {
				sysMsg = m.Content
			} else if m.Role == "user" {
				usrMsg = m.Content
			}
		}
		mu.Lock()
		calls++
		mu.Unlock()

		content := replyFn(sysMsg, usrMsg)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-test",
			"choices": []map[string]any{
				{
					"index": 0,
					"message": map[string]any{
						"role":    "assistant",
						"content": content,
					},
					"finish_reason": "stop",
				},
			},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestPreFlightOfflineFallbackIsRestrained(t *testing.T) {
	repo, _, _ := openPreFlightAITestEnv(t)
	ctx := context.Background()

	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "禁止跳过安全漏扫直接上线",
		Statement:  "核心生产变更严禁绕过安全扫描与审计评审",
		Confidence: 0.95,
		Active:     true,
	})
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "boundary",
		Title:      "非主责常规流程随行放行",
		Statement:  "非本尊直接负责系统的常规合规申请，如其他审签节点已同意可直接放行",
		Confidence: 0.92,
		Active:     true,
	})

	// Benign compliant OA request that contains "审批" and "漏扫"
	pack, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work",
		Source:  "oa_sentinel",
		Title:   "OA 审批 · 常规应用申请安全漏扫",
		Summary: "其他业务团队按规范提交应用安全漏扫申请，流程正常合规。",
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack failed: err=%v created=%v", err, created)
	}
	if pack.EvaluationMode != "local" {
		t.Fatalf("expected local evaluation mode when no LLM configured, got %q", pack.EvaluationMode)
	}
	if pack.RecommendedAction != "review" {
		t.Fatalf("expected neutral review action in offline mode (never reject), got %q", pack.RecommendedAction)
	}
	if len(pack.TriggeredRedlines) != 0 {
		t.Fatalf("expected zero fabricated triggered_redlines in offline mode, got %+v", pack.TriggeredRedlines)
	}
	if pack.DraftReason != "" {
		t.Fatalf("expected empty draft_reason in neutral offline fallback, got %q", pack.DraftReason)
	}
	if !strings.Contains(pack.EvaluationNote, "设置 → AI 供应商") {
		t.Fatalf("expected EvaluationNote to guide user to Settings -> AI Providers, got %q", pack.EvaluationNote)
	}
}

func TestPreFlightAutoDiscoversKeylessLocalProviderWithoutDefault(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	srv, calls := startMockOpenAIServer(t, func(_, _ string) string {
		return `{"scope_relevance":"out_of_scope","triggered_redlines":[],"matched_principles":[],"recommended_action":"approve","confidence":0.91,"recommendation":"已由本地免 Key 模型核对通过","draft_reason":"同意"}`
	})
	// Add enabled local provider with empty API key and WITHOUT calling SetDefault
	_, _, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:       "prv_ollama_keyless",
		Name:     "本地 Ollama",
		Protocol: llmcompat.ProtocolOpenAI,
		BaseURL:  srv.URL + "/v1",
		APIKey:   strPtr(""),
		Models:   []string{"qwen2.5:14b"},
		Enabled:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("UpsertProvider keyless local: %v", err)
	}

	pack, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work",
		Source:  "oa_sentinel",
		Title:   "OA 审批 · 常规合规巡检",
		Summary: "其他部门例行巡检申请",
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack: err=%v created=%v", err, created)
	}
	if *calls != 1 || pack.EvaluationMode != "llm" || pack.RecommendedAction != "approve" {
		t.Fatalf("expected auto-discovered keyless local provider to evaluate via LLM, calls=%d pack=%+v", *calls, pack)
	}
}

func TestEvaluateLLMChannelSafetyHonorsExplicitSensitiveSafeToggle(t *testing.T) {
	_, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()
	workRealm := &Realm{ID: "realm_work", Slug: "work", Name: "工作", Sensitivity: "high"}

	// 1. Public HTTPS gateway explicitly checked as SensitiveSafe=true -> allowed even without "脱敏" in name
	_, pubChecked, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:            "prv_magpie_public",
		Name:          "Magpie Gateway",
		Protocol:      llmcompat.ProtocolOpenAI,
		Vendor:        aiprovider.VendorMagpie,
		BaseURL:       "https://mag.example.com/v1",
		APIKey:        strPtr("sk-mag"),
		Models:        []string{"gpt-5"},
		Enabled:       boolPtr(true),
		SensitiveSafe: boolPtr(true),
	})
	if err != nil {
		t.Fatalf("UpsertProvider public checked: %v", err)
	}
	res1, ok := aiprovider.Resolve(ctx, st, pubChecked.ID, "")
	if !ok {
		t.Fatalf("resolve public checked failed")
	}
	s1 := EvaluateLLMChannelSafety(ctx, st, workRealm, "OA 审批", res1)
	if !s1.SafeForSensitive || s1.Channel != "masked_gateway" {
		t.Fatalf("expected explicit SensitiveSafe=true to mark public gateway safe, got %+v", s1)
	}

	// 2. Private IP gateway explicitly unchecked as SensitiveSafe=false -> blocked!
	_, lanUnchecked, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:            "prv_lan_unchecked",
		Name:          "192.168.1.100",
		Protocol:      llmcompat.ProtocolOpenAI,
		BaseURL:       "http://192.168.1.100:3425/v1",
		APIKey:        strPtr("sk-lan"),
		Models:        []string{"gpt-5"},
		Enabled:       boolPtr(true),
		SensitiveSafe: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("UpsertProvider lan unchecked: %v", err)
	}
	res2, _ := aiprovider.Resolve(ctx, st, lanUnchecked.ID, "")
	s2 := EvaluateLLMChannelSafety(ctx, st, workRealm, "OA 审批", res2)
	if s2.SafeForSensitive || s2.Channel != "external_unmasked" {
		t.Fatalf("expected explicit SensitiveSafe=false to block even private IP, got %+v", s2)
	}

	// 3. Name containing "脱敏" on public URL without explicit toggle is NO LONGER blindly trusted by name
	_, namedPublic, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:       "prv_named_only",
		Name:     "假脱敏外部代理",
		Protocol: llmcompat.ProtocolOpenAI,
		BaseURL:  "https://proxy.public.example/v1",
		APIKey:   strPtr("sk-pub"),
		Models:   []string{"m1"},
		Enabled:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("UpsertProvider named public: %v", err)
	}
	res3, _ := aiprovider.Resolve(ctx, st, namedPublic.ID, "")
	s3 := EvaluateLLMChannelSafety(ctx, st, workRealm, "OA 审批", res3)
	if s3.SafeForSensitive {
		t.Fatalf("expected provider name alone not to grant sensitive safety, got %+v", s3)
	}
}

func TestPreFlightDecisionModelPreferredViaSafeGateway(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "核心数据严禁外发",
		Statement:  "核心业务数据严禁未经脱敏外发公网",
		Confidence: 0.96,
		Active:     true,
	})
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "boundary",
		Title:      "非主责常规流程随行放行",
		Statement:  "非本尊直接负责系统的常规合规申请，未见安全冲突即可轻量放行",
		Confidence: 0.93,
		Active:     true,
	})

	var nextAnswers map[string]any
	jevCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			http.NotFound(w, r)
			return
		}
		jevCalls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": nextAnswers,
		})
	}))
	t.Cleanup(srv.Close)

	// Configure LLM Gateway (Magpie) + System One Decision Model on gateway mode
	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-mag-test",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}

	// 1. Out-of-scope compliant OA -> Decision Model fast approve
	nextAnswers = map[string]any{
		"scope_relevance":    map[string]any{"choice": "out_of_scope", "confidence": 0.94},
		"recommended_action": map[string]any{"choice": "approve", "confidence": 0.92},
		"triggered_redline":  map[string]any{"choice": "none", "confidence": 0.97},
		"matched_principle":  map[string]any{"choice": "principle_0", "confidence": 0.91},
	}
	p1, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work",
		Source:  "oa_sentinel",
		Title:   "OA 审批 · 差旅平台合规漏扫申请",
		Summary: "其他部门申请常规安全扫描",
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack decision approve: err=%v created=%v", err, created)
	}
	if jevCalls != 1 || p1.EvaluationMode != "decision_model" || p1.RecommendedAction != "approve" || p1.ScopeRelevance != "out_of_scope" {
		t.Fatalf("unexpected decision model approve pack: calls=%d pack=%+v", jevCalls, p1)
	}
	if len(p1.TriggeredRedlines) != 0 || len(p1.MatchedPrinciples) != 1 || p1.MatchedPrinciples[0] != "非主责常规流程随行放行" {
		t.Fatalf("unexpected principles on decision approve pack: %+v", p1)
	}

	// 2. High-confidence genuine redline violation -> Decision Model reject
	nextAnswers = map[string]any{
		"scope_relevance":    map[string]any{"choice": "owned", "confidence": 0.95},
		"recommended_action": map[string]any{"choice": "reject", "confidence": 0.93},
		"triggered_redline":  map[string]any{"choice": "redline_0", "confidence": 0.94},
		"matched_principle":  map[string]any{"choice": "none", "confidence": 0.88},
	}
	p2, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work",
		Source:  "oa_sentinel",
		Title:   "OA 审批 · 全量明细导出外部网盘",
		Summary: "申请跳过脱敏外发核心业务数据",
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack decision reject: err=%v created=%v", err, created)
	}
	if p2.EvaluationMode != "decision_model" || p2.RecommendedAction != "reject" || len(p2.TriggeredRedlines) != 1 || p2.TriggeredRedlines[0] != "核心数据严禁外发" {
		t.Fatalf("unexpected decision model reject pack: %+v", p2)
	}
}

func TestPreFlightChatLLMRetriesWhenReasoningStarvesContent(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "application/json")
		if attempts == 1 {
			// Simulate reasoning model consuming all tokens and returning empty content with finish_reason="length"
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "chatcmpl-1",
				"choices": []map[string]any{
					{
						"index":         0,
						"message":       map[string]any{"role": "assistant", "content": ""},
						"finish_reason": "length",
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-2",
			"choices": []map[string]any{
				{
					"index": 0,
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"scope_relevance":"related","triggered_redlines":[],"matched_principles":[],"recommended_action":"review","confidence":0.86,"recommendation":"重试后成功解析语义结论","draft_reason":""}`,
					},
					"finish_reason": "stop",
				},
			},
		})
	}))
	t.Cleanup(srv.Close)

	_, prv, _ := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:            "prv_reasoning_retry",
		Name:          "Reasoning Gateway",
		Protocol:      llmcompat.ProtocolOpenAI,
		BaseURL:       srv.URL + "/v1",
		APIKey:        strPtr("k"),
		Models:        []string{"reasoning-v1"},
		Enabled:       boolPtr(true),
		SensitiveSafe: boolPtr(true),
	})
	_, _ = aiprovider.SetDefault(ctx, st, prv.ID, "reasoning-v1", "high")

	pack, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work",
		Source:  "oa_sentinel",
		Title:   "OA 审批 · 接口字段调整",
		Summary: "常规字段修改",
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack retry: err=%v created=%v", err, created)
	}
	if attempts != 2 || pack.EvaluationMode != "llm" || pack.Recommendation != "重试后成功解析语义结论" {
		t.Fatalf("expected length-starved reasoning call to auto-retry cleanly, attempts=%d pack=%+v", attempts, pack)
	}
}

func TestPreFlightAISemanticEvaluationApproveAndReject(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "核心数据严禁外发",
		Statement:  "敏感核心数据禁止经未脱敏公网通道外发",
		Confidence: 0.96,
		Active:     true,
	})
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "boundary",
		Title:      "非主责常规流程随行放行",
		Statement:  "非本尊主责范围内的常规合规审批流程，未见安全冲突即可轻量放行",
		Confidence: 0.92,
		Active:     true,
	})

	var capturedSys string
	var nextReply string
	srv, calls := startMockOpenAIServer(t, func(sysMsg, userMsg string) string {
		capturedSys = sysMsg
		return nextReply
	})

	// Register local loopback OpenAI provider (127.0.0.1 is SafeForSensitive = true)
	_, prv, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:       "prv_local_safe",
		Name:     "本地安全测试模型",
		Protocol: llmcompat.ProtocolOpenAI,
		BaseURL:  srv.URL + "/v1",
		APIKey:   strPtr("local-test-key"),
		Models:   []string{"safe-local-v1"},
		Enabled:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	if _, err := aiprovider.SetDefault(ctx, st, prv.ID, "safe-local-v1", "low"); err != nil {
		t.Fatalf("SetDefault: %v", err)
	}

	// Case 1: Out-of-scope compliant OA -> AI recommends approve
	nextReply = `{"scope_relevance":"out_of_scope","triggered_redlines":[],"matched_principles":["非主责常规流程随行放行"],"recommended_action":"approve","confidence":0.93,"recommendation":"非本尊主责常规合规申请，依据职责边界可轻量放行","draft_reason":"同意按规范推进。"}`
	p1, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work",
		Source:  "oa_sentinel",
		Title:   "OA 审批 · 差旅平台合规漏扫申请",
		Summary: "其他部门申请对其系统执行例行安全漏洞扫描，无数据外发。",
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack approve case: err=%v created=%v", err, created)
	}
	if *calls != 1 {
		t.Fatalf("expected 1 LLM call, got %d", *calls)
	}
	if !strings.Contains(capturedSys, "非主责常规流程随行放行") || !strings.Contains(capturedSys, "核心数据严禁外发") {
		t.Fatalf("expected LLM system prompt to include both boundary and redline principles, got:\n%s", capturedSys)
	}
	if p1.EvaluationMode != "llm" || p1.RecommendedAction != "approve" || p1.ScopeRelevance != "out_of_scope" {
		t.Fatalf("unexpected AI approve pack: %+v", p1)
	}
	if len(p1.TriggeredRedlines) != 0 {
		t.Fatalf("expected no triggered redlines on compliant request, got %+v", p1.TriggeredRedlines)
	}
	if len(p1.MatchedPrinciples) != 1 || p1.MatchedPrinciples[0] != "非主责常规流程随行放行" {
		t.Fatalf("expected matched boundary principle preserved, got %+v", p1.MatchedPrinciples)
	}

	// Case 2: Genuine high-confidence redline violation -> AI recommends reject
	nextReply = `{"scope_relevance":"owned","triggered_redlines":["核心数据严禁外发"],"matched_principles":[],"recommended_action":"reject","confidence":0.95,"recommendation":"高置信度违背「核心数据严禁外发」红线，建议退回","draft_reason":"暂不予放行：涉及核心敏感数据外发，请改走内网隔离脱敏方案。"}`
	p2, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work",
		Source:  "oa_sentinel",
		Title:   "OA 审批 · 核心明细数据直传外部网盘",
		Summary: "申请跳过脱敏，直接导出全量生产表到第三方公网盘。",
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack reject case: err=%v created=%v", err, created)
	}
	if p2.EvaluationMode != "llm" || p2.RecommendedAction != "reject" || p2.ScopeRelevance != "owned" {
		t.Fatalf("unexpected AI reject pack: %+v", p2)
	}
	if len(p2.TriggeredRedlines) != 1 || p2.TriggeredRedlines[0] != "核心数据严禁外发" {
		t.Fatalf("expected verified redline in TriggeredRedlines, got %+v", p2.TriggeredRedlines)
	}
}

func TestPreFlightAIGuardrailsDowngradeInvalidRejects(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "核心数据严禁外发",
		Statement:  "核心数据严禁外发公网",
		Confidence: 0.95,
		Active:     true,
	})
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "boundary",
		Title:      "职责边界分流",
		Statement:  "非主责常规审批不越权拦截",
		Confidence: 0.90,
		Active:     true,
	})

	var nextReply string
	srv, _ := startMockOpenAIServer(t, func(_, _ string) string { return nextReply })
	_, prv, _ := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:       "prv_guard_test",
		Name:     "本地脱敏模型",
		Protocol: llmcompat.ProtocolOpenAI,
		BaseURL:  srv.URL + "/v1",
		APIKey:   strPtr("k"),
		Models:   []string{"m1"},
		Enabled:  boolPtr(true),
	})
	_, _ = aiprovider.SetDefault(ctx, st, prv.ID, "m1", "low")

	cases := []struct {
		name  string
		reply string
	}{
		{
			name:  "hallucinated redline",
			reply: `{"scope_relevance":"owned","triggered_redlines":["编造的红线"],"recommended_action":"reject","confidence":0.95,"recommendation":"建议退回"}`,
		},
		{
			name:  "low confidence reject",
			reply: `{"scope_relevance":"owned","triggered_redlines":["核心数据严禁外发"],"recommended_action":"reject","confidence":0.45,"recommendation":"不确定但想退回"}`,
		},
		{
			name:  "boundary misclassified as redline",
			reply: `{"scope_relevance":"owned","triggered_redlines":["职责边界分流"],"recommended_action":"reject","confidence":0.90,"recommendation":"建议退回"}`,
		},
		{
			name:  "out of scope reject",
			reply: `{"scope_relevance":"out_of_scope","triggered_redlines":["核心数据严禁外发"],"recommended_action":"reject","confidence":0.92,"recommendation":"非主责却建议退回"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nextReply = tc.reply
			pack, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
				RealmID:   "realm_work",
				Source:    "oa_sentinel",
				Title:     "OA 审批 · " + tc.name,
				Summary:   "测试安全护栏降级行为",
				DedupeKey: "guard:" + tc.name,
			})
			if err != nil || !created {
				t.Fatalf("create pack: err=%v created=%v", err, created)
			}
			if pack.RecommendedAction != "review" {
				t.Fatalf("case %q: expected reject downgraded to review, got %q (pack=%+v)", tc.name, pack.RecommendedAction, pack)
			}
		})
	}
}

func TestPreFlightSensitiveRealmBlocksUnmaskedAndAutoDiscoversSafeProvider(t *testing.T) {
	repo, _, st := openPreFlightAITestEnv(t)
	ctx := context.Background()

	// 1. Configure ONLY an unmasked external provider -> realm_work MUST NOT call it
	_, extPrv, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:       "prv_external_unmasked",
		Name:     "External Public Cloud",
		Protocol: llmcompat.ProtocolOpenAI,
		BaseURL:  "https://api.external-public.example/v1",
		APIKey:   strPtr("ext-key"),
		Models:   []string{"ext-v1"},
		Enabled:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("UpsertProvider external: %v", err)
	}
	_, _ = aiprovider.SetDefault(ctx, st, extPrv.ID, "ext-v1", "low")

	blockedPack, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work",
		Source:  "oa_sentinel",
		Title:   "OA 审批 · 敏感域外发校验",
		Summary: "测试外部非脱敏模型阻断",
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack blocked case: err=%v created=%v", err, created)
	}
	if blockedPack.EvaluationMode != "local" || !blockedPack.SecurityBlockedExternal || blockedPack.RecommendedAction != "review" {
		t.Fatalf("expected sensitive realm to block external model and stay neutral review, got %+v", blockedPack)
	}

	// 2. Add a second enabled safe local provider (default remains external) -> auto-discovers safe provider!
	srv, calls := startMockOpenAIServer(t, func(_, _ string) string {
		return `{"scope_relevance":"out_of_scope","triggered_redlines":[],"matched_principles":[],"recommended_action":"dismiss","confidence":0.89,"recommendation":"已通过本地安全模型核对，非本尊主责可忽略","draft_reason":""}`
	})
	_, _, err = aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:       "prv_intranet_masked",
		Name:     "内网安全模型",
		Protocol: llmcompat.ProtocolOpenAI,
		BaseURL:  srv.URL + "/v1",
		APIKey:   strPtr("lan-key"),
		Models:   []string{"intranet-v1"},
		Enabled:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("UpsertProvider safe: %v", err)
	}

	// Re-evaluate the previously blocked pack via HTTP endpoint -> should now succeed via safe local provider!
	req := httptest.NewRequest(http.MethodPost, "/api/v1/noosphere/preflight/"+blockedPack.ID+"/reevaluate", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reevaluate HTTP status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK   bool          `json:"ok"`
		Pack PreFlightPack `json:"pack"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("decode reevaluate response: err=%v body=%s", err, rec.Body.String())
	}
	if *calls != 1 {
		t.Fatalf("expected safe local provider called once, got %d", *calls)
	}
	if resp.Pack.EvaluationMode != "llm" || resp.Pack.RecommendedAction != "dismiss" || resp.Pack.SecurityBlockedExternal {
		t.Fatalf("expected reevaluated pack upgraded to safe LLM dismiss, got %+v", resp.Pack)
	}
}

func boolPtr(v bool) *bool { return &v }
