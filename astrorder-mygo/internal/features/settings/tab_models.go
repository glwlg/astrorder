package settings

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	defaultSystemOneURL   = "https://api.typesafe.ai/v1/systemone"
	defaultSystemOneModel = "jev-latest"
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

var modelSyncDefaultAgents = []string{"codex", "grok", "hermes", "antigravity"}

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
	editAgentID   string
	editModels    string
	editEnabled   bool
	editSensSafe  bool
	editSetDef    bool
	testResults   map[string]string
	helperTestMsg string

	// Decision Model / JEV / SystemOne (JevSettingsCard.tsx, /api/v1/services/jev/*)
	jevCfg         api.JevConfigView
	jevMode        string // "gateway" | "official"
	jevModel       string
	jevCustomURL   string
	jevCustomModel string
	jevAPIKey      string
	jevModels      []api.JevModelItem
	jevModelsErr   string
	jevTestOK      bool
	jevTestMsg     string
	jevBusy        bool

	// Advanced: LLM Gateway & Model Sync (UsageGatewaySettingsCard.tsx)
	gatewayType       string // opencodex | magpie
	gatewayMgmtURL    string
	gatewayInfURL     string
	gatewayAPIKey     string
	gatewayMgmtKey    string
	gatewayMasked     string
	gatewayMaskedMgmt string
	gatewayOverrides  map[string]*string
	syncTargets       []api.CapabilityTarget
	syncSelected      map[string]map[string]bool
	syncPreview       *api.ModelSyncPreview
	syncPreviewErr    string
	syncJobs          []api.ModelSyncJob
	syncBusy          bool

	// Advanced: Browser Engine (BrowserEngineSettingsCard.tsx)
	browserEngine string // browser_use | jev_ultrafast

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

func normalizeBrowserEngine(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "jev_ultrafast":
		return "jev_ultrafast"
	default:
		return "browser_use"
	}
}

func (p *Page) initModelsDefaults() {
	p.models = modelsTabState{
		defaultMode:      "api",
		defaultReasoning: "medium",
		editProtocol:     "openai",
		editEnabled:      true,
		jevMode:          "official",
		jevCustomURL:     defaultSystemOneURL,
		jevCustomModel:   defaultSystemOneModel,
		gatewayType:      "opencodex",
		gatewayOverrides: make(map[string]*string),
		syncSelected:     make(map[string]map[string]bool),
		browserEngine:    "browser_use",
		helperReasoning:  "low",
		testResults:      make(map[string]string),
	}
}

