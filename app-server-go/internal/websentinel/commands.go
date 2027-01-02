package websentinel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxCommandQueueLen   = 32
	maxPollWaitSeconds   = 30
	defaultCommandWait   = 60 * time.Second
	defaultActionTimeout = 55 * time.Second
	extensionOnlineGrace = 45 * time.Second
)

var errCommandTimeout = errors.New("等待浏览器插件执行超时（请确认已打开 Chrome/Edge 且星序网页哨兵已配对在线）")

// BrowserTabSummary describes an open browser tab reported by the connected Chrome extension.
type BrowserTabSummary struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

// RemoteCommand is a browser automation / scraping command dispatched by an Astrorder Agent
// and executed by the connected Chrome extension via the bridge poll channel.
type RemoteCommand struct {
	ID        string         `json:"id"`
	Action    string         `json:"action"` // list_tabs | sniff_page | run_scrape | execute_action
	Payload   map[string]any `json:"payload,omitempty"`
	CreatedAt string         `json:"created_at"`
	ExpiresAt string         `json:"expires_at,omitempty"`
}

// RemoteActionRequest describes a remote webpage action executed via the connected Chrome extension.
type RemoteActionRequest struct {
	TicketID             string                 `json:"ticket_id,omitempty"`
	RuleID               string                 `json:"rule_id,omitempty"`
	SubtypeID            string                 `json:"subtype_id,omitempty"`
	ItemID               string                 `json:"item_id,omitempty"`
	ItemTitle            string                 `json:"item_title,omitempty"`
	DetailURL            string                 `json:"detail_url,omitempty"`
	AuthRedirectPatterns string                 `json:"auth_redirect_patterns,omitempty"`
	Action               SentinelActionTemplate `json:"action"`
	UserInput            string                 `json:"user_input,omitempty"`
	FormValues           map[string]string      `json:"form_values,omitempty"`
	FormFields           []SentinelFormField    `json:"form_fields,omitempty"`
	Timeout              time.Duration          `json:"-"`
}

