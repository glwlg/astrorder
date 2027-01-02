package collab

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type mockCollabBackend struct {
	mu sync.Mutex

	bots       []api.BotSummary
	botDocs    map[string]api.BotDocsResponse
	botShares  map[string][]api.BotShareBrief
	secrets    []api.SecretView
	secretAud  []api.SecretAuditRecord
	groups     []api.BotGroup
	groupMsgs  map[string][]api.BotGroupMessage
	imOverview api.IMBridgeOverview
	qrStatus   api.IMQRLoginSession
	shareStat  api.ShareTargetStatus
	shareItems []api.ShareInboxItem

	// Recorded API hits for assertions
	hits          []string
	lastSavedMD   string
	lastSentGroup api.SendGroupMessageRequest
	lastSentIM    api.IMSendRequest
	lastProxyURL  string
	lastProxyCap  string
}

func newMockCollabBackend() *mockCollabBackend {
	aliceName := "架构师"
	bobName := "研发官"
	speaker := "codex-local"

	return &mockCollabBackend{
		bots: []api.BotSummary{
			{
				ID:             "bot-1",
				Slug:           "reviewer",
				Name:           "代码评审专员",
				Description:    "专注 Go / TS 架构审查与回归验证",
				Icon:           "code",
				Workspace:      "/workspace/astrorder",
				DefaultAgentID: "codex-local",
				RunningCount:   1,
				SessionCount:   3,
				SecretBindings: []api.BotSecretBinding{
					{SecretID: "sec-wx", Alias: "wechat_mp", AllowEnvExec: false},
				},
			},
			{
				ID:             "bot-2",
				Slug:           "publisher",
				Name:           "公众号发布助手",
				Description:    "零明文排版与草稿箱上传",
				Icon:           "doc",
				Workspace:      "/workspace/content",
				DefaultAgentID: "agy-wsl",
				SessionCount:   1,
			},
		},
		botDocs: map[string]api.BotDocsResponse{
			"bot-1": {
				AgentsMDPath:   "/workspace/astrorder/AGENTS.md",
				AgentsMDExists: true,
				AgentsMD:       "# 角色定位\n专注代码评审、交付标准核查与安全边界把关。",
			},
			"bot-2": {
				AgentsMDPath:   "/workspace/content/AGENTS.md",
				AgentsMDExists: true,
				AgentsMD:       "# 角色定位\n负责微信公众号零明文草稿箱发布。",
			},
		},
		botShares: map[string][]api.BotShareBrief{
			"bot-1": {{ID: "sh-1", BotID: "bot-1", PublicURL: "https://share.local/sh-1", VisitCount: 2}},
		},
		secrets: []api.SecretView{
			{
				ID:           "sec-wx",
				Slug:         "wechat_mp_main",
				Name:         "星序官方公众号",
				ProviderID:   "wechat-mp",
				Enabled:      true,
				AllowedHosts: []string{"api.weixin.qq.com"},
				Fields: []api.SecretFieldMeta{
					{Key: "app_id", Label: "AppID", Sensitive: false, PublicValue: "wx1234567890abcdef", HasValue: true},
					{Key: "app_secret", Label: "AppSecret", Sensitive: true, MaskedPreview: "ab12••••ef90", HasValue: true},
				},
				TokenExchange: &api.SecretTokenExchange{
					URL:       "https://api.weixin.qq.com/cgi-bin/stable_token",
					Method:    "POST",
					TokenPath: "access_token",
				},
				BoundBots: []api.SecretBoundBot{
					{BotID: "bot-1", BotName: "代码评审专员", BotSlug: "reviewer", Alias: "wechat_mp"},
				},
			},
			{
				ID:           "sec-gh",
				Slug:         "github_pat",
				Name:         "GitHub 发布令牌",
				ProviderID:   "custom",
				Enabled:      true,
				AllowedHosts: []string{"api.github.com"},
				Fields: []api.SecretFieldMeta{
					{Key: "token", Sensitive: true, MaskedPreview: "ghp_••••9999", HasValue: true},
				},
			},
		},
		secretAud: []api.SecretAuditRecord{
			{
				ID:         "aud-1",
				Timestamp:  "2026-12-28T06:00:00Z",
				SecretID:   "sec-wx",
				SecretName: "星序官方公众号",
				Alias:      "wechat_mp_main",
				Action:     "secrets.http",
				BotName:    "公众号发布助手",
				Target:     "api.weixin.qq.com/cgi-bin/draft/batchget",
				Allowed:    true,
				Status:     "200 OK",
			},
		},
		groups: []api.BotGroup{
			{
				ID:            "grp-1",
				Name:          "发布评审群",
				Description:   "多智能体联合审查与协作舞台演示",
				MaxHops:       6,
				ActiveHop:     2,
				ActiveSpeaker: &speaker,
				ActiveSpeakers: []string{
					"codex-local",
				},
				Members: []api.BotGroupMember{
					{ID: "m-1", MachineID: "local", AgentID: "codex-local", Name: &aliceName},
					{ID: "m-2", MachineID: "local", AgentID: "agy-wsl", Name: &bobName},
				},
				MemberStates: map[string]api.BotGroupMemberState{
					"m-1": {Status: "speaking", SessionID: "sess-grp-1"},
					"m-2": {Status: "idle", SessionID: "sess-grp-2"},
				},
			},
		},
		groupMsgs: map[string][]api.BotGroupMessage{
			"grp-1": {
				{
					ID:         "gm-1",
					GroupID:    "grp-1",
					SenderType: "bot",
					SenderID:   "codex-local",
					SenderName: "架构师",
					Text:       "### 审查结论\n已完成 **MyGo** 协作模块结构审查，等待 `@研发官` 确认。",
					Mentions:   []string{"研发官"},
					HopCount:   1,
					CreatedAt:  "2026-12-28T06:10:00Z",
					SessionID:  "sess-grp-1",
				},
			},
		},
		imOverview: api.IMBridgeOverview{
			PluginEnabled: true,
			Config: map[string]any{
				"wechat":   map[string]any{"enabled": true, "base_url": "https://ilinkai.weixin.qq.com", "auto_flush_queued": true},
				"dingtalk": map[string]any{"enabled": false, "client_id": "ding-app-01"},
				"telegram": map[string]any{"enabled": true, "api_base_url": "https://api.telegram.org", "default_chat_id": "998877"},
			},
			Channels: []api.IMChannelStatus{
				{Channel: "wechat", Label: "微信 iLink Bot", Enabled: true, Configured: true, State: "connected", AccountLabel: "wx-bot-01", ContextPrimed: true},
				{Channel: "dingtalk", Label: "钉钉 Stream", Enabled: false, Configured: false, State: "unconfigured"},
				{Channel: "telegram", Label: "Telegram Bot", Enabled: true, Configured: true, State: "connected", AccountLabel: "@astrorder_bot", DefaultTarget: "998877", SecretSet: true, MaskedSecret: "1234••••xyz"},
			},
			Targets: []api.IMKnownTarget{
				{Channel: "telegram", TargetID: "998877", DisplayName: "研发通知群", ChatType: "group", HasContext: true},
			},
			Bindings: []api.IMChatBinding{
				{Key: "telegram:998877", Channel: "telegram", TargetID: "998877", DisplayName: "研发通知群", BotID: "bot-1", BotName: "代码评审专员", SessionKey: "codex-local::sess-1", SessionTitle: "主干评审会话"},
			},
			RecentLogs: []api.IMMessageLogEntry{
				{ID: "lg-1", Direction: "out", Channel: "telegram", TargetID: "998877", Kind: "text", Summary: "CI 构建全绿", Status: "delivered", Timestamp: "2026-12-28T06:30:00Z"},
			},
		},
		qrStatus: api.IMQRLoginSession{
			ID:        "qr-live-1",
			Status:    "wait",
			QRContent: "https://ilinkai.weixin.qq.com/qr/demo-token",
			Message:   "请使用微信扫一扫登录 iLink Bot",
		},
		shareStat: api.ShareTargetStatus{
			Platform:   "windows",
			Supported:  true,
			Registered: true,
			Message:    "Windows 分享面板已就绪",
		},
		shareItems: []api.ShareInboxItem{
			{
				ID:        "si-1",
				SourceApp: "WeChat",
				Title:     "Q4 产品发布素材包",
				Text:      "请将附件中的架构图与文案整理为发布说明。",
				URL:       "https://astrorder.dev/releases/q4",
				Files: []api.ShareInboxFile{
					{ID: "sf-1", Name: "architecture.png", MediaType: "image/png", Size: 24576, IsImage: true},
				},
				Status:    "pending",
				CreatedAt: "2026-12-28T06:40:00Z",
			},
			{
				ID:        "si-2",
				SourceApp: "Edge",
				Title:     "竞品调研笔记",
				Text:      "参考竞品交互细节与快捷键设计。",
				Status:    "pending",
				CreatedAt: "2026-12-28T06:45:00Z",
			},
		},
	}
}

func (m *mockCollabBackend) record(hit string) {
	m.hits = append(m.hits, hit)
}

func (m *mockCollabBackend) hasHit(prefix string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, h := range m.hits {
		if strings.HasPrefix(h, prefix) || h == prefix {
			return true
		}
	}
	return false
}

