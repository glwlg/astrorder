package bots

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ShareSecurityModeApproval   = "approval"
	ShareSecurityModeReadOnly   = "read_only"
	ShareSecurityModeBotDefault = "bot_default"

	defaultShareTTLMinutes    = 120
	maxShareTTLMinutes        = 72 * 60 // 72h cap when TTL > 0
	defaultShareMaxCalls      = 20
	defaultShareMCPPort       = 7777
	defaultShareHTTPPort      = 80
	maxShareUploadBytes       = 5 << 20 // 5 MiB per uploaded/downloaded file
	maxConcurrentSharesPerBot = 16
	maxTotalConcurrentShares  = 64
)

var tailcatAddrPattern = regexp.MustCompile(`\btc[0-9A-Za-z_-]{20,}\b`)

// SessionSender sends a follow-up message into an existing session.
type SessionSender func(ctx context.Context, agentID, sessionID, text string) error

// TailcatTunnel represents one running tailcat serve subprocess or test double.
type TailcatTunnel interface {
	Address() string
	MCPPort() int
	HTTPPort() int
	Close() error
	Done() <-chan struct{}
	ExitErr() error
}

// TailcatStarter starts a tailcat tunnel exposing localMCPAddr and localHTTPAddr.
type TailcatStarter func(ctx context.Context, binPath, localMCPAddr, localHTTPAddr string) (TailcatTunnel, error)

// StartShareRequest configures an isolated peer-to-peer Tailcat temporary share for one recipient.
type StartShareRequest struct {
	Recipient    string `json:"recipient,omitempty"`     // e.g. "张三" / "前端同事" (optional; defaults to "访客 #N")
	TTLMinutes   *int   `json:"ttl_minutes,omitempty"`   // nil -> 120m; 0 -> manual stop
	MaxCalls     *int   `json:"max_calls,omitempty"`     // nil -> 20; 0 -> unlimited
	SecurityMode string `json:"security_mode,omitempty"` // "approval" (default) | "read_only" | "bot_default"
	AllowFiles   bool   `json:"allow_files,omitempty"`
	Note         string `json:"note,omitempty"`
}