func (p *Page) loadModelsAsync() {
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
			syncJobs  []api.ModelSyncJob
			jobsErr   error
			beMap     map[string]any
			beErr     error
			jevCfg    api.JevConfigView
			jevErr    error
			jevMods   api.JevModelsResponse
			jevModErr error
		)
		var wg sync.WaitGroup
		wg.Add(8)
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
			syncJobs, jobsErr = p.client.ListModelSyncJobs(ctx)
		}()
		go func() {
			defer wg.Done()
			beMap, beErr = p.client.GetBrowserEngineConfig(ctx)
		}()
		go func() {
			defer wg.Done()
			jevCfg, jevErr = p.client.GetJevConfig(ctx)
			if jevErr == nil && (jevCfg.Mode == "gateway" || jevCfg.GatewayConfigured) {
				jevMods, jevModErr = p.client.GetJevModels(ctx)
			}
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
		if syncErr == nil {
			p.inbox.syncTargets = syncT
			p.inbox.hasSyncTargets = true
		}
		if jobsErr == nil {
			p.inbox.syncJobs = syncJobs
			p.inbox.hasSyncJobs = true
		}
		if beErr == nil && beMap != nil {
			p.inbox.browserEngine = normalizeBrowserEngine(mapString(beMap, "engine", "mode", "browser_engine"))
			p.inbox.hasBrowserEngine = true
		}
		if jevErr == nil {
			p.inbox.jevCfg = jevCfg
			p.inbox.hasJevCfg = true
			if jevCfg.Mode == "gateway" || jevCfg.GatewayConfigured {
				if jevModErr != nil {
					p.inbox.jevModelsErr = jevModErr.Error()
					p.inbox.jevModels = nil
				} else {
					p.inbox.jevModelsErr = ""
					p.inbox.jevModels = jevMods.Items
				}
				p.inbox.hasJevModels = true
			}
		}
		if cfgErr != nil && hlErr != nil && ksErr != nil {
			p.inbox.tabErr[state.SettingsTabModels] = "加载模型与服务配置失败：" + cfgErr.Error()
		} else {
			delete(p.inbox.tabErr, state.SettingsTabModels)
		}
		p.mu.Unlock()
		p.notifyAsync()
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
		p.models.gatewayMasked = p.inbox.gatewayCfg.MaskedKey
		p.models.gatewayMaskedMgmt = p.inbox.gatewayCfg.MaskedManagementKey
		p.models.gatewayAPIKey = ""
		p.models.gatewayMgmtKey = ""
		if p.models.gatewayOverrides == nil {
			p.models.gatewayOverrides = make(map[string]*string)
		}
		for tid, ov := range p.inbox.gatewayCfg.TargetOverrides {
			v := ov
			p.models.gatewayOverrides[tid] = &v
		}
	}
	if p.inbox.hasSyncTargets {
		p.inbox.hasSyncTargets = false
		p.models.syncTargets = append([]api.CapabilityTarget(nil), p.inbox.syncTargets...)
		if p.models.syncSelected == nil {
			p.models.syncSelected = make(map[string]map[string]bool)
		}
		if p.models.gatewayOverrides == nil {
			p.models.gatewayOverrides = make(map[string]*string)
		}
		for _, t := range p.models.syncTargets {
			if _, exists := p.models.gatewayOverrides[t.ID]; !exists {
				empty := ""
				p.models.gatewayOverrides[t.ID] = &empty
			}
		}
	}
	if p.inbox.hasSyncPreview {
		p.inbox.hasSyncPreview = false
		p.models.syncBusy = false
		p.models.syncPreview = p.inbox.syncPreview
		p.models.syncPreviewErr = p.inbox.syncPreviewErr
	}
	if p.inbox.hasSyncJobStarted {
		p.inbox.hasSyncJobStarted = false
		job := p.inbox.syncJobStarted
		p.models.syncJobs = append([]api.ModelSyncJob{job}, p.models.syncJobs...)
		if job.Status != "running" {
			p.models.syncBusy = false
		}
	}
	if p.inbox.hasSyncJobs {
		p.inbox.hasSyncJobs = false
		p.models.syncJobs = append([]api.ModelSyncJob(nil), p.inbox.syncJobs...)
		running := false
		for _, j := range p.models.syncJobs {
			if j.Status == "running" {
				running = true
				break
			}
		}
		if !running {
			p.models.syncBusy = false
		}
	}
	if p.inbox.hasJevCfg {
		p.inbox.hasJevCfg = false
		p.models.jevBusy = false
		p.models.jevCfg = p.inbox.jevCfg
		p.models.jevMode = firstNonEmpty(p.inbox.jevCfg.Mode, "official")
		p.models.jevModel = p.inbox.jevCfg.Model
		p.models.jevCustomURL = firstNonEmpty(p.inbox.jevCfg.CustomURL, p.inbox.jevCfg.DefaultURL, defaultSystemOneURL)
		p.models.jevCustomModel = firstNonEmpty(p.inbox.jevCfg.CustomModel, p.inbox.jevCfg.DefaultModel, defaultSystemOneModel)
		p.models.jevAPIKey = ""
	}
	if p.inbox.hasJevModels {
		p.inbox.hasJevModels = false
		p.models.jevModels = append([]api.JevModelItem(nil), p.inbox.jevModels...)
		p.models.jevModelsErr = p.inbox.jevModelsErr
	}
	if p.inbox.hasJevTest {
		p.inbox.hasJevTest = false
		p.models.jevBusy = false
		p.models.jevTestOK = p.inbox.jevTestOK
		p.models.jevTestMsg = p.inbox.jevTestMsg
	}
	if p.inbox.hasBrowserEngine {
		p.inbox.hasBrowserEngine = false
		p.models.browserEngine = normalizeBrowserEngine(p.inbox.browserEngine)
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

func (p *Page) providersForDefaultMode(mode string) []api.AIProviderPublic {
	wantAgent := strings.EqualFold(strings.TrimSpace(mode), "agent")
	var out []api.AIProviderPublic
	for _, pr := range p.models.providersCfg.Providers {
		isAgent := strings.EqualFold(strings.TrimSpace(pr.Protocol), "agent")
		if isAgent == wantAgent {
			out = append(out, pr)
		}
	}
	return out
}

func (p *Page) switchDefaultMode(nextMode string) {
	if nextMode != "agent" {
		nextMode = "api"
	}
	p.models.defaultMode = nextMode
	matches := p.providersForDefaultMode(nextMode)
	// Check whether current defaultProviderID already belongs to nextMode.
	for _, pr := range matches {
		if pr.ID == p.models.defaultProviderID {
			p.bumpUI()
			return
		}
	}
	// Select the first enabled matching provider (or first matching provider) and persist.
	var picked *api.AIProviderPublic
	for i := range matches {
		if matches[i].Enabled {
			picked = &matches[i]
			break
		}
	}
	if picked == nil && len(matches) > 0 {
		picked = &matches[0]
	}
	if picked != nil {
		model := ""
		if len(picked.Models) > 0 {
			model = picked.Models[0]
		}
		p.models.defaultProviderID = picked.ID
		p.models.defaultModel = model
		p.setDefaultProviderAsync(picked.ID, model, p.models.defaultReasoning)
		return
	}
	p.bumpUI()
}

func (p *Page) upsertProviderAsync(patch api.AIProviderPatch) {
	if p.client == nil {
		id := firstNonEmpty(patch.ID, fmt.Sprintf("local-%d", len(p.models.providersCfg.Providers)+1))
		item := api.AIProviderPublic{
			ID:            id,
			Name:          patch.Name,
			Protocol:      patch.Protocol,
			BaseURL:       patch.BaseURL,
			AgentID:       patch.AgentID,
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
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	p.bumpUI()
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
		p.notifyAsync()
	}()
}

func (p *Page) deleteProviderAsync(id string) {
	if p.client == nil {
		next := make([]api.AIProviderPublic, 0, len(p.models.providersCfg.Providers))
		for _, pr := range p.models.providersCfg.Providers {
			if pr.ID != id {
				next = append(next, pr)
			}
		}
		p.models.providersCfg.Providers = next
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	p.bumpUI()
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
		p.notifyAsync()
	}()
}

func (p *Page) setDefaultProviderAsync(providerID, model, reasoning string) {
	if p.client == nil {
		p.models.providersCfg.DefaultProviderID = providerID
		p.models.providersCfg.DefaultModel = model
		p.models.providersCfg.DefaultReasoning = reasoning
		p.pushToast("已更新默认模型", state.ToastSuccess)
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	p.bumpUI()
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
		p.notifyAsync()
	}()
}

func (p *Page) setEmbeddingProviderAsync(providerID, model string) {
	if p.client == nil {
		p.models.providersCfg.EmbeddingProviderID = providerID
		p.models.providersCfg.EmbeddingModel = model
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	p.bumpUI()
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
		p.notifyAsync()
	}()
}

// buildTestProviderPayload builds the exact JSON payload expected by POST /api/v1/services/providers/test
// (using canonical "provider_id" so backend loads persisted APIKey/AgentID/Models when testing saved providers).
func buildTestProviderPayload(pr api.AIProviderPublic) map[string]any {
	payload := map[string]any{
		"provider_id": pr.ID,
		"protocol":    pr.Protocol,
		"base_url":    pr.BaseURL,
	}
	if strings.TrimSpace(pr.AgentID) != "" {
		payload["agent_id"] = strings.TrimSpace(pr.AgentID)
	}
	if len(pr.Models) > 0 && strings.TrimSpace(pr.Models[0]) != "" {
		payload["model"] = strings.TrimSpace(pr.Models[0])
	}
	return payload
}

func (p *Page) testProviderPayloadAsync(resultKey string, payload map[string]any) {
	if p.client == nil {
		p.models.testResults[resultKey] = "离线模式：跳过网络探测"
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.providerTestMsg[resultKey] = "正在测试连接…"
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := p.client.TestAIProvider(ctx, payload)
		msg := "连接成功"
		if err != nil {
			msg = "测试失败：" + err.Error()
		} else if ok, found := mapBool(res, "ok"); found && !ok {
			msg = "测试未通过：" + firstNonEmpty(mapString(res, "error", "detail", "message"), "请检查密钥与地址")
		} else if lat := mapString(res, "latency_ms"); lat != "" {
			msg = "连接正常 (" + lat + "ms)"
		}
		p.mu.Lock()
		p.inbox.providerTestMsg[resultKey] = msg
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) testProviderAsync(pr api.AIProviderPublic) {
	p.testProviderPayloadAsync(pr.ID, buildTestProviderPayload(pr))
}

func (p *Page) testProviderEditorDraftAsync() {
	models := splitCommaList(p.models.editModels)
	payload := map[string]any{
		"protocol": strings.TrimSpace(p.models.editProtocol),
		"base_url": strings.TrimSpace(p.models.editBaseURL),
	}
	if id := strings.TrimSpace(p.models.editID); id != "" {
		payload["provider_id"] = id
	}
	if key := strings.TrimSpace(p.models.editAPIKey); key != "" {
		payload["api_key"] = key
	}
	if aid := strings.TrimSpace(p.models.editAgentID); aid != "" {
		payload["agent_id"] = aid
	}
	if len(models) > 0 {
		payload["model"] = models[0]
	}
	p.testProviderPayloadAsync("__editor__", payload)
}

func (p *Page) saveHelperLLMAsync(cfg api.HelperLLMConfig) {
	if p.client == nil {
		p.models.helperLLM = cfg
		p.models.helperLLM.Configured = true
		p.pushToast("已保存辅助小模型配置", state.ToastSuccess)
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabModels] = true
	p.mu.Unlock()
	p.bumpUI()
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
		p.notifyAsync()
	}()
}

func (p *Page) testHelperLLMAsync(cfg api.HelperLLMConfig) {
	if p.client == nil {
		p.models.helperTestMsg = "离线模式：跳过测试"
		p.bumpUI()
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
		p.notifyAsync()
	}()
}

// --- JEV / SystemOne Decision Model Handlers (/api/v1/services/jev/*) ---

func (p *Page) buildJevPatch(clearKey bool) map[string]any {
	mode := firstNonEmpty(p.models.jevMode, "official")
	if clearKey {
		return map[string]any{
			"mode":    "official",
			"api_key": nil,
		}
	}
	if mode == "gateway" {
		return map[string]any{
			"mode":  "gateway",
			"model": strings.TrimSpace(p.models.jevModel),
		}
	}
	defURL := firstNonEmpty(p.models.jevCfg.DefaultURL, defaultSystemOneURL)
	defModel := firstNonEmpty(p.models.jevCfg.DefaultModel, defaultSystemOneModel)
	u := strings.TrimSpace(p.models.jevCustomURL)
	if u == defURL {
		u = ""
	}
	m := strings.TrimSpace(p.models.jevCustomModel)
	if m == defModel {
		m = ""
	}
	patch := map[string]any{
		"mode":         "official",
		"custom_url":   u,
		"custom_model": m,
	}
	if k := strings.TrimSpace(p.models.jevAPIKey); k != "" {
		patch["api_key"] = k
	}
	return patch
}

func (p *Page) loadJevModelsAsync() {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := p.client.GetJevModels(ctx)
		p.mu.Lock()
		if err != nil {
			p.inbox.jevModels = nil
			p.inbox.jevModelsErr = err.Error()
		} else {
			p.inbox.jevModels = res.Items
			p.inbox.jevModelsErr = ""
		}
		p.inbox.hasJevModels = true
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) saveJevConfigAsync(clearKey bool) {
	patch := p.buildJevPatch(clearKey)
	if p.client == nil {
		p.models.jevCfg.Mode = firstNonEmpty(p.models.jevMode, "official")
		p.models.jevCfg.Model = strings.TrimSpace(p.models.jevModel)
		p.models.jevCfg.Configured = !clearKey
		p.pushToast("决策模型配置已保存（离线）", state.ToastSuccess)
		p.bumpUI()
		return
	}
	p.models.jevBusy = true
	p.models.jevTestMsg = ""
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		saved, err := p.client.SaveJevConfig(ctx, patch)
		p.mu.Lock()
		if err != nil {
			p.inbox.jevTestOK = false
			p.inbox.jevTestMsg = "保存决策模型配置失败：" + err.Error()
			p.inbox.hasJevTest = true
			p.inbox.tabErr[state.SettingsTabModels] = "保存决策模型配置失败：" + err.Error()
		} else {
			p.inbox.jevCfg = saved
			p.inbox.hasJevCfg = true
			delete(p.inbox.tabErr, state.SettingsTabModels)
			if clearKey {
				p.inbox.tabNotice[state.SettingsTabModels] = "已清除决策模型独立 Key"
			} else {
				p.inbox.tabNotice[state.SettingsTabModels] = "决策模型配置已保存"
			}
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) testJevConnectionAsync() {
	patch := p.buildJevPatch(false)
	if p.client == nil {
		p.models.jevTestOK = true
		p.models.jevTestMsg = "离线模式：跳过决策模型探测"
		p.bumpUI()
		return
	}
	p.models.jevBusy = true
	p.models.jevTestMsg = "正在测试决策模型连通性…"
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := p.client.TestJevConnection(ctx, patch)
		ok := err == nil
		msg := "决策模型连通性测试通过"
		if err != nil {
			msg = "决策模型测试失败：" + err.Error()
		} else if details := mapSubMap(res, "details"); details != nil {
			comp := mapString(details, "component")
			if conf, hasConf := mapFloat(details, "confidence"); hasConf && comp != "" {
				msg = fmt.Sprintf("连通正常 · 推荐组件 %s (置信度 %.0f%%)", comp, conf*100)
			} else if comp != "" {
				msg = "连通正常 · 推荐组件 " + comp
			}
		}
		p.mu.Lock()
		p.inbox.jevTestOK = ok
		p.inbox.jevTestMsg = msg
		p.inbox.hasJevTest = true
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

// --- LLM Gateway & Model Sync Handlers (/api/v1/analytics/config + /api/v1/model-sync/*) ---

func (p *Page) buildGatewayPayload() map[string]any {
	overrides := map[string]string{}
	for tid, ptr := range p.models.gatewayOverrides {
		if ptr != nil && strings.TrimSpace(*ptr) != "" {
			overrides[tid] = strings.TrimSpace(*ptr)
		}
	}
	payload := map[string]any{
		"gateway_type":     firstNonEmpty(p.models.gatewayType, "opencodex"),
		"management_url":   strings.TrimSpace(p.models.gatewayMgmtURL),
		"inference_url":    strings.TrimSpace(p.models.gatewayInfURL),
		"target_overrides": overrides,
	}
	if k := strings.TrimSpace(p.models.gatewayAPIKey); k != "" {
		payload["api_key"] = k
	}
	if p.models.gatewayType == "magpie" {
		if mk := strings.TrimSpace(p.models.gatewayMgmtKey); mk != "" {
			payload["management_key"] = mk
		}
	}
	return payload
}

func (p *Page) saveAnalyticsGatewayAsync() {
	payload := p.buildGatewayPayload()
	if p.client == nil {
		p.pushToast("网关配置已更新（离线）", state.ToastSuccess)
		p.bumpUI()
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
		p.notifyAsync()
	}()
}

func (p *Page) enabledAgentsForSyncTarget(t api.CapabilityTarget) []string {
	candidates := t.Agents
	if len(candidates) == 0 {
		candidates = modelSyncDefaultAgents
	}
	out := make([]string, 0, len(candidates))
	for _, a := range candidates {
		if p.store != nil && !p.store.IsAgentKindEnabled(a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (p *Page) buildModelSyncSelections(all bool) []api.ModelSyncSelection {
	var out []api.ModelSyncSelection
	for _, t := range p.models.syncTargets {
		avail := p.enabledAgentsForSyncTarget(t)
		if len(avail) == 0 {
			continue
		}
		if all {
			out = append(out, api.ModelSyncSelection{TargetID: t.ID, Agents: avail})
			continue
		}
		selMap := p.models.syncSelected[t.ID]
		var chosen []string
		for _, a := range avail {
			if selMap[a] {
				chosen = append(chosen, a)
			}
		}
		if len(chosen) > 0 {
			out = append(out, api.ModelSyncSelection{TargetID: t.ID, Agents: chosen})
		}
	}
	return out
}

func (p *Page) previewModelSyncAsync() {
	sels := p.buildModelSyncSelections(false)
	if len(sels) == 0 {
		p.pushToast("请先勾选至少一个同步目标与 Agent", state.ToastInfo)
		return
	}
	if p.client == nil {
		return
	}
	gwPayload := p.buildGatewayPayload()
	p.models.syncBusy = true
	p.models.syncPreviewErr = ""
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if saved, err := p.client.UpdateAnalyticsConfig(ctx, gwPayload); err == nil {
			p.mu.Lock()
			p.inbox.gatewayCfg = saved
			p.inbox.hasGatewayCfg = true
			p.mu.Unlock()
		}
		prev, err := p.client.PreviewModelSync(ctx, sels)
		p.mu.Lock()
		if err != nil {
			p.inbox.syncPreview = nil
			p.inbox.syncPreviewErr = "生成同步预览失败：" + err.Error()
			p.inbox.tabErr[state.SettingsTabModels] = "生成同步预览失败：" + err.Error()
		} else {
			cp := prev
			p.inbox.syncPreview = &cp
			p.inbox.syncPreviewErr = ""
		}
		p.inbox.hasSyncPreview = true
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) startModelSyncAsync(all bool) {
	sels := p.buildModelSyncSelections(all)
	if len(sels) == 0 {
		p.pushToast("没有可同步的目标或已启用 Agent", state.ToastInfo)
		return
	}
	if p.client == nil {
		return
	}
	gwPayload := p.buildGatewayPayload()
	p.models.syncBusy = true
	p.models.syncPreviewErr = ""
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if saved, err := p.client.UpdateAnalyticsConfig(ctx, gwPayload); err == nil {
			p.mu.Lock()
			p.inbox.gatewayCfg = saved
			p.inbox.hasGatewayCfg = true
			p.mu.Unlock()
		}
		job, err := p.client.StartModelSync(ctx, sels)
		if err != nil {
			p.mu.Lock()
			p.inbox.syncPreviewErr = "启动模型同步失败：" + err.Error()
			p.inbox.hasSyncPreview = true
			p.inbox.tabErr[state.SettingsTabModels] = "启动模型同步失败：" + err.Error()
			p.mu.Unlock()
			p.notifyAsync()
			return
		}
		p.mu.Lock()
		p.inbox.syncJobStarted = job
		p.inbox.hasSyncJobStarted = true
		p.inbox.tabNotice[state.SettingsTabModels] = "已启动模型同步任务：" + job.ID
		p.mu.Unlock()
		p.notifyAsync()
		if job.Status == "running" {
			p.pollModelSyncJobsAsync(job.ID)
		}
	}()
}

func (p *Page) pollModelSyncJobsAsync(opID string) {
	if p == nil || p.client == nil || opID == "" {
		return
	}
	p.mu.Lock()
	p.inbox.syncPollGen++
	gen := p.inbox.syncPollGen
	p.mu.Unlock()
	go func() {
		ticker := time.NewTicker(1200 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; i < 150; i++ {
			<-ticker.C
			p.mu.Lock()
			stale := p.inbox.syncPollGen != gen
			p.mu.Unlock()
			if stale {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			jobs, err := p.client.ListModelSyncJobs(ctx)
			cancel()
			if err != nil {
				continue
			}
			var matched *api.ModelSyncJob
			for idx := range jobs {
				if jobs[idx].ID == opID {
					cp := jobs[idx]
					matched = &cp
					break
				}
			}
			p.mu.Lock()
			p.inbox.syncJobs = jobs
			p.inbox.hasSyncJobs = true
			if matched != nil && matched.Status != "running" {
				switch matched.Status {
				case "success":
					p.inbox.tabNotice[state.SettingsTabModels] = fmt.Sprintf("模型同步已完成（%d 个目标）", len(matched.Targets))
				case "cancelled":
					p.inbox.tabNotice[state.SettingsTabModels] = "模型同步已取消"
				default:
					p.inbox.tabErr[state.SettingsTabModels] = "模型同步失败：" + firstNonEmpty(matched.Error, matched.Status)
				}
			}
			p.mu.Unlock()
			p.notifyAsync()
			if matched == nil || matched.Status != "running" {
				return
			}
		}
	}()
}

func (p *Page) cancelModelSyncJobAsync(opID string) {
	if p.client == nil || strings.TrimSpace(opID) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.client.CancelModelSyncJob(ctx, opID); err != nil {
			p.setTabStatus(state.SettingsTabModels, "取消模型同步失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabModels, "", "已发送取消模型同步请求")
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveBrowserEngineAsync(engine string) {
	norm := normalizeBrowserEngine(engine)
	prev := p.models.browserEngine
	p.models.browserEngine = norm
	p.bumpUI()
	if p.client == nil {
		p.pushToast("已切换浏览器自动任务引擎", state.ToastInfo)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := p.client.SaveBrowserEngineConfig(ctx, map[string]any{"engine": norm})
		if err != nil {
			p.mu.Lock()
			p.inbox.browserEngine = prev
			p.inbox.hasBrowserEngine = true
			p.inbox.tabErr[state.SettingsTabModels] = "保存浏览器引擎失败：" + err.Error()
			p.mu.Unlock()
		} else {
			p.mu.Lock()
			if savedEng := mapString(res, "engine"); savedEng != "" {
				p.inbox.browserEngine = normalizeBrowserEngine(savedEng)
				p.inbox.hasBrowserEngine = true
			}
			p.inbox.tabNotice[state.SettingsTabModels] = "浏览器自动任务引擎已更新"
			p.mu.Unlock()
		}
		p.notifyAsync()
	}()
}

func (p *Page) renderModelsTab(pal theme.Palette) {
	busy, _, _ := p.tabMeta(state.SettingsTabModels)
	isAdv := p.SettingsMode() == SettingsModeAdvanced
	st := tokensFor(pal)

	subtitle := "可直接对接已接入的 AI 助手引擎（免 API Key），或添加多个兼容 OpenAI / Gemini 协议的 AI 供应商"
	if isAdv {
		subtitle += "，并管理决策模型（JEV/SystemOne）、LLM 网关同步、浏览器自动任务引擎与本地双内核状态"
	}
	settingsPageHeading(pal, "AI 供应商", subtitle, busy, func() {
		braunButton(pal, "models-refresh-btn", btnSecondary, "refresh", "刷新", busy).OnClick(func() {
			p.ensureTabLoaded(state.SettingsTabModels, true)
			p.bumpUI()
		})
	})

	// 1. 默认通用模型 (matching AiProvidersSettingsSection.tsx)
	stSectionBlock(pal, "models-defaults-section", "默认通用模型", "供会话摘要、复盘周报、会议纪要与轻量分析任务统一调用的全局默认推理模型", func() {
		effName := firstNonEmpty(p.models.providersCfg.EffectiveProviderName, p.models.defaultProviderID, "未配置")
		effModel := firstNonEmpty(p.models.providersCfg.EffectiveModel, p.models.defaultModel, "—")
		dot := st.okFg
		if !p.models.providersCfg.EffectiveConfigured && p.models.defaultModel == "" {
			dot = st.warnFg
		}
		braunPill(st.inputBg, pal.Ink, pal.Border, &dot, effName+" / "+effModel)
	}, func() {
		braunRow(pal, "models-mode-row", "接入方式", "切换模式会自动匹配对应类型的默认供应商并持久化，也可下方手动指定模型", func() {
			braunSegmented(pal, "models-mode-seg", []segOption{
				{Value: "agent", Label: "直连已接入 Agent（免 API Key）"},
				{Value: "api", Label: "使用 API 供应商"},
			}, p.models.defaultMode, func(next string) {
				p.switchDefaultMode(next)
			})
		})

		modeProviders := p.providersForDefaultMode(p.models.defaultMode)
		if len(modeProviders) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text("当前模式可选供应商：").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))
				for _, pr := range modeProviders {
					pr := pr
					tone := btnSecondary
					if pr.ID == p.models.defaultProviderID {
						tone = btnAccent
					}
					braunButton(pal, "models-mode-pick-"+pr.ID, tone, "", firstNonEmpty(pr.Name, pr.ID), false).OnClick(func() {
						model := p.models.defaultModel
						if len(pr.Models) > 0 {
							model = pr.Models[0]
						}
						p.models.defaultProviderID = pr.ID
						p.models.defaultModel = model
						p.setDefaultProviderAsync(pr.ID, model, p.models.defaultReasoning)
					})
				}
			})
		} else {
			hint := "当前暂无 API 协议供应商，请点击下方「新增供应商」添加。"
			if p.models.defaultMode == "agent" {
				hint = "当前暂无 Agent 协议供应商，请点击下方「新增供应商」（协议选 Agent）对接本机已登录引擎。"
			}
			ui.Text(hint).Style(s.FontSize(11.5), s.TextColor(pal.Subtle))
		}

		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.End)).Children(func() {
			braunFieldInput(pal, "models-def-provider", "默认供应商 ID", "provider-id", &p.models.defaultProviderID, false)
			braunFieldInput(pal, "models-def-model", "默认模型名称", "gpt-5 / gemini-2.5-pro", &p.models.defaultModel, false)
			braunButton(pal, "models-save-default", btnPrimary, "check", "保存默认模型", false).OnClick(func() {
				p.setDefaultProviderAsync(strings.TrimSpace(p.models.defaultProviderID), strings.TrimSpace(p.models.defaultModel), p.models.defaultReasoning)
			})
		})

		braunRow(pal, "models-reasoning-row", "默认推理强度", "用于支持多档思考深度的推理模型（低 / 中 / 高 / 超高）", func() {
			braunSegmented(pal, "models-reasoning-seg", []segOption{
				{Value: "low", Label: "低"},
				{Value: "medium", Label: "中"},
				{Value: "high", Label: "高"},
				{Value: "xhigh", Label: "超高"},
			}, p.models.defaultReasoning, func(next string) {
				p.models.defaultReasoning = next
				p.bumpUI()
			})
		})
	})

	// 2. 语义检索向量模型 (Embedding)
	stSectionBlock(pal, "models-embed-section", "语义检索向量模型（Embedding）", "用于识海记忆库、文档语义检索与历史会话召回的向量化模型", func() {
		effEmbed := firstNonEmpty(p.models.providersCfg.EffectiveEmbeddingModel, p.models.embedModel, "未配置")
		braunPill(st.inputBg, pal.Muted, pal.Border, nil, "嵌入: "+effEmbed)
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.End)).Children(func() {
			braunFieldInput(pal, "models-emb-provider", "嵌入供应商 ID", "provider-id", &p.models.embedProviderID, false)
			braunFieldInput(pal, "models-emb-model", "嵌入模型名称", "text-embedding-3-small", &p.models.embedModel, false)
			braunButton(pal, "models-save-embed", btnSecondary, "check", "保存嵌入模型", false).OnClick(func() {
				p.setEmbeddingProviderAsync(strings.TrimSpace(p.models.embedProviderID), strings.TrimSpace(p.models.embedModel))
			})
		})
	})

	// 3. AI 供应商清单 & CRUD (matching AiProvidersSettingsSection.tsx)
	braunCard(pal, "models-providers-card", "AI 供应商清单", "支持 OpenAI 兼容、Gemini 与本地 Agent 网关协议（/api/v1/services/providers）", func() {
		btnLabel := "新增供应商"
		if p.models.editorOpen {
			btnLabel = "收起表单"
		}
		braunButton(pal, "models-toggle-editor", btnAccent, "plus", btnLabel, false).OnClick(func() {
			if p.models.editorOpen {
				p.models.editorOpen = false
			} else {
				p.models.editorOpen = true
				p.models.editID = ""
				p.models.editName = ""
				if p.models.defaultMode == "agent" {
					p.models.editProtocol = "agent"
				} else {
					p.models.editProtocol = "openai"
				}
				p.models.editBaseURL = ""
				p.models.editAPIKey = ""
				p.models.editAgentID = ""
				p.models.editModels = ""
				p.models.editEnabled = true
				p.models.editSensSafe = false
				p.models.editSetDef = false
				delete(p.models.testResults, "__editor__")
			}
			p.bumpUI()
		})
	}, func() {
		if p.models.editorOpen {
			p.renderProviderEditor(pal, isAdv)
		}

		if len(p.models.providersCfg.Providers) == 0 {
			ui.Text("尚未配置 AI 供应商。点击右上角「新增供应商」并选择常用预设即可快速接入。").
				Style(s.FontSize(12.5), s.TextColor(pal.Subtle), s.Padding(6, 2))
		} else {
			for i, pr := range p.models.providersCfg.Providers {
				pr := pr
				p.renderProviderCard(pal, i, pr)
			}
		}
	})

	// 4. Advanced sections (JEV/SystemOne Decision Model, LLM Gateway & Model Sync, Browser Engine, Helper LLM, Dual Kernels)
	if !isAdv {
		stInlineNotice(pal, "models-adv-footer",
			"决策模型（JEV/SystemOne）、LLM 网关与模型同步、浏览器自动任务引擎、辅助小模型与本地双内核维护属于高级开发配置。",
			"切换到高级配置",
			func() {
				p.SetSettingsMode(SettingsModeAdvanced)
				p.bumpUI()
			},
		)
		return
	}

	// 4a. 决策模型服务 (JEV / SystemOne — JevSettingsCard.tsx, /api/v1/services/jev/*)
	p.renderJevSettingsCard(pal)

	// 4b. LLM 网关与模型同步 (UsageGatewaySettingsCard.tsx)
	p.renderGatewayAndSyncCard(pal)

	// 5b. 浏览器自动任务引擎 (BrowserEngineSettingsCard.tsx — canonical enum "browser_use" | "jev_ultrafast")
	braunCard(pal, "models-browser-engine-card", "浏览器自动任务引擎", "选择网页哨兵与自动化浏览器操作所使用的核心执行引擎（/api/v1/services/browser/config）", nil, func() {
		braunRow(pal, "models-be-row", "默认自动化引擎", "Browser Use 适合复杂交互流程；决策模型极速引擎（jev_ultrafast）响应更快且 Token 开销更低", func() {
			braunSegmented(pal, "models-be-seg", []segOption{
				{Value: "browser_use", Label: "Browser Use"},
				{Value: "jev_ultrafast", Label: "决策模型极速引擎"},
			}, normalizeBrowserEngine(p.models.browserEngine), func(next string) {
				p.saveBrowserEngineAsync(next)
			})
		})
	})

	// 5c. 辅助小模型配置 Helper LLM
	braunCard(pal, "models-helper-card", "辅助小模型 (Helper LLM)", "用于会话标题生成、快速摘要与轻量级后台任务（/api/v1/services/llm/config）", func() {
		braunButton(pal, "models-helper-test", btnSecondary, "bolt", "测试辅助模型", false).OnClick(func() {
			p.testHelperLLMAsync(api.HelperLLMConfig{
				BaseURL:   strings.TrimSpace(p.models.helperBaseURL),
				APIKey:    strings.TrimSpace(p.models.helperAPIKey),
				Model:     strings.TrimSpace(p.models.helperModel),
				Reasoning: p.models.helperReasoning,
			})
		})
		braunButton(pal, "models-helper-save", btnPrimary, "check", "保存辅助模型", false).OnClick(func() {
			p.saveHelperLLMAsync(api.HelperLLMConfig{
				BaseURL:   strings.TrimSpace(p.models.helperBaseURL),
				APIKey:    strings.TrimSpace(p.models.helperAPIKey),
				Model:     strings.TrimSpace(p.models.helperModel),
				Reasoning: p.models.helperReasoning,
			})
		})
	}, func() {
		if p.models.helperLLM.Configured {
			dot := st.okFg
			braunPill(st.okBg, st.okFg, st.okBorder, &dot, "已配置 · "+firstNonEmpty(p.models.helperLLM.MaskedKey, "Key 已保存"))
		}
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			braunFieldInput(pal, "helper-base-url", "接口 Base URL", "https://api.openai.com/v1", &p.models.helperBaseURL, false)
			braunFieldInput(pal, "helper-model", "模型 ID", "gemini-2.5-flash / gpt-4o-mini", &p.models.helperModel, false)
		})
		braunFieldInput(pal, "helper-api-key", "API Key（留空保持原密钥不变）", "sk-...", &p.models.helperAPIKey, true)
		if p.models.helperTestMsg != "" {
			braunBanner(pal, "helper-test-msg", "info", p.models.helperTestMsg)
		}
	})

	// 5d. 本地双内核受控健康状态展示（严禁自动重启）
	braunCard(pal, "models-kernels-card", "本地双内核运行状态", "只读健康监测（绝不自动重启大小内核；重启大内核将中断会议录音，小内核更新须由托盘手动激活）", func() {
		braunButton(pal, "models-kernels-refresh", btnSecondary, "refresh", "检测内核状态", false).OnClick(func() {
			p.ensureTabLoaded(state.SettingsTabModels, true)
			p.bumpUI()
		})
	}, func() {
		appMap := mapSubMap(p.models.kernels, "app")
		daemonMap := mapSubMap(p.models.kernels, "daemon")

		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			p.renderKernelHealthTile(pal, "kernel-app", "大内核 (astrorder-app)", appMap, "提供 API 网关、Web 工作台与会议录音服务")
			p.renderKernelHealthTile(pal, "kernel-daemon", "小内核 (astrorder-sessiond)", daemonMap, "持久守护会话进程（仅托盘菜单「小内核 → 更新小内核」手动激活）")
		})

		if p.models.kernelOpMsg != "" {
			braunBanner(pal, "models-kernel-op-msg", "info", p.models.kernelOpMsg)
		}

		braunRow(pal, "models-kernel-guard-row", "受控大内核维护", "仅在确认当前无进行中的会议录音时手动触发；小内核禁止在此重启", func() {
			if !p.models.armAppRestart {
				braunButton(pal, "models-arm-restart", btnSecondary, "alert-triangle", "申请重启大内核…", p.client == nil).OnClick(func() {
					p.models.armAppRestart = true
					p.bumpUI()
				})
			} else {
				braunButton(pal, "models-cancel-restart", btnSecondary, "x", "取消", false).OnClick(func() {
					p.models.armAppRestart = false
					p.bumpUI()
				})
				braunButton(pal, "models-confirm-restart", btnDanger, "refresh", "确认立即重启大内核", false).OnClick(func() {
					p.models.armAppRestart = false
					p.bumpUI()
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
						p.notifyAsync()
					}()
				})
			}
		})
	})
}

