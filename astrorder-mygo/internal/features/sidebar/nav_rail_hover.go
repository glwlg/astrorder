package sidebar

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	navHoverOpenDelay  = 140 * time.Millisecond
	navHoverCloseDelay = 200 * time.Millisecond
	navUsageCacheTTL   = 180 * time.Second
	navAccountCacheTTL = 60 * time.Second
)

const (
	hoverKindNone      = ""
	hoverKindAnalytics = "analytics"
	hoverKindAccounts  = "accounts"
	hoverKindPeek      = "peek"
)

type navUsageCache struct {
	data      *api.DirectUsageResponse
	loading   bool
	err       string
	updatedAt time.Time
	fetchedAt time.Time
}

type navAccountTarget struct {
	apiPlatform string // "agy" | "codex" | "grok"
	brandKind   string // "antigravity" | "codex" | "grok"
	label       string // "Antigravity" | "Codex" | "Grok"
	envID       string // "local" | SSH connection id
	machine     string // "本机" | connection display name
	activeSess  bool   // true when active session is running or waiting_approval
	valid       bool
	message     string // empty when valid
}

func (t navAccountTarget) key() string {
	return t.apiPlatform + "::" + t.envID
}

type navAccountsCache struct {
	targetKey              string
	machineLabel           string
	accounts               []api.AgyAccount
	currentAccountID       string
	quotaSupported         bool
	isolatedQuotaSupported bool
	quotaPaused            bool
	quotaCurrentOnly       bool
	quotas                 map[string]*api.AgyQuota
	loading                bool
	refreshing             bool
	switching              bool
	err                    string
	fetchedAt              time.Time
}

type navHoverState struct {
	active       string
	pending      string
	pendingSince time.Time
	leaveSince   time.Time

	confirmSwitchKey string
	confirmSwitchAcc *api.AgyAccount
	confirmUnsaved   bool
}

func (n *NavRail) updateHoverMachine(
	c *ui.Context,
	now time.Time,
	analyticsHovered bool,
	accountsHovered bool,
	peekHovered bool,
	canPeek bool,
) {
	hoveredTrigger := hoverKindNone
	switch {
	case analyticsHovered:
		hoveredTrigger = hoverKindAnalytics
	case accountsHovered:
		hoveredTrigger = hoverKindAccounts
	case canPeek && peekHovered:
		hoveredTrigger = hoverKindPeek
	}

	// If pointer directly enters a DIFFERENT trigger while another card is active, switch after open delay
	// (or immediately if hovering a new trigger while old leave timer was ticking).
	if hoveredTrigger != hoverKindNone {
		if n.hover.active == hoveredTrigger {
			n.hover.leaveSince = time.Time{}
			n.hover.pending = hoverKindNone
			return
		}
		if n.hover.pending != hoveredTrigger {
			n.hover.pending = hoveredTrigger
			n.hover.pendingSince = now
		}
		elapsed := now.Sub(n.hover.pendingSince)
		if elapsed >= navHoverOpenDelay {
			n.hover.active = hoveredTrigger
			n.hover.pending = hoverKindNone
			n.hover.leaveSince = time.Time{}
			if hoveredTrigger != hoverKindAccounts {
				n.hover.confirmSwitchAcc = nil
			}
			return
		}
		rem := navHoverOpenDelay - elapsed
		if rem < 16*time.Millisecond {
			rem = 16 * time.Millisecond
		}
		c.After(rem)
		return
	}

	// Not hovering any trigger button; cancel pending open.
	n.hover.pending = hoverKindNone
	n.hover.pendingSince = time.Time{}
}

func (n *NavRail) finalizeHoverState(c *ui.Context, now time.Time, triggerHovered, panelHovered bool) {
	if triggerHovered || panelHovered {
		n.hover.leaveSince = time.Time{}
		return
	}
	if n.hover.leaveSince.IsZero() {
		n.hover.leaveSince = now
		c.After(navHoverCloseDelay)
		return
	}
	elapsed := now.Sub(n.hover.leaveSince)
	if elapsed >= navHoverCloseDelay {
		n.hover.active = hoverKindNone
		n.hover.leaveSince = time.Time{}
		n.hover.confirmSwitchAcc = nil
		c.After(time.Millisecond)
		c.Services().Invalidate()
		return
	}
	rem := navHoverCloseDelay - elapsed
	if rem < 16*time.Millisecond {
		rem = 16 * time.Millisecond
	}
	c.After(rem)
}

// CloseHoverCards immediately dismisses any open NavRail hover card or peek overlay.
func (n *NavRail) CloseHoverCards() {
	if n == nil {
		return
	}
	n.hover.active = hoverKindNone
	n.hover.pending = hoverKindNone
	n.hover.leaveSince = time.Time{}
	n.hover.confirmSwitchAcc = nil
}

func (n *NavRail) renderHoverOverlays(
	c *ui.Context,
	p theme.Palette,
	snap navRailSnapshot,
	now time.Time,
	analyticsBtn ui.Element,
	accountsBtn ui.Element,
	chatBtn ui.Element,
	canPeek bool,
) {
	// Pre-fetch lazily as soon as user starts hovering 统计 or 账号 so data is hot when the card appears.
	svc := c.Services()
	if n.hover.active == hoverKindAnalytics || n.hover.pending == hoverKindAnalytics {
		n.ensureUsageLoaded(false, svc)
	}
	if n.hover.active == hoverKindAccounts || n.hover.pending == hoverKindAccounts {
		target := resolveSessionAccountTarget(snap)
		if target.valid {
			n.ensureHoverAccountsLoaded(target, false, svc)
		}
	}

	switch n.hover.active {
	case hoverKindAnalytics:
		if analyticsBtn != (ui.Element{}) {
			n.renderAnalyticsHoverCard(c, p, now, analyticsBtn)
		} else {
			n.hover.active = hoverKindNone
		}
	case hoverKindAccounts:
		if accountsBtn != (ui.Element{}) {
			n.renderAccountsHoverCard(c, p, snap, now, accountsBtn)
		} else {
			n.hover.active = hoverKindNone
		}
	case hoverKindPeek:
		if canPeek && n.cb.RenderPeekContent != nil {
			n.renderSidebarPeekOverlay(c, p, now, chatBtn)
		} else {
			n.hover.active = hoverKindNone
		}
	}
}

