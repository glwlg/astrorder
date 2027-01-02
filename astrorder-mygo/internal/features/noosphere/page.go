package noosphere

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Stable UI-thread text input signal keys for Page forms.
const (
	sigNewRealmName          = "new-realm-name"
	sigNewRealmDesc          = "new-realm-desc"
	sigIDName                = "id-name"
	sigIDOwner               = "id-owner"
	sigIDRole                = "id-role"
	sigIDTagline             = "id-tagline"
	sigIDBio                 = "id-bio"
	sigIDVoice               = "id-voice"
	sigCapTitle              = "cap-title"
	sigCapContent            = "cap-content"
	sigCapDate               = "cap-date"
	sigEditPropTitle         = "edit-prop-title"
	sigEditPropSummary       = "edit-prop-summary"
	sigMirrorPrompt          = "mirror-prompt"
	sigConstSearch           = "const-search"
	sigNewEntName            = "new-ent-name"
	sigNewEntSummary         = "new-ent-summary"
	sigEditEntSummary        = "edit-ent-summary"
	sigNewRelLabel           = "new-rel-label"
	sigCodexSearch           = "codex-search"
	sigPrTitle               = "pr-title"
	sigPrStatement           = "pr-statement"
	sigPrRationale           = "pr-rationale"
	sigCodexMemTitle         = "codex-mem-title"
	sigCodexMemContent       = "codex-mem-content"
	sigKnTitle               = "kn-title"
	sigKnSummary             = "kn-summary"
	sigKnContent             = "kn-content"
	sigNewMountLabel         = "new-mount-label"
	sigNewMountPlaybookHint  = "new-mount-playbook-hint"
	sigSelfReplyText         = "self-reply-text"
	sigFlowTopic             = "flow-topic"
	sigTravelDest            = "travel-dest"
	sigStudyTryInput         = "study-try-input"
	sigSelfDailyLimit        = "self-daily-limit"
	sigSelfNewHostedModel    = "self-new-hosted-model"
	sigSelfInboxReplyDraft   = "self-inbox-reply-draft"
	sigSelfInboxFeedbackText = "self-inbox-feedback-text"
	sigBriefingTopic         = "briefing-topic"
	sigCouncilPrompt         = "council-prompt"
	sigGWTargetName          = "gw-target-name"
	sigGWIntent              = "gw-intent"
	sigDecTitle              = "dec-title"
	sigDecVerdict            = "dec-verdict"
	sigDecStance             = "dec-stance"
	sigCalibrateLesson       = "calibrate-lesson"
	sigPFTitle               = "pf-title"
	sigPFSummary             = "pf-summary"
	sigPFProject             = "pf-project"
)

// PageCallbacks routes session jumps and chat-return actions from Noosphere Page to the host shell.
type PageCallbacks struct {
	OnOpenSession  func(agentID, sessionID string)
	OnBackToChat   func()
	OnOpenExternal func(targetURL string)
}

// Page implements the complete native MyGo Noosphere Unified Home:
// 1:1 Braun Gallery Editorial top navigation bar (总览 / 分身 / 推演 / 脉络 / 准则 + 预审),
// realm selector pills & dropdown, quick capture drawer, and all interactive workspaces.
type Page struct {
	store  *state.Store
	client *api.Client
	cb     PageCallbacks
	rev    *state.LocalRev

	// UI-thread signal registry for form text inputs (created lazily with OwnedWrite).
	textSigs map[string]*ui.Signal[string]

	// Sequence counters for dropping stale async loads.
	overviewSeq  atomic.Uint64
	codexSeq     atomic.Uint64
	selfSeq      atomic.Uint64
	councilSeq   atomic.Uint64
	preflightSeq atomic.Uint64
	conciergeSeq atomic.Uint64

	// Async domain state protected by mu.
	mu sync.RWMutex

	loadingOverview  bool
	loadingCodex     bool
	loadingSelf      bool
	loadingCouncil   bool
	loadingPreFlight bool
	loadingConcierge bool
	openingChat      bool
	busyAction       string
	lastErr          string

	loadedRealmOverview  string
	loadedRealmCodex     string
	loadedRealmSelf      string
	loadedRealmCouncil   string
	loadedRealmPreFlight   string
	initialConciergeDone   bool
	realmUserChosen        bool
	lastEventRefreshAt     time.Time
	lastEventRefreshByKind map[string]time.Time

	overview      api.NoosphereOverview
	scheduleRadar api.NoosphereScheduleRadarResponse
	concierge     api.ConciergeLiveState
	mirrorResult  *api.NoosphereMirrorResponse

	// Codex domain data
	knowledge      []api.NoosphereKnowledgeItem
	mounts         []api.NoosphereToolMount
	connectors     []api.NoosphereConnectorInfo
	capsulePreview *api.NoosphereCapsuleResponse

	// Self / Flow / Study / Boundaries / Inbox domain data
	selfState              api.NoosphereSelf
	selfFlow               api.NoosphereSelfFlow
	selfLoadedSelf         bool
	selfLoadedFlow         bool
	selfFlowErr            string
	selfErr                string
	selfUnread             int
	selfMessages           []api.NoosphereSelfMessage
	selfMsgRealms          map[string]string
	selfMsgRevision        int
	selfMsgMore            bool
	selfMsgLoading         bool
	selfMsgErr             string
	selfMsgLoadedTopic     string
	selfActionErr          string
	selfActionNotice       string
	selfImages             map[string]*selfCachedImg
	selfStudyCache         map[string]api.NoosphereStudyArtifact
	selfStudyRaw           map[string][]byte
	selfStudyErr           map[string]string
	selfStudyLoading       map[string]bool
	selfStudyTryBusy       bool
	selfStudyTryResult     string
	selfStudyTryErr        string
	selfAgentModels        map[string][]api.ModelChoice
	selfAgentModelsLoading map[string]bool
	selfAIProviders        []api.AIProviderPublic
	selfAIProvidersLoaded  bool
	selfAIProvidersLoading bool
	selfPollCancel         func()
	selfPollRealm          string
	selfInboxSending       bool
	selfInboxErr           string
	selfResetScopeDraft    bool
	decisions              api.NoosphereDecisionsResponse
	briefings              []api.NoosphereBattleBriefing
	loops                  api.NoosphereOpenLoopsResponse
	dreamRuns              []api.NoosphereDreamRun

	// Council & Ghostwrite domain data
	councilRuns      []api.NoosphereCouncilRun
	styleDNA         api.NoosphereStyleDNAProfile
	ghostwriteResult *api.NoosphereGhostwriteResponse

	// PreFlight domain data
	preflights api.NoospherePreFlightListResponse

	// Pending UI-thread form clear flags (set by async success callbacks, consumed in View).
	clearCaptureForm   bool
	clearEntityForm    bool
	clearRelationForm  bool
	clearPrincipleForm bool
	clearKnowledgeForm bool
	clearSelfReply     bool
	clearDecisionForm  bool
	clearBriefingForm  bool
	clearCouncilForm   bool
	clearPreFlightForm bool
	clearRealmForm          bool
	clearFlowTopicForm      bool
	pendingSelectEntID      string
	pendingClearSelectEntID string
	pendingCouncilID        string

	// --- UI-thread-only interactive form & view state ---
	mdOpts markdown.Options

	// Header quick drawers
	showQuickCaptureBar bool
	showAddRealmBar     bool
	newRealmNameBuf     string
	newRealmDescBuf     string
	showCapsulePreview  bool

	// Pulse forms & filters
	editingIdentity     bool
	idNameBuf           string
	idOwnerBuf          string
	idRoleBuf           string
	idTaglineBuf        string
	idBioBuf            string
	idVoiceBuf          string
	pulseLoopTab        string // owed_to_me | my_commitments | stalled_loops | delegated_loops
	pulseNudgeDrafts    map[string]string
	pulseDecisionFilter string // pending | all
	pulseBriefIndex     int
	pulseLoopShowAll    bool
	pulsePropShowAll    bool
	pulseRadarShowAll   bool
	pulseDecLimit       int

	capTitleBuf   string
	capKind       string
	capContentBuf string
	capDateBuf    string
	capTimeBlock  bool

	editPropID      string
	editPropTitle   string
	editPropSummary string

	mirrorPromptBuf string
	mirrorMode      string // local | llm

	// Constellation canvas state
	constView3D        bool
	constPanX          float32
	constPanY          float32
	constZoom          float32
	constYaw           float64
	constPitch         float64
	constSearch        string
	constHiddenLayer   map[string]bool
	constSelectedID    string
	constHoveredID     string
	constInspectorOpen bool
	constLayoutKey     string
	constLayout        stratifiedLayout
	constProjected     []projectedNode
	constLastRect      ui.Rect
	constDragActive    bool
	constDragMoved     bool
	constDragPan       bool
	constDragStartX    float32
	constDragStartY    float32
	constDragLastX     float32
	constDragLastY     float32

	showAddEntity   bool
	newEntName      string
	newEntKind      string
	newEntSummary   string
	editEntID       string
	editEntSummary  string
	showAddRelation bool
	newRelFromID    string
	newRelToID      string
	newRelLabel     string
	newRelRealmID   string

	// Codex forms & filters
	codexSection         string // all | core | knowledge | mounts
	codexSearch          string
	codexPrCatFilter     string // all | redline | heuristic | boundary | voice | value
	codexMemKindFilter   string // all | decision | insight | event | milestone | commitment | preference
	codexKnKindFilter    string // all | experience | pattern | guide | project_rule | reference
	codexMemLimit        int
	showAddPrinciple     bool
	editPrincipleID      string
	editPrincipleOrig    *api.NoospherePrinciple
	prScopeUniversal     bool
	prTitleBuf           string
	prStatementBuf       string
	prCategoryBuf        string
	prRationaleBuf       string
	showAddCodexMem      bool
	editMemID            string
	editMemOrig          *api.NoosphereMemory
	codexMemTitleBuf     string
	codexMemKindBuf      string
	codexMemContentBuf   string
	showAddKnowledge     bool
	editKnowledgeID      string
	editKnowledgeOrig    *api.NoosphereKnowledgeItem
	knExpandedID         string
	knTitleBuf           string
	knKindBuf            string
	knSummaryBuf         string
	knContentBuf         string
	showAddMount         bool
	newMountConnID       string
	newMountLabelBuf     string
	newMountAutonomy     string
	newMountResourceID   string
	newMountSubtypeID    string
	newMountTier         string
	newMountAutoMode     string
	newMountMinConfPct   int
	newMountNotifyIM     bool
	newMountPlaybookHint string
	newMountRealmID      string
	mountConfirmDelID    string

	// Flow / Self chamber forms & filters (5 classic tabs: flow | life | self | study | boundaries)
	selfSection             string // flow | life | self | study | boundaries
	selfMsgFilter           string // all | unread
	selfReplyTargetID       string
	selfReplyText           string
	flowTopicBuf            string
	flowRealmBuf            string
	flowHoursBuf            string
	flowClearConfirm        bool
	flowResearchOpen        map[string]bool
	flowResearchQuery       map[string]string
	flowResearchPage        map[string]string
	flowFeedbackOpen        map[string]bool
	flowFeedbackText        map[string]string
	flowRunsOpen            map[string]bool
	travelDestBuf           string
	lifeOnlyBookmarked      bool
	selfPreviewImg          *selfImagePreview
	studySelectedID         string
	studyTryInput           string
	studyConfirmDelID       string
	studyRunsOpen           bool
	studyRefOpen            map[string]bool
	selfLongReviewCasesOpen bool
	selfSelectedRealms      []string
	selfSelectedRealmsDirty bool
	selfSelectedSenses      []string
	selfSelectedSensesDirty bool
	selfDailyLimitBuf       string
	selfNewHostedModelBuf   string
	selfChannelTagsOpen     bool
	selfSleepHistoryOpen    bool
	selfSensesPreviewOpen   bool
	selfInboxOpen           bool
	selfInboxThreadID       string
	selfInboxThreadTitle    string
	selfInboxSelectedTopic  string
	selfInboxClearedAuto    bool
	selfInboxPinnedReplyID  string
	selfInboxReplyDraft     string
	selfInboxReplyCmdID     string
	selfInboxFeedbackOpen   bool
	selfInboxFeedbackText   string
	loopFilter              string // kept for compatibility with existing callers
	briefingKind            string // morning | evening | pre_meeting
	briefingTopicBuf        string

	// Council & Ghostwrite & Decisions forms & filters
	councilSubMode       string // council | ghostwrite | decisions
	councilPromptBuf     string
	councilSelectedRunID string
	councilReviewDays    int
	councilAllowExternal bool

	gwTargetEntID string
	gwTargetName  string
	gwRole        string // auto | leadership | team | peer | vendor | familiar
	gwChannel     string // wechat | dingtalk | email | meeting
	gwIntentBuf   string

	decFilter          string // all | pending | closed
	decReviewDays      int
	showAddDecision    bool
	decTitleBuf        string
	decVerdictBuf      string
	decStanceBuf       string
	calibrateTargetID  string
	calibrateLessonBuf string

	// PreFlight / DecisionCard forms & filters
	pfStatusFilter    string // all | pending | approved | rejected
	showNewPF         bool
	pfTitleBuf        string
	pfSummaryBuf      string
	pfProjectBuf      string
	pfAutonomyBuf     string // L2 | L3
	pfNoteByID        map[string]string
	pfExpandedDetail  map[string]bool
	pfUserInputByID   map[string]string
	pfFormValuesByID  map[string]map[string]string
	pfReasonOpenByID  map[string]bool
	pfDeferOpenByID   map[string]bool
	pfDeferReasonByID map[string]string
	pfBusyByID        map[string]string // "" | "act" | "reevaluate" | "refresh_detail"
	pfErrByID         map[string]string
}

