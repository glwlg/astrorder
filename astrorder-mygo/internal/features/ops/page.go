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

	"github.com/egoist/mygo/style"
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
	longOpsTimeout         = 150 * time.Second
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
	rev           *state.LocalRev
	activeTab     string
	badgesLoaded  bool
	badgesLoading bool
	badgeSOS      int
	badgeBastion  int
	badgeSentinel int
	badgeLearning int
	badgeColab    int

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
		rev:       state.NewLocalRev(),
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
	p.accounts.agyQuotaErrs = make(map[string]string)
	p.accounts.platQuotas = make(map[string]*api.AgyQuota)
	p.accounts.platQuotaErrs = make(map[string]string)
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
	p.backups.newIntervalBuf = "60"
	p.backups.newDailyTimeBuf = "03:00"
	p.backups.newRetentionBuf = "20"
	p.bastion.subTab = "terminal"
	p.bastion.cfgPolicy = "manual"
	p.bastion.cfgTimeoutBuf = "60"
	p.colab.jobTab = "active"
	p.colab.newMode = "script"
	p.colab.newTemplate = "custom"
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

func (p *Page) localRev() *state.LocalRev {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.rev == nil {
		p.rev = state.NewLocalRev()
	}
	r := p.rev
	p.mu.Unlock()
	return r
}

func (p *Page) bump() {
	if p == nil {
		return
	}
	p.drainOpsStatusToasts()
	p.localRev().Bump()
}

func (p *Page) notify() {
	if p == nil {
		return
	}
	p.drainOpsStatusToasts()
	p.localRev().Notify()
}

func (p *Page) isCompact() bool {
	c := ui.Current()
	if p != nil && p.compactMode {
		return true
	}
	if c != nil {
		if w := c.Size().Peek().Width; w > 0 && w < 680 {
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
	p.mu.RUnlock()

	if needFetch {
		p.ensureBadgesLoaded()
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
	changed := p.activeTab != norm
	p.activeTab = norm
	p.mu.Unlock()
	if changed {
		p.notify()
	}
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

func (p *Page) trackSignals() {
	p.localRev().Track()
	if p.store != nil {
		_ = p.store.DarkSig().Get()
		_ = p.store.SessionsSig().Get()
		_ = p.store.ActiveSessionSig().Get()
		_ = p.store.TasksSig().Get()
		_ = p.store.PluginsSig().Get()
		_ = p.store.RouteSig().Get()
	}
}

// View renders the complete Braun ET66 Ops Suite layout (with inner nav rail) into c.
func (p *Page) View() {
	c := ui.Current()
	if p == nil || c == nil {
		return
	}
	if p.store != nil {
		p.store.BindUIContext(c)
	}
	p.localRev().BindUIContext(c)

	ui.Dynamic(func() {
		p.trackSignals()
		dark := p.isDark()
		pal := theme.For(dark)
		p.syncMarkdownTheme(pal)
		p.drainOpsStatusToasts()

		activeTab := p.ActiveTab()
		item := findNavItem(activeTab)

		// Trigger lightweight badge prefetch & lazy active-tab load once.
		p.ensureBadgesLoaded()
		p.ensureTabLoaded(activeTab)

		prevUnified := p.inUnifiedView
		p.inUnifiedView = true
		defer func() { p.inUnifiedView = prevUnified }()

		ui.Row().
			Key("ops-page-root").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.CanvasBg)).
			Children(func() {
				// Compact Left Sub-Nav Rail (196px)
				p.renderNavRail(pal, activeTab)

				// Spacious Right Scrollable Workspace Canvas
				ui.Column().
					Key("ops-workspace").
					Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Background(pal.CanvasBg)).
					Children(func() {
						p.renderWorkspaceHeader(pal, item)
						p.renderWorkspaceScrollBody(pal, activeTab)
					})
			})
	})
}

// ViewDirect is an alias of ViewSingleTab rendering the specified Ops workspace
// full-width without the legacy inner sub-rail.
func (p *Page) ViewDirect(tab string) {
	p.ViewSingleTab(tab)
}

// ViewSingleTab renders ONLY the specified Ops workspace cleanly full-width
// without the redundant 196px inner left sub-rail.
func (p *Page) ViewSingleTab(tab string) {
	c := ui.Current()
	if p == nil || c == nil {
		return
	}
	norm := normalizeOpsTab(tab)
	p.mu.Lock()
	p.activeTab = norm
	p.mu.Unlock()

	if p.store != nil {
		p.store.BindUIContext(c)
	}
	p.localRev().BindUIContext(c)

	ui.Dynamic(func() {
		p.trackSignals()
		dark := p.isDark()
		pal := theme.For(dark)
		p.syncMarkdownTheme(pal)
		p.drainOpsStatusToasts()

		activeTab := p.ActiveTab()
		item := findNavItem(activeTab)

		p.ensureBadgesLoaded()
		p.ensureTabLoaded(activeTab)

		prevUnified := p.inUnifiedView
		p.inUnifiedView = false
		defer func() { p.inUnifiedView = prevUnified }()

		ui.Column().
			Key("ops-single-workspace").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(pal.CanvasBg)).
			Children(func() {
				// Only DBX uses the generic header; all other workspaces render their
				// authentic 1:1 WebView top chrome directly inside the workspace body.
				if activeTab == state.OpsTabDBX {
					p.renderWorkspaceHeader(pal, item)
				}
				p.renderWorkspaceScrollBody(pal, activeTab)
			})
	})
}