func (p *Page) renderJevSettingsCard(pal theme.Palette) {
	st := tokensFor(pal)
	mode := firstNonEmpty(p.models.jevMode, "official")
	braunCard(pal, "models-jev-card", "决策模型服务 (SystemOne / JEV)", "驱动 jev_ultrafast 浏览器极速引擎、待发队列确认与秒级路由决策（/api/v1/services/jev/*）", func() {
		dot := pal.Subtle
		lbl := "未配置"
		if p.models.jevCfg.Configured {
			dot = st.okFg
			lbl = "已配置"
		}
		braunPill(st.inputBg, pal.Ink, pal.Border, &dot, lbl)
		braunButton(pal, "models-jev-test", btnSecondary, "bolt", "测试连通性", p.models.jevBusy).OnClick(func() {
			p.testJevConnectionAsync()
		})
		braunButton(pal, "models-jev-save", btnPrimary, "check", "保存决策模型", p.models.jevBusy).OnClick(func() {
			p.saveJevConfigAsync(false)
		})
	}, func() {
		braunRow(pal, "models-jev-mode-row", "决策模型连接方式", "支持通过当前 LLM 网关接入决策模型，或独立配置 SystemOne 兼容端点", func() {
			braunSegmented(pal, "models-jev-mode-seg", []segOption{
				{Value: "gateway", Label: "通过 LLM 网关"},
				{Value: "official", Label: "独立决策模型"},
			}, mode, func(next string) {
				p.models.jevMode = next
				p.models.jevTestMsg = ""
				if next == "gateway" && len(p.models.jevModels) == 0 {
					p.loadJevModelsAsync()
				}
				p.bumpUI()
			})
		})

		if mode == "gateway" {
			gwLabel := firstNonEmpty(p.models.jevCfg.GatewayType, p.models.gatewayType, "opencodex")
			gwURL := firstNonEmpty(p.models.jevCfg.GatewayURL, p.models.gatewayInfURL, "未配置推理网关 URL")
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				braunPill(st.inputBg, pal.Muted, pal.Border, nil, "网关: "+gwLabel+" · "+gwURL)
				braunButton(pal, "models-jev-refresh-models", btnSecondary, "refresh", "刷新决策模型", p.client == nil).OnClick(func() {
					p.loadJevModelsAsync()
					p.bumpUI()
				})
			})
			if len(p.models.jevModels) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("可选决策模型：").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))
					for _, m := range p.models.jevModels {
						m := m
						tone := btnSecondary
						if m.ID == p.models.jevModel {
							tone = btnAccent
						}
						braunButton(pal, "models-jev-pick-"+m.ID, tone, "", firstNonEmpty(m.Label, m.ID), false).OnClick(func() {
							p.models.jevModel = m.ID
							p.models.jevTestMsg = ""
							p.bumpUI()
						})
					}
				})
			}
			braunFieldInput(pal, "models-jev-gw-model", "网关决策模型 ID", "typesafe/jev-preview", &p.models.jevModel, false)
			if p.models.jevModelsErr != "" {
				braunBanner(pal, "models-jev-models-err", "warn", p.models.jevModelsErr)
			}
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunFieldInput(pal, "models-jev-url", "决策模型接口 URL", defaultSystemOneURL, &p.models.jevCustomURL, false)
				braunFieldInput(pal, "models-jev-model", "模型名称", defaultSystemOneModel, &p.models.jevCustomModel, false)
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.End)).Children(func() {
				braunFieldInput(pal, "models-jev-key", "决策模型 API Key（留空保留已保存 Key）", "sk-...", &p.models.jevAPIKey, true)
				if p.models.jevCfg.MaskedKey != "" {
					braunPill(st.okBg, st.okFg, st.okBorder, nil, "已保存: "+p.models.jevCfg.MaskedKey)
					braunButton(pal, "models-jev-clear-key", btnDanger, "trash", "清除独立 Key", p.models.jevBusy).OnClick(func() {
						p.saveJevConfigAsync(true)
					})
				}
			})
		}

		if p.models.jevTestMsg != "" {
			tone := "info"
			if !p.models.jevTestOK {
				tone = "error"
			}
			braunBanner(pal, "models-jev-test-banner", tone, p.models.jevTestMsg)
		}
	})
}

