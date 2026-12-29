// Package ops implements the native MyGo Ops, Governance & Official Plugin Suite
// covering all 11 Astrorder operations and developer plugin workspaces.
package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	navRailWidth   float32 = 196
	headerHeight   float32 = 54
	maxContentW    float32 = 1360
	defaultTimeout         = 15 * time.Second
)

// Callbacks defines host integration hooks invoked by Ops workspaces.
type Callbacks struct {
	OnOpenSession   func(agentID, sessionID string)
	OnOpenWebViewer func(title, url string)
}

type navItem struct {
	ID        string
	Label     string
	Title     string
	PluginID  string
	Subtitle  string
	Icon      string
	SkeuoIcon string
	Group     string // "governance" | "plugins"
}

var opsNavItems = []navItem{
	// 运营治理
	{
		ID:        state.OpsTabMonitor,
		Label:     "统一监控",
		Title:     "统一监控",
		PluginID:  "workspace-monitor",
		Subtitle:  "多会话实时监控矩阵、Swarm 遥测、SOS 告警与工作区 Watch 规则",
		Icon:      "activity",
		SkeuoIcon: "monitor",
		Group:     "governance",
	},
	{
		ID:        state.OpsTabAccounts,
		Label:     "账号与配额",
		Title:     "Agent 账号池与配额",
		PluginID:  "workspace-agent-accounts",
		Subtitle:  "Antigravity 多账号切换/导入/保存与 Codex/Grok 平台配额监控",
		Icon:      "sliders",
		SkeuoIcon: "accounts",
		Group:     "governance",
	},
	{
		ID:        state.OpsTabAnalytics,
		Label:     "用量统计",
		Title:     "用量统计",
		PluginID:  "workspace-analytics-gateway",
		Subtitle:  "会话 Token 消耗分布、每日趋势与星序 CLI 使用统计",
		Icon:      "bolt",
		SkeuoIcon: "analytics",
		Group:     "governance",
	},
	{
		ID:        state.OpsTabDigest,
		Label:     "每日简报",
		Title:     "每日工作简报",
		PluginID:  "workspace-digest",
		Subtitle:  "多源活动素材一键采集、模板化 AI 简报生成与历史归档阅读",
		Icon:      "file",
		SkeuoIcon: "digest",
		Group:     "governance",
	},
	{
		ID:        state.OpsTabLearning,
		Label:     "学习雷达",
		Title:     "学习雷达",
		PluginID:  "workspace-learning-radar",
		Subtitle:  "自动发现知识盲区与高频摩擦点，驱动间隔复习与引导学习会话",
		Icon:      "brain",
		SkeuoIcon: "learning",
		Group:     "governance",
	},
	{
		ID:        state.OpsTabBackups,
		Label:     "备份管理",
		Title:     "版本化备份管理",
		PluginID:  "workspace-backups",
		Subtitle:  "本地/SSH/WSL 备份目标、定时任务调度、历史快照与一键恢复",
		Icon:      "archive",
		SkeuoIcon: "backups",
		Group:     "governance",
	},
	// 开发者插件
	{
		ID:        state.OpsTabBastion,
		Label:     "堡垒机 SSH",
		Title:     "堡垒机 SSH 运维控制台",
		PluginID:  "bastion-ssh",
		Subtitle:  "在线会话终端实时输出、受控命令执行、高危审批待办与审计日志",
		Icon:      "terminal",
		SkeuoIcon: "terminal",
		Group:     "plugins",
	},
	{
		ID:        state.OpsTabColab,
		Label:     "Colab GPU",
		Title:     "Google Colab GPU 算力队列",
		PluginID:  "colab-compute",
		Subtitle:  "CU 配额监控、GPU 遥测探活、运行时释放与后台训练任务编排",
		Icon:      "lightning",
		SkeuoIcon: "compute",
		Group:     "plugins",
	},
	{
		ID:        state.OpsTabGitLab,
		Label:     "GitLab CI",
		Title:     "GitLab CI 流水线",
		PluginID:  "gitlab-ci-viewer",
		Subtitle:  "多实例流水线列表、Stage/Job 状态矩阵、重试取消与等宽失败日志",
		Icon:      "git-branch",
		SkeuoIcon: "git-branch",
		Group:     "plugins",
	},
	{
		ID:        state.OpsTabWebSentinel,
		Label:     "网页哨兵",
		Title:     "网页哨兵中控",
		PluginID:  "web-sentinel",
		Subtitle:  "待审批 OA Diff 卡片、浏览器扩展桥接、变更事件流与价格追踪序列",
		Icon:      "eye",
		SkeuoIcon: "web-sentinel",
		Group:     "plugins",
	},
	{
		ID:        state.OpsTabDBX,
		Label:     "DBX 查询",
		Title:     "DBX 数据查询执行器",
		PluginID:  "dbx-viewer",
		Subtitle:  "数据库连接/库/Schema 导航、SQL 执行与取消、结果集表格渲染",
		Icon:      "layers",
		SkeuoIcon: "database",
		Group:     "plugins",
	},
}

// Page renders the Braun ET66 Ops, Governance & Official Plugin Suite workbench.
type Page struct {
	store  *state.Store
	client *api.Client
	cb     Callbacks

	mu            sync.RWMutex
	activeTab     string
	badgesLoaded  bool
	badgesLoading bool
	badgeSOS      int
	badgeBastion  int
	badgeSentinel int
	badgeLearning int
	badgeColab    int
	lastSvc       ui.Services
	hasSvc        bool

	reqSeq atomic.Uint64

	// UI-thread-only render state
	mdOpts        markdown.Options
	compactMode   bool
	inUnifiedView bool

	// Per-workspace states
	monitor   monitorState
	accounts  accountsState
	analytics analyticsState
	digest    digestState
	learning  learningState
	backups   backupsState
	bastion   bastionState
	colab     colabState
	gitlab    gitlabState
	sentinel  sentinelState
	dbx       dbxState
}

// NewPage creates a new Ops suite Page bound to store, client, and callbacks.
func NewPage(store *state.Store, client *api.Client, cb Callbacks) *Page {
	initialTab := state.OpsTabMonitor
	if store != nil {
		if route, sub := store.CurrentRoute(); route == state.RouteOps {
			if norm := normalizeOpsTab(sub); norm != "" {
				initialTab = norm
			}
		}
	}
	p := &Page{
		store:     store,
		client:    client,
		cb:        cb,
		activeTab: initialTab,
	}
	p.initDefaults()
	return p
}

func (p *Page) initDefaults() {
	now := time.Now()
	p.accounts.platform = "agy"
	p.accounts.envID = "local"
	p.accounts.refreshAllMin = 0
	p.accounts.refreshCurrentMin = 5
	p.accounts.agyQuotas = make(map[string]*api.AgyQuota)
	p.accounts.platQuotas = make(map[string]*api.AgyQuota)
	p.monitor.subTab = "matrix"
	p.monitor.layoutCols = 2
	p.monitor.viewMode = "grid"
	p.monitor.cardInputs = make(map[string]string)
	p.analytics.subTab = "direct"
	p.analytics.directRange = "7d"
	p.analytics.directSurface = "all"
	p.analytics.directConnectionID = "all"
	p.analytics.agentRange = "7d"
	p.digest.fromBuf = now.AddDate(0, 0, -7).Format("2006-01-02")
	p.digest.toBuf = now.Format("2006-01-02")
	p.learning.lookbackDays = 7
	p.learning.viewTab = "radar"
	p.backups.newScheduleMode = "manual"
	p.backups.newRetentionBuf = "20"
	p.bastion.subTab = "terminal"
	p.bastion.cfgPolicy = "manual"
	p.bastion.cfgTimeoutBuf = "60"
	p.colab.jobTab = "active"
	p.colab.newMode = "script"
	p.colab.newTemplate = "custom_script"
	p.colab.newGPUPriority = []string{"G4", "H100", "A100", "L4", "T4"}
	p.colab.newGPUPriorityBuf = "G4,H100,A100,L4,T4"
	p.colab.newHighMem = true
	p.colab.newMountDrive = true
	p.gitlab.tailLines = 200
	p.sentinel.subTab = "overview"
	p.sentinel.eventFilter = "all"
	p.sentinel.oaFormFields = make(map[string][]sentinelFormField)
	p.sentinel.oaFormValues = make(map[string]map[string]string)
	p.sentinel.oaFormErrors = make(map[string]string)
	p.dbx.sqlBuf = "SELECT 1 AS ok;"
	p.dbx.maxRows = 100
}

