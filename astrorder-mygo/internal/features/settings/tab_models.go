package settings

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type providerPreset struct {
	ID       string
	Name     string
	Protocol string
	BaseURL  string
	Models   string
	Advanced bool
}

var aiProviderPresets = []providerPreset{
	{ID: "openai", Name: "OpenAI", Protocol: "openai", BaseURL: "https://api.openai.com/v1", Models: "gpt-5, gpt-4o, text-embedding-3-small"},
	{ID: "gemini", Name: "Google Gemini", Protocol: "gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta", Models: "gemini-2.5-pro, gemini-2.5-flash, text-embedding-004"},
	{ID: "deepseek", Name: "DeepSeek", Protocol: "openai", BaseURL: "https://api.deepseek.com/v1", Models: "deepseek-reasoner, deepseek-chat"},
	{ID: "qwen", Name: "通义千问", Protocol: "openai", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Models: "qwen3-max, qwen-plus, text-embedding-v3"},
	{ID: "openrouter", Name: "OpenRouter", Protocol: "openai", BaseURL: "https://openrouter.ai/api/v1", Models: "anthropic/claude-sonnet-4, google/gemini-2.5-pro"},
	{ID: "magpie", Name: "Magpie 网关", Protocol: "openai", BaseURL: "http://127.0.0.1:8045/v1", Models: "gpt-5, gemini-2.5-pro", Advanced: true},
	{ID: "opencodex", Name: "OpenCodeX 网关", Protocol: "openai", BaseURL: "http://127.0.0.1:8317/v1", Models: "gpt-5-codex, claude-sonnet-4", Advanced: true},
}

type modelsTabState struct {
	providersCfg api.AIProvidersConfig
	helperLLM    api.HelperLLMConfig
	kernels      map[string]any

	// Default & embedding drafts
	defaultMode       string // "agent" | "api"
	defaultProviderID string
	defaultModel      string
	defaultReasoning  string
	embedProviderID   string
	embedModel        string

	// Provider CRUD editor state
	editorOpen    bool
	editID        string
	editName      string
	editProtocol  string
	editBaseURL   string
	editAPIKey    string
	editModels    string
	editEnabled   bool
	editSensSafe  bool
	editSetDef    bool
	testResults   map[string]string
	helperTestMsg string

	// Advanced: LLM Gateway & Model Sync (UsageGatewaySettingsCard.tsx)
	gatewayType    string // opencodex | magpie
	gatewayMgmtURL string
	gatewayInfURL  string
	gatewayMasked  string
	syncTargets    []api.CapabilityTarget

	// Advanced: Browser Engine (BrowserEngineSettingsCard.tsx)
	browserEngine string // browser_use | fast_decision

	// Helper LLM draft
	helperBaseURL   string
	helperAPIKey    string
	helperModel     string
	helperReasoning string

	// Explicit two-step confirmation guard for controlled App Kernel restart
	// (NEVER triggers automatically; Sessiond daemon is strictly read-only).
	armAppRestart bool
	kernelOpMsg   string
}

func (p *Page) initModelsDefaults() {
	p.models = modelsTabState{
		defaultMode:      "api",
		defaultReasoning: "medium",
		editProtocol:     "openai",
		editEnabled:      true,
		gatewayType:      "opencodex",
		browserEngine:    "browser_use",
		helperReasoning:  "low",
		testResults:      make(map[string]string),
	}
}

