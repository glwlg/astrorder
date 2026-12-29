package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

// SessionManager manages CDP sessions, tabs, and tab state locks.
type SessionManager struct {
	devToolsBase  string
	httpClient    *http.Client
	endpoints     *CDPEndpoints
	noAutoExec    bool
	launchBrowser func(int) error
	engineRunner  func(context.Context, engineRequest) (engineResult, error)

	sessionMu      sync.RWMutex
	targetMu       sync.Mutex               // protects ownership maps across different sessions
	persistMu      sync.Mutex               // serializes durable ownership writes (lock order: persistMu -> targetMu)
	store          TargetStore              // optional persistent store for surviving app restarts
	launchLock     chan struct{}            // serialize browser startup
	extensionLock  chan struct{}            // serialize shared extension setup
	sessionLocks   map[string]chan struct{} // serialize session operations
	pageLocks      map[string]chan struct{} // serialize session page ownership
	taskLocks      map[string]chan struct{} // serialize autonomous tasks per session
	sessionTargets map[string][]string      // sessionKey -> list of targetIDs
	sessionActive  map[string]string        // sessionKey -> active targetID
	adopting       map[string]string        // targetID -> sessionKey currently adopting
	adoptedTargets map[string]bool          // targetID -> true if adopted from user's unowned tab

	screenMu    sync.RWMutex
	screenshots map[string]*Snapshot // key -> snapshot (keys: sessionKey or sessionKey::targetID)
	logsMu      sync.RWMutex
	sessionLogs map[string][]LogEntry // sessionKey::targetID -> logs

	redactionMu          sync.RWMutex
	redactSwapMu         sync.Mutex
	redactor             *redactionRegistry
	redactionStore       *store.Store
	redactionPublisher   Publisher
	secretValuesProvider func() map[string]string
	cachedRedactionCfg   *RedactionConfig
}

// NewSessionManager creates a SessionManager.
func NewSessionManager(devToolsBase string, noAutoExec bool) *SessionManager {
	if devToolsBase == "" {
		devToolsBase = fmt.Sprintf("http://127.0.0.1:%d", defaultDevToolsPort)
	}
	devToolsBase = strings.TrimRight(devToolsBase, "/")
	httpClient := &http.Client{Timeout: 5 * time.Second}
	return &SessionManager{
		devToolsBase:   devToolsBase,
		httpClient:     httpClient,
		endpoints:      &CDPEndpoints{BaseURL: devToolsBase, HTTPClient: httpClient},
		noAutoExec:     noAutoExec,
		launchBrowser:  LaunchBrowserProcess,
		launchLock:     make(chan struct{}, 1),
		extensionLock:  make(chan struct{}, 1),
		sessionLocks:   make(map[string]chan struct{}),
		pageLocks:      make(map[string]chan struct{}),
		taskLocks:      make(map[string]chan struct{}),
		sessionTargets: make(map[string][]string),
		sessionActive:  make(map[string]string),
		adopting:       make(map[string]string),
		adoptedTargets: make(map[string]bool),
		screenshots:    make(map[string]*Snapshot),
		sessionLogs:    make(map[string][]LogEntry),
		redactor:       newRedactionRegistry(),
	}
}

// SetRedactionDeps configures persistence, event publishing, and Secret Vault linkage for browser redaction.
func (m *SessionManager) SetRedactionDeps(st *store.Store, pub Publisher, secretProvider func() map[string]string) {
	m.redactionMu.Lock()
	defer m.redactionMu.Unlock()
	m.redactionStore = st
	m.redactionPublisher = pub
	if secretProvider != nil {
		m.secretValuesProvider = secretProvider
	}
	m.cachedRedactionCfg = nil
}

// SetSecretValueProvider binds an optional callback returning unsealed vault values for local-only redaction.
func (m *SessionManager) SetSecretValueProvider(fn func() map[string]string) {
	m.redactionMu.Lock()
	defer m.redactionMu.Unlock()
	m.secretValuesProvider = fn
}

// GetRedactionConfig returns the active browser redaction configuration.
func (m *SessionManager) GetRedactionConfig(ctx context.Context) RedactionConfig {
	m.redactionMu.RLock()
	cached := m.cachedRedactionCfg
	st := m.redactionStore
	m.redactionMu.RUnlock()
	if cached != nil {
		return *cached
	}
	cfg := LoadRedactionConfig(ctx, st)
	m.redactionMu.Lock()
	m.cachedRedactionCfg = &cfg
	m.redactionMu.Unlock()
	return cfg
}

// SaveRedactionConfig validates, persists, and hot-reloads the browser redaction configuration.
func (m *SessionManager) SaveRedactionConfig(ctx context.Context, cfg RedactionConfig) (RedactionConfig, error) {
	m.redactionMu.RLock()
	st := m.redactionStore
	pub := m.redactionPublisher
	m.redactionMu.RUnlock()
	saved, err := SaveRedactionConfig(ctx, st, cfg)
	if err != nil {
		return RedactionConfig{}, err
	}
	m.redactionMu.Lock()
	m.cachedRedactionCfg = &saved
	m.redactionMu.Unlock()
	if pub != nil {
		_ = pub.Publish(ctx, "browser.redaction.config_updated", map[string]any{
			"enabled":     saved.Enabled,
			"scope":       saved.Scope,
			"render_mode": saved.RenderMode,
		})
	}
	return saved, nil
}