// normalizeOpsTab maps canonical tab IDs, shorthand aliases, and plugin IDs to canonical state.OpsTab* constants.
func normalizeOpsTab(tab string) string {
	switch strings.ToLower(strings.TrimSpace(tab)) {
	case "", state.OpsTabMonitor, "workspace-monitor":
		return state.OpsTabMonitor
	case state.OpsTabAccounts, "workspace-agent-accounts", "agent-accounts":
		return state.OpsTabAccounts
	case state.OpsTabAnalytics, "workspace-analytics-gateway", "analytics-gateway":
		return state.OpsTabAnalytics
	case state.OpsTabDigest, "workspace-digest":
		return state.OpsTabDigest
	case state.OpsTabLearning, "workspace-learning-radar", "learning-radar":
		return state.OpsTabLearning
	case state.OpsTabBackups, "workspace-backups":
		return state.OpsTabBackups
	case state.OpsTabBastion, "bastion-ssh":
		return state.OpsTabBastion
	case state.OpsTabColab, "colab-compute":
		return state.OpsTabColab
	case state.OpsTabGitLab, "gitlab-ci-viewer", "gitlab-ci":
		return state.OpsTabGitLab
	case state.OpsTabWebSentinel, "sentinel", "web_sentinel":
		return state.OpsTabWebSentinel
	case state.OpsTabDBX, "dbx-viewer", "dbxexec", "dbx-exec":
		return state.OpsTabDBX
	default:
		return state.OpsTabMonitor
	}
}

// normalizeSidecarPanel maps developer plugin panel IDs and aliases to canonical state.OpsTab* constants.
// Returns "" if panelID is not one of the 5 Right Sidecar developer plugins.
func normalizeSidecarPanel(panelID string) string {
	switch strings.ToLower(strings.TrimSpace(panelID)) {
	case state.OpsTabBastion, "bastion-ssh":
		return state.OpsTabBastion
	case state.OpsTabColab, "colab-compute":
		return state.OpsTabColab
	case state.OpsTabGitLab, "gitlab-ci-viewer", "gitlab-ci":
		return state.OpsTabGitLab
	case state.OpsTabWebSentinel, "sentinel", "web_sentinel":
		return state.OpsTabWebSentinel
	case state.OpsTabDBX, "dbx-viewer", "dbxexec", "dbx-exec":
		return state.OpsTabDBX
	default:
		return ""
	}
}

func (p *Page) rememberServices(svc ui.Services) {
	p.mu.Lock()
	p.lastSvc = svc
	p.hasSvc = true
	p.mu.Unlock()
}

func (p *Page) isCompact(c *ui.Context) bool {
	if p != nil && p.compactMode {
		return true
	}
	if c != nil {
		if w, _ := c.Size(); w > 0 && w < 680 {
			return true
		}
	}
	return false
}

// PendingCounts returns live badge counts for Swarm SOS alerts, pending Bastion
// SSH approvals, and pending Web Sentinel OA decisions. If counts have not yet
// been fetched and a client is configured, it kicks off a single non-blocking
// background prefetch.
func (p *Page) PendingCounts() (sosCount, bastionApprovals, sentinelPendingOA int) {
	if p == nil {
		return 0, 0, 0
	}
	p.mu.RLock()
	sosCount = p.badgeSOS
	bastionApprovals = p.badgeBastion
	sentinelPendingOA = p.badgeSentinel
	needFetch := p.client != nil && !p.badgesLoaded && !p.badgesLoading
	svc := p.lastSvc
	hasSvc := p.hasSvc
	p.mu.RUnlock()

	if needFetch {
		p.ensureBadgesLoadedInternal(svc, hasSvc)
	}
	return sosCount, bastionApprovals, sentinelPendingOA
}

// SetTab switches the active Ops workspace tab (accepting canonical IDs, shorthand aliases, or plugin IDs).
func (p *Page) SetTab(tab string) {
	if p == nil {
		return
	}
	norm := normalizeOpsTab(tab)
	p.mu.Lock()
	p.activeTab = norm
	p.mu.Unlock()
}

// ActiveTab returns the canonical active Ops workspace tab ID.
func (p *Page) ActiveTab() string {
	if p == nil {
		return state.OpsTabMonitor
	}
	p.mu.RLock()
	t := p.activeTab
	p.mu.RUnlock()
	if t == "" {
		return state.OpsTabMonitor
	}
	return t
}

func findNavItem(id string) navItem {
	for _, it := range opsNavItems {
		if it.ID == id {
			return it
		}
	}
	return opsNavItems[0]
}

// View renders the complete Braun ET66 Ops Suite layout (with inner nav rail) into c.
func (p *Page) View(c *ui.Context) {
	if p == nil || c == nil {
		return
	}
	dark := p.isDark(c)
	pal := theme.For(dark)
	svc := c.Services()
	p.rememberServices(svc)
	p.syncMarkdownTheme(pal)
	p.drainOpsStatusToasts()

	activeTab := p.ActiveTab()
	item := findNavItem(activeTab)

	// Trigger lightweight badge prefetch & lazy active-tab load once.
	p.ensureBadgesLoaded(svc)
	p.ensureTabLoaded(activeTab, svc)

	prevUnified := p.inUnifiedView
	p.inUnifiedView = true
	defer func() { p.inUnifiedView = prevUnified }()

	ui.Row(c).
		Key("ops-page-root").
		Fill().
		Background(pal.CanvasBg).
		Children(func() {
			// Compact Left Sub-Nav Rail (196px)
			p.renderNavRail(c, pal, svc, activeTab)

			// Spacious Right Scrollable Workspace Canvas
			ui.Column(c).
				Key("ops-workspace").
				Grow(1).
				MinWidth(0).
				FillHeight().
				Background(pal.CanvasBg).
				Children(func() {
					p.renderWorkspaceHeader(c, pal, svc, item)
					p.renderWorkspaceScrollBody(c, pal, svc, activeTab)
				})
		})
}

// ViewDirect is an alias of ViewSingleTab rendering the specified Ops workspace
// full-width without the legacy inner sub-rail.
func (p *Page) ViewDirect(c *ui.Context, tab string) {
	p.ViewSingleTab(c, tab)
}

