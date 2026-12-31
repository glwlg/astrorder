package ops

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type accountsState struct {
	loaded   bool
	loading  bool
	err      string
	status   string
	platform string // "agy" | "codex" | "grok" | "hermes"
	envID    string

	// AGY data
	agyTargets []api.AccountTarget
	agyState   api.AgyAccountState
	agyList    []api.AgyAccount
	agyQuota   *api.AgyQuota
	agyQuotaID string
	agyQuotas  map[string]*api.AgyQuota

	// Platform (Codex / Grok) data
	platTargets []api.AccountTarget
	platState   api.PlatformAccountState
	platList    []api.AgyAccount
	platQuota   map[string]any
	platQuotaID string
	platQuotas  map[string]*api.AgyQuota

	// Per-account refresh busy map
	refreshingID string

	// Auto-refresh settings (matches AccountRefreshSettings.tsx)
	showRefreshSettings bool
	refreshAllMin       int // 0 | 1 | 5 | 10 | 15 | 30 | 60
	refreshCurrentMin   int // 0 | 1 | 5 | 10 | 15 | 30 | 60

	// UI-thread form buffers
	showSave      bool
	saveNameBuf   string
	showImport    bool
	importNameBuf string
	importCredBuf string
	busyAction    bool

	// Thread-safe file picker inbox (written by picker goroutine under p.mu, drained on UI thread)
	pickedCredPending bool
	pickedCredName    string
	pickedCredBody    string
}

type accountPlatformMeta struct {
	ID         string
	BrandKind  string
	Label      string
	ShortDesc  string
	ComingSoon bool
}

var accountPlatforms = []accountPlatformMeta{
	{ID: "agy", BrandKind: "antigravity", Label: "Antigravity", ShortDesc: "多账号配额池与隔离切换"},
	{ID: "codex", BrandKind: "codex", Label: "Codex", ShortDesc: "OpenAI Codex 账号与限额"},
	{ID: "grok", BrandKind: "grok", Label: "Grok", ShortDesc: "xAI Grok 账号与额度状态"},
	{ID: "hermes", BrandKind: "hermes", Label: "Hermes", ShortDesc: "接入规划中", ComingSoon: true},
}

// SelectAccountTarget switches the Accounts workspace directly to the requested platform
// ("antigravity"|"agy"|"codex"|"grok") and environment ("local" or SSH connection ID),
// matching Sidebar.tsx's smart jump when clicking "账号" while inside a session.
func (p *Page) SelectAccountTarget(platform, envID string) {
	if p == nil {
		return
	}
	plat := strings.ToLower(strings.TrimSpace(platform))
	switch plat {
	case "antigravity", "agy":
		plat = "agy"
	case "codex", "grok", "hermes":
	default:
		return
	}
	env := strings.TrimSpace(envID)
	if env == "" {
		env = "local"
	}

	p.mu.Lock()
	changed := p.accounts.platform != plat || p.accounts.envID != env
	p.accounts.platform = plat
	p.accounts.envID = env
	if changed {
		p.accounts.loaded = false
		p.accounts.err = ""
	}
	p.mu.Unlock()

	if changed && p.client != nil {
		p.loadAccounts(false, ui.Services{})
	}
}

func (p *Page) loadAccounts(fresh bool, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	platform := p.accounts.platform
	if platform == "" {
		platform = "agy"
		p.accounts.platform = platform
	}
	if platform == "hermes" {
		p.accounts.loading = false
		p.accounts.loaded = true
		p.mu.Unlock()
		invalidateSafe(svc)
		return
	}
	envID := p.accounts.envID
	if envID == "" {
		envID = "local"
		p.accounts.envID = envID
	}
	p.accounts.loading = true
	p.accounts.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func(plat, env string, isFresh bool) {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		if plat == "agy" {
			targets, err := p.client.ListAgyAccountTargets(ctx)
			if err != nil {
				errs = append(errs, "目标环境: "+err.Error())
			}
			st, err := p.client.GetAgyAccountState(ctx, env, isFresh)
			if err != nil {
				errs = append(errs, "账号状态: "+err.Error())
			}
			accs, err := p.client.ListAgyAccounts(ctx)
			if err != nil {
				errs = append(errs, "账号列表: "+err.Error())
			}

			// Fetch per-account quotas so every row displays AgyQuotaTiles 1:1 with WebView.
			quotas := make(map[string]*api.AgyQuota, len(accs))
			var primaryQuota *api.AgyQuota
			primaryID := st.CurrentAccountID
			if primaryID == "" && len(accs) > 0 {
				primaryID = accs[0].ID
			}
			maxFetch := len(accs)
			if maxFetch > 12 {
				maxFetch = 12
			}
			for i := 0; i < maxFetch; i++ {
				acc := accs[i]
				// If QuotaCurrentOnly is set and isolated quota is not supported, only query current account.
				if st.QuotaCurrentOnly && !st.IsolatedQuotaSupported && st.CurrentAccountID != "" && acc.ID != st.CurrentAccountID {
					continue
				}
				if q, qErr := p.client.GetAgyQuota(ctx, env, acc.ID, isFresh); qErr == nil {
					qCopy := q
					quotas[acc.ID] = &qCopy
					if acc.ID == primaryID || primaryQuota == nil {
						primaryQuota = &qCopy
						primaryID = acc.ID
					}
				}
			}
			if primaryQuota == nil && primaryID != "" {
				if q, qErr := p.client.GetAgyQuota(ctx, env, primaryID, isFresh); qErr == nil {
					qCopy := q
					quotas[primaryID] = &qCopy
					primaryQuota = &qCopy
				}
			}

			p.mu.Lock()
			p.accounts.loading = false
			p.accounts.loaded = true
			if targets != nil {
				p.accounts.agyTargets = targets
			}
			p.accounts.agyState = st
			if accs != nil {
				p.accounts.agyList = accs
			}
			if p.accounts.agyQuotas == nil {
				p.accounts.agyQuotas = make(map[string]*api.AgyQuota)
			}
			for id, q := range quotas {
				p.accounts.agyQuotas[id] = q
			}
			if primaryQuota != nil {
				p.accounts.agyQuota = primaryQuota
				p.accounts.agyQuotaID = primaryID
			}
			p.accounts.err = strings.Join(errs, " | ")
			p.mu.Unlock()
		} else {
			targets, err := p.client.ListPlatformAccountTargets(ctx, plat)
			if err != nil {
				errs = append(errs, "目标环境: "+err.Error())
			}
			st, err := p.client.GetPlatformAccountState(ctx, plat, env, isFresh)
			if err != nil {
				errs = append(errs, "账号状态: "+err.Error())
			}
			accs, err := p.client.ListPlatformAccounts(ctx, plat)
			if err != nil {
				errs = append(errs, "账号列表: "+err.Error())
			}

			primaryID := st.CurrentAccountID
			if primaryID == "" && len(accs) > 0 {
				primaryID = accs[0].ID
			}
			var primaryRaw map[string]any
			platQuotas := make(map[string]*api.AgyQuota, len(accs))
			maxFetch := len(accs)
			if maxFetch > 12 {
				maxFetch = 12
			}
			for i := 0; i < maxFetch; i++ {
				acc := accs[i]
				if q, qErr := p.client.GetPlatformAccountQuota(ctx, plat, env, acc.ID, isFresh); qErr == nil {
					if norm := normalizePlatformQuota(plat, q); norm != nil {
						platQuotas[acc.ID] = norm
					}
					if acc.ID == primaryID || primaryRaw == nil {
						primaryRaw = q
						primaryID = acc.ID
					}
				}
			}

			p.mu.Lock()
			p.accounts.loading = false
			p.accounts.loaded = true
			if targets != nil {
				p.accounts.platTargets = targets
			}
			p.accounts.platState = st
			if accs != nil {
				p.accounts.platList = accs
			}
			p.accounts.platQuota = primaryRaw
			p.accounts.platQuotaID = primaryID
			if p.accounts.platQuotas == nil {
				p.accounts.platQuotas = make(map[string]*api.AgyQuota)
			}
			for id, q := range platQuotas {
				p.accounts.platQuotas[id] = q
			}
			p.accounts.err = strings.Join(errs, " | ")
			p.mu.Unlock()
		}
		invalidateSafe(svc)
	}(platform, envID, fresh)
}

