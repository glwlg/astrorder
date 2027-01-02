package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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

type accountSwitchPending struct {
	platform    string
	envID       string
	accountID   string
	accountName string
	detail      string
}

type accountDeletePending struct {
	platform    string
	accountID   string
	accountName string
}

type accountsState struct {
	loaded   bool
	loading  bool
	err      string
	status   string
	platform string // "agy" | "codex" | "grok" | "hermes"
	envID    string
	reqSeq   uint64

	// AGY data
	agyTargets   []api.AccountTarget
	agyState     api.AgyAccountState
	agyList      []api.AgyAccount
	agyQuota     *api.AgyQuota
	agyQuotaID   string
	agyQuotas    map[string]*api.AgyQuota
	agyQuotaErrs map[string]string

	// Platform (Codex / Grok) data
	platTargets   []api.AccountTarget
	platState     api.PlatformAccountState
	platList      []api.AgyAccount
	platQuota     map[string]any
	platQuotaID   string
	platQuotas    map[string]*api.AgyQuota
	platQuotaErrs map[string]string

	// Per-account refresh busy map
	refreshingID string

	// Confirmation guards for active-session switch & permanent account deletion
	pendingSwitch      *accountSwitchPending
	pendingDelete      *accountDeletePending
	clearImportPending bool

	// Auto-refresh settings (matches AccountRefreshSettings.tsx)
	showRefreshSettings bool
	refreshAllMin       int // 0 | 1 | 5 | 10 | 15 | 30 | 60
	refreshCurrentMin   int // 0 | 1 | 5 | 10 | 15 | 30 | 60
	autoRefreshTimer    *time.Timer
	autoRefreshGen      uint64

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

	if changed {
		if p.client != nil {
			p.loadAccounts(false)
		} else {
			p.notify()
		}
	}
}

func (p *Page) loadAccounts(fresh bool) {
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
		p.notify()
		return
	}
	envID := p.accounts.envID
	if envID == "" {
		envID = "local"
		p.accounts.envID = envID
	}
	p.accounts.loading = true
	p.accounts.err = ""
	p.accounts.reqSeq++
	seq := p.accounts.reqSeq
	p.mu.Unlock()
	p.notify()

	go func(reqID uint64, plat, env string, isFresh bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
		defer cancel()

		var errs []string
		if plat == "agy" {
			targets, err := p.client.ListAgyAccountTargets(ctx)
			if err != nil {
				errs = append(errs, "目标环境: "+err.Error())
			}
			st, stateErr := p.client.GetAgyAccountState(ctx, env, isFresh)
			if stateErr != nil {
				errs = append(errs, "账号状态: "+stateErr.Error())
			}
			accs, err := p.client.ListAgyAccounts(ctx)
			if err != nil {
				errs = append(errs, "账号列表: "+err.Error())
			}

			// Fetch per-account quotas with bounded concurrency (max 3) and explicit error capture.
			quotas := make(map[string]*api.AgyQuota, len(accs))
			quotaErrs := make(map[string]string, len(accs))
			var primaryQuota *api.AgyQuota
			primaryID := st.CurrentAccountID
			if primaryID == "" && len(accs) > 0 {
				primaryID = accs[0].ID
			}
			maxFetch := len(accs)
			if maxFetch > 12 {
				maxFetch = 12
			}
			var qMu sync.Mutex
			var wg sync.WaitGroup
			sem := make(chan struct{}, 3)
			for i := 0; i < maxFetch; i++ {
				acc := accs[i]
				isActive := st.CurrentAccountID != "" && acc.ID == st.CurrentAccountID
				if !isActive {
					// On non-fresh automatic load, skip isolated non-active accounts when current-only policy applies.
					if !isFresh && st.QuotaCurrentOnly {
						continue
					}
					if st.QuotaCurrentOnly && !st.IsolatedQuotaSupported {
						continue
					}
				}
				manual := !isActive && isFresh && st.IsolatedQuotaSupported
				wg.Add(1)
				go func(a api.AgyAccount, useManual bool) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					q, qErr := p.client.GetAgyQuotaManual(ctx, env, a.ID, isFresh, useManual)
					qMu.Lock()
					defer qMu.Unlock()
					if qErr != nil {
						quotaErrs[a.ID] = formatAccountQuotaError(qErr)
						return
					}
					qCopy := q
					quotas[a.ID] = &qCopy
					delete(quotaErrs, a.ID)
					if a.ID == primaryID || primaryQuota == nil {
						primaryQuota = &qCopy
						primaryID = a.ID
					}
				}(acc, manual)
			}
			wg.Wait()
			if primaryQuota == nil && primaryID != "" && quotaErrs[primaryID] == "" {
				manual := st.CurrentAccountID != "" && primaryID != st.CurrentAccountID && st.IsolatedQuotaSupported
				if q, qErr := p.client.GetAgyQuotaManual(ctx, env, primaryID, isFresh, manual); qErr == nil {
					qCopy := q
					quotas[primaryID] = &qCopy
					primaryQuota = &qCopy
				} else {
					quotaErrs[primaryID] = formatAccountQuotaError(qErr)
				}
			}

			p.mu.Lock()
			if p.accounts.reqSeq != reqID {
				p.mu.Unlock()
				return
			}
			p.accounts.loading = false
			p.accounts.loaded = true
			if targets != nil {
				p.accounts.agyTargets = targets
			}
			if stateErr == nil {
				p.accounts.agyState = st
			}
			if accs != nil {
				p.accounts.agyList = accs
			}
			if p.accounts.agyQuotas == nil {
				p.accounts.agyQuotas = make(map[string]*api.AgyQuota)
			}
			if p.accounts.agyQuotaErrs == nil {
				p.accounts.agyQuotaErrs = make(map[string]string)
			}
			for id, q := range quotas {
				p.accounts.agyQuotas[id] = q
				delete(p.accounts.agyQuotaErrs, id)
			}
			for id, qe := range quotaErrs {
				p.accounts.agyQuotaErrs[id] = qe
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
			st, stateErr := p.client.GetPlatformAccountState(ctx, plat, env, isFresh)
			if stateErr != nil {
				errs = append(errs, "账号状态: "+stateErr.Error())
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
			quotaErrs := make(map[string]string, len(accs))
			maxFetch := len(accs)
			if maxFetch > 12 {
				maxFetch = 12
			}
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
					q, qErr := p.client.GetPlatformAccountQuota(ctx, plat, env, a.ID, isFresh)
					qMu.Lock()
					defer qMu.Unlock()
					if qErr != nil {
						quotaErrs[a.ID] = formatAccountQuotaError(qErr)
						return
					}
					if norm := normalizePlatformQuota(plat, q); norm != nil {
						platQuotas[a.ID] = norm
					}
					delete(quotaErrs, a.ID)
					if a.ID == primaryID || primaryRaw == nil {
						primaryRaw = q
						primaryID = a.ID
					}
				}(acc)
			}
			wg.Wait()

			p.mu.Lock()
			if p.accounts.reqSeq != reqID {
				p.mu.Unlock()
				return
			}
			p.accounts.loading = false
			p.accounts.loaded = true
			if targets != nil {
				p.accounts.platTargets = targets
			}
			if stateErr == nil {
				p.accounts.platState = st
			}
			if accs != nil {
				p.accounts.platList = accs
			}
			p.accounts.platQuota = primaryRaw
			p.accounts.platQuotaID = primaryID
			if p.accounts.platQuotas == nil {
				p.accounts.platQuotas = make(map[string]*api.AgyQuota)
			}
			if p.accounts.platQuotaErrs == nil {
				p.accounts.platQuotaErrs = make(map[string]string)
			}
			for id, q := range platQuotas {
				p.accounts.platQuotas[id] = q
				delete(p.accounts.platQuotaErrs, id)
			}
			for id, qe := range quotaErrs {
				p.accounts.platQuotaErrs[id] = qe
			}
			p.accounts.err = strings.Join(errs, " | ")
			p.mu.Unlock()
		}
		p.notify()
	}(seq, platform, envID, fresh)
}