// ViewSingleTab renders ONLY the specified Ops workspace cleanly full-width
// without the redundant 196px inner left sub-rail.
func (p *Page) ViewSingleTab(c *ui.Context, tab string) {
	if p == nil || c == nil {
		return
	}
	p.SetTab(tab)

	dark := p.isDark(c)
	pal := theme.For(dark)
	svc := c.Services()
	p.rememberServices(svc)
	p.syncMarkdownTheme(pal)
	p.drainOpsStatusToasts()

	activeTab := p.ActiveTab()
	item := findNavItem(activeTab)

	p.ensureBadgesLoaded(svc)
	p.ensureTabLoaded(activeTab, svc)

	prevUnified := p.inUnifiedView
	p.inUnifiedView = false
	defer func() { p.inUnifiedView = prevUnified }()

	ui.Column(c).
		Key("ops-single-workspace").
		Fill().
		MinWidth(0).
		MinHeight(0).
		Background(pal.CanvasBg).
		Children(func() {
			// Only DBX uses the generic header; all other workspaces render their
			// authentic 1:1 WebView top chrome directly inside the workspace body.
			if activeTab == state.OpsTabDBX {
				p.renderWorkspaceHeader(c, pal, svc, item)
			}
			p.renderWorkspaceScrollBody(c, pal, svc, activeTab)
		})
}

// ViewSidecarPanel renders one of the 5 developer plugins ("bastion", "colab",
// "gitlab", "sentinel"/"web-sentinel", "dbx") cleanly inside a compact Right
// Sidecar column (360px–640px wide) with zero horizontal clipping.
func (p *Page) ViewSidecarPanel(c *ui.Context, panelID string) {
	if p == nil || c == nil {
		return
	}
	dark := p.isDark(c)
	pal := theme.For(dark)
	svc := c.Services()
	p.rememberServices(svc)
	p.syncMarkdownTheme(pal)
	p.drainOpsStatusToasts()

	tab := normalizeSidecarPanel(panelID)
	if tab == "" {
		ui.Column(c).
			Key("ops-sidecar-unknown").
			Grow(1).
			FillWidth().
			MinWidth(0).
			MinHeight(0).
			Padding(14).
			Background(pal.CanvasBg).
			Children(func() {
				opsEmptyState(c, pal, "sliders", "未知的侧边栏插件面板", "支持的面板: bastion · colab · gitlab · sentinel · dbx")
			})
		return
	}

	item := findNavItem(tab)
	p.ensureBadgesLoaded(svc)
	p.ensureTabLoaded(tab, svc)

	prevCompact := p.compactMode
	p.compactMode = true
	defer func() { p.compactMode = prevCompact }()

	// GitLab CI renders its own authentic 1:1 repo header and independent 2-pane
	// master-detail split (bounded height, independent left/right scroll + collapsible
	// bottom log dock) matching plugins/official/gitlab-ci-viewer/src/GitLabCIViewer.tsx.
	if tab == state.OpsTabGitLab {
		root := ui.Column(c).
			Key("ops-sidecar-" + tab).
			Grow(1).
			FillWidth().
			MinWidth(0).
			MinHeight(0).
			Background(pal.CanvasBg).
			Clip()
		if b := root.Bounds(); b.W > 0 {
			p.recordGitLabPanelWidth(b.W, svc)
		}
		root.Children(func() {
			p.renderGitLab(c, pal, svc)
		})
		return
	}

	ui.Column(c).
		Key("ops-sidecar-" + tab).
		Grow(1).
		FillWidth().
		MinWidth(0).
		MinHeight(0).
		Background(pal.CanvasBg).
		Clip().
		Children(func() {
			p.renderSidecarHeader(c, pal, svc, item)

			ui.Scroll(c.Key("ops-sidecar-scroll-" + tab)).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).
						WidthPercent(100).
						MinWidth(0).
						Padding(10, 10, 20, 10).
						Gap(10).
						Children(func() {
							p.renderTabContent(c, pal, svc, tab)
						})
				})
		})
}

func (p *Page) renderWorkspaceScrollBody(c *ui.Context, pal theme.Palette, svc ui.Services, activeTab string) {
	if activeTab == state.OpsTabGitLab {
		root := ui.Column(c).
			Key("ops-gitlab-workspace-" + activeTab).
			Grow(1).
			FillWidth().
			MinWidth(0).
			MinHeight(0).
			Background(pal.CanvasBg).
			Clip()
		if b := root.Bounds(); b.W > 0 {
			p.recordGitLabPanelWidth(b.W, svc)
		}
		root.Children(func() {
			p.renderGitLab(c, pal, svc)
		})
		return
	}
	ui.Scroll(c.Key("ops-scroll-" + activeTab)).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			ui.Row(c).
				FillWidth().
				Justify(ui.Center).
				Children(func() {
					ui.Column(c).
						WidthPercent(100).
						MaxWidth(maxContentW).
						MinWidth(0).
						Padding(16, 20, 28, 20).
						Gap(14).
						Children(func() {
							p.renderTabContent(c, pal, svc, activeTab)
						})
				})
		})
}

func (p *Page) renderTabContent(c *ui.Context, pal theme.Palette, svc ui.Services, activeTab string) {
	switch activeTab {
	case state.OpsTabMonitor:
		p.renderMonitor(c, pal, svc)
	case state.OpsTabAccounts:
		p.renderAccounts(c, pal, svc)
	case state.OpsTabAnalytics:
		p.renderAnalytics(c, pal, svc)
	case state.OpsTabDigest:
		p.renderDigest(c, pal, svc)
	case state.OpsTabLearning:
		p.renderLearning(c, pal, svc)
	case state.OpsTabBackups:
		p.renderBackups(c, pal, svc)
	case state.OpsTabBastion:
		p.renderBastion(c, pal, svc)
	case state.OpsTabColab:
		p.renderColab(c, pal, svc)
	case state.OpsTabGitLab:
		p.renderGitLab(c, pal, svc)
	case state.OpsTabWebSentinel:
		p.renderSentinel(c, pal, svc)
	case state.OpsTabDBX:
		p.renderDBX(c, pal, svc)
	default:
		p.renderMonitor(c, pal, svc)
	}
}

func (p *Page) renderSidecarHeader(c *ui.Context, pal theme.Palette, svc ui.Services, item navItem) {
	loading := p.isTabLoading(item.ID)
	p.mu.RLock()
	bastionCount := p.badgeBastion
	sentinelCount := p.badgeSentinel
	colabCount := p.badgeColab
	p.mu.RUnlock()

	ui.Row(c).
		Key("ops-sidecar-header-" + item.ID).
		FillWidth().
		Height(42).
		Padding(0, 12).
		Gap(8).
		AlignItems(ui.Center).
		Background(pal.CardBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			ui.Box(c).
				Size(26, 26).
				Radius(7).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Shrink(0).
				Children(func() {
					opsSkeuoIcon(c, item.SkeuoIcon, item.Icon, 20, pal.Orange)
				})

			ui.Text(c, item.Label).
				FontSize(13).
				Bold().
				TextColor(pal.Ink).
				SingleLine().
				Ellipsis("…").
				Grow(1).
				MinWidth(0)

			switch item.ID {
			case state.OpsTabBastion:
				if bastionCount > 0 {
					opsPill(c, pal, fmt.Sprintf("%d 待批", bastionCount), pal.AmberSoft, pal.Amber)
				}
			case state.OpsTabWebSentinel:
				if sentinelCount > 0 {
					opsPill(c, pal, fmt.Sprintf("%d 待审", sentinelCount), pal.OrangeSoft, pal.Orange)
				}
			case state.OpsTabColab:
				if colabCount > 0 {
					opsPill(c, pal, fmt.Sprintf("%d GPU", colabCount), pal.EmeraldSoft, pal.Emerald)
				}
			}

			if loading {
				theme.LiveSpinner(c, pal, 13)
			}
			refBtn := opsButton(c, pal, "ops-sidecar-refresh-"+item.ID, "refresh", "刷新", false, false)
			if refBtn.Clicked() {
				p.refreshTab(item.ID, svc)
			}
		})
}

