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
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
)

func openPreFlightAITestEnv(t *testing.T) (*Repository, *Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "preflight_ai.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := NewHandler(Options{Store: st})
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
	h := NewHandler(Options{Store: st})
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
