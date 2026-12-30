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
}

type capColors struct {
	bg        ui.Color
	surface   ui.Color
	rail      ui.Color
	elevated  ui.Color
	trough    ui.Color
	cardBg    ui.Color
	cardHover ui.Color
	border    ui.Color
	rim       ui.Color
	accent    ui.Color
	accentBg  ui.Color
	orange    ui.Color
	orangeBg  ui.Color
	orangeBdr ui.Color
	green     ui.Color
	greenBg   ui.Color
	greenBdr  ui.Color
	amber     ui.Color
	amberBg   ui.Color
	amberBdr  ui.Color
	red       ui.Color
	redBg     ui.Color
	redBdr    ui.Color
	cyan      ui.Color
	codeBg    ui.Color
}

func capColorsFor(pal theme.Palette) capColors {
	if pal.Dark {
		return capColors{
			bg:        ui.Hex("#111215"),
			surface:   ui.Hex("#1B1C20"),
			rail:      ui.Hex("#16171B"),
			elevated:  ui.Hex("#24262B"),
			trough:    ui.Hex("#111216"),
			cardBg:    ui.Hex("#1B1C20"),
			cardHover: ui.Hex("#24262B"),
			border:    ui.Hex("#32353D"),
			rim:       ui.Hex("#2C2F37"),
			accent:    ui.Hex("#BC92FF"),
			accentBg:  ui.RGBA(188, 146, 255, 0.16),
			orange:    ui.Hex("#EC753D"),
			orangeBg:  ui.RGBA(236, 117, 61, 0.14),
			orangeBdr: ui.RGBA(236, 117, 61, 0.42),
			green:     ui.Hex("#74B88C"),
			greenBg:   ui.RGBA(116, 184, 140, 0.15),
			greenBdr:  ui.RGBA(116, 184, 140, 0.36),
			amber:     ui.Hex("#E5B25D"),
			amberBg:   ui.RGBA(229, 178, 93, 0.15),
			amberBdr:  ui.RGBA(229, 178, 93, 0.36),
			red:       ui.Hex("#F07D4B"),
			redBg:     ui.RGBA(240, 125, 75, 0.15),
			redBdr:    ui.RGBA(240, 125, 75, 0.36),
			cyan:      ui.Hex("#7DBCA9"),
			codeBg:    ui.Hex("#121317"),
		}
	}
	return capColors{
		bg:        ui.Hex("#F6F5F0"),
		surface:   ui.Hex("#FBFAF7"),
		rail:      ui.Hex("#ECEAE1"),
		elevated:  ui.Hex("#F0EFE9"),
		trough:    ui.Hex("#DEDCD2"),
		cardBg:    ui.Hex("#FBFAF7"),
		cardHover: ui.Hex("#F4F2EB"),
		border:    ui.Hex("#DCDAD0"),
		rim:       ui.Hex("#CBC8BC"),
		accent:    ui.Hex("#7540BD"),
		accentBg:  ui.RGBA(117, 64, 189, 0.12),
		orange:    ui.Hex("#DC6028"),
		orangeBg:  ui.RGBA(220, 96, 40, 0.10),
		orangeBdr: ui.RGBA(220, 96, 40, 0.38),
		green:     ui.Hex("#3F7D58"),
		greenBg:   ui.RGBA(63, 125, 88, 0.12),
		greenBdr:  ui.RGBA(63, 125, 88, 0.34),
		amber:     ui.Hex("#B07419"),
		amberBg:   ui.RGBA(176, 116, 25, 0.12),
		amberBdr:  ui.RGBA(176, 116, 25, 0.34),
		red:       ui.Hex("#C94C1D"),
		redBg:     ui.RGBA(201, 76, 29, 0.11),
		redBdr:    ui.RGBA(201, 76, 29, 0.34),
		cyan:      ui.Hex("#2F6C66"),
		codeBg:    ui.Hex("#F0EFE9"),
	}
}

func (p *Page) initSkillsDefaults() {
	p.skills = skillsTabState{
		selectedTarget:     "local",
		targets:            []api.CapabilityTarget{{ID: "local", Name: "本机", Kind: "local"}},
		activeSubTab:       capSubTabSkills,
		selectedAgent:      "all",
		skillCategory:      "all",
		installFilter:      "all",
		inspectorTab:       "spec",
		checkedSkillKeys:   make(map[string]bool),
		mcpPingMap:         make(map[string]mcpPingState),
		mcpTarget:          "local",
		mcpAgent:           "codex",
		mcpTransport:       "sse/http",
		mcpHeaders:         "{}",
		mcpEnv:             "{}",
		mcpEnabled:         true,
		pluginInstallMode:  "install",
		pluginImportSource: "claude",
		marketSourcesOpen:  true,
		marketFormAgent:    "codex",
		marketFormType:     "git",
		installTargets:     map[string]bool{"local": true},
		dispatchMatrix:     make(map[string]bool),
		prevJobStatuses:    make(map[string]string),
		gwProbeMap:         make(map[string]gatewayProbeState),
		gwFormRequireAuth:  true,
		gwFormAutoFailover: true,
		gwFormAccounts:     []gwAccountDraft{makeEmptyGatewayAccount(0)},
		gwImportMode:       "new",
		gwImportReplaceSource: true,
		gwDispatchMatrix:   make(map[string]bool),
		gwSnippetURLMode:   "lan",
		gwSnippetTab:       "antigravity",
	}
}

// --- Async Hydration & Drain ---

func (p *Page) loadSkillsAsync(svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) loadCapabilitySummaryAsync(targetID string, svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) loadDispatchJobsAsync(svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) loadGatewayStateAsync(svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) searchMarketAsync(query string, svc ui.Services) {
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
		svc.Invalidate()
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

func agentToneColors(pal theme.Palette, cp capColors, agent string) (bg, fg, border ui.Color) {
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
	headers := make([]gwHeaderKV, 0, len(acc.HeaderKeys))
	for _, k := range acc.HeaderKeys {
		headers = append(headers, gwHeaderKV{Key: k, Value: gatewayRedactedSentinel})
	}
	if len(headers) == 0 {
		headers = append(headers, gwHeaderKV{Key: "Authorization", Value: ""})
	}
	return gwAccountDraft{
		ID:                  acc.ID,
		Name:                acc.Name,
		Note:                acc.Note,
		Enabled:             acc.Enabled,
		UpstreamURLOverride: acc.UpstreamURLOverride,
		Headers:             headers,
	}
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

func capCountBadge(c *ui.Context, bg, fg, border ui.Color, count int) {
	b := ui.Row(c).
		Height(18).
		MinWidth(20).
		Padding(0, 6).
		Radius(99).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Background(bg).
		Shrink(0)
	if border != (ui.Color{}) {
		b.Border(1, border)
	}
	b.Children(func() {
		ui.Text(c, fmt.Sprintf("%d", count)).
			Font("monospace").
			FontSize(10.5).
			FontWeight(700).
			TextColor(fg).
			NoWrap()
	})
}

func capCheckbox(c *ui.Context, pal theme.Palette, cp capColors, key, accessLabel string, checked, disabled bool) bool {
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
	btn := ui.ButtonBase(c.Key(key)).
		Size(16, 16).
		Radius(4).
		Background(bg).
		Border(1, bdr).
		Center().
		Label(accessLabel).
		Checked(checked).
		Disabled(disabled).
		Shrink(0)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
	}
	btn.Children(func() {
		if checked {
			if svg := theme.Icon("check"); svg != nil {
				ui.Icon(c, svg).FontSize(11).TextColor(ui.Hex("#FFFFFF"))
			}
		}
	})
	return !disabled && btn.Clicked()
}

func capCardGrid(c *ui.Context, key string, cols, count int, gap float32, renderItem func(idx int)) {
	if cols <= 0 {
		cols = 2
	}
	for start := 0; start < count; start += cols {
		end := start + cols
		if end > count {
			end = count
		}
		rowIdx := start / cols
		ui.Row(c).
			Key(fmt.Sprintf("%s-row-%d", key, rowIdx)).
			FillWidth().
			Gap(gap).
			AlignItems(ui.Stretch).
			Children(func() {
				for idx := start; idx < end; idx++ {
					ui.Column(c).
						Key(fmt.Sprintf("%s-cell-%d", key, idx)).
						Grow(1).
						MinWidth(0).
						Children(func() {
							renderItem(idx)
						})
				}
				for pad := end - start; pad < cols; pad++ {
					ui.Box(c).Grow(1).MinWidth(0)
				}
			})
	}
}

func capMiniActionBtn(c *ui.Context, pal theme.Palette, st settingsTokens, key, iconName, label, accessLabel string, fg ui.Color, disabled bool) bool {
	btn := ui.ButtonBase(c.Key(key)).
		Height(26).
		Padding(0, 8).
		Gap(4).
		Radius(6).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Label(firstNonEmpty(accessLabel, label, key)).
		Disabled(disabled).
		Shrink(0)
	if disabled {
		fg = pal.Subtle
	} else {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() {
			btn.Background(st.inputBg).Border(1, pal.Border)
		}
	}
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(c, svg).FontSize(12.5).TextColor(fg).Shrink(0)
			}
		}
		if label != "" {
			ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(fg).NoWrap()
		}
	})
	return !disabled && btn.Clicked()
}

// --- Main Entry Point ---

func (p *Page) renderSkillsTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	busy, _, _ := p.tabMeta(state.SettingsTabSkills)
	st := tokensFor(pal)
	cp := capColorsFor(pal)
	agents := p.availableCapabilityAgents()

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

	qSkill := strings.ToLower(strings.TrimSpace(p.skills.skillSearch))
	filteredSkills := make([]api.CapabilitySkill, 0, len(agentScopedSkills))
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
		filteredSkills = append(filteredSkills, sk)
	}

	// Resolve active skill for the Right Deep Inspector.
	var activeSkill *api.CapabilitySkill
	for i := range filteredSkills {
		if getSkillKey(filteredSkills[i]) == p.skills.selectedSkillKey {
			activeSkill = &filteredSkills[i]
			break
		}
	}
	if activeSkill == nil && len(filteredSkills) > 0 {
		activeSkill = &filteredSkills[0]
		p.skills.selectedSkillKey = getSkillKey(filteredSkills[0])
	}

	checkedSkills := make([]api.CapabilitySkill, 0, len(p.skills.checkedSkillKeys))
	for _, sk := range allSkills {
		if p.skills.checkedSkillKeys[getSkillKey(sk)] {
			checkedSkills = append(checkedSkills, sk)
		}
	}

	qMCP := strings.ToLower(strings.TrimSpace(p.skills.mcpSearch))
	filteredMCP := make([]api.CapabilityMCPServer, 0, len(p.skills.summary.MCPServers))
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
		filteredMCP = append(filteredMCP, srv)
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
					svc.Invalidate()
					if !stillRunning {
						return
					}
				}
			}()
		}
	}

	// --- Root Full-Bleed Capability Hub Container (.capabilities-hub-container) ---
	ui.Column(c).
		Key("capabilities-hub-container").
		Fill().
		Background(cp.bg).
		Clip().
		Children(func() {
			// 1. Two-Row Top Control Deck (.capabilities-topbar)
			p.renderCapTopbar(c, pal, st, cp, svc, busy, agents, runningJobs, len(filteredSkills), len(filteredMCP), len(p.skills.gateway.Services), len(filteredPlugins), len(filteredMarkets))

			// Backend config warnings only (transient errors/notices use window-scoped floating toasts with zero layout shift).
			if len(p.skills.summary.Warnings) > 0 {
				ui.Column(c).FillWidth().Padding(8, 18, 0, 18).Gap(6).Shrink(0).Children(func() {
					for idx, warn := range p.skills.summary.Warnings {
						braunBanner(c, pal, fmt.Sprintf("cap-warn-%d", idx), "warn", warn)
					}
				})
			}

			// 2. Main Workbench Body (.capabilities-workbench)
			ui.Column(c).
				Key("capabilities-workbench").
				Grow(1).
				FillWidth().
				MinHeight(0).
				Clip().
				Children(func() {
					switch p.skills.activeSubTab {
					case capSubTabMCP:
						p.renderCapMCPTab(c, pal, st, cp, svc, filteredMCP)
					case capSubTabMCPGateway:
						p.renderCapMCPGatewayTab(c, pal, st, cp, svc)
					case capSubTabPlugins:
						p.renderCapPluginsTab(c, pal, st, cp, svc, filteredPlugins)
					case capSubTabMarketplaces:
						p.renderCapMarketplacesTab(c, pal, st, cp, svc, filteredMarkets)
					default:
						p.renderCapSkillsWorkbench(
							c, pal, st, cp, svc, busy, agents,
							len(allSkills), len(astrorderSkills), len(proprietarySkills), len(communitySkills),
							len(agentScopedSkills), installedCount, partialCount, uninstalledCount,
							filteredSkills, activeSkill, checkedSkills, needsInstall,
						)
					}
				})

			// 3. Live Background Dispatch Progress Strip (.cap-live-job-bar)
			if len(runningJobs) > 0 {
				p.renderCapLiveJobBar(c, pal, st, cp, runningJobs[0])
			}

			// 4. Bottom Footer Status Strip (.capabilities-footer-bar)
			p.renderCapFooterBar(c, pal, st, cp, agents)
		})

	// 5. Floating Overlays (Modals & Right Drawers)
	p.renderCapOverlays(c, pal, st, cp, svc, agents)
}

// --- Two-Row Top Control Deck ---

