package imbridge

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/attachments"
	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

const (
	secretKeyWeChatToken   = "wechat_bot_token"
	secretKeyDingTalkSec   = "dingtalk_client_secret"
	secretKeyTelegramToken = "telegram_bot_token"

	kvStateKey = "bridge_state_v1"

	pendingWeChatTTL = 10 * time.Minute
	pendingReplyTTL  = 20 * time.Minute

	defaultMediaCoalesceWindow  = 5 * time.Second
	defaultMediaCoalesceMaxHold = 15 * time.Second
	maxMediaBatchAttachments    = 10
)

type pendingMediaBatch struct {
	seq       uint64
	msg       InboundMessage
	startedAt time.Time
	timer     *time.Timer
}

type persistedBridgeState struct {
	Version        int                            `json:"version"`
	Config         Config                         `json:"config"`
	WeChatCursor   string                         `json:"wechat_cursor,omitempty"`
	TelegramOffset int64                          `json:"telegram_offset,omitempty"`
	WeChatContexts map[string]WeChatContextRecord `json:"wechat_contexts,omitempty"`
	Targets        map[string]KnownTarget         `json:"targets,omitempty"`
	Bindings       map[string]ChatBinding         `json:"bindings,omitempty"`
}

type channelLiveState struct {
	State          string
	StatusDetail   string
	AccountLabel   string
	LastActivityAt string
	LastError      string
}

type assistantReplySnapshot struct {
	ID             string
	Text           string
	CreatedAt      string
	AssistantCount int
	Empty          bool
}

type pendingReplyRoute struct {
	Channel      string
	TargetID     string
	ContextToken string
	CreatedAt    time.Time
	CommandID    string
	Baseline     assistantReplySnapshot
	HasBaseline  bool
	LiveMsgID    string
	LiveByID     map[string]string
}

func (r pendingReplyRoute) latestLiveReply() string {
	if r.LiveMsgID == "" || len(r.LiveByID) == 0 {
		return ""
	}
	return strings.TrimSpace(r.LiveByID[r.LiveMsgID])
}

// Service manages WeChat iLink Bot, DingTalk Stream Bot, and Telegram Bot channels,
// bidirectional session routing, QR/image/file pushing, and Astrorder plugin integration.
type Service struct {
	options Options
	storage *pluginhost.Storage
	logger  *slog.Logger

	parentCtx    context.Context
	parentCancel context.CancelFunc

	mu             sync.Mutex
	pluginEnabled  bool
	config         Config
	wechatCursor   string
	telegramOffset int64
	wechatContexts map[string]WeChatContextRecord
	targets        map[string]KnownTarget
	bindings       map[string]ChatBinding
	logs           []MessageLogEntry
	live           map[string]*channelLiveState
	chanCancels    map[string]context.CancelFunc
	pendingPushes     map[string][]PendingPush
	pendingReplies    map[string]pendingReplyRoute
	sessionSnapshots  map[string][]SessionOption
	approvalSnapshots map[string][]approvalSnapshotItem
	botSnapshots      map[string][]BotInfo
	lastListKind      map[string]string
	qrLogin           *QRLoginSession
	qrCancel       context.CancelFunc
	seenMsgIDs           map[string]time.Time
	mediaBatches         map[string]*pendingMediaBatch
	chatDispatchLocks    map[string]*sync.Mutex
	mediaCoalesceWindow  time.Duration
	mediaCoalesceMaxHold time.Duration
	historyRetryDelays   []time.Duration
	eventUnsub           func()
	closed               bool
	wg                   sync.WaitGroup
}

// NewService constructs the builtin IM Bridge plugin service.
func NewService(opts Options) *Service {
	parentCtx := opts.Context
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	st := pluginhost.NewStorage(opts.Store, "")
	s := &Service{
		options:        opts,
		storage:        st,
		logger:         logger,
		parentCtx:      ctx,
		parentCancel:   cancel,
		pluginEnabled:  true,
		config:         DefaultConfig(),
		wechatContexts: map[string]WeChatContextRecord{},
		targets:        map[string]KnownTarget{},
		bindings:       map[string]ChatBinding{},
		logs:           []MessageLogEntry{},
		live: map[string]*channelLiveState{
			ChannelWeChat:   {State: "disabled"},
			ChannelDingTalk: {State: "disabled"},
			ChannelTelegram: {State: "disabled"},
		},
		chanCancels:       map[string]context.CancelFunc{},
		pendingPushes:     map[string][]PendingPush{},
		pendingReplies:    map[string]pendingReplyRoute{},
		sessionSnapshots:  map[string][]SessionOption{},
		approvalSnapshots: map[string][]approvalSnapshotItem{},
		botSnapshots:         map[string][]BotInfo{},
		lastListKind:         map[string]string{},
		seenMsgIDs:           map[string]time.Time{},
		mediaBatches:         map[string]*pendingMediaBatch{},
		chatDispatchLocks:    map[string]*sync.Mutex{},
		mediaCoalesceWindow:  defaultMediaCoalesceWindow,
		mediaCoalesceMaxHold: defaultMediaCoalesceMaxHold,
	}

	s.loadPersistedState(context.Background())
	if enabled, err := st.IsEnabled(context.Background(), PluginID, true); err == nil {
		s.pluginEnabled = enabled
	}

	if s.options.EventSub != nil {
		ch, unsub := s.options.EventSub.Subscribe()
		s.eventUnsub = unsub
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runEventLoop(ctx, ch)
		}()
	}

	if s.pluginEnabled {
		s.reconcileAllChannels()
	}
	return s
}

// OnEnabledChanged reacts to plugin enable/disable toggles from Plugin Manager.
func (s *Service) OnEnabledChanged(_ context.Context, enabled bool) {
	s.mu.Lock()
	s.pluginEnabled = enabled
	s.mu.Unlock()
	if enabled {
		s.reconcileAllChannels()
	} else {
		s.stopAllChannels()
	}
}

func (s *Service) isPluginEnabled() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	enabled := s.pluginEnabled && !s.closed
	s.mu.Unlock()
	return enabled
}

// Close shuts down all background channel runners and event listeners cleanly.
func (s *Service) Close(_ context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	if s.qrCancel != nil {
		s.qrCancel()
		s.qrCancel = nil
	}
	for ch, cancel := range s.chanCancels {
		cancel()
		delete(s.chanCancels, ch)
	}
	for k, batch := range s.mediaBatches {
		if batch != nil && batch.timer != nil {
			batch.timer.Stop()
		}
		delete(s.mediaBatches, k)
	}
	unsub := s.eventUnsub
	s.eventUnsub = nil
	s.mu.Unlock()

	if unsub != nil {
		unsub()
	}
	s.parentCancel()
	s.wg.Wait()
	return nil
}

func (s *Service) loadPersistedState(ctx context.Context) {
	kv, err := s.storage.GetKV(ctx, PluginID)
	if err != nil {
		return
	}
	rawVal, ok := kv[kvStateKey]
	if !ok || rawVal == nil {
		return
	}
	encoded, err := json.Marshal(rawVal)
	if err != nil {
		return
	}
	var st persistedBridgeState
	if err := json.Unmarshal(encoded, &st); err != nil {
		return
	}
	cfg := st.Config
	normalizeConfig(&cfg)
	s.config = cfg
	s.wechatCursor = st.WeChatCursor
	s.telegramOffset = st.TelegramOffset
	if st.WeChatContexts != nil {
		s.wechatContexts = st.WeChatContexts
	}
	if st.Targets != nil {
		s.targets = st.Targets
	}
	if st.Bindings != nil {
		s.bindings = st.Bindings
	}
}

func (s *Service) persistStateLocked() {
	snapshot := persistedBridgeState{
		Version:        1,
		Config:         s.config,
		WeChatCursor:   s.wechatCursor,
		TelegramOffset: s.telegramOffset,
		WeChatContexts: make(map[string]WeChatContextRecord, len(s.wechatContexts)),
		Targets:        make(map[string]KnownTarget, len(s.targets)),
		Bindings:       make(map[string]ChatBinding, len(s.bindings)),
	}
	for k, v := range s.wechatContexts {
		snapshot.WeChatContexts[k] = v
	}
	for k, v := range s.targets {
		snapshot.Targets[k] = v
	}
	for k, v := range s.bindings {
		snapshot.Bindings[k] = v
	}
	_, _ = s.storage.SetKV(context.Background(), PluginID, map[string]any{
		kvStateKey: snapshot,
	}, false)
}

func normalizeConfig(cfg *Config) {
	if strings.TrimSpace(cfg.WeChat.BaseURL) == "" {
		cfg.WeChat.BaseURL = DefaultWeChatBaseURL
	}
	if strings.TrimSpace(cfg.WeChat.CDNBaseURL) == "" {
		cfg.WeChat.CDNBaseURL = DefaultWeChatCDNBaseURL
	}
	if strings.TrimSpace(cfg.DingTalk.APIBaseURL) == "" {
		cfg.DingTalk.APIBaseURL = DefaultDingTalkAPIBase
	}
	if strings.TrimSpace(cfg.DingTalk.OAPIBaseURL) == "" {
		cfg.DingTalk.OAPIBaseURL = DefaultDingTalkOAPIBase
	}
	if strings.TrimSpace(cfg.Telegram.APIBaseURL) == "" {
		cfg.Telegram.APIBaseURL = DefaultTelegramAPIBase
	}
	if cfg.Settings.Notifications.Enabled == nil {
		enabled := true
		cfg.Settings.Notifications.Enabled = &enabled
	}
}

func (s *Service) getRawSecrets(ctx context.Context) map[string]string {
	m, err := s.storage.GetRawSecrets(ctx, PluginID)
	if err != nil {
		return map[string]string{}
	}
	return m
}

func (s *Service) getMaskedSecrets(ctx context.Context) (map[string]bool, map[string]string) {
	setMap, masked, err := s.storage.GetMaskedSecrets(ctx, PluginID)
	if err != nil {
		return map[string]bool{}, map[string]string{}
	}
	return setMap, masked
}

func (s *Service) setChannelLive(ch, state, detail, accountLabel, errText string) {
	s.mu.Lock()
	st, ok := s.live[ch]
	if !ok {
		st = &channelLiveState{}
		s.live[ch] = st
	}
	st.State = state
	st.StatusDetail = detail
	if accountLabel != "" {
		st.AccountLabel = accountLabel
	}
	st.LastError = errText
	if state == "connected" {
		st.LastActivityAt = nowISO()
	}
	s.mu.Unlock()
}

func (s *Service) touchChannelActivity(ch string) {
	s.mu.Lock()
	if st, ok := s.live[ch]; ok {
		st.LastActivityAt = nowISO()
	}
	s.mu.Unlock()
}

func (s *Service) appendLog(entry MessageLogEntry) {
	if entry.ID == "" {
		entry.ID = "msg-" + randomHexBytes(6)
	}
	if entry.Timestamp == "" {
		entry.Timestamp = nowISO()
	}
	s.mu.Lock()
	s.logs = append([]MessageLogEntry{entry}, s.logs...)
	if len(s.logs) > maxMessageLogs {
		s.logs = s.logs[:maxMessageLogs]
	}
	s.mu.Unlock()
}

// Overview returns full plugin status, channel health, QR login state, targets, bindings, and logs.
func (s *Service) Overview(ctx context.Context) Overview {
	secretSet, masked := s.getMaskedSecrets(ctx)

	s.mu.Lock()
	defer s.mu.Unlock()

	cfg := s.config
	channels := []ChannelRuntimeStatus{
		s.buildChannelStatusLocked(ChannelWeChat, "微信（官方 iLink Bot）", cfg.WeChat.Enabled, secretSet[secretKeyWeChatToken], masked[secretKeyWeChatToken]),
		s.buildChannelStatusLocked(ChannelDingTalk, "钉钉（Stream 机器人）", cfg.DingTalk.Enabled, secretSet[secretKeyDingTalkSec], masked[secretKeyDingTalkSec]),
		s.buildChannelStatusLocked(ChannelTelegram, "Telegram Bot", cfg.Telegram.Enabled, secretSet[secretKeyTelegramToken], masked[secretKeyTelegramToken]),
	}

	targets := make([]KnownTarget, 0, len(s.targets))
	for _, t := range s.targets {
		copyT := t
		if copyT.Channel == ChannelWeChat {
			_, copyT.HasContext = s.wechatContexts[copyT.TargetID]
		}
		targets = append(targets, copyT)
	}
	sort.Slice(targets, func(i, j int) bool {
		return targets[i].LastMessageAt > targets[j].LastMessageAt
	})

	bindings := make([]ChatBinding, 0, len(s.bindings))
	for _, b := range s.bindings {
		bindings = append(bindings, b)
	}
	sort.Slice(bindings, func(i, j int) bool {
		return bindings[i].UpdatedAt > bindings[j].UpdatedAt
	})

	var qrCopy *QRLoginSession
	if s.qrLogin != nil {
		c := *s.qrLogin
		qrCopy = &c
	}

	logsCopy := append([]MessageLogEntry(nil), s.logs...)

	return Overview{
		PluginEnabled: s.pluginEnabled,
		Config:        cfg,
		Channels:      channels,
		QRLogin:       qrCopy,
		Targets:       targets,
		Bindings:      bindings,
		RecentLogs:    logsCopy,
	}
}

func (s *Service) buildChannelStatusLocked(ch, label string, enabled, hasSecret bool, maskedSecret string) ChannelRuntimeStatus {
	live := s.live[ch]
	if live == nil {
		live = &channelLiveState{State: "disabled"}
	}
	out := ChannelRuntimeStatus{
		Channel:           ch,
		Label:             label,
		Enabled:           enabled,
		MuteNotifications: s.isChannelNotificationMutedLocked(ch),
		State:             live.State,
		StatusDetail:   live.StatusDetail,
		AccountLabel:   live.AccountLabel,
		LastActivityAt: live.LastActivityAt,
		LastError:      live.LastError,
		SecretSet:      hasSecret,
		MaskedSecret:   maskedSecret,
	}
	switch ch {
	case ChannelWeChat:
		out.Configured = hasSecret
		out.DefaultTarget = s.config.WeChat.DefaultUserID
		if out.AccountLabel == "" {
			out.AccountLabel = firstNonEmpty(s.config.WeChat.BotID, s.config.WeChat.DefaultUserID)
		}
		if uid := s.config.WeChat.DefaultUserID; uid != "" {
			if rec, ok := s.wechatContexts[uid]; ok && strings.TrimSpace(rec.ContextToken) != "" {
				out.ContextPrimed = true
			}
			out.PendingPushes = len(s.pendingPushes[uid])
		} else {
			for _, rec := range s.wechatContexts {
				if strings.TrimSpace(rec.ContextToken) != "" {
					out.ContextPrimed = true
					break
				}
			}
		}
	case ChannelDingTalk:
		out.Configured = strings.TrimSpace(s.config.DingTalk.ClientID) != "" && hasSecret
		out.DefaultTarget = s.config.DingTalk.DefaultTarget
		if out.AccountLabel == "" {
			out.AccountLabel = s.config.DingTalk.ClientID
		}
	case ChannelTelegram:
		out.Configured = hasSecret
		out.DefaultTarget = s.config.Telegram.DefaultChatID
		if out.AccountLabel == "" && s.config.Telegram.BotUsername != "" {
			out.AccountLabel = "@" + strings.TrimPrefix(s.config.Telegram.BotUsername, "@")
		}
	}
	if !enabled {
		out.State = "disabled"
		if out.Configured {
			out.StatusDetail = "已配置（未启用）"
		} else {
			out.StatusDetail = "未配置"
		}
	} else if !out.Configured {
		out.State = "unconfigured"
		out.StatusDetail = "缺少凭据"
	}
	return out
}

// ShareTargets returns lightweight status descriptors for UI share/forward menus.
func (s *Service) ShareTargets(ctx context.Context) []ShareTarget {
	ov := s.Overview(ctx)
	targets := make([]ShareTarget, 0, len(ov.Channels))
	for _, ch := range ov.Channels {
		shortLabel := channelDisplayName(ch.Channel)
		targets = append(targets, ShareTarget{
			Channel:       ch.Channel,
			Label:         "发到" + shortLabel,
			ShortLabel:    shortLabel,
			Enabled:       ch.Enabled,
			Configured:    ch.Configured,
			Ready:         ch.Enabled && ch.Configured,
			State:         ch.State,
			ContextPrimed: ch.ContextPrimed,
			DefaultTarget: ch.DefaultTarget,
		})
	}
	return targets
}