func (p *Page) renderGatewayAndSyncCard(pal theme.Palette) {
	st := tokensFor(pal)
	braunCard(pal, "models-gateway-card", "LLM 网关与模型同步", "对接 OpenCodeX / Magpie 网关管理密钥、目标端 URL 覆写并执行本机/WSL/SSH 模型目录同步（/api/v1/model-sync/*）", func() {
		braunButton(pal, "models-gw-save", btnSecondary, "check", "保存网关", false).OnClick(func() {
			p.saveAnalyticsGatewayAsync()
		})
		braunButton(pal, "models-sync-preview", btnSecondary, "search", "预览同步", p.models.syncBusy || p.client == nil).OnClick(func() {
			p.previewModelSyncAsync()
		})
		braunButton(pal, "models-sync-selected", btnPrimary, "send", "同步选中", p.models.syncBusy || p.client == nil).OnClick(func() {
			p.startModelSyncAsync(false)
		})
		braunButton(pal, "models-sync-all", btnAccent, "refresh", "一键全同步", p.models.syncBusy || p.client == nil || len(p.models.syncTargets) == 0).OnClick(func() {
			p.startModelSyncAsync(true)
		})
	}, func() {
		braunRow(pal, "models-gw-type-row", "网关类型", "选择所接入的中转管理网关协议", func() {
			braunSegmented(pal, "models-gw-type-seg", []segOption{
				{Value: "opencodex", Label: "OpenCodeX"},
				{Value: "magpie", Label: "Magpie"},
			}, p.models.gatewayType, func(next string) {
				p.models.gatewayType = next
				p.bumpUI()
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			braunFieldInput(pal, "models-gw-mgmt", "管理接口 URL", "http://127.0.0.1:8317", &p.models.gatewayMgmtURL, false)
			braunFieldInput(pal, "models-gw-inf", "推理网关 URL", "http://127.0.0.1:8317/v1", &p.models.gatewayInfURL, false)
		})
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			keyHint := "可选（留空保留已保存 Key）"
			if p.models.gatewayMasked != "" {
				keyHint = "已保存: " + p.models.gatewayMasked
			}
			braunFieldInput(pal, "models-gw-apikey", "网关 API Key", keyHint, &p.models.gatewayAPIKey, true)
			if p.models.gatewayType == "magpie" {
				mkHint := "管理页参数 k（留空保留）"
				if p.models.gatewayMaskedMgmt != "" {
					mkHint = "已保存: " + p.models.gatewayMaskedMgmt
				}
				braunFieldInput(pal, "models-gw-mgmtkey", "Management Key", mkHint, &p.models.gatewayMgmtKey, true)
			}
		})

		if len(p.models.syncTargets) > 0 {
			ui.Column().Key("models-sync-targets-list").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Text("同步目标与 Agent 选择（可按目标覆写推理网关 URL）").Style(s.FontSize(12), s.FontWeight(650), s.TextColor(pal.Ink))
				for ti, tgt := range p.models.syncTargets {
					tgt := tgt
					if p.models.gatewayOverrides == nil {
						p.models.gatewayOverrides = make(map[string]*string)
					}
					ovPtr, ok := p.models.gatewayOverrides[tgt.ID]
					if !ok || ovPtr == nil {
						empty := ""
						ovPtr = &empty
						p.models.gatewayOverrides[tgt.ID] = ovPtr
					}
					availAgents := p.enabledAgentsForSyncTarget(tgt)
					ui.Column().
						Key(fmt.Sprintf("models-sync-tgt-%d-%s", ti, tgt.ID)).
						Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Radius(9), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
						Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Text(firstNonEmpty(tgt.Name, tgt.ID)).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(pal.Ink))
								braunPill(st.keyBg, pal.Muted, pal.Border, nil, tgt.ID)
								ui.Box().Style(s.Grow(1))
								for _, ag := range availAgents {
									ag := ag
									checked := p.models.syncSelected[tgt.ID] != nil && p.models.syncSelected[tgt.ID][ag]
									tone := btnSecondary
									lbl := ag
									if checked {
										tone = btnAccent
										lbl = "✓ " + ag
									}
									braunButton(pal, fmt.Sprintf("models-sync-chk-%s-%s", tgt.ID, ag), tone, "", lbl, false).OnClick(func() {
										if p.models.syncSelected == nil {
											p.models.syncSelected = make(map[string]map[string]bool)
										}
										if p.models.syncSelected[tgt.ID] == nil {
											p.models.syncSelected[tgt.ID] = make(map[string]bool)
										}
										p.models.syncSelected[tgt.ID][ag] = !p.models.syncSelected[tgt.ID][ag]
										p.bumpUI()
									})
								}
							})
							braunFieldInput(pal, "models-sync-ov-"+tgt.ID, "目标端推理 URL 覆写（可选）", "留空使用默认推理网关 URL", ovPtr, false)
						})
				}
			})
		}

		if p.models.syncPreviewErr != "" {
			braunBanner(pal, "models-sync-prev-err", "error", p.models.syncPreviewErr)
		}
		if p.models.syncPreview != nil {
			prev := p.models.syncPreview
			summary := fmt.Sprintf("同步预览就绪：共 %d 个上游模型，覆盖 %d 个目标环境", prev.ModelCount, len(prev.Targets))
			if prev.CatalogFingerprint != "" {
				fp := prev.CatalogFingerprint
				if len(fp) > 12 {
					fp = fp[:12]
				}
				summary += "（目录指纹 " + fp + "）"
			}
			braunBanner(pal, "models-sync-prev-ok", "info", summary)
		}
		if len(p.models.syncJobs) > 0 {
			latest := p.models.syncJobs[0]
			jobTone := "info"
			if latest.Status == "failed" {
				jobTone = "error"
			}
			jobMsg := fmt.Sprintf("最近同步任务 %s · 状态：%s", latest.ID, latest.Status)
			if latest.Error != "" {
				jobMsg += " · " + latest.Error
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					braunBanner(pal, "models-sync-job-latest", jobTone, jobMsg)
				})
				if latest.Status == "running" {
					braunButton(pal, "models-sync-cancel", btnDanger, "x", "取消同步", false).OnClick(func() {
						p.cancelModelSyncJobAsync(latest.ID)
					})
				}
			})
		}
	})
}