func (p *Page) fetchAccountQuota(platform, envID, accountID string, fresh bool, svc ui.Services) {
	if p.client == nil || accountID == "" {
		return
	}
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.refreshingID = accountID
	p.accounts.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		if platform == "agy" {
			q, err := p.client.GetAgyQuota(ctx, envID, accountID, fresh)
			p.mu.Lock()
			p.accounts.busyAction = false
			p.accounts.refreshingID = ""
			if err != nil {
				p.accounts.err = "拉取 AGY 配额失败: " + err.Error()
			} else {
				qCopy := q
				if p.accounts.agyQuotas == nil {
					p.accounts.agyQuotas = make(map[string]*api.AgyQuota)
				}
				p.accounts.agyQuotas[accountID] = &qCopy
				p.accounts.agyQuota = &qCopy
				p.accounts.agyQuotaID = accountID
				p.accounts.status = "已刷新账号 " + accountID + " 配额"
			}
			p.mu.Unlock()
		} else {
			q, err := p.client.GetPlatformAccountQuota(ctx, platform, envID, accountID, fresh)
			p.mu.Lock()
			p.accounts.busyAction = false
			p.accounts.refreshingID = ""
			if err != nil {
				p.accounts.err = "拉取平台配额失败: " + err.Error()
			} else {
				p.accounts.platQuota = q
				p.accounts.platQuotaID = accountID
				if p.accounts.platQuotas == nil {
					p.accounts.platQuotas = make(map[string]*api.AgyQuota)
				}
				if norm := normalizePlatformQuota(platform, q); norm != nil {
					p.accounts.platQuotas[accountID] = norm
				}
				p.accounts.status = "已刷新 " + strings.ToUpper(platform) + " 账号 " + accountID + " 配额"
			}
			p.mu.Unlock()
		}
		invalidateSafe(svc)
	}()
}

func platformShortLabel(platform string) string {
	switch platform {
	case "codex":
		return "Codex"
	case "grok":
		return "Grok"
	default:
		return "AGY"
	}
}

