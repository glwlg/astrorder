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

	"github.com/egoist/mygo/style"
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
	active  string
	pending string
	canPeek bool

	analyticsHovered bool
	accountsHovered  bool
	peekHovered      bool
	panelHovered     bool
	panelKind        string

	openCancel  func()
	closeCancel func()
	openGen     uint64
	closeGen    uint64

	confirmSwitchKey string
	confirmSwitchAcc *api.AgyAccount
	confirmUnsaved   bool
}

func (n *NavRail) isTriggerHoveredLocked(kind string) bool {
	switch kind {
	case hoverKindAnalytics:
		return n.hover.analyticsHovered
	case hoverKindAccounts:
		return n.hover.accountsHovered
	case hoverKindPeek:
		return n.hover.canPeek && n.hover.peekHovered
	default:
		return false
	}
}

func (n *NavRail) setTriggerHoveredLocked(kind string, in bool) {
	switch kind {
	case hoverKindAnalytics:
		n.hover.analyticsHovered = in
	case hoverKindAccounts:
		n.hover.accountsHovered = in
	case hoverKindPeek:
		n.hover.peekHovered = in
	}
}

func (n *NavRail) cancelHoverTimers() {
	if n == nil {
		return
	}
	n.hoverMu.Lock()
	openCancel := n.hover.openCancel
	closeCancel := n.hover.closeCancel
	n.hover.openCancel = nil
	n.hover.closeCancel = nil
	n.hover.openGen++
	n.hover.closeGen++
	n.hoverMu.Unlock()

	if openCancel != nil {
		openCancel()
	}
	if closeCancel != nil {
		closeCancel()
	}
}

func (n *NavRail) setCanPeek(canPeek bool) {
	if n == nil {
		return
	}
	var openCancel, closeCancel func()
	n.hoverMu.Lock()
	n.hover.canPeek = canPeek
	if !canPeek {
		if n.hover.pending == hoverKindPeek {
			n.hover.pending = hoverKindNone
			openCancel = n.hover.openCancel
			n.hover.openCancel = nil
			n.hover.openGen++
		}
		if n.hover.active == hoverKindPeek {
			n.hover.active = hoverKindNone
			n.hover.panelHovered = false
			n.hover.panelKind = hoverKindNone
			closeCancel = n.hover.closeCancel
			n.hover.closeCancel = nil
			n.hover.closeGen++
		}
	}
	n.hoverMu.Unlock()

	if openCancel != nil {
		openCancel()
	}
	if closeCancel != nil {
		closeCancel()
	}
}

func (n *NavRail) prefetchHoverData(kind string) {
	switch kind {
	case hoverKindAnalytics:
		n.ensureUsageLoaded(false)
	case hoverKindAccounts:
		target := resolveSessionAccountTarget(n.snapshot())
		if target.valid {
			n.ensureHoverAccountsLoaded(target, false)
		}
	}
}

func (n *NavRail) hasActiveSessionDrag() bool {
	return n != nil && n.store != nil && n.store.ActiveSessionDrag() != nil
}

func (n *NavRail) scheduleHoverClose(c *ui.Context, kind string) {
	if n == nil || kind == hoverKindNone {
		return
	}
	if c == nil {
		c = ui.Current()
	}
	if c == nil {
		return
	}

	n.hoverMu.Lock()
	if n.hover.active != kind || n.isTriggerHoveredLocked(kind) || (n.hover.panelHovered && n.hover.panelKind == kind) {
		n.hoverMu.Unlock()
		return
	}
	oldClose := n.hover.closeCancel
	n.hover.closeCancel = nil
	n.hover.closeGen++
	gen := n.hover.closeGen
	n.hoverMu.Unlock()

	if oldClose != nil {
		oldClose()
	}

	cancel := c.After(navHoverCloseDelay, func() {
		if kind == hoverKindPeek && n.hasActiveSessionDrag() {
			n.scheduleHoverClose(c, kind)
			return
		}
		n.hoverMu.Lock()
		if n.hover.closeGen != gen || n.hover.active != kind {
			n.hoverMu.Unlock()
			return
		}
		n.hover.closeCancel = nil
		if n.isTriggerHoveredLocked(kind) || (n.hover.panelHovered && n.hover.panelKind == kind) {
			n.hoverMu.Unlock()
			return
		}
		n.hover.active = hoverKindNone
		n.hover.panelHovered = false
		n.hover.panelKind = hoverKindNone
		n.hover.confirmSwitchAcc = nil
		n.hover.confirmSwitchKey = ""
		n.hover.confirmUnsaved = false
		n.hoverMu.Unlock()

		n.bumpHover()
	})

	n.hoverMu.Lock()
	if n.hover.closeGen == gen {
		n.hover.closeCancel = cancel
		n.hoverMu.Unlock()
		return
	}
	n.hoverMu.Unlock()
	cancel()
}

