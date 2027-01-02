package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type bastionState struct {
	loaded      bool
	loading     bool
	executing   bool
	tailPolling bool
	err         string
	statusMsg   string

	subTab string // "terminal" | "approvals" | "audit" | "config"

	statusMap  map[string]any
	sessions   []api.BastionSessionSummary
	approvals  []api.BastionApprovalItem
	audit      []api.BastionAuditEntry
	selectedID string
	tailOutput string
	lastExec   *api.BastionExecResult

	// Active-chat reporting & quiet tail polling timestamps (protected by p.mu)
	lastReportedChatKey   string
	lastReportedChatTitle string
	lastReportedChatAt    time.Time
	lastTailPollAt        time.Time

	// Config sync epoch
	cfgEpoch       uint64
	syncedCfgEpoch uint64
	loadedCfg      api.BastionConfig

	// UI-thread buffers
	cfgPolicy     string
	cfgPuttyBuf   string
	cfgTimeoutBuf string

	// Per-session live interactive Ghostty + WebSocket terminal handles
	termMgr bastionTerminalManager
}

// Close releases long-lived Ops resources including live Bastion SSH terminals
// and their backing WebSocket connections. Safe to call multiple times.
func (p *Page) Close() {
	if p == nil {
		return
	}
	p.stopGitLabPollTimer()
	p.stopAccountsAutoRefresh()
	p.mu.Lock()
	p.backups.pollGen++
	p.mu.Unlock()
	p.bastionCloseAllTerminals()
}

var bastionDirectHTTPClient = newBastionHTTPClient()

func newBastionHTTPClient() *http.Client {
	if runtime.GOOS == "js" {
		return &http.Client{Timeout: 10 * time.Second}
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
		},
	}
}

func parseBastionStatusConfig(st map[string]any) (policy, fallbackPutty string, timeoutSec int) {
	if st == nil {
		return "", "", 0
	}
	if cfgMap, ok := st["config"].(map[string]any); ok && cfgMap != nil {
		policy = mapString(cfgMap, "policy")
		fallbackPutty = mapString(cfgMap, "fallback_putty_path")
		switch v := cfgMap["default_timeout_sec"].(type) {
		case float64:
			timeoutSec = int(v)
		case int:
			timeoutSec = v
		case string:
			timeoutSec, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	if policy == "" {
		policy = mapString(st, "policy")
	}
	if fallbackPutty == "" {
		fallbackPutty = mapString(st, "fallback_putty_path")
	}
	if timeoutSec <= 0 {
		switch v := st["default_timeout_sec"].(type) {
		case float64:
			timeoutSec = int(v)
		case int:
			timeoutSec = v
		case string:
			timeoutSec, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	return policy, fallbackPutty, timeoutSec
}

func (p *Page) bastionPostJSON(ctx context.Context, path string, payload any, out any) error {
	if p == nil || p.client == nil {
		return fmt.Errorf("bastion client not configured")
	}
	base, tok := p.client.Endpoint()
	target := p.client.ResolveURL(path)
	if strings.TrimSpace(target) == "" {
		return fmt.Errorf("bastion endpoint not configured")
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if u, parseErr := url.Parse(base); parseErr == nil && u.Scheme != "" && u.Host != "" {
		req.Header.Set("Origin", u.Scheme+"://"+u.Host)
	}
	resp, err := bastionDirectHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	if out != nil && len(bytes.TrimSpace(rawResp)) > 0 {
		return json.Unmarshal(rawResp, out)
	}
	return nil
}

func (p *Page) activeChatFromStore() (agentID, sessionID, title string) {
	if p == nil || p.store == nil {
		return "", "", ""
	}
	p.store.Read(func(st *state.State) {
		if st.ActiveSessionKey == "" {
			return
		}
		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			agentID = strings.TrimSpace(sess.AgentID)
			sessionID = strings.TrimSpace(sess.ID)
			title = strings.TrimSpace(sess.Title)
		}
	})
	return agentID, sessionID, title
}

// ReportBastionActiveChat reports the active native MyGo chat session to
// POST /api/v1/ext/bastion-ssh/active-chat with client_kind="mygo" so newly
// bridged Xshell/SecureCRT/PuTTY sessions always bind to Native MyGo instead of
// a background Wails WebView window.
func (p *Page) ReportBastionActiveChat(ctx context.Context, agentID, sessionID, title string) {
	if p == nil || p.client == nil {
		return
	}
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	stitle := strings.TrimSpace(title)
	if sid == "" {
		return
	}
	key := aid + "::" + sid
	now := time.Now()
	p.mu.Lock()
	if p.bastion.lastReportedChatKey == key &&
		p.bastion.lastReportedChatTitle == stitle &&
		!p.bastion.lastReportedChatAt.IsZero() &&
		now.Sub(p.bastion.lastReportedChatAt) < 15*time.Second {
		p.mu.Unlock()
		return
	}
	p.bastion.lastReportedChatKey = key
	p.bastion.lastReportedChatTitle = stitle
	p.bastion.lastReportedChatAt = now
	p.mu.Unlock()

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
	}
	_ = p.bastionPostJSON(ctx, "/api/v1/ext/bastion-ssh/active-chat", map[string]any{
		"agent_id":      aid,
		"session_id":    sid,
		"session_title": stitle,
		"client_kind":   "mygo",
		"focused":       true,
	}, nil)
}

func (p *Page) maybeReportBastionActiveChatAsync() {
	if p == nil || p.client == nil {
		return
	}
	aid, sid, title := p.activeChatFromStore()
	if sid == "" {
		return
	}
	key := aid + "::" + sid
	p.mu.RLock()
	fresh := p.bastion.lastReportedChatKey == key &&
		p.bastion.lastReportedChatTitle == title &&
		!p.bastion.lastReportedChatAt.IsZero() &&
		time.Since(p.bastion.lastReportedChatAt) < 15*time.Second
	p.mu.RUnlock()
	if fresh {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		p.ReportBastionActiveChat(ctx, aid, sid, title)
	}()
}

// BindBastionSession binds or rebinds a bridged SSH terminal to the currently
// active native MyGo chat session (client_kind="mygo").
func (p *Page) BindBastionSession(bastionSessionID string) {
	if p == nil || p.client == nil || strings.TrimSpace(bastionSessionID) == "" {
		return
	}
	aid, sid, title := p.activeChatFromStore()
	if sid == "" {
		p.pushToast("请先打开一个对话会话再绑定终端", state.ToastWarning)
		return
	}
	p.mu.Lock()
	p.bastion.executing = true
	p.bastion.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		var resp struct {
			OK      bool                      `json:"ok"`
			Session api.BastionSessionSummary `json:"session"`
		}
		err := p.bastionPostJSON(
			ctx,
			"/api/v1/ext/bastion-ssh/sessions/"+url.PathEscape(bastionSessionID)+"/bind",
			map[string]any{
				"agent_id":      aid,
				"session_id":    sid,
				"session_title": title,
				"client_kind":   "mygo",
			},
			&resp,
		)
		p.mu.Lock()
		p.bastion.executing = false
		if err != nil {
			p.bastion.err = "绑定堡垒机会话失败: " + err.Error()
		} else {
			if resp.Session.ID != "" {
				upsertBastionSessionLocked(&p.bastion.sessions, resp.Session)
				p.bastion.selectedID = resp.Session.ID
			}
			p.bastion.statusMsg = "已将终端绑定到当前会话"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已将 SSH 终端绑定到当前会话", state.ToastSuccess)
			p.loadBastion()
		}
		p.notify()
	}()
}

func upsertBastionSessionLocked(list *[]api.BastionSessionSummary, item api.BastionSessionSummary) {
	if strings.TrimSpace(item.ID) == "" {
		return
	}
	for i := range *list {
		if (*list)[i].ID == item.ID {
			(*list)[i] = item
			return
		}
	}
	*list = append([]api.BastionSessionSummary{item}, *list...)
}

func upsertBastionApprovalLocked(list *[]api.BastionApprovalItem, item api.BastionApprovalItem) {
	if strings.TrimSpace(item.ID) == "" {
		return
	}
	for i := range *list {
		if (*list)[i].ID == item.ID {
			(*list)[i] = item
			return
		}
	}
	*list = append([]api.BastionApprovalItem{item}, *list...)
}

func decodeEventSubObject[T any](raw json.RawMessage, key string) (T, bool) {
	var out T
	if len(bytes.TrimSpace(raw)) == 0 {
		return out, false
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return out, false
	}
	sub, ok := envelope[key]
	if !ok || len(bytes.TrimSpace(sub)) == 0 {
		return out, false
	}
	if err := json.Unmarshal(sub, &out); err != nil {
		return out, false
	}
	return out, true
}

func decodeEventStringField(raw json.RawMessage, key string) string {
	var envelope map[string]json.RawMessage
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &envelope) != nil {
		return ""
	}
	sub, ok := envelope[key]
	if !ok || len(bytes.TrimSpace(sub)) == 0 {
		return ""
	}
	var val string
	if json.Unmarshal(sub, &val) != nil {
		return ""
	}
	return strings.TrimSpace(val)
}

func isExternalWebClientKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "webview", "wails", "classic", "browser", "web":
		return true
	default:
		return false
	}
}

