package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/bastionssh"
	"astrorder.dev/app-server/internal/concierge"
	"astrorder.dev/app-server/internal/gitlabci"
	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/websentinel"
	"astrorder.dev/app-server/internal/workspacewatch"
)

type noosphereEventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

type noosphereConnectorDeps struct {
	Store             *store.Store
	NoosphereRepo     *noosphere.Repository
	PluginGate        *PluginGate
	WebSentinel       *websentinel.Service
	IMBridge          *imbridge.Service
	BastionSSH        *bastionssh.Service
	WorkspaceWatch    *workspacewatch.Service
	GitLab            http.Handler
	Learning          http.Handler
	Meetings          http.Handler
	ConciergeDelegate concierge.SessionDelegator
	EventPub          noosphereEventPublisher
	HTTPClient        *http.Client
	Logger            *slog.Logger
}

// registerNoosphereConnectors wires all 8 real Astrorder hand/foot ToolConnectors into Noosphere.
func registerNoosphereConnectors(h *noosphere.Handler, deps noosphereConnectorDeps) {
	if h == nil {
		return
	}
	repo := deps.NoosphereRepo
	if repo == nil {
		repo = h.Repository()
	}
	h.RegisterConnector(&webSentinelToolConnector{
		svc:        deps.WebSentinel,
		pluginGate: deps.PluginGate,
	})
	h.RegisterConnector(&gitlabCIToolConnector{
		store:      deps.Store,
		pluginGate: deps.PluginGate,
		delegate:   deps.ConciergeDelegate,
	})
	h.RegisterConnector(&imBridgeToolConnector{
		svc:        deps.IMBridge,
		pluginGate: deps.PluginGate,
	})
	h.RegisterConnector(&bastionSSHToolConnector{
		svc:        deps.BastionSSH,
		pluginGate: deps.PluginGate,
		delegate:   deps.ConciergeDelegate,
	})
	h.RegisterConnector(&todosToolConnector{
		store:    deps.Store,
		delegate: deps.ConciergeDelegate,
		eventPub: deps.EventPub,
	})
	h.RegisterConnector(&meetingsToolConnector{
		store:      deps.Store,
		repo:       repo,
		pluginGate: deps.PluginGate,
		eventPub:   deps.EventPub,
	})
	h.RegisterConnector(&learningRadarToolConnector{
		store:      deps.Store,
		repo:       repo,
		pluginGate: deps.PluginGate,
		delegate:   deps.ConciergeDelegate,
	})
	h.RegisterConnector(&workspaceWatchToolConnector{
		svc:        deps.WorkspaceWatch,
		store:      deps.Store,
		pluginGate: deps.PluginGate,
		delegate:   deps.ConciergeDelegate,
	})
}

// ---------------------------------------------------------------------------
// 1. Web Sentinel ToolConnector
// ---------------------------------------------------------------------------

type webSentinelToolConnector struct {
	svc        *websentinel.Service
	pluginGate *PluginGate
}

func (c *webSentinelToolConnector) ID() string { return "web_sentinel" }

func (c *webSentinelToolConnector) Info(ctx context.Context) noosphere.ConnectorInfo {
	info := noosphere.ConnectorInfo{
		ID:          "web_sentinel",
		Name:        "网页哨兵",
		Description: "监控网页待办、审批与数据变化，并通过浏览器扩展回执执行预设 DOM / API 动作",
		Icon:        "radar",
		Resources:   []noosphere.ConnectorResource{},
	}
	if c.svc == nil {
		info.Available = false
		info.UnavailableReason = "网页哨兵服务未初始化"
		return info
	}

	pluginEnabled := c.pluginGate == nil || c.pluginGate.IsEnabled(ctx, websentinel.PluginID)
	extOnline, extLastSeen, extTabs := c.svc.ExtensionStatus()
	rules := c.svc.ListRuleCatalog(ctx)

	info.Available = pluginEnabled
	if !pluginEnabled {
		info.UnavailableReason = "网页哨兵插件已停用，请先在插件管理中启用"
	}

	extNote := "浏览器扩展在线，可执行远程网页动作"
	if !extOnline {
		extNote = "浏览器扩展当前离线（仍可挂载规则与预审，远程执行动作时需保持扩展在线）"
	}

	resources := make([]noosphere.ConnectorResource, 0, len(rules)+1)
	for _, rule := range rules {
		subtypes := make([]noosphere.ConnectorSubtypeInfo, 0, len(rule.Subtypes))
		for _, st := range rule.Subtypes {
			actions := make([]noosphere.DecisionOptionSpec, 0, len(st.Actions))
			for _, act := range st.Actions {
				actions = append(actions, sentinelActionToDecisionOption(act, rule.AuthRedirectPatterns))
			}
			subtypes = append(subtypes, noosphere.ConnectorSubtypeInfo{
				ID:      st.ID,
				Name:    connectorFallback(st.Name, st.ID),
				Actions: actions,
			})
		}
		resources = append(resources, noosphere.ConnectorResource{
			ID:          rule.ID,
			Name:        connectorFallback(rule.Name, rule.ID),
			Description: connectorFallback(rule.TargetURL, rule.URLPattern),
			Kind:        "rule",
			Subtypes:    subtypes,
			Meta: map[string]any{
				"enabled":                rule.Enabled,
				"url_pattern":            rule.URLPattern,
				"target_url":             rule.TargetURL,
				"capture_mode":           rule.CaptureMode,
				"auth_redirect_patterns": rule.AuthRedirectPatterns,
				"extension_online":       extOnline,
				"extension_last_seen":    extLastSeen,
				"extension_tab_count":    len(extTabs),
				"extension_status_note":  extNote,
				"updated_at":             rule.UpdatedAt,
			},
		})
	}
	resources = append(resources, noosphere.ConnectorResource{
		ID:          "*",
		Name:        "全部哨兵规则",
		Description: "挂载全部网页哨兵监控规则事件",
		Kind:        "wildcard",
		Meta: map[string]any{
			"extension_online":      extOnline,
			"extension_last_seen":   extLastSeen,
			"extension_tab_count":   len(extTabs),
			"extension_status_note": extNote,
			"rule_count":            len(rules),
		},
	})
	info.Resources = resources
	return info
}

func (c *webSentinelToolConnector) ExecuteAction(ctx context.Context, req noosphere.ActionExecutionRequest) (noosphere.ActionExecutionResult, error) {
	if isIgnoreDecisionOption(req.Option) {
		return noosphere.ActionExecutionResult{OK: true, Detail: "已忽略该网页哨兵事项"}, nil
	}
	if c.svc == nil {
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "网页哨兵服务不可用",
			ErrorCode: "service_unavailable",
		}, nil
	}

	tpl, authPatterns := decodeSentinelActionTemplate(req.Option)
	rules := c.svc.ListRuleCatalog(ctx)
	needsLookup := tpl.Kind == "" && len(tpl.Steps) == 0 && tpl.APIReplay == nil
	if authPatterns == "" || needsLookup {
		if foundTpl, foundAuth, ok := lookupSentinelActionFromCatalog(rules, req.ResourceID, req.SubtypeID, req.Option.ID); ok {
			if needsLookup {
				tpl = foundTpl
			}
			if authPatterns == "" {
				authPatterns = foundAuth
			}
		} else if authPatterns == "" {
			for _, rule := range rules {
				if strings.EqualFold(strings.TrimSpace(rule.ID), strings.TrimSpace(req.ResourceID)) {
					authPatterns = strings.TrimSpace(rule.AuthRedirectPatterns)
					break
				}
			}
		}
	}

	if strings.TrimSpace(tpl.ID) == "" {
		tpl.ID = strings.TrimSpace(req.Option.ID)
	}
	if strings.TrimSpace(tpl.Label) == "" {
		tpl.Label = connectorFallback(req.Option.Label, tpl.ID)
	}
	if strings.TrimSpace(tpl.Style) == "" {
		tpl.Style = req.Option.Style
	}
	if !tpl.HighRisk {
		tpl.HighRisk = req.Option.HighRisk
	}
	if !tpl.SupportsInput {
		tpl.SupportsInput = req.Option.SupportsInput
	}
	if !tpl.RequiresInput {
		tpl.RequiresInput = req.Option.RequiresInput
	}
	if strings.TrimSpace(tpl.DefaultInput) == "" {
		tpl.DefaultInput = req.Option.DefaultInput
	}
	if strings.TrimSpace(tpl.InputPlaceholder) == "" {
		tpl.InputPlaceholder = req.Option.InputPlaceholder
	}

	ticketID := connectorMetaString(req.Metadata, "ticket_id")
	var sentinelFormFields []websentinel.SentinelFormField
	currentByKey := make(map[string]string, len(req.FormFields)*2)
	if len(req.FormFields) > 0 {
		sentinelFormFields = make([]websentinel.SentinelFormField, 0, len(req.FormFields))
		for _, ff := range req.FormFields {
			if cv := strings.TrimSpace(ff.CurrentValue); cv != "" {
				if lk := strings.ToLower(strings.TrimSpace(ff.Key)); lk != "" {
					currentByKey[lk] = cv
				}
				if ll := strings.ToLower(strings.TrimSpace(ff.Label)); ll != "" {
					currentByKey[ll] = cv
				}
			}
			sentinelFormFields = append(sentinelFormFields, websentinel.SentinelFormField{
				Key:          ff.Key,
				Label:        ff.Label,
				Kind:         ff.Kind,
				Selector:     ff.Selector,
				Options:      append([]string(nil), ff.Options...),
				CurrentValue: ff.CurrentValue,
				Required:     ff.Required,
				Placeholder:  ff.Placeholder,
			})
		}
	}
	// Skip forwarding unchanged page-preselected dropdown values so the extension
	// does not force-click an already-filled or read-only dropdown for subsequent approvers.
	effectiveFormValues := req.FormValues
	if len(req.FormValues) > 0 && len(currentByKey) > 0 {
		filtered := make(map[string]string, len(req.FormValues))
		for k, v := range req.FormValues {
			cv := currentByKey[strings.ToLower(strings.TrimSpace(k))]
			if cv != "" && strings.EqualFold(strings.TrimSpace(v), cv) {
				continue
			}
			filtered[k] = v
		}
		if len(filtered) > 0 {
			effectiveFormValues = filtered
		} else {
			effectiveFormValues = nil
		}
	}
	res, err := c.svc.ExecuteRemoteAction(ctx, websentinel.RemoteActionRequest{
		TicketID:             ticketID,
		RuleID:               strings.TrimSpace(req.ResourceID),
		SubtypeID:            strings.TrimSpace(req.SubtypeID),
		ItemID:               strings.TrimSpace(req.ItemID),
		ItemTitle:            strings.TrimSpace(req.ItemTitle),
		DetailURL:            strings.TrimSpace(req.SourceURL),
		AuthRedirectPatterns: authPatterns,
		Action:               tpl,
		UserInput:            req.UserInput,
		FormValues:           effectiveFormValues,
		FormFields:           sentinelFormFields,
	})
	if err != nil {
		code := "execution_failed"
		if errors.Is(err, websentinel.ErrDisabled) {
			code = "plugin_disabled"
		}
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     err.Error(),
			ErrorCode: code,
		}, nil
	}
	return noosphere.ActionExecutionResult{
		OK:            res.OK,
		Detail:        res.Detail,
		Error:         res.Error,
		ErrorCode:     res.ErrorCode,
		PageURL:       res.PageURL,
		ScreenshotURL: res.ScreenshotURL,
		AttachmentID:  res.AttachmentID,
	}, nil
}