// BotShareJobBrief tracks one guest-triggered job session belonging to a share.
type BotShareJobBrief struct {
	JobID      string `json:"job_id"`
	SessionKey string `json:"session_key"`
	AgentID    string `json:"agent_id"`
	SessionID  string `json:"session_id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	InboxDir   string `json:"inbox_dir,omitempty"`
}

// BotShareBrief is a compact share status embedded in BotSummary list items.
type BotShareBrief struct {
	ID           string `json:"id"`
	Recipient    string `json:"recipient,omitempty"`
	Address      string `json:"address"`
	SecurityMode string `json:"security_mode"`
	AllowFiles   bool   `json:"allow_files"`
	CallCount    int    `json:"call_count"`
	MaxCalls     int    `json:"max_calls"`
	JobCount     int    `json:"job_count,omitempty"`
	Note         string `json:"note,omitempty"`
	StartedAt    string `json:"started_at"`
	ExpiresAt    string `json:"expires_at,omitempty"`
	AgentPrompt  string `json:"agent_prompt,omitempty"`
}

// BotShareView is the full browser-facing representation of one active peer-to-peer Bot Tailcat share.
type BotShareView struct {
	ID             string             `json:"id"`
	BotID          string             `json:"bot_id"`
	BotSlug        string             `json:"bot_slug"`
	BotName        string             `json:"bot_name"`
	Recipient      string             `json:"recipient,omitempty"`
	Status         string             `json:"status"`
	Address        string             `json:"address"`
	MCPPort        int                `json:"mcp_port"`
	HTTPPort       int                `json:"http_port"`
	LocalMCPAddr   string             `json:"local_mcp_addr,omitempty"`
	LocalHTTPAddr  string             `json:"local_http_addr,omitempty"`
	SecurityMode   string             `json:"security_mode"`
	AllowFiles     bool               `json:"allow_files"`
	MaxCalls       int                `json:"max_calls"`
	CallCount      int                `json:"call_count"`
	Note           string             `json:"note,omitempty"`
	StartedAt      string             `json:"started_at"`
	ExpiresAt      string             `json:"expires_at,omitempty"`
	LastActivityAt string             `json:"last_activity_at,omitempty"`
	AgentPrompt    string             `json:"agent_prompt"`
	MCPClaudeCmd   string             `json:"mcp_claude_cmd"`
	MCPCodexCmd    string             `json:"mcp_codex_cmd"`
	HTTPForwardCmd string             `json:"http_forward_cmd"`
	Jobs           []BotShareJobBrief `json:"jobs"`
}

type activeBotShare struct {
	id           string
	bot          BotProfile
	recipient    string
	skills       []BotSkillSummary
	securityMode string
	allowFiles   bool
	maxCalls     int
	note         string
	startedAt    time.Time
	expiresAt    time.Time

	ctx    context.Context
	cancel context.CancelFunc

	mcpListener  net.Listener
	httpListener net.Listener
	httpServer   *http.Server
	tunnel       TailcatTunnel
	expiryTimer  *time.Timer

	mu             sync.RWMutex
	callCount      int
	lastActivityAt time.Time
	jobs           map[string]*BotShareJobBrief
	jobOrder       []string
	uploadedFiles  map[string]UploadedInboxFile // keyed by sanitized filename or path
	closed         bool
}

type botShareManager struct {
	svc    *Service
	mu     sync.RWMutex
	shares map[string]*activeBotShare // keyed by share.id (allows concurrent P2P shares per Bot)
	seq    map[string]int             // per-bot monotonic counter for default guest labels
}

func newBotShareManager(svc *Service) *botShareManager {
	return &botShareManager{
		svc:    svc,
		shares: map[string]*activeBotShare{},
		seq:    map[string]int{},
	}
}

func normalizeShareSecurityMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ShareSecurityModeApproval:
		return ShareSecurityModeApproval, nil
	case ShareSecurityModeReadOnly, "readonly", "read-only":
		return ShareSecurityModeReadOnly, nil
	case ShareSecurityModeBotDefault, "default", "bot":
		return ShareSecurityModeBotDefault, nil
	default:
		return "", fmt.Errorf("%w: 不支持的分享安全档位 %q（可选 approval / read_only / bot_default）", ErrInvalid, raw)
	}
}

func shareSecurityLabel(mode string) string {
	switch mode {
	case ShareSecurityModeReadOnly:
		return "只读分析（禁止改写与高危执行）"
	case ShareSecurityModeBotDefault:
		return "沿用 Bot 默认权限"
	default:
		return "需宿主主界面审批（推荐）"
	}
}

// TailcatStatus returns host tailcat CLI status.
func (s *Service) TailcatStatus(ctx context.Context) TailcatStatus {
	return DetectTailcat(ctx, s.options.DataDir)
}

// InstallTailcat installs the official tailcat binary into Astrorder's managed bin directory.
func (s *Service) InstallTailcat(ctx context.Context) (TailcatStatus, error) {
	return InstallTailcat(ctx, s.httpClient, s.options.DataDir)
}

// StartShare launches a new isolated point-to-peer Tailcat share for one recipient without disrupting existing shares.
func (s *Service) StartShare(ctx context.Context, botRef string, req StartShareRequest) (*BotShareView, error) {
	bot, err := s.registry.Find(ctx, botRef)
	if err != nil {
		return nil, err
	}
	mode, err := normalizeShareSecurityMode(req.SecurityMode)
	if err != nil {
		return nil, err
	}

	ttlMinutes := defaultShareTTLMinutes
	if req.TTLMinutes != nil {
		ttlMinutes = *req.TTLMinutes
	}
	if ttlMinutes < 0 {
		return nil, fmt.Errorf("%w: 有效期不能为负数", ErrInvalid)
	}
	if ttlMinutes > maxShareTTLMinutes {
		ttlMinutes = maxShareTTLMinutes
	}

	maxCalls := defaultShareMaxCalls
	if req.MaxCalls != nil {
		maxCalls = *req.MaxCalls
	}
	if maxCalls < 0 {
		return nil, fmt.Errorf("%w: 调用上限不能为负数", ErrInvalid)
	}

	if err := s.shares.checkCapacity(bot.ID); err != nil {
		return nil, err
	}

	starter := s.options.TailcatStarter
	binPath := ""
	if starter == nil {
		status := DetectTailcat(ctx, s.options.DataDir)
		if !status.Installed {
			return nil, fmt.Errorf("%w: 本机尚未安装 tailcat，请先点击「自动安装 tailcat」或手动安装后再开启分享", ErrInvalid)
		}
		binPath = status.Path
		starter = startExecTailcatTunnel
	}

	mcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("启动本地 MCP 临时监听失败: %w", err)
	}
	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = mcpLn.Close()
		return nil, fmt.Errorf("启动本地 HTTP 临时监听失败: %w", err)
	}

	var skills []BotSkillSummary
	if s.options.Resolver != nil && strings.TrimSpace(bot.Workspace) != "" {
		if loaded, skErr := s.ListSkills(ctx, *bot, false); skErr == nil {
			for _, sk := range loaded {
				skills = append(skills, sk.BotSkillSummary)
			}
		}
	}

	shareCtx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC()
	var expiresAt time.Time
	if ttlMinutes > 0 {
		expiresAt = now.Add(time.Duration(ttlMinutes) * time.Minute)
	}

	recipient := s.shares.nextRecipientLabel(bot.ID, req.Recipient)

	share := &activeBotShare{
		id:             "share-" + randomHex(4),
		bot:            *bot,
		recipient:      recipient,
		skills:         skills,
		securityMode:   mode,
		allowFiles:     req.AllowFiles,
		maxCalls:       maxCalls,
		note:           truncateRunes(strings.TrimSpace(req.Note), 240),
		startedAt:      now,
		expiresAt:      expiresAt,
		ctx:            shareCtx,
		cancel:         cancel,
		mcpListener:    mcpLn,
		httpListener:   httpLn,
		jobs:           map[string]*BotShareJobBrief{},
		uploadedFiles:  map[string]UploadedInboxFile{},
		lastActivityAt: now,
	}

	share.httpServer = &http.Server{
		Handler:           s.newShareHTTPHandler(share),
		ReadHeaderTimeout: 15 * time.Second,
	}

	// Serve isolated MCP stdio TCP & HTTP endpoints BEFORE spawning tailcat serve.
	go s.serveShareMCPListener(share)
	go func() {
		_ = share.httpServer.Serve(httpLn)
	}()

	tunnel, err := starter(shareCtx, binPath, mcpLn.Addr().String(), httpLn.Addr().String())
	if err != nil {
		share.closeResources()
		return nil, err
	}
	share.tunnel = tunnel

	if err := s.shares.add(share); err != nil {
		share.closeResources()
		return nil, err
	}

	if !expiresAt.IsZero() {
		share.expiryTimer = time.AfterFunc(time.Until(expiresAt), func() {
			s.shares.stopExact(share.id)
		})
	}

	// Automatically deregister if the managed tailcat process exits unexpectedly.
	go func() {
		select {
		case <-tunnel.Done():
			s.shares.stopExact(share.id)
		case <-shareCtx.Done():
		}
	}()

	view := s.shares.buildView(ctx, share)
	return &view, nil
}

// ListBotShares returns all active peer-to-peer Tailcat shares for a single Bot (newest first).
func (s *Service) ListBotShares(ctx context.Context, botRef string) ([]BotShareView, error) {
	bot, err := s.registry.Find(ctx, botRef)
	if err != nil {
		return nil, err
	}
	active := s.shares.listByBot(bot.ID)
	views := make([]BotShareView, 0, len(active))
	for _, sh := range active {
		views = append(views, s.shares.buildView(ctx, sh))
	}
	return views, nil
}

// GetShare returns the newest active share view for a Bot, or nil if not shared.
func (s *Service) GetShare(ctx context.Context, botRef string) (*BotShareView, error) {
	views, err := s.ListBotShares(ctx, botRef)
	if err != nil {
		return nil, err
	}
	if len(views) == 0 {
		return nil, nil
	}
	latest := views[0]
	return &latest, nil
}

// GetShareByID returns one specific active share belonging to a Bot.
func (s *Service) GetShareByID(ctx context.Context, botRef, shareID string) (*BotShareView, error) {
	bot, err := s.registry.Find(ctx, botRef)
	if err != nil {
		return nil, err
	}
	sh := s.shares.getByID(bot.ID, shareID)
	if sh == nil {
		return nil, fmt.Errorf("%w: 未找到编号为 %q 的临时分享", ErrNotFound, shareID)
	}
	view := s.shares.buildView(ctx, sh)
	return &view, nil
}

// StopShareByID stops one specific point-to-point share without affecting other shares on the same Bot.
func (s *Service) StopShareByID(ctx context.Context, botRef, shareID string) (bool, error) {
	bot, err := s.registry.Find(ctx, botRef)
	if err != nil {
		return false, err
	}
	return s.shares.stopByID(bot.ID, shareID), nil
}

// StopShare stops all active Tailcat shares for a Bot and returns how many were stopped.
func (s *Service) StopShare(ctx context.Context, botRef string) (int, error) {
	bot, err := s.registry.Find(ctx, botRef)
	if err != nil {
		return 0, err
	}
	return s.shares.stopByBot(bot.ID), nil
}

// ListShares returns all currently active Bot Tailcat shares across all Bots.
func (s *Service) ListShares(ctx context.Context) []BotShareView {
	active := s.shares.listAll()
	views := make([]BotShareView, 0, len(active))
	for _, sh := range active {
		views = append(views, s.shares.buildView(ctx, sh))
	}
	return views
}

// Close terminates all active Bot Tailcat shares and child processes cleanly.
func (s *Service) Close(_ context.Context) error {
	if s == nil || s.shares == nil {
		return nil
	}
	s.shares.stopAll()
	return nil
}

func (m *botShareManager) pruneExpiredLocked() []*activeBotShare {
	var expired []*activeBotShare
	for id, sh := range m.shares {
		if sh.isExpired() {
			expired = append(expired, sh)
			delete(m.shares, id)
		}
	}
	return expired
}

func (m *botShareManager) countLocked(botID string) (perBot int, total int) {
	for _, sh := range m.shares {
		total++
		if sh.bot.ID == botID {
			perBot++
		}
	}
	return perBot, total
}

func (m *botShareManager) checkCapacity(botID string) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	expired := m.pruneExpiredLocked()
	perBot, total := m.countLocked(botID)
	m.mu.Unlock()
	for _, sh := range expired {
		sh.closeResources()
	}
	if perBot >= maxConcurrentSharesPerBot {
		return fmt.Errorf("%w: 该 Bot 同时在线的临时分享已达上限（%d 个），请先停止不需要的分享", ErrInvalid, maxConcurrentSharesPerBot)
	}
	if total >= maxTotalConcurrentShares {
		return fmt.Errorf("%w: 本机同时在线的临时分享总数已达上限（%d 个），请先停止不需要的分享", ErrInvalid, maxTotalConcurrentShares)
	}
	return nil
}

func (m *botShareManager) nextRecipientLabel(botID, raw string) string {
	clean := truncateRunes(strings.TrimSpace(raw), 48)
	if clean != "" {
		return clean
	}
	m.mu.Lock()
	m.seq[botID]++
	n := m.seq[botID]
	m.mu.Unlock()
	return fmt.Sprintf("访客 #%d", n)
}

func (m *botShareManager) add(sh *activeBotShare) error {
	m.mu.Lock()
	expired := m.pruneExpiredLocked()
	perBot, total := m.countLocked(sh.bot.ID)
	var capErr error
	if perBot >= maxConcurrentSharesPerBot {
		capErr = fmt.Errorf("%w: 该 Bot 同时在线的临时分享已达上限（%d 个），请先停止不需要的分享", ErrInvalid, maxConcurrentSharesPerBot)
	} else if total >= maxTotalConcurrentShares {
		capErr = fmt.Errorf("%w: 本机同时在线的临时分享总数已达上限（%d 个），请先停止不需要的分享", ErrInvalid, maxTotalConcurrentShares)
	} else {
		m.shares[sh.id] = sh
	}
	m.mu.Unlock()
	for _, ex := range expired {
		ex.closeResources()
	}
	return capErr
}

func sortActiveSharesDesc(list []*activeBotShare) {
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].startedAt.Equal(list[j].startedAt) {
			return list[i].startedAt.After(list[j].startedAt)
		}
		return list[i].id > list[j].id
	})
}

func (m *botShareManager) listByBot(botID string) []*activeBotShare {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	expired := m.pruneExpiredLocked()
	active := make([]*activeBotShare, 0)
	for _, sh := range m.shares {
		if sh.bot.ID == botID {
			active = append(active, sh)
		}
	}
	m.mu.Unlock()
	for _, ex := range expired {
		ex.closeResources()
	}
	sortActiveSharesDesc(active)
	return active
}

func (m *botShareManager) listAll() []*activeBotShare {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	expired := m.pruneExpiredLocked()
	active := make([]*activeBotShare, 0, len(m.shares))
	for _, sh := range m.shares {
		active = append(active, sh)
	}
	m.mu.Unlock()
	for _, ex := range expired {
		ex.closeResources()
	}
	sortActiveSharesDesc(active)
	return active
}

func (m *botShareManager) getByID(botID, shareID string) *activeBotShare {
	if m == nil || strings.TrimSpace(shareID) == "" {
		return nil
	}
	cleanID := strings.TrimSpace(shareID)
	m.mu.RLock()
	sh := m.shares[cleanID]
	m.mu.RUnlock()
	if sh == nil {
		return nil
	}
	if botID != "" && sh.bot.ID != botID {
		return nil
	}
	if sh.isExpired() {
		m.stopExact(sh.id)
		return nil
	}
	return sh
}

func (m *botShareManager) getBriefs(botID string) []BotShareBrief {
	active := m.listByBot(botID)
	if len(active) == 0 {
		return nil
	}
	briefs := make([]BotShareBrief, 0, len(active))
	for _, sh := range active {
		sh.mu.RLock()
		callCount := sh.callCount
		jobCount := len(sh.jobOrder)
		sh.mu.RUnlock()
		brief := BotShareBrief{
			ID:           sh.id,
			Recipient:    sh.recipient,
			Address:      sh.address(),
			SecurityMode: sh.securityMode,
			AllowFiles:   sh.allowFiles,
			CallCount:    callCount,
			MaxCalls:     sh.maxCalls,
			JobCount:     jobCount,
			Note:         sh.note,
			StartedAt:    sh.startedAt.Format(time.RFC3339),
			AgentPrompt:  buildShareAgentPrompt(sh),
		}
		if !sh.expiresAt.IsZero() {
			brief.ExpiresAt = sh.expiresAt.Format(time.RFC3339)
		}
		briefs = append(briefs, brief)
	}
	return briefs
}

func (m *botShareManager) stopByID(botID, shareID string) bool {
	if m == nil || strings.TrimSpace(shareID) == "" {
		return false
	}
	cleanID := strings.TrimSpace(shareID)
	m.mu.Lock()
	sh := m.shares[cleanID]
	if sh == nil || (botID != "" && sh.bot.ID != botID) {
		m.mu.Unlock()
		return false
	}
	delete(m.shares, cleanID)
	m.mu.Unlock()
	sh.closeResources()
	return true
}

func (m *botShareManager) stopByBot(botID string) int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	var removed []*activeBotShare
	for id, sh := range m.shares {
		if sh.bot.ID == botID {
			removed = append(removed, sh)
			delete(m.shares, id)
		}
	}
	m.mu.Unlock()
	for _, sh := range removed {
		sh.closeResources()
	}
	return len(removed)
}

func (m *botShareManager) stopExact(shareID string) {
	if m == nil || strings.TrimSpace(shareID) == "" {
		return
	}
	m.mu.Lock()
	sh := m.shares[shareID]
	if sh == nil {
		m.mu.Unlock()
		return
	}
	delete(m.shares, shareID)
	m.mu.Unlock()
	sh.closeResources()
}

func (m *botShareManager) stopAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	all := make([]*activeBotShare, 0, len(m.shares))
	for id, sh := range m.shares {
		all = append(all, sh)
		delete(m.shares, id)
	}
	m.mu.Unlock()
	for _, sh := range all {
		sh.closeResources()
	}
}

func (sh *activeBotShare) address() string {
	if sh == nil || sh.tunnel == nil {
		return ""
	}
	return sh.tunnel.Address()
}

func (sh *activeBotShare) mcpPort() int {
	if sh != nil && sh.tunnel != nil && sh.tunnel.MCPPort() > 0 {
		return sh.tunnel.MCPPort()
	}
	return defaultShareMCPPort
}

func (sh *activeBotShare) httpPort() int {
	if sh != nil && sh.tunnel != nil && sh.tunnel.HTTPPort() > 0 {
		return sh.tunnel.HTTPPort()
	}
	return defaultShareHTTPPort
}

func (sh *activeBotShare) isExpired() bool {
	return sh != nil && !sh.expiresAt.IsZero() && time.Now().UTC().After(sh.expiresAt)
}

func (sh *activeBotShare) closeResources() {
	sh.mu.Lock()
	if sh.closed {
		sh.mu.Unlock()
		return
	}
	sh.closed = true
	sh.mu.Unlock()

	if sh.expiryTimer != nil {
		sh.expiryTimer.Stop()
	}
	if sh.cancel != nil {
		sh.cancel()
	}
	if sh.tunnel != nil {
		_ = sh.tunnel.Close()
	}
	if sh.httpServer != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = sh.httpServer.Shutdown(shutdownCtx)
		cancel()
	}
	if sh.mcpListener != nil {
		_ = sh.mcpListener.Close()
	}
	if sh.httpListener != nil {
		_ = sh.httpListener.Close()
	}
}

func (sh *activeBotShare) consumeCallQuota() error {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.closed {
		return errors.New("此临时分享已关闭")
	}
	if !sh.expiresAt.IsZero() && time.Now().UTC().After(sh.expiresAt) {
		return errors.New("此临时分享已过期")
	}
	if sh.maxCalls > 0 && sh.callCount >= sh.maxCalls {
		return fmt.Errorf("此临时分享已达到调用上限（%d/%d 次）", sh.callCount, sh.maxCalls)
	}
	sh.callCount++
	sh.lastActivityAt = time.Now().UTC()
	return nil
}

func (sh *activeBotShare) remainingCallsText() string {
	sh.mu.RLock()
	used := sh.callCount
	sh.mu.RUnlock()
	if sh.maxCalls <= 0 {
		return "不限次数"
	}
	rem := sh.maxCalls - used
	if rem < 0 {
		rem = 0
	}
	return fmt.Sprintf("剩余 %d / %d 次", rem, sh.maxCalls)
}

func (m *botShareManager) buildView(ctx context.Context, sh *activeBotShare) BotShareView {
	sh.mu.RLock()
	callCount := sh.callCount
	lastAt := sh.lastActivityAt
	jobs := make([]BotShareJobBrief, 0, len(sh.jobOrder))
	for i := len(sh.jobOrder) - 1; i >= 0; i-- {
		if j, ok := sh.jobs[sh.jobOrder[i]]; ok {
			cp := *j
			jobs = append(jobs, cp)
		}
	}
	sh.mu.RUnlock()

	// Refresh live session status for recent jobs when store is available.
	if m.svc != nil && m.svc.options.Store != nil {
		for i := range jobs {
			if sess, err := m.svc.options.Store.GetSession(ctx, jobs[i].AgentID, jobs[i].SessionID); err == nil && sess != nil {
				if st, ok := sess["status"].(string); ok && st != "" {
					jobs[i].Status = st
				}
			}
		}
	}

	addr := sh.address()
	mcpPort := sh.mcpPort()
	httpPort := sh.httpPort()
	slug := nonEmpty(sh.bot.Slug, "shared-bot")
	view := BotShareView{
		ID:             sh.id,
		BotID:          sh.bot.ID,
		BotSlug:        slug,
		BotName:        sh.bot.Name,
		Recipient:      sh.recipient,
		Status:         "active",
		Address:        addr,
		MCPPort:        mcpPort,
		HTTPPort:       httpPort,
		LocalMCPAddr:   sh.mcpListener.Addr().String(),
		LocalHTTPAddr:  sh.httpListener.Addr().String(),
		SecurityMode:   sh.securityMode,
		AllowFiles:     sh.allowFiles,
		MaxCalls:       sh.maxCalls,
		CallCount:      callCount,
		Note:           sh.note,
		StartedAt:      sh.startedAt.Format(time.RFC3339),
		LastActivityAt: lastAt.Format(time.RFC3339),
		AgentPrompt:    buildShareAgentPrompt(sh),
		MCPClaudeCmd:   fmt.Sprintf("claude mcp add %s -- tailcat %s %d", slug, addr, mcpPort),
		MCPCodexCmd:    fmt.Sprintf("codex mcp add %s -- tailcat %s %d", slug, addr, mcpPort),
		HTTPForwardCmd: fmt.Sprintf("tailcat forward %s 18080:%d", addr, httpPort),
		Jobs:           jobs,
	}
	if !sh.expiresAt.IsZero() {
		view.ExpiresAt = sh.expiresAt.Format(time.RFC3339)
	}
	return view
}

// buildShareAgentPrompt builds the self-contained Chinese prompt a host user copies and sends
// straight to a specific recipient so their Agent (Claude Code / Codex / Cursor / Antigravity / etc.)
// can connect via an isolated point-to-point Tailcat channel without Astrorder or any Tailscale account.
func buildShareAgentPrompt(sh *activeBotShare) string {
	addr := sh.address()
	slug := nonEmpty(sh.bot.Slug, "shared-bot")
	mcpPort := sh.mcpPort()
	httpPort := sh.httpPort()

	var skillNames []string
	for _, sk := range sh.skills {
		skillNames = append(skillNames, sk.Slug)
	}

	expiryText := "手动关闭前有效"
	if !sh.expiresAt.IsZero() {
		expiryText = "至 " + sh.expiresAt.Local().Format("2006-01-02 15:04")
	}

	toolsList := "`bot_info`、`bot_ask`、`bot_job_status`、`bot_reply`"
	if sh.allowFiles {
		toolsList += "、`bot_upload_file`、`bot_list_artifacts`、`bot_read_artifact`"
	}

	var b strings.Builder
	if sh.recipient != "" {
		b.WriteString(fmt.Sprintf("我通过 Tailcat 为「%s」点对点临时分享了一个专属 AI Bot「%s」（独立 WireGuard 端到端加密通道，免账号、无需安装星序）。请直接把整段内容发给你的 Agent（Claude Code / Codex / Cursor / Antigravity / OpenCode 等），让它直接连接调用。\n\n", sh.recipient, sh.bot.Name))
	} else {
		b.WriteString(fmt.Sprintf("我通过 Tailcat 点对点临时分享了一个专属 AI Bot「%s」给你（独立 WireGuard 端到端加密通道，免账号、无需安装星序）。请直接把整段内容发给你的 Agent（Claude Code / Codex / Cursor / Antigravity / OpenCode 等），让它直接连接调用。\n\n", sh.bot.Name))
	}
	b.WriteString(fmt.Sprintf("- **Bot 名称**：%s（`%s`）\n", sh.bot.Name, slug))
	if sh.recipient != "" {
		b.WriteString(fmt.Sprintf("- **专属接收方**：%s（独立点对点通道，请勿转发给他人）\n", sh.recipient))
	}
	if strings.TrimSpace(sh.bot.Description) != "" {
		b.WriteString(fmt.Sprintf("- **能力简介**：%s\n", strings.TrimSpace(sh.bot.Description)))
	}
	if len(skillNames) > 0 {
		b.WriteString(fmt.Sprintf("- **内置技能**：%s\n", strings.Join(skillNames, "、")))
	}
	b.WriteString(fmt.Sprintf("- **Tailcat 专属地址**：`%s`\n", addr))
	b.WriteString(fmt.Sprintf("- **有效期 / 配额 / 权限**：%s · %s · %s\n", expiryText, sh.remainingCallsText(), shareSecurityLabel(sh.securityMode)))
	if sh.note != "" {
		b.WriteString(fmt.Sprintf("- **分享备注**：%s\n", sh.note))
	}

	b.WriteString("\n---\n")
	b.WriteString(fmt.Sprintf("【发给对方 Agent 的接入指令】\n\n请接入并使用远程专才 Bot「%s」（Tailcat 地址：`%s`）。\n\n", sh.bot.Name, addr))
	b.WriteString("### 1. 确认本机已安装 tailcat（免账号、免登录）\n")
	b.WriteString("先执行 `tailcat version` 或 `tailcat --version` 检查；如果未安装，按系统任选一种方式安装：\n")
	b.WriteString("- macOS：`brew install tailcat`\n")
	b.WriteString("- Windows：`scoop install tailcat`（或从 https://github.com/tailscale/tailcat/releases 下载 zip）\n")
	b.WriteString("- Linux / Go：`go install github.com/tailscale/tailcat/cmd/tailcat@latest` 或从 GitHub Releases 下载静态二进制\n\n")

	b.WriteString("### 2. 接入并调用该 Bot（二选一）\n\n")
	b.WriteString(fmt.Sprintf("**方式 A（推荐 · 标准 MCP stdio 直连，端口 %d）**\n", mcpPort))
	b.WriteString(fmt.Sprintf("- Claude Code：`claude mcp add %s -- tailcat %s %d`\n", slug, addr, mcpPort))
	b.WriteString(fmt.Sprintf("- Codex：`codex mcp add %s -- tailcat %s %d`\n", slug, addr, mcpPort))
	b.WriteString("- 通用 MCP 配置（Cursor / Antigravity / OpenCode 等）：\n")
	b.WriteString(fmt.Sprintf("```json\n{\n  \"mcpServers\": {\n    \"%s\": {\n      \"command\": \"tailcat\",\n      \"args\": [\"%s\", \"%d\"]\n    }\n  }\n}\n```\n", slug, addr, mcpPort))
	b.WriteString(fmt.Sprintf("接入后可用工具：%s。建议先调用 `bot_info` 了解能力，再用 `bot_ask` 提问或派发任务（耗时较长的任务可传 `wait: false` 异步执行，随后用 `bot_job_status` 查询结果，用 `bot_reply` 继续追问）。\n\n", toolsList))

	b.WriteString(fmt.Sprintf("**方式 B（免配 MCP · 终端/HTTP 直接调用，端口 %d）**\n", httpPort))
	b.WriteString(fmt.Sprintf("1. 后台转发端口：`tailcat forward %s 18080:%d`\n", addr, httpPort))
	b.WriteString("2. 读取完整调用手册：`curl -s http://127.0.0.1:18080/SKILL.md`\n")
	b.WriteString("3. 直接发起提问：`curl -s -X POST http://127.0.0.1:18080/api/ask -H 'Content-Type: application/json' -d '{\"prompt\":\"请介绍一下你能帮我做什么\"}'`\n")
	b.WriteString(fmt.Sprintf("4. 也可单次免转发直连 MCP：`printf '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"bot_info\",\"arguments\":{}}}\\n' | tailcat %s %d`\n", addr, mcpPort))
	return b.String()
}

