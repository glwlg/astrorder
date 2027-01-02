package imbridge

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"astrorder.dev/app-server/internal/pluginhost"
)

//go:embed SKILL.md
var imBridgeSkillMD string

// Skills exports the embedded Agent skill guide whenever im-bridge is enabled.
func (s *Service) Skills() []pluginhost.PluginSkillEntry {
	return []pluginhost.PluginSkillEntry{
		{
			PluginID:    PluginID,
			Name:        "astrorder-im-bridge",
			DisplayName: "微信 / 钉钉 / Telegram 消息通道",
			Description: "通过星序对接微信（官方 iLink Bot）、钉钉（Stream 机器人）与 Telegram Bot：支持将任意图片、文件、文本或链接二维码推送到用户手机 IM，并支持双向会话对话与事件提醒。",
			Content:     imBridgeSkillMD,
		},
	}
}

// Manifest declares the builtin IM Bridge plugin metadata, UI slots, and Agent capabilities.
func (s *Service) Manifest() pluginhost.Manifest {
	defaultEnabled := true
	return pluginhost.Manifest{
		SchemaVersion:  1,
		ID:             PluginID,
		Name:           "消息通道",
		Version:        "1.0.0",
		Category:       "workspace",
		Description:    "直连微信（官方 iLink Bot）、钉钉（Stream 长连接机器人）与 Telegram Bot：支持在 PWA / 桌面端长按或菜单一键将任意图片、文件、消息转发至微信/钉钉/Telegram，并支持双向会话对话与主动提醒",
		Author:         "Astrorder",
		Icon:           "message",
		DefaultEnabled: &defaultEnabled,
		Permissions: []string{
			pluginhost.PermNetworkOutbound,
			pluginhost.PermStorageKV,
			pluginhost.PermStorageSecrets,
			pluginhost.PermWorkspaceFilesRead,
			pluginhost.PermAgentCapabilities,
			pluginhost.PermUISlots,
			pluginhost.PermSignalsProvide,
		},
		Backend: pluginhost.BackendSpec{
			Type: pluginhost.BackendTypeBuiltin,
		},
		Settings: pluginhost.SettingsSpec{
			Mode: pluginhost.SettingsModeCustomUI,
		},
		Contributes: pluginhost.ContributesSpec{
			Pages: []pluginhost.PageContribution{
				{
					ID:       "imBridge",
					Title:    "消息通道",
					Path:     PagePath,
					Icon:     "message",
					Category: "workspace",
					Order:    93,
				},
			},
			UISlots: []pluginhost.UISlotContribution{
				{
					Slot:  "sidecar.welcome_menu",
					ID:    "im-bridge-welcome-entry",
					Label: "消息通道（微信/钉钉/TG）",
					Badge: "IM",
					Icon:  "message",
					OnClick: &pluginhost.SlotClickAction{
						OpenPanel: PanelID,
					},
				},
			},
			SidecarPanels: []pluginhost.SidecarPanelContribution{
				{
					ID:         PanelID,
					Title:      "消息通道",
					BadgeLabel: "[消息通道]",
					TabColor:   "#0ca678",
					MediaType:  MediaType,
					Icon:       "message",
				},
			},
			AgentCapabilities: []pluginhost.AgentCapabilityContribution{
				{
					ID:       "status",
					CLIAlias: []string{"im", "status"},
					Summary:  "Inspect connected IM channels (WeChat official iLink Bot, DingTalk Stream Bot, Telegram Bot), default push targets, and whether WeChat push context is ready.",
				},
				{
					ID:       "send_qr",
					CLIAlias: []string{"im", "send-qr"},
					Summary:  "Push a QR code directly as a native inline image to WeChat, DingTalk, or Telegram so the user can long-press and scan right inside WeChat (e.g. WeChat MiniGame publish/preview QR, DevTools login QR, OAuth QR). Accepts either an existing QR image file_path OR a raw QR URL/text content (Astrorder generates a high-contrast 512x512 PNG automatically).",
					InputSchema: map[string]any{
						"file_path":     "optional workspace-relative or absolute path to an existing QR code image file (works across local/WSL/SSH)",
						"content":       "optional raw URL or text to encode into a crisp PNG QR code image when no image file exists",
						"caption":       "optional caption text sent alongside the QR code (e.g. '微信小游戏发布扫码，长按识别')",
						"channel":       "optional target channel: wechat | dingtalk | telegram | all (defaults to configured default channel)",
						"target":        "optional override recipient ID (defaults to channel default user/chat)",
						"qr_size":       "optional PNG pixel size for generated QR code (default 512)",
						"queue_on_miss": "optional boolean (default true); if WeChat context_token is missing/expired, queue for 10m auto-flush when user next messages the bot",
						"workspace":     "optional workspace path (auto-injected from caller session)",
						"connection_id": "optional connection id (auto-injected from caller session)",
						"session_id":    "optional session id (auto-injected from caller session)",
					},
					RequiresCaller: true,
				},
				{
					ID:       "send_image",
					CLIAlias: []string{"im", "send-image"},
					Summary:  "Push a local/workspace image, image URL, or base64 image directly as a native inline image to WeChat, DingTalk, or Telegram.",
					InputSchema: map[string]any{
						"file_path":     "optional workspace-relative or absolute image path",
						"image_url":     "optional http/https image URL",
						"data_base64":   "optional base64 or data URL encoded image bytes",
						"caption":       "optional caption text sent alongside the image",
						"channel":       "optional target channel: wechat | dingtalk | telegram | all",
						"target":        "optional override recipient ID",
						"queue_on_miss": "optional boolean (default true)",
						"workspace":     "optional workspace path (auto-injected from caller session)",
						"connection_id": "optional connection id (auto-injected from caller session)",
						"session_id":    "optional session id (auto-injected from caller session)",
					},
					RequiresCaller: true,
				},
				{
					ID:       "send_video",
					CLIAlias: []string{"im", "send-video"},
					Summary:  "Push a local/workspace video to WeChat, DingTalk, or Telegram. Compact MP4 videos (<= 20 MiB) send as native playable video; larger videos (> 20 MiB, up to 100 MiB) automatically fall back to file attachment without needing compression.",
					InputSchema: map[string]any{
						"file_path":     "required workspace-relative or absolute video path",
						"file_name":     "optional display filename override",
						"caption":       "optional caption text sent alongside the video",
						"channel":       "optional target channel: wechat | dingtalk | telegram | all",
						"target":        "optional override recipient ID",
						"queue_on_miss": "optional boolean (default true)",
						"workspace":     "optional workspace path (auto-injected from caller session)",
						"connection_id": "optional connection id (auto-injected from caller session)",
						"session_id":    "optional session id (auto-injected from caller session)",
					},
					RequiresCaller: true,
				},
				{
					ID:       "send_file",
					CLIAlias: []string{"im", "send-file"},
					Summary:  "Push a local/workspace file (build artifact, report, PDF, ZIP, video, log; up to 100 MiB on WeChat) to WeChat, DingTalk, or Telegram.",
					InputSchema: map[string]any{
						"file_path":     "required workspace-relative or absolute file path",
						"file_name":     "optional display filename override",
						"caption":       "optional caption text sent alongside the file",
						"channel":       "optional target channel: wechat | dingtalk | telegram | all",
						"target":        "optional override recipient ID",
						"workspace":     "optional workspace path (auto-injected from caller session)",
						"connection_id": "optional connection id (auto-injected from caller session)",
						"session_id":    "optional session id (auto-injected from caller session)",
					},
					RequiresCaller: true,
				},
				{
					ID:       "send_text",
					CLIAlias: []string{"im", "send"},
					Summary:  "Push a text or Markdown notification message to WeChat, DingTalk, or Telegram.",
					InputSchema: map[string]any{
						"text":    "required message body",
						"channel": "optional target channel: wechat | dingtalk | telegram | all",
						"target":  "optional override recipient ID",
					},
				},
				{
					ID:       "list_targets",
					CLIAlias: []string{"im", "targets"},
					Summary:  "List known IM recipients and bound chats across WeChat, DingTalk, and Telegram.",
				},
			},
			SignalProviders: []pluginhost.SignalProviderContribution{
				{
					Kind: SignalKindIMAlerts,
				},
			},
		},
	}
}