func (n *NavRail) onHoverTriggerChange(c *ui.Context, kind string, in bool) {
	if n == nil || kind == hoverKindNone {
		return
	}
	if c == nil {
		c = ui.Current()
	}

	if in {
		n.hoverMu.Lock()
		n.setTriggerHoveredLocked(kind, true)
		if kind == hoverKindPeek && !n.hover.canPeek {
			n.hoverMu.Unlock()
			return
		}
		if n.hover.active == kind {
			oldClose := n.hover.closeCancel
			n.hover.closeCancel = nil
			n.hover.closeGen++
			oldOpen := n.hover.openCancel
			n.hover.openCancel = nil
			n.hover.openGen++
			n.hover.pending = hoverKindNone
			n.hoverMu.Unlock()

			if oldClose != nil {
				oldClose()
			}
			if oldOpen != nil {
				oldOpen()
			}
			n.prefetchHoverData(kind)
			return
		}

		oldOpen := n.hover.openCancel
		n.hover.openCancel = nil
		n.hover.pending = kind
		n.hover.openGen++
		gen := n.hover.openGen
		n.hoverMu.Unlock()

		if oldOpen != nil {
			oldOpen()
		}

		// Pre-fetch lazily as soon as user starts hovering 统计 or 账号 so data is hot when the card appears.
		n.prefetchHoverData(kind)

		if c == nil {
			return
		}
		cancel := c.After(navHoverOpenDelay, func() {
			var staleClose func()
			n.hoverMu.Lock()
			if n.hover.openGen != gen || n.hover.pending != kind {
				n.hoverMu.Unlock()
				return
			}
			n.hover.openCancel = nil
			if !n.isTriggerHoveredLocked(kind) {
				n.hover.pending = hoverKindNone
				n.hoverMu.Unlock()
				return
			}
			staleClose = n.hover.closeCancel
			n.hover.closeCancel = nil
			n.hover.closeGen++

			prevActive := n.hover.active
			n.hover.active = kind
			n.hover.pending = hoverKindNone
			if prevActive != kind {
				n.hover.panelHovered = false
				n.hover.panelKind = hoverKindNone
			}
			if kind != hoverKindAccounts {
				n.hover.confirmSwitchAcc = nil
				n.hover.confirmSwitchKey = ""
				n.hover.confirmUnsaved = false
			}
			n.hoverMu.Unlock()

			if staleClose != nil {
				staleClose()
			}
			n.bumpHover()
		})

		n.hoverMu.Lock()
		if n.hover.openGen == gen {
			n.hover.openCancel = cancel
			n.hoverMu.Unlock()
			return
		}
		n.hoverMu.Unlock()
		cancel()
		return
	}

	var oldOpen func()
	var needClose bool
	n.hoverMu.Lock()
	n.setTriggerHoveredLocked(kind, false)
	if n.hover.pending == kind {
		oldOpen = n.hover.openCancel
		n.hover.openCancel = nil
		n.hover.openGen++
		n.hover.pending = hoverKindNone
	}
	if n.hover.active == kind && !(n.hover.panelHovered && n.hover.panelKind == kind) {
		needClose = true
	}
	n.hoverMu.Unlock()

	if oldOpen != nil {
		oldOpen()
	}
	if needClose {
		n.scheduleHoverClose(c, kind)
	}
}

func (n *NavRail) onHoverPanelChange(c *ui.Context, kind string, in bool) {
	if n == nil || kind == hoverKindNone {
		return
	}
	if c == nil {
		c = ui.Current()
	}

	if in {
		var oldClose func()
		n.hoverMu.Lock()
		if n.hover.active != kind {
			n.hoverMu.Unlock()
			return
		}
		n.hover.panelHovered = true
		n.hover.panelKind = kind
		oldClose = n.hover.closeCancel
		n.hover.closeCancel = nil
		n.hover.closeGen++
		n.hoverMu.Unlock()

		if oldClose != nil {
			oldClose()
		}
		return
	}

	var needClose bool
	n.hoverMu.Lock()
	if n.hover.panelKind == kind {
		n.hover.panelHovered = false
		n.hover.panelKind = hoverKindNone
	}
	if n.hover.active == kind && !n.isTriggerHoveredLocked(kind) {
		needClose = true
	}
	n.hoverMu.Unlock()

	if needClose {
		n.scheduleHoverClose(c, kind)
	}
}

