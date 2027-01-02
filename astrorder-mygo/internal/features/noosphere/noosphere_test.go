package noosphere_test

import (
	"encoding/json"
	"fmt"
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

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/noosphere"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type mockBackend struct {
	mu sync.Mutex

	calls map[string]int

	identity       api.NoosphereIdentity
	realms         []api.NoosphereRealm
	entities       []api.NoosphereEntity
	relations      []api.NoosphereRelation
	memories       []api.NoosphereMemory
	principles     []api.NoospherePrinciple
	proposals      []api.NoosphereProposal
	knowledge      []api.NoosphereKnowledgeItem
	mounts         []api.NoosphereToolMount
	selfMessages   []api.NoosphereSelfMessage
	decisions      []api.NoosphereDecisionRecord
	briefings      []api.NoosphereBattleBriefing
	loops          api.NoosphereOpenLoopsResponse
	councilRuns    []api.NoosphereCouncilRun
	dreamRuns      []api.NoosphereDreamRun
	preflights     []api.NoospherePreFlightPack
	concierge      api.ConciergeLiveState
	todos          []api.OfficeTodoItem
	meetingActions []api.MeetingActionItem
	schedules      []api.SessionSchedule
	avatarOn       bool

	lastMountsRealm string
	lastReevalReq   struct {
		Mode          string `json:"mode"`
		RefreshDetail bool   `json:"refresh_detail"`
	}
	lastActReq api.NoospherePreFlightActRequest
}

func newMockBackend() *mockBackend {
	return &mockBackend{
		calls: make(map[string]int),
		identity: api.NoosphereIdentity{
			Name:       "Luwei Digital Self",
			OwnerName:  "Luwei",
			Role:       "Chief Architect",
			Tagline:    "先验证再发布，极简可控。",
			VoiceStyle: "直接务实",
			CoreValues: []string{"第一性原理", "零静默失败"},
		},
		realms: []api.NoosphereRealm{
			{ID: "realm_work", Slug: "work", Name: "工作域", Subtitle: "研发与架构", Accent: "cobalt", ManagedWorkspace: "/ws/noosphere-realms/work"},
			{ID: "realm_life", Slug: "life", Name: "生活域", Subtitle: "家庭与健康", Accent: "teal", ManagedWorkspace: "/ws/noosphere-realms/life"},
		},
		entities: []api.NoosphereEntity{
			{ID: "ent-self", RealmID: "realm_work", Name: "本人锚点", Kind: "person", Importance: 5, IsSelf: true, Summary: "数字分身核心"},
			{ID: "ent-alice", RealmID: "realm_work", Name: "Alice", Kind: "person", Importance: 4, Summary: "核心架构协作者"},
			{ID: "ent-proj", RealmID: "realm_work", Name: "Astrorder MyGo", Kind: "project", Importance: 5, Summary: "原生桌面端重构", Tags: []string{"mygo", "braun"}},
			{ID: "ent-sys", RealmID: "realm_work", Name: "GPU Canvas", Kind: "system", Importance: 4, Summary: "分层拓扑渲染引擎"},
			{ID: "ent-home", RealmID: "realm_life", Name: "年度体检", Kind: "goal", Importance: 4, Summary: "健康目标"},
		},
		relations: []api.NoosphereRelation{
			{ID: "rel-1", RealmID: "realm_work", FromID: "ent-self", ToID: "ent-proj", Rel: "owns", Label: "主导"},
			{ID: "rel-2", RealmID: "realm_work", FromID: "ent-alice", ToID: "ent-proj", Rel: "collaborates", Label: "共建"},
			{ID: "rel-3", RealmID: "realm_work", FromID: "ent-proj", ToID: "ent-sys", Rel: "depends", Label: "底层依赖"},
		},
		memories: []api.NoosphereMemory{
			{ID: "mem-1", RealmID: "realm_work", Kind: "milestone", Title: "Wave A 验收通过", Content: "所有客户端 API 与状态路由全部绿灯。", Pinned: true},
		},
		principles: []api.NoospherePrinciple{
			{ID: "pr-1", RealmID: "realm_work", Title: "先跑通再扩面", Statement: "关键路径必须先通过 -race 与双平台编译检查。", Category: "redline", Confidence: 0.95, Active: true},
		},
		proposals: []api.NoosphereProposal{
			{ID: "prop-1", RealmID: "realm_work", Kind: "principle", Title: "新增发布红线", Summary: "严禁未经用户同意重启本机大内核。", Status: "pending", Confidence: 0.92},
			{ID: "prop-2", RealmID: "realm_work", Kind: "memory", Title: "沉淀 UI 规范", Summary: "统一使用 Braun ET66 调色板。", Status: "pending", Confidence: 0.88},
		},
		knowledge: []api.NoosphereKnowledgeItem{
			{ID: "kn-1", RealmID: "realm_work", Kind: "sop", Title: "MyGo 发布检查 SOP", Summary: "检查 race、windows、wasm 三项构建。", Content: "详细步骤", Status: "active"},
		},
		mounts: []api.NoosphereToolMount{
			{ID: "tm-1", RealmID: "realm_work", ConnectorID: "oa", ConnectorName: "企业 OA 审批", ResourceName: "财务采购单", Enabled: true, Autonomy: "L2"},
		},
		selfMessages: []api.NoosphereSelfMessage{
			{ID: "sm-1", TopicID: "tp-1", RealmID: "realm_work", Role: "assistant", Origin: "dreamer", Title: "晨间自省提醒", Body: "昨夜发现 2 条新的架构关联等待确认。", CreatedAt: 1798416000, ReadAt: 0},
		},
		decisions: []api.NoosphereDecisionRecord{
			{ID: "dec-1", RealmID: "realm_work", Title: "采用 MyGo 原生绘制星图", Verdict: "直接使用 GPU Painter 避免 WebView 依赖", Outcome: "pending", ReviewDueAt: "2027-01-10"},
		},
		briefings: []api.NoosphereBattleBriefing{
			{ID: "br-1", RealmID: "realm_work", Kind: "morning", Title: "今日战前晨报", Summary: "聚焦 Wave B 识海与收件箱交付。", OpeningScript: "先核对 API 契约再开写。", RecommendedActions: []string{"跑通全量测试"}},
		},
		loops: api.NoosphereOpenLoopsResponse{
			OK:      true,
			RealmID: "realm_work",
			OwedToMe: []api.NoosphereOpenLoop{
				{ID: "lp-1", RealmID: "realm_work", Category: "owed_to_me", Title: "等待接口联调反馈", Counterparty: "Alice", Severity: "high", DueDate: "2026-12-30", StatusLabel: "待对方回复"},
			},
		},
		councilRuns: []api.NoosphereCouncilRun{
			{
				ID: "cr-1", RealmID: "realm_work", Prompt: "是否保留 GlanceBar 向下兼容？",
				Seats:  []api.NoosphereCouncilSeat{{Role: "architect", Title: "架构席", Stance: "强烈赞成"}},
				Matrix: api.NoosphereCouncilMatrix{Verdict: "100% 保持 GlanceBar 导出 API 兼容", AlignmentScore: 96, Checklist: []string{"保留 NewGlanceBar 签名"}},
			},
		},
		dreamRuns: []api.NoosphereDreamRun{
			{ID: "dr-1", RealmID: "realm_work", Trigger: "nightly", CreatedProposals: 2, LatentRelationsFound: 1, Highlights: []string{"发现 Astrorder 与 GPU Canvas 强关联"}},
		},
		preflights: []api.NoospherePreFlightPack{
			{
				ID:                 "pf-1",
				RealmID:            "realm_work",
				Source:             "oa",
				ConnectorName:      "企业 OA",
				AutonomyLevel:      "L3",
				Status:             "pending",
				Title:              "批准生产集群扩容申请",
				Summary:            "扩容 4 台 GPU 节点用于夜间推理队列。",
				TriggeredRedlines:  []string{"单次费用超过预算红线"},
				MatchedPrinciples:  []string{"先跑通再扩面"},
				MatchedEntityNames: []string{"Astrorder MyGo"},
				Confidence:         0.89,
				Recommendation:     "建议补充压测数据后再批准",
				SessionKey:         "ag-agy::s-pf-1",
			},
		},
		concierge: api.ConciergeLiveState{
			AvatarState:       "idle",
			AvatarDisplayMode: "mini",
			AvatarMiniCorner:  "bottom-right",
			PendingDecisions: []api.ConciergePendingDecision{
				{ID: "cd-1", Source: "steward", Level: "L3", Title: "允许自动整理邮件附件", Summary: "检测到 3 份会议纪要 PDF", RealmName: "工作域", AgentID: "ag-agy", SessionID: "s-cd-1"},
			},
		},
		todos: []api.OfficeTodoItem{
			{ID: "td-1", Text: "完成识海分层画布单测", Status: "open", Priority: "high", DueDate: "2026-12-29", ProjectKey: "astrorder", LinkedSessionKey: "ag-agy::s-todo-1"},
			{ID: "td-2", Text: "归档历史设计文档", Status: "done", Priority: "low"},
		},
		meetingActions: []api.MeetingActionItem{
			{ID: "ma-1", MeetingID: "mtg-1", MeetingTitle: "架构周会评审", Text: "核对多端待办筛选一致性", Owner: "Alice", DueDate: "2026-12-29", Priority: "high", Status: "open"},
			{ID: "ma-2", MeetingID: "mtg-1", MeetingTitle: "架构周会评审", Text: "已关闭旧版会议行动项", Owner: "Bob", Priority: "low", Status: "done"},
		},
		schedules: []api.SessionSchedule{
			{ID: "sch-1", AgentID: "ag-agy", SessionID: "s-sch-1", Name: "每日构建巡检", Title: "每日构建巡检", Prompt: "检查 Windows 与 WASM 编译状态", ScheduleKind: "daily", DailyTime: "09:00", Cron: "0 9 * * *", Enabled: true, NextRunAt: "2026-12-29T09:00:00Z"},
			{ID: "sch-alert", AgentID: "ag-agy", SessionID: "s-sch-alert", Name: "生产接口延迟巡检", Prompt: "检查核心 API 延迟", ScheduleKind: "interval", IntervalMinutes: 30, Enabled: true, PatrolMode: true, LastPatrolStatus: "alert", LastPatrolSummary: "P99 延迟超过 800ms 阈值"},
		},
	}
}

func (m *mockBackend) hit(key string) {
	m.mu.Lock()
	m.calls[key]++
	m.mu.Unlock()
}

func (m *mockBackend) count(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[key]
}