func (m *SessionManager) collectVaultSecrets() map[string]string {
	m.redactionMu.RLock()
	fn := m.secretValuesProvider
	m.redactionMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func (m *SessionManager) recordAndPublishRedaction(
	ctx context.Context,
	sessionKey string,
	channel string,
	kind string,
	pageURL string,
	pageTitle string,
	summary *RedactionSummary,
) {
	m.redactionMu.RLock()
	st := m.redactionStore
	pub := m.redactionPublisher
	m.redactionMu.RUnlock()
	if st == nil || summary == nil || !summary.Enabled {
		return
	}
	agentID := ""
	if parts := strings.SplitN(sessionKey, "::", 2); len(parts) >= 1 {
		agentID = strings.TrimSpace(parts[0])
	}
	ev := RedactionEventRecord{
		AgentID:      agentID,
		AgentName:    NormalizeAgentName(agentID),
		SessionKey:   sessionKey,
		Channel:      channel,
		Kind:         kind,
		URL:          pageURL,
		Domain:       ExtractDomain(pageURL),
		Title:        pageTitle,
		HitCount:     summary.Count,
		UniqueValues: summary.UniqueValues,
		Categories:   summary.Categories,
		Items:        summary.Items,
	}
	_ = RecordRedactionEvent(ctx, st, ev)
	if pub != nil {
		_ = pub.Publish(ctx, "browser.redaction.updated", map[string]any{
			"agent_id":    ev.AgentID,
			"agent_name":  ev.AgentName,
			"session_key": ev.SessionKey,
			"channel":     ev.Channel,
			"kind":        ev.Kind,
			"domain":      ev.Domain,
			"hit_count":   ev.HitCount,
		})
	}
}

func (m *SessionManager) getTaskLock(sessionKey string) chan struct{} {
	m.sessionMu.Lock()
	defer m.sessionMu.Unlock()
	lock := m.taskLocks[sessionKey]
	if lock == nil {
		lock = make(chan struct{}, 1)
		m.taskLocks[sessionKey] = lock
	}
	return lock
}

func (m *SessionManager) acquireLock(ctx context.Context, sessionKey string, page bool) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.sessionMu.Lock()
	locks := m.sessionLocks
	if page {
		locks = m.pageLocks
	}
	lock := locks[sessionKey]
	if lock == nil {
		lock = make(chan struct{}, 1)
		locks[sessionKey] = lock
	}
	m.sessionMu.Unlock()
	return acquireBrowserLock(ctx, lock)
}

func acquireBrowserLock(ctx context.Context, lock chan struct{}) (func(), error) {
	select {
	case lock <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-lock
			return nil, err
		}
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// EnsureBrowser checks if CDP is reachable, or launches the browser if allowed.
func (m *SessionManager) EnsureBrowser(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := m.endpoints.GetVersion(ctx)
	if err == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.noAutoExec {
		return fmt.Errorf("CDP 端口不可用，未允许自动启动: %w", err)
	}

	release, err := acquireBrowserLock(ctx, m.launchLock)
	if err != nil {
		return err
	}
	defer release()
	if _, err := m.endpoints.GetVersion(ctx); err == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Try launching
	u, parseErr := url.Parse(m.devToolsBase)
	port := defaultDevToolsPort
	if parseErr == nil && u.Port() != "" {
		if p, convErr := strconv.Atoi(u.Port()); convErr == nil {
			port = p
		}
	}
	if launchErr := m.launchBrowser(port); launchErr != nil {
		return fmt.Errorf("启动浏览器失败: %w", launchErr)
	}

	// Wait up to 15s for the newly launched browser's CDP endpoint to become ready.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
			_, err = m.endpoints.GetVersion(ctx)
			if err == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("Edge 已启动，但 CDP 端口(%d)在 15 秒内仍不可用；请确认没有残留的星序 Edge 后台进程占用配置目录", port)
}

// NewPage creates a new browser page using Target.createTarget on browser websocket.
func (m *SessionManager) newPage(ctx context.Context) (_ *PageTarget, resultErr error) {
	var ver *VersionInfo
	ver, err := m.endpoints.GetVersion(ctx)
	if err != nil {
		if ensureErr := m.EnsureBrowser(ctx); ensureErr != nil {
			return nil, ensureErr
		}
		ver, err = m.endpoints.GetVersion(ctx)
		if err != nil {
			return nil, fmt.Errorf("read cdp version: %w", err)
		}
	}

	if ver.WebSocketDebuggerURL == "" {
		return nil, errors.New("browser webSocketDebuggerUrl is missing")
	}

	browserConn, err := DialCDP(ctx, ver.WebSocketDebuggerURL)
	if err != nil {
		return nil, fmt.Errorf("connect browser cdp: %w", err)
	}
	defer browserConn.CloseNow()

	// Fixture-backed managers must never alter a real browser profile.
	if !m.noAutoExec {
		if err := m.ensureSessionExtension(ctx, browserConn, func(ctx context.Context) error {
			return m.enableExtensionDeveloperMode(ctx, browserConn)
		}); err != nil {
			return nil, err
		}
	}

	res, err := browserConn.Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank"})
	if err != nil {
		return nil, fmt.Errorf("Target.createTarget: %w", err)
	}

	var createResp struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(res, &createResp); err != nil || createResp.TargetID == "" {
		return nil, fmt.Errorf("invalid Target.createTarget response: %v", err)
	}
	defer func() {
		if resultErr != nil {
			if err := m.discardUnboundPage(ctx, createResp.TargetID); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("清理新建浏览器标签页失败: %w", err))
			}
		}
	}()

	_, _ = browserConn.Call(ctx, "Target.activateTarget", map[string]any{"targetId": createResp.TargetID})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pages, _ := m.endpoints.ListPages(ctx)
		for _, p := range pages {
			if p.ID == createResp.TargetID {
				return &p, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil, errors.New("Edge 已创建标签页，但未能连接")
}

func (m *SessionManager) discardUnboundPage(ctx context.Context, targetID string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	return m.endpoints.ClosePage(cleanup, targetID)
}

func (m *SessionManager) tagPage(ctx context.Context, page *PageTarget, sessionKey string) error {
	client, err := DialCDP(ctx, page.WebSocketDebuggerURL)
	if err != nil {
		return err
	}
	defer client.CloseNow()

	marker := SessionMarker(sessionKey)
	b, _ := json.Marshal(marker)
	_, err = client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    fmt.Sprintf("window.name=%s;window.dispatchEvent(new Event('astrorder:session-bound'));", string(b)),
		"returnByValue": true,
	})
	return err
}