func buildShareSkillMarkdown(sh *activeBotShare) string {
	slug := nonEmpty(sh.bot.Slug, "shared-bot")
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# %s (`%s`) — Tailcat 点对点临时共享 Bot 调用指南\n\n", sh.bot.Name, slug))
	if strings.TrimSpace(sh.bot.Description) != "" {
		b.WriteString(fmt.Sprintf("> %s\n\n", strings.TrimSpace(sh.bot.Description)))
	}
	if sh.recipient != "" {
		b.WriteString(fmt.Sprintf("- **专属接收方**：%s\n", sh.recipient))
	}
	b.WriteString(fmt.Sprintf("- **安全档位**：%s\n", shareSecurityLabel(sh.securityMode)))
	b.WriteString(fmt.Sprintf("- **文件收发**：%v\n", sh.allowFiles))
	b.WriteString(fmt.Sprintf("- **配额状态**：%s\n\n", sh.remainingCallsText()))

	b.WriteString("## HTTP API（通过 `tailcat forward <addr> 18080:80` 访问）\n\n")
	b.WriteString("- `GET /api/info` — 获取 Bot 简介、技能列表与配额\n")
	b.WriteString("- `POST /api/ask` — 发起新任务/提问：`{\"prompt\": \"...\", \"wait\": true, \"timeout_seconds\": 180}`\n")
	b.WriteString("- `GET /api/jobs/{job_id}` — 查询任务状态与最新回复\n")
	b.WriteString("- `POST /api/jobs/{job_id}/reply` — 在同一会话继续追问：`{\"text\": \"...\", \"wait\": true}`\n")
	b.WriteString("- `POST /mcp` — Streamable HTTP MCP (JSON-RPC 2.0) 端点\n")
	if sh.allowFiles {
		b.WriteString("- `POST /api/files/upload` — 上传素材至隔离 inbox：`{\"filename\": \"spec.md\", \"content\": \"...\"}`（或 `content_base64`）\n")
		b.WriteString("- `GET /api/files/read?path=<relative_path>` — 读取隔离目录下的产物文件\n")
	}
	b.WriteString("\n## MCP Tools（同时支持 `tailcat <addr> 7777` stdio 与 `POST /mcp`）\n\n")
	b.WriteString("- `bot_info`：查看 Bot 简介、技能与配额\n")
	b.WriteString("- `bot_ask`：发起任务或提问（参数：`prompt` 必填，`title`/`wait`/`timeout_seconds`/`attach_files` 可选）\n")
	b.WriteString("- `bot_job_status`：查询任务进度与回复（参数：`job_id` 必填）\n")
	b.WriteString("- `bot_reply`：在已有任务会话中继续追问（参数：`job_id`、`text` 必填，`wait`/`timeout_seconds` 可选）\n")
	if sh.allowFiles {
		b.WriteString("- `bot_upload_file`：上传素材到本次隔离 `inbox/`（参数：`filename`、`content` 或 `content_base64`）\n")
		b.WriteString("- `bot_list_artifacts`：列出本次分享隔离目录中的文件与任务产物\n")
		b.WriteString("- `bot_read_artifact`：读取隔离目录中的指定文件\n")
	}
	return b.String()
}

