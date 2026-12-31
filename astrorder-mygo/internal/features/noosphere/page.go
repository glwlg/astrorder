package noosphere

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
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
	loadedRealmPreFlight string
	initialConciergeDone bool
	realmUserChosen      bool
	lastEventRefreshAt   time.Time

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
	clearRealmForm     bool
	clearFlowTopicForm bool
	pendingSelectEntID string
	pendingCouncilID   string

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

	// Codex forms & filters
	codexSection       string // all | core | knowledge | mounts
	codexSearch        string
	codexPrCatFilter   string // all | redline | heuristic | boundary | voice | value
	codexMemKindFilter string // all | decision | insight | event | milestone | commitment | preference
	codexKnKindFilter  string // all | experience | pattern | guide | project_rule | reference
	showAddPrinciple   bool
	editPrincipleID    string
	prTitleBuf         string
	prStatementBuf     string
	prCategoryBuf      string
	prRationaleBuf     string
	showAddCodexMem    bool
	editMemID          string
	codexMemTitleBuf   string
	codexMemKindBuf    string
	codexMemContentBuf string
	showAddKnowledge   bool
	editKnowledgeID    string
	knExpandedID       string
	knTitleBuf         string
	knKindBuf          string
	knSummaryBuf       string
	knContentBuf       string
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
	return &Page{
		store:               store,
		client:              client,
		cb:                  cb,
		pulseLoopTab:        "owed_to_me",
		pulseNudgeDrafts:    make(map[string]string),
		pulseDecisionFilter: "pending",
		capKind:             "insight",
		mirrorMode:          "local",
		constView3D:         true,
		constZoom:           1.0,
		constYaw:            0.24,
		constPitch:          -0.34,
		constHiddenLayer:    make(map[string]bool),
		newEntKind:          "project",
		codexSection:        "all",
		codexPrCatFilter:    "all",
		codexMemKindFilter:  "all",
		codexKnKindFilter:   "all",
		prCategoryBuf:       "heuristic",
		codexMemKindBuf:     "insight",
		knKindBuf:           "experience",
		newMountAutonomy:    "L2",
		newMountResourceID:  "*",
		newMountTier:        "fast",
		newMountAutoMode:    "manual",
		newMountMinConfPct:  90,
		newMountNotifyIM:    true,
		selfSection:             "flow",
		selfMsgFilter:           "all",
		flowHoursBuf:            "24",
		selfDailyLimitBuf:       "6",
		selfImages:              make(map[string]*selfCachedImg),
		selfStudyCache:          make(map[string]api.NoosphereStudyArtifact),
		selfStudyRaw:            make(map[string][]byte),
		selfStudyErr:            make(map[string]string),
		selfStudyLoading:        make(map[string]bool),
		selfAgentModels:         make(map[string][]api.ModelChoice),
		selfAgentModelsLoading:  make(map[string]bool),
		flowResearchOpen:        make(map[string]bool),
		flowResearchQuery:       make(map[string]string),
		flowResearchPage:        make(map[string]string),
		flowFeedbackOpen:        make(map[string]bool),
		flowFeedbackText:        make(map[string]string),
		flowRunsOpen:            make(map[string]bool),
		studyRefOpen:            make(map[string]bool),
		loopFilter:              "all",
		briefingKind:        "morning",
		councilSubMode:      "council",
		councilReviewDays:   14,
		gwRole:              "auto",
		gwChannel:           "wechat",
		decFilter:           "all",
		decReviewDays:       14,
		pfStatusFilter:      "all",
		pfAutonomyBuf:       "L2",
		pfNoteByID:          make(map[string]string),
		pfExpandedDetail:    make(map[string]bool),
		pfUserInputByID:     make(map[string]string),
		pfFormValuesByID:    make(map[string]map[string]string),
		pfReasonOpenByID:    make(map[string]bool),
		pfDeferOpenByID:     make(map[string]bool),
		pfDeferReasonByID:   make(map[string]string),
		pfBusyByID:          make(map[string]string),
		pfErrByID:           make(map[string]string),
	}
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
		p.editMemID = ""
		p.showAddCodexMem = false
		p.showQuickCaptureBar = false
	}
	if clearEnt {
		p.newEntName = ""
		p.newEntSummary = ""
		p.showAddEntity = false
	}
	if clearRel {
		p.newRelToID = ""
		p.newRelLabel = ""
		p.showAddRelation = false
	}
	if clearPr {
		p.prTitleBuf = ""
		p.prStatementBuf = ""
		p.prRationaleBuf = ""
		p.editPrincipleID = ""
		p.showAddPrinciple = false
	}
	if clearKn {
		p.knTitleBuf = ""
		p.knSummaryBuf = ""
		p.knContentBuf = ""
		p.editKnowledgeID = ""
		p.showAddKnowledge = false
	}
	if clearReply {
		p.selfReplyText = ""
		p.selfReplyTargetID = ""
		p.selfInboxReplyDraft = ""
		p.selfInboxReplyCmdID = ""
		p.selfInboxPinnedReplyID = ""
	}
	if clearDec {
		p.decTitleBuf = ""
		p.decVerdictBuf = ""
		p.decStanceBuf = ""
		p.showAddDecision = false
		p.calibrateTargetID = ""
		p.calibrateLessonBuf = ""
	}
	if clearBr {
		p.briefingTopicBuf = ""
	}
	if clearCoun {
		p.councilPromptBuf = ""
	}
	if clearPF {
		p.pfTitleBuf = ""
		p.pfSummaryBuf = ""
		p.pfProjectBuf = ""
		p.showNewPF = false
	}
	if clearRealm {
		p.newRealmNameBuf = ""
		p.newRealmDescBuf = ""
		p.showAddRealmBar = false
	}
	if clearFlowTopic {
		p.flowTopicBuf = ""
		p.travelDestBuf = ""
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
	if selCouncil != "" {
		p.councilSelectedRunID = selCouncil
	}
}

