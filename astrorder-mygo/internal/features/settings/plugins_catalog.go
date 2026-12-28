package settings

import (
	"sort"
	"strings"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
)

// PluginFilterCategory enumerates the 5 canonical Plugins Hub filter pills.
const (
	PluginCatAll       = "all"
	PluginCatEnabled   = "enabled"
	PluginCatWorkspace = "workspace"
	PluginCatViewer    = "viewer"
	PluginCatExternal  = "external"
)

type nativePluginRoute struct {
	Route  state.Route
	SubTab string
}

// nativeRoutesByPlugin maps official workspace & developer plugins to their native M2 routes.
var nativeRoutesByPlugin = map[string]nativePluginRoute{
	"workspace-noosphere":         {Route: state.RouteNoosphere, SubTab: state.NoosphereTabPulse},
	"workspace-noosphere-avatar":  {Route: state.RouteNoosphere, SubTab: state.NoosphereTabSelf},
	"workspace-meetings":          {Route: state.RouteMeetings},
	"workspace-groups":            {Route: state.RouteCollab, SubTab: state.CollabTabGroups},
	"workspace-collab-stage":      {Route: state.RouteCollab, SubTab: state.CollabTabStage},
	"im-bridge":                   {Route: state.RouteCollab, SubTab: state.CollabTabIMBridge},
	"wechat-mp-secret":            {Route: state.RouteCollab, SubTab: state.CollabTabWeChatMP},
	"workspace-monitor":           {Route: state.RouteOps, SubTab: state.OpsTabMonitor},
	"workspace-agent-accounts":    {Route: state.RouteOps, SubTab: state.OpsTabAccounts},
	"workspace-analytics-gateway": {Route: state.RouteOps, SubTab: state.OpsTabAnalytics},
	"workspace-digest":            {Route: state.RouteOps, SubTab: state.OpsTabDigest},
	"workspace-learning-radar":    {Route: state.RouteOps, SubTab: state.OpsTabLearning},
	"workspace-backups":           {Route: state.RouteOps, SubTab: state.OpsTabBackups},
	"bastion-ssh":                 {Route: state.RouteOps, SubTab: state.OpsTabBastion},
	"colab-compute":               {Route: state.RouteOps, SubTab: state.OpsTabColab},
	"gitlab-ci-viewer":            {Route: state.RouteOps, SubTab: state.OpsTabGitLab},
	"web-sentinel":                {Route: state.RouteOps, SubTab: state.OpsTabWebSentinel},
	"dbx-viewer":                  {Route: state.RouteOps, SubTab: state.OpsTabDBX},
}

func boolPtr(v bool) *bool { return &v }