func (p *Page) saveAccount(platform, envID, name string, svc ui.Services) {
	if p.client == nil {
		return
	}
	label := platformShortLabel(platform)
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		var (
			id  string
			err error
		)
		if platform == "agy" {
			id, err = p.client.SaveAgyAccount(ctx, envID, name)
		} else {
			id, err = p.client.SavePlatformAccount(ctx, platform, envID, name)
		}
		p.mu.Lock()
		p.accounts.busyAction = false
		if err != nil {
			p.accounts.err = "保存 " + label + " 账号失败: " + err.Error()
		} else {
			p.accounts.status = "已保存当前 " + label + " 账号 (" + id + ")"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已保存当前 "+label+" 账号", state.ToastSuccess)
			p.loadAccounts(false, svc)
			return
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) importAccount(platform, name, cred string, svc ui.Services) {
	if p.client == nil {
		return
	}
	label := platformShortLabel(platform)
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		var (
			id  string
			err error
		)
		if platform == "agy" {
			id, err = p.client.ImportAgyAccount(ctx, name, cred)
		} else {
			id, err = p.client.ImportPlatformAccount(ctx, platform, name, cred)
		}
		p.mu.Lock()
		p.accounts.busyAction = false
		if err != nil {
			p.accounts.err = "导入 " + label + " 凭证失败: " + err.Error()
		} else {
			p.accounts.status = "已导入 " + label + " 账号 (" + id + ")"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已导入 "+label+" 账号", state.ToastSuccess)
			p.loadAccounts(false, svc)
			return
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) switchAccount(platform, envID, accountID string, svc ui.Services) {
	if p.client == nil || accountID == "" {
		return
	}
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		var res api.AccountSwitchResult
		var err error
		if platform == "agy" {
			res, err = p.client.SwitchAgyAccount(ctx, envID, accountID, true)
		} else {
			res, err = p.client.SwitchPlatformAccount(ctx, platform, envID, accountID, true)
		}
		p.mu.Lock()
		p.accounts.busyAction = false
		if err != nil {
			p.accounts.err = "切换账号失败: " + err.Error()
		} else {
			restartHint := ""
			if res.Restarted {
				restartHint = "（已重启 Agent）"
			}
			p.accounts.status = "已切换至账号 " + res.AccountID + restartHint
			if platform == "agy" {
				p.accounts.agyState.CurrentAccountID = res.AccountID
			} else {
				p.accounts.platState.CurrentAccountID = res.AccountID
			}
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("账号切换成功", state.ToastSuccess)
			p.loadAccounts(false, svc)
			return
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) deleteAccount(platform, accountID string, svc ui.Services) {
	if p.client == nil || accountID == "" {
		return
	}
	label := platformShortLabel(platform)
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		var err error
		if platform == "agy" {
			err = p.client.DeleteAgyAccount(ctx, accountID)
		} else {
			err = p.client.DeletePlatformAccount(ctx, platform, accountID)
		}
		p.mu.Lock()
		p.accounts.busyAction = false
		if err != nil {
			p.accounts.err = "删除 " + label + " 账号失败: " + err.Error()
		} else {
			p.accounts.status = "已删除 " + label + " 账号 " + accountID
			if platform == "agy" {
				delete(p.accounts.agyQuotas, accountID)
			} else {
				delete(p.accounts.platQuotas, accountID)
			}
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已删除账号", state.ToastInfo)
			p.loadAccounts(false, svc)
			return
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) renderAccounts(c *ui.Context, pal theme.Palette, svc ui.Services) {
	// Drain picked JSON credential file safely onto UI-thread form buffers.
	p.mu.Lock()
	if p.accounts.pickedCredPending {
		p.accounts.pickedCredPending = false
		pickedName := p.accounts.pickedCredName
		pickedBody := p.accounts.pickedCredBody
		p.accounts.pickedCredName = ""
		p.accounts.pickedCredBody = ""
		p.mu.Unlock()
		p.accounts.importCredBuf = pickedBody
		if strings.TrimSpace(p.accounts.importNameBuf) == "" && pickedName != "" {
			p.accounts.importNameBuf = pickedName
		}
	} else {
		p.mu.Unlock()
	}

	p.mu.RLock()
	loading := p.accounts.loading
	busy := p.accounts.busyAction
	refreshingID := p.accounts.refreshingID
	errMsg := p.accounts.err
	statusMsg := p.accounts.status
	platform := nonEmpty(p.accounts.platform, "agy")
	envID := nonEmpty(p.accounts.envID, "local")
	agyTargets := append([]api.AccountTarget(nil), p.accounts.agyTargets...)
	agyState := p.accounts.agyState
	agyList := append([]api.AgyAccount(nil), p.accounts.agyList...)
	agyQuota := p.accounts.agyQuota
	agyQuotas := make(map[string]*api.AgyQuota, len(p.accounts.agyQuotas))
	for k, v := range p.accounts.agyQuotas {
		agyQuotas[k] = v
	}
	platTargets := append([]api.AccountTarget(nil), p.accounts.platTargets...)
	platState := p.accounts.platState
	platList := append([]api.AgyAccount(nil), p.accounts.platList...)
	platQuotas := make(map[string]*api.AgyQuota, len(p.accounts.platQuotas))
	for k, v := range p.accounts.platQuotas {
		platQuotas[k] = v
	}
	p.mu.RUnlock()

	// Standalone 1:1 WebView Header (AgentAccountsLayout.tsx)
	if !p.inUnifiedView && !p.compactMode {
		opsPageHeroHeader(
			c, pal, "acc-hero-header", "accounts", "sliders",
			"Agent 账号管理",
			"统一管理 Antigravity / Codex / Grok 多账号凭据池、实时模型配额与自动轮询策略",
			func() {
				if platform == "agy" && agyState.CurrentAccountID != "" {
					opsPill(c, pal, "活跃: "+agyState.CurrentAccountID, pal.EmeraldSoft, pal.Emerald)
				} else if platform != "agy" && platState.CurrentAccountID != "" {
					opsPill(c, pal, "活跃: "+platState.CurrentAccountID, pal.EmeraldSoft, pal.Emerald)
				}
			},
			func() {
				if loading {
					theme.LiveSpinner(c, pal, 14)
				}
				refBtn := opsButton(c, pal, "acc-top-refresh", "refresh", "刷新全部", false, loading || busy)
				if refBtn.Clicked() {
					p.loadAccounts(true, svc)
				}
			},
		)
	}

	opsErrorBanner(c, pal, errMsg, func() { p.loadAccounts(true, svc) })
	opsStatusBanner(c, pal, statusMsg)

	// 2-Column AgentAccountsLayout: Left 182px Platform Rail + Right Accounts Workspace
	narrow := p.isCompact(c)
	if !narrow && c != nil {
		if w, _ := c.Size(); w > 0 && w < 860 {
			narrow = true
		}
	}

	renderPlatformRail := func() {
		rail := ui.Column(c).
			Key("acc-platform-rail").
			Shrink(0).
			Radius(10).
			Background(pal.CardBg).
			Border(1, pal.Border).
			Padding(10, 8).
			Gap(4)
		if narrow {
			rail.WidthPercent(100)
		} else {
			rail.Width(186)
		}
		rail.Children(func() {
			ui.Text(c, "平台").
				FontSize(10.5).
				FontWeight(700).
				TextColor(pal.Subtle).
				Padding(2, 8, 6, 8).
				SingleLine()

			renderPlatformItem := func(pm accountPlatformMeta) {
				selected := platform == pm.ID
				row := ui.Row(c).
					Key("acc-plat-"+pm.ID).
					Height(38).
					Padding(0, 10, 0, 0).
					Gap(8).
					AlignItems(ui.Center).
					Radius(8).
					Label(pm.Label).
					Cursor(ui.CursorPointer).
					Clip()
				if !narrow {
					row.WidthPercent(100)
				}
				if selected {
					row.Background(pal.SelectedBg).Border(1, pal.BorderStrong)
				} else if row.Hovered() {
					row.Background(pal.CardHover)
				}
				row.Children(func() {
					// 3px Braun Orange left active bar matching AgentAccountsLayout.css
					barCol := ui.Color{}
					if selected {
						barCol = pal.Orange
					}
					ui.Box(c).Width(3).Height(22).Radius(2).Background(barCol).Shrink(0)

					if bmp := theme.AgentBrandBitmap(pm.BrandKind, pal.Dark); bmp != nil {
						ui.Image(c, bmp).Size(20, 20).Radius(5).Shrink(0)
					} else {
						opsIcon(c, "bot", 16, condColor(selected, pal.Orange, pal.Muted))
					}
					ui.Text(c, pm.Label).
						FontSize(12.5).
						FontWeight(condWeight(selected, 700, 500)).
						TextColor(condColor(selected, pal.Ink, pal.Muted)).
						SingleLine().
						Grow(1).
						MinWidth(0)
					if pm.ComingSoon {
						opsPill(c, pal, "未接入", pal.WellBg, pal.Subtle)
					}
				})
				if row.Clicked() && platform != pm.ID {
					p.mu.Lock()
					p.accounts.platform = pm.ID
					p.accounts.status = ""
					p.accounts.err = ""
					p.mu.Unlock()
					p.loadAccounts(false, svc)
				}
			}

			if narrow {
				ui.Row(c).WidthPercent(100).Wrap().Gap(6).Children(func() {
					for _, pm := range accountPlatforms {
						renderPlatformItem(pm)
					}
				})
			} else {
				for _, pm := range accountPlatforms {
					renderPlatformItem(pm)
				}
			}
		})
	}

	renderMainPanel := func() {
		if platform == "hermes" {
			opsCard(c, pal, "acc-hermes-soon", func() {
				opsEmptyState(c, pal, "bot", "Hermes 账号管理尚未接入", "后续版本将支持 Hermes 多环境凭据托管与实时配额看板")
			})
			return
		}

		isAgy := platform == "agy"
		targets := agyTargets
		accs := agyList
		currentID := agyState.CurrentAccountID
		quotaSupported := agyState.QuotaSupported
		quotaPaused := agyState.QuotaPaused
		isolatedSupported := agyState.IsolatedQuotaSupported
		quotasMap := agyQuotas
		if !isAgy {
			targets = platTargets
			accs = platList
			currentID = platState.CurrentAccountID
			quotaSupported = platState.QuotaSupported
			quotaPaused = false
			isolatedSupported = true
			quotasMap = platQuotas
		}
		if len(targets) == 0 {
			targets = []api.AccountTarget{{ID: "local", Name: "Local Host"}}
		}

		// Resolve active account + active quota for AgyQuotaSummary strip
		var activeAcc *api.AgyAccount
		for i := range accs {
			if accs[i].Current || (currentID != "" && accs[i].ID == currentID) {
				activeAcc = &accs[i]
				break
			}
		}
		var summaryQuota *api.AgyQuota
		if activeAcc != nil && quotasMap[activeAcc.ID] != nil {
			summaryQuota = quotasMap[activeAcc.ID]
		} else if isAgy && agyQuota != nil {
			summaryQuota = agyQuota
		} else {
			for _, a := range accs {
				if quotasMap[a.ID] != nil {
					summaryQuota = quotasMap[a.ID]
					break
				}
			}
		}

		// 1. Platform Toolbar Card (AgyAccountsPage.tsx header + Target Agent dropdown + Actions)
		platTitle := "Antigravity"
		if platform == "codex" {
			platTitle = "Codex"
		} else if platform == "grok" {
			platTitle = "Grok"
		}

		opsCard(c, pal, "acc-toolbar-card", func() {
			ui.Row(c).WidthPercent(100).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
				if bmp := theme.AgentBrandBitmap(platformBrandKind(platform), pal.Dark); bmp != nil {
					ui.Image(c, bmp).Size(24, 24).Radius(6).Shrink(0)
				}
				ui.Column(c).Grow(1).MinWidth(180).Gap(2).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, platTitle+" 账号与配额").FontSize(15).Bold().TextColor(pal.Ink).SingleLine()
						opsPill(c, pal, fmt.Sprintf("%d 个账号", len(accs)), pal.WellBg, pal.Ink)
						if quotaSupported {
							opsPill(c, pal, "配额已启用", pal.EmeraldSoft, pal.Emerald)
						}
						if quotaPaused {
							opsPill(c, pal, "配额已暂停", pal.AmberSoft, pal.Amber)
						}
						if isAgy && isolatedSupported {
							opsPill(c, pal, "支持隔离查额", pal.BlueSoft, pal.Blue)
						}
					})
					modeText := fmt.Sprintf("自动刷新: 全部 %s · 当前 %s", formatRefreshInterval(p.accounts.refreshAllMin), formatRefreshInterval(p.accounts.refreshCurrentMin))
					ui.Text(c, modeText).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				})

				// Target Agent Dropdown (matching AgyAccountsPage.tsx 目标 Agent select)
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					ui.Text(c, "目标 Agent:").FontSize(11.5).Bold().TextColor(pal.Muted).Shrink(0)
					targetOpts := make([]opsSelectOption, 0, len(targets))
					for _, t := range targets {
						targetOpts = append(targetOpts, opsSelectOption{
							Value: t.ID,
							Label: nonEmpty(t.Name, t.ID),
						})
					}
					selEnv := envID
					opsSelect(c, pal, "acc-env-select", &selEnv, "选择环境", targetOpts, 148, func(next string) {
						p.mu.Lock()
						p.accounts.envID = next
						p.mu.Unlock()
						p.loadAccounts(false, svc)
					})
				})
			})

			// Secondary Action Row: Save Current | Import | Refresh All | Refresh Settings
			ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				in := opsTextInput(c, pal, "acc-save-name", &p.accounts.saveNameBuf, "保存别名（例如 Work / Primary，留空自动命名）").Grow(1).MinWidth(210)
				saveBtn := opsButton(c, pal, "acc-save-btn", "plus", "保存当前账号", true, busy)
				if saveBtn.Clicked() || in.Submitted() {
					name := strings.TrimSpace(p.accounts.saveNameBuf)
					if name == "" {
						name = "Saved Account"
					}
					p.saveAccount(platform, envID, name, svc)
					p.accounts.saveNameBuf = ""
				}

				impBtn := opsButton(c, pal, "acc-import-toggle", "download", "导入凭证", p.accounts.showImport, false)
				if impBtn.Clicked() {
					p.accounts.showImport = !p.accounts.showImport
					if p.accounts.showImport {
						p.accounts.showRefreshSettings = false
					}
				}

				freshBtn := opsButton(c, pal, "acc-fresh-quota", "refresh", "刷新当前额度", false, loading || busy)
				if freshBtn.Clicked() {
					p.loadAccounts(true, svc)
				}

				cfgBtn := opsButton(c, pal, "acc-refresh-settings-btn", "settings", "刷新设置", p.accounts.showRefreshSettings, false)
				if cfgBtn.Clicked() {
					p.accounts.showRefreshSettings = !p.accounts.showRefreshSettings
					if p.accounts.showRefreshSettings {
						p.accounts.showImport = false
					}
				}
			})

			// Collapsible AccountRefreshSettings Panel (matching AccountRefreshSettings.tsx)
			if p.accounts.showRefreshSettings {
				p.renderAccountRefreshSettings(c, pal)
			}

			// Collapsible Import Credentials Drawer (matching AgyAccountImportDialog.tsx)
			if p.accounts.showImport {
				p.renderAccountImportDrawer(c, pal, svc, platform, busy)
			}
		})

		// 2. Active Quota Summary Strip (matching AgyQuotaSummary.tsx)
		if summaryQuota != nil && len(summaryQuota.Groups) > 0 {
			p.renderAgyQuotaSummaryCard(c, pal, activeAcc, summaryQuota)
		}

		// 3. 5-Column Account Quota Table (matching AgyAccountsPage.tsx 账号 | 订阅档位 | 剩余额度与重置 | 更新于 | 操作)
		p.renderAccountsQuotaTable(c, pal, svc, platform, envID, currentID, accs, quotasMap, refreshingID, busy)
	}

	if narrow {
		ui.Column(c).WidthPercent(100).MinWidth(0).Gap(12).Children(func() {
			renderPlatformRail()
			renderMainPanel()
		})
		return
	}

	ui.Row(c).WidthPercent(100).MinWidth(0).Gap(14).AlignItems(ui.Start).Children(func() {
		renderPlatformRail()
		ui.Column(c).Grow(1).MinWidth(0).Gap(12).Children(renderMainPanel)
	})
}