func formatAccountQuotaError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "401") || strings.Contains(low, "unauthorized") || strings.Contains(low, "expired") || strings.Contains(low, "invalid_grant"):
		return "凭证已过期或未授权 (401)，请重新导入凭证"
	case strings.Contains(low, "agy_current_account_only") || strings.Contains(low, "403"):
		return "非活跃账号需手动点「刷新」隔离查额 (403)"
	default:
		return msg
	}
}

func isActiveSessionSwitchConflict(err error) bool {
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

func (p *Page) stopAccountsAutoRefresh() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.accounts.autoRefreshGen++
	if p.accounts.autoRefreshTimer != nil {
		p.accounts.autoRefreshTimer.Stop()
		p.accounts.autoRefreshTimer = nil
	}
	p.mu.Unlock()
}

func (p *Page) rescheduleAccountsAutoRefresh() {
	if p == nil || p.client == nil {
		return
	}
	p.mu.Lock()
	p.accounts.autoRefreshGen++
	gen := p.accounts.autoRefreshGen
	if p.accounts.autoRefreshTimer != nil {
		p.accounts.autoRefreshTimer.Stop()
		p.accounts.autoRefreshTimer = nil
	}
	allMin := p.accounts.refreshAllMin
	curMin := p.accounts.refreshCurrentMin
	intervalMin := 0
	refreshAll := false
	if allMin > 0 && (curMin <= 0 || allMin <= curMin) {
		intervalMin = allMin
		refreshAll = true
	} else if curMin > 0 {
		intervalMin = curMin
	}
	if intervalMin <= 0 {
		p.mu.Unlock()
		return
	}
	d := time.Duration(intervalMin) * time.Minute
	p.accounts.autoRefreshTimer = time.AfterFunc(d, func() {
		p.mu.RLock()
		stale := p.accounts.autoRefreshGen != gen
		tab := p.activeTab
		plat := nonEmpty(p.accounts.platform, "agy")
		env := nonEmpty(p.accounts.envID, "local")
		curID := p.accounts.agyState.CurrentAccountID
		if plat != "agy" {
			curID = p.accounts.platState.CurrentAccountID
		}
		p.mu.RUnlock()
		if stale {
			return
		}
		if tab == state.OpsTabAccounts {
			if refreshAll {
				p.loadAccounts(true)
			} else if curID != "" {
				p.fetchAccountQuota(plat, env, curID, true)
			}
		}
		p.rescheduleAccountsAutoRefresh()
	})
	p.mu.Unlock()
}