// OfficialPluginCatalog returns the canonical list of all 21 official Astrorder
// plugins matching plugins/official/*/plugin.json.
func OfficialPluginCatalog() []api.PluginSummary {
	return []api.PluginSummary{
		{
			ID:             "workspace-noosphere",
			Name:           "识海 · 个人认知中枢",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "领域隔离的个人识海脉络、决策原则、承诺追踪、话术推演与心智胶囊自动注入。",
			Author:         "Astrorder",
			Icon:           "noosphere",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "noosphere", Title: "识海", Path: "/noosphere", Category: "workspace"}},
			},
		},
		{
			ID:             "workspace-noosphere-avatar",
			Name:           "识海化身 · 语音球与常驻管家",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "桌面全息悬浮语音球、移动端语音交互球与常驻项目管家对话首页（默认关闭）。",
			Author:         "Astrorder",
			Icon:           "mic",
			Source:         "official",
			Enabled:        false,
			DefaultEnabled: boolPtr(false),
			RuntimeState:   "builtin",
			BackendType:    "none",
			DependsOn:      []string{"workspace-noosphere"},
		},
		{
			ID:             "workspace-meetings",
			Name:           "会议纪要与行动项",
			Version:        "1.0.0",
			Category:       "office",
			Description:    "本机离线实时边录边转写与独立悬浮胶囊，自由选用 AI 供应商边听边总结并联动待办收件箱。",
			Author:         "Astrorder",
			Icon:           "mic",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "meetings", Title: "会议纪要与录音", Path: "/meetings", Category: "office"}},
			},
		},
		{
			ID:             "workspace-digest",
			Name:           "智能工作复盘与周报",
			Version:        "1.0.0",
			Category:       "office",
			Description:    "按时间跨度自动汇总跨项目会话、Git 提交、任务检查点与 SQL 变更记录，一键生成日报/周报。",
			Author:         "Astrorder",
			Icon:           "file",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "digest", Title: "工作复盘与周报", Path: "/digest", Category: "office"}},
			},
		},
		{
			ID:             "workspace-groups",
			Name:           "多 Agent 群聊协作",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "将多个 Agent 拉入同一群聊房间进行接力协作与共享上下文。",
			Author:         "Astrorder",
			Icon:           "chat",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "groups", Title: "群聊协作", Path: "/groups", Category: "workspace"}},
			},
		},
		{
			ID:             "workspace-collab-stage",
			Name:           "工位小剧场",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "全景 2.5D 工位大厅与伴生人偶协作舞台，实时展示全部会话与子代理运行状态。",
			Author:         "Astrorder",
			Icon:           "bot",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "studio", Title: "工位", Path: "/studio", Category: "workspace"}},
			},
		},
		{
			ID:             "workspace-monitor",
			Name:           "多会话监控矩阵",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "在多窗格矩阵视图中同时观察并调度多个会话实时状态与 SOS 告警。",
			Author:         "Astrorder",
			Icon:           "activity",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "monitor", Title: "矩阵", Path: "/monitor", Category: "workspace"}},
			},
		},
		{
			ID:             "workspace-agent-accounts",
			Name:           "Agent 多账号与配额池",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "集中管理多账号切换与额度刷新（内置 Antigravity 平台配额池）。",
			Author:         "Astrorder",
			Icon:           "target",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "agentAccounts", Title: "Agent 账号管理", Path: "/agent-accounts", Category: "workspace"}},
			},
		},
		{
			ID:             "workspace-analytics-gateway",
			Name:           "LLM 网关同步与用量统计",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "对接模型中转网关同步多环境模型目录，并展示每日 Token 用量与费用统计。",
			Author:         "Astrorder",
			Icon:           "activity",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "analytics", Title: "用量统计", Path: "/analytics", Category: "workspace"}},
			},
		},
		{
			ID:             "workspace-backups",
			Name:           "定时备份与快照",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "按计划备份指定项目目录与文件并支持版本回滚和恢复钩子。",
			Author:         "Astrorder",
			Icon:           "archive",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "backups", Title: "备份同步", Path: "/backups", Category: "workspace"}},
			},
		},
		{
			ID:             "workspace-learning-radar",
			Name:           "成长雷达（Bot 驱动主动学习）",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "定期扫描真实会话、Git 改动与 CI 失败痕迹，提炼知识盲区并提供间隔复习。",
			Author:         "Astrorder",
			Icon:           "orbit",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "builtin",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "learning", Title: "成长雷达", Path: "/learning", Category: "workspace"}},
			},
		},
		{
			ID:             "im-bridge",
			Name:           "消息通道",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "对接微信 iLink Bot、钉钉与 Telegram 消息通道，支持扫码绑定与实时双向路由。",
			Author:         "Astrorder",
			Icon:           "send",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "ready",
			BackendType:    "builtin",
			Contributes: &api.PluginContributesSpec{
				Pages:   []api.PluginPageContribution{{ID: "imBridge", Title: "消息通道", Path: "/im-bridge", Category: "workspace"}},
				Viewers: []api.PluginViewerContribution{{ID: "im-bridge", Title: "消息通道"}},
			},
		},
		{
			ID:             "web-sentinel",
			Name:           "网页哨兵",
			Version:        "1.0.0",
			Category:       "workspace",
			Description:    "网页变更监测、待审批 OA Diff 预警与价格追踪守护引擎。",
			Author:         "Astrorder",
			Icon:           "eye",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "ready",
			BackendType:    "builtin",
			Contributes: &api.PluginContributesSpec{
				Pages: []api.PluginPageContribution{{ID: "webSentinel", Title: "网页哨兵", Path: "/web-sentinel", Category: "workspace"}},
			},
		},
		{
			ID:             "wechat-mp-secret",
			Name:           "微信公众号密钥与发布适配",
			Version:        "1.0.0",
			Category:       "office",
			Description:    "零暴露微信公众号凭据代理与草稿素材发布适配（默认关闭）。",
			Author:         "Astrorder",
			Icon:           "approval-strict",
			Source:         "official",
			Enabled:        false,
			DefaultEnabled: boolPtr(false),
			RuntimeState:   "builtin",
			BackendType:    "builtin",
		},
		{
			ID:             "drawio-viewer",
			Name:           "流程图与架构图编辑器",
			Version:        "1.0.0",
			Category:       "diagram",
			Description:    "交互式查看与全功能编辑 Draw.io 矢量架构图、泳道图及流程图 (.drawio / .dio)。",
			Author:         "Astrorder",
			Icon:           "layers",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "ready",
			BackendType:    "none",
			Frontend:       &api.PluginFrontendSpec{Mode: "esm", Entry: "ui/entry.js"},
			Contributes: &api.PluginContributesSpec{
				Viewers: []api.PluginViewerContribution{{ID: "drawio-viewer", Title: "Draw.io 流程图", Extensions: []string{".drawio", ".dio"}}},
			},
		},
		{
			ID:             "excalidraw-viewer",
			Name:           "手绘白板",
			Version:        "1.0.0",
			Category:       "diagram",
			Description:    "Excalidraw 轻量自由手绘白板与拓扑标注 (.excalidraw)。",
			Author:         "Astrorder",
			Icon:           "edit",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "ready",
			BackendType:    "none",
			Frontend:       &api.PluginFrontendSpec{Mode: "esm", Entry: "ui/entry.js"},
			Contributes: &api.PluginContributesSpec{
				Viewers: []api.PluginViewerContribution{{ID: "excalidraw-viewer", Title: "Excalidraw 白板", Extensions: []string{".excalidraw"}}},
			},
		},
		{
			ID:             "three-viewer",
			Name:           "3D 模型/CAD 预览",
			Version:        "1.0.0",
			Category:       "media",
			Description:    "Three.js WebGL 实时 3D 轨道检视 (.glb / .gltf / .obj / .stl)。",
			Author:         "Astrorder",
			Icon:           "cube",
			Source:         "official",
			Enabled:        false,
			DefaultEnabled: boolPtr(false),
			RuntimeState:   "ready",
			BackendType:    "none",
			Frontend:       &api.PluginFrontendSpec{Mode: "esm", Entry: "ui/entry.js"},
			Contributes: &api.PluginContributesSpec{
				Viewers: []api.PluginViewerContribution{{ID: "three-viewer", Title: "3D 模型 / CAD 预览", Extensions: []string{".glb", ".gltf", ".obj", ".stl"}}},
			},
		},
		{
			ID:             "bastion-ssh",
			Name:           "SSH 桥接",
			Version:        "1.0.0",
			Category:       "development",
			Description:    "将 Xshell / SecureCRT 中已登录的远程 SSH 终端实时桥接至侧边工作台，支持只读放行与高危审批。",
			Author:         "Astrorder",
			Icon:           "terminal",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "ready",
			BackendType:    "builtin",
			Contributes: &api.PluginContributesSpec{
				Viewers: []api.PluginViewerContribution{{ID: "bastion-ssh", Title: "SSH 桥接"}},
			},
		},
		{
			ID:             "colab-compute",
			Name:           "Colab 算力台",
			Version:        "1.0.0",
			Category:       "runtime",
			Description:    "直连 Google Colab 官方算力池，支持 GPU 抢卡（H100 / A100 / L4 / T4）与自动释放守护。",
			Author:         "Astrorder",
			Icon:           "rocket",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "ready",
			BackendType:    "builtin",
			Contributes: &api.PluginContributesSpec{
				Pages:   []api.PluginPageContribution{{ID: "colabCompute", Title: "Colab 算力台", Path: "/colab-compute", Category: "runtime"}},
				Viewers: []api.PluginViewerContribution{{ID: "colab-compute", Title: "Colab 算力监控"}},
			},
		},
		{
			ID:             "dbx-viewer",
			Name:           "DBX 数据库工作台",
			Version:        "1.0.0",
			Category:       "development",
			Description:    "数据库查询工作台，支持点击 .sql 文件与 SQL 代码块一键载入，人工核对后执行。",
			Author:         "Astrorder",
			Icon:           "file-code",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "ready",
			BackendType:    "none",
			Contributes: &api.PluginContributesSpec{
				Viewers: []api.PluginViewerContribution{{ID: "dbx-viewer", Title: "DBX 数据库工作台"}},
			},
		},
		{
			ID:             "gitlab-ci-viewer",
			Name:           "GitLab CI/CD 流水线",
			Version:        "1.0.0",
			Category:       "development",
			Description:    "实时查看 GitLab 流水线状态、Stage/Job 详情与失败日志追溯，一键重试或取消。",
			Author:         "Astrorder",
			Icon:           "git-branch",
			Source:         "official",
			Enabled:        true,
			DefaultEnabled: boolPtr(true),
			RuntimeState:   "ready",
			BackendType:    "builtin",
			Contributes: &api.PluginContributesSpec{
				Viewers: []api.PluginViewerContribution{{ID: "gitlab-ci-viewer", Title: "GitLab CI/CD 流水线"}},
			},
		},
	}
}