func (m *mockBackend) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		m.hit(r.Method + " " + r.URL.Path)

		m.mu.Lock()
		defer m.mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/overview":
			realmID := r.URL.Query().Get("realm_id")
			ents := make([]api.NoosphereEntity, 0, len(m.entities))
			for _, e := range m.entities {
				if realmID == "" || e.RealmID == realmID || e.IsSelf {
					ents = append(ents, e)
				}
			}
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:            true,
				ActiveRealmID: realmID,
				Identity:      m.identity,
				Realms:        m.realms,
				Entities:      ents,
				Relations:     m.relations,
				Memories:      m.memories,
				Principles:    m.principles,
				Proposals:     m.proposals,
				LiveSessions: []api.NoosphereLiveSessionLink{
					{AgentID: "ag-agy", SessionID: "s-noo-live", RealmID: "realm_work", Title: "识海架构主会话"},
				},
				Mounts:         m.mounts,
				PreFlightPacks: m.preflights,
				Stats: api.NoosphereOverviewStats{
					RealmCount:            len(m.realms),
					EntityCount:           len(ents),
					RelationCount:         len(m.relations),
					MemoryCount:           len(m.memories),
					PrincipleCount:        len(m.principles),
					PendingPreFlightCount: len(m.preflights),
					SyncScore:             0.94,
				},
				GeneratedAt: "2026-12-28T15:00:00Z",
			})

		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/noosphere/identity":
			var id api.NoosphereIdentity
			_ = json.NewDecoder(r.Body).Decode(&id)
			m.identity = id
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "identity": id})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/schedule-radar":
			_ = json.NewEncoder(w).Encode(api.NoosphereScheduleRadarResponse{
				OK:   true,
				Days: 7,
				Items: []api.NoosphereScheduleHint{
					{Source: "meeting_action", RealmName: "工作域", Title: "Wave B 联合走查", DateLabel: "明天 10:00", Priority: "high"},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/proposals/resolve":
			var req struct {
				ID     string `json:"id"`
				Action string `json:"action"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var out api.NoosphereProposal
			for i := range m.proposals {
				if m.proposals[i].ID == req.ID {
					if req.Action == "accept" {
						m.proposals[i].Status = "accepted"
					} else {
						m.proposals[i].Status = "dismissed"
					}
					out = m.proposals[i]
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "proposal": out})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/proposals/batch-resolve":
			var req struct {
				Action string `json:"action"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			cnt := 0
			for i := range m.proposals {
				if m.proposals[i].Status == "pending" || m.proposals[i].Status == "" {
					if req.Action == "accept" {
						m.proposals[i].Status = "accepted"
					} else {
						m.proposals[i].Status = "dismissed"
					}
					cnt++
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "resolved": cnt})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/capture":
			var req api.NoosphereCaptureRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mem := api.NoosphereMemory{ID: "mem-new", RealmID: req.RealmID, Kind: req.Kind, Title: req.Title, Content: req.Content}
			m.memories = append([]api.NoosphereMemory{mem}, m.memories...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "memory": mem})

		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/noosphere/memories":
			var req api.NoosphereCaptureRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			var mem api.NoosphereMemory
			for i := range m.memories {
				if m.memories[i].ID == req.ID {
					m.memories[i].Title = req.Title
					m.memories[i].Content = req.Content
					mem = m.memories[i]
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "memory": mem})

		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/memories":
			id := r.URL.Query().Get("id")
			next := make([]api.NoosphereMemory, 0, len(m.memories))
			for _, item := range m.memories {
				if item.ID != id {
					next = append(next, item)
				}
			}
			m.memories = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/assimilate":
			_ = json.NewEncoder(w).Encode(api.NoosphereAssimilateResponse{OK: true, CreatedProposals: 1})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/mirror":
			_ = json.NewEncoder(w).Encode(api.NoosphereMirrorResponse{
				OK:                true,
				Mode:              "local",
				Answer:            "基于**先跑通再扩面**原则，建议先补齐双主题单测再合并。",
				MatchedPrinciples: m.principles,
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/entities":
			var ent api.NoosphereEntity
			_ = json.NewDecoder(r.Body).Decode(&ent)
			if ent.ID == "" {
				ent.ID = "ent-new"
			}
			found := false
			for i := range m.entities {
				if m.entities[i].ID == ent.ID {
					m.entities[i] = ent
					found = true
				}
			}
			if !found {
				m.entities = append(m.entities, ent)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "entity": ent})

		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/entities":
			id := r.URL.Query().Get("id")
			next := make([]api.NoosphereEntity, 0, len(m.entities))
			for _, e := range m.entities {
				if e.ID != id {
					next = append(next, e)
				}
			}
			m.entities = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/relations":
			var rel api.NoosphereRelation
			_ = json.NewDecoder(r.Body).Decode(&rel)
			if rel.ID == "" {
				rel.ID = "rel-new"
			}
			m.relations = append(m.relations, rel)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "relation": rel})

		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/relations":
			id := r.URL.Query().Get("id")
			next := make([]api.NoosphereRelation, 0, len(m.relations))
			for _, rel := range m.relations {
				if rel.ID != id {
					next = append(next, rel)
				}
			}
			m.relations = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/principles":
			var pr api.NoospherePrinciple
			_ = json.NewDecoder(r.Body).Decode(&pr)
			if pr.ID == "" {
				pr.ID = "pr-new"
			}
			m.principles = append([]api.NoospherePrinciple{pr}, m.principles...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "principle": pr})

		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/principles":
			id := r.URL.Query().Get("id")
			next := make([]api.NoospherePrinciple, 0, len(m.principles))
			for _, pr := range m.principles {
				if pr.ID != id {
					next = append(next, pr)
				}
			}
			m.principles = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/knowledge":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": m.knowledge})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/knowledge":
			var item api.NoosphereKnowledgeItem
			_ = json.NewDecoder(r.Body).Decode(&item)
			if item.ID == "" {
				item.ID = "kn-new"
			}
			m.knowledge = append([]api.NoosphereKnowledgeItem{item}, m.knowledge...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "item": item})

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/knowledge/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/noosphere/knowledge/")
			next := make([]api.NoosphereKnowledgeItem, 0, len(m.knowledge))
			for _, k := range m.knowledge {
				if k.ID != id {
					next = append(next, k)
				}
			}
			m.knowledge = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/mounts":
			m.lastMountsRealm = r.URL.Query().Get("realm_id")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": m.mounts})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/mounts":
			var mt api.NoosphereToolMount
			_ = json.NewDecoder(r.Body).Decode(&mt)
			for i := range m.mounts {
				if m.mounts[i].ID == mt.ID {
					m.mounts[i] = mt
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "mount": mt})

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/mounts/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/noosphere/mounts/")
			next := make([]api.NoosphereToolMount, 0, len(m.mounts))
			for _, mt := range m.mounts {
				if mt.ID != id {
					next = append(next, mt)
				}
			}
			m.mounts = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/connectors":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "connectors": []api.NoosphereConnectorInfo{{ID: "oa", Name: "企业 OA", Available: true}}})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/self":
			if r.URL.Query().Get("flow") == "1" {
				_ = json.NewEncoder(w).Encode(api.NoosphereSelfFlow{
					Revision: 3,
					Enabled:  true,
					Running:  false,
					Status:   "本轮思考已完成",
					LastRun:  1798416000,
					Topics: []api.NoosphereSelfFlowTopic{
						{
							ID:        "tp-1",
							Title:     "跟进 MyGo 识海五大空间体验对齐",
							RealmID:   "realm_work",
							Realm:     "工作域",
							User:      true,
							Contacted: true,
							Note:      "已同步 5 个顶栏入口，待验证拟笔代写接口。",
							Question:  "是否优先完成星图交互与推演单测？",
							Draft:     "已准备好五大空间对照清单，随时可以一起核对。",
							CheckedAt: 1798416000,
						},
						{
							ID:        "tp-2",
							Title:     "调研本地原型公式试算沙箱",
							RealmID:   "realm_work",
							Realm:     "工作域",
							Research:  true,
							Note:      "已整理方法与局限并写入书房。",
							CheckedAt: 1798415000,
						},
					},
					Released: []api.NoosphereSelfReleasedTopic{
						{ID: "tp-old", RealmID: "realm_work", Realm: "工作域", Title: "旧版临时草案", At: 1798400000},
					},
					LatestDream: &api.NoosphereSelfDream{
						ID:          "drm-1",
						Day:         "2026-12-30",
						Title:       "星图与原则的共振",
						Scene:       "夜里梦见所有红线化作金色经纬线，将零散想法收束到同一个坐标系里。",
						Whisper:     "高频复用的红线往往与关键人物节点直接相连。",
						ImageStatus: "skipped",
					},
					LatestPostcard: &api.NoosphereSelfPostcard{
						ID:          "pc-1",
						Day:         "2026-12-30",
						Destination: "京都哲学之道",
						Weather:     "晴 11°C",
						LocalTime:   "15:20",
						Happening:   "冬日古书市集",
						Title:       "水渠旁的慢节奏",
						Note:        "慢下来复盘，比急着加功能更有复利。",
						Souvenir:    "一张手绘书签",
						ImageStatus: "skipped",
					},
				})
				return
			}
			unread := 0
			for _, sm := range m.selfMessages {
				if sm.ReadAt == 0 {
					unread++
				}
			}
			_ = json.NewEncoder(w).Encode(api.NoosphereSelf{
				OK:          true,
				Revision:    3,
				Generation:  1,
				UnreadCount: unread,
				Summary:     "系统运行平稳，聚焦原生化交付。",
				Model:       "gemini-2.5-pro",
				RealmIDs:    []string{"realm_work"},
				Sources:     map[string]string{"realm_work": "工作域", "realm_life": "生活域"},
				Reflection:  &api.NoosphereSelfReflection{Understanding: "正在推进 Wave B 识海重构", Question: "是否优先完成星图交互单测？", Model: "gemini-2.5-pro"},
				Facts:       []api.NoosphereSelfFact{{Source: "个人画像", Text: "先验证再发布，极简可控。"}},
				Books: []api.NoosphereSelfBook{
					{ID: "bk-1", TopicID: "tp-2", Title: "原型公式试算笔记", Status: "已核验", CreatedAt: 1798415500, SHA256: "abc1234567890", Kept: false},
				},
				AvailableAgents: []api.NoosphereSelfAgentOption{
					{ID: "ag-codex", Name: "Codex", Kind: "codex", ConnectionID: "local"},
				},
				Activity: &api.NoosphereSelfActivity{
					Enabled:          true,
					AgentID:          "ag-codex",
					AgentKind:        "codex",
					AgentName:        "Codex",
					ApprovalMode:     "auto",
					DailyLimit:       60,
					Used:             4,
					Moods:            2,
					DailyTokenBudget: 100_000_000,
					TokensUsed:       1250000,
					Study:            true,
					Experiments:      true,
					Messaging:        true,
					Senses:           []string{"projects", "todos"},
					Topics: []api.NoosphereSelfTopic{
						{ID: "tp-1", Title: "跟进 MyGo 识海五大空间体验对齐", RealmID: "realm_work", User: true, Note: "已同步 5 个顶栏入口", Draft: "已准备好五大空间对照清单"},
						{ID: "tp-2", Title: "调研本地原型公式试算沙箱", RealmID: "realm_work", Research: true, Note: "已整理方法与局限"},
					},
					Sleep: &api.NoosphereSelfSleepView{
						Enabled:      true,
						DreamEnabled: true,
						StartHour:    2,
						EndHour:      5,
						Status:       "等待夜间窗口自动梳理",
						Dreams: []api.NoosphereSelfDream{
							{ID: "drm-1", Day: "2026-12-30", Title: "星图与原则的共振", Scene: "夜里梦见所有红线化作金色经纬线。", Whisper: "高频复用的红线往往与关键人物节点直接相连。", Seeds: []string{"星图", "红线"}},
						},
					},
					Travel: &api.NoosphereSelfTravelView{
						Enabled: true,
						Postcards: []api.NoosphereSelfPostcard{
							{ID: "pc-1", Day: "2026-12-30", Destination: "京都哲学之道", Weather: "晴 11°C", LocalTime: "15:20", Happening: "冬日古书市集", Title: "水渠旁的慢节奏", Note: "慢下来复盘，比急着加功能更有复利。", Souvenir: "一张手绘书签"},
						},
					},
				},
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/noosphere/self":
			if r.URL.Query().Get("flow") == "1" {
				_ = json.NewEncoder(w).Encode(api.NoosphereSelfFlow{Revision: 4, Enabled: true})
				return
			}
			_ = json.NewEncoder(w).Encode(api.NoosphereSelf{
				OK:         true,
				Revision:   4,
				Generation: 1,
				RealmIDs:   []string{"realm_work"},
				Sources:    map[string]string{"realm_work": "工作域", "realm_life": "生活域"},
				Activity: &api.NoosphereSelfActivity{
					Enabled:    true,
					DailyLimit: 60,
					Study:      true,
					Sleep:      &api.NoosphereSelfSleepView{Enabled: true, DreamEnabled: true, StartHour: 2, EndHour: 5},
					Travel:     &api.NoosphereSelfTravelView{Enabled: true},
				},
			})

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/self/artifacts/"):
			_ = json.NewEncoder(w).Encode(api.NoosphereStudyArtifact{
				Title:   "原型公式试算笔记",
				Kind:    "formula",
				Method:  "使用纯内存四则表达式验证边界收益曲线。",
				Limits:  "仅适用于静态参数估算，不代表线上实时流量。",
				Model:   "gemini-2.5-pro",
				Sources: []string{"工作域记忆"},
				Program: "x * 1.15 + y",
				Output:  "ok",
				Cases:   []api.NoosphereStudyCase{{Input: "10,2", Want: "13.5"}},
				Results: []string{"13.5"},
			})

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/self/artifacts/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"result": "25.0"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/style-dna":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"style_dna": api.NoosphereStyleDNAProfile{
					CoreStyle:         "简洁克制、结论先行、事实驱动",
					AvgSentenceChars:  24,
					SignaturePhrases:  []string{"先看实测数据", "守住最小改动半径"},
					ForbiddenCliches:  []string{"赋能抓手"},
					SampledUtterances: 38,
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/ghostwrite":
			var req api.NoosphereGhostwriteRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			target := req.TargetName
			if target == "" {
				target = "Alice"
			}
			_ = json.NewEncoder(w).Encode(api.NoosphereGhostwriteResponse{
				OK:         true,
				TargetName: target,
				RoleLabel:  "团队伙伴",
				StyleNotes: "已按简洁务实风格校准",
				Variants: []api.NoosphereGhostwriteVariant{
					{Tone: "crisp", Label: "直截了当", Content: target + "你好，请今天下班前同步联调结论。"},
					{Tone: "diplomatic", Label: "委婉周全", Content: target + "你好，辛苦看下联调进展，有阻塞随时拉我一起处理。"},
					{Tone: "firm", Label: "坚定立场", Content: target + "你好，这项交付节点不能再延期，请今天确认明确时间表。"},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/capsule":
			_ = json.NewEncoder(w).Encode(api.NoosphereCapsuleResponse{
				OK:             true,
				CharCount:      216,
				PrincipleCount: len(m.principles),
				MemoryCount:    len(m.memories),
				Text:           "# 识海认知胶囊\n核心红线：先跑通再扩面。",
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/vault/export":
			_ = json.NewEncoder(w).Encode(api.NoosphereVaultExportResponse{
				OK:       true,
				Format:   r.URL.Query().Get("format"),
				Markdown: "# 识海传记导出\n",
				Vault:    map[string]any{"version": 1},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/self/messages":
			if r.URL.Query().Get("summary") == "1" {
				unread := 0
				for _, sm := range m.selfMessages {
					if sm.ReadAt == 0 {
						unread++
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "unread": unread})
				return
			}
			_ = json.NewEncoder(w).Encode(api.NoosphereSelfMessagesResponse{Items: m.selfMessages})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/self/messages/read":
			var req struct {
				ID string `json:"id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			for i := range m.selfMessages {
				if m.selfMessages[i].ID == req.ID {
					m.selfMessages[i].ReadAt = 1798417000
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/self/messages/reply":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/decisions":
			_ = json.NewEncoder(w).Encode(api.NoosphereDecisionsResponse{
				OK:    true,
				Items: m.decisions,
				Stats: api.NoosphereDecisionStats{TotalDecisions: len(m.decisions), CalibratedCount: 1, AccurateCount: 1, AccuracyRate: 1.0, HasRealCalibration: true},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/decisions":
			var req api.NoosphereCreateDecisionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			dec := api.NoosphereDecisionRecord{ID: "dec-new", Title: req.Title, Verdict: req.Verdict, Outcome: "pending"}
			m.decisions = append([]api.NoosphereDecisionRecord{dec}, m.decisions...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "decision": dec})

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/decisions/") && strings.HasSuffix(r.URL.Path, "/calibrate"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/noosphere/decisions/"), "/calibrate")
			var req struct {
				Outcome string `json:"outcome"`
				Lesson  string `json:"lesson"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var out api.NoosphereDecisionRecord
			for i := range m.decisions {
				if m.decisions[i].ID == id {
					m.decisions[i].Outcome = req.Outcome
					m.decisions[i].Lesson = req.Lesson
					out = m.decisions[i]
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "decision": out})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/briefings":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": m.briefings})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/briefings/generate":
			var req api.NoosphereGenerateBriefingRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			title := req.Topic
			if title == "" {
				title = "新生成战前简报"
			}
			br := api.NoosphereBattleBriefing{ID: "br-new", Kind: req.Kind, Title: title, Summary: "自动生成的策略摘要"}
			m.briefings = append([]api.NoosphereBattleBriefing{br}, m.briefings...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "briefing": br})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/loops":
			_ = json.NewEncoder(w).Encode(m.loops)

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/loops/resolve":
			var req api.NoosphereResolveLoopRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Action == "close" {
				next := make([]api.NoosphereOpenLoop, 0)
				for _, lp := range m.loops.OwedToMe {
					if lp.ID != req.LoopID {
						next = append(next, lp)
					}
				}
				m.loops.OwedToMe = next
			}
			_ = json.NewEncoder(w).Encode(api.NoosphereResolveLoopResponse{OK: true, LoopID: req.LoopID, Action: req.Action, Closed: req.Action == "close"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/council/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": m.councilRuns})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/council/deliberate":
			var req struct {
				Prompt string `json:"prompt"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			run := api.NoosphereCouncilRun{
				ID:     "cr-new",
				Prompt: req.Prompt,
				Matrix: api.NoosphereCouncilMatrix{Verdict: "议会共识：稳步推进", AlignmentScore: 91},
			}
			m.councilRuns = append([]api.NoosphereCouncilRun{run}, m.councilRuns...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "run": run})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/dream/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": m.dreamRuns})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/dream/run":
			run := api.NoosphereDreamRun{ID: "dr-new", Trigger: "manual", CreatedProposals: 3, LatentRelationsFound: 2, Highlights: []string{"手动梦境发现新关联"}}
			m.dreamRuns = append([]api.NoosphereDreamRun{run}, m.dreamRuns...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "run": run})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(api.NoospherePreFlightListResponse{OK: true, Items: m.preflights, Total: len(m.preflights), PendingCount: 1})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight":
			var req api.NoosphereCreatePreFlightRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			pack := api.NoospherePreFlightPack{ID: "pf-new", Title: req.Title, Summary: req.Summary, AutonomyLevel: req.AutonomyLevel, Status: "pending"}
			m.preflights = append([]api.NoospherePreFlightPack{pack}, m.preflights...)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pack": pack})

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/preflight/") && strings.HasSuffix(r.URL.Path, "/act"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/noosphere/preflight/"), "/act")
			var req api.NoospherePreFlightActRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			m.lastActReq = req
			var out api.NoospherePreFlightPack
			for i := range m.preflights {
				if m.preflights[i].ID == id {
					switch {
					case req.Action == "approve":
						m.preflights[i].Status = "approved"
					case req.Action == "reject":
						m.preflights[i].Status = "rejected"
					case req.Action == "defer":
						m.preflights[i].UserDeferredAt = "2026-12-29T09:10:00Z"
						m.preflights[i].UserDeferredReason = req.UserReason
					case req.OptionID != "":
						m.preflights[i].Status = "resolved"
						m.preflights[i].ChosenOptionID = req.OptionID
						m.preflights[i].UserInput = req.UserInput
						m.preflights[i].FormValues = req.FormValues
					default:
						m.preflights[i].Status = "deferred"
					}
					out = m.preflights[i]
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pack": out})

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/preflight/") && strings.HasSuffix(r.URL.Path, "/reevaluate"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/noosphere/preflight/"), "/reevaluate")
			var req struct {
				Mode          string `json:"mode"`
				RefreshDetail bool   `json:"refresh_detail"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			m.lastReevalReq = req
			var out api.NoospherePreFlightPack
			for i := range m.preflights {
				if m.preflights[i].ID == id {
					m.preflights[i].Recommendation = "重估完成：低风险放行"
					if req.RefreshDetail {
						m.preflights[i].DetailRefreshedAt = "2026-12-29T09:12:00Z"
						m.preflights[i].DetailRefreshNote = "已从网页哨兵抓取最新流转意见"
					}
					out = m.preflights[i]
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pack": out})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(m.concierge)

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/concierge/avatar/display":
			var req struct {
				Mode   string `json:"mode"`
				Corner string `json:"corner"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			m.concierge.AvatarDisplayMode = req.Mode
			m.concierge.AvatarMiniCorner = req.Corner
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": m.concierge})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/concierge/decisions/resolve":
			var req struct {
				DecisionID string `json:"decision_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			next := make([]api.ConciergePendingDecision, 0)
			for _, d := range m.concierge.PendingDecisions {
				if d.ID != req.DecisionID {
					next = append(next, d)
				}
			}
			m.concierge.PendingDecisions = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": m.concierge})

		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			var patch api.PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			if v, ok := patch.Enabled["workspace-noosphere-avatar"]; ok {
				m.avatarOn = v
			}
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Enabled: patch.Enabled})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/todos":
			openCnt := 0
			for _, td := range m.todos {
				if td.Status != "done" {
					openCnt++
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": m.todos, "open_count": openCnt})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/todos":
			var td api.OfficeTodoItem
			_ = json.NewDecoder(r.Body).Decode(&td)
			td.ID = "td-new"
			if td.Status == "" {
				td.Status = "open"
			}
			m.todos = append([]api.OfficeTodoItem{td}, m.todos...)
			_ = json.NewEncoder(w).Encode(td)

		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/todos/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/todos/")
			var patch api.OfficeTodoPatchRequest
			_ = json.NewDecoder(r.Body).Decode(&patch)
			var out api.OfficeTodoItem
			for i := range m.todos {
				if m.todos[i].ID == id {
					if patch.Status != nil {
						m.todos[i].Status = *patch.Status
					}
					if patch.Priority != nil {
						m.todos[i].Priority = *patch.Priority
					}
					out = m.todos[i]
				}
			}
			_ = json.NewEncoder(w).Encode(out)

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/todos/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/todos/")
			next := make([]api.OfficeTodoItem, 0, len(m.todos))
			for _, td := range m.todos {
				if td.ID != id {
					next = append(next, td)
				}
			}
			m.todos = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/meetings/action-items":
			statusFilter := r.URL.Query().Get("status")
			items := make([]api.MeetingActionItem, 0, len(m.meetingActions))
			openCnt := 0
			for _, a := range m.meetingActions {
				if a.Status != "done" {
					openCnt++
				}
				if statusFilter == "" || statusFilter == "all" || a.Status == statusFilter {
					items = append(items, a)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "open_count": openCnt})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/meetings/action-items":
			var req api.MeetingActionItemPatchRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			var out api.MeetingActionItem
			for i := range m.meetingActions {
				if m.meetingActions[i].ID == req.ItemID {
					if req.Status != nil {
						m.meetingActions[i].Status = *req.Status
					}
					if req.Priority != nil {
						m.meetingActions[i].Priority = *req.Priority
					}
					if req.Text != nil {
						m.meetingActions[i].Text = *req.Text
					}
					out = m.meetingActions[i]
				}
			}
			_ = json.NewEncoder(w).Encode(out)

		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/meetings/action-items":
			id := r.URL.Query().Get("item_id")
			next := make([]api.MeetingActionItem, 0, len(m.meetingActions))
			for _, a := range m.meetingActions {
				if a.ID != id {
					next = append(next, a)
				}
			}
			m.meetingActions = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/schedules":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": m.schedules})

		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/schedules/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/schedules/")
			var patch api.SessionSchedulePatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			var out api.SessionSchedule
			for i := range m.schedules {
				if m.schedules[i].ID == id {
					if patch.Enabled != nil {
						m.schedules[i].Enabled = *patch.Enabled
					}
					out = m.schedules[i]
				}
			}
			_ = json.NewEncoder(w).Encode(out)

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/schedules/") && strings.HasSuffix(r.URL.Path, "/run"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/schedules/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/schedules/")
			next := make([]api.SessionSchedule, 0, len(m.schedules))
			for _, s := range m.schedules {
				if s.ID != id {
					next = append(next, s)
				}
			}
			m.schedules = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			_ = json.NewEncoder(w).Encode(api.Command{ID: "cmd-1", State: "done"})

		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
}

func waitForCondition(t *testing.T, st *state.Store, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	ch := make(chan struct{}, 16)
	unsub := st.Subscribe(func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	})
	defer unsub()

	deadline := time.After(4 * time.Second)
	for {
		tt.Frame()
		if cond() {
			return
		}
		select {
		case <-ch:
		case <-time.After(15 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
		}
	}
}

func assertCleanSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects: %v", se)
	}
}

func makePageTester(t *testing.T, st *state.Store, page *noosphere.Page, w, h float32) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		page.View()
	}, w, h)
	t.Cleanup(func() {
		assertCleanSignals(t, tt)
		tt.Close()
	})
	return tt
}

func makeInboxTester(t *testing.T, st *state.Store, inbox *noosphere.InboxPage, w, h float32) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		inbox.View()
	}, w, h)
	t.Cleanup(func() {
		assertCleanSignals(t, tt)
		tt.Close()
	})
	return tt
}

func TestNoospherePagePulseAndAvatarLightDark(t *testing.T) {
	mb := newMockBackend()
	srv := mb.server()
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Sessions[api.ScopeKey("ag-agy", "s-noo-live")] = api.Session{
			ID: "s-noo-live", AgentID: "ag-agy", Title: "识海架构主会话", Workspace: "/ws/noosphere-realms/work",
		}
	})

	openCh := make(chan [2]string, 2)
	backCalled := false
	page := noosphere.NewPage(st, client, noosphere.PageCallbacks{
		OnOpenSession: func(agentID, sessionID string) { openCh <- [2]string{agentID, sessionID} },
		OnBackToChat:  func() { backCalled = true },
	})

	tt := makePageTester(t, st, page, 1280, 1220)

	// Wait for overview + schedule radar + loops + briefings to load
	waitForCondition(t, st, tt, "pulse overview loaded", func() bool {
		return tt.HasText("Luwei") && tt.HasText("新增发布红线") && tt.HasText("Wave B 联合走查") && tt.HasText("等待接口联调反馈")
	})

	// Verify exact 5 spaces + right actions + Web-aligned Pulse sections & 4 Open Loop tabs
	for _, want := range []string{"总览", "分身", "推演", "脉络", "准则", "快速记录", "识海对话", "刷新", "待对方交付", "待我跟进", "停滞预警", "委派知情", "待收入识海", "会前简报", "跨域日程防冲突", "决策记录与一致率", "工具挂载中心"} {
		if !tt.HasText(want) {
			t.Fatalf("pulse view missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Verify Light vs Dark theme pixel difference
	lightPx := tt.Image().RGBAAt(12, 80)
	st.SetDark(true)
	tt.Frame()
	darkPx := tt.Image().RGBAAt(12, 80)
	if lightPx == darkPx {
		t.Fatalf("expected distinct Light/Dark pixels in NoospherePage, both %v", lightPx)
	}
	st.SetDark(false)
	tt.Frame()

	// Switch Open Loop tabs & close loop
	if err := tt.Click("待我跟进"); err != nil {
		t.Fatalf("click 待我跟进: %v", err)
	}
	if err := tt.Click("待对方交付"); err != nil {
		t.Fatalf("click 待对方交付: %v", err)
	}
	if err := tt.Click("标记闭环"); err != nil {
		t.Fatalf("click 标记闭环: %v", err)
	}
	waitForCondition(t, st, tt, "open loop closed", func() bool {
		return mb.count("POST /api/v1/noosphere/loops/resolve") >= 1
	})

	// Resolve single proposal inline (收入识海)
	if err := tt.Click("收入识海"); err != nil {
		t.Fatalf("click 收入识海: %v", err)
	}
	waitForCondition(t, st, tt, "single proposal resolved", func() bool {
		return mb.count("POST /api/v1/noosphere/proposals/resolve") >= 1
	})

	// Quick Memory Capture via topbar drawer
	if err := tt.Click("快速记录"); err != nil {
		t.Fatalf("open quick capture drawer: %v", err)
	}
	if err := tt.Click("记下一条判断、承诺、洞察或备忘…"); err != nil {
		t.Fatalf("focus quick capture content: %v", err)
	}
	tt.Type("新记忆验证")
	if err := tt.Click("记入识海"); err != nil {
		t.Fatalf("click 记入识海: %v", err)
	}
	waitForCondition(t, st, tt, "capture memory api hit", func() bool {
		return mb.count("POST /api/v1/noosphere/capture") >= 1
	})

	// Trigger Assimilate (同步记忆)
	if err := tt.Click("同步记忆"); err != nil {
		t.Fatalf("click 同步记忆: %v", err)
	}
	waitForCondition(t, st, tt, "assimilate api hit", func() bool {
		return mb.count("POST /api/v1/noosphere/assimilate") >= 1
	})

	// Click 识海对话 & 返回对话
	if err := tt.Click("识海对话"); err != nil {
		t.Fatalf("click 识海对话: %v", err)
	}
	select {
	case got := <-openCh:
		if got[0] != "ag-agy" || got[1] != "s-noo-live" {
			t.Fatalf("unexpected open session %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for OnOpenSession")
	}

	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("click 返回对话: %v", err)
	}
	if !backCalled {
		t.Fatalf("expected OnBackToChat callback")
	}
}

func TestNoospherePageConstellationCanvasAndInspector(t *testing.T) {
	mb := newMockBackend()
	srv := mb.server()
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Noosphere.ActiveRealmID = "realm_work"
	})
	st.Navigate(state.RouteNoosphere, state.NoosphereTabConstellation)

	page := noosphere.NewPage(st, client, noosphere.PageCallbacks{})
	tt := makePageTester(t, st, page, 1280, 820)

	// Wait for entities to load in single-realm 4-semantic-layer mode
	waitForCondition(t, st, tt, "constellation loaded", func() bool {
		return tt.HasText("核心 / 目标层 (1)") && tt.HasText("人物 / 组织层 (1)") && tt.HasText("项目 / 事项层 (1)") && tt.HasText("系统 / 资产层 (1)")
	})

	// Verify GPU canvas actually drew non-uniform pixels (strata, arcs, nodes) in both Light & Dark themes
	canvasRect, ok := tt.Find("分层脉络画布")
	if !ok || canvasRect.W < 200 || canvasRect.H < 200 {
		t.Fatalf("expected valid canvas rect, got ok=%v rect=%+v", ok, canvasRect)
	}
	countUniqueColors := func() int {
		img := tt.Image()
		seen := make(map[color.RGBA]struct{})
		x0, y0 := int(canvasRect.X)+10, int(canvasRect.Y)+10
		x1, y1 := int(canvasRect.X+canvasRect.W)-10, int(canvasRect.Y+canvasRect.H)-10
		for y := y0; y < y1; y += 6 {
			for x := x0; x < x1; x += 6 {
				seen[img.RGBAAt(x, y)] = struct{}{}
			}
		}
		return len(seen)
	}
	if uniqLight := countUniqueColors(); uniqLight < 5 {
		t.Fatalf("expected rich GPU canvas drawing in Light theme, only %d unique colors", uniqLight)
	}
	st.SetDark(true)
	tt.Frame()
	if uniqDark := countUniqueColors(); uniqDark < 5 {
		t.Fatalf("expected rich GPU canvas drawing in Dark theme, only %d unique colors", uniqDark)
	}
	st.SetDark(false)
	tt.Frame()

	// Switch to 平面 2D mode -> IsSelf anchor is guaranteed at exact canvas center -> click directly on canvas node!
	if err := tt.Click("平面 2D"); err != nil {
		t.Fatalf("switch to 2D mode: %v", err)
	}
	tt.Frame()

	// Test wheel zoom & drag pan on canvas
	cx := canvasRect.X + canvasRect.W/2
	cy := canvasRect.Y + canvasRect.H/2
	tt.Wheel(ui.Point{X: cx, Y: cy}, 0, -40, false, 0)
	tt.Frame()
	if !tt.HasText("114%") {
		t.Fatalf("expected wheel zoom to update zoom badge to 114%%; texts=%v", tt.Texts())
	}
	if err := tt.Click("重置视图"); err != nil {
		t.Fatalf("click 重置视图: %v", err)
	}
	tt.Frame()
	if !tt.HasText("100%") {
		t.Fatalf("expected reset view back to 100%%")
	}

	// Click directly on projected Self node at canvas center -> inspector opens with node details & relations!
	tt.ClickAt(ui.Point{X: cx, Y: cy})
	tt.Frame()
	if !tt.HasText("概述") || !tt.HasText("核心锚点") || !tt.HasText("围绕此节点推演") {
		t.Fatalf("expected canvas click to select 本人锚点 in inspector; texts=%v", tt.Texts())
	}

	// Quick Add Relation from selected node + Delete Relation
	if err := tt.Click("添加连线"); err != nil {
		t.Fatalf("click 添加连线: %v", err)
	}
	if err := tt.Click("终点: 选择节点"); err != nil {
		t.Fatalf("open rel target menu: %v", err)
	}
	if err := tt.ChooseMenuItem("Alice"); err != nil {
		t.Fatalf("choose Alice target: %v", err)
	}
	if err := tt.Click("关系标签（如：负责 / 协作）"); err != nil {
		t.Fatalf("focus rel label: %v", err)
	}
	tt.Type("协作伙伴")
	if err := tt.Click("建立连线"); err != nil {
		t.Fatalf("click 建立连线: %v", err)
	}
	waitForCondition(t, st, tt, "relation created", func() bool {
		return mb.count("POST /api/v1/noosphere/relations") >= 1 && tt.HasText("删除关系 协作伙伴")
	})
	if err := tt.Click("删除关系 协作伙伴"); err != nil {
		t.Fatalf("click 删除关系 协作伙伴: %v", err)
	}
	waitForCondition(t, st, tt, "relation deleted", func() bool {
		return mb.count("DELETE /api/v1/noosphere/relations") >= 1
	})

	// Drag to pan canvas (must not panic and must shift view)
	tt.Press(ui.Point{X: cx + 80, Y: cy + 40}, 0)
	tt.MoveTo(ui.Point{X: cx + 130, Y: cy + 70})
	tt.Release(ui.Point{X: cx + 130, Y: cy + 70})
	tt.Frame()

	// Switch back to 3D stratified & toggle a layer
	if err := tt.Click("3D 分层"); err != nil {
		t.Fatalf("switch back to 3D: %v", err)
	}
	if err := tt.Click("图层 · 系统 / 资产层"); err != nil {
		t.Fatalf("toggle layer: %v", err)
	}

	// Test Panoramic multi-realm layer layout via Realm Selector
	if err := tt.Click("领域 · 工作域"); err != nil {
		t.Fatalf("open realm selector: %v", err)
	}
	if err := tt.ChooseMenuItem("全域"); err != nil {
		t.Fatalf("choose 全域: %v", err)
	}
	waitForCondition(t, st, tt, "panoramic realm strata rendered", func() bool {
		return tt.HasText("核心锚点 (1)") && tt.HasText("工作域 (3)") && tt.HasText("生活域 (1)")
	})

	// Quick Add Entity
	if err := tt.Click("新建节点"); err != nil {
		t.Fatalf("open add entity bar: %v", err)
	}
	if err := tt.Click("实体名称（如：Astrorder）"); err != nil {
		t.Fatalf("focus entity name: %v", err)
	}
	tt.Type("新星节点")
	if err := tt.Click("创建实体"); err != nil {
		t.Fatalf("click 创建实体: %v", err)
	}
	waitForCondition(t, st, tt, "entity created", func() bool {
		return mb.count("POST /api/v1/noosphere/entities") >= 1 && tt.HasText("删除节点") && tt.HasText("新星节点")
	})

	// Delete the newly created (and auto-selected) entity
	if err := tt.Click("删除节点"); err != nil {
		t.Fatalf("click 删除节点: %v", err)
	}
	waitForCondition(t, st, tt, "entity deleted", func() bool {
		return mb.count("DELETE /api/v1/noosphere/entities") >= 1
	})
}