func (p *Page) renderNavRail(c *ui.Context, pal theme.Palette, svc ui.Services, activeTab string) {
	p.mu.RLock()
	sosBadge := p.badgeSOS
	bastionBadge := p.badgeBastion
	sentinelBadge := p.badgeSentinel
	learningBadge := p.badgeLearning
	colabBadge := p.badgeColab
	p.mu.RUnlock()

	ui.Column(c).
		Key("ops-nav-rail").
		Width(navRailWidth).
		FillHeight().
		Shrink(0).
		Background(pal.SidebarBg).
		BorderWidth(0, 1, 0, 0).
		BorderColor(pal.Border).
		Children(func() {
			// Rail header
			ui.Row(c).
				FillWidth().
				Height(headerHeight).
				Padding(0, 12).
				Gap(8).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					ui.Box(c).
						Size(26, 26).
						Radius(7).
						Background(pal.OrangeSoft).
						Center().
						Shrink(0).
						Children(func() {
							opsIcon(c, "sliders", 13, pal.Orange)
						})
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						ui.Text(c, "运维与插件").FontSize(13).Bold().TextColor(pal.Ink).SingleLine()
						ui.Text(c, "OPS & PLUGINS").Font("monospace").FontSize(9.5).TextColor(pal.Subtle).SingleLine()
					})
				})

			// Scrollable grouped nav list
			ui.Scroll(c.Key("ops-nav-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).
						FillWidth().
						Padding(10, 8, 16, 8).
						Gap(4).
						Children(func() {
							p.renderNavGroup(c, pal, svc, "运营治理", "governance", activeTab, map[string]navBadge{
								state.OpsTabMonitor:  {count: sosBadge, bg: pal.RedSoft, fg: pal.Red},
								state.OpsTabLearning: {count: learningBadge, bg: pal.AmberSoft, fg: pal.Amber},
							})

							ui.Box(c).FillWidth().Height(1).Margin(6, 6).Background(pal.Border)

							p.renderNavGroup(c, pal, svc, "开发者插件", "plugins", activeTab, map[string]navBadge{
								state.OpsTabBastion:     {count: bastionBadge, bg: pal.AmberSoft, fg: pal.Amber},
								state.OpsTabColab:       {count: colabBadge, bg: pal.EmeraldSoft, fg: pal.Emerald},
								state.OpsTabWebSentinel: {count: sentinelBadge, bg: pal.OrangeSoft, fg: pal.Orange},
							})
						})
				})
		})
}

type navBadge struct {
	count int
	bg    ui.Color
	fg    ui.Color
}

func (p *Page) renderNavGroup(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	heading, groupKey, activeTab string,
	badges map[string]navBadge,
) {
	ui.Text(c, heading).
		FontSize(10.5).
		FontWeight(700).
		TextColor(pal.Subtle).
		Padding(4, 8, 4, 8).
		SingleLine()

	for _, it := range opsNavItems {
		if it.Group != groupKey {
			continue
		}
		it := it
		selected := it.ID == activeTab
		bg := ui.Color{}
		fg := pal.Muted
		iconCol := pal.Muted
		borderCol := ui.Color{}
		if selected {
			bg = pal.CardBg
			fg = pal.Ink
			iconCol = pal.Orange
			borderCol = pal.Border
		}

		row := ui.Row(c).
			Key("ops-nav-"+it.ID).
			FillWidth().
			Height(34).
			Padding(0, 9).
			Gap(8).
			AlignItems(ui.Center).
			Radius(8).
			Label(it.Label).
			Cursor(ui.CursorPointer)
		if selected {
			row.Background(bg).Border(1, borderCol)
		} else if row.Hovered() {
			row.Background(pal.CardHover)
			fg = pal.Ink
		}

		b := badges[it.ID]
		row.Children(func() {
			opsSkeuoIcon(c, it.SkeuoIcon, it.Icon, 18, iconCol)
			ui.Text(c, it.Label).
				FontSize(12.5).
				FontWeight(condWeight(selected, 650, 500)).
				TextColor(fg).
				SingleLine().
				Ellipsis("…").
				Grow(1).
				MinWidth(0)
			if b.count > 0 {
				ui.Box(c).
					Key("ops-badge-"+it.ID).
					Padding(1, 6).
					Radius(99).
					Background(b.bg).
					Shrink(0).
					Children(func() {
						ui.Text(c, strconv.Itoa(b.count)).
							Font("monospace").
							FontSize(10.5).
							Bold().
							TextColor(b.fg).
							SingleLine()
					})
			}
		})
		if row.Clicked() {
			p.SetTab(it.ID)
			if p.store != nil {
				if r, _ := p.store.CurrentRoute(); r == state.RouteOps {
					p.store.Navigate(state.RouteOps, it.ID)
				}
			}
			p.ensureTabLoaded(it.ID, svc)
			svc.Invalidate()
		}
	}
}

func (p *Page) renderWorkspaceHeader(c *ui.Context, pal theme.Palette, svc ui.Services, item navItem) {
	loading := p.isTabLoading(item.ID)
	ui.Row(c).
		Key("ops-workspace-header").
		FillWidth().
		Height(headerHeight).
		Padding(0, 20).
		Gap(12).
		AlignItems(ui.Center).
		Background(pal.CardBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			ui.Box(c).
				Size(32, 32).
				Radius(8).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Shrink(0).
				Children(func() {
					opsSkeuoIcon(c, item.SkeuoIcon, item.Icon, 24, pal.Orange)
				})

			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, item.Title).FontSize(14.5).Bold().TextColor(pal.Ink).SingleLine()
					opsPill(c, pal, item.PluginID, pal.WellBg, pal.Muted)
				})
				ui.Text(c, item.Subtitle).
					FontSize(11.5).
					TextColor(pal.Muted).
					SingleLine().
					Ellipsis("…")
			})

			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if loading {
					theme.LiveSpinner(c, pal, 15)
				}
				refBtn := opsButton(c, pal, "ops-header-refresh", "refresh", "刷新", false, false)
				if refBtn.Clicked() {
					p.refreshTab(item.ID, svc)
				}
			})
		})
}

func (p *Page) ensureBadgesLoaded(svc ui.Services) {
	p.ensureBadgesLoadedInternal(svc, true)
}

func (p *Page) ensureBadgesLoadedInternal(svc ui.Services, hasSvc bool) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if p.badgesLoaded || p.badgesLoading {
		p.mu.Unlock()
		return
	}
	p.badgesLoading = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()

		var sosCount, bastionCount, sentinelCount int
		if sos, err := p.client.ListSwarmSOS(ctx); err == nil {
			for _, it := range sos {
				if !strings.EqualFold(it.Status, "resolved") && !strings.EqualFold(it.Status, "closed") {
					sosCount++
				}
			}
		}
		if aps, err := p.client.ListBastionApprovals(ctx); err == nil {
			for _, ap := range aps {
				if ap.Status == "" || strings.EqualFold(ap.Status, "pending") {
					bastionCount++
				}
			}
		}
		if oas, err := p.client.ListWebSentinelPendingOA(ctx, 20); err == nil {
			for _, oa := range oas {
				if oa.Status == "" || strings.EqualFold(oa.Status, "pending") {
					sentinelCount++
				}
			}
		}

		p.mu.Lock()
		p.badgesLoaded = true
		p.badgesLoading = false
		changed := false
		if !p.monitor.loaded {
			if p.badgeSOS != sosCount {
				changed = true
			}
			p.badgeSOS = sosCount
		}
		if !p.bastion.loaded {
			if p.badgeBastion != bastionCount {
				changed = true
			}
			p.badgeBastion = bastionCount
		}
		if !p.sentinel.loaded {
			if p.badgeSentinel != sentinelCount {
				changed = true
			}
			p.badgeSentinel = sentinelCount
		}
		if !hasSvc && p.hasSvc {
			svc = p.lastSvc
			hasSvc = true
		}
		p.mu.Unlock()

		if hasSvc {
			invalidateSafe(svc)
		}
		if changed && p.store != nil {
			p.store.Update(func(*state.State) {})
		}
	}()
}

