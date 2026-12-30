// Package collab implements the native MyGo Braun ET66 Collaboration & IM Suite
// covering Specialist Bots, Bot Groups & Collab Stage, IM Bridge (WeChat / DingTalk / Telegram),
// Share Inbox (+ imShare quick forward), and WeChat Official Account zero-exposure publishing.
package collab

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/live2d"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Canonical Collaboration & IM workbench tab IDs.
const (
	TabBots     = "bots"
	TabGroups   = "groups"
	TabStage    = "stage"
	TabIMBridge = "im_bridge"
	TabShare    = "share"
	TabWeChatMP = "wechat_mp"
)

// Callbacks connects Collaboration & IM Suite interactions to parent shell navigation.
type Callbacks struct {
	OnOpenSession func(agentID, sessionID string)
}

type tabSpec struct {
	ID    string
	Label string
	Icon  string
}

var collabTabs = []tabSpec{
	{ID: TabBots, Label: "机器人", Icon: "bot"},
	{ID: TabGroups, Label: "群聊与舞台", Icon: "orbit"},
	{ID: TabIMBridge, Label: "IM 桥接", Icon: "wifi"},
	{ID: TabShare, Label: "分享收件箱", Icon: "handoff"},
	{ID: TabWeChatMP, Label: "公众号发布", Icon: "sparkle"},
}