// NewPage constructs a complete Noosphere Unified Home page bound to store, client, and callbacks.
func NewPage(store *state.Store, client *api.Client, cb PageCallbacks) *Page {
	p := &Page{
		store:                  store,
		client:                 client,
		cb:                     cb,
		rev:                    state.NewLocalRev(),
		textSigs:               make(map[string]*ui.Signal[string]),
		pulseLoopTab:           "owed_to_me",
		pulseNudgeDrafts:       make(map[string]string),
		pulseDecisionFilter:    "pending",
		capKind:                "insight",
		mirrorMode:             "local",
		constView3D:            true,
		constZoom:              1.0,
		constYaw:               0.24,
		constPitch:             -0.34,
		constHiddenLayer:       make(map[string]bool),
		newEntKind:             "project",
		codexSection:           "all",
		codexPrCatFilter:       "all",
		codexMemKindFilter:     "all",
		codexKnKindFilter:      "all",
		prCategoryBuf:          "heuristic",
		codexMemKindBuf:        "insight",
		knKindBuf:              "experience",
		newMountAutonomy:       "L2",
		newMountResourceID:     "*",
		newMountTier:           "fast",
		newMountAutoMode:       "manual",
		newMountMinConfPct:     90,
		newMountNotifyIM:       true,
		selfSection:            "flow",
		selfMsgFilter:          "all",
		flowHoursBuf:           "24",
		selfDailyLimitBuf:      "6",
		selfImages:             make(map[string]*selfCachedImg),
		selfStudyCache:         make(map[string]api.NoosphereStudyArtifact),
		selfStudyRaw:           make(map[string][]byte),
		selfStudyErr:           make(map[string]string),
		selfStudyLoading:       make(map[string]bool),
		selfAgentModels:        make(map[string][]api.ModelChoice),
		selfAgentModelsLoading: make(map[string]bool),
		flowResearchOpen:       make(map[string]bool),
		flowResearchQuery:      make(map[string]string),
		flowResearchPage:       make(map[string]string),
		flowFeedbackOpen:       make(map[string]bool),
		flowFeedbackText:       make(map[string]string),
		flowRunsOpen:           make(map[string]bool),
		studyRefOpen:           make(map[string]bool),
		loopFilter:             "all",
		briefingKind:           "morning",
		councilSubMode:         "council",
		councilReviewDays:      14,
		gwRole:                 "auto",
		gwChannel:              "wechat",
		decFilter:              "all",
		decReviewDays:          14,
		pfStatusFilter:         "all",
		pfAutonomyBuf:          "L2",
		pfNoteByID:             make(map[string]string),
		pfExpandedDetail:       make(map[string]bool),
		pfUserInputByID:        make(map[string]string),
		pfFormValuesByID:       make(map[string]map[string]string),
		pfReasonOpenByID:       make(map[string]bool),
		pfDeferOpenByID:        make(map[string]bool),
		pfDeferReasonByID:      make(map[string]string),
		pfBusyByID:             make(map[string]string),
		pfErrByID:              make(map[string]string),
	}
	return p
}

func (p *Page) localRev() *state.LocalRev {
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

func (p *Page) textSig(key string) *ui.Signal[string] {
	return p.textSigInit(key, "")
}

func (p *Page) textSigInit(key, initial string) *ui.Signal[string] {
	if p.textSigs == nil {
		p.textSigs = make(map[string]*ui.Signal[string])
	}
	if sig, ok := p.textSigs[key]; ok {
		return sig
	}
	sig := ui.NewSignal(initial).OwnedWrite()
	p.textSigs[key] = sig
	return sig
}

func (p *Page) textVal(key string) string {
	if p == nil || p.textSigs == nil {
		return ""
	}
	if sig, ok := p.textSigs[key]; ok {
		return sig.Peek()
	}
	return ""
}

func (p *Page) setTextVal(key, val string) {
	if p == nil {
		return
	}
	p.textSig(key).Set(val)
}

// SetTab switches the active Noosphere sub-tab (pulse | flow | council | constellation | codex | preflight).
func (p *Page) SetTab(tab string) {
	tab = normalizeNoosphereTab(tab)
	if p.store != nil {
		p.store.Navigate(state.RouteNoosphere, tab)
	}
}

func normalizeNoosphereTab(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case state.NoosphereTabFlow, state.NoosphereTabSelf:
		return state.NoosphereTabFlow
	case state.NoosphereTabCouncil:
		return state.NoosphereTabCouncil
	case state.NoosphereTabConstellation:
		return state.NoosphereTabConstellation
	case state.NoosphereTabCodex:
		return state.NoosphereTabCodex
	case state.NoosphereTabPreFlight, "pre-flight":
		return state.NoosphereTabPreFlight
	default:
		return state.NoosphereTabPulse
	}
}

type pageSnapshot struct {
	dark          bool
	connected     bool
	activeTab     string
	activeRealmID string
	avatarEnabled bool

	loadingOverview  bool
	loadingCodex     bool
	loadingSelf      bool
	loadingCouncil   bool
	loadingPreFlight bool
	loadingConcierge bool
	openingChat      bool
	busyAction       string
	lastErr          string

	overview      api.NoosphereOverview
	scheduleRadar api.NoosphereScheduleRadarResponse
	concierge     api.ConciergeLiveState
	mirrorResult  *api.NoosphereMirrorResponse

	knowledge      []api.NoosphereKnowledgeItem
	mounts         []api.NoosphereToolMount
	connectors     []api.NoosphereConnectorInfo
	capsulePreview *api.NoosphereCapsuleResponse

	selfState              api.NoosphereSelf
	selfFlow               api.NoosphereSelfFlow
	selfLoadedSelf         bool
	selfLoadedFlow         bool
	selfFlowErr            string
	selfErr                string
	selfUnread             int
	selfMessages           []api.NoosphereSelfMessage
	selfMsgRealms          map[string]string
	selfMsgRevision        int
	selfMsgMore            bool
	selfMsgLoading         bool
	selfMsgErr             string
	selfActionErr          string
	selfActionNotice       string
	selfImages             map[string]*selfCachedImg
	selfStudyCache         map[string]api.NoosphereStudyArtifact
	selfStudyErr           map[string]string
	selfStudyLoading       map[string]bool
	selfStudyTryBusy       bool
	selfStudyTryResult     string
	selfStudyTryErr        string
	selfAgentModels        map[string][]api.ModelChoice
	selfAgentModelsLoading map[string]bool
	selfAIProviders        []api.AIProviderPublic
	selfAIProvidersLoaded  bool
	selfInboxSending       bool
	selfInboxErr           string
	decisions              api.NoosphereDecisionsResponse
	briefings              []api.NoosphereBattleBriefing
	loops                  api.NoosphereOpenLoopsResponse
	dreamRuns              []api.NoosphereDreamRun

	councilRuns      []api.NoosphereCouncilRun
	styleDNA         api.NoosphereStyleDNAProfile
	ghostwriteResult *api.NoosphereGhostwriteResponse

	preflights api.NoospherePreFlightListResponse
	pfBusyByID map[string]string
	pfErrByID  map[string]string
}