func TestNoospherePageCodexSplitView(t *testing.T) {
	mb := newMockBackend()
	srv := mb.server()
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabCodex)

	page := noosphere.NewPage(st, client, noosphere.PageCallbacks{})
	tt := makePageTester(t, st, page, 1280, 900)

	waitForCondition(t, st, tt, "codex split view loaded", func() bool {
		return tt.HasText("先跑通再扩面") && tt.HasText("Wave A 验收通过") && tt.HasText("MyGo 发布检查 SOP") && tt.HasText("财务采购单")
	})

	// Dark theme smoke check & exact category labels
	st.SetDark(true)
	tt.Frame()
	for _, want := range []string{"核心准则", "记忆时间轴", "经验库 (L2)", "工具挂载中心", "红线", "启发式", "边界", "语态", "价值观"} {
		if !tt.HasText(want) {
			t.Fatalf("codex dark theme missing %q; texts=%v", want, tt.Texts())
		}
	}
	st.SetDark(false)
	tt.Frame()

	// Add a Principle
	if err := tt.Click("新建准则"); err != nil {
		t.Fatalf("click 新建准则: %v", err)
	}
	if err := tt.Click("准则标题（如：任何对外报价须经书面确认）"); err != nil {
		t.Fatalf("focus principle title: %v", err)
	}
	tt.Type("代码必须简洁")
	if err := tt.Click("保存准则"); err != nil {
		t.Fatalf("click 保存准则: %v", err)
	}
	waitForCondition(t, st, tt, "principle created", func() bool {
		return mb.count("POST /api/v1/noosphere/principles") >= 1
	})

	// Switch to 记忆与知识 tab -> Add Knowledge item & Update/Delete Memory
	if err := tt.Click("记忆与知识"); err != nil {
		t.Fatalf("switch to 记忆与知识: %v", err)
	}
	if err := tt.Click("新建经验"); err != nil {
		t.Fatalf("click 新建经验: %v", err)
	}
	if err := tt.Click("经验标题（如：WASM 构建环境变量检查清单）"); err != nil {
		t.Fatalf("focus knowledge title: %v", err)
	}
	tt.Type("Braun 色彩规范")
	if err := tt.Click("保存经验"); err != nil {
		t.Fatalf("click 保存经验: %v", err)
	}
	waitForCondition(t, st, tt, "knowledge upserted", func() bool {
		return mb.count("POST /api/v1/noosphere/knowledge") >= 1
	})

	// Update Memory (UpdateNoosphereMemory) & Delete Memory (DeleteNoosphereMemory)
	if err := tt.Click("编辑记忆 Wave A 验收通过"); err != nil {
		t.Fatalf("click 编辑记忆: %v", err)
	}
	if err := tt.Click("保存记忆"); err != nil {
		t.Fatalf("click 保存记忆: %v", err)
	}
	waitForCondition(t, st, tt, "memory updated", func() bool {
		return mb.count("PUT /api/v1/noosphere/memories") >= 1 && !tt.HasText("保存记忆")
	})
	tt.Frame()
	if err := tt.Click("删除记忆 Wave A 验收通过"); err != nil {
		t.Fatalf("click 删除记忆: %v", err)
	}
	waitForCondition(t, st, tt, "memory deleted", func() bool {
		return mb.count("DELETE /api/v1/noosphere/memories") >= 1
	})
	if err := tt.Click("删除经验 MyGo 发布检查 SOP"); err != nil {
		t.Fatalf("click 删除经验: %v", err)
	}
	waitForCondition(t, st, tt, "knowledge deleted", func() bool {
		return mb.count("DELETE /api/v1/noosphere/knowledge/kn-1") >= 1
	})

	// Switch to 核心准则 & delete principle
	if err := tt.Click("核心准则"); err != nil {
		t.Fatalf("switch to 核心准则: %v", err)
	}
	if err := tt.Click("删除准则 先跑通再扩面"); err != nil {
		t.Fatalf("click 删除准则: %v", err)
	}
	waitForCondition(t, st, tt, "principle deleted", func() bool {
		return mb.count("DELETE /api/v1/noosphere/principles") >= 1
	})

	// Switch to 工具挂载 & toggle mount
	if err := tt.Click("工具挂载"); err != nil {
		t.Fatalf("switch to 工具挂载: %v", err)
	}
	if err := tt.Click("停用挂载 财务采购单"); err != nil {
		t.Fatalf("click 停用挂载: %v", err)
	}
	waitForCondition(t, st, tt, "mount toggled", func() bool {
		return mb.count("POST /api/v1/noosphere/mounts") >= 1
	})
}