// SessionPage resolves or creates the page target for sessionKey.
func (m *SessionManager) SessionPage(ctx context.Context, sessionKey string, reset bool, create bool, targetID string) (*PageTarget, bool, error) {
	release, err := m.acquireLock(ctx, sessionKey, true)
	if err != nil {
		return nil, false, err
	}
	defer release()
	if create {
		if err := m.EnsureBrowser(ctx); err != nil {
			return nil, false, err
		}
	}
	pages, err := m.sessionPages(ctx, sessionKey, targetID)
	if err != nil {
		return nil, false, err
	}

	m.targetMu.Lock()
	targets := m.sessionTargets[sessionKey]
	if targetID != "" && !ownsTarget(targets, targetID) {
		m.targetMu.Unlock()
		return nil, false, errors.New("指定的标签页不属于当前会话")
	}
	resolvedID := targetID
	if resolvedID == "" {
		resolvedID = m.sessionActive[sessionKey]
	}

	var existing *PageTarget
	for _, p := range pages {
		if p.ID == resolvedID {
			existing = &p
			break
		}
	}

	if existing != nil && !reset {
		activeChanged := m.sessionActive[sessionKey] != existing.ID
		m.sessionActive[sessionKey] = existing.ID
		m.targetMu.Unlock()
		if activeChanged {
			m.persistTargets()
		}
		return existing, false, nil
	}
	m.targetMu.Unlock()

	if existing != nil {
		if err := m.endpoints.ClosePage(ctx, existing.ID); err != nil {
			return nil, false, fmt.Errorf("关闭浏览器标签页失败: %w", err)
		}
		m.targetMu.Lock()
		var kept []string
		for _, tid := range m.sessionTargets[sessionKey] {
			if tid != existing.ID {
				kept = append(kept, tid)
			}
		}
		if len(kept) == 0 {
			delete(m.sessionTargets, sessionKey)
		} else {
			m.sessionTargets[sessionKey] = kept
		}
		if m.sessionActive[sessionKey] == existing.ID {
			delete(m.sessionActive, sessionKey)
		}
		delete(m.adoptedTargets, existing.ID)
		m.targetMu.Unlock()
		m.persistTargets()
		m.screenMu.Lock()
		delete(m.screenshots, sessionKey)
		delete(m.screenshots, sessionKey+"::"+existing.ID)
		m.screenMu.Unlock()
	}

	if !create {
		return nil, false, errors.New("该会话还没有浏览器标签页")
	}
	if targetID != "" && existing == nil {
		return nil, false, errors.New("指定的浏览器标签页已关闭")
	}

	page, err := m.newPage(ctx)
	if err != nil {
		return nil, false, err
	}

	if err := m.tagPage(ctx, page, sessionKey); err != nil {
		bindErr := fmt.Errorf("bind browser session: %w", err)
		if cleanupErr := m.discardUnboundPage(ctx, page.ID); cleanupErr != nil {
			bindErr = errors.Join(bindErr, fmt.Errorf("清理新建浏览器标签页失败: %w", cleanupErr))
		}
		return nil, false, bindErr
	}
	m.targetMu.Lock()
	for owner, owned := range m.sessionTargets {
		if owner != sessionKey && ownsTarget(owned, page.ID) {
			m.targetMu.Unlock()
			return nil, false, errors.New("浏览器标签页已属于其他会话")
		}
	}
	if !ownsTarget(m.sessionTargets[sessionKey], page.ID) {
		m.sessionTargets[sessionKey] = append(m.sessionTargets[sessionKey], page.ID)
	}
	m.sessionActive[sessionKey] = page.ID
	m.targetMu.Unlock()
	m.persistTargets()
	return page, true, nil
}

// ConnectPage connects a CDP client to a target and sets up log listeners.
func (m *SessionManager) ConnectPage(ctx context.Context, page *PageTarget, sessionKey string) (*CDPClient, error) {
	client, err := DialCDP(ctx, page.WebSocketDebuggerURL)
	if err != nil {
		return nil, err
	}

	logKey := sessionKey + "::" + page.ID
	client.SetEventHandler(func(method string, params json.RawMessage) {
		m.handleCDPEvent(logKey, method, params)
	})

	return client, nil
}