// Refresh reloads the active Noosphere tab, overview, and concierge avatar state.
func (p *Page) Refresh() {
	snap := p.snapshot()
	p.loadOverview(snap.activeRealmID, ui.Services{})
	p.loadConcierge(ui.Services{})
	switch snap.activeTab {
	case state.NoosphereTabCodex:
		p.loadCodex(snap.activeRealmID, ui.Services{})
	case state.NoosphereTabFlow:
		p.loadSelfChamber(snap.activeRealmID, ui.Services{})
	case state.NoosphereTabCouncil:
		p.loadCouncil(snap.activeRealmID, ui.Services{})
	case state.NoosphereTabPreFlight:
		p.loadPreFlights(snap.activeRealmID, ui.Services{})
	}
}

// HandleEvent consumes live backend noosphere.* events so decision cards,
// sentinel detail refreshes, and mount agreement stats update in real time.
func (p *Page) HandleEvent(ev api.EventEnvelope) {
	if p == nil || !strings.HasPrefix(ev.Type, "noosphere.") {
		return
	}
	now := time.Now()
	p.mu.Lock()
	if !p.lastEventRefreshAt.IsZero() && now.Sub(p.lastEventRefreshAt) < 700*time.Millisecond {
		p.mu.Unlock()
		return
	}
	p.lastEventRefreshAt = now
	p.mu.Unlock()

	snap := p.snapshot()
	if strings.Contains(ev.Type, "preflight") || strings.Contains(ev.Type, "decision") {
		p.loadPreFlights(snap.activeRealmID, ui.Services{})
		return
	}
	p.loadOverview(snap.activeRealmID, ui.Services{})
}