// Page owns the complete native MyGo Collaboration & IM workbench.
type Page struct {
	store  *state.Store
	client *api.Client
	cb     Callbacks

	mu sync.RWMutex

	// Active top-level tab (normalized to TabBots..TabWeChatMP).
	activeTab string

	// UI-thread tracking of the last single-tab workspace key rendered via ViewSingleTab.
	lastSingleTab string

	// Services handle for async invalidation.
	services    ui.Services
	hasServices bool

	// Markdown renderer options (UI-thread owned).
	mdOpts        markdown.Options
	mdDark        bool
	mdInitialized bool

	// --- Bots tab shared async state (guarded by mu) ---
	botsLoaded        bool
	botsLoading       bool
	botsError         string
	bots              []api.BotSummary
	selectedBotID     string
	botDocs           map[string]api.BotDocsResponse
	botDocsLoading    map[string]bool
	pendingDocsBotID  string
	pendingBotFormID  string
	botShares         map[string][]api.BotShareBrief
	secretsLoaded     bool
	secretsLoading    bool
	secrets           []api.SecretView
	secretProviders   []api.SecretProviderSpec
	botActionBusy     string
	lastInvokeSession string
	lastInvokeAgent   string

	// Bots tab UI-thread form buffers
	botSubTab                 string // dispatch | agents | skills | settings
	botSelectedSkillSlug      string
	botExpandedDeliverableKey string
	botSearch                 string
	botAgentsDraft            string
	botAgentsPreview          bool
	botEditName               string
	botEditSlug               string
	botEditDesc               string
	botEditWorkspace          string
	botEditAgentID            string
	botEditApprovalMode       string
	botEditOfficeMode         bool
	botInvokePrompt           string
	botInvokeTitle            string
	botShowTitleInput         bool
	botDispatchAgentID        string
	botOpenAfterDispatch      bool
	botBindSecretID           string
	botBindAlias              string
	botBindAllowEnvExec       bool
	botNewPresetLabel         string
	botNewPresetTitle         string
	botNewPresetPrompt        string
	botCreateOpen             bool
	botCreateEpoch            int
	botCreateName             string
	botCreateSlug             string
	botCreateWorkspace        string
	botCreateAgentID          string
	botCreateDesc             string
	botCreateIcon             string
	botCreateAgentsMD         string
	botDeleteConfirmOpen      bool
	botDeleteConfirmID        string
	botDeleteConfirmName      string

	// --- Groups & Collab Stage tab shared async state (guarded by mu) ---
	groupsLoaded     bool
	groupsLoading    bool
	groupsError      string
	groups           []api.BotGroup
	selectedGroupID  string
	groupMessages    map[string][]api.BotGroupMessage
	groupMsgsLoading map[string]bool
	groupMsgsError   map[string]string
	groupBlackboard  map[string][]api.BlackboardEntry
	groupsStageOpen  bool
	groupActionBusy  string

	// Groups tab UI-thread form buffers
	groupComposer          string
	groupTargetMemberID    string
	groupSidecarOpen       bool
	groupSidecarInit       bool
	groupSidecarTab        string // blackboard | members
	groupMutedLocal        map[string]bool
	groupCreateOpen        bool
	groupCreateEpoch       int
	groupCreateEditingID   string
	groupCreateName        string
	groupCreateDesc        string
	groupCreateMaxHops     string
	groupCreateDrafts      []groupMemberDraft
	groupCreateError       string
	groupCreateBusy        bool
	groupCreateClosePend   bool
	groupCreateAsyncErr    string
	groupPendingSeedKeys   map[string]string // draftKey -> agentID waiting for first options backfill
	groupAgentOptions      map[string]*groupAgentOptionState
	groupDeleteConfirmOpen bool
	groupDeleteConfirmID   string
	groupDeleteConfirmName string

	// --- Studio Floor ("工位大厅") UI-thread state ---
	studioFilter           string // active_priority | working_only | all_unarchived
	studioProjectFilter    string
	studioSearch           string
	studioLoungeEnabled    bool
	studioPaused           bool
	studioSelectedActorID  string
	studioPokedActorID     string
	studioTreatIndex       int
	studioTreatWave        int
	studioTreatTargetID    string
	studioSkinOverrides    map[string]string
	studioSkinOverridesRev uint64

	// Cached Studio Floor snapshot (avoids rebuilding 1000-session maps on every animation frame)
	studioCacheValid      bool
	studioCacheStoreVer   uint64
	studioCacheGroupID    string
	studioCacheGroupMemN  int
	studioCacheFilter     string
	studioCacheProject    string
	studioCacheSearch     string
	studioCacheLounge     bool
	studioCacheSkinRev    uint64
	studioCacheMinute     int64
	studioCacheModel      studioFloorSnapshot
	studioCacheCharMap    map[string]live2d.CharacterID
	studioCacheLiveRigIDs map[string]bool
	studioCacheAllTasks   []api.Task
	studioCacheStoreSkins map[string]string

	// --- IM Bridge tab shared async state (guarded by mu) ---
	imLoaded         bool
	imLoading        bool
	imError          string
	imOverview       api.IMBridgeOverview
	imPendingHydrate bool
	imQRSession      *api.IMQRLoginSession
	imQRPolling      bool
	imQRCancel       context.CancelFunc
	imQRBitmap       *ui.Bitmap
	imQRBitmapURL    string
	imTestResult     string
	imTestOK         bool
	imSendResult     string
	imSendOK         bool
	imActionBusy     string

	// IM Bridge tab UI-thread form buffers
	imActiveTab          string // channels | routing | activity
	imSelectedChannel    string // wechat | dingtalk | telegram
	imShowAdvanced       map[string]bool
	imDefaultPushChannel string
	imDefaultBotID       string
	imDefaultSessionKey  string
	imAutoForwardImages  bool
	imNotifyEnabled      bool
	imForwardApprovals   bool
	imForwardCompletions bool
	imForwardFailures    bool
	wxEnabled            bool
	wxMute               bool
	wxAutoFlush          bool
	wxBaseURL            string
	wxCDNBaseURL         string
	wxDefaultUser        string
	wxAllowedUsers       string
	dtEnabled            bool
	dtMute               bool
	dtClientID           string
	dtClientSecret       string
	dtRobotCode          string
	dtDefaultTarget      string
	dtAllowedSenders     string
	tgEnabled            bool
	tgMute               bool
	tgBotToken           string
	tgAPIBase            string
	tgProxyURL           string
	tgDefaultChatID      string
	tgAllowedChats       string
	bindChannel          string
	bindMode             string // bot | session
	bindTargetID         string
	bindBotID            string
	bindSessionKey       string
	pushMode             string // image | file | text | qr
	pushChannel          string // "" | wechat | dingtalk | telegram | all
	pushTarget           string
	pushText             string
	pushQRContent        string
	pushCaption          string
	pushAttachmentID     string
	pushSessionKey       string

	// --- Share Inbox tab shared async state (guarded by mu) ---
	shareLoaded         bool
	shareLoading        bool
	shareError          string
	shareFilter         string // pending | routed | dismissed | ""
	shareStatus         api.ShareTargetStatus
	shareStatusLoaded   bool
	shareItems          []api.ShareInboxItem
	sharePendingCount   int
	selectedShareID     string
	shareActionBusy     string
	sharePromotedByItem map[string][]api.Attachment
	shareTargetSessKey  string

	// --- WeChat MP tab shared async state (guarded by mu) ---
	wxMPLoaded       bool
	wxMPLoading      bool
	wxMPError        string
	wxMPStatus       api.WeChatMPStatus
	wxMPPendingAlias string
	wxMPBusy         string
	wxMPProxyResult  string
	wxMPProxySummary string
	wxMPProxyErrHint string
	wxMPProxyOK      bool

	// WeChat MP tab UI-thread form buffers
	wxMPAlias     string
	wxMPMethod    string
	wxMPTargetURL string
	wxMPBodyJSON  string
}

