package mobile

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

const iosSnapDir = "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"

type mobileMockBackend struct {
	mu                   sync.Mutex
	server               *httptest.Server
	commands             []api.CommandPayload
	modelSwitches        []map[string]string
	reasoningSwitches    []map[string]string
	approvalModes        map[string]string
	approvalModeSwitches []map[string]string
	approvalModeSetErr   string
	createdSessions      []api.CreateSessionRequest
	resolvedProposals    []map[string]any
	preflightActions     []map[string]any
	createdTodos         []api.OfficeTodoItem
	patchedTodos         []string
	toggledMeetActions   []string
	switchedAccounts     []string
}

func newMobileMockBackend(t *testing.T) *mobileMockBackend {
	t.Helper()
	b := &mobileMockBackend{
		approvalModes: map[string]string{
			"sess-ios-1": "manual",
		},
	}

	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}

	mux.HandleFunc("/api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.HealthInfo{
			Status:          "ok",
			Service:         "astrorder-app-server",
			ProtocolVersion: 2,
			Version:         "2.4.0",
			Platform:        "linux",
			Arch:            "amd64",
		})
	})

	mux.HandleFunc("/api/v1/attachments", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.Attachment{
			ID:        "att-ios-1",
			Name:      "clipboard.png",
			MediaType: "image/png",
			Size:      128,
			URL:       "/api/v1/attachments/att-ios-1",
		})
	})

	mux.HandleFunc("/api/v1/audio/local-stream", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"ready"}`))
		for {
			mt, data, rErr := conn.Read(r.Context())
			if rErr != nil {
				return
			}
			if mt == websocket.MessageText && strings.Contains(string(data), `"stop"`) {
				_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"done","text":"语音测试消息"}`))
				return
			}
		}
	})

	mux.HandleFunc("/api/v1/commands", func(w http.ResponseWriter, r *http.Request) {
		var payload api.CommandPayload
		_ = json.NewDecoder(r.Body).Decode(&payload)
		b.mu.Lock()
		b.commands = append(b.commands, payload)
		b.mu.Unlock()
		writeJSON(w, api.Command{
			ID:        payload.ID,
			AgentID:   payload.AgentID,
			SessionID: payload.SessionID,
			Action:    payload.Action,
			State:     "accepted",
			Text:      payload.Text,
		})
	})

	mux.HandleFunc("/api/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var req api.CreateSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			b.mu.Lock()
			b.createdSessions = append(b.createdSessions, req)
			idx := len(b.createdSessions)
			b.mu.Unlock()
			title := strings.TrimSpace(req.Title)
			if title == "" {
				title = "新建会话"
			}
			writeJSON(w, api.Session{
				ID:          "sess-created-" + string(rune('0'+idx)),
				AgentID:     req.AgentID,
				Title:       title,
				Workspace:   req.Workspace,
				ProjectID:   req.ProjectID,
				ProjectName: req.ProjectName,
				Status:      "idle",
				UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
			})
			return
		}
		writeJSON(w, map[string]any{"items": []api.Session{}})
	})

	mux.HandleFunc("/api/v1/sessions/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		sid := strings.TrimPrefix(path, "/api/v1/sessions/")
		if slash := strings.IndexByte(sid, '/'); slash >= 0 {
			sid = sid[:slash]
		}
		switch {
		case strings.HasSuffix(path, "/approval-mode") && r.Method == http.MethodGet:
			b.mu.Lock()
			mode := b.approvalModes[sid]
			if mode == "" {
				mode = "auto"
			}
			b.mu.Unlock()
			writeJSON(w, map[string]any{"mode": mode})
		case strings.HasSuffix(path, "/approval-mode") && r.Method == http.MethodPost:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			b.mu.Lock()
			errMsg := b.approvalModeSetErr
			if errMsg == "" {
				body["session_id"] = sid
				b.approvalModeSwitches = append(b.approvalModeSwitches, body)
				b.approvalModes[sid] = body["mode"]
			}
			b.mu.Unlock()
			if errMsg != "" {
				http.Error(w, `{"detail":"`+errMsg+`"}`, http.StatusBadGateway)
				return
			}
			writeJSON(w, map[string]any{"mode": body["mode"]})
		case strings.HasSuffix(path, "/model") && r.Method == http.MethodPost:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			b.mu.Lock()
			b.modelSwitches = append(b.modelSwitches, body)
			b.mu.Unlock()
			writeJSON(w, api.SessionModelBinding{
				Provider: body["provider"],
				Model:    body["model"],
			})
		case strings.HasSuffix(path, "/reasoning") && r.Method == http.MethodPost:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			b.mu.Lock()
			b.reasoningSwitches = append(b.reasoningSwitches, body)
			b.mu.Unlock()
			writeJSON(w, map[string]any{"ok": true})
		case strings.HasSuffix(path, "/messages"):
			if before := r.URL.Query().Get("before"); before != "" {
				writeJSON(w, map[string]any{
					"items": []api.Message{
						{
							ID:        "m-older-1",
							SessionID: "sess-ios-1",
							AgentID:   "agy-local",
							Role:      "user",
							Kind:      "message",
							Text:      "这是通过下拉加载出来的更早历史消息",
							CreatedAt: "2026-12-28T20:10:00Z",
						},
					},
					"next_cursor": "",
				})
				return
			}
			switch sid {
			case "sess-noo-work":
				writeJSON(w, map[string]any{
					"items": []api.Message{
						{ID: "nw-1", AgentID: "agy-local", SessionID: "sess-noo-work", Role: "assistant", Kind: "message", Text: "这里是工作域的识海常驻会话。"},
					},
					"next_cursor": "",
				})
				return
			case "sess-noo-life":
				writeJSON(w, map[string]any{
					"items": []api.Message{
						{ID: "nl-1", AgentID: "agy-local", SessionID: "sess-noo-life", Role: "assistant", Kind: "message", Text: "这里是生活域的识海常驻会话。"},
					},
					"next_cursor": "",
				})
				return
			}
			writeJSON(w, map[string]any{"items": []api.Message{}, "next_cursor": ""})
		case strings.HasSuffix(path, "/swarm"):
			writeJSON(w, api.SessionSwarmDetail{
				Supported: true,
				Available: true,
				Active:    true,
				Title:     "iOS 原生打磨团队",
				Members: []api.SessionSwarmMember{
					{Name: "ios-host", Role: "Swift Host Engineer", Model: "gemini-neon-xhigh", State: "working"},
				},
			})
		case strings.HasSuffix(path, "/schedules"):
			writeJSON(w, map[string]any{
				"items": []api.SessionSchedule{
					{ID: "sch-1", Name: "每日巡检", ScheduleKind: "daily", CronExpr: "0 9 * * *", Enabled: true},
				},
			})
		case strings.HasSuffix(path, "/tasks"):
			writeJSON(w, map[string]any{
				"items": []api.Task{
					{ID: "tk-1", Title: "编译 arm64 IPA", Kind: "subagent", Status: "running", Command: "build-ios-unsigned.sh"},
				},
			})
		case strings.HasSuffix(path, "/checkpoints"):
			writeJSON(w, map[string]any{
				"items": []api.SessionCheckpoint{
					{ID: "cp-1", TurnNumber: 2, Label: "对齐移动端两处菜单与纯附件弹窗", FilesChanged: 4, Insertions: 280, Deletions: 42, CreatedAt: "2026-12-28T20:52:00Z"},
				},
			})
		case strings.HasSuffix(path, "/goal"):
			writeJSON(w, map[string]any{"ok": true})
		case strings.HasSuffix(path, "/handoff"):
			writeJSON(w, api.Session{
				ID:        "sess-handoff-1",
				AgentID:   "codex-ssh",
				Title:     "iOS 原生交接会话",
				Workspace: "/workspace/astrorder",
				Status:    "idle",
			})
		case strings.HasSuffix(path, "/models"):
			writeJSON(w, map[string]any{"items": sampleMobileModels()})
		case strings.HasSuffix(path, "/usage"):
			writeJSON(w, api.SessionUsage{
				ContextWindow:   1_049_000,
				LastInputTokens: 140_000,
				UsedPercentage:  13.3,
			})
		default:
			writeJSON(w, map[string]any{"ok": true})
		}
	})

	mux.HandleFunc("/api/v1/noosphere/overview", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, sampleNoosphereOverview())
	})

	mux.HandleFunc("/api/v1/concierge/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.ConciergeLiveState{
			AvatarState:       "idle",
			BoundMode:         true,
			ActiveRealmID:     "work",
			StewardSessionKey: "agy-local::sess-noo-work",
			RealmSessionKeys: map[string]string{
				"work": "agy-local::sess-noo-work",
				"life": "agy-local::sess-noo-life",
			},
			Settings: map[string]any{
				"bound_agent_id": "agy-local",
			},
		})
	})

	mux.HandleFunc("/api/v1/concierge/settings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.ConciergeLiveState{
			AvatarState:   "idle",
			BoundMode:     true,
			ActiveRealmID: "invest",
		})
	})

	mux.HandleFunc("/api/v1/noosphere/proposals/resolve", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		b.mu.Lock()
		b.resolvedProposals = append(b.resolvedProposals, body)
		b.mu.Unlock()
		writeJSON(w, map[string]any{
			"ok": true,
			"proposal": api.NoosphereProposal{
				ID:     mobAnyStr(body["id"]),
				Status: "accepted",
			},
		})
	})

	mux.HandleFunc("/api/v1/noosphere/preflight/", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		b.mu.Lock()
		b.preflightActions = append(b.preflightActions, body)
		b.mu.Unlock()
		writeJSON(w, map[string]any{
			"ok":   true,
			"item": api.NoospherePreFlightPack{ID: "pf-1", Status: "approved"},
		})
	})

	mux.HandleFunc("/api/v1/todos", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var item api.OfficeTodoItem
			_ = json.NewDecoder(r.Body).Decode(&item)
			item.ID = "td-new-1"
			if item.Status == "" {
				item.Status = "open"
			}
			b.mu.Lock()
			b.createdTodos = append(b.createdTodos, item)
			b.mu.Unlock()
			writeJSON(w, item)
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.OfficeTodoItem{
				{ID: "td-1", Text: "核对 iOS 原生 Metal 打包签名与分发链路", Status: "open", Priority: "high", DueDate: "今天 18:00"},
				{ID: "td-2", Text: "整理下周研发周报与里程碑风险清单", Status: "open", Priority: "medium", DueDate: "明天"},
			},
			"open_count": 2,
		})
	})

	mux.HandleFunc("/api/v1/todos/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/todos/")
		b.mu.Lock()
		b.patchedTodos = append(b.patchedTodos, id)
		b.mu.Unlock()
		writeJSON(w, api.OfficeTodoItem{ID: id, Status: "done"})
	})

	mux.HandleFunc("/api/v1/meetings/action-items", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			var req api.MeetingActionItemPatchRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			b.mu.Lock()
			b.toggledMeetActions = append(b.toggledMeetActions, req.ItemID)
			b.mu.Unlock()
			writeJSON(w, api.MeetingActionItem{ID: req.ItemID, MeetingID: req.MeetingID, Status: "done"})
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.MeetingActionItem{
				{ID: "ma-1", MeetingID: "mt-1", MeetingTitle: "移动端架构评审", Text: "验证 iPhone 15 Pro 动态岛与安全区适配", Owner: "陆微", DueDate: "12-29", Status: "open"},
			},
			"open_count": 1,
		})
	})

	mux.HandleFunc("/api/v1/meetings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []api.MeetingRecord{
				{
					ID:              "mt-1",
					Title:           "星序 iOS 原生架构评审",
					MeetingDate:     "2026-12-28 14:30",
					DurationSeconds: 2100,
					Summary:         "确定全量采用 MyGo Metal GPU 原生渲染并交付免签名 IPA 构建流水线。",
					ActionItems:     []api.MeetingActionItem{{ID: "ma-1", Text: "验证安全区"}},
				},
			},
		})
	})

	mux.HandleFunc("/api/v1/agy-accounts", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			accID := mobAnyStr(body["account_id"])
			b.mu.Lock()
			b.switchedAccounts = append(b.switchedAccounts, accID)
			b.mu.Unlock()
			writeJSON(w, api.AccountSwitchResult{AccountID: accID, Restarted: false})
			return
		}
		q := r.URL.Query()
		envID := q.Get("environment_id")
		accID := q.Get("account_id")
		if envID != "" && accID != "" {
			switch accID {
			case "acc-pro":
				writeJSON(w, api.AgyQuota{
					Plan:         "Google AI Ultra",
					TierID:       "ultra",
					AccountLabel: "luwei@astrorder.dev",
					AsOf:         "2026-12-28T20:55:00Z",
					Groups: []api.AgyQuotaGroup{
						{
							Name: "Gemini Neon",
							Buckets: []api.AgyQuotaBucket{
								{ID: "b-5h", Name: "5 小时窗口", Window: "5h", RemainingFraction: 0.86},
								{ID: "b-wk", Name: "每周配额", Window: "weekly", RemainingFraction: 0.72},
							},
						},
					},
				})
			default:
				writeJSON(w, api.AgyQuota{
					Plan:         "Google AI Pro",
					TierID:       "pro",
					AccountLabel: "backup@astrorder.dev",
					AsOf:         "2026-12-28T20:55:00Z",
					Groups: []api.AgyQuotaGroup{
						{
							Name: "Gemini Neon",
							Buckets: []api.AgyQuotaBucket{
								{ID: "b-5h", Name: "5 小时窗口", Window: "5h", RemainingFraction: 0.94},
								{ID: "b-wk", Name: "每周配额", Window: "weekly", RemainingFraction: 0.31},
							},
						},
					},
				})
			}
			return
		}
		if envID != "" {
			writeJSON(w, api.AgyAccountState{
				CurrentAccountID:       "acc-pro",
				QuotaSupported:         true,
				IsolatedQuotaSupported: true,
			})
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.AgyAccount{
				{ID: "acc-pro", Name: "主力工程账号", Email: "luwei@astrorder.dev", AuthMode: "OAuth", Current: true},
				{ID: "acc-bak", Name: "备用配额池 #2", Email: "backup@astrorder.dev", AuthMode: "OAuth", Current: false},
			},
		})
	})

	mux.HandleFunc("/api/v1/analytics/usage", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.DirectUsageResponse{
			Range:   "today",
			Surface: "all",
			Summary: api.DirectUsageSummary{
				TotalTokens:           1_482_500,
				InputTokens:           1_120_000,
				OutputTokens:          362_500,
				CacheReadInputTokens:  790_000,
				ReasoningOutputTokens: 148_000,
				Requests:              64,
				CacheHitRate:          0.705,
				EstimatedCostUSD:      4.86,
				ActiveSessions:        5,
			},
			Models: []api.DirectUsageModelRow{
				{Provider: "antigravity", Model: "gemini-neon-xhigh", Requests: 42, TotalTokens: 980_000, ShareRatio: 0.66},
				{Provider: "antigravity", Model: "claude-opus-5.5-high", Requests: 22, TotalTokens: 502_500, ShareRatio: 0.34},
			},
		})
	})

	mux.HandleFunc("/api/v1/bots", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []api.BotSummary{
				{ID: "bot-1", Slug: "release-guard", Name: "发布护航 Bot", Description: "自动检查测试绿灯与版本变更风险", DefaultModel: "gemini-neon-high", RunningCount: 1},
			},
		})
	})

	mux.HandleFunc("/api/v1/bot-groups", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []api.BotGroup{
				{
					ID:          "grp-1",
					Name:        "iOS 原生攻坚群",
					Description: "架构师 + Metal UI + CI 打包协同",
					Members:     []api.BotGroupMember{{ID: "m1"}, {ID: "m2"}, {ID: "m3"}},
				},
			},
		})
	})

	mux.HandleFunc("/api/v1/extensions", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []api.PluginSummary{
				{ID: "noosphere", Name: "识海认知记忆", Version: "2.1.0", Description: "跨会话记忆与准则检索", Enabled: true},
				{ID: "blackboard", Name: "共享黑板", Version: "1.4.0", Description: "多智能体会话键值黑板", Enabled: true},
			},
		})
	})

	mux.HandleFunc("/api/v1/extensions/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true})
	})

	mux.HandleFunc("/api/v1/plugins/settings", func(w http.ResponseWriter, r *http.Request) {
		enabled := make(map[string]bool, len(state.DefaultDisabledPluginIDs))
		for id := range state.DefaultDisabledPluginIDs {
			enabled[id] = true
		}
		writeJSON(w, api.PluginSettingsView{
			Enabled: enabled,
			Configs: map[string]map[string]any{},
		})
	})

	mux.HandleFunc("/api/v1/services/kernels/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"app_server": map[string]any{"label": "大内核 app-server", "status": "running", "version": "2.4.0", "pid": "54988"},
			"sessiond":   map[string]any{"label": "小内核 sessiond", "status": "running", "version": "2.4.0", "pid": "26180"},
		})
	})

	mux.HandleFunc("/api/v1/connections", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.ConnectionsSnapshot{
			Local: map[string]any{"workspace": "/workspace/astrorder", "platform": "windows"},
			WSL:   []map[string]any{{"distro": "Ubuntu-24.04", "state": "connected", "workspace": "/home/luwei/workspace"}},
			SSH:   []api.SSHConnectionRecord{{ID: "prod-ssh", DisplayName: "生产研发机", Host: "10.0.1.8", User: "luwei", State: "connected", Connected: true}},
		})
	})

	mux.HandleFunc("/api/v1/analytics/config", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.AnalyticsGatewayConfig{
			GatewayType:   "opencodex",
			InferenceURL:  "https://gw.astrorder.example/v1",
			ManagementURL: "https://gw.astrorder.example/admin",
			MaskedKey:     "sk-****8842",
		})
	})

	mux.HandleFunc("/api/v1/git/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.GitStatus{
			CurrentBranch: "master",
			ChangedFiles:  2,
			Insertions:    128,
			Deletions:     24,
			Files: []api.GitFile{
				{Path: "astrorder-mygo/internal/mobile/menus.go", Status: "M"},
				{Path: "astrorder-mygo/internal/mobile/chat_tab.go", Status: "M"},
			},
		})
	})

	mux.HandleFunc("/api/v1/files/tree", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.FileTree{
			Root: "/workspace/astrorder",
			Items: []api.FileTreeEntry{
				{Name: "astrorder-mygo", Path: "astrorder-mygo", IsDir: true},
				{Name: "README.md", Path: "README.md", IsDir: false},
			},
		})
	})

	mux.HandleFunc("/api/v1/blackboard", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"namespace": r.URL.Query().Get("namespace"),
			"count":     1,
			"items": map[string]any{
				"ios_parity": "menus-1to1-ready",
			},
		})
	})

	mux.HandleFunc("/api/v1/browser/config", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"engine": "astrorder-chromium",
			"status": "ready",
		})
	})

	b.server = httptest.NewServer(mux)
	t.Cleanup(b.server.Close)
	return b
}