func (p *Page) snapshot() pageSnapshot {
	var snap pageSnapshot
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			snap.dark = st.Dark
			snap.connected = st.Connected
			snap.activeRealmID = st.Noosphere.ActiveRealmID
			if st.ActiveRoute == state.RouteNoosphere && st.ActiveSubTab != "" {
				snap.activeTab = normalizeNoosphereTab(st.ActiveSubTab)
			} else if st.Noosphere.ActiveView != "" && st.Noosphere.ActiveView != state.NoosphereTabChat {
				snap.activeTab = normalizeNoosphereTab(st.Noosphere.ActiveView)
			} else {
				snap.activeTab = state.NoosphereTabPulse
			}
			if st.Noosphere.Overview != nil {
				snap.overview = *st.Noosphere.Overview
			} else if len(st.Noosphere.Glance.Realms) > 0 {
				snap.overview.Realms = append([]api.NoosphereRealm(nil), st.Noosphere.Glance.Realms...)
				snap.overview.ActiveRealmID = st.Noosphere.Glance.ActiveRealmID
			}
		})
		snap.avatarEnabled = p.store.IsPluginEnabled("workspace-noosphere-avatar")
	} else {
		snap.activeTab = state.NoosphereTabPulse
	}

	p.mu.RLock()
	snap.loadingOverview = p.loadingOverview
	snap.loadingCodex = p.loadingCodex
	snap.loadingSelf = p.loadingSelf
	snap.loadingCouncil = p.loadingCouncil
	snap.loadingPreFlight = p.loadingPreFlight
	snap.loadingConcierge = p.loadingConcierge
	snap.openingChat = p.openingChat
	snap.busyAction = p.busyAction
	snap.lastErr = p.lastErr

	if p.overview.OK || p.overview.GeneratedAt != "" || len(p.overview.Realms) > 0 || len(p.overview.Entities) > 0 || len(p.overview.Memories) > 0 || len(p.overview.Principles) > 0 || len(p.overview.Proposals) > 0 {
		snap.overview = p.overview
		snap.overview.Realms = append([]api.NoosphereRealm(nil), p.overview.Realms...)
		snap.overview.Entities = append([]api.NoosphereEntity(nil), p.overview.Entities...)
		snap.overview.Relations = append([]api.NoosphereRelation(nil), p.overview.Relations...)
		snap.overview.Memories = append([]api.NoosphereMemory(nil), p.overview.Memories...)
		snap.overview.Principles = append([]api.NoospherePrinciple(nil), p.overview.Principles...)
		snap.overview.Proposals = append([]api.NoosphereProposal(nil), p.overview.Proposals...)
		snap.overview.LiveSessions = append([]api.NoosphereLiveSessionLink(nil), p.overview.LiveSessions...)
		snap.overview.PreFlightPacks = append([]api.NoospherePreFlightPack(nil), p.overview.PreFlightPacks...)
		snap.overview.Mounts = append([]api.NoosphereToolMount(nil), p.overview.Mounts...)
	}
	snap.scheduleRadar = p.scheduleRadar
	snap.scheduleRadar.Items = append([]api.NoosphereScheduleHint(nil), p.scheduleRadar.Items...)
	snap.concierge = p.concierge
	if p.mirrorResult != nil {
		cp := *p.mirrorResult
		snap.mirrorResult = &cp
	}
	snap.knowledge = append([]api.NoosphereKnowledgeItem(nil), p.knowledge...)
	snap.mounts = append([]api.NoosphereToolMount(nil), p.mounts...)
	snap.connectors = append([]api.NoosphereConnectorInfo(nil), p.connectors...)
	if p.capsulePreview != nil {
		cp := *p.capsulePreview
		snap.capsulePreview = &cp
	}
	snap.selfState = cloneNoosphereSelf(p.selfState)
	snap.selfFlow = cloneNoosphereSelfFlow(p.selfFlow)
	snap.selfLoadedSelf = p.selfLoadedSelf
	snap.selfLoadedFlow = p.selfLoadedFlow
	snap.selfFlowErr = p.selfFlowErr
	snap.selfErr = p.selfErr
	snap.selfUnread = p.selfUnread
	snap.selfMessages = append([]api.NoosphereSelfMessage(nil), p.selfMessages...)
	if len(p.selfMsgRealms) > 0 {
		snap.selfMsgRealms = make(map[string]string, len(p.selfMsgRealms))
		for k, v := range p.selfMsgRealms {
			snap.selfMsgRealms[k] = v
		}
	}
	snap.selfMsgRevision = p.selfMsgRevision
	snap.selfMsgMore = p.selfMsgMore
	snap.selfMsgLoading = p.selfMsgLoading
	snap.selfMsgErr = p.selfMsgErr
	snap.selfActionErr = p.selfActionErr
	snap.selfActionNotice = p.selfActionNotice
	if len(p.selfImages) > 0 {
		snap.selfImages = make(map[string]*selfCachedImg, len(p.selfImages))
		for k, v := range p.selfImages {
			if v != nil {
				cp := *v
				snap.selfImages[k] = &cp
			}
		}
	}
	if len(p.selfStudyCache) > 0 {
		snap.selfStudyCache = make(map[string]api.NoosphereStudyArtifact, len(p.selfStudyCache))
		for k, v := range p.selfStudyCache {
			snap.selfStudyCache[k] = v
		}
	}
	if len(p.selfStudyErr) > 0 {
		snap.selfStudyErr = make(map[string]string, len(p.selfStudyErr))
		for k, v := range p.selfStudyErr {
			snap.selfStudyErr[k] = v
		}
	}
	if len(p.selfStudyLoading) > 0 {
		snap.selfStudyLoading = make(map[string]bool, len(p.selfStudyLoading))
		for k, v := range p.selfStudyLoading {
			snap.selfStudyLoading[k] = v
		}
	}
	snap.selfStudyTryBusy = p.selfStudyTryBusy
	snap.selfStudyTryResult = p.selfStudyTryResult
	snap.selfStudyTryErr = p.selfStudyTryErr
	if len(p.selfAgentModels) > 0 {
		snap.selfAgentModels = make(map[string][]api.ModelChoice, len(p.selfAgentModels))
		for k, v := range p.selfAgentModels {
			snap.selfAgentModels[k] = append([]api.ModelChoice(nil), v...)
		}
	}
	if len(p.selfAgentModelsLoading) > 0 {
		snap.selfAgentModelsLoading = make(map[string]bool, len(p.selfAgentModelsLoading))
		for k, v := range p.selfAgentModelsLoading {
			snap.selfAgentModelsLoading[k] = v
		}
	}
	snap.selfAIProviders = append([]api.AIProviderPublic(nil), p.selfAIProviders...)
	snap.selfAIProvidersLoaded = p.selfAIProvidersLoaded
	snap.selfInboxSending = p.selfInboxSending
	snap.selfInboxErr = p.selfInboxErr
	snap.decisions = p.decisions
	snap.decisions.Items = append([]api.NoosphereDecisionRecord(nil), p.decisions.Items...)
	snap.decisions.Due = append([]api.NoosphereDecisionRecord(nil), p.decisions.Due...)
	snap.briefings = append([]api.NoosphereBattleBriefing(nil), p.briefings...)
	snap.loops = p.loops
	snap.loops.OwedToMe = append([]api.NoosphereOpenLoop(nil), p.loops.OwedToMe...)
	snap.loops.MyCommitments = append([]api.NoosphereOpenLoop(nil), p.loops.MyCommitments...)
	snap.loops.StalledLoops = append([]api.NoosphereOpenLoop(nil), p.loops.StalledLoops...)
	snap.loops.DelegatedLoops = append([]api.NoosphereOpenLoop(nil), p.loops.DelegatedLoops...)
	snap.councilRuns = append([]api.NoosphereCouncilRun(nil), p.councilRuns...)
	snap.styleDNA = p.styleDNA
	snap.styleDNA.SignaturePhrases = append([]string(nil), p.styleDNA.SignaturePhrases...)
	snap.styleDNA.ForbiddenCliches = append([]string(nil), p.styleDNA.ForbiddenCliches...)
	snap.styleDNA.VoiceSamples = append([]api.NoosphereVoiceSample(nil), p.styleDNA.VoiceSamples...)
	if p.ghostwriteResult != nil {
		cp := *p.ghostwriteResult
		cp.Variants = append([]api.NoosphereGhostwriteVariant(nil), p.ghostwriteResult.Variants...)
		cp.ContextSignals = append([]string(nil), p.ghostwriteResult.ContextSignals...)
		cp.TriggeredRedlines = append([]string(nil), p.ghostwriteResult.TriggeredRedlines...)
		snap.ghostwriteResult = &cp
	}
	snap.dreamRuns = append([]api.NoosphereDreamRun(nil), p.dreamRuns...)
	snap.preflights = p.preflights
	snap.preflights.Items = append([]api.NoospherePreFlightPack(nil), p.preflights.Items...)
	if len(p.pfBusyByID) > 0 {
		snap.pfBusyByID = make(map[string]string, len(p.pfBusyByID))
		for k, v := range p.pfBusyByID {
			snap.pfBusyByID[k] = v
		}
	}
	if len(p.pfErrByID) > 0 {
		snap.pfErrByID = make(map[string]string, len(p.pfErrByID))
		for k, v := range p.pfErrByID {
			snap.pfErrByID[k] = v
		}
	}
	p.mu.RUnlock()

	return snap
}