func (m *SessionManager) handleCDPEvent(logKey string, method string, params json.RawMessage) {
	now := float64(time.Now().UnixNano()) / 1e9
	var logType, text string

	switch method {
	case "Runtime.exceptionThrown":
		var p struct {
			ExceptionDetails struct {
				Text      string `json:"text"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		if json.Unmarshal(params, &p) == nil {
			text = p.ExceptionDetails.Exception.Description
			if text == "" {
				text = p.ExceptionDetails.Text
			}
			logType = "error"
		}
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Value       any    `json:"value"`
				Description string `json:"description"`
			} `json:"args"`
		}
		if json.Unmarshal(params, &p) == nil {
			var words []string
			for _, a := range p.Args {
				if a.Value != nil {
					words = append(words, fmt.Sprintf("%v", a.Value))
				} else if a.Description != "" {
					words = append(words, a.Description)
				}
			}
			text = strings.Join(words, " ")
			if p.Type == "error" || p.Type == "assert" {
				logType = "error"
			} else {
				logType = p.Type
			}
		}
	case "Log.entryAdded":
		var p struct {
			Entry struct {
				Level string `json:"level"`
				Text  string `json:"text"`
			} `json:"entry"`
		}
		if json.Unmarshal(params, &p) == nil {
			text = p.Entry.Text
			if p.Entry.Level == "error" {
				logType = "error"
			} else {
				logType = p.Entry.Level
			}
		}
	case "Network.loadingFailed":
		var p struct {
			Type      string `json:"type"`
			ErrorText string `json:"errorText"`
		}
		if json.Unmarshal(params, &p) == nil {
			resourceType := p.Type
			if resourceType == "" {
				resourceType = "Resource"
			}
			errText := p.ErrorText
			if errText == "" {
				errText = "failed"
			}
			text = fmt.Sprintf("%s 加载失败: %s", resourceType, errText)
			logType = "network_error"
		}
	case "Network.responseReceived":
		var p struct {
			Response struct {
				Status int    `json:"status"`
				URL    string `json:"url"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &p) == nil {
			if p.Response.Status >= 400 {
				text = fmt.Sprintf("HTTP %d: %s", p.Response.Status, p.Response.URL)
				logType = "network_error"
			}
		}
	}

	if text != "" {
		if len(text) > 1000 {
			text = text[:1000]
		}
		m.logsMu.Lock()
		logs := m.sessionLogs[logKey]
		logs = append(logs, LogEntry{
			Type: logType,
			Text: text,
			Time: now,
		})
		if len(logs) > 100 {
			logs = logs[len(logs)-100:]
		}
		m.sessionLogs[logKey] = logs
		m.logsMu.Unlock()
	}
}

// ListTabs returns Tab info for a sessionKey.
func (m *SessionManager) ListTabs(ctx context.Context, sessionKey string) (TabsInfo, error) {
	release, err := m.acquireLock(ctx, sessionKey, true)
	if err != nil {
		return TabsInfo{}, err
	}
	defer release()
	pages, err := m.sessionPages(ctx, sessionKey, "")
	if err != nil {
		return TabsInfo{}, err
	}

	m.targetMu.Lock()
	defer m.targetMu.Unlock()
	targets := m.sessionTargets[sessionKey]
	activeID := m.sessionActive[sessionKey]
	pageMap := make(map[string]PageTarget)
	for _, p := range pages {
		pageMap[p.ID] = p
	}

	var tabs []Tab
	for _, tid := range targets {
		if p, ok := pageMap[tid]; ok {
			title := p.Title
			if title == "" {
				title = "新标签页"
			}
			urlStr := p.URL
			if urlStr == "" {
				urlStr = "about:blank"
			}
			tabs = append(tabs, Tab{
				ID:      tid,
				Title:   title,
				URL:     urlStr,
				Active:  tid == activeID,
				Adopted: m.adoptedTargets[tid],
			})
		}
	}

	return TabsInfo{
		SessionKey:     sessionKey,
		ActiveTargetID: activeID,
		Tabs:           tabs,
	}, nil
}

// RememberScreenshot stores screenshot snapshot and associates tabs info.
func (m *SessionManager) RememberScreenshot(ctx context.Context, sessionKey string, data string, pageURL string, pageTitle string, targetID string) (*Snapshot, error) {
	tabsInfo, err := m.ListTabs(ctx, sessionKey)
	if err != nil {
		return nil, err
	}
	tid := targetID
	if tid == "" {
		tid = tabsInfo.ActiveTargetID
	}

	m.logsMu.RLock()
	logs := m.sessionLogs[sessionKey+"::"+tid]
	errCount := 0
	for _, l := range logs {
		if l.Type == "error" || l.Type == "network_error" {
			errCount++
		}
	}
	m.logsMu.RUnlock()

	now := time.Now()
	snapshot := &Snapshot{
		URL:            pageURL,
		Title:          pageTitle,
		Screenshot:     data,
		MimeType:       "image/jpeg",
		Revision:       now.UnixNano(),
		CapturedAt:     float64(now.UnixNano()) / 1e9,
		SessionKey:     sessionKey,
		TargetID:       tid,
		ActiveTargetID: tabsInfo.ActiveTargetID,
		Tabs:           tabsInfo.Tabs,
		ErrorCount:     errCount,
	}

	m.screenMu.Lock()
	m.screenshots[sessionKey] = snapshot
	if tid != "" {
		m.screenshots[sessionKey+"::"+tid] = snapshot
	}
	m.screenMu.Unlock()

	return snapshot, nil
}

// LatestScreenshot returns cached snapshot if available.
func (m *SessionManager) LatestScreenshot(ctx context.Context, sessionKey string, targetID string) (*Snapshot, error) {
	m.screenMu.RLock()
	key := sessionKey
	if targetID != "" {
		key = sessionKey + "::" + targetID
	}
	snap := m.screenshots[key]
	m.screenMu.RUnlock()

	if snap == nil {
		return nil, nil
	}

	// Update tabs dynamically
	tabsInfo, err := m.ListTabs(ctx, sessionKey)
	if err != nil {
		return nil, err
	}
	res := *snap
	res.Tabs = tabsInfo.Tabs
	res.ActiveTargetID = tabsInfo.ActiveTargetID
	return &res, nil
}

// CloseSession closes all browser tabs for the session.
func (m *SessionManager) CloseSession(ctx context.Context, sessionKey string) error {
	releaseSession, err := m.acquireLock(ctx, sessionKey, false)
	if err != nil {
		return err
	}
	defer releaseSession()
	releasePage, err := m.acquireLock(ctx, sessionKey, true)
	if err != nil {
		return err
	}
	defer releasePage()
	pages, err := m.sessionPages(ctx, sessionKey, "")
	if err != nil {
		return err
	}
	pageByID := make(map[string]PageTarget, len(pages))
	for _, p := range pages {
		pageByID[p.ID] = p
	}

	m.targetMu.Lock()
	targets := append([]string(nil), m.sessionTargets[sessionKey]...)
	adopted := make(map[string]bool, len(targets))
	for _, tid := range targets {
		if m.adoptedTargets[tid] {
			adopted[tid] = true
		}
	}
	m.targetMu.Unlock()
	for _, tid := range targets {
		if adopted[tid] {
			if p, ok := pageByID[tid]; ok {
				m.untagPageBestEffort(ctx, &p)
			}
			continue
		}
		if err := m.endpoints.ClosePage(ctx, tid); err != nil {
			return fmt.Errorf("关闭浏览器标签页失败: %w", err)
		}
	}
	m.targetMu.Lock()
	delete(m.sessionTargets, sessionKey)
	delete(m.sessionActive, sessionKey)
	for _, tid := range targets {
		delete(m.adoptedTargets, tid)
	}
	m.targetMu.Unlock()
	m.persistTargets()
	m.screenMu.Lock()
	delete(m.screenshots, sessionKey)
	for _, tid := range targets {
		delete(m.screenshots, sessionKey+"::"+tid)
	}
	m.screenMu.Unlock()
	return nil
}

// SelectTab selects a tab for the session and activates it in CDP.
func (m *SessionManager) SelectTab(ctx context.Context, sessionKey string, targetID string) (*Snapshot, error) {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return nil, errors.New("target_id is required")
	}
	if err := m.EnsureBrowser(ctx); err != nil {
		return nil, err
	}
	releaseSession, err := m.acquireLock(ctx, sessionKey, false)
	if err != nil {
		return nil, err
	}
	defer releaseSession()
	if err := func() error {
		releasePage, err := m.acquireLock(ctx, sessionKey, true)
		if err != nil {
			return err
		}
		defer releasePage()
		if _, err := m.sessionPages(ctx, sessionKey, targetID); err != nil {
			return err
		}
		m.targetMu.Lock()
		if !ownsTarget(m.sessionTargets[sessionKey], targetID) {
			m.targetMu.Unlock()
			return errors.New("指定的标签页不属于当前会话")
		}
		m.targetMu.Unlock()
		ver, err := m.endpoints.GetVersion(ctx)
		if err != nil {
			return err
		}
		if ver.WebSocketDebuggerURL == "" {
			return errors.New("browser webSocketDebuggerUrl is missing")
		}
		client, err := DialCDP(ctx, ver.WebSocketDebuggerURL)
		if err != nil {
			return err
		}
		_, err = client.Call(ctx, "Target.activateTarget", map[string]any{"targetId": targetID})
		_ = client.CloseNow()
		if err != nil {
			return err
		}
		m.targetMu.Lock()
		m.sessionActive[sessionKey] = targetID
		m.targetMu.Unlock()
		m.persistTargets()
		return nil
	}(); err != nil {
		return nil, err
	}

	return m.CaptureScreenshot(ctx, sessionKey, false, targetID)
}

