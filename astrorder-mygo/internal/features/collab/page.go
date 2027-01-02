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

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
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

	// Component-local reactive revision counter bridged onto the active UI context.
	rev *state.LocalRev

	// Active top-level tab (normalized to TabBots..TabWeChatMP).
	activeTab string

	// UI-thread tracking of the last single-tab workspace key rendered via ViewSingleTab.
	lastSingleTab string

	// Persistent UI-thread text & modal signals (OwnedWrite to avoid OwnedWrites warnings on hydration).
	textSigs                  map[string]*ui.Signal[string]
	botCreateOpenSig          *ui.Signal[bool]
	botDeleteConfirmOpenSig   *ui.Signal[bool]
	groupCreateOpenSig        *ui.Signal[bool]
	groupDeleteConfirmOpenSig *ui.Signal[bool]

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
	botDocs                map[string]api.BotDocsResponse
	botDocsLoading         map[string]bool
	botDeliverables        map[string]api.BotJobDeliverablesResponse
	botDeliverablesLoading map[string]bool
	botDeliverablesErr     map[string]string
	botJobIDBySession      map[string]string
	botClearInvokePend     bool
	pendingDocsBotID       string
	pendingBotFormID       string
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
	groupsStageOpen        bool
	groupActionBusy        string
	groupClearComposerPend bool

	// Groups tab UI-thread form buffers
	groupComposer          string
	groupTargetMemberID    string
	groupSidecarOpen       bool
	groupSidecarInit       bool
	groupSidecarTab        string // blackboard | members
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
	imSendResult         string
	imSendOK             bool
	imActionBusy         string
	imClearSecretChannel string
	imClearBindPend      bool
	imClearSendPend      bool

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
	p := &Page{
		store:                store,
		client:               client,
		cb:                   cb,
		rev:                  state.NewLocalRev(),
		activeTab:            TabBots,
		botSubTab:            "dispatch",
		botOpenAfterDispatch: true,
		botDocs:                make(map[string]api.BotDocsResponse),
		botDocsLoading:         make(map[string]bool),
		botDeliverables:        make(map[string]api.BotJobDeliverablesResponse),
		botDeliverablesLoading: make(map[string]bool),
		botDeliverablesErr:     make(map[string]string),
		botJobIDBySession:      make(map[string]string),
		botShares:              make(map[string][]api.BotShareBrief),
		botCreateIcon:          "bot",
		groupMessages:          make(map[string][]api.BotGroupMessage),
		groupMsgsLoading:       make(map[string]bool),
		groupMsgsError:         make(map[string]string),
		groupBlackboard:        make(map[string][]api.BlackboardEntry),
		groupSidecarTab:        "blackboard",
		groupCreateMaxHops:     "10",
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
	p.initSignals()
	return p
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
	p.bump()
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
func (p *Page) View() {
	c := ui.Current()
	if p == nil || c == nil {
		return
	}
	if p.store != nil {
		p.store.BindUIContext(c)
	}
	p.localRev().BindUIContext(c)
	p.initSignals()
	p.mountModalWatchers()

	sizeReader := c.Size()
	ui.Dynamic(func() {
		p.localRev().Track()
		dark := p.trackDark(c)
		if p.store != nil {
			_ = p.store.CollabSig().Get()
			_ = p.store.SessionsSig().Get()
			_ = p.store.TasksSig().Get()
			_ = p.store.RouteSig().Get()
			_ = p.store.ApprovalsSig().Get()
			_ = p.store.PluginsSig().Get()
		}
		availW := sizeReader.Get().Width
		pal := theme.For(dark)
		p.ensureMarkdownOptions(pal)

		tab := p.ActiveTab()
		if tab == TabGroups && p.store != nil {
			_ = p.store.MessagesSig().Get()
		}
		p.ensureTabLoaded(tab)

		// Drain any pending async form hydrations safely on the UI thread.
		p.drainPendingHydrations()

		ui.Column().
			Key("collab-workbench-root").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.CanvasBg)).
			Children(func() {
				p.renderTopWorkbenchHeader(pal, tab, availW)

				ui.Box().
					Key("collab-tab-stage-"+tab).
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						switch tab {
						case TabBots:
							p.renderBotsTab(pal, availW)
						case TabGroups:
							p.renderGroupsTab(pal, availW)
						case TabIMBridge:
							p.renderIMBridgeTab(pal, availW)
						case TabShare:
							p.renderShareTab(pal)
						case TabWeChatMP:
							p.renderWeChatMPTab(pal)
						default:
							p.renderBotsTab(pal, availW)
						}
					})
			})
	})

	// Render active modals via ui.DialogBase (mounted once, zero layout shift).
	p.renderCreateBotModal()
	p.renderDeleteBotConfirmModal()
	p.renderCreateGroupModal()
	p.renderDeleteGroupConfirmModal()
}

