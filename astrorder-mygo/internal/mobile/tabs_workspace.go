package mobile

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const mobClientVersionLabel = "MyGo v1.0.0-beta.20"

// =============================================================================
// 0. Private Extended Workspace State Table (avoids touching MobileApp struct)
// =============================================================================

type mobAccountSwitchPending struct {
	platform    string
	envID       string
	accountID   string
	accountName string
	detail      string
}

type mobAccountDeletePending struct {
	platform    string
	accountID   string
	accountName string
}

type mobUserInputQuestion struct {
	ID       string
	Header   string
	Question string
	IsOther  bool
	IsSecret bool
	Options  []struct {
		Label       string
		Description string
	}
}

type mobWorkspaceExtraState struct {
	mu         sync.RWMutex
	lastClient *api.Client

	// Noosphere
	nooReqSeq          uint64
	nooLoading         bool
	nooErr             string
	nooCaptureOpen     bool
	nooCaptureKind     string // insight | decision | experience
	nooCaptureBusy     bool
	nooCaptureTitleSig *ui.Signal[string]
	nooCaptureBodySig  *ui.Signal[string]
	pfBusy             map[string]string
	pfErrs             map[string]string
	propBusy           map[string]bool

	// Inbox
	inboxAttempted      bool
	todoDoneExpanded    bool
	todoEditID          string
	todoEditPriority    string
	todoEditBusy        bool
	todoEditTextSig     *ui.Signal[string]
	todoEditDueSig      *ui.Signal[string]
	todoEditNoteSig     *ui.Signal[string]
	todoDeleteConfirmID string
	apBusy              map[string]bool
	apErr               map[string]string
	apUserChoices       map[string]map[string]string
	apUserCustomSigs    map[string]*ui.Signal[string]

	// More / About diagnostics
	aboutExpanded bool
	healthLoading bool
	healthLoaded  bool
	healthInfo    *api.HealthInfo
	healthErr     string

	// Multi-engine Accounts & Quota
	accPlatform         string // "agy" | "codex" | "grok"
	accEnvID            string // "local" or connection ID
	accReqSeq           uint64
	accAttempted        bool
	accTargets          map[string][]api.AccountTarget
	accPlatformAccounts map[string][]api.AgyAccount
	accPlatformState    map[string]api.PlatformAccountState
	accQuotas           map[string]*api.AgyQuota // key: platform::envID::accountID
	accQuotaErrs        map[string]string
	accRefreshingID     string
	accPendingSwitch    *mobAccountSwitchPending
	accPendingDelete    *mobAccountDeletePending
	accShowSave         bool
	accSaveBusy         bool
	accSaveNameSig      *ui.Signal[string]

	// Analytics
	usageRange     string // "today" | "7d" | "30d"
	usageReqSeq    uint64
	usageAttempted bool

	// Meetings & Native Recording
	meetingsAttempted    bool
	meetingsErr          string
	recStatus            *api.NativeRecordingStatus
	recErr               string
	recBusy              bool
	recMode              string // "dual" | "mic" | "system"
	selectedMeetingID    string
	meetingDetail        *api.MeetingRecord
	meetingDetailLoading bool
	meetingDetailErr     string
	meetingDetailTab     string // "summary" | "actions" | "transcript"

	// Bots & Group Chat
	collabAttempted     bool
	collabErr           string
	activeGroupID       string
	groupDetail         *api.BotGroup
	groupMessages       []api.BotGroupMessage
	groupBlackboard     []api.BlackboardEntry
	groupLoading        bool
	groupErr            string
	groupTab            string // "messages" | "blackboard"
	groupSending        bool
	groupActionBusy     bool
	groupTargetMemberID string
	groupMsgDraftSig    *ui.Signal[string]
	groupBBKeySig       *ui.Signal[string]
	groupBBValSig       *ui.Signal[string]
	groupCreateOpen     bool
	groupCreateBusy     bool
	groupCreateNameSig  *ui.Signal[string]
	groupCreateDescSig  *ui.Signal[string]
	groupCreateAgents   map[string]bool
	activeBotID         string
	botInvokeBusy       bool
	botInvokeErr        string
	botTitleSig         *ui.Signal[string]
	botPromptSig        *ui.Signal[string]
}

var (
	mobWorkspaceExtMu sync.Mutex
	mobWorkspaceExt   = map[*MobileApp]*mobWorkspaceExtraState{}
)

func (m *MobileApp) wsExt() *mobWorkspaceExtraState {
	mobWorkspaceExtMu.Lock()
	defer mobWorkspaceExtMu.Unlock()
	ext, ok := mobWorkspaceExt[m]
	if !ok || ext == nil {
		ext = &mobWorkspaceExtraState{
			nooCaptureKind:      "insight",
			nooCaptureTitleSig:  ui.NewSignal("").OwnedWrite(),
			nooCaptureBodySig:   ui.NewSignal("").OwnedWrite(),
			pfBusy:              make(map[string]string),
			pfErrs:              make(map[string]string),
			propBusy:            make(map[string]bool),
			todoEditPriority:    "medium",
			todoEditTextSig:     ui.NewSignal("").OwnedWrite(),
			todoEditDueSig:      ui.NewSignal("").OwnedWrite(),
			todoEditNoteSig:     ui.NewSignal("").OwnedWrite(),
			apBusy:              make(map[string]bool),
			apErr:               make(map[string]string),
			apUserChoices:       make(map[string]map[string]string),
			apUserCustomSigs:    make(map[string]*ui.Signal[string]),
			accPlatform:         "agy",
			accEnvID:            "local",
			accTargets:          make(map[string][]api.AccountTarget),
			accPlatformAccounts: make(map[string][]api.AgyAccount),
			accPlatformState:    make(map[string]api.PlatformAccountState),
			accQuotas:           make(map[string]*api.AgyQuota),
			accQuotaErrs:        make(map[string]string),
			accSaveNameSig:      ui.NewSignal("").OwnedWrite(),
			usageRange:          "today",
			recMode:             "dual",
			meetingDetailTab:    "summary",
			groupTab:            "messages",
			groupMsgDraftSig:    ui.NewSignal("").OwnedWrite(),
			groupBBKeySig:       ui.NewSignal("").OwnedWrite(),
			groupBBValSig:       ui.NewSignal("").OwnedWrite(),
			groupCreateNameSig:  ui.NewSignal("").OwnedWrite(),
			groupCreateDescSig:  ui.NewSignal("").OwnedWrite(),
			groupCreateAgents:   make(map[string]bool),
			botTitleSig:         ui.NewSignal("").OwnedWrite(),
			botPromptSig:        ui.NewSignal("").OwnedWrite(),
		}
		mobWorkspaceExt[m] = ext
	}
	return ext
}

// syncWorkspaceExtClient resets attempt flags and sub-view selections if the active api.Client
// changed (e.g. after switching LAN/WAN server config).
func (m *MobileApp) syncWorkspaceExtClient(ext *mobWorkspaceExtraState) {
	cl := m.Client()
	ext.mu.Lock()
	if ext.lastClient != cl {
		ext.lastClient = cl
		ext.inboxAttempted = false
		ext.accAttempted = false
		ext.usageAttempted = false
		ext.meetingsAttempted = false
		ext.collabAttempted = false
		ext.healthLoaded = false
		ext.healthInfo = nil
		ext.healthErr = ""
		ext.activeGroupID = ""
		ext.activeBotID = ""
		ext.selectedMeetingID = ""
		ext.meetingDetail = nil
	}
	ext.mu.Unlock()
}

func (m *MobileApp) mobPluginEnabled(pluginID string) bool {
	if m == nil || m.store == nil {
		return state.DefaultPluginEnabled(pluginID)
	}
	return m.store.IsPluginEnabled(pluginID)
}

func (m *MobileApp) renderPluginDisabledGate(p theme.Palette, key, title, desc string, showBack bool) {
	ui.ScrollView().
		Key("mob-plugin-disabled-"+key).
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(20, 14, 28, 14), s.Gap(12)).Children(func() {
				ui.Column().
					Style(s.Width(s.Percent(100)), s.Padding(22, 16), s.Gap(10), s.Radius(16), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center)).
					Children(func() {
						mobSVGIcon("puzzle", 26, p.Muted)
						ui.Text(title).Style(s.FontSize(15), s.FontWeight(700), s.TextColor(p.Ink))
						ui.Text(desc).Style(s.FontSize(12.5), s.LineHeight(1.48), s.TextColor(p.Muted))
						ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8), s.Margin(6, 0, 0, 0)).Children(func() {
							openBtn := ui.Row().
								Key("mob-plugin-gate-open-"+key).
								Style(s.Grow(1), s.Height(42), s.Radius(11), s.Background(p.Orange), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
								Label("前往功能与插件启用")
							openBtn.Children(func() {
								mobSVGIcon("puzzle", 14, s.Hex("#FFFFFF"))
								ui.Text("前往功能与插件").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
							})
							openBtn.OnClick(func() {
								m.triggerHaptic()
								m.activeSessionSheet = "plugins"
								m.loadMobilePluginsAsync()
								m.notifySheet()
							})
							if showBack {
								backBtn := ui.Row().
									Key("mob-plugin-gate-back-"+key).
									Style(s.Height(42), s.Padding(0, 14), s.Radius(11), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
									Label("返回更多")
								backBtn.Children(func() {
									ui.Text("返回").Style(s.FontSize(13), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
								})
								backBtn.OnClick(func() {
									m.moreSubPage = ""
									m.triggerHaptic()
									m.notifyUI()
								})
							}
						})
					})
			})
		})
}

func mobErrorRetryBanner(p theme.Palette, key, msg string, onRetry func()) {
	ui.Row().
		Key(key).
		Style(s.Width(s.Percent(100)), s.Padding(10, 12), s.Gap(8), s.Radius(12), s.Background(p.RedSoft), s.BorderWidth(1), s.BorderColor(p.Red), s.Align(s.Center)).
		Children(func() {
			mobSVGIcon("alert-triangle", 15, p.Red)
			ui.Text(msg).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(p.Red), s.Grow(1), s.MinWidth(0))
			if onRetry != nil {
				retryBtn := ui.Row().
					Key(key+"-retry").
					Style(s.Height(34), s.Padding(0, 11), s.Radius(8), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Red), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
					Label("重试")
				retryBtn.Children(func() {
					ui.Text("重试").Style(s.FontSize(12), s.FontWeight(680), s.TextColor(p.Red), s.SingleLine(true))
				})
				retryBtn.OnClick(onRetry)
			}
		})
}

// =============================================================================
// 1. Noosphere Tab (识海)
// =============================================================================

func (m *MobileApp) renderNoosphereTab() {
	c := ui.Current()
	ui.Dynamic(func() {
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.NoosphereSig().Get()
			_ = m.store.SessionsSig().Get()
			_ = m.store.PluginsSig().Get()
			_ = m.store.DarkSig().Get()
		}
		if c != nil {
			_ = c.SafeArea().Get()
		}
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()
		if !m.mobPluginEnabled("workspace-noosphere") {
			m.renderPluginDisabledGate(p, "noosphere", "识海模块已停用", "在「功能与插件」中启用「识海」后，即可查看跨域记忆、核心准则与任务预审。", false)
			return
		}
		m.renderNoosphereTabBody(p, &snap)
	})
}

func (m *MobileApp) renderNoosphereTabBody(p theme.Palette, snap *mobileSnap) {
	ext := m.wsExt()
	realms := m.collectMobileRealms(snap)
	avatarEnabled := m.mobPluginEnabled("workspace-noosphere") && m.mobPluginEnabled("workspace-noosphere-avatar")

	ext.mu.RLock()
	nooLoading := ext.nooLoading
	nooErr := ext.nooErr
	captureOpen := ext.nooCaptureOpen
	captureKind := ext.nooCaptureKind
	captureBusy := ext.nooCaptureBusy
	pfBusy := make(map[string]string, len(ext.pfBusy))
	for k, v := range ext.pfBusy {
		pfBusy[k] = v
	}
	pfErrs := make(map[string]string, len(ext.pfErrs))
	for k, v := range ext.pfErrs {
		pfErrs[k] = v
	}
	propBusy := make(map[string]bool, len(ext.propBusy))
	for k, v := range ext.propBusy {
		propBusy[k] = v
	}
	ext.mu.RUnlock()

	if snap.NoosphereOverview == nil && !nooLoading && nooErr == "" && m.Client() != nil {
		m.refreshNoosphereOverviewAsync(m.noosphereRealmID)
		nooLoading = true
	}

	memCount := snap.NoosphereGlance.MemoryCount
	prinCount := snap.NoosphereGlance.PrincipleCount
	pendingCount := snap.NoosphereGlance.PendingCount
	identityName := "星序数字分身"
	identityTagline := "跨域记忆沉淀、准则校验与任务预审"
	syncPct := 0.0

	var proposals []api.NoosphereProposal
	var preflights []api.NoospherePreFlightPack
	var principles []api.NoospherePrinciple

	if ov := snap.NoosphereOverview; ov != nil {
		if ov.Stats.MemoryCount > 0 || memCount == 0 {
			memCount = max(ov.Stats.MemoryCount, len(ov.Memories))
		}
		if ov.Stats.PrincipleCount > 0 || prinCount == 0 {
			prinCount = max(ov.Stats.PrincipleCount, len(ov.Principles))
		}
		if ov.Identity.Name != "" {
			identityName = ov.Identity.Name
		}
		if ov.Identity.Tagline != "" {
			identityTagline = ov.Identity.Tagline
		}
		syncPct = ov.Stats.SyncScore
		if syncPct > 0 && syncPct <= 1.0 {
			syncPct *= 100
		}

		for _, pr := range ov.Proposals {
			if pr.Status != "" && pr.Status != "pending" {
				continue
			}
			if m.noosphereRealmID != "" && pr.RealmID != "" && pr.RealmID != m.noosphereRealmID {
				continue
			}
			proposals = append(proposals, pr)
		}
		for _, pf := range ov.PreFlightPacks {
			execFailed := strings.EqualFold(pf.ExecutionStatus, "failed") || strings.TrimSpace(pf.ExecutionError) != "" || pfErrs[pf.ID] != ""
			if pf.Status != "" && pf.Status != "pending" && !execFailed {
				continue
			}
			if m.noosphereRealmID != "" && pf.RealmID != "" && pf.RealmID != m.noosphereRealmID {
				continue
			}
			preflights = append(preflights, pf)
		}
		for _, pr := range ov.Principles {
			if m.noosphereRealmID != "" && pr.RealmID != "" && pr.RealmID != m.noosphereRealmID {
				continue
			}
			principles = append(principles, pr)
		}
		pendingCount = len(proposals) + len(preflights)
		if pendingCount == 0 && ov.Stats.PendingCount > 0 && m.noosphereRealmID == "" {
			pendingCount = ov.Stats.PendingCount
		}
	}

	ui.ScrollView().
		Key("mob-noosphere-scroll").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().
				Style(s.Width(s.Percent(100)), s.Padding(10, 14, 24, 14), s.Gap(10)).
				Children(func() {
					// Horizontal Realm pill selector + Quick Capture + Refresh button
					ui.Row().Style(s.Width(s.Percent(100)), s.Gap(7), s.Align(s.Center)).Children(func() {
						ui.ScrollView().
							Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Gap(8)).
							Key("mob-noosphere-realms").
							Scrollbars(false).
							Children(func() {
								renderRealmPill := func(id, label string) {
									active := m.noosphereRealmID == id
									bg := p.CardBg
									border := p.Border
									fg := p.Ink
									if active {
										bg = p.Orange
										border = p.Orange
										fg = s.Hex("#FFFFFF")
									}
									pill := ui.Row().
										Key("mob-realm-"+mobNonEmpty(id, "all")).
										Style(s.Height(36), s.Padding(0, 14), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
										Label("领域 " + label)
									pill.Children(func() {
										ui.Text(label).Style(s.FontSize(13), s.FontWeight(650), s.TextColor(fg), s.SingleLine(true))
									})
									pill.OnClick(func() {
										if active {
											return
										}
										m.noosphereRealmID = id
										m.triggerHaptic()
										m.refreshNoosphereOverviewAsync(id)
										m.notifyUI()
									})
								}

								renderRealmPill("", "全部")
								for _, rm := range realms {
									renderRealmPill(rm.ID, rm.Name)
								}
							})

						capBg, capFg, capBd := p.CardBg, p.Ink, p.BorderStrong
						if captureOpen {
							capBg, capFg, capBd = p.OrangeSoft, p.Orange, p.Orange
						}
						capBtn := ui.Row().
							Key("mob-noo-capture-toggle").
							Style(s.Height(36), s.Padding(0, 10), s.Radius(10), s.Background(capBg), s.BorderWidth(1), s.BorderColor(capBd), s.Align(s.Center), s.Gap(4), s.Cursor(s.CursorPointer), s.NoShrink(true)).
							Label("快捷记录")
						capBtn.Children(func() {
							mobSVGIcon("plus", 13.5, p.Orange)
							ui.Text("记录").Style(s.FontSize(12), s.FontWeight(650), s.TextColor(capFg), s.SingleLine(true))
						})
						capBtn.OnClick(func() {
							ext.mu.Lock()
							ext.nooCaptureOpen = !ext.nooCaptureOpen
							ext.mu.Unlock()
							m.triggerHaptic()
							m.notifyUI()
						})

						refBtn := ui.Row().
							Key("mob-noo-refresh").
							Style(s.Width(36), s.Height(36), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
							Label("刷新识海")
						refBtn.Children(func() {
							if nooLoading {
								theme.LiveSpinner(p, 14)
							} else {
								mobSVGIcon("refresh", 14.5, p.Orange)
							}
						})
						refBtn.OnClick(func() {
							m.triggerHaptic()
							m.refreshNoosphereOverviewAsync(m.noosphereRealmID)
						})
					})

					if nooErr != "" {
						mobErrorRetryBanner(p, "mob-noo-err", nooErr, func() {
							m.triggerHaptic()
							m.refreshNoosphereOverviewAsync(m.noosphereRealmID)
						})
					}

					// 识海脉搏卡片 (Pulse Hero Card + CTAs + Quick Capture toggle)
					ui.Column().
						Key("mob-noosphere-pulse-card").
						Style(s.Width(s.Percent(100)), s.Padding(12, 13), s.Gap(8), s.Radius(16), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 16, Spread: -4, Color: s.RGBA(0, 0, 0, 0.08)})).
						Children(func() {
							ui.Row().Style(s.Width(s.Percent(100)), s.Gap(10), s.Align(s.Center)).Children(func() {
								mobSkeuoIcon("noosphere", "noosphere", 28, p.Violet)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
									ui.Text(identityName).Style(s.FontSize(15), s.FontWeight(700), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
									ui.Textf("记忆 %d · 准则 %d · 待确认 %d", memCount, prinCount, pendingCount).
										Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true))
								})
								if syncPct > 0 {
									mobBadge(fmt.Sprintf("同步 %.0f%%", syncPct), p.Violet, p.VioletSoft)
								}
							})

							if strings.TrimSpace(identityTagline) != "" {
								ui.Text(identityTagline).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(p.Muted))
							}

							// Precision Braun metric strip: 记忆 N · 准则 M · 待确认 K
							ui.Row().
								Style(s.Width(s.Percent(100)), s.Padding(7, 8), s.Radius(11), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border), s.Gap(6)).
								Children(func() {
									metricCell := func(label string, val int, accent s.Color) {
										ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Gap(1)).Children(func() {
											ui.Textf("%d", val).
												Style(s.Font("monospace"), s.FontSize(16.5), s.FontWeight(750), s.TextColor(accent), s.SingleLine(true))
											ui.Text(label).
												Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(p.Muted), s.SingleLine(true))
										})
									}
									metricCell("记忆", memCount, p.Ink)
									ui.Box().Style(s.Width(1), s.Height(24), s.Background(p.Border))
									metricCell("准则", prinCount, p.Violet)
									ui.Box().Style(s.Width(1), s.Height(24), s.Background(p.Border))
									pendCol := p.Emerald
									if pendingCount > 0 {
										pendCol = p.Orange
									}
									metricCell("待确认", pendingCount, pendCol)
								})

							// Prominent 44pt CTAs: 进入识海对话 + (optional) 识海化身 + 快捷记录
							ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
								cta := ui.Row().
									Key("mob-enter-noosphere-chat").
									Style(
										s.Grow(1),
										s.Height(44),
										s.Radius(12),
										s.Background(p.Orange),
										s.Pressed(s.Background(p.Orange.Alpha(0.86))),
										s.Justify(s.Center),
										s.Align(s.Center),
										s.Gap(6),
										s.Cursor(s.CursorPointer),
									).
									Label("进入识海对话")
								cta.Children(func() {
									mobSVGIcon("sparkles", 15, s.Hex("#FFFFFF"))
									ui.Text("进入识海对话").
										Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
								cta.OnClick(func() {
									m.triggerHaptic()
									m.openNoosphereChat(m.noosphereRealmID)
								})

								if avatarEnabled {
									avBtn := ui.Row().
										Key("mob-enter-noosphere-avatar").
										Style(
											s.Width(108),
											s.Height(44),
											s.Radius(12),
											s.Background(p.VioletSoft),
											s.BorderWidth(1),
											s.BorderColor(p.Violet.Alpha(0.55)),
											s.Hover(s.BorderWidth(1), s.BorderColor(p.Violet)),
											s.Pressed(s.BorderWidth(1), s.BorderColor(p.Violet)),
											s.Justify(s.Center),
											s.Align(s.Center),
											s.Gap(5),
											s.Cursor(s.CursorPointer),
											s.NoShrink(true),
										).
										Label("识海化身")
									avBtn.Children(func() {
										ui.Box().
											Style(s.Width(13), s.Height(13), s.Radius(7), s.Background(p.Violet.Alpha(0.20)), s.BorderWidth(1.2), s.BorderColor(p.Violet), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
											Children(func() {
												ui.Box().Style(s.Width(5), s.Height(5), s.Radius(3), s.Background(p.Violet))
											})
										ui.Text("识海化身").
											Style(s.FontSize(13), s.FontWeight(700), s.TextColor(p.Violet), s.SingleLine(true))
									})
									avBtn.OnClick(func() {
										m.openNoosphereAvatar(m.noosphereRealmID)
									})
								}
							})
						})

					// Inline Quick Capture Card
					if captureOpen {
						m.renderNoosphereQuickCaptureCard(p, ext, captureKind, captureBusy)
					}

					if snap.NoosphereOverview == nil && nooLoading {
						ui.Row().Style(s.Width(s.Percent(100)), s.Padding(20), s.Justify(s.Center), s.Align(s.Center), s.Gap(8)).Children(func() {
							theme.LiveSpinner(p, 16)
							ui.Text("正在同步识海记忆与待决预审…").Style(s.FontSize(13), s.TextColor(p.Muted))
						})
					}

					// Pending assimilation proposals (quick 1-tap triage above the fold)
					if len(proposals) > 0 {
						mobSectionTitle(p, "待确认同化提案", fmt.Sprintf("%d 项", len(proposals)))
						for _, pr := range proposals {
							m.renderMobileProposalCard(p, pr, propBusy[pr.ID])
						}
					}

					// Pending PreFlight packs
					if len(preflights) > 0 {
						mobSectionTitle(p, "待决任务预审", fmt.Sprintf("%d 项", len(preflights)))
						for _, pf := range preflights {
							m.renderMobilePreFlightCard(p, pf, pfBusy[pf.ID], pfErrs[pf.ID])
						}
					}

					if len(preflights) == 0 && len(proposals) == 0 && !(snap.NoosphereOverview == nil && nooLoading) && nooErr == "" {
						ui.Column().
							Style(s.Width(s.Percent(100)), s.Padding(18, 14), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Gap(6)).
							Children(func() {
								mobSVGIcon("check-circle", 22, p.Emerald)
								ui.Text("当前领域暂无待确认提案").Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(p.Ink))
								ui.Text("新会话与会议中的高价值决策会自动沉淀至此。").Style(s.FontSize(12), s.TextColor(p.Muted))
							})
					}

					// Active Principles preview (up to 5)
					if len(principles) > 0 {
						mobSectionTitle(p, "生效核心准则", fmt.Sprintf("%d 条", len(principles)))
						limit := min(5, len(principles))
						for _, pr := range principles[:limit] {
							pr := pr
							ui.Column().
								Key("mob-prin-"+pr.ID).
								Style(s.Width(s.Percent(100)), s.Padding(12, 14), s.Gap(5), s.Radius(12), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).
								Children(func() {
									ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center)).Children(func() {
										badgeLabel := "准则"
										badgeFg, badgeBg := p.Violet, p.VioletSoft
										if strings.EqualFold(pr.Category, "redline") {
											badgeLabel = "红线"
											badgeFg, badgeBg = p.Red, p.RedSoft
										}
										mobBadge(badgeLabel, badgeFg, badgeBg)
										ui.Text(pr.Title).Style(s.FontSize(13), s.FontWeight(650), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0))
									})
									if stmt := strings.TrimSpace(mobNonEmpty(pr.Statement, pr.Content)); stmt != "" {
										ui.Text(stmt).Style(s.FontSize(12), s.LineHeight(1.48), s.TextColor(p.Muted))
									}
								})
						}
					}
				})
		})
}

func (m *MobileApp) renderNoosphereQuickCaptureCard(p theme.Palette, ext *mobWorkspaceExtraState, kind string, busy bool) {
	ui.Column().
		Key("mob-noo-capture-card").
		Style(s.Width(s.Percent(100)), s.Padding(12, 13), s.Gap(8), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1.2), s.BorderColor(p.Orange.Alpha(0.6))).
		Children(func() {
			ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Text("快捷记录").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(p.Ink))
				for _, opt := range []struct{ id, label string }{
					{"insight", "洞察"},
					{"decision", "决策"},
					{"experience", "经验"},
				} {
					opt := opt
					active := kind == opt.id
					bg, fg, bd := p.CardActive, p.Muted, p.Border
					if active {
						bg, fg, bd = p.OrangeSoft, p.Orange, p.Orange
					}
					chip := ui.Row().
						Key("mob-noo-cap-kind-"+opt.id).
						Style(s.Height(28), s.Padding(0, 10), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Align(s.Center), s.Cursor(s.CursorPointer)).
						Label("记录类型 " + opt.label)
					chip.Children(func() {
						ui.Text(opt.label).Style(s.FontSize(11.5), s.FontWeight(650), s.TextColor(fg), s.SingleLine(true))
					})
					chip.OnClick(func() {
						ext.mu.Lock()
						ext.nooCaptureKind = opt.id
						ext.mu.Unlock()
						m.notifyUI()
					})
				}
			})

			ui.Row().Style(s.Width(s.Percent(100)), s.Height(38), s.Padding(0, 10), s.Radius(9), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
				ui.TextInputBase(ext.nooCaptureTitleSig).
					Placeholder("标题（可选）").
					Key("mob-noo-cap-title").
					Style(s.Width(s.Percent(100)), s.FontSize(13), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
					FocusRing(false).
					Label("识海记录标题")
			})

			ui.Box().Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Radius(9), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
				ui.TextAreaBase(ext.nooCaptureBodySig).
					Placeholder("记下关键决策、偏好规则或经验要点…").
					Lines(2, 5).
					Key("mob-noo-cap-body").
					Style(s.Width(s.Percent(100)), s.FontSize(13), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
					FocusRing(false).
					Label("识海记录正文")
			})

			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
				saveBtn := ui.Row().
					Key("mob-noo-cap-submit").
					Style(s.Grow(1), s.Height(40), s.Radius(10), s.Background(p.Orange), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
					Disabled(busy).
					Label("存入识海")
				saveBtn.Children(func() {
					if busy {
						theme.LiveSpinner(p, 13)
						ui.Text("存入中…").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
					} else {
						mobSVGIcon("check", 14, s.Hex("#FFFFFF"))
						ui.Text("存入识海").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
					}
				})
				saveBtn.OnClick(func() {
					if !busy {
						m.submitMobileNoosphereCapture()
					}
				})
			})
		})
}