// --- Guest Bot Execution Bridge ---

type shareAskInput struct {
	Prompt         string   `json:"prompt"`
	Title          string   `json:"title,omitempty"`
	Wait           *bool    `json:"wait,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	AttachFiles    []string `json:"attach_files,omitempty"`
}

type shareJobResult struct {
	JobID          string   `json:"job_id"`
	Status         string   `json:"status"` // "completed", "running", "waiting_approval", "error"
	SessionStatus  string   `json:"session_status,omitempty"`
	Reply          string   `json:"reply,omitempty"`
	Message        string   `json:"message,omitempty"`
	RemainingCalls string   `json:"remaining_calls,omitempty"`
	AttachedFiles  []string `json:"attached_files,omitempty"`
}

func (s *Service) runShareAsk(ctx context.Context, sh *activeBotShare, in shareAskInput) (*shareJobResult, error) {
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("%w: prompt 不能为空", ErrInvalid)
	}
	if err := sh.consumeCallQuota(); err != nil {
		return nil, err
	}

	var attachPaths []string
	var attachedNames []string
	if len(in.AttachFiles) > 0 {
		if !sh.allowFiles {
			return nil, fmt.Errorf("%w: 当前分享未开启文件收发权限", ErrInvalid)
		}
		sh.mu.RLock()
		for _, ref := range in.AttachFiles {
			cleanRef := strings.TrimSpace(ref)
			if cleanRef == "" {
				continue
			}
			if f, ok := sh.uploadedFiles[cleanRef]; ok {
				attachPaths = append(attachPaths, f.Path)
				attachedNames = append(attachedNames, f.Name)
			}
		}
		sh.mu.RUnlock()
	}

	approvalMode := sh.bot.DefaultApprovalMode
	switch sh.securityMode {
	case ShareSecurityModeApproval, ShareSecurityModeReadOnly:
		approvalMode = ApprovalModeManual
	case ShareSecurityModeBotDefault:
		approvalMode = nonEmpty(sh.bot.DefaultApprovalMode, ApprovalModeFullAccess)
	}

	guestPrompt := composeGuestSharePrompt(sh, prompt)
	title := strings.TrimSpace(in.Title)
	if title == "" {
		ownerTag := nonEmpty(sh.recipient, sh.bot.Name)
		title = fmt.Sprintf("[临时分享·%s] %s", ownerTag, truncateRunes(firstNonEmptyLine(prompt, sh.id), 32))
	}
	notifyFalse := false
	inv, err := s.Invoke(ctx, InvokeRequest{
		Bot:          sh.bot.ID,
		Title:        title,
		Prompt:       guestPrompt,
		AttachPaths:  attachPaths,
		ApprovalMode: approvalMode,
		NotifyCaller: &notifyFalse,
	})
	if err != nil {
		return nil, err
	}

	aid, _ := inv.Session["agent_id"].(string)
	sid, _ := inv.Session["id"].(string)
	if aid == "" {
		aid = sh.bot.DefaultAgentID
	}
	now := time.Now().UTC().Format(time.RFC3339)
	jobRec := &BotShareJobBrief{
		JobID:      inv.JobID,
		SessionKey: aid + "::" + sid,
		AgentID:    aid,
		SessionID:  sid,
		Title:      title,
		Status:     "running",
		CreatedAt:  now,
		UpdatedAt:  now,
		InboxDir:   inv.InboxDir,
	}
	sh.mu.Lock()
	sh.jobs[inv.JobID] = jobRec
	sh.jobOrder = append(sh.jobOrder, inv.JobID)
	sh.mu.Unlock()

	wait := true
	if in.Wait != nil {
		wait = *in.Wait
	}
	if !wait {
		return &shareJobResult{
			JobID:          inv.JobID,
			Status:         "running",
			SessionStatus:  "running",
			Message:        "任务已异步派发给 Bot，请使用 bot_job_status 查询进度与回复。",
			RemainingCalls: sh.remainingCallsText(),
			AttachedFiles:  attachedNames,
		}, nil
	}

	res := s.waitForShareTurn(ctx, sh, jobRec, 0, clampWaitTimeout(in.TimeoutSeconds))
	res.AttachedFiles = attachedNames
	return res, nil
}

func (s *Service) getShareJob(ctx context.Context, sh *activeBotShare, jobID string) (*shareJobResult, error) {
	jobRec, err := sh.lookupJob(jobID)
	if err != nil {
		return nil, err
	}
	status := s.readSessionStatus(ctx, jobRec.AgentID, jobRec.SessionID)
	msgs := s.readSessionMessages(ctx, jobRec.AgentID, jobRec.SessionID, 40)
	assistantReplies := extractAssistantReplies(msgs)
	latestReply := ""
	if len(assistantReplies) > 0 {
		latestReply = assistantReplies[len(assistantReplies)-1]
	}

	outStatus := status
	msg := ""
	switch status {
	case "idle":
		if latestReply != "" {
			outStatus = "completed"
		}
	case "waiting_approval":
		msg = "Bot 正在等待宿主在星序主界面确认敏感操作，请稍后再调用 bot_job_status 查询。"
	case "running":
		msg = "Bot 仍在处理任务，请稍后再调用 bot_job_status 查询。"
	}

	sh.updateJobStatus(jobRec.JobID, status)
	return &shareJobResult{
		JobID:          jobRec.JobID,
		Status:         outStatus,
		SessionStatus:  status,
		Reply:          latestReply,
		Message:        msg,
		RemainingCalls: sh.remainingCallsText(),
	}, nil
}

func (s *Service) replyShareJob(ctx context.Context, sh *activeBotShare, jobID, text string, wait *bool, timeoutSec int) (*shareJobResult, error) {
	cleanText := strings.TrimSpace(text)
	if cleanText == "" {
		return nil, fmt.Errorf("%w: reply text 不能为空", ErrInvalid)
	}
	jobRec, err := sh.lookupJob(jobID)
	if err != nil {
		return nil, err
	}
	if s.options.Sender == nil {
		return nil, fmt.Errorf("当前环境不支持向已有会话追问")
	}
	if err := sh.consumeCallQuota(); err != nil {
		return nil, err
	}

	beforeMsgs := s.readSessionMessages(ctx, jobRec.AgentID, jobRec.SessionID, 60)
	prevAssistantCount := len(extractAssistantReplies(beforeMsgs))

	if err := s.options.Sender(ctx, jobRec.AgentID, jobRec.SessionID, cleanText); err != nil {
		return nil, err
	}
	sh.updateJobStatus(jobRec.JobID, "running")

	shouldWait := true
	if wait != nil {
		shouldWait = *wait
	}
	if !shouldWait {
		return &shareJobResult{
			JobID:          jobRec.JobID,
			Status:         "running",
			SessionStatus:  "running",
			Message:        "追问已发送，请使用 bot_job_status 查询最新回复。",
			RemainingCalls: sh.remainingCallsText(),
		}, nil
	}
	return s.waitForShareTurn(ctx, sh, jobRec, prevAssistantCount, clampWaitTimeout(timeoutSec)), nil
}

func (s *Service) waitForShareTurn(ctx context.Context, sh *activeBotShare, jobRec *BotShareJobBrief, prevAssistantCount int, timeout time.Duration) *shareJobResult {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	started := time.Now()
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()

	for {
		status := s.readSessionStatus(waitCtx, jobRec.AgentID, jobRec.SessionID)
		msgs := s.readSessionMessages(waitCtx, jobRec.AgentID, jobRec.SessionID, 60)
		replies := extractAssistantReplies(msgs)

		if status == "error" {
			latest := ""
			if len(replies) > 0 {
				latest = replies[len(replies)-1]
			}
			sh.updateJobStatus(jobRec.JobID, status)
			return &shareJobResult{
				JobID:          jobRec.JobID,
				Status:         "error",
				SessionStatus:  status,
				Reply:          latest,
				Message:        "Bot 执行过程中出现错误。",
				RemainingCalls: sh.remainingCallsText(),
			}
		}

		hasNewReply := len(replies) > prevAssistantCount
		if status == "idle" && (hasNewReply || time.Since(started) >= 3*time.Second) {
			// Brief settle tick to ensure final projected assistant message is flushed.
			if !hasNewReply {
				select {
				case <-time.After(300 * time.Millisecond):
				case <-waitCtx.Done():
				}
				msgs = s.readSessionMessages(ctx, jobRec.AgentID, jobRec.SessionID, 60)
				replies = extractAssistantReplies(msgs)
			}
			latest := ""
			if len(replies) > 0 {
				latest = replies[len(replies)-1]
			}
			sh.updateJobStatus(jobRec.JobID, "idle")
			return &shareJobResult{
				JobID:          jobRec.JobID,
				Status:         "completed",
				SessionStatus:  "idle",
				Reply:          latest,
				RemainingCalls: sh.remainingCallsText(),
			}
		}

		select {
		case <-waitCtx.Done():
			latest := ""
			if len(replies) > prevAssistantCount {
				latest = replies[len(replies)-1]
			}
			hint := "任务仍在后台执行中，请调用 bot_job_status 继续查询结果。"
			if status == "waiting_approval" {
				hint = "Bot 正在等待宿主在星序主界面点击确认审批，请稍后调用 bot_job_status 查询。"
			}
			sh.updateJobStatus(jobRec.JobID, status)
			return &shareJobResult{
				JobID:          jobRec.JobID,
				Status:         nonEmpty(status, "running"),
				SessionStatus:  nonEmpty(status, "running"),
				Reply:          latest,
				Message:        hint,
				RemainingCalls: sh.remainingCallsText(),
			}
		case <-sh.ctx.Done():
			return &shareJobResult{
				JobID:         jobRec.JobID,
				Status:        "stopped",
				SessionStatus: status,
				Message:       "此临时分享已由宿主关闭。",
			}
		case <-ticker.C:
		}
	}
}

func (sh *activeBotShare) lookupJob(jobID string) (*BotShareJobBrief, error) {
	clean := strings.TrimSpace(jobID)
	if clean == "" {
		return nil, fmt.Errorf("%w: job_id 不能为空", ErrInvalid)
	}
	sh.mu.RLock()
	job, ok := sh.jobs[clean]
	sh.mu.RUnlock()
	if !ok || job == nil {
		return nil, fmt.Errorf("%w: 未找到属于当前分享的任务 %q", ErrNotFound, clean)
	}
	cp := *job
	return &cp, nil
}

func (sh *activeBotShare) updateJobStatus(jobID, status string) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if j, ok := sh.jobs[jobID]; ok && j != nil {
		if status != "" {
			j.Status = status
		}
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
}

func (s *Service) readSessionStatus(ctx context.Context, agentID, sessionID string) string {
	if s.options.Store == nil || agentID == "" || sessionID == "" {
		return "idle"
	}
	sess, err := s.options.Store.GetSession(ctx, agentID, sessionID)
	if err != nil || sess == nil {
		return "idle"
	}
	st, _ := sess["status"].(string)
	if st == "" {
		return "idle"
	}
	return st
}

func (s *Service) readSessionMessages(ctx context.Context, agentID, sessionID string, limit int) []map[string]any {
	if s.options.HistoryReader == nil || agentID == "" || sessionID == "" {
		return nil
	}
	msgs, err := s.options.HistoryReader(ctx, agentID, sessionID, limit)
	if err != nil {
		return nil
	}
	return msgs
}

func extractAssistantReplies(messages []map[string]any) []string {
	var out []string
	for _, msg := range messages {
		role, _ := msg["role"].(string)
		if !strings.EqualFold(strings.TrimSpace(role), "assistant") {
			continue
		}
		kind, _ := msg["kind"].(string)
		lowerKind := strings.ToLower(strings.TrimSpace(kind))
		if lowerKind == "thinking" || lowerKind == "reasoning" || lowerKind == "tool" || lowerKind == "tool_call" || lowerKind == "tool_result" {
			continue
		}
		text, _ := msg["text"].(string)
		if strings.TrimSpace(text) == "" {
			text, _ = msg["content"].(string)
		}
		text = strings.TrimSpace(text)
		if text != "" {
			out = append(out, text)
		}
	}
	return out
}

func clampWaitTimeout(seconds int) time.Duration {
	if seconds <= 0 {
		return 180 * time.Second
	}
	if seconds > 300 {
		return 300 * time.Second
	}
	return time.Duration(seconds) * time.Second
}

func composeGuestSharePrompt(sh *activeBotShare, guestPrompt string) string {
	var b strings.Builder
	if sh.recipient != "" {
		b.WriteString(fmt.Sprintf("【外部点对点临时分享请求 · 接收方「%s」· Tailcat Share %s】\n", sh.recipient, sh.id))
	} else {
		b.WriteString(fmt.Sprintf("【外部点对点临时分享请求 · Tailcat Share %s】\n", sh.id))
	}
	switch sh.securityMode {
	case ShareSecurityModeReadOnly:
		b.WriteString("【安全边界（只读分析模式）】\n")
		b.WriteString("- 本次请求来自宿主通过 Tailcat 临时分享的外部访客 Agent。\n")
		b.WriteString("- 严格保持只读：仅回答问题、分析对方提供的信息或参考本工作区既有规范；严禁修改/删除文件、严禁执行写操作或危险命令、严禁读取本工作区之外的宿主文件与敏感凭据。\n\n")
	case ShareSecurityModeApproval:
		b.WriteString("【安全边界（受控访客模式）】\n")
		b.WriteString("- 本次请求来自宿主通过 Tailcat 临时分享的外部访客 Agent。\n")
		b.WriteString("- 严禁读取或泄露本工作区之外的宿主私密文件、环境变量、Token 或其他项目源码；任务产出物如涉及文件请放在本工作区隔离目录内，并在最终回复中给出清晰完整的结论。\n\n")
	default:
		b.WriteString("【访客协作提示】\n")
		b.WriteString("- 本次请求来自宿主通过 Tailcat 临时分享的外部访客 Agent；请遵守本工作区边界，勿泄露宿主敏感凭据，并在最终回复中给出清晰自包含的交付结论。\n\n")
	}
	b.WriteString("---\n\n")
	b.WriteString(guestPrompt)
	return b.String()
}

// --- Isolated File Exchange (strictly scoped to <bot.Workspace>/inbox/<shareID>/ and output/<jobID>/) ---

func (s *Service) uploadShareFile(ctx context.Context, sh *activeBotShare, filename, content, contentBase64 string) (*UploadedInboxFile, error) {
	if !sh.allowFiles {
		return nil, fmt.Errorf("%w: 当前分享未开启文件收发权限", ErrInvalid)
	}
	if s.options.Resolver == nil {
		return nil, fmt.Errorf("filesystem resolver is not configured")
	}
	var raw []byte
	if strings.TrimSpace(contentBase64) != "" {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(contentBase64))
		if err != nil {
			return nil, fmt.Errorf("%w: content_base64 解码失败: %v", ErrInvalid, err)
		}
		raw = decoded
	} else {
		raw = []byte(content)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: 文件内容不能为空", ErrInvalid)
	}
	if len(raw) > maxShareUploadBytes {
		return nil, fmt.Errorf("%w: 单个文件不能超过 5 MiB", ErrInvalid)
	}

	botResolved, err := resolveBotFS(ctx, s.options.Resolver, sh.bot.ConnectionID, sh.bot.Workspace)
	if err != nil {
		return nil, err
	}
	inboxDir, err := ensureTargetDir(ctx, botResolved.FileSystem, sh.bot.ConnectionID, botResolved.Workspace, "inbox", sh.id)
	if err != nil {
		return nil, err
	}
	safeName := sanitizeFileName(filename)
	dstPath := joinTargetPath(sh.bot.ConnectionID, inboxDir, safeName)
	if _, err := botResolved.FileSystem.WriteAtomic(ctx, dstPath, bytes.NewReader(raw), 0o644); err != nil {
		return nil, err
	}
	uploaded := UploadedInboxFile{
		Name: safeName,
		Path: dstPath,
		Size: int64(len(raw)),
	}
	sh.mu.Lock()
	sh.uploadedFiles[safeName] = uploaded
	sh.uploadedFiles[dstPath] = uploaded
	sh.lastActivityAt = time.Now().UTC()
	sh.mu.Unlock()
	return &uploaded, nil
}

type shareArtifactEntry struct {
	Name    string `json:"name"`
	RelPath string `json:"rel_path"`
	Size    int64  `json:"size"`
	Scope   string `json:"scope"`
}

func (s *Service) listShareArtifacts(ctx context.Context, sh *activeBotShare, jobID string) ([]shareArtifactEntry, error) {
	if !sh.allowFiles {
		return nil, fmt.Errorf("%w: 当前分享未开启文件收发权限", ErrInvalid)
	}
	if s.options.Resolver == nil {
		return nil, fmt.Errorf("filesystem resolver is not configured")
	}
	botResolved, err := resolveBotFS(ctx, s.options.Resolver, sh.bot.ConnectionID, sh.bot.Workspace)
	if err != nil {
		return nil, err
	}

	type dirSpec struct {
		scope string
		rel   string
	}
	specs := []dirSpec{
		{scope: "inbox", rel: "inbox/" + sh.id},
	}
	if strings.TrimSpace(jobID) != "" {
		jobRec, err := sh.lookupJob(jobID)
		if err != nil {
			return nil, err
		}
		specs = append(specs,
			dirSpec{scope: "job_inbox", rel: "inbox/" + jobRec.JobID},
			dirSpec{scope: "job_output", rel: "output/" + jobRec.JobID},
		)
	} else {
		sh.mu.RLock()
		for _, jid := range sh.jobOrder {
			specs = append(specs, dirSpec{scope: "job_output", rel: "output/" + jid})
		}
		sh.mu.RUnlock()
	}

	out := make([]shareArtifactEntry, 0)
	seen := map[string]struct{}{}
	for _, spec := range specs {
		absDir := joinTargetPath(sh.bot.ConnectionID, botResolved.Workspace, spec.rel)
		listed, listErr := botResolved.FileSystem.List(ctx, targetfsListReq(absDir, 2))
		if listErr != nil {
			continue
		}
		collectArtifactEntries(spec.scope, spec.rel, listed.Items, seen, &out)
	}
	return out, nil
}

func collectArtifactEntries(scope, prefix string, items []targetfsEntryAlias, seen map[string]struct{}, out *[]shareArtifactEntry) {
	for _, item := range items {
		rel := path.Join(prefix, item.Name)
		if item.IsDir {
			if item.Children != nil {
				collectArtifactEntries(scope, rel, *item.Children, seen, out)
			}
			continue
		}
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		*out = append(*out, shareArtifactEntry{
			Name:    item.Name,
			RelPath: rel,
			Size:    item.Size,
			Scope:   scope,
		})
	}
}

func (s *Service) readShareArtifact(ctx context.Context, sh *activeBotShare, relPath string) (name string, content string, isBase64 bool, err error) {
	if !sh.allowFiles {
		return "", "", false, fmt.Errorf("%w: 当前分享未开启文件收发权限", ErrInvalid)
	}
	cleanRel := strings.TrimLeft(path.Clean("/"+strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")), "/")
	if cleanRel == "" || strings.Contains(cleanRel, "..") {
		return "", "", false, fmt.Errorf("%w: 文件路径不合法", ErrInvalid)
	}
	allowed := strings.HasPrefix(cleanRel, "inbox/"+sh.id+"/")
	if !allowed {
		sh.mu.RLock()
		for jid := range sh.jobs {
			if strings.HasPrefix(cleanRel, "inbox/"+jid+"/") || strings.HasPrefix(cleanRel, "output/"+jid+"/") {
				allowed = true
				break
			}
		}
		sh.mu.RUnlock()
	}
	if !allowed {
		return "", "", false, fmt.Errorf("%w: 仅允许读取本次临时分享隔离目录内的文件", ErrInvalid)
	}

	botResolved, err := resolveBotFS(ctx, s.options.Resolver, sh.bot.ConnectionID, sh.bot.Workspace)
	if err != nil {
		return "", "", false, err
	}
	absPath := joinTargetPath(sh.bot.ConnectionID, botResolved.Workspace, cleanRel)
	readRes, err := botResolved.FileSystem.Read(ctx, absPath)
	if err != nil {
		return "", "", false, err
	}
	defer readRes.Reader.Close()
	data, err := io.ReadAll(io.LimitReader(readRes.Reader, maxShareUploadBytes+1))
	if err != nil {
		return "", "", false, err
	}
	if len(data) > maxShareUploadBytes {
		return "", "", false, fmt.Errorf("%w: 文件超过 5 MiB 读取限制", ErrInvalid)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return path.Base(cleanRel), base64.StdEncoding.EncodeToString(data), true, nil
	}
	return path.Base(cleanRel), string(data), false, nil
}

// --- Managed `tailcat serve` Process ---

type execTailcatTunnel struct {
	cmd      *exec.Cmd
	address  string
	mcpPort  int
	httpPort int
	done     chan struct{}
	mu       sync.Mutex
	exitErr  error
}

func (t *execTailcatTunnel) Address() string       { return t.address }
func (t *execTailcatTunnel) MCPPort() int          { return t.mcpPort }
func (t *execTailcatTunnel) HTTPPort() int         { return t.httpPort }
func (t *execTailcatTunnel) Done() <-chan struct{} { return t.done }
func (t *execTailcatTunnel) ExitErr() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exitErr
}
func (t *execTailcatTunnel) Close() error {
	if t == nil || t.cmd == nil || t.cmd.Process == nil {
		return nil
	}
	_ = t.cmd.Process.Kill()
	select {
	case <-t.done:
	case <-time.After(3 * time.Second):
	}
	return nil
}

func startExecTailcatTunnel(ctx context.Context, binPath, localMCPAddr, localHTTPAddr string) (TailcatTunnel, error) {
	_, mcpPortStr, err := net.SplitHostPort(localMCPAddr)
	if err != nil {
		return nil, err
	}
	_, httpPortStr, err := net.SplitHostPort(localHTTPAddr)
	if err != nil {
		return nil, err
	}
	localMCPPort, _ := strconv.Atoi(mcpPortStr)
	localHTTPPort, _ := strconv.Atoi(httpPortStr)

	// Attempt 1: clean virtual ports 7777 (MCP stdio) and 80 (HTTP / SKILL.md / browse) mapped to loopback listeners.
	mappedSpec := fmt.Sprintf("%d:%s,%d:%s", defaultShareMCPPort, localMCPAddr, defaultShareHTTPPort, localHTTPAddr)
	tunnel, firstErr := launchTailcatServe(ctx, binPath, mappedSpec, defaultShareMCPPort, defaultShareHTTPPort)
	if firstErr == nil {
		return tunnel, nil
	}

	// Attempt 2: fallback for tailcat builds accepting only plain local port numbers (e.g. "51234,51235").
	directSpec := fmt.Sprintf("%d,%d", localMCPPort, localHTTPPort)
	fallbackTunnel, secondErr := launchTailcatServe(ctx, binPath, directSpec, localMCPPort, localHTTPPort)
	if secondErr == nil {
		return fallbackTunnel, nil
	}
	return nil, fmt.Errorf("启动 tailcat serve 失败: %v（回退重试：%v）", firstErr, secondErr)
}

func launchTailcatServe(ctx context.Context, binPath, portSpec string, mcpPort, httpPort int) (TailcatTunnel, error) {
	cmd := exec.CommandContext(ctx, binPath, "serve", "--log", portSpec)
	configureHiddenChildProcess(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 %s 失败: %w", binPath, err)
	}

	tunnel := &execTailcatTunnel{
		cmd:      cmd,
		mcpPort:  mcpPort,
		httpPort: httpPort,
		done:     make(chan struct{}),
	}

	addrCh := make(chan string, 1)
	var logMu sync.Mutex
	var logBuf bytes.Buffer
	scanPipe := func(r io.Reader) {
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
		for scanner.Scan() {
			line := scanner.Text()
			logMu.Lock()
			if logBuf.Len() < 8192 {
				logBuf.WriteString(line)
				logBuf.WriteByte('\n')
			}
			logMu.Unlock()
			if match := tailcatAddrPattern.FindString(line); match != "" {
				select {
				case addrCh <- match:
				default:
				}
			}
		}
	}

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	go func() { defer pipeWG.Done(); scanPipe(stdout) }()
	go func() { defer pipeWG.Done(); scanPipe(stderr) }()

	go func() {
		pipeWG.Wait()
		waitErr := cmd.Wait()
		tunnel.mu.Lock()
		tunnel.exitErr = waitErr
		tunnel.mu.Unlock()
		close(tunnel.done)
	}()

	startTimeout := time.NewTimer(15 * time.Second)
	defer startTimeout.Stop()

	select {
	case addr := <-addrCh:
		tunnel.address = addr
		return tunnel, nil
	case <-tunnel.done:
		logMu.Lock()
		detail := strings.TrimSpace(logBuf.String())
		logMu.Unlock()
		if detail == "" {
			detail = "进程提前退出"
		}
		return nil, fmt.Errorf("%s", truncateRunes(detail, 320))
	case <-startTimeout.C:
		_ = tunnel.Close()
		logMu.Lock()
		detail := strings.TrimSpace(logBuf.String())
		logMu.Unlock()
		return nil, fmt.Errorf("等待 tailcat 分配地址超时（15s）%s", nonEmpty("："+truncateRunes(detail, 240), ""))
	case <-ctx.Done():
		_ = tunnel.Close()
		return nil, ctx.Err()
	}
}