func (p *Page) renderCapTopbar(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
	busy bool,
	agents []api.CapabilitySkillAgent,
	runningJobs []api.CapabilityDispatchJob,
	skillsCount, mcpCount, gatewayCount, pluginsCount, marketsCount int,
) {
	topbar := ui.Column(c).
		Key("capabilities-topbar").
		FillWidth().
		Background(cp.rail).
		BorderWidth(0, 0, 1, 0).
		BorderColor(cp.rim).
		Shrink(0)
	if !pal.Dark {
		topbar.InsetShadow(0, 1, 0, 0, st.keyHighlight)
	}
	topbar.Children(func() {
		// Row 1: Title + Node Switcher (left) | Jobs Trigger + Refresh + Primary Action (right)
		ui.Row(c).
			Key("capabilities-topbar-row1").
			FillWidth().
			Padding(11, 18, 7, 18).
			Gap(12).
			AlignItems(ui.Center).
			Wrap().
			Children(func() {
				// Left: Title + Node Switcher
				ui.Row(c).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "能力分发中心").
						FontSize(15).
						FontWeight(700).
						TextColor(pal.Ink).
						NoWrap()

					// Recessed target switcher (.cap-node-switcher)
					trough := ui.Row(c).
						Key("cap-node-switcher").
						Padding(3).
						Gap(2).
						Radius(9).
						Background(cp.trough).
						Border(1, st.keyBorder).
						AlignItems(ui.Center)
					trough.InsetShadow(0, 1, 3, 0, st.wellShadow)
					trough.Children(func() {
						targets := p.skills.targets
						if len(targets) == 0 {
							targets = []api.CapabilityTarget{{ID: "local", Name: "本机", Kind: "local"}}
						}
						for _, tgt := range targets {
							tgt := tgt
							active := tgt.ID == p.skills.selectedTarget
							lbl := firstNonEmpty(tgt.Name, tgt.ID)
							btn := ui.ButtonBase(c.Key("cap-node-" + tgt.ID)).
								Height(25).
								Padding(0, 9).
								Gap(5).
								Radius(6).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("切换目标环境 " + lbl).
								Shrink(0)
							fg := pal.Muted
							if active {
								btn.Background(st.keyBg).
									BorderWidth(1, 1, 2, 1).
									BorderColor(st.keyBorder).
									InsetShadow(0, 1, 0, 0, st.keyHighlight).
									Shadow(0, 1, 2, 0, st.keyShadow)
								fg = pal.Ink
							} else if btn.Hovered() {
								fg = pal.Ink
							}
							btn.Children(func() {
								iconName := "server"
								if tgt.Kind == "local" || tgt.ID == "local" {
									iconName = "terminal"
								}
								if svg := theme.Icon(iconName); svg != nil {
									ui.Icon(c, svg).FontSize(12).TextColor(fg).Shrink(0)
								}
								t := ui.Text(c, lbl).FontSize(12).TextColor(fg).NoWrap()
								if active {
									t.FontWeight(650)
								} else {
									t.FontWeight(550)
								}
							})
							if btn.Clicked() && !active {
								p.skills.selectedTarget = tgt.ID
								p.skills.checkedSkillKeys = make(map[string]bool)
								p.skills.selectedSkillKey = ""
								p.loadCapabilitySummaryAsync(tgt.ID, svc)
							}
						}
					})
				})

				ui.Box(c).Grow(1)

				// Right: Jobs Trigger + Refresh + Primary Action
				ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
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
					jBtn := ui.ButtonBase(c.Key("cap-jobs-trigger")).
						Height(30).
						Padding(0, 10).
						Gap(6).
						Radius(8).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("后台分发任务")
					jFg := pal.Ink
					if hasRunning {
						jBtn.Background(cp.orangeBg).Border(1, cp.orangeBdr)
						jFg = cp.orange
					} else {
						jBtn.Background(st.keyBg).
							BorderWidth(1, 1, 2, 1).
							BorderColor(st.keyBorder).
							InsetShadow(0, 1, 0, 0, st.keyHighlight).
							Shadow(0, 1, 2, 0, st.keyShadow)
					}
					if jBtn.Hovered() {
						jBtn.BorderColor(cp.orange)
					}
					jBtn.Children(func() {
						theme.StatusDot(c, dotCol, 7)
						if svg := theme.Icon("tasks"); svg != nil {
							ui.Icon(c, svg).FontSize(13).TextColor(jFg).Shrink(0)
						}
						ui.Text(c, jobLabel).FontSize(12).FontWeight(600).TextColor(jFg).NoWrap()
					})
					if jBtn.Clicked() {
						p.skills.jobsDrawerOpen = true
						p.loadDispatchJobsAsync(svc)
					}

					if braunButton(c, pal, "cap-refresh-btn", btnSecondary, "refresh", "刷新", busy).Clicked() {
						p.ensureTabLoaded(state.SettingsTabSkills, svc, true)
					}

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
					if braunButton(c, pal, "cap-primary-action-btn", btnAccent, "plus", primaryLabel, false).Clicked() {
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
					}
				})
			})

		// Row 2: 5 Sub-Tabs with Live Counts (left) | Agent View Pills (right)
		ui.Row(c).
			Key("capabilities-topbar-row2").
			FillWidth().
			Padding(0, 18, 10, 18).
			Gap(12).
			AlignItems(ui.Center).
			Wrap().
			Children(func() {
				// 5 Sub-Tabs
				ui.Row(c).Key("capabilities-nav-tabs").Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
					type subTabSpec struct {
						id    string
						label string
						icon  string
						count int
					}
					tabs := []subTabSpec{
						{capSubTabSkills, "技能", "code", skillsCount},
						{capSubTabMCP, "MCP 服务器", "layers", mcpCount},
						{capSubTabMCPGateway, "MCP 网关", "network", gatewayCount},
						{capSubTabPlugins, "复合插件", "puzzle", pluginsCount},
						{capSubTabMarketplaces, "能力市场", "globe", marketsCount},
					}
					for _, tb := range tabs {
						tb := tb
						active := p.skills.activeSubTab == tb.id
						btn := ui.ButtonBase(c.Key("cap-subtab-" + tb.id)).
							Height(30).
							Padding(0, 11).
							Gap(6).
							Radius(8).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label(tb.label).
							Shrink(0)
						fg := pal.Muted
						cntBg := cp.elevated
						cntFg := pal.Muted
						var cntBdr ui.Color
						if active {
							btn.Background(st.keyBg).
								BorderWidth(1, 1, 2, 1).
								BorderColor(st.keyBorder).
								InsetShadow(0, 1, 0, 0, st.keyHighlight).
								Shadow(0, 1, 2, 0, st.keyShadow)
							fg = pal.Ink
							cntBg = cp.orangeBg
							cntFg = cp.orange
							cntBdr = cp.orangeBdr
						} else if btn.Hovered() {
							btn.Background(cp.surface).Border(1, cp.border)
							fg = pal.Ink
						} else {
							btn.Border(1, ui.Transparent)
						}
						btn.Children(func() {
							if svg := theme.Icon(tb.icon); svg != nil {
								ui.Icon(c, svg).FontSize(13.5).TextColor(fg).Shrink(0)
							}
							t := ui.Text(c, tb.label).FontSize(12.5).TextColor(fg).NoWrap()
							if active {
								t.FontWeight(650)
							} else {
								t.FontWeight(550)
							}
							capCountBadge(c, cntBg, cntFg, cntBdr, tb.count)
						})
						if btn.Clicked() {
							if p.skills.activeSubTab != tb.id {
								p.skills.activeSubTab = tb.id
								p.mu.Lock()
								delete(p.inbox.tabNotice, state.SettingsTabSkills)
								p.mu.Unlock()
							}
							if tb.id == capSubTabMarketplaces && !p.skills.marketSearched && !p.skills.marketSearching {
								q := firstNonEmpty(p.skills.marketQuery, "agent")
								p.searchMarketAsync(q, svc)
							}
							if tb.id == capSubTabMCPGateway && !p.skills.gatewayLoaded {
								p.loadGatewayStateAsync(svc)
							}
						}
					}
				})

				ui.Box(c).Grow(1)

				// Single top-level Agent 视点 filter pills (.cap-agent-view-pills)
				ui.Row(c).Key("cap-agent-view-pills").Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "Agent 视点:").FontSize(11.5).FontWeight(600).TextColor(pal.Muted).NoWrap()
					pills := make([]api.CapabilitySkillAgent, 0, len(agents)+1)
					pills = append(pills, api.CapabilitySkillAgent{ID: "all", Label: "全部 Agent"})
					for _, ag := range agents {
						pills = append(pills, api.CapabilitySkillAgent{ID: ag.ID, Label: shortAgentLabel(ag.ID, ag.Label)})
					}
					for _, ag := range pills {
						ag := ag
						active := strings.EqualFold(p.skills.selectedAgent, ag.ID)
						pill := ui.ButtonBase(c.Key("cap-agent-pill-" + ag.ID)).
							Height(25).
							Padding(0, 10).
							Radius(99).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("Agent 视点 " + ag.Label).
							Shrink(0)
						fg := pal.Muted
						if active {
							pill.Background(st.keyBg).
								Border(1, cp.orange).
								Shadow(0, 1, 2, 0, st.keyShadow)
							fg = pal.Ink
						} else {
							pill.Background(cp.surface).Border(1, cp.border)
							if pill.Hovered() {
								pill.BorderColor(pal.BorderStrong)
								fg = pal.Ink
							}
						}
						pill.Children(func() {
							t := ui.Text(c, ag.Label).FontSize(11.5).TextColor(fg).NoWrap()
							if active {
								t.FontWeight(650)
							} else {
								t.FontWeight(550)
							}
						})
						if pill.Clicked() {
							p.skills.selectedAgent = ag.ID
							if ag.ID != "all" && p.skills.installFilter == "partial" {
								p.skills.installFilter = "all"
							}
						}
					}
				})
			})
	})
}

// --- TAB 1: 技能三栏工作台 (Skills 3-Column Master-Detail Workbench) ---

func (p *Page) renderCapSkillsWorkbench(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
	busy bool,
	agents []api.CapabilitySkillAgent,
	totalCount, astrorderCount, proprietaryCount, communityCount int,
	scopedCount, installedCount, partialCount, uninstalledCount int,
	filteredSkills []api.CapabilitySkill,
	activeSkill *api.CapabilitySkill,
	checkedSkills []api.CapabilitySkill,
	needsInstall func(api.CapabilitySkill) bool,
) {
	activeAgentLabel := "全部 Agent"
	if p.skills.selectedAgent != "all" {
		activeAgentLabel = shortAgentLabel(p.skills.selectedAgent, p.skills.selectedAgent)
	}

	ui.Row(c).
		Key("cap-skills-3col").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			// Column 1: Left Filter Rail (196px)
			p.renderCapFilterRail(
				c, pal, st, cp, activeAgentLabel,
				totalCount, astrorderCount, proprietaryCount, communityCount,
				scopedCount, installedCount, partialCount, uninstalledCount,
			)

			// Column 2: Middle Scannable Skill Cards Pane (408px)
			p.renderCapSkillListPane(
				c, pal, st, cp, svc, busy, agents, activeAgentLabel,
				filteredSkills, activeSkill, checkedSkills, needsInstall,
			)

			// Column 3: Right Deep Inspector Pane (flex 1)
			p.renderCapSkillInspector(c, pal, st, cp, svc, busy, agents, activeSkill)
		})
}

func (p *Page) renderCapFilterRail(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	activeAgentLabel string,
	totalCount, astrorderCount, proprietaryCount, communityCount int,
	scopedCount, installedCount, partialCount, uninstalledCount int,
) {
	renderFilterBtn := func(key, label string, count int, active bool, dotCol *ui.Color, iconName string, iconCol ui.Color, cntBg, cntFg, cntBdr ui.Color, onClick func()) {
		btn := ui.ButtonBase(c.Key(key)).
			FillWidth().
			Height(32).
			Padding(0, 10).
			Gap(6).
			Radius(8).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(label)
		fg := pal.Muted
		if active {
			btn.Background(st.keyBg).
				BorderWidth(1, 1, 2, 1).
				BorderColor(st.keyBorder).
				InsetShadow(0, 1, 0, 0, st.keyHighlight).
				Shadow(0, 1, 2, 0, st.keyShadow)
			fg = pal.Ink
		} else if btn.Hovered() {
			btn.Background(cp.surface).Border(1, cp.border)
			fg = pal.Ink
		} else {
			btn.Border(1, ui.Transparent)
		}
		btn.Children(func() {
			if active {
				ui.Box(c).
					Absolute().
					Left(0).
					Top(6).
					Width(3).
					Height(18).
					Radius(0, 3, 3, 0).
					Background(cp.orange)
			}
			if dotCol != nil {
				theme.StatusDot(c, *dotCol, 7)
			} else if iconName != "" {
				if svg := theme.Icon(iconName); svg != nil {
					col := fg
					if iconCol != (ui.Color{}) {
						col = iconCol
					}
					ui.Icon(c, svg).FontSize(13).TextColor(col).Shrink(0)
				}
			}
			t := ui.Text(c, label).FontSize(12.5).TextColor(fg).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			if active {
				t.FontWeight(650)
			} else {
				t.FontWeight(500)
			}
			capCountBadge(c, cntBg, cntFg, cntBdr, count)
		})
		if btn.Clicked() {
			onClick()
		}
	}

	ui.Column(c).
		Key("capabilities-filter-rail").
		Width(198).
		FillHeight().
		Shrink(0).
		Background(cp.rail).
		BorderWidth(0, 1, 0, 0).
		BorderColor(cp.rim).
		Children(func() {
			ui.Scroll(c.Key("cap-filter-rail-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).FillWidth().Padding(13, 10).Gap(3).Children(func() {
						ui.Text(c, "安装状态 · "+activeAgentLabel).
							Font("monospace").
							FontSize(10).
							FontWeight(700).
							TextColor(pal.Subtle).
							Padding(0, 6, 4, 6).
							SingleLine().
							Ellipsis("…")

						renderFilterBtn("cap-flt-all", "全部状态", scopedCount, p.skills.installFilter == "all",
							nil, "", ui.Color{}, cp.elevated, pal.Muted, cp.border, func() {
								p.skills.installFilter = "all"
							})
						green := cp.green
						renderFilterBtn("cap-flt-installed", "已安装", installedCount, p.skills.installFilter == "installed",
							&green, "", ui.Color{}, cp.greenBg, cp.green, cp.greenBdr, func() {
								p.skills.installFilter = "installed"
							})
						if p.skills.selectedAgent == "all" && partialCount > 0 {
							orange := cp.orange
							renderFilterBtn("cap-flt-partial", "待补齐", partialCount, p.skills.installFilter == "partial",
								&orange, "", ui.Color{}, cp.orangeBg, cp.orange, cp.orangeBdr, func() {
									p.skills.installFilter = "partial"
								})
						}
						amber := cp.amber
						renderFilterBtn("cap-flt-uninstalled", "未安装", uninstalledCount, p.skills.installFilter == "uninstalled",
							&amber, "", ui.Color{}, cp.amberBg, cp.amber, cp.amberBdr, func() {
								p.skills.installFilter = "uninstalled"
							})

						ui.Box(c).FillWidth().Height(1).Margin(10, 4, 8, 4).Background(cp.border)

						ui.Text(c, "能力来源").
							Font("monospace").
							FontSize(10).
							FontWeight(700).
							TextColor(pal.Subtle).
							Padding(0, 6, 4, 6)

						renderFilterBtn("cap-cat-all", "全部技能", totalCount, p.skills.skillCategory == "all",
							nil, "", ui.Color{}, cp.elevated, pal.Muted, cp.border, func() {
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
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
	busy bool,
	agents []api.CapabilitySkillAgent,
	activeAgentLabel string,
	filteredSkills []api.CapabilitySkill,
	activeSkill *api.CapabilitySkill,
	checkedSkills []api.CapabilitySkill,
	needsInstall func(api.CapabilitySkill) bool,
) {
	ui.Column(c).
		Key("capabilities-list-pane").
		Width(408).
		FillHeight().
		Shrink(0).
		Background(cp.bg).
		BorderWidth(0, 1, 0, 0).
		BorderColor(cp.border).
		Children(func() {
			// Sticky toolbar (.cap-list-toolbar)
			ui.Column(c).
				Key("cap-list-toolbar").
				FillWidth().
				Padding(10, 12).
				Gap(7).
				Background(cp.surface).
				BorderWidth(0, 0, 1, 0).
				BorderColor(cp.border).
				Shrink(0).
				Children(func() {
					// Search input
					well := ui.Row(c).
						FillWidth().
						Height(30).
						Padding(0, 9).
						Gap(6).
						AlignItems(ui.Center).
						Radius(8).
						Background(st.inputBg).
						Border(1, pal.BorderStrong)
					well.InsetShadow(0, 1, 2, 0, st.wellShadow)
					well.Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(c, svg).FontSize(13).TextColor(pal.Muted).Shrink(0)
						}
						ui.TextInputBase(c.Key("cap-skill-search-in"), &p.skills.skillSearch).
							Grow(1).
							MinWidth(0).
							Placeholder(fmt.Sprintf("在 %d 个技能中检索名称或描述...", len(filteredSkills))).
							Label("搜索技能").
							FontSize(12).
							TextColor(pal.Ink).
							PlaceholderColor(pal.Subtle)
						if p.skills.skillSearch != "" {
							if capMiniActionBtn(c, pal, st, "cap-skill-search-clr", "x", "", "清空技能搜索", pal.Muted, false) {
								p.skills.skillSearch = ""
							}
						}
					})

					// Selection helpers (.cap-select-bar)
					anyNeedsInstall := false
					for _, sk := range filteredSkills {
						if needsInstall(sk) {
							anyNeedsInstall = true
							break
						}
					}
					ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
						if capMiniActionBtn(c, pal, st, "cap-sel-all", "check-circle", fmt.Sprintf("全选当前 (%d)", len(filteredSkills)), "全选当前", pal.Muted, len(filteredSkills) == 0) {
							for _, sk := range filteredSkills {
								p.skills.checkedSkillKeys[getSkillKey(sk)] = true
							}
						}
						if capMiniActionBtn(c, pal, st, "cap-sel-missing", "", "只选未安装", "只选未安装", pal.Muted, !anyNeedsInstall) {
							p.skills.checkedSkillKeys = make(map[string]bool)
							for _, sk := range filteredSkills {
								if needsInstall(sk) {
									p.skills.checkedSkillKeys[getSkillKey(sk)] = true
								}
							}
						}
						ui.Box(c).Grow(1)
						if len(checkedSkills) > 0 {
							if capMiniActionBtn(c, pal, st, "cap-sel-clear", "", "清空已选", "清空已选", pal.Muted, false) {
								p.skills.checkedSkillKeys = make(map[string]bool)
							}
						}
					})

					// Batch Dispatch Bar (.cap-batch-bar) when >= 1 item checked
					if len(checkedSkills) > 0 {
						ui.Row(c).
							Key("cap-batch-bar").
							FillWidth().
							Padding(7, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Background(cp.orangeBg).
							Border(1, cp.orangeBdr).
							Children(func() {
								ui.Text(c, fmt.Sprintf("已勾选 %d 个技能", len(checkedSkills))).
									FontSize(12).
									FontWeight(650).
									TextColor(pal.Ink).
									Grow(1).
									MinWidth(0)
								if braunButton(c, pal, "cap-batch-dispatch-btn", btnAccent, "send", fmt.Sprintf("批量分发 (%d)", len(checkedSkills)), busy || len(agents) == 0).Clicked() {
									p.openSkillDispatchModal(checkedSkills, false, agents)
								}
							})
					}
				})

			// Scrollable compact cards list
			ui.Scroll(c.Key("cap-skills-list-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).FillWidth().Padding(8, 10, 14, 10).Gap(6).Children(func() {
						if len(filteredSkills) == 0 {
							ui.Column(c).FillWidth().Padding(40, 16).Center().Gap(6).Children(func() {
								ui.Text(c, "无匹配的技能资产").FontSize(13).TextColor(pal.Subtle)
								if p.skills.skillSearch != "" || p.skills.installFilter != "all" || p.skills.skillCategory != "all" {
									if braunButton(c, pal, "cap-skills-reset-flt", btnSecondary, "refresh", "重置筛选条件", false).Clicked() {
										p.skills.skillSearch = ""
										p.skills.installFilter = "all"
										p.skills.skillCategory = "all"
									}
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

							card := ui.Column(c).
								Key(fmt.Sprintf("cap-skill-card-%d-%s", i, sk.Name)).
								FillWidth().
								Padding(10, 12).
								Gap(7).
								Radius(10).
								Background(cardBg)
							if isSelected {
								card.BorderWidth(1, 1, 2, 1).
									BorderColor(cardBdr).
									InsetShadow(0, 1, 0, 0, st.keyHighlight).
									Shadow(0, 1, 2, 0, st.keyShadow)
							} else {
								card.Border(1, cardBdr).Shadow(0, 1, 2, 0, st.cardShadow)
							}
							card.Children(func() {
								if isSelected {
									ui.Box(c).
										Absolute().
										Left(0).
										Top(10).
										Bottom(10).
										Width(3).
										Radius(0, 3, 3, 0).
										Background(cp.orange)
								}

								// Top row: Checkbox + Clickable Title/Desc/Status
								ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
									ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
										if capCheckbox(c, pal, cp, fmt.Sprintf("cap-sk-chk-%d-%s", i, sk.Name), "选择技能 "+displayTitle, isChecked, false) {
											if isChecked {
												delete(p.skills.checkedSkillKeys, key)
											} else {
												p.skills.checkedSkillKeys[key] = true
											}
										}
									})

									bodyBtn := ui.ButtonBase(c.Key(fmt.Sprintf("cap-sk-sel-%d-%s", i, sk.Name))).
										Grow(1).
										MinWidth(0).
										Column().
										Gap(3).
										AlignItems(ui.Stretch).
										Cursor(ui.CursorPointer).
										Label("查看技能 " + displayTitle)
									bodyBtn.Children(func() {
										ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
											ui.Text(c, displayTitle).
												FontSize(13).
												FontWeight(700).
												TextColor(pal.Ink).
												SingleLine().
												Ellipsis("…").
												Grow(1).
												MinWidth(0)

											// Status pill
											ui.Row(c).
												Height(20).
												Padding(0, 7).
												Gap(3).
												Radius(99).
												AlignItems(ui.Center).
												Background(pillBg).
												Border(1, pillBdr).
												Shrink(0).
												Children(func() {
													if showCheck {
														if svg := theme.Icon("check"); svg != nil {
															ui.Icon(c, svg).FontSize(10).TextColor(pillFg).Shrink(0)
														}
													}
													ui.Text(c, pillText).FontSize(10.5).FontWeight(650).TextColor(pillFg).NoWrap()
												})
										})

										if isAstrorderSkill(sk) && displayTitle != sk.Name {
											ui.Text(c, sk.Name).
												Font("monospace").
												FontSize(10.5).
												TextColor(pal.Subtle).
												SingleLine().
												Ellipsis("…")
										}

										desc := firstNonEmpty(sk.Description, "未提供描述")
										ui.Text(c, desc).
											FontSize(11.5).
											LineHeight(1.42).
											TextColor(pal.Muted).
											MaxLines(2).
											Ellipsis("…")
									})
									if bodyBtn.Clicked() {
										p.skills.selectedSkillKey = key
									}
								})

								// Bottom footer: compact Agent installation chips + source label
								ui.Row(c).
									FillWidth().
									Padding(6, 0, 0, 0).
									Gap(6).
									AlignItems(ui.Center).
									BorderWidth(1, 0, 0, 0).
									BorderColor(cp.border).
									Children(func() {
										ui.Row(c).Grow(1).MinWidth(0).Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
											for _, ag := range agents {
												has := installedSet[strings.ToLower(ag.ID)]
												cBg, cFg, cBdr := ui.Transparent, pal.Subtle, cp.border
												prefix := "○ "
												if has {
													cBg, cFg, cBdr = cp.greenBg, cp.green, cp.greenBdr
													prefix = "✓ "
												}
												ui.Row(c).
													Height(18).
													Padding(0, 6).
													Radius(5).
													AlignItems(ui.Center).
													Background(cBg).
													Border(1, cBdr).
													Shrink(0).
													Children(func() {
														ui.Text(c, prefix+shortAgentLabel(ag.ID, ag.Label)).
															FontSize(10).
															FontWeight(600).
															TextColor(cFg).
															NoWrap()
													})
											}
										})
										srcLbl := firstNonEmpty(sk.Source, "本地")
										if isOfficialSkill(sk) {
											srcLbl = "星序官方"
										} else if isPluginSkill(sk) {
											srcLbl = "星序插件"
										}
										ui.Text(c, srcLbl).FontSize(10.5).TextColor(pal.Subtle).NoWrap().Shrink(0)
									})
							})
						}
					})
				})
		})
}