// BoundSessionKeys returns the sorted, deduplicated agent_id::session_id keys
// currently bound to an enabled IM channel (explicit chat bindings, active reply
// routes, and the fallback default session when at least one channel is enabled).
func (s *Service) BoundSessionKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.pluginEnabled {
		return []string{}
	}
	channelEnabled := map[string]bool{
		ChannelWeChat:   s.config.WeChat.Enabled,
		ChannelDingTalk: s.config.DingTalk.Enabled,
		ChannelTelegram: s.config.Telegram.Enabled,
	}
	anyEnabled := channelEnabled[ChannelWeChat] || channelEnabled[ChannelDingTalk] || channelEnabled[ChannelTelegram]
	if !anyEnabled {
		return []string{}
	}
	seen := make(map[string]struct{}, len(s.bindings)+len(s.pendingReplies)+1)
	for _, b := range s.bindings {
		ch := strings.ToLower(strings.TrimSpace(b.Channel))
		if !channelEnabled[ch] {
			continue
		}
		if key := strings.TrimSpace(b.SessionKey); key != "" {
			seen[key] = struct{}{}
		}
	}
	for sKey, route := range s.pendingReplies {
		ch := strings.ToLower(strings.TrimSpace(route.Channel))
		if !channelEnabled[ch] || time.Since(route.CreatedAt) > pendingReplyTTL {
			continue
		}
		if key := strings.TrimSpace(sKey); key != "" {
			seen[key] = struct{}{}
		}
	}
	if def := strings.TrimSpace(s.config.Settings.DefaultSessionKey); def != "" {
		seen[def] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for key := range seen {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// StatusPill returns a compact declarative pill payload for Astrorder's status bar.
func (s *Service) StatusPill(ctx context.Context) pluginhost.DeclarativePillPayload {
	if !s.isPluginEnabled() {
		return pluginhost.DeclarativePillPayload{Visible: false}
	}
	ov := s.Overview(ctx)
	connected := 0
	errored := 0
	enabledCount := 0
	for _, ch := range ov.Channels {
		if ch.Enabled {
			enabledCount++
		}
		if ch.State == "connected" {
			connected++
		} else if ch.State == "error" || ch.State == "auth_expired" {
			errored++
		}
	}
	if enabledCount == 0 {
		return pluginhost.DeclarativePillPayload{Visible: false}
	}
	tone := "teal"
	dot := "#12b886"
	label := fmt.Sprintf("通道 %d/%d", connected, enabledCount)
	if errored > 0 && connected == 0 {
		tone = "red"
		dot = "#fa5252"
		label = "通道异常"
	} else if connected < enabledCount {
		tone = "amber"
		dot = "#fab005"
	}
	return pluginhost.DeclarativePillPayload{
		Visible:  true,
		Label:    label,
		Tone:     tone,
		DotColor: dot,
		Pulsing:  connected < enabledCount && errored == 0,
		Tooltip:  "微信 / 钉钉 / Telegram 消息通道状态",
		Icon:     "message",
	}
}

// ---------------------------------------------------------------------------
// Channel configuration & QR Login
// ---------------------------------------------------------------------------

// StartWeChatQRLogin initiates an official WeChat iLink Bot QR login flow and starts polling.
func (s *Service) StartWeChatQRLogin(ctx context.Context, baseURL string) (*QRLoginSession, error) {
	s.mu.Lock()
	if baseURL == "" {
		baseURL = s.config.WeChat.BaseURL
	}
	if s.qrCancel != nil {
		s.qrCancel()
		s.qrCancel = nil
	}
	s.mu.Unlock()

	client := newWeChatClient(baseURL, s.config.WeChat.CDNBaseURL, "", s.options.HTTPClient)
	qrResp, err := client.GetBotQRCode(ctx)
	if err != nil {
		return nil, err
	}
	dataURL, err := EncodeQRDataURL(qrResp.QRCodeImgContent, 320)
	if err != nil {
		return nil, err
	}

	now := nowISO()
	sess := &QRLoginSession{
		ID:         "qr-" + randomHexBytes(6),
		Status:     "wait",
		QRCode:     qrResp.QRCode,
		QRContent:  qrResp.QRCodeImgContent,
		QRImageURL: dataURL,
		BaseURL:    client.BaseURL,
		Message:    "请使用微信扫描二维码并确认授权",
		StartedAt:  now,
		UpdatedAt:  now,
	}

	pollCtx, cancel := context.WithTimeout(s.parentCtx, 5*time.Minute)
	s.mu.Lock()
	s.qrLogin = sess
	s.qrCancel = cancel
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		s.pollWeChatQRLogin(pollCtx, client, sess.ID, qrResp.QRCode)
	}()

	cp := *sess
	return &cp, nil
}

func (s *Service) pollWeChatQRLogin(ctx context.Context, client *WeChatClient, sessionID, qrcode string) {
	for {
		if ctx.Err() != nil {
			return
		}
		pollReqCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
		st, err := client.GetQRCodeStatus(pollReqCtx, qrcode)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.updateQRSession(sessionID, func(q *QRLoginSession) {
				q.Error = err.Error()
				q.UpdatedAt = nowISO()
			})
			sleepContext(ctx, 2*time.Second)
			continue
		}

		status := strings.ToLower(strings.TrimSpace(st.Status))
		switch status {
		case "wait", "":
			s.updateQRSession(sessionID, func(q *QRLoginSession) {
				q.Status = "wait"
				q.Message = "等待微信扫码..."
				q.Error = ""
				q.UpdatedAt = nowISO()
			})
			sleepContext(ctx, 1500*time.Millisecond)
		case "scaned", "scanned":
			s.updateQRSession(sessionID, func(q *QRLoginSession) {
				q.Status = "scaned"
				q.Message = "已扫码，请在手机微信上点击确认登录"
				q.Error = ""
				q.UpdatedAt = nowISO()
			})
			sleepContext(ctx, 1200*time.Millisecond)
		case "confirmed":
			if strings.TrimSpace(st.BotToken) == "" {
				s.updateQRSession(sessionID, func(q *QRLoginSession) {
					q.Status = "error"
					q.Error = "微信已确认但未返回 bot_token"
					q.UpdatedAt = nowISO()
				})
				return
			}
			_ = s.storage.SetSecrets(context.Background(), PluginID, map[string]string{
				secretKeyWeChatToken: strings.TrimSpace(st.BotToken),
			})
			s.mu.Lock()
			s.config.WeChat.Enabled = true
			if strings.TrimSpace(st.BaseURL) != "" {
				s.config.WeChat.BaseURL = strings.TrimRight(strings.TrimSpace(st.BaseURL), "/")
			}
			if strings.TrimSpace(st.ILinkBotID) != "" {
				s.config.WeChat.BotID = strings.TrimSpace(st.ILinkBotID)
			}
			if strings.TrimSpace(st.ILinkUserID) != "" {
				s.config.WeChat.DefaultUserID = strings.TrimSpace(st.ILinkUserID)
				s.targets[targetKey(ChannelWeChat, st.ILinkUserID)] = KnownTarget{
					Channel:       ChannelWeChat,
					TargetID:      strings.TrimSpace(st.ILinkUserID),
					DisplayName:   "微信绑定账号",
					ChatType:      "direct",
					LastMessageAt: nowISO(),
				}
			}
			if strings.TrimSpace(s.config.Settings.DefaultPushChannel) == "" {
				s.config.Settings.DefaultPushChannel = ChannelWeChat
			}
			s.persistStateLocked()
			s.mu.Unlock()

			s.updateQRSession(sessionID, func(q *QRLoginSession) {
				q.Status = "confirmed"
				q.BotID = strings.TrimSpace(st.ILinkBotID)
				q.UserID = strings.TrimSpace(st.ILinkUserID)
				q.BaseURL = strings.TrimSpace(st.BaseURL)
				q.Message = "微信 iLink Bot 已连接！请先在微信里给机器人发一条任意消息以激活主动推送上下文。"
				q.Error = ""
				q.UpdatedAt = nowISO()
			})
			s.reconcileChannel(ChannelWeChat)
			return
		case "expired":
			s.updateQRSession(sessionID, func(q *QRLoginSession) {
				q.Status = "expired"
				q.Message = "二维码已过期，请点击重新生成"
				q.UpdatedAt = nowISO()
			})
			return
		default:
			sleepContext(ctx, 2*time.Second)
		}
	}
}

func (s *Service) updateQRSession(sessionID string, fn func(*QRLoginSession)) {
	s.mu.Lock()
	if s.qrLogin != nil && s.qrLogin.ID == sessionID {
		fn(s.qrLogin)
	}
	s.mu.Unlock()
}

// GetWeChatQRStatus returns the current QR login session state.
func (s *Service) GetWeChatQRStatus() *QRLoginSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.qrLogin == nil {
		return &QRLoginSession{Status: "idle"}
	}
	cp := *s.qrLogin
	return &cp
}

// DisconnectWeChat clears the stored WeChat iLink token and stops polling.
func (s *Service) DisconnectWeChat(ctx context.Context) error {
	if err := s.storage.SetSecrets(ctx, PluginID, map[string]string{
		secretKeyWeChatToken: "",
	}); err != nil {
		return err
	}
	s.mu.Lock()
	s.config.WeChat.Enabled = false
	s.config.WeChat.BotID = ""
	s.wechatCursor = ""
	if s.qrCancel != nil {
		s.qrCancel()
		s.qrCancel = nil
	}
	s.qrLogin = nil
	s.persistStateLocked()
	s.mu.Unlock()
	s.reconcileChannel(ChannelWeChat)
	return nil
}

