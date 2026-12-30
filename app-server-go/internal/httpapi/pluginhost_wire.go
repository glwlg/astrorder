package httpapi

import (
	"context"
	"net"
	"strings"

	"astrorder.dev/app-server/internal/agentapi"
	"astrorder.dev/app-server/internal/bots"
	"astrorder.dev/app-server/internal/capabilities"
	"astrorder.dev/app-server/internal/colab"
	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/learning"
	"astrorder.dev/app-server/internal/mcpgateway"
	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/websentinel"
)

type pluginHostAgentAdapter struct {
	mgr *pluginhost.Manager
}

func (a *pluginHostAgentAdapter) ListAgentCapabilities(ctx context.Context) []agentapi.ExtensionCapability {
	if a == nil || a.mgr == nil {
		return nil
	}
	raw := a.mgr.ListAgentCapabilities(ctx)
	out := make([]agentapi.ExtensionCapability, 0, len(raw))
	for _, c := range raw {
		out = append(out, agentapi.ExtensionCapability{
			PluginID:       c.PluginID,
			PluginName:     c.PluginName,
			CapabilityID:   c.CapabilityID,
			FullID:         c.FullID,
			CLIAlias:       append([]string(nil), c.CLIAlias...),
			Summary:        c.Summary,
			InputSchema:    c.InputSchema,
			RequiresCaller: c.RequiresCaller,
		})
	}
	return out
}

func (a *pluginHostAgentAdapter) InvokeAgentCapability(ctx context.Context, pluginID, capID string, payload map[string]any) (any, error) {
	if a == nil || a.mgr == nil {
		return nil, agentapi.NewAgentApiError("unavailable", "Extension host is not configured")
	}
	return a.mgr.InvokeAgentCapability(ctx, pluginID, capID, payload)
}

func (a *pluginHostAgentAdapter) ResolveCLIAlias(ctx context.Context, alias []string) (string, string, bool) {
	if a == nil || a.mgr == nil {
		return "", "", false
	}
	pid, cid, _, ok := a.mgr.ResolveCLIAlias(ctx, alias)
	return pid, cid, ok
}

type pluginHostFailureSignalsAdapter struct {
	mgr *pluginhost.Manager
}

func (a *pluginHostFailureSignalsAdapter) CollectFailureSignals(ctx context.Context, workspace, connectionID, sessionID string, limit int) []learning.ExternalFailureSignal {
	if a == nil || a.mgr == nil {
		return nil
	}
	items := a.mgr.CollectSignals(ctx, "workspace.failure_signals", pluginhost.SignalQuery{
		Workspace:    workspace,
		ConnectionID: connectionID,
		SessionID:    sessionID,
		Limit:        limit,
	})
	out := make([]learning.ExternalFailureSignal, 0, len(items))
	for _, item := range items {
		source := strings.TrimSpace(item.Kind)
		if source == "" {
			source = strings.TrimSpace(item.SourcePlugin)
		}
		if source == "" {
			source = "extension"
		}
		out = append(out, learning.ExternalFailureSignal{
			Source:    source,
			Title:     item.Title,
			Detail:    item.Detail,
			Timestamp: item.Timestamp,
		})
	}
	return out
}

func bindPluginHost(ctx context.Context, mgr *pluginhost.Manager, agentHandler any, capabilitiesHandler any) {
	if mgr == nil {
		return
	}
	if binder, ok := agentHandler.(interface {
		SetExtensions(agentapi.ExtensionDispatcher)
	}); ok {
		binder.SetExtensions(&pluginHostAgentAdapter{mgr: mgr})
	}
	if skillBinder, ok := capabilitiesHandler.(interface {
		SetPluginSkillProvider(capabilities.PluginSkillProvider)
	}); ok {
		skillBinder.SetPluginSkillProvider(capabilities.PluginSkillProviderFunc(func(ctx context.Context) []capabilities.PluginSkill {
			entries := mgr.ListEnabledSkills(ctx)
			out := make([]capabilities.PluginSkill, 0, len(entries))
			for _, e := range entries {
				out = append(out, capabilities.PluginSkill{
					PluginID:    e.PluginID,
					Name:        e.Name,
					DisplayName: e.DisplayName,
					Description: e.Description,
					Content:     e.Content,
				})
			}
			return out
		}))
	}
	if syncer, ok := capabilitiesHandler.(interface {
		TriggerAutoSync(context.Context)
	}); ok {
		syncCtx := ctx
		if syncCtx == nil {
			syncCtx = context.Background()
		}
		mgr.SetOnSkillsChanged(func() {
			syncer.TriggerAutoSync(syncCtx)
		})
	}
}