// --- 1. TodayUsagePreview HoverCard (统计) matching Sidebar.tsx:233-280 ---

func (n *NavRail) ensureUsageLoaded(force bool, svc ui.Services) {
	if n.client == nil {
		return
	}
	n.hoverMu.Lock()
	if n.usageCache.loading {
		n.hoverMu.Unlock()
		return
	}
	if !force && !n.usageCache.fetchedAt.IsZero() && time.Since(n.usageCache.fetchedAt) < navUsageCacheTTL {
		n.hoverMu.Unlock()
		return
	}
	n.usageCache.loading = true
	n.usageCache.err = ""
	n.hoverMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		resp, err := n.client.GetTodayAnalyticsUsage(ctx)
		now := time.Now()
		n.hoverMu.Lock()
		n.usageCache.loading = false
		n.usageCache.fetchedAt = now
		if err != nil {
			n.usageCache.err = err.Error()
		} else {
			cp := resp
			n.usageCache.data = &cp
			n.usageCache.updatedAt = now
			n.usageCache.err = ""
		}
		n.hoverMu.Unlock()
		svc.Invalidate()
	}()
}

type usageModelAgg struct {
	model       string
	totalTokens int64
	provider    string
	providers   []string
}

func (n *NavRail) renderAnalyticsHoverCard(c *ui.Context, p theme.Palette, now time.Time, anchor ui.Element) {
	n.hoverMu.RLock()
	data := n.usageCache.data
	loading := n.usageCache.loading
	errStr := n.usageCache.err
	updatedAt := n.usageCache.updatedAt
	n.hoverMu.RUnlock()

	shadow := ui.RGBA(18, 19, 24, 0.16)
	if p.Dark {
		shadow = ui.RGBA(0, 0, 0, 0.52)
	}

	var bridgeHovered bool
	ui.Overlay(c, func() {
		// Transparent 10px left hover-bridge eliminates pointer dead-zone between NavRail button and floating card.
		bridge := ui.Box(c.Key("nav-hover-analytics-bridge")).
			AttachTo(anchor, ui.AnchorTopRight, ui.AnchorTopLeft).
			Padding(0, 0, 0, 10)
		bridgeHovered = bridge.Hovered()

		bridge.Children(func() {
			ui.Column(c.Key("nav-hover-analytics-card")).
				Width(284).
				Padding(12, 14).
				Gap(0).
				Radius(11).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Shadow(0, 12, 28, -4, shadow).
				Role(ui.RoleRegion).
				Label("今日模型用量").
				Children(func() {
					// Heading row
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "今日模型用量").FontSize(12.5).FontWeight(700).TextColor(p.Ink).Grow(1).SingleLine()
						if !updatedAt.IsZero() {
							ui.Text(c, "更新于 "+updatedAt.Local().Format("15:04")).
								Font("monospace").
								FontSize(10.5).
								TextColor(p.Muted).
								Shrink(0).
								SingleLine()
						}
					})

					if data != nil {
						reqs, totalToks, models := aggregateTodayUsage(data, now)

						// Summary row
						ui.Row(c).
							FillWidth().
							AlignItems(ui.Center).
							Gap(10).
							Padding(8, 0, 8, 0).
							Margin(0, 0, 6, 0).
							BorderWidth(0, 0, 1, 0).
							BorderColor(p.Border).
							Children(func() {
								ui.Text(c, formatIntComma(reqs)+" 次请求").
									FontSize(12).
									TextColor(p.Muted).
									Grow(1).
									SingleLine()
								ui.Text(c, formatTokensZh(totalToks)+" Token").
									Font("monospace").
									FontSize(12.5).
									FontWeight(700).
									TextColor(p.Ink).
									Shrink(0).
									SingleLine()
							})

						// Model list (max height 248px scrollable)
						if len(models) > 0 {
							ui.Scroll(c.Key("nav-hover-analytics-models")).
								FillWidth().
								MaxHeight(248).
								Children(func() {
									ui.Column(c).FillWidth().Gap(4).Children(func() {
										for _, row := range models {
											dotCol := usageModelColor(row.model, row.provider)
											tip := row.model
											if len(row.providers) > 0 {
												tip += " · " + strings.Join(row.providers, "、")
											}
											ui.Row(c.Key("nav-usage-m-"+row.model)).
												FillWidth().
												AlignItems(ui.Center).
												Gap(8).
												Padding(2, 0).
												Tooltip(tip).
												Children(func() {
													ui.Box(c).
														Size(8, 8).
														Radius(4).
														Background(dotCol).
														Shrink(0)
													ui.Text(c, row.model).
														FontSize(11.5).
														TextColor(p.Ink).
														Grow(1).
														MinWidth(0).
														SingleLine().
														Ellipsis("…")
													ui.Text(c, formatTokensZh(row.totalTokens)).
														Font("monospace").
														FontSize(11.5).
														FontWeight(650).
														TextColor(p.Ink).
														Shrink(0).
														SingleLine()
												})
										}
									})
								})
						} else {
							ui.Text(c, "暂无模型用量").FontSize(11.5).TextColor(p.Muted).Padding(4, 0)
						}

						if errStr != "" {
							ui.Text(c, "更新失败，显示上次数据").FontSize(10.5).TextColor(p.Amber).Padding(6, 0, 0, 0)
						}
					} else {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(10, 0, 2, 0).Children(func() {
							if loading {
								theme.LiveSpinner(c, p, 12)
								ui.Text(c, "正在读取今日用量…").FontSize(11.5).TextColor(p.Muted)
							} else if errStr != "" {
								ui.Text(c, "今日用量暂不可用").FontSize(11.5).TextColor(p.Muted)
							} else {
								ui.Text(c, "今天暂无用量").FontSize(11.5).TextColor(p.Muted)
							}
						})
					}
				})
		})
	})

	n.finalizeHoverState(c, now, anchor.Hovered(), bridgeHovered)
}