func (p *Page) loadModelsAsync(svc ui.Services) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			cfg       api.AIProvidersConfig
			cfgErr    error
			hl        api.HelperLLMConfig
			hlErr     error
			ks        map[string]any
			ksErr     error
			gwCfg     api.AnalyticsGatewayConfig
			gwErr     error
			syncT     []api.CapabilityTarget
			syncErr   error
			beMap     map[string]any
			beErr     error
		)
		var wg sync.WaitGroup
		wg.Add(6)
		go func() {
			defer wg.Done()
			cfg, cfgErr = p.client.GetAIProviders(ctx)
		}()
		go func() {
			defer wg.Done()
			hl, hlErr = p.client.GetHelperLLMConfig(ctx)
		}()
		go func() {
			defer wg.Done()
			ks, ksErr = p.client.GetKernelsStatus(ctx)
		}()
		go func() {
			defer wg.Done()
			gwCfg, gwErr = p.client.GetAnalyticsConfig(ctx)
		}()
		go func() {
			defer wg.Done()
			syncT, syncErr = p.client.GetModelSyncTargets(ctx)
		}()
		go func() {
			defer wg.Done()
			beMap, beErr = p.client.GetBrowserEngineConfig(ctx)
		}()
		wg.Wait()

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabModels] = false
		if cfgErr == nil {
			p.inbox.providersCfg = cfg
			p.inbox.hasProviders = true
		}
		if hlErr == nil {
			p.inbox.helperLLM = hl
			p.inbox.hasHelperLLM = true
		}
		if ksErr == nil {
			p.inbox.kernelsStatus = ks
			p.inbox.hasKernels = true
		}
		if gwErr == nil {
			p.inbox.gatewayCfg = gwCfg
			p.inbox.hasGatewayCfg = true
		}
		if syncErr == nil && len(syncT) > 0 {
			p.inbox.syncTargets = syncT
			p.inbox.hasSyncTargets = true
		}
		if beErr == nil && beMap != nil {
			p.inbox.browserEngine = firstNonEmpty(mapString(beMap, "engine", "mode", "browser_engine"), "browser_use")
			p.inbox.hasBrowserEngine = true
		}
		if cfgErr != nil && hlErr != nil && ksErr != nil {
			p.inbox.tabErr[state.SettingsTabModels] = "加载模型与服务配置失败：" + cfgErr.Error()
		} else {
			delete(p.inbox.tabErr, state.SettingsTabModels)
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) drainModelsLocked() {
	if p.inbox.hasProviders {
		p.inbox.hasProviders = false
		p.models.providersCfg = p.inbox.providersCfg
		p.models.defaultProviderID = p.inbox.providersCfg.DefaultProviderID
		p.models.defaultModel = p.inbox.providersCfg.DefaultModel
		p.models.defaultReasoning = firstNonEmpty(p.inbox.providersCfg.DefaultReasoning, "medium")
		p.models.embedProviderID = p.inbox.providersCfg.EmbeddingProviderID
		p.models.embedModel = p.inbox.providersCfg.EmbeddingModel
		for _, pr := range p.inbox.providersCfg.Providers {
			if pr.ID == p.inbox.providersCfg.DefaultProviderID {
				if strings.EqualFold(pr.Protocol, "agent") {
					p.models.defaultMode = "agent"
				} else {
					p.models.defaultMode = "api"
				}
				break
			}
		}
	}
	if p.inbox.hasHelperLLM {
		p.inbox.hasHelperLLM = false
		p.models.helperLLM = p.inbox.helperLLM
		p.models.helperBaseURL = p.inbox.helperLLM.BaseURL
		p.models.helperModel = p.inbox.helperLLM.Model
		p.models.helperReasoning = firstNonEmpty(p.inbox.helperLLM.Reasoning, "low")
		p.models.helperAPIKey = ""
	}
	if p.inbox.hasKernels {
		p.inbox.hasKernels = false
		p.models.kernels = p.inbox.kernelsStatus
	}
	if p.inbox.hasGatewayCfg {
		p.inbox.hasGatewayCfg = false
		p.models.gatewayType = firstNonEmpty(p.inbox.gatewayCfg.GatewayType, "opencodex")
		p.models.gatewayMgmtURL = p.inbox.gatewayCfg.ManagementURL
		p.models.gatewayInfURL = p.inbox.gatewayCfg.InferenceURL
		p.models.gatewayMasked = firstNonEmpty(p.inbox.gatewayCfg.MaskedKey, p.inbox.gatewayCfg.MaskedManagementKey)
	}
	if p.inbox.hasSyncTargets {
		p.inbox.hasSyncTargets = false
		p.models.syncTargets = append([]api.CapabilityTarget(nil), p.inbox.syncTargets...)
	}
	if p.inbox.hasBrowserEngine {
		p.inbox.hasBrowserEngine = false
		p.models.browserEngine = firstNonEmpty(p.inbox.browserEngine, "browser_use")
	}
	for id, msg := range p.inbox.providerTestMsg {
		p.models.testResults[id] = msg
		delete(p.inbox.providerTestMsg, id)
	}
	if p.inbox.helperTestMsg != "" {
		p.models.helperTestMsg = p.inbox.helperTestMsg
		p.inbox.helperTestMsg = ""
	}
	if p.inbox.kernelOpMsg != "" {
		p.models.kernelOpMsg = p.inbox.kernelOpMsg
		p.inbox.kernelOpMsg = ""
	}
}