func (p *Page) consumePendingUIUpdates() {
	p.mu.Lock()
	clearCap := p.clearCaptureForm
	p.clearCaptureForm = false
	clearEnt := p.clearEntityForm
	p.clearEntityForm = false
	clearRel := p.clearRelationForm
	p.clearRelationForm = false
	clearPr := p.clearPrincipleForm
	p.clearPrincipleForm = false
	clearKn := p.clearKnowledgeForm
	p.clearKnowledgeForm = false
	clearReply := p.clearSelfReply
	p.clearSelfReply = false
	clearDec := p.clearDecisionForm
	p.clearDecisionForm = false
	clearBr := p.clearBriefingForm
	p.clearBriefingForm = false
	clearCoun := p.clearCouncilForm
	p.clearCouncilForm = false
	clearPF := p.clearPreFlightForm
	p.clearPreFlightForm = false
	clearRealm := p.clearRealmForm
	p.clearRealmForm = false
	clearFlowTopic := p.clearFlowTopicForm
	p.clearFlowTopicForm = false
	resetScope := p.selfResetScopeDraft
	p.selfResetScopeDraft = false
	selEnt := p.pendingSelectEntID
	p.pendingSelectEntID = ""
	clearSelEnt := p.pendingClearSelectEntID
	p.pendingClearSelectEntID = ""
	selCouncil := p.pendingCouncilID
	p.pendingCouncilID = ""
	p.mu.Unlock()

	if clearCap {
		p.capTitleBuf = ""
		p.capContentBuf = ""
		p.capDateBuf = ""
		p.capTimeBlock = false
		p.codexMemTitleBuf = ""
		p.codexMemContentBuf = ""
		p.setTextVal(sigCapTitle, "")
		p.setTextVal(sigCapContent, "")
		p.setTextVal(sigCapDate, "")
		p.setTextVal(sigCodexMemTitle, "")
		p.setTextVal(sigCodexMemContent, "")
		p.editMemID = ""
		p.editMemOrig = nil
		p.showAddCodexMem = false
		p.showQuickCaptureBar = false
	}
	if clearEnt {
		p.newEntName = ""
		p.newEntSummary = ""
		p.setTextVal(sigNewEntName, "")
		p.setTextVal(sigNewEntSummary, "")
		p.showAddEntity = false
	}
	if clearRel {
		p.newRelToID = ""
		p.newRelLabel = ""
		p.newRelRealmID = ""
		p.setTextVal(sigNewRelLabel, "")
		p.showAddRelation = false
	}
	if clearPr {
		p.prTitleBuf = ""
		p.prStatementBuf = ""
		p.prRationaleBuf = ""
		p.setTextVal(sigPrTitle, "")
		p.setTextVal(sigPrStatement, "")
		p.setTextVal(sigPrRationale, "")
		p.editPrincipleID = ""
		p.editPrincipleOrig = nil
		p.prScopeUniversal = false
		p.showAddPrinciple = false
	}
	if clearKn {
		p.knTitleBuf = ""
		p.knSummaryBuf = ""
		p.knContentBuf = ""
		p.setTextVal(sigKnTitle, "")
		p.setTextVal(sigKnSummary, "")
		p.setTextVal(sigKnContent, "")
		p.editKnowledgeID = ""
		p.editKnowledgeOrig = nil
		p.showAddKnowledge = false
	}
	if clearReply {
		p.selfReplyText = ""
		p.selfReplyTargetID = ""
		p.selfInboxReplyDraft = ""
		p.setTextVal(sigSelfReplyText, "")
		p.setTextVal(sigSelfInboxReplyDraft, "")
		p.selfInboxReplyCmdID = ""
		p.selfInboxPinnedReplyID = ""
	}
	if clearDec {
		p.decTitleBuf = ""
		p.decVerdictBuf = ""
		p.decStanceBuf = ""
		p.setTextVal(sigDecTitle, "")
		p.setTextVal(sigDecVerdict, "")
		p.setTextVal(sigDecStance, "")
		p.showAddDecision = false
		p.calibrateTargetID = ""
		p.calibrateLessonBuf = ""
		p.setTextVal(sigCalibrateLesson, "")
	}
	if clearBr {
		p.briefingTopicBuf = ""
		p.setTextVal(sigBriefingTopic, "")
	}
	if clearCoun {
		p.councilPromptBuf = ""
		p.setTextVal(sigCouncilPrompt, "")
	}
	if clearPF {
		p.pfTitleBuf = ""
		p.pfSummaryBuf = ""
		p.pfProjectBuf = ""
		p.setTextVal(sigPFTitle, "")
		p.setTextVal(sigPFSummary, "")
		p.setTextVal(sigPFProject, "")
		p.showNewPF = false
	}
	if clearRealm {
		p.newRealmNameBuf = ""
		p.newRealmDescBuf = ""
		p.setTextVal(sigNewRealmName, "")
		p.setTextVal(sigNewRealmDesc, "")
		p.showAddRealmBar = false
	}
	if clearFlowTopic {
		p.flowTopicBuf = ""
		p.travelDestBuf = ""
		p.setTextVal(sigFlowTopic, "")
		p.setTextVal(sigTravelDest, "")
		p.flowClearConfirm = false
	}
	if resetScope {
		p.selfSelectedRealms = nil
		p.selfSelectedRealmsDirty = false
		p.selfSelectedSenses = nil
		p.selfSelectedSensesDirty = false
	}
	if selEnt != "" {
		p.constSelectedID = selEnt
	}
	if clearSelEnt != "" && p.constSelectedID == clearSelEnt {
		p.constSelectedID = ""
		p.constInspectorOpen = false
	}
	if selCouncil != "" {
		p.councilSelectedRunID = selCouncil
	}
}

// currentActiveRealmID returns the user's currently selected Realm ID ("" for panoramic 全域 view)
// so CRUD callbacks always refresh the active view without degrading panoramic mode into a single realm.
func (p *Page) currentActiveRealmID() string {
	if p == nil || p.store == nil {
		return ""
	}
	var active string
	p.store.Read(func(st *state.State) {
		active = st.Noosphere.ActiveRealmID
	})
	return active
}

// Refresh reloads the active Noosphere tab, overview, and concierge avatar state.
func (p *Page) Refresh() {
	snap := p.snapshot()
	p.loadOverview(snap.activeRealmID)
	p.loadConcierge()
	switch snap.activeTab {
	case state.NoosphereTabCodex:
		p.loadCodex(snap.activeRealmID)
	case state.NoosphereTabFlow, state.NoosphereTabSelf:
		p.loadSelfChamber(snap.activeRealmID)
	case state.NoosphereTabCouncil:
		p.loadCouncil(snap.activeRealmID)
	case state.NoosphereTabPreFlight:
		p.loadPreFlights(snap.activeRealmID)
	}
}

// HandleEvent consumes live backend noosphere.* events so decision cards,
// sentinel detail refreshes, self chamber updates, and the active tab refresh in real time.
func (p *Page) HandleEvent(ev api.EventEnvelope) {
	if p == nil || !strings.HasPrefix(ev.Type, "noosphere.") {
		return
	}
	kind := "general"
	switch {
	case strings.Contains(ev.Type, "preflight") || strings.Contains(ev.Type, "decision"):
		kind = "preflight"
	case strings.Contains(ev.Type, "self"):
		kind = "self"
	case strings.Contains(ev.Type, "council"):
		kind = "council"
	case strings.Contains(ev.Type, "knowledge") || strings.Contains(ev.Type, "codex") || strings.Contains(ev.Type, "mount"):
		kind = "codex"
	}

	now := time.Now()
	p.mu.Lock()
	if p.lastEventRefreshByKind == nil {
		p.lastEventRefreshByKind = make(map[string]time.Time)
	}
	if prev, ok := p.lastEventRefreshByKind[kind]; ok && now.Sub(prev) < 700*time.Millisecond {
		p.mu.Unlock()
		return
	}
	p.lastEventRefreshByKind[kind] = now
	p.lastEventRefreshAt = now
	p.mu.Unlock()

	snap := p.snapshot()
	activeRealm := snap.activeRealmID

	// Always keep overview synchronized (updates badge counts, pulses, proposals, constellation).
	p.loadOverview(activeRealm)

	// Refresh targeted domain + currently visible tab so no active tab goes stale on SSE events.
	refreshPreFlight := kind == "preflight" || snap.activeTab == state.NoosphereTabPreFlight
	refreshSelf := kind == "self" || snap.activeTab == state.NoosphereTabFlow || snap.activeTab == state.NoosphereTabSelf
	refreshCodex := kind == "codex" || snap.activeTab == state.NoosphereTabCodex
	refreshCouncil := kind == "council" || snap.activeTab == state.NoosphereTabCouncil

	if refreshPreFlight {
		p.loadPreFlights(activeRealm)
	}
	if refreshSelf {
		p.loadSelfChamber(activeRealm)
	}
	if refreshCodex {
		p.loadCodex(activeRealm)
	}
	if refreshCouncil {
		p.loadCouncil(activeRealm)
	}
	p.notifyUI()
}