func (p *Page) fetchAccountQuota(platform, envID, accountID string, fresh bool) {
	if p.client == nil || accountID == "" {
		return
	}
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.refreshingID = accountID
	p.accounts.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
		defer cancel()
		if platform == "agy" {
			q, err := p.client.GetAgyQuotaManual(ctx, envID, accountID, fresh, true)
			p.mu.Lock()
			p.accounts.busyAction = false
			p.accounts.refreshingID = ""
			if p.accounts.agyQuotaErrs == nil {
				p.accounts.agyQuotaErrs = make(map[string]string)
			}
			if err != nil {
				fe := formatAccountQuotaError(err)
				p.accounts.agyQuotaErrs[accountID] = fe
				p.accounts.err = "拉取 AGY 配额失败: " + fe
			} else {
				delete(p.accounts.agyQuotaErrs, accountID)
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
			if p.accounts.platQuotaErrs == nil {
				p.accounts.platQuotaErrs = make(map[string]string)
			}
			if err != nil {
				fe := formatAccountQuotaError(err)
				p.accounts.platQuotaErrs[accountID] = fe
				p.accounts.err = "拉取平台配额失败: " + fe
			} else {
				delete(p.accounts.platQuotaErrs, accountID)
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
		p.notify()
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

func (p *Page) saveAccount(platform, envID, name string) {
	if p.client == nil {
		return
	}
	label := platformShortLabel(platform)
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.err = ""
	p.mu.Unlock()
	p.notify()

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
			p.loadAccounts(false)
			return
		}
		p.notify()
	}()
}

func (p *Page) importAccount(platform, name, cred string) {
	if p.client == nil {
		return
	}
	label := platformShortLabel(platform)
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.err = ""
	p.mu.Unlock()
	p.notify()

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
			p.accounts.clearImportPending = true
			p.accounts.showImport = false
			p.accounts.status = "已导入 " + label + " 账号 (" + id + ")"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已导入 "+label+" 账号", state.ToastSuccess)
			p.loadAccounts(false)
			return
		}
		p.notify()
	}()
}

func (p *Page) switchAccount(platform, envID, accountID, accountName string, confirmActive bool) {
	if p.client == nil || accountID == "" {
		return
	}
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.err = ""
	p.accounts.pendingSwitch = nil
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var res api.AccountSwitchResult
		var err error
		if platform == "agy" {
			res, err = p.client.SwitchAgyAccount(ctx, envID, accountID, confirmActive)
		} else {
			res, err = p.client.SwitchPlatformAccount(ctx, platform, envID, accountID, confirmActive)
		}
		p.mu.Lock()
		p.accounts.busyAction = false
		if err != nil {
			if !confirmActive && isActiveSessionSwitchConflict(err) {
				p.accounts.pendingSwitch = &accountSwitchPending{
					platform:    platform,
					envID:       envID,
					accountID:   accountID,
					accountName: nonEmpty(accountName, accountID),
					detail:      err.Error(),
				}
			} else {
				p.accounts.err = "切换账号失败: " + err.Error()
			}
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
			p.loadAccounts(false)
			return
		}
		p.notify()
	}()
}

func (p *Page) deleteAccount(platform, accountID string) {
	if p.client == nil || accountID == "" {
		return
	}
	label := platformShortLabel(platform)
	p.mu.Lock()
	p.accounts.busyAction = true
	p.accounts.pendingDelete = nil
	p.accounts.err = ""
	p.mu.Unlock()
	p.notify()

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
			p.loadAccounts(false)
			return
		}
		p.notify()
	}()
}