func (p *Page) renderCapSkillInspector(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
	busy bool,
	agents []api.CapabilitySkillAgent,
	activeSkill *api.CapabilitySkill,
) {
	ui.Column(c).
		Key("capabilities-inspector-pane").
		Grow(1).
		MinWidth(0).
		FillHeight().
		Background(cp.surface).
		Children(func() {
			if activeSkill == nil {
				ui.Column(c).Fill().Center().Padding(24).Children(func() {
					ui.Text(c, "请在左侧选择一个技能查看详情与安装状态").FontSize(13).TextColor(pal.Subtle)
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
			ui.Column(c).
				Key("inspector-top-meta").
				FillWidth().
				Padding(15, 20, 13, 20).
				Gap(10).
				Background(cp.cardBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(cp.border).
				Shrink(0).
				Children(func() {
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Start).Wrap().Children(func() {
						ui.Column(c).Grow(1).MinWidth(200).Gap(4).Children(func() {
							ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, getSkillDisplayTitle(sk)).
									FontSize(17).
									FontWeight(700).
									TextColor(pal.Ink)
								srcBadgeText := firstNonEmpty(sk.Source, "本机技能源")
								srcBg, srcFg, srcBdr := cp.elevated, pal.Muted, cp.border
								if isOfficialSkill(sk) {
									srcBadgeText = "星序官方源"
									srcBg, srcFg, srcBdr = cp.accentBg, cp.accent, cp.accent
								} else if isPluginSkill(sk) {
									srcBadgeText = "星序插件源"
									srcBg, srcFg, srcBdr = cp.greenBg, cp.green, cp.greenBdr
								}
								braunPill(c, srcBg, srcFg, srcBdr, nil, srcBadgeText)
							})

							metaLine := "路径: " + firstNonEmpty(sk.Path, "未提供路径")
							if isOfficialSkill(sk) {
								metaLine = "模块标识: " + sk.Name
							} else if isPluginSkill(sk) {
								metaLine = fmt.Sprintf("插件来源: %s · %s", firstNonEmpty(sk.PluginID, "plugin"), sk.Name)
							}
							ui.Text(c, metaLine).
								Font("monospace").
								FontSize(11).
								TextColor(pal.Muted).
								SingleLine().
								TruncateMiddle()
						})

						// Action buttons
						ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
							if len(missingAgents) > 0 {
								if braunButton(c, pal, "cap-insp-dispatch-missing", btnAccent, "send", fmt.Sprintf("分发到未安装 (%d)", len(missingAgents)), busy || len(agents) == 0).Clicked() {
									p.openSkillDispatchModal([]api.CapabilitySkill{sk}, true, agents)
								}
							}
							if braunButton(c, pal, "cap-insp-dispatch-one", btnSecondary, "send", "分发到 Agent", busy || len(agents) == 0).Clicked() {
								p.openSkillDispatchModal([]api.CapabilitySkill{sk}, false, agents)
							}
							if isPluginManagedSource(sk.Source) {
								if braunButton(c, pal, "cap-insp-plugin-link", btnSoft, "puzzle", "插件: "+pluginSourceName(sk.Source), false).Clicked() {
									p.skills.activeSubTab = capSubTabPlugins
								}
							} else if !isAstrorderSkill(sk) {
								if braunButton(c, pal, "cap-insp-uninstall", btnDanger, "trash", "卸载", p.client == nil).Clicked() {
									p.uninstallSkillAsync(p.skills.selectedTarget, sk.Name, svc)
								}
							}
						})
					})

					// Current Node Installation Matrix Strip (.cap-inspector-matrix)
					matrix := ui.Row(c).
						Key("cap-inspector-matrix").
						FillWidth().
						Padding(7, 10).
						Gap(7).
						Wrap().
						AlignItems(ui.Center).
						Radius(8).
						Background(cp.elevated).
						Border(1, cp.border)
					matrix.InsetShadow(0, 1, 2, 0, st.wellShadow)
					matrix.Children(func() {
						ui.Text(c, p.activeTargetName()+" 安装状态:").
							FontSize(11.5).
							FontWeight(650).
							TextColor(pal.Muted).
							NoWrap()
						for _, ag := range agents {
							ok := installedSet[strings.ToLower(ag.ID)]
							cBg, cFg, cBdr := cp.surface, pal.Subtle, cp.border
							txt := "○ 未安装 · " + shortAgentLabel(ag.ID, ag.Label)
							if ok {
								cBg, cFg, cBdr = cp.greenBg, cp.green, cp.greenBdr
								txt = "✓ 已安装 · " + shortAgentLabel(ag.ID, ag.Label)
							}
							ui.Row(c).
								Height(20).
								Padding(0, 7).
								Radius(5).
								AlignItems(ui.Center).
								Background(cBg).
								Border(1, cBdr).
								Shrink(0).
								Children(func() {
									ui.Text(c, txt).FontSize(10.5).FontWeight(600).TextColor(cFg).NoWrap()
								})
						}
					})
				})

			// Inspector Sub-Tabs (.inspector-tabs-header)
			ui.Row(c).
				Key("inspector-tabs-header").
				FillWidth().
				Padding(0, 20).
				Gap(18).
				Background(cp.rail).
				BorderWidth(0, 0, 1, 0).
				BorderColor(cp.border).
				Shrink(0).
				Children(func() {
					renderInspTab := func(id, label string) {
						active := p.skills.inspectorTab == id
						btn := ui.ButtonBase(c.Key("cap-insp-tab-" + id)).
							Padding(9, 2).
							Cursor(ui.CursorPointer).
							Label(label)
						fg := pal.Muted
						bdr := ui.Transparent
						if active {
							fg = pal.Ink
							bdr = cp.orange
						} else if btn.Hovered() {
							fg = pal.Ink
						}
						btn.BorderWidth(0, 0, 2, 0).BorderColor(bdr)
						btn.Children(func() {
							t := ui.Text(c, label).FontSize(12.5).TextColor(fg).NoWrap()
							if active {
								t.FontWeight(650)
							} else {
								t.FontWeight(550)
							}
						})
						if btn.Clicked() {
							p.skills.inspectorTab = id
						}
					}
					renderInspTab("spec", "SKILL.md 规范与定义")
					renderInspTab("install", "安装分布与来源")
				})

			// Scrollable Inspector Body
			ui.Scroll(c.Key("cap-inspector-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).FillWidth().Padding(16, 20, 24, 20).Gap(12).Children(func() {
						if p.skills.inspectorTab == "install" {
							braunCard(c, pal, "cap-insp-agents-card", "节点「"+p.activeTargetName()+"」各 Agent 安装详情", "", nil, func() {
								for _, ag := range agents {
									ag := ag
									ok := installedSet[strings.ToLower(ag.ID)]
									ui.Row(c).
										Key("cap-insp-ag-row-"+ag.ID).
										FillWidth().
										Padding(8, 10).
										Gap(8).
										AlignItems(ui.Center).
										Radius(7).
										Background(cp.elevated).
										Border(1, cp.border).
										Children(func() {
											ui.Text(c, ag.Label).FontSize(12.5).FontWeight(600).TextColor(pal.Ink).Grow(1).MinWidth(0)
											if ok {
												braunPill(c, cp.greenBg, cp.green, cp.greenBdr, nil, "✓ 已安装")
											} else {
												braunPill(c, cp.surface, pal.Subtle, cp.border, nil, "未安装")
												if braunAccessButton(c, pal, "cap-insp-quick-inst-"+ag.ID, btnSoft, "send", "安装", "安装到 "+ag.Label, p.client == nil).Clicked() {
													p.startSingleSkillDirectDispatch(sk, p.skills.selectedTarget, ag.ID, svc)
												}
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
							braunCard(c, pal, "cap-insp-source-card", "来源与路径", "", func() {
								if sk.Scope != "" {
									braunPill(c, cp.elevated, pal.Muted, cp.border, nil, "Scope: "+sk.Scope)
								}
							}, func() {
								ui.Text(c, pathInfo).Font("monospace").FontSize(11.5).LineHeight(1.5).TextColor(pal.Ink)
							})
						} else {
							if strings.TrimSpace(sk.Description) != "" {
								braunCard(c, pal, "cap-insp-desc-card", "技能描述", "", nil, func() {
									ui.Text(c, sk.Description).FontSize(13).LineHeight(1.6).TextColor(pal.Ink)
								})
							}
							braunCard(c, pal, "cap-insp-code-card", "SKILL.md 原文", "", nil, func() {
								rawContent := strings.TrimSpace(sk.Content)
								if rawContent == "" {
									rawContent = "当前来源未提供 SKILL.md 原文。"
								}
								well := ui.Box(c).
									FillWidth().
									Padding(12, 14).
									Radius(8).
									Background(cp.codeBg).
									Border(1, cp.border)
								well.InsetShadow(0, 1, 3, 0, st.wellShadow)
								well.Children(func() {
									ui.Text(c, rawContent).
										Font("monospace").
										FontSize(11.5).
										LineHeight(1.6).
										TextColor(pal.Ink)
								})
							})
						}
					})
				})
		})
}

// --- TAB 2: MCP 服务器控制台 ---

func (p *Page) renderCapMCPTab(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
	servers []api.CapabilityMCPServer,
) {
	ui.Scroll(c.Key("cap-mcp-scroll")).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			ui.Column(c).FillWidth().Padding(18, 22, 28, 22).Gap(14).Children(func() {
				// Header + search bar
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Column(c).Grow(1).MinWidth(220).Gap(2).Children(func() {
						ui.Text(c, "MCP 服务器管理").FontSize(15).FontWeight(700).TextColor(pal.Ink)
						ui.Text(c, fmt.Sprintf("在 [%s] 上注册的协议服务器。", p.activeTargetName())).FontSize(12).TextColor(pal.Muted)
					})
					well := ui.Row(c).
						Width(230).
						Height(30).
						Padding(0, 9).
						Gap(6).
						AlignItems(ui.Center).
						Radius(8).
						Background(st.inputBg).
						Border(1, pal.BorderStrong)
					well.InsetShadow(0, 1, 2, 0, st.wellShadow)
					well.Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(c, svg).FontSize(12.5).TextColor(pal.Muted).Shrink(0)
						}
						ui.TextInputBase(c.Key("cap-mcp-search-in"), &p.skills.mcpSearch).
							Grow(1).
							MinWidth(0).
							Placeholder("筛选 MCP 名称或端点...").
							Label("搜索 MCP").
							FontSize(12).
							TextColor(pal.Ink).
							PlaceholderColor(pal.Subtle)
					})
				})

				if len(servers) == 0 {
					braunCard(c, pal, "cap-mcp-empty", "当前节点下暂无匹配的 MCP 服务器配置", "可点击右上角「新建 MCP」写入 Agent 配置文件。", nil, nil)
					return
				}

				capCardGrid(c, "cap-mcp-grid", 2, len(servers), 12, func(idx int) {
					srv := servers[idx]
					key := mcpServerKey(srv.Agent, srv.Name)
					pluginManaged := isPluginManagedSource(srv.Source)
					ping := p.skills.mcpPingMap[key]
					agBg, agFg, agBdr := agentToneColors(pal, cp, srv.Agent)

					card := ui.Column(c).
						Key(fmt.Sprintf("cap-mcp-card-%d-%s", idx, key)).
						FillWidth().
						Grow(1).
						Padding(14, 16).
						Gap(10).
						Radius(11).
						Background(cp.cardBg).
						Border(1, cp.border)
					card.InsetShadow(0, 1, 0, 0, st.keyHighlight).Shadow(0, 1, 2, 0, st.cardShadow)
					card.Children(func() {
						// Top row: Name + Agent badge | Switch + Edit/Dispatch/Delete
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
								ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
									if svg := theme.Icon("layers"); svg != nil {
										ui.Icon(c, svg).FontSize(14).TextColor(pal.Muted).Shrink(0)
									}
									ui.Text(c, srv.Name).FontSize(13.5).FontWeight(700).TextColor(pal.Ink)
									braunPill(c, agBg, agFg, agBdr, nil, shortAgentLabel(srv.Agent, srv.Agent))
								})
								ui.Row(c).Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
									trBg, trFg := pal.BlueSoft, pal.Blue
									if strings.EqualFold(srv.Transport, "stdio") {
										trBg, trFg = cp.accentBg, cp.accent
									}
									braunPill(c, trBg, trFg, trFg, nil, strings.ToUpper(firstNonEmpty(srv.Transport, "stdio")))
									if srv.Enabled {
										g := cp.green
										braunPill(c, cp.greenBg, cp.green, cp.greenBdr, &g, "已启用")
									} else {
										braunPill(c, cp.elevated, pal.Muted, cp.border, nil, "已停用")
									}
									if pluginManaged {
										braunPill(c, cp.orangeBg, cp.orange, cp.orangeBdr, nil, "插件: "+pluginSourceName(srv.Source))
									}
									if strings.Contains(srv.URL, "/mcp/") {
										braunPill(c, cp.accentBg, cp.accent, cp.accent, nil, "走星序网关")
									}
								})
							})

							ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
								if braunSwitch(c, pal, "cap-mcp-sw-"+key, "切换 MCP 服务 "+srv.Name, srv.Enabled, pluginManaged || p.client == nil) {
									p.toggleMCPAsync(srv, !srv.Enabled, svc)
								}
								if !pluginManaged {
									if capMiniActionBtn(c, pal, st, "cap-mcp-edit-"+key, "edit", "", "编辑 MCP "+srv.Name, pal.Muted, false) {
										p.openEditMCPModal(srv)
									}
									if capMiniActionBtn(c, pal, st, "cap-mcp-disp-"+key, "send", "", "分发 MCP "+srv.Name, cp.accent, false) {
										p.openSingleDispatchModal("mcp", srv.Name, srv.Agent, srv.Name, nil)
									}
									if capMiniActionBtn(c, pal, st, "cap-mcp-del-"+key, "trash", "", "删除 MCP "+srv.Name, cp.red, p.client == nil) {
										p.deleteMCPAsync(srv, svc)
									}
								}
							})
						})

						// Endpoint URL or CLI
						endpoint := "URL: " + srv.URL
						if srv.URL == "" {
							endpoint = "CLI: " + strings.TrimSpace(srv.Command+" "+strings.Join(srv.Args, " "))
						}
						ui.Box(c).
							FillWidth().
							Padding(7, 9).
							Radius(7).
							Background(cp.elevated).
							Border(1, cp.border).
							Children(func() {
								ui.Text(c, endpoint).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().TruncateMiddle()
							})

						// Tools list if present
						if len(srv.Tools) > 0 {
							ui.Column(c).FillWidth().Gap(4).Padding(6, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(cp.border).Children(func() {
								ui.Text(c, fmt.Sprintf("已暴露工具 (%d):", len(srv.Tools))).FontSize(11).TextColor(pal.Muted)
								ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
									limit := len(srv.Tools)
									if limit > 8 {
										limit = 8
									}
									for _, tool := range srv.Tools[:limit] {
										braunPill(c, cp.accentBg, cp.accent, ui.Color{}, nil, tool)
									}
									if len(srv.Tools) > limit {
										braunPill(c, cp.elevated, pal.Muted, cp.border, nil, fmt.Sprintf("+%d", len(srv.Tools)-limit))
									}
								})
							})
						}

						ui.Box(c).Grow(1)

						// Card footer: Ping status + Import to Gateway + Ping button
						ui.Row(c).
							FillWidth().
							Padding(8, 0, 0, 0).
							Gap(6).
							AlignItems(ui.Center).
							BorderWidth(1, 0, 0, 0).
							BorderColor(cp.border).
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
								ui.Text(c, statusTxt).FontSize(11.5).TextColor(statusCol).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")

								if !pluginManaged && srv.URL != "" && !strings.Contains(srv.URL, "/mcp/") {
									if capMiniActionBtn(c, pal, st, "cap-mcp-gw-imp-"+key, "network", "纳管到网关", "纳管到网关 "+srv.Name, cp.accent, false) {
										p.openGatewayImportModal(&srv)
										p.skills.activeSubTab = capSubTabMCPGateway
									}
								}
								if capMiniActionBtn(c, pal, st, "cap-mcp-ping-"+key, "activity", "探活测试", "探活测试 "+srv.Name, cp.green, ping.Loading || p.client == nil) {
									p.pingMCPAsync(srv, svc)
								}
							})
					})
				})
			})
		})
}