func (p *Page) maybeAutoLoad(snap pageSnapshot, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	// Match Web NoospherePage.tsx default: opening 总览 without an explicit realm defaults to realm_work
	// when realm_work exists, while explicit 全域 selection sets realmUserChosen=true.
	if snap.activeTab == state.NoosphereTabPulse && snap.activeRealmID == "" && !p.realmUserChosen {
		for _, rm := range snap.overview.Realms {
			if rm.ID == "realm_work" || strings.EqualFold(rm.Slug, "work") {
				p.selectRealmInternal(rm.ID, false, svc)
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
		p.loadOverview(snap.activeRealmID, svc)
	}
	if needConcierge {
		p.loadConcierge(svc)
	}
	if needCodex {
		p.loadCodex(snap.activeRealmID, svc)
	}
	if needSelf {
		p.loadSelfChamber(snap.activeRealmID, svc)
	}
	if needCouncil {
		p.loadCouncil(snap.activeRealmID, svc)
	}
	if needPreFlight {
		p.loadPreFlights(snap.activeRealmID, svc)
	}
}

func (p *Page) notifyUI(svc ui.Services) {
	if p.store != nil {
		p.store.Update(func(st *state.State) {})
	}
	svc.Invalidate()
}

func (p *Page) loadOverview(realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.overviewSeq.Add(1)
	p.mu.Lock()
	p.loadingOverview = true
	p.lastErr = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()

		ov, err := p.client.GetNoosphereOverview(ctx, realmID)
		radar, rErr := p.client.GetNoosphereScheduleRadar(ctx, realmID, 14)
		loops, lErr := p.client.GetNoosphereLoops(ctx, realmID)
		briefs, bErr := p.client.ListNoosphereBriefings(ctx, realmID, 8)
		decs, dErr := p.client.ListNoosphereDecisions(ctx, realmID, "")
		pfs, pfErr := p.client.ListNoospherePreFlights(ctx, realmID, "", 60)
		mounts, mErr := p.client.ListNoosphereToolMounts(ctx, realmID)
		conns, cErr := p.client.ListNoosphereConnectors(ctx)
		dRuns, drErr := p.client.ListNoosphereDreamRuns(ctx, realmID, 5)
		unread, uErr := p.client.GetNoosphereSelfUnread(ctx)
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
		} else {
			p.notifyUI(svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) loadConcierge(svc ui.Services) {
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
		p.notifyUI(svc)
	}()
}

func (p *Page) loadCodex(realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
	}()
}

func (p *Page) loadCouncil(realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
	}()
}

func (p *Page) loadSelfChamber(realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
	}()
}

func (p *Page) loadPreFlights(realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
	}()
}