func (p *Page) ensureTabLoaded(tab string, svc ui.Services) {
	if p.client == nil {
		return
	}
	switch tab {
	case state.OpsTabMonitor:
		p.mu.RLock()
		ready := p.monitor.loaded || p.monitor.loading
		p.mu.RUnlock()
		if !ready {
			p.loadMonitor("", svc)
		}
	case state.OpsTabAccounts:
		p.mu.RLock()
		ready := p.accounts.loaded || p.accounts.loading
		p.mu.RUnlock()
		if !ready {
			p.loadAccounts(false, svc)
		}
	case state.OpsTabAnalytics:
		p.ensureAnalyticsLoaded(svc)
	case state.OpsTabDigest:
		p.mu.RLock()
		ready := p.digest.loaded || p.digest.loading
		p.mu.RUnlock()
		if !ready {
			p.loadDigest(svc)
		}
	case state.OpsTabLearning:
		p.mu.RLock()
		ready := p.learning.loaded || p.learning.loading
		p.mu.RUnlock()
		if !ready {
			p.loadLearning(svc)
		}
	case state.OpsTabBackups:
		p.mu.RLock()
		ready := p.backups.loaded || p.backups.loading
		p.mu.RUnlock()
		if !ready {
			p.loadBackups(svc)
		}
	case state.OpsTabBastion:
		p.mu.RLock()
		ready := p.bastion.loaded || p.bastion.loading
		p.mu.RUnlock()
		if !ready {
			p.loadBastion(svc)
		}
	case state.OpsTabColab:
		p.mu.RLock()
		ready := p.colab.loaded || p.colab.loading
		p.mu.RUnlock()
		if !ready {
			p.loadColab(false, svc)
		}
	case state.OpsTabGitLab:
		p.mu.RLock()
		ready := p.gitlab.loaded || p.gitlab.loading
		p.mu.RUnlock()
		if !ready {
			p.loadGitLab(svc)
		}
	case state.OpsTabWebSentinel:
		p.mu.RLock()
		ready := p.sentinel.loaded || p.sentinel.loading
		p.mu.RUnlock()
		if !ready {
			p.loadSentinel(svc)
		}
	case state.OpsTabDBX:
		p.mu.RLock()
		ready := p.dbx.loaded || p.dbx.loading
		p.mu.RUnlock()
		if !ready {
			p.loadDBX(svc)
		}
	}
}

func (p *Page) refreshTab(tab string, svc ui.Services) {
	switch tab {
	case state.OpsTabMonitor:
		p.refreshMonitor(svc)
	case state.OpsTabAccounts:
		p.loadAccounts(true, svc)
	case state.OpsTabAnalytics:
		p.refreshAnalytics(svc)
	case state.OpsTabDigest:
		p.loadDigest(svc)
	case state.OpsTabLearning:
		p.loadLearning(svc)
	case state.OpsTabBackups:
		p.loadBackups(svc)
	case state.OpsTabBastion:
		p.loadBastion(svc)
	case state.OpsTabColab:
		p.refreshColab(svc)
	case state.OpsTabGitLab:
		p.loadGitLab(svc)
	case state.OpsTabWebSentinel:
		p.loadSentinel(svc)
	case state.OpsTabDBX:
		p.loadDBX(svc)
	}
}

func (p *Page) isTabLoading(tab string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	switch tab {
	case state.OpsTabMonitor:
		return p.monitor.loading || len(p.monitor.msgFetching) > 0
	case state.OpsTabAccounts:
		return p.accounts.loading
	case state.OpsTabAnalytics:
		return p.analytics.directLoading || p.analytics.agentLoading
	case state.OpsTabDigest:
		return p.digest.loading || p.digest.collecting || p.digest.generating
	case state.OpsTabLearning:
		return p.learning.loading || p.learning.scanning
	case state.OpsTabBackups:
		return p.backups.loading || p.backups.running
	case state.OpsTabBastion:
		return p.bastion.loading || p.bastion.executing
	case state.OpsTabColab:
		return p.colab.loading || p.colab.probing
	case state.OpsTabGitLab:
		return p.gitlab.loading || p.gitlab.traceLoading
	case state.OpsTabWebSentinel:
		return p.sentinel.loading
	case state.OpsTabDBX:
		return p.dbx.loading || p.dbx.executing
	default:
		return false
	}
}

func (p *Page) isDark(c *ui.Context) bool {
	if p.store != nil {
		var dark bool
		p.store.Read(func(st *state.State) {
			dark = st.Dark
		})
		return dark
	}
	if c != nil && c.Theme() != nil {
		return c.Theme().Dark
	}
	return false
}

func (p *Page) syncMarkdownTheme(pal theme.Palette) {
	mt := theme.MarkdownTheme(pal)
	mt.CodeBlockBackground = pal.CodeBg
	mt.CodeBlockBorder = pal.CodeBorder
	mt.CodeBlockRadius = 8
	mt.CodeBlockPadding = 0.8
	mt.QuoteBar = pal.QuoteBar
	mt.QuoteText = pal.Muted
	mt.TableBorder = pal.Border
	mt.TableHeader = pal.CardHover
	mt.TableStripe = pal.CardActive
	mt.Rule = pal.Border
	mt.Checkbox = pal.Orange
	p.mdOpts.Theme = mt
	p.mdOpts.Extensions = parser.Default
	p.mdOpts.ShareSelection = true
	p.mdOpts.OnLink = func(dest string) {
		if p.cb.OnOpenWebViewer != nil && strings.TrimSpace(dest) != "" {
			p.cb.OnOpenWebViewer("链接预览", dest)
		}
	}
}

func (p *Page) pushToast(msg string, kind state.ToastKind) {
	if p != nil && p.store != nil && strings.TrimSpace(msg) != "" {
		p.store.PushToast(msg, kind, 3*time.Second)
	}
}

func (p *Page) openSessionKey(sessionKey string) {
	if p.cb.OnOpenSession == nil {
		return
	}
	agentID, sessionID := parseSessionKey(sessionKey)
	if sessionID != "" {
		p.cb.OnOpenSession(agentID, sessionID)
	}
}

func (p *Page) openWebViewer(title, targetURL string) {
	if p.cb.OnOpenWebViewer != nil && strings.TrimSpace(targetURL) != "" {
		p.cb.OnOpenWebViewer(title, targetURL)
	}
}

// --- Shared Braun ET66 UI Primitives ---

func opsCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), defaultTimeout)
}

func invalidateSafe(svc ui.Services) {
	svc.Invalidate()
}

func opsIcon(c *ui.Context, name string, size float32, col ui.Color) {
	if svg := theme.Icon(name); svg != nil {
		ui.Icon(c, svg).FontSize(size).TextColor(col).Shrink(0)
	}
}

func opsSkeuoIcon(c *ui.Context, skeuoName, fallbackSVG string, size float32, fallbackCol ui.Color) {
	if skeuoName != "" {
		if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
			ui.Image(c, bmp).Size(size, size).Radius(size * 0.22).Shrink(0)
			return
		}
	}
	opsIcon(c, fallbackSVG, size*0.76, fallbackCol)
}