// --- TAB 3: 星序 MCP 网关 (1:1 MCPGatewayPanel.tsx) ---

func (p *Page) renderCapMCPGatewayTab(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
) {
	netInfo := p.skills.gateway.Network
	localBase := firstNonEmpty(netInfo.LocalBaseURL, "http://127.0.0.1:30001")
	effectiveBase := firstNonEmpty(netInfo.EffectiveLAN, localBase)
	services := p.skills.gateway.Services
	logs := p.skills.gateway.Logs

	ui.Scroll(c.Key("cap-gw-scroll")).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			ui.Column(c).FillWidth().Padding(18, 22, 28, 22).Gap(14).Children(func() {
				// Top Gateway Info & Network Reachability Banner Card
				banner := ui.Column(c).
					Key("cap-gw-banner").
					FillWidth().
					Padding(15, 18).
					Gap(10).
					Radius(12).
					Background(cp.cardBg).
					Border(1, cp.border)
				banner.InsetShadow(0, 1, 0, 0, st.keyHighlight).Shadow(0, 1, 2, 0, st.cardShadow)
				banner.Children(func() {
					ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Wrap().Children(func() {
						ui.Column(c).Grow(1).MinWidth(280).Gap(5).Children(func() {
							ui.Row(c).Wrap().Gap(7).AlignItems(ui.Center).Children(func() {
								if svg := theme.Icon("network"); svg != nil {
									ui.Icon(c, svg).FontSize(16).TextColor(cp.accent).Shrink(0)
								}
								ui.Text(c, "星序 MCP 网关").FontSize(15).FontWeight(700).TextColor(pal.Ink)
								braunPill(c, cp.accentBg, cp.accent, cp.accent, nil, "统一代理 · 多账号 Key 热切")
								if netInfo.LANAccessible {
									g := cp.green
									braunPill(c, cp.greenBg, cp.green, cp.greenBdr, &g, "局域网可达")
								} else {
									a := cp.amber
									braunPill(c, cp.amberBg, cp.amber, cp.amberBdr, &a, "仅本机监听")
								}
							})
							ui.Text(c, "各机器 Agent 只需一次性指向星序网关地址，上游真实 API Key 加密托管在星序内；换号或轮换 Key 时在此一键切换，所有机器下一次调用立即生效。").
								FontSize(12).LineHeight(1.5).TextColor(pal.Muted)
						})

						ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
							if braunButton(c, pal, "cap-gw-logs-btn", btnSecondary, "tasks", fmt.Sprintf("调用日志 (%d)", len(logs)), false).Clicked() {
								p.skills.gwLogsOpen = true
							}
							if braunButton(c, pal, "cap-gw-import-btn", btnSoft, "download", "从现有 Agent 导入", false).Clicked() {
								p.openGatewayImportModal(nil)
							}
							if braunButton(c, pal, "cap-gw-create-btn", btnAccent, "plus", "新建网关 MCP", false).Clicked() {
								p.openGatewayCreateModal()
							}
						})
					})

					// Gateway URLs + Copy + Custom Base URL Editor
					ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Center).Padding(8, 10).Radius(8).Background(cp.elevated).Border(1, cp.border).Children(func() {
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "本机入口:").FontSize(11.5).TextColor(pal.Muted)
							ui.Text(c, localBase+"/mcp/<slug>").Font("monospace").FontSize(11.5).FontWeight(600).TextColor(pal.Ink)
							if capMiniActionBtn(c, pal, st, "cap-gw-copy-local", "copy", "", "复制本机网关入口", pal.Muted, false) {
								svc.WriteClipboard(localBase + "/mcp/")
								p.setTabStatus(state.SettingsTabSkills, "", "已复制本机网关入口地址")
							}
						})
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "跨机入口:").FontSize(11.5).TextColor(pal.Muted)
							ui.Text(c, effectiveBase+"/mcp/<slug>").Font("monospace").FontSize(11.5).FontWeight(600).TextColor(pal.Ink)
							if capMiniActionBtn(c, pal, st, "cap-gw-copy-lan", "copy", "", "复制跨机网关入口", pal.Muted, false) {
								svc.WriteClipboard(effectiveBase + "/mcp/")
								p.setTabStatus(state.SettingsTabSkills, "", "已复制跨机网关入口地址")
							}
						})
						if !p.skills.gwEditingBase {
							if capMiniActionBtn(c, pal, st, "cap-gw-edit-base-btn", "edit", "自定义跨机基地址", "自定义跨机基地址", pal.Muted, false) {
								p.skills.gwEditingBase = true
							}
						} else {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Box(c).Width(220).Children(func() {
									braunFieldInput(c, pal, "cap-gw-base-in", "", "http://192.168.1.50:30001", &p.skills.gwCustomBaseDraft, false)
								})
								if braunButton(c, pal, "cap-gw-base-save", btnPrimary, "check", "保存", p.client == nil).Clicked() {
									base := strings.TrimSpace(p.skills.gwCustomBaseDraft)
									p.skills.gwEditingBase = false
									p.saveGatewayBaseAsync(base, svc)
								}
								if braunButton(c, pal, "cap-gw-base-cancel", btnSecondary, "", "取消", false).Clicked() {
									p.skills.gwEditingBase = false
								}
							})
						}
					})

					if !netInfo.LANAccessible && netInfo.ListenAddr != "" {
						braunBanner(c, pal, "cap-gw-lan-warn", "warn",
							fmt.Sprintf("当前星序仅监听 %s：本机与 WSL Agent 可直接访问；如需远端 SSH 机器直连，请在「设置 → 网络」开启局域网监听。", netInfo.ListenAddr))
					}
				})

				// Managed Services List
				if len(services) == 0 {
					braunCard(c, pal, "cap-gw-empty", "尚未纳管任何 MCP 网关服务",
						fmt.Sprintf("你可以直接从「%s」现有的 HTTP MCP 一键导入，或手动新建网关服务并添加多个账号 Key 档案。", p.activeTargetName()),
						nil, func() {
							ui.Row(c).Gap(8).Children(func() {
								if braunButton(c, pal, "cap-gw-empty-imp", btnSoft, "download", "从现有 Agent 一键导入", false).Clicked() {
									p.openGatewayImportModal(nil)
								}
								if braunButton(c, pal, "cap-gw-empty-new", btnAccent, "plus", "新建网关 MCP", false).Clicked() {
									p.openGatewayCreateModal()
								}
							})
						})
					return
				}

				for sIdx, srv := range services {
					srv := srv
					gatewayURL := strings.TrimRight(effectiveBase, "/") + "/mcp/" + srv.Slug
					activeProbe := p.skills.gwProbeMap[srv.ID+":active"]

					card := ui.Column(c).
						Key(fmt.Sprintf("cap-gw-srv-%d-%s", sIdx, srv.ID)).
						FillWidth().
						Padding(15, 18).
						Gap(11).
						Radius(12).
						Background(cp.cardBg).
						Border(1, cp.border)
					card.InsetShadow(0, 1, 0, 0, st.keyHighlight).Shadow(0, 1, 2, 0, st.cardShadow)
					card.Children(func() {
						// Service Header
						ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Start).Wrap().Children(func() {
							ui.Column(c).Grow(1).MinWidth(240).Gap(4).Children(func() {
								ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
									if svg := theme.Icon("network"); svg != nil {
										ui.Icon(c, svg).FontSize(15).TextColor(cp.accent).Shrink(0)
									}
									ui.Text(c, firstNonEmpty(srv.DisplayName, srv.Slug)).FontSize(14).FontWeight(700).TextColor(pal.Ink)
									braunPill(c, cp.elevated, pal.Ink, cp.border, nil, "/mcp/"+srv.Slug)
									if srv.ManagedByPlugin != "" {
										braunPill(c, pal.VioletSoft, pal.Violet, pal.Border, nil, "插件托管 · "+srv.ManagedByPlugin)
									}
									if srv.Enabled {
										g := cp.green
										braunPill(c, cp.greenBg, cp.green, cp.greenBdr, &g, "运行中")
									} else {
										braunPill(c, cp.elevated, pal.Muted, cp.border, nil, "已停用")
									}
									if srv.AutoFailover {
										braunPill(c, cp.orangeBg, cp.orange, cp.orangeBdr, nil, "401/429 自动切号")
									}
									if srv.TotalCalls > 0 {
										meta := fmt.Sprintf("%d 次调用", srv.TotalCalls)
										if srv.LastLatencyMS > 0 {
											meta += fmt.Sprintf(" · %dms", srv.LastLatencyMS)
										}
										braunPill(c, cp.elevated, pal.Muted, cp.border, nil, meta)
									}
								})
								if srv.Description != "" {
									ui.Text(c, srv.Description).FontSize(12).TextColor(pal.Muted)
								}
							})

							ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
								ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
									ui.Text(c, "自动切号").FontSize(11.5).TextColor(pal.Muted).NoWrap()
									if braunSwitch(c, pal, "cap-gw-fo-"+srv.ID, "自动切号 "+srv.Slug, srv.AutoFailover, p.client == nil) {
										next := !srv.AutoFailover
										p.patchGatewayServiceAsync(srv.ID, api.MCPGatewayUpdateRequest{AutoFailover: &next}, svc)
									}
								})
								if braunSwitch(c, pal, "cap-gw-en-"+srv.ID, "启停网关服务 "+srv.DisplayName, srv.Enabled, p.client == nil) {
									next := !srv.Enabled
									p.patchGatewayServiceAsync(srv.ID, api.MCPGatewayUpdateRequest{Enabled: &next}, svc)
								}
								if capMiniActionBtn(c, pal, st, "cap-gw-edit-"+srv.ID, "edit", "", "编辑网关服务 "+srv.DisplayName, pal.Muted, false) {
									p.openGatewayEditModal(srv, false)
								}
								if capMiniActionBtn(c, pal, st, "cap-gw-del-"+srv.ID, "trash", "", "删除网关服务 "+srv.DisplayName, cp.red, p.client == nil) {
									p.deleteGatewayServiceAsync(srv.ID, srv.DisplayName, svc)
								}
							})
						})

						// Endpoints Summary Strip
						ui.Row(c).FillWidth().Wrap().Gap(12).AlignItems(ui.Center).Padding(7, 10).Radius(8).Background(cp.elevated).Border(1, cp.border).Children(func() {
							ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "网关地址:").FontSize(11.5).FontWeight(650).TextColor(pal.Muted)
								ui.Text(c, gatewayURL).Font("monospace").FontSize(11.5).TextColor(pal.Ink)
								if capMiniActionBtn(c, pal, st, "cap-gw-copy-url-"+srv.ID, "copy", "", "复制网关地址 "+srv.Slug, pal.Muted, false) {
									svc.WriteClipboard(gatewayURL)
									p.setTabStatus(state.SettingsTabSkills, "", "已复制网关地址："+gatewayURL)
								}
							})
							ui.Text(c, "上游: "+srv.UpstreamURL).Font("monospace").FontSize(11.5).TextColor(pal.Muted).SingleLine().TruncateMiddle()
							ui.Text(c, "Token: "+firstNonEmpty(srv.GatewayTokenMasked, "—")).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
						})

						// Multi-Account Key Hot-Switcher
						ui.Column(c).FillWidth().Gap(8).Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(cp.border).Children(func() {
							ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
								if svg := theme.Icon("key"); svg != nil {
									ui.Icon(c, svg).FontSize(13).TextColor(pal.Muted).Shrink(0)
								}
								ui.Text(c, fmt.Sprintf("上游账号与 Key 档案 (%d)", len(srv.Accounts))).FontSize(12).FontWeight(700).TextColor(pal.Ink)
								ui.Text(c, "点击切换即刻全网生效，无需改 Agent 配置").FontSize(11.5).TextColor(pal.Muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								if capMiniActionBtn(c, pal, st, "cap-gw-add-acc-"+srv.ID, "plus", "添加账号", "添加账号 "+srv.DisplayName, cp.accent, false) {
									p.openGatewayEditModal(srv, true)
								}
							})

							if len(srv.Accounts) > 0 {
								capCardGrid(c, "cap-gw-accs-"+srv.ID, 2, len(srv.Accounts), 8, func(aIdx int) {
									acc := srv.Accounts[aIdx]
									isActive := acc.ID == srv.ActiveAccountID
									pState := p.skills.gwProbeMap[srv.ID+":"+acc.ID]
									accBg := cp.surface
									accBdr := cp.border
									if isActive {
										accBg = cp.accentBg
										accBdr = cp.accent
									}
									ui.Column(c).
										Key(fmt.Sprintf("cap-gw-acc-%s-%s", srv.ID, acc.ID)).
										FillWidth().
										Grow(1).
										Padding(9, 11).
										Gap(6).
										Radius(9).
										Background(accBg).
										Border(1, accBdr).
										Children(func() {
											ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Start).Children(func() {
												ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
													ui.Row(c).Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
														ui.Text(c, acc.Name).FontSize(12).FontWeight(700).TextColor(pal.Ink)
														if isActive {
															braunPill(c, cp.orange, ui.Hex("#FFFFFF"), cp.orange, nil, "当前生效")
														}
														if !acc.Enabled {
															braunPill(c, cp.elevated, pal.Muted, cp.border, nil, "停用")
														}
													})
													ui.Text(c, firstNonEmpty(acc.MaskedPreview, "未配置密钥")).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
													if acc.Note != "" {
														ui.Text(c, acc.Note).FontSize(11).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
													}
												})
												if !isActive && acc.Enabled {
													if braunAccessButton(c, pal, "cap-gw-sw-acc-"+srv.ID+"-"+acc.ID, btnSoft, "refresh", "切换", "切换到账号 "+acc.Name, p.client == nil).Clicked() {
														p.switchGatewayAccountAsync(srv.ID, acc.ID, srv.DisplayName, acc.Name, svc)
													}
												}
											})

											ui.Row(c).FillWidth().Padding(5, 0, 0, 0).Gap(6).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(cp.border).Children(func() {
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
												ui.Text(c, txt).FontSize(11).TextColor(col).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
												if capMiniActionBtn(c, pal, st, "cap-gw-probe-acc-"+srv.ID+"-"+acc.ID, "", "测试", "测试账号 "+acc.Name, cp.green, pState.Loading || p.client == nil) {
													p.probeGatewayAsync(srv.ID, acc.ID, svc)
												}
											})
										})
								})
							}
						})

						// Service Card Action Footer
						ui.Row(c).
							FillWidth().
							Padding(10, 0, 0, 0).
							Gap(8).
							AlignItems(ui.Center).
							Wrap().
							BorderWidth(1, 0, 0, 0).
							BorderColor(cp.border).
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
								ui.Text(c, footTxt).FontSize(11.5).TextColor(footCol).Grow(1).MinWidth(160).SingleLine().Ellipsis("…")

								ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
									if braunAccessButton(c, pal, "cap-gw-probe-"+srv.ID, btnSoft, "refresh", "连通测试", "连通测试 "+srv.DisplayName, activeProbe.Loading || p.client == nil).Clicked() {
										p.probeGatewayAsync(srv.ID, "", svc)
									}
									if braunAccessButton(c, pal, "cap-gw-snip-"+srv.ID, btnSecondary, "code", "配置片段", "配置片段 "+srv.DisplayName, p.client == nil).Clicked() {
										p.openGatewaySnippetsModal(srv, svc)
									}
									if braunAccessButton(c, pal, "cap-gw-disp-"+srv.ID, btnAccent, "send", "一键下发到 Agent", "一键下发到 Agent "+srv.DisplayName, false).Clicked() {
										p.openGatewayDispatchModal(srv)
									}
								})
							})
					})
				}
			})
		})
}