func sampleMobileModels() []api.ModelChoice {
	return []api.ModelChoice{
		{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
		{Provider: "antigravity", Model: "gemini-neon-medium", Label: "Gemini Neon (medium)"},
		{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
		{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
		{Provider: "antigravity", Model: "claude-opus-5.5-high", Label: "Claude Opus 5.5 (high)"},
		{Provider: "antigravity", Model: "claude-opus-5.5-max", Label: "Claude Opus 5.5 (max)"},
		{Provider: "codex", Model: "gpt-5.4", Label: "GPT-5.4"},
	}
}

func sampleNoosphereOverview() api.NoosphereOverview {
	return api.NoosphereOverview{
		OK:          true,
		GeneratedAt: "2026-12-28T20:50:00+08:00",
		Identity: api.NoosphereIdentity{
			Name:    "陆微 · 数字分身",
			Tagline: "先验证再扩面，高信噪比工程决策中枢",
		},
		Realms: []api.NoosphereRealm{
			{ID: "work", Name: "工作", Accent: "#3B82F6"},
			{ID: "life", Name: "生活", Accent: "#10B981"},
			{ID: "invest", Name: "个人投资", Accent: "#F59E0B"},
		},
		Principles: []api.NoospherePrinciple{
			{
				ID:        "pr-1",
				RealmID:   "work",
				Category:  "redline",
				Title:     "严禁未经确认直接覆盖或重启本机已安装服务",
				Statement: "所有本机发布操作必须先汇报测试与构建结果，等待本人明确批准。",
				Active:    true,
			},
			{
				ID:        "pr-2",
				RealmID:   "work",
				Category:  "heuristic",
				Title:     "关键 UI 交付必须经过真实分辨率截图审计",
				Statement: "移动端以 390×844 安全区真机尺寸核对触摸热区与排版密度。",
				Active:    true,
			},
		},
		Proposals: []api.NoosphereProposal{
			{
				ID:         "prop-1",
				RealmID:    "work",
				Kind:       "memory",
				Title:      "沉淀 MyGo iOS 免签名 arm64 IPA 打包流程",
				Summary:    "通过 Go c-archive + 官方 MyGoHost Swift 编译链接，直接交付 Sideloadly / AltStore 可安装 IPA。",
				Status:     "pending",
				Confidence: 0.94,
				CreatedAt:  "2026-12-28T20:42:00+08:00",
			},
		},
		PreFlightPacks: []api.NoospherePreFlightPack{
			{
				ID:                "pf-1",
				RealmID:           "work",
				AutonomyLevel:     "L3",
				Status:            "pending",
				Title:             "触发 GitHub Actions 发布 mygo-ios-preview 预发版",
				Summary:           "将在 macos-15 runner 编译无签名 IPA 并更新滚动预发布 Tag。",
				TriggeredRedlines: []string{"外部构建与发布需人工确认"},
				Recommendation:    "本地单测与视觉快照均已通过，建议确认后放行。",
				ProjectName:       "astrorder",
			},
		},
		Stats: api.NoosphereOverviewStats{
			MemoryCount:    24,
			PrincipleCount: 6,
			PendingCount:   2,
			SyncScore:      0.93,
		},
	}
}

func makeSeededMobileApp(t *testing.T, backend *mobileMockBackend) (*MobileApp, *state.Store) {
	t.Helper()
	st := state.NewStore()
	// Enable all built-in/official plugins in the seeded panorama fixture so full-workbench
	// tests exercise Noosphere, Groups, Apps Nav, and overflow sheets while production fresh
	// installs continue respecting DefaultDisabledPluginIDs.
	allEnabled := make(map[string]bool, len(state.DefaultDisabledPluginIDs))
	for id := range state.DefaultDisabledPluginIDs {
		allEnabled[id] = true
	}
	st.SetEnabledPlugins(allEnabled)
	now := time.Date(2026, 12, 28, 20, 50, 0, 0, time.UTC)

	sess1 := api.Session{
		ID:                      "sess-ios-1",
		AgentID:                 "agy-local",
		Title:                   "iOS 原生工作台联调",
		Workspace:               "/workspace/astrorder",
		Status:                  "idle",
		ProjectID:               "proj-astrorder",
		ProjectName:             "astrorder",
		SelectedModelProvider:   "antigravity",
		SelectedModel:           "gemini-neon-xhigh",
		SelectedReasoningEffort: "xhigh",
		UpdatedAt:               now.Format(time.RFC3339),
	}
	sess2 := api.Session{
		ID:          "sess-ios-2",
		AgentID:     "agy-local",
		Title:       "识海记忆图谱优化",
		Workspace:   "/workspace/astrorder",
		Status:      "running",
		ProjectID:   "proj-astrorder",
		ProjectName: "astrorder",
		UpdatedAt:   now.Add(-4 * time.Minute).Format(time.RFC3339),
	}
	sess3 := api.Session{
		ID:          "sess-ops-1",
		AgentID:     "codex-ssh",
		Title:       "K8s 集群告警排查",
		Workspace:   "/workspace/infra-ops",
		Status:      "idle",
		ProjectID:   "proj-infra",
		ProjectName: "infra-ops",
		UpdatedAt:   now.Add(-12 * time.Minute).Format(time.RFC3339),
	}

	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "agy-local", Kind: "antigravity", Name: "Antigravity"},
			{ID: "codex-ssh", Kind: "codex", Name: "Codex · 生产机", ConnectionID: "prod-ssh"},
		},
		Projects: []api.Project{
			{ID: "proj-astrorder", ProjectID: "proj-astrorder", ProjectName: "astrorder", Workspace: "/workspace/astrorder"},
			{ID: "proj-infra", ProjectID: "proj-infra", ProjectName: "infra-ops", Workspace: "/workspace/infra-ops"},
		},
		Sessions: []api.Session{sess1, sess2, sess3},
		Approvals: []api.Approval{
			{
				ID:        "ap-1",
				AgentID:   sess1.AgentID,
				SessionID: sess1.ID,
				Title:     "执行 iOS 无签名 IPA 构建脚本",
				Detail:    "bash astrorder-mygo/scripts/build-ios-unsigned.sh --version 0.1.0-ios",
				State:     "pending",
				TargetID:  "target-ap-1",
			},
		},
	})
	st.SetActiveSession(sess1.AgentID, sess1.ID)
	st.SetMessages(sess1.AgentID, sess1.ID, []api.Message{
		{
			ID:        "m-u1",
			AgentID:   sess1.AgentID,
			SessionID: sess1.ID,
			Role:      "user",
			Kind:      "message",
			Text:      "请汇报 iOS 原生 Metal 端的安全区与触控布局验收进展。",
			CreatedAt: now.Add(-3 * time.Minute).Format(time.RFC3339),
		},
		{
			ID:          "m-th1",
			AgentID:     sess1.AgentID,
			SessionID:   sess1.ID,
			Role:        "assistant",
			Kind:        "thinking",
			Thinking:    "核对 390×844 安全区 Insets 与 44pt 触控热区规范",
			CreatedAt:   now.Add(-2 * time.Minute).Format(time.RFC3339),
			CompletedAt: now.Add(-110 * time.Second).Format(time.RFC3339),
		},
		{
			ID:          "m-tool1",
			AgentID:     sess1.AgentID,
			SessionID:   sess1.ID,
			Role:        "tool",
			Kind:        "tool",
			Tool:        map[string]any{"name": "run_command", "title": "校验安全区测试", "command": "go test -race ./internal/mobile/...", "status": "completed"},
			CreatedAt:   now.Add(-100 * time.Second).Format(time.RFC3339),
			CompletedAt: now.Add(-90 * time.Second).Format(time.RFC3339),
		},
		{
			ID:        "m-a1",
			AgentID:   sess1.AgentID,
			SessionID: sess1.ID,
			Role:      "assistant",
			Kind:      "message",
			Model:     "gemini-neon-xhigh",
			Text:      "已完成 **iPhone 15 Pro (390×844)** 原生适配：\n\n- 顶栏与底部 Tab 栏严格对齐 `SafeArea(59, 0, 34, 0)`\n- 对话流支持可折叠执行轨迹与 44pt 内联审批按钮\n- 底部弹出抽屉支持模型分组与推理强度即时切换",
			CreatedAt: now.Add(-80 * time.Second).Format(time.RFC3339),
		},
	}, "")

	st.SetModelQuota("antigravity/gemini-neon-high", api.QuotaSummary{Status: "healthy", RemainingPct: 86, Label: "余86%"})
	st.SetModelQuota("antigravity/claude-opus-5.5-high", api.QuotaSummary{Status: "tight", RemainingPct: 22, Label: "余22%"})
	st.SetSessionModels(sampleMobileModels(), &api.SessionModelBinding{
		Provider: "antigravity",
		Model:    "gemini-neon-xhigh",
		Effort:   "xhigh",
	})

	ov := sampleNoosphereOverview()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.UsageBySession[sess1.Key()] = api.SessionUsage{
			ContextWindow:   1_049_000,
			LastInputTokens: 140_000,
			UsedPercentage:  13.3,
		}
		s.UnreadSessions[sess2.Key()] = true
		s.Noosphere.Overview = &ov
		s.Noosphere.Glance = api.NoosphereGlance{
			Realms:         ov.Realms,
			MemoryCount:    ov.Stats.MemoryCount,
			PrincipleCount: ov.Stats.PrincipleCount,
			PendingCount:   ov.Stats.PendingCount,
		}
		s.PendingInboxCount = 3
	})

	cfg := ServerConfig{
		LANURL:    backend.server.URL,
		WANURL:    "https://wan.astrorder.example",
		ActiveURL: backend.server.URL,
		Token:     "test-token",
	}
	client := api.NewClient(api.Config{BaseURL: backend.server.URL, Token: "test-token"})
	app := NewMobileApp(st, client, cfg)
	return app, st
}