// ViewSidecarPanel renders one of the 5 developer plugins ("bastion", "colab",
// "gitlab", "sentinel"/"web-sentinel", "dbx") cleanly inside a compact Right
// Sidecar column (360px–640px wide) with zero horizontal clipping.
func (p *Page) ViewSidecarPanel(panelID string) {
	c := ui.Current()
	if p == nil || c == nil {
		return
	}
	if p.store != nil {
		p.store.BindUIContext(c)
	}
	p.localRev().BindUIContext(c)

	ui.Dynamic(func() {
		p.trackSignals()
		dark := p.isDark()
		pal := theme.For(dark)
		p.syncMarkdownTheme(pal)
		p.drainOpsStatusToasts()

		tab := normalizeSidecarPanel(panelID)
		if tab == "" {
			ui.Column().
				Key("ops-sidecar-unknown").
				Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Padding(14), style.Background(pal.CanvasBg)).
				Children(func() {
					opsEmptyState(pal, "sliders", "未知的侧边栏插件面板", "支持的面板: bastion · colab · gitlab · sentinel · dbx")
				})
			return
		}

		item := findNavItem(tab)
		p.ensureBadgesLoaded()
		p.ensureTabLoaded(tab)

		prevCompact := p.compactMode
		p.compactMode = true
		defer func() { p.compactMode = prevCompact }()

		// GitLab CI renders its own authentic 1:1 repo header and independent 2-pane
		// master-detail split (bounded height, independent left/right scroll + collapsible
		// bottom log dock) matching plugins/official/gitlab-ci-viewer/src/GitLabCIViewer.tsx.
		if tab == state.OpsTabGitLab {
			root := ui.Column().
				Key("ops-sidecar-"+tab).
				Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(pal.CanvasBg), style.Overflow(style.Clip))
			rootSize := root.Size()
			ui.Watch(rootSize.Get, func(sz, _ ui.Size) {
				if sz.Width > 0 {
					p.recordGitLabPanelWidth(sz.Width)
				}
			})
			root.Children(func() {
				p.renderGitLab(pal)
			})
			return
		}

		ui.Column().
			Key("ops-sidecar-"+tab).
			Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(pal.CanvasBg), style.Overflow(style.Clip)).
			Children(func() {
				p.renderSidecarHeader(pal, item)

				ui.ScrollView().Key("ops-sidecar-scroll-"+tab).
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						ui.Column().
							Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Padding(10, 10, 20, 10), style.Gap(10)).
							Children(func() {
								p.renderTabContent(pal, tab)
							})
					})
			})
	})
}

func (p *Page) renderWorkspaceScrollBody(pal theme.Palette, activeTab string) {
	if activeTab == state.OpsTabGitLab {
		root := ui.Column().
			Key("ops-gitlab-workspace-"+activeTab).
			Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(pal.CanvasBg), style.Overflow(style.Clip))
		rootSize := root.Size()
		ui.Watch(rootSize.Get, func(sz, _ ui.Size) {
			if sz.Width > 0 {
				p.recordGitLabPanelWidth(sz.Width)
			}
		})
		root.Children(func() {
			p.renderGitLab(pal)
		})
		return
	}
	ui.ScrollView().Key("ops-scroll-"+activeTab).
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			ui.Row().
				Style(style.Width(style.Fill), style.Justify(style.Center)).
				Children(func() {
					ui.Column().
						Style(style.Width(style.Percent(100)), style.MaxWidth(maxContentW), style.MinWidth(0), style.Padding(16, 20, 28, 20), style.Gap(14)).
						Children(func() {
							p.renderTabContent(pal, activeTab)
						})
				})
		})
}

