package aiprovider

import (
	"context"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "providers.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestSeedFromLegacySourcesIncludesLLMGatewayAndMeetingCustom(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if err := st.SetPreference(ctx, "services:llm", map[string]any{
		"base_url":  "https://api.deepseek.com/v1",
		"api_key":   "sk-deepseek-1234567890",
		"model":     "deepseek-chat",
		"reasoning": "medium",
	}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":   "magpie",
		"management_url": "https://magpie.internal",
		"inference_url":  "https://magpie.internal/v1",
		"api_key":        "mp-secret-1234567890",
		"management_key": "mgmt-k-9999",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, "meetings:settings", map[string]any{
		"model_source": "custom",
		"base_url":     "https://magpie.internal/v1",
		"api_key":      "mp-secret-1234567890",
		"model":        "guolian-llm-max",
	}, true); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(ctx, st)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if len(cfg.Providers) != 2 {
		t.Fatalf("expected 2 merged providers (DeepSeek + Magpie), got %d: %+v", len(cfg.Providers), cfg.Providers)
	}
	if cfg.DefaultModel != "deepseek-chat" || cfg.DefaultReasoning != "medium" {
		t.Fatalf("unexpected default: %+v", cfg)
	}

	var magpie *Provider
	for i := range cfg.Providers {
		if cfg.Providers[i].Vendor == VendorMagpie {
			magpie = &cfg.Providers[i]
		}
	}
	if magpie == nil {
		t.Fatalf("expected magpie vendor provider to be seeded: %+v", cfg.Providers)
	}
	if magpie.ManagementURL != "https://magpie.internal" || magpie.ManagementKey != "mgmt-k-9999" {
		t.Fatalf("unexpected magpie fields: %+v", magpie)
	}
	if len(magpie.Models) != 1 || magpie.Models[0] != "guolian-llm-max" {
		t.Fatalf("expected custom meeting model merged into matching magpie provider, got %+v", magpie.Models)
	}
}

func TestUpsertDefaultAndGatewayBidirectionalSync(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	gemKey := "AIza-secret-gemini-123456"
	cfg, gem, err := UpsertProvider(ctx, st, ProviderPatch{
		Name:         "Google Gemini",
		Protocol:     llmcompat.ProtocolGemini,
		BaseURL:      "https://generativelanguage.googleapis.com/v1beta",
		APIKey:       &gemKey,
		Models:       []string{"gemini-2.5-flash", "gemini-2.5-pro"},
		SetAsDefault: true,
		DefaultModel: "gemini-2.5-flash",
	})
	if err != nil {
		t.Fatalf("upsert gemini: %v", err)
	}
	if cfg.DefaultProviderID != gem.ID || cfg.DefaultModel != "gemini-2.5-flash" {
		t.Fatalf("unexpected default after upsert: %+v", cfg)
	}

	// Default should mirror to legacy services:llm including protocol
	resolved := ResolveDefault(ctx, st)
	if resolved.Protocol != llmcompat.ProtocolGemini || resolved.Model != "gemini-2.5-flash" || resolved.APIKey != gemKey {
		t.Fatalf("unexpected ResolveDefault: %+v", resolved)
	}

	// Add Magpie provider and verify it mirrors to modelgateway
	mpKey := "sk-magpie-abcdefghij"
	mpMgmtKey := "k-magpie-admin-1234"
	_, mp, err := UpsertProvider(ctx, st, ProviderPatch{
		Name:          "公司 Magpie",
		Protocol:      llmcompat.ProtocolOpenAI,
		Vendor:        VendorMagpie,
		BaseURL:       "https://magpie.corp/v1",
		APIKey:        &mpKey,
		ManagementURL: "https://magpie.corp",
		ManagementKey: &mpMgmtKey,
		Models:        []string{"guolian-llm-max"},
	})
	if err != nil {
		t.Fatalf("upsert magpie: %v", err)
	}

	gw, err := modelgateway.GetGatewayConfig(ctx, st)
	if err != nil {
		t.Fatalf("GetGatewayConfig: %v", err)
	}
	if gw.GatewayType != "magpie" || gw.InferenceURL != "https://magpie.corp/v1" || gw.ManagementURL != "https://magpie.corp" || gw.APIKey != mpKey || gw.ManagementKey != mpMgmtKey {
		t.Fatalf("magpie provider did not mirror into modelgateway: %+v", gw)
	}

	// Updating without api_key preserves saved api_key
	_, mp2, err := UpsertProvider(ctx, st, ProviderPatch{
		ID:            mp.ID,
		Name:          "公司 Magpie 改名",
		Protocol:      llmcompat.ProtocolOpenAI,
		Vendor:        VendorMagpie,
		BaseURL:       "https://magpie.corp/v1",
		ManagementURL: "https://magpie.corp",
		Models:        []string{"guolian-llm-max", "qwen-plus"},
	})
	if err != nil {
		t.Fatalf("update magpie: %v", err)
	}
	if mp2.APIKey != mpKey || mp2.ManagementKey != mpMgmtKey {
		t.Fatalf("omitted secrets must be preserved: %+v", mp2)
	}

	// Public view never leaks raw keys
	pub := cfg.ToPublic()
	if pub.Providers[0].MaskedKey == gemKey || !pub.Providers[0].APIKeySet {
		t.Fatalf("public view masking broken: %+v", pub.Providers[0])
	}
}