// View renders the complete Noosphere Unified Home workbench.
func (p *Page) View(c *ui.Context) {
	if p == nil {
		return
	}
	p.consumePendingUIUpdates()
	snap := p.snapshot()
	pal := theme.For(snap.dark)
	svc := c.Services()

	p.mdOpts.Theme = theme.MarkdownTheme(pal)
	p.mdOpts.WrapCode = true

	p.maybeAutoLoad(snap, svc)

	ui.Column(c.Key("noosphere-page-root")).
		Fill().
		Background(pal.CanvasBg).
		Children(func() {
			p.renderTopHeader(c, pal, snap, svc)
			if snap.activeTab != state.NoosphereTabFlow && len(snap.overview.Realms) > 0 {
				p.renderRealmStrip(c, pal, snap, svc)
			}
			if p.showQuickCaptureBar {
				p.renderQuickCaptureDrawer(c, pal, snap, svc)
			}
			if p.showAddRealmBar {
				p.renderAddRealmBar(c, pal, snap, svc)
			}
			switch snap.activeTab {
			case state.NoosphereTabFlow:
				p.renderSelfTab(c, pal, snap, svc)
			case state.NoosphereTabCouncil:
				p.renderCouncilTab(c, pal, snap, svc)
			case state.NoosphereTabConstellation:
				p.renderConstellationTab(c, pal, snap, svc)
			case state.NoosphereTabCodex:
				p.renderCodexTab(c, pal, snap, svc)
			case state.NoosphereTabPreFlight:
				p.renderPreFlightTab(c, pal, snap, svc)
			default:
				p.renderPulseTab(c, pal, snap, svc)
			}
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

func (p *Page) renderTopHeader(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	pendingPF := p.countPendingPreFlights(snap)
	pendingProposals := countPendingProposals(snap.overview)
	pulseBadge := pendingProposals + pendingPF
	unreadSelf := p.countUnreadSelf(snap)
	dueDecisions := len(snap.decisions.Due)
	if dueDecisions == 0 && snap.decisions.Stats.PendingDueCount > 0 {
		dueDecisions = snap.decisions.Stats.PendingDueCount
	}

	loading := snap.loadingOverview || snap.loadingCodex || snap.loadingSelf || snap.loadingCouncil || snap.loadingPreFlight

	ui.Row(c.Key("noosphere-top-bar")).
		FillWidth().
		Height(54).
		Padding(0, 20).
		Gap(12).
		Background(pal.CardBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		AlignItems(ui.Center).
		Shrink(0).
		Role(ui.RoleRegion).
		Label("识海导航栏").
		Children(func() {
			if p.cb.OnBackToChat != nil {
				backBtn := braunBtn(c, pal, "noo-back-chat", "arrow-left", "返回对话", toneNeutral, 28)
				if backBtn.Clicked() {
					p.cb.OnBackToChat()
				}
			}

			// Editorial Brand Mark (3 concentric circles + 识海 / NOOSPHERE)
			ui.Row(c).Gap(9).AlignItems(ui.Center).Shrink(0).Children(func() {
				braunNoosphereCrest(c, pal, 24)
				ui.Column(c).Gap(0).Children(func() {
					ui.Text(c, "识海").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
					ui.Text(c, "NOOSPHERE").Font("monospace").FontSize(8.5).FontWeight(650).TextColor(nooGold(pal)).SingleLine()
				})
			})

			// Vertical hairline divider
			ui.Box(c).Width(1).Height(22).Background(pal.Border).Shrink(0)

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

			ui.Row(c.Key("noosphere-subtabs")).
				Gap(2).
				Height(54).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					for _, sp := range spaces {
						active := snap.activeTab == sp.id
						btn := ui.ButtonBase(c.Key("noo-subtab-" + sp.id)).
							Height(54).
							Padding(0, 12).
							Gap(6).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Role(ui.RoleTab).
							Label(sp.label).
							Shrink(0)
						fg := pal.Muted
						weight := 500
						if active {
							fg = pal.Ink
							weight = 680
						} else if btn.Hovered() {
							fg = pal.Ink
						}
						btn.Children(func() {
							ui.Text(c, sp.label).FontSize(13.5).FontWeight(weight).TextColor(fg).SingleLine()
							if sp.badge > 0 {
								bFg := pal.Orange
								bBg := pal.OrangeSoft
								if sp.amber {
									bFg = nooGold(pal)
									bBg = nooGoldSoft(pal)
								}
								ui.Box(c).
									Padding(1, 6).
									Radius(99).
									Background(bBg).
									Children(func() {
										ui.Text(c, fmt.Sprintf("%d", sp.badge)).Font("monospace").FontSize(10.5).FontWeight(700).TextColor(bFg).SingleLine()
									})
							}
							if active {
								ui.Box(c).
									Absolute().
									Left(8).
									Right(8).
									Bottom(0).
									Height(2).
									Radius(2, 2, 0, 0).
									Background(pal.Ink)
							}
						})
						if btn.Clicked() {
							p.SetTab(sp.id)
						}
					}
				})

			// Compact Realm Selector Dropdown (always reachable even on flow tab)
			p.renderRealmDropdown(c, pal, snap, svc)

			ui.Box(c).Grow(1)

			// Right-side utility actions: 快速记录 / 预审 (N) / 识海对话 / 刷新
			capTone := toneNeutral
			if p.showQuickCaptureBar {
				capTone = tonePrimary
			}
			quickCapBtn := braunBtn(c, pal, "noo-quick-capture", "plus", "快速记录", capTone, 30)
			if quickCapBtn.Clicked() {
				p.showQuickCaptureBar = !p.showQuickCaptureBar
			}

			pfLabel := "预审"
			if pendingPF > 0 {
				pfLabel = fmt.Sprintf("预审 (%d)", pendingPF)
			}
			pfTone := toneNeutral
			if snap.activeTab == state.NoosphereTabPreFlight || pendingPF > 0 {
				pfTone = tonePrimary
			}
			pfBtn := braunBtn(c, pal, "noo-subtab-preflight", "shield-alert", pfLabel, pfTone, 30)
			if pfBtn.Clicked() {
				if snap.activeTab == state.NoosphereTabPreFlight {
					p.SetTab(state.NoosphereTabPulse)
				} else {
					p.SetTab(state.NoosphereTabPreFlight)
				}
			}

			chatBtn := braunBtn(c, pal, "noo-open-chat", "chat", "识海对话", toneNeutral, 30)
			if chatBtn.Clicked() {
				p.openNoosphereChat(snap.activeRealmID, svc)
			}

			if loading {
				theme.LiveSpinner(c, pal, 14)
			}
			refBtn := braunBtn(c, pal, "noo-refresh", "refresh", "刷新", toneNeutral, 30)
			if refBtn.Clicked() {
				p.refreshActive(snap, svc)
			}
		})
}

func (p *Page) renderRealmDropdown(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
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

	btn := ui.ButtonBase(c.Key("noo-realm-selector")).
		Height(28).
		Padding(0, 10).
		Gap(6).
		Radius(99).
		Background(pal.WellBg).
		Border(1, pal.Border).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label("领域 · " + realmName).
		Tooltip("切换识海领域视图").
		Shrink(0)
	if btn.Hovered() {
		btn.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	btn.Children(func() {
		theme.StatusDot(c, dotCol, 6)
		ui.Text(c, realmName).FontSize(12).FontWeight(600).TextColor(pal.Ink).SingleLine()
		if ic := theme.Icon("chevron-down"); ic != nil {
			ui.Icon(c, ic).FontSize(11).TextColor(pal.Subtle).Shrink(0)
		}
	})

	btn.PopoverMenuButton(func(m *ui.Menu) {
		if m.Item("全域").Radio(snap.activeRealmID == "").Chosen() {
			p.selectRealm("", svc)
		}
		if len(snap.overview.Realms) > 0 {
			m.Separator()
		}
		for _, rm := range snap.overview.Realms {
			rid := rm.ID
			rname := strings.TrimSpace(rm.Name)
			if rname == "" {
				rname = rid
			}
			if m.Item(rname).Radio(snap.activeRealmID == rid).Chosen() {
				p.selectRealm(rid, svc)
			}
		}
	}, popoverMenuOpts(pal))
}

// renderRealmStrip renders the Braun horizontal Realm Switcher Bar matching NoospherePage.tsx (.noo-realm-strip).
func (p *Page) renderRealmStrip(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	unreadSelf := p.countUnreadSelf(snap)

	ui.Row(c.Key("noosphere-realm-strip")).
		FillWidth().
		Height(40).
		Padding(0, 20).
		Gap(6).
		Background(pal.CanvasBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			// Panoramic "全域" pill
			allActive := snap.activeRealmID == ""
			allBtn := ui.ButtonBase(c.Key("realm-strip-all")).
				Height(26).
				Padding(0, 11).
				Gap(5).
				Radius(99).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("切换领域 · 全域").
				Shrink(0)
			if allActive {
				allBtn.Background(pal.Ink).Border(1, pal.Ink)
			} else if allBtn.Hovered() {
				allBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
			} else {
				allBtn.Background(pal.CardBg).Border(1, pal.Border)
			}
			allBtn.Children(func() {
				txtCol := pal.Muted
				weight := 520
				if allActive {
					txtCol = pal.CardBg
					weight = 640
				}
				ui.Text(c, "全域").FontSize(12).FontWeight(weight).TextColor(txtCol).SingleLine()
			})
			if allBtn.Clicked() {
				p.selectRealm("", svc)
			}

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
				pill := ui.ButtonBase(c.Key("realm-strip-" + rm.ID)).
					Height(26).
					Padding(0, 11).
					Gap(6).
					Radius(99).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label("切换领域 · " + rname).
					Shrink(0)
				if active {
					pill.Background(pal.CardBg).Border(1, acc)
				} else if pill.Hovered() {
					pill.Background(pal.CardHover).Border(1, pal.BorderStrong)
				} else {
					pill.Background(pal.CardBg).Border(1, pal.Border)
				}
				pill.Children(func() {
					theme.StatusDot(c, acc, 6)
					txtCol := pal.Muted
					weight := 520
					if active {
						txtCol = pal.Ink
						weight = 640
					}
					ui.Text(c, rname).FontSize(12).FontWeight(weight).TextColor(txtCol).SingleLine()
				})
				if pill.Clicked() {
					p.selectRealm(rm.ID, svc)
				}
			}

			addRealmBtn := ui.ButtonBase(c.Key("realm-strip-add")).
				Size(26, 26).
				Radius(99).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Center().
				Cursor(ui.CursorPointer).
				Tooltip("新建领域").
				Label("新建领域").
				Shrink(0)
			if addRealmBtn.Hovered() {
				addRealmBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
			}
			addRealmBtn.Children(func() {
				if ic := theme.Icon("plus"); ic != nil {
					ui.Icon(c, ic).FontSize(12).TextColor(pal.Muted)
				} else {
					ui.Text(c, "+").FontSize(13).TextColor(pal.Muted)
				}
			})
			if addRealmBtn.Clicked() {
				p.showAddRealmBar = !p.showAddRealmBar
			}

			// Self Inbox shortcut pill (matching SelfInbox button inside .noo-realm-bar)
			if unreadSelf > 0 {
				inboxPill := ui.ButtonBase(c.Key("realm-strip-self-inbox")).
					Height(26).
					Padding(0, 10).
					Gap(5).
					Radius(99).
					Background(nooGoldSoft(pal)).
					Border(1, nooGold(pal).Alpha(0.5)).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label("查看分身来信").
					Shrink(0)
				inboxPill.Children(func() {
					theme.StatusDot(c, nooGold(pal), 6)
					ui.Text(c, fmt.Sprintf("分身来信 %d", unreadSelf)).FontSize(11.5).FontWeight(620).TextColor(nooGold(pal)).SingleLine()
				})
				if inboxPill.Clicked() {
					p.selfSection = "inbox"
					p.SetTab(state.NoosphereTabFlow)
				}
			}

			ui.Box(c).Grow(1)

			if activeDesc != "" {
				ui.Text(c, activeDesc).FontSize(11.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
			}

			// Sync memory utility pill (matching NoospherePage.tsx "同步记忆")
			syncLabel := "同步记忆"
			if snap.busyAction == "assimilate" {
				syncLabel = "同步中…"
			}
			syncBtn := ui.ButtonBase(c.Key("noo-assimilate-strip")).
				Height(26).
				Padding(0, 10).
				Gap(5).
				Radius(99).
				Background(pal.CardBg).
				Border(1, pal.Border).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Tooltip("从近期会议、待办与会话中提取待确认记忆").
				Label(syncLabel).
				Shrink(0)
			if syncBtn.Hovered() {
				syncBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
			}
			syncBtn.Children(func() {
				dotC := pal.Emerald
				if snap.busyAction == "assimilate" {
					dotC = pal.Orange
				}
				theme.StatusDot(c, dotC, 5.5)
				ui.Text(c, syncLabel).FontSize(11.5).FontWeight(560).TextColor(pal.Ink).SingleLine()
			})
			if syncBtn.Clicked() && snap.busyAction == "" {
				p.triggerAssimilate(snap.activeRealmID, svc)
			}
		})
}

func (p *Page) renderQuickCaptureDrawer(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	ui.Row(c.Key("noo-quick-capture-bar")).
		FillWidth().
		Padding(10, 20).
		Gap(10).
		Background(pal.CardActive).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.BorderStrong).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Text(c, "快速记录").FontSize(12.5).FontWeight(650).TextColor(pal.Ink).SingleLine().Shrink(0)

			kinds := []struct{ id, label string }{
				{"decision", "决策"},
				{"insight", "洞察"},
				{"event", "事件"},
				{"commitment", "承诺"},
				{"note", "随手记"},
			}
			ui.Row(c).Gap(4).Shrink(0).Children(func() {
				for _, k := range kinds {
					if braunFilterPill(c, pal, "qcap-kind-"+k.id, k.label, p.capKind == k.id).Clicked() {
						p.capKind = k.id
					}
				}
			})

			ui.Box(c).Width(180).Shrink(0).Children(func() {
				braunInput(c, pal, "qcap-title", &p.capTitleBuf, "标题（可选）")
			})
			ui.Box(c).Grow(1).MinWidth(200).Children(func() {
				braunInput(c, pal, "qcap-content", &p.capContentBuf, "记下一条判断、承诺、洞察或备忘…")
			})

			saveBtn := braunBtn(c, pal, "qcap-submit", "check", "记入识海", tonePrimary, 30)
			if saveBtn.Clicked() && strings.TrimSpace(p.capContentBuf) != "" {
				title := strings.TrimSpace(p.capTitleBuf)
				content := strings.TrimSpace(p.capContentBuf)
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
				}, svc)
			}
			closeBtn := braunBtn(c, pal, "qcap-close", "x", "收起", toneNeutral, 30)
			if closeBtn.Clicked() {
				p.showQuickCaptureBar = false
			}
		})
}