func (p *Page) renderAccounts(pal theme.Palette) {
	// Drain picked JSON credential file safely onto UI-thread form buffers.
	c := ui.Current()
	p.mu.Lock()
	if p.accounts.clearImportPending {
		p.accounts.clearImportPending = false
		p.mu.Unlock()
		p.accounts.importNameBuf = ""
		p.accounts.importCredBuf = ""
		p.mu.Lock()
	}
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
	agyQuotaErrs := make(map[string]string, len(p.accounts.agyQuotaErrs))
	for k, v := range p.accounts.agyQuotaErrs {
		agyQuotaErrs[k] = v
	}
	platTargets := append([]api.AccountTarget(nil), p.accounts.platTargets...)
	platState := p.accounts.platState
	platList := append([]api.AgyAccount(nil), p.accounts.platList...)
	platQuotas := make(map[string]*api.AgyQuota, len(p.accounts.platQuotas))
	for k, v := range p.accounts.platQuotas {
		platQuotas[k] = v
	}
	platQuotaErrs := make(map[string]string, len(p.accounts.platQuotaErrs))
	for k, v := range p.accounts.platQuotaErrs {
		platQuotaErrs[k] = v
	}
	var pendSwitch *accountSwitchPending
	if p.accounts.pendingSwitch != nil {
		cp := *p.accounts.pendingSwitch
		pendSwitch = &cp
	}
	var pendDelete *accountDeletePending
	if p.accounts.pendingDelete != nil {
		cp := *p.accounts.pendingDelete
		pendDelete = &cp
	}
	p.mu.RUnlock()

	// Standalone 1:1 WebView Header (AgentAccountsLayout.tsx)
	if !p.inUnifiedView && !p.compactMode {
		opsPageHeroHeader(
			pal, "acc-hero-header", "accounts", "sliders",
			"Agent 账号管理",
			"统一管理 Antigravity / Codex / Grok 多账号凭据池、实时模型配额与自动轮询策略",
			func() {
				if platform == "agy" && agyState.CurrentAccountID != "" {
					opsPill(pal, "活跃: "+agyState.CurrentAccountID, pal.EmeraldSoft, pal.Emerald)
				} else if platform != "agy" && platState.CurrentAccountID != "" {
					opsPill(pal, "活跃: "+platState.CurrentAccountID, pal.EmeraldSoft, pal.Emerald)
				}
			},
			func() {
				if loading {
					theme.LiveSpinner(pal, 14)
				}
				refBtn := opsButton(pal, "acc-top-refresh", "refresh", "刷新全部", false, loading || busy)
				refBtn.OnClick(func() {
					p.loadAccounts(true)
				})
			},
		)
	}

	opsErrorBanner(pal, errMsg, func() { p.loadAccounts(true) })
	opsStatusBanner(pal, statusMsg)

	// Active-session protection confirmation banner when switch returns 409/disconnect_refused
	if pendSwitch != nil {
		sw := *pendSwitch
		ui.Row().
			Key("acc-switch-confirm-banner").
			Style(style.Width(style.Percent(100)), style.Wrap(true), style.Radius(9), style.Background(pal.AmberSoft), style.BorderWidth(1), style.BorderColor(pal.Amber), style.Padding(9, 12), style.Gap(8), style.Align(style.Center)).
			Children(func() {
				opsIcon("alert-triangle", 14, pal.Amber)
				ui.Column().Style(style.Grow(1), style.MinWidth(180), style.Gap(2)).Children(func() {
					ui.Text("检测到活跃 Agent 会话，切换至「"+sw.accountName+"」将断开当前运行任务").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Amber))
					if sw.detail != "" {
						ui.Text(sw.detail).Style(style.FontSize(11), style.TextColor(pal.Muted))
					}
				})
				cancelBtn := opsButton(pal, "acc-switch-cancel", "x", "取消", false, false)
				cancelBtn.OnClick(func() {
					p.mu.Lock()
					p.accounts.pendingSwitch = nil
					p.mu.Unlock()
					p.bump()
				})
				forceBtn := opsDangerButton(pal, "acc-switch-force-confirm", "check", "确认强制切号", busy)
				forceBtn.OnClick(func() {
					p.switchAccount(sw.platform, sw.envID, sw.accountID, sw.accountName, true)
				})
			})
	}

	// Permanent account deletion confirmation banner
	if pendDelete != nil {
		del := *pendDelete
		ui.Row().
			Key("acc-delete-confirm-banner").
			Style(style.Width(style.Percent(100)), style.Wrap(true), style.Radius(9), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red), style.Padding(9, 12), style.Gap(8), style.Align(style.Center)).
			Children(func() {
				opsIcon("trash", 14, pal.Red)
				ui.Text("确认永久删除账号「"+del.accountName+"」的加密凭证？此操作不可撤销。").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Red), style.Grow(1), style.MinWidth(180))
				cancelBtn := opsButton(pal, "acc-delete-cancel", "x", "取消", false, false)
				cancelBtn.OnClick(func() {
					p.mu.Lock()
					p.accounts.pendingDelete = nil
					p.mu.Unlock()
					p.bump()
				})
				okBtn := opsDangerButton(pal, "acc-delete-confirm-ok", "trash", "确认删除账号", busy)
				okBtn.OnClick(func() {
					p.deleteAccount(del.platform, del.accountID)
				})
			})
	}

	// 2-Column AgentAccountsLayout: Left 182px Platform Rail + Right Accounts Workspace
	narrow := p.isCompact()
	if !narrow && c != nil {
		if w := c.Size().Peek().Width; w > 0 && w < 860 {
			narrow = true
		}
	}

	renderPlatformRail := func() {
		railAttrs := []style.Attr{
			style.NoShrink(true),
			style.Radius(10),
			style.Background(pal.CardBg),
			style.BorderWidth(1),
			style.BorderColor(pal.Border),
			style.Padding(10, 8),
			style.Gap(4),
		}
		if narrow {
			railAttrs = append(railAttrs, style.Width(style.Percent(100)))
		} else {
			railAttrs = append(railAttrs, style.Width(186))
		}
		rail := ui.Column().
			Key("acc-platform-rail").
			Style(railAttrs...)
		rail.Children(func() {
			ui.Text("平台").
				Style(style.FontSize(10.5), style.FontWeight(700), style.TextColor(pal.Subtle), style.Padding(2, 8, 6, 8), style.SingleLine(true))

			renderPlatformItem := func(pm accountPlatformMeta) {
				selected := platform == pm.ID
				rowAttrs := []style.Attr{
					style.Height(38),
					style.Padding(0, 10, 0, 0),
					style.Gap(8),
					style.Align(style.Center),
					style.Radius(8),
					style.Cursor(style.CursorPointer),
					style.Overflow(style.Clip),
				}
				if !narrow {
					rowAttrs = append(rowAttrs, style.Width(style.Percent(100)))
				}
				if selected {
					rowAttrs = append(rowAttrs, style.Background(pal.SelectedBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
				} else {
					rowAttrs = append(rowAttrs, style.Hover(style.Background(pal.CardHover)))
				}
				row := ui.Row().
					Key("acc-plat-" + pm.ID).
					Style(rowAttrs...).Label(pm.Label)
				row.Children(func() {
					// 3px Braun Orange left active bar matching AgentAccountsLayout.css
					barCol := style.Color{}
					if selected {
						barCol = pal.Orange
					}
					ui.Box().Style(style.Width(3), style.Height(22), style.Radius(2), style.Background(barCol), style.NoShrink(true))

					if bmp := theme.AgentBrandBitmap(pm.BrandKind, pal.Dark); bmp != nil {
						ui.Image(bmp).Style(style.Width(20), style.Height(20), style.Radius(5), style.NoShrink(true))
					} else {
						opsIcon("bot", 16, condColor(selected, pal.Orange, pal.Muted))
					}
					ui.Text(pm.Label).
						Style(style.FontSize(12.5), style.FontWeight(style.Weight(
							condWeight(selected, 700, 500))), style.TextColor(condColor(selected, pal.Ink, pal.Muted)), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
					if pm.ComingSoon {
						opsPill(pal, "未接入", pal.WellBg, pal.Subtle)
					}
				})
				row.OnClick(func() {
					if platform == pm.ID {
						return
					}
					p.mu.Lock()
					p.accounts.platform = pm.ID
					p.accounts.status = ""
					p.accounts.err = ""
					p.mu.Unlock()
					p.bump()
					p.loadAccounts(false)
				})
			}

			if narrow {
				ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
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
			opsCard(pal, "acc-hermes-soon", func() {
				opsEmptyState(pal, "bot", "Hermes 账号管理尚未接入", "后续版本将支持 Hermes 多环境凭据托管与实时配额看板")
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

		opsCard(pal, "acc-toolbar-card", func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
				if bmp := theme.AgentBrandBitmap(platformBrandKind(platform), pal.Dark); bmp != nil {
					ui.Image(bmp).Style(style.Width(24), style.Height(24), style.Radius(6), style.NoShrink(true))
				}
				ui.Column().Style(style.Grow(1), style.MinWidth(180), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
						ui.Text(platTitle+" 账号与配额").Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
						opsPill(pal, fmt.Sprintf("%d 个账号", len(accs)), pal.WellBg, pal.Ink)
						if quotaSupported {
							opsPill(pal, "配额已启用", pal.EmeraldSoft, pal.Emerald)
						}
						if quotaPaused {
							opsPill(pal, "配额已暂停", pal.AmberSoft, pal.Amber)
						}
						if isAgy && isolatedSupported {
							opsPill(pal, "支持隔离查额", pal.BlueSoft, pal.Blue)
						}
					})
					modeText := fmt.Sprintf("自动刷新: 全部 %s · 当前 %s", formatRefreshInterval(p.accounts.refreshAllMin), formatRefreshInterval(p.accounts.refreshCurrentMin))
					ui.Text(modeText).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})

				// Target Agent Dropdown (matching AgyAccountsPage.tsx 目标 Agent select)
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Text("目标 Agent:").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.NoShrink(true))
					targetOpts := make([]opsSelectOption, 0, len(targets))
					for _, t := range targets {
						targetOpts = append(targetOpts, opsSelectOption{
							Value: t.ID,
							Label: nonEmpty(t.Name, t.ID),
						})
					}
					selEnv := envID
					opsSelect(pal, "acc-env-select", &selEnv, "选择环境", targetOpts, 148, func(next string) {
						p.mu.Lock()
						p.accounts.envID = next
						p.mu.Unlock()
						p.bump()
						p.loadAccounts(false)
					})
				})
			})

			// Secondary Action Row: Save Current | Import | Refresh All | Refresh Settings
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				submitSave := func() {
					if busy {
						return
					}
					name := strings.TrimSpace(p.accounts.saveNameBuf)
					if name == "" {
						name = "Saved Account"
					}
					p.accounts.saveNameBuf = ""
					p.saveAccount(platform, envID, name)
					p.bump()
				}
				opsTextInputOpts(pal, "acc-save-name", &p.accounts.saveNameBuf, "保存别名（例如 Work / Primary，留空自动命名）", nil, func(string) {
					submitSave()
				}).Style(style.Grow(1), style.MinWidth(210))
				saveBtn := opsButton(pal, "acc-save-btn", "plus", "保存当前账号", true, busy)
				saveBtn.OnClick(submitSave)

				impBtn := opsButton(pal, "acc-import-toggle", "download", "导入凭证", p.accounts.showImport, false)
				impBtn.OnClick(func() {
					p.accounts.showImport = !p.accounts.showImport
					if p.accounts.showImport {
						p.accounts.showRefreshSettings = false
					}
					p.bump()
				})

				freshBtn := opsButton(pal, "acc-fresh-quota", "refresh", "刷新当前额度", false, loading || busy)
				freshBtn.OnClick(func() {
					p.loadAccounts(true)
				})

				cfgBtn := opsButton(pal, "acc-refresh-settings-btn", "settings", "刷新设置", p.accounts.showRefreshSettings, false)
				cfgBtn.OnClick(func() {
					p.accounts.showRefreshSettings = !p.accounts.showRefreshSettings
					if p.accounts.showRefreshSettings {
						p.accounts.showImport = false
					}
					p.bump()
				})
			})

			// Collapsible AccountRefreshSettings Panel (matching AccountRefreshSettings.tsx)
			if p.accounts.showRefreshSettings {
				p.renderAccountRefreshSettings(pal)
			}

			// Collapsible Import Credentials Drawer (matching AgyAccountImportDialog.tsx)
			if p.accounts.showImport {
				p.renderAccountImportDrawer(pal, platform, busy)
			}
		})

		// 2. Active Quota Summary Strip (matching AgyQuotaSummary.tsx)
		if summaryQuota != nil && len(summaryQuota.Groups) > 0 {
			p.renderAgyQuotaSummaryCard(pal, activeAcc, summaryQuota)
		}

		// 3. 5-Column Account Quota Table (matching AgyAccountsPage.tsx 账号 | 订阅档位 | 剩余额度与重置 | 更新于 | 操作)
		quotaErrsMap := platQuotaErrs
		if isAgy {
			quotaErrsMap = agyQuotaErrs
		}
		p.renderAccountsQuotaTable(pal, platform, envID, currentID, accs, quotasMap, quotaErrsMap, refreshingID, busy)
	}

	if narrow {
		ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(12)).Children(func() {
			renderPlatformRail()
			renderMainPanel()
		})
		return
	}

	ui.Row().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(14), style.Align(style.Start)).Children(func() {
		renderPlatformRail()
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(12)).Children(renderMainPanel)
	})
}