func bindPluginMCPGateway(ctx context.Context, mgr *pluginhost.Manager, mcpGatewayHandler any) {
	if mgr == nil || mcpGatewayHandler == nil {
		return
	}
	binder, ok := mcpGatewayHandler.(interface {
		SetPluginMCPProvider(mcpgateway.PluginMCPProvider)
		TriggerPluginMCPSync(context.Context)
	})
	if !ok {
		return
	}
	syncCtx := ctx
	if syncCtx == nil {
		syncCtx = context.Background()
	}
	binder.SetPluginMCPProvider(mcpgateway.PluginMCPProviderFunc(func(lookupCtx context.Context) []mcpgateway.PluginManagedMCP {
		entries := mgr.ListEnabledMCPServers(lookupCtx)
		out := make([]mcpgateway.PluginManagedMCP, 0, len(entries))
		for _, e := range entries {
			headers := make(map[string]string, len(e.Headers))
			for k, v := range e.Headers {
				headers[k] = v
			}
			staticHeaders := make(map[string]string, len(e.StaticHeaders))
			for k, v := range e.StaticHeaders {
				staticHeaders[k] = v
			}
			out = append(out, mcpgateway.PluginManagedMCP{
				PluginID:      e.PluginID,
				PluginName:    e.PluginName,
				Slug:          e.Slug,
				DisplayName:   e.DisplayName,
				Description:   e.Description,
				UpstreamURL:   e.UpstreamURL,
				Headers:       headers,
				StaticHeaders: staticHeaders,
				RequireAuth:   e.RequireAuth,
				AutoDispatch:  e.AutoDispatch,
				Agents:        append([]string(nil), e.Agents...),
				Configured:    e.Configured,
				MissingFields: append([]string(nil), e.MissingFields...),
			})
		}
		return out
	}))
	mgr.SetOnMCPChanged(func() {
		binder.TriggerPluginMCPSync(syncCtx)
	})
	binder.TriggerPluginMCPSync(syncCtx)
}

func normalizeLoopbackHostBaseURL(rawBaseURL, listenAddr string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawBaseURL), "/")
	if trimmed != "" {
		return trimmed
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil || port == "" {
		return ""
	}
	switch strings.Trim(host, "[]") {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

type colabBotDispatcherAdapter struct {
	bots *bots.Service
}

func (a *colabBotDispatcherAdapter) ListBots(ctx context.Context) ([]colab.BotOption, error) {
	if a == nil || a.bots == nil {
		return []colab.BotOption{}, nil
	}
	summaries, err := a.bots.ListSummaries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]colab.BotOption, 0, len(summaries))
	for _, b := range summaries {
		out = append(out, colab.BotOption{
			ID:             b.ID,
			Slug:           b.Slug,
			Name:           b.Name,
			Description:    b.Description,
			Icon:           b.Icon,
			Workspace:      b.Workspace,
			ConnectionID:   b.ConnectionID,
			DefaultAgentID: b.DefaultAgentID,
			DefaultModel:   b.DefaultModel,
			Tags:           append([]string(nil), b.Tags...),
		})
	}
	return out, nil
}

