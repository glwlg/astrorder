package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Sub-tabs matching CapabilitiesSettingsCard.tsx 1:1.
const (
	capSubTabSkills       = "skills"
	capSubTabMCP          = "mcp"
	capSubTabMCPGateway   = "mcp_gateway"
	capSubTabPlugins      = "plugins"
	capSubTabMarketplaces = "marketplaces"
)

const gatewayRedactedSentinel = "••••••••"

var officialSkillTitles = map[string]string{
	"astrorder-sessions":   "会话管理",
	"astrorder-browser":    "浏览器控制",
	"astrorder-blackboard": "共享黑板",
	"astrorder-swarm":      "Swarm 协同",
	"astrorder-workspace":  "工作区拓扑",
	"astrorder-monitor":    "监控墙编组",
	"astrorder-secrets":    "密钥代理",
}

var agentShortLabels = map[string]string{
	"codex":       "Codex",
	"hermes":      "Hermes",
	"grok":        "Grok",
	"antigravity": "Antigravity",
}

var defaultSkillAgents = []api.CapabilitySkillAgent{
	{ID: "antigravity", Label: "Google Antigravity"},
	{ID: "codex", Label: "OpenAI Codex"},
	{ID: "hermes", Label: "Hermes Agent"},
	{ID: "grok", Label: "xAI Grok"},
}

var marketHotTags = []string{"github", "react", "docker", "video", "python", "pdf", "browser"}

var slugSanitizerRE = regexp.MustCompile(`[^a-z0-9._-]+`)

type mcpPingState struct {
	Loading bool
	OK      bool
	HasRes  bool
	Text    string
}

type gatewayProbeState struct {
	Loading bool
	HasRes  bool
	Result  api.MCPGatewayProbeResult
}

type dispatchDraftItem struct {
	ItemID          string
	SourceAgent     string
	Label           string
	InstalledAgents []string
	Raw             map[string]any
}

type gwHeaderKV struct {
	Key   string
	Value string
}

type gwAccountDraft struct {
	ID                  string
	Name                string
	Note                string
	Enabled             bool
	UpstreamURLOverride string
	Headers             []gwHeaderKV
	QueryParams         []gwHeaderKV
}

type skillsTabState struct {
	// Top bar & summary state
	targets        []api.CapabilityTarget
	selectedTarget string
	summary        api.CapabilitySummary
	hasSummary     bool
	activeSubTab   string // skills | mcp | mcp_gateway | plugins | marketplaces
	selectedAgent  string // all | antigravity | codex | hermes | grok

	// Skills sub-tab filters & selection
	skillCategory    string // all | astrorder | proprietary | community
	installFilter    string // all | installed | partial | uninstalled
	skillSearch      string
	selectedSkillKey string
	checkedSkillKeys map[string]bool
	inspectorTab     string // spec | install

	// MCP sub-tab
	mcpSearch    string
	mcpPingMap   map[string]mcpPingState
	mcpModalOpen bool
	mcpEditing   bool
	mcpTarget    string
	mcpAgent     string
	mcpName      string
	mcpTransport string // sse/http | stdio
	mcpURL       string
	mcpCommand   string
	mcpArgs      string
	mcpHeaders   string
	mcpEnv       string
	mcpEnabled   bool

	// Agent plugins sub-tab modal
	pluginInstallOpen   bool
	pluginInstallMode   string // install | import
	pluginInstallSource string
	pluginImportSource  string // claude | gemini | auto

	// Marketplaces sub-tab
	marketSourcesOpen bool
	marketQuery       string
	marketSearching   bool
	marketSearched    bool
	marketResults     []api.MarketSkillItem
	marketModalOpen   bool
	marketFormAgent   string
	marketFormName    string
	marketFormType    string
	marketFormSource  string

	// Manual skill import modal
	installModalOpen bool
	customPackage    string
	installTargets   map[string]bool

	// Dispatch matrix modal & background jobs drawer
	dispatchModalOpen bool
	dispatchType      string // skill | mcp | plugin
	dispatchItems     []dispatchDraftItem
	dispatchMatrix    map[string]bool // targetID + "|" + agent
	dispatchJobs      []api.CapabilityDispatchJob
	jobsDrawerOpen    bool
	pollActive        bool
	prevJobStatuses   map[string]string
	reqSeq            uint64

	// MCP Gateway sub-tab (1:1 MCPGatewayPanel.tsx)
	gateway            api.MCPGatewayState
	gatewayLoaded      bool
	gwEditingBase      bool
	gwCustomBaseDraft  string
	gwProbeMap         map[string]gatewayProbeState
	gwEditorOpen       bool
	gwEditingServiceID string
	gwFormSlug         string
	gwFormDisplayName  string
	gwFormDescription  string
	gwFormUpstreamURL  string
	gwFormRequireAuth  bool
	gwFormAutoFailover bool
	gwFormAccounts     []gwAccountDraft

	gwImportOpen          bool
	gwImportCandidateKey  string
	gwImportMode          string // new | append
	gwImportAppendID      string
	gwImportSlug          string
	gwImportDisplayName   string
	gwImportAccountName   string
	gwImportReplaceSource bool

	gwDispatchSvcID   string
	gwDispatchName    string
	gwDispatchMatrix  map[string]bool
	gwDispatchResult  *api.MCPGatewayDispatchResponse
	gwSnippetSvcID    string
	gwSnippetInfo     *api.MCPGatewayTokenInfo
	gwSnippetURLMode  string // lan | local
	gwSnippetTab      string // antigravity | codex | grok | hermes | cursor
	gwLogsOpen        bool
	gwLogsFilterSvcID string

	// Reactive search input signals (kept outside inner Dynamic panes so typing never drops focus).
	skillSearchSig *ui.Signal[string]
	mcpSearchSig   *ui.Signal[string]
	marketQuerySig *ui.Signal[string]
}

func (p *Page) syncSearchSignal(slot **ui.Signal[string], val string) *ui.Signal[string] {
	if *slot == nil {
		*slot = ui.NewSignal(val).OwnedWrite()
	}
	return *slot
}

type capColors struct {
	bg        style.Color
	surface   style.Color
	rail      style.Color
	elevated  style.Color
	trough    style.Color
	cardBg    style.Color
	cardHover style.Color
	border    style.Color
	rim       style.Color
	accent    style.Color
	accentBg  style.Color
	orange    style.Color
	orangeBg  style.Color
	orangeBdr style.Color
	green     style.Color
	greenBg   style.Color
	greenBdr  style.Color
	amber     style.Color
	amberBg   style.Color
	amberBdr  style.Color
	red       style.Color
	redBg     style.Color
	redBdr    style.Color
	cyan      style.Color
	codeBg    style.Color
}

func capColorsFor(pal theme.Palette) capColors {
	if pal.Dark {
		return capColors{
			bg:        style.Hex("#111215"),
			surface:   style.Hex("#1B1C20"),
			rail:      style.Hex("#16171B"),
			elevated:  style.Hex("#24262B"),
			trough:    style.Hex("#111216"),
			cardBg:    style.Hex("#1B1C20"),
			cardHover: style.Hex("#24262B"),
			border:    style.Hex("#32353D"),
			rim:       style.Hex("#2C2F37"),
			accent:    style.Hex("#BC92FF"),
			accentBg:  style.RGBA(188, 146, 255, 0.16),
			orange:    style.Hex("#EC753D"),
			orangeBg:  style.RGBA(236, 117, 61, 0.14),
			orangeBdr: style.RGBA(236, 117, 61, 0.42),
			green:     style.Hex("#74B88C"),
			greenBg:   style.RGBA(116, 184, 140, 0.15),
			greenBdr:  style.RGBA(116, 184, 140, 0.36),
			amber:     style.Hex("#E5B25D"),
			amberBg:   style.RGBA(229, 178, 93, 0.15),
			amberBdr:  style.RGBA(229, 178, 93, 0.36),
			red:       style.Hex("#F07D4B"),
			redBg:     style.RGBA(240, 125, 75, 0.15),
			redBdr:    style.RGBA(240, 125, 75, 0.36),
			cyan:      style.Hex("#7DBCA9"),
			codeBg:    style.Hex("#121317"),
		}
	}
	return capColors{
		bg:        style.Hex("#F6F5F0"),
		surface:   style.Hex("#FBFAF7"),
		rail:      style.Hex("#ECEAE1"),
		elevated:  style.Hex("#F0EFE9"),
		trough:    style.Hex("#DEDCD2"),
		cardBg:    style.Hex("#FBFAF7"),
		cardHover: style.Hex("#F4F2EB"),
		border:    style.Hex("#DCDAD0"),
		rim:       style.Hex("#CBC8BC"),
		accent:    style.Hex("#7540BD"),
		accentBg:  style.RGBA(117, 64, 189, 0.12),
		orange:    style.Hex("#DC6028"),
		orangeBg:  style.RGBA(220, 96, 40, 0.10),
		orangeBdr: style.RGBA(220, 96, 40, 0.38),
		green:     style.Hex("#3F7D58"),
		greenBg:   style.RGBA(63, 125, 88, 0.12),
		greenBdr:  style.RGBA(63, 125, 88, 0.34),
		amber:     style.Hex("#B07419"),
		amberBg:   style.RGBA(176, 116, 25, 0.12),
		amberBdr:  style.RGBA(176, 116, 25, 0.34),
		red:       style.Hex("#C94C1D"),
		redBg:     style.RGBA(201, 76, 29, 0.11),
		redBdr:    style.RGBA(201, 76, 29, 0.34),
		cyan:      style.Hex("#2F6C66"),
		codeBg:    style.Hex("#F0EFE9"),
	}
}

func (p *Page) initSkillsDefaults() {
	p.skills = skillsTabState{
		selectedTarget:        "local",
		targets:               []api.CapabilityTarget{{ID: "local", Name: "本机", Kind: "local"}},
		activeSubTab:          capSubTabSkills,
		selectedAgent:         "all",
		skillCategory:         "all",
		installFilter:         "all",
		inspectorTab:          "spec",
		checkedSkillKeys:      make(map[string]bool),
		mcpPingMap:            make(map[string]mcpPingState),
		mcpTarget:             "local",
		mcpAgent:              "codex",
		mcpTransport:          "sse/http",
		mcpHeaders:            "{}",
		mcpEnv:                "{}",
		mcpEnabled:            true,
		pluginInstallMode:     "install",
		pluginImportSource:    "claude",
		marketSourcesOpen:     true,
		marketFormAgent:       "codex",
		marketFormType:        "git",
		installTargets:        map[string]bool{"local": true},
		dispatchMatrix:        make(map[string]bool),
		prevJobStatuses:       make(map[string]string),
		gwProbeMap:            make(map[string]gatewayProbeState),
		gwFormRequireAuth:     true,
		gwFormAutoFailover:    true,
		gwFormAccounts:        []gwAccountDraft{makeEmptyGatewayAccount(0)},
		gwImportMode:          "new",
		gwImportReplaceSource: true,
		gwDispatchMatrix:      make(map[string]bool),
		gwSnippetURLMode:      "lan",
		gwSnippetTab:          "antigravity",
	}
}

// --- Async Hydration & Drain ---

func (p *Page) loadSkillsAsync() {
	if p.client == nil {
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabSkills] = false
		p.mu.Unlock()
		return
	}
	targetID := firstNonEmpty(p.skills.selectedTarget, "local")
	p.skills.reqSeq++
	seq := p.skills.reqSeq

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		var (
			targets []api.CapabilityTarget
			tgtErr  error
			summary api.CapabilitySummary
			sumErr  error
			jobs    []api.CapabilityDispatchJob
			jobsErr error
			gwState api.MCPGatewayState
			gwErr   error
		)
		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			targets, tgtErr = p.client.ListCapabilityTargets(ctx)
		}()
		go func() {
			defer wg.Done()
			summary, sumErr = p.client.GetCapabilitySummary(ctx, targetID)
		}()
		go func() {
			defer wg.Done()
			jobs, jobsErr = p.client.ListCapabilityDispatchJobs(ctx)
		}()
		go func() {
			defer wg.Done()
			gwState, gwErr = p.client.GetMCPGatewayState(ctx)
		}()
		wg.Wait()

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabSkills] = false
		if tgtErr == nil && len(targets) > 0 {
			p.inbox.capTargets = targets
			p.inbox.hasCapTargets = true
		}
		if sumErr == nil {
			p.inbox.capSummary = summary
			p.inbox.capSummaryFor = targetID
			p.inbox.hasCapSummary = true
		}
		if jobsErr == nil {
			p.inbox.dispatchJobs = jobs
			p.inbox.hasDispatchJobs = true
		}
		if gwErr == nil {
			p.inbox.gatewayState = gwState
			p.inbox.hasGatewayState = true
		}
		if sumErr != nil {
			p.inbox.tabErr[state.SettingsTabSkills] = "加载能力中心数据失败：" + sumErr.Error()
		} else {
			delete(p.inbox.tabErr, state.SettingsTabSkills)
		}
		_ = seq
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) loadCapabilitySummaryAsync(targetID string) {
	if p.client == nil {
		return
	}
	targetID = firstNonEmpty(targetID, "local")
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabSkills] = true
	delete(p.inbox.tabErr, state.SettingsTabSkills)
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		summary, err := p.client.GetCapabilitySummary(ctx, targetID)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabSkills] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabSkills] = "加载目标节点能力失败：" + err.Error()
		} else {
			p.inbox.capSummary = summary
			p.inbox.capSummaryFor = targetID
			p.inbox.hasCapSummary = true
			delete(p.inbox.tabErr, state.SettingsTabSkills)
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) loadDispatchJobsAsync() {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		jobs, err := p.client.ListCapabilityDispatchJobs(ctx)
		if err != nil {
			return
		}
		p.mu.Lock()
		p.inbox.dispatchJobs = jobs
		p.inbox.hasDispatchJobs = true
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) loadGatewayStateAsync() {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		st, err := p.client.GetMCPGatewayState(ctx)
		p.mu.Lock()
		if err != nil {
			p.inbox.tabErr[state.SettingsTabSkills] = "加载 MCP 网关失败：" + err.Error()
		} else {
			p.inbox.gatewayState = st
			p.inbox.hasGatewayState = true
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) searchMarketAsync(query string) {
	q := strings.TrimSpace(query)
	if q == "" {
		p.setTabStatus(state.SettingsTabSkills, "请输入要搜索的关键词", "")
		return
	}
	if p.client == nil {
		return
	}
	p.skills.marketSearching = true
	p.skills.marketSearched = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := p.client.SearchMarketCapabilities(ctx, q)
		p.mu.Lock()
		p.inbox.hasMarketDone = true
		if err != nil {
			p.inbox.tabErr[state.SettingsTabSkills] = "市场搜索失败：" + err.Error()
		} else {
			p.inbox.marketSearchRes = res
			p.inbox.hasMarketSearch = true
			if res.Error != "" {
				p.inbox.tabErr[state.SettingsTabSkills] = "市场搜索异常：" + res.Error
			} else {
				delete(p.inbox.tabErr, state.SettingsTabSkills)
			}
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) drainSkillsLocked() {
	if p.inbox.hasCapTargets {
		p.inbox.hasCapTargets = false
		p.skills.targets = append([]api.CapabilityTarget(nil), p.inbox.capTargets...)
		if len(p.skills.targets) > 0 {
			found := false
			for _, t := range p.skills.targets {
				if t.ID == p.skills.selectedTarget {
					found = true
					break
				}
			}
			if !found {
				p.skills.selectedTarget = p.skills.targets[0].ID
			}
		}
	}
	if p.inbox.hasCapSummary {
		p.inbox.hasCapSummary = false
		if p.inbox.capSummaryFor == "" || p.inbox.capSummaryFor == p.skills.selectedTarget {
			p.skills.summary = p.inbox.capSummary
			p.skills.hasSummary = true
		}
	}
	if p.inbox.hasDispatchJobs {
		p.inbox.hasDispatchJobs = false
		prev := p.skills.prevJobStatuses
		if prev == nil {
			prev = make(map[string]string)
			p.skills.prevJobStatuses = prev
		}
		anyJustFinished := false
		for _, job := range p.inbox.dispatchJobs {
			if prev[job.ID] == "running" && job.Status != "running" {
				anyJustFinished = true
				p.inbox.tabNotice[state.SettingsTabSkills] = fmt.Sprintf(
					"后台分发已完成 · 成功 %d/%d",
					job.SuccessCount, job.TotalSteps,
				)
			}
			prev[job.ID] = job.Status
		}
		p.skills.dispatchJobs = append([]api.CapabilityDispatchJob(nil), p.inbox.dispatchJobs...)
		if anyJustFinished {
			p.inbox.tabLoaded[state.SettingsTabSkills] = false
		}
	}
	if p.inbox.hasMarketDone {
		p.inbox.hasMarketDone = false
		p.skills.marketSearching = false
	}
	if p.inbox.hasMarketSearch {
		p.inbox.hasMarketSearch = false
		p.skills.marketResults = append([]api.MarketSkillItem(nil), p.inbox.marketSearchRes.Items...)
	}
	if len(p.inbox.mcpPingResults) > 0 {
		for k, v := range p.inbox.mcpPingResults {
			p.skills.mcpPingMap[k] = v
		}
		p.inbox.mcpPingResults = make(map[string]mcpPingState)
	}
	if p.inbox.hasGatewayState {
		p.inbox.hasGatewayState = false
		p.skills.gateway = p.inbox.gatewayState
		p.skills.gatewayLoaded = true
		if !p.skills.gwEditingBase {
			p.skills.gwCustomBaseDraft = p.skills.gateway.Settings.CustomBaseURL
		}
	}
	if len(p.inbox.gatewayProbes) > 0 {
		for k, v := range p.inbox.gatewayProbes {
			p.skills.gwProbeMap[k] = v
		}
		p.inbox.gatewayProbes = make(map[string]gatewayProbeState)
	}
	if p.inbox.hasGatewayToken {
		p.inbox.hasGatewayToken = false
		tok := p.inbox.gatewayTokenInfo
		p.skills.gwSnippetInfo = &tok
	}
	if p.inbox.hasGatewayDispRes {
		p.inbox.hasGatewayDispRes = false
		res := p.inbox.gatewayDispRes
		p.skills.gwDispatchResult = &res
	}
}

// --- Capability Helpers (1:1 CapabilitiesSettingsCard.tsx) ---

func isOfficialSkill(s api.CapabilitySkill) bool {
	return s.Source == "astrorder" && s.Category == "astrorder" && s.Scope == "builtin"
}

func isPluginSkill(s api.CapabilitySkill) bool {
	return s.Source == "plugin" && s.Scope == "plugin"
}

func isAstrorderSkill(s api.CapabilitySkill) bool {
	return isOfficialSkill(s) || isPluginSkill(s)
}

func isProprietarySkill(s api.CapabilitySkill) bool {
	if isAstrorderSkill(s) {
		return false
	}
	if strings.Contains(s.Source, "native") {
		return true
	}
	lower := strings.ToLower(s.Name)
	for _, needle := range []string{"liuruyan", "photo", "image", "damo", "temu"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func getSkillInstalledAgents(s api.CapabilitySkill) []string {
	var raw []string
	if isAstrorderSkill(s) {
		raw = s.InstalledAgents
	} else if len(s.InstalledAgents) > 0 {
		raw = s.InstalledAgents
	} else {
		raw = s.Agents
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, ag := range raw {
		clean := strings.ToLower(strings.TrimSpace(ag))
		if clean != "" && !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}

func hasString(list []string, target string) bool {
	want := strings.ToLower(strings.TrimSpace(target))
	for _, item := range list {
		if strings.ToLower(strings.TrimSpace(item)) == want {
			return true
		}
	}
	return false
}

func isSkillInstalledForView(s api.CapabilitySkill, selectedAgent string) bool {
	installed := getSkillInstalledAgents(s)
	if selectedAgent == "" || selectedAgent == "all" {
		return len(installed) > 0
	}
	return hasString(installed, selectedAgent)
}

func getSkillDisplayTitle(s api.CapabilitySkill) string {
	if isOfficialSkill(s) {
		return firstNonEmpty(s.DisplayName, officialSkillTitles[s.Name], s.Name)
	}
	if isPluginSkill(s) {
		return firstNonEmpty(s.DisplayName, s.Name)
	}
	return s.Name
}

func getSkillKey(s api.CapabilitySkill) string {
	return fmt.Sprintf("%s:%s:%s", firstNonEmpty(s.Scope, "installed"), s.Name, s.Path)
}

func shortAgentLabel(id, fallback string) string {
	if lbl, ok := agentShortLabels[strings.ToLower(strings.TrimSpace(id))]; ok {
		return lbl
	}
	return firstNonEmpty(fallback, id)
}

func isPluginManagedSource(source string) bool {
	return strings.HasPrefix(source, "antigravity-plugin:")
}

func pluginSourceName(source string) string {
	return strings.TrimPrefix(source, "antigravity-plugin:")
}

func mcpServerKey(agent, name string) string {
	return agent + "::" + name
}

func dispatchCellKey(targetID, agent string) string {
	return targetID + "|" + agent
}

func agentToneColors(pal theme.Palette, cp capColors, agent string) (bg, fg, border style.Color) {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "codex":
		return pal.BlueSoft, pal.Blue, pal.Blue
	case "hermes":
		return cp.orangeBg, cp.orange, cp.orangeBdr
	case "antigravity":
		return cp.accentBg, cp.accent, cp.accent
	default:
		return cp.greenBg, cp.green, cp.greenBdr
	}
}

func makeEmptyGatewayAccount(idx int) gwAccountDraft {
	name := "主账号"
	if idx > 0 {
		name = fmt.Sprintf("备用账号 %d", idx)
	}
	return gwAccountDraft{
		Name:    name,
		Enabled: true,
		Headers: []gwHeaderKV{{Key: "X-Goog-Api-Key", Value: ""}},
	}
}

func gatewayAccountToDraft(acc api.MCPGatewayAccount) gwAccountDraft {
	headerKeys := append([]string(nil), acc.HeaderKeys...)
	if len(headerKeys) == 0 && len(acc.MaskedHeaders) > 0 {
		for k := range acc.MaskedHeaders {
			headerKeys = append(headerKeys, k)
		}
		sort.Strings(headerKeys)
	}
	headers := make([]gwHeaderKV, 0, len(headerKeys))
	for _, k := range headerKeys {
		headers = append(headers, gwHeaderKV{Key: k, Value: gatewayRedactedSentinel})
	}
	queryKeys := append([]string(nil), acc.QueryParamKeys...)
	if len(queryKeys) == 0 && len(acc.MaskedQueryParams) > 0 {
		for k := range acc.MaskedQueryParams {
			queryKeys = append(queryKeys, k)
		}
		sort.Strings(queryKeys)
	}
	queryParams := make([]gwHeaderKV, 0, len(queryKeys))
	for _, k := range queryKeys {
		queryParams = append(queryParams, gwHeaderKV{Key: k, Value: gatewayRedactedSentinel})
	}
	if len(headers) == 0 && len(queryParams) == 0 {
		headers = append(headers, gwHeaderKV{Key: "Authorization", Value: ""})
	}
	return gwAccountDraft{
		ID:                  acc.ID,
		Name:                acc.Name,
		Note:                acc.Note,
		Enabled:             acc.Enabled,
		UpstreamURLOverride: acc.UpstreamURLOverride,
		Headers:             headers,
		QueryParams:         queryParams,
	}
}

func buildGatewayAccountInputs(drafts []gwAccountDraft) []api.MCPGatewayAccountInput {
	accounts := make([]api.MCPGatewayAccountInput, 0, len(drafts))
	for idx, a := range drafts {
		en := a.Enabled
		hdrs := make(map[string]string)
		for _, kv := range a.Headers {
			k := strings.TrimSpace(kv.Key)
			v := strings.TrimSpace(kv.Value)
			if k != "" && v != "" {
				hdrs[k] = v
			}
		}
		qps := make(map[string]string)
		for _, kv := range a.QueryParams {
			k := strings.TrimSpace(kv.Key)
			v := strings.TrimSpace(kv.Value)
			if k != "" && v != "" {
				qps[k] = v
			}
		}
		fallbackName := "主账号"
		if idx > 0 {
			fallbackName = fmt.Sprintf("备用账号 %d", idx)
		}
		accounts = append(accounts, api.MCPGatewayAccountInput{
			ID:                  a.ID,
			Name:                firstNonEmpty(a.Name, fallbackName),
			Note:                strings.TrimSpace(a.Note),
			Enabled:             &en,
			UpstreamURLOverride: strings.TrimSpace(a.UpstreamURLOverride),
			Headers:             hdrs,
			QueryParams:         qps,
		})
	}
	return accounts
}

func sanitizeGatewaySlug(name string) string {
	clean := slugSanitizerRE.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	clean = strings.Trim(clean, "-")
	if clean == "" {
		return "mcp"
	}
	return clean
}

func formatGatewayShortTime(iso string) string {
	iso = strings.TrimSpace(iso)
	if iso == "" {
		return "—"
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, iso); err == nil {
			return t.Local().Format("15:04:05")
		}
	}
	return iso
}

func (p *Page) availableCapabilityAgents() []api.CapabilitySkillAgent {
	if len(p.skills.summary.SkillAgents) > 0 {
		return p.skills.summary.SkillAgents
	}
	return defaultSkillAgents
}

func (p *Page) activeTargetName() string {
	if name := strings.TrimSpace(p.skills.summary.TargetName); name != "" {
		return name
	}
	for _, t := range p.skills.targets {
		if t.ID == p.skills.selectedTarget && strings.TrimSpace(t.Name) != "" {
			return t.Name
		}
	}
	return firstNonEmpty(p.skills.selectedTarget, "本机")
}

// --- Shared Micro-Widgets for Capability Center ---

func capCountBadge(bg, fg, border style.Color, count int) {
	capCountBadgeValue(bg, fg, border, fmt.Sprintf("%d", count))
}

func capCountBadgeValue[V ui.StringValue](bg, fg, border style.Color, text V) {
	attrs := []style.Attr{
		style.Height(18), style.MinWidth(20), style.Padding(0, 6), style.Radius(99),
		style.Align(style.Center), style.Justify(style.Center), style.Background(bg), style.NoShrink(true),
	}
	if border != (style.Color{}) {
		attrs = append(attrs, style.BorderWidth(1), style.BorderColor(border))
	}
	ui.Row().
		Style(attrs...).
		Children(func() {
			ui.Text(text).
				Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(fg), style.NoWrap(true))
		})
}

func capCheckbox(pal theme.Palette, cp capColors, key, accessLabel string, checked, disabled bool, onToggle func()) {
	bg := cp.surface
	bdr := pal.BorderStrong
	if checked {
		bg = cp.orange
		bdr = cp.orange
	}
	if disabled {
		bg = cp.elevated
		bdr = cp.border
	}
	attrs := []style.Attr{
		style.Width(16), style.Height(16), style.Radius(4),
		style.Background(bg), style.BorderWidth(1), style.BorderColor(bdr),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs, style.Cursor(style.CursorPointer))
	}
	btn := ui.ButtonBase().Key(key).
		Style(attrs...).
		Label(accessLabel).
		Checked(checked).
		Disabled(disabled)
	btn.Children(func() {
		if checked {
			if svg := theme.Icon("check"); svg != nil {
				ui.Icon(svg).Style(style.FontSize(11), style.TextColor(style.Hex("#FFFFFF")))
			}
		}
	})
	if !disabled && onToggle != nil {
		btn.OnClick(onToggle)
	}
}

func capCardGrid(key string, cols, count int, gap float32, renderItem func(idx int)) {
	if cols <= 0 {
		cols = 2
	}
	for start := 0; start < count; start += cols {
		end := start + cols
		if end > count {
			end = count
		}
		rowIdx := start / cols
		ui.Row().
			Key(fmt.Sprintf("%s-row-%d", key, rowIdx)).
			Style(style.Width(style.Fill), style.Gap(gap), style.Align(style.Stretch)).
			Children(func() {
				for idx := start; idx < end; idx++ {
					ui.Column().
						Key(fmt.Sprintf("%s-cell-%d", key, idx)).
						Style(style.Grow(1), style.MinWidth(0)).
						Children(func() {
							renderItem(idx)
						})
				}
				for pad := end - start; pad < cols; pad++ {
					ui.Box().Style(style.Grow(1), style.MinWidth(0))
				}
			})
	}
}

func capMiniActionBtn(pal theme.Palette, st settingsTokens, key, iconName, label, accessLabel string, fg style.Color, disabled bool, onClick func()) {
	if disabled {
		fg = pal.Subtle
	}
	attrs := []style.Attr{
		style.Height(26), style.Padding(0, 8), style.Gap(4), style.Radius(6),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.BorderWidth(1), style.BorderColor(style.Transparent), style.TextColor(fg),
	}
	if !disabled {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(st.inputBg), style.BorderColor(pal.Border)),
		)
	}
	btn := ui.ButtonBase().Key(key).
		Style(attrs...).
		Label(firstNonEmpty(accessLabel, label, key)).
		Disabled(disabled)
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(svg).Style(style.FontSize(12.5), style.NoShrink(true))
			}
		}
		if label != "" {
			ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(600), style.NoWrap(true))
		}
	})
	if !disabled && onClick != nil {
		btn.OnClick(onClick)
	}
}