// HandleBastionEvent consumes real-time bastion.* events pushed over the backend
// event stream so Native MyGo immediately hydrates newly connected Xshell /
// SecureCRT / PuTTY sessions, opens Sidecar SSH 桥接, surfaces pending approvals,
// and brings the native window into view.
func (p *Page) HandleBastionEvent(ev api.EventEnvelope) (handled bool, openSidecar bool, focusWindow bool) {
	if p == nil || !strings.HasPrefix(ev.Type, "bastion.") {
		return false, false, false
	}

	switch ev.Type {
	case "bastion.session.created":
		sess, ok := decodeEventSubObject[api.BastionSessionSummary](ev.Data, "session")
		prefClient := decodeEventStringField(ev.Data, "preferred_client")
		ownedByOtherWebClient := isExternalWebClientKind(prefClient)
		p.mu.Lock()
		p.bastion.loaded = true
		if !ownedByOtherWebClient {
			p.bastion.subTab = "terminal"
		}
		if ok && sess.ID != "" {
			upsertBastionSessionLocked(&p.bastion.sessions, sess)
			if !ownedByOtherWebClient || p.bastion.selectedID == "" {
				p.bastion.selectedID = sess.ID
				if sess.TailPreview != "" {
					p.bastion.tailOutput = sess.TailPreview
				}
			}
			p.bastion.lastTailPollAt = time.Now()
		}
		p.mu.Unlock()

		if p.client != nil {
			p.loadBastion()
			if ok && sess.ID != "" && !ownedByOtherWebClient {
				p.refreshBastionTail(sess.ID)
			}
		}
		p.notify()
		if p.store != nil {
			p.store.Update(func(*state.State) {})
		}
		if ownedByOtherWebClient {
			return true, false, false
		}
		label := "新的远程终端"
		if ok {
			label = nonEmpty(sess.Title, sess.Host, sess.ID, label)
		}
		p.pushToast("SSH 桥接已连接："+label, state.ToastSuccess)
		return true, true, true

	case "bastion.session.updated":
		if sess, ok := decodeEventSubObject[api.BastionSessionSummary](ev.Data, "session"); ok && sess.ID != "" {
			p.mu.Lock()
			upsertBastionSessionLocked(&p.bastion.sessions, sess)
			p.mu.Unlock()
		}
		if p.client != nil {
			p.loadBastion()
		}
		p.notify()
		return true, false, false

	case "bastion.session.closed":
		if sess, ok := decodeEventSubObject[api.BastionSessionSummary](ev.Data, "session"); ok && sess.ID != "" {
			sess.State = "closed"
			p.mu.Lock()
			upsertBastionSessionLocked(&p.bastion.sessions, sess)
			p.mu.Unlock()
			p.bastionCloseTerminal(sess.ID)
		}
		if p.client != nil {
			p.loadBastion()
		}
		p.notify()
		return true, false, false

	case "bastion.approval.created":
		ap, ok := decodeEventSubObject[api.BastionApprovalItem](ev.Data, "approval")
		p.mu.Lock()
		p.bastion.loaded = true
		if ok && ap.ID != "" {
			if ap.Status == "" {
				ap.Status = "pending"
			}
			upsertBastionApprovalLocked(&p.bastion.approvals, ap)
			pendingCount := 0
			for _, item := range p.bastion.approvals {
				if item.Status == "" || strings.EqualFold(item.Status, "pending") {
					pendingCount++
				}
			}
			p.badgeBastion = pendingCount
		}
		p.bastion.subTab = "approvals"
		p.mu.Unlock()

		summary := "请核对远程终端待审批命令"
		if ok && strings.TrimSpace(ap.Command) != "" {
			cmd := strings.TrimSpace(ap.Command)
			if len(cmd) > 64 {
				cmd = cmd[:64] + "…"
			}
			summary = nonEmpty(ap.SessionTitle, ap.Host, "目标主机") + "：" + cmd
		}
		p.pushToast("SSH 桥接命令待审批 · "+summary, state.ToastWarning)
		if p.client != nil {
			p.loadBastion()
		}
		p.notify()
		if p.store != nil {
			p.store.Update(func(*state.State) {})
		}
		return true, true, true

	case "bastion.approval.resolved":
		if ap, ok := decodeEventSubObject[api.BastionApprovalItem](ev.Data, "approval"); ok && ap.ID != "" {
			p.mu.Lock()
			upsertBastionApprovalLocked(&p.bastion.approvals, ap)
			pendingCount := 0
			for _, item := range p.bastion.approvals {
				if item.Status == "" || strings.EqualFold(item.Status, "pending") {
					pendingCount++
				}
			}
			p.badgeBastion = pendingCount
			p.mu.Unlock()
		}
		if p.client != nil {
			p.loadBastion()
		}
		p.notify()
		if p.store != nil {
			p.store.Update(func(*state.State) {})
		}
		return true, false, false

	default:
		return false, false, false
	}
}