func (m *MobileApp) submitMobileNoosphereCapture() {
	ext := m.wsExt()
	title := strings.TrimSpace(ext.nooCaptureTitleSig.Peek())
	body := strings.TrimSpace(ext.nooCaptureBodySig.Peek())
	if body == "" {
		m.pushToast("请输入要记录的正文内容", state.ToastWarning)
		return
	}
	cl := m.Client()
	if cl == nil {
		m.pushToast("尚未连接服务端", state.ToastWarning)
		return
	}
	ext.mu.Lock()
	if ext.nooCaptureBusy {
		ext.mu.Unlock()
		return
	}
	ext.nooCaptureBusy = true
	kind := mobNonEmpty(ext.nooCaptureKind, "insight")
	ext.mu.Unlock()
	realmID := strings.TrimSpace(m.noosphereRealmID)
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := cl.CaptureNoosphereMemory(ctx, api.NoosphereCaptureRequest{
			RealmID: realmID,
			Kind:    kind,
			Title:   title,
			Content: body,
		})
		ext.mu.Lock()
		ext.nooCaptureBusy = false
		if err == nil {
			ext.nooCaptureOpen = false
		}
		ext.mu.Unlock()
		if err != nil {
			m.pushToast("写入识海失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		m.postUI(func() {
			ext.nooCaptureTitleSig.Set("")
			ext.nooCaptureBodySig.Set("")
		})
		m.pushToast("已快速记录至识海", state.ToastSuccess)
		m.refreshNoosphereOverviewAsync(realmID)
	}()
}

// collectMobileRealms returns real realms from backend overview/glance without fake fallback IDs.
func (m *MobileApp) collectMobileRealms(snap *mobileSnap) []api.NoosphereRealm {
	var src []api.NoosphereRealm
	if snap != nil && snap.NoosphereOverview != nil && len(snap.NoosphereOverview.Realms) > 0 {
		src = snap.NoosphereOverview.Realms
	} else if snap != nil && len(snap.NoosphereGlance.Realms) > 0 {
		src = snap.NoosphereGlance.Realms
	}
	if len(src) == 0 {
		return nil
	}
	out := make([]api.NoosphereRealm, 0, len(src))
	for _, rm := range src {
		if rm.Archived || strings.TrimSpace(rm.ID) == "" {
			continue
		}
		out = append(out, rm)
	}
	return out
}

func (m *MobileApp) renderMobileProposalCard(p theme.Palette, pr api.NoosphereProposal, busy bool) {
	ui.Column().
		Key("mob-prop-"+pr.ID).
		Style(s.Width(s.Percent(100)), s.Padding(13, 14), s.Gap(9), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong)).
		Children(func() {
			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center)).Children(func() {
				mobBadge(mobProposalKindLabel(pr.Kind), p.Violet, p.VioletSoft)
				if pr.Confidence > 0 {
					pct := pr.Confidence
					if pct <= 1.0 {
						pct *= 100
					}
					mobBadge(fmt.Sprintf("置信 %.0f%%", pct), p.Muted, p.WellBg)
				}
				ui.Spacer()
				if ts := mobFormatShortTime(pr.CreatedAt); ts != "" {
					ui.Text(ts).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.Subtle), s.SingleLine(true))
				}
			})

			title := mobNonEmpty(pr.Title, pr.Summary, "新记忆同化提案")
			ui.Text(title).Style(s.FontSize(14), s.FontWeight(680), s.TextColor(p.Ink))
			if pr.Summary != "" && pr.Summary != title {
				ui.Text(pr.Summary).Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(p.Muted))
			}

			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(10)).Children(func() {
				acceptBtn := ui.Row().
					Key("mob-prop-ok-"+pr.ID).
					Style(s.Grow(1), s.Height(44), s.Radius(11), s.Background(p.Emerald), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
					Disabled(busy).
					Label("同意入库")
				acceptBtn.Children(func() {
					mobSVGIcon("check", 15, s.Hex("#FFFFFF"))
					ui.Text("同意入库").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
				})
				acceptBtn.OnClick(func() {
					if !busy {
						m.resolveMobileProposal(pr.ID, "accept")
					}
				})

				skipBtn := ui.Row().
					Key("mob-prop-skip-"+pr.ID).
					Style(s.Grow(1), s.Height(44), s.Radius(11), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
					Disabled(busy).
					Label("略过")
				skipBtn.Children(func() {
					mobSVGIcon("x", 15, p.Muted)
					ui.Text("略过").Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(p.Muted), s.SingleLine(true))
				})
				skipBtn.OnClick(func() {
					if !busy {
						m.resolveMobileProposal(pr.ID, "dismiss")
					}
				})
			})
		})
}

func (m *MobileApp) renderMobilePreFlightCard(p theme.Palette, pf api.NoospherePreFlightPack, busyAction, cardErr string) {
	isHighRisk := len(pf.TriggeredRedlines) > 0 ||
		strings.EqualFold(strings.TrimSpace(pf.AutonomyLevel), "L3") ||
		strings.EqualFold(strings.TrimSpace(pf.RecommendedAction), "reject")
	accent := p.Orange
	if isHighRisk {
		accent = p.Red
	}
	busy := busyAction != ""
	execErrMsg := strings.TrimSpace(mobNonEmpty(cardErr, pf.ExecutionError))
	if execErrMsg == "" && strings.EqualFold(pf.ExecutionStatus, "failed") {
		execErrMsg = mobNonEmpty(pf.ExecutionDetail, "后端预审执行失败，请检查日志后重试")
	}

	ui.Column().
		Key("mob-pf-"+pf.ID).
		Style(s.Width(s.Percent(100)), s.Padding(12, 13), s.Gap(8), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1.5), s.BorderColor(accent)).
		Children(func() {
			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				mobBadge(mobNonEmpty(pf.AutonomyLevel, "L2")+" 预审", accent, accent.Alpha(0.14))
				if len(pf.TriggeredRedlines) > 0 {
					mobBadge(fmt.Sprintf("触发 %d 条红线", len(pf.TriggeredRedlines)), p.Red, p.RedSoft)
				}
				if pf.ProjectName != "" {
					mobBadge(pf.ProjectName, p.Muted, p.WellBg)
				}
				if strings.EqualFold(pf.ExecutionStatus, "failed") {
					mobBadge("执行失败", p.Red, p.RedSoft)
				}
			})

			ui.Text(mobNonEmpty(pf.Title, "高风险任务预审")).Style(s.FontSize(14), s.FontWeight(700), s.TextColor(p.Ink))
			if pf.Summary != "" {
				ui.Text(pf.Summary).Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(p.Muted))
			}

			if len(pf.TriggeredRedlines) > 0 {
				ui.Column().
					Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Gap(4), s.Radius(9), s.Background(p.RedSoft), s.BorderWidth(1), s.BorderColor(p.Red.Alpha(0.45))).
					Children(func() {
						ui.Text("命中红线告警").Style(s.FontSize(11.5), s.FontWeight(700), s.TextColor(p.Red))
						for _, rl := range pf.TriggeredRedlines {
							ui.Text("• "+rl).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(p.Red))
						}
					})
			}

			if pf.Recommendation != "" {
				ui.Row().
					Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Radius(9), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border)).
					Children(func() {
						ui.Text("识海建议："+pf.Recommendation).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(p.Ink))
					})
			}

			if execErrMsg != "" {
				ui.Row().
					Key("mob-pf-err-"+pf.ID).
					Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Gap(6), s.Radius(9), s.Background(p.RedSoft), s.BorderWidth(1), s.BorderColor(p.Red), s.Align(s.Center)).
					Children(func() {
						mobSVGIcon("alert-triangle", 14, p.Red)
						ui.Text("执行失败："+execErrMsg).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(p.Red), s.Grow(1), s.MinWidth(0))
					})
			}

			renderPFBtn := func(keySuffix, iconName, label, action string, bg, fg, border s.Color, grow bool) {
				attrs := []s.Attr{
					s.Height(42),
					s.Padding(0, 10),
					s.Radius(11),
					s.Background(bg),
					s.Justify(s.Center),
					s.Align(s.Center),
					s.Gap(5),
					s.Cursor(s.CursorPointer),
				}
				if grow {
					attrs = append(attrs, s.Grow(1))
				}
				if border.A > 0 {
					attrs = append(attrs, s.BorderWidth(1), s.BorderColor(border))
				}
				btn := ui.Row().
					Key("mob-pf-" + keySuffix + "-" + pf.ID).
					Style(attrs...).
					Disabled(busy).
					Label(label)
				btn.Children(func() {
					if busyAction == action {
						theme.LiveSpinner(p, 13)
					} else if iconName != "" {
						mobSVGIcon(iconName, 14, fg)
					}
					ui.Text(label).Style(s.FontSize(13), s.FontWeight(680), s.TextColor(fg), s.SingleLine(true))
				})
				btn.OnClick(func() {
					if !busy {
						m.actOnMobilePreFlight(pf, action)
					}
				})
			}

			if isHighRisk {
				// High-risk / redline pack: primary CTA is Reject, never glowing orange Approve.
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
					renderPFBtn("reject", "x", "退回 / 拒绝", "reject", p.Red, s.Hex("#FFFFFF"), s.Color{}, true)
					renderPFBtn("fix", "sparkles", "派发修复", "dispatch_fix", p.BlueSoft, p.Blue, p.Blue.Alpha(0.55), true)
				})
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
					renderPFBtn("ok", "alert-triangle", "强制放行", "approve", p.CardActive, p.Orange, p.Orange.Alpha(0.6), true)
					renderPFBtn("skip", "x", "忽略", "dismiss", p.CardActive, p.Muted, p.BorderStrong, true)
				})
			} else {
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
					renderPFBtn("ok", "check", "确认放行", "approve", p.Emerald, s.Hex("#FFFFFF"), s.Color{}, true)
					renderPFBtn("reject", "x", "退回 / 拒绝", "reject", p.RedSoft, p.Red, p.Red.Alpha(0.55), true)
				})
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
					renderPFBtn("fix", "sparkles", "派发修复", "dispatch_fix", p.CardActive, p.Blue, p.Blue.Alpha(0.45), true)
					renderPFBtn("skip", "x", "忽略", "dismiss", p.CardActive, p.Muted, p.BorderStrong, true)
				})
			}
		})
}

func (m *MobileApp) resolveMobileProposal(id, action string) {
	ext := m.wsExt()
	ext.mu.Lock()
	if ext.propBusy[id] {
		ext.mu.Unlock()
		return
	}
	ext.propBusy[id] = true
	ext.mu.Unlock()

	nextStatus := "dismissed"
	toastMsg := "已略过该提案"
	if action == "accept" {
		nextStatus = "accepted"
		toastMsg = "已同意入库至识海"
	}

	var prevStatus string
	var prevOvPending, prevOvProposals, prevOvMem, prevGlancePending, prevGlanceMem int
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			prevGlancePending = st.Noosphere.Glance.PendingCount
			prevGlanceMem = st.Noosphere.Glance.MemoryCount
			if st.Noosphere.Overview != nil {
				ovCopy := *st.Noosphere.Overview
				prevOvPending = ovCopy.Stats.PendingCount
				prevOvProposals = ovCopy.Stats.PendingProposals
				prevOvMem = ovCopy.Stats.MemoryCount
				props := append([]api.NoosphereProposal(nil), ovCopy.Proposals...)
				for i := range props {
					if props[i].ID == id {
						prevStatus = props[i].Status
						props[i].Status = nextStatus
					}
				}
				ovCopy.Proposals = props
				if ovCopy.Stats.PendingCount > 0 {
					ovCopy.Stats.PendingCount--
				}
				if ovCopy.Stats.PendingProposals > 0 {
					ovCopy.Stats.PendingProposals--
				}
				if action == "accept" {
					ovCopy.Stats.MemoryCount++
				}
				st.Noosphere.Overview = &ovCopy
			}
			if st.Noosphere.Glance.PendingCount > 0 {
				st.Noosphere.Glance.PendingCount--
			}
			if action == "accept" {
				st.Noosphere.Glance.MemoryCount++
			}
		})
	}
	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		ext.mu.Lock()
		delete(ext.propBusy, id)
		ext.mu.Unlock()
		m.pushToast(toastMsg, state.ToastSuccess)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := cl.ResolveNoosphereProposal(ctx, id, action, nil)
		ext.mu.Lock()
		delete(ext.propBusy, id)
		ext.mu.Unlock()
		if err != nil {
			// Full rollback on RPC failure.
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					if st.Noosphere.Overview != nil {
						ovCopy := *st.Noosphere.Overview
						props := append([]api.NoosphereProposal(nil), ovCopy.Proposals...)
						for i := range props {
							if props[i].ID == id {
								props[i].Status = prevStatus
							}
						}
						ovCopy.Proposals = props
						ovCopy.Stats.PendingCount = prevOvPending
						ovCopy.Stats.PendingProposals = prevOvProposals
						ovCopy.Stats.MemoryCount = prevOvMem
						st.Noosphere.Overview = &ovCopy
					}
					st.Noosphere.Glance.PendingCount = prevGlancePending
					st.Noosphere.Glance.MemoryCount = prevGlanceMem
				})
			}
			m.pushToast("提案操作失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		m.pushToast(toastMsg, state.ToastSuccess)
		m.notifyUI()
	}()
}

func (m *MobileApp) actOnMobilePreFlight(pf api.NoospherePreFlightPack, action string) {
	ext := m.wsExt()
	ext.mu.Lock()
	if ext.pfBusy[pf.ID] != "" {
		ext.mu.Unlock()
		return
	}
	ext.pfBusy[pf.ID] = action
	delete(ext.pfErrs, pf.ID)
	ext.mu.Unlock()

	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		ext.mu.Lock()
		delete(ext.pfBusy, pf.ID)
		ext.pfErrs[pf.ID] = "尚未连接服务端"
		ext.mu.Unlock()
		m.pushToast("预审操作失败：尚未连接服务端", state.ToastError)
		m.notifyUI()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		res, err := cl.ActOnNoospherePreFlight(ctx, pf.ID, api.NoospherePreFlightActRequest{Action: action})

		ext.mu.Lock()
		delete(ext.pfBusy, pf.ID)
		if err != nil {
			ext.pfErrs[pf.ID] = err.Error()
			ext.mu.Unlock()
			m.pushToast("预审操作失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}

		// Explicitly check backend execution failure (HTTP 200 with execution_ok=false / execution_status="failed").
		execFailed := strings.EqualFold(strings.TrimSpace(res.ExecutionStatus), "failed") || strings.TrimSpace(res.ExecutionError) != ""
		if execFailed {
			errText := strings.TrimSpace(mobNonEmpty(res.ExecutionError, res.ExecutionDetail, "外部工具执行失败"))
			ext.pfErrs[pf.ID] = errText
			ext.mu.Unlock()
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					if st.Noosphere.Overview != nil {
						ovCopy := *st.Noosphere.Overview
						packs := append([]api.NoospherePreFlightPack(nil), ovCopy.PreFlightPacks...)
						for i := range packs {
							if packs[i].ID == pf.ID {
								packs[i].ExecutionStatus = "failed"
								packs[i].ExecutionError = errText
								if res.ExecutionDetail != "" {
									packs[i].ExecutionDetail = res.ExecutionDetail
								}
								// Keep status pending so user can retry or reject.
								packs[i].Status = "pending"
							}
						}
						ovCopy.PreFlightPacks = packs
						st.Noosphere.Overview = &ovCopy
					}
				})
			}
			m.pushToast("预审执行失败："+errText, state.ToastError)
			m.notifyUI()
			return
		}
		delete(ext.pfErrs, pf.ID)
		ext.mu.Unlock()

		resolvedStatus := strings.TrimSpace(res.Status)
		if resolvedStatus == "" || resolvedStatus == "pending" {
			switch action {
			case "approve":
				resolvedStatus = "approved"
			case "reject":
				resolvedStatus = "rejected"
			case "dispatch_fix":
				resolvedStatus = "dispatched"
			default:
				resolvedStatus = "dismissed"
			}
		}

		if m.store != nil {
			m.store.Update(func(st *state.State) {
				if st.Noosphere.Overview != nil {
					ovCopy := *st.Noosphere.Overview
					packs := append([]api.NoospherePreFlightPack(nil), ovCopy.PreFlightPacks...)
					for i := range packs {
						if packs[i].ID == pf.ID {
							if res.ID != "" {
								packs[i] = res
							}
							packs[i].Status = resolvedStatus
						}
					}
					ovCopy.PreFlightPacks = packs
					if ovCopy.Stats.PendingPreFlightCount > 0 {
						ovCopy.Stats.PendingPreFlightCount--
					}
					if ovCopy.Stats.PendingCount > 0 {
						ovCopy.Stats.PendingCount--
					}
					st.Noosphere.Overview = &ovCopy
				}
				if st.Noosphere.Glance.PendingCount > 0 {
					st.Noosphere.Glance.PendingCount--
				}
			})
		}

		toastMsg := "已忽略该预审项"
		switch action {
		case "approve":
			toastMsg = "已确认放行该预审任务"
		case "reject":
			toastMsg = "已退回并拒绝该预审任务"
		case "dispatch_fix":
			toastMsg = "已派发修复任务"
		}
		m.pushToast(toastMsg, state.ToastSuccess)
		m.notifyUI()
	}()
}

func (m *MobileApp) refreshNoosphereOverviewAsync(realmID string) {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	ext.nooReqSeq++
	seq := ext.nooReqSeq
	ext.nooLoading = true
	ext.nooErr = ""
	ext.mu.Unlock()

	go func(reqID uint64, targetRealm string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		ov, err := cl.GetNoosphereOverview(ctx, targetRealm)

		ext.mu.Lock()
		if ext.nooReqSeq != reqID {
			ext.mu.Unlock()
			return
		}
		ext.nooLoading = false
		if err != nil {
			ext.nooErr = "加载识海概览失败：" + err.Error()
			ext.mu.Unlock()
			m.notifyUI()
			return
		}
		ext.nooErr = ""
		ext.mu.Unlock()

		if m.store != nil {
			cp := ov
			m.store.Update(func(st *state.State) {
				st.Noosphere.Overview = &cp
				st.Noosphere.ActiveRealmID = targetRealm
				st.Noosphere.Glance.MemoryCount = max(ov.Stats.MemoryCount, len(ov.Memories))
				st.Noosphere.Glance.PrincipleCount = max(ov.Stats.PrincipleCount, len(ov.Principles))
				st.Noosphere.Glance.PendingCount = ov.Stats.PendingCount
				if len(ov.Realms) > 0 {
					st.Noosphere.Glance.Realms = ov.Realms
				}
			})
		}
		m.notifyUI()
	}(seq, realmID)
}

func mobProposalKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "principle", "principle_reinforce", "boundary", "redline":
		return "准则提案"
	case "relation", "new_relation", "project_link":
		return "关系脉络"
	default:
		return "记忆提案"
	}
}

// =============================================================================
// 2. Inbox Tab (行动收件箱：待办增改删 + 会议行动项 + 内联审批/问答)
// =============================================================================

func (m *MobileApp) renderInboxTab() {
	c := ui.Current()
	if m.todoDraftSig == nil {
		m.todoDraftSig = ui.NewSignal("").OwnedWrite()
	}

	ui.Column().
		Key("mob-inbox-tab").
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(func() s.Color { return m.currentPalette().CanvasBg }),
			s.MinHeight(0),
		).
		Children(func() {
			// Quick-add todo bar (+ 添加待办事项… + 添加 + 刷新) — STABLE region so TextInput never loses focus
			ui.Row().
				Key("mob-todo-quickadd").
				Style(s.Width(s.Percent(100)), s.Padding(10, 14, 6, 14), s.Gap(8), s.Align(s.Center), s.NoShrink(true)).
				Children(func() {
					ui.Row().
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.Height(44),
							s.Padding(0, 12),
							s.Radius(12),
							s.Background(func() s.Color { return m.currentPalette().CardBg }),
							s.BorderWidth(1),
							s.BorderColor(func() s.Color { return m.currentPalette().BorderStrong }),
							s.Align(s.Center),
						).
						Children(func() {
							ui.TextInputBase(m.todoDraftSig).
								Placeholder("+ 添加待办事项…").
								OnSubmit(func() {
									if strings.TrimSpace(m.todoDraftSig.Peek()) != "" {
										m.submitQuickTodo()
									}
								}).
								Key("mob-todo-input").
								Style(
									s.Width(s.Percent(100)),
									s.FontSize(14),
									s.TextColor(func() s.Color { return m.currentPalette().Ink }),
									s.PlaceholderColor(func() s.Color { return m.currentPalette().Subtle }),
								).
								FocusRing(false).
								Label("新待办输入框")
						})

					canAdd := ui.NewMemo(func() bool {
						return strings.TrimSpace(m.todoDraftSig.Get()) != ""
					})
					addBtn := ui.Row().
						Key("mob-todo-add-btn").
						Style(
							s.Height(44),
							s.Padding(0, 14),
							s.Radius(12),
							s.Background(func() s.Color {
								p := m.currentPalette()
								if canAdd.Get() {
									return p.Orange
								}
								return p.SubmitDisabled
							}),
							s.Justify(s.Center),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.NoShrink(true),
						).
						Label("添加")
					addBtn.Children(func() {
						ui.Text("添加").Style(
							s.FontSize(13.5),
							s.FontWeight(700),
							s.TextColor(func() s.Color {
								if canAdd.Get() {
									return s.Hex("#FFFFFF")
								}
								return m.currentPalette().Subtle
							}),
							s.SingleLine(true),
						)
					})
					addBtn.OnClick(func() {
						if strings.TrimSpace(m.todoDraftSig.Peek()) != "" {
							m.submitQuickTodo()
						}
					})

					refBtn := ui.Row().
						Key("mob-inbox-refresh").
						Style(
							s.Width(40),
							s.Height(44),
							s.Radius(12),
							s.Background(func() s.Color { return m.currentPalette().CardBg }),
							s.BorderWidth(1),
							s.BorderColor(func() s.Color { return m.currentPalette().BorderStrong }),
							s.Justify(s.Center),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.NoShrink(true),
						).
						Label("刷新收件箱")
					refBtn.Children(func() {
						if svg := theme.Icon("refresh"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(15), s.TextColor(func() s.Color { return m.currentPalette().Orange }))
						}
					})
					refBtn.OnClick(func() {
						m.triggerHaptic()
						m.loadMobileInboxAsync()
					})
				})

			// Filter bar + scrollable cards list (reactive subtree)
			ui.Dynamic(func() {
				m.uiRev.Track()
				if m.store != nil {
					_ = m.store.ApprovalsSig().Get()
					_ = m.store.SessionsSig().Get()
					_ = m.store.PluginsSig().Get()
					_ = m.store.DarkSig().Get()
				}
				if c != nil {
					_ = c.SafeArea().Get()
				}
				snap, _ := m.captureSnapshot()
				p := m.currentPalette()
				m.renderInboxDynamicContent(p, &snap)
			})
		})
}

func (m *MobileApp) renderInboxDynamicContent(p theme.Palette, snap *mobileSnap) {
	ext := m.wsExt()
	m.syncWorkspaceExtClient(ext)
	meetingsEnabled := m.mobPluginEnabled("workspace-meetings")
	if m.inboxFilter == "" || (!meetingsEnabled && m.inboxFilter == "meetings") {
		m.inboxFilter = "all"
	}

	m.mu.RLock()
	loaded := m.inboxLoaded
	loading := m.inboxLoading
	errMsg := m.inboxErr
	todos := append([]api.OfficeTodoItem(nil), m.todos...)
	meetActions := append([]api.MeetingActionItem(nil), m.meetActions...)
	m.mu.RUnlock()

	ext.mu.RLock()
	attempted := ext.inboxAttempted
	doneExpanded := ext.todoDoneExpanded
	editID := ext.todoEditID
	editPrio := ext.todoEditPriority
	editBusy := ext.todoEditBusy
	delConfirmID := ext.todoDeleteConfirmID
	ext.mu.RUnlock()

	if !loaded && !loading && !attempted && m.Client() != nil {
		m.loadMobileInboxAsync()
		loading = true
	}

	var pendingApprovals []api.Approval
	for _, ap := range snap.Approvals {
		if ap.State == "" || ap.State == "pending" {
			pendingApprovals = append(pendingApprovals, ap)
		}
	}
	var openTodoItems, doneTodoItems []api.OfficeTodoItem
	for _, td := range todos {
		if td.Status == "done" {
			doneTodoItems = append(doneTodoItems, td)
		} else {
			openTodoItems = append(openTodoItems, td)
		}
	}
	openMeetActions := 0
	if meetingsEnabled {
		for _, ma := range meetActions {
			if ma.Status != "done" {
				openMeetActions++
			}
		}
	} else {
		meetActions = nil
	}

	// Horizontal filter chips
	ui.ScrollView().
		Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Percent(100)), s.Padding(4, 14, 8, 14), s.Gap(8), s.NoShrink(true)).
		Key("mob-inbox-filters").
		Scrollbars(false).
		Children(func() {
			type inboxFilterItem struct {
				id    string
				label string
				count int
			}
			filters := []inboxFilterItem{
				{"all", "全部", len(pendingApprovals) + len(openTodoItems) + openMeetActions},
				{"approvals", "待审批", len(pendingApprovals)},
				{"personal", "个人待办", len(openTodoItems)},
			}
			if meetingsEnabled {
				filters = append(filters, inboxFilterItem{"meetings", "会议行动项", openMeetActions})
			}
			for _, f := range filters {
				f := f
				active := m.inboxFilter == f.id
				bg := p.CardBg
				border := p.Border
				fg := p.Ink
				if active {
					bg = p.Orange
					border = p.Orange
					fg = s.Hex("#FFFFFF")
				}
				chip := ui.Row().
					Key("mob-inbox-f-"+f.id).
					Style(s.Height(34), s.Padding(0, 12), s.Gap(5), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
					Label(f.label)
				chip.Children(func() {
					ui.Text(f.label).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(fg), s.SingleLine(true))
					if f.count > 0 {
						cntBg := p.WellBg
						cntFg := p.Muted
						if active {
							cntBg = s.RGBA(255, 255, 255, 0.22)
							cntFg = s.Hex("#FFFFFF")
						}
						ui.Box().Style(s.Padding(1, 5), s.Radius(99), s.Background(cntBg)).Children(func() {
							ui.Textf("%d", f.count).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(700), s.TextColor(cntFg), s.SingleLine(true))
						})
					}
				})
				chip.OnClick(func() {
					m.inboxFilter = f.id
					m.triggerHaptic()
					m.notifyUI()
				})
			}
		})

	// Scrollable cards list
	ui.ScrollView().
		Key("mob-inbox-list").
		Style(s.Grow(1), s.Width(s.Percent(100)), s.MinHeight(0)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(4, 14, 24, 14), s.Gap(10)).Children(func() {
				if errMsg != "" {
					mobErrorRetryBanner(p, "mob-inbox-err", errMsg, func() {
						m.triggerHaptic()
						m.loadMobileInboxAsync()
					})
				}
				if loading && !loaded {
					ui.Row().Style(s.Width(s.Percent(100)), s.Padding(16), s.Justify(s.Center), s.Align(s.Center), s.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 16)
						ui.Text("正在同步待办与行动项…").Style(s.FontSize(13), s.TextColor(p.Muted))
					})
				}

				shown := 0
				if (m.inboxFilter == "all" || m.inboxFilter == "approvals") && len(pendingApprovals) > 0 {
					mobSectionTitle(p, "待审批与问答", fmt.Sprintf("%d 项", len(pendingApprovals)))
					for _, ap := range pendingApprovals {
						m.renderInboxApprovalCard(p, snap, ap)
						shown++
					}
				}

				if (m.inboxFilter == "all" || m.inboxFilter == "personal") && len(todos) > 0 {
					mobSectionTitle(p, "个人待办", fmt.Sprintf("%d 项未完成", len(openTodoItems)))
					for _, td := range openTodoItems {
						m.renderMobileTodoCard(p, td, editID == td.ID, editPrio, editBusy, delConfirmID == td.ID)
						shown++
					}
					if len(doneTodoItems) > 0 {
						toggleDone := ui.Row().
							Key("mob-todo-done-toggle").
							Style(s.Width(s.Percent(100)), s.Height(36), s.Padding(0, 10), s.Radius(10), s.Background(p.WellBg), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
							Label("展开或折叠已完成待办")
						toggleDone.Children(func() {
							ic := "chevron-right"
							if doneExpanded {
								ic = "chevron-down"
							}
							mobSVGIcon(ic, 14, p.Muted)
							ui.Textf("已完成待办 (%d)", len(doneTodoItems)).Style(s.FontSize(12.5), s.FontWeight(620), s.TextColor(p.Muted))
						})
						toggleDone.OnClick(func() {
							ext.mu.Lock()
							ext.todoDoneExpanded = !ext.todoDoneExpanded
							ext.mu.Unlock()
							m.notifyUI()
						})
						if doneExpanded {
							for _, td := range doneTodoItems {
								m.renderMobileTodoCard(p, td, editID == td.ID, editPrio, editBusy, delConfirmID == td.ID)
								shown++
							}
						}
					}
				}

				if meetingsEnabled && (m.inboxFilter == "all" || m.inboxFilter == "meetings") && len(meetActions) > 0 {
					mobSectionTitle(p, "会议行动项", fmt.Sprintf("%d 项跟进", openMeetActions))
					for _, ma := range meetActions {
						m.renderMobileMeetingActionCard(p, ma)
						shown++
					}
				}

				if shown == 0 && !loading && errMsg == "" {
					ui.Column().
						Style(s.Width(s.Percent(100)), s.Padding(28, 16), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Gap(8)).
						Children(func() {
							mobSVGIcon("check-circle", 24, p.Emerald)
							ui.Text("全部清零，节奏清晰").Style(s.FontSize(14.5), s.FontWeight(700), s.TextColor(p.Ink))
							ui.Text("可在顶部快速添加个人待办，或在会议纪要中自动汇入行动项。").Style(s.FontSize(12), s.TextColor(p.Muted))
						})
				}
			})
		})
}