func (p *Page) renderTabContent(pal theme.Palette, activeTab string) {
	switch activeTab {
	case state.OpsTabMonitor:
		p.renderMonitor(pal)
	case state.OpsTabAccounts:
		p.renderAccounts(pal)
	case state.OpsTabAnalytics:
		p.renderAnalytics(pal)
	case state.OpsTabDigest:
		p.renderDigest(pal)
	case state.OpsTabLearning:
		p.renderLearning(pal)
	case state.OpsTabBackups:
		p.renderBackups(pal)
	case state.OpsTabBastion:
		p.renderBastion(pal)
	case state.OpsTabColab:
		p.renderColab(pal)
	case state.OpsTabGitLab:
		p.renderGitLab(pal)
	case state.OpsTabWebSentinel:
		p.renderSentinel(pal)
	case state.OpsTabDBX:
		p.renderDBX(pal)
	default:
		p.renderMonitor(pal)
	}
}

func (p *Page) renderSidecarHeader(pal theme.Palette, item navItem) {
	loading := p.isTabLoading(item.ID)
	p.mu.RLock()
	bastionCount := p.badgeBastion
	sentinelCount := p.badgeSentinel
	colabCount := p.badgeColab
	p.mu.RUnlock()

	ui.Row().
		Key("ops-sidecar-header-"+item.ID).
		Style(style.Width(style.Fill), style.Height(42), style.Padding(0, 12), style.Gap(8), style.Align(style.Center), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Box().
				Style(style.Width(26), style.Height(26), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					opsSkeuoIcon(item.SkeuoIcon, item.Icon, 20, pal.Orange)
				})

			ui.Text(item.Label).
				Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

			switch item.ID {
			case state.OpsTabBastion:
				if bastionCount > 0 {
					opsPill(pal, fmt.Sprintf("%d 待批", bastionCount), pal.AmberSoft, pal.Amber)
				}
			case state.OpsTabWebSentinel:
				if sentinelCount > 0 {
					opsPill(pal, fmt.Sprintf("%d 待审", sentinelCount), pal.OrangeSoft, pal.Orange)
				}
			case state.OpsTabColab:
				if colabCount > 0 {
					opsPill(pal, fmt.Sprintf("%d GPU", colabCount), pal.EmeraldSoft, pal.Emerald)
				}
			}

			if loading {
				theme.LiveSpinner(pal, 13)
			}
			refBtn := opsButton(pal, "ops-sidecar-refresh-"+item.ID, "refresh", "刷新", false, false)
			refBtn.OnClick(func() {
				p.refreshTab(item.ID)
			})
		})
}