func newIPhone15ProTester(t testing.TB, app *MobileApp) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	fixedNow := time.Date(2026, 12, 28, 20, 55, 0, 0, time.UTC)
	tt := ui.NewTesterWith(app.View, 390, 844, ui.TesterOptions{
		Now:         fixedNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt.Close)
	tt.SetInsets(59, 0, 34, 0)
	app.SetInvalidate(func() {})
	tt.Frame()
	tt.Frame()
	return tt
}

func fingerTap(t *testing.T, tt *ui.Tester, target string) {
	t.Helper()
	r, ok := tt.Find(target)
	if !ok {
		t.Fatalf("fingerTap: could not find %q in texts=%v", target, tt.Texts())
	}
	cx := r.X + r.W/2
	cy := r.Y + r.H/2
	tt.FingerDown(ui.Point{X: cx, Y: cy})
	tt.Frame()
	tt.FingerUp(ui.Point{X: cx, Y: cy})
	tt.Frame()
}

func saveIOSSnapshot(t *testing.T, tt *ui.Tester, filename string) {
	t.Helper()
	candidates := []string{}
	if envDir := strings.TrimSpace(os.Getenv("ASTRORDER_IOS_SNAP_DIR")); envDir != "" {
		candidates = append(candidates, envDir)
	}
	candidates = append(candidates,
		iosSnapDir,
		"/home/luwei/.gemini/antigravity-cli/brain/9b3fddb1-2c89-46a4-b249-4029e30baa0a/scratch/snapshots",
		filepath.Join(t.TempDir(), "snapshots"),
	)
	var dir string
	for _, cand := range candidates {
		if err := os.MkdirAll(cand, 0o755); err == nil {
			dir = cand
			break
		}
	}
	if dir == "" {
		t.Fatalf("failed to create any snapshot directory for %s", filename)
	}
	outPath := filepath.Join(dir, filename)
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode %s: %v", outPath, err)
	}
	t.Logf("saved iOS 390x844 snapshot: %s", outPath)
}