func (p *Page) renderAccountRefreshSettings(c *ui.Context, pal theme.Palette) {
	intervals := []struct {
		min   int
		label string
	}{
		{0, "关闭"},
		{1, "1 分钟"},
		{5, "5 分钟"},
		{10, "10 分钟"},
		{15, "15 分钟"},
		{30, "30 分钟"},
		{60, "60 分钟"},
	}

	ui.Column(c).
		Key("acc-refresh-settings-panel").
		WidthPercent(100).
		Radius(8).
		Background(pal.WellBg).
		Border(1, pal.Border).
		Padding(11, 13).
		Gap(10).
		Children(func() {
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(8).Children(func() {
				opsIcon(c, "clock", 13.5, pal.Orange)
				ui.Text(c, "自动刷新配额设置").FontSize(12.5).Bold().TextColor(pal.Ink).Grow(1)
				ui.Text(c, "按需定时轮询活跃账号与全部账号配额，避免频繁触发上游限流").FontSize(11).TextColor(pal.Muted)
			})

			ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "当前账号刷新间隔:").FontSize(11.5).Bold().TextColor(pal.Muted).Width(122).Shrink(0)
				for _, opt := range intervals {
					opt := opt
					chip := opsChipButton(c, pal, fmt.Sprintf("acc-ref-cur-%d", opt.min), opt.label, p.accounts.refreshCurrentMin == opt.min)
					if chip.Clicked() {
						p.accounts.refreshCurrentMin = opt.min
					}
				}
			})

			ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "全部账号刷新间隔:").FontSize(11.5).Bold().TextColor(pal.Muted).Width(122).Shrink(0)
				for _, opt := range intervals {
					opt := opt
					chip := opsChipButton(c, pal, fmt.Sprintf("acc-ref-all-%d", opt.min), opt.label, p.accounts.refreshAllMin == opt.min)
					if chip.Clicked() {
						p.accounts.refreshAllMin = opt.min
					}
				}
			})
		})
}