// CloseHoverCards immediately dismisses any open NavRail hover card or peek overlay.
func (n *NavRail) CloseHoverCards() {
	if n == nil {
		return
	}
	n.hoverMu.Lock()
	openCancel := n.hover.openCancel
	closeCancel := n.hover.closeCancel
	n.hover.openCancel = nil
	n.hover.closeCancel = nil
	n.hover.openGen++
	n.hover.closeGen++
	changed := n.hover.active != hoverKindNone ||
		n.hover.pending != hoverKindNone ||
		n.hover.panelHovered ||
		n.hover.confirmSwitchAcc != nil
	n.hover.active = hoverKindNone
	n.hover.pending = hoverKindNone
	n.hover.panelHovered = false
	n.hover.panelKind = hoverKindNone
	n.hover.confirmSwitchAcc = nil
	n.hover.confirmSwitchKey = ""
	n.hover.confirmUnsaved = false
	n.hoverMu.Unlock()

	if openCancel != nil {
		openCancel()
	}
	if closeCancel != nil {
		closeCancel()
	}
	if changed {
		n.hoverLocalRev().Notify()
	}
}

func (n *NavRail) trackDark() bool {
	if n != nil && n.store != nil {
		return n.store.DarkSig().Get()
	}
	c := ui.Current()
	if c != nil && c.Theme() != nil {
		return c.Theme().Dark
	}
	return false
}

func (n *NavRail) renderHoverOverlaysHost(c *ui.Context) {
	if c == nil {
		c = ui.Current()
	}
	ui.OnCleanup(n.cancelHoverTimers)

	activeKind := ui.NewMemo(func() string {
		n.hoverLocalRev().Track()
		n.hoverMu.RLock()
		kind := n.hover.active
		canPeek := n.hover.canPeek
		n.hoverMu.RUnlock()

		if kind == hoverKindPeek {
			if !canPeek || n.cb.RenderPeekContent == nil {
				return hoverKindNone
			}
			if n.store != nil {
				_ = n.store.SidebarSig().Get()
				_ = n.store.RouteSig().Get()
				snap := n.snapshot()
				if !snap.SidebarCollapsed || !hasSecondarySidebarPanel(snap) {
					return hoverKindNone
				}
			}
		}
		return kind
	})

	ui.DynamicOn(activeKind.Get, func(kind string) {
		switch kind {
		case hoverKindAnalytics:
			n.renderAnalyticsHoverOverlay(c)
		case hoverKindAccounts:
			n.renderAccountsHoverOverlay(c)
		case hoverKindPeek:
			n.renderSidebarPeekOverlay(c)
		}
	})
}

// --- 1. TodayUsagePreview HoverCard (统计) matching Sidebar.tsx:233-280 ---

func (n *NavRail) ensureUsageLoaded(force bool) {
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
	n.notifyHover()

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
		n.notifyHover()
	}()
}

type usageModelAgg struct {
	model       string
	totalTokens int64
	provider    string
	providers   []string
}

func (n *NavRail) renderAnalyticsHoverOverlay(c *ui.Context) {
	anchor := n.analyticsBtn
	if anchor == (ui.Element{}) || !anchor.Valid() {
		return
	}
	ui.AttachTo(anchor, ui.Placement{Side: ui.SideRight, Align: style.Start, Offset: 0}, func(panel ui.Element) {
		// Transparent 10px left hover-bridge eliminates pointer dead-zone between NavRail button and floating card.
		bridge := ui.Box().
			Key("nav-hover-analytics-bridge").
			Style(style.Padding(0, 0, 0, 10)).
			OnHover(func(in bool) {
				n.onHoverPanelChange(c, hoverKindAnalytics, in)
			})
		bridge.Children(func() {
			ui.Dynamic(func() {
				n.hoverLocalRev().Track()
				p := theme.For(n.trackDark())
				n.renderAnalyticsHoverCardContent(p, uiTimeNow(c))
			})
		})
	})
}