func TestNoospherePageSelfChamberCouncilAndDream(t *testing.T) {
	mb := newMockBackend()
	srv := mb.server()
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabSelf)

	page := noosphere.NewPage(st, client, noosphere.PageCallbacks{})
	tt := makePageTester(t, st, page, 1280, 1100)

	// 1. Flow / Self Digital Twin space (1:1 Mindstream 5 sub-tabs: 心流与惦记 / 梦境与游历 / 自我认识 / 私人书房 / 边界设置)
	waitForCondition(t, st, tt, "flow digital twin loaded", func() bool {
		return tt.HasText("数字分身在线") &&
			tt.HasText("心流与惦记") &&
			tt.HasText("梦境与游历") &&
			tt.HasText("自我认识") &&
			tt.HasText("私人书房") &&
			tt.HasText("边界设置") &&
			tt.HasText("跟进 MyGo 识海五大空间体验对齐") &&
			tt.HasText("想和你聊聊 · 1") &&
			tt.HasText("已经放下 · 1")
	})

	// Open 识海消息 modal from Hero right actions & send a reply
	if err := tt.Click("识海消息"); err != nil {
		t.Fatalf("click 识海消息: %v", err)
	}
	waitForCondition(t, st, tt, "self inbox modal opened", func() bool {
		return tt.HasText("晨间自省提醒") && tt.HasText("发送回复")
	})
	if err := tt.Click("回复「晨间自省提醒」…"); err != nil {
		t.Fatalf("focus inbox reply input: %v", err)
	}
	tt.Type("已确认关联")
	if err := tt.Click("发送回复"); err != nil {
		t.Fatalf("click 发送回复: %v", err)
	}
	waitForCondition(t, st, tt, "self message replied", func() bool {
		return mb.count("POST /api/v1/noosphere/self/messages/reply") >= 1
	})
	if err := tt.Click("关闭识海消息"); err != nil {
		t.Fatalf("close self inbox modal: %v", err)
	}

	// Switch to 梦境与游历 sub-tab & trigger 立即做个梦
	if err := tt.Click("梦境与游历"); err != nil {
		t.Fatalf("switch to 梦境与游历: %v", err)
	}
	waitForCondition(t, st, tt, "life gallery visible", func() bool {
		return tt.HasText("游历明信片册") && tt.HasText("梦境手记画卷") && tt.HasText("《水渠旁的慢节奏》") && tt.HasText("《星图与原则的共振》")
	})
	if err := tt.Click("立即做个梦"); err != nil {
		t.Fatalf("click 立即做个梦: %v", err)
	}
	waitForCondition(t, st, tt, "dream_now dispatched", func() bool {
		return mb.count("PATCH /api/v1/noosphere/self") >= 1
	})

	// Switch to 自我认识 sub-tab
	if err := tt.Click("自我认识"); err != nil {
		t.Fatalf("switch to 自我认识: %v", err)
	}
	waitForCondition(t, st, tt, "self profile visible", func() bool {
		return tt.HasText("自我认识与试想") && tt.HasText("长期反思")
	})

	// Switch to 私人书房 sub-tab & inspect artifact reader + 本机试跑
	if err := tt.Click("私人书房"); err != nil {
		t.Fatalf("switch to 私人书房: %v", err)
	}
	waitForCondition(t, st, tt, "study shelf visible", func() bool {
		return tt.HasText("私人书房") && tt.HasText("允许自主研究和创作")
	})

	// Switch to 边界设置 sub-tab
	if err := tt.Click("边界设置"); err != nil {
		t.Fatalf("switch to 边界设置: %v", err)
	}
	waitForCondition(t, st, tt, "boundaries ledger visible", func() bool {
		return tt.HasText("心绪与主动边界") && tt.HasText("共享域与感知边界") && tt.HasText("代次与重置")
	})

	// 2. Switch to dedicated 推演 (CouncilSpace) -> test all 3 sub-modes: 智囊推演 / 拟笔代写 / 决策账本
	if err := tt.Click("推演"); err != nil {
		t.Fatalf("switch to council tab: %v", err)
	}
	waitForCondition(t, st, tt, "council space loaded", func() bool {
		return tt.HasText("智囊推演") && tt.HasText("拟笔代写") && tt.HasText("决策账本") && tt.HasText("是否保留 GlanceBar 向下兼容？")
	})

	st.SetDark(true)
	tt.Frame()
	if err := tt.Click("描述你正在权衡的决策议题、约束条件与备选方案…"); err != nil {
		t.Fatalf("focus council prompt: %v", err)
	}
	tt.Type("是否发布 Beta")
	if err := tt.Click("仅本地推演"); err != nil {
		t.Fatalf("click 仅本地推演: %v", err)
	}
	waitForCondition(t, st, tt, "council deliberated", func() bool {
		return mb.count("POST /api/v1/noosphere/council/deliberate") >= 1 && tt.HasText("议会共识：稳步推进")
	})
	st.SetDark(false)
	tt.Frame()

	// Mode 2: 拟笔代写 (Ghostwrite API)
	if err := tt.Click("拟笔代写"); err != nil {
		t.Fatalf("switch to ghostwrite: %v", err)
	}
	waitForCondition(t, st, tt, "style dna loaded", func() bool {
		return tt.HasText("简洁克制、结论先行、事实驱动")
	})
	if err := tt.Click("写出你的核心意图、不能退让的底线，以及希望对方明确答复的事项…"); err != nil {
		t.Fatalf("focus ghostwrite intent: %v", err)
	}
	tt.Type("提醒今天下班前给接口联调结论")
	if err := tt.Click("生成 3 版草稿"); err != nil {
		t.Fatalf("click 生成 3 版草稿: %v", err)
	}
	waitForCondition(t, st, tt, "ghostwrite generated", func() bool {
		return mb.count("POST /api/v1/noosphere/ghostwrite") >= 1 && tt.HasText("直截了当") && tt.HasText("委婉周全") && tt.HasText("坚定立场")
	})

	// Mode 3: 决策账本 (Decision Ledger & Calibration)
	if err := tt.Click("决策账本"); err != nil {
		t.Fatalf("switch to decisions: %v", err)
	}
	waitForCondition(t, st, tt, "decision ledger visible", func() bool {
		return tt.HasText("采用 MyGo 原生绘制星图") && tt.HasText("待复盘") && tt.HasText("已闭环")
	})
	if err := tt.Click("开始复盘"); err != nil {
		t.Fatalf("click 开始复盘: %v", err)
	}
	if err := tt.Click("判断准确"); err != nil {
		t.Fatalf("click 判断准确: %v", err)
	}
	waitForCondition(t, st, tt, "decision calibrated", func() bool {
		return mb.count("POST /api/v1/noosphere/decisions/dec-1/calibrate") >= 1
	})
}