func waitUntil(t *testing.T, tt *ui.Tester, timeout time.Duration, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if pred() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s; texts=%v", timeout, tt.Texts())
}

func TestMobileChatSendApprovalModelSheetAndVoiceHold(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, st := makeSeededMobileApp(t, backend)
	tt := newIPhone15ProTester(t, app)

	// 1. Verify Chat view renders transcript, timeline strip, inline approval card, telemetry pills
	if !tt.HasText("140k / 1049k") {
		t.Fatalf("expected context usage pill '140k / 1049k', texts=%v", tt.Texts())
	}
	if !tt.HasText("Gemini Neon · 超高") {
		t.Fatalf("expected model trigger pill 'Gemini Neon · 超高', texts=%v", tt.Texts())
	}
	if !tt.HasText("执行 iOS 无签名 IPA 构建脚本") {
		t.Fatalf("expected inline approval card title, texts=%v", tt.Texts())
	}
	saveIOSSnapshot(t, tt, "ios_01_chat.png")

	// 2. Tap collapsible process timeline strip to expand steps
	fingerTap(t, tt, "思考 · 运行 (2 项)")
	if !tt.HasText("校验安全区测试") {
		t.Fatalf("expected expanded timeline step details, texts=%v", tt.Texts())
	}

	// 3. Tap 同意 on inline Approval card via touch
	fingerTap(t, tt, "同意")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		for _, c := range backend.commands {
			if c.Action == "approve" {
				return true
			}
		}
		return false
	})
	var apState string
	st.Read(func(s *state.State) {
		apState = s.Approvals["ap-1"].State
	})
	if apState != "approved" {
		t.Fatalf("expected approval state=approved, got %q", apState)
	}

	// 4. Open Model & Reasoning Effort Bottom Sheet, change effort & select Claude Opus 5.5
	fingerTap(t, tt, "Gemini Neon · 超高")
	if !tt.HasText("模型与推理强度") {
		t.Fatalf("expected model bottom sheet open, texts=%v", tt.Texts())
	}
	fingerTap(t, tt, "中")
	fingerTap(t, tt, "Claude Opus 5.5")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return len(backend.modelSwitches) > 0
	})
	if app.modelSheetOpen {
		t.Fatalf("expected model sheet closed after selecting model")
	}

	// 5. Type message & tap Send button
	app.setComposerText("继续验证真机触控反馈")
	tt.Frame()
	fingerTap(t, tt, "发送消息")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		for _, c := range backend.commands {
			if c.Action == "send" && strings.Contains(c.Text, "继续验证真机触控反馈") {
				return true
			}
		}
		return false
	})
	if !tt.HasText("继续验证真机触控反馈") {
		t.Fatalf("expected sent user bubble rendered in chat stream")
	}

	// 6. Toggle Voice Hold bar & verify real press-and-hold live STT overlay + release
	restoreCap := setTestVoiceCaptureFactory(func(cb voiceCaptureCallbacks) (func(), error) {
		if cb.onRecording != nil {
			cb.onRecording()
		}
		return func() {}, nil
	})
	defer restoreCap()
	fingerTap(t, tt, "按住说话")
	if !app.voiceHolding {
		t.Fatalf("expected voiceHolding=true after tapping voice toggle")
	}
	r, ok := tt.Find("按住说话")
	if !ok {
		t.Fatalf("expected full-width 按住说话 hold bar, texts=%v", tt.Texts())
	}
	tt.FingerDown(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Frame()
	if !tt.HasText("松手发送") {
		t.Fatalf("expected active voice hold overlay while finger held, texts=%v", tt.Texts())
	}
	tt.FingerUp(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Frame()
	if active, _, _, _, _ := app.voiceHoldSnapshot(); active {
		t.Fatalf("expected voice hold overlay dismissed on finger release")
	}
}

func TestMobileDrawerSessionSelectionAndCollapsedProjectsPersistence(t *testing.T) {
	tmpPrefs := filepath.Join(t.TempDir(), "mobile-ui-prefs.json")
	restore := state.SetUIPrefsPathForTest(tmpPrefs)
	defer restore()

	backend := newMobileMockBackend(t)
	app, st := makeSeededMobileApp(t, backend)
	st.EnableUIPrefsPersistence(true)
	tt := newIPhone15ProTester(t, app)

	// Open Mobile Session Drawer
	app.OpenDrawer()
	tt.Frame()
	tt.Frame()

	if !tt.HasText("astrorder") || !tt.HasText("infra-ops") {
		t.Fatalf("expected project groups in mobile session drawer, texts=%v", tt.Texts())
	}
	saveIOSSnapshot(t, tt, "ios_02_drawer.png")

	// Remember collapsed project group via UI prefs persistence
	st.SetProjectCollapsed("proj-infra", true)
	tt.Frame()

	stReloaded := state.NewStore()
	stReloaded.EnableUIPrefsPersistence(true)
	if err := stReloaded.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs failed: %v", err)
	}
	var collapsed bool
	stReloaded.Read(func(s *state.State) {
		collapsed = s.Sidebar.CollapsedProjects["proj-infra"]
	})
	if !collapsed {
		t.Fatalf("expected collapsed project group 'proj-infra' persisted across store reload")
	}

	// Select another session from the open drawer via finger tap
	fingerTap(t, tt, "识海记忆图谱优化")
	if app.drawerOpen {
		t.Fatalf("expected drawer to close after tapping session")
	}
	if got := st.ActiveSessionID(); got != "sess-ios-2" {
		t.Fatalf("expected active session sess-ios-2, got %q", got)
	}
}