// ViewSingleTab renders a single Collaboration & IM workspace ("bots", "groups",
// "stage", "im_bridge"/"im-bridge", "share", "wechat_mp"/"wechat-mp") cleanly
// full-width WITHOUT the top 5-domain mega-bucket tab bar.
func (p *Page) ViewSingleTab(tab string) {
	c := ui.Current()
	if p == nil || c == nil {
		return
	}
	if p.store != nil {
		p.store.BindUIContext(c)
	}
	p.localRev().BindUIContext(c)
	p.initSignals()
	p.mountModalWatchers()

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

	sizeReader := c.Size()
	ui.Dynamic(func() {
		p.localRev().Track()
		dark := p.trackDark(c)
		if p.store != nil {
			_ = p.store.CollabSig().Get()
			_ = p.store.SessionsSig().Get()
			_ = p.store.TasksSig().Get()
			_ = p.store.RouteSig().Get()
			_ = p.store.ApprovalsSig().Get()
			_ = p.store.PluginsSig().Get()
			if !isStage && norm == TabGroups {
				_ = p.store.MessagesSig().Get()
			}
		}
		availW := sizeReader.Get().Width
		pal := theme.For(dark)
		p.ensureMarkdownOptions(pal)

		p.ensureTabLoaded(norm)
		p.drainPendingHydrations()

		ui.Column().
			Key("collab-single-root").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(pal.CanvasBg)).
			Children(func() {
				ui.Box().
					Key("collab-single-stage-"+viewKey).
					Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0)).
					Children(func() {
						if isStage {
							p.renderStageTab(pal)
							return
						}
						switch norm {
						case TabBots:
							p.renderBotsTab(pal, availW)
						case TabGroups:
							p.renderGroupsTab(pal, availW)
						case TabIMBridge:
							p.renderIMBridgeTab(pal, availW)
						case TabShare:
							p.renderShareTab(pal)
						case TabWeChatMP:
							p.renderWeChatMPTab(pal)
						default:
							p.renderBotsTab(pal, availW)
						}
					})
			})
	})

	// Render active modals via ui.DialogBase (mounted once, zero layout shift).
	p.renderCreateBotModal()
	p.renderDeleteBotConfirmModal()
	p.renderCreateGroupModal()
	p.renderDeleteGroupConfirmModal()
}