func (p *Page) renderAccountImportDrawer(c *ui.Context, pal theme.Palette, svc ui.Services, platform string, busy bool) {
	importTitle := "导入 Antigravity 账号凭证 (JSON)"
	importPlaceholder := `粘贴导出的凭证 JSON，例如 {"access_token":"...","refresh_token":"..."}`
	switch platform {
	case "codex":
		importTitle = "导入 Codex 账号凭证 (~/.codex/auth.json)"
		importPlaceholder = `粘贴 ~/.codex/auth.json 内容，例如 {"auth_mode":"chatgpt","tokens":{...}} 或 {"OPENAI_API_KEY":"sk-..."}`
	case "grok":
		importTitle = "导入 Grok 账号凭证 (~/.grok/auth.json)"
		importPlaceholder = `粘贴 ~/.grok/auth.json 凭证 JSON 内容`
	}

	ui.Column(c).
		Key("acc-import-form").
		WidthPercent(100).
		Radius(8).
		Background(pal.WellBg).
		Border(1, pal.Border).
		Padding(11, 13).
		Gap(8).
		Children(func() {
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(8).Children(func() {
				opsIcon(c, "download", 13.5, pal.Orange)
				ui.Text(c, importTitle).FontSize(12.5).Bold().TextColor(pal.Ink).Grow(1)
				if canPickAccountCredentialFile() {
					pickBtn := opsButton(c, pal, "acc-import-pick-file", "folder", "选择 JSON 文件", false, busy)
					if pickBtn.Clicked() {
						go func() {
							fname, content, err := pickAccountCredentialFile("选择 " + platformShortLabel(platform) + " 凭证 JSON 文件")
							if err != nil {
								p.pushToast(err.Error(), state.ToastError)
								invalidateSafe(svc)
								return
							}
							if strings.TrimSpace(content) == "" {
								return
							}
							p.mu.Lock()
							p.accounts.pickedCredBody = content
							p.accounts.pickedCredName = strings.TrimSuffix(fname, ".json")
							p.accounts.pickedCredPending = true
							p.mu.Unlock()
							p.pushToast("已载入凭证文件："+fname, state.ToastSuccess)
							invalidateSafe(svc)
						}()
					}
				}
				closeBtn := opsButton(c, pal, "acc-import-close", "x", "取消", false, false)
				if closeBtn.Clicked() {
					p.accounts.showImport = false
				}
			})
			opsTextInput(c, pal, "acc-import-name", &p.accounts.importNameBuf, "导入账号名称（例如 Team Backup）").WidthPercent(100)
			ui.TextAreaBase(c.Key("acc-import-cred"), &p.accounts.importCredBuf).
				WidthPercent(100).
				MinHeight(64).
				MaxHeight(130).
				Padding(7, 9).
				Font("monospace").
				FontSize(11.5).
				TextColor(pal.Ink).
				Placeholder(importPlaceholder).
				PlaceholderColor(pal.Subtle).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Radius(6)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				confirmBtn := opsButton(c, pal, "acc-import-submit", "download", "确认导入", true, busy)
				if confirmBtn.Clicked() {
					name := strings.TrimSpace(p.accounts.importNameBuf)
					cred := strings.TrimSpace(p.accounts.importCredBuf)
					if name == "" {
						name = "Imported"
					}
					if cred == "" {
						cred = "{}"
					}
					p.importAccount(platform, name, cred, svc)
					p.accounts.importNameBuf = ""
					p.accounts.importCredBuf = ""
					p.accounts.showImport = false
				}
				ui.Text(c, "凭据仅加密保存在本机应用数据目录，不会上传第三方").FontSize(11).TextColor(pal.Subtle)
			})
		})
}