func opsPageHeroHeader(
	c *ui.Context,
	pal theme.Palette,
	key, skeuoIcon, fallbackIcon, title, subtitle string,
	badges func(),
	actions func(),
) {
	row := ui.Row(c).
		WidthPercent(100).
		MinWidth(0).
		Padding(0, 0, 12, 0).
		Gap(12).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Wrap()
	if key != "" {
		row.Key(key)
	}
	row.Children(func() {
		ui.Box(c).
			Size(38, 38).
			Radius(10).
			Background(pal.CardBg).
			Border(1, pal.Border).
			Center().
			Shrink(0).
			Children(func() {
				opsSkeuoIcon(c, skeuoIcon, fallbackIcon, 28, pal.Orange)
			})
		ui.Column(c).Grow(1).MinWidth(200).Gap(3).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, title).FontSize(18).Bold().TextColor(pal.Ink).SingleLine()
				if badges != nil {
					badges()
				}
			})
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(12).TextColor(pal.Muted).Wrap()
			}
		})
		if actions != nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Shrink(0).Children(actions)
		}
	})
}

type opsSelectOption struct {
	Value string
	Label string
	Badge string
}

// opsSelect renders a tactile Braun ET66 dropdown using native ui.SelectBase.
func opsSelect(
	c *ui.Context,
	pal theme.Palette,
	key string,
	value *string,
	placeholder string,
	opts []opsSelectOption,
	minWidth float32,
	onChange func(string),
) {
	if value == nil {
		return
	}
	prev := *value
	curLabel := placeholder
	for _, opt := range opts {
		if opt.Value == *value {
			curLabel = opt.Label
			break
		}
	}
	if curLabel == "" {
		curLabel = "请选择…"
	}

	ctx := c
	if key != "" {
		ctx = c.Key(key)
	}
	sel := ui.SelectBase(ctx, value)
	trig := sel.Trigger.
		Height(30).
		Padding(0, 10).
		Gap(6).
		Radius(7).
		Background(pal.CardBg).
		Border(1, pal.Border).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Cursor(ui.CursorPointer).
		Label(nonEmpty(placeholder, curLabel))
	if minWidth > 0 {
		trig.MinWidth(minWidth)
	} else {
		trig.WidthPercent(100).MinWidth(0)
	}
	if trig.Hovered() {
		trig.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	trig.Children(func() {
		txtCol := pal.Ink
		if *value == "" && placeholder != "" {
			txtCol = pal.Subtle
		}
		ui.Text(c, curLabel).FontSize(12).TextColor(txtCol).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		opsIcon(c, "chevron-down", 12, pal.Muted)
	})

	sel.Popup(func(panel ui.Element) {
		shadow := ui.RGBA(18, 19, 24, 0.16)
		if pal.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.52)
		}
		popW := minWidth
		if popW < 168 {
			popW = 168
		}
		panel.MarginTop(4).
			MinWidth(popW).
			Padding(4).
			Radius(10).
			Background(pal.CardBg).
			Border(1, pal.BorderStrong).
			Shadow(0, 10, 24, -4, shadow)
		for _, opt := range opts {
			opt := opt
			isSel := *value == opt.Value
			item := sel.Item(opt.Value).
				Padding(6, 10).
				Radius(6).
				Gap(8).
				AlignItems(ui.Center).
				Label(opt.Label).
				Cursor(ui.CursorPointer)
			if item.Highlighted() {
				item.Background(pal.CardHover)
			} else if isSel {
				item.Background(pal.SelectedBg)
			}
			item.Children(func() {
				ui.Text(c, opt.Label).
					FontSize(12).
					FontWeight(condWeight(isSel, 650, 500)).
					TextColor(condColor(isSel, pal.Orange, pal.Ink)).
					SingleLine().
					Grow(1).
					MinWidth(0)
				if opt.Badge != "" {
					opsPill(c, pal, opt.Badge, pal.WellBg, pal.Muted)
				}
				if isSel {
					opsIcon(c, "check", 12, pal.Orange)
				}
			})
		}
	})

	if *value != prev && onChange != nil {
		onChange(*value)
	}
}

func opsSegmentedWell(c *ui.Context, pal theme.Palette, key string, fn func()) {
	row := ui.Row(c).
		Padding(3).
		Gap(2).
		Radius(9).
		Background(pal.WellBg).
		Border(1, pal.Border).
		AlignItems(ui.Center).
		Shrink(0)
	if key != "" {
		row.Key(key)
	}
	row.Children(fn)
}

func opsSegItem(c *ui.Context, pal theme.Palette, key, label string, active bool) ui.Element {
	el := ui.Row(c).
		Height(24).
		Padding(0, 10).
		Gap(4).
		AlignItems(ui.Center).
		Radius(6).
		Label(label).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if key != "" {
		el.Key(key)
	}
	fg := pal.Muted
	if active {
		el.Background(pal.CardBg).Border(1, pal.BorderStrong)
		fg = pal.Ink
	} else if el.Hovered() {
		el.Background(pal.CardHover)
		fg = pal.Ink
	}
	el.Children(func() {
		ui.Text(c, label).FontSize(11.5).FontWeight(condWeight(active, 650, 500)).TextColor(fg).SingleLine()
	})
	return el
}

// opsDarkTerminal renders an authentic dark #101418 monospace terminal/log well
// matching Bastion SSH, Colab Live Logs, and GitLab CI Job Trace panels.
func opsDarkTerminal(c *ui.Context, pal theme.Palette, key, text string, maxH float32) {
	termBg := ui.Hex("#101418")
	termFg := ui.Hex("#E2E8F0")
	termMuted := ui.Hex("#64748B")
	termBorder := ui.Hex("#1E293B")
	if pal.Dark {
		termBg = ui.Hex("#0B0E12")
		termBorder = pal.BorderStrong
	}
	if strings.TrimSpace(text) == "" {
		text = "(暂无输出)"
		termFg = termMuted
	}
	box := ui.Column(c).
		WidthPercent(100).
		Radius(8).
		Background(termBg).
		Border(1, termBorder).
		Padding(10, 12).
		Clip()
	if key != "" {
		box.Key(key)
	}
	box.Children(func() {
		sc := ui.Scroll(c).WidthPercent(100)
		if maxH > 0 {
			sc.MaxHeight(maxH)
		}
		sc.Children(func() {
			ui.Text(c, text).
				Font("monospace").
				FontSize(11.5).
				LineHeight(1.48).
				TextColor(termFg).
				Wrap()
		})
	})
}

// opsSparkline renders a crisp GPU-accelerated price/metric trend sparkline via ui.Painter.
func opsSparkline(c *ui.Context, pal theme.Palette, key string, values []float64, lineCol ui.Color, height float32) {
	if lineCol == (ui.Color{}) {
		lineCol = pal.Orange
	}
	if height <= 0 {
		height = 48
	}
	vals := append([]float64(nil), values...)
	ui.Box(c.Key(key)).
		WidthPercent(100).
		Height(height).
		Radius(6).
		Background(pal.WellBg).
		Border(1, pal.Border).
		Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.W <= 16 || r.H <= 12 || len(vals) == 0 {
				return
			}
			padX, padY := float32(8), float32(7)
			plotW := r.W - padX*2
			plotH := r.H - padY*2
			if plotW <= 4 || plotH <= 4 {
				return
			}
			// Subtle center reference rule
			midY := r.Y + padY + plotH/2
			painter.Line(r.X+padX, midY, r.X+r.W-padX, midY, 1, pal.Border)

			if len(vals) == 1 {
				cx := r.X + padX + plotW/2
				painter.Line(r.X+padX, midY, r.X+r.W-padX, midY, 1.5, lineCol.Alpha(0.55))
				painter.Fill(ui.Rect{X: cx - 3.5, Y: midY - 3.5, W: 7, H: 7}, lineCol, 3.5)
				return
			}

			minV, maxV := vals[0], vals[0]
			for _, v := range vals[1:] {
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
			span := maxV - minV
			if math.Abs(span) < 1e-9 {
				span = 1
			}

			pts := make([][2]float32, len(vals))
			step := plotW / float32(len(vals)-1)
			for i, v := range vals {
				norm := (v - minV) / span
				px := r.X + padX + float32(i)*step
				py := r.Y + padY + plotH*(1-float32(norm))
				pts[i] = [2]float32{px, py}
			}
			painter.StrokePolyline(pts, 2, lineCol)
			for i, pt := range pts {
				rad := float32(2.2)
				if i == len(pts)-1 {
					rad = 3.5
				}
				painter.Fill(ui.Rect{X: pt[0] - rad, Y: pt[1] - rad, W: rad * 2, H: rad * 2}, lineCol, rad)
			}
		})
}