// --- TAB 4: 复合插件包 (Agent Plugins) ---

func (p *Page) renderCapPluginsTab(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
	plugins []api.CapabilityPlugin,
) {
	ui.Scroll(c.Key("cap-plugins-scroll")).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			ui.Column(c).FillWidth().Padding(18, 22, 28, 22).Gap(14).Children(func() {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Column(c).Grow(1).MinWidth(220).Gap(2).Children(func() {
						ui.Text(c, "复合插件包 (Plugins)").FontSize(15).FontWeight(700).TextColor(pal.Ink)
						ui.Text(c, "管理 Antigravity、Codex、Hermes 与 Grok 的多组件插件包。").FontSize(12).TextColor(pal.Muted)
					})
					if braunButton(c, pal, "cap-plg-install-agy", btnSoft, "plus", "安装 / 导入 Antigravity 插件", false).Clicked() {
						p.skills.pluginInstallMode = "install"
						p.skills.pluginInstallSource = ""
						p.skills.pluginInstallOpen = true
					}
				})

				if len(plugins) == 0 {
					braunCard(c, pal, "cap-plg-empty", "当前节点下暂无匹配的插件包", "可通过上方按钮安装或导入 Antigravity 多组件插件包。", nil, nil)
					return
				}

				capCardGrid(c, "cap-plg-grid", 2, len(plugins), 12, func(idx int) {
					plg := plugins[idx]
					agBg, agFg, agBdr := agentToneColors(pal, cp, plg.Agent)
					version := mapString(plg.Config, "version")
					desc := mapString(plg.Config, "description")
					bundledSkills := mapStringSlice(plg.Config, "skills")
					bundledMCP := mapStringSlice(plg.Config, "mcp_servers")
					hasHooks, _ := mapBool(plg.Config, "has_hooks")

					card := ui.Column(c).
						Key(fmt.Sprintf("cap-plg-card-%d-%s", idx, plg.ID)).
						FillWidth().
						Grow(1).
						Padding(14, 16).
						Gap(9).
						Radius(11).
						Background(cp.cardBg).
						Border(1, cp.border)
					card.InsetShadow(0, 1, 0, 0, st.keyHighlight).Shadow(0, 1, 2, 0, st.cardShadow)
					card.Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
								ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
									if svg := theme.Icon("puzzle"); svg != nil {
										ui.Icon(c, svg).FontSize(14).TextColor(cp.amber).Shrink(0)
									}
									ui.Text(c, plg.Name).FontSize(13.5).FontWeight(700).TextColor(pal.Ink)
									braunPill(c, agBg, agFg, agBdr, nil, shortAgentLabel(plg.Agent, plg.Agent))
									if version != "" {
										braunPill(c, cp.elevated, pal.Muted, cp.border, nil, "v"+version)
									}
								})
								if plg.Marketplace != "" || hasHooks {
									ui.Row(c).Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
										if plg.Marketplace != "" {
											braunPill(c, cp.orangeBg, cp.orange, cp.orangeBdr, nil, "来源: "+plg.Marketplace)
										}
										if hasHooks {
											braunPill(c, cp.greenBg, cp.cyan, cp.greenBdr, nil, "含 Hooks")
										}
									})
								}
							})
							if braunSwitch(c, pal, "cap-plg-sw-"+plg.ID, "切换插件 "+plg.Name, plg.Enabled, p.client == nil) {
								p.toggleAgentPluginAsync(plg, !plg.Enabled, svc)
							}
						})

						if desc != "" {
							ui.Text(c, desc).FontSize(12).LineHeight(1.45).TextColor(pal.Muted).MaxLines(2).Ellipsis("…")
						}
						ui.Text(c, firstNonEmpty(plg.FullName, plg.ID)).Font("monospace").FontSize(11).TextColor(pal.Subtle).SingleLine().Ellipsis("…")

						if len(bundledSkills) > 0 || len(bundledMCP) > 0 {
							ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
								for _, sk := range bundledSkills {
									braunPill(c, cp.accentBg, cp.accent, ui.Color{}, nil, "Skill: "+sk)
								}
								for _, mc := range bundledMCP {
									braunPill(c, cp.greenBg, cp.green, ui.Color{}, nil, "MCP: "+mc)
								}
							})
						}

						ui.Box(c).Grow(1)

						ui.Row(c).
							FillWidth().
							Padding(8, 0, 0, 0).
							Gap(6).
							Justify(ui.End).
							AlignItems(ui.Center).
							BorderWidth(1, 0, 0, 0).
							BorderColor(cp.border).
							Children(func() {
								if capMiniActionBtn(c, pal, st, "cap-plg-disp-"+plg.ID, "send", "跨端分发", "跨端分发插件 "+plg.Name, cp.accent, false) {
									p.openSingleDispatchModal("plugin", firstNonEmpty(plg.FullName, plg.Name, plg.ID), plg.Agent, plg.Name, map[string]any{"agent": plg.Agent})
								}
								if capMiniActionBtn(c, pal, st, "cap-plg-rm-"+plg.ID, "trash", "卸载", "卸载插件 "+plg.Name, cp.red, p.client == nil) {
									p.uninstallAgentPluginAsync(plg, svc)
								}
							})
					})
				})
			})
		})
}

// --- TAB 5: 能力市场与订阅源 ---

func (p *Page) renderCapMarketplacesTab(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
	markets []api.CapabilityMarketplace,
) {
	ui.Scroll(c.Key("cap-market-scroll")).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			ui.Column(c).FillWidth().Padding(16, 22, 28, 22).Gap(14).Children(func() {
				// 1. Collapsible Subscribed Marketplaces Card (.cap-market-sources)
				srcCard := ui.Column(c).
					Key("cap-market-sources").
					FillWidth().
					Radius(10).
					Background(cp.surface).
					Border(1, cp.border)
				srcCard.Shadow(0, 1, 2, 0, st.cardShadow)
				srcCard.Children(func() {
					// Summary header
					hdrBtn := ui.ButtonBase(c.Key("cap-market-sources-toggle")).
						FillWidth().
						Padding(10, 14).
						Gap(8).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("展开或收起能力订阅源")
					if hdrBtn.Hovered() {
						hdrBtn.Background(cp.elevated)
					}
					hdrBtn.Children(func() {
						chName := "chevron-right"
						if p.skills.marketSourcesOpen {
							chName = "chevron-down"
						}
						if svg := theme.Icon(chName); svg != nil {
							ui.Icon(c, svg).FontSize(14).TextColor(pal.Muted).Shrink(0)
						}
						ui.Text(c, "已接入的能力订阅源 (Marketplaces)").FontSize(13).FontWeight(700).TextColor(pal.Ink).NoWrap()
						capCountBadge(c, cp.elevated, pal.Muted, cp.border, len(markets))
						if !p.skills.marketSourcesOpen && len(markets) > 0 {
							names := make([]string, 0, min(4, len(markets)))
							for i := 0; i < len(markets) && i < 4; i++ {
								names = append(names, markets[i].Name)
							}
							preview := strings.Join(names, " · ")
							if len(markets) > 4 {
								preview += fmt.Sprintf(" 等 %d 个", len(markets))
							}
							ui.Text(c, preview).FontSize(12).TextColor(pal.Subtle).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						} else {
							ui.Box(c).Grow(1)
						}
						hint := "展开管理"
						if p.skills.marketSourcesOpen {
							hint = "收起"
						}
						ui.Text(c, hint).FontSize(12).TextColor(pal.Muted).NoWrap().Shrink(0)
					})
					if hdrBtn.Clicked() {
						p.skills.marketSourcesOpen = !p.skills.marketSourcesOpen
					}

					if p.skills.marketSourcesOpen {
						ui.Column(c).
							FillWidth().
							Padding(12, 14, 14, 14).
							Gap(10).
							BorderWidth(1, 0, 0, 0).
							BorderColor(cp.border).
							Children(func() {
								ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c, "管理当前节点已订阅的本地目录、Git 仓库与全网技能源").FontSize(12).TextColor(pal.Muted).Grow(1).MinWidth(0)
									if braunButton(c, pal, "cap-market-add-btn", btnSecondary, "plus", "添加订阅源", false).Clicked() {
										p.openAddMarketModal()
									}
								})

								if len(markets) == 0 {
									ui.Text(c, "当前节点尚未接入能力订阅源").FontSize(12).TextColor(pal.Subtle).Padding(10, 0)
								} else {
									capCardGrid(c, "cap-market-src-grid", 2, len(markets), 10, func(idx int) {
										m := markets[idx]
										ui.Column(c).
											Key(fmt.Sprintf("cap-mkt-src-%d-%s", idx, m.ID)).
											FillWidth().
											Grow(1).
											Padding(10, 12).
											Gap(6).
											Radius(9).
											Background(cp.cardBg).
											Border(1, cp.border).
											Children(func() {
												ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
													ui.Text(c, m.Name).FontSize(12.5).FontWeight(700).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
													if m.Agent != "" && m.Agent != "all" {
														braunPill(c, cp.elevated, pal.Muted, cp.border, nil, m.Agent)
													}
													braunPill(c, cp.orangeBg, cp.orange, cp.orangeBdr, nil, firstNonEmpty(m.SourceType, "git"))
												})
												ui.Text(c, m.Source).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().TruncateMiddle()
												if m.LastUpdated != "" {
													ui.Text(c, "最近同步: "+m.LastUpdated).FontSize(10.5).TextColor(pal.Subtle)
												}
												ui.Row(c).FillWidth().Gap(6).Justify(ui.End).AlignItems(ui.Center).Children(func() {
													if capMiniActionBtn(c, pal, st, "cap-mkt-pull-"+m.ID, "refresh", "Pull 同步", "同步市场源 "+m.Name, cp.green, p.client == nil) {
														p.pullMarketplaceAsync(m, svc)
													}
													if m.ID != "global::skills.sh" {
														if capMiniActionBtn(c, pal, st, "cap-mkt-del-"+m.ID, "trash", "删除", "删除市场源 "+m.Name, cp.red, p.client == nil) {
															p.deleteMarketplaceAsync(m, svc)
														}
													}
												})
											})
									})
								}
							})
					}
				})

				// 2. Global Market Search Bar + Hot Tags
				ui.Column(c).Key("cap-market-search-section").FillWidth().Gap(8).Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						well := ui.Row(c).
							Grow(1).
							MinWidth(0).
							Height(34).
							Padding(0, 10).
							Gap(6).
							AlignItems(ui.Center).
							Radius(8).
							Background(st.inputBg).
							Border(1, pal.BorderStrong)
						well.InsetShadow(0, 1, 2, 0, st.wellShadow)
						well.Children(func() {
							if svg := theme.Icon("search"); svg != nil {
								ui.Icon(c, svg).FontSize(14).TextColor(pal.Muted).Shrink(0)
							}
							in := ui.TextInputBase(c.Key("cap-market-search-in"), &p.skills.marketQuery).
								Grow(1).
								MinWidth(0).
								Placeholder("搜索全网 Agent 技能与能力扩展（如: react, github, video, docker）...").
								Label("搜索全网市场").
								FontSize(12.5).
								TextColor(pal.Ink).
								PlaceholderColor(pal.Subtle)
							if in.Submitted() {
								p.searchMarketAsync(p.skills.marketQuery, svc)
							}
							if p.skills.marketQuery != "" {
								if capMiniActionBtn(c, pal, st, "cap-mkt-clr", "x", "", "清空搜索关键词", pal.Muted, false) {
									p.skills.marketQuery = ""
								}
							}
						})
						if braunButton(c, pal, "cap-mkt-search-btn", btnAccent, "search", "搜索全网", p.skills.marketSearching || p.client == nil).Clicked() {
							p.searchMarketAsync(p.skills.marketQuery, svc)
						}
					})

					ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "热门推荐:").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
						for _, tag := range marketHotTags {
							tag := tag
							btn := ui.ButtonBase(c.Key("cap-mkt-tag-" + tag)).
								Height(22).
								Padding(0, 8).
								Radius(99).
								AlignItems(ui.Center).
								Background(cp.accentBg).
								Cursor(ui.CursorPointer).
								Label("搜索标签 " + tag)
							btn.Children(func() {
								ui.Text(c, "#"+tag).FontSize(11).FontWeight(600).TextColor(cp.accent).NoWrap()
							})
							if btn.Clicked() {
								p.skills.marketQuery = tag
								p.searchMarketAsync(tag, svc)
							}
						}
						if !p.skills.marketSearching && len(p.skills.marketResults) > 0 {
							ui.Box(c).Grow(1)
							ui.Text(c, fmt.Sprintf("共 %d 项技能", len(p.skills.marketResults))).FontSize(11.5).TextColor(pal.Muted)
						}
					})
				})

				// 3. Market Search Results Grid
				if p.skills.marketSearching {
					ui.Row(c).FillWidth().Center().Padding(32, 0).Gap(8).Children(func() {
						theme.LiveSpinner(c, pal, 16)
						ui.Text(c, "正在检索全网能力市场...").FontSize(13).TextColor(pal.Muted)
					})
				} else if len(p.skills.marketResults) == 0 {
					ui.Box(c).FillWidth().Center().Padding(36, 0).Children(func() {
						ui.Text(c, "输入关键词搜索全球社区技能包").FontSize(13).TextColor(pal.Subtle)
					})
				} else {
					capCardGrid(c, "cap-mkt-results-grid", 2, len(p.skills.marketResults), 10, func(idx int) {
						item := p.skills.marketResults[idx]
						card := ui.Column(c).
							Key(fmt.Sprintf("cap-mkt-res-%d-%s", idx, item.Pkg)).
							FillWidth().
							Grow(1).
							Padding(12, 14).
							Gap(10).
							Radius(10).
							Background(cp.cardBg).
							Border(1, cp.border)
						card.Shadow(0, 1, 2, 0, st.cardShadow)
						card.Children(func() {
							ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
								ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, firstNonEmpty(item.Name, item.Pkg)).FontSize(13).FontWeight(700).TextColor(pal.Ink).SingleLine().Ellipsis("…")
									ui.Text(c, item.Repo).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
								})
								if item.Installs != "" {
									braunPill(c, cp.elevated, pal.Muted, cp.border, nil, item.Installs)
								}
							})
							ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
								if item.URL != "" {
									if capMiniActionBtn(c, pal, st, fmt.Sprintf("cap-mkt-open-%d", idx), "external-link", "查看主页 ↗", "查看主页 "+item.Name, cp.cyan, false) {
										svc.OpenURL(item.URL)
									}
								}
								ui.Box(c).Grow(1)
								if braunAccessButton(c, pal, fmt.Sprintf("cap-mkt-inst-%d", idx), btnSoft, "download", "跨端分发安装", "跨端分发安装 "+item.Name, false).Clicked() {
									p.skills.customPackage = item.Pkg
									p.skills.installTargets = map[string]bool{firstNonEmpty(p.skills.selectedTarget, "local"): true}
									p.skills.installModalOpen = true
								}
							})
						})
					})
				}
			})
		})
}

// --- Live Background Job Strip & Footer Status Bar ---

func (p *Page) renderCapLiveJobBar(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, job api.CapabilityDispatchJob) {
	pct := 0.0
	if job.TotalSteps > 0 {
		pct = float64(job.CompletedSteps) / float64(job.TotalSteps)
	}
	ui.Row(c).
		Key("cap-live-job-bar").
		FillWidth().
		Padding(8, 18).
		Gap(12).
		AlignItems(ui.Center).
		Background(cp.orangeBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(cp.orangeBdr).
		Shrink(0).
		Children(func() {
			theme.StatusDot(c, cp.orange, 7)
			meta := fmt.Sprintf("正在后台分发 %d 项能力", len(job.Items))
			if job.CurrentLabel != "" {
				meta += " · 当前：" + job.CurrentLabel
			}
			ui.Text(c, meta).FontSize(12).FontWeight(650).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			ui.Text(c, fmt.Sprintf("%d / %d", job.CompletedSteps, job.TotalSteps)).Font("monospace").FontSize(11.5).TextColor(pal.Muted).NoWrap()
			ui.Progress(c, pct).Width(130).Height(6).Radius(99).TextColor(cp.orange).Background(cp.trough).Label("后台分发进度")
			if braunButton(c, pal, "cap-live-job-view", btnSoft, "", "查看进度", false).Clicked() {
				p.skills.jobsDrawerOpen = true
			}
		})
}

func (p *Page) renderCapFooterBar(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, agents []api.CapabilitySkillAgent) {
	agentNames := make([]string, 0, len(agents))
	for _, ag := range agents {
		agentNames = append(agentNames, shortAgentLabel(ag.ID, ag.Label))
	}
	ui.Row(c).
		Key("capabilities-footer-bar").
		FillWidth().
		Padding(6, 18).
		Gap(12).
		AlignItems(ui.Center).
		Background(cp.rail).
		BorderWidth(1, 0, 0, 0).
		BorderColor(cp.rim).
		Shrink(0).
		Children(func() {
			ui.Text(c, p.activeTargetName()+" · 分发以目标文件回读核验为准").
				FontSize(11).
				TextColor(pal.Muted).
				Grow(1).
				MinWidth(0).
				SingleLine().
				Ellipsis("…")
			ui.Text(c, strings.Join(agentNames, " · ")).
				Font("monospace").
				FontSize(11).
				TextColor(pal.Subtle).
				NoWrap().
				Shrink(0)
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
}

func (p *Page) openGatewaySnippetsModal(srv api.MCPGatewayService, svc ui.Services) {
	p.skills.gwSnippetSvcID = srv.ID
	p.skills.gwSnippetInfo = nil
	p.skills.gwSnippetURLMode = "lan"
	p.skills.gwSnippetTab = "antigravity"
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
		svc.Invalidate()
	}()
}

// --- Async Mutations ---

func (p *Page) startBackgroundDispatchAsync(svc ui.Services) {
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
				p.loadCapabilitySummaryAsync(sourceTarget, svc)
			}
			svc.Invalidate()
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
			p.loadCapabilitySummaryAsync(sourceTarget, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) startSingleSkillDirectDispatch(sk api.CapabilitySkill, targetID, agentID string, svc ui.Services) {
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
				p.loadCapabilitySummaryAsync(sourceTarget, svc)
			}
		}
		svc.Invalidate()
	}()
}