// renderAgyQuotaSummaryCard matches AgyQuotaSummary.tsx: displays the current active account's
// subscription plan, lowest remaining quota, and top model family summary strip.
func (p *Page) renderAgyQuotaSummaryCard(c *ui.Context, pal theme.Palette, activeAcc *api.AgyAccount, q *api.AgyQuota) {
	tiles := flattenQuotaTiles(q)
	if len(tiles) == 0 {
		return
	}
	minPct := 100.0
	var minTile quotaTileItem
	for _, t := range tiles {
		if t.pct < minPct {
			minPct = t.pct
			minTile = t
		}
	}
	acctTitle := nonEmpty(q.AccountLabel)
	if activeAcc != nil {
		acctTitle = nonEmpty(activeAcc.Name, activeAcc.Email, activeAcc.ID, acctTitle)
	}
	planLabel := nonEmpty(q.Plan, q.TierID, "Standard")

	ui.Row(c).
		Key("acc-quota-summary-strip").
		WidthPercent(100).
		Wrap().
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Padding(11, 14).
		Gap(14).
		AlignItems(ui.Center).
		Children(func() {
			// Active indicator + account & plan
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				theme.StatusDot(c, pal.Emerald, 8)
				ui.Column(c).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "当前活跃账号: "+nonEmpty(acctTitle, "默认账号")).FontSize(12.5).Bold().TextColor(pal.Ink).SingleLine()
						opsPill(c, pal, planLabel, pal.OrangeSoft, pal.Orange)
					})
					sub := fmt.Sprintf("最低窗口: %s (%.0f%%)", minTile.label, minTile.pct)
					if minTile.resetLabel != "" {
						sub += " · " + minTile.resetLabel
					}
					ui.Text(c, sub).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine()
				})
			})

			ui.Box(c).Grow(1)

			// Compact summary pills for each bucket (up to 4)
			limit := len(tiles)
			if limit > 4 {
				limit = 4
			}
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				for i := 0; i < limit; i++ {
					t := tiles[i]
					col := quotaColor(pal, t.pct)
					ui.Column(c).
						Key(fmt.Sprintf("acc-sum-tile-%d", i)).
						MinWidth(116).
						Radius(7).
						Background(pal.WellBg).
						Border(1, pal.Border).
						Padding(5, 9).
						Gap(4).
						Children(func() {
							ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, t.label).FontSize(10.5).TextColor(pal.Muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								ui.Text(c, fmt.Sprintf("%.0f%%", t.pct)).Font("monospace").FontSize(11).Bold().TextColor(col).Shrink(0)
							})
							opsProgressBar(c, pal, t.pct, col)
						})
				}
			})
		})
}