func opsCard(c *ui.Context, pal theme.Palette, key string, fn func()) {
	opsCardCompact(c, pal, key, false, fn)
}

func opsCardCompact(c *ui.Context, pal theme.Palette, key string, compact bool, fn func()) {
	padV, padH, gap := float32(14), float32(16), float32(10)
	if compact {
		padV, padH, gap = 10, 11, 8
	}
	col := ui.Column(c).
		WidthPercent(100).
		MinWidth(0).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Padding(padV, padH).
		Gap(gap)
	if key != "" {
		col.Key(key)
	}
	col.Children(fn)
}

func opsSectionHeader(c *ui.Context, pal theme.Palette, iconName, title, subtitle string, right func()) {
	opsSectionHeaderCompact(c, pal, iconName, title, subtitle, false, right)
}

func opsSectionHeaderCompact(c *ui.Context, pal theme.Palette, iconName, title, subtitle string, compact bool, right func()) {
	if compact {
		ui.Column(c).
			WidthPercent(100).
			MinWidth(0).
			Gap(6).
			Children(func() {
				ui.Row(c).
					WidthPercent(100).
					MinWidth(0).
					Gap(6).
					AlignItems(ui.Center).
					Children(func() {
						if iconName != "" {
							opsIcon(c, iconName, 13.5, pal.Orange)
						}
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, title).FontSize(13).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
							if subtitle != "" {
								ui.Text(c, subtitle).FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							}
						})
					})
				if right != nil {
					ui.Row(c).WidthPercent(100).Wrap().Gap(5).AlignItems(ui.Center).Children(right)
				}
			})
		return
	}
	ui.Row(c).
		WidthPercent(100).
		MinWidth(0).
		Gap(8).
		AlignItems(ui.Center).
		Children(func() {
			if iconName != "" {
				opsIcon(c, iconName, 14, pal.Orange)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, title).FontSize(13.5).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
				if subtitle != "" {
					ui.Text(c, subtitle).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				}
			})
			if right != nil {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(right)
			}
		})
}

func opsStatTile(c *ui.Context, pal theme.Palette, key, label, value, sub string, accent ui.Color) {
	opsStatTileCompact(c, pal, key, label, value, sub, accent, false)
}

func opsStatTileCompact(c *ui.Context, pal theme.Palette, key, label, value, sub string, accent ui.Color, compact bool) {
	if accent == (ui.Color{}) {
		accent = pal.Ink
	}
	minW := float32(140)
	padV, padH := float32(12), float32(14)
	valSize := float32(19)
	if compact {
		minW = 120
		padV, padH = 9, 10
		valSize = 15.5
	}
	box := ui.Column(c).
		Grow(1).
		MinWidth(minW).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Padding(padV, padH).
		Gap(3)
	if key != "" {
		box.Key(key)
	}
	box.Children(func() {
		ui.Text(c, label).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
		ui.Text(c, value).Font("monospace").FontSize(valSize).Bold().TextColor(accent).SingleLine().Ellipsis("…")
		if sub != "" {
			ui.Text(c, sub).FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
		}
	})
}

func opsPill(c *ui.Context, pal theme.Palette, text string, bg, fg ui.Color) {
	ui.Box(c).
		Padding(2, 7).
		Radius(99).
		Background(bg).
		Shrink(0).
		Children(func() {
			ui.Text(c, text).FontSize(10.5).FontWeight(650).TextColor(fg).SingleLine()
		})
}

func opsStatusBadge(c *ui.Context, pal theme.Palette, status string) {
	s := strings.ToLower(strings.TrimSpace(status))
	bg, fg := pal.WellBg, pal.Muted
	switch s {
	case "ok", "success", "passed", "completed", "connected", "online", "approved", "mastered", "enabled", "active", "healthy", "ready":
		bg, fg = pal.EmeraldSoft, pal.Emerald
	case "running", "acquiring", "syncing", "learning", "in_progress", "created", "manual":
		bg, fg = pal.BlueSoft, pal.Blue
	case "pending", "queued", "warning", "warn", "review_due", "medium", "write", "tight", "snoozed":
		bg, fg = pal.AmberSoft, pal.Amber
	case "failed", "error", "critical", "high", "dangerous", "rejected", "offline", "disconnected", "exhausted", "expired":
		bg, fg = pal.RedSoft, pal.Red
	case "canceled", "cancelled", "closed", "dismissed", "disabled":
		bg, fg = pal.WellBg, pal.Subtle
	}
	label := status
	if label == "" {
		label = "unknown"
	}
	opsPill(c, pal, label, bg, fg)
}

func opsButton(c *ui.Context, pal theme.Palette, key, iconName, label string, primary, disabled bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Ink
	border := pal.Border
	if primary {
		bg = pal.SubmitBg
		fg = pal.SubmitInk
		border = pal.SubmitBg
	}
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
		border = pal.Border
	}
	el := ui.Row(c).
		Height(29).
		Padding(0, 10).
		Gap(5).
		AlignItems(ui.Center).
		Radius(7).
		Background(bg).
		Border(1, border).
		Label(label).
		Disabled(disabled).
		Shrink(0)
	if key != "" {
		el.Key(key)
	}
	if !disabled {
		el.Cursor(ui.CursorPointer)
		if el.Hovered() {
			if primary {
				el.Background(pal.Orange).Border(1, pal.Orange)
			} else {
				el.Background(pal.CardHover).Border(1, pal.BorderStrong)
			}
		}
	}
	el.Children(func() {
		if iconName != "" {
			opsIcon(c, iconName, 12.5, fg)
		}
		ui.Text(c, label).FontSize(12).FontWeight(condWeight(primary, 650, 550)).TextColor(fg).SingleLine()
	})
	return el
}

func opsDangerButton(c *ui.Context, pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.RedSoft
	fg := pal.Red
	border := pal.Red
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
		border = pal.Border
	}
	el := ui.Row(c).
		Height(29).
		Padding(0, 10).
		Gap(5).
		AlignItems(ui.Center).
		Radius(7).
		Background(bg).
		Border(1, border).
		Label(label).
		Disabled(disabled).
		Shrink(0)
	if key != "" {
		el.Key(key)
	}
	if !disabled {
		el.Cursor(ui.CursorPointer)
		if el.Hovered() {
			el.Background(pal.Red)
			fg = pal.SubmitInk
		}
	}
	el.Children(func() {
		if iconName != "" {
			opsIcon(c, iconName, 12.5, fg)
		}
		ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(fg).SingleLine()
	})
	return el
}

func opsChipButton(c *ui.Context, pal theme.Palette, key, label string, active bool) ui.Element {
	bg := pal.WellBg
	fg := pal.Muted
	border := pal.Border
	if active {
		bg = pal.OrangeSoft
		fg = pal.Orange
		border = pal.Orange
	}
	el := ui.Row(c).
		Height(26).
		Padding(0, 10).
		Gap(4).
		AlignItems(ui.Center).
		Radius(99).
		Background(bg).
		Border(1, border).
		Label(label).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if key != "" {
		el.Key(key)
	}
	if !active && el.Hovered() {
		el.Background(pal.CardHover)
		fg = pal.Ink
	}
	el.Children(func() {
		ui.Text(c, label).FontSize(11.5).FontWeight(condWeight(active, 650, 500)).TextColor(fg).SingleLine()
	})
	return el
}