func (c *webSentinelToolConnector) RefreshDetail(ctx context.Context, req noosphere.DetailRefreshRequest) (noosphere.DetailRefreshResult, error) {
	if c.svc == nil {
		return noosphere.DetailRefreshResult{
			OK:        false,
			Error:     "网页哨兵服务不可用",
			ErrorCode: "service_unavailable",
		}, nil
	}
	authPatterns := ""
	for _, rule := range c.svc.ListRuleCatalog(ctx) {
		if strings.EqualFold(strings.TrimSpace(rule.ID), strings.TrimSpace(req.ResourceID)) {
			authPatterns = strings.TrimSpace(rule.AuthRedirectPatterns)
			break
		}
	}
	res, err := c.svc.RefreshItemDetail(ctx, websentinel.RemoteDetailRefreshRequest{
		TicketID:             strings.TrimSpace(req.TicketID),
		RuleID:               strings.TrimSpace(req.ResourceID),
		SubtypeID:            strings.TrimSpace(req.SubtypeID),
		ItemID:               strings.TrimSpace(req.ItemID),
		ItemTitle:            strings.TrimSpace(req.ItemTitle),
		DetailURL:            strings.TrimSpace(req.SourceURL),
		AuthRedirectPatterns: authPatterns,
	})
	if err != nil {
		code := "refresh_failed"
		if errors.Is(err, websentinel.ErrDisabled) {
			code = "plugin_disabled"
		}
		return noosphere.DetailRefreshResult{
			OK:        false,
			Error:     err.Error(),
			ErrorCode: code,
		}, nil
	}
	var nooFormFields []noosphere.FormFieldSpec
	if len(res.FormFields) > 0 {
		nooFormFields = make([]noosphere.FormFieldSpec, 0, len(res.FormFields))
		for _, ff := range res.FormFields {
			nooFormFields = append(nooFormFields, noosphere.FormFieldSpec{
				Key:          ff.Key,
				Label:        ff.Label,
				Kind:         ff.Kind,
				Selector:     ff.Selector,
				Options:      append([]string(nil), ff.Options...),
				CurrentValue: ff.CurrentValue,
				Required:     ff.Required,
				Placeholder:  ff.Placeholder,
			})
		}
	}
	return noosphere.DetailRefreshResult{
		OK:            res.OK,
		DetailURL:     res.DetailURL,
		DetailFields:  res.DetailFields,
		FormFields:    nooFormFields,
		DetailBody:    res.DetailBody,
		ScreenshotURL: res.ScreenshotURL,
		SubtypeID:     res.SubtypeID,
		SubtypeName:   res.SubtypeName,
		RefreshedAt:   res.RefreshedAt,
		Error:         res.Error,
		ErrorCode:     res.ErrorCode,
	}, nil
}

func sentinelActionToDecisionOption(act websentinel.SentinelActionTemplate, authRedirectPatterns string) noosphere.DecisionOptionSpec {
	var payload map[string]any
	if raw, err := json.Marshal(act); err == nil {
		_ = json.Unmarshal(raw, &payload)
	}
	if strings.TrimSpace(authRedirectPatterns) != "" {
		if payload == nil {
			payload = map[string]any{}
		}
		payload["auth_redirect_patterns"] = strings.TrimSpace(authRedirectPatterns)
	}
	return noosphere.DecisionOptionSpec{
		ID:               strings.TrimSpace(act.ID),
		Label:            connectorFallback(act.Label, act.ID),
		Style:            strings.TrimSpace(act.Style),
		HighRisk:         act.HighRisk,
		RequiresInput:    act.RequiresInput,
		SupportsInput:    act.SupportsInput,
		DefaultInput:     act.DefaultInput,
		InputPlaceholder: act.InputPlaceholder,
		ExecPayload:      payload,
	}
}

func decodeSentinelActionTemplate(opt noosphere.DecisionOptionSpec) (websentinel.SentinelActionTemplate, string) {
	var tpl websentinel.SentinelActionTemplate
	authPatterns := ""
	if len(opt.ExecPayload) > 0 {
		if raw, err := json.Marshal(opt.ExecPayload); err == nil {
			_ = json.Unmarshal(raw, &tpl)
		}
		if ap, ok := opt.ExecPayload["auth_redirect_patterns"].(string); ok {
			authPatterns = strings.TrimSpace(ap)
		}
	}
	return tpl, authPatterns
}

func lookupSentinelActionFromCatalog(rules []websentinel.WatchRuleCatalogEntry, ruleID, subtypeID, optionID string) (websentinel.SentinelActionTemplate, string, bool) {
	cleanRule := strings.TrimSpace(ruleID)
	cleanSub := strings.TrimSpace(subtypeID)
	cleanOpt := strings.TrimSpace(optionID)
	if cleanOpt == "" {
		return websentinel.SentinelActionTemplate{}, "", false
	}

	// Pass 1: exact rule + exact subtype + option
	for _, rule := range rules {
		if cleanRule != "" && cleanRule != "*" && !strings.EqualFold(strings.TrimSpace(rule.ID), cleanRule) {
			continue
		}
		for _, st := range rule.Subtypes {
			if cleanSub != "" && cleanSub != "*" && !strings.EqualFold(strings.TrimSpace(st.ID), cleanSub) {
				continue
			}
			for _, act := range st.Actions {
				if strings.EqualFold(strings.TrimSpace(act.ID), cleanOpt) {
					return act, strings.TrimSpace(rule.AuthRedirectPatterns), true
				}
			}
		}
	}

	// Pass 2: exact rule + any subtype + option
	if cleanRule != "" && cleanRule != "*" {
		for _, rule := range rules {
			if !strings.EqualFold(strings.TrimSpace(rule.ID), cleanRule) {
				continue
			}
			for _, st := range rule.Subtypes {
				for _, act := range st.Actions {
					if strings.EqualFold(strings.TrimSpace(act.ID), cleanOpt) {
						return act, strings.TrimSpace(rule.AuthRedirectPatterns), true
					}
				}
			}
		}
	}

	// Pass 3: any rule + option
	for _, rule := range rules {
		for _, st := range rule.Subtypes {
			for _, act := range st.Actions {
				if strings.EqualFold(strings.TrimSpace(act.ID), cleanOpt) {
					return act, strings.TrimSpace(rule.AuthRedirectPatterns), true
				}
			}
		}
	}
	return websentinel.SentinelActionTemplate{}, "", false
}

// ---------------------------------------------------------------------------
// 2. GitLab CI ToolConnector
// ---------------------------------------------------------------------------

type gitlabCIToolConnector struct {
	store      *store.Store
	pluginGate *PluginGate
	delegate   concierge.SessionDelegator
}

func (c *gitlabCIToolConnector) ID() string { return "gitlab_ci" }

func gitlabCIActions() []noosphere.DecisionOptionSpec {
	return []noosphere.DecisionOptionSpec{
		{
			ID:               "dispatch_fix",
			Label:            "派 Agent 排查修复",
			Style:            "primary",
			SupportsInput:    true,
			InputPlaceholder: "可补充排查方向、分支或回归要求（选填）",
		},
		{
			ID:             "ignore",
			Label:          "忽略",
			Style:          "ghost",
			NoExternalExec: true,
		},
	}
}

func (c *gitlabCIToolConnector) Info(ctx context.Context) noosphere.ConnectorInfo {
	pluginEnabled := c.pluginGate == nil || c.pluginGate.IsEnabled(ctx, gitlabci.PluginID)
	info := noosphere.ConnectorInfo{
		ID:          "gitlab_ci",
		Name:        "GitLab CI",
		Description: "捕获 GitLab CI 流水线失败事件，一键派发对应工作区 Agent 排查日志并修复",
		Icon:        "git-branch",
		Available:   pluginEnabled,
		Resources:   []noosphere.ConnectorResource{},
	}
	if !pluginEnabled {
		info.UnavailableReason = "GitLab CI 插件已停用，请先在插件管理中启用"
	}

	actions := gitlabCIActions()
	subtypes := []noosphere.ConnectorSubtypeInfo{
		{ID: "*", Name: "流水线失败", Actions: actions},
	}

	seen := map[string]bool{}
	if c.store != nil {
		if projects, err := c.store.ListProjects(ctx); err == nil {
			for _, row := range projects {
				projName := connectorMapString(row, "project_name")
				workspace := connectorMapString(row, "workspace")
				projID := connectorMapString(row, "project_id")
				connID := connectorMapString(row, "connection_id")
				resID := connectorFallback(projName, workspace, projID)
				if resID == "" {
					continue
				}
				dedupeKey := strings.ToLower(resID)
				if seen[dedupeKey] {
					continue
				}
				seen[dedupeKey] = true
				displayName := projName
				if displayName == "" && workspace != "" {
					displayName = filepath.Base(strings.ReplaceAll(workspace, "\\", "/"))
				}
				info.Resources = append(info.Resources, noosphere.ConnectorResource{
					ID:          resID,
					Name:        connectorFallback(displayName, resID),
					Description: workspace,
					Kind:        "project",
					Subtypes:    subtypes,
					Meta: map[string]any{
						"project_name":  projName,
						"project_id":    projID,
						"workspace":     workspace,
						"connection_id": connID,
					},
				})
			}
		}
	}

	info.Resources = append(info.Resources, noosphere.ConnectorResource{
		ID:          "*",
		Name:        "全部 GitLab 项目",
		Description: "监控所有项目的 GitLab CI 流水线失败信号",
		Kind:        "wildcard",
		Subtypes:    subtypes,
	})
	return info
}

func (c *gitlabCIToolConnector) ExecuteAction(ctx context.Context, req noosphere.ActionExecutionRequest) (noosphere.ActionExecutionResult, error) {
	if isIgnoreDecisionOption(req.Option) {
		return noosphere.ActionExecutionResult{OK: true, Detail: "已忽略该 CI 失败提醒"}, nil
	}
	optID := strings.ToLower(strings.TrimSpace(req.Option.ID))
	switch optID {
	case "dispatch_fix", "fix", "triage", "investigate":
		if c.delegate == nil {
			return noosphere.ActionExecutionResult{
				OK:        false,
				Error:     "后台 Agent 派发能力未就绪",
				ErrorCode: "delegator_unavailable",
			}, nil
		}
		project := connectorFallback(connectorMetaString(req.Metadata, "project_name"), nonWildcard(req.ResourceID))
		workspace := connectorMetaString(req.Metadata, "workspace")
		if workspace == "" && c.store != nil && project != "" {
			workspace = lookupProjectWorkspace(ctx, c.store, project)
		}

		var prompt strings.Builder
		prompt.WriteString("请立即排查并尝试修复以下 GitLab CI 流水线失败：\n")
		if req.ItemTitle != "" {
			prompt.WriteString("- 事项：" + req.ItemTitle + "\n")
		}
		if project != "" {
			prompt.WriteString("- 项目：" + project + "\n")
		}
		if req.ItemID != "" {
			prompt.WriteString("- 流水线 ID：" + req.ItemID + "\n")
		}
		if req.SourceURL != "" {
			prompt.WriteString("- 流水线链接：" + req.SourceURL + "\n")
		}
		appendDetailFieldsToPrompt(&prompt, req.Metadata)
		if strings.TrimSpace(req.UserInput) != "" {
			prompt.WriteString("- 负责人补充说明：" + strings.TrimSpace(req.UserInput) + "\n")
		}
		prompt.WriteString("\n请优先使用 GitLab CI 工具查询失败作业日志，定位根因、实施修复并运行对应测试验证，最后汇报结论与改动摘要。")

		titleTarget := connectorFallback(project, req.ItemTitle, "CI 流水线")
		res, err := c.delegate(ctx, concierge.DelegateRequest{
			Project:   project,
			Workspace: workspace,
			Title:     "排查 CI 失败 · " + connectorTrimRunes(titleTarget, 34),
			Prompt:    prompt.String(),
			RealmID:   req.RealmID,
		})
		if err != nil {
			return noosphere.ActionExecutionResult{
				OK:        false,
				Error:     err.Error(),
				ErrorCode: "delegate_failed",
			}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:         true,
			SessionKey: res.SessionKey,
			Detail:     fmt.Sprintf("已派发 Agent（%s）排查修复：%s", connectorFallback(res.AgentID, "默认"), res.SessionKey),
		}, nil
	default:
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "不支持的 GitLab CI 动作：" + req.Option.ID,
			ErrorCode: "unsupported_action",
		}, nil
	}
}