func (p *Page) upsertProviderAsync(patch api.AIProviderPatch, svc ui.Services) {
	if p.client == nil {
		id := firstNonEmpty(patch.ID, fmt.Sprintf("local-%d", len(p.models.providersCfg.Providers)+1))
		item := api.AIProviderPublic{
			ID:            id,
			Name:          patch.Name,
			Protocol:      patch.Protocol,
			BaseURL:       patch.BaseURL,
			Models:        patch.Models,
			Enabled:       patch.Enabled == nil || *patch.Enabled,
			SensitiveSafe: patch.SensitiveSafe != nil && *patch.SensitiveSafe,
			APIKeySet:     patch.APIKey != nil && *patch.APIKey != "",
		}
		if item.APIKeySet {
			item.MaskedKey = maskSecretToken(*patch.APIKey)
		}
		updated := false
		for i := range p.models.providersCfg.Providers {
			if p.models.providersCfg.Providers[i].ID == id {
				p.models.providersCfg.Providers[i] = item
				updated = true
				break
			}
		}
		if !updated {
			p.models.providersCfg.Providers = append(p.models.providersCfg.Providers, item)
		}
		p.models.editorOpen = false
		p.pushToast("已保存供应商："+patch.Name, state.ToastSuccess)
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		cfg, _, err := p.client.UpsertAIProvider(ctx, patch)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabModels] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabModels] = "保存供应商失败：" + err.Error()
		} else {
			p.inbox.providersCfg = cfg
			p.inbox.hasProviders = true
			delete(p.inbox.tabErr, state.SettingsTabModels)
			p.inbox.tabNotice[state.SettingsTabModels] = "AI 供应商配置已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("AI 供应商已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) deleteProviderAsync(id string, svc ui.Services) {
	if p.client == nil {
		next := make([]api.AIProviderPublic, 0, len(p.models.providersCfg.Providers))
		for _, pr := range p.models.providersCfg.Providers {
			if pr.ID != id {
				next = append(next, pr)
			}
		}
		p.models.providersCfg.Providers = next
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, err := p.client.DeleteAIProvider(ctx, id)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabModels] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabModels] = "删除供应商失败：" + err.Error()
		} else {
			p.inbox.providersCfg = cfg
			p.inbox.hasProviders = true
			p.inbox.tabNotice[state.SettingsTabModels] = "已删除供应商"
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) setDefaultProviderAsync(providerID, model, reasoning string, svc ui.Services) {
	if p.client == nil {
		p.models.providersCfg.DefaultProviderID = providerID
		p.models.providersCfg.DefaultModel = model
		p.models.providersCfg.DefaultReasoning = reasoning
		p.pushToast("已更新默认模型", state.ToastSuccess)
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, err := p.client.SetDefaultAIProvider(ctx, providerID, model, reasoning)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabModels] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabModels] = "设置默认模型失败：" + err.Error()
		} else {
			p.inbox.providersCfg = cfg
			p.inbox.hasProviders = true
			p.inbox.tabNotice[state.SettingsTabModels] = "全局默认模型已更新"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("默认模型已更新", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) setEmbeddingProviderAsync(providerID, model string, svc ui.Services) {
	if p.client == nil {
		p.models.providersCfg.EmbeddingProviderID = providerID
		p.models.providersCfg.EmbeddingModel = model
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, err := p.client.SetEmbeddingAIProvider(ctx, providerID, model)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabModels] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabModels] = "设置嵌入模型失败：" + err.Error()
		} else {
			p.inbox.providersCfg = cfg
			p.inbox.hasProviders = true
			p.inbox.tabNotice[state.SettingsTabModels] = "向量嵌入模型已更新"
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) testProviderAsync(pr api.AIProviderPublic, svc ui.Services) {
	if p.client == nil {
		p.models.testResults[pr.ID] = "离线模式：跳过网络探测"
		return
	}
	p.mu.Lock()
	p.inbox.providerTestMsg[pr.ID] = "正在测试连接…"
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := p.client.TestAIProvider(ctx, map[string]any{
			"id":       pr.ID,
			"protocol": pr.Protocol,
			"base_url": pr.BaseURL,
		})
		msg := "连接成功"
		if err != nil {
			msg = "测试失败：" + err.Error()
		} else if ok, found := mapBool(res, "ok"); found && !ok {
			msg = "测试未通过：" + firstNonEmpty(mapString(res, "error", "detail", "message"), "请检查密钥与地址")
		} else if lat := mapString(res, "latency_ms"); lat != "" {
			msg = "连接正常 (" + lat + "ms)"
		}
		p.mu.Lock()
		p.inbox.providerTestMsg[pr.ID] = msg
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) saveHelperLLMAsync(cfg api.HelperLLMConfig, svc ui.Services) {
	if p.client == nil {
		p.models.helperLLM = cfg
		p.models.helperLLM.Configured = true
		p.pushToast("已保存辅助小模型配置", state.ToastSuccess)
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveHelperLLMConfig(ctx, cfg)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabModels] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabModels] = "保存辅助小模型失败：" + err.Error()
		} else {
			p.inbox.helperLLM = saved
			p.inbox.hasHelperLLM = true
			p.inbox.tabNotice[state.SettingsTabModels] = "辅助小模型配置已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("辅助小模型已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) testHelperLLMAsync(cfg api.HelperLLMConfig, svc ui.Services) {
	if p.client == nil {
		p.models.helperTestMsg = "离线模式：跳过测试"
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := p.client.TestHelperLLM(ctx, cfg)
		msg := "辅助模型连通正常"
		if err != nil {
			msg = "测试失败：" + err.Error()
		} else if ok, found := mapBool(res, "ok"); found && !ok {
			msg = "测试未通过：" + mapString(res, "error", "detail")
		}
		p.mu.Lock()
		p.inbox.helperTestMsg = msg
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) saveAnalyticsGatewayAsync(svc ui.Services) {
	payload := map[string]any{
		"gateway_type":   p.models.gatewayType,
		"management_url": strings.TrimSpace(p.models.gatewayMgmtURL),
		"inference_url":  strings.TrimSpace(p.models.gatewayInfURL),
	}
	if p.client == nil {
		p.pushToast("网关配置已更新（离线）", state.ToastSuccess)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.UpdateAnalyticsConfig(ctx, payload)
		p.mu.Lock()
		if err != nil {
			p.inbox.tabErr[state.SettingsTabModels] = "保存模型网关失败：" + err.Error()
		} else {
			p.inbox.gatewayCfg = saved
			p.inbox.hasGatewayCfg = true
			p.inbox.tabNotice[state.SettingsTabModels] = "LLM 网关配置已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("LLM 网关配置已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) saveBrowserEngineAsync(engine string, svc ui.Services) {
	p.models.browserEngine = engine
	if p.client == nil {
		p.pushToast("已切换浏览器自动任务引擎", state.ToastInfo)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := p.client.SaveBrowserEngineConfig(ctx, map[string]any{"engine": engine})
		if err != nil {
			p.setTabStatus(state.SettingsTabModels, "保存浏览器引擎失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabModels, "", "浏览器自动任务引擎已更新")
		}
		svc.Invalidate()
	}()
}

func (p *Page) renderModelsTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	busy, _, _ := p.tabMeta(state.SettingsTabModels)
	isAdv := p.SettingsMode() == SettingsModeAdvanced
	st := tokensFor(pal)

	subtitle := "可直接对接已接入的 AI 助手引擎（免 API Key），或添加多个兼容 OpenAI / Gemini 协议的 AI 供应商"
	if isAdv {
		subtitle += "，并管理 LLM 网关同步、浏览器自动任务引擎与本地双内核状态"
	}
	settingsPageHeading(c, pal, "AI 供应商", subtitle, busy, func() {
		if braunButton(c, pal, "models-refresh-btn", btnSecondary, "refresh", "刷新", busy).Clicked() {
			p.ensureTabLoaded(state.SettingsTabModels, svc, true)
		}
	})

	// 1. 默认通用模型 (matching AiProvidersSettingsSection.tsx)
	stSectionBlock(c, pal, "models-defaults-section", "默认通用模型", "供会话摘要、复盘周报、会议纪要与轻量分析任务统一调用的全局默认推理模型", func() {
		effName := firstNonEmpty(p.models.providersCfg.EffectiveProviderName, p.models.defaultProviderID, "未配置")
		effModel := firstNonEmpty(p.models.providersCfg.EffectiveModel, p.models.defaultModel, "—")
		dot := st.okFg
		if !p.models.providersCfg.EffectiveConfigured && p.models.defaultModel == "" {
			dot = st.warnFg
		}
		braunPill(c, st.inputBg, pal.Ink, pal.Border, &dot, effName+" / "+effModel)
	}, func() {
		braunRow(c, pal, "models-mode-row", "接入方式", "无 API Key 时可直接复用本机已登录的 Agent 引擎；有 API Key 可指定任意供应商", func() {
			if next, changed := braunSegmented(c, pal, "models-mode-seg", []segOption{
				{Value: "agent", Label: "直连已接入 Agent（免 API Key）"},
				{Value: "api", Label: "使用 API 供应商"},
			}, p.models.defaultMode); changed {
				p.models.defaultMode = next
			}
		})

		ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.End).Children(func() {
			braunFieldInput(c, pal, "models-def-provider", "默认供应商 ID", "provider-id", &p.models.defaultProviderID, false)
			braunFieldInput(c, pal, "models-def-model", "默认模型名称", "gpt-5 / gemini-2.5-pro", &p.models.defaultModel, false)
			if braunButton(c, pal, "models-save-default", btnPrimary, "check", "保存默认模型", false).Clicked() {
				p.setDefaultProviderAsync(strings.TrimSpace(p.models.defaultProviderID), strings.TrimSpace(p.models.defaultModel), p.models.defaultReasoning, svc)
			}
		})

		braunRow(c, pal, "models-reasoning-row", "默认推理强度", "用于支持多档思考深度的推理模型（低 / 中 / 高 / 超高）", func() {
			if next, changed := braunSegmented(c, pal, "models-reasoning-seg", []segOption{
				{Value: "low", Label: "低"},
				{Value: "medium", Label: "中"},
				{Value: "high", Label: "高"},
				{Value: "xhigh", Label: "超高"},
			}, p.models.defaultReasoning); changed {
				p.models.defaultReasoning = next
			}
		})
	})

	// 2. 语义检索向量模型 (Embedding)
	stSectionBlock(c, pal, "models-embed-section", "语义检索向量模型（Embedding）", "用于识海记忆库、文档语义检索与历史会话召回的向量化模型", func() {
		effEmbed := firstNonEmpty(p.models.providersCfg.EffectiveEmbeddingModel, p.models.embedModel, "未配置")
		braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, "嵌入: "+effEmbed)
	}, func() {
		ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.End).Children(func() {
			braunFieldInput(c, pal, "models-emb-provider", "嵌入供应商 ID", "provider-id", &p.models.embedProviderID, false)
			braunFieldInput(c, pal, "models-emb-model", "嵌入模型名称", "text-embedding-3-small", &p.models.embedModel, false)
			if braunButton(c, pal, "models-save-embed", btnSecondary, "check", "保存嵌入模型", false).Clicked() {
				p.setEmbeddingProviderAsync(strings.TrimSpace(p.models.embedProviderID), strings.TrimSpace(p.models.embedModel), svc)
			}
		})
	})

	// 3. AI 供应商清单 & CRUD (matching AiProvidersSettingsSection.tsx)
	braunCard(c, pal, "models-providers-card", "AI 供应商清单", "支持 OpenAI 兼容、Gemini 与本地 Agent 网关协议（/api/v1/services/providers）", func() {
		btnLabel := "新增供应商"
		if p.models.editorOpen {
			btnLabel = "收起表单"
		}
		if braunButton(c, pal, "models-toggle-editor", btnAccent, "plus", btnLabel, false).Clicked() {
			if p.models.editorOpen {
				p.models.editorOpen = false
			} else {
				p.models.editorOpen = true
				p.models.editID = ""
				p.models.editName = ""
				p.models.editProtocol = "openai"
				p.models.editBaseURL = ""
				p.models.editAPIKey = ""
				p.models.editModels = ""
				p.models.editEnabled = true
				p.models.editSensSafe = false
				p.models.editSetDef = false
			}
		}
	}, func() {
		if p.models.editorOpen {
			p.renderProviderEditor(c, pal, isAdv, svc)
		}

		if len(p.models.providersCfg.Providers) == 0 {
			ui.Text(c, "尚未配置 AI 供应商。点击右上角「新增供应商」并选择常用预设即可快速接入。").
				FontSize(12.5).TextColor(pal.Subtle).Padding(6, 2)
		} else {
			for i, pr := range p.models.providersCfg.Providers {
				pr := pr
				p.renderProviderCard(c, pal, i, pr, svc)
			}
		}
	})

	// 4. Advanced sections (LLM Gateway, Browser Engine, Helper LLM, Dual Kernels)
	if !isAdv {
		stInlineNotice(c, pal, "models-adv-footer",
			"LLM 网关与模型同步、浏览器自动任务引擎、辅助小模型与本地双内核维护属于高级开发配置。",
			"切换到高级配置",
			func() { p.SetSettingsMode(SettingsModeAdvanced) },
		)
		return
	}

	// 4a. LLM 网关与模型同步 (UsageGatewaySettingsCard.tsx)
	braunCard(c, pal, "models-gateway-card", "LLM 网关与模型同步", "对接 OpenCodeX / Magpie 模型网关统一管理多环境推理端点与用量统计（/api/v1/analytics/config）", func() {
		if braunButton(c, pal, "models-gw-save", btnSecondary, "check", "保存网关", false).Clicked() {
			p.saveAnalyticsGatewayAsync(svc)
		}
	}, func() {
		braunRow(c, pal, "models-gw-type-row", "网关类型", "选择所接入的中转管理网关协议", func() {
			if next, changed := braunSegmented(c, pal, "models-gw-type-seg", []segOption{
				{Value: "opencodex", Label: "OpenCodeX"},
				{Value: "magpie", Label: "Magpie"},
			}, p.models.gatewayType); changed {
				p.models.gatewayType = next
			}
		})
		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunFieldInput(c, pal, "models-gw-mgmt", "管理接口 URL", "http://127.0.0.1:8317", &p.models.gatewayMgmtURL, false)
			braunFieldInput(c, pal, "models-gw-inf", "推理网关 URL", "http://127.0.0.1:8317/v1", &p.models.gatewayInfURL, false)
		})
		if len(p.models.syncTargets) > 0 || p.models.gatewayMasked != "" {
			ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				if p.models.gatewayMasked != "" {
					braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, "网关密钥: "+p.models.gatewayMasked)
				}
				for _, t := range p.models.syncTargets {
					braunPill(c, st.keyBg, pal.Ink, pal.Border, nil, "同步目标: "+firstNonEmpty(t.Name, t.ID))
				}
			})
		}
	})

	// 4b. 浏览器自动任务引擎 (BrowserEngineSettingsCard.tsx)
	braunCard(c, pal, "models-browser-engine-card", "浏览器自动任务引擎", "选择网页哨兵与自动化浏览器操作所使用的核心执行引擎（/api/v1/services/browser-engine）", nil, func() {
		braunRow(c, pal, "models-be-row", "默认自动化引擎", "Browser Use 适合复杂交互流程；决策模型极速引擎响应更快且 Token 开销更低", func() {
			if next, changed := braunSegmented(c, pal, "models-be-seg", []segOption{
				{Value: "browser_use", Label: "Browser Use"},
				{Value: "fast_decision", Label: "决策模型极速引擎"},
			}, p.models.browserEngine); changed {
				p.saveBrowserEngineAsync(next, svc)
			}
		})
	})

	// 4c. 辅助小模型配置 Helper LLM
	braunCard(c, pal, "models-helper-card", "辅助小模型 (Helper LLM)", "用于会话标题生成、快速摘要与轻量级后台任务（/api/v1/services/llm/config）", func() {
		if braunButton(c, pal, "models-helper-test", btnSecondary, "bolt", "测试辅助模型", false).Clicked() {
			p.testHelperLLMAsync(api.HelperLLMConfig{
				BaseURL:   strings.TrimSpace(p.models.helperBaseURL),
				APIKey:    strings.TrimSpace(p.models.helperAPIKey),
				Model:     strings.TrimSpace(p.models.helperModel),
				Reasoning: p.models.helperReasoning,
			}, svc)
		}
		if braunButton(c, pal, "models-helper-save", btnPrimary, "check", "保存辅助模型", false).Clicked() {
			p.saveHelperLLMAsync(api.HelperLLMConfig{
				BaseURL:   strings.TrimSpace(p.models.helperBaseURL),
				APIKey:    strings.TrimSpace(p.models.helperAPIKey),
				Model:     strings.TrimSpace(p.models.helperModel),
				Reasoning: p.models.helperReasoning,
			}, svc)
		}
	}, func() {
		if p.models.helperLLM.Configured {
			dot := st.okFg
			braunPill(c, st.okBg, st.okFg, st.okBorder, &dot, "已配置 · "+firstNonEmpty(p.models.helperLLM.MaskedKey, "Key 已保存"))
		}
		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunFieldInput(c, pal, "helper-base-url", "接口 Base URL", "https://api.openai.com/v1", &p.models.helperBaseURL, false)
			braunFieldInput(c, pal, "helper-model", "模型 ID", "gemini-2.5-flash / gpt-4o-mini", &p.models.helperModel, false)
		})
		braunFieldInput(c, pal, "helper-api-key", "API Key（留空保持原密钥不变）", "sk-...", &p.models.helperAPIKey, true)
		if p.models.helperTestMsg != "" {
			braunBanner(c, pal, "helper-test-msg", "info", p.models.helperTestMsg)
		}
	})

	// 4d. 本地双内核受控健康状态展示（严禁自动重启）
	braunCard(c, pal, "models-kernels-card", "本地双内核运行状态", "只读健康监测（绝不自动重启大小内核；重启大内核将中断会议录音，小内核更新须由托盘手动激活）", func() {
		if braunButton(c, pal, "models-kernels-refresh", btnSecondary, "refresh", "检测内核状态", false).Clicked() {
			p.ensureTabLoaded(state.SettingsTabModels, svc, true)
		}
	}, func() {
		appMap := mapSubMap(p.models.kernels, "app")
		daemonMap := mapSubMap(p.models.kernels, "daemon")

		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			p.renderKernelHealthTile(c, pal, "kernel-app", "大内核 (astrorder-app)", appMap, "提供 API 网关、Web 工作台与会议录音服务")
			p.renderKernelHealthTile(c, pal, "kernel-daemon", "小内核 (astrorder-sessiond)", daemonMap, "持久守护会话进程（仅托盘菜单「小内核 → 更新小内核」手动激活）")
		})

		if p.models.kernelOpMsg != "" {
			braunBanner(c, pal, "models-kernel-op-msg", "info", p.models.kernelOpMsg)
		}

		// Two-step explicit user confirmation for App Kernel controlled restart only.
		braunRow(c, pal, "models-kernel-guard-row", "受控大内核维护", "仅在确认当前无进行中的会议录音时手动触发；小内核禁止在此重启", func() {
			if !p.models.armAppRestart {
				if braunButton(c, pal, "models-arm-restart", btnSecondary, "alert-triangle", "申请重启大内核…", p.client == nil).Clicked() {
					p.models.armAppRestart = true
				}
			} else {
				if braunButton(c, pal, "models-cancel-restart", btnSecondary, "x", "取消", false).Clicked() {
					p.models.armAppRestart = false
				}
				if braunButton(c, pal, "models-confirm-restart", btnDanger, "refresh", "确认立即重启大内核", false).Clicked() {
					p.models.armAppRestart = false
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						res, err := p.client.StartKernelOperation(ctx, "app", "restart", true)
						msg := "已提交受控大内核重启任务"
						if err != nil {
							msg = "重启大内核失败：" + err.Error()
						} else if st := mapString(res, "status", "id"); st != "" {
							msg = "已提交受控大内核重启：" + st
						}
						p.mu.Lock()
						p.inbox.kernelOpMsg = msg
						p.mu.Unlock()
						svc.Invalidate()
					}()
				}
			}
		})
	})
}