func TestNoospherePagePreFlight(t *testing.T) {
	mb := newMockBackend()
	srv := mb.server()
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabPreFlight)

	page := noosphere.NewPage(st, client, noosphere.PageCallbacks{})
	tt := makePageTester(t, st, page, 1280, 1220)

	waitForCondition(t, st, tt, "preflight list loaded", func() bool {
		return tt.HasText("批准生产集群扩容申请") && tt.HasText("触发红线：单次费用超过预算红线")
	})

	// Reevaluate PreFlight
	if err := tt.Click("重审"); err != nil {
		t.Fatalf("click 重审: %v", err)
	}
	waitForCondition(t, st, tt, "preflight reevaluated", func() bool {
		return mb.count("POST /api/v1/noosphere/preflight/pf-1/reevaluate") >= 1 && tt.HasText("重估完成：低风险放行")
	})

	// Approve PreFlight (redline card uses "仍批准放行")
	if err := tt.Click("仍批准放行"); err != nil {
		t.Fatalf("click 仍批准放行: %v", err)
	}
	waitForCondition(t, st, tt, "preflight approved", func() bool {
		return mb.count("POST /api/v1/noosphere/preflight/pf-1/act") >= 1 && tt.HasText("已批准")
	})

	// Create new PreFlight in Dark theme
	st.SetDark(true)
	tt.Frame()
	if err := tt.Click("新建研判"); err != nil {
		t.Fatalf("open new preflight form: %v", err)
	}
	if err := tt.Click("预审标题（例如：批准供应商采购合同）"); err != nil {
		t.Fatalf("focus preflight title: %v", err)
	}
	tt.Type("上线新版本校验")
	if err := tt.Click("提交预审"); err != nil {
		t.Fatalf("click 提交预审: %v", err)
	}
	waitForCondition(t, st, tt, "preflight created", func() bool {
		return mb.count("POST /api/v1/noosphere/preflight") >= 1 && tt.HasText("上线新版本校验")
	})
}