func (p *Page) loadBastion() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.bastion.loading = true
	p.bastion.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		st, err := p.client.GetBastionStatus(ctx)
		if err != nil {
			errs = append(errs, "状态: "+err.Error())
		}
		sessions, err := p.client.ListBastionSessions(ctx)
		if err != nil {
			errs = append(errs, "会话: "+err.Error())
		}
		approvals, err := p.client.ListBastionApprovals(ctx)
		if err != nil {
			errs = append(errs, "审批: "+err.Error())
		}
		audit, err := p.client.ListBastionAudit(ctx)
		if err != nil {
			errs = append(errs, "审计: "+err.Error())
		}

		p.mu.RLock()
		selID := p.bastion.selectedID
		p.mu.RUnlock()
		if selID == "" && len(sessions) > 0 {
			selID = sessions[0].ID
		}

		var tail string
		if selID != "" {
			if out, tErr := p.client.GetBastionSessionTail(ctx, selID, 120); tErr == nil {
				tail = out
			}
		}

		pendingCount := 0
		for _, ap := range approvals {
			if ap.Status == "" || strings.EqualFold(ap.Status, "pending") {
				pendingCount++
			}
		}

		p.mu.Lock()
		p.bastion.loading = false
		p.bastion.loaded = true
		p.bastion.lastTailPollAt = time.Now()
		if st != nil {
			p.bastion.statusMap = st
			pol, fbPutty, timeoutSec := parseBastionStatusConfig(st)
			if pol != "" || fbPutty != "" || timeoutSec > 0 {
				if pol != "" {
					p.bastion.loadedCfg.Policy = pol
				}
				if fbPutty != "" {
					p.bastion.loadedCfg.FallbackPuttyPath = fbPutty
				}
				if timeoutSec > 0 {
					p.bastion.loadedCfg.DefaultTimeoutSec = timeoutSec
				}
				p.bastion.cfgEpoch++
			}
		}
		if sessions != nil {
			p.bastion.sessions = sessions
		}
		if approvals != nil {
			p.bastion.approvals = approvals
			p.badgeBastion = pendingCount
		}
		if audit != nil {
			p.bastion.audit = audit
		}
		p.bastion.selectedID = selID
		if tail != "" {
			p.bastion.tailOutput = tail
		}
		p.bastion.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		p.notify()
	}()
}

func (p *Page) pollBastionTailQuiet(sessionID string) {
	if p == nil || p.client == nil || sessionID == "" {
		return
	}
	p.mu.Lock()
	if p.bastion.tailPolling || p.bastion.loading {
		p.mu.Unlock()
		return
	}
	p.bastion.tailPolling = true
	p.bastion.lastTailPollAt = time.Now()
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		out, err := p.client.GetBastionSessionTail(ctx, sessionID, 120)
		changed := false
		p.mu.Lock()
		p.bastion.tailPolling = false
		p.bastion.lastTailPollAt = time.Now()
		if err == nil && p.bastion.selectedID == sessionID && out != p.bastion.tailOutput {
			p.bastion.tailOutput = out
			changed = true
		}
		p.mu.Unlock()
		if changed {
			p.notify()
		}
	}()
}

func (p *Page) refreshBastionTail(sessionID string) {
	if p.client == nil || sessionID == "" {
		return
	}
	p.mu.Lock()
	p.bastion.selectedID = sessionID
	p.bastion.loading = true
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		out, err := p.client.GetBastionSessionTail(ctx, sessionID, 120)
		p.mu.Lock()
		p.bastion.loading = false
		p.bastion.lastTailPollAt = time.Now()
		if err != nil {
			p.bastion.err = "拉取终端输出失败: " + err.Error()
		} else {
			p.bastion.tailOutput = out
		}
		p.mu.Unlock()
		p.notify()
	}()
}

func (p *Page) interruptBastionSession(sessionID string) {
	if sessionID == "" {
		return
	}
	if p.bastionSendInterrupt(sessionID) {
		return
	}
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.InterruptBastionSession(ctx, sessionID)
		p.mu.Lock()
		if err != nil {
			p.bastion.err = "发送 Ctrl+C 失败: " + err.Error()
		} else {
			p.bastion.statusMsg = "已向会话 " + sessionID + " 发送中断信号 (Ctrl+C)"
		}
		p.mu.Unlock()
		p.notify()
	}()
}

func (p *Page) closeBastionSession(sessionID string) {
	if sessionID == "" {
		return
	}
	p.bastionCloseTerminal(sessionID)
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.CloseBastionSession(ctx, sessionID)
		p.mu.Lock()
		if err != nil {
			p.bastion.err = "断开会话失败: " + err.Error()
		} else {
			p.bastion.statusMsg = "已断开堡垒机会话 " + sessionID
			for i := range p.bastion.sessions {
				if p.bastion.sessions[i].ID == sessionID {
					p.bastion.sessions[i].State = "closed"
				}
			}
		}
		p.mu.Unlock()
		p.notify()
	}()
}