func isHeavyViewerPlugin(p api.PluginSummary) bool {
	switch p.ID {
	case "drawio-viewer", "excalidraw-viewer", "three-viewer":
		return true
	}
	cat := strings.ToLower(strings.TrimSpace(p.Category))
	if cat == "diagram" || cat == "media" || cat == "viewer" {
		return true
	}
	if p.Contributes != nil && len(p.Contributes.Viewers) > 0 && len(p.Contributes.Pages) == 0 {
		if _, isNative := nativeRoutesByPlugin[p.ID]; !isNative {
			return true
		}
	}
	return false
}

func pluginFilterCategory(p api.PluginSummary) string {
	if strings.EqualFold(strings.TrimSpace(p.Source), "external") {
		return PluginCatExternal
	}
	if isHeavyViewerPlugin(p) {
		return PluginCatViewer
	}
	return PluginCatWorkspace
}

func pluginDisplayIcon(p api.PluginSummary) string {
	if p.Icon != "" {
		switch strings.ToLower(strings.TrimSpace(p.Icon)) {
		case "noosphere", "sparkles":
			return "noosphere"
		case "mic", "microphone":
			return "mic"
		case "vector-triangle", "layers":
			return "layers"
		case "pencil", "edit":
			return "edit"
		case "box", "cube":
			return "cube"
		case "xshell-bridge", "terminal":
			return "terminal"
		case "gpu", "rocket":
			return "rocket"
		case "database", "file-code":
			return "file-code"
		case "gitlab", "git-branch":
			return "git-branch"
		case "message", "send":
			return "send"
		case "radar", "eye":
			return "eye"
		case "key", "approval-strict":
			return "approval-strict"
		case "archive":
			return "archive"
		case "compass", "orbit":
			return "orbit"
		case "layout-grid", "activity", "chart-bar":
			return "activity"
		case "users", "chat":
			return "chat"
		case "device-desktop", "bot":
			return "bot"
		case "notebook", "file":
			return "file"
		case "id", "target":
			return "target"
		}
	}
	if isHeavyViewerPlugin(p) {
		return "layers"
	}
	if strings.EqualFold(p.Source, "external") {
		return "prism"
	}
	return "prism"
}