// UpdateWeChatConfig updates non-secret WeChat settings and optionally a manually pasted bot token.
func (s *Service) UpdateWeChatConfig(ctx context.Context, req WeChatConfigUpdate) error {
	if req.BotToken != nil && strings.TrimSpace(*req.BotToken) != "" {
		if err := s.storage.SetSecrets(ctx, PluginID, map[string]string{
			secretKeyWeChatToken: strings.TrimSpace(*req.BotToken),
		}); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if req.Enabled != nil {
		s.config.WeChat.Enabled = *req.Enabled
	}
	if req.BaseURL != nil {
		s.config.WeChat.BaseURL = strings.TrimRight(strings.TrimSpace(*req.BaseURL), "/")
	}
	if req.CDNBaseURL != nil {
		s.config.WeChat.CDNBaseURL = strings.TrimRight(strings.TrimSpace(*req.CDNBaseURL), "/")
	}
	if req.BotID != nil {
		s.config.WeChat.BotID = strings.TrimSpace(*req.BotID)
	}
	if req.DefaultUserID != nil {
		s.config.WeChat.DefaultUserID = strings.TrimSpace(*req.DefaultUserID)
	}
	if req.AllowedUsers != nil {
		s.config.WeChat.AllowedUsers = cleanStringList(req.AllowedUsers)
	}
	if req.AutoFlushQueued != nil {
		s.config.WeChat.AutoFlushQueued = *req.AutoFlushQueued
	}
	if req.MuteNotifications != nil {
		s.config.WeChat.MuteNotifications = *req.MuteNotifications
	}
	normalizeConfig(&s.config)
	s.persistStateLocked()
	s.mu.Unlock()
	s.reconcileChannel(ChannelWeChat)
	return nil
}

// UpdateDingTalkConfig updates DingTalk Stream bot config and secret.
func (s *Service) UpdateDingTalkConfig(ctx context.Context, req DingTalkConfigUpdate) error {
	if req.ClientSecret != nil {
		trimmed := strings.TrimSpace(*req.ClientSecret)
		if trimmed != "" {
			if err := s.storage.SetSecrets(ctx, PluginID, map[string]string{
				secretKeyDingTalkSec: trimmed,
			}); err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	if req.Enabled != nil {
		s.config.DingTalk.Enabled = *req.Enabled
	}
	if req.APIBaseURL != nil {
		s.config.DingTalk.APIBaseURL = strings.TrimRight(strings.TrimSpace(*req.APIBaseURL), "/")
	}
	if req.OAPIBaseURL != nil {
		s.config.DingTalk.OAPIBaseURL = strings.TrimRight(strings.TrimSpace(*req.OAPIBaseURL), "/")
	}
	if req.ClientID != nil {
		s.config.DingTalk.ClientID = strings.TrimSpace(*req.ClientID)
	}
	if req.RobotCode != nil {
		s.config.DingTalk.RobotCode = strings.TrimSpace(*req.RobotCode)
	}
	if req.DefaultTarget != nil {
		s.config.DingTalk.DefaultTarget = strings.TrimSpace(*req.DefaultTarget)
	}
	if req.AllowedSenders != nil {
		s.config.DingTalk.AllowedSenders = cleanStringList(req.AllowedSenders)
	}
	if req.MuteNotifications != nil {
		s.config.DingTalk.MuteNotifications = *req.MuteNotifications
	}
	normalizeConfig(&s.config)
	if s.config.DingTalk.Enabled && strings.TrimSpace(s.config.Settings.DefaultPushChannel) == "" {
		s.config.Settings.DefaultPushChannel = ChannelDingTalk
	}
	s.persistStateLocked()
	s.mu.Unlock()
	s.reconcileChannel(ChannelDingTalk)
	return nil
}

// TestDingTalk verifies DingTalk OAuth credentials and Stream gateway reachability.
func (s *Service) TestDingTalk(ctx context.Context) (map[string]any, error) {
	client, err := s.buildDingTalkClient(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := client.GetAccessToken(ctx); err != nil {
		return nil, err
	}
	openInfo, err := client.OpenStreamConnection(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":       true,
		"endpoint": openInfo.Endpoint,
		"message":  "钉钉应用凭证与 Stream 长连接网关校验通过",
	}, nil
}

// UpdateTelegramConfig updates Telegram Bot config and token.
func (s *Service) UpdateTelegramConfig(ctx context.Context, req TelegramConfigUpdate) error {
	if req.BotToken != nil {
		trimmed := strings.TrimSpace(*req.BotToken)
		if trimmed != "" {
			if err := s.storage.SetSecrets(ctx, PluginID, map[string]string{
				secretKeyTelegramToken: trimmed,
			}); err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	if req.Enabled != nil {
		s.config.Telegram.Enabled = *req.Enabled
	}
	if req.APIBaseURL != nil {
		s.config.Telegram.APIBaseURL = strings.TrimRight(strings.TrimSpace(*req.APIBaseURL), "/")
	}
	if req.ProxyURL != nil {
		s.config.Telegram.ProxyURL = strings.TrimSpace(*req.ProxyURL)
	}
	if req.DefaultChatID != nil {
		s.config.Telegram.DefaultChatID = strings.TrimSpace(*req.DefaultChatID)
	}
	if req.AllowedChatIDs != nil {
		s.config.Telegram.AllowedChatIDs = cleanStringList(req.AllowedChatIDs)
	}
	if req.MuteNotifications != nil {
		s.config.Telegram.MuteNotifications = *req.MuteNotifications
	}
	normalizeConfig(&s.config)
	if s.config.Telegram.Enabled && strings.TrimSpace(s.config.Settings.DefaultPushChannel) == "" {
		s.config.Settings.DefaultPushChannel = ChannelTelegram
	}
	s.persistStateLocked()
	s.mu.Unlock()
	s.reconcileChannel(ChannelTelegram)
	return nil
}

// TestTelegram validates the Telegram bot token via getMe and stores the bot username.
func (s *Service) TestTelegram(ctx context.Context) (map[string]any, error) {
	client, err := s.buildTelegramClient(ctx)
	if err != nil {
		return nil, err
	}
	me, err := client.GetMe(ctx)
	if err != nil {
		return nil, err
	}
	if me.Username != "" {
		s.mu.Lock()
		s.config.Telegram.BotUsername = me.Username
		s.persistStateLocked()
		s.mu.Unlock()
	}
	return map[string]any{
		"ok":       true,
		"username": me.Username,
		"name":     strings.TrimSpace(me.FirstName + " " + me.LastName),
		"message":  fmt.Sprintf("Telegram Bot @%s 验证成功", me.Username),
	}, nil
}

// UpdateSettings updates bridge-wide routing & notification settings.
func (s *Service) UpdateSettings(next Settings) Settings {
	s.mu.Lock()
	next.DefaultPushChannel = strings.ToLower(strings.TrimSpace(next.DefaultPushChannel))
	next.DefaultBotID = strings.TrimSpace(next.DefaultBotID)
	next.DefaultSessionKey = strings.TrimSpace(next.DefaultSessionKey)
	if next.Notifications.Enabled == nil {
		enabled := s.config.Settings.Notifications.IsEnabled()
		next.Notifications.Enabled = &enabled
	} else {
		enabled := *next.Notifications.Enabled
		next.Notifications.Enabled = &enabled
	}
	s.config.Settings = next
	s.persistStateLocked()
	out := s.config.Settings
	s.mu.Unlock()
	return out
}

// ListBots returns registered Specialist Bots available for IM channel binding and commands.
func (s *Service) ListBots(ctx context.Context) ([]BotInfo, error) {
	if s.options.BotDispatcher == nil {
		return []BotInfo{}, nil
	}
	items, err := s.options.BotDispatcher.ListBots(ctx)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []BotInfo{}, nil
	}
	return items, nil
}

func (s *Service) findBot(ctx context.Context, ref string) (*BotInfo, error) {
	target := strings.TrimSpace(ref)
	if target == "" {
		return nil, fmt.Errorf("%w: bot_id is required", ErrInvalid)
	}
	items, err := s.ListBots(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == target {
			cp := items[i]
			return &cp, nil
		}
	}
	for i := range items {
		if strings.EqualFold(items[i].Slug, target) {
			cp := items[i]
			return &cp, nil
		}
	}
	for i := range items {
		if strings.EqualFold(items[i].Name, target) {
			cp := items[i]
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("%w: 未找到 Bot %q", ErrNotFound, target)
}

func normalizeIMWorkspace(ws string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(ws), "\\", "/")
	normalized = strings.TrimRight(normalized, "/")
	if len(normalized) >= 2 && normalized[1] == ':' {
		return strings.ToLower(normalized)
	}
	return normalized
}

func normalizeIMConnID(conn string) string {
	trimmed := strings.TrimSpace(conn)
	if trimmed == "" || strings.EqualFold(trimmed, "local") {
		return ""
	}
	return trimmed
}

func (s *Service) matchBotForSession(ctx context.Context, sessionKey string) *BotInfo {
	if s.options.BotDispatcher == nil || !strings.Contains(sessionKey, "::") {
		return nil
	}
	parts := strings.SplitN(sessionKey, "::", 2)
	ws, connID := s.lookupSessionWorkspace(ctx, parts[0], parts[1])
	wsKey := normalizeIMWorkspace(ws)
	if wsKey == "" {
		return nil
	}
	connKey := normalizeIMConnID(connID)
	bots, err := s.ListBots(ctx)
	if err != nil || len(bots) == 0 {
		return nil
	}
	for i := range bots {
		if normalizeIMWorkspace(bots[i].Workspace) == wsKey && normalizeIMConnID(bots[i].ConnectionID) == connKey {
			cp := bots[i]
			return &cp
		}
	}
	return nil
}

// UpsertBotBinding binds an IM conversation (channel + target_id) to a Specialist Bot (project).
// When sessionKey is empty, the chat enters fresh-session mode and the next message spawns a new session under the Bot.
func (s *Service) UpsertBotBinding(ctx context.Context, channel, targetID, botRef, sessionKey string) (ChatBinding, error) {
	ch := strings.ToLower(strings.TrimSpace(channel))
	tid := strings.TrimSpace(targetID)
	bref := strings.TrimSpace(botRef)
	skey := strings.TrimSpace(sessionKey)
	if ch == "" || tid == "" || bref == "" {
		return ChatBinding{}, fmt.Errorf("%w: channel, target_id, and bot_id are required", ErrInvalid)
	}
	bot, err := s.findBot(ctx, bref)
	if err != nil {
		return ChatBinding{}, err
	}
	title := ""
	if skey != "" {
		title = s.lookupSessionTitle(ctx, skey)
	}
	key := targetKey(ch, tid)
	s.mu.Lock()
	displayName := ""
	if t, ok := s.targets[key]; ok {
		displayName = t.DisplayName
	}
	b := ChatBinding{
		Key:          key,
		Channel:      ch,
		TargetID:     tid,
		DisplayName:  displayName,
		BotID:        bot.ID,
		BotSlug:      bot.Slug,
		BotName:      bot.Name,
		BotWorkspace: bot.Workspace,
		SessionKey:   skey,
		SessionTitle: title,
		UpdatedAt:    nowISO(),
	}
	s.bindings[key] = b
	s.persistStateLocked()
	s.mu.Unlock()
	return b, nil
}

// ResetBindingSession clears the active session on a Bot-bound chat so the next message spawns a fresh session.
func (s *Service) ResetBindingSession(_ context.Context, key string) (ChatBinding, error) {
	k := strings.TrimSpace(key)
	if k == "" {
		return ChatBinding{}, fmt.Errorf("%w: binding key is required", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bindings[k]
	if !ok {
		return ChatBinding{}, fmt.Errorf("%w: binding %q not found", ErrNotFound, k)
	}
	if strings.TrimSpace(b.BotID) == "" {
		return ChatBinding{}, fmt.Errorf("%w: 该绑定未关联 Bot，无法开启新会话", ErrInvalid)
	}
	b.SessionKey = ""
	b.SessionTitle = ""
	b.UpdatedAt = nowISO()
	s.bindings[k] = b
	s.persistStateLocked()
	return b, nil
}

// UpsertBinding binds an IM conversation (channel + target_id) to an Astrorder session,
// automatically preserving or associating the matching Specialist Bot if the session belongs to one.
func (s *Service) UpsertBinding(ctx context.Context, channel, targetID, sessionKey string) (ChatBinding, error) {
	ch := strings.ToLower(strings.TrimSpace(channel))
	tid := strings.TrimSpace(targetID)
	skey := strings.TrimSpace(sessionKey)
	if ch == "" || tid == "" || skey == "" {
		return ChatBinding{}, fmt.Errorf("%w: channel, target_id, and session_key are required", ErrInvalid)
	}
	title := s.lookupSessionTitle(ctx, skey)
	matchedBot := s.matchBotForSession(ctx, skey)
	key := targetKey(ch, tid)
	s.mu.Lock()
	displayName := ""
	if t, ok := s.targets[key]; ok {
		displayName = t.DisplayName
	}
	b := ChatBinding{
		Key:          key,
		Channel:      ch,
		TargetID:     tid,
		DisplayName:  displayName,
		SessionKey:   skey,
		SessionTitle: title,
		UpdatedAt:    nowISO(),
	}
	if matchedBot != nil {
		b.BotID = matchedBot.ID
		b.BotSlug = matchedBot.Slug
		b.BotName = matchedBot.Name
		b.BotWorkspace = matchedBot.Workspace
	}
	s.bindings[key] = b
	s.persistStateLocked()
	s.mu.Unlock()
	return b, nil
}

// DeleteBinding removes an IM conversation ↔ session binding.
func (s *Service) DeleteBinding(key string) {
	k := strings.TrimSpace(key)
	if k == "" {
		return
	}
	s.mu.Lock()
	delete(s.bindings, k)
	s.persistStateLocked()
	s.mu.Unlock()
}

// ListSessions returns non-ephemeral Astrorder sessions for UI & slash command selection.
func (s *Service) ListSessions(ctx context.Context, limit int) ([]SessionOption, error) {
	if s.options.Store == nil {
		return []SessionOption{}, nil
	}
	rows, err := s.options.Store.ListSessions(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]SessionOption, 0, len(rows))
	for _, row := range rows {
		if eph, _ := row["ephemeral"].(bool); eph {
			continue
		}
		aid, _ := row["agent_id"].(string)
		sid, _ := row["id"].(string)
		if aid == "" || sid == "" {
			continue
		}
		title, _ := row["title"].(string)
		if strings.TrimSpace(title) == "" {
			title = sid
		}
		projectName, _ := row["project_name"].(string)
		ws, _ := row["workspace"].(string)
		status, _ := row["status"].(string)
		updated, _ := row["updated_at"].(string)
		out = append(out, SessionOption{
			Key:         aid + "::" + sid,
			AgentID:     aid,
			SessionID:   sid,
			Title:       title,
			ProjectName: strings.TrimSpace(projectName),
			Workspace:   ws,
			Status:      status,
			UpdatedAt:   updated,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Service) lookupSessionTitle(ctx context.Context, sessionKey string) string {
	if s.options.Store == nil || !strings.Contains(sessionKey, "::") {
		return ""
	}
	parts := strings.SplitN(sessionKey, "::", 2)
	row, err := s.options.Store.GetSession(ctx, parts[0], parts[1])
	if err != nil || row == nil {
		return ""
	}
	title, _ := row["title"].(string)
	return strings.TrimSpace(title)
}

// ---------------------------------------------------------------------------
// Channel Worker Lifecycle
// ---------------------------------------------------------------------------

func (s *Service) reconcileAllChannels() {
	s.reconcileChannel(ChannelWeChat)
	s.reconcileChannel(ChannelDingTalk)
	s.reconcileChannel(ChannelTelegram)
}

func (s *Service) stopAllChannels() {
	s.mu.Lock()
	for ch, cancel := range s.chanCancels {
		cancel()
		delete(s.chanCancels, ch)
		if st, ok := s.live[ch]; ok {
			st.State = "disabled"
			st.StatusDetail = "插件已停用"
		}
	}
	s.mu.Unlock()
}

// ReconnectChannel stops and restarts one channel runner.
func (s *Service) ReconnectChannel(ch string) {
	s.reconcileChannel(strings.ToLower(strings.TrimSpace(ch)))
}

func (s *Service) reconcileChannel(ch string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if oldCancel, ok := s.chanCancels[ch]; ok {
		oldCancel()
		delete(s.chanCancels, ch)
	}
	enabled := s.pluginEnabled
	cfg := s.config
	s.mu.Unlock()

	if !enabled {
		s.setChannelLive(ch, "disabled", "插件已停用", "", "")
		return
	}

	secrets := s.getRawSecrets(context.Background())
	switch ch {
	case ChannelWeChat:
		if !cfg.WeChat.Enabled {
			s.setChannelLive(ch, "disabled", "未启用", "", "")
			return
		}
		if strings.TrimSpace(secrets[secretKeyWeChatToken]) == "" {
			s.setChannelLive(ch, "unconfigured", "请先微信扫码登录", "", "")
			return
		}
		runCtx, cancel := context.WithCancel(s.parentCtx)
		s.mu.Lock()
		s.chanCancels[ch] = cancel
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runWeChatLoop(runCtx, cfg.WeChat, secrets[secretKeyWeChatToken])
		}()

	case ChannelDingTalk:
		if !cfg.DingTalk.Enabled {
			s.setChannelLive(ch, "disabled", "未启用", "", "")
			return
		}
		if strings.TrimSpace(cfg.DingTalk.ClientID) == "" || strings.TrimSpace(secrets[secretKeyDingTalkSec]) == "" {
			s.setChannelLive(ch, "unconfigured", "请填写 Client ID 与 Client Secret", "", "")
			return
		}
		runCtx, cancel := context.WithCancel(s.parentCtx)
		s.mu.Lock()
		s.chanCancels[ch] = cancel
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runDingTalkLoop(runCtx, cfg.DingTalk, secrets[secretKeyDingTalkSec])
		}()

	case ChannelTelegram:
		if !cfg.Telegram.Enabled {
			s.setChannelLive(ch, "disabled", "未启用", "", "")
			return
		}
		if strings.TrimSpace(secrets[secretKeyTelegramToken]) == "" {
			s.setChannelLive(ch, "unconfigured", "请填写 Bot Token", "", "")
			return
		}
		runCtx, cancel := context.WithCancel(s.parentCtx)
		s.mu.Lock()
		s.chanCancels[ch] = cancel
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runTelegramLoop(runCtx, cfg.Telegram, secrets[secretKeyTelegramToken])
		}()
	}
}

func (s *Service) runWeChatLoop(ctx context.Context, cfg WeChatConfig, token string) {
	client := newWeChatClient(cfg.BaseURL, cfg.CDNBaseURL, token, s.options.HTTPClient)
	s.setChannelLive(ChannelWeChat, "connecting", "正在连接微信 iLink 长轮询...", cfg.BotID, "")

	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		cursor := s.wechatCursor
		s.mu.Unlock()

		pollCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
		resp, err := client.GetUpdates(pollCtx, cursor)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.setChannelLive(ChannelWeChat, "error", "长轮询连接中断，自动重试中", cfg.BotID, err.Error())
			sleepContext(ctx, backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}

		if resp.Ret == wechatErrSessionExpired || resp.ErrCode == wechatErrSessionExpired {
			s.setChannelLive(ChannelWeChat, "auth_expired", "微信登录态已过期，请重新扫码", cfg.BotID, firstNonEmpty(resp.ErrMsg, "session expired (-14)"))
			sleepContext(ctx, 30*time.Second)
			continue
		}
		if resp.Ret != 0 || resp.ErrCode != 0 {
			s.setChannelLive(ChannelWeChat, "error", "微信 iLink 返回异常", cfg.BotID, firstNonEmpty(resp.ErrMsg, fmt.Sprintf("ret=%d errcode=%d", resp.Ret, resp.ErrCode)))
			sleepContext(ctx, backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}

		backoff = 2 * time.Second
		s.setChannelLive(ChannelWeChat, "connected", "微信 iLink 长轮询在线", cfg.BotID, "")

		if resp.GetUpdatesBuf != "" && resp.GetUpdatesBuf != cursor {
			s.mu.Lock()
			s.wechatCursor = resp.GetUpdatesBuf
			s.persistStateLocked()
			s.mu.Unlock()
		}

		for _, raw := range resp.Msgs {
			if raw.MessageType != wechatMessageTypeUser || strings.TrimSpace(raw.FromUserID) == "" {
				continue
			}
			msg := s.parseWeChatInbound(ctx, client, raw)
			if msg != nil {
				s.handleInboundMessage(ctx, *msg)
			}
		}
	}
}

func (s *Service) parseWeChatInbound(ctx context.Context, client *WeChatClient, raw WeChatRawMessage) *InboundMessage {
	var texts []string
	var atts []InboundAttachment
	for _, item := range raw.ItemList {
		switch item.Type {
		case wechatItemTypeText:
			if item.TextItem != nil && strings.TrimSpace(item.TextItem.Text) != "" {
				texts = append(texts, strings.TrimSpace(item.TextItem.Text))
			}
		case wechatItemTypeVoice:
			if item.VoiceItem != nil && strings.TrimSpace(item.VoiceItem.Text) != "" {
				texts = append(texts, strings.TrimSpace(item.VoiceItem.Text))
			}
		case wechatItemTypeImage:
			if item.ImageItem != nil && item.ImageItem.Media != nil && item.ImageItem.Media.EncryptQueryParam != "" {
				data, err := client.DownloadMedia(ctx, item.ImageItem.Media.EncryptQueryParam, item.ImageItem.Media.AESKey, item.ImageItem.AESKey)
				if err == nil && len(data) > 0 {
					mt := http.DetectContentType(data)
					atts = append(atts, InboundAttachment{
						FileName:  "wechat-image" + extForMediaType(mt, ".jpg"),
						MediaType: mt,
						Data:      data,
					})
				}
			}
		case wechatItemTypeFile:
			if item.FileItem != nil && item.FileItem.Media != nil && item.FileItem.Media.EncryptQueryParam != "" {
				data, err := client.DownloadMedia(ctx, item.FileItem.Media.EncryptQueryParam, item.FileItem.Media.AESKey, "")
				if err == nil && len(data) > 0 {
					name := strings.TrimSpace(item.FileItem.FileName)
					if name == "" {
						name = "wechat-file.bin"
					}
					mt := mime.TypeByExtension(filepath.Ext(name))
					if mt == "" {
						mt = http.DetectContentType(data)
					}
					atts = append(atts, InboundAttachment{
						FileName:  name,
						MediaType: mt,
						Data:      data,
					})
				}
			}
		}
	}
	if len(texts) == 0 && len(atts) == 0 && strings.TrimSpace(raw.ContextToken) == "" {
		return nil
	}
	msgID := ""
	if raw.MessageID != 0 {
		msgID = strconv.FormatInt(raw.MessageID, 10)
	} else if raw.Seq != 0 {
		msgID = strconv.FormatInt(raw.Seq, 10)
	}
	return &InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     strings.TrimSpace(raw.FromUserID),
		SenderID:     strings.TrimSpace(raw.FromUserID),
		SenderName:   strings.TrimSpace(raw.FromUserID),
		ChatType:     "direct",
		MessageID:    msgID,
		ContextToken: strings.TrimSpace(raw.ContextToken),
		Text:         strings.Join(texts, "\n"),
		Attachments:  atts,
	}
}

func (s *Service) runDingTalkLoop(ctx context.Context, cfg DingTalkConfig, secret string) {
	client := newDingTalkClient(cfg.APIBaseURL, cfg.OAPIBaseURL, cfg.ClientID, secret, cfg.RobotCode, s.options.HTTPClient)
	s.setChannelLive(ChannelDingTalk, "connecting", "正在建立钉钉 Stream 长连接...", cfg.ClientID, "")

	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := client.RunStreamSession(ctx, func() {
			backoff = 2 * time.Second
			s.setChannelLive(ChannelDingTalk, "connected", "钉钉 Stream WebSocket 在线", cfg.ClientID, "")
		}, func(msg InboundMessage) {
			s.handleInboundMessage(ctx, msg)
		})
		if ctx.Err() != nil {
			return
		}
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		s.setChannelLive(ChannelDingTalk, "error", "钉钉 Stream 断线，正在重连", cfg.ClientID, errText)
		sleepContext(ctx, backoff)
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (s *Service) runTelegramLoop(ctx context.Context, cfg TelegramConfig, token string) {
	client, err := newTelegramClient(cfg.APIBaseURL, token, cfg.ProxyURL, s.options.HTTPClient)
	if err != nil {
		s.setChannelLive(ChannelTelegram, "error", "Telegram 配置无效", "", err.Error())
		return
	}
	s.setChannelLive(ChannelTelegram, "connecting", "正在连接 Telegram Bot API...", cfg.BotUsername, "")

	backoff := 2 * time.Second
	accountLabel := cfg.BotUsername
	if me, meErr := client.GetMe(ctx); meErr == nil && me.Username != "" {
		accountLabel = "@" + me.Username
		s.mu.Lock()
		s.config.Telegram.BotUsername = me.Username
		s.persistStateLocked()
		s.mu.Unlock()
	}

	for {
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		offset := s.telegramOffset
		s.mu.Unlock()

		updates, err := client.GetUpdates(ctx, offset, 25)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.setChannelLive(ChannelTelegram, "error", "Telegram 轮询失败，重试中", accountLabel, err.Error())
			sleepContext(ctx, backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}

		backoff = 2 * time.Second
		s.setChannelLive(ChannelTelegram, "connected", "Telegram Long Polling 在线", accountLabel, "")

		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
				s.mu.Lock()
				s.telegramOffset = offset
				s.persistStateLocked()
				s.mu.Unlock()
			}
			if msg, ok := client.parseInboundUpdate(ctx, upd); ok {
				s.handleInboundMessage(ctx, msg)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Inbound Message Routing, Commands, Attachment Saving & Pending Queue Flush
// ---------------------------------------------------------------------------

func (s *Service) isDuplicateInbound(channel, msgID string) bool {
	if msgID == "" {
		return false
	}
	key := channel + ":" + msgID
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.seenMsgIDs[key]; exists {
		return true
	}
	s.seenMsgIDs[key] = now
	if len(s.seenMsgIDs) > 512 {
		cutoff := now.Add(-10 * time.Minute)
		for k, ts := range s.seenMsgIDs {
			if ts.Before(cutoff) {
				delete(s.seenMsgIDs, k)
			}
		}
	}
	return false
}

func (s *Service) handleInboundMessage(ctx context.Context, msg InboundMessage) {
	if !s.isPluginEnabled() {
		return
	}
	if s.isDuplicateInbound(msg.Channel, msg.MessageID) {
		return
	}
	s.touchChannelActivity(msg.Channel)

	var queuedToFlush []PendingPush
	var shouldReplyAllowDenied bool
	s.mu.Lock()
	if !s.pluginEnabled || s.closed {
		s.mu.Unlock()
		return
	}
	if !s.isSenderAllowedLocked(msg) {
		shouldReplyAllowDenied = true
	} else {
		// Record known target & auto-populate default target only for authorized senders.
		tKey := targetKey(msg.Channel, msg.TargetID)
		prev := s.targets[tKey]
		display := firstNonEmpty(msg.SenderName, prev.DisplayName, msg.TargetID)
		s.targets[tKey] = KnownTarget{
			Channel:       msg.Channel,
			TargetID:      msg.TargetID,
			DisplayName:   display,
			ChatType:      firstNonEmpty(msg.ChatType, "direct"),
			HasContext:    msg.Channel == ChannelWeChat && msg.ContextToken != "",
			LastMessageAt: nowISO(),
		}
		switch msg.Channel {
		case ChannelWeChat:
			if s.config.WeChat.DefaultUserID == "" {
				s.config.WeChat.DefaultUserID = msg.TargetID
			}
			if msg.ContextToken != "" {
				s.wechatContexts[msg.TargetID] = WeChatContextRecord{
					UserID:       msg.TargetID,
					ContextToken: msg.ContextToken,
					UpdatedAt:    nowISO(),
				}
				if s.config.WeChat.AutoFlushQueued && len(s.pendingPushes[msg.TargetID]) > 0 {
					nowUnix := time.Now().Unix()
					for _, item := range s.pendingPushes[msg.TargetID] {
						if item.ExpiresAt >= nowUnix {
							queuedToFlush = append(queuedToFlush, item)
						}
					}
					delete(s.pendingPushes, msg.TargetID)
				}
			}
		case ChannelDingTalk:
			if s.config.DingTalk.DefaultTarget == "" {
				s.config.DingTalk.DefaultTarget = msg.TargetID
			}
		case ChannelTelegram:
			if s.config.Telegram.DefaultChatID == "" {
				s.config.Telegram.DefaultChatID = msg.TargetID
			}
		}
		s.persistStateLocked()
	}
	s.mu.Unlock()

	if shouldReplyAllowDenied {
		s.appendLog(MessageLogEntry{
			Direction: "inbound",
			Channel:   msg.Channel,
			TargetID:  msg.TargetID,
			Kind:      "system",
			Summary:   "发送者不在白名单中，已拦截",
			Status:    "error",
		})
		return
	}

	// Immediately flush any queued WeChat pushes (e.g. MiniGame QR codes waiting for context_token)!
	if len(queuedToFlush) > 0 && msg.Channel == ChannelWeChat && msg.ContextToken != "" {
		s.flushPendingWeChatPushes(ctx, msg.TargetID, msg.ContextToken, queuedToFlush)
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" && len(msg.Attachments) == 0 {
		return
	}

	chatKey := targetKey(msg.Channel, msg.TargetID)

	// Built-in slash commands.
	if strings.HasPrefix(text, "/") {
		if handled := s.handleSlashCommand(ctx, msg, text); handled {
			return
		}
	} else if len(msg.Attachments) == 0 {
		// Fast Decision Model natural-language control router for short plain-text IM commands.
		if handled := s.tryNaturalLanguageCommand(ctx, msg, text); handled {
			return
		}
	}

	// Publish inbound text signal to EventHub so Noosphere Sensory Nerve can route mounted IM channels.
	if s.options.EventPub != nil && text != "" {
		baseCtx := ctx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		pubCtx, pubCancel := context.WithTimeout(baseCtx, 2*time.Second)
		_ = s.options.EventPub.Publish(pubCtx, "im.inbound.message", map[string]any{
			"channel":      msg.Channel,
			"channel_name": channelDisplayName(msg.Channel),
			"target":       msg.TargetID,
			"chat_id":      msg.TargetID,
			"chat_key":     chatKey,
			"chat_type":    firstNonEmpty(msg.ChatType, "direct"),
			"sender":       firstNonEmpty(msg.SenderName, msg.SenderID, msg.TargetID),
			"sender_name":  msg.SenderName,
			"sender_id":    msg.SenderID,
			"text":         text,
			"message_id":   msg.MessageID,
			"timestamp":    nowISO(),
		})
		pubCancel()
	}

	// WeChat / IM protocols deliver image/file and its accompanying text as two
	// separate messages. Buffer pure-attachment messages briefly per chat so
	// back-to-back images + follow-up text merge into one cohesive multimodal
	// turn instead of firing a bare image turn and colliding with the text.
	if text == "" && len(msg.Attachments) > 0 {
		sessionKey, pendingBotRef := s.resolveInboundTarget(msg.Channel, msg.TargetID)
		if sessionKey != "" || pendingBotRef != "" {
			flushed, buffered := s.stageMediaOnlyInbound(chatKey, msg)
			if buffered {
				return
			}
			msg = flushed
		}
	} else {
		msg = s.mergePendingMediaBatch(chatKey, msg)
	}

	s.dispatchInboundMessage(ctx, msg)
}

func (s *Service) chatDispatchLock(chatKey string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chatDispatchLocks == nil {
		s.chatDispatchLocks = map[string]*sync.Mutex{}
	}
	mu, ok := s.chatDispatchLocks[chatKey]
	if !ok {
		mu = &sync.Mutex{}
		s.chatDispatchLocks[chatKey] = mu
	}
	return mu
}

func (s *Service) stageMediaOnlyInbound(chatKey string, msg InboundMessage) (InboundMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return InboundMessage{}, true
	}
	window := s.mediaCoalesceWindow
	if window <= 0 {
		return msg, false
	}
	maxHold := s.mediaCoalesceMaxHold
	if maxHold < window {
		maxHold = window
	}
	now := time.Now()
	batch, exists := s.mediaBatches[chatKey]
	if !exists || batch == nil {
		copied := msg
		copied.Attachments = append([]InboundAttachment(nil), msg.Attachments...)
		batch = &pendingMediaBatch{
			seq:       1,
			msg:       copied,
			startedAt: now,
		}
		s.mediaBatches[chatKey] = batch
	} else {
		if batch.timer != nil {
			batch.timer.Stop()
		}
		batch.seq++
		batch.msg.Attachments = append(batch.msg.Attachments, msg.Attachments...)
		if strings.TrimSpace(msg.ContextToken) != "" {
			batch.msg.ContextToken = msg.ContextToken
		}
		if strings.TrimSpace(msg.MessageID) != "" {
			batch.msg.MessageID = msg.MessageID
		}
		if strings.TrimSpace(msg.SenderName) != "" {
			batch.msg.SenderName = msg.SenderName
		}
		if strings.TrimSpace(msg.SenderID) != "" {
			batch.msg.SenderID = msg.SenderID
		}
		if strings.TrimSpace(msg.ChatType) != "" {
			batch.msg.ChatType = msg.ChatType
		}
	}

	remaining := maxHold - now.Sub(batch.startedAt)
	if len(batch.msg.Attachments) >= maxMediaBatchAttachments || remaining <= 0 {
		flushed := batch.msg
		delete(s.mediaBatches, chatKey)
		return flushed, false
	}
	wait := window
	if remaining < wait {
		wait = remaining
	}
	expectedSeq := batch.seq
	batch.timer = time.AfterFunc(wait, func() {
		s.flushMediaBatch(chatKey, expectedSeq)
	})
	return InboundMessage{}, true
}

func (s *Service) mergePendingMediaBatch(chatKey string, msg InboundMessage) InboundMessage {
	s.mu.Lock()
	batch, ok := s.mediaBatches[chatKey]
	if ok && batch != nil {
		if batch.timer != nil {
			batch.timer.Stop()
		}
		delete(s.mediaBatches, chatKey)
	}
	s.mu.Unlock()
	if !ok || batch == nil || len(batch.msg.Attachments) == 0 {
		return msg
	}
	merged := msg
	combined := make([]InboundAttachment, 0, len(batch.msg.Attachments)+len(msg.Attachments))
	combined = append(combined, batch.msg.Attachments...)
	combined = append(combined, msg.Attachments...)
	merged.Attachments = combined
	if strings.TrimSpace(merged.ContextToken) == "" {
		merged.ContextToken = batch.msg.ContextToken
	}
	return merged
}

func (s *Service) discardPendingMediaBatch(chatKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if batch, ok := s.mediaBatches[chatKey]; ok && batch != nil {
		if batch.timer != nil {
			batch.timer.Stop()
		}
		delete(s.mediaBatches, chatKey)
	}
}

func (s *Service) flushMediaBatch(chatKey string, expectedSeq uint64) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	batch, ok := s.mediaBatches[chatKey]
	if !ok || batch == nil || batch.seq != expectedSeq {
		s.mu.Unlock()
		return
	}
	delete(s.mediaBatches, chatKey)
	msg := batch.msg
	s.wg.Add(1)
	s.mu.Unlock()

	defer s.wg.Done()
	s.dispatchInboundMessage(s.parentCtx, msg)
}

func (s *Service) dispatchInboundMessage(ctx context.Context, msg InboundMessage) {
	chatKey := targetKey(msg.Channel, msg.TargetID)
	chatMu := s.chatDispatchLock(chatKey)
	chatMu.Lock()
	defer chatMu.Unlock()

	text := strings.TrimSpace(msg.Text)
	if text == "" && len(msg.Attachments) == 0 {
		return
	}

	// Resolve routing: explicit binding (Bot or active session) -> default Bot -> legacy default session.
	sessionKey, pendingBotRef := s.resolveInboundTarget(msg.Channel, msg.TargetID)
	var imageTriage *decision.ImageTriageVerdict
	if sessionKey == "" && pendingBotRef == "" {
		imageTriage = s.triageInboundImages(ctx, msg, true)
		if imageTriage != nil && imageTriage.SuggestedBotID != "" && imageTriage.SuggestedBotConfidence >= imImageAutoRouteConfidence && s.options.BotDispatcher != nil {
			// High-confidence multimodal Bot match: auto-dispatch cleanly!
			pendingBotRef = imageTriage.SuggestedBotID
		} else {
			reply := s.buildUnboundHelpText(ctx, msg)
			if header := formatUnboundImageTriageHeader(imageTriage); header != "" {
				reply = header + "\n\n" + reply
			}
			_ = s.replyToInbound(ctx, msg, reply)
			summary := truncateRunes(text, 80) + "（未绑定 Bot 或会话，已下发列表）"
			if imageTriage != nil {
				summary = fmt.Sprintf("[图片:%s] %s", imageTriage.CategoryLabel, summary)
			}
			s.appendLog(MessageLogEntry{
				Direction: "inbound",
				Channel:   msg.Channel,
				TargetID:  msg.TargetID,
				Kind:      "command",
				Summary:   summary,
				Status:    "ok",
			})
			return
		}
	} else if len(msg.Attachments) > 0 {
		imageTriage = s.triageInboundImages(ctx, msg, false)
	}

	// Save any inbound images/files as real Astrorder attachments.
	attachmentStrIDs := make([]string, 0, len(msg.Attachments))
	attachmentIDs := make([]any, 0, len(msg.Attachments))
	for _, att := range msg.Attachments {
		id, err := s.saveInboundAttachment(ctx, att)
		if err == nil && id != "" {
			attachmentStrIDs = append(attachmentStrIDs, id)
			attachmentIDs = append(attachmentIDs, id)
		}
	}

	submitText := text
	if submitText == "" && len(attachmentIDs) > 0 {
		if imageTriage != nil && imageTriage.CategoryLabel != "" {
			submitText = fmt.Sprintf("（来自 %s 的图片附件 · 视觉分类：%s）", channelDisplayName(msg.Channel), imageTriage.CategoryLabel)
		} else {
			submitText = fmt.Sprintf("（来自 %s 的图片/文件附件）", channelDisplayName(msg.Channel))
		}
	}
	if imageTriage != nil && imageTriage.HasClearSecret {
		submitText = "[星序视觉安全提示：附带图片疑似包含明文密钥/令牌/密码，分析与回复时请务必脱敏]\n" + submitText
		_ = s.replyToInbound(ctx, msg, "⚠️ 敏感图片提醒：检测到附带图片疑似包含明文密钥、令牌或密码，已提示会话注意脱敏处理。")
	}

	// Bot-bound chat with no active session yet (freshly bound, right after /new, or multimodal auto-routed) -> spawn clean session!
	if sessionKey == "" && pendingBotRef != "" {
		res, err := s.spawnAndBindBotSession(ctx, msg, pendingBotRef, submitText, truncateRunes(submitText, 32), attachmentStrIDs)
		if err != nil {
			_ = s.replyToInbound(ctx, msg, "新建 Bot 会话失败："+err.Error())
			s.appendLog(MessageLogEntry{
				Direction: "inbound",
				Channel:   msg.Channel,
				TargetID:  msg.TargetID,
				Kind:      "text",
				Summary:   truncateRunes(submitText, 80),
				Status:    "error",
				Error:     err.Error(),
			})
			return
		}
		botLabel := firstNonEmpty(res.BotName, pendingBotRef)
		if imageTriage != nil && imageTriage.SuggestedBotID != "" && imageTriage.SuggestedBotConfidence >= imImageAutoRouteConfidence {
			_ = s.replyToInbound(ctx, msg, fmt.Sprintf("📷 已识别图片类型【%s】，自动派单给「%s」开启新会话处理，完成后将自动回复。", imageTriage.CategoryLabel, botLabel))
		} else {
			_ = s.replyToInbound(ctx, msg, fmt.Sprintf("🆕 已为「%s」开启新会话并开始执行，完成后将自动回复。", botLabel))
		}
		kind := "text"
		if len(attachmentStrIDs) > 0 {
			kind = "image"
		}
		summaryPrefix := fmt.Sprintf("[新建 %s]", botLabel)
		if imageTriage != nil && imageTriage.CategoryLabel != "" {
			summaryPrefix = fmt.Sprintf("[新建 %s · %s]", botLabel, imageTriage.CategoryLabel)
		}
		s.appendLog(MessageLogEntry{
			Direction:  "inbound",
			Channel:    msg.Channel,
			TargetID:   msg.TargetID,
			Kind:       kind,
			Summary:    fmt.Sprintf("%s %s", summaryPrefix, truncateRunes(submitText, 64)),
			SessionKey: res.SessionKey,
			Status:     "ok",
		})
		return
	}

	if s.options.SessionSubmit == nil {
		_ = s.replyToInbound(ctx, msg, "星序会话投递服务未就绪，请稍后重试。")
		return
	}

	parts := strings.SplitN(sessionKey, "::", 2)
	if len(parts) != 2 {
		_ = s.replyToInbound(ctx, msg, "绑定的会话格式无效，请发送 /new 开启新会话，或发 /sessions 重新选择。")
		return
	}

	cmdID := "im-" + randomHexBytes(8)
	prevRoute, hadPrevRoute := s.snapshotPendingReply(sessionKey)
	// Record reply route + pre-submit history baseline before submitting so fast
	// completions still route back and stale historical replies are never echoed.
	s.registerPendingReply(ctx, sessionKey, msg, cmdID, true)

	_, err := s.options.SessionSubmit(ctx, map[string]any{
		"id":             cmdID,
		"agent_id":       parts[0],
		"session_id":     parts[1],
		"action":         "send",
		"text":           submitText,
		"attachment_ids": attachmentIDs,
		"target_id":      nil,
	})
	if err != nil {
		s.clearPendingReplyIfMatch(sessionKey, cmdID)
		if isTransientBusyOrLoadingSubmitError(ctx, err) {
			queuedCmdID := "im-q-" + randomHexBytes(6)
			s.registerPendingReply(ctx, sessionKey, msg, queuedCmdID, true)
			_, qErr := s.options.SessionSubmit(ctx, map[string]any{
				"id":             queuedCmdID,
				"agent_id":       parts[0],
				"session_id":     parts[1],
				"action":         "enqueue",
				"text":           submitText,
				"attachment_ids": attachmentIDs,
				"target_id":      nil,
			})
			if qErr == nil {
				_ = s.replyToInbound(ctx, msg, "⏳ 当前会话正在加载/执行中，已自动将这条消息加入排队，上一条完成后会继续处理并回复。")
				kind := "text"
				if len(attachmentIDs) > 0 {
					kind = "image"
				}
				s.appendLog(MessageLogEntry{
					Direction:  "inbound",
					Channel:    msg.Channel,
					TargetID:   msg.TargetID,
					Kind:       kind,
					Summary:    "[自动排队] " + truncateRunes(submitText, 72),
					SessionKey: sessionKey,
					Status:     "ok",
				})
				return
			}
			s.clearPendingReplyIfMatch(sessionKey, queuedCmdID)
			err = fmt.Errorf("%v（自动入队失败：%v）", err, qErr)
		}
		if hadPrevRoute {
			s.restorePendingReplyIfEmpty(sessionKey, prevRoute)
		}
		_ = s.replyToInbound(ctx, msg, "投递到星序会话失败："+err.Error())
		s.appendLog(MessageLogEntry{
			Direction:  "inbound",
			Channel:    msg.Channel,
			TargetID:   msg.TargetID,
			Kind:       "text",
			Summary:    truncateRunes(submitText, 80),
			SessionKey: sessionKey,
			Status:     "error",
			Error:      err.Error(),
		})
		return
	}

	kind := "text"
	if len(attachmentIDs) > 0 {
		kind = "image"
	}
	s.appendLog(MessageLogEntry{
		Direction:  "inbound",
		Channel:    msg.Channel,
		TargetID:   msg.TargetID,
		Kind:       kind,
		Summary:    truncateRunes(submitText, 80),
		SessionKey: sessionKey,
		Status:     "ok",
	})
}

func isTransientBusyOrLoadingSubmitError(ctx context.Context, err error) bool {
	if err == nil || (ctx != nil && ctx.Err() != nil) {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	for _, needle := range []string{
		"already being loaded",
		"session is loading",
		"already loading",
		"queued send requires an idle session",
		"attachments must be queued",
		"session is busy",
		"already running",
		"turn in progress",
		"first handoff delivery is unconfirmed",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func isGroupInboundMessage(msg InboundMessage) bool {
	target := strings.TrimSpace(msg.TargetID)
	if strings.EqualFold(strings.TrimSpace(msg.ChatType), "group") {
		return true
	}
	if strings.HasPrefix(target, "group:") {
		return true
	}
	if msg.Channel == ChannelTelegram && strings.HasPrefix(target, "-") {
		return true
	}
	return false
}

func (s *Service) isSenderAllowedLocked(msg InboundMessage) bool {
	sender := strings.TrimSpace(msg.SenderID)
	target := strings.TrimSpace(msg.TargetID)
	isGroup := isGroupInboundMessage(msg)

	var list []string
	switch msg.Channel {
	case ChannelWeChat:
		list = s.config.WeChat.AllowedUsers
	case ChannelDingTalk:
		list = s.config.DingTalk.AllowedSenders
	case ChannelTelegram:
		list = s.config.Telegram.AllowedChatIDs
	}
	if len(list) > 0 {
		for _, item := range list {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			if trimmed == "*" || trimmed == target || (sender != "" && (trimmed == sender || trimmed == "user:"+sender)) {
				return true
			}
		}
		return false
	}

	// Secure default when allowlist is empty: never allow arbitrary strangers.
	switch msg.Channel {
	case ChannelWeChat:
		def := strings.TrimSpace(s.config.WeChat.DefaultUserID)
		if def != "" {
			if sender != "" {
				return sender == def
			}
			return target == def
		}
		if !isGroup && target != "" {
			if _, bound := s.bindings[targetKey(ChannelWeChat, target)]; bound {
				return true
			}
		}
		return false
	case ChannelDingTalk:
		if isGroup {
			return false
		}
		def := strings.TrimSpace(s.config.DingTalk.DefaultTarget)
		if def != "" && (def == target || (sender != "" && (def == sender || def == "user:"+sender))) {
			return true
		}
		if target != "" {
			if _, bound := s.bindings[targetKey(ChannelDingTalk, target)]; bound {
				return true
			}
		}
		return false
	case ChannelTelegram:
		if isGroup {
			return false
		}
		def := strings.TrimSpace(s.config.Telegram.DefaultChatID)
		if def != "" && def == target && (sender == "" || sender == def) {
			return true
		}
		if target != "" {
			if _, bound := s.bindings[targetKey(ChannelTelegram, target)]; bound {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// isPrivilegedSenderAllowed verifies that high-risk slash commands (/approve, /ok, /reject, /no, /get, /file)
// are issued by an individually authorized sender rather than inherited from a group chat ID allowlist.
func (s *Service) isPrivilegedSenderAllowed(msg InboundMessage) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.isSenderAllowedLocked(msg) {
		return false
	}
	sender := strings.TrimSpace(msg.SenderID)
	target := strings.TrimSpace(msg.TargetID)
	isGroup := isGroupInboundMessage(msg)
	if !isGroup && (sender == "" || sender == target || "user:"+sender == target) {
		return true
	}
	if sender == "" {
		return false
	}
	var list []string
	switch msg.Channel {
	case ChannelWeChat:
		list = s.config.WeChat.AllowedUsers
		if len(list) == 0 {
			def := strings.TrimSpace(s.config.WeChat.DefaultUserID)
			return def != "" && sender == def
		}
	case ChannelDingTalk:
		list = s.config.DingTalk.AllowedSenders
	case ChannelTelegram:
		list = s.config.Telegram.AllowedChatIDs
	}
	for _, item := range list {
		trimmed := strings.TrimSpace(item)
		if trimmed == "*" || trimmed == sender || trimmed == "user:"+sender {
			return true
		}
	}
	return false
}

func (s *Service) resolveBoundSessionKey(channel, targetID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.bindings[targetKey(channel, targetID)]; ok {
		if sk := strings.TrimSpace(b.SessionKey); sk != "" {
			return sk
		}
		// Explicitly bound to a Bot awaiting a fresh session (/new): do NOT fall back to legacy DefaultSessionKey!
		if strings.TrimSpace(b.BotID) != "" {
			return ""
		}
	}
	if strings.TrimSpace(s.config.Settings.DefaultBotID) != "" {
		return ""
	}
	return strings.TrimSpace(s.config.Settings.DefaultSessionKey)
}

func (s *Service) resolveInboundTarget(channel, targetID string) (sessionKey, botRef string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.bindings[targetKey(channel, targetID)]; ok {
		if sk := strings.TrimSpace(b.SessionKey); sk != "" {
			return sk, strings.TrimSpace(b.BotID)
		}
		if bid := strings.TrimSpace(b.BotID); bid != "" {
			return "", bid
		}
	}
	if defBot := strings.TrimSpace(s.config.Settings.DefaultBotID); defBot != "" {
		return "", defBot
	}
	return strings.TrimSpace(s.config.Settings.DefaultSessionKey), ""
}

func (s *Service) getChatBinding(channel, targetID string) (ChatBinding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bindings[targetKey(channel, targetID)]
	return b, ok
}

func (s *Service) resolveChatBot(ctx context.Context, channel, targetID string) *BotInfo {
	if b, ok := s.getChatBinding(channel, targetID); ok {
		if strings.TrimSpace(b.BotID) != "" {
			if bot, err := s.findBot(ctx, b.BotID); err == nil && bot != nil {
				return bot
			}
			return &BotInfo{
				ID:        b.BotID,
				Slug:      b.BotSlug,
				Name:      firstNonEmpty(b.BotName, b.BotSlug, b.BotID),
				Workspace: b.BotWorkspace,
			}
		}
		if strings.TrimSpace(b.SessionKey) != "" {
			if matched := s.matchBotForSession(ctx, b.SessionKey); matched != nil {
				return matched
			}
		}
	}
	s.mu.Lock()
	defBotID := strings.TrimSpace(s.config.Settings.DefaultBotID)
	defSessKey := strings.TrimSpace(s.config.Settings.DefaultSessionKey)
	s.mu.Unlock()
	if defBotID != "" {
		if bot, err := s.findBot(ctx, defBotID); err == nil && bot != nil {
			return bot
		}
		return &BotInfo{ID: defBotID, Name: defBotID}
	}
	if defSessKey != "" {
		return s.matchBotForSession(ctx, defSessKey)
	}
	return nil
}

func (s *Service) spawnAndBindBotSession(
	ctx context.Context,
	msg InboundMessage,
	botRef string,
	prompt string,
	title string,
	attachmentIDs []string,
) (*BotDispatchResult, error) {
	if s.options.BotDispatcher == nil {
		return nil, fmt.Errorf("当前未启用 Bot 派单能力")
	}
	res, err := s.options.BotDispatcher.DispatchBot(ctx, BotDispatchRequest{
		OperationID:   "im-bot-" + randomHexBytes(6),
		Bot:           botRef,
		Prompt:        prompt,
		Title:         title,
		AttachmentIDs: attachmentIDs,
	})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("Bot 派单未返回会话信息")
	}
	if strings.TrimSpace(res.SessionKey) != "" {
		s.registerPendingReply(ctx, res.SessionKey, msg, "", false)
		key := targetKey(msg.Channel, msg.TargetID)
		sessTitle := firstNonEmpty(strings.TrimSpace(res.SessionTitle), s.lookupSessionTitle(ctx, res.SessionKey), strings.TrimSpace(title))
		botID := strings.TrimSpace(res.BotID)
		botSlug := strings.TrimSpace(res.BotSlug)
		botName := strings.TrimSpace(res.BotName)
		botWorkspace := strings.TrimSpace(res.BotWorkspace)
		if botID == "" || botSlug == "" || botWorkspace == "" {
			if found, fErr := s.findBot(ctx, firstNonEmpty(botID, botRef)); fErr == nil && found != nil {
				botID = firstNonEmpty(botID, found.ID)
				botSlug = firstNonEmpty(botSlug, found.Slug)
				botName = firstNonEmpty(botName, found.Name)
				botWorkspace = firstNonEmpty(botWorkspace, found.Workspace)
			}
		}
		s.mu.Lock()
		displayName := ""
		if t, ok := s.targets[key]; ok {
			displayName = t.DisplayName
		}
		s.bindings[key] = ChatBinding{
			Key:          key,
			Channel:      strings.ToLower(strings.TrimSpace(msg.Channel)),
			TargetID:     strings.TrimSpace(msg.TargetID),
			DisplayName:  displayName,
			BotID:        firstNonEmpty(botID, botRef),
			BotSlug:      botSlug,
			BotName:      firstNonEmpty(botName, botSlug, botRef),
			BotWorkspace: botWorkspace,
			SessionKey:   strings.TrimSpace(res.SessionKey),
			SessionTitle: sessTitle,
			UpdatedAt:    nowISO(),
		}
		s.persistStateLocked()
		s.mu.Unlock()
	}
	return res, nil
}

func (s *Service) replyToInbound(ctx context.Context, msg InboundMessage, text string) error {
	_, err := s.deliverToChannel(ctx, msg.Channel, msg.TargetID, msg.ContextToken, SendKindText, text, "", "", nil, false)
	return err
}

func (s *Service) saveInboundAttachment(ctx context.Context, att InboundAttachment) (string, error) {
	if s.options.Store == nil || strings.TrimSpace(s.options.AttachmentsDir) == "" || len(att.Data) == 0 {
		return "", nil
	}
	if err := os.MkdirAll(s.options.AttachmentsDir, 0o700); err != nil {
		return "", err
	}
	id := randomHexBytes(16)
	storageID := randomHexBytes(16)
	storageName := storageID + ".blob"
	fullPath := filepath.Join(s.options.AttachmentsDir, storageName)
	if err := os.WriteFile(fullPath, att.Data, 0o600); err != nil {
		return "", err
	}
	name := filepath.Base(strings.TrimSpace(att.FileName))
	if name == "" || name == "." || name == "/" {
		name = "im-attachment.bin"
	}
	mt := strings.TrimSpace(att.MediaType)
	if detected := attachments.SniffImageMediaType(att.Data); detected != "" && (mt == "" || strings.HasPrefix(strings.ToLower(mt), "image/") || strings.EqualFold(mt, "application/octet-stream")) {
		mt = detected
	}
	if mt == "" {
		mt = http.DetectContentType(att.Data)
	}
	_, err := s.options.Store.AddAttachment(ctx, map[string]any{
		"id":           id,
		"name":         name,
		"media_type":   mt,
		"size":         int64(len(att.Data)),
		"storage_name": storageName,
		"source_path":  nil,
	})
	if err != nil {
		_ = os.Remove(fullPath)
		return "", err
	}
	if s.options.EventPub != nil {
		_ = s.options.EventPub.Publish(ctx, "attachment.created", map[string]any{
			"id": id, "name": name, "size": int64(len(att.Data)),
		})
	}
	return id, nil
}

func (s *Service) flushPendingWeChatPushes(ctx context.Context, userID, contextToken string, items []PendingPush) {
	client, err := s.buildWeChatClient(ctx)
	if err != nil {
		return
	}
	for _, item := range items {
		var sendErr error
		switch item.Kind {
		case SendKindImage, SendKindQR:
			sendErr = client.SendImage(ctx, userID, contextToken, item.Data, item.Caption)
		case SendKindVideo:
			sendErr = client.SendVideo(ctx, userID, contextToken, item.FileName, item.Data, item.Caption)
		case SendKindFile:
			sendErr = client.SendFile(ctx, userID, contextToken, item.FileName, item.Data, item.Caption)
		default:
			sendErr = client.SendText(ctx, userID, contextToken, item.Text)
		}
		status := "ok"
		errStr := ""
		if sendErr != nil {
			status = "error"
			errStr = sendErr.Error()
		}
		s.appendLog(MessageLogEntry{
			Direction: "outbound",
			Channel:   ChannelWeChat,
			TargetID:  userID,
			Kind:      item.Kind,
			Summary:   "自动补发暂存消息：" + truncateRunes(firstNonEmpty(item.Caption, item.Text, item.FileName, item.Kind), 60),
			Status:    status,
			Error:     errStr,
		})
	}
}

// ---------------------------------------------------------------------------
// Real-Time EventHub Listener (Reply Forwarding + Global Notifications)
// ---------------------------------------------------------------------------

func (s *Service) runEventLoop(ctx context.Context, ch <-chan *store.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev == nil {
				continue
			}
			switch ev.Type {
			case "message.upsert", "message.delta":
				s.handleLiveMessageEvent(ev)
			case "notification.created":
				s.handleNotificationEvent(ctx, ev)
			}
		}
	}
}

func (s *Service) registerPendingReply(ctx context.Context, sessionKey string, msg InboundMessage, cmdID string, captureBaseline bool) {
	var baseline assistantReplySnapshot
	var hasBaseline bool
	if captureBaseline {
		if parts := strings.SplitN(sessionKey, "::", 2); len(parts) == 2 {
			baseline, hasBaseline = s.snapshotReplyBaseline(ctx, parts[0], parts[1])
		}
	}
	s.mu.Lock()
	s.pendingReplies[sessionKey] = pendingReplyRoute{
		Channel:      msg.Channel,
		TargetID:     msg.TargetID,
		ContextToken: msg.ContextToken,
		CreatedAt:    time.Now(),
		CommandID:    cmdID,
		Baseline:     baseline,
		HasBaseline:  hasBaseline,
	}
	s.mu.Unlock()
}

// HasPendingIMReply reports whether (agentID, sessionID) currently has an active
// IM-originated turn awaiting reply delivery back to WeChat / DingTalk / Telegram.
func (s *Service) HasPendingIMReply(agentID, sessionID, turnID string) bool {
	if s == nil {
		return false
	}
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	if aid == "" || sid == "" {
		return false
	}
	sKey := aid + "::" + sid
	tid := strings.TrimSpace(turnID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.pluginEnabled {
		return false
	}
	r, ok := s.pendingReplies[sKey]
	if !ok {
		return false
	}
	if time.Since(r.CreatedAt) > pendingReplyTTL {
		delete(s.pendingReplies, sKey)
		return false
	}
	if r.CommandID != "" && tid != "" && strings.HasPrefix(tid, "im-") && tid != r.CommandID {
		return false
	}
	return true
}

func (s *Service) clearPendingReplyIfMatch(sessionKey, cmdID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.pendingReplies[sessionKey]; ok && (cmdID == "" || cur.CommandID == cmdID) {
		delete(s.pendingReplies, sessionKey)
	}
}

func (s *Service) snapshotPendingReply(sessionKey string) (pendingReplyRoute, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.pendingReplies[sessionKey]
	if !ok || time.Since(r.CreatedAt) > pendingReplyTTL {
		return pendingReplyRoute{}, false
	}
	return r, true
}

func (s *Service) restorePendingReplyIfEmpty(sessionKey string, route pendingReplyRoute) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.pendingReplies[sessionKey]; !exists && time.Since(route.CreatedAt) <= pendingReplyTTL {
		s.pendingReplies[sessionKey] = route
	}
}

func (s *Service) handleLiveMessageEvent(ev *store.Event) {
	data := ev.Data
	if data == nil {
		return
	}
	role, _ := data["role"].(string)
	if role != "assistant" {
		return
	}
	kind, _ := data["kind"].(string)
	if !isForwardableAssistantKind(kind) {
		return
	}
	rawText, _ := data["text"].(string)
	if ev.Type == "message.upsert" && strings.TrimSpace(rawText) == "" {
		return
	}
	if ev.Type == "message.delta" && rawText == "" {
		return
	}
	agentID, _ := data["agent_id"].(string)
	sessionID, _ := data["session_id"].(string)
	if agentID == "" {
		agentID = ev.AgentID
	}
	if sessionID == "" {
		sessionID = ev.SessionID
	}
	if agentID == "" || sessionID == "" {
		return
	}
	sKey := agentID + "::" + sessionID
	msgID, _ := data["id"].(string)
	msgID = strings.TrimSpace(msgID)
	if msgID == "" {
		msgID = "_live"
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.pluginEnabled || s.closed {
		return
	}
	route, ok := s.pendingReplies[sKey]
	if !ok {
		return
	}
	if time.Since(route.CreatedAt) > pendingReplyTTL {
		delete(s.pendingReplies, sKey)
		return
	}
	if route.LiveByID == nil {
		route.LiveByID = map[string]string{}
	}
	if ev.Type == "message.delta" {
		route.LiveByID[msgID] += rawText
	} else {
		route.LiveByID[msgID] = rawText
	}
	if strings.TrimSpace(route.LiveByID[msgID]) != "" {
		route.LiveMsgID = msgID
	}
	s.pendingReplies[sKey] = route
}

func (s *Service) handleNotificationEvent(ctx context.Context, ev *store.Event) {
	if !s.isPluginEnabled() {
		return
	}
	data := ev.Data
	if data == nil {
		return
	}
	kind, _ := data["kind"].(string)
	title, _ := data["title"].(string)
	message, _ := data["message"].(string)
	errDetail, _ := data["error"].(string)
	source, _ := data["source"].(string)
	turnID, _ := data["turn_id"].(string)
	agentID, _ := data["agent_id"].(string)
	sessionID, _ := data["session_id"].(string)
	if agentID == "" {
		agentID = ev.AgentID
	}
	if sessionID == "" {
		sessionID = ev.SessionID
	}
	sKey := ""
	if agentID != "" && sessionID != "" {
		sKey = agentID + "::" + sessionID
	}

	isTurnTerminal := (kind == "task_completed" || kind == "task_failed") && source != "task.upsert"

	// 1. Check if this session has a pending IM reply route!
	var route pendingReplyRoute
	var liveReply string
	var hasRoute bool
	var policy NotificationPolicy
	var autoImages bool
	s.mu.Lock()
	policy = s.config.Settings.Notifications
	autoImages = s.config.Settings.AutoForwardImages
	if sKey != "" {
		if r, ok := s.pendingReplies[sKey]; ok {
			if time.Since(r.CreatedAt) > pendingReplyTTL {
				delete(s.pendingReplies, sKey)
			} else if isTurnTerminal && source == "command.upsert" && r.CommandID != "" && turnID != "" && turnID != r.CommandID {
				// Ignore terminal receipts belonging to an earlier command (e.g. while a /queue command is still pending).
			} else if kind == "approval_pending" || isTurnTerminal {
				route = r
				liveReply = r.latestLiveReply()
				hasRoute = true
				if isTurnTerminal {
					delete(s.pendingReplies, sKey)
				}
			}
		}
	}
	s.mu.Unlock()

	if hasRoute {
		if kind == "approval_pending" {
			_ = s.sendTextDirect(ctx, route.Channel, route.TargetID, route.ContextToken,
				fmt.Sprintf("【等待确认】%s\n%s\n请在星序客户端确认操作。", firstNonEmpty(title, "操作等待审批"), message))
			return
		}
		if isTurnTerminal {
			replyText, imagePaths := s.resolvePendingTurnReply(ctx, agentID, sessionID, kind, title, message, errDetail, route, liveReply)
			_, _ = s.deliverToChannel(ctx, route.Channel, route.TargetID, route.ContextToken, SendKindText, replyText, "", "", nil, true)
			if autoImages && len(imagePaths) > 0 {
				ws, connID := s.lookupSessionWorkspace(ctx, agentID, sessionID)
				for _, p := range imagePaths {
					if data, name, err := s.readWorkspaceFile(ctx, ws, connID, sessionID, p, maxImageBytes); err == nil && len(data) > 0 {
						_, _ = s.deliverToChannel(ctx, route.Channel, route.TargetID, route.ContextToken, SendKindImage, "", "", name, data, true)
					}
				}
			}
			return
		}
	}

	// 2. Global proactive notification forwarding (when opted in).
	if skip, _ := data["skip_im_forward"].(bool); skip {
		return
	}
	if !policy.IsEnabled() {
		return
	}
	shouldPush := (kind == "approval_pending" && policy.ForwardApprovals) ||
		(kind == "task_completed" && policy.ForwardCompletions) ||
		(kind == "task_failed" && policy.ForwardFailures)
	if !shouldPush {
		return
	}
	channels := s.resolveNotificationChannels(ctx)
	if len(channels) == 0 {
		return
	}
	sessionTitle := firstNonEmpty(s.lookupSessionTitle(ctx, sKey), sessionID)
	headerTag := "【星序提醒】"
	patrolAlert, _ := data["patrol_alert"].(bool)
	if s.options.Store != nil && kind != "approval_pending" && !patrolAlert {
		gateCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		verdict, gErr := decision.EvaluateNotificationUrgency(gateCtx, s.options.Store, decision.NotificationGateRequest{
			Kind:         kind,
			Source:       source,
			Title:        title,
			SessionTitle: sessionTitle,
			Message:      message,
			HTTPClient:   s.options.HTTPClient,
		})
		cancel()
		if gErr == nil && verdict != nil {
			if verdict.ShouldDrop {
				s.appendLog(MessageLogEntry{
					Direction:  "outbound",
					Channel:    strings.Join(channels, ","),
					Kind:       "notification",
					Summary:    "[降噪跳过] " + truncateRunes(firstNonEmpty(title, message), 72),
					SessionKey: sKey,
					Status:     "suppressed",
				})
				return
			}
			if verdict.IsUrgent {
				headerTag = "🚨【紧急告警】"
			}
		}
	} else if patrolAlert {
		headerTag = "🚨【巡检异常】"
	}
	body := fmt.Sprintf("%s%s\n会话：%s\n%s", headerTag, firstNonEmpty(title, kind), sessionTitle, strings.TrimSpace(message))
	for _, ch := range channels {
		_, _ = s.Send(ctx, SendRequest{
			Channel:     ch,
			Kind:        SendKindText,
			Text:        strings.TrimSpace(body),
			QueueOnMiss: false,
		})
	}
}

var markdownLocalImageRE = regexp.MustCompile(`!\[[^\]]*\]\(([^)\s]+)\)`)

type assistantCandidate struct {
	ID             string
	Text           string
	CreatedAt      string
	AssistantCount int
	HasUserAfter   bool
}

func isForwardableAssistantKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "message", "text", "answer", "response":
		return true
	default:
		return false
	}
}

func findLatestAssistantMessage(msgs []map[string]any) (assistantCandidate, bool) {
	var cand assistantCandidate
	lastIdx := -1
	count := 0
	for i, m := range msgs {
		role, _ := m["role"].(string)
		if role != "assistant" {
			continue
		}
		kind, _ := m["kind"].(string)
		if !isForwardableAssistantKind(kind) {
			continue
		}
		text, _ := m["text"].(string)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		count++
		lastIdx = i
		id, _ := m["id"].(string)
		createdAt, _ := m["created_at"].(string)
		cand = assistantCandidate{
			ID:        strings.TrimSpace(id),
			Text:      text,
			CreatedAt: strings.TrimSpace(createdAt),
		}
	}
	if lastIdx < 0 {
		return assistantCandidate{}, false
	}
	cand.AssistantCount = count
	for j := lastIdx + 1; j < len(msgs); j++ {
		role, _ := msgs[j]["role"].(string)
		if role == "user" {
			cand.HasUserAfter = true
			break
		}
	}
	return cand, true
}

func isFreshAssistantCandidate(cand assistantCandidate, baseline assistantReplySnapshot, hasBaseline bool) bool {
	if cand.HasUserAfter {
		return false
	}
	if !hasBaseline || baseline.Empty {
		return true
	}
	if baseline.ID != "" && cand.ID != "" {
		return cand.ID != baseline.ID || cand.Text != baseline.Text
	}
	if baseline.CreatedAt != "" && cand.CreatedAt != "" && cand.CreatedAt != baseline.CreatedAt {
		return true
	}
	if cand.Text != baseline.Text {
		return true
	}
	if cand.AssistantCount > baseline.AssistantCount {
		return true
	}
	return false
}

func extractMarkdownLocalImages(text string) []string {
	var imgs []string
	for _, match := range markdownLocalImageRE.FindAllStringSubmatch(text, 4) {
		if len(match) < 2 {
			continue
		}
		ref := strings.TrimSpace(match[1])
		if strings.HasPrefix(ref, "file://") {
			ref = strings.TrimPrefix(ref, "file://")
		}
		if !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") && !strings.HasPrefix(ref, "data:") {
			imgs = append(imgs, ref)
		}
	}
	return imgs
}

func (s *Service) snapshotReplyBaseline(ctx context.Context, agentID, sessionID string) (assistantReplySnapshot, bool) {
	if s.options.HistoryReader == nil || agentID == "" || sessionID == "" {
		return assistantReplySnapshot{}, false
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	msgs, err := s.options.HistoryReader(readCtx, agentID, sessionID, 12)
	if err != nil {
		return assistantReplySnapshot{}, false
	}
	cand, ok := findLatestAssistantMessage(msgs)
	if !ok {
		return assistantReplySnapshot{Empty: true}, true
	}
	return assistantReplySnapshot{
		ID:             cand.ID,
		Text:           cand.Text,
		CreatedAt:      cand.CreatedAt,
		AssistantCount: cand.AssistantCount,
	}, true
}

func (s *Service) retryDelays() []time.Duration {
	if s.historyRetryDelays != nil {
		return s.historyRetryDelays
	}
	return []time.Duration{150 * time.Millisecond, 250 * time.Millisecond, 400 * time.Millisecond}
}

func (s *Service) resolvePendingTurnReply(
	ctx context.Context,
	agentID, sessionID, kind, title, message, errDetail string,
	route pendingReplyRoute,
	liveReply string,
) (string, []string) {
	if kind == "task_failed" {
		header := fmt.Sprintf("【%s】%s", firstNonEmpty(strings.TrimSpace(title), "会话未完成"), strings.TrimSpace(message))
		header = strings.TrimSpace(header)
		if errText := strings.TrimSpace(errDetail); errText != "" && !strings.Contains(header, errText) {
			header += "\n错误：" + errText
		}
		if liveReply != "" && !strings.Contains(header, liveReply) {
			header += "\n" + liveReply
		}
		return header, nil
	}

	if replyText, imgs := s.extractFreshAssistantReply(ctx, agentID, sessionID, route.Baseline, route.HasBaseline); replyText != "" {
		return replyText, imgs
	}
	if liveReply != "" {
		return liveReply, extractMarkdownLocalImages(liveReply)
	}

	if route.HasBaseline && s.options.HistoryReader != nil {
		for _, delay := range s.retryDelays() {
			if delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return s.emptyTurnReplyFallback(title, message), nil
				case <-timer.C:
				}
			}
			if replyText, imgs := s.extractFreshAssistantReply(ctx, agentID, sessionID, route.Baseline, route.HasBaseline); replyText != "" {
				return replyText, imgs
			}
		}
	}

	return s.emptyTurnReplyFallback(title, message), nil
}

func (s *Service) emptyTurnReplyFallback(title, message string) string {
	hdr := firstNonEmpty(strings.TrimSpace(title), "会话已结束")
	msgText := strings.TrimSpace(message)
	if msgText != "" {
		return fmt.Sprintf("【%s】%s（未获取到本轮新回复，请在星序客户端查看会话详情）", hdr, msgText)
	}
	return fmt.Sprintf("【%s】未获取到本轮新回复，请在星序客户端查看会话详情。", hdr)
}

func (s *Service) extractFreshAssistantReply(
	ctx context.Context,
	agentID, sessionID string,
	baseline assistantReplySnapshot,
	hasBaseline bool,
) (string, []string) {
	if s.options.HistoryReader == nil || agentID == "" || sessionID == "" {
		return "", nil
	}
	msgs, err := s.options.HistoryReader(ctx, agentID, sessionID, 12)
	if err != nil {
		return "", nil
	}
	cand, ok := findLatestAssistantMessage(msgs)
	if !ok || !isFreshAssistantCandidate(cand, baseline, hasBaseline) {
		return "", nil
	}
	return cand.Text, extractMarkdownLocalImages(cand.Text)
}

func (s *Service) extractLatestAssistantReply(ctx context.Context, agentID, sessionID string) (string, []string) {
	return s.extractFreshAssistantReply(ctx, agentID, sessionID, assistantReplySnapshot{}, false)
}

func (s *Service) lookupSessionWorkspace(ctx context.Context, agentID, sessionID string) (string, string) {
	if s.options.Store == nil || agentID == "" || sessionID == "" {
		return "", ""
	}
	row, err := s.options.Store.GetSession(ctx, agentID, sessionID)
	if err != nil || row == nil {
		return "", ""
	}
	ws, _ := row["workspace"].(string)
	connID, _ := row["connection_id"].(string)
	return strings.TrimSpace(ws), strings.TrimSpace(connID)
}

// ---------------------------------------------------------------------------
// Unified Outbound Send (Text / Image / QR Code / File)
// ---------------------------------------------------------------------------

// Send dispatches text, image, generated/loaded QR code, or file to one or all configured IM channels.
func (s *Service) Send(ctx context.Context, req SendRequest) (*SendResult, error) {
	if !s.isPluginEnabled() {
		return nil, ErrDisabled
	}
	hasMediaSource := strings.TrimSpace(req.FilePath) != "" ||
		strings.TrimSpace(req.AttachmentID) != "" ||
		strings.TrimSpace(req.SourceURL) != "" ||
		strings.TrimSpace(req.DataBase64) != "" ||
		strings.TrimSpace(req.ImageURL) != ""

	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		switch {
		case strings.TrimSpace(req.Content) != "":
			kind = SendKindQR
		case hasMediaSource:
			kind = SendKindAuto
		default:
			kind = SendKindText
		}
	}

	var channels []string
	var err error
	if req.ProactiveNotification {
		channels, err = s.resolveProactiveNotificationChannels(ctx, req.Channel)
	} else {
		channels, err = s.resolveTargetChannels(ctx, req.Channel)
	}
	if err != nil {
		return nil, err
	}

	// Prepare payload once across all target channels.
	var payloadBytes []byte
	fileName := strings.TrimSpace(req.FileName)
	caption := strings.TrimSpace(req.Caption)
	text := strings.TrimSpace(req.Text)
	generatedQRBytes := 0
	videoFallbackToFile := false

	switch kind {
	case SendKindText:
		if text == "" {
			text = caption
		}
		if text == "" {
			return nil, fmt.Errorf("%w: text is required for send_text", ErrInvalid)
		}
	case SendKindAuto:
		if !hasMediaSource {
			if text == "" {
				text = caption
			}
			if text == "" {
				return nil, fmt.Errorf("%w: text or file/image source is required", ErrInvalid)
			}
			kind = SendKindText
		} else {
			payloadBytes, fileName, err = s.loadOutboundBytes(ctx, req, "attachment.bin", maxFileBytes)
			if err != nil {
				return nil, err
			}
			switch {
			case isRasterImageFileOrBytes(fileName, payloadBytes) && len(payloadBytes) <= maxImageBytes:
				kind = SendKindImage
				if fileName == "attachment.bin" {
					fileName = "image" + extForMediaType(http.DetectContentType(payloadBytes), ".png")
				}
			case isVideoFileOrBytes(fileName, payloadBytes):
				if len(payloadBytes) <= maxVideoInlineBytes && isInlineVideoFile(fileName) {
					kind = SendKindVideo
				} else {
					kind = SendKindFile
					videoFallbackToFile = len(payloadBytes) > maxVideoInlineBytes
				}
			default:
				kind = SendKindFile
			}
		}
	case SendKindQR:
		if hasMediaSource {
			payloadBytes, fileName, err = s.loadOutboundBytes(ctx, req, "qrcode.png", maxImageBytes)
			if err != nil {
				return nil, err
			}
		} else {
			qrContent := firstNonEmpty(req.Content, req.Text)
			if qrContent == "" {
				return nil, fmt.Errorf("%w: provide either content (QR URL/text) or file_path (QR image) for send_qr", ErrInvalid)
			}
			payloadBytes, err = EncodeQRPNG(qrContent, req.QRSize)
			if err != nil {
				return nil, err
			}
			generatedQRBytes = len(payloadBytes)
			if fileName == "" {
				fileName = "qrcode.png"
			}
		}
	case SendKindImage:
		payloadBytes, fileName, err = s.loadOutboundBytes(ctx, req, "image.png", maxImageBytes)
		if err != nil {
			return nil, err
		}
	case SendKindVideo:
		payloadBytes, fileName, err = s.loadOutboundBytes(ctx, req, "video.mp4", maxFileBytes)
		if err != nil {
			return nil, err
		}
		if len(payloadBytes) > maxVideoInlineBytes || !isInlineVideoFile(fileName) {
			kind = SendKindFile
			videoFallbackToFile = len(payloadBytes) > maxVideoInlineBytes
		}
	case SendKindFile:
		payloadBytes, fileName, err = s.loadOutboundBytes(ctx, req, "attachment.bin", maxFileBytes)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%w: unsupported send kind %q", ErrInvalid, kind)
	}

	res := &SendResult{
		Kind:       kind,
		Deliveries: make([]ChannelDeliveryResult, 0, len(channels)),
	}
	anyOK := false
	anyQueued := false
	for _, ch := range channels {
		target := strings.TrimSpace(req.Target)
		if target == "" {
			target = s.defaultTargetForChannel(ch)
		}
		ctxTok := ""
		if ch == ChannelWeChat {
			ctxTok = s.wechatContextTokenFor(target)
		}
		delivery, derr := s.deliverToChannel(ctx, ch, target, ctxTok, kind, text, caption, fileName, payloadBytes, req.QueueOnMiss)
		if generatedQRBytes > 0 {
			delivery.GeneratedQRBytes = generatedQRBytes
		}
		if derr != nil && delivery.Error == "" {
			delivery.Error = derr.Error()
		}
		if delivery.OK {
			anyOK = true
		}
		if delivery.Queued {
			anyQueued = true
		}
		res.Deliveries = append(res.Deliveries, delivery)
	}
	res.OK = anyOK
	res.Queued = !anyOK && anyQueued
	if !anyOK {
		for _, d := range res.Deliveries {
			if d.NeedsWeChatPing {
				res.Hint = "微信 iLink 推送需要先由用户在微信内给机器人发一条任意消息激活会话上下文；若已开启自动补发，用户发消息后会立刻收到本次推送的二维码/图片。"
				break
			}
		}
	} else if videoFallbackToFile {
		res.Hint = fmt.Sprintf("视频体积超过 %d MiB，已自动以文件附件形式发送（无需压缩）。", maxVideoInlineBytes>>20)
	}
	return res, nil
}

func (s *Service) resolveTargetChannels(ctx context.Context, rawChannel string) ([]string, error) {
	ch := strings.ToLower(strings.TrimSpace(rawChannel))
	secrets := s.getRawSecrets(ctx)

	s.mu.Lock()
	cfg := s.config
	s.mu.Unlock()

	isReady := func(c string) bool {
		switch c {
		case ChannelWeChat:
			return cfg.WeChat.Enabled && strings.TrimSpace(secrets[secretKeyWeChatToken]) != ""
		case ChannelDingTalk:
			return cfg.DingTalk.Enabled && strings.TrimSpace(cfg.DingTalk.ClientID) != "" && strings.TrimSpace(secrets[secretKeyDingTalkSec]) != ""
		case ChannelTelegram:
			return cfg.Telegram.Enabled && strings.TrimSpace(secrets[secretKeyTelegramToken]) != ""
		default:
			return false
		}
	}

	if ch == "" {
		ch = strings.ToLower(strings.TrimSpace(cfg.Settings.DefaultPushChannel))
	}
	if ch == "all" {
		var list []string
		for _, c := range []string{ChannelWeChat, ChannelDingTalk, ChannelTelegram} {
			if isReady(c) {
				list = append(list, c)
			}
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("%w: 没有已启用并配置完成的消息通道，请先在「消息通道」页面连接微信/钉钉/Telegram", ErrNotConnected)
		}
		return list, nil
	}
	if ch != "" {
		if ch != ChannelWeChat && ch != ChannelDingTalk && ch != ChannelTelegram {
			return nil, fmt.Errorf("%w: unknown channel %q (expected wechat, dingtalk, telegram, or all)", ErrInvalid, ch)
		}
		return []string{ch}, nil
	}
	// Auto-select first ready channel (prefer WeChat -> DingTalk -> Telegram).
	for _, c := range []string{ChannelWeChat, ChannelDingTalk, ChannelTelegram} {
		if isReady(c) {
			return []string{c}, nil
		}
	}
	return nil, fmt.Errorf("%w: 当前没有已连接的消息通道，请先在星序「消息通道」中绑定微信、钉钉或 Telegram", ErrNotConnected)
}

func (s *Service) resolveProactiveNotificationChannels(ctx context.Context, rawChannel string) ([]string, error) {
	secrets := s.getRawSecrets(ctx)

	s.mu.Lock()
	cfg := s.config
	s.mu.Unlock()

	if !cfg.Settings.Notifications.IsEnabled() {
		return nil, ErrNotificationsDisabled
	}

	isEligible := func(c string) bool {
		switch c {
		case ChannelWeChat:
			return cfg.WeChat.Enabled && !cfg.WeChat.MuteNotifications && strings.TrimSpace(secrets[secretKeyWeChatToken]) != ""
		case ChannelDingTalk:
			return cfg.DingTalk.Enabled && !cfg.DingTalk.MuteNotifications && strings.TrimSpace(cfg.DingTalk.ClientID) != "" && strings.TrimSpace(secrets[secretKeyDingTalkSec]) != ""
		case ChannelTelegram:
			return cfg.Telegram.Enabled && !cfg.Telegram.MuteNotifications && strings.TrimSpace(secrets[secretKeyTelegramToken]) != ""
		default:
			return false
		}
	}

	ch := strings.ToLower(strings.TrimSpace(rawChannel))
	if ch == "" {
		list := s.resolveNotificationChannels(ctx)
		if len(list) == 0 {
			return nil, fmt.Errorf("%w: 所有已连接消息通道均已静音主动通知", ErrNotificationsDisabled)
		}
		return list, nil
	}
	if ch == "all" {
		var list []string
		for _, c := range []string{ChannelWeChat, ChannelDingTalk, ChannelTelegram} {
			if isEligible(c) {
				list = append(list, c)
			}
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("%w: 所有已连接消息通道均已静音主动通知", ErrNotificationsDisabled)
		}
		return list, nil
	}
	if ch != ChannelWeChat && ch != ChannelDingTalk && ch != ChannelTelegram {
		return nil, fmt.Errorf("%w: unknown channel %q (expected wechat, dingtalk, telegram, or all)", ErrInvalid, ch)
	}
	if !isEligible(ch) {
		return nil, fmt.Errorf("%w: 通道 %s 已静音或未启用主动通知", ErrNotificationsDisabled, ch)
	}
	return []string{ch}, nil
}

func (s *Service) isChannelNotificationMutedLocked(ch string) bool {
	switch ch {
	case ChannelWeChat:
		return s.config.WeChat.MuteNotifications
	case ChannelDingTalk:
		return s.config.DingTalk.MuteNotifications
	case ChannelTelegram:
		return s.config.Telegram.MuteNotifications
	default:
		return false
	}
}

// resolveNotificationChannels resolves ready channels allowed to receive global proactive
// notifications, skipping any channel whose MuteNotifications opt-out is active.
func (s *Service) resolveNotificationChannels(ctx context.Context) []string {
	secrets := s.getRawSecrets(ctx)

	s.mu.Lock()
	cfg := s.config
	s.mu.Unlock()

	isEligible := func(c string) bool {
		switch c {
		case ChannelWeChat:
			return cfg.WeChat.Enabled && !cfg.WeChat.MuteNotifications && strings.TrimSpace(secrets[secretKeyWeChatToken]) != ""
		case ChannelDingTalk:
			return cfg.DingTalk.Enabled && !cfg.DingTalk.MuteNotifications && strings.TrimSpace(cfg.DingTalk.ClientID) != "" && strings.TrimSpace(secrets[secretKeyDingTalkSec]) != ""
		case ChannelTelegram:
			return cfg.Telegram.Enabled && !cfg.Telegram.MuteNotifications && strings.TrimSpace(secrets[secretKeyTelegramToken]) != ""
		default:
			return false
		}
	}

	ch := strings.ToLower(strings.TrimSpace(cfg.Settings.DefaultPushChannel))
	if ch == "all" {
		var list []string
		for _, c := range []string{ChannelWeChat, ChannelDingTalk, ChannelTelegram} {
			if isEligible(c) {
				list = append(list, c)
			}
		}
		return list
	}
	if ch != "" {
		if isEligible(ch) {
			return []string{ch}
		}
		return nil
	}
	for _, c := range []string{ChannelWeChat, ChannelDingTalk, ChannelTelegram} {
		if isEligible(c) {
			return []string{c}
		}
	}
	return nil
}

func (s *Service) defaultTargetForChannel(ch string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch ch {
	case ChannelWeChat:
		if strings.TrimSpace(s.config.WeChat.DefaultUserID) != "" {
			return strings.TrimSpace(s.config.WeChat.DefaultUserID)
		}
		for uid := range s.wechatContexts {
			return uid
		}
	case ChannelDingTalk:
		if strings.TrimSpace(s.config.DingTalk.DefaultTarget) != "" {
			return strings.TrimSpace(s.config.DingTalk.DefaultTarget)
		}
	case ChannelTelegram:
		if strings.TrimSpace(s.config.Telegram.DefaultChatID) != "" {
			return strings.TrimSpace(s.config.Telegram.DefaultChatID)
		}
	}
	// Fallback to most recently active target for this channel.
	best := ""
	bestAt := ""
	for _, t := range s.targets {
		if t.Channel == ch && t.LastMessageAt >= bestAt {
			bestAt = t.LastMessageAt
			best = t.TargetID
		}
	}
	return best
}

func (s *Service) wechatContextTokenFor(userID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec, ok := s.wechatContexts[strings.TrimSpace(userID)]; ok {
		return strings.TrimSpace(rec.ContextToken)
	}
	return ""
}

func (s *Service) sendTextDirect(ctx context.Context, ch, target, contextToken, text string) error {
	_, err := s.deliverToChannel(ctx, ch, target, contextToken, SendKindText, text, "", "", nil, true)
	return err
}

func (s *Service) deliverToChannel(
	ctx context.Context,
	ch, target, contextToken, kind, text, caption, fileName string,
	data []byte,
	queueOnMiss bool,
) (ChannelDeliveryResult, error) {
	out := ChannelDeliveryResult{
		Channel: ch,
		Target:  target,
		Kind:    kind,
	}

	var sendErr error
	switch ch {
	case ChannelWeChat:
		client, err := s.buildWeChatClient(ctx)
		if err != nil {
			sendErr = err
			break
		}
		if strings.TrimSpace(target) == "" {
			sendErr = fmt.Errorf("%w: 未检测到微信接收用户，请先扫码绑定或向机器人发一条消息", ErrInvalid)
			break
		}
		if strings.TrimSpace(contextToken) == "" {
			contextToken = s.wechatContextTokenFor(target)
		}
		if strings.TrimSpace(contextToken) == "" {
			sendErr = fmt.Errorf("%w: 尚未收到该微信用户的消息上下文（context_token），请先在微信给机器人发一条任意消息", ErrNeedsContext)
		} else {
			switch kind {
			case SendKindImage, SendKindQR:
				sendErr = client.SendImage(ctx, target, contextToken, data, caption)
			case SendKindVideo:
				sendErr = client.SendVideo(ctx, target, contextToken, fileName, data, caption)
			case SendKindFile:
				sendErr = client.SendFile(ctx, target, contextToken, fileName, data, caption)
			default:
				sendErr = client.SendText(ctx, target, contextToken, text)
			}
		}

		if sendErr != nil && errors.Is(sendErr, ErrNeedsContext) {
			out.NeedsWeChatPing = true
			if queueOnMiss && s.shouldQueueWeChatPush() {
				s.enqueuePendingWeChatPush(target, PendingPush{
					ID:        "pq-" + randomHexBytes(6),
					UserID:    target,
					Kind:      kind,
					Text:      text,
					Caption:   caption,
					FileName:  fileName,
					Data:      append([]byte(nil), data...),
					CreatedAt: time.Now().Unix(),
					ExpiresAt: time.Now().Add(pendingWeChatTTL).Unix(),
				})
				out.Queued = true
				out.Message = "已暂存至微信待发队列（有效期 10 分钟），在微信向机器人发送任意消息后将自动补发"
				out.Error = sendErr.Error()
				s.logger.Warn("imbridge outbound queued (wechat context missing/expired)", "channel", ch, "target", target, "kind", kind, "error", sendErr)
				s.appendLog(MessageLogEntry{
					Direction: "outbound",
					Channel:   ch,
					TargetID:  target,
					Kind:      kind,
					Summary:   truncateRunes(firstNonEmpty(caption, text, fileName, kind), 80),
					Status:    "queued",
					Error:     sendErr.Error(),
				})
				return out, sendErr
			}
		}

	case ChannelDingTalk:
		client, err := s.buildDingTalkClient(ctx)
		if err != nil {
			sendErr = err
			break
		}
		if strings.TrimSpace(target) == "" {
			sendErr = fmt.Errorf("%w: 未配置钉钉默认接收人/群，请先给钉钉机器人发一条消息或在页面填写 user:<staffId>", ErrInvalid)
			break
		}
		switch kind {
		case SendKindImage, SendKindQR:
			sendErr = client.SendImage(ctx, target, fileName, data, caption)
		case SendKindVideo:
			sendErr = client.SendVideo(ctx, target, fileName, data, caption)
		case SendKindFile:
			sendErr = client.SendFile(ctx, target, fileName, data, caption)
		default:
			sendErr = client.SendText(ctx, target, text)
		}

	case ChannelTelegram:
		client, err := s.buildTelegramClient(ctx)
		if err != nil {
			sendErr = err
			break
		}
		if strings.TrimSpace(target) == "" {
			sendErr = fmt.Errorf("%w: 未配置 Telegram 默认 Chat ID，请先向机器人发送 /start 或在页面填写 Chat ID", ErrInvalid)
			break
		}
		switch kind {
		case SendKindImage, SendKindQR:
			sendErr = client.SendImage(ctx, target, fileName, data, caption)
		case SendKindVideo:
			sendErr = client.SendVideo(ctx, target, fileName, data, caption)
		case SendKindFile:
			sendErr = client.SendFile(ctx, target, fileName, data, caption)
		default:
			sendErr = client.SendText(ctx, target, text)
		}

	default:
		sendErr = fmt.Errorf("%w: unknown channel %q", ErrInvalid, ch)
	}

	if sendErr != nil {
		s.logger.Warn("imbridge outbound delivery failed", "channel", ch, "target", target, "kind", kind, "error", sendErr)
		out.Error = sendErr.Error()
		s.appendLog(MessageLogEntry{
			Direction: "outbound",
			Channel:   ch,
			TargetID:  target,
			Kind:      kind,
			Summary:   truncateRunes(firstNonEmpty(caption, text, fileName, kind), 80),
			Status:    "error",
			Error:     sendErr.Error(),
		})
		return out, sendErr
	}

	s.logger.Info("imbridge outbound delivery ok", "channel", ch, "target", target, "kind", kind)
	out.OK = true
	out.Message = "发送成功"
	s.touchChannelActivity(ch)
	s.appendLog(MessageLogEntry{
		Direction: "outbound",
		Channel:   ch,
		TargetID:  target,
		Kind:      kind,
		Summary:   truncateRunes(firstNonEmpty(caption, text, fileName, kind), 80),
		Status:    "ok",
	})
	return out, nil
}

func (s *Service) shouldQueueWeChatPush() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config.WeChat.AutoFlushQueued
}

func (s *Service) enqueuePendingWeChatPush(userID string, item PendingPush) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := append(s.pendingPushes[userID], item)
	if len(list) > maxPendingWeChatPush {
		list = list[len(list)-maxPendingWeChatPush:]
	}
	s.pendingPushes[userID] = list
}

func (s *Service) buildWeChatClient(ctx context.Context) (*WeChatClient, error) {
	secrets := s.getRawSecrets(ctx)
	token := strings.TrimSpace(secrets[secretKeyWeChatToken])
	if token == "" {
		return nil, fmt.Errorf("%w: 微信 iLink Bot 尚未扫码登录", ErrNotConnected)
	}
	s.mu.Lock()
	cfg := s.config.WeChat
	s.mu.Unlock()
	return newWeChatClient(cfg.BaseURL, cfg.CDNBaseURL, token, s.options.HTTPClient), nil
}

func (s *Service) buildDingTalkClient(ctx context.Context) (*DingTalkClient, error) {
	secrets := s.getRawSecrets(ctx)
	secret := strings.TrimSpace(secrets[secretKeyDingTalkSec])
	s.mu.Lock()
	cfg := s.config.DingTalk
	s.mu.Unlock()
	if strings.TrimSpace(cfg.ClientID) == "" || secret == "" {
		return nil, fmt.Errorf("%w: 钉钉 Client ID 或 Client Secret 未配置", ErrNotConnected)
	}
	return newDingTalkClient(cfg.APIBaseURL, cfg.OAPIBaseURL, cfg.ClientID, secret, cfg.RobotCode, s.options.HTTPClient), nil
}

func (s *Service) buildTelegramClient(ctx context.Context) (*TelegramClient, error) {
	secrets := s.getRawSecrets(ctx)
	token := strings.TrimSpace(secrets[secretKeyTelegramToken])
	if token == "" {
		return nil, fmt.Errorf("%w: Telegram Bot Token 未配置", ErrNotConnected)
	}
	s.mu.Lock()
	cfg := s.config.Telegram
	s.mu.Unlock()
	return newTelegramClient(cfg.APIBaseURL, token, cfg.ProxyURL, s.options.HTTPClient)
}

func (s *Service) loadOutboundBytes(ctx context.Context, req SendRequest, fallbackName string, maxBytes int) ([]byte, string, error) {
	if maxBytes <= 0 {
		maxBytes = maxFileBytes
	}
	name := strings.TrimSpace(req.FileName)

	// 1. Direct Astrorder attachment ID
	if attID := strings.TrimSpace(req.AttachmentID); attID != "" {
		data, attName, err := s.readAttachmentBytes(ctx, attID, maxBytes)
		if err != nil {
			return nil, "", err
		}
		if name == "" {
			name = firstNonEmpty(attName, fallbackName)
		}
		return data, name, nil
	}

	// 2. Unified source_url (/api/v1/files/raw?..., /api/v1/attachments/..., data:..., or http(s)://...)
	if srcURL := strings.TrimSpace(req.SourceURL); srcURL != "" {
		if strings.HasPrefix(srcURL, "data:") {
			req.DataBase64 = srcURL
		} else if parsed, perr := url.Parse(srcURL); perr == nil {
			p := strings.TrimSpace(parsed.Path)
			switch {
			case strings.HasPrefix(p, "/api/v1/attachments/"):
				attID := strings.TrimSpace(strings.TrimPrefix(p, "/api/v1/attachments/"))
				attID, _ = url.PathUnescape(attID)
				if attID != "" {
					data, attName, err := s.readAttachmentBytes(ctx, attID, maxBytes)
					if err != nil {
						return nil, "", err
					}
					if name == "" {
						name = firstNonEmpty(attName, fallbackName)
					}
					return data, name, nil
				}
			case p == "/api/v1/files/raw":
				q := parsed.Query()
				rawPath := strings.TrimSpace(q.Get("path"))
				if rawPath == "" {
					return nil, "", fmt.Errorf("%w: source_url missing file path", ErrInvalid)
				}
				ws := firstNonEmpty(q.Get("workspace"), req.Workspace)
				connID := firstNonEmpty(q.Get("connection_id"), req.ConnectionID)
				sessID := firstNonEmpty(q.Get("session_id"), req.SessionID)
				if (ws == "" || connID == "") && sessID != "" && s.options.Store != nil {
					if row, rerr := s.options.Store.FindSessionByID(ctx, sessID); rerr == nil && row != nil {
						if ws == "" {
							ws, _ = row["workspace"].(string)
						}
						if connID == "" {
							connID, _ = row["connection_id"].(string)
						}
					}
				}
				data, resolvedPath, err := s.readWorkspaceFile(ctx, ws, connID, sessID, rawPath, maxBytes)
				if err != nil {
					return nil, "", err
				}
				if name == "" {
					base := path.Base(strings.ReplaceAll(resolvedPath, "\\", "/"))
					if base == "" || base == "." || base == "/" {
						base = fallbackName
					}
					name = base
				}
				return data, name, nil
			case strings.HasPrefix(srcURL, "http://") || strings.HasPrefix(srcURL, "https://"):
				req.ImageURL = srcURL
			}
		}
	}

	if rawB64 := strings.TrimSpace(req.DataBase64); rawB64 != "" {
		if idx := strings.Index(rawB64, ","); strings.HasPrefix(rawB64, "data:") && idx > 0 {
			rawB64 = rawB64[idx+1:]
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rawB64))
		if err != nil {
			return nil, "", fmt.Errorf("%w: invalid data_base64: %v", ErrInvalid, err)
		}
		if len(decoded) > maxBytes {
			return nil, "", fmt.Errorf("%w: attachment exceeds %d MiB limit", ErrInvalid, maxBytes>>20)
		}
		if name == "" {
			name = fallbackName
		}
		return decoded, name, nil
	}
	if imgURL := strings.TrimSpace(req.ImageURL); imgURL != "" {
		if !strings.HasPrefix(imgURL, "http://") && !strings.HasPrefix(imgURL, "https://") {
			return nil, "", fmt.Errorf("%w: image_url must be http or https", ErrInvalid)
		}
		cl := s.options.HTTPClient
		if cl == nil {
			cl = &http.Client{Timeout: 2 * time.Minute}
		}
		hreq, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
		if err != nil {
			return nil, "", err
		}
		hresp, err := cl.Do(hreq)
		if err != nil {
			return nil, "", fmt.Errorf("fetch image_url: %w", err)
		}
		defer hresp.Body.Close()
		if hresp.StatusCode < 200 || hresp.StatusCode >= 300 {
			return nil, "", fmt.Errorf("fetch image_url HTTP %d", hresp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(hresp.Body, int64(maxBytes)+1))
		if err != nil {
			return nil, "", err
		}
		if len(data) > maxBytes {
			return nil, "", fmt.Errorf("%w: remote media exceeds %d MiB limit", ErrInvalid, maxBytes>>20)
		}
		if name == "" {
			if parsed, perr := url.Parse(imgURL); perr == nil {
				base := path.Base(parsed.Path)
				if base != "" && base != "." && base != "/" {
					name = base
				}
			}
			if name == "" {
				name = fallbackName
			}
		}
		return data, name, nil
	}
	if fp := strings.TrimSpace(req.FilePath); fp != "" {
		ws := strings.TrimSpace(req.Workspace)
		connID := strings.TrimSpace(req.ConnectionID)
		if (ws == "" || connID == "") && req.AgentID != "" && req.SessionID != "" {
			sessWS, sessConn := s.lookupSessionWorkspace(ctx, req.AgentID, req.SessionID)
			if ws == "" {
				ws = sessWS
			}
			if connID == "" {
				connID = sessConn
			}
		}
		data, resolvedPath, err := s.readWorkspaceFile(ctx, ws, connID, req.SessionID, fp, maxBytes)
		if err != nil {
			return nil, "", err
		}
		if name == "" {
			base := path.Base(strings.ReplaceAll(resolvedPath, "\\", "/"))
			if base == "" || base == "." || base == "/" {
				base = fallbackName
			}
			name = base
		}
		return data, name, nil
	}
	return nil, "", fmt.Errorf("%w: file_path, attachment_id, source_url, data_base64, or image_url is required", ErrInvalid)
}

func (s *Service) readAttachmentBytes(ctx context.Context, attachmentID string, maxBytes int) ([]byte, string, error) {
	if maxBytes <= 0 {
		maxBytes = maxFileBytes
	}
	if s.options.Store == nil || strings.TrimSpace(s.options.AttachmentsDir) == "" {
		return nil, "", fmt.Errorf("%w: attachment storage is not configured", ErrNotFound)
	}
	rec, err := s.options.Store.GetAttachment(ctx, strings.TrimSpace(attachmentID))
	if err != nil {
		return nil, "", err
	}
	if rec == nil {
		return nil, "", fmt.Errorf("%w: attachment %q not found", ErrNotFound, attachmentID)
	}
	storageName := strings.TrimSpace(fmt.Sprint(rec["storage_name"]))
	if storageName == "" || strings.ContainsAny(storageName, `/\`) || strings.Contains(storageName, "..") {
		return nil, "", fmt.Errorf("%w: invalid attachment storage name", ErrNotFound)
	}
	rootAbs, err := filepath.EvalSymlinks(s.options.AttachmentsDir)
	if err != nil {
		rootAbs = filepath.Clean(s.options.AttachmentsDir)
	}
	target := filepath.Join(rootAbs, storageName)
	canonical, err := filepath.EvalSymlinks(target)
	if err != nil || filepath.Dir(canonical) != rootAbs {
		return nil, "", fmt.Errorf("%w: attachment blob missing", ErrNotFound)
	}
	data, err := os.ReadFile(canonical)
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxBytes {
		return nil, "", fmt.Errorf("%w: attachment exceeds %d MiB limit", ErrInvalid, maxBytes>>20)
	}
	name, _ := rec["name"].(string)
	return data, strings.TrimSpace(name), nil
}

func isRasterImageFileOrBytes(fileName string, data []byte) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fileName)))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp":
		return true
	case ".svg", ".pdf", ".zip", ".tar", ".gz", ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".mp3", ".wav", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".md", ".json", ".log":
		return false
	}
	if len(data) == 0 {
		return false
	}
	ct := strings.ToLower(http.DetectContentType(data))
	return strings.HasPrefix(ct, "image/") && !strings.Contains(ct, "svg")
}

func isVideoFileOrBytes(fileName string, data []byte) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fileName)))
	switch ext {
	case ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".flv", ".ts":
		return true
	}
	if len(data) == 0 {
		return false
	}
	ct := strings.ToLower(http.DetectContentType(data))
	return strings.HasPrefix(ct, "video/")
}

func isInlineVideoFile(fileName string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fileName)))
	switch ext {
	case ".mp4", ".mov", ".m4v":
		return true
	default:
		return false
	}
}

func (s *Service) readWorkspaceFile(ctx context.Context, workspace, connectionID, sessionID, rawPath string, maxBytes int) ([]byte, string, error) {
	if maxBytes <= 0 {
		maxBytes = maxFileBytes
	}
	cleanPath := strings.TrimSpace(rawPath)
	if cleanPath == "" {
		return nil, "", fmt.Errorf("%w: file_path is required", ErrInvalid)
	}
	if s.options.Resolver != nil && (strings.TrimSpace(workspace) != "" || strings.TrimSpace(connectionID) != "" || strings.TrimSpace(sessionID) != "") {
		resolved, err := s.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
			Workspace:    targetfs.CleanPath(workspace),
			ConnectionID: strings.TrimSpace(connectionID),
			SessionID:    strings.TrimSpace(sessionID),
		})
		if err == nil {
			root := firstNonEmpty(resolved.Workspace, workspace)
			full := resolveTargetFilePath(root, cleanPath, isPosixTarget(resolved.Kind, root))
			res, readErr := resolved.FileSystem.Read(ctx, full)
			if readErr == nil {
				defer res.Reader.Close()
				data, ioErr := io.ReadAll(io.LimitReader(res.Reader, int64(maxBytes)+1))
				if ioErr != nil {
					return nil, "", ioErr
				}
				if len(data) > maxBytes {
					return nil, "", fmt.Errorf("%w: file exceeds %d MiB limit", ErrInvalid, maxBytes>>20)
				}
				return data, full, nil
			}
			// If remote resolution succeeded but file wasn't found, return that error directly.
			if resolved.Kind != "local" {
				return nil, "", readErr
			}
		}
	}

	// Local fallback.
	full := cleanPath
	if !filepath.IsAbs(full) && strings.TrimSpace(workspace) != "" {
		full = filepath.Join(workspace, full)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, "", fmt.Errorf("read file %q: %w", full, err)
	}
	if len(data) > maxBytes {
		return nil, "", fmt.Errorf("%w: file exceeds %d MiB limit", ErrInvalid, maxBytes>>20)
	}
	return data, full, nil
}

func isPosixTarget(kind, root string) bool {
	if strings.EqualFold(kind, "ssh") || strings.EqualFold(kind, "wsl") {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(root), "/")
}

func resolveTargetFilePath(root, relOrAbs string, posix bool) string {
	p := strings.TrimSpace(relOrAbs)
	if posix {
		p = strings.ReplaceAll(p, "\\", "/")
		if strings.HasPrefix(p, "/") {
			return path.Clean(p)
		}
		r := strings.ReplaceAll(strings.TrimSpace(root), "\\", "/")
		if r == "" {
			return path.Clean(p)
		}
		return path.Clean(r + "/" + p)
	}
	if filepath.IsAbs(p) || (len(p) >= 2 && p[1] == ':') {
		return filepath.Clean(p)
	}
	if strings.TrimSpace(root) == "" {
		return filepath.Clean(p)
	}
	return filepath.Join(root, p)
}

// ClearLogs empties the in-memory recent activity log.
func (s *Service) ClearLogs() {
	s.mu.Lock()
	s.logs = []MessageLogEntry{}
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Utility Helpers
// ---------------------------------------------------------------------------

func targetKey(channel, targetID string) string {
	return strings.ToLower(strings.TrimSpace(channel)) + ":" + strings.TrimSpace(targetID)
}

func channelDisplayName(ch string) string {
	switch ch {
	case ChannelWeChat:
		return "微信"
	case ChannelDingTalk:
		return "钉钉"
	case ChannelTelegram:
		return "Telegram"
	default:
		return ch
	}
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func truncateRunes(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max]) + "..."
}

func cleanStringList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]struct{}{}
	for _, raw := range in {
		for _, part := range strings.Split(raw, ",") {
			t := strings.TrimSpace(part)
			if t == "" {
				continue
			}
			if _, dup := seen[t]; dup {
				continue
			}
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	return out
}

func sleepContext(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// Keep rand import used cleanly even if helper changes.
var _ = rand.Reader
var _ = hex.EncodeToString