func (p *Page) renderNavRail(pal theme.Palette, activeTab string) {
	p.mu.RLock()
	sosBadge := p.badgeSOS
	bastionBadge := p.badgeBastion
	sentinelBadge := p.badgeSentinel
	learningBadge := p.badgeLearning
	colabBadge := p.badgeColab
	p.mu.RUnlock()

	ui.Column().
		Key("ops-nav-rail").
		Style(style.Width(navRailWidth), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.BorderWidth(0, 1, 0, 0)).
		Children(func() {
			// Rail header
			ui.Row().
				Style(style.Width(style.Fill), style.Height(headerHeight), style.Padding(0, 12), style.Gap(8), style.Align(style.Center), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Box().
						Style(style.Width(26), style.Height(26), style.Radius(7), style.Background(pal.OrangeSoft), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							opsIcon("sliders", 13, pal.Orange)
						})
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text("运维与插件").Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
						ui.Text("OPS & PLUGINS").Style(style.Font("monospace"), style.FontSize(9.5), style.TextColor(pal.Subtle), style.SingleLine(true))
					})
				})

			// Scrollable grouped nav list
			ui.ScrollView().Key("ops-nav-scroll").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
				Children(func() {
					ui.Column().
						Style(style.Width(style.Fill), style.Padding(10, 8, 16, 8), style.Gap(4)).
						Children(func() {
							p.renderNavGroup(pal, "运营治理", "governance", activeTab, map[string]navBadge{
								state.OpsTabMonitor:  {count: sosBadge, bg: pal.RedSoft, fg: pal.Red},
								state.OpsTabLearning: {count: learningBadge, bg: pal.AmberSoft, fg: pal.Amber},
							})

							ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Margin(6, 6), style.Background(pal.Border))

							p.renderNavGroup(pal, "开发者插件", "plugins", activeTab, map[string]navBadge{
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
	bg    style.Color
	fg    style.Color
}

func (p *Page) renderNavGroup(
	pal theme.Palette,
	heading, groupKey, activeTab string,
	badges map[string]navBadge,
) {
	ui.Text(heading).
		Style(style.FontSize(10.5), style.FontWeight(700), style.TextColor(pal.Subtle), style.Padding(4, 8, 4, 8), style.SingleLine(true))

	for _, it := range opsNavItems {
		if it.Group != groupKey {
			continue
		}
		it := it
		selected := it.ID == activeTab
		fg := pal.Muted
		iconCol := pal.Muted
		rowAttrs := []style.Attr{
			style.Width(style.Fill),
			style.Height(34),
			style.Padding(0, 9),
			style.Gap(8),
			style.Align(style.Center),
			style.Radius(8),
			style.Cursor(style.CursorPointer),
		}
		if selected {
			fg = pal.Ink
			iconCol = pal.Orange
			rowAttrs = append(rowAttrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border))
		} else {
			rowAttrs = append(rowAttrs, style.Hover(style.Background(pal.CardHover)))
		}

		row := ui.Row().
			Key("ops-nav-" + it.ID).
			Style(rowAttrs...).Label(it.Label)

		b := badges[it.ID]
		row.Children(func() {
			opsSkeuoIcon(it.SkeuoIcon, it.Icon, 18, iconCol)
			ui.Text(it.Label).
				Style(style.FontSize(12.5), style.FontWeight(style.Weight(
					condWeight(selected, 650, 500))), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
			if b.count > 0 {
				ui.Box().
					Key("ops-badge-"+it.ID).
					Style(style.Padding(1, 6), style.Radius(99), style.Background(b.bg), style.NoShrink(true)).
					Children(func() {
						ui.Text(strconv.Itoa(b.count)).
							Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(b.fg), style.SingleLine(true))
					})
			}
		})
		row.OnClick(func() {
			p.SetTab(it.ID)
			if p.store != nil {
				if r, _ := p.store.CurrentRoute(); r == state.RouteOps {
					p.store.Navigate(state.RouteOps, it.ID)
				}
			}
			p.ensureTabLoaded(it.ID)
			p.bump()
		})
	}
}

func (p *Page) renderWorkspaceHeader(pal theme.Palette, item navItem) {
	loading := p.isTabLoading(item.ID)
	ui.Row().
		Key("ops-workspace-header").
		Style(style.Width(style.Fill), style.Height(headerHeight), style.Padding(0, 20), style.Gap(12), style.Align(style.Center), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Box().
				Style(style.Width(32), style.Height(32), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					opsSkeuoIcon(item.SkeuoIcon, item.Icon, 24, pal.Orange)
				})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(item.Title).Style(style.FontSize(14.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
					opsPill(pal, item.PluginID, pal.WellBg, pal.Muted)
				})
				ui.Text(item.Subtitle).
					Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
			})

			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if loading {
					theme.LiveSpinner(pal, 15)
				}
				refBtn := opsButton(pal, "ops-header-refresh", "refresh", "刷新", false, false)
				refBtn.OnClick(func() {
					p.refreshTab(item.ID)
				})
			})
		})
}

func (p *Page) ensureBadgesLoaded() {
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
		p.mu.Unlock()

		p.notify()
		if changed && p.store != nil {
			p.store.Update(func(*state.State) {})
		}
	}()
}

func (p *Page) ensureTabLoaded(tab string) {
	if p.client == nil {
		return
	}
	switch tab {
	case state.OpsTabMonitor:
		p.mu.RLock()
		ready := p.monitor.loaded || p.monitor.loading
		p.mu.RUnlock()
		if !ready {
			p.loadMonitor("")
		}
	case state.OpsTabAccounts:
		p.mu.RLock()
		ready := p.accounts.loaded || p.accounts.loading
		p.mu.RUnlock()
		if !ready {
			p.loadAccounts(false)
		}
	case state.OpsTabAnalytics:
		p.ensureAnalyticsLoaded()
	case state.OpsTabDigest:
		p.mu.RLock()
		ready := p.digest.loaded || p.digest.loading
		p.mu.RUnlock()
		if !ready {
			p.loadDigest()
		}
	case state.OpsTabLearning:
		p.mu.RLock()
		ready := p.learning.loaded || p.learning.loading
		p.mu.RUnlock()
		if !ready {
			p.loadLearning()
		}
	case state.OpsTabBackups:
		p.mu.RLock()
		ready := p.backups.loaded || p.backups.loading
		p.mu.RUnlock()
		if !ready {
			p.loadBackups()
		}
	case state.OpsTabBastion:
		p.mu.RLock()
		ready := p.bastion.loaded || p.bastion.loading
		p.mu.RUnlock()
		if !ready {
			p.loadBastion()
		}
	case state.OpsTabColab:
		p.mu.RLock()
		ready := p.colab.loaded || p.colab.loading
		p.mu.RUnlock()
		if !ready {
			p.loadColab(false)
		}
	case state.OpsTabGitLab:
		p.mu.RLock()
		ready := p.gitlab.loaded || p.gitlab.loading
		p.mu.RUnlock()
		if !ready {
			p.loadGitLab()
		}
	case state.OpsTabWebSentinel:
		p.mu.RLock()
		ready := p.sentinel.loaded || p.sentinel.loading
		p.mu.RUnlock()
		if !ready {
			p.loadSentinel()
		}
	case state.OpsTabDBX:
		p.mu.RLock()
		ready := p.dbx.loaded || p.dbx.loading
		p.mu.RUnlock()
		if !ready {
			p.loadDBX()
		}
	}
}