func aggregateTodayUsage(data *api.DirectUsageResponse, now time.Time) (int64, int64, []usageModelAgg) {
	if data == nil {
		return 0, 0, nil
	}
	reqs := data.Summary.Requests
	totalToks := data.Summary.TotalTokens
	if strings.ToLower(strings.TrimSpace(data.Range)) != "today" && len(data.Days) > 0 {
		todayStr := now.Local().Format("2006-01-02")
		for _, d := range data.Days {
			if d.Date == todayStr {
				reqs = d.Requests
				totalToks = d.TotalTokens
				break
			}
		}
	}

	byModel := make(map[string]*usageModelAgg, len(data.Models))
	provSeen := make(map[string]map[string]bool)
	for _, row := range data.Models {
		model := strings.TrimSpace(row.Model)
		if model == "" {
			model = "unknown"
		}
		entry, ok := byModel[model]
		if !ok {
			entry = &usageModelAgg{model: model, provider: row.Provider}
			byModel[model] = entry
			provSeen[model] = make(map[string]bool)
		}
		entry.totalTokens += row.TotalTokens
		if prov := strings.TrimSpace(row.Provider); prov != "" && !provSeen[model][prov] {
			provSeen[model][prov] = true
			entry.providers = append(entry.providers, prov)
		}
	}

	out := make([]usageModelAgg, 0, len(byModel))
	for _, entry := range byModel {
		out = append(out, *entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].totalTokens != out[j].totalTokens {
			return out[i].totalTokens > out[j].totalTokens
		}
		return out[i].model < out[j].model
	})
	return reqs, totalToks, out
}

// formatTokensZh mirrors frontend/src/features/analytics/usageFormat.ts formatTokens 1:1.
func formatTokensZh(tokens int64) string {
	if tokens >= 100_000_000 {
		return trimDecimalFloat(float64(tokens)/100_000_000.0) + " 亿"
	}
	if tokens >= 10_000 {
		return trimDecimalFloat(float64(tokens)/10_000.0) + " 万"
	}
	return formatIntComma(tokens)
}

func trimDecimalFloat(v float64) string {
	s := fmt.Sprintf("%.2f", v)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	parts := strings.SplitN(s, ".", 2)
	if n, err := strconv.ParseInt(parts[0], 10, 64); err == nil {
		parts[0] = formatIntComma(n)
	}
	if len(parts) == 2 {
		return parts[0] + "." + parts[1]
	}
	return parts[0]
}

func formatIntComma(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	raw := strconv.FormatInt(n, 10)
	if len(raw) <= 3 {
		if neg {
			return "-" + raw
		}
		return raw
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(raw) % 3
	if rem > 0 {
		b.WriteString(raw[:rem])
		if len(raw) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(raw); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(raw[i : i+3])
	}
	return b.String()
}

// usageModelColor mirrors frontend/src/features/analytics/usageFormat.ts getModelColor 1:1.
func usageModelColor(model, provider string) ui.Color {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "gpt-5.6-sol") || m == "sol":
		return ui.Hex("#EF4444")
	case strings.Contains(m, "gpt-5.6-luna") || m == "luna":
		return ui.Hex("#10B981")
	case strings.Contains(m, "deepseek"):
		return ui.Hex("#3B82F6")
	case strings.Contains(m, "gemini"):
		return ui.Hex("#2563EB")
	case strings.Contains(m, "guolian"):
		return ui.Hex("#8B5CF6")
	case strings.Contains(m, "terra"):
		return ui.Hex("#38BDF8")
	case strings.Contains(m, "grok"):
		return ui.Hex("#06B6D4")
	case strings.Contains(m, "claude"):
		return ui.Hex("#F97316")
	case strings.Contains(m, "astra"):
		return ui.Hex("#A855F7")
	case m == "unknown":
		return ui.Hex("#14B8A6")
	}
	// Deterministic fallback color matching JS hash % 360 hsl(h, 60%, 50%)
	key := provider + "/" + model
	var hash uint32
	for i := 0; i < len(key); i++ {
		hash = hash*31 + uint32(key[i])
	}
	return hslToRGBColor(float64(hash%360), 0.60, 0.50)
}

func hslToRGBColor(h, s, l float64) ui.Color {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60.0, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return ui.RGB(
		uint8(math.Round((r+m)*255)),
		uint8(math.Round((g+m)*255)),
		uint8(math.Round((b+m)*255)),
	)
}

// --- 2. SessionAccountsHoverCard (账号) matching SessionAccountsHoverCard.tsx + AgyQuotaSummary.tsx ---

func resolveSessionAccountTarget(snap navRailSnapshot) navAccountTarget {
	if !snap.HasActiveSession {
		return navAccountTarget{message: "选择会话后可查看对应平台的账号额度。"}
	}
	if !snap.HasActiveAgent || strings.TrimSpace(snap.ActiveAgent.Kind) == "" {
		return navAccountTarget{message: "当前会话的 Agent 信息不可用。"}
	}

	rawKind := strings.ToLower(strings.TrimSpace(snap.ActiveAgent.Kind))
	isSSHKind := strings.HasSuffix(rawKind, "-ssh")
	baseKind := strings.TrimSuffix(rawKind, "-ssh")

	var apiPlat, brandKind, label string
	switch baseKind {
	case "antigravity", "agy":
		apiPlat = "agy"
		brandKind = "antigravity"
		label = "Antigravity"
	case "codex":
		apiPlat = "codex"
		brandKind = "codex"
		label = "Codex"
	case "grok":
		apiPlat = "grok"
		brandKind = "grok"
		label = "Grok"
	default:
		return navAccountTarget{
			message: navAgentKindLabel(baseKind) + " 尚未接入账号管理。",
		}
	}

	sessConn := strings.TrimSpace(snap.ActiveSession.ConnectionID)
	agentConn := strings.TrimSpace(snap.ActiveAgent.ConnectionID)
	if sessConn != "" && agentConn != "" && sessConn != agentConn {
		return navAccountTarget{message: "无法确定当前会话的目标机器。"}
	}
	env := sessConn
	if env == "" {
		env = agentConn
	}
	if env == "" {
		if isSSHKind {
			return navAccountTarget{message: "无法确定当前会话的目标机器。"}
		}
		env = "local"
	}

	machine := "本机"
	if env != "" && env != "local" {
		machine = friendlyMachineLabel(snap.ActiveAgent, env)
	}

	st := strings.ToLower(strings.TrimSpace(snap.ActiveSession.Status))
	activeSess := st == "running" || st == "waiting_approval"

	return navAccountTarget{
		apiPlatform: apiPlat,
		brandKind:   brandKind,
		label:       label,
		envID:       env,
		machine:     machine,
		activeSess:  activeSess,
		valid:       true,
	}
}