// ---------------------------------------------------------------------------
// 3. IM Bridge ToolConnector
// ---------------------------------------------------------------------------

type imBridgeToolConnector struct {
	svc        *imbridge.Service
	pluginGate *PluginGate
}

func (c *imBridgeToolConnector) ID() string { return "im_bridge" }

func imBridgeActions() []noosphere.DecisionOptionSpec {
	return []noosphere.DecisionOptionSpec{
		{
			ID:               "reply_im",
			Label:            "发送回复",
			Style:            "primary",
			SupportsInput:    true,
			RequiresInput:    true,
			InputPlaceholder: "输入要回复给对方的消息内容",
		},
		{
			ID:             "ignore",
			Label:          "忽略",
			Style:          "ghost",
			NoExternalExec: true,
		},
	}
}

func (c *imBridgeToolConnector) Info(ctx context.Context) noosphere.ConnectorInfo {
	info := noosphere.ConnectorInfo{
		ID:          "im_bridge",
		Name:        "消息通道 IM",
		Description: "接入微信 / 钉钉 / Telegram 入站消息，并在确认后直接发送回复",
		Icon:        "message",
		Resources:   []noosphere.ConnectorResource{},
	}
	if c.svc == nil {
		info.Available = false
		info.UnavailableReason = "IM 消息通道服务未初始化"
		return info
	}

	pluginEnabled := c.pluginGate == nil || c.pluginGate.IsEnabled(ctx, imbridge.PluginID)
	info.Available = pluginEnabled
	if !pluginEnabled {
		info.UnavailableReason = "IM 消息通道插件已停用，请先在插件管理中启用"
	}

	actions := imBridgeActions()
	subtypes := []noosphere.ConnectorSubtypeInfo{
		{ID: "*", Name: "入站消息", Actions: actions},
	}

	targets := c.svc.ShareTargets(ctx)
	for _, t := range targets {
		desc := "状态：" + connectorFallback(t.State, "unknown")
		if strings.TrimSpace(t.DefaultTarget) != "" {
			desc += " · 默认目标：" + strings.TrimSpace(t.DefaultTarget)
		}
		info.Resources = append(info.Resources, noosphere.ConnectorResource{
			ID:          t.Channel,
			Name:        connectorFallback(t.ShortLabel, t.Channel),
			Description: desc,
			Kind:        "channel",
			Subtypes:    subtypes,
			Meta: map[string]any{
				"channel":        t.Channel,
				"enabled":        t.Enabled,
				"configured":     t.Configured,
				"ready":          t.Ready,
				"state":          t.State,
				"context_primed": t.ContextPrimed,
				"default_target": t.DefaultTarget,
			},
		})
	}
	info.Resources = append(info.Resources, noosphere.ConnectorResource{
		ID:          "*",
		Name:        "全部 IM 通道",
		Description: "监听全部已连接 IM 通道入站消息",
		Kind:        "wildcard",
		Subtypes:    subtypes,
	})
	return info
}

func (c *imBridgeToolConnector) ExecuteAction(ctx context.Context, req noosphere.ActionExecutionRequest) (noosphere.ActionExecutionResult, error) {
	if isIgnoreDecisionOption(req.Option) {
		return noosphere.ActionExecutionResult{OK: true, Detail: "已忽略该 IM 消息"}, nil
	}
	if c.svc == nil {
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "IM 消息通道服务不可用",
			ErrorCode: "service_unavailable",
		}, nil
	}

	optID := strings.ToLower(strings.TrimSpace(req.Option.ID))
	switch optID {
	case "reply_im", "reply", "send":
		text := strings.TrimSpace(req.UserInput)
		if text == "" {
			text = strings.TrimSpace(req.Option.DefaultInput)
		}
		if text == "" {
			return noosphere.ActionExecutionResult{
				OK:        false,
				Error:     "回复消息内容不能为空",
				ErrorCode: "input_required",
			}, nil
		}

		channel, target := resolveIMChannelAndTarget(req)
		res, err := c.svc.Send(ctx, imbridge.SendRequest{
			Channel:     channel,
			Target:      target,
			Kind:        imbridge.SendKindText,
			Text:        text,
			QueueOnMiss: true,
		})
		if err != nil {
			return noosphere.ActionExecutionResult{
				OK:        false,
				Error:     err.Error(),
				ErrorCode: "im_send_failed",
			}, nil
		}
		if res == nil {
			return noosphere.ActionExecutionResult{OK: true, Detail: "已发送 IM 回复"}, nil
		}
		if !res.OK && !res.Queued {
			errMsg := res.Hint
			for _, d := range res.Deliveries {
				if strings.TrimSpace(d.Error) != "" {
					errMsg = strings.TrimSpace(d.Error)
					break
				}
			}
			if errMsg == "" {
				errMsg = "IM 消息投递失败"
			}
			return noosphere.ActionExecutionResult{
				OK:        false,
				Error:     errMsg,
				ErrorCode: "im_delivery_failed",
			}, nil
		}
		if res.Queued {
			return noosphere.ActionExecutionResult{
				OK:     true,
				Detail: connectorFallback(res.Hint, "已入队等待 IM 通道重连后投递"),
			}, nil
		}
		if len(res.Deliveries) > 0 {
			d := res.Deliveries[0]
			return noosphere.ActionExecutionResult{
				OK:     true,
				Detail: fmt.Sprintf("已通过 %s 送达 %s", connectorFallback(d.Channel, channel), connectorFallback(d.Target, "默认会话")),
			}, nil
		}
		return noosphere.ActionExecutionResult{OK: true, Detail: "已发送 IM 回复"}, nil
	default:
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "不支持的 IM 通道动作：" + req.Option.ID,
			ErrorCode: "unsupported_action",
		}, nil
	}
}

func normalizeIMChannelName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "wechat", "weixin", "微信":
		return imbridge.ChannelWeChat
	case "dingtalk", "ding", "钉钉":
		return imbridge.ChannelDingTalk
	case "telegram", "tg":
		return imbridge.ChannelTelegram
	default:
		return ""
	}
}

func resolveIMChannelAndTarget(req noosphere.ActionExecutionRequest) (channel, target string) {
	if len(req.Option.ExecPayload) > 0 {
		if ch, ok := req.Option.ExecPayload["channel"].(string); ok {
			channel = normalizeIMChannelName(ch)
		}
		if tg, ok := req.Option.ExecPayload["target"].(string); ok {
			target = strings.TrimSpace(tg)
		}
	}
	fields := detailFieldsFromMetadata(req.Metadata)
	if channel == "" {
		channel = normalizeIMChannelName(fields["渠道"])
	}
	if channel == "" {
		channel = normalizeIMChannelName(req.SubtypeID)
	}
	if target == "" {
		target = strings.TrimSpace(fields["会话"])
	}

	resID := strings.TrimSpace(req.ResourceID)
	if resID != "" && resID != "*" {
		if ch := normalizeIMChannelName(resID); ch != "" {
			if channel == "" {
				channel = ch
			}
		} else if idx := strings.Index(resID, ":"); idx > 0 {
			if ch := normalizeIMChannelName(resID[:idx]); ch != "" {
				if channel == "" {
					channel = ch
				}
				if target == "" {
					target = strings.TrimSpace(resID[idx+1:])
				}
			} else if target == "" {
				target = resID
			}
		} else if target == "" {
			target = resID
		}
	}
	return channel, target
}

// ---------------------------------------------------------------------------
// 4. Bastion SSH ToolConnector
// ---------------------------------------------------------------------------

type bastionSSHToolConnector struct {
	svc        *bastionssh.Service
	pluginGate *PluginGate
	delegate   concierge.SessionDelegator
}

func (c *bastionSSHToolConnector) ID() string { return "bastion_ssh" }

func bastionSSHActions() []noosphere.DecisionOptionSpec {
	return []noosphere.DecisionOptionSpec{
		{
			ID:       "approve_cmd",
			Label:    "批准执行",
			Style:    "primary",
			HighRisk: true,
		},
		{
			ID:    "reject_cmd",
			Label: "拒绝",
			Style: "danger",
		},
		{
			ID:               "readonly_diag",
			Label:            "派 Agent 只读排障",
			Style:            "secondary",
			SupportsInput:    true,
			InputPlaceholder: "可补充只读排障重点（选填）",
		},
		{
			ID:             "ignore",
			Label:          "忽略",
			Style:          "ghost",
			NoExternalExec: true,
		},
	}
}

func (c *bastionSSHToolConnector) Info(ctx context.Context) noosphere.ConnectorInfo {
	info := noosphere.ConnectorInfo{
		ID:          "bastion_ssh",
		Name:        "堡垒机 SSH",
		Description: "托管远程 SSH 终端命令审批，支持批准/拒绝或派发只读排障 Agent",
		Icon:        "terminal",
		Resources:   []noosphere.ConnectorResource{},
	}
	if c.svc == nil {
		info.Available = false
		info.UnavailableReason = "堡垒机 SSH 服务未初始化"
		return info
	}

	pluginEnabled := c.pluginGate == nil || c.pluginGate.IsEnabled(ctx, bastionssh.PluginID)
	info.Available = pluginEnabled
	if !pluginEnabled {
		info.UnavailableReason = "堡垒机 SSH 插件已停用，请先在插件管理中启用"
	}

	actions := bastionSSHActions()
	subtypes := []noosphere.ConnectorSubtypeInfo{
		{ID: "*", Name: "命令审批与排障", Actions: actions},
	}

	sessions := c.svc.ListSessions()
	pending := c.svc.ListPendingApprovals()
	for _, sess := range sessions {
		desc := sess.Host
		if sess.Username != "" && sess.Host != "" {
			if sess.Port > 0 {
				desc = fmt.Sprintf("%s@%s:%d (%s)", sess.Username, sess.Host, sess.Port, sess.State)
			} else {
				desc = fmt.Sprintf("%s@%s (%s)", sess.Username, sess.Host, sess.State)
			}
		} else if sess.State != "" {
			desc = sess.State
		}
		info.Resources = append(info.Resources, noosphere.ConnectorResource{
			ID:          sess.ID,
			Name:        connectorFallback(sess.Title, sess.Host, sess.ID),
			Description: desc,
			Kind:        "ssh_session",
			Subtypes:    subtypes,
			Meta: map[string]any{
				"host":        sess.Host,
				"port":        sess.Port,
				"username":    sess.Username,
				"client_type": sess.ClientType,
				"state":       sess.State,
				"busy":        sess.Busy,
			},
		})
	}
	info.Resources = append(info.Resources, noosphere.ConnectorResource{
		ID:          "*",
		Name:        "全部堡垒机主机",
		Description: "接收所有在线堡垒机终端的命令审批与告警事件",
		Kind:        "wildcard",
		Subtypes:    subtypes,
		Meta: map[string]any{
			"session_count":     len(sessions),
			"pending_approvals": len(pending),
		},
	})
	return info
}