func opsProgressBar(c *ui.Context, pal theme.Palette, pct float64, barColor ui.Color) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if barColor == (ui.Color{}) {
		switch {
		case pct >= 50:
			barColor = pal.Emerald
		case pct >= 20:
			barColor = pal.Amber
		default:
			barColor = pal.Red
		}
	}
	ui.Row(c).
		WidthPercent(100).
		Height(7).
		Radius(99).
		Background(pal.WellBg).
		Clip().
		Children(func() {
			if pct > 0 {
				ui.Box(c).
					WidthPercent(float32(pct)).
					Height(7).
					Radius(99).
					Background(barColor)
			}
		})
}

func opsMonoBlock(c *ui.Context, pal theme.Palette, key, text string, maxH float32, lcd bool) {
	bg := pal.CodeBg
	fg := pal.Ink
	border := pal.CodeBorder
	if lcd {
		bg = pal.LCDBg
		fg = pal.LCDInk
		border = pal.BorderStrong
	}
	if strings.TrimSpace(text) == "" {
		text = "(暂无输出)"
		if lcd {
			fg = pal.LCDMuted
		} else {
			fg = pal.Subtle
		}
	}
	box := ui.Column(c).
		WidthPercent(100).
		Radius(8).
		Background(bg).
		Border(1, border).
		Padding(10, 12).
		Clip()
	if key != "" {
		box.Key(key)
	}
	box.Children(func() {
		sc := ui.Scroll(c).WidthPercent(100)
		if maxH > 0 {
			sc.MaxHeight(maxH)
		}
		sc.Children(func() {
			ui.Text(c, text).
				Font("monospace").
				FontSize(11.5).
				LineHeight(1.48).
				TextColor(fg).
				Wrap()
		})
	})
}

func opsErrorBanner(c *ui.Context, pal theme.Palette, msg string, onRetry func()) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	ui.Row(c).
		WidthPercent(100).
		Padding(9, 12).
		Gap(8).
		AlignItems(ui.Center).
		Radius(8).
		Background(pal.RedSoft).
		Border(1, pal.Red).
		Children(func() {
			opsIcon(c, "alert-triangle", 14, pal.Red)
			ui.Text(c, msg).FontSize(12).TextColor(pal.Red).Wrap().Grow(1).MinWidth(0)
			if onRetry != nil {
				btn := opsButton(c, pal, "ops-error-retry", "refresh", "重试", false, false)
				if btn.Clicked() {
					onRetry()
				}
			}
		})
}

// drainOpsStatusToasts promotes transient per-tab status messages to zero-layout-shift
// floating window toasts instead of rendering layout-shifting inline banners inside pages.
func (p *Page) drainOpsStatusToasts() {
	if p == nil || p.store == nil {
		return
	}
	var msgs []string
	p.mu.Lock()
	take := func(ptr *string) {
		if s := strings.TrimSpace(*ptr); s != "" {
			msgs = append(msgs, s)
			*ptr = ""
		}
	}
	take(&p.accounts.status)
	take(&p.backups.status)
	take(&p.bastion.statusMsg)
	take(&p.colab.status)
	take(&p.dbx.statusMsg)
	take(&p.digest.status)
	take(&p.gitlab.status)
	take(&p.learning.status)
	take(&p.monitor.statusMsg)
	take(&p.sentinel.status)
	p.mu.Unlock()
	for _, m := range msgs {
		p.store.PushWindowToast(state.ToastWindowMain, m, state.ToastSuccess, 3*time.Second)
	}
}

func opsStatusBanner(_ *ui.Context, _ theme.Palette, _ string) {
	// Intentionally no-op: transient operation feedback is shown via floating toasts
	// (drainOpsStatusToasts) so page content never jumps vertically.
}

func opsEmptyState(c *ui.Context, pal theme.Palette, iconName, title, detail string) {
	ui.Column(c).
		WidthPercent(100).
		Padding(20, 16).
		Gap(6).
		AlignItems(ui.Center).
		Radius(8).
		Background(pal.WellBg).
		Children(func() {
			opsIcon(c, iconName, 18, pal.Subtle)
			ui.Text(c, title).FontSize(12.5).Bold().TextColor(pal.Muted).SingleLine()
			if detail != "" {
				ui.Text(c, detail).FontSize(11.5).TextColor(pal.Subtle).Wrap()
			}
		})
}

func opsTextInput(c *ui.Context, pal theme.Palette, key string, value *string, placeholder string) ui.Element {
	ctx := c
	if key != "" {
		ctx = c.Key(key)
	}
	return ui.TextInput(ctx, value).
		Placeholder(placeholder).
		Height(30).
		FontSize(12).
		TextColor(pal.Ink).
		PlaceholderColor(pal.Subtle)
}

func condWeight(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}

// --- Data & Formatting Utilities ---

func parseSessionKey(sessionKey string) (agentID, sessionID string) {
	s := strings.TrimSpace(sessionKey)
	if s == "" {
		return "", ""
	}
	if idx := strings.Index(s, "::"); idx >= 0 {
		return strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx+2:])
	}
	if idx := strings.Index(s, ":"); idx >= 0 {
		return strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx+1:])
	}
	return "", s
}

func formatBytes(n int64) string {
	if n < 0 {
		return "0 B"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KB", "MB", "GB", "TB"}
	if exp >= len(suffixes) {
		exp = len(suffixes) - 1
	}
	return fmt.Sprintf("%.1f %s", float64(n)/float64(div), suffixes[exp])
}

func formatTokens(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	var out string
	switch {
	case n >= 1_000_000_000:
		out = fmt.Sprintf("%.2fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		out = fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		out = fmt.Sprintf("%.1fK", float64(n)/1_000)
	default:
		out = strconv.FormatInt(n, 10)
	}
	if neg {
		return "-" + out
	}
	return out
}

func formatCommaInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func formatCompactTime(ts string) string {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return "-"
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, ts); err == nil {
			return t.Local().Format("01-02 15:04")
		}
	}
	if len(ts) > 16 {
		return ts[:16]
	}
	return ts
}

func prettyJSON(v any) string {
	if v == nil {
		return ""
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(raw)
}

func mapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch t := v.(type) {
			case string:
				if strings.TrimSpace(t) != "" {
					return t
				}
			case float64:
				if t == float64(int64(t)) {
					return strconv.FormatInt(int64(t), 10)
				}
				return strconv.FormatFloat(t, 'f', 2, 64)
			case int:
				return strconv.Itoa(t)
			case int64:
				return strconv.FormatInt(t, 10)
			case bool:
				if t {
					return "true"
				}
				return "false"
			}
		}
	}
	return ""
}

func mapFloat(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			return t, true
		case float32:
			return float64(t), true
		case int:
			return float64(t), true
		case int64:
			return float64(t), true
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

func mapInt64(m map[string]any, keys ...string) (int64, bool) {
	if f, ok := mapFloat(m, keys...); ok {
		return int64(f), true
	}
	return 0, false
}

func mapSlice(m map[string]any, keys ...string) []map[string]any {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok || raw == nil {
			continue
		}
		if list, ok := raw.([]any); ok {
			out := make([]map[string]any, 0, len(list))
			for _, elem := range list {
				if item, ok := elem.(map[string]any); ok {
					out = append(out, item)
				}
			}
			return out
		}
	}
	return nil
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