// ServeExtension handles authenticated HTTP requests routed under /api/v1/ext/im-bridge/*.
func (s *Service) ServeExtension(w http.ResponseWriter, r *http.Request, subpath string) {
	clean := "/" + strings.Trim(strings.TrimSpace(subpath), "/")
	if clean == "/" {
		writeJSONError(w, http.StatusNotFound, "Not Found")
		return
	}
	if !s.isPluginEnabled() && clean != "/status-pill" && clean != "/overview" {
		writeServiceError(w, ErrDisabled)
		return
	}

	switch {
	case clean == "/status-pill" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.StatusPill(r.Context()))
		return
	case clean == "/share-targets" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"targets":            s.ShareTargets(r.Context()),
			"bound_session_keys": s.BoundSessionKeys(),
		})
		return
	case clean == "/overview" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/sessions" && r.Method == http.MethodGet:
		items, err := s.ListSessions(r.Context(), 50)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	case clean == "/bots" && r.Method == http.MethodGet:
		items, err := s.ListBots(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	case clean == "/channels/wechat" && (r.Method == http.MethodPut || r.Method == http.MethodPost):
		var req WeChatConfigUpdate
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.UpdateWeChatConfig(r.Context(), req); err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/channels/wechat/qr-start" && r.Method == http.MethodPost:
		var req struct {
			BaseURL string `json:"base_url"`
		}
		_ = decodeJSONBody(r, &req)
		sess, err := s.StartWeChatQRLogin(r.Context(), req.BaseURL)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, sess)
		return
	case clean == "/channels/wechat/qr-status" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.GetWeChatQRStatus())
		return
	case clean == "/channels/wechat/disconnect" && r.Method == http.MethodPost:
		if err := s.DisconnectWeChat(r.Context()); err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/channels/wechat/reconnect" && r.Method == http.MethodPost:
		s.ReconnectChannel(ChannelWeChat)
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/channels/dingtalk" && (r.Method == http.MethodPut || r.Method == http.MethodPost):
		var req DingTalkConfigUpdate
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.UpdateDingTalkConfig(r.Context(), req); err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/channels/dingtalk/test" && r.Method == http.MethodPost:
		res, err := s.TestDingTalk(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	case clean == "/channels/dingtalk/reconnect" && r.Method == http.MethodPost:
		s.ReconnectChannel(ChannelDingTalk)
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/channels/telegram" && (r.Method == http.MethodPut || r.Method == http.MethodPost):
		var req TelegramConfigUpdate
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.UpdateTelegramConfig(r.Context(), req); err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/channels/telegram/test" && r.Method == http.MethodPost:
		res, err := s.TestTelegram(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	case clean == "/channels/telegram/reconnect" && r.Method == http.MethodPost:
		s.ReconnectChannel(ChannelTelegram)
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/settings" && (r.Method == http.MethodPut || r.Method == http.MethodPost):
		var req Settings
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.UpdateSettings(req))
		return
	case clean == "/bindings" && (r.Method == http.MethodPut || r.Method == http.MethodPost):
		var req struct {
			Channel    string `json:"channel"`
			TargetID   string `json:"target_id"`
			BotID      string `json:"bot_id"`
			SessionKey string `json:"session_key"`
		}
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		var (
			b   ChatBinding
			err error
		)
		if strings.TrimSpace(req.BotID) != "" {
			b, err = s.UpsertBotBinding(r.Context(), req.Channel, req.TargetID, req.BotID, req.SessionKey)
		} else {
			b, err = s.UpsertBinding(r.Context(), req.Channel, req.TargetID, req.SessionKey)
		}
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, b)
		return
	case clean == "/bindings/reset" && r.Method == http.MethodPost:
		var req struct {
			Key string `json:"key"`
		}
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		b, err := s.ResetBindingSession(r.Context(), req.Key)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, b)
		return
	case strings.HasPrefix(clean, "/bindings/") && r.Method == http.MethodDelete:
		rawKey := strings.TrimPrefix(clean, "/bindings/")
		decoded, err := url.PathUnescape(rawKey)
		if err != nil {
			decoded = rawKey
		}
		s.DeleteBinding(decoded)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	case clean == "/send" && r.Method == http.MethodPost:
		var req SendRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		res, err := s.Send(r.Context(), req)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	case clean == "/logs" && r.Method == http.MethodDelete:
		s.ClearLogs()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	default:
		writeJSONError(w, http.StatusNotFound, "Not Found")
	}
}