func (m *MobileApp) lookupSessionTitle(agentID, sessionID string) string {
	if m.store == nil || sessionID == "" {
		return ""
	}
	var title string
	m.store.Read(func(st *state.State) {
		if agentID != "" {
			if sess, ok := st.Sessions[api.ScopeKey(agentID, sessionID)]; ok {
				title = mobNonEmpty(sess.Title, sess.ProjectName, sess.ID)
				return
			}
		}
		for _, sess := range st.Sessions {
			if sess.ID == sessionID {
				title = mobNonEmpty(sess.Title, sess.ProjectName, sess.ID)
				return
			}
		}
	})
	return title
}

func mobInboxIsUserInputApproval(ap api.Approval) bool {
	if ap.Data == nil {
		return false
	}
	method, _ := ap.Data["method"].(string)
	return method == "item/tool/requestUserInput"
}

func mobInboxParseUserInputQuestions(ap api.Approval) []mobUserInputQuestion {
	if ap.Data == nil {
		return nil
	}
	rawQs, ok := ap.Data["questions"].([]any)
	if !ok || len(rawQs) == 0 {
		return nil
	}
	out := make([]mobUserInputQuestion, 0, len(rawQs))
	for i, rq := range rawQs {
		qm, ok := rq.(map[string]any)
		if !ok {
			continue
		}
		id, _ := qm["id"].(string)
		if strings.TrimSpace(id) == "" {
			id = fmt.Sprintf("q-%d", i)
		}
		header, _ := qm["header"].(string)
		question, _ := qm["question"].(string)
		if strings.TrimSpace(question) == "" {
			question = header
		}
		isOther, _ := qm["isOther"].(bool)
		isSecret, _ := qm["isSecret"].(bool)
		q := mobUserInputQuestion{
			ID:       id,
			Header:   strings.TrimSpace(header),
			Question: strings.TrimSpace(question),
			IsOther:  isOther,
			IsSecret: isSecret,
		}
		if rawOpts, ok := qm["options"].([]any); ok {
			for _, ro := range rawOpts {
				om, ok := ro.(map[string]any)
				if !ok {
					continue
				}
				lbl, _ := om["label"].(string)
				desc, _ := om["description"].(string)
				if strings.TrimSpace(lbl) != "" {
					q.Options = append(q.Options, struct {
						Label       string
						Description string
					}{Label: strings.TrimSpace(lbl), Description: strings.TrimSpace(desc)})
				}
			}
		}
		out = append(out, q)
	}
	return out
}

func (m *MobileApp) inboxUserInputCustomSig(apID, qID string) *ui.Signal[string] {
	ext := m.wsExt()
	key := apID + "::" + qID
	ext.mu.Lock()
	defer ext.mu.Unlock()
	if sig, ok := ext.apUserCustomSigs[key]; ok && sig != nil {
		return sig
	}
	sig := ui.NewSignal("").OwnedWrite()
	ext.apUserCustomSigs[key] = sig
	return sig
}

func (m *MobileApp) renderInboxApprovalCard(p theme.Palette, snap *mobileSnap, ap api.Approval) {
	ext := m.wsExt()
	ext.mu.RLock()
	busy := ext.apBusy[ap.ID]
	errText := ext.apErr[ap.ID]
	choicesCopy := make(map[string]string)
	for k, v := range ext.apUserChoices[ap.ID] {
		choicesCopy[k] = v
	}
	ext.mu.RUnlock()

	sessTitle := m.lookupSessionTitle(ap.AgentID, ap.SessionID)
	isUserInput := mobInboxIsUserInputApproval(ap)
	questions := mobInboxParseUserInputQuestions(ap)

	borderCol := p.Orange
	badgeLabel := "待审批"
	badgeFg, badgeBg := p.Orange, p.OrangeSoft
	if isUserInput {
		borderCol = p.Blue
		badgeLabel = "等待回答"
		badgeFg, badgeBg = p.Blue, p.BlueSoft
	}

	ui.Column().
		Key("mob-inbox-ap-"+ap.ID).
		Style(s.Width(s.Percent(100)), s.Padding(12, 13), s.Gap(8), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1.5), s.BorderColor(borderCol)).
		Children(func() {
			// Header + source session jump badge
			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				mobBadge(badgeLabel, badgeFg, badgeBg)
				if ap.SessionID != "" {
					sessBtn := ui.Row().
						Key("mob-inbox-ap-sess-"+ap.ID).
						Style(s.Height(24), s.Padding(0, 8), s.Radius(99), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Gap(4), s.Cursor(s.CursorPointer)).
						Label("跳转来源会话 " + mobNonEmpty(sessTitle, ap.SessionID))
					sessBtn.Children(func() {
						ui.Text(mobNonEmpty(sessTitle, ap.SessionID)).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(170))
						mobSVGIcon("chevron-right", 11, p.Subtle)
					})
					sessBtn.OnClick(func() {
						m.triggerHaptic()
						m.SelectSession(ap.AgentID, ap.SessionID)
						m.SetTab(TabChat)
					})
				}
			})

			ui.Text(mobNonEmpty(ap.Title, "操作需要授权确认")).Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(p.Ink))

			if !isUserInput && strings.TrimSpace(ap.Detail) != "" {
				ui.Box().
					Style(s.Width(s.Percent(100)), s.Padding(7, 9), s.Radius(9), s.Background(p.CodeBg), s.BorderWidth(1), s.BorderColor(p.CodeBorder)).
					Children(func() {
						ui.Text(strings.TrimSpace(ap.Detail)).Style(s.Font("monospace"), s.FontSize(11), s.LineHeight(1.42), s.TextColor(p.Ink))
					})
			}

			if isUserInput && len(questions) > 0 {
				for _, q := range questions {
					q := q
					chosen := choicesCopy[q.ID]
					customSig := m.inboxUserInputCustomSig(ap.ID, q.ID)
					ui.Column().
						Key("mob-inbox-uiq-"+ap.ID+"-"+q.ID).
						Style(s.Width(s.Percent(100)), s.Padding(9, 10), s.Gap(6), s.Radius(10), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border)).
						Children(func() {
							ui.Text(mobNonEmpty(q.Question, q.Header, "请回复问题")).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(p.Ink))
							if len(q.Options) > 0 {
								ui.Column().Style(s.Width(s.Percent(100)), s.Gap(5)).Children(func() {
									for oi, opt := range q.Options {
										opt := opt
										selected := chosen == opt.Label
										bg, bd, fg := p.CardBg, p.Border, p.Ink
										if selected {
											bg, bd, fg = p.BlueSoft, p.Blue, p.Blue
										}
										optBtn := ui.Column().
											Key(fmt.Sprintf("mob-inbox-uiopt-%s-%s-%d", ap.ID, q.ID, oi)).
											Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Gap(2), s.Radius(9), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Cursor(s.CursorPointer)).
											Disabled(busy).
											Label(opt.Label)
										optBtn.Children(func() {
											ui.Text(opt.Label).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(fg))
											if opt.Description != "" {
												ui.Text(opt.Description).Style(s.FontSize(11), s.TextColor(p.Muted))
											}
										})
										optBtn.OnClick(func() {
											ext.mu.Lock()
											if ext.apUserChoices[ap.ID] == nil {
												ext.apUserChoices[ap.ID] = make(map[string]string)
											}
											ext.apUserChoices[ap.ID][q.ID] = opt.Label
											delete(ext.apErr, ap.ID)
											ext.mu.Unlock()
											m.triggerHaptic()
											m.notifyUI()
										})
									}
								})
							}
							if q.IsOther || len(q.Options) == 0 {
								ui.Row().Style(s.Width(s.Percent(100)), s.Height(36), s.Padding(0, 10), s.Radius(8), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
									ui.TextInputBase(customSig).
										Key("mob-inbox-uicust-"+ap.ID+"-"+q.ID).
										Placeholder("输入自定义回复…").
										Style(s.Width(s.Percent(100)), s.FontSize(12.5), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
										FocusRing(false).
										Disabled(busy).
										Label("自定义回答 " + q.ID)
								})
							}
						})
				}
			}

			if errText != "" {
				ui.Text("提交失败："+errText).Style(s.FontSize(11.5), s.TextColor(p.Red))
			}

			if isUserInput && len(questions) > 0 {
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
					subBtn := ui.Row().
						Key("mob-inbox-ui-submit-"+ap.ID).
						Style(s.Grow(1), s.Height(42), s.Radius(11), s.Background(p.Blue), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
						Disabled(busy).
						Label("提交回答")
					subBtn.Children(func() {
						if busy {
							theme.LiveSpinner(p, 13)
							ui.Text("提交中…").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
						} else {
							mobSVGIcon("check", 15, s.Hex("#FFFFFF"))
							ui.Text("提交回答").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
						}
					})
					subBtn.OnClick(func() {
						if !busy {
							m.submitInboxUserInput(snap, ap, questions)
						}
					})

					skipBtn := ui.Row().
						Key("mob-inbox-ui-skip-"+ap.ID).
						Style(s.Height(42), s.Padding(0, 14), s.Radius(11), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Disabled(busy).
						Label("拒绝")
					skipBtn.Children(func() {
						ui.Text("拒绝").Style(s.FontSize(13), s.FontWeight(650), s.TextColor(p.Red), s.SingleLine(true))
					})
					skipBtn.OnClick(func() {
						if !busy {
							m.resolveInboxApproval(snap, ap, false)
						}
					})
				})
				return
			}

			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(10)).Children(func() {
				approveBtn := ui.Row().
					Key("mob-inbox-ap-ok-"+ap.ID).
					Style(s.Grow(1), s.Height(44), s.Radius(11), s.Background(p.Orange), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
					Disabled(busy).
					Label("同意")
				approveBtn.Children(func() {
					if busy {
						theme.LiveSpinner(p, 14)
					} else {
						mobSVGIcon("check", 16, s.Hex("#FFFFFF"))
					}
					ui.Text("同意").Style(s.FontSize(14), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
				})
				approveBtn.OnClick(func() {
					if !busy {
						m.resolveInboxApproval(snap, ap, true)
					}
				})

				rejectBtn := ui.Row().
					Key("mob-inbox-ap-no-"+ap.ID).
					Style(s.Grow(1), s.Height(44), s.Radius(11), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Red), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
					Disabled(busy).
					Label("拒绝")
				rejectBtn.Children(func() {
					mobSVGIcon("x", 16, p.Red)
					ui.Text("拒绝").Style(s.FontSize(14), s.FontWeight(700), s.TextColor(p.Red), s.SingleLine(true))
				})
				rejectBtn.OnClick(func() {
					if !busy {
						m.resolveInboxApproval(snap, ap, false)
					}
				})
			})
		})
}

func (m *MobileApp) resolveInboxApproval(snap *mobileSnap, ap api.Approval, approve bool) {
	ext := m.wsExt()
	ext.mu.Lock()
	if ext.apBusy[ap.ID] {
		ext.mu.Unlock()
		return
	}
	ext.apBusy[ap.ID] = true
	delete(ext.apErr, ap.ID)
	ext.mu.Unlock()
	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		ext.mu.Lock()
		delete(ext.apBusy, ap.ID)
		ext.apErr[ap.ID] = "尚未连接服务端"
		ext.mu.Unlock()
		m.pushToast("审批提交失败：尚未连接服务端", state.ToastError)
		m.notifyUI()
		return
	}
	sid := ap.SessionID
	if sid == "" && snap != nil {
		sid = snap.Session.ID
	}
	aid := ap.AgentID
	if aid == "" && snap != nil {
		aid = snap.Session.AgentID
	}
	target := mobNonEmpty(ap.TargetID, ap.ID)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var (
			cmd api.Command
			err error
		)
		if approve {
			cmd, err = cl.Approve(ctx, sid, aid, target)
		} else {
			cmd, err = cl.Reject(ctx, sid, aid, target)
		}

		failMsg := ""
		if err != nil {
			failMsg = err.Error()
		} else if cmd.State == "failed" || cmd.State == "cancelled" {
			failMsg = mobNonEmpty(cmd.Error, "后端返回状态 "+cmd.State)
		}

		ext.mu.Lock()
		delete(ext.apBusy, ap.ID)
		if failMsg != "" {
			ext.apErr[ap.ID] = failMsg
			ext.mu.Unlock()
			// Ensure approval stays pending so user can retry.
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					if cur, ok := st.Approvals[ap.ID]; ok {
						cur.State = "pending"
						st.Approvals[ap.ID] = cur
					}
				})
			}
			m.pushToast("审批提交失败："+failMsg, state.ToastError)
			m.notifyUI()
			return
		}
		delete(ext.apErr, ap.ID)
		ext.mu.Unlock()

		nextState := "rejected"
		toastMsg := "已拒绝操作请求"
		if approve {
			nextState = "approved"
			toastMsg = "已同意执行操作"
		}
		if m.store != nil {
			m.store.Update(func(st *state.State) {
				if cur, ok := st.Approvals[ap.ID]; ok {
					cur.State = nextState
					st.Approvals[ap.ID] = cur
				}
			})
		}
		m.pushToast(toastMsg, state.ToastSuccess)
		m.notifyUI()
	}()
}

func (m *MobileApp) submitInboxUserInput(snap *mobileSnap, ap api.Approval, questions []mobUserInputQuestion) {
	ext := m.wsExt()
	ext.mu.RLock()
	chosenMap := make(map[string]string, len(ext.apUserChoices[ap.ID]))
	for k, v := range ext.apUserChoices[ap.ID] {
		chosenMap[k] = v
	}
	ext.mu.RUnlock()

	answers := make(map[string]api.UserInputAnswer, len(questions))
	for _, q := range questions {
		val := strings.TrimSpace(chosenMap[q.ID])
		if cust := strings.TrimSpace(m.inboxUserInputCustomSig(ap.ID, q.ID).Peek()); cust != "" {
			val = cust
		}
		if val == "" {
			ext.mu.Lock()
			ext.apErr[ap.ID] = "请先为「" + mobNonEmpty(q.Header, q.Question, q.ID) + "」选择或输入答案"
			ext.mu.Unlock()
			m.notifyUI()
			return
		}
		answers[q.ID] = api.UserInputAnswer{Answers: []string{val}}
	}

	cl := m.Client()
	if cl == nil {
		m.pushToast("尚未连接服务端", state.ToastWarning)
		return
	}
	sid := ap.SessionID
	if sid == "" && snap != nil {
		sid = snap.Session.ID
	}
	aid := ap.AgentID
	if aid == "" && snap != nil {
		aid = snap.Session.AgentID
	}
	reqID := mobNonEmpty(ap.TargetID, ap.ID)

	ext.mu.Lock()
	if ext.apBusy[ap.ID] {
		ext.mu.Unlock()
		return
	}
	ext.apBusy[ap.ID] = true
	delete(ext.apErr, ap.ID)
	ext.mu.Unlock()
	m.triggerHaptic()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		accepted, err := cl.RespondUserInput(ctx, sid, api.RespondUserInputPayload{
			ID:        fmt.Sprintf("mob-ui-%s-%d", ap.ID, time.Now().UnixMilli()),
			AgentID:   aid,
			RequestID: reqID,
			Answers:   answers,
		})
		ext.mu.Lock()
		delete(ext.apBusy, ap.ID)
		if err != nil || !accepted {
			errMsg := "服务端未接受回答，请重试"
			if err != nil {
				errMsg = err.Error()
			}
			ext.apErr[ap.ID] = errMsg
			ext.mu.Unlock()
			m.pushToast("提交回答失败："+errMsg, state.ToastError)
			m.notifyUI()
			return
		}
		delete(ext.apErr, ap.ID)
		ext.mu.Unlock()

		if m.store != nil {
			m.store.Update(func(st *state.State) {
				if cur, ok := st.Approvals[ap.ID]; ok {
					cur.State = "approved"
					st.Approvals[ap.ID] = cur
				}
			})
		}
		m.pushToast("已提交回答", state.ToastSuccess)
		m.notifyUI()
	}()
}

func (m *MobileApp) renderMobileTodoCard(p theme.Palette, td api.OfficeTodoItem, editing bool, editPrio string, editBusy, confirmingDelete bool) {
	ext := m.wsExt()
	isDone := td.Status == "done"
	isLocalTemp := strings.HasPrefix(td.ID, "local-todo-")

	ui.Column().
		Key("mob-todo-"+td.ID).
		Style(s.Width(s.Percent(100)), s.Radius(13), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).
		Children(func() {
			ui.Row().
				Style(s.Width(s.Percent(100)), s.MinHeight(54), s.Padding(6, 10, 6, 6), s.Gap(8), s.Align(s.Center)).
				Children(func() {
					// 44x44 touch-friendly checkbox toggle
					chk := ui.Box().
						Key("mob-todo-chk-"+td.ID).
						Style(s.Width(44), s.Height(44), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Disabled(isLocalTemp).
						Label("切换待办完成 " + td.Text)
					chk.Children(func() {
						boxBg := p.CardActive
						boxBorder := p.BorderStrong
						if isDone {
							boxBg = p.Emerald
							boxBorder = p.Emerald
						}
						ui.Box().
							Style(s.Width(22), s.Height(22), s.Radius(7), s.Background(boxBg), s.BorderWidth(1.5), s.BorderColor(boxBorder), s.Align(s.Center), s.Justify(s.Center)).
							Children(func() {
								if isDone {
									mobSVGIcon("check", 13, s.Hex("#FFFFFF"))
								}
							})
					})
					chk.OnClick(func() {
						if !isLocalTemp {
							m.toggleMobileTodo(td)
						}
					})

					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Padding(4, 0)).Children(func() {
						txtCol := p.Ink
						if isDone {
							txtCol = p.Subtle
						}
						ui.Text(td.Text).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(txtCol))
						if strings.TrimSpace(td.Note) != "" {
							ui.Text(strings.TrimSpace(td.Note)).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
						}
						ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
							if isLocalTemp {
								mobBadge("同步中…", p.Muted, p.WellBg)
							}
							if td.Priority != "" {
								pLabel, pFg, pBg := "中", p.Amber, p.AmberSoft
								switch strings.ToLower(td.Priority) {
								case "high":
									pLabel, pFg, pBg = "高优", p.Red, p.RedSoft
								case "low":
									pLabel, pFg, pBg = "低", p.Muted, p.WellBg
								}
								mobBadge(pLabel, pFg, pBg)
							}
							if td.DueDate != "" {
								mobBadge(td.DueDate, p.Muted, p.WellBg)
							}
							if td.LinkedSessionKey != "" {
								if aid, sid, ok := strings.Cut(td.LinkedSessionKey, "::"); ok && aid != "" && sid != "" {
									jmp := ui.Row().
										Key("mob-todo-jmp-"+td.ID).
										Style(s.Height(22), s.Padding(0, 7), s.Radius(99), s.Background(p.BlueSoft), s.Align(s.Center), s.Cursor(s.CursorPointer)).
										Label("查看关联会话")
									jmp.Children(func() {
										ui.Text("关联会话 →").Style(s.FontSize(10.5), s.FontWeight(650), s.TextColor(p.Blue), s.SingleLine(true))
									})
									jmp.OnClick(func() {
										m.SelectSession(aid, sid)
										m.SetTab(TabChat)
									})
								}
							}
						})
					})

					if !isLocalTemp {
						ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							editBtn := ui.Box().
								Key("mob-todo-edit-"+td.ID).
								Style(s.Width(34), s.Height(34), s.Radius(8), s.Background(p.WellBg), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
								Label("编辑待办 " + td.Text)
							editBtn.Children(func() {
								mobSVGIcon("edit", 14, p.Muted)
							})
							editBtn.OnClick(func() {
								ext.mu.Lock()
								if ext.todoEditID == td.ID {
									ext.todoEditID = ""
								} else {
									ext.todoEditID = td.ID
									ext.todoEditPriority = mobNonEmpty(strings.ToLower(td.Priority), "medium")
									ext.todoDeleteConfirmID = ""
								}
								ext.mu.Unlock()
								ext.todoEditTextSig.Set(td.Text)
								ext.todoEditDueSig.Set(td.DueDate)
								ext.todoEditNoteSig.Set(td.Note)
								m.triggerHaptic()
								m.notifyUI()
							})

							delBtn := ui.Box().
								Key("mob-todo-del-"+td.ID).
								Style(s.Width(34), s.Height(34), s.Radius(8), s.Background(p.WellBg), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
								Label("删除待办 " + td.Text)
							delBtn.Children(func() {
								mobSVGIcon("trash", 14, p.Red)
							})
							delBtn.OnClick(func() {
								ext.mu.Lock()
								if ext.todoDeleteConfirmID == td.ID {
									ext.todoDeleteConfirmID = ""
								} else {
									ext.todoDeleteConfirmID = td.ID
									ext.todoEditID = ""
								}
								ext.mu.Unlock()
								m.triggerHaptic()
								m.notifyUI()
							})
						})
					}
				})

			if confirmingDelete {
				ui.Row().
					Key("mob-todo-del-confirm-"+td.ID).
					Style(s.Width(s.Percent(100)), s.Padding(8, 12), s.Gap(8), s.Background(p.RedSoft), s.BorderColor(p.Red.Alpha(0.35)), s.BorderWidth(1, 0, 0, 0), s.Align(s.Center)).
					Children(func() {
						ui.Text("确认永久删除该待办？").Style(s.FontSize(12), s.FontWeight(620), s.TextColor(p.Red), s.Grow(1), s.MinWidth(0))
						cancelDel := ui.Row().
							Key("mob-todo-del-cancel-"+td.ID).
							Style(s.Height(32), s.Padding(0, 10), s.Radius(8), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
							Label("取消删除")
						cancelDel.Children(func() {
							ui.Text("取消").Style(s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true))
						})
						cancelDel.OnClick(func() {
							ext.mu.Lock()
							ext.todoDeleteConfirmID = ""
							ext.mu.Unlock()
							m.notifyUI()
						})
						okDel := ui.Row().
							Key("mob-todo-del-ok-"+td.ID).
							Style(s.Height(32), s.Padding(0, 12), s.Radius(8), s.Background(p.Red), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
							Label("确认删除待办")
						okDel.Children(func() {
							ui.Text("确认删除").Style(s.FontSize(12), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
						})
						okDel.OnClick(func() {
							m.deleteMobileTodo(td)
						})
					})
			}

			if editing {
				ui.Column().
					Key("mob-todo-editor-"+td.ID).
					Style(s.Width(s.Percent(100)), s.Padding(10, 12), s.Gap(8), s.Background(p.CardActive), s.BorderColor(p.Border), s.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						ui.Row().Style(s.Width(s.Percent(100)), s.Height(38), s.Padding(0, 10), s.Radius(9), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center)).Children(func() {
							ui.TextInputBase(ext.todoEditTextSig).
								Key("mob-todo-edit-text-"+td.ID).
								Placeholder("待办标题").
								Style(s.Width(s.Percent(100)), s.FontSize(13.5), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
								FocusRing(false).
								Label("编辑待办标题")
						})

						ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
							ui.Text("优先级").Style(s.FontSize(12), s.FontWeight(620), s.TextColor(p.Muted))
							for _, pr := range []struct{ id, label string }{
								{"high", "高"},
								{"medium", "中"},
								{"low", "低"},
							} {
								pr := pr
								active := editPrio == pr.id
								bg, fg, bd := p.CardBg, p.Muted, p.Border
								if active {
									bg, fg, bd = p.OrangeSoft, p.Orange, p.Orange
								}
								pill := ui.Row().
									Key("mob-todo-eprio-"+pr.id).
									Style(s.Height(30), s.Padding(0, 10), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Label("优先级 " + pr.label)
								pill.Children(func() {
									ui.Text(pr.label).Style(s.FontSize(12), s.FontWeight(650), s.TextColor(fg), s.SingleLine(true))
								})
								pill.OnClick(func() {
									ext.mu.Lock()
									ext.todoEditPriority = pr.id
									ext.mu.Unlock()
									m.notifyUI()
								})
							}
							ui.Row().Style(s.Grow(1), s.MinWidth(120), s.Height(32), s.Padding(0, 8), s.Radius(8), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
								ui.TextInputBase(ext.todoEditDueSig).
									Key("mob-todo-edit-due-"+td.ID).
									Placeholder("截止日 YYYY-MM-DD").
									Style(s.Width(s.Percent(100)), s.FontSize(12), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
									FocusRing(false).
									Label("编辑截止日期")
							})
						})

						ui.Row().Style(s.Width(s.Percent(100)), s.Height(36), s.Padding(0, 10), s.Radius(9), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
							ui.TextInputBase(ext.todoEditNoteSig).
								Key("mob-todo-edit-note-"+td.ID).
								Placeholder("备注（可选）").
								Style(s.Width(s.Percent(100)), s.FontSize(12.5), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
								FocusRing(false).
								Label("编辑待办备注")
						})

						ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
							cancelBtn := ui.Row().
								Key("mob-todo-edit-cancel-"+td.ID).
								Style(s.Grow(1), s.Height(38), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
								Label("取消编辑待办")
							cancelBtn.Children(func() {
								ui.Text("取消").Style(s.FontSize(13), s.FontWeight(620), s.TextColor(p.Muted), s.SingleLine(true))
							})
							cancelBtn.OnClick(func() {
								ext.mu.Lock()
								ext.todoEditID = ""
								ext.mu.Unlock()
								m.notifyUI()
							})

							saveBtn := ui.Row().
								Key("mob-todo-edit-save-"+td.ID).
								Style(s.Grow(1), s.Height(38), s.Radius(10), s.Background(p.Orange), s.Justify(s.Center), s.Align(s.Center), s.Gap(5), s.Cursor(s.CursorPointer)).
								Disabled(editBusy).
								Label("保存待办修改")
							saveBtn.Children(func() {
								if editBusy {
									theme.LiveSpinner(p, 13)
								}
								ui.Text("保存修改").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
							})
							saveBtn.OnClick(func() {
								if !editBusy {
									m.saveMobileTodoEdit(td)
								}
							})
						})
					})
			}
		})
}