// resolvePluginPageTarget returns either a native M2 route or a dynamic /ext-page/:pluginId/:pageId spec.
func resolvePluginPageTarget(p api.PluginSummary) (native *nativePluginRoute, dynamic *plugins_host.ViewerSpec) {
	if nr, ok := nativeRoutesByPlugin[p.ID]; ok {
		cp := nr
		return &cp, nil
	}
	if isHeavyViewerPlugin(p) {
		for _, ov := range plugins_host.OfficialHeavyViewers() {
			if ov.PluginID == p.ID {
				cp := ov
				return nil, &cp
			}
		}
	}
	pageID := p.ID
	title := firstNonEmpty(p.Name, p.ID)
	targetURL := ""
	if p.Contributes != nil && len(p.Contributes.Pages) > 0 {
		pg := p.Contributes.Pages[0]
		if strings.TrimSpace(pg.ID) != "" {
			pageID = strings.TrimSpace(pg.ID)
		}
		if strings.TrimSpace(pg.Title) != "" {
			title = strings.TrimSpace(pg.Title)
		}
		if strings.HasPrefix(strings.TrimSpace(pg.Path), "/ext-page/") {
			targetURL = strings.TrimSpace(pg.Path)
		}
	}
	spec := plugins_host.ViewerSpecForPluginPage(p.ID, pageID, title, p.Description)
	if targetURL != "" {
		spec.TargetURL = targetURL
	}
	return nil, &spec
}