func (p *Page) renderProviderEditor(c *ui.Context, pal theme.Palette, isAdv bool, svc ui.Services) {
	st := tokensFor(pal)
	title := "新增 AI 供应商"
	if p.models.editID != "" {
		title = "编辑 AI 供应商 · " + p.models.editID
	}
	ui.Column(c).
		Key("models-provider-editor").
		FillWidth().
		Padding(14).
		Gap(10).
		Radius(10).
		Background(st.inputBg).
		Border(1, st.orangeBar).
		Children(func() {
			ui.Text(c, title).FontSize(13).Bold().TextColor(pal.Ink)

			// Quick-fill preset chips matching AiProvidersSettingsSection.tsx
			if p.models.editID == "" {
				ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "常用预设：").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
					for _, pr := range aiProviderPresets {
						if pr.Advanced && !isAdv {
							continue
						}
						pr := pr
						if braunButton(c, pal, "prov-preset-"+pr.ID, btnSecondary, "", pr.Name, false).Clicked() {
							p.models.editName = pr.Name
							p.models.editProtocol = pr.Protocol
							p.models.editBaseURL = pr.BaseURL
							p.models.editModels = pr.Models
						}
					}
				})
			}

			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				braunFieldInput(c, pal, "prov-edit-name", "供应商名称", "OpenAI / Gemini / DeepSeek", &p.models.editName, false)
				braunFieldInput(c, pal, "prov-edit-url", "Base URL", "https://api.openai.com/v1", &p.models.editBaseURL, false)
			})
			braunRow(c, pal, "prov-edit-proto-row", "接口协议", "选择 API 协议类型", func() {
				if next, changed := braunSegmented(c, pal, "prov-edit-proto", []segOption{
					{Value: "openai", Label: "OpenAI"},
					{Value: "gemini", Label: "Gemini"},
					{Value: "agent", Label: "Agent"},
				}, p.models.editProtocol); changed {
					p.models.editProtocol = next
				}
			})
			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				braunFieldInput(c, pal, "prov-edit-key", "API Key", "sk-... (编辑时留空保持不变)", &p.models.editAPIKey, true)
				braunFieldInput(c, pal, "prov-edit-models", "模型列表（逗号分隔）", "gpt-5, gpt-4o, text-embedding-3-small", &p.models.editModels, false)
			})
			ui.Row(c).FillWidth().Wrap().Gap(14).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "启用").FontSize(12).TextColor(pal.Muted)
					if braunSwitch(c, pal, "prov-edit-enabled", "启用供应商", p.models.editEnabled, false) {
						p.models.editEnabled = !p.models.editEnabled
					}
				})
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "敏感项目安全").FontSize(12).TextColor(pal.Muted)
					if braunSwitch(c, pal, "prov-edit-sens", "敏感项目安全", p.models.editSensSafe, false) {
						p.models.editSensSafe = !p.models.editSensSafe
					}
				})
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "设为全局默认").FontSize(12).TextColor(pal.Muted)
					if braunSwitch(c, pal, "prov-edit-def", "设为默认供应商", p.models.editSetDef, false) {
						p.models.editSetDef = !p.models.editSetDef
					}
				})
			})
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if braunButton(c, pal, "prov-edit-cancel", btnSecondary, "", "取消", false).Clicked() {
					p.models.editorOpen = false
				}
				if braunButton(c, pal, "prov-edit-save", btnPrimary, "check", "保存供应商", strings.TrimSpace(p.models.editName) == "").Clicked() {
					en := p.models.editEnabled
					ss := p.models.editSensSafe
					patch := api.AIProviderPatch{
						ID:            p.models.editID,
						Name:          strings.TrimSpace(p.models.editName),
						Protocol:      p.models.editProtocol,
						BaseURL:       strings.TrimSpace(p.models.editBaseURL),
						Models:        splitCommaList(p.models.editModels),
						Enabled:       &en,
						SensitiveSafe: &ss,
						SetAsDefault:  p.models.editSetDef,
					}
					if k := strings.TrimSpace(p.models.editAPIKey); k != "" {
						patch.APIKey = &k
					}
					if patch.SetAsDefault && len(patch.Models) > 0 {
						patch.DefaultModel = patch.Models[0]
					}
					p.models.editorOpen = false
					p.upsertProviderAsync(patch, svc)
				}
			})
		})
}