func TestAgentBackedProviderWithoutAPIKey(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	cfg, saved, err := UpsertProvider(ctx, st, ProviderPatch{
		Name:         "OpenAI Codex（免 Key 直连）",
		Protocol:     llmcompat.ProtocolAgent,
		AgentID:      "codex-local",
		AgentKind:    "codex",
		Models:       []string{"gpt-5.4", "gpt-5.3-codex"},
		SetAsDefault: true,
		DefaultModel: "gpt-5.4",
	})
	if err != nil {
		t.Fatalf("upsert agent provider: %v", err)
	}
	if saved.Protocol != llmcompat.ProtocolAgent || saved.AgentID != "codex-local" || saved.APIKey != "" || saved.BaseURL != "" {
		t.Fatalf("unexpected agent provider saved: %+v", saved)
	}
	pub := cfg.ToPublic()
	if !pub.EffectiveConfigured {
		t.Fatalf("expected EffectiveConfigured=true for agent-backed provider without API key: %+v", pub)
	}

	resolved := ResolveDefault(ctx, st)
	if !resolved.IsConfigured() {
		t.Fatalf("expected ResolveDefault().IsConfigured()=true for agent-backed provider: %+v", resolved)
	}
	if resolved.Protocol != llmcompat.ProtocolAgent || resolved.AgentID != "codex-local" || resolved.Model != "gpt-5.4" {
		t.Fatalf("unexpected resolved default: %+v", resolved)
	}

	// Upserting same AgentID without explicit ID deduplicates cleanly instead of duplicating entries.
	cfg2, saved2, err := UpsertProvider(ctx, st, ProviderPatch{
		Name:         "Codex 更新",
		Protocol:     llmcompat.ProtocolAgent,
		AgentID:      "codex-local",
		AgentKind:    "codex",
		Models:       []string{"gpt-5.4"},
		SetAsDefault: true,
		DefaultModel: "gpt-5.4",
	})
	if err != nil {
		t.Fatalf("upsert duplicate agent provider: %v", err)
	}
	if saved2.ID != saved.ID || len(cfg2.Providers) != 1 {
		t.Fatalf("expected deduplication by AgentID, got id=%s len=%d", saved2.ID, len(cfg2.Providers))
	}
}