func TestActionInboxPageLightDarkAndTriage(t *testing.T) {
	mb := newMockBackend()
	srv := mb.server()
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	// Enable Noosphere & Avatar explicitly in this triage test so concierge decisions & preflights load.
	st.SetEnabledPlugins(map[string]bool{
		"workspace-meetings":         true,
		"workspace-noosphere":        true,
		"workspace-noosphere-avatar": true,
	})
	st.Update(func(s *state.State) {
		// Seed 1 visible live running session + 2 archived/ephemeral running sessions to verify accurate running count.
		s.Sessions["ag-agy::s-live"] = api.Session{ID: "s-live", AgentID: "ag-agy", Title: "活跃开发会话", Status: "running"}
		s.Sessions["ag-agy::s-arch"] = api.Session{ID: "s-arch", AgentID: "ag-agy", Title: "已归档旧会话", Status: "running", Archived: true}
		s.Sessions["ag-agy::s-ephem"] = api.Session{ID: "s-ephem", AgentID: "ag-agy", Title: "后台冒烟", Status: "running", Ephemeral: true}
		s.Approvals["ap-1"] = api.Approval{
			ID:        "ap-1",
			AgentID:   "ag-agy",
			SessionID: "s-ap-1",
			Title:     "执行数据库迁移脚本",
			Detail:    "migrate_v2.sql",
			State:     "pending",
		}
	})

	var openedAgent, openedSession string
	inbox := noosphere.NewInboxPage(st, client, func(agentID, sessionID string) {
		openedAgent, openedSession = agentID, sessionID
	})

	tt := makeInboxTester(t, st, inbox, 1280, 960)

	waitForCondition(t, st, tt, "inbox loaded", func() bool {
		return tt.HasText("待办与决策中心") &&
			tt.HasText("执行数据库迁移脚本") &&
			tt.HasText("允许自动整理邮件附件") &&
			tt.HasText("完成识海分层画布单测") &&
			tt.HasText("核对多端待办筛选一致性") &&
			tt.HasText("生产接口延迟巡检")
	})

	// Strict 1:1 ActionInboxView.tsx invariants on default "全部" tab:
	// 1. Completed todos and completed meeting action items MUST NOT appear on "全部"!
	if tt.HasText("归档历史设计文档") {
		t.Fatalf("completed todo must NOT appear on default 全部 tab; texts=%v", tt.Texts())
	}
	if tt.HasText("已关闭旧版会议行动项") {
		t.Fatalf("completed meeting action item must NOT appear on default 全部 tab; texts=%v", tt.Texts())
	}
	// 2. Normal recurring schedules MUST NOT appear on "全部" (only patrol anomaly alerts pin to 全部)!
	if tt.HasText("每日构建巡检") {
		t.Fatalf("normal schedule must NOT appear on default 全部 tab; texts=%v", tt.Texts())
	}
	// 3. Running count must exclude archived & ephemeral sessions (1, never 3)!
	if !tt.HasText("1 个后台运行中") {
		t.Fatalf("expected accurate running count '1 个后台运行中'; texts=%v", tt.Texts())
	}

	// Verify Light vs Dark theme pixel distinction
	lightBg := tt.Image().RGBAAt(10, 70)
	st.SetDark(true)
	tt.Frame()
	darkBg := tt.Image().RGBAAt(10, 70)
	if lightBg == darkBg {
		t.Fatalf("expected distinct Light/Dark pixels in InboxPage, both %v", lightBg)
	}
	st.SetDark(false)
	tt.Frame()

	// Jump to session from pending approval
	if err := tt.Click("查看会话"); err != nil {
		t.Fatalf("click 查看会话: %v", err)
	}
	if openedAgent != "ag-agy" || openedSession != "s-ap-1" {
		t.Fatalf("expected onOpenSession(ag-agy, s-ap-1), got (%q, %q)", openedAgent, openedSession)
	}

	// Approve agent approval
	if err := tt.Click("允许执行"); err != nil {
		t.Fatalf("click 允许执行: %v", err)
	}
	waitForCondition(t, st, tt, "approval command posted", func() bool {
		return mb.count("POST /api/v1/commands") >= 1
	})

	// Resolve Concierge Self Decision
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("click 批准: %v", err)
	}
	waitForCondition(t, st, tt, "concierge decision resolved", func() bool {
		return mb.count("POST /api/v1/concierge/decisions/resolve") >= 1
	})

	// Quick Add Todo
	if err := tt.Click("新增个人待办"); err != nil {
		t.Fatalf("focus quick add todo: %v", err)
	}
	tt.Type("发布 M2 测试报告")
	if err := tt.Click("添加"); err != nil {
		t.Fatalf("click 添加: %v", err)
	}
	waitForCondition(t, st, tt, "todo created", func() bool {
		return mb.count("POST /api/v1/todos") >= 1 && tt.HasText("发布 M2 测试报告")
	})

	// Toggle todo done via checkbox -> disappears from open view!
	if err := tt.Click("完成待办 完成识海分层画布单测"); err != nil {
		t.Fatalf("click todo checkbox: %v", err)
	}
	waitForCondition(t, st, tt, "todo patched and hidden from all", func() bool {
		return mb.count("PATCH /api/v1/todos/td-1") >= 1 && !tt.HasText("完成识海分层画布单测")
	})

	// Delete todo
	if err := tt.Click("删除待办 发布 M2 测试报告"); err != nil {
		t.Fatalf("click 删除待办: %v", err)
	}
	waitForCondition(t, st, tt, "todo deleted", func() bool {
		return mb.count("DELETE /api/v1/todos/td-new") >= 1
	})

	// Switch to 会议行动项 tab, verify open meeting action item, and complete it
	if err := tt.Click("会议行动项 (1)"); err != nil {
		t.Fatalf("click 会议行动项 filter: %v", err)
	}
	if !tt.HasText("核对多端待办筛选一致性") {
		t.Fatalf("expected open meeting action item under 会议行动项; texts=%v", tt.Texts())
	}
	if err := tt.Click("完成会议行动项 核对多端待办筛选一致性"); err != nil {
		t.Fatalf("click meeting action checkbox: %v", err)
	}
	waitForCondition(t, st, tt, "meeting action patched", func() bool {
		return mb.count("PATCH /api/v1/meetings/action-items") >= 1
	})

	// Switch to 定时提醒 tab -> normal schedule appears here; toggle enabled, run now, and delete
	if err := tt.Click("定时提醒 (2)"); err != nil {
		t.Fatalf("click 定时提醒 filter: %v", err)
	}
	if !tt.HasText("每日构建巡检") {
		t.Fatalf("expected normal schedule under 定时提醒 tab; texts=%v", tt.Texts())
	}
	if err := tt.Click("开关定时提醒 每日构建巡检"); err != nil {
		t.Fatalf("toggle schedule: %v", err)
	}
	waitForCondition(t, st, tt, "schedule patched", func() bool {
		return mb.count("PATCH /api/v1/schedules/sch-1") >= 1
	})
	if err := tt.Click("立即执行"); err != nil {
		t.Fatalf("click 立即执行: %v", err)
	}
	waitForCondition(t, st, tt, "schedule triggered", func() bool {
		return mb.count("POST /api/v1/schedules/sch-alert/run") >= 1 || mb.count("POST /api/v1/schedules/sch-1/run") >= 1
	})
	if err := tt.Click("删除任务 每日构建巡检"); err != nil {
		t.Fatalf("click 删除任务: %v", err)
	}
	waitForCondition(t, st, tt, "schedule deleted", func() bool {
		return mb.count("DELETE /api/v1/schedules/sch-1") >= 1
	})

	// Verify 已完成 tab renders BOTH completed personal todos and completed meeting action items with 恢复未完成
	if err := tt.Click("已完成 (4)"); err != nil {
		t.Fatalf("click 已完成 filter: %v", err)
	}
	if !tt.HasText("归档历史设计文档") || !tt.HasText("已关闭旧版会议行动项") || !tt.HasText("恢复未完成") {
		t.Fatalf("expected completed personal & meeting items with 恢复未完成 under 已完成 filter; texts=%v", tt.Texts())
	}
}

