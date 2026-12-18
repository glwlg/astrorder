package noosphere

import (
	"context"
	"fmt"
	"strings"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
)

// ChannelSafety describes whether a resolved helper LLM endpoint traverses a desensitization / local
// boundary and whether a Realm or prompt requires sensitivity protection.
type ChannelSafety struct {
	Channel          string // local_only | masked_gateway | external_unmasked
	RequiresGuard    bool
	SafeForSensitive bool
	Warning          string
}

// RealmRequiresSensitivityGuard returns true when the target Realm or prompt contains work/high-sensitivity
// context that must not be silently forwarded to an unmasked external LLM endpoint.
func RealmRequiresSensitivityGuard(ctx context.Context, st *store.Store, realm *Realm, prompt string) bool {
	if realm != nil {
		if strings.EqualFold(strings.TrimSpace(realm.Sensitivity), "high") {
			return true
		}
		if realm.ID == "realm_work" || strings.EqualFold(strings.TrimSpace(realm.Slug), "work") {
			return true
		}
		for _, tag := range realm.ProjectTags {
			if strings.TrimSpace(tag) == "公司" {
				return true
			}
		}
	}
	if st != nil && strings.TrimSpace(prompt) != "" {
		if govCfg, err := st.ReadProjectGovernance(ctx); err == nil {
			if eval := store.EvaluateSensitivity(govCfg, "", "", "", "", prompt, nil); eval.Hit {
				return true
			}
		}
	}
	return false
}

// EvaluateLLMChannelSafety inspects the resolved helper LLM model/provider to determine whether
// sending a sensitive Realm's Mind Capsule through it is safe or requires explicit user confirmation.
func EvaluateLLMChannelSafety(ctx context.Context, st *store.Store, realm *Realm, prompt string, llmCfg aiprovider.ResolvedModel) ChannelSafety {
	requiresGuard := RealmRequiresSensitivityGuard(ctx, st, realm, prompt)
	if !isHelperModelCallable(llmCfg) {
		return ChannelSafety{
			Channel:          "local_only",
			RequiresGuard:    requiresGuard,
			SafeForSensitive: true,
		}
	}

	proto := llmcompat.NormalizeProtocol(llmCfg.Protocol)
	channel := "external_unmasked"
	safe := false

	if llmCfg.SensitiveSafe != nil {
		// Explicit user toggle in Settings -> AI Providers always takes precedence.
		if *llmCfg.SensitiveSafe {
			channel = "masked_gateway"
			safe = true
		}
	} else if proto == llmcompat.ProtocolAgent {
		kind := strings.ToLower(strings.TrimSpace(llmCfg.AgentKind))
		if kind == "" && st != nil && strings.TrimSpace(llmCfg.AgentID) != "" {
			if agent, err := st.GetAgent(ctx, llmCfg.AgentID); err == nil && agent != nil {
				kind, _ = agent["kind"].(string)
				kind = strings.ToLower(strings.TrimSpace(kind))
			}
		}
		trust := ""
		if st != nil {
			if govCfg, err := st.ReadProjectGovernance(ctx); err == nil {
				trust = govCfg.ChannelTrust(llmCfg.AgentID, kind, llmCfg.Model)
			}
		}
		if trust == "self_hosted" || trust == "masked_gateway" || (trust == "" && (kind == "codex" || kind == "codex-ssh")) {
			channel = "masked_gateway"
			safe = true
		}
	} else if st != nil {
		if govCfg, err := st.ReadProjectGovernance(ctx); err == nil && govCfg.IsModelSelfHosted(llmCfg.Model) {
			channel = "masked_gateway"
			safe = true
		} else if aiprovider.IsPrivateEndpoint(llmCfg.BaseURL) {
			channel = "masked_gateway"
			safe = true
		}
	} else if aiprovider.IsPrivateEndpoint(llmCfg.BaseURL) {
		channel = "masked_gateway"
		safe = true
	}

	out := ChannelSafety{
		Channel:          channel,
		RequiresGuard:    requiresGuard,
		SafeForSensitive: safe,
	}
	if requiresGuard && !safe {
		realmLabel := "敏感域"
		if realm != nil && strings.TrimSpace(realm.Name) != "" {
			realmLabel = realm.Name + "域"
		}
		modelLabel := strings.TrimSpace(llmCfg.ProviderName)
		if modelLabel == "" {
			modelLabel = strings.TrimSpace(llmCfg.Model)
		}
		if modelLabel == "" {
			modelLabel = "当前外部辅助模型"
		}
		out.Warning = fmt.Sprintf(
			"当前「%s」受敏感域脱敏策略保护，模型「%s」未勾选「敏感域可用（脱敏通道）」，已自动切换为本地识海推演。如该通道已走脱敏网关或内网，请前往「设置 → AI 供应商」勾选「敏感域可用」，或点击「仍用外部模型推演」本次放行。",
			realmLabel, modelLabel,
		)
	}
	return out
}

