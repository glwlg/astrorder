package noosphere_test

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
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/noosphere"
	"astrorder.dev/mygo/internal/features/sidebar"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const auditSnapDir = "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"

func saveAuditSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ASTRORDER_AUDIT_SNAP_DIR")
	if dir == "" {
		dir = auditSnapDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		dir = t.TempDir()
	}
	outPath := filepath.Join(dir, name)
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode %s: %v", outPath, err)
	}
	t.Logf("wrote snapshot: %s", outPath)
}

func newRichAuditServer() *httptest.Server {
	ov := api.NoosphereOverview{
		OK:          true,
		GeneratedAt: "2026-12-28T16:40:00+08:00",
		Identity: api.NoosphereIdentity{
			Name:       "陆微 · 数字分身",
			OwnerName:  "陆微",
			Role:       "研发负责人 & 架构决策者",
			Tagline:    "先验证再扩面，用真实数据与高信噪比原则驱动每一次交付。",
			Bio:        "统筹 Astrorder 桌面内核、Noosphere 认知中枢与多智能体协同平台。",
			VoiceStyle: "克制精准 · 工程优先",
			CoreValues: []string{"真实端到端验证", "最小改动半径", "长期主义复利", "零隐性降级"},
		},
		Realms: []api.NoosphereRealm{
			{ID: "work", Slug: "work", Name: "工作域", Accent: "#3B82F6", Description: "研发工程、产品架构、团队协同与线上交付"},
			{ID: "life", Slug: "life", Name: "生活域", Accent: "#10B981", Description: "家庭日程、健康节律与个人阅读沉淀"},
			{ID: "invest", Slug: "invest", Name: "个人投资域", Accent: "#F59E0B", Description: "资产配置、风控底线与长期复盘"},
		},
		Entities: []api.NoosphereEntity{
			{ID: "self", RealmID: "work", Kind: "person", Name: "我", IsSelf: true, Importance: 5},
			{ID: "e-1", RealmID: "work", Kind: "project", Name: "Astrorder MyGo", Importance: 5, Summary: "全平台原生桌面客户端"},
			{ID: "e-2", RealmID: "work", Kind: "system", Name: "Noosphere 识海", Importance: 5, Summary: "个人认知图谱与预审中枢"},
			{ID: "e-3", RealmID: "work", Kind: "person", Name: "张工 · 内核架构", Importance: 4},
			{ID: "e-4", RealmID: "life", Kind: "habit", Name: "每周 3 次长跑", Importance: 4},
			{ID: "e-5", RealmID: "invest", Kind: "asset", Name: "核心权益组合", Importance: 4},
		},
		Relations: []api.NoosphereRelation{
			{ID: "r-1", RealmID: "work", FromID: "self", ToID: "e-1", Rel: "lead", Label: "主导架构"},
			{ID: "r-2", RealmID: "work", FromID: "e-1", ToID: "e-2", Rel: "integrates", Label: "内置中枢"},
			{ID: "r-3", RealmID: "work", FromID: "self", ToID: "e-3", Rel: "collab", Label: "核心协作"},
		},
		Principles: []api.NoospherePrinciple{
			{
				ID:         "pr-1",
				RealmID:    "work",
				Category:   "redline",
				Title:      "严禁未经确认直接重启或覆盖本机已安装组件",
				Statement:  "任何涉及本机发布、大内核重启或覆盖安装目录的操作，必须先完成工作区编译与单测并由本人明确确认后执行。",
				Rationale:  "避免中断进行中的会议录音、长连接与多智能体实时任务。",
				Confidence: 0.98,
				Active:     true,
			},
			{
				ID:         "pr-2",
				RealmID:    "work",
				Category:   "heuristic",
				Title:      "关键路径必须先通过 -race 与双平台编译校验",
				Statement:  "核心状态机、网络客户端和 UI 渲染层在交付前必须同时满足竞态检测与 Windows/WASM 构建绿灯。",
				Rationale:  "历史经验表明竞态问题在打包后排查成本高出 10 倍。",
				Confidence: 0.94,
				Active:     true,
			},
			{
				ID:         "pr-3",
				RealmID:    "work",
				Category:   "voice",
				Title:      "评审汇报以结论先行、证据链完整为标准",
				Statement:  "面向团队与合作方沟通时，先给结论和风险边界，再附实测截图与关键指标。",
				Confidence: 0.89,
				Active:     true,
			},
			{
				ID:         "pr-4",
				RealmID:    "invest",
				Category:   "boundary",
				Title:      "单一标的仓位严守风险上限",
				Statement:  "未完成基本面二次复核前，不因短期波动突破预设仓位红线。",
				Confidence: 0.92,
				Active:     true,
			},
		},
		Memories: []api.NoosphereMemory{
			{
				ID:         "mem-1",
				RealmID:    "work",
				Kind:       "milestone",
				Title:      "分层脉络 3D 拓扑画布完成 87 节点实测验收",
				Content:    "基于纯 GPU 绘制的四层透明玻璃圆盘与矿物珠节点在 1440×900 浅/深色下零标签重叠，60fps 流畅旋转缩放。",
				OccurredAt: "2026-12-28T15:20:00+08:00",
				Pinned:     true,
				Tags:       []string{"MyGo", "Noosphere", "3D图谱"},
			},
			{
				ID:            "mem-2",
				RealmID:       "work",
				Kind:          "decision",
				Title:         "全面对齐原始 WebView UI 信息层级与 Braun ET66 工艺",
				Content:       "所有工作台页面均以原始 frontend/src TSX 为唯一 Ground Truth，补齐 Skeuo 图标、语境状态色条与快捷操作。",
				OccurredAt:    "2026-12-27T11:30:00+08:00",
				ScheduledDate: "2026-12-29",
				Tags:          []string{"Braun", "视觉验收"},
			},
			{
				ID:         "mem-3",
				RealmID:    "work",
				Kind:       "commitment",
				Title:      "本周五前向架构组同步 MyGo 性能压测数据",
				Content:    "汇总冷启动耗时、内存占用与高频流式输出帧率报告。",
				OccurredAt: "2026-11-22T18:00:00+08:00",
				Tags:       []string{"性能", "承诺"},
			},
		},
		Proposals: []api.NoosphereProposal{
			{
				ID:         "prop-1",
				RealmID:    "work",
				Kind:       "principle_reinforce",
				Status:     "pending",
				Title:      "将「视觉变更必检 1440×900 截图」固化为发布准则",
				Summary:    "过去 3 轮 UI 走查中，截图像素巡检提前拦截了 4 处溢出与遮挡问题，建议提升为正式工作域准则。",
				Confidence: 0.93,
				CreatedAt:  "2026-12-28T16:10:00+08:00",
			},
			{
				ID:         "prop-2",
				RealmID:    "work",
				Kind:       "new_relation",
				Status:     "pending",
				Title:      "建立关联：Astrorder MyGo → 网页哨兵 OA 预审流",
				Summary:    "检测到最近 5 次会话频繁同时讨论 MyGo 预审卡片与 OA 审批表单同步。",
				Confidence: 0.87,
				CreatedAt:  "2026-12-28T14:45:00+08:00",
			},
		},
		LiveSessions: []api.NoosphereLiveSessionLink{
			{AgentID: "ag-agy", SessionID: "s-noo-1", Title: "识海工作台 1:1 视觉走查与打磨", RealmID: "work"},
			{AgentID: "ag-codex", SessionID: "s-noo-2", Title: "会议伴侣实时音频链路排障", RealmID: "work"},
		},
		Stats: api.NoosphereOverviewStats{
			RealmCount:            3,
			EntityCount:           87,
			RelationCount:         124,
			MemoryCount:           42,
			PrincipleCount:        11,
			PendingProposals:      2,
			PendingPreFlightCount: 1,
			UnreadSelfMessages:    2,
			SyncScore:             0.93,
		},
	}

	radar := api.NoosphereScheduleRadarResponse{
		OK:   true,
		Days: 7,
		Items: []api.NoosphereScheduleHint{
			{Source: "meeting_action", RealmID: "work", RealmName: "工作域", Title: "Astrorder MyGo M2 视觉总验收评审", DateLabel: "明天 10:00", TimeRange: "10:00-11:00", Priority: "high"},
			{Source: "realm_memory", RealmID: "life", RealmName: "生活域", Title: "年度体检复查与家庭晚餐", DateLabel: "12-30", TimeRange: "18:30-20:30", Priority: "medium"},
		},
	}

	knowledge := []api.NoosphereKnowledgeItem{
		{
			ID:         "kn-1",
			RealmID:    "work",
			ProjectKey: "astrorder-mygo",
			Kind:       "sop",
			Title:      "MyGo 全量回归与跨平台编译验收 SOP",
			Summary:    "依次执行 go vet、go test -race、GOOS=windows 编译与 1440×900 视觉快照巡检，零警告后方可询问发布。",
			Status:     "active",
			VerifiedAt: "2026-12-28T10:00:00+08:00",
		},
		{
			ID:         "kn-2",
			RealmID:    "work",
			ProjectKey: "astrorder-mygo",
			Kind:       "pattern",
			Title:      "MyGo 动态条件按钮 Key 稳定性模式",
			Summary:    "条件渲染 Hover 操作按钮时，固定按钮必须通过 c.Key(...) 显式绑定身份并保持在视觉锚定侧，避免点击帧位移。",
			Status:     "active",
			VerifiedAt: "2026-12-28T17:10:00+08:00",
		},
	}

	mounts := []api.NoosphereToolMount{
		{
			ID:            "mnt-1",
			RealmID:       "work",
			ConnectorID:   "oa-approval",
			ConnectorName: "企业 OA 审批哨兵",
			ResourceName:  "采购与生产变更审批单",
			Enabled:       true,
			Autonomy:      "L3",
			UpdatedAt:     "2026-12-28T12:00:00+08:00",
		},
		{
			ID:            "mnt-2",
			RealmID:       "work",
			ConnectorID:   "mail-triage",
			ConnectorName: "企业邮件智能分拣",
			ResourceName:  "外部合作与账单通知",
			Enabled:       true,
			Autonomy:      "L2",
			UpdatedAt:     "2026-12-27T19:30:00+08:00",
		},
	}

	selfState := api.NoosphereSelf{
		OK:          true,
		Generation:  8,
		Revision:    186,
		Summary:     "过去 24 小时共扫描 14 个研发会话与 2 场会议纪要，识别出 2 项高优先级红线预审与 2 条即将到期的跨团队承诺。",
		Model:       "gemini-2.5-pro",
		Paused:      false,
		UnreadCount: 2,
		RealmIDs:    []string{"work", "life"},
		Sources:     map[string]string{"work": "工作域", "life": "生活域", "invest": "个人投资域"},
		Reflection: &api.NoosphereSelfReflection{
			Understanding: "你近期把最高注意力集中在原生桌面端 1:1 工艺闭环，同时保持了严格的本机零静默发布底线。",
			Question:      "明天架构评审前，是否希望我提前基于最近 3 次性能数据生成一份 2 分钟版战前简报？",
			Model:         "gemini-2.5-pro",
		},
		Facts: []api.NoosphereSelfFact{
			{Source: "个人画像", Text: "先验证再扩面，用真实数据与高信噪比原则驱动每一次交付。"},
			{Source: "工作域目标", Text: "完成原生桌面端全量视觉走查", RealmID: "work", GoalRef: "goal-ui-audit"},
		},
		Books: []api.NoosphereSelfBook{
			{ID: "bk-1", TopicID: "tp-2", Title: "MyGo 分层画布标签避让算法笔记", Status: "已归档", CreatedAt: 1766905200, SHA256: "8f3c2d9a1b4e5f6a7c8d9e0f1a2b3c4d", Kept: true},
			{ID: "bk-2", Title: "DPI 缩放比例试算公式", Status: "试算通过", CreatedAt: 1766898000, SHA256: "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d", Kept: false},
		},
		AvailableAgents: []api.NoosphereSelfAgentOption{
			{ID: "ag-codex", Name: "Codex", Kind: "codex", ConnectionID: "local", MaskedGateway: true},
			{ID: "ag-agy", Name: "Antigravity", Kind: "antigravity", ConnectionID: "local"},
		},
		ChannelTags: &api.NoosphereSelfChannelTags{
			AgentMasked:      map[string]bool{"ag-codex": true},
			SelfHostedModels: []string{"local/qwen-max"},
		},
		Activity: &api.NoosphereSelfActivity{
			Enabled:             true,
			AgentID:             "ag-codex",
			AgentKind:           "codex",
			AgentName:           "Codex",
			AgentModel:          "gpt-5.4",
			ApprovalMode:        "auto",
			NativeSessionActive: true,
			DailyLimit:          60,
			Used:                12,
			Moods:               4,
			DailyTokenBudget:    100_000_000,
			TokensUsed:          8_450_000,
			LastRun:             1766905200,
			Trigger:             "自主复看",
			Status:              "已整理 2 条待聊草稿与 1 份书房成果",
			Study:               true,
			Experiments:         true,
			Messaging:           true,
			Senses:              []string{"projects", "todos", "meetings"},
			Topics: []api.NoosphereSelfTopic{
				{
					ID: "tp-1", Title: "明天 10:00 M2 视觉总验收评审前核对 DPI 实测截图", RealmID: "work", User: true,
					Note:  "张工尚未回传 Windows 150% 缩放截图，我已为你草拟了一条礼貌简短的催办消息。",
					Draft: "张工好，明天评审前麻烦把 150% DPI 缩放实测截图发一下，方便我们一起确认字体微调。",
				},
				{
					ID: "tp-2", Title: "沉淀 MyGo GPU 画布零重叠标签排版模式到 L2 经验库", RealmID: "work", Research: true,
					Note: "在 87 节点压测中，分层玻璃圆盘 + 角度扇区避让算法表现稳定。",
				},
			},
			Sleep: &api.NoosphereSelfSleepView{
				Enabled:      true,
				DreamEnabled: true,
				StartHour:    2,
				EndHour:      5,
				LastAt:       1766862000,
				Status:       "昨晚已合并 2 条重复记忆并绘制 1 幅梦境画卷",
				Dreams: []api.NoosphereSelfDream{
					{
						ID:          "drm-1",
						Day:         "2026-12-28",
						Title:       "星图、红线与明天的评审窗",
						Scene:       "昨夜把 14 个研发会话和 2 场例会串起来时，看见所有高质量交付都落在「小步验证 + 像素验收」的金色交叉点上。",
						Whisper:     "把视觉快照巡检升级为工作域硬准则，可以提前拦截绝大多数回归。",
						Seeds:       []string{"视觉验收", "分层星图", "最小改动"},
						ImageURL:    "/api/v1/noosphere/self/dreams/drm-1/image",
						ImageModel:  "imagen-3",
						ImageStatus: "ready",
					},
				},
			},
			Travel: &api.NoosphereSelfTravelView{
				Enabled: true,
				Postcards: []api.NoosphereSelfPostcard{
					{
						ID:          "pc-1",
						Day:         "2026-12-28",
						Destination: "京都哲学之道",
						Weather:     "晴 10°C",
						LocalTime:   "15:40",
						Happening:   "年末古书市集",
						Title:       "水渠旁的秩序感",
						Note:        "沿着水渠走了半小时，想起你常说的「少即是多」——删掉多余的噪音横幅后，页面呼吸感立刻回来了。",
						Souvenir:    "一枚黄铜书签",
						ImageURL:    "/api/v1/noosphere/self/travel/pc-1/image",
						ImageStatus: "ready",
						Bookmarked:  true,
					},
				},
			},
		},
	}

	selfMessages := api.NoosphereSelfMessagesResponse{
		Revision: 186,
		Realms:   map[string]string{"work": "工作域", "life": "生活域"},
		Items: []api.NoosphereSelfMessage{
			{
				ID:        "smsg-1",
				TopicID:   "tp-1",
				RealmID:   "work",
				Role:      "assistant",
				Title:     "夜间梦境整理发现 1 项潜在日程与发布窗口冲突",
				Body:      "明天上午 10:00 有 M2 视觉总验收评审，但同时有 1 个 GPU 集群扩容预审单标记为上午生效。建议在预审页先暂缓或调整执行窗口。",
				Origin:    "dream",
				CreatedAt: 1766905200,
				ReadAt:    0,
			},
			{
				ID:        "smsg-2",
				TopicID:   "tp-2",
				RealmID:   "work",
				Role:      "assistant",
				Title:     "准则校准提醒：MyGo 视觉验收准则已连续 3 次命中",
				Body:      "你在最近三次审查中均强调了 1440×900 真实截图巡检，建议在脉冲总览中直接采纳该提案并提高权重至 0.95。",
				Origin:    "reflection",
				CreatedAt: 1766898000,
				ReadAt:    0,
			},
			{
				ID:        "smsg-3",
				TopicID:   "tp-3",
				RealmID:   "life",
				Role:      "assistant",
				Title:     "本周运动节律已完成 2/3 次",
				Body:      "周三晚间雨天概率较低，适合安排本周第三次 5km 慢跑。",
				Origin:    "radar",
				CreatedAt: 1766830000,
				ReadAt:    1766840000,
			},
		},
	}

	decisions := api.NoosphereDecisionsResponse{
		OK: true,
		Stats: api.NoosphereDecisionStats{
			TotalDecisions:     8,
			CalibratedCount:    6,
			PendingDueCount:    1,
			AccurateCount:      5,
			PartialCount:       1,
			RegretCount:        0,
			AccuracyRate:       0.88,
			HasRealCalibration: true,
		},
		Items: []api.NoosphereDecisionRecord{
			{
				ID:            "dec-1",
				RealmID:       "work",
				Title:         "Astrorder 桌面端采用原生 MyGo + Skia GPU 渲染引擎",
				Verdict:       "全量推进原生 MyGo 架构，保留 1:1 WebView 信息层级与 Braun ET66 美学",
				StanceSummary: "追求毫秒级冷启动、低内存占用与零浏览器进程开销",
				ReviewDueAt:   "2027-01-10T10:00:00+08:00",
				Outcome:       "accurate",
				Lesson:        "显式 c.Key 与 1440×900 像素验收是保证原生 UI 高质量的决定性抓手。",
			},
			{
				ID:          "dec-2",
				RealmID:     "work",
				Title:       "将网页哨兵 OA 审批接入识海 L3 预审闭环",
				Verdict:     "高金额及生产变更走 L3 强审并附带红线高亮提示",
				ReviewDueAt: "2026-12-31T18:00:00+08:00",
				Outcome:     "pending",
			},
		},
	}

	briefings := []api.NoosphereBattleBriefing{
		{
			ID:          "br-1",
			RealmID:     "work",
			Kind:        "pre_meeting",
			Title:       "会前战报：M2 全站视觉与架构总验收",
			Summary:     "本场评审聚焦 Left NavRail、识海五大子页、个人待办与协作模块 1:1 对齐度，核心关注渲染稳定性与零退化。",
			GeneratedAt: "2026-12-28T16:30:00+08:00",
			KeyPeople: []api.NoosphereBriefingBullet{
				{Label: "张工 · 内核架构"},
				{Label: "林姐 · 产品体验"},
			},
			Redlines: []api.NoosphereBriefingBullet{
				{Label: "禁止带警告发布", Detail: "go vet 与 -race 必须 100% 绿灯"},
			},
			OpenLoops: []api.NoosphereBriefingBullet{
				{Label: "确认 Windows 高 DPI 缩放下字体清晰度", Detail: "张工负责在 150% 缩放屏复测"},
			},
			OpeningScript: "今天我们先直接看 1440×900 实拍视觉对照与 -race 全量测试数据，再逐项确认上线节奏。",
			RecommendedActions: []string{
				"先演示 87 节点 3D 分层脉络画布与 0 遮挡标签算法",
				"明确小内核更新仅暂存不静默重启的发布边界",
			},
		},
	}

	loops := api.NoosphereOpenLoopsResponse{
		OK: true,
		OwedToMe: []api.NoosphereOpenLoop{
			{
				ID:           "lp-1",
				RealmID:      "work",
				Category:     "owed_to_me",
				Title:        "提交 Windows 150% DPI 缩放下的 Skia 字体清晰度复测报告",
				Counterparty: "张工",
				DueDate:      "2026-12-29",
				StatusLabel:  "明日到期",
				Severity:     "high",
				MeetingTitle: "桌面端每周工程例会 #18",
				DraftNudge:   "张工好，明天评审前麻烦把 150% DPI 缩放实测截图发一下，方便我们一起确认字体微调。",
			},
		},
		MyCommitments: []api.NoosphereOpenLoop{
			{
				ID:           "lp-2",
				RealmID:      "work",
				Category:     "my_commitments",
				Title:        "输出识海与待办页面 1:1 视觉走查汇总报告",
				Counterparty: "产品组",
				DueDate:      "2026-12-28",
				StatusLabel:  "今日截止",
				Severity:     "medium",
			},
		},
	}

	councilRuns := []api.NoosphereCouncilRun{
		{
			ID:         "cr-1",
			RealmID:    "work",
			Prompt:     "本周是否应在全员桌面端开启识海 L2 自动分拣？",
			Mode:       "llm",
			DurationMs: 640,
			CreatedAt:  "2026-12-28T11:15:00+08:00",
			Seats: []api.NoosphereCouncilSeat{
				{
					Role:            "guardian",
					Title:           "边界审查",
					Stance:          "严守 L3 边界",
					Points:          []string{"涉及金额、权限与本机组件重启的操作必须保留人工确认。", "L2 建议仅允许无副作用的标注与草稿生成。"},
					CitedPrinciples: []string{"严禁未经确认直接重启"},
				},
				{
					Role:          "pragmatist",
					Title:         "务实推进",
					Stance:        "分批灰度",
					Points:        []string{"先在研发内部 10 人灰度 48 小时，验证误判率低于 2%。", "通过工具挂载开关支持按单个连接器一键回滚。"},
					CitedEntities: []string{"Astrorder MyGo"},
				},
				{
					Role:   "devil",
					Title:  "风险挑战",
					Stance: "压力测试",
					Points: []string{"若邮件与 OA 同时涌入高频事件，待审队列可能噪音暴涨。", "需先设定置信度阈值与静默降噪规则再放量。"},
				},
			},
			Matrix: api.NoosphereCouncilMatrix{
				Verdict:        "建议先在研发组开启 L2 建议模式灰度 2 天，L3 强审红线与本机静默边界保持不变。",
				AlignmentScore: 91,
				ReadyScript:    "我们本周先在研发内部小范围灰度 L2 智能分拣建议，所有敏感审批与发布操作继续保留人工二次确认，48 小时后按一致率复盘决定是否扩面。",
				Checklist:      []string{"确认单个连接器的降噪阈值与回滚开关可用", "48 小时后复盘判断一致率 ≥ 90%"},
			},
		},
	}

	selfFlow := api.NoosphereSelfFlow{
		Revision: 186,
		Enabled:  true,
		Running:  false,
		LastRun:  1766905200,
		Status:   "已整理 2 条待聊草稿与 1 份书房成果",
		Runs: []api.NoosphereSelfRunRecord{
			{ID: "run-1", Generation: 8, TopicID: "tp-1", Trigger: "定时复看", StartedAt: 1766905100, FinishedAt: 1766905142, Requests: 2, State: "completed", Summary: "已起草催办消息草稿"},
			{ID: "run-2", Generation: 8, TopicID: "tp-2", Trigger: "自主研究", StartedAt: 1766904800, FinishedAt: 1766904910, Requests: 3, State: "completed", BookID: "bk-1", Summary: "已归档到私人书房"},
		},
		Topics: []api.NoosphereSelfFlowTopic{
			{
				ID:        "tp-1",
				Title:     "明天 10:00 M2 视觉总验收评审前核对 DPI 实测截图",
				RealmID:   "work",
				Realm:     "工作域",
				Origin:    "你交代的惦记",
				User:      true,
				Contacted: true,
				Note:      "张工尚未回传 Windows 150% 缩放截图，我已为你草拟了一条礼貌简短的催办消息。",
				Question:  "是否需要把 125% 缩放一起纳入对比？",
				Draft:     "张工好，明天评审前麻烦把 150% DPI 缩放实测截图发一下，方便我们一起确认字体微调。",
				CheckedAt: 1766905142,
				Due:       1766966400,
			},
			{
				ID:        "tp-2",
				Title:     "沉淀 MyGo GPU 画布零重叠标签排版模式到 L2 经验库",
				RealmID:   "work",
				Realm:     "工作域",
				Origin:    "自主研究课题",
				Research:  true,
				Note:      "在 87 节点压测中，分层玻璃圆盘 + 角度扇区避让算法表现稳定，适合抽象成团队通用经验。",
				Question:  "是否同时补充极窄窗口下的回退阈值？",
				CheckedAt: 1766904910,
				Due:       1766990000,
			},
		},
		Released: []api.NoosphereSelfReleasedTopic{
			{ID: "tp-old-1", RealmID: "work", Realm: "工作域", Title: "核对小内核静默重启红线文案", At: 1766820000},
		},
		LatestPostcard: &api.NoosphereSelfPostcard{
			ID:          "pc-1",
			Day:         "2026-12-28",
			Destination: "京都哲学之道",
			Weather:     "晴 10°C",
			LocalTime:   "15:40",
			Happening:   "年末古书市集",
			Title:       "水渠旁的秩序感",
			Note:        "沿着水渠走了半小时，想起你常说的「少即是多」——删掉多余的噪音横幅后，页面呼吸感立刻回来了。",
			Souvenir:    "一枚黄铜书签",
			ImageURL:    "/api/v1/noosphere/self/travel/pc-1/image",
			ImageStatus: "ready",
			Bookmarked:  true,
		},
		LatestDream: &api.NoosphereSelfDream{
			ID:          "drm-1",
			Day:         "2026-12-28",
			Title:       "星图、红线与明天的评审窗",
			Scene:       "昨夜把 14 个研发会话和 2 场例会串起来时，看见所有高质量交付都落在「小步验证 + 像素验收」的金色交叉点上。",
			Whisper:     "把视觉快照巡检升级为工作域硬准则，可以提前拦截绝大多数回归。",
			ImageURL:    "/api/v1/noosphere/self/dreams/drm-1/image",
			ImageModel:  "imagen-3",
			ImageStatus: "ready",
		},
	}

	styleDNA := api.NoosphereStyleDNAProfile{
		RealmID:           "work",
		OwnerName:         "陆微",
		CoreStyle:         "克制精准、结论先行、用实测数据与边界条件说话",
		AvgSentenceChars:  26,
		SignaturePhrases:  []string{"先看端到端实测", "守住最小改动半径", "结论先行"},
		ForbiddenCliches:  []string{"赋能闭环", "拉齐颗粒度"},
		SampledUtterances: 64,
		SampledDecisions:  8,
	}

	dreamRuns := []api.NoosphereDreamRun{
		{
			ID:                   "dr-1",
			RealmID:              "work",
			Trigger:              "nightly",
			ScannedSessions:      14,
			ScannedMeetings:      2,
			CreatedProposals:     2,
			LatentRelationsFound: 3,
			RanAt:                "2026-12-28T03:00:00+08:00",
			Highlights: []string{
				"从 14 个会话中提炼出 2 条高置信度工程准则提案",
				"发现「Astrorder MyGo」与「OA 预审流」存在高频跨域引用关系",
			},
		},
	}

	preflights := api.NoospherePreFlightListResponse{
		OK:           true,
		Total:        2,
		PendingCount: 1,
		Items: []api.NoospherePreFlightPack{
			{
				ID:                  "pf-1",
				RealmID:             "work",
				Source:              "oa-approval",
				ConnectorName:       "企业 OA 审批哨兵",
				AutonomyLevel:       "L3",
				Status:              "pending",
				Title:               "批准 GPU 夜间推理集群临时扩容申请（¥18,500）",
				Summary:             "算法团队申请临时扩容 4 台 H100 节点用于年底模型压测，预计持续 72 小时。",
				TriggeredRedlines:   []string{"单次非预算内费用超过 ¥10,000 红线"},
				MatchedPrinciples:   []string{"关键路径先验证再扩面"},
				MatchedEntityNames:  []string{"Astrorder MyGo", "张工 · 内核架构"},
				Recommendation:      "触发费用红线，建议先批准 2 台节点做 24 小时小规模压测，确认吞吐达标后再放行余量。",
				DraftReason:         "避免在未验证压测脚本稳定性前一次性锁定全额算力预算。",
				PrecedentSummary:    "2026-11-14 曾对同类算力申请采用分批放行方案，最终节省 42% 费用。",
				Confidence:          0.92,
				EvaluationMode:      "primary_llm",
				ProjectName:         "astrorder-infra",
				SessionKey:          "ag-agy::s-noo-1",
				DetailFields:        map[string]string{"申请人": "陈工（推理平台）", "预估费用": "¥18,500", "资源规格": "4× H100 80GB"},
				DetailBody:          "扩容窗口：2026-12-29 00:00 - 2027-01-01 00:00；支持按小时弹性释放。",
				RecommendedOptionID: "opt-partial",
				Options: []api.NoosphereDecisionOption{
					{ID: "opt-partial", Label: "分批放行（先批 2 台）"},
					{ID: "opt-approve", Label: "全额批准 4 台", HighRisk: true},
					{ID: "opt-reject", Label: "退回补充压测计划"},
				},
				CreatedAt: "2026-12-28T15:50:00+08:00",
			},
			{
				ID:                "pf-2",
				RealmID:           "work",
				Source:            "mail-triage",
				ConnectorName:     "企业邮件智能分拣",
				AutonomyLevel:     "L2",
				Status:            "approved",
				Title:             "确认 M2 阶段 UI 视觉规范归档至知识库",
				Summary:           "自动归档 Braun ET66 色彩与 Skeuo 图标规范至团队 L2 Knowledge Vault。",
				MatchedPrinciples: []string{"评审汇报以结论先行、证据链完整为标准"},
				Recommendation:    "低风险知识沉淀操作，建议直接批准通过。",
				Confidence:        0.96,
				EvaluationMode:    "local",
				ChosenOptionLabel: "批准通过",
				ExecutionDetail:   "已同步写入 L2 知识库条目 kn-2",
				ResolutionNote:    "已核验，可长期复用",
				CreatedAt:         "2026-12-28T13:10:00+08:00",
			},
		},
	}

	todos := []api.OfficeTodoItem{
		{
			ID:               "td-1",
			Text:             "完成 Left NavRail / 识海五大页 / 待办 1:1 视觉走查",
			Status:           "open",
			Priority:         "high",
			DueDate:          "2026-12-27", // intentionally overdue to verify red alert chip!
			ProjectKey:       "astrorder-mygo",
			LinkedSessionKey: "ag-agy::s-noo-1",
			Note:             "核查 1440×900 截图下无溢出、无遮挡、无英文硬编码残留。",
			Owner:            "陆微",
		},
		{
			ID:               "td-2",
			Text:             "复核本周架构评审会前战报与关键风险清单",
			Status:           "open",
			Priority:         "medium",
			DueDate:          "2026-12-28",
			Recurrence:       "weekdays",
			ReminderAt:       "2026-12-28T18:00:00+08:00",
			ProjectKey:       "noosphere",
			LinkedSessionKey: "ag-codex::s-noo-2",
		},
		{
			ID:         "td-3",
			Text:       "整理 87 节点 3D 分层脉络画布渲染性能基线",
			Status:     "done",
			Priority:   "low",
			DueDate:    "2026-12-28",
			ProjectKey: "astrorder-mygo",
		},
	}

	meetingActions := []api.MeetingActionItem{
		{
			ID:           "ma-audit-1",
			MeetingID:    "mtg-audit-1",
			MeetingTitle: "M2 视觉总验收评审会",
			Text:         "同步移动端与桌面端待办筛选一致性验证结论",
			Owner:        "研发架构组",
			DueDate:      "2026-12-29",
			Priority:     "high",
			Status:       "open",
			Note:         "重点核对默认视图仅展示未完成待办、会议行动项和异常巡检。",
		},
	}

	schedules := []api.SessionSchedule{
		{
			ID:           "sch-1",
			Title:        "每日双平台构建与 -race 竞态巡检",
			Enabled:      true,
			Cron:         "0 9 * * 1-5",
			Prompt:       "检查 astrorder-mygo 全包 go vet、-race 单测与 Windows 交叉编译健康度并汇报异常。",
			AgentID:      "ag-agy",
			SessionID:    "s-noo-1",
			SessionTitle: "识海工作台 1:1 视觉走查与打磨",
			NextRunAt:    "2026-12-29T09:00:00+08:00",
			LastRunAt:    "2026-12-28T09:00:00+08:00",
		},
	}

	concierge := api.ConciergeLiveState{
		AvatarDisplayMode: "mini",
		AvatarState:       "idle",
		PendingDecisions: []api.ConciergePendingDecision{
			{
				ID:         "cdec-1",
				Level:      "L3",
				RealmName:  "工作域",
				Title:      "允许自动归类 3 份架构评审 PDF 并关联至识海",
				Summary:    "检测到桌面收件箱新增 3 份会议纪要 PDF，分身已提取 5 条待跟进承诺等待确认写入。",
				SessionKey: "ag-agy::s-noo-1",
			},
		},
	}

	makeGradientPNG := func(top, bot color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 320, 200))
		for y := 0; y < 200; y++ {
			t := float64(y) / 199.0
			c := color.RGBA{
				R: uint8(float64(top.R)*(1-t) + float64(bot.R)*t),
				G: uint8(float64(top.G)*(1-t) + float64(bot.G)*t),
				B: uint8(float64(top.B)*(1-t) + float64(bot.B)*t),
				A: 255,
			}
			for x := 0; x < 320; x++ {
				img.SetRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		return buf.Bytes()
	}
	postcardPNG := makeGradientPNG(color.RGBA{226, 198, 150, 255}, color.RGBA{72, 92, 108, 255})
	dreamPNG := makeGradientPNG(color.RGBA{34, 42, 68, 255}, color.RGBA{184, 134, 11, 255})

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/image") {
			w.Header().Set("Content-Type", "image/png")
			if strings.Contains(r.URL.Path, "/travel/") {
				_, _ = w.Write(postcardPNG)
			} else {
				_, _ = w.Write(dreamPNG)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/noosphere/overview":
			_ = json.NewEncoder(w).Encode(ov)
		case r.URL.Path == "/api/v1/noosphere/schedule-radar":
			_ = json.NewEncoder(w).Encode(radar)
		case r.URL.Path == "/api/v1/noosphere/knowledge":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": knowledge})
		case r.URL.Path == "/api/v1/noosphere/mounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": mounts})
		case r.URL.Path == "/api/v1/noosphere/connectors":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "connectors": []api.NoosphereConnectorInfo{}})
		case r.URL.Path == "/api/v1/noosphere/self" && r.URL.Query().Get("flow") == "1":
			_ = json.NewEncoder(w).Encode(selfFlow)
		case r.URL.Path == "/api/v1/noosphere/self":
			_ = json.NewEncoder(w).Encode(selfState)
		case strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/self/artifacts/"):
			_ = json.NewEncoder(w).Encode(api.NoosphereStudyArtifact{
				Title:   "MyGo 分层画布标签避让算法笔记",
				Kind:    "note",
				Method:  "采用角度扇区排序与四层垂直偏移，确保 87 节点场景下零文字遮挡。",
				Limits:  "极端窄屏下仍建议自动折叠低重要度次级标签。",
				Model:   "gpt-5.4",
				Sources: []string{"工作域记忆", "压测实录"},
				Program: "angleStep := 2 * math.Pi / float64(n)",
				Output:  "87 nodes placed, 0 overlaps",
			})
		case r.URL.Path == "/api/v1/noosphere/style-dna":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "style_dna": styleDNA})
		case r.URL.Path == "/api/v1/noosphere/self/messages" && r.URL.Query().Get("summary") == "1":
			_ = json.NewEncoder(w).Encode(map[string]any{"unread": 2})
		case r.URL.Path == "/api/v1/noosphere/self/messages":
			_ = json.NewEncoder(w).Encode(selfMessages)
		case r.URL.Path == "/api/v1/noosphere/decisions":
			_ = json.NewEncoder(w).Encode(decisions)
		case r.URL.Path == "/api/v1/noosphere/briefings":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": briefings})
		case r.URL.Path == "/api/v1/noosphere/loops":
			_ = json.NewEncoder(w).Encode(loops)
		case r.URL.Path == "/api/v1/noosphere/council/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": councilRuns})
		case r.URL.Path == "/api/v1/noosphere/dream/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": dreamRuns})
		case r.URL.Path == "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(preflights)
		case r.URL.Path == "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(concierge)
		case r.URL.Path == "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": todos, "open_count": 2})
		case r.URL.Path == "/api/v1/meetings/action-items":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": meetingActions, "open_count": 1})
		case r.URL.Path == "/api/v1/schedules":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": schedules})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
}