func (p *Page) renderTopWorkbenchHeader(pal theme.Palette, activeTab string, availW float32) {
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

	compact := availW > 0 && availW < 920

	ui.Row().
		Key("collab-top-bar").
		Style(style.Width(style.Fill), style.Height(54), style.Padding(0, 16), style.Gap(12), style.Align(style.Center), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Left title badge
			if !compact {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Box().
						Style(style.Width(28), style.Height(28), style.Radius(8), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							svgIcon("orbit", 15, pal.Orange)
						})
					ui.Column().Style(style.Gap(1), style.NoShrink(true)).Children(func() {
						ui.Text("协作与 IM 中心").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
						ui.Text("Bots · 群聊舞台 · 桥接 · 收件箱 · 公众号").Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true))
					})
				})
			}

			// Center Braun ET66 segmented tab bar covering all 5 domains
			ui.Row().
				Key("collab-segmented-tabs").
				Style(style.Padding(3, 3), style.Gap(3), style.Radius(10), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.NoShrink(true)).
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

						attrs := []style.Attr{
							style.Height(30),
							style.Padding(0, 11),
							style.Gap(6),
							style.Align(style.Center),
							style.Radius(7),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.BorderWidth(1),
						}
						fg := pal.Muted
						icCol := pal.Muted
						if isAct {
							attrs = append(attrs, style.Background(pal.CardBg), style.BorderColor(pal.BorderStrong))
							fg = pal.Ink
							icCol = pal.Orange
						} else {
							attrs = append(attrs,
								style.BorderColor(style.Transparent),
								style.Hover(style.Background(pal.CardHover), style.BorderColor(style.Transparent)),
							)
						}

						btn := ui.ButtonBase().
							Key("collab-tab-" + spec.ID).
							Style(attrs...).
							Label(spec.Label).
							Checked(isAct)

						btn.Children(func() {
							svgIcon(spec.Icon, 13.5, icCol)
							lblAttrs := []style.Attr{style.FontSize(12.5), style.TextColor(fg), style.SingleLine(true)}
							if isAct {
								lblAttrs = append(lblAttrs, style.FontWeight(650))
							}
							ui.Text(spec.Label).Style(lblAttrs...)
							if badge != "" {
								ui.Box().Style(style.Padding(1, 5), style.Radius(99), style.Background(badgeBg), style.NoShrink(true)).Children(func() {
									ui.Text(badge).Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(650), style.TextColor(badgeCol), style.SingleLine(true))
								})
							}
						})
						btn.OnClick(func() {
							p.SetTab(spec.ID)
						})
					}
				})

			ui.Box().Style(style.Grow(1))

			// Right cluster: loading indicator + Refresh button
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if loading {
					theme.LiveSpinner(pal, 14)
				}
				refBtn := keycapBtn(pal, "collab-refresh", "refresh", "刷新", "刷新当前协作面板数据", false)
				refBtn.OnClick(func() {
					p.Refresh()
				})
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

	if p.groupCreateAsyncErr != "" {
		p.groupCreateError = p.groupCreateAsyncErr
		p.groupCreateAsyncErr = ""
	}
}