// --- Main Entry Point ---

func (p *Page) renderSkillsTab(pal theme.Palette) {
	busy, _, _ := p.tabMeta(state.SettingsTabSkills)
	st := tokensFor(pal)
	cp := capColorsFor(pal)
	agents := p.availableCapabilityAgents()

	skillSig := p.syncSearchSignal(&p.skills.skillSearchSig, p.skills.skillSearch)
	mcpSig := p.syncSearchSignal(&p.skills.mcpSearchSig, p.skills.mcpSearch)

	// Derive filtered slices across all 5 sub-tabs so topbar counts stay live & accurate.
	allSkills := p.skills.summary.Skills
	astrorderSkills := make([]api.CapabilitySkill, 0, len(allSkills))
	proprietarySkills := make([]api.CapabilitySkill, 0, len(allSkills))
	communitySkills := make([]api.CapabilitySkill, 0, len(allSkills))
	for _, sk := range allSkills {
		switch {
		case isAstrorderSkill(sk):
			astrorderSkills = append(astrorderSkills, sk)
		case isProprietarySkill(sk):
			proprietarySkills = append(proprietarySkills, sk)
		default:
			communitySkills = append(communitySkills, sk)
		}
	}

	var categoryFiltered []api.CapabilitySkill
	switch p.skills.skillCategory {
	case "astrorder":
		categoryFiltered = astrorderSkills
	case "proprietary":
		categoryFiltered = proprietarySkills
	case "community":
		categoryFiltered = communitySkills
	default:
		categoryFiltered = allSkills
	}

	// Scope by selected Agent view: keep skills installed on this agent + Astrorder builtin/plugin skills.
	agentScopedSkills := make([]api.CapabilitySkill, 0, len(categoryFiltered))
	for _, sk := range categoryFiltered {
		if p.skills.selectedAgent == "all" || isAstrorderSkill(sk) || isSkillInstalledForView(sk, p.skills.selectedAgent) {
			agentScopedSkills = append(agentScopedSkills, sk)
		}
	}

	isPartial := func(sk api.CapabilitySkill) bool {
		if p.skills.selectedAgent != "all" || len(agents) <= 1 {
			return false
		}
		n := len(getSkillInstalledAgents(sk))
		return n > 0 && n < len(agents)
	}
	needsInstall := func(sk api.CapabilitySkill) bool {
		if p.skills.selectedAgent != "all" {
			return !isSkillInstalledForView(sk, p.skills.selectedAgent)
		}
		n := len(getSkillInstalledAgents(sk))
		if n == 0 {
			return true
		}
		return len(agents) > 0 && n < len(agents)
	}

	installedCount := 0
	partialCount := 0
	for _, sk := range agentScopedSkills {
		if isSkillInstalledForView(sk, p.skills.selectedAgent) {
			installedCount++
		}
		if isPartial(sk) {
			partialCount++
		}
	}
	uninstalledCount := len(agentScopedSkills) - installedCount

	filterSkills := func(rawQuery string) []api.CapabilitySkill {
		qSkill := strings.ToLower(strings.TrimSpace(rawQuery))
		out := make([]api.CapabilitySkill, 0, len(agentScopedSkills))
		for _, sk := range agentScopedSkills {
			inst := isSkillInstalledForView(sk, p.skills.selectedAgent)
			if p.skills.installFilter == "installed" && !inst {
				continue
			}
			if p.skills.installFilter == "partial" && !isPartial(sk) {
				continue
			}
			if p.skills.installFilter == "uninstalled" && inst {
				continue
			}
			if qSkill != "" {
				title := strings.ToLower(getSkillDisplayTitle(sk))
				if !strings.Contains(title, qSkill) &&
					!strings.Contains(strings.ToLower(sk.Name), qSkill) &&
					!strings.Contains(strings.ToLower(sk.Description), qSkill) {
					continue
				}
			}
			out = append(out, sk)
		}
		return out
	}

	resolveActiveSkill := func(filtered []api.CapabilitySkill) *api.CapabilitySkill {
		for i := range filtered {
			if getSkillKey(filtered[i]) == p.skills.selectedSkillKey {
				return &filtered[i]
			}
		}
		if len(filtered) > 0 {
			if p.skills.selectedSkillKey == "" {
				p.skills.selectedSkillKey = getSkillKey(filtered[0])
			}
			return &filtered[0]
		}
		return nil
	}

	checkedSkills := make([]api.CapabilitySkill, 0, len(p.skills.checkedSkillKeys))
	for _, sk := range allSkills {
		if p.skills.checkedSkillKeys[getSkillKey(sk)] {
			checkedSkills = append(checkedSkills, sk)
		}
	}

	filterMCP := func(rawQuery string) []api.CapabilityMCPServer {
		qMCP := strings.ToLower(strings.TrimSpace(rawQuery))
		out := make([]api.CapabilityMCPServer, 0, len(p.skills.summary.MCPServers))
		for _, srv := range p.skills.summary.MCPServers {
			if p.skills.selectedAgent != "all" && !strings.EqualFold(srv.Agent, p.skills.selectedAgent) {
				continue
			}
			if qMCP != "" {
				hay := strings.ToLower(srv.Name + " " + srv.URL + " " + srv.Command + " " + srv.Agent)
				if !strings.Contains(hay, qMCP) {
					continue
				}
			}
			out = append(out, srv)
		}
		return out
	}

	filteredPlugins := make([]api.CapabilityPlugin, 0, len(p.skills.summary.Plugins))
	for _, plg := range p.skills.summary.Plugins {
		if p.skills.selectedAgent == "all" || strings.EqualFold(plg.Agent, p.skills.selectedAgent) {
			filteredPlugins = append(filteredPlugins, plg)
		}
	}

	filteredMarkets := make([]api.CapabilityMarketplace, 0, len(p.skills.summary.Marketplaces))
	for _, m := range p.skills.summary.Marketplaces {
		if p.skills.selectedAgent == "all" || m.Agent == "" || m.Agent == "all" || strings.EqualFold(m.Agent, p.skills.selectedAgent) {
			filteredMarkets = append(filteredMarkets, m)
		}
	}

	// Track running background dispatch jobs and keep live polling active while running.
	var runningJobs []api.CapabilityDispatchJob
	for _, j := range p.skills.dispatchJobs {
		if j.Status == "running" {
			runningJobs = append(runningJobs, j)
		}
	}
	if len(runningJobs) > 0 && p.client != nil {
		p.mu.Lock()
		startPoll := !p.skills.pollActive
		if startPoll {
			p.skills.pollActive = true
		}
		p.mu.Unlock()
		if startPoll {
			go func() {
				defer func() {
					p.mu.Lock()
					p.skills.pollActive = false
					p.mu.Unlock()
				}()
				for i := 0; i < 60; i++ {
					time.Sleep(1200 * time.Millisecond)
					ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
					jobs, err := p.client.ListCapabilityDispatchJobs(ctx)
					cancel()
					if err != nil {
						continue
					}
					stillRunning := false
					for _, j := range jobs {
						if j.Status == "running" {
							stillRunning = true
							break
						}
					}
					p.mu.Lock()
					p.inbox.dispatchJobs = jobs
					p.inbox.hasDispatchJobs = true
					p.mu.Unlock()
					p.notifyAsync()
					if !stillRunning {
						return
					}
				}
			}()
		}
	}

	// --- Root Full-Bleed Capability Hub Container (.capabilities-hub-container) ---
	ui.Column().
		Key("capabilities-hub-container").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(cp.bg), style.Overflow(style.Clip)).
		Children(func() {
			// 1. Two-Row Top Control Deck (.capabilities-topbar)
			p.renderCapTopbar(
				pal, st, cp, busy, agents, runningJobs,
				func() int { return len(filterSkills(skillSig.Get())) },
				func() int { return len(filterMCP(mcpSig.Get())) },
				len(p.skills.gateway.Services), len(filteredPlugins), len(filteredMarkets),
			)

			// Backend config warnings only (transient errors/notices use window-scoped floating toasts with zero layout shift).
			if len(p.skills.summary.Warnings) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(8, 18, 0, 18), style.Gap(6), style.NoShrink(true)).Children(func() {
					for idx, warn := range p.skills.summary.Warnings {
						braunBanner(pal, fmt.Sprintf("cap-warn-%d", idx), "warn", warn)
					}
				})
			}

			// 2. Main Workbench Body (.capabilities-workbench)
			ui.Column().
				Key("capabilities-workbench").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Overflow(style.Clip)).
				Children(func() {
					switch p.skills.activeSubTab {
					case capSubTabMCP:
						p.renderCapMCPTab(pal, st, cp, mcpSig, filterMCP)
					case capSubTabMCPGateway:
						p.renderCapMCPGatewayTab(pal, st, cp)
					case capSubTabPlugins:
						p.renderCapPluginsTab(pal, st, cp, filteredPlugins)
					case capSubTabMarketplaces:
						p.renderCapMarketplacesTab(pal, st, cp, filteredMarkets)
					default:
						p.renderCapSkillsWorkbench(
							pal, st, cp, busy, agents,
							len(allSkills), len(astrorderSkills), len(proprietarySkills), len(communitySkills),
							len(agentScopedSkills), installedCount, partialCount, uninstalledCount,
							skillSig, filterSkills, resolveActiveSkill, checkedSkills, needsInstall,
						)
					}
				})

			// 3. Live Background Dispatch Progress Strip (.cap-live-job-bar)
			if len(runningJobs) > 0 {
				p.renderCapLiveJobBar(pal, st, cp, runningJobs[0])
			}

			// 4. Bottom Footer Status Strip (.capabilities-footer-bar)
			p.renderCapFooterBar(pal, st, cp, agents)
		})

	// 5. Floating Overlays (Modals & Right Drawers)
	p.renderCapOverlays(pal, st, cp, agents)
}

// --- Two-Row Top Control Deck ---

func (p *Page) renderCapTopbar(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	busy bool,
	agents []api.CapabilitySkillAgent,
	runningJobs []api.CapabilityDispatchJob,
	skillsCountFn, mcpCountFn func() int,
	gatewayCount, pluginsCount, marketsCount int,
) {
	topbarAttrs := []style.Attr{
		style.Width(style.Fill), style.Background(cp.rail), style.BorderColor(cp.rim),
		style.NoShrink(true), style.BorderWidth(0, 0, 1, 0),
	}
	if !pal.Dark {
		topbarAttrs = append(topbarAttrs, style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true}))
	}
	topbar := ui.Column().
		Key("capabilities-topbar").
		Style(topbarAttrs...)
	topbar.Children(func() {
		// Row 1: Title + Node Switcher (left) | Jobs Trigger + Refresh + Primary Action (right)
		ui.Row().
			Key("capabilities-topbar-row1").
			Style(style.Width(style.Fill), style.Padding(11, 18, 7, 18), style.Gap(12), style.Align(style.Center), style.Wrap(true)).
			Children(func() {
				// Left: Title + Node Switcher
				ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("能力分发中心").
						Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.NoWrap(true))

					// Recessed target switcher (.cap-node-switcher)
					trough := ui.Row().
						Key("cap-node-switcher").
						Style(
							style.Padding(3), style.Gap(2), style.Radius(9),
							style.Background(cp.trough), style.BorderWidth(1), style.BorderColor(st.keyBorder),
							style.Align(style.Center),
							style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: st.wellShadow, Inset: true}),
						)
					trough.Children(func() {
						targets := p.skills.targets
						if len(targets) == 0 {
							targets = []api.CapabilityTarget{{ID: "local", Name: "本机", Kind: "local"}}
						}
						for _, tgt := range targets {
							tgt := tgt
							active := tgt.ID == p.skills.selectedTarget
							lbl := firstNonEmpty(tgt.Name, tgt.ID)
							btnAttrs := []style.Attr{
								style.Height(25), style.Padding(0, 9), style.Gap(5), style.Radius(6),
								style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true),
							}
							fw := style.Weight(550)
							if active {
								btnAttrs = append(btnAttrs,
									style.Background(st.keyBg),
									style.BorderWidth(1, 1, 2, 1),
									style.BorderColor(st.keyBorder),
									style.Shadow(
										style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
										style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
									),
									style.TextColor(pal.Ink),
								)
								fw = 650
							} else {
								btnAttrs = append(btnAttrs,
									style.TextColor(pal.Muted),
									style.Hover(style.TextColor(pal.Ink)),
								)
							}
							btn := ui.ButtonBase().Key("cap-node-" + tgt.ID).
								Style(btnAttrs...).
								Label("切换目标环境 " + lbl)
							btn.Children(func() {
								iconName := "server"
								if tgt.Kind == "local" || tgt.ID == "local" {
									iconName = "terminal"
								}
								if svg := theme.Icon(iconName); svg != nil {
									ui.Icon(svg).Style(style.FontSize(12), style.NoShrink(true))
								}
								ui.Text(lbl).Style(style.FontSize(12), style.FontWeight(fw), style.NoWrap(true))
							})
							if !active {
								btn.OnClick(func() {
									p.skills.selectedTarget = tgt.ID
									p.skills.checkedSkillKeys = make(map[string]bool)
									p.skills.selectedSkillKey = ""
									p.loadCapabilitySummaryAsync(tgt.ID)
									p.bumpUI()
								})
							}
						}
					})
				})

				ui.Box().Style(style.Grow(1))

				// Right: Jobs Trigger + Refresh + Primary Action
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					// Dispatch Jobs Drawer trigger (.cap-jobs-trigger)
					hasRunning := len(runningJobs) > 0
					dotCol := pal.Subtle
					jobLabel := "后台任务"
					if hasRunning {
						dotCol = cp.orange
						jobLabel = fmt.Sprintf("分发中 %d/%d", runningJobs[0].CompletedSteps, runningJobs[0].TotalSteps)
					} else if len(p.skills.dispatchJobs) > 0 {
						jobLabel = fmt.Sprintf("后台任务 (%d)", len(p.skills.dispatchJobs))
						switch p.skills.dispatchJobs[0].Status {
						case "completed":
							dotCol = cp.green
						case "partial":
							dotCol = cp.amber
						case "failed":
							dotCol = cp.red
						}
					}
					jFg := pal.Ink
					jAttrs := []style.Attr{
						style.Height(30), style.Padding(0, 10), style.Gap(6), style.Radius(8),
						style.Align(style.Center), style.Cursor(style.CursorPointer),
					}
					if hasRunning {
						jFg = cp.orange
						jAttrs = append(jAttrs,
							style.Background(cp.orangeBg),
							style.BorderWidth(1),
							style.BorderColor(cp.orangeBdr),
							style.TextColor(jFg),
						)
					} else {
						jAttrs = append(jAttrs,
							style.Background(st.keyBg),
							style.BorderWidth(1, 1, 2, 1),
							style.BorderColor(st.keyBorder),
							style.Shadow(
								style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
								style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
							),
							style.TextColor(jFg),
						)
					}
					jAttrs = append(jAttrs, style.Hover(style.BorderColor(cp.orange)))
					jBtn := ui.ButtonBase().Key("cap-jobs-trigger").
						Style(jAttrs...).
						Label("后台分发任务")
					jBtn.Children(func() {
						theme.StatusDot(dotCol, 7)
						if svg := theme.Icon("tasks"); svg != nil {
							ui.Icon(svg).Style(style.FontSize(13), style.NoShrink(true))
						}
						ui.Text(jobLabel).Style(style.FontSize(12), style.FontWeight(600), style.NoWrap(true))
					})
					jBtn.OnClick(func() {
						p.skills.jobsDrawerOpen = true
						p.loadDispatchJobsAsync()
						p.bumpUI()
					})

					braunButton(pal, "cap-refresh-btn", btnSecondary, "refresh", "刷新", busy).OnClick(func() {
						p.ensureTabLoaded(state.SettingsTabSkills, true)
						p.bumpUI()
					})

					// Contextual Primary Action Button
					primaryLabel := "导入技能"
					switch p.skills.activeSubTab {
					case capSubTabMCP:
						primaryLabel = "新建 MCP"
					case capSubTabMCPGateway:
						primaryLabel = "新建网关 MCP"
					case capSubTabPlugins:
						primaryLabel = "安装插件"
					case capSubTabMarketplaces:
						primaryLabel = "新增市场源"
					}
					braunButton(pal, "cap-primary-action-btn", btnAccent, "plus", primaryLabel, false).OnClick(func() {
						switch p.skills.activeSubTab {
						case capSubTabMCP:
							p.openAddMCPModal()
						case capSubTabMCPGateway:
							p.openGatewayCreateModal()
						case capSubTabPlugins:
							p.skills.pluginInstallMode = "install"
							p.skills.pluginInstallSource = ""
							p.skills.pluginInstallOpen = true
						case capSubTabMarketplaces:
							p.openAddMarketModal()
						default:
							p.skills.installTargets = map[string]bool{firstNonEmpty(p.skills.selectedTarget, "local"): true}
							p.skills.installModalOpen = true
						}
						p.bumpUI()
					})
				})
			})

		// Row 2: 5 Sub-Tabs with Live Counts (left) | Agent View Pills (right)
		ui.Row().
			Key("capabilities-topbar-row2").
			Style(style.Width(style.Fill), style.Padding(0, 18, 10, 18), style.Gap(12), style.Align(style.Center), style.Wrap(true)).
			Children(func() {
				// 5 Sub-Tabs
				ui.Row().Key("capabilities-nav-tabs").Style(style.Gap(4), style.Align(style.Center), style.Wrap(true)).Children(func() {
					type subTabSpec struct {
						id      string
						label   string
						icon    string
						count   int
						countFn func() int
					}
					tabs := []subTabSpec{
						{id: capSubTabSkills, label: "技能", icon: "code", countFn: skillsCountFn},
						{id: capSubTabMCP, label: "MCP 服务器", icon: "layers", countFn: mcpCountFn},
						{id: capSubTabMCPGateway, label: "MCP 网关", icon: "network", count: gatewayCount},
						{id: capSubTabPlugins, label: "复合插件", icon: "puzzle", count: pluginsCount},
						{id: capSubTabMarketplaces, label: "能力市场", icon: "globe", count: marketsCount},
					}
					for _, tb := range tabs {
						tb := tb
						active := p.skills.activeSubTab == tb.id
						cntBg := cp.elevated
						cntFg := pal.Muted
						var cntBdr style.Color
						btnAttrs := []style.Attr{
							style.Height(30), style.Padding(0, 11), style.Gap(6), style.Radius(8),
							style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true),
						}
						fw := style.Weight(550)
						if active {
							btnAttrs = append(btnAttrs,
								style.Background(st.keyBg),
								style.BorderWidth(1, 1, 2, 1),
								style.BorderColor(st.keyBorder),
								style.Shadow(
									style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
									style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
								),
								style.TextColor(pal.Ink),
							)
							fw = 650
							cntBg = cp.orangeBg
							cntFg = cp.orange
							cntBdr = cp.orangeBdr
						} else {
							btnAttrs = append(btnAttrs,
								style.BorderWidth(1),
								style.BorderColor(style.Transparent),
								style.TextColor(pal.Muted),
								style.Hover(style.Background(cp.surface), style.BorderColor(cp.border), style.TextColor(pal.Ink)),
							)
						}
						btn := ui.ButtonBase().Key("cap-subtab-" + tb.id).
							Style(btnAttrs...).
							Label(tb.label)
						btn.Children(func() {
							if svg := theme.Icon(tb.icon); svg != nil {
								ui.Icon(svg).Style(style.FontSize(13.5), style.NoShrink(true))
							}
							ui.Text(tb.label).Style(style.FontSize(12.5), style.FontWeight(fw), style.NoWrap(true))
							if tb.countFn != nil {
								fn := tb.countFn
								capCountBadgeValue(cntBg, cntFg, cntBdr, func() string {
									return fmt.Sprintf("%d", fn())
								})
							} else {
								capCountBadge(cntBg, cntFg, cntBdr, tb.count)
							}
						})
						btn.OnClick(func() {
							if p.skills.activeSubTab != tb.id {
								p.skills.activeSubTab = tb.id
								p.mu.Lock()
								delete(p.inbox.tabNotice, state.SettingsTabSkills)
								p.mu.Unlock()
							}
							if tb.id == capSubTabMarketplaces && !p.skills.marketSearched && !p.skills.marketSearching {
								q := firstNonEmpty(p.skills.marketQuery, "agent")
								p.searchMarketAsync(q)
							}
							if tb.id == capSubTabMCPGateway && !p.skills.gatewayLoaded {
								p.loadGatewayStateAsync()
							}
							p.bumpUI()
						})
					}
				})

				ui.Box().Style(style.Grow(1))

				// Single top-level Agent 视点 filter pills (.cap-agent-view-pills)
				ui.Row().Key("cap-agent-view-pills").Style(style.Gap(5), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("Agent 视点:").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.NoWrap(true))
					pills := make([]api.CapabilitySkillAgent, 0, len(agents)+1)
					pills = append(pills, api.CapabilitySkillAgent{ID: "all", Label: "全部 Agent"})
					for _, ag := range agents {
						pills = append(pills, api.CapabilitySkillAgent{ID: ag.ID, Label: shortAgentLabel(ag.ID, ag.Label)})
					}
					for _, ag := range pills {
						ag := ag
						active := strings.EqualFold(p.skills.selectedAgent, ag.ID)
						pillAttrs := []style.Attr{
							style.Height(25), style.Padding(0, 10), style.Radius(99),
							style.Align(style.Center), style.Justify(style.Center),
							style.Cursor(style.CursorPointer), style.NoShrink(true),
						}
						fw := style.Weight(550)
						if active {
							pillAttrs = append(pillAttrs,
								style.Background(st.keyBg),
								style.BorderWidth(1),
								style.BorderColor(cp.orange),
								style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow}),
								style.TextColor(pal.Ink),
							)
							fw = 650
						} else {
							pillAttrs = append(pillAttrs,
								style.Background(cp.surface),
								style.BorderWidth(1),
								style.BorderColor(cp.border),
								style.TextColor(pal.Muted),
								style.Hover(style.BorderColor(pal.BorderStrong), style.TextColor(pal.Ink)),
							)
						}
						pill := ui.ButtonBase().Key("cap-agent-pill-" + ag.ID).
							Style(pillAttrs...).
							Label("Agent 视点 " + ag.Label)
						pill.Children(func() {
							ui.Text(ag.Label).Style(style.FontSize(11.5), style.FontWeight(fw), style.NoWrap(true))
						})
						pill.OnClick(func() {
							p.skills.selectedAgent = ag.ID
							if ag.ID != "all" && p.skills.installFilter == "partial" {
								p.skills.installFilter = "all"
							}
							p.bumpUI()
						})
					}
				})
			})
	})
}

// --- TAB 1: 技能三栏工作台 (Skills 3-Column Master-Detail Workbench) ---