func TestGlanceBarSubViewNavigation(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveView = state.NoosphereTabPulse
		s.Noosphere.Glance = api.NoosphereGlance{
			ActiveRealmID:   "realm_work",
			ActiveRealmName: "工作域",
			PendingCount:    2,
			MemoryCount:     8,
			PrincipleCount:  4,
			GeneratedAt:     "now",
		}
	})

	bar := noosphere.NewGlanceBar(st, nil, nil)
	tt := ui.NewTester(makeGlanceView(st, bar), 1020, 120)
	t.Cleanup(tt.Close)

	if err := tt.Click("识海·脉络"); err != nil {
		t.Fatalf("click 识海·脉络: %v", err)
	}
	route, sub := st.CurrentRoute()
	if route != state.RouteNoosphere || sub != state.NoosphereTabConstellation {
		t.Fatalf("expected (noosphere, constellation), got (%q, %q)", route, sub)
	}

	if err := tt.Click("识海·预审"); err != nil {
		t.Fatalf("click 识海·预审: %v", err)
	}
	route, sub = st.CurrentRoute()
	if route != state.RouteNoosphere || sub != state.NoosphereTabPreFlight {
		t.Fatalf("expected (noosphere, preflight), got (%q, %q)", route, sub)
	}
}

func TestNoosphereConstellationDense87NodeSnapshot(t *testing.T) {
	realms := []api.NoosphereRealm{
		{ID: "realm_work", Slug: "work", Name: "工作", Subtitle: "研发与组织协作", Accent: "cobalt"},
		{ID: "realm_invest", Slug: "invest", Name: "个人投资", Subtitle: "资产与配置", Accent: "mustard"},
		{ID: "realm_life", Slug: "life", Name: "生活", Subtitle: "家庭与个人空间", Accent: "teal"},
	}
	entities := make([]api.NoosphereEntity, 0, 87)
	relations := make([]api.NoosphereRelation, 0, 110)

	// 3 Core Anchor nodes
	entities = append(entities,
		api.NoosphereEntity{ID: "self-main", RealmID: "realm_work", Name: "郭路伟", Kind: "person", Importance: 5, IsSelf: true, Summary: "本人核心锚点"},
		api.NoosphereEntity{ID: "self-alt-1", RealmID: "realm_work", Name: "个人原则体系", Kind: "goal", Importance: 4, IsSelf: true},
		api.NoosphereEntity{ID: "self-alt-2", RealmID: "realm_life", Name: "长期健康节律", Kind: "habit", Importance: 4, IsSelf: true},
	)

	// 71 Work nodes across realistic kinds
	workKinds := []string{"person", "person", "org", "project", "system", "asset", "concept"}
	workNames := []string{
		"国联证券", "数字国联 APP", "Magpie LLM 网关", "星序 Astrorder", "K8s Local Cluster",
		"公共数据平台", "智能投顾引擎", "数据实时同步", "研发效能中心", "合规风控审批",
		"黄娟", "孙刘林", "范中阳", "沈其瑶", "张燕鹏", "滴普-徐兴", "运维调度台",
	}
	for i := 0; i < 71; i++ {
		id := fmt.Sprintf("w-%02d", i)
		name := fmt.Sprintf("工作节点-%02d", i+1)
		if i < len(workNames) {
			name = workNames[i]
		}
		imp := 2 + (i % 4)
		if i < 8 {
			imp = 5
		} else if i < 20 {
			imp = 4
		}
		entities = append(entities, api.NoosphereEntity{
			ID:         id,
			RealmID:    "realm_work",
			Name:       name,
			Kind:       workKinds[i%len(workKinds)],
			Importance: imp,
		})
		if i < 12 {
			relations = append(relations, api.NoosphereRelation{
				ID:     fmt.Sprintf("r-self-%02d", i),
				FromID: "self-main",
				ToID:   id,
				Rel:    "owns",
				Label:  "关注",
			})
		}
		if i > 0 && i%2 == 0 {
			relations = append(relations, api.NoosphereRelation{
				ID:     fmt.Sprintf("r-w-%02d", i),
				FromID: fmt.Sprintf("w-%02d", i%10),
				ToID:   id,
				Rel:    "collaborates",
				Label:  "协同",
			})
		}
	}

	// 1 Personal Investment node
	entities = append(entities, api.NoosphereEntity{
		ID: "inv-01", RealmID: "realm_invest", Name: "稳健核心仓位", Kind: "asset", Importance: 4,
	})
	relations = append(relations, api.NoosphereRelation{
		ID: "r-inv-1", FromID: "self-main", ToID: "inv-01", Rel: "tracks", Label: "配置",
	})

	// 12 Life nodes
	lifeNames := []string{
		"妈妈", "女儿", "无锡", "Ariadne", "Hermes 主环境", "LUWEI-PC 与个人主机",
		"家庭局域网双网关", "神魔镇荒", "青茅绝境", "居家影音", "年度体检", "周末徒步",
	}
	lifeKinds := []string{"person", "person", "place", "project", "system", "asset", "system", "project", "project", "concept", "goal", "habit"}
	for i, name := range lifeNames {
		id := fmt.Sprintf("l-%02d", i)
		entities = append(entities, api.NoosphereEntity{
			ID:         id,
			RealmID:    "realm_life",
			Name:       name,
			Kind:       lifeKinds[i%len(lifeKinds)],
			Importance: 3 + (i % 3),
		})
		if i < 5 {
			relations = append(relations, api.NoosphereRelation{
				ID:     fmt.Sprintf("r-l-%02d", i),
				FromID: "self-main",
				ToID:   id,
				Rel:    "family",
				Label:  "关联",
			})
		}
	}

	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabConstellation)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveRealmID = ""
		ov := api.NoosphereOverview{
			OK:        true,
			Realms:    realms,
			Entities:  entities,
			Relations: relations,
		}
		s.Noosphere.Overview = &ov
	})

	page := noosphere.NewPage(st, nil, noosphere.PageCallbacks{})
	tt := makePageTester(t, st, page, 1440, 900)
	tt.Frame()

	for _, want := range []string{"核心锚点 (3)", "工作域 (71)", "个人投资域 (1)", "生活域 (12)"} {
		if !tt.HasText(want) {
			t.Fatalf("expected dense constellation toolbar badge %q; texts=%v", want, tt.Texts())
		}
	}

	snapDir := "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"
	if err := os.MkdirAll(snapDir, 0o755); err == nil {
		for _, tc := range []struct {
			dark bool
			name string
		}{
			{false, "constellation_87nodes_light.png"},
			{true, "constellation_87nodes_dark.png"},
		} {
			st.SetDark(tc.dark)
			tt.SetDark(tc.dark)
			tt.Frame()
			if f, err := os.Create(filepath.Join(snapDir, tc.name)); err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}
	}
}