func (p *Page) renderProviderEditor(pal theme.Palette, isAdv bool) {
	st := tokensFor(pal)
	title := "新增 AI 供应商"
	if p.models.editID != "" {
		title = "编辑 AI 供应商 · " + p.models.editID
	}
	ui.Column().
		Key("models-provider-editor").
		Style(s.Width(s.Fill), s.Padding(14), s.Gap(10), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(st.orangeBar)).
		Children(func() {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink))

			if p.models.editID == "" {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("常用预设：").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))
					for _, pr := range aiProviderPresets {
						if pr.Advanced && !isAdv {
							continue
						}
						pr := pr
						braunButton(pal, "prov-preset-"+pr.ID, btnSecondary, "", pr.Name, false).OnClick(func() {
							p.models.editName = pr.Name
							p.models.editProtocol = pr.Protocol
							p.models.editBaseURL = pr.BaseURL
							p.models.editModels = pr.Models
							p.bumpUI()
						})
					}
				})
			}

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunFieldInput(pal, "prov-edit-name", "供应商名称", "OpenAI / Gemini / DeepSeek", &p.models.editName, false, p.bumpInput)
				if p.models.editProtocol == "agent" {
					braunFieldInput(pal, "prov-edit-agent", "对接 Agent ID", "agent-codex-local", &p.models.editAgentID, false)
				} else {
					braunFieldInput(pal, "prov-edit-url", "Base URL", "https://api.openai.com/v1", &p.models.editBaseURL, false)
				}
			})
			braunRow(pal, "prov-edit-proto-row", "接口协议", "选择 API 协议类型", func() {
				braunSegmented(pal, "prov-edit-proto", []segOption{
					{Value: "openai", Label: "OpenAI"},
					{Value: "gemini", Label: "Gemini"},
					{Value: "agent", Label: "Agent"},
				}, p.models.editProtocol, func(next string) {
					p.models.editProtocol = next
					p.bumpUI()
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				if p.models.editProtocol != "agent" {
					braunFieldInput(pal, "prov-edit-key", "API Key", "sk-... (编辑时留空保持不变)", &p.models.editAPIKey, true)
				}
				braunFieldInput(pal, "prov-edit-models", "模型列表（逗号分隔）", "gpt-5, gpt-4o, text-embedding-3-small", &p.models.editModels, false)
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(14), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("启用").Style(s.FontSize(12), s.TextColor(pal.Muted))
					braunSwitch(pal, "prov-edit-enabled", "启用供应商", p.models.editEnabled, false, func() {
						p.models.editEnabled = !p.models.editEnabled
						p.bumpUI()
					})
				})
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("敏感项目安全").Style(s.FontSize(12), s.TextColor(pal.Muted))
					braunSwitch(pal, "prov-edit-sens", "敏感项目安全", p.models.editSensSafe, false, func() {
						p.models.editSensSafe = !p.models.editSensSafe
						p.bumpUI()
					})
				})
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("设为全局默认").Style(s.FontSize(12), s.TextColor(pal.Muted))
					braunSwitch(pal, "prov-edit-def", "设为默认供应商", p.models.editSetDef, false, func() {
						p.models.editSetDef = !p.models.editSetDef
						p.bumpUI()
					})
				})
			})
			if msg := p.models.testResults["__editor__"]; msg != "" {
				braunBanner(pal, "prov-edit-test-res", "info", msg)
			}
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				braunButton(pal, "prov-edit-test", btnSecondary, "bolt", "测试当前配置", false).OnClick(func() {
					p.testProviderEditorDraftAsync()
				})
				braunButton(pal, "prov-edit-cancel", btnSecondary, "", "取消", false).OnClick(func() {
					p.models.editorOpen = false
					p.bumpUI()
				})
				braunButton(pal, "prov-edit-save", btnPrimary, "check", "保存供应商", p.bindInputDisabled(func() bool {
					return strings.TrimSpace(p.models.editName) == ""
				})).OnClick(func() {
					en := p.models.editEnabled
					ss := p.models.editSensSafe
					patch := api.AIProviderPatch{
						ID:            p.models.editID,
						Name:          strings.TrimSpace(p.models.editName),
						Protocol:      p.models.editProtocol,
						BaseURL:       strings.TrimSpace(p.models.editBaseURL),
						AgentID:       strings.TrimSpace(p.models.editAgentID),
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
					p.upsertProviderAsync(patch)
				})
			})
		})
}