func (n *NavRail) renderAnalyticsHoverCardContent(p theme.Palette, now time.Time) {
	n.hoverMu.RLock()
	data := n.usageCache.data
	loading := n.usageCache.loading
	errStr := n.usageCache.err
	updatedAt := n.usageCache.updatedAt
	n.hoverMu.RUnlock()

	shadow := style.RGBA(18, 19, 24, 0.16)
	if p.Dark {
		shadow = style.RGBA(0, 0, 0, 0.52)
	}

	ui.Column().Key("nav-hover-analytics-card").
		Style(
			style.Width(284),
			style.Padding(12, 14),
			style.Gap(0),
			style.Radius(11),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: -4, Color: shadow}),
		).
		Role(ui.RoleRegion).
		Label("今日模型用量").
		Children(func() {
			// Heading row
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text("今日模型用量").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.SingleLine(true))
				if !updatedAt.IsZero() {
					ui.Text("更新于 "+updatedAt.Local().Format("15:04")).
						Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.NoShrink(true), style.SingleLine(true))
				}
			})

			if data != nil {
				reqs, totalToks, models := aggregateTodayUsage(data, now)

				// Summary row
				ui.Row().
					Style(
						style.Width(style.Fill),
						style.Align(style.Center),
						style.Gap(10),
						style.Padding(8, 0, 8, 0),
						style.Margin(0, 0, 6, 0),
						style.BorderColor(p.Border),
						style.BorderWidth(0, 0, 1, 0),
					).
					Children(func() {
						ui.Text(formatIntComma(reqs)+" 次请求").
							Style(style.FontSize(12), style.TextColor(p.Muted), style.Grow(1), style.SingleLine(true))
						ui.Text(formatTokensZh(totalToks)+" Token").
							Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink), style.NoShrink(true), style.SingleLine(true))
					})

				// Model list (max height 248px scrollable)
				if len(models) > 0 {
					ui.ScrollView().Key("nav-hover-analytics-models").
						Style(style.Width(style.Fill), style.MaxHeight(248)).
						Children(func() {
							ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
								for _, row := range models {
									dotCol := usageModelColor(row.model, row.provider)
									tip := row.model
									if len(row.providers) > 0 {
										tip += " · " + strings.Join(row.providers, "、")
									}
									ui.Row().Key("nav-usage-m-"+row.model).
										Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(2, 0)).
										Tooltip(tip).
										Children(func() {
											ui.Box().
												Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(dotCol), style.NoShrink(true))
											ui.Text(row.model).
												Style(style.FontSize(11.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
											ui.Text(formatTokensZh(row.totalTokens)).
												Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.NoShrink(true), style.SingleLine(true))
										})
								}
							})
						})
				} else {
					ui.Text("暂无模型用量").Style(style.FontSize(11.5), style.TextColor(p.Muted), style.Padding(4, 0))
				}

				if errStr != "" {
					ui.Text("更新失败，显示上次数据").Style(style.FontSize(10.5), style.TextColor(p.Amber), style.Padding(6, 0, 0, 0))
				}
			} else {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Padding(10, 0, 2, 0)).Children(func() {
					if loading {
						theme.LiveSpinner(p, 12)
						ui.Text("正在读取今日用量…").Style(style.FontSize(11.5), style.TextColor(p.Muted))
					} else if errStr != "" {
						ui.Text("今日用量暂不可用").Style(style.FontSize(11.5), style.TextColor(p.Muted))
					} else {
						ui.Text("今天暂无用量").Style(style.FontSize(11.5), style.TextColor(p.Muted))
					}
				})
			}
		})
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
func usageModelColor(model, provider string) style.Color {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "gpt-5.6-sol") || m == "sol":
		return style.Hex("#EF4444")
	case strings.Contains(m, "gpt-5.6-luna") || m == "luna":
		return style.Hex("#10B981")
	case strings.Contains(m, "deepseek"):
		return style.Hex("#3B82F6")
	case strings.Contains(m, "gemini"):
		return style.Hex("#2563EB")
	case strings.Contains(m, "guolian"):
		return style.Hex("#8B5CF6")
	case strings.Contains(m, "terra"):
		return style.Hex("#38BDF8")
	case strings.Contains(m, "grok"):
		return style.Hex("#06B6D4")
	case strings.Contains(m, "claude"):
		return style.Hex("#F97316")
	case strings.Contains(m, "astra"):
		return style.Hex("#A855F7")
	case m == "unknown":
		return style.Hex("#14B8A6")
	}
	// Deterministic fallback color matching JS hash % 360 hsl(h, 60%, 50%)
	key := provider + "/" + model
	var hash uint32
	for i := 0; i < len(key); i++ {
		hash = hash*31 + uint32(key[i])
	}
	return hslToRGBColor(float64(hash%360), 0.60, 0.50)
}

func hslToRGBColor(h, s, l float64) style.Color {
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
	return style.RGB(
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

func (n *NavRail) ensureHoverAccountsLoaded(target navAccountTarget, fresh bool) {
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
	n.notifyHover()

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
		n.notifyHover()
	}(target, fresh)
}

func (n *NavRail) switchHoverAccount(target navAccountTarget, accountID string, force bool) {
	if n.client == nil || !target.valid || strings.TrimSpace(accountID) == "" {
		return
	}
	n.hoverMu.Lock()
	n.accountsCache.switching = true
	n.accountsCache.err = ""
	n.hoverMu.Unlock()
	n.notifyHover()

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

		n.notifyHover()
		if err == nil {
			if n.store != nil {
				n.store.PushToast("已切换 "+target.label+" 账号", state.ToastSuccess, 2800*time.Millisecond)
			}
			n.ensureHoverAccountsLoaded(target, false)
		}
	}()
}