func (a *colabBotDispatcherAdapter) DispatchBot(ctx context.Context, req colab.BotDispatchRequest) (*colab.BotDispatchResult, error) {
	if a == nil || a.bots == nil {
		return nil, colab.ErrInvalid
	}
	resp, err := a.bots.Invoke(ctx, bots.InvokeRequest{
		Bot:                req.Bot,
		OperationID:        req.OperationID,
		Title:              req.Title,
		Prompt:             req.Prompt,
		CallerSessionKey:   req.CallerSessionKey,
		CallerWorkspace:    req.CallerWorkspace,
		CallerConnectionID: req.CallerConnectionID,
	})
	if err != nil {
		return nil, err
	}
	var sessionID, agentID, workspace, connID string
	if resp.Session != nil {
		sessionID, _ = resp.Session["id"].(string)
		agentID, _ = resp.Session["agent_id"].(string)
		workspace, _ = resp.Session["workspace"].(string)
		connID, _ = resp.Session["connection_id"].(string)
	}
	if workspace == "" {
		workspace = resp.Bot.Workspace
	}
	if connID == "" {
		connID = resp.Bot.ConnectionID
	}
	sessionKey := ""
	if agentID != "" && sessionID != "" {
		sessionKey = agentID + "::" + sessionID
	}
	return &colab.BotDispatchResult{
		BotID:        resp.Bot.ID,
		BotName:      resp.Bot.Name,
		BotJobID:     resp.JobID,
		SessionID:    sessionID,
		AgentID:      agentID,
		SessionKey:   sessionKey,
		Workspace:    workspace,
		ConnectionID: connID,
	}, nil
}

type imBridgeBotDispatcherAdapter struct {
	bots *bots.Service
}

func (a *imBridgeBotDispatcherAdapter) ListBots(ctx context.Context) ([]imbridge.BotInfo, error) {
	if a == nil || a.bots == nil {
		return []imbridge.BotInfo{}, nil
	}
	summaries, err := a.bots.ListSummaries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]imbridge.BotInfo, 0, len(summaries))
	for _, b := range summaries {
		out = append(out, imbridge.BotInfo{
			ID:             b.ID,
			Slug:           b.Slug,
			Name:           b.Name,
			Description:    b.Description,
			Workspace:      b.Workspace,
			ConnectionID:   b.ConnectionID,
			DefaultAgentID: b.DefaultAgentID,
		})
	}
	return out, nil
}

func (a *imBridgeBotDispatcherAdapter) DispatchBot(ctx context.Context, req imbridge.BotDispatchRequest) (*imbridge.BotDispatchResult, error) {
	if a == nil || a.bots == nil {
		return nil, imbridge.ErrInvalid
	}
	resp, err := a.bots.Invoke(ctx, bots.InvokeRequest{
		OperationID:   req.OperationID,
		Bot:           req.Bot,
		Title:         req.Title,
		Prompt:        req.Prompt,
		AgentID:       req.AgentID,
		AttachmentIDs: req.AttachmentIDs,
	})
	if err != nil {
		return nil, err
	}
	var sid, aid, sessTitle string
	if resp.Session != nil {
		sid, _ = resp.Session["id"].(string)
		aid, _ = resp.Session["agent_id"].(string)
		sessTitle, _ = resp.Session["title"].(string)
	}
	sKey := ""
	if aid != "" && sid != "" {
		sKey = aid + "::" + sid
	}
	return &imbridge.BotDispatchResult{
		BotID:        resp.Bot.ID,
		BotSlug:      resp.Bot.Slug,
		BotName:      resp.Bot.Name,
		BotWorkspace: resp.Bot.Workspace,
		SessionKey:   sKey,
		SessionID:    sid,
		AgentID:      aid,
		SessionTitle: sessTitle,
	}, nil
}

type webSentinelBotDispatcherAdapter struct {
	bots *bots.Service
}

func (a *webSentinelBotDispatcherAdapter) ListBots(ctx context.Context) ([]websentinel.BotTarget, error) {
	if a == nil || a.bots == nil {
		return []websentinel.BotTarget{}, nil
	}
	summaries, err := a.bots.ListSummaries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]websentinel.BotTarget, 0, len(summaries))
	for _, b := range summaries {
		out = append(out, websentinel.BotTarget{
			ID:          b.ID,
			Slug:        b.Slug,
			Name:        b.Name,
			Description: b.Description,
			Workspace:   b.Workspace,
		})
	}
	return out, nil
}

func (a *webSentinelBotDispatcherAdapter) DispatchBot(ctx context.Context, bot, prompt, title string) (*websentinel.BotDispatchResult, error) {
	if a == nil || a.bots == nil {
		return nil, websentinel.ErrInvalid
	}
	resp, err := a.bots.Invoke(ctx, bots.InvokeRequest{
		Bot:    bot,
		Title:  title,
		Prompt: prompt,
	})
	if err != nil {
		return nil, err
	}
	var sid, aid string
	if resp.Session != nil {
		sid, _ = resp.Session["id"].(string)
		aid, _ = resp.Session["agent_id"].(string)
	}
	sKey := ""
	if aid != "" && sid != "" {
		sKey = aid + "::" + sid
	}
	return &websentinel.BotDispatchResult{
		BotID:      resp.Bot.ID,
		BotName:    resp.Bot.Name,
		SessionKey: sKey,
		SessionID:  sid,
		AgentID:    aid,
	}, nil
}