func (p *Page) renderCapSkillsWorkbench(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	busy bool,
	agents []api.CapabilitySkillAgent,
	totalCount, astrorderCount, proprietaryCount, communityCount int,
	scopedCount, installedCount, partialCount, uninstalledCount int,
	skillSig *ui.Signal[string],
	filterSkills func(string) []api.CapabilitySkill,
	resolveActiveSkill func([]api.CapabilitySkill) *api.CapabilitySkill,
	checkedSkills []api.CapabilitySkill,
	needsInstall func(api.CapabilitySkill) bool,
) {
	activeAgentLabel := "全部 Agent"
	if p.skills.selectedAgent != "all" {
		activeAgentLabel = shortAgentLabel(p.skills.selectedAgent, p.skills.selectedAgent)
	}

	ui.Row().
		Key("cap-skills-3col").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			// Column 1: Left Filter Rail (196px)
			p.renderCapFilterRail(
				pal, st, cp, activeAgentLabel,
				totalCount, astrorderCount, proprietaryCount, communityCount,
				scopedCount, installedCount, partialCount, uninstalledCount,
			)

			// Column 2: Middle Scannable Skill Cards Pane (408px)
			p.renderCapSkillListPane(
				pal, st, cp, busy, agents, activeAgentLabel,
				skillSig, filterSkills, resolveActiveSkill, checkedSkills, needsInstall,
			)

			// Column 3: Right Deep Inspector Pane (flex 1)
			p.renderCapSkillInspector(pal, st, cp, busy, agents, skillSig, filterSkills, resolveActiveSkill)
		})
}

func (p *Page) renderCapFilterRail(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	activeAgentLabel string,
	totalCount, astrorderCount, proprietaryCount, communityCount int,
	scopedCount, installedCount, partialCount, uninstalledCount int,
) {
	renderFilterBtn := func(key, label string, count int, active bool, dotCol *style.Color, iconName string, iconCol style.Color, cntBg, cntFg, cntBdr style.Color, onClick func()) {
		btnAttrs := []style.Attr{
			style.Width(style.Fill), style.Height(32), style.Padding(0, 10), style.Gap(6),
			style.Radius(8), style.Align(style.Center), style.Cursor(style.CursorPointer),
		}
		fw := style.Weight(500)
		if active {
			btnAttrs = append(btnAttrs,
				style.Background(st.keyBg),
				style.BorderWidth(1, 1, 2, 1),
				style.BorderColor(st.keyBorder),
				style.Shadow(
					style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
					style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
				),
				style.TextColor(pal.Ink),
			)
			fw = 650
		} else {
			btnAttrs = append(btnAttrs,
				style.BorderWidth(1),
				style.BorderColor(style.Transparent),
				style.TextColor(pal.Muted),
				style.Hover(style.Background(cp.surface), style.BorderColor(cp.border), style.TextColor(pal.Ink)),
			)
		}
		btn := ui.ButtonBase().Key(key).
			Style(btnAttrs...).
			Label(label)
		btn.Children(func() {
			if active {
				ui.Box().
					Style(style.Position(style.Absolute), style.Left(0), style.Top(6), style.Width(3), style.Height(18), style.Background(cp.orange), style.Radius(0, 3, 3, 0))
			}
			if dotCol != nil {
				theme.StatusDot(*dotCol, 7)
			} else if iconName != "" {
				if svg := theme.Icon(iconName); svg != nil {
					if iconCol != (style.Color{}) {
						ui.Icon(svg).Style(style.FontSize(13), style.TextColor(iconCol), style.NoShrink(true))
					} else {
						ui.Icon(svg).Style(style.FontSize(13), style.NoShrink(true))
					}
				}
			}
			ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(fw), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			capCountBadge(cntBg, cntFg, cntBdr, count)
		})
		btn.OnClick(func() {
			onClick()
			p.bumpUI()
		})
	}

	ui.Column().
		Key("capabilities-filter-rail").
		Style(style.Width(198), style.Height(style.Fill), style.NoShrink(true), style.Background(cp.rail), style.BorderColor(cp.rim), style.BorderWidth(0, 1, 0, 0)).
		Children(func() {
			ui.ScrollView().Key("cap-filter-rail-scroll").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
				Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(13, 10), style.Gap(3)).Children(func() {
						ui.Text("安装状态 · "+activeAgentLabel).
							Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(pal.Subtle), style.Padding(0, 6, 4, 6), style.SingleLine(true), style.Ellipsis("…"))

						renderFilterBtn("cap-flt-all", "全部状态", scopedCount, p.skills.installFilter == "all",
							nil, "", style.Color{}, cp.elevated, pal.Muted, cp.border, func() {
								p.skills.installFilter = "all"
							})
						green := cp.green
						renderFilterBtn("cap-flt-installed", "已安装", installedCount, p.skills.installFilter == "installed",
							&green, "", style.Color{}, cp.greenBg, cp.green, cp.greenBdr, func() {
								p.skills.installFilter = "installed"
							})
						if p.skills.selectedAgent == "all" && partialCount > 0 {
							orange := cp.orange
							renderFilterBtn("cap-flt-partial", "待补齐", partialCount, p.skills.installFilter == "partial",
								&orange, "", style.Color{}, cp.orangeBg, cp.orange, cp.orangeBdr, func() {
									p.skills.installFilter = "partial"
								})
						}
						amber := cp.amber
						renderFilterBtn("cap-flt-uninstalled", "未安装", uninstalledCount, p.skills.installFilter == "uninstalled",
							&amber, "", style.Color{}, cp.amberBg, cp.amber, cp.amberBdr, func() {
								p.skills.installFilter = "uninstalled"
							})

						ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Margin(10, 4, 8, 4), style.Background(cp.border))

						ui.Text("能力来源").
							Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(pal.Subtle), style.Padding(0, 6, 4, 6))

						renderFilterBtn("cap-cat-all", "全部技能", totalCount, p.skills.skillCategory == "all",
							nil, "", style.Color{}, cp.elevated, pal.Muted, cp.border, func() {
								p.skills.skillCategory = "all"
							})
						renderFilterBtn("cap-cat-astrorder", "星序技能", astrorderCount, p.skills.skillCategory == "astrorder",
							nil, "code", cp.accent, cp.elevated, pal.Muted, cp.border, func() {
								p.skills.skillCategory = "astrorder"
							})
						renderFilterBtn("cap-cat-proprietary", "私有业务", proprietaryCount, p.skills.skillCategory == "proprietary",
							nil, "shield", cp.amber, cp.elevated, pal.Muted, cp.border, func() {
								p.skills.skillCategory = "proprietary"
							})
						renderFilterBtn("cap-cat-community", "社区开源", communityCount, p.skills.skillCategory == "community",
							nil, "globe", pal.Muted, cp.elevated, pal.Muted, cp.border, func() {
								p.skills.skillCategory = "community"
							})
					})
				})
		})
}

func (p *Page) renderCapSkillListPane(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	busy bool,
	agents []api.CapabilitySkillAgent,
	activeAgentLabel string,
	skillSig *ui.Signal[string],
	filterSkills func(string) []api.CapabilitySkill,
	resolveActiveSkill func([]api.CapabilitySkill) *api.CapabilitySkill,
	checkedSkills []api.CapabilitySkill,
	needsInstall func(api.CapabilitySkill) bool,
) {
	ui.Column().
		Key("capabilities-list-pane").
		Style(style.Width(408), style.Height(style.Fill), style.NoShrink(true), style.Background(cp.bg), style.BorderColor(cp.border), style.BorderWidth(0, 1, 0, 0)).
		Children(func() {
			// Sticky toolbar (.cap-list-toolbar)
			ui.Column().
				Key("cap-list-toolbar").
				Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(7), style.Background(cp.surface), style.BorderColor(cp.border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					// Search input (outside inner Dynamic so typing never loses focus)
					well := ui.Row().
						Style(
							style.Width(style.Fill), style.Height(30), style.Padding(0, 9), style.Gap(6),
							style.Align(style.Center), style.Radius(8), style.Background(st.inputBg),
							style.BorderWidth(1), style.BorderColor(pal.BorderStrong),
							style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
						)
					well.Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(svg).Style(style.FontSize(13), style.TextColor(pal.Muted), style.NoShrink(true))
						}
						ti := ui.TextInputBase(skillSig).
							Placeholder(func() string {
								return fmt.Sprintf("在 %d 个技能中检索名称或描述...", len(filterSkills(skillSig.Get())))
							}).
							OnChange(func() {
								p.skills.skillSearch = skillSig.Peek()
							})
						ti.Key("cap-skill-search-in").
							Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
							Label("搜索技能")

						ui.Show(func() bool { return skillSig.Get() != "" }, func() {
							capMiniActionBtn(pal, st, "cap-skill-search-clr", "x", "", "清空技能搜索", pal.Muted, false, func() {
								p.skills.skillSearch = ""
								skillSig.Set("")
							})
						})
					})

					ui.Dynamic(func() {
						filteredSkills := filterSkills(skillSig.Get())
						// Selection helpers (.cap-select-bar)
						anyNeedsInstall := false
						for _, sk := range filteredSkills {
							if needsInstall(sk) {
								anyNeedsInstall = true
								break
							}
						}
						ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center), style.Wrap(true)).Children(func() {
							capMiniActionBtn(pal, st, "cap-sel-all", "check-circle", fmt.Sprintf("全选当前 (%d)", len(filteredSkills)), "全选当前", pal.Muted, len(filteredSkills) == 0, func() {
								for _, sk := range filteredSkills {
									p.skills.checkedSkillKeys[getSkillKey(sk)] = true
								}
								p.bumpUI()
							})
							capMiniActionBtn(pal, st, "cap-sel-missing", "", "只选未安装", "只选未安装", pal.Muted, !anyNeedsInstall, func() {
								p.skills.checkedSkillKeys = make(map[string]bool)
								for _, sk := range filteredSkills {
									if needsInstall(sk) {
										p.skills.checkedSkillKeys[getSkillKey(sk)] = true
									}
								}
								p.bumpUI()
							})
							ui.Box().Style(style.Grow(1))
							if len(checkedSkills) > 0 {
								capMiniActionBtn(pal, st, "cap-sel-clear", "", "清空已选", "清空已选", pal.Muted, false, func() {
									p.skills.checkedSkillKeys = make(map[string]bool)
									p.bumpUI()
								})
							}
						})
					})

					// Batch Dispatch Bar (.cap-batch-bar) when >= 1 item checked
					if len(checkedSkills) > 0 {
						ui.Row().
							Key("cap-batch-bar").
							Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(cp.orangeBg), style.BorderWidth(1), style.BorderColor(cp.orangeBdr)).
							Children(func() {
								ui.Textf("已勾选 %d 个技能", len(checkedSkills)).
									Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
								braunButton(pal, "cap-batch-dispatch-btn", btnAccent, "send", fmt.Sprintf("批量分发 (%d)", len(checkedSkills)), busy || len(agents) == 0).OnClick(func() {
									p.openSkillDispatchModal(checkedSkills, false, agents)
									p.bumpUI()
								})
							})
					}
				})

			// Scrollable compact cards list
			ui.ScrollView().Key("cap-skills-list-scroll").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
				Children(func() {
					ui.Dynamic(func() {
						q := skillSig.Get()
						filteredSkills := filterSkills(q)
						activeSkill := resolveActiveSkill(filteredSkills)
						ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10, 14, 10), style.Gap(6)).Children(func() {
							if len(filteredSkills) == 0 {
								ui.Column().Style(style.Width(style.Fill), style.Padding(40, 16), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
									ui.Text("无匹配的技能资产").Style(style.FontSize(13), style.TextColor(pal.Subtle))
									if q != "" || p.skills.installFilter != "all" || p.skills.skillCategory != "all" {
										braunButton(pal, "cap-skills-reset-flt", btnSecondary, "refresh", "重置筛选条件", false).OnClick(func() {
											p.skills.skillSearch = ""
											skillSig.Set("")
											p.skills.installFilter = "all"
											p.skills.skillCategory = "all"
											p.bumpUI()
										})
									}
								})
								return
							}

							for i, sk := range filteredSkills {
								sk := sk
								key := getSkillKey(sk)
								isSelected := activeSkill != nil && getSkillKey(*activeSkill) == key
								isChecked := p.skills.checkedSkillKeys[key]
								installedAgents := getSkillInstalledAgents(sk)
								installedSet := make(map[string]bool, len(installedAgents))
								for _, a := range installedAgents {
									installedSet[a] = true
								}
								displayTitle := getSkillDisplayTitle(sk)
								installedForView := isSkillInstalledForView(sk, p.skills.selectedAgent)

								// Status pill
								pillText := "未安装"
								pillBg, pillFg, pillBdr := cp.elevated, pal.Subtle, cp.border
								showCheck := false
								if p.skills.selectedAgent != "all" {
									if installedForView {
										pillText = "已安装 · " + activeAgentLabel
										pillBg, pillFg, pillBdr = cp.greenBg, cp.green, cp.greenBdr
										showCheck = true
									} else {
										pillText = "未安装 · " + activeAgentLabel
									}
								} else if len(installedAgents) > 0 {
									showCheck = true
									if len(agents) > 0 && len(installedAgents) >= len(agents) {
										pillText = fmt.Sprintf("已全装 %d/%d", len(installedAgents), len(agents))
										pillBg, pillFg, pillBdr = cp.greenBg, cp.green, cp.greenBdr
									} else if len(agents) > 0 {
										pillText = fmt.Sprintf("已装 %d/%d", len(installedAgents), len(agents))
										pillBg, pillFg, pillBdr = cp.orangeBg, cp.orange, cp.orangeBdr
									} else {
										pillText = fmt.Sprintf("已装 %d", len(installedAgents))
										pillBg, pillFg, pillBdr = cp.orangeBg, cp.orange, cp.orangeBdr
									}
								}

								cardBg := cp.cardBg
								cardBdr := cp.border
								if isChecked {
									cardBg = cp.orangeBg
									cardBdr = cp.orangeBdr
								}
								if isSelected {
									cardBg = st.keyBg
									cardBdr = st.keyBorder
								}

								cardAttrs := []style.Attr{
									style.Width(style.Fill), style.Padding(10, 12), style.Gap(7),
									style.Radius(10), style.Background(cardBg), style.BorderColor(cardBdr),
								}
								if isSelected {
									cardAttrs = append(cardAttrs,
										style.BorderWidth(1, 1, 2, 1),
										style.Shadow(
											style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
											style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
										),
									)
								} else {
									cardAttrs = append(cardAttrs,
										style.BorderWidth(1),
										style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow}),
									)
								}
								card := ui.Column().
									Key(fmt.Sprintf("cap-skill-card-%d-%s", i, sk.Name)).
									Style(cardAttrs...)
								card.Children(func() {
									if isSelected {
										ui.Box().
											Style(style.Position(style.Absolute), style.Left(0), style.Top(10), style.Bottom(10), style.Width(3), style.Background(cp.orange), style.Radius(0, 3, 3, 0))
									}

									// Top row: Checkbox + Clickable Title/Desc/Status
									ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
										ui.Box().Style(style.Padding(2, 0, 0, 0), style.NoShrink(true)).Children(func() {
											capCheckbox(pal, cp, fmt.Sprintf("cap-sk-chk-%d-%s", i, sk.Name), "选择技能 "+displayTitle, isChecked, false, func() {
												if p.skills.checkedSkillKeys[key] {
													delete(p.skills.checkedSkillKeys, key)
												} else {
													p.skills.checkedSkillKeys[key] = true
												}
												p.bumpUI()
											})
										})

										bodyBtn := ui.ButtonBase().Key(fmt.Sprintf("cap-sk-sel-%d-%s", i, sk.Name)).
											Style(style.Grow(1), style.MinWidth(0), style.Direction(style.Vertical), style.Gap(3), style.Align(style.Stretch), style.Cursor(style.CursorPointer)).
											Label("查看技能 " + displayTitle)
										bodyBtn.Children(func() {
											ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
												ui.Text(displayTitle).
													Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

												// Status pill
												ui.Row().
													Style(style.Height(20), style.Padding(0, 7), style.Gap(3), style.Radius(99), style.Align(style.Center), style.Background(pillBg), style.BorderWidth(1), style.BorderColor(pillBdr), style.NoShrink(true)).
													Children(func() {
														if showCheck {
															if svg := theme.Icon("check"); svg != nil {
																ui.Icon(svg).Style(style.FontSize(10), style.TextColor(pillFg), style.NoShrink(true))
															}
														}
														ui.Text(pillText).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(pillFg), style.NoWrap(true))
													})
											})

											if isAstrorderSkill(sk) && displayTitle != sk.Name {
												ui.Text(sk.Name).
													Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
											}

											desc := firstNonEmpty(sk.Description, "未提供描述")
											ui.Text(desc).
												Style(style.FontSize(11.5), style.LineHeight(1.42), style.TextColor(pal.Muted), style.MaxLines(2), style.Ellipsis("…"))
										})
										bodyBtn.OnClick(func() {
											p.skills.selectedSkillKey = key
											p.bumpUI()
										})
									})

									// Bottom footer: compact Agent installation chips + source label
									ui.Row().
										Style(style.Width(style.Fill), style.Padding(6, 0, 0, 0), style.Gap(6), style.Align(style.Center), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).
										Children(func() {
											ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Wrap(true), style.Gap(4), style.Align(style.Center)).Children(func() {
												for _, ag := range agents {
													has := installedSet[strings.ToLower(ag.ID)]
													cBg, cFg, cBdr := style.Transparent, pal.Subtle, cp.border
													prefix := "○ "
													if has {
														cBg, cFg, cBdr = cp.greenBg, cp.green, cp.greenBdr
														prefix = "✓ "
													}
													ui.Row().
														Style(style.Height(18), style.Padding(0, 6), style.Radius(5), style.Align(style.Center), style.Background(cBg), style.BorderWidth(1), style.BorderColor(cBdr), style.NoShrink(true)).
														Children(func() {
															ui.Text(prefix+shortAgentLabel(ag.ID, ag.Label)).
																Style(style.FontSize(10), style.FontWeight(600), style.TextColor(cFg), style.NoWrap(true))
														})
												}
											})
											srcLbl := firstNonEmpty(sk.Source, "本地")
											if isOfficialSkill(sk) {
												srcLbl = "星序官方"
											} else if isPluginSkill(sk) {
												srcLbl = "星序插件"
											}
											ui.Text(srcLbl).Style(style.FontSize(10.5), style.TextColor(pal.Subtle), style.NoWrap(true), style.NoShrink(true))
										})
								})
							}
						})
					})
				})
		})
}

func (p *Page) renderCapSkillInspector(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	busy bool,
	agents []api.CapabilitySkillAgent,
	skillSig *ui.Signal[string],
	filterSkills func(string) []api.CapabilitySkill,
	resolveActiveSkill func([]api.CapabilitySkill) *api.CapabilitySkill,
) {
	ui.Column().
		Key("capabilities-inspector-pane").
		Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Background(cp.surface)).
		Children(func() {
			ui.Dynamic(func() {
				filteredSkills := filterSkills(skillSig.Get())
				activeSkill := resolveActiveSkill(filteredSkills)
				if activeSkill == nil {
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24)).Children(func() {
						ui.Text("请在左侧选择一个技能查看详情与安装状态").Style(style.FontSize(13), style.TextColor(pal.Subtle))
					})
					return
				}

				sk := *activeSkill
				installed := getSkillInstalledAgents(sk)
				installedSet := make(map[string]bool, len(installed))
				for _, a := range installed {
					installedSet[a] = true
				}
				missingAgents := make([]api.CapabilitySkillAgent, 0, len(agents))
				for _, ag := range agents {
					if !installedSet[strings.ToLower(ag.ID)] {
						missingAgents = append(missingAgents, ag)
					}
				}

				// Inspector top metadata header (.inspector-top-meta)
				ui.Column().
					Key("inspector-top-meta").
					Style(style.Width(style.Fill), style.Padding(15, 20, 13, 20), style.Gap(10), style.Background(cp.cardBg), style.BorderColor(cp.border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start), style.Wrap(true)).Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(200), style.Gap(4)).Children(func() {
								ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Text(getSkillDisplayTitle(sk)).
										Style(style.FontSize(17), style.FontWeight(700), style.TextColor(pal.Ink))
									srcBadgeText := firstNonEmpty(sk.Source, "本机技能源")
									srcBg, srcFg, srcBdr := cp.elevated, pal.Muted, cp.border
									if isOfficialSkill(sk) {
										srcBadgeText = "星序官方源"
										srcBg, srcFg, srcBdr = cp.accentBg, cp.accent, cp.accent
									} else if isPluginSkill(sk) {
										srcBadgeText = "星序插件源"
										srcBg, srcFg, srcBdr = cp.greenBg, cp.green, cp.greenBdr
									}
									braunPill(srcBg, srcFg, srcBdr, nil, srcBadgeText)
								})

								metaLine := "路径: " + firstNonEmpty(sk.Path, "未提供路径")
								if isOfficialSkill(sk) {
									metaLine = "模块标识: " + sk.Name
								} else if isPluginSkill(sk) {
									metaLine = fmt.Sprintf("插件来源: %s · %s", firstNonEmpty(sk.PluginID, "plugin"), sk.Name)
								}
								ui.Text(metaLine).
									Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true)).
									TruncateMiddle()
							})

							// Action buttons
							ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								if len(missingAgents) > 0 {
									braunButton(pal, "cap-insp-dispatch-missing", btnAccent, "send", fmt.Sprintf("分发到未安装 (%d)", len(missingAgents)), busy || len(agents) == 0).OnClick(func() {
										p.openSkillDispatchModal([]api.CapabilitySkill{sk}, true, agents)
										p.bumpUI()
									})
								}
								braunButton(pal, "cap-insp-dispatch-one", btnSecondary, "send", "分发到 Agent", busy || len(agents) == 0).OnClick(func() {
									p.openSkillDispatchModal([]api.CapabilitySkill{sk}, false, agents)
									p.bumpUI()
								})
								if isPluginManagedSource(sk.Source) {
									braunButton(pal, "cap-insp-plugin-link", btnSoft, "puzzle", "插件: "+pluginSourceName(sk.Source), false).OnClick(func() {
										p.skills.activeSubTab = capSubTabPlugins
										p.bumpUI()
									})
								} else if !isAstrorderSkill(sk) {
									braunButton(pal, "cap-insp-uninstall", btnDanger, "trash", "卸载", p.client == nil).OnClick(func() {
										p.uninstallSkillAsync(p.skills.selectedTarget, sk.Name)
									})
								}
							})
						})

						// Current Node Installation Matrix Strip (.cap-inspector-matrix)
						matrix := ui.Row().
							Key("cap-inspector-matrix").
							Style(
								style.Width(style.Fill), style.Padding(7, 10), style.Gap(7), style.Wrap(true),
								style.Align(style.Center), style.Radius(8), style.Background(cp.elevated),
								style.BorderWidth(1), style.BorderColor(cp.border),
								style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
							)
						matrix.Children(func() {
							ui.Text(p.activeTargetName()+" 安装状态:").
								Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Muted), style.NoWrap(true))
							for _, ag := range agents {
								ok := installedSet[strings.ToLower(ag.ID)]
								cBg, cFg, cBdr := cp.surface, pal.Subtle, cp.border
								txt := "○ 未安装 · " + shortAgentLabel(ag.ID, ag.Label)
								if ok {
									cBg, cFg, cBdr = cp.greenBg, cp.green, cp.greenBdr
									txt = "✓ 已安装 · " + shortAgentLabel(ag.ID, ag.Label)
								}
								ui.Row().
									Style(style.Height(20), style.Padding(0, 7), style.Radius(5), style.Align(style.Center), style.Background(cBg), style.BorderWidth(1), style.BorderColor(cBdr), style.NoShrink(true)).
									Children(func() {
										ui.Text(txt).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(cFg), style.NoWrap(true))
									})
							}
						})
					})

				// Inspector Sub-Tabs (.inspector-tabs-header)
				ui.Row().
					Key("inspector-tabs-header").
					Style(style.Width(style.Fill), style.Padding(0, 20), style.Gap(18), style.Background(cp.rail), style.BorderColor(cp.border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						renderInspTab := func(id, label string) {
							active := p.skills.inspectorTab == id
							btnAttrs := []style.Attr{
								style.Padding(9, 2), style.Cursor(style.CursorPointer),
								style.BorderWidth(0, 0, 2, 0),
							}
							fw := style.Weight(550)
							if active {
								btnAttrs = append(btnAttrs,
									style.BorderColor(cp.orange),
									style.TextColor(pal.Ink),
								)
								fw = 650
							} else {
								btnAttrs = append(btnAttrs,
									style.BorderColor(style.Transparent),
									style.TextColor(pal.Muted),
									style.Hover(style.TextColor(pal.Ink)),
								)
							}
							btn := ui.ButtonBase().Key("cap-insp-tab-" + id).
								Style(btnAttrs...).
								Label(label)
							btn.Children(func() {
								ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(fw), style.NoWrap(true))
							})
							btn.OnClick(func() {
								p.skills.inspectorTab = id
								p.bumpUI()
							})
						}
						renderInspTab("spec", "SKILL.md 规范与定义")
						renderInspTab("install", "安装分布与来源")
					})

				// Scrollable Inspector Body
				ui.ScrollView().Key("cap-inspector-scroll").
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Padding(16, 20, 24, 20), style.Gap(12)).Children(func() {
							if p.skills.inspectorTab == "install" {
								braunCard(pal, "cap-insp-agents-card", "节点「"+p.activeTargetName()+"」各 Agent 安装详情", "", nil, func() {
									for _, ag := range agents {
										ag := ag
										ok := installedSet[strings.ToLower(ag.ID)]
										ui.Row().
											Key("cap-insp-ag-row-"+ag.ID).
											Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(7), style.Background(cp.elevated), style.BorderWidth(1), style.BorderColor(cp.border)).
											Children(func() {
												ui.Text(ag.Label).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
												if ok {
													braunPill(cp.greenBg, cp.green, cp.greenBdr, nil, "✓ 已安装")
												} else {
													braunPill(cp.surface, pal.Subtle, cp.border, nil, "未安装")
													braunAccessButton(pal, "cap-insp-quick-inst-"+ag.ID, btnSoft, "send", "安装", "安装到 "+ag.Label, p.client == nil).OnClick(func() {
														p.startSingleSkillDirectDispatch(sk, p.skills.selectedTarget, ag.ID)
													})
												}
											})
									}
								})

								pathInfo := sk.Path
								if pathInfo == "" {
									if isOfficialSkill(sk) {
										pathInfo = "星序内置官方技能目录（按目标 Agent 模板动态生成）"
									} else if isPluginSkill(sk) {
										pathInfo = "星序已启用插件贡献技能（随插件开关自动同步）"
									} else {
										pathInfo = "未提供路径"
									}
								}
								braunCard(pal, "cap-insp-source-card", "来源与路径", "", func() {
									if sk.Scope != "" {
										braunPill(cp.elevated, pal.Muted, cp.border, nil, "Scope: "+sk.Scope)
									}
								}, func() {
									ui.Text(pathInfo).Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.5), style.TextColor(pal.Ink))
								})
							} else {
								if strings.TrimSpace(sk.Description) != "" {
									braunCard(pal, "cap-insp-desc-card", "技能描述", "", nil, func() {
										ui.Text(sk.Description).Style(style.FontSize(13), style.LineHeight(1.6), style.TextColor(pal.Ink))
									})
								}
								braunCard(pal, "cap-insp-code-card", "SKILL.md 原文", "", nil, func() {
									rawContent := strings.TrimSpace(sk.Content)
									if rawContent == "" {
										rawContent = "当前来源未提供 SKILL.md 原文。"
									}
									well := ui.Box().
										Style(
											style.Width(style.Fill), style.Padding(12, 14), style.Radius(8),
											style.Background(cp.codeBg), style.BorderWidth(1), style.BorderColor(cp.border),
											style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: st.wellShadow, Inset: true}),
										)
									well.Children(func() {
										ui.Text(rawContent).
											Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.6), style.TextColor(pal.Ink))
									})
								})
							}
						})
					})
			})
		})
}