func friendlyMachineLabel(ag api.Agent, env string) string {
	if env == "" || env == "local" {
		return "本机"
	}
	if prof := strings.TrimSpace(ag.ProfileName); prof != "" && !strings.HasPrefix(prof, "ssh-") {
		return prof
	}
	// Match AgentSessionFilter.connectionName: extract human-friendly machine tag from agent.Name
	// e.g. "Antigravity · WSL" -> "WSL", "WSL · Hermes" -> "WSL", "Antigravity · Debian" -> "Debian".
	name := strings.TrimSpace(ag.Name)
	if name != "" {
		if parts := strings.Split(name, "·"); len(parts) >= 2 {
			for _, part := range parts {
				cand := strings.TrimSpace(part)
				if cand == "" {
					continue
				}
				low := strings.ToLower(cand)
				if low == "antigravity" || low == "codex" || low == "grok" || low == "hermes" || low == "claude" || low == "claude code" || low == "opencode" {
					continue
				}
				return cand
			}
		}
		if idx := strings.LastIndex(name, "("); idx >= 0 && strings.HasSuffix(name, ")") {
			if inner := strings.TrimSpace(name[idx+1 : len(name)-1]); inner != "" {
				return inner
			}
		}
	}
	return strings.TrimPrefix(strings.TrimPrefix(env, "ssh:"), "wsl:")
}

func navAgentKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "antigravity", "agy":
		return "Antigravity"
	case "codex":
		return "Codex"
	case "grok":
		return "Grok"
	case "claude", "claude-code":
		return "Claude Code"
	case "hermes":
		return "Hermes"
	case "opencode":
		return "OpenCode"
	default:
		if kind == "" {
			return "Agent"
		}
		return strings.ToUpper(kind[:1]) + kind[1:]
	}
}

func (n *NavRail) ensureHoverAccountsLoaded(target navAccountTarget, fresh bool, svc ui.Services) {
	if n.client == nil || !target.valid {
		return
	}
	tKey := target.key()

	n.hoverMu.Lock()
	if n.accountsCache.loading && n.accountsCache.targetKey == tKey && !fresh {
		n.hoverMu.Unlock()
		return
	}
	if !fresh && n.accountsCache.targetKey == tKey && !n.accountsCache.fetchedAt.IsZero() && time.Since(n.accountsCache.fetchedAt) < navAccountCacheTTL {
		n.hoverMu.Unlock()
		return
	}
	if n.accountsCache.targetKey != tKey {
		n.accountsCache = navAccountsCache{
			targetKey:      tKey,
			quotaSupported: true,
			quotas:         make(map[string]*api.AgyQuota),
		}
	}
	n.accountsCache.loading = true
	if fresh {
		n.accountsCache.refreshing = true
	}
	n.accountsCache.err = ""
	n.hoverMu.Unlock()
	svc.Invalidate()

	go func(tgt navAccountTarget, isFresh bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		var (
			accs             []api.AgyAccount
			curID            string
			resolvedMachine  = tgt.machine
			quotaSupported   = true
			isolatedQuotaSup bool
			quotaPaused      bool
			quotaCurrentOnly bool
			quotas           = make(map[string]*api.AgyQuota)
			errs             []string
		)

		if tgt.apiPlatform == "agy" {
			if targets, tErr := n.client.ListAgyAccountTargets(ctx); tErr == nil {
				for _, item := range targets {
					if item.ID == tgt.envID && strings.TrimSpace(item.Name) != "" {
						resolvedMachine = strings.TrimSpace(item.Name)
						break
					}
				}
			}
			st, stErr := n.client.GetAgyAccountState(ctx, tgt.envID, isFresh)
			if stErr != nil {
				errs = append(errs, stErr.Error())
			} else {
				curID = st.CurrentAccountID
				quotaSupported = st.QuotaSupported
				isolatedQuotaSup = st.IsolatedQuotaSupported
				quotaPaused = st.QuotaPaused
				quotaCurrentOnly = st.QuotaCurrentOnly
			}
			list, lErr := n.client.ListAgyAccounts(ctx)
			if lErr != nil {
				errs = append(errs, lErr.Error())
			} else {
				accs = list
			}
			if !quotaPaused && quotaSupported {
				maxFetch := len(accs)
				if maxFetch > 8 {
					maxFetch = 8
				}
				for i := 0; i < maxFetch; i++ {
					acc := accs[i]
					if quotaCurrentOnly && !isolatedQuotaSup && curID != "" && acc.ID != curID {
						continue
					}
					if q, qErr := n.client.GetAgyQuota(ctx, tgt.envID, acc.ID, isFresh); qErr == nil {
						qCopy := q
						quotas[acc.ID] = &qCopy
					}
				}
			}
		} else {
			if targets, tErr := n.client.ListPlatformAccountTargets(ctx, tgt.apiPlatform); tErr == nil {
				for _, item := range targets {
					if item.ID == tgt.envID && strings.TrimSpace(item.Name) != "" {
						resolvedMachine = strings.TrimSpace(item.Name)
						break
					}
				}
			}
			st, stErr := n.client.GetPlatformAccountState(ctx, tgt.apiPlatform, tgt.envID, isFresh)
			if stErr != nil {
				errs = append(errs, stErr.Error())
			} else {
				curID = st.CurrentAccountID
				quotaSupported = st.QuotaSupported
			}
			list, lErr := n.client.ListPlatformAccounts(ctx, tgt.apiPlatform)
			if lErr != nil {
				errs = append(errs, lErr.Error())
			} else {
				accs = list
			}
			if quotaSupported {
				maxFetch := len(accs)
				if maxFetch > 8 {
					maxFetch = 8
				}
				for i := 0; i < maxFetch; i++ {
					acc := accs[i]
					if raw, qErr := n.client.GetPlatformAccountQuota(ctx, tgt.apiPlatform, tgt.envID, acc.ID, isFresh); qErr == nil {
						if norm := normalizeHoverPlatformQuota(tgt.apiPlatform, raw); norm != nil {
							quotas[acc.ID] = norm
						}
					}
				}
			}
		}

		now := time.Now()
		n.hoverMu.Lock()
		if n.accountsCache.targetKey == tgt.key() {
			n.accountsCache.loading = false
			n.accountsCache.refreshing = false
			n.accountsCache.fetchedAt = now
			if resolvedMachine != "" {
				n.accountsCache.machineLabel = resolvedMachine
			}
			if accs != nil {
				n.accountsCache.accounts = accs
			}
			n.accountsCache.currentAccountID = curID
			n.accountsCache.quotaSupported = quotaSupported
			n.accountsCache.isolatedQuotaSupported = isolatedQuotaSup
			n.accountsCache.quotaPaused = quotaPaused
			n.accountsCache.quotaCurrentOnly = quotaCurrentOnly
			if n.accountsCache.quotas == nil {
				n.accountsCache.quotas = make(map[string]*api.AgyQuota)
			}
			for id, q := range quotas {
				n.accountsCache.quotas[id] = q
			}
			n.accountsCache.err = strings.Join(errs, " · ")
		}
		n.hoverMu.Unlock()
		svc.Invalidate()
	}(target, fresh)
}