// NewTab creates a new tab in the session.
func (m *SessionManager) NewTab(ctx context.Context, sessionKey string, urlStr string) (*Snapshot, error) {
	page, err := func() (*PageTarget, error) {
		releaseSession, err := m.acquireLock(ctx, sessionKey, false)
		if err != nil {
			return nil, err
		}
		defer releaseSession()
		releasePage, err := m.acquireLock(ctx, sessionKey, true)
		if err != nil {
			return nil, err
		}
		defer releasePage()
		if err := m.EnsureBrowser(ctx); err != nil {
			return nil, err
		}
		if _, err := m.sessionPages(ctx, sessionKey, ""); err != nil {
			return nil, err
		}
		page, err := m.newPage(ctx)
		if err != nil {
			return nil, err
		}
		if err := m.tagPage(ctx, page, sessionKey); err != nil {
			bindErr := fmt.Errorf("bind browser session: %w", err)
			if cleanupErr := m.discardUnboundPage(ctx, page.ID); cleanupErr != nil {
				bindErr = errors.Join(bindErr, fmt.Errorf("清理新建浏览器标签页失败: %w", cleanupErr))
			}
			return nil, bindErr
		}
		m.targetMu.Lock()
		for owner, targets := range m.sessionTargets {
			if owner != sessionKey && ownsTarget(targets, page.ID) {
				m.targetMu.Unlock()
				return nil, errors.New("浏览器标签页已属于其他会话")
			}
		}
		if !ownsTarget(m.sessionTargets[sessionKey], page.ID) {
			m.sessionTargets[sessionKey] = append(m.sessionTargets[sessionKey], page.ID)
		}
		m.sessionActive[sessionKey] = page.ID
		m.targetMu.Unlock()
		m.persistTargets()
		return page, nil
	}()
	if err != nil {
		return nil, err
	}
	if urlStr != "" && urlStr != "about:blank" {
		return m.Navigate(ctx, sessionKey, urlStr, page.ID)
	}
	return m.CaptureScreenshot(ctx, sessionKey, false, page.ID)
}

// CloseTab closes a specific tab and updates active target.
func (m *SessionManager) CloseTab(ctx context.Context, sessionKey string, targetID string) (*Snapshot, error) {
	releaseSession, err := m.acquireLock(ctx, sessionKey, false)
	if err != nil {
		return nil, err
	}
	defer releaseSession()
	nextActive, err := func() (string, error) {
		releasePage, err := m.acquireLock(ctx, sessionKey, true)
		if err != nil {
			return "", err
		}
		defer releasePage()
		if _, err := m.sessionPages(ctx, sessionKey, targetID); err != nil {
			return "", err
		}
		m.targetMu.Lock()
		if !ownsTarget(m.sessionTargets[sessionKey], targetID) {
			m.targetMu.Unlock()
			return "", errors.New("指定的标签页不属于当前会话")
		}
		m.targetMu.Unlock()
		if err := m.endpoints.ClosePage(ctx, targetID); err != nil {
			return "", fmt.Errorf("关闭浏览器标签页失败: %w", err)
		}
		m.targetMu.Lock()
		var remaining []string
		for _, tid := range m.sessionTargets[sessionKey] {
			if tid != targetID {
				remaining = append(remaining, tid)
			}
		}
		if len(remaining) == 0 {
			delete(m.sessionTargets, sessionKey)
		} else {
			m.sessionTargets[sessionKey] = remaining
		}
		delete(m.adoptedTargets, targetID)
		if m.sessionActive[sessionKey] == targetID {
			if len(remaining) > 0 {
				m.sessionActive[sessionKey] = remaining[len(remaining)-1]
			} else {
				delete(m.sessionActive, sessionKey)
			}
		}
		next := m.sessionActive[sessionKey]
		m.targetMu.Unlock()
		m.persistTargets()
		return next, nil
	}()
	if err != nil {
		return nil, err
	}

	m.screenMu.Lock()
	delete(m.screenshots, sessionKey+"::"+targetID)
	m.screenMu.Unlock()

	if nextActive != "" {
		return m.CaptureScreenshot(ctx, sessionKey, false, nextActive)
	}

	m.screenMu.Lock()
	delete(m.screenshots, sessionKey)
	m.screenMu.Unlock()

	return &Snapshot{
		URL:            "",
		Title:          "",
		Screenshot:     "",
		MimeType:       "image/jpeg",
		Revision:       time.Now().UnixNano(),
		CapturedAt:     float64(time.Now().UnixNano()) / 1e9,
		SessionKey:     sessionKey,
		TargetID:       "",
		ActiveTargetID: "",
		Tabs:           []Tab{},
	}, nil
}