func (n *NavRail) renderAccountsHoverOverlay(c *ui.Context) {
	anchor := n.accountsBtn
	if anchor == (ui.Element{}) || !anchor.Valid() {
		return
	}
	if n.store != nil {
		ui.Watch(func() string {
			_ = n.store.ActiveSessionSig().Get()
			_ = n.store.SessionsSig().Get()
			target := resolveSessionAccountTarget(n.snapshot())
			if !target.valid {
				return ""
			}
			return target.key()
		}, func(cur, prev string) {
			if cur != "" && cur != prev {
				target := resolveSessionAccountTarget(n.snapshot())
				if target.valid {
					n.ensureHoverAccountsLoaded(target, false)
				}
			}
		})
	}
	ui.AttachTo(anchor, ui.Placement{Side: ui.SideRight, Align: style.Start, Offset: 0}, func(panel ui.Element) {
		bridge := ui.Box().
			Key("nav-hover-accounts-bridge").
			Style(style.Padding(0, 0, 0, 10)).
			OnHover(func(in bool) {
				n.onHoverPanelChange(c, hoverKindAccounts, in)
			})
		bridge.Children(func() {
			ui.Dynamic(func() {
				n.hoverLocalRev().Track()
				dark := n.trackDark()
				if n.store != nil {
					_ = n.store.ActiveSessionSig().Get()
					_ = n.store.SessionsSig().Get()
				}
				n.renderAccountsHoverCardContent(theme.For(dark), n.snapshot())
			})
		})
	})
}