// EvaluateEmbeddingChannelSafety inspects the resolved Embedding model/provider to determine whether
// vectorizing text from the target Realm is safe or must be skipped to prevent sensitive data leakage.
// Company Magpie gateways, private/LAN endpoints, and providers explicitly marked SensitiveSafe=true
// are safe for all realms; unmasked external providers skip sensitive/work realms and degrade cleanly
// to local FTS5 + Graph recall.
func EvaluateEmbeddingChannelSafety(ctx context.Context, st *store.Store, realm *Realm, text string, embCfg aiprovider.ResolvedModel) ChannelSafety {
	requiresGuard := RealmRequiresSensitivityGuard(ctx, st, realm, text)
	proto := llmcompat.NormalizeProtocol(embCfg.Protocol)
	if proto == llmcompat.ProtocolAgent || strings.TrimSpace(embCfg.BaseURL) == "" || strings.TrimSpace(embCfg.Model) == "" {
		return ChannelSafety{
			Channel:          "local_only",
			RequiresGuard:    requiresGuard,
			SafeForSensitive: true,
		}
	}

	channel := "external_unmasked"
	safe := false
	if embCfg.SensitiveSafe != nil {
		if *embCfg.SensitiveSafe {
			channel = "masked_gateway"
			safe = true
		}
	} else if strings.EqualFold(strings.TrimSpace(embCfg.Vendor), aiprovider.VendorMagpie) || aiprovider.IsPrivateEndpoint(embCfg.BaseURL) {
		channel = "masked_gateway"
		safe = true
	}

	out := ChannelSafety{
		Channel:          channel,
		RequiresGuard:    requiresGuard,
		SafeForSensitive: safe,
	}
	if requiresGuard && !safe {
		realmLabel := "敏感域"
		if realm != nil && strings.TrimSpace(realm.Name) != "" {
			realmLabel = realm.Name + "域"
		}
		modelLabel := strings.TrimSpace(embCfg.ProviderName)
		if modelLabel == "" {
			modelLabel = strings.TrimSpace(embCfg.Model)
		}
		if modelLabel == "" {
			modelLabel = "当前外部向量模型"
		}
		out.Warning = fmt.Sprintf(
			"当前「%s」受敏感域脱敏策略保护，向量通道「%s」未标记为脱敏/内网安全通道，已跳过外部向量请求并降级为本地 FTS5 + 图谱检索。",
			realmLabel, modelLabel,
		)
	}
	return out
}