func (p *Page) maybeAutoLoad(snap pageSnapshot) {
	if !canFetchClient(p.client) {
		return
	}
	// Match Web NoospherePage.tsx default: opening 总览 without an explicit realm defaults to realm_work
	// when realm_work exists, while explicit 全域 selection sets realmUserChosen=true.
	if snap.activeTab == state.NoosphereTabPulse && snap.activeRealmID == "" && !p.realmUserChosen {
		for _, rm := range snap.overview.Realms {
			if rm.ID == "realm_work" || strings.EqualFold(rm.Slug, "work") {
				p.selectRealmInternal(rm.ID, false)
				return
			}
		}
	}
	realmKey := "realm:" + snap.activeRealmID

	var needOverview, needConcierge, needCodex, needSelf, needCouncil, needPreFlight bool
	p.mu.Lock()
	if p.loadedRealmOverview != realmKey {
		p.loadedRealmOverview = realmKey
		needOverview = true
	}
	if !p.initialConciergeDone {
		p.initialConciergeDone = true
		needConcierge = true
	}
	if snap.activeTab == state.NoosphereTabCodex && p.loadedRealmCodex != realmKey {
		p.loadedRealmCodex = realmKey
		needCodex = true
	}
	if snap.activeTab == state.NoosphereTabFlow && p.loadedRealmSelf != realmKey {
		p.loadedRealmSelf = realmKey
		needSelf = true
	}
	if snap.activeTab == state.NoosphereTabCouncil && p.loadedRealmCouncil != realmKey {
		p.loadedRealmCouncil = realmKey
		needCouncil = true
	}
	if snap.activeTab == state.NoosphereTabPreFlight && p.loadedRealmPreFlight != realmKey {
		p.loadedRealmPreFlight = realmKey
		needPreFlight = true
	}
	p.mu.Unlock()

	if needOverview {
		p.loadOverview(snap.activeRealmID)
	}
	if needConcierge {
		p.loadConcierge()
	}
	if needCodex {
		p.loadCodex(snap.activeRealmID)
	}
	if needSelf {
		p.loadSelfChamber(snap.activeRealmID)
	}
	if needCouncil {
		p.loadCouncil(snap.activeRealmID)
	}
	if needPreFlight {
		p.loadPreFlights(snap.activeRealmID)
	}
}

func (p *Page) notifyUI() {
	if p == nil {
		return
	}
	p.localRev().Notify()
	if p.store != nil {
		p.store.Update(func(st *state.State) {})
	}
}

func (p *Page) loadOverview(realmID string) {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.overviewSeq.Add(1)
	p.mu.Lock()
	p.loadingOverview = true
	p.lastErr = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := overviewCtx()
		defer cancel()

		var (
			ov     api.NoosphereOverview
			err    error
			radar  api.NoosphereScheduleRadarResponse
			rErr   error
			loops  api.NoosphereOpenLoopsResponse
			lErr   error
			briefs []api.NoosphereBattleBriefing
			bErr   error
			decs   api.NoosphereDecisionsResponse
			dErr   error
			pfs    api.NoospherePreFlightListResponse
			pfErr  error
			mounts []api.NoosphereToolMount
			mErr   error
			conns  []api.NoosphereConnectorInfo
			cErr   error
			dRuns  []api.NoosphereDreamRun
			drErr  error
			unread int
			uErr   error
		)

		// Bounded concurrent fan-out (max 4 in-flight RPCs) eliminates 10x serial latency accumulation
		// and 15s deadline exhaustion while staying gentle on backend/browser connection pools.
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		runTask := func(fn func()) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				fn()
			}()
		}

		runTask(func() { ov, err = p.client.GetNoosphereOverview(ctx, realmID) })
		runTask(func() { radar, rErr = p.client.GetNoosphereScheduleRadar(ctx, realmID, 14) })
		runTask(func() { loops, lErr = p.client.GetNoosphereLoops(ctx, realmID) })
		runTask(func() { briefs, bErr = p.client.ListNoosphereBriefings(ctx, realmID, 8) })
		runTask(func() { decs, dErr = p.client.ListNoosphereDecisions(ctx, realmID, "") })
		runTask(func() { pfs, pfErr = p.client.ListNoospherePreFlights(ctx, realmID, "", 60) })
		runTask(func() { mounts, mErr = p.client.ListNoosphereToolMounts(ctx, realmID) })
		runTask(func() { conns, cErr = p.client.ListNoosphereConnectors(ctx) })
		runTask(func() { dRuns, drErr = p.client.ListNoosphereDreamRuns(ctx, realmID, 5) })
		runTask(func() { unread, uErr = p.client.GetNoosphereSelfUnread(ctx) })
		wg.Wait()

		if p.overviewSeq.Load() != seq {
			return
		}

		p.mu.Lock()
		p.loadingOverview = false
		if err != nil {
			p.lastErr = "加载识海总览失败: " + err.Error()
			if p.store != nil {
				p.store.PushToast(p.lastErr, state.ToastError, 3*time.Second)
			}
		} else {
			p.overview = ov
			p.lastErr = ""
			if mErr != nil {
				p.mounts = append([]api.NoosphereToolMount(nil), ov.Mounts...)
			}
			if len(ov.PreFlightPacks) > 0 && pfErr != nil {
				p.preflights = api.NoospherePreFlightListResponse{
					OK:           true,
					Items:        append([]api.NoospherePreFlightPack(nil), ov.PreFlightPacks...),
					Total:        len(ov.PreFlightPacks),
					PendingCount: ov.Stats.PendingPreFlightCount,
				}
			}
		}
		if mErr == nil {
			p.mounts = mounts
		}
		if cErr == nil {
			p.connectors = conns
		}
		if rErr == nil {
			p.scheduleRadar = radar
		}
		if lErr == nil {
			p.loops = loops
		}
		if bErr == nil {
			p.briefings = briefs
		}
		if dErr == nil {
			p.decisions = decs
		}
		if pfErr == nil {
			p.preflights = pfs
		}
		if drErr == nil && len(dRuns) > 0 {
			p.dreamRuns = dRuns
		}
		if uErr == nil {
			p.selfUnread = unread
		}
		p.mu.Unlock()

		if err == nil && p.store != nil {
			p.store.Update(func(st *state.State) {
				cp := ov
				st.Noosphere.Overview = &cp
				st.Noosphere.Glance.Realms = append([]api.NoosphereRealm(nil), ov.Realms...)
				st.Noosphere.Glance.LiveSessions = append([]api.NoosphereLiveSessionLink(nil), ov.LiveSessions...)
				st.Noosphere.Glance.MemoryCount = max(ov.Stats.MemoryCount, len(ov.Memories))
				st.Noosphere.Glance.PrincipleCount = max(ov.Stats.PrincipleCount, len(ov.Principles))
				st.Noosphere.Glance.EntityCount = max(ov.Stats.EntityCount, len(ov.Entities))
				st.Noosphere.Glance.PendingCount = countPendingProposals(ov)
				st.Noosphere.Glance.GeneratedAt = ov.GeneratedAt
				if ov.ActiveRealmID != "" && st.Noosphere.ActiveRealmID == "" {
					st.Noosphere.Glance.ActiveRealmID = ov.ActiveRealmID
				}
			})
		}
		p.localRev().Notify()
	}()
}

func (p *Page) loadConcierge() {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.conciergeSeq.Add(1)
	p.mu.Lock()
	p.loadingConcierge = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		cs, err := p.client.GetConciergeState(ctx)
		if p.conciergeSeq.Load() != seq {
			return
		}
		p.mu.Lock()
		p.loadingConcierge = false
		if err == nil {
			p.concierge = cs
		}
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) loadCodex(realmID string) {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.codexSeq.Add(1)
	p.mu.Lock()
	p.loadingCodex = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		kn, knErr := p.client.ListNoosphereKnowledge(ctx, realmID, "", "", "", 100)
		mounts, mErr := p.client.ListNoosphereToolMounts(ctx, realmID)
		conns, cErr := p.client.ListNoosphereConnectors(ctx)
		if p.codexSeq.Load() != seq {
			return
		}
		p.mu.Lock()
		p.loadingCodex = false
		if knErr == nil {
			p.knowledge = kn
		}
		if mErr == nil {
			p.mounts = mounts
		}
		if cErr == nil {
			p.connectors = conns
		}
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) loadCouncil(realmID string) {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.councilSeq.Add(1)
	p.mu.Lock()
	p.loadingCouncil = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		runs, rErr := p.client.ListNoosphereCouncilRuns(ctx, realmID, 20)
		decs, dErr := p.client.ListNoosphereDecisions(ctx, realmID, "")
		dna, dnaErr := p.client.GetNoosphereStyleDNA(ctx, realmID)
		if p.councilSeq.Load() != seq {
			return
		}
		p.mu.Lock()
		p.loadingCouncil = false
		if rErr == nil {
			p.councilRuns = runs
		}
		if dErr == nil {
			p.decisions = decs
		}
		if dnaErr == nil {
			p.styleDNA = dna
		}
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) loadSelfChamber(realmID string) {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.selfSeq.Add(1)
	p.mu.Lock()
	p.loadingSelf = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()

		selfInfo, sErr := p.client.GetNoosphereSelf(ctx)
		flowInfo, fErr := p.client.GetNoosphereSelfFlow(ctx, realmID)
		msgs, mErr := p.client.ListNoosphereSelfMessages(ctx, 0, "")
		unread, uErr := p.client.GetNoosphereSelfUnread(ctx)
		if p.selfSeq.Load() != seq {
			return
		}

		p.mu.Lock()
		p.loadingSelf = false
		if sErr == nil {
			p.selfState = selfInfo
			p.selfLoadedSelf = true
			p.selfErr = ""
		} else {
			p.selfErr = sErr.Error()
		}
		if fErr == nil {
			p.selfFlow = flowInfo
			p.selfLoadedFlow = true
			p.selfFlowErr = ""
		} else {
			p.selfFlowErr = fErr.Error()
		}
		if mErr == nil {
			p.selfMessages = msgs.Items
			p.selfMsgRealms = msgs.Realms
			p.selfMsgRevision = msgs.Revision
			p.selfMsgMore = msgs.More
			p.selfMsgErr = ""
		}
		if uErr == nil {
			p.selfUnread = unread
		} else if sErr == nil && selfInfo.UnreadCount > 0 {
			p.selfUnread = selfInfo.UnreadCount
		}
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) loadPreFlights(realmID string) {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.preflightSeq.Add(1)
	p.mu.Lock()
	p.loadingPreFlight = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.ListNoospherePreFlights(ctx, realmID, "", 50)
		if p.preflightSeq.Load() != seq {
			return
		}
		p.mu.Lock()
		p.loadingPreFlight = false
		if err == nil {
			p.preflights = res
		} else {
			p.lastErr = "加载预审列表失败: " + err.Error()
			if p.store != nil {
				p.store.PushToast(p.lastErr, state.ToastError, 3*time.Second)
			}
		}
		p.mu.Unlock()
		p.notifyUI()
	}()
}