// HasActiveGroupTask reports whether any loaded bot group currently has an active speaker or running member task.
func (p *Page) HasActiveGroupTask() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, g := range p.groups {
		if g.ActiveSpeaker != nil && strings.TrimSpace(*g.ActiveSpeaker) != "" {
			return true
		}
		if len(g.ActiveSpeakers) > 0 {
			return true
		}
		for _, ms := range g.MemberStates {
			st := strings.ToLower(strings.TrimSpace(ms.Status))
			if st == "running" || st == "thinking" || st == "queued" || st == "waiting_approval" {
				return true
			}
		}
	}
	return false
}

// NewPage creates a new Collaboration & IM Suite Page bound to store, client, and callbacks.
func NewPage(store *state.Store, client *api.Client, cb Callbacks) *Page {
	if store == nil {
		store = state.NewStore()
	}
	return &Page{
		store:                store,
		client:               client,
		cb:                   cb,
		activeTab:            TabBots,
		botSubTab:            "dispatch",
		botOpenAfterDispatch: true,
		botDocs:              make(map[string]api.BotDocsResponse),
		botDocsLoading:       make(map[string]bool),
		botShares:            make(map[string][]api.BotShareBrief),
		botCreateIcon:        "bot",
		groupMessages:        make(map[string][]api.BotGroupMessage),
		groupMsgsLoading:     make(map[string]bool),
		groupMsgsError:       make(map[string]string),
		groupBlackboard:      make(map[string][]api.BlackboardEntry),
		groupSidecarTab:      "blackboard",
		groupMutedLocal:      make(map[string]bool),
		groupCreateMaxHops:   "10",
		groupAgentOptions:    make(map[string]*groupAgentOptionState),
		studioFilter:         "active_priority",
		studioLoungeEnabled:  true,
		studioSkinOverrides:  make(map[string]string),
		imActiveTab:          "channels",
		imSelectedChannel:    "wechat",
		imShowAdvanced:       make(map[string]bool),
		imAutoForwardImages:  true,
		imNotifyEnabled:      true,
		imForwardApprovals:   true,
		imForwardFailures:    true,
		wxBaseURL:            "https://ilinkai.weixin.qq.com",
		wxCDNBaseURL:         "https://novac2c.cdn.weixin.qq.com/c2c",
		wxAutoFlush:          true,
		tgAPIBase:            "https://api.telegram.org",
		bindChannel:          "wechat",
		bindMode:             "bot",
		pushMode:             "text",
		shareFilter:          "pending",
		sharePromotedByItem:  make(map[string][]api.Attachment),
		wxMPMethod:           "POST",
		wxMPTargetURL:        "https://api.weixin.qq.com/cgi-bin/draft/batchget",
		wxMPBodyJSON:         `{"offset":0,"count":10,"no_content":1}`,
	}
}

// NormalizeTab maps hyphenated or aliased tab names (including state.CollabTab* constants)
// to one of the 5 canonical collab tab IDs.
func normalizeTab(raw string) (tab string, openStage bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "bots", "bot":
		return TabBots, false
	case "groups", "group", "bot-groups", "bot_groups":
		return TabGroups, false
	case "stage", "collab-stage", "collab_stage", "studio":
		return TabGroups, true
	case "im_bridge", "im-bridge", "imbridge", "im":
		return TabIMBridge, false
	case "share", "share_inbox", "share-inbox", "imshare", "im_share":
		return TabShare, false
	case "wechat_mp", "wechat-mp", "wechatmp", "wechat-mp-secret":
		return TabWeChatMP, false
	default:
		return TabBots, false
	}
}

func stateSubTabFor(tab string, stageOpen bool) string {
	switch tab {
	case TabGroups:
		if stageOpen {
			return state.CollabTabStage
		}
		return state.CollabTabGroups
	case TabIMBridge:
		return state.CollabTabIMBridge
	case TabShare:
		return state.CollabTabShare
	case TabWeChatMP:
		return state.CollabTabWeChatMP
	default:
		return state.CollabTabBots
	}
}