// InvokeCapability executes Agent-invoked capabilities exposed by im-bridge.
func (s *Service) InvokeCapability(ctx context.Context, capID string, payload map[string]any) (any, error) {
	if !s.isPluginEnabled() {
		return nil, ErrDisabled
	}
	switch strings.TrimSpace(capID) {
	case "status":
		ov := s.Overview(ctx)
		return map[string]any{
			"plugin_enabled":       ov.PluginEnabled,
			"default_push_channel": ov.Config.Settings.DefaultPushChannel,
			"default_session_key":  ov.Config.Settings.DefaultSessionKey,
			"channels":             ov.Channels,
			"targets_count":        len(ov.Targets),
			"bindings_count":       len(ov.Bindings),
		}, nil

	case "list_targets":
		ov := s.Overview(ctx)
		return map[string]any{
			"targets":  ov.Targets,
			"bindings": ov.Bindings,
		}, nil

	case "send_text":
		return s.Send(ctx, SendRequest{
			Channel:     stringArg(payload, "channel"),
			Target:      stringArg(payload, "target"),
			Kind:        SendKindText,
			Text:        firstNonEmpty(stringArg(payload, "text"), stringArg(payload, "message")),
			QueueOnMiss: boolArgDefault(payload, "queue_on_miss", true),
		})

	case "send_qr":
		return s.Send(ctx, SendRequest{
			Channel:      stringArg(payload, "channel"),
			Target:       stringArg(payload, "target"),
			Kind:         SendKindQR,
			Content:      firstNonEmpty(stringArg(payload, "content"), stringArg(payload, "url")),
			FilePath:     firstNonEmpty(stringArg(payload, "file_path"), stringArg(payload, "local_path")),
			FileName:     stringArg(payload, "file_name"),
			ImageURL:     stringArg(payload, "image_url"),
			DataBase64:   stringArg(payload, "data_base64"),
			Caption:      firstNonEmpty(stringArg(payload, "caption"), stringArg(payload, "text")),
			QRSize:       intArg(payload, "qr_size"),
			QueueOnMiss:  boolArgDefault(payload, "queue_on_miss", true),
			Workspace:    stringArg(payload, "workspace"),
			ConnectionID: stringArg(payload, "connection_id"),
			SessionID:    stringArg(payload, "session_id"),
			AgentID:      stringArg(payload, "agent_id"),
		})

	case "send_image":
		return s.Send(ctx, SendRequest{
			Channel:      stringArg(payload, "channel"),
			Target:       stringArg(payload, "target"),
			Kind:         SendKindImage,
			FilePath:     firstNonEmpty(stringArg(payload, "file_path"), stringArg(payload, "local_path")),
			FileName:     stringArg(payload, "file_name"),
			ImageURL:     stringArg(payload, "image_url"),
			DataBase64:   stringArg(payload, "data_base64"),
			Caption:      firstNonEmpty(stringArg(payload, "caption"), stringArg(payload, "text")),
			QueueOnMiss:  boolArgDefault(payload, "queue_on_miss", true),
			Workspace:    stringArg(payload, "workspace"),
			ConnectionID: stringArg(payload, "connection_id"),
			SessionID:    stringArg(payload, "session_id"),
			AgentID:      stringArg(payload, "agent_id"),
		})

	case "send_video":
		return s.Send(ctx, SendRequest{
			Channel:      stringArg(payload, "channel"),
			Target:       stringArg(payload, "target"),
			Kind:         SendKindVideo,
			FilePath:     firstNonEmpty(stringArg(payload, "file_path"), stringArg(payload, "local_path")),
			FileName:     stringArg(payload, "file_name"),
			ImageURL:     stringArg(payload, "video_url"),
			DataBase64:   stringArg(payload, "data_base64"),
			Caption:      firstNonEmpty(stringArg(payload, "caption"), stringArg(payload, "text")),
			QueueOnMiss:  boolArgDefault(payload, "queue_on_miss", true),
			Workspace:    stringArg(payload, "workspace"),
			ConnectionID: stringArg(payload, "connection_id"),
			SessionID:    stringArg(payload, "session_id"),
			AgentID:      stringArg(payload, "agent_id"),
		})

	case "send_file":
		return s.Send(ctx, SendRequest{
			Channel:      stringArg(payload, "channel"),
			Target:       stringArg(payload, "target"),
			Kind:         SendKindFile,
			FilePath:     firstNonEmpty(stringArg(payload, "file_path"), stringArg(payload, "local_path")),
			FileName:     stringArg(payload, "file_name"),
			DataBase64:   stringArg(payload, "data_base64"),
			Caption:      firstNonEmpty(stringArg(payload, "caption"), stringArg(payload, "text")),
			QueueOnMiss:  boolArgDefault(payload, "queue_on_miss", true),
			Workspace:    stringArg(payload, "workspace"),
			ConnectionID: stringArg(payload, "connection_id"),
			SessionID:    stringArg(payload, "session_id"),
			AgentID:      stringArg(payload, "agent_id"),
		})

	default:
		return nil, fmt.Errorf("%w: unknown im-bridge capability %q", ErrNotFound, capID)
	}
}