func (c *bastionSSHToolConnector) ExecuteAction(ctx context.Context, req noosphere.ActionExecutionRequest) (noosphere.ActionExecutionResult, error) {
	if isIgnoreDecisionOption(req.Option) {
		return noosphere.ActionExecutionResult{OK: true, Detail: "已忽略该堡垒机事件"}, nil
	}

	optID := strings.ToLower(strings.TrimSpace(req.Option.ID))
	approvalID := connectorFallback(
		connectorMetaString(req.Metadata, "approval_id"),
		strings.TrimSpace(req.ItemID),
		connectorExecPayloadString(req.Option.ExecPayload, "approval_id"),
	)

	switch optID {
	case "approve_cmd", "approve":
		if c.svc == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "堡垒机 SSH 服务不可用", ErrorCode: "service_unavailable"}, nil
		}
		if approvalID == "" {
			return noosphere.ActionExecutionResult{OK: false, Error: "缺少堡垒机待审批 ID (approval_id)", ErrorCode: "missing_approval_id"}, nil
		}
		item, err := c.svc.DecideApproval(approvalID, true)
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "approval_failed"}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:     true,
			Detail: fmt.Sprintf("已批准在 %s 执行命令：%s", connectorFallback(item.Host, item.SessionTitle, item.SessionID), connectorTrimRunes(item.Command, 80)),
		}, nil

	case "reject_cmd", "reject":
		if c.svc == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "堡垒机 SSH 服务不可用", ErrorCode: "service_unavailable"}, nil
		}
		if approvalID == "" {
			return noosphere.ActionExecutionResult{OK: false, Error: "缺少堡垒机待审批 ID (approval_id)", ErrorCode: "missing_approval_id"}, nil
		}
		item, err := c.svc.DecideApproval(approvalID, false)
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "approval_failed"}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:     true,
			Detail: fmt.Sprintf("已拒绝在 %s 执行命令：%s", connectorFallback(item.Host, item.SessionTitle, item.SessionID), connectorTrimRunes(item.Command, 80)),
		}, nil

	case "readonly_diag":
		if c.delegate == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "后台 Agent 派发能力未就绪", ErrorCode: "delegator_unavailable"}, nil
		}
		var prompt strings.Builder
		prompt.WriteString("请对以下堡垒机告警/待审场景执行【严格只读】运维排障（禁止执行任何写操作、重启、删除或变更生产配置）：\n")
		if req.ItemTitle != "" {
			prompt.WriteString("- 事项：" + req.ItemTitle + "\n")
		}
		if nonWildcard(req.ResourceID) != "" {
			prompt.WriteString("- 堡垒机会话/主机：" + req.ResourceID + "\n")
		}
		appendDetailFieldsToPrompt(&prompt, req.Metadata)
		if strings.TrimSpace(req.UserInput) != "" {
			prompt.WriteString("- 补充说明：" + strings.TrimSpace(req.UserInput) + "\n")
		}
		prompt.WriteString("\n请仅调用只读检查命令（如状态查询、日志尾读、指标核对）汇总根因与风险评估。")

		res, err := c.delegate(ctx, concierge.DelegateRequest{
			Title:   "堡垒机只读排障 · " + connectorTrimRunes(connectorFallback(req.ItemTitle, nonWildcard(req.ResourceID), "主机检查"), 32),
			Prompt:  prompt.String(),
			RealmID: req.RealmID,
		})
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "delegate_failed"}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:         true,
			SessionKey: res.SessionKey,
			Detail:     "已派发只读排障 Agent：" + res.SessionKey,
		}, nil

	default:
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "不支持的堡垒机动作：" + req.Option.ID,
			ErrorCode: "unsupported_action",
		}, nil
	}
}

// ---------------------------------------------------------------------------
// 5. Todos ToolConnector
// ---------------------------------------------------------------------------

type todosToolConnector struct {
	store    *store.Store
	delegate concierge.SessionDelegator
	eventPub noosphereEventPublisher
}

func (c *todosToolConnector) ID() string { return "todos" }

func todosActions() []noosphere.DecisionOptionSpec {
	return []noosphere.DecisionOptionSpec{
		{
			ID:    "complete_todo",
			Label: "标为完成",
			Style: "primary",
		},
		{
			ID:    "snooze_tomorrow",
			Label: "延期至明日",
			Style: "secondary",
		},
		{
			ID:               "dispatch_agent",
			Label:            "派 Agent 处理",
			Style:            "secondary",
			SupportsInput:    true,
			InputPlaceholder: "可补充处理说明或期望产出（选填）",
		},
		{
			ID:             "ignore",
			Label:          "忽略",
			Style:          "ghost",
			NoExternalExec: true,
		},
	}
}

func (c *todosToolConnector) Info(ctx context.Context) noosphere.ConnectorInfo {
	personalOpen := 0
	meetingOpen := 0
	if c.store != nil {
		if _, open, err := settingsapi.ListTodos(ctx, c.store); err == nil {
			personalOpen = open
		}
		if _, open, err := meetings.ListActionItems(ctx, c.store, "open"); err == nil {
			meetingOpen = open
		}
	}

	actions := todosActions()
	subtypes := []noosphere.ConnectorSubtypeInfo{
		{ID: "*", Name: "待办处理", Actions: actions},
	}

	info := noosphere.ConnectorInfo{
		ID:          "todos",
		Name:        "待办收件箱",
		Description: "统一管理个人待办与会议行动项提醒，支持一键完结、延期至明日或派发 Agent 推进",
		Icon:        "checklist",
		Available:   c.store != nil,
		Resources: []noosphere.ConnectorResource{
			{
				ID:          "personal",
				Name:        "个人待办",
				Description: "个人与办公待办收件箱",
				Kind:        "inbox",
				Subtypes:    subtypes,
				Meta:        map[string]any{"open_count": personalOpen},
			},
			{
				ID:          "meeting",
				Name:        "会议行动项",
				Description: "会议纪要自动提炼的行动项",
				Kind:        "inbox",
				Subtypes:    subtypes,
				Meta:        map[string]any{"open_count": meetingOpen},
			},
		},
	}
	if c.store == nil {
		info.UnavailableReason = "待办存储未初始化"
	}
	return info
}

func (c *todosToolConnector) ExecuteAction(ctx context.Context, req noosphere.ActionExecutionRequest) (noosphere.ActionExecutionResult, error) {
	if isIgnoreDecisionOption(req.Option) {
		return noosphere.ActionExecutionResult{OK: true, Detail: "已忽略该待办提醒"}, nil
	}

	optID := strings.ToLower(strings.TrimSpace(req.Option.ID))
	switch optID {
	case "complete_todo", "complete", "done":
		if c.store == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "待办存储不可用", ErrorCode: "store_unavailable"}, nil
		}
		doneStatus := "done"
		updatedText, updatedID, err := c.patchTodoItem(ctx, req, settingsapi.OfficeTodoPatch{Status: &doneStatus}, meetings.ActionItemPatchRequest{Status: &doneStatus})
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "todo_update_failed"}, nil
		}
		c.publishTodosChanged(ctx, updatedID, "completed")
		return noosphere.ActionExecutionResult{
			OK:     true,
			Detail: "已将待办标为完成：" + connectorFallback(updatedText, updatedID),
		}, nil

	case "snooze_tomorrow", "snooze":
		if c.store == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "待办存储不可用", ErrorCode: "store_unavailable"}, nil
		}
		tomorrow := time.Now().AddDate(0, 0, 1)
		dueDate := tomorrow.Format("2006-01-02")
		remindAt := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 9, 0, 0, 0, tomorrow.Location()).UTC().Format(time.RFC3339)
		updatedText, updatedID, err := c.patchTodoItem(
			ctx,
			req,
			settingsapi.OfficeTodoPatch{DueDate: &dueDate, ReminderAt: &remindAt},
			meetings.ActionItemPatchRequest{DueDate: &dueDate, ReminderAt: &remindAt},
		)
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "todo_update_failed"}, nil
		}
		c.publishTodosChanged(ctx, updatedID, "snoozed")
		return noosphere.ActionExecutionResult{
			OK:     true,
			Detail: fmt.Sprintf("已将待办「%s」延期至明日（%s）", connectorTrimRunes(connectorFallback(updatedText, updatedID), 40), dueDate),
		}, nil

	case "dispatch_agent":
		if c.delegate == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "后台 Agent 派发能力未就绪", ErrorCode: "delegator_unavailable"}, nil
		}
		project := connectorMetaString(req.Metadata, "project_name")
		workspace := connectorMetaString(req.Metadata, "workspace")
		var prompt strings.Builder
		prompt.WriteString("请协助推进以下待办事项：\n")
		if req.ItemTitle != "" {
			prompt.WriteString("- 待办内容：" + req.ItemTitle + "\n")
		}
		if req.ItemID != "" {
			prompt.WriteString("- 待办 ID：" + req.ItemID + "\n")
		}
		appendDetailFieldsToPrompt(&prompt, req.Metadata)
		if strings.TrimSpace(req.UserInput) != "" {
			prompt.WriteString("- 补充说明：" + strings.TrimSpace(req.UserInput) + "\n")
		}
		prompt.WriteString("\n请给出清晰可执行的产出或直接完成准备工作，完成后汇报进展。")

		res, err := c.delegate(ctx, concierge.DelegateRequest{
			Project:   project,
			Workspace: workspace,
			Title:     "处理待办 · " + connectorTrimRunes(connectorFallback(req.ItemTitle, "待办事项"), 36),
			Prompt:    prompt.String(),
			RealmID:   req.RealmID,
		})
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "delegate_failed"}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:         true,
			SessionKey: res.SessionKey,
			Detail:     "已派发 Agent 处理待办：" + res.SessionKey,
		}, nil

	default:
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "不支持的待办动作：" + req.Option.ID,
			ErrorCode: "unsupported_action",
		}, nil
	}
}

func (c *todosToolConnector) patchTodoItem(
	ctx context.Context,
	req noosphere.ActionExecutionRequest,
	personalPatch settingsapi.OfficeTodoPatch,
	meetingPatch meetings.ActionItemPatchRequest,
) (text, id string, err error) {
	targetID := strings.TrimSpace(req.ItemID)
	preferMeeting := strings.EqualFold(strings.TrimSpace(req.ResourceID), "meeting") || strings.HasPrefix(targetID, "act_")

	tryPersonal := func(tid string) (string, string, bool, error) {
		if tid == "" {
			if list, _, listErr := settingsapi.ListTodos(ctx, c.store); listErr == nil {
				for _, it := range list {
					if it.Status == "open" && todoTextMatches(it.Text, req.ItemTitle) {
						tid = it.ID
						break
					}
				}
			}
		}
		if tid == "" {
			return "", "", false, nil
		}
		updated, updErr := settingsapi.UpdateTodo(ctx, c.store, tid, personalPatch)
		if updErr != nil {
			if errors.Is(updErr, settingsapi.ErrTodoNotFound) {
				return "", "", false, nil
			}
			return "", "", false, updErr
		}
		return updated.Text, updated.ID, true, nil
	}

	tryMeeting := func(tid string) (string, string, bool, error) {
		if tid == "" {
			if items, _, listErr := meetings.ListActionItems(ctx, c.store, "open"); listErr == nil {
				for _, it := range items {
					if todoTextMatches(it.Text, req.ItemTitle) {
						tid = it.ID
						break
					}
				}
			}
		}
		if tid == "" {
			return "", "", false, nil
		}
		patch := meetingPatch
		patch.ItemID = tid
		updated, _, updErr := meetings.PatchActionItem(ctx, c.store, patch)
		if updErr != nil {
			if errors.Is(updErr, meetings.ErrActionItemNotFound) || errors.Is(updErr, meetings.ErrMeetingNotFound) {
				return "", "", false, nil
			}
			return "", "", false, updErr
		}
		return updated.Text, updated.ID, true, nil
	}

	if preferMeeting {
		if t, i, ok, mErr := tryMeeting(targetID); ok || mErr != nil {
			return t, i, mErr
		}
		if t, i, ok, pErr := tryPersonal(targetID); ok || pErr != nil {
			return t, i, pErr
		}
	} else {
		if t, i, ok, pErr := tryPersonal(targetID); ok || pErr != nil {
			return t, i, pErr
		}
		if t, i, ok, mErr := tryMeeting(targetID); ok || mErr != nil {
			return t, i, mErr
		}
	}
	return "", "", settingsapi.ErrTodoNotFound
}