func (p *Page) renderProviderCard(pal theme.Palette, idx int, pr api.AIProviderPublic) {
	st := tokensFor(pal)
	isDefault := pr.ID != "" && pr.ID == p.models.providersCfg.DefaultProviderID
	ui.Column().
		Key(fmt.Sprintf("models-prov-%d-%s", idx, pr.ID)).
		Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				dot := st.okFg
				if !pr.Enabled {
					dot = pal.Subtle
				}
				theme.StatusDot(dot, 8)
				ui.Text(firstNonEmpty(pr.Name, pr.ID)).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
				braunPill(st.keyBg, pal.Muted, pal.Border, nil, strings.ToUpper(firstNonEmpty(pr.Protocol, "openai")))
				if isDefault {
					braunPill(pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, "默认")
				}
				if pr.SensitiveSafe {
					braunPill(st.okBg, st.okFg, st.okBorder, nil, "安全可控")
				}
				ui.Box().Style(s.Grow(1))
				braunAccessButton(pal, "prov-test-"+pr.ID, btnSecondary, "bolt", "测试连接", "测试供应商 "+pr.Name, false).OnClick(func() {
					p.testProviderAsync(pr)
				})
				if !isDefault {
					braunAccessButton(pal, "prov-def-"+pr.ID, btnSecondary, "check", "设为默认", "设为默认 "+pr.Name, false).OnClick(func() {
						model := ""
						if len(pr.Models) > 0 {
							model = pr.Models[0]
						}
						p.setDefaultProviderAsync(pr.ID, model, p.models.defaultReasoning)
					})
				}
				braunAccessButton(pal, "prov-edit-"+pr.ID, btnSecondary, "edit", "编辑", "编辑供应商 "+pr.Name, false).OnClick(func() {
					p.models.editorOpen = true
					p.models.editID = pr.ID
					p.models.editName = pr.Name
					p.models.editProtocol = firstNonEmpty(pr.Protocol, "openai")
					p.models.editBaseURL = pr.BaseURL
					p.models.editAPIKey = ""
					p.models.editAgentID = pr.AgentID
					p.models.editModels = strings.Join(pr.Models, ", ")
					p.models.editEnabled = pr.Enabled
					p.models.editSensSafe = pr.SensitiveSafe
					p.models.editSetDef = isDefault
					delete(p.models.testResults, "__editor__")
					p.bumpUI()
				})
				braunAccessButton(pal, "prov-del-"+pr.ID, btnDanger, "trash", "删除", "删除供应商 "+pr.Name, false).OnClick(func() {
					p.deleteProviderAsync(pr.ID)
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
				if pr.BaseURL != "" {
					ui.Text(pr.BaseURL).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Muted))
				}
				if pr.AgentID != "" {
					ui.Text("Agent: "+pr.AgentID).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Muted))
				}
				keyText := "未设置 API Key"
				if pr.APIKeySet {
					keyText = "Key: " + firstNonEmpty(pr.MaskedKey, "••••")
				} else if strings.EqualFold(pr.Protocol, "agent") {
					keyText = "免 API Key（Agent 直连）"
				}
				ui.Text(keyText).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Subtle))
			})

			if len(pr.Models) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
					for mi, m := range pr.Models {
						if mi >= 8 {
							braunPill(st.keyBg, pal.Subtle, pal.Border, nil, fmt.Sprintf("+%d 更多", len(pr.Models)-mi))
							break
						}
						braunPill(st.paperBg, pal.Ink, pal.Border, nil, m)
					}
				})
			}

			if msg := p.models.testResults[pr.ID]; msg != "" {
				braunBanner(pal, "prov-test-res-"+pr.ID, "info", msg)
			}
		})
}

func (p *Page) renderKernelHealthTile(pal theme.Palette, key, title string, info map[string]any, desc string) {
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

	ui.Column().
		Key(key).
		Style(s.Grow(1), s.MinWidth(260), s.Padding(12, 14), s.Gap(6), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
				braunPill(st.keyBg, pal.Ink, pal.Border, &dotCol, statusText)
			})
			ui.Text(desc).Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(pal.Muted))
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
				ui.Text(strings.Join(meta, " · ")).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Subtle))
			}
		})
}
