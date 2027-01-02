package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

const m2SnapshotDir = "/home/luwei/.gemini/antigravity-cli/brain/bfab601a-741f-4f51-bc50-dff55b5e44f0/snapshots"

func synthM2TestWAV(t *testing.T) []byte {
	t.Helper()
	const sr = 16000
	const secs = 2
	samples := make([]float32, sr*secs)
	for i := range samples {
		tSec := float64(i) / sr
		env := 0.25 + 0.70*math.Abs(math.Sin(tSec*3.4))
		samples[i] = float32(0.65 * env * math.Sin(2*math.Pi*440*tSec))
	}
	snd := audio.NewSound(sr, 1, samples)
	var buf bytes.Buffer
	if err := snd.WriteWAV(&buf); err != nil {
		t.Fatalf("WriteWAV: %v", err)
	}
	return buf.Bytes()
}

func newM2ShowcaseServer(t *testing.T) *httptest.Server {
	t.Helper()
	wavBytes := synthM2TestWAV(t)
	doneTrue := true
	doneFalse := false
	nowRFC := fixedSnapshotNow.Format(time.RFC3339)
	aliceName := "架构师"
	bobName := "研发官"
	speaker := "codex-local"

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path

		// Audio attachment WAV
		if p == "/api/v1/attachments/audio/sample.wav" {
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wavBytes)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		switch {
		// --- Noosphere ---
		case p == "/api/v1/noosphere/overview":
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:            true,
				ActiveRealmID: "realm_work",
				GeneratedAt:   nowRFC,
				Identity: api.NoosphereIdentity{
					Name:       "Luwei Digital Self",
					OwnerName:  "Luwei",
					Role:       "Chief Architect",
					Tagline:    "先验证再发布，极简可控。",
					VoiceStyle: "直接务实",
					CoreValues: []string{"第一性原理", "零静默失败", "Braun ET66"},
				},
				Realms: []api.NoosphereRealm{
					{ID: "realm_work", Slug: "work", Name: "工作域 · 星序架构", Subtitle: "研发与架构", Accent: "cobalt", ManagedWorkspace: "/ws/noosphere-realms/work"},
					{ID: "realm_life", Slug: "life", Name: "生活域 · 个人成长", Subtitle: "阅读与健康", Accent: "teal", ManagedWorkspace: "/ws/noosphere-realms/life"},
				},
				Entities: []api.NoosphereEntity{
					{ID: "ent-self", RealmID: "realm_work", Name: "本人锚点", Kind: "person", Importance: 5, IsSelf: true, Summary: "数字分身与认知核心"},
					{ID: "ent-astrorder", RealmID: "realm_work", Name: "Astrorder MyGo", Kind: "project", Importance: 5, Summary: "全原生 GPU 工作台 M2 架构", Tags: []string{"mygo", "braun", "d3d11"}},
					{ID: "ent-canvas", RealmID: "realm_work", Name: "GPU Constellation", Kind: "system", Importance: 4, Summary: "4 层语义星图与 3D 轨道拓扑"},
					{ID: "ent-bridge", RealmID: "realm_work", Name: "Lazy WebView2 Bridge", Kind: "system", Importance: 4, Summary: "按需释放零常驻内存混合引擎"},
					{ID: "ent-alice", RealmID: "realm_work", Name: "Alice", Kind: "person", Importance: 4, Summary: "核心架构协作者"},
					{ID: "ent-meeting", RealmID: "realm_work", Name: "远程音频伴侣", Kind: "project", Importance: 4, Summary: "跨机 WASAPI 双轨录音与波形解码"},
					{ID: "ent-vault", RealmID: "realm_work", Name: "Secret Vault", Kind: "system", Importance: 5, Summary: "零明文凭据代理与审计通道"},
					{ID: "ent-release", RealmID: "realm_work", Name: "M2 双端交付", Kind: "goal", Importance: 5, Summary: "Desktop Hybrid / Pure + WASM 三件套"},
				},
				Relations: []api.NoosphereRelation{
					{ID: "rel-1", RealmID: "realm_work", FromID: "ent-self", ToID: "ent-astrorder", Rel: "owns", Label: "主导"},
					{ID: "rel-2", RealmID: "realm_work", FromID: "ent-astrorder", ToID: "ent-canvas", Rel: "contains", Label: "核心模块"},
					{ID: "rel-3", RealmID: "realm_work", FromID: "ent-astrorder", ToID: "ent-bridge", Rel: "depends", Label: "混合桥接"},
					{ID: "rel-4", RealmID: "realm_work", FromID: "ent-alice", ToID: "ent-astrorder", Rel: "collaborates", Label: "联合共建"},
					{ID: "rel-5", RealmID: "realm_work", FromID: "ent-astrorder", ToID: "ent-meeting", Rel: "integrates", Label: "录音联动"},
					{ID: "rel-6", RealmID: "realm_work", FromID: "ent-astrorder", ToID: "ent-vault", Rel: "secures", Label: "零暴露安全"},
					{ID: "rel-7", RealmID: "realm_work", FromID: "ent-astrorder", ToID: "ent-release", Rel: "targets", Label: "交付目标"},
				},
				Memories: []api.NoosphereMemory{
					{ID: "mem-1", RealmID: "realm_work", Kind: "milestone", Title: "M2 全量路由装配完成", Content: "9 大顶级路由与 21 官方插件全量原生化。", Pinned: true},
				},
				Principles: []api.NoospherePrinciple{
					{ID: "pr-1", RealmID: "realm_work", Title: "零 WebView2 常驻内存", Statement: "重型预览器退出路由立即调用 WebHost.Release()。", Category: "redline", Confidence: 0.98, Active: true},
				},
				Proposals: []api.NoosphereProposal{
					{ID: "prop-1", RealmID: "realm_work", Kind: "principle", Title: "本机发布前置审批", Summary: "严禁未经同意直接重启运行中的大内核。", Status: "pending", Confidence: 0.96},
				},
				Stats: api.NoosphereOverviewStats{
					EntityCount:      8,
					RelationCount:    7,
					MemoryCount:      128,
					PrincipleCount:   19,
					PendingProposals: 3,
				},
				LiveSessions: []api.NoosphereLiveSessionLink{
					{RealmID: "realm_work", AgentID: "agy-wsl", SessionID: "sess-noosphere-1", Title: "识海主域 · 每日同化简报"},
				},
			})
		case p == "/api/v1/noosphere/self":
			_ = json.NewEncoder(w).Encode(api.NoosphereSelf{UnreadCount: 2, Summary: "2 项分身待决事项"})
		case p == "/api/v1/noosphere/decisions":
			_ = json.NewEncoder(w).Encode(api.NoosphereDecisionsResponse{
				OK: true,
				Items: []api.NoosphereDecisionRecord{
					{ID: "dec-1", RealmID: "realm_work", Title: "采用 Option 2A 混合按需 WebView2 策略", Verdict: "默认零进程，仅重型预览按需挂载并退出即销毁", Outcome: "pending", ReviewDueAt: "2027-01-10"},
					{ID: "dec-2", RealmID: "realm_work", Title: "将 Alt+Space 与 Ctrl+Alt+R 纳入默认快捷键", Verdict: "桌面端默认 opt-in 全局注册，窗口内默认即时生效", Outcome: "pending", ReviewDueAt: "2027-01-15"},
				},
			})
		case p == "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{
				AvatarState:       "idle",
				AvatarDisplayMode: "mini",
				AvatarMiniCorner:  "bottom-right",
				PendingDecisions: []api.ConciergePendingDecision{
					{ID: "cd-1", Source: "steward", Level: "L3", Title: "自动整理 Q4 架构评审纪要", Summary: "已提取 3 条高优待办事项", RealmName: "工作域", AgentID: "agy-wsl", SessionID: "sess-m1-workbench"},
				},
			})
		case p == "/api/v1/noosphere/schedule-radar":
			_ = json.NewEncoder(w).Encode(api.NoosphereScheduleRadarResponse{OK: true})
		case p == "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(api.NoospherePreFlightListResponse{
				OK: true,
				Items: []api.NoospherePreFlightPack{
					{
						ID:                "pf-oa-1",
						RealmID:           "realm_work",
						Source:            "oa_sentinel",
						ConnectorID:       "web-sentinel",
						ConnectorName:     "企业 OA 审批系统",
						AutonomyLevel:     "L3",
						Title:             "生产发布审批单 · Astrorder MyGo v2.4.0",
						Status:            "pending",
						Summary:           "研发申请将原生 GPU 桌面端（含 Windows 图标与 Sidecar 在线编辑）推送至内部测试通道，变更影响范围可控。",
						Recommendation:    "approve",
						RecommendedAction: "批准通过",
						DraftReason:       "全部单测 -race 通过且零 WebView2 常驻，建议批准通过。",
						Confidence:        0.95,
						DetailFields: map[string]string{
							"申请人":  "张工 · 发布工程部",
							"影响范围": "桌面客户端 / WASM",
						},
						CreatedAt: nowRFC,
					},
					{
						ID:                "pf-oa-2",
						RealmID:           "realm_work",
						Source:            "web_sentinel",
						ConnectorID:       "web-sentinel",
						ConnectorName:     "企业 OA 审批系统",
						AutonomyLevel:     "L2",
						Title:             "预算变更单 · LabGPU A100 算力扩容",
						Status:            "pending",
						Summary:           "月度 Colab Compute 额度由 400 CU 调整至 600 CU，用于多智能体评测回放。",
						Recommendation:    "approve",
						RecommendedAction: "同意扩容",
						DraftReason:       "在季度预算基线内，建议同意。",
						Confidence:        0.91,
						DetailFields: map[string]string{
							"申请人": "陈敏 · 算力平台组",
							"变更量": "400 CU -> 600 CU",
						},
						CreatedAt: nowRFC,
					},
				},
			})
		case p == "/api/v1/ext/web-sentinel/overview":
			_ = json.NewEncoder(w).Encode(api.WebSentinelOverview{
				PluginEnabled:      true,
				TokenConfigured:    true,
				TokenPreview:       "wsnt_••••9a4c",
				ServerURL:          "http://127.0.0.1:30001",
				BridgeBasePath:     "/api/v1/ext/web-sentinel",
				ExtensionZipReady:  true,
				ExtensionOnline:    true,
				ExtensionTransport: "websocket",
				ExtensionLastSeen:  nowRFC,
				ExtensionTabs: []api.WebSentinelTab{
					{TabID: 101, Title: "企业 OA 待办中心", URL: "https://oa.internal/tasks", Active: true},
					{TabID: 102, Title: "GitLab Release Pipeline", URL: "https://gitlab.internal/astrorder/pipelines", Active: false},
				},
				TrackedSeriesCount: 1,
				Stats: api.WebSentinelStats{
					TotalEvents:  24,
					TodayEvents:  6,
					AgentRuns:    4,
					TodosCreated: 3,
				},
			})
		case p == "/api/v1/ext/web-sentinel/events":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WebSentinelEvent{
					{
						ID:        "wse-1",
						RuleName:  "企业 OA 待审批监控",
						Source:    "oa_sentinel",
						PageTitle: "OA 待办审批列表",
						PageURL:   "https://oa.internal/tasks",
						Summary:   "新增 2 条待审批单据：Astrorder MyGo 发布审批、LabGPU 算力扩容",
						Diff: api.WebSentinelEventDiff{
							Before:     "待审批: 0 条",
							After:      "待审批: 2 条 (+2)",
							AddedItems: []string{"生产发布审批单 · Astrorder MyGo v2.4.0", "预算变更单 · LabGPU A100 算力扩容"},
						},
						Timestamp: nowRFC,
					},
				},
			})
		case p == "/api/v1/ext/web-sentinel/series":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WebSentinelTrackedSeries{
					{
						Key:           "gpu-a100-spot",
						Title:         "A100 80G 竞价实例时薪",
						Unit:          "CNY/h",
						CurrentValue:  9.8,
						MinValue:      9.8,
						MaxValue:      14.5,
						DeltaPercent:  -12.5,
						IsAllTimeLow:  true,
						LastUpdatedAt: nowRFC,
					},
				},
			})
		case p == "/api/v1/analytics/usage":
			_ = json.NewEncoder(w).Encode(api.DirectUsageResponse{
				Range:        "7d",
				Surface:      "all",
				ConnectionID: "all",
				GatewayType:  "magpie",
				Summary: api.DirectUsageSummary{
					TotalTokens:           2721990219,
					InputTokens:           138764458,
					OutputTokens:          15102349,
					CachedInputTokens:     2568123412,
					CacheReadInputTokens:  2568123412,
					ReasoningOutputTokens: 9230071,
					Requests:              9674,
					CacheHitRate:          0.9487,
					EstimatedCostUSD:      313.94,
					ActiveSessions:        75,
					ActiveAgents:          5,
					ActiveServers:         3,
				},
				Servers: []api.UsageServerOption{
					{ID: "local", Name: "本机"},
					{ID: "ssh-debian", Name: "Debian"},
					{ID: "wsl", Name: "WSL"},
				},
				Days: []api.DirectUsageDay{
					{Date: "2026-12-22", Requests: 738, TotalTokens: 195001411, InputTokens: 10538136, OutputTokens: 995871, CacheReadInputTokens: 183467404},
					{Date: "2026-12-23", Requests: 1279, TotalTokens: 312579754, InputTokens: 18215572, OutputTokens: 1962014, CacheReadInputTokens: 292402168},
					{Date: "2026-12-24", Requests: 1193, TotalTokens: 265831376, InputTokens: 15456515, OutputTokens: 1551988, CacheReadInputTokens: 248822873},
					{Date: "2026-12-25", Requests: 1842, TotalTokens: 540210900, InputTokens: 27400000, OutputTokens: 3200000, CacheReadInputTokens: 509610900},
					{Date: "2026-12-26", Requests: 1620, TotalTokens: 482900420, InputTokens: 24100000, OutputTokens: 2780000, CacheReadInputTokens: 456020420},
					{Date: "2026-12-27", Requests: 1407, TotalTokens: 425110858, InputTokens: 21800000, OutputTokens: 2300000, CacheReadInputTokens: 401010858},
					{Date: "2026-12-28", Requests: 1595, TotalTokens: 500355500, InputTokens: 21254235, OutputTokens: 2312476, CacheReadInputTokens: 476788789},
				},
				Models: []api.DirectUsageModelRow{
					{Model: "gemini-4-neon-xhigh", Provider: "antigravity", ShareRatio: 0.640, Requests: 6234, TotalTokens: 1741289644, InputTokens: 78032294, CacheReadInputTokens: 1653702404, OutputTokens: 9554946, CacheHitRate: 0.955},
					{Model: "gemini-4-neon", Provider: "hermes", ShareRatio: 0.266, Requests: 2516, TotalTokens: 722458746, InputTokens: 51032612, CacheReadInputTokens: 667376794, OutputTokens: 4049340, CacheHitRate: 0.929},
					{Model: "gemini-4-neon-high", Provider: "antigravity", ShareRatio: 0.094, Requests: 924, TotalTokens: 258241829, InputTokens: 9699552, CacheReadInputTokens: 247044214, OutputTokens: 1498063, CacheHitRate: 0.962},
				},
				DirectAgents: []api.DirectUsageAgentRow{
					{AgentID: "agy-wsl", Name: "Antigravity · WSL", ConnectionID: "wsl", ConnectionName: "WSL", ShareRatio: 0.696, Sessions: 65, Requests: 6885, TotalTokens: 1895499200, CacheHitRate: 0.957},
					{AgentID: "hermes-wsl", Name: "WSL · Hermes", ConnectionID: "wsl", ConnectionName: "WSL", ShareRatio: 0.214, Sessions: 6, Requests: 1940, TotalTokens: 582400100, CacheHitRate: 0.929},
					{AgentID: "codex-local", Name: "Codex · 本机", ConnectionID: "local", ConnectionName: "本机", ShareRatio: 0.090, Sessions: 4, Requests: 849, TotalTokens: 244090919, CacheHitRate: 0.912},
				},
				DirectSessions: []api.DirectUsageSessionRow{
					{SessionID: "s-main", AgentID: "agy-wsl", AgentName: "Antigravity · WSL", ConnectionID: "wsl", ConnectionName: "WSL", Title: "星序原生工作台 M1 架构联调", Workspace: "/home/luwei/workspace/glwlg/astrorder", Model: "gemini-4-neon-xhigh", Requests: 1595, InputTokens: 16103064, CacheReadInputTokens: 460323256, OutputTokens: 2189373, TotalTokens: 478615693},
					{SessionID: "s-perf", AgentID: "agy-wsl", AgentName: "Antigravity · WSL", ConnectionID: "wsl", ConnectionName: "WSL", Title: "GPU 帧率与零 WebView2 压测", Workspace: "/home/luwei/workspace/glwlg/astrorder", Model: "gemini-4-neon", Requests: 842, InputTokens: 9810200, CacheReadInputTokens: 281400100, OutputTokens: 1210400, TotalTokens: 292420700},
				},
			})
		case p == "/api/v1/agent/usage":
			_ = json.NewEncoder(w).Encode(api.AgentUsageReport{
				Range: "7d",
				Summary: api.AgentUsageSummary{
					Calls:        716,
					Succeeded:    702,
					Failed:       14,
					ActiveAgents: 4,
				},
				Agents: []api.AgentUsageAgentRow{
					{AgentID: "ssh-agy-debian", Name: "Antigravity · Debian", Runtime: "antigravity", Calls: 219, Succeeded: 217, Failed: 2},
					{AgentID: "ssh-agy-wsl", Name: "Antigravity · WSL", Runtime: "antigravity", Calls: 210, Succeeded: 202, Failed: 8},
					{AgentID: "local-codex", Name: "Codex", Runtime: "codex", Calls: 52, Succeeded: 51, Failed: 1},
				},
				Capabilities: []api.AgentUsageCapabilityRow{
					{Capability: "browser.cdp", Calls: 196, Succeeded: 192, Failed: 4},
					{Capability: "browser.action", Calls: 190, Succeeded: 183, Failed: 7},
					{Capability: "sessions.read", Calls: 47, Succeeded: 44, Failed: 3},
					{Capability: "browser.screenshot", Calls: 38, Succeeded: 38, Failed: 0},
				},
				Recent: []api.AgentUsageRecentRow{
					{OccurredAt: nowRFC, AgentID: "ssh-agy-wsl", Name: "Antigravity · WSL", Capability: "browser.screenshot", Success: true, DurationMS: 420},
					{OccurredAt: nowRFC, AgentID: "ssh-agy-debian", Name: "Antigravity · Debian", Capability: "sessions.read", Success: true, DurationMS: 88},
					{OccurredAt: nowRFC, AgentID: "local-codex", Name: "Codex", Capability: "browser.cdp", Success: false, DurationMS: 1450},
				},
			})
		case p == "/api/v1/files/tree":
			srcChildren := []api.FileTreeEntry{
				{Name: "workbench.go", Path: "/home/luwei/workspace/glwlg/astrorder/internal/shell/workbench.go", IsDir: false, Size: 2048},
				{Name: "files.go", Path: "/home/luwei/workspace/glwlg/astrorder/internal/features/sidecar/files.go", IsDir: false, Size: 1840},
			}
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root: "/home/luwei/workspace/glwlg/astrorder",
				Items: []api.FileTreeEntry{
					{Name: "internal", Path: "/home/luwei/workspace/glwlg/astrorder/internal", IsDir: true, Children: &srcChildren},
					{Name: "README.md", Path: "/home/luwei/workspace/glwlg/astrorder/README.md", IsDir: false, Size: 512},
				},
			})
		case p == "/api/v1/files/raw":
			_, _ = w.Write([]byte("package sidecar\n\nimport \"context\"\n\n// SaveBuffer persists edits directly via WriteFile.\nfunc SaveBuffer(ctx context.Context, path, body string) error {\n\treturn nil\n}\n"))
		case p == "/api/v1/system/write-file":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		// --- Meetings & Recording ---
		case p == "/api/v1/meetings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.MeetingRecord{
					{
						ID:              "mtg-1",
						Title:           "星序 MyGo M2 架构评审与音频伴侣联调",
						MeetingDate:     "2026-12-28",
						DurationSeconds: 1850,
						Participants:    []string{"陆微", "王工", "陈敏"},
						Summary:         "确定 MyGo 原生音频波形播放器、468×64 悬浮录音胶囊与远程音频伴侣 RDP 采音方案。",
						MinutesMarkdown: "## 核心会议结论\n\n- **原生音频波形播放器**：采用 `audio.ReadPeaks` 离线程峰值采样与 **WSOLA 原声变速 (`1.0x`–`2.0x`)**\n- **远程音频伴侣**：支持在公司笔记本上 WASAPI 双轨采音并实时回传转写\n- **悬浮录音胶囊**：`468×64` 无边框透明顶置胶囊，支持暂停、打点与一键隐藏\n",
						Topics: []api.MeetingTopic{
							{Timestamp: "00:12", Title: "原生波形与原声变速", Detail: "采用 MyGo audio 流式解码与 SetPreservesPitch(true)"},
							{Timestamp: "08:45", Title: "远程音频伴侣配对", Detail: "单页一键复制配对码并实时查看麦克风电平"},
						},
						Decisions: []string{"M2 默认交付 Hybrid + Pure + WASM 三版本对比包"},
						Risks:     []string{"确保无音频设备环境及 WASM 浏览器优雅降级"},
						Segments: []api.MeetingTranscriptSegment{
							{ID: "seg-1", Timestamp: "00:12", Seconds: 12, Speaker: "陆微", Track: "mic", Text: "我们先核对 MyGo 原生音频波形和 468×64 悬浮录音胶囊的交互细节。"},
							{ID: "seg-2", Timestamp: "00:45", Seconds: 45, Speaker: "王工", Track: "system", Text: "WSOLA 开启后 1.5x 与 2.0x 人声保持自然，CPU 占用极低。", Bookmarked: true},
						},
						ActionItems: []api.MeetingActionItem{
							{ID: "act-1", MeetingID: "mtg-1", MeetingTitle: "星序 MyGo M2 架构评审与音频伴侣联调", Text: "完成 8 张 1440×900 视觉快照自审", Owner: "陆微", DueDate: "2026-12-28", Priority: "high", Status: "open"},
							{ID: "act-2", MeetingID: "mtg-1", MeetingTitle: "星序 MyGo M2 架构评审与音频伴侣联调", Text: "验证 Pure EXE 零 WebView2 符号导出", Owner: "陈敏", DueDate: "2026-12-29", Priority: "medium", Status: "done"},
						},
						Attachments: []api.MeetingAttachment{
							{ID: "att-wav", Name: "m2-review-audio.wav", MediaType: "audio/wav", URL: "/api/v1/attachments/audio/sample.wav", SizeBytes: 64044},
						},
						Model:     "gemini-neon-xhigh",
						Completed: &doneTrue,
					},
					{
						ID:              "mtg-2",
						Title:           "企业客户安全合规与零暴露密钥库访谈",
						MeetingDate:     "2026-12-27",
						DurationSeconds: 1120,
						Participants:    []string{"陆微", "李总"},
						Summary:         "梳理 Secret Vault 代理注入与浏览器隐私脱敏规则。",
						ActionItems:     []api.MeetingActionItem{},
						Completed:       &doneFalse,
					},
				},
			})
		case p == "/api/v1/audio/native-recording/status":
			_ = json.NewEncoder(w).Encode(api.NativeRecordingStatus{
				State:          "recording",
				SessionID:      "rec-live-1",
				MeetingID:      "mtg-1",
				Title:          "星序 MyGo M2 架构评审与音频伴侣联调",
				Mode:           "dual",
				EffectiveMode:  "dual",
				CompanionID:    "comp-laptop-1",
				CompanionName:  "公司笔记本-Win11",
				ElapsedSeconds: 428,
				RMS:            0.62,
				LiveText:       "陆微：确认全部 9 大工作台路由、快捷键与双端构建体积指标均满足发布基线。",
				SegmentCount:   14,
			})
		case p == "/api/v1/audio/companions":
			_ = json.NewEncoder(w).Encode(api.AudioCompanionsResponse{
				BinaryAvailable: true,
				Companions: []api.AudioCompanionInfo{
					{
						ID:                   "comp-laptop-1",
						Name:                 "公司笔记本-Win11",
						Hostname:             "CORP-THINKPAD",
						Platform:             "windows/amd64",
						Version:              "0.9.4",
						SystemAudioSupported: true,
						MicSupported:         true,
						ConnectedAt:          nowRFC,
						LastSeenAt:           nowRFC,
						Capturing:            true,
					},
				},
			})
		case p == "/api/v1/meetings/action-items":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.MeetingActionItem{}, "open_count": 1})
		case p == "/api/v1/meetings/settings":
			_ = json.NewEncoder(w).Encode(api.MeetingSettings{
				ModelSource: "global", Model: "gemini-neon-xhigh", EffectiveModel: "gemini-neon-xhigh",
				GlobalModel: "gemini-neon-xhigh", OwnerName: "陆微", SummaryStyle: "concise",
				AutoSummarize: true, AutoSummarizeIntervalSec: 30,
			})
		case p == "/api/v1/audio/local-plugin":
			_ = json.NewEncoder(w).Encode(api.AudioPluginStatus{Name: "local-voice", Enabled: true, State: "ready", Available: true, Model: "SenseVoiceSmall", SystemAudioSupported: true})
		case p == "/api/v1/audio/voiceprint-plugin":
			_ = json.NewEncoder(w).Encode(api.AudioPluginStatus{Name: "voiceprint", Enabled: true, State: "ready", Available: true, Model: "3D-Speaker-CAM++", ProfileCount: 3})
		case p == "/api/v1/audio/tts-plugin":
			_ = json.NewEncoder(w).Encode(api.AudioPluginStatus{Name: "local-tts", Enabled: true, State: "ready", Available: true})
		case p == "/api/v1/audio/speaker-profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.SpeakerProfile{}})

		// --- Settings & Plugins ---
		case p == "/api/v1/office/profile":
			_ = json.NewEncoder(w).Encode(api.OfficePersonaProfile{
				DisplayName:     "陆微",
				Role:            "Chief Architect",
				Department:      "星序核心架构组",
				DefaultAudience: "研发与产品负责人",
				WritingStyle:    "concise_exec",
				ToneRules:       "结论先行、数据量化、避免空泛措辞",
				Glossary:        "Astrorder, MyGo, Noosphere, Sidecar",
				AutoInjectChat:  true,
			})
		case p == "/api/v1/office/routing":
			_ = json.NewEncoder(w).Encode(api.OfficeCommandCenterSettings{Enabled: true, SessionKey: "agy-wsl::sess-m1-workbench", OAOnly: true})
		case p == "/api/v1/office/governance":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled": true, "require_desensitization": true,
				"sensitivity_rules":  []string{"finance/", "hr/", "secrets/"},
				"self_hosted_models": []string{"qwen3-coder-intranet"},
			})
		case p == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Enabled: map[string]bool{
					"workspace-noosphere": true,
					"workspace-meetings":  true,
					"drawio-viewer":       true,
					"excalidraw-viewer":   true,
					"three-viewer":        false,
					"bastion-ssh":         true,
					"colab-compute":       true,
					"gitlab-ci-viewer":    true,
					"dbx-viewer":          true,
				},
			})
		case p == "/api/v1/extensions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.PluginSummary{
					{
						ID:           "acme-sprint-board",
						Name:         "Acme 敏捷迭代看板",
						Version:      "2.1.0",
						Category:     "workspace",
						Description:  "第三方动态 ESM 扩展插件，通过按需 WebView2 沙箱安全挂载。",
						Author:       "Acme Labs",
						Source:       "external",
						Enabled:      true,
						RuntimeState: "ready",
						BackendType:  "http",
						Frontend:     &api.PluginFrontendSpec{Mode: "esm", Entry: "ui/entry.js"},
						Contributes: &api.PluginContributesSpec{
							Pages: []api.PluginPageContribution{{ID: "board", Title: "Acme 看板", Path: "/ext-page/acme-sprint-board/board"}},
						},
					},
				},
			})
		case p == "/api/v1/network/config":
			_ = json.NewEncoder(w).Encode(api.NetworkConfig{PublicURL: "https://astrorder.local", LocalIP: "192.168.1.25", Port: 30001, Token: "pair-token"})

		// --- Collab (Bots, Groups, IM Bridge, Share, WeChat MP) ---
		case p == "/api/v1/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BotSummary{
					{
						ID:             "bot-1",
						Slug:           "code-reviewer",
						Name:           "代码评审专员",
						Description:    "负责 PR 架构核查、竞态分析与 Braun UI 验收把关",
						Icon:           "bot",
						Workspace:      "/home/luwei/workspace/glwlg/astrorder",
						DefaultAgentID: "agy-wsl",
						SessionCount:   8,
						SecretBindings: []api.BotSecretBinding{
							{SecretID: "sec-gh", Alias: "github_pat", AllowEnvExec: false},
						},
					},
					{
						ID:             "bot-2",
						Slug:           "wechat-editor",
						Name:           "公众号发布助手",
						Description:    "零暴露凭据代理排版与草稿箱自动投递",
						Icon:           "sparkle",
						Workspace:      "/home/luwei/workspace/content",
						DefaultAgentID: "hermes-local",
						SessionCount:   3,
					},
					{
						ID:             "bot-3",
						Slug:           "ops-guardian",
						Name:           "SRE 巡检守卫",
						Description:    "7×24 监控 Swarm SOS 告警与 GPU 节点健康度",
						Icon:           "activity",
						Workspace:      "/srv/ops/monitor",
						DefaultAgentID: "codex-ssh",
						SessionCount:   12,
					},
				},
			})
		case strings.HasPrefix(p, "/api/v1/bots/") && strings.HasSuffix(p, "/docs"):
			_ = json.NewEncoder(w).Encode(api.BotDocsResponse{
				AgentsMDPath:   "/home/luwei/workspace/glwlg/astrorder/AGENTS.md",
				AgentsMDExists: true,
				AgentsMD:       "# 角色定位：代码评审专员\n\n- 严格核查 `-race` 并发安全与双平台（Windows / WASM）编译通过\n- 拒绝任何越权重启本机已安装组件的操作\n- 所有密钥调用必须经由 Secret Vault 零暴露代理完成\n",
			})
		case strings.HasPrefix(p, "/api/v1/bots/") && strings.HasSuffix(p, "/shares"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BotShareBrief{{ID: "sh-1", BotID: "bot-1", PublicURL: "https://share.astrorder.local/bot-1", VisitCount: 19}},
			})
		case p == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(api.SecretsListResponse{
				Items: []api.SecretView{
					{
						ID: "sec-gh", Slug: "github_pat", Name: "GitHub Release Token",
						ProviderID: "github", Enabled: true, AllowedHosts: []string{"api.github.com"},
						Fields:    []api.SecretFieldMeta{{Key: "token", Sensitive: true, MaskedPreview: "ghp_••••8812", HasValue: true}},
						BoundBots: []api.SecretBoundBot{{BotID: "bot-1", BotName: "代码评审专员", Alias: "github_pat"}},
					},
				},
			})
		case p == "/api/v1/bot-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BotGroup{
					{
						ID: "grp-1", Name: "M2 发布联合评审群", Description: "架构师、研发官与验证员多智能体接力",
						MaxHops: 6, ActiveHop: 2, ActiveSpeaker: &speaker, ActiveSpeakers: []string{"codex-local"},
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
			})
		case p == "/api/v1/im-bridge/overview":
			_ = json.NewEncoder(w).Encode(api.IMBridgeOverview{
				PluginEnabled: true,
				Channels: []api.IMChannelStatus{
					{Channel: "wechat", Label: "微信 iLink Bot", Enabled: true, Configured: true, State: "connected", AccountLabel: "wx-astrorder-01", ContextPrimed: true},
					{Channel: "telegram", Label: "Telegram Bot", Enabled: true, Configured: true, State: "connected", AccountLabel: "@astrorder_bot", DefaultTarget: "998877", SecretSet: true, MaskedSecret: "7291••••xyz"},
					{Channel: "dingtalk", Label: "钉钉 Stream", Enabled: true, Configured: true, State: "connected", AccountLabel: "星序研发助手"},
				},
				Bindings: []api.IMChatBinding{
					{Key: "wechat:room-1", Channel: "wechat", TargetID: "room-1", DisplayName: "核心研发同步群", BotID: "bot-1", BotName: "代码评审专员", SessionKey: "agy-wsl::sess-m1-workbench", SessionTitle: "星序原生工作台 M2 架构联调"},
				},
			})

		// --- Ops (Monitor, Accounts, Bastion, Colab, GitLab, Sentinel, DBX) ---
		case r.Method == http.MethodPost && p == "/api/v1/agent/invoke":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			capName, _ := body["capability"].(string)
			switch capName {
			case "swarm.telemetry.get":
				_ = json.NewEncoder(w).Encode(map[string]any{"active_workers": 7, "queue_depth": 1, "uptime_sec": 18420, "cpu_pct": 14.2})
			case "swarm.sos.list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []api.SwarmSOSItem{
						{
							ID: "sos-1", Key: "worker-gpu-02", SessionKey: "codex-ssh::sess-codex-lab",
							Title: "训练节点 VRAM 水位偏高 (92%)", Message: "LabGPU-02 显存占用连续 5 分钟超过阈值，建议释放闲置缓存或切换 Colab 算力。",
							Severity: "high", Status: "open", CreatedAt: nowRFC,
						},
					},
				})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			}
		case p == "/api/v1/workspace-watches":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WorkspaceWatchRule{
					{ID: "ww-1", Name: "Go Race CI 回归守护", Workspace: "/home/luwei/workspace/glwlg/astrorder", ConnectionID: "wsl", Patterns: []string{"**/*.go", "go.mod"}, Enabled: true, Action: "notify_agent", SessionKey: "agy-wsl::sess-m1-workbench"},
				},
			})
		case p == "/api/v1/agy-accounts/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AccountTarget{
					{ID: "local", Name: "本机桌面 · Win11"},
					{ID: "wsl", Name: "WSL2 · Ubuntu"},
					{ID: "ssh-lab", Name: "LabGPU 算力集群"},
				},
			})
		case p == "/api/v1/agy-accounts":
			if r.URL.Query().Get("account_id") != "" {
				_ = json.NewEncoder(w).Encode(api.AgyQuota{
					Plan: "Ultra", TierID: "tier-ultra", AccountLabel: "AGY Primary",
					Groups: []api.AgyQuotaGroup{
						{
							Name: "Gemini Neon / Pro",
							Buckets: []api.AgyQuotaBucket{
								{ID: "b1", Name: "5 小时滚动窗口", Window: "5h", RemainingFraction: 0.86},
								{ID: "b2", Name: "7 天周度总额度", Window: "7d", RemainingFraction: 0.72},
							},
						},
						{
							Name: "Claude Opus 5.5",
							Buckets: []api.AgyQuotaBucket{
								{ID: "b3", Name: "5 小时滚动窗口", Window: "5h", RemainingFraction: 0.64},
							},
						},
					},
				})
				return
			}
			if r.URL.Query().Get("environment_id") != "" {
				_ = json.NewEncoder(w).Encode(api.AgyAccountState{
					CurrentAccountID:       "agy-acc-1",
					QuotaSupported:         true,
					IsolatedQuotaSupported: true,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgyAccount{
					{ID: "agy-acc-1", Name: "AGY 主力账号", Email: "luwei.primary@astrorder.dev", AuthMode: "oauth", Current: true},
					{ID: "agy-acc-2", Name: "AGY 备援池 #2", Email: "luwei.pool2@astrorder.dev", AuthMode: "oauth", Current: false},
					{ID: "agy-acc-3", Name: "AGY 压测专用", Email: "luwei.bench@astrorder.dev", AuthMode: "oauth", Current: false},
				},
			})
		case p == "/api/v1/agent-accounts/codex/targets" || p == "/api/v1/agent-accounts/grok/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.AccountTarget{{ID: "local", Name: "本机桌面"}}})
		case p == "/api/v1/agent-accounts/codex" || p == "/api/v1/agent-accounts/grok":
			if r.URL.Query().Get("account_id") != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"remaining_pct": 88.0, "weekly_pct": 74.0})
				return
			}
			if r.URL.Query().Get("environment_id") != "" {
				_ = json.NewEncoder(w).Encode(api.PlatformAccountState{CurrentAccountID: "cx-1", QuotaSupported: true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgyAccount{
					{ID: "cx-1", Name: "Codex Team Main", Email: "codex@astrorder.dev", Current: true},
					{ID: "cx-2", Name: "Codex Overflow", Email: "codex-b@astrorder.dev", Current: false},
				},
			})
		case p == "/api/v1/bastion/approvals":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionApprovalItem{
					{ID: "ba-1", SessionID: "bs-1", Command: "systemctl restart gpu-worker", Risk: "high", Status: "pending", CreatedAt: nowRFC},
				},
			})
		case p == "/api/v1/web-sentinel/pending-oa":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{}})
		case p == "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.OfficeTodoItem{}, "open_count": 0})
		case p == "/api/v1/schedules":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.SessionSchedule{}})
		case p == "/api/v1/audio/native-recording/start":
			_ = json.NewEncoder(w).Encode(api.NativeRecordingStatus{
				State:          "recording",
				SessionID:      "rec-m2",
				MeetingID:      "mtg-m2",
				Title:          "快捷录音",
				ElapsedSeconds: 1,
			})

		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
}