// --- TAB 2: MCP 服务器控制台 ---

func (p *Page) renderCapMCPTab(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	mcpSig *ui.Signal[string],
	filterMCP func(string) []api.CapabilityMCPServer,
) {
	ui.ScrollView().Key("cap-mcp-scroll").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(18, 22, 28, 22), style.Gap(14)).Children(func() {
				// Header + search bar (outside inner Dynamic so typing never loses focus)
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(220), style.Gap(2)).Children(func() {
						ui.Text("MCP 服务器管理").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
						ui.Textf("在 [%s] 上注册的协议服务器。", p.activeTargetName()).Style(style.FontSize(12), style.TextColor(pal.Muted))
					})
					well := ui.Row().
						Style(
							style.Width(230), style.Height(30), style.Padding(0, 9), style.Gap(6),
							style.Align(style.Center), style.Radius(8), style.Background(st.inputBg),
							style.BorderWidth(1), style.BorderColor(pal.BorderStrong),
							style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
						)
					well.Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(pal.Muted), style.NoShrink(true))
						}
						ti := ui.TextInputBase(mcpSig).
							Placeholder("筛选 MCP 名称或端点...").
							OnChange(func() {
								p.skills.mcpSearch = mcpSig.Peek()
							})
						ti.Key("cap-mcp-search-in").
							Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
							Label("搜索 MCP")
						ui.Show(func() bool { return mcpSig.Get() != "" }, func() {
							capMiniActionBtn(pal, st, "cap-mcp-search-clr", "x", "", "清空 MCP 搜索", pal.Muted, false, func() {
								p.skills.mcpSearch = ""
								mcpSig.Set("")
							})
						})
					})
				})

				ui.Dynamic(func() {
					servers := filterMCP(mcpSig.Get())
					if len(servers) == 0 {
						braunCard(pal, "cap-mcp-empty", "当前节点下暂无匹配的 MCP 服务器配置", "可点击右上角「新建 MCP」写入 Agent 配置文件。", nil, nil)
						return
					}

					capCardGrid("cap-mcp-grid", 2, len(servers), 12, func(idx int) {
						srv := servers[idx]
						key := mcpServerKey(srv.Agent, srv.Name)
						pluginManaged := isPluginManagedSource(srv.Source)
						ping := p.skills.mcpPingMap[key]
						agBg, agFg, agBdr := agentToneColors(pal, cp, srv.Agent)

						card := ui.Column().
							Key(fmt.Sprintf("cap-mcp-card-%d-%s", idx, key)).
							Style(
								style.Width(style.Fill), style.Grow(1), style.Padding(14, 16), style.Gap(10),
								style.Radius(11), style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border),
								style.Shadow(
									style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
									style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow},
								),
							)
						card.Children(func() {
							// Top row: Name + Agent badge | Switch + Edit/Dispatch/Delete
							ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
									ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
										if svg := theme.Icon("layers"); svg != nil {
											ui.Icon(svg).Style(style.FontSize(14), style.TextColor(pal.Muted), style.NoShrink(true))
										}
										ui.Text(srv.Name).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink))
										braunPill(agBg, agFg, agBdr, nil, shortAgentLabel(srv.Agent, srv.Agent))
									})
									ui.Row().Style(style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
										trBg, trFg := pal.BlueSoft, pal.Blue
										if strings.EqualFold(srv.Transport, "stdio") {
											trBg, trFg = cp.accentBg, cp.accent
										}
										braunPill(trBg, trFg, trFg, nil, strings.ToUpper(firstNonEmpty(srv.Transport, "stdio")))
										if srv.Enabled {
											g := cp.green
											braunPill(cp.greenBg, cp.green, cp.greenBdr, &g, "已启用")
										} else {
											braunPill(cp.elevated, pal.Muted, cp.border, nil, "已停用")
										}
										if pluginManaged {
											braunPill(cp.orangeBg, cp.orange, cp.orangeBdr, nil, "插件: "+pluginSourceName(srv.Source))
										}
										if strings.Contains(srv.URL, "/mcp/") {
											braunPill(cp.accentBg, cp.accent, cp.accent, nil, "走星序网关")
										}
									})
								})

								ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
									braunSwitch(pal, "cap-mcp-sw-"+key, "切换 MCP 服务 "+srv.Name, srv.Enabled, pluginManaged || p.client == nil, func() {
										p.toggleMCPAsync(srv, !srv.Enabled)
									})
									if !pluginManaged {
										capMiniActionBtn(pal, st, "cap-mcp-edit-"+key, "edit", "", "编辑 MCP "+srv.Name, pal.Muted, false, func() {
											p.openEditMCPModal(srv)
											p.bumpUI()
										})
										capMiniActionBtn(pal, st, "cap-mcp-disp-"+key, "send", "", "分发 MCP "+srv.Name, cp.accent, false, func() {
											p.openSingleDispatchModal("mcp", srv.Name, srv.Agent, srv.Name, nil)
											p.bumpUI()
										})
										capMiniActionBtn(pal, st, "cap-mcp-del-"+key, "trash", "", "删除 MCP "+srv.Name, cp.red, p.client == nil, func() {
											p.deleteMCPAsync(srv)
										})
									}
								})
							})

							// Endpoint URL or CLI
							endpoint := "URL: " + srv.URL
							if srv.URL == "" {
								endpoint = "CLI: " + strings.TrimSpace(srv.Command+" "+strings.Join(srv.Args, " "))
							}
							ui.Box().
								Style(style.Width(style.Fill), style.Padding(7, 9), style.Radius(7), style.Background(cp.elevated), style.BorderWidth(1), style.BorderColor(cp.border)).
								Children(func() {
									ui.Text(endpoint).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true)).TruncateMiddle()
								})

							// Tools list if present
							if len(srv.Tools) > 0 {
								ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Padding(6, 0, 0, 0), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
									ui.Textf("已暴露工具 (%d):", len(srv.Tools)).Style(style.FontSize(11), style.TextColor(pal.Muted))
									ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(4)).Children(func() {
										limit := len(srv.Tools)
										if limit > 8 {
											limit = 8
										}
										for _, tool := range srv.Tools[:limit] {
											braunPill(cp.accentBg, cp.accent, style.Color{}, nil, tool)
										}
										if len(srv.Tools) > limit {
											braunPill(cp.elevated, pal.Muted, cp.border, nil, fmt.Sprintf("+%d", len(srv.Tools)-limit))
										}
									})
								})
							}

							ui.Box().Style(style.Grow(1))

							// Card footer: Ping status + Import to Gateway + Ping button
							ui.Row().
								Style(style.Width(style.Fill), style.Padding(8, 0, 0, 0), style.Gap(6), style.Align(style.Center), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).
								Children(func() {
									statusTxt := "就绪"
									statusCol := pal.Muted
									if ping.Loading {
										statusTxt = "正在探活..."
									} else if ping.HasRes {
										statusTxt = ping.Text
										if ping.OK {
											statusCol = cp.green
										} else {
											statusCol = cp.red
										}
									}
									ui.Text(statusTxt).Style(style.FontSize(11.5), style.TextColor(statusCol), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))

									if !pluginManaged && srv.URL != "" && !strings.Contains(srv.URL, "/mcp/") {
										capMiniActionBtn(pal, st, "cap-mcp-gw-imp-"+key, "network", "纳管到网关", "纳管到网关 "+srv.Name, cp.accent, false, func() {
											sCopy := srv
											p.openGatewayImportModal(&sCopy)
											p.skills.activeSubTab = capSubTabMCPGateway
											p.bumpUI()
										})
									}
									capMiniActionBtn(pal, st, "cap-mcp-ping-"+key, "activity", "探活测试", "探活测试 "+srv.Name, cp.green, ping.Loading || p.client == nil, func() {
										p.pingMCPAsync(srv)
									})
								})
						})
					})
				})
			})
		})
}

// --- TAB 3: 星序 MCP 网关 (1:1 MCPGatewayPanel.tsx) ---

func (p *Page) renderCapMCPGatewayTab(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
) {
	netInfo := p.skills.gateway.Network
	localBase := firstNonEmpty(netInfo.LocalBaseURL, "http://127.0.0.1:30001")
	effectiveBase := firstNonEmpty(netInfo.EffectiveLAN, localBase)
	services := p.skills.gateway.Services
	logs := p.skills.gateway.Logs

	ui.ScrollView().Key("cap-gw-scroll").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(18, 22, 28, 22), style.Gap(14)).Children(func() {
				// Top Gateway Info & Network Reachability Banner Card
				banner := ui.Column().
					Key("cap-gw-banner").
					Style(
						style.Width(style.Fill), style.Padding(15, 18), style.Gap(10), style.Radius(12),
						style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border),
						style.Shadow(
							style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
							style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow},
						),
					)
				banner.Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start), style.Wrap(true)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(280), style.Gap(5)).Children(func() {
							ui.Row().Style(style.Wrap(true), style.Gap(7), style.Align(style.Center)).Children(func() {
								if svg := theme.Icon("network"); svg != nil {
									ui.Icon(svg).Style(style.FontSize(16), style.TextColor(cp.accent), style.NoShrink(true))
								}
								ui.Text("星序 MCP 网关").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
								braunPill(cp.accentBg, cp.accent, cp.accent, nil, "统一代理 · 多账号 Key 热切")
								if netInfo.LANAccessible {
									g := cp.green
									braunPill(cp.greenBg, cp.green, cp.greenBdr, &g, "局域网可达")
								} else {
									a := cp.amber
									braunPill(cp.amberBg, cp.amber, cp.amberBdr, &a, "仅本机监听")
								}
							})
							ui.Text("各机器 Agent 只需一次性指向星序网关地址，上游真实 API Key 加密托管在星序内；换号或轮换 Key 时在此一键切换，所有机器下一次调用立即生效。").
								Style(style.FontSize(12), style.LineHeight(1.5), style.TextColor(pal.Muted))
						})

						ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							braunButton(pal, "cap-gw-logs-btn", btnSecondary, "tasks", fmt.Sprintf("调用日志 (%d)", len(logs)), false).OnClick(func() {
								p.skills.gwLogsOpen = true
								p.bumpUI()
							})
							braunButton(pal, "cap-gw-import-btn", btnSoft, "download", "从现有 Agent 导入", false).OnClick(func() {
								p.openGatewayImportModal(nil)
								p.bumpUI()
							})
							braunButton(pal, "cap-gw-create-btn", btnAccent, "plus", "新建网关 MCP", false).OnClick(func() {
								p.openGatewayCreateModal()
								p.bumpUI()
							})
						})
					})

					// Gateway URLs + Copy + Custom Base URL Editor
					ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(10), style.Align(style.Center), style.Padding(8, 10), style.Radius(8), style.Background(cp.elevated), style.BorderWidth(1), style.BorderColor(cp.border)).Children(func() {
						ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
							ui.Text("本机入口:").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
							ui.Text(localBase+"/mcp/<slug>").Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink))
							capMiniActionBtn(pal, st, "cap-gw-copy-local", "copy", "", "复制本机网关入口", pal.Muted, false, func() {
								copyToClipboard(localBase + "/mcp/")
								p.setTabStatus(state.SettingsTabSkills, "", "已复制本机网关入口地址")
							})
						})
						ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
							ui.Text("跨机入口:").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
							ui.Text(effectiveBase+"/mcp/<slug>").Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink))
							capMiniActionBtn(pal, st, "cap-gw-copy-lan", "copy", "", "复制跨机网关入口", pal.Muted, false, func() {
								copyToClipboard(effectiveBase + "/mcp/")
								p.setTabStatus(state.SettingsTabSkills, "", "已复制跨机网关入口地址")
							})
						})
						if !p.skills.gwEditingBase {
							capMiniActionBtn(pal, st, "cap-gw-edit-base-btn", "edit", "自定义跨机基地址", "自定义跨机基地址", pal.Muted, false, func() {
								p.skills.gwEditingBase = true
								p.bumpUI()
							})
						} else {
							ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
								ui.Box().Style(style.Width(220)).Children(func() {
									braunFieldInput(pal, "cap-gw-base-in", "", "http://192.168.1.50:30001", &p.skills.gwCustomBaseDraft, false)
								})
								braunButton(pal, "cap-gw-base-save", btnPrimary, "check", "保存", p.client == nil).OnClick(func() {
									base := strings.TrimSpace(p.skills.gwCustomBaseDraft)
									p.skills.gwEditingBase = false
									p.saveGatewayBaseAsync(base)
									p.bumpUI()
								})
								braunButton(pal, "cap-gw-base-cancel", btnSecondary, "", "取消", false).OnClick(func() {
									p.skills.gwEditingBase = false
									p.bumpUI()
								})
							})
						}
					})

					if !netInfo.LANAccessible && netInfo.ListenAddr != "" {
						braunBanner(pal, "cap-gw-lan-warn", "warn",
							fmt.Sprintf("当前星序仅监听 %s：本机与 WSL Agent 可直接访问；如需远端 SSH 机器直连，请在「设置 → 网络」开启局域网监听。", netInfo.ListenAddr))
					}
				})

				// Managed Services List
				if len(services) == 0 {
					braunCard(pal, "cap-gw-empty", "尚未纳管任何 MCP 网关服务",
						fmt.Sprintf("你可以直接从「%s」现有的 HTTP MCP 一键导入，或手动新建网关服务并添加多个账号 Key 档案。", p.activeTargetName()),
						nil, func() {
							ui.Row().Style(style.Gap(8)).Children(func() {
								braunButton(pal, "cap-gw-empty-imp", btnSoft, "download", "从现有 Agent 一键导入", false).OnClick(func() {
									p.openGatewayImportModal(nil)
									p.bumpUI()
								})
								braunButton(pal, "cap-gw-empty-new", btnAccent, "plus", "新建网关 MCP", false).OnClick(func() {
									p.openGatewayCreateModal()
									p.bumpUI()
								})
							})
						})
					return
				}

				for sIdx, srv := range services {
					srv := srv
					gatewayURL := strings.TrimRight(effectiveBase, "/") + "/mcp/" + srv.Slug
					activeProbe := p.skills.gwProbeMap[srv.ID+":active"]

					card := ui.Column().
						Key(fmt.Sprintf("cap-gw-srv-%d-%s", sIdx, srv.ID)).
						Style(
							style.Width(style.Fill), style.Padding(15, 18), style.Gap(11), style.Radius(12),
							style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border),
							style.Shadow(
								style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
								style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow},
							),
						)
					card.Children(func() {
						// Service Header
						ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start), style.Wrap(true)).Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(240), style.Gap(4)).Children(func() {
								ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
									if svg := theme.Icon("network"); svg != nil {
										ui.Icon(svg).Style(style.FontSize(15), style.TextColor(cp.accent), style.NoShrink(true))
									}
									ui.Text(firstNonEmpty(srv.DisplayName, srv.Slug)).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink))
									braunPill(cp.elevated, pal.Ink, cp.border, nil, "/mcp/"+srv.Slug)
									if srv.ManagedByPlugin != "" {
										braunPill(pal.VioletSoft, pal.Violet, pal.Border, nil, "插件托管 · "+srv.ManagedByPlugin)
									}
									if srv.Enabled {
										g := cp.green
										braunPill(cp.greenBg, cp.green, cp.greenBdr, &g, "运行中")
									} else {
										braunPill(cp.elevated, pal.Muted, cp.border, nil, "已停用")
									}
									if srv.AutoFailover {
										braunPill(cp.orangeBg, cp.orange, cp.orangeBdr, nil, "401/429 自动切号")
									}
									if srv.TotalCalls > 0 {
										meta := fmt.Sprintf("%d 次调用", srv.TotalCalls)
										if srv.LastLatencyMS > 0 {
											meta += fmt.Sprintf(" · %dms", srv.LastLatencyMS)
										}
										braunPill(cp.elevated, pal.Muted, cp.border, nil, meta)
									}
								})
								if srv.Description != "" {
									ui.Text(srv.Description).Style(style.FontSize(12), style.TextColor(pal.Muted))
								}
							})

							ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
									ui.Text("自动切号").Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.NoWrap(true))
									braunSwitch(pal, "cap-gw-fo-"+srv.ID, "自动切号 "+srv.Slug, srv.AutoFailover, p.client == nil, func() {
										next := !srv.AutoFailover
										p.patchGatewayServiceAsync(srv.ID, api.MCPGatewayUpdateRequest{AutoFailover: &next})
									})
								})
								braunSwitch(pal, "cap-gw-en-"+srv.ID, "启停网关服务 "+srv.DisplayName, srv.Enabled, p.client == nil, func() {
									next := !srv.Enabled
									p.patchGatewayServiceAsync(srv.ID, api.MCPGatewayUpdateRequest{Enabled: &next})
								})
								capMiniActionBtn(pal, st, "cap-gw-edit-"+srv.ID, "edit", "", "编辑网关服务 "+srv.DisplayName, pal.Muted, false, func() {
									p.openGatewayEditModal(srv, false)
									p.bumpUI()
								})
								capMiniActionBtn(pal, st, "cap-gw-del-"+srv.ID, "trash", "", "删除网关服务 "+srv.DisplayName, cp.red, p.client == nil, func() {
									p.deleteGatewayServiceAsync(srv.ID, srv.DisplayName)
								})
							})
						})

						// Endpoints Summary Strip
						ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(12), style.Align(style.Center), style.Padding(7, 10), style.Radius(8), style.Background(cp.elevated), style.BorderWidth(1), style.BorderColor(cp.border)).Children(func() {
							ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
								ui.Text("网关地址:").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Muted))
								ui.Text(gatewayURL).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Ink))
								capMiniActionBtn(pal, st, "cap-gw-copy-url-"+srv.ID, "copy", "", "复制网关地址 "+srv.Slug, pal.Muted, false, func() {
									copyToClipboard(gatewayURL)
									p.setTabStatus(state.SettingsTabSkills, "", "已复制网关地址："+gatewayURL)
								})
							})
							ui.Text("上游: "+srv.UpstreamURL).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true)).TruncateMiddle()
							ui.Text("Token: "+firstNonEmpty(srv.GatewayTokenMasked, "—")).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
						})

						// Multi-Account Key Hot-Switcher
						ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(10, 0, 0, 0), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
								if svg := theme.Icon("key"); svg != nil {
									ui.Icon(svg).Style(style.FontSize(13), style.TextColor(pal.Muted), style.NoShrink(true))
								}
								ui.Textf("上游账号与 Key 档案 (%d)", len(srv.Accounts)).Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Ink))
								ui.Text("点击切换即刻全网生效，无需改 Agent 配置").Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								capMiniActionBtn(pal, st, "cap-gw-add-acc-"+srv.ID, "plus", "添加账号", "添加账号 "+srv.DisplayName, cp.accent, false, func() {
									p.openGatewayEditModal(srv, true)
									p.bumpUI()
								})
							})

							if len(srv.Accounts) > 0 {
								capCardGrid("cap-gw-accs-"+srv.ID, 2, len(srv.Accounts), 8, func(aIdx int) {
									acc := srv.Accounts[aIdx]
									isActive := acc.ID == srv.ActiveAccountID
									pState := p.skills.gwProbeMap[srv.ID+":"+acc.ID]
									accBg := cp.surface
									accBdr := cp.border
									if isActive {
										accBg = cp.accentBg
										accBdr = cp.accent
									}
									ui.Column().
										Key(fmt.Sprintf("cap-gw-acc-%s-%s", srv.ID, acc.ID)).
										Style(style.Width(style.Fill), style.Grow(1), style.Padding(9, 11), style.Gap(6), style.Radius(9), style.Background(accBg), style.BorderWidth(1), style.BorderColor(accBdr)).
										Children(func() {
											ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Start)).Children(func() {
												ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
													ui.Row().Style(style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
														ui.Text(acc.Name).Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Ink))
														if isActive {
															braunPill(cp.orange, style.Hex("#FFFFFF"), cp.orange, nil, "当前生效")
														}
														if !acc.Enabled {
															braunPill(cp.elevated, pal.Muted, cp.border, nil, "停用")
														}
													})
													ui.Text(firstNonEmpty(acc.MaskedPreview, "未配置密钥")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
													if acc.Note != "" {
														ui.Text(acc.Note).Style(style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
													}
												})
												if !isActive && acc.Enabled {
													braunAccessButton(pal, "cap-gw-sw-acc-"+srv.ID+"-"+acc.ID, btnSoft, "refresh", "切换", "切换到账号 "+acc.Name, p.client == nil).OnClick(func() {
														p.switchGatewayAccountAsync(srv.ID, acc.ID, srv.DisplayName, acc.Name)
													})
												}
											})

											ui.Row().Style(style.Width(style.Fill), style.Padding(5, 0, 0, 0), style.Gap(6), style.Align(style.Center), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
												txt := "未调用"
												col := pal.Muted
												if pState.Loading {
													txt = "正在握手探测..."
												} else if pState.HasRes {
													if pState.Result.OK {
														txt = fmt.Sprintf("✓ %s (%dms)", pState.Result.Message, pState.Result.LatencyMS)
														col = cp.green
													} else {
														txt = fmt.Sprintf("✗ %s", pState.Result.Message)
														col = cp.red
													}
												} else if acc.CallCount > 0 {
													txt = fmt.Sprintf("%d 次调用", acc.CallCount)
													if acc.LastStatus > 0 {
														txt += fmt.Sprintf(" · HTTP %d", acc.LastStatus)
													}
												} else if acc.LastError != "" {
													txt = acc.LastError
													col = cp.red
												}
												ui.Text(txt).Style(style.FontSize(11), style.TextColor(col), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
												capMiniActionBtn(pal, st, "cap-gw-probe-acc-"+srv.ID+"-"+acc.ID, "", "测试", "测试账号 "+acc.Name, cp.green, pState.Loading || p.client == nil, func() {
													p.probeGatewayAsync(srv.ID, acc.ID)
												})
											})
										})
								})
							}
						})

						// Service Card Action Footer
						ui.Row().
							Style(style.Width(style.Fill), style.Padding(10, 0, 0, 0), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).
							Children(func() {
								footTxt := "就绪"
								footCol := pal.Muted
								if activeProbe.Loading {
									footTxt = "正在测试当前账号 MCP 握手与工具列表..."
								} else if activeProbe.HasRes {
									if activeProbe.Result.OK {
										footTxt = fmt.Sprintf("✓ %s · %d 工具 · %dms", activeProbe.Result.Message, activeProbe.Result.ToolsCount, activeProbe.Result.LatencyMS)
										footCol = cp.green
									} else {
										footTxt = "✗ " + activeProbe.Result.Message
										footCol = cp.red
									}
								} else if srv.LastCallAt != "" {
									footTxt = fmt.Sprintf("最近调用 %s · HTTP %d", formatGatewayShortTime(srv.LastCallAt), srv.LastStatus)
								}
								ui.Text(footTxt).Style(style.FontSize(11.5), style.TextColor(footCol), style.Grow(1), style.MinWidth(160), style.SingleLine(true), style.Ellipsis("…"))

								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
									braunAccessButton(pal, "cap-gw-probe-"+srv.ID, btnSoft, "refresh", "连通测试", "连通测试 "+srv.DisplayName, activeProbe.Loading || p.client == nil).OnClick(func() {
										p.probeGatewayAsync(srv.ID, "")
									})
									braunAccessButton(pal, "cap-gw-snip-"+srv.ID, btnSecondary, "code", "配置片段", "配置片段 "+srv.DisplayName, p.client == nil).OnClick(func() {
										p.openGatewaySnippetsModal(srv)
										p.bumpUI()
									})
									braunAccessButton(pal, "cap-gw-disp-"+srv.ID, btnAccent, "send", "一键下发到 Agent", "一键下发到 Agent "+srv.DisplayName, false).OnClick(func() {
										p.openGatewayDispatchModal(srv)
										p.bumpUI()
									})
								})
							})
					})
				}
			})
		})
}

// --- TAB 4: 复合插件包 (Agent Plugins) ---