func (n *NavRail) renderAccountsHoverCardContent(p theme.Palette, snap navRailSnapshot) {
	target := resolveSessionAccountTarget(snap)

	shadow := style.RGBA(18, 19, 24, 0.18)
	if p.Dark {
		shadow = style.RGBA(0, 0, 0, 0.56)
	}

	if !target.valid {
		ui.Column().Key("nav-hover-accounts-empty").
			Style(
				style.Width(310),
				style.Padding(11, 14),
				style.Radius(11),
				style.Background(p.CardBg),
				style.BorderWidth(1),
				style.BorderColor(p.BorderStrong),
				style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: -4, Color: shadow}),
			).
			Role(ui.RoleRegion).
			Label("会话账号额度").
			Children(func() {
				ui.Text(target.message).Style(style.FontSize(12), style.TextColor(p.Muted))
			})
		return
	}

	n.hoverMu.Lock()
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
	// Clear stale confirmation if active session switched targets.
	if n.hover.confirmSwitchAcc != nil && n.hover.confirmSwitchKey != target.key() {
		n.hover.confirmSwitchAcc = nil
		n.hover.confirmSwitchKey = ""
		n.hover.confirmUnsaved = false
	}
	var confirmAcc *api.AgyAccount
	confirmUnsaved := n.hover.confirmUnsaved
	if n.hover.confirmSwitchAcc != nil {
		cp := *n.hover.confirmSwitchAcc
		confirmAcc = &cp
	}
	n.hoverMu.Unlock()

	titleText := target.label + " 额度"
	if cache.quotaPaused {
		titleText = target.label + " 账号"
	}

	machineLabel := target.machine
	if cache.targetKey == target.key() && strings.TrimSpace(cache.machineLabel) != "" {
		machineLabel = strings.TrimSpace(cache.machineLabel)
	}

	ui.Column().Key("nav-hover-accounts-card").
		Style(
			style.Width(468),
			style.MaxHeight(460),
			style.Padding(11, 13),
			style.Gap(6),
			style.Radius(11),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Shadow(style.BoxShadow{X: 0, Y: 14, Blur: 32, Spread: -6, Color: shadow}),
		).
		Role(ui.RoleRegion).
		Label(fmt.Sprintf("%s · %s 账号额度", target.label, machineLabel)).
		Children(func() {
			// Heading row: Brand icon + "<Platform> 额度" + machine label + crisp blue "刷新额度" button (1:1 orig_04_hover_accounts)
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(7), style.NoShrink(true)).Children(func() {
				if bmp := theme.AgentBrandBitmap(target.brandKind, p.Dark); bmp != nil {
					ui.Image(bmp).Fit(ui.Contain).Style(style.Width(20), style.Height(20), style.NoShrink(true))
				}
				ui.Text(titleText).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.Ink), style.NoShrink(true), style.SingleLine(true))
				ui.Text(machineLabel).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.NoShrink(true), style.SingleLine(true))
				ui.Spacer()
				if !cache.quotaPaused {
					refBtn := ui.ButtonBase().Key("nav-acc-hover-refresh").
						Style(
							style.Height(24),
							style.Padding(0, 8),
							style.Gap(5),
							style.Radius(6),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.Hover(style.Background(p.BlueSoft)),
							style.Disabled(style.Opacity(0.5)),
						).
						Label("刷新额度").
						Disabled(cache.switching || cache.refreshing)

					refBtn.Children(func() {
						if cache.refreshing {
							theme.LiveSpinner(p, 11)
						}
						ui.Text("刷新额度").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Blue), style.SingleLine(true))
					})
					refBtn.OnClick(func() {
						n.ensureHoverAccountsLoaded(target, true)
					})
				}
			})

			// Inline switch confirmation strip (when switching with active session or unsaved current account)
			if confirmAcc != nil {
				acc := *confirmAcc
				confirmMsg := fmt.Sprintf("当前会话正在运行，确认将 %s · %s 切换至「%s」？", target.label, target.machine, acc.Name)
				if confirmUnsaved {
					confirmMsg = fmt.Sprintf("当前账号尚未保存，切换至「%s」将覆盖当前登录态，确认继续？", acc.Name)
				}
				ui.Column().Key("nav-acc-confirm-box").
					Style(
						style.Width(style.Fill),
						style.Padding(8, 10),
						style.Gap(6),
						style.Radius(8),
						style.Background(p.AmberSoft),
						style.BorderWidth(1),
						style.BorderColor(p.Amber),
						style.NoShrink(true),
					).
					Children(func() {
						ui.Text(confirmMsg).Style(style.FontSize(11.5), style.TextColor(p.Ink))
						ui.Row().Style(style.Gap(6), style.Justify(style.End), style.Width(style.Fill)).Children(func() {
							cancelBtn := ui.ButtonBase().Key("nav-acc-confirm-cancel").
								Style(
									style.Height(24),
									style.Padding(0, 9),
									style.Radius(6),
									style.Background(p.CardBg),
									style.BorderWidth(1),
									style.BorderColor(p.Border),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
								).
								Label("取消切换")
							cancelBtn.Children(func() {
								ui.Text("取消").Style(style.FontSize(11), style.TextColor(p.Ink), style.SingleLine(true))
							})
							cancelBtn.OnClick(func() {
								n.hoverMu.Lock()
								n.hover.confirmSwitchAcc = nil
								n.hover.confirmSwitchKey = ""
								n.hover.confirmUnsaved = false
								n.hoverMu.Unlock()
								n.bumpHover()
							})

							okBtn := ui.ButtonBase().Key("nav-acc-confirm-ok").
								Style(
									style.Height(24),
									style.Padding(0, 10),
									style.Radius(6),
									style.Background(p.Orange),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Opacity(0.92)),
								).
								Label("确认切换")
							okBtn.Children(func() {
								ui.Text("确认切换").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
							})
							okBtn.OnClick(func() {
								n.hoverMu.Lock()
								n.hover.confirmSwitchAcc = nil
								n.hover.confirmSwitchKey = ""
								n.hover.confirmUnsaved = false
								n.hoverMu.Unlock()
								n.bumpHover()
								n.switchHoverAccount(target, acc.ID, true)
							})
						})
					})
			}

			// Status & error notices
			if cache.quotaPaused {
				ui.Text("AGY 额度查询已暂停，仍可快速切换账号。").Style(style.FontSize(11.5), style.TextColor(p.Muted))
			}
			if cache.loading && len(accs) == 0 {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(4, 0)).Children(func() {
					theme.LiveSpinner(p, 12)
					ui.Text("正在读取账号…").Style(style.FontSize(11.5), style.TextColor(p.Muted))
				})
			}
			if cache.err != "" {
				ui.Text(cache.err).Style(style.FontSize(11), style.TextColor(p.Red))
			}
			if cache.switching {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(2, 0)).Children(func() {
					theme.LiveSpinner(p, 12)
					ui.Text("正在更新目标 Agent 的账号…").Style(style.FontSize(11.5), style.TextColor(p.Orange))
				})
			}
			if !cache.loading && len(accs) == 0 && cache.err == "" {
				ui.Text("暂无账号，可在账号管理中导入。").Style(style.FontSize(11.5), style.TextColor(p.Muted), style.Padding(4, 0))
			}

			// Scrollable accounts list
			if len(accs) > 0 {
				ui.ScrollView().Key("nav-hover-accounts-scroll").
					Style(style.Width(style.Fill), style.MaxHeight(340)).
					Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Gap(0)).Children(func() {
							for _, acc := range accs {
								acc := acc
								isCurrent := acc.Current || (cache.currentAccountID != "" && acc.ID == cache.currentAccountID)
								q := quotas[acc.ID]
								rowBg := style.Transparent
								if isCurrent {
									if p.Dark {
										rowBg = style.RGBA(59, 130, 246, 0.14)
									} else {
										rowBg = style.Hex("#EEF4FF")
									}
								}

								ui.Column().Key("nav-acc-item-"+acc.ID).
									Style(
										style.Width(style.Fill),
										style.Padding(7, 7),
										style.Gap(4),
										style.Radius(6),
										style.Background(rowBg),
										style.BorderColor(p.Border),
										style.BorderWidth(1, 0, 0, 0),
									).
									Children(func() {
										// Row top line: Name + Tier pill + updated stamp + 当前使用 / 切换
										ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.MinHeight(24)).Children(func() {
											accName := strings.TrimSpace(acc.Name)
											if accName == "" {
												accName = acc.ID
											}
											ui.Text(accName).
												Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(160))

											plan := ""
											if q != nil {
												plan = strings.TrimSpace(q.Plan)
												if plan == "" {
													plan = strings.TrimSpace(q.TierID)
												}
											}
											if plan != "" {
												cleanPlan := stripPlanPrefix(plan)
												ui.Box().
													Style(style.Padding(1, 6), style.Radius(5), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).
													Children(func() {
														ui.Text(cleanPlan).
															Style(style.FontSize(10), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
													})
											}

											ui.Spacer()

											if q != nil && strings.TrimSpace(q.AsOf) != "" {
												if st := formatHoverStamp(q.AsOf); st != "" {
													ui.Text("更新于 "+st).
														Style(style.Font("monospace"), style.FontSize(9.5), style.TextColor(p.Subtle), style.NoShrink(true), style.SingleLine(true))
												}
											}

											if isCurrent {
												ui.Row().
													Style(style.Padding(2, 8), style.Gap(4), style.Radius(99), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.NoShrink(true)).
													Children(func() {
														ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(p.Blue), style.NoShrink(true))
														ui.Text("当前使用").
															Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Blue), style.SingleLine(true))
													})
											} else {
												swBtn := ui.ButtonBase().Key("nav-acc-switch-"+acc.ID).
													Group().
													Style(
														style.Height(23),
														style.Padding(0, 9),
														style.Radius(6),
														style.Background(p.WellBg),
														style.BorderWidth(1),
														style.BorderColor(p.BorderStrong),
														style.Align(style.Center),
														style.Cursor(style.CursorPointer),
														style.NoShrink(true),
														style.Hover(style.Background(p.OrangeSoft), style.BorderColor(p.Orange)),
														style.Disabled(style.Opacity(0.5)),
													).
													Label("切换到 " + accName).
													Disabled(cache.switching || cache.refreshing)

												swBtn.Children(func() {
													ui.Text("切换").Style(
														style.FontSize(11),
														style.FontWeight(650),
														style.TextColor(p.Ink),
														style.GroupHover(style.TextColor(p.Orange)),
														style.SingleLine(true),
													)
												})
												swBtn.OnClick(func() {
													unsaved := cache.currentAccountID == "current"
													if unsaved || target.activeSess {
														accCopy := acc
														n.hoverMu.Lock()
														n.hover.confirmSwitchAcc = &accCopy
														n.hover.confirmSwitchKey = target.key()
														n.hover.confirmUnsaved = unsaved
														n.hoverMu.Unlock()
														n.bumpHover()
													} else {
														n.switchHoverAccount(target, acc.ID, false)
													}
												})
											}
										})

										// Quota summary rows (matching AgyQuotaSummary.tsx 1:1)
										if !cache.quotaPaused {
											switch {
											case q != nil:
												renderCompactQuotaSummary(p, acc.ID, q)
											case !cache.quotaSupported:
												ui.Text("此目标不支持刷新额度").Style(style.FontSize(10.5), style.TextColor(p.Subtle))
											case cache.loading || cache.refreshing:
												ui.Text("正在读取最新额度…").Style(style.FontSize(10.5), style.TextColor(p.Subtle))
											case cache.quotaCurrentOnly && !isCurrent:
												ui.Text("切换后可查看额度").Style(style.FontSize(10.5), style.TextColor(p.Subtle))
											default:
												ui.Text("尚未刷新").Style(style.FontSize(10.5), style.TextColor(p.Subtle))
											}
										}
									})
							}
						})
					})
			}
		})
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