// View renders the complete Noosphere Unified Home workbench.
func (p *Page) View() {
	c := ui.Current()
	if p == nil {
		return
	}
	if p.store != nil {
		p.store.BindUIContext(c)
	}
	rev := p.localRev()
	rev.BindUIContext(c)

	ui.Column().Key("noosphere-page-root").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).
		Children(func() {
			ui.Dynamic(func() {
				rev.Track()
				if p.store != nil {
					_ = p.store.NoosphereSig().Get()
					_ = p.store.RouteSig().Get()
					_ = p.store.DarkSig().Get()
					_ = p.store.PluginsSig().Get()
					_ = p.store.ConnectedSig().Get()
					_ = p.store.SessionsSig().Get()
				}
				p.consumePendingUIUpdates()
				snap := p.snapshot()
				pal := theme.For(snap.dark)

				p.mdOpts.Theme = theme.MarkdownTheme(pal)
				p.mdOpts.WrapCode = true
				p.mdOpts.OnLink = func(targetURL string) bool {
					targetURL = strings.TrimSpace(targetURL)
					if targetURL == "" || strings.HasPrefix(targetURL, "#") {
						return false
					}
					if p.cb.OnOpenExternal != nil {
						p.cb.OnOpenExternal(targetURL)
						return true
					}
					_ = bridge.OpenExternal(targetURL, ui.Current())
					return true
				}

				p.maybeAutoLoad(snap)

				p.renderTopHeader(pal, snap)
				if snap.activeTab != state.NoosphereTabFlow && len(snap.overview.Realms) > 0 {
					p.renderRealmStrip(pal, snap)
				}
				if p.showQuickCaptureBar {
					p.renderQuickCaptureDrawer(pal, snap)
				}
				if p.showAddRealmBar {
					p.renderAddRealmBar(pal, snap)
				}
				switch snap.activeTab {
				case state.NoosphereTabFlow:
					p.renderSelfTab(pal, snap)
				case state.NoosphereTabCouncil:
					p.renderCouncilTab(pal, snap)
				case state.NoosphereTabConstellation:
					p.renderConstellationTab(pal, snap)
				case state.NoosphereTabCodex:
					p.renderCodexTab(pal, snap)
				case state.NoosphereTabPreFlight:
					p.renderPreFlightTab(pal, snap)
				default:
					p.renderPulseTab(pal, snap)
				}
			})
		})
}

func (p *Page) countPendingPreFlights(snap pageSnapshot) int {
	if len(snap.preflights.Items) > 0 {
		n := 0
		for _, pf := range snap.preflights.Items {
			if pf.Status == "" || pf.Status == "pending" {
				n++
			}
		}
		return n
	}
	if len(snap.overview.PreFlightPacks) > 0 {
		n := 0
		for _, pf := range snap.overview.PreFlightPacks {
			if pf.Status == "" || pf.Status == "pending" {
				n++
			}
		}
		return n
	}
	if snap.preflights.PendingCount > 0 {
		return snap.preflights.PendingCount
	}
	return snap.overview.Stats.PendingPreFlightCount
}

func (p *Page) countUnreadSelf(snap pageSnapshot) int {
	if snap.selfUnread > 0 {
		return snap.selfUnread
	}
	n := 0
	for _, m := range snap.selfMessages {
		if m.ReadAt == 0 {
			n++
		}
	}
	if n > 0 {
		return n
	}
	return snap.overview.Stats.UnreadSelfMessages
}

func (p *Page) renderTopHeader(pal theme.Palette, snap pageSnapshot) {
	pendingPF := p.countPendingPreFlights(snap)
	pendingProposals := countPendingProposals(snap.overview)
	pulseBadge := pendingProposals + pendingPF
	unreadSelf := p.countUnreadSelf(snap)
	dueDecisions := len(snap.decisions.Due)
	if dueDecisions == 0 && snap.decisions.Stats.PendingDueCount > 0 {
		dueDecisions = snap.decisions.Stats.PendingDueCount
	}

	loading := snap.loadingOverview || snap.loadingCodex || snap.loadingSelf || snap.loadingCouncil || snap.loadingPreFlight

	ui.Row().Key("noosphere-top-bar").
		Style(style.Width(style.Fill), style.Height(54), style.Padding(0, 20), style.Gap(12), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.Align(style.Center), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Role(ui.RoleRegion).
		Label("识海导航栏").
		Children(func() {
			if p.cb.OnBackToChat != nil {
				backBtn := braunBtn(pal, "noo-back-chat", "arrow-left", "返回对话", toneNeutral, 28)
				backBtn.OnClick(func() {
					p.cb.OnBackToChat()
				})
			}

			// Editorial Brand Mark (3 concentric circles + 识海 / NOOSPHERE)
			ui.Row().Style(style.Gap(9), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				braunNoosphereCrest(pal, 24)
				ui.Column().Style(style.Gap(0)).Children(func() {
					ui.Text("识海").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
					ui.Text("NOOSPHERE").Style(style.Font("monospace"), style.FontSize(8.5), style.FontWeight(650), style.TextColor(nooGold(pal)), style.SingleLine(true))
				})
			})

			// Vertical hairline divider
			ui.Box().Style(style.Width(1), style.Height(22), style.Background(pal.Border), style.NoShrink(true))

			// Exact 5 spaces matching NoospherePage.tsx SPACES: 总览 / 分身 / 推演 / 脉络 / 准则
			spaces := []struct {
				id    string
				label string
				badge int
				amber bool
			}{
				{state.NoosphereTabPulse, "总览", pulseBadge, false},
				{state.NoosphereTabFlow, "分身", unreadSelf, true},
				{state.NoosphereTabCouncil, "推演", dueDecisions, true},
				{state.NoosphereTabConstellation, "脉络", 0, false},
				{state.NoosphereTabCodex, "准则", 0, false},
			}

			ui.Row().Key("noosphere-subtabs").
				Style(style.Gap(2), style.Height(54), style.Align(style.Center), style.NoShrink(true)).
				Children(func() {
					for _, sp := range spaces {
						sp := sp
						active := snap.activeTab == sp.id
						fg := pal.Muted
						weight := 500
						if active {
							fg = pal.Ink
							weight = 680
						}
						btn := ui.ButtonBase().Key("noo-subtab-"+sp.id).
							Style(style.Height(54), style.Padding(0, 12), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Role(ui.RoleTab).
							Label(sp.label)

						btn.Children(func() {
							ui.Text(sp.label).Style(style.FontSize(13.5), style.FontWeight(style.Weight(weight)), style.TextColor(fg), style.SingleLine(true))
							if sp.badge > 0 {
								bFg := pal.Orange
								bBg := pal.OrangeSoft
								if sp.amber {
									bFg = nooGold(pal)
									bBg = nooGoldSoft(pal)
								}
								ui.Box().
									Style(style.Padding(1, 6), style.Radius(99), style.Background(bBg)).
									Children(func() {
										ui.Textf("%d", sp.badge).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(bFg), style.SingleLine(true))
									})
							}
							if active {
								ui.Box().
									Style(style.Position(style.Absolute), style.Left(8), style.Right(8), style.Bottom(0), style.Height(2), style.Background(pal.Ink), style.Radius(2, 2, 0, 0))
							}
						})
						btn.OnClick(func() {
							p.SetTab(sp.id)
						})
					}
				})

			// Compact Realm Selector Dropdown (always reachable even on flow tab)
			p.renderRealmDropdown(pal, snap)

			ui.Box().Style(style.Grow(1))

			// Right-side utility actions: 快速记录 / 预审 (N) / 识海对话 / 刷新
			capTone := toneNeutral
			if p.showQuickCaptureBar {
				capTone = tonePrimary
			}
			quickCapBtn := braunBtn(pal, "noo-quick-capture", "plus", "快速记录", capTone, 30)
			quickCapBtn.OnClick(func() {
				p.showQuickCaptureBar = !p.showQuickCaptureBar
				p.bump()
			})

			pfLabel := "预审"
			if pendingPF > 0 {
				pfLabel = fmt.Sprintf("预审 (%d)", pendingPF)
			}
			pfTone := toneNeutral
			if snap.activeTab == state.NoosphereTabPreFlight || pendingPF > 0 {
				pfTone = tonePrimary
			}
			pfBtn := braunBtn(pal, "noo-subtab-preflight", "shield-alert", pfLabel, pfTone, 30)
			pfBtn.OnClick(func() {
				if snap.activeTab == state.NoosphereTabPreFlight {
					p.SetTab(state.NoosphereTabPulse)
				} else {
					p.SetTab(state.NoosphereTabPreFlight)
				}
			})

			chatBtn := braunBtn(pal, "noo-open-chat", "chat", "识海对话", toneNeutral, 30)
			chatBtn.OnClick(func() {
				p.openNoosphereChat(snap.activeRealmID)
			})

			if loading {
				theme.LiveSpinner(pal, 14)
			}
			refBtn := braunBtn(pal, "noo-refresh", "refresh", "刷新", toneNeutral, 30)
			refBtn.OnClick(func() {
				p.refreshActive(snap)
			})
		})
}