func (p *Page) renderCapPluginsTab(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	plugins []api.CapabilityPlugin,
) {
	ui.ScrollView().Key("cap-plugins-scroll").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(18, 22, 28, 22), style.Gap(14)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(220), style.Gap(2)).Children(func() {
						ui.Text("复合插件包 (Plugins)").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
						ui.Text("管理 Antigravity、Codex、Hermes 与 Grok 的多组件插件包。").Style(style.FontSize(12), style.TextColor(pal.Muted))
					})
					braunButton(pal, "cap-plg-install-agy", btnSoft, "plus", "安装 / 导入 Antigravity 插件", false).OnClick(func() {
						p.skills.pluginInstallMode = "install"
						p.skills.pluginInstallSource = ""
						p.skills.pluginInstallOpen = true
						p.bumpUI()
					})
				})

				if len(plugins) == 0 {
					braunCard(pal, "cap-plg-empty", "当前节点下暂无匹配的插件包", "可通过上方按钮安装或导入 Antigravity 多组件插件包。", nil, nil)
					return
				}

				capCardGrid("cap-plg-grid", 2, len(plugins), 12, func(idx int) {
					plg := plugins[idx]
					agBg, agFg, agBdr := agentToneColors(pal, cp, plg.Agent)
					version := mapString(plg.Config, "version")
					desc := mapString(plg.Config, "description")
					bundledSkills := mapStringSlice(plg.Config, "skills")
					bundledMCP := mapStringSlice(plg.Config, "mcp_servers")
					hasHooks, _ := mapBool(plg.Config, "has_hooks")

					card := ui.Column().
						Key(fmt.Sprintf("cap-plg-card-%d-%s", idx, plg.ID)).
						Style(
							style.Width(style.Fill), style.Grow(1), style.Padding(14, 16), style.Gap(9),
							style.Radius(11), style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border),
							style.Shadow(
								style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
								style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow},
							),
						)
					card.Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
								ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
									if svg := theme.Icon("puzzle"); svg != nil {
										ui.Icon(svg).Style(style.FontSize(14), style.TextColor(cp.amber), style.NoShrink(true))
									}
									ui.Text(plg.Name).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink))
									braunPill(agBg, agFg, agBdr, nil, shortAgentLabel(plg.Agent, plg.Agent))
									if version != "" {
										braunPill(cp.elevated, pal.Muted, cp.border, nil, "v"+version)
									}
								})
								if plg.Marketplace != "" || hasHooks {
									ui.Row().Style(style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
										if plg.Marketplace != "" {
											braunPill(cp.orangeBg, cp.orange, cp.orangeBdr, nil, "来源: "+plg.Marketplace)
										}
										if hasHooks {
											braunPill(cp.greenBg, cp.cyan, cp.greenBdr, nil, "含 Hooks")
										}
									})
								}
							})
							braunSwitch(pal, "cap-plg-sw-"+plg.ID, "切换插件 "+plg.Name, plg.Enabled, p.client == nil, func() {
								p.toggleAgentPluginAsync(plg, !plg.Enabled)
							})
						})

						if desc != "" {
							ui.Text(desc).Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(pal.Muted), style.MaxLines(2), style.Ellipsis("…"))
						}
						ui.Text(firstNonEmpty(plg.FullName, plg.ID)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))

						if len(bundledSkills) > 0 || len(bundledMCP) > 0 {
							ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(4)).Children(func() {
								for _, sk := range bundledSkills {
									braunPill(cp.accentBg, cp.accent, style.Color{}, nil, "Skill: "+sk)
								}
								for _, mc := range bundledMCP {
									braunPill(cp.greenBg, cp.green, style.Color{}, nil, "MCP: "+mc)
								}
							})
						}

						ui.Box().Style(style.Grow(1))

						ui.Row().
							Style(style.Width(style.Fill), style.Padding(8, 0, 0, 0), style.Gap(6), style.Justify(style.End), style.Align(style.Center), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).
							Children(func() {
								capMiniActionBtn(pal, st, "cap-plg-disp-"+plg.ID, "send", "跨端分发", "跨端分发插件 "+plg.Name, cp.accent, false, func() {
									p.openSingleDispatchModal("plugin", firstNonEmpty(plg.FullName, plg.Name, plg.ID), plg.Agent, plg.Name, map[string]any{"agent": plg.Agent})
									p.bumpUI()
								})
								capMiniActionBtn(pal, st, "cap-plg-rm-"+plg.ID, "trash", "卸载", "卸载插件 "+plg.Name, cp.red, p.client == nil, func() {
									p.uninstallAgentPluginAsync(plg)
								})
							})
					})
				})
			})
		})
}

// --- TAB 5: 能力市场与订阅源 ---

func (p *Page) renderCapMarketplacesTab(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	markets []api.CapabilityMarketplace,
) {
	mktSig := p.syncSearchSignal(&p.skills.marketQuerySig, p.skills.marketQuery)

	ui.ScrollView().Key("cap-market-scroll").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(16, 22, 28, 22), style.Gap(14)).Children(func() {
				// 1. Collapsible Subscribed Marketplaces Card (.cap-market-sources)
				srcCard := ui.Column().
					Key("cap-market-sources").
					Style(
						style.Width(style.Fill), style.Radius(10), style.Background(cp.surface),
						style.BorderWidth(1), style.BorderColor(cp.border),
						style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow}),
					)
				srcCard.Children(func() {
					// Summary header
					hdrBtn := ui.ButtonBase().Key("cap-market-sources-toggle").
						Style(
							style.Width(style.Fill), style.Padding(10, 14), style.Gap(8),
							style.Align(style.Center), style.Cursor(style.CursorPointer),
							style.Hover(style.Background(cp.elevated)),
						).
						Label("展开或收起能力订阅源")
					hdrBtn.Children(func() {
						chName := "chevron-right"
						if p.skills.marketSourcesOpen {
							chName = "chevron-down"
						}
						if svg := theme.Icon(chName); svg != nil {
							ui.Icon(svg).Style(style.FontSize(14), style.TextColor(pal.Muted), style.NoShrink(true))
						}
						ui.Text("已接入的能力订阅源 (Marketplaces)").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.NoWrap(true))
						capCountBadge(cp.elevated, pal.Muted, cp.border, len(markets))
						if !p.skills.marketSourcesOpen && len(markets) > 0 {
							names := make([]string, 0, min(4, len(markets)))
							for i := 0; i < len(markets) && i < 4; i++ {
								names = append(names, markets[i].Name)
							}
							preview := strings.Join(names, " · ")
							if len(markets) > 4 {
								preview += fmt.Sprintf(" 等 %d 个", len(markets))
							}
							ui.Text(preview).Style(style.FontSize(12), style.TextColor(pal.Subtle), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						} else {
							ui.Box().Style(style.Grow(1))
						}
						hint := "展开管理"
						if p.skills.marketSourcesOpen {
							hint = "收起"
						}
						ui.Text(hint).Style(style.FontSize(12), style.TextColor(pal.Muted), style.NoWrap(true), style.NoShrink(true))
					})
					hdrBtn.OnClick(func() {
						p.skills.marketSourcesOpen = !p.skills.marketSourcesOpen
						p.bumpUI()
					})

					if p.skills.marketSourcesOpen {
						ui.Column().
							Style(style.Width(style.Fill), style.Padding(12, 14, 14, 14), style.Gap(10), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).
							Children(func() {
								ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Text("管理当前节点已订阅的本地目录、Git 仓库与全网技能源").Style(style.FontSize(12), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0))
									braunButton(pal, "cap-market-add-btn", btnSecondary, "plus", "添加订阅源", false).OnClick(func() {
										p.openAddMarketModal()
										p.bumpUI()
									})
								})

								if len(markets) == 0 {
									ui.Text("当前节点尚未接入能力订阅源").Style(style.FontSize(12), style.TextColor(pal.Subtle), style.Padding(10, 0))
								} else {
									capCardGrid("cap-market-src-grid", 2, len(markets), 10, func(idx int) {
										m := markets[idx]
										ui.Column().
											Key(fmt.Sprintf("cap-mkt-src-%d-%s", idx, m.ID)).
											Style(style.Width(style.Fill), style.Grow(1), style.Padding(10, 12), style.Gap(6), style.Radius(9), style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border)).
											Children(func() {
												ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
													ui.Text(m.Name).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
													if m.Agent != "" && m.Agent != "all" {
														braunPill(cp.elevated, pal.Muted, cp.border, nil, m.Agent)
													}
													braunPill(cp.orangeBg, cp.orange, cp.orangeBdr, nil, firstNonEmpty(m.SourceType, "git"))
												})
												ui.Text(m.Source).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true)).TruncateMiddle()
												if m.LastUpdated != "" {
													ui.Text("最近同步: "+m.LastUpdated).Style(style.FontSize(10.5), style.TextColor(pal.Subtle))
												}
												ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Justify(style.End), style.Align(style.Center)).Children(func() {
													capMiniActionBtn(pal, st, "cap-mkt-pull-"+m.ID, "refresh", "Pull 同步", "同步市场源 "+m.Name, cp.green, p.client == nil, func() {
														p.pullMarketplaceAsync(m)
													})
													if m.ID != "global::skills.sh" {
														capMiniActionBtn(pal, st, "cap-mkt-del-"+m.ID, "trash", "删除", "删除市场源 "+m.Name, cp.red, p.client == nil, func() {
															p.deleteMarketplaceAsync(m)
														})
													}
												})
											})
									})
								}
							})
					}
				})

				// 2. Global Market Search Bar + Hot Tags
				ui.Column().Key("cap-market-search-section").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						well := ui.Row().
							Style(
								style.Grow(1), style.MinWidth(0), style.Height(34), style.Padding(0, 10), style.Gap(6),
								style.Align(style.Center), style.Radius(8), style.Background(st.inputBg),
								style.BorderWidth(1), style.BorderColor(pal.BorderStrong),
								style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
							)
						well.Children(func() {
							if svg := theme.Icon("search"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(14), style.TextColor(pal.Muted), style.NoShrink(true))
							}
							in := ui.TextInputBase(mktSig).
								Placeholder("搜索全网 Agent 技能与能力扩展（如: react, github, video, docker）...").
								OnChange(func() {
									p.skills.marketQuery = mktSig.Peek()
								}).
								OnSubmit(func() {
									p.skills.marketQuery = mktSig.Peek()
									p.searchMarketAsync(p.skills.marketQuery)
									p.bumpUI()
								})
							in.Key("cap-market-search-in").
								Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
								Label("搜索全网市场")
							ui.Show(func() bool { return mktSig.Get() != "" }, func() {
								capMiniActionBtn(pal, st, "cap-mkt-clr", "x", "", "清空搜索关键词", pal.Muted, false, func() {
									p.skills.marketQuery = ""
									mktSig.Set("")
								})
							})
						})
						braunButton(pal, "cap-mkt-search-btn", btnAccent, "search", "搜索全网", p.skills.marketSearching || p.client == nil).OnClick(func() {
							p.skills.marketQuery = mktSig.Peek()
							p.searchMarketAsync(p.skills.marketQuery)
							p.bumpUI()
						})
					})

					ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text("热门推荐:").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
						for _, tag := range marketHotTags {
							tag := tag
							btn := ui.ButtonBase().Key("cap-mkt-tag-"+tag).
								Style(style.Height(22), style.Padding(0, 8), style.Radius(99), style.Align(style.Center), style.Background(cp.accentBg), style.Cursor(style.CursorPointer)).
								Label("搜索标签 " + tag)
							btn.Children(func() {
								ui.Text("#"+tag).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(cp.accent), style.NoWrap(true))
							})
							btn.OnClick(func() {
								p.skills.marketQuery = tag
								mktSig.Set(tag)
								p.searchMarketAsync(tag)
								p.bumpUI()
							})
						}
						if !p.skills.marketSearching && len(p.skills.marketResults) > 0 {
							ui.Box().Style(style.Grow(1))
							ui.Textf("共 %d 项技能", len(p.skills.marketResults)).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
						}
					})
				})

				// 3. Market Search Results Grid
				if p.skills.marketSearching {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(32, 0), style.Gap(8)).Children(func() {
						theme.LiveSpinner(pal, 16)
						ui.Text("正在检索全网能力市场...").Style(style.FontSize(13), style.TextColor(pal.Muted))
					})
				} else if len(p.skills.marketResults) == 0 {
					ui.Box().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(36, 0)).Children(func() {
						ui.Text("输入关键词搜索全球社区技能包").Style(style.FontSize(13), style.TextColor(pal.Subtle))
					})
				} else {
					capCardGrid("cap-mkt-results-grid", 2, len(p.skills.marketResults), 10, func(idx int) {
						item := p.skills.marketResults[idx]
						card := ui.Column().
							Key(fmt.Sprintf("cap-mkt-res-%d-%s", idx, item.Pkg)).
							Style(
								style.Width(style.Fill), style.Grow(1), style.Padding(12, 14), style.Gap(10),
								style.Radius(10), style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border),
								style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow}),
							)
						card.Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
									ui.Text(firstNonEmpty(item.Name, item.Pkg)).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
									ui.Text(item.Repo).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
								})
								if item.Installs != "" {
									braunPill(cp.elevated, pal.Muted, cp.border, nil, item.Installs)
								}
							})
							ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
								if item.URL != "" {
									capMiniActionBtn(pal, st, fmt.Sprintf("cap-mkt-open-%d", idx), "external-link", "查看主页 ↗", "查看主页 "+item.Name, cp.cyan, false, func() {
										openExternalURL(item.URL)
									})
								}
								ui.Box().Style(style.Grow(1))
								braunAccessButton(pal, fmt.Sprintf("cap-mkt-inst-%d", idx), btnSoft, "download", "跨端分发安装", "跨端分发安装 "+item.Name, false).OnClick(func() {
									p.skills.customPackage = item.Pkg
									p.skills.installTargets = map[string]bool{firstNonEmpty(p.skills.selectedTarget, "local"): true}
									p.skills.installModalOpen = true
									p.bumpUI()
								})
							})
						})
					})
				}
			})
		})
}

// --- Live Background Job Strip & Footer Status Bar ---

func (p *Page) renderCapLiveJobBar(pal theme.Palette, st settingsTokens, cp capColors, job api.CapabilityDispatchJob) {
	pct := 0.0
	if job.TotalSteps > 0 {
		pct = float64(job.CompletedSteps) / float64(job.TotalSteps)
	}
	ui.Row().
		Key("cap-live-job-bar").
		Style(style.Width(style.Fill), style.Padding(8, 18), style.Gap(12), style.Align(style.Center), style.Background(cp.orangeBg), style.BorderColor(cp.orangeBdr), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			theme.StatusDot(cp.orange, 7)
			meta := fmt.Sprintf("正在后台分发 %d 项能力", len(job.Items))
			if job.CurrentLabel != "" {
				meta += " · 当前：" + job.CurrentLabel
			}
			ui.Text(meta).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			ui.Textf("%d / %d", job.CompletedSteps, job.TotalSteps).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.NoWrap(true))
			ui.ProgressBar(pct).Style(style.Width(130), style.Height(6), style.Radius(99), style.TextColor(cp.orange), style.Background(cp.trough)).Label("后台分发进度")
			braunButton(pal, "cap-live-job-view", btnSoft, "", "查看进度", false).OnClick(func() {
				p.skills.jobsDrawerOpen = true
				p.bumpUI()
			})
		})
}

func (p *Page) renderCapFooterBar(pal theme.Palette, st settingsTokens, cp capColors, agents []api.CapabilitySkillAgent) {
	agentNames := make([]string, 0, len(agents))
	for _, ag := range agents {
		agentNames = append(agentNames, shortAgentLabel(ag.ID, ag.Label))
	}
	ui.Row().
		Key("capabilities-footer-bar").
		Style(style.Width(style.Fill), style.Padding(6, 18), style.Gap(12), style.Align(style.Center), style.Background(cp.rail), style.BorderColor(cp.rim), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			ui.Text(p.activeTargetName()+" · 分发以目标文件回读核验为准").
				Style(style.FontSize(11), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(strings.Join(agentNames, " · ")).
				Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.NoWrap(true), style.NoShrink(true))
		})
}

// --- Modals & Drawers Helpers ---

func (p *Page) openSkillDispatchModal(skills []api.CapabilitySkill, preselectMissing bool, agents []api.CapabilitySkillAgent) {
	drafts := make([]dispatchDraftItem, 0, len(skills))
	for _, sk := range skills {
		srcAg := firstNonEmpty(sk.Agent, "all")
		if isOfficialSkill(sk) {
			srcAg = "astrorder"
		} else if sk.Source == "plugin" {
			srcAg = "plugin"
		}
		drafts = append(drafts, dispatchDraftItem{
			ItemID:          sk.Name,
			SourceAgent:     srcAg,
			Label:           getSkillDisplayTitle(sk),
			InstalledAgents: getSkillInstalledAgents(sk),
		})
	}
	p.skills.dispatchType = "skill"
	p.skills.dispatchItems = drafts
	p.skills.dispatchMatrix = make(map[string]bool)
	if preselectMissing && len(drafts) == 1 {
		instSet := make(map[string]bool, len(drafts[0].InstalledAgents))
		for _, a := range drafts[0].InstalledAgents {
			instSet[strings.ToLower(a)] = true
		}
		for _, ag := range agents {
			if !instSet[strings.ToLower(ag.ID)] {
				p.skills.dispatchMatrix[dispatchCellKey(p.skills.selectedTarget, ag.ID)] = true
			}
		}
	} else if len(drafts) > 1 && p.skills.selectedAgent != "all" {
		p.skills.dispatchMatrix[dispatchCellKey(p.skills.selectedTarget, p.skills.selectedAgent)] = true
	}
	p.skills.dispatchModalOpen = true
	p.notifyAsync()
}

func (p *Page) openSingleDispatchModal(kind, itemID, sourceAgent, label string, raw map[string]any) {
	p.skills.dispatchType = kind
	p.skills.dispatchItems = []dispatchDraftItem{{
		ItemID:      itemID,
		SourceAgent: firstNonEmpty(sourceAgent, "all"),
		Label:       firstNonEmpty(label, itemID),
		Raw:         raw,
	}}
	p.skills.dispatchMatrix = make(map[string]bool)
	p.skills.dispatchModalOpen = true
	p.notifyAsync()
}

func (p *Page) openAddMCPModal() {
	p.skills.mcpEditing = false
	p.skills.mcpTarget = firstNonEmpty(p.skills.selectedTarget, "local")
	if p.skills.selectedAgent != "all" {
		p.skills.mcpAgent = p.skills.selectedAgent
	} else {
		p.skills.mcpAgent = "codex"
	}
	p.skills.mcpName = ""
	p.skills.mcpTransport = "sse/http"
	p.skills.mcpURL = ""
	p.skills.mcpCommand = ""
	p.skills.mcpArgs = ""
	p.skills.mcpHeaders = "{}"
	p.skills.mcpEnv = "{}"
	p.skills.mcpEnabled = true
	p.skills.mcpModalOpen = true
	p.notifyAsync()
}

func (p *Page) openEditMCPModal(srv api.CapabilityMCPServer) {
	p.skills.mcpEditing = true
	p.skills.mcpTarget = firstNonEmpty(p.skills.selectedTarget, "local")
	p.skills.mcpAgent = firstNonEmpty(srv.Agent, "codex")
	p.skills.mcpName = srv.Name
	if strings.EqualFold(srv.Transport, "stdio") {
		p.skills.mcpTransport = "stdio"
	} else {
		p.skills.mcpTransport = "sse/http"
	}
	p.skills.mcpURL = srv.URL
	p.skills.mcpCommand = srv.Command
	p.skills.mcpArgs = strings.Join(srv.Args, " ")
	hdrJSON, _ := json.MarshalIndent(srv.Headers, "", "  ")
	if len(srv.Headers) == 0 {
		hdrJSON = []byte("{}")
	}
	envJSON, _ := json.MarshalIndent(srv.Env, "", "  ")
	if len(srv.Env) == 0 {
		envJSON = []byte("{}")
	}
	p.skills.mcpHeaders = string(hdrJSON)
	p.skills.mcpEnv = string(envJSON)
	p.skills.mcpEnabled = srv.Enabled
	p.skills.mcpModalOpen = true
	p.notifyAsync()
}

func (p *Page) openAddMarketModal() {
	if p.skills.selectedAgent == "grok" {
		p.skills.marketFormAgent = "grok"
	} else {
		p.skills.marketFormAgent = "codex"
	}
	p.skills.marketFormName = ""
	p.skills.marketFormType = "git"
	p.skills.marketFormSource = ""
	p.skills.marketModalOpen = true
	p.notifyAsync()
}

func (p *Page) openGatewayCreateModal() {
	p.skills.gwEditingServiceID = ""
	p.skills.gwFormSlug = ""
	p.skills.gwFormDisplayName = ""
	p.skills.gwFormDescription = ""
	p.skills.gwFormUpstreamURL = ""
	p.skills.gwFormRequireAuth = true
	p.skills.gwFormAutoFailover = true
	p.skills.gwFormAccounts = []gwAccountDraft{makeEmptyGatewayAccount(0)}
	p.skills.gwEditorOpen = true
	p.notifyAsync()
}

func (p *Page) openGatewayEditModal(srv api.MCPGatewayService, appendAccount bool) {
	p.skills.gwEditingServiceID = srv.ID
	p.skills.gwFormSlug = srv.Slug
	p.skills.gwFormDisplayName = srv.DisplayName
	p.skills.gwFormDescription = srv.Description
	p.skills.gwFormUpstreamURL = srv.UpstreamURL
	p.skills.gwFormRequireAuth = srv.RequireAuth
	p.skills.gwFormAutoFailover = srv.AutoFailover
	drafts := make([]gwAccountDraft, 0, len(srv.Accounts)+1)
	for _, acc := range srv.Accounts {
		drafts = append(drafts, gatewayAccountToDraft(acc))
	}
	if len(drafts) == 0 {
		drafts = append(drafts, makeEmptyGatewayAccount(0))
	}
	if appendAccount {
		drafts = append(drafts, makeEmptyGatewayAccount(len(drafts)))
	}
	p.skills.gwFormAccounts = drafts
	p.skills.gwEditorOpen = true
	p.notifyAsync()
}

func (p *Page) gatewayImportCandidates() []api.CapabilityMCPServer {
	out := make([]api.CapabilityMCPServer, 0)
	for _, srv := range p.skills.summary.MCPServers {
		if srv.URL != "" && !strings.Contains(srv.URL, "/mcp/") {
			out = append(out, srv)
		}
	}
	return out
}

func (p *Page) openGatewayImportModal(preselect *api.CapabilityMCPServer) {
	cands := p.gatewayImportCandidates()
	var chosen *api.CapabilityMCPServer
	if preselect != nil {
		chosen = preselect
	} else if len(cands) > 0 {
		chosen = &cands[0]
	}
	if chosen != nil {
		p.skills.gwImportCandidateKey = mcpServerKey(chosen.Agent, chosen.Name)
		slug := sanitizeGatewaySlug(chosen.Name)
		p.skills.gwImportSlug = slug
		p.skills.gwImportDisplayName = chosen.Name
		p.skills.gwImportAccountName = fmt.Sprintf("来自 %s (%s)", p.activeTargetName(), chosen.Agent)
		p.skills.gwImportMode = "new"
		p.skills.gwImportAppendID = ""
		for _, s := range p.skills.gateway.Services {
			if s.Slug == slug {
				p.skills.gwImportMode = "append"
				p.skills.gwImportAppendID = s.ID
				break
			}
		}
		if p.skills.gwImportAppendID == "" && len(p.skills.gateway.Services) > 0 {
			p.skills.gwImportAppendID = p.skills.gateway.Services[0].ID
		}
	} else {
		p.skills.gwImportCandidateKey = ""
		p.skills.gwImportSlug = ""
		p.skills.gwImportDisplayName = ""
		p.skills.gwImportAccountName = ""
		p.skills.gwImportMode = "new"
		p.skills.gwImportAppendID = ""
	}
	p.skills.gwImportReplaceSource = true
	p.skills.gwImportOpen = true
	p.notifyAsync()
}

func (p *Page) openGatewayDispatchModal(srv api.MCPGatewayService) {
	p.skills.gwDispatchSvcID = srv.ID
	p.skills.gwDispatchName = srv.Slug
	p.skills.gwDispatchResult = nil
	p.skills.gwDispatchMatrix = make(map[string]bool)
	for _, t := range p.skills.targets {
		if t.ID == p.skills.selectedTarget {
			p.skills.gwDispatchMatrix[dispatchCellKey(t.ID, "antigravity")] = true
		}
	}
	p.notifyAsync()
}

func (p *Page) openGatewaySnippetsModal(srv api.MCPGatewayService) {
	p.skills.gwSnippetSvcID = srv.ID
	p.skills.gwSnippetInfo = nil
	p.skills.gwSnippetURLMode = "lan"
	p.skills.gwSnippetTab = "antigravity"
	p.notifyAsync()
	if p.client == nil {
		return
	}
	id := srv.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tok, err := p.client.GetMCPGatewayToken(ctx, id)
		p.mu.Lock()
		if err != nil {
			p.inbox.tabErr[state.SettingsTabSkills] = "读取网关 Token 失败：" + err.Error()
		} else {
			p.inbox.gatewayTokenInfo = tok
			p.inbox.hasGatewayToken = true
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

// --- Async Mutations ---

func (p *Page) startBackgroundDispatchAsync() {
	if p.client == nil {
		return
	}
	items := make([]api.CapabilityDispatchJobItem, 0, len(p.skills.dispatchItems))
	for _, it := range p.skills.dispatchItems {
		items = append(items, api.CapabilityDispatchJobItem{
			ItemID:      it.ItemID,
			SourceAgent: it.SourceAgent,
			Label:       it.Label,
		})
	}
	matrix := make([]api.CapabilityDispatchTarget, 0, len(p.skills.dispatchMatrix))
	for k, checked := range p.skills.dispatchMatrix {
		if !checked {
			continue
		}
		idx := strings.LastIndex(k, "|")
		if idx <= 0 || idx >= len(k)-1 {
			continue
		}
		matrix = append(matrix, api.CapabilityDispatchTarget{
			TargetID: k[:idx],
			Agent:    k[idx+1:],
		})
	}
	if len(items) == 0 || len(matrix) == 0 {
		p.setTabStatus(state.SettingsTabSkills, "请至少保留一个待分发项并勾选一个目标节点与 Agent", "")
		return
	}
	sort.Slice(matrix, func(i, j int) bool {
		if matrix[i].TargetID != matrix[j].TargetID {
			return matrix[i].TargetID < matrix[j].TargetID
		}
		return matrix[i].Agent < matrix[j].Agent
	})

	kind := firstNonEmpty(p.skills.dispatchType, "skill")
	sourceTarget := firstNonEmpty(p.skills.selectedTarget, "local")
	p.skills.dispatchModalOpen = false
	p.skills.checkedSkillKeys = make(map[string]bool)
	p.bumpUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		job, err := p.client.StartCapabilityDispatchJob(ctx, api.CapabilityDispatchJobRequest{
			CapabilityType: kind,
			SourceTargetID: sourceTarget,
			Items:          items,
			TargetMatrix:   matrix,
		})
		if err != nil {
			// Fallback to synchronous /api/v1/capabilities/dispatch if jobs endpoint unavailable.
			okCount := 0
			totalSteps := 0
			var lastErr error
			for _, it := range items {
				res, dErr := p.client.DispatchCapabilities(ctx, api.CapabilityDispatchRequest{
					CapabilityType: kind,
					SourceTargetID: sourceTarget,
					SourceAgent:    it.SourceAgent,
					ItemID:         it.ItemID,
					TargetMatrix:   matrix,
				})
				if dErr != nil {
					lastErr = dErr
					continue
				}
				okCount += res.SuccessCount
				totalSteps += res.TotalTargets
			}
			if totalSteps == 0 && lastErr != nil {
				p.setTabStatus(state.SettingsTabSkills, "提交分发失败："+lastErr.Error(), "")
			} else {
				p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("分发完成：成功 %d/%d", okCount, totalSteps))
				p.loadCapabilitySummaryAsync(sourceTarget)
			}
			p.notifyAsync()
			return
		}
		jobs, listErr := p.client.ListCapabilityDispatchJobs(ctx)
		p.mu.Lock()
		if listErr == nil && len(jobs) > 0 {
			p.inbox.dispatchJobs = jobs
		} else {
			p.inbox.dispatchJobs = append([]api.CapabilityDispatchJob{job}, p.inbox.dispatchJobs...)
		}
		p.inbox.hasDispatchJobs = true
		p.inbox.tabNotice[state.SettingsTabSkills] = fmt.Sprintf(
			"已提交后台分发任务：%d 项能力 → %d 个目标（共 %d 步）",
			len(items), len(matrix), job.TotalSteps,
		)
		delete(p.inbox.tabErr, state.SettingsTabSkills)
		p.mu.Unlock()
		if job.Status != "running" {
			p.loadCapabilitySummaryAsync(sourceTarget)
		}
		p.notifyAsync()
	}()
}