func (p *Page) renderAddRealmBar(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	ui.Row(c.Key("noo-add-realm-bar")).
		FillWidth().
		Padding(10, 20).
		Gap(10).
		Background(pal.CardActive).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.BorderStrong).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Text(c, "新建领域").FontSize(12.5).FontWeight(650).TextColor(pal.Ink).SingleLine().Shrink(0)
			ui.Box(c).Width(180).Shrink(0).Children(func() {
				braunInput(c, pal, "new-realm-name", &p.newRealmNameBuf, "领域名称（如：副业 / 家庭）")
			})
			ui.Box(c).Grow(1).MinWidth(200).Children(func() {
				braunInput(c, pal, "new-realm-desc", &p.newRealmDescBuf, "领域定位与边界说明…")
			})
			if braunBtn(c, pal, "new-realm-save", "check", "创建领域", tonePrimary, 30).Clicked() && strings.TrimSpace(p.newRealmNameBuf) != "" {
				p.createRealm(strings.TrimSpace(p.newRealmNameBuf), strings.TrimSpace(p.newRealmDescBuf), svc)
			}
			if braunBtn(c, pal, "new-realm-cancel", "x", "取消", toneNeutral, 30).Clicked() {
				p.showAddRealmBar = false
			}
		})
}

func (p *Page) createRealm(name, desc string, svc ui.Services) {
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
		p.notifyUI(svc)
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
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.overview.Realms = append(p.overview.Realms, saved)
		p.clearRealmForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已创建领域: "+saved.Name, state.ToastSuccess, 2*time.Second)
		}
		p.loadOverview(saved.ID, svc)
	}()
}