func (p *Page) renderRealmDropdown(pal theme.Palette, snap pageSnapshot) {
	realmName := "全域"
	dotCol := nooGold(pal)
	for idx, rm := range snap.overview.Realms {
		if snap.activeRealmID != "" && (rm.ID == snap.activeRealmID || strings.EqualFold(rm.Slug, snap.activeRealmID)) {
			if strings.TrimSpace(rm.Name) != "" {
				realmName = rm.Name
			} else {
				realmName = rm.ID
			}
			dotCol = realmAccentColor(pal, rm, idx)
			break
		}
	}
	if snap.activeRealmID != "" && realmName == "全域" {
		realmName = snap.activeRealmID
	}

	btn := ui.ButtonBase().Key("noo-realm-selector").
		Style(
			style.Height(28),
			style.Padding(0, 10),
			style.Gap(6),
			style.Radius(99),
			style.Background(pal.WellBg),
			style.BorderWidth(1),
			style.BorderColor(pal.Border),
			style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
			style.Align(style.Center),
			style.Cursor(style.CursorPointer),
			style.NoShrink(true),
		).Label("领域 · " + realmName).
		Tooltip("切换识海领域视图")

	btn.Children(func() {
		theme.StatusDot(dotCol, 6)
		ui.Text(realmName).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
		if ic := theme.Icon("chevron-down"); ic != nil {
			ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pal.Subtle), style.NoShrink(true))
		}
	})

	btn.PopoverMenuButton(func(m *ui.Menu) {
		m.Item("全域").Radio(snap.activeRealmID == "").OnClick(func() {
			p.selectRealm("")
		})
		if len(snap.overview.Realms) > 0 {
			m.Separator()
		}
		for _, rm := range snap.overview.Realms {
			rid := rm.ID
			rname := strings.TrimSpace(rm.Name)
			if rname == "" {
				rname = rid
			}
			m.Item(rname).Radio(snap.activeRealmID == rid).OnClick(func() {
				p.selectRealm(rid)
			})
		}
	}, popoverMenuOpts(pal))
}

// renderRealmStrip renders the Braun horizontal Realm Switcher Bar matching NoospherePage.tsx (.noo-realm-strip).
func (p *Page) renderRealmStrip(pal theme.Palette, snap pageSnapshot) {
	unreadSelf := p.countUnreadSelf(snap)

	ui.Row().Key("noosphere-realm-strip").
		Style(style.Width(style.Fill), style.Height(40), style.Padding(0, 20), style.Gap(6), style.Background(pal.CanvasBg), style.BorderColor(pal.Border), style.Align(style.Center), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Panoramic "全域" pill
			allActive := snap.activeRealmID == ""
			allAttrs := []style.Attr{
				style.Height(26),
				style.Padding(0, 11),
				style.Gap(5),
				style.Radius(99),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
				style.NoShrink(true),
				style.BorderWidth(1),
			}
			if allActive {
				allAttrs = append(allAttrs, style.Background(pal.Ink), style.BorderColor(pal.Ink))
			} else {
				allAttrs = append(allAttrs, style.Background(pal.CardBg), style.BorderColor(pal.Border), style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
			}
			allBtn := ui.ButtonBase().Key("realm-strip-all").Style(allAttrs...).Label("切换领域 · 全域")
			allBtn.Children(func() {
				txtCol := pal.Muted
				weight := 520
				if allActive {
					txtCol = pal.CardBg
					weight = 640
				}
				ui.Text("全域").Style(style.FontSize(12), style.FontWeight(style.Weight(weight)), style.TextColor(txtCol), style.SingleLine(true))
			})
			allBtn.OnClick(func() {
				p.selectRealm("")
			})

			var activeDesc string
			for idx, rm := range snap.overview.Realms {
				rm := rm
				active := snap.activeRealmID == rm.ID || (snap.activeRealmID != "" && strings.EqualFold(rm.Slug, snap.activeRealmID))
				acc := realmAccentColor(pal, rm, idx)
				rname := strings.TrimSpace(rm.Name)
				if rname == "" {
					rname = rm.ID
				}
				if active {
					activeDesc = strings.TrimSpace(rm.Description)
				}
				pillAttrs := []style.Attr{
					style.Height(26),
					style.Padding(0, 11),
					style.Gap(6),
					style.Radius(99),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.BorderWidth(1),
				}
				if active {
					pillAttrs = append(pillAttrs, style.Background(pal.CardBg), style.BorderColor(acc))
				} else {
					pillAttrs = append(pillAttrs, style.Background(pal.CardBg), style.BorderColor(pal.Border), style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
				}
				pill := ui.ButtonBase().Key("realm-strip-" + rm.ID).Style(pillAttrs...).Label("切换领域 · " + rname)
				pill.Children(func() {
					theme.StatusDot(acc, 6)
					txtCol := pal.Muted
					weight := 520
					if active {
						txtCol = pal.Ink
						weight = 640
					}
					ui.Text(rname).Style(style.FontSize(12), style.FontWeight(style.Weight(weight)), style.TextColor(txtCol), style.SingleLine(true))
				})
				pill.OnClick(func() {
					p.selectRealm(rm.ID)
				})
			}

			addRealmBtn := ui.ButtonBase().Key("realm-strip-add").
				Style(
					style.Width(26),
					style.Height(26),
					style.Radius(99),
					style.Background(pal.CardBg),
					style.BorderWidth(1),
					style.BorderColor(pal.Border),
					style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).Tooltip("新建领域").
				Label("新建领域")
			addRealmBtn.Children(func() {
				if ic := theme.Icon("plus"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(12), style.TextColor(pal.Muted))
				} else {
					ui.Text("+").Style(style.FontSize(13), style.TextColor(pal.Muted))
				}
			})
			addRealmBtn.OnClick(func() {
				p.showAddRealmBar = !p.showAddRealmBar
				p.bump()
			})

			// Self Inbox shortcut pill (matching SelfInbox button inside .noo-realm-bar)
			if unreadSelf > 0 {
				inboxPill := ui.ButtonBase().Key("realm-strip-self-inbox").
					Style(style.Height(26), style.Padding(0, 10), style.Gap(5), style.Radius(99), style.Background(nooGoldSoft(pal)), style.BorderWidth(1), style.BorderColor(nooGold(pal).Alpha(0.5)), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).Label("查看分身来信")

				inboxPill.Children(func() {
					theme.StatusDot(nooGold(pal), 6)
					ui.Textf("分身来信 %d", unreadSelf).Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(nooGold(pal)), style.SingleLine(true))
				})
				inboxPill.OnClick(func() {
					p.selfSection = "inbox"
					p.bump()
					p.SetTab(state.NoosphereTabFlow)
				})
			}

			ui.Box().Style(style.Grow(1))

			if activeDesc != "" {
				ui.Text(activeDesc).Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
			}

			// Sync memory utility pill (matching NoospherePage.tsx "同步记忆")
			syncLabel := "同步记忆"
			if snap.busyAction == "assimilate" {
				syncLabel = "同步中…"
			}
			syncBtn := ui.ButtonBase().Key("noo-assimilate-strip").
				Style(
					style.Height(26),
					style.Padding(0, 10),
					style.Gap(5),
					style.Radius(99),
					style.Background(pal.CardBg),
					style.BorderWidth(1),
					style.BorderColor(pal.Border),
					style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).Tooltip("从近期会议、待办与会话中提取待确认记忆").
				Label(syncLabel)

			syncBtn.Children(func() {
				dotC := pal.Emerald
				if snap.busyAction == "assimilate" {
					dotC = pal.Orange
				}
				theme.StatusDot(dotC, 5.5)
				ui.Text(syncLabel).Style(style.FontSize(11.5), style.FontWeight(560), style.TextColor(pal.Ink), style.SingleLine(true))
			})
			syncBtn.OnClick(func() {
				if snap.busyAction == "" {
					p.triggerAssimilate(snap.activeRealmID)
				}
			})
		})
}

func (p *Page) renderQuickCaptureDrawer(pal theme.Palette, snap pageSnapshot) {
	ui.Row().Key("noo-quick-capture-bar").
		Style(style.Width(style.Fill), style.Padding(10, 20), style.Gap(10), style.Background(pal.CardActive), style.BorderColor(pal.BorderStrong), style.Align(style.Center), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Text("快速记录").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.NoShrink(true))

			kinds := []struct{ id, label string }{
				{"decision", "决策"},
				{"insight", "洞察"},
				{"event", "事件"},
				{"commitment", "承诺"},
				{"note", "随手记"},
			}
			ui.Row().Style(style.Gap(4), style.NoShrink(true)).Children(func() {
				for _, k := range kinds {
					k := k
					braunFilterPill(pal, "qcap-kind-"+k.id, k.label, p.capKind == k.id).OnClick(func() {
						p.capKind = k.id
						p.bump()
					})
				}
			})

			ui.Box().Style(style.Width(180), style.NoShrink(true)).Children(func() {
				braunInput(pal, "qcap-title", p.textSig(sigCapTitle), "标题（可选）")
			})
			ui.Box().Style(style.Grow(1), style.MinWidth(200)).Children(func() {
				braunInput(pal, "qcap-content", p.textSig(sigCapContent), "记下一条判断、承诺、洞察或备忘…")
			})

			saveBtn := braunBtn(pal, "qcap-submit", "check", "记入识海", tonePrimary, 30)
			saveBtn.OnClick(func() {
				content := strings.TrimSpace(p.textVal(sigCapContent))
				if content == "" {
					return
				}
				title := strings.TrimSpace(p.textVal(sigCapTitle))
				if title == "" {
					title = truncateRunes(content, 28)
				}
				realmID := snap.activeRealmID
				if realmID == "" && len(snap.overview.Realms) > 0 {
					realmID = snap.overview.Realms[0].ID
				}
				p.captureMemory(api.NoosphereCaptureRequest{
					RealmID: realmID,
					Kind:    p.capKind,
					Title:   title,
					Content: content,
				})
			})
			closeBtn := braunBtn(pal, "qcap-close", "x", "收起", toneNeutral, 30)
			closeBtn.OnClick(func() {
				p.showQuickCaptureBar = false
				p.bump()
			})
		})
}