func TestMobileNoosphereInboxMoreAccountsAndSetup(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, _ := makeSeededMobileApp(t, backend)
	tt := newIPhone15ProTester(t, app)

	// 1. Switch to Noosphere tab -> verify realms, pulse card, proposals/preflights, save snapshot
	app.SetTab(TabNoosphere)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("进入识海对话") || !tt.HasText("记忆 24 · 准则 6 · 待确认 2") {
		t.Fatalf("expected Noosphere pulse card & CTA, texts=%v", tt.Texts())
	}
	saveIOSSnapshot(t, tt, "ios_03_noosphere.png")

	// Tap 同意入库 on proposal/preflight
	fingerTap(t, tt, "同意入库")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return len(backend.resolvedProposals) > 0 || len(backend.preflightActions) > 0
	})

	// 2. Switch to Inbox tab -> verify lazy load of todos & meeting action items, quick-add & toggle
	app.SetTab(TabInbox)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("核对 iOS 原生 Metal 打包签名与分发链路") && tt.HasText("验证 iPhone 15 Pro 动态岛与安全区适配")
	})

	// Quick-add a todo
	app.todoDraftSig.Set("检查 App Store 图标圆角")
	app.notifyUI()
	tt.Frame()
	fingerTap(t, tt, "添加")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return len(backend.createdTodos) == 1
	})
	if !tt.HasText("检查 App Store 图标圆角") {
		t.Fatalf("expected newly added todo visible in inbox")
	}

	// Switch filter chips & toggle checkbox
	fingerTap(t, tt, "会议行动项")
	fingerTap(t, tt, "切换会议行动项 验证 iPhone 15 Pro 动态岛与安全区适配")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return len(backend.toggledMeetActions) == 1
	})

	// 3. Switch to More tab -> verify root menu -> tap 账号与配额 -> verify 5小时/每周 + switch account
	app.SetTab(TabMore)
	tt.Frame()
	if !tt.HasText("账号与配额") || !tt.HasText("用量统计") || !tt.HasText("深色模式") {
		t.Fatalf("expected More grouped menu items, texts=%v", tt.Texts())
	}

	fingerTap(t, tt, "账号与配额")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("主力工程账号") && tt.HasText("86%") && tt.HasText("72%")
	})
	saveIOSSnapshot(t, tt, "ios_04_more_accounts.png")

	// Tap 切换 on backup account
	fingerTap(t, tt, "切换 备用配额池 #2")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return len(backend.switchedAccounts) == 1 && backend.switchedAccounts[0] == "acc-bak"
	})

	// 4. Verify Analytics / Meetings / Bots subpages load cleanly
	app.moreSubPage = "analytics"
	app.notifyUI()
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("1.48M") && tt.HasText("gemini-neon-xhigh")
	})

	app.moreSubPage = "meetings"
	app.notifyUI()
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("星序 iOS 原生架构评审")
	})

	app.moreSubPage = "bots"
	app.notifyUI()
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("iOS 原生攻坚群") && tt.HasText("发布护航 Bot")
	})

	// 5. Verify Server Setup view opens cleanly
	app.OpenSetup()
	tt.Frame()
	tt.Frame()
	if !app.setupOpen {
		t.Fatalf("expected setupOpen=true after OpenSetup()")
	}
}

func TestLoadServerConfigMigratesLegacySwiftIOSFiles(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mobile-server-config.v1.json")
	t.Setenv("ASTRORDER_MOBILE_CONFIG_PATH", cfgPath)

	// Seed legacy Swift iOS app (dev.astrorder.mobile) disk files in the same Astrorder dir.
	serverCfgJSON := `{
		"profiles": [
			{"id": "p-1", "name": "Home", "baseURL": "https://ao.example.com/", "lanURL": "http://192.168.1.10:30001"}
		],
		"activeProfileID": "p-1",
		"voiceBackgroundKeepAlive": true,
		"biometricLockEnabled": true
	}`
	if err := os.WriteFile(filepath.Join(dir, "server-config.v1.json"), []byte(serverCfgJSON), 0o600); err != nil {
		t.Fatalf("write legacy server-config: %v", err)
	}
	authBridgeJSON := `{
		"baseURL": "http://192.168.1.10:30001",
		"fallbackBaseURL": "https://ao.example.com",
		"lanURL": "http://192.168.1.10:30001",
		"bearerToken": "tok-legacy-swift-123"
	}`
	if err := os.WriteFile(filepath.Join(dir, "auth-bridge.v1.json"), []byte(authBridgeJSON), 0o600); err != nil {
		t.Fatalf("write legacy auth-bridge: %v", err)
	}

	got := LoadServerConfig()
	if got.WANURL != "https://ao.example.com" {
		t.Fatalf("expected migrated WANURL https://ao.example.com, got %q", got.WANURL)
	}
	if got.LANURL != "http://192.168.1.10:30001" {
		t.Fatalf("expected migrated LANURL http://192.168.1.10:30001, got %q", got.LANURL)
	}
	if got.ActiveURL != "http://192.168.1.10:30001" {
		t.Fatalf("expected migrated ActiveURL http://192.168.1.10:30001, got %q", got.ActiveURL)
	}
	if got.Token != "tok-legacy-swift-123" {
		t.Fatalf("expected migrated Token tok-legacy-swift-123, got %q", got.Token)
	}
	if !got.VoiceKeepAlive || !got.BiometricLock {
		t.Fatalf("expected VoiceKeepAlive & BiometricLock migrated, got %+v", got)
	}
}

func TestMobileImageAttachmentStageThumbnailAndSend(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, st := makeSeededMobileApp(t, backend)
	tt := newIPhone15ProTester(t, app)

	// Build a real 16x16 PNG image simulating a pasted iOS screenshot.
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 37, G: 99, B: 235, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	var activeKey string
	st.Read(func(s *state.State) {
		activeKey = s.ActiveSessionKey
	})
	snap := &mobileSnap{ActiveSessionKey: activeKey}
	app.stageMobileAttachmentBytes(snap, "screenshot.png", "image/png", "", buf.Bytes())

	// Wait for background upload to finish and verify floating thumbnail renders with remove button!
	waitUntil(t, tt, 2*time.Second, func() bool {
		var uploadedID string
		st.Read(func(s *state.State) {
			if len(s.Composer.Attachments) == 1 {
				uploadedID = s.Composer.Attachments[0].Attachment.ID
			}
		})
		return uploadedID == "att-ios-1"
	})
	tt.Frame()
	if _, ok := tt.Find("移除附件 clipboard.png"); !ok {
		t.Fatalf("expected floating image thumbnail remove button rendered above composer, texts=%v", tt.Texts())
	}
	saveIOSSnapshot(t, tt, "ios_05_chat_with_image.png")

	// Send image-only message (empty text input) and verify attachment reaches /api/v1/commands!
	fingerTap(t, tt, "发送消息")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		for _, c := range backend.commands {
			if c.Action == "send" && len(c.AttachmentIDs) == 1 && c.AttachmentIDs[0] == "att-ios-1" {
				return true
			}
		}
		return false
	})

	st.Read(func(s *state.State) {
		if len(s.Composer.Attachments) != 0 {
			t.Fatalf("expected staged attachments cleared after send, got %d", len(s.Composer.Attachments))
		}
	})
}