func (p *Page) toggleAvatarEnabled(enabled bool, svc ui.Services) {
	if p.store != nil {
		p.store.SetPluginEnabled("workspace-noosphere-avatar", enabled)
	}
	if !canFetchClient(p.client) {
		svc.Invalidate()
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
			svc.Invalidate()
			return
		}
		if p.store != nil {
			msg := "已开启识海化身"
			if !enabled {
				msg = "已关闭识海化身"
			}
			p.store.PushToast(msg, state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadConcierge(svc)
	}()
}

func (p *Page) setAvatarDisplay(mode, corner string, keepVoice bool, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.concierge.AvatarDisplayMode = mode
		p.concierge.AvatarMiniCorner = corner
		p.mu.Unlock()
		p.notifyUI(svc)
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
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.concierge = cs
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已切换化身形态: "+mode, state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI(svc)
	}()
}

func (p *Page) selectRealm(realmID string, svc ui.Services) {
	p.selectRealmInternal(realmID, true, svc)
}

func (p *Page) selectRealmInternal(realmID string, userInitiated bool, svc ui.Services) {
	if userInitiated {
		p.mu.Lock()
		p.realmUserChosen = true
		p.mu.Unlock()
	}
	p.pulseBriefIndex = 0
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
	p.loadedRealmOverview = "realm:" + realmID
	p.loadedRealmCodex = ""
	p.loadedRealmSelf = ""
	p.loadedRealmCouncil = ""
	p.loadedRealmPreFlight = ""
	p.mu.Unlock()

	snap := p.snapshot()
	p.refreshActive(snap, svc)
}