func (c *todosToolConnector) publishTodosChanged(ctx context.Context, todoID, action string) {
	if c.eventPub == nil {
		return
	}
	pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = c.eventPub.Publish(pubCtx, "todos.changed", map[string]any{
		"todo_id": todoID,
		"action":  action,
		"source":  "noosphere",
	})
}

func todoTextMatches(candidate, title string) bool {
	c := strings.ToLower(strings.TrimSpace(candidate))
	t := strings.ToLower(strings.TrimSpace(title))
	if c == "" || t == "" {
		return false
	}
	return c == t || strings.Contains(t, c) || strings.Contains(c, t)
}

// ---------------------------------------------------------------------------
// 6. Meetings ToolConnector
// ---------------------------------------------------------------------------

type meetingsToolConnector struct {
	store      *store.Store
	repo       *noosphere.Repository
	pluginGate *PluginGate
	eventPub   noosphereEventPublisher
}

func (c *meetingsToolConnector) ID() string { return "meetings" }

func meetingsActions() []noosphere.DecisionOptionSpec {
	return []noosphere.DecisionOptionSpec{
		{
			ID:               "claim_todo",
			Label:            "认领为待办",
			Style:            "primary",
			SupportsInput:    true,
			InputPlaceholder: "可补充待办备注或期望节点（选填）",
		},
		{
			ID:               "save_memory",
			Label:            "沉淀进识海记忆",
			Style:            "secondary",
			SupportsInput:    true,
			InputPlaceholder: "可补充核心结论或背景说明（选填）",
		},
		{
			ID:             "ignore",
			Label:          "忽略",
			Style:          "ghost",
			NoExternalExec: true,
		},
	}
}

func (c *meetingsToolConnector) Info(ctx context.Context) noosphere.ConnectorInfo {
	pluginEnabled := c.pluginGate == nil || c.pluginGate.IsEnabled(ctx, PluginMeetings)
	actions := meetingsActions()
	info := noosphere.ConnectorInfo{
		ID:          "meetings",
		Name:        "会议纪要",
		Description: "接收会议纪要与行动项信号，支持一键认领为个人待办或沉淀进识海记忆",
		Icon:        "microphone",
		Available:   c.store != nil && pluginEnabled,
		Resources: []noosphere.ConnectorResource{
			{
				ID:          "all",
				Name:        "会议纪要与行动项",
				Description: "所有会议纪要完成与关键行动项",
				Kind:        "stream",
				Subtypes: []noosphere.ConnectorSubtypeInfo{
					{ID: "*", Name: "会议纪要与行动项", Actions: actions},
				},
			},
		},
	}
	if !pluginEnabled {
		info.UnavailableReason = "会议纪要插件已停用，请先在插件管理中启用"
	} else if c.store == nil {
		info.UnavailableReason = "存储未初始化"
	}
	return info
}

func (c *meetingsToolConnector) ExecuteAction(ctx context.Context, req noosphere.ActionExecutionRequest) (noosphere.ActionExecutionResult, error) {
	if isIgnoreDecisionOption(req.Option) {
		return noosphere.ActionExecutionResult{OK: true, Detail: "已忽略该会议纪要事项"}, nil
	}

	optID := strings.ToLower(strings.TrimSpace(req.Option.ID))
	switch optID {
	case "claim_todo":
		if c.store == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "待办存储不可用", ErrorCode: "store_unavailable"}, nil
		}
		text := connectorFallback(req.ItemTitle, strings.TrimSpace(req.UserInput))
		if text == "" {
			return noosphere.ActionExecutionResult{OK: false, Error: "缺少待办标题内容", ErrorCode: "invalid_input"}, nil
		}
		fields := detailFieldsFromMetadata(req.Metadata)
		noteParts := []string{}
		if strings.TrimSpace(req.UserInput) != "" && strings.TrimSpace(req.UserInput) != text {
			noteParts = append(noteParts, strings.TrimSpace(req.UserInput))
		}
		if mtgID := connectorFallback(req.ItemID, fields["会议ID"]); mtgID != "" {
			noteParts = append(noteParts, "来源会议ID："+mtgID)
		}
		created, err := settingsapi.CreateTodo(ctx, c.store, settingsapi.OfficeTodoItem{
			Text:       text,
			Priority:   "medium",
			ProjectKey: connectorFallback(connectorMetaString(req.Metadata, "project_name"), fields["项目"]),
			Note:       strings.Join(noteParts, "；"),
		})
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "todo_create_failed"}, nil
		}
		if c.eventPub != nil {
			pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_ = c.eventPub.Publish(pubCtx, "todos.changed", map[string]any{
				"todo_id": created.ID,
				"action":  "created",
				"source":  "noosphere_meetings",
			})
			cancel()
		}
		return noosphere.ActionExecutionResult{
			OK:     true,
			Detail: fmt.Sprintf("已认领为个人待办：%s（%s）", created.Text, created.ID),
		}, nil

	case "save_memory":
		if c.repo == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "识海记忆仓库不可用", ErrorCode: "repo_unavailable"}, nil
		}
		realmID := connectorFallback(req.RealmID, "realm_work")
		title := connectorFallback(req.ItemTitle, "会议纪要沉淀")
		content := buildMemoryContentFromAction(req, "会议纪要")
		mem, err := c.repo.AddMemory(ctx, noosphere.Memory{
			RealmID:    realmID,
			Kind:       "event",
			Title:      connectorTrimRunes(title, 80),
			Content:    content,
			Impact:     "medium",
			OccurredAt: time.Now().UTC().Format(time.RFC3339),
			Tags:       []string{"会议纪要", "识海沉淀"},
			Provenance: noosphere.Provenance{
				SourceType:  "meeting",
				SourceID:    strings.TrimSpace(req.ItemID),
				SourceTitle: title,
			},
			SourceRef: "meeting:" + connectorFallback(req.ItemID, connectorMetaString(req.Metadata, "ticket_id")),
		})
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "memory_save_failed"}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:     true,
			Detail: fmt.Sprintf("已沉淀进识海记忆：%s（%s）", mem.Title, mem.ID),
		}, nil

	default:
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "不支持的会议纪要动作：" + req.Option.ID,
			ErrorCode: "unsupported_action",
		}, nil
	}
}

// ---------------------------------------------------------------------------
// 7. Learning Radar ToolConnector
// ---------------------------------------------------------------------------

type learningRadarToolConnector struct {
	store      *store.Store
	repo       *noosphere.Repository
	pluginGate *PluginGate
	delegate   concierge.SessionDelegator
}

func (c *learningRadarToolConnector) ID() string { return "learning_radar" }

func learningRadarActions() []noosphere.DecisionOptionSpec {
	return []noosphere.DecisionOptionSpec{
		{
			ID:               "save_memory",
			Label:            "沉淀进识海记忆",
			Style:            "primary",
			SupportsInput:    true,
			InputPlaceholder: "可补充学习洞察或业务关联（选填）",
		},
		{
			ID:               "deep_read",
			Label:            "派 Agent 深度精读",
			Style:            "secondary",
			SupportsInput:    true,
			InputPlaceholder: "可补充精读问题或目标项目（选填）",
		},
		{
			ID:             "ignore",
			Label:          "忽略",
			Style:          "ghost",
			NoExternalExec: true,
		},
	}
}

func (c *learningRadarToolConnector) Info(ctx context.Context) noosphere.ConnectorInfo {
	pluginEnabled := c.pluginGate == nil || c.pluginGate.IsEnabled(ctx, PluginLearningRadar)
	actions := learningRadarActions()
	info := noosphere.ConnectorInfo{
		ID:          "learning_radar",
		Name:        "学习雷达",
		Description: "接收高分技术与行业学习主题，支持沉淀进识海记忆或派发 Agent 深度精读",
		Icon:        "sparkles",
		Available:   c.store != nil && pluginEnabled,
		Resources: []noosphere.ConnectorResource{
			{
				ID:          "all",
				Name:        "高分技术/行业精选",
				Description: "学习雷达高分知识盲区与精选技术主题",
				Kind:        "stream",
				Subtypes: []noosphere.ConnectorSubtypeInfo{
					{ID: "*", Name: "高分学习主题", Actions: actions},
				},
			},
		},
	}
	if !pluginEnabled {
		info.UnavailableReason = "学习雷达插件已停用，请先在插件管理中启用"
	} else if c.store == nil {
		info.UnavailableReason = "存储未初始化"
	}
	return info
}

func (c *learningRadarToolConnector) ExecuteAction(ctx context.Context, req noosphere.ActionExecutionRequest) (noosphere.ActionExecutionResult, error) {
	if isIgnoreDecisionOption(req.Option) {
		return noosphere.ActionExecutionResult{OK: true, Detail: "已忽略该学习雷达推荐"}, nil
	}

	optID := strings.ToLower(strings.TrimSpace(req.Option.ID))
	switch optID {
	case "save_memory":
		if c.repo == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "识海记忆仓库不可用", ErrorCode: "repo_unavailable"}, nil
		}
		realmID := connectorFallback(req.RealmID, "realm_work")
		title := connectorFallback(req.ItemTitle, "学习雷达洞察")
		tags := []string{"学习雷达"}
		if fields := detailFieldsFromMetadata(req.Metadata); fields["主题"] != "" {
			tags = append(tags, fields["主题"])
		}
		mem, err := c.repo.AddMemory(ctx, noosphere.Memory{
			RealmID:    realmID,
			Kind:       "insight",
			Title:      connectorTrimRunes(title, 80),
			Content:    buildMemoryContentFromAction(req, "学习雷达"),
			Impact:     "medium",
			OccurredAt: time.Now().UTC().Format(time.RFC3339),
			Tags:       tags,
			Provenance: noosphere.Provenance{
				SourceType:  "learning_radar",
				SourceID:    strings.TrimSpace(req.ItemID),
				SourceTitle: title,
				SourcePath:  strings.TrimSpace(req.SourceURL),
			},
			SourceRef: "learning:" + connectorFallback(req.ItemID, connectorMetaString(req.Metadata, "ticket_id")),
		})
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "memory_save_failed"}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:     true,
			Detail: fmt.Sprintf("已沉淀进识海记忆：%s（%s）", mem.Title, mem.ID),
		}, nil

	case "deep_read":
		if c.delegate == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "后台 Agent 派发能力未就绪", ErrorCode: "delegator_unavailable"}, nil
		}
		project := connectorMetaString(req.Metadata, "project_name")
		workspace := connectorMetaString(req.Metadata, "workspace")
		var prompt strings.Builder
		prompt.WriteString("请对以下学习雷达精选主题开展深度精读与实践拆解：\n")
		if req.ItemTitle != "" {
			prompt.WriteString("- 主题：" + req.ItemTitle + "\n")
		}
		if req.SourceURL != "" {
			prompt.WriteString("- 来源链接：" + req.SourceURL + "\n")
		}
		appendDetailFieldsToPrompt(&prompt, req.Metadata)
		if strings.TrimSpace(req.UserInput) != "" {
			prompt.WriteString("- 精读关注点：" + strings.TrimSpace(req.UserInput) + "\n")
		}
		prompt.WriteString("\n请提炼核心原理、关键取舍、对我方当前工程的可落地建议，以及 2-3 个自测检查点。")

		res, err := c.delegate(ctx, concierge.DelegateRequest{
			Project:   project,
			Workspace: workspace,
			Title:     "深度精读 · " + connectorTrimRunes(connectorFallback(req.ItemTitle, "技术主题"), 36),
			Prompt:    prompt.String(),
			RealmID:   req.RealmID,
		})
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "delegate_failed"}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:         true,
			SessionKey: res.SessionKey,
			Detail:     "已派发深度精读 Agent：" + res.SessionKey,
		}, nil

	default:
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "不支持的学习雷达动作：" + req.Option.ID,
			ErrorCode: "unsupported_action",
		}, nil
	}
}