func (p *Page) renderProviderCard(c *ui.Context, pal theme.Palette, idx int, pr api.AIProviderPublic, svc ui.Services) {
	st := tokensFor(pal)
	isDefault := pr.ID != "" && pr.ID == p.models.providersCfg.DefaultProviderID
	ui.Column(c).
		Key(fmt.Sprintf("models-prov-%d-%s", idx, pr.ID)).
		FillWidth().
		Padding(12, 14).
		Gap(8).
		Radius(10).
		Background(st.inputBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				dot := st.okFg
				if !pr.Enabled {
					dot = pal.Subtle
				}
				theme.StatusDot(c, dot, 8)
				ui.Text(c, firstNonEmpty(pr.Name, pr.ID)).FontSize(13.5).Bold().TextColor(pal.Ink)
				braunPill(c, st.keyBg, pal.Muted, pal.Border, nil, strings.ToUpper(firstNonEmpty(pr.Protocol, "openai")))
				if isDefault {
					braunPill(c, pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, "默认")
				}
				if pr.SensitiveSafe {
					braunPill(c, st.okBg, st.okFg, st.okBorder, nil, "安全可控")
				}
				ui.Box(c).Grow(1)
				if braunAccessButton(c, pal, "prov-test-"+pr.ID, btnSecondary, "bolt", "测试连接", "测试供应商 "+pr.Name, false).Clicked() {
					p.testProviderAsync(pr, svc)
				}
				if !isDefault {
					if braunAccessButton(c, pal, "prov-def-"+pr.ID, btnSecondary, "check", "设为默认", "设为默认 "+pr.Name, false).Clicked() {
						model := ""
						if len(pr.Models) > 0 {
							model = pr.Models[0]
						}
						p.setDefaultProviderAsync(pr.ID, model, p.models.defaultReasoning, svc)
					}
				}
				if braunAccessButton(c, pal, "prov-edit-"+pr.ID, btnSecondary, "edit", "编辑", "编辑供应商 "+pr.Name, false).Clicked() {
					p.models.editorOpen = true
					p.models.editID = pr.ID
					p.models.editName = pr.Name
					p.models.editProtocol = firstNonEmpty(pr.Protocol, "openai")
					p.models.editBaseURL = pr.BaseURL
					p.models.editAPIKey = ""
					p.models.editModels = strings.Join(pr.Models, ", ")
					p.models.editEnabled = pr.Enabled
					p.models.editSensSafe = pr.SensitiveSafe
					p.models.editSetDef = isDefault
				}
				if braunAccessButton(c, pal, "prov-del-"+pr.ID, btnDanger, "trash", "删除", "删除供应商 "+pr.Name, false).Clicked() {
					p.deleteProviderAsync(pr.ID, svc)
				}
			})

			ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
				if pr.BaseURL != "" {
					ui.Text(c, pr.BaseURL).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
				}
				keyText := "未设置 API Key"
				if pr.APIKeySet {
					keyText = "Key: " + firstNonEmpty(pr.MaskedKey, "••••")
				}
				ui.Text(c, keyText).Font("monospace").FontSize(11.5).TextColor(pal.Subtle)
			})

			if len(pr.Models) > 0 {
				ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
					for mi, m := range pr.Models {
						if mi >= 8 {
							braunPill(c, st.keyBg, pal.Subtle, pal.Border, nil, fmt.Sprintf("+%d 更多", len(pr.Models)-mi))
							break
						}
						braunPill(c, st.paperBg, pal.Ink, pal.Border, nil, m)
					}
				})
			}

			if msg := p.models.testResults[pr.ID]; msg != "" {
				braunBanner(c, pal, "prov-test-res-"+pr.ID, "info", msg)
			}
		})
}