func (p *Page) decideBastionApproval(approvalID string, approve bool) {
	if p.client == nil || approvalID == "" {
		return
	}
	p.mu.Lock()
	p.bastion.executing = true
	p.bastion.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		updated, err := p.client.DecideBastionApproval(ctx, approvalID, approve)
		p.mu.Lock()
		p.bastion.executing = false
		if err != nil {
			p.bastion.err = "处理堡垒机审批失败: " + err.Error()
		} else {
			pendingCount := 0
			for i := range p.bastion.approvals {
				if p.bastion.approvals[i].ID == approvalID {
					if updated.Status != "" {
						p.bastion.approvals[i].Status = updated.Status
					} else if approve {
						p.bastion.approvals[i].Status = "approved"
					} else {
						p.bastion.approvals[i].Status = "rejected"
					}
				}
				if p.bastion.approvals[i].Status == "" || strings.EqualFold(p.bastion.approvals[i].Status, "pending") {
					pendingCount++
				}
			}
			p.badgeBastion = pendingCount
			verdict := "已拒绝"
			if approve {
				verdict = "已批准"
			}
			p.bastion.statusMsg = fmt.Sprintf("堡垒机审批 %s：%s", approvalID, verdict)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("堡垒机审批已处理", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) saveBastionConfig(cfg api.BastionConfig) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.bastion.executing = true
	p.bastion.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		saved, err := p.client.UpdateBastionConfig(ctx, cfg)
		p.mu.Lock()
		p.bastion.executing = false
		if err != nil {
			p.bastion.err = "更新堡垒机配置失败: " + err.Error()
		} else {
			p.bastion.loadedCfg = saved
			p.bastion.cfgEpoch++
			p.bastion.statusMsg = "堡垒机安全策略已更新：" + saved.Policy
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("堡垒机配置已保存", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) renderBastion(pal theme.Palette) {
	// Proactively tell bastion-ssh that Native MyGo owns the currently viewed chat session.
	c := ui.Current()
	p.maybeReportBastionActiveChatAsync()

	p.mu.RLock()
	loaded := p.bastion.loaded
	loading := p.bastion.loading
	executing := p.bastion.executing
	tailPolling := p.bastion.tailPolling
	lastTailPollAt := p.bastion.lastTailPollAt
	errMsg := p.bastion.err
	statusMsg := p.bastion.statusMsg
	subTab := nonEmpty(p.bastion.subTab, "terminal")
	statusMap := p.bastion.statusMap
	sessions := append([]api.BastionSessionSummary(nil), p.bastion.sessions...)
	approvals := append([]api.BastionApprovalItem(nil), p.bastion.approvals...)
	audit := append([]api.BastionAuditEntry(nil), p.bastion.audit...)
	selID := p.bastion.selectedID
	tailOutput := p.bastion.tailOutput
	lastExec := p.bastion.lastExec
	cfgEpoch := p.bastion.cfgEpoch
	loadedCfg := p.bastion.loadedCfg
	p.mu.RUnlock()

	if subTab == "terminal" && p.client != nil && !loading && !executing && !tailPolling && selID != "" {
		_, _, wsConnected, _, _, _, _ := p.bastionLiveStatus(selID)
		if !wsConnected {
			for _, s := range sessions {
				if s.ID == selID && (s.State == "" || strings.EqualFold(s.State, "connected")) {
					if !lastTailPollAt.IsZero() && time.Since(lastTailPollAt) >= 2*time.Second {
						p.pollBastionTailQuiet(selID)
					}
					if c != nil {
						pollID := selID
						cancel := c.After(2*time.Second, func() {
							p.pollBastionTailQuiet(pollID)
						})
						ui.OnCleanup(cancel)
					}
					break
				}
			}
		}
	}

	if cfgEpoch != p.bastion.syncedCfgEpoch {
		p.bastion.syncedCfgEpoch = cfgEpoch
		if loadedCfg.Policy != "" {
			p.bastion.cfgPolicy = loadedCfg.Policy
		}
		if loadedCfg.FallbackPuttyPath != "" {
			p.bastion.cfgPuttyBuf = loadedCfg.FallbackPuttyPath
		}
		if loadedCfg.DefaultTimeoutSec > 0 {
			p.bastion.cfgTimeoutBuf = strconv.Itoa(loadedCfg.DefaultTimeoutSec)
		}
	}

	pendingItems := make([]api.BastionApprovalItem, 0, len(approvals))
	for _, ap := range approvals {
		if ap.Status == "" || strings.EqualFold(ap.Status, "pending") {
			pendingItems = append(pendingItems, ap)
		}
	}
	pendingApprovals := len(pendingItems)
	onlineSessions := 0
	for _, s := range sessions {
		if s.State == "" || strings.EqualFold(s.State, "connected") {
			onlineSessions++
		}
	}

	compact := p.isCompact()
	curPolicy := nonEmpty(p.bastion.cfgPolicy, loadedCfg.Policy, "manual")

	if !compact && !p.inUnifiedView {
		opsPageHeroHeader(
			pal, "bst-hero-header", "terminal", "terminal",
			"SSH 桥接 · 堡垒机控制台",
			"实时终端同步、高危命令人工拦截审批、安全策略切换与完整审计留痕",
			func() {
				opsPill(pal, fmt.Sprintf("%d 在线", onlineSessions), pal.EmeraldSoft, pal.Emerald)
				if pendingApprovals > 0 {
					opsPill(pal, fmt.Sprintf("%d 待审批", pendingApprovals), pal.AmberSoft, pal.Amber)
				}
			},
			func() {
				if loading {
					theme.LiveSpinner(pal, 14)
				}
				refBtn := opsButton(pal, "bst-top-refresh", "refresh", "刷新", false, loading)
				refBtn.OnClick(func() {
					p.loadBastion()
				})
			},
		)
	}

	opsErrorBanner(pal, errMsg, func() { p.loadBastion() })
	opsStatusBanner(pal, statusMsg)

	// 1:1 Topbar (BastionTerminalPanel.tsx): Policy Quick-Toggle + Online Badge + Sub-view Tabs
	opsCardCompact(pal, "bst-nav-card", compact, func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			// Online indicator + Quick Policy Pill
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.Row().Style(style.Padding(2, 8), style.Gap(5), style.Radius(99), style.Background(condColor(onlineSessions > 0, pal.EmeraldSoft, pal.WellBg)), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					theme.StatusDot(condColor(onlineSessions > 0, pal.Emerald, pal.Subtle), 6)
					ui.Textf("%d 会话在线", onlineSessions).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(condColor(onlineSessions > 0, pal.Emerald, pal.Muted)), style.SingleLine(true))
				})

				// Clickable Policy Quick-Toggle matching BastionTerminalPanel.tsx
				polLabel := "手动审批"
				polBg, polFg := pal.AmberSoft, pal.Amber
				if curPolicy == "readonly_auto" {
					polLabel = "只读自动放行"
					polBg, polFg = pal.BlueSoft, pal.Blue
				}
				polPill := ui.Row().
					Key("bst-policy-quick-toggle").
					Style(style.Height(24), style.Padding(0, 9), style.Gap(5), style.Radius(99), style.Background(polBg), style.BorderWidth(1), style.BorderColor(polFg), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).Label("切换策略: " + polLabel)

				polPill.Children(func() {
					opsIcon("approval-strict", 11, polFg)
					ui.Text(polLabel).Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(polFg), style.SingleLine(true))
				})
				polPill.OnClick(func() {
					if executing || !loaded {
						return
					}
					nextPol := "readonly_auto"
					if curPolicy == "readonly_auto" {
						nextPol = "manual"
					}
					p.bastion.cfgPolicy = nextPol
					timeoutSec, _ := strconv.Atoi(strings.TrimSpace(p.bastion.cfgTimeoutBuf))
					if timeoutSec <= 0 {
						timeoutSec = 60
					}
					p.saveBastionConfig(api.BastionConfig{
						Policy:            nextPol,
						FallbackPuttyPath: strings.TrimSpace(p.bastion.cfgPuttyBuf),
						DefaultTimeoutSec: timeoutSec,
					})
				})
			})

			if !compact {
				ui.Box().Style(style.Grow(1))
			}

			opsSegmentedWell(pal, "bst-subtabs-well", func() {
				for _, tab := range []struct{ id, label string }{
					{"terminal", "终端控制台"},
					{"approvals", fmt.Sprintf("审批待办 (%d)", pendingApprovals)},
					{"audit", fmt.Sprintf("审计日志 (%d)", len(audit))},
					{"config", "安全配置"},
				} {
					tab := tab
					seg := opsSegItem(pal, "bst-tab-"+tab.id, tab.label, subTab == tab.id)
					seg.OnClick(func() {
						p.mu.Lock()
						p.bastion.subTab = tab.id
						p.mu.Unlock()
						p.bump()
					})
				}
			})
		})
	})

	// Inline Pending Approvals Alert Banner on Terminal tab (matching BastionTerminalPanel.tsx!)
	if subTab == "terminal" && pendingApprovals > 0 {
		first := pendingItems[0]
		ui.Column().
			Key("bst-inline-approval-banner").
			Style(style.Width(style.Percent(100)), style.Radius(9), style.Background(pal.AmberSoft), style.BorderWidth(1), style.BorderColor(pal.Amber), style.Padding(9, 11), style.Gap(6)).
			Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					opsIcon("alert-triangle", 13, pal.Amber)
					ui.Textf("待审批远端命令 (%d)", pendingApprovals).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Amber))
					opsPill(pal, bastionRiskLabel(first.Risk), pal.RedSoft, pal.Red)
					ui.Text(nonEmpty(first.SessionTitle, first.Host, first.SessionID)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(80), style.SingleLine(true), style.Ellipsis("…"))
				})
				opsDarkTerminal(pal, "bst-inline-ap-cmd", first.Command, 54)
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					if first.Reason != "" {
						ui.Text(first.Reason).Style(style.FontSize(11), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(100), style.SingleLine(true), style.Ellipsis("…"))
					} else {
						ui.Box().Style(style.Grow(1))
					}
					goBtn := opsButton(pal, "bst-inline-goto-ap", "approval-strict", "处理审批", false, false)
					goBtn.OnClick(func() {
						p.mu.Lock()
						p.bastion.subTab = "approvals"
						p.mu.Unlock()
						p.bump()
					})
				})
			})
	}

	switch subTab {
	case "approvals":
		p.renderBastionApprovals(pal, approvals, executing, compact)
	case "audit":
		p.renderBastionAudit(pal, audit, compact)
	case "config":
		p.renderBastionConfig(pal, statusMap, executing, compact)
	default:
		p.renderBastionTerminal(pal, statusMap, sessions, selID, tailOutput, lastExec, executing, compact, pendingApprovals > 0)
	}
}