func (m *MobileApp) saveMobileTodoEdit(orig api.OfficeTodoItem) {
	ext := m.wsExt()
	newText := strings.TrimSpace(ext.todoEditTextSig.Peek())
	if newText == "" {
		m.pushToast("待办标题不能为空", state.ToastWarning)
		return
	}
	newDue := strings.TrimSpace(ext.todoEditDueSig.Peek())
	newNote := strings.TrimSpace(ext.todoEditNoteSig.Peek())
	ext.mu.Lock()
	if ext.todoEditBusy {
		ext.mu.Unlock()
		return
	}
	newPrio := mobNonEmpty(ext.todoEditPriority, "medium")
	ext.todoEditBusy = true
	ext.mu.Unlock()

	// Optimistic update with full snapshot for rollback.
	m.mu.Lock()
	for i := range m.todos {
		if m.todos[i].ID == orig.ID {
			m.todos[i].Text = newText
			m.todos[i].Priority = newPrio
			m.todos[i].DueDate = newDue
			m.todos[i].Note = newNote
			break
		}
	}
	m.inboxCacheRev++
	m.mu.Unlock()
	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		ext.mu.Lock()
		ext.todoEditBusy = false
		ext.todoEditID = ""
		ext.mu.Unlock()
		m.notifyUI()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		updated, err := cl.PatchTodo(ctx, orig.ID, api.OfficeTodoPatchRequest{
			Text:     &newText,
			Priority: &newPrio,
			DueDate:  &newDue,
			Note:     &newNote,
		})
		ext.mu.Lock()
		ext.todoEditBusy = false
		if err == nil {
			ext.todoEditID = ""
		}
		ext.mu.Unlock()
		if err != nil {
			m.mu.Lock()
			for i := range m.todos {
				if m.todos[i].ID == orig.ID {
					m.todos[i] = orig
					break
				}
			}
			m.inboxCacheRev++
			m.mu.Unlock()
			m.pushToast("保存待办失败，已回滚："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		if updated.ID != "" {
			m.mu.Lock()
			for i := range m.todos {
				if m.todos[i].ID == orig.ID {
					if updated.Text == "" {
						updated.Text = newText
					}
					if updated.Priority == "" {
						updated.Priority = newPrio
					}
					m.todos[i] = updated
					break
				}
			}
			m.inboxCacheRev++
			m.mu.Unlock()
		}
		m.pushToast("已保存待办修改", state.ToastSuccess)
		m.notifyUI()
	}()
}

func (m *MobileApp) deleteMobileTodo(td api.OfficeTodoItem) {
	ext := m.wsExt()
	ext.mu.Lock()
	ext.todoDeleteConfirmID = ""
	if ext.todoEditID == td.ID {
		ext.todoEditID = ""
	}
	ext.mu.Unlock()

	origIdx := -1
	m.mu.Lock()
	for i := range m.todos {
		if m.todos[i].ID == td.ID {
			origIdx = i
			m.todos = append(m.todos[:i], m.todos[i+1:]...)
			break
		}
	}
	m.inboxCacheRev++
	m.mu.Unlock()
	m.syncInboxPendingBadge()
	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := cl.DeleteTodo(ctx, td.ID); err != nil {
			// Rollback deletion by restoring item at original index.
			m.mu.Lock()
			if origIdx < 0 || origIdx > len(m.todos) {
				m.todos = append([]api.OfficeTodoItem{td}, m.todos...)
			} else {
				m.todos = append(m.todos[:origIdx], append([]api.OfficeTodoItem{td}, m.todos[origIdx:]...)...)
			}
			m.inboxCacheRev++
			m.mu.Unlock()
			m.syncInboxPendingBadge()
			m.pushToast("删除待办失败，已恢复："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		m.pushToast("已删除待办", state.ToastInfo)
		m.notifyUI()
	}()
}

func (m *MobileApp) renderMobileMeetingActionCard(p theme.Palette, ma api.MeetingActionItem) {
	isDone := ma.Status == "done"
	ui.Row().
		Key("mob-ma-"+ma.MeetingID+"-"+ma.ID).
		Style(s.Width(s.Percent(100)), s.MinHeight(56), s.Padding(6, 12, 6, 6), s.Gap(8), s.Align(s.Center), s.Radius(13), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).
		Children(func() {
			// 44x44 touch-friendly checkbox toggle (scoped key includes MeetingID to prevent collisions)
			chk := ui.Box().
				Key("mob-ma-chk-"+ma.MeetingID+"-"+ma.ID).
				Style(s.Width(44), s.Height(44), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
				Label("切换会议行动项 " + ma.Text)
			chk.Children(func() {
				boxBg := p.CardActive
				boxBorder := p.Blue
				if isDone {
					boxBg = p.Emerald
					boxBorder = p.Emerald
				}
				ui.Box().
					Style(s.Width(22), s.Height(22), s.Radius(7), s.Background(boxBg), s.BorderWidth(1.5), s.BorderColor(boxBorder), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						if isDone {
							mobSVGIcon("check", 13, s.Hex("#FFFFFF"))
						}
					})
			})
			chk.OnClick(func() {
				m.toggleMobileMeetingAction(ma)
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Padding(4, 0)).Children(func() {
				txtCol := p.Ink
				if isDone {
					txtCol = p.Subtle
				}
				ui.Text(ma.Text).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(txtCol))
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					if ma.MeetingTitle != "" {
						mobBadge(ma.MeetingTitle, p.Blue, p.BlueSoft)
					}
					if ma.Owner != "" {
						mobBadge(ma.Owner, p.Muted, p.WellBg)
					}
					if ma.DueDate != "" {
						mobBadge(ma.DueDate, p.Amber, p.AmberSoft)
					}
				})
			})
		})
}

func (m *MobileApp) syncInboxPendingBadge() {
	if m.store == nil {
		return
	}
	m.mu.RLock()
	cnt := 0
	for _, td := range m.todos {
		if td.Status != "done" {
			cnt++
		}
	}
	if m.mobPluginEnabled("workspace-meetings") {
		for _, ma := range m.meetActions {
			if ma.Status != "done" {
				cnt++
			}
		}
	}
	m.mu.RUnlock()
	m.store.Update(func(st *state.State) {
		st.PendingInboxCount = cnt
	})
}

func (m *MobileApp) loadMobileInboxAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	meetingsEnabled := m.mobPluginEnabled("workspace-meetings")

	m.mu.Lock()
	if m.inboxLoading {
		m.mu.Unlock()
		return
	}
	m.inboxLoading = true
	m.inboxErr = ""
	m.mu.Unlock()

	ext.mu.Lock()
	ext.inboxAttempted = true
	ext.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			todos       []api.OfficeTodoItem
			openTodos   int
			tErr        error
			actions     []api.MeetingActionItem
			openActions int
			mErr        error
			wg          sync.WaitGroup
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			todos, openTodos, tErr = cl.ListTodos(ctx)
		}()
		if meetingsEnabled {
			wg.Add(1)
			go func() {
				defer wg.Done()
				actions, openActions, mErr = cl.ListMeetingActionItems(ctx, "open")
			}()
		}
		wg.Wait()

		var errs []string
		if tErr != nil {
			errs = append(errs, "个人待办: "+tErr.Error())
		}
		if meetingsEnabled && mErr != nil {
			errs = append(errs, "会议行动项: "+mErr.Error())
		}
		anyOK := tErr == nil || (meetingsEnabled && mErr == nil)

		m.mu.Lock()
		m.inboxLoading = false
		if anyOK {
			m.inboxLoaded = true
		}
		m.inboxCacheRev++
		if tErr == nil {
			m.todos = todos
		}
		if meetingsEnabled && mErr == nil {
			m.meetActions = actions
		}
		m.inboxErr = strings.Join(errs, "；")
		m.mu.Unlock()

		if m.store != nil && anyOK {
			m.store.Update(func(st *state.State) {
				st.PendingInboxCount = openTodos + openActions
			})
		}
		m.notifyUI()
	}()
}

func (m *MobileApp) submitQuickTodo() {
	var raw string
	if m.todoDraftSig != nil {
		raw = m.todoDraftSig.Peek()
	}
	text := strings.TrimSpace(raw)
	if text == "" {
		return
	}
	if m.todoDraftSig != nil {
		m.todoDraftSig.Set("")
	}
	tempID := fmt.Sprintf("local-todo-%d", time.Now().UnixNano())
	localItem := api.OfficeTodoItem{
		ID:       tempID,
		Text:     text,
		Status:   "open",
		Priority: "medium",
	}

	m.mu.Lock()
	m.todos = append([]api.OfficeTodoItem{localItem}, m.todos...)
	m.inboxLoaded = true
	m.inboxCacheRev++
	m.mu.Unlock()
	m.syncInboxPendingBadge()

	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		m.pushToast("已暂存待办："+text, state.ToastInfo)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		created, err := cl.CreateTodo(ctx, api.OfficeTodoItem{
			Text:     text,
			Status:   "open",
			Priority: "medium",
		})
		if err != nil {
			// Rollback optimistic temp todo and restore draft if empty.
			m.mu.Lock()
			next := make([]api.OfficeTodoItem, 0, len(m.todos))
			for _, td := range m.todos {
				if td.ID != tempID {
					next = append(next, td)
				}
			}
			m.todos = next
			m.inboxCacheRev++
			m.mu.Unlock()
			m.syncInboxPendingBadge()
			m.postUI(func() {
				if m.todoDraftSig != nil && strings.TrimSpace(m.todoDraftSig.Peek()) == "" {
					m.todoDraftSig.Set(text)
				}
			})
			m.pushToast("创建待办失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		m.mu.Lock()
		for i := range m.todos {
			if m.todos[i].ID == tempID {
				m.todos[i] = created
				break
			}
		}
		m.inboxCacheRev++
		m.mu.Unlock()
		m.syncInboxPendingBadge()
		m.pushToast("已添加待办："+text, state.ToastSuccess)
		m.notifyUI()
	}()
}

func (m *MobileApp) toggleMobileTodo(td api.OfficeTodoItem) {
	if strings.HasPrefix(td.ID, "local-todo-") {
		return
	}
	prevStatus := td.Status
	nextStatus := "done"
	if prevStatus == "done" {
		nextStatus = "open"
	}
	m.mu.Lock()
	for i := range m.todos {
		if m.todos[i].ID == td.ID {
			m.todos[i].Status = nextStatus
			break
		}
	}
	m.inboxCacheRev++
	m.mu.Unlock()
	m.syncInboxPendingBadge()
	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		stVal := nextStatus
		if _, err := cl.PatchTodo(ctx, td.ID, api.OfficeTodoPatchRequest{Status: &stVal}); err != nil {
			// Full rollback on failure.
			m.mu.Lock()
			for i := range m.todos {
				if m.todos[i].ID == td.ID {
					m.todos[i].Status = prevStatus
					break
				}
			}
			m.inboxCacheRev++
			m.mu.Unlock()
			m.syncInboxPendingBadge()
			m.pushToast("更新待办失败，已回滚："+err.Error(), state.ToastError)
			m.notifyUI()
		}
	}()
}

func (m *MobileApp) toggleMobileMeetingAction(ma api.MeetingActionItem) {
	ext := m.wsExt()
	prevStatus := ma.Status
	nextDone := prevStatus != "done"
	nextStatus := "open"
	if nextDone {
		nextStatus = "done"
	}
	m.mu.Lock()
	for i := range m.meetActions {
		if m.meetActions[i].ID == ma.ID && m.meetActions[i].MeetingID == ma.MeetingID {
			m.meetActions[i].Status = nextStatus
			break
		}
	}
	m.inboxCacheRev++
	m.mu.Unlock()

	ext.mu.Lock()
	if ext.meetingDetail != nil && (ma.MeetingID == "" || ext.meetingDetail.ID == ma.MeetingID) {
		for i := range ext.meetingDetail.ActionItems {
			if ext.meetingDetail.ActionItems[i].ID == ma.ID {
				ext.meetingDetail.ActionItems[i].Status = nextStatus
				break
			}
		}
	}
	ext.mu.Unlock()

	m.syncInboxPendingBadge()
	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := cl.ToggleMeetingActionItem(ctx, ma.MeetingID, ma.ID, nextDone); err != nil {
			// Full rollback on failure (both Inbox list and active Meeting Detail view).
			m.mu.Lock()
			for i := range m.meetActions {
				if m.meetActions[i].ID == ma.ID && m.meetActions[i].MeetingID == ma.MeetingID {
					m.meetActions[i].Status = prevStatus
					break
				}
			}
			m.inboxCacheRev++
			m.mu.Unlock()

			ext.mu.Lock()
			if ext.meetingDetail != nil && (ma.MeetingID == "" || ext.meetingDetail.ID == ma.MeetingID) {
				for i := range ext.meetingDetail.ActionItems {
					if ext.meetingDetail.ActionItems[i].ID == ma.ID {
						ext.meetingDetail.ActionItems[i].Status = prevStatus
						break
					}
				}
			}
			ext.mu.Unlock()

			m.syncInboxPendingBadge()
			m.pushToast("更新会议行动项失败，已回滚："+err.Error(), state.ToastError)
			m.notifyUI()
		}
	}()
}

// =============================================================================
// 3. More Tab (更多 + Subpages: accounts / analytics / meetings / bots)
// =============================================================================

func (m *MobileApp) renderMoreTab() {
	c := ui.Current()
	ui.Dynamic(func() {
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.SessionsSig().Get()
			_ = m.store.ConnectedSig().Get()
			_ = m.store.ConnectionSig().Get()
			_ = m.store.MeetingsSig().Get()
			_ = m.store.PluginsSig().Get()
			_ = m.store.DarkSig().Get()
		}
		if c != nil {
			_ = c.SafeArea().Get()
		}
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()

		switch snap.MoreSubPage {
		case "accounts":
			if !m.mobPluginEnabled("workspace-agent-accounts") {
				m.renderPluginDisabledGate(p, "accounts", "账号与配额插件已停用", "在「功能与插件」中启用「账号与配额」即可管理多引擎账号与配额。", true)
				return
			}
			m.renderMoreAccountsPage(p)
		case "analytics":
			if !m.mobPluginEnabled("workspace-analytics-gateway") {
				m.renderPluginDisabledGate(p, "analytics", "用量统计与网关插件已停用", "在「功能与插件」中启用「用量与模型网关」即可查看用量分布。", true)
				return
			}
			m.renderMoreAnalyticsPage(p)
		case "meetings":
			if !m.mobPluginEnabled("workspace-meetings") {
				m.renderPluginDisabledGate(p, "meetings", "会议与录音插件已停用", "在「功能与插件」中启用「会议与录音」即可控制录音并查阅纪要。", true)
				return
			}
			m.renderMoreMeetingsPage(p)
		case "bots":
			m.renderMoreBotsPage(p)
		default:
			m.renderMoreRootMenu(p, &snap)
		}
	})
}

func mobPlatformMeta() (aboutTitle, aboutSub, badge string) {
	switch runtime.GOOS {
	case "js":
		return "关于星序 Mobile Web", "MyGo WebAssembly 渲染引擎", "Web"
	case "ios":
		return "关于星序 iOS", "MyGo 原生 Metal GPU 渲染", "iOS"
	case "android":
		return "关于星序 Android", "MyGo 原生 GPU 渲染", "Android"
	default:
		return "关于星序移动端", "MyGo 原生 GPU 渲染", strings.ToUpper(runtime.GOOS)
	}
}

func (m *MobileApp) applyMoreDarkMode(darkVal bool) {
	m.SetDarkMode(darkVal)
	m.saveUIPrefs()
	m.triggerHaptic()
}

func (m *MobileApp) loadMobileHealthAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	if ext.healthLoading {
		ext.mu.Unlock()
		return
	}
	ext.healthLoading = true
	ext.healthErr = ""
	ext.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		info, err := cl.Health(ctx)
		ext.mu.Lock()
		ext.healthLoading = false
		ext.healthLoaded = true
		if err != nil {
			ext.healthErr = err.Error()
		} else {
			cp := info
			ext.healthInfo = &cp
			ext.healthErr = ""
		}
		ext.mu.Unlock()
		m.notifyUI()
	}()
}

func (m *MobileApp) renderMoreRootMenu(p theme.Palette, snap *mobileSnap) {
	ext := m.wsExt()
	ext.mu.RLock()
	aboutExpanded := ext.aboutExpanded
	healthLoading := ext.healthLoading
	healthInfo := ext.healthInfo
	healthErr := ext.healthErr
	ext.mu.RUnlock()

	m.mu.RLock()
	activeURL := m.cfg.ActiveURL
	if activeURL == "" {
		activeURL = mobNonEmpty(m.cfg.LANURL, m.cfg.WANURL, "未配置地址")
	}
	m.mu.RUnlock()
	displayURL := bridge.RedactURLForDisplay(activeURL)

	routeBadge := "LAN"
	switch strings.ToLower(strings.TrimSpace(snap.RouteKind)) {
	case "wan":
		routeBadge = "WAN"
	case "local":
		routeBadge = "本地"
	}
	connDot := p.Emerald
	connText := "已连接 · " + routeBadge
	if !snap.Connected {
		connDot = p.Amber
		connText = "待连接 · " + routeBadge
		if snap.ConnectionError != "" {
			connDot = p.Red
			connText = "连接异常 · " + routeBadge
		}
	}

	type moreRowDef struct {
		key, skeuo, svg, title, sub string
		onTap                       func()
	}
	var opsRows []moreRowDef
	if m.mobPluginEnabled("workspace-agent-accounts") {
		opsRows = append(opsRows, moreRowDef{
			key: "accounts", skeuo: "accounts", svg: "sliders",
			title: "账号与配额", sub: "AGY / Codex / Grok 多主机配额与切换",
			onTap: func() {
				m.moreSubPage = "accounts"
				m.triggerHaptic()
				m.notifyUI()
			},
		})
	}
	if m.mobPluginEnabled("workspace-analytics-gateway") {
		opsRows = append(opsRows, moreRowDef{
			key: "analytics", skeuo: "analytics", svg: "chart-line",
			title: "用量统计", sub: "今日 / 近 7 天 / 30 天 Token 与成本分布",
			onTap: func() {
				m.moreSubPage = "analytics"
				m.triggerHaptic()
				m.notifyUI()
			},
		})
	}
	if m.mobPluginEnabled("workspace-meetings") {
		opsRows = append(opsRows, moreRowDef{
			key: "meetings", skeuo: "meetings", svg: "mic",
			title: "会议与录音", sub: "原生录音控制、会议纪要与转写查阅",
			onTap: func() {
				m.moreSubPage = "meetings"
				m.triggerHaptic()
				m.notifyUI()
			},
		})
	}
	groupsEnabled := m.mobPluginEnabled("workspace-groups")
	botsTitle := "专属 Bot"
	botsSub := "专才机器人派单与任务会话"
	if groupsEnabled {
		botsTitle = "Bot 与群聊"
		botsSub = "智能体机器人派单与多 Agent 群聊"
	}
	opsRows = append(opsRows, moreRowDef{
		key: "bots", skeuo: "groups", svg: "bot",
		title: botsTitle, sub: botsSub,
		onTap: func() {
			m.moreSubPage = "bots"
			m.triggerHaptic()
			m.notifyUI()
		},
	})

	aboutTitle, aboutSub, platformBadge := mobPlatformMeta()

	themeStatusDesc := "跟随系统外观"
	switch snap.ThemeMode {
	case "dark":
		if snap.OledDark {
			themeStatusDesc = "深色模式 · OLED 纯黑"
		} else {
			themeStatusDesc = "已手动切换为深色主题"
		}
	case "light":
		themeStatusDesc = "已手动切换为浅色主题"
	default:
		if snap.Dark {
			themeStatusDesc = "跟随系统（当前深色）"
		} else {
			themeStatusDesc = "跟随系统（当前浅色）"
		}
	}

	ui.ScrollView().
		Key("mob-more-root-scroll").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14, 24, 14), s.Gap(14)).Children(func() {
				// Connection Status Card (tapping opens Server Setup)
				connCard := ui.Row().
					Key("mob-more-conn-card").
					Style(
						s.Width(s.Percent(100)),
						s.Padding(14, 15),
						s.Gap(11),
						s.Align(s.Center),
						s.Radius(15),
						s.Background(p.CardBg),
						s.BorderWidth(1),
						s.BorderColor(p.BorderStrong),
						s.Hover(s.Background(p.CardHover)),
						s.Pressed(s.Background(p.CardHover)),
						s.Cursor(s.CursorPointer),
					).
					Label("服务器连接状态")
				connCard.Children(func() {
					ui.Box().
						Style(s.Width(40), s.Height(40), s.Radius(11), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
						Children(func() {
							mobSkeuoIcon("plug", "wifi", 22, connDot)
						})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							theme.StatusDot(connDot, 8)
							ui.Text(connText).Style(s.FontSize(14), s.FontWeight(700), s.TextColor(p.Ink), s.SingleLine(true))
						})
						ui.Text(displayURL).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
					})
					mobSVGIcon("chevron-right", 16, p.Subtle)
				})
				connCard.OnClick(func() {
					m.triggerHaptic()
					m.OpenSetup()
				})

				// Group 1: Ops & Collab (gated by IsPluginEnabled)
				if len(opsRows) > 0 {
					mobSectionTitle(p, "运维与协同工作台", "")
					ui.Column().
						Style(s.Width(s.Percent(100)), s.Radius(15), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).
						Children(func() {
							for i, row := range opsRows {
								m.renderMoreMenuRow(p, row.key, row.skeuo, row.svg, row.title, row.sub, i < len(opsRows)-1, row.onTap)
							}
						})
				}

				// Group 2: System & Preferences
				mobSectionTitle(p, "系统与偏好", "")
				ui.Column().
					Style(s.Width(s.Percent(100)), s.Radius(15), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).
					Children(func() {
						m.renderMoreMenuRow(p, "server", "settings", "settings", "服务器与线路设置", "LAN / WAN 智能选路与 Token", true, func() {
							m.triggerHaptic()
							m.OpenSetup()
						})

						m.renderMoreMenuRow(p, "server-settings", "sliders", "sliders", "完整服务端设置", "AI 供应商、密钥库、隐私脱敏与集成", true, func() {
							m.openMobileWebPage("settings", "服务端设置", "/mobile/settings?embed=1&view=mobile", false)
						})

						m.renderMoreMenuRow(p, "plugins", "puzzle", "puzzle", "功能与插件", "管理内置模块与官方扩展开关", true, func() {
							m.triggerHaptic()
							m.activeSessionSheet = "plugins"
							m.loadMobilePluginsAsync()
							m.notifySheet()
						})

						// Dark mode switch row (synced with themeMode / userThemeSet / oledDark / persistence)
						ui.Row().
							Key("mob-more-dark-row").
							Style(s.Width(s.Percent(100)), s.MinHeight(56), s.Padding(10, 14), s.Gap(11), s.Align(s.Center), s.BorderColor(p.Border), s.BorderWidth(0, 0, 1, 0)).
							Children(func() {
								iconName := "theme-moon"
								if snap.Dark {
									iconName = "theme-sun"
								}
								ui.Box().Style(s.Width(30), s.Height(30), s.Radius(8), s.Background(p.WellBg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
									mobSVGIcon(iconName, 16, p.Orange)
								})
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
									ui.Text("深色模式").Style(s.FontSize(14.5), s.FontWeight(600), s.TextColor(p.Ink), s.SingleLine(true))
									ui.Text(themeStatusDesc).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
								})
								if snap.ThemeMode != "auto" && snap.ThemeMode != "" {
									autoBtn := ui.Row().
										Key("mob-dark-auto-btn").
										Style(s.Height(28), s.Padding(0, 9), s.Radius(99), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
										Label("恢复跟随系统")
									autoBtn.Children(func() {
										ui.Text("跟随系统").Style(s.FontSize(11), s.FontWeight(620), s.TextColor(p.Muted), s.SingleLine(true))
									})
									autoBtn.OnClick(func() {
										m.SetThemePreference("auto", false)
										m.triggerHaptic()
									})
								}
								darkSig := ui.NewSignal(snap.Dark)
								ui.Switch(darkSig, "").
									Key("mob-dark-switch").
									Label("深色模式开关").
									OnChange(func() {
										m.applyMoreDarkMode(darkSig.Peek())
									})
							})

						// OLED pure-black toggle when dark mode is active
						if snap.Dark {
							ui.Row().
								Key("mob-more-oled-row").
								Style(s.Width(s.Percent(100)), s.MinHeight(50), s.Padding(8, 14), s.Gap(11), s.Align(s.Center), s.BorderColor(p.Border), s.BorderWidth(0, 0, 1, 0)).
								Children(func() {
									ui.Box().Style(s.Width(30), s.Height(30), s.Radius(8), s.Background(p.WellBg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
										mobSVGIcon("theme-moon", 15, p.Violet)
									})
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										ui.Text("OLED 纯黑背景").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(p.Ink), s.SingleLine(true))
										ui.Text("深色模式下使用 #000000 纯黑省电画布").Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
									})
									oledSig := ui.NewSignal(snap.OledDark)
									ui.Switch(oledSig, "").
										Key("mob-more-oled-switch").
										Label("OLED 纯黑开关").
										OnChange(func() {
											m.SetThemePreference("dark", oledSig.Peek())
											m.triggerHaptic()
										})
								})
						}

						// Persisted system notification toggle (only shown when host supports native notifications)
						if m.NotificationsSupported() {
							ui.Row().
								Key("mob-more-notif-row").
								Style(s.Width(s.Percent(100)), s.MinHeight(52), s.Padding(8, 14), s.Gap(11), s.Align(s.Center), s.BorderColor(p.Border), s.BorderWidth(0, 0, 1, 0)).
								Children(func() {
									ui.Box().Style(s.Width(30), s.Height(30), s.Radius(8), s.Background(p.WellBg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
										mobSVGIcon("bolt", 15, p.Orange)
									})
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										ui.Text("系统通知提醒").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(p.Ink), s.SingleLine(true))
										ui.Text("后台审批与任务完成时推送系统通知").Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
									})
									notifSig := ui.NewSignal(snap.NotificationsEnabled)
									ui.Switch(notifSig, "").
										Key("mob-more-notif-switch").
										Label("系统通知开关").
										OnChange(func() {
											m.SetNotificationsEnabled(notifSig.Peek())
											m.triggerHaptic()
										})
								})
						}

						// About & Version Info row (platform-accurate for WASM / iOS / desktop)
						aboutRow := ui.Row().
							Key("mob-more-about-row").
							Style(
								s.Width(s.Percent(100)),
								s.MinHeight(56),
								s.Padding(10, 14),
								s.Gap(11),
								s.Align(s.Center),
								s.Hover(s.Background(p.CardHover)),
								s.Pressed(s.Background(p.CardHover)),
								s.Cursor(s.CursorPointer),
							).
							Label(aboutTitle)
						aboutRow.Children(func() {
							if logo := theme.BrandLogo(p.Dark); logo != nil {
								ui.Image(logo).Style(s.Width(30), s.Height(30), s.Radius(8), s.NoShrink(true))
							} else {
								mobSVGIcon("info", 18, p.Orange)
							}
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
								ui.Text(aboutTitle).Style(s.FontSize(14.5), s.FontWeight(600), s.TextColor(p.Ink), s.SingleLine(true))
								ui.Text(aboutSub+" · "+mobClientVersionLabel).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
							})
							mobBadge(platformBadge, p.Orange, p.OrangeSoft)
						})
						aboutRow.OnClick(func() {
							ext.mu.Lock()
							ext.aboutExpanded = !ext.aboutExpanded
							shouldFetch := ext.aboutExpanded && !ext.healthLoaded && !ext.healthLoading
							ext.mu.Unlock()
							m.triggerHaptic()
							if shouldFetch {
								m.loadMobileHealthAsync()
							}
							m.notifyUI()
						})

						if aboutExpanded {
							ui.Column().
								Key("mob-more-about-details").
								Style(s.Width(s.Percent(100)), s.Padding(10, 14, 12, 14), s.Gap(5), s.Background(p.CardActive), s.BorderColor(p.Border), s.BorderWidth(1, 0, 0, 0)).
								Children(func() {
									renderKV := func(k, v string) {
										ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(8)).Children(func() {
											ui.Text(k).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.NoShrink(true))
											ui.Spacer()
											ui.Text(v).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
										})
									}
									renderKV("客户端版本", mobClientVersionLabel)
									renderKV("运行平台", runtime.GOOS+"/"+runtime.GOARCH+" ("+runtime.Version()+")")
									if healthLoading {
										renderKV("服务端版本", "查询中…")
									} else if healthInfo != nil {
										srvVer := mobNonEmpty(healthInfo.Version, "unknown")
										if healthInfo.ProtocolVersion > 0 {
											srvVer += fmt.Sprintf(" (proto v%d)", healthInfo.ProtocolVersion)
										}
										renderKV("服务端版本", srvVer)
										if healthInfo.Platform != "" {
											renderKV("服务端架构", healthInfo.Platform+"/"+healthInfo.Arch)
										}
									} else if healthErr != "" {
										renderKV("服务端探活", "失败: "+healthErr)
									} else {
										renderKV("服务端版本", "未连接")
									}
									renderKV("当前线路", routeBadge+" · "+displayURL)
								})
						}
					})
			})
		})
}

func (m *MobileApp) renderMoreMenuRow(
	p theme.Palette,
	key, skeuoIcon, fallbackSVG, title, subtitle string,
	divider bool,
	onTap func(),
) {
	attrs := []s.Attr{
		s.Width(s.Percent(100)),
		s.MinHeight(56),
		s.Padding(10, 14),
		s.Gap(11),
		s.Align(s.Center),
		s.Hover(s.Background(p.CardHover)),
		s.Pressed(s.Background(p.CardHover)),
		s.Cursor(s.CursorPointer),
	}
	if divider {
		attrs = append(attrs, s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Border))
	}
	row := ui.Row().
		Key("mob-more-row-" + key).
		Style(attrs...).
		Label(title)
	row.Children(func() {
		ui.Box().Style(s.Width(32), s.Height(32), s.Radius(9), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
			mobSkeuoIcon(skeuoIcon, fallbackSVG, 22, p.Orange)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(14.5), s.FontWeight(620), s.TextColor(p.Ink), s.SingleLine(true))
			if subtitle != "" {
				ui.Text(subtitle).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
		mobSVGIcon("chevron-right", 15, p.Subtle)
	})
	row.OnClick(func() {
		if onTap != nil {
			onTap()
		}
	})
}

// =============================================================================
// 3a. Subpage: Multi-Engine Accounts & Quota ("accounts")
// =============================================================================

func mobAccountQuotaKey(platform, envID, accountID string) string {
	return platform + "::" + mobNonEmpty(envID, "local") + "::" + accountID
}