func (p *Page) retryFailedDispatchJobAsync(job api.CapabilityDispatchJob, svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) clearFinishedJobsAsync(svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) installSkillPkgAsync(pkg string, targetIDs []string, svc ui.Services) {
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

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := p.client.InstallCapabilitySkill(ctx, api.SkillInstallRequest{
			TargetIDs:     targetIDs,
			PackageSource: pkg,
		})
		if err != nil {
			p.setTabStatus(state.SettingsTabSkills, "安装技能失败："+err.Error(), "")
			svc.Invalidate()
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
			p.loadCapabilitySummaryAsync(curTarget, svc)
		} else {
			p.setTabStatus(state.SettingsTabSkills, "安装未成功："+strings.Join(errs, "; "), "")
		}
		svc.Invalidate()
	}()
}

func (p *Page) uninstallSkillAsync(targetID, skillName string, svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) saveMCPAsync(svc ui.Services) {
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

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := p.client.UpsertCapabilityMCP(ctx, targetID, agent, server); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "保存 MCP 失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabSkills, "", fmt.Sprintf("MCP 服务 [%s] 已写入 %s 配置", name, agent))
			p.loadCapabilitySummaryAsync(curTarget, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) toggleMCPAsync(srv api.CapabilityMCPServer, enabled bool, svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) deleteMCPAsync(srv api.CapabilityMCPServer, svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) pingMCPAsync(srv api.CapabilityMCPServer, svc ui.Services) {
	if p.client == nil {
		return
	}
	key := mcpServerKey(srv.Agent, srv.Name)
	p.skills.mcpPingMap[key] = mcpPingState{Loading: true}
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
		svc.Invalidate()
	}()
}

func (p *Page) toggleAgentPluginAsync(plg api.CapabilityPlugin, enabled bool, svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) uninstallAgentPluginAsync(plg api.CapabilityPlugin, svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) installOrImportAgyPluginAsync(svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) saveMarketplaceAsync(svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) pullMarketplaceAsync(m api.CapabilityMarketplace, svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) deleteMarketplaceAsync(m api.CapabilityMarketplace, svc ui.Services) {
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
			p.loadCapabilitySummaryAsync(tid, svc)
		}
		svc.Invalidate()
	}()
}

// --- MCP Gateway Async Operations ---

func (p *Page) saveGatewayBaseAsync(baseURL string, svc ui.Services) {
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
			p.loadGatewayStateAsync(svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) saveGatewayServiceAsync(svc ui.Services) {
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
	accounts := make([]api.MCPGatewayAccountInput, 0, len(p.skills.gwFormAccounts))
	for idx, a := range p.skills.gwFormAccounts {
		en := a.Enabled
		hdrs := make(map[string]string)
		for _, kv := range a.Headers {
			k := strings.TrimSpace(kv.Key)
			v := strings.TrimSpace(kv.Value)
			if k != "" && v != "" {
				hdrs[k] = v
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
		})
	}
	editID := p.skills.gwEditingServiceID
	p.skills.gwEditorOpen = false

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
			p.loadGatewayStateAsync(svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) patchGatewayServiceAsync(id string, patch api.MCPGatewayUpdateRequest, svc ui.Services) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := p.client.UpdateMCPGatewayService(ctx, id, patch); err != nil {
			p.setTabStatus(state.SettingsTabSkills, "更新网关服务失败："+err.Error(), "")
		} else {
			p.loadGatewayStateAsync(svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) deleteGatewayServiceAsync(id, displayName string, svc ui.Services) {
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
			p.loadGatewayStateAsync(svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) switchGatewayAccountAsync(serviceID, accountID, serviceName, accountName string, svc ui.Services) {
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
			p.loadGatewayStateAsync(svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) probeGatewayAsync(serviceID, accountID string, svc ui.Services) {
	if p.client == nil {
		return
	}
	key := serviceID + ":" + firstNonEmpty(accountID, "active")
	p.skills.gwProbeMap[key] = gatewayProbeState{Loading: true}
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
		svc.Invalidate()
	}()
}

func (p *Page) rotateGatewayTokenAsync(serviceID string, svc ui.Services) {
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
			p.loadGatewayStateAsync(svc)
		}
		svc.Invalidate()
	}()
}

func (p *Page) dispatchGatewayServiceAsync(svc ui.Services) {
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
		p.loadCapabilitySummaryAsync(curTarget, svc)
		svc.Invalidate()
	}()
}

func (p *Page) importGatewayServiceAsync(svc ui.Services) {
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
			p.loadGatewayStateAsync(svc)
			if res.ReplacedSource {
				p.loadCapabilitySummaryAsync(curTarget, svc)
			}
		}
		svc.Invalidate()
	}()
}

func (p *Page) clearGatewayLogsAsync(svc ui.Services) {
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
			p.loadGatewayStateAsync(svc)
		}
		svc.Invalidate()
	}()
}

// --- Floating Overlays (Modals & Drawers) ---

func (p *Page) renderCapOverlays(
	c *ui.Context,
	pal theme.Palette,
	st settingsTokens,
	cp capColors,
	svc ui.Services,
	agents []api.CapabilitySkillAgent,
) {
	if p.skills.dispatchModalOpen {
		p.renderCapDispatchModal(c, pal, st, cp, svc, agents)
	}
	if p.skills.jobsDrawerOpen {
		p.renderCapJobsDrawer(c, pal, st, cp, svc)
	}
	if p.skills.installModalOpen {
		p.renderCapInstallSkillModal(c, pal, st, cp, svc)
	}
	if p.skills.mcpModalOpen {
		p.renderCapMCPModal(c, pal, st, cp, svc)
	}
	if p.skills.pluginInstallOpen {
		p.renderCapPluginInstallModal(c, pal, st, cp, svc)
	}
	if p.skills.marketModalOpen {
		p.renderCapMarketModal(c, pal, st, cp, svc)
	}
	if p.skills.gwEditorOpen {
		p.renderGatewayEditorModal(c, pal, st, cp, svc)
	}
	if p.skills.gwImportOpen {
		p.renderGatewayImportModal(c, pal, st, cp, svc)
	}
	if p.skills.gwDispatchSvcID != "" {
		p.renderGatewayDispatchModal(c, pal, st, cp, svc)
	}
	if p.skills.gwSnippetSvcID != "" {
		p.renderGatewaySnippetsModal(c, pal, st, cp, svc)
	}
	if p.skills.gwLogsOpen {
		p.renderGatewayLogsDrawer(c, pal, st, cp, svc)
	}
}

func renderCapModalFrame(c *ui.Context, pal theme.Palette, st settingsTokens, key, title string, maxW float32, onClose func(), body func(), footer func()) {
	winW, winH := c.Size()
	w := maxW
	if winW > 0 && winW-48 < w {
		w = winW - 48
	}
	maxH := float32(720)
	if winH > 0 && winH-64 < maxH {
		maxH = winH - 64
	}
	ui.Overlay(c, func() {
		backdrop := ui.Column(c.Key(key + "-backdrop")).
			Fill().
			Center().
			Padding(20).
			Background(pal.OverlayBackdrop)
		backdrop.Children(func() {
			panel := ui.Column(c.Key(key + "-panel")).
				Width(w).
				MaxHeight(maxH).
				Radius(12).
				Background(st.paperBg).
				Border(1, pal.BorderStrong).
				Shadow(0, 16, 40, -6, ui.RGBA(0, 0, 0, 0.35)).
				Clip()
			panel.Children(func() {
				// Modal Header
				ui.Row(c).
					FillWidth().
					Padding(13, 18).
					Gap(10).
					AlignItems(ui.Center).
					Background(st.railBg).
					BorderWidth(0, 0, 1, 0).
					BorderColor(st.rim).
					Shrink(0).
					Children(func() {
						ui.Text(c, title).FontSize(14).FontWeight(700).TextColor(pal.Ink).Grow(1).MinWidth(0)
						if capMiniActionBtn(c, pal, st, key+"-x", "x", "", "关闭 "+title, pal.Muted, false) {
							onClose()
						}
					})
				// Scrollable Body
				ui.Scroll(c.Key(key + "-scroll")).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Children(func() {
						ui.Column(c).FillWidth().Padding(16, 18).Gap(12).Children(body)
					})
				// Footer
				if footer != nil {
					ui.Row(c).
						FillWidth().
						Padding(11, 18).
						Gap(8).
						AlignItems(ui.Center).
						Background(st.railBg).
						BorderWidth(1, 0, 0, 0).
						BorderColor(st.rim).
						Shrink(0).
						Children(footer)
				}
			})
			if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
				onClose()
			}
		})
	})
}

func renderCapDrawerFrame(c *ui.Context, pal theme.Palette, st settingsTokens, key, title string, width float32, headerRight func(), onClose func(), body func()) {
	winW, _ := c.Size()
	w := width
	if winW > 0 && winW-32 < w {
		w = winW - 32
	}
	ui.Overlay(c, func() {
		backdrop := ui.Row(c.Key(key + "-backdrop")).
			Fill().
			Justify(ui.End).
			Background(pal.OverlayBackdrop)
		backdrop.Children(func() {
			panel := ui.Column(c.Key(key + "-panel")).
				Width(w).
				FillHeight().
				Background(st.paperBg).
				BorderWidth(0, 0, 0, 1).
				BorderColor(pal.BorderStrong).
				Shadow(-12, 0, 36, -4, ui.RGBA(0, 0, 0, 0.30)).
				Clip()
			panel.Children(func() {
				ui.Row(c).
					FillWidth().
					Padding(14, 18).
					Gap(8).
					AlignItems(ui.Center).
					Background(st.railBg).
					BorderWidth(0, 0, 1, 0).
					BorderColor(st.rim).
					Shrink(0).
					Children(func() {
						ui.Text(c, title).FontSize(14.5).FontWeight(700).TextColor(pal.Ink).Grow(1).MinWidth(0)
						if headerRight != nil {
							headerRight()
						}
						if capMiniActionBtn(c, pal, st, key+"-x", "x", "", "关闭 "+title, pal.Muted, false) {
							onClose()
						}
					})
				ui.Scroll(c.Key(key + "-scroll")).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Children(func() {
						ui.Column(c).FillWidth().Padding(16, 18, 24, 18).Gap(12).Children(body)
					})
			})
			if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
				onClose()
			}
		})
	})
}

// Overlay 1: Batch / Single Dispatch Matrix Modal
func (p *Page) renderCapDispatchModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services, agents []api.CapabilitySkillAgent) {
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

	renderCapModalFrame(c, pal, st, "cap-dispatch-modal", title, 660, func() {
		p.skills.dispatchModalOpen = false
	}, func() {
		// Pending items chips
		ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Radius(9).Background(cp.cardBg).Border(1, cp.border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("待分发清单（%d 项 %s）", len(p.skills.dispatchItems), strings.ToUpper(p.skills.dispatchType))).
					FontSize(11.5).FontWeight(650).TextColor(pal.Muted).Grow(1)
				braunPill(c, cp.accentBg, cp.accent, ui.Color{}, nil, "源节点: "+p.activeTargetName())
			})
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				for idx, draft := range p.skills.dispatchItems {
					idx, draft := idx, draft
					ui.Row(c).
						Key(fmt.Sprintf("cap-disp-chip-%d-%s", idx, draft.ItemID)).
						Padding(3, 8).
						Gap(5).
						Radius(6).
						AlignItems(ui.Center).
						Background(cp.orangeBg).
						Border(1, cp.orangeBdr).
						Children(func() {
							ui.Text(c, draft.Label).FontSize(12).FontWeight(600).TextColor(pal.Ink)
							if len(p.skills.dispatchItems) > 1 {
								if capMiniActionBtn(c, pal, st, fmt.Sprintf("cap-disp-rm-%d", idx), "x", "", "移除 "+draft.Label, pal.Muted, false) {
									p.skills.dispatchItems = append(p.skills.dispatchItems[:idx], p.skills.dispatchItems[idx+1:]...)
								}
							}
						})
				}
			})
		})

		// Matrix controls
		ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "勾选目标「托管节点 × Agent 运行时」:").FontSize(12).FontWeight(700).TextColor(pal.Muted).Grow(1)
			if singleInstSet != nil {
				if capMiniActionBtn(c, pal, st, "cap-disp-only-missing", "", "仅选当前节点未安装", "仅选当前节点未安装", cp.green, false) {
					p.skills.dispatchMatrix = make(map[string]bool)
					for _, ag := range agents {
						if !singleInstSet[strings.ToLower(ag.ID)] {
							p.skills.dispatchMatrix[dispatchCellKey(p.skills.selectedTarget, ag.ID)] = true
						}
					}
				}
			}
			if capMiniActionBtn(c, pal, st, "cap-disp-sel-all", "", "全选全部", "全选全部目标", cp.accent, false) {
				p.skills.dispatchMatrix = make(map[string]bool)
				for _, tgt := range p.skills.targets {
					for _, ag := range agents {
						if p.isPluginDispatchIncompatible(ag.ID) {
							continue
						}
						p.skills.dispatchMatrix[dispatchCellKey(tgt.ID, ag.ID)] = true
					}
				}
			}
			if capMiniActionBtn(c, pal, st, "cap-disp-clr-all", "", "清空", "清空分发目标", pal.Muted, false) {
				p.skills.dispatchMatrix = make(map[string]bool)
			}
		})

		// 2-Column target cards matrix
		capCardGrid(c, "cap-disp-targets", 2, len(p.skills.targets), 10, func(tIdx int) {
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

			ui.Column(c).
				Key("cap-disp-tgt-card-"+tgt.ID).
				FillWidth().
				Grow(1).
				Padding(10, 12).
				Gap(7).
				Radius(9).
				Background(cp.elevated).
				Border(1, cp.border).
				Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf("%s (%s)", firstNonEmpty(tgt.Name, tgt.ID), firstNonEmpty(tgt.Kind, "local"))).
							FontSize(12).FontWeight(700).TextColor(pal.Ink).Grow(1).MinWidth(0)
						toggleLbl := "全选本节点"
						if allOnNode {
							toggleLbl = "取消全选"
						}
						if eligibleCount > 0 {
							if capMiniActionBtn(c, pal, st, "cap-disp-node-all-"+tgt.ID, "", toggleLbl, toggleLbl+" "+tgt.Name, cp.accent, false) {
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
							}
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
						ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
							if capCheckbox(c, pal, cp, "cap-disp-cell-"+tgt.ID+"-"+ag.ID, fmt.Sprintf("分发目标 %s %s", tgt.Name, shortAgentLabel(ag.ID, ag.Label)), checked, incompat) {
								if checked {
									delete(p.skills.dispatchMatrix, k)
								} else {
									p.skills.dispatchMatrix[k] = true
								}
							}
							col := pal.Ink
							if incompat {
								col = pal.Subtle
							}
							ui.Text(c, lbl).FontSize(12).TextColor(col).Grow(1).MinWidth(0)
						})
					}
				})
		})
	}, func() {
		hint := "请选择目标节点与 Agent"
		if totalSteps > 0 {
			hint = fmt.Sprintf("共 %d 项 × %d 个目标 = %d 步（提交后转入后台执行）", len(p.skills.dispatchItems), selectedCells, totalSteps)
		}
		ui.Text(c, hint).FontSize(11.5).TextColor(pal.Muted).Grow(1).MinWidth(0)
		if braunButton(c, pal, "cap-disp-cancel", btnSecondary, "", "取消", false).Clicked() {
			p.skills.dispatchModalOpen = false
		}
		if braunButton(c, pal, "cap-disp-submit", btnAccent, "send", "分发到目标环境", len(p.skills.dispatchItems) == 0 || selectedCells == 0 || p.client == nil).Clicked() {
			p.startBackgroundDispatchAsync(svc)
		}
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
func (p *Page) renderCapJobsDrawer(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	hasFinished := false
	for _, j := range p.skills.dispatchJobs {
		if j.Status != "running" {
			hasFinished = true
			break
		}
	}
	renderCapDrawerFrame(c, pal, st, "cap-jobs-drawer", "后台分发任务队列", 520, func() {
		if capMiniActionBtn(c, pal, st, "cap-jobs-refresh", "refresh", "刷新", "刷新任务列表", pal.Muted, p.client == nil) {
			p.loadDispatchJobsAsync(svc)
		}
		if hasFinished {
			if capMiniActionBtn(c, pal, st, "cap-jobs-clear", "trash", "清理已完成", "清理已完成任务", pal.Muted, p.client == nil) {
				p.clearFinishedJobsAsync(svc)
			}
		}
	}, func() {
		p.skills.jobsDrawerOpen = false
	}, func() {
		ui.Text(c, "分发任务在服务端后台执行，切换或关闭设置窗口不会中断。").FontSize(12).TextColor(pal.Muted)
		if len(p.skills.dispatchJobs) == 0 {
			ui.Box(c).FillWidth().Center().Padding(40, 0).Children(func() {
				ui.Text(c, "暂无后台分发任务记录").FontSize(13).TextColor(pal.Subtle)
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
			ui.Column(c).
				Key(fmt.Sprintf("cap-job-card-%d-%s", idx, job.ID)).
				FillWidth().
				Padding(12, 14).
				Gap(8).
				Radius(10).
				Background(cp.cardBg).
				Border(1, cp.border).
				Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
							ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
								braunPill(c, sBg, sFg, sBdr, nil, sLbl)
								ui.Text(c, fmt.Sprintf("%d 项 %s → %d 个目标", len(job.Items), strings.ToUpper(firstNonEmpty(job.CapabilityType, "skill")), len(job.TargetMatrix))).
									FontSize(12).FontWeight(700).TextColor(pal.Ink)
							})
							meta := fmt.Sprintf("源节点: %s · 进度 %d/%d", firstNonEmpty(job.SourceTargetName, job.SourceTargetID), job.CompletedSteps, job.TotalSteps)
							if job.Status != "running" {
								meta += fmt.Sprintf("（成功 %d，失败 %d）", job.SuccessCount, job.FailedCount)
							}
							ui.Text(c, meta).FontSize(11.5).TextColor(pal.Muted)
						})
						if job.Status != "running" && job.FailedCount > 0 {
							if braunAccessButton(c, pal, "cap-job-retry-"+job.ID, btnSoft, "refresh", fmt.Sprintf("重试失败项 (%d)", job.FailedCount), "重试失败项 "+job.ID, p.client == nil).Clicked() {
								p.retryFailedDispatchJobAsync(job, svc)
							}
						}
					})

					ui.Progress(c, pct).FillWidth().Height(5).Radius(99).TextColor(sFg).Background(cp.trough).Label("任务进度")

					if len(job.Items) > 0 {
						ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
							for _, it := range job.Items {
								braunPill(c, cp.elevated, pal.Muted, cp.border, nil, firstNonEmpty(it.Label, it.ItemID))
							}
						})
					}

					for rIdx, rep := range job.Reports {
						ui.Row(c).
							Key(fmt.Sprintf("cap-job-rep-%s-%d", job.ID, rIdx)).
							FillWidth().
							Padding(6, 8).
							Gap(6).
							AlignItems(ui.Center).
							Radius(6).
							Background(cp.elevated).
							Border(1, cp.border).
							Children(func() {
								iconName, col := "x", cp.red
								if rep.OK {
									iconName, col = "check", cp.green
								}
								if svg := theme.Icon(iconName); svg != nil {
									ui.Icon(c, svg).FontSize(12).TextColor(col).Shrink(0)
								}
								ui.Text(c, firstNonEmpty(rep.ItemLabel, rep.ItemID)).FontSize(11.5).FontWeight(650).TextColor(pal.Ink).NoWrap()
								ui.Text(c, fmt.Sprintf("→ %s · %s", firstNonEmpty(rep.TargetName, rep.TargetID), shortAgentLabel(rep.Agent, rep.Agent))).
									FontSize(11).TextColor(pal.Muted).NoWrap()
								msgCol := pal.Muted
								if !rep.OK {
									msgCol = cp.red
								}
								ui.Text(c, rep.Message).FontSize(11).TextColor(msgCol).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							})
					}
				})
		}
	})
}