func (p *Page) renderAccountsQuotaTable(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	platform, envID, currentID string,
	accs []api.AgyAccount,
	quotas map[string]*api.AgyQuota,
	refreshingID string,
	busy bool,
) {
	isAgy := platform == "agy"

	opsCard(c, pal, "acc-table-card", func() {
		// Table Header Row (5 columns matching AgyAccountsPage.tsx)
		ui.Row(c).
			Key("acc-table-head").
			WidthPercent(100).
			Padding(7, 12).
			Radius(7).
			Background(pal.WellBg).
			Gap(10).
			AlignItems(ui.Center).
			Children(func() {
				ui.Text(c, "账号").FontSize(11).Bold().TextColor(pal.Muted).Width(188).Shrink(0)
				ui.Text(c, "订阅档位").FontSize(11).Bold().TextColor(pal.Muted).Width(84).Shrink(0)
				ui.Text(c, "剩余额度与重置").FontSize(11).Bold().TextColor(pal.Muted).Grow(1).MinWidth(220)
				ui.Text(c, "更新于").FontSize(11).Bold().TextColor(pal.Muted).Width(80).Shrink(0)
				ui.Text(c, "操作").FontSize(11).Bold().TextColor(pal.Muted).Width(214).Shrink(0)
			})

		if len(accs) == 0 {
			opsEmptyState(c, pal, "sliders", "暂无已保存的账号", "点击上方「保存当前账号」或「导入凭证」建立多账号配额池")
			return
		}

		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			for _, acc := range accs {
				acc := acc
				isCurrent := acc.Current || (currentID != "" && acc.ID == currentID)
				q := quotas[acc.ID]
				rowBg := pal.CardActive
				rowBorder := pal.Border
				if isCurrent {
					rowBg = pal.SelectedBg
					rowBorder = pal.BorderStrong
				}

				ui.Row(c).
					Key("acc-row-"+platform+"-"+acc.ID).
					WidthPercent(100).
					Radius(9).
					Background(rowBg).
					Border(1, rowBorder).
					Padding(10, 12, 10, 0).
					Gap(10).
					AlignItems(ui.Center).
					Clip().
					Children(func() {
						// 3px Braun Orange left active bar for current row
						barCol := ui.Color{}
						if isCurrent {
							barCol = pal.Orange
						}
						ui.Box(c).Width(3).Height(52).Radius(2).Background(barCol).Shrink(0)

						// Col 1: Account name, email, active dot badge
						ui.Column(c).Width(178).Shrink(0).Gap(3).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								theme.StatusDot(c, condColor(isCurrent, pal.Emerald, pal.Subtle), 7)
								ui.Text(c, nonEmpty(acc.Name, acc.ID)).FontSize(13).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
							})
							if acc.Email != "" {
								ui.Text(c, acc.Email).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							} else {
								ui.Text(c, acc.ID).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							}
							ui.Row(c).Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
								if isCurrent {
									opsPill(c, pal, "当前使用", pal.EmeraldSoft, pal.Emerald)
								}
								if acc.AuthMode != "" {
									opsPill(c, pal, acc.AuthMode, pal.WellBg, pal.Muted)
								}
							})
						})

						// Col 2: Subscription Tier Badge
						ui.Column(c).Width(84).Shrink(0).Gap(4).AlignItems(ui.Start).Children(func() {
							tier := "Standard"
							tierBg, tierFg := pal.WellBg, pal.Muted
							if q != nil && nonEmpty(q.Plan, q.TierID) != "" {
								tier = nonEmpty(q.Plan, q.TierID)
								lt := strings.ToLower(tier)
								if strings.Contains(lt, "ultra") || strings.Contains(lt, "max") || strings.Contains(lt, "pro") {
									tierBg, tierFg = pal.OrangeSoft, pal.Orange
								} else if strings.Contains(lt, "team") || strings.Contains(lt, "enterprise") {
									tierBg, tierFg = pal.VioletSoft, pal.Violet
								}
							}
							opsPill(c, pal, tier, tierBg, tierFg)
							if q != nil && q.TierID != "" && q.Plan != "" && q.TierID != q.Plan {
								ui.Text(c, q.TierID).Font("monospace").FontSize(10).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
							}
						})

						// Col 3: Inline 2-Column AgyQuotaTiles Progress Bars & Reset Countdowns
						ui.Column(c).Grow(1).MinWidth(220).Gap(6).Children(func() {
							renderInlineQuotaTiles(c, pal, acc.ID, q, refreshingID == acc.ID)
						})

						// Col 4: Updated At timestamp
						updatedStr := "刚刚"
						if q != nil && strings.TrimSpace(q.AsOf) != "" {
							updatedStr = formatCompactTime(q.AsOf)
						} else if q == nil {
							updatedStr = "未查询"
						}
						ui.Text(c, updatedStr).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).Width(80).Shrink(0).SingleLine()

						// Col 5: Actions (Refresh | Switch | Delete)
						ui.Row(c).Width(214).Shrink(0).Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
							qBtn := opsButton(c, pal, "acc-quota-"+platform+"-"+acc.ID, "refresh", "刷新", false, busy)
							if qBtn.Clicked() {
								p.fetchAccountQuota(platform, envID, acc.ID, true, svc)
							}
							if !isCurrent {
								swLabel := "切换账号"
								if !isAgy {
									swLabel = "切换平台账号"
								}
								swBtn := opsButton(c, pal, "acc-switch-"+platform+"-"+acc.ID, "check", swLabel, true, busy)
								if swBtn.Clicked() {
									p.switchAccount(platform, envID, acc.ID, svc)
								}
							}
							delBtn := opsDangerButton(c, pal, "acc-del-"+platform+"-"+acc.ID, "trash", "删除", busy)
							if delBtn.Clicked() {
								p.deleteAccount(platform, acc.ID, svc)
							}
						})
					})
			}
		})
	})
}

type quotaTileItem struct {
	id         string
	label      string
	window     string
	pct        float64
	resetLabel string
}

func flattenQuotaTiles(q *api.AgyQuota) []quotaTileItem {
	if q == nil {
		return nil
	}
	var out []quotaTileItem
	for gi, grp := range q.Groups {
		for bi, b := range grp.Buckets {
			pct := math.Round(b.RemainingFraction * 100)
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			lbl := nonEmpty(grp.Name)
			bName := nonEmpty(b.Name, b.Window, b.ID)
			if lbl != "" && bName != "" && !strings.EqualFold(lbl, bName) {
				lbl = lbl + " · " + bName
			} else if lbl == "" {
				lbl = bName
			}
			out = append(out, quotaTileItem{
				id:         fmt.Sprintf("%d-%d-%s", gi, bi, b.ID),
				label:      lbl,
				window:     b.Window,
				pct:        pct,
				resetLabel: formatResetCountdown(b.ResetAt),
			})
		}
	}
	return out
}