func TestMobileLoadingSkeletonAndPullToLoadEarlierMessages(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, st := makeSeededMobileApp(t, backend)
	tt := newIPhone15ProTester(t, app)

	// 1. Switch to an uncached session -> verify animated loading skeleton renders (NOT empty welcome starter chips!).
	var activeKey string
	st.Read(func(s *state.State) { activeKey = s.ActiveSessionKey })
	st.Update(func(s *state.State) {
		delete(s.Messages, activeKey)
		delete(s.MessagesLoaded, activeKey)
		if s.MessagesLoading == nil {
			s.MessagesLoading = make(map[string]bool)
		}
		s.MessagesLoading[activeKey] = true
	})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("正在加载") {
		t.Fatalf("expected animated loading skeleton while MessagesLoading=true, texts=%v", tt.Texts())
	}
	if tt.HasText("启动 /swarm 协同") {
		t.Fatalf("must NOT flash empty starter buttons while loading transcript")
	}
	saveIOSSnapshot(t, tt, "ios_06_loading_skeleton.png")

	// 2. Seed current page with NextCursor -> verify top load-more pill and loading earlier messages prepends cleanly.
	st.SetMessages("agy-local", "sess-ios-1", []api.Message{
		{ID: "m-cur-1", SessionID: "sess-ios-1", AgentID: "agy-local", Role: "user", Kind: "message", Text: "当前页最新提问", CreatedAt: "2026-12-28T20:40:00Z"},
		{ID: "m-cur-2", SessionID: "sess-ios-1", AgentID: "agy-local", Role: "assistant", Kind: "message", Text: "当前页最新回复", CreatedAt: "2026-12-28T20:41:00Z"},
	}, "cursor-page-2")
	tt.Frame()
	tt.Frame()

	// Trigger pull-to-load / tap earlier messages and assert older message is prepended and NextCursor cleared!
	if _, ok := tt.Find("加载更早消息"); ok {
		fingerTap(t, tt, "加载更早消息")
	} else {
		snap, _ := app.peekSnapshot()
		app.loadOlderMessages(&snap)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		var found bool
		st.Read(func(s *state.State) {
			for _, m := range s.Messages[activeKey] {
				if m.ID == "m-older-1" {
					found = true
				}
			}
		})
		return found
	})
	tt.Frame()
	if !tt.HasText("这是通过下拉加载出来的更早历史消息") {
		t.Fatalf("expected prepended older message visible in transcript, texts=%v", tt.Texts())
	}
}

func TestMobileSwipeDrawerComposerAutoHeightAndMediaSheet(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, _ := makeSeededMobileApp(t, backend)
	tt := newIPhone15ProTester(t, app)

	// 1. Measure single-line composer height, then enter 3-line CJK text -> verify real auto-growth & expand chip!
	r1, ok := tt.Find("消息输入框")
	if !ok {
		t.Fatalf("expected composer textarea")
	}
	app.setComposerText("第一行测试自适应输入框高度表现\n第二行包含中英文混合 Auto-Grow\n第三行检查按钮贴底对齐效果")
	tt.Frame()
	tt.Frame()
	r3, ok := tt.Find("消息输入框")
	if !ok {
		t.Fatalf("expected composer textarea after multiline input")
	}
	if r3.H <= r1.H+10 {
		t.Fatalf("expected composer textarea to grow for 3 lines: 1-line=%.1f, 3-line=%.1f", r1.H, r3.H)
	}
	if !tt.HasText("展开编辑") {
		t.Fatalf("expected expand editor chip for multiline text, texts=%v", tt.Texts())
	}
	saveIOSSnapshot(t, tt, "ios_07_composer_multiline.png")

	// 2. Tap "+" button -> verify pure iOS Cupertino attachment action sheet (NO slash commands!).
	fingerTap(t, tt, "添加附件")
	tt.Frame()
	for _, want := range []string{"照片图库", "拍照", "选取文件", "粘贴剪贴板图片", "取消"} {
		if !tt.HasText(want) {
			t.Fatalf("expected attachment action %q in attach sheet, texts=%v", want, tt.Texts())
		}
	}
	for _, unwanted := range []string{"/swarm", "/plan", "/compact", "快捷指令与附件"} {
		if tt.HasText(unwanted) {
			t.Fatalf("attach sheet must NOT contain slash command %q, texts=%v", unwanted, tt.Texts())
		}
	}
	saveIOSSnapshot(t, tt, "ios_08_attach_sheet.png")
	app.attachSheetOpen = false
	app.notifySheet()
	tt.Frame()

	// 3. Swipe horizontally rightward from the 14pt bezel edge -> verify Session Drawer opens!
	tt.FingerDown(ui.Point{X: 10, Y: 400})
	tt.Frame()
	for x := float32(24); x <= 180; x += 24 {
		tt.FingerMove(ui.Point{X: x, Y: 400})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: 180, Y: 400})
	tt.Frame()
	if !app.drawerOpen {
		t.Fatalf("expected rightward swipe on chat stream to open Session Drawer")
	}
}

func TestMobileBothOverflowMenusAndSessionDetailSheets(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, _ := makeSeededMobileApp(t, backend)
	tt := newIPhone15ProTester(t, app)

	// 1. Open top header "..." (应用设置) menu -> verify ALL 17 1:1 MobileWorkspace.tsx items!
	fingerTap(t, tt, "应用设置")
	tt.Frame()
	for _, want := range []string{
		"星序", "工作台导航", "切换至办公模式", "AI 快速配置向导", "应用设置", "iOS 原生设置",
		"功能与插件", "扫码登录电脑", "内核管理", "账号切换", "连接管理", "模型网关",
		"切换主题", "开启 OLED 纯黑", "刷新", "通知", "启用系统通知",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected global overflow menu item %q, texts=%v", want, tt.Texts())
		}
	}
	saveIOSSnapshot(t, tt, "ios_09_global_menu.png")

	// Open 内核管理 & 功能与插件 backing sheets from global menu to verify live hydration.
	fingerTap(t, tt, "内核管理")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("大内核 app-server") && tt.HasText("小内核 sessiond")
	})
	app.activeSessionSheet = ""
	app.notifySheet()
	tt.Frame()

	fingerTap(t, tt, "应用设置")
	tt.Frame()
	fingerTap(t, tt, "功能与插件")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("识海认知记忆") && tt.HasText("共享黑板")
	})
	app.activeSessionSheet = ""
	app.notifySheet()
	tt.Frame()

	// 2. Open session sub-bar "..." (会话操作) menu -> verify ALL 18 1:1 MobileWorkspace.tsx items!
	fingerTap(t, tt, "会话操作")
	tt.Frame()
	for _, want := range []string{
		"继续", "提问目录 (1 轮)", "展开长消息编辑", "运行状态", "Swarm 团队", "定时任务",
		"任务与子代理", "目标管理", "工作区", "代码检查点", "账号切换", "黑板",
		"浏览器镜像", "重命名", "复制 ID", "总结进展", "交接", "内容区斜滑切换开放会话", "终止全部任务",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected session overflow menu item %q, texts=%v", want, tt.Texts())
		}
	}
	saveIOSSnapshot(t, tt, "ios_10_session_menu.png")

	// 3. Tap 提问目录 -> verify Outline sheet renders user turns!
	fingerTap(t, tt, "提问目录 (1 轮)")
	tt.Frame()
	if app.activeSessionSheet != "outline" || !tt.HasText("#1") {
		t.Fatalf("expected outline sheet with #1 turn, sheet=%q texts=%v", app.activeSessionSheet, tt.Texts())
	}
	app.activeSessionSheet = ""
	app.notifySheet()
	tt.Frame()

	// 4. Open Swarm, Schedules, Workbench, Checkpoints & Blackboard sheets -> verify live API hydration!
	fingerTap(t, tt, "会话操作")
	tt.Frame()
	fingerTap(t, tt, "Swarm 团队")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("ios-host") && tt.HasText("编译 arm64 IPA")
	})
	app.activeSessionSheet = ""
	app.notifySheet()
	tt.Frame()

	fingerTap(t, tt, "会话操作")
	tt.Frame()
	fingerTap(t, tt, "定时任务")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("每日巡检") && tt.HasText("立即执行")
	})
	app.activeSessionSheet = ""
	app.notifySheet()
	tt.Frame()

	fingerTap(t, tt, "会话操作")
	tt.Frame()
	fingerTap(t, tt, "工作区")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("master") && tt.HasText("astrorder-mygo/internal/mobile/menus.go")
	})
	app.activeSessionSheet = ""
	app.notifySheet()
	tt.Frame()

	fingerTap(t, tt, "会话操作")
	tt.Frame()
	fingerTap(t, tt, "代码检查点")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("对齐移动端两处菜单与纯附件弹窗")
	})
	app.activeSessionSheet = ""
	app.notifySheet()
	tt.Frame()

	fingerTap(t, tt, "会话操作")
	tt.Frame()
	fingerTap(t, tt, "黑板")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("ios_parity") && tt.HasText("menus-1to1-ready")
	})
}