func (p *Page) renderAccountRefreshSettings(pal theme.Palette) {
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

	ui.Column().
		Key("acc-refresh-settings-panel").
		Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(11, 13), style.Gap(10)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				opsIcon("clock", 13.5, pal.Orange)
				ui.Text("自动刷新配额设置").Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
				ui.Text("按需定时轮询活跃账号与全部账号配额，避免频繁触发上游限流").Style(style.FontSize(11), style.TextColor(pal.Muted))
			})

			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text("当前账号刷新间隔:").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(122), style.NoShrink(true))
				for _, opt := range intervals {
					opt := opt
					chip := opsChipButton(pal, fmt.Sprintf("acc-ref-cur-%d", opt.min), opt.label, p.accounts.refreshCurrentMin == opt.min)
					chip.OnClick(func() {
						p.mu.Lock()
						p.accounts.refreshCurrentMin = opt.min
						p.mu.Unlock()
						p.rescheduleAccountsAutoRefresh()
						p.bump()
					})
				}
			})

			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text("全部账号刷新间隔:").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(122), style.NoShrink(true))
				for _, opt := range intervals {
					opt := opt
					chip := opsChipButton(pal, fmt.Sprintf("acc-ref-all-%d", opt.min), opt.label, p.accounts.refreshAllMin == opt.min)
					chip.OnClick(func() {
						p.mu.Lock()
						p.accounts.refreshAllMin = opt.min
						p.mu.Unlock()
						p.rescheduleAccountsAutoRefresh()
						p.bump()
					})
				}
			})
		})
}

