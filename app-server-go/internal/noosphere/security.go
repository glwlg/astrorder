package noosphere

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"

	"astrorder.dev/app-server/internal/aiprovider"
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
	if !llmCfg.IsConfigured() {
		return ChannelSafety{
			Channel:          "local_only",
			RequiresGuard:    requiresGuard,
			SafeForSensitive: true,
		}
	}

	proto := llmcompat.NormalizeProtocol(llmCfg.Protocol)
	channel := "external_unmasked"
	safe := false

	if proto == llmcompat.ProtocolAgent {
		kind := strings.ToLower(strings.TrimSpace(llmCfg.AgentKind))
		if kind == "" && st != nil && strings.TrimSpace(llmCfg.AgentID) != "" {
			if agent, err := st.GetAgent(ctx, llmCfg.AgentID); err == nil && agent != nil {
				kind, _ = agent["kind"].(string)
				kind = strings.ToLower(strings.TrimSpace(kind))
			}
		}
		if kind == "codex" || kind == "codex-ssh" {
			channel = "masked_gateway"
			safe = true
		}
	} else {
		if isPrivateOrMaskedEndpoint(llmCfg.BaseURL, llmCfg.ProviderName) {
			channel = "masked_gateway"
			safe = true
		}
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
			"当前「%s」受敏感域脱敏策略保护，默认辅助模型「%s」不经过脱敏网关，已自动切换为本地识海推演。如需发往该外部模型，可点击「仍用外部模型推演」放行，或改用走脱敏网关的 Codex / 内网模型。",
			realmLabel, modelLabel,
		)
	}
	return out
}

// ResolveSafeHelperLLM resolves a helper LLM respecting sensitivity guardrails.
// When the default helper model points to an unmasked external endpoint and the target Realm
// requires sensitivity protection (and allowExternal is false), it automatically searches
// configured enabled providers for a safe local/private/masked channel (preferring direct HTTP
// local/masked endpoints before safe masked agent runtimes) so sensitive Realms still benefit
// from AI reasoning without ever leaking to unmasked external providers.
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
	if !llmCfg.IsConfigured() && !explicitProvider {
		llmCfg = resolveDefaultHelperLLM(ctx, st)
		if m := strings.TrimSpace(modelOverride); m != "" {
			llmCfg.Model = m
		}
	}

	safety := EvaluateLLMChannelSafety(ctx, st, realm, prompt, llmCfg)
	if !llmCfg.IsConfigured() {
		return llmCfg, safety, false
	}
	if !safety.RequiresGuard || safety.SafeForSensitive || allowExternal {
		return llmCfg, safety, false
	}

	// Sensitive realm blocked default unmasked external endpoint: auto-discover any configured
	// enabled safe/local/masked provider unless caller explicitly pinned an external provider.
	if !explicitProvider && st != nil {
		if cfg, err := aiprovider.LoadConfig(ctx, st); err == nil {
			var safeAgent *aiprovider.ResolvedModel
			var safeAgentSafety ChannelSafety
			for _, p := range cfg.Providers {
				if !p.Enabled || p.ID == llmCfg.ProviderID {
					continue
				}
				cand, ok := aiprovider.Resolve(ctx, st, p.ID, modelOverride)
				if !ok || !cand.IsConfigured() {
					continue
				}
				candSafety := EvaluateLLMChannelSafety(ctx, st, realm, prompt, cand)
				if !candSafety.SafeForSensitive {
					continue
				}
				if llmcompat.NormalizeProtocol(cand.Protocol) != llmcompat.ProtocolAgent {
					return cand, candSafety, false
				}
				if safeAgent == nil {
					cCopy := cand
					safeAgent = &cCopy
					safeAgentSafety = candSafety
				}
			}
			if safeAgent != nil {
				return *safeAgent, safeAgentSafety, false
			}
		}
	}

	return llmCfg, safety, true
}

func isPrivateOrMaskedEndpoint(rawURL, providerName string) bool {
	lowerName := strings.ToLower(strings.TrimSpace(providerName))
	if strings.Contains(lowerName, "脱敏") || strings.Contains(lowerName, "desensit") || strings.Contains(lowerName, "masked") {
		return true
	}
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".lan") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return false
}