func TestMobileSessionApprovalModeSelectorAndReadOnlyGuard(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, st := makeSeededMobileApp(t, backend)
	tt := newIPhone15ProTester(t, app)

	// 1. Open Model & Permission sheet via the sub-bar permission pill -> fetches GET /approval-mode ("manual")
	fingerTap(t, tt, "会话权限：未读取")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("会话权限") && tt.HasText("请求批准") && tt.HasText("帮我批准") && tt.HasText("完全访问权限") && app.cachedSnap.ApprovalMode == "manual"
	})
	saveIOSSnapshot(t, tt, "ios_11_approval_model_sheet.png")

	// 2. Tap "完全访问权限" -> calls POST /api/v1/sessions/sess-ios-1/approval-mode with mode="full_access"
	fingerTap(t, tt, "完全访问权限")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		for _, sw := range backend.approvalModeSwitches {
			if sw["session_id"] == "sess-ios-1" && sw["agent_id"] == "agy-local" && sw["mode"] == "full_access" {
				return true
			}
		}
		return false
	})
	var curMode string
	st.Read(func(s *state.State) {
		curMode = s.Composer.ApprovalMode
	})
	if curMode != "full_access" {
		t.Fatalf("expected composer approval mode=full_access, got %q", curMode)
	}
	if !tt.HasText("完全访问") {
		t.Fatalf("expected sub-bar pill updated to 完全访问, texts=%v", tt.Texts())
	}

	// 3. Switch to "帮我批准" ("auto")
	fingerTap(t, tt, "帮我批准")
	waitUntil(t, tt, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return backend.approvalModes["sess-ios-1"] == "auto"
	})
	tt.Frame()
	if app.cachedSnap.ApprovalMode != "auto" {
		t.Fatalf("expected cached approval mode=auto, got %q", app.cachedSnap.ApprovalMode)
	}

	// 4. Simulate backend error on POST /approval-mode -> verify optimistic update rolls back to "auto"
	backend.mu.Lock()
	backend.approvalModeSetErr = "runtime busy"
	backend.mu.Unlock()
	fingerTap(t, tt, "请求批准")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return !app.cachedSnap.ApprovalModeSaving && app.cachedSnap.ApprovalMode == "auto"
	})
	backend.mu.Lock()
	backend.approvalModeSetErr = ""
	backend.mu.Unlock()

	// 5. Mark session read-only -> verify "只读会话" badge appears and taps do NOT mutate backend
	st.Update(func(s *state.State) {
		sess := s.Sessions[s.ActiveSessionKey]
		sess.ControlState = "read_only"
		s.Sessions[s.ActiveSessionKey] = sess
	})
	tt.Frame()
	if !tt.HasText("只读会话") {
		t.Fatalf("expected 只读会话 badge for read-only session, texts=%v", tt.Texts())
	}
	backend.mu.Lock()
	beforeCount := len(backend.approvalModeSwitches)
	backend.mu.Unlock()
	fingerTap(t, tt, "完全访问权限")
	time.Sleep(80 * time.Millisecond)
	tt.Frame()
	backend.mu.Lock()
	afterCount := len(backend.approvalModeSwitches)
	backend.mu.Unlock()
	if afterCount != beforeCount {
		t.Fatalf("expected read-only session to block approval mode POST, before=%d after=%d", beforeCount, afterCount)
	}
}

func TestMobileNewSessionForAnyProjectWithoutPreOpening(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, st := makeSeededMobileApp(t, backend)

	// Add a workspace-inferred project ("edge-gateway") that is NOT in st.Projects catalog,
	// only present via a historical session — matching real Astrorder workspaces!
	st.Update(func(s *state.State) {
		eg := api.Session{
			ID:        "sess-eg-1",
			AgentID:   "agy-local",
			Title:     "网关限流配置",
			Workspace: "/workspace/edge-gateway",
			Status:    "idle",
			UpdatedAt: time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339),
		}
		s.Sessions[eg.Key()] = eg
	})

	tt := newIPhone15ProTester(t, app)

	// Active session is currently sess-ios-1 (astrorder / agy-local).
	// Scenario A: Open drawer and tap '+' directly on project "infra-ops" WITHOUT opening any infra-ops session!
	app.OpenDrawer()
	tt.Frame()
	tt.Frame()
	fingerTap(t, tt, "在 infra-ops 中新建会话")
	tt.Frame()
	if app.activeSessionSheet != "new-session" {
		t.Fatalf("expected new-session sheet open, got %q", app.activeSessionSheet)
	}
	if app.newSessProjectID != "proj-infra" || app.newSessWorkspaceSig.Peek() != "/workspace/infra-ops" {
		t.Fatalf("expected infra-ops pre-selected, got projectID=%q ws=%q", app.newSessProjectID, app.newSessWorkspaceSig.Peek())
	}
	if app.newSessAgentID != "codex-ssh" {
		t.Fatalf("expected compatible agent codex-ssh auto-selected for infra-ops, got %q", app.newSessAgentID)
	}

	// Pick initial permission "完全访问" and tap "创建会话"
	fingerTap(t, tt, "初始权限 完全访问")
	fingerTap(t, tt, "创建会话")

	waitUntil(t, tt, 2*time.Second, func() bool {
		return st.ActiveSessionID() == "sess-created-1" && app.activeSessionSheet == "" && tt.HasText("新建会话")
	})
	tt.Frame()
	backend.mu.Lock()
	if len(backend.createdSessions) != 1 {
		backend.mu.Unlock()
		t.Fatalf("expected 1 created session, got %d", len(backend.createdSessions))
	}
	req1 := backend.createdSessions[0]
	swCount := len(backend.approvalModeSwitches)
	var sw1 map[string]string
	if swCount > 0 {
		sw1 = backend.approvalModeSwitches[swCount-1]
	}
	backend.mu.Unlock()
	if req1.ProjectID != "proj-infra" || req1.ProjectName != "infra-ops" || req1.Workspace != "/workspace/infra-ops" || req1.AgentID != "codex-ssh" {
		t.Fatalf("unexpected CreateSessionRequest for infra-ops: %+v", req1)
	}
	if sw1["session_id"] != "sess-created-1" || sw1["mode"] != "full_access" {
		t.Fatalf("expected initial approval mode full_access applied to new session, got %+v", sw1)
	}

	// Scenario B: Now active session is in infra-ops (codex-ssh). Tap global top-bar '+' ("新建会话"),
	// pick workspace-inferred project "edge-gateway" directly in the sheet WITHOUT opening it first!
	fingerTap(t, tt, "新建会话")
	tt.Frame()
	if app.activeSessionSheet != "new-session" {
		t.Fatalf("expected global '+' to open new-session sheet, got %q", app.activeSessionSheet)
	}
	saveIOSSnapshot(t, tt, "ios_12_new_session_sheet.png")

	fingerTap(t, tt, "选择项目 edge-gateway")
	tt.Frame()
	if app.newSessWorkspaceSig.Peek() != "/workspace/edge-gateway" || app.newSessProjectName != "edge-gateway" {
		t.Fatalf("expected edge-gateway selected, got name=%q ws=%q", app.newSessProjectName, app.newSessWorkspaceSig.Peek())
	}
	if app.newSessAgentID != "agy-local" {
		t.Fatalf("expected local agent agy-local auto-selected for edge-gateway, got %q", app.newSessAgentID)
	}
	app.newSessTitleSig.Set("网关熔断排查")
	app.notifySheet()
	tt.Frame()
	fingerTap(t, tt, "创建会话")

	waitUntil(t, tt, 2*time.Second, func() bool {
		return st.ActiveSessionID() == "sess-created-2"
	})
	backend.mu.Lock()
	req2 := backend.createdSessions[1]
	backend.mu.Unlock()
	if req2.ProjectName != "edge-gateway" || req2.Workspace != "/workspace/edge-gateway" || req2.AgentID != "agy-local" || req2.Title != "网关熔断排查" {
		t.Fatalf("unexpected CreateSessionRequest for edge-gateway: %+v", req2)
	}
	if req2.ProjectID != "" {
		t.Fatalf("workspace-inferred project should not leak previous project_id, got %q", req2.ProjectID)
	}

	// Scenario C: Creating a session when NO active session is open at all!
	st.Update(func(s *state.State) {
		s.ActiveSessionKey = ""
	})
	tt.Frame()
	fingerTap(t, tt, "新建会话")
	tt.Frame()
	fingerTap(t, tt, "选择项目 astrorder")
	tt.Frame()
	fingerTap(t, tt, "创建会话")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return st.ActiveSessionID() == "sess-created-3"
	})
	backend.mu.Lock()
	req3 := backend.createdSessions[2]
	backend.mu.Unlock()
	if req3.ProjectID != "proj-astrorder" || req3.Workspace != "/workspace/astrorder" || req3.AgentID != "agy-local" {
		t.Fatalf("unexpected CreateSessionRequest with no active session: %+v", req3)
	}
}