// CaptureScreenshot captures screenshot for a session tab.
func (m *SessionManager) CaptureScreenshot(ctx context.Context, sessionKey string, requireOwner bool, targetID string) (*Snapshot, error) {
	page, _, err := m.SessionPage(ctx, sessionKey, false, !requireOwner, targetID)
	if err != nil {
		return nil, err
	}

	client, err := m.ConnectPage(ctx, page, sessionKey)
	if err != nil {
		return nil, err
	}
	defer client.CloseNow()

	shotRes, err := client.Call(ctx, "Page.captureScreenshot", map[string]any{
		"format":  "jpeg",
		"quality": 80,
	})
	if err != nil {
		return nil, err
	}

	var shotData struct {
		Data string `json:"data"`
	}
	_ = json.Unmarshal(shotRes, &shotData)

	evalRes, _ := client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    "({url:location.href,title:document.title})",
		"returnByValue": true,
	})
	var evalData struct {
		Result struct {
			Value struct {
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(evalRes, &evalData)

	pURL := evalData.Result.Value.URL
	pTitle := evalData.Result.Value.Title
	if pURL == "" {
		pURL = page.URL
	}
	if pTitle == "" {
		pTitle = page.Title
	}

	return m.RememberScreenshot(ctx, sessionKey, shotData.Data, pURL, pTitle, page.ID)
}

// CaptureRedactedScreenshot captures a tab screenshot for model/Agent consumption, running
// read-only DOM/Range sensitive-region scanning and pure-Go text-replacement rendering locally.
// When scope == "model_only" (default), the user's mirror cache keeps the unredacted image
// while the returned snapshot contains crisp [REDACTED:...] text replacements and an Agent notice.
func (m *SessionManager) CaptureRedactedScreenshot(ctx context.Context, sessionKey string, requireOwner bool, targetID string, channel string) (*Snapshot, error) {
	page, _, err := m.SessionPage(ctx, sessionKey, false, !requireOwner, targetID)
	if err != nil {
		return nil, err
	}

	client, err := m.ConnectPage(ctx, page, sessionKey)
	if err != nil {
		return nil, err
	}
	defer client.CloseNow()

	shotRes, err := client.Call(ctx, "Page.captureScreenshot", map[string]any{
		"format":  "jpeg",
		"quality": 80,
	})
	if err != nil {
		return nil, err
	}

	var shotData struct {
		Data string `json:"data"`
	}
	_ = json.Unmarshal(shotRes, &shotData)

	evalRes, _ := client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    "({url:location.href,title:document.title})",
		"returnByValue": true,
	})
	var evalData struct {
		Result struct {
			Value struct {
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(evalRes, &evalData)

	pURL := evalData.Result.Value.URL
	pTitle := evalData.Result.Value.Title
	if pURL == "" {
		pURL = page.URL
	}
	if pTitle == "" {
		pTitle = page.Title
	}

	// Keep crisp raw snapshot in mirror cache for the local user (unless global scope == "all")
	mirrorSnap, err := m.RememberScreenshot(ctx, sessionKey, shotData.Data, pURL, pTitle, page.ID)
	if err != nil {
		return nil, err
	}
	outSnap := *mirrorSnap

	cfg := m.GetRedactionConfig(ctx)
	if !cfg.Enabled {
		return &outSnap, nil
	}

	vaultSecrets := m.collectVaultSecrets()
	scanRes, fullPage, disabled, _ := ScanPageRedactionRects(ctx, client, pURL, cfg, vaultSecrets)
	if disabled {
		return &outSnap, nil
	}

	var (
		redB64  string
		redMime string
		summary *RedactionSummary
		rErr    error
	)

	// Default "inline" mode: atomic transient DOM text-node swap -> native Chrome capture -> instant restore.
	// Zero added styles, exact character count, exact original font/color/layout, zero title obstruction.
	if cfg.RenderMode == "inline" && !fullPage && scanRes != nil && len(scanRes.Matches) > 0 {
		pairs, selectors, inlineSummary := BuildInlineRedactionPlan(m.redactor, sessionKey, pURL, cfg, scanRes)
		if len(pairs) == 0 && len(selectors) == 0 {
			// Only browser-already-masked password fields matched; keep crisp visual without adding boxy overlays.
			redB64 = outSnap.Screenshot
			redMime = outSnap.MimeType
			summary = inlineSummary
		} else {
			inlineB64, inlineMime, inlineOK := m.captureWithInPlaceDOMRedaction(ctx, client, cfg, pairs, selectors, inlineSummary)
			if inlineOK {
				redB64 = inlineB64
				redMime = inlineMime
				summary = inlineSummary
			} else {
				// Safe fallback to pixel rendering if transient DOM swap could not execute
				redB64, redMime, summary, rErr = ApplyScreenshotRedaction(
					m.redactor, sessionKey, outSnap.Screenshot, outSnap.MimeType, pURL, cfg, scanRes, fullPage,
				)
			}
		}
	} else {
		redB64, redMime, summary, rErr = ApplyScreenshotRedaction(
			m.redactor, sessionKey, outSnap.Screenshot, outSnap.MimeType, pURL, cfg, scanRes, fullPage,
		)
	}

	if rErr == nil && summary != nil {
		outSnap.Screenshot = redB64
		outSnap.MimeType = redMime
		outSnap.Redaction = summary
		if summary.Redacted && outSnap.Title != "" {
			outSnap.Title = RedactText(m.redactor, sessionKey, outSnap.Title, cfg, vaultSecrets, nil)
		}
		if cfg.Scope == "all" && summary.Redacted {
			_, _ = m.RememberScreenshot(ctx, sessionKey, redB64, pURL, outSnap.Title, page.ID)
		}
		if channel == "" {
			channel = "browser.screenshot"
		}
		m.recordAndPublishRedaction(ctx, sessionKey, channel, "screenshot", pURL, pTitle, summary)
	}
	return &outSnap, nil
}

func (m *SessionManager) captureWithInPlaceDOMRedaction(
	ctx context.Context,
	client *CDPClient,
	cfg RedactionConfig,
	pairs []inlineReplacementPair,
	selectors []string,
	summary *RedactionSummary,
) (string, string, bool) {
	m.redactSwapMu.Lock()
	defer m.redactSwapMu.Unlock()

	applyRes, err := ApplyInPlaceDOMRedaction(ctx, client, pairs, selectors)
	if err != nil {
		return "", "", false
	}
	defer RestoreInPlaceDOMRedaction(client)

	if applyRes.SwappedCount == 0 && len(applyRes.FallbackBoxes) == 0 {
		return "", "", false
	}

	shotRes, shotErr := client.Call(ctx, "Page.captureScreenshot", map[string]any{
		"format":  "jpeg",
		"quality": 80,
	})
	if shotErr != nil {
		return "", "", false
	}
	var shotData struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(shotRes, &shotData); err != nil || strings.TrimSpace(shotData.Data) == "" {
		return "", "", false
	}

	outB64 := shotData.Data
	outMime := "image/jpeg"

	// Only run pixel pass if there are non-text CSS selector boxes (e.g. <img>/<canvas>) or user explicitly opted into banner.
	if len(applyRes.FallbackBoxes) > 0 || (cfg.ShowBanner && summary != nil && summary.Count > 0) {
		scaleX := applyRes.DPR
		scaleY := applyRes.DPR
		if scaleX <= 0 {
			scaleX, scaleY = 1, 1
		}
		if applyRes.VW > 0 && applyRes.VH > 0 {
			if rawImg, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(outB64)); dErr == nil && len(rawImg) > 0 {
				if cfgImg, _, cErr := image.DecodeConfig(bytes.NewReader(rawImg)); cErr == nil && cfgImg.Width > 0 && cfgImg.Height > 0 {
					rx := float64(cfgImg.Width) / applyRes.VW
					ry := float64(cfgImg.Height) / applyRes.VH
					if rx > 0.25 && rx < 5.0 && ry > 0.25 && ry < 5.0 {
						scaleX, scaleY = rx, ry
					}
				}
			}
		}
		boxes := make([]RedactionBox, 0, len(applyRes.FallbackBoxes))
		for _, fb := range applyRes.FallbackBoxes {
			boxes = append(boxes, RedactionBox{
				X:             int(math.Round(fb.X * scaleX)),
				Y:             int(math.Round(fb.Y * scaleY)),
				W:             maxInt(4, int(math.Round(fb.W*scaleX))),
				H:             maxInt(4, int(math.Round(fb.H*scaleY))),
				Placeholder:   "[REDACTED:FIELD]",
				CompactLabel:  "[R:FLD]",
				CategoryGroup: "selector",
			})
		}
		samplePH := ""
		totalHits := 0
		if summary != nil {
			totalHits = summary.Count
			if len(summary.Placeholders) > 0 {
				samplePH = summary.Placeholders[0]
			}
		}
		if rendered, renderedMime, rErr := RenderRedactedScreenshot(outB64, outMime, boxes, "mask", cfg.ShowBanner, "", totalHits, samplePH); rErr == nil {
			outB64 = rendered
			outMime = renderedMime
		}
	}
	return outB64, outMime, true
}

// Navigate navigates a session tab to a URL. When targetID is empty, it prefers
// an already-owned tab on the same origin or adopts a matching unowned tab
// before creating a new tab.
func (m *SessionManager) Navigate(ctx context.Context, sessionKey string, urlStr string, targetID string) (*Snapshot, error) {
	return m.NavigateWithOptions(ctx, sessionKey, urlStr, targetID, NavigateOptions{AllowAdopt: targetID == ""})
}

// NavigateWithOptions navigates a session tab to a URL with explicit adoption control.
func (m *SessionManager) NavigateWithOptions(ctx context.Context, sessionKey string, urlStr string, targetID string, opts NavigateOptions) (*Snapshot, error) {
	parsed, err := url.Parse(urlStr)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("url 必须是完整的 http 或 https 地址")
	}

	release, err := m.acquireLock(ctx, sessionKey, false)
	if err != nil {
		return nil, err
	}
	defer release()

	var page *PageTarget
	var justAdopted bool
	var isAdoptedTab bool
	if targetID != "" {
		page, _, err = m.SessionPage(ctx, sessionKey, false, true, targetID)
		if err != nil {
			return nil, err
		}
	} else {
		page, justAdopted, isAdoptedTab, err = m.resolveNavigatePage(ctx, sessionKey, urlStr, opts.AllowAdopt)
		if err != nil {
			return nil, err
		}
	}

	client, err := m.ConnectPage(ctx, page, sessionKey)
	if err != nil {
		return nil, err
	}
	defer client.CloseNow()

	pageURL := urlStr
	pageTitle := ""
	skippedNav := false

	// Avoid reloading a newly adopted (or unpinned adopted) tab that is already
	// on the target URL or on a post-login page under the requested origin root.
	if justAdopted || (isAdoptedTab && targetID == "") {
		liveURL := page.URL
		liveTitle := page.Title
		if res, evalErr := client.Call(ctx, "Runtime.evaluate", map[string]any{
			"expression":    "({url:location.href,title:document.title})",
			"returnByValue": true,
		}); evalErr == nil {
			var state struct {
				Result struct {
					Value struct {
						URL   string `json:"url"`
						Title string `json:"title"`
					} `json:"value"`
				} `json:"result"`
			}
			if json.Unmarshal(res, &state) == nil {
				if isAdoptableURL(state.Result.Value.URL) {
					liveURL = state.Result.Value.URL
				}
				if state.Result.Value.Title != "" {
					liveTitle = state.Result.Value.Title
				}
			}
		}
		if shouldSkipNavigation(liveURL, urlStr) {
			skippedNav = true
			pageURL = liveURL
			pageTitle = liveTitle
		}
	}

	if !skippedNav {
		if _, err := client.Call(ctx, "Page.navigate", map[string]any{"url": urlStr}); err != nil {
			return nil, err
		}

		// Poll readyState complete up to 15s
		deadline := time.Now().Add(15 * time.Second)

		for time.Now().Before(deadline) {
			res, err := client.Call(ctx, "Runtime.evaluate", map[string]any{
				"expression":    "({ready:document.readyState,url:location.href,title:document.title})",
				"returnByValue": true,
			})
			if err == nil {
				var state struct {
					Result struct {
						Value struct {
							Ready string `json:"ready"`
							URL   string `json:"url"`
							Title string `json:"title"`
						} `json:"value"`
					} `json:"result"`
				}
				if json.Unmarshal(res, &state) == nil {
					val := state.Result.Value
					if val.URL != "" {
						pageURL = val.URL
					}
					if val.Title != "" {
						pageTitle = val.Title
					}
					if val.Ready == "complete" {
						break
					}
				}
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}

	// Re-tag window.name
	marker := SessionMarker(sessionKey)
	b, _ := json.Marshal(marker)
	_, _ = client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression": fmt.Sprintf("window.name=%s;window.dispatchEvent(new Event('astrorder:session-bound'));", string(b)),
	})

	shotRes, err := client.Call(ctx, "Page.captureScreenshot", map[string]any{
		"format":  "jpeg",
		"quality": 80,
	})
	if err != nil {
		return nil, err
	}
	var shotData struct {
		Data string `json:"data"`
	}
	_ = json.Unmarshal(shotRes, &shotData)

	snap, err := m.RememberScreenshot(ctx, sessionKey, shotData.Data, pageURL, pageTitle, page.ID)
	if err != nil {
		return nil, err
	}
	res := *snap
	res.Adopted = justAdopted
	res.SkippedNavigation = skippedNav
	return &res, nil
}

// Interact performs mouse/keyboard/navigation actions on a session tab.
func (m *SessionManager) Interact(ctx context.Context, sessionKey string, action string, targetID string, x, y, ratioX, ratioY, deltaY *float64, text *string) (*Snapshot, error) {
	release, err := m.acquireLock(ctx, sessionKey, false)
	if err != nil {
		return nil, err
	}
	defer release()

	page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
	if err != nil {
		return nil, err
	}

	client, err := m.ConnectPage(ctx, page, sessionKey)
	if err != nil {
		return nil, err
	}
	defer client.CloseNow()

	_, _ = client.Call(ctx, "Runtime.enable", nil)
	_, _ = client.Call(ctx, "Log.enable", nil)

	// Determine viewport
	vw, vh := 1120.0, 780.0
	vpRes, err := client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    "({width: window.innerWidth, height: window.innerHeight})",
		"returnByValue": true,
	})
	if err == nil {
		var vp struct {
			Result struct {
				Value struct {
					Width  float64 `json:"width"`
					Height float64 `json:"height"`
				} `json:"value"`
			} `json:"result"`
		}
		if json.Unmarshal(vpRes, &vp) == nil {
			if vp.Result.Value.Width > 0 {
				vw = vp.Result.Value.Width
			}
			if vp.Result.Value.Height > 0 {
				vh = vp.Result.Value.Height
			}
		}
	}

	var px, py float64
	if ratioX != nil && ratioY != nil {
		px = math.Round(*ratioX * vw)
		py = math.Round(*ratioY * vh)
	} else {
		if x != nil {
			px = math.Round(*x)
		}
		if y != nil {
			py = math.Round(*y)
		}
	}

	switch action {
	case "click":
		_, _ = client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": px, "y": py})
		_, _ = client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": px, "y": py, "button": "left", "clickCount": 1})
		_, _ = client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": px, "y": py, "button": "left", "clickCount": 1})
		time.Sleep(400 * time.Millisecond)
	case "wheel":
		dy := 100.0
		if deltaY != nil {
			dy = *deltaY
		}
		_, _ = client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": px, "y": py, "deltaX": 0, "deltaY": dy})
		time.Sleep(150 * time.Millisecond)
	case "text":
		t := ""
		if text != nil {
			t = *text
		}
		_, _ = client.Call(ctx, "Input.insertText", map[string]any{"text": t})
		time.Sleep(100 * time.Millisecond)
	case "back":
		_, _ = client.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "window.history.back()"})
		time.Sleep(500 * time.Millisecond)
	case "forward":
		_, _ = client.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "window.history.forward()"})
		time.Sleep(500 * time.Millisecond)
	default:
		return nil, fmt.Errorf("未知交互动作：%s", action)
	}

	evalRes, _ := client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    "({url:location.href,title:document.title})",
		"returnByValue": true,
	})
	var evalData struct {
		Result struct {
			Value struct {
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(evalRes, &evalData)
	pURL := evalData.Result.Value.URL
	pTitle := evalData.Result.Value.Title
	if pURL == "" {
		pURL = page.URL
	}
	if pTitle == "" {
		pTitle = page.Title
	}

	shotRes, err := client.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 80})
	if err != nil {
		return nil, err
	}
	var shotData struct {
		Data string `json:"data"`
	}
	_ = json.Unmarshal(shotRes, &shotData)

	return m.RememberScreenshot(ctx, sessionKey, shotData.Data, pURL, pTitle, page.ID)
}