func mobAccountPlatformLabel(platform string) string {
	switch platform {
	case "codex":
		return "Codex"
	case "grok":
		return "Grok"
	default:
		return "Antigravity"
	}
}

func mobAccountBrandKind(platform string) string {
	if platform == "agy" || platform == "" {
		return "antigravity"
	}
	return platform
}

func (m *MobileApp) renderMoreAccountsPage(p theme.Palette) {
	ext := m.wsExt()
	m.syncWorkspaceExtClient(ext)

	m.mu.RLock()
	loaded := m.accountsLoaded
	loading := m.accountsLoading
	switching := m.accountsSwitching
	errMsg := m.accountsErr
	agyAccs := append([]api.AgyAccount(nil), m.agyAccounts...)
	agySt := m.agyState
	legacyQuotas := make(map[string]*api.AgyQuota, len(m.agyQuotas))
	for k, v := range m.agyQuotas {
		legacyQuotas[k] = v
	}
	m.mu.RUnlock()

	ext.mu.RLock()
	platform := mobNonEmpty(ext.accPlatform, "agy")
	envID := mobNonEmpty(ext.accEnvID, "local")
	attempted := ext.accAttempted
	targets := append([]api.AccountTarget(nil), ext.accTargets[platform]...)
	platAccs := append([]api.AgyAccount(nil), ext.accPlatformAccounts[platform]...)
	platSt := ext.accPlatformState[platform]
	quotas := make(map[string]*api.AgyQuota, len(ext.accQuotas))
	for k, v := range ext.accQuotas {
		quotas[k] = v
	}
	quotaErrs := make(map[string]string, len(ext.accQuotaErrs))
	for k, v := range ext.accQuotaErrs {
		quotaErrs[k] = v
	}
	refreshingID := ext.accRefreshingID
	var pendSwitch *mobAccountSwitchPending
	if ext.accPendingSwitch != nil {
		cp := *ext.accPendingSwitch
		pendSwitch = &cp
	}
	var pendDelete *mobAccountDeletePending
	if ext.accPendingDelete != nil {
		cp := *ext.accPendingDelete
		pendDelete = &cp
	}
	showSave := ext.accShowSave
	saveBusy := ext.accSaveBusy
	ext.mu.RUnlock()

	if !loaded && !loading && !attempted && m.Client() != nil {
		m.loadMobileAccountsAsync(false)
		loading = true
	}

	var accs []api.AgyAccount
	var curAccID string
	if platform == "agy" {
		accs = agyAccs
		curAccID = agySt.CurrentAccountID
	} else {
		accs = platAccs
		curAccID = platSt.CurrentAccountID
	}

	// Ensure "local" is always selectable even before targets arrive.
	hasLocal := false
	for _, t := range targets {
		if t.ID == "local" {
			hasLocal = true
			break
		}
	}
	if !hasLocal {
		targets = append([]api.AccountTarget{{ID: "local", Name: "本机 (local)"}}, targets...)
	}

	ui.ScrollView().
		Key("mob-accounts-scroll").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14, 24, 14), s.Gap(11)).Children(func() {
				// Platform Switcher Pills: Antigravity / Codex / Grok
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(7)).Children(func() {
					for _, pl := range []struct{ id, label string }{
						{"agy", "Antigravity"},
						{"codex", "Codex"},
						{"grok", "Grok"},
					} {
						pl := pl
						active := platform == pl.id
						bg, bd, fg := p.CardBg, p.Border, p.Ink
						if active {
							bg, bd, fg = p.Orange, p.Orange, s.Hex("#FFFFFF")
						}
						pill := ui.Row().
							Key("mob-acc-plat-"+pl.id).
							Style(s.Grow(1), s.Height(36), s.Radius(10), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
							Label("切换账号引擎 " + pl.label)
						pill.Children(func() {
							ui.Text(pl.label).Style(s.FontSize(12.5), s.FontWeight(680), s.TextColor(fg), s.SingleLine(true))
						})
						pill.OnClick(func() {
							if active {
								return
							}
							ext.mu.Lock()
							ext.accPlatform = pl.id
							ext.accEnvID = "local"
							ext.accPendingSwitch = nil
							ext.accPendingDelete = nil
							ext.mu.Unlock()
							m.triggerHaptic()
							m.loadMobileAccountsAsync(false)
						})
					}
				})

				// Multi-host Environment Selector Pills (local / WSL / SSH)
				if len(targets) > 1 {
					ui.ScrollView().
						Key("mob-acc-envs").
						Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Percent(100)), s.Gap(7)).
						Scrollbars(false).
						Children(func() {
							for _, tgt := range targets {
								tgt := tgt
								active := envID == tgt.ID
								bg, bd, fg := p.CardBg, p.Border, p.Muted
								if active {
									bg, bd, fg = p.OrangeSoft, p.Orange, p.Orange
								}
								pill := ui.Row().
									Key("mob-acc-env-"+tgt.ID).
									Style(s.Height(32), s.Padding(0, 12), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
									Label("环境 " + mobNonEmpty(tgt.Name, tgt.ID))
								pill.Children(func() {
									ui.Text(mobNonEmpty(tgt.Name, tgt.ID)).Style(s.FontSize(12), s.FontWeight(640), s.TextColor(fg), s.SingleLine(true))
								})
								pill.OnClick(func() {
									if active {
										return
									}
									ext.mu.Lock()
									ext.accEnvID = tgt.ID
									ext.accPendingSwitch = nil
									ext.mu.Unlock()
									m.triggerHaptic()
									m.loadMobileAccountsAsync(false)
								})
							}
						})
				}

				// Header toolbar: engine badge + Save Current + Refresh All
				ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(8)).Children(func() {
					if bmp := theme.AgentBrandBitmap(mobAccountBrandKind(platform), p.Dark); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(s.Width(24), s.Height(24), s.Radius(6), s.NoShrink(true))
					}
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						ui.Text(mobAccountPlatformLabel(platform)+" 多账号配额").Style(s.FontSize(15), s.FontWeight(700), s.TextColor(p.Ink), s.SingleLine(true))
						ui.Textf("环境 %s · 共 %d 个账号", envID, len(accs)).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
					})

					saveToggle := ui.Row().
						Key("mob-acc-save-toggle").
						Style(s.Height(36), s.Padding(0, 10), s.Gap(4), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Label("保存当前账号")
					saveToggle.Children(func() {
						mobSVGIcon("plus", 13, p.Ink)
						ui.Text("保存").Style(s.FontSize(12), s.FontWeight(640), s.TextColor(p.Ink), s.SingleLine(true))
					})
					saveToggle.OnClick(func() {
						ext.mu.Lock()
						ext.accShowSave = !ext.accShowSave
						ext.mu.Unlock()
						m.notifyUI()
					})

					refBtn := ui.Row().
						Key("mob-acc-refresh-all").
						Style(s.Height(36), s.Padding(0, 11), s.Gap(5), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Label("刷新额度")
					refBtn.Children(func() {
						if loading {
							theme.LiveSpinner(p, 13)
						} else {
							mobSVGIcon("refresh", 13.5, p.Orange)
						}
						ui.Text("刷新额度").Style(s.FontSize(12), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
					})
					refBtn.OnClick(func() {
						if m.Client() == nil {
							return
						}
						m.triggerHaptic()
						m.loadMobileAccountsAsync(true)
					})
				})

				// Save Current Account inline bar
				if showSave {
					ui.Row().
						Key("mob-acc-save-bar").
						Style(s.Width(s.Percent(100)), s.Padding(10, 11), s.Gap(8), s.Radius(12), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center)).
						Children(func() {
							ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(36), s.Padding(0, 10), s.Radius(8), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
								ui.TextInputBase(ext.accSaveNameSig).
									Key("mob-acc-save-name").
									Placeholder("为当前登录账号命名（如 主力号）").
									Style(s.Width(s.Percent(100)), s.FontSize(12.5), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
									FocusRing(false).
									Label("账号名称")
							})
							okSave := ui.Row().
								Key("mob-acc-save-submit").
								Style(s.Height(36), s.Padding(0, 12), s.Radius(8), s.Background(p.Orange), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
								Disabled(saveBusy).
								Label("保存账号")
							okSave.Children(func() {
								ui.Text("保存").Style(s.FontSize(12.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
							})
							okSave.OnClick(func() {
								if !saveBusy {
									m.saveMobileAccountAsync(platform, envID)
								}
							})
						})
				}

				// Active-Session Switch Secondary Confirmation Banner (HTTP 409)
				if pendSwitch != nil {
					ui.Column().
						Key("mob-acc-switch-confirm").
						Style(s.Width(s.Percent(100)), s.Padding(12, 13), s.Gap(8), s.Radius(13), s.Background(p.AmberSoft), s.BorderWidth(1.2), s.BorderColor(p.Amber)).
						Children(func() {
							ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
								mobSVGIcon("alert-triangle", 15, p.Amber)
								ui.Text("活跃会话切号确认").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(p.Ink))
							})
							ui.Textf("目标环境 %s 当前有活跃会话，切换至「%s」将重启运行时并中断进行中任务。", pendSwitch.envID, pendSwitch.accountName).
								Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(p.Ink))
							ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
								cancelBtn := ui.Row().
									Key("mob-acc-sw-cancel").
									Style(s.Grow(1), s.Height(38), s.Radius(9), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Label("取消切换")
								cancelBtn.Children(func() {
									ui.Text("取消").Style(s.FontSize(13), s.FontWeight(620), s.TextColor(p.Muted), s.SingleLine(true))
								})
								cancelBtn.OnClick(func() {
									ext.mu.Lock()
									ext.accPendingSwitch = nil
									ext.mu.Unlock()
									m.notifyUI()
								})

								forceBtn := ui.Row().
									Key("mob-acc-sw-force").
									Style(s.Grow(1), s.Height(38), s.Radius(9), s.Background(p.Red), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Disabled(switching).
									Label("确认强制切换")
								forceBtn.Children(func() {
									ui.Text("确认强制切换").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
								forceBtn.OnClick(func() {
									if !switching {
										m.switchMobileAccount(pendSwitch.platform, pendSwitch.envID, api.AgyAccount{ID: pendSwitch.accountID, Name: pendSwitch.accountName}, true)
									}
								})
							})
						})
				}

				// Delete Account Confirmation Banner
				if pendDelete != nil {
					ui.Column().
						Key("mob-acc-del-confirm").
						Style(s.Width(s.Percent(100)), s.Padding(12, 13), s.Gap(8), s.Radius(13), s.Background(p.RedSoft), s.BorderWidth(1.2), s.BorderColor(p.Red)).
						Children(func() {
							ui.Textf("确认从凭证库永久删除账号「%s」？", pendDelete.accountName).Style(s.FontSize(13), s.FontWeight(680), s.TextColor(p.Red))
							ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
								cBtn := ui.Row().
									Key("mob-acc-del-cancel").
									Style(s.Grow(1), s.Height(36), s.Radius(9), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Label("取消删除账号")
								cBtn.Children(func() {
									ui.Text("取消").Style(s.FontSize(12.5), s.TextColor(p.Muted), s.SingleLine(true))
								})
								cBtn.OnClick(func() {
									ext.mu.Lock()
									ext.accPendingDelete = nil
									ext.mu.Unlock()
									m.notifyUI()
								})
								okBtn := ui.Row().
									Key("mob-acc-del-ok").
									Style(s.Grow(1), s.Height(36), s.Radius(9), s.Background(p.Red), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Label("确认删除账号")
								okBtn.Children(func() {
									ui.Text("确认删除").Style(s.FontSize(12.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
								okBtn.OnClick(func() {
									m.deleteMobileAccountAsync(pendDelete.platform, pendDelete.accountID)
								})
							})
						})
				}

				if errMsg != "" {
					mobErrorRetryBanner(p, "mob-acc-err", errMsg, func() {
						m.triggerHaptic()
						m.loadMobileAccountsAsync(false)
					})
				}

				if loading && len(accs) == 0 {
					ui.Row().Style(s.Width(s.Percent(100)), s.Padding(24), s.Justify(s.Center), s.Align(s.Center), s.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 16)
						ui.Text("正在读取多账号配额…").Style(s.FontSize(13), s.TextColor(p.Muted))
					})
				}

				if !loading && len(accs) == 0 && errMsg == "" {
					ui.Column().Style(s.Width(s.Percent(100)), s.Padding(24, 14), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Gap(6)).Children(func() {
						mobSVGIcon("sliders", 22, p.Subtle)
						ui.Text("暂无已保存的 "+mobAccountPlatformLabel(platform)+" 账号").Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(p.Ink))
					})
				}

				for _, acc := range accs {
					acc := acc
					isCurrent := (curAccID != "" && curAccID == acc.ID) || (curAccID == "" && acc.Current)
					qKey := mobAccountQuotaKey(platform, envID, acc.ID)
					q := quotas[qKey]
					if q == nil && platform == "agy" && envID == "local" {
						q = legacyQuotas[acc.ID]
					}
					qErr := quotaErrs[qKey]
					m.renderMobileAccountCard(p, platform, envID, acc, isCurrent, q, qErr, switching || loading, refreshingID == acc.ID)
				}
			})
		})
}

func (m *MobileApp) renderMobileAccountCard(p theme.Palette, platform, envID string, acc api.AgyAccount, isCurrent bool, q *api.AgyQuota, quotaErr string, busy, refreshingOne bool) {
	ext := m.wsExt()
	borderCol := p.Border
	if isCurrent {
		borderCol = p.Orange
	}

	fiveHourPct, weeklyPct, fiveReset, wkReset, hasDualWindow, extraTiles := mobExtractAccountQuotaWindowsDetailed(q)

	ui.Column().
		Key("mob-acc-card-"+platform+"-"+acc.ID).
		Style(s.Width(s.Percent(100)), s.Padding(14), s.Gap(10), s.Radius(15), s.Background(p.CardBg), s.BorderWidth(1.2), s.BorderColor(borderCol)).
		Children(func() {
			// Header: status dot + account name + email + badges + optional delete
			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8), s.Align(s.Center)).Children(func() {
				dotCol := p.Subtle
				if isCurrent {
					dotCol = p.Emerald
				}
				theme.StatusDot(dotCol, 8)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Text(mobNonEmpty(acc.Name, acc.ID)).Style(s.FontSize(15), s.FontWeight(700), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
						if isCurrent {
							mobBadge("当前使用", p.Emerald, p.EmeraldSoft)
						}
						if q != nil && mobNonEmpty(q.Plan, q.TierID) != "" {
							mobBadge(mobNonEmpty(q.Plan, q.TierID), p.Orange, p.OrangeSoft)
						}
					})
					if sub := mobNonEmpty(acc.Email, acc.ID); sub != "" {
						ui.Text(sub).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
					}
				})
				if !isCurrent {
					delBtn := ui.Box().
						Key("mob-acc-del-btn-"+acc.ID).
						Style(s.Width(32), s.Height(32), s.Radius(8), s.Background(p.WellBg), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Label("删除账号 " + mobNonEmpty(acc.Name, acc.ID))
					delBtn.Children(func() {
						mobSVGIcon("trash", 14, p.Muted)
					})
					delBtn.OnClick(func() {
						ext.mu.Lock()
						ext.accPendingDelete = &mobAccountDeletePending{
							platform:    platform,
							accountID:   acc.ID,
							accountName: mobNonEmpty(acc.Name, acc.ID),
						}
						ext.mu.Unlock()
						m.triggerHaptic()
						m.notifyUI()
					})
				}
			})

			// Quota windows or explicit per-card quota error
			if hasDualWindow {
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
					mobQuotaWindowTileWithReset(p, "5 小时", fiveHourPct, fiveReset)
					mobQuotaWindowTileWithReset(p, "每周", weeklyPct, wkReset)
				})
			} else if len(extraTiles) > 0 {
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8), s.Wrap(true)).Children(func() {
					limit := min(4, len(extraTiles))
					for _, t := range extraTiles[:limit] {
						mobQuotaWindowTileWithReset(p, t.label, t.pct, t.reset)
					}
				})
			} else if quotaErr != "" {
				ui.Row().Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Gap(6), s.Radius(10), s.Background(p.RedSoft), s.BorderWidth(1), s.BorderColor(p.Red.Alpha(0.4)), s.Align(s.Center)).Children(func() {
					mobSVGIcon("alert-triangle", 13.5, p.Red)
					ui.Text(quotaErr).Style(s.FontSize(11.5), s.LineHeight(1.38), s.TextColor(p.Red), s.Grow(1), s.MinWidth(0))
				})
			} else {
				ui.Box().Style(s.Width(s.Percent(100)), s.Padding(9, 10), s.Radius(10), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
					ui.Text("尚未获取额度，点击「刷新额度」拉取最新配额。").Style(s.FontSize(12), s.TextColor(p.Subtle))
				})
			}

			// Action buttons: 刷新额度 + 切换
			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
				refOne := ui.Row().
					Key("mob-acc-ref-"+acc.ID).
					Style(s.Grow(1), s.Height(40), s.Radius(10), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Gap(5), s.Cursor(s.CursorPointer)).
					Disabled(busy || refreshingOne).
					Label("刷新 " + acc.Name)
				refOne.Children(func() {
					if refreshingOne {
						theme.LiveSpinner(p, 13)
					} else {
						mobSVGIcon("refresh", 13.5, p.Muted)
					}
					ui.Text("刷新额度").Style(s.FontSize(13), s.FontWeight(620), s.TextColor(p.Ink), s.SingleLine(true))
				})
				refOne.OnClick(func() {
					if busy || refreshingOne || m.Client() == nil {
						return
					}
					m.triggerHaptic()
					m.refreshSingleAccountQuotaAsync(platform, envID, acc.ID)
				})

				swBg := p.Orange
				swFg := s.Hex("#FFFFFF")
				swLabel := "切换"
				if isCurrent {
					swBg = p.EmeraldSoft
					swFg = p.Emerald
					swLabel = "当前账号"
				}
				swBtn := ui.Row().
					Key("mob-acc-sw-"+acc.ID).
					Style(s.Grow(1), s.Height(40), s.Radius(10), s.Background(swBg), s.Justify(s.Center), s.Align(s.Center), s.Gap(5), s.Cursor(s.CursorPointer)).
					Disabled(isCurrent || busy).
					Label("切换 " + acc.Name)
				swBtn.Children(func() {
					if isCurrent {
						mobSVGIcon("check", 14, swFg)
					} else {
						mobSVGIcon("handoff", 14, swFg)
					}
					ui.Text(swLabel).Style(s.FontSize(13), s.FontWeight(700), s.TextColor(swFg), s.SingleLine(true))
				})
				swBtn.OnClick(func() {
					if isCurrent || busy {
						return
					}
					// First attempt confirmActive=false; if backend returns 409 active-session conflict,
					// a secondary confirmation banner pops up before confirming force switch.
					m.switchMobileAccount(platform, envID, acc, false)
				})
			})
		})
}

type mobQuotaTile struct {
	label string
	pct   float64
	reset string
}

func mobExtractAccountQuotaWindows(q *api.AgyQuota) (fiveH float64, weekly float64, dual bool, extras []mobQuotaTile) {
	fiveH, weekly, _, _, dual, extras = mobExtractAccountQuotaWindowsDetailed(q)
	return
}

func mobExtractAccountQuotaWindowsDetailed(q *api.AgyQuota) (fiveH float64, weekly float64, fiveReset, wkReset string, dual bool, extras []mobQuotaTile) {
	if q == nil {
		return 0, 0, "", "", false, nil
	}
	found5h := false
	foundWk := false
	for _, grp := range q.Groups {
		for _, b := range grp.Buckets {
			pct := math.Round(b.RemainingFraction * 100)
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			rst := mobFormatResetCountdown(b.ResetAt)
			low := strings.ToLower(b.Window + " " + b.Name + " " + b.ID)
			if !found5h && (strings.Contains(low, "5h") || strings.Contains(low, "5 hour") || strings.Contains(low, "5 小时") || strings.Contains(low, "short")) {
				fiveH = pct
				fiveReset = rst
				found5h = true
			} else if !foundWk && (strings.Contains(low, "week") || strings.Contains(low, "7d") || strings.Contains(low, "每周") || strings.Contains(low, "周")) {
				weekly = pct
				wkReset = rst
				foundWk = true
			}
			lbl := mobNonEmpty(b.Window, b.Name, grp.Name, b.ID)
			extras = append(extras, mobQuotaTile{label: lbl, pct: pct, reset: rst})
		}
	}
	if found5h || foundWk {
		if !found5h && len(extras) > 0 {
			fiveH = extras[0].pct
			fiveReset = extras[0].reset
		}
		if !foundWk && len(extras) > 1 {
			weekly = extras[1].pct
			wkReset = extras[1].reset
		}
		return fiveH, weekly, fiveReset, wkReset, true, extras
	}
	return 0, 0, "", "", false, extras
}

func mobFormatResetCountdown(resetAt int64) string {
	if resetAt <= 0 {
		return ""
	}
	ts := resetAt
	if ts > 1_000_000_000_000 {
		ts /= 1000
	}
	t := time.Unix(ts, 0)
	diff := time.Until(t)
	if diff <= 0 {
		return t.Local().Format("01-02 15:04")
	}
	mins := int(diff.Minutes())
	if mins < 60 {
		return fmt.Sprintf("%dm 后重置", max(1, mins))
	}
	hours := mins / 60
	if hours < 24 {
		return fmt.Sprintf("%dh%dm 后重置", hours, mins%60)
	}
	return fmt.Sprintf("%d天%dh 后重置", hours/24, hours%24)
}

func mobQuotaWindowTile(p theme.Palette, label string, pct float64) {
	mobQuotaWindowTileWithReset(p, label, pct, "")
}

func mobQuotaWindowTileWithReset(p theme.Palette, label string, pct float64, resetHint string) {
	barCol := p.Emerald
	if pct <= 15 {
		barCol = p.Red
	} else if pct <= 35 {
		barCol = p.Amber
	}
	ui.Column().
		Style(s.Grow(1), s.MinWidth(0), s.Padding(9, 10), s.Gap(5), s.Radius(10), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border)).
		Children(func() {
			ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center)).Children(func() {
				ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(p.Muted), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
				ui.Textf("%.0f%%", pct).Style(s.Font("monospace"), s.FontSize(13), s.FontWeight(750), s.TextColor(barCol), s.SingleLine(true))
			})
			ui.Row().Style(s.Width(s.Percent(100)), s.Height(6), s.Radius(99), s.Background(p.WellBg), s.Overflow(s.Clip)).Children(func() {
				if pct > 0 {
					ui.Box().Style(s.Width(s.Percent(float32(pct))), s.Height(6), s.Radius(99), s.Background(barCol))
				}
			})
			if resetHint != "" {
				ui.Text(resetHint).Style(s.Font("monospace"), s.FontSize(10), s.TextColor(p.Subtle), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
}

func mobFormatAccountQuotaErr(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "401") || strings.Contains(low, "unauthorized") || strings.Contains(low, "expired") || strings.Contains(low, "invalid_grant"):
		return "凭证已过期或未授权 (401)"
	case strings.Contains(low, "agy_current_account_only") || strings.Contains(low, "403"):
		return "非活跃账号请点击「刷新额度」隔离查询 (403)"
	default:
		return msg
	}
}

func mobIsActiveSessionSwitchConflict(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "disconnect_refused") ||
		strings.Contains(low, "409") ||
		strings.Contains(low, "confirm_active") ||
		strings.Contains(low, "活跃会话") ||
		strings.Contains(low, "active session")
}

func mobNormalizePlatformQuota(platform string, raw map[string]any) *api.AgyQuota {
	if len(raw) == 0 {
		return nil
	}
	if b, err := json.Marshal(raw); err == nil {
		var structured api.AgyQuota
		if err := json.Unmarshal(b, &structured); err == nil && len(structured.Groups) > 0 {
			return &structured
		}
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var buckets []api.AgyQuotaBucket
	for _, k := range keys {
		lk := strings.ToLower(k)
		if !(strings.Contains(lk, "pct") || strings.Contains(lk, "percent") || strings.Contains(lk, "remaining") || strings.Contains(lk, "fraction")) {
			continue
		}
		var val float64
		switch tv := raw[k].(type) {
		case float64:
			val = tv
		case int:
			val = float64(tv)
		default:
			continue
		}
		if val > 0 && val <= 1.0 && strings.Contains(lk, "fraction") {
			val *= 100
		}
		if val < 0 {
			val = 0
		}
		if val > 100 {
			val = 100
		}
		win := ""
		switch {
		case strings.Contains(lk, "weekly") || strings.Contains(lk, "7d"):
			win = "7d"
		case strings.Contains(lk, "5h") || strings.Contains(lk, "short") || strings.Contains(lk, "five_hour"):
			win = "5h"
		case strings.Contains(lk, "daily") || strings.Contains(lk, "24h"):
			win = "24h"
		}
		buckets = append(buckets, api.AgyQuotaBucket{
			ID:                k,
			Name:              strings.ReplaceAll(k, "_", " "),
			Window:            win,
			RemainingFraction: val / 100.0,
		})
	}
	if len(buckets) == 0 {
		return nil
	}
	plan := mobNonEmpty(mobAnyStr(raw["plan"]), mobAnyStr(raw["tier"]), mobAnyStr(raw["tier_id"]), strings.ToUpper(platform))
	return &api.AgyQuota{
		Plan: plan,
		Groups: []api.AgyQuotaGroup{
			{Name: strings.ToUpper(platform), Buckets: buckets},
		},
	}
}

func (m *MobileApp) loadMobileAccountsAsync(fresh bool) {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()

	ext.mu.Lock()
	platform := mobNonEmpty(ext.accPlatform, "agy")
	envID := mobNonEmpty(ext.accEnvID, "local")
	ext.accReqSeq++
	seq := ext.accReqSeq
	ext.accAttempted = true
	ext.mu.Unlock()

	m.mu.Lock()
	m.accountsLoading = true
	m.accountsErr = ""
	m.mu.Unlock()

	go func(reqID uint64, plat, env string, isFresh bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
		defer cancel()

		var errs []string
		if plat == "agy" {
			targets, _ := cl.ListAgyAccountTargets(ctx)
			st, stErr := cl.GetAgyAccountState(ctx, env, isFresh)
			accs, accErr := cl.ListAgyAccounts(ctx)
			if stErr != nil {
				errs = append(errs, "账号状态: "+stErr.Error())
			}
			if accErr != nil {
				errs = append(errs, "账号列表: "+accErr.Error())
			}

			// Bounded concurrent quota fetch (max 3 workers) with explicit per-account error tracking.
			quotas := make(map[string]*api.AgyQuota, len(accs))
			quotaErrs := make(map[string]string, len(accs))
			maxFetch := min(12, len(accs))
			var qMu sync.Mutex
			var wg sync.WaitGroup
			sem := make(chan struct{}, 3)
			for i := 0; i < maxFetch; i++ {
				acc := accs[i]
				isActive := st.CurrentAccountID != "" && acc.ID == st.CurrentAccountID
				if !isActive {
					if !isFresh && st.QuotaCurrentOnly {
						continue
					}
					if st.QuotaCurrentOnly && !st.IsolatedQuotaSupported {
						continue
					}
				}
				useManual := !isActive && isFresh && st.IsolatedQuotaSupported
				wg.Add(1)
				go func(a api.AgyAccount, manual bool) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					q, qErr := cl.GetAgyQuotaManual(ctx, env, a.ID, isFresh, manual)
					qMu.Lock()
					defer qMu.Unlock()
					if qErr != nil {
						quotaErrs[a.ID] = mobFormatAccountQuotaErr(qErr)
						return
					}
					cp := q
					quotas[a.ID] = &cp
					delete(quotaErrs, a.ID)
				}(acc, useManual)
			}
			wg.Wait()

			ext.mu.Lock()
			if ext.accReqSeq != reqID {
				ext.mu.Unlock()
				return
			}
			if targets != nil {
				ext.accTargets[plat] = targets
			}
			for id, q := range quotas {
				k := mobAccountQuotaKey(plat, env, id)
				ext.accQuotas[k] = q
				delete(ext.accQuotaErrs, k)
			}
			for id, qe := range quotaErrs {
				ext.accQuotaErrs[mobAccountQuotaKey(plat, env, id)] = qe
			}
			ext.mu.Unlock()

			m.mu.Lock()
			m.accountsLoading = false
			if stErr == nil || accErr == nil {
				m.accountsLoaded = true
			}
			if stErr == nil {
				m.agyState = st
			}
			if accErr == nil {
				m.agyAccounts = accs
			}
			if env == "local" {
				if m.agyQuotas == nil {
					m.agyQuotas = make(map[string]*api.AgyQuota)
				}
				for k, v := range quotas {
					m.agyQuotas[k] = v
				}
			}
			m.accountsErr = strings.Join(errs, "；")
			m.mu.Unlock()
		} else {
			targets, _ := cl.ListPlatformAccountTargets(ctx, plat)
			st, stErr := cl.GetPlatformAccountState(ctx, plat, env, isFresh)
			accs, accErr := cl.ListPlatformAccounts(ctx, plat)
			if stErr != nil {
				errs = append(errs, "账号状态: "+stErr.Error())
			}
			if accErr != nil {
				errs = append(errs, "账号列表: "+accErr.Error())
			}

			quotas := make(map[string]*api.AgyQuota, len(accs))
			quotaErrs := make(map[string]string, len(accs))
			maxFetch := min(12, len(accs))
			var qMu sync.Mutex
			var wg sync.WaitGroup
			sem := make(chan struct{}, 3)
			for i := 0; i < maxFetch; i++ {
				acc := accs[i]
				wg.Add(1)
				go func(a api.AgyAccount) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					rawQ, qErr := cl.GetPlatformAccountQuota(ctx, plat, env, a.ID, isFresh)
					qMu.Lock()
					defer qMu.Unlock()
					if qErr != nil {
						quotaErrs[a.ID] = mobFormatAccountQuotaErr(qErr)
						return
					}
					if norm := mobNormalizePlatformQuota(plat, rawQ); norm != nil {
						quotas[a.ID] = norm
					}
					delete(quotaErrs, a.ID)
				}(acc)
			}
			wg.Wait()

			ext.mu.Lock()
			if ext.accReqSeq != reqID {
				ext.mu.Unlock()
				return
			}
			if targets != nil {
				ext.accTargets[plat] = targets
			}
			if stErr == nil {
				ext.accPlatformState[plat] = st
			}
			if accErr == nil {
				ext.accPlatformAccounts[plat] = accs
			}
			for id, q := range quotas {
				k := mobAccountQuotaKey(plat, env, id)
				ext.accQuotas[k] = q
				delete(ext.accQuotaErrs, k)
			}
			for id, qe := range quotaErrs {
				ext.accQuotaErrs[mobAccountQuotaKey(plat, env, id)] = qe
			}
			ext.mu.Unlock()

			m.mu.Lock()
			m.accountsLoading = false
			if stErr == nil || accErr == nil {
				m.accountsLoaded = true
			}
			m.accountsErr = strings.Join(errs, "；")
			m.mu.Unlock()
		}
		m.notifyUI()
	}(seq, platform, envID, fresh)
}