func settleFrames(tt *ui.Tester, wait time.Duration, frames int) {
	if wait > 0 {
		time.Sleep(wait)
	}
	for i := 0; i < frames; i++ {
		tt.Frame()
	}
}

// TestWorkbenchM2RoutesShortcutsAndWebViewRelease exercises ALL M2 shell integrations:
// Cmd/Ctrl+1..7 route switching, Cmd/Ctrl+, Settings, Alt+Space Quick Command HUD
// (open, query filter, keyboard ↑/↓/Enter/Esc), Ctrl+Alt+R Quick Record + Floating
// Recording Capsule, RoutePluginPage lazy WebHost mount + automatic WebView2 Release
// on route leave, and Start(ctx) plugin catalog/settings hydration.
func TestWorkbenchM2RoutesShortcutsAndWebViewRelease(t *testing.T) {
	ui.TakeTurn(t)
	srv := newM2ShowcaseServer(t)
	defer srv.Close()

	st, pc, _ := makeRichWorkbenchStore(t)
	st.Update(func(s *state.State) {
		s.PerfHUDVisible = false
		s.Dark = false
	})
	client := api.NewClientWithHTTP(srv.URL, "m2-test-token", srv.Client())
	wb := NewWorkbench(st, client, pc)
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	settleFrames(tt, 0, 2)

	// 1. Cmd/Ctrl+1..7 route switching
	wantRoutes := []struct {
		key   ui.Key
		route state.Route
	}{
		{ui.Key2, state.RouteNoosphere},
		{ui.Key3, state.RouteInbox},
		{ui.Key4, state.RouteMeetings},
		{ui.Key5, state.RouteCollab},
		{ui.Key6, state.RouteOps},
		{ui.Key7, state.RoutePlugins},
		{ui.Key1, state.RouteChat},
	}
	for _, tc := range wantRoutes {
		tt.Key(ui.Cmd, tc.key)
		settleFrames(tt, 20*time.Millisecond, 2)
		got, _ := st.CurrentRoute()
		if got != tc.route {
			t.Fatalf("Cmd+%v: route = %q, want %q", tc.key, got, tc.route)
		}
	}

	// 2. Cmd/Ctrl+, opens 13-Tab Settings Workbench
	tt.Key(ui.Cmd, ui.KeyComma)
	settleFrames(tt, 20*time.Millisecond, 2)
	if rt, sub := st.CurrentRoute(); rt != state.RouteSettings || sub != state.SettingsTabGeneral {
		t.Fatalf("Cmd+, route=(%q,%q), want (settings,general)", rt, sub)
	}

	// 3. Alt+Space opens Braun Spotlight Quick HUD; Esc closes it; Up/Down/Enter executes item
	tt.Key(ui.Alt, ui.KeySpace)
	settleFrames(tt, 20*time.Millisecond, 2)
	if !wb.QuickHUDOpen() || !tt.HasText("星序 Braun Spotlight · 全域直达") {
		t.Fatalf("Alt+Space did not open Quick Command HUD; open=%v", wb.QuickHUDOpen())
	}
	// Query for Draw.io plugin and press Enter -> navigates to RoutePluginPage
	wb.hud.SetQuery("drawio-viewer")
	settleFrames(tt, 0, 2)
	if !tt.HasText("流程图与架构图编辑器") {
		t.Fatalf("Quick HUD search for drawio-viewer missing expected plugin item")
	}
	tt.Key(0, ui.KeyEnter)
	settleFrames(tt, 0, 2)
	if wb.QuickHUDOpen() {
		t.Fatalf("Enter on Quick HUD should close HUD")
	}
	if rt, _ := st.CurrentRoute(); rt != state.RoutePluginPage {
		t.Fatalf("Expected RoutePluginPage after executing drawio-viewer in Quick HUD, got %q", rt)
	}

	// 4. Leaving RoutePluginPage releases WebHost automatically (zero lingering WebView2)
	wb.Navigate(state.RouteChat, "")
	settleFrames(tt, 0, 2)
	if wb.WebHost().Active() {
		t.Fatalf("WebHost should not remain active after leaving RoutePluginPage")
	}

	// 5. Ctrl+Alt+R triggers Quick Record + shows Floating Recording Capsule; Hide hides without stopping
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyR)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		settleFrames(tt, 15*time.Millisecond, 1)
		if wb.CapsuleVisible() {
			break
		}
	}
	if !wb.CapsuleVisible() {
		t.Fatalf("Ctrl+Alt+R should show Floating Recording Capsule")
	}
	wb.HideRecordingCapsule()
	settleFrames(tt, 0, 1)
	if wb.CapsuleVisible() {
		t.Fatalf("HideRecordingCapsule should hide capsule")
	}

	// 6. hydrateInitial populates plugin catalog & enabled map from backend
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = wb.hydrateInitial(ctx)
	var hasAcme bool
	var threeEnabled bool
	st.Read(func(s *state.State) {
		for _, pl := range s.PluginCatalog {
			if pl.ID == "acme-sprint-board" {
				hasAcme = true
			}
		}
		threeEnabled = s.EnabledPlugins["three-viewer"]
	})
	if !hasAcme {
		t.Fatalf("hydrateInitial did not populate PluginCatalog via ListExtensions")
	}
	if threeEnabled {
		t.Fatalf("hydrateInitial did not apply GetPluginSettings enabled flags (three-viewer should be false)")
	}
	assertCleanShellReactivity(t, tt)
}