// drainSignalEffects applies pending UI-thread signal mutations outside ui.Dynamic
// (invoked from ui.Watch in mountModalWatchers) so reactive writes never occur during view evaluation.
func (p *Page) drainSignalEffects() {
	if p == nil {
		return
	}
	p.mu.Lock()
	closeGroupModal := p.groupCreateClosePend
	if closeGroupModal {
		p.groupCreateClosePend = false
		p.groupCreateOpen = false
		p.groupCreateError = ""
	}
	clearBotInvoke := p.botClearInvokePend
	p.botClearInvokePend = false
	clearGroupComposer := p.groupClearComposerPend
	p.groupClearComposerPend = false
	clearSecretCh := p.imClearSecretChannel
	p.imClearSecretChannel = ""
	clearIMBind := p.imClearBindPend
	p.imClearBindPend = false
	clearIMSend := p.imClearSendPend
	p.imClearSendPend = false
	p.mu.Unlock()

	if closeGroupModal && p.groupCreateOpenSig != nil && p.groupCreateOpenSig.Peek() {
		p.groupCreateOpenSig.Set(false)
	}
	if clearBotInvoke {
		p.setStrField("bot-invoke-input", &p.botInvokePrompt, "")
		p.setStrField("bot-invoke-title-input", &p.botInvokeTitle, "")
	}
	if clearGroupComposer {
		p.setStrField("group-composer-input", &p.groupComposer, "")
		p.groupTargetMemberID = ""
	}
	switch clearSecretCh {
	case "dingtalk":
		p.setStrField("dt-client-secret", &p.dtClientSecret, "")
	case "telegram":
		p.setStrField("tg-bot-token", &p.tgBotToken, "")
	}
	if clearIMBind {
		p.setStrField("im-bind-target-input", &p.bindTargetID, "")
		p.setStrField("im-bind-bot-input", &p.bindBotID, "")
		p.setStrField("im-bind-session-input", &p.bindSessionKey, "")
	}
	if clearIMSend {
		p.setStrField("im-push-text-input", &p.pushText, "")
		p.setStrField("im-push-att-input", &p.pushAttachmentID, "")
		p.setStrField("im-push-qr-input", &p.pushQRContent, "")
		p.setStrField("im-push-caption-input", &p.pushCaption, "")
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
	p.localRev().Bump()
}

func (p *Page) notify() {
	if p == nil {
		return
	}
	p.localRev().Notify()
}

func (p *Page) initSignals() {
	if p == nil {
		return
	}
	if p.textSigs == nil {
		p.textSigs = make(map[string]*ui.Signal[string])
	}
	if p.botCreateOpenSig == nil {
		p.botCreateOpenSig = ui.NewSignal(p.botCreateOpen).OwnedWrite()
	}
	if p.botDeleteConfirmOpenSig == nil {
		p.botDeleteConfirmOpenSig = ui.NewSignal(p.botDeleteConfirmOpen).OwnedWrite()
	}
	if p.groupCreateOpenSig == nil {
		p.groupCreateOpenSig = ui.NewSignal(p.groupCreateOpen).OwnedWrite()
	}
	if p.groupDeleteConfirmOpenSig == nil {
		p.groupDeleteConfirmOpenSig = ui.NewSignal(p.groupDeleteConfirmOpen).OwnedWrite()
	}
}

func (p *Page) strSig(key string, ptr *string) *ui.Signal[string] {
	p.initSignals()
	cur := ""
	if ptr != nil {
		cur = *ptr
	}
	sig, ok := p.textSigs[key]
	if !ok {
		sig = ui.NewSignal(cur).OwnedWrite()
		p.textSigs[key] = sig
		return sig
	}
	if sig.Peek() != cur {
		sig.Set(cur)
	}
	return sig
}

func (p *Page) setStrField(key string, ptr *string, val string) {
	if ptr != nil {
		*ptr = val
	}
	p.initSignals()
	if sig, ok := p.textSigs[key]; ok {
		if sig.Peek() != val {
			sig.Set(val)
		}
	} else {
		p.textSigs[key] = ui.NewSignal(val).OwnedWrite()
	}
}

func (p *Page) setBotCreateOpen(open bool) {
	p.initSignals()
	p.botCreateOpen = open
	p.botCreateOpenSig.Set(open)
	p.bump()
}

func (p *Page) setBotDeleteConfirmOpen(open bool) {
	p.initSignals()
	p.botDeleteConfirmOpen = open
	p.botDeleteConfirmOpenSig.Set(open)
	p.bump()
}

func (p *Page) setGroupCreateOpen(open bool) {
	p.initSignals()
	p.groupCreateOpen = open
	p.groupCreateOpenSig.Set(open)
	p.bump()
}

func (p *Page) setGroupDeleteConfirmOpen(open bool) {
	p.initSignals()
	p.groupDeleteConfirmOpen = open
	p.groupDeleteConfirmOpenSig.Set(open)
	p.bump()
}

func (p *Page) mountModalWatchers() {
	p.initSignals()
	ui.Watch(p.localRev().Get, func(_, _ uint64) {
		p.drainSignalEffects()
	})
	ui.Watch(p.botCreateOpenSig.Get, func(open, prev bool) {
		if !open && prev && p.botCreateOpen {
			p.botCreateOpen = false
			p.bump()
		}
	})
	ui.Watch(p.botDeleteConfirmOpenSig.Get, func(open, prev bool) {
		if !open && prev && p.botDeleteConfirmOpen {
			p.botDeleteConfirmOpen = false
			p.bump()
		}
	})
	ui.Watch(p.groupCreateOpenSig.Get, func(open, prev bool) {
		if !open && prev && p.groupCreateOpen {
			p.groupCreateOpen = false
			p.bump()
		}
	})
	ui.Watch(p.groupDeleteConfirmOpenSig.Get, func(open, prev bool) {
		if !open && prev && p.groupDeleteConfirmOpen {
			p.groupDeleteConfirmOpen = false
			p.bump()
		}
	})
}

func (p *Page) pushToast(msg string, kind state.ToastKind) {
	if p != nil && p.store != nil {
		p.store.PushToast(msg, kind, 3*time.Second)
	}
}

func (p *Page) trackDark(c *ui.Context) bool {
	if p != nil && p.store != nil {
		return p.store.DarkSig().Get()
	}
	if c != nil && c.Theme() != nil {
		return c.Theme().Dark
	}
	return false
}

func (p *Page) peekDark(c *ui.Context) bool {
	if p != nil && p.store != nil {
		return p.store.DarkSig().Peek()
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
	p.mdOpts.OnLink = func(target string) bool {
		target = strings.TrimSpace(target)
		if target == "" || strings.HasPrefix(target, "#") {
			return false
		}
		_ = bridge.OpenExternal(target, ui.Current())
		return true
	}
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

func svgIcon(name string, size float32, col style.Color) {
	if ic := theme.Icon(name); ic != nil {
		ui.Icon(ic).Style(style.FontSize(size), style.TextColor(col), style.NoShrink(true))
	}
}

func skeuoIcon(skeuoName, fallbackSVG string, size float32, fallbackCol style.Color) {
	if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
		ui.Image(bmp).Fit(ui.Contain).Style(style.Width(size), style.Height(size), style.NoShrink(true))
		return
	}
	svgIcon(fallbackSVG, size*0.85, fallbackCol)
}

func agentAvatar(kind string, dark bool, size float32, fallbackCol style.Color) {
	if bmp := theme.AgentBrandBitmap(kind, dark); bmp != nil {
		ui.Image(bmp).Fit(ui.Contain).Style(style.Width(size), style.Height(size), style.Radius(size*0.22), style.NoShrink(true))
		return
	}
	svgIcon("bot", size*0.85, fallbackCol)
}

func keycapBtn(pal theme.Palette, key, iconName, label, tip string, disabled bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Ink
	border := pal.Border
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
	}
	attrs := []style.Attr{
		style.Height(30),
		style.Padding(0, 10),
		style.Gap(5),
		style.Align(style.Center),
		style.Radius(8),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
		)
	}
	el := ui.ButtonBase().
		Key(key).
		Style(attrs...).
		Label(label).
		Tooltip(tip).
		Disabled(disabled)

	el.Children(func() {
		if iconName != "" {
			svgIcon(iconName, 13, fg)
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

func primaryBtn(pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.Orange
	fg := pal.SubmitInk
	if disabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
	}
	attrs := []style.Attr{
		style.Height(30),
		style.Padding(0, 12),
		style.Gap(5),
		style.Align(style.Center),
		style.Radius(8),
		style.Background(bg),
		style.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Opacity(0.92)),
		)
	}
	el := ui.ButtonBase().
		Key(key).
		Style(attrs...).
		Label(label).
		Disabled(disabled)

	el.Children(func() {
		if iconName != "" {
			svgIcon(iconName, 13, fg)
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

func dangerBtn(pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Red
	border := pal.Red
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
		border = pal.Border
	}
	attrs := []style.Attr{
		style.Height(30),
		style.Padding(0, 10),
		style.Gap(5),
		style.Align(style.Center),
		style.Radius(8),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(pal.RedSoft)),
		)
	}
	el := ui.ButtonBase().
		Key(key).
		Style(attrs...).
		Label(label).
		Disabled(disabled)

	el.Children(func() {
		if iconName != "" {
			svgIcon(iconName, 13, fg)
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

func statusPill(pal theme.Palette, text string, fg, bg style.Color, showDot bool) {
	ui.Row().
		Style(style.Padding(2, 7), style.Gap(4), style.Align(style.Center), style.Radius(99), style.Background(bg), style.NoShrink(true)).
		Children(func() {
			if showDot {
				theme.StatusDot(fg, 5.5)
			}
			ui.Text(text).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
		})
}

func braunCard(pal theme.Palette, key string, fn func()) {
	ui.Column().
		Key(key).
		Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(10), style.Radius(12), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(fn)
}

func (p *Page) braunTextField(pal theme.Palette, key, label, placeholder string, val *string, password bool) ui.Element {
	sig := p.strSig(key, val)
	return braunTextFieldSig(pal, key, label, placeholder, sig, password, func(v string) {
		if val != nil {
			*val = v
		}
	})
}

func braunTextFieldSig(pal theme.Palette, key, label, placeholder string, sig *ui.Signal[string], password bool, onChange func(string)) ui.Element {
	var in ui.Element
	ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		if label != "" {
			ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
		}
		ui.Row().
			Style(style.Width(style.Fill), style.Height(32), style.Padding(0, 9), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
			Children(func() {
				ti := ui.TextInputBase(sig).
					Placeholder(placeholder).
					OnChange(func() {
						if onChange != nil {
							onChange(sig.Peek())
						}
					})
				if password {
					ti.Password(true)
				}
				in = ti.Key(key).
					Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
					Label(label)
			})
	})
	return in
}

func (p *Page) braunTextArea(pal theme.Palette, key, label, placeholder string, val *string, minH, maxH float32, mono bool) ui.Element {
	sig := p.strSig(key, val)
	return braunTextAreaSig(pal, key, label, placeholder, sig, minH, maxH, mono, func(v string) {
		if val != nil {
			*val = v
		}
	})
}

func braunTextAreaSig(pal theme.Palette, key, label, placeholder string, sig *ui.Signal[string], minH, maxH float32, mono bool, onChange func(string)) ui.Element {
	var ta ui.Element
	ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		if label != "" {
			ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
		}
		ui.Box().
			Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
			Children(func() {
				attrs := []style.Attr{
					style.Width(style.Fill),
					style.MinHeight(minH),
					style.MaxHeight(maxH),
					style.FontSize(12.5),
					style.LineHeight(1.5),
					style.TextColor(pal.Ink),
					style.PlaceholderColor(pal.Subtle),
				}
				if mono {
					attrs = append(attrs, style.Font("monospace"))
				}
				taEl := ui.TextAreaBase(sig).
					Placeholder(placeholder).
					OnChange(func() {
						if onChange != nil {
							onChange(sig.Peek())
						}
					})
				ta = taEl.Key(key).
					Style(attrs...).
					Label(label)
			})
	})
	return ta
}

func braunTogglePill(pal theme.Palette, key, label string, checked bool, onClick func()) ui.Element {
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
	btn := ui.ButtonBase().
		Key(key).
		Style(style.Height(28), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.Radius(99), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Cursor(style.CursorPointer), style.NoShrink(true)).
		Label(label).
		Checked(checked)

	btn.Children(func() {
		theme.StatusDot(dotCol, 7)
		ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
	return btn
}

func renderErrorBanner(pal theme.Palette, msg string) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	ui.Row().
		Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Radius(9), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red)).
		Children(func() {
			svgIcon("alert-triangle", 14, pal.Red)
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(pal.Red), style.Grow(1), style.MinWidth(0))
		})
}

func renderInfoBanner(pal theme.Palette, ok bool, msg string) {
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
	ui.Row().
		Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Radius(9), style.Background(bg), style.BorderWidth(1), style.BorderColor(border)).
		Children(func() {
			svgIcon(ic, 14, fg)
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(fg), style.Grow(1), style.MinWidth(0))
		})
}

func renderEmptyPane(pal theme.Palette, iconName, title, subtitle string) {
	ui.Column().
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(32, 24), style.Gap(8)).
		Children(func() {
			ui.Box().Style(style.Width(44), style.Height(44), style.Radius(12), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				svgIcon(iconName, 20, pal.Muted)
			})
			ui.Text(title).Style(style.FontSize(14), style.FontWeight(650), style.TextColor(pal.Ink))
			if subtitle != "" {
				ui.Text(subtitle).Style(style.FontSize(12), style.TextColor(pal.Muted), style.MaxWidth(420))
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