func TestEmbeddingResolutionExplicitAutoDetectAndDeleteCleanup(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	// 1. Standard OpenAI provider with text-embedding-3-small + Agent provider (must be ignored for embedding)
	oaiKey := "sk-openai-1234567890"
	_, oai, err := UpsertProvider(ctx, st, ProviderPatch{
		Name:     "OpenAI",
		Protocol: llmcompat.ProtocolOpenAI,
		BaseURL:  "https://api.openai.com/v1",
		APIKey:   &oaiKey,
		Models:   []string{"gpt-4.1-mini", "text-embedding-3-small"},
	})
	if err != nil {
		t.Fatalf("upsert openai: %v", err)
	}
	_, agentPrv, err := UpsertProvider(ctx, st, ProviderPatch{
		Name:      "Codex",
		Protocol:  llmcompat.ProtocolAgent,
		AgentID:   "codex-local",
		AgentKind: "codex",
		Models:    []string{"group/eb"},
	})
	if err != nil {
		t.Fatalf("upsert agent: %v", err)
	}

	// Auto-detect picks OpenAI text-embedding-3-small (skipping agent provider even if it lists group/eb)
	emb, ok := ResolveEmbedding(ctx, st)
	if !ok || emb.ProviderID != oai.ID || emb.Model != "text-embedding-3-small" {
		t.Fatalf("expected OpenAI auto-detected embedding, got ok=%v emb=%+v", ok, emb)
	}

	// 2. Adding Magpie with group/eb takes priority over OpenAI even when Magpie also lists bge-m3
	mpKey := "sk-magpie-1234567890"
	safe := true
	cfg, mp, err := UpsertProvider(ctx, st, ProviderPatch{
		Name:          "公司 Magpie",
		Protocol:      llmcompat.ProtocolOpenAI,
		Vendor:        VendorMagpie,
		BaseURL:       "http://192.168.1.100:3425/v1",
		APIKey:        &mpKey,
		Models:        []string{"guolian-llm", "bge-m3", "group/eb"},
		SensitiveSafe: &safe,
	})
	if err != nil {
		t.Fatalf("upsert magpie: %v", err)
	}
	emb, ok = ResolveEmbedding(ctx, st)
	if !ok || emb.ProviderID != mp.ID || emb.Model != "group/eb" || emb.SensitiveSafe == nil || !*emb.SensitiveSafe {
		t.Fatalf("expected Magpie group/eb priority with SensitiveSafe preserved, got ok=%v emb=%+v", ok, emb)
	}
	pub := cfg.ToPublic()
	if !pub.EffectiveEmbeddingConfigured || pub.EffectiveEmbeddingModel != "group/eb" || pub.EffectiveEmbeddingProviderName != "公司 Magpie" {
		t.Fatalf("unexpected PublicConfig effective embedding fields: %+v", pub)
	}

	// 3. Explicit override wins over auto-detection and adds custom model onto provider
	cfg, err = SetEmbeddingDefault(ctx, st, oai.ID, "text-embedding-3-large")
	if err != nil {
		t.Fatalf("SetEmbeddingDefault failed: %v", err)
	}
	if cfg.EmbeddingProviderID != oai.ID || cfg.EmbeddingModel != "text-embedding-3-large" {
		t.Fatalf("unexpected explicit embedding config: %+v", cfg)
	}
	emb, ok = ResolveEmbedding(ctx, st)
	if !ok || emb.ProviderID != oai.ID || emb.Model != "text-embedding-3-large" {
		t.Fatalf("expected explicit override to win, got ok=%v emb=%+v", ok, emb)
	}

	// Agent provider must be rejected for SetEmbeddingDefault
	if _, err := SetEmbeddingDefault(ctx, st, agentPrv.ID, "group/eb"); err == nil {
		t.Fatal("expected error when setting agent provider as embedding default")
	}

	// 4. Clearing explicit override falls back cleanly to Magpie auto-detect
	cfg, err = SetEmbeddingDefault(ctx, st, "", "")
	if err != nil {
		t.Fatalf("clear SetEmbeddingDefault failed: %v", err)
	}
	if cfg.EmbeddingProviderID != "" || cfg.EmbeddingModel != "" {
		t.Fatalf("expected cleared explicit embedding fields, got %+v", cfg)
	}
	emb, ok = ResolveEmbedding(ctx, st)
	if !ok || emb.ProviderID != mp.ID || emb.Model != "group/eb" {
		t.Fatalf("expected fallback to Magpie group/eb after clear, got ok=%v emb=%+v", ok, emb)
	}

	// 5. Deleting explicitly selected embedding provider clears EmbeddingProviderID & EmbeddingModel
	if _, err := SetEmbeddingDefault(ctx, st, mp.ID, "group/eb"); err != nil {
		t.Fatalf("set magpie embedding default: %v", err)
	}
	afterDel, err := DeleteProvider(ctx, st, mp.ID)
	if err != nil {
		t.Fatalf("DeleteProvider magpie: %v", err)
	}
	if afterDel.EmbeddingProviderID != "" || afterDel.EmbeddingModel != "" {
		t.Fatalf("expected DeleteProvider to clear embedding selection, got %+v", afterDel)
	}
	emb, ok = ResolveEmbedding(ctx, st)
	if !ok || emb.ProviderID != oai.ID || emb.Model != "text-embedding-3-small" {
		t.Fatalf("expected fallback to remaining OpenAI embedding after deleting Magpie, got ok=%v emb=%+v", ok, emb)
	}
}