// SetTab switches the active Collaboration & IM Suite tab, accepting both canonical
// underscored IDs ("bots", "groups", "im_bridge", "share", "wechat_mp") and
// state.CollabTab* constants ("im-bridge", "wechat-mp", "stage").
func (p *Page) SetTab(tab string) {
	if p == nil {
		return
	}
	norm, openStage := normalizeTab(tab)
	p.mu.Lock()
	p.activeTab = norm
	if openStage {
		p.groupsStageOpen = true
	}
	stageOpen := p.groupsStageOpen
	p.mu.Unlock()

	if p.store != nil {
		var onCollab bool
		p.store.Read(func(st *state.State) {
			onCollab = st.ActiveRoute == state.RouteCollab
		})
		if onCollab {
			sub := stateSubTabFor(norm, stageOpen)
			p.store.Update(func(st *state.State) {
				st.ActiveSubTab = sub
			})
		}
	}

	p.ensureTabLoaded(norm)
	p.invalidate()
}

// ActiveTab returns the canonical active tab ID.
func (p *Page) ActiveTab() string {
	if p == nil {
		return TabBots
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.activeTab == "" {
		return TabBots
	}
	return p.activeTab
}

// Refresh forces a reload of the currently active tab's remote data.
func (p *Page) Refresh() {
	if p == nil || p.client == nil {
		return
	}
	switch p.ActiveTab() {
	case TabBots:
		p.loadBots(true)
	case TabGroups:
		p.loadGroups(true)
	case TabIMBridge:
		p.loadIMBridge(true)
	case TabShare:
		p.loadShareInbox(true)
	case TabWeChatMP:
		p.loadWeChatMP(true)
	}
}

// Close cancels any active background polling tasks owned by the Page.
func (p *Page) Close() {
	if p == nil {
		return
	}
	p.stopWeChatQRPolling()
}

func (p *Page) ensureTabLoaded(tab string) {
	if p == nil || p.client == nil {
		return
	}
	switch tab {
	case TabBots:
		p.loadBots(false)
	case TabGroups:
		p.loadGroups(false)
	case TabIMBridge:
		p.loadIMBridge(false)
	case TabShare:
		p.loadShareInbox(false)
	case TabWeChatMP:
		p.loadWeChatMP(false)
	}
}

// View renders the complete Braun ET66 Collaboration & IM Suite workbench.
func (p *Page) View(c *ui.Context) {
	if p == nil || c == nil {
		return
	}
	p.setServices(c.Services())

	dark := p.isDark(c)
	pal := theme.For(dark)
	p.ensureMarkdownOptions(pal)

	tab := p.ActiveTab()
	p.ensureTabLoaded(tab)

	// Drain any pending async form hydrations safely on the UI thread.
	p.drainPendingHydrations()

	ui.Column(c).
		Key("collab-workbench-root").
		Fill().
		Background(pal.CanvasBg).
		Children(func() {
			p.renderTopWorkbenchHeader(c, pal, tab)

			ui.Box(c).
				Key("collab-tab-stage-" + tab).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					switch tab {
					case TabBots:
						p.renderBotsTab(c, pal)
					case TabGroups:
						p.renderGroupsTab(c, pal)
					case TabIMBridge:
						p.renderIMBridgeTab(c, pal)
					case TabShare:
						p.renderShareTab(c, pal)
					case TabWeChatMP:
						p.renderWeChatMPTab(c, pal)
					default:
						p.renderBotsTab(c, pal)
					}
				})
		})

	// Render active modals via ui.DialogBase (zero layout shift).
	p.renderCreateBotModal(c, pal)
	p.renderDeleteBotConfirmModal(c, pal)
	p.renderCreateGroupModal(c, pal)
	p.renderDeleteGroupConfirmModal(c, pal)
}

// ViewSingleTab renders a single Collaboration & IM workspace ("bots", "groups",
// "stage", "im_bridge"/"im-bridge", "share", "wechat_mp"/"wechat-mp") cleanly
// full-width WITHOUT the top 5-domain mega-bucket tab bar.
func (p *Page) ViewSingleTab(c *ui.Context, tab string) {
	if p == nil || c == nil {
		return
	}
	p.setServices(c.Services())

	dark := p.isDark(c)
	pal := theme.For(dark)
	p.ensureMarkdownOptions(pal)

	norm, isStage := normalizeTab(tab)
	viewKey := norm
	if isStage {
		viewKey = TabStage
	}

	prevSingle := p.lastSingleTab
	p.mu.Lock()
	p.activeTab = norm
	if isStage {
		p.groupsStageOpen = true
	} else if norm == TabGroups && prevSingle != TabGroups {
		p.groupsStageOpen = false
	}
	p.mu.Unlock()
	p.lastSingleTab = viewKey

	p.ensureTabLoaded(norm)
	p.drainPendingHydrations()

	ui.Column(c).
		Key("collab-single-root").
		Fill().
		MinWidth(0).
		MinHeight(0).
		Background(pal.CanvasBg).
		Children(func() {
			ui.Box(c).
				Key("collab-single-stage-" + viewKey).
				Grow(1).
				FillWidth().
				MinWidth(0).
				MinHeight(0).
				Children(func() {
					if isStage {
						p.renderStageTab(c, pal)
						return
					}
					switch norm {
					case TabBots:
						p.renderBotsTab(c, pal)
					case TabGroups:
						p.renderGroupsTab(c, pal)
					case TabIMBridge:
						p.renderIMBridgeTab(c, pal)
					case TabShare:
						p.renderShareTab(c, pal)
					case TabWeChatMP:
						p.renderWeChatMPTab(c, pal)
					default:
						p.renderBotsTab(c, pal)
					}
				})
		})

	// Render active modals via ui.DialogBase (zero layout shift).
	p.renderCreateBotModal(c, pal)
	p.renderDeleteBotConfirmModal(c, pal)
	p.renderCreateGroupModal(c, pal)
	p.renderDeleteGroupConfirmModal(c, pal)
}