func (p *Page) renderBastionTerminal(
	pal theme.Palette,
	statusMap map[string]any,
	sessions []api.BastionSessionSummary,
	selID, tailOutput string,
	lastExec *api.BastionExecResult,
	executing bool,
	compact bool,
	hasPendingBanner bool,
) {
	var selected *api.BastionSessionSummary
	for i := range sessions {
		if sessions[i].ID == selID {
			selected = &sessions[i]
			break
		}
	}
	if selected == nil && len(sessions) > 0 {
		selected = &sessions[0]
		selID = selected.ID
	}

	// Horizontal Session Tab Bar (matching bastion.css .bastion-tablist) — keeps terminal above the fold in 520px Sidecar!
	if len(sessions) > 0 {
		ui.Row().
			Key("bst-session-tablist").
			Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).
			Children(func() {
				for _, s := range sessions {
					s := s
					isSel := s.ID == selID
					isOnline := s.State == "" || strings.EqualFold(s.State, "connected")
					tab := ui.Column().
						Key("bst-sess-"+s.ID).
						Style(style.Radius(8), style.Background(condColor(isSel, pal.CardBg, pal.WellBg)), style.BorderWidth(1), style.BorderColor(condColor(isSel, pal.Orange, pal.Border)), style.Padding(6, 10, 0, 10), style.Gap(5), style.Cursor(style.CursorPointer), style.Overflow(style.Clip), style.NoShrink(true))
					tab.Children(func() {
						ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
							theme.StatusDot(condColor(isOnline, pal.Emerald, pal.Subtle), 6.5)
							ui.Text(nonEmpty(s.Title, s.Host, s.ID)).
								Style(style.FontSize(12), style.FontWeight(style.Weight(
									condWeight(isSel, 700, 500))), style.TextColor(condColor(isSel, pal.Ink, pal.Muted)), style.SingleLine(true))
							if s.Host != "" && s.Title != "" && s.Host != s.Title && !compact {
								ui.Text(s.Host).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true))
							}
						})
						barCol := style.Transparent
						if isSel {
							barCol = pal.Orange
						}
						ui.Box().Style(style.Width(style.Percent(100)), style.Height(2.5), style.Radius(2), style.Background(barCol))
					})
					tab.OnClick(func() {
						if isSel {
							return
						}
						p.mu.Lock()
						p.bastion.selectedID = s.ID
						p.mu.Unlock()
						hasLive, _, wsConnected, _, _, _, _ := p.bastionLiveStatus(s.ID)
						if !hasLive || !wsConnected {
							p.refreshBastionTail(s.ID)
						} else {
							p.bump()
						}
					})
				}
			})
	} else {
		xshellScript := mapString(statusMap, "xshell_script_path", "xshell_bridge_script", "bridge_script")
		opsCardCompact(pal, "bst-empty-sessions", compact, func() {
			opsEmptyState(pal, "terminal", "暂无活跃 SSH 桥接会话", "在官方 Xshell / SecureCRT 或 PuTTY 桥接登录堡垒机后，将自动接入原生星序终端标签页")
			if xshellScript != "" {
				ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center), style.Padding(6, 8), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
					ui.Text(xshellScript).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(120), style.SingleLine(true), style.Ellipsis("…"))
					cpBtn := opsButton(pal, "bst-empty-copy-xshell", "copy", "复制 Xshell 脚本路径", false, false)
					cpBtn.OnClick(func() {
						if cur := ui.Current(); cur != nil {
							cur.Clipboard().SetText(xshellScript)
						}
						p.pushToast("已复制 Xshell 桥接脚本路径", state.ToastSuccess)
					})
				})
			}
		})
	}

	// Dark Interactive Terminal Stage Card (1:1 BastionTerminalPanel.tsx)
	termBg := style.Hex("#101418")
	stageHeaderBg := style.Hex("#161C23")
	stageBorder := style.Hex("#24303F")
	if pal.Dark {
		termBg = style.Hex("#0B0E12")
		stageHeaderBg = style.Hex("#131820")
		stageBorder = pal.BorderStrong
	}

	var hasLive, hasTerm, wsConnected, wsStarting, wsExited bool
	var wsErr string
	if selected != nil {
		hasLive, hasTerm, wsConnected, wsStarting, wsExited, wsErr, _ = p.bastionLiveStatus(selected.ID)
	}
	termH := bastionViewportHeight(compact, hasPendingBanner)

	ui.Column().
		Key("bst-term-card").
		Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(10), style.Background(termBg), style.BorderWidth(1), style.BorderColor(stageBorder), style.Overflow(style.Clip)).
		Children(func() {
			// Dark Terminal Stage Sub-bar
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Wrap(true), style.Background(stageHeaderBg), style.BorderColor(stageBorder), style.Padding(8, 11), style.Gap(8), style.Align(style.Center), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					if selected != nil {
						isOnline := selected.State == "" || strings.EqualFold(selected.State, "connected")
						dotCol := pal.Subtle
						pillBg := style.RGBA(148, 163, 184, 0.16)
						pillFg := style.Hex("#94A3B8")
						clientTag := "已断开"
						if isOnline {
							dotCol = pal.Emerald
							pillBg = style.RGBA(16, 185, 129, 0.16)
							pillFg = style.Hex("#34D399")
							clientTag = "SSH 在线"
							if strings.Contains(strings.ToLower(selected.ClientType), "xshell") {
								clientTag = "官方 Xshell 同步"
							} else if strings.Contains(strings.ToLower(selected.ClientType), "securecrt") {
								clientTag = "官方 SecureCRT 同步"
							}
							if hasLive && !wsConnected {
								if wsStarting {
									dotCol = pal.Amber
									pillBg = style.RGBA(245, 158, 11, 0.16)
									pillFg = style.Hex("#FBBF24")
									clientTag = "连接中…"
								} else if wsExited || wsErr != "" {
									dotCol = pal.Amber
									pillBg = style.RGBA(245, 158, 11, 0.16)
									pillFg = style.Hex("#FBBF24")
									clientTag = "WS 已断开"
								}
							}
						}
						theme.StatusDot(dotCol, 7)
						opsPill(pal, clientTag, pillBg, pillFg)
						if isOnline && wsConnected {
							opsPill(pal, "WS 实时", style.RGBA(45, 212, 191, 0.14), style.Hex("#2DD4BF"))
						}
						hostLine := nonEmpty(selected.Host, selected.ID)
						if selected.Username != "" {
							hostLine = selected.Username + "@" + hostLine
						}
						if selected.Port > 0 {
							hostLine = fmt.Sprintf("%s:%d", hostLine, selected.Port)
						}
						ui.Text(hostLine).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(style.Hex("#CBD5E1")), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(100))

						_, activeChatID, _ := p.activeChatFromStore()
						if isOnline && activeChatID != "" && selected.BoundSessionID != activeChatID {
							bindLabel := "绑定到当前会话"
							if selected.BoundSessionID != "" {
								bindLabel = "转绑到此会话"
							}
							bindBtn := bastionDarkBtn("bst-bind-"+selected.ID, "link", bindLabel, false)
							bindBtn.OnClick(func() {
								if !executing {
									p.BindBastionSession(selected.ID)
								}
							})
						}
						if selected.BoundSessionID != "" && p.cb.OnOpenSession != nil {
							jumpBtn := bastionDarkBtn("bst-jump-"+selected.ID, "chat", "绑定会话", false)
							jumpBtn.OnClick(func() {
								p.cb.OnOpenSession(selected.BoundAgentID, selected.BoundSessionID)
							})
						}
					} else {
						ui.Text("SSH 交互终端").Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Hex("#94A3B8")), style.Grow(1))
					}

					if selected != nil {
						ui.Row().Style(style.Gap(5), style.Align(style.Center), style.Wrap(true)).Children(func() {
							if hasTerm {
								clrBtn := bastionDarkBtn("bst-term-clear", "trash", "清屏", false)
								clrBtn.OnClick(func() {
									p.bastionClearTerminal(selected.ID)
								})
								reBtn := bastionDarkBtn("bst-ws-reconnect", "refresh", "重连", false)
								reBtn.OnClick(func() {
									p.bastionReconnectTerminal(selected.ID)
								})
							} else {
								isSelOnline := selected.State == "" || strings.EqualFold(selected.State, "connected")
								if isSelOnline {
									reBtn := bastionDarkBtn("bst-ws-retry", "refresh", "重试连接", false)
									reBtn.OnClick(func() {
										p.bastionReconnectTerminal(selected.ID)
									})
								}
								tBtn := bastionDarkBtn("bst-tail-ref", "refresh", "刷新输出", false)
								tBtn.OnClick(func() {
									p.refreshBastionTail(selected.ID)
								})
							}
							intBtn := bastionDarkBtn("bst-interrupt", "stop", "Ctrl+C", false)
							intBtn.OnClick(func() {
								p.interruptBastionSession(selected.ID)
							})
							closeBtn := bastionDarkBtn("bst-close", "x", "断开会话", true)
							closeBtn.OnClick(func() {
								p.closeBastionSession(selected.ID)
							})
						})
					}
				})

			// Interactive Ghostty Terminal (desktop + libghostty-vt) or Clean Fallback Output Viewport
			p.renderBastionTerminalViewport(pal, selected, tailOutput, termH, termBg, stageHeaderBg, stageBorder)

			// Last Exec Telemetry Strip
			if lastExec != nil {
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Wrap(true), style.Background(stageHeaderBg), style.BorderColor(stageBorder), style.Padding(6, 11), style.Gap(6), style.Align(style.Center), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						opsStatusBadge(pal, condString(lastExec.OK, "ok", "failed"))
						opsPill(pal, fmt.Sprintf("exit %d · %dms", lastExec.ExitCode, lastExec.DurationMS), style.RGBA(148, 163, 184, 0.14), style.Hex("#CBD5E1"))
						if lastExec.Risk != "" {
							opsStatusBadge(pal, lastExec.Risk)
						}
						if lastExec.Decision != "" {
							opsPill(pal, lastExec.Decision, pal.BlueSoft, pal.Blue)
						}
					})
			}
		})
}