func (p *Page) startSingleSkillDirectDispatch(sk api.CapabilitySkill, targetID, agentID string) {
	if p.client == nil {
		return
	}
	srcAg := firstNonEmpty(sk.Agent, "all")
	if isOfficialSkill(sk) {
		srcAg = "astrorder"
	} else if sk.Source == "plugin" {
		srcAg = "plugin"
	}
	sourceTarget := firstNonEmpty(p.skills.selectedTarget, "local")
	item := api.CapabilityDispatchJobItem{ItemID: sk.Name, SourceAgent: srcAg, Label: getSkillDisplayTitle(sk)}
	matrix := []api.CapabilityDispatchTarget{{TargetID: firstNonEmpty(targetID, "local"), Agent: agentID}}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		job, err := p.client.StartCapabilityDispatchJob(ctx, api.CapabilityDispatchJobRequest{
			CapabilityType: "skill",
			SourceTargetID: sourceTarget,
			Items:          []api.CapabilityDispatchJobItem{item},
			TargetMatrix:   matrix,
		})
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "分发安装失败："+err.Error(), "")
		} else {
			p.mu.Lock()
			p.inbox.dispatchJobs = append([]api.CapabilityDispatchJob{job}, p.inbox.dispatchJobs...)
			p.inbox.hasDispatchJobs = true
			p.inbox.tabNotice[state.SettingsTabSkills] = fmt.Sprintf("已提交 %s 分发到 %s", item.Label, shortAgentLabel(agentID, agentID))
			delete(p.inbox.tabErr, state.SettingsTabSkills)
			p.mu.Unlock()
			if job.Status != "running" {
				p.loadCapabilitySummaryAsync(sourceTarget)
			}
		}
		p.notifyAsync()
	}()
}

func (p *Page) retryFailedDispatchJobAsync(job api.CapabilityDispatchJob) {
	if p.client == nil {
		return
	}
	itemByID := make(map[string]api.CapabilityDispatchJobItem, len(job.Items))
	for _, it := range job.Items {
		itemByID[it.ItemID] = it
	}
	retryItems := make([]api.CapabilityDispatchJobItem, 0)
	seenItems := make(map[string]bool)
	retryTargets := make([]api.CapabilityDispatchTarget, 0)
	seenTargets := make(map[string]bool)
	for _, rep := range job.Reports {
		if rep.OK {
			continue
		}
		if !seenItems[rep.ItemID] {
			seenItems[rep.ItemID] = true
			orig := itemByID[rep.ItemID]
			retryItems = append(retryItems, api.CapabilityDispatchJobItem{
				ItemID:      rep.ItemID,
				SourceAgent: firstNonEmpty(orig.SourceAgent, "all"),
				Label:       firstNonEmpty(orig.Label, rep.ItemLabel, rep.ItemID),
			})
		}
		tk := dispatchCellKey(rep.TargetID, rep.Agent)
		if !seenTargets[tk] {
			seenTargets[tk] = true
			retryTargets = append(retryTargets, api.CapabilityDispatchTarget{TargetID: rep.TargetID, Agent: rep.Agent})
		}
	}
	if len(retryItems) == 0 || len(retryTargets) == 0 {
		return
	}
	kind := firstNonEmpty(job.CapabilityType, "skill")
	srcTarget := firstNonEmpty(job.SourceTargetID, p.skills.selectedTarget, "local")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		newJob, err := p.client.StartCapabilityDispatchJob(ctx, api.CapabilityDispatchJobRequest{
			CapabilityType: kind,
			SourceTargetID: srcTarget,
			Items:          retryItems,
			TargetMatrix:   retryTargets,
		})
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "重试提交失败："+err.Error(), "")
		} else {
			jobs, _ := p.client.ListCapabilityDispatchJobs(ctx)
			p.mu.Lock()
			if len(jobs) > 0 {
				p.inbox.dispatchJobs = jobs
			} else {
				p.inbox.dispatchJobs = append([]api.CapabilityDispatchJob{newJob}, p.inbox.dispatchJobs...)
			}
			p.inbox.hasDispatchJobs = true
			p.inbox.tabNotice[state.SettingsTabSkills] = fmt.Sprintf("已重新提交 %d 项失败能力到后台重试", len(retryItems))
			p.mu.Unlock()
		}
		p.notifyAsync()
	}()
}

func (p *Page) clearFinishedJobsAsync() {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		jobs, err := p.client.ClearCapabilityDispatchJobs(ctx)
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "清理任务失败："+err.Error(), "")
		} else {
			p.mu.Lock()
			p.inbox.dispatchJobs = jobs
			p.inbox.hasDispatchJobs = true
			p.mu.Unlock()
		}
		p.notifyAsync()
	}()
}

func (p *Page) installSkillPkgAsync(pkg string, targetIDs []string) {
	pkg = strings.TrimSpace(pkg)
	if pkg == "" {
		p.setTabStatus(state.SettingsTabSkills, "安装源不能为空", "")
		return
	}
	if p.client == nil {
		return
	}
	if len(targetIDs) == 0 {
		targetIDs = []string{firstNonEmpty(p.skills.selectedTarget, "local")}
	}
	curTarget := firstNonEmpty(p.skills.selectedTarget, "local")
	p.skills.installModalOpen = false
	p.skills.customPackage = ""
	p.bumpUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := p.client.InstallCapabilitySkill(ctx, api.SkillInstallRequest{
			TargetIDs:     targetIDs,
			PackageSource: pkg,
		})
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "安装技能失败："+err.Error(), "")
			p.notifyAsync()
			return
		}
		okN := 0
		var errs []string
		for _, r := range res.Results {
			if r.Success {
				okN++
			} else {
				errs = append(errs, fmt.Sprintf("%s: %s", r.TargetID, firstNonEmpty(r.Error, r.Output, "安装失败")))
			}
		}
		if okN > 0 {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("已成功安装 %s 到 %d 个目标环境", pkg, okN))
			p.loadCapabilitySummaryAsync(curTarget)
		} else {
			p.setTabStatus(state.SettingsTabSkills, "安装未成功："+strings.Join(errs, "; "), "")
		}
		p.notifyAsync()
	}()
}

func (p *Page) uninstallSkillAsync(targetID, skillName string) {
	if p.client == nil {
		return
	}
	tid := firstNonEmpty(targetID, "local")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := p.client.UninstallCapabilitySkill(ctx, tid, skillName); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "卸载技能失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", "已卸载技能："+skillName)
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveMCPAsync() {
	if p.client == nil {
		return
	}
	name := strings.TrimSpace(p.skills.mcpName)
	if name == "" {
		p.setTabStatus(state.SettingsTabSkills, "MCP 服务名称不能为空", "")
		return
	}
	headers := map[string]string{}
	env := map[string]string{}
	if raw := strings.TrimSpace(p.skills.mcpHeaders); raw != "" {
		if err := json.Unmarshal([]byte(raw), &headers); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "HTTP Headers 必须为有效的 JSON 对象", "")
			return
		}
	}
	if raw := strings.TrimSpace(p.skills.mcpEnv); raw != "" {
		if err := json.Unmarshal([]byte(raw), &env); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "环境变量 Env 必须为有效的 JSON 对象", "")
			return
		}
	}
	server := map[string]any{
		"name":      name,
		"transport": p.skills.mcpTransport,
		"enabled":   p.skills.mcpEnabled,
		"env":       env,
	}
	if p.skills.mcpTransport == "sse/http" {
		server["url"] = strings.TrimSpace(p.skills.mcpURL)
		server["headers"] = headers
	} else {
		server["command"] = strings.TrimSpace(p.skills.mcpCommand)
		if args := strings.Fields(p.skills.mcpArgs); len(args) > 0 {
			server["args"] = args
		}
	}
	targetID := firstNonEmpty(p.skills.mcpTarget, p.skills.selectedTarget, "local")
	agent := firstNonEmpty(p.skills.mcpAgent, "codex")
	curTarget := firstNonEmpty(p.skills.selectedTarget, "local")
	p.skills.mcpModalOpen = false
	p.bumpUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := p.client.UpsertCapabilityMCP(ctx, targetID, agent, server); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "保存 MCP 失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("MCP 服务 [%s] 已写入 %s 配置", name, agent))
			p.loadCapabilitySummaryAsync(curTarget)
		}
		p.notifyAsync()
	}()
}

func (p *Page) toggleMCPAsync(srv api.CapabilityMCPServer, enabled bool) {
	if p.client == nil {
		return
	}
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	ag := firstNonEmpty(srv.Agent, "codex")
	name := srv.Name
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := p.client.ToggleCapabilityMCP(ctx, tid, ag, name, enabled); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "切换 MCP 状态失败："+err.Error(), "")
		} else {
			verb := "已停用"
			if enabled {
				verb = "已启用"
			}
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("MCP [%s] %s", name, verb))
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

func (p *Page) deleteMCPAsync(srv api.CapabilityMCPServer) {
	if p.client == nil {
		return
	}
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	ag := firstNonEmpty(srv.Agent, "codex")
	name := srv.Name
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := p.client.DeleteCapabilityMCP(ctx, tid, ag, name); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "删除 MCP 失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("MCP 服务 [%s] 已移除", name))
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

func (p *Page) pingMCPAsync(srv api.CapabilityMCPServer) {
	if p.client == nil {
		return
	}
	key := mcpServerKey(srv.Agent, srv.Name)
	p.skills.mcpPingMap[key] = mcpPingState{Loading: true}
	p.bumpUI()
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	payload := map[string]any{
		"name":      srv.Name,
		"agent":     srv.Agent,
		"transport": srv.Transport,
		"url":       srv.URL,
		"command":   srv.Command,
		"headers":   srv.Headers,
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := p.client.PingCapabilityMCP(ctx, tid, payload)
		p.mu.Lock()
		if err != nil {
			p.inbox.mcpPingResults[key] = mcpPingState{Loading: false, HasRes: true, OK: false, Text: "连接失败：" + err.Error()}
		} else {
			txt := firstNonEmpty(res.Message, fmt.Sprintf("%dms", res.LatencyMS))
			p.inbox.mcpPingResults[key] = mcpPingState{Loading: false, HasRes: true, OK: res.OK, Text: txt}
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) toggleAgentPluginAsync(plg api.CapabilityPlugin, enabled bool) {
	if p.client == nil {
		return
	}
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	ag := firstNonEmpty(plg.Agent, "codex")
	name := firstNonEmpty(plg.FullName, plg.Name)
	en := enabled
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := p.client.UpdateCapabilityPlugin(ctx, api.CapabilityPluginUpdateRequest{
			TargetID:   tid,
			Agent:      ag,
			Action:     "toggle",
			PluginName: name,
			Enabled:    &en,
		}); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "更新插件状态失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("插件 [%s] 状态已写回 %s 配置", plg.Name, ag))
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

func (p *Page) uninstallAgentPluginAsync(plg api.CapabilityPlugin) {
	if p.client == nil {
		return
	}
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	ag := firstNonEmpty(plg.Agent, "codex")
	name := firstNonEmpty(plg.FullName, plg.Name)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := p.client.UpdateCapabilityPlugin(ctx, api.CapabilityPluginUpdateRequest{
			TargetID:   tid,
			Agent:      ag,
			Action:     "uninstall",
			PluginName: name,
		}); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "卸载插件失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("插件 [%s] 已卸载", plg.Name))
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

func (p *Page) installOrImportAgyPluginAsync() {
	if p.client == nil {
		return
	}
	mode := p.skills.pluginInstallMode
	source := strings.TrimSpace(p.skills.pluginInstallSource)
	if mode == "import" {
		if p.skills.pluginImportSource == "auto" {
			source = ""
		} else {
			source = p.skills.pluginImportSource
		}
	} else if source == "" {
		p.setTabStatus(state.SettingsTabSkills, "请输入插件目录、.zip、URL 或 plugin@marketplace", "")
		return
	}
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	p.skills.pluginInstallOpen = false
	p.skills.pluginInstallSource = ""
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := p.client.UpdateCapabilityPlugin(ctx, api.CapabilityPluginUpdateRequest{
			TargetID: tid,
			Agent:    "antigravity",
			Action:   mode,
			Source:   source,
		})
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "插件操作失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", firstNonEmpty(res.Output, "已完成 Antigravity 插件操作"))
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveMarketplaceAsync() {
	if p.client == nil {
		return
	}
	name := strings.TrimSpace(p.skills.marketFormName)
	source := strings.TrimSpace(p.skills.marketFormSource)
	if name == "" || source == "" {
		p.setTabStatus(state.SettingsTabSkills, "市场名称与 Git/URL 不能为空", "")
		return
	}
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	ag := firstNonEmpty(p.skills.marketFormAgent, "codex")
	srcType := firstNonEmpty(p.skills.marketFormType, "git")
	p.skills.marketModalOpen = false
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := p.client.UpdateCapabilityMarketplace(ctx, api.CapabilityMarketplaceUpdateRequest{
			TargetID: tid,
			Agent:    ag,
			Action:   "add",
			Market:   map[string]any{"name": name, "source_type": srcType, "source": source},
		}); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "订阅市场源失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("市场源 [%s] 已订阅并写入 %s", name, ag))
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

func (p *Page) pullMarketplaceAsync(m api.CapabilityMarketplace) {
	if p.client == nil {
		return
	}
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	ag := firstNonEmpty(m.Agent, "codex")
	name := m.Name
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := p.client.UpdateCapabilityMarketplace(ctx, api.CapabilityMarketplaceUpdateRequest{
			TargetID: tid,
			Agent:    ag,
			Action:   "pull",
			Market:   map[string]any{"name": name},
		}); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "同步市场源失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("市场源 [%s] 索引已刷新", name))
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

func (p *Page) deleteMarketplaceAsync(m api.CapabilityMarketplace) {
	if p.client == nil {
		return
	}
	tid := firstNonEmpty(p.skills.selectedTarget, "local")
	ag := firstNonEmpty(m.Agent, "codex")
	name := m.Name
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := p.client.UpdateCapabilityMarketplace(ctx, api.CapabilityMarketplaceUpdateRequest{
			TargetID: tid,
			Agent:    ag,
			Action:   "delete",
			Market:   map[string]any{"name": name},
		}); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "删除市场源失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("市场源 [%s] 已移除", name))
			p.loadCapabilitySummaryAsync(tid)
		}
		p.notifyAsync()
	}()
}

// --- MCP Gateway Async Operations ---

func (p *Page) saveGatewayBaseAsync(baseURL string) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, _, err := p.client.UpdateMCPGatewaySettings(ctx, baseURL); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "保存跨机基地址失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", "已保存 MCP 网关跨机访问基地址")
			p.loadGatewayStateAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveGatewayServiceAsync() {
	if p.client == nil {
		return
	}
	slug := strings.ToLower(strings.TrimSpace(p.skills.gwFormSlug))
	upstream := strings.TrimSpace(p.skills.gwFormUpstreamURL)
	if slug == "" || upstream == "" {
		p.setTabStatus(state.SettingsTabSkills, "请填写服务标识（slug）和上游 MCP 地址", "")
		return
	}
	displayName := firstNonEmpty(p.skills.gwFormDisplayName, slug)
	desc := strings.TrimSpace(p.skills.gwFormDescription)
	reqAuth := p.skills.gwFormRequireAuth
	autoFO := p.skills.gwFormAutoFailover
	accounts := buildGatewayAccountInputs(p.skills.gwFormAccounts)
	editID := p.skills.gwEditingServiceID
	p.skills.gwEditorOpen = false
	p.bumpUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var err error
		if editID != "" {
			_, err = p.client.UpdateMCPGatewayService(ctx, editID, api.MCPGatewayUpdateRequest{
				Slug:         &slug,
				DisplayName:  &displayName,
				Description:  &desc,
				UpstreamURL:  &upstream,
				RequireAuth:  &reqAuth,
				AutoFailover: &autoFO,
				Accounts:     accounts,
			})
		} else {
			_, err = p.client.CreateMCPGatewayService(ctx, api.MCPGatewayCreateRequest{
				Slug:         slug,
				DisplayName:  displayName,
				Description:  desc,
				UpstreamURL:  upstream,
				RequireAuth:  &reqAuth,
				AutoFailover: &autoFO,
				Accounts:     accounts,
			})
		}
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "保存 MCP 网关服务失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", "已保存 MCP 网关服务 /mcp/"+slug)
			p.loadGatewayStateAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) patchGatewayServiceAsync(id string, patch api.MCPGatewayUpdateRequest) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := p.client.UpdateMCPGatewayService(ctx, id, patch); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "更新网关服务失败："+err.Error(), "")
		} else {
			p.loadGatewayStateAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) deleteGatewayServiceAsync(id, displayName string) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := p.client.DeleteMCPGatewayService(ctx, id); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "删除网关服务失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", "已删除 MCP 网关服务 "+displayName)
			p.loadGatewayStateAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) switchGatewayAccountAsync(serviceID, accountID, serviceName, accountName string) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := p.client.SwitchMCPGatewayAccount(ctx, serviceID, accountID); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "热切账号失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("%s 已热切至「%s」", serviceName, accountName))
			p.loadGatewayStateAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) probeGatewayAsync(serviceID, accountID string) {
	if p.client == nil {
		return
	}
	key := serviceID + ":" + firstNonEmpty(accountID, "active")
	p.skills.gwProbeMap[key] = gatewayProbeState{Loading: true}
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := p.client.ProbeMCPGatewayService(ctx, serviceID, accountID)
		p.mu.Lock()
		if err != nil {
			p.inbox.gatewayProbes[key] = gatewayProbeState{
				Loading: false,
				HasRes:  true,
				Result:  api.MCPGatewayProbeResult{OK: false, Message: err.Error()},
			}
		} else {
			p.inbox.gatewayProbes[key] = gatewayProbeState{Loading: false, HasRes: true, Result: res}
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) rotateGatewayTokenAsync(serviceID string) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := p.client.RotateMCPGatewayToken(ctx, serviceID)
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "轮换网关 Token 失败："+err.Error(), "")
		} else {
			tok, tErr := p.client.GetMCPGatewayToken(ctx, serviceID)
			p.mu.Lock()
			if tErr == nil {
				p.inbox.gatewayTokenInfo = tok
				p.inbox.hasGatewayToken = true
			} else if res.GatewayToken != "" {
				p.inbox.gatewayTokenInfo.GatewayToken = res.GatewayToken
				p.inbox.hasGatewayToken = true
			}
			p.inbox.tabNotice[state.SettingsTabSkills] = "网关 Token 已轮换，请重新下发到 Agent"
			p.mu.Unlock()
			p.loadGatewayStateAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) dispatchGatewayServiceAsync() {
	if p.client == nil || p.skills.gwDispatchSvcID == "" {
		return
	}
	targets := make([]api.CapabilityDispatchTarget, 0)
	for k, checked := range p.skills.gwDispatchMatrix {
		if !checked {
			continue
		}
		idx := strings.LastIndex(k, "|")
		if idx <= 0 || idx >= len(k)-1 {
			continue
		}
		targets = append(targets, api.CapabilityDispatchTarget{TargetID: k[:idx], Agent: k[idx+1:]})
	}
	if len(targets) == 0 {
		p.setTabStatus(state.SettingsTabSkills, "请至少勾选一个目标机器与 Agent", "")
		return
	}
	sid := p.skills.gwDispatchSvcID
	srvName := strings.TrimSpace(p.skills.gwDispatchName)
	curTarget := firstNonEmpty(p.skills.selectedTarget, "local")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := p.client.DispatchMCPGatewayService(ctx, sid, api.MCPGatewayDispatchRequest{
			ServerName: srvName,
			Targets:    targets,
		})
		p.mu.Lock()
		if err != nil {
			p.inbox.tabErr[state.SettingsTabSkills] = "下发网关配置失败：" + err.Error()
		} else {
			p.inbox.gatewayDispRes = res
			p.inbox.hasGatewayDispRes = true
			p.inbox.tabNotice[state.SettingsTabSkills] = fmt.Sprintf("网关下发完成：成功 %d/%d", res.SuccessCount, res.TotalTargets)
		}
		p.mu.Unlock()
		p.loadCapabilitySummaryAsync(curTarget)
		p.notifyAsync()
	}()
}

func (p *Page) importGatewayServiceAsync() {
	if p.client == nil {
		return
	}
	var selected *api.CapabilityMCPServer
	for _, cand := range p.gatewayImportCandidates() {
		c := cand
		if mcpServerKey(c.Agent, c.Name) == p.skills.gwImportCandidateKey {
			selected = &c
			break
		}
	}
	if selected == nil {
		p.setTabStatus(state.SettingsTabSkills, "请选择要导入的 HTTP MCP 服务器", "")
		return
	}
	req := api.MCPGatewayImportRequest{
		TargetID:         firstNonEmpty(p.skills.selectedTarget, "local"),
		Agent:            selected.Agent,
		ServerName:       selected.Name,
		AccountName:      strings.TrimSpace(p.skills.gwImportAccountName),
		ReplaceSourceMCP: p.skills.gwImportReplaceSource,
	}
	if p.skills.gwImportMode == "append" && p.skills.gwImportAppendID != "" {
		req.AppendToService = p.skills.gwImportAppendID
	} else {
		req.Slug = strings.TrimSpace(p.skills.gwImportSlug)
		req.DisplayName = strings.TrimSpace(p.skills.gwImportDisplayName)
	}
	curTarget := firstNonEmpty(p.skills.selectedTarget, "local")
	p.skills.gwImportOpen = false
	p.bumpUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := p.client.ImportMCPGatewayService(ctx, req)
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "导入 MCP 到网关失败："+err.Error(), "")
		} else {
			msg := fmt.Sprintf("已导入「%s」到 MCP 网关", req.ServerName)
			if res.ReplacedSource {
				msg = fmt.Sprintf("已导入「%s」并自动将源 Agent 切换至星序 MCP 网关", req.ServerName)
			}
			p.setTabStatus(state.SettingsTabSkills, "", msg)
			p.loadGatewayStateAsync()
			if res.ReplacedSource {
				p.loadCapabilitySummaryAsync(curTarget)
			}
		}
		p.notifyAsync()
	}()
}

func (p *Page) clearGatewayLogsAsync() {
	if p.client == nil {
		return
	}
	filterID := p.skills.gwLogsFilterSvcID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.client.ClearMCPGatewayLogs(ctx, filterID); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "清空调用日志失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", "已清空网关调用日志")
			p.loadGatewayStateAsync()
		}
		p.notifyAsync()
	}()
}

// --- Floating Overlays (Modals & Drawers) ---

func (p *Page) renderCapOverlays(
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	agents []api.CapabilitySkillAgent,
) {
	if p.skills.dispatchModalOpen {
		p.renderCapDispatchModal(pal, st, cp, agents)
	}
	if p.skills.jobsDrawerOpen {
		p.renderCapJobsDrawer(pal, st, cp)
	}
	if p.skills.installModalOpen {
		p.renderCapInstallSkillModal(pal, st, cp)
	}
	if p.skills.mcpModalOpen {
		p.renderCapMCPModal(pal, st, cp)
	}
	if p.skills.pluginInstallOpen {
		p.renderCapPluginInstallModal(pal, st, cp)
	}
	if p.skills.marketModalOpen {
		p.renderCapMarketModal(pal, st, cp)
	}
	if p.skills.gwEditorOpen {
		p.renderGatewayEditorModal(pal, st, cp)
	}
	if p.skills.gwImportOpen {
		p.renderGatewayImportModal(pal, st, cp)
	}
	if p.skills.gwDispatchSvcID != "" {
		p.renderGatewayDispatchModal(pal, st, cp)
	}
	if p.skills.gwSnippetSvcID != "" {
		p.renderGatewaySnippetsModal(pal, st, cp)
	}
	if p.skills.gwLogsOpen {
		p.renderGatewayLogsDrawer(pal, st, cp)
	}
}