// CollectSignals reports IM channel errors or expired WeChat auth as Astrorder signals.
func (s *Service) CollectSignals(ctx context.Context, kind string, _ pluginhost.SignalQuery) ([]pluginhost.SignalItem, error) {
	if kind != "" && kind != SignalKindIMAlerts {
		return nil, nil
	}
	ov := s.Overview(ctx)
	var items []pluginhost.SignalItem
	for _, ch := range ov.Channels {
		if ch.State == "auth_expired" || ch.State == "error" {
			sev := "warning"
			if ch.State == "auth_expired" {
				sev = "error"
			}
			items = append(items, pluginhost.SignalItem{
				SourcePlugin: PluginID,
				Kind:         SignalKindIMAlerts,
				Title:        fmt.Sprintf("%s 通道需要关注", ch.Label),
				Detail:       firstNonEmpty(ch.LastError, ch.StatusDetail),
				URL:          PagePath,
				Severity:     sev,
				Timestamp:    nowISO(),
			})
		}
	}
	return items, nil
}

func stringArg(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func intArg(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	default:
		return 0
	}
}

func boolArgDefault(m map[string]any, key string, fallback bool) bool {
	if m == nil {
		return fallback
	}
	raw, exists := m[key]
	if !exists || raw == nil {
		return fallback
	}
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

func decodeJSONBody(r *http.Request, dest any) error {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 25<<20)) // allow base64 image uploads from UI
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]any{"detail": detail})
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrDisabled):
		writeJSONError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, ErrNotConnected), errors.Is(err, ErrNeedsContext):
		writeJSONError(w, http.StatusPreconditionRequired, err.Error())
	default:
		writeJSONError(w, http.StatusBadGateway, err.Error())
	}
}