// Overlay 3: Manual Import Skill Package Modal
func (p *Page) renderCapInstallSkillModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	renderCapModalFrame(c, pal, st, "cap-install-modal", "导入 Agent 能力包", 520, func() {
		p.skills.installModalOpen = false
	}, func() {
		braunFieldInput(c, pal, "cap-inst-pkg-in", "能力包或仓库地址 (Package / Git / URI)", "例如: anthropics/anthropic-quickstarts 或 package@market", &p.skills.customPackage, false)
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "选择安装目标节点:").FontSize(12).FontWeight(650).TextColor(pal.Muted)
			for _, tgt := range p.skills.targets {
				tgt := tgt
				checked := p.skills.installTargets[tgt.ID]
				ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
					if capCheckbox(c, pal, cp, "cap-inst-tgt-"+tgt.ID, "安装目标 "+tgt.Name, checked, false) {
						if checked {
							delete(p.skills.installTargets, tgt.ID)
						} else {
							p.skills.installTargets[tgt.ID] = true
						}
					}
					ui.Text(c, fmt.Sprintf("%s (%s)", firstNonEmpty(tgt.Name, tgt.ID), firstNonEmpty(tgt.Kind, "local"))).FontSize(12.5).TextColor(pal.Ink)
				})
			}
		})
	}, func() {
		ui.Box(c).Grow(1)
		if braunButton(c, pal, "cap-inst-cancel", btnSecondary, "", "取消", false).Clicked() {
			p.skills.installModalOpen = false
		}
		if braunButton(c, pal, "cap-inst-local", btnSoft, "download", "直接安装到本地", strings.TrimSpace(p.skills.customPackage) == "" || p.client == nil).Clicked() {
			p.installSkillPkgAsync(p.skills.customPackage, []string{"local"}, svc)
		}
		if braunButton(c, pal, "cap-inst-selected", btnAccent, "download", "安装到所选节点", strings.TrimSpace(p.skills.customPackage) == "" || p.client == nil).Clicked() {
			tids := make([]string, 0, len(p.skills.installTargets))
			for id, on := range p.skills.installTargets {
				if on {
					tids = append(tids, id)
				}
			}
			p.installSkillPkgAsync(p.skills.customPackage, tids, svc)
		}
	})
}

// Overlay 4: Add / Edit MCP Modal
func (p *Page) renderCapMCPModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	title := "新建 / 配置 MCP 服务"
	if p.skills.mcpEditing {
		title = fmt.Sprintf("编辑 MCP 服务 (%s)", p.skills.mcpName)
	}
	renderCapModalFrame(c, pal, st, "cap-mcp-modal", title, 600, func() {
		p.skills.mcpModalOpen = false
	}, func() {
		// Target & Agent selectors
		if !p.skills.mcpEditing {
			tgtOpts := make([]segOption, 0, len(p.skills.targets))
			for _, t := range p.skills.targets {
				tgtOpts = append(tgtOpts, segOption{Value: t.ID, Label: firstNonEmpty(t.Name, t.ID)})
			}
			if len(tgtOpts) > 0 {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, "目标主机环境").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
					if next, changed := braunSegmented(c, pal, "cap-mcp-tgt-seg", tgtOpts, p.skills.mcpTarget); changed {
						p.skills.mcpTarget = next
					}
				})
			}
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "归属 Agent").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
				if next, changed := braunSegmented(c, pal, "cap-mcp-ag-seg", []segOption{
					{Value: "codex", Label: "Codex"},
					{Value: "hermes", Label: "Hermes"},
					{Value: "grok", Label: "Grok"},
					{Value: "antigravity", Label: "Antigravity"},
				}, p.skills.mcpAgent); changed {
					p.skills.mcpAgent = next
				}
			})
		} else {
			braunRow(c, pal, "cap-mcp-locked", fmt.Sprintf("目标: %s · Agent: %s", p.skills.mcpTarget, p.skills.mcpAgent), "编辑已有 MCP 时目标与名称保持锁定", nil)
		}

		if !p.skills.mcpEditing {
			braunFieldInput(c, pal, "cap-mcp-name-in", "MCP 服务标识名称", "例如: devspace, custom-mcp", &p.skills.mcpName, false)
		}

		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.End).Wrap().Children(func() {
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				ui.Text(c, "传输协议模式").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
				if next, changed := braunSegmented(c, pal, "cap-mcp-tr-seg", []segOption{
					{Value: "sse/http", Label: "Streamable HTTP / SSE"},
					{Value: "stdio", Label: "Stdio 命令行"},
				}, p.skills.mcpTransport); changed {
					p.skills.mcpTransport = next
				}
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(0, 0, 4, 0).Children(func() {
				ui.Text(c, "启用该 MCP 服务").FontSize(12).TextColor(pal.Ink)
				if braunSwitch(c, pal, "cap-mcp-en-sw", "启用 MCP 服务", p.skills.mcpEnabled, false) {
					p.skills.mcpEnabled = !p.skills.mcpEnabled
				}
			})
		})

		if p.skills.mcpTransport == "sse/http" {
			braunFieldInput(c, pal, "cap-mcp-url-in", "服务端点 URL", "https://example.com/mcp", &p.skills.mcpURL, false)
			braunTextArea(c, pal, "cap-mcp-hdr-in", "HTTP Headers 配置 (JSON 格式)", `{"Authorization": "Bearer xxx"}`, &p.skills.mcpHeaders, 66)
		} else {
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				braunFieldInput(c, pal, "cap-mcp-cmd-in", "启动执行程序 (Command)", "python / npx / node", &p.skills.mcpCommand, false)
				braunFieldInput(c, pal, "cap-mcp-args-in", "执行参数 (空格分隔)", "-m my_mcp_server", &p.skills.mcpArgs, false)
			})
		}
		braunTextArea(c, pal, "cap-mcp-env-in", "环境变量 Env 配置 (JSON 格式)", `{"API_KEY": "xxx"}`, &p.skills.mcpEnv, 66)
	}, func() {
		ui.Box(c).Grow(1)
		if braunButton(c, pal, "cap-mcp-cancel", btnSecondary, "", "取消", false).Clicked() {
			p.skills.mcpModalOpen = false
		}
		if braunButton(c, pal, "cap-mcp-save", btnAccent, "check", "保存并写入 Agent 配置", strings.TrimSpace(p.skills.mcpName) == "" || p.client == nil).Clicked() {
			p.saveMCPAsync(svc)
		}
	})
}

// Overlay 5: Install / Import Antigravity Plugin Modal
func (p *Page) renderCapPluginInstallModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	renderCapModalFrame(c, pal, st, "cap-plg-install-modal", "安装 / 导入 Antigravity 插件", 520, func() {
		p.skills.pluginInstallOpen = false
	}, func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "操作模式").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
			if next, changed := braunSegmented(c, pal, "cap-plg-mode-seg", []segOption{
				{Value: "install", Label: "直接安装 (agy plugin install)"},
				{Value: "import", Label: "从其他 Agent 导入"},
			}, p.skills.pluginInstallMode); changed {
				p.skills.pluginInstallMode = next
			}
		})
		if p.skills.pluginInstallMode == "install" {
			braunFieldInput(c, pal, "cap-plg-src-in", "插件来源 (目录路径 / .zip / URL / plugin@marketplace)", "例如: /path/to/my-plugin 或 my-plugin@marketplace", &p.skills.pluginInstallSource, false)
		} else {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "导入来源 Agent").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
				if next, changed := braunSegmented(c, pal, "cap-plg-imp-seg", []segOption{
					{Value: "claude", Label: "Claude Code"},
					{Value: "gemini", Label: "Gemini CLI"},
					{Value: "auto", Label: "自动检测"},
				}, p.skills.pluginImportSource); changed {
					p.skills.pluginImportSource = next
				}
			})
		}
		ui.Text(c, fmt.Sprintf("将在当前选中节点 [%s] 上调用原生 agy plugin 命令执行。", p.activeTargetName())).FontSize(12).TextColor(pal.Muted)
	}, func() {
		ui.Box(c).Grow(1)
		if braunButton(c, pal, "cap-plg-inst-cancel", btnSecondary, "", "取消", false).Clicked() {
			p.skills.pluginInstallOpen = false
		}
		submitLbl := "执行安装"
		if p.skills.pluginInstallMode == "import" {
			submitLbl = "执行导入"
		}
		if braunButton(c, pal, "cap-plg-inst-go", btnAccent, "download", submitLbl, p.client == nil).Clicked() {
			p.installOrImportAgyPluginAsync(svc)
		}
	})
}

// Overlay 6: Add Marketplace Source Modal
func (p *Page) renderCapMarketModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	renderCapModalFrame(c, pal, st, "cap-market-modal", "订阅新能力市场源 (Marketplace)", 520, func() {
		p.skills.marketModalOpen = false
	}, func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "归属 Agent 运行时").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
			if next, changed := braunSegmented(c, pal, "cap-mkt-ag-seg", []segOption{
				{Value: "codex", Label: "OpenAI Codex"},
				{Value: "grok", Label: "xAI Grok"},
			}, p.skills.marketFormAgent); changed {
				p.skills.marketFormAgent = next
			}
		})
		braunFieldInput(c, pal, "cap-mkt-name-in", "市场标识名称", "例如: team-skills, custom-market", &p.skills.marketFormName, false)
		braunFieldInput(c, pal, "cap-mkt-src-in", "Git 仓库地址 / Registry URL", "https://github.com/your-org/your-skills-repo.git", &p.skills.marketFormSource, false)
	}, func() {
		ui.Box(c).Grow(1)
		if braunButton(c, pal, "cap-mkt-cancel", btnSecondary, "", "取消", false).Clicked() {
			p.skills.marketModalOpen = false
		}
		if braunButton(c, pal, "cap-mkt-save", btnAccent, "check", "订阅并同步", strings.TrimSpace(p.skills.marketFormName) == "" || strings.TrimSpace(p.skills.marketFormSource) == "" || p.client == nil).Clicked() {
			p.saveMarketplaceAsync(svc)
		}
	})
}

// Overlay 7: Create / Edit MCP Gateway Service Modal
func (p *Page) renderGatewayEditorModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	title := "新建 MCP 网关服务"
	if p.skills.gwEditingServiceID != "" {
		title = "编辑 MCP 网关服务 · " + firstNonEmpty(p.skills.gwFormDisplayName, p.skills.gwFormSlug)
	}
	renderCapModalFrame(c, pal, st, "cap-gw-editor-modal", title, 660, func() {
		p.skills.gwEditorOpen = false
	}, func() {
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			braunFieldInput(c, pal, "cap-gw-slug-in", "服务标识 (Slug → /mcp/<slug>)", "stitch", &p.skills.gwFormSlug, false)
			braunFieldInput(c, pal, "cap-gw-name-in", "显示名称", "Google Stitch", &p.skills.gwFormDisplayName, false)
		})
		braunFieldInput(c, pal, "cap-gw-up-in", "上游 MCP 地址 (Streamable HTTP / SSE)", "https://stitch.googleapis.com/mcp", &p.skills.gwFormUpstreamURL, false)
		braunFieldInput(c, pal, "cap-gw-desc-in", "备注说明（可选）", "支持多账号 Key 热切", &p.skills.gwFormDescription, false)

		ui.Row(c).FillWidth().Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if braunSwitch(c, pal, "cap-gw-auth-sw", "启用网关 Bearer Token 认证", p.skills.gwFormRequireAuth, false) {
					p.skills.gwFormRequireAuth = !p.skills.gwFormRequireAuth
				}
				ui.Text(c, "启用网关 Bearer Token 认证").FontSize(12).TextColor(pal.Ink)
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if braunSwitch(c, pal, "cap-gw-fo-sw", "401/429 自动切号", p.skills.gwFormAutoFailover, false) {
					p.skills.gwFormAutoFailover = !p.skills.gwFormAutoFailover
				}
				ui.Text(c, "401 / 403 / 429 自动故障切换").FontSize(12).TextColor(pal.Ink)
			})
		})

		// Accounts editor
		ui.Column(c).FillWidth().Gap(8).Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(cp.border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "上游账号与 Key 档案").FontSize(13).FontWeight(700).TextColor(pal.Ink).Grow(1)
				if braunButton(c, pal, "cap-gw-form-add-acc", btnSoft, "plus", "新增账号档案", false).Clicked() {
					p.skills.gwFormAccounts = append(p.skills.gwFormAccounts, makeEmptyGatewayAccount(len(p.skills.gwFormAccounts)))
				}
			})
			removeAccIdx := -1
			for i := range p.skills.gwFormAccounts {
				acc := &p.skills.gwFormAccounts[i]
				ui.Column(c).
					Key(fmt.Sprintf("cap-gw-form-acc-%d", i)).
					FillWidth().
					Padding(10, 12).
					Gap(7).
					Radius(9).
					Background(cp.elevated).
					Border(1, cp.border).
					Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
							braunFieldInput(c, pal, fmt.Sprintf("cap-gw-acc-name-%d", i), "账号名称", "主账号", &acc.Name, false)
							braunFieldInput(c, pal, fmt.Sprintf("cap-gw-acc-note-%d", i), "备注（可选）", "个人主号 / 团队额度", &acc.Note, false)
							if braunSwitch(c, pal, fmt.Sprintf("cap-gw-acc-en-%d", i), "启用账号", acc.Enabled, false) {
								acc.Enabled = !acc.Enabled
							}
							if len(p.skills.gwFormAccounts) > 1 {
								if capMiniActionBtn(c, pal, st, fmt.Sprintf("cap-gw-acc-del-%d", i), "trash", "", "删除账号", cp.red, false) {
									removeAccIdx = i
								}
							}
						})
						ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
							ui.Text(c, "鉴权请求头 (保持 •••••••• 不变)").FontSize(11).TextColor(pal.Muted).Grow(1)
							if capMiniActionBtn(c, pal, st, fmt.Sprintf("cap-gw-hdr-add-%d", i), "plus", "添加 Header", "添加 Header", cp.accent, false) {
								acc.Headers = append(acc.Headers, gwHeaderKV{Key: "Authorization", Value: "Bearer "})
							}
						})
						rmHdrIdx := -1
						for hIdx := range acc.Headers {
							row := &acc.Headers[hIdx]
							ui.Row(c).Key(fmt.Sprintf("cap-gw-hdr-%d-%d", i, hIdx)).FillWidth().Gap(6).AlignItems(ui.End).Children(func() {
								ui.Box(c).Width(160).Children(func() {
									braunFieldInput(c, pal, fmt.Sprintf("cap-gw-hk-%d-%d", i, hIdx), "", "Header 名", &row.Key, false)
								})
								braunFieldInput(c, pal, fmt.Sprintf("cap-gw-hv-%d-%d", i, hIdx), "", "真实 API Key（加密保存）", &row.Value, false)
								if capMiniActionBtn(c, pal, st, fmt.Sprintf("cap-gw-hdel-%d-%d", i, hIdx), "trash", "", "删除请求头", pal.Muted, false) {
									rmHdrIdx = hIdx
								}
							})
						}
						if rmHdrIdx >= 0 {
							acc.Headers = append(acc.Headers[:rmHdrIdx], acc.Headers[rmHdrIdx+1:]...)
						}
					})
			}
			if removeAccIdx >= 0 {
				p.skills.gwFormAccounts = append(p.skills.gwFormAccounts[:removeAccIdx], p.skills.gwFormAccounts[removeAccIdx+1:]...)
			}
		})
	}, func() {
		ui.Box(c).Grow(1)
		if braunButton(c, pal, "cap-gw-ed-cancel", btnSecondary, "", "取消", false).Clicked() {
			p.skills.gwEditorOpen = false
		}
		submitLbl := "创建网关服务"
		if p.skills.gwEditingServiceID != "" {
			submitLbl = "保存修改"
		}
		if braunButton(c, pal, "cap-gw-ed-save", btnAccent, "check", submitLbl, strings.TrimSpace(p.skills.gwFormSlug) == "" || strings.TrimSpace(p.skills.gwFormUpstreamURL) == "" || p.client == nil).Clicked() {
			p.saveGatewayServiceAsync(svc)
		}
	})
}