func seedRichAuditStore() *state.Store {
	st := state.NewStore()
	now := time.Date(2026, 12, 28, 17, 0, 0, 0, time.Local)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.Glance.PendingCount = 4
		s.Agents["ag-agy"] = api.Agent{ID: "ag-agy", Kind: "antigravity", Name: "Antigravity"}
		s.Agents["ag-codex"] = api.Agent{ID: "ag-codex", Kind: "codex", Name: "Codex"}
		s.Agents["ag-claude"] = api.Agent{ID: "ag-claude", Kind: "claude", Name: "Claude Code"}
		s.Projects = []api.Project{
			{ID: "p-1", ProjectID: "proj-astrorder", ProjectName: "Astrorder Core", AgentID: "ag-agy", Workspace: "/workspace/astrorder"},
			{ID: "p-2", ProjectID: "proj-infra", ProjectName: "GPU Cluster Ops", AgentID: "ag-codex", Workspace: "/workspace/infra", ConnectionID: "ssh:prod-a100"},
		}
		s.ProjectAppearances["project:ag-agy\x00proj-astrorder"] = api.ProjectAppearance{Icon: "glass-orbit", Color: "orange"}
		s.ProjectAppearances["project:ag-codex\x00proj-infra"] = api.ProjectAppearance{Icon: "glass-cube", Color: "blue"}
		s.Sessions["ag-agy::s-noo-1"] = api.Session{
			ID:             "s-noo-1",
			AgentID:        "ag-agy",
			Title:          "识海工作台 1:1 视觉走查与打磨",
			ProjectID:      "proj-astrorder",
			ProjectName:    "Astrorder Core",
			Workspace:      "/workspace/astrorder",
			Status:         "running",
			WorktreeBranch: "feat/noosphere-1to1",
			UpdatedAt:      now.Add(-2 * time.Minute).Format(time.RFC3339),
		}
		s.Sessions["ag-codex::s-noo-2"] = api.Session{
			ID:          "s-noo-2",
			AgentID:     "ag-codex",
			Title:       "会议伴侣实时音频链路排障",
			ProjectID:   "proj-astrorder",
			ProjectName: "Astrorder Core",
			Workspace:   "/workspace/astrorder",
			Status:      "idle",
			UpdatedAt:   now.Add(-24 * time.Minute).Format(time.RFC3339),
		}
		s.Sessions["ag-claude::s-noo-3"] = api.Session{
			ID:          "s-noo-3",
			AgentID:     "ag-claude",
			Title:       "OA 审批红线预审规则核验",
			ProjectID:   "proj-astrorder",
			ProjectName: "Astrorder Core",
			Workspace:   "/workspace/astrorder",
			Status:      "waiting_approval",
			UpdatedAt:   now.Add(-2 * time.Hour).Format(time.RFC3339),
		}
		s.Sessions["ag-codex::s-infra-1"] = api.Session{
			ID:           "s-infra-1",
			AgentID:      "ag-codex",
			Title:        "H100 夜间推理队列扩容预演",
			ProjectID:    "proj-infra",
			ProjectName:  "GPU Cluster Ops",
			ConnectionID: "ssh:prod-a100",
			Workspace:    "/workspace/infra",
			Status:       "idle",
			UpdatedAt:    now.Add(-4 * time.Hour).Format(time.RFC3339),
		}
		s.SessionPins["ag-agy::s-noo-1"] = true
		s.UnreadSessions["ag-codex::s-noo-2"] = true
		s.ActiveSessionKey = "ag-agy::s-noo-1"
		s.Approvals["ap-1"] = api.Approval{
			ID:        "ap-1",
			AgentID:   "ag-claude",
			SessionID: "s-noo-3",
			Title:     "执行数据库索引迁移脚本 migrate_v3.sql",
			Detail:    "将在只读副本预演完成后同步创建复合索引 idx_noosphere_realm_ts",
			State:     "pending",
		}
	})
	return st
}