func (p *Page) renderTopWorkbenchHeader(c *ui.Context, pal theme.Palette, activeTab string) {
	p.mu.RLock()
	botCount := len(p.bots)
	groupCount := len(p.groups)
	imConnected := 0
	for _, ch := range p.imOverview.Channels {
		if ch.State == "connected" {
			imConnected++
		}
	}
	sharePending := p.sharePendingCount
	wxConfigured := p.wxMPStatus.Configured
	loading := (activeTab == TabBots && p.botsLoading) ||
		(activeTab == TabGroups && p.groupsLoading) ||
		(activeTab == TabIMBridge && p.imLoading) ||
		(activeTab == TabShare && p.shareLoading) ||
		(activeTab == TabWeChatMP && p.wxMPLoading)
	p.mu.RUnlock()

	availW, _ := c.Size()
	compact := availW > 0 && availW < 920

	ui.Row(c).
		Key("collab-top-bar").
		FillWidth().
		Height(54).
		Padding(0, 16).
		Gap(12).
		AlignItems(ui.Center).
		Background(pal.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Left title badge
			if !compact {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
					ui.Box(c).
						Size(28, 28).
						Radius(8).
						Background(pal.OrangeSoft).
						Border(1, pal.Orange).
						Center().
						Shrink(0).
						Children(func() {
							svgIcon(c, "orbit", 15, pal.Orange)
						})
					ui.Column(c).Gap(1).Shrink(0).Children(func() {
						ui.Text(c, "协作与 IM 中心").FontSize(13.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
						ui.Text(c, "Bots · 群聊舞台 · 桥接 · 收件箱 · 公众号").FontSize(10.5).TextColor(pal.Muted).SingleLine()
					})
				})
			}

			// Center Braun ET66 segmented tab bar covering all 5 domains
			ui.Row(c).
				Key("collab-segmented-tabs").
				Padding(3, 3).
				Gap(3).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					for _, spec := range collabTabs {
						spec := spec
						isAct := activeTab == spec.ID
						badge := ""
						badgeCol := pal.Muted
						badgeBg := pal.WellBg
						switch spec.ID {
						case TabBots:
							if botCount > 0 {
								badge = fmt.Sprintf("%d", botCount)
							}
						case TabGroups:
							if groupCount > 0 {
								badge = fmt.Sprintf("%d", groupCount)
							}
						case TabIMBridge:
							if imConnected > 0 {
								badge = fmt.Sprintf("%d 在线", imConnected)
								badgeCol = pal.Emerald
								badgeBg = pal.EmeraldSoft
							}
						case TabShare:
							if sharePending > 0 {
								badge = fmt.Sprintf("%d", sharePending)
								badgeCol = pal.Orange
								badgeBg = pal.OrangeSoft
							}
						case TabWeChatMP:
							if wxConfigured {
								badge = "就绪"
								badgeCol = pal.Emerald
								badgeBg = pal.EmeraldSoft
							}
						}

						btn := ui.ButtonBase(c).
							Key("collab-tab-"+spec.ID).
							Height(30).
							Padding(0, 11).
							Gap(6).
							AlignItems(ui.Center).
							Radius(7).
							Cursor(ui.CursorPointer).
							Label(spec.Label).
							Checked(isAct).
							Shrink(0)
						if isAct {
							btn.Background(pal.CardBg).Border(1, pal.BorderStrong)
						} else if btn.Hovered() {
							btn.Background(pal.CardHover).Border(1, ui.Transparent)
						} else {
							btn.Border(1, ui.Transparent)
						}

						fg := pal.Muted
						icCol := pal.Muted
						if isAct {
							fg = pal.Ink
							icCol = pal.Orange
						} else if btn.Hovered() {
							fg = pal.Ink
						}

						btn.Children(func() {
							svgIcon(c, spec.Icon, 13.5, icCol)
							t := ui.Text(c, spec.Label).FontSize(12.5).TextColor(fg).SingleLine()
							if isAct {
								t.FontWeight(650)
							}
							if badge != "" {
								ui.Box(c).Padding(1, 5).Radius(99).Background(badgeBg).Shrink(0).Children(func() {
									ui.Text(c, badge).Font("monospace").FontSize(10).FontWeight(650).TextColor(badgeCol).SingleLine()
								})
							}
						})
						if btn.Clicked() {
							p.SetTab(spec.ID)
						}
					}
				})

			ui.Box(c).Grow(1)

			// Right cluster: loading indicator + Refresh button
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if loading {
					theme.LiveSpinner(c, pal, 14)
				}
				refBtn := keycapBtn(c, pal, "collab-refresh", "refresh", "刷新", "刷新当前协作面板数据", false)
				if refBtn.Clicked() {
					p.Refresh()
				}
			})
		})
}