func (p *Page) refreshTab(tab string) {
	switch tab {
	case state.OpsTabMonitor:
		p.refreshMonitor()
	case state.OpsTabAccounts:
		p.loadAccounts(true)
	case state.OpsTabAnalytics:
		p.refreshAnalytics()
	case state.OpsTabDigest:
		p.loadDigest()
	case state.OpsTabLearning:
		p.loadLearning()
	case state.OpsTabBackups:
		p.loadBackups()
	case state.OpsTabBastion:
		p.loadBastion()
	case state.OpsTabColab:
		p.refreshColab()
	case state.OpsTabGitLab:
		p.loadGitLab()
	case state.OpsTabWebSentinel:
		p.loadSentinel()
	case state.OpsTabDBX:
		p.loadDBX()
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

func (p *Page) isDark() bool {
	c := ui.Current()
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
	p.mdOpts.OnLink = func(dest string) bool {
		dest = strings.TrimSpace(dest)
		if strings.HasPrefix(dest, "#") {
			return false
		}
		if p.cb.OnOpenWebViewer != nil && dest != "" {
			p.cb.OnOpenWebViewer("链接预览", dest)
		}
		return true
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

func opsLongCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), longOpsTimeout)
}

func opsIcon(name string, size float32, col style.Color) {
	if svg := theme.Icon(name); svg != nil {
		ui.Icon(svg).Style(style.FontSize(size), style.TextColor(col), style.NoShrink(true))
	}
}

func opsSkeuoIcon(skeuoName, fallbackSVG string, size float32, fallbackCol style.Color) {
	if skeuoName != "" {
		if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
			ui.Image(bmp).Style(style.Width(size), style.Height(size), style.Radius(size*0.22), style.NoShrink(true))
			return
		}
	}
	opsIcon(fallbackSVG, size*0.76, fallbackCol)
}

func opsPageHeroHeader(
	pal theme.Palette,
	key, skeuoIcon, fallbackIcon, title, subtitle string,
	badges func(),
	actions func(),
) {
	row := ui.Row().
		Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Padding(0, 0, 12, 0), style.Gap(12), style.Align(style.Center), style.BorderColor(pal.Border), style.Wrap(true), style.BorderWidth(0, 0, 1, 0))
	if key != "" {
		row.Key(key)
	}
	row.Children(func() {
		ui.Box().
			Style(style.Width(38), style.Height(38), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
			Children(func() {
				opsSkeuoIcon(skeuoIcon, fallbackIcon, 28, pal.Orange)
			})
		ui.Column().Style(style.Grow(1), style.MinWidth(200), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text(title).Style(style.FontSize(18), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
				if badges != nil {
					badges()
				}
			})
			if subtitle != "" {
				ui.Text(subtitle).Style(style.FontSize(12), style.TextColor(pal.Muted))
			}
		})
		if actions != nil {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.NoShrink(true)).Children(actions)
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
	sig := ui.NewSignal(*value).OwnedWrite()
	labelFor := func(cur string) string {
		for _, opt := range opts {
			if opt.Value == cur {
				return opt.Label
			}
		}
		if placeholder != "" {
			return placeholder
		}
		return "请选择…"
	}

	sel := ui.SelectBase(sig)
	trigAttrs := []style.Attr{
		style.Height(30),
		style.Padding(0, 10),
		style.Gap(6),
		style.Radius(7),
		style.Background(pal.CardBg),
		style.BorderWidth(1),
		style.BorderColor(pal.Border),
		style.Align(style.Center),
		style.Justify(style.SpaceBetween),
		style.Cursor(style.CursorPointer),
		style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
	}
	if minWidth > 0 {
		trigAttrs = append(trigAttrs, style.MinWidth(minWidth))
	} else {
		trigAttrs = append(trigAttrs, style.Width(style.Percent(100)), style.MinWidth(0))
	}
	trig := sel.Trigger.
		Label(nonEmpty(placeholder, labelFor(*value))).
		Style(trigAttrs...)
	if key != "" {
		trig.Key(key)
	}
	trig.OnChange(func() {
		next := sig.Peek()
		*value = next
		if onChange != nil {
			onChange(next)
		}
	})
	trig.Children(func() {
		ui.Text(func() string {
			return labelFor(sig.Get())
		}).Style(
			style.FontSize(12),
			style.TextColor(func() style.Color {
				if sig.Get() == "" && placeholder != "" {
					return pal.Subtle
				}
				return pal.Ink
			}),
			style.SingleLine(true),
			style.Ellipsis("…"),
			style.Grow(1),
			style.MinWidth(0),
		)
		opsIcon("chevron-down", 12, pal.Muted)
	})

	sel.Popup(func(panel ui.Element) {
		shadow := style.RGBA(18, 19, 24, 0.16)
		if pal.Dark {
			shadow = style.RGBA(0, 0, 0, 0.52)
		}
		popW := minWidth
		if popW < 168 {
			popW = 168
		}
		panel.Style(
			style.Margin(4, 0, 0, 0),
			style.MinWidth(popW),
			style.Padding(4),
			style.Radius(10),
			style.Background(pal.CardBg),
			style.BorderWidth(1),
			style.BorderColor(pal.BorderStrong),
			style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 24, Spread: -4, Color: shadow}),
		)
		for _, opt := range opts {
			opt := opt
			item := sel.Item(opt.Value).
				Label(opt.Label).
				Style(
					style.Padding(6, 10),
					style.Radius(6),
					style.Gap(8),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.Checked(style.Background(pal.SelectedBg)),
					style.Hover(style.Background(pal.CardHover)),
					style.Focused(style.Background(pal.CardHover)),
				)
			item.Children(func() {
				ui.Text(opt.Label).
					Style(
						style.FontSize(12),
						style.FontWeight(func() style.Weight {
							return style.Weight(condWeight(sig.Get() == opt.Value, 650, 500))
						}),
						style.TextColor(func() style.Color {
							return condColor(sig.Get() == opt.Value, pal.Orange, pal.Ink)
						}),
						style.SingleLine(true),
						style.Grow(1),
						style.MinWidth(0),
					)
				if opt.Badge != "" {
					opsPill(pal, opt.Badge, pal.WellBg, pal.Muted)
				}
				ui.Show(func() bool { return sig.Get() == opt.Value }, func() {
					opsIcon("check", 12, pal.Orange)
				})
			})
		}
	})
}