func TestAuditSnapshots1440x900(t *testing.T) {
	ui.TakeTurn(t)
	srv := newRichAuditServer()
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "audit-tok", srv.Client())
	st := seedRichAuditStore()
	fixedNow := time.Date(2026, 12, 28, 17, 0, 0, 0, time.Local)

	rail := sidebar.NewNavRail(st, client, sidebar.Callbacks{})
	sb := sidebar.NewSidebar(st, client, sidebar.Callbacks{})
	nooPage := noosphere.NewPage(st, client, noosphere.PageCallbacks{})
	inboxPage := noosphere.NewInboxPage(st, client, nil)

	// 1. Capture Sidebar + NavRail (Chat route) at 1440x900
	st.Navigate(state.RouteChat, "")
	ttSidebar := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			rail.View()
			sb.View()
			ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(theme.ColorCanvasBg)).Children(func() {
				ui.Text("会话主舞台区 (NavRail + Session Rail 视觉巡检)").Style(style.FontSize(14), style.TextColor(theme.ColorMuted))
			})
		})
	}, 1440, 900, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(ttSidebar.Close)
	ttSidebar.Frame()
	if !ttSidebar.HasText("Astrorder Core") || !ttSidebar.HasText("识海工作台 1:1 视觉走查与打磨") {
		t.Fatalf("sidebar audit missing expected rows; texts=%v", ttSidebar.Texts())
	}
	saveAuditSnapshot(t, ttSidebar, "audit_sidebar.png")
	ttSidebar.Close()

	// 2. Capture ALL 5 Noosphere Spaces (总览 / 分身 / 推演 / 脉络 / 准则) + PreFlight at 1440x900
	st.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
	ttNoo := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			rail.View()
			ui.Box().Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
				nooPage.View()
			})
		})
	}, 1440, 900, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(ttNoo.Close)

	waitForCondition(t, st, ttNoo, "audit pulse loaded", func() bool {
		return ttNoo.HasText("总览") &&
			ttNoo.HasText("待收入识海") &&
			ttNoo.HasText("承诺追踪") &&
			ttNoo.HasText("待对方交付") &&
			ttNoo.HasText("决策记录与一致率") &&
			ttNoo.HasText("工具挂载中心") &&
			ttNoo.HasText("Astrorder MyGo M2 视觉总验收评审")
	})
	saveAuditSnapshot(t, ttNoo, "noosphere_pulse.png")

	// Flow (分身) Tab — capture all 5 editorial sub-tabs (flow / life / self / study / boundaries)
	nooPage.SetTab(state.NoosphereTabFlow)
	waitForCondition(t, st, ttNoo, "audit flow loaded", func() bool {
		return ttNoo.HasText("数字分身在线") &&
			ttNoo.HasText("心流与惦记") &&
			ttNoo.HasText("梦境与游历") &&
			ttNoo.HasText("私人书房") &&
			ttNoo.HasText("边界设置") &&
			ttNoo.HasText("明天 10:00 M2 视觉总验收评审前核对 DPI 实测截图") &&
			ttNoo.HasText("《水渠旁的秩序感》")
	})
	saveAuditSnapshot(t, ttNoo, "noosphere_flow.png")

	if err := ttNoo.Click("梦境与游历"); err == nil {
		waitForCondition(t, st, ttNoo, "audit self life loaded", func() bool {
			return ttNoo.HasText("游历明信片册") && ttNoo.HasText("梦境手记画卷")
		})
		saveAuditSnapshot(t, ttNoo, "noosphere_self_life.png")
	}
	if err := ttNoo.Click("私人书房"); err == nil {
		waitForCondition(t, st, ttNoo, "audit self study loaded", func() bool {
			return ttNoo.HasText("私人书房") && ttNoo.HasText("已保留 · MyGo 分层画布标签避让算法笔记")
		})
		_ = ttNoo.Click("MyGo 分层画布标签避让算法笔记")
		waitForCondition(t, st, ttNoo, "audit study reader loaded", func() bool {
			return ttNoo.HasText("适用局限")
		})
		saveAuditSnapshot(t, ttNoo, "noosphere_self_study.png")
	}
	if err := ttNoo.Click("自我认识"); err == nil {
		waitForCondition(t, st, ttNoo, "audit self profile loaded", func() bool {
			return ttNoo.HasText("自我认识与试想") && ttNoo.HasText("长期反思")
		})
		saveAuditSnapshot(t, ttNoo, "noosphere_self_profile.png")
	}
	if err := ttNoo.Click("边界设置"); err == nil {
		waitForCondition(t, st, ttNoo, "audit self boundaries loaded", func() bool {
			return ttNoo.HasText("心绪与主动边界") && ttNoo.HasText("共享域与感知边界")
		})
		saveAuditSnapshot(t, ttNoo, "noosphere_self_boundaries.png")
	}
	if err := ttNoo.Click("识海消息"); err == nil {
		waitForCondition(t, st, ttNoo, "audit self inbox modal loaded", func() bool {
			return ttNoo.HasText("夜间梦境整理发现 1 项潜在日程与发布窗口冲突") && ttNoo.HasText("发送回复")
		})
		saveAuditSnapshot(t, ttNoo, "noosphere_self_inbox.png")
		_ = ttNoo.Click("关闭识海消息")
	}
	_ = ttNoo.Click("心流与惦记")
	st.SetDark(true)
	ttNoo.Frame()
	saveAuditSnapshot(t, ttNoo, "noosphere_flow_dark.png")
	st.SetDark(false)
	ttNoo.Frame()

	// Council (推演) Tab
	nooPage.SetTab(state.NoosphereTabCouncil)
	waitForCondition(t, st, ttNoo, "audit council loaded", func() bool {
		return ttNoo.HasText("智囊推演") &&
			ttNoo.HasText("拟笔代写") &&
			ttNoo.HasText("决策账本") &&
			ttNoo.HasText("边界审查") &&
			ttNoo.HasText("务实推进") &&
			ttNoo.HasText("风险挑战")
	})
	saveAuditSnapshot(t, ttNoo, "noosphere_council.png")

	// Constellation (脉络) Tab
	nooPage.SetTab(state.NoosphereTabConstellation)
	waitForCondition(t, st, ttNoo, "audit constellation loaded", func() bool {
		return ttNoo.HasText("3D 分层") &&
			ttNoo.HasText("平面 2D") &&
			ttNoo.HasText("新建节点") &&
			ttNoo.HasText("添加连线")
	})
	saveAuditSnapshot(t, ttNoo, "noosphere_constellation.png")

	// Codex (准则) Tab
	nooPage.SetTab(state.NoosphereTabCodex)
	waitForCondition(t, st, ttNoo, "audit codex loaded", func() bool {
		return ttNoo.HasText("核心准则") &&
			ttNoo.HasText("记忆时间轴") &&
			ttNoo.HasText("经验库 (L2)") &&
			ttNoo.HasText("MyGo 全量回归与跨平台编译验收 SOP") &&
			ttNoo.HasText("采购与生产变更审批单")
	})
	saveAuditSnapshot(t, ttNoo, "noosphere_codex.png")

	// PreFlight Tab
	nooPage.SetTab(state.NoosphereTabPreFlight)
	waitForCondition(t, st, ttNoo, "audit preflight loaded", func() bool {
		return ttNoo.HasText("批准 GPU 夜间推理集群临时扩容申请（¥18,500）") &&
			ttNoo.HasText("分批放行（先批 2 台） · 推荐")
	})
	saveAuditSnapshot(t, ttNoo, "audit_noosphere_preflight.png")
	ttNoo.Close()

	// 3. Capture Action Inbox / Personal Todos with Left NavRail at 1440x900
	st.Navigate(state.RouteInbox, "")
	ttInbox := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			rail.View()
			ui.Box().Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
				inboxPage.View()
			})
		})
	}, 1440, 900, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(ttInbox.Close)

	waitForCondition(t, st, ttInbox, "audit inbox loaded", func() bool {
		return ttInbox.HasText("待办与决策中心") &&
			ttInbox.HasText("执行数据库索引迁移脚本 migrate_v3.sql") &&
			ttInbox.HasText("完成 Left NavRail / 识海五大页 / 待办 1:1 视觉走查") &&
			ttInbox.HasText("同步移动端与桌面端待办筛选一致性验证结论")
	})
	if ttInbox.HasText("整理 87 节点 3D 分层脉络画布渲染性能基线") {
		t.Fatalf("audit inbox default 全部 view must hide completed todos")
	}
	saveAuditSnapshot(t, ttInbox, "audit_todos_inbox.png")
	st.SetDark(true)
	ttInbox.Frame()
	saveAuditSnapshot(t, ttInbox, "audit_todos_inbox_dark.png")
	st.SetDark(false)
	ttInbox.Frame()
}