// ---------------------------------------------------------------------------
// 8. Workspace Watch ToolConnector
// ---------------------------------------------------------------------------

type workspaceWatchToolConnector struct {
	svc        *workspacewatch.Service
	store      *store.Store
	pluginGate *PluginGate
	delegate   concierge.SessionDelegator
}

func (c *workspaceWatchToolConnector) ID() string { return "workspace_watch" }

func workspaceWatchActions() []noosphere.DecisionOptionSpec {
	return []noosphere.DecisionOptionSpec{
		{
			ID:               "analyze_change",
			Label:            "派 Agent 分析变更",
			Style:            "primary",
			SupportsInput:    true,
			InputPlaceholder: "可补充分析重点或合规检查项（选填）",
		},
		{
			ID:             "ignore",
			Label:          "忽略",
			Style:          "ghost",
			NoExternalExec: true,
		},
	}
}

func (c *workspaceWatchToolConnector) listRules(ctx context.Context) []workspacewatch.WatchRule {
	if c.svc != nil {
		if rules, _, _, err := c.svc.List(ctx); err == nil {
			return rules
		}
	}
	if c.store != nil {
		pref, err := c.store.GetPreference(ctx, workspacewatch.PrefWorkspaceWatches)
		if err == nil && pref.Exists && pref.Value != nil {
			if raw, mErr := json.Marshal(pref.Value); mErr == nil {
				var rules []workspacewatch.WatchRule
				if json.Unmarshal(raw, &rules) == nil {
					return rules
				}
			}
		}
	}
	return nil
}

func (c *workspaceWatchToolConnector) Info(ctx context.Context) noosphere.ConnectorInfo {
	actions := workspaceWatchActions()
	subtypes := []noosphere.ConnectorSubtypeInfo{
		{ID: "*", Name: "目录文件变更", Actions: actions},
	}

	rules := c.listRules(ctx)
	resources := make([]noosphere.ConnectorResource, 0, len(rules)+1)
	for _, rule := range rules {
		name := connectorFallback(rule.Name, rule.ProjectName, filepath.Base(strings.ReplaceAll(rule.Path, "\\", "/")), rule.ID)
		resources = append(resources, noosphere.ConnectorResource{
			ID:          rule.ID,
			Name:        name,
			Description: rule.Path,
			Kind:        "watch_rule",
			Subtypes:    subtypes,
			Meta: map[string]any{
				"path":          rule.Path,
				"project_name":  rule.ProjectName,
				"connection_id": rule.ConnectionID,
				"recursive":     rule.Recursive,
				"enabled":       rule.Enabled,
			},
		})
	}
	resources = append(resources, noosphere.ConnectorResource{
		ID:          "*",
		Name:        "全部目录哨兵",
		Description: "监控所有已配置工作区目录的文件新增与修改事件",
		Kind:        "wildcard",
		Subtypes:    subtypes,
	})

	pluginEnabled := c.pluginGate == nil || c.pluginGate.IsEnabled(ctx, PluginWorkspaceMonitor)
	info := noosphere.ConnectorInfo{
		ID:          "workspace_watch",
		Name:        "目录文件哨兵",
		Description: "监控本地与远程工作区关键文件变更（含敏感度命中），一键派发 Agent 分析影响",
		Icon:        "folder",
		Available:   pluginEnabled && (c.svc != nil || c.store != nil),
		Resources:   resources,
	}
	if !pluginEnabled {
		info.UnavailableReason = "插件「监控室（workspace-monitor）」已停用，请在插件中心启用"
	} else if !info.Available {
		info.UnavailableReason = "目录文件哨兵服务未初始化"
	}
	return info
}

func (c *workspaceWatchToolConnector) ExecuteAction(ctx context.Context, req noosphere.ActionExecutionRequest) (noosphere.ActionExecutionResult, error) {
	if c.pluginGate != nil && !c.pluginGate.IsEnabled(ctx, PluginWorkspaceMonitor) {
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "插件「监控室（workspace-monitor）」已停用",
			ErrorCode: "plugin_disabled",
		}, nil
	}
	if isIgnoreDecisionOption(req.Option) {
		return noosphere.ActionExecutionResult{OK: true, Detail: "已忽略该目录文件变更"}, nil
	}

	optID := strings.ToLower(strings.TrimSpace(req.Option.ID))
	switch optID {
	case "analyze_change", "analyze":
		if c.delegate == nil {
			return noosphere.ActionExecutionResult{OK: false, Error: "后台 Agent 派发能力未就绪", ErrorCode: "delegator_unavailable"}, nil
		}
		project := connectorMetaString(req.Metadata, "project_name")
		workspace := connectorMetaString(req.Metadata, "workspace")
		if workspace == "" || project == "" {
			for _, rule := range c.listRules(ctx) {
				if strings.EqualFold(strings.TrimSpace(rule.ID), strings.TrimSpace(req.ResourceID)) {
					if workspace == "" {
						workspace = rule.Path
					}
					if project == "" {
						project = rule.ProjectName
					}
					break
				}
			}
		}

		var prompt strings.Builder
		prompt.WriteString("请分析以下工作区目录文件变更的内容、潜在影响与风险：\n")
		if req.ItemTitle != "" {
			prompt.WriteString("- 变更事件：" + req.ItemTitle + "\n")
		}
		if workspace != "" {
			prompt.WriteString("- 变更路径/工作区：" + workspace + "\n")
		}
		appendDetailFieldsToPrompt(&prompt, req.Metadata)
		if strings.TrimSpace(req.UserInput) != "" {
			prompt.WriteString("- 关注重点：" + strings.TrimSpace(req.UserInput) + "\n")
		}
		prompt.WriteString("\n请检查文件差异或最新内容，给出简洁的影响评估与后续建议。")

		res, err := c.delegate(ctx, concierge.DelegateRequest{
			Project:   project,
			Workspace: workspace,
			Title:     "分析文件变更 · " + connectorTrimRunes(connectorFallback(req.ItemTitle, project, "目录变更"), 34),
			Prompt:    prompt.String(),
			RealmID:   req.RealmID,
		})
		if err != nil {
			return noosphere.ActionExecutionResult{OK: false, Error: err.Error(), ErrorCode: "delegate_failed"}, nil
		}
		return noosphere.ActionExecutionResult{
			OK:         true,
			SessionKey: res.SessionKey,
			Detail:     "已派发变更分析 Agent：" + res.SessionKey,
		}, nil

	default:
		return noosphere.ActionExecutionResult{
			OK:        false,
			Error:     "不支持的目录文件哨兵动作：" + req.Option.ID,
			ErrorCode: "unsupported_action",
		}, nil
	}
}

// ---------------------------------------------------------------------------
// Flagship Evaluator (Silent Deep-Reasoning Tier with Sensitivity Guardrails)
// ---------------------------------------------------------------------------

const (
	flagshipHTTPTimeout  = 35 * time.Second
	flagshipAgentTimeout = 55 * time.Second
	flagshipMaxTokens    = 2048
)

type rawFlagshipJSON struct {
	RecommendedOptionID    string            `json:"recommended_option_id"`
	OptionID               string            `json:"option_id"`
	RecommendedOptionLabel string            `json:"recommended_option_label"`
	RecommendedAction      string            `json:"recommended_action"`
	PreconditionMet        *bool             `json:"precondition_met,omitempty"`
	WaitCondition          string            `json:"wait_condition,omitempty"`
	Confidence             float64           `json:"confidence"`
	ScopeRelevance         string            `json:"scope_relevance"`
	Recommendation         string            `json:"recommendation"`
	Reason                 string            `json:"reason"`
	DraftInput             string            `json:"draft_input"`
	DraftFormValues        map[string]string `json:"draft_form_values,omitempty"`
	DraftReason            string            `json:"draft_reason"`
	MatchedPrinciples      []string          `json:"matched_principles"`
	TriggeredRedlines      []string          `json:"triggered_redlines"`
}

// newNoosphereFlagshipEvaluator builds a quiet, sensitivity-guarded FlagshipEvaluator
// backed by ResolveSafeHelperLLM + llmcompat.CompleteChat (zero main-chat transcript pollution).
func newNoosphereFlagshipEvaluator(st *store.Store, repo *noosphere.Repository, httpClient *http.Client, logger *slog.Logger) noosphere.FlagshipEvaluator {
	return func(ctx context.Context, req noosphere.FlagshipEvalRequest) (noosphere.FlagshipEvalResult, error) {
		if st == nil {
			return noosphere.FlagshipEvalResult{}, errors.New("flagship evaluator store unavailable")
		}

		var targetRealm *noosphere.Realm
		owner := "本尊"
		if repo != nil {
			if realms, err := repo.ListRealms(ctx); err == nil {
				for i := range realms {
					if realms[i].ID == req.RealmID {
						cp := realms[i]
						targetRealm = &cp
						break
					}
				}
			}
			if id, err := repo.GetIdentity(ctx); err == nil {
				if name := strings.TrimSpace(id.OwnerName); name != "" {
					owner = name
				}
			}
		}

		queryText := buildFlagshipSensitivityProbe(req)
		llmCfg, safety, blockedExternal := noosphere.ResolveSafeHelperLLM(ctx, st, targetRealm, queryText, "", "", false)
		if blockedExternal {
			return noosphere.FlagshipEvalResult{}, fmt.Errorf("flagship evaluator blocked unmasked external model on sensitive realm (%s)", safety.Channel)
		}
		if !isFlagshipModelCallable(llmCfg) {
			return noosphere.FlagshipEvalResult{}, errors.New("flagship evaluator helper model unconfigured")
		}

		sysPrompt, userPrompt := buildFlagshipPrompts(owner, req)
		timeout := flagshipHTTPTimeout
		if llmcompat.NormalizeProtocol(llmCfg.Protocol) == llmcompat.ProtocolAgent {
			timeout = flagshipAgentTimeout
		}
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		client := httpClient
		if client == nil {
			client = &http.Client{Timeout: timeout + 3*time.Second}
		}

		messages := []llmcompat.ChatMessage{
			{Role: "system", Content: sysPrompt},
			{Role: "user", Content: userPrompt},
		}
		chatReq := llmCfg.ToChatRequest(flagshipMaxTokens, messages)
		res, err := llmcompat.CompleteChat(callCtx, client, chatReq)
		if err != nil {
			if logger != nil {
				logger.Debug("noosphere flagship evaluator request failed", "realm_id", req.RealmID, "error", err)
			}
			return noosphere.FlagshipEvalResult{}, err
		}
		if res.Status >= 400 {
			msg := llmcompat.ExtractErrorMessage(res.Raw)
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", res.Status)
			}
			return noosphere.FlagshipEvalResult{}, fmt.Errorf("flagship model error: %s", msg)
		}

		content := strings.TrimSpace(res.Content)
		if content == "" && llmcompat.NormalizeProtocol(llmCfg.Protocol) != llmcompat.ProtocolAgent {
			if recovered := extractFlagshipJSONFromRaw(res.Raw); recovered != "" {
				content = recovered
			} else if flagshipFinishReason(res.Raw) == "length" {
				retryReq := llmCfg.ToChatRequest(flagshipMaxTokens*2, messages)
				retryReq.Reasoning = "none"
				if retryRes, retryErr := llmcompat.CompleteChat(callCtx, client, retryReq); retryErr == nil && retryRes.Status < 400 {
					content = strings.TrimSpace(retryRes.Content)
					if content == "" {
						content = extractFlagshipJSONFromRaw(retryRes.Raw)
					}
					res = retryRes
				}
			}
		}
		if content == "" {
			return noosphere.FlagshipEvalResult{}, errors.New("flagship model returned empty content")
		}

		var parsed rawFlagshipJSON
		if !parseFlagshipLooseJSON(content, &parsed) {
			return noosphere.FlagshipEvalResult{}, errors.New("flagship model returned non-JSON response")
		}

		modelLabel := connectorFallback(strings.TrimSpace(res.Model), strings.TrimSpace(llmCfg.Model), strings.TrimSpace(llmCfg.ProviderName))
		return sanitizeFlagshipResult(parsed, req, modelLabel, safety.Channel), nil
	}
}