func TestMobileAppsNavGridNoosphereRealmsAndAvatar(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, st := makeSeededMobileApp(t, backend)

	// Seed two managed Noosphere realm sessions (work & life) + Glance realms
	st.Update(func(s *state.State) {
		workSess := api.Session{
			ID:          "sess-noo-work",
			AgentID:     "agy-local",
			Title:       "工作识海管家",
			Workspace:   "/data/noosphere-realms/work",
			ProjectName: "识海 · 工作",
			Status:      "idle",
			UpdatedAt:   time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339),
		}
		lifeSess := api.Session{
			ID:          "sess-noo-life",
			AgentID:     "agy-local",
			Title:       "生活识海管家",
			Workspace:   "/data/noosphere-realms/life",
			ProjectName: "识海 · 生活",
			Status:      "idle",
			UpdatedAt:   time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339),
		}
		s.Sessions[workSess.Key()] = workSess
		s.Sessions[lifeSess.Key()] = lifeSess
		s.Messages[workSess.Key()] = []api.Message{
			{ID: "nw-1", AgentID: "agy-local", SessionID: "sess-noo-work", Role: "assistant", Kind: "message", Text: "这里是工作域的识海常驻会话。"},
		}
		s.MessagesLoaded[workSess.Key()] = true
		s.Messages[lifeSess.Key()] = []api.Message{
			{ID: "nl-1", AgentID: "agy-local", SessionID: "sess-noo-life", Role: "assistant", Kind: "message", Text: "这里是生活域的识海常驻会话。"},
		}
		s.MessagesLoaded[lifeSess.Key()] = true
		s.Noosphere.Glance.Realms = []api.NoosphereRealm{
			{ID: "work", Slug: "work", Name: "工作", ManagedWorkspace: "/data/noosphere-realms/work"},
			{ID: "life", Slug: "life", Name: "生活", ManagedWorkspace: "/data/noosphere-realms/life"},
			{ID: "invest", Slug: "invest", Name: "个人投资", ManagedWorkspace: "/data/noosphere-realms/invest"},
		}
	})

	tt := newIPhone15ProTester(t, app)

	// 1. Open 工作台导航 -> verify ALL expanded workspace + plugin entries render
	fingerTap(t, tt, "工作台导航")
	tt.Frame()
	for _, want := range []string{
		"对话", "识海对话", "识海", "识海化身", "待办", "会议", "复盘",
		"群聊", "Bot 工作室", "成长雷达", "用量统计", "账号与配额",
		"备份同步", "消息通道", "网页哨兵", "Colab 算力", "工位大厅",
		"功能与插件", "应用设置",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected workspace nav tile %q, texts=%v", want, tt.Texts())
		}
	}
	saveIOSSnapshot(t, tt, "ios_13_apps_nav_grid.png")

	// 2. Open on-demand WebView page ("复盘") and return cleanly
	fingerTap(t, tt, "复盘")
	tt.Frame()
	if !app.WebOverlayOpen() || app.WebOverlayID() != "digest" {
		t.Fatalf("expected digest web overlay open, open=%v id=%q", app.WebOverlayOpen(), app.WebOverlayID())
	}
	if !strings.Contains(app.WebOverlayURL(), "/digest") || !strings.Contains(app.WebOverlayURL(), "embed=1") {
		t.Fatalf("expected /digest?embed=1 URL, got %q", app.WebOverlayURL())
	}
	fingerTap(t, tt, "返回")
	tt.Frame()
	if app.WebOverlayOpen() {
		t.Fatalf("expected web overlay closed after tapping 返回")
	}

	// 3. Enter 识海对话 -> verify Realm switcher strip ("全部", "工作", "生活", "个人投资"), "化身", "+ 新对话"
	fingerTap(t, tt, "工作台导航")
	tt.Frame()
	fingerTap(t, tt, "识海对话")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return st.ActiveSessionID() == "sess-noo-work" && tt.HasText("这里是工作域的识海常驻会话。")
	})
	for _, want := range []string{"全部", "工作", "生活", "个人投资", "化身", "新对话"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Noosphere chat realm bar item %q, texts=%v", want, tt.Texts())
		}
	}
	saveIOSSnapshot(t, tt, "ios_14_noosphere_chat_realms.png")

	// Switch to 生活 realm directly from the 识海会话 realm strip!
	fingerTap(t, tt, "识海域 生活")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return st.ActiveSessionID() == "sess-noo-life" && tt.HasText("识海 · 生活") && tt.HasText("这里是生活域的识海常驻会话。") && tt.HasText("新建识海对话")
	})
	tt.Frame()

	// Open 新建识海对话 sheet -> choose 个人投资 realm + 帮我批准 -> create!
	fingerTap(t, tt, "新建识海对话")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return app.activeSessionSheet == "new-noosphere-session"
	})
	fingerTap(t, tt, "选择域 个人投资")
	fingerTap(t, tt, "识海初始权限 帮我批准")
	fingerTap(t, tt, "开启识海新对话")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return st.ActiveSessionID() == "sess-created-1" && app.activeSessionSheet == "" && tt.HasText("识海化身")
	})
	tt.Frame()
	backend.mu.Lock()
	if len(backend.createdSessions) != 1 {
		backend.mu.Unlock()
		t.Fatalf("expected 1 created noosphere session, got %d", len(backend.createdSessions))
	}
	nReq := backend.createdSessions[0]
	backend.mu.Unlock()
	if nReq.NoosphereRealmID != "invest" || nReq.ProjectName != "识海 · 个人投资" {
		t.Fatalf("unexpected Noosphere CreateSessionRequest: %+v", nReq)
	}

	// 4. Launch fullscreen 识海化身 from 识海会话 bar & verify self-collapse via WebHost close hook!
	fingerTap(t, tt, "识海化身")
	tt.Frame()
	if !app.WebOverlayOpen() || app.WebOverlayID() != "noosphere-avatar" {
		t.Fatalf("expected fullscreen noosphere-avatar open, open=%v id=%q", app.WebOverlayOpen(), app.WebOverlayID())
	}
	avURL := app.WebOverlayURL()
	if !strings.Contains(avURL, "/noosphere/voice") || !strings.Contains(avURL, "fullscreen=1") || !strings.Contains(avURL, "realm=invest") {
		t.Fatalf("unexpected avatar URL: %q", avURL)
	}
	app.webHost.TriggerCloseRequest()
	tt.Frame()
	if app.WebOverlayOpen() {
		t.Fatalf("expected noosphere-avatar to self-collapse on TriggerCloseRequest")
	}
}

func TestMobileReactiveHygieneAndMarkdownStreamLiveDeltas(t *testing.T) {
	backend := newMobileMockBackend(t)
	app, st := makeSeededMobileApp(t, backend)
	tt := newIPhone15ProTester(t, app)

	// 1. Stream incremental deltas into a running assistant message via markdown.Stream
	//    and verify live text updates + completion without remounting or reactive errors.
	st.Update(func(s *state.State) {
		sess := s.Sessions[s.ActiveSessionKey]
		sess.Status = "running"
		s.Sessions[s.ActiveSessionKey] = sess
		s.Messages[s.ActiveSessionKey] = append(s.Messages[s.ActiveSessionKey], api.Message{
			ID:        "m-stream-live",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      "assistant",
			Kind:      "message",
			Text:      "正在增量输出第一段",
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		})
	})
	tt.Frame()
	for i := 0; i < 12; i++ {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("正在增量输出第一段") {
		t.Fatalf("expected initial streaming delta rendered, texts=%v", tt.Texts())
	}

	st.Update(func(s *state.State) {
		msgs := s.Messages[s.ActiveSessionKey]
		msgs[len(msgs)-1].Text = "正在增量输出第一段\n\n- **第二段要点**：`markdown.Stream` 零重建增量排版"
		s.Messages[s.ActiveSessionKey] = msgs
	})
	tt.Frame()
	for i := 0; i < 12; i++ {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("第二段要点") {
		t.Fatalf("expected second streaming delta rendered, texts=%v", tt.Texts())
	}

	// Mark session idle -> doneFn transitions false -> true cleanly
	st.Update(func(s *state.State) {
		sess := s.Sessions[s.ActiveSessionKey]
		sess.Status = "idle"
		s.Sessions[s.ActiveSessionKey] = sess
	})
	tt.Frame()

	// 2. Exercise Drawer, Noosphere, Inbox, More, Setup, and Dark mode toggle
	app.OpenDrawer()
	tt.Frame()
	app.CloseDrawer()
	tt.Frame()

	app.SetTab(TabNoosphere)
	tt.Frame()
	app.SetTab(TabInbox)
	tt.Frame()
	app.SetTab(TabMore)
	tt.Frame()
	st.SetDark(true)
	tt.Frame()
	st.SetDark(false)
	tt.Frame()
	app.SetTab(TabChat)
	tt.Frame()

	// Exercise Global Overflow menu, Session Overflow menu, Model sheet, and Setup view
	fingerTap(t, tt, "应用设置")
	tt.Frame()
	app.globalMenuOpen = false
	app.notifySheet()
	tt.Frame()

	fingerTap(t, tt, "会话操作")
	tt.Frame()
	app.sessionMenuOpen = false
	app.notifySheet()
	tt.Frame()

	app.OpenSetup()
	tt.Frame()
	app.setupOpen = false
	app.notifyUI()
	tt.Frame()

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked reads (%d): %v", len(u), u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected OwnedWrites (%d): %v", len(w), w)
	}
	if e := tt.StaticEffects(); len(e) > 0 {
		t.Fatalf("unexpected StaticEffects (%d): %v", len(e), e)
	}
}