func (p *Page) refreshActive(snap pageSnapshot, svc ui.Services) {
	p.loadOverview(snap.activeRealmID, svc)
	p.loadConcierge(svc)
	switch snap.activeTab {
	case state.NoosphereTabCodex:
		p.loadCodex(snap.activeRealmID, svc)
	case state.NoosphereTabFlow:
		p.loadSelfChamber(snap.activeRealmID, svc)
	case state.NoosphereTabCouncil:
		p.loadCouncil(snap.activeRealmID, svc)
	case state.NoosphereTabPreFlight:
		p.loadPreFlights(snap.activeRealmID, svc)
	}
}

func (p *Page) renderErrorStrip(c *ui.Context, pal theme.Palette, errMsg string) {
	ui.Row(c.Key("noosphere-err-banner")).
		FillWidth().
		Padding(7, 20).
		Gap(8).
		AlignItems(ui.Center).
		Background(pal.RedSoft).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Red.Alpha(0.35)).
		Shrink(0).
		Children(func() {
			if ic := theme.Icon("alert-triangle"); ic != nil {
				ui.Icon(c, ic).FontSize(13).TextColor(pal.Red)
			}
			ui.Text(c, errMsg).FontSize(12).TextColor(pal.Red).Grow(1).Ellipsis("…")
			closeBtn := ui.ButtonBase(c.Key("noo-err-close")).Padding(2, 6).Radius(5).Cursor(ui.CursorPointer).Label("关闭提示").Children(func() {
				if ic := theme.Icon("x"); ic != nil {
					ui.Icon(c, ic).FontSize(11).TextColor(pal.Red)
				}
			})
			if closeBtn.Clicked() {
				p.mu.Lock()
				p.lastErr = ""
				p.mu.Unlock()
			}
		})
}

func (p *Page) openNoosphereChat(realmID string, svc ui.Services) {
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
				svc.Invalidate()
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
				svc.Invalidate()
				return
			}
			if p.store != nil {
				p.store.PushToast("未找到活跃的识海对话会话", state.ToastInfo, 3*time.Second)
			}
			svc.Invalidate()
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