func isFlagshipModelCallable(m aiprovider.ResolvedModel) bool {
	if m.IsConfigured() {
		return true
	}
	if llmcompat.NormalizeProtocol(m.Protocol) != llmcompat.ProtocolAgent &&
		strings.TrimSpace(m.BaseURL) != "" &&
		strings.TrimSpace(m.Model) != "" &&
		(aiprovider.IsPrivateEndpoint(m.BaseURL) || (m.SensitiveSafe != nil && *m.SensitiveSafe)) {
		return true
	}
	return false
}

func buildFlagshipSensitivityProbe(req noosphere.FlagshipEvalRequest) string {
	parts := []string{req.Title, req.Summary, req.SubtypeName, req.SourceURL}
	if len(req.DetailFields) > 0 {
		keys := make([]string, 0, len(req.DetailFields))
		for k := range req.DetailFields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, k+":"+req.DetailFields[k])
		}
	}
	if req.DetailBody != "" {
		parts = append(parts, connectorTrimRunes(req.DetailBody, 500))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func connectorItemNoun(connectorID string) string {
	switch strings.ToLower(strings.TrimSpace(connectorID)) {
	case "meetings":
		return "会议纪要"
	case "todos":
		return "待办事项"
	case "learning_radar":
		return "学习主题"
	case "im_bridge":
		return "IM 消息"
	case "oa_sentinel", "web_sentinel":
		return "审批单/工单"
	case "gitlab_ci":
		return "CI/CD 流水线异常"
	case "bastion_ssh":
		return "堡垒机运维请求"
	case "workspace_watch":
		return "工作区变更"
	case "session_watch":
		return "后台任务结果"
	default:
		return "待研判事项"
	}
}

func buildFlagshipPrompts(owner string, req noosphere.FlagshipEvalRequest) (string, string) {
	itemNoun := connectorItemNoun(req.ConnectorID)
	var sys strings.Builder
	sys.WriteString("你是【" + owner + "】的识海旗舰深度推理预审引擎（静默后台推理，不对外发声）。")
	if req.RealmName != "" {
		sys.WriteString("当前所属识海域：「" + req.RealmName + "」。")
	}
	sys.WriteString("\n请结合下方完整的识海心智胶囊、生效准则（红线/边界/启发式）、实体脉络与历史本尊决策/纠偏先例，对该【" + itemNoun + "】做严谨、克制的深度研判。\n\n")
	sys.WriteString("严格准则：\n")
	sys.WriteString("1. 红线校验（triggered_redlines）：仅当事件在语义上实质违背或试图绕过下方明确列出的 [redline] 准则时才填入其精确标题；绝不凭关键词重合误判，绝不编造不存在的原则标题。\n")
	sys.WriteString("2. 匹配准则（matched_principles）：填入最相关的边界/启发式/偏好准则精确标题（同样须严格来自下方准则表）。\n")
	sys.WriteString("3. 纠偏优先：若历史先例中存在 [本尊纠偏]，说明本尊对同类事项已明确表态，必须优先遵循本尊纠偏理由与选择（包含暂缓等待 wait 的纠偏记录）。\n")
	sys.WriteString("4. 前置条件与审批时机硬核验（precondition_met / wait，严禁只看标题放行）：\n")
	sys.WriteString("   - 必须逐项核查下方结构化字段（尤其是「流转意见」「审批记录」「当前节点」「接收人」等动态流转字段）与生效准则中的所有条件从句。\n")
	sys.WriteString("   - 若准则或纠偏记录要求满足某个前置条件后才可放行（例如「非本组事项需等其他兄弟小组长在流转意见中先同意后再顺手同意」），而当前流转意见里尚无该条件达成证据（如仅包含发起人的开始/提交记录、尚无其他小组长同意），**严禁**选择 approve 或推荐「同 意」，必须输出 `precondition_met: false`、`recommended_action: \"wait\"`、`recommended_option_id: \"\"`，并在 `wait_condition` 中简洁写明正在等待的条件。\n")
	sys.WriteString("   - 只有当所有前置条件已在当前详情字段中明确满足，或该事项不依赖前置等待条件且符合准则时，才可输出 `precondition_met: true` 并推荐具体执行动作。\n")
	sys.WriteString("5. 升级复核：若包含快速模型初审提示（FastHint），请独立核查升级原因，审慎纠正低置信度、过早推荐同意、未见子类型或红线疑似误报，切忌盲从初审。\n")
	if len(req.Options) > 0 {
		sys.WriteString("6. 可选动作：仅当 precondition_met=true 且时机成熟时，才从下方【可选动作列表】中择一精确 id 填入 recommended_option_id；若前置条件未满足（wait）或确需本尊亲自斟酌（review），recommended_option_id 必须留空 `\"\"`。\n")
	}
	if len(req.FormFields) > 0 {
		sys.WriteString("6b. 表单下拉预选（draft_form_values）：若下方提供【待填表单下拉项】，请结合单据内容、准则与先例在 draft_form_values 中给出建议值（必须严格取自对应 options 列表；拿不准可省略留待本尊亲自下拉选择）。\n")
	}
	sys.WriteString("7. 措辞贴合来源类型：请按该事项的真实业务类型（" + itemNoun + "）表述，不要将会议纪要、待办或消息误称为“工单”或审批单。\n")
	sys.WriteString("8. 必须仅输出严格 JSON 对象，不要包含额外解释文字：\n")
	sys.WriteString(`{"recommended_option_id":"","recommended_action":"approve|reject|wait|review|dispatch_fix|dismiss","precondition_met":true,"wait_condition":"","confidence":0.88,"scope_relevance":"owned|related|out_of_scope","recommendation":"<=80字简明中文结论与依据","draft_input":"可直接提交的回复或审批意见","draft_form_values":{},"draft_reason":"内部判断备注","matched_principles":[],"triggered_redlines":[]}`)

	if len(req.Principles) > 0 {
		sys.WriteString("\n\n【本尊生效准则表（严格引用精确标题）】\n")
		redlines := make([]noosphere.Principle, 0)
		others := make([]noosphere.Principle, 0)
		for _, p := range req.Principles {
			if !p.Active {
				continue
			}
			if strings.EqualFold(p.Category, "redline") {
				redlines = append(redlines, p)
			} else {
				others = append(others, p)
			}
		}
		for _, p := range append(redlines, others...) {
			cat := connectorFallback(p.Category, "heuristic")
			sys.WriteString(fmt.Sprintf("- [%s] 《%s》：%s", cat, strings.TrimSpace(p.Title), connectorTrimRunes(p.Statement, 180)))
			if strings.TrimSpace(p.Rationale) != "" {
				sys.WriteString("（依据：" + connectorTrimRunes(p.Rationale, 90) + "）")
			}
			sys.WriteString("\n")
		}
	}

	if len(req.RecentCases) > 0 {
		sys.WriteString("\n\n【近期历史决策与本尊纠偏先例（含当时关键流转字段，请结合当时流转状态对比，切勿只看标题）】\n")
		for _, c := range req.RecentCases {
			tag := "一致"
			if c.TimingDrift {
				tag = "过早误判/时机错位"
			} else if !c.Agreed {
				tag = "本尊纠偏"
			}
			sys.WriteString(fmt.Sprintf("- [%s] 「%s」", tag, connectorTrimRunes(c.ItemTitle, 44)))
			if snippet := noosphere.FormatCaseDetailSnippet(c.DetailFields, 220); snippet != "" {
				sys.WriteString(" [当时字段：" + snippet + "]")
			}
			sys.WriteString(fmt.Sprintf(" → 本尊选「%s」(%s)", connectorFallback(c.UserOptionLabel, c.UserOptionID), c.UserOptionID))
			if strings.TrimSpace(c.UserReason) != "" {
				sys.WriteString("；理由：" + connectorTrimRunes(c.UserReason, 120))
			}
			if strings.TrimSpace(c.UserInput) != "" {
				sys.WriteString("；意见：" + connectorTrimRunes(c.UserInput, 80))
			}
			if len(c.FormValues) > 0 {
				fkeys := make([]string, 0, len(c.FormValues))
				for k := range c.FormValues {
					fkeys = append(fkeys, k)
				}
				sort.Strings(fkeys)
				pairs := make([]string, 0, len(fkeys))
				for _, k := range fkeys {
					pairs = append(pairs, k+"="+c.FormValues[k])
				}
				sys.WriteString("；已选表单：" + strings.Join(pairs, "，"))
			}
			sys.WriteString("\n")
		}
	}

	if req.Mount != nil && strings.TrimSpace(req.Mount.PlaybookHint) != "" {
		sys.WriteString("\n\n【挂载专属操作手册提示】\n")
		sys.WriteString(strings.TrimSpace(req.Mount.PlaybookHint))
	}

	if strings.TrimSpace(req.Capsule.Text) != "" {
		sys.WriteString("\n\n【完整心智胶囊（实体、关系与过往记忆）】\n")
		sys.WriteString(connectorTrimRunes(req.Capsule.Text, 3200))
	} else if len(req.Capsule.Entities) > 0 {
		sys.WriteString("\n\n【相关实体脉络】\n")
		for i, ent := range req.Capsule.Entities {
			if i >= 12 {
				break
			}
			sys.WriteString(fmt.Sprintf("- %s (%s): %s\n", ent.Name, ent.Kind, connectorTrimRunes(ent.Summary, 100)))
		}
	}

	var user strings.Builder
	user.WriteString("【待旗舰深度研判：" + itemNoun + "】\n")
	if req.ConnectorID != "" || req.ResourceID != "" {
		user.WriteString("连接器/资源：" + strings.TrimSpace(req.ConnectorID+" / "+req.ResourceID) + "\n")
	}
	if req.SubtypeName != "" || req.SubtypeID != "" {
		user.WriteString("业务子类型：" + connectorFallback(req.SubtypeName, req.SubtypeID) + "\n")
	}
	user.WriteString("标题：" + req.Title + "\n")
	if req.Summary != "" {
		user.WriteString("摘要：" + req.Summary + "\n")
	}
	if req.SourceURL != "" {
		user.WriteString("源链接：" + req.SourceURL + "\n")
	}
	if len(req.DetailFields) > 0 {
		user.WriteString("结构化字段：\n")
		keys := make([]string, 0, len(req.DetailFields))
		for k := range req.DetailFields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			user.WriteString(fmt.Sprintf("  - %s: %s\n", k, req.DetailFields[k]))
		}
	}
	if strings.TrimSpace(req.DetailBody) != "" {
		user.WriteString("详情正文：\n" + connectorTrimRunes(req.DetailBody, 1600) + "\n")
	}
	if len(req.FormFields) > 0 {
		user.WriteString("\n【待填表单下拉项】\n")
		for _, ff := range req.FormFields {
			reqTag := ""
			if ff.Required {
				reqTag = " [必填]"
			}
			curTag := "未选"
			if strings.TrimSpace(ff.CurrentValue) != "" {
				curTag = ff.CurrentValue
			}
			user.WriteString(fmt.Sprintf("  - key=%q%s 当前值=%q 可选项=%q\n", ff.Key, reqTag, curTag, ff.Options))
		}
	}
	if len(req.Options) > 0 {
		user.WriteString("\n【可选动作列表】\n")
		for _, opt := range req.Options {
			flags := []string{}
			if opt.HighRisk {
				flags = append(flags, "高风险")
			}
			if opt.RequiresInput {
				flags = append(flags, "必填意见")
			} else if opt.SupportsInput {
				flags = append(flags, "可填意见")
			}
			if opt.NoExternalExec {
				flags = append(flags, "仅本地")
			}
			suffix := ""
			if len(flags) > 0 {
				suffix = " [" + strings.Join(flags, ", ") + "]"
			}
			user.WriteString(fmt.Sprintf("  - id=%q label=%q%s\n", opt.ID, opt.Label, suffix))
		}
	}
	if req.FastEval != nil {
		user.WriteString("\n【快速模型初审参考（因触发升级条件而提交给你复核）】\n")
		if len(req.EscalateReasons) > 0 {
			user.WriteString("- 升级原因：" + strings.Join(req.EscalateReasons, ", ") + "\n")
		}
		if req.FastEval.RecommendedOptionID != "" {
			user.WriteString("- 初审建议选项：" + req.FastEval.RecommendedOptionID + "\n")
		}
		if req.FastEval.RecommendedAction != "" {
			user.WriteString("- 初审建议动作：" + req.FastEval.RecommendedAction + "\n")
		}
		if req.FastEval.Confidence > 0 {
			user.WriteString(fmt.Sprintf("- 初审置信度：%.2f\n", req.FastEval.Confidence))
		}
		if len(req.FastEval.TriggeredRedlines) > 0 {
			user.WriteString("- 初审疑似红线：" + strings.Join(req.FastEval.TriggeredRedlines, "、") + "\n")
		}
		if req.FastEval.Recommendation != "" {
			user.WriteString("- 初审结论：" + req.FastEval.Recommendation + "\n")
		}
	}
	return sys.String(), user.String()
}