// mergePluginCatalog combines the 21 official plugins with store catalog, backend
// extensions list, and enabled flags without losing any official or external entries.
func mergePluginCatalog(
	storeCatalog []api.PluginSummary,
	backendExts []api.PluginSummary,
	enabledOverrides map[string]bool,
	storeEnabled map[string]bool,
) []api.PluginSummary {
	official := OfficialPluginCatalog()
	order := make([]string, 0, len(official)+len(storeCatalog)+len(backendExts))
	byID := make(map[string]api.PluginSummary, len(official)+len(backendExts))

	addOrMerge := func(item api.PluginSummary, fromRemote bool) {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			return
		}
		existing, exists := byID[id]
		if !exists {
			if item.Source == "" {
				if fromRemote {
					item.Source = "external"
				} else {
					item.Source = "official"
				}
			}
			if item.Version == "" {
				item.Version = "1.0.0"
			}
			if item.RuntimeState == "" {
				item.RuntimeState = "ready"
			}
			order = append(order, id)
			byID[id] = item
			return
		}
		if item.Name != "" {
			existing.Name = item.Name
		}
		if item.Version != "" {
			existing.Version = item.Version
		}
		if item.Category != "" {
			existing.Category = item.Category
		}
		if item.Description != "" {
			existing.Description = item.Description
		}
		if item.Author != "" {
			existing.Author = item.Author
		}
		if item.Icon != "" {
			existing.Icon = item.Icon
		}
		if item.Source != "" && existing.Source != "official" {
			existing.Source = item.Source
		}
		if item.RuntimeState != "" {
			existing.RuntimeState = item.RuntimeState
		}
		if item.RuntimeError != "" {
			existing.RuntimeError = item.RuntimeError
		}
		if item.BackendType != "" {
			existing.BackendType = item.BackendType
		}
		if item.Frontend != nil {
			existing.Frontend = item.Frontend
		}
		if item.Contributes != nil {
			existing.Contributes = item.Contributes
		}
		if len(item.Permissions) > 0 {
			existing.Permissions = item.Permissions
		}
		if len(item.PendingPermissions) > 0 {
			existing.PendingPermissions = item.PendingPermissions
		}
		if item.UIBaseURL != "" {
			existing.UIBaseURL = item.UIBaseURL
		}
		if item.ESMBaseURL != "" {
			existing.ESMBaseURL = item.ESMBaseURL
		}
		if fromRemote {
			existing.Enabled = item.Enabled
		}
		byID[id] = existing
	}

	for _, item := range official {
		addOrMerge(item, false)
	}
	for _, item := range storeCatalog {
		addOrMerge(item, true)
	}
	for _, item := range backendExts {
		addOrMerge(item, true)
	}

	out := make([]api.PluginSummary, 0, len(order))
	var externalIDs []string
	var officialIDs []string
	for _, id := range order {
		item := byID[id]
		if flag, ok := enabledOverrides[id]; ok {
			item.Enabled = flag
		}
		if flag, ok := storeEnabled[id]; ok {
			item.Enabled = flag
		}
		byID[id] = item
		if strings.EqualFold(item.Source, "external") {
			externalIDs = append(externalIDs, id)
		} else {
			officialIDs = append(officialIDs, id)
		}
	}
	sort.Strings(externalIDs)
	for _, id := range officialIDs {
		out = append(out, byID[id])
	}
	for _, id := range externalIDs {
		out = append(out, byID[id])
	}
	return out
}