func opsSegmentedWell(pal theme.Palette, key string, fn func()) {
	row := ui.Row().
		Style(style.Padding(3), style.Gap(2), style.Radius(9), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.NoShrink(true))
	if key != "" {
		row.Key(key)
	}
	row.Children(fn)
}

func opsSegItem(pal theme.Palette, key, label string, active bool) ui.Element {
	fg := pal.Muted
	attrs := []style.Attr{
		style.Height(24),
		style.Padding(0, 10),
		style.Gap(4),
		style.Align(style.Center),
		style.Radius(6),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	if active {
		attrs = append(attrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
		fg = pal.Ink
	} else {
		attrs = append(attrs, style.Hover(style.Background(pal.CardHover)))
	}
	el := ui.Row().
		Style(attrs...).Label(label)
	if key != "" {
		el.Key(key)
	}
	el.Children(func() {
		ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(style.Weight(condWeight(active, 650, 500))), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

// opsDarkTerminal renders an authentic dark #101418 monospace terminal/log well
// matching Bastion SSH, Colab Live Logs, and GitLab CI Job Trace panels.
func opsDarkTerminal(pal theme.Palette, key, text string, maxH float32) {
	termBg := style.Hex("#101418")
	termFg := style.Hex("#E2E8F0")
	termMuted := style.Hex("#64748B")
	termBorder := style.Hex("#1E293B")
	if pal.Dark {
		termBg = style.Hex("#0B0E12")
		termBorder = pal.BorderStrong
	}
	if strings.TrimSpace(text) == "" {
		text = "(暂无输出)"
		termFg = termMuted
	}
	box := ui.Column().
		Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(termBg), style.BorderWidth(1), style.BorderColor(termBorder), style.Padding(10, 12), style.Overflow(style.Clip))
	if key != "" {
		box.Key(key)
	}
	box.Children(func() {
		scAttrs := []style.Attr{style.Width(style.Percent(100))}
		if maxH > 0 {
			scAttrs = append(scAttrs, style.MaxHeight(maxH))
		}
		sc := ui.ScrollView().Style(scAttrs...)
		sc.Children(func() {
			ui.Text(text).
				Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.48), style.TextColor(termFg))
		})
	})
}

// opsSparkline renders a crisp GPU-accelerated price/metric trend sparkline via ui.Painter.
func opsSparkline(pal theme.Palette, key string, values []float64, lineCol style.Color, height float32) {
	if !lineCol.IsSet() {
		lineCol = pal.Orange
	}
	if height <= 0 {
		height = 48
	}
	vals := append([]float64(nil), values...)
	ui.Box().Key(key).
		Style(style.Width(style.Percent(100)), style.Height(height), style.Radius(6), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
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

func opsCard(pal theme.Palette, key string, fn func()) {
	opsCardCompact(pal, key, false, fn)
}

func opsCardCompact(pal theme.Palette, key string, compact bool, fn func()) {
	padV, padH, gap := float32(14), float32(16), float32(10)
	if compact {
		padV, padH, gap = 10, 11, 8
	}
	col := ui.Column().
		Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(padV, padH), style.Gap(gap))
	if key != "" {
		col.Key(key)
	}
	col.Children(fn)
}

func opsSectionHeader(pal theme.Palette, iconName, title, subtitle string, right func()) {
	opsSectionHeaderCompact(pal, iconName, title, subtitle, false, right)
}

func opsSectionHeaderCompact(pal theme.Palette, iconName, title, subtitle string, compact bool, right func()) {
	if compact {
		ui.Column().
			Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(6)).
			Children(func() {
				ui.Row().
					Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).
					Children(func() {
						if iconName != "" {
							opsIcon(iconName, 13.5, pal.Orange)
						}
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							ui.Text(title).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
							if subtitle != "" {
								ui.Text(subtitle).Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
						})
					})
				if right != nil {
					ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(right)
				}
			})
		return
	}
	ui.Row().
		Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).
		Children(func() {
			if iconName != "" {
				opsIcon(iconName, 14, pal.Orange)
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
				ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
				if subtitle != "" {
					ui.Text(subtitle).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
			if right != nil {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(right)
			}
		})
}

func opsStatTile(pal theme.Palette, key, label, value, sub string, accent style.Color) {
	opsStatTileCompact(pal, key, label, value, sub, accent, false)
}

func opsStatTileCompact(pal theme.Palette, key, label, value, sub string, accent style.Color, compact bool) {
	if !accent.IsSet() {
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
	box := ui.Column().
		Style(style.Grow(1), style.MinWidth(minW), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(padV, padH), style.Gap(3))
	if key != "" {
		box.Key(key)
	}
	box.Children(func() {
		ui.Text(label).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
		ui.Text(value).Style(style.Font("monospace"), style.FontSize(valSize), style.FontWeight(style.Bold), style.TextColor(accent), style.SingleLine(true), style.Ellipsis("…"))
		if sub != "" {
			ui.Text(sub).Style(style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
		}
	})
}

func opsPill(pal theme.Palette, text string, bg, fg style.Color) {
	ui.Box().
		Style(style.Padding(2, 7), style.Radius(99), style.Background(bg), style.NoShrink(true)).
		Children(func() {
			ui.Text(text).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
		})
}

func opsStatusBadge(pal theme.Palette, status string) {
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
	opsPill(pal, label, bg, fg)
}

func opsButton(pal theme.Palette, key, iconName, label string, primary, disabled bool) ui.Element {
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
	attrs := []style.Attr{
		style.Height(29),
		style.Padding(0, 10),
		style.Gap(5),
		style.Align(style.Center),
		style.Radius(7),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs, style.Cursor(style.CursorPointer))
		if primary {
			attrs = append(attrs, style.Hover(style.Background(pal.Orange), style.BorderColor(pal.Orange)))
		} else {
			attrs = append(attrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
		}
	}
	el := ui.Row().
		Style(attrs...).Label(label).
		Disabled(disabled)
	if key != "" {
		el.Key(key)
	}
	el.Children(func() {
		if iconName != "" {
			opsIcon(iconName, 12.5, fg)
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(style.Weight(condWeight(primary, 650, 550))), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

func opsDangerButton(pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.RedSoft
	fg := pal.Red
	border := pal.Red
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
		border = pal.Border
	}
	attrs := []style.Attr{
		style.Height(29),
		style.Padding(0, 10),
		style.Gap(5),
		style.Align(style.Center),
		style.Radius(7),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(pal.Red.Alpha(0.18)), style.BorderColor(pal.Red)),
		)
	}
	el := ui.Row().
		Style(attrs...).Label(label).
		Disabled(disabled)
	if key != "" {
		el.Key(key)
	}
	el.Children(func() {
		if iconName != "" {
			opsIcon(iconName, 12.5, fg)
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

func opsChipButton(pal theme.Palette, key, label string, active bool) ui.Element {
	bg := pal.WellBg
	fg := pal.Muted
	border := pal.Border
	if active {
		bg = pal.OrangeSoft
		fg = pal.Orange
		border = pal.Orange
	}
	attrs := []style.Attr{
		style.Height(26),
		style.Padding(0, 10),
		style.Gap(4),
		style.Align(style.Center),
		style.Radius(99),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	if !active {
		attrs = append(attrs, style.Hover(style.Background(pal.CardHover)))
	}
	el := ui.Row().
		Style(attrs...).Label(label)
	if key != "" {
		el.Key(key)
	}
	el.Children(func() {
		ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(style.Weight(condWeight(active, 650, 500))), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

func opsProgressBar(pal theme.Palette, pct float64, barColor style.Color) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if !barColor.IsSet() {
		switch {
		case pct >= 50:
			barColor = pal.Emerald
		case pct >= 20:
			barColor = pal.Amber
		default:
			barColor = pal.Red
		}
	}
	ui.Row().
		Style(style.Width(style.Percent(100)), style.Height(7), style.Radius(99), style.Background(pal.WellBg), style.Overflow(style.Clip)).
		Children(func() {
			if pct > 0 {
				ui.Box().
					Style(style.Width(style.Percent(float32(pct))), style.Height(7), style.Radius(99), style.Background(barColor))
			}
		})
}

func opsMonoBlock(pal theme.Palette, key, text string, maxH float32, lcd bool) {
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
	box := ui.Column().
		Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Padding(10, 12), style.Overflow(style.Clip))
	if key != "" {
		box.Key(key)
	}
	box.Children(func() {
		scAttrs := []style.Attr{style.Width(style.Percent(100))}
		if maxH > 0 {
			scAttrs = append(scAttrs, style.MaxHeight(maxH))
		}
		sc := ui.ScrollView().Style(scAttrs...)
		sc.Children(func() {
			ui.Text(text).
				Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.48), style.TextColor(fg))
		})
	})
}

func opsErrorBanner(pal theme.Palette, msg string, onRetry func()) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	ui.Row().
		Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red)).
		Children(func() {
			opsIcon("alert-triangle", 14, pal.Red)
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(pal.Red), style.Grow(1), style.MinWidth(0))
			if onRetry != nil {
				btn := opsButton(pal, "ops-error-retry", "refresh", "重试", false, false)
				btn.OnClick(func() {
					onRetry()
				})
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

func opsStatusBanner(_ theme.Palette, _ string) {
	// Intentionally no-op: transient operation feedback is shown via floating toasts
	// (drainOpsStatusToasts) so page content never jumps vertically.
}

func opsEmptyState(pal theme.Palette, iconName, title, detail string) {
	ui.Column().
		Style(style.Width(style.Percent(100)), style.Padding(20, 16), style.Gap(6), style.Align(style.Center), style.Radius(8), style.Background(pal.WellBg)).
		Children(func() {
			opsIcon(iconName, 18, pal.Subtle)
			ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.SingleLine(true))
			if detail != "" {
				ui.Text(detail).Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
			}
		})
}

func opsTextInput(pal theme.Palette, key string, value *string, placeholder string) ui.Element {
	return opsTextInputOpts(pal, key, value, placeholder, nil, nil)
}

func opsTextInputOpts(
	pal theme.Palette,
	key string,
	value *string,
	placeholder string,
	onChange func(string),
	onSubmit func(string),
) ui.Element {
	initVal := ""
	if value != nil {
		initVal = *value
	}
	sig := ui.NewSignal(initVal).OwnedWrite()
	return opsTextInputSig(pal, key, sig, value, placeholder, onChange, onSubmit)
}

func opsTextInputSig(
	pal theme.Palette,
	key string,
	sig *ui.Signal[string],
	value *string,
	placeholder string,
	onChange func(string),
	onSubmit func(string),
) ui.Element {
	if sig == nil {
		initVal := ""
		if value != nil {
			initVal = *value
		}
		sig = ui.NewSignal(initVal).OwnedWrite()
	}
	in := ui.TextInput(sig).Placeholder(placeholder)
	in.OnChange(func() {
		cur := sig.Peek()
		if value != nil {
			*value = cur
		}
		if onChange != nil {
			onChange(cur)
		}
	})
	if onSubmit != nil {
		in.OnSubmit(func() {
			cur := sig.Peek()
			if value != nil {
				*value = cur
			}
			onSubmit(cur)
		})
	}
	el := in.Style(style.Height(30), style.FontSize(12), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle))
	if key != "" {
		el.Key(key)
	}
	return el
}

func opsTextArea(
	pal theme.Palette,
	key string,
	value *string,
	placeholder string,
	attrs ...style.Attr,
) ui.Element {
	initVal := ""
	if value != nil {
		initVal = *value
	}
	sig := ui.NewSignal(initVal).OwnedWrite()
	ta := ui.TextAreaBase(sig).Placeholder(placeholder)
	ta.OnChange(func() {
		if value != nil {
			*value = sig.Peek()
		}
	})
	el := ta.Style(attrs...)
	if key != "" {
		el.Key(key)
	}
	return el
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