func (n *NavRail) switchHoverAccount(target navAccountTarget, accountID string, force bool, svc ui.Services) {
	if n.client == nil || !target.valid || strings.TrimSpace(accountID) == "" {
		return
	}
	n.hoverMu.Lock()
	n.accountsCache.switching = true
	n.accountsCache.err = ""
	n.hoverMu.Unlock()
	svc.Invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		var res api.AccountSwitchResult
		var err error
		if target.apiPlatform == "agy" {
			res, err = n.client.SwitchAgyAccount(ctx, target.envID, accountID, force)
		} else {
			res, err = n.client.SwitchPlatformAccount(ctx, target.apiPlatform, target.envID, accountID, force)
		}

		n.hoverMu.Lock()
		n.accountsCache.switching = false
		if err != nil {
			n.accountsCache.err = "切换账号失败：" + err.Error()
		} else {
			if res.AccountID != "" {
				n.accountsCache.currentAccountID = res.AccountID
			} else {
				n.accountsCache.currentAccountID = accountID
			}
		}
		n.hoverMu.Unlock()

		if err == nil {
			if n.store != nil {
				n.store.PushToast("已切换 "+target.label+" 账号", state.ToastSuccess, 2800*time.Millisecond)
			}
			n.ensureHoverAccountsLoaded(target, false, svc)
			return
		}
		svc.Invalidate()
	}()
}

