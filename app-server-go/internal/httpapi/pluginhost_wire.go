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
	"astrorder.dev/app-server/internal/pluginhost"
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
			ID:          b.ID,
			Slug:        b.Slug,
			Name:        b.Name,
			Description: b.Description,
			Workspace:   b.Workspace,
		})
	}
	return out, nil
}

func (a *imBridgeBotDispatcherAdapter) DispatchBot(ctx context.Context, bot, prompt, title string) (*imbridge.BotDispatchResult, error) {
	if a == nil || a.bots == nil {
		return nil, imbridge.ErrInvalid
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
	return &imbridge.BotDispatchResult{
		BotID:      resp.Bot.ID,
		BotName:    resp.Bot.Name,
		SessionKey: sKey,
		SessionID:  sid,
		AgentID:    aid,
	}, nil
}