func (p *Page) renderAddRealmBar(pal theme.Palette, snap pageSnapshot) {
	ui.Row().Key("noo-add-realm-bar").
		Style(style.Width(style.Fill), style.Padding(10, 20), style.Gap(10), style.Background(pal.CardActive), style.BorderColor(pal.BorderStrong), style.Align(style.Center), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Text("新建领域").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.NoShrink(true))
			ui.Box().Style(style.Width(180), style.NoShrink(true)).Children(func() {
				braunInput(pal, "new-realm-name", p.textSig(sigNewRealmName), "领域名称（如：副业 / 家庭）")
			})
			ui.Box().Style(style.Grow(1), style.MinWidth(200)).Children(func() {
				braunInput(pal, "new-realm-desc", p.textSig(sigNewRealmDesc), "领域定位与边界说明…")
			})
			braunBtn(pal, "new-realm-save", "check", "创建领域", tonePrimary, 30).OnClick(func() {
				name := strings.TrimSpace(p.textVal(sigNewRealmName))
				if name != "" {
					p.createRealm(name, strings.TrimSpace(p.textVal(sigNewRealmDesc)))
				}
			})
			braunBtn(pal, "new-realm-cancel", "x", "取消", toneNeutral, 30).OnClick(func() {
				p.showAddRealmBar = false
				p.bump()
			})
		})
}

func (p *Page) createRealm(name, desc string) {
	rm := api.NoosphereRealm{
		Name:        name,
		Description: desc,
		Accent:      "indigo",
	}
	if !canFetchClient(p.client) {
		rm.ID = fmt.Sprintf("realm-local-%d", time.Now().UnixNano())
		p.mu.Lock()
		p.overview.Realms = append(p.overview.Realms, rm)
		p.clearRealmForm = true
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := p.client.UpsertNoosphereRealm(ctx, rm)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("创建领域失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		p.overview.Realms = append(p.overview.Realms, saved)
		p.clearRealmForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已创建领域: "+saved.Name, state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) toggleAvatarEnabled(enabled bool) {
	if p.store != nil {
		p.store.SetPluginEnabled("workspace-noosphere-avatar", enabled)
	}
	if !canFetchClient(p.client) {
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		_, err := p.client.SetNoosphereAvatarEnabled(ctx, enabled)
		if err != nil {
			if p.store != nil {
				p.store.SetPluginEnabled("workspace-noosphere-avatar", !enabled)
				p.store.PushToast("切换识海化身失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		if p.store != nil {
			msg := "已开启识海化身"
			if !enabled {
				msg = "已关闭识海化身"
			}
			p.store.PushToast(msg, state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadConcierge()
	}()
}

func (p *Page) setAvatarDisplay(mode, corner string, keepVoice bool) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.concierge.AvatarDisplayMode = mode
		p.concierge.AvatarMiniCorner = corner
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		cs, err := p.client.SetConciergeAvatarDisplay(ctx, mode, corner, keepVoice)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("切换化身形态失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		p.concierge = cs
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已切换化身形态: "+mode, state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
	}()
}

func (p *Page) selectRealm(realmID string) {
	p.selectRealmInternal(realmID, true)
}

func (p *Page) selectRealmInternal(realmID string, userInitiated bool) {
	if userInitiated {
		p.mu.Lock()
		p.realmUserChosen = true
		p.mu.Unlock()
	}
	p.pulseBriefIndex = 0
	p.councilAllowExternal = false
	// NS-08: Clear stale capsule preview and realm-scoped form/pagination state immediately on realm switch
	// so sensitive preview text from realm A never leaks into realm B.
	p.showCapsulePreview = false
	p.editPrincipleID = ""
	p.editPrincipleOrig = nil
	p.prScopeUniversal = false
	p.editMemID = ""
	p.editMemOrig = nil
	p.editKnowledgeID = ""
	p.editKnowledgeOrig = nil
	p.newRelRealmID = ""
	p.codexMemLimit = 0
	p.pulseLoopShowAll = false
	p.pulsePropShowAll = false
	p.pulseRadarShowAll = false
	p.pulseDecLimit = 0
	if p.store != nil {
		p.store.Update(func(st *state.State) {
			st.Noosphere.ActiveRealmID = realmID
			st.Noosphere.Glance.ActiveRealmID = realmID
			st.Noosphere.Glance.ActiveRealmName = ""
			for _, r := range st.Noosphere.Glance.Realms {
				if r.ID == realmID {
					st.Noosphere.Glance.ActiveRealmName = r.Name
					break
				}
			}
		})
	}
	p.mu.Lock()
	p.capsulePreview = nil
	p.mirrorResult = nil
	p.loadedRealmOverview = "realm:" + realmID
	p.loadedRealmCodex = ""
	p.loadedRealmSelf = ""
	p.loadedRealmCouncil = ""
	p.loadedRealmPreFlight = ""
	p.mu.Unlock()

	p.localRev().Notify()
	snap := p.snapshot()
	p.refreshActive(snap)
}

func (p *Page) refreshActive(snap pageSnapshot) {
	p.loadOverview(snap.activeRealmID)
	p.loadConcierge()
	switch snap.activeTab {
	case state.NoosphereTabCodex:
		p.loadCodex(snap.activeRealmID)
	case state.NoosphereTabFlow:
		p.loadSelfChamber(snap.activeRealmID)
	case state.NoosphereTabCouncil:
		p.loadCouncil(snap.activeRealmID)
	case state.NoosphereTabPreFlight:
		p.loadPreFlights(snap.activeRealmID)
	}
}

func (p *Page) renderErrorStrip(pal theme.Palette, errMsg string) {
	ui.Row().Key("noosphere-err-banner").
		Style(style.Width(style.Fill), style.Padding(7, 20), style.Gap(8), style.Align(style.Center), style.Background(pal.RedSoft), style.BorderColor(pal.Red.Alpha(0.35)), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if ic := theme.Icon("alert-triangle"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(13), style.TextColor(pal.Red))
			}
			ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(pal.Red), style.Grow(1), style.Ellipsis("…"))
			closeBtn := ui.ButtonBase().Key("noo-err-close").Style(style.Padding(2, 6), style.Radius(5), style.Cursor(style.CursorPointer)).Label("关闭提示").Children(func() {
				if ic := theme.Icon("x"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pal.Red))
				}
			})
			closeBtn.OnClick(func() {
				p.mu.Lock()
				p.lastErr = ""
				p.mu.Unlock()
				p.bump()
			})
		})
}

func (p *Page) openNoosphereChat(realmID string) {
	var (
		sessions  []api.Session
		realms    []api.NoosphereRealm
		concierge *api.ConciergeLiveState
	)
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			sessions = make([]api.Session, 0, len(st.Sessions))
			for _, s := range st.Sessions {
				sessions = append(sessions, s)
			}
			realms = append([]api.NoosphereRealm(nil), st.Noosphere.Glance.Realms...)
			if st.Noosphere.Concierge != nil {
				cp := *st.Noosphere.Concierge
				concierge = &cp
			}
		})
	}
	p.mu.RLock()
	if len(realms) == 0 {
		realms = append([]api.NoosphereRealm(nil), p.overview.Realms...)
	}
	p.mu.RUnlock()

	if canFetchClient(p.client) {
		p.mu.Lock()
		if p.openingChat {
			p.mu.Unlock()
			return
		}
		p.openingChat = true
		p.mu.Unlock()

		go func() {
			ctx, cancel := apiCtx()
			defer cancel()
			found, csPtr, ovRealms, err := p.client.LookupNoosphereChatSessionWithState(ctx, sessions, realmID)
			p.mu.Lock()
			p.openingChat = false
			p.mu.Unlock()
			if csPtr != nil && p.store != nil {
				p.store.Update(func(st *state.State) {
					cp := *csPtr
					st.Noosphere.Concierge = &cp
					st.Noosphere.ConciergeBound = csPtr.BoundMode
				})
			}
			if err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				p.dispatchOpenSession(found.AgentID, found.ID)
				p.notifyUI()
				return
			}
			effRealms := ovRealms
			if len(effRealms) == 0 {
				effRealms = realms
			}
			effConcierge := csPtr
			if effConcierge == nil {
				effConcierge = concierge
			}
			if aid, sid, ok := lookupLocalNoosphereSession(sessions, effRealms, effConcierge, realmID); ok {
				p.dispatchOpenSession(aid, sid)
				p.notifyUI()
				return
			}
			if p.store != nil {
				p.store.PushToast("未找到活跃的识海对话会话", state.ToastInfo, 3*time.Second)
			}
			p.notifyUI()
		}()
		return
	}

	if aid, sid, ok := lookupLocalNoosphereSession(sessions, realms, concierge, realmID); ok {
		p.dispatchOpenSession(aid, sid)
		return
	}
	if p.store != nil {
		p.store.PushToast("未找到活跃的识海对话会话", state.ToastInfo, 3*time.Second)
	}
}

func (p *Page) dispatchOpenSession(agentID, sessionID string) {
	if p.store != nil {
		p.store.Navigate(state.RouteChat, "")
		p.store.SetActiveSession(agentID, sessionID)
	}
	if p.cb.OnOpenSession != nil {
		p.cb.OnOpenSession(agentID, sessionID)
	}
}

func countPendingProposals(ov api.NoosphereOverview) int {
	n := 0
	for _, pr := range ov.Proposals {
		if pr.Status == "" || pr.Status == "pending" {
			n++
		}
	}
	if n > 0 {
		return n
	}
	if ov.Stats.PendingProposals > 0 {
		return ov.Stats.PendingProposals
	}
	return ov.Stats.PendingCount
}