func bastionViewportHeight(compact bool, hasPendingBanner bool) float32 {
	c := ui.Current()
	fallbackH := float32(380)
	if compact {
		fallbackH = 340
	}
	if c == nil {
		return fallbackH
	}
	winH := c.Size().Peek().Height
	if winH <= 0 {
		return fallbackH
	}
	overhead := float32(290)
	if compact {
		overhead = 240
	}
	if hasPendingBanner {
		overhead += 120
	}
	h := winH - overhead
	if h < 280 {
		h = 280
	}
	if h > 760 {
		h = 760
	}
	return h
}

func (p *Page) renderBastionFallbackViewport(
	_ theme.Palette,
	selected *api.BastionSessionSummary,
	displayOut string,
	termH float32,
	stageHeaderBg, stageBorder style.Color,
	hint string,
) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Padding(10, 12)).Children(func() {
		outText := displayOut
		outCol := style.Hex("#E6EDF3")
		if strings.TrimSpace(outText) == "" {
			outText = "$ 等待终端实时输出…"
			outCol = style.Hex("#64748B")
		}
		ui.ScrollView().Key("bst-tail-lcd").
			Style(style.Width(style.Percent(100)), style.MinHeight(140), style.MaxHeight(termH)).
			Children(func() {
				ui.Text(outText).
					Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.5), style.TextColor(outCol))
			})
	})

	if hint != "" && selected != nil {
		ui.Row().
			Key("bst-native-term-hint").
			Style(style.Width(style.Percent(100)), style.Background(stageHeaderBg), style.BorderColor(stageBorder), style.Padding(6, 11), style.Gap(6), style.Align(style.Center), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				opsIcon("terminal", 11, style.Hex("#2DD4BF"))
				ui.Text(hint).Style(style.FontSize(11), style.TextColor(style.Hex("#94A3B8")), style.Grow(1), style.MinWidth(0))
			})
	}
}