// RemoteActionResult captures the outcome and optional verification screenshot of a remote webpage action.
type RemoteActionResult struct {
	OK            bool   `json:"ok"`
	Detail        string `json:"detail,omitempty"`
	Error         string `json:"error,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
	PageURL       string `json:"page_url,omitempty"`
	ScreenshotURL string `json:"screenshot_url,omitempty"`
	AttachmentID  string `json:"attachment_id,omitempty"`
}

// RemoteDetailRefreshRequest asks the connected Chrome extension to re-extract live detail fields/body
// for an already-tracked item (e.g., OA approval comments / workflow log updates).
type RemoteDetailRefreshRequest struct {
	TicketID             string        `json:"ticket_id,omitempty"`
	RuleID               string        `json:"rule_id,omitempty"`
	SubtypeID            string        `json:"subtype_id,omitempty"`
	ItemID               string        `json:"item_id,omitempty"`
	ItemTitle            string        `json:"item_title,omitempty"`
	DetailURL            string        `json:"detail_url,omitempty"`
	AuthRedirectPatterns string        `json:"auth_redirect_patterns,omitempty"`
	Timeout              time.Duration `json:"-"`
}

// RemoteDetailRefreshResult captures refreshed detail fields, body, and optional screenshot.
type RemoteDetailRefreshResult struct {
	OK            bool                `json:"ok"`
	DetailURL     string              `json:"detail_url,omitempty"`
	DetailFields  map[string]string   `json:"detail_fields,omitempty"`
	FormFields    []SentinelFormField `json:"form_fields,omitempty"`
	DetailBody    string              `json:"detail_body,omitempty"`
	ScreenshotURL string            `json:"screenshot_url,omitempty"`
	AttachmentID  string            `json:"attachment_id,omitempty"`
	SubtypeID     string            `json:"subtype_id,omitempty"`
	SubtypeName   string            `json:"subtype_name,omitempty"`
	RefreshedAt   string            `json:"refreshed_at,omitempty"`
	Error         string            `json:"error,omitempty"`
	ErrorCode     string            `json:"error_code,omitempty"`
}

// RemoteCommandResult is returned by the Chrome extension after executing a RemoteCommand.
type RemoteCommandResult struct {
	CommandID string         `json:"command_id"`
	OK        bool           `json:"ok"`
	Data      map[string]any `json:"data,omitempty"`
	Error     string         `json:"error,omitempty"`
	DoneAt    string         `json:"done_at"`
}

type pendingCommandWaiter struct {
	cmd  RemoteCommand
	done chan RemoteCommandResult
	meta map[string]string
}

func randomCommandID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "wsc_" + hex.EncodeToString(b[:])
}

// RecordExtensionHeartbeat updates online timestamp and latest open tab snapshot reported by the extension.
func (s *Service) RecordExtensionHeartbeat(tabs []BrowserTabSummary) {
	s.mu.Lock()
	s.lastExtensionSeen = time.Now()
	if len(s.wsClients) == 0 {
		s.lastWSDisconnected = time.Time{}
	}
	if tabs != nil {
		s.extensionTabs = append([]BrowserTabSummary(nil), tabs...)
	}
	s.mu.Unlock()
}

func (s *Service) extensionStatusLocked() (online bool, transport string, lastSeen string, tabs []BrowserTabSummary) {
	if latest := s.latestWSClientLocked(); latest != nil {
		ts := latest.lastSeen
		if ts.IsZero() {
			ts = s.lastExtensionSeen
		}
		if ts.IsZero() {
			ts = time.Now()
		}
		return true, "websocket", ts.UTC().Format(time.RFC3339), append([]BrowserTabSummary(nil), s.extensionTabs...)
	}
	if s.lastExtensionSeen.IsZero() {
		return false, "offline", "", []BrowserTabSummary{}
	}
	lastSeen = s.lastExtensionSeen.UTC().Format(time.RFC3339)
	tabsCopy := append([]BrowserTabSummary(nil), s.extensionTabs...)
	if !s.lastWSDisconnected.IsZero() && !s.lastExtensionSeen.After(s.lastWSDisconnected) {
		return false, "offline", lastSeen, tabsCopy
	}
	if time.Since(s.lastExtensionSeen) <= extensionOnlineGrace {
		return true, "http_poll", lastSeen, tabsCopy
	}
	return false, "offline", lastSeen, tabsCopy
}

// ExtensionStatus reports whether a browser extension is connected (via WebSocket or recent HTTP poll) and its known tabs.
func (s *Service) ExtensionStatus() (bool, string, []BrowserTabSummary) {
	s.mu.Lock()
	stale := s.pruneStaleWSClientsLocked(time.Now())
	online, _, lastSeen, tabs := s.extensionStatusLocked()
	s.mu.Unlock()
	closeStaleWSClients(stale)
	return online, lastSeen, tabs
}

// ExtensionTransport reports the active extension bridge transport ("websocket", "http_poll", or "offline").
func (s *Service) ExtensionTransport() string {
	s.mu.Lock()
	stale := s.pruneStaleWSClientsLocked(time.Now())
	_, transport, _, _ := s.extensionStatusLocked()
	s.mu.Unlock()
	closeStaleWSClients(stale)
	return transport
}

func (s *Service) drainValidPendingLocked(now time.Time) []RemoteCommand {
	if len(s.pendingCmds) == 0 {
		return nil
	}
	out := make([]RemoteCommand, 0, len(s.pendingCmds))
	for _, cmd := range s.pendingCmds {
		if cmd.ExpiresAt != "" {
			if exp, err := time.Parse(time.RFC3339, cmd.ExpiresAt); err == nil && now.After(exp) {
				continue
			}
		}
		out = append(out, cmd)
	}
	s.pendingCmds = nil
	return out
}

func (s *Service) removePendingLocked(cmdID string) {
	if len(s.pendingCmds) == 0 {
		return
	}
	filtered := s.pendingCmds[:0]
	for _, c := range s.pendingCmds {
		if c.ID != cmdID {
			filtered = append(filtered, c)
		}
	}
	if len(filtered) == 0 {
		s.pendingCmds = nil
	} else {
		s.pendingCmds = filtered
	}
}

func (s *Service) enqueuePendingLocked(cmd RemoteCommand) {
	if len(s.pendingCmds) >= maxCommandQueueLen {
		s.pendingCmds = s.pendingCmds[1:]
	}
	s.pendingCmds = append(s.pendingCmds, cmd)
	for _, ch := range s.pollWaiters {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *Service) latestWSClientLocked() *wsBridgeClient {
	now := time.Now()
	var latest *wsBridgeClient
	for c := range s.wsClients {
		if !s.isWSClientFreshLocked(c, now) {
			continue
		}
		if latest == nil || c.seq > latest.seq {
			latest = c
		}
	}
	return latest
}

// PollCommands claims any queued Agent remote commands for the connected browser extension.
// Supports optional short long-poll (up to 15s) so Agent commands execute within milliseconds!
func (s *Service) PollCommands(ctx context.Context, wait time.Duration) []RemoteCommand {
	s.mu.Lock()
	now := time.Now()
	s.lastExtensionSeen = now
	if len(s.wsClients) == 0 {
		s.lastWSDisconnected = time.Time{}
	}
	if out := s.drainValidPendingLocked(now); len(out) > 0 {
		s.mu.Unlock()
		return out
	}
	notifyCh := make(chan struct{}, 1)
	s.pollWaiters = append(s.pollWaiters, notifyCh)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.lastExtensionSeen = time.Now()
		for i, ch := range s.pollWaiters {
			if ch == notifyCh {
				s.pollWaiters = append(s.pollWaiters[:i], s.pollWaiters[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
	}()

	if wait <= 0 {
		return []RemoteCommand{}
	}
	if wait > maxPollWaitSeconds*time.Second {
		wait = maxPollWaitSeconds * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return []RemoteCommand{}
	case <-timer.C:
		return []RemoteCommand{}
	case <-notifyCh:
		s.mu.Lock()
		out := s.drainValidPendingLocked(time.Now())
		s.mu.Unlock()
		if out == nil {
			return []RemoteCommand{}
		}
		return out
	}
}

// DispatchRemoteCommand queues a command for the Chrome extension and waits for its result.
func (s *Service) DispatchRemoteCommand(ctx context.Context, action string, payload map[string]any, timeout time.Duration) (RemoteCommandResult, error) {
	if !s.isEnabled() {
		return RemoteCommandResult{}, ErrDisabled
	}
	if timeout <= 0 {
		timeout = defaultCommandWait
	}
	now := time.Now().UTC()
	cmd := RemoteCommand{
		ID:        randomCommandID(),
		Action:    strings.TrimSpace(action),
		Payload:   payload,
		CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(timeout).Format(time.RFC3339),
	}
	meta := map[string]string{}
	if tid := strings.TrimSpace(stringField(payload, "ticket_id")); tid != "" {
		meta["ticket_id"] = tid
	}
	if iid := strings.TrimSpace(stringField(payload, "item_id")); iid != "" {
		meta["item_id"] = iid
	}
	if rid := strings.TrimSpace(stringField(payload, "rule_id")); rid != "" {
		meta["rule_id"] = rid
	}
	waiter := &pendingCommandWaiter{
		cmd:  cmd,
		done: make(chan RemoteCommandResult, 1),
		meta: meta,
	}

	s.mu.Lock()
	if s.cmdWaiters == nil {
		s.cmdWaiters = map[string]*pendingCommandWaiter{}
	}
	s.cmdWaiters[cmd.ID] = waiter
	staleClients := s.pruneStaleWSClientsLocked(time.Now())
	wsClient := s.latestWSClientLocked()
	if wsClient == nil {
		s.enqueuePendingLocked(cmd)
	}
	s.mu.Unlock()
	closeStaleWSClients(staleClients)

	if wsClient != nil {
		if err := wsClient.sendJSON(ctx, map[string]any{
			"type":    "command",
			"command": cmd,
		}); err != nil {
			s.logger.Warn("web-sentinel ws command push failed, evicting dead client and falling back to pending queue", "command_id", cmd.ID, "error", err)
			s.evictWSClient(wsClient)
			s.mu.Lock()
			if s.cmdWaiters[cmd.ID] == waiter {
				s.enqueuePendingLocked(cmd)
			}
			s.mu.Unlock()
		}
	}

	defer func() {
		s.mu.Lock()
		delete(s.cmdWaiters, cmd.ID)
		s.removePendingLocked(cmd.ID)
		s.mu.Unlock()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case res := <-waiter.done:
		return res, nil
	case <-ctx.Done():
		return RemoteCommandResult{}, ctx.Err()
	case <-timer.C:
		return RemoteCommandResult{}, errCommandTimeout
	}
}

// ExecuteRemoteAction safely executes a configured DOM/API action on a monitored webpage
// via the connected Chrome extension and persists any returned verification screenshot.
func (s *Service) ExecuteRemoteAction(ctx context.Context, req RemoteActionRequest) (RemoteActionResult, error) {
	if !s.isEnabled() {
		return RemoteActionResult{}, ErrDisabled
	}
	online, _, _ := s.ExtensionStatus()
	if !online {
		return RemoteActionResult{
			OK:        false,
			ErrorCode: "extension_offline",
			Error:     "Chrome 网页哨兵扩展当前离线，请确认浏览器已打开并配对连接",
		}, nil
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultActionTimeout
	}

	payload := map[string]any{
		"ticket_id":              strings.TrimSpace(req.TicketID),
		"rule_id":                strings.TrimSpace(req.RuleID),
		"subtype_id":             strings.TrimSpace(req.SubtypeID),
		"item_id":                strings.TrimSpace(req.ItemID),
		"item_title":             strings.TrimSpace(req.ItemTitle),
		"detail_url":             strings.TrimSpace(req.DetailURL),
		"auth_redirect_patterns": strings.TrimSpace(req.AuthRedirectPatterns),
		"action":                 req.Action,
		"user_input":             req.UserInput,
	}
	if len(req.FormValues) > 0 {
		cleanVals := make(map[string]string, len(req.FormValues))
		for k, v := range req.FormValues {
			ck := strings.TrimSpace(k)
			cv := strings.TrimSpace(v)
			if ck != "" && cv != "" {
				cleanVals[ck] = cv
			}
		}
		if len(cleanVals) > 0 {
			payload["form_values"] = cleanVals
		}
	}
	if cleanFormFields := cloneSentinelFormFields(req.FormFields); len(cleanFormFields) > 0 {
		payload["form_fields"] = cleanFormFields
	}

	res, err := s.DispatchRemoteCommand(ctx, "execute_action", payload, timeout)
	if err != nil {
		if errors.Is(err, ErrDisabled) {
			return RemoteActionResult{}, ErrDisabled
		}
		if errors.Is(err, errCommandTimeout) || errors.Is(err, context.DeadlineExceeded) {
			return RemoteActionResult{
				OK:        false,
				ErrorCode: "timeout",
				Error:     "等待浏览器扩展执行超时，请检查目标标签页状态",
			}, nil
		}
		return RemoteActionResult{
			OK:        false,
			ErrorCode: "error",
			Error:     err.Error(),
		}, nil
	}

	out := RemoteActionResult{
		OK:            res.OK,
		Detail:        strings.TrimSpace(stringField(res.Data, "detail")),
		Error:         strings.TrimSpace(res.Error),
		PageURL:       strings.TrimSpace(stringField(res.Data, "page_url")),
		ScreenshotURL: strings.TrimSpace(stringField(res.Data, "screenshot_url")),
	}
	if out.Error == "" {
		out.Error = strings.TrimSpace(stringField(res.Data, "error"))
	}

	actionRed := s.newRedactor(ctx, "websentinel:action", nonEmpty(out.PageURL, req.DetailURL), req.ItemTitle, "websentinel.action", "page_content")
	out.Detail = actionRed.Text(out.Detail)
	out.Error = actionRed.Text(out.Error)
	out.PageURL = actionRed.URL(out.PageURL)

	if shotB64 := strings.TrimSpace(stringField(res.Data, "screenshot_base64")); shotB64 != "" && s.options.AttachmentSaver != nil {
		shotB64, _ = actionRed.Screenshot(shotB64)
		if shotB64 != "" {
			attID, shotURL := s.saveBase64Screenshot(ctx, shotB64, fmt.Sprintf("web-sentinel-action-%s", randomCommandID()))
			if attID != "" {
				out.AttachmentID = attID
			}
			if shotURL != "" {
				out.ScreenshotURL = shotURL
			}
		}
	}
	actionRed.RecordAudit(ctx, PluginID, "远程网页操作结果")

	if !out.OK {
		code := strings.ToLower(strings.TrimSpace(stringField(res.Data, "error_code")))
		if code == "" {
			if boolField(res.Data, "auth_expired") {
				code = "auth_expired"
			} else {
				code = "error"
			}
		}
		out.ErrorCode = code
		if out.Error == "" {
			switch code {
			case "extension_offline":
				out.Error = "Chrome 网页哨兵扩展当前离线，请确认浏览器已打开并配对连接"
			case "auth_expired":
				out.Error = "目标页面登录态已过期，请先在浏览器重新登录"
			case "selector_not_found":
				out.Error = "页面未找到操作对应的目标元素，可能页面结构已变更"
			case "timeout":
				out.Error = "等待浏览器扩展执行超时，请检查目标标签页状态"
			default:
				out.Error = "浏览器扩展执行操作失败"
			}
		}
	} else {
		out.ErrorCode = ""
		out.Error = ""
	}

	return out, nil
}

// RefreshItemDetail asks the connected Chrome extension to re-drill and return the latest
// structured detail fields and body for an existing monitored item.
func (s *Service) RefreshItemDetail(ctx context.Context, req RemoteDetailRefreshRequest) (RemoteDetailRefreshResult, error) {
	if !s.isEnabled() {
		return RemoteDetailRefreshResult{}, ErrDisabled
	}
	online, _, _ := s.ExtensionStatus()
	if !online {
		return RemoteDetailRefreshResult{
			OK:        false,
			ErrorCode: "extension_offline",
			Error:     "Chrome 网页哨兵扩展当前离线，请确认浏览器已打开并配对连接",
		}, nil
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultActionTimeout
	}

	payload := map[string]any{
		"ticket_id":              strings.TrimSpace(req.TicketID),
		"rule_id":                strings.TrimSpace(req.RuleID),
		"subtype_id":             strings.TrimSpace(req.SubtypeID),
		"item_id":                strings.TrimSpace(req.ItemID),
		"item_title":             strings.TrimSpace(req.ItemTitle),
		"detail_url":             strings.TrimSpace(req.DetailURL),
		"auth_redirect_patterns": strings.TrimSpace(req.AuthRedirectPatterns),
	}

	res, err := s.DispatchRemoteCommand(ctx, "refresh_detail", payload, timeout)
	if err != nil {
		if errors.Is(err, ErrDisabled) {
			return RemoteDetailRefreshResult{}, ErrDisabled
		}
		if errors.Is(err, errCommandTimeout) || errors.Is(err, context.DeadlineExceeded) {
			return RemoteDetailRefreshResult{
				OK:        false,
				ErrorCode: "timeout",
				Error:     "等待浏览器扩展重新抓取详情超时，请检查目标标签页状态",
			}, nil
		}
		return RemoteDetailRefreshResult{
			OK:        false,
			ErrorCode: "error",
			Error:     err.Error(),
		}, nil
	}

	out := RemoteDetailRefreshResult{
		OK:            res.OK,
		DetailURL:     strings.TrimSpace(stringField(res.Data, "detail_url")),
		DetailBody:    strings.TrimSpace(stringField(res.Data, "detail_body")),
		ScreenshotURL: strings.TrimSpace(stringField(res.Data, "screenshot_url")),
		SubtypeID:     strings.TrimSpace(stringField(res.Data, "subtype_id")),
		SubtypeName:   strings.TrimSpace(stringField(res.Data, "subtype_name")),
		RefreshedAt:   strings.TrimSpace(stringField(res.Data, "refreshed_at")),
		Error:         strings.TrimSpace(res.Error),
	}
	if rawFields, ok := res.Data["detail_fields"].(map[string]any); ok && len(rawFields) > 0 {
		fields := make(map[string]string, len(rawFields))
		for k, v := range rawFields {
			ck := strings.TrimSpace(k)
			if ck == "" || v == nil {
				continue
			}
			cv := strings.TrimSpace(fmt.Sprint(v))
			if cv != "" {
				fields[ck] = cv
			}
		}
		if len(fields) > 0 {
			out.DetailFields = fields
		}
	}
	if rawFormFields, ok := res.Data["form_fields"]; ok && rawFormFields != nil {
		if encoded, err := json.Marshal(rawFormFields); err == nil {
			var parsed []SentinelFormField
			if json.Unmarshal(encoded, &parsed) == nil {
				out.FormFields = cloneSentinelFormFields(parsed)
			}
		}
	}
	if out.Error == "" {
		out.Error = strings.TrimSpace(stringField(res.Data, "error"))
	}

	refreshRed := s.newRedactor(ctx, "websentinel:refresh", nonEmpty(out.DetailURL, req.DetailURL), req.ItemTitle, "websentinel.refresh", "page_content")
	out.DetailURL = refreshRed.URL(out.DetailURL)
	out.DetailBody = refreshRed.Text(out.DetailBody)
	out.Error = refreshRed.Text(out.Error)
	if len(out.DetailFields) > 0 {
		out.DetailFields = refreshRed.StringMap(out.DetailFields)
	}

	if shotB64 := strings.TrimSpace(stringField(res.Data, "screenshot_base64")); shotB64 != "" && s.options.AttachmentSaver != nil {
		shotB64, _ = refreshRed.Screenshot(shotB64)
		if shotB64 != "" {
			attID, shotURL := s.saveBase64Screenshot(ctx, shotB64, fmt.Sprintf("web-sentinel-refresh-%s", randomCommandID()))
			if attID != "" {
				out.AttachmentID = attID
			}
			if shotURL != "" {
				out.ScreenshotURL = shotURL
			}
		}
	}
	refreshRed.RecordAudit(ctx, PluginID, "详情页刷新结果")

	if !out.OK {
		code := strings.ToLower(strings.TrimSpace(stringField(res.Data, "error_code")))
		if code == "" {
			if boolField(res.Data, "auth_expired") {
				code = "auth_expired"
			} else {
				code = "error"
			}
		}
		out.ErrorCode = code
		if out.Error == "" {
			switch code {
			case "extension_offline":
				out.Error = "Chrome 网页哨兵扩展当前离线，请确认浏览器已打开并配对连接"
			case "auth_expired":
				out.Error = "目标页面登录态已过期，请先在浏览器重新登录"
			case "timeout":
				out.Error = "等待浏览器扩展重新抓取详情超时，请检查目标标签页状态"
			default:
				out.Error = "浏览器扩展刷新详情失败"
			}
		}
	} else {
		out.ErrorCode = ""
		out.Error = ""
	}

	return out, nil
}

// CompleteRemoteCommand delivers an execution result from the Chrome extension back to the waiting Agent.
func (s *Service) CompleteRemoteCommand(res RemoteCommandResult) error {
	id := strings.TrimSpace(res.CommandID)
	if id == "" {
		return fmt.Errorf("%w: command_id is required", ErrInvalid)
	}
	if res.DoneAt == "" {
		res.DoneAt = time.Now().UTC().Format(time.RFC3339)
	}
	s.mu.Lock()
	waiter := s.cmdWaiters[id]
	if waiter != nil {
		delete(s.cmdWaiters, id)
	}
	s.mu.Unlock()
	if waiter != nil {
		select {
		case waiter.done <- res:
		default:
		}
	}
	return nil
}