func (p *Page) renderAccountImportDrawer(pal theme.Palette, platform string, busy bool) {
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

	ui.Column().
		Key("acc-import-form").
		Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(11, 13), style.Gap(8)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				opsIcon("download", 13.5, pal.Orange)
				ui.Text(importTitle).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
				if canPickAccountCredentialFile() {
					pickBtn := opsButton(pal, "acc-import-pick-file", "folder", "选择 JSON 文件", false, busy)
					pickBtn.OnClick(func() {
						go func() {
							fname, content, err := pickAccountCredentialFile("选择 " + platformShortLabel(platform) + " 凭证 JSON 文件")
							if err != nil {
								p.pushToast(err.Error(), state.ToastError)
								p.notify()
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
							p.notify()
						}()
					})
				}
				closeBtn := opsButton(pal, "acc-import-close", "x", "取消", false, false)
				closeBtn.OnClick(func() {
					p.accounts.showImport = false
					p.bump()
				})
			})
			opsTextInput(pal, "acc-import-name", &p.accounts.importNameBuf, "导入账号名称（例如 Team Backup）").Style(style.Width(style.Percent(100)))
			opsTextArea(
				pal,
				"acc-import-cred",
				&p.accounts.importCredBuf,
				importPlaceholder,
				style.Width(style.Percent(100)),
				style.MinHeight(64),
				style.MaxHeight(130),
				style.Padding(7, 9),
				style.Font("monospace"),
				style.FontSize(11.5),
				style.TextColor(pal.Ink),
				style.PlaceholderColor(pal.Subtle),
				style.Background(pal.CardBg),
				style.BorderWidth(1),
				style.BorderColor(pal.Border),
				style.Radius(6),
			)
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				confirmBtn := opsButton(pal, "acc-import-submit", "download", "确认导入", true, busy)
				confirmBtn.OnClick(func() {
					name := strings.TrimSpace(p.accounts.importNameBuf)
					cred := strings.TrimSpace(p.accounts.importCredBuf)
					if cred == "" {
						p.pushToast("请先粘贴凭证 JSON 内容或选择本地凭证文件", state.ToastError)
						return
					}
					if name == "" {
						name = "Imported"
					}
					p.importAccount(platform, name, cred)
					p.bump()
				})
				ui.Text("凭据仅加密保存在本机应用数据目录，不会上传第三方").Style(style.FontSize(11), style.TextColor(pal.Subtle))
			})
		})
}