func renderCompactQuotaSummary(p theme.Palette, accID string, q *api.AgyQuota) {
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
		ui.Text(msg).Style(style.FontSize(10.5), style.TextColor(p.Subtle))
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

	ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
		for _, r := range rows {
			ui.Row().Key("nav-qs-"+accID+"-"+r.period).
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).
				Children(func() {
					ui.Text(r.period).
						Style(style.FontSize(10.5), style.TextColor(p.Muted), style.Width(44), style.NoShrink(true), style.SingleLine(true))
					ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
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
							ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(dotCol), style.NoShrink(true))
								ui.Text(shortGrp).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
								ui.Text(pctStr).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(pctColor), style.SingleLine(true))
								if resetStr != "" {
									ui.Text(resetStr).Style(style.Font("monospace"), style.FontSize(9.5), style.TextColor(p.Subtle), style.SingleLine(true))
								}
							})
						}
					})
				})
		}
		if strings.TrimSpace(q.Detail) != "" {
			ui.Text(strings.TrimSpace(q.Detail)).Style(style.FontSize(10), style.TextColor(p.Subtle))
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

func (n *NavRail) renderSidebarPeekOverlay(c *ui.Context) {
	if n.cb.RenderPeekContent == nil {
		return
	}
	var titleBarReader ui.Reader[ui.TitleBar]
	if c != nil {
		titleBarReader = c.TitleBar()
	}
	ui.Overlay(func() {
		panel := ui.Column().Key("nav-sidebar-peek-overlay").
			Style(
				style.Position(style.Absolute),
				style.Left(theme.NavRailWidth),
				style.Bottom(0),
				style.Width(theme.SidebarWidth),
				style.Background(theme.ColorSidebarBg),
				style.BorderColor(theme.ColorBorderStrong),
				style.BorderWidth(0, 1, 0, 0),
				style.Dynamic(func() style.Attr {
					topOffset := float32(0)
					if titleBarReader != nil {
						if bar := titleBarReader.Get(); bar.Height > 0 {
							topOffset = bar.Height
						}
					}
					shadow := style.RGBA(18, 19, 24, 0.20)
					if n.trackDark() {
						shadow = style.RGBA(0, 0, 0, 0.56)
					}
					return style.Of(
						style.Top(topOffset),
						style.Shadow(style.BoxShadow{X: 8, Y: 0, Blur: 28, Spread: -4, Color: shadow}),
					)
				}),
			).
			Role(ui.RoleRegion).
			Label("临时展开项目会话侧栏").
			OnHover(func(in bool) {
				n.onHoverPanelChange(c, hoverKindPeek, in)
			})

		panel.Children(func() {
			// Peek header matching Sidebar.tsx .sidebar-peek-header: title + "固定侧栏 (Ctrl+B)" pin button
			ui.Row().Key("nav-sidebar-peek-header").
				Style(
					style.Width(style.Fill),
					style.Padding(9, 12, 7, 12),
					style.Align(style.Center),
					style.BorderColor(theme.ColorBorder),
					style.NoShrink(true),
					style.BorderWidth(0, 0, 1, 0),
				).
				Children(func() {
					ui.Text("项目会话").Style(
						style.FontSize(11.5),
						style.FontWeight(650),
						style.TextColor(theme.ColorMuted),
						style.Grow(1),
						style.SingleLine(true),
					)
					pinBtn := ui.ButtonBase().Key("nav-sidebar-peek-pin").
						Group().
						Style(
							style.Height(24),
							style.Padding(0, 8),
							style.Gap(4),
							style.Radius(6),
							style.Background(theme.ColorCardBg),
							style.BorderWidth(1),
							style.BorderColor(theme.ColorBorder),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorOrange)),
						).
						Label("固定侧栏").
						Tooltip("固定侧栏 (Ctrl+B)")

					pinBtn.Children(func() {
						if ic := theme.Icon("pin"); ic != nil {
							ui.Icon(ic).Style(
								style.FontSize(12),
								style.TextColor(theme.ColorMuted),
								style.GroupHover(style.TextColor(theme.ColorOrange)),
							)
						}
						ui.Text("固定侧栏").Style(
							style.FontSize(11),
							style.FontWeight(600),
							style.TextColor(theme.ColorMuted),
							style.GroupHover(style.TextColor(theme.ColorOrange)),
							style.SingleLine(true),
						)
					})
					pinBtn.OnClick(func() {
						if n.store != nil {
							n.store.Update(func(st *state.State) {
								st.Sidebar.Collapsed = false
							})
							_ = n.store.SaveUIPrefs()
						}
						n.CloseHoverCards()
					})
				})

			// Interactive session rail body (mounted once; RenderPeekContent is already 1.0 reactive)
			ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
				if n.cb.RenderPeekContent != nil {
					n.cb.RenderPeekContent()
				}
			})
		})
	})
}