// ExtractPageContent extracts document title, URL, and body text.
func (m *SessionManager) ExtractPageContent(ctx context.Context, sessionKey string, targetID string) (*PageContent, error) {
	return m.ExtractPageContentForChannel(ctx, sessionKey, targetID, "")
}

// ExtractPageContentForChannel extracts page content and applies local text redaction when enabled.
func (m *SessionManager) ExtractPageContentForChannel(ctx context.Context, sessionKey string, targetID string, channel string) (*PageContent, error) {
	page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
	if err != nil {
		return nil, err
	}

	client, err := m.ConnectPage(ctx, page, sessionKey)
	if err != nil {
		return nil, err
	}
	defer client.CloseNow()

	expr := `(() => {
		const title = document.title || '';
		const url = location.href;
		const text = (document.body ? document.body.innerText : '').slice(0, 5000);
		return { title, url, text };
	})()`

	res, err := client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	})
	if err != nil {
		return nil, err
	}

	var data struct {
		Result struct {
			Value struct {
				Title string `json:"title"`
				URL   string `json:"url"`
				Text  string `json:"text"`
			} `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(res, &data)

	title := data.Result.Value.Title
	if title == "" {
		title = page.Title
	}
	pageURL := data.Result.Value.URL
	if pageURL == "" {
		pageURL = page.URL
	}
	text := data.Result.Value.Text
	var summary *RedactionSummary

	cfg := m.GetRedactionConfig(ctx)
	if cfg.Enabled && !isSiteRedactionDisabled(pageURL, cfg) {
		acc := make(map[string]*RedactedHitItem)
		vaultSecrets := m.collectVaultSecrets()
		rawTitle := title
		title = RedactText(m.redactor, sessionKey, title, cfg, vaultSecrets, acc)
		text = RedactText(m.redactor, sessionKey, text, cfg, vaultSecrets, acc)
		summary = buildRedactionSummary(true, acc, "页面正文")
		if channel != "" {
			m.recordAndPublishRedaction(ctx, sessionKey, channel, "page_content", pageURL, rawTitle, summary)
		}
		if !summary.Redacted {
			summary = nil
		}
	}

	return &PageContent{
		Title:      title,
		URL:        pageURL,
		Text:       text,
		SessionKey: sessionKey,
		TargetID:   page.ID,
		Redaction:  summary,
	}, nil
}

// Diagnostics returns diagnostics logs for a session tab.
func (m *SessionManager) Diagnostics(ctx context.Context, sessionKey string, targetID string) (*Diagnostics, error) {
	tid := targetID
	m.targetMu.Lock()
	if tid == "" {
		tid = m.sessionActive[sessionKey]
	}
	if tid != "" && !ownsTarget(m.sessionTargets[sessionKey], tid) {
		m.targetMu.Unlock()
		return nil, errors.New("指定的标签页不属于当前会话")
	}
	m.targetMu.Unlock()

	m.logsMu.RLock()
	logs := m.sessionLogs[sessionKey+"::"+tid]
	copied := make([]LogEntry, len(logs))
	copy(copied, logs)
	m.logsMu.RUnlock()

	return &Diagnostics{
		SessionKey: sessionKey,
		TargetID:   tid,
		Logs:       copied,
	}, nil
}

// CallCDP calls a CDP method on the session tab, checking allowed domains.
func (m *SessionManager) CallCDP(ctx context.Context, sessionKey string, method string, params map[string]any, targetID string) (map[string]any, error) {
	parts := strings.SplitN(method, ".", 2)
	if len(parts) != 2 || !allowedCDPDomains[parts[0]] {
		return nil, fmt.Errorf("不允许调用 CDP 方法：%s", method)
	}

	page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
	if err != nil {
		return nil, err
	}

	client, err := m.ConnectPage(ctx, page, sessionKey)
	if err != nil {
		return nil, err
	}
	defer client.CloseNow()

	res, err := client.Call(ctx, method, params)
	if err != nil {
		return nil, err
	}

	var rawResult any
	_ = json.Unmarshal(res, &rawResult)

	return map[string]any{
		"session_key": sessionKey,
		"target_id":   page.ID,
		"method":      method,
		"result":      rawResult,
	}, nil
}