func sanitizeFlagshipResult(raw rawFlagshipJSON, req noosphere.FlagshipEvalRequest, modelLabel, channel string) noosphere.FlagshipEvalResult {
	byTitle := make(map[string]noosphere.Principle, len(req.Principles))
	for _, p := range req.Principles {
		if !p.Active {
			continue
		}
		key := normalizeFlagshipPrincipleKey(p.Title)
		if key != "" {
			byTitle[key] = p
		}
	}

	var redlines []string
	var matched []string
	seenRed := map[string]bool{}
	seenMatch := map[string]bool{}

	for _, t := range raw.TriggeredRedlines {
		p, ok := byTitle[normalizeFlagshipPrincipleKey(t)]
		if !ok {
			continue
		}
		if strings.EqualFold(p.Category, "redline") {
			if !seenRed[p.Title] {
				seenRed[p.Title] = true
				redlines = append(redlines, p.Title)
			}
		} else if !seenMatch[p.Title] {
			seenMatch[p.Title] = true
			matched = append(matched, p.Title)
		}
	}
	for _, t := range raw.MatchedPrinciples {
		p, ok := byTitle[normalizeFlagshipPrincipleKey(t)]
		if !ok || seenRed[p.Title] || seenMatch[p.Title] {
			continue
		}
		seenMatch[p.Title] = true
		matched = append(matched, p.Title)
	}
	if len(redlines) > 3 {
		redlines = redlines[:3]
	}
	if len(matched) > 4 {
		matched = matched[:4]
	}

	scope := strings.ToLower(strings.TrimSpace(raw.ScopeRelevance))
	switch scope {
	case "owned", "related", "out_of_scope":
	default:
		scope = "related"
	}

	conf := raw.Confidence
	if conf < 0 {
		conf = 0
	}
	if conf > 1 {
		conf = 1
	}

	action := strings.ToLower(strings.TrimSpace(raw.RecommendedAction))
	switch action {
	case "approve", "reject", "wait", "review", "dispatch_fix", "escalate_council", "dismiss":
	default:
		action = ""
	}
	waitCondition := connectorTrimRunes(strings.TrimSpace(raw.WaitCondition), 120)
	preconditionUnmet := raw.PreconditionMet != nil && !*raw.PreconditionMet

	optID := connectorFallback(strings.TrimSpace(raw.RecommendedOptionID), strings.TrimSpace(raw.OptionID))
	optLabel := strings.TrimSpace(raw.RecommendedOptionLabel)
	draftInput := connectorTrimRunes(strings.TrimSpace(raw.DraftInput), 240)
	draftReason := connectorTrimRunes(strings.TrimSpace(raw.DraftReason), 240)
	recommendation := connectorTrimRunes(connectorFallback(strings.TrimSpace(raw.Recommendation), strings.TrimSpace(raw.Reason)), 180)

	// Contract enforcement from model's own structured precondition output:
	// when the model reports precondition_met=false or action="wait", never emit an approve option.
	if preconditionUnmet || action == "wait" || strings.EqualFold(optID, "wait") || strings.EqualFold(optID, "defer") {
		action = "wait"
		optID = ""
		optLabel = ""
		draftInput = ""
		if waitCondition == "" {
			waitCondition = connectorFallback(recommendation, "前置审批或流转条件尚未满足，暂缓等待后续更新")
		}
		if recommendation == "" {
			recommendation = "暂缓等待：" + waitCondition
		}
	}

	if len(req.Options) > 0 && optID != "" {
		found := false
		for _, opt := range req.Options {
			if strings.EqualFold(strings.TrimSpace(opt.ID), optID) {
				optID = opt.ID
				if optLabel == "" {
					optLabel = opt.Label
				}
				if draftInput == "" {
					draftInput = connectorFallback(draftReason, opt.DefaultInput)
				}
				found = true
				break
			}
		}
		if !found {
			optID = ""
			optLabel = ""
		}
	}

	// Anti-false-positive safety guard: never suggest approve-like option when a real in-scope redline fired.
	if len(redlines) > 0 && scope != "out_of_scope" && conf >= 0.70 {
		lowOpt := strings.ToLower(optID)
		if action == "approve" || lowOpt == "approve" || lowOpt == "agree" || lowOpt == "pass" {
			action = "review"
			optID = ""
			optLabel = ""
		}
	}
	if action == "reject" && len(req.Options) == 0 && (len(redlines) == 0 || conf < 0.70 || scope == "out_of_scope") {
		action = "review"
	}

	return noosphere.FlagshipEvalResult{
		RecommendedOptionID:    optID,
		RecommendedOptionLabel: optLabel,
		RecommendedAction:      action,
		WaitCondition:          waitCondition,
		PreconditionMet:        raw.PreconditionMet,
		Recommendation:         recommendation,
		DraftInput:             draftInput,
		DraftFormValues:        noosphere.SanitizeDraftFormValues(raw.DraftFormValues, req.FormFields),
		DraftReason:            draftReason,
		Confidence:             conf,
		ScopeRelevance:         scope,
		TriggeredRedlines:      redlines,
		MatchedPrinciples:      matched,
		Model:                  modelLabel,
		SecurityChannel:        channel,
	}
}

func normalizeFlagshipPrincipleKey(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "《》「」『』\"'[]")
	return strings.ToLower(strings.TrimSpace(s))
}

func parseFlagshipLooseJSON(raw string, dst any) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "```") {
		if idx := strings.Index(trimmed, "\n"); idx >= 0 {
			trimmed = trimmed[idx+1:]
		}
		trimmed = strings.TrimSuffix(strings.TrimSpace(trimmed), "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	if json.Unmarshal([]byte(trimmed), dst) == nil {
		return true
	}
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start >= 0 && end > start {
		return json.Unmarshal([]byte(trimmed[start:end+1]), dst) == nil
	}
	return false
}

func flagshipFinishReason(raw []byte) string {
	var env struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &env) == nil && len(env.Choices) > 0 {
		return strings.ToLower(strings.TrimSpace(env.Choices[0].FinishReason))
	}
	return ""
}

func extractFlagshipJSONFromRaw(raw []byte) string {
	var env struct {
		Choices []struct {
			Text    string `json:"text"`
			Message struct {
				ReasoningContent string `json:"reasoning_content"`
				Reasoning        string `json:"reasoning"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &env) != nil || len(env.Choices) == 0 {
		return ""
	}
	c := env.Choices[0]
	for _, cand := range []string{c.Text, c.Message.ReasoningContent, c.Message.Reasoning} {
		trimmed := strings.TrimSpace(cand)
		if trimmed == "" {
			continue
		}
		var probe rawFlagshipJSON
		if parseFlagshipLooseJSON(trimmed, &probe) && (probe.RecommendedOptionID != "" || probe.OptionID != "" || probe.RecommendedAction != "" || probe.Recommendation != "" || probe.Reason != "") {
			return trimmed
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Shared Connector Helpers
// ---------------------------------------------------------------------------

func isIgnoreDecisionOption(opt noosphere.DecisionOptionSpec) bool {
	low := strings.ToLower(strings.TrimSpace(opt.ID))
	return low == "ignore" || low == "dismiss" || opt.NoExternalExec
}

func connectorFallback(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func nonWildcard(v string) string {
	t := strings.TrimSpace(v)
	if t == "" || t == "*" {
		return ""
	}
	return t
}

func connectorTrimRunes(s string, max int) string {
	clean := strings.TrimSpace(s)
	if max <= 0 {
		return clean
	}
	runes := []rune(clean)
	if len(runes) <= max {
		return clean
	}
	return string(runes[:max]) + "…"
}

func connectorMapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func connectorMetaString(meta map[string]any, key string) string {
	return connectorMapString(meta, key)
}

func connectorExecPayloadString(payload map[string]any, key string) string {
	return connectorMapString(payload, key)
}

func detailFieldsFromMetadata(meta map[string]any) map[string]string {
	out := map[string]string{}
	if meta == nil {
		return out
	}
	raw, ok := meta["detail_fields"]
	if !ok || raw == nil {
		return out
	}
	switch v := raw.(type) {
	case map[string]string:
		for k, val := range v {
			if ck := strings.TrimSpace(k); ck != "" && strings.TrimSpace(val) != "" {
				out[ck] = strings.TrimSpace(val)
			}
		}
	case map[string]any:
		for k, val := range v {
			ck := strings.TrimSpace(k)
			if ck == "" || val == nil {
				continue
			}
			if s := strings.TrimSpace(fmt.Sprintf("%v", val)); s != "" {
				out[ck] = s
			}
		}
	}
	return out
}

func appendDetailFieldsToPrompt(b *strings.Builder, meta map[string]any) {
	fields := detailFieldsFromMetadata(meta)
	if len(fields) == 0 {
		return
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString(fmt.Sprintf("- %s：%s\n", k, fields[k]))
	}
}

func buildMemoryContentFromAction(req noosphere.ActionExecutionRequest, sourceLabel string) string {
	var b strings.Builder
	b.WriteString("来源：" + sourceLabel + "\n")
	if req.ItemTitle != "" {
		b.WriteString("主题：" + req.ItemTitle + "\n")
	}
	if req.SourceURL != "" {
		b.WriteString("链接：" + req.SourceURL + "\n")
	}
	appendDetailFieldsToPrompt(&b, req.Metadata)
	if strings.TrimSpace(req.UserInput) != "" {
		b.WriteString("本尊批注：" + strings.TrimSpace(req.UserInput) + "\n")
	}
	return strings.TrimSpace(b.String())
}

func lookupProjectWorkspace(ctx context.Context, st *store.Store, project string) string {
	if st == nil || strings.TrimSpace(project) == "" {
		return ""
	}
	projects, err := st.ListProjects(ctx)
	if err != nil {
		return ""
	}
	target := strings.ToLower(strings.TrimSpace(project))
	for _, row := range projects {
		pn := strings.ToLower(connectorMapString(row, "project_name"))
		ws := connectorMapString(row, "workspace")
		if pn != "" && pn == target && ws != "" {
			return ws
		}
		if ws != "" && strings.EqualFold(filepath.Base(strings.ReplaceAll(ws, "\\", "/")), target) {
			return ws
		}
	}
	return ""
}