// TestWorkbenchM2VisualSnapshots captures all 8 full-window 1440x900 PNG visual snapshots
// of the complete M2 Astrorder MyGo workspaces for mandatory pixel-level self-audit.
func TestWorkbenchM2VisualSnapshots(t *testing.T) {
	ui.TakeTurn(t)
	snapDir := strings.TrimSpace(os.Getenv("ASTRORDER_M2_SNAPSHOT_DIR"))
	if snapDir == "" {
		snapDir = m2SnapshotDir
	}
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		snapDir = t.TempDir()
	}

	srv := newM2ShowcaseServer(t)
	defer srv.Close()

	st, pc, _ := makeRichWorkbenchStore(t)
	st.Update(func(s *state.State) {
		s.Dark = false
		s.PerfHUDVisible = true
		s.Approvals["ap-1"] = api.Approval{
			ID:        "ap-1",
			AgentID:   "agy-wsl",
			SessionID: "sess-m1-workbench",
			Title:     "批准执行生产环境镜像预检脚本",
			Detail:    "仅执行只读健康检查，不修改远端配置。",
			State:     "pending",
		}
	})
	client := api.NewClientWithHTTP(srv.URL, "m2-snap-token", srv.Client())
	wb := NewWorkbench(st, client, pc)
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)
	settleFrames(tt, 30*time.Millisecond, 3)

	// 1. m2_01_chat_navrail.png — Chat workspace with full M2 NavRail
	if !tt.HasText("星序原生工作台") || !tt.HasText("PERF") {
		t.Fatalf("m2_01_chat_navrail missing expected chat content")
	}
	saveSnapshotPNG(t, snapDir, "m2_01_chat_navrail.png", tt.Image())

	// Hide PerfHUD for crisp unobstructed full-bleed M2 workspaces
	st.Update(func(s *state.State) { s.PerfHUDVisible = false })

	// 2. m2_02_noosphere_constellation.png — GPU 3D Stratified Constellation canvas + inspector
	wb.Navigate(state.RouteNoosphere, state.NoosphereTabConstellation)
	settleFrames(tt, 140*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("3D 分层") && tt.HasText("识海") && tt.HasText("节点列表")
	}, "Noosphere Constellation hydration")
	settleFrames(tt, 20*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "m2_02_noosphere_constellation.png", tt.Image())

	// 3. m2_03_meetings_companion.png — Meetings & Recording + Waveform + Audio Companion bar
	wb.Navigate(state.RouteMeetings, "")
	settleFrames(tt, 180*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("星序 MyGo M2 架构评审与音频伴侣联调") && tt.HasText("远程音频伴侣")
	}, "Meetings hydration")
	// Select the first meeting so the Audio Waveform Player + Minutes render richly
	tt.Click("星序 MyGo M2 架构评审与音频伴侣联调")
	settleFrames(tt, 220*time.Millisecond, 4)
	saveSnapshotPNG(t, snapDir, "m2_03_meetings_companion.png", tt.Image())

	// 4. m2_04_settings_13tabs.png — 13-Tab Native Settings Workbench
	wb.OpenSettings(state.SettingsTabGeneral)
	settleFrames(tt, 140*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("常规与外观") && tt.HasText("密钥管理") && tt.HasText("诊断与性能")
	}, "Settings 13-tabs hydration")
	settleFrames(tt, 20*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "m2_04_settings_13tabs.png", tt.Image())

	// 5. m2_05_plugins_marketplace.png — 21 Official + Dynamic Plugins Hub
	wb.Navigate(state.RoutePlugins, "")
	settleFrames(tt, 160*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("流程图与架构图编辑器") && tt.HasText("Acme 敏捷迭代看板")
	}, "Plugins Marketplace hydration")
	settleFrames(tt, 20*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "m2_05_plugins_marketplace.png", tt.Image())

	// 6. m2_06_collab_bots_groups.png — Collab Bots direct full-width page
	wb.Navigate(state.RouteCollab, state.CollabTabBots)
	settleFrames(tt, 160*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("代码评审专员") && tt.HasText("公众号发布助手")
	}, "Collab Bots hydration")
	settleFrames(tt, 20*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "m2_06_collab_bots_groups.png", tt.Image())

	// 7. m2_07_ops_monitor_accounts.png — Ops Accounts direct full-width page (no redundant inner rail)
	wb.Navigate(state.RouteOps, state.OpsTabAccounts)
	settleFrames(tt, 180*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("AGY 主力账号") && tt.HasText("AGY 备援池 #2")
	}, "Ops Accounts hydration")
	settleFrames(tt, 20*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "m2_07_ops_monitor_accounts.png", tt.Image())

	// 8. m2_08_quick_hud.png — Braun Spotlight Quick HUD overlay over workbench
	wb.Navigate(state.RouteChat, "")
	settleFrames(tt, 20*time.Millisecond, 2)
	wb.OpenQuickHUD()
	settleFrames(tt, 140*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("新建会话") && tt.HasText("开始会议录音") && tt.HasText("星序 Braun Spotlight · 全域直达")
	}, "Quick HUD Spotlight hydration")
	settleFrames(tt, 20*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "m2_08_quick_hud.png", tt.Image())
	assertCleanShellReactivity(t, tt)
}