func (m *MobileApp) refreshSingleAccountQuotaAsync(platform, envID, accountID string) {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	ext.accRefreshingID = accountID
	ext.mu.Unlock()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
		defer cancel()
		qKey := mobAccountQuotaKey(platform, envID, accountID)
		if platform == "agy" {
			q, err := cl.GetAgyQuotaManual(ctx, envID, accountID, true, true)
			ext.mu.Lock()
			ext.accRefreshingID = ""
			if err != nil {
				fe := mobFormatAccountQuotaErr(err)
				ext.accQuotaErrs[qKey] = fe
				ext.mu.Unlock()
				m.pushToast("刷新配额失败："+fe, state.ToastError)
				m.notifyUI()
				return
			}
			cp := q
			ext.accQuotas[qKey] = &cp
			delete(ext.accQuotaErrs, qKey)
			ext.mu.Unlock()
			if envID == "local" {
				m.mu.Lock()
				if m.agyQuotas == nil {
					m.agyQuotas = make(map[string]*api.AgyQuota)
				}
				m.agyQuotas[accountID] = &cp
				m.mu.Unlock()
			}
		} else {
			rawQ, err := cl.GetPlatformAccountQuota(ctx, platform, envID, accountID, true)
			ext.mu.Lock()
			ext.accRefreshingID = ""
			if err != nil {
				fe := mobFormatAccountQuotaErr(err)
				ext.accQuotaErrs[qKey] = fe
				ext.mu.Unlock()
				m.pushToast("刷新配额失败："+fe, state.ToastError)
				m.notifyUI()
				return
			}
			if norm := mobNormalizePlatformQuota(platform, rawQ); norm != nil {
				ext.accQuotas[qKey] = norm
			}
			delete(ext.accQuotaErrs, qKey)
			ext.mu.Unlock()
		}
		m.pushToast("已更新最新配额", state.ToastSuccess)
		m.notifyUI()
	}()
}

func (m *MobileApp) switchMobileAccount(platform, envID string, acc api.AgyAccount, confirmActive bool) {
	ext := m.wsExt()
	cl := m.Client()
	if cl == nil {
		m.pushToast("尚未连接服务端", state.ToastWarning)
		return
	}

	m.mu.Lock()
	m.accountsSwitching = true
	m.accountsErr = ""
	m.mu.Unlock()

	ext.mu.Lock()
	ext.accPendingSwitch = nil
	ext.mu.Unlock()

	m.triggerHaptic()
	m.pushToast("正在切换至账号："+mobNonEmpty(acc.Name, acc.ID), state.ToastInfo)
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var (
			res api.AccountSwitchResult
			err error
		)
		if platform == "agy" {
			res, err = cl.SwitchAgyAccount(ctx, envID, acc.ID, confirmActive)
		} else {
			res, err = cl.SwitchPlatformAccount(ctx, platform, envID, acc.ID, confirmActive)
		}

		m.mu.Lock()
		m.accountsSwitching = false
		m.mu.Unlock()

		if err != nil {
			if !confirmActive && mobIsActiveSessionSwitchConflict(err) {
				ext.mu.Lock()
				ext.accPendingSwitch = &mobAccountSwitchPending{
					platform:    platform,
					envID:       envID,
					accountID:   acc.ID,
					accountName: mobNonEmpty(acc.Name, acc.ID),
					detail:      err.Error(),
				}
				ext.mu.Unlock()
				m.pushToast("当前存在活跃会话，请确认是否强制切换", state.ToastWarning)
				m.notifyUI()
				return
			}
			m.mu.Lock()
			m.accountsErr = "切换账号失败：" + err.Error()
			m.mu.Unlock()
			m.pushToast("切换账号失败："+err.Error(), state.ToastError)
			m.loadMobileAccountsAsync(false)
			return
		}

		finalID := mobNonEmpty(res.AccountID, acc.ID)
		if platform == "agy" {
			m.mu.Lock()
			m.agyState.CurrentAccountID = finalID
			for i := range m.agyAccounts {
				m.agyAccounts[i].Current = m.agyAccounts[i].ID == finalID
			}
			m.mu.Unlock()
		} else {
			ext.mu.Lock()
			st := ext.accPlatformState[platform]
			st.CurrentAccountID = finalID
			ext.accPlatformState[platform] = st
			list := ext.accPlatformAccounts[platform]
			for i := range list {
				list[i].Current = list[i].ID == finalID
			}
			ext.accPlatformAccounts[platform] = list
			ext.mu.Unlock()
		}
		m.pushToast("已切换账号："+mobNonEmpty(acc.Name, finalID), state.ToastSuccess)
		m.loadMobileAccountsAsync(false)
	}()
}

func (m *MobileApp) saveMobileAccountAsync(platform, envID string) {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	name := strings.TrimSpace(ext.accSaveNameSig.Peek())
	if name == "" {
		m.pushToast("请输入账号名称", state.ToastWarning)
		return
	}
	ext.mu.Lock()
	if ext.accSaveBusy {
		ext.mu.Unlock()
		return
	}
	ext.accSaveBusy = true
	ext.mu.Unlock()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var err error
		if platform == "agy" {
			_, err = cl.SaveAgyAccount(ctx, envID, name)
		} else {
			_, err = cl.SavePlatformAccount(ctx, platform, envID, name)
		}
		ext.mu.Lock()
		ext.accSaveBusy = false
		if err == nil {
			ext.accShowSave = false
		}
		ext.mu.Unlock()
		if err != nil {
			m.pushToast("保存账号失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		m.postUI(func() { ext.accSaveNameSig.Set("") })
		m.pushToast("已保存当前账号："+name, state.ToastSuccess)
		m.loadMobileAccountsAsync(false)
	}()
}

func (m *MobileApp) deleteMobileAccountAsync(platform, accountID string) {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	ext.accPendingDelete = nil
	ext.mu.Unlock()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var err error
		if platform == "agy" {
			err = cl.DeleteAgyAccount(ctx, accountID)
		} else {
			err = cl.DeletePlatformAccount(ctx, platform, accountID)
		}
		if err != nil {
			m.pushToast("删除账号失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		m.pushToast("已删除账号", state.ToastInfo)
		m.loadMobileAccountsAsync(false)
	}()
}

// =============================================================================
// 3b. Subpage: Token & Request Analytics ("analytics")
// =============================================================================

func (m *MobileApp) renderMoreAnalyticsPage(p theme.Palette) {
	ext := m.wsExt()
	m.syncWorkspaceExtClient(ext)

	m.mu.RLock()
	loaded := m.usageLoaded
	loading := m.usageLoading
	errMsg := m.usageErr
	usage := m.todayUsage
	m.mu.RUnlock()

	ext.mu.RLock()
	rangeStr := mobNonEmpty(ext.usageRange, "today")
	attempted := ext.usageAttempted
	ext.mu.RUnlock()

	if !loaded && !loading && !attempted && m.Client() != nil {
		m.loadMobileUsageAsync()
		loading = true
	}

	rangeTitle := "今日"
	switch rangeStr {
	case "7d":
		rangeTitle = "近 7 天"
	case "30d":
		rangeTitle = "近 30 天"
	}

	ui.ScrollView().
		Key("mob-analytics-scroll").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14, 24, 14), s.Gap(12)).Children(func() {
				// Top range switcher + manual refresh
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Grow(1), s.Gap(6)).Children(func() {
						for _, rg := range []struct{ id, label string }{
							{"today", "今日"},
							{"7d", "近 7 天"},
							{"30d", "近 30 天"},
						} {
							rg := rg
							active := rangeStr == rg.id
							bg, bd, fg := p.CardBg, p.Border, p.Ink
							if active {
								bg, bd, fg = p.Orange, p.Orange, s.Hex("#FFFFFF")
							}
							pill := ui.Row().
								Key("mob-usage-range-"+rg.id).
								Style(s.Height(34), s.Padding(0, 12), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Align(s.Center), s.Cursor(s.CursorPointer)).
								Label("统计周期 " + rg.label)
							pill.Children(func() {
								ui.Text(rg.label).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(fg), s.SingleLine(true))
							})
							pill.OnClick(func() {
								if active {
									return
								}
								ext.mu.Lock()
								ext.usageRange = rg.id
								ext.mu.Unlock()
								m.triggerHaptic()
								m.loadMobileUsageAsync()
							})
						}
					})

					refBtn := ui.Row().
						Key("mob-usage-refresh").
						Style(s.Height(34), s.Padding(0, 11), s.Gap(5), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Label("刷新用量")
					refBtn.Children(func() {
						if loading {
							theme.LiveSpinner(p, 13)
						} else {
							mobSVGIcon("refresh", 13.5, p.Orange)
						}
						ui.Text("刷新").Style(s.FontSize(12), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
					})
					refBtn.OnClick(func() {
						m.triggerHaptic()
						m.loadMobileUsageAsync()
					})
				})

				if errMsg != "" {
					mobErrorRetryBanner(p, "mob-usage-err", errMsg, func() {
						m.triggerHaptic()
						m.loadMobileUsageAsync()
					})
				}
				if loading && usage == nil {
					ui.Row().Style(s.Width(s.Percent(100)), s.Padding(24), s.Justify(s.Center), s.Align(s.Center), s.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 16)
						ui.Text("正在拉取"+rangeTitle+"用量统计…").Style(s.FontSize(13), s.TextColor(p.Muted))
					})
					return
				}

				var summary api.DirectUsageSummary
				var models []api.DirectUsageModelRow
				if usage != nil {
					summary = usage.Summary
					models = usage.Models
				}

				// 2x2 KPI cards (with Ellipsis protection on narrow screens)
				kpiCard := func(label, value, sub string, accent s.Color) {
					ui.Column().
						Style(s.Grow(1), s.MinWidth(0), s.Padding(12, 13), s.Gap(4), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).
						Children(func() {
							ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
							ui.Text(value).Style(s.Font("monospace"), s.FontSize(19), s.FontWeight(750), s.TextColor(accent), s.SingleLine(true), s.Ellipsis("…"))
							if sub != "" {
								ui.Text(sub).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.Subtle), s.SingleLine(true), s.Ellipsis("…"))
							}
						})
				}

				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(10)).Children(func() {
					kpiCard(rangeTitle+" Token", mobFormatBigTokens(summary.TotalTokens), fmt.Sprintf("输入 %s", mobFormatBigTokens(summary.InputTokens)), p.Orange)
					kpiCard("请求次数", fmt.Sprintf("%d", summary.Requests), fmt.Sprintf("活跃会话 %d", summary.ActiveSessions), p.Blue)
				})
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(10)).Children(func() {
					hitPct := summary.CacheHitRate
					if hitPct > 0 && hitPct <= 1.0 {
						hitPct *= 100
					}
					kpiCard("缓存命中率", fmt.Sprintf("%.1f%%", hitPct), fmt.Sprintf("缓存读 %s", mobFormatBigTokens(summary.CacheReadInputTokens)), p.Emerald)
					kpiCard("估算成本", fmt.Sprintf("$%.2f", summary.EstimatedCostUSD), fmt.Sprintf("推理 %s", mobFormatBigTokens(summary.ReasoningOutputTokens)), p.Violet)
				})

				// Per-model breakdown bars
				mobSectionTitle(p, "分模型消耗分布", fmt.Sprintf("%d 个模型", len(models)))
				ui.Column().Style(s.Width(s.Percent(100)), s.Padding(13, 14), s.Gap(11), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
					if len(models) == 0 {
						ui.Text(rangeTitle+"暂无模型调用记录。").Style(s.FontSize(13), s.TextColor(p.Muted))
						return
					}
					var maxTok int64 = 1
					for _, row := range models {
						if row.TotalTokens > maxTok {
							maxTok = row.TotalTokens
						}
					}
					paletteCols := []s.Color{p.Orange, p.Blue, p.Violet, p.Emerald, p.Amber}
					for i, row := range models {
						row := row
						col := paletteCols[i%len(paletteCols)]
						ratio := float64(row.TotalTokens) / float64(maxTok) * 100
						if row.ShareRatio > 0 {
							share := row.ShareRatio
							if share <= 1.0 {
								share *= 100
							}
							ratio = max(share, 4)
						}
						if ratio > 100 {
							ratio = 100
						}
						ui.Column().Key("mob-usage-model-"+row.Provider+"-"+row.Model).Style(s.Width(s.Percent(100)), s.Gap(4)).Children(func() {
							ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Text(mobShortModelName(row.Model)).Style(s.FontSize(13), s.FontWeight(650), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
								ui.Textf("%s · %d 次", mobFormatBigTokens(row.TotalTokens), row.Requests).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true))
							})
							ui.Row().Style(s.Width(s.Percent(100)), s.Height(7), s.Radius(99), s.Background(p.WellBg), s.Overflow(s.Clip)).Children(func() {
								ui.Box().Style(s.Width(s.Percent(float32(ratio))), s.Height(7), s.Radius(99), s.Background(col))
							})
						})
					}
				})
			})
		})
}

func (m *MobileApp) loadMobileUsageAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	rangeStr := mobNonEmpty(ext.usageRange, "today")
	ext.usageReqSeq++
	seq := ext.usageReqSeq
	ext.usageAttempted = true
	ext.mu.Unlock()

	m.mu.Lock()
	m.usageLoading = true
	m.usageErr = ""
	m.mu.Unlock()

	go func(reqID uint64, rg string) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var (
			res api.DirectUsageResponse
			err error
		)
		if rg == "today" {
			res, err = cl.GetTodayAnalyticsUsage(ctx)
		} else {
			res, err = cl.GetDirectSessionUsage(ctx, rg, "all", "")
		}

		ext.mu.RLock()
		stale := ext.usageReqSeq != reqID
		ext.mu.RUnlock()
		if stale {
			return
		}

		m.mu.Lock()
		m.usageLoading = false
		if err != nil {
			m.usageErr = "加载用量统计失败：" + err.Error()
		} else {
			m.usageLoaded = true
			cp := res
			m.todayUsage = &cp
		}
		m.mu.Unlock()
		m.notifyUI()
	}(seq, rangeStr)
}

// =============================================================================
// 3c. Subpage: Meetings & Native Recording ("meetings")
// =============================================================================

func mobFormatDurationMMSS(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	ss := sec % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, ss)
	}
	return fmt.Sprintf("%02d:%02d", m, ss)
}

func (m *MobileApp) renderMoreMeetingsPage(p theme.Palette) {
	ext := m.wsExt()
	m.syncWorkspaceExtClient(ext)

	m.mu.RLock()
	loaded := m.meetingsLoaded
	loading := m.meetingsLoading
	meetings := append([]api.MeetingRecord(nil), m.meetings...)
	m.mu.RUnlock()

	ext.mu.RLock()
	attempted := ext.meetingsAttempted
	meetingsErr := ext.meetingsErr
	var recStatus *api.NativeRecordingStatus
	if ext.recStatus != nil {
		cp := *ext.recStatus
		recStatus = &cp
	}
	recErr := ext.recErr
	recBusy := ext.recBusy
	recMode := mobNonEmpty(ext.recMode, "dual")
	selectedID := ext.selectedMeetingID
	var detail *api.MeetingRecord
	if ext.meetingDetail != nil {
		cp := *ext.meetingDetail
		detail = &cp
	}
	detailLoading := ext.meetingDetailLoading
	detailErr := ext.meetingDetailErr
	detailTab := mobNonEmpty(ext.meetingDetailTab, "summary")
	ext.mu.RUnlock()

	if !loaded && !loading && !attempted && m.Client() != nil {
		m.loadMobileMeetingsAsync()
		loading = true
	}

	// Native Meeting Detail View (Minutes + Action Items + Transcript)
	if selectedID != "" {
		m.renderMobileMeetingDetailPage(p, selectedID, detail, detailLoading, detailErr, detailTab)
		return
	}

	recState := "idle"
	if recStatus != nil && strings.TrimSpace(recStatus.State) != "" {
		recState = strings.ToLower(strings.TrimSpace(recStatus.State))
	} else if m.store != nil {
		m.store.Read(func(st *state.State) {
			if st.MeetingRecording {
				recState = "recording"
			}
		})
	}
	isRecording := recState == "recording"
	isPaused := recState == "paused"
	isStopping := recState == "stopping"

	ui.ScrollView().
		Key("mob-meetings-scroll").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14, 24, 14), s.Gap(12)).Children(func() {
				// Native recording status & interactive controls card
				recDot := p.Emerald
				recTitle := "原生会议录音待命"
				recDesc := "通过后端原生音频引擎采集并实时生成纪要"
				switch {
				case isRecording:
					recDot = p.Red
					recTitle = "正在录音中"
					if recStatus != nil {
						recTitle = "正在录音 · " + mobFormatDurationMMSS(recStatus.ElapsedSeconds)
						recDesc = fmt.Sprintf("模式 %s · 已识别 %d 段转写", mobNonEmpty(recStatus.EffectiveMode, recStatus.Mode, recMode), recStatus.SegmentCount)
						if recStatus.CompanionName != "" {
							recDesc += " · " + recStatus.CompanionName
						}
					}
				case isPaused:
					recDot = p.Amber
					recTitle = "录音已暂停"
					if recStatus != nil {
						recTitle = "录音已暂停 · " + mobFormatDurationMMSS(recStatus.ElapsedSeconds)
					}
					recDesc = "可随时继续录音，或结束并归档本次会议纪要"
				case isStopping:
					recDot = p.Amber
					recTitle = "正在结束并保存录音…"
					recDesc = "正在完成转写整理与音频归档"
				}

				ui.Column().
					Key("mob-meeting-rec-card").
					Style(s.Width(s.Percent(100)), s.Padding(14, 15), s.Gap(10), s.Radius(15), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong)).
					Children(func() {
						ui.Row().Style(s.Width(s.Percent(100)), s.Gap(11), s.Align(s.Center)).Children(func() {
							ui.Box().Style(s.Width(38), s.Height(38), s.Radius(19), s.Background(recDot.Alpha(0.14)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
								mobSVGIcon("mic", 18, recDot)
							})
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
									theme.StatusDot(recDot, 7)
									ui.Text(recTitle).Style(s.FontSize(14), s.FontWeight(700), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
								})
								ui.Text(recDesc).Style(s.FontSize(11.5), s.LineHeight(1.38), s.TextColor(p.Muted))
							})
							refBtn := ui.Row().
								Key("mob-meetings-refresh").
								Style(s.Width(34), s.Height(34), s.Radius(9), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
								Label("刷新会议")
							refBtn.Children(func() {
								if loading {
									theme.LiveSpinner(p, 13)
								} else {
									mobSVGIcon("refresh", 14, p.Orange)
								}
							})
							refBtn.OnClick(func() {
								m.triggerHaptic()
								m.loadMobileMeetingsAsync()
							})
						})

						if recStatus != nil && strings.TrimSpace(recStatus.LiveText) != "" && (isRecording || isPaused) {
							ui.Box().Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Radius(9), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
								ui.Text("实时转写："+strings.TrimSpace(recStatus.LiveText)).Style(s.FontSize(12), s.LineHeight(1.42), s.TextColor(p.Ink))
							})
						}

						if recErr != "" {
							ui.Text("录音引擎提示："+recErr).Style(s.FontSize(11.5), s.TextColor(p.Amber))
						} else if recStatus != nil && strings.TrimSpace(recStatus.LastError) != "" {
							ui.Text("上次录音告警："+recStatus.LastError).Style(s.FontSize(11.5), s.TextColor(p.Red))
						}

						// Mode selector when idle
						if !isRecording && !isPaused && !isStopping {
							ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center)).Children(func() {
								ui.Text("声道").Style(s.FontSize(11.5), s.TextColor(p.Muted), s.NoShrink(true))
								for _, md := range []struct{ id, label string }{
									{"dual", "双路"},
									{"mic", "麦克风"},
									{"system", "系统音"},
								} {
									md := md
									active := recMode == md.id
									bg, bd, fg := p.WellBg, p.Border, p.Muted
									if active {
										bg, bd, fg = p.OrangeSoft, p.Orange, p.Orange
									}
									pill := ui.Row().
										Key("mob-rec-mode-"+md.id).
										Style(s.Height(28), s.Padding(0, 10), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Align(s.Center), s.Cursor(s.CursorPointer)).
										Label("录音模式 " + md.label)
									pill.Children(func() {
										ui.Text(md.label).Style(s.FontSize(11.5), s.FontWeight(650), s.TextColor(fg), s.SingleLine(true))
									})
									pill.OnClick(func() {
										ext.mu.Lock()
										ext.recMode = md.id
										ext.mu.Unlock()
										m.notifyUI()
									})
								}
							})
						}

						// Action buttons
						ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
							switch {
							case isRecording:
								pauseBtn := ui.Row().
									Key("mob-rec-pause").
									Style(s.Grow(1), s.Height(40), s.Radius(10), s.Background(p.AmberSoft), s.BorderWidth(1), s.BorderColor(p.Amber), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Disabled(recBusy).
									Label("暂停录音")
								pauseBtn.Children(func() {
									ui.Text("暂停").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(p.Amber), s.SingleLine(true))
								})
								pauseBtn.OnClick(func() { m.controlMobileRecordingAsync("pause", recMode) })

								markBtn := ui.Row().
									Key("mob-rec-bookmark").
									Style(s.Height(40), s.Padding(0, 12), s.Radius(10), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
									Disabled(recBusy).
									Label("标记重点")
								markBtn.Children(func() {
									ui.Text("标记").Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
								})
								markBtn.OnClick(func() { m.controlMobileRecordingAsync("bookmark", recMode) })

								stopBtn := ui.Row().
									Key("mob-rec-stop").
									Style(s.Grow(1), s.Height(40), s.Radius(10), s.Background(p.Red), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Disabled(recBusy).
									Label("停止录音")
								stopBtn.Children(func() {
									ui.Text("停止录音").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
								stopBtn.OnClick(func() { m.controlMobileRecordingAsync("stop", recMode) })

							case isPaused:
								resBtn := ui.Row().
									Key("mob-rec-resume").
									Style(s.Grow(1), s.Height(40), s.Radius(10), s.Background(p.Emerald), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Disabled(recBusy).
									Label("继续录音")
								resBtn.Children(func() {
									ui.Text("继续录音").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
								resBtn.OnClick(func() { m.controlMobileRecordingAsync("resume", recMode) })

								stopBtn := ui.Row().
									Key("mob-rec-stop").
									Style(s.Grow(1), s.Height(40), s.Radius(10), s.Background(p.Red), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Disabled(recBusy).
									Label("停止录音")
								stopBtn.Children(func() {
									ui.Text("停止并归档").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
								stopBtn.OnClick(func() { m.controlMobileRecordingAsync("stop", recMode) })

							default:
								startBtn := ui.Row().
									Key("mob-rec-start").
									Style(s.Grow(1), s.Height(42), s.Radius(11), s.Background(p.Orange), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
									Disabled(recBusy || isStopping).
									Label("开始录音")
								startBtn.Children(func() {
									if recBusy || isStopping {
										theme.LiveSpinner(p, 14)
									} else {
										mobSVGIcon("mic", 15, s.Hex("#FFFFFF"))
									}
									ui.Text("开始会议录音").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
								startBtn.OnClick(func() { m.controlMobileRecordingAsync("start", recMode) })
							}
						})
					})

				if meetingsErr != "" {
					mobErrorRetryBanner(p, "mob-meetings-err", meetingsErr, func() {
						m.triggerHaptic()
						m.loadMobileMeetingsAsync()
					})
				}

				mobSectionTitle(p, "最近会议记录", fmt.Sprintf("%d 场", len(meetings)))
				if loading && len(meetings) == 0 {
					ui.Row().Style(s.Width(s.Percent(100)), s.Padding(20), s.Justify(s.Center), s.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 15)
						ui.Text("正在加载会议列表…").Style(s.FontSize(13), s.TextColor(p.Muted))
					})
					return
				}
				if len(meetings) == 0 && meetingsErr == "" {
					ui.Column().Style(s.Width(s.Percent(100)), s.Padding(22, 14), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Gap(6)).Children(func() {
						mobSVGIcon("mic", 22, p.Subtle)
						ui.Text("暂无历史会议记录").Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(p.Ink))
					})
					return
				}

				for _, mt := range meetings {
					mt := mt
					card := ui.Column().
						Key("mob-mt-"+mt.ID).
						Style(
							s.Width(s.Percent(100)),
							s.Padding(13, 14),
							s.Gap(6),
							s.Radius(14),
							s.Background(p.CardBg),
							s.BorderWidth(1),
							s.BorderColor(p.Border),
							s.Hover(s.Background(p.CardHover)),
							s.Pressed(s.Background(p.CardHover)),
							s.Cursor(s.CursorPointer),
						).
						Label("查看会议 " + mobNonEmpty(mt.Title, mt.ID))
					card.Children(func() {
						ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(mobNonEmpty(mt.Title, "未命名会议")).Style(s.FontSize(14.5), s.FontWeight(680), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if mt.DurationSeconds > 0 {
								mobBadge(fmt.Sprintf("%d 分钟", max(1, mt.DurationSeconds/60)), p.Muted, p.WellBg)
							}
							mobSVGIcon("chevron-right", 14, p.Subtle)
						})
						if mt.Summary != "" {
							ui.Text(mt.Summary).Style(s.FontSize(12.5), s.LineHeight(1.48), s.TextColor(p.Muted))
						}
						ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
							if mt.MeetingDate != "" {
								ui.Text(mt.MeetingDate).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Subtle), s.SingleLine(true))
							}
							if len(mt.ActionItems) > 0 {
								mobBadge(fmt.Sprintf("%d 项行动项", len(mt.ActionItems)), p.Orange, p.OrangeSoft)
							}
							if len(mt.Segments) > 0 {
								mobBadge(fmt.Sprintf("%d 段转写", len(mt.Segments)), p.Blue, p.BlueSoft)
							}
						})
					})
					card.OnClick(func() {
						m.triggerHaptic()
						m.openMobileMeetingDetail(mt)
					})
				}
			})
		})
}