// ResolveSafeHelperLLM resolves a helper LLM respecting sensitivity guardrails.
// When the default helper model is unconfigured or points to an unmasked external endpoint
// and the target Realm requires sensitivity protection (and allowExternal is false), it
// automatically searches configured enabled providers for a usable safe channel (preferring
// direct HTTP local/private/masked endpoints before safe masked agent runtimes).
func ResolveSafeHelperLLM(
	ctx context.Context,
	st *store.Store,
	realm *Realm,
	prompt string,
	providerID string,
	modelOverride string,
	allowExternal bool,
) (aiprovider.ResolvedModel, ChannelSafety, bool) {
	var llmCfg aiprovider.ResolvedModel
	explicitProvider := strings.TrimSpace(providerID) != ""
	if explicitProvider {
		if resolved, ok := aiprovider.Resolve(ctx, st, providerID, modelOverride); ok {
			llmCfg = resolved
		}
	}
	if !isHelperModelCallable(llmCfg) && !explicitProvider {
		llmCfg = resolveDefaultHelperLLM(ctx, st)
		if m := strings.TrimSpace(modelOverride); m != "" {
			llmCfg.Model = m
		}
	}

	safety := EvaluateLLMChannelSafety(ctx, st, realm, prompt, llmCfg)
	if isHelperModelCallable(llmCfg) && (!safety.RequiresGuard || safety.SafeForSensitive || allowExternal) {
		return llmCfg, safety, false
	}

	// Auto-discover any configured enabled provider that satisfies this Realm's safety policy
	// (handles both: no default selected yet, or default is an unmasked external model on a sensitive Realm).
	if !explicitProvider && st != nil {
		if cfg, err := aiprovider.LoadConfig(ctx, st); err == nil {
			var fallbackCand *aiprovider.ResolvedModel
			var fallbackSafety ChannelSafety
			for _, p := range cfg.Providers {
				if !p.Enabled || (llmCfg.ProviderID != "" && p.ID == llmCfg.ProviderID) {
					continue
				}
				cand, ok := aiprovider.Resolve(ctx, st, p.ID, modelOverride)
				if !ok || !isHelperModelCallable(cand) {
					continue
				}
				candSafety := EvaluateLLMChannelSafety(ctx, st, realm, prompt, cand)
				if candSafety.RequiresGuard && !candSafety.SafeForSensitive && !allowExternal {
					continue
				}
				if llmcompat.NormalizeProtocol(cand.Protocol) != llmcompat.ProtocolAgent {
					return cand, candSafety, false
				}
				if fallbackCand == nil {
					cCopy := cand
					fallbackCand = &cCopy
					fallbackSafety = candSafety
				}
			}
			if fallbackCand != nil {
				return *fallbackCand, fallbackSafety, false
			}
		}
	}

	blocked := isHelperModelCallable(llmCfg) && safety.RequiresGuard && !safety.SafeForSensitive && !allowExternal
	return llmCfg, safety, blocked
}

// ResolveSafeDecisionModel resolves Astrorder's configured System One / Jev decision model
// via the shared internal/decision engine and enforces sensitive-realm channel guardrails.
func ResolveSafeDecisionModel(
	ctx context.Context,
	st *store.Store,
	realm *Realm,
	prompt string,
	allowExternal bool,
) (browser.JevEndpoint, ChannelSafety, bool, bool) {
	requiresGuard := RealmRequiresSensitivityGuard(ctx, st, realm, prompt)
	info := decision.ResolveEndpoint(ctx, st, requiresGuard, allowExternal)
	if !info.Configured {
		return browser.JevEndpoint{}, ChannelSafety{Channel: info.Channel, RequiresGuard: requiresGuard, SafeForSensitive: true}, false, false
	}
	safety := ChannelSafety{
		Channel:          info.Channel,
		RequiresGuard:    requiresGuard,
		SafeForSensitive: info.SafeForSensitive,
	}
	return info.Endpoint, safety, true, info.BlockedExternal
}

func isHelperModelCallable(m aiprovider.ResolvedModel) bool {
	if m.IsConfigured() {
		return true
	}
	// Local/intranet OpenAI-compatible servers (e.g. Ollama / vLLM / LM Studio) often accept empty API keys.
	if llmcompat.NormalizeProtocol(m.Protocol) != llmcompat.ProtocolAgent &&
		strings.TrimSpace(m.BaseURL) != "" &&
		strings.TrimSpace(m.Model) != "" &&
		(aiprovider.IsPrivateEndpoint(m.BaseURL) || (m.SensitiveSafe != nil && *m.SensitiveSafe)) {
		return true
	}
	return false
}