type webSentinelBotControllerAdapter struct {
	bots *bots.Service
	mgr  *pluginhost.Manager
}

func (a *webSentinelBotControllerAdapter) GetPluginBot(ctx context.Context, pluginID string) (*websentinel.PluginBotInfo, error) {
	if a == nil || a.bots == nil {
		return nil, bots.ErrNotFound
	}
	b, err := a.bots.GetPluginBot(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	return &websentinel.PluginBotInfo{
		ID:               b.ID,
		Slug:             b.Slug,
		Name:             b.Name,
		Description:      b.Description,
		Workspace:        b.Workspace,
		DefaultWorkspace: bots.DefaultPluginBotWorkspace(pluginID),
		DefaultAgentID:   b.DefaultAgentID,
	}, nil
}

func (a *webSentinelBotControllerAdapter) UpdatePluginBotWorkspace(ctx context.Context, pluginID, newWorkspace, fallbackAgentsMD string) (*websentinel.PluginBotInfo, error) {
	if a == nil || a.bots == nil {
		return nil, bots.ErrNotFound
	}
	var fallbackSkills []bots.PluginBotSkill
	if a.mgr != nil {
		for _, entry := range a.mgr.ListEnabledBots(ctx) {
			if entry.PluginID == pluginID {
				for _, sk := range entry.Skills {
					fallbackSkills = append(fallbackSkills, bots.PluginBotSkill{
						Slug:    sk.Slug,
						Content: sk.Content,
					})
				}
				break
			}
		}
	}
	b, err := a.bots.UpdatePluginBotWorkspace(ctx, pluginID, newWorkspace, fallbackAgentsMD, fallbackSkills...)
	if err != nil {
		return nil, err
	}
	return &websentinel.PluginBotInfo{
		ID:               b.ID,
		Slug:             b.Slug,
		Name:             b.Name,
		Description:      b.Description,
		Workspace:        b.Workspace,
		DefaultWorkspace: bots.DefaultPluginBotWorkspace(pluginID),
		DefaultAgentID:   b.DefaultAgentID,
	}, nil
}

func convertPluginBotEntries(entries []pluginhost.PluginBotEntry) []bots.PluginBotSpec {
	out := make([]bots.PluginBotSpec, 0, len(entries))
	for _, e := range entries {
		presets := make([]bots.BotPreset, 0, len(e.Presets))
		for _, p := range e.Presets {
			presets = append(presets, bots.BotPreset{
				ID:     p.ID,
				Label:  p.Label,
				Prompt: p.Prompt,
			})
		}
		skills := make([]bots.PluginBotSkill, 0, len(e.Skills))
		for _, sk := range e.Skills {
			skills = append(skills, bots.PluginBotSkill{
				Slug:    sk.Slug,
				Content: sk.Content,
			})
		}
		out = append(out, bots.PluginBotSpec{
			PluginID:      e.PluginID,
			ID:            e.ID,
			Slug:          e.Slug,
			Name:          e.Name,
			Description:   e.Description,
			Icon:          e.Icon,
			DefaultSubdir: e.DefaultSubdir,
			Tags:          append([]string(nil), e.Tags...),
			Presets:       presets,
			AgentsMD:      e.AgentsMD,
			Skills:        skills,
			OfficeMode:    e.OfficeMode,
		})
	}
	return out
}

func bindPluginBots(ctx context.Context, mgr *pluginhost.Manager, botSvc *bots.Service) {
	if mgr == nil || botSvc == nil {
		return
	}
	syncCtx := ctx
	if syncCtx == nil {
		syncCtx = context.Background()
	}
	syncNow := func() {
		entries := mgr.ListEnabledBots(syncCtx)
		_ = botSvc.SyncPluginBots(syncCtx, convertPluginBotEntries(entries))
	}
	mgr.SetOnBotsChanged(syncNow)
	syncNow()
}