func (m *MobileApp) renderMobileMeetingDetailPage(p theme.Palette, meetingID string, detail *api.MeetingRecord, loading bool, errMsg, activeTab string) {
	ext := m.wsExt()

	ui.ScrollView().
		Key("mob-meeting-detail-scroll").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14, 24, 14), s.Gap(11)).Children(func() {
				// Top bar: Back + Title + Refresh
				ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(8)).Children(func() {
					backBtn := ui.Row().
						Key("mob-mt-detail-back").
						Style(s.Height(36), s.Padding(0, 10), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Gap(4), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Label("返回会议列表")
					backBtn.Children(func() {
						mobSVGIcon("chevron-left", 14, p.Ink)
						ui.Text("列表").Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
					})
					backBtn.OnClick(func() {
						ext.mu.Lock()
						ext.selectedMeetingID = ""
						ext.meetingDetailErr = ""
						ext.mu.Unlock()
						m.triggerHaptic()
						m.notifyUI()
					})

					title := "会议详情"
					if detail != nil && strings.TrimSpace(detail.Title) != "" {
						title = detail.Title
					}
					ui.Text(title).Style(s.FontSize(15), s.FontWeight(700), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))

					refBtn := ui.Row().
						Key("mob-mt-detail-refresh").
						Style(s.Width(36), s.Height(36), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Label("刷新会议详情")
					refBtn.Children(func() {
						if loading {
							theme.LiveSpinner(p, 13)
						} else {
							mobSVGIcon("refresh", 14, p.Orange)
						}
					})
					refBtn.OnClick(func() {
						m.loadMobileMeetingDetailAsync(meetingID)
					})
				})

				if errMsg != "" {
					mobErrorRetryBanner(p, "mob-mt-detail-err", errMsg, func() {
						m.loadMobileMeetingDetailAsync(meetingID)
					})
				}

				if detail == nil && loading {
					ui.Row().Style(s.Width(s.Percent(100)), s.Padding(24), s.Justify(s.Center), s.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 16)
						ui.Text("正在加载会议纪要与转写…").Style(s.FontSize(13), s.TextColor(p.Muted))
					})
					return
				}
				if detail == nil {
					return
				}

				// Sub-tabs: 纪要摘要 | 行动项 | 完整转写
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(7)).Children(func() {
					tabs := []struct{ id, label string }{
						{"summary", "纪要摘要"},
						{"actions", fmt.Sprintf("行动项 (%d)", len(detail.ActionItems))},
						{"transcript", fmt.Sprintf("转写 (%d)", len(detail.Segments))},
					}
					for _, tb := range tabs {
						tb := tb
						active := activeTab == tb.id
						bg, bd, fg := p.CardBg, p.Border, p.Ink
						if active {
							bg, bd, fg = p.Orange, p.Orange, s.Hex("#FFFFFF")
						}
						btn := ui.Row().
							Key("mob-mt-tab-"+tb.id).
							Style(s.Grow(1), s.Height(36), s.Radius(10), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
							Label(tb.label)
						btn.Children(func() {
							ui.Text(tb.label).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(fg), s.SingleLine(true))
						})
						btn.OnClick(func() {
							ext.mu.Lock()
							ext.meetingDetailTab = tb.id
							ext.mu.Unlock()
							m.notifyUI()
						})
					}
				})

				switch activeTab {
				case "actions":
					if len(detail.ActionItems) == 0 {
						ui.Box().Style(s.Width(s.Percent(100)), s.Padding(16), s.Radius(13), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
							ui.Text("本次会议暂无行动项").Style(s.FontSize(13), s.TextColor(p.Muted))
						})
					} else {
						for _, ma := range detail.ActionItems {
							ma := ma
							if ma.MeetingID == "" {
								ma.MeetingID = detail.ID
							}
							if ma.MeetingTitle == "" {
								ma.MeetingTitle = detail.Title
							}
							m.renderMobileMeetingActionCard(p, ma)
						}
					}

				case "transcript":
					if len(detail.Segments) > 0 {
						for _, seg := range detail.Segments {
							seg := seg
							ui.Column().
								Key("mob-mt-seg-"+seg.ID).
								Style(s.Width(s.Percent(100)), s.Padding(10, 12), s.Gap(4), s.Radius(12), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).
								Children(func() {
									ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center)).Children(func() {
										if seg.Speaker != "" {
											mobBadge(seg.Speaker, p.Blue, p.BlueSoft)
										}
										ts := mobNonEmpty(seg.Timestamp, mobFormatDurationMMSS(seg.Seconds))
										ui.Text(ts).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.Subtle), s.SingleLine(true))
										if seg.Bookmarked {
											mobBadge("重点", p.Orange, p.OrangeSoft)
										}
									})
									ui.Text(seg.Text).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(p.Ink))
								})
						}
					} else if strings.TrimSpace(detail.Transcript) != "" {
						ui.Box().Style(s.Width(s.Percent(100)), s.Padding(13, 14), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
							ui.Text(strings.TrimSpace(detail.Transcript)).Style(s.FontSize(13), s.LineHeight(1.55), s.TextColor(p.Ink))
						})
					} else {
						ui.Box().Style(s.Width(s.Percent(100)), s.Padding(16), s.Radius(13), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
							ui.Text("本次会议暂无转写文本").Style(s.FontSize(13), s.TextColor(p.Muted))
						})
					}

				default:
					// Summary + Topics + Decisions + Risks + MinutesMarkdown
					ui.Column().Style(s.Width(s.Percent(100)), s.Padding(13, 14), s.Gap(8), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
							if detail.MeetingDate != "" {
								mobBadge(detail.MeetingDate, p.Muted, p.WellBg)
							}
							if detail.DurationSeconds > 0 {
								mobBadge(fmt.Sprintf("%d 分钟", max(1, detail.DurationSeconds/60)), p.Blue, p.BlueSoft)
							}
							if len(detail.Participants) > 0 {
								mobBadge(fmt.Sprintf("%d 位参会", len(detail.Participants)), p.Violet, p.VioletSoft)
							}
						})
						if strings.TrimSpace(detail.Summary) != "" {
							ui.Text("核心摘要").Style(s.FontSize(12.5), s.FontWeight(700), s.TextColor(p.Ink))
							ui.Text(strings.TrimSpace(detail.Summary)).Style(s.FontSize(13), s.LineHeight(1.52), s.TextColor(p.Ink))
						}
						if len(detail.Decisions) > 0 {
							ui.Text("关键决策").Style(s.FontSize(12.5), s.FontWeight(700), s.TextColor(p.Emerald))
							for _, dec := range detail.Decisions {
								ui.Text("✓ "+dec).Style(s.FontSize(12.5), s.LineHeight(1.45), s.TextColor(p.Ink))
							}
						}
						if len(detail.Risks) > 0 {
							ui.Text("风险与待决").Style(s.FontSize(12.5), s.FontWeight(700), s.TextColor(p.Red))
							for _, rk := range detail.Risks {
								ui.Text("! "+rk).Style(s.FontSize(12.5), s.LineHeight(1.45), s.TextColor(p.Ink))
							}
						}
						if len(detail.Topics) > 0 {
							ui.Text("议题分段").Style(s.FontSize(12.5), s.FontWeight(700), s.TextColor(p.Ink))
							for _, tp := range detail.Topics {
								ui.Column().Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Gap(3), s.Radius(9), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
									ui.Text(mobNonEmpty(tp.Title, "议题")).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(p.Ink))
									if tp.Detail != "" {
										ui.Text(tp.Detail).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(p.Muted))
									}
								})
							}
						}
						if strings.TrimSpace(detail.MinutesMarkdown) != "" && strings.TrimSpace(detail.MinutesMarkdown) != strings.TrimSpace(detail.Summary) {
							ui.Text("完整纪要").Style(s.FontSize(12.5), s.FontWeight(700), s.TextColor(p.Ink))
							ui.Text(strings.TrimSpace(detail.MinutesMarkdown)).Style(s.FontSize(12.5), s.LineHeight(1.52), s.TextColor(p.Muted))
						}
					})
				}
			})
		})
}

func (m *MobileApp) openMobileMeetingDetail(mt api.MeetingRecord) {
	ext := m.wsExt()
	cp := mt
	ext.mu.Lock()
	ext.selectedMeetingID = mt.ID
	ext.meetingDetail = &cp
	ext.meetingDetailErr = ""
	ext.meetingDetailTab = "summary"
	ext.mu.Unlock()
	m.notifyUI()
	m.loadMobileMeetingDetailAsync(mt.ID)
}

func (m *MobileApp) loadMobileMeetingDetailAsync(meetingID string) {
	cl := m.Client()
	if cl == nil || meetingID == "" {
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	ext.meetingDetailLoading = true
	ext.meetingDetailErr = ""
	ext.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		full, err := cl.GetMeeting(ctx, meetingID)
		ext.mu.Lock()
		ext.meetingDetailLoading = false
		if ext.selectedMeetingID != meetingID {
			ext.mu.Unlock()
			return
		}
		if err != nil {
			ext.meetingDetailErr = "加载会议详情失败：" + err.Error()
		} else {
			cp := full
			ext.meetingDetail = &cp
		}
		ext.mu.Unlock()
		m.notifyUI()
	}()
}

func (m *MobileApp) controlMobileRecordingAsync(action, mode string) {
	cl := m.Client()
	if cl == nil {
		m.pushToast("尚未连接服务端", state.ToastWarning)
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	if ext.recBusy {
		ext.mu.Unlock()
		return
	}
	ext.recBusy = true
	ext.recErr = ""
	ext.mu.Unlock()
	m.triggerHaptic()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var (
			st  api.NativeRecordingStatus
			err error
		)
		switch action {
		case "start":
			st, err = cl.StartNativeRecording(ctx, api.NativeRecordingStartRequest{Mode: mobNonEmpty(mode, "dual")})
		case "pause":
			st, err = cl.PauseNativeRecording(ctx)
		case "resume":
			st, err = cl.ResumeNativeRecording(ctx)
		case "bookmark":
			st, err = cl.BookmarkNativeRecording(ctx)
		case "stop":
			st, err = cl.StopNativeRecording(ctx)
		default:
			st, err = cl.GetNativeRecordingStatus(ctx)
		}

		ext.mu.Lock()
		ext.recBusy = false
		if err != nil {
			ext.recErr = err.Error()
			ext.mu.Unlock()
			m.pushToast("录音操作失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		cp := st
		ext.recStatus = &cp
		ext.recErr = ""
		ext.mu.Unlock()

		isRec := strings.EqualFold(st.State, "recording") || strings.EqualFold(st.State, "paused")
		if m.store != nil {
			m.store.Update(func(s *state.State) {
				s.MeetingRecording = isRec
			})
		}
		switch action {
		case "start":
			m.pushToast("已开始原生会议录音", state.ToastSuccess)
		case "pause":
			m.pushToast("已暂停录音", state.ToastInfo)
		case "resume":
			m.pushToast("已继续录音", state.ToastSuccess)
		case "bookmark":
			m.pushToast("已标记当前重点片段", state.ToastSuccess)
		case "stop":
			m.pushToast("已停止录音并保存", state.ToastSuccess)
			m.loadMobileMeetingsAsync()
			return
		}
		m.notifyUI()
	}()
}

func (m *MobileApp) loadMobileMeetingsAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()

	m.mu.Lock()
	if m.meetingsLoading {
		m.mu.Unlock()
		return
	}
	m.meetingsLoading = true
	m.mu.Unlock()

	ext.mu.Lock()
	ext.meetingsAttempted = true
	ext.meetingsErr = ""
	ext.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			items  []api.MeetingRecord
			mErr   error
			recSt  api.NativeRecordingStatus
			recErr error
			wg     sync.WaitGroup
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			items, mErr = cl.ListMeetings(ctx)
		}()
		go func() {
			defer wg.Done()
			recSt, recErr = cl.GetNativeRecordingStatus(ctx)
		}()
		wg.Wait()

		ext.mu.Lock()
		if mErr != nil {
			ext.meetingsErr = "加载会议列表失败：" + mErr.Error()
		} else {
			ext.meetingsErr = ""
		}
		if recErr == nil {
			cp := recSt
			ext.recStatus = &cp
			ext.recErr = ""
		} else {
			ext.recErr = recErr.Error()
		}
		ext.mu.Unlock()

		if recErr == nil && m.store != nil {
			isRec := strings.EqualFold(recSt.State, "recording") || strings.EqualFold(recSt.State, "paused")
			m.store.Update(func(s *state.State) {
				s.MeetingRecording = isRec
			})
		}

		m.mu.Lock()
		m.meetingsLoading = false
		if mErr == nil {
			m.meetingsLoaded = true
			m.meetings = items
		}
		m.mu.Unlock()
		m.notifyUI()
	}()
}

// =============================================================================
// 3d. Subpage: Bots & Multi-Agent Group Chat ("bots")
// =============================================================================

func (m *MobileApp) renderMoreBotsPage(p theme.Palette) {
	ext := m.wsExt()
	m.syncWorkspaceExtClient(ext)
	groupsEnabled := m.mobPluginEnabled("workspace-groups")

	m.mu.RLock()
	loaded := m.collabLoaded
	loading := m.collabLoading
	bots := append([]api.BotSummary(nil), m.bots...)
	groups := append([]api.BotGroup(nil), m.groups...)
	m.mu.RUnlock()

	ext.mu.RLock()
	attempted := ext.collabAttempted
	collabErr := ext.collabErr
	activeGroupID := ext.activeGroupID
	activeBotID := ext.activeBotID
	groupCreateOpen := ext.groupCreateOpen
	groupCreateBusy := ext.groupCreateBusy
	selectedAgents := make(map[string]bool, len(ext.groupCreateAgents))
	for k, v := range ext.groupCreateAgents {
		selectedAgents[k] = v
	}
	ext.mu.RUnlock()

	if !loaded && !loading && !attempted && m.Client() != nil {
		m.loadMobileCollabAsync()
		loading = true
	}

	// 1. Real Native Group Chat View when a group is open
	if groupsEnabled && activeGroupID != "" {
		m.renderMobileGroupChatView(p, activeGroupID, groups)
		return
	}

	// 2. Real Native Bot Dispatch View when a bot is open
	if activeBotID != "" {
		var activeBot *api.BotSummary
		for i := range bots {
			if bots[i].ID == activeBotID {
				cp := bots[i]
				activeBot = &cp
				break
			}
		}
		if activeBot != nil {
			m.renderMobileBotDispatchView(p, *activeBot)
			return
		}
	}

	// 3. Bots & Groups Directory List
	ui.ScrollView().
		Key("mob-bots-scroll").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14, 24, 14), s.Gap(12)).Children(func() {
				// Toolbar: Title + Create Group (when enabled) + Refresh
				ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(8)).Children(func() {
					hdrTitle := "专属 Bot"
					if groupsEnabled {
						hdrTitle = "Bot 与群聊"
					}
					ui.Text(hdrTitle).Style(s.FontSize(15.5), s.FontWeight(700), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					if groupsEnabled {
						newGrpBtn := ui.Row().
							Key("mob-grp-create-toggle").
							Style(s.Height(34), s.Padding(0, 10), s.Gap(4), s.Radius(10), s.Background(p.VioletSoft), s.BorderWidth(1), s.BorderColor(p.Violet.Alpha(0.5)), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
							Label("新建群聊")
						newGrpBtn.Children(func() {
							mobSVGIcon("plus", 13, p.Violet)
							ui.Text("新建群聊").Style(s.FontSize(12), s.FontWeight(680), s.TextColor(p.Violet), s.SingleLine(true))
						})
						newGrpBtn.OnClick(func() {
							ext.mu.Lock()
							ext.groupCreateOpen = !ext.groupCreateOpen
							ext.mu.Unlock()
							m.triggerHaptic()
							m.notifyUI()
						})
					}
					refBtn := ui.Row().
						Key("mob-bots-refresh").
						Style(s.Height(34), s.Padding(0, 10), s.Gap(4), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Label("刷新 Bot 与群聊")
					refBtn.Children(func() {
						if loading {
							theme.LiveSpinner(p, 13)
						} else {
							mobSVGIcon("refresh", 13.5, p.Orange)
						}
						ui.Text("刷新").Style(s.FontSize(12), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
					})
					refBtn.OnClick(func() {
						m.triggerHaptic()
						m.loadMobileCollabAsync()
					})
				})

				if collabErr != "" {
					mobErrorRetryBanner(p, "mob-bots-err", collabErr, func() {
						m.triggerHaptic()
						m.loadMobileCollabAsync()
					})
				}

				if groupsEnabled && groupCreateOpen {
					m.renderMobileCreateGroupCard(p, ext, selectedAgents, groupCreateBusy)
				}

				if loading && len(bots) == 0 && len(groups) == 0 {
					ui.Row().Style(s.Width(s.Percent(100)), s.Padding(24), s.Justify(s.Center), s.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 16)
						ui.Text("正在加载 Bot 与群聊…").Style(s.FontSize(13), s.TextColor(p.Muted))
					})
					return
				}

				if groupsEnabled {
					mobSectionTitle(p, "多智能体群聊", fmt.Sprintf("%d 个", len(groups)))
					if len(groups) == 0 {
						ui.Box().Style(s.Width(s.Percent(100)), s.Padding(14), s.Radius(13), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
							ui.Text("暂无已创建的群聊").Style(s.FontSize(13), s.TextColor(p.Muted))
						})
					} else {
						for _, grp := range groups {
							grp := grp
							card := ui.Row().
								Key("mob-grp-"+grp.ID).
								Style(
									s.Width(s.Percent(100)),
									s.MinHeight(58),
									s.Padding(12, 14),
									s.Gap(10),
									s.Align(s.Center),
									s.Radius(14),
									s.Background(p.CardBg),
									s.BorderWidth(1),
									s.BorderColor(p.Border),
									s.Hover(s.Background(p.CardHover)),
									s.Pressed(s.Background(p.CardHover)),
									s.Cursor(s.CursorPointer),
								).
								Label(grp.Name)
							card.Children(func() {
								mobSkeuoIcon("groups", "orbit", 26, p.Violet)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(grp.Name).Style(s.FontSize(14.5), s.FontWeight(680), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
									desc := mobNonEmpty(grp.Description, fmt.Sprintf("%d 位成员协同", len(grp.Members)))
									ui.Text(desc).Style(s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
								})
								if grp.ActiveSpeaker != nil || len(grp.ActiveSpeakers) > 0 {
									mobBadge("协作中", p.Blue, p.BlueSoft)
								}
								mobBadge(fmt.Sprintf("%d 人", len(grp.Members)), p.Violet, p.VioletSoft)
								mobSVGIcon("chevron-right", 14, p.Subtle)
							})
							card.OnClick(func() {
								m.triggerHaptic()
								m.openMobileGroupChat(grp)
							})
						}
					}
				}

				mobSectionTitle(p, "专属 Bot", fmt.Sprintf("%d 个", len(bots)))
				if len(bots) == 0 {
					ui.Box().Style(s.Width(s.Percent(100)), s.Padding(14), s.Radius(13), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
						ui.Text("暂无已配置的 Bot").Style(s.FontSize(13), s.TextColor(p.Muted))
					})
				} else {
					for _, bot := range bots {
						bot := bot
						disabled := bot.PluginDisabled
						borderCol := p.Border
						cardBg := p.CardBg
						if disabled {
							cardBg = p.WellBg
						}
						card := ui.Row().
							Key("mob-bot-"+bot.ID).
							Style(
								s.Width(s.Percent(100)),
								s.MinHeight(58),
								s.Padding(12, 14),
								s.Gap(10),
								s.Align(s.Center),
								s.Radius(14),
								s.Background(cardBg),
								s.BorderWidth(1),
								s.BorderColor(borderCol),
								s.Hover(s.Background(p.CardHover)),
								s.Pressed(s.Background(p.CardHover)),
								s.Cursor(s.CursorPointer),
							).
							Label(bot.Name)
						card.Children(func() {
							mobSkeuoIcon("bot", "bot", 26, p.Orange)
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text(bot.Name).Style(s.FontSize(14.5), s.FontWeight(680), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
								sub := mobNonEmpty(bot.Description, bot.DefaultModel, bot.Workspace)
								ui.Text(sub).Style(s.FontSize(12), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
							})
							if disabled {
								mobBadge("插件停用", p.Muted, p.CardActive)
							} else if bot.RunningCount > 0 {
								mobBadge("运行中", p.Blue, p.BlueSoft)
							}
							mobSVGIcon("chevron-right", 14, p.Subtle)
						})
						card.OnClick(func() {
							m.triggerHaptic()
							if bot.PluginDisabled {
								m.pushToast("该 Bot 所属插件已停用，请先在「功能与插件」中启用", state.ToastWarning)
								return
							}
							m.openMobileBotDispatch(bot)
						})
					}
				}
			})
		})
}

func (m *MobileApp) renderMobileCreateGroupCard(p theme.Palette, ext *mobWorkspaceExtraState, selected map[string]bool, busy bool) {
	var agents []api.Agent
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			for _, ag := range st.Agents {
				agents = append(agents, ag)
			}
		})
		sort.Slice(agents, func(i, j int) bool { return agents[i].ID < agents[j].ID })
	}

	ui.Column().
		Key("mob-grp-create-card").
		Style(s.Width(s.Percent(100)), s.Padding(12, 13), s.Gap(8), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1.2), s.BorderColor(p.Violet.Alpha(0.55))).
		Children(func() {
			ui.Text("新建多智能体群聊").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(p.Ink))
			ui.Row().Style(s.Width(s.Percent(100)), s.Height(38), s.Padding(0, 10), s.Radius(9), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
				ui.TextInputBase(ext.groupCreateNameSig).
					Key("mob-grp-create-name").
					Placeholder("群聊名称（如 架构评审组）").
					Style(s.Width(s.Percent(100)), s.FontSize(13), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
					FocusRing(false).
					Label("群聊名称")
			})
			ui.Row().Style(s.Width(s.Percent(100)), s.Height(36), s.Padding(0, 10), s.Radius(9), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
				ui.TextInputBase(ext.groupCreateDescSig).
					Key("mob-grp-create-desc").
					Placeholder("群聊目标/描述（可选）").
					Style(s.Width(s.Percent(100)), s.FontSize(12.5), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
					FocusRing(false).
					Label("群聊描述")
			})
			if len(agents) > 0 {
				ui.Text("选择群成员 Agent").Style(s.FontSize(11.5), s.FontWeight(620), s.TextColor(p.Muted))
				ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Wrap(true)).Children(func() {
					for _, ag := range agents {
						ag := ag
						on := selected[ag.ID]
						bg, bd, fg := p.WellBg, p.Border, p.Muted
						if on {
							bg, bd, fg = p.VioletSoft, p.Violet, p.Violet
						}
						chip := ui.Row().
							Key("mob-grp-ag-"+ag.ID).
							Style(s.Height(30), s.Padding(0, 10), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Align(s.Center), s.Cursor(s.CursorPointer)).
							Label("群成员 " + mobAgentLabel(ag, ag.ID))
						chip.Children(func() {
							ui.Text(mobAgentLabel(ag, ag.ID)).Style(s.FontSize(12), s.FontWeight(640), s.TextColor(fg), s.SingleLine(true))
						})
						chip.OnClick(func() {
							ext.mu.Lock()
							ext.groupCreateAgents[ag.ID] = !on
							ext.mu.Unlock()
							m.notifyUI()
						})
					}
				})
			}
			ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
				cancelBtn := ui.Row().
					Key("mob-grp-create-cancel").
					Style(s.Grow(1), s.Height(38), s.Radius(10), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
					Label("取消新建群聊")
				cancelBtn.Children(func() {
					ui.Text("取消").Style(s.FontSize(13), s.TextColor(p.Muted), s.SingleLine(true))
				})
				cancelBtn.OnClick(func() {
					ext.mu.Lock()
					ext.groupCreateOpen = false
					ext.mu.Unlock()
					m.notifyUI()
				})

				submitBtn := ui.Row().
					Key("mob-grp-create-submit").
					Style(s.Grow(1), s.Height(38), s.Radius(10), s.Background(p.Violet), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
					Disabled(busy).
					Label("创建群聊")
				submitBtn.Children(func() {
					ui.Text("创建群聊").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
				})
				submitBtn.OnClick(func() {
					if !busy {
						m.submitCreateMobileGroup(agents)
					}
				})
			})
		})
}

func (m *MobileApp) submitCreateMobileGroup(agents []api.Agent) {
	ext := m.wsExt()
	name := strings.TrimSpace(ext.groupCreateNameSig.Peek())
	if name == "" {
		m.pushToast("请输入群聊名称", state.ToastWarning)
		return
	}
	desc := strings.TrimSpace(ext.groupCreateDescSig.Peek())
	ext.mu.RLock()
	var members []api.BotGroupMember
	for _, ag := range agents {
		if ext.groupCreateAgents[ag.ID] {
			lbl := mobAgentLabel(ag, ag.ID)
			machineID := mobNonEmpty(ag.ConnectionID, "local")
			members = append(members, api.BotGroupMember{
				MachineID: machineID,
				AgentID:   ag.ID,
				Name:      &lbl,
			})
		}
	}
	ext.mu.RUnlock()
	if len(members) == 0 {
		m.pushToast("请至少选择 1 位群成员 Agent", state.ToastWarning)
		return
	}
	cl := m.Client()
	if cl == nil {
		m.pushToast("尚未连接服务端", state.ToastWarning)
		return
	}

	ext.mu.Lock()
	if ext.groupCreateBusy {
		ext.mu.Unlock()
		return
	}
	ext.groupCreateBusy = true
	ext.mu.Unlock()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		created, err := cl.CreateBotGroup(ctx, name, desc, members, 6)
		ext.mu.Lock()
		ext.groupCreateBusy = false
		if err == nil {
			ext.groupCreateOpen = false
			ext.groupCreateAgents = make(map[string]bool)
		}
		ext.mu.Unlock()
		if err != nil {
			m.pushToast("创建群聊失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		m.postUI(func() {
			ext.groupCreateNameSig.Set("")
			ext.groupCreateDescSig.Set("")
		})
		m.pushToast("已创建群聊："+mobNonEmpty(created.Name, name), state.ToastSuccess)
		m.loadMobileCollabAsync()
		if created.ID != "" {
			m.openMobileGroupChat(created)
		}
	}()
}

func (m *MobileApp) openMobileGroupChat(grp api.BotGroup) {
	ext := m.wsExt()
	cp := grp
	ext.mu.Lock()
	ext.activeGroupID = grp.ID
	ext.activeBotID = ""
	ext.groupDetail = &cp
	ext.groupMessages = nil
	ext.groupBlackboard = nil
	ext.groupErr = ""
	ext.groupTab = "messages"
	ext.groupTargetMemberID = ""
	ext.mu.Unlock()
	m.notifyUI()
	m.loadMobileGroupDetailAsync(grp.ID)
}

func (m *MobileApp) loadMobileGroupDetailAsync(groupID string) {
	cl := m.Client()
	if cl == nil || groupID == "" {
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	ext.groupLoading = true
	ext.groupErr = ""
	ext.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var (
			grp   api.BotGroup
			gErr  error
			msgs  []api.BotGroupMessage
			mErr  error
			bb    api.BlackboardResponse
			bbErr error
			wg    sync.WaitGroup
		)
		wg.Add(3)
		go func() {
			defer wg.Done()
			grp, gErr = cl.GetBotGroup(ctx, groupID)
		}()
		go func() {
			defer wg.Done()
			msgs, mErr = cl.ListGroupMessages(ctx, groupID)
		}()
		go func() {
			defer wg.Done()
			bb, bbErr = cl.GetBlackboard(ctx, "group:"+groupID)
		}()
		wg.Wait()

		var errs []string
		if mErr != nil {
			errs = append(errs, "群消息: "+mErr.Error())
		}
		if gErr != nil {
			errs = append(errs, "群信息: "+gErr.Error())
		}

		ext.mu.Lock()
		if ext.activeGroupID != groupID {
			ext.mu.Unlock()
			return
		}
		ext.groupLoading = false
		if gErr == nil && grp.ID != "" {
			cp := grp
			ext.groupDetail = &cp
		}
		if mErr == nil {
			ext.groupMessages = msgs
		}
		if bbErr == nil {
			ext.groupBlackboard = bb.Entries
		}
		ext.groupErr = strings.Join(errs, "；")
		ext.mu.Unlock()
		m.notifyUI()
	}()
}

func mobGroupMemberDisplayName(mem api.BotGroupMember) string {
	if mem.Name != nil && strings.TrimSpace(*mem.Name) != "" {
		return strings.TrimSpace(*mem.Name)
	}
	if mem.Alias != nil && strings.TrimSpace(*mem.Alias) != "" {
		return strings.TrimSpace(*mem.Alias)
	}
	return mobNonEmpty(mem.AgentID, mem.ID, "成员")
}