func (m *mockCollabBackend) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.record(r.Method + " " + r.URL.Path)

		switch {
		// --- Bots ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": m.bots})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bots":
			var req api.CreateBotRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			created := api.BotSummary{
				ID:             "bot-new",
				Slug:           req.Slug,
				Name:           req.Name,
				Description:    req.Description,
				Icon:           req.Icon,
				Workspace:      req.Workspace,
				DefaultAgentID: req.DefaultAgentID,
			}
			m.bots = append([]api.BotSummary{created}, m.bots...)
			m.botDocs[created.ID] = api.BotDocsResponse{AgentsMD: req.AgentsMD}
			_ = json.NewEncoder(w).Encode(created)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/bots/") && strings.HasSuffix(r.URL.Path, "/docs"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/bots/"), "/docs")
			_ = json.NewEncoder(w).Encode(m.botDocs[id])
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/bots/") && strings.HasSuffix(r.URL.Path, "/agents-md"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/bots/"), "/agents-md")
			var body struct {
				Content string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.lastSavedMD = body.Content
			d := m.botDocs[id]
			d.AgentsMD = body.Content
			m.botDocs[id] = d
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/bots/") && strings.HasSuffix(r.URL.Path, "/shares"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/bots/"), "/shares")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": m.botShares[id]})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/bots/") && strings.HasSuffix(r.URL.Path, "/shares"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/bots/"), "/shares")
			m.botShares[id] = append(m.botShares[id], api.BotShareBrief{ID: "sh-2", BotID: id, PublicURL: "https://share.local/sh-2"})
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "sh-2"})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/bots/") && strings.Contains(r.URL.Path, "/shares/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/bots/") && strings.HasSuffix(r.URL.Path, "/invoke"):
			_ = json.NewEncoder(w).Encode(map[string]any{"session_id": "sess-invoked-1", "agent_id": "codex-local"})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/bots/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/bots/")
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			var updated api.BotSummary
			for i := range m.bots {
				if m.bots[i].ID == id {
					if raw, ok := patch["secret_bindings"]; ok {
						b, _ := json.Marshal(raw)
						var binds []api.BotSecretBinding
						_ = json.Unmarshal(b, &binds)
						m.bots[i].SecretBindings = binds
					}
					if name, ok := patch["name"].(string); ok && name != "" {
						m.bots[i].Name = name
					}
					updated = m.bots[i]
					break
				}
			}
			_ = json.NewEncoder(w).Encode(updated)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/bots/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/bots/")
			next := m.bots[:0]
			for _, b := range m.bots {
				if b.ID != id {
					next = append(next, b)
				}
			}
			m.bots = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		// --- Secrets ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(api.SecretsListResponse{Items: m.secrets})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets/audit":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": m.secretAud})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/secrets/") && strings.HasSuffix(r.URL.Path, "/test"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "expires_in": 7200})

		// --- Groups & Blackboard ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bot-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": m.groups})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bot-groups":
			var body struct {
				Name        string               `json:"name"`
				Description string               `json:"description"`
				Members     []api.BotGroupMember `json:"members"`
				MaxHops     int                  `json:"max_hops"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			grp := api.BotGroup{
				ID:          "grp-new",
				Name:        body.Name,
				Description: body.Description,
				Members:     body.Members,
				MaxHops:     body.MaxHops,
			}
			m.groups = append([]api.BotGroup{grp}, m.groups...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "group": grp})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/") && strings.HasSuffix(r.URL.Path, "/messages"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/bot-groups/"), "/messages")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": m.groupMsgs[id]})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/") && strings.HasSuffix(r.URL.Path, "/messages"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/bot-groups/"), "/messages")
			var req api.SendGroupMessageRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			m.lastSentGroup = req
			msg := api.BotGroupMessage{
				ID:         "gm-sent",
				GroupID:    id,
				SenderType: "user",
				SenderName: "我",
				Text:       req.Text,
				Mentions:   req.Mentions,
				CreatedAt:  "2026-12-28T06:55:00Z",
			}
			m.groupMsgs[id] = append(m.groupMsgs[id], msg)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "message": msg})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/") && strings.HasSuffix(r.URL.Path, "/stop"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "group": m.groups[0]})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/") && strings.HasSuffix(r.URL.Path, "/retry"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "group": m.groups[0]})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/bot-groups/")
			next := make([]api.BotGroup, 0, len(m.groups))
			for _, g := range m.groups {
				if g.ID != id {
					next = append(next, g)
				}
			}
			m.groups = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/bot-groups/")
			for _, g := range m.groups {
				if g.ID == id {
					_ = json.NewEncoder(w).Encode(map[string]any{"group": g})
					return
				}
			}
			http.NotFound(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/blackboard":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"namespace": r.URL.Query().Get("namespace"),
				"count":     1,
				"items":     map[string]any{"release_gate": "待研发官回归验证完成"},
			})

		// --- IM Bridge ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ext/im-bridge/overview":
			_ = json.NewEncoder(w).Encode(m.imOverview)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ext/im-bridge/channels/wechat/qr-start":
			_ = json.NewEncoder(w).Encode(m.qrStatus)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ext/im-bridge/channels/wechat/qr-status":
			m.qrStatus.Status = "confirmed"
			m.qrStatus.BotID = "wx-ilink-bot-88"
			m.qrStatus.Message = "扫码已确认，通道已上线"
			_ = json.NewEncoder(w).Encode(m.qrStatus)
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/ext/im-bridge/channels/"):
			_ = json.NewEncoder(w).Encode(m.imOverview)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/ext/im-bridge/channels/") && strings.HasSuffix(r.URL.Path, "/test"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "username": "astrorder_bot", "message": "Telegram 连通正常"})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/ext/im-bridge/channels/") && strings.HasSuffix(r.URL.Path, "/reconnect"):
			_ = json.NewEncoder(w).Encode(m.imOverview)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/ext/im-bridge/bindings":
			var body struct {
				Channel    string `json:"channel"`
				TargetID   string `json:"target_id"`
				BotID      string `json:"bot_id"`
				SessionKey string `json:"session_key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			b := api.IMChatBinding{
				Key:        body.Channel + ":" + body.TargetID,
				Channel:    body.Channel,
				TargetID:   body.TargetID,
				BotID:      body.BotID,
				SessionKey: body.SessionKey,
			}
			m.imOverview.Bindings = append(m.imOverview.Bindings, b)
			_ = json.NewEncoder(w).Encode(b)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/ext/im-bridge/bindings/"):
			key := strings.TrimPrefix(r.URL.Path, "/api/v1/ext/im-bridge/bindings/")
			next := make([]api.IMChatBinding, 0, len(m.imOverview.Bindings))
			for _, b := range m.imOverview.Bindings {
				if b.Key != key {
					next = append(next, b)
				}
			}
			m.imOverview.Bindings = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ext/im-bridge/send":
			var req api.IMSendRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			m.lastSentIM = req
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "hint": "已投递至目标通道"})

		// --- Share Inbox ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/share-inbox/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": m.shareStat})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/share-inbox":
			_ = json.NewEncoder(w).Encode(api.ShareInboxListResponse{
				OK:           true,
				Items:        m.shareItems,
				PendingCount: len(m.shareItems),
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/share-inbox/") && strings.HasSuffix(r.URL.Path, "/promote-attachments"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"attachments": []api.Attachment{
					{ID: "att-promoted-1", Name: "architecture.png", MediaType: "image/png", Size: 24576, URL: "/api/v1/attachments/att-promoted-1"},
				},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/share-inbox/") && strings.HasSuffix(r.URL.Path, "/dismiss"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/share-inbox/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		// --- WeChat MP Proxy ---
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agent/invoke":
			var body struct {
				Capability string         `json:"capability"`
				Input      map[string]any `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.lastProxyCap = body.Capability
			m.lastProxyURL, _ = body.Input["url"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":          true,
				"total_count": 5,
				"item_count":  2,
				"items":       []map[string]any{{"media_id": "draft-1001", "title": "星序 MyGo 发布周报"}},
			})

		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.String(), http.StatusNotFound)
		}
	})
}

func makeSeededCollabStore(dark bool) *state.Store {
	st := state.NewStore()
	st.SetDark(dark)
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "codex-local", Kind: "codex", Name: "Codex"},
			{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
		},
		Sessions: []api.Session{
			{
				ID:        "sess-bot-1",
				AgentID:   "codex-local",
				Title:     "PR #42 架构审查",
				Workspace: "/workspace/astrorder",
				Status:    "running",
				UpdatedAt: "2026-12-28T06:50:00Z",
				Tags:      []string{"bot:bot-1"},
			},
			{
				ID:        "sess-main",
				AgentID:   "agy-wsl",
				Title:     "Q4 产品发布主控会话",
				Workspace: "/workspace/product",
				Status:    "idle",
				UpdatedAt: "2026-12-28T06:45:00Z",
			},
		},
		Tasks: []api.Task{
			{ID: "tk-1", SessionID: "sess-grp-1", AgentID: "codex-local", Title: "执行全量竞态测试", Status: "running"},
			{ID: "tk-other", SessionID: "sess-bot-1", AgentID: "codex-local", Title: "无关会话任务", Status: "running"},
		},
	})
	st.SetPluginEnabled("wechat-mp-secret", true)
	return st
}

func assertNoReactivityIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked signal reads (%d): %v", len(u), u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned-signal writes (%d): %v", len(w), w)
	}
	if s := tt.StaticEffects(); len(s) > 0 {
		t.Errorf("unexpected static effects (%d): %v", len(s), s)
	}
}

func newCollabTester(t *testing.T, view func(), w, h int) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	tt := ui.NewTester(view, float32(w), float32(h))
	t.Cleanup(func() {
		assertNoReactivityIssues(t, tt)
		tt.Close()
	})
	return tt
}

func waitUntil(t *testing.T, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()
	t.Fatalf("timed out waiting for %s; rendered texts=%v", desc, tt.Texts())
}

func saveSnapshotIfRequested(t *testing.T, tt *ui.Tester, filename string) {
	t.Helper()
	snapDir := os.Getenv("COLLAB_SNAPSHOT_DIR")
	if snapDir == "" {
		return
	}
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		return
	}
	if f, err := os.Create(filepath.Join(snapDir, filename)); err == nil {
		_ = png.Encode(f, tt.Image())
		_ = f.Close()
	}
}

func TestAllFiveTabsLightAndDarkThemes(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockCollabBackend()
			srv := httptest.NewServer(mock.handler())
			defer srv.Close()

			store := makeSeededCollabStore(tc.dark)
			client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())
			page := NewPage(store, client, Callbacks{})
			defer page.Close()

			tt := newCollabTester(t, func() {
				c := ui.Current()
				c.SetTheme(theme.UITheme(tc.dark))
				page.View()
			}, 1440, 1100)

			// 1. Bots tab (default)
			waitUntil(t, tt, "bots tab content", func() bool {
				return tt.HasText("代码评审专员") && tt.HasText("任务派单台") && tt.HasText("密钥引用 · SECRET VAULT (1)")
			})
			saveSnapshotIfRequested(t, tt, "01_bots_"+tc.name+".png")

			// 2. Groups tab (via SetTab)
			page.SetTab(TabGroups)
			waitUntil(t, tt, "groups tab content", func() bool {
				return tt.HasText("发布评审群") && tt.HasText("架构师") && tt.HasText("发言中")
			})

			// Also verify state.CollabTabStage opens groups + right blackboard/members sidecar
			page.SetTab(state.CollabTabStage)
			tt.Frame()
			if !tt.HasText("群聊黑板与成员") || !tt.HasText("执行全量竞态测试") {
				t.Fatalf("expected Group Sidecar drawer with tasks when SetTab(state.CollabTabStage), texts=%v", tt.Texts())
			}
			saveSnapshotIfRequested(t, tt, "02_groups_stage_"+tc.name+".png")

			// 3. IM Bridge tab (via hyphenated state.CollabTabIMBridge)
			page.SetTab(state.CollabTabIMBridge)
			waitUntil(t, tt, "im_bridge tab content", func() bool {
				return tt.HasText("消息通道") && tt.HasText("微信 iLink Bot") && tt.HasText("Telegram Bot")
			})
			saveSnapshotIfRequested(t, tt, "03_im_bridge_"+tc.name+".png")

			// 4. Share Inbox tab (via clicking top segmented tab)
			if err := tt.Click("分享收件箱"); err != nil {
				t.Fatalf("click 分享收件箱 tab: %v", err)
			}
			waitUntil(t, tt, "share tab content", func() bool {
				return tt.HasText("Q4 产品发布素材包") && tt.HasText("已注册 (windows)")
			})
			saveSnapshotIfRequested(t, tt, "04_share_"+tc.name+".png")

			// 5. WeChat MP tab (via hyphenated state.CollabTabWeChatMP)
			page.SetTab(state.CollabTabWeChatMP)
			waitUntil(t, tt, "wechat_mp tab content", func() bool {
				return tt.HasText("微信公众号零明文发布中枢 (wechat-mp-secret)") && tt.HasText("星序官方公众号") && tt.HasText("零明文代理就绪")
			})
			saveSnapshotIfRequested(t, tt, "05_wechat_mp_"+tc.name+".png")
		})
	}
}

func TestBotsTabCRUDPersonaSecretsAndSessionJump(t *testing.T) {
	mock := newMockCollabBackend()
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()

	store := makeSeededCollabStore(false)
	client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())

	var openedAgent, openedSession string
	page := NewPage(store, client, Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			openedAgent = agentID
			openedSession = sessionID
		},
	})
	defer page.Close()

	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1440, 1600)

	waitUntil(t, tt, "initial bots loaded", func() bool {
		return tt.HasText("代码评审专员") && tt.HasText("PR #42 架构审查") && tt.HasText("总览与派单")
	})

	// 0. Search filtering hides non-matching bots and restores when cleared
	page.botSearch = "公众号"
	page.bump()
	tt.Frame()
	if tt.HasText("代码评审专员") && !tt.HasText("公众号发布助手") {
		t.Fatalf("expected search filter to match 公众号发布助手")
	}
	page.botSearch = ""
	page.bump()
	tt.Frame()

	// 1. Switch to AGENTS.md tab, save persona & toggle preview
	if err := tt.Click("人设 AGENTS.md"); err != nil {
		t.Fatalf("click 人设 AGENTS.md tab: %v", err)
	}
	tt.Frame()
	page.botAgentsDraft = "# 角色定位\n更新后的架构审查规则与安全边界。"
	page.bump()
	tt.Frame()
	if err := tt.Click("保存人设"); err != nil {
		t.Fatalf("click 保存人设: %v", err)
	}
	waitUntil(t, tt, "SaveBotAgentsMD call", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return strings.Contains(mock.lastSavedMD, "更新后的架构审查规则")
	})

	if err := tt.Click("预览人设"); err != nil {
		t.Fatalf("click 预览人设: %v", err)
	}
	tt.Frame()
	if !tt.HasText("更新后的架构审查规则与安全边界。") {
		t.Fatalf("expected rendered markdown preview of AGENTS.md, texts=%v", tt.Texts())
	}

	// 2. Switch to Settings tab -> Bind & Unbind Secret Vault secret (zero-exposure)
	if err := tt.Click("配置与协作"); err != nil {
		t.Fatalf("click 配置与协作 tab: %v", err)
	}
	waitUntil(t, tt, "settings secrets visible", func() bool {
		return tt.HasText("Secret Vault 密钥绑定（零明文安全授权）") && tt.HasText("GitHub 发布令牌 (github_pat)")
	})
	if err := tt.Click("绑定密钥"); err != nil {
		t.Fatalf("click 绑定密钥: %v", err)
	}
	waitUntil(t, tt, "secret bound to bot", func() bool {
		return tt.HasText("github_pat") && tt.HasText("已授权 2 项")
	})

	// Unbind the newly bound secret
	if err := tt.Click("取消绑定 github_pat"); err != nil {
		t.Fatalf("click 取消绑定 github_pat: %v", err)
	}
	waitUntil(t, tt, "secret unbound", func() bool {
		return tt.HasText("已授权 1 项")
	})

	// 3. Switch back to Dispatch tab -> Click bot session row -> fires cb.OnOpenSession
	if err := tt.Click("总览与派单"); err != nil {
		t.Fatalf("click 总览与派单 tab: %v", err)
	}
	tt.Frame()
	if err := tt.Click("打开会话 PR #42 架构审查"); err != nil {
		t.Fatalf("click bot session row: %v", err)
	}
	if openedAgent != "codex-local" || openedSession != "sess-bot-1" {
		t.Fatalf("OnOpenSession = (%q, %q), want (codex-local, sess-bot-1)", openedAgent, openedSession)
	}

	// 4. Create new bot via "+ 新建机器人" modal
	if err := tt.Click("+ 新建机器人"); err != nil {
		t.Fatalf("click + 新建机器人: %v", err)
	}
	tt.Frame()
	if !tt.HasText("新建专才机器人") {
		t.Fatalf("expected create bot modal open, texts=%v", tt.Texts())
	}
	page.botCreateName = "自动化测试专员"
	page.botCreateSlug = "qa-bot"
	page.botCreateWorkspace = "/workspace/qa"
	page.bump()
	tt.Frame()
	if err := tt.Click("确认创建"); err != nil {
		t.Fatalf("click 确认创建: %v", err)
	}
	waitUntil(t, tt, "created bot appears", func() bool {
		return tt.HasText("自动化测试专员") && mock.hasHit("POST /api/v1/bots")
	})

	// 5. Switch to Settings tab -> Delete bot with confirmation modal
	if err := tt.Click("配置与协作"); err != nil {
		t.Fatalf("click 配置与协作 tab before delete: %v", err)
	}
	tt.Frame()
	if err := tt.Click("删除机器人"); err != nil {
		t.Fatalf("click 删除机器人: %v", err)
	}
	tt.Frame()
	if !tt.HasText("确认删除机器人") {
		t.Fatalf("expected delete confirmation modal, texts=%v", tt.Texts())
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	waitUntil(t, tt, "bot deleted", func() bool {
		return mock.hasHit("DELETE /api/v1/bots/bot-new") && !tt.HasText("自动化测试专员")
	})

	// 6. Switch back to Dispatch tab -> Quick dispatch invoke bot
	if err := tt.Click("总览与派单"); err != nil {
		t.Fatalf("click 总览与派单 tab before invoke: %v", err)
	}
	tt.Frame()
	page.botInvokePrompt = "巡检构建状态"
	page.bump()
	tt.Frame()
	if err := tt.Click("派发任务"); err != nil {
		t.Fatalf("click 派发任务: %v", err)
	}
	waitUntil(t, tt, "bot invoked", func() bool {
		return mock.hasHit("POST /api/v1/bots/bot-1/invoke") && tt.HasText("打开派单会话")
	})
}

func TestGroupsAndCollabStageTab(t *testing.T) {
	mock := newMockCollabBackend()
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()

	store := makeSeededCollabStore(true)
	client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())
	page := NewPage(store, client, Callbacks{})
	defer page.Close()
	page.SetTab(TabGroups)

	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(true))
		page.View()
	}, 1440, 1100)

	waitUntil(t, tt, "group messages loaded", func() bool {
		return tt.HasText("发布评审群") && tt.HasText("审查结论") && tt.HasText("架构师")
	})

	// Blackboard Sidecar drawer auto-opens when blackboard has entries (and toggles via "黑板")
	waitUntil(t, tt, "sidecar blackboard and tasks loaded", func() bool {
		return tt.HasText("群聊黑板与成员") && tt.HasText("#release_gate") && tt.HasText("执行全量竞态测试")
	})
	if tt.HasText("无关会话任务") {
		t.Fatalf("expected unrelated session task filtered out of group sidecar")
	}
	if !tt.HasText("正在执行任务") {
		t.Fatalf("expected live per-member activity card showing 正在执行任务")
	}
	if err := tt.Click("黑板"); err != nil {
		t.Fatalf("click 黑板 to close sidecar: %v", err)
	}
	tt.Frame()
	if tt.HasText("群聊黑板与成员") {
		t.Fatalf("expected sidecar closed after toggling 黑板")
	}
	if err := tt.Click("黑板"); err != nil {
		t.Fatalf("click 黑板 to reopen sidecar: %v", err)
	}
	tt.Frame()
	if !tt.HasText("群聊黑板与成员") {
		t.Fatalf("expected sidecar reopened after toggling 黑板")
	}

	// Send group message via bottom composer
	page.groupComposer = "@研发官 请合并最终回归结果"
	page.bump()
	tt.Frame()
	if err := tt.Click("发送群消息"); err != nil {
		t.Fatalf("click 发送群消息: %v", err)
	}
	waitUntil(t, tt, "group message posted", func() bool {
		mock.mu.Lock()
		sent := mock.lastSentGroup.Text
		mock.mu.Unlock()
		return sent == "@研发官 请合并最终回归结果" && tt.HasText("@研发官 请合并最终回归结果")
	})

	// Create new group via "+ 新建群聊" modal with per-member model / thinking effort / approval policy
	if err := tt.Click("+ 新建群聊"); err != nil {
		t.Fatalf("click + 新建群聊: %v", err)
	}
	tt.Frame()
	if !tt.HasText("添加 Agent") && !tt.HasText("手动添加 Agent") {
		t.Fatalf("expected agent picker in create group modal")
	}
	page.groupCreateName = "发布应急响应组"
	page.groupCreateDesc = "线上变更协同"
	page.addGroupAgentMember(api.Agent{ID: "codex-local", Kind: "codex", Name: "Codex", ConnectionID: "local", Status: "ready"})
	page.groupCreateDrafts[0].ModelKey = encodeModelKey("openai", "gpt-5.6-sol")
	page.groupCreateDrafts[0].Effort = "high"
	page.groupCreateDrafts[0].Approval = "full_access"
	tt.Frame()
	if !tt.HasText("模型") || !tt.HasText("思考强度") || !tt.HasText("审批模式") {
		t.Fatalf("expected model / thinking effort / approval controls on member card")
	}
	if err := tt.Click("创建群聊"); err != nil {
		t.Fatalf("click 创建群聊: %v", err)
	}
	waitUntil(t, tt, "new group created", func() bool {
		return mock.hasHit("POST /api/v1/bot-groups") && tt.HasText("发布应急响应组")
	})

	// Stop, Retry, and Delete confirmation on newly created group
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("click 停止: %v", err)
	}
	waitUntil(t, tt, "group stopped", func() bool {
		page.mu.Lock()
		busy := page.groupActionBusy
		page.mu.Unlock()
		return mock.hasHit("POST /api/v1/bot-groups/grp-new/stop") && busy == ""
	})
	tt.Frame()
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试: %v", err)
	}
	waitUntil(t, tt, "group retried", func() bool {
		page.mu.Lock()
		busy := page.groupActionBusy
		page.mu.Unlock()
		return mock.hasHit("POST /api/v1/bot-groups/grp-new/retry") && busy == ""
	})
	tt.Frame()
	if err := tt.Click("删除群聊"); err != nil {
		t.Fatalf("click 删除群聊: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	waitUntil(t, tt, "group deleted", func() bool {
		return mock.hasHit("DELETE /api/v1/bot-groups/grp-new") && !tt.HasText("发布应急响应组")
	})
}

func TestIMBridgeTabQRConfigBindingsAndQuickPush(t *testing.T) {
	mock := newMockCollabBackend()
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()

	store := makeSeededCollabStore(false)
	client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())
	page := NewPage(store, client, Callbacks{})
	defer page.Close()
	page.SetTab(TabIMBridge)

	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1440, 1800)

	waitUntil(t, tt, "im-bridge overview loaded", func() bool {
		return tt.HasText("微信 iLink Bot") && tt.HasText("研发通知群")
	})

	// 1. WeChat QR login trigger & live polling status
	if err := tt.Click("扫码登录"); err != nil {
		t.Fatalf("click 扫码登录: %v", err)
	}
	waitUntil(t, tt, "qr session started", func() bool {
		return mock.hasHit("POST /api/v1/ext/im-bridge/channels/wechat/qr-start") && tt.HasText("等待微信扫码…")
	})

	if err := tt.Click("刷新扫码状态"); err != nil {
		t.Fatalf("click 刷新扫码状态: %v", err)
	}
	waitUntil(t, tt, "qr session confirmed", func() bool {
		return mock.hasHit("GET /api/v1/ext/im-bridge/channels/wechat/qr-status") && tt.HasText("微信 iLink 已登录并连接")
	})

	// 2. Switch to Telegram channel -> Test Connection & Reconnect & Save
	if err := tt.Click("选择通道 Telegram Bot"); err != nil {
		t.Fatalf("click Telegram channel card: %v", err)
	}
	tt.Frame()
	if err := tt.Click("测试连接"); err != nil {
		t.Fatalf("click 测试连接: %v", err)
	}
	waitUntil(t, tt, "telegram test passed", func() bool {
		return mock.hasHit("POST /api/v1/ext/im-bridge/channels/telegram/test") && tt.HasText("Telegram 连通正常")
	})
	if err := tt.Click("重连"); err != nil {
		t.Fatalf("click 重连: %v", err)
	}
	waitUntil(t, tt, "telegram reconnected", func() bool {
		return mock.hasHit("POST /api/v1/ext/im-bridge/channels/telegram/reconnect")
	})

	// 3. Switch to 路由与通知 tab -> Upsert & delete recipient/session binding
	if err := tt.Click("路由与通知"); err != nil {
		t.Fatalf("click 路由与通知 tab: %v", err)
	}
	tt.Frame()
	page.bindChannel = "wechat"
	page.bindTargetID = "wx-user-88"
	page.bindBotID = "bot-1"
	page.bump()
	tt.Frame()
	if err := tt.Click("保存绑定"); err != nil {
		t.Fatalf("click 保存绑定: %v", err)
	}
	waitUntil(t, tt, "binding upserted", func() bool {
		return mock.hasHit("PUT /api/v1/ext/im-bridge/bindings") && tt.HasText("删除绑定 wechat:wx-user-88")
	})
	tt.Frame()

	if err := tt.Click("删除绑定 wechat:wx-user-88"); err != nil {
		t.Fatalf("click 删除绑定: %v", err)
	}
	waitUntil(t, tt, "binding deleted", func() bool {
		return mock.hasHit("DELETE /api/v1/ext/im-bridge/bindings/wechat:wx-user-88") && !tt.HasText("wx-user-88")
	})

	// 4. Switch to 发送与日志 tab -> Quick direct push message/file form
	if err := tt.Click("发送与日志"); err != nil {
		t.Fatalf("click 发送与日志 tab: %v", err)
	}
	tt.Frame()
	page.pushChannel = "telegram"
	page.pushTarget = "998877"
	page.pushText = "构建完成，请查收产物"
	page.pushAttachmentID = "att-release-zip"
	page.bump()
	tt.Frame()
	if err := tt.Click("立即推送"); err != nil {
		t.Fatalf("click 立即推送: %v", err)
	}
	waitUntil(t, tt, "IM message sent", func() bool {
		mock.mu.Lock()
		sent := mock.lastSentIM
		mock.mu.Unlock()
		return sent.Text == "构建完成，请查收产物" && sent.AttachmentID == "att-release-zip"
	})
}

func TestShareInboxTabStatusPromoteDismissAndDelete(t *testing.T) {
	mock := newMockCollabBackend()
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()

	store := makeSeededCollabStore(false)
	client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())

	var jumpedAgent, jumpedSession string
	page := NewPage(store, client, Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			jumpedAgent = agentID
			jumpedSession = sessionID
		},
	})
	defer page.Close()
	page.SetTab(TabShare)

	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1440, 1100)

	waitUntil(t, tt, "share inbox loaded", func() bool {
		return tt.HasText("已注册 (windows)") && tt.HasText("Q4 产品发布素材包") && tt.HasText("architecture.png")
	})

	// 1. Promote attachments & route into session
	if err := tt.Click("转入会话/提升附件"); err != nil {
		t.Fatalf("click 转入会话/提升附件: %v", err)
	}
	waitUntil(t, tt, "share promoted", func() bool {
		page.mu.Lock()
		busy := page.shareActionBusy
		page.mu.Unlock()
		return mock.hasHit("POST /api/v1/share-inbox/si-1/promote-attachments") && tt.HasText("已提升 1 个附件") && busy == ""
	})
	tt.Frame()
	if jumpedAgent == "" || jumpedSession == "" {
		t.Fatalf("expected OnOpenSession to fire on promote, got (%q, %q)", jumpedAgent, jumpedSession)
	}

	// 2. Quick imShare forward
	if err := tt.Click("转发微信"); err != nil {
		t.Fatalf("click 转发微信: %v", err)
	}
	waitUntil(t, tt, "imShare forward sent", func() bool {
		page.mu.Lock()
		busy := page.shareActionBusy
		page.mu.Unlock()
		return mock.hasHit("POST /api/v1/ext/im-bridge/send") && busy == ""
	})
	tt.Frame()

	// 3. Dismiss first item
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("click 忽略: %v", err)
	}
	waitUntil(t, tt, "share dismissed", func() bool {
		page.mu.Lock()
		busy := page.shareActionBusy
		page.mu.Unlock()
		return mock.hasHit("POST /api/v1/share-inbox/si-1/dismiss") && !tt.HasText("Q4 产品发布素材包") && busy == ""
	})
	tt.Frame()

	// 4. Delete second item
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("click 删除: %v", err)
	}
	waitUntil(t, tt, "share deleted", func() bool {
		return mock.hasHit("DELETE /api/v1/share-inbox/si-2") && tt.HasText("收件箱为空")
	})
}

func TestWeChatMPTabBrokerReadinessAndProxyTest(t *testing.T) {
	mock := newMockCollabBackend()
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()

	store := makeSeededCollabStore(true)
	client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())
	page := NewPage(store, client, Callbacks{})
	defer page.Close()
	page.SetTab(TabWeChatMP)

	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(true))
		page.View()
	}, 1440, 1400)

	waitUntil(t, tt, "wechat-mp status loaded", func() bool {
		return tt.HasText("星序官方公众号") && tt.HasText("stable_token 代换就绪") && tt.HasText("wx1234567890abcdef")
	})

	// Quick draft inspection via WeChatMPProxyHTTP
	if err := tt.Click("查询草稿箱列表"); err != nil {
		t.Fatalf("click 查询草稿箱列表: %v", err)
	}
	waitUntil(t, tt, "draft batchget proxy result", func() bool {
		mock.mu.Lock()
		capName := mock.lastProxyCap
		target := mock.lastProxyURL
		mock.mu.Unlock()
		return capName == "secrets.http" &&
			strings.Contains(target, "draft/batchget") &&
			tt.HasText("共 5 条记录")
	})

	// Quick permanent media inspection
	if err := tt.Click("查询永久素材"); err != nil {
		t.Fatalf("click 查询永久素材: %v", err)
	}
	waitUntil(t, tt, "material batchget proxy call", func() bool {
		mock.mu.Lock()
		target := mock.lastProxyURL
		mock.mu.Unlock()
		return strings.Contains(target, "material/batchget_material")
	})

	// Credential health check (TestSecret)
	if err := tt.Click("体检 wechat_mp_main"); err != nil {
		t.Fatalf("click 体检 wechat_mp_main: %v", err)
	}
	waitUntil(t, tt, "secret tested", func() bool {
		return mock.hasHit("POST /api/v1/secrets/sec-wx/test") && tt.HasText("体检通过")
	})

	// Verify IP whitelist error diagnostics helper
	if hint := diagnoseWeChatMPError(`{"errcode":40164,"errmsg":"invalid ip 1.2.3.4"}`); !strings.Contains(hint, "IP 白名单") {
		t.Fatalf("expected IP whitelist diagnostic hint, got %q", hint)
	}
}

func TestOfflineAndNilSafety(t *testing.T) {
	page := NewPage(nil, nil, Callbacks{})
	defer page.Close()

	for _, dark := range []bool{false, true} {
		for _, tab := range []string{TabBots, TabGroups, TabIMBridge, TabShare, TabWeChatMP} {
			name := fmt.Sprintf("dark_%v_%s", dark, tab)
			t.Run(name, func(t *testing.T) {
				page.SetTab(tab)
				tt := newCollabTester(t, func() {
					c := ui.Current()
					c.SetTheme(theme.UITheme(dark))
					page.View()
				}, 1280, 800)
				tt.Frame()
				if !tt.HasText("协作与 IM 中心") {
					t.Fatalf("expected top header in offline mode tab=%s dark=%v", tab, dark)
				}
			})
		}
	}
}

func TestCollabViewSingleTabAll6Workspaces(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockCollabBackend()
			srv := httptest.NewServer(mock.handler())
			defer srv.Close()

			store := makeSeededCollabStore(tc.dark)
			client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())
			var openedAgent, openedSess string
			page := NewPage(store, client, Callbacks{
				OnOpenSession: func(agentID, sessionID string) {
					openedAgent, openedSess = agentID, sessionID
				},
			})
			defer page.Close()

			activeTab := ui.NewSignal(TabBots)
			tt := newCollabTester(t, func() {
				c := ui.Current()
				c.SetTheme(theme.UITheme(tc.dark))
				ui.Dynamic(func() {
					page.ViewSingleTab(activeTab.Get())
				})
			}, 1360, 1000)

			// 1. Bots directly (no top 5-domain mega-bucket tab bar)
			activeTab.Set(TabBots)
			waitUntil(t, tt, "single bots loaded", func() bool {
				return tt.HasText("代码评审专员") && tt.HasText("任务派单台") && tt.HasText("总览与派单")
			})
			if tt.HasText("协作与 IM 中心") {
				t.Fatalf("ViewSingleTab(bots) must NOT render top 5-domain mega-bucket bar")
			}

			// 2. Stage directly ("stage" shows authentic 1:1 Studio Floor "工位大厅")
			activeTab.Set(TabStage)
			waitUntil(t, tt, "single stage loaded", func() bool {
				return tt.HasText("工位大厅") &&
					tt.HasText("发布评审群") &&
					tt.HasText("架构师") &&
					tt.HasText("执行全量竞态测试") &&
					tt.HasText("#release_gate")
			})
			if tt.HasText("协作与 IM 中心") {
				t.Fatalf("ViewSingleTab(stage) must NOT render top 5-domain mega-bucket bar")
			}
			// Clicking a session desk card on Stage triggers OnOpenSession
			if err := tt.Click("工位会话 PR #42 架构审查"); err != nil {
				t.Fatalf("click stage session desk: %v", err)
			}
			if openedAgent != "codex-local" || openedSess != "sess-bot-1" {
				t.Fatalf("stage desk click OnOpenSession = (%q, %q), want (codex-local, sess-bot-1)", openedAgent, openedSess)
			}

			// 3. Groups directly (after stage, groups renders cleanly without top mega-bucket bar)
			activeTab.Set(TabGroups)
			waitUntil(t, tt, "single groups loaded", func() bool {
				return tt.HasText("发布评审群") && tt.HasText("审查结论")
			})
			if tt.HasText("协作与 IM 中心") {
				t.Fatalf("ViewSingleTab(groups) must NOT render top 5-domain mega-bucket bar")
			}

			// 4. IM Bridge directly (also test hyphenated alias "im-bridge")
			activeTab.Set(state.CollabTabIMBridge)
			waitUntil(t, tt, "single im_bridge loaded", func() bool {
				return tt.HasText("消息通道") && tt.HasText("微信 iLink Bot") && tt.HasText("通道管理")
			})
			if tt.HasText("协作与 IM 中心") {
				t.Fatalf("ViewSingleTab(im-bridge) must NOT render top 5-domain mega-bucket bar")
			}

			// 5. Share Inbox directly
			activeTab.Set(TabShare)
			waitUntil(t, tt, "single share loaded", func() bool {
				return tt.HasText("Q4 产品发布素材包") && tt.HasText("已注册 (windows)")
			})
			if tt.HasText("协作与 IM 中心") {
				t.Fatalf("ViewSingleTab(share) must NOT render top 5-domain mega-bucket bar")
			}

			// 6. WeChat MP directly (hyphenated alias "wechat-mp")
			activeTab.Set(state.CollabTabWeChatMP)
			waitUntil(t, tt, "single wechat_mp loaded", func() bool {
				return tt.HasText("微信公众号零明文发布中枢 (wechat-mp-secret)") && tt.HasText("星序官方公众号")
			})
			if tt.HasText("协作与 IM 中心") {
				t.Fatalf("ViewSingleTab(wechat-mp) must NOT render top 5-domain mega-bucket bar")
			}
		})
	}
}

func TestAuditSnapshots1440x900(t *testing.T) {
	outDir := os.Getenv("AUDIT_SNAPSHOT_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}

	mock := newMockCollabBackend()
	// Enrich mock data for rich, realistic 1440x900 visual audit snapshots.
	mock.bots[0].Presets = []api.BotPreset{
		{ID: "pr-1", Label: "PR 深度审查", Title: "PR 审查", Prompt: "请检查最新提交的并发安全、边界条件与单元测试覆盖率。"},
		{ID: "pr-2", Label: "发版前回归", Title: "发版回归", Prompt: "运行全量 go vet 与 go test -race 并整理变更清单。"},
	}
	mock.bots[0].Skills = []api.BotSkillSummary{
		{Slug: "go-race-audit", Name: "Go 竞态审计", Description: "自动检测 goroutine 竞态与锁顺序风险"},
		{Slug: "ui-1to1-check", Name: "1:1 视觉走查", Description: "比对原始设计稿与渲染快照"},
	}
	mock.bots[0].DefaultModel = "gpt-5.4"
	mock.bots[0].HasAgentsMD = true
	mock.bots[0].OfficeMode = true
	mock.groupMsgs["grp-1"] = append(mock.groupMsgs["grp-1"],
		api.BotGroupMessage{
			ID:         "gm-2",
			GroupID:    "grp-1",
			SenderType: "user",
			SenderName: "你",
			Text:       "@研发官 请确认 `collab` 和 `meetings` 的 1:1 视觉快照是否全部通过验收。",
			Mentions:   []string{"研发官"},
			CreatedAt:  "2026-12-28T06:12:00Z",
		},
		api.BotGroupMessage{
			ID:         "gm-3",
			GroupID:    "grp-1",
			SenderType: "bot",
			SenderID:   "agy-wsl",
			SenderName: "研发官",
			Text:       "已收到！正在复核 5 个核心页面的 1440×900 渲染快照与黑板同步状态，预计 2 分钟内给出最终验收报告。",
			HopCount:   2,
			CreatedAt:  "2026-12-28T06:13:00Z",
			SessionID:  "sess-grp-2",
		},
	)
	mock.imOverview.RecentLogs = append(mock.imOverview.RecentLogs,
		api.IMMessageLogEntry{ID: "lg-2", Direction: "in", Channel: "wechat", TargetID: "wx-u-01", Kind: "text", Summary: "/status 查看当前所有专才 Bot 进度", Status: "delivered", Timestamp: "2026-12-28T06:34:00Z"},
		api.IMMessageLogEntry{ID: "lg-3", Direction: "out", Channel: "wechat", TargetID: "wx-u-01", Kind: "text", Summary: "代码评审专员已完成 PR #42 架构审查", Status: "delivered", Timestamp: "2026-12-28T06:35:00Z"},
	)

	srv := httptest.NewServer(mock.handler())
	defer srv.Close()

	store := makeSeededCollabStore(false)
	store.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "codex-local", Kind: "codex", Name: "Codex"},
			{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
			{ID: "claude-ops", Kind: "claude", Name: "Claude"},
		},
		Sessions: []api.Session{
			{ID: "sess-bot-1", AgentID: "codex-local", Title: "PR #42 架构审查", Workspace: "/workspace/astrorder", ProjectName: "Astrorder MyGo", Status: "running", SelectedModel: "gpt-5.4", UpdatedAt: "2026-12-28T06:50:00Z", Tags: []string{"bot:bot-1"}},
			{ID: "sess-appr-1", AgentID: "claude-ops", Title: "发布审批门禁核验", Workspace: "/workspace/astrorder", ProjectName: "Astrorder MyGo", Status: "waiting_approval", SelectedModel: "claude-sonnet-4", UpdatedAt: "2026-12-28T06:48:00Z"},
			{ID: "sess-main", AgentID: "agy-wsl", Title: "Q4 产品发布主控会话", Workspace: "/workspace/product", ProjectName: "Q4 Launch", Status: "idle", SelectedModel: "gemini-2.5-pro", UpdatedAt: "2026-12-28T06:45:00Z"},
		},
		Tasks: []api.Task{
			{ID: "tk-1", SessionID: "sess-bot-1", AgentID: "codex-local", Title: "执行全量竞态测试", Status: "running"},
			{ID: "tk-2", SessionID: "sess-bot-1", AgentID: "codex-local", Title: "生成 1440x900 审计截图", Status: "completed"},
		},
	})
	client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())
	page := NewPage(store, client, Callbacks{})
	defer page.Close()

	activeTab := ui.NewSignal(TabBots)
	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		ui.Dynamic(func() {
			page.ViewSingleTab(activeTab.Get())
		})
	}, 1440, 900)

	writePNG := func(name string) {
		tt.Frame()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	// 1. Bots
	activeTab.Set(TabBots)
	waitUntil(t, tt, "audit bots", func() bool {
		return tt.HasText("代码评审专员") && tt.HasText("PR 深度审查") && tt.HasText("Go 竞态审计")
	})
	writePNG("audit_bots.png")

	// 2. Groups
	activeTab.Set(TabGroups)
	waitUntil(t, tt, "audit groups", func() bool {
		return tt.HasText("发布评审群") && tt.HasText("群聊黑板与成员") && tt.HasText("#release_gate")
	})
	writePNG("audit_groups.png")

	// 3. IM Bridge
	activeTab.Set(state.CollabTabIMBridge)
	waitUntil(t, tt, "audit im_bridge", func() bool {
		return tt.HasText("消息通道") && tt.HasText("微信 iLink Bot") && tt.HasText("IM 快捷指令（点击复制）")
	})
	writePNG("audit_im_bridge.png")

	// 4. Studio Floor
	activeTab.Set(TabStage)
	waitUntil(t, tt, "audit studio", func() bool {
		return tt.HasText("工位大厅") && tt.HasText("茶水吧台") && tt.HasText("PR #42 架构审查")
	})
	writePNG("audit_studio.png")
}

func resolveWideSnapshotDir(t *testing.T) string {
	t.Helper()
	if envDir := strings.TrimSpace(os.Getenv("WIDE_AUDIT_SNAPSHOT_DIR")); envDir != "" {
		if err := os.MkdirAll(envDir, 0o755); err == nil {
			return envDir
		}
	}
	const coordSnapDir = "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"
	if err := os.MkdirAll(coordSnapDir, 0o755); err == nil {
		probe := filepath.Join(coordSnapDir, ".write_probe")
		if f, err := os.Create(probe); err == nil {
			_ = f.Close()
			_ = os.Remove(probe)
			return coordSnapDir
		}
	}
	return t.TempDir()
}

func TestFormatBotEnvLabelFriendlyNames(t *testing.T) {
	agents := map[string]api.Agent{
		"ag-agy-wsl": {
			ID:           "ag-agy-wsl",
			Kind:         "antigravity-ssh",
			Name:         "Antigravity · WSL",
			ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
		},
		"ag-codex-deb": {
			ID:           "ag-codex-deb",
			Kind:         "codex-ssh",
			Name:         "Codex · Debian",
			ConnectionID: "ssh-1a32825b625d4eb4a7b729d5",
		},
		"ag-local": {
			ID:   "ag-local",
			Kind: "codex",
			Name: "Codex",
		},
	}

	cases := []struct {
		name      string
		connID    string
		agentID   string
		want      string
		forbidSub string
	}{
		{"wsl_direct_agent", "ssh-c5f75ce2e7c847daabe75ea7", "ag-agy-wsl", "WSL", "ssh-c5f75ce2"},
		{"debian_by_conn_scan", "ssh-1a32825b625d4eb4a7b729d5", "missing-agent", "Debian", "ssh-1a32825b"},
		{"local_empty", "", "ag-local", "本机", "ssh-"},
		{"local_literal", "local", "ag-local", "本机", "ssh-"},
		{"wsl_prefix_fallback", "wsl:Ubuntu", "", "Ubuntu", "wsl:"},
		{"raw_ssh_hash_fallback", "ssh-9999deadbeefcafebabe1234", "", "SSH", "9999deadbeef"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatBotEnvLabel(tc.connID, tc.agentID, agents)
			if got != tc.want {
				t.Fatalf("formatBotEnvLabel(%q, %q) = %q, want %q", tc.connID, tc.agentID, got, tc.want)
			}
			if tc.forbidSub != "" && strings.Contains(got, tc.forbidSub) {
				t.Fatalf("formatBotEnvLabel leaked raw hash substring %q in %q", tc.forbidSub, got)
			}
		})
	}
}

func TestWideScreen1920x1080ChannelsAndBotsCentered(t *testing.T) {
	mock := newMockCollabBackend()
	mock.bots = []api.BotSummary{
		{
			ID:                  "bot-local",
			Slug:                "reviewer",
			Name:                "代码评审专员",
			Description:         "专注 Go / TS 架构审查与回归验证",
			Icon:                "code",
			Workspace:           "/workspace/astrorder",
			ConnectionID:        "local",
			DefaultAgentID:      "codex-local",
			DefaultModel:        "gpt-5.4",
			DefaultApprovalMode: "on-request",
			HasAgentsMD:         true,
			SessionCount:        3,
			Skills: []api.BotSkillSummary{
				{Slug: "go-race-audit", Name: "Go 竞态审计", Description: "自动检测 goroutine 竞态与锁顺序风险"},
			},
			SecretBindings: []api.BotSecretBinding{
				{SecretID: "sec-wx", Alias: "wechat_mp", AllowEnvExec: false},
			},
		},
		{
			ID:                  "bot-wsl",
			Slug:                "mygo-studio",
			Name:                "星序原生研发官",
			Description:         "负责 MyGo 原生客户端 1:1 视觉走查与性能调优",
			Icon:                "spark",
			Workspace:           "/home/luwei/workspace/glwlg/astrorder",
			ConnectionID:        "ssh-c5f75ce2e7c847daabe75ea7",
			DefaultAgentID:      "agy-wsl",
			DefaultModel:        "gemini-4-neon-xhigh",
			DefaultApprovalMode: "auto",
			OfficeMode:          true,
			HasAgentsMD:         true,
			RunningCount:        1,
			SessionCount:        6,
			AgentConfigs: []api.BotAgentConfig{
				{AgentID: "agy-wsl", Model: "gemini-4-neon-xhigh", IsDefault: true},
				{AgentID: "codex-wsl", Model: "gpt-5.4"},
			},
			Presets: []api.BotPreset{
				{ID: "p1", Label: "1:1 宽屏走查", Title: "1920px 宽屏布局核验", Prompt: "在 1920×1080 下验证消息通道与 Bot 页面居中对齐并输出截图。"},
				{ID: "p2", Label: "全量竞态回归", Title: "竞态与 WASM 校验", Prompt: "运行 go vet、go test -race 与 js/wasm 编译验证。"},
			},
			Skills: []api.BotSkillSummary{
				{Slug: "ui-1to1-check", Name: "1:1 视觉走查", Description: "比对原始 React WebView 设计稿与 MyGo 渲染快照", Path: ".agents/skills/ui-1to1-check/SKILL.md"},
				{Slug: "go-race-audit", Name: "Go 竞态审计", Description: "自动检测 goroutine 竞态与锁顺序风险", Path: ".agents/skills/go-race-audit/SKILL.md"},
			},
			SecretBindings: []api.BotSecretBinding{
				{SecretID: "sec-wx", Alias: "wechat_mp", AllowEnvExec: false},
			},
		},
		{
			ID:                  "bot-debian",
			Slug:                "ops-debian",
			Name:                "Debian 巡检助手",
			Description:         "生产节点日志巡检与告警自愈",
			Icon:                "ops",
			Workspace:           "/srv/astrorder-ops",
			ConnectionID:        "ssh-1a32825b625d4eb4a7b729d5",
			DefaultAgentID:      "codex-debian",
			DefaultModel:        "gpt-5.4",
			DefaultApprovalMode: "on-request",
			SessionCount:        2,
		},
		{
			ID:             "bot-ssh-orphan",
			Slug:           "remote-runner",
			Name:           "远程构建节点",
			Description:    "独立远端构建任务执行器",
			Icon:           "data",
			Workspace:      "/opt/builds/astrorder",
			ConnectionID:   "ssh-9999deadbeefcafebabe1234",
			DefaultAgentID: "unknown-ssh-agent",
			SessionCount:   1,
		},
	}
	mock.botDocs["bot-wsl"] = api.BotDocsResponse{
		AgentsMDPath:   "/home/luwei/workspace/glwlg/astrorder/AGENTS.md",
		AgentsMDExists: true,
		AgentsMD:       "# 角色定位\n负责 Astrorder MyGo 原生客户端 1:1 视觉还原、宽屏对称布局校验与全量竞态回归。\n\n## 交付标准\n- 所有 UI 修改必须附带 1920×1080 渲染截图与几何断言。",
		Skills:         mock.bots[1].Skills,
	}
	mock.botShares["bot-wsl"] = []api.BotShareBrief{
		{ID: "sh-wsl-1", BotID: "bot-wsl", PublicURL: "https://share.local/sh-wsl-1", VisitCount: 4},
	}
	mock.imOverview.RecentLogs = append(mock.imOverview.RecentLogs,
		api.IMMessageLogEntry{ID: "lg-2", Direction: "in", Channel: "wechat", TargetID: "wx-u-01", Kind: "text", Summary: "/status 查看当前所有专才 Bot 进度", Status: "delivered", Timestamp: "2026-12-28T06:34:00Z"},
		api.IMMessageLogEntry{ID: "lg-3", Direction: "out", Channel: "wechat", TargetID: "wx-u-01", Kind: "text", Summary: "星序原生研发官已完成 1920×1080 布局巡检", Status: "delivered", Timestamp: "2026-12-28T06:35:00Z"},
	)

	srv := httptest.NewServer(mock.handler())
	defer srv.Close()

	store := makeSeededCollabStore(false)
	store.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "codex-local", Kind: "codex", Name: "Codex"},
			{ID: "agy-wsl", Kind: "antigravity-ssh", Name: "Antigravity · WSL", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7"},
			{ID: "codex-wsl", Kind: "codex-ssh", Name: "Codex · WSL", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7"},
			{ID: "codex-debian", Kind: "codex-ssh", Name: "Codex · Debian", ConnectionID: "ssh-1a32825b625d4eb4a7b729d5"},
		},
		Sessions: []api.Session{
			{ID: "sess-wsl-1", AgentID: "agy-wsl", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", Title: "1920×1080 宽屏居中布局改造", Workspace: "/home/luwei/workspace/glwlg/astrorder", Status: "running", UpdatedAt: "2026-12-28T06:55:00Z", Tags: []string{"bot:bot-wsl"}},
			{ID: "sess-wsl-2", AgentID: "codex-wsl", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", Title: "Bot 头部友好环境名解析与测试", Workspace: "/home/luwei/workspace/glwlg/astrorder", Status: "idle", UpdatedAt: "2026-12-28T06:40:00Z", Tags: []string{"bot:bot-wsl"}},
			{ID: "sess-wsl-3", AgentID: "agy-wsl", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", Title: "发布门禁审批核查", Workspace: "/home/luwei/workspace/glwlg/astrorder", Status: "waiting_approval", UpdatedAt: "2026-12-28T06:25:00Z", Tags: []string{"bot:bot-wsl"}},
		},
	})
	// Simulate sidebar Bot jump button setting SelectedBotID before opening Bots page.
	store.Update(func(st *state.State) {
		st.SelectedBotID = "bot-wsl"
	})

	client := api.NewClientWithHTTP(srv.URL, "test-tok", srv.Client())
	page := NewPage(store, client, Callbacks{})
	defer page.Close()

	const winW, winH = 1920, 1080
	activeTab := ui.NewSignal(state.CollabTabIMBridge)
	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		ui.Dynamic(func() {
			page.ViewSingleTab(activeTab.Get())
		})
	}, winW, winH)

	snapDir := resolveWideSnapshotDir(t)
	writeWidePNG := func(name string) {
		tt.Frame()
		f, err := os.Create(filepath.Join(snapDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	// ==================== 1. IM Bridge (1920x1080) ====================
	activeTab.Set(state.CollabTabIMBridge)
	waitUntil(t, tt, "wide im_bridge loaded", func() bool {
		return tt.HasText("消息通道") && tt.HasText("微信 iLink Bot") && tt.HasText("Telegram Bot") && tt.HasText("IM 快捷指令（点击复制）")
	})

	wxRect, ok := tt.Find("选择通道 微信 iLink Bot")
	if !ok {
		t.Fatalf("missing WeChat selector card")
	}
	dtRect, ok := tt.Find("选择通道 钉钉 Stream")
	if !ok {
		t.Fatalf("missing DingTalk selector card")
	}
	tgRect, ok := tt.Find("选择通道 Telegram Bot")
	if !ok {
		t.Fatalf("missing Telegram selector card")
	}

	// Centered symmetrically inside 1920px viewport (expected X ≈ 360, NOT X ≈ 24).
	leftMargin := wxRect.X
	rightMargin := float32(winW) - (tgRect.X + tgRect.W)
	if leftMargin < 250 {
		t.Fatalf("im_bridge body is NOT centered on 1920px viewport: leftMargin=%.1f (wxRect=%+v)", leftMargin, wxRect)
	}
	if math.Abs(float64(leftMargin-rightMargin)) > 8 {
		t.Fatalf("im_bridge margins asymmetric: left=%.1f right=%.1f (wx=%+v tg=%+v)", leftMargin, rightMargin, wxRect, tgRect)
	}
	// Equal 1/3 card widths across the 3 channel selector cards with zero overlap.
	if math.Abs(float64(wxRect.W-dtRect.W)) > 4 || math.Abs(float64(dtRect.W-tgRect.W)) > 4 {
		t.Fatalf("3 channel cards not equal 1/3 widths: wx=%.1f dt=%.1f tg=%.1f", wxRect.W, dtRect.W, tgRect.W)
	}
	if wxRect.X+wxRect.W > dtRect.X || dtRect.X+dtRect.W > tgRect.X {
		t.Fatalf("channel cards overlap: wx=%+v dt=%+v tg=%+v", wxRect, dtRect, tgRect)
	}
	// Masthead inner row aligns cleanly with body rails.
	refRect, ok := tt.Find("刷新")
	if !ok {
		t.Fatalf("missing refresh button in masthead")
	}
	if math.Abs(float64((refRect.X+refRect.W)-(tgRect.X+tgRect.W))) > 10 {
		t.Fatalf("masthead right edge (%.1f) does not align with body right rail (%.1f)", refRect.X+refRect.W, tgRect.X+tgRect.W)
	}
	// 2-column detail grid non-overlapping and inside centered rail.
	saveBtnRect, ok := tt.Find("保存通道配置")
	if !ok {
		t.Fatalf("missing 保存通道配置 button")
	}
	sideLinkRect, ok := tt.Find("详细策略")
	if !ok {
		t.Fatalf("missing 详细策略 link")
	}
	if saveBtnRect.X+saveBtnRect.W >= sideLinkRect.X {
		t.Fatalf("left inspector overlaps right sidecards: saveBtn=%+v sideLink=%+v", saveBtnRect, sideLinkRect)
	}
	if sideLinkRect.X+sideLinkRect.W > tgRect.X+tgRect.W+4 {
		t.Fatalf("right sidecard overflows centered rail: sideLink=%+v railRight=%.1f", sideLinkRect, tgRect.X+tgRect.W)
	}

	writeWidePNG("audit_channels_wide.png")

	// Verify 路由与通知 and 发送与日志 sub-tabs stay symmetrically centered on the same rail.
	if err := tt.Click("路由与通知"); err != nil {
		t.Fatalf("click 路由与通知: %v", err)
	}
	tt.Frame()
	if r, ok := tt.Find("默认路由与主动提醒策略"); !ok || r.X < wxRect.X || r.X > wxRect.X+80 {
		t.Fatalf("routing tab not aligned to centered left rail (railX=%.1f, titleRect=%+v, ok=%v)", wxRect.X, r, ok)
	}
	if err := tt.Click("发送与日志"); err != nil {
		t.Fatalf("click 发送与日志: %v", err)
	}
	tt.Frame()
	if r, ok := tt.Find("快捷发送测试"); !ok || r.X < wxRect.X || r.X > wxRect.X+80 {
		t.Fatalf("activity tab not aligned to centered left rail (railX=%.1f, titleRect=%+v, ok=%v)", wxRect.X, r, ok)
	}

	// ==================== 2. Bots Studio (1920x1080) ====================
	activeTab.Set(TabBots)
	waitUntil(t, tt, "wide bots loaded with sidebar SelectedBotID synced", func() bool {
		return tt.HasText("星序原生研发官") && tt.HasText("1920×1080 宽屏居中布局改造") && tt.HasText("1:1 宽屏走查")
	})

	// Confirm st.SelectedBotID was consumed after jumping to bot-wsl.
	var remainingSelected string
	store.Read(func(st *state.State) {
		remainingSelected = st.SelectedBotID
	})
	if remainingSelected != "" {
		t.Fatalf("expected st.SelectedBotID to be consumed, got %q", remainingSelected)
	}

	// Verify friendly environment labels and ZERO raw ssh-... hashes anywhere on screen.
	if !tt.HasText("WSL") || !tt.HasText("Debian") {
		t.Fatalf("expected friendly environment labels WSL and Debian, texts=%v", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "ssh-c5f75ce2") || strings.Contains(txt, "ssh-1a32825b") || strings.Contains(txt, "ssh-9999dead") {
			t.Fatalf("raw ssh connection hash leaked into Bots UI text: %q", txt)
		}
	}

	// Verify centered workspace inside the right canvas [botRailWidth, 1920] with balanced margins.
	tabDispatchRect, ok := tt.Find("总览与派单")
	if !ok {
		t.Fatalf("missing 总览与派单 tab")
	}
	shareBtnRect, ok := tt.Find("分享中 (1)")
	if !ok {
		t.Fatalf("missing 分享中 (1) header action button")
	}
	canvasLeft := botRailWidth
	botLeftMargin := tabDispatchRect.X - canvasLeft
	botRightMargin := float32(winW) - (shareBtnRect.X + shareBtnRect.W)
	if botLeftMargin < 100 {
		t.Fatalf("bots right workspace is NOT centered inside right canvas: leftMargin=%.1f (tab=%+v)", botLeftMargin, tabDispatchRect)
	}
	if math.Abs(float64(botLeftMargin-botRightMargin)) > 16 {
		t.Fatalf("bots right workspace margins asymmetric: left=%.1f right=%.1f (tab=%+v share=%+v)", botLeftMargin, botRightMargin, tabDispatchRect, shareBtnRect)
	}

	// Verify 2-column dispatch workspace proportions & alignment with header right rail (no blank half-screen).
	invokeBtnRect, ok := tt.Find("派发任务")
	if !ok {
		t.Fatalf("missing 派发任务 button")
	}
	inspCfgRect, ok := tt.Find("前往配置")
	if !ok {
		t.Fatalf("missing inspector 前往配置 link")
	}
	if invokeBtnRect.X+invokeBtnRect.W >= inspCfgRect.X {
		t.Fatalf("dispatch main column overlaps right inspector: invoke=%+v inspCfg=%+v", invokeBtnRect, inspCfgRect)
	}
	if math.Abs(float64((inspCfgRect.X+inspCfgRect.W)-(shareBtnRect.X+shareBtnRect.W))) > 36 {
		t.Fatalf("inspector right edge (%.1f) diverges from header right rail (%.1f)", inspCfgRect.X+inspCfgRect.W, shareBtnRect.X+shareBtnRect.W)
	}

	writeWidePNG("audit_bots_wide.png")

	// Verify ALL 4 Bot sub-tabs align to the exact same centered container rail.
	expectedRailLeft := tabDispatchRect.X
	if err := tt.Click("人设 AGENTS.md"); err != nil {
		t.Fatalf("click 人设 AGENTS.md: %v", err)
	}
	tt.Frame()
	if r, ok := tt.Find("人设与提示词 (AGENTS.md)"); !ok || r.X < expectedRailLeft || r.X > expectedRailLeft+80 {
		t.Fatalf("agents tab not aligned to centered rail (railX=%.1f, rect=%+v, ok=%v)", expectedRailLeft, r, ok)
	}
	if err := tt.Click("技能库 Skills"); err != nil {
		t.Fatalf("click 技能库 Skills: %v", err)
	}
	tt.Frame()
	if r, ok := tt.Find("工作区技能库 (2)"); !ok || r.X < expectedRailLeft || r.X > expectedRailLeft+80 {
		t.Fatalf("skills tab not aligned to centered rail (railX=%.1f, rect=%+v, ok=%v)", expectedRailLeft, r, ok)
	}
	if err := tt.Click("配置与协作"); err != nil {
		t.Fatalf("click 配置与协作: %v", err)
	}
	tt.Frame()
	if r, ok := tt.Find("基础配置与执行策略"); !ok || r.X < expectedRailLeft || r.X > expectedRailLeft+80 {
		t.Fatalf("settings tab not aligned to centered rail (railX=%.1f, rect=%+v, ok=%v)", expectedRailLeft, r, ok)
	}
}

func TestStudioFloorExcludesEphemeralAndPartitionsDesksVsLounge(t *testing.T) {
	now := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	fmtRFC := func(d time.Duration) string {
		return now.Add(d).UTC().Format(time.RFC3339)
	}
	fmtSQLite := func(d time.Duration) string {
		return now.Add(d).UTC().Format("2006-01-02 15:04:05")
	}

	agents := map[string]api.Agent{
		"agy-wsl":     {ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
		"codex-local": {ID: "codex-local", Kind: "codex", Name: "Codex"},
	}

	var sessions []api.Session

	// 1. Seed 60 ephemeral / hidden rail sessions (@research / @self / @swarm worker / @image-generator / side chat / smoke)
	ephemTitles := []string{"@research", "@self", "@swarm worker", "@image-generator", "[侧边聊天]"}
	for i := 0; i < 60; i++ {
		title := ephemTitles[i%len(ephemTitles)]
		st := "idle"
		if i%5 == 0 {
			st = "running"
		}
		isFlagged := true
		nk := "subagent"
		formattedTitle := fmt.Sprintf("%s #%d", title, i)
		if title == "[侧边聊天]" {
			formattedTitle = "[侧边聊天]"
		}
		if i == 59 {
			formattedTitle = "Native Connector Smoke Check"
			nk = "smoke"
			isFlagged = false
		}
		sessions = append(sessions, api.Session{
			ID:         fmt.Sprintf("ephem-%02d", i),
			AgentID:    "agy-wsl",
			Title:      formattedTitle,
			Workspace:  "/workspace/astrorder",
			Status:     st,
			Ephemeral:  isFlagged,
			NativeKind: nk,
			UpdatedAt:  fmtRFC(-time.Duration(i+1) * time.Minute),
		})
	}
	// Exact side-chat marker without Ephemeral flag (legacy build compat)
	sessions = append(sessions, api.Session{
		ID:        "legacy-sidechat",
		AgentID:   "agy-wsl",
		Title:     "[侧边聊天]",
		Workspace: "/workspace/astrorder",
		Status:    "idle",
		UpdatedAt: fmtRFC(-3 * time.Minute),
	})

	// 2. Seed 25 old (3 days ago) idle primary sessions
	for i := 0; i < 25; i++ {
		sessions = append(sessions, api.Session{
			ID:          fmt.Sprintf("old-primary-%02d", i),
			AgentID:     "codex-local",
			Title:       fmt.Sprintf("历史主会话 #%02d", i),
			Workspace:   "/workspace/legacy",
			ProjectName: "LegacyOps",
			Status:      "idle",
			UpdatedAt:   fmtRFC(-72*time.Hour - time.Duration(i)*time.Minute),
		})
	}

	// 3. Seed 3 active/recent primary sessions (1 working with SQLite timestamp, 1 idle 10m ago, 1 idle 2h ago)
	sessions = append(sessions,
		api.Session{
			ID:          "primary-working",
			AgentID:     "codex-local",
			Title:       "核心工位渲染修复",
			Workspace:   "/workspace/astrorder",
			ProjectName: "Astrorder",
			Status:      "running",
			UpdatedAt:   fmtSQLite(-2 * time.Minute),
		},
		api.Session{
			ID:          "primary-recent-10m",
			AgentID:     "agy-wsl",
			Title:       "刚刚聊完的设计评审",
			Workspace:   "/workspace/astrorder",
			ProjectName: "Astrorder",
			Status:      "idle",
			UpdatedAt:   fmtRFC(-10 * time.Minute),
		},
		api.Session{
			ID:          "primary-idle-2h",
			AgentID:     "agy-wsl",
			Title:       "两小时前待命会话",
			Workspace:   "/workspace/docs",
			ProjectName: "DocsPortal",
			Status:      "idle",
			UpdatedAt:   fmtRFC(-2 * time.Hour),
		},
		// Archived session must always be ignored
		api.Session{
			ID:          "primary-archived",
			AgentID:     "codex-local",
			Title:       "已归档主会话",
			Workspace:   "/workspace/astrorder",
			ProjectName: "Astrorder",
			Status:      "idle",
			Archived:    true,
			UpdatedAt:   fmtRFC(-1 * time.Minute),
		},
	)

	page := NewPage(state.NewStore(), nil, Callbacks{})
	defer page.Close()

	// --- Case A: active_priority (default) ---
	snap := page.buildStudioFloorSnapshotAt(sessions, agents, nil, nil, nil, now)

	// TotalUnarchived must count ONLY the 28 primary unarchived sessions (25 old + 3 active/recent)
	if snap.TotalUnarchived != 28 {
		t.Fatalf("TotalUnarchived = %d, want 28", snap.TotalUnarchived)
	}
	if snap.WorkingCount != 1 {
		t.Fatalf("WorkingCount = %d, want 1", snap.WorkingCount)
	}

	// Verify ZERO ephemeral/hidden rail sessions anywhere in Islands, Lounge, or AllActorsByID
	checkNoEphemeral := func(label string, actors []studioActor) {
		t.Helper()
		for _, a := range actors {
			for _, bad := range []string{"@research", "@self", "@swarm worker", "@image-generator", "[侧边聊天]", "Smoke Check", "已归档"} {
				if strings.Contains(a.Name, bad) {
					t.Fatalf("%s leaked hidden/ephemeral session %q (id=%s)", label, a.Name, a.ID)
				}
			}
		}
	}
	var deskActors []studioActor
	for _, isl := range snap.Islands {
		deskActors = append(deskActors, isl.Desks...)
	}
	checkNoEphemeral("desks", deskActors)
	checkNoEphemeral("lounge", snap.LoungeActors)
	for _, a := range snap.AllActorsByID {
		checkNoEphemeral("allActorsByID", []studioActor{a})
	}

	// Desks must hold ONLY the working + 10m-ago recent sessions (exact 2 desks!)
	if len(deskActors) != 2 {
		t.Fatalf("len(deskActors) = %d, want 2 (working + 10m-ago); got=%v", len(deskActors), deskActors)
	}
	if deskActors[0].SessionID != "primary-working" || deskActors[1].SessionID != "primary-recent-10m" {
		t.Fatalf("desk order = [%s, %s], want [primary-working, primary-recent-10m]", deskActors[0].SessionID, deskActors[1].SessionID)
	}

	// Tea Lounge must hold the 2h-ago idle session FIRST + 9 quiet-morning backfilled old sessions = 10 total
	if len(snap.LoungeActors) != 10 {
		t.Fatalf("len(LoungeActors) = %d, want 10 (1 idle-2h + 9 quiet-morning backfill)", len(snap.LoungeActors))
	}
	if snap.LoungeActors[0].SessionID != "primary-idle-2h" {
		t.Fatalf("first LoungeActor = %q, want primary-idle-2h", snap.LoungeActors[0].SessionID)
	}
	if snap.LoungeCount != len(snap.LoungeActors) {
		t.Fatalf("LoungeCount = %d, want %d", snap.LoungeCount, len(snap.LoungeActors))
	}

	// --- Case B: working_only ---
	page.studioFilter = "working_only"
	snapWork := page.buildStudioFloorSnapshotAt(sessions, agents, nil, nil, nil, now)
	var workDesks []studioActor
	for _, isl := range snapWork.Islands {
		workDesks = append(workDesks, isl.Desks...)
	}
	if len(workDesks) != 1 || workDesks[0].SessionID != "primary-working" {
		t.Fatalf("working_only desks = %v, want only primary-working", workDesks)
	}
	if len(snapWork.LoungeActors) != 0 {
		t.Fatalf("working_only lounge must be empty, got %d", len(snapWork.LoungeActors))
	}

	// --- Case C: all_unarchived + Live2D rig budget (MAX_LIVE2D_RIG_BUDGET = 24) ---
	page.studioFilter = "all_unarchived"
	page.studioLoungeEnabled = false
	snapAll := page.buildStudioFloorSnapshotAt(sessions, agents, nil, nil, nil, now)
	var allDesks []studioActor
	for _, isl := range snapAll.Islands {
		allDesks = append(allDesks, isl.Desks...)
	}
	checkNoEphemeral("all_unarchived desks", allDesks)
	if len(allDesks) != 28 {
		t.Fatalf("all_unarchived desks = %d, want 28 primary sessions", len(allDesks))
	}
	rigBudget := studioAnimatedRigIDs(snapAll, maxLive2DRigBudget)
	if len(rigBudget) != maxLive2DRigBudget {
		t.Fatalf("live2d rig budget size = %d, want %d", len(rigBudget), maxLive2DRigBudget)
	}
	if !rigBudget["session:codex-local::primary-working"] {
		t.Fatalf("live2d rig budget must prioritize working actor")
	}

	// --- Case D: quiet studio (no active or <=30m sessions -> seat 8 at desks, rest in lounge) ---
	page.studioFilter = "active_priority"
	page.studioLoungeEnabled = true
	var quietSessions []api.Session
	for i := 0; i < 12; i++ {
		quietSessions = append(quietSessions, api.Session{
			ID:          fmt.Sprintf("quiet-%02d", i),
			AgentID:     "codex-local",
			Title:       fmt.Sprintf("晨间静默会话 #%02d", i),
			Workspace:   "/workspace/astrorder",
			ProjectName: "Astrorder",
			Status:      "idle",
			UpdatedAt:   fmtRFC(-2*time.Hour - time.Duration(i)*10*time.Minute),
		})
	}
	snapQuiet := page.buildStudioFloorSnapshotAt(quietSessions, agents, nil, nil, nil, now)
	var quietDesks []studioActor
	for _, isl := range snapQuiet.Islands {
		quietDesks = append(quietDesks, isl.Desks...)
	}
	if len(quietDesks) != 8 || len(snapQuiet.LoungeActors) != 4 {
		t.Fatalf("quiet studio partition = (%d desks, %d lounge), want (8, 4)", len(quietDesks), len(snapQuiet.LoungeActors))
	}
}

func TestStudioFloorNativeChildrenAndSubagentTasks(t *testing.T) {
	now := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	fmtRFC := func(d time.Duration) string {
		return now.Add(d).UTC().Format(time.RFC3339)
	}

	agents := map[string]api.Agent{
		"agy-wsl":     {ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
		"codex-local": {ID: "codex-local", Kind: "codex", Name: "Codex"},
	}

	sessions := []api.Session{
		{
			ID:          "parent-main",
			AgentID:     "agy-wsl",
			Title:       "主控协调会话",
			Workspace:   "/workspace/astrorder",
			ProjectName: "Astrorder",
			Status:      "idle",
			UpdatedAt:   fmtRFC(-3 * time.Hour), // idle 3h ago, but active child keeps it at desk!
		},
		// 1. Recent active ephemeral child (same agent) -> MUST attach under parent.Children
		{
			ID:              "child-ephem-active",
			AgentID:         "agy-wsl",
			ParentSessionID: "parent-main",
			ParentAgentID:   "agy-wsl",
			Title:           "@research 源码检索",
			Status:          "running",
			Ephemeral:       true,
			NativeKind:      "subagent",
			UpdatedAt:       fmtRFC(-5 * time.Minute),
		},
		// 2. Recent inactive ephemeral child (6h <= 12h, fallback lookup without ParentAgentID) -> MUST attach
		{
			ID:              "child-ephem-recent-idle",
			AgentID:         "codex-local",
			ParentSessionID: "parent-main",
			Title:           "@self 代码复核",
			Status:          "idle",
			Ephemeral:       true,
			NativeKind:      "subagent",
			UpdatedAt:       fmtRFC(-6 * time.Hour),
		},
		// 3. Stale inactive ephemeral child (13h > 12h) -> MUST be dropped
		{
			ID:              "child-ephem-stale-idle",
			AgentID:         "agy-wsl",
			ParentSessionID: "parent-main",
			Title:           "@research 陈旧调研",
			Status:          "idle",
			Ephemeral:       true,
			UpdatedAt:       fmtRFC(-13 * time.Hour),
		},
		// 4. Stale zombie active-marked ephemeral child (25h > 24h) -> MUST be dropped
		{
			ID:              "child-ephem-zombie",
			AgentID:         "agy-wsl",
			ParentSessionID: "parent-main",
			Title:           "@swarm worker 僵尸子代理",
			Status:          "running",
			Ephemeral:       true,
			UpdatedAt:       fmtRFC(-25 * time.Hour),
		},
		// 5. Non-ephemeral native child -> attaches under parent, NOT a top-level desk
		{
			ID:              "child-native-non-ephem",
			AgentID:         "agy-wsl",
			ParentSessionID: "parent-main",
			ParentAgentID:   "agy-wsl",
			Title:           "持久子会话",
			Status:          "idle",
			Ephemeral:       false,
			UpdatedAt:       fmtRFC(-20 * time.Minute),
		},
	}

	tasks := []api.Task{
		// Duplicate of child-ephem-active via progress.child_session_id -> must NOT duplicate
		{
			ID:        "tk-dup",
			AgentID:   "agy-wsl",
			SessionID: "parent-main",
			Kind:      "subagent",
			Title:     "重复任务",
			Status:    "running",
			Progress:  map[string]any{"child_session_id": "child-ephem-active"},
			UpdatedAt: fmtRFC(-4 * time.Minute),
		},
		// Recent finished subagent task (10m <= 30m) -> MUST attach
		{
			ID:        "tk-recent-done",
			AgentID:   "agy-wsl",
			SessionID: "parent-main",
			Kind:      "subagent",
			Title:     "刚刚完成的子任务",
			Status:    "completed",
			UpdatedAt: fmtRFC(-10 * time.Minute),
		},
		// Stale finished subagent task (45m > 30m) -> MUST be dropped
		{
			ID:        "tk-stale-done",
			AgentID:   "agy-wsl",
			SessionID: "parent-main",
			Kind:      "subagent",
			Title:     "陈旧已完成子任务",
			Status:    "completed",
			UpdatedAt: fmtRFC(-45 * time.Minute),
		},
	}

	page := NewPage(state.NewStore(), nil, Callbacks{})
	defer page.Close()

	snap := page.buildStudioFloorSnapshotAt(sessions, agents, tasks, nil, nil, now)

	// Only parent-main should be a top-level primary session!
	if snap.TotalUnarchived != 1 {
		t.Fatalf("TotalUnarchived = %d, want 1 (only parent-main)", snap.TotalUnarchived)
	}
	if len(snap.Islands) != 1 || len(snap.Islands[0].Desks) != 1 {
		t.Fatalf("expected exactly 1 desk island with 1 parent desk, got islands=%+v", snap.Islands)
	}
	parent := snap.Islands[0].Desks[0]
	if parent.SessionID != "parent-main" {
		t.Fatalf("top-level desk = %q, want parent-main", parent.SessionID)
	}

	// Expected children: child-ephem-active (working), child-native-non-ephem (idle), child-ephem-recent-idle (idle), tk-recent-done (done)
	if len(parent.Children) != 4 {
		t.Fatalf("len(parent.Children) = %d, want 4; got=%+v", len(parent.Children), parent.Children)
	}
	gotChildIDs := make(map[string]bool, len(parent.Children))
	for _, ch := range parent.Children {
		gotChildIDs[ch.ID] = true
	}
	for _, wantID := range []string{
		"subagent:agy-wsl::child-ephem-active",
		"subagent:codex-local::child-ephem-recent-idle",
		"subagent:agy-wsl::child-native-non-ephem",
		"task:tk-recent-done",
	} {
		if !gotChildIDs[wantID] {
			t.Fatalf("missing expected child %q; got=%v", wantID, gotChildIDs)
		}
	}
	for _, forbidID := range []string{
		"subagent:agy-wsl::child-ephem-stale-idle",
		"subagent:agy-wsl::child-ephem-zombie",
		"task:tk-dup",
		"task:tk-stale-done",
	} {
		if gotChildIDs[forbidID] {
			t.Fatalf("unexpected stale/duplicate child %q attached under parent", forbidID)
		}
	}
	// Child ordering: working first, then idle (newer before older), then done
	if parent.Children[0].ID != "subagent:agy-wsl::child-ephem-active" || parent.Children[3].ID != "task:tk-recent-done" {
		t.Fatalf("unexpected child sort order: first=%s last=%s", parent.Children[0].ID, parent.Children[3].ID)
	}

	// working_only MUST still include parent-main because its child is hot (working)!
	page.studioFilter = "working_only"
	snapWork := page.buildStudioFloorSnapshotAt(sessions, agents, tasks, nil, nil, now)
	if len(snapWork.Islands) != 1 || len(snapWork.Islands[0].Desks) != 1 || snapWork.Islands[0].Desks[0].SessionID != "parent-main" {
		t.Fatalf("working_only should keep parent with hot child, got islands=%+v", snapWork.Islands)
	}
}

func TestStudioFloorCleanVisualAuditSnapshot(t *testing.T) {
	now := time.Now().UTC()
	fmtRFC := func(d time.Duration) string {
		return now.Add(d).Format(time.RFC3339)
	}

	store := state.NewStore()
	store.SetDark(false)

	var sessions []api.Session
	// 60 noisy ephemeral sessions that MUST NOT flood the studio floor
	ephemNames := []string{"@research", "@self", "@swarm worker", "@image-generator"}
	for i := 0; i < 60; i++ {
		sessions = append(sessions, api.Session{
			ID:        fmt.Sprintf("noise-ephem-%02d", i),
			AgentID:   "agy-wsl",
			Title:     fmt.Sprintf("%s 临时任务 #%d", ephemNames[i%len(ephemNames)], i),
			Workspace: "/workspace/astrorder",
			Status:    "idle",
			Ephemeral: true,
			UpdatedAt: fmtRFC(-time.Duration(i+1) * time.Minute),
		})
	}
	// 25 old (3 days ago) idle primary sessions
	for i := 0; i < 25; i++ {
		sessions = append(sessions, api.Session{
			ID:          fmt.Sprintf("old-idle-%02d", i),
			AgentID:     "codex-local",
			Title:       fmt.Sprintf("三天前历史会话 #%02d", i+1),
			Workspace:   "/workspace/archive-ops",
			ProjectName: "ArchiveOps",
			Status:      "idle",
			UpdatedAt:   fmtRFC(-72*time.Hour - time.Duration(i)*time.Minute),
		})
	}
	// Active & recent primary sessions + 1 active ephemeral child attached to working parent
	sessions = append(sessions,
		api.Session{
			ID:            "sess-work-main",
			AgentID:       "codex-local",
			Title:         "工位大厅 1:1 渲染引擎重构",
			Workspace:     "/workspace/astrorder",
			ProjectName:   "Astrorder MyGo",
			Status:        "running",
			SelectedModel: "openai/gpt-5.4",
			UpdatedAt:     fmtRFC(-2 * time.Minute),
		},
		api.Session{
			ID:              "sess-child-research",
			AgentID:         "agy-wsl",
			ParentSessionID: "sess-work-main",
			ParentAgentID:   "codex-local",
			Title:           "源码结构检索",
			Workspace:       "/workspace/astrorder",
			Status:          "running",
			Ephemeral:       true,
			NativeKind:      "subagent",
			UpdatedAt:       fmtRFC(-1 * time.Minute),
		},
		api.Session{
			ID:            "sess-recent-10m",
			AgentID:       "agy-wsl",
			Title:         "Live2D 角色动作帧调优",
			Workspace:     "/workspace/astrorder",
			ProjectName:   "Astrorder MyGo",
			Status:        "idle",
			SelectedModel: "google/gemini-3-pro",
			UpdatedAt:     fmtRFC(-10 * time.Minute),
		},
		api.Session{
			ID:            "sess-idle-2h",
			AgentID:       "claude-ops",
			Title:         "发布文档与变更日志整理",
			Workspace:     "/workspace/docs",
			ProjectName:   "DocsPortal",
			Status:        "idle",
			SelectedModel: "anthropic/claude-sonnet-4",
			UpdatedAt:     fmtRFC(-2 * time.Hour),
		},
	)

	store.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "codex-local", Kind: "codex", Name: "Codex"},
			{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
			{ID: "claude-ops", Kind: "claude", Name: "Claude"},
		},
		Sessions: sessions,
	})

	page := NewPage(store, nil, Callbacks{})
	defer page.Close()

	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.ViewSingleTab(TabStage)
	}, 1440, 900)
	tt.Frame()

	// Assert clean floor rendering: primary desks + lounge + clean unarchived count (28, NOT 88)
	for _, want := range []string{
		"工位大厅",
		"全部未归档 (28)",
		"工位大厅 1:1 渲染引擎重构",
		"Live2D 角色动作帧调优",
		"发布文档与变更日志整理",
		"协同子代理 (1)",
		"茶水吧台",
	} {
		if !tt.HasText(want) {
			t.Fatalf("clean studio floor missing %q; texts=%v", want, tt.Texts())
		}
	}
	for _, txt := range tt.Texts() {
		for _, bad := range []string{"@research", "@self", "@swarm worker", "@image-generator"} {
			if strings.Contains(txt, bad) {
				t.Fatalf("clean studio floor leaked ephemeral text %q", txt)
			}
		}
	}

	snapDir := resolveWideSnapshotDir(t)
	snapPath := filepath.Join(snapDir, "audit_studio_floor_clean.png")
	f, err := os.Create(snapPath)
	if err != nil {
		t.Fatalf("create %s: %v", snapPath, err)
	}
	if err := png.Encode(f, tt.Image()); err != nil {
		_ = f.Close()
		t.Fatalf("encode %s: %v", snapPath, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close %s: %v", snapPath, err)
	}
	t.Logf("wrote clean studio floor visual audit snapshot: %s", snapPath)
}

func TestWave3CollabContractAndUXFixes(t *testing.T) {
	// 1x1 PNG data URL for verifying local WeChat QR decoding without HTTP fetch.
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{0, 0, 0, 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	qrDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	var (
		mu               sync.Mutex
		savedSettings    api.IMBridgeSettings
		settingsPutCount int
		lastGroupPatch   map[string]any
		lastGroupSend    api.SendGroupMessageRequest
		failGroupSend    bool
		failBotInvoke    bool
		failIMSend       bool
		lastIMSend       api.IMSendRequest
		lastIMBindBody   map[string]any
		deliverableHits  int
	)
	aliceName := "架构师"
	bobName := "研发官"
	groups := []api.BotGroup{
		{
			ID:      "grp-1",
			Name:    "一号群",
			MaxHops: 4,
			Members: []api.BotGroupMember{
				{ID: "m-1", AgentID: "codex-local", Name: &aliceName},
				{ID: "m-2", AgentID: "codex-local", Name: &bobName},
			},
			MemberStates: map[string]api.BotGroupMemberState{
				"m-1": {Status: "idle", Muted: true},
				"m-2": {Status: "idle", Muted: false},
			},
		},
		{
			ID:      "grp-2",
			Name:    "目标深链群",
			MaxHops: 4,
			Members: []api.BotGroupMember{
				{ID: "m-3", AgentID: "agy-wsl", Name: &bobName},
			},
		},
	}

	bots := []api.BotSummary{
		{
			ID:             "bot-1",
			Slug:           "reviewer",
			Name:           "评审员",
			Description:    "初始简介",
			Workspace:      "/workspace/app",
			DefaultAgentID: "codex-local",
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": bots})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bots":
			var req api.CreateBotRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			created := api.BotSummary{
				ID:             "bot-created-1",
				Slug:           req.Slug,
				Name:           req.Name,
				Description:    req.Description,
				Workspace:      req.Workspace,
				DefaultAgentID: req.DefaultAgentID,
			}
			bots = append([]api.BotSummary{created}, bots...)
			_ = json.NewEncoder(w).Encode(map[string]any{"bot": created})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/bots/bot-1":
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			updated := bots[len(bots)-1]
			if v, ok := patch["name"].(string); ok {
				updated.Name = v
			}
			if v, ok := patch["description"].(string); ok {
				updated.Description = v
			}
			if v, ok := patch["office_mode"].(bool); ok {
				updated.OfficeMode = v
			}
			bots[len(bots)-1] = updated
			_ = json.NewEncoder(w).Encode(map[string]any{"bot": updated})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/docs"):
			_ = json.NewEncoder(w).Encode(api.BotDocsResponse{AgentsMD: "# Role"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/shares"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.BotShareBrief{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(api.SecretsListResponse{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bots/bot-1/invoke":
			if failBotInvoke {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "invoke boom"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"job_id": "job-20270102-150000-abcdef",
				"session": map[string]any{
					"id":       "sess-inv-99",
					"agent_id": "codex-local",
				},
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/deliverables"):
			deliverableHits++
			_ = json.NewEncoder(w).Encode(api.BotJobDeliverablesResponse{
				JobID:     "job-20270102-150000-abcdef",
				OutputDir: "/workspace/app/output/job-20270102-150000-abcdef",
				Items: []api.BotDeliverableItem{
					{
						Name:         "release-report.pdf",
						Path:         "/workspace/app/output/release-report.pdf",
						RelativePath: "output/release-report.pdf",
						Size:         12288,
						Kind:         "document",
						RawURL:       "/api/v1/files/raw?path=output/release-report.pdf",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bot-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": groups})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/") && strings.HasSuffix(r.URL.Path, "/messages"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.BotGroupMessage{}})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/"):
			gid := strings.TrimPrefix(r.URL.Path, "/api/v1/bot-groups/")
			for _, g := range groups {
				if g.ID == gid {
					_ = json.NewEncoder(w).Encode(g)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/bot-groups/"):
			gid := strings.TrimPrefix(r.URL.Path, "/api/v1/bot-groups/")
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			lastGroupPatch = patch
			for i := range groups {
				if groups[i].ID == gid {
					if mutes, ok := patch["member_mutes"].(map[string]any); ok {
						for mid, v := range mutes {
							if b, ok := v.(bool); ok {
								st := groups[i].MemberStates[mid]
								st.Muted = b
								groups[i].MemberStates[mid] = st
							}
						}
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "group": groups[i]})
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
			if failGroupSend {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "send failed"})
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&lastGroupSend)
			_ = json.NewEncoder(w).Encode(api.BotGroupMessage{
				ID:         "gm-ok",
				SenderType: "user",
				Text:       lastGroupSend.Text,
				Mentions:   lastGroupSend.Mentions,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/blackboard":
			_ = json.NewEncoder(w).Encode(api.BlackboardResponse{})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ext/im-bridge/overview":
			_ = json.NewEncoder(w).Encode(api.IMBridgeOverview{
				PluginEnabled: true,
				Config: map[string]any{
					"settings": map[string]any{
						"default_push_channel": "telegram",
						"default_bot_id":       "bot-1",
						"default_session_key":  "codex-local::sess-b",
						"auto_forward_images":  false,
						"notifications": map[string]any{
							"enabled":             false,
							"forward_approvals":   true,
							"forward_completions": true,
							"forward_failures":    false,
						},
					},
				},
				Channels: []api.IMChannelStatus{
					{Channel: "wechat", Label: "微信 iLink Bot", Enabled: true, State: "connected"},
					{Channel: "dingtalk", Label: "钉钉 Stream", State: "unconfigured"},
					{Channel: "telegram", Label: "Telegram Bot", Enabled: true, State: "connected"},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/ext/im-bridge/settings":
			_ = json.NewDecoder(r.Body).Decode(&savedSettings)
			settingsPutCount++
			_ = json.NewEncoder(w).Encode(savedSettings)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ext/im-bridge/channels/wechat/qr-start":
			_ = json.NewEncoder(w).Encode(api.IMQRLoginSession{
				ID:         "qr-dataurl-1",
				Status:     "wait",
				QRImageURL: qrDataURL,
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/ext/im-bridge/bindings":
			_ = json.NewDecoder(r.Body).Decode(&lastIMBindBody)
			_ = json.NewEncoder(w).Encode(api.IMChatBinding{
				Key:        "telegram:chat-77",
				Channel:    "telegram",
				TargetID:   "chat-77",
				SessionKey: fmt.Sprint(lastIMBindBody["session_key"]),
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ext/im-bridge/send":
			if failIMSend {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "im send failed"})
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&lastIMSend)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/share-inbox/status":
			_ = json.NewEncoder(w).Encode(api.ShareTargetStatus{Platform: "windows", Supported: true, Registered: true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/share-inbox":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pending_count": 1,
				"items": []api.ShareInboxItem{
					{ID: "si-9", Title: "分享素材", Text: "来自微信的新素材", URL: "https://example.com/asset", Status: "pending"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/share-inbox/si-9/promote-attachments":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"attachments": []api.Attachment{{ID: "att-share-9", Name: "spec.png"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := state.NewStore()
	store.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "codex-local", Kind: "codex", Name: "Codex", Status: "ready"},
			{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity", Status: "ready"},
		},
		Sessions: []api.Session{
			{ID: "sess-a", AgentID: "codex-local", Title: "旧会话 A", Workspace: "/workspace/old", UpdatedAt: "2026-12-28T01:00:00Z"},
			{ID: "sess-b", AgentID: "codex-local", Title: "目标会话 B", Workspace: "/workspace/app", UpdatedAt: "2026-12-28T09:00:00Z"},
		},
	})
	// Seed active session A with draft-A and session B with existing draft-B.
	store.SetActiveSession("codex-local", "sess-a")
	store.Update(func(st *state.State) {
		st.Composer.Input = "draft-in-A"
		if st.ComposerDrafts == nil {
			st.ComposerDrafts = make(map[string]state.ComposerDraft)
		}
		st.ComposerDrafts["codex-local::sess-b"] = state.ComposerDraft{Text: "draft-in-B"}
	})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	var openedAgent, openedSession string
	page := NewPage(store, client, Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			openedAgent, openedSession = agentID, sessionID
		},
	})
	defer page.Close()

	tt := newCollabTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1440, 1200)

	// --- [P0-3 + P1-8] Bots wrapped {"bot":...}, OfficeMode + empty clear, openAfterDispatch, deliverables ---
	waitUntil(t, tt, "bots loaded", func() bool { return tt.HasText("评审员") })

	// CreateBot unwraps {"bot": ...}
	page.botCreateName = "包装契约专员"
	page.botCreateSlug = "wrapped-bot"
	page.botCreateWorkspace = "/workspace/wrapped"
	page.submitCreateBot()
	waitUntil(t, tt, "wrapped created bot populated", func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return len(page.bots) == 2 && page.bots[0].ID == "bot-created-1" && page.bots[0].Name == "包装契约专员"
	})

	// UpdateBot unwraps {"bot": ...}, supports OfficeMode=true and clearing Description to ""
	page.selectBot("bot-1")
	tt.Frame()
	page.botEditName = "评审员 Pro"
	page.botEditDesc = ""
	page.botEditOfficeMode = true
	page.updateBotProfile("bot-1")
	waitUntil(t, tt, "bot updated with office mode and cleared description", func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		for _, b := range page.bots {
			if b.ID == "bot-1" {
				return b.Name == "评审员 Pro" && b.Description == "" && b.OfficeMode
			}
		}
		return false
	})

	// InvokeBot failure preserves prompt; success clears prompt AND triggers openSession for nested session.id
	mu.Lock()
	failBotInvoke = true
	mu.Unlock()
	page.setStrField("bot-invoke-input", &page.botInvokePrompt, "检查发布产物")
	page.invokeBot(api.BotSummary{ID: "bot-1", DefaultAgentID: "codex-local"}, "检查发布产物")
	waitUntil(t, tt, "failed invoke finished", func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return page.botActionBusy == ""
	})
	if page.botInvokePrompt != "检查发布产物" {
		t.Fatalf("expected failed invoke to preserve prompt, got %q", page.botInvokePrompt)
	}
	mu.Lock()
	failBotInvoke = false
	mu.Unlock()
	page.botOpenAfterDispatch = true
	page.invokeBot(api.BotSummary{ID: "bot-1", DefaultAgentID: "codex-local"}, "检查发布产物")
	waitUntil(t, tt, "invoke jumps to nested session and clears prompt", func() bool {
		return openedAgent == "codex-local" && openedSession == "sess-inv-99" && page.botInvokePrompt == ""
	})

	// Deliverables drawer fetches real API items
	if err := tt.Click("查看产物 目标会话 B"); err != nil {
		t.Fatalf("click 查看产物: %v", err)
	}
	waitUntil(t, tt, "real deliverable item rendered", func() bool {
		mu.Lock()
		hits := deliverableHits
		mu.Unlock()
		return hits >= 1 && tt.HasText("release-report.pdf")
	})

	// --- [P1-1] Share Inbox switches to target session B BEFORE mutating composer ---
	page.SetTab(TabShare)
	waitUntil(t, tt, "share item loaded", func() bool { return tt.HasText("分享素材") })
	page.promoteShareItem(api.ShareInboxItem{
		ID:   "si-9",
		Text: "来自微信的新素材",
		URL:  "https://example.com/asset",
	}, "codex-local::sess-b")
	waitUntil(t, tt, "share promoted to sess-b", func() bool {
		var curKey, curInput string
		var draftA state.ComposerDraft
		var attCnt int
		store.Read(func(st *state.State) {
			curKey = st.ActiveSessionKey
			curInput = st.Composer.Input
			attCnt = len(st.Composer.Attachments)
			draftA = st.ComposerDrafts["codex-local::sess-a"]
		})
		return curKey == "codex-local::sess-b" &&
			strings.Contains(curInput, "draft-in-B") &&
			strings.Contains(curInput, "来自微信的新素材") &&
			attCnt == 1 &&
			draftA.Text == "draft-in-A" &&
			len(draftA.Attachments) == 0
	})

	// --- [P1-7 + P2-2] Groups mute persistence, SelectedBotGroupID deep link, @ mentions m.ID + @所有人 ---
	page.SetTab(TabGroups)
	waitUntil(t, tt, "groups loaded", func() bool { return tt.HasText("一号群") })

	// Unmuting server-muted member m-1 calls PATCH with member_mutes:{"m-1":false}
	if err := tt.Click("禁言切换 架构师"); err != nil {
		t.Fatalf("click 禁言切换 架构师: %v", err)
	}
	waitUntil(t, tt, "member mute PATCH persisted", func() bool {
		mu.Lock()
		defer mu.Unlock()
		if lastGroupPatch == nil {
			return false
		}
		mutes, _ := lastGroupPatch["member_mutes"].(map[string]any)
		v, ok := mutes["m-1"].(bool)
		return ok && !v
	})

	// Failed group send preserves composer; success sends m.ID ("m-2", NOT AgentID "codex-local")
	mu.Lock()
	failGroupSend = true
	mu.Unlock()
	page.setStrField("group-composer-input", &page.groupComposer, "@研发官 核查构建")
	page.sendGroupMessage(groups[0])
	waitUntil(t, tt, "failed group send settled", func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return page.groupActionBusy == ""
	})
	if page.groupComposer != "@研发官 核查构建" {
		t.Fatalf("expected failed group send to preserve composer, got %q", page.groupComposer)
	}
	mu.Lock()
	failGroupSend = false
	mu.Unlock()
	page.sendGroupMessage(groups[0])
	waitUntil(t, tt, "group mention sent member ID m-2", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(lastGroupSend.Mentions) == 1 && lastGroupSend.Mentions[0] == "m-2" && page.groupComposer == ""
	})

	// @所有人 broadcasts all unmuted member IDs
	allMentions := extractGroupMentions(groups[0], "@所有人 请同步")
	if len(allMentions) != 2 || allMentions[0] != "m-1" || allMentions[1] != "m-2" {
		t.Fatalf("expected @所有人 to mention [m-1 m-2], got %v", allMentions)
	}

	// Store SelectedBotGroupID deep link switches active group
	store.Update(func(st *state.State) {
		st.SelectedBotGroupID = "grp-2"
	})
	tt.Frame()
	waitUntil(t, tt, "deep link switched to grp-2", func() bool {
		page.mu.RLock()
		sel := page.selectedGroupID
		page.mu.RUnlock()
		var rem string
		store.Read(func(st *state.State) { rem = st.SelectedBotGroupID })
		return sel == "grp-2" && rem == ""
	})

	// --- [P0-6 + P1-5] IM Bridge nested settings hydration & save, data URL QR decode, qr push & session bind ---
	page.SetTab(TabIMBridge)
	waitUntil(t, tt, "im bridge nested settings hydrated", func() bool {
		return page.imLoaded && page.imDefaultPushChannel == "telegram" && page.imDefaultBotID == "bot-1" && !page.imNotifyEnabled && !page.imAutoForwardImages
	})

	// Save global routing & notification settings via PUT /settings
	if err := tt.Click("路由与通知"); err != nil {
		t.Fatalf("click 路由与通知: %v", err)
	}
	tt.Frame()
	page.imNotifyEnabled = true
	page.imForwardFailures = true
	if err := tt.Click("保存全局设置"); err != nil {
		t.Fatalf("click 保存全局设置: %v", err)
	}
	waitUntil(t, tt, "PUT /settings completed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return settingsPutCount >= 1 &&
			savedSettings.DefaultPushChannel == "telegram" &&
			savedSettings.Notifications.Enabled != nil && *savedSettings.Notifications.Enabled &&
			savedSettings.Notifications.ForwardFailures
	})

	// bindMode == "session" sends session_key and clears bot_id
	page.bindChannel = "telegram"
	page.bindMode = "session"
	page.bindTargetID = "chat-77"
	page.bindBotID = "stale-bot"
	page.bindSessionKey = "codex-local::sess-b"
	page.upsertIMBinding()
	waitUntil(t, tt, "session mode binding submitted", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return lastIMBindBody != nil &&
			fmt.Sprint(lastIMBindBody["session_key"]) == "codex-local::sess-b" &&
			fmt.Sprint(lastIMBindBody["bot_id"]) == ""
	})

	// Local data:image/png;base64 QR decode works without HTTP fetch
	page.fetchQRBitmapAsync(qrDataURL)
	page.mu.RLock()
	qrBmp := page.imQRBitmap
	page.mu.RUnlock()
	if qrBmp == nil {
		t.Fatalf("expected WeChat data:image/png;base64 QR decoded locally into non-nil bitmap")
	}

	// pushMode == "qr" sends kind="qr" + content + caption, and failed send preserves input
	mu.Lock()
	failIMSend = true
	mu.Unlock()
	page.pushMode = "qr"
	page.pushChannel = "wechat"
	page.setStrField("im-push-qr-input", &page.pushQRContent, "https://astrorder.dev/preview/1")
	page.setStrField("im-push-caption-input", &page.pushCaption, "扫码预览")
	page.sendIMMessage()
	waitUntil(t, tt, "failed IM send settled", func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return page.imActionBusy == ""
	})
	if page.pushQRContent != "https://astrorder.dev/preview/1" {
		t.Fatalf("expected failed IM send to preserve qr content, got %q", page.pushQRContent)
	}
	mu.Lock()
	failIMSend = false
	mu.Unlock()
	page.sendIMMessage()
	waitUntil(t, tt, "qr push sent and inputs cleared", func() bool {
		mu.Lock()
		sent := lastIMSend
		mu.Unlock()
		return sent.Kind == "qr" &&
			sent.Content == "https://astrorder.dev/preview/1" &&
			sent.Caption == "扫码预览" &&
			page.pushQRContent == ""
	})
}