// renderInlineQuotaTiles renders the 1:1 2-column AgyQuotaTiles grid inside an account row.
func renderInlineQuotaTiles(c *ui.Context, pal theme.Palette, accID string, q *api.AgyQuota, loading bool) {
	if loading {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			theme.LiveSpinner(c, pal, 13)
			ui.Text(c, "正在刷新配额…").FontSize(11.5).TextColor(pal.Muted)
		})
		return
	}
	tiles := flattenQuotaTiles(q)
	if len(tiles) == 0 {
		msg := "点击右侧「刷新」拉取模型额度"
		if q != nil && q.Detail != "" {
			msg = q.Detail
		}
		ui.Text(c, msg).FontSize(11.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
		return
	}

	// Render in crisp 2-column rows matching AgyQuotaTiles.tsx
	for i := 0; i < len(tiles); i += 2 {
		end := i + 2
		if end > len(tiles) {
			end = len(tiles)
		}
		rowTiles := tiles[i:end]
		ui.Row(c).Key(fmt.Sprintf("acc-qtrow-%s-%d", accID, i)).WidthPercent(100).Gap(8).Children(func() {
			for _, t := range rowTiles {
				t := t
				col := quotaColor(pal, t.pct)
				ui.Column(c).
					Key("acc-qtile-"+accID+"-"+t.id).
					Grow(1).
					MinWidth(0).
					Radius(7).
					Background(pal.CardBg).
					Border(1, pal.Border).
					Padding(6, 9).
					Gap(4).
					Children(func() {
						ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, t.label).FontSize(11).FontWeight(600).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							ui.Text(c, fmt.Sprintf("剩余 %.0f%%", t.pct)).Font("monospace").FontSize(11).Bold().TextColor(col).Shrink(0).SingleLine()
						})
						// 4px tactile quota meter
						ui.Row(c).WidthPercent(100).Height(5).Radius(99).Background(pal.WellBg).Clip().Children(func() {
							if t.pct > 0 {
								ui.Box(c).WidthPercent(float32(t.pct)).Height(5).Radius(99).Background(col)
							}
						})
						if t.resetLabel != "" || t.window != "" {
							ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
								if t.window != "" {
									ui.Text(c, t.window).Font("monospace").FontSize(10).TextColor(pal.Subtle).Shrink(0)
								}
								ui.Box(c).Grow(1)
								if t.resetLabel != "" {
									ui.Text(c, t.resetLabel).Font("monospace").FontSize(10).TextColor(pal.Muted).Shrink(0).SingleLine()
								}
							})
						}
					})
			}
			if len(rowTiles) == 1 {
				ui.Box(c).Grow(1).MinWidth(0)
			}
		})
	}
}

// normalizePlatformQuota converts Codex/Grok raw quota JSON maps (either structured
// AgyQuota-compatible groups or flat *_pct keys) into AgyQuota for unified AgyQuotaTiles rendering.
func normalizePlatformQuota(platform string, raw map[string]any) *api.AgyQuota {
	if len(raw) == 0 {
		return nil
	}
	if b, err := json.Marshal(raw); err == nil {
		var structured api.AgyQuota
		if err := json.Unmarshal(b, &structured); err == nil && len(structured.Groups) > 0 {
			return &structured
		}
	}
	bars := extractPercentMetrics(raw)
	if len(bars) == 0 {
		return nil
	}
	buckets := make([]api.AgyQuotaBucket, 0, len(bars))
	for _, b := range bars {
		label := prettifyQuotaKey(b.k)
		win := ""
		lk := strings.ToLower(b.k)
		if strings.Contains(lk, "weekly") || strings.Contains(lk, "7d") {
			win = "7d"
		} else if strings.Contains(lk, "5h") || strings.Contains(lk, "short") {
			win = "5h"
		} else if strings.Contains(lk, "daily") || strings.Contains(lk, "24h") {
			win = "24h"
		}
		buckets = append(buckets, api.AgyQuotaBucket{
			ID:                b.k,
			Name:              label,
			Window:            win,
			RemainingFraction: b.pct / 100.0,
		})
	}
	plan := mapString(raw, "plan", "tier", "tier_id")
	return &api.AgyQuota{
		Plan: nonEmpty(plan, strings.ToUpper(platform)),
		Groups: []api.AgyQuotaGroup{
			{
				Name:    strings.ToUpper(platform),
				Buckets: buckets,
			},
		},
	}
}

func prettifyQuotaKey(k string) string {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "remaining_pct", "short_pct", "five_hour_pct":
		return "当前窗口"
	case "weekly_pct":
		return "周额度"
	case "daily_pct":
		return "日额度"
	default:
		s := strings.ReplaceAll(k, "_", " ")
		return s
	}
}

func formatResetCountdown(resetAt int64) string {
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
		return "重置于 " + t.Local().Format("01-02 15:04")
	}
	mins := int(diff.Minutes())
	if mins < 60 {
		if mins < 1 {
			mins = 1
		}
		return fmt.Sprintf("%d 分钟后重置", mins)
	}
	hours := mins / 60
	remMin := mins % 60
	if hours < 24 {
		return fmt.Sprintf("%dh %dm 后重置", hours, remMin)
	}
	days := hours / 24
	remH := hours % 24
	return fmt.Sprintf("%d天 %dh 后重置", days, remH)
}

func formatRefreshInterval(min int) string {
	if min <= 0 {
		return "关闭"
	}
	return fmt.Sprintf("%d 分钟", min)
}

func platformBrandKind(platform string) string {
	switch platform {
	case "agy":
		return "antigravity"
	default:
		return platform
	}
}

type pctMetric struct {
	k   string
	pct float64
}

func extractPercentMetrics(m map[string]any) []pctMetric {
	var out []pctMetric
	keys := sortedMapKeys(m)
	sort.Strings(keys)
	for _, k := range keys {
		v := m[k]
		if f, ok := mapFloat(map[string]any{k: v}, k); ok {
			lk := strings.ToLower(k)
			if strings.Contains(lk, "pct") || strings.Contains(lk, "percent") || strings.Contains(lk, "remaining") || strings.Contains(lk, "fraction") {
				pct := f
				if pct > 0 && pct <= 1.0 && strings.Contains(lk, "fraction") {
					pct *= 100
				}
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				out = append(out, pctMetric{k: k, pct: pct})
			}
		}
	}
	return out
}

func quotaColor(pal theme.Palette, pct float64) ui.Color {
	switch {
	case pct >= 50:
		return pal.Emerald
	case pct >= 20:
		return pal.Amber
	default:
		return pal.Red
	}
}

func condColor(cond bool, a, b ui.Color) ui.Color {
	if cond {
		return a
	}
	return b
}

func nonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