func (m *MobileApp) renderMobileGroupChatView(p theme.Palette, groupID string, listGroups []api.BotGroup) {
	ext := m.wsExt()
	ext.mu.RLock()
	var grp api.BotGroup
	if ext.groupDetail != nil && ext.groupDetail.ID == groupID {
		grp = *ext.groupDetail
	} else {
		for _, g := range listGroups {
			if g.ID == groupID {
				grp = g
				break
			}
		}
	}
	msgs := append([]api.BotGroupMessage(nil), ext.groupMessages...)
	bbItems := append([]api.BlackboardEntry(nil), ext.groupBlackboard...)
	loading := ext.groupLoading
	errMsg := ext.groupErr
	tab := mobNonEmpty(ext.groupTab, "messages")
	sending := ext.groupSending
	actionBusy := ext.groupActionBusy
	targetMemID := ext.groupTargetMemberID
	ext.mu.RUnlock()

	isRunning := grp.ActiveSpeaker != nil || len(grp.ActiveSpeakers) > 0

	ui.Column().
		Key("mob-group-chat-view-"+groupID).
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg), s.MinHeight(0)).
		Children(func() {
			// Group Header Bar
			ui.Column().
				Style(s.Width(s.Percent(100)), s.Padding(10, 14, 8, 14), s.Gap(8), s.Background(p.CardBg), s.BorderColor(p.Border), s.BorderWidth(0, 0, 1, 0), s.NoShrink(true)).
				Children(func() {
					ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(8)).Children(func() {
						backBtn := ui.Row().
							Key("mob-grp-chat-back").
							Style(s.Height(34), s.Padding(0, 10), s.Radius(9), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Gap(3), s.Cursor(s.CursorPointer), s.NoShrink(true)).
							Label("返回群聊列表")
						backBtn.Children(func() {
							mobSVGIcon("chevron-left", 14, p.Ink)
							ui.Text("返回").Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
						})
						backBtn.OnClick(func() {
							ext.mu.Lock()
							ext.activeGroupID = ""
							ext.mu.Unlock()
							m.triggerHaptic()
							m.notifyUI()
						})

						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
							ui.Text(mobNonEmpty(grp.Name, groupID)).Style(s.FontSize(14.5), s.FontWeight(700), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
							ui.Textf("%d 位成员 · %d 条消息", len(grp.Members), len(msgs)).Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true))
						})

						if isRunning {
							stopBtn := ui.Row().
								Key("mob-grp-stop").
								Style(s.Height(32), s.Padding(0, 10), s.Radius(8), s.Background(p.RedSoft), s.BorderWidth(1), s.BorderColor(p.Red), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
								Disabled(actionBusy).
								Label("停止群协作")
							stopBtn.Children(func() {
								ui.Text("停止").Style(s.FontSize(12), s.FontWeight(700), s.TextColor(p.Red), s.SingleLine(true))
							})
							stopBtn.OnClick(func() { m.actOnMobileBotGroupAsync(groupID, "stop") })
						} else if grp.StoppedAt != "" {
							retryBtn := ui.Row().
								Key("mob-grp-retry").
								Style(s.Height(32), s.Padding(0, 10), s.Radius(8), s.Background(p.BlueSoft), s.BorderWidth(1), s.BorderColor(p.Blue), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
								Disabled(actionBusy).
								Label("重试群协作")
							retryBtn.Children(func() {
								ui.Text("继续").Style(s.FontSize(12), s.FontWeight(700), s.TextColor(p.Blue), s.SingleLine(true))
							})
							retryBtn.OnClick(func() { m.actOnMobileBotGroupAsync(groupID, "retry") })
						}

						refBtn := ui.Row().
							Key("mob-grp-chat-refresh").
							Style(s.Width(34), s.Height(34), s.Radius(9), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
							Label("刷新群聊")
						refBtn.Children(func() {
							if loading {
								theme.LiveSpinner(p, 13)
							} else {
								mobSVGIcon("refresh", 14, p.Orange)
							}
						})
						refBtn.OnClick(func() {
							m.loadMobileGroupDetailAsync(groupID)
						})
					})

					// Segmented tab: 消息流 | 共享黑板 (N)
					ui.Row().Style(s.Width(s.Percent(100)), s.Gap(7)).Children(func() {
						for _, tb := range []struct{ id, label string }{
							{"messages", fmt.Sprintf("群聊消息 (%d)", len(msgs))},
							{"blackboard", fmt.Sprintf("共享黑板 (%d)", len(bbItems))},
						} {
							tb := tb
							active := tab == tb.id
							bg, bd, fg := p.WellBg, p.Border, p.Muted
							if active {
								bg, bd, fg = p.VioletSoft, p.Violet, p.Violet
							}
							btn := ui.Row().
								Key("mob-grp-tab-"+tb.id).
								Style(s.Grow(1), s.Height(32), s.Radius(9), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).
								Label(tb.label)
							btn.Children(func() {
								ui.Text(tb.label).Style(s.FontSize(12), s.FontWeight(650), s.TextColor(fg), s.SingleLine(true))
							})
							btn.OnClick(func() {
								ext.mu.Lock()
								ext.groupTab = tb.id
								ext.mu.Unlock()
								m.notifyUI()
							})
						}
					})

					// Member mention targeting chips
					if len(grp.Members) > 0 && tab == "messages" {
						ui.ScrollView().
							Key("mob-grp-members-bar").
							Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Percent(100)), s.Gap(6)).
							Scrollbars(false).
							Children(func() {
								for _, mem := range grp.Members {
									mem := mem
									mID := mobNonEmpty(mem.ID, mem.AgentID)
									mName := mobGroupMemberDisplayName(mem)
									selected := targetMemID == mID
									bg, bd, fg := p.WellBg, p.Border, p.Muted
									if selected {
										bg, bd, fg = p.OrangeSoft, p.Orange, p.Orange
									}
									chip := ui.Row().
										Key("mob-grp-mem-"+mID).
										Style(s.Height(26), s.Padding(0, 9), s.Radius(99), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd), s.Align(s.Center), s.Gap(4), s.Cursor(s.CursorPointer), s.NoShrink(true)).
										Label("指定成员 " + mName)
									chip.Children(func() {
										ui.Text("@"+mName).Style(s.FontSize(11), s.FontWeight(640), s.TextColor(fg), s.SingleLine(true))
									})
									chip.OnClick(func() {
										ext.mu.Lock()
										if ext.groupTargetMemberID == mID {
											ext.groupTargetMemberID = ""
										} else {
											ext.groupTargetMemberID = mID
										}
										ext.mu.Unlock()
										m.notifyUI()
									})
								}
							})
					}
				})

			// Scrollable body (Messages or Blackboard)
			ui.ScrollView().
				Key("mob-grp-body-scroll-"+tab).
				Style(s.Grow(1), s.Width(s.Percent(100)), s.MinHeight(0)).
				Children(func() {
					ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14, 16, 14), s.Gap(10)).Children(func() {
						if errMsg != "" {
							mobErrorRetryBanner(p, "mob-grp-detail-err", errMsg, func() {
								m.loadMobileGroupDetailAsync(groupID)
							})
						}

						if tab == "blackboard" {
							// Shared Group Blackboard panel + quick write form
							ui.Column().
								Style(s.Width(s.Percent(100)), s.Padding(10, 12), s.Gap(7), s.Radius(12), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).
								Children(func() {
									ui.Text("写入群黑板键值对").Style(s.FontSize(12), s.FontWeight(680), s.TextColor(p.Ink))
									ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6)).Children(func() {
										ui.Row().Style(s.Width(110), s.Height(36), s.Padding(0, 8), s.Radius(8), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.NoShrink(true)).Children(func() {
											ui.TextInputBase(ext.groupBBKeySig).
												Key("mob-grp-bb-key").
												Placeholder("Key").
												Style(s.Width(s.Percent(100)), s.FontSize(12), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
												FocusRing(false).
												Label("黑板键")
										})
										ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(36), s.Padding(0, 8), s.Radius(8), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
											ui.TextInputBase(ext.groupBBValSig).
												Key("mob-grp-bb-val").
												Placeholder("共享结论或状态值…").
												Style(s.Width(s.Percent(100)), s.FontSize(12), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
												FocusRing(false).
												Label("黑板值")
										})
										saveBB := ui.Row().
											Key("mob-grp-bb-save").
											Style(s.Height(36), s.Padding(0, 10), s.Radius(8), s.Background(p.Violet), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
											Label("写入黑板")
										saveBB.Children(func() {
											ui.Text("写入").Style(s.FontSize(12), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
										})
										saveBB.OnClick(func() { m.writeMobileGroupBlackboardAsync(groupID) })
									})
								})

							if len(bbItems) == 0 {
								ui.Box().Style(s.Width(s.Percent(100)), s.Padding(18), s.Radius(12), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
									ui.Text("该群聊共享黑板暂无条目。").Style(s.FontSize(13), s.TextColor(p.Muted))
								})
							} else {
								for _, item := range bbItems {
									item := item
									ui.Column().
										Key("mob-grp-bb-"+item.Key).
										Style(s.Width(s.Percent(100)), s.Padding(10, 12), s.Gap(4), s.Radius(12), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).
										Children(func() {
											ui.Text(item.Key).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(700), s.TextColor(p.Violet))
											ui.Text(mobAnyStr(item.Value)).Style(s.FontSize(12.5), s.LineHeight(1.45), s.TextColor(p.Ink))
										})
								}
							}
							return
						}

						if loading && len(msgs) == 0 {
							ui.Row().Style(s.Width(s.Percent(100)), s.Padding(24), s.Justify(s.Center), s.Gap(8)).Children(func() {
								theme.LiveSpinner(p, 16)
								ui.Text("正在拉取群聊历史消息…").Style(s.FontSize(13), s.TextColor(p.Muted))
							})
							return
						}
						if len(msgs) == 0 && errMsg == "" {
							ui.Column().Style(s.Width(s.Percent(100)), s.Padding(22, 14), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Gap(6)).Children(func() {
								mobSVGIcon("orbit", 22, p.Violet)
								ui.Text("群聊已就绪，发送第一条协同消息").Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(p.Ink))
								ui.Text("可点击上方成员标签指定回答者，或直接在下方输入消息。").Style(s.FontSize(12), s.TextColor(p.Muted))
							})
							return
						}

						for _, gm := range msgs {
							gm := gm
							isUser := strings.EqualFold(gm.SenderType, "user") || strings.EqualFold(gm.SenderType, "human")
							bg := p.CardBg
							bd := p.Border
							if isUser {
								bg = p.OrangeSoft
								bd = p.Orange.Alpha(0.45)
							}
							ui.Column().
								Key("mob-grp-msg-"+gm.ID).
								Style(s.Width(s.Percent(100)), s.Padding(11, 13), s.Gap(5), s.Radius(13), s.Background(bg), s.BorderWidth(1), s.BorderColor(bd)).
								Children(func() {
									ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center)).Children(func() {
										sender := mobNonEmpty(gm.SenderName, gm.SenderID, "成员")
										if isUser {
											sender = mobNonEmpty(gm.SenderName, "我")
											mobBadge(sender, p.Orange, p.CardBg)
										} else {
											mobBadge(sender, p.Violet, p.VioletSoft)
										}
										if gm.HopCount > 0 {
											mobBadge(fmt.Sprintf("跳数 %d", gm.HopCount), p.Muted, p.WellBg)
										}
										ui.Spacer()
										if ts := mobFormatShortTime(gm.CreatedAt); ts != "" {
											ui.Text(ts).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.Subtle), s.SingleLine(true))
										}
									})
									ui.Text(gm.Text).Style(s.FontSize(13.5), s.LineHeight(1.5), s.TextColor(p.Ink))
								})
						}
					})
				})

			// Bottom Group Message Composer Bar
			if tab == "messages" {
				ui.Row().
					Key("mob-grp-composer").
					Style(s.Width(s.Percent(100)), s.Padding(8, 12, 10, 12), s.Gap(8), s.Background(p.CardBg), s.BorderColor(p.Border), s.BorderWidth(1, 0, 0, 0), s.Align(s.Center), s.NoShrink(true)).
					Children(func() {
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(42), s.Padding(0, 12), s.Radius(12), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center)).Children(func() {
							ui.TextInputBase(ext.groupMsgDraftSig).
								Placeholder("发消息到群聊…").
								OnSubmit(func() {
									if !sending {
										m.sendMobileGroupMessageAsync(grp)
									}
								}).
								Key("mob-grp-msg-input").
								Style(s.Width(s.Percent(100)), s.FontSize(13.5), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
								FocusRing(false).
								Label("群聊消息输入框")
						})
						sendBtn := ui.Row().
							Key("mob-grp-msg-send").
							Style(s.Height(42), s.Padding(0, 14), s.Radius(12), s.Background(p.Orange), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
							Disabled(sending).
							Label("发送群消息")
						sendBtn.Children(func() {
							if sending {
								theme.LiveSpinner(p, 13)
							} else {
								ui.Text("发送").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
							}
						})
						sendBtn.OnClick(func() {
							if !sending {
								m.sendMobileGroupMessageAsync(grp)
							}
						})
					})
			}
		})
}

func (m *MobileApp) sendMobileGroupMessageAsync(grp api.BotGroup) {
	ext := m.wsExt()
	text := strings.TrimSpace(ext.groupMsgDraftSig.Peek())
	if text == "" {
		return
	}
	cl := m.Client()
	if cl == nil {
		m.pushToast("尚未连接服务端", state.ToastWarning)
		return
	}
	ext.mu.Lock()
	if ext.groupSending {
		ext.mu.Unlock()
		return
	}
	ext.groupSending = true
	targetMemID := ext.groupTargetMemberID
	ext.mu.Unlock()
	m.triggerHaptic()
	m.notifyUI()

	var mentions []string
	if targetMemID != "" {
		mentions = append(mentions, targetMemID)
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		msg, err := cl.SendGroupMessage(ctx, grp.ID, api.SendGroupMessageRequest{
			Text:           text,
			TargetMemberID: targetMemID,
			Mentions:       mentions,
		})
		ext.mu.Lock()
		ext.groupSending = false
		if err == nil {
			if msg.Text == "" {
				msg.Text = text
			}
			if msg.SenderType == "" {
				msg.SenderType = "user"
			}
			if msg.ID == "" {
				msg.ID = fmt.Sprintf("grp-msg-%d", time.Now().UnixNano())
			}
			ext.groupMessages = append(ext.groupMessages, msg)
		}
		ext.mu.Unlock()
		if err != nil {
			m.pushToast("发送群消息失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		m.postUI(func() { ext.groupMsgDraftSig.Set("") })
		m.notifyUI()
		m.loadMobileGroupDetailAsync(grp.ID)
	}()
}

func (m *MobileApp) actOnMobileBotGroupAsync(groupID, action string) {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	ext.mu.Lock()
	if ext.groupActionBusy {
		ext.mu.Unlock()
		return
	}
	ext.groupActionBusy = true
	ext.mu.Unlock()
	m.triggerHaptic()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var (
			updated api.BotGroup
			err     error
		)
		if action == "stop" {
			updated, err = cl.StopBotGroup(ctx, groupID)
		} else {
			updated, err = cl.RetryBotGroup(ctx, groupID)
		}
		ext.mu.Lock()
		ext.groupActionBusy = false
		if err == nil && updated.ID != "" {
			cp := updated
			ext.groupDetail = &cp
		}
		ext.mu.Unlock()
		if err != nil {
			m.pushToast("群聊控制失败："+err.Error(), state.ToastError)
		} else if action == "stop" {
			m.pushToast("已停止当前群聊协作", state.ToastInfo)
		} else {
			m.pushToast("已恢复群聊协作", state.ToastSuccess)
		}
		m.notifyUI()
	}()
}

func (m *MobileApp) writeMobileGroupBlackboardAsync(groupID string) {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	key := strings.TrimSpace(ext.groupBBKeySig.Peek())
	val := strings.TrimSpace(ext.groupBBValSig.Peek())
	if key == "" {
		m.pushToast("请输入黑板 Key", state.ToastWarning)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := cl.SetBlackboard(ctx, "group:"+groupID, key, val); err != nil {
			m.pushToast("写入黑板失败："+err.Error(), state.ToastError)
			return
		}
		m.postUI(func() {
			ext.groupBBKeySig.Set("")
			ext.groupBBValSig.Set("")
		})
		m.pushToast("已更新群共享黑板", state.ToastSuccess)
		m.loadMobileGroupDetailAsync(groupID)
	}()
}

func (m *MobileApp) openMobileBotDispatch(bot api.BotSummary) {
	ext := m.wsExt()
	ext.mu.Lock()
	ext.activeBotID = bot.ID
	ext.activeGroupID = ""
	ext.botInvokeErr = ""
	ext.mu.Unlock()
	m.notifyUI()
}

func (m *MobileApp) findExistingBotSessions(bot api.BotSummary) []api.Session {
	if m.store == nil {
		return nil
	}
	wsNorm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(bot.Workspace), `\`, "/"), "/")
	var matched []api.Session
	m.store.Read(func(st *state.State) {
		for _, sess := range st.Sessions {
			if sess.Archived {
				continue
			}
			sWS := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(sess.Workspace), `\`, "/"), "/")
			if (wsNorm != "" && strings.EqualFold(sWS, wsNorm)) ||
				(bot.ID != "" && (sess.ProjectID == bot.ID || strings.EqualFold(sess.AgentID, bot.ID))) ||
				(bot.Slug != "" && strings.Contains(strings.ToLower(sess.ProjectName), strings.ToLower(bot.Slug))) {
				matched = append(matched, sess)
			}
		}
	})
	sort.Slice(matched, func(i, j int) bool {
		return matched[i].UpdatedAt > matched[j].UpdatedAt
	})
	if len(matched) > 5 {
		matched = matched[:5]
	}
	return matched
}

func mobExtractInvokeSession(res map[string]any, fallbackAgentID string) (sessionID, agentID string) {
	agentID = strings.TrimSpace(fallbackAgentID)
	if res == nil {
		return "", agentID
	}
	if nested, ok := res["session"].(map[string]any); ok {
		if sid := strings.TrimSpace(mobAnyStr(nested["id"])); sid != "" {
			sessionID = sid
		}
		if aid := strings.TrimSpace(mobAnyStr(nested["agent_id"])); aid != "" {
			agentID = aid
		}
	}
	if sessionID == "" {
		sessionID = strings.TrimSpace(mobAnyStr(res["session_id"]))
	}
	if aid := strings.TrimSpace(mobAnyStr(res["agent_id"])); aid != "" {
		agentID = aid
	}
	return sessionID, agentID
}

func (m *MobileApp) renderMobileBotDispatchView(p theme.Palette, bot api.BotSummary) {
	ext := m.wsExt()
	ext.mu.RLock()
	busy := ext.botInvokeBusy
	invokeErr := ext.botInvokeErr
	ext.mu.RUnlock()

	existingSessions := m.findExistingBotSessions(bot)

	ui.ScrollView().
		Key("mob-bot-dispatch-scroll-"+bot.ID).
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14, 24, 14), s.Gap(12)).Children(func() {
				// Header
				ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(8)).Children(func() {
					backBtn := ui.Row().
						Key("mob-bot-disp-back").
						Style(s.Height(34), s.Padding(0, 10), s.Radius(9), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Gap(3), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Label("返回 Bot 列表")
					backBtn.Children(func() {
						mobSVGIcon("chevron-left", 14, p.Ink)
						ui.Text("返回").Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
					})
					backBtn.OnClick(func() {
						ext.mu.Lock()
						ext.activeBotID = ""
						ext.botInvokeErr = ""
						ext.mu.Unlock()
						m.triggerHaptic()
						m.notifyUI()
					})

					mobSkeuoIcon("bot", "bot", 24, p.Orange)
					ui.Text(bot.Name).Style(s.FontSize(15), s.FontWeight(700), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				})

				// Bot Info Card
				ui.Column().Style(s.Width(s.Percent(100)), s.Padding(12, 14), s.Gap(6), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
					if bot.Description != "" {
						ui.Text(bot.Description).Style(s.FontSize(12.5), s.LineHeight(1.48), s.TextColor(p.Muted))
					}
					ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
						if bot.DefaultAgentID != "" {
							mobBadge("引擎 "+bot.DefaultAgentID, p.Orange, p.OrangeSoft)
						}
						if bot.DefaultModel != "" {
							mobBadge(mobShortModelName(bot.DefaultModel), p.Blue, p.BlueSoft)
						}
						if bot.RunningCount > 0 {
							mobBadge(fmt.Sprintf("%d 运行中", bot.RunningCount), p.Emerald, p.EmeraldSoft)
						}
					})
				})

				// Quick Presets
				if len(bot.Presets) > 0 {
					mobSectionTitle(p, "快捷派单模板", fmt.Sprintf("%d 个", len(bot.Presets)))
					ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Wrap(true)).Children(func() {
						for _, pr := range bot.Presets {
							pr := pr
							pill := ui.Row().
								Key("mob-bot-preset-"+pr.ID).
								Style(s.Height(34), s.Padding(0, 12), s.Radius(99), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer)).
								Label("模板 " + pr.Label)
							pill.Children(func() {
								ui.Text(pr.Label).Style(s.FontSize(12), s.FontWeight(640), s.TextColor(p.Ink), s.SingleLine(true))
							})
							pill.OnClick(func() {
								if pr.Title != "" {
									ext.botTitleSig.Set(pr.Title)
								}
								ext.botPromptSig.Set(pr.Prompt)
								m.triggerHaptic()
							})
						}
					})
				}

				// Dispatch Form (POST /api/v1/bots/{id}/invoke)
				ui.Column().
					Key("mob-bot-dispatch-form").
					Style(s.Width(s.Percent(100)), s.Padding(13, 14), s.Gap(9), s.Radius(14), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.BorderStrong)).
					Children(func() {
						ui.Text("向专才 Bot 派发新任务").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(p.Ink))
						ui.Row().Style(s.Width(s.Percent(100)), s.Height(38), s.Padding(0, 10), s.Radius(9), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center)).Children(func() {
							ui.TextInputBase(ext.botTitleSig).
								Placeholder("任务标题（可选）").
								Key("mob-bot-title-input").
								Style(s.Width(s.Percent(100)), s.FontSize(13), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
								FocusRing(false).
								Label("Bot 任务标题")
						})
						ui.Box().Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Radius(9), s.Background(p.WellBg), s.BorderWidth(1), s.BorderColor(p.Border)).Children(func() {
							ui.TextAreaBase(ext.botPromptSig).
								Placeholder("描述需要该 Bot 执行的具体任务要求…").
								Lines(3, 6).
								Key("mob-bot-prompt-input").
								Style(s.Width(s.Percent(100)), s.FontSize(13), s.TextColor(p.Ink), s.PlaceholderColor(p.Subtle)).
								FocusRing(false).
								Label("Bot 任务指令")
						})
						if invokeErr != "" {
							ui.Text("派单失败："+invokeErr).Style(s.FontSize(12), s.TextColor(p.Red))
						}
						submitBtn := ui.Row().
							Key("mob-bot-invoke-btn").
							Style(s.Width(s.Percent(100)), s.Height(44), s.Radius(11), s.Background(p.Orange), s.Justify(s.Center), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
							Disabled(busy).
							Label("派发任务并打开会话")
						submitBtn.Children(func() {
							if busy {
								theme.LiveSpinner(p, 14)
								ui.Text("正在派单…").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
							} else {
								mobSVGIcon("sparkles", 15, s.Hex("#FFFFFF"))
								ui.Text("派发任务并打开会话").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
							}
						})
						submitBtn.OnClick(func() {
							if !busy {
								m.invokeMobileBotAsync(bot)
							}
						})
					})

				// Existing sessions belonging to this Bot
				if len(existingSessions) > 0 {
					mobSectionTitle(p, "该 Bot 已有会话", fmt.Sprintf("%d 个", len(existingSessions)))
					for _, sess := range existingSessions {
						sess := sess
						row := ui.Row().
							Key("mob-bot-sess-"+sess.Key()).
							Style(s.Width(s.Percent(100)), s.MinHeight(48), s.Padding(10, 12), s.Gap(8), s.Radius(12), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Align(s.Center), s.Cursor(s.CursorPointer)).
							Label("打开 Bot 会话 " + mobNonEmpty(sess.Title, sess.ID))
						row.Children(func() {
							dotCol := p.Subtle
							if sess.Status == "running" {
								dotCol = p.Emerald
							}
							theme.StatusDot(dotCol, 7)
							ui.Text(mobNonEmpty(sess.Title, sess.ID)).Style(s.FontSize(13.5), s.FontWeight(620), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							mobSVGIcon("chevron-right", 14, p.Subtle)
						})
						row.OnClick(func() {
							m.triggerHaptic()
							ext.mu.Lock()
							ext.activeBotID = ""
							ext.mu.Unlock()
							m.moreSubPage = ""
							m.activeTab = TabChat
							m.SelectSession(sess.AgentID, sess.ID)
							m.notifyUI()
						})
					}
				}
			})
		})
}

func (m *MobileApp) invokeMobileBotAsync(bot api.BotSummary) {
	ext := m.wsExt()
	prompt := strings.TrimSpace(ext.botPromptSig.Peek())
	if prompt == "" {
		m.pushToast("请输入要派发给 Bot 的任务指令", state.ToastWarning)
		return
	}
	title := strings.TrimSpace(ext.botTitleSig.Peek())
	cl := m.Client()
	if cl == nil {
		m.pushToast("尚未连接服务端", state.ToastWarning)
		return
	}

	ext.mu.Lock()
	if ext.botInvokeBusy {
		ext.mu.Unlock()
		return
	}
	ext.botInvokeBusy = true
	ext.botInvokeErr = ""
	ext.mu.Unlock()
	m.triggerHaptic()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := cl.InvokeBot(ctx, bot.ID, api.InvokeBotRequest{
			Title:   title,
			Prompt:  prompt,
			AgentID: bot.DefaultAgentID,
		})

		ext.mu.Lock()
		ext.botInvokeBusy = false
		if err != nil {
			ext.botInvokeErr = err.Error()
			ext.mu.Unlock()
			m.pushToast("Bot 派单失败："+err.Error(), state.ToastError)
			m.notifyUI()
			return
		}
		ext.activeBotID = ""
		ext.botInvokeErr = ""
		ext.mu.Unlock()

		m.postUI(func() {
			ext.botTitleSig.Set("")
			ext.botPromptSig.Set("")
		})

		sid, aid := mobExtractInvokeSession(res, bot.DefaultAgentID)
		m.pushToast("已向 Bot 派发任务："+bot.Name, state.ToastSuccess)
		if sid != "" && aid != "" {
			m.postUI(func() {
				m.moreSubPage = ""
				m.activeTab = TabChat
			})
			m.scheduleSelectSession(aid, sid)
		}
		m.loadMobileCollabAsync()
	}()
}

func (m *MobileApp) loadMobileCollabAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.wsExt()
	groupsEnabled := m.mobPluginEnabled("workspace-groups")

	m.mu.Lock()
	if m.collabLoading {
		m.mu.Unlock()
		return
	}
	m.collabLoading = true
	m.mu.Unlock()

	ext.mu.Lock()
	ext.collabAttempted = true
	ext.collabErr = ""
	ext.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			bots   []api.BotSummary
			bErr   error
			groups []api.BotGroup
			gErr   error
			wg     sync.WaitGroup
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			bots, bErr = cl.ListBots(ctx)
		}()
		if groupsEnabled {
			wg.Add(1)
			go func() {
				defer wg.Done()
				groups, gErr = cl.ListBotGroups(ctx)
			}()
		}
		wg.Wait()

		var errs []string
		if bErr != nil {
			errs = append(errs, "Bot 列表: "+bErr.Error())
		}
		if groupsEnabled && gErr != nil {
			errs = append(errs, "群聊列表: "+gErr.Error())
		}
		anyOK := bErr == nil || (groupsEnabled && gErr == nil)

		ext.mu.Lock()
		ext.collabErr = strings.Join(errs, "；")
		ext.mu.Unlock()

		m.mu.Lock()
		m.collabLoading = false
		if anyOK {
			m.collabLoaded = true
		}
		if bErr == nil {
			m.bots = bots
		}
		if groupsEnabled && gErr == nil {
			m.groups = groups
		}
		m.mu.Unlock()
		m.notifyUI()
	}()
}

// =============================================================================
// Shared Workspace Section & Formatting Helpers
// =============================================================================

func mobSectionTitle(p theme.Palette, title, right string) {
	ui.Row().Style(s.Width(s.Percent(100)), s.Padding(4, 2, 0, 2), s.Align(s.Center)).Children(func() {
		ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(700), s.TextColor(p.Muted), s.Grow(1), s.SingleLine(true))
		if right != "" {
			ui.Text(right).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Subtle), s.SingleLine(true))
		}
	})
}

func mobFormatBigTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000.0)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000.0)
	default:
		return fmt.Sprintf("%d", n)
	}
}