func (n *NavRail) renderAccountsHoverCard(c *ui.Context, p theme.Palette, snap navRailSnapshot, now time.Time, anchor ui.Element) {
	target := resolveSessionAccountTarget(snap)
	svc := c.Services()

	shadow := ui.RGBA(18, 19, 24, 0.18)
	if p.Dark {
		shadow = ui.RGBA(0, 0, 0, 0.56)
	}

	var bridgeHovered bool
	ui.Overlay(c, func() {
		bridge := ui.Box(c.Key("nav-hover-accounts-bridge")).
			AttachTo(anchor, ui.AnchorTopRight, ui.AnchorTopLeft).
			Padding(0, 0, 0, 10)
		bridgeHovered = bridge.Hovered()

		bridge.Children(func() {
			if !target.valid {
				ui.Column(c.Key("nav-hover-accounts-empty")).
					Width(310).
					Padding(11, 14).
					Radius(11).
					Background(p.CardBg).
					Border(1, p.BorderStrong).
					Shadow(0, 12, 28, -4, shadow).
					Role(ui.RoleRegion).
					Label("会话账号额度").
					Children(func() {
						ui.Text(c, target.message).FontSize(12).TextColor(p.Muted).Wrap()
					})
				return
			}

			n.hoverMu.RLock()
			cache := n.accountsCache
			var accs []api.AgyAccount
			var quotas map[string]*api.AgyQuota
			if cache.targetKey == target.key() {
				accs = append([]api.AgyAccount(nil), cache.accounts...)
				quotas = make(map[string]*api.AgyQuota, len(cache.quotas))
				for k, v := range cache.quotas {
					quotas[k] = v
				}
			}
			n.hoverMu.RUnlock()

			// Clear stale confirmation if active session switched targets.
			if n.hover.confirmSwitchAcc != nil && n.hover.confirmSwitchKey != target.key() {
				n.hover.confirmSwitchAcc = nil
			}

			titleText := target.label + " 额度"
			if cache.quotaPaused {
				titleText = target.label + " 账号"
			}

			machineLabel := target.machine
			if cache.targetKey == target.key() && strings.TrimSpace(cache.machineLabel) != "" {
				machineLabel = strings.TrimSpace(cache.machineLabel)
			}

			ui.Column(c.Key("nav-hover-accounts-card")).
				Width(468).
				MaxHeight(460).
				Padding(11, 13).
				Gap(6).
				Radius(11).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Shadow(0, 14, 32, -6, shadow).
				Role(ui.RoleRegion).
				Label(fmt.Sprintf("%s · %s 账号额度", target.label, machineLabel)).
				Children(func() {
					// Heading row: Brand icon + "<Platform> 额度" + machine label + crisp blue "刷新额度" button (1:1 orig_04_hover_accounts)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Shrink(0).Children(func() {
						if bmp := theme.AgentBrandBitmap(target.brandKind, p.Dark); bmp != nil {
							ui.Image(c, bmp).Size(20, 20).Fit(ui.Contain).Shrink(0)
						}
						ui.Text(c, titleText).FontSize(13).FontWeight(700).TextColor(p.Ink).Shrink(0).SingleLine()
						ui.Text(c, machineLabel).FontSize(11.5).TextColor(p.Muted).Shrink(0).SingleLine()
						ui.Spacer(c)
						if !cache.quotaPaused {
							refBtn := ui.ButtonBase(c.Key("nav-acc-hover-refresh")).
								Height(24).
								Padding(0, 8).
								Gap(5).
								Radius(6).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("刷新额度").
								Disabled(cache.switching || cache.refreshing).
								Shrink(0)
							if refBtn.Hovered() {
								refBtn.Background(p.BlueSoft)
							}
							refBtn.Children(func() {
								if cache.refreshing {
									theme.LiveSpinner(c, p, 11)
								}
								ui.Text(c, "刷新额度").FontSize(12).FontWeight(650).TextColor(p.Blue).SingleLine()
							})
							if refBtn.Clicked() {
								n.ensureHoverAccountsLoaded(target, true, svc)
							}
						}
					})

					// Inline switch confirmation strip (when switching with active session or unsaved current account)
					if n.hover.confirmSwitchAcc != nil {
						acc := *n.hover.confirmSwitchAcc
						confirmMsg := fmt.Sprintf("当前会话正在运行，确认将 %s · %s 切换至「%s」？", target.label, target.machine, acc.Name)
						if n.hover.confirmUnsaved {
							confirmMsg = fmt.Sprintf("当前账号尚未保存，切换至「%s」将覆盖当前登录态，确认继续？", acc.Name)
						}
						ui.Column(c.Key("nav-acc-confirm-box")).
							FillWidth().
							Padding(8, 10).
							Gap(6).
							Radius(8).
							Background(p.AmberSoft).
							Border(1, p.Amber).
							Shrink(0).
							Children(func() {
								ui.Text(c, confirmMsg).FontSize(11.5).TextColor(p.Ink).Wrap()
								ui.Row(c).Gap(6).Justify(ui.End).FillWidth().Children(func() {
									cancelBtn := ui.ButtonBase(c.Key("nav-acc-confirm-cancel")).
										Height(24).Padding(0, 9).Radius(6).
										Background(p.CardBg).Border(1, p.Border).
										AlignItems(ui.Center).Cursor(ui.CursorPointer).
										Label("取消切换")
									cancelBtn.Children(func() {
										ui.Text(c, "取消").FontSize(11).TextColor(p.Ink).SingleLine()
									})
									if cancelBtn.Clicked() {
										n.hover.confirmSwitchAcc = nil
									}

									okBtn := ui.ButtonBase(c.Key("nav-acc-confirm-ok")).
										Height(24).Padding(0, 10).Radius(6).
										Background(p.Orange).
										AlignItems(ui.Center).Cursor(ui.CursorPointer).
										Label("确认切换")
									okBtn.Children(func() {
										ui.Text(c, "确认切换").FontSize(11).FontWeight(650).TextColor(p.SubmitInk).SingleLine()
									})
									if okBtn.Clicked() {
										n.hover.confirmSwitchAcc = nil
										n.switchHoverAccount(target, acc.ID, true, svc)
									}
								})
							})
					}

					// Status & error notices
					if cache.quotaPaused {
						ui.Text(c, "AGY 额度查询已暂停，仍可快速切换账号。").FontSize(11.5).TextColor(p.Muted).Wrap()
					}
					if cache.loading && len(accs) == 0 {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(4, 0).Children(func() {
							theme.LiveSpinner(c, p, 12)
							ui.Text(c, "正在读取账号…").FontSize(11.5).TextColor(p.Muted)
						})
					}
					if cache.err != "" {
						ui.Text(c, cache.err).FontSize(11).TextColor(p.Red).Wrap()
					}
					if cache.switching {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(2, 0).Children(func() {
							theme.LiveSpinner(c, p, 12)
							ui.Text(c, "正在更新目标 Agent 的账号…").FontSize(11.5).TextColor(p.Orange)
						})
					}
					if !cache.loading && len(accs) == 0 && cache.err == "" {
						ui.Text(c, "暂无账号，可在账号管理中导入。").FontSize(11.5).TextColor(p.Muted).Padding(4, 0)
					}

					// Scrollable accounts list
					if len(accs) > 0 {
						ui.Scroll(c.Key("nav-hover-accounts-scroll")).
							FillWidth().
							MaxHeight(340).
							Children(func() {
								ui.Column(c).FillWidth().Gap(0).Children(func() {
									for _, acc := range accs {
										acc := acc
										isCurrent := acc.Current || (cache.currentAccountID != "" && acc.ID == cache.currentAccountID)
										q := quotas[acc.ID]
										rowBg := ui.Transparent
										if isCurrent {
											if p.Dark {
												rowBg = ui.RGBA(59, 130, 246, 0.14)
											} else {
												rowBg = ui.Hex("#EEF4FF")
											}
										}

										ui.Column(c.Key("nav-acc-item-"+acc.ID)).
											FillWidth().
											Padding(7, 7).
											Gap(4).
											Radius(6).
											Background(rowBg).
											BorderWidth(1, 0, 0, 0).
											BorderColor(p.Border).
											Children(func() {
												// Row top line: Name + Tier pill + updated stamp + 当前使用 / 切换
												ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).MinHeight(24).Children(func() {
													accName := strings.TrimSpace(acc.Name)
													if accName == "" {
														accName = acc.ID
													}
													ui.Text(c, accName).
														FontSize(12.5).
														FontWeight(650).
														TextColor(p.Ink).
														SingleLine().
														Ellipsis("…").
														MaxWidth(160)

													plan := ""
													if q != nil {
														plan = strings.TrimSpace(q.Plan)
														if plan == "" {
															plan = strings.TrimSpace(q.TierID)
														}
													}
													if plan != "" {
														cleanPlan := stripPlanPrefix(plan)
														ui.Box(c).
															Padding(1, 6).
															Radius(5).
															Background(p.WellBg).
															Border(1, p.Border).
															Shrink(0).
															Children(func() {
																ui.Text(c, cleanPlan).
																	FontSize(10).
																	FontWeight(650).
																	TextColor(p.Muted).
																	SingleLine()
															})
													}

													ui.Spacer(c)

													if q != nil && strings.TrimSpace(q.AsOf) != "" {
														if st := formatHoverStamp(q.AsOf); st != "" {
															ui.Text(c, "更新于 "+st).
																Font("monospace").
																FontSize(9.5).
																TextColor(p.Subtle).
																Shrink(0).
																SingleLine()
														}
													}

													if isCurrent {
														ui.Row(c).
															Padding(2, 8).
															Gap(4).
															Radius(99).
															Background(p.CardBg).
															Border(1, p.Border).
															AlignItems(ui.Center).
															Shrink(0).
															Children(func() {
																ui.Box(c).Size(5, 5).Radius(3).Background(p.Blue).Shrink(0)
																ui.Text(c, "当前使用").
																	FontSize(10.5).
																	FontWeight(650).
																	TextColor(p.Blue).
																	SingleLine()
															})
													} else {
														swBtn := ui.ButtonBase(c.Key("nav-acc-switch-"+acc.ID)).
															Height(23).
															Padding(0, 9).
															Radius(6).
															Background(p.WellBg).
															Border(1, p.BorderStrong).
															AlignItems(ui.Center).
															Cursor(ui.CursorPointer).
															Label("切换到 " + accName).
															Disabled(cache.switching || cache.refreshing).
															Shrink(0)
														if swBtn.Hovered() {
															swBtn.Background(p.OrangeSoft).Border(1, p.Orange)
														}
														swBtn.Children(func() {
															fg := p.Ink
															if swBtn.Hovered() {
																fg = p.Orange
															}
															ui.Text(c, "切换").FontSize(11).FontWeight(650).TextColor(fg).SingleLine()
														})
														if swBtn.Clicked() {
															unsaved := cache.currentAccountID == "current"
															if unsaved || target.activeSess {
																accCopy := acc
																n.hover.confirmSwitchAcc = &accCopy
																n.hover.confirmSwitchKey = target.key()
																n.hover.confirmUnsaved = unsaved
															} else {
																n.switchHoverAccount(target, acc.ID, false, svc)
															}
														}
													}
												})

												// Quota summary rows (matching AgyQuotaSummary.tsx 1:1)
												if !cache.quotaPaused {
													switch {
													case q != nil:
														renderCompactQuotaSummary(c, p, acc.ID, q)
													case !cache.quotaSupported:
														ui.Text(c, "此目标不支持刷新额度").FontSize(10.5).TextColor(p.Subtle)
													case cache.loading || cache.refreshing:
														ui.Text(c, "正在读取最新额度…").FontSize(10.5).TextColor(p.Subtle)
													case cache.quotaCurrentOnly && !isCurrent:
														ui.Text(c, "切换后可查看额度").FontSize(10.5).TextColor(p.Subtle)
													default:
														ui.Text(c, "尚未刷新").FontSize(10.5).TextColor(p.Subtle)
													}
												}
											})
									}
								})
							})
					}
				})
		})
	})

	n.finalizeHoverState(c, now, anchor.Hovered(), bridgeHovered)
}