func (p *Page) drainPendingHydrations() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.pendingDocsBotID != "" && p.pendingDocsBotID == p.selectedBotID {
		if docs, ok := p.botDocs[p.pendingDocsBotID]; ok {
			p.botAgentsDraft = docs.AgentsMD
		}
		p.pendingDocsBotID = ""
	}

	if p.pendingBotFormID != "" && p.pendingBotFormID == p.selectedBotID {
		for _, b := range p.bots {
			if b.ID == p.pendingBotFormID {
				p.botEditName = b.Name
				p.botEditSlug = b.Slug
				p.botEditDesc = b.Description
				p.botEditWorkspace = b.Workspace
				p.botEditAgentID = b.DefaultAgentID
				p.botEditApprovalMode = b.DefaultApprovalMode
				p.botEditOfficeMode = b.OfficeMode
				p.botDispatchAgentID = b.DefaultAgentID
				if len(b.Skills) > 0 && p.botSelectedSkillSlug == "" {
					p.botSelectedSkillSlug = b.Skills[0].Slug
				}
				break
			}
		}
		p.pendingBotFormID = ""
	}

	if p.imPendingHydrate {
		p.hydrateIMFormsLocked(p.imOverview)
		p.imPendingHydrate = false
	}

	if p.wxMPPendingAlias != "" {
		if strings.TrimSpace(p.wxMPAlias) == "" {
			p.wxMPAlias = p.wxMPPendingAlias
		}
		p.wxMPPendingAlias = ""
	}
}

func (p *Page) setServices(svc ui.Services) {
	p.mu.Lock()
	p.services = svc
	p.hasServices = true
	p.mu.Unlock()
}

func (p *Page) invalidate() {
	p.mu.RLock()
	ok := p.hasServices
	svc := p.services
	p.mu.RUnlock()
	if ok {
		svc.Invalidate()
	}
}

func (p *Page) pushToast(msg string, kind state.ToastKind) {
	if p != nil && p.store != nil {
		p.store.PushToast(msg, kind, 3*time.Second)
	}
}

func (p *Page) isDark(c *ui.Context) bool {
	if p != nil && p.store != nil {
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

func (p *Page) ensureMarkdownOptions(pal theme.Palette) {
	if p.mdInitialized && p.mdDark == pal.Dark {
		return
	}
	p.mdInitialized = true
	p.mdDark = pal.Dark

	mt := theme.MarkdownTheme(pal)
	mt.FontSize = 13.5
	mt.LineHeight = 1.6
	mt.CodeBlockBackground = pal.CodeBg
	mt.CodeBlockBorder = pal.CodeBorder
	mt.CodeBlockRadius = 8
	mt.CodeBlockPadding = 0.75
	mt.QuoteBar = pal.QuoteBar
	mt.QuoteText = pal.Muted
	mt.TableBorder = pal.Border
	mt.TableHeader = pal.CardHover
	mt.TableStripe = pal.CardActive
	mt.Rule = pal.Border
	mt.Checkbox = pal.Orange

	p.mdOpts.Theme = mt
	p.mdOpts.Extensions = parser.Default
	p.mdOpts.WrapCode = true
}

func (p *Page) openSession(agentID, sessionID string) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}
	if p.cb.OnOpenSession != nil {
		p.cb.OnOpenSession(agentID, sessionID)
		return
	}
	if p.store != nil {
		p.store.SetActiveSession(agentID, sessionID)
		p.store.Navigate(state.RouteChat, "")
	}
}