func (p *Page) renderBastionApprovals(pal theme.Palette, approvals []api.BastionApprovalItem, busy, compact bool) {
	opsCardCompact(pal, "bst-approvals-card", compact, func() {
		opsSectionHeaderCompact(pal, "approval-strict", "高危命令审批待办", "Agent 发起的堡垒机命令需经人工审核方可放行", compact, nil)
		if len(approvals) == 0 {
			opsEmptyState(pal, "check-circle", "当前无待审批的堡垒机命令", "所有 Agent 远端命令均已处置完毕")
			return
		}
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			for _, ap := range approvals {
				ap := ap
				pending := ap.Status == "" || strings.EqualFold(ap.Status, "pending")
				ui.Column().
					Key("bst-ap-"+ap.ID).
					Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(condColor(pending, pal.Amber, pal.Border)), style.Padding(10, 12), style.Gap(6)).
					Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
							opsStatusBadge(pal, nonEmpty(ap.Risk, "write"))
							opsPill(pal, bastionRiskLabel(ap.Risk), pal.WellBg, pal.Ink)
							opsStatusBadge(pal, nonEmpty(ap.Status, "pending"))
							ui.Text(nonEmpty(ap.SessionTitle, ap.Host, ap.SessionID)).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(100), style.SingleLine(true), style.Ellipsis("…"))
							ui.Text(formatCompactTime(ap.CreatedAt)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle))
						})
						opsDarkTerminal(pal, "bst-ap-cmd-"+ap.ID, ap.Command, 90)
						if ap.Reason != "" {
							ui.Text("原因: "+ap.Reason).Style(style.FontSize(12), style.TextColor(pal.Muted))
						}
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
							if ap.CallerAgent != "" {
								opsPill(pal, "Agent: "+ap.CallerAgent, pal.WellBg, pal.Muted)
							}
							ui.Box().Style(style.Grow(1))
							if pending {
								okBtn := opsButton(pal, "bst-ap-ok-"+ap.ID, "check", "批准执行", true, busy)
								okBtn.OnClick(func() {
									p.decideBastionApproval(ap.ID, true)
								})
								rejBtn := opsDangerButton(pal, "bst-ap-rej-"+ap.ID, "x", "拒绝命令", busy)
								rejBtn.OnClick(func() {
									p.decideBastionApproval(ap.ID, false)
								})
							}
						})
					})
			}
		})
	})
}

func (p *Page) renderBastionAudit(pal theme.Palette, audit []api.BastionAuditEntry, compact bool) {
	opsCardCompact(pal, "bst-audit-card", compact, func() {
		opsSectionHeaderCompact(pal, "file-code", "堡垒机命令审计日志", "完整记录所有终端与 Agent 执行历史", compact, nil)
		if len(audit) == 0 {
			opsEmptyState(pal, "file-code", "暂无审计日志记录", "执行命令后将自动写入审计流水")
			return
		}
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
			for _, entry := range audit {
				entry := entry
				if compact {
					ui.Column().
						Key("bst-aud-"+entry.ID).
						Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(8, 10), style.Gap(5)).
						Children(func() {
							ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
								opsStatusBadge(pal, nonEmpty(entry.Risk, "readonly"))
								opsStatusBadge(pal, nonEmpty(entry.Decision, "approved"))
								ui.Textf("exit=%d · %dms", entry.ExitCode, entry.DurationMS).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted))
								ui.Box().Style(style.Grow(1))
								ui.Text(formatCompactTime(entry.Timestamp)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle))
							})
							ui.Text(entry.Command).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Ink))
						})
					continue
				}
				ui.Row().
					Key("bst-aud-"+entry.ID).
					Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(8, 11), style.Gap(8), style.Align(style.Center)).
					Children(func() {
						ui.Text(formatCompactTime(entry.Timestamp)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.Width(86), style.NoShrink(true))
						opsStatusBadge(pal, nonEmpty(entry.Risk, "readonly"))
						opsStatusBadge(pal, nonEmpty(entry.Decision, "approved"))
						ui.Text(entry.Command).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						ui.Textf("exit=%d · %dms", entry.ExitCode, entry.DurationMS).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.NoShrink(true))
					})
			}
		})
	})
}