// Overlay 8: Import From Existing Agent MCP Modal
func (p *Page) renderGatewayImportModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	cands := p.gatewayImportCandidates()
	renderCapModalFrame(c, pal, st, "cap-gw-import-modal", fmt.Sprintf("从「%s」现有 Agent 导入到 MCP 网关", p.activeTargetName()), 560, func() {
		p.skills.gwImportOpen = false
	}, func() {
		if len(cands) == 0 {
			ui.Text(c, fmt.Sprintf("当前节点「%s」下没有可导入的直连 HTTP/SSE MCP 服务器。", p.activeTargetName())).FontSize(12.5).TextColor(pal.Muted)
			return
		}
		opts := make([]segOption, 0, len(cands))
		for _, cand := range cands {
			opts = append(opts, segOption{
				Value: mcpServerKey(cand.Agent, cand.Name),
				Label: fmt.Sprintf("%s (%s)", cand.Name, shortAgentLabel(cand.Agent, cand.Agent)),
			})
		}
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "选择要导入的 HTTP MCP").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
			if next, changed := braunSegmented(c, pal, "cap-gw-imp-cand", opts, p.skills.gwImportCandidateKey); changed {
				p.skills.gwImportCandidateKey = next
				for _, cand := range cands {
					if mcpServerKey(cand.Agent, cand.Name) == next {
						p.skills.gwImportSlug = sanitizeGatewaySlug(cand.Name)
						p.skills.gwImportDisplayName = cand.Name
						p.skills.gwImportAccountName = fmt.Sprintf("来自 %s (%s)", p.activeTargetName(), cand.Agent)
						break
					}
				}
			}
		})
		if len(p.skills.gateway.Services) > 0 {
			if next, changed := braunSegmented(c, pal, "cap-gw-imp-mode", []segOption{
				{Value: "new", Label: "新建网关服务"},
				{Value: "append", Label: "追加为已有服务备用账号"},
			}, p.skills.gwImportMode); changed {
				p.skills.gwImportMode = next
			}
		}
		if p.skills.gwImportMode == "append" && len(p.skills.gateway.Services) > 0 {
			sOpts := make([]segOption, 0, len(p.skills.gateway.Services))
			for _, s := range p.skills.gateway.Services {
				sOpts = append(sOpts, segOption{Value: s.ID, Label: s.DisplayName})
			}
			if next, changed := braunSegmented(c, pal, "cap-gw-imp-append", sOpts, p.skills.gwImportAppendID); changed {
				p.skills.gwImportAppendID = next
			}
		} else {
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				braunFieldInput(c, pal, "cap-gw-imp-slug", "服务标识 (Slug)", "stitch", &p.skills.gwImportSlug, false)
				braunFieldInput(c, pal, "cap-gw-imp-name", "显示名称", "Google Stitch", &p.skills.gwImportDisplayName, false)
			})
		}
		braunFieldInput(c, pal, "cap-gw-imp-acc", "导入后的账号档案名称", "来自本机", &p.skills.gwImportAccountName, false)
		ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
			if capCheckbox(c, pal, cp, "cap-gw-imp-rep", "替换源 Agent 配置", p.skills.gwImportReplaceSource, false) {
				p.skills.gwImportReplaceSource = !p.skills.gwImportReplaceSource
			}
			ui.Text(c, "导入成功后，立即将这个源 Agent 的配置切换为走星序 MCP 网关").FontSize(12).TextColor(pal.Ink)
		})
	}, func() {
		ui.Box(c).Grow(1)
		if braunButton(c, pal, "cap-gw-imp-cancel", btnSecondary, "", "取消", false).Clicked() {
			p.skills.gwImportOpen = false
		}
		if len(cands) > 0 {
			if braunButton(c, pal, "cap-gw-imp-go", btnAccent, "check", "确认导入", p.client == nil).Clicked() {
				p.importGatewayServiceAsync(svc)
			}
		}
	})
}

// Overlay 9: One-Click Multi-Machine Gateway Dispatch Modal
func (p *Page) renderGatewayDispatchModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	srvName := p.skills.gwDispatchName
	for _, s := range p.skills.gateway.Services {
		if s.ID == p.skills.gwDispatchSvcID {
			srvName = firstNonEmpty(s.DisplayName, s.Slug)
			break
		}
	}
	renderCapModalFrame(c, pal, st, "cap-gw-disp-modal", "一键下发到多机 Agent · "+srvName, 620, func() {
		p.skills.gwDispatchSvcID = ""
	}, func() {
		ui.Text(c, "星序会为每台机器自动计算可达的网关地址并写入稳定的网关 Token；后续在星序切换账号 Key 时不再需要重复下发。").
			FontSize(12).LineHeight(1.45).TextColor(pal.Muted)
		braunFieldInput(c, pal, "cap-gw-disp-name", "写入 Agent 配置的 MCP 名称", "stitch", &p.skills.gwDispatchName, false)

		ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Radius(9).Background(cp.elevated).Border(1, cp.border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "选择目标机器 × Agent").FontSize(12).FontWeight(700).TextColor(pal.Ink).Grow(1)
				if capMiniActionBtn(c, pal, st, "cap-gw-disp-all", "", "全选", "全选下发目标", cp.accent, false) {
					for _, t := range p.skills.targets {
						for _, ag := range defaultSkillAgents {
							p.skills.gwDispatchMatrix[dispatchCellKey(t.ID, ag.ID)] = true
						}
					}
				}
			})
			for _, t := range p.skills.targets {
				t := t
				ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, firstNonEmpty(t.Name, t.ID)).FontSize(12).FontWeight(600).TextColor(pal.Ink).Width(140).SingleLine().Ellipsis("…")
					for _, ag := range defaultSkillAgents {
						ag := ag
						k := dispatchCellKey(t.ID, ag.ID)
						checked := p.skills.gwDispatchMatrix[k]
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							if capCheckbox(c, pal, cp, "cap-gw-d-"+t.ID+"-"+ag.ID, fmt.Sprintf("网关下发 %s %s", t.Name, shortAgentLabel(ag.ID, ag.Label)), checked, false) {
								if checked {
									delete(p.skills.gwDispatchMatrix, k)
								} else {
									p.skills.gwDispatchMatrix[k] = true
								}
							}
							ui.Text(c, shortAgentLabel(ag.ID, ag.Label)).FontSize(12).TextColor(pal.Ink)
						})
					}
				})
			}
		})

		if p.skills.gwDispatchResult != nil {
			res := p.skills.gwDispatchResult
			braunCard(c, pal, "cap-gw-disp-res", fmt.Sprintf("下发结果（成功 %d / %d）", res.SuccessCount, res.TotalTargets), "", nil, func() {
				for idx, rep := range res.Reports {
					ui.Row(c).Key(fmt.Sprintf("cap-gw-dr-%d", idx)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						if rep.OK {
							braunPill(c, cp.greenBg, cp.green, cp.greenBdr, nil, "成功")
						} else {
							braunPill(c, cp.redBg, cp.red, cp.redBdr, nil, "失败")
						}
						ui.Text(c, fmt.Sprintf("%s · %s", firstNonEmpty(rep.TargetName, rep.TargetID), rep.Agent)).FontSize(12).FontWeight(600).TextColor(pal.Ink)
						ui.Box(c).Grow(1)
						detail := rep.Message
						if rep.OK && rep.GatewayURL != "" {
							detail = rep.GatewayURL
						}
						ui.Text(c, detail).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().TruncateMiddle()
					})
				}
			})
		}
	}, func() {
		ui.Box(c).Grow(1)
		if braunButton(c, pal, "cap-gw-disp-close", btnSecondary, "", "关闭", false).Clicked() {
			p.skills.gwDispatchSvcID = ""
		}
		if braunButton(c, pal, "cap-gw-disp-go", btnAccent, "send", "立即下发", p.client == nil).Clicked() {
			p.dispatchGatewayServiceAsync(svc)
		}
	})
}

// Overlay 10: Client Config Snippets & Token Rotation Modal
func (p *Page) renderGatewaySnippetsModal(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	srvTitle := p.skills.gwSnippetSvcID
	for _, s := range p.skills.gateway.Services {
		if s.ID == p.skills.gwSnippetSvcID {
			srvTitle = firstNonEmpty(s.DisplayName, s.Slug)
			break
		}
	}
	renderCapModalFrame(c, pal, st, "cap-gw-snip-modal", "客户端配置片段 · "+srvTitle, 640, func() {
		p.skills.gwSnippetSvcID = ""
	}, func() {
		if p.skills.gwSnippetInfo == nil {
			ui.Text(c, "正在读取配置片段...").FontSize(12.5).TextColor(pal.Muted)
			return
		}
		tok := p.skills.gwSnippetInfo
		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if next, changed := braunSegmented(c, pal, "cap-gw-snip-url-mode", []segOption{
				{Value: "lan", Label: "跨机/局域网地址"},
				{Value: "local", Label: "本机 127.0.0.1"},
			}, p.skills.gwSnippetURLMode); changed {
				p.skills.gwSnippetURLMode = next
			}
			ui.Box(c).Grow(1)
			if braunButton(c, pal, "cap-gw-rot-tok", btnSoft, "refresh", "轮换网关 Token", p.client == nil).Clicked() {
				p.rotateGatewayTokenAsync(p.skills.gwSnippetSvcID, svc)
			}
		})

		if next, changed := braunSegmented(c, pal, "cap-gw-snip-tab", []segOption{
			{Value: "antigravity", Label: "Antigravity"},
			{Value: "codex", Label: "Codex"},
			{Value: "grok", Label: "Grok"},
			{Value: "hermes", Label: "Hermes"},
			{Value: "cursor", Label: "Claude / Cursor"},
		}, p.skills.gwSnippetTab); changed {
			p.skills.gwSnippetTab = next
		}

		endpoint := tok.LANURL
		if p.skills.gwSnippetURLMode == "local" {
			endpoint = tok.LocalURL
		}
		snippet := buildGatewayClientSnippet(p.skills.gwSnippetTab, tok.Slug, endpoint, tok.GatewayToken, tok.RequireAuth)
		well := ui.Box(c).
			FillWidth().
			Padding(12, 14).
			Radius(8).
			Background(cp.codeBg).
			Border(1, cp.border)
		well.InsetShadow(0, 1, 3, 0, st.wellShadow)
		well.Children(func() {
			ui.Text(c, snippet).Font("monospace").FontSize(11.5).LineHeight(1.55).TextColor(pal.Ink)
		})
		ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
			if braunButton(c, pal, "cap-gw-snip-copy", btnAccent, "copy", "复制配置片段", false).Clicked() {
				svc.WriteClipboard(snippet)
				p.setTabStatus(state.SettingsTabSkills, "", "已复制配置片段")
			}
		})
	}, func() {
		ui.Box(c).Grow(1)
		if braunButton(c, pal, "cap-gw-snip-close", btnSecondary, "", "关闭", false).Clicked() {
			p.skills.gwSnippetSvcID = ""
		}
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
func (p *Page) renderGatewayLogsDrawer(c *ui.Context, pal theme.Palette, st settingsTokens, cp capColors, svc ui.Services) {
	renderCapDrawerFrame(c, pal, st, "cap-gw-logs-drawer", "MCP 网关调用日志", 520, func() {
		if capMiniActionBtn(c, pal, st, "cap-gw-logs-ref", "refresh", "刷新", "刷新网关日志", pal.Muted, p.client == nil) {
			p.loadGatewayStateAsync(svc)
		}
		if capMiniActionBtn(c, pal, st, "cap-gw-logs-clr", "trash", "清空", "清空网关日志", cp.red, p.client == nil) {
			p.clearGatewayLogsAsync(svc)
		}
	}, func() {
		p.skills.gwLogsOpen = false
	}, func() {
		if len(p.skills.gateway.Services) > 0 {
			opts := []segOption{{Value: "", Label: "全部服务"}}
			for _, s := range p.skills.gateway.Services {
				opts = append(opts, segOption{Value: s.ID, Label: s.DisplayName})
			}
			if next, changed := braunSegmented(c, pal, "cap-gw-logs-flt", opts, p.skills.gwLogsFilterSvcID); changed {
				p.skills.gwLogsFilterSvcID = next
			}
		}
		filtered := make([]api.MCPGatewayCallLog, 0, len(p.skills.gateway.Logs))
		for _, item := range p.skills.gateway.Logs {
			if p.skills.gwLogsFilterSvcID != "" && item.ServiceID != p.skills.gwLogsFilterSvcID {
				continue
			}
			filtered = append(filtered, item)
		}
		if len(filtered) == 0 {
			ui.Box(c).FillWidth().Center().Padding(40, 0).Children(func() {
				ui.Text(c, "暂无网关调用记录").FontSize(13).TextColor(pal.Subtle)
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
			ui.Column(c).
				Key(fmt.Sprintf("cap-gw-log-%d-%s", idx, item.ID)).
				FillWidth().
				Padding(9, 11).
				Gap(4).
				Radius(8).
				Background(cp.cardBg).
				Border(1, cp.border).
				Children(func() {
					ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
						braunPill(c, sBg, sFg, sBdr, nil, statusLbl)
						ui.Text(c, "/mcp/"+item.ServiceSlug).Font("monospace").FontSize(11.5).FontWeight(650).TextColor(pal.Ink)
						if item.RPCMethod != "" {
							braunPill(c, cp.accentBg, cp.accent, ui.Color{}, nil, item.RPCMethod)
						}
						if item.Failover {
							braunPill(c, cp.orangeBg, cp.orange, cp.orangeBdr, nil, "自动切号")
						}
						ui.Box(c).Grow(1)
						ui.Text(c, fmt.Sprintf("%s · %dms", formatGatewayShortTime(item.Timestamp), item.LatencyMS)).FontSize(11).TextColor(pal.Muted)
					})
					if item.AccountName != "" || item.ClientHint != "" {
						ui.Row(c).Gap(10).Children(func() {
							if item.AccountName != "" {
								ui.Text(c, "账号: "+item.AccountName).FontSize(11).TextColor(pal.Muted)
							}
							if item.ClientHint != "" {
								ui.Text(c, "来源: "+item.ClientHint).FontSize(11).TextColor(pal.Subtle)
							}
						})
					}
					if item.FailoverDetail != "" {
						ui.Text(c, item.FailoverDetail).FontSize(11).TextColor(cp.orange)
					}
					if item.Error != "" {
						ui.Text(c, item.Error).FontSize(11).TextColor(cp.red)
					}
				})
		}
	})
}