// renderAgyQuotaSummaryCard matches AgyQuotaSummary.tsx: displays the current active account's
// subscription plan, lowest remaining quota, and top model family summary strip.
func (p *Page) renderAgyQuotaSummaryCard(pal theme.Palette, activeAcc *api.AgyAccount, q *api.AgyQuota) {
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

	ui.Row().
		Key("acc-quota-summary-strip").
		Style(style.Width(style.Percent(100)), style.Wrap(true), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(11, 14), style.Gap(14), style.Align(style.Center)).
		Children(func() {
			// Active indicator + account & plan
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				theme.StatusDot(pal.Emerald, 8)
				ui.Column().Style(style.Gap(2)).Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text("当前活跃账号: "+nonEmpty(acctTitle, "默认账号")).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
						opsPill(pal, planLabel, pal.OrangeSoft, pal.Orange)
					})
					sub := fmt.Sprintf("最低窗口: %s (%.0f%%)", minTile.label, minTile.pct)
					if minTile.resetLabel != "" {
						sub += " · " + minTile.resetLabel
					}
					ui.Text(sub).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
				})
			})

			ui.Box().Style(style.Grow(1))

			// Compact summary pills for each bucket (up to 4)
			limit := len(tiles)
			if limit > 4 {
				limit = 4
			}
			ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				for i := 0; i < limit; i++ {
					t := tiles[i]
					col := quotaColor(pal, t.pct)
					ui.Column().
						Key(fmt.Sprintf("acc-sum-tile-%d", i)).
						Style(style.MinWidth(116), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(5, 9), style.Gap(4)).
						Children(func() {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
								ui.Text(t.label).Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								ui.Textf("%.0f%%", t.pct).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(col), style.NoShrink(true))
							})
							opsProgressBar(pal, t.pct, col)
						})
				}
			})
		})
}