func parseScopeKey(key string) (agentID, sessionID string, ok bool) {
	key = strings.TrimSpace(key)
	idx := strings.Index(key, "::")
	if idx <= 0 || idx >= len(key)-2 {
		return "", "", false
	}
	return strings.TrimSpace(key[:idx]), strings.TrimSpace(key[idx+2:]), true
}

// --- Shared Braun ET66 UI Primitives ---

func svgIcon(c *ui.Context, name string, size float32, col ui.Color) {
	if ic := theme.Icon(name); ic != nil {
		ui.Icon(c, ic).FontSize(size).TextColor(col).Shrink(0)
	}
}

func skeuoIcon(c *ui.Context, skeuoName, fallbackSVG string, size float32, fallbackCol ui.Color) {
	if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
		ui.Image(c, bmp).Size(size, size).Fit(ui.Contain).Shrink(0)
		return
	}
	svgIcon(c, fallbackSVG, size*0.85, fallbackCol)
}

func agentAvatar(c *ui.Context, kind string, dark bool, size float32, fallbackCol ui.Color) {
	if bmp := theme.AgentBrandBitmap(kind, dark); bmp != nil {
		ui.Image(c, bmp).Size(size, size).Fit(ui.Contain).Radius(size * 0.22).Shrink(0)
		return
	}
	svgIcon(c, "bot", size*0.85, fallbackCol)
}

func keycapBtn(c *ui.Context, pal theme.Palette, key, iconName, label, tip string, disabled bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Ink
	border := pal.Border
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
	}
	el := ui.ButtonBase(c).
		Key(key).
		Height(30).
		Padding(0, 10).
		Gap(5).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Border(1, border).
		Label(label).
		Tooltip(tip).
		Disabled(disabled).
		Shrink(0)
	if !disabled {
		el.Cursor(ui.CursorPointer)
		if el.Hovered() {
			el.Background(pal.CardHover).Border(1, pal.BorderStrong)
		}
	}
	el.Children(func() {
		if iconName != "" {
			svgIcon(c, iconName, 13, fg)
		}
		ui.Text(c, label).FontSize(12).FontWeight(550).TextColor(fg).SingleLine()
	})
	return el
}

func primaryBtn(c *ui.Context, pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.Orange
	fg := pal.SubmitInk
	if disabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
	}
	el := ui.ButtonBase(c).
		Key(key).
		Height(30).
		Padding(0, 12).
		Gap(5).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Label(label).
		Disabled(disabled).
		Shrink(0)
	if !disabled {
		el.Cursor(ui.CursorPointer)
	}
	el.Children(func() {
		if iconName != "" {
			svgIcon(c, iconName, 13, fg)
		}
		ui.Text(c, label).FontSize(12).FontWeight(650).TextColor(fg).SingleLine()
	})
	return el
}

func dangerBtn(c *ui.Context, pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Red
	border := pal.Red
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
		border = pal.Border
	}
	el := ui.ButtonBase(c).
		Key(key).
		Height(30).
		Padding(0, 10).
		Gap(5).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Border(1, border).
		Label(label).
		Disabled(disabled).
		Shrink(0)
	if !disabled {
		el.Cursor(ui.CursorPointer)
		if el.Hovered() {
			el.Background(pal.RedSoft)
		}
	}
	el.Children(func() {
		if iconName != "" {
			svgIcon(c, iconName, 13, fg)
		}
		ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(fg).SingleLine()
	})
	return el
}

func statusPill(c *ui.Context, pal theme.Palette, text string, fg, bg ui.Color, showDot bool) {
	ui.Row(c).
		Padding(2, 7).
		Gap(4).
		AlignItems(ui.Center).
		Radius(99).
		Background(bg).
		Shrink(0).
		Children(func() {
			if showDot {
				theme.StatusDot(c, fg, 5.5)
			}
			ui.Text(c, text).FontSize(11).FontWeight(650).TextColor(fg).SingleLine()
		})
}

func braunCard(c *ui.Context, pal theme.Palette, key string, fn func()) {
	ui.Column(c).
		Key(key).
		FillWidth().
		Padding(14, 16).
		Gap(10).
		Radius(12).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(fn)
}

func braunTextField(c *ui.Context, pal theme.Palette, key, label, placeholder string, val *string, password bool) ui.Element {
	var in ui.Element
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		if label != "" {
			ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
		}
		ui.Row(c).
			FillWidth().
			Height(32).
			Padding(0, 9).
			AlignItems(ui.Center).
			Radius(8).
			Background(pal.CanvasBg).
			Border(1, pal.Border).
			Children(func() {
				in = ui.TextInputBase(c.Key(key), val).
					Grow(1).
					MinWidth(0).
					FontSize(12.5).
					TextColor(pal.Ink).
					Placeholder(placeholder).
					PlaceholderColor(pal.Subtle).
					Label(label)
				if password {
					in.Password()
				}
			})
	})
	return in
}