func TestNoospherePulseDecisionCardAndToolMountCenter(t *testing.T) {
	mb := newMockBackend()
	mb.mounts = []api.NoosphereToolMount{
		{
			ID:                "tm-ws-1",
			RealmID:           "realm_work",
			ConnectorID:       "web_sentinel",
			ConnectorName:     "网页哨兵",
			ResourceID:        "oa-pending",
			ResourceName:      "待审批接口监听",
			Enabled:           true,
			ReasoningTier:     "hybrid",
			AutonomyMode:      "confirm",
			AutoMinConfidence: 0.90,
			NotifyIM:          false,
			Stats:             &api.NoosphereAgreementStats{Total: 119, Agreed: 97, AgreementRate: 0.815, ConsecutiveAgreed: 1},
			SubtypeStats: map[string]api.NoosphereAgreementStats{
				"sub_oa_change": {Total: 49, Agreed: 42, AgreementRate: 0.857},
			},
		},
	}
	mb.preflights = []api.NoospherePreFlightPack{
		{
			ID:                "pf-ws-1",
			RealmID:           "realm_work",
			Source:            "web_sentinel",
			ConnectorID:       "web_sentinel",
			ConnectorName:     "网页哨兵",
			ResourceID:        "oa-pending",
			ResourceName:      "待审批接口监听",
			SubtypeID:         "sub_oa_change",
			SubtypeName:       "OA-系统（网络）变更",
			ReasoningTier:     "escalated",
			Status:            "pending",
			Title:             "系统（网络）变更-滕宇-2026-12-25",
			Summary:           "数据治理：业务协同平台与集团中台对接实现外部企业数据获取",
			RecommendedAction: "wait",
			WaitCondition:     "需等待其他小组长（杨阳、华铭）在流转意见中同意后再放行",
			Confidence:        0.85,
			PrecedentSummary:  "系统（网络）变更-陈凌霄 → 同意",
			DetailRefreshedAt: "2026-12-29T08:57:00Z",
			CreatedAt:         "2026-12-29T08:50:00Z",
			AgreementStats:    &api.NoosphereAgreementStats{Total: 119, Agreed: 97, AgreementRate: 0.815},
			DetailFields: map[string]string{
				"申请人":  "滕宇",
				"流转意见": "杨阳 · 同意 · 12-29 08:30\n华铭 · 同意 · 12-29 08:45",
			},
			Options: []api.NoosphereDecisionOption{
				{ID: "approve", Label: "同意", Style: "primary", SupportsInput: true, DefaultInput: "同意"},
				{ID: "ignore", Label: "忽略", Style: "ghost", NoExternalExec: true},
			},
		},
	}
	srv := mb.server()
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
	st.Update(func(s *state.State) { s.Connected = true })

	page := noosphere.NewPage(st, client, noosphere.PageCallbacks{})
	tt := makePageTester(t, st, page, 1520, 1400)

	waitForCondition(t, st, tt, "pulse decision card and tool mount center loaded", func() bool {
		return tt.HasText("系统（网络）变更-滕宇-2026-12-25") &&
			tt.HasText("工具挂载中心 (1/1)") &&
			tt.HasText("决策记录与一致率")
	})

	// 1. Default realm_work selected & ?realm_id=realm_work sent on mounts API
	mb.mu.Lock()
	mountsRealm := mb.lastMountsRealm
	mb.mu.Unlock()
	if mountsRealm != "realm_work" {
		t.Fatalf("expected mounts API query ?realm_id=realm_work, got %q", mountsRealm)
	}

	// 2. Verify full Web-parity DecisionCard & ToolMountCenter badges
	for _, want := range []string{
		"网页哨兵 · 待审批接口监听 / OA-系统（网络）变更",
		"等待前置条件",
		"一致率 82% · 97/119",
		"升级复核",
		"刷新详情",
		"重审",
		"查看详情",
		"（2 项字段）",
		"识海建议：暂缓等待 · 置信度 85%",
		"需等待其他小组长（杨阳、华铭）在流转意见中同意后再放行",
		"已判断 119 次 · 一致率 82% · 连续一致 1 次",
		"sub_oa_change: 86% (42/49)",
	} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected Web-parity text %q; texts=%v", want, tt.Texts())
		}
	}

	// 3. Expand 查看详情 and verify multiline 流转意见 renders cleanly
	if err := tt.Click("查看详情"); err != nil {
		t.Fatalf("click 查看详情: %v", err)
	}
	if !tt.HasText("杨阳 · 同意 · 12-29 08:30") || !tt.HasText("华铭 · 同意 · 12-29 08:45") {
		t.Fatalf("expected multiline 流转意见 lines after expanding details; texts=%v", tt.Texts())
	}

	// 4. Click 刷新详情 -> sends refresh_detail=true WITHOUT hardcoded mode="local"
	if err := tt.Click("刷新详情"); err != nil {
		t.Fatalf("click 刷新详情: %v", err)
	}
	waitForCondition(t, st, tt, "refresh detail completed", func() bool {
		return mb.count("POST /api/v1/noosphere/preflight/pf-ws-1/reevaluate") >= 1 &&
			tt.HasText("已从网页哨兵抓取最新流转意见")
	})
	mb.mu.Lock()
	refReq := mb.lastReevalReq
	mb.mu.Unlock()
	if !refReq.RefreshDetail || refReq.Mode != "" {
		t.Fatalf("expected refresh_detail=true and mode=\"\", got %+v", refReq)
	}

	// 5. Click 暂缓等待 -> 确认暂缓 sends action="defer", option_id="wait"
	if err := tt.Click("暂缓等待"); err != nil {
		t.Fatalf("click 暂缓等待: %v", err)
	}
	if err := tt.Click("确认暂缓"); err != nil {
		t.Fatalf("click 确认暂缓: %v", err)
	}
	waitForCondition(t, st, tt, "defer action completed", func() bool {
		return mb.count("POST /api/v1/noosphere/preflight/pf-ws-1/act") >= 1 &&
			tt.HasText("已标记暂缓等待")
	})
	mb.mu.Lock()
	defReq := mb.lastActReq
	mb.mu.Unlock()
	if defReq.Action != "defer" || defReq.OptionID != "wait" || strings.TrimSpace(defReq.UserReason) == "" {
		t.Fatalf("unexpected defer payload: %+v", defReq)
	}

	// 6. Click dynamic option "同意" -> sends option_id="approve" and user_input (1:1 DecisionCard.tsx)
	if err := tt.Click("同意"); err != nil {
		t.Fatalf("click dynamic option 同意: %v", err)
	}
	waitForCondition(t, st, tt, "dynamic option acted", func() bool {
		return mb.count("POST /api/v1/noosphere/preflight/pf-ws-1/act") >= 2
	})
	mb.mu.Lock()
	optReq := mb.lastActReq
	mb.mu.Unlock()
	if optReq.OptionID != "approve" || optReq.UserInput != "同意" {
		t.Fatalf("unexpected dynamic option payload: %+v", optReq)
	}

	// 7. Toggle mount enabled state in ToolMountCenter
	if err := tt.Click("已启用"); err != nil {
		t.Fatalf("click 已启用 toggle on tool mount: %v", err)
	}
	waitForCondition(t, st, tt, "tool mount toggled", func() bool {
		return mb.count("POST /api/v1/noosphere/mounts") >= 1
	})

	// 8. Live WebSocket noosphere.preflight.updated triggers automatic refresh
	beforePF := mb.count("GET /api/v1/noosphere/preflight")
	page.HandleEvent(api.EventEnvelope{Type: "noosphere.preflight.updated"})
	waitForCondition(t, st, tt, "ws event refreshed preflight list", func() bool {
		return mb.count("GET /api/v1/noosphere/preflight") > beforePF
	})
}

func TestConstellationPanoramicMergesDuplicateSelfAnchors(t *testing.T) {
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabConstellation)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveRealmID = "" // Panoramic 全域 view
		ov := api.NoosphereOverview{
			OK: true,
			Realms: []api.NoosphereRealm{
				{ID: "realm_work", Slug: "work", Name: "工作", Accent: "cobalt"},
				{ID: "realm_invest", Slug: "invest", Name: "个人投资", Accent: "mustard"},
				{ID: "realm_life", Slug: "life", Name: "生活", Accent: "teal"},
			},
			Entities: []api.NoosphereEntity{
				{ID: "self-work", RealmID: "realm_work", Name: "测试本人", Kind: "person", Importance: 5, IsSelf: true, Summary: "工作域本人锚点"},
				{ID: "self-invest", RealmID: "realm_invest", Name: "测试本人", Kind: "person", Importance: 5, IsSelf: true},
				{ID: "self-life", RealmID: "realm_life", Name: "测试本人", Kind: "person", Importance: 5, IsSelf: true},
				{ID: "w-1", RealmID: "realm_work", Name: "核心项目A", Kind: "project", Importance: 4},
				{ID: "inv-1", RealmID: "realm_invest", Name: "稳健资产B", Kind: "asset", Importance: 4},
				{ID: "life-1", RealmID: "realm_life", Name: "家庭成员C", Kind: "person", Importance: 4},
			},
			Relations: []api.NoosphereRelation{
				{ID: "r-1", RealmID: "realm_work", FromID: "self-work", ToID: "w-1", Rel: "owns", Label: "主导"},
				{ID: "r-2", RealmID: "realm_invest", FromID: "self-invest", ToID: "inv-1", Rel: "tracks", Label: "配置"},
				{ID: "r-3", RealmID: "realm_life", FromID: "self-life", ToID: "life-1", Rel: "family", Label: "家人"},
				{ID: "r-self-dup", RealmID: "realm_work", FromID: "self-work", ToID: "self-life", Rel: "same", Label: "同一人"},
			},
		}
		s.Noosphere.Overview = &ov
	})

	page := noosphere.NewPage(st, nil, noosphere.PageCallbacks{})
	tt := makePageTester(t, st, page, 1280, 820)
	tt.Frame()

	// Must merge all 3 per-realm self person anchors into a single 核心锚点 (1)!
	if !tt.HasText("核心锚点 (1)") {
		t.Fatalf("expected merged 核心锚点 (1), texts=%v", tt.Texts())
	}
	if tt.HasText("核心锚点 (3)") {
		t.Fatalf("unexpected duplicate 核心锚点 (3) in panoramic view")
	}

	// Open inspector & select the unified self anchor -> must show all 3 cross-realm relations (and zero self-loop)!
	if err := tt.Click("节点列表"); err != nil {
		t.Fatalf("open inspector list: %v", err)
	}
	if err := tt.Click("检视 · 测试本人"); err != nil {
		t.Fatalf("select unified self node: %v", err)
	}
	for _, want := range []string{"关联主体 (3)", "核心项目A", "稳健资产B", "家庭成员C"} {
		if !tt.HasText(want) {
			t.Fatalf("unified self inspector missing %q; texts=%v", want, tt.Texts())
		}
	}
}