type hoverPeriodEntry struct {
	group  string
	color  int
	bucket api.AgyQuotaBucket
}

type hoverPeriodRow struct {
	period  string
	order   int
	entries []hoverPeriodEntry
}

func renderCompactQuotaSummary(c *ui.Context, p theme.Palette, accID string, q *api.AgyQuota) {
	if q == nil {
		return
	}
	periodMap := make(map[string]*hoverPeriodRow)
	for gi, grp := range q.Groups {
		for _, b := range grp.Buckets {
			period := hoverWindowName(b.Window, b.Name)
			row, ok := periodMap[period]
			if !ok {
				row = &hoverPeriodRow{period: period, order: hoverWindowOrder(b.Window)}
				periodMap[period] = row
			}
			row.entries = append(row.entries, hoverPeriodEntry{
				group:  grp.Name,
				color:  gi % 3,
				bucket: b,
			})
		}
	}
	if len(periodMap) == 0 {
		msg := strings.TrimSpace(q.Detail)
		if msg == "" {
			msg = strings.TrimSpace(q.AccountLabel)
		}
		if msg == "" {
			msg = "暂无额度数据"
		}
		ui.Text(c, msg).FontSize(10.5).TextColor(p.Subtle)
		return
	}

	rows := make([]*hoverPeriodRow, 0, len(periodMap))
	for _, r := range periodMap {
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].order != rows[j].order {
			return rows[i].order < rows[j].order
		}
		return rows[i].period < rows[j].period
	})

	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for _, r := range rows {
			ui.Row(c.Key("nav-qs-"+accID+"-"+r.period)).
				FillWidth().
				AlignItems(ui.Center).
				Gap(8).
				Children(func() {
					ui.Text(c, r.period).
						FontSize(10.5).
						TextColor(p.Muted).
						Width(44).
						Shrink(0).
						SingleLine()
					ui.Row(c).Grow(1).MinWidth(0).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
						for _, e := range r.entries {
							dotCol := p.Blue
							switch e.color {
							case 1:
								dotCol = p.Emerald
							case 2:
								dotCol = p.Orange
							}
							pct := e.bucket.RemainingFraction * 100
							if pct < 0 {
								pct = 0
							}
							if pct > 100 {
								pct = 100
							}
							pctColor := p.Ink
							if pct <= 0.01 {
								pctColor = p.Red
							} else if pct <= 25 {
								pctColor = p.Amber
							}
							shortGrp := hoverShortGroupLabel(e.group)
							pctStr := fmt.Sprintf("%.0f%%", math.Round(pct))
							resetStr := ""
							if e.bucket.ResetAt > 0 {
								if st := formatHoverResetUnix(e.bucket.ResetAt); st != "" {
									if len(r.entries) > 1 {
										resetStr = "↻" + st
									} else {
										resetStr = st + " 重置"
									}
								}
							}
							ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
								ui.Box(c).Size(5, 5).Radius(3).Background(dotCol).Shrink(0)
								ui.Text(c, shortGrp).FontSize(11).TextColor(p.Muted).SingleLine()
								ui.Text(c, pctStr).Font("monospace").FontSize(11).FontWeight(700).TextColor(pctColor).SingleLine()
								if resetStr != "" {
									ui.Text(c, resetStr).Font("monospace").FontSize(9.5).TextColor(p.Subtle).SingleLine()
								}
							})
						}
					})
				})
		}
		if strings.TrimSpace(q.Detail) != "" {
			ui.Text(c, strings.TrimSpace(q.Detail)).FontSize(10).TextColor(p.Subtle).Wrap()
		}
	})
}