func braunTextArea(c *ui.Context, pal theme.Palette, key, label, placeholder string, val *string, minH, maxH float32, mono bool) ui.Element {
	var ta ui.Element
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		if label != "" {
			ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
		}
		ui.Box(c).
			FillWidth().
			Padding(8, 10).
			Radius(8).
			Background(pal.CanvasBg).
			Border(1, pal.Border).
			Children(func() {
				ta = ui.TextAreaBase(c.Key(key), val).
					FillWidth().
					MinHeight(minH).
					MaxHeight(maxH).
					FontSize(12.5).
					LineHeight(1.5).
					TextColor(pal.Ink).
					Placeholder(placeholder).
					PlaceholderColor(pal.Subtle).
					Label(label)
				if mono {
					ta.Font("monospace")
				}
			})
	})
	return ta
}

func braunTogglePill(c *ui.Context, pal theme.Palette, key, label string, checked bool) bool {
	bg := pal.WellBg
	border := pal.Border
	fg := pal.Muted
	dotCol := pal.Subtle
	if checked {
		bg = pal.EmeraldSoft
		border = pal.Emerald
		fg = pal.Emerald
		dotCol = pal.Emerald
	}
	btn := ui.ButtonBase(c).
		Key(key).
		Height(28).
		Padding(0, 10).
		Gap(6).
		AlignItems(ui.Center).
		Radius(99).
		Background(bg).
		Border(1, border).
		Cursor(ui.CursorPointer).
		Label(label).
		Checked(checked).
		Shrink(0)
	btn.Children(func() {
		theme.StatusDot(c, dotCol, 7)
		ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
	})
	return btn.Clicked()
}

func renderErrorBanner(c *ui.Context, pal theme.Palette, msg string) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	ui.Row(c).
		FillWidth().
		Padding(9, 12).
		Gap(8).
		AlignItems(ui.Center).
		Radius(9).
		Background(pal.RedSoft).
		Border(1, pal.Red).
		Children(func() {
			svgIcon(c, "alert-triangle", 14, pal.Red)
			ui.Text(c, msg).FontSize(12).TextColor(pal.Red).Wrap().Grow(1).MinWidth(0)
		})
}

func renderInfoBanner(c *ui.Context, pal theme.Palette, ok bool, msg string) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	bg := pal.RedSoft
	border := pal.Red
	fg := pal.Red
	ic := "x-circle"
	if ok {
		bg = pal.EmeraldSoft
		border = pal.Emerald
		fg = pal.Emerald
		ic = "check-circle"
	}
	ui.Row(c).
		FillWidth().
		Padding(9, 12).
		Gap(8).
		AlignItems(ui.Center).
		Radius(9).
		Background(bg).
		Border(1, border).
		Children(func() {
			svgIcon(c, ic, 14, fg)
			ui.Text(c, msg).FontSize(12).TextColor(fg).Wrap().Grow(1).MinWidth(0)
		})
}

func renderEmptyPane(c *ui.Context, pal theme.Palette, iconName, title, subtitle string) {
	ui.Column(c).
		Fill().
		Center().
		Padding(32, 24).
		Gap(8).
		Children(func() {
			ui.Box(c).Size(44, 44).Radius(12).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				svgIcon(c, iconName, 20, pal.Muted)
			})
			ui.Text(c, title).FontSize(14).FontWeight(650).TextColor(pal.Ink)
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(12).TextColor(pal.Muted).Wrap().MaxWidth(420)
			}
		})
}

func compactTime(iso string) string {
	iso = strings.TrimSpace(iso)
	if iso == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, iso); err == nil {
			return t.Local().Format("01-02 15:04")
		}
	}
	if len(iso) > 16 {
		return iso[:16]
	}
	return iso
}

func formatBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024.0*1024.0))
}

func shortPath(raw string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	clean = strings.TrimRight(clean, "/")
	if clean == "" {
		return ""
	}
	parts := strings.Split(clean, "/")
	if len(parts) <= 2 {
		return clean
	}
	return "…/" + parts[len(parts)-2] + "/" + parts[len(parts)-1]
}

func prettyJSON(v any) string {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(raw)
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func normalizeWorkspace(ws string) string {
	s := strings.ReplaceAll(strings.TrimSpace(ws), "\\", "/")
	s = strings.TrimRight(s, "/")
	return strings.ToLower(s)
}

func apiCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}