func renderCapModalFrame(pal theme.Palette, st settingsTokens, key, title string, maxW float32, onClose func(), body func(), footer func()) {
	c := ui.Current()
	closeFn := func() {
		if onClose != nil {
			onClose()
		}
	}
	ui.Overlay(func() {
		backdrop := ui.Column().Key(key+"-backdrop").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(20), style.Background(pal.OverlayBackdrop))
		backdrop.Children(func() {
			panel := ui.Column().Key(key+"-panel").
				Style(
					style.Dynamic(func() style.Attr {
						w := maxW
						if c != nil {
							if winW := c.Size().Get().Width; winW > 0 && winW-48 < w {
								w = winW - 48
							}
						}
						return style.Width(w)
					}),
					style.Dynamic(func() style.Attr {
						maxH := float32(720)
						if c != nil {
							if winH := c.Size().Get().Height; winH > 0 && winH-64 < maxH {
								maxH = winH - 64
							}
						}
						return style.MaxHeight(maxH)
					}),
					style.Radius(12), style.Background(st.paperBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: -6, Color: style.RGBA(0, 0, 0, 0.35)}), style.Overflow(style.Clip),
				).
				OverlayShortcut(0, ui.KeyEscape, closeFn).
				OnPressOutside(closeFn)
			panel.Children(func() {
				// Modal Header
				ui.Row().
					Style(style.Width(style.Fill), style.Padding(13, 18), style.Gap(10), style.Align(style.Center), style.Background(st.railBg), style.BorderColor(st.rim), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Text(title).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
						capMiniActionBtn(pal, st, key+"-x", "x", "", "关闭 "+title, pal.Muted, false, closeFn)
					})
				// Scrollable Body
				ui.ScrollView().Key(key+"-scroll").
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Padding(16, 18), style.Gap(12)).Children(body)
					})
				// Footer
				if footer != nil {
					ui.Row().
						Style(style.Width(style.Fill), style.Padding(11, 18), style.Gap(8), style.Align(style.Center), style.Background(st.railBg), style.BorderColor(st.rim), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
						Children(footer)
				}
			})
		})
	})
}

func renderCapDrawerFrame(pal theme.Palette, st settingsTokens, key, title string, width float32, headerRight func(), onClose func(), body func()) {
	c := ui.Current()
	closeFn := func() {
		if onClose != nil {
			onClose()
		}
	}
	ui.Overlay(func() {
		backdrop := ui.Row().Key(key+"-backdrop").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.End), style.Background(pal.OverlayBackdrop))
		backdrop.Children(func() {
			panel := ui.Column().Key(key+"-panel").
				Style(
					style.Dynamic(func() style.Attr {
						w := width
						if c != nil {
							if winW := c.Size().Get().Width; winW > 0 && winW-32 < w {
								w = winW - 32
							}
						}
						return style.Width(w)
					}),
					style.Height(style.Fill), style.Background(st.paperBg), style.BorderColor(pal.BorderStrong), style.Shadow(style.BoxShadow{X: -12, Y: 0, Blur: 36, Spread: -4, Color: style.RGBA(0, 0, 0, 0.30)}), style.Overflow(style.Clip), style.BorderWidth(0, 0, 0, 1),
				).
				OverlayShortcut(0, ui.KeyEscape, closeFn).
				OnPressOutside(closeFn)
			panel.Children(func() {
				ui.Row().
					Style(style.Width(style.Fill), style.Padding(14, 18), style.Gap(8), style.Align(style.Center), style.Background(st.railBg), style.BorderColor(st.rim), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Text(title).Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
						if headerRight != nil {
							headerRight()
						}
						capMiniActionBtn(pal, st, key+"-x", "x", "", "关闭 "+title, pal.Muted, false, closeFn)
					})
				ui.ScrollView().Key(key+"-scroll").
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Padding(16, 18, 24, 18), style.Gap(12)).Children(body)
					})
			})
		})
	})
}

// Overlay 1: Batch / Single Dispatch Matrix Modal
func (p *Page) renderCapDispatchModal(pal theme.Palette, st settingsTokens, cp capColors, agents []api.CapabilitySkillAgent) {
	title := "跨节点分发矩阵 (Background Dispatch)"
	if len(p.skills.dispatchItems) > 1 {
		title = fmt.Sprintf("批量分发矩阵（%d 项能力）", len(p.skills.dispatchItems))
	}
	selectedCells := 0
	for _, on := range p.skills.dispatchMatrix {
		if on {
			selectedCells++
		}
	}
	totalSteps := len(p.skills.dispatchItems) * selectedCells
	var singleInstSet map[string]bool
	if p.skills.dispatchType == "skill" && len(p.skills.dispatchItems) == 1 {
		singleInstSet = make(map[string]bool)
		for _, a := range p.skills.dispatchItems[0].InstalledAgents {
			singleInstSet[strings.ToLower(a)] = true
		}
	}

	renderCapModalFrame(pal, st, "cap-dispatch-modal", title, 660, func() {
		p.skills.dispatchModalOpen = false
		p.bumpUI()
	}, func() {
		// Pending items chips
		ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(8), style.Radius(9), style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Textf("待分发清单（%d 项 %s）", len(p.skills.dispatchItems), strings.ToUpper(p.skills.dispatchType)).
					Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Muted), style.Grow(1))
				braunPill(cp.accentBg, cp.accent, style.Color{}, nil, "源节点: "+p.activeTargetName())
			})
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
				for idx, draft := range p.skills.dispatchItems {
					idx, draft := idx, draft
					ui.Row().
						Key(fmt.Sprintf("cap-disp-chip-%d-%s", idx, draft.ItemID)).
						Style(style.Padding(3, 8), style.Gap(5), style.Radius(6), style.Align(style.Center), style.Background(cp.orangeBg), style.BorderWidth(1), style.BorderColor(cp.orangeBdr)).
						Children(func() {
							ui.Text(draft.Label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink))
							if len(p.skills.dispatchItems) > 1 {
								capMiniActionBtn(pal, st, fmt.Sprintf("cap-disp-rm-%d", idx), "x", "", "移除 "+draft.Label, pal.Muted, false, func() {
									if idx < len(p.skills.dispatchItems) && len(p.skills.dispatchItems) > 1 {
										p.skills.dispatchItems = append(p.skills.dispatchItems[:idx], p.skills.dispatchItems[idx+1:]...)
										p.bumpUI()
									}
								})
							}
						})
				}
			})
		})

		// Matrix controls
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text("勾选目标「托管节点 × Agent 运行时」:").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Muted), style.Grow(1))
			if singleInstSet != nil {
				capMiniActionBtn(pal, st, "cap-disp-only-missing", "", "仅选当前节点未安装", "仅选当前节点未安装", cp.green, false, func() {
					p.skills.dispatchMatrix = make(map[string]bool)
					for _, ag := range agents {
						if !singleInstSet[strings.ToLower(ag.ID)] {
							p.skills.dispatchMatrix[dispatchCellKey(p.skills.selectedTarget, ag.ID)] = true
						}
					}
					p.bumpUI()
				})
			}
			capMiniActionBtn(pal, st, "cap-disp-sel-all", "", "全选全部", "全选全部目标", cp.accent, false, func() {
				p.skills.dispatchMatrix = make(map[string]bool)
				for _, tgt := range p.skills.targets {
					for _, ag := range agents {
						if p.isPluginDispatchIncompatible(ag.ID) {
							continue
						}
						p.skills.dispatchMatrix[dispatchCellKey(tgt.ID, ag.ID)] = true
					}
				}
				p.bumpUI()
			})
			capMiniActionBtn(pal, st, "cap-disp-clr-all", "", "清空", "清空分发目标", pal.Muted, false, func() {
				p.skills.dispatchMatrix = make(map[string]bool)
				p.bumpUI()
			})
		})

		// 2-Column target cards matrix
		capCardGrid("cap-disp-targets", 2, len(p.skills.targets), 10, func(tIdx int) {
			tgt := p.skills.targets[tIdx]
			eligibleCount := 0
			selectedOnNode := 0
			for _, ag := range agents {
				if p.isPluginDispatchIncompatible(ag.ID) {
					continue
				}
				eligibleCount++
				if p.skills.dispatchMatrix[dispatchCellKey(tgt.ID, ag.ID)] {
					selectedOnNode++
				}
			}
			allOnNode := eligibleCount > 0 && selectedOnNode == eligibleCount

			ui.Column().
				Key("cap-disp-tgt-card-"+tgt.ID).
				Style(style.Width(style.Fill), style.Grow(1), style.Padding(10, 12), style.Gap(7), style.Radius(9), style.Background(cp.elevated), style.BorderWidth(1), style.BorderColor(cp.border)).
				Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						ui.Textf("%s (%s)", firstNonEmpty(tgt.Name, tgt.ID), firstNonEmpty(tgt.Kind, "local")).
							Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
						toggleLbl := "全选本节点"
						if allOnNode {
							toggleLbl = "取消全选"
						}
						if eligibleCount > 0 {
							capMiniActionBtn(pal, st, "cap-disp-node-all-"+tgt.ID, "", toggleLbl, toggleLbl+" "+tgt.Name, cp.accent, false, func() {
								for _, ag := range agents {
									if p.isPluginDispatchIncompatible(ag.ID) {
										continue
									}
									k := dispatchCellKey(tgt.ID, ag.ID)
									if allOnNode {
										delete(p.skills.dispatchMatrix, k)
									} else {
										p.skills.dispatchMatrix[k] = true
									}
								}
								p.bumpUI()
							})
						}
					})
					for _, ag := range agents {
						ag := ag
						incompat := p.isPluginDispatchIncompatible(ag.ID)
						k := dispatchCellKey(tgt.ID, ag.ID)
						checked := p.skills.dispatchMatrix[k]
						lbl := ag.Label
						if incompat {
							lbl += "（仅限同类 Agent）"
						} else if tgt.ID == p.skills.selectedTarget && singleInstSet != nil && singleInstSet[strings.ToLower(ag.ID)] {
							lbl += "（已安装，将覆盖更新）"
						}
						ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Center)).Children(func() {
							capCheckbox(pal, cp, "cap-disp-cell-"+tgt.ID+"-"+ag.ID, fmt.Sprintf("分发目标 %s %s", tgt.Name, shortAgentLabel(ag.ID, ag.Label)), checked, incompat, func() {
								if p.skills.dispatchMatrix[k] {
									delete(p.skills.dispatchMatrix, k)
								} else {
									p.skills.dispatchMatrix[k] = true
								}
								p.bumpUI()
							})
							col := pal.Ink
							if incompat {
								col = pal.Subtle
							}
							ui.Text(lbl).Style(style.FontSize(12), style.TextColor(col), style.Grow(1), style.MinWidth(0))
						})
					}
				})
		})
	}, func() {
		hint := "请选择目标节点与 Agent"
		if totalSteps > 0 {
			hint = fmt.Sprintf("共 %d 项 × %d 个目标 = %d 步（提交后转入后台执行）", len(p.skills.dispatchItems), selectedCells, totalSteps)
		}
		ui.Text(hint).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0))
		braunButton(pal, "cap-disp-cancel", btnSecondary, "", "取消", false).OnClick(func() {
			p.skills.dispatchModalOpen = false
			p.bumpUI()
		})
		braunButton(pal, "cap-disp-submit", btnAccent, "send", "分发到目标环境", len(p.skills.dispatchItems) == 0 || selectedCells == 0 || p.client == nil).OnClick(func() {
			p.startBackgroundDispatchAsync()
		})
	})
}

func (p *Page) isPluginDispatchIncompatible(agentID string) bool {
	if p.skills.dispatchType != "plugin" || len(p.skills.dispatchItems) != 1 {
		return false
	}
	rawAg := mapString(p.skills.dispatchItems[0].Raw, "agent")
	return rawAg != "" && !strings.EqualFold(rawAg, agentID)
}

// Overlay 2: Background Dispatch Jobs Drawer
func (p *Page) renderCapJobsDrawer(pal theme.Palette, st settingsTokens, cp capColors) {
	hasFinished := false
	for _, j := range p.skills.dispatchJobs {
		if j.Status != "running" {
			hasFinished = true
			break
		}
	}
	renderCapDrawerFrame(pal, st, "cap-jobs-drawer", "后台分发任务队列", 520, func() {
		capMiniActionBtn(pal, st, "cap-jobs-refresh", "refresh", "刷新", "刷新任务列表", pal.Muted, p.client == nil, func() {
			p.loadDispatchJobsAsync()
		})
		if hasFinished {
			capMiniActionBtn(pal, st, "cap-jobs-clear", "trash", "清理已完成", "清理已完成任务", pal.Muted, p.client == nil, func() {
				p.clearFinishedJobsAsync()
			})
		}
	}, func() {
		p.skills.jobsDrawerOpen = false
		p.bumpUI()
	}, func() {
		ui.Text("分发任务在服务端后台执行，切换或关闭设置窗口不会中断。").Style(style.FontSize(12), style.TextColor(pal.Muted))
		if len(p.skills.dispatchJobs) == 0 {
			ui.Box().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(40, 0)).Children(func() {
				ui.Text("暂无后台分发任务记录").Style(style.FontSize(13), style.TextColor(pal.Subtle))
			})
			return
		}
		for idx, job := range p.skills.dispatchJobs {
			job := job
			pct := 0.0
			if job.TotalSteps > 0 {
				pct = float64(job.CompletedSteps) / float64(job.TotalSteps)
			}
			sLbl, sBg, sFg, sBdr := "失败", cp.redBg, cp.red, cp.redBdr
			switch job.Status {
			case "running":
				sLbl, sBg, sFg, sBdr = "后台分发中", cp.orangeBg, cp.orange, cp.orangeBdr
			case "completed":
				sLbl, sBg, sFg, sBdr = "全部成功", cp.greenBg, cp.green, cp.greenBdr
			case "partial":
				sLbl, sBg, sFg, sBdr = "部分成功", cp.amberBg, cp.amber, cp.amberBdr
			}
			ui.Column().
				Key(fmt.Sprintf("cap-job-card-%d-%s", idx, job.ID)).
				Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(8), style.Radius(10), style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border)).
				Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
							ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
								braunPill(sBg, sFg, sBdr, nil, sLbl)
								ui.Textf("%d 项 %s → %d 个目标", len(job.Items), strings.ToUpper(firstNonEmpty(job.CapabilityType, "skill")), len(job.TargetMatrix)).
									Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Ink))
							})
							meta := fmt.Sprintf("源节点: %s · 进度 %d/%d", firstNonEmpty(job.SourceTargetName, job.SourceTargetID), job.CompletedSteps, job.TotalSteps)
							if job.Status != "running" {
								meta += fmt.Sprintf("（成功 %d，失败 %d）", job.SuccessCount, job.FailedCount)
							}
							ui.Text(meta).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
						})
						if job.Status != "running" && job.FailedCount > 0 {
							braunAccessButton(pal, "cap-job-retry-"+job.ID, btnSoft, "refresh", fmt.Sprintf("重试失败项 (%d)", job.FailedCount), "重试失败项 "+job.ID, p.client == nil).OnClick(func() {
								p.retryFailedDispatchJobAsync(job)
							})
						}
					})

					ui.ProgressBar(pct).Style(style.Width(style.Fill), style.Height(5), style.Radius(99), style.TextColor(sFg), style.Background(cp.trough)).Label("任务进度")

					if len(job.Items) > 0 {
						ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(4)).Children(func() {
							for _, it := range job.Items {
								braunPill(cp.elevated, pal.Muted, cp.border, nil, firstNonEmpty(it.Label, it.ItemID))
							}
						})
					}

					for rIdx, rep := range job.Reports {
						ui.Row().
							Key(fmt.Sprintf("cap-job-rep-%s-%d", job.ID, rIdx)).
							Style(style.Width(style.Fill), style.Padding(6, 8), style.Gap(6), style.Align(style.Center), style.Radius(6), style.Background(cp.elevated), style.BorderWidth(1), style.BorderColor(cp.border)).
							Children(func() {
								iconName, col := "x", cp.red
								if rep.OK {
									iconName, col = "check", cp.green
								}
								if svg := theme.Icon(iconName); svg != nil {
									ui.Icon(svg).Style(style.FontSize(12), style.TextColor(col), style.NoShrink(true))
								}
								ui.Text(firstNonEmpty(rep.ItemLabel, rep.ItemID)).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Ink), style.NoWrap(true))
								ui.Textf("→ %s · %s", firstNonEmpty(rep.TargetName, rep.TargetID), shortAgentLabel(rep.Agent, rep.Agent)).
									Style(style.FontSize(11), style.TextColor(pal.Muted), style.NoWrap(true))
								msgCol := pal.Muted
								if !rep.OK {
									msgCol = cp.red
								}
								ui.Text(rep.Message).Style(style.FontSize(11), style.TextColor(msgCol), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							})
					}
				})
		}
	})
}

// Overlay 3: Manual Import Skill Package Modal
func (p *Page) renderCapInstallSkillModal(pal theme.Palette, st settingsTokens, cp capColors) {
	renderCapModalFrame(pal, st, "cap-install-modal", "导入 Agent 能力包", 520, func() {
		p.skills.installModalOpen = false
		p.bumpUI()
	}, func() {
		braunFieldInput(pal, "cap-inst-pkg-in", "能力包或仓库地址 (Package / Git / URI)", "例如: anthropics/anthropic-quickstarts 或 package@market", &p.skills.customPackage, false, p.bumpInput)
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			ui.Text("选择安装目标节点:").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Muted))
			for _, tgt := range p.skills.targets {
				tgt := tgt
				checked := p.skills.installTargets[tgt.ID]
				ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
					capCheckbox(pal, cp, "cap-inst-tgt-"+tgt.ID, "安装目标 "+tgt.Name, checked, false, func() {
						if p.skills.installTargets[tgt.ID] {
							delete(p.skills.installTargets, tgt.ID)
						} else {
							p.skills.installTargets[tgt.ID] = true
						}
						p.bumpUI()
					})
					ui.Textf("%s (%s)", firstNonEmpty(tgt.Name, tgt.ID), firstNonEmpty(tgt.Kind, "local")).Style(style.FontSize(12.5), style.TextColor(pal.Ink))
				})
			}
		})
	}, func() {
		ui.Box().Style(style.Grow(1))
		braunButton(pal, "cap-inst-cancel", btnSecondary, "", "取消", false).OnClick(func() {
			p.skills.installModalOpen = false
			p.bumpUI()
		})
		pkgDisabled := p.bindInputDisabled(func() bool {
			return strings.TrimSpace(p.skills.customPackage) == "" || p.client == nil
		})
		braunButton(pal, "cap-inst-local", btnSoft, "download", "直接安装到本地", pkgDisabled).OnClick(func() {
			p.installSkillPkgAsync(p.skills.customPackage, []string{"local"})
		})
		braunButton(pal, "cap-inst-selected", btnAccent, "download", "安装到所选节点", pkgDisabled).OnClick(func() {
			tids := make([]string, 0, len(p.skills.installTargets))
			for id, on := range p.skills.installTargets {
				if on {
					tids = append(tids, id)
				}
			}
			p.installSkillPkgAsync(p.skills.customPackage, tids)
		})
	})
}

// Overlay 4: Add / Edit MCP Modal
func (p *Page) renderCapMCPModal(pal theme.Palette, st settingsTokens, cp capColors) {
	title := "新建 / 配置 MCP 服务"
	if p.skills.mcpEditing {
		title = fmt.Sprintf("编辑 MCP 服务 (%s)", p.skills.mcpName)
	}
	renderCapModalFrame(pal, st, "cap-mcp-modal", title, 600, func() {
		p.skills.mcpModalOpen = false
		p.bumpUI()
	}, func() {
		// Target & Agent selectors
		if !p.skills.mcpEditing {
			tgtOpts := make([]segOption, 0, len(p.skills.targets))
			for _, t := range p.skills.targets {
				tgtOpts = append(tgtOpts, segOption{Value: t.ID, Label: firstNonEmpty(t.Name, t.ID)})
			}
			if len(tgtOpts) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					ui.Text("目标主机环境").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
					braunSegmented(pal, "cap-mcp-tgt-seg", tgtOpts, p.skills.mcpTarget, func(next string) {
						p.skills.mcpTarget = next
						p.bumpUI()
					})
				})
			}
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				ui.Text("归属 Agent").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
				braunSegmented(pal, "cap-mcp-ag-seg", []segOption{
					{Value: "codex", Label: "Codex"},
					{Value: "hermes", Label: "Hermes"},
					{Value: "grok", Label: "Grok"},
					{Value: "antigravity", Label: "Antigravity"},
				}, p.skills.mcpAgent, func(next string) {
					p.skills.mcpAgent = next
					p.bumpUI()
				})
			})
		} else {
			braunRow(pal, "cap-mcp-locked", fmt.Sprintf("目标: %s · Agent: %s", p.skills.mcpTarget, p.skills.mcpAgent), "编辑已有 MCP 时目标与名称保持锁定", nil)
		}

		if !p.skills.mcpEditing {
			braunFieldInput(pal, "cap-mcp-name-in", "MCP 服务标识名称", "例如: devspace, custom-mcp", &p.skills.mcpName, false, p.bumpInput)
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.End), style.Wrap(true)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
				ui.Text("传输协议模式").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
				braunSegmented(pal, "cap-mcp-tr-seg", []segOption{
					{Value: "sse/http", Label: "Streamable HTTP / SSE"},
					{Value: "stdio", Label: "Stdio 命令行"},
				}, p.skills.mcpTransport, func(next string) {
					p.skills.mcpTransport = next
					p.bumpUI()
				})
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(0, 0, 4, 0)).Children(func() {
				ui.Text("启用该 MCP 服务").Style(style.FontSize(12), style.TextColor(pal.Ink))
				braunSwitch(pal, "cap-mcp-en-sw", "启用 MCP 服务", p.skills.mcpEnabled, false, func() {
					p.skills.mcpEnabled = !p.skills.mcpEnabled
					p.bumpUI()
				})
			})
		})

		if p.skills.mcpTransport == "sse/http" {
			braunFieldInput(pal, "cap-mcp-url-in", "服务端点 URL", "https://example.com/mcp", &p.skills.mcpURL, false)
			braunTextArea(pal, "cap-mcp-hdr-in", "HTTP Headers 配置 (JSON 格式)", `{"Authorization": "Bearer xxx"}`, &p.skills.mcpHeaders, 66)
		} else {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				braunFieldInput(pal, "cap-mcp-cmd-in", "启动执行程序 (Command)", "python / npx / node", &p.skills.mcpCommand, false)
				braunFieldInput(pal, "cap-mcp-args-in", "执行参数 (空格分隔)", "-m my_mcp_server", &p.skills.mcpArgs, false)
			})
		}
		braunTextArea(pal, "cap-mcp-env-in", "环境变量 Env 配置 (JSON 格式)", `{"API_KEY": "xxx"}`, &p.skills.mcpEnv, 66)
	}, func() {
		ui.Box().Style(style.Grow(1))
		braunButton(pal, "cap-mcp-cancel", btnSecondary, "", "取消", false).OnClick(func() {
			p.skills.mcpModalOpen = false
			p.bumpUI()
		})
		braunButton(pal, "cap-mcp-save", btnAccent, "check", "保存并写入 Agent 配置", p.bindInputDisabled(func() bool {
			return strings.TrimSpace(p.skills.mcpName) == "" || p.client == nil
		})).OnClick(func() {
			p.saveMCPAsync()
		})
	})
}

// Overlay 5: Install / Import Antigravity Plugin Modal
func (p *Page) renderCapPluginInstallModal(pal theme.Palette, st settingsTokens, cp capColors) {
	renderCapModalFrame(pal, st, "cap-plg-install-modal", "安装 / 导入 Antigravity 插件", 520, func() {
		p.skills.pluginInstallOpen = false
		p.bumpUI()
	}, func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.Text("操作模式").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
			braunSegmented(pal, "cap-plg-mode-seg", []segOption{
				{Value: "install", Label: "直接安装 (agy plugin install)"},
				{Value: "import", Label: "从其他 Agent 导入"},
			}, p.skills.pluginInstallMode, func(next string) {
				p.skills.pluginInstallMode = next
				p.bumpUI()
			})
		})
		if p.skills.pluginInstallMode == "install" {
			braunFieldInput(pal, "cap-plg-src-in", "插件来源 (目录路径 / .zip / URL / plugin@marketplace)", "例如: /path/to/my-plugin 或 my-plugin@marketplace", &p.skills.pluginInstallSource, false)
		} else {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				ui.Text("导入来源 Agent").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
				braunSegmented(pal, "cap-plg-imp-seg", []segOption{
					{Value: "claude", Label: "Claude Code"},
					{Value: "gemini", Label: "Gemini CLI"},
					{Value: "auto", Label: "自动检测"},
				}, p.skills.pluginImportSource, func(next string) {
					p.skills.pluginImportSource = next
					p.bumpUI()
				})
			})
		}
		ui.Textf("将在当前选中节点 [%s] 上调用原生 agy plugin 命令执行。", p.activeTargetName()).Style(style.FontSize(12), style.TextColor(pal.Muted))
	}, func() {
		ui.Box().Style(style.Grow(1))
		braunButton(pal, "cap-plg-inst-cancel", btnSecondary, "", "取消", false).OnClick(func() {
			p.skills.pluginInstallOpen = false
			p.bumpUI()
		})
		submitLbl := "执行安装"
		if p.skills.pluginInstallMode == "import" {
			submitLbl = "执行导入"
		}
		braunButton(pal, "cap-plg-inst-go", btnAccent, "download", submitLbl, p.client == nil).OnClick(func() {
			p.installOrImportAgyPluginAsync()
		})
	})
}