func (p *Page) renderKernelHealthTile(c *ui.Context, pal theme.Palette, key, title string, info map[string]any, desc string) {
	st := tokensFor(pal)
	running, hasRunning := mapBool(info, "running", "healthy", "alive")
	statusText := "未连接 / 离线"
	dotCol := pal.Subtle
	if hasRunning && running {
		statusText = "运行中"
		dotCol = st.okFg
	} else if hasRunning && !running {
		statusText = "已停止"
		dotCol = st.dangerFg
	}
	ver := mapString(info, "version")
	pid := mapString(info, "pid")
	port := mapString(info, "port")

	ui.Column(c).
		Key(key).
		Grow(1).
		MinWidth(260).
		Padding(12, 14).
		Gap(6).
		Radius(10).
		Background(st.inputBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(13).Bold().TextColor(pal.Ink).Grow(1).MinWidth(0)
				braunPill(c, st.keyBg, pal.Ink, pal.Border, &dotCol, statusText)
			})
			ui.Text(c, desc).FontSize(11.5).LineHeight(1.45).TextColor(pal.Muted)
			var meta []string
			if ver != "" {
				meta = append(meta, "v"+strings.TrimPrefix(ver, "v"))
			}
			if pid != "" {
				meta = append(meta, "PID "+pid)
			}
			if port != "" {
				meta = append(meta, "Port "+port)
			}
			if len(meta) > 0 {
				ui.Text(c, strings.Join(meta, " · ")).Font("monospace").FontSize(11).TextColor(pal.Subtle)
			}
		})
}