func hoverShortGroupLabel(name string) string {
	switch strings.TrimSpace(name) {
	case "Gemini Models":
		return "Gemini"
	case "Claude and GPT models":
		return "Claude / GPT"
	default:
		return strings.TrimSpace(name)
	}
}

func hoverWindowOrder(win string) int {
	switch strings.ToLower(strings.TrimSpace(win)) {
	case "5h", "five_hour":
		return 0
	case "weekly", "week", "7d":
		return 1
	default:
		return 2
	}
}

func hoverWindowName(win, name string) string {
	switch hoverWindowOrder(win) {
	case 0:
		return "5 小时"
	case 1:
		return "每周"
	default:
		if strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
		if strings.TrimSpace(win) != "" {
			return strings.TrimSpace(win)
		}
		return "额度"
	}
}

func stripPlanPrefix(plan string) string {
	s := strings.TrimSpace(plan)
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "google ai ") {
		return strings.TrimSpace(s[len("google ai "):])
	}
	if strings.HasPrefix(low, "chatgpt ") {
		return strings.TrimSpace(s[len("chatgpt "):])
	}
	return s
}

func formatHoverStamp(iso string) string {
	iso = strings.TrimSpace(iso)
	if iso == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, iso); err == nil {
			return t.Local().Format("01-02 15:04")
		}
	}
	return iso
}

func formatHoverResetUnix(resetAt int64) string {
	if resetAt <= 0 {
		return ""
	}
	ts := resetAt
	if ts > 1_000_000_000_000 {
		ts /= 1000
	}
	return time.Unix(ts, 0).Local().Format("01-02 15:04")
}

func normalizeHoverPlatformQuota(platform string, raw map[string]any) *api.AgyQuota {
	if len(raw) == 0 {
		return nil
	}
	if b, err := json.Marshal(raw); err == nil {
		var structured api.AgyQuota
		if err := json.Unmarshal(b, &structured); err == nil && len(structured.Groups) > 0 {
			return &structured
		}
	}
	var buckets []api.AgyQuotaBucket
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f, ok := hoverAnyFloat(raw[k])
		if !ok {
			continue
		}
		lk := strings.ToLower(k)
		if !strings.Contains(lk, "pct") && !strings.Contains(lk, "percent") && !strings.Contains(lk, "remaining") && !strings.Contains(lk, "fraction") {
			continue
		}
		frac := f
		if frac > 1.0 {
			frac = frac / 100.0
		}
		if frac < 0 {
			frac = 0
		}
		if frac > 1 {
			frac = 1
		}
		win := ""
		if strings.Contains(lk, "weekly") || strings.Contains(lk, "7d") {
			win = "weekly"
		} else if strings.Contains(lk, "5h") || strings.Contains(lk, "five_hour") || strings.Contains(lk, "short") {
			win = "5h"
		}
		buckets = append(buckets, api.AgyQuotaBucket{
			ID:                k,
			Name:              k,
			Window:            win,
			RemainingFraction: frac,
		})
	}
	if len(buckets) == 0 {
		return nil
	}
	plan := ""
	for _, pk := range []string{"plan", "tier", "tier_id"} {
		if s, ok := raw[pk].(string); ok && strings.TrimSpace(s) != "" {
			plan = strings.TrimSpace(s)
			break
		}
	}
	return &api.AgyQuota{
		Plan: plan,
		Groups: []api.AgyQuotaGroup{
			{Name: strings.ToUpper(platform), Buckets: buckets},
		},
	}
}

func hoverAnyFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

// --- 3. Collapsed Session Rail Hover-Peek Overlay (Sidebar.tsx:650-653, 950-974) ---

func (n *NavRail) renderSidebarPeekOverlay(c *ui.Context, p theme.Palette, now time.Time, anchor ui.Element) {
	shadow := ui.RGBA(18, 19, 24, 0.20)
	if p.Dark {
		shadow = ui.RGBA(0, 0, 0, 0.56)
	}

	var peekHovered bool
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("nav-sidebar-peek-overlay")).
			Absolute().
			Left(theme.NavRailWidth).
			Top(0).
			Bottom(0).
			Width(theme.SidebarWidth).
			Background(p.SidebarBg).
			BorderWidth(0, 1, 0, 0).
			BorderColor(p.BorderStrong).
			Shadow(8, 0, 28, -4, shadow).
			Role(ui.RoleRegion).
			Label("临时展开项目会话侧栏")
		peekHovered = panel.Hovered()

		panel.Children(func() {
			// Peek header matching Sidebar.tsx .sidebar-peek-header: title + "固定侧栏 (Ctrl+B)" pin button
			ui.Row(c.Key("nav-sidebar-peek-header")).
				FillWidth().
				Padding(9, 12, 7, 12).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0).
				Children(func() {
					ui.Text(c, "项目会话").FontSize(11.5).FontWeight(650).TextColor(p.Muted).Grow(1).SingleLine()
					pinBtn := ui.ButtonBase(c.Key("nav-sidebar-peek-pin")).
						Height(24).
						Padding(0, 8).
						Gap(4).
						Radius(6).
						Background(p.CardBg).
						Border(1, p.Border).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("固定侧栏").
						Tooltip("固定侧栏 (Ctrl+B)").
						Shrink(0)
					if pinBtn.Hovered() {
						pinBtn.Background(p.CardHover).Border(1, p.Orange)
					}
					pinBtn.Children(func() {
						fg := p.Muted
						if pinBtn.Hovered() {
							fg = p.Orange
						}
						if ic := theme.Icon("pin"); ic != nil {
							ui.Icon(c, ic).FontSize(12).TextColor(fg)
						}
						ui.Text(c, "固定侧栏").FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
					})
					if pinBtn.Clicked() {
						n.CloseHoverCards()
						if n.store != nil {
							n.store.Update(func(st *state.State) {
								st.Sidebar.Collapsed = false
							})
						}
					}
				})

			// Interactive session rail body
			ui.Box(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
				if n.cb.RenderPeekContent != nil {
					n.cb.RenderPeekContent(c)
				}
			})
		})
	})

	triggerHovered := anchor != (ui.Element{}) && anchor.Hovered()
	n.finalizeHoverState(c, now, triggerHovered, peekHovered)
}