// Overlay 6: Add Marketplace Source Modal
func (p *Page) renderCapMarketModal(pal theme.Palette, st settingsTokens, cp capColors) {
	renderCapModalFrame(pal, st, "cap-market-modal", "订阅新能力市场源 (Marketplace)", 520, func() {
		p.skills.marketModalOpen = false
		p.bumpUI()
	}, func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.Text("归属 Agent 运行时").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
			braunSegmented(pal, "cap-mkt-ag-seg", []segOption{
				{Value: "codex", Label: "OpenAI Codex"},
				{Value: "grok", Label: "xAI Grok"},
			}, p.skills.marketFormAgent, func(next string) {
				p.skills.marketFormAgent = next
				p.bumpUI()
			})
		})
		braunFieldInput(pal, "cap-mkt-name-in", "市场标识名称", "例如: team-skills, custom-market", &p.skills.marketFormName, false, p.bumpInput)
		braunFieldInput(pal, "cap-mkt-src-in", "Git 仓库地址 / Registry URL", "https://github.com/your-org/your-skills-repo.git", &p.skills.marketFormSource, false, p.bumpInput)
	}, func() {
		ui.Box().Style(style.Grow(1))
		braunButton(pal, "cap-mkt-cancel", btnSecondary, "", "取消", false).OnClick(func() {
			p.skills.marketModalOpen = false
			p.bumpUI()
		})
		braunButton(pal, "cap-mkt-save", btnAccent, "check", "订阅并同步", p.bindInputDisabled(func() bool {
			return strings.TrimSpace(p.skills.marketFormName) == "" || strings.TrimSpace(p.skills.marketFormSource) == "" || p.client == nil
		})).OnClick(func() {
			p.saveMarketplaceAsync()
		})
	})
}

// Overlay 7: Create / Edit MCP Gateway Service Modal
func (p *Page) renderGatewayEditorModal(pal theme.Palette, st settingsTokens, cp capColors) {
	title := "新建 MCP 网关服务"
	if p.skills.gwEditingServiceID != "" {
		title = "编辑 MCP 网关服务 · " + firstNonEmpty(p.skills.gwFormDisplayName, p.skills.gwFormSlug)
	}
	renderCapModalFrame(pal, st, "cap-gw-editor-modal", title, 660, func() {
		p.skills.gwEditorOpen = false
		p.bumpUI()
	}, func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			braunFieldInput(pal, "cap-gw-slug-in", "服务标识 (Slug → /mcp/<slug>)", "stitch", &p.skills.gwFormSlug, false, p.bumpInput)
			braunFieldInput(pal, "cap-gw-name-in", "显示名称", "Google Stitch", &p.skills.gwFormDisplayName, false)
		})
		braunFieldInput(pal, "cap-gw-up-in", "上游 MCP 地址 (Streamable HTTP / SSE)", "https://stitch.googleapis.com/mcp", &p.skills.gwFormUpstreamURL, false, p.bumpInput)
		braunFieldInput(pal, "cap-gw-desc-in", "备注说明（可选）", "支持多账号 Key 热切", &p.skills.gwFormDescription, false)

		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(16), style.Align(style.Center)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				braunSwitch(pal, "cap-gw-auth-sw", "启用网关 Bearer Token 认证", p.skills.gwFormRequireAuth, false, func() {
					p.skills.gwFormRequireAuth = !p.skills.gwFormRequireAuth
					p.bumpUI()
				})
				ui.Text("启用网关 Bearer Token 认证").Style(style.FontSize(12), style.TextColor(pal.Ink))
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				braunSwitch(pal, "cap-gw-fo-sw", "401/429 自动切号", p.skills.gwFormAutoFailover, false, func() {
					p.skills.gwFormAutoFailover = !p.skills.gwFormAutoFailover
					p.bumpUI()
				})
				ui.Text("401 / 403 / 429 自动故障切换").Style(style.FontSize(12), style.TextColor(pal.Ink))
			})
		})

		// Accounts editor
		ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(10, 0, 0, 0), style.BorderColor(cp.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text("上游账号与 Key 档案").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				braunButton(pal, "cap-gw-form-add-acc", btnSoft, "plus", "新增账号档案", false).OnClick(func() {
					p.skills.gwFormAccounts = append(p.skills.gwFormAccounts, makeEmptyGatewayAccount(len(p.skills.gwFormAccounts)))
					p.bumpUI()
				})
			})
			for i := range p.skills.gwFormAccounts {
				i := i
				acc := &p.skills.gwFormAccounts[i]
				ui.Column().
					Key(fmt.Sprintf("cap-gw-form-acc-%d", i)).
					Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(7), style.Radius(9), style.Background(cp.elevated), style.BorderWidth(1), style.BorderColor(cp.border)).
					Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.End)).Children(func() {
							braunFieldInput(pal, fmt.Sprintf("cap-gw-acc-name-%d", i), "账号名称", "主账号", &acc.Name, false)
							braunFieldInput(pal, fmt.Sprintf("cap-gw-acc-note-%d", i), "备注（可选）", "个人主号 / 团队额度", &acc.Note, false)
							braunSwitch(pal, fmt.Sprintf("cap-gw-acc-en-%d", i), "启用账号", acc.Enabled, false, func() {
								if i < len(p.skills.gwFormAccounts) {
									p.skills.gwFormAccounts[i].Enabled = !p.skills.gwFormAccounts[i].Enabled
									p.bumpUI()
								}
							})
							if len(p.skills.gwFormAccounts) > 1 {
								capMiniActionBtn(pal, st, fmt.Sprintf("cap-gw-acc-del-%d", i), "trash", "", "删除账号", cp.red, false, func() {
									if i < len(p.skills.gwFormAccounts) && len(p.skills.gwFormAccounts) > 1 {
										p.skills.gwFormAccounts = append(p.skills.gwFormAccounts[:i], p.skills.gwFormAccounts[i+1:]...)
										p.bumpUI()
									}
								})
							}
						})
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
							ui.Text("鉴权请求头 (保持 •••••••• 不变)").Style(style.FontSize(11), style.TextColor(pal.Muted), style.Grow(1))
							capMiniActionBtn(pal, st, fmt.Sprintf("cap-gw-hdr-add-%d", i), "plus", "添加 Header", "添加 Header", cp.accent, false, func() {
								if i < len(p.skills.gwFormAccounts) {
									p.skills.gwFormAccounts[i].Headers = append(p.skills.gwFormAccounts[i].Headers, gwHeaderKV{Key: "Authorization", Value: "Bearer "})
									p.bumpUI()
								}
							})
						})
						for hIdx := range acc.Headers {
							hIdx := hIdx
							row := &acc.Headers[hIdx]
							ui.Row().Key(fmt.Sprintf("cap-gw-hdr-%d-%d", i, hIdx)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.End)).Children(func() {
								ui.Box().Style(style.Width(160)).Children(func() {
									braunFieldInput(pal, fmt.Sprintf("cap-gw-hk-%d-%d", i, hIdx), "", "Header 名", &row.Key, false)
								})
								braunFieldInput(pal, fmt.Sprintf("cap-gw-hv-%d-%d", i, hIdx), "", "真实 API Key（加密保存）", &row.Value, false)
								capMiniActionBtn(pal, st, fmt.Sprintf("cap-gw-hdel-%d-%d", i, hIdx), "trash", "", "删除请求头", pal.Muted, false, func() {
									if i < len(p.skills.gwFormAccounts) && hIdx < len(p.skills.gwFormAccounts[i].Headers) {
										hdrs := p.skills.gwFormAccounts[i].Headers
										p.skills.gwFormAccounts[i].Headers = append(hdrs[:hIdx], hdrs[hIdx+1:]...)
										p.bumpUI()
									}
								})
							})
						}

						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
							ui.Text("URL 查询参数密钥 QueryParams (保持 •••••••• 不变)").Style(style.FontSize(11), style.TextColor(pal.Muted), style.Grow(1))
							capMiniActionBtn(pal, st, fmt.Sprintf("cap-gw-qp-add-%d", i), "plus", "添加 Query 参数", "添加 Query 参数", cp.accent, false, func() {
								if i < len(p.skills.gwFormAccounts) {
									p.skills.gwFormAccounts[i].QueryParams = append(p.skills.gwFormAccounts[i].QueryParams, gwHeaderKV{Key: "api_key", Value: ""})
									p.bumpUI()
								}
							})
						})
						for qIdx := range acc.QueryParams {
							qIdx := qIdx
							row := &acc.QueryParams[qIdx]
							ui.Row().Key(fmt.Sprintf("cap-gw-qp-%d-%d", i, qIdx)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.End)).Children(func() {
								ui.Box().Style(style.Width(160)).Children(func() {
									braunFieldInput(pal, fmt.Sprintf("cap-gw-qk-%d-%d", i, qIdx), "", "参数名（如 api_key）", &row.Key, false)
								})
								braunFieldInput(pal, fmt.Sprintf("cap-gw-qv-%d-%d", i, qIdx), "", "参数值（加密保存）", &row.Value, false)
								capMiniActionBtn(pal, st, fmt.Sprintf("cap-gw-qdel-%d-%d", i, qIdx), "trash", "", "删除查询参数", pal.Muted, false, func() {
									if i < len(p.skills.gwFormAccounts) && qIdx < len(p.skills.gwFormAccounts[i].QueryParams) {
										qps := p.skills.gwFormAccounts[i].QueryParams
										p.skills.gwFormAccounts[i].QueryParams = append(qps[:qIdx], qps[qIdx+1:]...)
										p.bumpUI()
									}
								})
							})
						}
					})
			}
		})
	}, func() {
		ui.Box().Style(style.Grow(1))
		braunButton(pal, "cap-gw-ed-cancel", btnSecondary, "", "取消", false).OnClick(func() {
			p.skills.gwEditorOpen = false
			p.bumpUI()
		})
		submitLbl := "创建网关服务"
		if p.skills.gwEditingServiceID != "" {
			submitLbl = "保存修改"
		}
		braunButton(pal, "cap-gw-ed-save", btnAccent, "check", submitLbl, p.bindInputDisabled(func() bool {
			return strings.TrimSpace(p.skills.gwFormSlug) == "" || strings.TrimSpace(p.skills.gwFormUpstreamURL) == "" || p.client == nil
		})).OnClick(func() {
			p.saveGatewayServiceAsync()
		})
	})
}

// Overlay 8: Import From Existing Agent MCP Modal
func (p *Page) renderGatewayImportModal(pal theme.Palette, st settingsTokens, cp capColors) {
	cands := p.gatewayImportCandidates()
	renderCapModalFrame(pal, st, "cap-gw-import-modal", fmt.Sprintf("从「%s」现有 Agent 导入到 MCP 网关", p.activeTargetName()), 560, func() {
		p.skills.gwImportOpen = false
		p.bumpUI()
	}, func() {
		if len(cands) == 0 {
			ui.Textf("当前节点「%s」下没有可导入的直连 HTTP/SSE MCP 服务器。", p.activeTargetName()).Style(style.FontSize(12.5), style.TextColor(pal.Muted))
			return
		}
		opts := make([]segOption, 0, len(cands))
		for _, cand := range cands {
			opts = append(opts, segOption{
				Value: mcpServerKey(cand.Agent, cand.Name),
				Label: fmt.Sprintf("%s (%s)", cand.Name, shortAgentLabel(cand.Agent, cand.Agent)),
			})
		}
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.Text("选择要导入的 HTTP MCP").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
			braunSegmented(pal, "cap-gw-imp-cand", opts, p.skills.gwImportCandidateKey, func(next string) {
				p.skills.gwImportCandidateKey = next
				for _, cand := range cands {
					if mcpServerKey(cand.Agent, cand.Name) == next {
						p.skills.gwImportSlug = sanitizeGatewaySlug(cand.Name)
						p.skills.gwImportDisplayName = cand.Name
						p.skills.gwImportAccountName = fmt.Sprintf("来自 %s (%s)", p.activeTargetName(), cand.Agent)
						break
					}
				}
				p.bumpUI()
			})
		})
		if len(p.skills.gateway.Services) > 0 {
			braunSegmented(pal, "cap-gw-imp-mode", []segOption{
				{Value: "new", Label: "新建网关服务"},
				{Value: "append", Label: "追加为已有服务备用账号"},
			}, p.skills.gwImportMode, func(next string) {
				p.skills.gwImportMode = next
				p.bumpUI()
			})
		}
		if p.skills.gwImportMode == "append" && len(p.skills.gateway.Services) > 0 {
			sOpts := make([]segOption, 0, len(p.skills.gateway.Services))
			for _, s := range p.skills.gateway.Services {
				sOpts = append(sOpts, segOption{Value: s.ID, Label: s.DisplayName})
			}
			braunSegmented(pal, "cap-gw-imp-append", sOpts, p.skills.gwImportAppendID, func(next string) {
				p.skills.gwImportAppendID = next
				p.bumpUI()
			})
		} else {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				braunFieldInput(pal, "cap-gw-imp-slug", "服务标识 (Slug)", "stitch", &p.skills.gwImportSlug, false)
				braunFieldInput(pal, "cap-gw-imp-name", "显示名称", "Google Stitch", &p.skills.gwImportDisplayName, false)
			})
		}
		braunFieldInput(pal, "cap-gw-imp-acc", "导入后的账号档案名称", "来自本机", &p.skills.gwImportAccountName, false)
		ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Center)).Children(func() {
			capCheckbox(pal, cp, "cap-gw-imp-rep", "替换源 Agent 配置", p.skills.gwImportReplaceSource, false, func() {
				p.skills.gwImportReplaceSource = !p.skills.gwImportReplaceSource
				p.bumpUI()
			})
			ui.Text("导入成功后，立即将这个源 Agent 的配置切换为走星序 MCP 网关").Style(style.FontSize(12), style.TextColor(pal.Ink))
		})
	}, func() {
		ui.Box().Style(style.Grow(1))
		braunButton(pal, "cap-gw-imp-cancel", btnSecondary, "", "取消", false).OnClick(func() {
			p.skills.gwImportOpen = false
			p.bumpUI()
		})
		if len(cands) > 0 {
			braunButton(pal, "cap-gw-imp-go", btnAccent, "check", "确认导入", p.client == nil).OnClick(func() {
				p.importGatewayServiceAsync()
			})
		}
	})
}

// Overlay 9: One-Click Multi-Machine Gateway Dispatch Modal
func (p *Page) renderGatewayDispatchModal(pal theme.Palette, st settingsTokens, cp capColors) {
	srvName := p.skills.gwDispatchName
	for _, s := range p.skills.gateway.Services {
		if s.ID == p.skills.gwDispatchSvcID {
			srvName = firstNonEmpty(s.DisplayName, s.Slug)
			break
		}
	}
	renderCapModalFrame(pal, st, "cap-gw-disp-modal", "一键下发到多机 Agent · "+srvName, 620, func() {
		p.skills.gwDispatchSvcID = ""
		p.bumpUI()
	}, func() {
		ui.Text("星序会为每台机器自动计算可达的网关地址并写入稳定的网关 Token；后续在星序切换账号 Key 时不再需要重复下发。").
			Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(pal.Muted))
		braunFieldInput(pal, "cap-gw-disp-name", "写入 Agent 配置的 MCP 名称", "stitch", &p.skills.gwDispatchName, false)

		ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(8), style.Radius(9), style.Background(cp.elevated), style.BorderWidth(1), style.BorderColor(cp.border)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text("选择目标机器 × Agent").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				capMiniActionBtn(pal, st, "cap-gw-disp-all", "", "全选", "全选下发目标", cp.accent, false, func() {
					for _, t := range p.skills.targets {
						for _, ag := range defaultSkillAgents {
							p.skills.gwDispatchMatrix[dispatchCellKey(t.ID, ag.ID)] = true
						}
					}
					p.bumpUI()
				})
			})
			for _, t := range p.skills.targets {
				t := t
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.Text(firstNonEmpty(t.Name, t.ID)).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.Width(140), style.SingleLine(true), style.Ellipsis("…"))
					for _, ag := range defaultSkillAgents {
						ag := ag
						k := dispatchCellKey(t.ID, ag.ID)
						checked := p.skills.gwDispatchMatrix[k]
						ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
							capCheckbox(pal, cp, "cap-gw-d-"+t.ID+"-"+ag.ID, fmt.Sprintf("网关下发 %s %s", t.Name, shortAgentLabel(ag.ID, ag.Label)), checked, false, func() {
								if p.skills.gwDispatchMatrix[k] {
									delete(p.skills.gwDispatchMatrix, k)
								} else {
									p.skills.gwDispatchMatrix[k] = true
								}
								p.bumpUI()
							})
							ui.Text(shortAgentLabel(ag.ID, ag.Label)).Style(style.FontSize(12), style.TextColor(pal.Ink))
						})
					}
				})
			}
		})

		if p.skills.gwDispatchResult != nil {
			res := p.skills.gwDispatchResult
			braunCard(pal, "cap-gw-disp-res", fmt.Sprintf("下发结果（成功 %d / %d）", res.SuccessCount, res.TotalTargets), "", nil, func() {
				for idx, rep := range res.Reports {
					ui.Row().Key(fmt.Sprintf("cap-gw-dr-%d", idx)).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						if rep.OK {
							braunPill(cp.greenBg, cp.green, cp.greenBdr, nil, "成功")
						} else {
							braunPill(cp.redBg, cp.red, cp.redBdr, nil, "失败")
						}
						ui.Textf("%s · %s", firstNonEmpty(rep.TargetName, rep.TargetID), rep.Agent).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink))
						ui.Box().Style(style.Grow(1))
						detail := rep.Message
						if rep.OK && rep.GatewayURL != "" {
							detail = rep.GatewayURL
						}
						ui.Text(detail).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true)).TruncateMiddle()
					})
				}
			})
		}
	}, func() {
		ui.Box().Style(style.Grow(1))
		braunButton(pal, "cap-gw-disp-close", btnSecondary, "", "关闭", false).OnClick(func() {
			p.skills.gwDispatchSvcID = ""
			p.bumpUI()
		})
		braunButton(pal, "cap-gw-disp-go", btnAccent, "send", "立即下发", p.client == nil).OnClick(func() {
			p.dispatchGatewayServiceAsync()
		})
	})
}

// Overlay 10: Client Config Snippets & Token Rotation Modal
func (p *Page) renderGatewaySnippetsModal(pal theme.Palette, st settingsTokens, cp capColors) {
	srvTitle := p.skills.gwSnippetSvcID
	for _, s := range p.skills.gateway.Services {
		if s.ID == p.skills.gwSnippetSvcID {
			srvTitle = firstNonEmpty(s.DisplayName, s.Slug)
			break
		}
	}
	renderCapModalFrame(pal, st, "cap-gw-snip-modal", "客户端配置片段 · "+srvTitle, 640, func() {
		p.skills.gwSnippetSvcID = ""
		p.bumpUI()
	}, func() {
		if p.skills.gwSnippetInfo == nil {
			ui.Text("正在读取配置片段...").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
			return
		}
		tok := p.skills.gwSnippetInfo
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			braunSegmented(pal, "cap-gw-snip-url-mode", []segOption{
				{Value: "lan", Label: "跨机/局域网地址"},
				{Value: "local", Label: "本机 127.0.0.1"},
			}, p.skills.gwSnippetURLMode, func(next string) {
				p.skills.gwSnippetURLMode = next
				p.bumpUI()
			})
			ui.Box().Style(style.Grow(1))
			braunButton(pal, "cap-gw-rot-tok", btnSoft, "refresh", "轮换网关 Token", p.client == nil).OnClick(func() {
				p.rotateGatewayTokenAsync(p.skills.gwSnippetSvcID)
			})
		})

		braunSegmented(pal, "cap-gw-snip-tab", []segOption{
			{Value: "antigravity", Label: "Antigravity"},
			{Value: "codex", Label: "Codex"},
			{Value: "grok", Label: "Grok"},
			{Value: "hermes", Label: "Hermes"},
			{Value: "cursor", Label: "Claude / Cursor"},
		}, p.skills.gwSnippetTab, func(next string) {
			p.skills.gwSnippetTab = next
			p.bumpUI()
		})

		endpoint := tok.LANURL
		if p.skills.gwSnippetURLMode == "local" {
			endpoint = tok.LocalURL
		}
		snippet := buildGatewayClientSnippet(p.skills.gwSnippetTab, tok.Slug, endpoint, tok.GatewayToken, tok.RequireAuth)
		well := ui.Box().
			Style(
				style.Width(style.Fill), style.Padding(12, 14), style.Radius(8),
				style.Background(cp.codeBg), style.BorderWidth(1), style.BorderColor(cp.border),
				style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: st.wellShadow, Inset: true}),
			)
		well.Children(func() {
			ui.Text(snippet).Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.55), style.TextColor(pal.Ink))
		})
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
			braunButton(pal, "cap-gw-snip-copy", btnAccent, "copy", "复制配置片段", false).OnClick(func() {
				copyToClipboard(snippet)
				p.setTabStatus(state.SettingsTabSkills, "", "已复制配置片段")
			})
		})
	}, func() {
		ui.Box().Style(style.Grow(1))
		braunButton(pal, "cap-gw-snip-close", btnSecondary, "", "关闭", false).OnClick(func() {
			p.skills.gwSnippetSvcID = ""
			p.bumpUI()
		})
	})
}

func buildGatewayClientSnippet(kind, slug, endpoint, token string, requireAuth bool) string {
	auth := requireAuth && strings.TrimSpace(token) != ""
	switch kind {
	case "codex":
		lines := []string{fmt.Sprintf("[mcp_servers.%s]", slug), fmt.Sprintf(`url = "%s"`, endpoint)}
		if auth {
			lines = append(lines, "", fmt.Sprintf("[mcp_servers.%s.http_headers]", slug), fmt.Sprintf(`Authorization = "Bearer %s"`, token))
		}
		return strings.Join(lines, "\n")
	case "grok":
		lines := []string{fmt.Sprintf("[mcp_servers.%s]", slug), fmt.Sprintf(`url = "%s"`, endpoint)}
		if auth {
			lines = append(lines, "", fmt.Sprintf("[mcp_servers.%s.headers]", slug), fmt.Sprintf(`Authorization = "Bearer %s"`, token))
		}
		return strings.Join(lines, "\n")
	case "hermes":
		lines := []string{"mcp_servers:", fmt.Sprintf("  %s:", slug), fmt.Sprintf(`    url: "%s"`, endpoint)}
		if auth {
			lines = append(lines, "    headers:", fmt.Sprintf(`      Authorization: "Bearer %s"`, token))
		}
		return strings.Join(lines, "\n")
	case "cursor":
		entry := map[string]any{"url": endpoint}
		if auth {
			entry["headers"] = map[string]string{"Authorization": "Bearer " + token}
		}
		raw, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{slug: entry}}, "", "  ")
		return string(raw)
	default:
		entry := map[string]any{"serverUrl": endpoint}
		if auth {
			entry["headers"] = map[string]string{"Authorization": "Bearer " + token}
		}
		raw, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{slug: entry}}, "", "  ")
		return string(raw)
	}
}

// Overlay 11: MCP Gateway Call Logs Drawer
func (p *Page) renderGatewayLogsDrawer(pal theme.Palette, st settingsTokens, cp capColors) {
	renderCapDrawerFrame(pal, st, "cap-gw-logs-drawer", "MCP 网关调用日志", 520, func() {
		capMiniActionBtn(pal, st, "cap-gw-logs-ref", "refresh", "刷新", "刷新网关日志", pal.Muted, p.client == nil, func() {
			p.loadGatewayStateAsync()
		})
		capMiniActionBtn(pal, st, "cap-gw-logs-clr", "trash", "清空", "清空网关日志", cp.red, p.client == nil, func() {
			p.clearGatewayLogsAsync()
		})
	}, func() {
		p.skills.gwLogsOpen = false
		p.bumpUI()
	}, func() {
		if len(p.skills.gateway.Services) > 0 {
			opts := []segOption{{Value: "", Label: "全部服务"}}
			for _, s := range p.skills.gateway.Services {
				opts = append(opts, segOption{Value: s.ID, Label: s.DisplayName})
			}
			braunSegmented(pal, "cap-gw-logs-flt", opts, p.skills.gwLogsFilterSvcID, func(next string) {
				p.skills.gwLogsFilterSvcID = next
				p.bumpUI()
			})
		}
		filtered := make([]api.MCPGatewayCallLog, 0, len(p.skills.gateway.Logs))
		for _, item := range p.skills.gateway.Logs {
			if p.skills.gwLogsFilterSvcID != "" && item.ServiceID != p.skills.gwLogsFilterSvcID {
				continue
			}
			filtered = append(filtered, item)
		}
		if len(filtered) == 0 {
			ui.Box().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(40, 0)).Children(func() {
				ui.Text("暂无网关调用记录").Style(style.FontSize(13), style.TextColor(pal.Subtle))
			})
			return
		}
		for idx, item := range filtered {
			ok := item.StatusCode >= 200 && item.StatusCode < 400
			sBg, sFg, sBdr := cp.redBg, cp.red, cp.redBdr
			if ok {
				sBg, sFg, sBdr = cp.greenBg, cp.green, cp.greenBdr
			}
			statusLbl := "ERR"
			if item.StatusCode > 0 {
				statusLbl = fmt.Sprintf("%d", item.StatusCode)
			}
			ui.Column().
				Key(fmt.Sprintf("cap-gw-log-%d-%s", idx, item.ID)).
				Style(style.Width(style.Fill), style.Padding(9, 11), style.Gap(4), style.Radius(8), style.Background(cp.cardBg), style.BorderWidth(1), style.BorderColor(cp.border)).
				Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
						braunPill(sBg, sFg, sBdr, nil, statusLbl)
						ui.Text("/mcp/"+item.ServiceSlug).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Ink))
						if item.RPCMethod != "" {
							braunPill(cp.accentBg, cp.accent, style.Color{}, nil, item.RPCMethod)
						}
						if item.Failover {
							braunPill(cp.orangeBg, cp.orange, cp.orangeBdr, nil, "自动切号")
						}
						ui.Box().Style(style.Grow(1))
						ui.Textf("%s · %dms", formatGatewayShortTime(item.Timestamp), item.LatencyMS).Style(style.FontSize(11), style.TextColor(pal.Muted))
					})
					if item.AccountName != "" || item.ClientHint != "" {
						ui.Row().Style(style.Gap(10)).Children(func() {
							if item.AccountName != "" {
								ui.Text("账号: "+item.AccountName).Style(style.FontSize(11), style.TextColor(pal.Muted))
							}
							if item.ClientHint != "" {
								ui.Text("来源: "+item.ClientHint).Style(style.FontSize(11), style.TextColor(pal.Subtle))
							}
						})
					}
					if item.FailoverDetail != "" {
						ui.Text(item.FailoverDetail).Style(style.FontSize(11), style.TextColor(cp.orange))
					}
					if item.Error != "" {
						ui.Text(item.Error).Style(style.FontSize(11), style.TextColor(cp.red))
					}
				})
		}
	})
}