func (p *Page) renderAccountsQuotaTable(
	pal theme.Palette,
	platform, envID, currentID string,
	accs []api.AgyAccount,
	quotas map[string]*api.AgyQuota,
	quotaErrs map[string]string,
	refreshingID string,
	busy bool,
) {
	isAgy := platform == "agy"

	opsCard(pal, "acc-table-card", func() {
		// Table Header Row (5 columns matching AgyAccountsPage.tsx)
		ui.Row().
			Key("acc-table-head").
			Style(style.Width(style.Percent(100)), style.Padding(7, 12), style.Radius(7), style.Background(pal.WellBg), style.Gap(10), style.Align(style.Center)).
			Children(func() {
				ui.Text("账号").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(188), style.NoShrink(true))
				ui.Text("订阅档位").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(84), style.NoShrink(true))
				ui.Text("剩余额度与重置").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(220))
				ui.Text("更新于").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(80), style.NoShrink(true))
				ui.Text("操作").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Width(214), style.NoShrink(true))
			})

		if len(accs) == 0 {
			opsEmptyState(pal, "sliders", "暂无已保存的账号", "点击上方「保存当前账号」或「导入凭证」建立多账号配额池")
			return
		}

		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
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

				ui.Row().
					Key("acc-row-"+platform+"-"+acc.ID).
					Style(style.Width(style.Percent(100)), style.Radius(9), style.Background(rowBg), style.BorderWidth(1), style.BorderColor(rowBorder), style.Padding(10, 12, 10, 0), style.Gap(10), style.Align(style.Center), style.Overflow(style.Clip)).
					Children(func() {
						// 3px Braun Orange left active bar for current row
						barCol := style.Color{}
						if isCurrent {
							barCol = pal.Orange
						}
						ui.Box().Style(style.Width(3), style.Height(52), style.Radius(2), style.Background(barCol), style.NoShrink(true))

						// Col 1: Account name, email, active dot badge
						ui.Column().Style(style.Width(178), style.NoShrink(true), style.Gap(3)).Children(func() {
							ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
								theme.StatusDot(condColor(isCurrent, pal.Emerald, pal.Subtle), 7)
								ui.Text(nonEmpty(acc.Name, acc.ID)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							})
							if acc.Email != "" {
								ui.Text(acc.Email).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							} else {
								ui.Text(acc.ID).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
							ui.Row().Style(style.Gap(5), style.Align(style.Center), style.Wrap(true)).Children(func() {
								if isCurrent {
									opsPill(pal, "当前使用", pal.EmeraldSoft, pal.Emerald)
								}
								if acc.AuthMode != "" {
									opsPill(pal, acc.AuthMode, pal.WellBg, pal.Muted)
								}
							})
						})

						// Col 2: Subscription Tier Badge
						ui.Column().Style(style.Width(84), style.NoShrink(true), style.Gap(4), style.Align(style.Start)).Children(func() {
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
							opsPill(pal, tier, tierBg, tierFg)
							if q != nil && q.TierID != "" && q.Plan != "" && q.TierID != q.Plan {
								ui.Text(q.TierID).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
							}
						})

						// Col 3: Inline 2-Column AgyQuotaTiles Progress Bars & Reset Countdowns (with per-account error notice)
						ui.Column().Style(style.Grow(1), style.MinWidth(220), style.Gap(6)).Children(func() {
							renderInlineQuotaTiles(pal, acc.ID, q, quotaErrs[acc.ID], refreshingID == acc.ID)
						})

						// Col 4: Updated At timestamp
						updatedStr := "刚刚"
						if q != nil && strings.TrimSpace(q.AsOf) != "" {
							updatedStr = formatCompactTime(q.AsOf)
						} else if q == nil {
							updatedStr = "未查询"
						}
						ui.Text(updatedStr).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.Width(80), style.NoShrink(true), style.SingleLine(true))

						// Col 5: Actions (Refresh | Switch | Delete)
						ui.Row().Style(style.Width(214), style.NoShrink(true), style.Gap(5), style.Wrap(true), style.Align(style.Center)).Children(func() {
							qBtn := opsButton(pal, "acc-quota-"+platform+"-"+acc.ID, "refresh", "刷新", false, busy)
							qBtn.OnClick(func() {
								p.fetchAccountQuota(platform, envID, acc.ID, true)
							})
							if !isCurrent {
								swLabel := "切换账号"
								if !isAgy {
									swLabel = "切换平台账号"
								}
								swBtn := opsButton(pal, "acc-switch-"+platform+"-"+acc.ID, "check", swLabel, true, busy)
								swBtn.OnClick(func() {
									p.switchAccount(platform, envID, acc.ID, nonEmpty(acc.Name, acc.ID), false)
								})
							}
							delBtn := opsDangerButton(pal, "acc-del-"+platform+"-"+acc.ID, "trash", "删除", busy)
							delBtn.OnClick(func() {
								p.mu.Lock()
								p.accounts.pendingDelete = &accountDeletePending{
									platform:    platform,
									accountID:   acc.ID,
									accountName: nonEmpty(acc.Name, acc.ID),
								}
								p.mu.Unlock()
								p.bump()
							})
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
func renderInlineQuotaTiles(pal theme.Palette, accID string, q *api.AgyQuota, quotaErr string, loading bool) {
	if loading {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			theme.LiveSpinner(pal, 13)
			ui.Text("正在刷新配额…").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
		})
		return
	}
	if strings.TrimSpace(quotaErr) != "" {
		ui.Row().
			Key("acc-qerr-"+accID).
			Style(style.Width(style.Percent(100)), style.Padding(5, 8), style.Radius(6), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red), style.Gap(6), style.Align(style.Center)).
			Children(func() {
				opsIcon("alert-triangle", 12, pal.Red)
				ui.Text(quotaErr).Style(style.FontSize(11), style.TextColor(pal.Red), style.Grow(1), style.MinWidth(0))
			})
	}
	tiles := flattenQuotaTiles(q)
	if len(tiles) == 0 {
		if strings.TrimSpace(quotaErr) != "" {
			return
		}
		msg := "点击右侧「刷新」拉取模型额度"
		if q != nil && q.Detail != "" {
			msg = q.Detail
		}
		ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
		return
	}

	// Render in crisp 2-column rows matching AgyQuotaTiles.tsx
	for i := 0; i < len(tiles); i += 2 {
		end := i + 2
		if end > len(tiles) {
			end = len(tiles)
		}
		rowTiles := tiles[i:end]
		ui.Row().Key(fmt.Sprintf("acc-qtrow-%s-%d", accID, i)).Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			for _, t := range rowTiles {
				t := t
				col := quotaColor(pal, t.pct)
				ui.Column().
					Key("acc-qtile-"+accID+"-"+t.id).
					Style(style.Grow(1), style.MinWidth(0), style.Radius(7), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(6, 9), style.Gap(4)).
					Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(t.label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							ui.Textf("剩余 %.0f%%", t.pct).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(col), style.NoShrink(true), style.SingleLine(true))
						})
						// 4px tactile quota meter
						ui.Row().Style(style.Width(style.Percent(100)), style.Height(5), style.Radius(99), style.Background(pal.WellBg), style.Overflow(style.Clip)).Children(func() {
							if t.pct > 0 {
								ui.Box().Style(style.Width(style.Percent(float32(t.pct))), style.Height(5), style.Radius(99), style.Background(col))
							}
						})
						if t.resetLabel != "" || t.window != "" {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
								if t.window != "" {
									ui.Text(t.window).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.NoShrink(true))
								}
								ui.Box().Style(style.Grow(1))
								if t.resetLabel != "" {
									ui.Text(t.resetLabel).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Muted), style.NoShrink(true), style.SingleLine(true))
								}
							})
						}
					})
			}
			if len(rowTiles) == 1 {
				ui.Box().Style(style.Grow(1), style.MinWidth(0))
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

func quotaColor(pal theme.Palette, pct float64) style.Color {
	switch {
	case pct >= 50:
		return pal.Emerald
	case pct >= 20:
		return pal.Amber
	default:
		return pal.Red
	}
}

func condColor(cond bool, a, b style.Color) style.Color {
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