func (p *Page) renderBastionConfig(pal theme.Palette, statusMap map[string]any, busy, compact bool) {
	opsCardCompact(pal, "bst-cfg-card", compact, func() {
		opsSectionHeaderCompact(pal, "settings", "安全策略与客户端桥接配置", "控制 Agent 命令审批模式、默认超时与 Xshell/PuTTY 桥接参数", compact, nil)

		// Xshell / SecureCRT / PuTTY Local Bridge status well matching BastionTerminalPanel.tsx
		if len(statusMap) > 0 {
			xshellPath := mapString(statusMap, "xshell_script_path", "xshell_bridge_script", "bridge_script")
			securecrtPath := mapString(statusMap, "securecrt_script_path")
			puttyPath := mapString(statusMap, "bridge_exe_path")
			ui.Column().Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(9, 11), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					opsIcon("wifi", 13, pal.Emerald)
					ui.Text("本机 SSH 桥接守护状态").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1))
					runningStr := "online"
					if mapString(statusMap, "running") == "false" || statusMap["ok"] == false {
						runningStr = "offline"
					}
					opsStatusBadge(pal, runningStr)
				})
				if xshellPath != "" {
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text("Xshell 同步脚本: "+xshellPath).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						cpBtn := opsButton(pal, "bst-cfg-copy-xshell", "copy", "复制 Xshell", false, false)
						cpBtn.OnClick(func() {
							if cur := ui.Current(); cur != nil {
								cur.Clipboard().SetText(xshellPath)
							}
							p.pushToast("已复制 Xshell 桥接脚本路径", state.ToastSuccess)
						})
					})
				} else {
					ui.Text("在 Xshell / SecureCRT 中加载 astrorder-xshell-bridge.js 即可自动同步在线终端").Style(style.FontSize(11), style.TextColor(pal.Muted))
				}
				if securecrtPath != "" {
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text("SecureCRT 脚本: "+securecrtPath).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						cpBtn := opsButton(pal, "bst-cfg-copy-crt", "copy", "复制 SecureCRT", false, false)
						cpBtn.OnClick(func() {
							if cur := ui.Current(); cur != nil {
								cur.Clipboard().SetText(securecrtPath)
							}
							p.pushToast("已复制 SecureCRT 桥接脚本路径", state.ToastSuccess)
						})
					})
				}
				if puttyPath != "" {
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text("PuTTY 桥接程序: "+puttyPath).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						cpBtn := opsButton(pal, "bst-cfg-copy-putty", "copy", "复制 PuTTY", false, false)
						cpBtn.OnClick(func() {
							if cur := ui.Current(); cur != nil {
								cur.Clipboard().SetText(puttyPath)
							}
							p.pushToast("已复制 PuTTY 桥接程序路径", state.ToastSuccess)
						})
					})
				}
			})
		}

		ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text("审批策略:").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.NoShrink(true))
			for _, pol := range []struct{ id, label string }{
				{"manual", "manual（全部人工审批）"},
				{"readonly_auto", "readonly_auto（只读自动放行）"},
			} {
				pol := pol
				chip := opsChipButton(pal, "bst-pol-"+pol.id, pol.label, p.bastion.cfgPolicy == pol.id)
				chip.OnClick(func() {
					p.bastion.cfgPolicy = pol.id
					p.bump()
				})
			}
		})

		if compact {
			ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(8)).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
					ui.Text("默认命令超时 (秒)").Style(style.FontSize(11), style.TextColor(pal.Muted))
					opsTextInput(pal, "bst-cfg-timeout", &p.bastion.cfgTimeoutBuf, "60").Style(style.Width(style.Percent(100)))
				})
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
					ui.Text("Fallback PuTTY 路径（可选）").Style(style.FontSize(11), style.TextColor(pal.Muted))
					opsTextInput(pal, "bst-cfg-putty", &p.bastion.cfgPuttyBuf, `C:\Program Files\PuTTY\putty.exe`).Style(style.Width(style.Percent(100)))
				})
			})
		} else {
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(220), style.Gap(4)).Children(func() {
					ui.Text("默认命令超时 (秒)").Style(style.FontSize(11), style.TextColor(pal.Muted))
					opsTextInput(pal, "bst-cfg-timeout", &p.bastion.cfgTimeoutBuf, "60").Style(style.Width(style.Percent(100)))
				})
				ui.Column().Style(style.Grow(2), style.MinWidth(260), style.Gap(4)).Children(func() {
					ui.Text("Fallback PuTTY 路径（可选）").Style(style.FontSize(11), style.TextColor(pal.Muted))
					opsTextInput(pal, "bst-cfg-putty", &p.bastion.cfgPuttyBuf, `C:\Program Files\PuTTY\putty.exe`).Style(style.Width(style.Percent(100)))
				})
			})
		}

		saveBtn := opsButton(pal, "bst-cfg-save", "check", "保存堡垒机配置", true, busy)
		saveBtn.OnClick(func() {
			timeoutSec, _ := strconv.Atoi(strings.TrimSpace(p.bastion.cfgTimeoutBuf))
			if timeoutSec <= 0 {
				timeoutSec = 60
			}
			p.saveBastionConfig(api.BastionConfig{
				Policy:            nonEmpty(p.bastion.cfgPolicy, "manual"),
				FallbackPuttyPath: strings.TrimSpace(p.bastion.cfgPuttyBuf),
				DefaultTimeoutSec: timeoutSec,
			})
		})
	})
}

func bastionDarkBtn(key, iconName, label string, danger bool) ui.Element {
	bg := style.Hex("#1E293B")
	fg := style.Hex("#E2E8F0")
	border := style.Hex("#334155")
	hoverAttr := style.Hover(style.Background(style.Hex("#334155")), style.BorderColor(style.Hex("#475569")))
	if danger {
		bg = style.RGBA(239, 68, 68, 0.16)
		fg = style.Hex("#F87171")
		border = style.RGBA(239, 68, 68, 0.45)
		hoverAttr = style.Hover(style.Background(style.RGBA(220, 38, 38, 0.34)), style.BorderColor(style.Hex("#DC2626")))
	}
	el := ui.Row().
		Key(key).
		Style(style.Height(25), style.Padding(0, 9), style.Gap(5), style.Align(style.Center), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Cursor(style.CursorPointer), style.NoShrink(true), hoverAttr).Label(label)
	el.Children(func() {
		if iconName != "" {
			opsIcon(iconName, 11.5, fg)
		}
		ui.Text(label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

func bastionRiskLabel(risk string) string {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case "high", "dangerous", "critical":
		return "高危变更"
	case "write", "medium":
		return "常规/写入"
	case "readonly", "low":
		return "只读诊断"
	default:
		return nonEmpty(risk, "常规")
	}
}

func condString(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
